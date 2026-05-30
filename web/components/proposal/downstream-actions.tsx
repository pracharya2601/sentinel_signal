"use client";

// DownstreamDrawer — collapsible footer for the downstream actions teaser.
//
// Pinned thin bar at the bottom of the proposal detail middle column.
// Click the chevron (or anywhere on the header) to expand UP — the rows
// panel renders above the bar, the diff/scroll area re-flows to fill the
// remaining space. Click again to collapse.
//
// State is per-status: PENDING shows "Will fire on approval", APPROVED
// shows "Fired" with a tick. Each row stays terse — this is a
// coming-soon teaser, not a real status feed.

import { useState } from "react";
import { ChevronUp, ChevronDown, Check } from "lucide-react";
import { cn } from "@/lib/utils";

const ACTIONS = [
  {
    name: "Push to customer Snowflake CDWP",
    detail: "Warehouse-native — no copy of golden record leaves customer cloud.",
    tag: "warehouse-native",
  },
  {
    name: "Create lineage event",
    detail: "Versions the change in the catalog. Source: SentinelSignal proposal.",
    tag: "lineage",
  },
  {
    name: "Notify RevOps lead in Slack",
    detail: "Workflow rule: high-confidence accounts ping #revops-signals.",
    tag: "workflow",
  },
];

type Status = "PENDING" | "APPROVED" | "REJECTED";

export function DownstreamActions({ status }: { status: Status }) {
  const [expanded, setExpanded] = useState(false);
  const fired = status === "APPROVED";

  return (
    <div className="shrink-0 border-t border-border bg-background">
      {expanded && (
        <ul className="divide-y divide-border max-h-56 overflow-y-auto">
          {ACTIONS.map((a) => (
            <li
              key={a.name}
              className="px-5 py-2.5 flex items-start gap-3 text-sm"
            >
              <StatusGlyph fired={fired} />
              <div className="flex-1 min-w-0">
                <div className="flex items-center gap-2 flex-wrap">
                  <span
                    className={cn(
                      "text-sm",
                      fired ? "font-medium text-foreground" : "text-foreground/85",
                    )}
                  >
                    {a.name}
                  </span>
                  <span className="text-[10px] uppercase tracking-wider px-1.5 py-0.5 rounded bg-muted text-muted-foreground font-medium">
                    {a.tag}
                  </span>
                </div>
                <p className="text-xs text-muted-foreground mt-0.5">
                  {a.detail}
                </p>
              </div>
              {fired && (
                <span className="text-[10px] text-emerald-600 font-mono whitespace-nowrap">
                  just now
                </span>
              )}
            </li>
          ))}
        </ul>
      )}
      <button
        type="button"
        onClick={() => setExpanded((v) => !v)}
        className={cn(
          "w-full h-9 px-5 flex items-center justify-between gap-3 text-left hover:bg-muted/40 transition-colors",
          expanded && "border-t border-border",
        )}
        aria-expanded={expanded}
        aria-controls="downstream-actions-list"
        title={expanded ? "Collapse" : "Expand"}
      >
        <span className="flex items-center gap-2">
          {expanded ? (
            <ChevronDown className="size-3.5 text-muted-foreground" />
          ) : (
            <ChevronUp className="size-3.5 text-muted-foreground" />
          )}
          <span className="text-[10px] uppercase tracking-[0.14em] text-muted-foreground font-medium">
            Downstream actions
          </span>
          <span className="inline-flex items-center justify-center min-w-[1.25rem] h-5 px-1.5 rounded-full text-[10px] font-medium bg-muted text-muted-foreground">
            {ACTIONS.length}
          </span>
        </span>
        <span className="text-[10px] uppercase tracking-wider text-muted-foreground/80 font-medium">
          {fired ? "Fired on approval" : "Will fire on approval"}
        </span>
      </button>
    </div>
  );
}

function StatusGlyph({ fired }: { fired: boolean }) {
  if (fired) {
    return (
      <div className="mt-0.5 h-5 w-5 rounded-full bg-emerald-100 text-emerald-700 flex items-center justify-center shrink-0">
        <Check className="size-3" />
      </div>
    );
  }
  return (
    <div className="mt-0.5 h-5 w-5 rounded-full border-2 border-border shrink-0" />
  );
}
