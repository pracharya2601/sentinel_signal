---
name: sentinel-bright-data
description: Sentinel-specific patterns for integrating Bright Data into Encore Go. Use when building or modifying the enrichment service, writing Bright Data HTTP clients, mapping Bright Data responses to the proposal Payload schema, computing confidence scores, or detecting cross-source conflicts. Layers on top of `bright-data-best-practices` with Go code, Sentinel's tool selection, and proposal-schema mapping. Companion to `SYSTEM-DESIGN.md` and `HACKATHON-PITCH.md`.
---

# Sentinel × Bright Data Integration

This skill captures Sentinel-specific patterns. For full Bright Data API reference, defer to the `bright-data-best-practices` skill — it's authoritative for endpoints, parameters, billing.

## Sentinel's Bright Data tool selection (locked, do not expand)

Only **three** Bright Data products are used in Sentinel. Each maps to one Claude tool and one enrichment field set.

| Sentinel tool (Claude calls) | Bright Data product | Purpose | Source provider in proposal |
|---|---|---|---|
| `search_news(company_name, max_results)` | SERP API (`tbm=nws`) | Recent company news, funding events, leadership changes | `serp` |
| `get_linkedin_company(company_slug)` | Web Scraper API, dataset `gd_l1vikfnt1wgvvqz95w` | Firmographics, employees, specialties, HQ | `linkedin_company` |
| `scrape_company_site(domain)` | Web Unlocker (markdown format) | About page, tech stack signals, customer logos | `company_site` |

**Critical rule**: do not add `get_linkedin_people`, `crunchbase`, or any other tool for the hackathon. Each new tool adds ~3 hours of code, schema mapping, and prompt tuning. Three is enough.

## Bright Data dashboard setup (do this BEFORE writing Go code)

Sentinel needs two zones configured in the Bright Data Control Panel before any REST call works:

1. **Web Unlocker zone** — name it `sentinel_unlocker`. Create at Control Panel → Proxies & Scraping → Web Unlocker.
2. **SERP API zone** — name it `sentinel_serp`. Create at Control Panel → Proxies & Scraping → SERP API.

LinkedIn Company uses the Web Scraper API which is dataset-based (no zone needed) — dataset ID `gd_l1vikfnt1wgvvqz95w` is global.

Store the API key and zone names in Encore secrets:

```bash
encore secret set --type prod BrightDataAPIKey
encore secret set --type prod BrightDataUnlockerZone "sentinel_unlocker"
encore secret set --type prod BrightDataSerpZone "sentinel_serp"
# Same for --type dev
```

## Go HTTP client patterns

The Bright Data best-practices skill shows Python. Below are the Go equivalents Sentinel uses.

### Base client structure

```go
// enrichment/brightdata.go
package enrichment

import (
    "bytes"
    "context"
    "encoding/json"
    "fmt"
    "io"
    "net/http"
    "time"
)

type BrightDataClient struct {
    apiKey        string
    unlockerZone  string
    serpZone      string
    http          *http.Client
}

func NewBrightDataClient(apiKey, unlockerZone, serpZone string) *BrightDataClient {
    // IMPORTANT: ForceAttemptHTTP2=false. Bright Data sends a `proxy-connection`
    // header that violates HTTP/2 frame rules; HTTP/2 client errors out. Go's
    // default http.Transport sends HTTP/1.1 unless you opt in to HTTP/2, so the
    // default is correct — but DO NOT enable HTTP/2 in custom transports.
    return &BrightDataClient{
        apiKey:       apiKey,
        unlockerZone: unlockerZone,
        serpZone:     serpZone,
        // Generous timeout: SERP calls under load can take 90-150s
        http:         &http.Client{Timeout: 180 * time.Second},
    }
}

func (c *BrightDataClient) post(ctx context.Context, url string, body any) ([]byte, error) {
    bodyBytes, _ := json.Marshal(body)
    req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(bodyBytes))
    req.Header.Set("Authorization", "Bearer "+c.apiKey)
    req.Header.Set("Content-Type", "application/json")
    resp, err := c.http.Do(req)
    if err != nil { return nil, err }
    defer resp.Body.Close()
    raw, _ := io.ReadAll(resp.Body)
    if resp.StatusCode >= 400 {
        return nil, fmt.Errorf("brightdata: status %d body=%s", resp.StatusCode, string(raw))
    }
    return raw, nil
}
```

### 1. SERP — company news

