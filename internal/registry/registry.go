package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"superwork/internal/apperr"
	"superwork/internal/store"
)

type Callable struct {
	ID             uuid.UUID `json:"id"`
	TenantID       uuid.UUID `json:"tenant_id"`
	SpaceID        uuid.UUID `json:"space_id"`
	Kind           string    `json:"kind"`
	Key            string    `json:"key"`
	Title          string    `json:"title"`
	Description    string    `json:"description"`
	CurrentVersion int       `json:"current_version"`
	Ref            string    `json:"ref"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type Version struct {
	ID          uuid.UUID       `json:"id"`
	CallableID  uuid.UUID       `json:"callable_id"`
	Version     int             `json:"version"`
	Status      string          `json:"status"`
	Spec        json.RawMessage `json:"spec"`
	Schema      json.RawMessage `json:"schema"`
	Hash        string          `json:"hash"`
	PublishedAt *time.Time      `json:"published_at,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
}

type Service struct{ st *store.Store }

func New(st *store.Store) *Service { return &Service{st: st} }

var keyRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

func Ref(kind, key string) string { return kind + "://" + key }

type RefParts struct {
	Kind    string
	Key     string
	Version int
}

// ParseRef parses "kind://key[@version]".
func ParseRef(ref string) (*RefParts, error) {
	i := strings.Index(ref, "://")
	if i <= 0 {
		return nil, apperr.New(apperr.CodeValidation, "非法 callable 引用，应为 kind://key")
	}
	kind := ref[:i]
	rest := ref[i+3:]
	if kind != "agent" && kind != "workflow" && kind != "tool" && kind != "skill" && kind != "pack" {
		return nil, apperr.New(apperr.CodeValidation, "未知 callable 类型: "+kind)
	}
	p := &RefParts{Kind: kind}
	if at := strings.LastIndex(rest, "@"); at > 0 {
		p.Key = rest[:at]
		fmt.Sscanf(rest[at+1:], "%d", &p.Version)
	} else {
		p.Key = rest
	}
	if p.Key == "" {
		return nil, apperr.New(apperr.CodeValidation, "callable key 不能为空")
	}
	return p, nil
}

