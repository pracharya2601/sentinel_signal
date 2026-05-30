// OpenAI tool-use loop for Sentinel enrichment.
//
// Wraps the official github.com/openai/openai-go SDK. Exposes FIVE tools
// to the model, all backed by BrightDataClient (with its Postgres cache):
//
//  1. search_news              → SERP (Google News)
//  2. get_linkedin_company     → LinkedIn Companies dataset
//  3. get_linkedin_person      → LinkedIn People profile dataset
//  4. get_crunchbase           → Crunchbase Companies dataset
//  5. scrape_company_site      → Web Unlocker (homepage markdown)
//
// The orchestrator now does FIVE Bright Data products in concert — that's
// the Bright Data showcase for the hackathon. Loops at most 8 iterations;
// finalize-nudge at iter 7. Most runs use 3-4 iterations.
//
// Cost note: 5 tools × gpt-4o ≈ $0.12-0.20 per run depending on which
// tools the agent picks. Cache hits zero this out for re-runs. The model
// endpoint is resolved at init via the aiprovider seam (AI/ML API gateway in
// production, OpenAI direct as fallback) — so this per-run cost is a knob we
// can turn by remodel/reprovider, not a hardcoded vendor bill.
//
// Two-tier split (runConversation): the GATHER turns (which Bright Data tool to
// call next) run on the cheap l.routerModel; the single SYNTHESIS call that
// emits the Payload runs on the frontier l.model. Configure a distinct router
// via the LLMRouterModel secret to pay cheap-model rates for the bulk of the
// loop while keeping frontier quality on the output. Unset → single-tier, same
// call count as before.
package enrichment

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"encore.dev/rlog"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/shared"
	"github.com/openai/openai-go/shared/constant"
)

// -----------------------------------------------------------------------------
// Constants
// -----------------------------------------------------------------------------

const (
	// maxIterations caps the tool-use loop. With 5 tools, a typical run
	// is iter 1: get_linkedin_company, search_news (parallel)
	//        iter 2: ingest, then get_linkedin_person × 3, get_crunchbase,
	//                scrape_company_site (parallel)
	//        iter 3: ingest, then finalize.
	// 8 iterations gives recovery budget if a tool fails and the agent
	// needs to retry with a different argument.
	maxIterations = 8

	// finalizeIteration is the iteration at which we inject the
	// "stop calling tools, emit the final Payload" nudge.
	finalizeIteration = 7

	// totalTimeout bounds the entire orchestrator (LLM round-trips + tool
	// calls). With 5 BD tools potentially in parallel, the slowest (LinkedIn
	// People dataset cold) can take 60-90s, so a single iteration can take
	// 90s+; we give a comfortable 300s budget. Cache hits zero this out
	// on the demo path.
	totalTimeout = 300 * time.Second
)

// -----------------------------------------------------------------------------
// LLM client
// -----------------------------------------------------------------------------

// LLMClient is a thin wrapper around the OpenAI SDK that runs the
// tool-use loop and routes tool calls back to BrightDataClient.
type LLMClient struct {
	client openai.Client
	// model is the frontier "synthesis" model — it produces the final Payload
	// JSON and answers /ask. routerModel is the (possibly cheaper) model that
	// drives the tool-routing turns of the gather loop. When the two are equal
	// the loop is single-tier and behaves exactly as before (no extra call).
	model       string
	routerModel string
	bd          *BrightDataClient
}

// NewLLMClient constructs an LLMClient from an already-resolved inference
// client + the two model ids of the tier split. The provider choice (AI/ML API
// gateway vs OpenAI direct) and the tier models are decided once at service
// init via aiprovider.Resolve — see enrichment.go. Keeping that out of this
// file means the tool-use loop is provider-agnostic: it just talks the OpenAI
// chat-completions protocol.
func NewLLMClient(client openai.Client, model, routerModel string, bd *BrightDataClient) *LLMClient {
	if routerModel == "" {
		routerModel = model
	}
	return &LLMClient{
		client:      client,
		model:       model,
		routerModel: routerModel,
		bd:          bd,
	}
}