```go
type NewsResult struct {
    Title       string    `json:"title"`
    Link        string    `json:"link"`
    Description string    `json:"description"`
    Date        string    `json:"date,omitempty"`
}

func (c *BrightDataClient) SearchCompanyNews(ctx context.Context, companyName string, max int) ([]NewsResult, error) {
    // tbm=nws → news vertical; brd_json=1 → parsed JSON output
    targetURL := fmt.Sprintf(
        "https://www.google.com/search?q=%s&tbm=nws&brd_json=1&gl=us&hl=en",
        url.QueryEscape(companyName),
    )
    body := map[string]any{
        "zone":   c.serpZone,
        "url":    targetURL,
        "format": "raw",
    }
    raw, err := c.post(ctx, "https://api.brightdata.com/request", body)
    if err != nil { return nil, err }

    var parsed struct {
        News []NewsResult `json:"news"`
    }
    if err := json.Unmarshal(raw, &parsed); err != nil { return nil, err }
    if len(parsed.News) > max { parsed.News = parsed.News[:max] }
    return parsed.News, nil
}
```

**Critical**: `brd_json=1` in the URL is what gives you parsed JSON instead of raw HTML. Always include it.

### 2. LinkedIn Company — firmographics

**Verified shape (35 fields returned; we use a subset)**:

```go
type LinkedInCompany struct {
    // Identity
    ID                string   `json:"id"`                       // slug, e.g. "stripe"
    Name              string   `json:"name"`                     // "Stripe"
    CompanyID         string   `json:"company_id"`               // "2135371" (LinkedIn numeric ID)
    URL               string   `json:"url"`
    Slogan            string   `json:"slogan,omitempty"`

    // Core firmographics
    About             string   `json:"about"`
    Industries        string   `json:"industries"`               // NOTE: string, not []string
    CompanySize       string   `json:"company_size"`             // "5,001-10,000 employees"
    EmployeesLinkedIn int      `json:"employees_in_linkedin"`    // 15356
    Followers         int      `json:"followers"`                // 1436922
    Founded           int      `json:"founded"`                  // 2010
    OrganizationType  string   `json:"organization_type"`        // "Privately Held"
    Website           string   `json:"website"`

    // Location
    Headquarters      string   `json:"headquarters,omitempty"`
    Locations         []string `json:"locations"`                // formatted strings
    CountryCode       string   `json:"country_code"`             // "US,IE,GB,FR,..."

    // External refs
    CrunchbaseURL     string   `json:"crunchbase_url"`

    // Rich extras (use opportunistically).
    // IMPORTANT: Encore's API schema validation rejects map[string]any /
    // interface{} in fields that get serialized through public/private APIs.
    // Use json.RawMessage for these — callers do json.Unmarshal on demand
    // when they need typed access.
    Employees         []LinkedInEmployee `json:"employees,omitempty"`
    Funding           json.RawMessage    `json:"funding,omitempty"`
    Similar           json.RawMessage    `json:"similar,omitempty"`
    Affiliated        json.RawMessage    `json:"affiliated,omitempty"`
    Updates           json.RawMessage    `json:"updates,omitempty"`
}

type LinkedInEmployee struct {
    Title string `json:"title"`
    Link  string `json:"link"`
    Img   string `json:"img,omitempty"`
}

func (c *BrightDataClient) GetLinkedInCompany(ctx context.Context, slug string) (*LinkedInCompany, error) {
    linkedInURL := "https://www.linkedin.com/company/" + slug
    body := map[string]any{
        "input": []map[string]string{{"url": linkedInURL}},
    }
    // include_errors=true is MANDATORY — without it, dead pages silently return a stub
    // response with only {timestamp, input} and you'll think it worked.
    url := "https://api.brightdata.com/datasets/v3/scrape?dataset_id=gd_l1vikfnt1wgvvqz95w&format=json&include_errors=true"
    raw, err := c.post(ctx, url, body)
    if err != nil { return nil, err }

    // Bright Data returns an array, one entry per input URL
    var raw_results []map[string]any
    if err := json.Unmarshal(raw, &raw_results); err != nil { return nil, err }
    if len(raw_results) == 0 { return nil, fmt.Errorf("brightdata: empty response for slug %s", slug) }

    // Check for dead_page / 4XX error on the record
    if errMsg, ok := raw_results[0]["error"].(string); ok && errMsg != "" {
        return nil, fmt.Errorf("brightdata: %s for slug %s", errMsg, slug)
    }

    // Re-marshal to typed struct
    recordBytes, _ := json.Marshal(raw_results[0])
    var company LinkedInCompany
    if err := json.Unmarshal(recordBytes, &company); err != nil { return nil, err }
    return &company, nil
}
```

