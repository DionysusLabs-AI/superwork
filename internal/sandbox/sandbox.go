package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"superwork/internal/apperr"
)

// Service provides a confined local workspace for Claw-equivalent builtin tools.
// Each (tenant, app|run) pair has its own directory under Root. Paths never escape it.
type Service struct {
	Root        string
	EnableBash  bool
	BashTimeout time.Duration

	// Remote (code-sandboxd) configuration; when RemoteURL is set, every tool call is proxied.
	RemoteURL string
	Token     string
	Disabled  bool
	hc        *http.Client
}

func New(root string, enableBash bool) *Service {
	if root == "" {
		root = "/data/sandbox"
	}
	return &Service{Root: root, EnableBash: enableBash, BashTimeout: 10 * time.Second}
}

// Workspace returns (and creates) the workspace dir for a run scope.
func (s *Service) Workspace(tenantID uuid.UUID, appID *uuid.UUID, runID uuid.UUID) (string, error) {
	scope := runID.String()
	if appID != nil && *appID != uuid.Nil {
		scope = "app-" + appID.String()
	}
	dir := filepath.Join(s.Root, tenantID.String(), scope)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// resolve confines rel inside root and rejects traversal / absolute paths / symlink escapes.
func resolve(root, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", apperr.New(apperr.CodeValidation, "缺少 path 参数")
	}
	if filepath.IsAbs(rel) || strings.Contains(rel, "\x00") {
		return "", apperr.New(apperr.CodeForbidden, "沙箱不允许绝对路径")
	}
	clean := filepath.Clean(rel)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", apperr.New(apperr.CodeForbidden, "沙箱禁止路径穿越")
	}
	target := filepath.Join(root, clean)
	realRoot, _ := filepath.EvalSymlinks(root)
	if realRoot == "" {
		realRoot = root
	}
	// If the target exists, evaluate symlinks to prevent escaping via links.
	if resolved, err := filepath.EvalSymlinks(target); err == nil {
		if resolved != realRoot && !strings.HasPrefix(resolved, realRoot+string(filepath.Separator)) {
			return "", apperr.New(apperr.CodeForbidden, "沙箱路径逃逸被拒绝")
		}
	}
	return target, nil
}

// Execute dispatches a builtin tool. tool is one of read/write/edit/glob/grep/bash/web_search/web_fetch.
func (s *Service) Execute(ctx context.Context, tenantID uuid.UUID, appID *uuid.UUID, runID uuid.UUID, tool string, args map[string]any) (map[string]any, error) {
	if s == nil || s.Disabled {
		return nil, apperr.New(apperr.CodeSandboxDisabled, "代码沙箱未启用（需要管理员开启专业能力并部署 code 沙箱）")
	}
	if s.RemoteURL != "" {
		return s.remoteExecute(ctx, tenantID, appID, runID, tool, args)
	}
	if args == nil {
		args = map[string]any{}
	}
	root, err := s.Workspace(tenantID, appID, runID)
	if err != nil {
		return nil, apperr.New(apperr.CodeToolFailed, "无法初始化沙箱目录: "+err.Error())
	}
	switch tool {
	case "read":
		return s.read(root, args)
	case "write":
		return s.write(root, args)
	case "edit":
		return s.edit(root, args)
	case "glob":
		return s.glob(root, args)
	case "grep":
		return s.grep(root, args)
	case "python":
		return nil, apperr.New(apperr.CodeSandboxDisabled, "Python 执行需要 code-sandboxd")
	case "bash":
		return s.bash(ctx, root, args)
	case "web_search", "web_fetch":
		return nil, apperr.New(apperr.CodeToolFailed, "离线版禁用联网内置工具 "+tool)
	default:
		return nil, apperr.New(apperr.CodeValidation, "未知内置工具: "+tool)
	}
}

