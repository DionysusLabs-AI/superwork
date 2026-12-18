package approval

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"superwork/internal/apperr"
	"superwork/internal/store"
)

type Approval struct {
	ID            uuid.UUID       `json:"id"`
	TenantID      uuid.UUID       `json:"tenant_id"`
	RunID         *uuid.UUID      `json:"run_id,omitempty"`
	NodeID        string          `json:"node_id"`
	ToolCallID    string          `json:"tool_call_id"`
	Kind          string          `json:"kind"`
	Policy        string          `json:"policy"`
	ResourceType  string          `json:"resource_type"`
	ResourceID    string          `json:"resource_id"`
	Summary       string          `json:"summary"`
	Payload       json.RawMessage `json:"payload"`
	Status        string          `json:"status"`
	RequestedBy   *uuid.UUID      `json:"requested_by,omitempty"`
	DecidedBy     *uuid.UUID      `json:"decided_by,omitempty"`
	DecideComment string          `json:"decide_comment"`
	ExpiresAt     *time.Time      `json:"expires_at,omitempty"`
	DecidedAt     *time.Time      `json:"decided_at,omitempty"`
	EscalatedAt   *time.Time      `json:"escalated_at,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
}

type Service struct {
	st  *store.Store
	ttl time.Duration
}

func New(st *store.Store, ttl time.Duration) *Service {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	return &Service{st: st, ttl: ttl}
}

const cols = `id,tenant_id,run_id,node_id,tool_call_id,kind,policy,resource_type,resource_id,summary,payload,status,requested_by,decided_by,decide_comment,expires_at,decided_at,escalated_at,created_at`

func scan(row interface{ Scan(...any) error }) (*Approval, error) {
	var a Approval
	var payload []byte
	err := row.Scan(&a.ID, &a.TenantID, &a.RunID, &a.NodeID, &a.ToolCallID, &a.Kind, &a.Policy, &a.ResourceType, &a.ResourceID, &a.Summary, &payload, &a.Status, &a.RequestedBy, &a.DecidedBy, &a.DecideComment, &a.ExpiresAt, &a.DecidedAt, &a.EscalatedAt, &a.CreatedAt)
	if err != nil {
		return nil, err
	}
	a.Payload = payload
	return &a, nil
}

// RequestTool creates (or returns the existing) approval for a tool call identified by callKey.
func (s *Service) RequestTool(ctx context.Context, tenantID, runID uuid.UUID, nodeID, callKey, toolRef, policy, summary string, payload map[string]any, requestedBy uuid.UUID) (*Approval, error) {
	pj, _ := json.Marshal(payload)
	exp := time.Now().Add(s.ttl)
	_, err := s.st.Pool.Exec(ctx, `INSERT INTO approvals(tenant_id,run_id,node_id,tool_call_id,kind,policy,resource_type,resource_id,summary,payload,requested_by,expires_at)
		VALUES ($1,$2,$3,$4,'tool_write',$5,'tool',$6,$7,$8,$9,$10)
		ON CONFLICT (run_id, tool_call_id) WHERE tool_call_id <> '' DO NOTHING`,
		tenantID, runID, nodeID, callKey, policy, toolRef, summary, pj, requestedBy, exp)
	if err != nil {
		return nil, err
	}
	return s.FindByCall(ctx, runID, callKey)
}

func (s *Service) FindByCall(ctx context.Context, runID uuid.UUID, callKey string) (*Approval, error) {
	a, err := scan(s.st.Pool.QueryRow(ctx, `SELECT `+cols+` FROM approvals WHERE run_id=$1 AND tool_call_id=$2`, runID, callKey))
	if store.IsNoRows(err) {
		return nil, nil
	}
	return a, err
}

func (s *Service) Create(ctx context.Context, tenantID uuid.UUID, kind, resourceType, resourceID, summary string, payload map[string]any, requestedBy *uuid.UUID, policy string) (*Approval, error) {
	if policy == "" {
		policy = "always"
	}
	pj, _ := json.Marshal(payload)
	exp := time.Now().Add(s.ttl)
	a, err := scan(s.st.Pool.QueryRow(ctx, `INSERT INTO approvals(tenant_id,kind,policy,resource_type,resource_id,summary,payload,requested_by,expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING `+cols, tenantID, kind, policy, resourceType, resourceID, summary, pj, requestedBy, exp))
	return a, err
}

func (s *Service) Get(ctx context.Context, tenantID, id uuid.UUID) (*Approval, error) {
	a, err := scan(s.st.Pool.QueryRow(ctx, `SELECT `+cols+` FROM approvals WHERE id=$1 AND tenant_id=$2`, id, tenantID))
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "审批不存在")
	}
	return a, err
}

// Decide CAS-transitions a pending approval to approved or rejected.
func (s *Service) Decide(ctx context.Context, tenantID, id, decider uuid.UUID, approve bool, comment string) (*Approval, error) {
	status := "rejected"
	if approve {
		status = "approved"
	}
	row := s.st.Pool.QueryRow(ctx, `UPDATE approvals SET status=$1, decided_by=$2, decide_comment=$3, decided_at=now(), updated_at=now()
		WHERE id=$4 AND tenant_id=$5 AND status='pending' RETURNING `+cols, status, decider, comment, id, tenantID)
	a, err := scan(row)
	if store.IsNoRows(err) {
		existing, gerr := s.Get(ctx, tenantID, id)
		if gerr != nil {
			return nil, gerr
		}
		if existing.Status != "pending" {
			return existing, apperr.New(apperr.CodeConflict, "审批已处理: "+existing.Status)
		}
		return nil, apperr.New(apperr.CodeConflict, "审批状态更新冲突")
	}
	return a, err
}

func (s *Service) List(ctx context.Context, tenantID uuid.UUID, status string, limit int) ([]Approval, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT ` + cols + ` FROM approvals WHERE tenant_id=$1`
	args := []any{tenantID}
	if status != "" {
		args = append(args, status)
		q += ` AND status=$2`
	}
	q += ` ORDER BY created_at DESC LIMIT ` + itoa(limit)
	rows, err := s.st.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Approval{}
	for rows.Next() {
		a, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// ExpireStale marks pending approvals past expires_at as expired and returns them.
func (s *Service) ExpireStale(ctx context.Context) ([]Approval, error) {
	rows, err := s.st.Pool.Query(ctx, `UPDATE approvals SET status='expired', decided_at=now(), updated_at=now()
		WHERE status='pending' AND expires_at IS NOT NULL AND expires_at < now() RETURNING `+cols)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Approval
	for rows.Next() {
		a, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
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

var _ = pgx.ErrNoRows