func specHash(spec map[string]any) string {
	b, _ := json.Marshal(spec)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func validateSpec(kind string, spec map[string]any) error {
	if spec == nil {
		return apperr.New(apperr.CodeSchema, "spec 不能为空")
	}
	switch kind {
	case "agent":
		if s, _ := spec["instruction"].(string); strings.TrimSpace(s) == "" {
			if s2, _ := spec["prompt"].(string); strings.TrimSpace(s2) == "" {
				return apperr.New(apperr.CodeSchema, "agent 需要 instruction")
			}
		}
	case "workflow":
		raw, ok := spec["nodes"].([]any)
		if !ok || len(raw) == 0 {
			return apperr.New(apperr.CodeSchema, "workflow 至少需要一个节点")
		}
		ids := map[string]bool{}
		for _, n := range raw {
			m, ok := n.(map[string]any)
			if !ok {
				return apperr.New(apperr.CodeSchema, "workflow 节点格式非法")
			}
			id, _ := m["id"].(string)
			if id == "" || ids[id] {
				return apperr.New(apperr.CodeSchema, "workflow 节点 id 缺失或重复")
			}
			ids[id] = true
		}
		if edges, ok := spec["edges"].([]any); ok {
			for _, e := range edges {
				em, _ := e.(map[string]any)
				src, _ := em["source"].(string)
				dst, _ := em["target"].(string)
				if !ids[src] || !ids[dst] {
					return apperr.New(apperr.CodeSchema, "workflow 连线引用了不存在的节点")
				}
			}
		}
	case "tool":
		effect, _ := spec["effect"].(string)
		if effect != "" && effect != "read" && effect != "compute" && effect != "write" {
			return apperr.New(apperr.CodeSchema, "tool effect 只能是 read/compute/write")
		}
		appr, _ := spec["approval"].(string)
		if appr != "" && appr != "none" && appr != "always" && appr != "risk_based" && appr != "never" {
			return apperr.New(apperr.CodeSchema, "tool approval 只能是 none/always/risk_based/never")
		}
	case "skill":
		if _, ok := spec["steps"]; !ok {
			return apperr.New(apperr.CodeSchema, "skill 需要 steps")
		}
	}
	return nil
}

// Create creates a callable or adds a new version when key already exists.
func (s *Service) Create(ctx context.Context, tenantID, spaceID uuid.UUID, kind, key, title, description string, spec map[string]any, publish bool) (*Callable, *Version, error) {
	if !keyRe.MatchString(key) {
		return nil, nil, apperr.New(apperr.CodeValidation, "key 只能包含字母数字和 _ . -")
	}
	if err := validateSpec(kind, spec); err != nil {
		return nil, nil, err
	}
	specJSON, _ := json.Marshal(spec)
	hash := specHash(spec)
	var c Callable
	var v Version
	err := s.st.Tx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT id,tenant_id,space_id,kind,key,title,description,current_version,created_at,updated_at
			FROM callables WHERE tenant_id=$1 AND key=$2 FOR UPDATE`, tenantID, key).
			Scan(&c.ID, &c.TenantID, &c.SpaceID, &c.Kind, &c.Key, &c.Title, &c.Description, &c.CurrentVersion, &c.CreatedAt, &c.UpdatedAt)
		if store.IsNoRows(err) {
			c = Callable{TenantID: tenantID, SpaceID: spaceID, Kind: kind, Key: key, Title: title, Description: description}
			err = tx.QueryRow(ctx, `INSERT INTO callables(tenant_id,space_id,kind,key,title,description) VALUES ($1,$2,$3,$4,$5,$6)
				RETURNING id,created_at,updated_at`, tenantID, spaceID, kind, key, title, description).Scan(&c.ID, &c.CreatedAt, &c.UpdatedAt)
			if err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if c.Kind != kind {
			return apperr.New(apperr.CodeConflict, "同 key callable 类型不一致")
		} else if title != "" || description != "" {
			if title == "" {
				title = c.Title
			}
			if description == "" {
				description = c.Description
			}
			_, _ = tx.Exec(ctx, `UPDATE callables SET title=$1,description=$2,updated_at=now() WHERE id=$3`, title, description, c.ID)
		}
		var next int
		if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(version),0)+1 FROM callable_versions WHERE callable_id=$1`, c.ID).Scan(&next); err != nil {
			return err
		}
		status := "draft"
		var publishedAt *time.Time
		if publish {
			status = "published"
			now := time.Now().UTC()
			publishedAt = &now
		}
		err = tx.QueryRow(ctx, `INSERT INTO callable_versions(callable_id,version,status,spec,schema,hash,published_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id,created_at`, c.ID, next, status, specJSON, "{}", hash, publishedAt).Scan(&v.ID, &v.CreatedAt)
		if err != nil {
			return err
		}
		if publish {
			_, _ = tx.Exec(ctx, `UPDATE callable_versions SET status='deprecated' WHERE callable_id=$1 AND version<>$2 AND status='published'`, c.ID, next)
			if _, err := tx.Exec(ctx, `UPDATE callables SET current_version=$1, updated_at=now() WHERE id=$2`, next, c.ID); err != nil {
				return err
			}
			c.CurrentVersion = next
		}
		v.CallableID, v.Version, v.Status, v.Spec, v.Schema, v.Hash, v.PublishedAt = c.ID, next, status, specJSON, json.RawMessage("{}"), hash, publishedAt
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	c.Ref = Ref(c.Kind, c.Key)
	return &c, &v, nil
}

