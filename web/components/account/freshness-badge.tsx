// FreshnessBadge — the data-health signal on golden records. Master data
// rots: a headcount verified 18 months ago is a liability. This badge makes
// the age of the record legible and flags anything past the re-verification
// SLA (default 90 days, matching enrichment/overview.go::stalenessWindowDays).
//
// Pure + server-safe — computes age at render time. Pages that use it are
// force-dynamic, so the relative age is always current.

import { freshnessStatus } from "@/lib/format";

export function FreshnessBadge({
  updatedAt,
  windowDays = 90,
  className,
}: {
  updatedAt: string;
  windowDays?: number;
  className?: string;
}) {
  const { stale, rel } = freshnessStatus(updatedAt, windowDays);

  return (
    <span
      className={`inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full text-[11px] font-medium border ${
        stale
          ? "bg-amber-50 text-amber-700 border-amber-200"
          : "bg-emerald-50 text-emerald-700 border-emerald-200"
      } ${className ?? ""}`}
      title={
        stale
          ? `Past the ${windowDays}-day re-verification window`
          : `Verified within the ${windowDays}-day window`
      }
    >
      <span
        className={`h-1.5 w-1.5 rounded-full ${
          stale ? "bg-amber-500" : "bg-emerald-500"
        }`}
      />
      {stale ? "Stale" : "Fresh"}
      <span className="text-muted-foreground/70 font-normal">· {rel}</span>
    </span>
  );
}
