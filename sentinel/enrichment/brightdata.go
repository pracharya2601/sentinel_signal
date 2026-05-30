// Bright Data REST client + Postgres cache wrapper.
//
// Five tools — the orchestrator can chain across all of them per run:
//   1. SearchCompanyNews    → SERP API (Google news vertical)
//   2. GetLinkedInCompany   → Web Scraper API dataset gd_l1vikfnt1wgvvqz95w
//   3. ScrapeCompanySite    → Web Unlocker (markdown format)
//   4. GetLinkedInPerson    → Web Scraper API dataset gd_l1viktl72bvl7bjuj0
//   5. GetCrunchbase        → Web Scraper API dataset gd_l1vijqt9jfj7olije
//
// All calls go through the (source, target)-keyed Postgres cache so
// dress rehearsals and dev iteration don't burn the $50 balance.
//
// Pitfalls baked in:
//   - HTTP/1.1 only. Bright Data emits a `proxy-connection` header that
//     violates HTTP/2 framing. Go's default http.Transport is HTTP/1.1;
//     we keep the default — do NOT enable HTTP/2 in a custom transport.
//   - include_errors=true is MANDATORY on /datasets/v3/scrape, otherwise
//     dead pages return HTTP 200 with a {timestamp,input} stub.
//   - 180s timeout. SERP can be slow under load.
//   - brd_json=1 on SERP URLs gives parsed JSON; without it you get HTML.
package enrichment

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"encore.dev/rlog"
	"encore.dev/storage/sqldb"
)

// -----------------------------------------------------------------------------
// Client
// -----------------------------------------------------------------------------

// BrightDataClient is the single point of contact with Bright Data. All
// methods cache responses to the sentinel.brightdata_cache table.
type BrightDataClient struct {
	apiKey       string
	unlockerZone string
	serpZone     string
	http         *http.Client
	db           *sqldb.Database
}

// NewBrightDataClient constructs a client with a generous 180s timeout
// (SERP under load can take 90-150s). The default http.Transport is
// kept intentionally — Go's default is HTTP/1.1, which is required
// because Bright Data sends a `proxy-connection` header that breaks
// HTTP/2 frame rules.
func NewBrightDataClient(apiKey, unlockerZone, serpZone string, db *sqldb.Database) *BrightDataClient {
	return &BrightDataClient{
		apiKey:       apiKey,
		unlockerZone: unlockerZone,
		serpZone:     serpZone,
		http:         &http.Client{Timeout: 180 * time.Second},
		db:           db,
	}
}

// post is the low-level POST helper. Authorization is Bearer + JSON body.
// Anything >=400 is bubbled up as an error with the response body, so
// failures are loud, not silent.
func (c *BrightDataClient) post(ctx context.Context, urlStr string, body any) ([]byte, error) {
	if c.apiKey == "" {
		return nil, fmt.Errorf("brightdata: BrightDataAPIKey secret not configured")
	}
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("brightdata: marshal body: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, "POST", urlStr, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("brightdata: new request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("brightdata: do: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("brightdata: read body: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("brightdata: status %d body=%s", resp.StatusCode, string(raw))
	}
	return raw, nil
}

// -----------------------------------------------------------------------------
// Cache wrapper
// -----------------------------------------------------------------------------

// isPendingSnapshot detects Bright Data's "still in progress" envelope.
// /datasets/v3/scrape is documented as sync but falls back to async for
// slow datasets, returning {"snapshot_id":"sd_...","message":"...still in
// progress..."} instead of the array of results. We treat this as a
// transient failure — never cache it, and surface the error so the agent
// can decide whether to retry or move on.
func isPendingSnapshot(raw []byte) bool {
	// Cheapest possible check: the envelope is always a JSON object (not
	// the expected results array). Real dataset responses start with '['.
	trimmed := bytes.TrimLeft(raw, " \t\n\r")
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return false
	}
	return bytes.Contains(raw, []byte(`"snapshot_id"`)) &&
		bytes.Contains(raw, []byte(`in progress`))
}