// -----------------------------------------------------------------------------
// Tool definitions exposed to OpenAI
// -----------------------------------------------------------------------------

// toolDefinitions returns the OpenAI function-calling specs for the two
// tools the agent is allowed to call. Keeping the schemas inline (rather
// than reading from JSON files) makes the contract grep-able from one
// file.
func toolDefinitions() []openai.ChatCompletionToolParam {
	return []openai.ChatCompletionToolParam{
		{
			Type: constant.ValueOf[constant.Function](),
			Function: shared.FunctionDefinitionParam{
				Name:        "search_news",
				Description: openai.String("Search Google News for recent articles about a company. Use this to find funding events, leadership changes, product launches, or controversies. Returns up to max_results news hits with title, link, description, and date."),
				Parameters: shared.FunctionParameters{
					"type": "object",
					"properties": map[string]any{
						"company_name": map[string]any{
							"type":        "string",
							"description": "The company name to search news for (e.g., 'Stripe' or 'Anthropic'). Use the human-readable name, not the domain.",
						},
						"max_results": map[string]any{
							"type":        "integer",
							"description": "Maximum number of news results to return. Recommended: 3-5.",
							"minimum":     1,
							"maximum":     10,
						},
					},
					"required":             []string{"company_name", "max_results"},
					"additionalProperties": false,
				},
			},
		},
		{
			Type: constant.ValueOf[constant.Function](),
			Function: shared.FunctionDefinitionParam{
				Name:        "get_linkedin_company",
				Description: openai.String("Fetch a company's LinkedIn page (firmographics: name, industry, headcount, HQ, founded year, specialties, about text). Also returns an `employees` array with each featured employee's LinkedIn profile URL — use those URLs to call get_linkedin_person on key people. The slug must be the exact URL slug from linkedin.com/company/<slug> — e.g., 'stripe' (NOT 'stripe-payments' which is a dead page). For Anthropic, try 'anthropic-research'. If the first slug fails, try another reasonable variant before giving up."),
				Parameters: shared.FunctionParameters{
					"type": "object",
					"properties": map[string]any{
						"company_slug": map[string]any{
							"type":        "string",
							"description": "The LinkedIn company slug as it appears in the URL (linkedin.com/company/<slug>). No leading slash, no full URL.",
						},
					},
					"required":             []string{"company_slug"},
					"additionalProperties": false,
				},
			},
		},
		{
			Type: constant.ValueOf[constant.Function](),
			Function: shared.FunctionDefinitionParam{
				Name:        "get_linkedin_person",
				Description: openai.String("Fetch a person's LinkedIn profile (name, position, current_company, about, city, country, followers, headline). Pass a single full LinkedIn profile URL (e.g., https://www.linkedin.com/in/patrickcollison/). Source the URLs from the `employees` array returned by get_linkedin_company. Call this 2-4 times per enrichment for the most senior-looking people (CEO, CTO, founders, VPs). Each call costs real money — don't burn calls on rank-and-file employees."),
				Parameters: shared.FunctionParameters{
					"type": "object",
					"properties": map[string]any{
						"linkedin_url": map[string]any{
							"type":        "string",
							"description": "The full LinkedIn profile URL (linkedin.com/in/<slug>/).",
						},
					},
					"required":             []string{"linkedin_url"},
					"additionalProperties": false,
				},
			},
		},
		{
			Type: constant.ValueOf[constant.Function](),
			Function: shared.FunctionDefinitionParam{
				Name:        "get_crunchbase",
				Description: openai.String("Fetch a company's Crunchbase page for funding intelligence (total_funding, last_funding_type, last_funding_date, num_funding_rounds, investors, ipo_status, operating_status). Pass a full Crunchbase company URL like https://www.crunchbase.com/organization/stripe. If you don't know the URL, the org slug is usually the lowercase company name (stripe, openai, anthropic, notion, linear, vercel). Skip this tool for very small companies unlikely to be on Crunchbase."),
				Parameters: shared.FunctionParameters{
					"type": "object",
					"properties": map[string]any{
						"crunchbase_url": map[string]any{
							"type":        "string",
							"description": "Full Crunchbase URL (crunchbase.com/organization/<slug>).",
						},
					},
					"required":             []string{"crunchbase_url"},
					"additionalProperties": false,
				},
			},
		},
		{
			Type: constant.ValueOf[constant.Function](),
			Function: shared.FunctionDefinitionParam{
				Name:        "scrape_company_site",
				Description: openai.String("Fetch the company's homepage as clean markdown via Web Unlocker. Use this to corroborate LinkedIn facts against the company's own assertions, and to detect technical signals (product names, integrations, customer logos, technology stack hints). Returns the raw homepage markdown — parse it yourself for whatever you need. Some sites (e.g. stripe.com) block proxy traffic; if you get an empty-response error, skip and continue without it."),
				Parameters: shared.FunctionParameters{
					"type": "object",
					"properties": map[string]any{
						"domain": map[string]any{
							"type":        "string",
							"description": "The bare domain (e.g. 'linear.app' — no scheme, no path).",
						},
					},
					"required":             []string{"domain"},
					"additionalProperties": false,
				},
			},
		},
	}
}

