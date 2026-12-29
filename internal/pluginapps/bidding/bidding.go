package bidding

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"superwork/internal/pluginlib"
)

//go:embed schema.sql
var schemaSQL string

const schema = "plugin_bidding"

type App struct {
	srv *pluginlib.Server
	sem chan struct{}
}

func New(srv *pluginlib.Server) (*App, error) {
	if err := srv.EnsureSchema(context.Background(), schemaSQL); err != nil {
		return nil, err
	}
	a := &App{srv: srv, sem: make(chan struct{}, 2)}
	a.routes()
	return a, nil
}

func (a *App) routes() {
	h := a.srv.Handle
	h("POST", "/api/projects", a.handleCreateProject)
	h("GET", "/api/projects", a.handleListProjects)
	h("GET", "/api/projects/{id}", a.handleGetProject)
	h("POST", "/api/projects/{id}/lots", a.handleCreateLot)
	h("GET", "/api/lots/{id}", a.handleGetLot)
	h("POST", "/api/lots/{id}/documents", a.handleUpload)
	h("GET", "/api/documents/{id}", a.handleGetDocument)
	h("GET", "/api/documents/{id}/page-image", a.handlePageImage)
	h("POST", "/api/lots/{id}/reviews", a.handleCreateReview)
	h("GET", "/api/reviews/{id}", a.handleGetReview)
	h("PATCH", "/api/reviews/{id}/items/{itemId}", a.handleDisposition)
	h("GET", "/api/reviews/{id}/report", a.handleReport)
	h("GET", "/api/lots/{id}/quotes", a.handleListQuotes)
	h("POST", "/api/lots/{id}/quotes", a.handleUpsertQuote)
	h("DELETE", "/api/quotes/{id}", a.handleDeleteQuote)
	h("POST", "/api/lots/{id}/pricing", a.handleRunPricing)
	h("GET", "/api/lots/{id}/pricing", a.handleListPricing)
	h("GET", "/api/pricing/{id}/export", a.handleExportPricing)
}

// ---------- projects & lots ----------

type projectRow struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Code        string    `json:"code"`
	Description string    `json:"description"`
	LotCount    int       `json:"lot_count"`
	CreatedAt   time.Time `json:"created_at"`
}

type lotRow struct {
	ID          uuid.UUID `json:"id"`
	ProjectID   uuid.UUID `json:"project_id"`
	ProjectName string    `json:"project_name,omitempty"`
	Name        string    `json:"name"`
	Code        string    `json:"code"`
	MaxPrice    float64   `json:"max_price"`
	DocCount    int       `json:"doc_count"`
	ReviewCount int       `json:"review_count"`
	QuoteCount  int       `json:"quote_count"`
	CreatedAt   time.Time `json:"created_at"`
}

func (a *App) handleListProjects(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	rows, err := a.srv.Pool.Query(r.Context(), `SELECT p.id,p.name,p.code,p.description,p.created_at,
		(SELECT count(*) FROM plugin_bidding.lots l WHERE l.project_id=p.id)::int
		FROM plugin_bidding.projects p WHERE p.tenant_id=$1 ORDER BY p.created_at DESC`, tenantID)
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
		return
	}
	defer rows.Close()
	out := []projectRow{}
	for rows.Next() {
		var p projectRow
		if err := rows.Scan(&p.ID, &p.Name, &p.Code, &p.Description, &p.CreatedAt, &p.LotCount); err != nil {
			pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
			return
		}
		out = append(out, p)
	}
	pluginlib.WriteJSON(w, 200, map[string]any{"items": out})
}

func (a *App) handleCreateProject(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	var in struct {
		Name        string `json:"name"`
		Code        string `json:"code"`
		Description string `json:"description"`
	}
	if !pluginlib.DecodeBodyOrFail(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "请输入项目名称")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	userID, _ := pluginlib.ParseUUID(pc.UserID)
	id := pluginlib.NewID()
	_, err := a.srv.Pool.Exec(r.Context(), `INSERT INTO plugin_bidding.projects(id,tenant_id,user_id,name,code,description) VALUES ($1,$2,$3,$4,$5,$6)`,
		id, tenantID, userID, in.Name, strings.TrimSpace(in.Code), strings.TrimSpace(in.Description))
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
		return
	}
	pluginlib.WriteJSON(w, 201, projectRow{ID: id, Name: in.Name, Code: strings.TrimSpace(in.Code), Description: strings.TrimSpace(in.Description), CreatedAt: time.Now()})
}

func (a *App) handleGetProject(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	projectID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "项目 ID 非法")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	var p projectRow
	err = a.srv.Pool.QueryRow(r.Context(), `SELECT id,name,code,description,created_at FROM plugin_bidding.projects WHERE id=$1 AND tenant_id=$2`, projectID, tenantID).
		Scan(&p.ID, &p.Name, &p.Code, &p.Description, &p.CreatedAt)
	if err != nil {
		pluginlib.WriteError(w, 404, "E_NOT_FOUND", "项目不存在")
		return
	}
	lots, err := a.listLots(r.Context(), tenantID, projectID)
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
		return
	}
	p.LotCount = len(lots)
	pluginlib.WriteJSON(w, 200, map[string]any{"project": p, "lots": lots})
}

