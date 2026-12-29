-- +goose Up
-- 智能工作台会话附件：上传文档/数据表后提取文本，随消息作为上下文提供给助手
CREATE TABLE IF NOT EXISTS chat_attachments (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  user_id uuid NOT NULL,
  filename text NOT NULL,
  mime text NOT NULL DEFAULT '',
  size bigint NOT NULL DEFAULT 0,
  chars int NOT NULL DEFAULT 0,
  truncated boolean NOT NULL DEFAULT false,
  text_content text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS chat_attachments_user_idx ON chat_attachments (tenant_id, user_id, created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS chat_attachments;