**Critical learnings (verified via smoke test):**
1. **Slug must come from the real LinkedIn URL** — `stripe-payments` is a dead page; the correct slug is `stripe`. Always verify by visiting `linkedin.com/company/<slug>` in a browser first.
2. **`include_errors=true` is mandatory.** Without it, a dead-page response returns HTTP 200 with body `[{"timestamp": "...", "input": {...}}]` — looks successful but has no data. With the flag, you get `[{... "error": "4XX page - dead page", "error_code": "dead_page"}]` so the Go code can fail loudly.
3. **`industries` is a string, not an array.** "Technology, Information and Internet" comes as one comma-separated string. Don't assume `[]string`.
4. **`locations[]` is formatted strings, not structs.** Each entry is the full formatted address. Parse if you need structured city/country.
5. **Web Scraper sync endpoint has a 1-minute timeout.** On HTTP 202 with `snapshot_id`, you must poll. For hackathon, accept the 1-min window; if a company takes longer, skip and pick a different demo target.

### 3. Web Unlocker — company website

```go
func (c *BrightDataClient) ScrapeCompanySite(ctx context.Context, domain string) (string, error) {
    targetURL := "https://" + domain
    body := map[string]any{
        "zone":        c.unlockerZone,
        "url":         targetURL,
        "format":      "raw",
        "data_format": "markdown",  // get clean markdown for LLM input
    }
    raw, err := c.post(ctx, "https://api.brightdata.com/request", body)
    if err != nil { return "", err }
    if len(raw) == 0 {
        return "", fmt.Errorf("brightdata: empty response for %s (likely IP-blocked at origin)", domain)
    }
    return string(raw), nil
}
```

