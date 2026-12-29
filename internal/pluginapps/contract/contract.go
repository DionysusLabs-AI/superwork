package contract

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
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

const schema = "plugin_contract"

// App implements the contract-review plugin: own schema, its own review flow,
// evidence anchoring, human dispositions and report generation.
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
	h("POST", "/api/documents", a.handleUpload)
	h("GET", "/api/documents/{id}", a.handleGetDocument)
	h("GET", "/api/documents/{id}/page-image", a.handlePageImage)
	h("POST", "/api/reviews", a.handleCreateReview)
	h("GET", "/api/reviews", a.handleListReviews)
	h("GET", "/api/reviews/{id}", a.handleGetReview)
	h("PATCH", "/api/reviews/{id}/items/{itemId}", a.handleDisposition)
	h("GET", "/api/reviews/{id}/report", a.handleReport)
}

type reviewRow struct {
	ID           uuid.UUID  `json:"id"`
	DocumentID   uuid.UUID  `json:"document_id"`
	Filename     string     `json:"filename"`
	ContractType string     `json:"contract_type"`
	Stance       string     `json:"stance"`
	Status       string     `json:"status"`
	Summary      string     `json:"summary"`
	Dimensions   []byte     `json:"-"`
	Stats        []byte     `json:"-"`
	Error        string     `json:"error"`
	CreatedAt    time.Time  `json:"created_at"`
	FinishedAt   *time.Time `json:"finished_at"`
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

const reviewCols = `id, document_id, filename, contract_type, stance, status, summary, dimensions, stats, error, created_at, finished_at`

func scanReview(row pgx.Row) (reviewRow, error) {
	var rv reviewRow
	err := row.Scan(&rv.ID, &rv.DocumentID, &rv.Filename, &rv.ContractType, &rv.Stance, &rv.Status, &rv.Summary, &rv.Dimensions, &rv.Stats, &rv.Error, &rv.CreatedAt, &rv.FinishedAt)
	return rv, err
}

func (a *App) handleUpload(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "请使用 multipart/form-data 上传文件")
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
	tenantID, err := pluginlib.ParseUUID(pc.TenantID)
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "租户上下文非法")
		return
	}
	userID, _ := pluginlib.ParseUUID(pc.UserID)
	docID := pluginlib.NewID()
	ext := strings.ToLower(path.Ext(filename))
	key := pluginlib.ObjectKey(a.srv.Key, pc.TenantID, "documents", docID.String(), "original"+ext)
	if err := a.srv.SDK.PutObject(r.Context(), key, data, mime); err != nil {
		pluginlib.WriteError(w, 502, "E_STORAGE", "保存原文失败: "+err.Error())
		return
	}
	pagesJSON, _ := json.Marshal(parsed.Pages)
	_, err = a.srv.Pool.Exec(r.Context(), `INSERT INTO plugin_contract.documents
		(id,tenant_id,user_id,filename,mime,size,storage_key,text_content,pages,page_count) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10)`,
		docID, tenantID, userID, filename, mime, len(data), key, parsed.Text, string(pagesJSON), len(parsed.Pages))
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", "保存文档失败: "+err.Error())
		return
	}
	pluginlib.WriteJSON(w, 201, map[string]any{
		"id": docID, "filename": filename, "mime": mime, "size": len(data),
		"page_count": len(parsed.Pages), "chars": utf8.RuneCountInString(parsed.Text),
	})
}

func (a *App) loadDocument(ctx context.Context, tenantID, docID uuid.UUID) (map[string]any, string, error) {
	var filename, mime, text string
	var pagesRaw []byte
	var pageCount int
	err := a.srv.Pool.QueryRow(ctx, `SELECT filename,mime,pages,page_count,text_content FROM plugin_contract.documents WHERE id=$1 AND tenant_id=$2`, docID, tenantID).
		Scan(&filename, &mime, &pagesRaw, &pageCount, &text)
	if err != nil {
		return nil, "", err
	}
	var pages any
	if json.Unmarshal(pagesRaw, &pages) != nil || pages == nil {
		pages = []any{}
	}
	return map[string]any{"id": docID, "filename": filename, "mime": mime, "pages": pages, "page_count": pageCount}, text, nil
}

