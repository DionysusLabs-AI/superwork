package callable

import "testing"

func TestMergeBudgetOnlyLowers(t *testing.T) {
	def := DefaultBudget()
	got := MergeBudget(def, Budget{MaxSteps: 99, MaxTokens: 500, MaxDepth: 1, MaxToolCalls: 0})
	if got.MaxSteps != def.MaxSteps {
		t.Fatalf("max_steps must not be raised: %d", got.MaxSteps)
	}
	if got.MaxTokens != 500 || got.MaxDepth != 1 {
		t.Fatalf("overrides not applied: %+v", got)
	}
	if got.MaxToolCalls != def.MaxToolCalls {
		t.Fatalf("zero override must keep default")
	}
}

func TestHostAllowed(t *testing.T) {
	allow := []string{"host.docker.internal", ".corp.local", "*.internal"}
	cases := map[string]bool{
		"http://host.docker.internal:9100/orders": true,
		"https://erp.corp.local/api":              true,
		"http://svc.internal:8080":                true,
		"https://evil.example.com/x":              false,
		"http://169.254.169.254/latest/meta-data": false,
	}
	for u, want := range cases {
		if got := HostAllowed(u, allow); got != want {
			t.Errorf("HostAllowed(%s)=%v want %v", u, got, want)
		}
	}
	if HostAllowed("http://anything", nil) {
		t.Errorf("empty allowlist must deny all")
	}
}

func TestApprovalPolicy(t *testing.T) {
	if !approvalRequired("write", "none") {
		t.Errorf("write must require approval even if policy says none")
	}
	if !approvalRequired("write", "never") {
		t.Errorf("write must require approval even if policy says never")
	}
	if !approvalRequired("read", "always") {
		t.Errorf("always must require approval")
	}
	if approvalRequired("read", "none") {
		t.Errorf("read/none should not require approval")
	}
}

func TestSubstituteAndResolve(t *testing.T) {
	ctx := map[string]any{"start": map[string]any{"query": "你好"}, "n1": map[string]any{"count": float64(3)}}
	if got := substitute("问题: {{start.query}}, 数量={{n1.count}}", ctx); got != "问题: 你好, 数量=3" {
		t.Fatalf("unexpected: %s", got)
	}
	v := resolveDeep(map[string]any{"a": "{{n1.count}}", "b": []any{"x-{{start.query}}"}}, ctx).(map[string]any)
	if v["a"] != float64(3) {
		t.Fatalf("full placeholder must keep type, got %#v", v["a"])
	}
	if v["b"].([]any)[0] != "x-你好" {
		t.Fatalf("nested template failed: %#v", v["b"])
	}
}

func TestCircuitBreaker(t *testing.T) {
	b := NewBreaker()
	for i := 0; i < 5; i++ {
		b.Record("tool://x", false)
	}
	if !b.Open("tool://x") {
		t.Fatalf("breaker should open after 5 failures")
	}
	b.Record("tool://y", true)
	if b.Open("tool://y") {
		t.Fatalf("healthy tool must stay closed")
	}
}
