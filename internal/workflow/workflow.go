package workflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/audit"
	"superwork/internal/callable"
	"superwork/internal/events"
	"superwork/internal/knowledge"
	"superwork/internal/modelgw"
	"superwork/internal/quota"
	"superwork/internal/registry"
	"superwork/internal/schemautil"
	"superwork/internal/store"
)

type Service struct {
	Svc *callable.Services
	st  *store.Store
}

func New(st *store.Store, svc *callable.Services) *Service { return &Service{Svc: svc, st: st} }

type node struct {
	ID     string         `json:"id"`
	Type   string         `json:"type"`
	Name   string         `json:"name"`
	Config map[string]any `json:"config"`
}
type edge struct {
	Source       string `json:"source"`
	Target       string `json:"target"`
	SourceHandle string `json:"source_handle,omitempty"`
	Condition    string `json:"condition,omitempty"`
}

type specParsed struct {
	Nodes   []node         `json:"nodes"`
	Edges   []edge         `json:"edges"`
	Inputs  map[string]any `json:"inputs_schema"`
	Outputs map[string]any `json:"outputs_schema"`
	Model   string         `json:"model"`
}

// NodeTypes is the canonical node palette for the offline workflow editor.
var NodeTypes = []map[string]any{
	{"group": "信息收集", "type": "param_extract", "name": "参数提取"},
	{"group": "信息收集", "type": "human_input", "name": "选项卡 / 文件收集 / 文本收集（人工交互）"},
	{"group": "信息处理", "type": "llm", "name": "大模型"},
	{"group": "信息处理", "type": "llm_intent", "name": "大模型意图识别"},
	{"group": "信息处理", "type": "llm_qa", "name": "大模型知识问答"},
	{"group": "信息处理", "type": "llm_tag", "name": "大模型标签提取"},
	{"group": "信息处理", "type": "knowledge_retrieve", "name": "知识检索"},
	{"group": "信息处理", "type": "tool", "name": "连接器与工具"},
	{"group": "信息处理", "type": "http", "name": "HTTP 请求（内网白名单）"},
	{"group": "信息处理", "type": "code", "name": "代码（本地沙箱，默认关闭）"},
	{"group": "信息处理", "type": "workflow", "name": "工作流"},
	{"group": "信息处理", "type": "agent", "name": "Agent"},
	{"group": "变量处理", "type": "variable_aggregate", "name": "变量聚合"},
	{"group": "变量处理", "type": "variable_assign", "name": "变量赋值"},
	{"group": "变量处理", "type": "variable_transform", "name": "变量转换"},
	{"group": "基础", "type": "condition", "name": "条件判断"},
	{"group": "基础", "type": "reply", "name": "回复"},
	{"group": "基础", "type": "message_queue", "name": "消息队列"},
	{"group": "基础", "type": "database", "name": "数据库（只读，默认关闭）"},
	{"group": "基础", "type": "loop", "name": "循环"},
	{"group": "基础", "type": "batch", "name": "批处理"},
}

// Execute runs the DAG workflow, persisting per-node outputs in rc.State for resume.
func (s *Service) Execute(rc *callable.RunContext, c *registry.Callable, v *registry.Version, specMap map[string]any, args map[string]any) (map[string]any, error) {
	var sp specParsed
	raw, _ := json.Marshal(specMap)
	if err := json.Unmarshal(raw, &sp); err != nil {
		return nil, apperr.New(apperr.CodeSchema, "workflow spec 非法")
	}
	if len(sp.Nodes) == 0 {
		return nil, apperr.New(apperr.CodeSchema, "workflow 没有节点")
	}
	nodes := map[string]*node{}
	for i := range sp.Nodes {
		n := sp.Nodes[i]
		if n.Config == nil {
			n.Config = map[string]any{}
		}
		nodes[n.ID] = &n
		sp.Nodes[i] = n
	}
	if _, err := topoSort(sp.Nodes, sp.Edges); err != nil {
		return nil, err
	}
	pathKey := "wf:" + strings.Join(rc.CallStack, ">") + ":" + shortHash(args)
	wfState := rc.SubState(pathKey)
	outputs := mapAny(wfState["outputs"])
	executed := mapBool(wfState["executed"])
	skipped := mapBool(wfState["skipped"])
	save := func() {
		wfState["outputs"] = outputs
		wfState["executed"] = executed
		wfState["skipped"] = skipped
	}

	ctx := map[string]any{"input": args, "start": args}
	for id, out := range outputs {
		ctx[id] = out
	}
	reply := ""
	if r, ok := wfState["reply"].(string); ok {
		reply = r
	}
	lastOutput := map[string]any{}

	branchOf := func(id string) string {
		if o, ok := outputs[id].(map[string]any); ok {
			if b, ok := o["branch"].(string); ok {
				return b
			}
		}
		return ""
	}
	hasIncoming := map[string]bool{}
	for _, e := range sp.Edges {
		hasIncoming[e.Target] = true
	}

	for i := range sp.Nodes {
		n := &sp.Nodes[i]
		if executed[n.ID] || skipped[n.ID] {
			continue
		}
		// determine whether node is active on this run
		active := !hasIncoming[n.ID]
		if !active {
			for _, e := range sp.Edges {
				if e.Target != n.ID {
					continue
				}
				if !executed[e.Source] {
					continue
				}
				if nodes[e.Source].Type == "condition" && e.SourceHandle != "" {
					if e.SourceHandle == branchOf(e.Source) {
						active = true
						break
					}
					continue
				}
				active = true
				break
			}
		}
		if !active {
			skipped[n.ID] = true
			save()
			_ = rc.Checkpoint()
			continue
		}

		rc.Emit(events.NodeStarted, map[string]any{"node_id": n.ID, "type": n.Type, "name": n.Name, "depth": rc.Depth, "workflow": c.Ref})
		out, err := s.execNode(rc, &sp, n, ctx, args, reply)
		if err != nil {
			var ap *callable.ApprovalPendingError
			var ip *callable.InputPendingError
			if isPending(err, &ap, &ip) {
				save()
				_ = rc.Checkpoint()
				return nil, err
			}
			rc.Emit(events.NodeFailed, map[string]any{"node_id": n.ID, "type": n.Type, "error": err.Error()})
			return nil, err
		}
		outputs[n.ID] = out
		executed[n.ID] = true
		ctx[n.ID] = out
		if name, _ := n.Config["var"].(string); name != "" {
			ctx[name] = out
		}
		if n.Type == "reply" {
			if r, ok := out["reply"].(string); ok {
				reply = r
				wfState["reply"] = reply
			}
		}
		if n.Type != "end" {
			lastOutput = out
		}
		save()
		_ = rc.Checkpoint()
		rc.Emit(events.NodeCompleted, map[string]any{"node_id": n.ID, "type": n.Type, "name": n.Name, "output": summarizeOut(out)})
	}

	// build final result
	result := map[string]any{}
	if endOut, ok := outputs[lastEnd(sp.Nodes)].(map[string]any); ok {
		for k, v := range endOut {
			result[k] = v
		}
	}
	if reply != "" {
		result["reply"] = reply
		if _, ok := result["content"]; !ok {
			result["content"] = reply
		}
		if _, ok := result["text"]; !ok {
			result["text"] = reply
		}
	}
	if _, ok := result["outputs"]; !ok {
		result["outputs"] = outputs
	}
	if _, ok := result["result"]; !ok && len(lastOutput) > 0 {
		result["result"] = lastOutput
	}
	return result, nil
}

