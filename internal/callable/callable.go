package callable

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/approval"
	"superwork/internal/audit"
	"superwork/internal/authz"
	"superwork/internal/cache"
	"superwork/internal/credential"
	"superwork/internal/events"
	"superwork/internal/identity"
	"superwork/internal/knowledge"
	"superwork/internal/modelgw"
	"superwork/internal/objstore"
	"superwork/internal/quota"
	"superwork/internal/registry"
	"superwork/internal/safety"
	"superwork/internal/sandbox"
	"superwork/internal/schemautil"
	"superwork/internal/store"
)

type Budget struct {
	MaxSteps      int   `json:"max_steps"`
	MaxToolCalls  int   `json:"max_tool_calls"`
	MaxTokens     int   `json:"max_tokens"`
	MaxWallMS     int64 `json:"max_wall_ms"`
	MaxDepth      int   `json:"max_depth"`
	MaxCostMicros int64 `json:"max_cost_micros"`
}

func DefaultBudget() Budget {
	return Budget{MaxSteps: 12, MaxToolCalls: 24, MaxTokens: 100000, MaxWallMS: 300000, MaxDepth: 3, MaxCostMicros: 0}
}

// MergeBudget applies requested overrides; values may only lower defaults.
func MergeBudget(def, req Budget) Budget {
	out := def
	if req.MaxSteps > 0 && req.MaxSteps < out.MaxSteps {
		out.MaxSteps = req.MaxSteps
	}
	if req.MaxToolCalls > 0 && req.MaxToolCalls < out.MaxToolCalls {
		out.MaxToolCalls = req.MaxToolCalls
	}
	if req.MaxTokens > 0 && req.MaxTokens < out.MaxTokens {
		out.MaxTokens = req.MaxTokens
	}
	if req.MaxWallMS > 0 && req.MaxWallMS < out.MaxWallMS {
		out.MaxWallMS = req.MaxWallMS
	}
	if req.MaxDepth > 0 && req.MaxDepth < out.MaxDepth {
		out.MaxDepth = req.MaxDepth
	}
	if req.MaxCostMicros > 0 && req.MaxCostMicros < out.MaxCostMicros && out.MaxCostMicros > 0 {
		out.MaxCostMicros = req.MaxCostMicros
	}
	return out
}

// ApprovalPendingError signals the executor to persist a checkpoint and suspend the run.
type ApprovalPendingError struct {
	ApprovalID uuid.UUID
	Key        string
	NodeID     string
	Summary    string
}

func (e *ApprovalPendingError) Error() string {
	return "approval pending: " + e.ApprovalID.String()
}

// InputPendingError signals the executor to suspend the run waiting for human input.
type InputPendingError struct {
	NodeID  string
	Prompt  string
	Kind    string
	Options []string
}

func (e *InputPendingError) Error() string { return "waiting for human input: " + e.NodeID }

type Services struct {
	St            *store.Store
	Registry      *registry.Service
	Authz         *authz.Service
	Approvals     *approval.Service
	Audit         *audit.Service
	Quota         *quota.Service
	Model         *modelgw.Service
	Knowledge     *knowledge.Service
	Cred          *credential.Service
	HTTPAllowlist []string
	PublicURL     string
	Breaker       *Breaker
	Invoker       *Invoker
	Sandbox       *sandbox.Service
	Cache         *cache.Client
	Safety        *safety.Service
	Obj           *objstore.Store
	DocEngineURL  string
}

type Invoker struct {
	Svc          *Services
	ExecWorkflow func(rc *RunContext, c *registry.Callable, v *registry.Version, spec map[string]any, args map[string]any) (map[string]any, error)
	ExecAgent    func(rc *RunContext, c *registry.Callable, v *registry.Version, spec map[string]any, args map[string]any) (map[string]any, error)
	ExecSkill    func(rc *RunContext, c *registry.Callable, v *registry.Version, spec map[string]any, args map[string]any) (map[string]any, error)
}

// RunContext carries per-run identity, budget, checkpoint state and services.
type RunContext struct {
	Ctx            context.Context
	RunID          uuid.UUID
	TenantID       uuid.UUID
	SpaceID        uuid.UUID
	UserID         uuid.UUID
	TenantRole     string
	AppID          *uuid.UUID
	SessionID      *uuid.UUID
	Budget         Budget
	Depth          int
	CallStack      []string
	State          map[string]any
	Emitter        *events.Emitter
	Services       *Services
	SaveCheckpoint func(ctx context.Context) error
	Builtin        map[string]bool
	AppKind        string
	AllowCode      bool
	AllowClaw      bool
	CodeInterpreter bool
	// KnowledgeDatasets limits builtin://knowledge_search to datasets bound to the current app/agent.
	KnowledgeDatasets []uuid.UUID
	// MemoryStoreIDs are long-term memory stores bound to the current app/agent (builtin://memory_write target).
	MemoryStoreIDs []uuid.UUID

	mu        sync.Mutex
	steps     int
	toolCalls int
	tokens    int
	startedAt time.Time
	seenCalls map[string]int
}

func NewRunContext(ctx context.Context, svc *Services) *RunContext {
	return &RunContext{Ctx: ctx, State: map[string]any{}, Services: svc, startedAt: time.Now(), seenCalls: map[string]int{}}
}

func (rc *RunContext) Principal() *identity.Principal {
	return &identity.Principal{UserID: rc.UserID, TenantID: rc.TenantID, TenantRole: rc.TenantRole, Scopes: []string{"*"}}
}

func (rc *RunContext) Context() context.Context { return rc.Ctx }

func (rc *RunContext) Emit(typ string, data map[string]any) {
	if rc.Emitter != nil {
		_, _ = rc.Emitter.Emit(rc.Ctx, typ, data)
	}
}

