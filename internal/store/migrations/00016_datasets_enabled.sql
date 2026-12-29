-- +goose Up
-- 知识库上线/下线（下线后不参与检索，列表中保留并可重新上线）
ALTER TABLE datasets ADD COLUMN IF NOT EXISTS enabled boolean NOT NULL DEFAULT true;

-- +goose Down
ALTER TABLE datasets DROP COLUMN IF EXISTS enabled;
