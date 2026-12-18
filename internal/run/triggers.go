package run

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/audit"
	"superwork/internal/identity"
	"superwork/internal/store"
)

// TriggerWebhook executes a published app via a webhook trigger. The trigger token
// (config.token) is required when configured.
func (s *Service) TriggerWebhook(ctx context.Context, appKey string, triggerID uuid.UUID, token string, body map[string]any) (*Run, error) {
	var appID, tenantID, spaceID, createdBy uuid.UUID
	var status string
	err := s.st.Pool.QueryRow(ctx, `SELECT id,tenant_id,space_id,status,COALESCE(created_by, '00000000-0000-0000-0000-000000000000'::uuid) FROM apps WHERE key=$1`, appKey).
		Scan(&appID, &tenantID, &spaceID, &status, &createdBy)
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "应用不存在")
	}
	if err != nil {
		return nil, err
	}
	if status != "published" {
		return nil, apperr.New(apperr.CodeConflict, "应用尚未发布，不能触发")
	}
	var kind string
	var enabled bool
	var cfgRaw []byte
	err = s.st.Pool.QueryRow(ctx, `SELECT kind,enabled,config FROM app_triggers WHERE id=$1 AND app_id=$2`, triggerID, appID).Scan(&kind, &enabled, &cfgRaw)
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "触发器不存在")
	}
	if err != nil {
		return nil, err
	}
	if kind != "webhook" || !enabled {
		return nil, apperr.New(apperr.CodeConflict, "触发器未启用或类型不是 webhook")
	}
	cfg := map[string]any{}
	_ = json.Unmarshal(cfgRaw, &cfg)
	if want, _ := cfg["token"].(string); want != "" && want != token {
		return nil, apperr.New(apperr.CodeUnauthenticated, "webhook 令牌无效")
	}
	if body == nil {
		body = map[string]any{}
	}
	if _, ok := body["input"]; !ok {
		if t, ok := body["text"].(string); ok && t != "" {
			body["input"] = t
		}
	}
	if createdBy == uuid.Nil {
		return nil, apperr.New(apperr.CodeValidation, "应用缺少创建者，无法以系统身份触发")
	}
	_ = spaceID
	p := &identity.Principal{UserID: createdBy, TenantID: tenantID, Email: "trigger@system", TenantRole: "admin", Scopes: []string{"*"}}
	_, _ = s.st.Pool.Exec(ctx, `UPDATE app_triggers SET last_run_at=now() WHERE id=$1`, triggerID)
	r, err := s.CreateRun(ctx, p, CreateRunInput{AppID: &appID, Input: body})
	if err != nil {
		return nil, err
	}
	if s.audit != nil {
		_ = s.audit.Log(ctx, audit.LogInput{TenantID: tenantID, Actor: "trigger@system", ActorType: "system", Action: "trigger.webhook", Resource: "trigger", ResourceID: triggerID.String(), RunID: &r.ID, Meta: map[string]any{"app": appKey}})
	}
	return r, nil
}

// RunDueTriggers fires schedule triggers whose next_run_at is due (called by the sweeper).
func (s *Service) RunDueTriggers(ctx context.Context) {
	rows, err := s.st.Pool.Query(ctx, `SELECT t.id, t.app_id, t.config, a.tenant_id, COALESCE(a.created_by, '00000000-0000-0000-0000-000000000000'::uuid)
		FROM app_triggers t JOIN apps a ON a.id=t.app_id
		WHERE t.kind='schedule' AND t.enabled=true AND a.status='published' AND (t.next_run_at IS NULL OR t.next_run_at <= now())
		ORDER BY t.next_run_at NULLS FIRST LIMIT 20`)
	if err != nil {
		return
	}
	type due struct {
		id        uuid.UUID
		appID     uuid.UUID
		cfg       []byte
		tenantID  uuid.UUID
		createdBy uuid.UUID
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.appID, &d.cfg, &d.tenantID, &d.createdBy); err == nil {
			list = append(list, d)
		}
	}
	rows.Close()
	for _, d := range list {
		cfg := map[string]any{}
		_ = json.Unmarshal(d.cfg, &cfg)
		interval := 300
		if v, ok := cfg["interval_seconds"].(float64); ok && v >= 10 {
			interval = int(v)
		}
		_, _ = s.st.Pool.Exec(ctx, `UPDATE app_triggers SET last_run_at=now(), next_run_at=now() + make_interval(secs => $2) WHERE id=$1`, d.id, interval)
		if d.createdBy == uuid.Nil {
			continue
		}
		input := map[string]any{}
		if m, ok := cfg["input"].(map[string]any); ok {
			for k, v := range m {
				input[k] = v
			}
		} else {
			input["input"] = "定时触发"
		}
		p := &identity.Principal{UserID: d.createdBy, TenantID: d.tenantID, Email: "scheduler@system", TenantRole: "admin", Scopes: []string{"*"}}
		if _, err := s.CreateRun(ctx, p, CreateRunInput{AppID: &d.appID, Input: input}); err != nil {
			_ = s.audit.Log(ctx, audit.LogInput{TenantID: d.tenantID, Actor: "scheduler@system", ActorType: "system", Action: "trigger.schedule.error", Resource: "trigger", ResourceID: d.id.String(), Result: "error", Meta: map[string]any{"error": err.Error()}})
		}
	}
}

// EscalateStaleApprovals marks pending approvals older than threshold and records alerts/audit.
func (s *Service) EscalateStaleApprovals(ctx context.Context, after time.Duration) {
	if after <= 0 {
		return
	}
	rows, err := s.st.Pool.Query(ctx, `UPDATE approvals SET escalated_at=now(), updated_at=now()
		WHERE status='pending' AND escalated_at IS NULL AND created_at < now() - make_interval(secs => $1)
		RETURNING id, tenant_id, summary, run_id`, after.Seconds())
	if err != nil {
		return
	}
	type esc struct {
		id       uuid.UUID
		tenantID uuid.UUID
		summary  string
		runID    *uuid.UUID
	}
	var list []esc
	for rows.Next() {
		var e esc
		if err := rows.Scan(&e.id, &e.tenantID, &e.summary, &e.runID); err == nil {
			list = append(list, e)
		}
	}
	rows.Close()
	for _, e := range list {
		_, _ = s.st.Pool.Exec(ctx, `INSERT INTO alerts(tenant_id, status, value, message) VALUES ($1,'firing',0,$2)`, e.tenantID, "审批超时升级："+e.summary)
		if s.audit != nil {
			_ = s.audit.Log(ctx, audit.LogInput{TenantID: e.tenantID, Actor: "system", ActorType: "system", Action: "approval.escalated", Resource: "approval", ResourceID: e.id.String(), RunID: e.runID, Meta: map[string]any{"summary": e.summary, "threshold_sec": int(after.Seconds())}})
		}
	}
}