func lastEnd(nodes []node) string {
	for i := len(nodes) - 1; i >= 0; i-- {
		if nodes[i].Type == "end" {
			return nodes[i].ID
		}
	}
	return ""
}

func (s *Service) execNode(rc *callable.RunContext, sp *specParsed, n *node, ctx map[string]any, args map[string]any, reply string) (map[string]any, error) {
	cfg := n.Config
	switch n.Type {
	case "start":
		out := map[string]any{}
		for k, v := range args {
			out[k] = v
		}
		if defs, ok := cfg["defaults"].(map[string]any); ok {
			for k, v := range defs {
				if _, exists := out[k]; !exists {
					out[k] = v
				}
			}
		}
		return out, nil
	case "end":
		out := map[string]any{}
		if outs, ok := cfg["outputs"].(map[string]any); ok {
			for k, tpl := range outs {
				out[k] = resolveAny(tpl, ctx)
			}
		}
		return out, nil
	case "llm":
		return s.nodeLLM(rc, sp, cfg, ctx, args)
	case "llm_intent":
		return s.nodeIntent(rc, sp, cfg, ctx)
	case "llm_qa":
		return s.nodeQA(rc, sp, cfg, ctx)
	case "llm_tag":
		return s.nodeTags(rc, sp, cfg, ctx)
	case "param_extract":
		return s.nodeExtract(rc, sp, cfg, ctx)
	case "human_input", "options", "file", "text":
		return s.nodeHumanInput(rc, n, cfg, ctx)
	case "knowledge_retrieve":
		return s.nodeRetrieve(rc, cfg, ctx, args)
	case "tool":
		ref, _ := cfg["ref"].(string)
		if ref == "" {
			ref, _ = cfg["callable"].(string)
		}
		if ref == "" {
			return nil, apperr.New(apperr.CodeValidation, "工具节点缺少 ref")
		}
		targs := mapAny(resolveAny(cfg["args"], ctx))
		if cfg["args"] == nil {
			targs = args
		}
		callKey := fmt.Sprintf("wf:%s:%s:tool", strings.Join(rc.CallStack, ">"), n.ID)
		return s.Svc.Invoker.Invoke(rc, ref, targs, callable.InvokeOpts{CallKey: callKey, NodeID: n.ID})
	case "workflow", "agent":
		ref, _ := cfg["ref"].(string)
		if ref == "" {
			ref, _ = cfg["callable"].(string)
		}
		if ref == "" {
			return nil, apperr.New(apperr.CodeValidation, n.Type+" 节点缺少 ref")
		}
		cargs := mapAny(resolveAny(cfg["args"], ctx))
		if cfg["args"] == nil {
			cargs = args
		}
		callKey := fmt.Sprintf("wf:%s:%s:%s", strings.Join(rc.CallStack, ">"), n.ID, n.Type)
		return s.Svc.Invoker.Invoke(rc, ref, cargs, callable.InvokeOpts{CallKey: callKey, NodeID: n.ID})
	case "http":
		return s.nodeHTTP(rc, cfg, ctx)
	case "code":
		return s.nodeCode(rc, cfg, ctx)
	case "condition":
		expr := stringVal(cfg["expression"])
		if expr == "" {
			expr = stringVal(cfg["condition"])
		}
		ok, err := evalCondition(expr, ctx)
		if err != nil {
			return nil, apperr.New(apperr.CodeValidation, "条件表达式非法: "+err.Error())
		}
		branch := "false"
		if ok {
			branch = "true"
		}
		return map[string]any{"result": ok, "branch": branch}, nil
	case "variable_aggregate":
		srcs, _ := cfg["sources"].([]any)
		vals := make([]any, 0, len(srcs))
		for _, src := range srcs {
			vals = append(vals, resolveAny(src, ctx))
		}
		mode, _ := cfg["mode"].(string)
		switch mode {
		case "concat":
			var sb strings.Builder
			for _, v := range vals {
				sb.WriteString(stringify(v))
			}
			return map[string]any{"value": sb.String(), "items": vals}, nil
		case "first":
			if len(vals) > 0 {
				return map[string]any{"value": vals[0], "items": vals}, nil
			}
			return map[string]any{"value": nil, "items": vals}, nil
		default:
			return map[string]any{"value": vals, "items": vals}, nil
		}
	case "variable_assign":
		out := map[string]any{}
		if assigns, ok := cfg["assignments"].(map[string]any); ok {
			for k, v := range assigns {
				out[k] = resolveAny(v, ctx)
			}
		}
		return out, nil
	case "variable_transform":
		val := resolveAny(cfg["value"], ctx)
		t, _ := cfg["type"].(string)
		switch t {
		case "string":
			return map[string]any{"value": stringify(val)}, nil
		case "number":
			f, err := toFloat(val)
			if err != nil {
				return nil, apperr.New(apperr.CodeValidation, "无法转换为数字: "+err.Error())
			}
			return map[string]any{"value": f}, nil
		case "json":
			var parsed any
			if err := json.Unmarshal([]byte(stringify(val)), &parsed); err != nil {
				return nil, apperr.New(apperr.CodeValidation, "无法解析 JSON")
			}
			return map[string]any{"value": parsed}, nil
		case "upper":
			return map[string]any{"value": strings.ToUpper(stringify(val))}, nil
		case "lower":
			return map[string]any{"value": strings.ToLower(stringify(val))}, nil
		default:
			return map[string]any{"value": val}, nil
		}
	case "reply":
		text := stringify(resolveAny(cfg["text"], ctx))
		return map[string]any{"reply": text, "content": text, "text": text}, nil
	case "message_queue":
		payload := resolveAny(cfg["payload"], ctx)
		rc.Emit("message.queued", map[string]any{"topic": stringVal(cfg["topic"]), "payload": payload})
		return map[string]any{"queued": true, "topic": stringVal(cfg["topic"])}, nil
	case "database":
		return s.nodeDatabase(rc, cfg, ctx)
	case "loop", "batch":
		return s.nodeLoop(rc, cfg, ctx)
	default:
		return nil, apperr.New(apperr.CodeValidation, "未知节点类型: "+n.Type)
	}
}

