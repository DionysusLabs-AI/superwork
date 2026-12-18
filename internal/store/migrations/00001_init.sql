-- +goose Up
-- SuperWork v1.0 baseline schema (PostgreSQL 16 + pgvector + optional zhparser)
CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- zhparser（可选）由应用启动时 EnsureChineseFTS 检测安装，避免迁移解析器对 dollar-quote 的切分问题。

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION forbid_mutation() RETURNS trigger AS $$
BEGIN
  RAISE EXCEPTION 'append-only table %: % not allowed', TG_TABLE_NAME, TG_OP;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- ============================================================
-- Identity & authz
-- ============================================================
CREATE TABLE tenants (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name text NOT NULL,
  slug text NOT NULL UNIQUE,
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','suspended')),
  plan text NOT NULL DEFAULT 'community',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE users (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  email text NOT NULL UNIQUE,
  display_name text NOT NULL DEFAULT '',
  password_hash text NOT NULL,
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','disabled')),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE memberships (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  role text NOT NULL DEFAULT 'member' CHECK (role IN ('owner','admin','member')),
  status text NOT NULL DEFAULT 'active',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, user_id)
);

CREATE TABLE spaces (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  name text NOT NULL,
  slug text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, slug)
);

CREATE TABLE space_members (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  space_id uuid NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  role text NOT NULL DEFAULT 'editor' CHECK (role IN ('admin','editor','viewer')),
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (space_id, user_id)
);

CREATE TABLE api_keys (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name text NOT NULL,
  key_hash text NOT NULL UNIQUE,
  scopes text[] NOT NULL DEFAULT '{}',
  expires_at timestamptz,
  last_used_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE roles (
  role text PRIMARY KEY,
  description text NOT NULL DEFAULT ''
);
CREATE TABLE role_permissions (
  role text NOT NULL REFERENCES roles(role) ON DELETE CASCADE,
  resource text NOT NULL,
  action text NOT NULL,
  PRIMARY KEY (role, resource, action)
);

-- Local OpenFGA-compatible tuple store (relation checks evaluated in internal/authz; mirrored for audit/export)
CREATE TABLE fga_tuples (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  subject text NOT NULL,
  relation text NOT NULL,
  object text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (subject, relation, object)
);
CREATE INDEX fga_tuples_object_idx ON fga_tuples (object, relation);

-- ============================================================
-- Orchestration assets
-- ============================================================
CREATE TABLE callables (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  space_id uuid NOT NULL,
  kind text NOT NULL CHECK (kind IN ('agent','workflow','tool','skill','pack')),
  key text NOT NULL,
  title text NOT NULL DEFAULT '',
  description text NOT NULL DEFAULT '',
  current_version int NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, key)
);

CREATE TABLE callable_versions (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  callable_id uuid NOT NULL REFERENCES callables(id) ON DELETE CASCADE,
  version int NOT NULL,
  status text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','published','deprecated')),
  spec jsonb NOT NULL DEFAULT '{}',
  schema jsonb NOT NULL DEFAULT '{}',
  hash text NOT NULL DEFAULT '',
  published_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (callable_id, version)
);

CREATE TABLE model_providers (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  key text NOT NULL,
  name text NOT NULL DEFAULT '',
  kind text NOT NULL DEFAULT 'openai_compatible' CHECK (kind IN ('openai_compatible','vllm','mock')),
  base_url text NOT NULL DEFAULT '',
  api_key_enc bytea,
  model text NOT NULL DEFAULT '',
  model_type text NOT NULL DEFAULT 'chat' CHECK (model_type IN ('chat','embedding','rerank','parse','ocr')),
  features jsonb NOT NULL DEFAULT '{}'::jsonb,
  limits jsonb NOT NULL DEFAULT '{}'::jsonb,
  rate_limits jsonb NOT NULL DEFAULT '{}'::jsonb,
  is_default boolean NOT NULL DEFAULT false,
  status text NOT NULL DEFAULT 'active',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, key)
);

CREATE TABLE prompts (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  space_id uuid,
  key text NOT NULL,
  name text NOT NULL DEFAULT '',
  version int NOT NULL DEFAULT 1,
  content text NOT NULL DEFAULT '',
  variables_schema jsonb NOT NULL DEFAULT '{}'::jsonb,
  status text NOT NULL DEFAULT 'published',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, key, version)
);

