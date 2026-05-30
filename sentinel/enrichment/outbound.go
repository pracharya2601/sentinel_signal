// Outbound connections — push settled golden records OUT to downstream
// systems. See SYSTEM-DESIGN.md §4.5.
//
// Golden is the hub: outbound is a deterministic projection of a SETTLED
// golden record, so it is governed for free — only steward-approved facts
// ever leave the system. The webhook sink is LIVE (real HTTP POST); the
// Snowflake / Databricks / MDM sinks are SIMULATED — they render the exact
// SQL / API payload a real target would run, and the warehouse sims land the
// row in warehouse_mirror so the hop is visible without a real account.
//
// Two triggers feed this: the manual POST /accounts/:id/push (and the
// /outbound/demo-push convenience), and a fire-and-forget hook on proposal
// approval (see enrichment.go::ApproveProposal) so an approved record flows
// downstream automatically.
package enrichment

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"encore.dev/rlog"

	"github.com/google/uuid"
)

// outboundHTTP is the short-timeout client for the live webhook sink. Like
// the Slack client, we never want a slow target holding a goroutine.
var outboundHTTP = &http.Client{Timeout: 5 * time.Second}

// Sink is the wire shape of a configured outbound target.
type Sink struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"` // webhook | snowflake_sim | databricks_sim | mdm_sim
	Name      string          `json:"name"`
	Config    json.RawMessage `json:"config"`
	Enabled   bool            `json:"enabled"`
	Simulated bool            `json:"simulated"` // true for the *_sim kinds
	UpdatedAt string          `json:"updated_at"`
}

// ListSinksResponse wraps the sink list for the /sources page.
type ListSinksResponse struct {
	Sinks []Sink `json:"sinks"`
}

// ListSinks returns every configured outbound sink (warehouses first).
//
//encore:api public method=GET path=/sinks
func (s *Service) ListSinks(ctx context.Context) (*ListSinksResponse, error) {
	rows, err := sentinelDB.Query(ctx, `
		SELECT id::text, kind, name, config::text, enabled, updated_at
		FROM sinks
		ORDER BY CASE kind
			WHEN 'snowflake_sim' THEN 0
			WHEN 'databricks_sim' THEN 1
			WHEN 'mdm_sim' THEN 2
			ELSE 3 END`)
	if err != nil {
		return nil, fmt.Errorf("list sinks: %w", err)
	}
	defer rows.Close()

	out := make([]Sink, 0, 4)
	for rows.Next() {
		var (
			k   Sink
			cfg string
			upd time.Time
		)
		if err := rows.Scan(&k.ID, &k.Kind, &k.Name, &cfg, &k.Enabled, &upd); err != nil {
			return nil, fmt.Errorf("scan sink: %w", err)
		}
		k.Config = json.RawMessage(cfg)
		k.Simulated = strings.HasSuffix(k.Kind, "_sim")
		k.UpdatedAt = upd.UTC().Format(time.RFC3339)
		out = append(out, k)
	}
	return &ListSinksResponse{Sinks: out}, rows.Err()
}

// UpdateSinkRequest toggles a sink's enabled flag.
type UpdateSinkRequest struct {
	Enabled bool `json:"enabled"`
}

// UpdateSink flips a sink's enabled flag.
//
//encore:api public method=PUT path=/sinks/:id
func (s *Service) UpdateSink(ctx context.Context, id string, req *UpdateSinkRequest) (*Sink, error) {
	uid, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("invalid sink id %q: %w", id, err)
	}
	if req == nil {
		req = &UpdateSinkRequest{}
	}
	if _, err := sentinelDB.Exec(ctx,
		`UPDATE sinks SET enabled=$1, updated_at=now() WHERE id=$2`, req.Enabled, uid); err != nil {
		return nil, fmt.Errorf("update sink enabled: %w", err)
	}

	var (
		k   Sink
		cfg string
		upd time.Time
	)
	if err := sentinelDB.QueryRow(ctx,
		`SELECT id::text, kind, name, config::text, enabled, updated_at FROM sinks WHERE id=$1`, uid).
		Scan(&k.ID, &k.Kind, &k.Name, &cfg, &k.Enabled, &upd); err != nil {
		return nil, fmt.Errorf("reload sink %s: %w", id, err)
	}
	k.Config = json.RawMessage(cfg)
	k.Simulated = strings.HasSuffix(k.Kind, "_sim")
	k.UpdatedAt = upd.UTC().Format(time.RFC3339)
	return &k, nil
}

