"use client";

// Signals feed — the real-time intelligence surface.
//
// Each card is a classified change to a governed record: what moved, why it
// matters, and the triggered downstream action. The steward can acknowledge a
// signal (close the loop) or filter by type/severity. Initial data is rendered
// server-side; ack mutates via a server action and optimistically updates here.

import { useState, useTransition } from "react";
import { ackSignal } from "@/lib/actions";
import type { Signal } from "@/lib/api";
import { formatRelativeTime, formatFieldValue } from "@/lib/format";
import {
  TrendingUp,
  UserCog,
  Users,
  AlertTriangle,
  Building2,
  Activity,
  ArrowRight,
  Check,
  Loader2,
  Zap,
  type LucideIcon,
} from "lucide-react";

const TYPE_META: Record<string, { icon: LucideIcon; label: string }> = {
  funding: { icon: TrendingUp, label: "Funding" },
  leadership: { icon: UserCog, label: "Leadership" },
  headcount: { icon: Users, label: "Headcount" },
  risk: { icon: AlertTriangle, label: "Risk" },
  firmographic: { icon: Building2, label: "Firmographic" },
  other: { icon: Activity, label: "Other" },
};

const SEVERITY_CLASS: Record<string, string> = {
  high: "bg-red-50 border-red-200 text-red-700",
  medium: "bg-amber-50 border-amber-200 text-amber-700",
  low: "bg-muted border-border text-muted-foreground",
};

type Filter = "all" | "high" | "funding" | "leadership" | "headcount" | "risk";

export function SignalsFeed({ initial }: { initial: Signal[] }) {
  const [signals, setSignals] = useState(initial);
  const [filter, setFilter] = useState<Filter>("all");
  const [pendingId, setPendingId] = useState<string | null>(null);
  const [, startTransition] = useTransition();

  function onAck(id: string) {
    setPendingId(id);
    startTransition(async () => {
      try {
        await ackSignal(id);
        setSignals((prev) =>
          prev.map((s) => (s.id === id ? { ...s, status: "acknowledged" } : s)),
        );
      } finally {
        setPendingId(null);
      }
    });
  }

  const filtered = signals.filter((s) => {
    if (filter === "all") return true;
    if (filter === "high") return s.severity === "high";
    return s.signal_type === filter;
  });

  const filters: { key: Filter; label: string }[] = [
    { key: "all", label: "All" },
    { key: "high", label: "High severity" },
    { key: "funding", label: "Funding" },
    { key: "leadership", label: "Leadership" },
    { key: "headcount", label: "Headcount" },
    { key: "risk", label: "Risk" },
  ];

  return (
    <div className="flex flex-col gap-3">
      {/* Filter chips */}
      <div className="flex flex-wrap items-center gap-1.5">
        {filters.map((f) => (
          <button
            key={f.key}
            type="button"
            onClick={() => setFilter(f.key)}
            className={`rounded-full border px-2.5 py-1 text-[11px] transition-colors ${
              filter === f.key
                ? "border-foreground bg-foreground text-background"
                : "border-border bg-muted/40 text-foreground hover:bg-muted"
            }`}
          >
            {f.label}
          </button>
        ))}
      </div>

      {filtered.length === 0 ? (
        <div className="rounded-lg border border-dashed border-border px-4 py-10 text-center text-sm text-muted-foreground">
          No signals match this filter.
        </div>
      ) : (
        <ul className="flex flex-col gap-2.5">
          {filtered.map((s) => (
            <SignalCard
              key={s.id}
              signal={s}
              onAck={onAck}
              acking={pendingId === s.id}
            />
          ))}
        </ul>
      )}
    </div>
  );
}

function SignalCard({
  signal,
  onAck,
  acking,
}: {
  signal: Signal;
  onAck: (id: string) => void;
  acking: boolean;
}) {
  const meta = TYPE_META[signal.signal_type] ?? TYPE_META.other;
  const Icon = meta.icon;
  const acked = signal.status === "acknowledged";

  return (
    <li
      className={`rounded-lg border bg-card p-3.5 flex flex-col gap-2.5 ${
        acked ? "border-border opacity-60" : "border-border"
      }`}
    >
      <div className="flex items-start gap-3">
        <span
          className={`shrink-0 flex items-center justify-center size-8 rounded-md border ${
            SEVERITY_CLASS[signal.severity] ?? SEVERITY_CLASS.low
          }`}
        >
          <Icon className="size-4" />
        </span>

        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2 flex-wrap">
            <span className="font-medium text-foreground text-sm">
              {signal.company_name}
            </span>
            <span
              className={`text-[9px] uppercase tracking-wider font-semibold rounded px-1.5 py-0.5 border ${
                SEVERITY_CLASS[signal.severity] ?? SEVERITY_CLASS.low
              }`}
            >
              {signal.severity}
            </span>
            <span className="text-[9px] uppercase tracking-wider text-muted-foreground font-medium">
              {meta.label}
            </span>
            <span className="ml-auto text-[10px] text-muted-foreground font-mono whitespace-nowrap">
              {formatRelativeTime(signal.detected_at)}
            </span>
          </div>

          <p className="text-xs text-foreground mt-1 leading-snug">
            {signal.summary}
          </p>

          {/* before -> after */}
          {(signal.old_value !== undefined || signal.new_value !== undefined) && (
            <div className="flex items-center gap-2 mt-1.5 text-[11px]">
              <span className="text-muted-foreground line-through truncate max-w-[40%]">
                {formatFieldValue(signal.old_value as unknown)}
              </span>
              <ArrowRight className="size-3 text-muted-foreground/50 shrink-0" />
              <span className="text-foreground font-medium truncate max-w-[40%]">
                {formatFieldValue(signal.new_value as unknown)}
              </span>
            </div>
          )}
        </div>
      </div>

      {/* Triggered action */}
      <div className="flex items-center gap-2 pl-11">
        <div className="flex items-center gap-1.5 flex-1 rounded-md bg-muted/40 border border-border px-2 py-1.5">
          <Zap className="size-3 text-emerald-600 shrink-0" />
          <span className="text-[11px] text-foreground">{signal.action}</span>
        </div>
        {acked ? (
          <span className="inline-flex items-center gap-1 text-[11px] text-emerald-700 font-medium px-2">
            <Check className="size-3.5" /> Acknowledged
          </span>
        ) : (
          <button
            type="button"
            onClick={() => onAck(signal.id)}
            disabled={acking}
            className="inline-flex items-center gap-1 rounded-md border border-border bg-card px-2.5 py-1.5 text-[11px] text-foreground hover:bg-muted transition-colors disabled:opacity-50"
          >
            {acking ? <Loader2 className="size-3 animate-spin" /> : <Check className="size-3" />}
            Acknowledge
          </button>
        )}
      </div>
    </li>
  );
}
