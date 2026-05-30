// Extractive source-binding — the orchestrator, not the LLM, attaches the
// final provenance verdict.
//
// The kill-shot this answers (see QNA.md "Integrity"): the agent self-reports
// its sources, so what stops the model attaching a real-looking URL to a value
// it actually guessed? Answer: after the model returns, we re-read the RAW
// Bright Data tool payloads the agent received during the run and check, in
// code, whether each emitted value is literally substantiated by them. The
// model is taken out of the provenance-trust path:
//
//   - value found in a payload from one of its CITED providers → "verified"
//   - value found in SOME payload, but not the cited provider's → "cross_verified"
//   - value not found in ANY payload                            → "unverified"
//
// "unverified" is then hammered by the grounding multiplier in the scorer, so a
// fabricated-but-confident fact can never score like a source-bound one.
//
// This is a SUBSTANTIATION check (is the value present in the evidence?), not a
// semantic proof. It reliably catches blatant fabrication — a value with no
// trace anywhere in what the agent actually scraped — which is exactly the
// audit failure mode enterprises fear. Paraphrase/derivation can still read as
// cross_verified or unverified; that conservatism is the point.
package enrichment

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Evidence is one raw tool payload the agent received during enrichment,
// tagged with the provider key the orchestrator stamped on it (the same key
// space as Source.Provider: serp | linkedin_company | linkedin_people |
// crunchbase | company_site). Collected in llm.go's runConversation.
type Evidence struct {
	Provider string
	Raw      string
}

// evidenceProvider maps a tool name to the provider key its raw payload should
// be filed under — the SAME key space the model uses in Source.Provider, so the
// binder can match a field's cited provider against the payload it came from.
func evidenceProvider(tool string) string {
	switch tool {
	case "search_news":
		return "serp"
	case "get_linkedin_company":
		return "linkedin_company"
	case "get_linkedin_person":
		return "linkedin_people"
	case "get_crunchbase":
		return "crunchbase"
	case "scrape_company_site":
		return "company_site"
	default:
		return ""
	}
}

// BindingSummary is the run-level tally surfaced in logs + the enrichment
// result so the demo can say "8 facts, 7 source-bound, 1 unverified".
type BindingSummary struct {
	Verified      int `json:"verified"`
	CrossVerified int `json:"cross_verified"`
	Unverified    int `json:"unverified"`
	Total         int `json:"total"`
}

// minTokenLen guards against matching on noise. A 1-2 char "token" (e.g. a
// stray digit) appears in almost any payload and would rubber-stamp anything.
const minTokenLen = 3

// bindSources annotates every field (and contact) in the payload with a
// machine-checked Verification, MUTATING the payload in place, and returns the
// run tally. Safe to call with empty evidence (everything becomes unverified,
// which is the correct verdict when we have no payloads to check against).
func bindSources(p *Payload, evidence []Evidence) BindingSummary {
	var summary BindingSummary
	if p == nil {
		return summary
	}

	// Build normalized corpora: one per provider, plus a global blob. We
	// search these instead of re-parsing each payload per token.
	perProvider := make(map[string]string, len(evidence))
	var globalSB strings.Builder
	for _, e := range evidence {
		norm := normalizeText(e.Raw)
		perProvider[e.Provider] += " " + norm
		globalSB.WriteString(" ")
		globalSB.WriteString(norm)
	}
	global := globalSB.String()

	for name, field := range p.Fields {
		v := verifyValue(field.Value, providerSet(field.Sources), perProvider, global)
		field.Verification = &v
		p.Fields[name] = field
		tallyInto(&summary, v.Status)
	}

	for i := range p.Contacts {
		// Identify a contact by its name — the value that must trace back to a
		// people payload. Title alone is too generic to bind on.
		nameJSON, _ := json.Marshal(p.Contacts[i].Name)
		v := verifyValue(nameJSON, providerSet(p.Contacts[i].Sources), perProvider, global)
		p.Contacts[i].Verification = &v
		// Contacts are display-only in the score, so we don't add them to the
		// firmographic tally — but the per-contact badge still renders.
	}

	return summary
}

