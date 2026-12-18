package authz

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/identity"
	"superwork/internal/store"
)

// Scope is the server-computed data scope used to filter SQL and tool calls.
// It never comes from the prompt or from model output.
type Scope struct {
	TenantID          uuid.UUID            `json:"tenant_id"`
	UserID            uuid.UUID            `json:"user_id"`
	TenantRole        string               `json:"tenant_role"`
	IsTenantAdmin     bool                 `json:"is_tenant_admin"`
	SpaceRoles        map[uuid.UUID]string `json:"-"`
	SpaceIDs          []uuid.UUID          `json:"space_ids"`
	ClassificationMax int                  `json:"classification_max"`
	FieldPolicy       map[string]string    `json:"field_policy"`
}

type cacheEntry struct {
	scope *Scope
	exp   time.Time
}

type Service struct {
	st    *store.Store
	mu    sync.RWMutex
	cache map[uuid.UUID]cacheEntry
}

func New(st *store.Store) *Service {
	return &Service{st: st, cache: make(map[uuid.UUID]cacheEntry)}
}

// Invalidate drops cached scopes for a user (or all when nil).
func (s *Service) Invalidate(userID *uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if userID == nil {
		s.cache = make(map[uuid.UUID]cacheEntry)
		return
	}
	delete(s.cache, *userID)
}

// Scope resolves the data scope from tenant/space memberships.
func (s *Service) Scope(ctx context.Context, p *identity.Principal) (*Scope, error) {
	s.mu.RLock()
	if e, ok := s.cache[p.UserID]; ok && time.Now().Before(e.exp) && e.scope.TenantID == p.TenantID {
		s.mu.RUnlock()
		return e.scope, nil
	}
	s.mu.RUnlock()

	sc := &Scope{
		TenantID:          p.TenantID,
		UserID:            p.UserID,
		TenantRole:        p.TenantRole,
		SpaceRoles:        map[uuid.UUID]string{},
		FieldPolicy:       map[string]string{},
		ClassificationMax: 1,
	}
	sc.IsTenantAdmin = p.TenantRole == "owner" || p.TenantRole == "admin"
	if sc.IsTenantAdmin {
		sc.ClassificationMax = 3
	}
	rows, err := s.st.Pool.Query(ctx, `SELECT sm.space_id, sm.role FROM space_members sm JOIN spaces sp ON sp.id=sm.space_id WHERE sp.tenant_id=$1 AND sm.user_id=$2`, p.TenantID, p.UserID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var sid uuid.UUID
		var role string
		if err := rows.Scan(&sid, &role); err != nil {
			rows.Close()
			return nil, err
		}
		sc.SpaceRoles[sid] = role
	}
	rows.Close()
	if sc.IsTenantAdmin {
		rows, err := s.st.Pool.Query(ctx, `SELECT id FROM spaces WHERE tenant_id=$1`, p.TenantID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var sid uuid.UUID
			if err := rows.Scan(&sid); err != nil {
				rows.Close()
				return nil, err
			}
			sc.SpaceIDs = append(sc.SpaceIDs, sid)
		}
		rows.Close()
	} else {
		for sid := range sc.SpaceRoles {
			sc.SpaceIDs = append(sc.SpaceIDs, sid)
		}
	}
	sort.Slice(sc.SpaceIDs, func(i, j int) bool { return sc.SpaceIDs[i].String() < sc.SpaceIDs[j].String() })
	s.mu.Lock()
	s.cache[p.UserID] = cacheEntry{scope: sc, exp: time.Now().Add(30 * time.Second)}
	s.mu.Unlock()
	return sc, nil
}

// OnSpace checks membership of a space. write=true requires editor/admin.
func (s *Service) OnSpace(ctx context.Context, p *identity.Principal, spaceID uuid.UUID, write bool) error {
	sc, err := s.Scope(ctx, p)
	if err != nil {
		return err
	}
	if sc.IsTenantAdmin {
		return nil
	}
	role, ok := sc.SpaceRoles[spaceID]
	if !ok {
		return apperr.New(apperr.CodeAuthzDenied, "无权访问该空间")
	}
	if write && role == "viewer" {
		return apperr.New(apperr.CodeAuthzDenied, "只读成员不能执行写操作")
	}
	return nil
}

