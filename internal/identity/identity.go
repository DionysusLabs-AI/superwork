package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"superwork/internal/apperr"
	"superwork/internal/store"
)

type User struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
}

type Tenant struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	Status    string    `json:"status"`
	Plan      string    `json:"plan"`
	CreatedAt time.Time `json:"created_at"`
}

type Space struct {
	ID        uuid.UUID `json:"id"`
	TenantID  uuid.UUID `json:"tenant_id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	CreatedAt time.Time `json:"created_at"`
}

type Principal struct {
	UserID      uuid.UUID
	TenantID    uuid.UUID
	Email       string
	DisplayName string
	TenantRole  string
	APIKeyID    string
	Scopes      []string
	IP          string
}

type Claims struct {
	TenantID string `json:"tid"`
	Email    string `json:"email"`
	Role     string `json:"role"`
	jwt.RegisteredClaims
}

type Service struct {
	st        *store.Store
	jwtSecret []byte
}

func New(st *store.Store, jwtSecret string) *Service {
	return &Service{st: st, jwtSecret: []byte(jwtSecret)}
}

func hashPassword(pw string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	return string(b), err
}

// Bootstrap creates the first tenant/space/admin idempotently.
func (s *Service) Bootstrap(ctx context.Context, tenantName, adminEmail, adminPassword string) error {
	var count int
	if err := s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM tenants`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	pwHash, err := hashPassword(adminPassword)
	if err != nil {
		return err
	}
	return s.st.Tx(ctx, func(tx pgx.Tx) error {
		var tenantID, userID, spaceID uuid.UUID
		slug := "default"
		if err := tx.QueryRow(ctx, `INSERT INTO tenants(name, slug, plan) VALUES ($1,$2,'enterprise') RETURNING id`, tenantName, slug).Scan(&tenantID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO users(email, display_name, password_hash) VALUES ($1,$2,$3) RETURNING id`, strings.ToLower(adminEmail), "管理员", pwHash).Scan(&userID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO memberships(tenant_id,user_id,role) VALUES ($1,$2,'owner')`, tenantID, userID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO spaces(tenant_id,name,slug) VALUES ($1,'默认工作空间','default') RETURNING id`, tenantID).Scan(&spaceID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO space_members(space_id,user_id,role) VALUES ($1,$2,'admin')`, spaceID, userID); err != nil {
			return err
		}
		return nil
	})
}

func (s *Service) Login(ctx context.Context, email, password string) (string, User, uuid.UUID, string, error) {
	var u User
	var pwHash string
	var tenantID uuid.UUID
	var role string
	err := s.st.Pool.QueryRow(ctx, `
		SELECT u.id,u.email,u.display_name,u.status,u.created_at,u.password_hash,m.tenant_id,m.role
		FROM users u JOIN memberships m ON m.user_id=u.id
		WHERE lower(u.email)=lower($1) ORDER BY m.created_at LIMIT 1`, email).
		Scan(&u.ID, &u.Email, &u.DisplayName, &u.Status, &u.CreatedAt, &pwHash, &tenantID, &role)
	if err != nil {
		if store.IsNoRows(err) {
			return "", u, uuid.Nil, "", apperr.New(apperr.CodeUnauthenticated, "邮箱或密码错误")
		}
		return "", u, uuid.Nil, "", err
	}
	if u.Status != "active" {
		return "", u, uuid.Nil, "", apperr.New(apperr.CodeForbidden, "账号已禁用")
	}
	if bcrypt.CompareHashAndPassword([]byte(pwHash), []byte(password)) != nil {
		return "", u, uuid.Nil, "", apperr.New(apperr.CodeUnauthenticated, "邮箱或密码错误")
	}
	tok, err := s.IssueToken(u.ID, tenantID, u.Email, role, 24*time.Hour)
	return tok, u, tenantID, role, err
}

func (s *Service) IssueToken(userID, tenantID uuid.UUID, email, role string, ttl time.Duration) (string, error) {
	now := time.Now()
	claims := Claims{
		TenantID: tenantID.String(),
		Email:    email,
		Role:     role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
			Issuer:    "superwork",
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.jwtSecret)
}

func (s *Service) ParseToken(tokenStr string) (*Principal, error) {
	var claims Claims
	tok, err := jwt.ParseWithClaims(tokenStr, &claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return s.jwtSecret, nil
	})
	if err != nil || !tok.Valid {
		return nil, apperr.New(apperr.CodeUnauthenticated, "令牌无效或已过期")
	}
	uid, err1 := uuid.Parse(claims.Subject)
	tid, err2 := uuid.Parse(claims.TenantID)
	if err1 != nil || err2 != nil {
		return nil, apperr.New(apperr.CodeUnauthenticated, "令牌内容非法")
	}
	return &Principal{
		UserID: uid, TenantID: tid, Email: claims.Email,
		TenantRole: claims.Role, Scopes: []string{"*"},
	}, nil
}