func (a *App) listLots(ctx context.Context, tenantID, projectID uuid.UUID) ([]lotRow, error) {
	rows, err := a.srv.Pool.Query(ctx, `SELECT l.id,l.project_id,l.name,l.code,l.max_price::float8,l.created_at,
		(SELECT count(*) FROM plugin_bidding.documents d WHERE d.lot_id=l.id)::int,
		(SELECT count(*) FROM plugin_bidding.reviews rv WHERE rv.lot_id=l.id)::int,
		(SELECT count(*) FROM plugin_bidding.quotes q WHERE q.lot_id=l.id)::int
		FROM plugin_bidding.lots l WHERE l.project_id=$1 AND l.tenant_id=$2 ORDER BY l.created_at`, projectID, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []lotRow{}
	for rows.Next() {
		var l lotRow
		if err := rows.Scan(&l.ID, &l.ProjectID, &l.Name, &l.Code, &l.MaxPrice, &l.CreatedAt, &l.DocCount, &l.ReviewCount, &l.QuoteCount); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (a *App) handleCreateLot(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	projectID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "项目 ID 非法")
		return
	}
	var in struct {
		Name     string  `json:"name"`
		Code     string  `json:"code"`
		MaxPrice float64 `json:"max_price"`
	}
	if !pluginlib.DecodeBodyOrFail(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Name) == "" {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "请输入标段名称")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	var exists bool
	_ = a.srv.Pool.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM plugin_bidding.projects WHERE id=$1 AND tenant_id=$2)`, projectID, tenantID).Scan(&exists)
	if !exists {
		pluginlib.WriteError(w, 404, "E_NOT_FOUND", "项目不存在")
		return
	}
	id := pluginlib.NewID()
	_, err = a.srv.Pool.Exec(r.Context(), `INSERT INTO plugin_bidding.lots(id,project_id,tenant_id,name,code,max_price) VALUES ($1,$2,$3,$4,$5,$6)`,
		id, projectID, tenantID, strings.TrimSpace(in.Name), strings.TrimSpace(in.Code), in.MaxPrice)
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
		return
	}
	pluginlib.WriteJSON(w, 201, lotRow{ID: id, ProjectID: projectID, Name: strings.TrimSpace(in.Name), Code: strings.TrimSpace(in.Code), MaxPrice: in.MaxPrice, CreatedAt: time.Now()})
}

type docRow struct {
	ID         uuid.UUID `json:"id"`
	DocType    string    `json:"doc_type"`
	BidderName string    `json:"bidder_name"`
	Filename   string    `json:"filename"`
	Mime       string    `json:"mime"`
	Size       int       `json:"size"`
	PageCount  int       `json:"page_count"`
	CreatedAt  time.Time `json:"created_at"`
}

func (a *App) loadLot(ctx context.Context, tenantID, lotID uuid.UUID) (lotRow, error) {
	var l lotRow
	err := a.srv.Pool.QueryRow(ctx, `SELECT l.id,l.project_id,p.name,l.name,l.code,l.max_price::float8,l.created_at
		FROM plugin_bidding.lots l JOIN plugin_bidding.projects p ON p.id=l.project_id
		WHERE l.id=$1 AND l.tenant_id=$2`, lotID, tenantID).Scan(&l.ID, &l.ProjectID, &l.ProjectName, &l.Name, &l.Code, &l.MaxPrice, &l.CreatedAt)
	return l, err
}

func (a *App) handleGetLot(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	lotID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "标段 ID 非法")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	lot, err := a.loadLot(r.Context(), tenantID, lotID)
	if err != nil {
		pluginlib.WriteError(w, 404, "E_NOT_FOUND", "标段不存在")
		return
	}
	docs := []docRow{}
	rows, err := a.srv.Pool.Query(r.Context(), `SELECT id,doc_type,bidder_name,filename,mime,size,page_count,created_at FROM plugin_bidding.documents WHERE lot_id=$1 AND tenant_id=$2 ORDER BY created_at DESC`, lotID, tenantID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var d docRow
			if rows.Scan(&d.ID, &d.DocType, &d.BidderName, &d.Filename, &d.Mime, &d.Size, &d.PageCount, &d.CreatedAt) == nil {
				docs = append(docs, d)
			}
		}
	}
	reviews, _ := a.listReviews(r.Context(), tenantID, lotID)
	var quoteCount int
	_ = a.srv.Pool.QueryRow(r.Context(), `SELECT count(*) FROM plugin_bidding.quotes WHERE lot_id=$1 AND tenant_id=$2`, lotID, tenantID).Scan(&quoteCount)
	lot.DocCount = len(docs)
	lot.ReviewCount = len(reviews)
	lot.QuoteCount = quoteCount
	pluginlib.WriteJSON(w, 200, map[string]any{"lot": lot, "documents": docs, "reviews": reviews})
}

// ---------- documents ----------

func (a *App) handleUpload(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	lotID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "标段 ID 非法")
		return
	}
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "请使用 multipart/form-data 上传文件")
		return
	}
	docType := strings.TrimSpace(r.FormValue("doc_type"))
	if docType == "" {
		docType = "tender"
	}
	if docType != "tender" && docType != "bid" {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "doc_type 仅支持 tender / bid")
		return
	}
	bidder := strings.TrimSpace(r.FormValue("bidder_name"))
	if docType == "bid" && bidder == "" {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "投标文件需要填写投标人名称")
		return
	}
	file, fh, err := r.FormFile("file")
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "缺少上传文件字段 file")
		return
	}
	defer file.Close()
	if fh.Size <= 0 || fh.Size > 30<<20 {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "文件为空或超过 30MB")
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, 30<<20+1))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "读取上传文件失败")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	userID, _ := pluginlib.ParseUUID(pc.UserID)
	lot, err := a.loadLot(r.Context(), tenantID, lotID)
	if err != nil {
		pluginlib.WriteError(w, 404, "E_NOT_FOUND", "标段不存在")
		return
	}
	filename := baseName(fh.Filename)
	mime := fh.Header.Get("Content-Type")
	if mime == "" || mime == "application/octet-stream" {
		mime = guessMime(filename)
	}
	parsed, err := a.srv.SDK.ParseDocument(r.Context(), filename, data)
	if err != nil {
		pluginlib.WriteError(w, 422, "E_PARSE_FAILED", "文档解析失败: "+err.Error())
		return
	}
	docID := pluginlib.NewID()
	ext := strings.ToLower(path.Ext(filename))
	key := pluginlib.ObjectKey(a.srv.Key, pc.TenantID, "documents", docID.String(), "original"+ext)
	if err := a.srv.SDK.PutObject(r.Context(), key, data, mime); err != nil {
		pluginlib.WriteError(w, 502, "E_STORAGE", "保存原文失败: "+err.Error())
		return
	}
	pagesJSON, _ := json.Marshal(parsed.Pages)
	_, err = a.srv.Pool.Exec(r.Context(), `INSERT INTO plugin_bidding.documents
		(id,tenant_id,user_id,project_id,lot_id,doc_type,bidder_name,filename,mime,size,storage_key,text_content,pages,page_count)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13::jsonb,$14)`,
		docID, tenantID, userID, lot.ProjectID, lotID, docType, bidder, filename, mime, len(data), key, parsed.Text, string(pagesJSON), len(parsed.Pages))
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", "保存文档失败: "+err.Error())
		return
	}
	pluginlib.WriteJSON(w, 201, map[string]any{
		"id": docID, "doc_type": docType, "bidder_name": bidder, "filename": filename, "mime": mime,
		"page_count": len(parsed.Pages), "chars": utf8.RuneCountInString(parsed.Text), "size": len(data),
	})
}

func (a *App) loadDocument(ctx context.Context, tenantID, docID uuid.UUID) (map[string]any, string, string, string, uuid.UUID, uuid.UUID, string, error) {
	var filename, mime, text, docType, bidder string
	var pagesRaw []byte
	var pageCount int
	var lotID, projectID uuid.UUID
	err := a.srv.Pool.QueryRow(ctx, `SELECT filename,mime,pages,page_count,text_content,doc_type,bidder_name,lot_id,project_id
		FROM plugin_bidding.documents WHERE id=$1 AND tenant_id=$2`, docID, tenantID).
		Scan(&filename, &mime, &pagesRaw, &pageCount, &text, &docType, &bidder, &lotID, &projectID)
	if err != nil {
		return nil, "", "", "", uuid.Nil, uuid.Nil, "", err
	}
	var pages any
	if json.Unmarshal(pagesRaw, &pages) != nil || pages == nil {
		pages = []any{}
	}
	doc := map[string]any{"id": docID, "filename": filename, "mime": mime, "pages": pages, "page_count": pageCount, "doc_type": docType, "bidder_name": bidder}
	return doc, text, docType, bidder, lotID, projectID, filename, nil
}

func (a *App) handleGetDocument(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	docID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "文档 ID 非法")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	doc, _, _, _, _, _, _, err := a.loadDocument(r.Context(), tenantID, docID)
	if err != nil {
		pluginlib.WriteError(w, 404, "E_NOT_FOUND", "文档不存在")
		return
	}
	pluginlib.WriteJSON(w, 200, doc)
}

func (a *App) handlePageImage(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	docID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "文档 ID 非法")
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	var storageKey string
	err = a.srv.Pool.QueryRow(r.Context(), `SELECT storage_key FROM plugin_bidding.documents WHERE id=$1 AND tenant_id=$2`, docID, tenantID).Scan(&storageKey)
	if err != nil {
		pluginlib.WriteError(w, 404, "E_NOT_FOUND", "文档不存在")
		return
	}
	img, err := a.srv.SDK.PageImage(r.Context(), storageKey, page, 1.6)
	if err != nil {
		pluginlib.WriteError(w, 422, "E_RENDER", "页面渲染失败（仅 PDF 支持页图）: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = w.Write(img)
}

// ---------- reviews ----------

type reviewRow struct {
	ID         uuid.UUID  `json:"id"`
	ProjectID  uuid.UUID  `json:"project_id"`
	LotID      uuid.UUID  `json:"lot_id"`
	DocumentID uuid.UUID  `json:"document_id"`
	DocType    string     `json:"doc_type"`
	Filename   string     `json:"filename"`
	BidderName string     `json:"bidder_name"`
	Status     string     `json:"status"`
	Summary    string     `json:"summary"`
	Dimensions []byte     `json:"-"`
	Stats      []byte     `json:"-"`
	Error      string     `json:"error"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

