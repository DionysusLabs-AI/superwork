package callable

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"superwork/internal/apperr"
	"superwork/internal/sandbox"
)

// runDocgen generates a docx / pptx / xlsx / gongwen file through docengine /render and stores
// it as a run artifact (out/), so the chat UI can offer download/preview.
func (inv *Invoker) runDocgen(rc *RunContext, args map[string]any) (map[string]any, error) {
	base := strings.TrimRight(strings.TrimSpace(inv.Svc.DocEngineURL), "/")
	if base == "" {
		return nil, apperr.New(apperr.CodeToolFailed, "文档生成服务未配置（DOCENGINE_URL 为空）")
	}
	format := strings.ToLower(strings.TrimSpace(stringVal(args["format"])))
	if format == "" {
		format = "docx"
	}
	if format == "pdf" || format == "doc" {
		format = "docx"
	}
	switch format {
	case "docx", "pptx", "xlsx", "gongwen":
	default:
		return nil, apperr.New(apperr.CodeValidation, "docgen 仅支持 docx / pptx / xlsx / gongwen")
	}
	body := map[string]any{"format": format}
	for _, k := range []string{"title", "subtitle", "date", "content", "sections", "tables", "filename", "bullets"} {
		if v, ok := args[k]; ok && v != nil {
			body[k] = v
		}
	}
	title := strings.TrimSpace(stringVal(body["title"]))
	if title == "" {
		title = "文档"
		body["title"] = title
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(rc.Ctx, http.MethodPost, base+"/render", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	hc := &http.Client{Timeout: 90 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, apperr.New(apperr.CodeToolFailed, "文档生成服务不可达: "+err.Error())
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 50<<20))
	if resp.StatusCode >= 300 {
		return nil, apperr.New(apperr.CodeToolFailed, fmt.Sprintf("文档生成失败 (%d): %s", resp.StatusCode, truncate(string(raw), 200)))
	}
	if len(raw) == 0 {
		return nil, apperr.New(apperr.CodeToolFailed, "文档生成返回空内容")
	}
	ext := format
	if format == "gongwen" {
		ext = "docx"
	}
	name := strings.TrimSpace(stringVal(args["filename"]))
	if name == "" {
		name = title + "." + ext
	} else if !strings.HasSuffix(strings.ToLower(name), "."+ext) {
		name += "." + ext
	}
	mime := map[string]string{
		"docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
		"xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	}[ext]
	arts := SaveArtifacts(rc, "docgen", []sandbox.Artifact{{Name: name, MIME: mime, Data: raw}})
	if len(arts) == 0 {
		return nil, apperr.New(apperr.CodeToolFailed, "文档产物保存失败（对象存储或数据库不可用）")
	}
	return map[string]any{
		"filename": name, "format": ext, "bytes": len(raw), "artifacts": arts, "artifact": arts[0],
		"download": "/api/v1/runs/" + rc.RunID.String() + "/artifacts/" + fmt.Sprint(arts[0]["id"]) + "/download",
	}, nil
}
