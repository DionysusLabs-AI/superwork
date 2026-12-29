package capability

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/google/uuid"

	"superwork/internal/store"
)

// Features are tenant-level switches for optional/professional capabilities.
// Missing keys use safe defaults: code/claw/agent-exec off, multi-agent on,
// sandbox exec policy auto, member sandbox bash on.
type Features struct {
	CodeEnabled        bool     `json:"code_enabled"`
	ClawEnabled        bool     `json:"claw_enabled"`
	MultiAgentEnabled  bool     `json:"multi_agent_enabled"`
	AgentExecEnabled   bool     `json:"agent_exec_enabled"`
	SandboxBashEnabled bool     `json:"sandbox_bash_enabled"`
	SandboxExecPolicy  string   `json:"sandbox_exec_policy"`
	MemberSelfApprove  bool     `json:"member_self_approve"`
	WorkbenchModel     string   `json:"workbench_model"`
	MemberConnectorIDs []string `json:"member_connector_ids"`
}

// Caps is the resolved capability view for one user in one tenant. Frontend uses it
// only for progressive disclosure; backend enforcement uses Code/Claw/MultiAgent/Admin.
type Caps struct {
	Builder           bool     `json:"builder"`
	ProModeAllowed    bool     `json:"pro_mode_allowed"`
	ProMode           bool     `json:"pro_mode"`
	Admin             bool     `json:"admin"`
	Code              bool     `json:"code"`
	Claw              bool     `json:"claw"`
	MultiAgent        bool     `json:"multi_agent"`
	AgentExec         bool     `json:"agent_exec"`
	SandboxPolicy     string   `json:"sandbox_exec_policy"`
	SandboxConfigured bool     `json:"sandbox_configured"`
	Features          Features `json:"features"`
}

type Service struct {
	st                *store.Store
	sandboxConfigured bool
}

func New(st *store.Store, sandboxConfigured bool) *Service {
	return &Service{st: st, sandboxConfigured: sandboxConfigured}
}

func (s *Service) SandboxConfigured() bool { return s.sandboxConfigured }

func parseFeatures(raw []byte) Features {
	f := Features{MultiAgentEnabled: true, SandboxBashEnabled: true, SandboxExecPolicy: "auto"}
	m := map[string]any{}
	_ = jsonUnmarshal(raw, &m)
	if v, ok := m["code_enabled"].(bool); ok {
		f.CodeEnabled = v
	}
	if v, ok := m["claw_enabled"].(bool); ok {
		f.ClawEnabled = v
	}
	if v, ok := m["multi_agent_enabled"].(bool); ok {
		f.MultiAgentEnabled = v
	}
	if v, ok := m["agent_exec_enabled"].(bool); ok {
		f.AgentExecEnabled = v
	}
	if v, ok := m["sandbox_bash_enabled"].(bool); ok {
		f.SandboxBashEnabled = v
	}
	if v, ok := m["sandbox_exec_policy"].(string); ok && (v == "auto" || v == "approve") {
		f.SandboxExecPolicy = v
	}
	if v, ok := m["member_self_approve"].(bool); ok {
		f.MemberSelfApprove = v
	}
	if v, ok := m["workbench_model"].(string); ok {
		f.WorkbenchModel = v
	}
	switch ids := m["member_connector_ids"].(type) {
	case []any:
		for _, it := range ids {
			if str, ok := it.(string); ok && strings.TrimSpace(str) != "" {
				f.MemberConnectorIDs = append(f.MemberConnectorIDs, strings.TrimSpace(str))
			}
		}
	case []string:
		f.MemberConnectorIDs = append(f.MemberConnectorIDs, ids...)
	}
	return f
}

// Resolve computes capabilities from memberships, space roles, tenant features and user settings.
func (s *Service) Resolve(ctx context.Context, userID, tenantID uuid.UUID) (*Caps, error) {
	c := &Caps{SandboxConfigured: s.sandboxConfigured, Features: Features{MultiAgentEnabled: true}}
	var role string
	var featRaw []byte
	err := s.st.Pool.QueryRow(ctx, `SELECT m.role, COALESCE(t.features,'{}'::jsonb)
		FROM memberships m JOIN tenants t ON t.id=m.tenant_id
		WHERE m.user_id=$1 AND m.tenant_id=$2 AND m.status='active'`, userID, tenantID).Scan(&role, &featRaw)
	if err != nil {
		return nil, err
	}
	c.Features = parseFeatures(featRaw)
	c.Admin = role == "owner" || role == "admin"
	builder := c.Admin
	rows, rerr := s.st.Pool.Query(ctx, `SELECT sm.role FROM space_members sm JOIN spaces sp ON sp.id=sm.space_id
		WHERE sm.user_id=$1 AND sp.tenant_id=$2`, userID, tenantID)
	if rerr == nil {
		for rows.Next() {
			var sr string
			if rows.Scan(&sr) == nil && (sr == "admin" || sr == "editor") {
				builder = true
			}
		}
		rows.Close()
	}
	c.Builder = builder
	c.ProModeAllowed = builder
	sandbox := s.sandboxConfigured
	// Code execution is available to builders, and to ordinary members when the tenant
	// explicitly enables member execution (agent_exec_enabled). Claw stays builder-only.
	c.Code = sandbox && c.Features.CodeEnabled && (builder || c.Features.AgentExecEnabled)
	c.Claw = builder && sandbox && c.Features.CodeEnabled && c.Features.ClawEnabled
	c.MultiAgent = c.Features.MultiAgentEnabled
	c.AgentExec = c.Features.AgentExecEnabled
	c.SandboxPolicy = c.Features.SandboxExecPolicy

	var settingsRaw []byte
	if uerr := s.st.Pool.QueryRow(ctx, `SELECT COALESCE(settings,'{}'::jsonb) FROM users WHERE id=$1`, userID).Scan(&settingsRaw); uerr == nil {
		sm := map[string]any{}
		_ = jsonUnmarshal(settingsRaw, &sm)
		if b, ok := sm["pro_mode"].(bool); ok {
			c.ProMode = b
		}
	}
	return c, nil
}

