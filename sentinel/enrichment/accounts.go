// Golden-record read API + contact-proposal write API.
//
// GET /accounts/:id is used by:
//   - The MCP `get_account` tool (Claude Desktop reads from the platform)
//   - The web detail view (current-golden side of the diff — Saturday item)
//
// POST /accounts/:id/contact-proposal is the human-stewarded MCP write
// path: agents PROPOSE a contact, stewards approve. Per §1.3 every fact
// has provenance — including ones coming in over MCP.
package enrichment

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"encore.dev/rlog"

	"github.com/google/uuid"
)

// AccountRecord is the wire shape for GET /accounts/:id. Mirrors the
// accounts_golden row plus its linked contacts and recent audit events.
type AccountRecord struct {
	ID          string          `json:"id"`
	Domain      string          `json:"domain"`
	Name        string          `json:"name"`
	Data        json.RawMessage `json:"data"`
	CreatedAt   string          `json:"created_at"`
	UpdatedAt   string          `json:"updated_at"`
	Contacts    []ContactRecord `json:"contacts"`
	AuditEvents []AuditEvent    `json:"audit_events"`
}

// ContactRecord is one row from contacts_golden, surfaced to API clients.
type ContactRecord struct {
	ID        string          `json:"id"`
	AccountID string          `json:"account_id"`
	Name      string          `json:"name"`
	Title     string          `json:"title,omitempty"`
	LinkedIn  string          `json:"linkedin,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
	CreatedAt string          `json:"created_at"`
}

// AccountSummary is the slim row shape for the golden-records list page.
// field_count is the number of top-level keys in the data JSONB; contact_count
// is the joined contacts_golden count.
type AccountSummary struct {
	ID           string `json:"id"`
	Domain       string `json:"domain"`
	Name         string `json:"name"`
	FieldCount   int    `json:"field_count"`
	ContactCount int    `json:"contact_count"`
	UpdatedAt    string `json:"updated_at"`
}

// ListAccountsResponse wraps the account list so filters/pagination have a
// home later without breaking the client.
type ListAccountsResponse struct {
	Accounts []AccountSummary `json:"accounts"`
}

// ListAccounts returns promoted golden records, most-recently-updated first.
// Powers the "Accounts" browse page — the clean system-of-record half of the
// proposal → approve → golden loop.
//
//encore:api public method=GET path=/accounts
func (s *Service) ListAccounts(ctx context.Context) (*ListAccountsResponse, error) {
	rows, err := sentinelDB.Query(ctx, `
		SELECT
			a.id::text,
			a.domain,
			a.name,
			COALESCE((SELECT count(*) FROM jsonb_object_keys(a.data)), 0) AS field_count,
			(SELECT count(*) FROM contacts_golden c WHERE c.account_id = a.id) AS contact_count,
			a.updated_at
		FROM accounts_golden a
		ORDER BY a.updated_at DESC
		LIMIT 200`,
	)
	if err != nil {
		return nil, fmt.Errorf("list accounts: %w", err)
	}
	defer rows.Close()

	out := make([]AccountSummary, 0, 32)
	for rows.Next() {
		var (
			a         AccountSummary
			updatedAt time.Time
		)
		if err := rows.Scan(&a.ID, &a.Domain, &a.Name, &a.FieldCount, &a.ContactCount, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan account row: %w", err)
		}
		a.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate account rows: %w", err)
	}
	return &ListAccountsResponse{Accounts: out}, nil
}

// GetAccount returns a golden account record by UUID, with its contacts
// joined in. Used by both the MCP `get_account` tool and the web detail
// page's current-golden lookup.
//
//encore:api public method=GET path=/accounts/:id
func (s *Service) GetAccount(ctx context.Context, id string) (*AccountRecord, error) {
	if id == "" {
		return nil, fmt.Errorf("id is required")
	}
	uid, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("invalid account id %q: %w", id, err)
	}

	var (
		rec       AccountRecord
		dataStr   string
		title     sql.NullString
		linkedin  sql.NullString
		createdAt time.Time
		updatedAt time.Time
	)
	err = sentinelDB.QueryRow(ctx, `
		SELECT id::text, domain, name, data::text, created_at, updated_at
		FROM accounts_golden
		WHERE id = $1`,
		uid,
	).Scan(
		&rec.ID,
		&rec.Domain,
		&rec.Name,
		&dataStr,
		&createdAt,
		&updatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("load account %s: %w", id, err)
	}
	rec.Data = json.RawMessage(dataStr)
	rec.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	rec.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)

	rows, err := sentinelDB.Query(ctx, `
		SELECT id::text, account_id::text, name, title, linkedin, data::text, created_at
		FROM contacts_golden
		WHERE account_id = $1
		ORDER BY created_at ASC`,
		uid,
	)
	if err != nil {
		return nil, fmt.Errorf("load contacts for %s: %w", id, err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			c          ContactRecord
			cDataStr   string
			cCreatedAt time.Time
		)
		if err := rows.Scan(&c.ID, &c.AccountID, &c.Name, &title, &linkedin, &cDataStr, &cCreatedAt); err != nil {
			return nil, fmt.Errorf("scan contact row: %w", err)
		}
		if title.Valid {
			c.Title = title.String
		}
		if linkedin.Valid {
			c.LinkedIn = linkedin.String
		}
		c.Data = json.RawMessage(cDataStr)
		c.CreatedAt = cCreatedAt.UTC().Format(time.RFC3339)
		rec.Contacts = append(rec.Contacts, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate contacts: %w", err)
	}

	// Audit events tied to this account (last 20 in reverse chronological).
	// payload_before / payload_after power the field-level merge diff on the
	// golden-record page — the "how the system of record reconciles" view.
	// Both are NULL on first-sighting promotions; COALESCE keeps Scan simple
	// and the empty string maps back to a nil RawMessage (omitempty on wire).
	auditRows, err := sentinelDB.Query(ctx, `
		SELECT id::text, COALESCE(proposal_id::text, ''), action, actor_type, actor_id,
		       COALESCE(payload_before::text, ''), COALESCE(payload_after::text, ''),
		       COALESCE(reason, ''), created_at
		FROM enrichment_audit
		WHERE account_id = $1
		ORDER BY created_at DESC
		LIMIT 20`,
		uid,
	)
	if err != nil {
		return nil, fmt.Errorf("load audit for account %s: %w", id, err)
	}
	defer auditRows.Close()
	for auditRows.Next() {
		var (
			ev        AuditEvent
			before    string
			after     string
			createdAt time.Time
		)
		if err := auditRows.Scan(
			&ev.ID, &ev.ProposalID, &ev.Action, &ev.ActorType, &ev.ActorID,
			&before, &after, &ev.Reason, &createdAt,
		); err != nil {
			return nil, fmt.Errorf("scan audit row: %w", err)
		}
		if before != "" {
			ev.PayloadBefore = json.RawMessage(before)
		}
		if after != "" {
			ev.PayloadAfter = json.RawMessage(after)
		}
		ev.AccountID = rec.ID
		ev.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		rec.AuditEvents = append(rec.AuditEvents, ev)
	}
	return &rec, nil
}

// ProposeContactRequest is the POST body for the contact-proposal endpoint.
// The caller (typically the MCP server on behalf of Claude) supplies the
// minimal contact fields; we wrap them in a Payload and write a proposal
// row so the steward can review before promotion.
type ProposeContactRequest struct {
	Name     string `json:"name"`
	Title    string `json:"title,omitempty"`
	LinkedIn string `json:"linkedin,omitempty"`
	// SourceURL is where the agent found this contact. Required to satisfy
	// the §1.3 "every fact has provenance" rule — even MCP writes.
	SourceURL string `json:"source_url"`
	// AgentID identifies the proposing actor (e.g. "claude-desktop-mcp").
	// Used as created_by_agent on the proposal row.
	AgentID string `json:"agent_id,omitempty"`
}

// ProposeContactResponse is the durable handle the MCP caller follows up on.
type ProposeContactResponse struct {
	ProposalID   string `json:"proposal_id"`
	AccountID    string `json:"account_id"`
	TargetDomain string `json:"target_domain"`
	Status       string `json:"status"`
}

// ProposeContact creates a contact-only enrichment proposal attached to an
// existing account. Status is PENDING; the contact is NOT inserted into
// contacts_golden until a steward approves the proposal (same lifecycle
// as account proposals — see SYSTEM-DESIGN.md §6.2).
//
//encore:api public method=POST path=/accounts/:id/contact-proposal
func (s *Service) ProposeContact(
	ctx context.Context,
	id string,
	req *ProposeContactRequest,
) (*ProposeContactResponse, error) {
	if req == nil || req.Name == "" {
		return nil, fmt.Errorf("name is required")
	}
	if req.SourceURL == "" {
		return nil, fmt.Errorf("source_url is required (every fact has provenance)")
	}
	accountUID, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("invalid account id %q: %w", id, err)
	}

	// Look up the account to confirm it exists and grab its domain (needed
	// on the proposal row so the queue page can show it consistently).
	var domain string
	if err := sentinelDB.QueryRow(ctx, `
		SELECT domain FROM accounts_golden WHERE id = $1`,
		accountUID,
	).Scan(&domain); err != nil {
		return nil, fmt.Errorf("load account %s: %w", id, err)
	}

	// Build a contact-only Payload. No fields — the proposal is purely
	// adding a person to the account.
	agentID := req.AgentID
	if agentID == "" {
		agentID = "mcp-client"
	}
	payload := &Payload{
		SchemaVersion: "1.0",
		EntityType:    "account",
		TargetDomain:  domain,
		Fields:        map[string]FieldValue{},
		Contacts: []ContactProposal{{
			Name:     req.Name,
			Title:    req.Title,
			LinkedIn: req.LinkedIn,
			Sources: []Source{{
				Provider:  "mcp_client",
				URL:       req.SourceURL,
				ScrapedAt: time.Now().UTC(),
			}},
			AIConfidence: 0.7,
		}},
		AgentNotes: fmt.Sprintf("Contact proposed via MCP by %s.", agentID),
	}

	// Score the (empty-field) payload so the proposal row has a confidence.
	// Contacts aren't scored into the proposal confidence (see scorer.go),
	// so a contact-only proposal scores 0 overall — that's fine; the
	// steward UI shows the conflict/contact section regardless.
	overall, perField := ScorePayload(payload)
	proposalID, err := Persist(ctx, sentinelDB, payload, overall, perField, agentID)
	if err != nil {
		return nil, fmt.Errorf("persist contact proposal: %w", err)
	}

	// Link the proposal to the account immediately. (Normal proposals
	// link on approval; contact-only proposals already know the account
	// since the MCP caller supplied it.)
	if _, err := sentinelDB.Exec(ctx, `
		UPDATE enrichment_proposals
		SET account_id = $1
		WHERE id = $2`,
		accountUID, proposalID,
	); err != nil {
		// Non-fatal — the proposal is queryable without the link, but log.
		rlog.Warn("link contact proposal to account failed",
			"err", err.Error(),
			"proposal_id", proposalID.String(),
			"account_id", accountUID.String(),
		)
	}

	return &ProposeContactResponse{
		ProposalID:   proposalID.String(),
		AccountID:    accountUID.String(),
		TargetDomain: domain,
		Status:       "PENDING",
	}, nil
}
