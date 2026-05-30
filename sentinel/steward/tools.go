// Tool definitions + dispatcher for the steward chat agent.
//
// All tools fall into one of three categories:
//   - READ:   answer "what is X?" — get_proposal_details, get_golden_record
//   - STAGE:  mutate chat_sessions.staged_decisions — accept_field,
//             reject_field, pick_conflict_alternative, accept_contact,
//             reject_contact, set_steward_reason, set_preference,
//             add_procedural_rule
//   - COMMIT: invoke enrichment via direct DB write — apply_decisions,
//             reject_proposal
//
// The commit tools are the ONLY ones that touch enrichment_proposals or
// accounts_golden. Stage tools are cheap and reversible until apply.
package steward

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"encore.dev/rlog"
	"encore.dev/storage/sqldb"

	"encore.app/enrichment"
	"github.com/google/uuid"
	"github.com/openai/openai-go"
	"github.com/openai/openai-go/shared"
	"github.com/openai/openai-go/shared/constant"
)

// stewardToolDefinitions returns the OpenAI function-calling specs for
// every steward tool. Kept in one place so additions don't drift between
// the schema and the dispatcher.
func stewardToolDefinitions() []openai.ChatCompletionToolParam {
	str := func(desc string) map[string]any {
		return map[string]any{"type": "string", "description": desc}
	}
	intDesc := func(desc string) map[string]any {
		return map[string]any{"type": "integer", "description": desc}
	}
	obj := func(props map[string]any, required ...string) shared.FunctionParameters {
		// OpenAI strict-mode rejects `null` for the required field, so we
		// materialise an empty slice when no required args are passed.
		if required == nil {
			required = []string{}
		}
		return shared.FunctionParameters{
			"type":                 "object",
			"properties":           props,
			"required":             required,
			"additionalProperties": false,
		}
	}
	tool := func(name, desc string, params shared.FunctionParameters) openai.ChatCompletionToolParam {
		return openai.ChatCompletionToolParam{
			Type: constant.ValueOf[constant.Function](),
			Function: shared.FunctionDefinitionParam{
				Name:        name,
				Description: openai.String(desc),
				Parameters:  params,
			},
		}
	}

	return []openai.ChatCompletionToolParam{
		tool("get_golden_record",
			"Look up the current golden record for an account by UUID. Use this when the steward asks 'what do we currently have?' or to show the diff against an existing record.",
			obj(map[string]any{
				"account_id": str("the golden account UUID"),
			}, "account_id"),
		),
		tool("accept_field",
			"Stage acceptance of a single field. The value will land in the golden record when apply_decisions runs. Use this when the steward says 'accept the headcount' or similar.",
			obj(map[string]any{
				"field_name": str("the field name as it appears in payload.fields (e.g. 'headcount', 'founded_year')"),
			}, "field_name"),
		),
		tool("reject_field",
			"Stage rejection of a single field with an optional reason. The value will NOT land in the golden record on apply. The reason persists to the audit log.",
			obj(map[string]any{
				"field_name": str("the field name to reject"),
				"reason":     str("optional reason for the rejection"),
			}, "field_name"),
		),
		tool("pick_conflict_alternative",
			"Resolve a conflict by picking which alternative value wins. The alternative's value REPLACES the primary value for this field on apply.",
			obj(map[string]any{
				"field_name":        str("the field with the conflict"),
				"alternative_index": intDesc("0-based index into field.conflict.alternatives"),
			}, "field_name", "alternative_index"),
		),
		tool("accept_contact",
			"Stage acceptance of a contact (person) at the given index in payload.contacts. They will be added to contacts_golden on apply.",
			obj(map[string]any{
				"index": intDesc("0-based index into payload.contacts"),
			}, "index"),
		),
		tool("reject_contact",
			"Stage rejection of a contact (person) with an optional reason. They will NOT be added to contacts_golden on apply.",
			obj(map[string]any{
				"index":  intDesc("0-based index into payload.contacts"),
				"reason": str("optional reason for the rejection"),
			}, "index"),
		),
		tool("set_steward_reason",
			"Set the steward's free-text rationale for this approval. Persists to enrichment_audit.reason on apply.",
			obj(map[string]any{
				"reason": str("the steward's rationale"),
			}, "reason"),
		),
		tool("apply_decisions",
			"Commit the staged decisions: write golden record + audit rows + Slack notify. Status flips to APPROVED. THIS IS IRREVERSIBLE. Only call when the steward explicitly confirms.",
			obj(map[string]any{}),
		),
		tool("reject_proposal",
			"Reject the entire proposal with a steward-supplied reason. Status flips to REJECTED. No golden update. THIS IS IRREVERSIBLE.",
			obj(map[string]any{
				"reason": str("the reason for rejection"),
			}, "reason"),
		),
		tool("set_preference",
			"Save a steward preference that persists across ALL future proposals (semantic memory). Examples: 'trust_crunchbase_funding', 'distrust_serp_news'. Use when the steward expresses a general preference, not a one-off decision.",
			obj(map[string]any{
				"key":   str("preference key (snake_case)"),
				"value": map[string]any{"description": "preference value — can be string, number, boolean, array"},
			}, "key", "value"),
		),
		tool("add_procedural_rule",
			"Add a procedural rule that the agent will apply on FUTURE proposals automatically (when they match the condition). Use when the steward says 'always do X for Y'.",
			obj(map[string]any{
				"description": str("human description of the rule"),
				"condition":   map[string]any{"type": "object", "description": "matcher: e.g. {\"min_confidence\":0.7,\"industries_includes_any\":[\"fintech\"]}"},
				"action":      map[string]any{"type": "object", "description": "action: e.g. {\"action\":\"auto-approve\",\"accept_fields\":\"*\"}"},
			}, "description", "condition", "action"),
		),
	}
}

