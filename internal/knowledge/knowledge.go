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
	ChunkPolicy     json.RawMessage `json:"chunk_policy"`
	Shared          bool            `json:"shared"`
	Enabled         bool            `json:"enabled"`
	Visibility      string          `json:"visibility"`
	OwnerDeptID     *uuid.UUID      `json:"owner_dept_id,omitempty"`
	RetrievalPolicy json.RawMessage `json:"retrieval_policy"`
	CreatedBy       *uuid.UUID      `json:"created_by,omitempty"`
	DocCount        int             `json:"doc_count,omitempty"`
	ChunkCount      int             `json:"chunk_count,omitempty"`
	SpaceName       string          `json:"space_name,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

// DatasetVisible applies the dataset ACL (visibility + creator + grants + space membership).
func DatasetVisible(scope *authz.Scope, d *Dataset) bool {
	if scope == nil || d == nil {
		return false
	}
	if scope.IsTenantAdmin {
		return true
	}
	if d.CreatedBy != nil && *d.CreatedBy == scope.UserID {
		return true
	}
	for _, g := range scope.GrantedByType["dataset"] {
		if g == d.ID {
			return true
		}
	}
	switch d.Visibility {
	case "tenant":
		return true
	case "dept":
		if d.OwnerDeptID != nil {
			for _, did := range scope.DeptIDs {
				if did == *d.OwnerDeptID {
					return true
				}
			}
		}
		return false
	case "private":
		return false
	default: // "space" (legacy default)
		if d.Shared {
			return true
		}
		for _, sid := range scope.SpaceIDs {
			if sid == d.SpaceID {
				return true
			}
		}
		return false
	}
}

type Document struct {
	ID           uuid.UUID  `json:"id"`
	TenantID     uuid.UUID  `json:"tenant_id"`
	DatasetID    uuid.UUID  `json:"dataset_id"`
	Filename     string     `json:"filename"`
	Mime         string     `json:"mime"`
	Size         int64      `json:"size"`
	S3Key        string     `json:"s3_key"`
	SHA256       string     `json:"sha256"`
	Version      int        `json:"version"`
	Status       string     `json:"status"`
	Error        string     `json:"error"`
	PageCount    int        `json:"page_count"`
	Enabled      bool       `json:"enabled"`
	DriveFileID  *uuid.UUID `json:"drive_file_id,omitempty"`
	DriveVersion int        `json:"drive_version"`
	SyncStatus   string     `json:"sync_status"`
	SyncError    string     `json:"sync_error,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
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

func (s *Service) CreateDataset(ctx context.Context, tenantID, spaceID, createdBy uuid.UUID, name, desc string, classification int, embeddingModel string, chunkPolicy map[string]any, shared bool, visibility string, ownerDeptID *uuid.UUID, retrievalPolicy map[string]any) (*Dataset, error) {
	if strings.TrimSpace(name) == "" {
		return nil, apperr.New(apperr.CodeValidation, "数据集名称不能为空")
	}
	if classification < 0 || classification > 3 {
		classification = 1
	}
	if chunkPolicy == nil {
		chunkPolicy = map[string]any{"strategy": "general", "max_chars": 800, "overlap": 80}
	}
	switch visibility {
	case "space", "tenant", "dept", "private":
	default:
		visibility = "space"
	}
	if visibility == "dept" && ownerDeptID == nil {
		visibility = "space"
	}
	if retrievalPolicy == nil {
		retrievalPolicy = map[string]any{}
	}
	cp, _ := json.Marshal(chunkPolicy)
	rp, _ := json.Marshal(retrievalPolicy)
	var ds Dataset
	err := s.st.Pool.QueryRow(ctx, `INSERT INTO datasets(tenant_id,space_id,name,description,classification,embedding_model,chunk_policy,shared,created_by,visibility,owner_dept_id,retrieval_policy)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		RETURNING id,tenant_id,space_id,name,description,classification,embedding_model,chunk_policy,shared,visibility,owner_dept_id,retrieval_policy,created_by,created_at,updated_at`,
		tenantID, spaceID, name, desc, classification, embeddingModel, cp, shared, createdBy, visibility, ownerDeptID, rp).
		Scan(&ds.ID, &ds.TenantID, &ds.SpaceID, &ds.Name, &ds.Description, &ds.Classification, &ds.EmbeddingModel, &ds.ChunkPolicy, &ds.Shared, &ds.Visibility, &ds.OwnerDeptID, &ds.RetrievalPolicy, &ds.CreatedBy, &ds.CreatedAt, &ds.UpdatedAt)
	if err == nil {
		ds.Enabled = true
	}
	return &ds, err
}

