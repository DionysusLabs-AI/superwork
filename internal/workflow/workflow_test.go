package workflow

import "testing"

func TestTopoSortDetectsCycle(t *testing.T) {
	nodes := []node{{ID: "a"}, {ID: "b"}}
	edges := []edge{{Source: "a", Target: "b"}, {Source: "b", Target: "a"}}
	if _, err := topoSort(nodes, edges); err == nil {
		t.Fatalf("expected cycle error")
	}
	order, err := topoSort(nodes, []edge{{Source: "a", Target: "b"}})
	if err != nil || len(order) != 2 || order[0] != "a" {
		t.Fatalf("unexpected order %v err %v", order, err)
	}
}

func TestEvalCondition(t *testing.T) {
	ctx := map[string]any{"intent": "refund", "amount": float64(12000), "text": "合同包含违约金条款"}
	cases := []struct {
		expr string
		want bool
	}{
		{`{{intent}} == "refund"`, true},
		{`{{intent}} != "refund"`, false},
		{`{{amount}} > 10000 && {{intent}} == "refund"`, true},
		{`{{amount}} >= 20000 || {{intent}} == "refund"`, true},
		{`{{text}} contains "违约金"`, true},
		{`{{amount}} < 100`, false},
	}
	for _, c := range cases {
		got, err := evalCondition(c.expr, ctx)
		if err != nil || got != c.want {
			t.Errorf("%s => %v, %v (want %v)", c.expr, got, err, c.want)
		}
	}
}

func TestEvalArithmetic(t *testing.T) {
	v, err := evalArithmetic("(3+5)*2/4-1")
	if err != nil || v != 3 {
		t.Fatalf("got %v err %v", v, err)
	}
	if _, err := evalArithmetic("1/(2-2)"); err == nil {
		t.Fatalf("expected division by zero")
	}
}

func TestResolveAny(t *testing.T) {
	ctx := map[string]any{"start": map[string]any{"query": "合同"}, "llm1": map[string]any{"text": "要点"}}
	if got := resolveAny("{{llm1.text}}", ctx); got != "要点" {
		t.Fatalf("got %v", got)
	}
	out := resolveAny(map[string]any{"q": "{{start.query}}-{{llm1.text}}"}, ctx).(map[string]any)
	if out["q"] != "合同-要点" {
		t.Fatalf("got %v", out)
	}
}