// BeginStep enforces max_steps and wall time.
func (rc *RunContext) BeginStep() error {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.steps++
	if rc.steps > rc.Budget.MaxSteps {
		return apperr.New(apperr.CodeBudgetExceeded, fmt.Sprintf("超出最大步数 %d", rc.Budget.MaxSteps)).WithDetails(map[string]any{"max_steps": rc.Budget.MaxSteps})
	}
	if rc.Budget.MaxWallMS > 0 && time.Since(rc.startedAt).Milliseconds() > rc.Budget.MaxWallMS {
		return apperr.New(apperr.CodeBudgetExceeded, "超出最大运行时长").WithDetails(map[string]any{"max_wall_ms": rc.Budget.MaxWallMS})
	}
	return nil
}

func (rc *RunContext) AddToolCall() error {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.toolCalls++
	if rc.Budget.MaxToolCalls > 0 && rc.toolCalls > rc.Budget.MaxToolCalls {
		return apperr.New(apperr.CodeBudgetExceeded, fmt.Sprintf("超出最大工具调用次数 %d", rc.Budget.MaxToolCalls)).WithDetails(map[string]any{"max_tool_calls": rc.Budget.MaxToolCalls})
	}
	return nil
}

func (rc *RunContext) AddTokens(n int) error {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.tokens += n
	if rc.Budget.MaxTokens > 0 && rc.tokens > rc.Budget.MaxTokens {
		return apperr.New(apperr.CodeBudgetExceeded, fmt.Sprintf("超出最大 Token 预算 %d", rc.Budget.MaxTokens)).WithDetails(map[string]any{"max_tokens": rc.Budget.MaxTokens})
	}
	return nil
}

func (rc *RunContext) Usage() map[string]any {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return map[string]any{"steps": rc.steps, "tool_calls": rc.toolCalls, "tokens": rc.tokens, "wall_ms": time.Since(rc.startedAt).Milliseconds()}
}

// CheckToolLoop detects the same (callKey) invoked 3 times with identical args.
func (rc *RunContext) CheckToolLoop(key string, args map[string]any) error {
	b, _ := json.Marshal(args)
	ck := key + "|" + string(b)
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.seenCalls[ck]++
	if rc.seenCalls[ck] >= 4 { // 3 repeats + current
		return apperr.New(apperr.CodeToolLoop, "检测到重复工具调用（相同参数 3 次）")
	}
	return nil
}

