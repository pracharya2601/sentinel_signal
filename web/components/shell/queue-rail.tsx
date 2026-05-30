"use client";

// QueueRail — narrow list of pending proposals on detail pages.
//
// Renders the queue as a scrollable left column with the current item
// highlighted. Click navigates; the parent page also wires j/k via
// ActionBar.navigate to step prev/next without leaving the page.

import Link from "next/link";
import { cn } from "@/lib/utils";
import { confidenceClasses, formatConfidence } from "@/lib/format";

export type QueueRailItem = {
  id: string;
  company_name: string;
  target_domain: string;
  confidence: number;
  has_conflict: boolean;
};

export function QueueRail({
  items,
  currentId,
  className,
}: {
  items: QueueRailItem[];
  currentId: string;
  className?: string;
}) {
  const currentIndex = items.findIndex((it) => it.id === currentId);
  const total = items.length;

  return (
    <aside
      className={cn(
        "hidden xl:flex flex-col w-56 shrink-0 border-r border-border bg-card/30 overflow-hidden",
        className,
      )}
    >
      <header className="px-3 py-2 border-b border-border flex items-center justify-between">
        <span className="text-[10px] uppercase tracking-[0.14em] text-muted-foreground font-medium">
          Queue
        </span>
        <span className="text-[10px] font-mono text-muted-foreground">
          {currentIndex >= 0 ? currentIndex + 1 : "—"} / {total}
        </span>
      </header>
      <div className="overflow-y-auto flex-1">
        {items.length === 0 ? (
          <div className="px-3 py-6 text-xs text-muted-foreground text-center italic">
            Queue clear.
          </div>
        ) : (
          <ul className="flex flex-col">
            {items.map((it) => {
              const active = it.id === currentId;
              return (
                <li key={it.id}>
                  <Link
                    href={`/proposals/${it.id}`}
                    className={cn(
                      "block px-3 py-2 border-l-2 text-xs transition-colors",
                      active
                        ? "border-l-foreground bg-muted/60 text-foreground"
                        : "border-l-transparent text-muted-foreground hover:bg-muted/40 hover:text-foreground",
                    )}
                    aria-current={active ? "true" : undefined}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span
                        className={cn(
                          "truncate font-medium",
                          active ? "text-foreground" : "text-foreground/90",
                        )}
                      >
                        {it.company_name}
                      </span>
                      {it.has_conflict && (
                        <span
                          className="h-1.5 w-1.5 rounded-full bg-red-500 shrink-0"
                          title="Conflict"
                          aria-label="Conflict"
                        />
                      )}
                    </div>
                    <div className="flex items-center justify-between gap-2 mt-0.5">
                      <span className="font-mono truncate opacity-80">
                        {it.target_domain}
                      </span>
                      <span
                        className={cn(
                          "shrink-0 inline-flex items-center px-1.5 py-0 rounded text-[10px] font-medium border",
                          confidenceClasses(it.confidence),
                        )}
                      >
                        {formatConfidence(it.confidence)}
                      </span>
                    </div>
                  </Link>
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </aside>
  );
}
