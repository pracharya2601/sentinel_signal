import { NextResponse } from "next/server";
import type { NextRequest } from "next/server";

// Shared-password gate (HTTP Basic Auth) — Next 16 "proxy" (formerly
// middleware). This is NOT real auth: it's a door lock so a shared demo link
// can't let strangers burn OpenAI / Bright Data credits or pollute the queue.
// Real multi-tenant auth (WorkOS) is the v2 story; this is just a demo gate.
//
// OFF by default: if SITE_PASSWORD is unset the app is fully open — that's
// local dev AND the off-switch for the live judging window. Set SITE_PASSWORD
// (and optionally SITE_USER) in the deploy env to require the code.
//   Vercel:  add SITE_PASSWORD in Project → Settings → Environment Variables
//   local:   SITE_PASSWORD=... in .env.local
export function proxy(request: NextRequest) {
  const password = process.env.SITE_PASSWORD;
  if (!password) return NextResponse.next(); // gate disabled

  const user = process.env.SITE_USER || "sentinel";
  const expected = "Basic " + btoa(`${user}:${password}`);
  const got = request.headers.get("authorization") ?? "";

  if (got === expected) return NextResponse.next();

  // NOTE: header values must be Latin-1 (ByteString) — keep this realm ASCII;
  // a non-ASCII char (e.g. an em dash) throws and turns the 401 into a 500.
  return new NextResponse("Authentication required.", {
    status: 401,
    headers: { "WWW-Authenticate": 'Basic realm="SentinelSignal demo access"' },
  });
}

export const config = {
  // Gate every route except Next internals and static assets (no secrets
  // there, and excluding them keeps the login prompt to a single challenge).
  matcher: ["/((?!_next/static|_next/image|favicon.ico).*)"],
};
