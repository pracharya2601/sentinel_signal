// Grounded agent chat — the floating "Ask SentinelSignal" surface.
//
// Where /ask grounds on ONE company (caller supplies the domain), /agent/chat
// is the conversational, whole-record surface: the user asks in natural
// language with no account picker, and the assistant answers grounded across
// the ENTIRE governed memory — a compact digest of every account on file,
// plus the full sourced fact bundle for any company the question names.
//
// Same governance contract as /ask: answer ONLY from governed facts, cite the
// exact facts used, and refuse cleanly when the record doesn't cover it — it
// never fills a gap with open-web guesses. This is the theme made tangible:
// one chat box that recalls instead of hallucinating.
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

// ChatTurn is one prior message in the conversation (lightweight multi-turn:
// the client replays recent turns; nothing is persisted server-side).
type ChatTurn struct {
	Role    string `json:"role"` // "user" | "assistant"
	Content string `json:"content"`
}

// AgentChatRequest is the POST /agent/chat body.
type AgentChatRequest struct {
	Question string     `json:"question"`
	History  []ChatTurn `json:"history,omitempty"`
}

// AccountRef names a governed company the answer drew on.
type AccountRef struct {
	Domain string `json:"domain"`
	Name   string `json:"name"`
}

// ChatCitation is one governed fact the assistant cited, tagged with its
// company so the UI can attribute each claim.
type ChatCitation struct {
	Domain string      `json:"domain"`
	Name   string      `json:"name"`
	Fact   ContextFact `json:"fact"`
}

// AgentChatResponse is the grounded reply plus its evidence trail.
type AgentChatResponse struct {
	Question        string         `json:"question"`
	Answer          string         `json:"answer"`
	Grounded        bool           `json:"grounded"`
	Refused         bool           `json:"refused"`
	Provider        string         `json:"provider"`
	AccountsUsed    []AccountRef   `json:"accounts_used"`
	Citations       []ChatCitation `json:"citations"`
	Caveats         string         `json:"caveats,omitempty"`
	FactsConsidered int            `json:"facts_considered"`
}

// AgentChat answers a natural-language question grounded across the whole
// governed record.
//
//encore:api public method=POST path=/agent/chat
func (s *Service) AgentChat(ctx context.Context, req *AgentChatRequest) (*AgentChatResponse, error) {
	if req == nil || strings.TrimSpace(req.Question) == "" {
		return nil, fmt.Errorf("question is required")
	}
	question := strings.TrimSpace(req.Question)
	provider := s.memory.Provider()

	resp := &AgentChatResponse{
		Question:     question,
		Provider:     provider,
		AccountsUsed: []AccountRef{},
		Citations:    []ChatCitation{},
	}

	// 1. Load the lightweight digest of every account on file.
	all, err := loadAccountDigest(ctx)
	if err != nil {
		return nil, fmt.Errorf("agent chat: load digest: %w", err)
	}
	if len(all) == 0 {
		resp.Refused = true
		resp.Answer = "There are no governed records yet, so I can't answer anything from memory. Enrich and approve a company first."
		return resp, nil
	}

	// 2. Resolve which companies the question names → load their full sourced
	//    bundles. Cross-account questions ("which accounts are stale?") match
	//    nothing and lean on the digest alone.
	matchedDomains := matchAccounts(question, all)
	factIndex := map[string]ChatCitation{} // "domain|field" → citation
	factsConsidered := 0
	for _, dom := range matchedDomains {
		ac, err := buildAgentContext(ctx, sentinelDB, dom, provider)
		if err != nil || !ac.Found {
			continue
		}
		resp.AccountsUsed = append(resp.AccountsUsed, AccountRef{Domain: ac.Domain, Name: ac.Name})
		for _, f := range ac.Facts {
			factIndex[dom+"|"+f.Field] = ChatCitation{Domain: dom, Name: ac.Name, Fact: f}
			factsConsidered++
		}
	}
	if factsConsidered == 0 {
		factsConsidered = len(all)
	}
	resp.FactsConsidered = factsConsidered

	// 3. Render the knowledge base and ask the model, grounded.
	kb := buildKnowledgeBase(all, matchedDomains, factIndex)
	answer, err := s.llm.AnswerGroundedChat(ctx, kb, req.History, question)
	if err != nil {
		return nil, fmt.Errorf("agent chat: grounded answer: %w", err)
	}

	resp.Answer = answer.Answer
	resp.Caveats = answer.Caveats
	resp.Refused = !answer.Sufficient
	resp.Grounded = answer.Sufficient

	// Resolve the model's cited fact ids back to governed facts.
	for _, id := range answer.CitedFacts {
		if cit, ok := factIndex[id]; ok {
			resp.Citations = append(resp.Citations, cit)
		}
	}
	// If the model named accounts we didn't pre-match, surface them too.
	nameByDomain := map[string]string{}
	for _, a := range all {
		nameByDomain[a.domain] = a.name
	}
	have := map[string]bool{}
	for _, a := range resp.AccountsUsed {
		have[a.Domain] = true
	}
	for _, dom := range answer.AccountsUsed {
		if !have[dom] {
			if name, ok := nameByDomain[dom]; ok {
				resp.AccountsUsed = append(resp.AccountsUsed, AccountRef{Domain: dom, Name: name})
				have[dom] = true
			}
		}
	}

	rlog.Info("agent chat answered",
		"grounded", resp.Grounded, "refused", resp.Refused,
		"accounts_used", len(resp.AccountsUsed), "citations", len(resp.Citations))
	return resp, nil
}

