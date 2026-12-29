package resources

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/authz"
	"superwork/internal/identity"
	"superwork/internal/store"
)

type Service struct {
	st   *store.Store
	auth *authz.Service
}

func New(st *store.Store, auth *authz.Service) *Service { return &Service{st: st, auth: auth} }

// ---------- memory stores ----------

func (s *Service) CreateMemoryStore(ctx context.Context, tenantID, spaceID uuid.UUID, name, scope, desc string) (map[string]any, error) {
	if name == "" {
		return nil, apperr.New(apperr.CodeValidation, "记忆库名称不能为空")
	}
	if scope != "user" {
		scope = "app"
	}
	var id uuid.UUID
	var created time.Time
	err := s.st.Pool.QueryRow(ctx, `INSERT INTO memory_stores(tenant_id,space_id,name,scope,description) VALUES ($1,$2,$3,$4,$5) RETURNING id,created_at`, tenantID, spaceID, name, scope, desc).Scan(&id, &created)
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": id, "name": name, "scope": scope, "description": desc, "space_id": spaceID, "created_at": created}, nil
}

func (s *Service) ListMemoryStores(ctx context.Context, tenantID uuid.UUID) ([]map[string]any, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT m.id,m.name,m.scope,m.description,m.space_id,m.created_at,(SELECT count(*) FROM memory_items i WHERE i.store_id=m.id) FROM memory_stores m WHERE m.tenant_id=$1 ORDER BY m.created_at DESC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, spaceID uuid.UUID
		var name, scope, desc string
		var created time.Time
		var count int
		if err := rows.Scan(&id, &name, &scope, &desc, &spaceID, &created, &count); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "name": name, "scope": scope, "description": desc, "space_id": spaceID, "created_at": created, "item_count": count})
	}
	return out, rows.Err()
}

func (s *Service) AddMemoryItem(ctx context.Context, tenantID, storeID, userID uuid.UUID, content string, meta map[string]any) (uuid.UUID, error) {
	if strings.TrimSpace(content) == "" {
		return uuid.Nil, apperr.New(apperr.CodeValidation, "记忆内容不能为空")
	}
	var n int
	if err := s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM memory_stores WHERE id=$1 AND tenant_id=$2`, storeID, tenantID).Scan(&n); err != nil || n == 0 {
		return uuid.Nil, apperr.New(apperr.CodeNotFound, "记忆库不存在")
	}
	mj, _ := json.Marshal(meta)
	// enforce scope: user scope filters by user; app scope ignores user
	var id uuid.UUID
	err := s.st.Pool.QueryRow(ctx, `INSERT INTO memory_items(store_id,tenant_id,user_id,content,meta) VALUES ($1,$2,$3,$4,$5) RETURNING id`, storeID, tenantID, userID, content, mj).Scan(&id)
	return id, err
}

func (s *Service) ListMemoryItems(ctx context.Context, tenantID, storeID, userID uuid.UUID) ([]map[string]any, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT i.id,i.content,i.meta,i.user_id,i.created_at FROM memory_items i JOIN memory_stores m ON m.id=i.store_id
		WHERE i.store_id=$1 AND i.tenant_id=$2 AND (m.scope='app' OR i.user_id=$3) ORDER BY i.created_at DESC LIMIT 100`, storeID, tenantID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var content string
		var meta []byte
		var uid *uuid.UUID
		var created time.Time
		if err := rows.Scan(&id, &content, &meta, &uid, &created); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "content": content, "meta": json.RawMessage(meta), "user_id": uid, "created_at": created})
	}
	return out, rows.Err()
}

// ---------- prompts ----------

func (s *Service) CreatePrompt(ctx context.Context, tenantID uuid.UUID, spaceID *uuid.UUID, key, name, content string, varsSchema map[string]any) (map[string]any, error) {
	if key == "" {
		return nil, apperr.New(apperr.CodeValidation, "提示词 key 不能为空")
	}
	var next int
	if err := s.st.Pool.QueryRow(ctx, `SELECT COALESCE(MAX(version),0)+1 FROM prompts WHERE tenant_id=$1 AND key=$2`, tenantID, key).Scan(&next); err != nil {
		return nil, err
	}
	if varsSchema == nil {
		varsSchema = map[string]any{}
	}
	vj, _ := json.Marshal(varsSchema)
	var id uuid.UUID
	var created time.Time
	err := s.st.Pool.QueryRow(ctx, `INSERT INTO prompts(tenant_id,space_id,key,name,version,content,variables_schema) VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id,created_at`,
		tenantID, spaceID, key, name, next, content, vj).Scan(&id, &created)
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": id, "key": key, "name": name, "version": next, "content": content, "variables_schema": varsSchema, "created_at": created}, nil
}

func (s *Service) ListPrompts(ctx context.Context, tenantID uuid.UUID) ([]map[string]any, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT DISTINCT ON (key) id,key,name,version,content,variables_schema,status,updated_at FROM prompts WHERE tenant_id=$1 ORDER BY key, version DESC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var key, name, content, status string
		var ver int
		var vs []byte
		var upd time.Time
		if err := rows.Scan(&id, &key, &name, &ver, &content, &vs, &status, &upd); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "key": key, "name": name, "version": ver, "content": content, "variables_schema": json.RawMessage(vs), "status": status, "updated_at": upd})
	}
	return out, rows.Err()
}

