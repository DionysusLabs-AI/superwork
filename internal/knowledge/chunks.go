package knowledge

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/store"
)

func (s *Service) ftsConfigName() string {
	if s.chineseFTS {
		return "chinese"
	}
	return "simple"
}

func (s *Service) ftsTextOf(text string) string {
	if s.chineseFTS {
		return text
	}
	return bigramText(text)
}

// documentEmbedKey resolves the embedding provider key for a dataset (explicit or tenant default).
func (s *Service) documentEmbedKey(ctx context.Context, tenantID uuid.UUID, datasetID uuid.UUID) string {
	var embModel string
	_ = s.st.Pool.QueryRow(ctx, `SELECT COALESCE(embedding_model,'') FROM datasets WHERE id=$1 AND tenant_id=$2`, datasetID, tenantID).Scan(&embModel)
	if embModel != "" {
		return embModel
	}
	if p, err := s.mw.ResolveEmbedding(ctx, tenantID, ""); err == nil {
		return p.Key
	}
	return ""
}

// ReindexDocument removes existing chunks and re-parses/re-chunks/re-embeds the document.
func (s *Service) ReindexDocument(ctx context.Context, tenantID, docID uuid.UUID) error {
	var status string
	err := s.st.Pool.QueryRow(ctx, `SELECT status FROM documents WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL`, docID, tenantID).Scan(&status)
	if store.IsNoRows(err) {
		return apperr.New(apperr.CodeNotFound, "文档不存在")
	}
	if err != nil {
		return err
	}
	if _, err := s.st.Pool.Exec(ctx, `DELETE FROM chunks WHERE document_id=$1`, docID); err != nil {
		return err
	}
	if _, err := s.st.Pool.Exec(ctx, `UPDATE documents SET status='pending', error='', updated_at=now() WHERE id=$1`, docID); err != nil {
		return err
	}
	return s.ProcessDocument(ctx, docID)
}

// ReindexDataset resets chunks for all documents in a dataset and rebuilds them with the current chunk policy.
func (s *Service) ReindexDataset(ctx context.Context, tenantID, datasetID uuid.UUID) (int, error) {
	if _, err := s.GetDataset(ctx, tenantID, datasetID); err != nil {
		return 0, err
	}
	rows, err := s.st.Pool.Query(ctx, `SELECT id FROM documents WHERE dataset_id=$1 AND tenant_id=$2 AND deleted_at IS NULL ORDER BY created_at`, datasetID, tenantID)
	if err != nil {
		return 0, err
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if _, err := s.st.Pool.Exec(ctx, `DELETE FROM chunks WHERE dataset_id=$1`, datasetID); err != nil {
		return 0, err
	}
	done := 0
	var lastErr error
	for _, id := range ids {
		if _, err := s.st.Pool.Exec(ctx, `UPDATE documents SET status='pending', error='', updated_at=now() WHERE id=$1`, id); err != nil {
			lastErr = err
			continue
		}
		if err := s.ProcessDocument(ctx, id); err != nil {
			lastErr = err
			continue
		}
		done++
	}
	if done == 0 && lastErr != nil {
		return 0, lastErr
	}
	return done, nil
}

// SetDocumentEnabled toggles whether a document participates in retrieval.
func (s *Service) SetDocumentEnabled(ctx context.Context, tenantID, docID uuid.UUID, enabled bool) error {
	tag, err := s.st.Pool.Exec(ctx, `UPDATE documents SET enabled=$3, updated_at=now() WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL`, docID, tenantID, enabled)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.New(apperr.CodeNotFound, "文档不存在")
	}
	return nil
}

// ListChunks returns chunks for preview / management (includes enabled state).
func (s *Service) ListChunksFull(ctx context.Context, tenantID, docID uuid.UUID, limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.st.Pool.Query(ctx, `SELECT c.id,c.seq,c.text,c.page_from,c.page_to,c.section_path,c.bbox,c.enabled,c.updated_at,c.meta FROM chunks c
		JOIN documents d ON d.id=c.document_id WHERE c.document_id=$1 AND d.tenant_id=$2 ORDER BY c.seq LIMIT $3`, docID, tenantID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var seq, pf, pt int
		var text, section string
		var bbox, meta []byte
		var enabled bool
		var updated time.Time
		if err := rows.Scan(&id, &seq, &text, &pf, &pt, &section, &bbox, &enabled, &updated, &meta); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "seq": seq, "text": text, "page_from": pf, "page_to": pt, "section_path": section, "bbox": json.RawMessage(bbox), "enabled": enabled, "updated_at": updated, "meta": json.RawMessage(meta)})
	}
	return out, rows.Err()
}

