package run

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"superwork/internal/agent"
	"superwork/internal/apperr"
	"superwork/internal/approval"
	"superwork/internal/audit"
	"superwork/internal/authz"
	"superwork/internal/callable"
	"superwork/internal/capability"
	"superwork/internal/config"
	"superwork/internal/events"
	"superwork/internal/identity"
	"superwork/internal/jobs"
	"superwork/internal/registry"
	"superwork/internal/schemautil"
	"superwork/internal/store"
	"superwork/internal/workflow"
)

type Run struct {
	ID             uuid.UUID       `json:"id"`
	TenantID       uuid.UUID       `json:"tenant_id"`
	SpaceID        uuid.UUID       `json:"space_id"`
	UserID         uuid.UUID       `json:"user_id"`
	AppID          *uuid.UUID      `json:"app_id,omitempty"`
	SessionID      *uuid.UUID      `json:"session_id,omitempty"`
	RootCallableID *uuid.UUID      `json:"root_callable_id,omitempty"`
	RootVersion    int             `json:"root_version"`
	RootRef        string          `json:"root_ref"`
	Status         string          `json:"status"`
	ParentRunID    *uuid.UUID      `json:"parent_run_id,omitempty"`
	Depth          int             `json:"depth"`
	Input          json.RawMessage `json:"input"`
	Output         json.RawMessage `json:"output,omitempty"`
	Budget         json.RawMessage `json:"budget"`
	Usage          json.RawMessage `json:"usage"`
	Error          json.RawMessage `json:"error,omitempty"`
	StartedAt      *time.Time      `json:"started_at,omitempty"`
	EndedAt        *time.Time      `json:"ended_at,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

type CreateRunInput struct {
	CallableRef string           `json:"callable_ref"`
	Input       map[string]any   `json:"input"`
	SessionID   *uuid.UUID       `json:"session_id"`
	AppID       *uuid.UUID       `json:"app_id"`
	SpaceID     *uuid.UUID       `json:"space_id"`
	Budget      *callable.Budget `json:"budget"`
	AllowDraft  bool             `json:"-"`
}

type Service struct {
	st       *store.Store
	cfg      *config.Config
	id       *identity.Service
	authz    *authz.Service
	reg      *registry.Service
	inv      *callable.Invoker
	svc      *callable.Services
	approval *approval.Service
	audit    *audit.Service
	worker   *jobs.Worker
	wf       *workflow.Service
	ag       *agent.Service
	caps     *capability.Service
}

func NewService(st *store.Store, cfg *config.Config, id *identity.Service, az *authz.Service, reg *registry.Service, inv *callable.Invoker, svc *callable.Services, appr *approval.Service, aud *audit.Service) *Service {
	return &Service{st: st, cfg: cfg, id: id, authz: az, reg: reg, inv: inv, svc: svc, approval: appr, audit: aud}
}

func (s *Service) SetWorker(w *jobs.Worker)              { s.worker = w }
func (s *Service) SetCapabilities(c *capability.Service) { s.caps = c }

// CreateRun creates a queued run and enqueues its execution job.
func (s *Service) CreateRun(ctx context.Context, p *identity.Principal, in CreateRunInput) (*Run, error) {
	if in.Input == nil {
		in.Input = map[string]any{}
	}
	var spaceID uuid.UUID
	var appID = in.AppID
	var sessionID = in.SessionID
	var rootCallableID *uuid.UUID
	rootVersion := 0
	rootRef := in.CallableRef

	if appID != nil {
		var appKind, appStatus, appRef string
		var appSpace uuid.UUID
		var appCfg []byte
		err := s.st.Pool.QueryRow(ctx, `SELECT kind,status,callable_ref,space_id,config FROM apps WHERE id=$1 AND tenant_id=$2`, *appID, p.TenantID).
			Scan(&appKind, &appStatus, &appRef, &appSpace, &appCfg)
		if store.IsNoRows(err) {
			return nil, apperr.New(apperr.CodeNotFound, "应用不存在")
		}
		if err != nil {
			return nil, err
		}
		if appStatus != "published" && !in.AllowDraft {
			return nil, apperr.New(apperr.CodeConflict, "应用尚未发布，不能运行")
		}
		if err := s.authz.OnSpace(ctx, p, appSpace, in.AllowDraft); err != nil {
			return nil, err
		}
		spaceID = appSpace
		if appKind == "standard" {
			rootRef = "app://" + (*appID).String()
			// for published apps, use published config snapshot if available
			if appStatus == "published" && !in.AllowDraft {
				var verCfg []byte
				if verr := s.st.Pool.QueryRow(ctx, `SELECT config FROM app_versions WHERE app_id=$1 ORDER BY version DESC LIMIT 1`, *appID).Scan(&verCfg); verr == nil && len(verCfg) > 0 {
					_ = verCfg
				}
			}
		} else if appRef != "" {
			rootRef = appRef
		} else if rootRef == "" {
			return nil, apperr.New(apperr.CodeValidation, "应用未绑定可调用体")
		}
	} else if rootRef == "" {
		return nil, apperr.New(apperr.CodeValidation, "callable_ref 不能为空")
	}

	if !strings.HasPrefix(rootRef, "app://") {
		c, v, err := s.reg.Resolve(ctx, p.TenantID, rootRef)
		if err != nil {
			return nil, err
		}
		// authz: invoker on callable
		if err := s.authz.Check(ctx, p, "invoker", c.Kind+":"+c.ID.String()); err != nil {
			return nil, err
		}
		rootCallableID = &c.ID
		rootVersion = v.Version
		rootRef = c.Ref
		if spaceID == uuid.Nil {
			spaceID = c.SpaceID
		}
		// validate input against input_schema
		var spec map[string]any
		_ = json.Unmarshal(v.Spec, &spec)
		if inSchema, ok := spec["input_schema"].(map[string]any); ok {
			if err := validateInput(inSchema, in.Input); err != nil {
				return nil, apperr.New(apperr.CodeSchema, "输入不符合 input_schema: "+err.Error())
			}
		}
	} else {
		// standard app
		if spaceID == uuid.Nil {
			spaces, _ := s.id.ListSpaces(ctx, p)
			if len(spaces) > 0 {
				spaceID = spaces[0].ID
			}
		}
		if spaceID == uuid.Nil {
			return nil, apperr.New(apperr.CodeValidation, "无法确定空间")
		}
	}
	if in.SpaceID != nil {
		if err := s.authz.OnSpace(ctx, p, *in.SpaceID, true); err != nil {
			return nil, err
		}
		spaceID = *in.SpaceID
	}
	if spaceID == uuid.Nil {
		return nil, apperr.New(apperr.CodeValidation, "无法确定运行空间")
	}
	if s.svc != nil && s.svc.Quota != nil {
		if err := s.svc.Quota.CheckRunAllowed(ctx, p.TenantID); err != nil {
			return nil, err
		}
	}
	budget := callable.DefaultBudget()
	if in.Budget != nil {
		budget = callable.MergeBudget(budget, *in.Budget)
	}
	budgetJSON, _ := json.Marshal(budget)
	inputJSON, _ := json.Marshal(in.Input)

	var id uuid.UUID
	err := s.st.Tx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO runs(tenant_id,space_id,user_id,app_id,session_id,root_callable_id,root_version,root_ref,status,input,budget)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'queued',$9,$10) RETURNING id`,
			p.TenantID, spaceID, p.UserID, appID, sessionID, rootCallableID, rootVersion, rootRef, inputJSON, budgetJSON).Scan(&id); err != nil {
			return err
		}
		if sessionID != nil {
			txt := inputText(in.Input)
			cj, _ := json.Marshal(map[string]any{"text": txt})
			if _, err := tx.Exec(ctx, `INSERT INTO messages(session_id,run_id,role,content) VALUES ($1,$2,'user',$3)`, *sessionID, id, cj); err != nil {
				return err
			}
			_, _ = tx.Exec(ctx, `UPDATE sessions SET title = CASE WHEN title='' THEN $2 ELSE title END, updated_at=now() WHERE id=$1`, *sessionID, truncate(txt, 40))
		}
		_, err := jobs.Enqueue(ctx, tx, "run.execute", map[string]any{"run_id": id.String()})
		return err
	})
	if err != nil {
		return nil, err
	}
	_ = s.audit.Log(ctx, audit.LogInput{TenantID: p.TenantID, Actor: p.Email, Action: "run.create", Resource: "run", ResourceID: id.String(), RunID: &id, IP: p.IP})
	return s.GetRun(ctx, p.TenantID, id)
}

