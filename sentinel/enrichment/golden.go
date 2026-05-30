// Closed loop: proposal approval/rejection + golden record promotion.
//
// approveProposalTx runs the §6.2 lifecycle in a single Postgres tx:
//   1. SELECT FOR UPDATE the proposal (rejects double-approval races)
//   2. Upsert accounts_golden — insert new on first sighting of a domain,
//      else merge the proposed fields into the existing JSONB blob
//   3. Insert each payload contact into contacts_golden
//   4. UPDATE proposal status='APPROVED' + reviewed_by/at + account_id
//   5. INSERT 'approved' (actor=human) and 'promoted' (actor=system) audit rows
//
// rejectProposalTx is the simpler sibling: flip status, write one audit row.
//
// Neither function emits Slack — that's the API handler's job (see
// enrichment.go::Service.ApproveProposal), so a failed Slack notification
// can't roll back the database commit.
package enrichment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"encore.dev/rlog"
	"encore.dev/storage/sqldb"

	"github.com/google/uuid"
)

// ApproveResult is what approveProposalTx hands back to the API layer.
// Carries the inputs the Slack message and response need without forcing
// the caller to re-fetch the proposal.
type ApproveResult struct {
	ProposalID       uuid.UUID
	AccountID        uuid.UUID
	CompanyName      string
	TargetDomain     string
	Confidence       float64
	FieldsApplied    int
	FieldsRejected   int
	ContactsPromoted int
	WasNewAccount    bool
}

// Decisions is the selective accept/reject set the steward (or chat agent)
// applies to a proposal. All fields are optional:
//   - Empty AcceptedFields + empty RejectedFields → accept all (legacy
//     button-click path).
//   - Non-empty AcceptedFields → only listed fields land in golden.
//   - RejectedFields wins over AcceptedFields if a name appears in both
//     (defensive — reject is always honoured).
//   - ConflictResolutions[name]=idx selects the alternative-index value
//     when a field has conflict.alternatives.
//   - AcceptedContacts / RejectedContacts: same logic but by index.
type Decisions struct {
	AcceptedFields      []string            `json:"accepted_fields,omitempty"`
	RejectedFields      []RejectedField     `json:"rejected_fields,omitempty"`
	ConflictResolutions map[string]int      `json:"conflict_resolutions,omitempty"`
	AcceptedContacts    []int               `json:"accepted_contacts,omitempty"`
	RejectedContacts    []RejectedContact   `json:"rejected_contacts,omitempty"`
	StewardReason       string              `json:"steward_reason,omitempty"`
}

// RejectedField pairs a field name with the steward's optional reason.
type RejectedField struct {
	Name   string `json:"name"`
	Reason string `json:"reason,omitempty"`
}

// RejectedContact pairs a contact index with the steward's optional reason.
type RejectedContact struct {
	Index  int    `json:"index"`
	Reason string `json:"reason,omitempty"`
}

// IsEmpty returns true when the steward made no selective decisions —
// indicates the legacy "accept all" path.
func (d *Decisions) IsEmpty() bool {
	if d == nil {
		return true
	}
	return len(d.AcceptedFields) == 0 &&
		len(d.RejectedFields) == 0 &&
		len(d.ConflictResolutions) == 0 &&
		len(d.AcceptedContacts) == 0 &&
		len(d.RejectedContacts) == 0
}

