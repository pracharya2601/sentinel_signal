// Service enrichment owns Sentinel's Bright Data integration and the
// agent-driven enrichment loop.
//
// The Bright Data client lives here (see brightdata.go). All outbound
// Bright Data calls flow through a Postgres-backed cache keyed on
// (source, target) — see SYSTEM-DESIGN.md §4.1 and §8.1.
//
// The sentinel database is owned by package core (sqldb.NewDatabase("sentinel")).
// This service references it via sqldb.Named("sentinel"); it must NOT
// redefine it.
package enrichment

import (
	"context"
	"fmt"
	"time"

	"encore.dev/rlog"
	"encore.dev/storage/sqldb"

	"github.com/google/uuid"

	"encore.app/aiprovider"
)

// secrets are the integration credentials this service needs, configured via:
//
//	encore secret set --type local BrightDataAPIKey
//	encore secret set --type local BrightDataUnlockerZone
//	encore secret set --type local BrightDataSerpZone
//	encore secret set --type local OpenAIAPIKey
//	encore secret set --type local SlackWebhookURL
//
// SlackWebhookURL is OPTIONAL — if unset, approval notifications no-op
// and local dev still works. See SYSTEM-DESIGN.md §8.6.
//
// Inference routing (see aiprovider): AIMLAPIKey + LLMModel + LLMRouterModel
// are OPTIONAL. When AIMLAPIKey is set, all enrichment LLM calls route through
// the AI/ML API OpenAI-compatible gateway; otherwise they fall back to
// OpenAIAPIKey direct. LLMModel overrides the frontier synthesis model;
// LLMRouterModel sets a cheaper model for the loop's tool-routing turns (the
// two-tier split — unset means single-tier, no extra cost).
var secrets struct {
	BrightDataAPIKey       string
	BrightDataUnlockerZone string
	BrightDataSerpZone     string
	OpenAIAPIKey           string
	AIMLAPIKey             string
	LLMModel               string
	LLMRouterModel         string
	LLMEmbedModel          string
	SlackWebhookURL        string
	// Memory layer (optional). MemoryProvider selects the recall backend —
	// "sentinel" (default, Postgres golden record) or "cognee". Cognee creds
	// are only needed when MemoryProvider=cognee. See sentinel-memory skill.
	MemoryProvider string
	CogneeAPIURL   string
	CogneeAPIKey   string
}

// sentinelDB is a reference to the shared sentinel database owned by
// package core. We do NOT redefine the database here — sqldb.Named looks
// up the database that another service has already declared.
var sentinelDB = sqldb.Named("sentinel")

// Service is the enrichment service struct.
//
//encore:service
type Service struct {
	bd       *BrightDataClient
	llm      *LLMClient
	memory   Memory
	embedder *Embedder
}

// initService is automatically called by Encore on startup.
func initService() (*Service, error) {
	if secrets.BrightDataAPIKey == "" {
		// Don't fail boot — local dev without the key set should still build
		// and run; calls will fail with a clear error when invoked.
		rlog.Warn("enrichment: BrightDataAPIKey not set; Bright Data calls will fail until configured")
	}
	if secrets.OpenAIAPIKey == "" && secrets.AIMLAPIKey == "" {
		rlog.Warn("enrichment: no inference key set (AIMLAPIKey/OpenAIAPIKey); enrichment loop will fail until configured")
	}
	bd := NewBrightDataClient(
		secrets.BrightDataAPIKey,
		secrets.BrightDataUnlockerZone,
		secrets.BrightDataSerpZone,
		sentinelDB,
	)
	// Resolve the inference provider once: AI/ML API gateway when its key is
	// present (the intended cost-optimized path), OpenAI direct otherwise.
	inf := aiprovider.Resolve(aiprovider.Config{
		OpenAIAPIKey: secrets.OpenAIAPIKey,
		AIMLAPIKey:   secrets.AIMLAPIKey,
		Model:        secrets.LLMModel,
		RouterModel:  secrets.LLMRouterModel,
		EmbedModel:   secrets.LLMEmbedModel,
	})
	rlog.Info("enrichment: inference provider selected",
		"provider", inf.Provider, "synth_model", inf.Model,
		"router_model", inf.RouterModel, "embed_model", inf.EmbedModel)
	llm := NewLLMClient(inf.Client, inf.Model, inf.RouterModel, bd)
	// Semantic dedup embedder shares the same resolved client (so it rides the
	// AI/ML API gateway when configured). See dedup.go.
	embedder := NewEmbedder(inf.Client, inf.EmbedModel)
	// Memory is swappable behind the Memory interface; default reads the
	// golden record. newMemory is the single registration point (memory.go).
	mem := newMemory(secrets.MemoryProvider, sentinelDB)
	rlog.Info("enrichment: memory provider selected", "provider", mem.Provider())
	return &Service{bd: bd, llm: llm, memory: mem, embedder: embedder}, nil
}

