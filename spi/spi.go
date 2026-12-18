// Package spi defines the six extension points of SuperWork v1.
// Packs and customer integrations extend the platform exclusively through these
// interfaces (or through Pack manifests); the kernel never forks per customer.
package spi

import (
	"context"
	"io"
)

// Chunk is the unit exchanged with retrievers and parsers.
type Chunk struct {
	Text      string    `json:"text"`
	PageFrom  int       `json:"page_from"`
	PageTo    int       `json:"page_to"`
	BBox      []float64 `json:"bbox,omitempty"`
	Section   string    `json:"section_path,omitempty"`
	SourceURL string    `json:"source_url,omitempty"`
	Score     float64   `json:"score,omitempty"`
}

// 1) CallableType extends callable:// kinds beyond agent/workflow/tool/skill.
type CallableType interface {
	Kind() string
	Invoke(ctx context.Context, args map[string]any, opts map[string]any) (map[string]any, error)
}

// 2) ToolProvider registers external tools (OpenAPI 3 / MCP / proprietary protocol).
// Declarations must state authz relation, effect (read/compute/write), approval and limits.
type ToolProvider interface {
	Name() string
	Declare(ctx context.Context) ([]ToolDecl, error)
	Execute(ctx context.Context, tool string, args map[string]any) (map[string]any, error)
}

type ToolDecl struct {
	Key          string         `json:"key"`
	Description  string         `json:"description"`
	InputSchema  map[string]any `json:"input_schema"`
	OutputSchema map[string]any `json:"output_schema"`
	Effect       string         `json:"effect"`   // read | compute | write
	Approval     string         `json:"approval"` // none | risk_based | always
	Limits       map[string]any `json:"limits"`
}

// 3) NodeType adds workflow node types (input/output schema, idempotent execute).
type NodeType interface {
	Type() string
	Execute(ctx context.Context, config map[string]any, in map[string]any) (map[string]any, error)
}

// 4) ParserProvider registers document parsers by MIME type in docengine.
type ParserProvider interface {
	MIMETypes() []string
	Parse(ctx context.Context, filename string, r io.Reader) (*ParsedDoc, error)
}

type ParsedDoc struct {
	Markdown string         `json:"markdown"`
	Pages    []ParsedPage   `json:"pages"`
	Tables   []ParsedTable  `json:"tables,omitempty"`
	Meta     map[string]any `json:"meta,omitempty"`
}

type ParsedPage struct {
	Page   int           `json:"page"`
	Text   string        `json:"text"`
	Blocks []ParsedBlock `json:"blocks"`
}

type ParsedBlock struct {
	Text string    `json:"text"`
	BBox []float64 `json:"bbox"`
}

type ParsedTable struct {
	Page     int    `json:"page"`
	Markdown string `json:"markdown"`
}

// 5) RetrieverProvider replaces/extends hybrid retrieval. ACL filtering is mandatory.
type RetrieverProvider interface {
	Name() string
	Retrieve(ctx context.Context, query string, aclFilter map[string]any, k int) ([]Chunk, error)
}

// 6) Renderer renders report templates; PageProvider contributes schema-driven portal pages.
type Renderer interface {
	Name() string
	Formats() []string
	Render(ctx context.Context, format string, payload map[string]any) ([]byte, string, error)
}

type PageProvider interface {
	Key() string
	Schema() map[string]any
}