func (rc *RunContext) SubState(key string) map[string]any {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	v, ok := rc.State[key]
	if !ok {
		m := map[string]any{}
		rc.State[key] = m
		return m
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	m := map[string]any{}
	rc.State[key] = m
	return m
}

func (rc *RunContext) Checkpoint() error {
	if rc.SaveCheckpoint != nil {
		return rc.SaveCheckpoint(rc.Ctx)
	}
	return nil
}

// Fork returns an isolated RunContext for one parallel child invocation: its own call stack,
// depth, builtin allowlist, loop detector, counters and state map. State and usage must be
// merged back into the parent after the goroutine joins (single-threaded merge).
func (rc *RunContext) Fork() *RunContext {
	return &RunContext{
		Ctx: rc.Ctx, RunID: rc.RunID, TenantID: rc.TenantID, SpaceID: rc.SpaceID, UserID: rc.UserID, TenantRole: rc.TenantRole,
		AppID: rc.AppID, SessionID: rc.SessionID, Budget: rc.Budget, Depth: rc.Depth,
		CallStack: append([]string(nil), rc.CallStack...), State: map[string]any{}, Emitter: rc.Emitter,
		Services: rc.Services, SaveCheckpoint: rc.SaveCheckpoint,
		Builtin: rc.Builtin, AppKind: rc.AppKind, AllowCode: rc.AllowCode, AllowClaw: rc.AllowClaw, CodeInterpreter: rc.CodeInterpreter,
		KnowledgeDatasets: rc.KnowledgeDatasets, MemoryStoreIDs: rc.MemoryStoreIDs,
		startedAt: rc.startedAt, seenCalls: map[string]int{},
	}
}

// MergeUsage folds a forked child's step/tool/token counters into the parent and enforces
// the shared token budget.
func (rc *RunContext) MergeUsage(child *RunContext) error {
	child.mu.Lock()
	steps, calls, tokens := child.steps, child.toolCalls, child.tokens
	child.mu.Unlock()
	rc.mu.Lock()
	rc.steps += steps
	rc.toolCalls += calls
	rc.tokens += tokens
	overTokens := rc.Budget.MaxTokens > 0 && rc.tokens > rc.Budget.MaxTokens
	maxTokens := rc.Budget.MaxTokens
	rc.mu.Unlock()
	if overTokens {
		return apperr.New(apperr.CodeBudgetExceeded, fmt.Sprintf("超出最大 Token 预算 %d", maxTokens)).WithDetails(map[string]any{"max_tokens": maxTokens})
	}
	return nil
}

type InvokeOpts struct {
	CallKey string // stable key used for approval / loop detection
	NodeID  string
	// ViaAgent marks tool calls chosen autonomously by an Agent loop (subject to member connector whitelists).
	ViaAgent bool
}

// Invoke is the single governed pipeline for every callable invocation:
// resolve -> authz -> validate input -> budget -> approval -> execute -> validate output -> audit/usage.
func (inv *Invoker) Invoke(rc *RunContext, ref string, args map[string]any, opts InvokeOpts) (map[string]any, error) {
	if args == nil {
		args = map[string]any{}
	}
	if strings.HasPrefix(ref, "builtin://") {
		return inv.invokeBuiltin(rc, strings.TrimPrefix(ref, "builtin://"), args, opts)
	}
	c, v, err := inv.Svc.Registry.Resolve(rc.Ctx, rc.TenantID, ref)
	if err != nil {
		return nil, err
	}
	// authz check (tool write/data access etc. all through here)
	if err := inv.Svc.Authz.Check(rc.Ctx, rc.Principal(), "invoker", c.Kind+":"+c.ID.String()); err != nil {
		inv.audit(rc, c, "authz.denied", "denied", err.Error(), opts)
		return nil, err
	}
	fullRef := fmt.Sprintf("%s@%d", ref, v.Version)
	// depth + cycle guard
	if rc.Depth >= rc.Budget.MaxDepth {
		inv.audit(rc, c, "invoke.denied", "denied", "depth exceeded", opts)
		return nil, apperr.New(apperr.CodeDepthExceeded, fmt.Sprintf("调用深度超过限制 %d", rc.Budget.MaxDepth)).WithDetails(map[string]any{"depth": rc.Depth, "max_depth": rc.Budget.MaxDepth})
	}
	for _, inStack := range rc.CallStack {
		if inStack == fullRef || inStack == ref {
			return nil, apperr.New(apperr.CodeDepthExceeded, "检测到循环调用: "+ref)
		}
	}
	var spec map[string]any
	if err := json.Unmarshal(v.Spec, &spec); err != nil {
		return nil, apperr.New(apperr.CodeInternal, "callable spec 损坏")
	}
	// input schema validation
	if inSchema, ok := spec["input_schema"].(map[string]any); ok {
		if err := schemautil.Validate(inSchema, args); err != nil {
			inv.audit(rc, c, "invoke.invalid", "error", err.Error(), opts)
			return nil, apperr.New(apperr.CodeSchema, "输入校验失败: "+err.Error())
		}
	}

	rc.CallStack = append(rc.CallStack, fullRef)
	defer func() { rc.CallStack = rc.CallStack[:len(rc.CallStack)-1] }()
	rc.Emit(events.CallableInvoked, map[string]any{"callable": c.Ref, "version": v.Version, "depth": rc.Depth, "args_summary": summarize(args)})

	var out map[string]any
	rc.Depth++
	defer func() { rc.Depth-- }()
	switch c.Kind {
	case "tool":
		out, err = inv.executeTool(rc, c, v, spec, args, opts)
	case "workflow":
		if inv.ExecWorkflow == nil {
			err = apperr.New(apperr.CodeInternal, "workflow executor 未初始化")
		} else {
			out, err = inv.ExecWorkflow(rc, c, v, spec, args)
		}
	case "agent":
		if inv.ExecAgent == nil {
			err = apperr.New(apperr.CodeInternal, "agent executor 未初始化")
		} else {
			out, err = inv.ExecAgent(rc, c, v, spec, args)
		}
	case "skill":
		out, err = inv.executeSkill(rc, c, v, spec, args)
	default:
		err = apperr.New(apperr.CodeValidation, "不支持的 callable 类型: "+c.Kind)
	}
	if err != nil {
		var ap *ApprovalPendingError
		var ip *InputPendingError
		if errors.As(err, &ap) || errors.As(err, &ip) {
			return nil, err
		}
		inv.audit(rc, c, "invoke.failed", "error", err.Error(), opts)
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	// output schema validation
	if outSchema, ok := spec["output_schema"].(map[string]any); ok {
		if err := schemautil.Validate(outSchema, map[string]any(out)); err != nil {
			inv.audit(rc, c, "invoke.output_invalid", "error", err.Error(), opts)
			return nil, apperr.New(apperr.CodeSchema, "输出校验失败: "+err.Error())
		}
	}
	if c.Kind == "tool" {
		rc.Emit(events.ToolResult, map[string]any{"callable": c.Ref, "version": v.Version, "result_summary": summarize(out), "depth": rc.Depth})
	}
	inv.recordUsage(rc, c, "steps", 1)
	return out, nil
}

func (inv *Invoker) recordUsage(rc *RunContext, c *registry.Callable, kind string, qty int64) {
	if inv.Svc.Quota == nil {
		return
	}
	_ = inv.Svc.Quota.Record(rc.Ctx, quota.UsageRecord{
		TenantID: rc.TenantID, SpaceID: &rc.SpaceID, UserID: &rc.UserID, AppID: rc.AppID, RunID: &rc.RunID,
		Kind: kind, Qty: qty, Unit: "count", Model: c.Key, Meta: map[string]any{"callable": c.Ref},
	})
}

func (inv *Invoker) audit(rc *RunContext, c *registry.Callable, action, result, msg string, opts InvokeOpts) {
	if inv.Svc.Audit == nil {
		return
	}
	_ = inv.Svc.Audit.Log(rc.Ctx, audit.LogInput{
		TenantID: rc.TenantID, Actor: rc.UserID.String(), ActorType: "agent",
		Action: action, Resource: c.Kind, ResourceID: c.Ref, Result: result, RunID: &rc.RunID,
		Meta: map[string]any{"message": msg, "node_id": opts.NodeID},
	})
}

// ---------- builtin sandbox tools (Claw-equivalent) ----------

func builtinEffect(name string) string {
	switch name {
	case "write", "edit", "bash", "python", "memory_write":
		return "write"
	default:
		return "read"
	}
}

// invokeBuiltin runs a confined sandbox tool (Read/Write/Edit/Glob/Grep/Bash) with the same
// governance pipeline as registry tools: allowlist -> approval -> execute -> events/audit/usage.
func (inv *Invoker) invokeBuiltin(rc *RunContext, name string, args map[string]any, opts InvokeOpts) (map[string]any, error) {
	if strings.HasPrefix(name, "web_") {
		return nil, apperr.New(apperr.CodeToolFailed, "离线版禁用联网内置工具 "+name)
	}
	if rc.Builtin == nil || !rc.Builtin[name] {
		return nil, apperr.New(apperr.CodeAuthzDenied, "当前运行未启用内置工具 "+name)
	}
	if inv.Svc.Sandbox == nil && name != "knowledge_search" && name != "memory_write" && name != "docgen" && name != "plan_update" && name != "skill_search" && name != "skill_load" {
		return nil, apperr.New(apperr.CodeSandboxDisabled, "沙箱服务未初始化")
	}
	pol := loadTenantPolicy(rc.Ctx, inv.Svc.St, rc.TenantID)
	if name == "bash" && !pol.SandboxBashEnabled {
		return nil, apperr.New(apperr.CodeFeatureDisabled, "沙箱命令执行已被管理员关闭")
	}
	if err := rc.AddToolCall(); err != nil {
		return nil, err
	}
	effect := builtinEffect(name)
	callKey := opts.CallKey
	if callKey == "" {
		b, _ := json.Marshal(args)
		sum := sha256.Sum256(b)
		callKey = "builtin:" + name + ":" + hex.EncodeToString(sum[:8])
	}
	if err := rc.CheckToolLoop(callKey, args); err != nil {
		return nil, err
	}
	ref := "builtin://" + name
	summary := "调用内置工具 " + name + "（" + effect + "）"
	rc.Emit(events.ToolRequested, map[string]any{"callable": ref, "builtin": true, "args": args, "depth": rc.Depth, "effect": effect})
	// Sandbox-confined compute (python / workspace files / bash) and artifact generation run
	// without human approval under sandbox_exec_policy=auto; external writes still require it.
	autoExec := name == "docgen" || (isSandboxComputeTool(name) && pol.SandboxExecPolicy != "approve")
	if effect == "write" && !autoExec {
		ap, err := inv.Svc.Approvals.FindByCall(rc.Ctx, rc.RunID, callKey)
		if err != nil {
			return nil, err
		}
		if ap == nil {
			ap, err = inv.Svc.Approvals.RequestTool(rc.Ctx, rc.TenantID, rc.RunID, opts.NodeID, callKey, ref, "risk_based", summary, map[string]any{"callable": ref, "args": args, "effect": effect}, rc.UserID)
			if err != nil {
				return nil, err
			}
			rc.Emit(events.ApprovalRequired, map[string]any{"approval_id": ap.ID, "callable": ref, "args_summary": summarize(args), "node_id": opts.NodeID})
			_ = rc.Checkpoint()
			return nil, &ApprovalPendingError{ApprovalID: ap.ID, Key: callKey, NodeID: opts.NodeID, Summary: summary}
		}
		switch ap.Status {
		case "approved":
		case "rejected":
			return nil, apperr.New(apperr.CodeApprovalRejected, "审批被驳回")
		case "expired":
			return nil, apperr.New(apperr.CodeApprovalExpired, "审批已超时")
		default:
			return nil, &ApprovalPendingError{ApprovalID: ap.ID, Key: callKey, NodeID: opts.NodeID, Summary: summary}
		}
	}
	var out map[string]any
	var err error
	if name == "knowledge_search" {
		query, _ := args["query"].(string)
		if strings.TrimSpace(query) == "" {
			return nil, apperr.New(apperr.CodeValidation, "query 不能为空")
		}
		topK := 6
		if v, ok := args["top_k"].(float64); ok && v > 0 {
			topK = int(v)
		}
		if topK > 10 {
			topK = 10
		}
		if inv.Svc.Knowledge == nil {
			return nil, apperr.New(apperr.CodeToolFailed, "知识库服务未初始化")
		}
		scope, serr := inv.Svc.Authz.Scope(rc.Ctx, rc.Principal())
		if serr != nil {
			return nil, serr
		}
		res, serr := inv.Svc.Knowledge.Search(rc.Ctx, scope, knowledge.SearchRequest{Query: query, DatasetIDs: rc.KnowledgeDatasets, TopK: topK})
		if serr != nil {
			rc.Emit(events.ToolFailed, map[string]any{"callable": ref, "builtin": true, "error": serr.Error()})
			return nil, serr
		}
		hits := make([]map[string]any, 0, len(res.Hits))
		for _, h := range res.Hits {
			hits = append(hits, map[string]any{
				"document_id": h.DocumentID, "dataset_id": h.DatasetID, "filename": h.Filename,
				"page_from": h.PageFrom, "page_to": h.PageTo, "section": h.SectionPath,
				"score": h.Score, "quote": h.Quote,
			})
		}
		out = map[string]any{"query": query, "hits": hits, "count": len(hits), "latency_ms": res.LatencyMS}
	} else if name == "memory_write" {
		content := strings.TrimSpace(stringVal(args["content"]))
		if content == "" {
			return nil, apperr.New(apperr.CodeValidation, "content 不能为空")
		}
		if r := []rune(content); len(r) > 2000 {
			content = string(r[:2000])
		}
		if len(rc.MemoryStoreIDs) == 0 {
			return nil, apperr.New(apperr.CodeValidation, "当前运行未绑定长期记忆库")
		}
		var storeID uuid.UUID
		serr := inv.Svc.St.Pool.QueryRow(rc.Ctx, `SELECT id FROM memory_stores WHERE tenant_id=$1 AND id = ANY($2) ORDER BY (scope='app') DESC, created_at LIMIT 1`, rc.TenantID, rc.MemoryStoreIDs).Scan(&storeID)
		if serr != nil {
			return nil, apperr.New(apperr.CodeNotFound, "绑定的长期记忆库不可用")
		}
		metaJSON, _ := json.Marshal(map[string]any{"source": "agent", "run_id": rc.RunID.String(), "app_id": rc.AppID, "created_by": rc.UserID.String()})
		var itemID uuid.UUID
		if ierr := inv.Svc.St.Pool.QueryRow(rc.Ctx, `INSERT INTO memory_items(store_id,tenant_id,user_id,app_id,content,meta) VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`,
			storeID, rc.TenantID, rc.UserID, rc.AppID, content, metaJSON).Scan(&itemID); ierr != nil {
			return nil, apperr.New(apperr.CodeToolFailed, "写入长期记忆失败: "+ierr.Error())
		}
		out = map[string]any{"saved": true, "id": itemID.String(), "store_id": storeID.String(), "chars": len([]rune(content))}
	} else if name == "plan_update" {
		rawItems, _ := args["items"].([]any)
		plan := make([]map[string]any, 0, len(rawItems))
		for _, it := range rawItems {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			title := strings.TrimSpace(stringVal(m["title"]))
			if title == "" {
				continue
			}
			status := strings.ToLower(strings.TrimSpace(stringVal(m["status"])))
			switch status {
			case "doing", "in_progress", "running":
				status = "doing"
			case "done", "completed", "complete":
				status = "done"
			default:
				status = "pending"
			}
			plan = append(plan, map[string]any{"title": truncate(title, 120), "status": status})
			if len(plan) >= 12 {
				break
			}
		}
		if len(plan) == 0 {
			return nil, apperr.New(apperr.CodeValidation, "items 不能为空（至少一条 {title, status}）")
		}
		rc.State["__plan"] = plan
		rc.Emit("plan.updated", map[string]any{"items": plan})
		out = map[string]any{"saved": true, "count": len(plan), "items": plan}
	} else if name == "skill_search" {
		q := strings.TrimSpace(stringVal(args["query"]))
		topK := 8
		if v, ok := args["top_k"].(float64); ok && v > 0 {
			topK = int(v)
		}
		skills, serr := inv.searchSkills(rc, q, topK)
		if serr != nil {
			return nil, serr
		}
		out = map[string]any{"query": q, "skills": skills, "count": len(skills)}
	} else if name == "skill_load" {
		ref := strings.TrimSpace(stringVal(args["ref"]))
		if ref == "" {
			key := strings.TrimSpace(stringVal(args["key"]))
			if key == "" {
				return nil, apperr.New(apperr.CodeValidation, "需要 ref 或 key")
			}
			if !strings.HasPrefix(key, "skill://") {
				key = "skill://" + key
			}
			ref = key
		}
		c, v, rerr := inv.Svc.Registry.Resolve(rc.Ctx, rc.TenantID, ref)
		if rerr != nil || c.Kind != "skill" {
			return nil, apperr.New(apperr.CodeNotFound, "技能不存在: "+ref)
		}
		var sp map[string]any
		_ = json.Unmarshal(v.Spec, &sp)
		out = map[string]any{
			"ref": c.Ref, "key": c.Key, "title": c.Title, "description": firstNonEmpty(stringVal(sp["description"]), c.Description),
			"instruction": truncate(stringVal(sp["instruction"]), 3500), "triggers": sp["triggers"], "category": sp["category"],
			"has_steps": len(stringSliceAnyLocal(sp["steps"])) > 0,
		}
	} else if name == "docgen" {
		res, derr := inv.runDocgen(rc, args)
		if derr != nil {
			rc.Emit(events.ToolFailed, map[string]any{"callable": ref, "builtin": true, "error": derr.Error()})
			return nil, derr
		}
		out = res
	} else if name == "python" {
		code, _ := args["code"].(string)
		stdin, _ := args["stdin"].(string)
		timeoutMS := 30000
		if v, ok := args["timeout_ms"].(float64); ok && v > 0 {
			timeoutMS = int(v)
		}
		res, rerr := inv.Svc.Sandbox.RunPython(rc.Ctx, rc.TenantID, rc.AppID, WorkspaceKey(rc), code, stdin, timeoutMS, true)
		if rerr != nil {
			rc.Emit(events.ToolFailed, map[string]any{"callable": ref, "error": rerr.Error()})
			return nil, rerr
		}
		if res.ExitCode != 0 {
			ee := apperr.New(apperr.CodeExecFailed, fmt.Sprintf("Python 执行失败 (exit %d): %s", res.ExitCode, truncate(res.Stderr, 400))).WithDetails(map[string]any{"stdout": truncate(res.Stdout, 1000), "stderr": truncate(res.Stderr, 1000), "exit_code": res.ExitCode})
			rc.Emit(events.ToolFailed, map[string]any{"callable": ref, "error": ee.Message})
			return nil, ee
		}
		arts := SaveArtifacts(rc, "code_interpreter", res.Artifacts)
		inv.recordUsage(rc, &registry.Callable{Key: "builtin.python", Ref: ref}, "code_seconds", int64((res.DurationMS+999)/1000))
		if inv.Svc.Audit != nil {
			_ = inv.Svc.Audit.Log(rc.Ctx, audit.LogInput{TenantID: rc.TenantID, Actor: rc.UserID.String(), ActorType: "agent", Action: "code.execute", Resource: "sandbox", ResourceID: "python", Result: "ok", RunID: &rc.RunID,
				Meta: map[string]any{"via": "code_interpreter", "code_sha256": codeFingerprint(code), "exit_code": res.ExitCode, "duration_ms": res.DurationMS, "artifacts": len(arts)}})
		}
		out = map[string]any{"stdout": res.Stdout, "stderr": res.Stderr, "exit_code": res.ExitCode, "duration_ms": res.DurationMS, "artifacts": arts, "artifacts_count": len(arts)}
	} else {
		out, err = inv.Svc.Sandbox.Execute(rc.Ctx, rc.TenantID, rc.AppID, WorkspaceKey(rc), name, args)
		if err != nil {
			rc.Emit(events.ToolFailed, map[string]any{"callable": ref, "error": err.Error()})
			return nil, err
		}
	}
	inv.recordUsage(rc, &registry.Callable{Key: "builtin." + name, Ref: ref}, "tool_calls", 1)
	if inv.Svc.Audit != nil {
		_ = inv.Svc.Audit.Log(rc.Ctx, audit.LogInput{TenantID: rc.TenantID, Actor: rc.UserID.String(), ActorType: "agent", Action: "tool.invoke", Resource: "builtin", ResourceID: ref, Result: "ok", RunID: &rc.RunID, Meta: map[string]any{"args_summary": summarize(args)}})
	}
	rc.Emit(events.ToolResult, map[string]any{"callable": ref, "builtin": true, "result_summary": summarize(out), "depth": rc.Depth})
	return out, nil
}

// ---------- tools ----------

func approvalRequired(effect, mode string) bool {
	if effect == "write" {
		if mode == "always" {
			return true
		}
		// write always requires at least risk_based approval (100% coverage)
		return true
	}
	return mode == "always"
}

func (inv *Invoker) executeTool(rc *RunContext, c *registry.Callable, v *registry.Version, spec map[string]any, args map[string]any, opts InvokeOpts) (map[string]any, error) {
	if err := rc.AddToolCall(); err != nil {
		return nil, err
	}
	effect, _ := spec["effect"].(string)
	if effect == "" {
		effect = "read"
	}
	mode, _ := spec["approval"].(string)
	callKey := opts.CallKey
	if callKey == "" {
		b, _ := json.Marshal(args)
		sum := sha256.Sum256(b)
		callKey = "adhoc:" + hex.EncodeToString(sum[:8])
	}
	if err := rc.CheckToolLoop(callKey, args); err != nil {
		return nil, err
	}
	if opts.ViaAgent && c.Kind == "tool" && !inv.isBuilder(rc) {
		pol := loadTenantPolicy(rc.Ctx, inv.Svc.St, rc.TenantID)
		if !pol.MemberConnectorIDs[c.Key] && !pol.MemberConnectorIDs[c.Ref] {
			return nil, apperr.New(apperr.CodeAuthzDenied, "工具未对普通成员开放，请联系管理员加入成员连接器白名单: "+c.Ref)
		}
	}
	summary := fmt.Sprintf("调用 %s（%s）", c.Ref, effect)
	rc.Emit(events.ToolRequested, map[string]any{"callable": c.Ref, "version": v.Version, "args": args, "depth": rc.Depth, "effect": effect})

	if approvalRequired(effect, mode) {
		ap, err := inv.Svc.Approvals.FindByCall(rc.Ctx, rc.RunID, callKey)
		if err != nil {
			return nil, err
		}
		if ap == nil {
			ap, err = inv.Svc.Approvals.RequestTool(rc.Ctx, rc.TenantID, rc.RunID, opts.NodeID, callKey, c.Ref, "risk_based", summary, map[string]any{"callable": c.Ref, "args": args, "effect": effect}, rc.UserID)
			if err != nil {
				return nil, err
			}
			rc.Emit(events.ApprovalRequired, map[string]any{"approval_id": ap.ID, "callable": c.Ref, "args_summary": summarize(args), "node_id": opts.NodeID})
			_ = rc.Checkpoint()
			return nil, &ApprovalPendingError{ApprovalID: ap.ID, Key: callKey, NodeID: opts.NodeID, Summary: summary}
		}
		switch ap.Status {
		case "approved":
			// proceed
		case "rejected":
			return nil, apperr.New(apperr.CodeApprovalRejected, "审批被驳回")
		case "expired":
			return nil, apperr.New(apperr.CodeApprovalExpired, "审批已超时")
		default:
			return nil, &ApprovalPendingError{ApprovalID: ap.ID, Key: callKey, NodeID: opts.NodeID, Summary: summary}
		}
	}

	// Valkey fixed-window tool rate limit (limits.rpm)
	if lim, ok := spec["limits"].(map[string]any); ok && inv.Svc.Cache != nil {
		if rpm, ok := lim["rpm"].(float64); ok && rpm > 0 {
			minute := time.Now().Unix() / 60
			if n, rerr := inv.Svc.Cache.IncrWindow(rc.Ctx, fmt.Sprintf("sw:rl:tool:%s:%d", c.ID.String(), minute), time.Minute); rerr == nil && n > int64(rpm) {
				return nil, apperr.New(apperr.CodeToolRateLimit, "工具调用超过限频 RPM").WithDetails(map[string]any{"rpm": rpm})
			}
		}
	}
	// circuit breaker
	if inv.Svc.Breaker != nil && inv.Svc.Breaker.Open(c.Ref) {
		return inv.toolFallback(rc, c, spec, args, apperr.New(apperr.CodeToolFailed, "工具处于熔断状态"))
	}
	out, err := inv.runTool(rc, c, spec, args)
	if err != nil {
		if inv.Svc.Breaker != nil {
			inv.Svc.Breaker.Record(c.Ref, false)
		}
		rc.Emit(events.ToolFailed, map[string]any{"callable": c.Ref, "error": err.Error()})
		return inv.toolFallback(rc, c, spec, args, err)
	}
	if inv.Svc.Breaker != nil {
		inv.Svc.Breaker.Record(c.Ref, true)
	}
	inv.recordUsage(rc, c, "tool_calls", 1)
	inv.audit(rc, c, "tool.invoke", "ok", "", opts)
	return out, nil
}

func (inv *Invoker) toolFallback(rc *RunContext, c *registry.Callable, spec map[string]any, args map[string]any, cause error) (map[string]any, error) {
	fb, _ := spec["fallback"].(map[string]any)
	handoff, _ := fb["handoff"].(string)
	if handoff != "" {
		token := uuid.NewString()
		payload, _ := json.Marshal(map[string]any{"callable": c.Ref, "args": args, "error": cause.Error()})
		_, _ = inv.Svc.St.Pool.Exec(rc.Ctx, `INSERT INTO handoffs(tenant_id,run_id,token,reason,payload) VALUES ($1,$2,$3,$4,$5)`, rc.TenantID, rc.RunID, token, cause.Error(), payload)
		deep := inv.Svc.PublicURL + "/handoff/" + token
		rc.Emit(events.ToolFailed, map[string]any{"callable": c.Ref, "error": cause.Error(), "handoff": deep})
		return nil, apperr.New(apperr.CodeToolFailed, "工具调用失败，已生成人工处理深链: "+deep).WithDetails(map[string]any{"handoff": deep, "handoff_token": token, "cause": cause.Error()})
	}
	return nil, cause
}

func (inv *Invoker) runTool(rc *RunContext, c *registry.Callable, spec map[string]any, args map[string]any) (map[string]any, error) {
	builtin, _ := spec["builtin"].(string)
	if builtin == "" {
		if httpSpec, ok := spec["http"].(map[string]any); ok {
			return inv.runHTTPTool(rc, spec, httpSpec, args)
		}
		if src, _ := spec["source"].(string); src == "mcp" {
			return inv.runMCPTool(rc, spec, args)
		}
	}
	switch builtin {
	case "builtin.echo":
		return args, nil
	case "builtin.now":
		return map[string]any{"now": time.Now().Format(time.RFC3339)}, nil
	case "builtin.erp.query":
		orderID, _ := args["order_id"].(string)
		if orderID == "" {
			orderID = "SO-1001"
		}
		return map[string]any{"order_id": orderID, "status": "已发货", "amount": 12800.0, "customer": "示例客户", "currency": "CNY"}, nil
	case "builtin.erp.create_ticket":
		orderID, _ := args["order_id"].(string)
		title, _ := args["title"].(string)
		return map[string]any{"ticket_id": "TK-" + uuid.NewString()[:8], "order_id": orderID, "title": title, "status": "created"}, nil
	default:
		if httpSpec, ok := spec["http"].(map[string]any); ok {
			return inv.runHTTPTool(rc, spec, httpSpec, args)
		}
		return nil, apperr.New(apperr.CodeToolFailed, "未实现的工具类型: "+builtin)
	}
}

func (inv *Invoker) runHTTPTool(rc *RunContext, spec, httpSpec map[string]any, args map[string]any) (map[string]any, error) {
	method, _ := httpSpec["method"].(string)
	if method == "" {
		method = http.MethodPost
	}
	rawURL, _ := httpSpec["url"].(string)
	if rawURL == "" {
		rawURL, _ = spec["url"].(string)
	}
	rawURL = substitute(rawURL, args)
	if rawURL == "" {
		return nil, apperr.New(apperr.CodeValidation, "HTTP 工具缺少 url")
	}
	if !HostAllowed(rawURL, inv.Svc.HTTPAllowlist) {
		return nil, apperr.New(apperr.CodeForbidden, "HTTP 目标不在白名单内: "+rawURL)
	}
	var body io.Reader
	if bt, ok := httpSpec["body_template"].(string); ok && bt != "" {
		body = strings.NewReader(substitute(bt, args))
	} else if b, ok := httpSpec["body"].(map[string]any); ok {
		bj, _ := json.Marshal(replaceDeep(b, args))
		body = strings.NewReader(string(bj))
	} else if strings.EqualFold(method, "GET") || strings.EqualFold(method, "DELETE") {
		body = nil
	} else {
		bj, _ := json.Marshal(args)
		body = strings.NewReader(string(bj))
	}
	req, err := http.NewRequestWithContext(rc.Ctx, strings.ToUpper(method), rawURL, body)
	if err != nil {
		return nil, apperr.New(apperr.CodeValidation, "无法构造 HTTP 请求: "+err.Error())
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-SuperWork-Run", rc.RunID.String())
	if hdrs, ok := httpSpec["headers"].(map[string]any); ok {
		for k, v := range hdrs {
			req.Header.Set(k, substitute(fmt.Sprint(v), args))
		}
	}
	if cid, ok := spec["credential_id"].(string); ok && cid != "" {
		if id, err := uuid.Parse(cid); err == nil {
			if secret, serr := inv.Svc.Cred.Secret(rc.Ctx, rc.TenantID, id); serr == nil && secret != "" && req.Header.Get("Authorization") == "" {
				req.Header.Set("Authorization", "Bearer "+secret)
			}
		}
	}
	timeout := 30 * time.Second
	if ms, ok := httpSpec["timeout_ms"].(float64); ok && ms > 0 {
		timeout = time.Duration(ms) * time.Millisecond
	}
	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, apperr.New(apperr.CodeToolFailed, "HTTP 调用失败: "+err.Error()).Retry()
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		return nil, apperr.New(apperr.CodeToolFailed, fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 200))).Retry()
	}
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return map[string]any{"status": resp.StatusCode, "body": string(raw)}, nil
	}
	if m, ok := parsed.(map[string]any); ok {
		return m, nil
	}
	return map[string]any{"status": resp.StatusCode, "body": parsed}, nil
}

