package modelgw

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/cache"
	"superwork/internal/credential"
	"superwork/internal/safety"
	"superwork/internal/store"
)

type Provider struct {
	ID         uuid.UUID      `json:"id"`
	TenantID   uuid.UUID      `json:"tenant_id"`
	Key        string         `json:"key"`
	Name       string         `json:"name"`
	Kind       string         `json:"kind"`
	BaseURL    string         `json:"base_url"`
	Model      string         `json:"model"`
	ModelType  string         `json:"model_type"`
	Features   map[string]any `json:"features"`
	Limits     map[string]any `json:"limits"`
	RateLimits map[string]any `json:"rate_limits"`
	IsDefault  bool           `json:"is_default"`
	Status     string         `json:"status"`
	HasAPIKey  bool           `json:"has_api_key"`
	HasSecret  bool           `json:"has_secret"`
	APIKeyEnc  []byte         `json:"-"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
}

type ProviderInput struct {
	Key        string         `json:"key"`
	Name       string         `json:"name"`
	Kind       string         `json:"kind"`
	BaseURL    string         `json:"base_url"`
	APIKey     string         `json:"api_key"`
	Model      string         `json:"model"`
	ModelType  string         `json:"model_type"`
	Features   map[string]any `json:"features"`
	Limits     map[string]any `json:"limits"`
	RateLimits map[string]any `json:"rate_limits"`
	IsDefault  bool           `json:"is_default"`
	Status     string         `json:"status"`
}

type ToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type ToolDef struct {
	Type     string `json:"type"`
	Function struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		Parameters  any    `json:"parameters,omitempty"`
	} `json:"function"`
}

type Message struct {
	Role       string     `json:"role"`
	Content    any        `json:"content,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
}

type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type ChatResponse struct {
	ProviderID   uuid.UUID  `json:"provider_id"`
	Model        string     `json:"model"`
	Content      string     `json:"content"`
	ToolCalls    []ToolCall `json:"tool_calls,omitempty"`
	Usage        Usage      `json:"usage"`
	FinishReason string     `json:"finish_reason"`
}

type ChatRequest struct {
	ProviderKey    string
	Messages       []Message
	Tools          []ToolDef
	ResponseFormat map[string]any
	Temperature    *float64
	MaxTokens      int
}

type Service struct {
	st     *store.Store
	cred   *credential.Service
	hc     *http.Client
	cache  *cache.Client
	safety *safety.Service

	rateMu sync.Mutex
	rates  map[uuid.UUID]*rateWindow
}

func (s *Service) SetCache(c *cache.Client)     { s.cache = c }
func (s *Service) SetSafety(sf *safety.Service) { s.safety = sf }

type rateWindow struct {
	minute int64
	count  int
}

// newOutboundHTTPClient prefers IPv4 when the host resolves to both A and AAAA records.
// Some container runtimes have broken IPv6 egress; the default Go dialer can stall on it.
func newOutboundHTTPClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err == nil && net.ParseIP(host) == nil {
				if ips, lerr := net.DefaultResolver.LookupIPAddr(ctx, host); lerr == nil {
					var lastErr error
					for _, ip := range ips {
						if ip.IP.To4() == nil {
							continue
						}
						conn, derr := dialer.DialContext(ctx, "tcp4", net.JoinHostPort(ip.IP.String(), port))
						if derr == nil {
							return conn, nil
						}
						lastErr = derr
					}
					if lastErr != nil {
						return nil, lastErr
					}
				}
			}
			return dialer.DialContext(ctx, network, addr)
		},
		TLSHandshakeTimeout: 15 * time.Second,
		MaxIdleConns:        100,
		IdleConnTimeout:     90 * time.Second,
	}
	return &http.Client{Timeout: timeout, Transport: tr}
}

func New(st *store.Store, cred *credential.Service) *Service {
	return &Service{st: st, cred: cred, hc: newOutboundHTTPClient(120 * time.Second), rates: map[uuid.UUID]*rateWindow{}}
}