func (s *Service) ListDatasets(ctx context.Context, scope *authz.Scope, spaceID *uuid.UUID) ([]Dataset, error) {
	granted := scope.GrantedByType["dataset"]
	if granted == nil {
		granted = []uuid.UUID{}
	}
	depts := scope.DeptIDs
	if depts == nil {
		depts = []uuid.UUID{}
	}
	q := `SELECT d.id,d.tenant_id,d.space_id,d.name,d.description,d.classification,d.embedding_model,d.chunk_policy,d.shared,d.enabled,d.created_at,d.updated_at,
		sp.name, (SELECT count(*) FROM documents doc WHERE doc.dataset_id=d.id AND doc.deleted_at IS NULL),
		(SELECT count(*) FROM chunks c WHERE c.dataset_id=d.id),
		d.visibility,d.owner_dept_id,d.retrieval_policy,d.created_by
		FROM datasets d JOIN spaces sp ON sp.id=d.space_id
		WHERE d.tenant_id=$1 AND d.classification <= $2 AND (
			$3 OR d.visibility='tenant' OR d.created_by=$4 OR d.id = ANY($5)
			OR (d.visibility='dept' AND d.owner_dept_id IS NOT NULL AND d.owner_dept_id = ANY($6))
			OR (d.visibility='space' AND (d.shared OR d.space_id = ANY($7)))
		)`
	args := []any{scope.TenantID, scope.ClassificationMax, scope.IsTenantAdmin, scope.UserID, granted, depts, scope.SpaceIDs}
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
		if err := rows.Scan(&d.ID, &d.TenantID, &d.SpaceID, &d.Name, &d.Description, &d.Classification, &d.EmbeddingModel, &d.ChunkPolicy, &d.Shared, &d.Enabled, &d.CreatedAt, &d.UpdatedAt, &d.SpaceName, &d.DocCount, &d.ChunkCount, &d.Visibility, &d.OwnerDeptID, &d.RetrievalPolicy, &d.CreatedBy); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Service) GetDataset(ctx context.Context, tenantID, id uuid.UUID) (*Dataset, error) {
	var d Dataset
	err := s.st.Pool.QueryRow(ctx, `SELECT id,tenant_id,space_id,name,description,classification,embedding_model,chunk_policy,shared,enabled,created_at,updated_at,visibility,owner_dept_id,retrieval_policy,created_by FROM datasets WHERE id=$1 AND tenant_id=$2`, id, tenantID).
		Scan(&d.ID, &d.TenantID, &d.SpaceID, &d.Name, &d.Description, &d.Classification, &d.EmbeddingModel, &d.ChunkPolicy, &d.Shared, &d.Enabled, &d.CreatedAt, &d.UpdatedAt, &d.Visibility, &d.OwnerDeptID, &d.RetrievalPolicy, &d.CreatedBy)
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "数据集不存在")
	}
	return &d, err
}