// approveProposalTx runs the §6.2 closed loop in a single transaction.
//
// `decisions` is optional — when empty (Decisions{} or nil-valued), all
// proposed fields and contacts land in golden (legacy button-click path).
// When populated, selective acceptance / rejection / conflict resolution
// applies.
//
// Returns an error if the proposal is missing or already reviewed (status
// != PENDING) — the steward UI is responsible for reflecting that state
// back to the user (the demo path is always PENDING → APPROVED).
func approveProposalTx(
	ctx context.Context,
	db *sqldb.Database,
	proposalID uuid.UUID,
	stewardID string,
	decisions Decisions,
) (result *ApproveResult, err error) {
	if db == nil {
		return nil, fmt.Errorf("approve: db is nil")
	}
	if stewardID == "" {
		return nil, fmt.Errorf("approve: stewardID is required")
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("approve: begin tx: %w", err)
	}
	defer func() {
		if err != nil {
			if rbErr := tx.Rollback(); rbErr != nil {
				rlog.Warn("approve: rollback failed", "err", rbErr.Error())
			}
		}
	}()

	// 1. Lock the proposal row. FOR UPDATE blocks any concurrent approve
	//    or reject on the same proposal; the second caller will see the
	//    flipped status after the first commits.
	var (
		payloadStr   string
		status       string
		confidence   float64
		targetDomain string
	)
	if err = tx.QueryRow(ctx, `
		SELECT payload::text, status, confidence, target_domain
		FROM enrichment_proposals
		WHERE id = $1
		FOR UPDATE`,
		proposalID,
	).Scan(&payloadStr, &status, &confidence, &targetDomain); err != nil {
		return nil, fmt.Errorf("approve: load proposal %s: %w", proposalID, err)
	}
	if status != "PENDING" {
		return nil, fmt.Errorf("approve: proposal %s already reviewed (status=%s)", proposalID, status)
	}

	// 2. Parse payload. Required — we can't promote what we can't read.
	var payload Payload
	if err = json.Unmarshal([]byte(payloadStr), &payload); err != nil {
		return nil, fmt.Errorf("approve: parse payload: %w", err)
	}

	companyName := extractCompanyName(&payload, targetDomain)

	// Apply selective decisions to the payload BEFORE flattening:
	//   - drop rejected fields entirely
	//   - swap in conflict-alternative values where the steward chose one
	//   - when AcceptedFields is set, only keep listed fields
	filteredPayload, fieldsApplied, fieldsRejected := filterPayloadByDecisions(&payload, &decisions)
	newGoldenData := flattenFieldsForGolden(filteredPayload)

	// 3. Upsert accounts_golden. Existing row → merge JSONB (new wins
	//    per-key); no row → insert.
	var (
		accountID     uuid.UUID
		wasNew        bool
		oldDataJSON   []byte
		oldDataExists bool
	)
	var existingID uuid.UUID
	var existingDataStr string
	lookupErr := tx.QueryRow(ctx, `
		SELECT id, data::text
		FROM accounts_golden
		WHERE domain = $1`,
		targetDomain,
	).Scan(&existingID, &existingDataStr)
	// Encore wraps the underlying pgx error inside transactions, so direct
	// equality (== sqldb.ErrNoRows) misses. errors.Is unwraps correctly.
	switch {
	case lookupErr == nil:
		oldDataExists = true
		oldDataJSON = []byte(existingDataStr)

		merged, mergeErr := mergeGoldenData(oldDataJSON, newGoldenData)
		if mergeErr != nil {
			err = fmt.Errorf("approve: merge golden data: %w", mergeErr)
			return nil, err
		}
		if _, err = tx.Exec(ctx, `
			UPDATE accounts_golden
			SET name = $1, data = $2::jsonb, updated_at = now()
			WHERE id = $3`,
			companyName, string(merged), existingID,
		); err != nil {
			return nil, fmt.Errorf("approve: update golden: %w", err)
		}
		accountID = existingID
	case errors.Is(lookupErr, sqldb.ErrNoRows):
		newDataBytes, marshalErr := json.Marshal(newGoldenData)
		if marshalErr != nil {
			err = fmt.Errorf("approve: marshal new golden data: %w", marshalErr)
			return nil, err
		}
		if err = tx.QueryRow(ctx, `
			INSERT INTO accounts_golden (domain, name, data)
			VALUES ($1, $2, $3::jsonb)
			RETURNING id`,
			targetDomain, companyName, string(newDataBytes),
		).Scan(&accountID); err != nil {
			return nil, fmt.Errorf("approve: insert golden: %w", err)
		}
		wasNew = true
	default:
		err = fmt.Errorf("approve: lookup golden by domain: %w", lookupErr)
		return nil, err
	}

	// 4. Insert contacts subject to per-contact decisions. Same accept-all
	//    semantics when decisions are empty.
	contactsPromoted := 0
	for i, c := range payload.Contacts {
		if !contactIsAccepted(i, &decisions) {
			continue
		}
		contactDataBytes, cMarshalErr := json.Marshal(c)
		if cMarshalErr != nil {
			rlog.Warn("approve: skip contact, marshal failed", "name", c.Name, "err", cMarshalErr.Error())
			continue
		}
		if _, err = tx.Exec(ctx, `
			INSERT INTO contacts_golden (account_id, name, title, linkedin, data)
			VALUES ($1, $2, $3, NULLIF($4, ''), $5::jsonb)`,
			accountID, c.Name, c.Title, c.LinkedIn, string(contactDataBytes),
		); err != nil {
			return nil, fmt.Errorf("approve: insert contact %q: %w", c.Name, err)
		}
		contactsPromoted++
	}

	// 5. Flip proposal status.
	if _, err = tx.Exec(ctx, `
		UPDATE enrichment_proposals
		SET status = 'APPROVED',
		    reviewed_by = $1,
		    reviewed_at = now(),
		    account_id = $2
		WHERE id = $3`,
		stewardID, accountID, proposalID,
	); err != nil {
		return nil, fmt.Errorf("approve: update proposal: %w", err)
	}

	// 6. Audit: 'approved' (human action) + 'promoted' (system effect).
	//    payload_after on 'approved' is the proposal JSON. The reason field
	//    carries the steward's free-text rationale + a count summary.
	auditReason := buildApprovalReason(&decisions, fieldsApplied, fieldsRejected)
	if _, err = tx.Exec(ctx, `
		INSERT INTO enrichment_audit (
			proposal_id, account_id, action, actor_type, actor_id, payload_after, reason
		)
		VALUES ($1, $2, 'approved', 'human', $3, $4::jsonb, NULLIF($5, ''))`,
		proposalID, accountID, stewardID, payloadStr, auditReason,
	); err != nil {
		return nil, fmt.Errorf("approve: insert approved audit: %w", err)
	}

	// payload_before is the old golden data (NULL on first-sighting),
	// payload_after is the freshly-stored golden data.
	newGoldenJSON, err := json.Marshal(newGoldenData)
	if err != nil {
		return nil, fmt.Errorf("approve: marshal promoted payload_after: %w", err)
	}
	if oldDataExists {
		if _, err = tx.Exec(ctx, `
			INSERT INTO enrichment_audit (
				proposal_id, account_id, action, actor_type, actor_id,
				payload_before, payload_after
			)
			VALUES ($1, $2, 'promoted', 'system', 'sentinel', $3::jsonb, $4::jsonb)`,
			proposalID, accountID, string(oldDataJSON), string(newGoldenJSON),
		); err != nil {
			return nil, fmt.Errorf("approve: insert promoted audit: %w", err)
		}
	} else {
		if _, err = tx.Exec(ctx, `
			INSERT INTO enrichment_audit (
				proposal_id, account_id, action, actor_type, actor_id,
				payload_after
			)
			VALUES ($1, $2, 'promoted', 'system', 'sentinel', $3::jsonb)`,
			proposalID, accountID, string(newGoldenJSON),
		); err != nil {
			return nil, fmt.Errorf("approve: insert promoted audit (new): %w", err)
		}
	}

	// Real-time signals: when this approval MERGED into an existing record,
	// diff the proposed values against the old golden data and record a signal
	// for every field that actually changed. Same transaction as the merge, so
	// a signal can't exist without its change (and vice-versa). First-sighting
	// inserts (no oldData) produce no signals — nothing drifted.
	if oldDataExists {
		var oldData map[string]json.RawMessage
		if uErr := json.Unmarshal(oldDataJSON, &oldData); uErr != nil {
			err = fmt.Errorf("approve: parse old golden for signals: %w", uErr)
			return nil, err
		}
		if sErr := recordSignalsInTx(ctx, tx, accountID, targetDomain, proposalID, oldData, newGoldenData); sErr != nil {
			err = fmt.Errorf("approve: record signals: %w", sErr)
			return nil, err
		}
	}

	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("approve: commit: %w", err)
	}

	rlog.Info("proposal approved",
		"proposal_id", proposalID.String(),
		"account_id", accountID.String(),
		"target_domain", targetDomain,
		"company_name", companyName,
		"confidence", confidence,
		"steward", stewardID,
		"contacts_promoted", contactsPromoted,
		"was_new_account", wasNew,
	)

	return &ApproveResult{
		ProposalID:       proposalID,
		AccountID:        accountID,
		CompanyName:      companyName,
		TargetDomain:     targetDomain,
		Confidence:       confidence,
		FieldsApplied:    fieldsApplied,
		FieldsRejected:   fieldsRejected,
		ContactsPromoted: contactsPromoted,
		WasNewAccount:    wasNew,
	}, nil
}