// cached wraps a scrape closure with a read-through / write-through cache.
// Key is (source, target). On miss, scrape() runs and the result is upserted.
// No date bucketing in hackathon scope — overwrites are fine.
// Pending-snapshot envelopes are deliberately NOT cached so retries work.
func (c *BrightDataClient) cached(
	ctx context.Context,
	source, target string,
	scrape func() ([]byte, error),
) ([]byte, error) {
	// Cache read.
	var cached string
	err := c.db.QueryRow(ctx,
		`SELECT response FROM brightdata_cache WHERE source = $1 AND target = $2`,
		source, target,
	).Scan(&cached)
	if err == nil {
		// Belt-and-braces: a cached row that's secretly a pending-snapshot
		// stub (from older runs before the write guard) should be treated
		// as a miss. The downstream live scrape will overwrite it.
		if isPendingSnapshot([]byte(cached)) {
			rlog.Warn("brightdata cache hit but row is async-pending stub; ignoring",
				"source", source, "target", target)
		} else {
			rlog.Debug("brightdata cache hit", "source", source, "target", target, "bytes", len(cached))
			return []byte(cached), nil
		}
	}
	if err != sqldb.ErrNoRows {
		// DB error reading cache — log and fall through to live scrape.
		// We never want a sick cache to block real enrichment.
		rlog.Warn("brightdata cache read failed; falling through to live scrape", "err", err.Error())
	}

	// Cache miss — go to Bright Data.
	raw, err := scrape()
	if err != nil {
		return nil, err
	}

	// If Bright Data fell back to async (snapshot pending), DON'T cache —
	// the next call should retry, hoping the dataset finished by then.
	if isPendingSnapshot(raw) {
		return nil, fmt.Errorf("brightdata: %s scrape for %q is async-pending; try again", source, target)
	}

	// Cache write. ON CONFLICT keeps the upsert idempotent if two callers race.
	if _, err := c.db.Exec(ctx, `
		INSERT INTO brightdata_cache (source, target, response, created_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (source, target)
		DO UPDATE SET response = EXCLUDED.response, created_at = now()`,
		source, target, string(raw),
	); err != nil {
		// Don't fail the request just because we couldn't cache.
		rlog.Warn("brightdata cache write failed; returning live result", "err", err.Error())
	}
	return raw, nil
}

// -----------------------------------------------------------------------------
// 1. SERP — company news
// -----------------------------------------------------------------------------

// NewsResult is a single SERP news hit. Fields match brd_json=1 output.
type NewsResult struct {
	Title       string `json:"title"`
	Link        string `json:"link"`
	Description string `json:"description,omitempty"`
	Date        string `json:"date,omitempty"`
	Source      string `json:"source,omitempty"`
}