// toolDispatch executes a single tool call and returns the JSON result the
// agent will see. The agent reads this back and decides whether to take
// another action or hand control back to the steward.
//
// `applied` is set to true by apply_decisions or reject_proposal so the
// caller can break the outer loop after a terminal action.
type dispatchResult struct {
	payload  string
	applied  bool
	rejected bool
}

func (c *ChatClient) dispatchTool(
	ctx context.Context,
	db *sqldb.Database,
	sessionID, proposalID uuid.UUID,
	stewardID, name, argsJSON string,
) dispatchResult {
	rlog.Info("steward tool call", "tool", name, "args", argsJSON)

	switch name {
	case "get_golden_record":
		return jsonResult(c.handleGetGolden(ctx, db, argsJSON))

	case "accept_field":
		return jsonResult(c.handleAcceptField(ctx, db, sessionID, argsJSON))

	case "reject_field":
		return jsonResult(c.handleRejectField(ctx, db, sessionID, argsJSON))

	case "pick_conflict_alternative":
		return jsonResult(c.handlePickConflict(ctx, db, sessionID, argsJSON))

	case "accept_contact":
		return jsonResult(c.handleAcceptContact(ctx, db, sessionID, argsJSON))

	case "reject_contact":
		return jsonResult(c.handleRejectContact(ctx, db, sessionID, argsJSON))

	case "set_steward_reason":
		return jsonResult(c.handleSetReason(ctx, db, sessionID, argsJSON))

	case "apply_decisions":
		r, err := c.handleApplyDecisions(ctx, db, sessionID, proposalID, stewardID)
		res := jsonResult(r, err)
		res.applied = err == nil
		return res

	case "reject_proposal":
		r, err := c.handleRejectProposal(ctx, db, proposalID, stewardID, argsJSON)
		res := jsonResult(r, err)
		res.rejected = err == nil
		return res

	case "set_preference":
		return jsonResult(c.handleSetPreference(ctx, db, stewardID, argsJSON))

	case "add_procedural_rule":
		return jsonResult(c.handleAddRule(ctx, db, stewardID, argsJSON))

	default:
		return dispatchResult{payload: toolErrorJSON("unknown tool: " + name)}
	}
}