// ---------- LLM nodes ----------

func (s *Service) nodeLLM(rc *callable.RunContext, sp *specParsed, cfg, ctx, args map[string]any) (map[string]any, error) {
	modelKey := stringVal(cfg["model"])
	if modelKey == "" {
		modelKey = sp.Model
	}
	prompt := stringVal(cfg["prompt"])
	if prompt == "" {
		prompt = "{{input}}"
	}
	user := substitute(prompt, ctx)
	system := substitute(stringVal(cfg["system"]), ctx)
	msgs := buildMessages(system, user)
	outputSchema, _ := cfg["output_schema"].(map[string]any)
	jsonMode := len(outputSchema) > 0 || boolVal(cfg["json"])
	req := modelgw.ChatRequest{Messages: msgs, ProviderKey: modelKey}
	if jsonMode {
		req.ResponseFormat = map[string]any{"type": "json_object"}
	}
	resp, err := s.Svc.Model.Chat(rc.Ctx, rc.TenantID, modelKey, req)
	if err != nil {
		return nil, err
	}
	s.recordTokens(rc, resp)
	if err := rc.AddTokens(resp.Usage.TotalTokens); err != nil {
		return nil, err
	}
	content := resp.Content
	if jsonMode {
		parsed, perr := extractJSON(content)
		if perr == nil && len(outputSchema) > 0 {
			perr = schemautil.Validate(outputSchema, parsed)
		}
		if perr != nil {
			// one retry with error feedback
			msgs = append(msgs, modelgw.Message{Role: "assistant", Content: content}, modelgw.Message{Role: "user", Content: "输出不符合要求，仅返回合法 JSON。错误: " + perr.Error()})
			resp2, err2 := s.Svc.Model.Chat(rc.Ctx, rc.TenantID, modelKey, modelgw.ChatRequest{Messages: msgs, ResponseFormat: map[string]any{"type": "json_object"}})
			if err2 != nil {
				return nil, err2
			}
			s.recordTokens(rc, resp2)
			content = resp2.Content
			parsed, perr = extractJSON(content)
			if perr == nil && len(outputSchema) > 0 {
				perr = schemautil.Validate(outputSchema, parsed)
			}
			if perr != nil {
				return nil, apperr.New(apperr.CodeSchema, "大模型节点输出不符合 JSON Schema: "+perr.Error())
			}
		}
		out := map[string]any{"text": content, "content": content}
		for k, v := range parsed {
			out[k] = v
		}
		return out, nil
	}
	return map[string]any{"text": content, "content": content}, nil
}

