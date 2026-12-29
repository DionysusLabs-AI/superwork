package knowledge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/store"
)

type parsedIR struct {
	Markdown string `json:"markdown"`
	Pages    []struct {
		Page   int     `json:"page"`
		Text   string  `json:"text"`
		Width  float64 `json:"width,omitempty"`
		Height float64 `json:"height,omitempty"`
		Blocks []struct {
			Text string    `json:"text"`
			BBox []float64 `json:"bbox"`
		} `json:"blocks"`
	} `json:"pages"`
	Tables []struct {
		Page     int    `json:"page"`
		Markdown string `json:"markdown"`
	} `json:"tables"`
	Meta map[string]any `json:"meta"`
}

// ProcessDocument is the doc.ingest / kb.sync job handler.
func (s *Service) ProcessDocument(ctx context.Context, docID uuid.UUID) error {
	var dsID, tenantID uuid.UUID
	var s3Key, filename, mime, sha string
	var docVersion int
	err := s.st.Pool.QueryRow(ctx, `SELECT d.dataset_id, ds.tenant_id, d.s3_key, d.filename, d.mime, d.sha256, d.version
		FROM documents d JOIN datasets ds ON ds.id=d.dataset_id WHERE d.id=$1`, docID).Scan(&dsID, &tenantID, &s3Key, &filename, &mime, &sha, &docVersion)
	if store.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if docVersion <= 0 {
		docVersion = 1
	}
	ds, err := s.GetDataset(ctx, tenantID, dsID)
	if err != nil {
		return err
	}
	// 并发保护：同一文档只允许一个处理者（避免同步导入与队列 worker 重复写入分块）
	tag, terr := s.st.Pool.Exec(ctx, `UPDATE documents SET status='parsing', error='', updated_at=now() WHERE id=$1 AND status IN ('pending','failed')`, docID)
	if terr != nil {
		return terr
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	data, err := s.objs.Get(ctx, s3Key)
	if err != nil {
		return s.failDoc(ctx, docID, "读取对象存储失败: "+err.Error())
	}
	ir, err := s.callDocEngineParse(ctx, filename, mime, data)
	if err != nil {
		return s.failDoc(ctx, docID, "docengine 解析失败: "+err.Error())
	}
	irJSON, _ := json.Marshal(ir)
	parsedKey := s3Key + ".parsed.json"
	_ = s.objs.Put(ctx, parsedKey, irJSON, "application/json")
	_, _ = s.st.Pool.Exec(ctx, `UPDATE documents SET status='indexing', page_count=$2, updated_at=now() WHERE id=$1`, docID, len(ir.Pages))
	// 版本记录按文档当前 version 写入（替换内容会生成新 version），解析成功后才替换旧分块
	_, _ = s.st.Pool.Exec(ctx, `INSERT INTO document_versions(document_id,version,s3_key,sha256,parsed_s3_key,page_count)
		VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (document_id,version) DO UPDATE SET s3_key=EXCLUDED.s3_key, sha256=EXCLUDED.sha256, parsed_s3_key=EXCLUDED.parsed_s3_key, page_count=EXCLUDED.page_count`,
		docID, docVersion, s3Key, sha, parsedKey, len(ir.Pages))

	drafts := buildChunks(ir, ds.ChunkPolicy)
	if _, err := s.st.Pool.Exec(ctx, `DELETE FROM chunks WHERE document_id=$1`, docID); err != nil {
		return err
	}
	var versionID uuid.UUID
	if err := s.st.Pool.QueryRow(ctx, `SELECT id FROM document_versions WHERE document_id=$1 AND version=$2`, docID, docVersion).Scan(&versionID); err != nil {
		return err
	}
	cfgName := "simple"
	if s.chineseFTS {
		cfgName = "chinese"
	}
	for i, d := range drafts {
		if strings.TrimSpace(d.Text) == "" {
			continue
		}
		bboxJSON, _ := json.Marshal(d.BBox)
		metaJSON, _ := json.Marshal(d.Meta)
		ftsText := d.Text
		if !s.chineseFTS {
			ftsText = bigramText(d.Text)
		}
		_, err := s.st.Pool.Exec(ctx, `
			INSERT INTO chunks(tenant_id,dataset_id,document_id,document_version_id,seq,text,page_from,page_to,bbox,section_path,meta,acl_scope,tsv)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12, to_tsvector($13::regconfig,$14))`,
			tenantID, dsID, docID, versionID, i, d.Text, d.PageFrom, d.PageTo, bboxJSON, d.SectionPath, metaJSON, "ds:"+dsID.String(), cfgName, ftsText)
		if err != nil {
			return err
		}
	}
	// embeddings: use dataset.embedding_model, otherwise default embedding provider if one exists
	embedKey := ds.EmbeddingModel
	if embedKey == "" {
		if p, perr := s.mw.ResolveEmbedding(ctx, tenantID, ""); perr == nil {
			embedKey = p.Key
		}
	}
	if embedKey != "" && len(drafts) > 0 {
		if err := s.embedChunks(ctx, tenantID, docID, embedKey); err != nil {
			return s.failDoc(ctx, docID, err.Error())
		}
	}
	_, err = s.st.Pool.Exec(ctx, `UPDATE documents SET status='ready', updated_at=now(),
		sync_status = CASE WHEN drive_file_id IS NOT NULL THEN 'synced' ELSE sync_status END,
		sync_error = CASE WHEN drive_file_id IS NOT NULL THEN '' ELSE sync_error END
		WHERE id=$1`, docID)
	return err
}

func (s *Service) failDoc(ctx context.Context, docID uuid.UUID, msg string) error {
	if len(msg) > 1000 {
		msg = msg[:1000]
	}
	_, _ = s.st.Pool.Exec(ctx, `UPDATE documents SET status='failed', error=$2, updated_at=now(),
		sync_status = CASE WHEN drive_file_id IS NOT NULL THEN 'failed' ELSE sync_status END,
		sync_error = CASE WHEN drive_file_id IS NOT NULL THEN $2 ELSE sync_error END
		WHERE id=$1`, docID, msg)
	return fmt.Errorf("%s", msg)
}

func (s *Service) embedChunks(ctx context.Context, tenantID, docID uuid.UUID, embedKey string) error {
	rows, err := s.st.Pool.Query(ctx, `SELECT id, text FROM chunks WHERE document_id=$1 ORDER BY seq`, docID)
	if err != nil {
		return err
	}
	type item struct {
		id   uuid.UUID
		text string
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.text); err != nil {
			rows.Close()
			return err
		}
		items = append(items, it)
	}
	rows.Close()
	if len(items) == 0 {
		return nil
	}
	const batch = 16
	for i := 0; i < len(items); i += batch {
		end := i + batch
		if end > len(items) {
			end = len(items)
		}
		texts := make([]string, 0, end-i)
		for _, it := range items[i:end] {
			texts = append(texts, it.text)
		}
		vecs, modelKey, err := s.mw.Embed(ctx, tenantID, embedKey, texts)
		if err != nil {
			return err
		}
		for j, v := range vecs {
			if len(v) != 1024 {
				return apperr.New(apperr.CodeModelUnavailable, fmt.Sprintf("embedding 维度必须为 1024，实际 %d", len(v)))
			}
			if _, err := s.st.Pool.Exec(ctx, `INSERT INTO chunk_embeddings(chunk_id,model,dim,embedding) VALUES ($1,$2,1024,$3::vector)
				ON CONFLICT (chunk_id,model) DO UPDATE SET embedding=EXCLUDED.embedding`, items[i+j].id, modelKey, vectorLiteral(v)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) callDocEngineParse(ctx context.Context, filename, mime string, data []byte) (*parsedIR, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", filename)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(data); err != nil {
		return nil, err
	}
	_ = w.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.docEngine+"/parse", &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := s.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("docengine status %d: %s", resp.StatusCode, truncateStr(string(raw), 200))
	}
	var ir parsedIR
	if err := json.Unmarshal(raw, &ir); err != nil {
		return nil, err
	}
	return &ir, nil
}

type chunkDraft struct {
	Text        string
	PageFrom    int
	PageTo      int
	BBox        []float64
	SectionPath string
	Meta        map[string]any
}

func buildChunks(ir *parsedIR, policyRaw json.RawMessage) []chunkDraft {
	policy := map[string]any{}
	_ = json.Unmarshal(policyRaw, &policy)
	strategy, _ := policy["strategy"].(string)
	maxChars := intFromAny(policy["max_chars"], 800)
	if maxChars < 100 {
		maxChars = 800
	}
	overlap := intFromAny(policy["overlap"], 80)
	if overlap < 0 || overlap >= maxChars {
		overlap = maxChars / 10
	}
	switch strategy {
	case "table":
		var out []chunkDraft
		for _, t := range ir.Tables {
			lines := strings.Split(strings.TrimSpace(t.Markdown), "\n")
			for i := 0; i < len(lines); i += 12 {
				end := i + 12
				if end > len(lines) {
					end = len(lines)
				}
				out = append(out, chunkDraft{Text: strings.Join(lines[i:end], "\n"), PageFrom: t.Page, PageTo: t.Page, BBox: fullPageBox(), Meta: map[string]any{"strategy": "table"}})
			}
		}
		if len(out) > 0 {
			return out
		}
		return buildChunks(ir, json.RawMessage(`{"strategy":"general"}`))
	case "parent_child":
		parents := buildGeneral(ir, maxChars*2, overlap*2)
		var out []chunkDraft
		for _, p := range parents {
			for _, c := range splitRunes(p.Text, maxChars/2, 0) {
				out = append(out, chunkDraft{Text: c, PageFrom: p.PageFrom, PageTo: p.PageTo, BBox: p.BBox, SectionPath: p.SectionPath, Meta: map[string]any{"strategy": "parent_child", "parent_text": p.Text}})
			}
		}
		return out
	case "qa":
		var out []chunkDraft
		for _, pg := range ir.Pages {
			var cur []string
			flush := func() {
				if len(cur) > 0 {
					if t := strings.TrimSpace(strings.Join(cur, "\n")); t != "" {
						out = append(out, chunkDraft{Text: t, PageFrom: pg.Page, PageTo: pg.Page, BBox: fullPageBox(), Meta: map[string]any{"strategy": "qa"}})
					}
					cur = nil
				}
			}
			for _, ln := range strings.Split(pg.Text, "\n") {
				if strings.TrimSpace(ln) == "" && len(cur) > 0 {
					flush()
					continue
				}
				cur = append(cur, ln)
			}
			flush()
		}
		if len(out) > 0 {
			return out
		}
		return buildChunks(ir, json.RawMessage(`{"strategy":"general"}`))
	default:
		return buildGeneral(ir, maxChars, overlap)
	}
}

func buildGeneral(ir *parsedIR, maxChars, overlap int) []chunkDraft {
	var out []chunkDraft
	for _, pg := range ir.Pages {
		var cur strings.Builder
		var bbox []float64
		flush := func() {
			text := strings.TrimSpace(cur.String())
			if text != "" {
				out = append(out, chunkDraft{Text: text, PageFrom: pg.Page, PageTo: pg.Page, BBox: bbox, Meta: map[string]any{"strategy": "general"}})
			}
			cur.Reset()
			bbox = nil
		}
		if len(pg.Blocks) == 0 {
			for _, part := range splitRunes(strings.TrimSpace(pg.Text), maxChars, overlap) {
				out = append(out, chunkDraft{Text: part, PageFrom: pg.Page, PageTo: pg.Page, BBox: fullPageBox(), Meta: map[string]any{"strategy": "general"}})
			}
			continue
		}
		for _, b := range pg.Blocks {
			t := strings.TrimSpace(b.Text)
			if t == "" {
				continue
			}
			if utf8.RuneCountInString(cur.String())+utf8.RuneCountInString(t) > maxChars && cur.Len() > 0 {
				flush()
			}
			if utf8.RuneCountInString(t) > maxChars {
				flush()
				for _, part := range splitRunes(t, maxChars, overlap) {
					out = append(out, chunkDraft{Text: part, PageFrom: pg.Page, PageTo: pg.Page, BBox: b.BBox, Meta: map[string]any{"strategy": "general"}})
				}
				continue
			}
			if cur.Len() > 0 {
				cur.WriteString("\n")
			}
			cur.WriteString(t)
			bbox = unionBox(bbox, b.BBox)
		}
		flush()
	}
	return out
}

func splitRunes(text string, maxChars, overlap int) []string {
	rs := []rune(strings.TrimSpace(text))
	if len(rs) == 0 {
		return nil
	}
	if len(rs) <= maxChars {
		return []string{string(rs)}
	}
	var out []string
	step := maxChars - overlap
	if step <= 0 {
		step = maxChars
	}
	for i := 0; i < len(rs); i += step {
		end := i + maxChars
		if end > len(rs) {
			end = len(rs)
		}
		out = append(out, string(rs[i:end]))
		if end == len(rs) {
			break
		}
	}
	return out
}

func unionBox(a, b []float64) []float64 {
	if len(a) != 4 {
		return b
	}
	if len(b) != 4 {
		return a
	}
	return []float64{minF(a[0], b[0]), minF(a[1], b[1]), maxF(a[2], b[2]), maxF(a[3], b[3])}
}
func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
func fullPageBox() []float64 { return []float64{0, 0, 595, 842} }

func intFromAny(v any, def int) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case string:
		if n, err := strconv.Atoi(x); err == nil {
			return n
		}
	}
	return def
}