CREATE TABLE memory_stores (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  space_id uuid NOT NULL,
  name text NOT NULL,
  scope text NOT NULL DEFAULT 'app' CHECK (scope IN ('app','user')),
  description text NOT NULL DEFAULT '',
  config jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE memory_items (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES memory_stores(id) ON DELETE CASCADE,
  tenant_id uuid NOT NULL,
  user_id uuid,
  app_id uuid,
  content text NOT NULL,
  meta jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE apps (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  space_id uuid NOT NULL,
  key text NOT NULL,
  name text NOT NULL,
  description text NOT NULL DEFAULT '',
  kind text NOT NULL DEFAULT 'standard' CHECK (kind IN ('standard','workflow','agent','multi_agent','claw')),
  callable_ref text NOT NULL DEFAULT '',
  config jsonb NOT NULL DEFAULT '{}'::jsonb,
  status text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','published','archived')),
  published_version int NOT NULL DEFAULT 0,
  draft_hash text NOT NULL DEFAULT '',
  autosaved_at timestamptz,
  created_by uuid,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, key)
);

CREATE TABLE app_versions (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  app_id uuid NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
  version int NOT NULL,
  kind text NOT NULL,
  callable_ref text NOT NULL DEFAULT '',
  config jsonb NOT NULL DEFAULT '{}'::jsonb,
  hash text NOT NULL,
  created_by uuid,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (app_id, version)
);

CREATE TABLE app_workflows (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  app_id uuid NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
  workflow_id uuid,
  name text NOT NULL,
  description text NOT NULL DEFAULT '',
  tags text[] NOT NULL DEFAULT '{}',
  enabled boolean NOT NULL DEFAULT true,
  publish_state text NOT NULL DEFAULT 'draft' CHECK (publish_state IN ('draft','published','error')),
  updated_by uuid,
  updated_at timestamptz NOT NULL DEFAULT now(),
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE app_channels (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  app_id uuid NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
  kind text NOT NULL CHECK (kind IN ('api','portal','wecom','feishu','embed')),
  name text NOT NULL DEFAULT '',
  config jsonb NOT NULL DEFAULT '{}'::jsonb,
  status text NOT NULL DEFAULT 'enabled',
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE app_triggers (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  app_id uuid NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
  kind text NOT NULL CHECK (kind IN ('schedule','webhook')),
  name text NOT NULL DEFAULT '',
  config jsonb NOT NULL DEFAULT '{}'::jsonb,
  enabled boolean NOT NULL DEFAULT true,
  last_run_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE app_templates (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  key text NOT NULL UNIQUE,
  name text NOT NULL,
  category text NOT NULL DEFAULT 'general',
  kind text NOT NULL DEFAULT 'standard',
  description text NOT NULL DEFAULT '',
  manifest jsonb NOT NULL DEFAULT '{}'::jsonb,
  builtin boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE app_resources (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  app_id uuid NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
  resource_type text NOT NULL CHECK (resource_type IN ('callable','dataset','tool','credential','memory_store','prompt')),
  resource_id uuid NOT NULL,
  version int,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (app_id, resource_type, resource_id)
);

CREATE TABLE publications (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  app_id uuid NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
  channel text NOT NULL DEFAULT 'portal',
  version int NOT NULL,
  status text NOT NULL DEFAULT 'published',
  approval_id uuid,
  created_at timestamptz NOT NULL DEFAULT now()
);

-- ============================================================
-- Runtime
-- ============================================================
CREATE TABLE runs (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  space_id uuid NOT NULL,
  user_id uuid NOT NULL,
  app_id uuid,
  session_id uuid,
  root_callable_id uuid,
  root_version int,
  root_ref text NOT NULL,
  status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','waiting_approval','waiting_input','paused','succeeded','failed','cancelled')),
  parent_run_id uuid,
  depth int NOT NULL DEFAULT 0,
  input jsonb NOT NULL DEFAULT '{}'::jsonb,
  output jsonb,
  budget jsonb NOT NULL DEFAULT '{}'::jsonb,
  usage jsonb NOT NULL DEFAULT '{}'::jsonb,
  error jsonb,
  started_at timestamptz,
  ended_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX runs_tenant_status_idx ON runs (tenant_id, status, created_at DESC);
CREATE INDEX runs_status_idx ON runs (status) WHERE status IN ('queued','running','waiting_approval','waiting_input');

CREATE TABLE run_checkpoints (
  id bigserial PRIMARY KEY,
  run_id uuid NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  seq int NOT NULL,
  state jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (run_id, seq)
);

CREATE TABLE run_events (
  id bigserial PRIMARY KEY,
  run_id uuid NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  seq int NOT NULL,
  type text NOT NULL,
  data jsonb NOT NULL DEFAULT '{}'::jsonb,
  hash text NOT NULL DEFAULT '',
  prev_hash text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (run_id, seq)
);
CREATE TRIGGER run_events_immutable BEFORE UPDATE OR DELETE ON run_events FOR EACH ROW EXECUTE FUNCTION forbid_mutation();

CREATE TABLE sessions (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  space_id uuid NOT NULL,
  user_id uuid NOT NULL,
  app_id uuid,
  agent_id uuid,
  title text NOT NULL DEFAULT '',
  state jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE messages (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  session_id uuid NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  run_id uuid,
  role text NOT NULL CHECK (role IN ('user','assistant','system','tool')),
  content jsonb NOT NULL DEFAULT '{}'::jsonb,
  citations jsonb,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE approvals (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  run_id uuid,
  node_id text NOT NULL DEFAULT '',
  tool_call_id text NOT NULL DEFAULT '',
  kind text NOT NULL DEFAULT 'tool_write' CHECK (kind IN ('tool_write','app_publish','app_archive','pack_install')),
  policy text NOT NULL DEFAULT 'risk_based',
  resource_type text NOT NULL DEFAULT '',
  resource_id text NOT NULL DEFAULT '',
  summary text NOT NULL DEFAULT '',
  payload jsonb NOT NULL DEFAULT '{}'::jsonb,
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','rejected','expired','cancelled')),
  requested_by uuid,
  decided_by uuid,
  decide_comment text NOT NULL DEFAULT '',
  expires_at timestamptz,
  decided_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX approvals_run_tool_idx ON approvals (run_id, tool_call_id) WHERE tool_call_id <> '';
CREATE INDEX approvals_tenant_status_idx ON approvals (tenant_id, status, created_at DESC);

CREATE TABLE jobs (
  id bigserial PRIMARY KEY,
  kind text NOT NULL,
  payload jsonb NOT NULL DEFAULT '{}'::jsonb,
  status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','done','failed','dead')),
  locked_by text,
  locked_until timestamptz,
  attempts int NOT NULL DEFAULT 0,
  run_after timestamptz NOT NULL DEFAULT now(),
  last_error text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX jobs_claim_idx ON jobs (status, run_after);

-- ============================================================
-- Knowledge
-- ============================================================
CREATE TABLE datasets (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  space_id uuid NOT NULL,
  name text NOT NULL,
  description text NOT NULL DEFAULT '',
  classification smallint NOT NULL DEFAULT 1 CHECK (classification BETWEEN 0 AND 3),
  embedding_model text NOT NULL DEFAULT '',
  chunk_policy jsonb NOT NULL DEFAULT '{"strategy":"general","max_chars":800,"overlap":80}'::jsonb,
  shared boolean NOT NULL DEFAULT false,
  created_by uuid,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE documents (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  dataset_id uuid NOT NULL REFERENCES datasets(id) ON DELETE CASCADE,
  filename text NOT NULL,
  mime text NOT NULL DEFAULT '',
  size bigint NOT NULL DEFAULT 0,
  s3_key text NOT NULL DEFAULT '',
  sha256 text NOT NULL DEFAULT '',
  version int NOT NULL DEFAULT 1,
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','parsing','parsed','indexing','ready','failed')),
  error text NOT NULL DEFAULT '',
  page_count int NOT NULL DEFAULT 0,
  blob_meta jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_by uuid,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  deleted_at timestamptz
);
CREATE UNIQUE INDEX documents_dataset_sha_idx ON documents (dataset_id, sha256) WHERE deleted_at IS NULL;

CREATE TABLE document_versions (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  document_id uuid NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  version int NOT NULL,
  s3_key text NOT NULL,
  sha256 text NOT NULL,
  parsed_s3_key text NOT NULL DEFAULT '',
  page_count int NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (document_id, version)
);

CREATE TABLE chunks (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  dataset_id uuid NOT NULL,
  document_id uuid NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  document_version_id uuid,
  seq int NOT NULL,
  text text NOT NULL,
  page_from int NOT NULL DEFAULT 1,
  page_to int NOT NULL DEFAULT 1,
  bbox jsonb,
  section_path text NOT NULL DEFAULT '',
  meta jsonb NOT NULL DEFAULT '{}'::jsonb,
  acl_scope text NOT NULL DEFAULT '',
  tsv tsvector,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX chunks_document_idx ON chunks (document_id);
CREATE INDEX chunks_dataset_idx ON chunks (dataset_id);
CREATE INDEX chunks_tsv_idx ON chunks USING GIN (tsv);

CREATE TABLE chunk_embeddings (
  chunk_id uuid NOT NULL REFERENCES chunks(id) ON DELETE CASCADE,
  model text NOT NULL,
  dim int NOT NULL DEFAULT 1024,
  embedding vector(1024) NOT NULL,
  PRIMARY KEY (chunk_id, model)
);
CREATE INDEX chunk_embeddings_hnsw_idx ON chunk_embeddings USING hnsw (embedding vector_cosine_ops);

CREATE TABLE retrieval_logs (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  user_id uuid,
  dataset_ids uuid[],
  query text NOT NULL,
  filters jsonb NOT NULL DEFAULT '{}'::jsonb,
  top_k int NOT NULL DEFAULT 10,
  hits jsonb NOT NULL DEFAULT '[]'::jsonb,
  latency_ms int NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE graph_edges (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  dataset_id uuid NOT NULL,
  src text NOT NULL,
  rel text NOT NULL,
  dst text NOT NULL,
  meta jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now()
);

-- ============================================================
-- Governance & ops
-- ============================================================
CREATE TABLE audit_logs (
  id bigserial PRIMARY KEY,
  tenant_id uuid NOT NULL,
  actor text NOT NULL DEFAULT '',
  actor_type text NOT NULL DEFAULT 'user' CHECK (actor_type IN ('user','agent','system')),
  action text NOT NULL,
  resource text NOT NULL DEFAULT '',
  resource_id text NOT NULL DEFAULT '',
  result text NOT NULL DEFAULT 'ok',
  run_id uuid,
  event_seq int,
  evidence_hash text NOT NULL DEFAULT '',
  prev_hash text NOT NULL DEFAULT '',
  ip text NOT NULL DEFAULT '',
  meta jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_logs_tenant_idx ON audit_logs (tenant_id, created_at DESC);
CREATE TRIGGER audit_logs_immutable BEFORE UPDATE OR DELETE ON audit_logs FOR EACH ROW EXECUTE FUNCTION forbid_mutation();

CREATE TABLE quota_policies (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  scope text NOT NULL DEFAULT 'tenant' CHECK (scope IN ('tenant','space','user')),
  scope_id uuid,
  period text NOT NULL DEFAULT 'month' CHECK (period IN ('day','month')),
  limits jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE usage_ledger (
  id bigserial PRIMARY KEY,
  tenant_id uuid NOT NULL,
  space_id uuid,
  user_id uuid,
  app_id uuid,
  run_id uuid,
  kind text NOT NULL CHECK (kind IN ('model_tokens','tool_calls','steps','pu')),
  qty bigint NOT NULL DEFAULT 0,
  unit text NOT NULL DEFAULT '',
  model text NOT NULL DEFAULT '',
  meta jsonb NOT NULL DEFAULT '{}'::jsonb,
  ts timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX usage_ledger_tenant_ts_idx ON usage_ledger (tenant_id, ts);

CREATE TABLE evaluators (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  name text NOT NULL,
  kind text NOT NULL CHECK (kind IN ('llm_judge','rule','retrieval')),
  config jsonb NOT NULL DEFAULT '{}'::jsonb,
  version int NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE eval_sets (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  pack_id text NOT NULL DEFAULT '',
  name text NOT NULL,
  description text NOT NULL DEFAULT '',
  version int NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE eval_cases (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  set_id uuid NOT NULL REFERENCES eval_sets(id) ON DELETE CASCADE,
  input jsonb NOT NULL DEFAULT '{}'::jsonb,
  expected jsonb NOT NULL DEFAULT '{}'::jsonb,
  assertions jsonb NOT NULL DEFAULT '[]'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE eval_tasks (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  name text NOT NULL DEFAULT '',
  set_id uuid NOT NULL REFERENCES eval_sets(id),
  evaluator_ids uuid[] NOT NULL DEFAULT '{}',
  target_app_id uuid,
  target_callable_id uuid,
  target_version int,
  status text NOT NULL DEFAULT 'idle' CHECK (status IN ('idle','running','succeeded','failed')),
  summary jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_by uuid,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE eval_runs (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  task_id uuid NOT NULL REFERENCES eval_tasks(id) ON DELETE CASCADE,
  set_id uuid NOT NULL,
  target_version int,
  status text NOT NULL DEFAULT 'running' CHECK (status IN ('running','succeeded','failed')),
  summary jsonb NOT NULL DEFAULT '{}'::jsonb,
  started_at timestamptz NOT NULL DEFAULT now(),
  ended_at timestamptz
);

CREATE TABLE eval_results (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  run_id uuid NOT NULL REFERENCES eval_runs(id) ON DELETE CASCADE,
  case_id uuid NOT NULL,
  passed boolean NOT NULL DEFAULT false,
  score double precision NOT NULL DEFAULT 0,
  details jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE credentials (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  space_id uuid NOT NULL,
  name text NOT NULL,
  scope text NOT NULL DEFAULT 'custom' CHECK (scope IN ('custom','enterprise_shared')),
  kind text NOT NULL DEFAULT 'api_key',
  secret_enc bytea NOT NULL,
  ref_count int NOT NULL DEFAULT 0,
  meta jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE alert_rules (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  name text NOT NULL,
  metric text NOT NULL DEFAULT 'error_rate',
  comparator text NOT NULL DEFAULT 'gt' CHECK (comparator IN ('gt','gte','lt','lte')),
  threshold double precision NOT NULL DEFAULT 0,
  window_seconds int NOT NULL DEFAULT 300,
  channels jsonb NOT NULL DEFAULT '["inapp"]'::jsonb,
  enabled boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE alerts (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  rule_id uuid REFERENCES alert_rules(id) ON DELETE SET NULL,
  status text NOT NULL DEFAULT 'firing' CHECK (status IN ('firing','resolved')),
  value double precision NOT NULL DEFAULT 0,
  message text NOT NULL DEFAULT '',
  triggered_at timestamptz NOT NULL DEFAULT now(),
  resolved_at timestamptz
);

CREATE TABLE packs (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  key text NOT NULL,
  version text NOT NULL,
  title text NOT NULL DEFAULT '',
  manifest jsonb NOT NULL DEFAULT '{}'::jsonb,
  files jsonb NOT NULL DEFAULT '{}'::jsonb,
  signature text NOT NULL DEFAULT '',
  status text NOT NULL DEFAULT 'installed' CHECK (status IN ('installed','disabled','rolled_back')),
  installed_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, key)
);

CREATE TABLE licenses (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  key_id text NOT NULL,
  licensee text NOT NULL DEFAULT '',
  license text NOT NULL,
  features jsonb NOT NULL DEFAULT '[]'::jsonb,
  limits jsonb NOT NULL DEFAULT '{}'::jsonb,
  expires_at timestamptz,
  status text NOT NULL DEFAULT 'active',
  activated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE handoffs (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL,
  run_id uuid,
  token text NOT NULL UNIQUE,
  reason text NOT NULL DEFAULT '',
  payload jsonb NOT NULL DEFAULT '{}'::jsonb,
  status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','resolved')),
  created_at timestamptz NOT NULL DEFAULT now()
);

-- ============================================================
-- Seed builtin roles / permissions / templates
-- ============================================================
INSERT INTO roles(role, description) VALUES
  ('owner','租户拥有者'), ('admin','租户管理员'), ('member','普通成员'),
  ('space_admin','空间管理员'), ('editor','空间编辑者'), ('viewer','只读');
INSERT INTO role_permissions(role, resource, action) VALUES
  ('owner','*','*'), ('admin','*','*'),
  ('member','app','read'), ('member','app','create'), ('member','app','update'), ('member','app','run'),
  ('member','workflow','read'), ('member','workflow','create'), ('member','workflow','update'),
  ('member','agent','read'), ('member','agent','create'), ('member','agent','update'),
  ('member','tool','read'), ('member','tool','create'), ('member','knowledge','read'), ('member','knowledge','write'),
  ('member','run','read'), ('member','run','create'), ('member','approval','read'), ('member','approval','decide'),
  ('space_admin','*','*'), ('editor','app','read'), ('editor','app','update'), ('editor','app','run'),
  ('viewer','app','read'), ('viewer','run','read');

INSERT INTO app_templates(key, name, category, kind, description, manifest) VALUES
 ('standard-kb-qa','知识库问答','通用','standard','标准模式：提示词 + 知识库检索',
  '{"config":{"prompt":"你是企业知识助手。仅根据检索到的知识回答，并给出引用。","welcome":"你好，请问有什么可以帮你？","examples":["报销流程是什么？","合同审批需要哪些材料？"],"knowledge":[],"model":""}}'),
 ('workflow-contract-review','合同审查比对','法务','workflow','单工作流应用：解析→条款对齐→风险标注→报告',
  '{"config":{"prompt":"合同审查助手","welcome":"上传合同开始审查","workflow":"@workflow:contract.review"}}'),
 ('agent-erp-assistant','ERP 助手','企业办公','agent','Agent 模式：自主规划 + 工具调用 + 写操作审批',
  '{"config":{"prompt":"你是企业 ERP 助手，查询订单并协助创建工单。写操作必须先获得审批。","welcome":"可以帮你查订单、建工单","tools":["tool://erp.query","tool://erp.create_ticket"]}}'),
 ('agent-bidding-assistant','招投标助手','建筑','agent','招投标场景：文件解析、资格核验、清标复算','{"config":{"prompt":"你是招投标业务助手","welcome":"请输入项目名称"}}');
