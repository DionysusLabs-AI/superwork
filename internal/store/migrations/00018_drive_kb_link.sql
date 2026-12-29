-- +goose Up
-- 文档管理 × 知识库「文件唯一来源」：
-- 1) 文档版本表（每版一个 S3 对象 + sha256）
-- 2) knowledge documents 关联文档管理文件（drive_file_id / drive_version / sync_status）
-- 3) 存量回填：已匹配到同租户同 sha256 文档的，直接关联；未匹配的，反向生成文档管理记录（引用同一 S3 对象，不复制）

ALTER TABLE drive_files ADD COLUMN IF NOT EXISTS version int NOT NULL DEFAULT 1;

CREATE TABLE IF NOT EXISTS drive_file_versions (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  drive_file_id uuid NOT NULL REFERENCES drive_files(id) ON DELETE CASCADE,
  version int NOT NULL,
  filename text NOT NULL,
  mime text NOT NULL DEFAULT '',
  size bigint NOT NULL DEFAULT 0,
  s3_key text NOT NULL,
  sha256 text NOT NULL DEFAULT '',
  uploaded_by uuid,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (drive_file_id, version)
);
CREATE INDEX IF NOT EXISTS drive_file_versions_file_idx ON drive_file_versions (drive_file_id, version DESC);

ALTER TABLE drive_files ADD COLUMN IF NOT EXISTS current_version_id uuid;

-- 存量文档管理的 v1 版本
INSERT INTO drive_file_versions(tenant_id, drive_file_id, version, filename, mime, size, s3_key, sha256, uploaded_by, created_at)
SELECT f.tenant_id, f.id, f.version, f.filename, f.mime, f.size, f.s3_key, f.sha256, f.uploaded_by, f.created_at
FROM drive_files f
WHERE NOT EXISTS (SELECT 1 FROM drive_file_versions v WHERE v.drive_file_id = f.id AND v.version = f.version)
ON CONFLICT (drive_file_id, version) DO NOTHING;

UPDATE drive_files f SET current_version_id = v.id
FROM drive_file_versions v
WHERE v.drive_file_id = f.id AND v.version = f.version AND f.current_version_id IS NULL;

-- 知识库文档关联字段
ALTER TABLE documents ADD COLUMN IF NOT EXISTS drive_file_id uuid REFERENCES drive_files(id) ON DELETE SET NULL;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS drive_version int NOT NULL DEFAULT 0;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS sync_status text NOT NULL DEFAULT 'none';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS sync_error text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS documents_drive_file_idx ON documents (drive_file_id) WHERE drive_file_id IS NOT NULL;

-- 存量迁移 1：已有知识库文档 → 同租户同 sha256 的已有文档管理记录
UPDATE documents d
SET drive_file_id = m.id,
    drive_version = m.version,
    version = m.version,
    sync_status = 'synced'
FROM (
  SELECT DISTINCT ON (tenant_id, sha256) tenant_id, sha256, id, version
  FROM drive_files
  WHERE sha256 <> ''
  ORDER BY tenant_id, sha256, created_at, id
) m
WHERE d.drive_file_id IS NULL
  AND d.deleted_at IS NULL
  AND d.sha256 <> ''
  AND d.tenant_id = m.tenant_id
  AND d.sha256 = m.sha256;

-- 存量迁移 2：未命中任何文档管理记录的存量知识库文档 → 反向生成文档管理记录（同一 S3 对象，不复制）
INSERT INTO drive_files(id, tenant_id, space_id, filename, mime, size, s3_key, sha256, uploaded_by,
                        category, tags, description, classification, archive_no, enabled, visibility,
                        owner_dept_id, created_at, updated_at, version)
SELECT gen_random_uuid(), d.tenant_id, ds.space_id, d.filename, d.mime, d.size, d.s3_key, d.sha256,
       COALESCE(d.created_by, ds.created_by),
       'kb', '{}'::text[], '', ds.classification,
       'DOC-' || to_char(d.created_at, 'YYYYMMDD') || '-' || upper(substr(replace(d.id::text, '-', ''), 1, 6)),
       d.enabled,
       CASE
         WHEN ds.visibility = 'dept' AND ds.owner_dept_id IS NULL THEN 'tenant'
         WHEN ds.visibility IN ('tenant', 'dept', 'private', 'space') THEN ds.visibility
         ELSE 'tenant'
       END,
       ds.owner_dept_id, d.created_at, now(), 1
FROM documents d
JOIN datasets ds ON ds.id = d.dataset_id
WHERE d.drive_file_id IS NULL
  AND d.deleted_at IS NULL;

-- 关联反向生成的记录（按 s3_key 唯一对应）
UPDATE documents d
SET drive_file_id = f.id,
    drive_version = f.version,
    sync_status = 'synced'
FROM drive_files f
WHERE d.drive_file_id IS NULL
  AND d.deleted_at IS NULL
  AND f.tenant_id = d.tenant_id
  AND f.s3_key = d.s3_key;

-- 反向生成记录的 v1 版本
INSERT INTO drive_file_versions(tenant_id, drive_file_id, version, filename, mime, size, s3_key, sha256, uploaded_by, created_at)
SELECT f.tenant_id, f.id, f.version, f.filename, f.mime, f.size, f.s3_key, f.sha256, f.uploaded_by, f.created_at
FROM drive_files f
WHERE NOT EXISTS (SELECT 1 FROM drive_file_versions v WHERE v.drive_file_id = f.id AND v.version = f.version)
ON CONFLICT (drive_file_id, version) DO NOTHING;

UPDATE drive_files f SET current_version_id = v.id
FROM drive_file_versions v
WHERE v.drive_file_id = f.id AND v.version = f.version AND f.current_version_id IS NULL;

-- 已匹配文档：统一 s3_key 指向文档管理当前版本对象
UPDATE documents d
SET s3_key = v.s3_key
FROM drive_file_versions v
WHERE d.drive_file_id = v.drive_file_id
  AND v.version = d.drive_version
  AND d.s3_key <> v.s3_key;

UPDATE document_versions dv
SET s3_key = d.s3_key, sha256 = d.sha256
FROM documents d
WHERE dv.document_id = d.id
  AND dv.version = d.version
  AND d.drive_file_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS documents_drive_file_idx;
ALTER TABLE documents DROP COLUMN IF EXISTS sync_error;
ALTER TABLE documents DROP COLUMN IF EXISTS sync_status;
ALTER TABLE documents DROP COLUMN IF EXISTS drive_version;
ALTER TABLE documents DROP COLUMN IF EXISTS drive_file_id;
ALTER TABLE drive_files DROP COLUMN IF EXISTS current_version_id;
ALTER TABLE drive_files DROP COLUMN IF EXISTS version;
DROP TABLE IF EXISTS drive_file_versions;
