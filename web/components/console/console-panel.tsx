"use client";

// Queue console — a queue-level steward chat on the right of the queue page.
//
// The agent triages the whole pending queue and STAGES bulk approve/reject
// actions; the human confirms with one click (the confirm card). The agent
// never commits on its own — see steward/console.go. This component owns no
// business logic: it calls server actions and renders what the server returns.

import { useEffect, useRef, useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import {
  MessageSquare,
  Check,
  AlertTriangle,
  ChevronRight,
  PanelRightClose,
  PanelRightOpen,
} from "lucide-react";
import {
  sendConsoleMessage,
  confirmConsoleAction,
  cancelConsoleAction,
} from "@/lib/actions";
import type { ConsoleSessionRecord, ChatMessage, PendingItem } from "@/lib/api";
import { confidenceClasses, formatConfidence } from "@/lib/format";
import { cn } from "@/lib/utils";

export function ConsolePanel({
  initial,
  className,
}: {
  initial: ConsoleSessionRecord;
  className?: string;
}) {
  const router = useRouter();
  const [session, setSession] = useState<ConsoleSessionRecord>(initial);
  const [draft, setDraft] = useState("");
  const [open, setOpen] = useState(true);
  const [isPending, startTransition] = useTransition();
  const [isConfirming, startConfirm] = useTransition();
  const endRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    const stored = localStorage.getItem("console:open");
    // eslint-disable-next-line react-hooks/set-state-in-effect
    if (stored === "0") setOpen(false);
  }, []);
  useEffect(() => {
    localStorage.setItem("console:open", open ? "1" : "0");
  }, [open]);

  useEffect(() => {
    endRef.current?.scrollIntoView({ behavior: "smooth" });
  }, [session.messages.length, session.pending_action]);

  const pending = session.pending_action;
  const visible = session.messages.filter(
    (m) => m.role === "user" || (m.role === "assistant" && m.content),
  );
  const busy = isPending || isConfirming;

  function send() {
    const text = draft.trim();
    if (!text || busy) return;
    setDraft("");
    setSession((prev) => ({
      ...prev,
      messages: [
        ...prev.messages,
        {
          id: `optimistic-${Date.now()}`,
          role: "user",
          content: text,
          created_at: new Date().toISOString(),
        } as ChatMessage,
      ],
    }));
    startTransition(async () => {
      const res = await sendConsoleMessage(session.id, text);
      setSession(res);
    });
  }

  function confirm() {
    if (busy) return;
    startConfirm(async () => {
      const res = await confirmConsoleAction(session.id);
      setSession(res);
      // Queue contents changed — re-render the server component table.
      router.refresh();
    });
  }

  function cancel() {
    if (busy) return;
    startTransition(async () => {
      const res = await cancelConsoleAction(session.id);
      setSession(res);
    });
  }

  if (!open) {
    return (
      <aside
        className={cn(
          "shrink-0 w-9 h-full border-l border-border bg-card flex flex-col items-center py-2 gap-3",
          className,
        )}
      >
        <button
          type="button"
          onClick={() => setOpen(true)}
          className="inline-flex items-center justify-center h-7 w-7 rounded-md hover:bg-muted text-muted-foreground hover:text-foreground transition-colors"
          aria-label="Open queue console"
          title="Open queue console"
        >
          <PanelRightOpen className="size-4" />
        </button>
        <span className="rotate-180 [writing-mode:vertical-rl] text-[10px] uppercase tracking-[0.14em] text-muted-foreground">
          Queue console
        </span>
      </aside>
    );
  }

  return (
    <aside
      className={cn(
        "shrink-0 w-[360px] h-full flex flex-col border-l border-border bg-card overflow-hidden",
        className,
      )}
    >
      <header className="px-3 h-10 flex items-center justify-between border-b border-border shrink-0">
        <div className="flex items-center gap-2">
          <span className="h-2 w-2 rounded-full bg-emerald-500 animate-pulse" />
          <span className="text-sm font-medium text-foreground">Queue console</span>
        </div>
        <button
          type="button"
          onClick={() => setOpen(false)}
          className="inline-flex items-center justify-center h-7 w-7 rounded-md hover:bg-muted text-muted-foreground hover:text-foreground transition-colors"
          aria-label="Collapse"
          title="Collapse"
        >
          <PanelRightClose className="size-4" />
        </button>
      </header>

      <div className="flex-1 min-h-0 overflow-y-auto px-3 py-3 space-y-3 bg-muted/20">
        {visible.map((m) => (
          <Bubble key={m.id} message={m} />
        ))}
        {isPending && <Typing />}
        {pending && (
          <ConfirmCard
            items={pending.items ?? []}
            action={pending.action}
            reason={pending.reason}
            onConfirm={confirm}
            onCancel={cancel}
            confirming={isConfirming}
            disabled={busy}
          />
        )}
        <div ref={endRef} />
      </div>

      <footer className="border-t border-border p-2.5 shrink-0">
        <div className="flex gap-2">
          <textarea
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.shiftKey) {
                e.preventDefault();
                send();
              }
            }}
            placeholder="e.g. approve the high-confidence ones, skip conflicts"
            rows={2}
            disabled={busy}
            className="flex-1 resize-none rounded-md border border-input bg-background px-2.5 py-2 text-sm outline-none focus:ring-2 focus:ring-emerald-500/30 focus:border-emerald-400 disabled:opacity-50"
          />
          <button
            onClick={send}
            disabled={busy || draft.trim() === ""}
            className="rounded-md bg-emerald-600 px-3 text-white text-sm font-medium hover:bg-emerald-700 disabled:opacity-50 disabled:cursor-not-allowed transition-colors"
          >
            Send
          </button>
        </div>
      </footer>
    </aside>
  );
}