func (inv *Invoker) runMCPTool(rc *RunContext, spec map[string]any, args map[string]any) (map[string]any, error) {
	server, _ := spec["mcp_server"].(string)
	toolName, _ := spec["mcp_tool"].(string)
	if server == "" || toolName == "" {
		return nil, apperr.New(apperr.CodeValidation, "MCP 工具缺少 mcp_server/mcp_tool")
	}
	if !HostAllowed(server, inv.Svc.HTTPAllowlist) {
		return nil, apperr.New(apperr.CodeForbidden, "MCP 地址不在白名单内")
	}
	payload := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": toolName, "arguments": args}}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(rc.Ctx, http.MethodPost, server, strings.NewReader(string(b)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, apperr.New(apperr.CodeToolFailed, "MCP 调用失败: "+err.Error()).Retry()
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var rpc struct {
		Result map[string]any `json:"result"`
		Error  map[string]any `json:"error"`
	}
	if err := json.Unmarshal(raw, &rpc); err != nil {
		return nil, apperr.New(apperr.CodeToolFailed, "MCP 响应无法解析")
	}
	if rpc.Error != nil {
		return nil, apperr.New(apperr.CodeToolFailed, fmt.Sprintf("MCP 错误: %v", rpc.Error["message"]))
	}
	return rpc.Result, nil
}

