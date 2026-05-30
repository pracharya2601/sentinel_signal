// Command-center metrics — the GET /overview rollup that powers the
// platform landing page.
//
// Almost every number here is computed live from the database so the demo
// holds up under "where does that come from?" questioning. The only derived
// figures are the labeled estimates (AnalystHoursSaved) — see the struct
// comments. Nothing here mutates state.
package enrichment

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// stalenessWindowDays is the freshness SLA: a golden record not re-verified
// within this many days is considered stale. Surfaced on the overview and as
// per-record badges. 90 days is a conservative firmographic refresh cadence.
const stalenessWindowDays = 90

// OverviewMetrics is the wire shape for GET /overview. Every `Real*` field is
// a live COUNT/SUM/AVG over the database. EstAnalystHoursSaved is the one
// derived figure — labeled in the UI as an estimate.
type OverviewMetrics struct {
	// System of record (real).
	AccountsUnderManagement int `json:"accounts_under_management"`
	FactsUnderManagement    int `json:"facts_under_management"`
	ContactsTotal           int `json:"contacts_total"`

	// Steward workload (real).
	PendingReview int `json:"pending_review"`
	OpenConflicts int `json:"open_conflicts"`

	// Lifecycle throughput (real).
	ApprovedTotal   int `json:"approved_total"`
	RejectedTotal   int `json:"rejected_total"`
	MergesTotal     int `json:"merges_total"`
	AuditEventTotal int `json:"audit_event_total"`
	Activity7d      int `json:"activity_7d"`

	// Data health (real).
	StaleRecords        int     `json:"stale_records"`
	StalenessWindowDays int     `json:"staleness_window_days"`
	AvgConfidence       float64 `json:"avg_confidence"`
	LastActivityAt      string  `json:"last_activity_at,omitempty"`

	// Derived estimate — clearly labeled in the UI. We credit ~6 minutes of
	// analyst time per verified-and-promoted fact (manual sourcing +
	// cross-checking + CRM entry). EstAnalystHoursSaved = facts * 0.1h.
	EstAnalystHoursSaved float64 `json:"est_analyst_hours_saved"`

	// MinutesPerFact is surfaced so the UI can show the assumption behind the
	// estimate (transparency under questioning).
	MinutesPerFact float64 `json:"minutes_per_fact"`
}

// Overview returns the command-center rollup. All counts are a single round
// trip each; the dataset is small (hackathon scale) so we favour clarity over
// a hand-rolled mega-query.
//
//encore:api public method=GET path=/overview
func (s *Service) Overview(ctx context.Context) (*OverviewMetrics, error) {
	m := &OverviewMetrics{
		StalenessWindowDays: stalenessWindowDays,
		MinutesPerFact:      6,
	}

	// System of record: accounts, total facts (sum of JSONB keys), contacts.
	if err := sentinelDB.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM accounts_golden),
			COALESCE((SELECT SUM(k.cnt) FROM accounts_golden a
				CROSS JOIN LATERAL (SELECT count(*) AS cnt FROM jsonb_object_keys(a.data)) k), 0),
			(SELECT count(*) FROM contacts_golden)
	`).Scan(&m.AccountsUnderManagement, &m.FactsUnderManagement, &m.ContactsTotal); err != nil {
		return nil, fmt.Errorf("overview: system-of-record counts: %w", err)
	}

	// Steward workload: pending + conflicting are live proposal state.
	if err := sentinelDB.QueryRow(ctx, `
		SELECT
			count(*) FILTER (WHERE status = 'PENDING'),
			count(*) FILTER (WHERE status = 'PENDING' AND has_conflict)
		FROM enrichment_proposals
	`).Scan(&m.PendingReview, &m.OpenConflicts); err != nil {
		return nil, fmt.Errorf("overview: proposal counts: %w", err)
	}

	// Lifecycle throughput is audit-derived so it reflects the full history of
	// the system of record — approvals, rejections, and promotions (merges)
	// are recorded as audit actions. (Counting approvals off the proposals
	// table would miss historical records whose proposal rows have been
	// pruned, undercounting against merges.)
	var lastActivity sql.NullTime
	if err := sentinelDB.QueryRow(ctx, `
		SELECT
			count(*),
			count(*) FILTER (WHERE action = 'approved'),
			count(*) FILTER (WHERE action = 'rejected'),
			count(*) FILTER (WHERE action = 'promoted'),
			count(*) FILTER (WHERE created_at > now() - interval '7 days'),
			max(created_at)
		FROM enrichment_audit
	`).Scan(&m.AuditEventTotal, &m.ApprovedTotal, &m.RejectedTotal, &m.MergesTotal, &m.Activity7d, &lastActivity); err != nil {
		return nil, fmt.Errorf("overview: audit counts: %w", err)
	}
	if lastActivity.Valid {
		m.LastActivityAt = lastActivity.Time.UTC().Format(time.RFC3339)
	}

	// Data health: stale golden records (not refreshed within the SLA window).
	if err := sentinelDB.QueryRow(ctx, fmt.Sprintf(`
		SELECT count(*) FROM accounts_golden
		WHERE updated_at < now() - interval '%d days'
	`, stalenessWindowDays)).Scan(&m.StaleRecords); err != nil {
		return nil, fmt.Errorf("overview: stale records: %w", err)
	}

	// Average confidence across promoted (approved) proposals — the strength
	// of what actually made it into the system of record. Exclude
	// confidence=0 rows: those are contact-only proposals (no firmographic
	// fields to score), which would otherwise drag the average down and
	// misrepresent the quality of the firmographic record.
	var avg sql.NullFloat64
	if err := sentinelDB.QueryRow(ctx, `
		SELECT avg(confidence) FROM enrichment_proposals
		WHERE status = 'APPROVED' AND confidence > 0
	`).Scan(&avg); err != nil {
		return nil, fmt.Errorf("overview: avg confidence: %w", err)
	}
	if avg.Valid {
		m.AvgConfidence = avg.Float64
	}

	// Derived estimate (labeled in UI).
	m.EstAnalystHoursSaved = float64(m.FactsUnderManagement) * (m.MinutesPerFact / 60.0)

	return m, nil
}