// SearchCompanyNews calls SERP API with Google's news vertical (tbm=nws).
// brd_json=1 is critical — without it, the response is raw HTML.
func (c *BrightDataClient) SearchCompanyNews(
	ctx context.Context,
	companyName string,
	max int,
) ([]NewsResult, error) {
	target := companyName
	// Cache source MUST match the provider string the scorer expects
	// (see scorer.go sourceQualityScore; orchestrator prompt lists "serp"
	// as the locked provider key). One canonical name per source.
	raw, err := c.cached(ctx, "serp", target, func() ([]byte, error) {
		targetURL := fmt.Sprintf(
			"https://www.google.com/search?q=%s&tbm=nws&brd_json=1&gl=us&hl=en",
			url.QueryEscape(companyName),
		)
		body := map[string]any{
			"zone":   c.serpZone,
			"url":    targetURL,
			"format": "raw",
		}
		return c.post(ctx, "https://api.brightdata.com/request", body)
	})
	if err != nil {
		return nil, err
	}

	var parsed struct {
		News []NewsResult `json:"news"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("brightdata serp: unmarshal: %w (raw=%.200s)", err, string(raw))
	}
	if max > 0 && len(parsed.News) > max {
		parsed.News = parsed.News[:max]
	}
	return parsed.News, nil
}

// -----------------------------------------------------------------------------
// 2. LinkedIn Company — firmographics
// -----------------------------------------------------------------------------

// LinkedInCompany is the subset of fields we use from the 35-field Web
// Scraper response. industries is a STRING (comma-joined) not []string.
type LinkedInCompany struct {
	// Identity
	ID        string `json:"id"`
	Name      string `json:"name"`
	CompanyID string `json:"company_id"`
	URL       string `json:"url"`
	Slogan    string `json:"slogan,omitempty"`

	// Core firmographics
	About             string `json:"about,omitempty"`
	Industries        string `json:"industries,omitempty"`
	CompanySize       string `json:"company_size,omitempty"`
	EmployeesLinkedIn int    `json:"employees_in_linkedin,omitempty"`
	Followers         int    `json:"followers,omitempty"`
	Founded           int    `json:"founded,omitempty"`
	OrganizationType  string `json:"organization_type,omitempty"`
	Website           string `json:"website,omitempty"`

	// Location
	Headquarters string   `json:"headquarters,omitempty"`
	Locations    []string `json:"locations,omitempty"`
	CountryCode  string   `json:"country_code,omitempty"`

	// External refs
	CrunchbaseURL string `json:"crunchbase_url,omitempty"`

	// Rich extras — kept as raw JSON so Encore's API schema validator
	// accepts the type (interface{} fields are rejected). Callers that
	// need to introspect can json.Unmarshal these on demand.
	Employees  []LinkedInEmployee `json:"employees,omitempty"`
	Funding    json.RawMessage    `json:"funding,omitempty"`
	Similar    json.RawMessage    `json:"similar,omitempty"`
	Affiliated json.RawMessage    `json:"affiliated,omitempty"`
	Updates    json.RawMessage    `json:"updates,omitempty"`
}

// LinkedInEmployee is a featured-employee tile on a company page.
type LinkedInEmployee struct {
	Title string `json:"title"`
	Link  string `json:"link"`
	Img   string `json:"img,omitempty"`
}

// GetLinkedInCompany hits the Web Scraper sync endpoint for dataset
// gd_l1vikfnt1wgvvqz95w. include_errors=true is MANDATORY — without it,
// dead pages silently return a {timestamp,input} stub with HTTP 200.
//
// slug must be the exact URL slug from linkedin.com/company/<slug>.
// For Stripe that's "stripe", not "stripe-payments".
func (c *BrightDataClient) GetLinkedInCompany(
	ctx context.Context,
	slug string,
) (*LinkedInCompany, error) {
	raw, err := c.cached(ctx, "linkedin_company", slug, func() ([]byte, error) {
		linkedInURL := "https://www.linkedin.com/company/" + slug
		body := map[string]any{
			"input": []map[string]string{{"url": linkedInURL}},
		}
		endpoint := "https://api.brightdata.com/datasets/v3/scrape" +
			"?dataset_id=gd_l1vikfnt1wgvvqz95w" +
			"&format=json" +
			"&include_errors=true"
		raw, err := c.post(ctx, endpoint, body)
		if err != nil {
			return nil, err
		}
		return c.resolveDatasetResponse(ctx, raw)
	})
	if err != nil {
		return nil, err
	}

	// Bright Data returns an array, one entry per input URL.
	var rawResults []map[string]any
	if err := json.Unmarshal(raw, &rawResults); err != nil {
		return nil, fmt.Errorf("brightdata linkedin: unmarshal array: %w (raw=%.200s)", err, string(raw))
	}
	if len(rawResults) == 0 {
		return nil, fmt.Errorf("brightdata linkedin: empty response for slug %q", slug)
	}

	// Surface dead_page / 4XX errors loudly instead of returning an empty struct.
	if errMsg, ok := rawResults[0]["error"].(string); ok && errMsg != "" {
		return nil, fmt.Errorf("brightdata linkedin: %s for slug %q", errMsg, slug)
	}

	recordBytes, err := json.Marshal(rawResults[0])
	if err != nil {
		return nil, fmt.Errorf("brightdata linkedin: re-marshal record: %w", err)
	}
	var company LinkedInCompany
	if err := json.Unmarshal(recordBytes, &company); err != nil {
		return nil, fmt.Errorf("brightdata linkedin: decode record: %w", err)
	}
	return &company, nil
}

// -----------------------------------------------------------------------------
// 3. Web Unlocker — company website (markdown)
// -----------------------------------------------------------------------------

// -----------------------------------------------------------------------------
// Async snapshot polling
//
// /datasets/v3/scrape is advertised as sync but falls back to async for slow
// datasets, returning {"snapshot_id":"sd_..."} instead of the result array.
// pollSnapshot walks the documented async flow:
//   GET /datasets/v3/progress/<id>  → wait until status="ready"
//   GET /datasets/v3/snapshot/<id>  → fetch the rows
// We poll for up to 90s with a 4s interval. Any failure here surfaces as
// an error to the caller (NOT cached — caller will retry on next call).
// -----------------------------------------------------------------------------

func (c *BrightDataClient) pollSnapshot(ctx context.Context, snapshotID string) ([]byte, error) {
	const (
		pollInterval = 4 * time.Second
		maxPolls     = 22 // ≈ 88s
	)
	progressURL := "https://api.brightdata.com/datasets/v3/progress/" + snapshotID
	snapshotURL := "https://api.brightdata.com/datasets/v3/snapshot/" + snapshotID + "?format=json"

	for i := 0; i < maxPolls; i++ {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("brightdata poll: context cancelled: %w", ctx.Err())
		case <-time.After(pollInterval):
		}

		body, err := c.getRaw(ctx, progressURL)
		if err != nil {
			return nil, fmt.Errorf("brightdata poll: progress: %w", err)
		}
		var progress struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(body, &progress); err != nil {
			return nil, fmt.Errorf("brightdata poll: parse progress: %w (raw=%.200s)", err, string(body))
		}
		switch progress.Status {
		case "ready":
			// Fetch the snapshot itself.
			data, err := c.getRaw(ctx, snapshotURL)
			if err != nil {
				return nil, fmt.Errorf("brightdata poll: download: %w", err)
			}
			return data, nil
		case "failed":
			return nil, fmt.Errorf("brightdata poll: snapshot %s failed", snapshotID)
		}
		// "running" / "collecting" / other transient states — keep polling.
	}
	return nil, fmt.Errorf("brightdata poll: snapshot %s timed out after %d polls", snapshotID, maxPolls)
}

// getRaw is a GET helper for the progress/snapshot endpoints.
func (c *BrightDataClient) getRaw(ctx context.Context, urlStr string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", urlStr, nil)
	if err != nil {
		return nil, fmt.Errorf("new request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("do: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("status %d body=%.200s", resp.StatusCode, string(raw))
	}
	return raw, nil
}

// resolveDatasetResponse runs the sync scrape result through pending-snapshot
// detection. If a snapshot envelope is present, we poll until it resolves
// and return the result data; otherwise we return the original bytes.
func (c *BrightDataClient) resolveDatasetResponse(ctx context.Context, raw []byte) ([]byte, error) {
	if !isPendingSnapshot(raw) {
		return raw, nil
	}
	var env struct {
		SnapshotID string `json:"snapshot_id"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || env.SnapshotID == "" {
		return nil, fmt.Errorf("brightdata: pending response without snapshot_id")
	}
	rlog.Info("brightdata snapshot pending; polling", "snapshot_id", env.SnapshotID)
	return c.pollSnapshot(ctx, env.SnapshotID)
}

// -----------------------------------------------------------------------------
// 4. LinkedIn Person — individual profile (dataset gd_l1viktl72bvl7bjuj0)
// -----------------------------------------------------------------------------

// LinkedInPerson is the subset of the LinkedIn Profile dataset fields the
// orchestrator cares about. The raw response has ~30 fields; we pull the
// ones that matter for RevOps contact discovery.
type LinkedInPerson struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	URL  string `json:"url,omitempty"`
	// Position is usually a string headline, but the dataset occasionally
	// returns it structured — keep it raw so an object value never fails the
	// whole decode. The LLM reads the raw JSON either way.
	Position json.RawMessage `json:"position,omitempty"`
	// CurrentCompany comes back as an OBJECT ({name, company_id, title}) on
	// the LinkedIn Profile dataset, not a string. Typing it as RawMessage is
	// what keeps GetLinkedInPerson from erroring on every call (the bug that
	// previously left every proposal with zero contacts). Nothing in Go reads
	// this field as a string — it's only re-marshaled for the agent.
	CurrentCompany json.RawMessage `json:"current_company,omitempty"`
	About          string          `json:"about,omitempty"`
	City           string          `json:"city,omitempty"`
	CountryCode    string          `json:"country_code,omitempty"`
	Followers      int             `json:"followers,omitempty"`
	Connections    int             `json:"connections,omitempty"`
	Avatar         string          `json:"avatar,omitempty"`
	Headline       string          `json:"headline,omitempty"`
}

