-- +goose Up
-- 组织架构 + 资源 ACL（知识库 / 档案）+ 知识库检索策略
CREATE TABLE IF NOT EXISTS departments (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  parent_id uuid REFERENCES departments(id) ON DELETE SET NULL,
  name text NOT NULL,
  sort int NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, name)
);
CREATE INDEX IF NOT EXISTS departments_tenant_idx ON departments (tenant_id, parent_id);

CREATE TABLE IF NOT EXISTS user_departments (
  department_id uuid NOT NULL REFERENCES departments(id) ON DELETE CASCADE,
  user_id uuid NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (department_id, user_id)
);
CREATE INDEX IF NOT EXISTS user_departments_user_idx ON user_departments (user_id);

-- 资源授权：resource_type = dataset | drive_folder | drive_file
-- subject_type = user | dept | role；permission = view（默认）
CREATE TABLE IF NOT EXISTS resource_grants (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  resource_type text NOT NULL,
  resource_id uuid NOT NULL,
  subject_type text NOT NULL,
  subject_id text NOT NULL,
  permission text NOT NULL DEFAULT 'view',
  created_by uuid,
  expires_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (resource_type, resource_id, subject_type, subject_id)
);
CREATE INDEX IF NOT EXISTS resource_grants_lookup_idx ON resource_grants (tenant_id, subject_type, subject_id);

-- 知识库可见范围与检索策略
ALTER TABLE datasets ADD COLUMN IF NOT EXISTS visibility text NOT NULL DEFAULT 'space';
ALTER TABLE datasets ADD COLUMN IF NOT EXISTS owner_dept_id uuid;
ALTER TABLE datasets ADD COLUMN IF NOT EXISTS retrieval_policy jsonb NOT NULL DEFAULT '{}'::jsonb;

-- 档案可见范围与归属部门（历史数据默认 tenant，保持原有可见性）
ALTER TABLE drive_folders ADD COLUMN IF NOT EXISTS visibility text NOT NULL DEFAULT 'tenant';
ALTER TABLE drive_folders ADD COLUMN IF NOT EXISTS owner_dept_id uuid;
ALTER TABLE drive_files ADD COLUMN IF NOT EXISTS visibility text NOT NULL DEFAULT 'tenant';
ALTER TABLE drive_files ADD COLUMN IF NOT EXISTS owner_dept_id uuid;

-- +goose Down
ALTER TABLE drive_files DROP COLUMN IF EXISTS owner_dept_id, DROP COLUMN IF EXISTS visibility;
ALTER TABLE drive_folders DROP COLUMN IF EXISTS owner_dept_id, DROP COLUMN IF EXISTS visibility;
ALTER TABLE datasets DROP COLUMN IF EXISTS retrieval_policy, DROP COLUMN IF EXISTS owner_dept_id, DROP COLUMN IF EXISTS visibility;
DROP TABLE IF EXISTS resource_grants;
DROP TABLE IF EXISTS user_departments;
DROP TABLE IF EXISTS departments;