func (s *Service) Publish(ctx context.Context, tenantID, callableID uuid.UUID, version int) (*Callable, error) {
	var c Callable
	err := s.st.Tx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT id,tenant_id,space_id,kind,key,title,description,current_version,created_at,updated_at FROM callables WHERE id=$1 AND tenant_id=$2 FOR UPDATE`, callableID, tenantID).
			Scan(&c.ID, &c.TenantID, &c.SpaceID, &c.Kind, &c.Key, &c.Title, &c.Description, &c.CurrentVersion, &c.CreatedAt, &c.UpdatedAt)
		if store.IsNoRows(err) {
			return apperr.New(apperr.CodeNotFound, "callable 不存在")
		}
		if err != nil {
			return err
		}
		var st string
		if err := tx.QueryRow(ctx, `SELECT status FROM callable_versions WHERE callable_id=$1 AND version=$2`, callableID, version).Scan(&st); err != nil {
			if store.IsNoRows(err) {
				return apperr.New(apperr.CodeNotFound, "版本不存在")
			}
			return err
		}
		_, _ = tx.Exec(ctx, `UPDATE callable_versions SET status='deprecated' WHERE callable_id=$1 AND status='published' AND version<>$2`, callableID)
		if _, err := tx.Exec(ctx, `UPDATE callable_versions SET status='published', published_at=now() WHERE callable_id=$1 AND version=$2`, callableID, version); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE callables SET current_version=$1, updated_at=now() WHERE id=$2`, version, callableID); err != nil {
			return err
		}
		c.CurrentVersion = version
		return nil
	})
	if err != nil {
		return nil, err
	}
	c.Ref = Ref(c.Kind, c.Key)
	return &c, nil
}

func scanCallable(row interface{ Scan(...any) error }) (*Callable, error) {
	var c Callable
	err := row.Scan(&c.ID, &c.TenantID, &c.SpaceID, &c.Kind, &c.Key, &c.Title, &c.Description, &c.CurrentVersion, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return nil, err
	}
	c.Ref = Ref(c.Kind, c.Key)
	return &c, nil
}

// Resolve finds a runnable (published) version by ref.
func (s *Service) Resolve(ctx context.Context, tenantID uuid.UUID, ref string) (*Callable, *Version, error) {
	rp, err := ParseRef(ref)
	if err != nil {
		return nil, nil, err
	}
	c, err := scanCallable(s.st.Pool.QueryRow(ctx, `SELECT id,tenant_id,space_id,kind,key,title,description,current_version,created_at,updated_at FROM callables WHERE tenant_id=$1 AND key=$2 AND kind=$3`, tenantID, rp.Key, rp.Kind))
	if store.IsNoRows(err) {
		return nil, nil, apperr.New(apperr.CodeNotFound, "callable 不存在: "+ref)
	}
	if err != nil {
		return nil, nil, err
	}
	ver := rp.Version
	if ver == 0 {
		ver = c.CurrentVersion
	}
	if ver == 0 {
		return nil, nil, apperr.New(apperr.CodeVersionConflict, "callable 尚未发布: "+ref)
	}
	var v Version
	var spec, schema []byte
	var publishedAt *time.Time
	err = s.st.Pool.QueryRow(ctx, `SELECT id,callable_id,version,status,spec,schema,hash,published_at,created_at FROM callable_versions WHERE callable_id=$1 AND version=$2`, c.ID, ver).
		Scan(&v.ID, &v.CallableID, &v.Version, &v.Status, &spec, &schema, &v.Hash, &publishedAt, &v.CreatedAt)
	if store.IsNoRows(err) {
		return nil, nil, apperr.New(apperr.CodeNotFound, "callable 版本不存在")
	}
	if err != nil {
		return nil, nil, err
	}
	if v.Status != "published" {
		return nil, nil, apperr.New(apperr.CodeVersionConflict, fmt.Sprintf("callable 版本 %d 未发布（状态: %s）", ver, v.Status))
	}
	v.Spec, v.Schema, v.PublishedAt = spec, schema, publishedAt
	return c, &v, nil
}