func (s *Service) CreateProvider(ctx context.Context, tenantID uuid.UUID, in ProviderInput) (*Provider, error) {
	if strings.TrimSpace(in.Key) == "" {
		return nil, apperr.New(apperr.CodeValidation, "模型标识 key 不能为空")
	}
	if in.Kind == "" {
		in.Kind = "openai_compatible"
	}
	if in.Kind != "openai_compatible" && in.Kind != "vllm" && in.Kind != "mock" {
		return nil, apperr.New(apperr.CodeValidation, "不支持的 provider 类型")
	}
	if in.ModelType == "" {
		in.ModelType = "chat"
	}
	if in.Kind != "mock" && strings.TrimSpace(in.BaseURL) == "" {
		return nil, apperr.New(apperr.CodeValidation, "base_url 不能为空")
	}
	if in.Name == "" {
		in.Name = in.Key
	}
	if in.Features == nil {
		in.Features = map[string]any{"tool_calling": true, "json_mode": true, "ctx_window": 32768}
	}
	if in.Limits == nil {
		in.Limits = map[string]any{"timeout_ms": 60000}
	}
	if in.RateLimits == nil {
		in.RateLimits = map[string]any{}
	}
	if in.Status == "" {
		in.Status = "active"
	}
	featJSON, _ := json.Marshal(in.Features)
	limJSON, _ := json.Marshal(in.Limits)
	rlJSON, _ := json.Marshal(in.RateLimits)
	var enc []byte
	if in.APIKey != "" {
		e, err := s.cred.Encrypt(in.APIKey)
		if err != nil {
			return nil, err
		}
		enc = e
	}
	if in.IsDefault {
		_, _ = s.st.Pool.Exec(ctx, `UPDATE model_providers SET is_default=false WHERE tenant_id=$1 AND model_type=$2`, tenantID, in.ModelType)
	}
	p := &Provider{TenantID: tenantID, Key: in.Key, Name: in.Name, Kind: in.Kind, BaseURL: strings.TrimRight(in.BaseURL, "/"), Model: in.Model, ModelType: in.ModelType, Features: in.Features, Limits: in.Limits, RateLimits: in.RateLimits, IsDefault: in.IsDefault, Status: in.Status, HasAPIKey: len(enc) > 0, APIKeyEnc: enc}
	err := s.st.Pool.QueryRow(ctx, `INSERT INTO model_providers(tenant_id,key,name,kind,base_url,api_key_enc,model,model_type,features,limits,rate_limits,is_default,status)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING id,created_at,updated_at`,
		tenantID, in.Key, in.Name, in.Kind, p.BaseURL, enc, in.Model, in.ModelType, featJSON, limJSON, rlJSON, in.IsDefault, in.Status).
		Scan(&p.ID, &p.CreatedAt, &p.UpdatedAt)
	if store.IsUniqueViolation(err) {
		return nil, apperr.New(apperr.CodeConflict, "模型 key 已存在")
	}
	return p, err
}

const provCols = `id,tenant_id,key,name,kind,base_url,api_key_enc,model,model_type,features,limits,rate_limits,is_default,status,created_at,updated_at`

