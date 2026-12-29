-- +goose Up
-- 自助重置密码：邮箱验证码（内网 SMTP 发送），10 分钟有效、单次使用、最多 5 次尝试
CREATE TABLE IF NOT EXISTS password_reset_codes (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  email text NOT NULL,
  code_hash text NOT NULL,
  expires_at timestamptz NOT NULL,
  used_at timestamptz,
  attempts int NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS password_reset_codes_user_idx ON password_reset_codes (user_id, created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS password_reset_codes;