// filterPayloadByDecisions returns a derived payload that reflects the
// steward's selective accept/reject + conflict picks.
//
// Returned counts: fieldsApplied is how many fields will land in golden;
// fieldsRejected is how many were explicitly rejected (i.e. present in
// the payload but excluded from the merge).
func filterPayloadByDecisions(p *Payload, d *Decisions) (filtered *Payload, fieldsApplied, fieldsRejected int) {
	out := &Payload{
		SchemaVersion: p.SchemaVersion,
		EntityType:    p.EntityType,
		TargetDomain:  p.TargetDomain,
		Fields:        make(map[string]FieldValue, len(p.Fields)),
		Contacts:      p.Contacts,
		AgentNotes:    p.AgentNotes,
	}

	// Build allow/deny sets from decisions.
	rejectedNames := make(map[string]struct{}, len(d.RejectedFields))
	for _, rf := range d.RejectedFields {
		rejectedNames[rf.Name] = struct{}{}
	}
	var allowedNames map[string]struct{}
	if len(d.AcceptedFields) > 0 {
		allowedNames = make(map[string]struct{}, len(d.AcceptedFields))
		for _, n := range d.AcceptedFields {
			allowedNames[n] = struct{}{}
		}
	}

	for name, field := range p.Fields {
		if _, rejected := rejectedNames[name]; rejected {
			fieldsRejected++
			continue
		}
		if allowedNames != nil {
			if _, ok := allowedNames[name]; !ok {
				// Field not on the accepted list — treat as withheld
				// (not rejected, just not included this round). Don't
				// count as rejected; the steward may approve in a
				// future re-enrichment.
				continue
			}
		}

		// Conflict resolution: swap value with the chosen alternative.
		if altIdx, ok := d.ConflictResolutions[name]; ok &&
			field.Conflict != nil && altIdx >= 0 && altIdx < len(field.Conflict.Alternatives) {
			alt := field.Conflict.Alternatives[altIdx]
			field.Value = alt.Value
			field.Sources = alt.Sources
			// Drop the conflict marker on accepted resolution — the chosen
			// value IS the golden value now.
			field.Conflict = nil
		}

		out.Fields[name] = field
		fieldsApplied++
	}
	return out, fieldsApplied, fieldsRejected
}

