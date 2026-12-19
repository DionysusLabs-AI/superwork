package httpapi

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/apps"
	"superwork/internal/audit"
	"superwork/internal/capability"
	"superwork/internal/registry"
)

// ---------- user preference: 专业模式（仅 UI 偏好，不参与鉴权） ----------

func (a *API) handleUpdatePreferences(c *gin.Context) {
	var in struct {
		ProMode *bool `json:"pro_mode"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	if in.ProMode == nil {
		a.fail(c, apperr.New(apperr.CodeValidation, "缺少 pro_mode"))
		return
	}
	if err := a.caps.SetProMode(c.Request.Context(), p.UserID, *in.ProMode); err != nil {
		a.fail(c, err)
		return
	}
	caps, _ := a.caps.Resolve(c.Request.Context(), p.UserID, p.TenantID)
	c.JSON(200, gin.H{"pro_mode": *in.ProMode, "capabilities": caps})
}

// ---------- tenant feature switches (admin) ----------

func (a *API) handleGetFeatures(c *gin.Context) {
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	feat, err := a.caps.TenantFeatures(c.Request.Context(), p.TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, gin.H{"features": feat, "sandbox_configured": a.cfg.SandboxURL != ""})
}

func (a *API) handleUpdateFeatures(c *gin.Context) {
	var in struct {
		Features map[string]bool `json:"features"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	if len(in.Features) == 0 {
		a.fail(c, apperr.New(apperr.CodeValidation, "features 不能为空"))
		return
	}
	allowed := map[string]bool{"code_enabled": true, "claw_enabled": true, "multi_agent_enabled": true}
	for k := range in.Features {
		if !allowed[k] {
			a.fail(c, apperr.New(apperr.CodeValidation, "不支持的开关: "+k))
			return
		}
	}
	feat, err := a.caps.UpdateFeatures(c.Request.Context(), p.TenantID, in.Features)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "tenant.features.update", "tenant", p.TenantID.String(), "ok", map[string]any{"features": in.Features})
	c.JSON(200, gin.H{"features": feat, "sandbox_configured": a.cfg.SandboxURL != ""})
}

// ---------- code sandbox status ----------

