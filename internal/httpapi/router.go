package httpapi

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
)

// RegisterRoutes wires all /api/v1 endpoints.
func (a *API) RegisterRoutes(r *gin.Engine) {
	r.GET("/healthz", a.handleHealthz)
	r.GET("/readyz", a.handleReadyz)

	v1 := r.Group("/api/v1")
	v1.POST("/auth/login", a.handleLogin)
	v1.POST("/auth/password/forgot", a.handleForgotPassword)
	v1.POST("/auth/password/reset", a.handleResetPasswordWithCode)
	v1.POST("/hooks/:app/:trigger", a.handleWebhook)

	// 插件 UI 静态资源（同源 iframe 加载，页面数据仍走鉴权网关）与插件 SDK（插件令牌 + 签名上下文）
	v1.GET("/plugin-ui/:key/*file", a.handlePluginUI)
	v1.POST("/plugin-sdk/llm/chat", a.handlePluginSDKChat)
	v1.POST("/plugin-sdk/docs/parse", a.handlePluginSDKParse)
	v1.POST("/plugin-sdk/docs/page-image", a.handlePluginSDKPageImage)
	v1.PUT("/plugin-sdk/storage/*key", a.handlePluginSDKStoragePut)
	v1.GET("/plugin-sdk/storage/*key", a.handlePluginSDKStorageGet)
	v1.POST("/plugin-sdk/reports/render", a.handlePluginSDKRender)
	v1.POST("/plugin-sdk/audit", a.handlePluginSDKAudit)

	// Public-ish read-only endpoints that still require auth are under the authed group.
	g := v1.Group("")
	g.Use(a.authRequired())
	{
		g.GET("/auth/me", a.handleMe)
		g.POST("/auth/refresh", a.handleRefresh)
		g.PATCH("/auth/preferences", a.handleUpdatePreferences)
		g.POST("/auth/password/change", a.handleChangePassword)
		g.GET("/admin/features", a.handleGetFeatures)
		g.PUT("/admin/features", a.handleUpdateFeatures)
		g.GET("/code/status", a.handleCodeStatus)
		g.POST("/workbench/quick-start", a.handleWorkbenchQuickStart)
		g.POST("/workbench/chat", a.handleWorkbenchChat)
		g.POST("/workbench/attachments", a.handleUploadWorkbenchAttachment)
		g.POST("/workbench/attachments/from-drive", a.handleUploadFromDrive)
		g.GET("/workbench/sessions", a.handleWorkbenchSessions)
		g.PATCH("/workbench/sessions/:id", a.handleUpdateWorkbenchSession)
		g.DELETE("/workbench/sessions/:id", a.handleDeleteWorkbenchSession)
		g.GET("/workbench/skills", a.handleWorkbenchSkills)
		g.GET("/workbench/projects", a.handleListProjects)
		g.POST("/workbench/projects", a.handleCreateProject)
		g.PATCH("/workbench/projects/:id", a.handleUpdateProject)
		g.DELETE("/workbench/projects/:id", a.handleDeleteProject)
		g.POST("/api-keys", a.handleCreateAPIKey)
		g.GET("/api-keys", a.handleListAPIKeys)
		g.DELETE("/api-keys/:id", a.handleDeleteAPIKey)
		g.GET("/notifications", a.handleNotifications)
		g.GET("/roles", a.handleListRoles)

		g.GET("/departments", a.handleListDepartments)
		g.POST("/departments", a.handleCreateDepartment)
		g.DELETE("/departments/:id", a.handleDeleteDepartment)
		g.GET("/departments/:id/members", a.handleListDepartmentMembers)
		g.POST("/departments/:id/members", a.handleAddDepartmentMember)
		g.DELETE("/departments/:id/members/:uid", a.handleRemoveDepartmentMember)
		g.GET("/grants", a.handleListGrants)
		g.POST("/grants", a.handleAddGrant)
		g.DELETE("/grants/:id", a.handleDeleteGrant)
		g.GET("/spaces", a.handleListSpaces)
		g.POST("/spaces", a.handleCreateSpace)
		g.GET("/spaces/:id/members", a.handleListSpaceMembers)
		g.POST("/spaces/:id/members", a.handleAddSpaceMember)
		g.GET("/users", a.handleListUsers)
		g.POST("/users", a.handleCreateUser)
		g.GET("/users/password-resets", a.handleListPasswordResets)
		g.POST("/users/password-resets/:id/resolve", a.handleResolvePasswordReset)
		g.POST("/users/:id/reset-password", a.handleAdminResetPassword)
		g.GET("/system/info", a.handleSystemInfo)

		// orchestration assets
		g.GET("/callables", a.handleListCallables)
		g.POST("/callables", a.handleCreateCallable)
		g.GET("/callables/:id", a.handleGetCallable)
		g.POST("/callables/:id/versions", a.handleAddCallableVersion)
		g.POST("/callables/:id/versions/:v/publish", a.handlePublishCallableVersion)
		g.GET("/agents", a.handleListCallablesFixed("agent"))
		g.GET("/workflows", a.handleListCallablesFixed("workflow"))
		g.GET("/tools", a.handleListTools)
		g.GET("/skills", a.handleListCallablesFixed("skill"))
		g.POST("/skills/import-md", a.handleImportSkillMD)
		g.PATCH("/skills/:id", a.handlePatchSkill)
		g.DELETE("/skills/:id", a.handleDeleteSkill)
		g.PATCH("/tools/:id", a.handlePatchTool)
		g.DELETE("/tools/:id", a.handleDeleteTool)
		g.GET("/workflow-node-types", a.handleWorkflowNodeTypes)
		g.POST("/tools/import-openapi", a.handleImportOpenAPI)
		g.POST("/tools/mcp/connect", a.handleConnectMCP)

		// runs & approvals
		g.POST("/runs", a.handleCreateRun)
		g.GET("/runs", a.handleListRuns)
		g.GET("/runs/:id", a.handleGetRun)
		g.GET("/runs/:id/events", a.handleRunEventsSSE)
		g.GET("/runs/:id/events.json", a.handleListRunEvents)
		g.POST("/runs/:id/steer", a.handleRunSteer)
		g.POST("/runs/:id/cancel", a.handleCancelRun)
		g.POST("/runs/:id/resume", a.handleResumeRun)
		g.POST("/runs/:id/input", a.handleSubmitInput)
		g.POST("/runs/:id/approve", a.handleRunApprove)
		g.POST("/runs/:id/reject", a.handleRunReject)
		g.POST("/runs/:id/replay", a.handleReplayRun)
		g.GET("/runs/:id/artifacts", a.handleListRunArtifacts)
		g.GET("/runs/:id/artifacts/:aid/download", a.handleDownloadRunArtifact)
		g.GET("/approvals", a.handleListApprovals)
		g.GET("/approvals/:id", a.handleGetApproval)
		g.POST("/approvals/:id/decide", a.handleDecideApproval)
		g.POST("/approvals/batch-decide", a.handleBatchDecideApprovals)

		// sessions & portal
		g.GET("/sessions", a.handleListSessions)
		g.GET("/sessions/:id", a.handleGetSession)
		g.GET("/portal/apps", a.handlePortalApps)
		g.POST("/portal/apps/:id/sessions", a.handlePortalCreateSession)
		g.POST("/portal/sessions/:id/messages", a.handlePortalSendMessage)
		g.POST("/portal/chat", a.handlePortalChat)

		// knowledge
		g.GET("/datasets", a.handleListDatasets)
		g.POST("/datasets", a.handleCreateDataset)
		g.GET("/datasets/:id", a.handleGetDataset)
		g.PATCH("/datasets/:id", a.handleUpdateDataset)
		g.DELETE("/datasets/:id", a.handleDeleteDataset)
		g.GET("/datasets/:id/documents", a.handleListDocuments)
		g.POST("/datasets/:id/documents", a.handleUploadDocument)
		g.POST("/datasets/:id/documents/from-drive", a.handleAttachDriveDocument)
		g.GET("/documents/:id", a.handleGetDocument)
		g.GET("/documents/:id/chunks", a.handleListChunks)
		g.PATCH("/documents/:id", a.handleUpdateDocument)
		g.DELETE("/documents/:id", a.handleDeleteDocument)
		g.POST("/documents/:id/reindex", a.handleReindexDocument)
		g.POST("/documents/:id/chunks", a.handleAddChunk)
		g.PATCH("/chunks/:id", a.handleUpdateChunk)
		g.DELETE("/chunks/:id", a.handleDeleteChunk)
		g.POST("/datasets/:id/reindex", a.handleReindexDataset)
		g.POST("/knowledge/search", a.handleKnowledgeSearch)

		// drive (文档管理，接口路径保持 /drive)
		g.GET("/drive/folders", a.handleListDriveFolders)
		g.POST("/drive/folders", a.handleCreateDriveFolder)
		g.PATCH("/drive/folders/:id", a.handleUpdateDriveFolder)
		g.DELETE("/drive/folders/:id", a.handleDeleteDriveFolder)
		g.PATCH("/drive/files/:id", a.handleUpdateDriveFile)
		g.GET("/drive/files/:id/preview", a.handlePreviewDriveFile)
		g.GET("/drive/files", a.handleListDriveFiles)
		g.POST("/drive/files", a.handleUploadDriveFile)
		g.GET("/drive/files/:id/download", a.handleDownloadDriveFile)
		g.DELETE("/drive/files/:id", a.handleDeleteDriveFile)
		g.GET("/drive/files/:id/versions", a.handleListDriveFileVersions)
		g.POST("/drive/files/:id/versions", a.handleUploadDriveFileVersion)
		g.POST("/drive/files/:id/versions/:v/restore", a.handleRestoreDriveFileVersion)
		g.POST("/admin/kb-sync/reconcile", a.handleReconcileKBSync)

		// content safety / builtin tools / pack catalog
		g.GET("/safety/words", a.handleListSafetyWords)
		g.POST("/safety/words", a.handleAddSafetyWord)
		g.DELETE("/safety/words/:id", a.handleDeleteSafetyWord)
		g.POST("/safety/check", a.handleSafetyCheck)
		g.GET("/builtin-tools", a.handleBuiltinTools)

		// 业务插件（注册表、租户启停、数据网关代理）
		g.GET("/plugins", a.handleListPlugins)
		g.PUT("/plugins/:key/tenant", a.handleSetPluginTenant)
		g.POST("/admin/plugins/refresh", a.handleRefreshPlugins)
		g.GET("/admin/plugins", a.handleAdminListPlugins)
		g.POST("/admin/plugins/install", a.handleInstallPlugin)
		g.POST("/admin/plugins/upload", a.handleUploadPlugin)
		g.POST("/admin/plugins/:key/reload", a.handleReloadPlugin)
		g.POST("/admin/plugins/:key/uninstall", a.handleUninstallPlugin)
		g.Any("/plugins/:key/api/*path", a.handlePluginProxy)

		// models
		g.GET("/model-providers", a.handleListProviders)
		g.POST("/model-providers", a.handleCreateProvider)
		g.GET("/model-providers/:id", a.handleGetProvider)
		g.PATCH("/model-providers/:id", a.handleUpdateProvider)
		g.DELETE("/model-providers/:id", a.handleDeleteProvider)
		g.POST("/model-providers/:id/test", a.handleTestProvider)

		// apps
		g.GET("/apps", a.handleListApps)
		g.POST("/apps", a.handleCreateApp)
		g.GET("/apps/:id", a.handleGetApp)
		g.PATCH("/apps/:id", a.handleUpdateApp)
		g.DELETE("/apps/:id", a.handleDeleteApp)
		g.POST("/apps/:id/validate", a.handleValidateApp)
		g.GET("/apps/:id/diff", a.handleDiffApp)
		g.POST("/apps/:id/publish", a.handlePublishApp)
		g.POST("/apps/:id/archive", a.handleArchiveApp)
		g.POST("/apps/:id/optimize-prompt", a.handleOptimizePrompt)
		g.POST("/apps/:id/debug", a.handleDebugApp)
		g.GET("/apps/:id/publications", a.handleAppPublications)
		g.GET("/apps/:id/workflows", a.handleListAppWorkflows)
		g.POST("/apps/:id/workflows", a.handleAddAppWorkflow)
		g.PATCH("/apps/:id/workflows/:wid", a.handleUpdateAppWorkflow)
		g.DELETE("/apps/:id/workflows/:wid", a.handleDeleteAppWorkflow)
		g.GET("/apps/:id/channels", a.handleListChannels)
		g.POST("/apps/:id/channels", a.handleAddChannel)
		g.GET("/apps/:id/triggers", a.handleListTriggers)
		g.POST("/apps/:id/triggers", a.handleAddTrigger)
		g.DELETE("/apps/:id/triggers/:tid", a.handleDeleteTrigger)
		g.GET("/apps/:id/ops", a.handleAppOps)
		g.GET("/templates", a.handleListTemplates)
		g.POST("/templates/:key/install", a.handleInstallTemplate)

		// resources
		g.GET("/memory-stores", a.handleListMemoryStores)
		g.POST("/memory-stores", a.handleCreateMemoryStore)
		g.GET("/memory-stores/:id/items", a.handleListMemoryItems)
		g.POST("/memory-stores/:id/items", a.handleAddMemoryItem)
		g.PATCH("/memory-stores/:id", a.handleUpdateMemoryStore)
		g.DELETE("/memory-stores/:id", a.handleDeleteMemoryStore)
		g.DELETE("/memory-stores/:id/items/:itemId", a.handleDeleteMemoryItem)
		g.GET("/credentials", a.handleListCredentials)
		g.POST("/credentials", a.handleCreateCredential)
		g.PATCH("/credentials/:id", a.handleUpdateCredential)
		g.DELETE("/credentials/:id", a.handleDeleteCredential)
		g.GET("/prompts", a.handleListPrompts)
		g.POST("/prompts", a.handleCreatePrompt)
		g.PATCH("/prompts/:id", a.handleUpdatePrompt)
		g.DELETE("/prompts/:id", a.handleDeletePrompt)

		// eval
		g.GET("/eval-sets", a.handleListEvalSets)
		g.POST("/eval-sets", a.handleCreateEvalSet)
		g.GET("/eval-sets/:id", a.handleGetEvalSet)
		g.GET("/evaluators", a.handleListEvaluators)
		g.POST("/evaluators", a.handleCreateEvaluator)
		g.GET("/eval-tasks", a.handleListEvalTasks)
		g.POST("/eval-tasks", a.handleCreateEvalTask)
		g.POST("/eval-tasks/:id/run", a.handleRunEvalTask)
		g.GET("/eval-runs/:id", a.handleGetEvalRun)

		// ops & governance
		g.GET("/usage", a.handleUsageTotals)
		g.GET("/usage/summary", a.handleUsageSummary)
		g.GET("/audit", a.handleAuditList)
		g.GET("/audit/verify", a.handleAuditVerify)
		g.GET("/audit/report", a.handleAuditReport)
		g.GET("/audit/export", a.handleAuditExport)
		g.GET("/logs/operations", a.handleAuditList)
		g.GET("/quota-policies", a.handleGetQuotaPolicies)
		g.PUT("/quota-policies", a.handlePutQuotaPolicy)
		g.GET("/alert-rules", a.handleListAlertRules)
		g.POST("/alert-rules", a.handleCreateAlertRule)
		g.GET("/alerts", a.handleListAlerts)

		// license
		g.POST("/license/activate", a.handleActivateLicense)
		g.GET("/license/status", a.handleLicenseStatus)
		g.GET("/handoff/:token", a.handleHandoff)
	}
}