// -----------------------------------------------------------------------------
// Tool execution
// -----------------------------------------------------------------------------

// executeTool dispatches a single tool call to the BrightDataClient and
// returns a JSON string suitable for the `tool` message content.
//
// We always return JSON (never raw text) so the agent gets a predictable
// shape. Errors are returned as a JSON error object — the agent sees them
// as tool output and can react (try a different slug, give up on news,
// etc.) without us crashing the loop.
func (l *LLMClient) executeTool(ctx context.Context, name string, argsJSON string) string {
	rlog.Info("openai tool call", "tool", name, "args", argsJSON)

	switch name {
	case "search_news":
		var args struct {
			CompanyName string `json:"company_name"`
			MaxResults  int    `json:"max_results"`
		}
		if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
			return toolErrorJSON("invalid arguments: " + err.Error())
		}
		if args.MaxResults <= 0 {
			args.MaxResults = 5
		}
		results, err := l.bd.SearchCompanyNews(ctx, args.CompanyName, args.MaxResults)
		if err != nil {
			return toolErrorJSON("search_news failed: " + err.Error())
		}
		out, _ := json.Marshal(map[string]any{
			"company_name": args.CompanyName,
			"results":      results,
			"scraped_at":   time.Now().UTC().Format(time.RFC3339),
			"provider":     "serp",
		})
		return string(out)

	case "get_linkedin_company":
		var args struct {
			CompanySlug string `json:"company_slug"`
		}
		if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
			return toolErrorJSON("invalid arguments: " + err.Error())
		}
		args.CompanySlug = strings.TrimSpace(args.CompanySlug)
		args.CompanySlug = strings.TrimPrefix(args.CompanySlug, "/")
		args.CompanySlug = strings.TrimPrefix(args.CompanySlug, "company/")
		if args.CompanySlug == "" {
			return toolErrorJSON("company_slug is required")
		}
		company, err := l.bd.GetLinkedInCompany(ctx, args.CompanySlug)
		if err != nil {
			return toolErrorJSON("get_linkedin_company failed: " + err.Error())
		}
		out, _ := json.Marshal(map[string]any{
			"slug":       args.CompanySlug,
			"url":        "https://www.linkedin.com/company/" + args.CompanySlug,
			"company":    company,
			"scraped_at": time.Now().UTC().Format(time.RFC3339),
			"provider":   "linkedin_company",
		})
		return string(out)

	case "get_linkedin_person":
		var args struct {
			LinkedInURL string `json:"linkedin_url"`
		}
		if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
			return toolErrorJSON("invalid arguments: " + err.Error())
		}
		args.LinkedInURL = strings.TrimSpace(args.LinkedInURL)
		if args.LinkedInURL == "" {
			return toolErrorJSON("linkedin_url is required")
		}
		person, err := l.bd.GetLinkedInPerson(ctx, args.LinkedInURL)
		if err != nil {
			return toolErrorJSON("get_linkedin_person failed: " + err.Error())
		}
		out, _ := json.Marshal(map[string]any{
			"url":        args.LinkedInURL,
			"person":     person,
			"scraped_at": time.Now().UTC().Format(time.RFC3339),
			"provider":   "linkedin_people",
		})
		return string(out)

	case "get_crunchbase":
		var args struct {
			CrunchbaseURL string `json:"crunchbase_url"`
		}
		if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
			return toolErrorJSON("invalid arguments: " + err.Error())
		}
		args.CrunchbaseURL = strings.TrimSpace(args.CrunchbaseURL)
		if args.CrunchbaseURL == "" {
			return toolErrorJSON("crunchbase_url is required")
		}
		cb, err := l.bd.GetCrunchbase(ctx, args.CrunchbaseURL)
		if err != nil {
			return toolErrorJSON("get_crunchbase failed: " + err.Error())
		}
		out, _ := json.Marshal(map[string]any{
			"url":        args.CrunchbaseURL,
			"company":    cb,
			"scraped_at": time.Now().UTC().Format(time.RFC3339),
			"provider":   "crunchbase",
		})
		return string(out)

	case "scrape_company_site":
		var args struct {
			Domain string `json:"domain"`
		}
		if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
			return toolErrorJSON("invalid arguments: " + err.Error())
		}
		args.Domain = strings.TrimSpace(args.Domain)
		args.Domain = strings.TrimPrefix(args.Domain, "https://")
		args.Domain = strings.TrimPrefix(args.Domain, "http://")
		args.Domain = strings.TrimSuffix(args.Domain, "/")
		if args.Domain == "" {
			return toolErrorJSON("domain is required")
		}
		md, err := l.bd.ScrapeCompanySite(ctx, args.Domain)
		if err != nil {
			return toolErrorJSON("scrape_company_site failed: " + err.Error())
		}
		// Keep the markdown bounded — the homepage of e.g. linear.app can be
		// 60KB+ and would blow the LLM context if pasted raw. Truncate to a
		// generous prefix that still carries the value props + tech hints.
		const markdownCap = 8000
		if len(md) > markdownCap {
			md = md[:markdownCap] + "\n\n[... truncated, content continues but cut to bound context]"
		}
		out, _ := json.Marshal(map[string]any{
			"domain":     args.Domain,
			"url":        "https://" + args.Domain,
			"markdown":   md,
			"scraped_at": time.Now().UTC().Format(time.RFC3339),
			"provider":   "company_site",
		})
		return string(out)

	default:
		return toolErrorJSON("unknown tool: " + name)
	}
}

