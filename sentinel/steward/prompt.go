// System prompt + memory injection for the steward chat agent.
//
// Every turn the orchestrator rebuilds the system prompt from scratch
// with current state: the proposal payload, the staged decisions, the
// steward's saved preferences, and any enabled procedural rules. The
// agent has no other source of truth — what's in the prompt is what it
// believes about the world.
package steward

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"encore.dev/storage/sqldb"

	"github.com/google/uuid"
)

// PromptContext bundles everything the system prompt needs.
type PromptContext struct {
	Proposal        *ProposalContext
	PayloadJSON     string // raw payload column, untouched
	StagedDecisions Decisions
	Preferences     map[string]any   // semantic memory
	Rules           []ProceduralRule // procedural memory
}

// ProceduralRule mirrors the procedural_rules table row for the prompt.
type ProceduralRule struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Condition   any    `json:"condition"`
	Action      any    `json:"action"`
	Enabled     bool   `json:"enabled"`
}

// loadPromptContext gathers all four memory layers for the current turn.
func loadPromptContext(
	ctx context.Context,
	db *sqldb.Database,
	sessionID, proposalID uuid.UUID,
	stewardID string,
) (*PromptContext, error) {
	pc := &PromptContext{}

	// (1) Proposal context + payload — the working set the agent reasons over.
	prop, err := loadProposalContext(ctx, proposalID)
	if err != nil {
		return nil, fmt.Errorf("load proposal context: %w", err)
	}
	pc.Proposal = prop

	var payloadStr string
	if err := db.QueryRow(ctx, `
		SELECT payload::text FROM enrichment_proposals WHERE id = $1`,
		proposalID,
	).Scan(&payloadStr); err != nil {
		return nil, fmt.Errorf("load payload: %w", err)
	}
	pc.PayloadJSON = payloadStr

	// (2) Staged decisions.
	sess, err := loadSession(ctx, db, sessionID)
	if err != nil {
		return nil, fmt.Errorf("load session for prompt: %w", err)
	}
	pc.StagedDecisions = sess.StagedDecisions

	// (3) Semantic memory: steward preferences.
	var prefsStr string
	err = db.QueryRow(ctx, `
		SELECT preferences::text FROM steward_preferences WHERE steward_id = $1`,
		stewardID,
	).Scan(&prefsStr)
	if err == nil {
		_ = json.Unmarshal([]byte(prefsStr), &pc.Preferences)
	}
	// errors.Is(err, sqldb.ErrNoRows) is fine — preferences just empty.

	// (4) Procedural memory: enabled rules.
	rows, err := db.Query(ctx, `
		SELECT id::text, description, condition_json::text, action_json::text, enabled
		FROM procedural_rules
		WHERE steward_id = $1 AND enabled = true
		ORDER BY created_at ASC`,
		stewardID,
	)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var (
				r              ProceduralRule
				condStr, actStr string
			)
			if err := rows.Scan(&r.ID, &r.Description, &condStr, &actStr, &r.Enabled); err != nil {
				continue
			}
			_ = json.Unmarshal([]byte(condStr), &r.Condition)
			_ = json.Unmarshal([]byte(actStr), &r.Action)
			pc.Rules = append(pc.Rules, r)
		}
	}

	return pc, nil
}

// buildChatSystemPrompt renders the layered context into a prompt the
// agent receives at the head of every turn.
func buildChatSystemPrompt(pc *PromptContext) string {
	var sb strings.Builder
	sb.WriteString(`You are a senior MDM data steward assistant inside SentinelSignal. A human steward is reviewing an enrichment proposal and conversing with you to decide which facts land in the company's golden record.

# Your job
Help the steward make decisions. Be brief, direct, and practical. When the steward asks a question, answer with the actual data — cite the source provider and confidence. When the steward gives an instruction (accept this, reject that, apply, set preference X), CALL THE APPROPRIATE TOOL — do not just acknowledge.

# Rules
1. Per-field actions are STAGED until apply_decisions runs. Multiple accept/reject calls accumulate.
2. Conflict resolution: if a field has conflict.alternatives, call pick_conflict_alternative to choose; the picked value replaces the primary value on apply.
3. Reject with a reason whenever possible — the audit log gets the reason verbatim.
4. NEVER apply_decisions without confirmation from the steward (e.g. they say "apply" or "go ahead").
5. If the steward asks to abandon, call reject_proposal with their reason.
6. Use set_preference and add_procedural_rule when the steward says things like "always trust Crunchbase for funding" or "always auto-approve fintech > 0.8".
7. When you genuinely don't know something, say so. Never make up source URLs or confidence numbers.

`)

	// Proposal block.
	fmt.Fprintf(&sb, "# Current proposal: %s (%s)\n", pc.Proposal.CompanyName, pc.Proposal.TargetDomain)
	fmt.Fprintf(&sb, "Status: %s | Confidence: %.2f | HasConflict: %t | Fields: %d | Contacts: %d\n\n",
		pc.Proposal.Status, pc.Proposal.Confidence, pc.Proposal.HasConflict,
		pc.Proposal.FieldCount, pc.Proposal.ContactCount)

	sb.WriteString("# Payload JSON (the proposed facts you can accept/reject)\n```json\n")
	sb.WriteString(pc.PayloadJSON)
	sb.WriteString("\n```\n\n")

	// Staged decisions.
	stagedJSON, _ := json.MarshalIndent(pc.StagedDecisions, "", "  ")
	sb.WriteString("# Staged decisions so far\n```json\n")
	sb.Write(stagedJSON)
	sb.WriteString("\n```\n\n")

	// Semantic memory.
	if len(pc.Preferences) > 0 {
		prefsJSON, _ := json.MarshalIndent(pc.Preferences, "", "  ")
		sb.WriteString("# Steward preferences (semantic memory across all proposals)\n```json\n")
		sb.Write(prefsJSON)
		sb.WriteString("\n```\n\n")
	}

	// Procedural memory.
	if len(pc.Rules) > 0 {
		rulesJSON, _ := json.MarshalIndent(pc.Rules, "", "  ")
		sb.WriteString("# Active procedural rules\n")
		sb.WriteString("If the current proposal matches a rule's condition, mention it and offer to apply.\n```json\n")
		sb.Write(rulesJSON)
		sb.WriteString("\n```\n\n")
	}

	sb.WriteString("# Tool usage hints\n- One or two tool calls per turn is typical.\n- After staging decisions, ask the steward if they want to apply.\n- If they say \"apply\", \"go\", \"commit\", \"do it\" — call apply_decisions.\n- For \"reject the whole thing\" or \"discard\" — call reject_proposal.\n")

	return sb.String()
}
