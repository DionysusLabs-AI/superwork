package sandbox

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"superwork/internal/apperr"
)

// Artifact is a file produced by code execution (collected from out/).
type Artifact struct {
	Name string
	MIME string
	Size int64
	Data []byte
}

// ExecResult is the outcome of Python/Bash execution.
type ExecResult struct {
	Stdout     string
	Stderr     string
	ExitCode   int
	TimedOut   bool
	DurationMS int64
	Artifacts  []Artifact
}

// RemoteConfig configures the code-sandboxd client.
func (s *Service) ConfigureRemote(remoteURL, token string) {
	remoteURL = strings.TrimRight(strings.TrimSpace(remoteURL), "/")
	if remoteURL == "" {
		s.Disabled = true
		s.RemoteURL = ""
		return
	}
	s.Disabled = false
	s.RemoteURL = remoteURL
	s.Token = token
	s.hc = &http.Client{Timeout: 45 * time.Second}
}

// Enabled reports whether a sandbox backend (remote or local test) is usable.
func (s *Service) Enabled() bool {
	if s == nil || s.Disabled {
		return false
	}
	return s.RemoteURL != "" || s.Root != ""
}

func scopeFor(tenantID uuid.UUID, appID *uuid.UUID, wsID uuid.UUID) string {
	app := "none"
	if appID != nil && *appID != uuid.Nil {
		app = appID.String()
	}
	// The workspace key (wsID) is the session id for chat apps (so files persist across turns)
	// or the run id otherwise; including it isolates users/sessions within the same app.
	return fmt.Sprintf("t-%s/a-%s/w-%s", tenantID.String(), app, wsID.String())
}

// FileInput is a file pushed into a sandbox workspace before execution.
type FileInput struct {
	Name string
	Data []byte
}

// PutFiles uploads files into the persistent workspace for the given workspace key. It reuses
// the execute endpoint's pre-run file staging (no code is executed).
func (s *Service) PutFiles(ctx context.Context, tenantID uuid.UUID, appID *uuid.UUID, wsID uuid.UUID, files []FileInput) error {
	if s == nil || s.RemoteURL == "" {
		return apperr.New(apperr.CodeSandboxDisabled, "代码沙箱未配置（SANDBOX_URL 为空）")
	}
	if len(files) == 0 {
		return nil
	}
	arr := make([]map[string]any, 0, len(files))
	for _, f := range files {
		arr = append(arr, map[string]any{"name": f.Name, "data_base64": base64.StdEncoding.EncodeToString(f.Data)})
	}
	payload := map[string]any{
		"scope": scopeFor(tenantID, appID, wsID), "code": "pass\n", "stdin": "",
		"timeout_ms": 5000, "persist": true, "collect": false, "files": arr,
	}
	var resp remoteExecResp
	return s.remoteCall(ctx, "/v1/execute", payload, &resp)
}

