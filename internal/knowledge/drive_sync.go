package knowledge

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"superwork/internal/apperr"
	"superwork/internal/jobs"
	"superwork/internal/store"
)

// driveFileMeta is the current version of a drive_files row as seen by the knowledge side.
type driveFileMeta struct {
	ID             uuid.UUID
	TenantID       uuid.UUID
	Filename       string
	Mime           string
	Size           int64
	S3Key          string
	SHA256         string
	Version        int
	Enabled        bool
	Classification int
}

func (s *Service) loadDriveFileMeta(ctx context.Context, tenantID, driveFileID uuid.UUID) (*driveFileMeta, error) {
	var m driveFileMeta
	err := s.st.Pool.QueryRow(ctx, `SELECT id,tenant_id,filename,mime,size,s3_key,sha256,version,enabled,classification FROM drive_files WHERE id=$1 AND tenant_id=$2`, driveFileID, tenantID).
		Scan(&m.ID, &m.TenantID, &m.Filename, &m.Mime, &m.Size, &m.S3Key, &m.SHA256, &m.Version, &m.Enabled, &m.Classification)
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "文档不存在")
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// AttachDriveDocument links an existing drive file into a dataset and indexes it.
// The returned bool is true when the document was already linked (idempotent).
// 文档管理是唯一文件来源：知识库文档直接引用文档管理当前版本的 S3 对象，不复制。
func (s *Service) AttachDriveDocument(ctx context.Context, tenantID, datasetID, driveFileID, userID uuid.UUID) (*Document, bool, error) {
	ds, err := s.GetDataset(ctx, tenantID, datasetID)
	if err != nil {
		return nil, false, err
	}
	m, err := s.loadDriveFileMeta(ctx, tenantID, driveFileID)
	if err != nil {
		return nil, false, err
	}
	if m.Classification > ds.Classification {
		return nil, false, apperr.New(apperr.CodeValidation, "文档密级高于知识库密级，无法关联：请先调低文档密级或调高知识库密级")
	}
	var linked Document
	err = s.st.Pool.QueryRow(ctx, `SELECT id,tenant_id,dataset_id,filename,mime,size,s3_key,sha256,version,status,error,page_count,enabled,created_at,updated_at,drive_file_id,drive_version,sync_status,sync_error
		FROM documents WHERE dataset_id=$1 AND drive_file_id=$2 AND deleted_at IS NULL`, datasetID, driveFileID).
		Scan(&linked.ID, &linked.TenantID, &linked.DatasetID, &linked.Filename, &linked.Mime, &linked.Size, &linked.S3Key, &linked.SHA256, &linked.Version, &linked.Status, &linked.Error, &linked.PageCount, &linked.Enabled, &linked.CreatedAt, &linked.UpdatedAt, &linked.DriveFileID, &linked.DriveVersion, &linked.SyncStatus, &linked.SyncError)
	if err == nil {
		return &linked, true, nil
	}
	if !store.IsNoRows(err) {
		return nil, false, err
	}
	var dupName string
	if derr := s.st.Pool.QueryRow(ctx, `SELECT filename FROM documents WHERE dataset_id=$1 AND sha256=$2 AND deleted_at IS NULL LIMIT 1`, datasetID, m.SHA256).Scan(&dupName); derr == nil {
		return nil, false, apperr.New(apperr.CodeConflict, "该知识库已存在相同内容的文档："+dupName)
	}
	docID := uuid.New()
	err = s.st.Tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO documents(id,tenant_id,dataset_id,filename,mime,size,s3_key,sha256,version,status,created_by,drive_file_id,drive_version,sync_status,sync_error,enabled)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'pending',$10,$11,$9,'syncing','',$12)`,
			docID, tenantID, datasetID, m.Filename, m.Mime, m.Size, m.S3Key, m.SHA256, m.Version, userID, driveFileID, m.Enabled); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO document_versions(document_id,version,s3_key,sha256) VALUES ($1,$2,$3,$4)
			ON CONFLICT (document_id,version) DO UPDATE SET s3_key=EXCLUDED.s3_key, sha256=EXCLUDED.sha256`, docID, m.Version, m.S3Key, m.SHA256); err != nil {
			return err
		}
		_, err := jobs.Enqueue(ctx, tx, "doc.ingest", map[string]any{"document_id": docID.String()})
		return err
	})
	if err != nil {
		return nil, false, err
	}
	doc, err := s.GetDocument(ctx, tenantID, docID)
	return doc, false, err
}