// executeSkill expands a skill into steps within the caller run.
func (inv *Invoker) executeSkill(rc *RunContext, c *registry.Callable, v *registry.Version, spec map[string]any, args map[string]any) (map[string]any, error) {
	if inv.ExecSkill != nil {
		return inv.ExecSkill(rc, c, v, spec, args)
	}
	steps, _ := spec["steps"].([]any)
	if len(steps) == 0 {
		// instruction-only skill (e.g. imported SKILL.md): return the guidance text as the tool result.
		if ins, _ := spec["instruction"].(string); strings.TrimSpace(ins) != "" {
			return map[string]any{"content": ins, "instruction": ins, "description": stringVal(spec["description"])}, nil
		}
	}
	ctx := map[string]any{"input": args}
	for i, st := range steps {
		sm, ok := st.(map[string]any)
		if !ok {
			continue
		}
		if ref, _ := sm["callable"].(string); ref != "" {
			stepArgs, _ := sm["args"].(map[string]any)
			if stepArgs == nil {
				stepArgs = args
			}
			out, err := inv.Invoke(rc, ref, resolveDeep(stepArgs, ctx).(map[string]any), InvokeOpts{CallKey: fmt.Sprintf("skill:%s:%d", c.Key, i), NodeID: "skill-" + fmt.Sprint(i)})
			if err != nil {
				return nil, err
			}
			if as, _ := sm["as"].(string); as != "" {
				ctx[as] = out
			}
			if varName, _ := sm["var"].(string); varName != "" {
				ctx[varName] = out
			}
		} else if prompt, _ := sm["prompt"].(string); prompt != "" {
			resp, err := inv.Svc.Model.Chat(rc.Ctx, rc.TenantID, stringVal(spec["model"]), modelgw.ChatRequest{Messages: []modelgw.Message{{Role: "system", Content: stringVal(spec["instruction"])}, {Role: "user", Content: substitute(prompt, ctx)}}})
			if err != nil {
				return nil, err
			}
			_ = rc.AddTokens(resp.Usage.TotalTokens)
			if as, _ := sm["as"].(string); as != "" {
				ctx[as] = resp.Content
			}
		}
	}
	if out, ok := ctx["output"].(map[string]any); ok {
		return out, nil
	}
	return ctx, nil
}

