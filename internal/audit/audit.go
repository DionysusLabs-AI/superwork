package audit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"superwork/internal/store"
)

type Entry struct {
	ID           int64          `json:"id"`
	TenantID     uuid.UUID      `json:"tenant_id"`
	Actor        string         `json:"actor"`
	ActorType    string         `json:"actor_type"`
	Action       string         `json:"action"`
	Resource     string         `json:"resource"`
	ResourceID   string         `json:"resource_id"`
	Result       string         `json:"result"`
	RunID        *uuid.UUID     `json:"run_id,omitempty"`
	EventSeq     *int           `json:"event_seq,omitempty"`
	EvidenceHash string         `json:"evidence_hash"`
	PrevHash     string         `json:"prev_hash"`
	IP           string         `json:"ip"`
	Meta         map[string]any `json:"meta"`
	CreatedAt    time.Time      `json:"created_at"`
}

type Service struct{ st *store.Store }

func New(st *store.Store) *Service { return &Service{st: st} }

type LogInput struct {
	TenantID   uuid.UUID
	Actor      string
	ActorType  string
	Action     string
	Resource   string
	ResourceID string
	Result     string
	RunID      *uuid.UUID
	EventSeq   *int
	IP         string
	Meta       map[string]any
}

// Log appends an audit record in a per-tenant hash chain. Writes for the same
// tenant are serialized with a transaction-scoped advisory lock.
func (s *Service) Log(ctx context.Context, in LogInput) error {
	if in.ActorType == "" {
		in.ActorType = "user"
	}
	if in.Result == "" {
		in.Result = "ok"
	}
	meta := in.Meta
	if meta == nil {
		meta = map[string]any{}
	}
	metaJSON, _ := json.Marshal(meta)
	return s.st.Tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, in.TenantID.String()); err != nil {
			return err
		}
		var prev string
		err := tx.QueryRow(ctx, `SELECT evidence_hash FROM audit_logs WHERE tenant_id=$1 ORDER BY id DESC LIMIT 1`, in.TenantID).Scan(&prev)
		if err != nil && !store.IsNoRows(err) {
			return err
		}
		canonical, _ := json.Marshal(struct {
			Action     string `json:"action"`
			Resource   string `json:"resource"`
			ResourceID string `json:"resource_id"`
			Result     string `json:"result"`
			Meta       string `json:"meta"`
		}{in.Action, in.Resource, in.ResourceID, in.Result, string(metaJSON)})
		sum := sha256.Sum256([]byte(prev + "|" + string(canonical)))
		evHash := hex.EncodeToString(sum[:])
		_, err = tx.Exec(ctx, `INSERT INTO audit_logs(tenant_id,actor,actor_type,action,resource,resource_id,result,run_id,event_seq,evidence_hash,prev_hash,ip,meta)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			in.TenantID, in.Actor, in.ActorType, in.Action, in.Resource, in.ResourceID, in.Result, in.RunID, in.EventSeq, evHash, prev, in.IP, metaJSON)
		return err
	})
}

type ListQuery struct {
	Action string
	RunID  *uuid.UUID
	Limit  int
	Offset int
}

func (s *Service) List(ctx context.Context, tenantID uuid.UUID, q ListQuery) ([]Entry, error) {
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 100
	}
	sqlq := `SELECT id,tenant_id,actor,actor_type,action,resource,resource_id,result,run_id,event_seq,evidence_hash,prev_hash,ip,meta,created_at
		FROM audit_logs WHERE tenant_id=$1`
	args := []any{tenantID}
	if q.Action != "" {
		args = append(args, q.Action)
		sqlq += ` AND action=$` + itoa(len(args))
	}
	if q.RunID != nil {
		args = append(args, *q.RunID)
		sqlq += ` AND run_id=$` + itoa(len(args))
	}
	sqlq += ` ORDER BY id DESC LIMIT ` + itoa(q.Limit) + ` OFFSET ` + itoa(q.Offset)
	rows, err := s.st.Pool.Query(ctx, sqlq, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		var meta []byte
		if err := rows.Scan(&e.ID, &e.TenantID, &e.Actor, &e.ActorType, &e.Action, &e.Resource, &e.ResourceID, &e.Result, &e.RunID, &e.EventSeq, &e.EvidenceHash, &e.PrevHash, &e.IP, &meta, &e.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(meta, &e.Meta)
		out = append(out, e)
	}
	return out, rows.Err()
}

// VerifyChain checks the tenant audit hash chain integrity; returns first broken id or 0.
func (s *Service) VerifyChain(ctx context.Context, tenantID uuid.UUID) (int64, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT id,evidence_hash,prev_hash FROM audit_logs WHERE tenant_id=$1 ORDER BY id`, tenantID)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	prev := ""
	for rows.Next() {
		var id int64
		var h, p string
		if err := rows.Scan(&id, &h, &p); err != nil {
			return 0, err
		}
		if p != prev {
			return id, nil
		}
		prev = h
	}
	return 0, rows.Err()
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
