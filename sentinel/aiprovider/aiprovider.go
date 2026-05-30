// Package aiprovider is Sentinel's single inference seam.
//
// Every LLM call in Sentinel — the enrichment orchestrator (enrichment/llm.go)
// and the steward chat agent (steward/chat.go) — resolves its model client
// through Resolve(). That gives us ONE place to choose where inference runs,
// and it's a deliberate architectural decision, not an accident:
//
//   - The orchestrator does NOT care which vendor serves the tokens. The value
//     of Sentinel is the Bright Data evidence loop + governed proposals, not a
//     particular model endpoint. So inference is a swappable commodity behind
//     an OpenAI-compatible interface.
//   - AI/ML API (https://aimlapi.com) is that commodity gateway: one
//     OpenAI-compatible base URL fronting 300+ models (OpenAI, Anthropic,
//     Llama, Qwen, DeepSeek, …). Pointing the same SDK at its base URL lets us
//     pick the cheapest *capable* model per task and renegotiate cost without a
//     code change — no vendor lock-in on the most volatile line item we have.
//   - When no AI/ML API key is configured we fall back to talking to OpenAI
//     directly with the exact same code path, so local dev and the demo never
//     depend on the gateway being provisioned.
//
// Selection rule (resolved once at service init):
//
//	AIMLAPIKey set  → route through AI/ML API   (provider="aimlapi")
//	else            → route through OpenAI direct (provider="openai")
//
// The model id is overridable via the LLMModel secret. On AI/ML API the id is
// the gateway's model string (e.g. "gpt-4o", "openai/gpt-4o",
// "anthropic/claude-3.5-sonnet"); on OpenAI direct it is a native OpenAI model
// id. Default is gpt-4o on both, preserving today's behavior.
//
// Two-tier model split. Resolve returns TWO model ids:
//
//	Model        → the frontier "synthesis" model: produces the final Payload
//	               JSON in enrichment and answers /ask. Quality matters here.
//	RouterModel  → a cheaper model for the enrichment loop's high-volume
//	               tool-routing turns (which tool to call next). Set it via the
//	               LLMRouterModel secret to anything the gateway serves cheaply
//	               (e.g. a Llama/Qwen/DeepSeek-class id). When unset it equals
//	               Model, so the split collapses to single-tier with zero extra
//	               cost — opting in is a config change, not a redeploy.
//
// The enrichment orchestrator (enrichment/llm.go) drives tool selection with
// RouterModel and hands the gathered evidence to Model for one authoritative
// synthesis call. The steward chat agent uses Model only (it's conversational,
// not a gather→synthesize pipeline).
package aiprovider

import (
	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
)

// aimlBaseURL is AI/ML API's OpenAI-compatible endpoint. The trailing /v1 is
// required — the SDK appends /chat/completions to it.
const aimlBaseURL = "https://api.aimlapi.com/v1"

// defaultModel is used when LLMModel is not set. gpt-4o is the model the
// agents were tuned against; it is a valid id on both OpenAI direct and AI/ML
// API, so the default is provider-agnostic.
const defaultModel = openai.ChatModelGPT4o

// defaultEmbedModel is used when LLMEmbedModel is not set. text-embedding-3-small
// is served by both OpenAI direct and the AI/ML API gateway, so the embeddings
// path (semantic dedup) is provider-agnostic like the chat path.
const defaultEmbedModel = openai.EmbeddingModelTextEmbedding3Small

// Provider labels — emitted in logs so we can confirm at a glance which path a
// running service took.
const (
	ProviderAIMLAPI = "aimlapi"
	ProviderOpenAI  = "openai"
)

// Config is the raw credential material a service hands in (straight from its
// Encore secrets struct). All fields optional; behavior degrades gracefully.
type Config struct {
	// OpenAIAPIKey is the direct-OpenAI key (fallback path).
	OpenAIAPIKey string
	// AIMLAPIKey is the AI/ML API key. When non-empty it takes precedence and
	// inference is routed through the gateway.
	AIMLAPIKey string
	// Model optionally overrides the SYNTHESIS model id — the frontier model
	// that produces the final structured output. Default gpt-4o.
	Model string
	// RouterModel optionally sets a cheaper model for the high-volume
	// tool-routing turns of the enrichment loop (the "two-tier" split). When
	// empty it falls back to Model, collapsing to single-tier behavior with no
	// extra cost. Only meaningful on a multi-model provider like AI/ML API.
	RouterModel string
	// EmbedModel optionally overrides the embeddings model used for semantic
	// entity resolution / dedup. Default text-embedding-3-small.
	EmbedModel string
}

// Resolved is the constructed client plus the metadata callers log.
type Resolved struct {
	// Client is the OpenAI SDK client, base-URL-pointed at the chosen provider.
	Client openai.Client
	// Model is the resolved SYNTHESIS model id (frontier; final Payload + /ask).
	Model string
	// RouterModel is the resolved tool-routing model id. Equals Model when no
	// distinct cheap tier is configured.
	RouterModel string
	// EmbedModel is the resolved embeddings model id (semantic dedup).
	EmbedModel string
	// Provider is the human-readable label (ProviderAIMLAPI | ProviderOpenAI).
	Provider string
}

// Resolve picks the inference provider from the supplied credentials and
// returns a ready-to-use client. It never panics and never blocks — if both
// keys are empty it still returns a (non-functional) OpenAI client so the
// service boots; calls fail later with a clear auth error, matching the
// existing "warn, don't fail boot" convention in the services.
func Resolve(cfg Config) Resolved {
	model := cfg.Model
	if model == "" {
		model = defaultModel
	}
	// Router defaults to the synthesis model → single-tier (no behavior change,
	// no extra call) unless a distinct cheap model is explicitly configured.
	router := cfg.RouterModel
	if router == "" {
		router = model
	}
	embed := cfg.EmbedModel
	if embed == "" {
		embed = defaultEmbedModel
	}

	// AI/ML API wins when its key is present — this is the intended production
	// path (cost-optimized, model-portable). Same SDK, different base URL.
	if cfg.AIMLAPIKey != "" {
		return Resolved{
			Client: openai.NewClient(
				option.WithAPIKey(cfg.AIMLAPIKey),
				option.WithBaseURL(aimlBaseURL),
			),
			Model:       model,
			RouterModel: router,
			EmbedModel:  embed,
			Provider:    ProviderAIMLAPI,
		}
	}

	// Fallback: talk to OpenAI directly. Identical code path downstream.
	return Resolved{
		Client:      openai.NewClient(option.WithAPIKey(cfg.OpenAIAPIKey)),
		Model:       model,
		RouterModel: router,
		EmbedModel:  embed,
		Provider:    ProviderOpenAI,
	}
}
