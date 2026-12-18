package toolcenter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/authz"
	"superwork/internal/callable"
	"superwork/internal/config"
	"superwork/internal/identity"
	"superwork/internal/registry"
	"superwork/internal/store"
)

type Service struct {
	st  *store.Store
	reg *registry.Service
	cfg *config.Config
	hc  *http.Client
}

func New(st *store.Store, reg *registry.Service, cfg *config.Config) *Service {
	return &Service{st: st, reg: reg, cfg: cfg, hc: &http.Client{Timeout: 20 * time.Second}}
}

type ImportOptions struct {
	Effect   string `json:"effect"`
	Approval string `json:"approval"`
	BaseURL  string `json:"base_url"`
	Prefix   string `json:"prefix"`
}

var nonAlnum = regexp.MustCompile(`[^a-zA-Z0-9_.-]+`)

func slug(s string) string {
	s = strings.Trim(nonAlnum.ReplaceAllString(strings.ToLower(s), "."), ".")
	if s == "" {
		return "tool"
	}
	return s
}

type importedTool struct {
	Callable       *registry.Callable `json:"callable"`
	Version        int                `json:"version"`
	MCPDeclaration map[string]any     `json:"mcp_declaration"`
	Spec           map[string]any     `json:"spec"`
}

// ImportOpenAPI converts selected operations (all, or filtered by options) into tool callables.
func (s *Service) ImportOpenAPI(ctx context.Context, p *identity.Principal, spaceID uuid.UUID, doc map[string]any, opts ImportOptions) ([]importedTool, error) {
	if err := s.authOnSpace(ctx, p, spaceID); err != nil {
		return nil, err
	}
	paths, _ := doc["paths"].(map[string]any)
	if len(paths) == 0 {
		return nil, apperr.New(apperr.CodeValidation, "OpenAPI 文档缺少 paths")
	}
	base := opts.BaseURL
	if base == "" {
		if servers, ok := doc["servers"].([]any); ok && len(servers) > 0 {
			if sm, ok := servers[0].(map[string]any); ok {
				base, _ = sm["url"].(string)
			}
		}
	}
	if base == "" {
		return nil, apperr.New(apperr.CodeValidation, "缺少服务地址（servers[0].url 或 base_url）")
	}
	base = strings.TrimRight(base, "/")
	title := "openapi"
	if info, ok := doc["info"].(map[string]any); ok {
		if t, ok := info["title"].(string); ok && t != "" {
			title = t
		}
	}
	prefix := opts.Prefix
	if prefix == "" {
		prefix = slug(title)
	}
	effect := opts.Effect
	if effect == "" {
		effect = "read"
	}
	approval := opts.Approval
	if approval == "" {
		approval = "none"
	}
	pathKeys := make([]string, 0, len(paths))
	for k := range paths {
		pathKeys = append(pathKeys, k)
	}
	sort.Strings(pathKeys)
	var out []importedTool
	for _, path := range pathKeys {
		item, ok := paths[path].(map[string]any)
		if !ok {
			continue
		}
		// path-level parameters
		pathParams, _ := item["parameters"].([]any)
		for _, method := range []string{"get", "post", "put", "patch", "delete"} {
			op, ok := item[method].(map[string]any)
			if !ok {
				continue
			}
			opID, _ := op["operationId"].(string)
			key := prefix + "." + slug(opID)
			if opID == "" {
				key = prefix + "." + slug(method+"_"+strings.ReplaceAll(strings.Trim(path, "/"), "/", "_"))
			}
			schema := buildInputSchema(pathParams, op)
			var outSchema map[string]any
			if responses, ok := op["responses"].(map[string]any); ok {
				if r200, ok := responses["200"].(map[string]any); ok {
					if content, ok := r200["content"].(map[string]any); ok {
						if appJSON, ok := content["application/json"].(map[string]any); ok {
							outSchema, _ = appJSON["schema"].(map[string]any)
						}
					}
				}
			}
			urlTpl := base + path
			urlTpl = regexp.MustCompile(`\{([^}]+)\}`).ReplaceAllString(urlTpl, "{{$1}}")
			desc, _ := op["summary"].(string)
			if desc == "" {
				desc, _ = op["description"].(string)
			}
			spec := map[string]any{
				"description":   desc,
				"source":        "openapi",
				"effect":        effect,
				"approval":      approval,
				"input_schema":  schema,
				"output_schema": outSchema,
				"http": map[string]any{
					"method": strings.ToUpper(method),
					"url":    urlTpl,
				},
				"fallback": map[string]any{"handoff": "manual://" + key},
				"limits":   map[string]any{"timeout_ms": 15000, "max_attempts": 2},
				"cost":     map[string]any{"unit": "tool_call", "qty": 1},
			}
			c, v, err := s.reg.Create(ctx, p.TenantID, spaceID, "tool", key, desc, desc, spec, true)
			if err != nil {
				return nil, err
			}
			out = append(out, importedTool{Callable: c, Version: v.Version, MCPDeclaration: MCPDeclaration(c, spec), Spec: spec})
		}
	}
	if len(out) == 0 {
		return nil, apperr.New(apperr.CodeValidation, "OpenAPI 文档中没有可导入的操作")
	}
	return out, nil
}