func (r reviewRow) MarshalJSON() ([]byte, error) {
	type alias reviewRow
	dims := json.RawMessage(r.Dimensions)
	if len(dims) == 0 {
		dims = json.RawMessage("[]")
	}
	stats := json.RawMessage(r.Stats)
	if len(stats) == 0 {
		stats = json.RawMessage("{}")
	}
	return json.Marshal(struct {
		alias
		Dimensions json.RawMessage `json:"dimensions"`
		Stats      json.RawMessage `json:"stats"`
	}{alias(r), dims, stats})
}

const reviewCols = `id, project_id, lot_id, document_id, doc_type, filename, bidder_name, status, summary, dimensions, stats, error, created_at, finished_at`

func scanReview(row pgx.Row) (reviewRow, error) {
	var rv reviewRow
	err := row.Scan(&rv.ID, &rv.ProjectID, &rv.LotID, &rv.DocumentID, &rv.DocType, &rv.Filename, &rv.BidderName, &rv.Status, &rv.Summary, &rv.Dimensions, &rv.Stats, &rv.Error, &rv.CreatedAt, &rv.FinishedAt)
	return rv, err
}

func (a *App) listReviews(ctx context.Context, tenantID, lotID uuid.UUID) ([]reviewRow, error) {
	rows, err := a.srv.Pool.Query(ctx, `SELECT `+reviewCols+` FROM plugin_bidding.reviews WHERE tenant_id=$1 AND lot_id=$2 ORDER BY created_at DESC LIMIT 40`, tenantID, lotID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []reviewRow{}
	for rows.Next() {
		rv, err := scanReview(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rv)
	}
	return out, rows.Err()
}

func (a *App) handleCreateReview(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	lotID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "标段 ID 非法")
		return
	}
	var in struct {
		DocumentID string `json:"document_id"`
	}
	if !pluginlib.DecodeBodyOrFail(w, r, &in) {
		return
	}
	docID, err := pluginlib.ParseUUID(in.DocumentID)
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "document_id 非法")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	userID, _ := pluginlib.ParseUUID(pc.UserID)
	_, text, docType, bidder, docLotID, projectID, filename, err := a.loadDocument(r.Context(), tenantID, docID)
	if err != nil || docLotID != lotID {
		pluginlib.WriteError(w, 404, "E_NOT_FOUND", "文档不存在或不属于该标段")
		return
	}
	if strings.TrimSpace(text) == "" {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "文档没有可审查的文本")
		return
	}
	reviewID := pluginlib.NewID()
	_, err = a.srv.Pool.Exec(r.Context(), `INSERT INTO plugin_bidding.reviews
		(id,tenant_id,user_id,project_id,lot_id,document_id,doc_type,filename,bidder_name,status)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'running')`,
		reviewID, tenantID, userID, projectID, lotID, docID, docType, filename, bidder)
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", "创建审查任务失败: "+err.Error())
		return
	}
	bg := pluginlib.DetachContext(r.Context())
	go a.runReview(bg, reviewID, tenantID, userID, lotID, docID, docType, text, filename, bidder)
	pluginlib.WriteJSON(w, 201, map[string]any{"id": reviewID, "status": "running", "document_id": docID, "doc_type": docType, "filename": filename, "bidder_name": bidder})
}

