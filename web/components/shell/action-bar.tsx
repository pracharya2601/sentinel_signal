"use client";

// ActionBar — sticky bottom commit bar, only on detail pages.
//
// Two actions max: primary (Approve / Submit) and secondary (Reject).
// Wires j/k/a/r keyboard shortcuts via useKeyboard. The bar sticks to
// the viewport bottom inside <main>, not <body>, so it scrolls with
// short pages on tablets but pins on desktop.

import { useMemo, type ReactNode } from "react";
import { ChevronLeft, ChevronRight } from "lucide-react";
import { cn } from "@/lib/utils";
import { useKeyboard } from "@/components/hooks/use-keyboard";

type ActionSpec = {
  label: string;
  onClick: () => void;
  kbd?: string;
  loading?: boolean;
  disabled?: boolean;
  variant?: "approve" | "reject" | "default";
};

type Props = {
  left?: ReactNode;
  primary: ActionSpec;
  secondary?: ActionSpec;
  navigate?: {
    prev?: () => void;
    next?: () => void;
  };
};

export function ActionBar({ left, primary, secondary, navigate }: Props) {
  const keyMap = useMemo(
    () => ({
      a: () => {
        if (!primary.disabled && !primary.loading) primary.onClick();
      },
      r: secondary
        ? () => {
            if (!secondary.disabled && !secondary.loading) secondary.onClick();
          }
        : undefined,
      j: navigate?.next,
      k: navigate?.prev,
    }),
    [primary, secondary, navigate],
  );

  useKeyboard(keyMap);

  return (
    <div
      className="shrink-0 border-t border-border bg-background/95 backdrop-blur px-5 flex items-center justify-between gap-3"
      style={{ height: "var(--actionbar-h)" }}
    >
      <div className="text-xs text-muted-foreground flex items-center gap-3 min-w-0">
        {left}
      </div>
      <div className="flex items-center gap-2">
        {navigate?.prev && (
          <button
            type="button"
            onClick={navigate.prev}
            className="inline-flex items-center gap-1 h-8 px-2.5 rounded-md text-xs text-foreground hover:bg-muted transition-colors"
            title="Previous (K)"
          >
            <ChevronLeft className="size-3.5" />
            Prev
            <Kbd>K</Kbd>
          </button>
        )}
        {navigate?.next && (
          <button
            type="button"
            onClick={navigate.next}
            className="inline-flex items-center gap-1 h-8 px-2.5 rounded-md text-xs text-foreground hover:bg-muted transition-colors"
            title="Next (J)"
          >
            Next
            <ChevronRight className="size-3.5" />
            <Kbd>J</Kbd>
          </button>
        )}

        {secondary && (
          <ActionButton spec={secondary} role="secondary" />
        )}
        <ActionButton spec={primary} role="primary" />
      </div>
    </div>
  );
}

function ActionButton({
  spec,
  role,
}: {
  spec: ActionSpec;
  role: "primary" | "secondary";
}) {
  const variant = spec.variant ?? (role === "primary" ? "default" : "default");

  const base =
    "inline-flex items-center gap-1.5 h-8 px-3.5 rounded-md text-sm font-medium transition-colors disabled:opacity-50 disabled:cursor-not-allowed";
  const tone =
    variant === "approve"
      ? "bg-emerald-600 text-white hover:bg-emerald-700"
      : variant === "reject"
        ? "bg-destructive/10 text-destructive hover:bg-destructive/20"
        : role === "primary"
          ? "bg-primary text-primary-foreground hover:bg-primary/90"
          : "bg-background border border-border text-foreground hover:bg-muted";

  return (
    <button
      type="button"
      onClick={spec.onClick}
      disabled={spec.loading || spec.disabled}
      className={cn(base, tone)}
      title={spec.kbd ? `${spec.label} (${spec.kbd.toUpperCase()})` : spec.label}
    >
      {spec.loading ? "Working…" : spec.label}
      {spec.kbd && !spec.loading && <Kbd>{spec.kbd.toUpperCase()}</Kbd>}
    </button>
  );
}

function Kbd({ children }: { children: ReactNode }) {
  return (
    <kbd className="ml-1 inline-flex items-center text-[10px] font-mono bg-background/30 border border-current/20 rounded px-1 py-0 leading-none opacity-80">
      {children}
    </kbd>
  );
}