func (a *API) handleCodeStatus(c *gin.Context) {
	p := principal(c)
	caps, err := a.caps.Resolve(c.Request.Context(), p.UserID, p.TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	rows, _ := a.st.Pool.Query(c.Request.Context(), `SELECT action, result, COALESCE(run_id,'00000000-0000-0000-0000-000000000000'::uuid), meta, created_at
		FROM audit_logs WHERE tenant_id=$1 AND action='code.execute' ORDER BY created_at DESC LIMIT 12`, p.TenantID)
	recent := []map[string]any{}
	if rows != nil {
		defer rows.Close()
		for rows.Next() {
			var action, result string
			var runID uuid.UUID
			var meta []byte
			var ts time.Time
			if err := rows.Scan(&action, &result, &runID, &meta, &ts); err == nil {
				recent = append(recent, map[string]any{"action": action, "result": result, "run_id": runID.String(), "meta": json.RawMessage(meta), "time": ts})
			}
		}
	}
	c.JSON(200, gin.H{
		"code_enabled": caps.Features.CodeEnabled, "claw_enabled": caps.Features.ClawEnabled,
		"multi_agent_enabled": caps.Features.MultiAgentEnabled, "sandbox_configured": a.cfg.SandboxURL != "",
		"available": caps.Code, "can_manage": caps.Admin, "recent": recent,
		"limits": map[string]any{"timeout_ms_default": 10000, "timeout_ms_max": 30000, "output_bytes": 65536, "artifact_bytes": 20 << 20, "mem_mb": 512, "pids": 64, "network": "none"},
	})
}

// ---------- workbench quick start ----------

func (a *API) ensurePackInstalled(ctx context.Context, tenantID uuid.UUID, key string) error {
	var n int
	_ = a.st.Pool.QueryRow(ctx, `SELECT count(*) FROM packs WHERE tenant_id=$1 AND key=$2`, tenantID, key).Scan(&n)
	if n > 0 {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(a.cfg.PacksDir, key, "pack.yaml"))
	if err != nil {
		return apperr.New(apperr.CodeNotFound, "内置场景包缺失: "+key)
	}
	if _, ierr := a.pack.Install(ctx, tenantID, string(raw), map[string]string{"_catalog_dir": filepath.Join(a.cfg.PacksDir, key)}, "", false); ierr != nil {
		if ae, ok := ierr.(*apperr.E); ok && ae.Code == apperr.CodeConflict {
			return nil
		}
		return ierr
	}
	return nil
}

func detectScenario(prompt string) string {
	p := strings.ToLower(prompt)
	switch {
	case strings.Contains(p, "合同"):
		return "contract_review"
	case strings.Contains(p, "招投标"), strings.Contains(p, "招标"), strings.Contains(p, "投标"), strings.Contains(p, "清标"):
		return "bidding"
	case strings.Contains(p, "agent"), strings.Contains(p, "工具"), strings.Contains(p, "跨系统"), strings.Contains(p, "erp"), strings.Contains(p, "工单"):
		return "agent"
	case strings.Contains(p, "知识"), strings.Contains(p, "问答"), strings.Contains(p, "制度"), strings.Contains(p, "报销"), strings.Contains(p, "客服"):
		return "kb_qa"
	default:
		return "kb_qa"
	}
}

func (a *API) handleWorkbenchQuickStart(c *gin.Context) {
	var in struct {
		Scenario string `json:"scenario"`
		Prompt   string `json:"prompt"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	ctx := c.Request.Context()
	caps, err := a.caps.Resolve(ctx, p.UserID, p.TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	if !caps.Builder {
		a.fail(c, apperr.New(apperr.CodeForbidden, "当前账号没有创建应用的权限，请使用 AgentPortal 或联系管理员"))
		return
	}
	spaceID, err := a.defaultSpace(c)
	if err != nil {
		a.fail(c, err)
		return
	}
	prompt := strings.TrimSpace(in.Prompt)
	if len([]rune(prompt)) > 4000 {
		prompt = string([]rune(prompt)[:4000])
	}
	scenario := strings.TrimSpace(in.Scenario)
	if scenario == "" || scenario == "auto" || scenario == "smart" {
		scenario = detectScenario(prompt)
	}
	suffix := strings.ToLower(uuid.NewString()[:6])
	var app *apps.App
	switch scenario {
	case "contract_review":
		if err := a.ensurePackInstalled(ctx, p.TenantID, "contract-review"); err != nil {
			a.fail(c, err)
			return
		}
		pr := "你是合同审查助手。逐条比对送审合同与范本，识别实质性变更并标注风险等级（高/中/低），引用原文条款。"
		if prompt != "" {
			pr += "\n用户补充要求：" + prompt
		}
		app, err = a.apps.CreateApp(ctx, p, apps.AppInput{
			Key: "contract-" + suffix, Name: "合同审查助手", Description: promptOr(prompt, "合同审查比对"), Kind: "workflow", SpaceID: spaceID.String(),
			CallableRef: "workflow://contract.review",
			Config: map[string]any{"model": "", "prompt": pr, "welcome": "上传或粘贴送审合同，开始审查", "examples": []string{"比对付款期限与违约金条款"}, "knowledge": []string{}},
		})
	case "bidding":
		if err := a.ensurePackInstalled(ctx, p.TenantID, "bidding"); err != nil {
			a.fail(c, err)
			return
		}
		pr := "你是招投标复核助手。独立复算基准价与得分，围串标只输出可解释线索，不确定项转人工。"
		if prompt != "" {
			pr += "\n用户补充要求：" + prompt
		}
		app, err = a.apps.CreateApp(ctx, p, apps.AppInput{
			Key: "bidding-" + suffix, Name: "招投标复核助手", Description: promptOr(prompt, "招投标审查与清标复核"), Kind: "workflow", SpaceID: spaceID.String(),
			CallableRef: "workflow://bidding.pipeline",
			Config: map[string]any{"model": "", "prompt": pr, "welcome": "输入项目与报价信息，开始复核", "examples": []string{"复核某高速公路标段评标"} },
		})
	case "agent":
		if !caps.MultiAgent {
			// multi_agent flag only affects multi-agent mode; agent is always allowed for builders.
		}
		key := "assistant." + suffix
		instruction := "你是企业业务助手，请先明确目标，再在可用工具范围内协助完成任务；涉及写操作会等待审批。"
		if prompt != "" {
			instruction += " " + prompt
		}
		spec := map[string]any{"description": promptOr(prompt, "跨系统业务助手"), "instruction": instruction, "model": "", "allowed_callables": []string{}}
		if _, _, cerr := a.reg.Create(ctx, p.TenantID, spaceID, "agent", key, "业务助手", spec["description"].(string), spec, true); cerr != nil {
			a.fail(c, cerr)
			return
		}
		app, err = a.apps.CreateApp(ctx, p, apps.AppInput{
			Key: "assistant-" + suffix, Name: "业务助手", Description: promptOr(prompt, "跨系统业务助手"), Kind: "agent", SpaceID: spaceID.String(),
			CallableRef: "agent://" + key,
			Config: map[string]any{"model": "", "prompt": instruction, "welcome": "你好，我是业务助手，请说明你要完成的任务", "examples": []string{"帮我查一下订单状态"}, "knowledge": []string{}},
		})
	case "blank":
		app, err = a.apps.CreateApp(ctx, p, apps.AppInput{
			Key: "app-" + suffix, Name: "未命名应用", Description: promptOr(prompt, ""), Kind: "standard", SpaceID: spaceID.String(),
			Config: map[string]any{"model": "", "prompt": prompt, "welcome": "你好，请问有什么可以帮你？", "examples": []string{}, "knowledge": []string{}},
		})
	default:
		scenario = "kb_qa"
		pr := "你是企业制度问答助手。仅依据知识库资料用中文回答，并使用 [1]、[2] 这样的编号引用来源；资料不足时明确说明。"
		if prompt != "" {
			pr += "\n用户补充要求：" + prompt
		}
		app, err = a.apps.CreateApp(ctx, p, apps.AppInput{
			Key: "qa-" + suffix, Name: "制度问答助手", Description: promptOr(prompt, "基于知识库的制度问答"), Kind: "standard", SpaceID: spaceID.String(),
			Config: map[string]any{"model": "", "prompt": pr, "welcome": "你好，我是制度问答助手，请问你想了解哪项制度？", "examples": []string{"报销流程是什么？", "合同审批需要哪些材料？"}, "knowledge": []string{}},
		})
	}
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "workbench.quick_start", "app", app.ID.String(), "ok", map[string]any{"scenario": scenario, "prompt": truncate(prompt, 120)})
	c.JSON(201, gin.H{"scenario": scenario, "app": app, "next": "/apps/" + app.ID.String()})
}

func promptOr(prompt, def string) string {
	if strings.TrimSpace(prompt) != "" {
		return prompt
	}
	return def
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

func (a *API) handleDeleteTriggerPlaceholder() {}

// ---------- run artifacts ----------

func (a *API) handleListRunArtifacts(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	r, err := a.runs.GetRun(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, r.SpaceID, false); err != nil {
		a.fail(c, err)
		return
	}
	rows, err := a.st.Pool.Query(c.Request.Context(), `SELECT id,source,name,mime,size,sha256,created_at FROM run_artifacts WHERE run_id=$1 AND tenant_id=$2 ORDER BY created_at`, id, p.TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var aid uuid.UUID
		var source, name, mime, sha string
		var size int64
		var ts time.Time
		if err := rows.Scan(&aid, &source, &name, &mime, &size, &sha, &ts); err == nil {
			out = append(out, map[string]any{"id": aid, "source": source, "name": name, "mime": mime, "size": size, "sha256": sha, "created_at": ts,
				"download": "/api/v1/runs/" + id.String() + "/artifacts/" + aid.String() + "/download"})
		}
	}
	c.JSON(200, gin.H{"items": out})
}

func (a *API) handleDownloadRunArtifact(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	aid, ok := parseID(c, "aid")
	if !ok {
		return
	}
	p := principal(c)
	r, err := a.runs.GetRun(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, r.SpaceID, false); err != nil {
		a.fail(c, err)
		return
	}
	var name, mime, key string
	err = a.st.Pool.QueryRow(c.Request.Context(), `SELECT name,mime,s3_key FROM run_artifacts WHERE id=$1 AND run_id=$2 AND tenant_id=$3`, aid, id, p.TenantID).Scan(&name, &mime, &key)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "产物不存在"))
		return
	}
	if a.obj == nil {
		a.fail(c, apperr.New(apperr.CodeInternal, "对象存储不可用"))
		return
	}
	data, err := a.obj.Get(c.Request.Context(), key)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeInternal, "读取产物失败"))
		return
	}
	if mime == "" {
		mime = "application/octet-stream"
	}
	c.Header("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
	c.Data(200, mime, data)
}

// ---------- publish gate helpers ----------

// appNeedsCodeApproval returns true for apps containing code execution capability; such apps
// always require publish approval regardless of the tenant's general publish-approval switch.
func (a *API) appNeedsCodeApproval(ctx context.Context, tenantID uuid.UUID, app *apps.App) bool {
	cfg := map[string]any{}
	_ = json.Unmarshal(app.Config, &cfg)
	if ci, _ := cfg["code_interpreter"].(bool); ci {
		return true
	}
	if app.CallableRef == "" {
		return false
	}
	call, ver, err := a.reg.Resolve(ctx, tenantID, app.CallableRef)
	if err != nil {
		return false
	}
	var sp map[string]any
	_ = json.Unmarshal(ver.Spec, &sp)
	if call.Kind == "workflow" && specHasPythonCode(sp) {
		return true
	}
	if call.Kind == "agent" {
		if arr, ok := sp["builtin_tools"].([]any); ok {
			for _, raw := range arr {
				if s, ok := raw.(string); ok && strings.TrimPrefix(s, "builtin://") == "python" {
					return true
				}
			}
		}
	}
	return false
}

func specHasPythonCode(spec map[string]any) bool {
	nodes, _ := spec["nodes"].([]any)
	for _, raw := range nodes {
		n, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if t, _ := n["type"].(string); t != "code" {
			continue
		}
		cfg, _ := n["config"].(map[string]any)
		if cfg == nil {
			continue
		}
		if lang, _ := cfg["language"].(string); lang == "python" {
			return true
		}
		if code, _ := cfg["code"].(string); strings.TrimSpace(code) != "" {
			return true
		}
	}
	return false
}

// compile-time reference to keep capability/audit imports aligned with usage in this file.
var _ = capability.Features{}
var _ = audit.LogInput{}
var _ registry.Callable
