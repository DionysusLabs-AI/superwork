package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"superwork/internal/agent"
	"superwork/internal/apperr"
	"superwork/internal/approval"
	"superwork/internal/apps"
	"superwork/internal/audit"
	"superwork/internal/authz"
	"superwork/internal/cache"
	"superwork/internal/callable"
	"superwork/internal/capability"
	"superwork/internal/config"
	"superwork/internal/credential"
	"superwork/internal/eval"
	"superwork/internal/identity"
	"superwork/internal/knowledge"
	"superwork/internal/license"
	"superwork/internal/mailer"
	"superwork/internal/modelgw"
	"superwork/internal/objstore"
	plugreg "superwork/internal/plugins"
	"superwork/internal/quota"
	"superwork/internal/registry"
	"superwork/internal/resources"
	"superwork/internal/run"
	"superwork/internal/safety"
	"superwork/internal/sandbox"
	"superwork/internal/store"
	"superwork/internal/toolcenter"
	"superwork/internal/workflow"
)

const Version = "1.0.0"

type API struct {
	cfg      *config.Config
	st       *store.Store
	id       *identity.Service
	auth     *authz.Service
	reg      *registry.Service
	runs     *run.Service
	appr     *approval.Service
	aud      *audit.Service
	quota    *quota.Service
	mw       *modelgw.Service
	cred     *credential.Service
	know     *knowledge.Service
	tc       *toolcenter.Service
	apps     *apps.Service
	res      *resources.Service
	eval     *eval.Service
	lic      *license.Service
	plugins  *plugreg.Service
	cache    *cache.Client
	safety   *safety.Service
	obj      *objstore.Store
	sandbox  *sandbox.Service
	caps     *capability.Service
	mail     *mailer.Mailer
	reqCount uint64
	pluginHC *http.Client
}

type Deps struct {
	Cfg     *config.Config
	St      *store.Store
	ID      *identity.Service
	Auth    *authz.Service
	Reg     *registry.Service
	Runs    *run.Service
	Appr    *approval.Service
	Aud     *audit.Service
	Quota   *quota.Service
	Model   *modelgw.Service
	Cred    *credential.Service
	Know    *knowledge.Service
	TC      *toolcenter.Service
	Apps    *apps.Service
	Res     *resources.Service
	Eval    *eval.Service
	Lic     *license.Service
	Plugins *plugreg.Service
	Cache   *cache.Client
	Safety  *safety.Service
	Obj     *objstore.Store
	Sandbox *sandbox.Service
	Caps    *capability.Service
}

func New(d Deps) *API {
	return &API{cfg: d.Cfg, st: d.St, id: d.ID, auth: d.Auth, reg: d.Reg, runs: d.Runs, appr: d.Appr, aud: d.Aud, quota: d.Quota, mw: d.Model, cred: d.Cred, know: d.Know, tc: d.TC, apps: d.Apps, res: d.Res, eval: d.Eval, lic: d.Lic, plugins: d.Plugins, cache: d.Cache, safety: d.Safety, obj: d.Obj, sandbox: d.Sandbox, caps: d.Caps, pluginHC: &http.Client{Timeout: 10 * time.Minute, Transport: &http.Transport{ResponseHeaderTimeout: 10 * time.Minute, IdleConnTimeout: 90 * time.Second}}, mail: mailer.New(d.Cfg.SMTPHost, d.Cfg.SMTPPort, d.Cfg.SMTPUser, d.Cfg.SMTPPass, d.Cfg.SMTPFrom, d.Cfg.SMTPTLS)}
}

func (a *API) Middleware() gin.HandlerFunc { return a.middleware() }

// ---------- middleware & helpers ----------

func (a *API) middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		atomic.AddUint64(&a.reqCount, 1)
		rid := c.GetHeader("X-Request-Id")
		if rid == "" {
			rid = uuid.NewString()
		}
		c.Header("X-Request-Id", rid)
		c.Set("request_id", rid)
		c.Next()
	}
}

func (a *API) authRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		p, err := a.authenticate(c)
		if err != nil {
			a.fail(c, err)
			c.Abort()
			return
		}
		c.Set("principal", p)
		c.Next()
	}
}

