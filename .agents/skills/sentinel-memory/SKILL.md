---
name: sentinel-memory
description: How Sentinel exposes the golden record as a swappable, governed memory layer for agents — and exactly how to add or switch a memory provider (Cognee, a vector store, your own) without touching any caller. Use when adding/changing a memory backend, wiring agent recall, or explaining the "memory for agents" story. Companion to `sentinel-bright-data`, `SYSTEM-DESIGN.md`, and `QNA.md`.
---

# Sentinel Memory — governed, swappable memory for agents

## The idea (and the framing for the room)

**Sentinel's golden record IS agent memory** — the verified, sourced, human-approved kind. Instead of an agent hallucinating "how big is Notion?", it **recalls** a governed fact that carries provenance and a freshness stamp. That is exactly "memory + context for agents," with governance the others don't have.

The recall path is abstracted behind a **`Memory` interface** so the *retrieval backend is swappable*: ship our own Postgres store today, drop in Cognee's knowledge graph or a vector store later — **no caller changes.**

## The boundary that keeps this clean

A memory **provider is a RETRIEVAL engine, not a writer.** Reads (recall/context) are abstracted; **writes are not part of the interface.** In Sentinel every memory *write* goes through the governed `proposal → steward → golden` pipeline — that's the entire product thesis ("AI proposes, humans approve"). So:

- `Recall` → swappable provider (this skill).
- `Remember` → the existing `/enrich` + steward-approval path. **Never** add a silent write to a provider; it would bypass governance.

This boundary is also *why the swap is safe*: a provider only changes *how facts are retrieved*, never how they're trusted or written.

## The interface (the whole contract)

`enrichment/memory.go`:

```go
type Memory interface {
    Recall(ctx context.Context, q RecallQuery) (*RecallResult, error)
    Provider() string
}
```

- `RecallQuery{ Query string; Limit int }` — empty `Query` ⇒ most-recently-verified facts ("what do we know?").
- `RecalledFact{ Domain, Name, Data(json), VerifiedAt, Stale, ContactCount }` — every fact is sourced (it came from the golden record) and freshness-stamped.
- `RecallResult{ Provider, Query, Facts[] }`.

Read surface (agent / MCP / UI): `GET /memory/recall?q=&limit=` → `RecallResult`.

## The single swap point

There is exactly **one** place wiring changes — the factory in `memory.go`:

```go
func newMemory(provider string, db *sqldb.Database) Memory {
    switch provider {
    case "cognee":          return &CogneeMemory{ ... }
    case "sentinel", "":    return &SentinelMemory{db: db}   // default, always available
    default:                return &SentinelMemory{db: db}   // unknown ⇒ safe fallback
    }
}
```

Selected by the optional **`MemoryProvider`** secret (`enrichment.go` `secrets` struct). Unset ⇒ `sentinel`. Callers (`Service.memory`, `RecallMemory`) never reference a concrete provider.

## How to add / switch a provider (step by step)

Adding Cognee, a vector DB (pgvector/Pinecone/Weaviate), or any retrieval engine:

1. **Implement the interface.** New type in `memory.go` (or its own file) with `Recall` + `Provider`. Map your backend's hits → `[]RecalledFact`. Keep `Limit` capped (default impl caps at 50) and set `Stale` from a freshness field.
2. **Register it.** Add one `case "<name>":` to `newMemory`. That's the only caller-facing change.
3. **Add config.** New fields on the `secrets` struct (e.g. `CogneeAPIURL`, `CogneeAPIKey`); set via `encore secret set --type dev|prod <Name>`.
4. **Flip the switch.** `encore secret set MemoryProvider "<name>"`. Restart. `initService` logs the active provider; `GET /memory/recall` returns `"provider":"<name>"`.
5. **Test the swap, not just the provider.** Confirm callers are untouched and that an unset/unknown provider still falls back to `sentinel` (the app must never fail to boot because a memory backend is misconfigured).

### Honesty rule (do not break this)

A stubbed/un-wired provider **returns a clear error**, never fabricated facts (see `CogneeMemory.Recall`). Recalled "memory" that isn't real is worse than no memory — it reintroduces the hallucination the golden record exists to prevent. If you can't retrieve real governed facts, fail loud.

## Cognee adapter notes (for the v2 wire-up)

`CogneeMemory` is the seam. To implement `Recall`:
- POST the query to Cognee's search/retrieve endpoint (`apiURL` + bearer `apiKey`).
- Map returned graph nodes / chunks → `RecalledFact` (you'll need a domain/name + a freshness timestamp; if Cognee doesn't store provenance, keep Sentinel as the source-of-truth write-side and use Cognee purely for semantic recall over facts Sentinel already approved).
- Consider a **hybrid**: Sentinel for exact/keyword recall, Cognee for semantic/related-entity recall, merged in `Recall`. The interface already allows this — it's just another implementation.

## Talking point

"Memory is a provider, not a vendor lock-in. We ship a governed default — the golden record, with provenance and freshness — and the recall backend is swappable to Cognee, a vector store, or your own graph behind one interface. The thing that never changes is the governance: every fact an agent recalls was sourced and human-approved."
