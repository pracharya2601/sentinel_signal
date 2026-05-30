"use client";

// Merge / reconciliation history — the enterprise MDM beat on the
// golden-record page. Every `promoted` audit row carries the golden JSONB
// before and after the proposal merged in; this component renders the
// field-level diff so a steward can see EXACTLY how the system of record
// changed: which fields were overwritten, which were newly established, and
// which held. First-sighting promotions (no `before`) render as the genesis
// of the record. Read-only — all data comes from GetAccount's audit_events.

import { useState } from "react";
import { GitMerge, Plus, ArrowRight, ChevronDown, Sparkles } from "lucide-react";
import type { AuditEvent } from "@/lib/api";
import { formatRelativeTime, formatFieldValue } from "@/lib/format";
import { cn } from "@/lib/utils";

type JSONObject = Record<string, unknown>;

type FieldChange =
  | { kind: "changed"; field: string; before: unknown; after: unknown }
  | { kind: "added"; field: string; after: unknown };

type Merge = {
  id: string;
  createdAt: string;
  actorId: string;
  reason?: string;
  isGenesis: boolean;
  changed: FieldChange[];
  added: FieldChange[];
  heldCount: number;
};

function asObject(v: unknown): JSONObject {
  return v && typeof v === "object" && !Array.isArray(v) ? (v as JSONObject) : {};
}

function buildMerge(ev: AuditEvent): Merge {
  const after = asObject(ev.payload_after as unknown);
  const beforeRaw = ev.payload_before as unknown;
  const isGenesis = beforeRaw == null;
  const before = asObject(beforeRaw);

  const changed: FieldChange[] = [];
  const added: FieldChange[] = [];
  let heldCount = 0;

  for (const field of Object.keys(after).sort()) {
    const a = after[field];
    if (!(field in before)) {
      added.push({ kind: "added", field, after: a });
      continue;
    }
    const b = before[field];
    if (JSON.stringify(a) === JSON.stringify(b)) {
      heldCount++;
    } else {
      changed.push({ kind: "changed", field, before: b, after: a });
    }
  }

  return {
    id: ev.id,
    createdAt: ev.created_at,
    actorId: ev.actor_id,
    reason: ev.reason || undefined,
    isGenesis,
    changed,
    added,
    heldCount,
  };
}

export function MergeHistory({ events }: { events: AuditEvent[] }) {
  // `promoted` rows are the reconciliations; API returns newest-first.
  const merges = events
    .filter((e) => e.action === "promoted")
    .map(buildMerge);

  if (merges.length === 0) return null;

  return (
    <div className="rounded-lg border border-border bg-card p-4">
      <header className="flex items-center justify-between mb-3">
        <div className="flex items-center gap-2">
          <GitMerge className="size-3.5 text-muted-foreground" />
          <h3 className="text-[10px] uppercase tracking-[0.14em] text-muted-foreground font-medium">
            Reconciliation history
          </h3>
        </div>
        <span className="text-[10px] uppercase tracking-wider text-muted-foreground font-medium">
          {merges.length} {merges.length === 1 ? "merge" : "merges"}
        </span>
      </header>

      <p className="text-xs text-muted-foreground mb-3 leading-snug">
        Each approval merges a proposal into the system of record. Every field
        write is captured before → after — nothing changes silently.
      </p>

      <div className="flex flex-col gap-2">
        {merges.map((m, i) => (
          <MergeEntry key={m.id} merge={m} defaultOpen={i === 0} />
        ))}
      </div>
    </div>
  );
}