// ---------- portal (AgentPortal) ----------

func (s *Service) ListPortalApps(ctx context.Context, p *identity.Principal) ([]map[string]any, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT a.id,a.key,a.name,a.description,a.kind,a.config,a.published_version
		FROM apps a WHERE a.tenant_id=$1 AND a.status='published' AND (
			EXISTS (SELECT 1 FROM memberships m WHERE m.tenant_id=$1 AND m.user_id=$2 AND m.role IN ('owner','admin'))
			OR EXISTS (SELECT 1 FROM space_members sm WHERE sm.space_id=a.space_id AND sm.user_id=$2)
		) ORDER BY a.updated_at DESC`, p.TenantID, p.UserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var key, name, desc, kind string
		var cfg []byte
		var ver int
		if err := rows.Scan(&id, &key, &name, &desc, &kind, &cfg, &ver); err != nil {
			return nil, err
		}
		var cm map[string]any
		_ = json.Unmarshal(cfg, &cm)
		out = append(out, map[string]any{
			"id": id, "key": key, "name": name, "description": desc, "kind": kind, "version": ver,
			"welcome": cm["welcome"], "examples": cm["examples"], "pack_key": cm["pack_key"],
		})
	}
	return out, rows.Err()
}

func (s *Service) CreateSession(ctx context.Context, p *identity.Principal, appID uuid.UUID, title string) (map[string]any, error) {
	var spaceID uuid.UUID
	var status string
	err := s.st.Pool.QueryRow(ctx, `SELECT space_id,status FROM apps WHERE id=$1 AND tenant_id=$2`, appID, p.TenantID).Scan(&spaceID, &status)
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "应用不存在")
	}
	if err != nil {
		return nil, err
	}
	if status != "published" {
		return nil, apperr.New(apperr.CodeConflict, "应用尚未发布")
	}
	if err := s.auth.OnSpace(ctx, p, spaceID, false); err != nil {
		return nil, err
	}
	var id uuid.UUID
	var created time.Time
	if err := s.st.Pool.QueryRow(ctx, `INSERT INTO sessions(tenant_id,space_id,user_id,app_id,title) VALUES ($1,$2,$3,$4,$5) RETURNING id,created_at`, p.TenantID, spaceID, p.UserID, appID, title).Scan(&id, &created); err != nil {
		return nil, err
	}
	return map[string]any{"id": id, "app_id": appID, "title": title, "created_at": created}, nil
}

func (s *Service) ListSessions(ctx context.Context, p *identity.Principal, appID *uuid.UUID) ([]map[string]any, error) {
	q := `SELECT id,app_id,title,created_at,updated_at FROM sessions WHERE tenant_id=$1 AND user_id=$2`
	args := []any{p.TenantID, p.UserID}
	if appID != nil {
		args = append(args, *appID)
		q += ` AND app_id=$3`
	}
	q += ` ORDER BY updated_at DESC LIMIT 50`
	rows, err := s.st.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var aid *uuid.UUID
		var title string
		var created, updated time.Time
		if err := rows.Scan(&id, &aid, &title, &created, &updated); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "app_id": aid, "title": title, "created_at": created, "updated_at": updated})
	}
	return out, rows.Err()
}

func (s *Service) GetSession(ctx context.Context, p *identity.Principal, sessionID uuid.UUID) (map[string]any, error) {
	var id, appID, spaceID uuid.UUID
	var title string
	var created, updated time.Time
	err := s.st.Pool.QueryRow(ctx, `SELECT id,app_id,space_id,title,created_at,updated_at FROM sessions WHERE id=$1 AND tenant_id=$2`, sessionID, p.TenantID).Scan(&id, &appID, &spaceID, &title, &created, &updated)
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "会话不存在")
	}
	if err != nil {
		return nil, err
	}
	if err := s.auth.OnSpace(ctx, p, spaceID, false); err != nil {
		return nil, err
	}
	rows, err := s.st.Pool.Query(ctx, `SELECT id,run_id,role,content,citations,created_at FROM messages WHERE session_id=$1 ORDER BY created_at`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	msgs := []map[string]any{}
	for rows.Next() {
		var mid uuid.UUID
		var rid *uuid.UUID
		var role string
		var content, citations []byte
		var ct time.Time
		if err := rows.Scan(&mid, &rid, &role, &content, &citations, &ct); err != nil {
			return nil, err
		}
		msgs = append(msgs, map[string]any{"id": mid, "run_id": rid, "role": role, "content": json.RawMessage(content), "citations": json.RawMessage(citations), "created_at": ct})
	}
	return map[string]any{"id": id, "app_id": appID, "title": title, "created_at": created, "updated_at": updated, "messages": msgs}, rows.Err()
}

// ---------- alert rules / alerts ----------

func (s *Service) CreateAlertRule(ctx context.Context, tenantID uuid.UUID, name, metric, comparator string, threshold float64, windowSec int) (uuid.UUID, error) {
	if metric == "" {
		metric = "error_rate"
	}
	if comparator != "gt" && comparator != "gte" && comparator != "lt" && comparator != "lte" {
		comparator = "gt"
	}
	if windowSec <= 0 {
		windowSec = 300
	}
	var id uuid.UUID
	err := s.st.Pool.QueryRow(ctx, `INSERT INTO alert_rules(tenant_id,name,metric,comparator,threshold,window_seconds) VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`,
		tenantID, name, metric, comparator, threshold, windowSec).Scan(&id)
	return id, err
}

func (s *Service) ListAlertRules(ctx context.Context, tenantID uuid.UUID) ([]map[string]any, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT id,name,metric,comparator,threshold,window_seconds,channels,enabled,created_at FROM alert_rules WHERE tenant_id=$1 ORDER BY created_at DESC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var name, metric, comparator string
		var threshold float64
		var win int
		var ch []byte
		var enabled bool
		var created time.Time
		if err := rows.Scan(&id, &name, &metric, &comparator, &threshold, &win, &ch, &enabled, &created); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "name": name, "metric": metric, "comparator": comparator, "threshold": threshold, "window_seconds": win, "channels": json.RawMessage(ch), "enabled": enabled, "created_at": created})
	}
	return out, rows.Err()
}

func (s *Service) ListAlerts(ctx context.Context, tenantID uuid.UUID) ([]map[string]any, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT id,rule_id,status,value,message,triggered_at,resolved_at FROM alerts WHERE tenant_id=$1 ORDER BY triggered_at DESC LIMIT 100`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var ruleID *uuid.UUID
		var status, msg string
		var val float64
		var trig time.Time
		var res *time.Time
		if err := rows.Scan(&id, &ruleID, &status, &val, &msg, &trig, &res); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "rule_id": ruleID, "status": status, "value": val, "message": msg, "triggered_at": trig, "resolved_at": res})
	}
	return out, rows.Err()
}

