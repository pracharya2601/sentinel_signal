// Service steward owns the agentic stewardship layer — chat sessions,
// staged decisions, semantic preferences, and procedural rules.
//
// The steward agent has a separate OpenAI tool-use loop from the enrichment
// agent (see enrichment/llm.go). Its job is to read a proposal and converse
// with the human steward, mutating staged decisions until the steward says
// "apply", at which point we call into enrichment's approve transaction with
// the selected fields/contacts/conflict-picks.
//
// Memory layers exposed to the chat agent:
//   - Episodic:    full chat_messages history for this session
//   - Semantic:    steward_preferences row for this steward
//   - Procedural:  enabled procedural_rules for this steward
//
// All persistence lives in the shared `sentinel` Postgres database owned by
// the core service. We reference it via sqldb.Named("sentinel").
package steward

import (
	"encore.dev/rlog"
	"encore.dev/storage/sqldb"

	"encore.app/aiprovider"
)

// secrets — the steward agent shares the same inference credentials as
// enrichment. Encore consolidates secrets by name, so declaring them again
// here just pulls the existing values. When AIMLAPIKey is set, the chat agent
// routes through the AI/ML API gateway exactly like enrichment does (see
// aiprovider); otherwise it falls back to OpenAIAPIKey direct. LLMModel
// overrides the model id.
var secrets struct {
	OpenAIAPIKey string
	AIMLAPIKey   string
	LLMModel     string
}

// sentinelDB references the shared sentinel database owned by core.
var sentinelDB = sqldb.Named("sentinel")

// Service is the steward service struct.
//
//encore:service
type Service struct {
	chat *ChatClient
}

// initService is invoked by Encore on startup.
func initService() (*Service, error) {
	if secrets.OpenAIAPIKey == "" && secrets.AIMLAPIKey == "" {
		rlog.Warn("steward: no inference key set (AIMLAPIKey/OpenAIAPIKey); chat agent will fail until configured")
	}
	inf := aiprovider.Resolve(aiprovider.Config{
		OpenAIAPIKey: secrets.OpenAIAPIKey,
		AIMLAPIKey:   secrets.AIMLAPIKey,
		Model:        secrets.LLMModel,
	})
	rlog.Info("steward: inference provider selected", "provider", inf.Provider, "model", inf.Model)
	chat := NewChatClient(inf.Client, inf.Model)
	return &Service{chat: chat}, nil
}

// stewardID is the hardcoded actor used during the hackathon — all chats
// belong to "demo-steward". v2 plugs in real auth via a Stewards table.
const stewardID = "demo-steward"