// GetLinkedInPerson hits the LinkedIn Profile dataset for a single profile
// URL. include_errors=true so dead-page stubs are surfaced as errors not
// empty structs (same pitfall as GetLinkedInCompany).
//
// URL format: https://www.linkedin.com/in/<slug>/ — the full URL is the
// dataset input, not just a slug.
func (c *BrightDataClient) GetLinkedInPerson(
	ctx context.Context,
	linkedinURL string,
) (*LinkedInPerson, error) {
	linkedinURL = strings.TrimSpace(linkedinURL)
	if linkedinURL == "" {
		return nil, fmt.Errorf("brightdata linkedin person: url required")
	}
	raw, err := c.cached(ctx, "linkedin_people", linkedinURL, func() ([]byte, error) {
		body := map[string]any{
			"input": []map[string]string{{"url": linkedinURL}},
		}
		endpoint := "https://api.brightdata.com/datasets/v3/scrape" +
			"?dataset_id=gd_l1viktl72bvl7bjuj0" +
			"&format=json" +
			"&include_errors=true"
		raw, err := c.post(ctx, endpoint, body)
		if err != nil {
			return nil, err
		}
		return c.resolveDatasetResponse(ctx, raw)
	})
	if err != nil {
		return nil, err
	}

	var rawResults []map[string]any
	if err := json.Unmarshal(raw, &rawResults); err != nil {
		return nil, fmt.Errorf("brightdata linkedin person: unmarshal array: %w (raw=%.200s)", err, string(raw))
	}
	if len(rawResults) == 0 {
		return nil, fmt.Errorf("brightdata linkedin person: empty response for %s", linkedinURL)
	}
	if errMsg, ok := rawResults[0]["error"].(string); ok && errMsg != "" {
		return nil, fmt.Errorf("brightdata linkedin person: %s for %s", errMsg, linkedinURL)
	}

	recordBytes, err := json.Marshal(rawResults[0])
	if err != nil {
		return nil, fmt.Errorf("brightdata linkedin person: re-marshal record: %w", err)
	}
	var person LinkedInPerson
	if err := json.Unmarshal(recordBytes, &person); err != nil {
		return nil, fmt.Errorf("brightdata linkedin person: decode record: %w", err)
	}
	if person.URL == "" {
		person.URL = linkedinURL
	}
	return &person, nil
}

