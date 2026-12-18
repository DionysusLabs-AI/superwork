-- +goose Up
-- 内容安全（离线敏感词）
CREATE TABLE sensitive_words (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  word text NOT NULL,
  category text NOT NULL DEFAULT 'general',
  action text NOT NULL DEFAULT 'block' CHECK (action IN ('block','mask','audit')),
  enabled boolean NOT NULL DEFAULT true,
  created_by uuid,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, word)
);
CREATE INDEX sensitive_words_tenant_idx ON sensitive_words (tenant_id, enabled);

-- 审批超时升级
ALTER TABLE approvals ADD COLUMN IF NOT EXISTS escalated_at timestamptz;

-- 应用触发器调度
ALTER TABLE app_triggers ADD COLUMN IF NOT EXISTS next_run_at timestamptz;
CREATE INDEX app_triggers_due_idx ON app_triggers (enabled, next_run_at);

-- 云盘（应用附件，S3 对象引用）
CREATE TABLE drive_files (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  space_id uuid NOT NULL,
  filename text NOT NULL,
  mime text NOT NULL DEFAULT '',
  size bigint NOT NULL DEFAULT 0,
  s3_key text NOT NULL,
  sha256 text NOT NULL DEFAULT '',
  uploaded_by uuid,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX drive_files_tenant_idx ON drive_files (tenant_id, space_id, created_at DESC);
