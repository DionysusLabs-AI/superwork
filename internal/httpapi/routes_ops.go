package httpapi

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/audit"
	"superwork/internal/eval"
)

// ---------- memory / credentials / prompts ----------

func (a *API) handleListMemoryStores(c *gin.Context) {
	items, err := a.res.ListMemoryStores(c.Request.Context(), principal(c).TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleCreateMemoryStore(c *gin.Context) {
	var in struct {
		SpaceID     string `json:"space_id"`
		Name        string `json:"name"`
		Scope       string `json:"scope"`
		Description string `json:"description"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	spaceID := uuid.Nil
	if in.SpaceID != "" {
		if id, err := uuid.Parse(in.SpaceID); err == nil {
			spaceID = id
		}
	}
	if spaceID == uuid.Nil {
		var err error
		spaceID, err = a.defaultSpace(c)
		if err != nil {
			a.fail(c, err)
			return
		}
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, spaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	item, err := a.res.CreateMemoryStore(c.Request.Context(), p.TenantID, spaceID, in.Name, in.Scope, in.Description)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(201, item)
}

func (a *API) handleListMemoryItems(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	items, err := a.res.ListMemoryItems(c.Request.Context(), p.TenantID, id, p.UserID)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleAddMemoryItem(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Content string         `json:"content"`
		Meta    map[string]any `json:"meta"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	itemID, err := a.res.AddMemoryItem(c.Request.Context(), p.TenantID, id, p.UserID, in.Content, in.Meta)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(201, gin.H{"id": itemID})
}

func (a *API) handleListCredentials(c *gin.Context) {
	items, err := a.cred.List(c.Request.Context(), principal(c).TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleCreateCredential(c *gin.Context) {
	var in struct {
		SpaceID string         `json:"space_id"`
		Name    string         `json:"name"`
		Scope   string         `json:"scope"`
		Kind    string         `json:"kind"`
		Secret  string         `json:"secret"`
		Meta    map[string]any `json:"meta"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	spaceID := uuid.Nil
	if in.SpaceID != "" {
		if id, err := uuid.Parse(in.SpaceID); err == nil {
			spaceID = id
		}
	}
	if spaceID == uuid.Nil {
		spaceID, _ = a.defaultSpace(c)
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, spaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	kind := in.Kind
	if kind == "" {
		kind = "api_key"
	}
	item, err := a.cred.Create(c.Request.Context(), p.TenantID, spaceID, in.Name, in.Scope, kind, in.Secret, in.Meta)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "credential.create", "credential", item.ID.String(), "ok", map[string]any{"name": item.Name})
	c.JSON(201, item)
}

func (a *API) handleDeleteCredential(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	if err := a.cred.Delete(c.Request.Context(), principal(c).TenantID, id); err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleListPrompts(c *gin.Context) {
	items, err := a.res.ListPrompts(c.Request.Context(), principal(c).TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleCreatePrompt(c *gin.Context) {
	var in struct {
		Key       string         `json:"key"`
		Name      string         `json:"name"`
		Content   string         `json:"content"`
		Variables map[string]any `json:"variables_schema"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	item, err := a.res.CreatePrompt(c.Request.Context(), p.TenantID, nil, in.Key, in.Name, in.Content, in.Variables)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(201, item)
}

// ---------- eval ----------

func (a *API) handleListEvalSets(c *gin.Context) {
	items, err := a.eval.ListSets(c.Request.Context(), principal(c).TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleCreateEvalSet(c *gin.Context) {
	var in struct {
		Name        string           `json:"name"`
		Description string           `json:"description"`
		PackID      string           `json:"pack_id"`
		Cases       []eval.CaseInput `json:"cases"`
	}
	if !bind(c, &in) {
		return
	}
	id, err := a.eval.CreateSet(c.Request.Context(), principal(c).TenantID, in.Name, in.Description, in.PackID, in.Cases)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(201, gin.H{"id": id})
}

func (a *API) handleGetEvalSet(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	set, err := a.eval.GetSet(c.Request.Context(), principal(c).TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, set)
}

func (a *API) handleListEvaluators(c *gin.Context) {
	items, err := a.eval.ListEvaluators(c.Request.Context(), principal(c).TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleCreateEvaluator(c *gin.Context) {
	var in struct {
		Name   string         `json:"name"`
		Kind   string         `json:"kind"`
		Config map[string]any `json:"config"`
	}
	if !bind(c, &in) {
		return
	}
	id, err := a.eval.CreateEvaluator(c.Request.Context(), principal(c).TenantID, in.Name, in.Kind, in.Config)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(201, gin.H{"id": id})
}

func (a *API) handleListEvalTasks(c *gin.Context) {
	items, err := a.eval.ListTasks(c.Request.Context(), principal(c).TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleCreateEvalTask(c *gin.Context) {
	var in eval.TaskInput
	if !bind(c, &in) {
		return
	}
	id, err := a.eval.CreateTask(c.Request.Context(), principal(c), in)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(201, gin.H{"id": id})
}

func (a *API) handleRunEvalTask(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	res, err := a.eval.RunTask(c.Request.Context(), principal(c), id)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "eval.run", "eval_task", id.String(), "ok", nil)
	c.JSON(200, res)
}

func (a *API) handleGetEvalRun(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	var runID, taskID, setID uuid.UUID
	var status string
	var summary []byte
	var started time.Time
	var ended *time.Time
	err := a.st.Pool.QueryRow(c.Request.Context(), `SELECT id,task_id,set_id,status,summary,started_at,ended_at FROM eval_runs WHERE id=$1`, id).Scan(&runID, &taskID, &setID, &status, &summary, &started, &ended)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "评测运行不存在"))
		return
	}
	rows, err := a.st.Pool.Query(c.Request.Context(), `SELECT case_id,passed,score,details FROM eval_results WHERE run_id=$1`, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	defer rows.Close()
	results := []map[string]any{}
	for rows.Next() {
		var cid uuid.UUID
		var passed bool
		var score float64
		var details []byte
		if err := rows.Scan(&cid, &passed, &score, &details); err != nil {
			continue
		}
		results = append(results, map[string]any{"case_id": cid, "passed": passed, "score": score, "details": json.RawMessage(details)})
	}
	_ = p
	c.JSON(200, gin.H{"id": runID, "task_id": taskID, "set_id": setID, "status": status, "summary": json.RawMessage(summary), "started_at": started, "ended_at": ended, "results": results})
}

// ---------- usage / audit / quota / alerts ----------

func (a *API) handleUsageSummary(c *gin.Context) {
	p := principal(c)
	by := c.DefaultQuery("by", "kind")
	items, err := a.quota.Summary(c.Request.Context(), p.TenantID, by, nil, nil)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleUsageTotals(c *gin.Context) {
	tot, err := a.quota.SummaryTotals(c.Request.Context(), principal(c).TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, tot)
}

func (a *API) handleAuditList(c *gin.Context) {
	p := principal(c)
	limit, _ := strconv.Atoi(c.Query("limit"))
	q := audit.ListQuery{Action: c.Query("action"), Limit: limit}
	if s := c.Query("run_id"); s != "" {
		if id, err := uuid.Parse(s); err == nil {
			q.RunID = &id
		}
	}
	items, err := a.aud.List(c.Request.Context(), p.TenantID, q)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleAuditVerify(c *gin.Context) {
	broken, err := a.aud.VerifyChain(c.Request.Context(), principal(c).TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, gin.H{"ok": broken == 0, "first_broken_id": broken})
}

func (a *API) handleGetQuotaPolicies(c *gin.Context) {
	rows, err := a.st.Pool.Query(c.Request.Context(), `SELECT id,scope,scope_id,period,limits,created_at,updated_at FROM quota_policies WHERE tenant_id=$1 ORDER BY created_at DESC`, principal(c).TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var scope, period string
		var scopeID *uuid.UUID
		var limits []byte
		var created, updated time.Time
		if err := rows.Scan(&id, &scope, &scopeID, &period, &limits, &created, &updated); err != nil {
			continue
		}
		items = append(items, map[string]any{"id": id, "scope": scope, "scope_id": scopeID, "period": period, "limits": json.RawMessage(limits), "created_at": created, "updated_at": updated})
	}
	okList(c, items)
}

func (a *API) handlePutQuotaPolicy(c *gin.Context) {
	var in struct {
		Scope   string         `json:"scope"`
		ScopeID string         `json:"scope_id"`
		Period  string         `json:"period"`
		Limits  map[string]any `json:"limits"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	if in.Scope != "space" && in.Scope != "user" {
		in.Scope = "tenant"
	}
	if in.Period != "day" {
		in.Period = "month"
	}
	var scopeID *uuid.UUID
	if in.ScopeID != "" {
		if id, err := uuid.Parse(in.ScopeID); err == nil {
			scopeID = &id
		}
	}
	lj, _ := json.Marshal(in.Limits)
	if in.Scope == "tenant" {
		// tenant-level policy is singleton per period: replace previous definition
		_, _ = a.st.Pool.Exec(c.Request.Context(), `DELETE FROM quota_policies WHERE tenant_id=$1 AND scope='tenant' AND period=$2`, p.TenantID, in.Period)
	}
	var id uuid.UUID
	err := a.st.Pool.QueryRow(c.Request.Context(), `INSERT INTO quota_policies(tenant_id,scope,scope_id,period,limits) VALUES ($1,$2,$3,$4,$5) RETURNING id`, p.TenantID, in.Scope, scopeID, in.Period, lj).Scan(&id)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "quota.put", "quota_policy", id.String(), "ok", map[string]any{"scope": in.Scope, "limits": in.Limits})
	c.JSON(201, gin.H{"id": id})
}

func (a *API) handleListAlertRules(c *gin.Context) {
	items, err := a.res.ListAlertRules(c.Request.Context(), principal(c).TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleCreateAlertRule(c *gin.Context) {
	var in struct {
		Name          string  `json:"name"`
		Metric        string  `json:"metric"`
		Comparator    string  `json:"comparator"`
		Threshold     float64 `json:"threshold"`
		WindowSeconds int     `json:"window_seconds"`
	}
	if !bind(c, &in) {
		return
	}
	id, err := a.res.CreateAlertRule(c.Request.Context(), principal(c).TenantID, in.Name, in.Metric, in.Comparator, in.Threshold, in.WindowSeconds)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(201, gin.H{"id": id})
}

func (a *API) handleListAlerts(c *gin.Context) {
	items, err := a.res.ListAlerts(c.Request.Context(), principal(c).TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

// ---------- packs / license / handoff / system ----------

func (a *API) handleListPacks(c *gin.Context) {
	items, err := a.pack.List(c.Request.Context(), principal(c).TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleInstallPack(c *gin.Context, upgrade bool) {
	var in struct {
		ManifestYAML string            `json:"manifest_yaml"`
		Files        map[string]string `json:"files"`
		Signature    string            `json:"signature"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	res, err := a.pack.Install(c.Request.Context(), p.TenantID, in.ManifestYAML, in.Files, in.Signature, upgrade)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "pack.install", "pack", res.Key, "ok", map[string]any{"version": res.Version, "callables": res.Callables})
	c.JSON(201, res)
}

func (a *API) handleUpgradePack(c *gin.Context) {
	a.handleInstallPack(c, true)
}

func (a *API) handleRollbackPack(c *gin.Context) {
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	res, err := a.pack.Rollback(c.Request.Context(), p.TenantID, c.Param("key"))
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "pack.rollback", "pack", res.Key, "ok", map[string]any{"version": res.Version})
	c.JSON(200, res)
}

func (a *API) handleActivateLicense(c *gin.Context) {
	var in struct {
		License string `json:"license"`
	}
	if !bind(c, &in) {
		return
	}
	res, err := a.lic.Activate(c.Request.Context(), principal(c).TenantID, in.License)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "license.activate", "license", "", "ok", nil)
	c.JSON(200, res)
}

func (a *API) handleLicenseStatus(c *gin.Context) {
	st, err := a.lic.Status(c.Request.Context(), principal(c).TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, st)
}

func (a *API) handleHandoff(c *gin.Context) {
	item, err := a.res.GetHandoff(c.Request.Context(), c.Param("token"))
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, item)
}

func (a *API) handleSystemInfo(c *gin.Context) {
	p := principal(c)
	var users, apps, runs, datasets int
	_ = a.st.Pool.QueryRow(c.Request.Context(), `SELECT (SELECT count(*) FROM users), (SELECT count(*) FROM apps WHERE tenant_id=$1), (SELECT count(*) FROM runs WHERE tenant_id=$1), (SELECT count(*) FROM datasets WHERE tenant_id=$1)`, p.TenantID).Scan(&users, &apps, &runs, &datasets)
	c.JSON(200, gin.H{
		"version": Version, "text_search": map[bool]string{true: "zhparser", false: "bigram_fallback"}[a.know.ChineseFTS()],
		"counts": map[string]any{"users": users, "apps": apps, "runs": runs, "datasets": datasets},
	})
}
