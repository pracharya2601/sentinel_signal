// Queue console — the steward's queue-level chat agent.
//
// Unlike the per-proposal chat (chat.go), the console is NOT scoped to one
// proposal. It triages the whole pending queue: "approve the high-confidence
// ones", "show me the conflicts", "reject anything under 0.5".
//
// SAFETY MODEL (HACKATHON-PITCH §2 — "human approves"): the console agent has
// READ and STAGE tools only. It can list proposals and STAGE a bulk action,
// but it CANNOT commit. Staging writes console_sessions.pending_action; the
// human confirms with one click (ConfirmConsoleAction), which loops the
// existing enrichment.ApproveProposal / RejectProposal endpoints. The agent
// never approves on its own — that keeps the steward in the loop and the
// demo safe.
package steward

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"encore.dev/rlog"
	"encore.dev/storage/sqldb"

	"encore.app/enrichment"
	"github.com/google/uuid"
	"github.com/openai/openai-go"
	"github.com/openai/openai-go/shared"
	"github.com/openai/openai-go/shared/constant"
)

const (
	consoleMaxIterations     = 6
	consoleFinalizeIteration = 5
	consoleTurnTimeout       = 90 * time.Second
)

// -----------------------------------------------------------------------------
// Pending action — the staged bulk operation awaiting human confirmation
// -----------------------------------------------------------------------------

// PendingAction is the bulk approve/reject the agent has staged. items[] is
// denormalized (name/confidence/conflict) so the UI renders the confirm card
// without extra lookups. Persisted as console_sessions.pending_action JSONB.
type PendingAction struct {
	Action      string         `json:"action"` // "approve" | "reject"
	Reason      string         `json:"reason,omitempty"`
	ProposalIDs []string       `json:"proposal_ids"`
	Items       []PendingItem  `json:"items"`
}

// PendingItem is one proposal inside a staged bulk action.
type PendingItem struct {
	ProposalID   string  `json:"proposal_id"`
	CompanyName  string  `json:"company_name"`
	TargetDomain string  `json:"target_domain"`
	Confidence   float64 `json:"confidence"`
	HasConflict  bool    `json:"has_conflict"`
}

// -----------------------------------------------------------------------------
// Console session persistence (console_sessions / console_messages)
// -----------------------------------------------------------------------------

// ConsoleSessionRecord is the read model for the queue console.
type ConsoleSessionRecord struct {
	ID            string         `json:"id"`
	StewardID     string         `json:"steward_id"`
	PendingAction *PendingAction `json:"pending_action,omitempty"`
	Messages      []ChatMessage  `json:"messages"`
	CreatedAt     string         `json:"created_at"`
	UpdatedAt     string         `json:"updated_at"`
}

// getOrCreateConsoleSession returns the steward's single console session,
// creating it (and seeding a greeting) on first open.
func getOrCreateConsoleSession(ctx context.Context, db *sqldb.Database, stewardID string) (sessionID uuid.UUID, isNew bool, err error) {
	insertErr := db.QueryRow(ctx, `
		INSERT INTO console_sessions (steward_id)
		VALUES ($1)
		ON CONFLICT (steward_id) DO NOTHING
		RETURNING id`,
		stewardID,
	).Scan(&sessionID)
	switch {
	case insertErr == nil:
		return sessionID, true, nil
	case errors.Is(insertErr, sqldb.ErrNoRows):
		err := db.QueryRow(ctx, `SELECT id FROM console_sessions WHERE steward_id = $1`, stewardID).Scan(&sessionID)
		return sessionID, false, err
	default:
		return uuid.Nil, false, fmt.Errorf("get-or-create console session: %w", insertErr)
	}
}

// loadConsoleSession fetches the session, parses pending_action, and loads
// the message history in chronological order.
func loadConsoleSession(ctx context.Context, db *sqldb.Database, sessionID uuid.UUID) (*ConsoleSessionRecord, error) {
	var (
		rec       ConsoleSessionRecord
		pending   sql.NullString
		createdAt time.Time
		updatedAt time.Time
	)
	err := db.QueryRow(ctx, `
		SELECT id::text, steward_id, pending_action::text, created_at, updated_at
		FROM console_sessions WHERE id = $1`,
		sessionID,
	).Scan(&rec.ID, &rec.StewardID, &pending, &createdAt, &updatedAt)
	if err != nil {
		return nil, fmt.Errorf("load console session %s: %w", sessionID, err)
	}
	if pending.Valid && pending.String != "" {
		var pa PendingAction
		if err := json.Unmarshal([]byte(pending.String), &pa); err == nil && pa.Action != "" {
			rec.PendingAction = &pa
		}
	}
	rec.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	rec.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)

	rows, err := db.Query(ctx, `
		SELECT id::text, role, COALESCE(content, ''),
		       COALESCE(tool_call_id, ''), COALESCE(tool_name, ''),
		       tool_args::text, tool_result::text, created_at
		FROM console_messages
		WHERE session_id = $1
		ORDER BY created_at ASC`,
		sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("load console messages: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			m         ChatMessage
			argsStr   sql.NullString
			resultStr sql.NullString
			createdAt time.Time
		)
		if err := rows.Scan(&m.ID, &m.Role, &m.Content, &m.ToolCallID, &m.ToolName, &argsStr, &resultStr, &createdAt); err != nil {
			return nil, fmt.Errorf("scan console message: %w", err)
		}
		if argsStr.Valid && argsStr.String != "" {
			m.ToolArgs = json.RawMessage(argsStr.String)
		}
		if resultStr.Valid && resultStr.String != "" {
			m.ToolResult = json.RawMessage(resultStr.String)
		}
		m.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		rec.Messages = append(rec.Messages, m)
	}
	return &rec, rows.Err()
}

