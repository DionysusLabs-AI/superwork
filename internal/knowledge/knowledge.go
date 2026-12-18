package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"superwork/internal/apperr"
	"superwork/internal/authz"
	"superwork/internal/jobs"
	"superwork/internal/modelgw"
	"superwork/internal/objstore"
	"superwork/internal/store"
)

type Dataset struct {
	ID             uuid.UUID       `json:"id"`
	TenantID       uuid.UUID       `json:"tenant_id"`
	SpaceID        uuid.UUID       `json:"space_id"`
	Name           string          `json:"name"`
	Description    string          `json:"description"`
	Classification int             `json:"classification"`
	EmbeddingModel string          `json:"embedding_model"`
	ChunkPolicy    json.RawMessage `json:"chunk_policy"`
	Shared         bool            `json:"shared"`
	DocCount       int             `json:"doc_count,omitempty"`
	ChunkCount     int             `json:"chunk_count,omitempty"`
	SpaceName      string          `json:"space_name,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

type Document struct {
	ID        uuid.UUID `json:"id"`
	TenantID  uuid.UUID `json:"tenant_id"`
	DatasetID uuid.UUID `json:"dataset_id"`
	Filename  string    `json:"filename"`
	Mime      string    `json:"mime"`
	Size      int64     `json:"size"`
	S3Key     string    `json:"s3_key"`
	SHA256    string    `json:"sha256"`
	Version   int       `json:"version"`
	Status    string    `json:"status"`
	Error     string    `json:"error"`
	PageCount int       `json:"page_count"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Citation struct {
	DocumentID        uuid.UUID `json:"document_id"`
	DocumentVersionID uuid.UUID `json:"document_version_id"`
	ChunkID           uuid.UUID `json:"chunk_id"`
	DatasetID         uuid.UUID `json:"dataset_id"`
	Filename          string    `json:"filename"`
	Version           int       `json:"version"`
	PageFrom          int       `json:"page_from"`
	PageTo            int       `json:"page_to"`
	BBox              []float64 `json:"bbox,omitempty"`
	Quote             string    `json:"quote"`
	SHA256            string    `json:"sha256"`
	Score             float64   `json:"score"`
	SectionPath       string    `json:"section_path,omitempty"`
}

type SearchRequest struct {
	Query      string      `json:"query"`
	DatasetIDs []uuid.UUID `json:"dataset_ids"`
	TopK       int         `json:"top_k"`
	Mode       string      `json:"mode"`
	Rerank     bool        `json:"rerank"`
}

type SearchResult struct {
	Hits      []Citation `json:"hits"`
	LatencyMS int        `json:"latency_ms"`
	Mode      string     `json:"mode"`
	Degraded  string     `json:"degraded,omitempty"`
}

type Service struct {
	st         *store.Store
	mw         *modelgw.Service
	objs       *objstore.Store
	docEngine  string
	hc         *http.Client
	chineseFTS bool
}

func New(st *store.Store, mw *modelgw.Service, objs *objstore.Store, docEngine string) *Service {
	s := &Service{st: st, mw: mw, objs: objs, docEngine: strings.TrimRight(docEngine, "/"), hc: &http.Client{Timeout: 120 * time.Second}}
	_ = st.Pool.QueryRow(context.Background(), `SELECT EXISTS(SELECT 1 FROM pg_ts_config WHERE cfgname='chinese')`).Scan(&s.chineseFTS)
	return s
}

func (s *Service) ChineseFTS() bool { return s.chineseFTS }

// ---------- datasets ----------

func (s *Service) CreateDataset(ctx context.Context, tenantID, spaceID, createdBy uuid.UUID, name, desc string, classification int, embeddingModel string, chunkPolicy map[string]any, shared bool) (*Dataset, error) {
	if strings.TrimSpace(name) == "" {
		return nil, apperr.New(apperr.CodeValidation, "数据集名称不能为空")
	}
	if classification < 0 || classification > 3 {
		classification = 1
	}
	if chunkPolicy == nil {
		chunkPolicy = map[string]any{"strategy": "general", "max_chars": 800, "overlap": 80}
	}
	cp, _ := json.Marshal(chunkPolicy)
	var ds Dataset
	err := s.st.Pool.QueryRow(ctx, `INSERT INTO datasets(tenant_id,space_id,name,description,classification,embedding_model,chunk_policy,shared,created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id,tenant_id,space_id,name,description,classification,embedding_model,chunk_policy,shared,created_at,updated_at`,
		tenantID, spaceID, name, desc, classification, embeddingModel, cp, shared, createdBy).
		Scan(&ds.ID, &ds.TenantID, &ds.SpaceID, &ds.Name, &ds.Description, &ds.Classification, &ds.EmbeddingModel, &ds.ChunkPolicy, &ds.Shared, &ds.CreatedAt, &ds.UpdatedAt)
	return &ds, err
}

func (s *Service) ListDatasets(ctx context.Context, scope *authz.Scope, spaceID *uuid.UUID) ([]Dataset, error) {
	q := `SELECT d.id,d.tenant_id,d.space_id,d.name,d.description,d.classification,d.embedding_model,d.chunk_policy,d.shared,d.created_at,d.updated_at,
		sp.name, (SELECT count(*) FROM documents doc WHERE doc.dataset_id=d.id AND doc.deleted_at IS NULL),
		(SELECT count(*) FROM chunks c WHERE c.dataset_id=d.id)
		FROM datasets d JOIN spaces sp ON sp.id=d.space_id
		WHERE d.tenant_id=$1 AND ($2 OR d.shared OR d.space_id = ANY($3)) AND d.classification <= $4`
	args := []any{scope.TenantID, scope.IsTenantAdmin, scope.SpaceIDs, scope.ClassificationMax}
	if spaceID != nil {
		args = append(args, *spaceID)
		q += fmt.Sprintf(" AND d.space_id=$%d", len(args))
	}
	q += ` ORDER BY d.created_at DESC`
	rows, err := s.st.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Dataset{}
	for rows.Next() {
		var d Dataset
		if err := rows.Scan(&d.ID, &d.TenantID, &d.SpaceID, &d.Name, &d.Description, &d.Classification, &d.EmbeddingModel, &d.ChunkPolicy, &d.Shared, &d.CreatedAt, &d.UpdatedAt, &d.SpaceName, &d.DocCount, &d.ChunkCount); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Service) GetDataset(ctx context.Context, tenantID, id uuid.UUID) (*Dataset, error) {
	var d Dataset
	err := s.st.Pool.QueryRow(ctx, `SELECT id,tenant_id,space_id,name,description,classification,embedding_model,chunk_policy,shared,created_at,updated_at FROM datasets WHERE id=$1 AND tenant_id=$2`, id, tenantID).
		Scan(&d.ID, &d.TenantID, &d.SpaceID, &d.Name, &d.Description, &d.Classification, &d.EmbeddingModel, &d.ChunkPolicy, &d.Shared, &d.CreatedAt, &d.UpdatedAt)
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "数据集不存在")
	}
	return &d, err
}