// -----------------------------------------------------------------------------
// 5. Crunchbase Company — funding + investor info (dataset gd_l1vijqt9jfj7olije)
// -----------------------------------------------------------------------------

// CrunchbaseCompany is the slim subset of the Crunchbase dataset we expose
// to the LLM. Funding rounds/investors are kept as json.RawMessage to
// preserve any structure without Encore-schema friction.
type CrunchbaseCompany struct {
	Name           string          `json:"name,omitempty"`
	URL            string          `json:"url,omitempty"`
	About          string          `json:"about,omitempty"`
	Founded        string          `json:"founded,omitempty"`
	HQLocation     string          `json:"headquarters,omitempty"`
	NumEmployees   string          `json:"num_employees,omitempty"`
	IPOStatus      string          `json:"ipo_status,omitempty"`
	OperatingStatus string         `json:"operating_status,omitempty"`
	TotalFunding   string          `json:"total_funding,omitempty"`
	LastFundingType string         `json:"last_funding_type,omitempty"`
	LastFundingDate string         `json:"last_funding_at,omitempty"`
	NumFundingRounds int           `json:"num_funding_rounds,omitempty"`
	FundingRounds  json.RawMessage `json:"funding_rounds,omitempty"`
	Investors      json.RawMessage `json:"investors,omitempty"`
	Industry       string          `json:"industry,omitempty"`
	Website        string          `json:"website,omitempty"`
}

