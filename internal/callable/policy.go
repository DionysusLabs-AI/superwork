package callable

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"

	"superwork/internal/store"
)

// TenantPolicy is the execution policy snapshot evaluated by the tool gateway.
type TenantPolicy struct {
	AgentExecEnabled   bool
	SandboxExecPolicy  string // "auto" (sandbox compute runs without human approval) | "approve"
	SandboxBashEnabled bool
	MemberSelfApprove  bool
	MemberConnectorIDs map[string]bool
	WorkbenchModel     string
}

func loadTenantPolicy(ctx context.Context, st *store.Store, tenantID uuid.UUID) TenantPolicy {
	p := TenantPolicy{SandboxExecPolicy: "auto", SandboxBashEnabled: true, MemberConnectorIDs: map[string]bool{}}
	if st == nil {
		return p
	}
	var raw []byte
	if err := st.Pool.QueryRow(ctx, `SELECT COALESCE(features,'{}'::jsonb) FROM tenants WHERE id=$1`, tenantID).Scan(&raw); err != nil {
		return p
	}
	m := map[string]any{}
	_ = json.Unmarshal(raw, &m)
	if v, ok := m["agent_exec_enabled"].(bool); ok {
		p.AgentExecEnabled = v
	}
	if v, ok := m["sandbox_exec_policy"].(string); ok && (v == "auto" || v == "approve") {
		p.SandboxExecPolicy = v
	}
	if v, ok := m["sandbox_bash_enabled"].(bool); ok {
		p.SandboxBashEnabled = v
	}
	if v, ok := m["member_self_approve"].(bool); ok {
		p.MemberSelfApprove = v
	}
	if v, ok := m["workbench_model"].(string); ok {
		p.WorkbenchModel = v
	}
	switch ids := m["member_connector_ids"].(type) {
	case []any:
		for _, it := range ids {
			if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
				p.MemberConnectorIDs[strings.TrimSpace(s)] = true
			}
		}
	case []string:
		for _, s := range ids {
			if strings.TrimSpace(s) != "" {
				p.MemberConnectorIDs[strings.TrimSpace(s)] = true
			}
		}
	}
	return p
}

// isSandboxComputeTool reports builtin tools that only touch the isolated sandbox workspace
// or produce output artifacts. Under sandbox_exec_policy=auto they run without human approval.
func isSandboxComputeTool(name string) bool {
	switch name {
	case "python", "read", "write", "edit", "glob", "grep", "bash", "docgen":
		return true
	}
	return false
}

// isBuilder reports whether the run initiator may configure/publish content (tenant admin or
// space admin/editor). Non-builders (space member/viewer) are subject to connector whitelists.
func (inv *Invoker) isBuilder(rc *RunContext) bool {
	if rc == nil {
		return false
	}
	if rc.TenantRole == "owner" || rc.TenantRole == "admin" {
		return true
	}
	if inv == nil || inv.Svc == nil || inv.Svc.St == nil {
		return true
	}
	var role string
	if err := inv.Svc.St.Pool.QueryRow(rc.Ctx, `SELECT sm.role FROM space_members sm JOIN spaces sp ON sp.id=sm.space_id
		WHERE sm.user_id=$1 AND sp.tenant_id=$2 AND sm.space_id=$3`, rc.UserID, rc.TenantID, rc.SpaceID).Scan(&role); err != nil {
		return false
	}
	return role == "admin" || role == "editor"
}

// WorkspaceKey returns the sandbox workspace key for a run: the session id when present
// (so uploaded files and generated files persist across turns), otherwise the run id.
func WorkspaceKey(rc *RunContext) uuid.UUID {
	if rc == nil {
		return uuid.Nil
	}
	if rc.SessionID != nil && *rc.SessionID != uuid.Nil {
		return *rc.SessionID
	}
	return rc.RunID
}