// RegisterSPA serves the embedded web console with history-API fallback.
func (a *API) RegisterSPA(r *gin.Engine, webFS fs.FS) {
	if webFS == nil {
		return
	}
	fileServer := http.FileServer(http.FS(webFS))
	r.NoRoute(func(c *gin.Context) {
		p := c.Request.URL.Path
		if strings.HasPrefix(p, "/api/") {
			c.JSON(404, gin.H{"error": map[string]any{"code": "E_NOT_FOUND", "message": "接口不存在"}})
			return
		}
		name := strings.TrimPrefix(p, "/")
		// index.html must be served directly: http.FileServer would 301 /index.html -> ./
		if name == "" || name == "index.html" {
			idx, err := webFS.Open("index.html")
			if err != nil {
				c.String(404, "SuperWork web console not built")
				return
			}
			defer idx.Close()
			data, _ := io.ReadAll(idx)
			c.Header("Cache-Control", "no-cache")
			c.Data(200, "text/html; charset=utf-8", data)
			return
		}
		f, err := webFS.Open(name)
		if err != nil {
			idx, e2 := webFS.Open("index.html")
			if e2 != nil {
				c.String(404, "SuperWork web console not built")
				return
			}
			defer idx.Close()
			data, _ := io.ReadAll(idx)
			c.Data(200, "text/html; charset=utf-8", data)
			return
		}
		f.Close()
		if strings.HasSuffix(name, ".html") {
			c.Header("Cache-Control", "no-cache")
		} else if strings.HasPrefix(name, "assets/") {
			c.Header("Cache-Control", "public, max-age=31536000, immutable")
		}
		c.Request.URL.Path = "/" + name
		fileServer.ServeHTTP(c.Writer, c.Request)
	})
}

