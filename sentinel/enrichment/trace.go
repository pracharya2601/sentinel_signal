// Agent trace — a step-by-step record of what the enrichment agent did.
//
// The orchestrator collects one TraceStep per Bright Data tool call (plus a
// terminal "synthesize" step) as the OpenAI tool-use loop runs. The trace is
// returned on the POST /enrich response so the steward UI can replay the
// agent's reasoning live ("searching news → fetching LinkedIn → synthesizing
// proposal"). It is real data — the actual calls that happened, with real
// per-step durations and result summaries — not a scripted animation.
//
// See HACKATHON-PITCH.md §10 (0:15–0:35, "Real-time trace shows in the UI:
// Claude calling Bright Data tools"). Nothing here is persisted; the trace
// is an observability surface for the live-enrich panel only.
package enrichment

import (
	"encoding/json"
	"fmt"
	"strings"
)

// TraceStep is one observable action in the enrichment run. Tool steps map
// 1:1 to a Bright Data call; the final step (Tool == "synthesize") marks the
// agent composing its Payload.
type TraceStep struct {
	Seq        int    `json:"seq"`         // 1-based order across the whole run
	Iteration  int    `json:"iteration"`   // which LLM round-trip emitted this
	Tool       string `json:"tool"`        // raw tool name, or "synthesize"
	Provider   string `json:"provider"`    // human Bright Data product label
	Label      string `json:"label"`       // the target (company, slug, url, domain)
	Summary    string `json:"summary"`     // short result description
	Status     string `json:"status"`      // "ok" | "error"
	DurationMs int64  `json:"duration_ms"` // wall time for this step
}

// toolProvider maps a tool name to the Bright Data product label the demo
// wants to surface. Keeping the "Bright Data ·" prefix makes the sponsor
// integration legible at a glance in the trace UI.
func toolProvider(tool string) string {
	switch tool {
	case "search_news":
		return "Bright Data · SERP API"
	case "get_linkedin_company":
		return "Bright Data · LinkedIn Company"
	case "get_linkedin_person":
		return "Bright Data · LinkedIn People"
	case "get_crunchbase":
		return "Bright Data · Crunchbase"
	case "scrape_company_site":
		return "Bright Data · Web Unlocker"
	default:
		return "Bright Data"
	}
}

// buildTraceStep turns one executed tool call into a TraceStep by parsing the
// raw args (for a human label) and the result JSON (for a short summary +
// ok/error status). Robust to unknown shapes — falls back to generic text.
func buildTraceStep(seq, iteration int, tool, argsJSON, resultJSON string, durationMs int64) TraceStep {
	step := TraceStep{
		Seq:        seq,
		Iteration:  iteration,
		Tool:       tool,
		Provider:   toolProvider(tool),
		Label:      traceLabel(tool, argsJSON),
		Status:     "ok",
		DurationMs: durationMs,
	}

	// Inspect the result for an error envelope (executeTool returns
	// {"error": "..."} on failure) or a per-tool success summary.
	var generic map[string]json.RawMessage
	if err := json.Unmarshal([]byte(resultJSON), &generic); err != nil {
		step.Summary = "completed"
		return step
	}
	if rawErr, ok := generic["error"]; ok {
		var msg string
		_ = json.Unmarshal(rawErr, &msg)
		step.Status = "error"
		step.Summary = trimSummary(msg)
		return step
	}
	step.Summary = traceSummary(tool, generic)
	return step
}

// traceLabel pulls the human-meaningful target out of the tool arguments.
func traceLabel(tool, argsJSON string) string {
	var args map[string]any
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return ""
	}
	pick := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := args[k]; ok {
				if s, ok := v.(string); ok && s != "" {
					return s
				}
			}
		}
		return ""
	}
	switch tool {
	case "search_news":
		return pick("company_name")
	case "get_linkedin_company":
		return pick("company_slug")
	case "get_linkedin_person":
		return lastURLSegment(pick("linkedin_url"))
	case "get_crunchbase":
		return lastURLSegment(pick("crunchbase_url"))
	case "scrape_company_site":
		return pick("domain")
	default:
		return ""
	}
}

// traceSummary produces a one-line result description per tool from the parsed
// result envelope. Kept defensive: any missing key degrades to generic text.
func traceSummary(tool string, result map[string]json.RawMessage) string {
	switch tool {
	case "search_news":
		var arr []json.RawMessage
		if raw, ok := result["results"]; ok {
			_ = json.Unmarshal(raw, &arr)
		}
		return fmt.Sprintf("%d articles", len(arr))
	case "get_linkedin_company":
		return "firmographics loaded"
	case "get_linkedin_person":
		return "profile loaded"
	case "get_crunchbase":
		return "funding loaded"
	case "scrape_company_site":
		var md string
		if raw, ok := result["markdown"]; ok {
			_ = json.Unmarshal(raw, &md)
		}
		kb := (len(md) + 512) / 1024
		if kb < 1 {
			kb = 1
		}
		return fmt.Sprintf("%dKB homepage", kb)
	default:
		return "completed"
	}
}

// lastURLSegment returns the final non-empty path segment of a URL/slug, so a
// LinkedIn profile URL renders as "patrickcollison" not the full address.
func lastURLSegment(s string) string {
	s = strings.TrimRight(s, "/")
	if s == "" {
		return ""
	}
	parts := strings.Split(s, "/")
	return parts[len(parts)-1]
}

// trimSummary bounds an error/summary string so the trace UI never overflows.
func trimSummary(s string) string {
	s = strings.TrimSpace(s)
	const max = 120
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}
