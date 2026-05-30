// Enrichment orchestrator — turns a domain into a structured Payload by
// driving the OpenAI tool-use loop (llm.go) and validating the agent's
// final JSON against the Payload schema (payload.go).
//
// Persistence is NOT this file's job — that lands Friday. EnrichAccount
// returns the freshly-synthesised Payload; callers (test endpoint today,
// proposal-persister tomorrow) decide what to do with it.
//
// See SYSTEM-DESIGN.md §6.1 for the broader enrichment sequence.
package enrichment

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"encore.dev/rlog"
)

// EnrichmentResult bundles the synthesized Payload with the metadata the
// caller (and future persistence step) needs: how long the loop ran, how
// many iterations Claude/OpenAI used, and what it cost in tokens.
type EnrichmentResult struct {
	Payload    *Payload      `json:"payload"`
	Iterations int           `json:"iterations"`
	DurationMS int64         `json:"duration_ms"`
	Usage      Usage         `json:"usage"`
	Domain     string        `json:"domain"`
	StartedAt  time.Time     `json:"started_at"`
	Elapsed    time.Duration `json:"-"`
	// Trace is the step-by-step record of the agent's Bright Data calls plus
	// a terminal synthesize step. Surfaced on POST /enrich so the steward UI
	// can replay the run live. See trace.go.
	Trace []TraceStep `json:"trace"`
	// Binding is the extractive source-binding tally for this run (how many
	// fields were machine-verified against the raw tool payloads). See
	// sourcebind.go.
	Binding BindingSummary `json:"binding"`
}

// EnrichAccount runs the full enrichment loop for a single company domain:
// builds the system prompt, calls the OpenAI agent (which calls Bright Data
// tools through the cache wrapper), parses the final JSON response into a
// Payload, and returns it.
//
// This function does NOT persist anything. Callers handle persistence.
func (l *LLMClient) EnrichAccount(ctx context.Context, domain string) (*EnrichmentResult, error) {
	domain = strings.TrimSpace(strings.ToLower(domain))
	if domain == "" {
		return nil, fmt.Errorf("domain is required")
	}

	start := time.Now()
	rlog.Info("enrichment starting", "domain", domain, "model", l.model)

	systemPrompt := buildSystemPrompt()
	userPrompt := fmt.Sprintf(
		"Enrich the company at the domain %q. Use the available tools to gather firmographics, then return the final Payload JSON object.",
		domain,
	)

	finalText, usage, iterations, trace, evidence, err := l.runConversation(ctx, systemPrompt, userPrompt)
	if err != nil {
		return nil, fmt.Errorf("enrichment loop: %w", err)
	}

	payload, err := parsePayload(finalText, domain)
	if err != nil {
		return nil, fmt.Errorf("parse final payload: %w (raw=%.500s)", err, finalText)
	}

	// Extractive source-binding: the ORCHESTRATOR (not the model) verifies each
	// emitted value against the raw Bright Data payloads the agent actually
	// received, annotating every field/contact with a machine-checked
	// Verification. This is what stops a confident-but-fabricated fact from
	// scoring like a source-bound one — see sourcebind.go + scorer.go.
	binding := bindSources(payload, evidence)

	elapsed := time.Since(start)

	// Cap the run with a terminal synthesize step so the trace UI ends on
	// "agent composed the proposal" rather than the last raw tool call. The
	// summary now also reports the source-binding verdict, so the live trace
	// shows the integrity check happening, not just field counts.
	trace = append(trace, TraceStep{
		Seq:       len(trace) + 1,
		Iteration: iterations,
		Tool:      "synthesize",
		Provider:  "OpenAI · gpt-4o",
		Label:     domain,
		Summary: fmt.Sprintf("%d fields · %d contacts · %d/%d source-bound",
			len(payload.Fields), len(payload.Contacts), binding.Verified, binding.Total),
		Status: "ok",
	})
	rlog.Info("enrichment complete",
		"domain", domain,
		"iterations", iterations,
		"duration_ms", elapsed.Milliseconds(),
		"input_tokens", usage.InputTokens,
		"output_tokens", usage.OutputTokens,
		"fields", len(payload.Fields),
		"bound_verified", binding.Verified,
		"bound_cross", binding.CrossVerified,
		"bound_unverified", binding.Unverified,
	)

	return &EnrichmentResult{
		Payload:    payload,
		Iterations: iterations,
		DurationMS: elapsed.Milliseconds(),
		Usage:      usage,
		Domain:     domain,
		StartedAt:  start,
		Elapsed:    elapsed,
		Trace:      trace,
		Binding:    binding,
	}, nil
}

