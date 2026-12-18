package modelgw

import (
	"testing"
)

func TestMockEmbeddingDeterministicAndSemantic(t *testing.T) {
	a := mockEmbedding("合同审查比对流程", 1024)
	b := mockEmbedding("合同审查比对流程", 1024)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("embedding not deterministic at %d", i)
		}
	}
	c := mockEmbedding("合同审查条款风险", 1024)
	d := mockEmbedding("今天天气很好适合郊游", 1024)
	simAC := cosine(a, c)
	simAD := cosine(a, d)
	if simAC <= simAD {
		t.Fatalf("expected related texts closer: %f <= %f", simAC, simAD)
	}
}

func cosine(a, b []float32) float64 {
	var s float64
	for i := range a {
		s += float64(a[i] * b[i])
	}
	return s
}

func TestMockChatToolSequence(t *testing.T) {
	p := &Provider{Kind: "mock", Model: "mock-chat"}
	tools := []ToolDef{
		toolDef("tool__erp_query", "查询订单"),
		toolDef("tool__erp_create_ticket", "创建工单"),
	}
	req := ChatRequest{Messages: []Message{{Role: "user", Content: "查询订单 SO-1001 并创建工单"}}, Tools: tools}
	resp, err := mockChat(p, req)
	if err != nil || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Function.Name != "tool__erp_query" {
		t.Fatalf("expected query tool call, got %+v err %v", resp, err)
	}
	req.Messages = append(req.Messages,
		Message{Role: "assistant", ToolCalls: resp.ToolCalls},
		Message{Role: "tool", Name: "tool__erp_query", ToolCallID: resp.ToolCalls[0].ID, Content: `{"order_id":"SO-1001","status":"已发货"}`},
	)
	resp2, _ := mockChat(p, req)
	if len(resp2.ToolCalls) != 1 || resp2.ToolCalls[0].Function.Name != "tool__erp_create_ticket" {
		t.Fatalf("expected ticket tool call, got %+v", resp2.ToolCalls)
	}
	req.Messages = append(req.Messages,
		Message{Role: "assistant", ToolCalls: resp2.ToolCalls},
		Message{Role: "tool", Name: "tool__erp_create_ticket", ToolCallID: resp2.ToolCalls[0].ID, Content: `{"ticket_id":"TK-1"}`},
	)
	resp3, _ := mockChat(p, req)
	if len(resp3.ToolCalls) != 0 || resp3.Content == "" {
		t.Fatalf("expected final answer, got %+v", resp3)
	}
}

func toolDef(name, desc string) ToolDef {
	var d ToolDef
	d.Type = "function"
	d.Function.Name = name
	d.Function.Description = desc
	d.Function.Parameters = map[string]any{"type": "object"}
	return d
}
