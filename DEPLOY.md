# SentinelSignal — Deploy Runbook

Two deploy units, each its **own git repo**:

| Unit | Path | Target | Status |
|---|---|---|---|
| Backend | `sentinel/` (Encore Go) | Encore Cloud | linked — app `sentinel-yc2i`, git remote `encore` |
| Frontend | `web/` (Next.js) | Vercel | no remote yet |

**Order:** backend secrets → push backend → seed prod DB → frontend env → push frontend.

---

## 0. Prereqs
- `encore auth whoami` → logged in.
- Have your **OpenAI** key + **Bright Data** key ready. (Cognee + AIML are optional — skipped for now.)

## 1. Backend → Encore

### 1a. Secrets (your keys)
```bash
cd sentinel
encore secret set --type prod OpenAIAPIKey            # REQUIRED — inference for enrich, /ask, chat
encore secret set --type prod BrightDataAPIKey        # REQUIRED for live enrichment
encore secret set --type prod BrightDataUnlockerZone  # value: sentinel_unlocker
encore secret set --type prod BrightDataSerpZone      # value: sentinel_serp

# REQUIRED to be DEFINED (the code declares them; Encore's infra step fails the
# whole deploy if any declared secret is missing). Set them to the in-code
# defaults — no behavior change, this just satisfies the "must be defined" check:
printf 'gpt-4o'                 | encore secret set --type prod LLMModel
printf 'gpt-4o'                 | encore secret set --type prod LLMRouterModel
printf 'text-embedding-3-small' | encore secret set --type prod LLMEmbedModel

# optional:
# encore secret set --type prod SlackWebhookURL       # approval ping
# encore secret set --type prod AIMLAPIKey            # flips inference to the AI/ML API gateway instead of OpenAI
```
Leave `MemoryProvider` **unset** → defaults to the built-in `sentinel` store. (Cognee is a fast-follow, not required.)

### 1b. Deploy
```bash
git push encore master
```
- Watch the build: **https://app.encore.cloud/sentinel-yc2i** — it compiles, runs migrations 1–8, deploys.
- If it says no environment exists, create one in the dashboard (Cloud: **Encore**, free tier) tracking `master`, then push again.
- Copy the **prod API base URL** + the **environment name** (e.g. `production`) from the dashboard.

### 1c. Seed the production DB — IMPORTANT, it starts EMPTY
The deployed DB has schema (migrations) but **zero rows**. Load the demo backdrop:
```bash
# from sentinel/  (use the env name from 1b)
encore db shell sentinel --env=<env> --write < seed.sql
```
Loads 28 accounts, 12 proposals, 17 contacts, 104 audit events, 19 signals.
(`sinks` + `refresh_policy` come from migrations; the simulated warehouse starts empty — pushing fills it, which is a nice live demo beat.)

## 2. Frontend → Vercel
```bash
cd web
npx vercel            # login + link; root dir = web/ (you're in it)
```
Then **Vercel → Project → Settings → Environment Variables** (Production):

| Var | Value |
|---|---|
| `SENTINEL_API_URL` | the Encore prod API URL from 1b |
| `SITE_USER` | `sentinel` |
| `SITE_PASSWORD` | your demo gate password |

Redeploy so the env applies:
```bash
npx vercel --prod
```

## 3. Smoke test
- `curl https://<prod-api>/__encore/healthz` → `200`
- `curl https://<prod-api>/overview` → `accounts_under_management: 28`
- Open the Vercel URL → sign in (`SITE_USER`/`SITE_PASSWORD`) → `/overview` shows 28 accounts.
- **Ask SentinelSignal** (⌘K) → "What do we know about Vercel?" → grounded, cited answer.
- `/sources` → **Push latest golden record** → row lands in the simulated warehouse + rendered `MERGE` SQL.

---

## Secrets reference

**Backend (Encore secrets):**

| Secret | Required? | Notes |
|---|---|---|
| `OpenAIAPIKey` **or** `AIMLAPIKey` | one required | inference (enrich / ask / chat). OpenAI alone is enough. |
| `BrightDataAPIKey` + `BrightDataUnlockerZone` + `BrightDataSerpZone` | for live enrichment | seeded data browses/chats/pushes fine without it |
| `SlackWebhookURL` | optional | approval ping; no-ops if unset |
| `MemoryProvider` (+ `CogneeAPIURL`/`CogneeAPIKey`) | optional | default `sentinel`; set `cognee` only to demo the swap |
| `LLMModel` / `LLMRouterModel` / `LLMEmbedModel` | **must be defined** | declared in code → Encore's infra check fails the deploy if unset. Set to defaults (`gpt-4o` / `gpt-4o` / `text-embedding-3-small`); these equal the in-code fallbacks, so no behavior change. |

**Frontend (Vercel env):** `SENTINEL_API_URL` (required, = Encore prod URL), `SITE_USER` + `SITE_PASSWORD` (the demo gate; unset `SITE_PASSWORD` = app fully open).

---

## Notes
- **Redeploys:** backend = `git push encore master`; frontend = `npx vercel --prod` (or push to the connected git remote).
- **Migrations** run automatically on every backend deploy — never hand-run them on prod.
- **Re-seeding:** `seed.sql` is plain INSERTs (no `ON CONFLICT`); only load it into an empty DB, or it'll hit PK conflicts.