func (s *Service) nodeIntent(rc *callable.RunContext, sp *specParsed, cfg, ctx map[string]any) (map[string]any, error) {
	modelKey := stringVal(cfg["model"])
	if modelKey == "" {
		modelKey = sp.Model
	}
	intents := stringSlice(cfg["intents"])
	if len(intents) == 0 {
		intents = stringSlice(cfg["categories"])
	}
	user := substitute(stringVal(cfg["prompt"]), ctx)
	if user == "" {
		user = stringify(other(ctx["input"]))
	}
	system := "你是意图识别器。可选意图: " + strings.Join(intents, ", ") + "。只输出 JSON：{\"intent\":\"...\"}"
	resp, err := s.Svc.Model.Chat(rc.Ctx, rc.TenantID, modelKey, modelgw.ChatRequest{Messages: buildMessages(system, user), ResponseFormat: map[string]any{"type": "json_object"}})
	if err != nil {
		return nil, err
	}
	s.recordTokens(rc, resp)
	_ = rc.AddTokens(resp.Usage.TotalTokens)
	intent := ""
	if parsed, perr := extractJSON(resp.Content); perr == nil {
		intent = stringVal(parsed["intent"])
	}
	if intent == "" {
		for _, it := range intents {
			if it != "" && strings.Contains(resp.Content, it) {
				intent = it
				break
			}
		}
	}
	if intent == "" && len(intents) > 0 {
		intent = intents[0]
	}
	return map[string]any{"intent": intent, "text": resp.Content, "content": resp.Content}, nil
}

func (s *Service) nodeTags(rc *callable.RunContext, sp *specParsed, cfg, ctx map[string]any) (map[string]any, error) {
	modelKey := stringVal(cfg["model"])
	if modelKey == "" {
		modelKey = sp.Model
	}
	tags := stringSlice(cfg["tags"])
	if len(tags) == 0 {
		tags = stringSlice(cfg["categories"])
	}
	user := substitute(stringVal(cfg["prompt"]), ctx)
	system := "你是标签提取器。候选标签: " + strings.Join(tags, ", ") + "。只输出 JSON：{\"tags\":[\"...\"]}"
	resp, err := s.Svc.Model.Chat(rc.Ctx, rc.TenantID, modelKey, modelgw.ChatRequest{Messages: buildMessages(system, user), ResponseFormat: map[string]any{"type": "json_object"}})
	if err != nil {
		return nil, err
	}
	s.recordTokens(rc, resp)
	_ = rc.AddTokens(resp.Usage.TotalTokens)
	var outTags []string
	if parsed, perr := extractJSON(resp.Content); perr == nil {
		if arr, ok := parsed["tags"].([]any); ok {
			for _, t := range arr {
				outTags = append(outTags, stringVal(t))
			}
		}
	}
	if outTags == nil {
		outTags = []string{}
	}
	return map[string]any{"tags": outTags, "text": resp.Content}, nil
}

func (s *Service) nodeExtract(rc *callable.RunContext, sp *specParsed, cfg, ctx map[string]any) (map[string]any, error) {
	modelKey := stringVal(cfg["model"])
	if modelKey == "" {
		modelKey = sp.Model
	}
	schema, _ := cfg["schema"].(map[string]any)
	if schema == nil {
		schema, _ = cfg["input_schema"].(map[string]any)
	}
	if schema == nil {
		schema = map[string]any{"type": "object"}
	}
	schemaJSON, _ := json.Marshal(schema)
	prompt := substitute(stringVal(cfg["prompt"]), ctx)
	if prompt == "" {
		prompt = stringify(other(ctx["input"]))
	}
	system := "你是结构化抽取器。按以下 JSON Schema 抽取字段并仅输出 JSON：" + string(schemaJSON)
	resp, err := s.Svc.Model.Chat(rc.Ctx, rc.TenantID, modelKey, modelgw.ChatRequest{Messages: buildMessages(system, prompt), ResponseFormat: map[string]any{"type": "json_object"}})
	if err != nil {
		return nil, err
	}
	s.recordTokens(rc, resp)
	_ = rc.AddTokens(resp.Usage.TotalTokens)
	parsed, perr := extractJSON(resp.Content)
	if perr != nil {
		return nil, apperr.New(apperr.CodeSchema, "参数提取输出不是 JSON")
	}
	if err := schemautil.Validate(schema, parsed); err != nil {
		return nil, apperr.New(apperr.CodeSchema, "参数提取不符合 schema: "+err.Error())
	}
	parsed["text"] = resp.Content
	return parsed, nil
}

func (s *Service) nodeQA(rc *callable.RunContext, sp *specParsed, cfg, ctx map[string]any) (map[string]any, error) {
	modelKey := stringVal(cfg["model"])
	if modelKey == "" {
		modelKey = sp.Model
	}
	query := substitute(stringVal(cfg["prompt"]), ctx)
	if query == "" {
		query = stringify(other(ctx["input"]))
	}
	topK := intVal(cfg["top_k"], 6)
	dsIDs := parseUUIDList(cfg["dataset_ids"])
	if len(dsIDs) == 0 {
		dsIDs = parseUUIDList(cfg["knowledge"])
	}
	scope, err := s.Svc.Authz.Scope(rc.Ctx, rc.Principal())
	if err != nil {
		return nil, err
	}
	searchRes, serr := s.Svc.Knowledge.Search(rc.Ctx, scope, knowledge.SearchRequest{Query: query, DatasetIDs: dsIDs, TopK: topK})
	if serr != nil {
		return nil, serr
	}
	var cb strings.Builder
	for i, h := range searchRes.Hits {
		cb.WriteString(fmt.Sprintf("[%d] %s 第%d页: %s\n", i+1, h.Filename, h.PageFrom, h.Quote))
	}
	system := "你是企业知识问答助手。仅根据给定资料回答；资料不足时明确说明。引用使用 [编号]。"
	user := "资料:\n" + cb.String() + "\n问题: " + query
	resp, err := s.Svc.Model.Chat(rc.Ctx, rc.TenantID, modelKey, modelgw.ChatRequest{Messages: buildMessages(system, user)})
	if err != nil {
		return nil, err
	}
	s.recordTokens(rc, resp)
	_ = rc.AddTokens(resp.Usage.TotalTokens)
	citations := make([]any, len(searchRes.Hits))
	for i, h := range searchRes.Hits {
		citations[i] = h
	}
	return map[string]any{"answer": resp.Content, "text": resp.Content, "content": resp.Content, "citations": citations}, nil
}

