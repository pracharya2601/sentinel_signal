"use client";

// The steward chat panel — right-side column of the proposal detail page.
//
// This component owns no business logic. It calls the sendChatMessage
// server action and renders whatever the server returns. The agent is
// authoritative for state changes (staged_decisions, applied status,
// etc.) — we just display what comes back.

import { useState, useTransition, useRef, useEffect } from "react";
import { useRouter } from "next/navigation";
import { sendChatMessage } from "@/lib/actions";
import type { SessionResponse, ChatMessage, Decisions } from "@/lib/api";

export function StewardChat({
  initial,
}: {
  initial: SessionResponse;
}) {
  const router = useRouter();
  const [session, setSession] = useState<SessionResponse>(initial);
  const [draft, setDraft] = useState("");
  const [isPending, startTransition] = useTransition();
  const messagesEndRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    messagesEndRef.current?.scrollIntoView({ behavior: "smooth" });
  }, [session.session.messages.length]);

  const sessionFinished = session.session.status !== "active";
  const visibleMessages = session.session.messages.filter(
    (m) => m.role === "user" || (m.role === "assistant" && m.content),
  );

  function handleSend() {
    const text = draft.trim();
    if (!text || isPending) return;
    setDraft("");
    // Optimistic: append user message immediately so UI feels alive.
    setSession((prev) => ({
      ...prev,
      session: {
        ...prev.session,
        messages: [
          ...prev.session.messages,
          {
            id: `optimistic-${Date.now()}`,
            role: "user",
            content: text,
            created_at: new Date().toISOString(),
          } as ChatMessage,
        ],
      },
    }));
    startTransition(async () => {
      const res = await sendChatMessage(session.session.id, text);
      setSession(res);
      // If the agent applied or the session is terminal, refresh the
      // outer page so the diff column reflects the new proposal status.
      if (res.session.status !== "active") {
        router.refresh();
      }
    });
  }

  return (
    <div className="flex flex-col h-full min-h-0 overflow-hidden">
      <header className="px-4 py-2 border-b border-border flex items-center justify-between shrink-0">
        <div className="flex items-center gap-2">
          <span className="h-2 w-2 rounded-full bg-emerald-500 animate-pulse" />
          <span className="text-xs font-medium text-foreground">
            Steward agent
          </span>
        </div>
        <SessionBadge status={session.session.status} />
      </header>

      <DecisionsBar decisions={session.session.staged_decisions} />

      <div className="flex-1 min-h-0 overflow-y-auto px-3 py-3 space-y-3 bg-muted/20">
        {visibleMessages.map((m) => (
          <MessageBubble key={m.id} message={m} />
        ))}
        {isPending && <TypingIndicator />}
        <div ref={messagesEndRef} />
      </div>

      <footer className="border-t border-border p-2 bg-card shrink-0">
        {sessionFinished ? (
          <div className="text-center text-xs text-muted-foreground py-2">
            Session {session.session.status}. The proposal has been processed.
          </div>
        ) : (
          <div className="flex gap-2">
            <textarea
              value={draft}
              onChange={(e) => setDraft(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !e.shiftKey) {
                  e.preventDefault();
                  handleSend();
                }
              }}
              placeholder="Tell the agent what to do…"
              rows={2}
              disabled={isPending}
              className="flex-1 resize-none rounded-md border border-border bg-background px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-ring/40 focus:border-ring disabled:opacity-50"
            />
            <button
              onClick={handleSend}
              disabled={isPending || draft.trim() === ""}
              className="rounded-md bg-foreground px-3 text-background text-sm font-medium hover:bg-foreground/85 disabled:opacity-40 disabled:cursor-not-allowed transition-colors"
            >
              Send
            </button>
          </div>
        )}
      </footer>
    </div>
  );
}

function MessageBubble({ message }: { message: ChatMessage }) {
  const isUser = message.role === "user";
  return (
    <div className={`flex ${isUser ? "justify-end" : "justify-start"}`}>
      <div
        className={`max-w-[90%] rounded-lg px-3 py-2 text-sm whitespace-pre-wrap break-words ${
          isUser
            ? "bg-foreground text-background"
            : "bg-card border border-border text-foreground"
        }`}
      >
        {message.content}
      </div>
    </div>
  );
}

function TypingIndicator() {
  return (
    <div className="flex justify-start">
      <div className="rounded-lg bg-card border border-border px-3 py-2 text-sm text-muted-foreground">
        <span className="inline-flex gap-1">
          <span className="h-1.5 w-1.5 rounded-full bg-muted-foreground/60 animate-bounce" style={{ animationDelay: "0ms" }} />
          <span className="h-1.5 w-1.5 rounded-full bg-muted-foreground/60 animate-bounce" style={{ animationDelay: "150ms" }} />
          <span className="h-1.5 w-1.5 rounded-full bg-muted-foreground/60 animate-bounce" style={{ animationDelay: "300ms" }} />
        </span>
      </div>
    </div>
  );
}

function SessionBadge({ status }: { status: string }) {
  const styles =
    status === "applied"
      ? "bg-emerald-50 text-emerald-700 border-emerald-200"
      : status === "abandoned"
      ? "bg-muted text-muted-foreground border-border"
      : "bg-blue-50 text-blue-700 border-blue-200";
  return (
    <span
      className={`text-[10px] uppercase tracking-wider px-2 py-0.5 rounded-full border font-medium ${styles}`}
    >
      {status}
    </span>
  );
}

function DecisionsBar({ decisions }: { decisions: Decisions }) {
  const accepted = decisions.accepted_fields?.length ?? 0;
  const rejected = decisions.rejected_fields?.length ?? 0;
  const contacts =
    (decisions.accepted_contacts?.length ?? 0) +
    (decisions.rejected_contacts?.length ?? 0);
  const conflicts = Object.keys(decisions.conflict_resolutions ?? {}).length;

  if (accepted + rejected + contacts + conflicts === 0) {
    return (
      <div className="px-3 py-2 text-[11px] text-muted-foreground border-b border-border bg-muted/30 shrink-0">
        No staged decisions yet. Tell the agent what to do.
      </div>
    );
  }
  return (
    <div className="px-3 py-2 text-[11px] border-b border-border bg-muted/30 flex flex-wrap gap-3 items-center shrink-0">
      {accepted > 0 && (
        <span className="inline-flex items-center gap-1 text-emerald-700">
          <span>✓</span>
          <span className="font-medium">{accepted}</span> accepted
        </span>
      )}
      {rejected > 0 && (
        <span className="inline-flex items-center gap-1 text-red-700">
          <span>✗</span>
          <span className="font-medium">{rejected}</span> rejected
        </span>
      )}
      {conflicts > 0 && (
        <span className="inline-flex items-center gap-1 text-amber-700">
          <span>⚖</span>
          <span className="font-medium">{conflicts}</span> resolved
        </span>
      )}
      {contacts > 0 && (
        <span className="inline-flex items-center gap-1 text-muted-foreground">
          <span>👤</span>
          <span className="font-medium">{contacts}</span> contacts
        </span>
      )}
    </div>
  );
}
