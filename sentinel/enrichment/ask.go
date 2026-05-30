// Grounded answering — the demo that makes "Data for Agents" tangible.
//
// POST /ask takes a natural-language question about a company and answers it
// using ONLY the governed context bundle (buildAgentContext). The system
// prompt forbids outside knowledge: the model must answer from the supplied
// facts, cite the fields it used, and say "I don't have that" rather than
// guess. When there is no governed record at all, we short-circuit to a
// refusal WITHOUT calling the model — absence of governed memory is the
// answer, and burning an LLM call to confabulate would defeat the point.
//
// This is the governance money-shot: the same agent that would hallucinate
// off the open web instead answers grounded, sourced, and refuses cleanly.
package enrichment

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"encore.dev/rlog"

	"github.com/openai/openai-go"
)

// AskRequest is the POST /ask body. Domain selects which governed record to
// ground on; Question is the agent/user's natural-language query.
type AskRequest struct {
	Domain   string `json:"domain"`
	Question string `json:"question"`
}

// AskResponse is the grounded answer plus the evidence trail. Grounded=true
// means the answer came from governed facts; Refused=true means we declined to
// answer (no record, or the model judged the facts insufficient).
type AskResponse struct {
	Domain   string `json:"domain"`
	Question string `json:"question"`
	Answer   string `json:"answer"`

	Grounded bool `json:"grounded"`
	Refused  bool `json:"refused"`
	// Provider names the memory backend the context came from.
	Provider string `json:"provider"`

	// Citations are the governed facts the model reported using — each with
	// its value and sources, so the answer is fully traceable.
	Citations []ContextFact `json:"citations"`
	// Caveats surfaces the model's own hedges (e.g. "headcount is stale").
	Caveats string `json:"caveats,omitempty"`

	// StaleWarning is set when the grounding record is past its SLA — the
	// agent answered, but the human should know the memory is aging.
	StaleWarning bool   `json:"stale_warning"`
	VerifiedAt   string `json:"verified_at,omitempty"`
	AgeDays      int    `json:"age_days"`

	// FactsConsidered is how many governed facts were available to ground on.
	FactsConsidered int `json:"facts_considered"`
}

// Ask answers a question grounded in a company's governed context. The
// retrieval (buildAgentContext) is real; the synthesis is one gpt-4o call
// constrained to the supplied facts.
//
//encore:api public method=POST path=/ask
func (s *Service) Ask(ctx context.Context, req *AskRequest) (*AskResponse, error) {
	if req == nil || strings.TrimSpace(req.Domain) == "" || strings.TrimSpace(req.Question) == "" {
		return nil, fmt.Errorf("domain and question are required")
	}
	domain := strings.TrimSpace(req.Domain)
	question := strings.TrimSpace(req.Question)

	ac, err := buildAgentContext(ctx, sentinelDB, domain, s.memory.Provider())
	if err != nil {
		return nil, fmt.Errorf("ask: build context: %w", err)
	}

	resp := &AskResponse{
		Domain:          domain,
		Question:        question,
		Provider:        ac.Provider,
		VerifiedAt:      ac.VerifiedAt,
		AgeDays:         ac.AgeDays,
		StaleWarning:    ac.Stale,
		FactsConsidered: len(ac.Facts),
		Citations:       []ContextFact{},
	}

	// No governed record → refuse without calling the model. This is the
	// point: an agent with no memory of X does not invent X.
	if !ac.Found || len(ac.Facts) == 0 {
		resp.Refused = true
		resp.Grounded = false
		resp.Answer = fmt.Sprintf(
			"I don't have a governed record for %q, so I won't guess. Enrich this account first and a steward will promote the facts — then I can answer with sources.",
			domain,
		)
		return resp, nil
	}

	grounded, err := s.llm.AnswerGrounded(ctx, ac, question)
	if err != nil {
		return nil, fmt.Errorf("ask: grounded answer: %w", err)
	}

	resp.Answer = grounded.Answer
	resp.Caveats = grounded.Caveats
	resp.Refused = !grounded.Sufficient
	resp.Grounded = grounded.Sufficient

	// Resolve the model's cited field names back to the governed facts so the
	// UI can show the exact value + sources behind each claim.
	byField := make(map[string]ContextFact, len(ac.Facts))
	for _, f := range ac.Facts {
		byField[f.Field] = f
	}
	for _, name := range grounded.CitedFields {
		if f, ok := byField[name]; ok {
			resp.Citations = append(resp.Citations, f)
		}
	}

	rlog.Info("ask answered",
		"domain", domain,
		"grounded", resp.Grounded,
		"refused", resp.Refused,
		"citations", len(resp.Citations),
		"stale", resp.StaleWarning,
	)
	return resp, nil
}

// groundedAnswer is the parsed JSON the model returns. Kept internal to ask.go.
type groundedAnswer struct {
	Answer      string   `json:"answer"`
	CitedFields []string `json:"cited_fields"`
	Sufficient  bool     `json:"sufficient"`
	Caveats     string   `json:"caveats"`
}