// Receipt is one sink's result for a single push.
type Receipt struct {
	SinkID string `json:"sink_id"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Status string `json:"status"` // pushed | failed | invalid | skipped
	Detail string `json:"detail"` // rendered SQL / API payload / HTTP status / error
}

// PushResponse is the per-sink outcome of pushing one golden record.
type PushResponse struct {
	AccountID string    `json:"account_id"`
	Domain    string    `json:"domain"`
	Receipts  []Receipt `json:"receipts"`
}

// PushAccount projects one golden record to every ENABLED sink.
//
//encore:api public method=POST path=/accounts/:id/push
func (s *Service) PushAccount(ctx context.Context, id string) (*PushResponse, error) {
	uid, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("invalid account id %q: %w", id, err)
	}
	return pushAccountToSinks(ctx, uid)
}

// DemoPush pushes the most-recently-updated golden record to enabled sinks —
// the one-click trigger for the /sources page.
//
//encore:api public method=POST path=/outbound/demo-push
func (s *Service) DemoPush(ctx context.Context) (*PushResponse, error) {
	var id uuid.UUID
	if err := sentinelDB.QueryRow(ctx,
		`SELECT id FROM accounts_golden ORDER BY updated_at DESC LIMIT 1`).Scan(&id); err != nil {
		return nil, fmt.Errorf("no golden record available to push: %w", err)
	}
	return pushAccountToSinks(ctx, id)
}

// goldenForPush is the projected (flattened) shape we ship downstream.
type goldenForPush struct {
	id        uuid.UUID
	domain    string
	name      string
	headcount string
	hq        string
	industry  string
	raw       json.RawMessage
}

func loadGoldenForPush(ctx context.Context, id uuid.UUID) (*goldenForPush, error) {
	var (
		g       goldenForPush
		dataStr string
	)
	g.id = id
	if err := sentinelDB.QueryRow(ctx,
		`SELECT domain, name, data::text FROM accounts_golden WHERE id=$1`, id).
		Scan(&g.domain, &g.name, &dataStr); err != nil {
		return nil, err
	}
	g.raw = json.RawMessage(dataStr)

	var data map[string]any
	_ = json.Unmarshal([]byte(dataStr), &data)
	g.headcount = jsonScalar(data["headcount"])
	g.hq = jsonScalar(data["hq_location"])
	if g.industry = firstStr(data["industries"]); g.industry == "" {
		g.industry = jsonScalar(data["industry"])
	}
	return &g, nil
}

// pushAccountToSinks renders + executes every ENABLED sink for one golden
// record, writing an outbound_log row per attempt and upserting the
// warehouse mirror for the simulated warehouses.
func pushAccountToSinks(ctx context.Context, accountID uuid.UUID) (*PushResponse, error) {
	g, err := loadGoldenForPush(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("load golden %s: %w", accountID, err)
	}

	rows, err := sentinelDB.Query(ctx,
		`SELECT id::text, kind, name, config::text FROM sinks WHERE enabled=true`)
	if err != nil {
		return nil, fmt.Errorf("list enabled sinks: %w", err)
	}
	type sinkRow struct{ id, kind, name, cfg string }
	var sinks []sinkRow
	for rows.Next() {
		var sr sinkRow
		if err := rows.Scan(&sr.id, &sr.kind, &sr.name, &sr.cfg); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan enabled sink: %w", err)
		}
		sinks = append(sinks, sr)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	resp := &PushResponse{AccountID: accountID.String(), Domain: g.domain}
	for _, sr := range sinks {
		rec := Receipt{SinkID: sr.id, Kind: sr.kind, Name: sr.name}
		switch sr.kind {
		case "snowflake_sim", "databricks_sim":
			sqlText := renderWarehouseMerge(g, fqtn(sr.kind, sr.cfg))
			if err := upsertMirror(ctx, g, sr.kind); err != nil {
				rec.Status, rec.Detail = "failed", err.Error()
			} else {
				rec.Status, rec.Detail = "pushed", sqlText
			}
		case "mdm_sim":
			rec.Status, rec.Detail = "pushed", mdmPayload(g, configStr(sr.cfg, "endpoint"))
		case "webhook":
			url := configStr(sr.cfg, "url")
			if url == "" {
				rec.Status, rec.Detail = "skipped", "no webhook URL configured — payload: "+webhookPayload(g)
			} else if status, perr := postWebhook(ctx, url, webhookPayload(g)); perr != nil {
				rec.Status, rec.Detail = "failed", perr.Error()
			} else if status >= 400 {
				rec.Status, rec.Detail = "failed", fmt.Sprintf("HTTP %d from %s", status, url)
			} else {
				rec.Status, rec.Detail = "pushed", fmt.Sprintf("HTTP %d → %s", status, url)
			}
		default:
			rec.Status, rec.Detail = "invalid", "unknown sink kind "+sr.kind
		}

		if _, err := sentinelDB.Exec(ctx, `
			INSERT INTO outbound_log (sink_id, sink_kind, sink_name, account_id, domain, status, detail)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			sr.id, sr.kind, sr.name, accountID, g.domain, rec.Status, rec.Detail); err != nil {
			rlog.Warn("outbound_log insert failed", "err", err.Error(), "sink", sr.kind)
		}
		resp.Receipts = append(resp.Receipts, rec)
	}
	return resp, nil
}