func (s *Service) UpdateDataset(ctx context.Context, tenantID, id uuid.UUID, spaceID *uuid.UUID, name, desc *string, classification *int, embeddingModel *string, chunkPolicy map[string]any, shared *bool, visibility *string, ownerDeptID *uuid.UUID, retrievalPolicy map[string]any, enabled *bool) (*Dataset, error) {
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
	if enabled != nil {
		d.Enabled = *enabled
	}
	cp := d.ChunkPolicy
	if chunkPolicy != nil {
		cp, _ = json.Marshal(chunkPolicy)
	}
	if spaceID != nil {
		d.SpaceID = *spaceID
	}
	if visibility != nil {
		switch *visibility {
		case "space", "tenant", "dept", "private":
			d.Visibility = *visibility
		}
	}
	if ownerDeptID != nil {
		d.OwnerDeptID = ownerDeptID
	}
	if d.Visibility == "dept" && d.OwnerDeptID == nil {
		d.Visibility = "space"
	}
	rp := d.RetrievalPolicy
	if retrievalPolicy != nil {
		rp, _ = json.Marshal(retrievalPolicy)
	}
	_, err = s.st.Pool.Exec(ctx, `UPDATE datasets SET space_id=$1,name=$2,description=$3,classification=$4,embedding_model=$5,chunk_policy=$6,shared=$7,visibility=$8,owner_dept_id=$9,retrieval_policy=$10,enabled=$11,updated_at=now() WHERE id=$12 AND tenant_id=$13`,
		d.SpaceID, d.Name, d.Description, d.Classification, d.EmbeddingModel, cp, d.Shared, d.Visibility, d.OwnerDeptID, rp, d.Enabled, id, tenantID)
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

// UploadDocument stores a file into a dataset. The file is archived into drive_files
// (the single source of truth) and linked from documents; the same S3 object is shared.
func (s *Service) UploadDocument(ctx context.Context, tenantID, datasetID, userID uuid.UUID, filename, mime string, data []byte) (*Document, bool, error) {
	ds, err := s.GetDataset(ctx, tenantID, datasetID)
	if err != nil {
		return nil, false, err
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	var existing Document
	err = s.st.Pool.QueryRow(ctx, `SELECT id,tenant_id,dataset_id,filename,mime,size,s3_key,sha256,version,status,error,page_count,enabled,created_at,updated_at,drive_file_id,drive_version,sync_status,sync_error
		FROM documents WHERE dataset_id=$1 AND sha256=$2 AND deleted_at IS NULL`, datasetID, sha).
		Scan(&existing.ID, &existing.TenantID, &existing.DatasetID, &existing.Filename, &existing.Mime, &existing.Size, &existing.S3Key, &existing.SHA256, &existing.Version, &existing.Status, &existing.Error, &existing.PageCount, &existing.Enabled, &existing.CreatedAt, &existing.UpdatedAt, &existing.DriveFileID, &existing.DriveVersion, &existing.SyncStatus, &existing.SyncError)
	if err == nil {
		return &existing, true, nil
	}
	if !store.IsNoRows(err) {
		return nil, false, err
	}
	docID := uuid.New()
	driveID := uuid.New()
	// 文档管理是唯一文件来源：对象写入文档管理前缀，知识库文档引用同一 S3 对象。
	key := objstore.SafeKey("drive", tenantID.String(), ds.SpaceID.String(), driveID.String(), "v1", filename)
	if err := s.objs.Put(ctx, key, data, mime); err != nil {
		return nil, false, fmt.Errorf("s3 put: %w", err)
	}
	visibility := ds.Visibility
	if visibility == "" {
		visibility = "space"
	}
	if visibility == "dept" && ds.OwnerDeptID == nil {
		visibility = "tenant"
	}
	archiveNo := "DOC-" + time.Now().Format("20060102") + "-" + strings.ToUpper(strings.ReplaceAll(driveID.String(), "-", "")[:6])
	doc := &Document{ID: docID, TenantID: tenantID, DatasetID: datasetID, Filename: filename, Mime: mime, Size: int64(len(data)), S3Key: key, SHA256: sha, Version: 1, Status: "pending", Enabled: true, DriveFileID: &driveID, DriveVersion: 1, SyncStatus: "syncing"}
	err = s.st.Tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO drive_files(id,tenant_id,space_id,filename,mime,size,s3_key,sha256,uploaded_by,category,classification,archive_no,visibility,owner_dept_id,version,enabled)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'kb',$10,$11,$12,$13,1,true)`,
			driveID, tenantID, ds.SpaceID, filename, mime, len(data), key, sha, userID, ds.Classification, archiveNo, visibility, ds.OwnerDeptID); err != nil {
			return err
		}
		var verID uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO drive_file_versions(tenant_id,drive_file_id,version,filename,mime,size,s3_key,sha256,uploaded_by) VALUES ($1,$2,1,$3,$4,$5,$6,$7,$8) RETURNING id`,
			tenantID, driveID, filename, mime, len(data), key, sha, userID).Scan(&verID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE drive_files SET current_version_id=$2 WHERE id=$1`, driveID, verID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO documents(id,tenant_id,dataset_id,filename,mime,size,s3_key,sha256,version,status,created_by,drive_file_id,drive_version,sync_status,enabled)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,1,'pending',$9,$10,1,'syncing',true)`,
			doc.ID, tenantID, datasetID, filename, mime, len(data), key, sha, userID, driveID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO document_versions(document_id,version,s3_key,sha256) VALUES ($1,1,$2,$3)`, doc.ID, key, sha); err != nil {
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
	rows, err := s.st.Pool.Query(ctx, `SELECT id,tenant_id,dataset_id,filename,mime,size,s3_key,sha256,version,status,error,page_count,enabled,created_at,updated_at,drive_file_id,drive_version,sync_status,sync_error
		FROM documents WHERE tenant_id=$1 AND dataset_id=$2 AND deleted_at IS NULL ORDER BY created_at DESC`, tenantID, datasetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Document{}
	for rows.Next() {
		var d Document
		if err := rows.Scan(&d.ID, &d.TenantID, &d.DatasetID, &d.Filename, &d.Mime, &d.Size, &d.S3Key, &d.SHA256, &d.Version, &d.Status, &d.Error, &d.PageCount, &d.Enabled, &d.CreatedAt, &d.UpdatedAt, &d.DriveFileID, &d.DriveVersion, &d.SyncStatus, &d.SyncError); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Service) GetDocument(ctx context.Context, tenantID, id uuid.UUID) (*Document, error) {
	var d Document
	err := s.st.Pool.QueryRow(ctx, `SELECT id,tenant_id,dataset_id,filename,mime,size,s3_key,sha256,version,status,error,page_count,enabled,created_at,updated_at,drive_file_id,drive_version,sync_status,sync_error
		FROM documents WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL`, id, tenantID).
		Scan(&d.ID, &d.TenantID, &d.DatasetID, &d.Filename, &d.Mime, &d.Size, &d.S3Key, &d.SHA256, &d.Version, &d.Status, &d.Error, &d.PageCount, &d.Enabled, &d.CreatedAt, &d.UpdatedAt, &d.DriveFileID, &d.DriveVersion, &d.SyncStatus, &d.SyncError)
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