function MergeEntry({
  merge,
  defaultOpen,
}: {
  merge: Merge;
  defaultOpen: boolean;
}) {
  const [open, setOpen] = useState(defaultOpen);
  const changedN = merge.changed.length;
  const addedN = merge.added.length;

  return (
    <div className="rounded-md border border-border overflow-hidden">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="w-full flex items-center gap-3 px-3 py-2 text-left hover:bg-muted/40 transition-colors"
      >
        <span
          className={cn(
            "shrink-0 inline-flex items-center justify-center h-6 w-6 rounded-full border",
            merge.isGenesis
              ? "bg-blue-50 border-blue-200 text-blue-700"
              : "bg-emerald-50 border-emerald-200 text-emerald-700",
          )}
        >
          {merge.isGenesis ? (
            <Sparkles className="size-3" />
          ) : (
            <GitMerge className="size-3" />
          )}
        </span>

        <div className="flex-1 min-w-0">
          <div className="flex items-center gap-2 flex-wrap">
            <span className="text-sm font-medium text-foreground">
              {merge.isGenesis ? "Record established" : "Proposal merged"}
            </span>
            {!merge.isGenesis && changedN > 0 && (
              <Pill tone="amber">{changedN} changed</Pill>
            )}
            {addedN > 0 && (
              <Pill tone="emerald">
                {addedN} {merge.isGenesis ? "fields" : "added"}
              </Pill>
            )}
            {merge.heldCount > 0 && !merge.isGenesis && (
              <Pill tone="muted">{merge.heldCount} held</Pill>
            )}
          </div>
          <div className="text-[11px] text-muted-foreground mt-0.5 font-mono">
            {merge.actorId} · {formatRelativeTime(merge.createdAt)}
          </div>
        </div>

        <ChevronDown
          className={cn(
            "size-4 text-muted-foreground shrink-0 transition-transform",
            open && "rotate-180",
          )}
        />
      </button>

      {open && (
        <div className="border-t border-border px-3 py-2.5 bg-muted/20 space-y-2.5">
          {merge.changed.map((c) => (
            <ChangedRow key={c.field} change={c} />
          ))}
          {merge.added.map((c) => (
            <AddedRow key={c.field} change={c} genesis={merge.isGenesis} />
          ))}
          {!merge.isGenesis && merge.heldCount > 0 && (
            <div className="text-[11px] text-muted-foreground pt-1">
              {merge.heldCount} field{merge.heldCount === 1 ? "" : "s"} held —
              existing golden value already matched.
            </div>
          )}
          {changedN === 0 && addedN === 0 && (
            <div className="text-[11px] text-muted-foreground italic">
              No field-level changes recorded for this merge.
            </div>
          )}
        </div>
      )}
    </div>
  );
}

function ChangedRow({ change }: { change: FieldChange }) {
  if (change.kind !== "changed") return null;
  return (
    <div className="flex flex-col gap-1">
      <FieldName name={change.field} tone="amber" label="changed" />
      <div className="flex items-start gap-2 text-sm">
        <span className="flex-1 min-w-0 rounded bg-red-50/60 border border-red-100 px-2 py-1 text-red-900/80 line-through decoration-red-300 break-words">
          {formatFieldValue(change.before)}
        </span>
        <ArrowRight className="size-3.5 text-muted-foreground shrink-0 mt-1.5" />
        <span className="flex-1 min-w-0 rounded bg-emerald-50/70 border border-emerald-100 px-2 py-1 text-emerald-900 font-medium break-words">
          {formatFieldValue(change.after)}
        </span>
      </div>
    </div>
  );
}

function AddedRow({
  change,
  genesis,
}: {
  change: FieldChange;
  genesis: boolean;
}) {
  if (change.kind !== "added") return null;
  return (
    <div className="flex flex-col gap-1">
      <FieldName
        name={change.field}
        tone="emerald"
        label={genesis ? "established" : "new"}
      />
      <span className="text-sm rounded bg-emerald-50/70 border border-emerald-100 px-2 py-1 text-emerald-900 break-words flex items-start gap-1.5">
        <Plus className="size-3.5 shrink-0 mt-0.5 text-emerald-600" />
        <span className="min-w-0">{formatFieldValue(change.after)}</span>
      </span>
    </div>
  );
}

function FieldName({
  name,
  tone,
  label,
}: {
  name: string;
  tone: "amber" | "emerald";
  label: string;
}) {
  return (
    <div className="flex items-center gap-2">
      <span className="text-[10px] uppercase tracking-wider text-muted-foreground font-medium font-mono">
        {name}
      </span>
      <Pill tone={tone}>{label}</Pill>
    </div>
  );
}

function Pill({
  children,
  tone,
}: {
  children: React.ReactNode;
  tone: "amber" | "emerald" | "muted";
}) {
  const tones: Record<string, string> = {
    amber: "bg-amber-50 text-amber-700 border-amber-200",
    emerald: "bg-emerald-50 text-emerald-700 border-emerald-200",
    muted: "bg-muted text-muted-foreground border-border",
  };
  return (
    <span
      className={cn(
        "inline-flex items-center px-1.5 py-0.5 rounded-full text-[10px] font-medium border",
        tones[tone],
      )}
    >
      {children}
    </span>
  );
}
