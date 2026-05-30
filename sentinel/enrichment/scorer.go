// Confidence scoring — pure functions over a Payload.
//
// Per SYSTEM-DESIGN.md §5.4, the per-field confidence is the product of four
// multipliers, capped at 0.95 (the steward is the only path to 1.0):
//
//	final = ai_self * source_count * source_quality * recency_decay
//
// Provider keys MUST match the strings emitted by the orchestrator (see
// llm.go executeTool — provider="serp" and provider="linkedin_company" in
// tool results — and by Claude when it constructs sources). The locked set
// for the hackathon is: linkedin_company, serp, company_site.
//
// The proposal-level confidence (returned by ScorePayload) is the MIN of all
// field finals — a proposal is only as strong as its weakest fact.
package enrichment

import (
	"time"
)

// Breakdown is the per-field scoring trace. JSON-serialised into
// enrichment_proposals.confidence_breakdown so the steward UI can show
// "why is this 0.61?" without re-running the formula.
type Breakdown struct {
	AISelf        float64 `json:"ai_self"`
	SourceCount   float64 `json:"source_count_multiplier"`
	SourceQuality float64 `json:"source_quality"`
	Recency       float64 `json:"recency_decay"`
	// Grounding is the EXTRACTIVE source-binding multiplier (sourcebind.go):
	// it penalizes facts whose value couldn't be found in the raw tool payloads
	// the agent actually received. This is the factor that stops a confident-
	// sounding but unsubstantiated value from scoring like a real one.
	Grounding float64 `json:"grounding"`
	Final     float64 `json:"final"`
}

// confidenceCap enforces the §1 "AI proposes, humans approve" rule: no
// automated path reaches 1.0. The steward's approval is the only thing
// that promotes a fact to certainty.
const confidenceCap = 0.95

// ScoreField computes the multi-factor confidence breakdown for a single
// FieldValue. Pure function — no DB, no allocation beyond the return.
//
// source_count multiplier:
//   - 0 sources: 0.5 (a fact without provenance is almost guesswork)
//   - 1 source:  0.7
//   - 2 sources: 0.85
//   - 3+ sources: 1.0 (corroboration ceiling)
//
// source_quality: the MINIMUM quality across all sources — one weak source
// drags the field down because the steward should treat it as "this fact
// might be contaminated".
//
// recency: the MINIMUM recency across all sources — same logic; the
// freshest source can't rescue a stale one.
func ScoreField(field FieldValue) Breakdown {
	aiSelf := field.AIConfidence

	sourceCount := 0.7
	switch len(field.Sources) {
	case 0:
		sourceCount = 0.5
	case 1:
		sourceCount = 0.7
	case 2:
		sourceCount = 0.85
	default:
		sourceCount = 1.0
	}

	// Take the MINIMUM quality across sources — see comment above.
	quality := 1.0
	for i, s := range field.Sources {
		q := sourceQualityScore(s.Provider)
		if i == 0 || q < quality {
			quality = q
		}
	}
	// Edge case: no sources at all. Fall back to default-provider quality
	// (0.5) rather than leaving the multiplier at 1.0 (which would let an
	// anonymous fact match a fully-cited one).
	if len(field.Sources) == 0 {
		quality = 0.5
	}

	recency := 1.0
	for i, s := range field.Sources {
		r := recencyScore(s.ScrapedAt)
		if i == 0 || r < recency {
			recency = r
		}
	}

	grounding := groundingScore(field.Verification)

	final := aiSelf * sourceCount * quality * recency * grounding
	if final > confidenceCap {
		final = confidenceCap
	}

	return Breakdown{
		AISelf:        aiSelf,
		SourceCount:   sourceCount,
		SourceQuality: quality,
		Recency:       recency,
		Grounding:     grounding,
		Final:         final,
	}
}

// groundingScore is the extractive source-binding multiplier. It is the
// product's answer to "what stops the LLM attaching a real-looking source to a
// value it guessed?" — the orchestrator checks each value against the actual
// tool payloads, and an unsubstantiated value is hammered here no matter how
// high the model rated itself.
//
//	verified       1.00  — value present in a cited provider's payload
//	cross_verified 0.85  — present in some payload, just not the cited one
//	unverified     0.40  — not in any payload; treat as model-asserted
//	nil            1.00  — binding didn't run (legacy/offline path); neutral
func groundingScore(v *Verification) float64 {
	if v == nil {
		return 1.0
	}
	switch v.Status {
	case "verified":
		return 1.0
	case "cross_verified":
		return 0.85
	case "unverified":
		return 0.40
	default:
		return 1.0
	}
}

// sourceQualityScore is the per-provider quality multiplier. Locked strings
// — these are the contract between Claude's tool output and the scorer
// (see SKILL §"Confidence scoring per provider").
//
// company_site is highest because it's the company's own assertion. LinkedIn
// is structured but third-party-maintained. SERP is news search — varies by
// outlet, so a notch lower.
func sourceQualityScore(provider string) float64 {
	switch provider {
	case "company_site":
		return 1.00
	case "linkedin_company":
		return 0.90
	case "linkedin_people":
		return 0.90
	case "crunchbase":
		return 0.85
	case "serp":
		return 0.75
	case "blog":
		return 0.60
	default:
		return 0.50
	}
}

// recencyScore decays linearly-ish over months. A fact scraped today is
// fully fresh; a year-old fact is at 0.60. We don't go below 0.60 because
// even stale firmographics aren't zero-value — they're a baseline the
// steward can correct.
func recencyScore(t time.Time) float64 {
	// Defensive: a zero timestamp (caller forgot to populate) shouldn't
	// crash the scorer. Treat it as the oldest possible bucket.
	if t.IsZero() {
		return 0.60
	}
	age := time.Since(t)
	switch {
	case age < 30*24*time.Hour:
		return 1.00
	case age < 90*24*time.Hour:
		return 0.85
	case age < 180*24*time.Hour:
		return 0.70
	default:
		return 0.60
	}
}

// ScorePayload scores every field in a payload and returns:
//   - overall: the MINIMUM field final (a proposal is only as confident
//     as its weakest fact); 0.0 if there are no fields
//   - perField: keyed by the same field name as p.Fields
//
// Contacts are NOT included in the overall — they're a separate surface
// in the proposal payload and have their own AI confidence per entry.
// Hackathon scope keeps the contact confidence display-only; the proposal
// confidence is firmographic.
func ScorePayload(p *Payload) (overall float64, perField map[string]Breakdown) {
	perField = make(map[string]Breakdown, len(p.Fields))
	if p == nil || len(p.Fields) == 0 {
		return 0.0, perField
	}

	overall = 1.0
	for name, field := range p.Fields {
		b := ScoreField(field)
		perField[name] = b
		if b.Final < overall {
			overall = b.Final
		}
	}
	return overall, perField
}