// askSystemPrompt is the grounding contract. The hard rules are the whole
// product: answer ONLY from provided facts, cite them, refuse cleanly.
const askSystemPrompt = `You are a GTM/RevOps research assistant answering questions about a company.

You are given a set of GOVERNED FACTS — verified, human-approved facts from a master data system, each with a confidence score and the sources it came from. These facts are your ONLY source of truth.

HARD RULES:
1. Answer using ONLY the governed facts provided. Do NOT use any outside or prior knowledge about the company, even if you think you know the answer.
2. Cite every fact you rely on by its exact "field" name in cited_fields.
3. If the governed facts do not contain enough information to answer, set "sufficient" to false and say plainly what is missing — do NOT fill the gap with a guess.
4. If a fact you use is marked "low_confidence" or the record is marked stale, note that in "caveats".
5. Be concise and concrete. Prefer the governed value over hedging.

Respond with a single JSON object and nothing else:
{
  "answer": "<your grounded answer, or a clear statement of what's missing>",
  "cited_fields": ["<field names you used>"],
  "sufficient": <true if the facts answered the question, false otherwise>,
  "caveats": "<staleness/confidence warnings, or empty string>"
}`

// AnswerGrounded runs a single constrained gpt-4o completion over the governed
// facts. Method on LLMClient so it shares the configured OpenAI client.
func (l *LLMClient) AnswerGrounded(ctx context.Context, ac *AgentContext, question string) (*groundedAnswer, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	userPrompt := buildGroundingPrompt(ac, question)

	resp, err := l.client.Chat.Completions.New(ctx, openai.ChatCompletionNewParams{
		Model: l.model,
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.SystemMessage(askSystemPrompt),
			openai.UserMessage(userPrompt),
		},
	})
	if err != nil {
		return nil, fmt.Errorf("openai ask call: %w", err)
	}
	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("openai ask: no choices")
	}

	text := strings.TrimSpace(resp.Choices[0].Message.Content)
	parsed, err := parseGroundedJSON(text)
	if err != nil {
		// Defensive fallback: if the model didn't emit clean JSON, surface its
		// raw text as the answer rather than failing the request.
		rlog.Warn("ask: model returned non-JSON, using raw text", "err", err.Error())
		return &groundedAnswer{Answer: text, Sufficient: true}, nil
	}
	return parsed, nil
}

// buildGroundingPrompt renders the context bundle into a compact prompt. We
// send only what the model needs to reason and cite: field, value, confidence,
// staleness, and source providers (not full URLs — those stay in the response
// citations, resolved from the bundle).
func buildGroundingPrompt(ac *AgentContext, question string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Company: %s (%s)\n", ac.Name, ac.Domain)
	fmt.Fprintf(&b, "Record freshness: verified %s (%d days ago)%s\n\n",
		ac.VerifiedAt, ac.AgeDays, staleSuffix(ac.Stale))
	b.WriteString("GOVERNED FACTS:\n")
	for _, f := range ac.Facts {
		providers := make([]string, 0, len(f.Sources))
		for _, s := range f.Sources {
			providers = append(providers, s.Provider)
		}
		srcLabel := "no source on record"
		if len(providers) > 0 {
			srcLabel = strings.Join(providers, ", ")
		}
		lc := ""
		if f.LowConfidence {
			lc = " [low_confidence]"
		}
		fmt.Fprintf(&b, "- %s = %s (confidence %.2f%s; sources: %s)\n",
			f.Field, compactValue(f.Value), f.Confidence, lc, srcLabel)
	}
	fmt.Fprintf(&b, "\nQUESTION: %s\n", question)
	return b.String()
}

func staleSuffix(stale bool) string {
	if stale {
		return " — STALE, past the re-verification window"
	}
	return ""
}

// compactValue renders a RawMessage value as a short human string for the
// prompt. Reuses the same flattening intent as the UI's formatFieldValue.
func compactValue(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "(empty)"
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return string(raw)
	}
	switch t := v.(type) {
	case string:
		return t
	case float64:
		// Trim trailing .0 for whole numbers.
		if t == float64(int64(t)) {
			return fmt.Sprintf("%d", int64(t))
		}
		return fmt.Sprintf("%g", t)
	case bool:
		return fmt.Sprintf("%v", t)
	case []any:
		parts := make([]string, 0, len(t))
		for _, e := range t {
			parts = append(parts, fmt.Sprintf("%v", e))
		}
		return strings.Join(parts, ", ")
	default:
		out, _ := json.Marshal(v)
		return string(out)
	}
}

// parseGroundedJSON extracts the JSON object from the model's reply. Tolerates
// markdown fences or leading prose by slicing to the outermost braces.
func parseGroundedJSON(text string) (*groundedAnswer, error) {
	start := strings.IndexByte(text, '{')
	end := strings.LastIndexByte(text, '}')
	if start < 0 || end < 0 || end <= start {
		return nil, fmt.Errorf("no JSON object found")
	}
	var ga groundedAnswer
	if err := json.Unmarshal([]byte(text[start:end+1]), &ga); err != nil {
		return nil, fmt.Errorf("unmarshal grounded answer: %w", err)
	}
	return &ga, nil
}