// SyncDriveFile re-materialises every knowledge document linked to a drive file from
// the drive file's current version (content, metadata, enabled state) and re-ingests it.
// Invoked by the kb.sync job after a new version is uploaded / restored.
func (s *Service) SyncDriveFile(ctx context.Context, driveFileID uuid.UUID) error {
	var tenantID uuid.UUID
	var filename, mime, s3Key, sha string
	var size int64
	var version, classification int
	var enabled bool
	err := s.st.Pool.QueryRow(ctx, `SELECT tenant_id,filename,mime,size,s3_key,sha256,version,enabled,classification FROM drive_files WHERE id=$1`, driveFileID).
		Scan(&tenantID, &filename, &mime, &size, &s3Key, &sha, &version, &enabled, &classification)
	if store.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := s.st.Pool.Query(ctx, `SELECT d.id, ds.classification FROM documents d JOIN datasets ds ON ds.id=d.dataset_id
		WHERE d.drive_file_id=$1 AND d.deleted_at IS NULL`, driveFileID)
	if err != nil {
		return err
	}
	type target struct {
		id    uuid.UUID
		dsCls int
	}
	var targets []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.id, &t.dsCls); err != nil {
			rows.Close()
			return err
		}
		targets = append(targets, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var failed []string
	for _, t := range targets {
		docEnabled := enabled && classification <= t.dsCls
		if _, err := s.st.Pool.Exec(ctx, `UPDATE documents SET s3_key=$2,filename=$3,mime=$4,size=$5,sha256=$6,version=$7,drive_version=$7,
				enabled=$8,status='pending',error='',sync_status='syncing',sync_error='',updated_at=now() WHERE id=$1`,
			t.id, s3Key, filename, mime, size, sha, version, docEnabled); err != nil {
			failed = append(failed, err.Error())
			continue
		}
		if _, err := s.st.Pool.Exec(ctx, `INSERT INTO document_versions(document_id,version,s3_key,sha256) VALUES ($1,$2,$3,$4)
			ON CONFLICT (document_id,version) DO UPDATE SET s3_key=EXCLUDED.s3_key, sha256=EXCLUDED.sha256, parsed_s3_key='', page_count=0`,
			t.id, version, s3Key, sha); err != nil {
			failed = append(failed, err.Error())
			continue
		}
		if err := s.ProcessDocument(ctx, t.id); err != nil {
			_, _ = s.st.Pool.Exec(ctx, `UPDATE documents SET sync_status='failed', sync_error=$2, updated_at=now() WHERE id=$1`, t.id, truncateStr(err.Error(), 1000))
			failed = append(failed, t.id.String()[:8]+": "+err.Error())
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("kb sync: %d 个知识库文档同步失败: %s", len(failed), strings.Join(failed, "; "))
	}
	return nil
}

// ReconcileDriveLinks reports drift between drive_files and linked documents, enqueues
// kb.sync for drifted rows, and disables documents whose drive file classification
// exceeds the dataset classification.
func (s *Service) ReconcileDriveLinks(ctx context.Context, tenantID uuid.UUID) (map[string]any, error) {
	var total, linked, unmanaged int
	if err := s.st.Pool.QueryRow(ctx, `SELECT count(*),
		count(*) FILTER (WHERE drive_file_id IS NOT NULL),
		count(*) FILTER (WHERE drive_file_id IS NULL)
		FROM documents WHERE tenant_id=$1 AND deleted_at IS NULL`, tenantID).Scan(&total, &linked, &unmanaged); err != nil {
		return nil, err
	}
	disabled := int64(0)
	if tag, err := s.st.Pool.Exec(ctx, `UPDATE documents d SET enabled=false, updated_at=now()
		FROM drive_files f, datasets ds
		WHERE d.drive_file_id=f.id AND ds.id=d.dataset_id AND d.tenant_id=$1
		  AND d.deleted_at IS NULL AND d.enabled AND f.classification > ds.classification`, tenantID); err != nil {
		return nil, err
	} else {
		disabled = tag.RowsAffected()
	}
	rows, err := s.st.Pool.Query(ctx, `SELECT DISTINCT f.id FROM documents d
		JOIN drive_files f ON f.id=d.drive_file_id
		JOIN datasets ds ON ds.id=d.dataset_id
		WHERE d.tenant_id=$1 AND d.deleted_at IS NULL
		  AND (d.drive_version <> f.version OR d.sha256 <> f.sha256 OR d.s3_key <> f.s3_key
		       OR d.enabled <> (f.enabled AND f.classification <= ds.classification)
		       OR d.sync_status = 'failed')`, tenantID)
	if err != nil {
		return nil, err
	}
	var driveIDs []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		driveIDs = append(driveIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	enqueued := 0
	for _, id := range driveIDs {
		if _, err := jobs.Enqueue(ctx, s.st.Pool, "kb.sync", map[string]any{"drive_file_id": id.String()}); err == nil {
			enqueued++
		}
	}
	return map[string]any{
		"total":                      total,
		"linked":                     linked,
		"unmanaged":                  unmanaged,
		"drifted":                    enqueued,
		"enqueued":                   enqueued,
		"disabled_by_classification": disabled,
	}, nil
}