// bigramText inserts CJK bigrams as separate tokens for the 'simple' FTS config fallback.
func bigramText(s string) string {
	rs := []rune(s)
	var parts []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			parts = append(parts, string(cur))
			cur = nil
		}
	}
	for i, r := range rs {
		if isCJK(r) {
			flush()
			if i+1 < len(rs) && isCJK(rs[i+1]) {
				parts = append(parts, string([]rune{r, rs[i+1]}))
			} else {
				parts = append(parts, string(r))
			}
		} else if r == ' ' || r == '\n' || r == '\t' || r == '\r' || r == '，' || r == '。' || r == '、' || r == '；' || r == '：' {
			flush()
		} else {
			cur = append(cur, r)
		}
	}
	flush()
	return strings.Join(parts, " ")
}

func isCJK(r rune) bool { return r >= 0x4E00 && r <= 0x9FFF }

func ftsQueryText(q string) string {
	toks := strings.Fields(bigramText(q))
	if len(toks) == 0 {
		return ""
	}
	for i, t := range toks {
		toks[i] = strings.ReplaceAll(strings.ReplaceAll(t, "'", ""), ":", "")
	}
	return strings.Join(toks, " | ")
}

func vectorLiteral(v []float32) string {
	var sb strings.Builder
	sb.WriteByte('[')
	for i, x := range v {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(strconv.FormatFloat(float64(x), 'f', 6, 64))
	}
	sb.WriteByte(']')
	return sb.String()
}