// AuthenticateAPIKey resolves a raw API key (sw_...) into a Principal.
func (s *Service) AuthenticateAPIKey(ctx context.Context, raw string) (*Principal, error) {
	sum := sha256.Sum256([]byte(raw))
	hash := hex.EncodeToString(sum[:])
	var p Principal
	var uid, tid uuid.UUID
	var email, role string
	var scopes []string
	var expires *time.Time
	err := s.st.Pool.QueryRow(ctx, `
		SELECT k.id,k.user_id,k.tenant_id,u.email,m.role,k.scopes,k.expires_at
		FROM api_keys k JOIN users u ON u.id=k.user_id JOIN memberships m ON m.user_id=k.user_id AND m.tenant_id=k.tenant_id
		WHERE k.key_hash=$1`, hash).Scan(&p.APIKeyID, &uid, &tid, &email, &role, &scopes, &expires)
	if err != nil {
		return nil, apperr.New(apperr.CodeUnauthenticated, "API Key 无效")
	}
	if expires != nil && expires.Before(time.Now()) {
		return nil, apperr.New(apperr.CodeUnauthenticated, "API Key 已过期")
	}
	p.UserID, p.TenantID, p.Email, p.TenantRole, p.Scopes = uid, tid, email, role, scopes
	if len(p.Scopes) == 0 {
		p.Scopes = []string{"*"}
	}
	_, _ = s.st.Pool.Exec(ctx, `UPDATE api_keys SET last_used_at=now() WHERE id=$1`, p.APIKeyID)
	return &p, nil
}

func (s *Service) CreateAPIKey(ctx context.Context, p *Principal, name string, scopes []string, expiresAt *time.Time) (string, uuid.UUID, error) {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	raw := "sw_" + hex.EncodeToString(b)
	sum := sha256.Sum256([]byte(raw))
	hash := hex.EncodeToString(sum[:])
	if len(scopes) == 0 {
		scopes = []string{"*"}
	}
	var id uuid.UUID
	err := s.st.Pool.QueryRow(ctx, `INSERT INTO api_keys(tenant_id,user_id,name,key_hash,scopes,expires_at) VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`,
		p.TenantID, p.UserID, name, hash, scopes, expiresAt).Scan(&id)
	return raw, id, err
}

func (s *Service) GetUser(ctx context.Context, id uuid.UUID) (*User, error) {
	var u User
	err := s.st.Pool.QueryRow(ctx, `SELECT id,email,display_name,status,created_at FROM users WHERE id=$1`, id).
		Scan(&u.ID, &u.Email, &u.DisplayName, &u.Status, &u.CreatedAt)
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "用户不存在")
	}
	return &u, err
}

func (s *Service) GetTenant(ctx context.Context, id uuid.UUID) (*Tenant, error) {
	var t Tenant
	err := s.st.Pool.QueryRow(ctx, `SELECT id,name,slug,status,plan,created_at FROM tenants WHERE id=$1`, id).
		Scan(&t.ID, &t.Name, &t.Slug, &t.Status, &t.Plan, &t.CreatedAt)
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "租户不存在")
	}
	return &t, err
}