func scanProvider(row interface{ Scan(...any) error }) (*Provider, error) {
	var p Provider
	var feat, lim, rl []byte
	err := row.Scan(&p.ID, &p.TenantID, &p.Key, &p.Name, &p.Kind, &p.BaseURL, &p.APIKeyEnc, &p.Model, &p.ModelType, &feat, &lim, &rl, &p.IsDefault, &p.Status, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(feat, &p.Features)
	_ = json.Unmarshal(lim, &p.Limits)
	_ = json.Unmarshal(rl, &p.RateLimits)
	p.HasAPIKey = len(p.APIKeyEnc) > 0
	p.HasSecret = p.HasAPIKey
	return &p, nil
}

func (s *Service) ListProviders(ctx context.Context, tenantID uuid.UUID) ([]Provider, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT `+provCols+` FROM model_providers WHERE tenant_id=$1 ORDER BY created_at`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Provider{}
	for rows.Next() {
		p, err := scanProvider(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Service) GetProvider(ctx context.Context, tenantID, id uuid.UUID) (*Provider, error) {
	p, err := scanProvider(s.st.Pool.QueryRow(ctx, `SELECT `+provCols+` FROM model_providers WHERE id=$1 AND tenant_id=$2`, id, tenantID))
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "模型不存在")
	}
	return p, err
}

func (s *Service) UpdateProvider(ctx context.Context, tenantID, id uuid.UUID, in ProviderInput) (*Provider, error) {
	p, err := s.GetProvider(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if in.Name != "" {
		p.Name = in.Name
	}
	if in.BaseURL != "" {
		p.BaseURL = strings.TrimRight(in.BaseURL, "/")
	}
	if in.Model != "" {
		p.Model = in.Model
	}
	if in.Status != "" {
		p.Status = in.Status
	}
	if in.Features != nil {
		p.Features = in.Features
	}
	if in.Limits != nil {
		p.Limits = in.Limits
	}
	if in.RateLimits != nil {
		p.RateLimits = in.RateLimits
	}
	if in.APIKey != "" {
		enc, err := s.cred.Encrypt(in.APIKey)
		if err != nil {
			return nil, err
		}
		p.APIKeyEnc = enc
		p.HasAPIKey = true
	}
	if in.IsDefault {
		_, _ = s.st.Pool.Exec(ctx, `UPDATE model_providers SET is_default=false WHERE tenant_id=$1 AND model_type=$2`, tenantID, p.ModelType)
		p.IsDefault = true
	}
	feat, _ := json.Marshal(p.Features)
	lim, _ := json.Marshal(p.Limits)
	rl, _ := json.Marshal(p.RateLimits)
	_, err = s.st.Pool.Exec(ctx, `UPDATE model_providers SET name=$1,base_url=$2,api_key_enc=$3,model=$4,features=$5,limits=$6,rate_limits=$7,is_default=$8,status=$9,updated_at=now() WHERE id=$10 AND tenant_id=$11`,
		p.Name, p.BaseURL, p.APIKeyEnc, p.Model, feat, lim, rl, p.IsDefault, p.Status, id, tenantID)
	return s.GetProvider(ctx, tenantID, id)
}

func (s *Service) DeleteProvider(ctx context.Context, tenantID, id uuid.UUID) error {
	_, err := s.st.Pool.Exec(ctx, `DELETE FROM model_providers WHERE id=$1 AND tenant_id=$2`, id, tenantID)
	return err
}

// ResolveChat prefers explicit key/model, then default chat provider, then any active chat provider.
func (s *Service) ResolveChat(ctx context.Context, tenantID uuid.UUID, key string) (*Provider, error) {
	return s.resolve(ctx, tenantID, "chat", key)
}

// ResolveMultimodal resolves a multimodal provider (image / audio / video understanding).
func (s *Service) ResolveMultimodal(ctx context.Context, tenantID uuid.UUID, key string) (*Provider, error) {
	return s.resolve(ctx, tenantID, "multimodal", key)
}

// ChatMultimodal invokes a configured multimodal (OpenAI-compatible) provider.
func (s *Service) ChatMultimodal(ctx context.Context, tenantID uuid.UUID, key string, req ChatRequest) (*ChatResponse, error) {
	p, err := s.ResolveMultimodal(ctx, tenantID, key)
	if err != nil {
		return nil, err
	}
	return s.ChatWithProvider(ctx, p, req)
}

func (s *Service) ResolveEmbedding(ctx context.Context, tenantID uuid.UUID, key string) (*Provider, error) {
	return s.resolve(ctx, tenantID, "embedding", key)
}

func (s *Service) resolve(ctx context.Context, tenantID uuid.UUID, modelType, key string) (*Provider, error) {
	var p *Provider
	var err error
	if key != "" {
		p, err = scanProvider(s.st.Pool.QueryRow(ctx, `SELECT `+provCols+` FROM model_providers WHERE tenant_id=$1 AND (key=$2 OR id::text=$2 OR name=$2 OR model=$2) AND status='active' ORDER BY (model_type=$3) DESC LIMIT 1`, tenantID, key, modelType))
	} else {
		p, err = scanProvider(s.st.Pool.QueryRow(ctx, `SELECT `+provCols+` FROM model_providers WHERE tenant_id=$1 AND model_type=$2 AND status='active' ORDER BY is_default DESC, created_at ASC LIMIT 1`, tenantID, modelType))
	}
	if store.IsNoRows(err) || (err == nil && key == "" && p.ModelType != modelType) {
		return nil, apperr.New(apperr.CodeModelUnavailable, "未配置可用的 "+modelType+" 模型服务")
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (s *Service) checkRate(ctx context.Context, p *Provider) error {
	rpm := 0
	switch v := p.RateLimits["rpm"].(type) {
	case float64:
		rpm = int(v)
	case int:
		rpm = v
	}
	if rpm <= 0 {
		return nil
	}
	// Prefer Valkey fixed-window counter; fall back to in-process window if cache is degraded.
	if s.cache != nil {
		minute := time.Now().Unix() / 60
		if n, err := s.cache.IncrWindow(ctx, fmt.Sprintf("sw:rl:model:%s:%d", p.ID.String(), minute), time.Minute); err == nil {
			if n > int64(rpm) {
				return apperr.New(apperr.CodeModelRateLimit, "模型调用超过限频 RPM").WithDetails(map[string]any{"rpm": rpm})
			}
			return nil
		}
	}
	now := time.Now().Unix() / 60
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	w := s.rates[p.ID]
	if w == nil || w.minute != now {
		w = &rateWindow{minute: now}
		s.rates[p.ID] = w
	}
	if w.count >= rpm {
		return apperr.New(apperr.CodeModelRateLimit, "模型调用超过限频 RPM").WithDetails(map[string]any{"rpm": rpm})
	}
	w.count++
	return nil
}

func (s *Service) apiKey(p *Provider) string {
	if len(p.APIKeyEnc) == 0 {
		return ""
	}
	return s.cred.DecryptString(p.APIKeyEnc)
}

// Chat invokes a chat provider (OpenAI compatible or deterministic mock).
func (s *Service) Chat(ctx context.Context, tenantID uuid.UUID, key string, req ChatRequest) (*ChatResponse, error) {
	p, err := s.ResolveChat(ctx, tenantID, key)
	if err != nil {
		return nil, err
	}
	return s.ChatWithProvider(ctx, p, req)
}

func (s *Service) ChatWithProvider(ctx context.Context, p *Provider, req ChatRequest) (*ChatResponse, error) {
	if err := s.checkRate(ctx, p); err != nil {
		return nil, err
	}
	// Input content safety: block/mask according to tenant word list.
	msgs, err := s.sanitizeInput(ctx, p.TenantID, req.Messages)
	if err != nil {
		return nil, err
	}
	req.Messages = msgs
	resp, err := s.chatRaw(ctx, p, req)
	if err != nil {
		return nil, err
	}
	if s.safety != nil && resp != nil {
		out, serr := s.safety.Check(ctx, p.TenantID, resp.Content)
		if serr != nil {
			return nil, serr
		}
		resp.Content = out
	}
	return resp, nil
}

// sanitizeInput applies tenant content-safety rules to non-tool messages before a model call.
func (s *Service) sanitizeInput(ctx context.Context, tenantID uuid.UUID, msgs []Message) ([]Message, error) {
	if s.safety == nil {
		return msgs, nil
	}
	safeMsgs := make([]Message, len(msgs))
	copy(safeMsgs, msgs)
	for i := range safeMsgs {
		if safeMsgs[i].Role == "tool" {
			continue // tool output treated as untrusted data, filtered separately by caller if needed
		}
		switch c := safeMsgs[i].Content.(type) {
		case string:
			out, err := s.safety.Check(ctx, tenantID, c)
			if err != nil {
				return nil, err
			}
			safeMsgs[i].Content = out
		case []any:
			cp := make([]any, len(c))
			for j, part := range c {
				if m, ok := part.(map[string]any); ok {
					if t, ok := m["text"].(string); ok {
						out, err := s.safety.Check(ctx, tenantID, t)
						if err != nil {
							return nil, err
						}
						nm := map[string]any{}
						for k, v := range m {
							nm[k] = v
						}
						nm["text"] = out
						cp[j] = nm
						continue
					}
				}
				cp[j] = part
			}
			safeMsgs[i].Content = cp
		}
	}
	return safeMsgs, nil
}

// StreamHandler receives incremental assistant text as it is generated.
type StreamHandler func(delta string)

// ChatStream invokes a chat provider with server-sent-event streaming and forwards text deltas.
// Tool calls are reassembled from streamed fragments and returned on the final response.
// Mock providers emit the full answer in small chunks so streaming can be exercised offline.
func (s *Service) ChatStream(ctx context.Context, tenantID uuid.UUID, key string, req ChatRequest, onDelta StreamHandler) (*ChatResponse, error) {
	p, err := s.ResolveChat(ctx, tenantID, key)
	if err != nil {
		return nil, err
	}
	if err := s.checkRate(ctx, p); err != nil {
		return nil, err
	}
	msgs, err := s.sanitizeInput(ctx, p.TenantID, req.Messages)
	if err != nil {
		return nil, err
	}
	req.Messages = msgs
	var resp *ChatResponse
	if p.Kind == "mock" {
		resp, err = mockChat(p, req)
		if err != nil {
			return nil, err
		}
		if onDelta != nil && resp.Content != "" {
			r := []rune(resp.Content)
			for i := 0; i < len(r); i += 12 {
				j := i + 12
				if j > len(r) {
					j = len(r)
				}
				onDelta(string(r[i:j]))
			}
		}
	} else {
		started := false
		wrapped := func(d string) {
			if d != "" {
				started = true
			}
			if onDelta != nil {
				onDelta(d)
			}
		}
		for attempt := 0; attempt < 2; attempt++ {
			resp, err = s.chatRawStream(ctx, p, req, wrapped)
			if err == nil {
				break
			}
			// Retry once when the upstream stalled before producing any text (e.g. provider
			// congestion), so a transient hang does not fail the whole run.
			if ctx.Err() != nil || started || attempt == 1 {
				return nil, err
			}
			select {
			case <-ctx.Done():
				return nil, err
			case <-time.After(600 * time.Millisecond):
			}
		}
	}
	if s.safety != nil && resp != nil {
		out, serr := s.safety.Check(ctx, p.TenantID, resp.Content)
		if serr != nil {
			return nil, serr
		}
		resp.Content = out
	}
	return resp, nil
}

// chatRawStream calls an OpenAI-compatible /chat/completions with stream=true and consumes SSE.
func (s *Service) chatRawStream(ctx context.Context, p *Provider, req ChatRequest, onDelta StreamHandler) (*ChatResponse, error) {
	if len(req.Tools) > 0 {
		if tc, ok := p.Features["tool_calling"].(bool); ok && !tc {
			return nil, apperr.New(apperr.CodeModelToolUnsupport, "该模型不支持 tool calling")
		}
	}
	do := func(includeUsage bool) (*http.Response, error) {
		body := map[string]any{"model": p.Model, "messages": req.Messages, "stream": true}
		if includeUsage {
			body["stream_options"] = map[string]any{"include_usage": true}
		}
		if len(req.Tools) > 0 {
			body["tools"] = req.Tools
			body["tool_choice"] = "auto"
		}
		if req.ResponseFormat != nil {
			body["response_format"] = req.ResponseFormat
		}
		if req.Temperature != nil {
			body["temperature"] = *req.Temperature
		}
		if req.MaxTokens > 0 {
			body["max_tokens"] = req.MaxTokens
		}
		b, _ := json.Marshal(body)
		url := strings.TrimRight(p.BaseURL, "/")
		if strings.HasSuffix(url, "/v1") {
			url += "/chat/completions"
		} else {
			url += "/v1/chat/completions"
		}
		hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		hreq.Header.Set("Content-Type", "application/json")
		hreq.Header.Set("Accept", "text/event-stream")
		if k := s.apiKey(p); k != "" {
			hreq.Header.Set("Authorization", "Bearer "+k)
		}
		timeout := 120 * time.Second
		if v, ok := p.Limits["timeout_ms"].(float64); ok && v > 0 {
			timeout = time.Duration(v) * time.Millisecond
		}
		client := newOutboundHTTPClient(timeout)
		return client.Do(hreq)
	}
	resp, err := do(true)
	if err != nil {
		return nil, apperr.New(apperr.CodeModelUnavailable, "模型服务不可达: "+err.Error()).Retry()
	}
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		status := resp.StatusCode
		resp.Body.Close()
		if status == 400 || status == 422 {
			// Some OpenAI-compatible gateways reject stream_options; retry once without it.
			resp2, err2 := do(false)
			if err2 != nil {
				return nil, apperr.New(apperr.CodeModelUnavailable, "模型服务不可达: "+err2.Error()).Retry()
			}
			if resp2.StatusCode >= 300 {
				raw2, _ := io.ReadAll(io.LimitReader(resp2.Body, 8<<10))
				resp2.Body.Close()
				return nil, apperr.New(apperr.CodeModelUnavailable, fmt.Sprintf("模型服务返回 %d: %s", resp2.StatusCode, truncate(string(raw2), 300))).Retry()
			}
			resp = resp2
		} else if status == 429 {
			return nil, apperr.New(apperr.CodeModelRateLimit, "模型服务端限频").Retry()
		} else {
			return nil, apperr.New(apperr.CodeModelUnavailable, fmt.Sprintf("模型服务返回 %d: %s", status, truncate(string(raw), 300))).Retry()
		}
	}
	defer resp.Body.Close()
	if ct := strings.ToLower(resp.Header.Get("Content-Type")); ct != "" && !strings.Contains(ct, "event-stream") {
		// Provider ignored stream=true and returned a regular JSON completion.
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		var parsed struct {
			Model   string `json:"model"`
			Choices []struct {
				Message struct {
					Role      string     `json:"role"`
					Content   string     `json:"content"`
					ToolCalls []ToolCall `json:"tool_calls"`
				} `json:"message"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage Usage `json:"usage"`
		}
		if uerr := json.Unmarshal(raw, &parsed); uerr != nil || len(parsed.Choices) == 0 {
			return nil, apperr.New(apperr.CodeModelUnavailable, "模型响应无法解析")
		}
		m := parsed.Choices[0].Message
		out := &ChatResponse{ProviderID: p.ID, Model: parsed.Model, Content: m.Content, ToolCalls: m.ToolCalls, Usage: parsed.Usage, FinishReason: parsed.Choices[0].FinishReason}
		if out.Model == "" {
			out.Model = p.Model
		}
		for i := range out.ToolCalls {
			if out.ToolCalls[i].Type == "" {
				out.ToolCalls[i].Type = "function"
			}
		}
		if onDelta != nil && out.Content != "" {
			onDelta(out.Content)
		}
		return out, nil
	}
	return s.consumeChatStream(p, resp.Body, onDelta)
}

