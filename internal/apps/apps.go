package apps

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"gopkg.in/yaml.v3"

	"superwork/internal/apperr"
	"superwork/internal/authz"
	"superwork/internal/capability"
	"superwork/internal/config"
	"superwork/internal/identity"
	"superwork/internal/registry"
	"superwork/internal/store"
)

type App struct {
	ID               uuid.UUID       `json:"id"`
	TenantID         uuid.UUID       `json:"tenant_id"`
	SpaceID          uuid.UUID       `json:"space_id"`
	Key              string          `json:"key"`
	Name             string          `json:"name"`
	Description      string          `json:"description"`
	Kind             string          `json:"kind"`
	CallableRef      string          `json:"callable_ref"`
	Config           json.RawMessage `json:"config"`
	Status           string          `json:"status"`
	PublishedVersion int             `json:"published_version"`
	DraftHash        string          `json:"draft_hash"`
	AutosavedAt      *time.Time      `json:"autosaved_at,omitempty"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
	HasPendingDiff   bool            `json:"has_pending_diff"`
}

type AppInput struct {
	Key         string         `json:"key"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Kind        string         `json:"kind"`
	SpaceID     string         `json:"space_id"`
	CallableRef string         `json:"callable_ref"`
	Config      map[string]any `json:"config"`
}

type AppPatch struct {
	Name        *string        `json:"name"`
	Description *string        `json:"description"`
	Kind        *string        `json:"kind"`
	CallableRef *string        `json:"callable_ref"`
	Config      map[string]any `json:"config"`
}

type ValidationIssue struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Service struct {
	st   *store.Store
	cfg  *config.Config
	reg  *registry.Service
	auth *authz.Service
}

func New(st *store.Store, cfg *config.Config, reg *registry.Service, az *authz.Service) *Service {
	return &Service{st: st, cfg: cfg, reg: reg, auth: az}
}

func (s *Service) spaceIDFor(ctx context.Context, p *identity.Principal, raw string) (uuid.UUID, error) {
	if raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return uuid.Nil, apperr.New(apperr.CodeValidation, "space_id 非法")
		}
		if err := s.auth.OnSpace(ctx, p, id, true); err != nil {
			return uuid.Nil, err
		}
		return id, nil
	}
	var id uuid.UUID
	err := s.st.Pool.QueryRow(ctx, `SELECT sp.id FROM spaces sp WHERE sp.tenant_id=$1 AND (
		EXISTS (SELECT 1 FROM memberships m WHERE m.tenant_id=$1 AND m.user_id=$2 AND m.role IN ('owner','admin'))
		OR EXISTS (SELECT 1 FROM space_members sm WHERE sm.space_id=sp.id AND sm.user_id=$2)) ORDER BY sp.created_at LIMIT 1`, p.TenantID, p.UserID).Scan(&id)
	if store.IsNoRows(err) {
		return uuid.Nil, apperr.New(apperr.CodeValidation, "没有可用空间")
	}
	return id, err
}

