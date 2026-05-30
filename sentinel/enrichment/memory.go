// Memory — the governed memory layer agents read from.
//
// The thesis (and the hackathon-theme framing): Sentinel's golden record IS
// agent memory — the verified, sourced, human-approved kind. Instead of an
// agent hallucinating "how big is Notion?", it RECALLS a governed fact that
// carries provenance and a freshness stamp. This file abstracts that recall
// behind a swappable interface so the retrieval backend can change — default
// is our own Postgres store; a vector store or Cognee's knowledge graph can
// drop in behind the same interface without touching any caller.
//
// Boundary note: a memory *provider* is a RETRIEVAL engine. Writes are NOT
// part of this interface — in Sentinel every memory write goes through the
// governed proposal → steward → golden pipeline (that's the whole point), so
// "Remember" is the existing /enrich + approve path, not a provider concern.
// To add a provider, see .agents/skills/sentinel-memory/SKILL.md.
package enrichment

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"encore.dev/rlog"
	"encore.dev/storage/sqldb"
)

// Memory is the swappable retrieval interface. Implementations recall
// governed facts relevant to a query; the default reads the golden record.
type Memory interface {
	// Recall returns the governed facts most relevant to the query — what an
	// agent reads as context instead of guessing. Every fact is sourced and
	// carries a freshness stamp, because it came from the golden record.
	Recall(ctx context.Context, q RecallQuery) (*RecallResult, error)
	// Provider names the active backend ("sentinel", "cognee", ...). Surfaced
	// so the UI / API can show which memory is wired.
	Provider() string
}

// RecallQuery is a memory lookup. Empty Query returns the most-recently
// verified facts (an agent asking "what do we know?").
type RecallQuery struct {
	Query string `query:"q"`
	Limit int    `query:"limit"`
}

// RecalledFact is one governed fact an agent can trust. Data is the flattened
// golden blob; VerifiedAt + Stale make freshness legible to the caller.
type RecalledFact struct {
	Domain       string          `json:"domain"`
	Name         string          `json:"name"`
	Data         json.RawMessage `json:"data"`
	VerifiedAt   string          `json:"verified_at"`
	Stale        bool            `json:"stale"`
	ContactCount int             `json:"contact_count"`
}

// RecallResult is the wire shape for GET /memory/recall.
type RecallResult struct {
	Provider string         `json:"provider"`
	Query    string         `json:"query"`
	Facts    []RecalledFact `json:"facts"`
}

// newMemory is the single swap point. The provider name comes from the
// optional MemoryProvider secret; anything unrecognised (incl. empty) falls
// back to the always-available Sentinel store. Add a case here to register a
// new provider — that's the ONLY place callers' wiring changes.
func newMemory(provider string, db *sqldb.Database) Memory {
	switch provider {
	case "cognee":
		rlog.Info("memory: using Cognee provider (stub)")
		return &CogneeMemory{apiURL: secrets.CogneeAPIURL, apiKey: secrets.CogneeAPIKey}
	case "sentinel", "":
		return &SentinelMemory{db: db}
	default:
		rlog.Warn("memory: unknown provider, falling back to sentinel", "provider", provider)
		return &SentinelMemory{db: db}
	}
}

// --- Default provider: the golden record as governed memory ---------------

// SentinelMemory recalls governed facts straight from accounts_golden. This
// is always available and needs no external service — the system of record
// IS the memory.
type SentinelMemory struct {
	db *sqldb.Database
}

func (m *SentinelMemory) Provider() string { return "sentinel" }

func (m *SentinelMemory) Recall(ctx context.Context, q RecallQuery) (*RecallResult, error) {
	limit := q.Limit
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	rows, err := m.db.Query(ctx, `
		SELECT a.domain, a.name, a.data::text, a.updated_at,
		       (a.updated_at < now() - interval '90 days') AS stale,
		       (SELECT count(*) FROM contacts_golden c WHERE c.account_id = a.id) AS contacts
		FROM accounts_golden a
		WHERE $1 = '' OR a.name ILIKE '%' || $1 || '%' OR a.domain ILIKE '%' || $1 || '%'
		ORDER BY a.updated_at DESC
		LIMIT $2`,
		q.Query, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("memory recall: %w", err)
	}
	defer rows.Close()

	out := &RecallResult{Provider: m.Provider(), Query: q.Query, Facts: []RecalledFact{}}
	for rows.Next() {
		var (
			domain, name, data string
			updated            time.Time
			stale              bool
			contacts           int
		)
		if err := rows.Scan(&domain, &name, &data, &updated, &stale, &contacts); err != nil {
			return nil, fmt.Errorf("memory recall scan: %w", err)
		}
		out.Facts = append(out.Facts, RecalledFact{
			Domain:       domain,
			Name:         name,
			Data:         json.RawMessage(data),
			VerifiedAt:   updated.UTC().Format(time.RFC3339),
			Stale:        stale,
			ContactCount: contacts,
		})
	}
	return out, rows.Err()
}

// --- Pluggable provider: Cognee knowledge-graph memory (stub) -------------

// CogneeMemory is the seam for a Cognee-backed (or any external) retrieval
// engine. It implements the same interface; wiring it is a config flip
// (MemoryProvider=cognee) once the adapter below is filled in. Until then it
// returns a clear, honest error rather than fabricating recalled facts.
type CogneeMemory struct {
	apiURL string
	apiKey string
}

func (m *CogneeMemory) Provider() string { return "cognee" }

func (m *CogneeMemory) Recall(ctx context.Context, q RecallQuery) (*RecallResult, error) {
	// v2: POST q to Cognee's search/retrieve API and map graph nodes back into
	// RecalledFact. Intentionally not faked — see the sentinel-memory skill.
	if m.apiURL == "" {
		return nil, fmt.Errorf("memory: cognee provider selected but CogneeAPIURL not set (stub — see sentinel-memory skill)")
	}
	return nil, fmt.Errorf("memory: cognee adapter not yet implemented (stub)")
}

// RecallMemory is the agent/MCP-facing read surface: recall governed facts as
// context. Public so any agent (or the UI) can read the system of record as
// memory.
//
//encore:api public method=GET path=/memory/recall
func (s *Service) RecallMemory(ctx context.Context, q *RecallQuery) (*RecallResult, error) {
	return s.memory.Recall(ctx, *q)
}
