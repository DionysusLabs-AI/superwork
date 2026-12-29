package httpapi

import (
	"fmt"
	"io"
	"mime/multipart"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/apps"
	"superwork/internal/knowledge"
	"superwork/internal/modelgw"
)

// ---------- datasets & documents ----------

func (a *API) handleListDatasets(c *gin.Context) {
	p := principal(c)
	scope, err := a.auth.Scope(c.Request.Context(), p)
	if err != nil {
		a.fail(c, err)
		return
	}
	var spaceID *uuid.UUID
	if s := c.Query("space_id"); s != "" {
		if id, err := uuid.Parse(s); err == nil {
			spaceID = &id
		}
	}
	items, err := a.know.ListDatasets(c.Request.Context(), scope, spaceID)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleCreateDataset(c *gin.Context) {
	var in struct {
		SpaceID         string         `json:"space_id"`
		Name            string         `json:"name"`
		Description     string         `json:"description"`
		Classification  int            `json:"classification"`
		EmbeddingModel  string         `json:"embedding_model"`
		ChunkPolicy     map[string]any `json:"chunk_policy"`
		Shared          bool           `json:"shared"`
		Visibility      string         `json:"visibility"`
		OwnerDeptID     string         `json:"owner_dept_id"`
		RetrievalPolicy map[string]any `json:"retrieval_policy"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	spaceID := uuid.Nil
	if in.SpaceID != "" {
		id, err := uuid.Parse(in.SpaceID)
		if err != nil {
			a.fail(c, apperr.New(apperr.CodeValidation, "space_id 非法"))
			return
		}
		spaceID = id
	} else {
		var err error
		spaceID, err = a.defaultSpace(c)
		if err != nil {
			a.fail(c, err)
			return
		}
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, spaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	var ownerDept *uuid.UUID
	if strings.TrimSpace(in.OwnerDeptID) != "" {
		if did, derr := uuid.Parse(strings.TrimSpace(in.OwnerDeptID)); derr == nil {
			ownerDept = &did
		}
	}
	if in.Visibility == "dept" && ownerDept == nil {
		ownerDept = a.userPrimaryDept(c.Request.Context(), p.TenantID, p.UserID)
	}
	ds, err := a.know.CreateDataset(c.Request.Context(), p.TenantID, spaceID, p.UserID, in.Name, in.Description, in.Classification, in.EmbeddingModel, in.ChunkPolicy, in.Shared, in.Visibility, ownerDept, in.RetrievalPolicy)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "dataset.create", "dataset", ds.ID.String(), "ok", map[string]any{"name": ds.Name})
	c.JSON(201, ds)
}

func (a *API) handleGetDataset(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	scope, serr := a.auth.Scope(c.Request.Context(), p)
	if serr != nil {
		a.fail(c, serr)
		return
	}
	ds, err := a.know.GetDataset(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	if !knowledge.DatasetVisible(scope, ds) || ds.Classification > scope.ClassificationMax {
		a.fail(c, apperr.New(apperr.CodeAuthzDenied, "无权访问该知识库"))
		return
	}
	c.JSON(200, ds)
}

func (a *API) handleUpdateDataset(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.auth.Check(c.Request.Context(), p, "writer", "dataset:"+id.String()); err != nil {
		a.fail(c, err)
		return
	}
	var in struct {
		SpaceID         *string        `json:"space_id"`
		Name            *string        `json:"name"`
		Description     *string        `json:"description"`
		Classification  *int           `json:"classification"`
		EmbeddingModel  *string        `json:"embedding_model"`
		ChunkPolicy     map[string]any `json:"chunk_policy"`
		Shared          *bool          `json:"shared"`
		Enabled         *bool          `json:"enabled"`
		Visibility      *string        `json:"visibility"`
		OwnerDeptID     *string        `json:"owner_dept_id"`
		RetrievalPolicy map[string]any `json:"retrieval_policy"`
	}
	if !bind(c, &in) {
		return
	}
	var spaceID *uuid.UUID
	if in.SpaceID != nil {
		if sid, err := uuid.Parse(*in.SpaceID); err == nil {
			spaceID = &sid
		}
	}
	var ownerDept *uuid.UUID
	if in.OwnerDeptID != nil && strings.TrimSpace(*in.OwnerDeptID) != "" {
		if did, derr := uuid.Parse(strings.TrimSpace(*in.OwnerDeptID)); derr == nil {
			ownerDept = &did
		}
	}
	if in.Visibility != nil && *in.Visibility == "dept" && ownerDept == nil {
		if cur, gerr := a.know.GetDataset(c.Request.Context(), p.TenantID, id); gerr == nil {
			ownerDept = cur.OwnerDeptID
		}
		if ownerDept == nil {
			ownerDept = a.userPrimaryDept(c.Request.Context(), p.TenantID, p.UserID)
		}
	}
	ds, err := a.know.UpdateDataset(c.Request.Context(), p.TenantID, id, spaceID, in.Name, in.Description, in.Classification, in.EmbeddingModel, in.ChunkPolicy, in.Shared, in.Visibility, ownerDept, in.RetrievalPolicy, in.Enabled)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "dataset.update", "dataset", id.String(), "ok", nil)
	if in.Classification != nil {
		// 知识库密级下调后，关联的文档管理文件密级高于知识库的文档自动停用
		_, _ = a.st.Pool.Exec(c.Request.Context(), `UPDATE documents d SET enabled=false, updated_at=now()
			FROM drive_files f WHERE d.drive_file_id=f.id AND d.dataset_id=$1 AND d.deleted_at IS NULL
			  AND d.enabled AND f.classification > $2`, id, *in.Classification)
	}
	c.JSON(200, ds)
}

func (a *API) handleDeleteDataset(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.auth.Check(c.Request.Context(), p, "writer", "dataset:"+id.String()); err != nil {
		a.fail(c, err)
		return
	}
	force := c.Query("force") == "true"
	if err := a.know.DeleteDataset(c.Request.Context(), p.TenantID, id, force); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "dataset.delete", "dataset", id.String(), "ok", nil)
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleUploadDocument(c *gin.Context) {
	dsID, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.auth.Check(c.Request.Context(), p, "writer", "dataset:"+dsID.String()); err != nil {
		a.fail(c, err)
		return
	}
	fh, err := c.FormFile("file")
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeValidation, "缺少上传文件字段 file"))
		return
	}
	if fh.Size > 60<<20 {
		a.fail(c, apperr.New(apperr.CodeValidation, "文件超过 60MB 上限"))
		return
	}
	f, err := fh.Open()
	if err != nil {
		a.fail(c, err)
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 60<<20))
	if err != nil {
		a.fail(c, err)
		return
	}
	mime := fh.Header.Get("Content-Type")
	if mime == "" {
		mime = guessMime(fh.Filename)
	}
	doc, dedup, err := a.know.UploadDocument(c.Request.Context(), p.TenantID, dsID, p.UserID, fh.Filename, mime, data)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "document.upload", "document", doc.ID.String(), "ok", map[string]any{"filename": doc.Filename, "size": len(data), "dedup": dedup})
	c.JSON(201, gin.H{"document": doc, "deduplicated": dedup})
}

// handleAttachDriveDocument links an existing 文档管理 file into the dataset (no copy).
func (a *API) handleAttachDriveDocument(c *gin.Context) {
	dsID, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		DriveFileID string `json:"drive_file_id"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	ctx := c.Request.Context()
	if err := a.auth.Check(ctx, p, "writer", "dataset:"+dsID.String()); err != nil {
		a.fail(c, err)
		return
	}
	dfID, err := uuid.Parse(strings.TrimSpace(in.DriveFileID))
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeValidation, "drive_file_id 非法"))
		return
	}
	if _, err := a.know.GetDataset(ctx, p.TenantID, dsID); err != nil {
		a.fail(c, err)
		return
	}
	var spaceID uuid.UUID
	var visibility string
	var ownerDept, uploadedBy *uuid.UUID
	var classification int
	if err := a.st.Pool.QueryRow(ctx, `SELECT space_id,visibility,owner_dept_id,uploaded_by,classification FROM drive_files WHERE id=$1 AND tenant_id=$2`, dfID, p.TenantID).
		Scan(&spaceID, &visibility, &ownerDept, &uploadedBy, &classification); err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "文档不存在"))
		return
	}
	scope, serr := a.auth.Scope(ctx, p)
	if serr != nil {
		a.fail(c, serr)
		return
	}
	if !driveVisible(scope, visibility, ownerDept, uploadedBy, spaceID, "drive_file", dfID) || classification > scope.ClassificationMax {
		a.fail(c, apperr.New(apperr.CodeAuthzDenied, "无权访问该文档"))
		return
	}
	doc, already, err := a.know.AttachDriveDocument(ctx, p.TenantID, dsID, dfID, p.UserID)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "document.attach_drive", "document", doc.ID.String(), "ok", map[string]any{"drive_file_id": dfID.String(), "already_linked": already})
	c.JSON(201, gin.H{"document": doc, "already_linked": already})
}

