package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"superwork/internal/agent"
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
	"superwork/internal/httpapi"
	"superwork/internal/identity"
	"superwork/internal/jobs"
	"superwork/internal/knowledge"
	"superwork/internal/license"
	"superwork/internal/modelgw"
	"superwork/internal/objstore"
	"superwork/internal/plugins"
	"superwork/internal/quota"
	"superwork/internal/registry"
	"superwork/internal/resources"
	"superwork/internal/run"
	"superwork/internal/safety"
	"superwork/internal/sandbox"
	"superwork/internal/store"
	"superwork/internal/toolcenter"
	"superwork/internal/workflow"
	"superwork/web"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("[superwork] ")
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	rootCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 1) database + migrations
	st, err := store.Open(rootCtx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer st.Close()
	if err := st.Migrate(rootCtx); err != nil {
		log.Fatalf("migrate: %v", err)
	}

	// 2) object store (SeaweedFS S3) with startup retry
	var objs *objstore.Store
	for i := 0; ; i++ {
		objs, err = objstore.Open(rootCtx, objstore.Config{Endpoint: cfg.S3Endpoint, AccessKey: cfg.S3AccessKey, SecretKey: cfg.S3SecretKey, Bucket: cfg.S3Bucket, UseSSL: cfg.S3UseSSL})
		if err == nil {
			break
		}
		if i >= 30 {
			log.Fatalf("object store: %v", err)
		}
		log.Printf("waiting for object store (%v)", err)
		time.Sleep(2 * time.Second)
	}

	// 3) domain services
	idSvc := identity.New(st, cfg.JWTSecret)
	if err := idSvc.Bootstrap(rootCtx, cfg.AdminTenant, cfg.AdminEmail, cfg.AdminPassword); err != nil {
		log.Fatalf("bootstrap: %v", err)
	}
	authzSvc := authz.New(st)
	regSvc := registry.New(st)
	credSvc := credential.New(st, cfg.MasterKey)
	mwSvc := modelgw.New(st, credSvc)
	apprSvc := approval.New(st, cfg.ApprovalTTL)
	audSvc := audit.New(st)
	quotaSvc := quota.New(st)
	cacheCli := cache.Open(cfg.ValkeyAddr, cfg.ValkeyPassword)
	defer cacheCli.Close()
	safetySvc := safety.New(st)
	sandboxSvc := sandbox.New(cfg.DataDir+"/sandbox", cfg.EnableBash)
	if cfg.SandboxURL != "" {
		sandboxSvc.ConfigureRemote(cfg.SandboxURL, cfg.SandboxToken)
	} else {
		// Default deployment: code sandbox is disabled until operator runs --profile code.
		sandboxSvc.ConfigureRemote("", "")
	}
	capSvc := capability.New(st, cfg.SandboxURL != "")
	mwSvc.SetCache(cacheCli)
	mwSvc.SetSafety(safetySvc)

	svc := &callable.Services{
		St: st, Registry: regSvc, Authz: authzSvc, Approvals: apprSvc, Audit: audSvc, Quota: quotaSvc,
		Model: mwSvc, Cred: credSvc, HTTPAllowlist: cfg.HTTPAllowlist, PublicURL: cfg.PublicURL, Breaker: callable.NewBreaker(),
		Cache: cacheCli, Safety: safetySvc, Sandbox: sandboxSvc, Obj: objs, DocEngineURL: cfg.DocEngineURL,
	}
	svc.Knowledge = knowledge.New(st, mwSvc, objs, cfg.DocEngineURL)
	invoker := &callable.Invoker{Svc: svc}
	wfSvc := workflow.New(st, svc)
	agSvc := agent.New(st, svc)
	invoker.ExecWorkflow = wfSvc.Execute
	invoker.ExecAgent = agSvc.Execute
	svc.Invoker = invoker

	tcSvc := toolcenter.New(st, regSvc, cfg)
	appsSvc := apps.New(st, cfg, regSvc, authzSvc)
	resSvc := resources.New(st, authzSvc)
	runSvc := run.NewService(st, cfg, idSvc, authzSvc, regSvc, invoker, svc, apprSvc, audSvc)
	runSvc.SetExecutors(wfSvc, agSvc)
	runSvc.SetCapabilities(capSvc)
	evalSvc := eval.New(st, regSvc, runSvc, mwSvc)
	licSvc := license.New(st, cfg.RequireLicense)
	pluginSvc := plugins.New(st, cfg)

	api := httpapi.New(httpapi.Deps{
		Cfg: cfg, St: st, ID: idSvc, Auth: authzSvc, Reg: regSvc, Runs: runSvc, Appr: apprSvc, Aud: audSvc,
		Quota: quotaSvc, Model: mwSvc, Cred: credSvc, Know: svc.Knowledge, TC: tcSvc, Apps: appsSvc, Res: resSvc, Eval: evalSvc, Lic: licSvc, Plugins: pluginSvc,
		Cache: cacheCli, Safety: safetySvc, Obj: objs, Sandbox: sandboxSvc, Caps: capSvc,
	})

	pluginSvc.Start(rootCtx)

	// 4) job worker (PG queue, FOR UPDATE SKIP LOCKED)
	if err := jobs.ResetStale(rootCtx, st, cfg.InstanceID); err != nil {
		log.Printf("reset stale jobs: %v", err)
	}
	worker := jobs.NewWorker(st, cfg.InstanceID, cfg.JobPollInterval, cfg.WorkerConcurrency)
	runSvc.RegisterHandlers(worker)
	worker.Handle("doc.ingest", func(ctx context.Context, payload json.RawMessage) error {
		var p struct {
			DocumentID string `json:"document_id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return nil
		}
		docID, err := uuid.Parse(p.DocumentID)
		if err != nil {
			return nil
		}
		return svc.Knowledge.ProcessDocument(ctx, docID)
	})
	// kb.sync：文档管理上传新版本/回滚后，把关联知识库文档按当前版本重新物化并重建索引
	worker.Handle("kb.sync", func(ctx context.Context, payload json.RawMessage) error {
		var p struct {
			DriveFileID string `json:"drive_file_id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return nil
		}
		driveID, err := uuid.Parse(p.DriveFileID)
		if err != nil {
			return nil
		}
		return svc.Knowledge.SyncDriveFile(ctx, driveID)
	})
	if err := runSvc.RecoverOrphans(rootCtx); err != nil {
		log.Printf("recover orphans: %v", err)
	}
	worker.Start(rootCtx)

	// 5) background sweeper: approval expiry + alert rules
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-rootCtx.Done():
				return
			case <-ticker.C:
				runSvc.ExpireApprovals(rootCtx)
				runSvc.EscalateStaleApprovals(rootCtx, cfg.ApprovalEscalateAfter)
				runSvc.RunDueTriggers(rootCtx)
				resSvc.EvaluateAlerts(rootCtx)
			}
		}
	}()

	// 6) HTTP servers
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.Use(gin.Recovery(), api.Middleware())
	api.RegisterRoutes(engine)
	api.RegisterSPA(engine, web.Dist())
	mainSrv := &http.Server{Addr: cfg.Addr, Handler: engine, ReadHeaderTimeout: 10 * time.Second}
	internalSrv := &http.Server{Addr: cfg.InternalAddr, Handler: api.InternalRouter(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := mainSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("api server: %v", err)
		}
	}()
	go func() {
		if err := internalSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("internal server: %v", err)
		}
	}()
	log.Printf("SuperWork %s listening on %s (internal %s), docengine=%s, zhparser=%v, sandbox=%v", httpapi.Version, cfg.Addr, cfg.InternalAddr, cfg.DocEngineURL, svc.Knowledge.ChineseFTS(), cfg.SandboxURL != "")

	<-rootCtx.Done()
	log.Printf("shutting down...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = mainSrv.Shutdown(shutdownCtx)
	_ = internalSrv.Shutdown(shutdownCtx)
	worker.Stop()
	log.Printf("bye")
}

var _ = pgx.ErrNoRows