func (a *App) runReview(ctx context.Context, reviewID, tenantID, userID, lotID, docID uuid.UUID, docType, text, filename, bidder string) {
	a.sem <- struct{}{}
	defer func() { <-a.sem }()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	fail := func(msg string) {
		_, _ = a.srv.Pool.Exec(context.Background(), `UPDATE plugin_bidding.reviews SET status='failed', error=$2, finished_at=now() WHERE id=$1`, reviewID, pluginlib.TruncateRunes(msg, 800))
	}
	var dims []pluginlib.Dimension
	if docType == "bid" {
		tenderText := ""
		var tt string
		_ = a.srv.Pool.QueryRow(ctx, `SELECT text_content FROM plugin_bidding.documents WHERE lot_id=$1 AND tenant_id=$2 AND doc_type='tender' ORDER BY created_at DESC LIMIT 1`, lotID, tenantID).Scan(&tt)
		tenderText = pluginlib.TruncateRunes(tt, 12000)
		if strings.TrimSpace(tenderText) == "" {
			tenderText = "（未上传招标文件，请仅依据投标文件自身内容判断）"
		}
		dims = bidDimensions(tenderText, bidder)
	} else {
		dims = tenderDimensions()
	}
	if len([]rune(text)) > 200000 {
		fail("文件超过 20 万字符，请拆分后上传")
		return
	}
	items, statuses, brief, tokens, err := pluginlib.RunReview(ctx, a.srv.SDK, text, dims, pluginlib.ReviewOptions{
		System: biddingSystemPrompt, Concurrency: 6, MaxTokens: 2600,
	})
	if err != nil {
		fail(err.Error())
		return
	}
	summary := strings.TrimSpace(brief)
	resp, usage, serr := a.srv.SDK.Chat(ctx, []pluginlib.ChatMessage{
		{Role: "system", Content: biddingSummarySystem},
		{Role: "user", Content: "审查概况：\n" + brief + "\n请输出审核总结。"},
	}, pluginlib.ChatOptions{MaxTokens: 800, Temperature: 0.2})
	if serr == nil && strings.TrimSpace(resp) != "" {
		summary = strings.TrimSpace(resp)
		tokens += usage.TotalTokens
	}
	rows, ierr := pluginlib.InsertItems(ctx, a.srv.Pool, schema, reviewID, tenantID, items)
	if ierr != nil {
		fail("保存审查条目失败: " + ierr.Error())
		return
	}
	stats, _ := json.Marshal(pluginlib.StatsFromRows(rows))
	dimsJSON, _ := json.Marshal(statuses)
	usageJSON, _ := json.Marshal(map[string]any{"tokens": tokens, "items": len(rows)})
	if _, uerr := a.srv.Pool.Exec(context.Background(), `UPDATE plugin_bidding.reviews SET status='succeeded', summary=$2, dimensions=$3::jsonb, stats=$4::jsonb, usage=$5::jsonb, error='', finished_at=now() WHERE id=$1`,
		reviewID, summary, string(dimsJSON), string(stats), string(usageJSON)); uerr != nil {
		fail("更新审查结果失败: " + uerr.Error())
	}
}