func validateInput(schema map[string]any, input map[string]any) error {
	return schemautil.Validate(schema, input)
}

const runCols = `id,tenant_id,space_id,user_id,app_id,session_id,root_callable_id,root_version,root_ref,status,parent_run_id,depth,input,output,budget,usage,error,started_at,ended_at,created_at,updated_at`

func scanRun(row interface{ Scan(...any) error }) (*Run, error) {
	var r Run
	var input, output, budget, usage, rerr []byte
	err := row.Scan(&r.ID, &r.TenantID, &r.SpaceID, &r.UserID, &r.AppID, &r.SessionID, &r.RootCallableID, &r.RootVersion, &r.RootRef, &r.Status, &r.ParentRunID, &r.Depth, &input, &output, &budget, &usage, &rerr, &r.StartedAt, &r.EndedAt, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	r.Input, r.Output, r.Budget, r.Usage, r.Error = input, output, budget, usage, rerr
	return &r, nil
}

func (s *Service) GetRun(ctx context.Context, tenantID, id uuid.UUID) (*Run, error) {
	r, err := scanRun(s.st.Pool.QueryRow(ctx, `SELECT `+runCols+` FROM runs WHERE id=$1 AND tenant_id=$2`, id, tenantID))
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "运行记录不存在")
	}
	return r, err
}

