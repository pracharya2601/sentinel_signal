"use client";

// RightPanel — collapsible right-edge column for page-scoped assist.
//
// Used for the steward chat on the proposal detail page. State is
// persisted per-kind in localStorage so closing it once stays closed.
// We never unmount the children on close — that preserves chat scroll
// position and avoids re-fetching session state.

import {
  useEffect,
  useState,
  type ReactNode,
} from "react";
import {
  MessageSquare,
  PanelRightClose,
  PanelRightOpen,
} from "lucide-react";
import { cn } from "@/lib/utils";

type Kind = "chat" | "help" | "history";

const ICONS: Record<Kind, typeof MessageSquare> = {
  chat: MessageSquare,
  help: MessageSquare,
  history: MessageSquare,
};

const LABELS: Record<Kind, string> = {
  chat: "Steward agent",
  help: "Help",
  history: "History",
};

export function RightPanel({
  kind,
  defaultOpen = true,
  children,
  className,
}: {
  kind: Kind;
  defaultOpen?: boolean;
  children: ReactNode;
  className?: string;
}) {
  const [open, setOpen] = useState(defaultOpen);

  // Hydrate from localStorage post-mount to avoid SSR/CSR mismatch.
  // The set-state-in-effect lint is the documented React 19 pattern
  // for browser-only stored UI preferences at hydration.
  useEffect(() => {
    const stored = localStorage.getItem(`rp:${kind}`);
    // eslint-disable-next-line react-hooks/set-state-in-effect
    if (stored === "0") setOpen(false);
    if (stored === "1") setOpen(true);
  }, [kind]);

  useEffect(() => {
    localStorage.setItem(`rp:${kind}`, open ? "1" : "0");
  }, [open, kind]);

  // Esc closes the panel.
  useEffect(() => {
    function onKeyDown(e: KeyboardEvent) {
      if (e.key === "Escape" && open) {
        const t = e.target;
        const isTyping =
          t instanceof HTMLElement &&
          (t.tagName === "INPUT" ||
            t.tagName === "TEXTAREA" ||
            t.isContentEditable);
        if (isTyping) return;
        setOpen(false);
      }
    }
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [open]);

  const Icon = ICONS[kind];
  const label = LABELS[kind];

  return (
    <aside
      className={cn(
        "shrink-0 border-l border-border bg-card/30 flex flex-col transition-[width] duration-150",
        className,
      )}
      style={{ width: open ? "var(--rightpane-w)" : "2.25rem" }}
      aria-label={label}
    >
      <div className="h-9 px-2 flex items-center justify-between border-b border-border shrink-0">
        {open ? (
          <>
            <div className="flex items-center gap-1.5 text-xs font-medium text-foreground pl-1">
              <Icon className="size-3.5" aria-hidden />
              <span>{label}</span>
            </div>
            <button
              type="button"
              onClick={() => setOpen(false)}
              className="inline-flex items-center justify-center h-7 w-7 rounded-md hover:bg-muted text-muted-foreground hover:text-foreground transition-colors"
              aria-label={`Close ${label}`}
              title="Close (Esc)"
            >
              <PanelRightClose className="size-4" />
            </button>
          </>
        ) : (
          <button
            type="button"
            onClick={() => setOpen(true)}
            className="inline-flex items-center justify-center h-7 w-7 rounded-md hover:bg-muted text-muted-foreground hover:text-foreground transition-colors mx-auto"
            aria-label={`Open ${label}`}
            title={`Open ${label}`}
          >
            <PanelRightOpen className="size-4" />
          </button>
        )}
      </div>

      {/* Keep mounted always — only hide visually when collapsed.
          Preserves chat scroll position and session state. */}
      <div
        className={cn(
          "flex-1 min-h-0 overflow-hidden",
          !open && "hidden",
        )}
      >
        {children}
      </div>

      {!open && (
        <div className="flex-1 flex items-start justify-center pt-3">
          <button
            type="button"
            onClick={() => setOpen(true)}
            className="rotate-180 [writing-mode:vertical-rl] text-[10px] uppercase tracking-[0.14em] text-muted-foreground hover:text-foreground"
            aria-label={`Open ${label}`}
          >
            {label}
          </button>
        </div>
      )}
    </aside>
  );
}