func (a *App) handleGetReview(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	reviewID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "审查 ID 非法")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	rv, err := scanReview(a.srv.Pool.QueryRow(r.Context(), `SELECT `+reviewCols+` FROM plugin_bidding.reviews WHERE id=$1 AND tenant_id=$2`, reviewID, tenantID))
	if err != nil {
		pluginlib.WriteError(w, 404, "E_NOT_FOUND", "审查记录不存在")
		return
	}
	items, err := pluginlib.ListItems(r.Context(), a.srv.Pool, schema, tenantID, reviewID)
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
		return
	}
	doc, _, _, _, _, _, _, _ := a.loadDocument(r.Context(), tenantID, rv.DocumentID)
	pluginlib.WriteJSON(w, 200, map[string]any{"review": rv, "items": items, "document": doc})
}

func (a *App) handleDisposition(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	reviewID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "审查 ID 非法")
		return
	}
	itemID, err := pluginlib.ParseUUID(r.PathValue("itemId"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "条目 ID 非法")
		return
	}
	var in struct {
		Disposition string `json:"disposition"`
		Note        string `json:"note"`
	}
	if !pluginlib.DecodeBodyOrFail(w, r, &in) {
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	userID, _ := pluginlib.ParseUUID(pc.UserID)
	it, err := pluginlib.SetDisposition(r.Context(), a.srv.Pool, schema, tenantID, reviewID, itemID, userID, in.Disposition, in.Note)
	if err != nil {
		status := 500
		if err == pgx.ErrNoRows {
			status = 404
		} else if strings.Contains(err.Error(), "无效的处置状态") {
			status = 400
		}
		pluginlib.WriteError(w, status, "E_DISPOSITION", err.Error())
		return
	}
	a.srv.SDK.Audit(r.Context(), "bidding.review.disposition", "review_item", itemID.String(), map[string]any{"review_id": reviewID.String(), "disposition": in.Disposition})
	pluginlib.WriteJSON(w, 200, map[string]any{"item": it})
}

func (a *App) handleReport(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	reviewID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "审查 ID 非法")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	rv, err := scanReview(a.srv.Pool.QueryRow(r.Context(), `SELECT `+reviewCols+` FROM plugin_bidding.reviews WHERE id=$1 AND tenant_id=$2`, reviewID, tenantID))
	if err != nil {
		pluginlib.WriteError(w, 404, "E_NOT_FOUND", "审查记录不存在")
		return
	}
	if rv.Status != "succeeded" {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "审查尚未完成，无法导出报告")
		return
	}
	items, err := pluginlib.ListItems(r.Context(), a.srv.Pool, schema, tenantID, reviewID)
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
		return
	}
	title := "招标文件合规审查报告"
	if rv.DocType == "bid" {
		title = "投标文件响应审查报告"
	}
	payload := buildReportPayload(title, rv, items)
	raw, contentType, err := a.srv.SDK.Render(r.Context(), payload)
	if err != nil {
		pluginlib.WriteError(w, 502, "E_RENDER", "报告生成失败: "+err.Error())
		return
	}
	name := strings.TrimSuffix(rv.Filename, path.Ext(rv.Filename)) + "-审核报告.docx"
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+pluginlib.URLPathEscape(name))
	_, _ = w.Write(raw)
}

var riskLabels = map[string]string{"high": "高风险", "medium": "中风险", "low": "低风险", "none": "无风险"}
var dispositionLabels = map[string]string{"pending": "待处理", "accepted": "已采纳", "rejected": "已驳回", "modified": "已修改"}