// appendConsoleMessage inserts a console_messages row and bumps updated_at.
func appendConsoleMessage(ctx context.Context, db *sqldb.Database, sessionID uuid.UUID, m ChatMessage) (uuid.UUID, error) {
	var newID uuid.UUID
	var argsParam any
	if len(m.ToolArgs) > 0 {
		argsParam = string(m.ToolArgs)
	}
	var resultParam any
	if len(m.ToolResult) > 0 {
		resultParam = string(m.ToolResult)
	}
	err := db.QueryRow(ctx, `
		INSERT INTO console_messages (session_id, role, content, tool_call_id, tool_name, tool_args, tool_result)
		VALUES ($1, $2, NULLIF($3, ''), NULLIF($4, ''), NULLIF($5, ''), $6::jsonb, $7::jsonb)
		RETURNING id`,
		sessionID, m.Role, m.Content, m.ToolCallID, m.ToolName, argsParam, resultParam,
	).Scan(&newID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("append console message: %w", err)
	}
	if _, err := db.Exec(ctx, `UPDATE console_sessions SET updated_at = now() WHERE id = $1`, sessionID); err != nil {
		return newID, fmt.Errorf("bump console updated_at: %w", err)
	}
	return newID, nil
}

// saveConsolePendingAction overwrites pending_action (nil clears it).
func saveConsolePendingAction(ctx context.Context, db *sqldb.Database, sessionID uuid.UUID, pa *PendingAction) error {
	var param any
	if pa != nil {
		b, err := json.Marshal(pa)
		if err != nil {
			return fmt.Errorf("marshal pending action: %w", err)
		}
		param = string(b)
	}
	_, err := db.Exec(ctx, `
		UPDATE console_sessions SET pending_action = $1::jsonb, updated_at = now() WHERE id = $2`,
		param, sessionID,
	)
	return err
}

// -----------------------------------------------------------------------------
// Console agent loop
// -----------------------------------------------------------------------------

// RunConsoleTurn runs one orchestrator turn for the queue console. The user's
// new message is already appended. Mirrors ChatClient.RunTurn but with the
// console toolset (read + stage only) and a queue-wide system prompt.
func (c *ChatClient) RunConsoleTurn(ctx context.Context, db *sqldb.Database, sessionID uuid.UUID, stewardID string) error {
	ctx, cancel := context.WithTimeout(ctx, consoleTurnTimeout)
	defer cancel()

	tools := consoleToolDefinitions()

	for i := 1; i <= consoleMaxIterations; i++ {
		sess, err := loadConsoleSession(ctx, db, sessionID)
		if err != nil {
			return fmt.Errorf("reload console session (iter %d): %w", i, err)
		}
		messages := buildOpenAIMessages(buildConsoleSystemPrompt(sess.PendingAction), sess.Messages)

		params := openai.ChatCompletionNewParams{Model: c.model, Messages: messages, Tools: tools}
		if i >= consoleFinalizeIteration {
			params.Messages = append(params.Messages, openai.SystemMessage(
				"Stop calling tools. Tell the steward concisely what you found or staged. If you staged a bulk action, remind them they can Confirm or Cancel it.",
			))
		}

		rlog.Info("console chat iteration", "i", i, "messages", len(messages))
		resp, callErr := c.client.Chat.Completions.New(ctx, params)
		if callErr != nil {
			return fmt.Errorf("openai call (iter %d): %w", i, callErr)
		}
		if len(resp.Choices) == 0 {
			return fmt.Errorf("openai (iter %d): no choices", i)
		}
		msg := resp.Choices[0].Message

		if len(msg.ToolCalls) > 0 && i < consoleFinalizeIteration {
			if err := persistConsoleAssistantToolCalls(ctx, db, sessionID, &msg); err != nil {
				return fmt.Errorf("persist console tool-call message: %w", err)
			}
			for _, tc := range msg.ToolCalls {
				out := c.dispatchConsoleTool(ctx, db, sessionID, stewardID, tc.Function.Name, tc.Function.Arguments)
				if _, err := appendConsoleMessage(ctx, db, sessionID, ChatMessage{
					Role:       "tool",
					ToolCallID: tc.ID,
					ToolName:   tc.Function.Name,
					ToolResult: json.RawMessage(out),
				}); err != nil {
					return fmt.Errorf("persist console tool result: %w", err)
				}
			}
			continue
		}

		text := strings.TrimSpace(msg.Content)
		if text == "" {
			text = "(no response)"
		}
		if _, err := appendConsoleMessage(ctx, db, sessionID, ChatMessage{Role: "assistant", Content: text}); err != nil {
			return fmt.Errorf("persist console assistant message: %w", err)
		}
		return nil
	}
	return fmt.Errorf("console loop exhausted after %d iterations", consoleMaxIterations)
}