func hashApp(kind, callableRef string, config map[string]any) string {
	b, _ := json.Marshal(map[string]any{"kind": kind, "callable_ref": callableRef, "config": config})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (s *Service) CreateApp(ctx context.Context, p *identity.Principal, in AppInput) (*App, error) {
	if strings.TrimSpace(in.Key) == "" || strings.TrimSpace(in.Name) == "" {
		return nil, apperr.New(apperr.CodeValidation, "应用 key 和名称不能为空")
	}
	kind := in.Kind
	if kind == "" {
		kind = "standard"
	}
	switch kind {
	case "standard", "workflow", "agent", "multi_agent", "claw":
	default:
		return nil, apperr.New(apperr.CodeValidation, "不支持的应用模式: "+kind)
	}
	feat, _ := capability.LoadFeatures(ctx, s.st, p.TenantID)
	if kind == "multi_agent" && !feat.MultiAgentEnabled {
		return nil, apperr.New(apperr.CodeFeatureDisabled, "多 Agent 协作已关闭（管理员可在运维管理开启）")
	}
	if kind == "claw" && (!feat.ClawEnabled || !feat.CodeEnabled) {
		return nil, apperr.New(apperr.CodeFeatureDisabled, "Claw 工作区执行已关闭（需先开启代码执行；管理员可在运维管理开启）")
	}
	spaceID, err := s.spaceIDFor(ctx, p, in.SpaceID)
	if err != nil {
		return nil, err
	}
	if in.Config == nil {
		in.Config = map[string]any{}
	}
	if (kind == "workflow" || kind == "agent") && in.CallableRef == "" {
		return nil, apperr.New(apperr.CodeValidation, kind+" 模式需要 callable_ref")
	}
	if in.CallableRef != "" {
		if _, _, err := s.reg.Resolve(ctx, p.TenantID, in.CallableRef); err != nil {
			return nil, err
		}
	}
	cfgJSON, _ := json.Marshal(in.Config)
	hash := hashApp(kind, in.CallableRef, in.Config)
	var a App
	err = s.st.Tx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO apps(tenant_id,space_id,key,name,description,kind,callable_ref,config,status,draft_hash,autosaved_at,created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'draft',$9,now(),$10)
			RETURNING id,tenant_id,space_id,key,name,description,kind,callable_ref,config,status,published_version,draft_hash,autosaved_at,created_at,updated_at`,
			p.TenantID, spaceID, in.Key, in.Name, in.Description, kind, in.CallableRef, cfgJSON, hash, p.UserID).
			Scan(&a.ID, &a.TenantID, &a.SpaceID, &a.Key, &a.Name, &a.Description, &a.Kind, &a.CallableRef, &a.Config, &a.Status, &a.PublishedVersion, &a.DraftHash, &a.AutosavedAt, &a.CreatedAt, &a.UpdatedAt)
		if store.IsUniqueViolation(err) {
			return apperr.New(apperr.CodeConflict, "应用 key 已存在")
		}
		if err != nil {
			return err
		}
		_, _ = tx.Exec(ctx, `INSERT INTO app_channels(app_id,kind,name,status) VALUES ($1,'portal','AgentPortal','enabled')`, a.ID)
		return s.syncResources(ctx, tx, a.ID, p.TenantID, a.Kind, a.CallableRef, in.Config)
	})
	if err != nil {
		return nil, err
	}
	a.HasPendingDiff = a.PublishedVersion == 0
	return &a, nil
}

const appCols = `a.id,a.tenant_id,a.space_id,a.key,a.name,a.description,a.kind,a.callable_ref,a.config,a.status,a.published_version,a.draft_hash,a.autosaved_at,a.created_at,a.updated_at`

func scanApp(row interface{ Scan(...any) error }) (*App, error) {
	var a App
	var cfg []byte
	err := row.Scan(&a.ID, &a.TenantID, &a.SpaceID, &a.Key, &a.Name, &a.Description, &a.Kind, &a.CallableRef, &cfg, &a.Status, &a.PublishedVersion, &a.DraftHash, &a.AutosavedAt, &a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		return nil, err
	}
	a.Config = cfg
	return &a, nil
}

func (s *Service) GetApp(ctx context.Context, tenantID, id uuid.UUID) (*App, error) {
	a, err := scanApp(s.st.Pool.QueryRow(ctx, `SELECT `+appCols+` FROM apps a WHERE a.id=$1 AND a.tenant_id=$2`, id, tenantID))
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "应用不存在")
	}
	if err != nil {
		return nil, err
	}
	a.HasPendingDiff = s.pendingDiff(ctx, a)
	return a, nil
}

func (s *Service) pendingDiff(ctx context.Context, a *App) bool {
	if a.PublishedVersion == 0 {
		return true
	}
	var pubHash string
	if err := s.st.Pool.QueryRow(ctx, `SELECT hash FROM app_versions WHERE app_id=$1 AND version=$2`, a.ID, a.PublishedVersion).Scan(&pubHash); err != nil {
		return true
	}
	return pubHash != a.DraftHash
}

func (s *Service) ListApps(ctx context.Context, scope *authz.Scope, spaceID *uuid.UUID, status, kind string) ([]App, error) {
	q := `SELECT ` + appCols + ` FROM apps a WHERE a.tenant_id=$1 AND ($2 OR a.space_id = ANY($3))`
	args := []any{scope.TenantID, scope.IsTenantAdmin, scope.SpaceIDs}
	if spaceID != nil {
		args = append(args, *spaceID)
		q += fmt.Sprintf(" AND a.space_id=$%d", len(args))
	}
	if status != "" {
		args = append(args, status)
		q += fmt.Sprintf(" AND a.status=$%d", len(args))
	}
	if kind != "" {
		args = append(args, kind)
		q += fmt.Sprintf(" AND a.kind=$%d", len(args))
	}
	q += ` ORDER BY a.updated_at DESC`
	rows, err := s.st.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []App{}
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		a.HasPendingDiff = s.pendingDiff(ctx, a)
		out = append(out, *a)
	}
	return out, rows.Err()
}

func (s *Service) UpdateApp(ctx context.Context, p *identity.Principal, id uuid.UUID, patch AppPatch) (*App, error) {
	a, err := s.GetApp(ctx, p.TenantID, id)
	if err != nil {
		return nil, err
	}
	if err := s.auth.OnSpace(ctx, p, a.SpaceID, true); err != nil {
		return nil, err
	}
	if patch.Name != nil && *patch.Name != "" {
		a.Name = *patch.Name
	}
	if patch.Description != nil {
		a.Description = *patch.Description
	}
	if patch.Kind != nil && *patch.Kind != "" {
		switch *patch.Kind {
		case "standard", "workflow", "agent", "multi_agent", "claw":
			a.Kind = *patch.Kind
		default:
			return nil, apperr.New(apperr.CodeValidation, "不支持的 kind")
		}
	}
	if patch.CallableRef != nil {
		a.CallableRef = *patch.CallableRef
	}
	cfgMap := map[string]any{}
	_ = json.Unmarshal(a.Config, &cfgMap)
	if patch.Config != nil {
		cfgMap = patch.Config
	}
	if a.CallableRef != "" {
		if _, _, rerr := s.reg.Resolve(ctx, p.TenantID, a.CallableRef); rerr != nil {
			return nil, rerr
		}
	}
	cfgJSON, _ := json.Marshal(cfgMap)
	hash := hashApp(a.Kind, a.CallableRef, cfgMap)
	_, err = s.st.Pool.Exec(ctx, `UPDATE apps SET name=$1,description=$2,kind=$3,callable_ref=$4,config=$5,draft_hash=$6,autosaved_at=now(),updated_at=now() WHERE id=$7 AND tenant_id=$8`,
		a.Name, a.Description, a.Kind, a.CallableRef, cfgJSON, hash, id, p.TenantID)
	if err != nil {
		return nil, err
	}
	if err := s.st.Tx(ctx, func(tx pgx.Tx) error {
		return s.syncResources(ctx, tx, a.ID, p.TenantID, a.Kind, a.CallableRef, cfgMap)
	}); err != nil {
		return nil, err
	}
	return s.GetApp(ctx, p.TenantID, id)
}

// EnsureSystemConfig mutates and publishes an app's config on behalf of internal provisioning
// (no principal permission check; used only for the built-in workbench assistant). It also
// publishes when the draft differs from the latest published version.
func (s *Service) EnsureSystemConfig(ctx context.Context, tenantID, id, actor uuid.UUID, mutate func(cfg map[string]any) bool) (*App, error) {
	a, err := s.GetApp(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	cfg := map[string]any{}
	_ = json.Unmarshal(a.Config, &cfg)
	changed := false
	if mutate != nil {
		changed = mutate(cfg)
	}
	cfgJSON, _ := json.Marshal(cfg)
	hash := hashApp(a.Kind, a.CallableRef, cfg)
	var pubHash string
	_ = s.st.Pool.QueryRow(ctx, `SELECT hash FROM app_versions WHERE app_id=$1 ORDER BY version DESC LIMIT 1`, id).Scan(&pubHash)
	if !changed && pubHash == hash {
		return a, nil
	}
	if _, err := s.st.Pool.Exec(ctx, `UPDATE apps SET config=$1, draft_hash=$2, autosaved_at=now(), updated_at=now() WHERE id=$3 AND tenant_id=$4`, cfgJSON, hash, id, tenantID); err != nil {
		return nil, err
	}
	if err := s.st.Tx(ctx, func(tx pgx.Tx) error {
		return s.syncResources(ctx, tx, a.ID, tenantID, a.Kind, a.CallableRef, cfg)
	}); err != nil {
		return nil, err
	}
	return s.PublishNow(ctx, tenantID, id, actor, nil)
}

// Validate performs pre-publish checks.
func (s *Service) Validate(ctx context.Context, tenantID, id uuid.UUID) ([]ValidationIssue, error) {
	a, err := s.GetApp(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	cfg := map[string]any{}
	_ = json.Unmarshal(a.Config, &cfg)
	feat, _ := capability.LoadFeatures(ctx, s.st, tenantID)
	sandboxOK := strings.TrimSpace(s.cfg.SandboxURL) != ""
	issues := []ValidationIssue{}
	add := func(field, code, msg string) {
		issues = append(issues, ValidationIssue{Field: field, Code: code, Message: msg})
	}
	// model availability
	modelKey, _ := cfg["model"].(string)
	if modelKey != "" {
		var n int
		_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM model_providers WHERE tenant_id=$1 AND status='active' AND (key=$2 OR id::text=$2 OR model=$2 OR name=$2)`, tenantID, modelKey).Scan(&n)
		if n == 0 {
			add("model", apperr.CodeModelUnavailable, "配置的模型不可用: "+modelKey)
		}
	} else {
		var n int
		_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM model_providers WHERE tenant_id=$1 AND status='active' AND model_type='chat'`, tenantID).Scan(&n)
		if n == 0 && a.Kind == "standard" {
			add("model", apperr.CodeModelUnavailable, "未配置可用的 chat 模型")
		}
	}
	if a.Kind == "multi_agent" && !feat.MultiAgentEnabled {
		add("kind", apperr.CodeFeatureDisabled, "多 Agent 协作已关闭，请管理员在运维管理开启")
	}
	if a.Kind == "claw" {
		if !feat.CodeEnabled {
			add("kind", apperr.CodeFeatureDisabled, "本地工作区（Claw）依赖代码执行，请管理员先开启代码执行")
		}
		if !feat.ClawEnabled {
			add("kind", apperr.CodeFeatureDisabled, "Claw 工作区执行已关闭，请管理员在运维管理开启")
		}
		if !sandboxOK {
			add("sandbox", apperr.CodeSandboxDisabled, "代码沙箱未部署（需 compose --profile code 与 SANDBOX_URL）")
		}
	}
	if ci, _ := cfg["code_interpreter"].(bool); ci {
		if a.Kind != "agent" && a.Kind != "claw" && a.Kind != "multi_agent" {
			add("code_interpreter", apperr.CodeValidation, "代码解释器仅支持 Agent / Claw 模式")
		}
		if !feat.CodeEnabled {
			add("code_interpreter", apperr.CodeFeatureDisabled, "代码执行未开启，请管理员在运维管理开启")
		}
		if !sandboxOK {
			add("code_interpreter", apperr.CodeSandboxDisabled, "代码沙箱未部署（需 compose --profile code 与 SANDBOX_URL）")
		}
	}
	if a.CallableRef != "" {
		if _, ver, rerr := s.reg.Resolve(ctx, tenantID, a.CallableRef); rerr == nil {
			var sp map[string]any
			_ = json.Unmarshal(ver.Spec, &sp)
			if workflowHasPythonCode(sp) {
				if !feat.CodeEnabled {
					add("callable_ref", apperr.CodeFeatureDisabled, "绑定的工作流包含 Python 代码节点，但租户未开启代码执行")
				}
				if !sandboxOK {
					add("callable_ref", apperr.CodeSandboxDisabled, "绑定的工作流包含 Python 代码节点，但代码沙箱未部署")
				}
			}
		}
	}
	if p, _ := cfg["prompt"].(string); len([]rune(p)) > 100000 {
		add("prompt", apperr.CodeValidation, "提示词超过 100000 字符上限")
	}
	if w, _ := cfg["welcome"].(string); len([]rune(w)) > 200 {
		add("welcome", apperr.CodeValidation, "欢迎语超过 200 字上限")
	}
	if ex, ok := cfg["examples"].([]any); ok && len(ex) > 3 {
		add("examples", apperr.CodeValidation, "示例问题最多 3 条")
	}
	if sa, ok := cfg["sub_agents"].([]any); ok && len(sa) > 20 {
		add("sub_agents", apperr.CodeValidation, "子 Agent 最多 20 个")
	}
	if sk, ok := cfg["skills"].([]any); ok && len(sk) > 80 {
		add("skills", apperr.CodeValidation, "技能最多 80 个")
	}
	if tw, ok := cfg["tools"].([]any); ok && len(tw) > 1000 {
		add("tools", apperr.CodeValidation, "扩展工具最多 1000 个")
	}
	if a.Kind == "workflow" || a.Kind == "agent" || a.Kind == "multi_agent" || a.Kind == "claw" {
		if a.CallableRef == "" {
			add("callable_ref", apperr.CodeValidation, "该模式必须绑定 callable_ref")
		} else if call, ver, err := s.reg.Resolve(ctx, tenantID, a.CallableRef); err != nil {
			add("callable_ref", apperr.CodeVersionConflict, "绑定的 callable 不可用: "+err.Error())
		} else if a.Kind == "workflow" && call.Kind != "workflow" {
			add("callable_ref", apperr.CodeValidation, "workflow 模式必须绑定 workflow:// 工作流")
		} else if (a.Kind == "agent" || a.Kind == "multi_agent" || a.Kind == "claw") && call.Kind != "agent" {
			add("callable_ref", apperr.CodeValidation, a.Kind+" 模式必须绑定 agent:// Agent")
		} else {
			var spec map[string]any
			_ = json.Unmarshal(ver.Spec, &spec)
			if a.Kind == "claw" && len(stringListFromAny(spec["builtin_tools"])) == 0 {
				add("callable_ref", apperr.CodeValidation, "Claw 模式绑定的 Agent 需要声明 builtin_tools")
			}
			if a.Kind == "multi_agent" && len(stringListFromAny(spec["sub_agents"])) == 0 {
				add("callable_ref", apperr.CodeValidation, "多 Agent 模式绑定的 Agent 需要声明 sub_agents")
			}
		}
	}
	// enabled workflows bound to app must be published
	rows, err := s.st.Pool.Query(ctx, `SELECT id,name,workflow_id,enabled,publish_state FROM app_workflows WHERE app_id=$1`, id)
	if err == nil {
		for rows.Next() {
			var wid uuid.UUID
			var wfID *uuid.UUID
			var name, state string
			var enabled bool
			if err := rows.Scan(&wid, &name, &wfID, &enabled, &state); err != nil {
				continue
			}
			if wfID != nil && enabled {
				if _, _, rerr := s.reg.ResolveByID(ctx, tenantID, *wfID, 0); rerr != nil {
					add("workflows", apperr.CodeVersionConflict, "启用中的工作流未发布: "+name)
				}
			}
		}
		rows.Close()
	}
	// dataset references exist
	for _, dsID := range uuidList(cfg["knowledge"]) {
		var n int
		_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM datasets WHERE id=$1 AND tenant_id=$2`, dsID, tenantID).Scan(&n)
		if n == 0 {
			add("knowledge", apperr.CodeNotFound, "引用的知识库不存在: "+dsID.String())
		}
	}
	// tool refs resolvable
	for _, ref := range refList(cfg["tools"]) {
		if _, _, rerr := s.reg.Resolve(ctx, tenantID, ref); rerr != nil {
			add("tools", apperr.CodeNotFound, "引用的工具不可用: "+ref)
		}
	}
	return issues, nil
}