func buildReportPayload(title string, rv reviewRow, items []pluginlib.ItemRow) map[string]any {
	byDim := map[string][]pluginlib.ItemRow{}
	order := []string{}
	rows := make([][]string, 0, len(items))
	for i, it := range items {
		if _, ok := byDim[it.Dimension]; !ok {
			order = append(order, it.Dimension)
		}
		byDim[it.Dimension] = append(byDim[it.Dimension], it)
		rows = append(rows, []string{
			fmt.Sprint(i + 1), it.DimensionLabel, it.Item, riskLabels[it.Risk], it.Detail, it.SourceText,
			formatLaws(it.Laws), it.Suggestion, dispositionLabels[it.Disposition],
		})
	}
	sections := make([]map[string]any, 0, len(order))
	for _, dim := range order {
		var sb strings.Builder
		for j, it := range byDim[dim] {
			sb.WriteString(fmt.Sprintf("%d. 【%s】%s", j+1, riskLabels[it.Risk], it.Item))
			if it.ClauseNo != "" {
				sb.WriteString("（" + it.ClauseNo + "）")
			}
			sb.WriteString("\n")
			if it.Detail != "" {
				sb.WriteString("   问题：" + it.Detail + "\n")
			}
			if it.SourceText != "" {
				sb.WriteString("   原文：" + it.SourceText + "\n")
			}
			if s := formatLaws(it.Laws); s != "" {
				sb.WriteString("   依据：" + s + "\n")
			}
			if it.Suggestion != "" {
				sb.WriteString("   建议：" + it.Suggestion + "\n")
			}
			if it.RevisedText != "" {
				sb.WriteString("   建议条款：" + it.RevisedText + "\n")
			}
			sb.WriteString("\n")
		}
		heading := dim
		if len(byDim[dim]) > 0 && byDim[dim][0].DimensionLabel != "" {
			heading = byDim[dim][0].DimensionLabel
		}
		sections = append(sections, map[string]any{"heading": heading, "body": sb.String()})
	}
	subtitle := rv.Filename
	if rv.BidderName != "" {
		subtitle = rv.BidderName + " · " + rv.Filename
	}
	payload := map[string]any{
		"format": "docx", "title": title, "subtitle": subtitle,
		"date": time.Now().Format("2006-01-02"), "content": rv.Summary, "sections": sections,
	}
	if len(rows) > 0 {
		payload["tables"] = []map[string]any{{
			"headers": []string{"序号", "维度", "审查项", "风险", "问题说明", "文件原文", "依据", "修改建议", "处置"},
			"rows":    rows,
		}}
	}
	return payload
}

func formatLaws(v any) string {
	arr, ok := v.([]any)
	if !ok {
		return ""
	}
	parts := make([]string, 0, len(arr))
	for _, x := range arr {
		switch t := x.(type) {
		case string:
			if strings.TrimSpace(t) != "" {
				parts = append(parts, strings.TrimSpace(t))
			}
		case map[string]any:
			name := strings.TrimSpace(fmt.Sprint(t["name"]))
			art := strings.TrimSpace(fmt.Sprint(t["article"]))
			if name == "<nil>" {
				name = ""
			}
			if art == "<nil>" {
				art = ""
			}
			if name != "" || art != "" {
				parts = append(parts, strings.TrimSpace(name+" "+art))
			}
		}
	}
	return strings.Join(parts, "；")
}

// ---------- quotes & pricing (deterministic, code-only) ----------

type quoteRow struct {
	ID         uuid.UUID `json:"id"`
	BidderName string    `json:"bidder_name"`
	TotalPrice float64   `json:"total_price"`
	Notes      string    `json:"notes"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (a *App) lotExists(ctx context.Context, tenantID, lotID uuid.UUID) bool {
	var ok bool
	_ = a.srv.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM plugin_bidding.lots WHERE id=$1 AND tenant_id=$2)`, lotID, tenantID).Scan(&ok)
	return ok
}

func (a *App) handleListQuotes(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	lotID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "标段 ID 非法")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	rows, err := a.srv.Pool.Query(r.Context(), `SELECT id,bidder_name,total_price::float8,notes,created_at,updated_at FROM plugin_bidding.quotes WHERE lot_id=$1 AND tenant_id=$2 ORDER BY total_price`, lotID, tenantID)
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
		return
	}
	defer rows.Close()
	out := []quoteRow{}
	for rows.Next() {
		var q quoteRow
		if err := rows.Scan(&q.ID, &q.BidderName, &q.TotalPrice, &q.Notes, &q.CreatedAt, &q.UpdatedAt); err != nil {
			pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
			return
		}
		out = append(out, q)
	}
	pluginlib.WriteJSON(w, 200, map[string]any{"items": out})
}

func (a *App) handleUpsertQuote(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	lotID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "标段 ID 非法")
		return
	}
	var in struct {
		BidderName string  `json:"bidder_name"`
		TotalPrice float64 `json:"total_price"`
		Notes      string  `json:"notes"`
	}
	if !pluginlib.DecodeBodyOrFail(w, r, &in) {
		return
	}
	in.BidderName = strings.TrimSpace(in.BidderName)
	if in.BidderName == "" {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "请填写投标人名称")
		return
	}
	if in.TotalPrice < 0 {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "投标报价不能为负数")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	if !a.lotExists(r.Context(), tenantID, lotID) {
		pluginlib.WriteError(w, 404, "E_NOT_FOUND", "标段不存在")
		return
	}
	var q quoteRow
	err = a.srv.Pool.QueryRow(r.Context(), `INSERT INTO plugin_bidding.quotes(id,tenant_id,lot_id,bidder_name,total_price,notes)
		VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (lot_id, bidder_name) DO UPDATE SET total_price=EXCLUDED.total_price, notes=EXCLUDED.notes, updated_at=now()
		RETURNING id,bidder_name,total_price::float8,notes,created_at,updated_at`,
		pluginlib.NewID(), tenantID, lotID, in.BidderName, in.TotalPrice, strings.TrimSpace(in.Notes)).
		Scan(&q.ID, &q.BidderName, &q.TotalPrice, &q.Notes, &q.CreatedAt, &q.UpdatedAt)
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
		return
	}
	pluginlib.WriteJSON(w, 201, map[string]any{"quote": q})
}