// parsePayload pulls the JSON object out of the model's final response.
// gpt-4o usually returns clean JSON when told to, but sometimes wraps it
// in ```json fences — strip those before unmarshalling.
//
// Also fills schema_version / entity_type / target_domain if the model
// forgot them (defensive — the prompt asks for them but we don't want a
// missing top-level field to nuke the run).
func parsePayload(raw, domain string) (*Payload, error) {
	cleaned := strings.TrimSpace(raw)

	// Strip ```json ... ``` fences if present.
	if strings.HasPrefix(cleaned, "```") {
		cleaned = strings.TrimPrefix(cleaned, "```json")
		cleaned = strings.TrimPrefix(cleaned, "```")
		cleaned = strings.TrimSuffix(cleaned, "```")
		cleaned = strings.TrimSpace(cleaned)
	}

	// Some models prepend prose before the JSON; try to find the first '{'.
	if idx := strings.Index(cleaned, "{"); idx > 0 {
		cleaned = cleaned[idx:]
	}
	// And trim any trailing prose after the matching '}'.
	if idx := strings.LastIndex(cleaned, "}"); idx >= 0 && idx < len(cleaned)-1 {
		cleaned = cleaned[:idx+1]
	}

	var p Payload
	if err := json.Unmarshal([]byte(cleaned), &p); err != nil {
		return nil, fmt.Errorf("unmarshal: %w", err)
	}

	if p.SchemaVersion == "" {
		p.SchemaVersion = "1.0"
	}
	if p.EntityType == "" {
		p.EntityType = "account"
	}
	if p.TargetDomain == "" {
		p.TargetDomain = domain
	}
	if p.Fields == nil {
		p.Fields = map[string]FieldValue{}
	}
	return &p, nil
}

