-- +goose Up
-- 代码优先插件注册表（部署级插件 + 租户启停）与旧场景包/场景工作台数据下线
CREATE TABLE IF NOT EXISTS plugins (
  key text PRIMARY KEY,
  version text NOT NULL,
  title text NOT NULL,
  description text NOT NULL DEFAULT '',
  base_url text NOT NULL,
  token text NOT NULL DEFAULT '',
  manifest jsonb NOT NULL DEFAULT '{}'::jsonb,
  status text NOT NULL DEFAULT 'enabled',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS plugin_tenants (
  tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  plugin_key text NOT NULL REFERENCES plugins(key) ON DELETE CASCADE,
  enabled boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id, plugin_key)
);

DROP TABLE IF EXISTS scenario_documents;
DROP TABLE IF EXISTS packs;
ALTER TABLE datasets DROP COLUMN IF EXISTS source_pack;
ALTER TABLE datasets DROP COLUMN IF EXISTS source_key;

-- +goose Down
ALTER TABLE datasets ADD COLUMN IF NOT EXISTS source_pack text NOT NULL DEFAULT '';
ALTER TABLE datasets ADD COLUMN IF NOT EXISTS source_key text NOT NULL DEFAULT '';
DROP TABLE IF EXISTS plugin_tenants;
DROP TABLE IF EXISTS plugins;
