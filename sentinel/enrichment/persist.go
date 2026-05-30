// Persistence layer for enrichment proposals.
//
// Persist runs a single Postgres transaction that:
//  1. INSERTs the proposal row (payload as JSONB, confidence + breakdown,
//     has_conflict, status='PENDING', created_by_agent, target_domain)
//  2. INSERTs the matching audit row (action='proposed', actor_type='agent',
//     payload_after = the same JSONB)
//
// If the audit INSERT fails, the proposal INSERT rolls back — proposals
// without an audit trail are an invariant violation (see SYSTEM-DESIGN.md
// §1.3 "every fact has provenance" — that applies to the proposal lifecycle
// itself, not just its contents).
//
// No webhook emission here. That's the api service's job on approval (§6.2).
package enrichment

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"encore.dev/rlog"
	"encore.dev/storage/sqldb"

	"github.com/google/uuid"
)

// Persist writes a scored payload to enrichment_proposals + enrichment_audit
// in a single transaction and returns the new proposal UUID.
//
// Callers (the POST /enrich endpoint) supply:
//   - payload: the synthesized payload from EnrichAccount
//   - overall: the proposal-level confidence (min of field finals)
//   - breakdownsByField: per-field scoring trace (for confidence_breakdown)
//   - agentID: who proposed this. For the hackathon this is the model name
//     (e.g. "openai-gpt-4o"); v2 swaps in real agent identities.
//
// The function is NOT idempotent — each call creates a new proposal (see
// SYSTEM-DESIGN.md §8.4: enrichment is intentionally non-idempotent so
// stewards can re-enrich and see drift).
func Persist(
	ctx context.Context,
	db *sqldb.Database,
	payload *Payload,
	overall float64,
	breakdownsByField map[string]Breakdown,
	agentID string,
) (proposalID uuid.UUID, err error) {
	if payload == nil {
		return uuid.Nil, fmt.Errorf("persist: payload is nil")
	}
	if db == nil {
		return uuid.Nil, fmt.Errorf("persist: db is nil")
	}

	// Marshal once — the same bytes flow into both rows (payload column on
	// the proposal, payload_after on the audit).
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return uuid.Nil, fmt.Errorf("persist: marshal payload: %w", err)
	}
	breakdownJSON, err := json.Marshal(breakdownsByField)
	if err != nil {
		return uuid.Nil, fmt.Errorf("persist: marshal breakdown: %w", err)
	}

	hasConflict := HasConflict(payload)

	tx, err := db.Begin(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("persist: begin tx: %w", err)
	}
	// Defer rollback. Commit() makes subsequent Rollback() a no-op in
	// pgx, so this is safe even on the happy path.
	defer func() {
		if err != nil {
			if rbErr := tx.Rollback(); rbErr != nil {
				rlog.Warn("persist: rollback failed", "err", rbErr.Error())
			}
		}
	}()

	// INSERT proposal — let Postgres mint the UUID (gen_random_uuid default
	// in the schema) and return it. account_id is NULL — accounts only get
	// created on approval (see §6.2), not on proposal.
	if err = tx.QueryRow(ctx, `
		INSERT INTO enrichment_proposals (
			target_domain,
			payload,
			confidence,
			confidence_breakdown,
			has_conflict,
			status,
			created_by_agent
		)
		VALUES ($1, $2::jsonb, $3, $4::jsonb, $5, 'PENDING', $6)
		RETURNING id`,
		payload.TargetDomain,
		string(payloadJSON),
		overall,
		string(breakdownJSON),
		hasConflict,
		agentID,
	).Scan(&proposalID); err != nil {
		return uuid.Nil, fmt.Errorf("persist: insert proposal: %w", err)
	}

	// INSERT audit row. action='proposed' is the only lifecycle event the
	// enrichment service emits; approve/reject/promote come from api.
	if _, err = tx.Exec(ctx, `
		INSERT INTO enrichment_audit (
			proposal_id,
			account_id,
			action,
			actor_type,
			actor_id,
			payload_after
		)
		VALUES ($1, NULL, 'proposed', 'agent', $2, $3::jsonb)`,
		proposalID,
		agentID,
		string(payloadJSON),
	); err != nil {
		return uuid.Nil, fmt.Errorf("persist: insert audit: %w", err)
	}

	if err = tx.Commit(); err != nil {
		return uuid.Nil, fmt.Errorf("persist: commit: %w", err)
	}

	rlog.Info("proposal persisted",
		"tenant_id", "demo",
		"proposal_id", proposalID.String(),
		"target_domain", payload.TargetDomain,
		"confidence", overall,
		"has_conflict", hasConflict,
		"field_count", len(payload.Fields),
	)
	return proposalID, nil
}

