// Payload schema — the proposal contract between Claude/OpenAI's synthesis
// step and the rest of Sentinel.
//
// See SYSTEM-DESIGN.md §5.2 (the example payload) and §5.3 (Go types).
//
// IMPORTANT: every field that could contain arbitrary JSON (the per-field
// `value`, the per-alternative `value`, the `_extras` catch-all) is typed as
// json.RawMessage rather than `interface{}` or `map[string]any`. Encore's
// API schema validator rejects untyped interfaces — Wednesday's subagent hit
// this with the LinkedIn struct. RawMessage round-trips cleanly through the
// gateway, and consumers can json.Unmarshal on demand when they need typed
// access.
package enrichment

import (
	"encoding/json"
	"time"
)

// Payload is what the OpenAI agent emits and what the steward UI renders.
// Stored as JSONB in enrichment_proposals.payload once persistence lands.
type Payload struct {
	SchemaVersion string                `json:"schema_version"`
	EntityType    string                `json:"entity_type"`
	TargetDomain  string                `json:"target_domain"`
	Fields        map[string]FieldValue `json:"fields"`
	Contacts      []ContactProposal     `json:"contacts,omitempty"`
	AgentNotes    string                `json:"agent_notes,omitempty"`
}

// FieldValue is the per-field record: the value, its sources, optional
// conflict alternatives, and the agent's self-rated confidence.
//
// Value is json.RawMessage so it can be any JSON shape (string, number,
// array, object) without forcing an `interface{}` across the API boundary.
type FieldValue struct {
	Value        json.RawMessage `json:"value,omitempty"`
	Sources      []Source        `json:"sources,omitempty"`
	Conflict     *Conflict       `json:"conflict,omitempty"`
	AIConfidence float64         `json:"ai_confidence"`
	// Verification is the EXTRACTIVE source-binding result, attached by the
	// orchestrator (sourcebind.go) AFTER the model returns — never by the LLM.
	// It records whether the field's value was actually found in the raw Bright
	// Data tool payloads the agent received, taking the model out of the
	// provenance-trust path. nil ⇒ binding did not run (e.g. legacy payloads).
	Verification *Verification `json:"verification,omitempty"`
}

// Verification is the machine-checked provenance verdict for one value.
// Status is one of:
//
//	"verified"       — value found in a payload from one of its CITED providers
//	"cross_verified" — value found in some tool payload, but not the cited
//	                   provider's (provenance is real but mis-attributed)
//	"unverified"     — value not found in ANY tool payload the agent received
//	                   (the model may have inferred or fabricated it)
//
// The grounding penalty in the scorer keys off Status, so an unverified fact
// can never score like a source-bound one regardless of the model's self-rating.
type Verification struct {
	Status          string `json:"status"`
	MatchedProvider string `json:"matched_provider,omitempty"`
	// Evidence is a short snippet from the tool payload that substantiated the
	// value — shown to the steward as the literal proof, link-out aside.
	Evidence string `json:"evidence,omitempty"`
}

// Source is the provenance triple required on every fact.
// provider is one of: linkedin_company | serp | company_site (others reserved).
type Source struct {
	Provider  string    `json:"provider"`
	URL       string    `json:"url"`
	ScrapedAt time.Time `json:"scraped_at"`
	RequestID string    `json:"request_id,omitempty"`
}

// Conflict groups disagreeing values for the same field. Conflict is only
// set when two or more sources surface different values; single-source
// fields leave this nil.
type Conflict struct {
	Alternatives []Alternative `json:"alternatives"`
}

// Alternative is one candidate value within a conflict, with the sources
// that produced it.
type Alternative struct {
	Value   json.RawMessage `json:"value"`
	Sources []Source        `json:"sources"`
}

// ContactProposal is a person record discovered during enrichment.
// Hackathon scope keeps this minimal (name, title, linkedin); v2 will
// expand with role classification and tenure.
type ContactProposal struct {
	Name         string        `json:"name"`
	Title        string        `json:"title"`
	LinkedIn     string        `json:"linkedin,omitempty"`
	Sources      []Source      `json:"sources"`
	AIConfidence float64       `json:"ai_confidence"`
	Verification *Verification `json:"verification,omitempty"`
}