func (a *API) handleHealthz(c *gin.Context) {
	c.JSON(200, gin.H{"status": "ok", "version": Version, "service": "superwork"})
}

func (a *API) handleReadyz(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	comp := map[string]any{}
	ready := true
	if err := a.st.Pool.Ping(ctx); err != nil {
		comp["postgres"] = map[string]any{"ok": false, "error": err.Error()}
		ready = false
	} else {
		comp["postgres"] = map[string]any{"ok": true}
	}
	deURL := strings.TrimRight(a.cfg.DocEngineURL, "/") + "/healthz"
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, deURL, nil)
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		comp["docengine"] = map[string]any{"ok": false, "error": err.Error()}
	} else {
		resp.Body.Close()
		comp["docengine"] = map[string]any{"ok": resp.StatusCode < 300}
	}
	status := "ok"
	if a.cache != nil {
		vok := a.cache.Healthy(ctx)
		comp["valkey"] = map[string]any{"ok": vok}
	}
	if !ready {
		status = "unavailable"
	}
	code := 200
	if !ready {
		code = 503
	}
	c.JSON(code, gin.H{"status": status, "version": Version, "components": comp})
}

// InternalRouter serves /healthz, /readyz and Prometheus /metrics on the internal port.
func (a *API) InternalRouter() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.GET("/healthz", a.handleHealthz)
	r.GET("/readyz", a.handleReadyz)
	r.GET("/metrics", a.handleMetrics)
	return r
}