// contactIsAccepted reports whether contact index i should land in golden
// given the steward's decisions. Empty decisions = accept all.
func contactIsAccepted(i int, d *Decisions) bool {
	for _, rc := range d.RejectedContacts {
		if rc.Index == i {
			return false
		}
	}
	if len(d.AcceptedContacts) == 0 {
		return true // default: accept all
	}
	for _, ai := range d.AcceptedContacts {
		if ai == i {
			return true
		}
	}
	return false
}

// buildApprovalReason composes the audit `reason` text. Keeps the
// steward's free-text first (the human story), then a one-line count
// summary so audit queries surface the shape at a glance.
func buildApprovalReason(d *Decisions, applied, rejected int) string {
	summary := fmt.Sprintf("applied=%d rejected=%d", applied, rejected)
	if d == nil || d.StewardReason == "" {
		return summary
	}
	return d.StewardReason + " | " + summary
}

// rejectProposalTx flips the proposal to REJECTED and writes one audit row.
// reason is optional (empty string allowed) — when present, the steward's
// free-text rationale lands on both the proposal row and the audit event.
func rejectProposalTx(
	ctx context.Context,
	db *sqldb.Database,
	proposalID uuid.UUID,
	stewardID string,
	reason string,
) error {
	if db == nil {
		return fmt.Errorf("reject: db is nil")
	}
	if stewardID == "" {
		return fmt.Errorf("reject: stewardID is required")
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("reject: begin tx: %w", err)
	}
	defer func() {
		if err != nil {
			if rbErr := tx.Rollback(); rbErr != nil {
				rlog.Warn("reject: rollback failed", "err", rbErr.Error())
			}
		}
	}()

	var status string
	if err = tx.QueryRow(ctx, `
		SELECT status FROM enrichment_proposals
		WHERE id = $1
		FOR UPDATE`,
		proposalID,
	).Scan(&status); err != nil {
		return fmt.Errorf("reject: load proposal %s: %w", proposalID, err)
	}
	if status != "PENDING" {
		return fmt.Errorf("reject: proposal %s already reviewed (status=%s)", proposalID, status)
	}

	if _, err = tx.Exec(ctx, `
		UPDATE enrichment_proposals
		SET status = 'REJECTED',
		    reviewed_by = $1,
		    reviewed_at = now(),
		    rejection_reason = NULLIF($2, '')
		WHERE id = $3`,
		stewardID, reason, proposalID,
	); err != nil {
		return fmt.Errorf("reject: update proposal: %w", err)
	}

	if _, err = tx.Exec(ctx, `
		INSERT INTO enrichment_audit (
			proposal_id, account_id, action, actor_type, actor_id, reason
		)
		VALUES ($1, NULL, 'rejected', 'human', $2, NULLIF($3, ''))`,
		proposalID, stewardID, reason,
	); err != nil {
		return fmt.Errorf("reject: insert audit: %w", err)
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("reject: commit: %w", err)
	}

	rlog.Info("proposal rejected", "proposal_id", proposalID.String(), "steward", stewardID)
	return nil
}

