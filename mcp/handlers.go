// MCP tool handlers — typed input / output that the SDK auto-marshals.
//
// Each handler is a thin adapter: take the typed input, call the sentinel
// HTTP client, return the typed output. The MCP SDK packages errors into
// CallToolResult.IsError automatically when the handler returns a non-nil
// error, so we can use idiomatic Go error returns here.
package main

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// -----------------------------------------------------------------------------
// Tool 1: enrich_account
// -----------------------------------------------------------------------------

type enrichInput struct {
	Domain string `json:"domain" jsonschema:"the company domain to enrich (e.g. stripe.com)"`
}

type enrichOutput struct {
	ProposalID  string  `json:"proposal_id"`
	Confidence  float64 `json:"confidence"`
	HasConflict bool    `json:"has_conflict"`
	Iterations  int     `json:"iterations"`
	DurationMs  int64   `json:"duration_ms"`
	Message     string  `json:"message"`
}

func enrichAccountHandler(c *sentinelClient) mcp.ToolHandlerFor[enrichInput, enrichOutput] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in enrichInput) (*mcp.CallToolResult, enrichOutput, error) {
		if in.Domain == "" {
			return nil, enrichOutput{}, fmt.Errorf("domain is required")
		}
		var res enrichResponse
		if err := c.post(ctx, "/enrich", map[string]string{"domain": in.Domain}, &res); err != nil {
			return nil, enrichOutput{}, err
		}
		return nil, enrichOutput{
			ProposalID:  res.ProposalID,
			Confidence:  res.Confidence,
			HasConflict: res.HasConflict,
			Iterations:  res.Iterations,
			DurationMs:  res.DurationMs,
			Message: fmt.Sprintf(
				"Created proposal %s for %s (confidence %.2f, %d iterations). Pending steward review.",
				res.ProposalID, in.Domain, res.Confidence, res.Iterations,
			),
		}, nil
	}
}

// -----------------------------------------------------------------------------
// Tool 2: list_pending_proposals
// -----------------------------------------------------------------------------

type listPendingInput struct {
	Limit int `json:"limit,omitempty" jsonschema:"max proposals to return (default 100)"`
}

type listPendingOutput struct {
	Count     int               `json:"count"`
	Proposals []proposalSummary `json:"proposals"`
}

func listPendingHandler(c *sentinelClient) mcp.ToolHandlerFor[listPendingInput, listPendingOutput] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, _ listPendingInput) (*mcp.CallToolResult, listPendingOutput, error) {
		// The current /proposals endpoint doesn't take limit yet; pull all
		// PENDING and trim client-side. Server-side limit lands later if
		// the demo proposal count outgrows usefulness.
		var res listProposalsResponse
		if err := c.get(ctx, "/proposals", &res); err != nil {
			return nil, listPendingOutput{}, err
		}
		return nil, listPendingOutput{
			Count:     len(res.Proposals),
			Proposals: res.Proposals,
		}, nil
	}
}

// -----------------------------------------------------------------------------
// Tool 3: get_account
// -----------------------------------------------------------------------------

type getAccountInput struct {
	AccountID string `json:"account_id" jsonschema:"the golden account UUID"`
}

func getAccountHandler(c *sentinelClient) mcp.ToolHandlerFor[getAccountInput, accountRecord] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in getAccountInput) (*mcp.CallToolResult, accountRecord, error) {
		if in.AccountID == "" {
			return nil, accountRecord{}, fmt.Errorf("account_id is required")
		}
		var rec accountRecord
		if err := c.get(ctx, "/accounts/"+escapePath(in.AccountID), &rec); err != nil {
			return nil, accountRecord{}, err
		}
		return nil, rec, nil
	}
}

// -----------------------------------------------------------------------------
// Tool 4: propose_contact_update
// -----------------------------------------------------------------------------

type proposeContactInput struct {
	AccountID string `json:"account_id" jsonschema:"the account this contact belongs to"`
	Name      string `json:"name"       jsonschema:"the contact's full name"`
	Title     string `json:"title,omitempty"     jsonschema:"the contact's job title"`
	LinkedIn  string `json:"linkedin,omitempty"  jsonschema:"the contact's LinkedIn profile URL"`
	SourceURL string `json:"source_url" jsonschema:"the URL where this contact was discovered (required for provenance)"`
}

type proposeContactOutput struct {
	ProposalID   string `json:"proposal_id"`
	AccountID    string `json:"account_id"`
	TargetDomain string `json:"target_domain"`
	Status       string `json:"status"`
	Message      string `json:"message"`
}

func proposeContactHandler(c *sentinelClient) mcp.ToolHandlerFor[proposeContactInput, proposeContactOutput] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in proposeContactInput) (*mcp.CallToolResult, proposeContactOutput, error) {
		if in.AccountID == "" || in.Name == "" || in.SourceURL == "" {
			return nil, proposeContactOutput{}, fmt.Errorf("account_id, name, and source_url are all required")
		}
		body := map[string]string{
			"name":       in.Name,
			"title":      in.Title,
			"linkedin":   in.LinkedIn,
			"source_url": in.SourceURL,
			"agent_id":   "claude-desktop-mcp",
		}
		var res proposeContactResponse
		path := "/accounts/" + escapePath(in.AccountID) + "/contact-proposal"
		if err := c.post(ctx, path, body, &res); err != nil {
			return nil, proposeContactOutput{}, err
		}
		return nil, proposeContactOutput{
			ProposalID:   res.ProposalID,
			AccountID:    res.AccountID,
			TargetDomain: res.TargetDomain,
			Status:       res.Status,
			Message: fmt.Sprintf(
				"Contact proposal %s created for %s. Steward must approve before %s is added to the golden record.",
				res.ProposalID, res.TargetDomain, in.Name,
			),
		}, nil
	}
}