func (a *API) authenticate(c *gin.Context) (*identity.Principal, error) {
	authzHeader := c.GetHeader("Authorization")
	if strings.HasPrefix(strings.ToLower(authzHeader), "bearer ") {
		tok := strings.TrimSpace(authzHeader[7:])
		p, err := a.id.ParseToken(tok)
		if err != nil {
			return nil, err
		}
		var ok bool
		if qerr := a.st.Pool.QueryRow(c.Request.Context(), `SELECT EXISTS (
			SELECT 1 FROM memberships m JOIN tenants t ON t.id=m.tenant_id JOIN users u ON u.id=m.user_id
			WHERE m.user_id=$1 AND m.tenant_id=$2 AND m.status='active' AND t.status='active' AND u.status='active')`, p.UserID, p.TenantID).Scan(&ok); qerr != nil || !ok {
			return nil, apperr.New(apperr.CodeUnauthenticated, "会话所属租户或账号已失效，请重新登录")
		}
		p.IP = c.ClientIP()
		return p, nil
	}
	if key := c.GetHeader("X-API-Key"); key != "" {
		p, err := a.id.AuthenticateAPIKey(c.Request.Context(), key)
		if err != nil {
			return nil, err
		}
		p.IP = c.ClientIP()
		return p, nil
	}
	return nil, apperr.New(apperr.CodeUnauthenticated, "缺少认证信息")
}

func principal(c *gin.Context) *identity.Principal {
	v, _ := c.Get("principal")
	p, _ := v.(*identity.Principal)
	if p == nil {
		return &identity.Principal{}
	}
	return p
}

func (a *API) fail(c *gin.Context, err error) {
	ae := apperr.Wrap(err)
	if ae.HTTP == 0 {
		ae.HTTP = statusFor(ae.Code)
	}
	if rid, ok := c.Get("request_id"); ok {
		ae.RequestID, _ = rid.(string)
	}
	if ae.Message == "" {
		ae.Message = ae.Code
	}
	c.AbortWithStatusJSON(ae.HTTP, gin.H{"error": ae})
}

func statusFor(code string) int {
	switch code {
	case apperr.CodeUnauthenticated:
		return 401
	case apperr.CodeForbidden, apperr.CodeAuthzDenied, apperr.CodeLicenseLimit, apperr.CodePackSignature, apperr.CodeFeatureDisabled, apperr.CodeSandboxDisabled:
		return 403
	case apperr.CodeValidation, apperr.CodeSchema, apperr.CodePackRequires:
		return 400
	case apperr.CodeExecFailed:
		return 422
	case apperr.CodeNotFound:
		return 404
	case apperr.CodeConflict, apperr.CodeVersionConflict:
		return 409
	case apperr.CodeQuotaExceeded, apperr.CodeModelRateLimit:
		return 429
	case apperr.CodeLicenseInvalid, apperr.CodeLicenseExpired:
		return 402
	case apperr.CodeModelUnavailable:
		return 503
	default:
		return 500
	}
}

func bind(c *gin.Context, dst any) bool {
	if err := c.ShouldBindJSON(dst); err != nil {
		ae := apperr.New(apperr.CodeValidation, "请求体解析失败: "+err.Error())
		c.AbortWithStatusJSON(400, gin.H{"error": ae})
		return false
	}
	return true
}

func parseID(c *gin.Context, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(name))
	if err != nil {
		ae := apperr.New(apperr.CodeValidation, "非法 ID: "+name)
		c.AbortWithStatusJSON(400, gin.H{"error": ae})
		return uuid.Nil, false
	}
	return id, true
}

func (a *API) audit(c *gin.Context, action, resource, resourceID, result string, meta map[string]any) {
	p := principal(c)
	if a.aud == nil || p.TenantID == uuid.Nil {
		return
	}
	_ = a.aud.Log(c.Request.Context(), audit.LogInput{TenantID: p.TenantID, Actor: p.Email, Action: action, Resource: resource, ResourceID: resourceID, Result: result, IP: p.IP, Meta: meta})
}

func okList(c *gin.Context, items any) { c.JSON(200, gin.H{"items": items}) }

// ---------- auth / identity ----------