func (a *App) handleGetDocument(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	docID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "文档 ID 非法")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	doc, _, err := a.loadDocument(r.Context(), tenantID, docID)
	if err != nil {
		if err == pgx.ErrNoRows {
			pluginlib.WriteError(w, 404, "E_NOT_FOUND", "文档不存在")
			return
		}
		pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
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
	err = a.srv.Pool.QueryRow(r.Context(), `SELECT storage_key FROM plugin_contract.documents WHERE id=$1 AND tenant_id=$2`, docID, tenantID).Scan(&storageKey)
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

func (a *App) handleCreateReview(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	var in struct {
		DocumentID   string `json:"document_id"`
		ContractType string `json:"contract_type"`
		Stance       string `json:"stance"`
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
	var filename, text string
	err = a.srv.Pool.QueryRow(r.Context(), `SELECT filename,text_content FROM plugin_contract.documents WHERE id=$1 AND tenant_id=$2`, docID, tenantID).Scan(&filename, &text)
	if err != nil {
		pluginlib.WriteError(w, 404, "E_NOT_FOUND", "文档不存在")
		return
	}
	if strings.TrimSpace(text) == "" {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "文档没有可审查的文本")
		return
	}
	// Too-long documents are segmented per dimension prompt by the model provider;
	// keep a hard ceiling to avoid silent loss: reject with a clear error.
	if len([]rune(text)) > 200000 {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "文档超过 20 万字符，请拆分后上传")
		return
	}
	reviewID := pluginlib.NewID()
	_, err = a.srv.Pool.Exec(r.Context(), `INSERT INTO plugin_contract.reviews(id,tenant_id,user_id,document_id,filename,contract_type,stance,status) VALUES ($1,$2,$3,$4,$5,$6,$7,'running')`,
		reviewID, tenantID, userID, docID, filename, in.ContractType, in.Stance)
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", "创建审查任务失败: "+err.Error())
		return
	}
	bg := pluginlib.DetachContext(r.Context())
	go a.runReview(bg, reviewID, tenantID, userID, docID, text, in.ContractType, in.Stance)
	pluginlib.WriteJSON(w, 201, map[string]any{"id": reviewID, "status": "running", "document_id": docID, "filename": filename})
}

