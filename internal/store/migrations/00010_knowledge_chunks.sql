-- +goose Up
-- 知识库分块管理（知识库运营）：分块启停/编辑/新增/删除、文档启停、重建索引
ALTER TABLE chunks ADD COLUMN IF NOT EXISTS enabled boolean NOT NULL DEFAULT true;
ALTER TABLE chunks ADD COLUMN IF NOT EXISTS updated_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE documents ADD COLUMN IF NOT EXISTS enabled boolean NOT NULL DEFAULT true;

-- +goose Down
ALTER TABLE documents DROP COLUMN IF EXISTS enabled;
ALTER TABLE chunks DROP COLUMN IF EXISTS updated_at;
ALTER TABLE chunks DROP COLUMN IF EXISTS enabled;