func (a *API) handleLogin(c *gin.Context) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !bind(c, &in) {
		return
	}
	tok, user, tenantID, role, err := a.id.Login(c.Request.Context(), in.Email, in.Password)
	if err != nil {
		a.fail(c, err)
		return
	}
	tenant, _ := a.id.GetTenant(c.Request.Context(), tenantID)
	p := &identity.Principal{UserID: user.ID, TenantID: tenantID, Email: user.Email, DisplayName: user.DisplayName, TenantRole: role, IP: c.ClientIP()}
	spaces, _ := a.id.ListSpaces(c.Request.Context(), p)
	var caps any
	if a.caps != nil {
		if cv, cerr := a.caps.Resolve(c.Request.Context(), user.ID, tenantID); cerr == nil {
			caps = cv
		}
	}
	_ = a.aud.Log(c.Request.Context(), audit.LogInput{TenantID: tenantID, Actor: user.Email, Action: "auth.login", Resource: "user", ResourceID: user.ID.String(), IP: c.ClientIP()})
	c.JSON(200, gin.H{"access_token": tok, "token_type": "Bearer", "expires_in": 86400, "user": user, "tenant": tenant, "role": role, "spaces": spaces, "capabilities": caps})
}

func (a *API) handleMe(c *gin.Context) {
	p := principal(c)
	user, _ := a.id.GetUser(c.Request.Context(), p.UserID)
	tenant, _ := a.id.GetTenant(c.Request.Context(), p.TenantID)
	spaces, _ := a.id.ListSpaces(c.Request.Context(), p)
	scope, _ := a.auth.Scope(c.Request.Context(), p)
	var caps any
	if a.caps != nil {
		if cv, cerr := a.caps.Resolve(c.Request.Context(), p.UserID, p.TenantID); cerr == nil {
			caps = cv
		}
	}
	c.JSON(200, gin.H{"user": user, "tenant": tenant, "role": p.TenantRole, "spaces": spaces, "scope": scope, "capabilities": caps})
}

func (a *API) handleRefresh(c *gin.Context) {
	p := principal(c)
	tok, err := a.id.IssueToken(p.UserID, p.TenantID, p.Email, p.TenantRole, 24*time.Hour)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, gin.H{"access_token": tok, "token_type": "Bearer", "expires_in": 86400})
}

func (a *API) handleListSpaces(c *gin.Context) {
	spaces, err := a.id.ListSpaces(c.Request.Context(), principal(c))
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, spaces)
}

func (a *API) handleCreateSpace(c *gin.Context) {
	var in struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
	}
	if !bind(c, &in) {
		return
	}
	sp, err := a.id.CreateSpace(c.Request.Context(), principal(c), in.Name, in.Slug)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "space.create", "space", sp.ID.String(), "ok", map[string]any{"name": sp.Name})
	c.JSON(201, sp)
}