func (s *Service) nodeRetrieve(rc *callable.RunContext, cfg, ctx, args map[string]any) (map[string]any, error) {
	query := substitute(stringVal(cfg["query"]), ctx)
	if query == "" {
		if q, ok := args["query"].(string); ok {
			query = q
		}
	}
	topK := intVal(cfg["top_k"], 8)
	dsIDs := parseUUIDList(cfg["dataset_ids"])
	scope, err := s.Svc.Authz.Scope(rc.Ctx, rc.Principal())
	if err != nil {
		return nil, err
	}
	res, err := s.Svc.Knowledge.Search(rc.Ctx, scope, knowledge.SearchRequest{Query: query, DatasetIDs: dsIDs, TopK: topK, Mode: stringVal(cfg["mode"]), Rerank: boolVal(cfg["rerank"])})
	if err != nil {
		return nil, err
	}
	hits := make([]any, len(res.Hits))
	for i, h := range res.Hits {
		hits[i] = h
	}
	return map[string]any{"hits": hits, "query": query, "count": len(res.Hits)}, nil
}

// ---------- human input ----------

func (s *Service) nodeHumanInput(rc *callable.RunContext, n *node, cfg, ctx map[string]any) (map[string]any, error) {
	key := n.ID
	if m, ok := rc.State["human_inputs"].(map[string]any); ok {
		if v, ok := m[key]; ok {
			return map[string]any{"value": v}, nil
		}
	} else {
		rc.State["human_inputs"] = map[string]any{}
	}
	kind := n.Type
	if k := stringVal(cfg["kind"]); k != "" {
		kind = k
	}
	if kind == "options" || kind == "option" || kind == "tabs" {
		kind = "options"
	}
	if kind == "param_extract" || kind == "human_input" {
		kind = "text"
	}
	prompt := substitute(stringVal(cfg["prompt"]), ctx)
	if prompt == "" {
		prompt = "请填写：" + n.Name
	}
	return nil, &callable.InputPendingError{NodeID: n.ID, Prompt: prompt, Kind: kind, Options: stringSlice(cfg["options"])}
}

// ---------- HTTP / code / db / loop ----------

func (s *Service) nodeHTTP(rc *callable.RunContext, cfg, ctx map[string]any) (map[string]any, error) {
	rawURL := substitute(stringVal(cfg["url"]), ctx)
	if rawURL == "" {
		return nil, apperr.New(apperr.CodeValidation, "HTTP 节点缺少 url")
	}
	if !callable.HostAllowed(rawURL, s.Svc.HTTPAllowlist) {
		return nil, apperr.New(apperr.CodeForbidden, "HTTP 目标不在白名单内: "+rawURL)
	}
	method := stringVal(cfg["method"])
	if method == "" {
		method = http.MethodGet
	}
	var body io.Reader
	if bt, ok := cfg["body_template"].(string); ok && bt != "" {
		body = strings.NewReader(substitute(bt, ctx))
	} else if b, ok := cfg["body"].(map[string]any); ok {
		resolved := resolveAny(b, ctx)
		bj, _ := json.Marshal(resolved)
		body = bytes.NewReader(bj)
	}
	req, err := http.NewRequestWithContext(rc.Ctx, strings.ToUpper(method), rawURL, body)
	if err != nil {
		return nil, apperr.New(apperr.CodeValidation, "无法构造 HTTP 请求")
	}
	req.Header.Set("Content-Type", "application/json")
	if hdrs, ok := cfg["headers"].(map[string]any); ok {
		for k, v := range hdrs {
			req.Header.Set(k, substitute(stringVal(v), ctx))
		}
	}
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, apperr.New(apperr.CodeToolFailed, "HTTP 请求失败: "+err.Error()).Retry()
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, apperr.New(apperr.CodeToolFailed, fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncateRunes(string(raw), 200)))
	}
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return map[string]any{"status": resp.StatusCode, "body": string(raw)}, nil
	}
	return map[string]any{"status": resp.StatusCode, "body": parsed}, nil
}

