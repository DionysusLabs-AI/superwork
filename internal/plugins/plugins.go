package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"superwork/internal/apperr"
	"superwork/internal/config"
	"superwork/internal/identity"
	"superwork/internal/store"
)

// Plugin is a registered code-first plugin (registry row). Runtime processes are
// owned by plugin-daemon; the kernel never connects to plugin processes directly.
type Plugin struct {
	Key         string         `json:"key"`
	Version     string         `json:"version"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	BaseURL     string         `json:"-"`
	Token       string         `json:"-"`
	Status      string         `json:"status"`
	Manifest    map[string]any `json:"manifest,omitempty"`
	Enabled     bool           `json:"enabled"`
}

// AdminPlugin is one row of the plugin management page.
type AdminPlugin struct {
	Key              string    `json:"key"`
	Version          string    `json:"version"`
	Title            string    `json:"title"`
	Description      string    `json:"description"`
	Status           string    `json:"status"`
	Installed        bool      `json:"installed"`
	Enabled          bool      `json:"enabled"`
	Healthy          bool      `json:"healthy"`
	PackageAvailable bool      `json:"package_available"`
	Source           string    `json:"source,omitempty"`
	BaseURL          string    `json:"-"`
	Permissions      []string  `json:"permissions"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// Service owns the plugin registry and talks to plugin-daemon for package
// installation, process lifecycle, health and proxying.
type Service struct {
	st        *store.Store
	cfg       *config.Config
	daemonURL string
	hc        *http.Client
}

func New(st *store.Store, cfg *config.Config) *Service {
	url := strings.TrimRight(strings.TrimSpace(cfg.PluginDaemonURL), "/")
	if url == "" {
		url = "http://plugin-daemon:8300"
	}
	return &Service{st: st, cfg: cfg, daemonURL: url, hc: &http.Client{Timeout: 90 * time.Second}}
}

func (s *Service) DaemonBase() string { return s.daemonURL }
func (s *Service) Token() string      { return s.cfg.PluginToken }

// ---------- daemon wire types ----------

type daemonPackage struct {
	Key            string   `json:"key"`
	Version        string   `json:"version"`
	Title          string   `json:"title"`
	Description    string   `json:"description"`
	Permissions    []string `json:"permissions"`
	Source         string   `json:"source"`
	Versions       []string `json:"versions"`
	BundledVersion string   `json:"bundled_version"`
	Installed      bool     `json:"installed"`
	RunningVersion string   `json:"running_version"`
	Healthy        bool     `json:"healthy"`
}

type daemonManifest struct {
	Key         string   `json:"key"`
	Version     string   `json:"version"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Permissions []string `json:"permissions"`
}

type daemonResult struct {
	Plugin          daemonManifest `json:"plugin"`
	Healthy         bool           `json:"healthy"`
	Upgraded        bool           `json:"upgraded"`
	PreviousVersion string         `json:"previous_version"`
}

func (s *Service) daemonReq(ctx context.Context, method, path string, body io.Reader, contentType string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.daemonURL+path, body)
	if err != nil {
		return nil, apperr.New(apperr.CodeValidation, "插件守护进程地址非法: "+err.Error())
	}
	req.Header.Set("X-Daemon-Token", s.cfg.PluginToken)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := s.hc.Do(req)
	if err != nil {
		return nil, apperr.New(apperr.CodePluginUnavailable, "插件守护进程不可用: "+err.Error()).WithHTTP(502)
	}
	return resp, nil
}

func daemonError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &e) == nil && e.Error.Message != "" {
		return apperr.New(apperr.CodeValidation, e.Error.Message)
	}
	msg := strings.TrimSpace(string(raw))
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return apperr.New(apperr.CodePluginUnavailable, fmt.Sprintf("plugin-daemon status %d: %s", resp.StatusCode, msg)).WithHTTP(502)
}

func (s *Service) fetchDaemonPackages(ctx context.Context) ([]daemonPackage, error) {
	resp, err := s.daemonReq(ctx, http.MethodGet, "/packages", nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, daemonError(resp)
	}
	var out struct {
		Items []daemonPackage `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if out.Items == nil {
		out.Items = []daemonPackage{}
	}
	return out.Items, nil
}

func (s *Service) daemonInstall(ctx context.Context, key, version string) (*daemonResult, error) {
	payload, _ := json.Marshal(map[string]any{"key": key, "version": version})
	resp, err := s.daemonReq(ctx, http.MethodPost, "/install", bytes.NewReader(payload), "application/json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, daemonError(resp)
	}
	var res daemonResult
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	return &res, nil
}

// ---------- registry writes ----------

func (s *Service) upsertInstalled(ctx context.Context, m daemonManifest) error {
	if m.Permissions == nil {
		m.Permissions = []string{}
	}
	manifestRaw, _ := json.Marshal(map[string]any{
		"key": m.Key, "version": m.Version, "title": m.Title, "description": m.Description, "permissions": m.Permissions,
	})
	_, err := s.st.Pool.Exec(ctx, `INSERT INTO plugins(key,version,title,description,base_url,token,manifest,status,updated_at)
		VALUES ($1,$2,$3,$4,'daemon',$5,$6::jsonb,'enabled',now())
		ON CONFLICT (key) DO UPDATE SET version=EXCLUDED.version, title=EXCLUDED.title, description=EXCLUDED.description,
			base_url='daemon', token=EXCLUDED.token, manifest=EXCLUDED.manifest, status='enabled', updated_at=now()`,
		m.Key, m.Version, m.Title, m.Description, s.cfg.PluginToken, string(manifestRaw))
	return err
}

// Start syncs enabled plugins with plugin-daemon in the background, retrying
// until every known package is installed and healthy.
func (s *Service) Start(ctx context.Context) {
	go func() {
		deadline := time.Now().Add(10 * time.Minute)
		for {
			failed := s.Refresh(ctx)
			if len(failed) == 0 {
				var n int
				_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM plugins WHERE status='enabled'`).Scan(&n)
				log.Printf("plugins registered: %d", n)
				return
			}
			if time.Now().After(deadline) {
				for k, e := range failed {
					log.Printf("plugin %s registration pending: %v", k, e)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
		}
	}()
}

// Refresh reconciles the registry with plugin-daemon: packages present in
// daemon are installed for missing/enabled rows; uninstalled rows are skipped.
func (s *Service) Refresh(ctx context.Context) map[string]error {
	failed := map[string]error{}
	pkgs, err := s.fetchDaemonPackages(ctx)
	if err != nil {
		failed["plugin-daemon"] = err
		return failed
	}
	seen := map[string]bool{}
	for _, pkg := range pkgs {
		seen[pkg.Key] = true
		var status string
		qerr := s.st.Pool.QueryRow(ctx, `SELECT status FROM plugins WHERE key=$1`, pkg.Key).Scan(&status)
		if qerr != nil && qerr != pgx.ErrNoRows {
			failed[pkg.Key] = qerr
			continue
		}
		if qerr == nil && status == "uninstalled" {
			continue
		}
		res, ierr := s.daemonInstall(ctx, pkg.Key, "")
		if ierr != nil {
			failed[pkg.Key] = ierr
			continue
		}
		if uerr := s.upsertInstalled(ctx, res.Plugin); uerr != nil {
			failed[pkg.Key] = uerr
		}
	}
	// Enabled registry rows whose package is missing from the daemon are reported as failed.
	rows, qerr := s.st.Pool.Query(ctx, `SELECT key FROM plugins WHERE status='enabled'`)
	if qerr == nil {
		defer rows.Close()
		for rows.Next() {
			var key string
			if rows.Scan(&key) == nil && !seen[key] {
				failed[key] = fmt.Errorf("插件守护进程中未找到安装包")
			}
		}
	}
	return failed
}

// InstallByKey reinstalls a known plugin from its stored or bundled package.
func (s *Service) InstallByKey(ctx context.Context, key string) (*Plugin, bool, string, error) {
	res, err := s.daemonInstall(ctx, key, "")
	if err != nil {
		return nil, false, "", err
	}
	if err := s.upsertInstalled(ctx, res.Plugin); err != nil {
		return nil, false, "", err
	}
	p, err := s.Get(ctx, key)
	return p, res.Upgraded, res.PreviousVersion, err
}

// UploadInstall uploads a .swpkg package to plugin-daemon and registers the plugin.
func (s *Service) UploadInstall(ctx context.Context, filename string, data []byte) (*Plugin, bool, string, error) {
	if len(data) == 0 {
		return nil, false, "", apperr.New(apperr.CodeValidation, "安装包为空")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.daemonURL+"/install-package", bytes.NewReader(data))
	if err != nil {
		return nil, false, "", err
	}
	req.Header.Set("X-Daemon-Token", s.cfg.PluginToken)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Package-Name", filename)
	resp, err := s.hc.Do(req)
	if err != nil {
		return nil, false, "", apperr.New(apperr.CodePluginUnavailable, "插件守护进程不可用: "+err.Error()).WithHTTP(502)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, false, "", daemonError(resp)
	}
	var res daemonResult
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, false, "", apperr.New(apperr.CodePluginUnavailable, "解析安装结果失败: "+err.Error()).WithHTTP(502)
	}
	if err := s.upsertInstalled(ctx, res.Plugin); err != nil {
		return nil, false, "", err
	}
	p, err := s.Get(ctx, res.Plugin.Key)
	return p, res.Upgraded, res.PreviousVersion, err
}

// Reload asks the daemon to restart the plugin with the newest available package
// version (upgrade when the version differs).
func (s *Service) Reload(ctx context.Context, key string) (*Plugin, string, bool, error) {
	if pl, err := s.Get(ctx, key); err != nil {
		return nil, "", false, err
	} else if pl.Status != "enabled" {
		return nil, pl.Version, false, apperr.New(apperr.CodeConflict, "插件尚未安装，请先安装")
	}
	resp, err := s.daemonReq(ctx, http.MethodPost, "/upgrade/"+key, nil, "")
	if err != nil {
		return nil, "", false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, "", false, daemonError(resp)
	}
	var res daemonResult
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, "", false, err
	}
	if err := s.upsertInstalled(ctx, res.Plugin); err != nil {
		return nil, "", false, err
	}
	p, err := s.Get(ctx, key)
	return p, res.PreviousVersion, res.Upgraded, err
}

// Uninstall stops the plugin process, marks the registry row uninstalled and
// clears tenant enablement. Packages and plugin data are retained.
func (s *Service) Uninstall(ctx context.Context, key string) error {
	if _, err := s.Get(ctx, key); err != nil {
		return err
	}
	resp, err := s.daemonReq(ctx, http.MethodPost, "/uninstall/"+key, nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotFound {
		return daemonError(resp)
	}
	if _, err := s.st.Pool.Exec(ctx, `UPDATE plugins SET status='uninstalled', updated_at=now() WHERE key=$1`, key); err != nil {
		return err
	}
	_, err = s.st.Pool.Exec(ctx, `DELETE FROM plugin_tenants WHERE plugin_key=$1`, key)
	return err
}

// ---------- registry reads ----------

// ListForTenant lists installed plugins with the tenant's enablement flag.
func (s *Service) ListForTenant(ctx context.Context, tenantID uuid.UUID) ([]Plugin, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT p.key,p.version,p.title,p.description,p.base_url,p.token,p.status,p.manifest,
		COALESCE(pt.enabled, true)
		FROM plugins p LEFT JOIN plugin_tenants pt ON pt.plugin_key=p.key AND pt.tenant_id=$1
		WHERE p.status='enabled' ORDER BY p.created_at, p.key`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Plugin{}
	for rows.Next() {
		var p Plugin
		var manifest []byte
		if err := rows.Scan(&p.Key, &p.Version, &p.Title, &p.Description, &p.BaseURL, &p.Token, &p.Status, &manifest, &p.Enabled); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(manifest, &p.Manifest)
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListForAdmin returns every known plugin with daemon health and package availability.
func (s *Service) ListForAdmin(ctx context.Context, tenantID uuid.UUID) ([]AdminPlugin, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT p.key,p.version,p.title,p.description,p.status,p.manifest,p.updated_at,
		COALESCE(pt.enabled, true)
		FROM plugins p LEFT JOIN plugin_tenants pt ON pt.plugin_key=p.key AND pt.tenant_id=$1
		ORDER BY p.created_at, p.key`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminPlugin{}
	for rows.Next() {
		var p AdminPlugin
		var manifestRaw []byte
		if err := rows.Scan(&p.Key, &p.Version, &p.Title, &p.Description, &p.Status, &manifestRaw, &p.UpdatedAt, &p.Enabled); err != nil {
			return nil, err
		}
		var manifest map[string]any
		_ = json.Unmarshal(manifestRaw, &manifest)
		p.Permissions = []string{}
		if arr, ok := manifest["permissions"].([]any); ok {
			for _, x := range arr {
				if sv, ok := x.(string); ok {
					p.Permissions = append(p.Permissions, sv)
				}
			}
		}
		p.Installed = p.Status == "enabled"
		if !p.Installed {
			p.Enabled = false
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	daemonMap := map[string]daemonPackage{}
	if pkgs, perr := s.fetchDaemonPackages(ctx); perr == nil {
		for _, pk := range pkgs {
			daemonMap[pk.Key] = pk
		}
	}
	for i := range out {
		if pk, ok := daemonMap[out[i].Key]; ok {
			out[i].PackageAvailable = true
			out[i].Source = pk.Source
			out[i].Healthy = out[i].Installed && pk.Installed && pk.Healthy && pk.RunningVersion == out[i].Version
		}
	}
	return out, nil
}

func (s *Service) Get(ctx context.Context, key string) (*Plugin, error) {
	var p Plugin
	var manifest []byte
	err := s.st.Pool.QueryRow(ctx, `SELECT key,version,title,description,base_url,token,status,manifest FROM plugins WHERE key=$1`, key).
		Scan(&p.Key, &p.Version, &p.Title, &p.Description, &p.BaseURL, &p.Token, &p.Status, &manifest)
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "插件不存在: "+key)
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(manifest, &p.Manifest)
	return &p, nil
}

// TenantEnabled checks that the tenant has not disabled the plugin (default enabled).
func (s *Service) TenantEnabled(ctx context.Context, tenantID uuid.UUID, key string) (bool, error) {
	var enabled bool
	err := s.st.Pool.QueryRow(ctx, `SELECT COALESCE((SELECT enabled FROM plugin_tenants WHERE tenant_id=$1 AND plugin_key=$2), true)`, tenantID, key).Scan(&enabled)
	if err != nil {
		if err == pgx.ErrNoRows {
			return true, nil
		}
		return false, err
	}
	return enabled, nil
}

func (s *Service) SetTenantEnabled(ctx context.Context, tenantID uuid.UUID, key string, enabled bool) error {
	pl, err := s.Get(ctx, key)
	if err != nil {
		return err
	}
	if pl.Status != "enabled" {
		return apperr.New(apperr.CodeConflict, "插件尚未安装，请先安装")
	}
	_, err = s.st.Pool.Exec(ctx, `INSERT INTO plugin_tenants(tenant_id, plugin_key, enabled) VALUES ($1,$2,$3)
		ON CONFLICT (tenant_id, plugin_key) DO UPDATE SET enabled=EXCLUDED.enabled`, tenantID, key, enabled)
	return err
}

// ---------- signed caller context ----------

type contextClaims struct {
	TenantID string `json:"tid"`
	UserID   string `json:"uid"`
	Email    string `json:"email"`
	Role     string `json:"role"`
	Name     string `json:"name,omitempty"`
	jwt.RegisteredClaims
}

// SignContext mints a short-lived HS256 JWT bound to one plugin audience.
func (s *Service) SignContext(p *Plugin, pr *identity.Principal) (string, error) {
	now := time.Now()
	claims := contextClaims{
		TenantID: pr.TenantID.String(), UserID: pr.UserID.String(), Email: pr.Email, Role: pr.TenantRole, Name: pr.DisplayName,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: "superwork", Subject: pr.UserID.String(), Audience: jwt.ClaimStrings{"plugin:" + p.Key},
			IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(30 * time.Minute)),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(p.Token))
}

// CallerContext is the verified identity extracted from a plugin context token.
type CallerContext struct {
	TenantID string
	UserID   string
	Email    string
	Role     string
	Name     string
	Expires  int64
}

// ParseContext verifies a context JWT for the given plugin.
func (s *Service) ParseContext(p *Plugin, raw string) (*CallerContext, error) {
	claims := contextClaims{}
	tok, err := jwt.ParseWithClaims(raw, &claims, func(t *jwt.Token) (any, error) {
		if t.Method.Alg() != "HS256" {
			return nil, fmt.Errorf("unsupported alg")
		}
		return []byte(p.Token), nil
	}, jwt.WithAudience("plugin:"+p.Key), jwt.WithValidMethods([]string{"HS256"}))
	if err != nil || tok == nil || !tok.Valid {
		return nil, apperr.New(apperr.CodeUnauthenticated, "插件上下文令牌无效")
	}
	if claims.TenantID == "" || claims.UserID == "" {
		return nil, apperr.New(apperr.CodeUnauthenticated, "插件上下文令牌缺少租户或用户")
	}
	exp := int64(0)
	if claims.ExpiresAt != nil {
		exp = claims.ExpiresAt.Unix()
	}
	return &CallerContext{TenantID: claims.TenantID, UserID: claims.UserID, Email: claims.Email, Role: claims.Role, Name: claims.Name, Expires: exp}, nil
}