// upsertMirror lands the projected record in the simulated warehouse table.
func upsertMirror(ctx context.Context, g *goldenForPush, target string) error {
	_, err := sentinelDB.Exec(ctx, `
		INSERT INTO warehouse_mirror (account_id, target, domain, name, headcount, hq_location, industry, raw, merged_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
		ON CONFLICT (account_id, target) DO UPDATE SET
			domain=EXCLUDED.domain, name=EXCLUDED.name, headcount=EXCLUDED.headcount,
			hq_location=EXCLUDED.hq_location, industry=EXCLUDED.industry, raw=EXCLUDED.raw, merged_at=now()`,
		g.id, target, g.domain, g.name, g.headcount, g.hq, g.industry, string(g.raw))
	return err
}

// renderWarehouseMerge builds the MERGE the simulated warehouse "would" run.
func renderWarehouseMerge(g *goldenForPush, table string) string {
	return fmt.Sprintf(`MERGE INTO %s t
USING (SELECT %s AS domain, %s AS name, %s AS headcount, %s AS hq_location, %s AS industry) s
  ON t.domain = s.domain
WHEN MATCHED THEN UPDATE SET
  name = s.name, headcount = s.headcount, hq_location = s.hq_location, industry = s.industry
WHEN NOT MATCHED THEN INSERT (domain, name, headcount, hq_location, industry)
  VALUES (s.domain, s.name, s.headcount, s.hq_location, s.industry);`,
		table, sqlStr(g.domain), sqlStr(g.name), sqlStr(g.headcount), sqlStr(g.hq), sqlStr(g.industry))
}

// mdmPayload renders the REST body a real MDM (e.g. Reltio) entity upsert
// would receive.
func mdmPayload(g *goldenForPush, endpoint string) string {
	body := map[string]any{
		"type": "configuration/entityTypes/Organization",
		"attributes": map[string]any{
			"Name":       g.name,
			"Domain":     g.domain,
			"Employees":  g.headcount,
			"HQLocation": g.hq,
			"Industry":   g.industry,
		},
	}
	b, _ := json.MarshalIndent(body, "", "  ")
	return fmt.Sprintf("POST %s\n%s", endpoint, string(b))
}

// webhookPayload is the JSON body posted to a live webhook sink.
func webhookPayload(g *goldenForPush) string {
	body := map[string]any{
		"event":   "golden_record.updated",
		"domain":  g.domain,
		"name":    g.name,
		"fields":  map[string]string{"headcount": g.headcount, "hq_location": g.hq, "industry": g.industry},
		"source":  "SentinelSignal",
	}
	b, _ := json.Marshal(body)
	return string(b)
}

// postWebhook POSTs the JSON body to url and returns the HTTP status code.
func postWebhook(ctx context.Context, url, body string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader([]byte(body)))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := outboundHTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

// ---- read endpoints for the /sources page ----

// OutboundEvent is one row of the push log.
type OutboundEvent struct {
	ID        string `json:"id"`
	SinkKind  string `json:"sink_kind"`
	SinkName  string `json:"sink_name"`
	Domain    string `json:"domain"`
	Status    string `json:"status"`
	Detail    string `json:"detail"`
	CreatedAt string `json:"created_at"`
}

// ListOutboundLogResponse wraps the recent push log.
type ListOutboundLogResponse struct {
	Events []OutboundEvent `json:"events"`
}

