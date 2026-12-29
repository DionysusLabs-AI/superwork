-- +goose Up
-- 档案管理（云盘升级）：档案目录树 + 档案元数据（类别/标签/密级/档案号/说明）
CREATE TABLE IF NOT EXISTS drive_folders (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  space_id uuid NOT NULL,
  parent_id uuid REFERENCES drive_folders(id) ON DELETE CASCADE,
  name text NOT NULL,
  description text NOT NULL DEFAULT '',
  category text NOT NULL DEFAULT '',
  created_by uuid,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS drive_folders_tenant_idx ON drive_folders (tenant_id, parent_id);

ALTER TABLE drive_files ADD COLUMN IF NOT EXISTS folder_id uuid REFERENCES drive_folders(id) ON DELETE SET NULL;
ALTER TABLE drive_files ADD COLUMN IF NOT EXISTS category text NOT NULL DEFAULT '';
ALTER TABLE drive_files ADD COLUMN IF NOT EXISTS tags text[] NOT NULL DEFAULT '{}';
ALTER TABLE drive_files ADD COLUMN IF NOT EXISTS description text NOT NULL DEFAULT '';
ALTER TABLE drive_files ADD COLUMN IF NOT EXISTS classification int NOT NULL DEFAULT 1;
ALTER TABLE drive_files ADD COLUMN IF NOT EXISTS archive_no text NOT NULL DEFAULT '';
ALTER TABLE drive_files ADD COLUMN IF NOT EXISTS enabled boolean NOT NULL DEFAULT true;
ALTER TABLE drive_files ADD COLUMN IF NOT EXISTS updated_at timestamptz NOT NULL DEFAULT now();

-- +goose Down
ALTER TABLE drive_files DROP COLUMN IF EXISTS updated_at;
ALTER TABLE drive_files DROP COLUMN IF EXISTS enabled;
ALTER TABLE drive_files DROP COLUMN IF EXISTS archive_no;
ALTER TABLE drive_files DROP COLUMN IF EXISTS classification;
ALTER TABLE drive_files DROP COLUMN IF EXISTS description;
ALTER TABLE drive_files DROP COLUMN IF EXISTS tags;
ALTER TABLE drive_files DROP COLUMN IF EXISTS category;
ALTER TABLE drive_files DROP COLUMN IF EXISTS folder_id;
DROP TABLE IF EXISTS drive_folders;