// persistConsoleAssistantToolCalls mirrors persistAssistantToolCalls but for
// the console_messages table.
func persistConsoleAssistantToolCalls(ctx context.Context, db *sqldb.Database, sessionID uuid.UUID, msg *openai.ChatCompletionMessage) error {
	type persistedToolCall struct {
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	calls := make([]persistedToolCall, 0, len(msg.ToolCalls))
	for _, tc := range msg.ToolCalls {
		calls = append(calls, persistedToolCall{ID: tc.ID, Name: tc.Function.Name, Arguments: json.RawMessage(tc.Function.Arguments)})
	}
	callsBytes, err := json.Marshal(calls)
	if err != nil {
		return fmt.Errorf("marshal console tool calls: %w", err)
	}
	_, err = appendConsoleMessage(ctx, db, sessionID, ChatMessage{Role: "assistant", Content: msg.Content, ToolArgs: callsBytes})
	return err
}

// -----------------------------------------------------------------------------
// Console tools
// -----------------------------------------------------------------------------

func consoleToolDefinitions() []openai.ChatCompletionToolParam {
	tool := func(name, desc string, params shared.FunctionParameters) openai.ChatCompletionToolParam {
		return openai.ChatCompletionToolParam{
			Type:     constant.ValueOf[constant.Function](),
			Function: shared.FunctionDefinitionParam{Name: name, Description: openai.String(desc), Parameters: params},
		}
	}
	return []openai.ChatCompletionToolParam{
		tool("list_pending_proposals",
			"List every proposal currently awaiting review in the queue, with its confidence (0-1) and conflict flag. Call this FIRST whenever the steward asks about the queue or asks to approve/reject a set — you need the real proposal_ids and confidences to act.",
			shared.FunctionParameters{"type": "object", "properties": map[string]any{}, "required": []string{}, "additionalProperties": false},
		),
		tool("stage_bulk_action",
			"Stage a bulk approve or reject for the steward to CONFIRM. This does NOT execute — it shows the steward a confirmation card listing the chosen proposals; they click Confirm or Cancel. Pass the exact proposal_ids (from list_pending_proposals) you want to act on. Re-calling replaces any previously staged action.",
			shared.FunctionParameters{
				"type": "object",
				"properties": map[string]any{
					"action":       map[string]any{"type": "string", "enum": []string{"approve", "reject"}, "description": "Whether to approve (promote to golden) or reject the listed proposals."},
					"proposal_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "The proposal IDs to act on. Must come from list_pending_proposals."},
					"reason":       map[string]any{"type": "string", "description": "Short rationale shown to the steward, e.g. 'confidence >= 0.6, no conflicts'."},
				},
				"required":             []string{"action", "proposal_ids"},
				"additionalProperties": false,
			},
		),
		tool("clear_staged_action",
			"Clear any staged bulk action without executing it. Use when the steward changes their mind before confirming.",
			shared.FunctionParameters{"type": "object", "properties": map[string]any{}, "required": []string{}, "additionalProperties": false},
		),
	}
}

// dispatchConsoleTool executes a console tool and returns the JSON result the
// agent sees as tool output.
func (c *ChatClient) dispatchConsoleTool(ctx context.Context, db *sqldb.Database, sessionID uuid.UUID, stewardID, name, argsJSON string) string {
	rlog.Info("console tool call", "tool", name, "args", argsJSON)
	switch name {
	case "list_pending_proposals":
		rows, err := enrichment.ListPendingProposals(ctx, db, 200)
		if err != nil {
			return consoleErr("list_pending_proposals failed: " + err.Error())
		}
		type item struct {
			ProposalID   string  `json:"proposal_id"`
			CompanyName  string  `json:"company_name"`
			TargetDomain string  `json:"target_domain"`
			Confidence   float64 `json:"confidence"`
			HasConflict  bool    `json:"has_conflict"`
		}
		out := make([]item, 0, len(rows))
		for _, r := range rows {
			out = append(out, item{r.ID, r.CompanyName, r.TargetDomain, r.Confidence, r.HasConflict})
		}
		b, _ := json.Marshal(map[string]any{"count": len(out), "proposals": out})
		return string(b)

	case "stage_bulk_action":
		var args struct {
			Action      string   `json:"action"`
			ProposalIDs []string `json:"proposal_ids"`
			Reason      string   `json:"reason"`
		}
		if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
			return consoleErr("invalid arguments: " + err.Error())
		}
		args.Action = strings.ToLower(strings.TrimSpace(args.Action))
		if args.Action != "approve" && args.Action != "reject" {
			return consoleErr("action must be 'approve' or 'reject'")
		}
		if len(args.ProposalIDs) == 0 {
			return consoleErr("proposal_ids is empty — nothing to stage")
		}

		// Validate the ids against the live pending queue and denormalize for
		// the confirm card. Silently drop ids that aren't pending anymore.
		rows, err := enrichment.ListPendingProposals(ctx, db, 200)
		if err != nil {
			return consoleErr("could not load queue to validate ids: " + err.Error())
		}
		byID := make(map[string]enrichment.ProposalSummary, len(rows))
		for _, r := range rows {
			byID[r.ID] = r
		}
		pa := &PendingAction{Action: args.Action, Reason: strings.TrimSpace(args.Reason)}
		var dropped []string
		for _, id := range args.ProposalIDs {
			r, ok := byID[strings.TrimSpace(id)]
			if !ok {
				dropped = append(dropped, id)
				continue
			}
			pa.ProposalIDs = append(pa.ProposalIDs, r.ID)
			pa.Items = append(pa.Items, PendingItem{
				ProposalID: r.ID, CompanyName: r.CompanyName, TargetDomain: r.TargetDomain,
				Confidence: r.Confidence, HasConflict: r.HasConflict,
			})
		}
		if len(pa.Items) == 0 {
			return consoleErr("none of the supplied proposal_ids are currently pending; call list_pending_proposals again for fresh ids")
		}
		if err := saveConsolePendingAction(ctx, db, sessionID, pa); err != nil {
			return consoleErr("failed to stage action: " + err.Error())
		}
		resp := map[string]any{
			"staged":       true,
			"action":       pa.Action,
			"count":        len(pa.Items),
			"items":        pa.Items,
			"note":         "Awaiting steward confirmation. Do NOT claim it is done — the steward must click Confirm.",
		}
		if len(dropped) > 0 {
			resp["dropped_ids"] = dropped
		}
		b, _ := json.Marshal(resp)
		return string(b)

	case "clear_staged_action":
		if err := saveConsolePendingAction(ctx, db, sessionID, nil); err != nil {
			return consoleErr("failed to clear: " + err.Error())
		}
		return `{"cleared":true}`

	default:
		return consoleErr("unknown tool: " + name)
	}
}

