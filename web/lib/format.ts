// Display helpers shared across the queue and detail views.
//
// Keep these pure and dependency-light — they run in both server and
// client components.

export function formatConfidence(score: number): string {
  return score.toFixed(2);
}

// confidenceTone maps the score band to a Tailwind color family. We
// surface three bands: low (<0.5), medium (0.5–0.75), high (>0.75).
// The 0.95 cap means no automated proposal will land in a "perfect" tier.
export function confidenceTone(score: number): "low" | "medium" | "high" {
  if (score < 0.5) return "low";
  if (score < 0.75) return "medium";
  return "high";
}

// confidenceClasses returns the Tailwind utility classes for a pill of
// the given confidence tone. Light mode by design.
export function confidenceClasses(score: number): string {
  switch (confidenceTone(score)) {
    case "low":
      return "bg-amber-100 text-amber-900 border-amber-200";
    case "medium":
      return "bg-blue-100 text-blue-900 border-blue-200";
    case "high":
      return "bg-emerald-100 text-emerald-900 border-emerald-200";
  }
}

export function formatRelativeTime(iso: string): string {
  const then = new Date(iso).getTime();
  const now = Date.now();
  const diffMs = now - then;
  const minutes = Math.floor(diffMs / 60_000);
  if (minutes < 1) return "just now";
  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ago`;
  const days = Math.floor(hours / 24);
  if (days < 30) return `${days}d ago`;
  return new Date(iso).toLocaleDateString();
}

// freshnessStatus reports whether a record is past its re-verification SLA.
// Kept here (not in the component) so the time read stays out of React's
// render purity scope. windowDays defaults to the platform staleness window.
export function freshnessStatus(
  iso: string,
  windowDays = 90,
): { stale: boolean; rel: string } {
  const ageDays = (Date.now() - new Date(iso).getTime()) / 86_400_000;
  return { stale: ageDays >= windowDays, rel: formatRelativeTime(iso) };
}

// formatFieldValue renders a JSON-RawMessage field value as a human
// string. Arrays get one-line bullets, objects get JSON-stringified,
// strings/numbers/bools pass through.
export function formatFieldValue(raw: unknown): string {
  if (raw === null || raw === undefined) return "—";
  if (typeof raw === "string") return raw;
  if (typeof raw === "number" || typeof raw === "boolean") return String(raw);
  if (Array.isArray(raw)) {
    return raw.map((x) => (typeof x === "string" ? x : JSON.stringify(x))).join(" • ");
  }
  try {
    return JSON.stringify(raw);
  } catch {
    return String(raw);
  }
}

// providerLabel maps the locked provider strings to display names.
const providerLabels: Record<string, string> = {
  linkedin_company: "LinkedIn",
  serp: "Web search",
  company_site: "Company site",
};

export function providerLabel(provider: string): string {
  return providerLabels[provider] ?? provider;
}