// ---------- helpers ----------

func summarize(v any) string {
	b, _ := json.Marshal(v)
	s := string(b)
	r := []rune(s)
	if len(r) > 240 {
		return string(r[:240]) + "..."
	}
	return s
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

func stringVal(v any) string {
	s, _ := v.(string)
	return s
}

// substitute replaces {{a.b}} placeholders in a string with values from ctx.
func substitute(tpl string, ctx map[string]any) string {
	var sb strings.Builder
	for {
		i := strings.Index(tpl, "{{")
		if i < 0 {
			sb.WriteString(tpl)
			break
		}
		j := strings.Index(tpl[i+2:], "}}")
		if j < 0 {
			sb.WriteString(tpl)
			break
		}
		sb.WriteString(tpl[:i])
		key := strings.TrimSpace(tpl[i+2 : i+2+j])
		v := lookup(ctx, key)
		switch x := v.(type) {
		case string:
			sb.WriteString(x)
		case nil:
			sb.WriteString("")
		default:
			b, _ := json.Marshal(x)
			sb.WriteString(string(b))
		}
		tpl = tpl[i+2+j+2:]
	}
	return sb.String()
}

func lookup(ctx map[string]any, key string) any {
	if key == "" {
		return nil
	}
	parts := strings.Split(key, ".")
	var cur any = ctx
	for _, p := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur, ok = m[p]
		if !ok {
			return nil
		}
	}
	return cur
}

