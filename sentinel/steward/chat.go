// Chat orchestrator — tool-use loop that drives the steward agent.
//
// Each chat turn:
//   1. Load full session history (episodic memory)
//   2. Load steward_preferences (semantic memory)
//   3. Load enabled procedural_rules (procedural memory)
//   4. Build context: proposal payload + breakdown + current staged_decisions
//   5. Run OpenAI tool-use loop with the steward toolset
//   6. Persist each new assistant + tool message
//
// Mirrors the enrichment LLM client's pattern (see enrichment/llm.go), but
// with a chat-specific system prompt and a different tool surface.
package steward

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"encore.dev/rlog"
	"encore.dev/storage/sqldb"

	"github.com/google/uuid"
	"github.com/openai/openai-go"
)

const (
	chatMaxIterations     = 8
	chatFinalizeIteration = 7
	chatTurnTimeout       = 120 * time.Second
)

// ChatClient wraps the OpenAI-compatible SDK for the steward chat agent. The
// concrete provider (AI/ML API gateway vs OpenAI direct) is resolved once at
// service init via aiprovider.Resolve — see steward.go.
type ChatClient struct {
	client openai.Client
	model  string
}

// NewChatClient constructs a ChatClient from an already-resolved inference
// client + model id.
func NewChatClient(client openai.Client, model string) *ChatClient {
	return &ChatClient{
		client: client,
		model:  model,
	}
}

// RunTurn runs one orchestrator turn for a session that already has the
// user's new message appended. It:
//  1. Builds a fresh system prompt with current memory layers
//  2. Loads the persisted message history → OpenAI messages array
//  3. Loops up to chatMaxIterations, calling tools as the agent requests
//  4. Persists every assistant + tool message it produces
//  5. Returns nil on success; non-nil error leaves a marker for the caller
//
// The terminal tools (apply_decisions, reject_proposal) flip a flag that
// breaks the loop and signals the caller to refresh session state.
func (c *ChatClient) RunTurn(
	ctx context.Context,
	db *sqldb.Database,
	sessionID uuid.UUID,
	stewardID string,
	proposalID uuid.UUID,
) error {
	ctx, cancel := context.WithTimeout(ctx, chatTurnTimeout)
	defer cancel()

	tools := stewardToolDefinitions()

	for i := 1; i <= chatMaxIterations; i++ {
		// Rebuild prompt + message list every iteration so the agent sees
		// the latest staged_decisions after each tool call.
		promptCtx, err := loadPromptContext(ctx, db, sessionID, proposalID, stewardID)
		if err != nil {
			return fmt.Errorf("load prompt context (iter %d): %w", i, err)
		}
		systemPrompt := buildChatSystemPrompt(promptCtx)

		sess, err := loadSession(ctx, db, sessionID)
		if err != nil {
			return fmt.Errorf("reload session (iter %d): %w", i, err)
		}
		messages := buildOpenAIMessages(systemPrompt, sess.Messages)

		params := openai.ChatCompletionNewParams{
			Model:    c.model,
			Messages: messages,
			Tools:    tools,
		}
		if i >= chatFinalizeIteration {
			// Forced finalize — stop calling tools, address the steward.
			params.Messages = append(params.Messages, openai.SystemMessage(
				"Stop calling tools. Respond to the steward with a brief summary of what you've done this turn.",
			))
		}

		rlog.Info("steward chat iteration", "i", i, "messages", len(messages))
		resp, callErr := c.client.Chat.Completions.New(ctx, params)
		if callErr != nil {
			return fmt.Errorf("openai call (iter %d): %w", i, callErr)
		}
		if len(resp.Choices) == 0 {
			return fmt.Errorf("openai (iter %d): no choices", i)
		}
		msg := resp.Choices[0].Message

		// Tool calls? Execute and loop.
		if len(msg.ToolCalls) > 0 && i < chatFinalizeIteration {
			// Persist the assistant's tool-call request so the next iter's
			// prompt+history reconstruction sees it.
			if err := persistAssistantToolCalls(ctx, db, sessionID, &msg); err != nil {
				return fmt.Errorf("persist tool-call message: %w", err)
			}

			terminal := false
			for _, tc := range msg.ToolCalls {
				r := c.dispatchTool(ctx, db, sessionID, proposalID, stewardID, tc.Function.Name, tc.Function.Arguments)
				if err := persistToolResult(ctx, db, sessionID, tc, r.payload); err != nil {
					return fmt.Errorf("persist tool result: %w", err)
				}
				if r.applied || r.rejected {
					terminal = true
				}
			}
			if terminal {
				// After apply_decisions or reject_proposal, give the agent
				// ONE more iteration to acknowledge to the steward, then stop.
				continue
			}
			continue
		}

		// Finalization — assistant produced text content. Persist + done.
		text := strings.TrimSpace(msg.Content)
		if text == "" {
			text = "(no response)"
		}
		if _, err := appendMessage(ctx, db, sessionID, ChatMessage{
			Role:    "assistant",
			Content: text,
		}); err != nil {
			return fmt.Errorf("persist assistant message: %w", err)
		}
		return nil
	}
	return fmt.Errorf("chat loop exhausted after %d iterations", chatMaxIterations)
}

