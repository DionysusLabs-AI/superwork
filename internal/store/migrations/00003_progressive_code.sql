-- +goose Up
-- 专业能力开关 / 渐进暴露 / 代码沙箱产物
ALTER TABLE tenants ADD COLUMN IF NOT EXISTS features jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE users ADD COLUMN IF NOT EXISTS settings jsonb NOT NULL DEFAULT '{}'::jsonb;

ALTER TABLE usage_ledger DROP CONSTRAINT IF EXISTS usage_ledger_kind_check;
ALTER TABLE usage_ledger ADD CONSTRAINT usage_ledger_kind_check
  CHECK (kind IN ('model_tokens','tool_calls','steps','pu','code_seconds'));

CREATE TABLE IF NOT EXISTS run_artifacts (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  run_id uuid NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  source text NOT NULL DEFAULT '',
  name text NOT NULL,
  mime text NOT NULL DEFAULT 'application/octet-stream',
  size bigint NOT NULL DEFAULT 0,
  s3_key text NOT NULL,
  sha256 text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS run_artifacts_run_idx ON run_artifacts (run_id, created_at);

INSERT INTO role_permissions(role, resource, action) VALUES
  ('owner', 'code', 'execute'),
  ('admin', 'code', 'execute'),
  ('space_admin', 'code', 'execute'),
  ('editor', 'code', 'execute')
ON CONFLICT DO NOTHING;