// jsonResult is a small adapter — handlers return (any, error); we render
// either the success object or an error envelope as the agent's tool input.
func jsonResult(data any, err error) dispatchResult {
	if err != nil {
		return dispatchResult{payload: toolErrorJSON(err.Error())}
	}
	out, mErr := json.Marshal(data)
	if mErr != nil {
		return dispatchResult{payload: toolErrorJSON("marshal: " + mErr.Error())}
	}
	return dispatchResult{payload: string(out)}
}

func toolErrorJSON(msg string) string {
	out, _ := json.Marshal(map[string]any{"error": msg})
	return string(out)
}

// -----------------------------------------------------------------------------
// Read tools
// -----------------------------------------------------------------------------

func (c *ChatClient) handleGetGolden(ctx context.Context, db *sqldb.Database, argsJSON string) (any, error) {
	var args struct {
		AccountID string `json:"account_id"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("invalid args: %w", err)
	}
	accountUID, err := uuid.Parse(args.AccountID)
	if err != nil {
		return nil, fmt.Errorf("invalid account id: %w", err)
	}
	var (
		name, domain, dataStr string
	)
	err = db.QueryRow(ctx, `
		SELECT name, domain, data::text FROM accounts_golden WHERE id = $1`,
		accountUID,
	).Scan(&name, &domain, &dataStr)
	if err != nil {
		return nil, fmt.Errorf("load golden: %w", err)
	}
	var data map[string]any
	_ = json.Unmarshal([]byte(dataStr), &data)
	return map[string]any{
		"id":     args.AccountID,
		"name":   name,
		"domain": domain,
		"data":   data,
	}, nil
}

// -----------------------------------------------------------------------------
// Stage tools — mutate staged_decisions
// -----------------------------------------------------------------------------

func (c *ChatClient) handleAcceptField(ctx context.Context, db *sqldb.Database, sessionID uuid.UUID, argsJSON string) (any, error) {
	var args struct {
		FieldName string `json:"field_name"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("invalid args: %w", err)
	}
	if args.FieldName == "" {
		return nil, fmt.Errorf("field_name is required")
	}
	sess, err := loadSession(ctx, db, sessionID)
	if err != nil {
		return nil, err
	}
	d := sess.StagedDecisions
	// Remove from rejected if present.
	d.RejectedFields = filterRejected(d.RejectedFields, args.FieldName)
	// Add to accepted if not already present.
	if !contains(d.AcceptedFields, args.FieldName) {
		d.AcceptedFields = append(d.AcceptedFields, args.FieldName)
	}
	if err := saveStagedDecisions(ctx, db, sessionID, d); err != nil {
		return nil, err
	}
	return map[string]any{"status": "staged_accept", "field": args.FieldName, "decisions": d}, nil
}

func (c *ChatClient) handleRejectField(ctx context.Context, db *sqldb.Database, sessionID uuid.UUID, argsJSON string) (any, error) {
	var args struct {
		FieldName string `json:"field_name"`
		Reason    string `json:"reason,omitempty"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("invalid args: %w", err)
	}
	if args.FieldName == "" {
		return nil, fmt.Errorf("field_name is required")
	}
	sess, err := loadSession(ctx, db, sessionID)
	if err != nil {
		return nil, err
	}
	d := sess.StagedDecisions
	// Remove from accepted.
	d.AcceptedFields = removeString(d.AcceptedFields, args.FieldName)
	// Replace any existing rejection for this field with the new one.
	d.RejectedFields = filterRejected(d.RejectedFields, args.FieldName)
	d.RejectedFields = append(d.RejectedFields, enrichment.RejectedField{Name: args.FieldName, Reason: args.Reason})
	if err := saveStagedDecisions(ctx, db, sessionID, d); err != nil {
		return nil, err
	}
	return map[string]any{"status": "staged_reject", "field": args.FieldName, "decisions": d}, nil
}

func (c *ChatClient) handlePickConflict(ctx context.Context, db *sqldb.Database, sessionID uuid.UUID, argsJSON string) (any, error) {
	var args struct {
		FieldName        string `json:"field_name"`
		AlternativeIndex int    `json:"alternative_index"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("invalid args: %w", err)
	}
	sess, err := loadSession(ctx, db, sessionID)
	if err != nil {
		return nil, err
	}
	d := sess.StagedDecisions
	if d.ConflictResolutions == nil {
		d.ConflictResolutions = map[string]int{}
	}
	d.ConflictResolutions[args.FieldName] = args.AlternativeIndex
	if err := saveStagedDecisions(ctx, db, sessionID, d); err != nil {
		return nil, err
	}
	return map[string]any{"status": "conflict_resolved", "field": args.FieldName, "index": args.AlternativeIndex}, nil
}

