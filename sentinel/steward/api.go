// HTTP API surface for the steward chat layer.
//
// Two endpoints (Phase A3 + B3):
//   POST /chat/proposals/:id/sessions   — get-or-create a chat session
//   POST /chat/sessions/:id/messages    — send a user message, run agent
//
// Session creation also seeds an opening assistant greeting so the chat
// UI has something to render before the steward types anything.
package steward

import (
	"context"
	"encoding/json"
	"fmt"

	"encore.dev/rlog"

	"github.com/google/uuid"
)

// ProposalContext is the slim summary the chat panel renders alongside
// messages — proposal id, target, confidence, conflict flag. The full
// payload lives on the existing GET /proposals/:id endpoint.
type ProposalContext struct {
	ProposalID   string  `json:"proposal_id"`
	TargetDomain string  `json:"target_domain"`
	CompanyName  string  `json:"company_name"`
	Confidence   float64 `json:"confidence"`
	HasConflict  bool    `json:"has_conflict"`
	Status       string  `json:"status"`
	FieldCount   int     `json:"field_count"`
	ContactCount int     `json:"contact_count"`
}

// SessionResponse is the wire shape for both endpoints — full session
// state plus a slim proposal context for UI rendering.
type SessionResponse struct {
	Session  SessionRecord   `json:"session"`
	Proposal ProposalContext `json:"proposal"`
}

// OpenSession returns the existing chat session for (proposal × steward)
// or creates a new one, seeding an opening assistant message that
// summarises the proposal for the steward.
//
//encore:api public method=POST path=/chat/proposals/:id/sessions
func (s *Service) OpenSession(ctx context.Context, id string) (*SessionResponse, error) {
	proposalUID, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("invalid proposal id %q: %w", id, err)
	}

	proposal, err := loadProposalContext(ctx, proposalUID)
	if err != nil {
		return nil, fmt.Errorf("load proposal context: %w", err)
	}

	sessionID, isNew, err := getOrCreateSession(ctx, sentinelDB, proposalUID, stewardID)
	if err != nil {
		return nil, fmt.Errorf("get-or-create session: %w", err)
	}

	if isNew {
		// Seed the conversation with an opening greeting from the agent.
		// We DON'T call OpenAI for this — it's a templated message so the
		// UI has structure to render immediately on first open.
		greeting := buildOpeningGreeting(proposal)
		if _, err := appendMessage(ctx, sentinelDB, sessionID, ChatMessage{
			Role:    "assistant",
			Content: greeting,
		}); err != nil {
			rlog.Warn("seed opening greeting failed", "err", err.Error())
		}
	}

	rec, err := loadSession(ctx, sentinelDB, sessionID)
	if err != nil {
		return nil, fmt.Errorf("load session: %w", err)
	}
	return &SessionResponse{Session: *rec, Proposal: *proposal}, nil
}

// loadProposalContext fetches the slim proposal context directly from the
// shared sentinel DB. Cross-service call to enrichment.GetProposal would
// also work, but a single SELECT is cheaper and avoids the round-trip.
func loadProposalContext(ctx context.Context, proposalID uuid.UUID) (*ProposalContext, error) {
	var (
		pc           ProposalContext
		payloadStr   string
		companyName  string
		targetDomain string
	)
	err := sentinelDB.QueryRow(ctx, `
		SELECT
			id::text,
			target_domain,
			COALESCE(NULLIF(payload->'fields'->'name'->>'value', ''), target_domain) AS company_name,
			confidence,
			has_conflict,
			status,
			payload::text
		FROM enrichment_proposals
		WHERE id = $1`,
		proposalID,
	).Scan(
		&pc.ProposalID,
		&targetDomain,
		&companyName,
		&pc.Confidence,
		&pc.HasConflict,
		&pc.Status,
		&payloadStr,
	)
	if err != nil {
		return nil, fmt.Errorf("load proposal %s: %w", proposalID, err)
	}
	pc.TargetDomain = targetDomain
	pc.CompanyName = companyName

	// Tiny payload peek for field/contact counts. Parse the bare structure
	// — we don't need the full type set here.
	var peek struct {
		Fields   map[string]json.RawMessage `json:"fields"`
		Contacts []json.RawMessage          `json:"contacts"`
	}
	if err := json.Unmarshal([]byte(payloadStr), &peek); err == nil {
		pc.FieldCount = len(peek.Fields)
		pc.ContactCount = len(peek.Contacts)
	}
	return &pc, nil
}

// buildOpeningGreeting composes the seeded assistant message that
// renders on first chat open. Calibrated to feel like the agent already
// read the proposal — no LLM call needed.
func buildOpeningGreeting(p *ProposalContext) string {
	conflictNote := ""
	if p.HasConflict {
		conflictNote = " I noticed at least one field with conflicting sources — worth resolving before you commit."
	}
	return fmt.Sprintf(
		"I've loaded the proposal for %s (%s). It carries %d fields and %d contacts at confidence %.2f.%s\n\nTell me what you want to do — I can walk through the fields, accept or reject specific values, resolve conflicts, or apply the whole thing. You can also just ask me \"why is X confident?\" and I'll explain.",
		p.CompanyName, p.TargetDomain, p.FieldCount, p.ContactCount, p.Confidence, conflictNote,
	)
}

// SendMessageRequest is the body for POST /chat/sessions/:id/messages.
type SendMessageRequest struct {
	Text string `json:"text"`
}

// SendMessage appends the steward's user message to the session, runs the
// chat agent (which may call tools that mutate staged_decisions or commit
// via enrichment.ApproveProposal), and returns the new session state.
//
//encore:api public method=POST path=/chat/sessions/:id/messages
func (s *Service) SendMessage(ctx context.Context, id string, req *SendMessageRequest) (*SessionResponse, error) {
	if req == nil || req.Text == "" {
		return nil, fmt.Errorf("text is required")
	}
	sessionUID, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("invalid session id %q: %w", id, err)
	}

	// Load the current session so we have proposal_id + history.
	current, err := loadSession(ctx, sentinelDB, sessionUID)
	if err != nil {
		return nil, fmt.Errorf("load session: %w", err)
	}
	proposalUID, err := uuid.Parse(current.ProposalID)
	if err != nil {
		return nil, fmt.Errorf("parse proposal id: %w", err)
	}
	proposal, err := loadProposalContext(ctx, proposalUID)
	if err != nil {
		return nil, fmt.Errorf("load proposal context: %w", err)
	}

	// Append the user message before invoking the agent so audit captures
	// what the steward said even if the LLM call fails downstream.
	if _, err := appendMessage(ctx, sentinelDB, sessionUID, ChatMessage{
		Role:    "user",
		Content: req.Text,
	}); err != nil {
		return nil, fmt.Errorf("append user message: %w", err)
	}

	// Run the agent (Phase B1 wiring — not yet implemented).
	if err := s.chat.RunTurn(ctx, sentinelDB, sessionUID, current.StewardID, proposalUID); err != nil {
		// Persist the failure as a tool-style error message so the steward
		// can see what went wrong without us rolling back the user message.
		_, _ = appendMessage(ctx, sentinelDB, sessionUID, ChatMessage{
			Role:    "assistant",
			Content: fmt.Sprintf("Sorry — I hit an error: %s", err.Error()),
		})
	}

	rec, err := loadSession(ctx, sentinelDB, sessionUID)
	if err != nil {
		return nil, fmt.Errorf("reload session: %w", err)
	}
	return &SessionResponse{Session: *rec, Proposal: *proposal}, nil
}