// ListOutboundLog returns the most recent push attempts (newest first).
//
//encore:api public method=GET path=/outbound-log
func (s *Service) ListOutboundLog(ctx context.Context) (*ListOutboundLogResponse, error) {
	rows, err := sentinelDB.Query(ctx, `
		SELECT id::text, sink_kind, sink_name, domain, status, detail, created_at
		FROM outbound_log
		ORDER BY created_at DESC
		LIMIT 50`)
	if err != nil {
		return nil, fmt.Errorf("list outbound log: %w", err)
	}
	defer rows.Close()

	out := make([]OutboundEvent, 0, 50)
	for rows.Next() {
		var (
			e   OutboundEvent
			cre time.Time
		)
		if err := rows.Scan(&e.ID, &e.SinkKind, &e.SinkName, &e.Domain, &e.Status, &e.Detail, &cre); err != nil {
			return nil, fmt.Errorf("scan outbound event: %w", err)
		}
		e.CreatedAt = cre.UTC().Format(time.RFC3339)
		out = append(out, e)
	}
	return &ListOutboundLogResponse{Events: out}, rows.Err()
}

// MirrorRow is one row of the simulated warehouse.
type MirrorRow struct {
	AccountID  string `json:"account_id"`
	Target     string `json:"target"`
	Domain     string `json:"domain"`
	Name       string `json:"name"`
	Headcount  string `json:"headcount"`
	HQLocation string `json:"hq_location"`
	Industry   string `json:"industry"`
	MergedAt   string `json:"merged_at"`
}

// ListWarehouseMirrorResponse wraps the simulated-warehouse rows.
type ListWarehouseMirrorResponse struct {
	Rows []MirrorRow `json:"rows"`
}

// ListWarehouseMirror returns what has landed in the simulated warehouse(s).
//
//encore:api public method=GET path=/warehouse-mirror
func (s *Service) ListWarehouseMirror(ctx context.Context) (*ListWarehouseMirrorResponse, error) {
	rows, err := sentinelDB.Query(ctx, `
		SELECT account_id::text, target, domain, name, headcount, hq_location, industry, merged_at
		FROM warehouse_mirror
		ORDER BY merged_at DESC
		LIMIT 100`)
	if err != nil {
		return nil, fmt.Errorf("list warehouse mirror: %w", err)
	}
	defer rows.Close()

	out := make([]MirrorRow, 0, 32)
	for rows.Next() {
		var (
			r   MirrorRow
			mat time.Time
		)
		if err := rows.Scan(&r.AccountID, &r.Target, &r.Domain, &r.Name, &r.Headcount, &r.HQLocation, &r.Industry, &mat); err != nil {
			return nil, fmt.Errorf("scan mirror row: %w", err)
		}
		r.MergedAt = mat.UTC().Format(time.RFC3339)
		out = append(out, r)
	}
	return &ListWarehouseMirrorResponse{Rows: out}, rows.Err()
}

// ---- small helpers ----

// fqtn returns the fully-qualified table name for a simulated warehouse,
// honouring the sink's config with sensible fallbacks.
func fqtn(kind, cfg string) string {
	switch kind {
	case "snowflake_sim":
		return fmt.Sprintf("%s.%s.%s",
			def(configStr(cfg, "database"), "ANALYTICS"),
			def(configStr(cfg, "schema"), "MDM"),
			def(configStr(cfg, "table"), "ACCOUNTS"))
	case "databricks_sim":
		return fmt.Sprintf("%s.%s.%s",
			def(configStr(cfg, "catalog"), "main"),
			def(configStr(cfg, "schema"), "mdm"),
			def(configStr(cfg, "table"), "accounts"))
	}
	return "accounts"
}

// configStr pulls a string key out of a sink's JSON config (empty if absent).
func configStr(cfg, key string) string {
	var m map[string]any
	if json.Unmarshal([]byte(cfg), &m) != nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func def(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// sqlStr single-quotes + escapes a value for the rendered (simulated) SQL,
// or NULL when empty.
func sqlStr(s string) string {
	if s == "" {
		return "NULL"
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// jsonScalar renders a decoded JSON scalar as a plain string.
func jsonScalar(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		if t == float64(int64(t)) {
			return fmt.Sprintf("%d", int64(t))
		}
		return fmt.Sprintf("%v", t)
	case bool:
		return fmt.Sprintf("%v", t)
	default:
		b, _ := json.Marshal(t)
		return string(b)
	}
}

// firstStr returns the first element of a JSON array as a string.
func firstStr(v any) string {
	if arr, ok := v.([]any); ok && len(arr) > 0 {
		return jsonScalar(arr[0])
	}
	return ""
}