func (s *Service) nodeCode(rc *callable.RunContext, cfg, ctx map[string]any) (map[string]any, error) {
	code := stringVal(cfg["code"])
	lang := stringVal(cfg["language"])
	if code != "" || lang == "python" {
		if !rc.AllowCode {
			return nil, apperr.New(apperr.CodeSandboxDisabled, "代码（Python）节点需要专业能力：由管理员开启代码执行并部署 code 沙箱")
		}
		if strings.TrimSpace(code) == "" {
			return nil, apperr.New(apperr.CodeValidation, "代码（Python）节点缺少 code")
		}
		var stdinVal any = ctx
		if cfg["input"] != nil {
			stdinVal = resolveAny(cfg["input"], ctx)
		}
		sb, err := json.Marshal(stdinVal)
		if err != nil {
			return nil, apperr.New(apperr.CodeValidation, "代码节点输入无法序列化")
		}
		timeoutMS := 10000
		if v, ok := cfg["timeout_ms"].(float64); ok && v > 0 {
			timeoutMS = int(v)
		}
		res, err := s.Svc.Sandbox.RunPython(rc.Ctx, rc.TenantID, nil, rc.RunID, code, string(sb), timeoutMS, false)
		if err != nil {
			return nil, err
		}
		if res.ExitCode != 0 {
			return nil, apperr.New(apperr.CodeExecFailed, fmt.Sprintf("Python 代码节点失败 (exit %d): %s", res.ExitCode, truncateRunes(res.Stderr, 400))).
				WithDetails(map[string]any{"stdout": truncateRunes(res.Stdout, 1000), "stderr": truncateRunes(res.Stderr, 1000), "exit_code": res.ExitCode})
		}
		arts := callable.SaveArtifacts(rc, "workflow.code", res.Artifacts)
		if s.Svc.Audit != nil {
			sha := sha256.Sum256([]byte(code))
			_ = s.Svc.Audit.Log(rc.Ctx, audit.LogInput{TenantID: rc.TenantID, Actor: rc.UserID.String(), ActorType: "agent", Action: "code.execute", Resource: "workflow.node", ResourceID: "code", Result: "ok", RunID: &rc.RunID,
				Meta: map[string]any{"via": "workflow_node", "code_sha256": hex.EncodeToString(sha[:8]), "exit_code": res.ExitCode, "duration_ms": res.DurationMS, "artifacts": len(arts)}})
		}
		if s.Svc.Quota != nil {
			_ = s.Svc.Quota.Record(rc.Ctx, quota.UsageRecord{TenantID: rc.TenantID, SpaceID: &rc.SpaceID, UserID: &rc.UserID, AppID: rc.AppID, RunID: &rc.RunID,
				Kind: "code_seconds", Qty: int64((res.DurationMS + 999) / 1000), Unit: "seconds", Model: "sandbox", Meta: map[string]any{"node": "code"}})
		}
		out := map[string]any{"stdout": res.Stdout, "stderr": res.Stderr, "exit_code": res.ExitCode, "duration_ms": res.DurationMS, "artifacts": arts}
		stdout := strings.TrimSpace(res.Stdout)
		mode := stringVal(cfg["output_mode"])
		if mode != "text" && stdout != "" {
			var parsed any
			if json.Unmarshal([]byte(stdout), &parsed) == nil {
				if m, ok := parsed.(map[string]any); ok {
					for k, v := range m {
						out[k] = v
					}
					out["result"] = m
				} else {
					out["result"] = parsed
				}
				out["text"] = stdout
				return out, nil
			}
		}
		out["result"] = stdout
		out["text"] = stdout
		return out, nil
	}
	// Legacy safe expression node (pure arithmetic, no execution environment).
	if !boolVal(cfg["enabled"]) {
		return nil, apperr.New(apperr.CodeSandboxDisabled, "代码节点默认关闭（Python 节点需专业能力；旧表达式节点需 enabled=true）")
	}
	expr := stringVal(cfg["expression"])
	if expr == "" {
		return nil, apperr.New(apperr.CodeValidation, "代码节点缺少 expression 或 code")
	}
	expr = substitute(expr, ctx)
	v, err := evalArithmetic(expr)
	if err != nil {
		return nil, apperr.New(apperr.CodeValidation, "表达式求值失败: "+err.Error())
	}
	return map[string]any{"result": v}, nil
}

func (s *Service) nodeDatabase(rc *callable.RunContext, cfg, ctx map[string]any) (map[string]any, error) {
	if !boolVal(cfg["enabled"]) {
		return nil, apperr.New(apperr.CodeForbidden, "数据库节点默认关闭（只读白名单模式下需显式启用）")
	}
	sql := strings.TrimSpace(strings.ToLower(substitute(stringVal(cfg["sql"]), ctx)))
	if !strings.HasPrefix(sql, "select ") && !strings.HasPrefix(sql, "with ") {
		return nil, apperr.New(apperr.CodeForbidden, "数据库节点仅允许只读 SELECT 查询")
	}
	rows, err := s.st.Pool.Query(rc.Ctx, substitute(stringVal(cfg["sql"]), ctx))
	if err != nil {
		return nil, apperr.New(apperr.CodeToolFailed, "SQL 执行失败: "+err.Error())
	}
	defer rows.Close()
	fields := rows.FieldDescriptions()
	var out []map[string]any
	for rows.Next() && len(out) < 100 {
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		row := map[string]any{}
		for i, f := range fields {
			row[string(f.Name)] = vals[i]
		}
		out = append(out, row)
	}
	if out == nil {
		out = []map[string]any{}
	}
	return map[string]any{"rows": out, "count": len(out)}, nil
}

func (s *Service) nodeLoop(rc *callable.RunContext, cfg, ctx map[string]any) (map[string]any, error) {
	over := resolveAny(cfg["over"], ctx)
	items := toSlice(over)
	maxN := intVal(cfg["max"], 50)
	if maxN <= 0 || maxN > 200 {
		maxN = 50
	}
	if len(items) > maxN {
		return nil, apperr.New(apperr.CodeValidation, fmt.Sprintf("循环/批处理上限 %d，实际 %d", maxN, len(items)))
	}
	ref := stringVal(cfg["workflow"])
	if ref == "" {
		ref = stringVal(cfg["callable"])
	}
	if ref == "" {
		return map[string]any{"items": items, "count": len(items)}, nil
	}
	loopKey := "loop:" + strings.Join(rc.CallStack, ">") + ":" + shortHash(cfg)
	ls := rc.SubState(loopKey)
	results := mapAny(ls["results"])
	outList := make([]any, 0, len(items))
	itemKey := stringVal(cfg["item_key"])
	if itemKey == "" {
		itemKey = "item"
	}
	for i, it := range items {
		k := strconv.Itoa(i)
		if existing, ok := results[k]; ok {
			outList = append(outList, existing)
			continue
		}
		cargs := mapAny(resolveAny(cfg["args"], ctx))
		if cfg["args"] == nil {
			cargs = map[string]any{}
		}
		cargs[itemKey] = it
		cargs["index"] = i
		callKey := fmt.Sprintf("loop:%s:%d", loopKey, i)
		out, err := s.Svc.Invoker.Invoke(rc, ref, cargs, callable.InvokeOpts{CallKey: callKey, NodeID: "loop-" + k})
		if err != nil {
			return nil, err
		}
		results[k] = out
		ls["results"] = results
		_ = rc.Checkpoint()
		outList = append(outList, out)
	}
	return map[string]any{"items": outList, "count": len(outList)}, nil
}

