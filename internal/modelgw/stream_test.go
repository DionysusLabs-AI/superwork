package modelgw

import (
	"strings"
	"testing"
)

func TestConsumeChatStreamReassemblesContentAndToolCalls(t *testing.T) {
	stream := strings.Join([]string{
		`data: {"model":"m1","choices":[{"delta":{"role":"assistant","content":"你好"}}]}`,
		``,
		`data: {"model":"m1","choices":[{"delta":{"content":"，世界"}}]}`,
		``,
		`data: {"model":"m1","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"builtin__read","arguments":"{\"path\":"}}]}}]}`,
		``,
		`data: {"model":"m1","choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"a.txt\"}"}}]}}]}`,
		``,
		`data: {"model":"m1","choices":[{"delta":{"tool_calls":[{"index":1,"id":"call_b","type":"function","function":{"name":"builtin__grep","arguments":"{\"pattern\":\"x\"}"}}]}}]}`,
		``,
		`data: {"model":"m1","choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		``,
		`data: {"model":"m1","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")
	var deltas []string
	out, err := (&Service{}).consumeChatStream(&Provider{Model: "fallback"}, strings.NewReader(stream), func(d string) {
		deltas = append(deltas, d)
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Content != "你好，世界" {
		t.Fatalf("content = %q", out.Content)
	}
	if strings.Join(deltas, "") != out.Content || len(deltas) != 2 {
		t.Fatalf("deltas = %v", deltas)
	}
	if len(out.ToolCalls) != 2 {
		t.Fatalf("tool calls = %d", len(out.ToolCalls))
	}
	if out.ToolCalls[0].ID != "call_a" || out.ToolCalls[0].Function.Name != "builtin__read" || out.ToolCalls[0].Function.Arguments != `{"path":"a.txt"}` {
		t.Fatalf("tool call 0 = %+v", out.ToolCalls[0])
	}
	if out.ToolCalls[1].Function.Name != "builtin__grep" || out.ToolCalls[1].Function.Arguments != `{"pattern":"x"}` {
		t.Fatalf("tool call 1 = %+v", out.ToolCalls[1])
	}
	if out.Model != "m1" || out.Usage.TotalTokens != 15 || out.FinishReason != "tool_calls" {
		t.Fatalf("model/usage/finish = %q %+v %q", out.Model, out.Usage, out.FinishReason)
	}
}