function Bubble({ message }: { message: ChatMessage }) {
  const isUser = message.role === "user";
  return (
    <div className={`flex ${isUser ? "justify-end" : "justify-start"}`}>
      <div
        className={`max-w-[90%] rounded-lg px-3 py-2 text-sm whitespace-pre-wrap break-words ${
          isUser
            ? "bg-emerald-600 text-white"
            : "bg-background border border-border text-foreground"
        }`}
      >
        {message.content}
      </div>
    </div>
  );
}

function ConfirmCard({
  items,
  action,
  reason,
  onConfirm,
  onCancel,
  confirming,
  disabled,
}: {
  items: PendingItem[];
  action: string;
  reason?: string;
  onConfirm: () => void;
  onCancel: () => void;
  confirming: boolean;
  disabled: boolean;
}) {
  const isApprove = action === "approve";
  return (
    <div className="rounded-lg border border-emerald-300 bg-emerald-50/70 p-3 animate-in fade-in slide-in-from-bottom-1 duration-300">
      <div className="flex items-center gap-1.5 text-xs font-medium text-emerald-900 mb-2">
        <MessageSquare className="size-3.5" />
        Confirm bulk {isApprove ? "approval" : "rejection"} · {items.length}
      </div>
      <ul className="flex flex-col gap-1 mb-2.5">
        {items.map((it) => (
          <li
            key={it.proposal_id}
            className="flex items-center gap-2 text-sm bg-background/70 rounded-md px-2 py-1"
          >
            <Check className="size-3.5 text-emerald-600 shrink-0" />
            <span className="font-medium text-foreground truncate">
              {it.company_name || it.target_domain}
            </span>
            <span
              className={`ml-auto inline-flex items-center px-1.5 py-0.5 rounded-full text-[11px] font-medium border ${confidenceClasses(
                it.confidence,
              )}`}
            >
              {formatConfidence(it.confidence)}
            </span>
            {it.has_conflict && (
              <AlertTriangle className="size-3.5 text-red-500 shrink-0" />
            )}
          </li>
        ))}
      </ul>
      {reason && (
        <div className="text-[11px] text-muted-foreground mb-2.5 italic">
          {reason}
        </div>
      )}
      <div className="flex items-center gap-2">
        <button
          onClick={onConfirm}
          disabled={disabled}
          className="inline-flex items-center gap-1 rounded-md bg-emerald-600 px-3 py-1.5 text-white text-xs font-medium hover:bg-emerald-700 disabled:opacity-50 transition-colors"
        >
          {confirming ? "Working…" : `Confirm ${items.length} ${isApprove ? "approval" : "rejection"}${items.length === 1 ? "" : "s"}`}
          {!confirming && <ChevronRight className="size-3.5" />}
        </button>
        <button
          onClick={onCancel}
          disabled={disabled}
          className="rounded-md border border-border px-3 py-1.5 text-xs text-muted-foreground hover:text-foreground hover:bg-muted disabled:opacity-50 transition-colors"
        >
          Cancel
        </button>
      </div>
    </div>
  );
}

function Typing() {
  return (
    <div className="flex justify-start">
      <div className="rounded-lg bg-background border border-border px-3 py-2 text-sm text-muted-foreground">
        <span className="inline-flex gap-1">
          <span className="h-1.5 w-1.5 rounded-full bg-muted-foreground/60 animate-bounce" style={{ animationDelay: "0ms" }} />
          <span className="h-1.5 w-1.5 rounded-full bg-muted-foreground/60 animate-bounce" style={{ animationDelay: "150ms" }} />
          <span className="h-1.5 w-1.5 rounded-full bg-muted-foreground/60 animate-bounce" style={{ animationDelay: "300ms" }} />
        </span>
      </div>
    </div>
  );
}