// TestLinkedInResponse is the shape returned by the internal smoke-test
// endpoint. Carries the full typed LinkedIn record plus a flag noting
// whether the result was served from cache (verified at the call site,
// not at the DB layer — second call to the same slug returns instantly).
type TestLinkedInResponse struct {
	Company *LinkedInCompany `json:"company"`
}

// TestLinkedIn is an internal smoke-test endpoint used to verify that
// Bright Data → Postgres cache → response flows end-to-end.
//
// Not user-facing. Marked `private` so Encore's gateway rejects external
// requests but the service can still be hit during local `encore run`.
//
//encore:api private method=GET path=/internal/test/linkedin/:slug
func (s *Service) TestLinkedIn(ctx context.Context, slug string) (*TestLinkedInResponse, error) {
	if slug == "" {
		return nil, fmt.Errorf("slug is required")
	}
	company, err := s.bd.GetLinkedInCompany(ctx, slug)
	if err != nil {
		return nil, err
	}
	return &TestLinkedInResponse{Company: company}, nil
}

// TestEnrich is the dev-time end-to-end endpoint for the OpenAI tool-use
// enrichment loop. Returns the full Payload that the agent synthesised
// WITHOUT persisting anything — useful when debugging the agent loop
// without spamming the proposals table.
//
// Production callers use POST /enrich (see Enrich below).
//
//encore:api private method=GET path=/internal/test/enrich/:domain
func (s *Service) TestEnrich(ctx context.Context, domain string) (*EnrichmentResult, error) {
	if domain == "" {
		return nil, fmt.Errorf("domain is required")
	}
	return s.llm.EnrichAccount(ctx, domain)
}

// EnrichRequest is the public POST /enrich body. Only the domain is
// required — entity_type and tenant_id are reserved for v2 (see
// SYSTEM-DESIGN.md §10) and currently hardcoded.
type EnrichRequest struct {
	Domain string `json:"domain"`
}

// EnrichResponse is what POST /enrich returns. Deliberately compact:
// proposal_id (the durable handle for follow-up GET /proposals/:id calls),
// the headline confidence, the conflict flag for the queue UI, and a few
// observability fields. The full payload lives behind GET /proposals/:id.
type EnrichResponse struct {
	ProposalID  string  `json:"proposal_id"`
	Confidence  float64 `json:"confidence"`
	HasConflict bool    `json:"has_conflict"`
	Iterations  int     `json:"iterations"`
	DurationMs  int64   `json:"duration_ms"`
	// Trace is the agent's step-by-step Bright Data run. The live-enrich
	// panel replays it; the queue's re-enrich path simply ignores it.
	Trace []TraceStep `json:"trace"`
	// Binding is the extractive source-binding tally — how many of the
	// proposal's facts were machine-verified against the raw tool payloads.
	Binding BindingSummary `json:"binding"`
}

// agentID identifies who authored a proposal in the audit trail. For the
// hackathon this is the model name; v2 differentiates between user-driven
// runs and scheduled jobs by suffixing the orchestration trigger.
const agentID = "openai-gpt-4o"

