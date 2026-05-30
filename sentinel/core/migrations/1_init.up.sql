-- Sentinel — initial schema
-- See SYSTEM-DESIGN.md §5.1 for data model rationale.
-- See SPRINT-PLAN.md §"Mandatory cuts" for what's intentionally omitted
-- (tenant_id, entity_type — reserved for v2 but not in hackathon scope).

CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- ---------------------------------------------------------------------------
-- Golden tables: verified, steward-approved records of truth.
-- ---------------------------------------------------------------------------

CREATE TABLE accounts_golden (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    domain      TEXT UNIQUE NOT NULL,
    name        TEXT NOT NULL,
    data        JSONB NOT NULL DEFAULT '{}',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE contacts_golden (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id  UUID NOT NULL REFERENCES accounts_golden(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    title       TEXT,
    linkedin    TEXT,
    data        JSONB NOT NULL DEFAULT '{}',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_contacts_account ON contacts_golden(account_id);

-- ---------------------------------------------------------------------------
-- Proposals: staged enrichments awaiting steward decision.
-- payload conforms to the Payload schema in SYSTEM-DESIGN.md §5.2.
-- ---------------------------------------------------------------------------

CREATE TABLE enrichment_proposals (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id           UUID REFERENCES accounts_golden(id) ON DELETE SET NULL,
    target_domain        TEXT NOT NULL,
    payload              JSONB NOT NULL,
    confidence           DOUBLE PRECISION NOT NULL,
    confidence_breakdown JSONB NOT NULL,
    has_conflict         BOOLEAN NOT NULL DEFAULT false,
    status               TEXT NOT NULL DEFAULT 'PENDING'
                         CHECK (status IN ('PENDING', 'APPROVED', 'REJECTED')),
    created_by_agent     TEXT,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    reviewed_by          TEXT,
    reviewed_at          TIMESTAMPTZ,
    rejection_reason     TEXT
);

CREATE INDEX idx_proposals_status        ON enrichment_proposals(status);
CREATE INDEX idx_proposals_target_domain ON enrichment_proposals(target_domain);
CREATE INDEX idx_proposals_created_at    ON enrichment_proposals(created_at DESC);

-- ---------------------------------------------------------------------------
-- Audit log: append-only history of every proposal lifecycle event.
-- See SYSTEM-DESIGN.md §6.2 for the lifecycle (proposed -> approved/rejected -> promoted).
-- ---------------------------------------------------------------------------

CREATE TABLE enrichment_audit (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    proposal_id     UUID REFERENCES enrichment_proposals(id) ON DELETE SET NULL,
    account_id      UUID,
    action          TEXT NOT NULL
                    CHECK (action IN ('proposed', 'approved', 'rejected', 'promoted')),
    actor_type      TEXT NOT NULL
                    CHECK (actor_type IN ('agent', 'human')),
    actor_id        TEXT NOT NULL,
    payload_before  JSONB,
    payload_after   JSONB,
    reason          TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_audit_account     ON enrichment_audit(account_id);
CREATE INDEX idx_audit_proposal    ON enrichment_audit(proposal_id);
CREATE INDEX idx_audit_created_at  ON enrichment_audit(created_at DESC);

-- ---------------------------------------------------------------------------
-- Bright Data response cache.
-- Keyed on (source, target); overwrite freely on cache miss.
-- response is TEXT to accommodate JSON, raw HTML, or markdown uniformly —
-- each caller parses according to source.
-- ---------------------------------------------------------------------------

CREATE TABLE brightdata_cache (
    source      TEXT NOT NULL,
    target      TEXT NOT NULL,
    response    TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (source, target)
);