// Check evaluates the OpenFGA-equivalent relation model for an object ref:
// "tenant:<id>", "space:<id>", "dataset:<id>", "document:<id>",
// "agent:<id>", "workflow:<id>", "tool:<id>", "app:<id>".
func (s *Service) Check(ctx context.Context, p *identity.Principal, relation, object string) error {
	parts := strings.SplitN(object, ":", 2)
	if len(parts) != 2 {
		return apperr.New(apperr.CodeAuthzDenied, "非法授权对象")
	}
	typ, idStr := parts[0], parts[1]
	id, err := uuid.Parse(idStr)
	if err != nil {
		return apperr.New(apperr.CodeAuthzDenied, "非法授权对象 ID")
	}
	sc, err := s.Scope(ctx, p)
	if err != nil {
		return err
	}
	switch typ {
	case "tenant":
		if id != p.TenantID {
			return apperr.New(apperr.CodeAuthzDenied, "跨租户访问被拒绝")
		}
		return nil
	case "space":
		return s.OnSpace(ctx, p, id, relation == "writer" || relation == "admin" || relation == "invoker")
	case "dataset":
		var tenantID, spaceID uuid.UUID
		var class int
		var shared bool
		err := s.st.Pool.QueryRow(ctx, `SELECT tenant_id, space_id, classification, shared FROM datasets WHERE id=$1`, id).Scan(&tenantID, &spaceID, &class, &shared)
		if store.IsNoRows(err) {
			return apperr.New(apperr.CodeNotFound, "数据集不存在")
		}
		if err != nil {
			return err
		}
		if tenantID != p.TenantID {
			return apperr.New(apperr.CodeAuthzDenied, "跨租户访问被拒绝")
		}
		if sc.IsTenantAdmin {
			return nil
		}
		if class > sc.ClassificationMax {
			return apperr.New(apperr.CodeAuthzDenied, "数据集密级超出访问范围")
		}
		_, inSpace := sc.SpaceRoles[spaceID]
		if !shared && !inSpace {
			return apperr.New(apperr.CodeAuthzDenied, "无权访问该数据集")
		}
		if relation == "writer" && !inSpace {
			return apperr.New(apperr.CodeAuthzDenied, "只读共享数据集不可写")
		}
		return nil
	case "document":
		var dsID uuid.UUID
		err := s.st.Pool.QueryRow(ctx, `SELECT dataset_id FROM documents WHERE id=$1 AND deleted_at IS NULL`, id).Scan(&dsID)
		if store.IsNoRows(err) {
			return apperr.New(apperr.CodeNotFound, "文档不存在")
		}
		if err != nil {
			return err
		}
		return s.Check(ctx, p, relation, "dataset:"+dsID.String())
	case "app":
		var tenantID, spaceID uuid.UUID
		var status string
		err := s.st.Pool.QueryRow(ctx, `SELECT tenant_id, space_id, status FROM apps WHERE id=$1`, id).Scan(&tenantID, &spaceID, &status)
		if store.IsNoRows(err) {
			return apperr.New(apperr.CodeNotFound, "应用不存在")
		}
		if err != nil {
			return err
		}
		if tenantID != p.TenantID {
			return apperr.New(apperr.CodeAuthzDenied, "跨租户访问被拒绝")
		}
		if sc.IsTenantAdmin {
			return nil
		}
		if relation == "reader" && status == "published" {
			return nil
		}
		return s.OnSpace(ctx, p, spaceID, relation == "writer" || relation == "invoker")
	default:
		// callables: agent/workflow/tool/skill
		var tenantID, spaceID uuid.UUID
		err := s.st.Pool.QueryRow(ctx, `SELECT tenant_id, space_id FROM callables WHERE id=$1 AND kind=$2`, id, typ).Scan(&tenantID, &spaceID)
		if store.IsNoRows(err) {
			return apperr.New(apperr.CodeNotFound, "可调用体不存在")
		}
		if err != nil {
			return err
		}
		if tenantID != p.TenantID {
			return apperr.New(apperr.CodeAuthzDenied, "跨租户访问被拒绝")
		}
		if sc.IsTenantAdmin {
			return nil
		}
		role, ok := sc.SpaceRoles[spaceID]
		if !ok {
			return apperr.New(apperr.CodeAuthzDenied, "无权调用该空间的资源")
		}
		if (relation == "writer" || relation == "invoker") && role == "viewer" {
			return apperr.New(apperr.CodeAuthzDenied, "只读成员不可写或调用")
		}
		return nil
	}
}

// WriteTuple mirrors a relationship into fga_tuples (audit/export).
func (s *Service) WriteTuple(ctx context.Context, tenantID uuid.UUID, subject, relation, object string) error {
	_, err := s.st.Pool.Exec(ctx, `INSERT INTO fga_tuples(tenant_id,subject,relation,object) VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, tenantID, subject, relation, object)
	return err
}

// HasPermission is the coarse RBAC check backed by role_permissions.
func (s *Service) HasPermission(ctx context.Context, role, resource, action string) bool {
	if role == "owner" || role == "admin" || role == "space_admin" {
		return true
	}
	var n int
	err := s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM role_permissions WHERE role=$1 AND (resource=$2 OR resource='*') AND (action=$3 OR action='*')`, role, resource, action).Scan(&n)
	return err == nil && n > 0
}
