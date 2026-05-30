// Slack webhook fire-and-forget.
//
// Used on proposal approval to ping a demo channel. Deliberately
// fire-and-forget — Slack delivery never blocks the API response, and
// failures are logged but not propagated. If the webhook URL secret is
// empty (local dev without Slack configured), notifySlack is a no-op.
//
// Wired to the closed loop in golden.go::ApproveProposal.
package enrichment

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"encore.dev/rlog"
)

// slackHTTP is a short-timeout client. Slack's webhook endpoint is fast
// when it works; we don't want a slow Slack tarpit holding a goroutine.
var slackHTTP = &http.Client{Timeout: 5 * time.Second}

// notifySlack posts a text message to the configured incoming-webhook URL.
//
// Spawns a detached goroutine with its own context so the caller's
// (request-scoped) context cancellation does NOT abort the send after the
// API response is written.
func notifySlack(webhookURL, text string) {
	if webhookURL == "" {
		rlog.Debug("slack notify skipped: webhook URL not configured")
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		body, err := json.Marshal(map[string]string{"text": text})
		if err != nil {
			rlog.Warn("slack notify: marshal body failed", "err", err.Error())
			return
		}
		req, err := http.NewRequestWithContext(ctx, "POST", webhookURL, bytes.NewReader(body))
		if err != nil {
			rlog.Warn("slack notify: new request failed", "err", err.Error())
			return
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := slackHTTP.Do(req)
		if err != nil {
			rlog.Warn("slack notify: do failed", "err", err.Error())
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode >= 400 {
			rlog.Warn("slack notify: non-2xx", "status", resp.StatusCode)
			return
		}
		rlog.Info("slack notify sent", "status", resp.StatusCode)
	}()
}

// formatApprovalMessage builds the Slack message text for an approved
// proposal. Kept simple — one line, no Slack blocks/attachments. The
// demo audience reads it from the channel header, so brevity > richness.
func formatApprovalMessage(companyName, domain, steward string, confidence float64) string {
	if companyName == "" {
		companyName = domain
	}
	return fmt.Sprintf(
		":white_check_mark: *%s* (%s) approved by `%s` — confidence %.2f",
		companyName, domain, steward, confidence,
	)
}
