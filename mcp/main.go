// sentinel-mcp — MCP server that exposes Sentinel's enrichment platform
// to MCP-aware AI hosts (Claude Desktop, etc.).
//
// Architecture:
//
//   Claude Desktop  --stdio MCP-->  this binary  --HTTP-->  Encore (sentinel)
//
// The MCP server is intentionally thin — it carries the protocol surface
// but does not own state. All state and business logic live in the
// Encore enrichment service. That way enrich/list/approve are the same
// operations whether they enter via the steward UI or via MCP.
//
// Tools exposed:
//   1. enrich_account(domain)              — kick off a fresh enrichment
//   2. list_pending_proposals(limit?)      — read the steward queue
//   3. get_account(account_id)             — read a golden record
//   4. propose_contact_update(...)         — propose a new contact (steward must approve)
//
// Usage from Claude Desktop's mcp.json:
//
//   {
//     "mcpServers": {
//       "sentinel": {
//         "command": "/path/to/sentinel-mcp",
//         "env": { "SENTINEL_API_URL": "http://localhost:4000" }
//       }
//     }
//   }
package main

import (
	"context"
	"log"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	serverName    = "sentinel"
	serverVersion = "0.1.0"
)

func main() {
	// Where to talk to the Encore backend. Defaults to local dev; demo
	// deploys override this in the Claude Desktop config env block.
	base := os.Getenv("SENTINEL_API_URL")
	if base == "" {
		base = "http://localhost:4000"
	}

	client := newSentinelClient(base)

	server := mcp.NewServer(
		&mcp.Implementation{Name: serverName, Version: serverVersion},
		nil,
	)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "enrich_account",
		Description: "Run AI-driven enrichment on a company domain. Creates a proposal in the steward queue; the steward must approve before the data lands in the golden record. Returns the proposal id and confidence score.",
	}, enrichAccountHandler(client))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_pending_proposals",
		Description: "List enrichment proposals awaiting steward review. Each row carries the target company, the confidence score, and a conflict flag.",
	}, listPendingHandler(client))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_account",
		Description: "Fetch a golden record by account UUID. Returns the company's verified firmographic data and linked contacts.",
	}, getAccountHandler(client))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "propose_contact_update",
		Description: "Propose a new contact (person) for an existing account. The contact will NOT be added to the golden record automatically — it lands in the steward queue for review. Every proposal requires a source_url (Sentinel's provenance rule applies to MCP writes too).",
	}, proposeContactHandler(client))

	// StdioTransport: read JSON-RPC frames from stdin, write to stdout.
	// Claude Desktop spawns this process and pipes both streams.
	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatalf("sentinel-mcp: server.Run: %v", err)
	}
}