func (s *Service) chunkWithDoc(ctx context.Context, tenantID, chunkID uuid.UUID) (docID, datasetID uuid.UUID, err error) {
	err = s.st.Pool.QueryRow(ctx, `SELECT c.document_id, c.dataset_id FROM chunks c JOIN documents d ON d.id=c.document_id WHERE c.id=$1 AND d.tenant_id=$2`, chunkID, tenantID).Scan(&docID, &datasetID)
	if store.IsNoRows(err) {
		return uuid.Nil, uuid.Nil, apperr.New(apperr.CodeNotFound, "分块不存在")
	}
	return docID, datasetID, err
}

// UpdateChunk edits chunk text and/or enabled state; text edits refresh FTS and embeddings.
func (s *Service) UpdateChunk(ctx context.Context, tenantID, chunkID uuid.UUID, text *string, enabled *bool) (map[string]any, error) {
	docID, datasetID, err := s.chunkWithDoc(ctx, tenantID, chunkID)
	if err != nil {
		return nil, err
	}
	if text != nil {
		nt := strings.TrimSpace(*text)
		if nt == "" {
			return nil, apperr.New(apperr.CodeValidation, "分块内容不能为空")
		}
		cfg := s.ftsConfigName()
		if _, err := s.st.Pool.Exec(ctx, `UPDATE chunks SET text=$2, tsv=to_tsvector($3::regconfig,$4), updated_at=now() WHERE id=$1`, chunkID, nt, cfg, s.ftsTextOf(nt)); err != nil {
			return nil, err
		}
	}
	if enabled != nil {
		if _, err := s.st.Pool.Exec(ctx, `UPDATE chunks SET enabled=$2, updated_at=now() WHERE id=$1`, chunkID, *enabled); err != nil {
			return nil, err
		}
	}
	if text != nil {
		if key := s.documentEmbedKey(ctx, tenantID, datasetID); key != "" {
			if err := s.embedChunks(ctx, tenantID, docID, key); err != nil {
				return nil, err
			}
		}
	}
	var seq, pf, pt int
	var t, section string
	var en bool
	var upd time.Time
	if err := s.st.Pool.QueryRow(ctx, `SELECT seq,text,page_from,page_to,section_path,enabled,updated_at FROM chunks WHERE id=$1`, chunkID).Scan(&seq, &t, &pf, &pt, &section, &en, &upd); err != nil {
		return nil, err
	}
	return map[string]any{"id": chunkID, "seq": seq, "text": t, "page_from": pf, "page_to": pt, "section_path": section, "enabled": en, "updated_at": upd}, nil
}

// AddChunk manually appends a chunk to a document.
func (s *Service) AddChunk(ctx context.Context, tenantID, docID uuid.UUID, text string, pageFrom, pageTo int) (map[string]any, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, apperr.New(apperr.CodeValidation, "分块内容不能为空")
	}
	var datasetID uuid.UUID
	err := s.st.Pool.QueryRow(ctx, `SELECT dataset_id FROM documents WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL`, docID, tenantID).Scan(&datasetID)
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "文档不存在")
	}
	if err != nil {
		return nil, err
	}
	var versionID *uuid.UUID
	var vid uuid.UUID
	if verr := s.st.Pool.QueryRow(ctx, `SELECT id FROM document_versions WHERE document_id=$1 ORDER BY version DESC LIMIT 1`, docID).Scan(&vid); verr == nil {
		versionID = &vid
	}
	if pageFrom <= 0 {
		pageFrom = 1
	}
	if pageTo < pageFrom {
		pageTo = pageFrom
	}
	var seq int
	_ = s.st.Pool.QueryRow(ctx, `SELECT COALESCE(MAX(seq),-1)+1 FROM chunks WHERE document_id=$1`, docID).Scan(&seq)
	id := uuid.New()
	cfg := s.ftsConfigName()
	meta, _ := json.Marshal(map[string]any{"strategy": "manual"})
	if _, err := s.st.Pool.Exec(ctx, `INSERT INTO chunks(id,tenant_id,dataset_id,document_id,document_version_id,seq,text,page_from,page_to,bbox,section_path,meta,acl_scope,tsv)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'null'::jsonb,'',$10,$11,to_tsvector($12::regconfig,$13))`,
		id, tenantID, datasetID, docID, versionID, seq, text, pageFrom, pageTo, string(meta), "ds:"+datasetID.String(), cfg, s.ftsTextOf(text)); err != nil {
		return nil, err
	}
	if key := s.documentEmbedKey(ctx, tenantID, datasetID); key != "" {
		_ = s.embedChunks(ctx, tenantID, docID, key)
	}
	return map[string]any{"id": id, "seq": seq, "text": text, "page_from": pageFrom, "page_to": pageTo, "enabled": true}, nil
}

// DeleteChunk removes one chunk (its embeddings cascade).
func (s *Service) DeleteChunk(ctx context.Context, tenantID, chunkID uuid.UUID) error {
	if _, _, err := s.chunkWithDoc(ctx, tenantID, chunkID); err != nil {
		return err
	}
	_, err := s.st.Pool.Exec(ctx, `DELETE FROM chunks WHERE id=$1`, chunkID)
	return err
}
