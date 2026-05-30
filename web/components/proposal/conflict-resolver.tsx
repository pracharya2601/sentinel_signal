"use client";

// ConflictResolver — the master-data "two sources disagree, a human decides"
// workflow. When enrichment surfaces a field with conflicting values (e.g.
// LinkedIn says headcount 38, Crunchbase says 500), this component shows the
// candidates side-by-side WITH their source evidence and lets the steward
// pick the winner. The choice maps to conflict_resolutions[field] = altIndex
// and is committed via approveWithResolutions — the backend swaps the chosen
// value into the golden record and clears the conflict (golden.go).
//
// This is a staged-then-committed action: nothing changes until the steward
// clicks Approve. Keeping the human as the only path to a committed value is
// the §1 "AI proposes, humans approve" rule made literal.

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { Scale, Check, AlertTriangle, ArrowRight } from "lucide-react";
import { approveWithResolutions } from "@/lib/actions";
import type { Source } from "@/lib/api";
import { formatFieldValue, providerLabel, formatRelativeTime } from "@/lib/format";
import { cn } from "@/lib/utils";

export type ConflictCandidate = {
  value: unknown;
  sources: Source[];
};

export type ConflictField = {
  name: string;
  primary: ConflictCandidate;
  alternatives: ConflictCandidate[];
};

// selection index convention: -1 = keep primary value; 0..n-1 = alternative i.
const PRIMARY = -1;

export function ConflictResolver({
  proposalId,
  conflicts,
}: {
  proposalId: string;
  conflicts: ConflictField[];
}) {
  const router = useRouter();
  const [picks, setPicks] = useState<Record<string, number>>(() =>
    Object.fromEntries(conflicts.map((c) => [c.name, PRIMARY])),
  );
  const [pending, startTransition] = useTransition();
  const [error, setError] = useState<string | null>(null);

  if (conflicts.length === 0) return null;

  const resolvedCount = Object.values(picks).filter((i) => i !== PRIMARY).length;

  function commit() {
    setError(null);
    // Only fields where an alternative was chosen become resolutions; a kept
    // primary needs no entry (the backend keeps the original value).
    const resolutions: Record<string, number> = {};
    for (const [name, idx] of Object.entries(picks)) {
      if (idx !== PRIMARY) resolutions[name] = idx;
    }
    startTransition(async () => {
      try {
        const res = await approveWithResolutions(proposalId, resolutions);
        // Land on the freshly-merged golden record so the chosen value is
        // visible in the system of record + reconciliation history.
        router.push(`/accounts/${res.account_id}`);
        router.refresh();
      } catch {
        setError("Approve failed — see server logs and try again.");
      }
    });
  }

  return (
    <div className="rounded-lg border border-red-200 bg-red-50/40 p-4">
      <header className="flex items-center gap-2 mb-1">
        <span className="flex items-center justify-center size-6 rounded-md bg-red-100 text-red-700">
          <Scale className="size-3.5" />
        </span>
        <h3 className="text-sm font-semibold text-red-900">Resolve source conflict</h3>
        <span className="ml-auto text-[11px] text-red-700 font-medium">
          {conflicts.length} field{conflicts.length === 1 ? "" : "s"} disagree
        </span>
      </header>
      <p className="text-xs text-red-700/90 mb-3 leading-snug">
        Two or more sources reported different values. Pick the value that becomes
        the system of record — your choice is recorded in the audit trail.
      </p>

      <div className="flex flex-col gap-3">
        {conflicts.map((c) => (
          <div key={c.name} className="rounded-md border border-red-200 bg-card p-3">
            <div className="flex items-center gap-2 mb-2">
              <AlertTriangle className="size-3.5 text-red-500" />
              <span className="text-[10px] uppercase tracking-wider text-muted-foreground font-mono font-medium">
                {c.name}
              </span>
            </div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
              <CandidateTile
                label="LinkedIn / primary"
                candidate={c.primary}
                selected={picks[c.name] === PRIMARY}
                onSelect={() => setPicks((p) => ({ ...p, [c.name]: PRIMARY }))}
              />
              {c.alternatives.map((alt, i) => (
                <CandidateTile
                  key={i}
                  label={`Alternative ${c.alternatives.length > 1 ? i + 1 : ""}`.trim()}
                  candidate={alt}
                  selected={picks[c.name] === i}
                  onSelect={() => setPicks((p) => ({ ...p, [c.name]: i }))}
                />
              ))}
            </div>
          </div>
        ))}
      </div>

      {error && (
        <div className="mt-3 text-xs text-red-700 font-medium">{error}</div>
      )}

      <div className="mt-3 flex items-center gap-3">
        <button
          type="button"
          onClick={commit}
          disabled={pending}
          className="inline-flex items-center gap-1.5 rounded-md bg-emerald-600 px-3.5 py-2 text-white text-sm font-medium hover:bg-emerald-700 disabled:opacity-50 transition-colors"
        >
          {pending ? "Committing…" : "Approve with selected values"}
          {!pending && <ArrowRight className="size-3.5" />}
        </button>
        <span className="text-[11px] text-muted-foreground">
          {resolvedCount === 0
            ? "Keeping all primary values"
            : `${resolvedCount} field${resolvedCount === 1 ? "" : "s"} overridden`}
        </span>
      </div>
    </div>
  );
}

function CandidateTile({
  label,
  candidate,
  selected,
  onSelect,
}: {
  label: string;
  candidate: ConflictCandidate;
  selected: boolean;
  onSelect: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onSelect}
      className={cn(
        "text-left rounded-md border p-2.5 transition-colors",
        selected
          ? "border-emerald-500 bg-emerald-50 ring-1 ring-emerald-500/30"
          : "border-border bg-background hover:border-emerald-300",
      )}
    >
      <div className="flex items-center justify-between gap-2 mb-1">
        <span className="text-[10px] uppercase tracking-wider text-muted-foreground font-medium">
          {label}
        </span>
        <span
          className={cn(
            "inline-flex items-center justify-center size-4 rounded-full border text-[9px] font-bold shrink-0",
            selected
              ? "bg-emerald-500 border-emerald-500 text-white"
              : "border-border text-transparent",
          )}
        >
          <Check className="size-2.5" />
        </span>
      </div>
      <div className="text-sm font-medium text-foreground break-words">
        {formatFieldValue(candidate.value)}
      </div>
      {candidate.sources.length > 0 && (
        <div className="mt-1.5 flex flex-wrap gap-1">
          {candidate.sources.map((s, i) => (
            <span
              key={i}
              className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-[10px] bg-muted text-muted-foreground font-medium border border-border"
              title={s.url}
            >
              <span className="h-1 w-1 rounded-full bg-emerald-500" />
              {providerLabel(s.provider)}
              {typeof s.scraped_at === "string" && s.scraped_at && (
                <span className="text-muted-foreground/60">
                  · {formatRelativeTime(s.scraped_at)}
                </span>
              )}
            </span>
          ))}
        </div>
      )}
    </button>
  );
}