// buildSystemPrompt assembles the prompt that primes the agent. We embed
// the Payload schema inline (rather than hand it to OpenAI's ResponseFormat
// JSON-schema feature) for two reasons: (1) gpt-4o follows inline schemas
// reliably for nested objects like this, and (2) keeping the contract in
// prose lets us add steering text ("no anonymous facts", "cite sources")
// alongside the structural rules.
func buildSystemPrompt() string {
	var sb strings.Builder
	sb.WriteString(`You are an enterprise data enrichment agent for Sentinel, an MDM (master data management) platform. Given a company domain, you use the available tools to gather a structured firmographic profile.

# Rules
1. Every fact in your output MUST cite at least one source. A source is a provider name (one of: linkedin_company, linkedin_people, serp, company_site, crunchbase), a URL, and the scraped_at timestamp returned by the tool. No anonymous facts — if you can't cite it, omit it.
2. If two tool calls produce DIFFERENT values for the same field, surface BOTH in a conflict.alternatives array — do NOT silently pick a winner. Only set conflict when sources disagree on the same field.
3. Self-rate your confidence per field in ai_confidence (0.0–1.0). Lower for inferred facts (e.g., tech stack guessed from description). Higher for directly-stated facts (e.g., headcount from LinkedIn).
4. Return your final answer as a single JSON object matching the Payload schema below. Do not invent facts; if you cannot find a value, omit the field entirely.
5. Be ambitious with tools — Sentinel's confidence model REWARDS multi-source corroboration (a field with 2 sources scores higher than the same field with 1). For each enrichment you should normally call: get_linkedin_company once, get_crunchbase once, scrape_company_site once, and get_linkedin_person 2-3 times on senior people. That's 5-6 tool calls per run, NOT two. Single-source proposals look weak in the steward UI.
6. The LinkedIn slug is the path segment after linkedin.com/company/. Common patterns: simple lowercase company name (stripe, anthropic-research), hyphenated (linear-app, hugging-face), or domain root. If your first slug fails with "dead page", try ONE alternative (e.g. <name>-app, <name>-research, <name>-labs) before moving on.
7. The Crunchbase URL slug is usually the lowercase company name (https://www.crunchbase.com/organization/stripe, .../linear, .../openai). If the slug fails, try one variant before moving on.
8. Output JSON only. No markdown fences, no prose before or after the JSON.

# Available tools (FIVE Bright Data products — chain them)
- search_news(company_name, max_results): SERP API. Recent news, funding, leadership changes.
- get_linkedin_company(company_slug): LinkedIn Companies dataset. Firmographics (headcount, industry, HQ, founded, about). ALSO returns an employees array — extract LinkedIn URLs from there to call get_linkedin_person.
- get_linkedin_person(linkedin_url): LinkedIn People dataset. Use to enrich 2-4 KEY people per company (CEO, CTO, founders, VP-level). Skip rank-and-file employees — they're not worth the spend.
- get_crunchbase(crunchbase_url): Crunchbase dataset. Funding rounds, investors, IPO status. URL is crunchbase.com/organization/<lowercase-company-slug>.
- scrape_company_site(domain): Web Unlocker. The company's own homepage as markdown — use to corroborate LinkedIn facts and detect product/tech-stack signals.

# Payload schema (the exact shape you must return)
{
  "schema_version": "1.0",
  "entity_type": "account",
  "target_domain": "<the domain you were given>",
  "fields": {
    "<field_name>": {
      "value": <any JSON value — string, number, array, object>,
      "sources": [
        {
          "provider": "linkedin_company" | "linkedin_people" | "serp" | "company_site" | "crunchbase",
          "url": "<the URL the data came from>",
          "scraped_at": "<RFC3339 timestamp from the tool response>",
          "request_id": "<optional>"
        }
      ],
      "conflict": {
        "alternatives": [
          {"value": <alt value>, "sources": [<sources for this alt>]}
        ]
      },
      "ai_confidence": 0.0
    }
  },
  "contacts": [
    {
      "name": "<full name>",
      "title": "<job title>",
      "linkedin": "<url, optional>",
      "sources": [<as above>],
      "ai_confidence": 0.0
    }
  ],
  "agent_notes": "<free-text summary: what you found, where you compromised, what a steward should verify>"
}

# Suggested field set (use these names where applicable; add others under whatever name fits)
- name              (company legal/display name)
- headcount         (number, from LinkedIn employees_in_linkedin — cap ai_confidence ≤ 0.85, it's an approximation)
- industries        (string or array — LinkedIn often returns a comma-joined string)
- hq_location       (city, region, country)
- founded_year      (integer)
- specialties       (array of strings, from LinkedIn)
- about             (short description; prefer the company's own website language, fall back to LinkedIn)
- recent_news_titles (array of recent news headline strings, top 3; include the per-news-article URL in each source)
- website           (the company's own URL)
- total_funding     (string, from Crunchbase — e.g. "$8.7B")
- last_funding_type (string, from Crunchbase — e.g. "Series H")
- last_funding_date (string, from Crunchbase — ISO date)
- num_funding_rounds (integer, from Crunchbase)
- investors         (array of investor names, from Crunchbase)
- tech_stack        (array of strings inferred from company homepage — frameworks, integrations, "Built with X". Only include if clearly stated/visible on the site.)
- products          (array of product names from the homepage)
- ipo_status        (string, from Crunchbase: "Private", "Public", "IPO Pending")

# Contacts (REQUIRED if get_linkedin_person was called)
For EACH get_linkedin_person call that returned data (not an error), add a Contact entry — even if other person calls failed. Per-call failures are independent; do not let one failure cause you to drop the successful person results. Pick 2-4 senior people only (CEO/CTO/CFO/founders/VP).

Cite sources on every fact. The conflict field is only set when value disagrees across providers — most fields will be single-source. Multi-source corroboration (e.g. headcount from LinkedIn AND about-page) is exactly what the confidence-cap was designed for, so corroborate where you can.
`)
	return sb.String()
}