func truncateStr(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// ExtractText parses an uploaded document via docengine and returns plain text/markdown
// for chat attachment context (not persisted to any knowledge dataset).
func (s *Service) ExtractText(ctx context.Context, filename, mime string, data []byte) (string, error) {
	ir, err := s.callDocEngineParse(ctx, filename, mime, data)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(ir.Markdown) != "" {
		return ir.Markdown, nil
	}
	var sb strings.Builder
	for _, pg := range ir.Pages {
		if t := strings.TrimSpace(pg.Text); t != "" {
			sb.WriteString(t)
			sb.WriteString("\n\n")
		}
	}
	for _, tb := range ir.Tables {
		if t := strings.TrimSpace(tb.Markdown); t != "" {
			sb.WriteString(t)
			sb.WriteString("\n\n")
		}
	}
	return strings.TrimSpace(sb.String()), nil
}

// ErrOCRUnavailable is returned when the docengine sidecar does not have PaddleOCR installed.
var ErrOCRUnavailable = errors.New("ocr unavailable")

// OCR extracts text from an image through docengine's PaddleOCR endpoint.
func (s *Service) OCR(ctx context.Context, filename string, data []byte) (string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", filename)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(data); err != nil {
		return "", err
	}
	_ = w.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.docEngine+"/ocr", &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := s.hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == http.StatusNotImplemented || resp.StatusCode == http.StatusServiceUnavailable {
		return "", ErrOCRUnavailable
	}
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("docengine ocr status %d: %s", resp.StatusCode, truncateStr(string(raw), 200))
	}
	var out struct {
		Text  string `json:"text"`
		Lines []struct {
			Text string `json:"text"`
		} `json:"lines"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	if strings.TrimSpace(out.Text) == "" && len(out.Lines) > 0 {
		parts := make([]string, 0, len(out.Lines))
		for _, l := range out.Lines {
			parts = append(parts, l.Text)
		}
		out.Text = strings.Join(parts, "\n")
	}
	return strings.TrimSpace(out.Text), nil
}

// ParseStructured calls docengine /parse and returns the raw parsed IR map
// (markdown, pages[{page,width,height,text,blocks[{text,bbox}]}], tables, meta).
func (s *Service) ParseStructured(ctx context.Context, filename, mime string, data []byte) (map[string]any, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", filename)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(data); err != nil {
		return nil, err
	}
	_ = w.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.docEngine+"/parse", &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := s.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("docengine status %d: %s", resp.StatusCode, truncateStr(string(raw), 200))
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}