// extractCompanyName pulls fields.name.value out of the payload, falling
// back to the target domain so accounts_golden.name is never empty.
// payload.fields.name.value is json.RawMessage (could be a JSON-quoted
// string like `"Stripe"`); unmarshal it as a string first.
func extractCompanyName(p *Payload, fallback string) string {
	if p == nil {
		return fallback
	}
	nameField, ok := p.Fields["name"]
	if !ok || len(nameField.Value) == 0 {
		return fallback
	}
	var s string
	if err := json.Unmarshal(nameField.Value, &s); err != nil {
		return fallback
	}
	if s == "" {
		return fallback
	}
	return s
}

// flattenFieldsForGolden turns Payload.Fields into the {field_name: value}
// shape stored in accounts_golden.data. Provenance lives in audit; the
// golden row carries clean values for direct query.
func flattenFieldsForGolden(p *Payload) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(p.Fields))
	for name, field := range p.Fields {
		if len(field.Value) == 0 {
			continue
		}
		out[name] = field.Value
	}
	return out
}

// mergeGoldenData merges new fields into the existing golden data JSONB.
// New values overwrite same-key old values; keys absent from new are
// preserved. We round-trip through Go (rather than JSONB || in SQL) so the
// merge logic is testable and we can add field-level promotion rules later.
//
// Returns the merged JSON bytes ready for write-back.
func mergeGoldenData(oldJSON []byte, new map[string]json.RawMessage) ([]byte, error) {
	merged := map[string]json.RawMessage{}
	if len(oldJSON) > 0 {
		if err := json.Unmarshal(oldJSON, &merged); err != nil {
			return nil, fmt.Errorf("unmarshal old golden data: %w", err)
		}
	}
	for k, v := range new {
		merged[k] = v
	}
	return json.Marshal(merged)
}

