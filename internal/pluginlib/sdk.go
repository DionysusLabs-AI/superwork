package pluginlib

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// SDK is the plugin's typed client for kernel capabilities: LLM, document
// parsing/rendering, object storage, page images and audit.
type SDK struct {
	BaseURL   string
	PluginKey string
	Token     string
	HC        *http.Client
}

func NewSDK(baseURL, pluginKey, token string) *SDK {
	return &SDK{
		BaseURL:   strings.TrimRight(baseURL, "/"),
		PluginKey: pluginKey,
		Token:     token,
		HC:        &http.Client{Timeout: 10 * time.Minute},
	}
}

func (s *SDK) do(ctx context.Context, method, path string, body io.Reader, contentType string) (*http.Response, error) {
	pc := ContextFrom(ctx)
	if pc == nil || pc.RawToken == "" {
		return nil, fmt.Errorf("缺少用户上下文，无法调用内核 SDK")
	}
	req, err := http.NewRequestWithContext(ctx, method, s.BaseURL+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Plugin-Key", s.PluginKey)
	req.Header.Set("X-Plugin-Token", s.Token)
	req.Header.Set("X-SuperWork-Context", pc.RawToken)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return s.HC.Do(req)
}

func decodeSDKError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &e) == nil && e.Error.Message != "" {
		return fmt.Errorf("%s", e.Error.Message)
	}
	msg := strings.TrimSpace(string(raw))
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return fmt.Errorf("kernel sdk status %d: %s", resp.StatusCode, msg)
}

// ---------- LLM ----------

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ChatOptions struct {
	MaxTokens   int     `json:"max_tokens,omitempty"`
	Temperature float64 `json:"temperature,omitempty"`
	JSONMode    bool    `json:"json_mode,omitempty"`
	Model       string  `json:"model,omitempty"`
}

type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// Chat calls the tenant's default (or named) chat model through the kernel model gateway.
func (s *SDK) Chat(ctx context.Context, msgs []ChatMessage, opt ChatOptions) (string, Usage, error) {
	body, _ := json.Marshal(map[string]any{
		"messages": msgs, "max_tokens": opt.MaxTokens, "temperature": opt.Temperature, "json_mode": opt.JSONMode, "model": opt.Model,
	})
	resp, err := s.do(ctx, http.MethodPost, "/llm/chat", bytes.NewReader(body), "application/json")
	if err != nil {
		return "", Usage{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", Usage{}, decodeSDKError(resp)
	}
	var out struct {
		Content string `json:"content"`
		Usage   Usage  `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", Usage{}, err
	}
	return out.Content, out.Usage, nil
}

// ---------- Documents ----------

type ParsedBlock struct {
	Text string    `json:"text"`
	BBox []float64 `json:"bbox,omitempty"`
}

type ParsedPage struct {
	Page   int           `json:"page"`
	Width  float64       `json:"width"`
	Height float64       `json:"height"`
	Text   string        `json:"text"`
	Blocks []ParsedBlock `json:"blocks"`
}

type ParsedDoc struct {
	Text      string         `json:"text"`
	Markdown  string         `json:"markdown"`
	Pages     []ParsedPage   `json:"pages"`
	PageCount int            `json:"page_count"`
	Meta      map[string]any `json:"meta,omitempty"`
}

// ParseDocument sends a file to the kernel docengine (parse + optional OCR) and
// returns layout-aware pages with bboxes plus plain text for anchoring.
func (s *SDK) ParseDocument(ctx context.Context, filename string, data []byte) (*ParsedDoc, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(data); err != nil {
		return nil, err
	}
	_ = mw.Close()
	resp, err := s.do(ctx, http.MethodPost, "/docs/parse", &buf, mw.FormDataContentType())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, decodeSDKError(resp)
	}
	var out ParsedDoc
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if out.Pages == nil {
		out.Pages = []ParsedPage{}
	}
	if out.PageCount == 0 {
		out.PageCount = len(out.Pages)
	}
	return &out, nil
}

// PageImage renders one page of a stored PDF to PNG through docengine.
func (s *SDK) PageImage(ctx context.Context, storageKey string, page int, scale float64) ([]byte, error) {
	if scale <= 0 {
		scale = 1.6
	}
	body, _ := json.Marshal(map[string]any{"storage_key": storageKey, "page": page, "scale": scale})
	resp, err := s.do(ctx, http.MethodPost, "/docs/page-image", bytes.NewReader(body), "application/json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, decodeSDKError(resp)
	}
	return io.ReadAll(resp.Body)
}

// ---------- Object storage ----------

func (s *SDK) PutObject(ctx context.Context, key string, data []byte, contentType string) error {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	resp, err := s.do(ctx, http.MethodPut, "/storage/"+strings.TrimLeft(key, "/"), bytes.NewReader(data), contentType)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return decodeSDKError(resp)
	}
	return nil
}

func (s *SDK) GetObject(ctx context.Context, key string) ([]byte, error) {
	resp, err := s.do(ctx, http.MethodGet, "/storage/"+strings.TrimLeft(key, "/"), nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, decodeSDKError(resp)
	}
	return io.ReadAll(resp.Body)
}

// ---------- Reports ----------

// Render asks docengine to render a template-driven document (docx/xlsx/pptx).
// payload follows the docengine /render schema: format,title,subtitle,date,content,sections,tables.
func (s *SDK) Render(ctx context.Context, payload map[string]any) ([]byte, string, error) {
	body, _ := json.Marshal(payload)
	resp, err := s.do(ctx, http.MethodPost, "/reports/render", bytes.NewReader(body), "application/json")
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, "", decodeSDKError(resp)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", err
	}
	return raw, resp.Header.Get("Content-Type"), nil
}

// ---------- Audit ----------

func (s *SDK) Audit(ctx context.Context, action, resource, resourceID string, meta map[string]any) {
	body, _ := json.Marshal(map[string]any{"action": action, "resource": resource, "resource_id": resourceID, "meta": meta})
	resp, err := s.do(ctx, http.MethodPost, "/audit", bytes.NewReader(body), "application/json")
	if err == nil && resp != nil {
		_ = resp.Body.Close()
	}
}