type Change struct {
	Field string `json:"field"`
	From  any    `json:"from"`
	To    any    `json:"to"`
}
type DiffCategory struct {
	Category string   `json:"category"`
	Changes  []Change `json:"changes"`
}
type DiffResult struct {
	PublishedVersion int            `json:"published_version"`
	DraftHash        string         `json:"draft_hash"`
	PublishedHash    string         `json:"published_hash"`
	Pending          bool           `json:"pending"`
	Categories       []DiffCategory `json:"categories"`
	YAML             string         `json:"yaml"`
}

var cfgCategories = []struct {
	name string
	keys []string
}{
	{"Agent 配置", []string{"prompt", "system", "model", "temperature", "max_steps", "response_format", "output_schema", "instruction", "max_tokens"}},
	{"变量与记忆", []string{"variables", "memory", "memory_stores", "long_term_memory"}},
	{"知识库", []string{"knowledge", "datasets"}},
	{"工作流", []string{"workflow", "workflows"}},
	{"工具与技能", []string{"tools", "skills", "connectors", "sub_agents", "builtin_tools", "extended_tools"}},
	{"其他", nil},
}

func canonical(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (s *Service) Diff(ctx context.Context, tenantID, id uuid.UUID) (*DiffResult, error) {
	a, err := s.GetApp(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	cfg := map[string]any{}
	_ = json.Unmarshal(a.Config, &cfg)
	pub := map[string]any{}
	pubKind, pubRef, pubHash := "", "", ""
	if a.PublishedVersion > 0 {
		var raw []byte
		if err := s.st.Pool.QueryRow(ctx, `SELECT kind, callable_ref, config, hash FROM app_versions WHERE app_id=$1 AND version=$2`, id, a.PublishedVersion).Scan(&pubKind, &pubRef, &raw, &pubHash); err == nil {
			_ = json.Unmarshal(raw, &pub)
		}
	}
	res := &DiffResult{PublishedVersion: a.PublishedVersion, DraftHash: a.DraftHash, PublishedHash: pubHash}
	res.Pending = pubHash != a.DraftHash && a.PublishedVersion > 0
	if a.PublishedVersion == 0 {
		res.Pending = true
	}
	baseChanges := []Change{}
	if pubKind != a.Kind {
		baseChanges = append(baseChanges, Change{"kind", pubKind, a.Kind})
	}
	if pubRef != a.CallableRef {
		baseChanges = append(baseChanges, Change{"callable_ref", pubRef, a.CallableRef})
	}
	if len(baseChanges) > 0 {
		res.Categories = append(res.Categories, DiffCategory{Category: "应用配置", Changes: baseChanges})
	}
	seen := map[string]bool{}
	for _, cat := range cfgCategories {
		var changes []Change
		keys := cat.keys
		if keys == nil {
			all := map[string]bool{}
			for k := range cfg {
				all[k] = true
			}
			for k := range pub {
				all[k] = true
			}
			for _, c := range cfgCategories[:len(cfgCategories)-1] {
				for _, k := range c.keys {
					delete(all, k)
				}
			}
			for k := range all {
				keys = append(keys, k)
			}
			sort.Strings(keys)
		}
		for _, k := range keys {
			seen[k] = true
			fv, tok := cfg[k], pub[k]
			if canonical(fv) != canonical(tok) {
				changes = append(changes, Change{Field: k, From: tok, To: fv})
			}
		}
		if len(changes) > 0 {
			res.Categories = append(res.Categories, DiffCategory{Category: cat.name, Changes: changes})
		}
	}
	y := map[string]any{"published": map[string]any{"version": a.PublishedVersion, "kind": pubKind, "callable_ref": pubRef, "config": pub}, "draft": map[string]any{"kind": a.Kind, "callable_ref": a.CallableRef, "config": cfg}}
	yb, _ := yaml.Marshal(y)
	res.YAML = string(yb)
	if res.Categories == nil {
		res.Categories = []DiffCategory{}
	}
	return res, nil
}

// PublishNow validates and publishes the current draft as a new immutable app version.
func (s *Service) PublishNow(ctx context.Context, tenantID, id, actor uuid.UUID, approvalID *uuid.UUID) (*App, error) {
	issues, err := s.Validate(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if len(issues) > 0 {
		return nil, apperr.New(apperr.CodeValidation, "发布前校验未通过").WithDetails(map[string]any{"issues": issues})
	}
	a, err := s.GetApp(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	err = s.st.Tx(ctx, func(tx pgx.Tx) error {
		var next int
		if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(version),0)+1 FROM app_versions WHERE app_id=$1`, id).Scan(&next); err != nil {
			return err
		}
		var raw []byte
		var prevHash string
		if err := tx.QueryRow(ctx, `SELECT config, hash FROM app_versions WHERE app_id=$1 ORDER BY version DESC LIMIT 1`, id).Scan(&raw, &prevHash); err != nil && !store.IsNoRows(err) {
			return err
		}
		if prevHash == a.DraftHash && a.Status == "published" {
			return apperr.New(apperr.CodeConflict, "草稿与已发布版本一致，无需重复发布")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO app_versions(app_id,version,kind,callable_ref,config,hash,created_by) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			id, next, a.Kind, a.CallableRef, a.Config, a.DraftHash, actor); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE apps SET status='published', published_version=$1, updated_at=now() WHERE id=$2 AND tenant_id=$3`, next, id, tenantID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO publications(app_id,channel,version,status,approval_id) VALUES ($1,'portal',$2,'published',$3)`, id, next, approvalID); err != nil {
			return err
		}
		_, _ = tx.Exec(ctx, `UPDATE app_workflows SET publish_state='published', updated_at=now() WHERE app_id=$1 AND enabled=true`, id)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.GetApp(ctx, tenantID, id)
}

// DeleteApp permanently removes a draft or archived app (published apps must be archived first).
func (s *Service) DeleteApp(ctx context.Context, p *identity.Principal, id uuid.UUID) error {
	a, err := s.GetApp(ctx, p.TenantID, id)
	if err != nil {
		return err
	}
	if err := s.auth.OnSpace(ctx, p, a.SpaceID, true); err != nil {
		return err
	}
	if a.Status == "published" {
		return apperr.New(apperr.CodeConflict, "应用处于已发布状态，请先下架后再删除")
	}
	_, err = s.st.Pool.Exec(ctx, `DELETE FROM apps WHERE id=$1 AND tenant_id=$2`, id, p.TenantID)
	return err
}

func (s *Service) ArchiveNow(ctx context.Context, tenantID, id, actor uuid.UUID, approvalID *uuid.UUID) (*App, error) {
	a, err := s.GetApp(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if a.Status == "archived" {
		return nil, apperr.New(apperr.CodeConflict, "应用已下架")
	}
	_, err = s.st.Pool.Exec(ctx, `UPDATE apps SET status='archived', updated_at=now() WHERE id=$1 AND tenant_id=$2`, id, tenantID)
	if err != nil {
		return nil, err
	}
	_, _ = s.st.Pool.Exec(ctx, `INSERT INTO publications(app_id,channel,version,status,approval_id) VALUES ($1,'portal',$2,'archived',$3)`, id, a.PublishedVersion, approvalID)
	return s.GetApp(ctx, tenantID, id)
}

func (s *Service) ListPublications(ctx context.Context, tenantID, id uuid.UUID) ([]map[string]any, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT p.id,p.channel,p.version,p.status,p.approval_id,p.created_at, av.kind, av.config
		FROM publications p JOIN apps a ON a.id=p.app_id LEFT JOIN app_versions av ON av.app_id=p.app_id AND av.version=p.version
		WHERE p.app_id=$1 AND a.tenant_id=$2 ORDER BY p.created_at DESC LIMIT 50`, id, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var pid, aid uuid.UUID
		var channel, status string
		var version int
		var created time.Time
		var kind *string
		var cfg []byte
		if err := rows.Scan(&pid, &channel, &version, &status, &aid, &created, &kind, &cfg); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": pid, "channel": channel, "version": version, "status": status, "approval_id": aid, "created_at": created, "kind": kind, "config": json.RawMessage(cfg)})
	}
	return out, rows.Err()
}

// ---------- app workflows ----------

func (s *Service) ListAppWorkflows(ctx context.Context, tenantID, appID uuid.UUID) ([]map[string]any, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT w.id,w.workflow_id,w.name,w.description,w.tags,w.enabled,w.publish_state,w.updated_at, ww.id AS wid,
		CASE WHEN ww.id IS NOT NULL THEN (SELECT c.current_version FROM callables c WHERE c.id=ww.id) ELSE 0 END AS ver,
		CASE WHEN ww.id IS NOT NULL THEN (SELECT c.kind||'://'||c.key FROM callables c WHERE c.id=ww.id) ELSE '' END AS wref
		FROM app_workflows w JOIN apps a ON a.id=w.app_id LEFT JOIN callables ww ON ww.id=w.workflow_id
		WHERE w.app_id=$1 AND a.tenant_id=$2 ORDER BY w.created_at`, appID, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, wid uuid.UUID
		var wfID *uuid.UUID
		var name, desc, state, wref string
		var tags []string
		var enabled bool
		var updated time.Time
		var ver int
		if err := rows.Scan(&id, &wfID, &name, &desc, &tags, &enabled, &state, &updated, &wid, &ver, &wref); err != nil {
			return nil, err
		}
		if tags == nil {
			tags = []string{}
		}
		out = append(out, map[string]any{"id": id, "workflow_id": wfID, "workflow_ref": wref, "name": name, "description": desc, "tags": tags, "enabled": enabled, "publish_state": state, "updated_at": updated, "current_version": ver})
	}
	return out, rows.Err()
}

func (s *Service) AddAppWorkflow(ctx context.Context, p *identity.Principal, appID uuid.UUID, name, desc string, tags []string, callableRef string, workflowID *uuid.UUID, enabled bool) (uuid.UUID, error) {
	a, err := s.GetApp(ctx, p.TenantID, appID)
	if err != nil {
		return uuid.Nil, err
	}
	if err := s.auth.OnSpace(ctx, p, a.SpaceID, true); err != nil {
		return uuid.Nil, err
	}
	if workflowID == nil && callableRef != "" {
		c, _, rerr := s.reg.Resolve(ctx, p.TenantID, callableRef)
		if rerr != nil {
			return uuid.Nil, rerr
		}
		if c.Kind != "workflow" {
			return uuid.Nil, apperr.New(apperr.CodeValidation, "只能绑定 workflow 类型的 callable")
		}
		workflowID = &c.ID
		if name == "" {
			name = c.Title
			if name == "" {
				name = c.Key
			}
		}
	}
	if name == "" {
		return uuid.Nil, apperr.New(apperr.CodeValidation, "工作流名称不能为空")
	}
	state := "draft"
	if workflowID != nil {
		if c, _, rerr := s.reg.ResolveByID(ctx, p.TenantID, *workflowID, 0); rerr == nil && c.CurrentVersion > 0 {
			state = "published"
		}
	}
	if tags == nil {
		tags = []string{}
	}
	var id uuid.UUID
	err = s.st.Pool.QueryRow(ctx, `INSERT INTO app_workflows(app_id,workflow_id,name,description,tags,enabled,publish_state,updated_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`,
		appID, workflowID, name, desc, tags, enabled, state, p.UserID).Scan(&id)
	return id, err
}

func (s *Service) UpdateAppWorkflow(ctx context.Context, p *identity.Principal, appID, wid uuid.UUID, enabled *bool, name, desc *string, tags []string) error {
	a, err := s.GetApp(ctx, p.TenantID, appID)
	if err != nil {
		return err
	}
	if err := s.auth.OnSpace(ctx, p, a.SpaceID, true); err != nil {
		return err
	}
	var curEnabled bool
	var curWfID *uuid.UUID
	err = s.st.Pool.QueryRow(ctx, `SELECT enabled, workflow_id FROM app_workflows WHERE id=$1 AND app_id=$2`, wid, appID).Scan(&curEnabled, &curWfID)
	if store.IsNoRows(err) {
		return apperr.New(apperr.CodeNotFound, "工作流绑定不存在")
	}
	if err != nil {
		return err
	}
	if enabled != nil {
		if *enabled && curWfID != nil {
			if c, _, rerr := s.reg.ResolveByID(ctx, p.TenantID, *curWfID, 0); rerr != nil || c.CurrentVersion == 0 {
				return apperr.New(apperr.CodeVersionConflict, "工作流未发布，不能启用")
			}
		}
		curEnabled = *enabled
	}
	if name != nil {
		_, _ = s.st.Pool.Exec(ctx, `UPDATE app_workflows SET name=$1 WHERE id=$2`, *name, wid)
	}
	if desc != nil {
		_, _ = s.st.Pool.Exec(ctx, `UPDATE app_workflows SET description=$1 WHERE id=$2`, *desc, wid)
	}
	if tags != nil {
		_, _ = s.st.Pool.Exec(ctx, `UPDATE app_workflows SET tags=$1 WHERE id=$2`, tags, wid)
	}
	_, err = s.st.Pool.Exec(ctx, `UPDATE app_workflows SET enabled=$1, updated_by=$2, updated_at=now() WHERE id=$3`, curEnabled, p.UserID, wid)
	return err
}

func (s *Service) DeleteAppWorkflow(ctx context.Context, p *identity.Principal, appID, wid uuid.UUID) error {
	a, err := s.GetApp(ctx, p.TenantID, appID)
	if err != nil {
		return err
	}
	if err := s.auth.OnSpace(ctx, p, a.SpaceID, true); err != nil {
		return err
	}
	_, err = s.st.Pool.Exec(ctx, `DELETE FROM app_workflows WHERE id=$1 AND app_id=$2`, wid, appID)
	return err
}

// ---------- channels & triggers ----------

func (s *Service) ListChannels(ctx context.Context, tenantID, appID uuid.UUID) ([]map[string]any, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT c.id,c.kind,c.name,c.config,c.status,c.updated_at FROM app_channels c JOIN apps a ON a.id=c.app_id WHERE c.app_id=$1 AND a.tenant_id=$2 ORDER BY c.updated_at DESC`, appID, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var kind, name, status string
		var cfg []byte
		var upd time.Time
		if err := rows.Scan(&id, &kind, &name, &cfg, &status, &upd); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "kind": kind, "name": name, "config": json.RawMessage(cfg), "status": status, "updated_at": upd})
	}
	return out, rows.Err()
}

func (s *Service) AddChannel(ctx context.Context, p *identity.Principal, appID uuid.UUID, kind, name string, cfg map[string]any) (uuid.UUID, error) {
	a, err := s.GetApp(ctx, p.TenantID, appID)
	if err != nil {
		return uuid.Nil, err
	}
	if err := s.auth.OnSpace(ctx, p, a.SpaceID, true); err != nil {
		return uuid.Nil, err
	}
	switch kind {
	case "api", "portal", "wecom", "feishu", "embed":
	default:
		return uuid.Nil, apperr.New(apperr.CodeValidation, "不支持的渠道类型")
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	cj, _ := json.Marshal(cfg)
	if name == "" {
		name = kind
	}
	var id uuid.UUID
	err = s.st.Pool.QueryRow(ctx, `INSERT INTO app_channels(app_id,kind,name,config) VALUES ($1,$2,$3,$4) RETURNING id`, appID, kind, name, cj).Scan(&id)
	return id, err
}

func (s *Service) ListTriggers(ctx context.Context, tenantID, appID uuid.UUID) ([]map[string]any, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT t.id,t.kind,t.name,t.config,t.enabled,t.last_run_at,t.next_run_at,t.created_at FROM app_triggers t JOIN apps a ON a.id=t.app_id WHERE t.app_id=$1 AND a.tenant_id=$2 ORDER BY t.created_at`, appID, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var kind, name string
		var cfg []byte
		var enabled bool
		var last, next *time.Time
		var created time.Time
		if err := rows.Scan(&id, &kind, &name, &cfg, &enabled, &last, &next, &created); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "kind": kind, "name": name, "config": json.RawMessage(cfg), "enabled": enabled, "last_run_at": last, "next_run_at": next, "created_at": created})
	}
	return out, rows.Err()
}

func (s *Service) AddTrigger(ctx context.Context, p *identity.Principal, appID uuid.UUID, kind, name string, cfg map[string]any) (uuid.UUID, error) {
	a, err := s.GetApp(ctx, p.TenantID, appID)
	if err != nil {
		return uuid.Nil, err
	}
	if err := s.auth.OnSpace(ctx, p, a.SpaceID, true); err != nil {
		return uuid.Nil, err
	}
	if kind != "schedule" && kind != "webhook" {
		return uuid.Nil, apperr.New(apperr.CodeValidation, "触发器类型只能是 schedule/webhook")
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	cj, _ := json.Marshal(cfg)
	if name == "" {
		name = kind
	}
	var id uuid.UUID
	err = s.st.Pool.QueryRow(ctx, `INSERT INTO app_triggers(app_id,kind,name,config) VALUES ($1,$2,$3,$4) RETURNING id`, appID, kind, name, cj).Scan(&id)
	return id, err
}

func (s *Service) DeleteTrigger(ctx context.Context, p *identity.Principal, appID, triggerID uuid.UUID) error {
	a, err := s.GetApp(ctx, p.TenantID, appID)
	if err != nil {
		return err
	}
	if err := s.auth.OnSpace(ctx, p, a.SpaceID, true); err != nil {
		return err
	}
	_, err = s.st.Pool.Exec(ctx, `DELETE FROM app_triggers WHERE id=$1 AND app_id=$2`, triggerID, appID)
	return err
}

// ---------- templates ----------

func (s *Service) ListTemplates(ctx context.Context) ([]map[string]any, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT id,key,name,category,kind,description,manifest,builtin FROM app_templates ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var key, name, category, kind, desc string
		var manifest []byte
		var builtin bool
		if err := rows.Scan(&id, &key, &name, &category, &kind, &desc, &manifest, &builtin); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "key": key, "name": name, "category": category, "kind": kind, "description": desc, "manifest": json.RawMessage(manifest), "builtin": builtin})
	}
	return out, rows.Err()
}

func (s *Service) InstallTemplate(ctx context.Context, p *identity.Principal, templateKey, spaceIDStr, appKey string) (*App, error) {
	var name, kind, desc string
	var manifestRaw []byte
	err := s.st.Pool.QueryRow(ctx, `SELECT name,kind,description,manifest FROM app_templates WHERE key=$1`, templateKey).Scan(&name, &kind, &desc, &manifestRaw)
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "模板不存在")
	}
	if err != nil {
		return nil, err
	}
	var manifest map[string]any
	_ = json.Unmarshal(manifestRaw, &manifest)
	cfg := map[string]any{}
	if c, ok := manifest["config"].(map[string]any); ok {
		for k, v := range c {
			cfg[k] = v
		}
	}
	spaceID, err := s.spaceIDFor(ctx, p, spaceIDStr)
	if err != nil {
		return nil, err
	}
	callableRef, _ := manifest["callable_ref"].(string)
	if wf, _ := cfg["workflow"].(string); strings.HasPrefix(wf, "workflow://") && callableRef == "" {
		callableRef = wf
	}
	if strings.HasPrefix(callableRef, "@") {
		callableRef = ""
	}
	if appKey == "" {
		appKey = templateKey + "-" + uuid.NewString()[:6]
	}
	// template install generates a draft; callable binding may be completed later
	cfgJSON, _ := json.Marshal(cfg)
	hash := hashApp(kind, callableRef, cfg)
	var a App
	err = s.st.Pool.QueryRow(ctx, `INSERT INTO apps(tenant_id,space_id,key,name,description,kind,callable_ref,config,status,draft_hash,autosaved_at,created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'draft',$9,now(),$10)
		RETURNING id,tenant_id,space_id,key,name,description,kind,callable_ref,config,status,published_version,draft_hash,autosaved_at,created_at,updated_at`,
		p.TenantID, spaceID, appKey, name, desc, kind, callableRef, cfgJSON, hash, p.UserID).
		Scan(&a.ID, &a.TenantID, &a.SpaceID, &a.Key, &a.Name, &a.Description, &a.Kind, &a.CallableRef, &a.Config, &a.Status, &a.PublishedVersion, &a.DraftHash, &a.AutosavedAt, &a.CreatedAt, &a.UpdatedAt)
	if store.IsUniqueViolation(err) {
		return nil, apperr.New(apperr.CodeConflict, "应用 key 已存在")
	}
	if err != nil {
		return nil, err
	}
	_, _ = s.st.Pool.Exec(ctx, `INSERT INTO app_channels(app_id,kind,name,status) VALUES ($1,'portal','AgentPortal','enabled')`, a.ID)
	_ = s.syncResources(ctx, s.st.Pool, a.ID, p.TenantID, a.Kind, a.CallableRef, cfg)
	a.HasPendingDiff = true
	return &a, nil
}

// ---------- ops ----------

func (s *Service) Ops(ctx context.Context, tenantID, appID uuid.UUID) (map[string]any, error) {
	var total, succ, failed int
	var avgMs float64
	_ = s.st.Pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE status='succeeded'), count(*) FILTER (WHERE status='failed'),
		COALESCE(AVG(EXTRACT(EPOCH FROM (ended_at - started_at))*1000),0) FROM runs WHERE app_id=$1 AND tenant_id=$2`, appID, tenantID).Scan(&total, &succ, &failed, &avgMs)
	var tokens int64
	_ = s.st.Pool.QueryRow(ctx, `SELECT COALESCE(SUM(qty),0) FROM usage_ledger WHERE app_id=$1 AND tenant_id=$2 AND kind='model_tokens'`, appID, tenantID).Scan(&tokens)
	rows, err := s.st.Pool.Query(ctx, `SELECT id,status,created_at,ended_at FROM runs WHERE app_id=$1 AND tenant_id=$2 ORDER BY created_at DESC LIMIT 10`, appID, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	recent := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var st string
		var created time.Time
		var ended *time.Time
		if err := rows.Scan(&id, &st, &created, &ended); err != nil {
			return nil, err
		}
		recent = append(recent, map[string]any{"id": id, "status": st, "created_at": created, "ended_at": ended})
	}
	return map[string]any{"total_runs": total, "succeeded": succ, "failed": failed, "avg_latency_ms": avgMs, "tokens": tokens, "recent_runs": recent}, rows.Err()
}

// ---------- resources ----------

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconnTag, error)
}

