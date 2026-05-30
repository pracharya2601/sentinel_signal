// HTTP API surface for the queue console (see console.go).
//
//   POST /console/sessions                 — get-or-create the steward console
//   POST /console/sessions/:id/messages    — send a message, run the agent
//   POST /console/sessions/:id/confirm      — execute the staged bulk action
//   POST /console/sessions/:id/cancel       — discard the staged bulk action
//
// Confirm is the ONLY commit path, and it's triggered by the human (the
// one-click confirm button), never by the agent — see the safety model note
// in console.go.
package steward

import (
	"context"
	"fmt"
	"strings"

	"encore.dev/rlog"

	"encore.app/enrichment"
	"github.com/google/uuid"
)

// OpenConsole returns the steward's queue-console session, seeding an opening
// greeting on first creation.
//
//encore:api public method=POST path=/console/sessions
func (s *Service) OpenConsole(ctx context.Context) (*ConsoleSessionRecord, error) {
	sessionID, isNew, err := getOrCreateConsoleSession(ctx, sentinelDB, stewardID)
	if err != nil {
		return nil, fmt.Errorf("get-or-create console session: %w", err)
	}
	if isNew {
		greeting := "I'm your queue console — I can triage the whole pending queue with you. Try \"approve the high-confidence ones\", \"show me anything with conflicts\", or \"reject everything under 0.5\". I'll line up the action and you confirm it with one click."
		if _, err := appendConsoleMessage(ctx, sentinelDB, sessionID, ChatMessage{Role: "assistant", Content: greeting}); err != nil {
			rlog.Warn("seed console greeting failed", "err", err.Error())
		}
	}
	return loadConsoleSession(ctx, sentinelDB, sessionID)
}

// SendConsoleMessageRequest is the body for POST /console/sessions/:id/messages.
type SendConsoleMessageRequest struct {
	Text string `json:"text"`
}

// SendConsoleMessage appends the steward's message and runs one agent turn.
//
//encore:api public method=POST path=/console/sessions/:id/messages
func (s *Service) SendConsoleMessage(ctx context.Context, id string, req *SendConsoleMessageRequest) (*ConsoleSessionRecord, error) {
	if req == nil || strings.TrimSpace(req.Text) == "" {
		return nil, fmt.Errorf("text is required")
	}
	sessionID, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("invalid console session id %q: %w", id, err)
	}
	if _, err := appendConsoleMessage(ctx, sentinelDB, sessionID, ChatMessage{Role: "user", Content: req.Text}); err != nil {
		return nil, fmt.Errorf("append user message: %w", err)
	}
	if err := s.chat.RunConsoleTurn(ctx, sentinelDB, sessionID, stewardID); err != nil {
		_, _ = appendConsoleMessage(ctx, sentinelDB, sessionID, ChatMessage{
			Role:    "assistant",
			Content: fmt.Sprintf("Sorry — I hit an error: %s", err.Error()),
		})
	}
	return loadConsoleSession(ctx, sentinelDB, sessionID)
}

// ConfirmConsoleAction executes the staged bulk action by looping the existing
// enrichment approve/reject endpoints, then clears the staged action and posts
// a summary message. This is the human-triggered commit path.
//
//encore:api public method=POST path=/console/sessions/:id/confirm
func (s *Service) ConfirmConsoleAction(ctx context.Context, id string) (*ConsoleSessionRecord, error) {
	sessionID, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("invalid console session id %q: %w", id, err)
	}
	sess, err := loadConsoleSession(ctx, sentinelDB, sessionID)
	if err != nil {
		return nil, fmt.Errorf("load console session: %w", err)
	}
	if sess.PendingAction == nil || len(sess.PendingAction.Items) == 0 {
		return nil, fmt.Errorf("nothing staged to confirm")
	}
	pa := sess.PendingAction

	var ok, failed int
	var done []string
	for _, item := range pa.Items {
		if pa.Action == "approve" {
			if _, err := enrichment.ApproveProposal(ctx, item.ProposalID, &enrichment.ApproveRequest{}); err != nil {
				failed++
				rlog.Warn("console bulk approve failed", "proposal_id", item.ProposalID, "err", err.Error())
				continue
			}
		} else {
			if _, err := enrichment.RejectProposal(ctx, item.ProposalID, &enrichment.RejectRequest{Reason: pa.Reason}); err != nil {
				failed++
				rlog.Warn("console bulk reject failed", "proposal_id", item.ProposalID, "err", err.Error())
				continue
			}
		}
		ok++
		done = append(done, item.CompanyName)
	}

	// Clear the staged action so it can't be re-confirmed.
	if err := saveConsolePendingAction(ctx, sentinelDB, sessionID, nil); err != nil {
		rlog.Warn("clear pending action after confirm failed", "err", err.Error())
	}

	verb := map[string]string{"approve": "Approved", "reject": "Rejected"}[pa.Action]
	summary := fmt.Sprintf("%s %d proposal%s", verb, ok, plural(ok))
	if len(done) > 0 {
		summary += ": " + strings.Join(done, ", ")
	}
	summary += "."
	if failed > 0 {
		summary += fmt.Sprintf(" %d could not be processed (they may no longer be pending).", failed)
	}
	if _, err := appendConsoleMessage(ctx, sentinelDB, sessionID, ChatMessage{Role: "assistant", Content: summary}); err != nil {
		rlog.Warn("append confirm summary failed", "err", err.Error())
	}

	rlog.Info("console bulk action confirmed", "action", pa.Action, "ok", ok, "failed", failed, "steward_id", stewardID)
	return loadConsoleSession(ctx, sentinelDB, sessionID)
}

// CancelConsoleAction discards the staged bulk action without executing it.
//
//encore:api public method=POST path=/console/sessions/:id/cancel
func (s *Service) CancelConsoleAction(ctx context.Context, id string) (*ConsoleSessionRecord, error) {
	sessionID, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("invalid console session id %q: %w", id, err)
	}
	if err := saveConsolePendingAction(ctx, sentinelDB, sessionID, nil); err != nil {
		return nil, fmt.Errorf("cancel staged action: %w", err)
	}
	if _, err := appendConsoleMessage(ctx, sentinelDB, sessionID, ChatMessage{Role: "assistant", Content: "Cleared the staged action. Nothing was changed."}); err != nil {
		rlog.Warn("append cancel note failed", "err", err.Error())
	}
	return loadConsoleSession(ctx, sentinelDB, sessionID)
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