func (s *Service) recordTokens(rc *callable.RunContext, resp *modelgw.ChatResponse) {
	_ = s.Svc.Quota.Record(rc.Ctx, quota.UsageRecord{TenantID: rc.TenantID, SpaceID: &rc.SpaceID, UserID: &rc.UserID, AppID: rc.AppID, RunID: &rc.RunID, Kind: "model_tokens", Qty: int64(resp.Usage.TotalTokens), Unit: "tokens", Model: resp.Model, Meta: map[string]any{"step": "workflow"}})
}

// ---------- parsing / helpers ----------

func topoSort(nodes []node, edges []edge) ([]string, error) {
	indeg := map[string]int{}
	adj := map[string][]string{}
	for _, n := range nodes {
		indeg[n.ID] = 0
	}
	for _, e := range edges {
		adj[e.Source] = append(adj[e.Source], e.Target)
		indeg[e.Target]++
	}
	var queue []string
	for _, n := range nodes {
		if indeg[n.ID] == 0 {
			queue = append(queue, n.ID)
		}
	}
	sort.Strings(queue)
	var order []string
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		order = append(order, cur)
		for _, nxt := range adj[cur] {
			indeg[nxt]--
			if indeg[nxt] == 0 {
				queue = append(queue, nxt)
				sort.Strings(queue)
			}
		}
	}
	if len(order) != len(nodes) {
		return nil, apperr.New(apperr.CodeSchema, "workflow 存在环，请使用循环节点")
	}
	return order, nil
}

func buildMessages(system, user string) []modelgw.Message {
	var msgs []modelgw.Message
	if strings.TrimSpace(system) != "" {
		msgs = append(msgs, modelgw.Message{Role: "system", Content: system})
	}
	msgs = append(msgs, modelgw.Message{Role: "user", Content: user})
	return msgs
}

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
		if v == nil {
			// keep empty
		} else if s, ok := v.(string); ok {
			sb.WriteString(s)
		} else if f, ok := v.(float64); ok {
			sb.WriteString(strconv.FormatFloat(f, 'f', -1, 64))
		} else {
			b, _ := json.Marshal(v)
			sb.WriteString(string(b))
		}
		tpl = tpl[i+2+j+2:]
	}
	return sb.String()
}

