package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"superwork/internal/apperr"
)

func TestSandboxTools(t *testing.T) {
	root := t.TempDir()
	s := New(root, true)
	s.BashTimeout = 3 * time.Second
	tenant, app := uuid.New(), uuid.New()
	ctx := context.Background()

	out, err := s.Execute(ctx, tenant, &app, uuid.New(), "write", map[string]any{"path": "notes/a.txt", "content": "hello claw\n第二条 风险"})
	if err != nil || out["written"] != true {
		t.Fatalf("write failed: %v %v", out, err)
	}
	out, err = s.Execute(ctx, tenant, &app, uuid.New(), "read", map[string]any{"path": "notes/a.txt"})
	if err != nil || !strings.Contains(out["content"].(string), "hello claw") {
		t.Fatalf("read failed (same app scope should share workspace): %v %v", out, err)
	}
	out, err = s.Execute(ctx, tenant, &app, uuid.New(), "edit", map[string]any{"path": "notes/a.txt", "old_string": "hello", "new_string": "hi"})
	if err != nil || out["replacements"].(int) != 1 {
		t.Fatalf("edit failed: %v %v", out, err)
	}
	out, err = s.Execute(ctx, tenant, &app, uuid.New(), "glob", map[string]any{"pattern": "**/*.txt"})
	if err != nil || out["count"].(int) != 1 {
		t.Fatalf("glob failed: %v %v", out, err)
	}
	out, err = s.Execute(ctx, tenant, &app, uuid.New(), "grep", map[string]any{"pattern": "风险"})
	if err != nil || out["count"].(int) != 1 {
		t.Fatalf("grep failed: %v %v", out, err)
	}
}

func TestSandboxPathTraversalDenied(t *testing.T) {
	root := t.TempDir()
	s := New(root, true)
	tenant := uuid.New()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outside, []byte("top secret"), 0o644)

	for _, p := range []string{"../secret.txt", "../../etc/passwd", "/etc/passwd", "a/../../secret.txt"} {
		if _, err := s.Execute(context.Background(), tenant, nil, uuid.New(), "read", map[string]any{"path": p}); err == nil {
			t.Errorf("expected traversal rejection for %s", p)
		}
	}
	// symlink escape: create link inside workspace pointing outside
	ws, _ := s.Workspace(tenant, nil, uuid.New())
	ws2, _ := s.Workspace(tenant, nil, uuid.New())
	_ = ws2
	_ = os.Symlink(outside, filepath.Join(ws, "link.txt"))
	if _, err := s.Execute(context.Background(), tenant, nil, uuid.New(), "read", map[string]any{"path": "link.txt"}); err == nil {
		t.Errorf("expected symlink escape rejection")
	}
}

func TestSandboxBashGovernance(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	tenant := uuid.New()
	// disabled bash
	off := New(root, false)
	if _, err := off.Execute(ctx, tenant, nil, uuid.New(), "bash", map[string]any{"command": "echo hi"}); err == nil {
		t.Fatalf("bash must be disabled when EnableBash=false")
	} else if ae, ok := err.(*apperr.E); !ok || ae.Code != apperr.CodeSandboxDisabled {
		t.Fatalf("expected E_SANDBOX_DISABLED, got %v", err)
	}
	on := New(root, true)
	out, err := on.Execute(ctx, tenant, nil, uuid.New(), "bash", map[string]any{"command": "echo sandbox-ok > out.txt && cat out.txt"})
	if err != nil || !strings.Contains(out["stdout"].(string), "sandbox-ok") {
		t.Fatalf("bash failed: %v %v", out, err)
	}
	// network builtin tools are disabled offline
	for _, tool := range []string{"web_search", "web_fetch"} {
		if _, err := on.Execute(ctx, tenant, nil, uuid.New(), tool, map[string]any{"query": "x"}); err == nil {
			t.Errorf("%s must be disabled offline", tool)
		}
	}
	// timeout kills long command
	on.BashTimeout = 300 * time.Millisecond
	out, err = on.Execute(ctx, tenant, nil, uuid.New(), "bash", map[string]any{"command": "sleep 3"})
	if err != nil {
		t.Fatalf("expected timeout result not error: %v", err)
	}
	if out["exit_code"].(int) != 124 {
		t.Fatalf("expected timeout exit_code 124, got %v", out)
	}
}
