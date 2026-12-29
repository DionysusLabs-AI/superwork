package agent

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"superwork/internal/callable"
	"superwork/internal/modelgw"
)

func TestEstimateTokensWeights(t *testing.T) {
	zh := estimateTokens([]modelgw.Message{{Role: "user", Content: "这是一段中文测试内容"}})
	en := estimateTokens([]modelgw.Message{{Role: "user", Content: strings.Repeat("a", 12)}})
	if zh <= 8 {
		t.Fatalf("expected zh tokens > overhead, got %d", zh)
	}
	if en >= zh {
		t.Fatalf("expected ascii to weigh less than cjk: en=%d zh=%d", en, zh)
	}
}

func TestTruncateToolOutput(t *testing.T) {
	short := []byte(`{"ok":true}`)
	if got := truncateToolOutput(short, 6000); got != string(short) {
		t.Fatalf("short output should be untouched")
	}
	long := []byte(strings.Repeat("数", 20000))
	got := truncateToolOutput(long, 6000)
	if !strings.Contains(got, "工具输出过长已截断") {
		t.Fatalf("expected truncation marker")
	}
	if n := len([]rune(got)); n > 7000 {
		t.Fatalf("truncated output too long: %d runes", n)
	}
}

func TestCompressKeepsHeadTailAndDropsOrphanTool(t *testing.T) {
	svc := &Service{}
	msgs := []modelgw.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "任务目标"},
	}
	for i := 0; i < 12; i++ {
		msgs = append(msgs,
			modelgw.Message{Role: "assistant", Content: strings.Repeat("思路", 400)},
			modelgw.Message{Role: "tool", ToolCallID: "t", Name: "builtin__bash", Content: strings.Repeat("输出", 500)},
		)
	}
	msgs = append(msgs, modelgw.Message{Role: "assistant", Content: "最终结论"})
	rc := &callable.RunContext{}
	out := svc.compress(rc, msgs, map[string]any{"ctx_tokens": 2000})
	if len(out) >= len(msgs) {
		t.Fatalf("expected compression, got %d messages", len(out))
	}
	if out[0].Role != "system" || out[1].Content != "任务目标" {
		t.Fatalf("head must preserve system and first user message")
	}
	if out[2].Role != "system" || !strings.HasPrefix(stringVal(out[2].Content), summaryMarker) {
		t.Fatalf("expected summary marker at index 2, got %v", out[2])
	}
	if out[3].Role == "tool" {
		t.Fatalf("tail must not start with an orphan tool message")
	}
	if out[len(out)-1].Content != "最终结论" {
		t.Fatalf("tail must keep the most recent message")
	}
}

func TestDatasetIDsParsesMixedShapes(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	ids := datasetIDs([]any{a.String(), "not-a-uuid", b.String(), a.String()})
	if len(ids) != 2 || ids[0] != a || ids[1] != b {
		t.Fatalf("unexpected dataset ids: %v", ids)
	}
	if ids2 := datasetIDs(a.String() + "," + b.String()); len(ids2) != 2 {
		t.Fatalf("comma string should parse, got %v", ids2)
	}
}
