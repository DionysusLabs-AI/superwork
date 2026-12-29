package run

import (
	"fmt"
	"strings"
	"testing"
)

func TestMergeAppAgentSpec(t *testing.T) {
	spec := map[string]any{
		"instruction":       "你是助手",
		"allowed_callables": []any{"workflow://law.search"},
		"sub_agents":        []any{"agent://a1"},
		"skills":            []any{"skill://s1"},
		"max_steps":         float64(8),
	}
	appCfg := map[string]any{
		"tools":          []any{"tool://t1", "workflow://law.search"},
		"skills":         []any{"skill://s2"},
		"sub_agents":     []any{"agent://a2"},
		"memory_stores":  []any{"11111111-1111-1111-1111-111111111111"},
		"knowledge":      []any{"22222222-2222-2222-2222-222222222222"},
		"prompt":         "回答要简洁",
		"model":          "siliconflow-chat",
		"builtin_tools":  []any{"builtin://python"},
	}
	out := mergeAppAgentSpec(appCfg, spec)
	tools := refListTest(out["allowed_callables"])
	if len(tools) != 2 || tools[0] != "workflow://law.search" || tools[1] != "tool://t1" {
		t.Fatalf("merged tools = %v", tools)
	}
	if _, ok := out["tools"]; ok {
		t.Fatalf("legacy tools key should be folded into allowed_callables")
	}
	if got := refListTest(out["skills"]); len(got) != 2 {
		t.Fatalf("merged skills = %v", got)
	}
	if got := refListTest(out["sub_agents"]); len(got) != 2 {
		t.Fatalf("merged sub_agents = %v", got)
	}
	if got := refListTest(out["memory_stores"]); len(got) != 1 {
		t.Fatalf("merged memory_stores = %v", got)
	}
	if got := refListTest(out["knowledge"]); len(got) != 1 {
		t.Fatalf("merged knowledge = %v", got)
	}
	if out["model"] != "siliconflow-chat" {
		t.Fatalf("model override = %v", out["model"])
	}
	if ins, _ := out["instruction"].(string); !strings.Contains(ins, "你是助手") || !strings.Contains(ins, "应用级补充指令") || !strings.Contains(ins, "回答要简洁") {
		t.Fatalf("instruction = %q", ins)
	}
	if spec["allowed_callables"] == nil || len(refListTest(spec["allowed_callables"])) != 1 || len(spec) != 5 {
		t.Fatalf("original spec must not be mutated")
	}
	if out["max_steps"] != float64(8) {
		t.Fatalf("other spec fields must be preserved")
	}
}

func TestMergeAppAgentSpecCapsSubAgents(t *testing.T) {
	specSubs := make([]any, 0, 15)
	appSubs := make([]any, 0, 10)
	for i := 0; i < 15; i++ {
		specSubs = append(specSubs, fmt.Sprintf("agent://s%d", i))
	}
	for i := 0; i < 10; i++ {
		appSubs = append(appSubs, fmt.Sprintf("agent://t%d", i))
	}
	out := mergeAppAgentSpec(map[string]any{"sub_agents": appSubs}, map[string]any{"sub_agents": specSubs})
	if got := refListTest(out["sub_agents"]); len(got) != 20 {
		t.Fatalf("sub_agents should cap at 20, got %d", len(got))
	}
}

func TestMergeAppAgentSpecEmptyConfig(t *testing.T) {
	spec := map[string]any{"instruction": "x"}
	out := mergeAppAgentSpec(nil, spec)
	if out["instruction"] != "x" {
		t.Fatalf("unexpected merge: %v", out)
	}
}

func refListTest(v any) []string {
	arr, _ := v.([]any)
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		if s, ok := it.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
