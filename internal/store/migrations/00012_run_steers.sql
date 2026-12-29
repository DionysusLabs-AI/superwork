-- +goose Up
-- 运行中追加指令（steer）：在 Agent 下一步开始前并入对话，不打断当前步骤
CREATE TABLE IF NOT EXISTS run_steers (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  run_id uuid NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  tenant_id uuid NOT NULL,
  user_id uuid NOT NULL,
  content text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  applied_at timestamptz
);
CREATE INDEX IF NOT EXISTS run_steers_pending_idx ON run_steers (run_id) WHERE applied_at IS NULL;

-- +goose Down
DROP TABLE IF EXISTS run_steers;