func (a *API) handleMetrics(c *gin.Context) {
	var active, total, succeeded, failed int
	_ = a.st.Pool.QueryRow(c.Request.Context(), `SELECT count(*) FILTER (WHERE status IN ('queued','running','waiting_approval','waiting_input')), count(*), count(*) FILTER (WHERE status='succeeded'), count(*) FILTER (WHERE status='failed') FROM runs`).Scan(&active, &total, &succeeded, &failed)
	var toolCalls, tokens int64
	_ = a.st.Pool.QueryRow(c.Request.Context(), `SELECT COALESCE(SUM(qty) FILTER (WHERE kind='tool_calls'),0), COALESCE(SUM(qty) FILTER (WHERE kind='model_tokens'),0) FROM usage_ledger`).Scan(&toolCalls, &tokens)
	var b strings.Builder
	fmt.Fprintf(&b, "# HELP superwork_build_info Build information\n# TYPE superwork_build_info gauge\nsuperwork_build_info{version=%q} 1\n", Version)
	fmt.Fprintf(&b, "# HELP superwork_http_requests_total Total HTTP requests handled\n# TYPE superwork_http_requests_total counter\nsuperwork_http_requests_total %d\n", atomic.LoadUint64(&a.reqCount))
	fmt.Fprintf(&b, "# HELP superwork_runs Active runs\n# TYPE superwork_runs gauge\nsuperwork_runs_active %d\n", active)
	valkeyUp := 0
	if a.cache != nil {
		if a.cache.Healthy(c.Request.Context()) {
			valkeyUp = 1
		}
	}
	fmt.Fprintf(&b, "superwork_runs_total{status=\"succeeded\"} %d\nsuperwork_runs_total{status=\"failed\"} %d\nsuperwork_runs_total{status=\"all\"} %d\n", succeeded, failed, total)
	// note: valkey_up reflects rate-limit cache health
	fmt.Fprintf(&b, "# TYPE superwork_valkey_up gauge\nsuperwork_valkey_up %d\n", valkeyUp)
	fmt.Fprintf(&b, "# TYPE superwork_tool_calls_total counter\nsuperwork_tool_calls_total %d\n# TYPE superwork_model_tokens_total counter\nsuperwork_model_tokens_total %d\n", toolCalls, tokens)
	fmt.Fprintf(&b, "# TYPE superwork_license_mode gauge\nsuperwork_license_mode{require_license=\"%t\"} 1\n", a.cfg.RequireLicense)
	c.Data(200, "text/plain; version=0.0.4; charset=utf-8", []byte(b.String()))
}
