package httpapi

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/audit"
	"superwork/internal/modelgw"
	plugreg "superwork/internal/plugins"
)

// ---------- registry & admin ----------

func (a *API) handleListPlugins(c *gin.Context) {
	p := principal(c)
	items, err := a.plugins.ListForTenant(c.Request.Context(), p.TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	out := make([]map[string]any, 0, len(items))
	for _, pl := range items {
		perms := []any{}
		if pl.Manifest != nil {
			if arr, ok := pl.Manifest["permissions"].([]any); ok {
				perms = arr
			}
		}
		out = append(out, map[string]any{
			"key": pl.Key, "version": pl.Version, "title": pl.Title, "description": pl.Description,
			"enabled": pl.Enabled, "permissions": perms, "path": "/plugins/" + pl.Key,
		})
	}
	okList(c, out)
}

func (a *API) handleSetPluginTenant(c *gin.Context) {
	key := c.Param("key")
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	if err := a.plugins.SetTenantEnabled(c.Request.Context(), p.TenantID, key, in.Enabled); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "plugin.tenant.toggle", "plugin", key, "ok", map[string]any{"enabled": in.Enabled})
	c.JSON(200, gin.H{"ok": true, "key": key, "enabled": in.Enabled})
}

func (a *API) handleAdminListPlugins(c *gin.Context) {
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	items, err := a.plugins.ListForAdmin(c.Request.Context(), p.TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleInstallPlugin(c *gin.Context) {
	var in struct {
		Key string `json:"key"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	key := strings.TrimSpace(in.Key)
	if key == "" {
		a.fail(c, apperr.New(apperr.CodeValidation, "缺少插件 key"))
		return
	}
	pl, upgraded, prev, err := a.plugins.InstallByKey(c.Request.Context(), key)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "plugin.install", "plugin", pl.Key, "ok", map[string]any{"version": pl.Version, "upgraded": upgraded})
	c.JSON(201, gin.H{"plugin": pl, "upgraded": upgraded, "previous_version": prev})
}

// handleUploadPlugin accepts a .swpkg installation package from the admin console
// and forwards it to plugin-daemon, which verifies, unpacks and starts the plugin.
func (a *API) handleUploadPlugin(c *gin.Context) {
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	fh, err := c.FormFile("file")
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeValidation, "缺少上传文件字段 file"))
		return
	}
	if fh.Size <= 0 || fh.Size > 300<<20 {
		a.fail(c, apperr.New(apperr.CodeValidation, "安装包为空或超过 300MB"))
		return
	}
	f, err := fh.Open()
	if err != nil {
		a.fail(c, err)
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 300<<20+1))
	if err != nil {
		a.fail(c, err)
		return
	}
	filename := baseName(fh.Filename)
	pl, upgraded, prev, err := a.plugins.UploadInstall(c.Request.Context(), filename, data)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "plugin.install", "plugin", pl.Key, "ok", map[string]any{"version": pl.Version, "filename": filename, "size": len(data), "upgraded": upgraded})
	c.JSON(201, gin.H{"plugin": pl, "upgraded": upgraded, "previous_version": prev})
}

func (a *API) handleReloadPlugin(c *gin.Context) {
	key := c.Param("key")
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	pl, oldVersion, upgraded, err := a.plugins.Reload(c.Request.Context(), key)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "plugin.reload", "plugin", key, "ok", map[string]any{"previous_version": oldVersion, "version": pl.Version, "upgraded": upgraded})
	c.JSON(200, gin.H{"plugin": pl, "previous_version": oldVersion, "upgraded": upgraded})
}

func (a *API) handleUninstallPlugin(c *gin.Context) {
	key := c.Param("key")
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	if err := a.plugins.Uninstall(c.Request.Context(), key); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "plugin.uninstall", "plugin", key, "ok", nil)
	c.JSON(200, gin.H{"ok": true, "key": key})
}

func (a *API) handleRefreshPlugins(c *gin.Context) {
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	failed := a.plugins.Refresh(c.Request.Context())
	out := map[string]string{}
	for k, e := range failed {
		out[k] = e.Error()
	}
	items, _ := a.plugins.ListForTenant(c.Request.Context(), p.TenantID)
	c.JSON(200, gin.H{"ok": len(failed) == 0, "registered": len(items), "failed": out})
}

// ---------- data proxy (authenticated) ----------

func (a *API) handlePluginProxy(c *gin.Context) {
	key := c.Param("key")
	p := principal(c)
	ctx := c.Request.Context()
	pl, err := a.plugins.Get(ctx, key)
	if err != nil {
		a.fail(c, err)
		return
	}
	if pl.Status != "enabled" {
		a.fail(c, apperr.New(apperr.CodeFeatureDisabled, "插件已停用").WithHTTP(403))
		return
	}
	enabled, err := a.plugins.TenantEnabled(ctx, p.TenantID, key)
	if err != nil {
		a.fail(c, err)
		return
	}
	if !enabled {
		a.fail(c, apperr.New(apperr.CodeFeatureDisabled, "当前租户未启用插件: "+key).WithHTTP(403))
		return
	}
	ctxTok, err := a.plugins.SignContext(pl, p)
	if err != nil {
		a.fail(c, err)
		return
	}
	sub := c.Param("path")
	if !strings.HasPrefix(sub, "/") {
		sub = "/" + sub
	}
	target := strings.TrimRight(a.plugins.DaemonBase(), "/") + "/rt/" + key + "/api" + sub
	if rawq := c.Request.URL.RawQuery; rawq != "" {
		target += "?" + rawq
	}
	req, err := http.NewRequestWithContext(ctx, c.Request.Method, target, c.Request.Body)
	if err != nil {
		a.fail(c, err)
		return
	}
	if c.Request.ContentLength > 0 {
		req.ContentLength = c.Request.ContentLength
	}
	if ct := c.GetHeader("Content-Type"); ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	if acc := c.GetHeader("Accept"); acc != "" {
		req.Header.Set("Accept", acc)
	}
	req.Header.Set("X-SuperWork-Context", ctxTok)
	req.Header.Set("X-Daemon-Token", a.plugins.Token())
	if rid, ok := c.Get("request_id"); ok {
		req.Header.Set("X-Request-Id", fmt.Sprint(rid))
	}
	resp, err := a.pluginHC.Do(req)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodePluginUnavailable, "插件服务不可用: "+err.Error()).WithHTTP(502))
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Content-Disposition", "Cache-Control", "X-Request-Id"} {
		if v := resp.Header.Get(h); v != "" {
			c.Header(h, v)
		}
	}
	c.Status(resp.StatusCode)
	_, _ = io.Copy(c.Writer, resp.Body)
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		_ = a.aud.Log(ctx, audit.LogInput{
			TenantID: p.TenantID, Actor: p.Email, Action: "plugin." + strings.ToLower(c.Request.Method),
			Resource: "plugin", ResourceID: key, Result: "ok", IP: p.IP,
			Meta: map[string]any{"path": sub, "status": resp.StatusCode},
		})
	}
}

// ---------- plugin UI static proxy (public assets; data stays behind auth) ----------

func (a *API) handlePluginUI(c *gin.Context) {
	key := c.Param("key")
	file := c.Param("file")
	if file == "" || file == "/" {
		file = "/index.html"
	}
	if strings.Contains(file, "..") {
		c.String(http.StatusBadRequest, "bad path")
		return
	}
	pl, err := a.plugins.Get(c.Request.Context(), key)
	if err != nil || pl.Status != "enabled" {
		c.String(http.StatusBadGateway, "plugin unavailable")
		return
	}
	target := strings.TrimRight(a.plugins.DaemonBase(), "/") + "/rt/" + key + "/ui" + file
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, target, nil)
	if err != nil {
		c.String(http.StatusBadGateway, "plugin unavailable")
		return
	}
	req.Header.Set("X-Daemon-Token", a.plugins.Token())
	resp, err := a.pluginHC.Do(req)
	if err != nil {
		c.String(http.StatusBadGateway, "plugin unavailable")
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Cache-Control"} {
		if v := resp.Header.Get(h); v != "" {
			c.Header(h, v)
		}
	}
	c.Status(resp.StatusCode)
	_, _ = io.Copy(c.Writer, resp.Body)
}

// ---------- SDK (plugin -> kernel; authenticated by plugin token + caller context) ----------

func (a *API) pluginSDKAuth(c *gin.Context) (*plugreg.Plugin, *plugreg.CallerContext, bool) {
	key := strings.TrimSpace(c.GetHeader("X-Plugin-Key"))
	tok := strings.TrimSpace(c.GetHeader("X-Plugin-Token"))
	if key == "" || tok == "" {
		a.fail(c, apperr.New(apperr.CodeUnauthenticated, "缺少插件身份头"))
		return nil, nil, false
	}
	pl, err := a.plugins.Get(c.Request.Context(), key)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeForbidden, "插件未注册: "+key).WithHTTP(403))
		return nil, nil, false
	}
	if subtle.ConstantTimeCompare([]byte(tok), []byte(pl.Token)) != 1 {
		a.fail(c, apperr.New(apperr.CodeForbidden, "插件令牌无效").WithHTTP(403))
		return nil, nil, false
	}
	pc, err := a.plugins.ParseContext(pl, strings.TrimSpace(c.GetHeader("X-SuperWork-Context")))
	if err != nil {
		a.fail(c, err)
		return nil, nil, false
	}
	return pl, pc, true
}

func (a *API) handlePluginSDKChat(c *gin.Context) {
	_, pc, ok := a.pluginSDKAuth(c)
	if !ok {
		return
	}
	var in struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
		MaxTokens   int      `json:"max_tokens"`
		Temperature *float64 `json:"temperature"`
		JSONMode    bool     `json:"json_mode"`
		Model       string   `json:"model"`
	}
	if !bind(c, &in) {
		return
	}
	if len(in.Messages) == 0 {
		a.fail(c, apperr.New(apperr.CodeValidation, "messages 不能为空"))
		return
	}
	tenantID, err := uuid.Parse(pc.TenantID)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeValidation, "租户上下文非法"))
		return
	}
	msgs := make([]modelgw.Message, 0, len(in.Messages))
	for _, m := range in.Messages {
		msgs = append(msgs, modelgw.Message{Role: m.Role, Content: m.Content})
	}
	req := modelgw.ChatRequest{Messages: msgs, MaxTokens: in.MaxTokens, Temperature: in.Temperature}
	if in.JSONMode {
		req.ResponseFormat = map[string]any{"type": "json_object"}
	}
	resp, err := a.mw.Chat(c.Request.Context(), tenantID, in.Model, req)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, gin.H{"content": resp.Content, "usage": resp.Usage, "model": resp.Model, "finish_reason": resp.FinishReason})
}

func (a *API) handlePluginSDKParse(c *gin.Context) {
	_, pc, ok := a.pluginSDKAuth(c)
	if !ok {
		return
	}
	fh, err := c.FormFile("file")
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeValidation, "缺少上传文件字段 file"))
		return
	}
	if fh.Size <= 0 || fh.Size > 40<<20 {
		a.fail(c, apperr.New(apperr.CodeValidation, "文件为空或超过 40MB"))
		return
	}
	f, err := fh.Open()
	if err != nil {
		a.fail(c, err)
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 40<<20+1))
	if err != nil {
		a.fail(c, err)
		return
	}
	filename := baseName(fh.Filename)
	mime := fh.Header.Get("Content-Type")
	if mime == "" || mime == "application/octet-stream" {
		mime = guessMime(filename)
	}
	parsed, err := a.know.ParseStructured(c.Request.Context(), filename, mime, data)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeValidation, "文档解析失败: "+err.Error()))
		return
	}
	markdown, _ := parsed["markdown"].(string)
	pages := normalizeDocPages(parsed["pages"], markdown)
	text := strings.TrimSpace(markdown)
	if text == "" {
		var sb strings.Builder
		for _, pg := range pages {
			if strings.TrimSpace(pg.Text) != "" {
				sb.WriteString(pg.Text)
				sb.WriteString("\n\n")
			}
		}
		text = strings.TrimSpace(sb.String())
	}
	if text == "" {
		a.fail(c, apperr.New(apperr.CodeValidation, "未能从文档中提取到文本内容"))
		return
	}
	meta, _ := parsed["meta"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
	}
	meta["filename"] = filename
	meta["mime"] = mime
	meta["size"] = len(data)
	_ = pc
	c.JSON(200, gin.H{"text": text, "markdown": markdown, "pages": pages, "page_count": len(pages), "chars": utf8.RuneCountInString(text), "meta": meta})
}

func (a *API) handlePluginSDKStoragePut(c *gin.Context) {
	pl, pc, ok := a.pluginSDKAuth(c)
	if !ok {
		return
	}
	key, okKey := a.checkPluginStorageKey(c, pl.Key, pc.TenantID)
	if !okKey {
		return
	}
	if a.obj == nil {
		a.fail(c, apperr.New(apperr.CodeInternal, "对象存储不可用"))
		return
	}
	data, err := io.ReadAll(io.LimitReader(c.Request.Body, 60<<20+1))
	if err != nil {
		a.fail(c, err)
		return
	}
	if len(data) > 60<<20 {
		a.fail(c, apperr.New(apperr.CodeValidation, "对象超过 60MB"))
		return
	}
	ct := c.GetHeader("Content-Type")
	if ct == "" {
		ct = "application/octet-stream"
	}
	if err := a.obj.Put(c.Request.Context(), key, data, ct); err != nil {
		a.fail(c, apperr.New(apperr.CodeInternal, "写入对象存储失败: "+err.Error()))
		return
	}
	c.JSON(200, gin.H{"ok": true, "key": key, "size": len(data)})
}

func (a *API) handlePluginSDKStorageGet(c *gin.Context) {
	pl, pc, ok := a.pluginSDKAuth(c)
	if !ok {
		return
	}
	key, okKey := a.checkPluginStorageKey(c, pl.Key, pc.TenantID)
	if !okKey {
		return
	}
	if a.obj == nil {
		a.fail(c, apperr.New(apperr.CodeInternal, "对象存储不可用"))
		return
	}
	data, err := a.obj.Get(c.Request.Context(), key)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "对象不存在"))
		return
	}
	c.Data(200, "application/octet-stream", data)
}

func (a *API) checkPluginStorageKey(c *gin.Context, pluginKey, tenantID string) (string, bool) {
	key := strings.TrimPrefix(c.Param("key"), "/")
	prefix := "plugin/" + pluginKey + "/" + tenantID + "/"
	if !strings.HasPrefix(key, prefix) || strings.Contains(key, "..") {
		a.fail(c, apperr.New(apperr.CodeForbidden, "对象键不在插件租户命名空间内").WithHTTP(403))
		return "", false
	}
	return key, true
}

func (a *API) handlePluginSDKPageImage(c *gin.Context) {
	pl, pc, ok := a.pluginSDKAuth(c)
	if !ok {
		return
	}
	var in struct {
		StorageKey string  `json:"storage_key"`
		Page       int     `json:"page"`
		Scale      float64 `json:"scale"`
	}
	if !bind(c, &in) {
		return
	}
	prefix := "plugin/" + pl.Key + "/" + pc.TenantID + "/"
	if !strings.HasPrefix(in.StorageKey, prefix) || strings.Contains(in.StorageKey, "..") {
		a.fail(c, apperr.New(apperr.CodeForbidden, "对象键不在插件租户命名空间内").WithHTTP(403))
		return
	}
	if in.Page < 1 {
		in.Page = 1
	}
	if in.Scale <= 0 || in.Scale > 3 {
		in.Scale = 1.6
	}
	if a.obj == nil {
		a.fail(c, apperr.New(apperr.CodeInternal, "对象存储不可用"))
		return
	}
	data, err := a.obj.Get(c.Request.Context(), in.StorageKey)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "原始文档不存在"))
		return
	}
	img, err := a.renderPDFPage(c.Request.Context(), data, in.Page, in.Scale)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeValidation, "页面渲染失败: "+err.Error()))
		return
	}
	c.Header("Cache-Control", "private, max-age=300")
	c.Data(200, "image/png", img)
}

func (a *API) handlePluginSDKRender(c *gin.Context) {
	_, _, ok := a.pluginSDKAuth(c)
	if !ok {
		return
	}
	var payload map[string]any
	if !bind(c, &payload) {
		return
	}
	format := strings.ToLower(fmt.Sprint(payload["format"]))
	switch format {
	case "docx", "gongwen", "gongwen-docx", "pptx", "xlsx":
	default:
		a.fail(c, apperr.New(apperr.CodeValidation, "不支持的渲染格式: "+format))
		return
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, strings.TrimRight(a.cfg.DocEngineURL, "/")+"/render", bytes.NewReader(body))
	if err != nil {
		a.fail(c, err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.pluginHC.Do(req)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeInternal, "报告生成失败: "+err.Error()))
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 50<<20))
	if resp.StatusCode >= 300 {
		a.fail(c, apperr.New(apperr.CodeInternal, "报告生成失败: "+truncStr(string(raw), 200)))
		return
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/octet-stream"
	}
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		c.Header("Content-Disposition", cd)
	}
	c.Data(200, ct, raw)
}

func (a *API) handlePluginSDKAudit(c *gin.Context) {
	pl, pc, ok := a.pluginSDKAuth(c)
	if !ok {
		return
	}
	var in struct {
		Action     string         `json:"action"`
		Resource   string         `json:"resource"`
		ResourceID string         `json:"resource_id"`
		Meta       map[string]any `json:"meta"`
	}
	if !bind(c, &in) {
		return
	}
	if in.Action == "" {
		a.fail(c, apperr.New(apperr.CodeValidation, "action 不能为空"))
		return
	}
	tenantID, err := uuid.Parse(pc.TenantID)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeValidation, "租户上下文非法"))
		return
	}
	meta := in.Meta
	if meta == nil {
		meta = map[string]any{}
	}
	meta["plugin"] = pl.Key
	meta["caller"] = pc.Email
	_ = a.aud.Log(c.Request.Context(), audit.LogInput{
		TenantID: tenantID, Actor: "plugin:" + pl.Key, Action: "plugin." + in.Action,
		Resource: orDefault(in.Resource, "plugin"), ResourceID: in.ResourceID, Result: "ok", Meta: meta,
	})
	c.JSON(200, gin.H{"ok": true})
}

func orDefault(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

// ---------- document helpers (moved from the retired scenario runtime) ----------

type docPage struct {
	Page   int              `json:"page"`
	Width  float64          `json:"width"`
	Height float64          `json:"height"`
	Text   string           `json:"text"`
	Blocks []map[string]any `json:"blocks"`
}

func normalizeDocPages(raw any, text string) []docPage {
	out := []docPage{}
	if arr, ok := raw.([]any); ok {
		for i, x := range arr {
			pm, ok := x.(map[string]any)
			if !ok {
				continue
			}
			pg := docPage{Page: intFromAny(pm["page"], i+1), Width: floatFromAny(pm["width"]), Height: floatFromAny(pm["height"])}
			if t, ok := pm["text"].(string); ok {
				pg.Text = t
			}
			if bl, ok := pm["blocks"].([]any); ok {
				for _, bx := range bl {
					bm, ok := bx.(map[string]any)
					if !ok {
						continue
					}
					bt, _ := bm["text"].(string)
					if strings.TrimSpace(bt) == "" {
						continue
					}
					bbox := []float64{0, 0, 0, 0}
					if ba, ok := bm["bbox"].([]any); ok && len(ba) == 4 {
						bbox = []float64{floatFromAny(ba[0]), floatFromAny(ba[1]), floatFromAny(ba[2]), floatFromAny(ba[3])}
					}
					pg.Blocks = append(pg.Blocks, map[string]any{"text": bt, "bbox": bbox})
				}
			}
			if len(pg.Blocks) == 0 && strings.TrimSpace(pg.Text) != "" {
				for _, ln := range strings.Split(pg.Text, "\n") {
					if s := strings.TrimSpace(ln); s != "" {
						pg.Blocks = append(pg.Blocks, map[string]any{"text": s, "bbox": []float64{0, 0, 0, 0}})
					}
				}
			}
			if pg.Text == "" && len(pg.Blocks) > 0 {
				parts := make([]string, 0, len(pg.Blocks))
				for _, b := range pg.Blocks {
					parts = append(parts, fmt.Sprint(b["text"]))
				}
				pg.Text = strings.Join(parts, "\n")
			}
			out = append(out, pg)
		}
	}
	if len(out) == 0 && strings.TrimSpace(text) != "" {
		pg := docPage{Page: 1, Text: text}
		for _, ln := range strings.Split(text, "\n") {
			if s := strings.TrimSpace(ln); s != "" {
				pg.Blocks = append(pg.Blocks, map[string]any{"text": s, "bbox": []float64{0, 0, 0, 0}})
			}
		}
		out = append(out, pg)
	}
	return out
}

func (a *API) renderPDFPage(ctx context.Context, pdf []byte, page int, scale float64) ([]byte, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", "doc.pdf")
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(pdf); err != nil {
		return nil, err
	}
	_ = w.WriteField("page", fmt.Sprintf("%d", page))
	_ = w.WriteField("scale", fmt.Sprintf("%.2f", scale))
	_ = w.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(a.cfg.DocEngineURL, "/")+"/render_page", &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := a.pluginHC.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("docengine status %d: %s", resp.StatusCode, truncStr(string(raw), 160))
	}
	return raw, nil
}

func baseName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	return path.Base(name)
}

func intFromAny(v any, def int) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return int(n)
		}
	}
	return def
}

func floatFromAny(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case int:
		return float64(t)
	case json.Number:
		if f, err := t.Float64(); err == nil {
			return f
		}
	}
	return 0
}

func truncStr(s string, n int) string {
	t, _ := truncateRunesStr(s, n)
	return t
}
