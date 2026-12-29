package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"superwork/internal/agent"
	"superwork/internal/apperr"
	"superwork/internal/audit"
	"superwork/internal/callable"
	"superwork/internal/events"
	"superwork/internal/jobs"
	"superwork/internal/knowledge"
	"superwork/internal/modelgw"
	"superwork/internal/quota"
	"superwork/internal/registry"
	"superwork/internal/sandbox"
	"superwork/internal/workflow"
)

// SetExecutors wires workflow/agent executors (called after construction to avoid init cycles).
func (s *Service) SetExecutors(wf *workflow.Service, ag *agent.Service) {
	s.wf = wf
	s.ag = ag
}

// RegisterHandlers registers run job handlers on the shared worker.
func (s *Service) RegisterHandlers(w *jobs.Worker) {
	w.Handle("run.execute", func(ctx context.Context, payload json.RawMessage) error {
		return s.executeRunJob(ctx, payload)
	})
	w.Handle("run.resume", func(ctx context.Context, payload json.RawMessage) error {
		return s.executeRunJob(ctx, payload)
	})
}

func (s *Service) executeRunJob(ctx context.Context, payload json.RawMessage) error {
	var p struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(payload, &p); err != nil || p.RunID == "" {
		return fmt.Errorf("bad run job payload")
	}
	id, err := uuid.Parse(p.RunID)
	if err != nil {
		return err
	}
	return s.ExecuteRun(ctx, id)
}

