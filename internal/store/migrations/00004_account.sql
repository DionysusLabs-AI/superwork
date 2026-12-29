-- +goose Up
-- 账号管理：忘记密码申请（离线部署无邮件服务，由租户管理员在控制台审批并重置密码）
CREATE TABLE IF NOT EXISTS password_reset_requests (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  email text NOT NULL,
  note text NOT NULL DEFAULT '',
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','resolved','rejected')),
  requested_at timestamptz NOT NULL DEFAULT now(),
  resolved_by uuid REFERENCES users(id),
  resolved_at timestamptz,
  resolve_note text NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS password_reset_requests_status_idx ON password_reset_requests (status, requested_at DESC);
CREATE INDEX IF NOT EXISTS password_reset_requests_user_idx ON password_reset_requests (user_id, requested_at DESC);

-- +goose Down
DROP TABLE IF EXISTS password_reset_requests;
