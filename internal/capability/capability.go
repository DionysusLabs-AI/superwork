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
// Missing keys use safe defaults: code/claw off, multi-agent on.
type Features struct {
	CodeEnabled       bool `json:"code_enabled"`
	ClawEnabled       bool `json:"claw_enabled"`
	MultiAgentEnabled bool `json:"multi_agent_enabled"`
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
	f := Features{MultiAgentEnabled: true}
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
	c.Code = builder && sandbox && c.Features.CodeEnabled
	c.Claw = c.Code && c.Features.ClawEnabled
	c.MultiAgent = c.Features.MultiAgentEnabled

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

// UpdateFeatures merges allowed feature keys into tenants.features.
func (s *Service) UpdateFeatures(ctx context.Context, tenantID uuid.UUID, patch map[string]bool) (*Features, error) {
	cur, err := s.TenantFeatures(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if v, ok := patch["code_enabled"]; ok {
		cur.CodeEnabled = v
	}
	if v, ok := patch["claw_enabled"]; ok {
		cur.ClawEnabled = v
	}
	if v, ok := patch["multi_agent_enabled"]; ok {
		cur.MultiAgentEnabled = v
	}
	raw, _ := jsonMarshal(map[string]any{
		"code_enabled": cur.CodeEnabled, "claw_enabled": cur.ClawEnabled, "multi_agent_enabled": cur.MultiAgentEnabled,
	})
	if _, err := s.st.Pool.Exec(ctx, `UPDATE tenants SET features=$2, updated_at=now() WHERE id=$1`, tenantID, raw); err != nil {
		return nil, err
	}
	return &cur, nil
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