// ExecuteRun executes (or resumes) a run from its latest checkpoint.
func (s *Service) ExecuteRun(ctx context.Context, runID uuid.UUID) error {
	r, err := scanRun(s.st.Pool.QueryRow(ctx, `SELECT `+runCols+` FROM runs WHERE id=$1`, runID))
	if err != nil {
		return err
	}
	if isTerminal(r.Status) || r.Status == "waiting_approval" || r.Status == "waiting_input" {
		return nil
	}
	tag, err := s.st.Pool.Exec(ctx, `UPDATE runs SET status='running', started_at=COALESCE(started_at,now()), error=NULL, updated_at=now() WHERE id=$1 AND status IN ('queued','running')`, runID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	state, seq, err := s.latestState(ctx, runID)
	if err != nil {
		return err
	}
	em, err := events.NewEmitter(ctx, s.st, runID)
	if err != nil {
		return err
	}
	if em.Seq() == 0 {
		_, _ = em.Emit(ctx, events.RunStarted, map[string]any{"callable": r.RootRef, "version": r.RootVersion, "input_summary": summarizeJSON(r.Input)})
	}
	_, _ = em.Emit(ctx, events.RunStatusChanged, map[string]any{"status": "running", "previous": "queued"})

	rc := callable.NewRunContext(ctx, s.svc)
	rc.RunID = r.ID
	rc.TenantID = r.TenantID
	rc.SpaceID = r.SpaceID
	rc.UserID = r.UserID
	rc.AppID = r.AppID
	rc.SessionID = r.SessionID
	rc.Emitter = em
	rc.State = state
	if len(rc.State) == 0 {
		rc.State = map[string]any{}
	}
	// tenant role for authz
	_ = s.st.Pool.QueryRow(ctx, `SELECT role FROM memberships WHERE tenant_id=$1 AND user_id=$2`, r.TenantID, r.UserID).Scan(&rc.TenantRole)
	if rc.TenantRole == "" {
		rc.TenantRole = "member"
	}
	_ = json.Unmarshal(r.Budget, &rc.Budget)
	if rc.Budget.MaxSteps == 0 {
		rc.Budget = callable.DefaultBudget()
	}
	// Resolve capability flags for this run's user (code/claw/AI toggles) and app mode.
	if s.caps != nil {
		if caps, cerr := s.caps.Resolve(ctx, r.UserID, r.TenantID); cerr == nil && caps != nil {
			rc.AllowCode = caps.Code
			rc.AllowClaw = caps.Claw
		}
	}
	appCfg := map[string]any{}
	if r.AppID != nil {
		var appKind, appStatus string
		var appCfgRaw []byte
		if qerr := s.st.Pool.QueryRow(ctx, `SELECT kind, status, config FROM apps WHERE id=$1 AND tenant_id=$2`, *r.AppID, r.TenantID).Scan(&appKind, &appStatus, &appCfgRaw); qerr == nil {
			rc.AppKind = appKind
			if appStatus == "published" {
				var verCfg []byte
				if verr := s.st.Pool.QueryRow(ctx, `SELECT config FROM app_versions WHERE app_id=$1 ORDER BY version DESC LIMIT 1`, *r.AppID).Scan(&verCfg); verr == nil && len(verCfg) > 0 {
					appCfgRaw = verCfg
				}
			}
			_ = json.Unmarshal(appCfgRaw, &appCfg)
			if b, ok := appCfg["code_interpreter"].(bool); ok {
				rc.CodeInterpreter = b
			}
		}
	}
	seqVar := seq
	rc.SaveCheckpoint = func(cctx context.Context) error {
		sj, err := json.Marshal(rc.State)
		if err != nil {
			return err
		}
		seqVar++
		_, err = s.st.Pool.Exec(cctx, `INSERT INTO run_checkpoints(run_id,seq,state) VALUES ($1,$2,$3) ON CONFLICT (run_id,seq) DO UPDATE SET state=EXCLUDED.state`, runID, seqVar, sj)
		return err
	}

	// dispatch root
	var out map[string]any
	rootKind := "workflow"
	var execErr error
	// Runtime gates: Claw workspace tools and code interpreter require capability + flags.
	if rc.AppKind == "claw" && !rc.AllowClaw {
		execErr = apperr.New(apperr.CodeSandboxDisabled, "Claw 工作区能力未启用：需管理员开启 Claw 开关并部署代码沙箱")
	} else if rc.CodeInterpreter && !rc.AllowCode {
		execErr = apperr.New(apperr.CodeSandboxDisabled, "代码解释器未启用：需管理员开启代码执行并部署代码沙箱")
	} else if strings.HasPrefix(r.RootRef, "app://") {
		rootKind = "standard"
		out, execErr = s.execStandardApp(rc, r)
	} else {
		if r.RootCallableID == nil {
			execErr = apperr.New(apperr.CodeInternal, "run 缺少 root callable")
		} else {
			c, v, rerr := s.reg.ResolveByID(ctx, r.TenantID, *r.RootCallableID, r.RootVersion)
			if rerr != nil {
				execErr = rerr
			} else {
				rootKind = c.Kind
				var spec map[string]any
				_ = json.Unmarshal(v.Spec, &spec)
				var input map[string]any
				_ = json.Unmarshal(r.Input, &input)
				if input == nil {
					input = map[string]any{}
				}
				if rootKind == "agent" {
					rc.Depth = 0
					spec = mergeAppAgentSpec(appCfg, spec)
					applyRunOverrides(spec, input)
					s.pushInputFiles(ctx, rc, input)
					// record call stack so agent state keys are stable across resume
					rc.CallStack = []string{fmt.Sprintf("%s@%d", c.Ref, v.Version)}
					out, execErr = s.ag.Execute(rc, c, v, spec, input)
					rc.CallStack = nil
				} else if rootKind == "tool" || rootKind == "skill" {
					rc.Depth = 0
					out, execErr = s.inv.Invoke(rc, c.Ref, input, callable.InvokeOpts{CallKey: "root:" + runID.String(), NodeID: "root"})
				} else {
					rc.Depth = 0
					rc.CallStack = []string{fmt.Sprintf("%s@%d", c.Ref, v.Version)}
					out, execErr = s.wf.Execute(rc, c, v, spec, input)
					rc.CallStack = nil
				}
			}
		}
	}

	// context cancelled (shutdown): leave run in running state for crash recovery
	if ctx.Err() != nil && execErr != nil {
		usageJSON, _ := json.Marshal(rc.Usage())
		_, _ = s.st.Pool.Exec(context.Background(), `UPDATE runs SET status='queued', usage=$2, updated_at=now() WHERE id=$1 AND status='running'`, runID, usageJSON)
		return ctx.Err()
	}

	usageJSON, _ := json.Marshal(rc.Usage())

	var ap *callable.ApprovalPendingError
	var ip *callable.InputPendingError
	switch {
	case execErr == nil:
		outJSON, _ := json.Marshal(out)
		tag, uerr := s.st.Pool.Exec(ctx, `UPDATE runs SET status='succeeded', output=$2, usage=$3, ended_at=now(), updated_at=now() WHERE id=$1 AND status='running'`, runID, outJSON, usageJSON)
		if uerr != nil {
			return uerr
		}
		if tag.RowsAffected() == 0 {
			// cancelled concurrently
			_, _ = em.Emit(ctx, events.RunFinished, map[string]any{"status": "cancelled"})
			return nil
		}
		if r.SessionID != nil && rootKind != "agent" {
			s.persistAssistantMessage(ctx, r, out)
		}
		_, _ = em.Emit(ctx, events.RunFinished, map[string]any{"status": "succeeded", "output_summary": summarizeJSON(outJSON)})
		_ = s.audit.Log(ctx, audit.LogInput{TenantID: r.TenantID, Actor: r.UserID.String(), ActorType: "agent", Action: "run.completed", Resource: "run", ResourceID: runID.String(), Result: "ok", RunID: &runID, Meta: map[string]any{"status": "succeeded"}})
	case errors.As(execErr, &ap):
		_, _ = s.st.Pool.Exec(ctx, `UPDATE runs SET status='waiting_approval', usage=$2, updated_at=now() WHERE id=$1 AND status='running'`, runID, usageJSON)
		_, _ = em.Emit(ctx, events.RunStatusChanged, map[string]any{"status": "waiting_approval", "approval_id": ap.ApprovalID, "node_id": ap.NodeID})
		_ = s.audit.Log(ctx, audit.LogInput{TenantID: r.TenantID, Actor: r.UserID.String(), ActorType: "agent", Action: "run.waiting_approval", Resource: "approval", ResourceID: ap.ApprovalID.String(), RunID: &runID, Meta: map[string]any{"summary": ap.Summary}})
	case errors.As(execErr, &ip):
		ej, _ := json.Marshal(&apperr.E{Code: "E_INPUT_REQUIRED", Message: ip.Prompt, Details: map[string]any{"node_id": ip.NodeID, "prompt": ip.Prompt, "kind": ip.Kind, "options": ip.Options}})
		_, _ = s.st.Pool.Exec(ctx, `UPDATE runs SET status='waiting_input', error=$2, usage=$3, updated_at=now() WHERE id=$1 AND status='running'`, runID, ej, usageJSON)
		_, _ = em.Emit(ctx, events.RunStatusChanged, map[string]any{"status": "waiting_input", "node_id": ip.NodeID, "prompt": ip.Prompt, "kind": ip.Kind, "options": ip.Options})
	default:
		ae := apperr.Wrap(execErr)
		ej, _ := json.Marshal(ae)
		_, _ = s.st.Pool.Exec(ctx, `UPDATE runs SET status='failed', error=$2, usage=$3, ended_at=now(), updated_at=now() WHERE id=$1 AND status='running'`, runID, ej, usageJSON)
		_, _ = em.Emit(ctx, events.ErrorEvent, map[string]any{"code": ae.Code, "message": ae.Message})
		_, _ = em.Emit(ctx, events.RunFinished, map[string]any{"status": "failed", "error": map[string]any{"code": ae.Code, "message": ae.Message}})
		_ = s.audit.Log(ctx, audit.LogInput{TenantID: r.TenantID, Actor: r.UserID.String(), ActorType: "agent", Action: "run.failed", Resource: "run", ResourceID: runID.String(), Result: "error", RunID: &runID, Meta: map[string]any{"code": ae.Code, "message": ae.Message}})
	}
	return nil
}

func (s *Service) persistAssistantMessage(ctx context.Context, r *Run, out map[string]any) {
	text := ""
	for _, k := range []string{"content", "reply", "text", "answer"} {
		if v, ok := out[k].(string); ok && v != "" {
			text = v
			break
		}
	}
	if text == "" {
		b, _ := json.Marshal(out)
		text = string(b)
	}
	cj, _ := json.Marshal(map[string]any{"text": text})
	var cit []byte
	if c, ok := out["citations"]; ok {
		cit, _ = json.Marshal(c)
	}
	_, _ = s.st.Pool.Exec(ctx, `INSERT INTO messages(session_id,run_id,role,content,citations) VALUES ($1,$2,'assistant',$3,$4)`, *r.SessionID, r.ID, cj, cit)
}

// execStandardApp handles the standard app mode: system prompt + optional knowledge + chat history.
func (s *Service) execStandardApp(rc *callable.RunContext, r *Run) (map[string]any, error) {
	appID := strings.TrimPrefix(r.RootRef, "app://")
	id, err := uuid.Parse(appID)
	if err != nil {
		return nil, apperr.New(apperr.CodeValidation, "非法 app 引用")
	}
	var status string
	var cfgRaw []byte
	if err := s.st.Pool.QueryRow(rc.Ctx, `SELECT status, config FROM apps WHERE id=$1 AND tenant_id=$2`, id, r.TenantID).Scan(&status, &cfgRaw); err != nil {
		return nil, err
	}
	if status == "published" {
		var verCfg []byte
		if verr := s.st.Pool.QueryRow(rc.Ctx, `SELECT config FROM app_versions WHERE app_id=$1 ORDER BY version DESC LIMIT 1`, id).Scan(&verCfg); verr == nil && len(verCfg) > 0 {
			cfgRaw = verCfg
		}
	}
	cfg := map[string]any{}
	_ = json.Unmarshal(cfgRaw, &cfg)
	systemPrompt, _ := cfg["prompt"].(string)
	if strings.TrimSpace(systemPrompt) == "" {
		systemPrompt = "你是企业智能助手，请用中文简洁准确地回答问题。"
	}
	var input map[string]any
	_ = json.Unmarshal(r.Input, &input)
	query := inputText(input)

	var citations any
	ctxText := ""
	dsIDs := parseUUIDList(cfg["knowledge"])
	scope, serr := s.authz.Scope(rc.Ctx, rc.Principal())
	if serr == nil && len(dsIDs) > 0 && strings.TrimSpace(query) != "" {
		if res, e := s.svc.Knowledge.Search(rc.Ctx, scope, knowledge.SearchRequest{Query: query, DatasetIDs: dsIDs, TopK: 6}); e == nil && len(res.Hits) > 0 {
			var sb strings.Builder
			for i, h := range res.Hits {
				sb.WriteString(fmt.Sprintf("[%d] %s 第%d页: %s\n", i+1, h.Filename, h.PageFrom, h.Quote))
			}
			ctxText = sb.String()
			citations = res.Hits
			systemPrompt += "\n\n请仅依据以下资料回答，并使用 [编号] 引用：\n" + ctxText
		}
	}

	// long-term memory injection (app-level and user-level items)
	if rawStores, ok := cfg["memory_stores"]; ok {
		for _, sid := range parseUUIDList(rawStores) {
			rows, qerr := s.st.Pool.Query(rc.Ctx, `SELECT i.content FROM memory_items i JOIN memory_stores m ON m.id=i.store_id
				WHERE i.store_id=$1 AND m.tenant_id=$2 AND (m.scope='app' OR i.user_id=$3) ORDER BY i.created_at DESC LIMIT 20`, sid, r.TenantID, r.UserID)
			if qerr != nil {
				continue
			}
			var lines []string
			for rows.Next() {
				var c string
				if err := rows.Scan(&c); err == nil && strings.TrimSpace(c) != "" {
					lines = append(lines, "- "+strings.TrimSpace(c))
				}
			}
			rows.Close()
			if len(lines) > 0 {
				systemPrompt += "\n\n[长期记忆]\n" + strings.Join(lines, "\n")
			}
		}
	}

	var msgs []modelgw.Message
	msgs = append(msgs, modelgw.Message{Role: "system", Content: systemPrompt})
	// session history (messages created before this run)
	if r.SessionID != nil {
		rows, herr := s.st.Pool.Query(rc.Ctx, `SELECT role, content FROM messages WHERE session_id=$1 AND (run_id IS NULL OR run_id <> $2) AND created_at <= $3 ORDER BY created_at DESC LIMIT 20`, *r.SessionID, r.ID, r.CreatedAt)
		if herr == nil {
			var hist []modelgw.Message
			for rows.Next() {
				var role string
				var content []byte
				if err := rows.Scan(&role, &content); err != nil || (role != "user" && role != "assistant") {
					continue
				}
				var co map[string]any
				_ = json.Unmarshal(content, &co)
				t, _ := co["text"].(string)
				if t == "" {
					continue
				}
				hist = append([]modelgw.Message{{Role: role, Content: t}}, hist...)
			}
			rows.Close()
			msgs = append(msgs, hist...)
		}
	}
	msgs = append(msgs, modelgw.Message{Role: "user", Content: query})
	modelKey, _ := cfg["model"].(string)
	resp, err := s.svc.Model.Chat(rc.Ctx, rc.TenantID, modelKey, modelgw.ChatRequest{Messages: msgs})
	if err != nil {
		return nil, err
	}
	_ = s.svc.Quota.Record(rc.Ctx, quota.UsageRecord{TenantID: rc.TenantID, SpaceID: &rc.SpaceID, UserID: &rc.UserID, AppID: rc.AppID, RunID: &rc.RunID, Kind: "model_tokens", Qty: int64(resp.Usage.TotalTokens), Unit: "tokens", Model: resp.Model})
	if err := rc.AddTokens(resp.Usage.TotalTokens); err != nil {
		return nil, err
	}
	rc.Emit(events.MessageCompleted, map[string]any{"role": "assistant", "content": resp.Content})
	out := map[string]any{"content": resp.Content, "text": resp.Content, "reply": resp.Content}
	if citations != nil {
		out["citations"] = citations
	}
	return out, nil
}

func parseUUIDList(v any) []uuid.UUID {
	var out []uuid.UUID
	if arr, ok := v.([]any); ok {
		for _, x := range arr {
			if s, ok := x.(string); ok {
				if id, err := uuid.Parse(s); err == nil {
					out = append(out, id)
				}
			}
		}
	}
	return out
}

func summarizeJSON(raw []byte) string {
	s := string(raw)
	rs := []rune(s)
	if len(rs) > 300 {
		return string(rs[:300]) + "..."
	}
	return s
}

var _ = time.Now
var _ = registry.Ref

// mergeAppAgentSpec overlays application-level resource bindings onto the bound Agent spec so
// that configuration made in the app editor takes effect at runtime. Published callable
// versions are never mutated; the merged copy lives only for this run.
func mergeAppAgentSpec(appCfg, spec map[string]any) map[string]any {
	out := make(map[string]any, len(spec)+8)
	for k, v := range spec {
		out[k] = v
	}
	if len(appCfg) == 0 {
		return out
	}
	mergeRefs := func(vals ...any) []any {
		seen := map[string]bool{}
		list := []any{}
		add := func(raw any) {
			switch x := raw.(type) {
			case string:
				for _, p := range strings.Split(x, ",") {
					p = strings.TrimSpace(p)
					if p != "" && !seen[p] {
						seen[p] = true
						list = append(list, p)
					}
				}
			case []any:
				for _, it := range x {
					if str, ok := it.(string); ok && strings.TrimSpace(str) != "" && !seen[str] {
						seen[str] = true
						list = append(list, str)
					}
				}
			case []string:
				for _, str := range x {
					if strings.TrimSpace(str) != "" && !seen[str] {
						seen[str] = true
						list = append(list, str)
					}
				}
			}
		}
		for _, v := range vals {
			add(v)
		}
		return list
	}
	// Tools: merge app tools plus agent-declared allowed_callables/tools.
	if l := mergeRefs(spec["allowed_callables"], spec["tools"], appCfg["tools"]); len(l) > 0 {
		out["allowed_callables"] = l
		delete(out, "tools")
	}
	for _, key := range []string{"sub_agents", "skills", "memory_stores", "builtin_tools"} {
		if l := mergeRefs(spec[key], appCfg[key]); len(l) > 0 {
			if key == "sub_agents" && len(l) > 20 {
				l = l[:20]
			}
			out[key] = l
		}
	}
	if l := mergeRefs(spec["knowledge"], appCfg["knowledge"]); len(l) > 0 {
		out["knowledge"] = l
	}
	if m, _ := appCfg["model"].(string); strings.TrimSpace(m) != "" {
		out["model"] = m
	}
	if p, _ := appCfg["prompt"].(string); strings.TrimSpace(p) != "" {
		ins, _ := out["instruction"].(string)
		if ins == "" {
			ins, _ = out["prompt"].(string)
		}
		out["instruction"] = ins + "\n\n[应用级补充指令]\n" + p
	}
	return out
}

// applyRunOverrides applies per-run choices from the workbench composer (model / skills / tools)
// on top of the merged app+agent spec without mutating published versions.
func applyRunOverrides(spec, input map[string]any) {
	if spec == nil || input == nil {
		return
	}
	if m, _ := input["__model"].(string); strings.TrimSpace(m) != "" {
		spec["model"] = strings.TrimSpace(m)
	}
	union := func(key string, extra any) {
		arr, ok := extra.([]any)
		if !ok || len(arr) == 0 {
			return
		}
		seen := map[string]bool{}
		out := []any{}
		addOne := func(v any) {
			s, ok := v.(string)
			if !ok {
				return
			}
			s = strings.TrimSpace(s)
			if s != "" && !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
		switch x := spec[key].(type) {
		case []any:
			for _, v := range x {
				addOne(v)
			}
		case string:
			for _, p := range strings.Split(x, ",") {
				addOne(p)
			}
		}
		for _, v := range arr {
			addOne(v)
		}
		spec[key] = out
	}
	union("skills", input["__skills"])
	union("allowed_callables", input["__tools"])
}

// pushInputFiles stages uploaded chat attachments into the sandbox workspace input/ directory
// (session-scoped, so later turns in the same conversation can read them without re-upload).
func (s *Service) pushInputFiles(ctx context.Context, rc *callable.RunContext, input map[string]any) {
	if s.svc == nil || s.svc.Sandbox == nil || s.svc.Obj == nil || rc == nil || input == nil {
		return
	}
	raw, _ := input["__files"].([]any)
	if len(raw) == 0 {
		return
	}
	files := make([]sandbox.FileInput, 0, len(raw))
	for _, it := range raw {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		key, _ := m["s3_key"].(string)
		name, _ := m["name"].(string)
		if key == "" || name == "" {
			continue
		}
		data, gerr := s.svc.Obj.Get(ctx, key)
		if gerr != nil || len(data) == 0 || len(data) > 20<<20 {
			continue
		}
		safe := filepath.Base(name)
		if safe == "" || safe == "." || safe == "/" || strings.Contains(safe, "..") {
			continue
		}
		files = append(files, sandbox.FileInput{Name: "input/" + safe, Data: data})
	}
	if len(files) == 0 {
		return
	}
	if err := s.svc.Sandbox.PutFiles(ctx, rc.TenantID, rc.AppID, callable.WorkspaceKey(rc), files); err != nil {
		log.Printf("stage attachments to sandbox failed: %v", err)
	}
}
