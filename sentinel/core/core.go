// Package core owns Sentinel's shared Postgres database.
//
// The database holds the four MDM tables (accounts_golden, contacts_golden,
// enrichment_proposals, enrichment_audit) plus brightdata_cache. Other services
// (api, enrichment, mcp) reference this database via sqldb.Named("sentinel").
//
// See SYSTEM-DESIGN.md §5 for the data model and design rationale.
package core

import (
	"encore.dev/storage/sqldb"
)

// DB is the Sentinel database. Encore provisions Postgres locally on `encore run`
// and applies migrations from ./migrations automatically.
var DB = sqldb.NewDatabase("sentinel", sqldb.DatabaseConfig{
	Migrations: "./migrations",
})
