package pluginlib

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Options configures a plugin runtime process.
type Options struct {
	Key         string
	Title       string
	Description string
	Version     string
	Token       string
	DSN         string
	SDKURL      string
	UIDir       string
}

// Server is the minimal HTTP runtime shared by official plugins.
type Server struct {
	Key         string
	Title       string
	Description string
	Version     string
	Token       string
	UIDir       string
	Pool        *pgxpool.Pool
	SDK         *SDK
	Mux         *http.ServeMux
}

// Context is the trusted caller context injected by the SuperWork gateway.
type Context struct {
	TenantID string
	UserID   string
	Email    string
	Role     string
	Name     string
	RawToken string
}

type ctxKey struct{}

func ContextFrom(ctx context.Context) *Context {
	v, _ := ctx.Value(ctxKey{}).(*Context)
	return v
}

// NewServer connects to the plugin-owned database, registers /healthz, /manifest
// and /ui/ and returns a server ready for plugin routes. The plugin must call
// EnsureSchema before serving traffic.
func NewServer(o Options) (*Server, error) {
	if o.Token == "" {
		o.Token = "superwork-plugin-token"
	}
	if o.UIDir == "" {
		o.UIDir = "/app/ui"
	}
	if o.SDKURL == "" {
		o.SDKURL = "http://superwork:8080/api/v1/plugin-sdk"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, o.DSN)
	if err != nil {
		return nil, fmt.Errorf("连接数据库失败: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		return nil, fmt.Errorf("数据库不可用: %w", err)
	}
	s := &Server{
		Key: o.Key, Title: o.Title, Description: o.Description, Version: o.Version,
		Token: o.Token, UIDir: o.UIDir, Pool: pool, Mux: http.NewServeMux(),
		SDK: NewSDK(o.SDKURL, o.Key, o.Token),
	}
	s.Mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, 200, map[string]any{"ok": true, "key": s.Key, "version": s.Version})
	})
	s.Mux.HandleFunc("GET /manifest", func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, 200, map[string]any{
			"key": s.Key, "version": s.Version, "title": s.Title, "description": s.Description,
			"permissions": []string{"llm.chat", "doc.parse", "doc.render", "storage", "audit"},
			"ui_entry":    "/index.html",
		})
	})
	s.Mux.Handle("GET /ui/", http.StripPrefix("/ui/", http.FileServer(http.Dir(o.UIDir))))
	return s, nil
}

// Handle registers an authenticated plugin API route. The kernel gateway signs
// the caller context with the plugin token; unauthenticated requests are rejected.
func (s *Server) Handle(method, pattern string, h func(http.ResponseWriter, *http.Request, *Context)) {
	s.Mux.HandleFunc(method+" "+pattern, func(w http.ResponseWriter, r *http.Request) {
		pctx, err := s.authenticate(r)
		if err != nil {
			WriteError(w, 401, "E_UNAUTHENTICATED", err.Error())
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, pctx))
		h(w, r, pctx)
	})
}

func (s *Server) authenticate(r *http.Request) (*Context, error) {
	raw := strings.TrimSpace(r.Header.Get("X-SuperWork-Context"))
	if raw == "" {
		return nil, fmt.Errorf("缺少 SuperWork 上下文")
	}
	claims := jwt.MapClaims{}
	tok, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		if t.Method.Alg() != "HS256" {
			return nil, fmt.Errorf("不支持的签名算法")
		}
		return []byte(s.Token), nil
	}, jwt.WithAudience("plugin:"+s.Key), jwt.WithValidMethods([]string{"HS256"}))
	if err != nil || tok == nil || !tok.Valid {
		return nil, fmt.Errorf("上下文令牌无效或已过期")
	}
	str := func(k string) string {
		v, _ := claims[k].(string)
		return v
	}
	pc := &Context{TenantID: str("tid"), UserID: str("uid"), Email: str("email"), Role: str("role"), Name: str("name"), RawToken: raw}
	if pc.TenantID == "" || pc.UserID == "" {
		return nil, fmt.Errorf("上下文令牌缺少租户或用户")
	}
	return pc, nil
}

// EnsureSchema applies the plugin's DDL (idempotent).
func (s *Server) EnsureSchema(ctx context.Context, sql string) error {
	return EnsureSchema(ctx, s.Pool, sql)
}

// Run starts the HTTP server on PLUGIN_PORT (default 8100).
func (s *Server) Run() error {
	port := EnvOr("PLUGIN_PORT", "8100")
	host := EnvOr("PLUGIN_HOST", "")
	addr := host + ":" + port
	srv := &http.Server{Addr: addr, Handler: s.Mux, ReadHeaderTimeout: 10 * time.Second}
	log.Printf("plugin %s v%s listening on %s", s.Key, s.Version, addr)
	return srv.ListenAndServe()
}

// DetachContext returns a background context that keeps the signed caller
// context (raw token). Use it for plugin-owned background jobs; the kernel
// issues caller tokens valid for 30 minutes.
func DetachContext(ctx context.Context) context.Context {
	if pc := ContextFrom(ctx); pc != nil {
		return context.WithValue(context.Background(), ctxKey{}, pc)
	}
	return context.Background()
}

// DecodeJSONBody is a convenience wrapper for WriteJSON-backed error responses.
func DecodeBodyOrFail(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := DecodeJSON(r, dst); err != nil {
		WriteError(w, 400, "E_VALIDATION", err.Error())
		return false
	}
	return true
}

var _ = io.Discard
var _ = json.Marshal
