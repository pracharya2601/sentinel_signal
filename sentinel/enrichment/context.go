// Agent Context API — the read surface an AI agent consumes instead of
// guessing.
//
// This is the literal "Data for Agents" theme: an agent that needs to know
// "how big is Notion, and who runs it?" does NOT hit the open web and
// hallucinate. It RECALLS a governed context bundle — every fact carries its
// provenance (which Bright Data source produced it, when it was scraped), a
// confidence score, and a freshness verdict. The agent can cite what it used
// and refuse what it doesn't have.
//
// buildAgentContext assembles that bundle by joining two tables:
//   - accounts_golden        → the authoritative, steward-approved VALUES
//   - the latest APPROVED     → per-field PROVENANCE (sources) + confidence
//     proposal for the domain
//
// The golden row is the source of truth for values; the approved proposal is
// where the sources and per-field scores live (golden.data is flattened for
// fast query — provenance stays in the proposal/audit trail, see golden.go
// flattenFieldsForGolden). Joining them back together is exactly the
// "explainable, sourced memory" the pitch promises.
//
// This same bundle powers the provenance graph on the golden-record page —
// one builder, two surfaces (agent API + human lineage view).
package enrichment

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"encore.dev/storage/sqldb"
)

// contextConfidenceFloor is the trust threshold. Facts scoring below this are
// still returned (transparency), but flagged low_confidence so a grounded
// agent can choose to hedge or refuse on them.
const contextConfidenceFloor = 0.5

// AgentContext is the governed context bundle for one company — the wire shape
// of GET /context/:domain and the input to the grounded /ask loop.
type AgentContext struct {
	Domain string `json:"domain"`
	Name   string `json:"name"`
	// Found is false when there is no governed record for this domain. A
	// grounded agent treats this as "I don't know" — NOT a reason to guess.
	Found bool `json:"found"`
	// Trust is the one-word verdict for the whole record:
	//   governed — fresh, steward-approved facts
	//   stale    — approved but past the re-verification SLA
	//   absent   — no governed record exists
	Trust string `json:"trust"`

	VerifiedAt          string `json:"verified_at,omitempty"`
	AgeDays             int    `json:"age_days"`
	Stale               bool   `json:"stale"`
	StalenessWindowDays int    `json:"staleness_window_days"`

	Facts        []ContextFact `json:"facts"`
	ContactCount int           `json:"contact_count"`

	// Provider names the active memory backend ("sentinel", "cognee", ...) so
	// callers see which retrieval engine answered. Same value the /memory
	// surface reports.
	Provider string `json:"provider"`
}

// ContextFact is one governed fact an agent can trust and cite. Value comes
// from the golden record (authoritative); Sources + Confidence are recovered
// from the latest approved proposal so the agent knows WHERE the fact came
// from and HOW strongly it's held.
type ContextFact struct {
	Field      string          `json:"field"`
	Value      json.RawMessage `json:"value"`
	Confidence float64         `json:"confidence"`
	// LowConfidence flags facts below the trust floor — surfaced so a grounded
	// agent can hedge rather than assert.
	LowConfidence bool     `json:"low_confidence"`
	Sources       []Source `json:"sources"`
}

