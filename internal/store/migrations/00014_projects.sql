-- +goose Up
-- 工作台项目目录：个人项目（文件夹）+ 会话归属
CREATE TABLE IF NOT EXISTS projects (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  space_id uuid NOT NULL,
  user_id uuid NOT NULL,
  name text NOT NULL,
  description text NOT NULL DEFAULT '',
  color text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS projects_tenant_user_idx ON projects (tenant_id, user_id, updated_at DESC);

ALTER TABLE sessions ADD COLUMN IF NOT EXISTS project_id uuid REFERENCES projects(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS sessions_project_idx ON sessions (project_id) WHERE project_id IS NOT NULL;

-- +goose Down
ALTER TABLE sessions DROP COLUMN IF EXISTS project_id;
DROP TABLE IF EXISTS projects;