// acctLite is one row of the all-accounts digest.
type acctLite struct {
	domain    string
	name      string
	headcount string
	hq        string
	ageDays   int
	stale     bool
}

func loadAccountDigest(ctx context.Context) ([]acctLite, error) {
	rows, err := sentinelDB.Query(ctx, `
		SELECT domain, name,
		       COALESCE(data->>'headcount',''),
		       COALESCE(data->>'hq_location',''),
		       updated_at
		FROM accounts_golden
		ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []acctLite
	for rows.Next() {
		var (
			a   acctLite
			upd time.Time
		)
		if err := rows.Scan(&a.domain, &a.name, &a.headcount, &a.hq, &upd); err != nil {
			return nil, err
		}
		a.ageDays = int(time.Since(upd).Hours() / 24)
		a.stale = a.ageDays >= stalenessWindowDays
		out = append(out, a)
	}
	return out, rows.Err()
}

// matchAccounts returns the domains of companies named in the question (by
// company name or domain root). Capped to keep the grounding prompt tight.
func matchAccounts(question string, all []acctLite) []string {
	q := strings.ToLower(question)
	var matched []string
	for _, a := range all {
		name := strings.ToLower(strings.TrimSpace(a.name))
		root := domainRoot(a.domain)
		if name != "" && len(name) >= 3 && strings.Contains(q, name) {
			matched = append(matched, a.domain)
			continue
		}
		if root != "" && len(root) >= 3 && strings.Contains(q, root) {
			matched = append(matched, a.domain)
		}
	}
	if len(matched) > 5 {
		matched = matched[:5]
	}
	return matched
}

// domainRoot returns the first label of a domain ("notion.com" → "notion").
func domainRoot(domain string) string {
	d := strings.ToLower(strings.TrimSpace(domain))
	if i := strings.IndexByte(d, '.'); i > 0 {
		return d[:i]
	}
	return d
}

// buildKnowledgeBase renders the grounding context: a one-line digest of every
// company, then the full sourced facts (with citable ids) for the companies
// the question named.
func buildKnowledgeBase(all []acctLite, matched []string, factIndex map[string]ChatCitation) string {
	matchedSet := map[string]bool{}
	for _, d := range matched {
		matchedSet[d] = true
	}

	var b strings.Builder
	b.WriteString("GOVERNED MASTER DATA — your ONLY source of truth.\n\n")
	fmt.Fprintf(&b, "# Companies on file (%d):\n", len(all))
	for _, a := range all {
		fresh := fmt.Sprintf("verified %dd ago", a.ageDays)
		if a.stale {
			fresh += " [STALE]"
		}
		hc := a.headcount
		if hc == "" {
			hc = "?"
		}
		hq := a.hq
		if hq == "" {
			hq = "?"
		}
		fmt.Fprintf(&b, "- %s (%s) — headcount %s, HQ %s; %s\n", a.name, a.domain, hc, hq, fresh)
	}

	if len(factIndex) > 0 {
		b.WriteString("\n# Detailed governed facts for the companies referenced in the question:\n")
		b.WriteString("(cite a fact by its [id]; each id is \"domain|field\")\n")
		// Group facts by domain for readability.
		byDomain := map[string][]ChatCitation{}
		order := []string{}
		for _, cit := range factIndex {
			if _, ok := byDomain[cit.Domain]; !ok {
				order = append(order, cit.Domain)
			}
			byDomain[cit.Domain] = append(byDomain[cit.Domain], cit)
		}
		for _, dom := range order {
			cits := byDomain[dom]
			fmt.Fprintf(&b, "\n## %s (%s)\n", cits[0].Name, dom)
			for _, cit := range cits {
				f := cit.Fact
				providers := make([]string, 0, len(f.Sources))
				for _, s := range f.Sources {
					providers = append(providers, s.Provider)
				}
				src := "no source on record"
				if len(providers) > 0 {
					src = strings.Join(providers, ", ")
				}
				lc := ""
				if f.LowConfidence {
					lc = " [low_confidence]"
				}
				fmt.Fprintf(&b, "- %s = %s (confidence %.2f%s; sources: %s) [id %s|%s]\n",
					f.Field, compactValue(f.Value), f.Confidence, lc, src, dom, f.Field)
			}
		}
	}
	return b.String()
}

// chatGroundedAnswer is the parsed model reply for the chat surface.
type chatGroundedAnswer struct {
	Answer       string   `json:"answer"`
	CitedFacts   []string `json:"cited_facts"`
	AccountsUsed []string `json:"accounts_used"`
	Sufficient   bool     `json:"sufficient"`
	Caveats      string   `json:"caveats"`
}

const chatSystemPrompt = `You are SentinelSignal's grounded assistant. You answer questions about companies using ONLY a governed master-data knowledge base provided to you — verified, human-approved facts, each with a confidence score and sources.

HARD RULES:
1. Use ONLY the governed facts in the knowledge base. NEVER use outside or prior knowledge about any company, even if you think you know the answer.
2. Cite every detailed fact you rely on by its exact [id] ("domain|field") in cited_facts, and list the domains you used in accounts_used.
3. The one-line company digest is enough for coverage/aggregate questions (e.g. "which companies are stale?", "who has the largest headcount?") — answer those from the digest and set sufficient=true.
4. If the knowledge base does not contain enough information to answer, set sufficient=false and say plainly what's missing — do NOT guess.
5. If a fact is marked [low_confidence] or a record is [STALE], note it in caveats.
6. Be concise and concrete. This is a chat — answer the current question, using the prior turns only for context (e.g. pronouns/follow-ups).

Respond with a single JSON object and nothing else:
{
  "answer": "<grounded answer, or a clear statement of what's missing>",
  "cited_facts": ["<domain|field ids you used>"],
  "accounts_used": ["<domains you used>"],
  "sufficient": <true if the knowledge base answered it, false otherwise>,
  "caveats": "<staleness/confidence notes, or empty string>"
}`

// AnswerGroundedChat runs one constrained completion over the whole-record
// knowledge base, replaying recent history for conversational continuity.
func (l *LLMClient) AnswerGroundedChat(ctx context.Context, kb string, history []ChatTurn, question string) (*chatGroundedAnswer, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	msgs := []openai.ChatCompletionMessageParamUnion{openai.SystemMessage(chatSystemPrompt)}

	// Replay up to the last 8 turns for context. Assistant turns are the plain
	// answer text the client stored, not JSON.
	if len(history) > 8 {
		history = history[len(history)-8:]
	}
	for _, t := range history {
		switch strings.ToLower(t.Role) {
		case "assistant":
			msgs = append(msgs, openai.AssistantMessage(t.Content))
		default:
			msgs = append(msgs, openai.UserMessage(t.Content))
		}
	}

	userPrompt := kb + "\n\nCURRENT QUESTION: " + question + "\n"
	msgs = append(msgs, openai.UserMessage(userPrompt))

	resp, err := l.client.Chat.Completions.New(ctx, openai.ChatCompletionNewParams{
		Model:    l.model,
		Messages: msgs,
	})
	if err != nil {
		return nil, fmt.Errorf("openai chat call: %w", err)
	}
	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("openai chat: no choices")
	}

	text := strings.TrimSpace(resp.Choices[0].Message.Content)
	parsed, err := parseChatGroundedJSON(text)
	if err != nil {
		rlog.Warn("agent chat: model returned non-JSON, using raw text", "err", err.Error())
		return &chatGroundedAnswer{Answer: text, Sufficient: true}, nil
	}
	return parsed, nil
}

func parseChatGroundedJSON(text string) (*chatGroundedAnswer, error) {
	start := strings.IndexByte(text, '{')
	end := strings.LastIndexByte(text, '}')
	if start < 0 || end < 0 || end <= start {
		return nil, fmt.Errorf("no JSON object found")
	}
	var ga chatGroundedAnswer
	if err := json.Unmarshal([]byte(text[start:end+1]), &ga); err != nil {
		return nil, fmt.Errorf("unmarshal chat answer: %w", err)
	}
	return &ga, nil
}
