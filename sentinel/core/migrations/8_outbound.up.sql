-- Outbound connections — push settled golden records OUT to downstream
-- systems. See SYSTEM-DESIGN.md §4.5.
--
-- Golden is the hub: outbound is a deterministic projection of a SETTLED
-- golden record, so it is governed for free — only steward-approved facts
-- ever leave the system. The webhook sink is LIVE (real HTTP POST); the
-- Snowflake / Databricks / MDM sinks are SIMULATED — they render the exact
-- SQL / API payload a real target would run, and the warehouse sims land
-- the row in warehouse_mirror so the hop is visible without a real account.

-- A configured outbound target.
CREATE TABLE sinks (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    kind        TEXT NOT NULL CHECK (kind IN ('webhook','snowflake_sim','databricks_sim','mdm_sim')),
    name        TEXT NOT NULL,
    config      JSONB NOT NULL DEFAULT '{}',   -- e.g. {"url":"..."} for webhook; {"database","schema","table"} for warehouses
    enabled     BOOLEAN NOT NULL DEFAULT false,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Every push attempt — the visible audit of what shipped where.
CREATE TABLE outbound_log (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    sink_id     UUID REFERENCES sinks(id) ON DELETE SET NULL,
    sink_kind   TEXT NOT NULL,
    sink_name   TEXT NOT NULL,
    account_id  UUID REFERENCES accounts_golden(id) ON DELETE SET NULL,
    domain      TEXT NOT NULL,
    status      TEXT NOT NULL CHECK (status IN ('pushed','failed','invalid','skipped')),
    detail      TEXT NOT NULL DEFAULT '',     -- rendered SQL / API payload / HTTP status / error
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_outbound_log_created ON outbound_log(created_at DESC);
CREATE INDEX idx_outbound_log_account ON outbound_log(account_id);

-- The simulated warehouse landing table — what a real Snowflake/Databricks
-- would hold after the MERGE. Composite PK (account_id, target) so each
-- simulated warehouse keeps its own landed copy of the record.
CREATE TABLE warehouse_mirror (
    account_id  UUID NOT NULL REFERENCES accounts_golden(id) ON DELETE CASCADE,
    target      TEXT NOT NULL DEFAULT 'snowflake_sim',
    domain      TEXT NOT NULL,
    name        TEXT NOT NULL,
    headcount   TEXT NOT NULL DEFAULT '',
    hq_location TEXT NOT NULL DEFAULT '',
    industry    TEXT NOT NULL DEFAULT '',
    raw         JSONB NOT NULL DEFAULT '{}',
    merged_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (account_id, target)
);
CREATE INDEX idx_warehouse_mirror_merged ON warehouse_mirror(merged_at DESC);

-- Seed the four demo sinks. The two warehouse sims are enabled by default so
-- the page shows activity immediately; the MDM sim and the live webhook start
-- disabled (webhook has no URL configured yet).
INSERT INTO sinks (kind, name, config, enabled) VALUES
    ('snowflake_sim',  'Snowflake (simulated)',  '{"database":"ANALYTICS","schema":"MDM","table":"ACCOUNTS"}', true),
    ('databricks_sim', 'Databricks (simulated)', '{"catalog":"main","schema":"mdm","table":"accounts"}',      true),
    ('mdm_sim',        'Reltio MDM (simulated)', '{"endpoint":"https://demo.reltio.com/api/entities"}',       false),
    ('webhook',        'Webhook',                '{"url":""}',                                                false);