func (s *Service) ListSpaces(ctx context.Context, p *Principal) ([]Space, error) {
	rows, err := s.st.Pool.Query(ctx, `
		SELECT s.id,s.tenant_id,s.name,s.slug,s.created_at FROM spaces s
		WHERE s.tenant_id=$1 AND (
			EXISTS (SELECT 1 FROM memberships m WHERE m.tenant_id=$1 AND m.user_id=$2 AND m.role IN ('owner','admin'))
			OR EXISTS (SELECT 1 FROM space_members sm WHERE sm.space_id=s.id AND sm.user_id=$2)
		) ORDER BY s.created_at`, p.TenantID, p.UserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Space{}
	for rows.Next() {
		var sp Space
		if err := rows.Scan(&sp.ID, &sp.TenantID, &sp.Name, &sp.Slug, &sp.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

func (s *Service) CreateSpace(ctx context.Context, p *Principal, name, slug string) (*Space, error) {
	if err := s.RequireTenantAdmin(ctx, p); err != nil {
		return nil, err
	}
	if strings.TrimSpace(name) == "" {
		return nil, apperr.New(apperr.CodeValidation, "空间名称不能为空")
	}
	if slug == "" {
		slug = "space-" + uuid.NewString()[:8]
	}
	var sp Space
	err := s.st.Pool.QueryRow(ctx, `INSERT INTO spaces(tenant_id,name,slug) VALUES ($1,$2,$3) RETURNING id,tenant_id,name,slug,created_at`,
		p.TenantID, name, slug).Scan(&sp.ID, &sp.TenantID, &sp.Name, &sp.Slug, &sp.CreatedAt)
	if store.IsUniqueViolation(err) {
		return nil, apperr.New(apperr.CodeConflict, "空间 slug 已存在")
	}
	if err != nil {
		return nil, err
	}
	_, _ = s.st.Pool.Exec(ctx, `INSERT INTO space_members(space_id,user_id,role) VALUES ($1,$2,'admin') ON CONFLICT DO NOTHING`, sp.ID, p.UserID)
	return &sp, nil
}

func (s *Service) RequireTenantAdmin(ctx context.Context, p *Principal) error {
	if p.TenantRole == "owner" || p.TenantRole == "admin" {
		return nil
	}
	return apperr.New(apperr.CodeAuthzDenied, "需要租户管理员权限")
}

func (s *Service) AddSpaceMember(ctx context.Context, p *Principal, spaceID, userID uuid.UUID, role string) error {
	if err := s.RequireTenantAdmin(ctx, p); err != nil {
		return err
	}
	if role != "admin" && role != "editor" && role != "viewer" {
		return apperr.New(apperr.CodeValidation, "非法空间角色")
	}
	var tenantID uuid.UUID
	if err := s.st.Pool.QueryRow(ctx, `SELECT tenant_id FROM spaces WHERE id=$1`, spaceID).Scan(&tenantID); err != nil {
		return apperr.New(apperr.CodeNotFound, "空间不存在")
	}
	if tenantID != p.TenantID {
		return apperr.New(apperr.CodeAuthzDenied, "不能跨租户添加成员")
	}
	_, err := s.st.Pool.Exec(ctx, `INSERT INTO space_members(space_id,user_id,role) VALUES ($1,$2,$3)
		ON CONFLICT (space_id,user_id) DO UPDATE SET role=EXCLUDED.role`, spaceID, userID, role)
	return err
}

func (s *Service) CreateUser(ctx context.Context, p *Principal, email, displayName, password, role string) (*User, error) {
	if err := s.RequireTenantAdmin(ctx, p); err != nil {
		return nil, err
	}
	if len(password) < 8 {
		return nil, apperr.New(apperr.CodeValidation, "密码至少 8 位")
	}
	if role == "" {
		role = "member"
	}
	pwHash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	var u User
	err = s.st.Pool.QueryRow(ctx, `INSERT INTO users(email,display_name,password_hash) VALUES (lower($1),$2,$3) RETURNING id,email,display_name,status,created_at`,
		email, displayName, pwHash).Scan(&u.ID, &u.Email, &u.DisplayName, &u.Status, &u.CreatedAt)
	if store.IsUniqueViolation(err) {
		return nil, apperr.New(apperr.CodeConflict, "邮箱已存在")
	}
	if err != nil {
		return nil, err
	}
	_, err = s.st.Pool.Exec(ctx, `INSERT INTO memberships(tenant_id,user_id,role) VALUES ($1,$2,$3)`, p.TenantID, u.ID, role)
	return &u, err
}

func (s *Service) ListUsers(ctx context.Context, p *Principal) ([]User, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT u.id,u.email,u.display_name,u.status,u.created_at FROM users u
		JOIN memberships m ON m.user_id=u.id WHERE m.tenant_id=$1 ORDER BY u.created_at`, p.TenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Email, &u.DisplayName, &u.Status, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Service) ListSpaceMembers(ctx context.Context, p *Principal, spaceID uuid.UUID) ([]map[string]any, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT sm.user_id, u.email, u.display_name, sm.role FROM space_members sm
		JOIN spaces sp ON sp.id=sm.space_id JOIN users u ON u.id=sm.user_id WHERE sm.space_id=$1 AND sp.tenant_id=$2`, spaceID, p.TenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var uid uuid.UUID
		var email, name, role string
		if err := rows.Scan(&uid, &email, &name, &role); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"user_id": uid, "email": email, "display_name": name, "role": role})
	}
	return out, rows.Err()
}

var ErrNotFound = errors.New("not found")