// resolveAny resolves {{...}} in nested maps/slices; full-placeholder strings keep original type.
func resolveAny(v any, ctx map[string]any) any {
	switch x := v.(type) {
	case string:
		trim := strings.TrimSpace(x)
		if strings.HasPrefix(trim, "{{") && strings.HasSuffix(trim, "}}") && strings.Count(trim, "{{") == 1 {
			key := strings.TrimSpace(trim[2 : len(trim)-2])
			return lookup(ctx, key)
		}
		return substitute(x, ctx)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, vv := range x {
			out[k] = resolveAny(vv, ctx)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, vv := range x {
			out[i] = resolveAny(vv, ctx)
		}
		return out
	default:
		return v
	}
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

func extractJSON(content string) (map[string]any, error) {
	s := strings.TrimSpace(content)
	if strings.HasPrefix(s, "```") {
		s = strings.TrimPrefix(s, "```json")
		s = strings.TrimPrefix(s, "```")
		s = strings.TrimSuffix(s, "```")
		s = strings.TrimSpace(s)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err == nil {
		return m, nil
	}
	i, j := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if i >= 0 && j > i {
		if err := json.Unmarshal([]byte(s[i:j+1]), &m); err == nil {
			return m, nil
		}
	}
	return nil, fmt.Errorf("not a json object")
}

// evalCondition supports &&, ||, contains, ==, !=, >=, <=, >, <
func evalCondition(expr string, ctx map[string]any) (bool, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return false, fmt.Errorf("empty expression")
	}
	if parts := splitTop(expr, "||"); len(parts) > 1 {
		for _, p := range parts {
			ok, err := evalCondition(p, ctx)
			if err != nil {
				return false, err
			}
			if ok {
				return true, nil
			}
		}
		return false, nil
	}
	if parts := splitTop(expr, "&&"); len(parts) > 1 {
		for _, p := range parts {
			ok, err := evalCondition(p, ctx)
			if err != nil {
				return false, err
			}
			if !ok {
				return false, nil
			}
		}
		return true, nil
	}
	for _, op := range []string{" contains ", "==", "!=", ">=", "<=", ">", "<"} {
		if idx := strings.Index(expr, op); idx >= 0 {
			left := strings.TrimSpace(expr[:idx])
			right := strings.TrimSpace(expr[idx+len(op):])
			lv := resolveOperand(left, ctx)
			rv := resolveOperand(right, ctx)
			switch op {
			case " contains ":
				return strings.Contains(stringify(lv), stringify(rv)), nil
			case "==":
				return looseEqual(lv, rv), nil
			case "!=":
				return !looseEqual(lv, rv), nil
			default:
				lf, lerr := toFloat(lv)
				rf, rerr := toFloat(rv)
				if lerr == nil && rerr == nil {
					switch op {
					case ">=":
						return lf >= rf, nil
					case "<=":
						return lf <= rf, nil
					case ">":
						return lf > rf, nil
					case "<":
						return lf < rf, nil
					}
				}
				ls, rs := stringify(lv), stringify(rv)
				switch op {
				case ">=":
					return ls >= rs, nil
				case "<=":
					return ls <= rs, nil
				case ">":
					return ls > rs, nil
				case "<":
					return ls < rs, nil
				}
			}
		}
	}
	v := resolveOperand(expr, ctx)
	switch x := v.(type) {
	case bool:
		return x, nil
	case nil:
		return false, nil
	default:
		return stringify(x) != "" && stringify(x) != "false" && stringify(x) != "0", nil
	}
}

func splitTop(s, sep string) []string {
	var out []string
	depth := 0
	start := 0
	for i := 0; i <= len(s)-len(sep); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth == 0 && strings.HasPrefix(s[i:], sep) {
			out = append(out, s[start:i])
			i += len(sep) - 1
			start = i + 1
		}
	}
	out = append(out, s[start:])
	return out
}

func resolveOperand(s string, ctx map[string]any) any {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	if strings.HasPrefix(s, "{{") && strings.HasSuffix(s, "}}") {
		return lookup(ctx, strings.TrimSpace(s[2:len(s)-2]))
	}
	if s == "true" {
		return true
	}
	if s == "false" {
		return false
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f
	}
	return substitute(s, ctx)
}

func looseEqual(a, b any) bool {
	if af, aerr := toFloat(a); aerr == nil {
		if bf, berr := toFloat(b); berr == nil {
			return af == bf
		}
	}
	return stringify(a) == stringify(b)
}

// evalArithmetic evaluates + - * / % ( ) expressions.
func evalArithmetic(expr string) (float64, error) {
	p := &arithParser{s: strings.ReplaceAll(expr, " ", "")}
	v, err := p.parseExpr()
	if err != nil {
		return 0, err
	}
	if p.pos != len(p.s) {
		return 0, fmt.Errorf("unexpected char at %d", p.pos)
	}
	return v, nil
}

type arithParser struct {
	s   string
	pos int
}

func (p *arithParser) parseExpr() (float64, error) {
	v, err := p.parseTerm()
	if err != nil {
		return 0, err
	}
	for p.pos < len(p.s) && (p.s[p.pos] == '+' || p.s[p.pos] == '-') {
		op := p.s[p.pos]
		p.pos++
		r, err := p.parseTerm()
		if err != nil {
			return 0, err
		}
		if op == '+' {
			v += r
		} else {
			v -= r
		}
	}
	return v, nil
}

func (p *arithParser) parseTerm() (float64, error) {
	v, err := p.parseFactor()
	if err != nil {
		return 0, err
	}
	for p.pos < len(p.s) && (p.s[p.pos] == '*' || p.s[p.pos] == '/' || p.s[p.pos] == '%') {
		op := p.s[p.pos]
		p.pos++
		r, err := p.parseFactor()
		if err != nil {
			return 0, err
		}
		switch op {
		case '*':
			v *= r
		case '/':
			if r == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			v /= r
		case '%':
			v = float64(int64(v) % int64(r))
		}
	}
	return v, nil
}

func (p *arithParser) parseFactor() (float64, error) {
	if p.pos >= len(p.s) {
		return 0, fmt.Errorf("unexpected end")
	}
	if p.s[p.pos] == '(' {
		p.pos++
		v, err := p.parseExpr()
		if err != nil {
			return 0, err
		}
		if p.pos >= len(p.s) || p.s[p.pos] != ')' {
			return 0, fmt.Errorf("missing )")
		}
		p.pos++
		return v, nil
	}
	if p.s[p.pos] == '-' {
		p.pos++
		v, err := p.parseFactor()
		return -v, err
	}
	start := p.pos
	for p.pos < len(p.s) && (p.s[p.pos] == '.' || (p.s[p.pos] >= '0' && p.s[p.pos] <= '9')) {
		p.pos++
	}
	if start == p.pos {
		return 0, fmt.Errorf("expected number at %d", p.pos)
	}
	return strconv.ParseFloat(p.s[start:p.pos], 64)
}

// ---------- small conversion helpers ----------

func mapAny(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}
func mapBool(v any) map[string]bool {
	out := map[string]bool{}
	if m, ok := v.(map[string]any); ok {
		for k, vv := range m {
			if b, ok := vv.(bool); ok {
				out[k] = b
			}
		}
	}
	return out
}
func stringVal(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
func boolVal(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return false
}
func intVal(v any, def int) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case string:
		if n, err := strconv.Atoi(x); err == nil {
			return n
		}
	}
	return def
}
func stringSlice(v any) []string {
	var out []string
	if arr, ok := v.([]any); ok {
		for _, x := range arr {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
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
	if arr, ok := v.([]string); ok {
		for _, s := range arr {
			if id, err := uuid.Parse(s); err == nil {
				out = append(out, id)
			}
		}
	}
	return out
}
func stringify(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}
func toFloat(v any) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case int:
		return float64(x), nil
	case string:
		return strconv.ParseFloat(strings.TrimSpace(x), 64)
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	}
	return 0, fmt.Errorf("not a number")
}
func toSlice(v any) []any {
	if s, ok := v.([]any); ok {
		return s
	}
	return nil
}
func other(v any) any { return v }
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}
func shortHash(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:4])
}
func isPending(err error, ap **callable.ApprovalPendingError, ip **callable.InputPendingError) bool {
	if e, ok := err.(*callable.ApprovalPendingError); ok {
		*ap = e
		return true
	}
	if e, ok := err.(*callable.InputPendingError); ok {
		*ip = e
		return true
	}
	return false
}
func summarizeOut(out map[string]any) string {
	b, _ := json.Marshal(out)
	return truncateRunes(string(b), 300)
}

var _ = context.Background

func floatPtr(v float64) *float64 { return &v }