type pgconnTag = interface{ RowsAffected() int64 }

func (s *Service) syncResources(ctx context.Context, tx store.DBTX, appID, tenantID uuid.UUID, kind, callableRef string, cfg map[string]any) error {
	if _, err := tx.Exec(ctx, `DELETE FROM app_resources WHERE app_id=$1`, appID); err != nil {
		return err
	}
	insert := func(rtype string, rid uuid.UUID, version *int) {
		_, _ = tx.Exec(ctx, `INSERT INTO app_resources(app_id,resource_type,resource_id,version) VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, appID, rtype, rid, version)
	}
	if callableRef != "" {
		if c, v, err := s.reg.Resolve(ctx, tenantID, callableRef); err == nil {
			ver := v.Version
			insert("callable", c.ID, &ver)
		}
	}
	for _, key := range []string{"workflows", "sub_agents", "skills", "tools", "connectors"} {
		for _, ref := range refList(cfg[key]) {
			if c, v, err := s.reg.Resolve(ctx, tenantID, ref); err == nil {
				ver := v.Version
				insert("callable", c.ID, &ver)
			}
		}
	}
	for _, id := range uuidList(cfg["knowledge"]) {
		insert("dataset", id, nil)
	}
	for _, id := range uuidList(cfg["memory_stores"]) {
		insert("memory_store", id, nil)
	}
	for _, id := range uuidList(cfg["credentials"]) {
		insert("credential", id, nil)
	}
	return nil
}

func uuidList(v any) []uuid.UUID {
	var out []uuid.UUID
	if arr, ok := v.([]any); ok {
		for _, x := range arr {
			if str, ok := x.(string); ok {
				if id, err := uuid.Parse(str); err == nil {
					out = append(out, id)
				}
			}
		}
	}
	return out
}

func refList(v any) []string {
	var out []string
	if arr, ok := v.([]any); ok {
		for _, x := range arr {
			if str, ok := x.(string); ok && strings.Contains(str, "://") {
				out = append(out, str)
			}
		}
	}
	return out
}

var _ = sort.Strings

func stringListFromAny(v any) []string {
	var out []string
	if arr, ok := v.([]any); ok {
		for _, x := range arr {
			if s, ok := x.(string); ok && s != "" {
				out = append(out, s)
			}
		}
	}
	if arr, ok := v.([]string); ok {
		out = append(out, arr...)
	}
	return out
}


// workflowHasPythonCode reports whether a workflow spec contains a Python code node.
func workflowHasPythonCode(spec map[string]any) bool {
	nodes, _ := spec["nodes"].([]any)
	for _, raw := range nodes {
		n, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if t, _ := n["type"].(string); t != "code" {
			continue
		}
		cfg, _ := n["config"].(map[string]any)
		if cfg == nil {
			continue
		}
		if lang, _ := cfg["language"].(string); lang == "python" {
			return true
		}
		if code, _ := cfg["code"].(string); strings.TrimSpace(code) != "" {
			return true
		}
	}
	return false
}
