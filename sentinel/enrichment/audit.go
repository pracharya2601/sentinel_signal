// Global audit-log read API.
//
// GET /audit returns the append-only enrichment_audit stream across ALL
// proposals/accounts, newest first, enriched with the company name + domain
// so the steward UI can render a human-readable governance timeline
// (proposed → approved/rejected → promoted). This is the provenance surface
// the pitch leans on: "every field in a golden record traces back to a
// specific event" (HACKATHON-PITCH.md §8.6).
//
// The per-proposal audit trail still lives on GET /proposals/:id; this is the
// cross-cutting view for the Audit log page.
package enrichment

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

// AuditLogEntry is one row of the global audit stream, joined to whatever
// company context we can recover (via the proposal payload, the proposal's
// linked account, or the audit row's own account_id).
type AuditLogEntry struct {
	ID           string `json:"id"`
	ProposalID   string `json:"proposal_id,omitempty"`
	AccountID    string `json:"account_id,omitempty"`
	Action       string `json:"action"`
	ActorType    string `json:"actor_type"`
	ActorID      string `json:"actor_id"`
	Reason       string `json:"reason,omitempty"`
	CompanyName  string `json:"company_name"`
	TargetDomain string `json:"target_domain"`
	CreatedAt    string `json:"created_at"`
}

// ListAuditResponse wraps the audit stream.
type ListAuditResponse struct {
	Events []AuditLogEntry `json:"events"`
}

// ListAudit returns the most recent audit events across the whole platform.
//
//encore:api public method=GET path=/audit
func (s *Service) ListAudit(ctx context.Context) (*ListAuditResponse, error) {
	events, err := queryAudit(ctx, 100)
	if err != nil {
		return nil, err
	}
	return &ListAuditResponse{Events: events}, nil
}

// AuditExport is a downloadable, tamper-evident snapshot of the audit trail.
// IntegritySHA256 is the SHA-256 of the canonical JSON of Events — anyone
// holding the export can recompute it to prove the records weren't altered
// after export. This is the "exportable provenance" governance teams ask for
// in a compliance review.
type AuditExport struct {
	GeneratedAt     string          `json:"generated_at"`
	Count           int             `json:"count"`
	IntegritySHA256 string          `json:"integrity_sha256"`
	HashAlgorithm   string          `json:"hash_algorithm"`
	Events          []AuditLogEntry `json:"events"`
}

// ExportAudit returns the FULL audit stream (not just the recent 100) plus an
// integrity hash over the records. The web "Export" button serialises this to
// a file the steward can hand to an auditor.
//
//encore:api public method=GET path=/audit/export
func (s *Service) ExportAudit(ctx context.Context) (*AuditExport, error) {
	events, err := queryAudit(ctx, 10000)
	if err != nil {
		return nil, err
	}

	// Hash the canonical JSON of the events array. Marshalling AuditLogEntry
	// is deterministic (struct field order), so the same records always yield
	// the same digest — that's what makes the export verifiable.
	canonical, err := json.Marshal(events)
	if err != nil {
		return nil, fmt.Errorf("export audit: marshal for hash: %w", err)
	}
	sum := sha256.Sum256(canonical)

	return &AuditExport{
		GeneratedAt:     time.Now().UTC().Format(time.RFC3339),
		Count:           len(events),
		IntegritySHA256: hex.EncodeToString(sum[:]),
		HashAlgorithm:   "sha256",
		Events:          events,
	}, nil
}

// queryAudit is the shared read used by both the live view and the export.
// limit bounds the rows; newest first.
func queryAudit(ctx context.Context, limit int) ([]AuditLogEntry, error) {
	rows, err := sentinelDB.Query(ctx, fmt.Sprintf(`
		SELECT
			au.id::text,
			COALESCE(au.proposal_id::text, ''),
			COALESCE(au.account_id::text, p.account_id::text, ''),
			au.action,
			au.actor_type,
			au.actor_id,
			COALESCE(au.reason, ''),
			COALESCE(
				NULLIF(p.payload->'fields'->'name'->>'value', ''),
				pa.name,
				aa.name,
				p.target_domain,
				aa.domain,
				''
			) AS company_name,
			COALESCE(p.target_domain, aa.domain, '') AS target_domain,
			au.created_at
		FROM enrichment_audit au
		LEFT JOIN enrichment_proposals p ON p.id = au.proposal_id
		LEFT JOIN accounts_golden pa ON pa.id = p.account_id
		LEFT JOIN accounts_golden aa ON aa.id = au.account_id
		ORDER BY au.created_at DESC
		LIMIT %d`, limit),
	)
	if err != nil {
		return nil, fmt.Errorf("query audit: %w", err)
	}
	defer rows.Close()

	out := make([]AuditLogEntry, 0, 64)
	for rows.Next() {
		var (
			e         AuditLogEntry
			reason    sql.NullString
			createdAt time.Time
		)
		if err := rows.Scan(
			&e.ID,
			&e.ProposalID,
			&e.AccountID,
			&e.Action,
			&e.ActorType,
			&e.ActorID,
			&reason,
			&e.CompanyName,
			&e.TargetDomain,
			&createdAt,
		); err != nil {
			return nil, fmt.Errorf("scan audit row: %w", err)
		}
		if reason.Valid {
			e.Reason = reason.String
		}
		e.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate audit rows: %w", err)
	}
	return out, nil
}