func (s *Service) UpdateDataset(ctx context.Context, tenantID, id uuid.UUID, spaceID *uuid.UUID, name, desc *string, classification *int, embeddingModel *string, chunkPolicy map[string]any, shared *bool) (*Dataset, error) {
	d, err := s.GetDataset(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if name != nil && *name != "" {
		d.Name = *name
	}
	if desc != nil {
		d.Description = *desc
	}
	if classification != nil && *classification >= 0 && *classification <= 3 {
		d.Classification = *classification
	}
	if embeddingModel != nil {
		d.EmbeddingModel = *embeddingModel
	}
	if shared != nil {
		d.Shared = *shared
	}
	cp := d.ChunkPolicy
	if chunkPolicy != nil {
		cp, _ = json.Marshal(chunkPolicy)
	}
	if spaceID != nil {
		d.SpaceID = *spaceID
	}
	_, err = s.st.Pool.Exec(ctx, `UPDATE datasets SET space_id=$1,name=$2,description=$3,classification=$4,embedding_model=$5,chunk_policy=$6,shared=$7,updated_at=now() WHERE id=$8 AND tenant_id=$9`,
		d.SpaceID, d.Name, d.Description, d.Classification, d.EmbeddingModel, cp, d.Shared, id, tenantID)
	if err != nil {
		return nil, err
	}
	return s.GetDataset(ctx, tenantID, id)
}

func (s *Service) DeleteDataset(ctx context.Context, tenantID, id uuid.UUID, force bool) error {
	if !force {
		var refs int
		_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM app_resources WHERE resource_type='dataset' AND resource_id=$1`, id).Scan(&refs)
		if refs > 0 {
			return apperr.New(apperr.CodeConflict, "该知识库正在被应用引用，暂无法删除")
		}
	}
	_, err := s.st.Pool.Exec(ctx, `DELETE FROM datasets WHERE id=$1 AND tenant_id=$2`, id, tenantID)
	return err
}

// ---------- documents ----------

func (s *Service) UploadDocument(ctx context.Context, tenantID, datasetID, userID uuid.UUID, filename, mime string, data []byte) (*Document, bool, error) {
	ds, err := s.GetDataset(ctx, tenantID, datasetID)
	if err != nil {
		return nil, false, err
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	var existing Document
	err = s.st.Pool.QueryRow(ctx, `SELECT id,tenant_id,dataset_id,filename,mime,size,s3_key,sha256,version,status,error,page_count,created_at,updated_at
		FROM documents WHERE dataset_id=$1 AND sha256=$2 AND deleted_at IS NULL`, datasetID, sha).
		Scan(&existing.ID, &existing.TenantID, &existing.DatasetID, &existing.Filename, &existing.Mime, &existing.Size, &existing.S3Key, &existing.SHA256, &existing.Version, &existing.Status, &existing.Error, &existing.PageCount, &existing.CreatedAt, &existing.UpdatedAt)
	if err == nil {
		return &existing, true, nil
	}
	if !store.IsNoRows(err) {
		return nil, false, err
	}
	docID := uuid.New()
	key := objstore.SafeKey("tenants", tenantID.String(), "datasets", ds.ID.String(), docID.String(), "v1", filename)
	if err := s.objs.Put(ctx, key, data, mime); err != nil {
		return nil, false, fmt.Errorf("s3 put: %w", err)
	}
	doc := &Document{ID: docID, TenantID: tenantID, DatasetID: datasetID, Filename: filename, Mime: mime, Size: int64(len(data)), S3Key: key, SHA256: sha, Version: 1, Status: "pending"}
	err = s.st.Tx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO documents(id,tenant_id,dataset_id,filename,mime,size,s3_key,sha256,version,status,created_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,1,'pending',$9)`,
			doc.ID, tenantID, datasetID, filename, mime, len(data), key, sha, userID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO document_versions(document_id,version,s3_key,sha256) VALUES ($1,1,$2,$3)`, doc.ID, key, sha)
		if err != nil {
			return err
		}
		_, err = jobs.Enqueue(ctx, tx, "doc.ingest", map[string]any{"document_id": doc.ID.String()})
		return err
	})
	if err != nil {
		return nil, false, err
	}
	_ = s.st.Pool.QueryRow(ctx, `SELECT created_at,updated_at FROM documents WHERE id=$1`, doc.ID).Scan(&doc.CreatedAt, &doc.UpdatedAt)
	return doc, false, nil
}

func (s *Service) ListDocuments(ctx context.Context, tenantID, datasetID uuid.UUID) ([]Document, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT id,tenant_id,dataset_id,filename,mime,size,s3_key,sha256,version,status,error,page_count,created_at,updated_at
		FROM documents WHERE tenant_id=$1 AND dataset_id=$2 AND deleted_at IS NULL ORDER BY created_at DESC`, tenantID, datasetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Document{}
	for rows.Next() {
		var d Document
		if err := rows.Scan(&d.ID, &d.TenantID, &d.DatasetID, &d.Filename, &d.Mime, &d.Size, &d.S3Key, &d.SHA256, &d.Version, &d.Status, &d.Error, &d.PageCount, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Service) GetDocument(ctx context.Context, tenantID, id uuid.UUID) (*Document, error) {
	var d Document
	err := s.st.Pool.QueryRow(ctx, `SELECT id,tenant_id,dataset_id,filename,mime,size,s3_key,sha256,version,status,error,page_count,created_at,updated_at
		FROM documents WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL`, id, tenantID).
		Scan(&d.ID, &d.TenantID, &d.DatasetID, &d.Filename, &d.Mime, &d.Size, &d.S3Key, &d.SHA256, &d.Version, &d.Status, &d.Error, &d.PageCount, &d.CreatedAt, &d.UpdatedAt)
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "文档不存在")
	}
	return &d, err
}

func (s *Service) DeleteDocument(ctx context.Context, tenantID, id uuid.UUID) error {
	_, err := s.st.Pool.Exec(ctx, `UPDATE documents SET deleted_at=now(), updated_at=now() WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL`, id, tenantID)
	return err
}

// ListChunks returns chunks for preview.
func (s *Service) ListChunks(ctx context.Context, tenantID, docID uuid.UUID, limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.st.Pool.Query(ctx, `SELECT c.id,c.seq,c.text,c.page_from,c.page_to,c.section_path,c.bbox FROM chunks c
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
		var bbox []byte
		if err := rows.Scan(&id, &seq, &text, &pf, &pt, &section, &bbox); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "seq": seq, "text": text, "page_from": pf, "page_to": pt, "section_path": section, "bbox": json.RawMessage(bbox)})
	}
	return out, rows.Err()
}
