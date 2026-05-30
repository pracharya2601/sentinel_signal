// Refresh policy — the steward-owned data-freshness control plane API.
//
// GET /refresh-policy returns the persisted policy plus two kinds of numbers:
//   - REAL, from our own golden records: how many accounts we manage and how
//     many are due for re-verification right now (updated_at older than the
//     configured TTL floor).
//   - ILLUSTRATIVE projected load at enterprise scale: a transparent calc
//     (in-scope ÷ refresh interval × change-drift rate) so the "how does this
//     scale to millions" story is visible and labeled, not fabricated.
//
// PUT /refresh-policy saves the policy. The scheduler/signal pipeline that
// CONSUMES the policy is v2 — see HACKATHON-PITCH §9 Mode 2.
package enrichment

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// RefreshPolicy is the persisted, steward-editable config.
type RefreshPolicy struct {
	ScopeRules  map[string]bool `json:"scope_rules"`
	Signals     map[string]bool `json:"signals"`
	TTLDays     int             `json:"ttl_days"`
	DailyBudget int             `json:"daily_budget"`
}

// RefreshPolicyView is the GET response: the policy + live + projected stats.
type RefreshPolicyView struct {
	Policy RefreshPolicy `json:"policy"`

	// Live, from our own system of record.
	AccountsManaged int    `json:"accounts_managed"`
	DueNow          int    `json:"due_now"`
	UpdatedAt       string `json:"updated_at"`

	// Illustrative projection at enterprise scale (labeled in the UI). The
	// inputs are surfaced so the math is transparent, not a magic number.
	EstCompaniesInScope  int     `json:"est_companies_in_scope"`
	RefreshIntervalDays  int     `json:"refresh_interval_days"`
	ChangeDriftRate      float64 `json:"change_drift_rate"`
	EstDuePerDay         int     `json:"est_due_per_day"`
	EstDeepScrapesPerDay int     `json:"est_deep_scrapes_per_day"`
	WithinBudget         bool    `json:"within_budget"`
}

// scopeWeights are the illustrative in-scope company counts each engagement
// rule contributes at a representative enterprise. Labeled illustrative in the
// UI — they assume a connected CRM (the v2 connector), which we don't have on
// stage. Tuned to tell the 1M→<1k story honestly.
var scopeWeights = map[string]int{
	"open_opportunities": 4000,
	"renewals_90d":       1500,
	"icp_tier1":          30000,
	"watchlist":          200,
}

const (
	// Effective re-verification cadence for in-scope accounts (weekly), and
	// the share of "due" probes that actually show drift and need a deep
	// scrape. Both are surfaced in the response so the calc is auditable.
	refreshIntervalDays = 7
	changeDriftRate     = 0.30
)

// GetRefreshPolicy returns the policy and computed stats.
//
//encore:api public method=GET path=/refresh-policy
func (s *Service) GetRefreshPolicy(ctx context.Context) (*RefreshPolicyView, error) {
	p, updatedAt, err := loadRefreshPolicy(ctx)
	if err != nil {
		return nil, err
	}

	view := &RefreshPolicyView{
		Policy:              *p,
		RefreshIntervalDays: refreshIntervalDays,
		ChangeDriftRate:     changeDriftRate,
		UpdatedAt:           updatedAt,
	}

	// REAL: accounts under management + how many are past the TTL floor now.
	if err := sentinelDB.QueryRow(ctx,
		`SELECT count(*) FROM accounts_golden`,
	).Scan(&view.AccountsManaged); err != nil {
		return nil, fmt.Errorf("refresh policy: count accounts: %w", err)
	}
	if err := sentinelDB.QueryRow(ctx, fmt.Sprintf(
		`SELECT count(*) FROM accounts_golden WHERE updated_at < now() - interval '%d days'`,
		p.TTLDays,
	)).Scan(&view.DueNow); err != nil {
		return nil, fmt.Errorf("refresh policy: count due: %w", err)
	}

	// ILLUSTRATIVE: projected load at enterprise scale from the enabled scope
	// rules (transparent: in-scope ÷ interval × drift, vs the daily budget).
	for rule, on := range p.ScopeRules {
		if on {
			view.EstCompaniesInScope += scopeWeights[rule]
		}
	}
	if refreshIntervalDays > 0 {
		view.EstDuePerDay = view.EstCompaniesInScope / refreshIntervalDays
	}
	view.EstDeepScrapesPerDay = int(float64(view.EstDuePerDay) * changeDriftRate)
	view.WithinBudget = view.EstDeepScrapesPerDay <= p.DailyBudget

	return view, nil
}

// UpdateRefreshPolicy persists the steward's policy edits.
//
//encore:api public method=PUT path=/refresh-policy
func (s *Service) UpdateRefreshPolicy(ctx context.Context, p *RefreshPolicy) (*RefreshPolicyView, error) {
	if p == nil {
		return nil, fmt.Errorf("refresh policy: nil body")
	}
	if p.TTLDays < 1 {
		p.TTLDays = 1
	}
	if p.DailyBudget < 0 {
		p.DailyBudget = 0
	}
	scopeJSON, err := json.Marshal(nonNilMap(p.ScopeRules))
	if err != nil {
		return nil, fmt.Errorf("refresh policy: marshal scope: %w", err)
	}
	signalsJSON, err := json.Marshal(nonNilMap(p.Signals))
	if err != nil {
		return nil, fmt.Errorf("refresh policy: marshal signals: %w", err)
	}
	if _, err := sentinelDB.Exec(ctx, `
		UPDATE refresh_policy
		SET scope_rules = $1::jsonb, signals = $2::jsonb,
		    ttl_days = $3, daily_budget = $4, updated_at = now()
		WHERE id = 1`,
		string(scopeJSON), string(signalsJSON), p.TTLDays, p.DailyBudget,
	); err != nil {
		return nil, fmt.Errorf("refresh policy: update: %w", err)
	}
	return s.GetRefreshPolicy(ctx)
}

func loadRefreshPolicy(ctx context.Context) (*RefreshPolicy, string, error) {
	var (
		scopeStr   string
		signalsStr string
		updatedAt  time.Time
		p          RefreshPolicy
	)
	if err := sentinelDB.QueryRow(ctx, `
		SELECT scope_rules::text, signals::text, ttl_days, daily_budget, updated_at
		FROM refresh_policy WHERE id = 1`,
	).Scan(&scopeStr, &signalsStr, &p.TTLDays, &p.DailyBudget, &updatedAt); err != nil {
		return nil, "", fmt.Errorf("refresh policy: load: %w", err)
	}
	if err := json.Unmarshal([]byte(scopeStr), &p.ScopeRules); err != nil {
		return nil, "", fmt.Errorf("refresh policy: parse scope: %w", err)
	}
	if err := json.Unmarshal([]byte(signalsStr), &p.Signals); err != nil {
		return nil, "", fmt.Errorf("refresh policy: parse signals: %w", err)
	}
	return &p, updatedAt.UTC().Format(time.RFC3339), nil
}

// nonNilMap guards against a nil map serialising to JSON null (we want {}).
func nonNilMap(m map[string]bool) map[string]bool {
	if m == nil {
		return map[string]bool{}
	}
	return m
}
