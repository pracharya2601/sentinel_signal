-- Allow 'system' actor_type on enrichment_audit rows.
-- The 'promoted' audit event (downstream effect of approval) is an automated
-- system action, not directly attributable to the steward who approved.
-- See SYSTEM-DESIGN.md §6.2 and enrichment/golden.go::approveProposalTx.

ALTER TABLE enrichment_audit DROP CONSTRAINT enrichment_audit_actor_type_check;

ALTER TABLE enrichment_audit ADD CONSTRAINT enrichment_audit_actor_type_check
    CHECK (actor_type IN ('agent', 'human', 'system'));