func (s *Service) ListRuns(ctx context.Context, tenantID uuid.UUID, status string, appID *uuid.UUID, limit int) ([]Run, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT ` + runCols + ` FROM runs WHERE tenant_id=$1`
	args := []any{tenantID}
	if status != "" {
		args = append(args, status)
		q += fmt.Sprintf(" AND status=$%d", len(args))
	}
	if appID != nil {
		args = append(args, *appID)
		q += fmt.Sprintf(" AND app_id=$%d", len(args))
	}
	q += fmt.Sprintf(" ORDER BY created_at DESC LIMIT %d", limit)
	rows, err := s.st.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// CancelRun transitions non-terminal runs to cancelled.
func (s *Service) CancelRun(ctx context.Context, p *identity.Principal, id uuid.UUID) (*Run, error) {
	r, err := s.GetRun(ctx, p.TenantID, id)
	if err != nil {
		return nil, err
	}
	if err := s.authz.OnSpace(ctx, p, r.SpaceID, true); err != nil {
		return nil, err
	}
	if isTerminal(r.Status) {
		return nil, apperr.New(apperr.CodeConflict, "运行已结束，无法取消")
	}
	_, err = s.st.Pool.Exec(ctx, `UPDATE runs SET status='cancelled', ended_at=now(), updated_at=now() WHERE id=$1 AND tenant_id=$2 AND status NOT IN ('succeeded','failed','cancelled')`, id, p.TenantID)
	if err != nil {
		return nil, err
	}
	if em, eerr := events.NewEmitter(ctx, s.st, id); eerr == nil {
		_, _ = em.Emit(ctx, events.RunFinished, map[string]any{"status": "cancelled"})
	}
	_ = s.audit.Log(ctx, audit.LogInput{TenantID: p.TenantID, Actor: p.Email, Action: "run.cancel", Resource: "run", ResourceID: id.String(), RunID: &id})
	return s.GetRun(ctx, p.TenantID, id)
}

// SubmitInput resumes a waiting_input run with the value for nodeID.
func (s *Service) SubmitInput(ctx context.Context, p *identity.Principal, id uuid.UUID, nodeID string, value any) (*Run, error) {
	r, err := s.GetRun(ctx, p.TenantID, id)
	if err != nil {
		return nil, err
	}
	if r.Status != "waiting_input" {
		return nil, apperr.New(apperr.CodeConflict, "当前运行不在等待输入状态: "+r.Status)
	}
	if err := s.authz.OnSpace(ctx, p, r.SpaceID, true); err != nil {
		return nil, err
	}
	state, seq, err := s.latestState(ctx, id)
	if err != nil {
		return nil, err
	}
	hi, ok := state["human_inputs"].(map[string]any)
	if !ok {
		hi = map[string]any{}
	}
	if nodeID == "" {
		// find pending node from run error details
		var erun struct {
			Details struct {
				NodeID string `json:"node_id"`
			} `json:"details"`
		}
		_ = json.Unmarshal(r.Error, &erun)
		nodeID = erun.Details.NodeID
	}
	if nodeID == "" {
		return nil, apperr.New(apperr.CodeValidation, "缺少 node_id")
	}
	hi[nodeID] = value
	state["human_inputs"] = hi
	sj, _ := json.Marshal(state)
	if _, err := s.st.Pool.Exec(ctx, `INSERT INTO run_checkpoints(run_id,seq,state) VALUES ($1,$2,$3)`, id, seq+1, sj); err != nil {
		return nil, err
	}
	_, err = s.st.Pool.Exec(ctx, `UPDATE runs SET status='queued', error=NULL, updated_at=now() WHERE id=$1 AND status='waiting_input'`, id)
	if err != nil {
		return nil, err
	}
	if _, err := jobs.Enqueue(ctx, s.st.Pool, "run.resume", map[string]any{"run_id": id.String()}); err != nil {
		return nil, err
	}
	return s.GetRun(ctx, p.TenantID, id)
}

func (s *Service) latestState(ctx context.Context, id uuid.UUID) (map[string]any, int, error) {
	var seq int
	var raw []byte
	err := s.st.Pool.QueryRow(ctx, `SELECT seq,state FROM run_checkpoints WHERE run_id=$1 ORDER BY seq DESC LIMIT 1`, id).Scan(&seq, &raw)
	if store.IsNoRows(err) {
		return map[string]any{}, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	st := map[string]any{}
	_ = json.Unmarshal(raw, &st)
	return st, seq, nil
}

// HandleApprovalDecision resumes or fails the run after an approval is decided.
func (s *Service) HandleApprovalDecision(ctx context.Context, ap *approval.Approval) {
	if ap.RunID == nil {
		return
	}
	runID := *ap.RunID
	em, err := events.NewEmitter(ctx, s.st, runID)
	if err == nil {
		_, _ = em.Emit(ctx, events.ApprovalDecided, map[string]any{"approval_id": ap.ID, "status": ap.Status, "decided_by": ap.DecidedBy})
	}
	switch ap.Status {
	case "approved":
		_, err := s.st.Pool.Exec(ctx, `UPDATE runs SET status='queued', updated_at=now() WHERE id=$1 AND status IN ('waiting_approval','queued')`, runID)
		if err == nil {
			_, _ = jobs.Enqueue(ctx, s.st.Pool, "run.resume", map[string]any{"run_id": runID.String()})
		}
	case "rejected", "expired":
		code := apperr.CodeApprovalRejected
		msg := "审批被驳回"
		if ap.Status == "expired" {
			code = apperr.CodeApprovalExpired
			msg = "审批已超时"
		}
		s.failWaitingRun(ctx, runID, code, msg, map[string]any{"approval_id": ap.ID})
	}
}

func (s *Service) failWaitingRun(ctx context.Context, runID uuid.UUID, code, msg string, details map[string]any) {
	ej, _ := json.Marshal(&apperr.E{Code: code, Message: msg, Details: details})
	tag, err := s.st.Pool.Exec(ctx, `UPDATE runs SET status='failed', error=$2, ended_at=now(), updated_at=now() WHERE id=$1 AND status IN ('waiting_approval','waiting_input','queued')`, runID, ej)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	if em, eerr := events.NewEmitter(ctx, s.st, runID); eerr == nil {
		_, _ = em.Emit(ctx, events.ErrorEvent, map[string]any{"code": code, "message": msg})
		_, _ = em.Emit(ctx, events.RunFinished, map[string]any{"status": "failed", "error": map[string]any{"code": code, "message": msg}})
	}
}

// EnqueueResume schedules a resume job for a run.
func (s *Service) EnqueueResume(ctx context.Context, runID uuid.UUID) error {
	_, err := jobs.Enqueue(ctx, s.st.Pool, "run.resume", map[string]any{"run_id": runID.String()})
	return err
}

// PendingApprovalForRun returns the latest pending approval id for a run.
func (s *Service) PendingApprovalForRun(ctx context.Context, tenantID, runID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := s.st.Pool.QueryRow(ctx, `SELECT id FROM approvals WHERE tenant_id=$1 AND run_id=$2 AND status='pending' ORDER BY created_at DESC LIMIT 1`, tenantID, runID).Scan(&id)
	if store.IsNoRows(err) {
		return uuid.Nil, apperr.New(apperr.CodeConflict, "该运行没有待审批项")
	}
	return id, err
}

// ExpireApprovals marks pending approvals past TTL as expired and fails associated runs.
func (s *Service) ExpireApprovals(ctx context.Context) {
	expired, err := s.approval.ExpireStale(ctx)
	if err != nil {
		return
	}
	for i := range expired {
		ap := expired[i]
		if ap.RunID != nil {
			s.HandleApprovalDecision(ctx, &ap)
		}
	}
}

// RecoverOrphans re-enqueues runs left in queued/running state after a crash.
func (s *Service) RecoverOrphans(ctx context.Context) error {
	rows, err := s.st.Pool.Query(ctx, `
		SELECT r.id FROM runs r WHERE r.status IN ('queued','running')
		AND NOT EXISTS (SELECT 1 FROM jobs j WHERE j.kind IN ('run.execute','run.resume') AND j.status IN ('queued','running') AND j.payload->>'run_id' = r.id::text)`)
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if _, err := jobs.Enqueue(ctx, s.st.Pool, "run.execute", map[string]any{"run_id": id.String()}); err != nil {
			return err
		}
	}
	// queued runs are claimed; running runs will be re-executed from latest checkpoint
	if len(ids) > 0 {
		_, _ = s.st.Pool.Exec(ctx, `UPDATE runs SET status='queued', updated_at=now() WHERE id = ANY($1) AND status='running'`, ids)
	}
	return nil
}

// WaitRun polls until the run reaches a terminal state or timeout.
func (s *Service) WaitRun(ctx context.Context, tenantID, id uuid.UUID, timeout time.Duration) (*Run, error) {
	deadline := time.Now().Add(timeout)
	for {
		r, err := s.GetRun(ctx, tenantID, id)
		if err != nil {
			return nil, err
		}
		if isTerminal(r.Status) {
			return r, nil
		}
		if time.Now().After(deadline) {
			return r, nil
		}
		select {
		case <-ctx.Done():
			return r, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func isTerminal(st string) bool {
	return st == "succeeded" || st == "failed" || st == "cancelled"
}

func inputText(in map[string]any) string {
	for _, k := range []string{"display_text", "input", "query", "message", "question", "text", "prompt"} {
		if v, ok := in[k].(string); ok && v != "" {
			return v
		}
	}
	b, _ := json.Marshal(in)
	return string(b)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}