func (a *App) runReview(ctx context.Context, reviewID, tenantID, userID, docID uuid.UUID, text, contractType, stance string) {
	a.sem <- struct{}{}
	defer func() { <-a.sem }()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()

	fail := func(msg string) {
		_, _ = a.srv.Pool.Exec(context.Background(), `UPDATE plugin_contract.reviews SET status='failed', error=$2, finished_at=now() WHERE id=$1`, reviewID, pluginlib.TruncateRunes(msg, 800))
	}
	dims := contractDimensions(contractType, stance)
	items, statuses, brief, tokens, err := pluginlib.RunReview(ctx, a.srv.SDK, text, dims, pluginlib.ReviewOptions{
		System: contractSystemPrompt, Concurrency: 6, MaxTokens: 2600,
	})
	if err != nil {
		fail(err.Error())
		return
	}
	summary := strings.TrimSpace(brief)
	resp, usage, serr := a.srv.SDK.Chat(ctx, []pluginlib.ChatMessage{
		{Role: "system", Content: contractSummarySystem},
		{Role: "user", Content: "审查概况：\n" + brief + "\n请输出审查总结。"},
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
	if _, uerr := a.srv.Pool.Exec(context.Background(), `UPDATE plugin_contract.reviews SET status='succeeded', summary=$2, dimensions=$3::jsonb, stats=$4::jsonb, usage=$5::jsonb, error='', finished_at=now() WHERE id=$1`,
		reviewID, summary, string(dimsJSON), string(stats), string(usageJSON)); uerr != nil {
		fail("更新审查结果失败: " + uerr.Error())
	}
}

func (a *App) handleListReviews(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	userID, _ := pluginlib.ParseUUID(pc.UserID)
	rows, err := a.srv.Pool.Query(r.Context(), `SELECT `+reviewCols+` FROM plugin_contract.reviews WHERE tenant_id=$1 AND user_id=$2 ORDER BY created_at DESC LIMIT 40`, tenantID, userID)
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
		return
	}
	defer rows.Close()
	out := []reviewRow{}
	for rows.Next() {
		rv, serr := scanReview(rows)
		if serr != nil {
			pluginlib.WriteError(w, 500, "E_INTERNAL", serr.Error())
			return
		}
		out = append(out, rv)
	}
	pluginlib.WriteJSON(w, 200, map[string]any{"items": out})
}

func (a *App) handleGetReview(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	reviewID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "审查 ID 非法")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	rv, err := scanReview(a.srv.Pool.QueryRow(r.Context(), `SELECT `+reviewCols+` FROM plugin_contract.reviews WHERE id=$1 AND tenant_id=$2`, reviewID, tenantID))
	if err != nil {
		pluginlib.WriteError(w, 404, "E_NOT_FOUND", "审查记录不存在")
		return
	}
	items, err := pluginlib.ListItems(r.Context(), a.srv.Pool, schema, tenantID, reviewID)
	if err != nil {
		pluginlib.WriteError(w, 500, "E_INTERNAL", err.Error())
		return
	}
	doc, _, _ := a.loadDocument(r.Context(), tenantID, rv.DocumentID)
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
	a.srv.SDK.Audit(r.Context(), "contract.review.disposition", "review_item", itemID.String(), map[string]any{"review_id": reviewID.String(), "disposition": in.Disposition})
	pluginlib.WriteJSON(w, 200, map[string]any{"item": it})
}

func (a *App) handleReport(w http.ResponseWriter, r *http.Request, pc *pluginlib.Context) {
	reviewID, err := pluginlib.ParseUUID(r.PathValue("id"))
	if err != nil {
		pluginlib.WriteError(w, 400, "E_VALIDATION", "审查 ID 非法")
		return
	}
	tenantID, _ := pluginlib.ParseUUID(pc.TenantID)
	rv, err := scanReview(a.srv.Pool.QueryRow(r.Context(), `SELECT `+reviewCols+` FROM plugin_contract.reviews WHERE id=$1 AND tenant_id=$2`, reviewID, tenantID))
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
	payload := buildReportPayload(rv, items)
	raw, contentType, err := a.srv.SDK.Render(r.Context(), payload)
	if err != nil {
		pluginlib.WriteError(w, 502, "E_RENDER", "报告生成失败: "+err.Error())
		return
	}
	name := strings.TrimSuffix(rv.Filename, path.Ext(rv.Filename)) + "-审查报告.docx"
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+pluginlib.URLPathEscape(name))
	_, _ = w.Write(raw)
}

var riskLabels = map[string]string{"high": "高风险", "medium": "中风险", "low": "低风险", "none": "无风险"}
var dispositionLabels = map[string]string{"pending": "待处理", "accepted": "已采纳", "rejected": "已驳回", "modified": "已修改"}

func buildReportPayload(rv reviewRow, items []pluginlib.ItemRow) map[string]any {
	byDim := map[string][]pluginlib.ItemRow{}
	order := []string{}
	rows := make([][]string, 0, len(items))
	for i, it := range items {
		key := it.Dimension
		if _, ok := byDim[key]; !ok {
			order = append(order, key)
		}
		byDim[key] = append(byDim[key], it)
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
	payload := map[string]any{
		"format": "docx", "title": "合同审查报告", "subtitle": rv.Filename,
		"date": time.Now().Format("2006-01-02"), "content": rv.Summary, "sections": sections,
	}
	if len(rows) > 0 {
		payload["tables"] = []map[string]any{{
			"headers": []string{"序号", "维度", "审查项", "风险", "问题说明", "合同原文", "法律依据", "修改建议", "处置"},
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