func (a *App) handleDeleteQuote(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	quoteID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "报价 ID 非法")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	tag, err := a.srv.Pool.Exec(r.Context(), `DELETE FROM plugin_bidding.quotes WHERE id=$1 AND tenant_id=$2`, quoteID, tenantID)
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
		return
	}
	if tag.RowsAffected() == 0 {
		pluginlib.WriteError(w, 404, "E_NOT_FOUND", "报价不存在")
		return
	}
	pluginlib.WriteJSON(w, 200, map[string]any{"ok": true})
}

type priceResult struct {
	BidderName     string  `json:"bidder_name"`
	TotalPrice     float64 `json:"total_price"`
	Valid          bool    `json:"valid"`
	ExcludedReason string  `json:"excluded_reason,omitempty"`
	PriceScore     float64 `json:"price_score"`
	DeviationPct   float64 `json:"deviation_pct"`
	Rank           int     `json:"rank"`
}

type pricingRun struct {
	ID        uuid.UUID       `json:"id"`
	LotID     uuid.UUID       `json:"lot_id"`
	Rule      json.RawMessage `json:"rule"`
	Benchmark float64         `json:"benchmark"`
	Results   json.RawMessage `json:"results"`
	Formula   string          `json:"formula"`
	CreatedAt time.Time       `json:"created_at"`
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

const pricingFormula = "价格分 = 满分 × (基准价 ÷ 投标报价)，保留两位小数；基准价 = 有效报价（0 < 报价 ≤ 最高限价）的算术平均值。"

func (a *App) handleRunPricing(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	lotID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "标段 ID 非法")
		return
	}
	var in struct {
		FullScore float64 `json:"full_score"`
	}
	if !pluginlib.DecodeBodyOrFail(w, r, &in) {
		return
	}
	if in.FullScore <= 0 {
		in.FullScore = 100
	}
	if in.FullScore > 1000 {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "满分设置过大")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	userID, _ := pluginlib.ParseUUID(pc.UserID)
	lot, err := a.loadLot(r.Context(), tenantID, lotID)
	if err != nil {
		pluginlib.WriteError(w, 404, "E_NOT_FOUND", "标段不存在")
		return
	}
	rows, err := a.srv.Pool.Query(r.Context(), `SELECT bidder_name,total_price::float8 FROM plugin_bidding.quotes WHERE lot_id=$1 AND tenant_id=$2 ORDER BY total_price, bidder_name`, lotID, tenantID)
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
		return
	}
	quotes := []quoteRow{}
	for rows.Next() {
		var q quoteRow
		if rows.Scan(&q.BidderName, &q.TotalPrice) == nil {
			quotes = append(quotes, q)
		}
	}
	rows.Close()
	if len(quotes) == 0 {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "请先录入投标报价")
		return
	}
	sum := 0.0
	validCount := 0
	for _, q := range quotes {
		if q.TotalPrice > 0 && (lot.MaxPrice <= 0 || q.TotalPrice <= lot.MaxPrice) {
			sum += q.TotalPrice
			validCount++
		}
	}
	if validCount == 0 {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "没有有效报价（报价需大于 0 且不超过最高限价）")
		return
	}
	benchmark := round2(sum / float64(validCount))
	valid := []priceResult{}
	invalid := []priceResult{}
	for _, q := range quotes {
		res := priceResult{BidderName: q.BidderName, TotalPrice: q.TotalPrice}
		switch {
		case q.TotalPrice <= 0:
			res.ExcludedReason = "报价不大于 0"
		case lot.MaxPrice > 0 && q.TotalPrice > lot.MaxPrice:
			res.ExcludedReason = "报价超过最高限价"
		default:
			res.Valid = true
			res.PriceScore = round2(in.FullScore * benchmark / q.TotalPrice)
			res.DeviationPct = round2((q.TotalPrice - benchmark) / benchmark * 100)
		}
		if res.Valid {
			valid = append(valid, res)
		} else {
			invalid = append(invalid, res)
		}
	}
	sort.SliceStable(valid, func(i, j int) bool {
		if valid[i].PriceScore != valid[j].PriceScore {
			return valid[i].PriceScore > valid[j].PriceScore
		}
		if valid[i].TotalPrice != valid[j].TotalPrice {
			return valid[i].TotalPrice < valid[j].TotalPrice
		}
		return valid[i].BidderName < valid[j].BidderName
	})
	results := make([]priceResult, 0, len(valid)+len(invalid))
	for i, v := range valid {
		v.Rank = i + 1
		results = append(results, v)
	}
	sort.SliceStable(invalid, func(i, j int) bool { return invalid[i].TotalPrice < invalid[j].TotalPrice })
	results = append(results, invalid...)

	ruleJSON, _ := json.Marshal(map[string]any{"method": "average", "full_score": in.FullScore, "max_price": lot.MaxPrice, "valid_count": validCount})
	resultsJSON, _ := json.Marshal(results)
	runID := pluginlib.NewID()
	var created time.Time
	err = a.srv.Pool.QueryRow(r.Context(), `INSERT INTO plugin_bidding.pricing_runs(id,tenant_id,lot_id,user_id,rule,benchmark,results,formula)
		VALUES ($1,$2,$3,$4,$5::jsonb,$6,$7::jsonb,$8) RETURNING created_at`,
		runID, tenantID, lotID, userID, string(ruleJSON), benchmark, string(resultsJSON), pricingFormula).Scan(&created)
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
		return
	}
	a.srv.SDK.Audit(r.Context(), "bidding.pricing.run", "lot", lotID.String(), map[string]any{"benchmark": benchmark, "quotes": len(quotes), "valid": validCount})
	pluginlib.WriteJSON(w, 201, pricingRun{ID: runID, LotID: lotID, Rule: ruleJSON, Benchmark: benchmark, Results: resultsJSON, Formula: pricingFormula, CreatedAt: created})
}