// buildAgentContext assembles the governed context bundle for a domain.
// Returns a Found=false bundle (not an error) when no golden record exists —
// "absence of knowledge" is a first-class answer for an agent, not a failure.
func buildAgentContext(ctx context.Context, db *sqldb.Database, domain, provider string) (*AgentContext, error) {
	if db == nil {
		return nil, fmt.Errorf("context: db is nil")
	}

	ac := &AgentContext{
		Domain:              domain,
		StalenessWindowDays: stalenessWindowDays,
		Provider:            provider,
		Facts:               []ContextFact{},
		Trust:               "absent",
	}

	// 1. Golden record (authoritative values).
	var (
		accountID string
		dataStr   string
		updatedAt time.Time
	)
	err := db.QueryRow(ctx, `
		SELECT id::text, name, data::text, updated_at
		FROM accounts_golden
		WHERE domain = $1`,
		domain,
	).Scan(&accountID, &ac.Name, &dataStr, &updatedAt)
	if errors.Is(err, sqldb.ErrNoRows) {
		return ac, nil // genuine "no governed record" — Found stays false
	}
	if err != nil {
		return nil, fmt.Errorf("context: load golden %q: %w", domain, err)
	}

	ac.Found = true
	ac.VerifiedAt = updatedAt.UTC().Format(time.RFC3339)
	ac.AgeDays = int(time.Since(updatedAt).Hours() / 24)
	ac.Stale = ac.AgeDays >= stalenessWindowDays
	if ac.Stale {
		ac.Trust = "stale"
	} else {
		ac.Trust = "governed"
	}

	var goldenValues map[string]json.RawMessage
	if err := json.Unmarshal([]byte(dataStr), &goldenValues); err != nil {
		return nil, fmt.Errorf("context: parse golden data: %w", err)
	}

	// Contact count (people the agent can also recall).
	_ = db.QueryRow(ctx, `
		SELECT count(*) FROM contacts_golden WHERE account_id = $1`,
		accountID,
	).Scan(&ac.ContactCount)

	// 2. Latest APPROVED proposal for this domain → per-field provenance +
	//    confidence. A miss is non-fatal: we still return values from golden,
	//    just without source attribution (older seeded records may predate a
	//    proposal). The provenance map is keyed by field name.
	provByField, confByField := loadFieldProvenance(ctx, db, domain)

	for field, value := range goldenValues {
		f := ContextFact{Field: field, Value: value}
		if srcs, ok := provByField[field]; ok {
			f.Sources = srcs
		}
		if c, ok := confByField[field]; ok {
			f.Confidence = c
			f.LowConfidence = c < contextConfidenceFloor
		}
		ac.Facts = append(ac.Facts, f)
	}

	// Stable ordering: confident facts first, then alphabetical — deterministic
	// for the UI and so an agent reads the strongest facts first.
	sort.Slice(ac.Facts, func(i, j int) bool {
		if ac.Facts[i].Confidence != ac.Facts[j].Confidence {
			return ac.Facts[i].Confidence > ac.Facts[j].Confidence
		}
		return ac.Facts[i].Field < ac.Facts[j].Field
	})

	return ac, nil
}

// loadFieldProvenance recovers per-field sources and confidence from the most
// recent APPROVED proposal for a domain. Both maps may be empty (no proposal
// found, or a parse miss) — callers treat that as "values without attribution".
func loadFieldProvenance(ctx context.Context, db *sqldb.Database, domain string) (map[string][]Source, map[string]float64) {
	prov := map[string][]Source{}
	conf := map[string]float64{}

	var (
		payloadStr   string
		breakdownStr sql.NullString
	)
	err := db.QueryRow(ctx, `
		SELECT payload::text, confidence_breakdown::text
		FROM enrichment_proposals
		WHERE target_domain = $1 AND status = 'APPROVED'
		ORDER BY reviewed_at DESC NULLS LAST, created_at DESC
		LIMIT 1`,
		domain,
	).Scan(&payloadStr, &breakdownStr)
	if err != nil {
		return prov, conf // no approved proposal — values stand alone
	}

	var payload Payload
	if err := json.Unmarshal([]byte(payloadStr), &payload); err == nil {
		for name, fv := range payload.Fields {
			if len(fv.Sources) > 0 {
				prov[name] = fv.Sources
			}
		}
	}

	// confidence_breakdown is map[field]Breakdown with a Final score (see
	// scorer.go). Pull the per-field final so the context confidence matches
	// what the proposal page shows.
	if breakdownStr.Valid {
		var breakdowns map[string]Breakdown
		if err := json.Unmarshal([]byte(breakdownStr.String), &breakdowns); err == nil {
			for name, b := range breakdowns {
				conf[name] = b.Final
			}
		}
	}
	return prov, conf
}

// GetContext is the agent/MCP-facing context surface: recall the governed
// context bundle for a company by domain. This is what an agent reads as
// grounding instead of hitting the open web. Public so any agent (or the UI's
// provenance graph) can consume it.
//
//encore:api public method=GET path=/context/:domain
func (s *Service) GetContext(ctx context.Context, domain string) (*AgentContext, error) {
	if domain == "" {
		return nil, fmt.Errorf("domain is required")
	}
	return buildAgentContext(ctx, sentinelDB, domain, s.memory.Provider())
}
