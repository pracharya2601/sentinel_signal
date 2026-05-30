---
marp: true
theme: default
paginate: true
size: 16:9
style: |
  section {
    font-family: -apple-system, "Inter", "Segoe UI", sans-serif;
    background: #0b0f14;
    color: #e6edf3;
    font-size: 30px;
    padding: 64px 72px;
  }
  h1 { color: #ffffff; font-size: 56px; letter-spacing: -1px; }
  h2 { color: #ffffff; font-size: 40px; letter-spacing: -0.5px; }
  strong { color: #4ade80; }
  em { color: #93c5fd; font-style: normal; }
  a { color: #4ade80; }
  code { background: #161b22; color: #4ade80; padding: 2px 8px; border-radius: 6px; }
  pre { background: #161b22; border: 1px solid #21262d; border-radius: 12px; }
  blockquote { border-left: 4px solid #4ade80; color: #9fb0c0; padding-left: 24px; }
  table { font-size: 26px; }
  section.lead { text-align: center; justify-content: center; }
  section.lead h1 { font-size: 72px; }
  footer { color: #4b5563; }
---

<!-- _class: lead -->

# SentinelSignal

## The live-data layer for your CRM, ERP & warehouse

An **account enrichment pipeline for live data** — powered by Bright Data.

<!--
Open with the lead opener: "Your CRM and ERP are systems of record — but the records
go stale the second they're saved. SentinelSignal is the account enrichment pipeline
for live data: it continuously enriches every account from the open web and syncs the
clean record back into your CRM, warehouse, or MDM."
-->

---

## The problem

Your systems of record **store** account data.
Nothing keeps it **true**.

- Headcount, funding, HQ, leadership, tech stack — typed in once, then they **rot**
- VPs leave · companies raise · HQs move · stacks change — your CRM never finds out
- A field someone touched two years ago is quietly running your routing, scoring, and quota

<!--
15 seconds. The firmographic fields decay the moment they're saved and nobody's job is
to keep them current. This is a universal, boring, expensive problem.
-->

---

## Why today's tools don't fix it

| | What they do | The gap |
|---|---|---|
| **Enrichment** (Clay, Apollo, ZoomInfo) | Hand you a one-time data dump | Ages the instant it lands — no loop |
| **MDM** (Informatica, Reltio) | Heavyweight, batch, copy-data-out | Pre-AI, services-led, slow |
| **The CRM/ERP itself** | System of record | *Consumes* fresh data — was never the thing that keeps it fresh |

> There's no **live pipeline** that continuously reconciles the record against reality.

<!--
Enrichment is a feature, not a pipeline. MDM is the right idea but pre-AI. The CRM is a
consumer, not a source of truth for the entity itself. The gap is the continuous loop.
-->

---

## The product

# An account enrichment pipeline for **live data**

CRM/ERP for the facts that change.

The freshness layer that sits **next to** your system of record, keeps every account
true to the real world, and **syncs it back** into your CRM, warehouse, or MDM.

<!--
One-liner slide. Land the category: not a vendor, not an MDM clone — the live pipeline.
-->

---

## How it works

```
 Live web          AI            Scored &         Human          Golden          Synced
(Bright Data) →  enriches   →    sourced     →   approves   →    record    →      OUT
                                                    │                               │
                                              the trust gate          CRM · Snowflake · MDM
```

1. **Scope** the accounts that matter (open deals, ICP, renewals)
2. A **signal** says one changed → agent re-enriches *just that account* live
3. Facts are **scored & bound to their source**; conflicts surfaced, not guessed
4. A human **approves** → golden record updates → **pushed downstream**

<!--
This is a pipeline, not a one-shot tool. The approve step is the TRUST GATE that makes
AI-sourced live data safe to write into a system of record — it's the how, not the headline.
-->

---

## Bright Data — the data plane

The public web, as a **reliable, queryable upstream** — like Snowflake or Salesforce, but for the open internet.

- **SERP API** — company news, funding, discovery
- **Web Scraper API** — LinkedIn firmographics & leadership, Crunchbase
- **Web Unlocker** — long-tail company sites, anti-bot handled
- **MCP** — Claude calls the tools natively in an intelligent retrieval loop

> Provenance you can defend in an audit — every fact traces to a request, URL, timestamp.

<!--
Bright Data is what turns "fragile scrapers" into a dependable data plane. The compliance/
provenance angle is the enterprise hook — keep it in your back pocket.
-->

---

## Why you can trust AI-sourced data

**Confidence-scored** · **source-bound** · **conflict-aware**

- Every fact: model certainty × source agreement × source quality × recency (cap 0.95)
- **Extractive source-binding** — the orchestrator (not the LLM) checks each value is *actually present* in the scraped payload
- Sources disagree? → flagged **CONFLICT**, both values shown, a human decides — in the audit forever

<!--
This is the answer to "how do I trust data an AI wrote?" The score is interpretable, the
provenance is machine-checked, and conflicts are surfaced not silently resolved. Notion =
38 vs 500 is the live money shot.
-->

---

## The architecture

```
USER / agent  →  Encore Go orchestrator  →  Claude (tool use)
                                              ├─ Bright Data MCP: SERP / LinkedIn / Unlocker
                                              ▼
              Claude synthesizes → structured proposal + per-field sources
                                              ▼
              Encore: validate · score · source-bind · persist · audit
                                              ▼
              Steward dashboard (Next.js) → approve → golden record → push OUT
```

**Encore Go** · **Next.js** · **Postgres** · **Claude via a swappable inference seam (AI/ML API → 300+ models)**

<!--
Inference is a commodity behind one OpenAI-compatible seam — flip a key, change the model,
zero code change. The moat is the evidence loop + governed pipeline, not the endpoint.
-->

---

## What's built — live & deployed

**Real, today:**
- ✅ Agentic enrichment (Claude + Bright Data, real tool-use)
- ✅ Confidence scoring + machine-checked source-binding
- ✅ Conflict detection + interactive resolution + merge history
- ✅ Outbound sync → simulated Snowflake/Databricks with rendered `MERGE` SQL
- ✅ **Ask SentinelSignal** — grounded chat, cited or it refuses
- ✅ Deployed on Encore Cloud + Vercel

**Roadmap (v2):** live warehouse creds · CRM bi-directional sync · multi-tenant · policy auto-approval

<!--
Be honest about built vs vision — credibility. Everything in the "real" column is
demoable live right now.
-->

---

## Why it wins

- **vs. enrichment vendors** — they're a *source*; we're the *pipeline* that reconciles many sources continuously and syncs the truth back
- **vs. MDM incumbents** — AI-native proposals instead of rules engines; warehouse-native instead of copy-data-out
- **vs. "let the AI write directly"** — hallucinations + compliance make autonomous writes a non-starter; the trust gate is the adoption path

> Enrichment is a feature. The **live pipeline + golden record** is the product.

<!--
Three crisp comparisons. The last bullet is the category claim.
-->

---

<!-- _class: lead -->

# SentinelSignal

### The live-data layer for the accounts that matter.

Your system of record tells you what your team *did*.
We keep it true to who the company actually **is** — right now.

**Powered by Bright Data**

<!--
20-second close. Then: QR code to sentinelsignal.com + contact. Thank you.
Add your QR code / Calendly / demo URL to this slide before exporting.
-->