func (s *Service) remoteCall(ctx context.Context, path string, payload any, out any) error {
	if s == nil || s.Disabled {
		return apperr.New(apperr.CodeSandboxDisabled, "代码沙箱未启用（需要管理员开启专业能力并部署 code 沙箱）")
	}
	if s.RemoteURL == "" {
		return apperr.New(apperr.CodeSandboxDisabled, "代码沙箱未配置（SANDBOX_URL 为空）")
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.RemoteURL+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if s.Token != "" {
		req.Header.Set("X-Sandbox-Token", s.Token)
	}
	hc := s.hc
	if hc == nil {
		hc = &http.Client{Timeout: 45 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return apperr.New(apperr.CodeSandboxDisabled, "代码沙箱不可达: "+err.Error()).Retry()
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode >= 300 {
		msg := truncateStr(string(raw), 400)
		var e struct {
			Detail any `json:"detail"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Detail != nil {
			msg = fmt.Sprintf("%v", e.Detail)
		}
		msg = humanizeSandboxError(msg)
		return apperr.New(apperr.CodeExecFailed, fmt.Sprintf("沙箱返回 %d: %s", resp.StatusCode, msg))
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return apperr.New(apperr.CodeExecFailed, "沙箱响应无法解析")
	}
	return nil
}

type remoteArtifact struct {
	Name       string `json:"name"`
	MIME       string `json:"mime"`
	Size       int64  `json:"size"`
	DataBase64 string `json:"data_base64"`
}

type remoteExecResp struct {
	Stdout     string           `json:"stdout"`
	Stderr     string           `json:"stderr"`
	ExitCode   int              `json:"exit_code"`
	TimedOut   bool             `json:"timed_out"`
	DurationMS int64            `json:"duration_ms"`
	Artifacts  []remoteArtifact `json:"artifacts"`
}

func decodeArtifacts(in []remoteArtifact) ([]Artifact, error) {
	out := make([]Artifact, 0, len(in))
	for _, a := range in {
		data, err := base64.StdEncoding.DecodeString(a.DataBase64)
		if err != nil {
			return nil, err
		}
		name := strings.ReplaceAll(strings.TrimLeft(a.Name, "/"), "..", "_")
		if name == "" {
			name = "artifact.bin"
		}
		out = append(out, Artifact{Name: name, MIME: a.MIME, Size: int64(len(data)), Data: data})
	}
	return out, nil
}

// RunPython executes Python code in code-sandboxd. When persist is false an ephemeral
// workspace is used (workflow nodes); when true the tenant/app workspace persists (code interpreter/Claw).
func (s *Service) RunPython(ctx context.Context, tenantID uuid.UUID, appID *uuid.UUID, runID uuid.UUID, code, stdin string, timeoutMS int, persist bool) (*ExecResult, error) {
	if s == nil || s.RemoteURL == "" {
		if s != nil && s.Disabled {
			return nil, apperr.New(apperr.CodeSandboxDisabled, "代码沙箱未启用（需要管理员开启专业能力并部署 code 沙箱）")
		}
		return nil, apperr.New(apperr.CodeSandboxDisabled, "Python 代码执行需要 code-sandboxd（compose --profile code）")
	}
	if timeoutMS <= 0 {
		timeoutMS = 10000
	}
	if timeoutMS > 120000 {
		timeoutMS = 120000
	}
	payload := map[string]any{
		"scope": scopeFor(tenantID, appID, runID), "code": code, "stdin": stdin,
		"timeout_ms": timeoutMS, "persist": persist, "collect": true,
	}
	var resp remoteExecResp
	if err := s.remoteCall(ctx, "/v1/execute", payload, &resp); err != nil {
		return nil, err
	}
	arts, aerr := decodeArtifacts(resp.Artifacts)
	if aerr != nil {
		return nil, apperr.New(apperr.CodeExecFailed, "产物解码失败")
	}
	return &ExecResult{Stdout: resp.Stdout, Stderr: resp.Stderr, ExitCode: resp.ExitCode, TimedOut: resp.TimedOut, DurationMS: resp.DurationMS, Artifacts: arts}, nil
}

// RunBash executes a shell command in the persistent sandbox workspace.
func (s *Service) RunBash(ctx context.Context, tenantID uuid.UUID, appID *uuid.UUID, runID uuid.UUID, command string, timeoutMS int) (*ExecResult, error) {
	if s == nil || s.RemoteURL == "" {
		return nil, apperr.New(apperr.CodeSandboxDisabled, "Bash 需要 code-sandboxd（compose --profile code）")
	}
	if timeoutMS <= 0 || timeoutMS > 30000 {
		timeoutMS = 10000
	}
	payload := map[string]any{"scope": scopeFor(tenantID, appID, runID), "command": command, "timeout_ms": timeoutMS}
	var resp remoteExecResp
	if err := s.remoteCall(ctx, "/v1/bash", payload, &resp); err != nil {
		return nil, err
	}
	return &ExecResult{Stdout: resp.Stdout, Stderr: resp.Stderr, ExitCode: resp.ExitCode, TimedOut: resp.TimedOut, DurationMS: resp.DurationMS}, nil
}

// remoteExecute proxies generic builtin file/shell/python calls to code-sandboxd.
func (s *Service) remoteExecute(ctx context.Context, tenantID uuid.UUID, appID *uuid.UUID, runID uuid.UUID, tool string, args map[string]any) (map[string]any, error) {
	scope := scopeFor(tenantID, appID, runID)
	timeoutMS := 10000
	if v, ok := args["timeout_ms"].(float64); ok && v > 0 {
		timeoutMS = int(v)
	}
	switch tool {
	case "python":
		code, _ := args["code"].(string)
		stdin, _ := args["stdin"].(string)
		res, err := s.RunPython(ctx, tenantID, appID, runID, code, stdin, timeoutMS, true)
		if err != nil {
			return nil, err
		}
		return map[string]any{"stdout": res.Stdout, "stderr": res.Stderr, "exit_code": res.ExitCode, "timed_out": res.TimedOut, "duration_ms": res.DurationMS}, nil
	case "bash":
		cmd, _ := args["command"].(string)
		res, err := s.RunBash(ctx, tenantID, appID, runID, cmd, timeoutMS)
		if err != nil {
			return nil, err
		}
		return map[string]any{"stdout": res.Stdout, "stderr": res.Stderr, "exit_code": res.ExitCode, "timed_out": res.TimedOut}, nil
	case "read", "write", "edit", "glob", "grep":
		payload := map[string]any{"scope": scope, "op": tool, "args": args}
		var resp struct {
			Data map[string]any `json:"data"`
		}
		if err := s.remoteCall(ctx, "/v1/fs", payload, &resp); err != nil {
			return nil, err
		}
		return resp.Data, nil
	case "web_search", "web_fetch":
		return nil, apperr.New(apperr.CodeExecFailed, "离线版禁用联网内置工具 "+tool)
	default:
		return nil, apperr.New(apperr.CodeValidation, "未知内置工具: "+tool)
	}
}

var _ = errors.As
var _ = url.Parse

// humanizeSandboxError maps code-sandboxd English details to the same Chinese messages used by
// the local sandbox so agent-visible errors stay consistent regardless of backend.
func humanizeSandboxError(msg string) string {
	switch {
	case strings.Contains(msg, "path escapes workspace"):
		return "沙箱禁止路径穿越"
	case strings.Contains(msg, "invalid path"):
		return "沙箱路径非法"
	case strings.Contains(msg, "file not found"):
		return "沙箱文件不存在"
	case strings.Contains(msg, "old_string not found"):
		return "沙箱编辑失败：未找到匹配内容"
	case strings.Contains(msg, "pattern required"):
		return "grep 需要 pattern"
	case strings.Contains(msg, "invalid regex"):
		return "沙箱正则表达式非法"
	case strings.Contains(msg, "invalid scope"):
		return "沙箱工作区标识非法"
	case strings.Contains(msg, "scope escapes workspace"):
		return "沙箱工作区逃逸被拒绝"
	default:
		return msg
	}
}


func truncateStr(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}