// toolErrorJSON formats an error as a JSON object the agent can see and
// reason about. Keep the shape consistent across tools so the model
// learns "oh, errors come back like this".
func toolErrorJSON(msg string) string {
	out, _ := json.Marshal(map[string]any{
		"error": msg,
	})
	return string(out)
}

// -----------------------------------------------------------------------------
// The tool-use loop
// -----------------------------------------------------------------------------

// runConversation executes the two-tier enrichment loop for a given system +
// user message. Returns the final assistant text content (which must contain
// the Payload JSON) and the aggregated token usage.
//
// Two tiers:
//   - GATHER (l.routerModel): the cheap model drives tool selection. It calls
//     Bright Data tools across iterations, accumulating evidence into the
//     message history. It never produces the final Payload.
//   - SYNTHESIS (l.model): once the router stops calling tools (it judges the
//     evidence sufficient) or the gather budget is spent, the frontier model
//     makes one authoritative call that emits the Payload JSON.
//
// When routerModel == model (no cheap tier configured) the split collapses:
// the router's own finalization text is returned directly, so the default path
// makes exactly the same number of calls as before — no regression.
func (l *LLMClient) runConversation(
	ctx context.Context,
	systemPrompt, userPrompt string,
) (finalText string, usage Usage, iterations int, trace []TraceStep, evidence []Evidence, err error) {
	// Bound the whole orchestrator. Tools + the model itself can each
	// stretch — without this cap a stuck agent ties up an Encore worker.
	ctx, cancel := context.WithTimeout(ctx, totalTimeout)
	defer cancel()

	messages := []openai.ChatCompletionMessageParamUnion{
		openai.SystemMessage(systemPrompt),
		openai.UserMessage(userPrompt),
	}
	tools := toolDefinitions()
	twoTier := l.routerModel != l.model

	for i := 1; i <= maxIterations; i++ {
		iterations = i

		// Gather budget exhausted → hand off to the frontier model to
		// synthesize the Payload from whatever evidence we have.
		if i >= finalizeIteration {
			text, u, serr := l.synthesize(ctx, messages, tools, usage)
			return text, u, iterations, trace, evidence, serr
		}

		// Gather turn: the ROUTER model decides which tool (if any) to call.
		params := openai.ChatCompletionNewParams{
			Model:    l.routerModel,
			Messages: messages,
			Tools:    tools,
		}
		rlog.Info("openai gather iteration", "i", i, "router_model", l.routerModel, "messages", len(messages))
		resp, callErr := l.client.Chat.Completions.New(ctx, params)
		if callErr != nil {
			return "", usage, iterations, trace, evidence, fmt.Errorf("openai gather call (iter %d): %w", i, callErr)
		}
		usage.InputTokens += int(resp.Usage.PromptTokens)
		usage.OutputTokens += int(resp.Usage.CompletionTokens)
		usage.TotalTokens += int(resp.Usage.TotalTokens)

		if len(resp.Choices) == 0 {
			return "", usage, iterations, trace, evidence, fmt.Errorf("openai (iter %d): no choices in response", i)
		}
		choice := resp.Choices[0]
		msg := choice.Message

		// If the router emitted tool calls, run them and feed results back.
		if len(msg.ToolCalls) > 0 {
			// Append the assistant's tool-call request as-is — required so
			// the subsequent `tool` messages have a tool_call_id to match.
			messages = append(messages, msg.ToParam())

			// Execute this turn's tool calls CONCURRENTLY. Bright Data dataset
			// calls (esp. get_linkedin_person) can each take 60-140s, and the
			// agent often emits several in one turn — running them in parallel
			// turns a multi-person iteration from sum→max wall time. Each tool
			// is independent (distinct cache keys; the BD client + Postgres
			// pool are concurrency-safe). Results are collected by index so
			// the `tool` messages append in tool_call order (matching their
			// tool_call_ids) and the trace stays deterministically ordered;
			// per-step durations remain real (overlapping) wall times.
			outcomes := make([]struct {
				result string
				step   TraceStep
			}, len(msg.ToolCalls))
			var wg sync.WaitGroup
			for idx := range msg.ToolCalls {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					tc := msg.ToolCalls[idx]
					stepStart := time.Now()
					result := l.executeTool(ctx, tc.Function.Name, tc.Function.Arguments)
					outcomes[idx].result = result
					outcomes[idx].step = buildTraceStep(
						0, i, tc.Function.Name, tc.Function.Arguments,
						result, time.Since(stepStart).Milliseconds(),
					)
				}(idx)
			}
			wg.Wait()

			for idx := range msg.ToolCalls {
				step := outcomes[idx].step
				step.Seq = len(trace) + 1
				trace = append(trace, step)
				messages = append(messages, openai.ToolMessage(outcomes[idx].result, msg.ToolCalls[idx].ID))

				// Retain the raw, successful tool payload for extractive
				// source-binding (sourcebind.go). Errors carry no evidence.
				if step.Status == "ok" {
					if prov := evidenceProvider(msg.ToolCalls[idx].Function.Name); prov != "" {
						evidence = append(evidence, Evidence{Provider: prov, Raw: outcomes[idx].result})
					}
				}
			}
			continue
		}

		// No tool calls → the router judges the evidence sufficient.
		if twoTier {
			// Two-tier: discard the cheap model's draft and let the frontier
			// model produce the authoritative Payload from the same evidence.
			text, u, serr := l.synthesize(ctx, messages, tools, usage)
			return text, u, iterations, trace, evidence, serr
		}

		// Single-tier: the router IS the synthesis model, so its text is the
		// final Payload. Return it directly (no extra call).
		text := strings.TrimSpace(msg.Content)
		if text == "" {
			// Edge case: model returned no content and no tool calls.
			// Most likely it hit the refusal path. Give it one more push if
			// we have budget by falling through to a synthesis call.
			if i < maxIterations {
				messages = append(messages, msg.ToParam())
				text, u, serr := l.synthesize(ctx, messages, tools, usage)
				return text, u, iterations, trace, evidence, serr
			}
			return "", usage, iterations, trace, evidence, fmt.Errorf("openai (iter %d): empty content with no tool calls; finish_reason=%s", i, choice.FinishReason)
		}
		return text, usage, iterations, trace, evidence, nil
	}

	return "", usage, iterations, trace, evidence, fmt.Errorf("openai loop exhausted after %d iterations without finalization", maxIterations)
}

