package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"superwork/internal/apperr"
	"superwork/internal/audit"
	"superwork/internal/events"
	"superwork/internal/modelgw"
	"superwork/internal/registry"
	"superwork/internal/run"
	"superwork/internal/toolcenter"
	"superwork/internal/workflow"
)

func (a *API) defaultSpace(c *gin.Context) (uuid.UUID, error) {
	p := principal(c)
	spaces, err := a.id.ListSpaces(c.Request.Context(), p)
	if err != nil {
		return uuid.Nil, err
	}
	if len(spaces) == 0 {
		return uuid.Nil, apperr.New(apperr.CodeValidation, "当前用户没有可用空间")
	}
	return spaces[0].ID, nil
}

// ---------- callables ----------

func (a *API) handleListCallables(c *gin.Context) {
	a.listCallablesByKind(c, c.Query("kind"), "")
}

func (a *API) handleListCallablesFixed(kind string) gin.HandlerFunc {
	return func(c *gin.Context) { a.listCallablesByKind(c, kind, c.Query("kind")) }
}

func (a *API) listCallablesByKind(c *gin.Context, kind, ignore string) {
	p := principal(c)
	scope, err := a.auth.Scope(c.Request.Context(), p)
	if err != nil {
		a.fail(c, err)
		return
	}
	items, err := a.reg.List(c.Request.Context(), p.TenantID, kind, nil)
	if err != nil {
		a.fail(c, err)
		return
	}
	filtered := make([]registry.CallableSummary, 0, len(items))
	for _, it := range items {
		if !scope.IsTenantAdmin {
			allowed := false
			for _, sid := range scope.SpaceIDs {
				if sid == it.SpaceID {
					allowed = true
					break
				}
			}
			if !allowed {
				continue
			}
		}
		filtered = append(filtered, it)
	}
	okList(c, filtered)
}