func (a *API) handleListSpaceMembers(c *gin.Context) {
	spaceID, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.auth.OnSpace(c.Request.Context(), p, spaceID, false); err != nil {
		a.fail(c, err)
		return
	}
	items, err := a.id.ListSpaceMembers(c.Request.Context(), p, spaceID)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleAddSpaceMember(c *gin.Context) {
	spaceID, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		UserID string `json:"user_id"`
		Email  string `json:"email"`
		Role   string `json:"role"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	uid, _ := uuid.Parse(in.UserID)
	if uid == uuid.Nil && in.Email != "" {
		_ = a.st.Pool.QueryRow(c.Request.Context(), `SELECT id FROM users WHERE lower(email)=lower($1)`, in.Email).Scan(&uid)
	}
	if uid == uuid.Nil {
		a.fail(c, apperr.New(apperr.CodeValidation, "用户不存在"))
		return
	}
	if err := a.id.AddSpaceMember(c.Request.Context(), p, spaceID, uid, in.Role); err != nil {
		a.fail(c, err)
		return
	}
	a.auth.Invalidate(&uid)
	if err := a.auth.WriteTuple(c.Request.Context(), p.TenantID, "user:"+uid.String(), "member", "space:"+spaceID.String()); err == nil {
		// mirror only
	}
	a.audit(c, "space.member.add", "space", spaceID.String(), "ok", map[string]any{"user_id": uid, "role": in.Role})
	c.JSON(201, gin.H{"ok": true})
}

func (a *API) handleListUsers(c *gin.Context) {
	items, err := a.id.ListUsers(c.Request.Context(), principal(c))
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleCreateUser(c *gin.Context) {
	var in struct {
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
		Role        string `json:"role"`
	}
	if !bind(c, &in) {
		return
	}
	u, err := a.id.CreateUser(c.Request.Context(), principal(c), in.Email, in.DisplayName, in.Password, in.Role)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "user.create", "user", u.ID.String(), "ok", map[string]any{"email": u.Email})
	c.JSON(201, u)
}

func (a *API) handleForgotPassword(c *gin.Context) {
	var in struct {
		Email string `json:"email"`
		Note  string `json:"note"`
	}
	if !bind(c, &in) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if email == "" {
		a.fail(c, apperr.New(apperr.CodeValidation, "请输入邮箱"))
		return
	}
	// 已配置内网 SMTP：发送一次性验证码，员工自助重置
	if a.mail != nil && a.mail.Enabled() {
		name, code, err := a.id.CreatePasswordResetCode(c.Request.Context(), email)
		if err != nil {
			a.fail(c, err)
			return
		}
		if code != "" {
			if serr := a.mail.SendPasswordReset(c.Request.Context(), email, name, code, 10*time.Minute, a.cfg.PublicURL); serr != nil {
				// 邮件发送失败：回退为管理员审批，避免暴露内部错误细节
				_ = a.id.RequestPasswordReset(c.Request.Context(), email, in.Note)
				c.JSON(200, gin.H{"ok": true, "delivery": "admin", "message": "邮件服务暂时不可用，已转为向租户管理员提交重置申请。请联系管理员在「权限管理 → 密码重置申请」中处理。"})
				return
			}
		}
		// 统一返回，避免暴露邮箱是否已注册
		c.JSON(200, gin.H{"ok": true, "delivery": "email", "message": "如果该邮箱已注册，重置验证码已发送至邮箱，10 分钟内有效，请查收邮件（注意垃圾邮件箱）。"})
		return
	}
	// 未配置 SMTP：回退管理员审批流程
	if err := a.id.RequestPasswordReset(c.Request.Context(), email, in.Note); err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, gin.H{
		"ok":       true,
		"delivery": "admin",
		"message":  "如果该邮箱已注册，重置申请已提交给租户管理员。请联系管理员在「权限管理 → 密码重置申请」中处理，或让管理员直接重置密码。",
	})
}

func (a *API) handleResetPasswordWithCode(c *gin.Context) {
	var in struct {
		Email       string `json:"email"`
		Code        string `json:"code"`
		NewPassword string `json:"new_password"`
	}
	if !bind(c, &in) {
		return
	}
	if err := a.id.ResetPasswordWithCode(c.Request.Context(), in.Email, in.Code, in.NewPassword); err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleChangePassword(c *gin.Context) {
	var in struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	if err := a.id.ChangePassword(c.Request.Context(), p, in.OldPassword, in.NewPassword); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "auth.password.change", "user", p.UserID.String(), "ok", nil)
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleListPasswordResets(c *gin.Context) {
	items, err := a.id.ListPasswordResetRequests(c.Request.Context(), principal(c))
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleResolvePasswordReset(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Action      string `json:"action"`
		NewPassword string `json:"new_password"`
		Note        string `json:"note"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	if err := a.id.ResolvePasswordReset(c.Request.Context(), p, id, in.Action, in.NewPassword, in.Note); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "user.password.reset.resolve", "user", id.String(), "ok", map[string]any{"action": in.Action})
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleAdminResetPassword(c *gin.Context) {
	uid, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		NewPassword string `json:"new_password"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	if err := a.id.AdminResetPassword(c.Request.Context(), p, uid, in.NewPassword); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "user.password.reset", "user", uid.String(), "ok", nil)
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleCreateAPIKey(c *gin.Context) {
	var in struct {
		Name      string     `json:"name"`
		Scopes    []string   `json:"scopes"`
		ExpiresAt *time.Time `json:"expires_at"`
	}
	if !bind(c, &in) {
		return
	}
	raw, id, err := a.id.CreateAPIKey(c.Request.Context(), principal(c), in.Name, in.Scopes, in.ExpiresAt)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(201, gin.H{"id": id, "key": raw, "note": "请妥善保存，该 key 仅显示一次"})
}

// requestCtx returns the request context.
func (a *API) ctx(c *gin.Context) context.Context { return c.Request.Context() }

var _ = errors.As
var _ = callable.DefaultBudget
var _ = workflow.NodeTypes
var _ = agent.New
var _ = http.StatusOK