func guessMime(filename string) string {
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, ".pdf"):
		return "application/pdf"
	case strings.HasSuffix(lower, ".docx"):
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case strings.HasSuffix(lower, ".xlsx"):
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case strings.HasSuffix(lower, ".pptx"):
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	case strings.HasSuffix(lower, ".md"):
		return "text/markdown"
	case strings.HasSuffix(lower, ".html"), strings.HasSuffix(lower, ".htm"):
		return "text/html"
	default:
		return "text/plain"
	}
}

func (a *API) handleListDocuments(c *gin.Context) {
	dsID, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.auth.Check(c.Request.Context(), p, "reader", "dataset:"+dsID.String()); err != nil {
		a.fail(c, err)
		return
	}
	docs, err := a.know.ListDocuments(c.Request.Context(), p.TenantID, dsID)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, docs)
}

func (a *API) handleGetDocument(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.auth.Check(c.Request.Context(), p, "reader", "document:"+id.String()); err != nil {
		a.fail(c, err)
		return
	}
	doc, err := a.know.GetDocument(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, doc)
}

func (a *API) handleListChunks(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.auth.Check(c.Request.Context(), p, "reader", "document:"+id.String()); err != nil {
		a.fail(c, err)
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	items, err := a.know.ListChunksFull(c.Request.Context(), p.TenantID, id, limit)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleDeleteDocument(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.auth.Check(c.Request.Context(), p, "writer", "document:"+id.String()); err != nil {
		a.fail(c, err)
		return
	}
	if err := a.know.DeleteDocument(c.Request.Context(), p.TenantID, id); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "document.delete", "document", id.String(), "ok", nil)
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleKnowledgeSearch(c *gin.Context) {
	var in knowledge.SearchRequest
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	scope, err := a.auth.Scope(c.Request.Context(), p)
	if err != nil {
		a.fail(c, err)
		return
	}
	res, err := a.know.Search(c.Request.Context(), scope, in)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, res)
}

// ---------- models ----------

func (a *API) handleListProviders(c *gin.Context) {
	items, err := a.mw.ListProviders(c.Request.Context(), principal(c).TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleCreateProvider(c *gin.Context) {
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	var in modelgw.ProviderInput
	if !bind(c, &in) {
		return
	}
	prov, err := a.mw.CreateProvider(c.Request.Context(), p.TenantID, in)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "model.create", "model_provider", prov.ID.String(), "ok", map[string]any{"key": prov.Key, "kind": prov.Kind})
	c.JSON(201, prov)
}

func (a *API) handleGetProvider(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	prov, err := a.mw.GetProvider(c.Request.Context(), principal(c).TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, prov)
}

func (a *API) handleUpdateProvider(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	var in modelgw.ProviderInput
	if !bind(c, &in) {
		return
	}
	prov, err := a.mw.UpdateProvider(c.Request.Context(), p.TenantID, id, in)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, prov)
}

func (a *API) handleDeleteProvider(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	if err := a.mw.DeleteProvider(c.Request.Context(), p.TenantID, id); err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleTestProvider(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	res, err := a.mw.Test(c.Request.Context(), principal(c).TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, res)
}

// ---------- apps ----------

func (a *API) handleListApps(c *gin.Context) {
	p := principal(c)
	scope, err := a.auth.Scope(c.Request.Context(), p)
	if err != nil {
		a.fail(c, err)
		return
	}
	var spaceID *uuid.UUID
	if s := c.Query("space_id"); s != "" {
		if id, err := uuid.Parse(s); err == nil {
			spaceID = &id
		}
	}
	items, err := a.apps.ListApps(c.Request.Context(), scope, spaceID, c.Query("status"), c.Query("kind"))
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleCreateApp(c *gin.Context) {
	var in apps.AppInput
	if !bind(c, &in) {
		return
	}
	app, err := a.apps.CreateApp(c.Request.Context(), principal(c), in)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "app.create", "app", app.ID.String(), "ok", map[string]any{"key": app.Key, "kind": app.Kind})
	c.JSON(201, app)
}

func (a *API) handleGetApp(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	app, err := a.apps.GetApp(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, app.SpaceID, false); err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, app)
}

func (a *API) handleUpdateApp(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in apps.AppPatch
	if !bind(c, &in) {
		return
	}
	app, err := a.apps.UpdateApp(c.Request.Context(), principal(c), id, in)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "app.update", "app", id.String(), "ok", nil)
	c.JSON(200, app)
}