// LoadProposal fetches a single proposal row plus its audit trail for the
// GET /proposals/:id endpoint. Returns the parsed Payload, the stored
// breakdown, the proposal-level metadata, and the chronological audit
// events.
//
// Kept in this file (alongside Persist) because they share the row shape
// and JSONB parsing concerns.
func LoadProposal(
	ctx context.Context,
	db *sqldb.Database,
	id uuid.UUID,
) (*ProposalRecord, error) {
	if db == nil {
		return nil, fmt.Errorf("load: db is nil")
	}

	var (
		rec          ProposalRecord
		payloadStr   string
		breakdownStr string
		accountID    sql.NullString
		reviewedBy   sql.NullString
		rejectionMsg sql.NullString
		reviewedAt   sql.NullTime
		createdAt    time.Time
	)
	err := db.QueryRow(ctx, `
		SELECT
			id,
			account_id::text,
			target_domain,
			payload::text,
			confidence,
			confidence_breakdown::text,
			has_conflict,
			status,
			COALESCE(created_by_agent, ''),
			created_at,
			reviewed_by,
			reviewed_at,
			rejection_reason
		FROM enrichment_proposals
		WHERE id = $1`,
		id,
	).Scan(
		&rec.ID,
		&accountID,
		&rec.TargetDomain,
		&payloadStr,
		&rec.Confidence,
		&breakdownStr,
		&rec.HasConflict,
		&rec.Status,
		&rec.CreatedByAgent,
		&createdAt,
		&reviewedBy,
		&reviewedAt,
		&rejectionMsg,
	)
	if err != nil {
		return nil, fmt.Errorf("load proposal %s: %w", id, err)
	}
	if accountID.Valid {
		rec.AccountID = accountID.String
	}
	if reviewedBy.Valid {
		rec.ReviewedBy = reviewedBy.String
	}
	if reviewedAt.Valid {
		rec.ReviewedAt = reviewedAt.Time.UTC().Format(time.RFC3339)
	}
	if rejectionMsg.Valid {
		rec.RejectionReason = rejectionMsg.String
	}
	rec.CreatedAt = createdAt.UTC().Format(time.RFC3339)

	// Parse the JSONB columns. We use json.RawMessage on the wire so the
	// API consumer (Encore-generated client) sees opaque JSON; here we
	// also parse Payload into the typed struct for convenience.
	rec.Payload = json.RawMessage(payloadStr)
	rec.ConfidenceBreakdown = json.RawMessage(breakdownStr)

	var parsed Payload
	if err := json.Unmarshal([]byte(payloadStr), &parsed); err == nil {
		rec.ParsedPayload = &parsed
	}
	// Don't fail on parse error — we still want to surface the row even
	// if the JSONB is malformed (operators need that signal).

	// Audit trail — chronological. account_id can be NULL on 'proposed'
	// rows; we COALESCE for the wire (empty string ⇒ no account yet).
	rows, err := db.Query(ctx, `
		SELECT
			id,
			proposal_id,
			account_id,
			action,
			actor_type,
			actor_id,
			payload_before::text,
			payload_after::text,
			reason,
			created_at
		FROM enrichment_audit
		WHERE proposal_id = $1
		ORDER BY created_at ASC`,
		id,
	)
	if err != nil {
		return nil, fmt.Errorf("load audit for %s: %w", id, err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			ev         AuditEvent
			propID     uuid.NullUUID
			acctID     uuid.NullUUID
			before     sql.NullString
			after      sql.NullString
			reason     sql.NullString
			auditTime  time.Time
			auditEvID  uuid.UUID
		)
		if err := rows.Scan(
			&auditEvID,
			&propID,
			&acctID,
			&ev.Action,
			&ev.ActorType,
			&ev.ActorID,
			&before,
			&after,
			&reason,
			&auditTime,
		); err != nil {
			return nil, fmt.Errorf("scan audit row: %w", err)
		}
		ev.ID = auditEvID.String()
		if propID.Valid {
			ev.ProposalID = propID.UUID.String()
		}
		if acctID.Valid {
			ev.AccountID = acctID.UUID.String()
		}
		if before.Valid {
			ev.PayloadBefore = json.RawMessage(before.String)
		}
		if after.Valid {
			ev.PayloadAfter = json.RawMessage(after.String)
		}
		if reason.Valid {
			ev.Reason = reason.String
		}
		ev.CreatedAt = auditTime.UTC().Format(time.RFC3339)
		rec.AuditEvents = append(rec.AuditEvents, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate audit rows: %w", err)
	}

	// Resolve the CURRENT golden record by target_domain so the proposal page
	// can show a real before→after diff. Keyed on domain (not account_id),
	// because a pending re-enrichment proposal isn't linked to its account
	// until approval — that's why the panel looked "empty / first sighting"
	// even for domains we already have a golden record for. A miss (ErrNoRows
	// or any error) is treated as a genuine first sighting (CurrentGolden nil).
	var (
		cgID, cgName, cgData string
		cgUpdated            time.Time
	)
	if gErr := db.QueryRow(ctx, `
		SELECT id::text, name, data::text, updated_at
		FROM accounts_golden WHERE domain = $1`,
		rec.TargetDomain,
	).Scan(&cgID, &cgName, &cgData, &cgUpdated); gErr == nil {
		var keys map[string]json.RawMessage
		_ = json.Unmarshal([]byte(cgData), &keys)
		rec.CurrentGolden = &CurrentGoldenSnapshot{
			ID:         cgID,
			Domain:     rec.TargetDomain,
			Name:       cgName,
			Data:       json.RawMessage(cgData),
			UpdatedAt:  cgUpdated.UTC().Format(time.RFC3339),
			FieldCount: len(keys),
		}
	}

	return &rec, nil
}

// ProposalRecord is the read-model for GET /proposals/:id. Mirrors the
// proposal row + parsed payload + audit trail.
//
// JSONB columns (payload, confidence_breakdown, audit payload_*) are
// surfaced as json.RawMessage so Encore's schema validator accepts the
// type and clients see structured JSON, not stringified blobs.
type ProposalRecord struct {
	ID                  string          `json:"id"`
	AccountID           string          `json:"account_id,omitempty"`
	TargetDomain        string          `json:"target_domain"`
	Payload             json.RawMessage `json:"payload"`
	ParsedPayload       *Payload        `json:"parsed_payload,omitempty"`
	Confidence          float64         `json:"confidence"`
	ConfidenceBreakdown json.RawMessage `json:"confidence_breakdown"`
	HasConflict         bool            `json:"has_conflict"`
	Status              string          `json:"status"`
	CreatedByAgent      string          `json:"created_by_agent"`
	CreatedAt           string          `json:"created_at"`
	ReviewedBy          string          `json:"reviewed_by,omitempty"`
	ReviewedAt          string          `json:"reviewed_at,omitempty"`
	RejectionReason     string          `json:"rejection_reason,omitempty"`
	AuditEvents         []AuditEvent    `json:"audit_events"`
	// CurrentGolden is the existing golden record for this target_domain, if
	// one exists — resolved by DOMAIN, not account_id (pending proposals
	// aren't linked until approval). Powers the before→after diff on the
	// proposal page. nil ⇒ genuine first sighting.
	CurrentGolden *CurrentGoldenSnapshot `json:"current_golden,omitempty"`
}

// CurrentGoldenSnapshot is the slim current-state of a golden record shown
// on the proposal page's "Current golden record" panel.
type CurrentGoldenSnapshot struct {
	ID         string          `json:"id"`
	Domain     string          `json:"domain"`
	Name       string          `json:"name"`
	Data       json.RawMessage `json:"data"`
	UpdatedAt  string          `json:"updated_at"`
	FieldCount int             `json:"field_count"`
}

// ProposalSummary is the slim row shape used by the queue page. We pull
// the company display name out of the payload via JSONB path so the
// queue can render without parsing the full Payload per row.
type ProposalSummary struct {
	ID           string  `json:"id"`
	TargetDomain string  `json:"target_domain"`
	CompanyName  string  `json:"company_name"`
	Confidence   float64 `json:"confidence"`
	HasConflict  bool    `json:"has_conflict"`
	Status       string  `json:"status"`
	CreatedAt    string  `json:"created_at"`
}

// ListPendingProposals returns up to `limit` pending proposals ordered by
// most recently created. company_name is pulled from
// payload.fields.name.value via JSONB path — returns target_domain if the
// payload has no name field (so the queue row is never blank).
func ListPendingProposals(ctx context.Context, db *sqldb.Database, limit int) ([]ProposalSummary, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	// Contact-only proposals (e.g. from the MCP propose_contact_update tool)
	// have an empty fields object, so payload->'fields'->'name'->>'value'
	// is NULL. Fall back to the linked golden record's name before the
	// domain so the queue shows "Stripe" not "stripe.com".
	rows, err := db.Query(ctx, `
		SELECT
			p.id::text,
			p.target_domain,
			COALESCE(
				NULLIF(p.payload->'fields'->'name'->>'value', ''),
				a.name,
				p.target_domain
			) AS company_name,
			p.confidence,
			p.has_conflict,
			p.status,
			p.created_at
		FROM enrichment_proposals p
		LEFT JOIN accounts_golden a ON a.id = p.account_id
		WHERE p.status = 'PENDING'
		ORDER BY p.created_at DESC
		LIMIT $1`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list pending: %w", err)
	}
	defer rows.Close()

	out := make([]ProposalSummary, 0, limit)
	for rows.Next() {
		var (
			row       ProposalSummary
			createdAt time.Time
		)
		if err := rows.Scan(
			&row.ID,
			&row.TargetDomain,
			&row.CompanyName,
			&row.Confidence,
			&row.HasConflict,
			&row.Status,
			&createdAt,
		); err != nil {
			return nil, fmt.Errorf("scan pending row: %w", err)
		}
		row.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pending rows: %w", err)
	}
	return out, nil
}

// AuditEvent is one row of enrichment_audit shaped for the API.
type AuditEvent struct {
	ID            string          `json:"id"`
	ProposalID    string          `json:"proposal_id,omitempty"`
	AccountID     string          `json:"account_id,omitempty"`
	Action        string          `json:"action"`
	ActorType     string          `json:"actor_type"`
	ActorID       string          `json:"actor_id"`
	PayloadBefore json.RawMessage `json:"payload_before,omitempty"`
	PayloadAfter  json.RawMessage `json:"payload_after,omitempty"`
	Reason        string          `json:"reason,omitempty"`
	CreatedAt     string          `json:"created_at"`
}
