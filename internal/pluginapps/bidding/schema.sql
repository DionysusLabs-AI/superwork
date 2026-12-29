CREATE SCHEMA IF NOT EXISTS plugin_bidding;

CREATE TABLE IF NOT EXISTS plugin_bidding.projects (
  id uuid PRIMARY KEY,
  tenant_id uuid NOT NULL,
  user_id uuid NOT NULL,
  name text NOT NULL,
  code text NOT NULL DEFAULT '',
  description text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS bidding_projects_tenant_idx ON plugin_bidding.projects (tenant_id, created_at DESC);

CREATE TABLE IF NOT EXISTS plugin_bidding.lots (
  id uuid PRIMARY KEY,
  project_id uuid NOT NULL REFERENCES plugin_bidding.projects(id) ON DELETE CASCADE,
  tenant_id uuid NOT NULL,
  name text NOT NULL,
  code text NOT NULL DEFAULT '',
  max_price numeric(18,2) NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS bidding_lots_project_idx ON plugin_bidding.lots (project_id, created_at);

CREATE TABLE IF NOT EXISTS plugin_bidding.documents (
  id uuid PRIMARY KEY,
  tenant_id uuid NOT NULL,
  user_id uuid NOT NULL,
  project_id uuid NOT NULL,
  lot_id uuid NOT NULL,
  doc_type text NOT NULL DEFAULT 'tender',
  bidder_name text NOT NULL DEFAULT '',
  filename text NOT NULL,
  mime text NOT NULL DEFAULT '',
  size bigint NOT NULL DEFAULT 0,
  storage_key text NOT NULL,
  text_content text NOT NULL DEFAULT '',
  pages jsonb NOT NULL DEFAULT '[]'::jsonb,
  page_count int NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS bidding_documents_lot_idx ON plugin_bidding.documents (lot_id, created_at);

CREATE TABLE IF NOT EXISTS plugin_bidding.reviews (
  id uuid PRIMARY KEY,
  tenant_id uuid NOT NULL,
  user_id uuid NOT NULL,
  project_id uuid NOT NULL,
  lot_id uuid NOT NULL,
  document_id uuid NOT NULL,
  doc_type text NOT NULL DEFAULT 'tender',
  filename text NOT NULL DEFAULT '',
  bidder_name text NOT NULL DEFAULT '',
  status text NOT NULL DEFAULT 'running',
  summary text NOT NULL DEFAULT '',
  dimensions jsonb NOT NULL DEFAULT '[]'::jsonb,
  stats jsonb NOT NULL DEFAULT '{}'::jsonb,
  usage jsonb NOT NULL DEFAULT '{}'::jsonb,
  error text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  finished_at timestamptz
);
CREATE INDEX IF NOT EXISTS bidding_reviews_lot_idx ON plugin_bidding.reviews (lot_id, created_at DESC);

CREATE TABLE IF NOT EXISTS plugin_bidding.review_items (
  id uuid PRIMARY KEY,
  review_id uuid NOT NULL REFERENCES plugin_bidding.reviews(id) ON DELETE CASCADE,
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
CREATE INDEX IF NOT EXISTS bidding_review_items_idx ON plugin_bidding.review_items (review_id, seq);

CREATE TABLE IF NOT EXISTS plugin_bidding.quotes (
  id uuid PRIMARY KEY,
  tenant_id uuid NOT NULL,
  lot_id uuid NOT NULL REFERENCES plugin_bidding.lots(id) ON DELETE CASCADE,
  bidder_name text NOT NULL,
  total_price numeric(18,2) NOT NULL DEFAULT 0,
  notes text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (lot_id, bidder_name)
);

CREATE TABLE IF NOT EXISTS plugin_bidding.pricing_runs (
  id uuid PRIMARY KEY,
  tenant_id uuid NOT NULL,
  lot_id uuid NOT NULL REFERENCES plugin_bidding.lots(id) ON DELETE CASCADE,
  user_id uuid NOT NULL,
  rule jsonb NOT NULL DEFAULT '{}'::jsonb,
  benchmark numeric(18,2) NOT NULL DEFAULT 0,
  results jsonb NOT NULL DEFAULT '[]'::jsonb,
  formula text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS bidding_pricing_lot_idx ON plugin_bidding.pricing_runs (lot_id, created_at DESC);