func (a *API) handleCreateCallable(c *gin.Context) {
	var in struct {
		Kind        string         `json:"kind"`
		Key         string         `json:"key"`
		Title       string         `json:"title"`
		Description string         `json:"description"`
		SpaceID     string         `json:"space_id"`
		Spec        map[string]any `json:"spec"`
		Publish     bool           `json:"publish"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	if len(in.Spec) == 0 && in.Kind == "workflow" {
		in.Spec = map[string]any{"nodes": []any{}, "edges": []any{}}
	}
	spaceID := uuid.Nil
	if in.SpaceID != "" {
		id, err := uuid.Parse(in.SpaceID)
		if err != nil {
			a.fail(c, apperr.New(apperr.CodeValidation, "space_id 非法"))
			return
		}
		spaceID = id
	} else {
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
	call, ver, err := a.reg.Create(c.Request.Context(), p.TenantID, spaceID, in.Kind, in.Key, in.Title, in.Description, in.Spec, in.Publish)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "callable.create", in.Kind, call.ID.String(), "ok", map[string]any{"key": in.Key, "version": ver.Version, "published": in.Publish})
	c.JSON(201, gin.H{"callable": call, "version": ver})
}

func (a *API) handleGetCallable(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	call, versions, err := a.reg.Get(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, call.SpaceID, false); err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, gin.H{"callable": call, "versions": versions})
}

func (a *API) handleAddCallableVersion(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	var in struct {
		Spec    map[string]any `json:"spec"`
		Publish bool           `json:"publish"`
	}
	if !bind(c, &in) {
		return
	}
	call, _, err := a.reg.Get(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, call.SpaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	c2, ver, err := a.reg.Create(c.Request.Context(), p.TenantID, call.SpaceID, call.Kind, call.Key, call.Title, call.Description, in.Spec, in.Publish)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "callable.version.create", call.Kind, c2.ID.String(), "ok", map[string]any{"version": ver.Version, "published": in.Publish})
	c.JSON(201, gin.H{"callable": c2, "version": ver})
}

func (a *API) handlePublishCallableVersion(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	v, err := strconv.Atoi(c.Param("v"))
	if err != nil || v <= 0 {
		a.fail(c, apperr.New(apperr.CodeValidation, "非法版本号"))
		return
	}
	p := principal(c)
	call, _, err := a.reg.Get(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, call.SpaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	updated, err := a.reg.Publish(c.Request.Context(), p.TenantID, id, v)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "callable.publish", call.Kind, call.ID.String(), "ok", map[string]any{"version": v})
	c.JSON(200, updated)
}

func (a *API) handleImportSkillMD(c *gin.Context) {
	var in struct {
		Content string `json:"content"`
		SpaceID string `json:"space_id"`
	}
	if !bind(c, &in) {
		return
	}
	content := strings.TrimSpace(in.Content)
	name, desc, body := "", "", content
	if strings.HasPrefix(content, "---") {
		parts := strings.SplitN(content, "---", 3)
		if len(parts) >= 3 {
			fm := map[string]any{}
			if err := yaml.Unmarshal([]byte(parts[1]), &fm); err == nil {
				name, _ = fm["name"].(string)
				desc, _ = fm["description"].(string)
				body = strings.TrimSpace(parts[2])
			}
		}
	}
	if name == "" {
		a.fail(c, apperr.New(apperr.CodeValidation, "SKILL.md 缺少 front matter name"))
		return
	}
	key := slugify(name)
	p := principal(c)
	spaceID := uuid.Nil
	if in.SpaceID != "" {
		id, err := uuid.Parse(in.SpaceID)
		if err == nil {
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
	spec := map[string]any{"description": desc, "instruction": body, "steps": []any{}, "source": "SKILL.md"}
	call, ver, err := a.reg.Create(c.Request.Context(), p.TenantID, spaceID, "skill", key, name, desc, spec, true)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(201, gin.H{"callable": call, "version": ver})
}

func slugify(s string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			sb.WriteRune(r)
		case r == ' ' || r == '_' || r == '-' || r == '.':
			if sb.Len() > 0 && !strings.HasSuffix(sb.String(), ".") && !strings.HasSuffix(sb.String(), "-") {
				sb.WriteByte('-')
			}
		}
	}
	out := strings.Trim(sb.String(), "-")
	if out == "" {
		out = "skill"
	}
	return out
}

func (a *API) handleWorkflowNodeTypes(c *gin.Context) {
	okList(c, workflow.NodeTypes)
}

// ---------- tools ----------

func (a *API) handleListTools(c *gin.Context) {
	p := principal(c)
	items, err := a.tc.ListTools(c.Request.Context(), p.TenantID, nil)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleImportOpenAPI(c *gin.Context) {
	var in struct {
		SpaceID  string         `json:"space_id"`
		Document map[string]any `json:"document"`
		Effect   string         `json:"effect"`
		Approval string         `json:"approval"`
		BaseURL  string         `json:"base_url"`
		Prefix   string         `json:"prefix"`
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
	items, err := a.tc.ImportOpenAPI(c.Request.Context(), p, spaceID, in.Document, toolcenter.ImportOptions{Effect: in.Effect, Approval: in.Approval, BaseURL: in.BaseURL, Prefix: in.Prefix})
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "tool.import_openapi", "tool", in.Prefix, "ok", map[string]any{"count": len(items)})
	c.JSON(201, gin.H{"items": items, "count": len(items)})
}

func (a *API) handleConnectMCP(c *gin.Context) {
	var in struct {
		SpaceID   string `json:"space_id"`
		ServerURL string `json:"server_url"`
		Prefix    string `json:"prefix"`
		Effect    string `json:"effect"`
		Approval  string `json:"approval"`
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
	items, err := a.tc.ConnectMCP(c.Request.Context(), p, spaceID, in.ServerURL, in.Prefix, in.Effect, in.Approval)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(201, gin.H{"items": items, "count": len(items)})
}

// ---------- runs ----------

func (a *API) handleCreateRun(c *gin.Context) {
	var in run.CreateRunInput
	if !bind(c, &in) {
		return
	}
	r, err := a.runs.CreateRun(c.Request.Context(), principal(c), in)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(201, r)
}

func (a *API) handleListRuns(c *gin.Context) {
	p := principal(c)
	limit, _ := strconv.Atoi(c.Query("limit"))
	var appID *uuid.UUID
	if s := c.Query("app_id"); s != "" {
		if id, err := uuid.Parse(s); err == nil {
			appID = &id
		}
	}
	items, err := a.runs.ListRuns(c.Request.Context(), p.TenantID, c.Query("status"), appID, limit)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleGetRun(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	r, err := a.runs.GetRun(c.Request.Context(), principal(c).TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, r)
}

func (a *API) handleListRunEvents(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if _, err := a.runs.GetRun(c.Request.Context(), p.TenantID, id); err != nil {
		a.fail(c, err)
		return
	}
	after, _ := strconv.Atoi(c.Query("after"))
	evs, err := events.List(c.Request.Context(), a.st, id, after)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, evs)
}

func (a *API) handleRunEventsSSE(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if _, err := a.runs.GetRun(c.Request.Context(), p.TenantID, id); err != nil {
		a.fail(c, err)
		return
	}
	after, _ := strconv.Atoi(c.GetHeader("Last-Event-ID"))
	if after == 0 {
		after, _ = strconv.Atoi(c.Query("after"))
	}
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	flusher, _ := c.Writer.(http.Flusher)
	deadline := time.Now().Add(5 * time.Minute)
	for {
		evs, err := events.List(c.Request.Context(), a.st, id, after)
		if err != nil {
			return
		}
		for _, ev := range evs {
			data, _ := json.Marshal(ev)
			fmt.Fprintf(c.Writer, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.Type, data)
			after = ev.Seq
		}
		if flusher != nil {
			flusher.Flush()
		}
		r, err := a.runs.GetRun(c.Request.Context(), p.TenantID, id)
		if err == nil && (r.Status == "succeeded" || r.Status == "failed" || r.Status == "cancelled" || r.Status == "waiting_approval" || r.Status == "waiting_input") && len(evs) == 0 {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		select {
		case <-c.Request.Context().Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (a *API) handleCancelRun(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	r, err := a.runs.CancelRun(c.Request.Context(), principal(c), id)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "run.cancel", "run", id.String(), "ok", nil)
	c.JSON(200, r)
}

func (a *API) handleSubmitInput(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		NodeID string `json:"node_id"`
		Value  any    `json:"value"`
	}
	if !bind(c, &in) {
		return
	}
	r, err := a.runs.SubmitInput(c.Request.Context(), principal(c), id, in.NodeID, in.Value)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, r)
}

func (a *API) handleResumeRun(c *gin.Context) {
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
	if r.Status != "paused" && r.Status != "queued" && r.Status != "waiting_input" {
		a.fail(c, apperr.New(apperr.CodeConflict, "当前状态不可恢复: "+r.Status))
		return
	}
	_, _ = a.st.Pool.Exec(c.Request.Context(), `UPDATE runs SET status='queued', updated_at=now() WHERE id=$1`, id)
	a.runs.EnqueueResume(c.Request.Context(), id)
	r, _ = a.runs.GetRun(c.Request.Context(), p.TenantID, id)
	c.JSON(200, r)
}

func (a *API) handleRunApprove(c *gin.Context) {
	a.decideRunApproval(c, true)
}
func (a *API) handleRunReject(c *gin.Context) {
	a.decideRunApproval(c, false)
}

func (a *API) decideRunApproval(c *gin.Context, approve bool) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Comment string `json:"comment"`
	}
	_ = c.ShouldBindJSON(&in)
	p := principal(c)
	r, err := a.runs.GetRun(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	apID, err := a.runs.PendingApprovalForRun(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, r.SpaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	ap, err := a.appr.Decide(c.Request.Context(), p.TenantID, apID, p.UserID, approve, in.Comment)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.runs.HandleApprovalDecision(c.Request.Context(), ap)
	a.audit(c, "approval.decide", "approval", ap.ID.String(), "ok", map[string]any{"approve": approve})
	updated, _ := a.runs.GetRun(c.Request.Context(), p.TenantID, id)
	c.JSON(200, gin.H{"approval": ap, "run": updated})
}

func (a *API) handleReplayRun(c *gin.Context) {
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
	evs, _ := events.List(c.Request.Context(), a.st, id, 0)
	logs, _ := a.aud.List(c.Request.Context(), p.TenantID, audit.ListQuery{RunID: &id, Limit: 200})
	c.JSON(200, gin.H{"run": r, "events": evs, "audit": logs})
}

// ---------- approvals ----------

func (a *API) handleListApprovals(c *gin.Context) {
	p := principal(c)
	items, err := a.appr.List(c.Request.Context(), p.TenantID, c.Query("status"), 100)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleGetApproval(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	ap, err := a.appr.Get(c.Request.Context(), principal(c).TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, ap)
}

func (a *API) handleDecideApproval(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Approve bool   `json:"approve"`
		Comment string `json:"comment"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	ap, err := a.appr.Get(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	// permission check against associated space
	if ap.RunID != nil {
		if r, rerr := a.runs.GetRun(c.Request.Context(), p.TenantID, *ap.RunID); rerr == nil {
			if err := a.auth.OnSpace(c.Request.Context(), p, r.SpaceID, true); err != nil {
				a.fail(c, err)
				return
			}
		}
	}
	var payload map[string]any
	_ = json.Unmarshal(ap.Payload, &payload)
	var result any
	updated, err := a.appr.Decide(c.Request.Context(), p.TenantID, id, p.UserID, in.Approve, in.Comment)
	if err != nil {
		a.fail(c, err)
		return
	}
	switch ap.Kind {
	case "tool_write":
		a.runs.HandleApprovalDecision(c.Request.Context(), updated)
		if updated.RunID != nil {
			result, _ = a.runs.GetRun(c.Request.Context(), p.TenantID, *updated.RunID)
		}
	case "app_publish":
		if in.Approve {
			appID, _ := uuid.Parse(fmt.Sprint(payload["app_id"]))
			if appID == uuid.Nil {
				a.fail(c, apperr.New(apperr.CodeValidation, "审批载荷缺少 app_id"))
				return
			}
			app, perr := a.apps.PublishNow(c.Request.Context(), p.TenantID, appID, p.UserID, &updated.ID)
			if perr != nil {
				a.fail(c, perr)
				return
			}
			result = app
		}
	case "app_archive":
		if in.Approve {
			appID, _ := uuid.Parse(fmt.Sprint(payload["app_id"]))
			if appID != uuid.Nil {
				app, perr := a.apps.ArchiveNow(c.Request.Context(), p.TenantID, appID, p.UserID, &updated.ID)
				if perr != nil {
					a.fail(c, perr)
					return
				}
				result = app
			}
		}
	}
	a.audit(c, "approval.decide", "approval", updated.ID.String(), "ok", map[string]any{"approve": in.Approve, "kind": updated.Kind})
	c.JSON(200, gin.H{"approval": updated, "result": result})
}

// ---------- sessions & portal ----------

func (a *API) handleListSessions(c *gin.Context) {
	p := principal(c)
	var appID *uuid.UUID
	if s := c.Query("app_id"); s != "" {
		if id, err := uuid.Parse(s); err == nil {
			appID = &id
		}
	}
	items, err := a.res.ListSessions(c.Request.Context(), p, appID)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleGetSession(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	sess, err := a.res.GetSession(c.Request.Context(), principal(c), id)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, sess)
}

func (a *API) handlePortalApps(c *gin.Context) {
	items, err := a.res.ListPortalApps(c.Request.Context(), principal(c))
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handlePortalCreateSession(c *gin.Context) {
	appID, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Title string `json:"title"`
	}
	_ = c.ShouldBindJSON(&in)
	sess, err := a.res.CreateSession(c.Request.Context(), principal(c), appID, in.Title)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(201, sess)
}

func (a *API) handlePortalSendMessage(c *gin.Context) {
	sessionID, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Text string `json:"text"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	sess, err := a.res.GetSession(c.Request.Context(), p, sessionID)
	if err != nil {
		a.fail(c, err)
		return
	}
	appID, _ := uuid.Parse(fmt.Sprint(sess["app_id"]))
	r, err := a.runs.CreateRun(c.Request.Context(), p, run.CreateRunInput{
		AppID:     &appID,
		SessionID: &sessionID,
		Input:     map[string]any{"input": in.Text},
	})
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(201, gin.H{"session_id": sessionID, "run": r})
}

// ---------- chat preview / debug ----------

func (a *API) handleDebugApp(c *gin.Context) {
	appID, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Input map[string]any `json:"input"`
	}
	_ = c.ShouldBindJSON(&in)
	if in.Input == nil {
		in.Input = map[string]any{}
	}
	p := principal(c)
	r, err := a.runs.CreateRun(c.Request.Context(), p, run.CreateRunInput{AppID: &appID, Input: in.Input, AllowDraft: true})
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(201, r)
}

var _ = modelgw.Text
