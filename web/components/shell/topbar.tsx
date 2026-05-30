"use client";

// Topbar — fixed band above <main>.
//
// Holds a search input (placeholder behavior at Tier-2 — ⌘K focuses it
// but does nothing else), and the user chip. Brand lives in the sidebar
// already, so the topbar stays uncluttered.

import { useEffect, useRef } from "react";
import { Search } from "lucide-react";
import { cn } from "@/lib/utils";

export function Topbar({ className }: { className?: string }) {
  const inputRef = useRef<HTMLInputElement | null>(null);

  // ⌘K / Ctrl+K → focus search. The search field itself doesn't do
  // anything yet; the gesture is the Tier-2 demo signal.
  useEffect(() => {
    function onKeyDown(e: KeyboardEvent) {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        inputRef.current?.focus();
      }
    }
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, []);

  return (
    <header className={cn("h-12 px-4 flex items-center gap-4", className)}>
      <div className="flex-1 max-w-xl">
        <label className="relative block">
          <Search
            className="size-4 absolute left-2.5 top-1/2 -translate-y-1/2 text-muted-foreground pointer-events-none"
            aria-hidden
          />
          <input
            ref={inputRef}
            type="search"
            placeholder="Search accounts, proposals, sources…"
            className="w-full h-8 pl-8 pr-12 rounded-md border border-input bg-muted/40 text-sm placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-ring/40 focus:bg-background"
            aria-label="Search"
          />
          <kbd
            className="absolute right-2 top-1/2 -translate-y-1/2 hidden sm:inline-flex items-center gap-0.5 text-[10px] font-mono text-muted-foreground bg-background border border-border rounded px-1.5 py-0.5 pointer-events-none"
            aria-hidden
          >
            ⌘K
          </kbd>
        </label>
      </div>

      <div className="ml-auto flex items-center gap-3 text-sm">
        <span className="hidden md:inline text-xs uppercase tracking-[0.14em] text-muted-foreground font-medium">
          demo workspace
        </span>
        <div className="flex items-center gap-2">
          <div className="h-7 w-7 rounded-full bg-emerald-100 text-emerald-900 flex items-center justify-center font-medium text-xs">
            DS
          </div>
          <span className="text-foreground font-medium hidden sm:inline">
            demo-steward
          </span>
        </div>
      </div>
    </header>
  );
}
