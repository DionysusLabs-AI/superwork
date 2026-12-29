-- +goose Up
-- 场景包 v2：知识库来源标记 + 场景文档（保留页/块/坐标用于原文定位）
ALTER TABLE datasets ADD COLUMN IF NOT EXISTS source_pack text NOT NULL DEFAULT '';
ALTER TABLE datasets ADD COLUMN IF NOT EXISTS source_key text NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS scenario_documents (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  user_id uuid NOT NULL,
  filename text NOT NULL,
  mime text NOT NULL DEFAULT '',
  size bigint NOT NULL DEFAULT 0,
  s3_key text NOT NULL DEFAULT '',
  text_content text NOT NULL DEFAULT '',
  pages jsonb NOT NULL DEFAULT '[]'::jsonb,
  page_count int NOT NULL DEFAULT 0,
  meta jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS scenario_documents_user_idx ON scenario_documents (tenant_id, user_id, created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS scenario_documents;
ALTER TABLE datasets DROP COLUMN IF EXISTS source_key;
ALTER TABLE datasets DROP COLUMN IF EXISTS source_pack;
