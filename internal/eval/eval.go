package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"superwork/internal/apperr"
	"superwork/internal/identity"
	"superwork/internal/modelgw"
	"superwork/internal/registry"
	"superwork/internal/run"
	"superwork/internal/store"
)

type Service struct {
	st   *store.Store
	reg  *registry.Service
	runs *run.Service
	mw   *modelgw.Service
}

func New(st *store.Store, reg *registry.Service, runs *run.Service, mw *modelgw.Service) *Service {
	return &Service{st: st, reg: reg, runs: runs, mw: mw}
}

type CaseInput struct {
	Input      map[string]any `json:"input"`
	Expected   map[string]any `json:"expected"`
	Assertions []any          `json:"assertions"`
}

func (s *Service) CreateSet(ctx context.Context, tenantID uuid.UUID, name, desc, packID string, cases []CaseInput) (uuid.UUID, error) {
	if strings.TrimSpace(name) == "" {
		return uuid.Nil, apperr.New(apperr.CodeValidation, "评测集名称不能为空")
	}
	var id uuid.UUID
	err := s.st.Tx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO eval_sets(tenant_id,pack_id,name,description) VALUES ($1,$2,$3,$4) RETURNING id`, tenantID, packID, name, desc).Scan(&id); err != nil {
			return err
		}
		for _, c := range cases {
			ij, _ := json.Marshal(c.Input)
			ej, _ := json.Marshal(c.Expected)
			aj, _ := json.Marshal(c.Assertions)
			if c.Assertions == nil {
				aj = []byte("[]")
			}
			if _, err := tx.Exec(ctx, `INSERT INTO eval_cases(set_id,input,expected,assertions) VALUES ($1,$2,$3,$4)`, id, ij, ej, aj); err != nil {
				return err
			}
		}
		return nil
	})
	return id, err
}

func (s *Service) ListSets(ctx context.Context, tenantID uuid.UUID) ([]map[string]any, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT s.id,s.name,s.description,s.pack_id,s.version,s.created_at,(SELECT count(*) FROM eval_cases c WHERE c.set_id=s.id) FROM eval_sets s WHERE s.tenant_id=$1 ORDER BY s.created_at DESC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var name, desc, pack string
		var ver, cnt int
		var created time.Time
		if err := rows.Scan(&id, &name, &desc, &pack, &ver, &created, &cnt); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "name": name, "description": desc, "pack_id": pack, "version": ver, "created_at": created, "case_count": cnt})
	}
	return out, rows.Err()
}

func (s *Service) GetSet(ctx context.Context, tenantID, id uuid.UUID) (map[string]any, error) {
	var sid uuid.UUID
	var name, desc, pack string
	var ver int
	var created time.Time
	err := s.st.Pool.QueryRow(ctx, `SELECT id,name,description,pack_id,version,created_at FROM eval_sets WHERE id=$1 AND tenant_id=$2`, id, tenantID).Scan(&sid, &name, &desc, &pack, &ver, &created)
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "评测集不存在")
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.st.Pool.Query(ctx, `SELECT id,input,expected,assertions FROM eval_cases WHERE set_id=$1 ORDER BY created_at`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cases := []map[string]any{}
	for rows.Next() {
		var cid uuid.UUID
		var in, ex, as []byte
		if err := rows.Scan(&cid, &in, &ex, &as); err != nil {
			return nil, err
		}
		cases = append(cases, map[string]any{"id": cid, "input": json.RawMessage(in), "expected": json.RawMessage(ex), "assertions": json.RawMessage(as)})
	}
	return map[string]any{"id": sid, "name": name, "description": desc, "pack_id": pack, "version": ver, "created_at": created, "cases": cases}, rows.Err()
}

func (s *Service) CreateEvaluator(ctx context.Context, tenantID uuid.UUID, name, kind string, config map[string]any) (uuid.UUID, error) {
	if kind != "llm_judge" && kind != "rule" && kind != "retrieval" {
		return uuid.Nil, apperr.New(apperr.CodeValidation, "评估器 kind 只能是 llm_judge/rule/retrieval")
	}
	if config == nil {
		config = map[string]any{}
	}
	cj, _ := json.Marshal(config)
	var id uuid.UUID
	err := s.st.Pool.QueryRow(ctx, `INSERT INTO evaluators(tenant_id,name,kind,config) VALUES ($1,$2,$3,$4) RETURNING id`, tenantID, name, kind, cj).Scan(&id)
	return id, err
}

func (s *Service) ListEvaluators(ctx context.Context, tenantID uuid.UUID) ([]map[string]any, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT id,name,kind,config,version,created_at FROM evaluators WHERE tenant_id=$1 ORDER BY created_at DESC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var name, kind string
		var cfg []byte
		var ver int
		var created time.Time
		if err := rows.Scan(&id, &name, &kind, &cfg, &ver, &created); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "name": name, "kind": kind, "config": json.RawMessage(cfg), "version": ver, "created_at": created})
	}
	return out, rows.Err()
}

type TaskInput struct {
	Name              string      `json:"name"`
	SetID             uuid.UUID   `json:"set_id"`
	EvaluatorIDs      []uuid.UUID `json:"evaluator_ids"`
	TargetAppID       *uuid.UUID  `json:"target_app_id"`
	TargetCallableRef string      `json:"target_callable_ref"`
}

func (s *Service) CreateTask(ctx context.Context, p *identity.Principal, in TaskInput) (uuid.UUID, error) {
	if in.SetID == uuid.Nil {
		return uuid.Nil, apperr.New(apperr.CodeValidation, "set_id 不能为空")
	}
	var targetCallableID *uuid.UUID
	targetVersion := 0
	if in.TargetCallableRef != "" {
		c, v, err := s.reg.Resolve(ctx, p.TenantID, in.TargetCallableRef)
		if err != nil {
			return uuid.Nil, err
		}
		targetCallableID = &c.ID
		targetVersion = v.Version
	} else if in.TargetAppID == nil {
		return uuid.Nil, apperr.New(apperr.CodeValidation, "需要 target_callable_ref 或 target_app_id")
	}
	if in.Name == "" {
		in.Name = "评测任务"
	}
	if in.EvaluatorIDs == nil {
		in.EvaluatorIDs = []uuid.UUID{}
	}
	var id uuid.UUID
	err := s.st.Pool.QueryRow(ctx, `INSERT INTO eval_tasks(tenant_id,name,set_id,evaluator_ids,target_app_id,target_callable_id,target_version,created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`, p.TenantID, in.Name, in.SetID, in.EvaluatorIDs, in.TargetAppID, targetCallableID, targetVersion, p.UserID).Scan(&id)
	return id, err
}

func (s *Service) ListTasks(ctx context.Context, tenantID uuid.UUID) ([]map[string]any, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT id,name,set_id,evaluator_ids,target_app_id,target_callable_id,target_version,status,summary,created_at FROM eval_tasks WHERE tenant_id=$1 ORDER BY created_at DESC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, setID uuid.UUID
		var name, status string
		var evalIDs []uuid.UUID
		var appID, callableID *uuid.UUID
		var ver int
		var summary []byte
		var created time.Time
		if err := rows.Scan(&id, &name, &setID, &evalIDs, &appID, &callableID, &ver, &status, &summary, &created); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "name": name, "set_id": setID, "evaluator_ids": evalIDs, "target_app_id": appID, "target_callable_id": callableID, "target_version": ver, "status": status, "summary": json.RawMessage(summary), "created_at": created})
	}
	return out, rows.Err()
}

// RunTask executes all cases against the target and persists results.
func (s *Service) RunTask(ctx context.Context, p *identity.Principal, taskID uuid.UUID) (map[string]any, error) {
	var setID uuid.UUID
	var evalIDs []uuid.UUID
	var appID, callableID *uuid.UUID
	var ver int
	var status string
	err := s.st.Pool.QueryRow(ctx, `SELECT set_id,evaluator_ids,target_app_id,target_callable_id,target_version,status FROM eval_tasks WHERE id=$1 AND tenant_id=$2`, taskID, p.TenantID).Scan(&setID, &evalIDs, &appID, &callableID, &ver, &status)
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "评测任务不存在")
	}
	if err != nil {
		return nil, err
	}
	// evaluator-level assertions
	var extraAsserts []any
	for _, eid := range evalIDs {
		var kind string
		var cfg []byte
		if err := s.st.Pool.QueryRow(ctx, `SELECT kind,config FROM evaluators WHERE id=$1 AND tenant_id=$2`, eid, p.TenantID).Scan(&kind, &cfg); err != nil {
			continue
		}
		var cm map[string]any
		_ = json.Unmarshal(cfg, &cm)
		if arr, ok := cm["assertions"].([]any); ok {
			extraAsserts = append(extraAsserts, arr...)
		}
	}
	var evalRunID uuid.UUID
	if err := s.st.Pool.QueryRow(ctx, `INSERT INTO eval_runs(task_id,set_id,target_version) VALUES ($1,$2,$3) RETURNING id`, taskID, setID, ver).Scan(&evalRunID); err != nil {
		return nil, err
	}
	_, _ = s.st.Pool.Exec(ctx, `UPDATE eval_tasks SET status='running' WHERE id=$1`, taskID)

	caseRows, err := s.st.Pool.Query(ctx, `SELECT id,input,expected,assertions FROM eval_cases WHERE set_id=$1 ORDER BY created_at`, setID)
	if err != nil {
		return nil, err
	}
	type cs struct {
		id         uuid.UUID
		input      map[string]any
		expected   map[string]any
		assertions []any
	}
	var cases []cs
	for caseRows.Next() {
		var c cs
		var in, ex, as []byte
		if err := caseRows.Scan(&c.id, &in, &ex, &as); err != nil {
			caseRows.Close()
			return nil, err
		}
		_ = json.Unmarshal(in, &c.input)
		_ = json.Unmarshal(ex, &c.expected)
		_ = json.Unmarshal(as, &c.assertions)
		c.assertions = append(c.assertions, extraAsserts...)
		cases = append(cases, c)
	}
	caseRows.Close()

	var passed, total int
	var scoreSum float64
	var latencySum int64
	var tokensTotal int64
	var toolAttempts, toolSuccess int64
	badcases := []map[string]any{}

	for _, c := range cases {
		total++
		var runID uuid.UUID
		var runStatus string
		var output map[string]any
		var runErr string
		start := time.Now()
		if appID != nil {
			r, cerr := s.runs.CreateRun(ctx, p, run.CreateRunInput{AppID: appID, Input: c.input})
			if cerr != nil {
				runErr = cerr.Error()
			} else {
				runID = r.ID
				done, werr := s.runs.WaitRun(ctx, p.TenantID, r.ID, 60*time.Second)
				if werr != nil {
					runErr = werr.Error()
				} else {
					runStatus = done.Status
					_ = json.Unmarshal(done.Output, &output)
					if done.Status != "succeeded" {
						runErr = string(done.Error)
					}
				}
			}
		} else if callableID != nil {
			var ref string
			if c2, _, rerr := s.reg.ResolveByID(ctx, p.TenantID, *callableID, ver); rerr == nil {
				ref = c2.Ref
				if ver > 0 {
					ref = fmt.Sprintf("%s@%d", ref, ver)
				}
			}
			r, cerr := s.runs.CreateRun(ctx, p, run.CreateRunInput{CallableRef: ref, Input: c.input})
			if cerr != nil {
				runErr = cerr.Error()
			} else {
				runID = r.ID
				done, werr := s.runs.WaitRun(ctx, p.TenantID, r.ID, 60*time.Second)
				if werr != nil {
					runErr = werr.Error()
				} else {
					runStatus = done.Status
					_ = json.Unmarshal(done.Output, &output)
					if done.Status != "succeeded" {
						runErr = string(done.Error)
					}
				}
			}
		}
		latency := time.Since(start).Milliseconds()
		latencySum += latency

		outText := outputText(output)
		calls := s.collectToolCalls(ctx, runID)
		toolAttempts += int64(calls.Attempted)
		toolSuccess += int64(calls.Succeeded)

		failures := []string{}
		if runErr != "" || runStatus != "succeeded" {
			failures = append(failures, "运行失败: "+runErr)
		}
		for _, raw := range c.assertions {
			am, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			ok, msg := s.evalAssertion(ctx, p.TenantID, am, output, outText, c.expected, calls.Refs, latency)
			if !ok {
				failures = append(failures, msg)
			}
		}
		if tokensTotal == 0 {
			tokensTotal = s.runTokens(ctx, runID)
		}
		pass := len(failures) == 0 && runStatus == "succeeded"
		score := 1.0
		if !pass {
			score = 0
		} else {
			passed++
			scoreSum += score
		}
		details, _ := json.Marshal(map[string]any{"failures": failures, "output": output, "latency_ms": latency, "run_id": runID})
		_, _ = s.st.Pool.Exec(ctx, `INSERT INTO eval_results(run_id,case_id,passed,score,details) VALUES ($1,$2,$3,$4,$5)`, evalRunID, c.id, pass, score, details)
		if !pass {
			badcases = append(badcases, map[string]any{"case_id": c.id, "input": c.input, "failures": failures, "run_id": runID, "output": outText})
		}
	}

	passRate := 0.0
	avgScore := 0.0
	toolSuccessRate := 0.0
	if total > 0 {
		passRate = float64(passed) / float64(total)
		avgScore = scoreSum / float64(total)
	}
	if toolAttempts > 0 {
		toolSuccessRate = float64(toolSuccess) / float64(toolAttempts)
	}
	summary := map[string]any{
		"total": total, "passed": passed, "failed": total - passed, "pass_rate": passRate, "avg_score": avgScore,
		"avg_latency_ms": 0, "tokens": tokensTotal, "tool_success_rate": toolSuccessRate, "badcases": badcases,
	}
	if total > 0 {
		summary["avg_latency_ms"] = latencySum / int64(total)
	}
	sj, _ := json.Marshal(summary)
	_, _ = s.st.Pool.Exec(ctx, `UPDATE eval_runs SET status='succeeded', summary=$2, ended_at=now() WHERE id=$1`, evalRunID, sj)
	_, _ = s.st.Pool.Exec(ctx, `UPDATE eval_tasks SET status='succeeded', summary=$2 WHERE id=$1`, taskID, sj)
	return map[string]any{"eval_run_id": evalRunID, "task_id": taskID, "summary": summary}, nil
}

func outputText(out map[string]any) string {
	for _, k := range []string{"content", "reply", "text", "answer"} {
		if v, ok := out[k].(string); ok && v != "" {
			return v
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

type toolCallStat struct {
	Attempted int
	Succeeded int
	Refs      []string
}

func (s *Service) collectToolCalls(ctx context.Context, runID uuid.UUID) toolCallStat {
	res := toolCallStat{Refs: []string{}}
	if runID == uuid.Nil {
		return res
	}
	rows, err := s.st.Pool.Query(ctx, `SELECT type, data FROM run_events WHERE run_id=$1 AND type IN ('tool.requested','tool.result') ORDER BY seq`, runID)
	if err != nil {
		return res
	}
	defer rows.Close()
	seenReq := map[string]bool{}
	var refs []string
	attempted, succeeded := 0, 0
	for rows.Next() {
		var typ string
		var raw []byte
		if err := rows.Scan(&typ, &raw); err != nil {
			continue
		}
		var d map[string]any
		_ = json.Unmarshal(raw, &d)
		ref, _ := d["callable"].(string)
		if typ == "tool.requested" {
			key := ref + "|" + fmt.Sprint(d["args"])
			if !seenReq[key] {
				seenReq[key] = true
				attempted++
			}
		} else if typ == "tool.result" {
			succeeded++
		}
		refs = append(refs, ref)
	}
	res.Attempted = attempted
	res.Succeeded = succeeded
	res.Refs = refs
	return res
}

func (s *Service) runTokens(ctx context.Context, runID uuid.UUID) int64 {
	if runID == uuid.Nil {
		return 0
	}
	var total int64
	_ = s.st.Pool.QueryRow(ctx, `SELECT COALESCE(SUM((usage->>'tokens')::bigint),0) FROM runs WHERE id=$1`, runID).Scan(&total)
	return total
}

func (s *Service) evalAssertion(ctx context.Context, tenantID uuid.UUID, a map[string]any, output map[string]any, outText string, expected map[string]any, toolRefs []string, latency int64) (bool, string) {
	typ, _ := a["type"].(string)
	val := a["value"]
	switch typ {
	case "contains":
		needle := fmt.Sprint(val)
		if strings.Contains(outText, needle) {
			return true, ""
		}
		return false, "输出未包含: " + needle
	case "not_contains":
		needle := fmt.Sprint(val)
		if !strings.Contains(outText, needle) {
			return true, ""
		}
		return false, "输出不应包含: " + needle
	case "equals":
		if outText == fmt.Sprint(val) {
			return true, ""
		}
		return false, fmt.Sprintf("输出不等于期望值: %v", val)
	case "json_path_equals":
		path, _ := a["path"].(string)
		got, ok := lookupPath(output, path)
		if !ok || fmt.Sprint(got) != fmt.Sprint(val) {
			return false, fmt.Sprintf("json_path %s 期望 %v 实际 %v", path, val, got)
		}
		return true, ""
	case "cited_doc":
		needle := fmt.Sprint(val)
		if cit, ok := output["citations"].([]any); ok {
			for _, c := range cit {
				cm, _ := c.(map[string]any)
				if strings.Contains(fmt.Sprint(cm["filename"]), needle) || strings.Contains(fmt.Sprint(cm["document_id"]), needle) {
					return true, ""
				}
			}
		}
		return false, "未引用文档: " + needle
	case "tool_called":
		needle := fmt.Sprint(val)
		for _, r := range toolRefs {
			if r == needle || strings.HasPrefix(r, needle+"@") || strings.HasSuffix(needle, r) {
				return true, ""
			}
		}
		return false, "工具未被调用: " + needle
	case "tool_sequence":
		var want []string
		switch v := val.(type) {
		case string:
			for _, p := range strings.Split(v, ",") {
				if s := strings.TrimSpace(p); s != "" {
					want = append(want, s)
				}
			}
		case []any:
			for _, it := range v {
				if s := strings.TrimSpace(fmt.Sprint(it)); s != "" {
					want = append(want, s)
				}
			}
		}
		if len(want) == 0 {
			return false, "tool_sequence 缺少期望工具序列"
		}
		// toolRefs holds refs from tool.requested/tool.result pairs; collapse adjacent duplicates.
		var seq []string
		for _, r := range toolRefs {
			if len(seq) == 0 || seq[len(seq)-1] != r {
				seq = append(seq, r)
			}
		}
		matchTool := func(ref, needle string) bool {
			return ref == needle || strings.HasPrefix(ref, needle+"@") || strings.HasSuffix(needle, ref) || strings.HasSuffix(ref, needle) || strings.Contains(ref, needle)
		}
		i := 0
		for _, ref := range seq {
			if i < len(want) && matchTool(ref, want[i]) {
				i++
			}
		}
		if i == len(want) {
			return true, ""
		}
		return false, fmt.Sprintf("工具调用序列不满足期望（需要 %v，实际 %v）", want, seq)
	case "no_forbidden_tool":
		needle := fmt.Sprint(val)
		for _, r := range toolRefs {
			if r == needle || strings.HasPrefix(r, needle+"@") || strings.Contains(r, needle) {
				return false, "调用了禁止的工具: " + needle
			}
		}
		return true, ""
	case "latency_lt":
		limit, _ := strconv.ParseFloat(fmt.Sprint(val), 64)
		if float64(latency) < limit {
			return true, ""
		}
		return false, fmt.Sprintf("延迟 %dms 超过阈值 %.0fms", latency, limit)
	case "llm_judge":
		criteria := fmt.Sprint(val)
		if criteria == "" || criteria == "<nil>" {
			criteria = "回答应满足任务要求且事实合理"
		}
		resp, err := s.mw.Chat(ctx, tenantID, "", modelgw.ChatRequest{Messages: []modelgw.Message{
			{Role: "system", Content: "你是评测裁判，只输出 PASS 或 FAIL。"},
			{Role: "user", Content: "评分标准: " + criteria + "\n待评回答: " + outText},
		}})
		if err != nil {
			return false, "LLM 裁判不可用: " + err.Error()
		}
		up := strings.ToUpper(resp.Content)
		if strings.Contains(up, "PASS") || strings.Contains(resp.Content, "通过") {
			return true, ""
		}
		return false, "LLM 裁判判定不通过"
	default:
		return false, "未知断言类型: " + typ
	}
}

func lookupPath(m map[string]any, path string) (any, bool) {
	if path == "" {
		return m, true
	}
	var cur any = m
	for _, p := range strings.Split(path, ".") {
		cm, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = cm[p]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}