func (a *API) handleValidateApp(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	app, err := a.apps.GetApp(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, app.SpaceID, false); err != nil {
		a.fail(c, err)
		return
	}
	issues, err := a.apps.Validate(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, gin.H{"valid": len(issues) == 0, "issues": issues})
}

func (a *API) handleDiffApp(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	app, err := a.apps.GetApp(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, app.SpaceID, false); err != nil {
		a.fail(c, err)
		return
	}
	diff, err := a.apps.Diff(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, diff)
}

func (a *API) handlePublishApp(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	app, err := a.apps.GetApp(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, app.SpaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	issues, err := a.apps.Validate(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	if len(issues) > 0 {
		a.fail(c, apperr.New(apperr.CodeValidation, "发布前校验未通过").WithDetails(map[string]any{"issues": issues}).WithHTTP(422))
		return
	}
	codeApproval := a.appNeedsCodeApproval(c.Request.Context(), p.TenantID, app)
	if a.cfg.AppPublishApproval || codeApproval {
		summary := fmt.Sprintf("发布应用 %s（版本 %d）", app.Name, app.PublishedVersion+1)
		if codeApproval {
			summary = fmt.Sprintf("发布含代码执行能力的应用 %s（版本 %d）", app.Name, app.PublishedVersion+1)
		}
		ap, aerr := a.appr.Create(c.Request.Context(), p.TenantID, "app_publish", "app", id.String(), summary, map[string]any{"app_id": id.String(), "draft_hash": app.DraftHash, "code_approval_required": codeApproval}, &p.UserID, "always")
		if aerr != nil {
			a.fail(c, aerr)
			return
		}
		a.audit(c, "app.publish.request", "app", id.String(), "pending", map[string]any{"approval_id": ap.ID})
		c.JSON(202, gin.H{"status": "pending_approval", "approval": ap})
		return
	}
	updated, err := a.apps.PublishNow(c.Request.Context(), p.TenantID, id, p.UserID, nil)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "app.publish", "app", id.String(), "ok", map[string]any{"version": updated.PublishedVersion})
	c.JSON(200, updated)
}

func (a *API) handleArchiveApp(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	app, err := a.apps.GetApp(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, app.SpaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	if a.cfg.AppPublishApproval {
		ap, aerr := a.appr.Create(c.Request.Context(), p.TenantID, "app_archive", "app", id.String(), fmt.Sprintf("下架应用 %s", app.Name), map[string]any{"app_id": id.String()}, &p.UserID, "always")
		if aerr != nil {
			a.fail(c, aerr)
			return
		}
		c.JSON(202, gin.H{"status": "pending_approval", "approval": ap})
		return
	}
	updated, err := a.apps.ArchiveNow(c.Request.Context(), p.TenantID, id, p.UserID, nil)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, updated)
}

func (a *API) handleDeleteApp(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.apps.DeleteApp(c.Request.Context(), p, id); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "app.delete", "app", id.String(), "ok", nil)
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleAppPublications(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	items, err := a.apps.ListPublications(c.Request.Context(), principal(c).TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleListAppWorkflows(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	items, err := a.apps.ListAppWorkflows(c.Request.Context(), principal(c).TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleAddAppWorkflow(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Tags        []string `json:"tags"`
		CallableRef string   `json:"callable_ref"`
		WorkflowID  string   `json:"workflow_id"`
		Enabled     *bool    `json:"enabled"`
	}
	if !bind(c, &in) {
		return
	}
	var wfID *uuid.UUID
	if in.WorkflowID != "" {
		if u, err := uuid.Parse(in.WorkflowID); err == nil {
			wfID = &u
		}
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	wid, err := a.apps.AddAppWorkflow(c.Request.Context(), principal(c), id, in.Name, in.Description, in.Tags, in.CallableRef, wfID, enabled)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(201, gin.H{"id": wid})
}

func (a *API) handleUpdateAppWorkflow(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	wid, ok := parseID(c, "wid")
	if !ok {
		return
	}
	var in struct {
		Enabled     *bool    `json:"enabled"`
		Name        *string  `json:"name"`
		Description *string  `json:"description"`
		Tags        []string `json:"tags"`
	}
	if !bind(c, &in) {
		return
	}
	if err := a.apps.UpdateAppWorkflow(c.Request.Context(), principal(c), id, wid, in.Enabled, in.Name, in.Description, in.Tags); err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleDeleteAppWorkflow(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	wid, ok := parseID(c, "wid")
	if !ok {
		return
	}
	if err := a.apps.DeleteAppWorkflow(c.Request.Context(), principal(c), id, wid); err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleListChannels(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	items, err := a.apps.ListChannels(c.Request.Context(), principal(c).TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleAddChannel(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Kind   string         `json:"kind"`
		Name   string         `json:"name"`
		Config map[string]any `json:"config"`
	}
	if !bind(c, &in) {
		return
	}
	cid, err := a.apps.AddChannel(c.Request.Context(), principal(c), id, in.Kind, in.Name, in.Config)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(201, gin.H{"id": cid})
}

func (a *API) handleListTriggers(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	items, err := a.apps.ListTriggers(c.Request.Context(), principal(c).TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleAddTrigger(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Kind   string         `json:"kind"`
		Name   string         `json:"name"`
		Config map[string]any `json:"config"`
	}
	if !bind(c, &in) {
		return
	}
	tid, err := a.apps.AddTrigger(c.Request.Context(), principal(c), id, in.Kind, in.Name, in.Config)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(201, gin.H{"id": tid})
}

func (a *API) handleDeleteTrigger(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	tid, ok := parseID(c, "tid")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.apps.DeleteTrigger(c.Request.Context(), p, id, tid); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "app.trigger.delete", "app", id.String(), "ok", map[string]any{"trigger_id": tid})
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleAppOps(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	app, err := a.apps.GetApp(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, app.SpaceID, false); err != nil {
		a.fail(c, err)
		return
	}
	ops, err := a.apps.Ops(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, ops)
}

func (a *API) handleListTemplates(c *gin.Context) {
	items, err := a.apps.ListTemplates(c.Request.Context())
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, items)
}

func (a *API) handleInstallTemplate(c *gin.Context) {
	key := c.Param("key")
	var in struct {
		SpaceID string `json:"space_id"`
		AppKey  string `json:"app_key"`
	}
	_ = c.ShouldBindJSON(&in)
	app, err := a.apps.InstallTemplate(c.Request.Context(), principal(c), key, in.SpaceID, in.AppKey)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "app.template.install", "app", app.ID.String(), "ok", map[string]any{"template": key})
	c.JSON(201, app)
}

var _ = multipart.ErrMessageTooLarge

func (a *API) chunkDocID(c *gin.Context) (uuid.UUID, bool) {
	cid, ok := parseID(c, "id")
	if !ok {
		return uuid.Nil, false
	}
	var docID uuid.UUID
	err := a.st.Pool.QueryRow(c.Request.Context(), `SELECT c.document_id FROM chunks c JOIN documents d ON d.id=c.document_id WHERE c.id=$1 AND d.tenant_id=$2`, cid, principal(c).TenantID).Scan(&docID)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "分块不存在"))
		return uuid.Nil, false
	}
	p := principal(c)
	if err := a.auth.Check(c.Request.Context(), p, "writer", "document:"+docID.String()); err != nil {
		a.fail(c, err)
		return uuid.Nil, false
	}
	return cid, true
}

func (a *API) handleUpdateChunk(c *gin.Context) {
	cid, ok := a.chunkDocID(c)
	if !ok {
		return
	}
	var in struct {
		Text    *string `json:"text"`
		Enabled *bool   `json:"enabled"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	out, err := a.know.UpdateChunk(c.Request.Context(), p.TenantID, cid, in.Text, in.Enabled)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "chunk.update", "chunk", cid.String(), "ok", nil)
	c.JSON(200, out)
}

func (a *API) handleDeleteChunk(c *gin.Context) {
	cid, ok := a.chunkDocID(c)
	if !ok {
		return
	}
	p := principal(c)
	if err := a.know.DeleteChunk(c.Request.Context(), p.TenantID, cid); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "chunk.delete", "chunk", cid.String(), "ok", nil)
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleAddChunk(c *gin.Context) {
	docID, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Text     string `json:"text"`
		PageFrom int    `json:"page_from"`
		PageTo   int    `json:"page_to"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	if err := a.auth.Check(c.Request.Context(), p, "writer", "document:"+docID.String()); err != nil {
		a.fail(c, err)
		return
	}
	out, err := a.know.AddChunk(c.Request.Context(), p.TenantID, docID, in.Text, in.PageFrom, in.PageTo)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "chunk.add", "document", docID.String(), "ok", nil)
	c.JSON(201, out)
}

func (a *API) handleReindexDocument(c *gin.Context) {
	docID, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.auth.Check(c.Request.Context(), p, "writer", "document:"+docID.String()); err != nil {
		a.fail(c, err)
		return
	}
	if a.rejectManagedDocument(c, docID, "该文档由文档管理统一管理，请在文档管理中上传新版本以重新同步") {
		return
	}
	if err := a.know.ReindexDocument(c.Request.Context(), p.TenantID, docID); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "document.reindex", "document", docID.String(), "ok", nil)
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleUpdateDocument(c *gin.Context) {
	docID, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if !bind(c, &in) {
		return
	}
	if in.Enabled == nil {
		a.fail(c, apperr.New(apperr.CodeValidation, "缺少 enabled"))
		return
	}
	p := principal(c)
	if err := a.auth.Check(c.Request.Context(), p, "writer", "document:"+docID.String()); err != nil {
		a.fail(c, err)
		return
	}
	if a.rejectManagedDocument(c, docID, "该文档由文档管理统一管理，请在文档管理中启停") {
		return
	}
	if err := a.know.SetDocumentEnabled(c.Request.Context(), p.TenantID, docID, *in.Enabled); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "document.update", "document", docID.String(), "ok", map[string]any{"enabled": *in.Enabled})
	c.JSON(200, gin.H{"ok": true})
}

// rejectManagedDocument responds with 409 and returns true when the document is linked to a
// 文档管理 file (its lifecycle follows the drive file, not the knowledge dataset).
func (a *API) rejectManagedDocument(c *gin.Context, docID uuid.UUID, msg string) bool {
	var driveID *uuid.UUID
	if err := a.st.Pool.QueryRow(c.Request.Context(), `SELECT drive_file_id FROM documents WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL`, docID, principal(c).TenantID).Scan(&driveID); err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "文档不存在"))
		return true
	}
	if driveID != nil {
		a.fail(c, apperr.New(apperr.CodeConflict, msg))
		return true
	}
	return false
}

func (a *API) handleReindexDataset(c *gin.Context) {
	dsID, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.auth.Check(c.Request.Context(), p, "writer", "dataset:"+dsID.String()); err != nil {
		a.fail(c, err)
		return
	}
	n, err := a.know.ReindexDataset(c.Request.Context(), p.TenantID, dsID)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "dataset.reindex", "dataset", dsID.String(), "ok", map[string]any{"documents": n})
	c.JSON(200, gin.H{"ok": true, "documents": n})
}
