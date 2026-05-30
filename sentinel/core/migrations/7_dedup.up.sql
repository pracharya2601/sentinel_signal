-- Semantic entity resolution / dedup (AI/ML API embeddings).
--
-- Sentinel's scale story claims "1M contacts dedupe to ~100k companies." This
-- makes it real: we embed each golden account's identity (name + domain +
-- about) and cluster near-duplicates by cosine similarity, then let a STEWARD
-- govern the merge — dedup is a proposal, not an auto-action, same as every
-- other write in the system.

-- Cached identity embeddings, one row per golden account. vector is stored as
-- a JSON array of float8 (no pgvector dependency — the account set is small
-- enough to cosine-compare in Go). identity_text is kept so we recompute only
-- when the underlying identity actually changes.
CREATE TABLE account_embeddings (
    account_id    UUID PRIMARY KEY REFERENCES accounts_golden(id) ON DELETE CASCADE,
    identity_text TEXT NOT NULL,
    model         TEXT NOT NULL,
    vector        JSONB NOT NULL,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Allow a 'merged' audit action so a governed dedup merge lands in the same
-- append-only audit trail (and audit export) as proposed/approved/promoted.
ALTER TABLE enrichment_audit DROP CONSTRAINT enrichment_audit_action_check;
ALTER TABLE enrichment_audit ADD CONSTRAINT enrichment_audit_action_check
    CHECK (action IN ('proposed', 'approved', 'rejected', 'promoted', 'merged'));