// buildOpenAIMessages reconstructs the OpenAI Chat Completions messages
// array from our persisted chat_messages rows + the fresh system prompt.
// Tool calls and tool results are stitched back together so the agent
// sees the same conversation OpenAI would have emitted.
func buildOpenAIMessages(systemPrompt string, history []ChatMessage) []openai.ChatCompletionMessageParamUnion {
	out := []openai.ChatCompletionMessageParamUnion{
		openai.SystemMessage(systemPrompt),
	}
	for _, m := range history {
		switch m.Role {
		case "user":
			out = append(out, openai.UserMessage(m.Content))
		case "assistant":
			// Tool-call rows store an array of {id,name,arguments} in
			// tool_args; reconstruct the full multi-call assistant message.
			if len(m.ToolArgs) > 0 {
				type persistedToolCall struct {
					ID        string          `json:"id"`
					Name      string          `json:"name"`
					Arguments json.RawMessage `json:"arguments"`
				}
				var calls []persistedToolCall
				if err := json.Unmarshal(m.ToolArgs, &calls); err == nil && len(calls) > 0 {
					tcs := make([]openai.ChatCompletionMessageToolCallParam, 0, len(calls))
					for _, c := range calls {
						tcs = append(tcs, openai.ChatCompletionMessageToolCallParam{
							ID: c.ID,
							Function: openai.ChatCompletionMessageToolCallFunctionParam{
								Name:      c.Name,
								Arguments: string(c.Arguments),
							},
						})
					}
					assistant := openai.ChatCompletionAssistantMessageParam{
						Content: openai.ChatCompletionAssistantMessageParamContentUnion{
							OfString: openai.String(m.Content),
						},
						ToolCalls: tcs,
					}
					out = append(out, openai.ChatCompletionMessageParamUnion{OfAssistant: &assistant})
					continue
				}
			}
			out = append(out, openai.AssistantMessage(m.Content))
		case "tool":
			out = append(out, openai.ToolMessage(string(m.ToolResult), m.ToolCallID))
		case "system":
			// We rebuild the system prompt each turn; skip persisted ones.
		}
	}
	return out
}

// persistAssistantToolCalls writes the agent's tool-call request as a
// SINGLE assistant chat_message row whose tool_args JSONB carries the full
// list of tool calls. OpenAI requires that ALL tool results follow ONE
// assistant message that contains all the tool_calls together — splitting
// per-call breaks the contract on the next round-trip.
func persistAssistantToolCalls(ctx context.Context, db *sqldb.Database, sessionID uuid.UUID, msg *openai.ChatCompletionMessage) error {
	type persistedToolCall struct {
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	calls := make([]persistedToolCall, 0, len(msg.ToolCalls))
	for _, tc := range msg.ToolCalls {
		calls = append(calls, persistedToolCall{
			ID:        tc.ID,
			Name:      tc.Function.Name,
			Arguments: json.RawMessage(tc.Function.Arguments),
		})
	}
	callsBytes, err := json.Marshal(calls)
	if err != nil {
		return fmt.Errorf("marshal tool calls: %w", err)
	}
	_, err = appendMessage(ctx, db, sessionID, ChatMessage{
		Role:     "assistant",
		Content:  msg.Content, // usually empty when tool calls present
		ToolArgs: callsBytes,  // ALL tool calls live here as a JSON array
	})
	return err
}

// persistToolResult writes the tool-output chat_message row tied to a
// specific tool call id.
func persistToolResult(ctx context.Context, db *sqldb.Database, sessionID uuid.UUID, tc openai.ChatCompletionMessageToolCall, payload string) error {
	_, err := appendMessage(ctx, db, sessionID, ChatMessage{
		Role:       "tool",
		ToolCallID: tc.ID,
		ToolName:   tc.Function.Name,
		ToolResult: json.RawMessage(payload),
	})
	return err
}
