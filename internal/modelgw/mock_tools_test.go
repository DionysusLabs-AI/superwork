package modelgw

import "testing"

func TestMockParallelToolCalls(t *testing.T) {
	p := &Provider{Kind: "mock", Model: "mock-chat"}
	var tools []ToolDef
	for _, n := range []string{"agent__a", "agent__b"} {
		var d ToolDef
		d.Type = "function"
		d.Function.Name = n
		tools = append(tools, d)
	}
	req := ChatRequest{
		Messages: []Message{{Role: "user", Content: `MOCK_TOOLS:agent__a|{"x":1};agent__b|{"x":2}`}},
		Tools:    tools,
	}
	resp, err := mockChat(p, req)
	if err != nil {
		t.Fatalf("mockChat: %v", err)
	}
	if len(resp.ToolCalls) != 2 {
		t.Fatalf("expected 2 tool calls, got %d", len(resp.ToolCalls))
	}
	if resp.ToolCalls[0].Function.Name != "agent__a" || resp.ToolCalls[0].Function.Arguments != `{"x":1}` {
		t.Fatalf("unexpected first call: %+v", resp.ToolCalls[0])
	}
	if resp.ToolCalls[1].Function.Name != "agent__b" || resp.ToolCalls[1].Function.Arguments != `{"x":2}` {
		t.Fatalf("unexpected second call: %+v", resp.ToolCalls[1])
	}
	if resp.ToolCalls[0].ID == resp.ToolCalls[1].ID {
		t.Fatalf("tool call ids must differ")
	}
}

func TestMockSingleToolCallStillWorks(t *testing.T) {
	p := &Provider{Kind: "mock", Model: "mock-chat"}
	var d ToolDef
	d.Type = "function"
	d.Function.Name = "tool__query"
	req := ChatRequest{
		Messages: []Message{{Role: "user", Content: `MOCK_TOOL:tool__query|{"order_id":"SO-1"}`}},
		Tools:    []ToolDef{d},
	}
	resp, err := mockChat(p, req)
	if err != nil {
		t.Fatalf("mockChat: %v", err)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Function.Name != "tool__query" {
		t.Fatalf("unexpected tool calls: %+v", resp.ToolCalls)
	}
}