func strArg(args map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := args[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

func (s *Service) read(root string, args map[string]any) (map[string]any, error) {
	p, err := resolve(root, firstNonEmpty(strArg(args, "path", "file_path"), strArg(args, "file")))
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, apperr.New(apperr.CodeToolFailed, "读取失败: "+err.Error())
	}
	full := string(data)
	truncated := false
	if len(full) > 64*1024 {
		full = full[:64*1024]
		truncated = true
	}
	return map[string]any{"path": firstNonEmpty(strArg(args, "path", "file_path"), strArg(args, "file")), "content": full, "bytes": len(data), "truncated": truncated}, nil
}

func (s *Service) write(root string, args map[string]any) (map[string]any, error) {
	rel := firstNonEmpty(strArg(args, "path", "file_path"), strArg(args, "file"))
	p, err := resolve(root, rel)
	if err != nil {
		return nil, err
	}
	content := strArg(args, "content", "text")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return nil, apperr.New(apperr.CodeToolFailed, "创建目录失败: "+err.Error())
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		return nil, apperr.New(apperr.CodeToolFailed, "写入失败: "+err.Error())
	}
	return map[string]any{"path": rel, "bytes": len(content), "written": true}, nil
}

func (s *Service) edit(root string, args map[string]any) (map[string]any, error) {
	rel := firstNonEmpty(strArg(args, "path", "file_path"), strArg(args, "file"))
	p, err := resolve(root, rel)
	if err != nil {
		return nil, err
	}
	old := strArg(args, "old_string", "old")
	nw := strArg(args, "new_string", "new")
	if old == "" {
		return nil, apperr.New(apperr.CodeValidation, "edit 需要 old_string")
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, apperr.New(apperr.CodeToolFailed, "读取失败: "+err.Error())
	}
	text := string(data)
	if !strings.Contains(text, old) {
		return nil, apperr.New(apperr.CodeToolFailed, "未找到待替换文本 old_string")
	}
	count := strings.Count(text, old)
	if all, ok := args["replace_all"].(bool); ok && all {
		text = strings.ReplaceAll(text, old, nw)
	} else {
		text = strings.Replace(text, old, nw, 1)
		count = 1
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		return nil, apperr.New(apperr.CodeToolFailed, "写回失败: "+err.Error())
	}
	return map[string]any{"path": rel, "replacements": count}, nil
}

func (s *Service) glob(root string, args map[string]any) (map[string]any, error) {
	pattern := strArg(args, "pattern", "glob")
	if pattern == "" {
		pattern = "**/*"
	}
	var matches []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if matchGlob(pattern, rel) {
			matches = append(matches, rel)
		}
		if len(matches) >= 200 {
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return nil, apperr.New(apperr.CodeToolFailed, "glob 失败: "+err.Error())
	}
	sort.Strings(matches)
	return map[string]any{"matches": matches, "count": len(matches)}, nil
}

func matchGlob(pattern, rel string) bool {
	pattern = strings.TrimPrefix(filepath.ToSlash(pattern), "./")
	if strings.Contains(pattern, "**") {
		// convert glob with ** to regexp
		re := regexp.QuoteMeta(pattern)
		re = strings.ReplaceAll(re, `\*\*/`, `(?:.*/)?`)
		re = strings.ReplaceAll(re, `\*\*`, `.*`)
		re = strings.ReplaceAll(re, `\*`, `[^/]*`)
		re = strings.ReplaceAll(re, `\?`, `[^/]`)
		if rx, err := regexp.Compile("^" + re + "$"); err == nil {
			return rx.MatchString(rel)
		}
	}
	ok, _ := filepath.Match(pattern, rel)
	if ok {
		return true
	}
	ok, _ = filepath.Match(pattern, filepath.Base(rel))
	return ok
}