// Enrich is the production enrichment entry point. Orchestrates:
//  1. EnrichAccount: runs the OpenAI tool-use loop → typed Payload
//  2. ScorePayload:  per-field Breakdown + proposal-level confidence
//  3. HasConflict:   bubbles per-field conflicts to the proposal flag
//  4. Persist:       single Postgres tx (proposal + audit row)
//
// Returns the proposal handle and a few observability headlines; the
// steward UI does the full GET /proposals/:id fetch on render.
//
//encore:api public method=POST path=/enrich
func (s *Service) Enrich(ctx context.Context, req *EnrichRequest) (*EnrichResponse, error) {
	if req == nil || req.Domain == "" {
		return nil, fmt.Errorf("domain is required")
	}
	rlog.Info("enrich request", "tenant_id", "demo", "domain", req.Domain)

	result, err := s.llm.EnrichAccount(ctx, req.Domain)
	if err != nil {
		return nil, fmt.Errorf("enrich: %w", err)
	}

	overall, perField := ScorePayload(result.Payload)
	hasConflict := HasConflict(result.Payload)

	id, err := Persist(ctx, sentinelDB, result.Payload, overall, perField, agentID)
	if err != nil {
		return nil, fmt.Errorf("persist: %w", err)
	}

	rlog.Info("enrich complete",
		"tenant_id", "demo",
		"proposal_id", id.String(),
		"domain", req.Domain,
		"confidence", overall,
		"has_conflict", hasConflict,
		"iterations", result.Iterations,
		"duration_ms", result.DurationMS,
	)

	return &EnrichResponse{
		ProposalID:  id.String(),
		Confidence:  overall,
		HasConflict: hasConflict,
		Iterations:  result.Iterations,
		DurationMs:  result.DurationMS,
		Trace:       result.Trace,
		Binding:     result.Binding,
	}, nil
}

// ListProposalsResponse is the queue-page payload. Wrapped in an object
// (rather than returning a bare array) so future filters / pagination /
// counts have a place to land without breaking the client.
type ListProposalsResponse struct {
	Proposals []ProposalSummary `json:"proposals"`
}

// ListProposals returns pending proposals for the steward queue page.
// Slim row shape — full payload only on GET /proposals/:id.
//
//encore:api public method=GET path=/proposals
func (s *Service) ListProposals(ctx context.Context) (*ListProposalsResponse, error) {
	rows, err := ListPendingProposals(ctx, sentinelDB, 100)
	if err != nil {
		return nil, err
	}
	return &ListProposalsResponse{Proposals: rows}, nil
}

// GetProposal returns the full proposal row including parsed Payload,
// confidence breakdown, and audit trail. This is the verification surface
// for the steward UI's detail view.
//
//encore:api public method=GET path=/proposals/:id
func (s *Service) GetProposal(ctx context.Context, id string) (*ProposalRecord, error) {
	if id == "" {
		return nil, fmt.Errorf("id is required")
	}
	uid, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("invalid proposal id %q: %w", id, err)
	}
	return LoadProposal(ctx, sentinelDB, uid)
}

// stewardID is the hardcoded actor for steward actions during the
// hackathon. v2 plugs in real auth — see SYSTEM-DESIGN.md §8.6.
const stewardID = "demo-steward"

// ApproveRequest is the optional body for POST /proposals/:id/approve.
// When empty (no body, or all-nil-fields), legacy "accept all" semantics
// apply — the existing button-click path is preserved. When populated,
// selective accept / reject / conflict resolution happens per
// golden.go::filterPayloadByDecisions.
type ApproveRequest struct {
	Decisions *Decisions `json:"decisions,omitempty"`
}