// LoadFeatures returns effective features for a tenant (standalone helper for validation).
func LoadFeatures(ctx context.Context, st *store.Store, tenantID uuid.UUID) (Features, error) {
	var raw []byte
	err := st.Pool.QueryRow(ctx, `SELECT COALESCE(features,'{}'::jsonb) FROM tenants WHERE id=$1`, tenantID).Scan(&raw)
	if err != nil {
		return Features{MultiAgentEnabled: true}, err
	}
	return parseFeatures(raw), nil
}

// TenantFeatures returns effective features for a tenant (used by app/publish validation).
func (s *Service) TenantFeatures(ctx context.Context, tenantID uuid.UUID) (Features, error) {
	return LoadFeatures(ctx, s.st, tenantID)
}

// UpdateFeatures merges legacy boolean feature toggles into tenants.features.
func (s *Service) UpdateFeatures(ctx context.Context, tenantID uuid.UUID, patch map[string]bool) (*Features, error) {
	cur, err := s.TenantFeatures(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	for k, v := range patch {
		switch k {
		case "code_enabled":
			cur.CodeEnabled = v
		case "claw_enabled":
			cur.ClawEnabled = v
		case "multi_agent_enabled":
			cur.MultiAgentEnabled = v
		}
	}
	if err := s.saveFeatures(ctx, tenantID, cur); err != nil {
		return nil, err
	}
	return &cur, nil
}

// UpdatePolicy merges the extended workbench / member execution policy keys.
func (s *Service) UpdatePolicy(ctx context.Context, tenantID uuid.UUID, patch map[string]any) (*Features, error) {
	cur, err := s.TenantFeatures(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	for k, raw := range patch {
		switch k {
		case "code_enabled":
			if v, ok := raw.(bool); ok {
				cur.CodeEnabled = v
			}
		case "claw_enabled":
			if v, ok := raw.(bool); ok {
				cur.ClawEnabled = v
			}
		case "multi_agent_enabled":
			if v, ok := raw.(bool); ok {
				cur.MultiAgentEnabled = v
			}
		case "agent_exec_enabled":
			if v, ok := raw.(bool); ok {
				cur.AgentExecEnabled = v
			}
		case "sandbox_bash_enabled":
			if v, ok := raw.(bool); ok {
				cur.SandboxBashEnabled = v
			}
		case "member_self_approve":
			if v, ok := raw.(bool); ok {
				cur.MemberSelfApprove = v
			}
		case "sandbox_exec_policy":
			if v, ok := raw.(string); ok && (v == "auto" || v == "approve") {
				cur.SandboxExecPolicy = v
			}
		case "workbench_model":
			if v, ok := raw.(string); ok {
				cur.WorkbenchModel = strings.TrimSpace(v)
			}
		case "member_connector_ids":
			ids := []string{}
			switch arr := raw.(type) {
			case []any:
				for _, it := range arr {
					if str, ok := it.(string); ok && strings.TrimSpace(str) != "" {
						ids = append(ids, strings.TrimSpace(str))
					}
				}
			case []string:
				for _, str := range arr {
					if strings.TrimSpace(str) != "" {
						ids = append(ids, strings.TrimSpace(str))
					}
				}
			}
			cur.MemberConnectorIDs = ids
		}
	}
	if err := s.saveFeatures(ctx, tenantID, cur); err != nil {
		return nil, err
	}
	return &cur, nil
}

func (s *Service) saveFeatures(ctx context.Context, tenantID uuid.UUID, f Features) error {
	if f.SandboxExecPolicy == "" {
		f.SandboxExecPolicy = "auto"
	}
	raw, _ := jsonMarshal(f)
	_, err := s.st.Pool.Exec(ctx, `UPDATE tenants SET features=$2, updated_at=now() WHERE id=$1`, tenantID, raw)
	return err
}

// SetProMode stores a user's UI preference (never used for authorization).
func (s *Service) SetProMode(ctx context.Context, userID uuid.UUID, on bool) error {
	_, err := s.st.Pool.Exec(ctx, `UPDATE users SET settings = jsonb_set(COALESCE(settings,'{}'::jsonb), '{pro_mode}', to_jsonb($2::boolean), true), updated_at=now() WHERE id=$1`, userID, on)
	return err
}

// HashShort gives a small fingerprint for logs.
func HashShort(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

var _ = strings.TrimSpace