**Critical learnings (verified via smoke test):**
1. **`data_format=markdown` returns clean markdown perfect for Claude consumption** — saves you HTML parsing.
2. **Some sites return HTTP 200 + 0 bytes** through Web Unlocker — specifically observed with `stripe.com`. The site likely fingerprinted and blocked the proxy at the edge. Falls back gracefully (don't treat as fatal); proposal continues with reduced source coverage. anthropic.com, linear.app, vercel.com, notion.so all work fine for demo data.
3. **Pick demo targets carefully.** Test each company's domain through Web Unlocker before committing to it in the pre-seeded demo proposals. If a target returns 0 bytes, swap to a different known-good company.

## Sentinel proposal payload mapping (THE contract)

Every Bright Data response must be mapped into the `Payload` struct from `SYSTEM-DESIGN.md` §5.3. The mapping is fixed:

| Sentinel field (`payload.fields.<key>`) | Source | Bright Data field |
|---|---|---|
| `name` | `linkedin_company` | `.name` |
| `headcount` | `linkedin_company` | `.employees_in_linkedin` |
| `hq_location` | `linkedin_company` + `company_site` | `.headquarters` (LI) + parsed from About page (CS) |
| `industries` | `linkedin_company` | `.industries` |
| `founded_year` | `linkedin_company` | `.founded` |
| `specialties` | `linkedin_company` | `.specialties` |
| `tech_stack` | `company_site` | inferred by Claude from markdown |
| `recent_news_titles` | `serp` | `[]news.title` (top 3) |
| `funding_status` | `serp` + `linkedin_company` | inferred by Claude from news + LI description |

Every `FieldValue` in the payload must include `sources[]` with provider, URL, scraped_at, request_id. **No anonymous facts.**

## Confidence scoring per provider

The `source_quality` multiplier in the confidence formula (`SYSTEM-DESIGN.md` §5.4) is keyed on these providers. Use exactly these strings — they're the contract between Claude's output and the scorer:

```go
func sourceQualityScore(provider string) float64 {
    switch provider {
    case "company_site":      return 1.00   // company's own website — highest authority
    case "linkedin_company":  return 0.90   // structured but third-party-maintained
    case "linkedin_people":   return 0.90   // (reserved; not used in hackathon)
    case "serp":              return 0.75   // news search — varies by outlet quality
    case "crunchbase":        return 0.85   // (reserved; not used in hackathon)
    case "blog":              return 0.60
    default:                  return 0.50
    }
}
```

## Conflict detection across Bright Data sources

For Sentinel, conflicts almost always emerge between **LinkedIn Company** vs **SERP news** for time-sensitive facts (current leadership, recent moves). Pattern:

```go
// Sample conflict detection for a single field
func detectConflict(field proposals.FieldValue) bool {
    if len(field.Sources) < 2 { return false }
    valuesBySource := map[string]string{}
    for _, src := range field.Sources {
        // (simplified — assumes string values)
        v := fmt.Sprint(field.Value)
        if existing, ok := valuesBySource[src.Provider]; ok && existing != v {
            return true
        }
        valuesBySource[src.Provider] = v
    }
    return false
}
```

For the hackathon demo, **one of the 10 pre-seeded proposals should have a manually-engineered conflict** (e.g., LinkedIn says VP Engineering is Alice, SERP-found news article from 6 months ago names Bob). This is the steward-decision moment in the demo.

## Caching strategy (mandatory for cost control)

Every Bright Data call is wrapped:

```go
// enrichment/cache.go
func (c *BrightDataClient) cached(ctx context.Context, source, target string, scrape func() ([]byte, error)) ([]byte, error) {
    // Key: (source, target). Overwrite on cache miss. No date bucketing in hackathon scope.
    row, _ := db.QueryRow(ctx,
        "SELECT response FROM brightdata_cache WHERE source=$1 AND target=$2",
        source, target)
    if row != nil { return row.Response, nil }

    raw, err := scrape()
    if err != nil { return nil, err }

    db.Exec(ctx, `
        INSERT INTO brightdata_cache (source, target, response, created_at)
        VALUES ($1, $2, $3, now())
        ON CONFLICT (source, target) DO UPDATE SET response = EXCLUDED.response, created_at = now()`,
        source, target, raw)
    return raw, nil
}
```

For the demo, you'll seed 10 enrichments — that's ~30 Bright Data calls. Cache means dress rehearsals are free. Without it, you burn ~30 calls per rehearsal × 4 rehearsals = 120 calls. With your $50 balance it's not catastrophic, but it's wasteful.

## Common pitfalls (Sentinel-specific)

1. **Forgetting `brd_json=1`** on SERP URLs — you get HTML back, not JSON. Always include it.
2. **Hardcoding the zone names** in code — use Encore secrets. Zones differ between dev/prod accounts.
3. **Not handling the LinkedIn company-slug format** — must be the slug from the live `linkedin.com/company/<slug>` URL, not the human display name or a guess. Verify by visiting the page in a browser. Smoke-tested examples: Stripe → `stripe` (NOT `stripe-payments` — that's a dead page), Anthropic → `anthropic-research`, Linear → `linear-`. Don't infer; copy from the actual URL.
4. **Trusting `employees_in_linkedin` as exact headcount** — it's the LinkedIn-followed-employees count, not total. Confidence should reflect that (`ai_confidence` ≤ 0.85 for this field always).
5. **Calling `ScrapeCompanySite` on subpages** instead of just the domain root — for tech-stack signals, the homepage + `/customers` + `/about` are most useful. Don't crawl deep; one or two pages is plenty.
6. **Returning raw Bright Data JSON in a proposal** — always map through the Payload struct. Stewards see Sentinel fields, not Bright Data fields.

## How this fits Sentinel's enrichment loop

```
1. POST /enrich {domain}                                    (api service)
2. enrichment.EnrichAccount(domain) starts Claude session
3. Claude calls tools:
   - search_news(company_name="Stripe", max_results=5)
       → c.SearchCompanyNews → SERP API → cached
   - get_linkedin_company(slug="stripe-payments")
       → c.GetLinkedInCompany → Web Scraper API → cached
   - scrape_company_site(domain="stripe.com")
       → c.ScrapeCompanySite → Web Unlocker → cached
4. Claude synthesizes final JSON matching Payload schema
5. Synthesizer parses → ConfidenceScorer scores each field
                     → ConflictDetector flags multi-source disagreement
6. ProposalPersister writes to enrichment_proposals + audit log
```

See `SYSTEM-DESIGN.md` §6.1 for the full sequence diagram.

## When to escalate to a subagent

If you're implementing or debugging multi-step Bright Data work (e.g., wiring up all 3 tools end-to-end, handling response shape mismatches, debugging zone configuration), spawn `sentinel-enricher` rather than doing it inline — it keeps the main session focused on the broader build plan.

## Related skills

- **`bright-data-best-practices`** — authoritative API reference (all endpoints, all params)
- **`data-feeds`** — uses `bdata` CLI; Sentinel uses REST directly, but the CLI is useful for one-off testing
- **`search`** — same; useful for testing SERP queries before wiring them into Go
- **`scrape`** — same; useful for testing Web Unlocker calls