// ApproveResponse is what POST /proposals/:id/approve returns. The
// account_id is the durable handle the UI uses to navigate to the
// freshly-promoted golden record.
type ApproveResponse struct {
	ProposalID       string  `json:"proposal_id"`
	AccountID        string  `json:"account_id"`
	CompanyName      string  `json:"company_name"`
	TargetDomain     string  `json:"target_domain"`
	Status           string  `json:"status"`
	Confidence       float64 `json:"confidence"`
	FieldsApplied    int     `json:"fields_applied"`
	FieldsRejected   int     `json:"fields_rejected"`
	ContactsPromoted int     `json:"contacts_promoted"`
	WasNewAccount    bool    `json:"was_new_account"`
}

// ApproveProposal flips a proposal to APPROVED, promotes its payload into
// accounts_golden + contacts_golden in a single transaction, and fires a
// Slack notification async. See golden.go for the transaction body and
// slack.go for the notification.
//
// The optional req body carries Decisions for selective accept/reject; an
// empty or nil body preserves the legacy "accept all" behaviour.
//
//encore:api public method=POST path=/proposals/:id/approve
func (s *Service) ApproveProposal(ctx context.Context, id string, req *ApproveRequest) (*ApproveResponse, error) {
	if id == "" {
		return nil, fmt.Errorf("id is required")
	}
	uid, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("invalid proposal id %q: %w", id, err)
	}

	var decisions Decisions
	if req != nil && req.Decisions != nil {
		decisions = *req.Decisions
	}

	res, err := approveProposalTx(ctx, sentinelDB, uid, stewardID, decisions)
	if err != nil {
		return nil, err
	}

	// Slack fires AFTER the commit succeeds. Failure here can't roll back
	// the database — it's an async post and degrades gracefully.
	notifySlack(
		secrets.SlackWebhookURL,
		formatApprovalMessage(res.CompanyName, res.TargetDomain, stewardID, res.Confidence),
	)

	// Outbound projection (§4.5): fire-and-forget push of the freshly-promoted
	// golden record to every enabled sink. Detached context so it survives the
	// request, and never blocks or fails the approval — outbound only ever
	// reads SETTLED golden, so this is a governed projection, not a new write.
	go func(accountID uuid.UUID) {
		bg, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := pushAccountToSinks(bg, accountID); err != nil {
			rlog.Warn("auto outbound push failed",
				"err", err.Error(), "account_id", accountID.String())
		}
	}(res.AccountID)

	return &ApproveResponse{
		ProposalID:       res.ProposalID.String(),
		AccountID:        res.AccountID.String(),
		CompanyName:      res.CompanyName,
		TargetDomain:     res.TargetDomain,
		Status:           "APPROVED",
		Confidence:       res.Confidence,
		FieldsApplied:    res.FieldsApplied,
		FieldsRejected:   res.FieldsRejected,
		ContactsPromoted: res.ContactsPromoted,
		WasNewAccount:    res.WasNewAccount,
	}, nil
}

// RejectRequest is the optional body for POST /proposals/:id/reject. The
// reason is free text and persists to enrichment_proposals.rejection_reason
// + the audit row. Empty body = silent reject.
type RejectRequest struct {
	Reason string `json:"reason,omitempty"`
}

// RejectResponse is what POST /proposals/:id/reject returns.
type RejectResponse struct {
	ProposalID string `json:"proposal_id"`
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
}

// RejectProposal flips a proposal to REJECTED and writes one audit row.
// No Slack notification — rejections are silent.
//
//encore:api public method=POST path=/proposals/:id/reject
func (s *Service) RejectProposal(ctx context.Context, id string, req *RejectRequest) (*RejectResponse, error) {
	if id == "" {
		return nil, fmt.Errorf("id is required")
	}
	uid, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("invalid proposal id %q: %w", id, err)
	}
	var reason string
	if req != nil {
		reason = req.Reason
	}
	if err := rejectProposalTx(ctx, sentinelDB, uid, stewardID, reason); err != nil {
		return nil, err
	}
	return &RejectResponse{
		ProposalID: id,
		Status:     "REJECTED",
		Reason:     reason,
	}, nil
}
