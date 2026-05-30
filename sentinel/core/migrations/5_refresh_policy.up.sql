-- ---------------------------------------------------------------------------
-- Refresh policy: the steward-owned data-freshness control plane.
--
-- Singleton config row (id is pinned to 1) describing HOW the system decides
-- which golden records to re-verify and when. The scheduler/signal pipeline
-- that CONSUMES this policy is v2; the policy itself is real and persisted so
-- the steward can configure scope, signals, the TTL floor, and a daily budget.
--
--   scope_rules  - {rule_key: bool} which engagement tiers are in scope
--   signals      - {signal_key: bool} which change-signals trigger a refresh
--   ttl_days     - max staleness floor: re-verify anything older than this
--   daily_budget - hard ceiling on deep scrapes/day
-- ---------------------------------------------------------------------------

CREATE TABLE refresh_policy (
    id           INT PRIMARY KEY DEFAULT 1,
    scope_rules  JSONB NOT NULL DEFAULT '{}',
    signals      JSONB NOT NULL DEFAULT '{}',
    ttl_days     INT  NOT NULL DEFAULT 90,
    daily_budget INT  NOT NULL DEFAULT 1000,
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT refresh_policy_singleton CHECK (id = 1)
);

-- Seed the single row with sensible defaults: refresh open opportunities and
-- approaching renewals, watch the high-signal change events, 90-day floor.
INSERT INTO refresh_policy (id, scope_rules, signals, ttl_days, daily_budget)
VALUES (
    1,
    '{"open_opportunities": true, "renewals_90d": true, "icp_tier1": false, "watchlist": true}',
    '{"funding": true, "leadership": true, "layoffs": true, "ma": true, "headcount": false, "news": true}',
    90,
    1000
)
ON CONFLICT (id) DO NOTHING;