func (a *App) handleListPricing(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	lotID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "标段 ID 非法")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	rows, err := a.srv.Pool.Query(r.Context(), `SELECT id,lot_id,rule,benchmark::float8,results,formula,created_at
		FROM plugin_bidding.pricing_runs WHERE lot_id=$1 AND tenant_id=$2 ORDER BY created_at DESC LIMIT 10`, lotID, tenantID)
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
		return
	}
	defer rows.Close()
	out := []pricingRun{}
	for rows.Next() {
		var p pricingRun
		var ruleRaw, resRaw []byte
		if err := rows.Scan(&p.ID, &p.LotID, &ruleRaw, &p.Benchmark, &resRaw, &p.Formula, &p.CreatedAt); err != nil {
			pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
			return
		}
		p.Rule = ruleRaw
		p.Results = resRaw
		out = append(out, p)
	}
	pluginlib.WriteJSON(w, 200, map[string]any{"items": out})
}

func (a *App) handleExportPricing(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	runID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "记录 ID 非法")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	var lotID uuid.UUID
	var benchmark float64
	var resRaw []byte
	var formula string
	var ruleRaw []byte
	err = a.srv.Pool.QueryRow(r.Context(), `SELECT lot_id,benchmark::float8,results,formula,rule FROM plugin_bidding.pricing_runs WHERE id=$1 AND tenant_id=$2`, runID, tenantID).
		Scan(&lotID, &benchmark, &resRaw, &formula, &ruleRaw)
	if err != nil {
		pluginlib.WriteError(w, 404, "E_NOT_FOUND", "清标记录不存在")
		return
	}
	lot, err := a.loadLot(r.Context(), tenantID, lotID)
	if err != nil {
		pluginlib.WriteError(w, 404, "E_NOT_FOUND", "标段不存在")
		return
	}
	var rule struct {
		FullScore float64 `json:"full_score"`
		MaxPrice  float64 `json:"max_price"`
	}
	_ = json.Unmarshal(ruleRaw, &rule)
	var results []priceResult
	_ = json.Unmarshal(resRaw, &results)
	rows := make([][]string, 0, len(results))
	for _, it := range results {
		rank := "-"
		if it.Rank > 0 {
			rank = strconv.Itoa(it.Rank)
		}
		valid := "是"
		if !it.Valid {
			valid = "否"
		}
		score := "-"
		if it.Valid {
			score = fmt.Sprintf("%.2f", it.PriceScore)
		}
		dev := "-"
		if it.Valid {
			dev = fmt.Sprintf("%.2f", it.DeviationPct)
		}
		rows = append(rows, []string{rank, it.BidderName, fmt.Sprintf("%.2f", it.TotalPrice), valid, score, dev, it.ExcludedReason})
	}
	content := fmt.Sprintf("%s\n最高限价：%.2f 元；满分：%.0f 分；基准价：%.2f 元。", formula, rule.MaxPrice, rule.FullScore, benchmark)
	payload := map[string]any{
		"format": "xlsx", "title": "清标评分复算表", "subtitle": lot.ProjectName + " / " + lot.Name,
		"date": time.Now().Format("2006-01-02"), "content": content,
		"tables": []map[string]any{{
			"headers": []string{"排名", "投标人", "投标报价(元)", "是否有效", "价格分", "偏差(%)", "说明"},
			"rows":    rows,
		}},
	}
	raw, contentType, err := a.srv.SDK.Render(r.Context(), payload)
	if err != nil {
		pluginlib.WriteError(w, 502, "E_RENDER", "导出失败: "+err.Error())
		return
	}
	name := "清标评分-" + lot.Name + ".xlsx"
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+pluginlib.URLPathEscape(name))
	_, _ = w.Write(raw)
}

func baseName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	return path.Base(name)
}

func guessMime(filename string) string {
	switch strings.ToLower(path.Ext(filename)) {
	case ".pdf":
		return "application/pdf"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".txt", ".md", ".markdown":
		return "text/plain"
	case ".html", ".htm":
		return "text/html"
	default:
		return "application/octet-stream"
	}
}
