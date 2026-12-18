package quota

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/store"
)

type Service struct{ st *store.Store }

func New(st *store.Store) *Service { return &Service{st: st} }

type UsageRecord struct {
	TenantID uuid.UUID
	SpaceID  *uuid.UUID
	UserID   *uuid.UUID
	AppID    *uuid.UUID
	RunID    *uuid.UUID
	Kind     string
	Qty      int64
	Unit     string
	Model    string
	Meta     map[string]any
}

func (s *Service) Record(ctx context.Context, u UsageRecord) error {
	_, err := s.st.Pool.Exec(ctx, `INSERT INTO usage_ledger(tenant_id,space_id,user_id,app_id,run_id,kind,qty,unit,model,meta) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		u.TenantID, u.SpaceID, u.UserID, u.AppID, u.RunID, u.Kind, u.Qty, u.Unit, u.Model, u.Meta)
	return err
}

// CheckEnforces tenant monthly limits for token usage.
func (s *Service) CheckTokens(ctx context.Context, tenantID uuid.UUID) error {
	var limitsRaw []byte
	err := s.st.Pool.QueryRow(ctx, `SELECT limits FROM quota_policies WHERE tenant_id=$1 AND scope='tenant' AND period='month' ORDER BY created_at DESC LIMIT 1`, tenantID).Scan(&limitsRaw)
	if err != nil {
		return nil // no policy => unlimited
	}
	lim, err := parseLimits(limitsRaw)
	if err != nil || lim.MaxTokens <= 0 {
		return nil
	}
	var used int64
	start := time.Now().UTC().Truncate(24 * time.Hour)
	start = time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC)
	_ = s.st.Pool.QueryRow(ctx, `SELECT COALESCE(SUM(qty),0) FROM usage_ledger WHERE tenant_id=$1 AND kind='model_tokens' AND ts>=$2`, tenantID, start).Scan(&used)
	if used >= lim.MaxTokens {
		return apperr.New(apperr.CodeQuotaExceeded, "租户月度 Token 配额已用尽").WithDetails(map[string]any{"limit": lim.MaxTokens, "used": used})
	}
	return nil
}

// CheckRunAllowed enforces max_runs on tenant day/month quota policies (0/absent = unlimited).
func (s *Service) CheckRunAllowed(ctx context.Context, tenantID uuid.UUID) error {
	rows, err := s.st.Pool.Query(ctx, `SELECT period, limits FROM quota_policies WHERE tenant_id=$1 AND scope='tenant'`, tenantID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var period string
		var raw []byte
		if err := rows.Scan(&period, &raw); err != nil {
			continue
		}
		l, err := parseLimits(raw)
		if err != nil || l.MaxRuns <= 0 {
			continue
		}
		now := time.Now().UTC()
		var start time.Time
		if period == "day" {
			start = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		} else {
			start = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		}
		var used int64
		_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM runs WHERE tenant_id=$1 AND created_at >= $2`, tenantID, start).Scan(&used)
		if used >= l.MaxRuns {
			return apperr.New(apperr.CodeQuotaExceeded, "租户运行次数配额已用尽").WithDetails(map[string]any{"period": period, "limit": l.MaxRuns, "used": used})
		}
	}
	return rows.Err()
}

type Limits struct {
	MaxRuns   int64 `json:"max_runs"`
	MaxTokens int64 `json:"max_tokens"`
	MaxSteps  int64 `json:"max_steps"`
	MaxCost   int64 `json:"max_cost_micros"`
}

func parseLimits(raw []byte) (Limits, error) {
	var l Limits
	err := json.Unmarshal(raw, &l)
	return l, err
}

// Summary aggregates usage_ledger by dimension.
func (s *Service) Summary(ctx context.Context, tenantID uuid.UUID, by string, from, to *time.Time) ([]map[string]any, error) {
	col := "kind"
	switch by {
	case "space":
		col = "space_id"
	case "app":
		col = "app_id"
	case "model":
		col = "model"
	case "user":
		col = "user_id"
	case "day":
		col = "to_char(ts,'YYYY-MM-DD')"
	}
	q := `SELECT COALESCE(` + col + `::text,'') AS k, kind, COALESCE(SUM(qty),0) AS qty, COUNT(*) AS entries
		FROM usage_ledger WHERE tenant_id=$1`
	args := []any{tenantID}
	if from != nil {
		args = append(args, *from)
		q += ` AND ts >= $` + itoa(len(args))
	}
	if to != nil {
		args = append(args, *to)
		q += ` AND ts < $` + itoa(len(args))
	}
	if by == "day" {
		q += ` GROUP BY 1, kind ORDER BY 1 DESC`
	} else {
		q += ` GROUP BY 1, kind ORDER BY qty DESC`
	}
	rows, err := s.st.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var k, kind string
		var qty, entries int64
		if err := rows.Scan(&k, &kind, &qty, &entries); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"key": k, "kind": kind, "qty": qty, "entries": entries})
	}
	return out, rows.Err()
}

// SummaryTotals returns totals per kind plus PU equivalent.
func (s *Service) SummaryTotals(ctx context.Context, tenantID uuid.UUID) (map[string]any, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT kind, COALESCE(SUM(qty),0) FROM usage_ledger WHERE tenant_id=$1 GROUP BY kind`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tot := map[string]int64{}
	for rows.Next() {
		var k string
		var q int64
		if err := rows.Scan(&k, &q); err != nil {
			return nil, err
		}
		tot[k] = q
	}
	pu := tot["model_tokens"]/1000 + tot["tool_calls"]*2 + tot["steps"]
	return map[string]any{"totals": tot, "pu_equivalent": pu}, rows.Err()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
