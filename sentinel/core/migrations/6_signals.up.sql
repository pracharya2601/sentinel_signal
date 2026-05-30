-- ---------------------------------------------------------------------------
-- Change signals: real-time intelligence derived from golden-record drift.
--
-- Every time a re-enrichment is approved and a field's value CHANGES against
-- the existing golden record, that delta is a signal worth a human's
-- attention — funding raised, a new exec, headcount swing, status change.
-- Sentinel captures each delta, classifies it (type + severity), and records
-- the recommended downstream action (the "trigger").
--
-- Source of truth: signals are generated inside approveProposalTx (golden.go)
-- as part of the same transaction that merges the record, and can be
-- backfilled from historical 'promoted' audit rows (which already carry
-- payload_before/payload_after). See signals.go.
-- ---------------------------------------------------------------------------

CREATE TABLE change_signals (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id         UUID REFERENCES accounts_golden(id) ON DELETE CASCADE,
    domain             TEXT NOT NULL,
    field              TEXT NOT NULL,
    old_value          JSONB,
    new_value          JSONB,
    -- funding | leadership | headcount | firmographic | risk | other
    signal_type        TEXT NOT NULL,
    -- high | medium | low
    severity           TEXT NOT NULL,
    summary            TEXT NOT NULL,           -- human "what changed"
    action             TEXT NOT NULL,           -- recommended downstream trigger
    -- new | acknowledged
    status             TEXT NOT NULL DEFAULT 'new',
    source_proposal_id UUID,
    detected_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    acknowledged_at    TIMESTAMPTZ
);

CREATE INDEX idx_signals_detected ON change_signals(detected_at DESC);
CREATE INDEX idx_signals_account  ON change_signals(account_id);
CREATE INDEX idx_signals_status   ON change_signals(status);

-- Idempotent backfill / re-derivation: at most one signal per
-- (source_proposal_id, field). Lets the backfill endpoint run repeatedly and
-- the in-transaction writer stay safe under retries.
CREATE UNIQUE INDEX idx_signals_dedupe
    ON change_signals(source_proposal_id, field)
    WHERE source_proposal_id IS NOT NULL;