func (s *Service) ResolveByID(ctx context.Context, tenantID, callableID uuid.UUID, version int) (*Callable, *Version, error) {
	c, err := scanCallable(s.st.Pool.QueryRow(ctx, `SELECT id,tenant_id,space_id,kind,key,title,description,current_version,created_at,updated_at FROM callables WHERE id=$1 AND tenant_id=$2`, callableID, tenantID))
	if store.IsNoRows(err) {
		return nil, nil, apperr.New(apperr.CodeNotFound, "callable 不存在")
	}
	if err != nil {
		return nil, nil, err
	}
	if version == 0 {
		version = c.CurrentVersion
	}
	if version == 0 {
		return nil, nil, apperr.New(apperr.CodeVersionConflict, "callable 尚未发布")
	}
	var v Version
	var spec, schema []byte
	var publishedAt *time.Time
	err = s.st.Pool.QueryRow(ctx, `SELECT id,callable_id,version,status,spec,schema,hash,published_at,created_at FROM callable_versions WHERE callable_id=$1 AND version=$2`, c.ID, version).
		Scan(&v.ID, &v.CallableID, &v.Version, &v.Status, &spec, &schema, &v.Hash, &publishedAt, &v.CreatedAt)
	if store.IsNoRows(err) {
		return nil, nil, apperr.New(apperr.CodeNotFound, "版本不存在")
	}
	if err != nil {
		return nil, nil, err
	}
	v.Spec, v.Schema, v.PublishedAt = spec, schema, publishedAt
	return c, &v, nil
}

func (s *Service) Get(ctx context.Context, tenantID, id uuid.UUID) (*Callable, []Version, error) {
	c, err := scanCallable(s.st.Pool.QueryRow(ctx, `SELECT id,tenant_id,space_id,kind,key,title,description,current_version,created_at,updated_at FROM callables WHERE id=$1 AND tenant_id=$2`, id, tenantID))
	if store.IsNoRows(err) {
		return nil, nil, apperr.New(apperr.CodeNotFound, "callable 不存在")
	}
	if err != nil {
		return nil, nil, err
	}
	rows, err := s.st.Pool.Query(ctx, `SELECT id,callable_id,version,status,spec,schema,hash,published_at,created_at FROM callable_versions WHERE callable_id=$1 ORDER BY version DESC`, id)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var vs []Version
	for rows.Next() {
		var v Version
		var spec, schema []byte
		var pa *time.Time
		if err := rows.Scan(&v.ID, &v.CallableID, &v.Version, &v.Status, &spec, &schema, &v.Hash, &pa, &v.CreatedAt); err != nil {
			return nil, nil, err
		}
		v.Spec, v.Schema, v.PublishedAt = spec, schema, pa
		vs = append(vs, v)
	}
	return c, vs, rows.Err()
}

type CallableSummary struct {
	Callable
	Spec json.RawMessage `json:"spec,omitempty"`
}

func (s *Service) List(ctx context.Context, tenantID uuid.UUID, kind string, spaceID *uuid.UUID) ([]CallableSummary, error) {
	q := `SELECT c.id,c.tenant_id,c.space_id,c.kind,c.key,c.title,c.description,c.current_version,c.created_at,c.updated_at,
		COALESCE(v.spec,'{}'::jsonb) FROM callables c
		LEFT JOIN callable_versions v ON v.callable_id=c.id AND v.version=c.current_version
		WHERE c.tenant_id=$1`
	args := []any{tenantID}
	if kind != "" {
		args = append(args, kind)
		q += fmt.Sprintf(" AND c.kind=$%d", len(args))
	}
	if spaceID != nil {
		args = append(args, *spaceID)
		q += fmt.Sprintf(" AND c.space_id=$%d", len(args))
	}
	q += " ORDER BY c.updated_at DESC"
	rows, err := s.st.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CallableSummary{}
	for rows.Next() {
		var c Callable
		var spec []byte
		if err := rows.Scan(&c.ID, &c.TenantID, &c.SpaceID, &c.Kind, &c.Key, &c.Title, &c.Description, &c.CurrentVersion, &c.CreatedAt, &c.UpdatedAt, &spec); err != nil {
			return nil, err
		}
		c.Ref = Ref(c.Kind, c.Key)
		out = append(out, CallableSummary{Callable: c, Spec: spec})
	}
	return out, rows.Err()
}

// GetSpec returns the version spec of a callable for a specific version.
func (s *Service) GetSpec(ctx context.Context, tenantID, callableID uuid.UUID, version int) (map[string]any, error) {
	_, v, err := s.ResolveByID(ctx, tenantID, callableID, version)
	if err != nil {
		return nil, err
	}
	var spec map[string]any
	_ = json.Unmarshal(v.Spec, &spec)
	return spec, nil
}
