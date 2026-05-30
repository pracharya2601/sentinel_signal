// Provenance graph — the visual lineage of a golden record.
//
// Reads the SAME governed context bundle an agent consumes (GET /context/:domain)
// and renders it as a field → sources → confidence flow. This is the "every
// fact traces to a Bright Data source" claim made literal: a steward (or a
// judge) can see exactly where each value came from and how strongly it's held.
//
// Server component — the page fetches the context and passes it in. Facts with
// no source proposal (older seeded records) render honestly as "direct entry".

import type { AgentContext, ContextFact } from "@/lib/api";
import { Card } from "@/components/ui/card";
import { formatFieldValue, providerLabel, formatRelativeTime } from "@/lib/format";
import { ArrowRight, ShieldCheck, Database } from "lucide-react";

export function ProvenanceGraph({ context }: { context: AgentContext }) {
  const facts = context.facts ?? [];

  return (
    <Card className="p-4 bg-card">
      <header className="flex items-center justify-between mb-1">
        <h3 className="text-[10px] uppercase tracking-[0.14em] text-muted-foreground font-medium">
          Provenance &amp; lineage
        </h3>
        <span className="text-[10px] uppercase tracking-wider text-muted-foreground font-medium">
          {facts.length} facts
        </span>
      </header>
      <p className="text-[11px] text-muted-foreground mb-3 leading-snug">
        Every fact below traces to the source that produced it and the
        confidence it was scored at — the same governed bundle an agent reads
        from{" "}
        <code className="font-mono text-[10px] bg-muted px-1 py-0.5 rounded">
          GET /context/{context.domain}
        </code>
        .
      </p>

      {facts.length === 0 ? (
        <div className="text-xs text-muted-foreground italic py-6 text-center">
          No governed facts on this record yet.
        </div>
      ) : (
        <ul className="flex flex-col divide-y divide-border/60">
          {facts.map((f) => (
            <LineageRow key={f.field} fact={f} />
          ))}
        </ul>
      )}
    </Card>
  );
}

function LineageRow({ fact }: { fact: ContextFact }) {
  const sources = fact.sources ?? [];
  const hasProvenance = sources.length > 0;

  return (
    <li className="grid grid-cols-1 md:grid-cols-[minmax(0,1fr)_auto_minmax(0,1.1fr)_auto] items-center gap-3 py-2.5">
      {/* Field + value (the governed fact) */}
      <div className="min-w-0">
        <div className="text-[10px] uppercase tracking-wider text-muted-foreground font-mono">
          {fact.field}
        </div>
        <div className="text-sm text-foreground truncate" title={formatFieldValue(fact.value as unknown)}>
          {formatFieldValue(fact.value as unknown)}
        </div>
      </div>

      {/* Connector */}
      <ArrowRight className="hidden md:block size-3.5 text-muted-foreground/40 shrink-0" />

      {/* Sources */}
      <div className="flex flex-wrap items-center gap-1.5">
        {hasProvenance ? (
          sources.map((s, i) => (
            <span
              key={i}
              className="inline-flex items-center gap-1 rounded-md border border-border bg-muted/50 px-1.5 py-0.5 text-[10px] text-foreground"
              title={s.url ? `${s.url} · scraped ${formatRelativeTime(s.scraped_at)}` : undefined}
            >
              <Database className="size-3 text-muted-foreground" />
              {providerLabel(s.provider)}
            </span>
          ))
        ) : (
          <span className="inline-flex items-center gap-1 rounded-md border border-dashed border-border px-1.5 py-0.5 text-[10px] text-muted-foreground italic">
            direct entry — no source proposal
          </span>
        )}
      </div>

      {/* Confidence */}
      <ConfidenceMeter value={fact.confidence} hasProvenance={hasProvenance} lowConfidence={fact.low_confidence} />
    </li>
  );
}

function ConfidenceMeter({
  value,
  hasProvenance,
  lowConfidence,
}: {
  value: number;
  hasProvenance: boolean;
  lowConfidence: boolean;
}) {
  if (!hasProvenance || value <= 0) {
    return (
      <div className="flex items-center justify-end gap-1 w-28 shrink-0">
        <span className="text-[10px] text-muted-foreground/60 font-mono">—</span>
      </div>
    );
  }
  const pct = Math.round(value * 100);
  const tone = lowConfidence
    ? "bg-amber-400"
    : value >= 0.75
      ? "bg-emerald-500"
      : "bg-blue-400";
  return (
    <div className="flex items-center justify-end gap-2 w-28 shrink-0">
      <div className="h-1.5 flex-1 rounded-full bg-muted overflow-hidden">
        <div className={`h-full rounded-full ${tone}`} style={{ width: `${pct}%` }} />
      </div>
      <span className="inline-flex items-center gap-0.5 text-[11px] font-mono tabular-nums text-foreground w-9 justify-end">
        {value >= 0.75 && <ShieldCheck className="size-3 text-emerald-600" />}
        {pct}
      </span>
    </div>
  );
}