// synthesize runs the single, authoritative SYNTHESIS call with the frontier
// model (l.model). It appends a finalize nudge and suppresses tool calls via
// tool_choice=none, so the model must emit the Payload JSON from the evidence
// already in the message history. Called when the gather phase hands off
// (router done) or when the gather budget is exhausted. Returns the updated
// token usage so the caller can plumb it through.
func (l *LLMClient) synthesize(
	ctx context.Context,
	messages []openai.ChatCompletionMessageParamUnion,
	tools []openai.ChatCompletionToolParam,
	usage Usage,
) (string, Usage, error) {
	msgs := append(messages,
		openai.SystemMessage(
			"You have enough information. Return the final Payload JSON now without calling more tools. Output JSON only — no prose, no markdown fences.",
		),
	)
	params := openai.ChatCompletionNewParams{
		Model:    l.model,
		Messages: msgs,
		Tools:    tools,
		// tool_choice=none forces the model to emit text even though the tool
		// definitions are still present for context.
		ToolChoice: openai.ChatCompletionToolChoiceOptionUnionParam{
			OfAuto: openai.String("none"),
		},
	}

	rlog.Info("openai synthesis", "synth_model", l.model, "messages", len(msgs))
	resp, err := l.client.Chat.Completions.New(ctx, params)
	if err != nil {
		return "", usage, fmt.Errorf("openai synthesis call: %w", err)
	}
	usage.InputTokens += int(resp.Usage.PromptTokens)
	usage.OutputTokens += int(resp.Usage.CompletionTokens)
	usage.TotalTokens += int(resp.Usage.TotalTokens)
	if len(resp.Choices) == 0 {
		return "", usage, fmt.Errorf("openai synthesis: no choices in response")
	}

	text := strings.TrimSpace(resp.Choices[0].Message.Content)
	if text == "" {
		// One blunt retry — empty synthesis is rare but recoverable.
		msgs = append(msgs, openai.SystemMessage(
			"Your previous response was empty. Return the final Payload JSON now as plain JSON (no markdown).",
		))
		params.Messages = msgs
		resp, err = l.client.Chat.Completions.New(ctx, params)
		if err != nil {
			return "", usage, fmt.Errorf("openai synthesis retry: %w", err)
		}
		usage.InputTokens += int(resp.Usage.PromptTokens)
		usage.OutputTokens += int(resp.Usage.CompletionTokens)
		usage.TotalTokens += int(resp.Usage.TotalTokens)
		if len(resp.Choices) == 0 {
			return "", usage, fmt.Errorf("openai synthesis retry: no choices in response")
		}
		text = strings.TrimSpace(resp.Choices[0].Message.Content)
	}
	if text == "" {
		return "", usage, fmt.Errorf("openai synthesis: empty content after retry")
	}
	return text, usage, nil
}

// Usage aggregates token usage across all iterations in a single
// orchestration. Plumbed through to logs (and future cost tracking).
type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	TotalTokens  int `json:"total_tokens"`
}