func (s *Service) consumeChatStream(p *Provider, body io.Reader, onDelta StreamHandler) (*ChatResponse, error) {
	out := &ChatResponse{ProviderID: p.ID, Model: p.Model}
	var content strings.Builder
	type tcAcc struct {
		id, typ, name string
		args          strings.Builder
	}
	tcs := map[int]*tcAcc{}
	var order []int
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var chunk struct {
			Model   string `json:"model"`
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Type     string `json:"type"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage *Usage `json:"usage"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if chunk.Model != "" {
			out.Model = chunk.Model
		}
		if chunk.Usage != nil {
			out.Usage = *chunk.Usage
		}
		for _, ch := range chunk.Choices {
			if ch.Delta.Content != "" {
				content.WriteString(ch.Delta.Content)
				if onDelta != nil {
					onDelta(ch.Delta.Content)
				}
			}
			for _, d := range ch.Delta.ToolCalls {
				acc := tcs[d.Index]
				if acc == nil {
					acc = &tcAcc{}
					tcs[d.Index] = acc
					order = append(order, d.Index)
				}
				if d.ID != "" {
					acc.id = d.ID
				}
				if d.Type != "" {
					acc.typ = d.Type
				}
				if d.Function.Name != "" {
					acc.name += d.Function.Name
				}
				acc.args.WriteString(d.Function.Arguments)
			}
			if ch.FinishReason != "" {
				out.FinishReason = ch.FinishReason
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, apperr.New(apperr.CodeModelUnavailable, "模型流式响应中断: "+err.Error()).Retry()
	}
	out.Content = content.String()
	for _, idx := range order {
		acc := tcs[idx]
		tc := ToolCall{ID: acc.id, Type: acc.typ}
		if tc.Type == "" {
			tc.Type = "function"
		}
		if tc.ID == "" {
			tc.ID = fmt.Sprintf("call_%d", idx)
		}
		tc.Function.Name = acc.name
		tc.Function.Arguments = acc.args.String()
		out.ToolCalls = append(out.ToolCalls, tc)
	}
	if out.Model == "" {
		out.Model = p.Model
	}
	return out, nil
}

func (s *Service) chatRaw(ctx context.Context, p *Provider, req ChatRequest) (*ChatResponse, error) {
	if p.Kind == "mock" {
		return mockChat(p, req)
	}
	if len(req.Tools) > 0 {
		if tc, ok := p.Features["tool_calling"].(bool); ok && !tc {
			return nil, apperr.New(apperr.CodeModelToolUnsupport, "该模型不支持 tool calling")
		}
	}
	body := map[string]any{"model": p.Model, "messages": req.Messages}
	if len(req.Tools) > 0 {
		body["tools"] = req.Tools
		body["tool_choice"] = "auto"
	}
	if req.ResponseFormat != nil {
		body["response_format"] = req.ResponseFormat
	}
	if req.Temperature != nil {
		body["temperature"] = *req.Temperature
	}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	}
	b, _ := json.Marshal(body)
	url := strings.TrimRight(p.BaseURL, "/")
	if strings.HasSuffix(url, "/v1") {
		url += "/chat/completions"
	} else {
		url += "/v1/chat/completions"
	}
	timeout := 120 * time.Second
	if v, ok := p.Limits["timeout_ms"].(float64); ok && v > 0 {
		timeout = time.Duration(v) * time.Millisecond
	}
	var resp *http.Response
	for attempt := 0; attempt < 2; attempt++ {
		hreq, rerr := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
		if rerr != nil {
			return nil, rerr
		}
		hreq.Header.Set("Content-Type", "application/json")
		if k := s.apiKey(p); k != "" {
			hreq.Header.Set("Authorization", "Bearer "+k)
		}
		client := newOutboundHTTPClient(timeout)
		resp, rerr = client.Do(hreq)
		if rerr == nil {
			break
		}
		if ctx.Err() != nil || attempt == 1 {
			return nil, apperr.New(apperr.CodeModelUnavailable, "模型服务不可达: "+rerr.Error()).Retry()
		}
		// Transient transport/timeout error before response headers: retry once after a short pause.
		select {
		case <-ctx.Done():
			return nil, apperr.New(apperr.CodeModelUnavailable, "模型服务不可达: "+rerr.Error()).Retry()
		case <-time.After(600 * time.Millisecond):
		}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == 429 {
		return nil, apperr.New(apperr.CodeModelRateLimit, "模型服务端限频").Retry()
	}
	if resp.StatusCode >= 300 {
		return nil, apperr.New(apperr.CodeModelUnavailable, fmt.Sprintf("模型服务返回 %d: %s", resp.StatusCode, truncate(string(raw), 300))).Retry()
	}
	var parsed struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Role      string     `json:"role"`
				Content   string     `json:"content"`
				ToolCalls []ToolCall `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage Usage `json:"usage"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || len(parsed.Choices) == 0 {
		return nil, apperr.New(apperr.CodeModelUnavailable, "模型响应无法解析")
	}
	m := parsed.Choices[0].Message
	out := &ChatResponse{ProviderID: p.ID, Model: parsed.Model, Content: m.Content, ToolCalls: m.ToolCalls, Usage: parsed.Usage, FinishReason: parsed.Choices[0].FinishReason}
	if out.Model == "" {
		out.Model = p.Model
	}
	for i := range out.ToolCalls {
		if out.ToolCalls[i].Type == "" {
			out.ToolCalls[i].Type = "function"
		}
	}
	return out, nil
}

// Embed returns vectors for the given inputs. Mock provider returns deterministic 1024-dim hashed embeddings.
func (s *Service) Embed(ctx context.Context, tenantID uuid.UUID, key string, inputs []string) ([][]float32, string, error) {
	p, err := s.ResolveEmbedding(ctx, tenantID, key)
	if err != nil {
		return nil, "", err
	}
	if p.Kind == "mock" {
		out := make([][]float32, len(inputs))
		for i, in := range inputs {
			out[i] = mockEmbedding(in, 1024)
		}
		return out, p.Key, nil
	}
	url := strings.TrimRight(p.BaseURL, "/")
	if strings.HasSuffix(url, "/v1") {
		url += "/embeddings"
	} else {
		url += "/v1/embeddings"
	}
	body, _ := json.Marshal(map[string]any{"model": p.Model, "input": inputs})
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	hreq.Header.Set("Content-Type", "application/json")
	if k := s.apiKey(p); k != "" {
		hreq.Header.Set("Authorization", "Bearer "+k)
	}
	resp, err := s.hc.Do(hreq)
	if err != nil {
		return nil, "", apperr.New(apperr.CodeModelUnavailable, "embedding 服务不可达: "+err.Error()).Retry()
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode >= 300 {
		return nil, "", apperr.New(apperr.CodeModelUnavailable, fmt.Sprintf("embedding 返回 %d: %s", resp.StatusCode, truncate(string(raw), 200)))
	}
	var parsed struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || len(parsed.Data) != len(inputs) {
		return nil, "", apperr.New(apperr.CodeModelUnavailable, "embedding 响应无法解析")
	}
	out := make([][]float32, len(inputs))
	for _, d := range parsed.Data {
		if d.Index >= 0 && d.Index < len(out) {
			out[d.Index] = d.Embedding
		}
	}
	for i, v := range out {
		if len(v) != 1024 {
			return nil, "", apperr.New(apperr.CodeModelUnavailable, fmt.Sprintf("embedding 维度必须为 1024（实际 %d，输入 %d）", len(v), i))
		}
	}
	return out, p.Key, nil
}

// Rerank orders candidate indices by relevance. Missing provider returns E_MODEL_UNAVAILABLE.
func (s *Service) Rerank(ctx context.Context, tenantID uuid.UUID, key, query string, docs []string) ([]int, error) {
	p, err := s.resolve(ctx, tenantID, "rerank", key)
	if err != nil {
		return nil, err
	}
	scores := make([]float64, len(docs))
	if p.Kind == "mock" {
		qgrams := gramSet(query)
		for i, d := range docs {
			dg := gramSet(d)
			inter := 0
			for g := range qgrams {
				if dg[g] {
					inter++
				}
			}
			scores[i] = float64(inter) / float64(len(qgrams)+1)
		}
	} else {
		url := strings.TrimRight(p.BaseURL, "/")
		if strings.HasSuffix(url, "/v1") {
			url += "/rerank"
		} else {
			url += "/v1/rerank"
		}
		body, _ := json.Marshal(map[string]any{"model": p.Model, "query": query, "documents": docs})
		hreq, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		hreq.Header.Set("Content-Type", "application/json")
		if k := s.apiKey(p); k != "" {
			hreq.Header.Set("Authorization", "Bearer "+k)
		}
		resp, err := s.hc.Do(hreq)
		if err != nil {
			return nil, apperr.New(apperr.CodeModelUnavailable, "rerank 服务不可达").Retry()
		}
		defer resp.Body.Close()
		var parsed struct {
			Results []struct {
				Index int     `json:"index"`
				Score float64 `json:"relevance_score"`
			} `json:"results"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
			return nil, apperr.New(apperr.CodeModelUnavailable, "rerank 响应无法解析")
		}
		for _, r := range parsed.Results {
			if r.Index >= 0 && r.Index < len(scores) {
				scores[r.Index] = r.Score
			}
		}
	}
	idx := make([]int, len(docs))
	for i := range idx {
		idx[i] = i
	}
	for i := 1; i < len(idx); i++ {
		for j := i; j > 0 && scores[idx[j]] > scores[idx[j-1]]; j-- {
			idx[j], idx[j-1] = idx[j-1], idx[j]
		}
	}
	return idx, nil
}

func (s *Service) Test(ctx context.Context, tenantID, id uuid.UUID) (map[string]any, error) {
	p, err := s.GetProvider(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	if p.ModelType == "embedding" {
		vecs, _, err := s.Embed(ctx, tenantID, p.Key, []string{"连接测试"})
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, nil
		}
		return map[string]any{"ok": true, "dim": len(vecs[0]), "latency_ms": time.Since(start).Milliseconds()}, nil
	}
	resp, err := s.ChatWithProvider(ctx, p, ChatRequest{Messages: []Message{{Role: "user", Content: "ping"}}})
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	return map[string]any{"ok": true, "reply": truncate(resp.Content, 100), "latency_ms": time.Since(start).Milliseconds(), "usage": resp.Usage}, nil
}

// ---------- helpers ----------

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// Text extracts plain text from a message content of type string or content-parts array.
func Text(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var sb strings.Builder
		for _, part := range v {
			if m, ok := part.(map[string]any); ok {
				if t, ok := m["text"].(string); ok {
					sb.WriteString(t)
				}
			}
		}
		return sb.String()
	case nil:
		return ""
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

var mockMarkerRe = regexp.MustCompile(`(?s)MOCK:(\{.*?\}|[^\n]+)`)
var orderIDRe = regexp.MustCompile(`(?:order_id|订单号?|订单)[":：=\s]*([A-Za-z0-9_-]{2,32})`)
var ticketIDRe = regexp.MustCompile(`ticket[_-]?id["：:=\s]*([A-Za-z0-9_-]{2,32})`)

func mockChat(p *Provider, req ChatRequest) (*ChatResponse, error) {
	resp := &ChatResponse{ProviderID: p.ID, Model: p.Model}
	promptTokens := 0
	for _, m := range req.Messages {
		promptTokens += len([]rune(Text(m.Content)))/2 + 4
	}
	resp.Usage.PromptTokens = promptTokens

	// Explicit scripted marker in the last non-tool message wins: MOCK:{"json":...} or MOCK:final text
	var lastUser, lastTool string
	var lastUserIdx = -1
	for i := len(req.Messages) - 1; i >= 0; i-- {
		m := req.Messages[i]
		if m.Role == "tool" && lastTool == "" {
			lastTool = Text(m.Content)
		}
		if m.Role == "user" && lastUserIdx < 0 {
			lastUser = Text(m.Content)
			lastUserIdx = i
		}
	}
	if idx := strings.Index(lastUser, "MOCK:"); idx >= 0 {
		payload := strings.TrimSpace(lastUser[idx+5:])
		if payload != "" && (payload[0] == '{' || payload[0] == '[') {
			// 支持跨行 JSON 负载（对象或数组），截取第一个完整 JSON 值
			if dec := json.NewDecoder(strings.NewReader(payload)); dec != nil {
				var raw json.RawMessage
				if derr := dec.Decode(&raw); derr == nil {
					payload = string(raw)
				}
			}
		} else if nl := strings.IndexByte(payload, '\n'); nl >= 0 {
			payload = strings.TrimSpace(payload[:nl])
		}
		resp.Content = payload
		resp.FinishReason = "stop"
		resp.Usage.CompletionTokens = len([]rune(payload))/2 + 2
		resp.Usage.TotalTokens = resp.Usage.PromptTokens + resp.Usage.CompletionTokens
		return resp, nil
	}

	// Tool calling script: check which tools already have results in this step's tail.
	toolNames := map[string]ToolDef{}
	for _, t := range req.Tools {
		toolNames[t.Function.Name] = t
	}
	// Count tool messages since last user message
	usedTools := map[string]bool{}
	for i := lastUserIdx + 1; i < len(req.Messages); i++ {
		m := req.Messages[i]
		if m.Role == "tool" {
			usedTools[m.Name] = true
		}
		for _, tc := range m.ToolCalls {
			usedTools[tc.Function.Name] = true
		}
	}
	if len(req.Tools) > 0 {
		// scripted parallel tool calls: MOCK_TOOLS:tool_a|{"x":1};tool_b|{"x":2}
		if m := regexp.MustCompile(`MOCK_TOOLS:([^\n]+)`).FindStringSubmatch(lastUser); len(m) >= 2 {
			var tcs []ToolCall
			for _, part := range strings.Split(m[1], ";") {
				part = strings.TrimSpace(part)
				if part == "" {
					continue
				}
				name, args := part, "{}"
				if i := strings.Index(part, "|"); i >= 0 {
					name = strings.TrimSpace(part[:i])
					args = strings.TrimSpace(part[i+1:])
					if args == "" {
						args = "{}"
					}
				}
				if _, ok := toolNames[name]; !ok || usedTools[name] {
					continue
				}
				tc := ToolCall{ID: "call_" + hex.EncodeToString(shortHash(name+args))[:10], Type: "function"}
				tc.Function.Name = name
				tc.Function.Arguments = args
				tcs = append(tcs, tc)
			}
			if len(tcs) > 0 {
				resp.ToolCalls = tcs
				resp.FinishReason = "tool_calls"
				resp.Usage.CompletionTokens = 8 * len(tcs)
				resp.Usage.TotalTokens = promptTokens + resp.Usage.CompletionTokens
				return resp, nil
			}
		}
		// scripted tool call: MOCK_TOOL:tool_name|{"arg":1}
		if m := regexp.MustCompile(`MOCK_TOOL:([A-Za-z0-9_\-\.]+)\|?(\{.*\})?`).FindStringSubmatch(lastUser); len(m) >= 2 {
			name := m[1]
			args := "{}"
			if len(m) >= 3 && m[2] != "" {
				args = m[2]
			}
			if _, ok := toolNames[name]; ok && !usedTools[name] {
				return mockToolCall(resp, name, args, promptTokens), nil
			}
		}
		orderID := ""
		if m := orderIDRe.FindStringSubmatch(lastUser); len(m) == 2 {
			orderID = m[1]
		}
		// 1) first read/query tool
		if lastTool == "" {
			for _, t := range req.Tools {
				n := strings.ToLower(t.Function.Name)
				if strings.HasPrefix(n, "builtin__") {
					continue // builtin sandbox tools are invoked only via explicit MOCK_TOOL script
				}
				if strings.Contains(n, "query") || strings.Contains(n, "search") || strings.Contains(n, "get") || strings.Contains(n, "read") {
					args := map[string]any{}
					if orderID != "" {
						args["order_id"] = orderID
					} else {
						args["query"] = truncate(lastUser, 60)
					}
					b, _ := json.Marshal(args)
					return mockToolCall(resp, t.Function.Name, string(b), promptTokens), nil
				}
			}
		}
		// 2) write/create/ticket tool once
		for _, t := range req.Tools {
			n := strings.ToLower(t.Function.Name)
			if strings.HasPrefix(n, "builtin__") {
				continue // builtin write/bash are approval-gated and only used via script
			}
			if (strings.Contains(n, "create") || strings.Contains(n, "ticket") || strings.Contains(n, "write") || strings.Contains(n, "update")) && !usedTools[t.Function.Name] {
				args := map[string]any{"order_id": orderID, "title": "自动创建工单：" + truncate(stripOrderNoise(lastUser), 40)}
				if orderID == "" {
					delete(args, "order_id")
				}
				b, _ := json.Marshal(args)
				return mockToolCall(resp, t.Function.Name, string(b), promptTokens), nil
			}
		}
	}
	if lastTool != "" {
		resp.Content = "已根据工具结果完成处理：" + truncate(lastTool, 600)
	} else {
		resp.Content = "MOCK 回复：" + truncate(lastUser, 300)
	}
	resp.FinishReason = "stop"
	resp.Usage.CompletionTokens = len([]rune(resp.Content))/2 + 2
	resp.Usage.TotalTokens = resp.Usage.PromptTokens + resp.Usage.CompletionTokens
	return resp, nil
}

func stripOrderNoise(s string) string {
	if m := orderIDRe.FindStringSubmatch(s); len(m) == 2 {
		return strings.ReplaceAll(s, m[0], "")
	}
	return s
}

func mockToolCall(resp *ChatResponse, name, args string, promptTokens int) *ChatResponse {
	tc := ToolCall{ID: "call_" + hex.EncodeToString(shortHash(name + args))[:10], Type: "function"}
	tc.Function.Name = name
	tc.Function.Arguments = args
	resp.ToolCalls = []ToolCall{tc}
	resp.Content = ""
	resp.FinishReason = "tool_calls"
	resp.Usage.CompletionTokens = 8
	resp.Usage.TotalTokens = promptTokens + 8
	return resp
}

func shortHash(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:8]
}

// mockEmbedding is a deterministic hashed bag-of-character-bigrams embedding.
func mockEmbedding(text string, dim int) []float32 {
	v := make([]float32, dim)
	for g := range gramSet(text) {
		h := sha256.Sum256([]byte(g))
		idx := int(binary.BigEndian.Uint32(h[:4])) % dim
		sign := float32(1)
		if h[4]%2 == 1 {
			sign = -1
		}
		v[idx] += sign
	}
	var norm float64
	for _, x := range v {
		norm += float64(x * x)
	}
	if norm == 0 {
		v[0] = 1
		return v
	}
	norm = math.Sqrt(norm)
	for i := range v {
		v[i] = float32(float64(v[i]) / norm)
	}
	return v
}

// gramSet produces character unigrams + bigrams (works for Chinese without a tokenizer).
func gramSet(s string) map[string]bool {
	rs := []rune(strings.ToLower(strings.TrimSpace(s)))
	out := map[string]bool{}
	for i, r := range rs {
		if r == ' ' || r == '\n' || r == '\t' || r == '\r' {
			continue
		}
		out[string(r)] = true
		if i+1 < len(rs) {
			nr := rs[i+1]
			if nr != ' ' && nr != '\n' && nr != '\t' && nr != '\r' {
				out[string([]rune{r, nr})] = true
			}
		}
	}
	return out
}
