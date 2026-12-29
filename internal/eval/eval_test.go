package eval

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestToolSequenceAssertion(t *testing.T) {
	svc := &Service{}
	refs := []string{"builtin://knowledge_search", "builtin://knowledge_search", "workflow://contract.law_search", "workflow://contract.law_search", "builtin://python", "builtin://python"}
	cases := []struct {
		name string
		val  any
		want bool
	}{
		{"order ok", "builtin://knowledge_search,workflow://contract.law_search", true},
		{"subsequence skips extra calls", "builtin://knowledge_search,builtin://python", true},
		{"short names match suffix", "knowledge_search,python", true},
		{"wrong order", "builtin://python,builtin://knowledge_search", false},
		{"missing tool", "builtin://memory_write", false},
		{"array form", []any{"knowledge_search", "contract.law_search"}, true},
	}
	for _, c := range cases {
		ok, msg := svc.evalAssertion(nil, uuid.Nil, map[string]any{"type": "tool_sequence", "value": c.val}, map[string]any{}, "", map[string]any{}, refs, 0)
		if ok != c.want {
			t.Fatalf("%s: got %v (%s), want %v", c.name, ok, msg, c.want)
		}
	}
}

func TestToolSequenceEmptyExpectation(t *testing.T) {
	svc := &Service{}
	ok, msg := svc.evalAssertion(nil, uuid.Nil, map[string]any{"type": "tool_sequence", "value": " , "}, map[string]any{}, "", map[string]any{}, []string{"x"}, 0)
	if ok || !strings.Contains(msg, "缺少期望工具序列") {
		t.Fatalf("expected failure, got ok=%v msg=%q", ok, msg)
	}
}