// GetCrunchbase hits the Crunchbase Companies dataset for a single
// Crunchbase company URL. The URL format is
// https://www.crunchbase.com/organization/<slug>.
func (c *BrightDataClient) GetCrunchbase(
	ctx context.Context,
	crunchbaseURL string,
) (*CrunchbaseCompany, error) {
	crunchbaseURL = strings.TrimSpace(crunchbaseURL)
	if crunchbaseURL == "" {
		return nil, fmt.Errorf("brightdata crunchbase: url required")
	}
	raw, err := c.cached(ctx, "crunchbase", crunchbaseURL, func() ([]byte, error) {
		body := map[string]any{
			"input": []map[string]string{{"url": crunchbaseURL}},
		}
		endpoint := "https://api.brightdata.com/datasets/v3/scrape" +
			"?dataset_id=gd_l1vijqt9jfj7olije" +
			"&format=json" +
			"&include_errors=true"
		raw, err := c.post(ctx, endpoint, body)
		if err != nil {
			return nil, err
		}
		return c.resolveDatasetResponse(ctx, raw)
	})
	if err != nil {
		return nil, err
	}

	var rawResults []map[string]any
	if err := json.Unmarshal(raw, &rawResults); err != nil {
		return nil, fmt.Errorf("brightdata crunchbase: unmarshal array: %w (raw=%.200s)", err, string(raw))
	}
	if len(rawResults) == 0 {
		return nil, fmt.Errorf("brightdata crunchbase: empty response for %s", crunchbaseURL)
	}
	if errMsg, ok := rawResults[0]["error"].(string); ok && errMsg != "" {
		return nil, fmt.Errorf("brightdata crunchbase: %s for %s", errMsg, crunchbaseURL)
	}

	recordBytes, err := json.Marshal(rawResults[0])
	if err != nil {
		return nil, fmt.Errorf("brightdata crunchbase: re-marshal record: %w", err)
	}
	var company CrunchbaseCompany
	if err := json.Unmarshal(recordBytes, &company); err != nil {
		return nil, fmt.Errorf("brightdata crunchbase: decode record: %w", err)
	}
	if company.URL == "" {
		company.URL = crunchbaseURL
	}
	return &company, nil
}

// -----------------------------------------------------------------------------
// 3. Web Unlocker — company website (markdown)
// -----------------------------------------------------------------------------

// ScrapeCompanySite fetches a company's homepage through Web Unlocker
// and returns it as clean markdown (ready for LLM consumption).
//
// Some origins (notably stripe.com) return HTTP 200 + 0 bytes through
// the proxy — they fingerprint and block at the edge. Empty body is
// signalled as an error so the caller can degrade gracefully.
func (c *BrightDataClient) ScrapeCompanySite(
	ctx context.Context,
	domain string,
) (string, error) {
	raw, err := c.cached(ctx, "company_site", domain, func() ([]byte, error) {
		targetURL := "https://" + domain
		body := map[string]any{
			"zone":        c.unlockerZone,
			"url":         targetURL,
			"format":      "raw",
			"data_format": "markdown",
		}
		return c.post(ctx, "https://api.brightdata.com/request", body)
	})
	if err != nil {
		return "", err
	}
	if len(raw) == 0 {
		return "", fmt.Errorf("brightdata unlocker: empty response for %s (likely IP-blocked at origin)", domain)
	}
	return string(raw), nil
}
