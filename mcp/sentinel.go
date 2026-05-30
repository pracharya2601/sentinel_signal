// Sentinel HTTP client used by the MCP tool handlers.
//
// All four MCP tools resolve to one of these methods. Keeping the HTTP
// surface here (instead of inlining fetch calls in each handler) means
// auth, timeouts, and error wrapping live in one place.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// sentinelClient is a thin REST client for the Encore enrichment service.
// We deliberately do NOT import the Encore-generated typed client — that
// would couple this binary to the Encore module graph. REST + json keeps
// the MCP binary independently buildable and deployable.
type sentinelClient struct {
	base string
	http *http.Client
}

func newSentinelClient(base string) *sentinelClient {
	return &sentinelClient{
		base: base,
		// Generous timeout: enrich can take 20–30s on a cold path.
		http: &http.Client{Timeout: 120 * time.Second},
	}
}

func (c *sentinelClient) post(ctx context.Context, path string, body any, out any) error {
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("marshal body: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.base+path, bytes.NewReader(bodyBytes))
	if err != nil {
		return fmt.Errorf("new request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	return c.do(req, out)
}

func (c *sentinelClient) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", c.base+path, nil)
	if err != nil {
		return fmt.Errorf("new request: %w", err)
	}
	return c.do(req, out)
}

func (c *sentinelClient) do(req *http.Request, out any) error {
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call sentinel: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read body: %w", err)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("sentinel %s %s: HTTP %d: %s",
			req.Method, req.URL.Path, resp.StatusCode, string(raw))
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decode response: %w (raw=%.200s)", err, string(raw))
	}
	return nil
}

// -----------------------------------------------------------------------------
// Response types — mirror the Encore enrichment service shapes we care about.
// Field names match the JSON tags emitted by Encore.
// -----------------------------------------------------------------------------

type enrichResponse struct {
	ProposalID  string  `json:"proposal_id"`
	Confidence  float64 `json:"confidence"`
	HasConflict bool    `json:"has_conflict"`
	Iterations  int     `json:"iterations"`
	DurationMs  int64   `json:"duration_ms"`
}

type proposalSummary struct {
	ID           string  `json:"id"`
	TargetDomain string  `json:"target_domain"`
	CompanyName  string  `json:"company_name"`
	Confidence   float64 `json:"confidence"`
	HasConflict  bool    `json:"has_conflict"`
	Status       string  `json:"status"`
	CreatedAt    string  `json:"created_at"`
}

type listProposalsResponse struct {
	Proposals []proposalSummary `json:"proposals"`
}

type accountRecord struct {
	ID        string          `json:"id"`
	Domain    string          `json:"domain"`
	Name      string          `json:"name"`
	// Data is the flattened {field: value} object stored in accounts_golden.
	// Modelled as map[string]any (NOT json.RawMessage) so the SDK's schema
	// generator emits {"type":"object"}; with RawMessage it sees []byte and
	// emits an array-of-uint8 schema, which the runtime object then fails.
	Data      map[string]any  `json:"data"`
	CreatedAt string          `json:"created_at"`
	UpdatedAt string          `json:"updated_at"`
	Contacts  []contactRecord `json:"contacts"`
}

type contactRecord struct {
	ID        string `json:"id"`
	AccountID string `json:"account_id"`
	Name      string `json:"name"`
	Title     string `json:"title,omitempty"`
	LinkedIn  string `json:"linkedin,omitempty"`
	CreatedAt string `json:"created_at"`
}

type proposeContactResponse struct {
	ProposalID   string `json:"proposal_id"`
	AccountID    string `json:"account_id"`
	TargetDomain string `json:"target_domain"`
	Status       string `json:"status"`
}

// escapePath escapes a path segment for safe URL construction.
func escapePath(s string) string {
	return url.PathEscape(s)
}