func (c *ChatClient) handleAcceptContact(ctx context.Context, db *sqldb.Database, sessionID uuid.UUID, argsJSON string) (any, error) {
	var args struct {
		Index int `json:"index"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("invalid args: %w", err)
	}
	sess, err := loadSession(ctx, db, sessionID)
	if err != nil {
		return nil, err
	}
	d := sess.StagedDecisions
	d.RejectedContacts = filterRejectedContacts(d.RejectedContacts, args.Index)
	if !containsInt(d.AcceptedContacts, args.Index) {
		d.AcceptedContacts = append(d.AcceptedContacts, args.Index)
	}
	if err := saveStagedDecisions(ctx, db, sessionID, d); err != nil {
		return nil, err
	}
	return map[string]any{"status": "contact_accepted", "index": args.Index}, nil
}

func (c *ChatClient) handleRejectContact(ctx context.Context, db *sqldb.Database, sessionID uuid.UUID, argsJSON string) (any, error) {
	var args struct {
		Index  int    `json:"index"`
		Reason string `json:"reason,omitempty"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("invalid args: %w", err)
	}
	sess, err := loadSession(ctx, db, sessionID)
	if err != nil {
		return nil, err
	}
	d := sess.StagedDecisions
	d.AcceptedContacts = removeInt(d.AcceptedContacts, args.Index)
	d.RejectedContacts = filterRejectedContacts(d.RejectedContacts, args.Index)
	d.RejectedContacts = append(d.RejectedContacts, enrichment.RejectedContact{Index: args.Index, Reason: args.Reason})
	if err := saveStagedDecisions(ctx, db, sessionID, d); err != nil {
		return nil, err
	}
	return map[string]any{"status": "contact_rejected", "index": args.Index}, nil
}

func (c *ChatClient) handleSetReason(ctx context.Context, db *sqldb.Database, sessionID uuid.UUID, argsJSON string) (any, error) {
	var args struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("invalid args: %w", err)
	}
	sess, err := loadSession(ctx, db, sessionID)
	if err != nil {
		return nil, err
	}
	d := sess.StagedDecisions
	d.StewardReason = args.Reason
	if err := saveStagedDecisions(ctx, db, sessionID, d); err != nil {
		return nil, err
	}
	return map[string]any{"status": "reason_set", "reason": args.Reason}, nil
}

// -----------------------------------------------------------------------------
// Commit tools — actually mutate proposal + golden
// -----------------------------------------------------------------------------

func (c *ChatClient) handleApplyDecisions(ctx context.Context, db *sqldb.Database, sessionID, proposalID uuid.UUID, stewardID string) (any, error) {
	sess, err := loadSession(ctx, db, sessionID)
	if err != nil {
		return nil, err
	}
	// Translate steward.Decisions → enrichment.Decisions.
	ed := enrichment.Decisions{
		AcceptedFields:      sess.StagedDecisions.AcceptedFields,
		RejectedFields:      sess.StagedDecisions.RejectedFields,
		ConflictResolutions: sess.StagedDecisions.ConflictResolutions,
		AcceptedContacts:    sess.StagedDecisions.AcceptedContacts,
		RejectedContacts:    sess.StagedDecisions.RejectedContacts,
		StewardReason:       sess.StagedDecisions.StewardReason,
	}
	res, err := enrichment.ApproveProposal(ctx, proposalID.String(), &enrichment.ApproveRequest{Decisions: &ed})
	if err != nil {
		return nil, fmt.Errorf("apply: %w", err)
	}
	if err := markSessionApplied(ctx, db, sessionID); err != nil {
		rlog.Warn("mark session applied failed", "err", err.Error())
	}
	return res, nil
}

