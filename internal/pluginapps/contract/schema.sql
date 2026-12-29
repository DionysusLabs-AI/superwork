CREATE SCHEMA IF NOT EXISTS plugin_contract;

CREATE TABLE IF NOT EXISTS plugin_contract.documents (
  id uuid PRIMARY KEY,
  tenant_id uuid NOT NULL,
  user_id uuid NOT NULL,
  filename text NOT NULL,
  mime text NOT NULL DEFAULT '',
  size bigint NOT NULL DEFAULT 0,
  storage_key text NOT NULL,
  text_content text NOT NULL DEFAULT '',
  pages jsonb NOT NULL DEFAULT '[]'::jsonb,
  page_count int NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS contract_documents_tenant_idx ON plugin_contract.documents (tenant_id, created_at DESC);

CREATE TABLE IF NOT EXISTS plugin_contract.reviews (
  id uuid PRIMARY KEY,
  tenant_id uuid NOT NULL,
  user_id uuid NOT NULL,
  document_id uuid NOT NULL,
  filename text NOT NULL DEFAULT '',
  contract_type text NOT NULL DEFAULT '',
  stance text NOT NULL DEFAULT '',
  status text NOT NULL DEFAULT 'running',
  summary text NOT NULL DEFAULT '',
  dimensions jsonb NOT NULL DEFAULT '[]'::jsonb,
  stats jsonb NOT NULL DEFAULT '{}'::jsonb,
  usage jsonb NOT NULL DEFAULT '{}'::jsonb,
  error text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  finished_at timestamptz
);
CREATE INDEX IF NOT EXISTS contract_reviews_tenant_idx ON plugin_contract.reviews (tenant_id, user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS plugin_contract.review_items (
  id uuid PRIMARY KEY,
  review_id uuid NOT NULL REFERENCES plugin_contract.reviews(id) ON DELETE CASCADE,
  tenant_id uuid NOT NULL,
  seq int NOT NULL DEFAULT 0,
  dimension text NOT NULL,
  dimension_label text NOT NULL DEFAULT '',
  item text NOT NULL DEFAULT '',
  detail text NOT NULL DEFAULT '',
  risk text NOT NULL DEFAULT 'none',
  suggestion text NOT NULL DEFAULT '',
  source_text text NOT NULL DEFAULT '',
  clause_no text NOT NULL DEFAULT '',
  laws jsonb NOT NULL DEFAULT '[]'::jsonb,
  revised_text text NOT NULL DEFAULT '',
  confidence double precision NOT NULL DEFAULT 0,
  char_start int NOT NULL DEFAULT -1,
  char_end int NOT NULL DEFAULT -1,
  anchor_quality text NOT NULL DEFAULT 'none',
  disposition text NOT NULL DEFAULT 'pending',
  disposition_note text NOT NULL DEFAULT '',
  disposition_by uuid,
  disposition_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS contract_review_items_idx ON plugin_contract.review_items (review_id, seq);