func consoleErr(msg string) string {
	b, _ := json.Marshal(map[string]any{"error": msg})
	return string(b)
}

// -----------------------------------------------------------------------------
// System prompt
// -----------------------------------------------------------------------------

func buildConsoleSystemPrompt(pending *PendingAction) string {
	var sb strings.Builder
	sb.WriteString(`You are the Sentinel steward console — a queue-level assistant for a master-data steward reviewing AI-proposed account enrichments.

# What you can do
- list_pending_proposals: see the whole pending queue with confidence (0-1) and conflict flags.
- stage_bulk_action: STAGE a bulk approve or reject for the steward to confirm.
- clear_staged_action: discard a staged action.

# Hard rules
1. You CANNOT approve or reject anything yourself. stage_bulk_action only PROPOSES an action; the steward must click Confirm. Never say you "approved" or "rejected" — say you "staged" or "lined up" the action for their confirmation.
2. Always call list_pending_proposals before staging, so you use real proposal_ids and current confidences.
3. Confidence bands: high >= 0.75, medium 0.50-0.74, low < 0.50. If the steward says "high-confidence" without a number, treat it as >= 0.60.
4. Conflicts: proposals with has_conflict=true should NOT be swept into a bulk approve. Hold them back for individual review and tell the steward you did. They can still be bulk-approved if the steward explicitly insists.
5. Be concise and concrete. When you stage, state the count, the action, and which (if any) you held back and why.
6. Plain questions ("how many are pending?", "which have conflicts?") need only list_pending_proposals — answer directly, don't stage anything.

# Style
Talk like a sharp ops colleague: short, specific, no fluff. One or two sentences plus a compact list when useful.`)
	if pending != nil {
		sb.WriteString(fmt.Sprintf("\n\n# Current state\nThere is already a staged %s action covering %d proposal(s) awaiting the steward's confirmation. If they ask for changes, re-stage or clear it.", pending.Action, len(pending.Items)))
	}
	return sb.String()
}