func (c *ChatClient) handleRejectProposal(ctx context.Context, db *sqldb.Database, proposalID uuid.UUID, stewardID, argsJSON string) (any, error) {
	var args struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("invalid args: %w", err)
	}
	if strings.TrimSpace(args.Reason) == "" {
		return nil, fmt.Errorf("rejection reason is required")
	}
	res, err := enrichment.RejectProposal(ctx, proposalID.String(), &enrichment.RejectRequest{Reason: args.Reason})
	return res, err
}

// -----------------------------------------------------------------------------
// Memory tools — preferences + procedural rules
// -----------------------------------------------------------------------------

func (c *ChatClient) handleSetPreference(ctx context.Context, db *sqldb.Database, stewardID, argsJSON string) (any, error) {
	var args struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("invalid args: %w", err)
	}
	if args.Key == "" {
		return nil, fmt.Errorf("key is required")
	}
	// Load existing prefs.
	var prefsStr string
	prefs := map[string]json.RawMessage{}
	err := db.QueryRow(ctx, `
		SELECT preferences::text FROM steward_preferences WHERE steward_id = $1`,
		stewardID,
	).Scan(&prefsStr)
	if err == nil {
		_ = json.Unmarshal([]byte(prefsStr), &prefs)
	}
	prefs[args.Key] = args.Value
	merged, _ := json.Marshal(prefs)
	if _, err := db.Exec(ctx, `
		INSERT INTO steward_preferences (steward_id, preferences, updated_at)
		VALUES ($1, $2::jsonb, now())
		ON CONFLICT (steward_id)
		DO UPDATE SET preferences = EXCLUDED.preferences, updated_at = now()`,
		stewardID, string(merged),
	); err != nil {
		return nil, fmt.Errorf("upsert preferences: %w", err)
	}
	return map[string]any{"status": "preference_set", "key": args.Key}, nil
}

func (c *ChatClient) handleAddRule(ctx context.Context, db *sqldb.Database, stewardID, argsJSON string) (any, error) {
	var args struct {
		Description string          `json:"description"`
		Condition   json.RawMessage `json:"condition"`
		Action      json.RawMessage `json:"action"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("invalid args: %w", err)
	}
	if args.Description == "" {
		return nil, fmt.Errorf("description is required")
	}
	var newID uuid.UUID
	if err := db.QueryRow(ctx, `
		INSERT INTO procedural_rules (steward_id, description, condition_json, action_json)
		VALUES ($1, $2, $3::jsonb, $4::jsonb)
		RETURNING id`,
		stewardID, args.Description, string(args.Condition), string(args.Action),
	).Scan(&newID); err != nil {
		return nil, fmt.Errorf("insert rule: %w", err)
	}
	return map[string]any{"status": "rule_added", "id": newID.String(), "description": args.Description}, nil
}

// -----------------------------------------------------------------------------
// Slice helpers
// -----------------------------------------------------------------------------

func contains(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}

func containsInt(haystack []int, needle int) bool {
	for _, n := range haystack {
		if n == needle {
			return true
		}
	}
	return false
}

func removeString(s []string, x string) []string {
	out := s[:0]
	for _, v := range s {
		if v != x {
			out = append(out, v)
		}
	}
	return out
}

func removeInt(s []int, x int) []int {
	out := s[:0]
	for _, v := range s {
		if v != x {
			out = append(out, v)
		}
	}
	return out
}

func filterRejected(rs []enrichment.RejectedField, name string) []enrichment.RejectedField {
	out := rs[:0]
	for _, r := range rs {
		if r.Name != name {
			out = append(out, r)
		}
	}
	return out
}

func filterRejectedContacts(rs []enrichment.RejectedContact, idx int) []enrichment.RejectedContact {
	out := rs[:0]
	for _, r := range rs {
		if r.Index != idx {
			out = append(out, r)
		}
	}
	return out
}