func buildInputSchema(pathParams []any, op map[string]any) map[string]any {
	props := map[string]any{}
	var required []string
	addParams := func(list []any) {
		for _, raw := range list {
			pm, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			name, _ := pm["name"].(string)
			if name == "" {
				continue
			}
			schema, _ := pm["schema"].(map[string]any)
			if schema == nil {
				schema = map[string]any{"type": "string"}
			}
			if d, _ := pm["description"].(string); d != "" {
				cp := map[string]any{}
				for k, v := range schema {
					cp[k] = v
				}
				cp["description"] = d
				schema = cp
			}
			props[name] = schema
			if req, _ := pm["required"].(bool); req {
				required = append(required, name)
			}
		}
	}
	addParams(pathParams)
	if ps, ok := op["parameters"].([]any); ok {
		addParams(ps)
	}
	if rb, ok := op["requestBody"].(map[string]any); ok {
		if content, ok := rb["content"].(map[string]any); ok {
			if appJSON, ok := content["application/json"].(map[string]any); ok {
				if sch, ok := appJSON["schema"].(map[string]any); ok {
					if p2, ok := sch["properties"].(map[string]any); ok {
						for k, v := range p2 {
							props[k] = v
						}
					}
					if rq, ok := sch["required"].([]any); ok {
						for _, r := range rq {
							if rs, ok := r.(string); ok {
								required = append(required, rs)
							}
						}
					}
				}
			}
		}
	}
	out := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

// MCPDeclaration renders an MCP tools/list compatible declaration.
func MCPDeclaration(c *registry.Callable, spec map[string]any) map[string]any {
	name := strings.ReplaceAll(c.Key, ".", "_")
	desc, _ := spec["description"].(string)
	if desc == "" {
		desc = c.Description
	}
	params, _ := spec["input_schema"].(map[string]any)
	if params == nil {
		params = map[string]any{"type": "object", "properties": map[string]any{}}
	}
	return map[string]any{"name": name, "description": desc, "inputSchema": params}
}

// ConnectMCP discovers tools from an MCP server (JSON-RPC tools/list over HTTP) and registers them.
func (s *Service) ConnectMCP(ctx context.Context, p *identity.Principal, spaceID uuid.UUID, serverURL, prefix, effect, approval string) ([]importedTool, error) {
	if err := s.authOnSpace(ctx, p, spaceID); err != nil {
		return nil, err
	}
	if !callable.HostAllowed(serverURL, s.cfg.HTTPAllowlist) {
		return nil, apperr.New(apperr.CodeForbidden, "MCP 服务地址不在白名单内")
	}
	reqBody, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]any{}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, serverURL, bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.hc.Do(req)
	if err != nil {
		return nil, apperr.New(apperr.CodeToolFailed, "无法连接 MCP 服务: "+err.Error())
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	var rpc struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				Description string         `json:"description"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
		Error map[string]any `json:"error"`
	}
	if err := json.Unmarshal(raw, &rpc); err != nil {
		return nil, apperr.New(apperr.CodeToolFailed, "MCP 响应无法解析")
	}
	if rpc.Error != nil {
		return nil, apperr.New(apperr.CodeToolFailed, fmt.Sprintf("MCP 错误: %v", rpc.Error["message"]))
	}
	if prefix == "" {
		prefix = "mcp"
	}
	if effect == "" {
		effect = "read"
	}
	if approval == "" {
		approval = "none"
	}
	var out []importedTool
	for _, t := range rpc.Result.Tools {
		key := slug(prefix + "." + t.Name)
		spec := map[string]any{
			"description":  t.Description,
			"source":       "mcp",
			"mcp_server":   serverURL,
			"mcp_tool":     t.Name,
			"effect":       effect,
			"approval":     approval,
			"input_schema": t.InputSchema,
			"fallback":     map[string]any{"handoff": "manual://" + key},
		}
		c, v, err := s.reg.Create(ctx, p.TenantID, spaceID, "tool", key, t.Name, t.Description, spec, true)
		if err != nil {
			return nil, err
		}
		out = append(out, importedTool{Callable: c, Version: v.Version, MCPDeclaration: MCPDeclaration(c, spec), Spec: spec})
	}
	return out, nil
}

func (s *Service) ListTools(ctx context.Context, tenantID uuid.UUID, spaceID *uuid.UUID) ([]map[string]any, error) {
	items, err := s.reg.List(ctx, tenantID, "tool", spaceID)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		spec := map[string]any{}
		_ = json.Unmarshal(it.Spec, &spec)
		out = append(out, map[string]any{
			"id": it.ID, "key": it.Key, "ref": it.Ref, "kind": it.Kind, "title": it.Title, "description": it.Description,
			"current_version": it.CurrentVersion, "spec": spec, "mcp_declaration": MCPDeclaration(&it.Callable, spec),
			"effect": spec["effect"], "approval": spec["approval"], "source": spec["source"],
		})
	}
	return out, nil
}

func (s *Service) authOnSpace(ctx context.Context, p *identity.Principal, spaceID uuid.UUID) error {
	if spaceID == uuid.Nil {
		return nil
	}
	// lightweight space membership check using fga_tuples-free SQL
	var ok bool
	err := s.st.Pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM spaces sp WHERE sp.id=$1 AND sp.tenant_id=$2 AND (
			EXISTS (SELECT 1 FROM memberships m WHERE m.tenant_id=$2 AND m.user_id=$3 AND m.role IN ('owner','admin'))
			OR EXISTS (SELECT 1 FROM space_members sm WHERE sm.space_id=sp.id AND sm.user_id=$3 AND sm.role IN ('admin','editor'))
		))`, spaceID, p.TenantID, p.UserID).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return apperr.New(apperr.CodeAuthzDenied, "无权在该空间创建工具")
	}
	return nil
}

var _ = authz.Scope{}