func (s *Service) grep(root string, args map[string]any) (map[string]any, error) {
	pattern := strArg(args, "pattern", "query", "regex")
	if pattern == "" {
		return nil, apperr.New(apperr.CodeValidation, "grep 需要 pattern")
	}
	rx, err := regexp.Compile(pattern)
	if err != nil {
		return nil, apperr.New(apperr.CodeValidation, "非法正则: "+err.Error())
	}
	sub := strArg(args, "path", "dir")
	base := root
	if sub != "" {
		base, err = resolve(root, sub)
		if err != nil {
			return nil, err
		}
	}
	type hit struct {
		File string `json:"file"`
		Line int    `json:"line"`
		Text string `json:"text"`
	}
	var hits []hit
	filepath.WalkDir(base, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || info.Size() > 1<<20 {
			return nil
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil || bytes.IndexByte(data, 0) >= 0 {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		for i, line := range strings.Split(string(data), "\n") {
			if rx.MatchString(line) {
				t := line
				if len(t) > 300 {
					t = t[:300]
				}
				hits = append(hits, hit{File: filepath.ToSlash(rel), Line: i + 1, Text: t})
				if len(hits) >= 100 {
					return fs.SkipAll
				}
			}
		}
		return nil
	})
	return map[string]any{"matches": hits, "count": len(hits)}, nil
}

func (s *Service) bash(ctx context.Context, root string, args map[string]any) (map[string]any, error) {
	if !s.EnableBash {
		return nil, apperr.New(apperr.CodeSandboxDisabled, "Bash 工具未启用（SUPERWORK_ENABLE_BASH=false）")
	}
	cmdStr := strArg(args, "command", "cmd")
	if strings.TrimSpace(cmdStr) == "" {
		return nil, apperr.New(apperr.CodeValidation, "bash 需要 command")
	}
	timeout := s.BashTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "sh", "-c", cmdStr)
	cmd.Dir = root
	cmd.Env = []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"HOME=" + root,
		"TMPDIR=" + root,
		"LANG=C.UTF-8",
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &stdout, max: 64 * 1024}
	cmd.Stderr = &limitedWriter{buf: &stderr, max: 64 * 1024}
	// process group kill on timeout
	setProcGroup(cmd)
	err := cmd.Run()
	exitCode := 0
	if err != nil {
		if cctx.Err() == context.DeadlineExceeded {
			return map[string]any{"stdout": stdout.String(), "stderr": stderr.String(), "exit_code": 124, "timed_out": true}, nil
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			exitCode = ee.ExitCode()
		} else {
			exitCode = 1
			stderr.WriteString("\n" + err.Error())
		}
	}
	return map[string]any{"stdout": stdout.String(), "stderr": stderr.String(), "exit_code": exitCode}, nil
}

type limitedWriter struct {
	buf *bytes.Buffer
	max int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	remain := w.max - w.buf.Len()
	if remain > 0 {
		if len(p) > remain {
			w.buf.Write(p[:remain])
		} else {
			w.buf.Write(p)
		}
	}
	return len(p), nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// Catalog returns builtin tool descriptions for the UI/tests.
func Catalog() []map[string]any {
	return []map[string]any{
		{"name": "read", "label": "Read", "effect": "read", "description": "读取工作区文件"},
		{"name": "write", "label": "Write", "effect": "write", "description": "写入工作区文件（需审批）"},
		{"name": "edit", "label": "Edit", "effect": "write", "description": "替换文件片段（需审批）"},
		{"name": "glob", "label": "Glob", "effect": "read", "description": "按模式列出工作区文件"},
		{"name": "grep", "label": "Grep", "effect": "read", "description": "在工作区文件内容中正则检索"},
		{"name": "bash", "label": "Bash", "effect": "write", "description": "在沙箱工作区执行命令（需审批，超时/输出受限）"},
		{"name": "web_search", "label": "WebSearch", "effect": "read", "description": "离线版禁用"},
		{"name": "web_fetch", "label": "WebFetch", "effect": "read", "description": "离线版禁用"},
	}
}

var _ = fmt.Sprintf
