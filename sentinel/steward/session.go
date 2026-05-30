// Chat session persistence + message log helpers.
//
// A session is uniquely keyed on (proposal_id, steward_id). Re-entering a
// proposal as the same steward continues the existing session — chat
// history and staged decisions persist across page reloads. v2 multi-
// steward demo uses the steward_id distinguisher.
package steward

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"encore.dev/storage/sqldb"

	"encore.app/enrichment"
	"github.com/google/uuid"
)

// Decisions is an alias for the canonical type in enrichment. The steward
// service stages decisions in chat_sessions; on apply, the same shape
// flows directly into enrichment.ApproveProposal — no conversion layer.
type Decisions = enrichment.Decisions

// RejectedField + RejectedContact are aliased for the same reason.
type RejectedField = enrichment.RejectedField
type RejectedContact = enrichment.RejectedContact

// SessionRecord is the read model for a single chat session, including
// the full message history and current staged_decisions.
type SessionRecord struct {
	ID               string          `json:"id"`
	ProposalID       string          `json:"proposal_id"`
	StewardID        string          `json:"steward_id"`
	StagedDecisions  Decisions       `json:"staged_decisions"`
	Status           string          `json:"status"`
	CreatedAt        string          `json:"created_at"`
	UpdatedAt        string          `json:"updated_at"`
	Messages         []ChatMessage   `json:"messages"`
}

// ChatMessage is one row of chat_messages shaped for the API. tool_*
// fields are populated only when role='assistant' or 'tool'.
type ChatMessage struct {
	ID         string          `json:"id"`
	Role       string          `json:"role"`
	Content    string          `json:"content,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	ToolName   string          `json:"tool_name,omitempty"`
	ToolArgs   json.RawMessage `json:"tool_args,omitempty"`
	ToolResult json.RawMessage `json:"tool_result,omitempty"`
	CreatedAt  string          `json:"created_at"`
}

// getOrCreateSession returns the existing session for (proposal, steward)
// or creates a new one. Atomic via INSERT ... ON CONFLICT.
func getOrCreateSession(
	ctx context.Context,
	db *sqldb.Database,
	proposalID uuid.UUID,
	stewardID string,
) (sessionID uuid.UUID, isNew bool, err error) {
	// Try INSERT first; if a row already exists, fall back to SELECT.
	insertErr := db.QueryRow(ctx, `
		INSERT INTO chat_sessions (proposal_id, steward_id)
		VALUES ($1, $2)
		ON CONFLICT (proposal_id, steward_id) DO NOTHING
		RETURNING id`,
		proposalID, stewardID,
	).Scan(&sessionID)
	switch {
	case insertErr == nil:
		return sessionID, true, nil
	case errors.Is(insertErr, sqldb.ErrNoRows):
		// Conflict path — row already exists; fetch it.
		err := db.QueryRow(ctx, `
			SELECT id FROM chat_sessions
			WHERE proposal_id = $1 AND steward_id = $2`,
			proposalID, stewardID,
		).Scan(&sessionID)
		return sessionID, false, err
	default:
		return uuid.Nil, false, fmt.Errorf("get-or-create session: %w", insertErr)
	}
}

// loadSession fetches a session by id, parses staged_decisions, and pulls
// the message history in chronological order.
func loadSession(
	ctx context.Context,
	db *sqldb.Database,
	sessionID uuid.UUID,
) (*SessionRecord, error) {
	var (
		rec        SessionRecord
		stagedStr  string
		createdAt  time.Time
		updatedAt  time.Time
	)
	err := db.QueryRow(ctx, `
		SELECT id::text, proposal_id::text, steward_id, staged_decisions::text,
		       status, created_at, updated_at
		FROM chat_sessions
		WHERE id = $1`,
		sessionID,
	).Scan(
		&rec.ID,
		&rec.ProposalID,
		&rec.StewardID,
		&stagedStr,
		&rec.Status,
		&createdAt,
		&updatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("load session %s: %w", sessionID, err)
	}
	if err := json.Unmarshal([]byte(stagedStr), &rec.StagedDecisions); err != nil {
		// Defensive: a malformed JSONB shouldn't nuke the session; surface
		// it as empty decisions and let the caller see the raw row.
		rec.StagedDecisions = Decisions{}
	}
	rec.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	rec.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)

	// Messages.
	rows, err := db.Query(ctx, `
		SELECT id::text, role, COALESCE(content, ''),
		       COALESCE(tool_call_id, ''), COALESCE(tool_name, ''),
		       tool_args::text, tool_result::text,
		       created_at
		FROM chat_messages
		WHERE session_id = $1
		ORDER BY created_at ASC`,
		sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("load messages: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			m         ChatMessage
			argsStr   sql.NullString
			resultStr sql.NullString
			createdAt time.Time
		)
		if err := rows.Scan(
			&m.ID, &m.Role, &m.Content,
			&m.ToolCallID, &m.ToolName,
			&argsStr, &resultStr,
			&createdAt,
		); err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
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

// appendMessage inserts a chat message row and bumps the session's
// updated_at. Returns the new message id.
func appendMessage(
	ctx context.Context,
	db *sqldb.Database,
	sessionID uuid.UUID,
	m ChatMessage,
) (uuid.UUID, error) {
	var newID uuid.UUID
	var argsParam any = nil
	if len(m.ToolArgs) > 0 {
		argsParam = string(m.ToolArgs)
	}
	var resultParam any = nil
	if len(m.ToolResult) > 0 {
		resultParam = string(m.ToolResult)
	}
	err := db.QueryRow(ctx, `
		INSERT INTO chat_messages (
			session_id, role, content, tool_call_id, tool_name,
			tool_args, tool_result
		)
		VALUES ($1, $2, NULLIF($3, ''), NULLIF($4, ''), NULLIF($5, ''),
		        $6::jsonb, $7::jsonb)
		RETURNING id`,
		sessionID, m.Role, m.Content, m.ToolCallID, m.ToolName,
		argsParam, resultParam,
	).Scan(&newID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("append message: %w", err)
	}
	if _, err := db.Exec(ctx, `
		UPDATE chat_sessions SET updated_at = now() WHERE id = $1`,
		sessionID,
	); err != nil {
		return newID, fmt.Errorf("bump updated_at: %w", err)
	}
	return newID, nil
}

// saveStagedDecisions overwrites staged_decisions JSONB and bumps updated_at.
// Called every time the chat agent mutates session state via a tool.
func saveStagedDecisions(
	ctx context.Context,
	db *sqldb.Database,
	sessionID uuid.UUID,
	d Decisions,
) error {
	jsonBytes, err := json.Marshal(d)
	if err != nil {
		return fmt.Errorf("marshal decisions: %w", err)
	}
	_, err = db.Exec(ctx, `
		UPDATE chat_sessions
		SET staged_decisions = $1::jsonb, updated_at = now()
		WHERE id = $2`,
		string(jsonBytes), sessionID,
	)
	if err != nil {
		return fmt.Errorf("save decisions: %w", err)
	}
	return nil
}

// markSessionApplied flips the session status to 'applied' after the steward
// commits via apply_decisions. Subsequent chats can still happen but the
// agent treats them as post-decision context.
func markSessionApplied(
	ctx context.Context,
	db *sqldb.Database,
	sessionID uuid.UUID,
) error {
	_, err := db.Exec(ctx, `
		UPDATE chat_sessions
		SET status = 'applied', updated_at = now()
		WHERE id = $1`,
		sessionID,
	)
	return err
}