// verifyValue is the core check for a single JSON value against the corpora.
func verifyValue(
	value json.RawMessage,
	cited map[string]struct{},
	perProvider map[string]string,
	global string,
) Verification {
	tokens := extractTokens(value)
	if len(tokens) == 0 {
		// Nothing substantive to check (empty, boolean, or all-noise value).
		// Don't punish it as fabricated — mark neutral via cross_verified only
		// if it actually appears; otherwise unverified.
		return Verification{Status: "unverified"}
	}

	// 1. Cited-provider match → "verified" (the strong case).
	for prov := range cited {
		corpus, ok := perProvider[prov]
		if !ok {
			continue
		}
		if tok, snip, hit := firstHit(tokens, corpus); hit {
			return Verification{
				Status:          "verified",
				MatchedProvider: prov,
				Evidence:        snippet(corpus, tok, snip),
			}
		}
	}

	// 2. Any-provider match → "cross_verified" (real evidence, mis-attributed).
	if tok, snip, hit := firstHit(tokens, global); hit {
		// Find which provider actually carried it, for the steward.
		matched := ""
		for prov, corpus := range perProvider {
			if _, _, ok := firstHit([]string{tok}, corpus); ok {
				matched = prov
				break
			}
		}
		return Verification{
			Status:          "cross_verified",
			MatchedProvider: matched,
			Evidence:        snippet(global, tok, snip),
		}
	}

	// 3. Nowhere in the evidence → "unverified".
	return Verification{Status: "unverified"}
}

// firstHit returns the first token that appears in corpus, plus the normalized
// token actually matched. corpus is assumed already normalized.
func firstHit(tokens []string, corpus string) (token string, normTok string, hit bool) {
	for _, t := range tokens {
		nt := normalizeText(t)
		if len(nt) < minTokenLen {
			continue
		}
		if strings.Contains(corpus, nt) {
			return t, nt, true
		}
	}
	return "", "", false
}

// extractTokens pulls the substantive, checkable strings out of a JSON value:
// strings as-is, numbers as their literal text, arrays/objects recursively by
// their leaf scalars. Booleans and nulls are skipped (too generic to bind on).
func extractTokens(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		// Not valid JSON on its own (shouldn't happen) — treat the raw text as
		// a token so we still attempt a match.
		return []string{string(raw)}
	}
	var out []string
	collectTokens(v, &out)
	return out
}

func collectTokens(v any, out *[]string) {
	switch t := v.(type) {
	case string:
		if s := strings.TrimSpace(t); s != "" {
			*out = append(*out, s)
		}
	case float64:
		// Render integers without the trailing ".000000" so "2016" matches
		// "2016" in the payload, not "2016.000000".
		if t == float64(int64(t)) {
			*out = append(*out, fmt.Sprintf("%d", int64(t)))
		} else {
			*out = append(*out, fmt.Sprintf("%g", t))
		}
	case []any:
		for _, e := range t {
			collectTokens(e, out)
		}
	case map[string]any:
		for _, e := range t {
			collectTokens(e, out)
		}
	}
	// bool, nil → skipped intentionally.
}

// providerSet collapses a source list to a set of provider keys.
func providerSet(sources []Source) map[string]struct{} {
	set := make(map[string]struct{}, len(sources))
	for _, s := range sources {
		if s.Provider != "" {
			set[s.Provider] = struct{}{}
		}
	}
	return set
}

// normalizeText lowercases and collapses every run of non-alphanumeric
// characters to a single space, so matching ignores punctuation, casing, and
// whitespace/JSON-escaping differences between the value and the payload.
func normalizeText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := false
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevSpace = false
		} else if !prevSpace {
			b.WriteByte(' ')
			prevSpace = true
		}
	}
	return b.String()
}

// snippet returns a short window of the ORIGINAL-ish (normalized) corpus around
// the matched token, for display as the literal proof. Bounded so the steward
// UI never overflows.
func snippet(corpus, displayToken, normTok string) string {
	idx := strings.Index(corpus, normTok)
	if idx < 0 {
		return strings.TrimSpace(displayToken)
	}
	const pad = 36
	start := idx - pad
	if start < 0 {
		start = 0
	}
	end := idx + len(normTok) + pad
	if end > len(corpus) {
		end = len(corpus)
	}
	return "…" + strings.TrimSpace(corpus[start:end]) + "…"
}

// tallyInto increments the right summary bucket for a verification status.
func tallyInto(s *BindingSummary, status string) {
	s.Total++
	switch status {
	case "verified":
		s.Verified++
	case "cross_verified":
		s.CrossVerified++
	default:
		s.Unverified++
	}
}
