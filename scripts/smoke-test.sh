#!/usr/bin/env bash
# Bright Data smoke test for Sentinel.
# Runs 3 representative API calls and saves responses to samples/.
# Run from repo root: bash scripts/smoke-test.sh
#
# Lessons learned (do not regress):
# - --http1.1 required (Bright Data sends a `proxy-connection` header
#   that curl's HTTP/2 stack rejects)
# - --max-time 180 — SERP can be slow under load
# - LinkedIn slug must come from the real URL (Stripe = /company/stripe,
#   NOT /company/stripe-payments which is a dead page)
# - include_errors=true on Web Scraper API surfaces dead_page errors
#   that otherwise return silently
# - Some target sites (e.g. stripe.com) return 0-byte responses via
#   Web Unlocker — they likely block the proxy IP. Use a different
#   target (anthropic.com, linear.app work well)

set -euo pipefail
cd "$(dirname "$0")/.."

if [ ! -f .env ]; then
  echo "ERROR: .env not found. Copy .env.example to .env and fill in values."
  exit 1
fi
set -a; source .env; set +a

: "${BRIGHTDATA_API_KEY:?BRIGHTDATA_API_KEY not set in .env}"
: "${BRIGHTDATA_UNLOCKER_ZONE:?BRIGHTDATA_UNLOCKER_ZONE not set in .env}"
: "${BRIGHTDATA_SERP_ZONE:?BRIGHTDATA_SERP_ZONE not set in .env}"

mkdir -p samples

echo "=========================================="
echo "Test 1/3: SERP API — Stripe funding news"
echo "=========================================="
SERP_URL='https://www.google.com/search?q=Stripe+Series+H+funding&tbm=nws&brd_json=1&gl=us&hl=en'
curl -sS --fail-with-body --max-time 180 --http1.1 \
  --request POST "https://api.brightdata.com/request" \
  --header "Authorization: Bearer ${BRIGHTDATA_API_KEY}" \
  --header "Content-Type: application/json" \
  --data "$(jq -nc --arg zone "$BRIGHTDATA_SERP_ZONE" --arg url "$SERP_URL" '{zone:$zone,url:$url,format:"raw"}')" \
  -o samples/01-serp-stripe-news.json
echo "  -> samples/01-serp-stripe-news.json ($(wc -c < samples/01-serp-stripe-news.json) bytes)"
echo

echo "=========================================="
echo "Test 2/3: Web Scraper API — LinkedIn Stripe company"
echo "=========================================="
curl -sS --fail-with-body --max-time 120 --http1.1 \
  --request POST "https://api.brightdata.com/datasets/v3/scrape?dataset_id=gd_l1vikfnt1wgvvqz95w&format=json&include_errors=true" \
  --header "Authorization: Bearer ${BRIGHTDATA_API_KEY}" \
  --header "Content-Type: application/json" \
  --data '{"input":[{"url":"https://www.linkedin.com/company/stripe"}]}' \
  -o samples/02-linkedin-stripe.json
echo "  -> samples/02-linkedin-stripe.json ($(wc -c < samples/02-linkedin-stripe.json) bytes)"
echo

echo "=========================================="
echo "Test 3/3: Web Unlocker — anthropic.com (markdown)"
echo "=========================================="
# Note: stripe.com returns 0 bytes through Web Unlocker (likely IP-blocked).
# Pick a target that the proxy can reach. anthropic.com + linear.app both work well.
curl -sS --fail-with-body --max-time 120 --http1.1 \
  --request POST "https://api.brightdata.com/request" \
  --header "Authorization: Bearer ${BRIGHTDATA_API_KEY}" \
  --header "Content-Type: application/json" \
  --data "$(jq -nc --arg zone "$BRIGHTDATA_UNLOCKER_ZONE" '{zone:$zone,url:"https://anthropic.com",format:"raw",data_format:"markdown"}')" \
  -o samples/03-unlocker-anthropic.md
echo "  -> samples/03-unlocker-anthropic.md ($(wc -c < samples/03-unlocker-anthropic.md) bytes)"
echo

echo "=========================================="
echo "All 3 smoke tests complete."
echo "Inspect samples/ to validate response shapes match expectations."
echo "=========================================="