func replaceDeep(v any, args map[string]any) any {
	switch x := v.(type) {
	case string:
		return substitute(x, args)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, vv := range x {
			out[k] = replaceDeep(vv, args)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, vv := range x {
			out[i] = replaceDeep(vv, args)
		}
		return out
	default:
		return v
	}
}

// resolveDeep resolves templates in v; a string that is exactly one placeholder keeps the referenced value's type.
func resolveDeep(v any, ctx map[string]any) any {
	switch x := v.(type) {
	case string:
		trim := strings.TrimSpace(x)
		if strings.HasPrefix(trim, "{{") && strings.HasSuffix(trim, "}}") && strings.Count(trim, "{{") == 1 {
			return lookup(ctx, strings.TrimSpace(trim[2:len(trim)-2]))
		}
		return substitute(x, ctx)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, vv := range x {
			out[k] = resolveDeep(vv, ctx)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, vv := range x {
			out[i] = resolveDeep(vv, ctx)
		}
		return out
	default:
		return v
	}
}

// HostAllowed enforces the outbound HTTP allowlist (exact host, suffix ".domain.com" or "*").
func HostAllowed(rawURL string, allowlist []string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, a := range allowlist {
		a = strings.ToLower(strings.TrimSpace(a))
		if a == "*" || a == host {
			return true
		}
		if strings.HasPrefix(a, ".") && strings.HasSuffix(host, a) {
			return true
		}
		if strings.HasPrefix(a, "*.") && strings.HasSuffix(host, a[1:]) {
			return true
		}
	}
	return false
}

// ---------- circuit breaker ----------

type breakerState struct {
	fails     int
	openUntil time.Time
}

type Breaker struct {
	mu    sync.Mutex
	state map[string]*breakerState
}

func NewBreaker() *Breaker { return &Breaker{state: map[string]*breakerState{}} }

func (b *Breaker) Open(key string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.state[key]
	return s != nil && time.Now().Before(s.openUntil)
}

func (b *Breaker) Record(key string, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.state[key]
	if s == nil {
		s = &breakerState{}
		b.state[key] = s
	}
	if ok {
		s.fails = 0
		return
	}
	s.fails++
	if s.fails >= 5 {
		s.openUntil = time.Now().Add(60 * time.Second)
		s.fails = 0
	}
}


func codeFingerprint(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}