// EvaluateAlerts computes rule metrics over the recent window and records firing alerts.
func (s *Service) EvaluateAlerts(ctx context.Context) {
	rows, err := s.st.Pool.Query(ctx, `SELECT id,tenant_id,name,metric,comparator,threshold,window_seconds FROM alert_rules WHERE enabled=true`)
	if err != nil {
		return
	}
	type rule struct {
		id, tenantID      uuid.UUID
		name, metric, cmp string
		threshold         float64
		win               int
	}
	var rules []rule
	for rows.Next() {
		var r rule
		if err := rows.Scan(&r.id, &r.tenantID, &r.name, &r.metric, &r.cmp, &r.threshold, &r.win); err == nil {
			rules = append(rules, r)
		}
	}
	rows.Close()
	for _, r := range rules {
		since := time.Now().Add(-time.Duration(r.win) * time.Second)
		var value float64
		switch r.metric {
		case "error_rate":
			var total, failed int
			_ = s.st.Pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE status='failed') FROM runs WHERE tenant_id=$1 AND created_at>=$2`, r.tenantID, since).Scan(&total, &failed)
			if total > 0 {
				value = float64(failed) / float64(total)
			}
		case "p95_latency_ms":
			_ = s.st.Pool.QueryRow(ctx, `SELECT COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY EXTRACT(EPOCH FROM (ended_at-started_at))*1000),0) FROM runs WHERE tenant_id=$1 AND created_at>=$2 AND ended_at IS NOT NULL`, r.tenantID, since).Scan(&value)
		case "pu", "tokens":
			_ = s.st.Pool.QueryRow(ctx, `SELECT COALESCE(SUM(qty),0) FROM usage_ledger WHERE tenant_id=$1 AND ts>=$2 AND kind='model_tokens'`, r.tenantID, since).Scan(&value)
		}
		fire := false
		switch r.cmp {
		case "gt":
			fire = value > r.threshold
		case "gte":
			fire = value >= r.threshold
		case "lt":
			fire = value < r.threshold
		case "lte":
			fire = value <= r.threshold
		}
		if fire {
			var existing int
			_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM alerts WHERE rule_id=$1 AND status='firing'`, r.id).Scan(&existing)
			if existing == 0 {
				_, _ = s.st.Pool.Exec(ctx, `INSERT INTO alerts(tenant_id,rule_id,status,value,message) VALUES ($1,$2,'firing',$3,$4)`, r.tenantID, r.id, value, r.name+" 触发告警")
			}
		}
	}
}

func (s *Service) GetHandoff(ctx context.Context, token string) (map[string]any, error) {
	var id uuid.UUID
	var runID *uuid.UUID
	var reason string
	var payload []byte
	var status string
	var created time.Time
	err := s.st.Pool.QueryRow(ctx, `SELECT id,run_id,reason,payload,status,created_at FROM handoffs WHERE token=$1`, token).Scan(&id, &runID, &reason, &payload, &status, &created)
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "人工处理单不存在")
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": id, "token": token, "run_id": runID, "reason": reason, "payload": json.RawMessage(payload), "status": status, "created_at": created}, nil
}
