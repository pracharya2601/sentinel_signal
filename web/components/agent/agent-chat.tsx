"use client";

// "Ask SentinelSignal" — a centered glassmorphic chat over the governed record.
//
// A launcher (pill, or ⌘K) opens a frosted-glass chat card centered over a
// blurred backdrop. Questions go to /api/agent-chat → enrichment.AgentChat,
// which answers grounded across the WHOLE governed record: cited,
// freshness-aware, and an honest refusal when the record doesn't cover it.
// Esc or a backdrop click closes it.

import { useEffect, useRef, useState } from "react";
import { Bot, Send, X, Sparkles, Quote, ShieldCheck, ShieldAlert, Command } from "lucide-react";
import type { AgentChatResponse, ChatTurn } from "@/lib/api";

type Msg = {
  role: "user" | "assistant";
  content: string;
  data?: AgentChatResponse;
};

const SUGGESTIONS = [
  "What do we know about Vercel?",
  "Which companies are stale?",
  "Who has the largest headcount?",
  "Are there any open conflicts?",
];

export function AgentChat() {
  const [open, setOpen] = useState(false);
  const [msgs, setMsgs] = useState<Msg[]>([]);
  const [input, setInput] = useState("");
  const [loading, setLoading] = useState(false);
  const scrollRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  // Keyboard: ⌘K / Ctrl+K toggles, Esc closes.
  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setOpen((v) => !v);
      } else if (e.key === "Escape") {
        setOpen(false);
      }
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  useEffect(() => {
    if (open) setTimeout(() => inputRef.current?.focus(), 50);
  }, [open]);

  useEffect(() => {
    scrollRef.current?.scrollTo({ top: scrollRef.current.scrollHeight, behavior: "smooth" });
  }, [msgs, loading]);

  async function send(q: string) {
    const question = q.trim();
    if (!question || loading) return;
    const history: ChatTurn[] = msgs.map((m) => ({ role: m.role, content: m.content }));
    setInput("");
    setMsgs((m) => [...m, { role: "user", content: question }]);
    setLoading(true);
    try {
      const r = await fetch("/api/agent-chat", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ question, history }),
      });
      const data = (await r.json()) as AgentChatResponse & { error?: string };
      setMsgs((m) => [
        ...m,
        { role: "assistant", content: data.answer || data.error || "(no answer)", data: data.error ? undefined : data },
      ]);
    } catch {
      setMsgs((m) => [...m, { role: "assistant", content: "Couldn't reach the agent. Is the backend running?" }]);
    } finally {
      setLoading(false);
    }
  }

  function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    void send(input);
  }

  return (
    <>
      {/* Launcher */}
      {!open && (
        <button
          onClick={() => setOpen(true)}
          className="fixed bottom-5 right-5 z-40 inline-flex items-center gap-2 rounded-full bg-foreground text-background pl-3 pr-3.5 py-2.5 text-sm font-medium shadow-lg hover:opacity-90 transition-opacity"
          aria-label="Ask SentinelSignal"
        >
          <Bot className="size-4" />
          Ask SentinelSignal
          <kbd className="ml-0.5 hidden sm:inline-flex items-center gap-0.5 rounded bg-background/20 px-1.5 py-0.5 text-[10px] font-medium">
            <Command className="size-2.5" />K
          </kbd>
        </button>
      )}

      {/* Centered glass modal */}
      {open && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-foreground/20 backdrop-blur-sm animate-in fade-in duration-150"
          onClick={() => setOpen(false)}
        >
          <div
            className="relative flex h-[70vh] max-h-[660px] w-full max-w-2xl flex-col overflow-hidden rounded-2xl border border-white/40 bg-card/75 shadow-2xl ring-1 ring-black/5 backdrop-blur-2xl"
            onClick={(e) => e.stopPropagation()}
          >
            {/* soft gradient sheen for the glass */}
            <div className="pointer-events-none absolute inset-0 bg-gradient-to-br from-white/40 via-transparent to-emerald-50/30" />

            {/* Header */}
            <header className="relative flex items-center gap-2.5 border-b border-border/50 px-5 py-3.5">
              <span className="flex size-8 items-center justify-center rounded-lg bg-foreground text-background shadow-sm">
                <Bot className="size-4" />
              </span>
              <div className="min-w-0 flex-1">
                <div className="text-sm font-semibold leading-tight">Ask SentinelSignal</div>
                <div className="text-[11px] text-muted-foreground leading-tight">
                  Grounded in the governed record — cited, or it refuses to guess.
                </div>
              </div>
              <button
                onClick={() => setOpen(false)}
                className="text-muted-foreground hover:text-foreground rounded-md p-1 hover:bg-muted/50"
                aria-label="Close"
              >
                <X className="size-4" />
              </button>
            </header>

            {/* Messages */}
            <div ref={scrollRef} className="relative flex-1 overflow-y-auto px-5 py-5 flex flex-col gap-4">
              {msgs.length === 0 ? (
                <div className="flex flex-1 flex-col items-center justify-center text-center gap-4 px-4">
                  <span className="flex size-12 items-center justify-center rounded-2xl bg-foreground/5 text-foreground ring-1 ring-border/50">
                    <Bot className="size-6" />
                  </span>
                  <div>
                    <h2 className="text-base font-semibold">Ask the governed record</h2>
                    <p className="mt-1 text-xs text-muted-foreground max-w-sm leading-relaxed">
                      Answers come only from verified, steward-approved facts across every
                      account under management — cited and sourced. If it&apos;s not in the
                      record, I say so instead of guessing.
                    </p>
                  </div>
                  <div className="flex flex-wrap items-center justify-center gap-2 max-w-md">
                    {SUGGESTIONS.map((s) => (
                      <button
                        key={s}
                        onClick={() => void send(s)}
                        className="inline-flex items-center gap-1.5 rounded-full border border-border/60 bg-background/60 px-3 py-1.5 text-xs text-foreground hover:bg-background transition-colors"
                      >
                        <Sparkles className="size-3 text-emerald-600" />
                        {s}
                      </button>
                    ))}
                  </div>
                </div>
              ) : (
                msgs.map((m, i) =>
                  m.role === "user" ? (
                    <div key={i} className="self-end max-w-[80%] rounded-2xl rounded-br-md bg-foreground text-background px-3.5 py-2 text-sm shadow-sm">
                      {m.content}
                    </div>
                  ) : (
                    <AssistantBubble key={i} content={m.content} data={m.data} />
                  ),
                )
              )}

              {loading && (
                <div className="self-start inline-flex items-center gap-2 rounded-2xl bg-background/60 px-3.5 py-2 text-xs text-muted-foreground ring-1 ring-border/40">
                  <span className="size-1.5 rounded-full bg-emerald-500 animate-pulse" />
                  recalling governed facts…
                </div>
              )}
            </div>

            {/* Input */}
            <form onSubmit={onSubmit} className="relative flex items-center gap-2 border-t border-border/50 p-3">
              <input
                ref={inputRef}
                value={input}
                onChange={(e) => setInput(e.target.value)}
                placeholder="Ask about any account…"
                className="flex-1 rounded-xl border border-border/60 bg-background/70 px-4 py-2.5 text-sm outline-none focus:ring-2 focus:ring-ring/40 backdrop-blur-sm"
              />
              <button
                type="submit"
                disabled={!input.trim() || loading}
                className="inline-flex size-10 items-center justify-center rounded-xl bg-foreground text-background disabled:opacity-40 hover:opacity-90 shadow-sm"
                aria-label="Send"
              >
                <Send className="size-4" />
              </button>
            </form>
          </div>
        </div>
      )}
    </>
  );
}

function AssistantBubble({ content, data }: { content: string; data?: AgentChatResponse }) {
  const refused = data?.refused;
  return (
    <div className="self-start max-w-[88%] flex flex-col gap-2">
      <div
        className={`rounded-2xl rounded-bl-md px-3.5 py-2.5 text-sm border shadow-sm ${
          refused
            ? "bg-amber-50/80 border-amber-200 text-amber-900"
            : "bg-background/70 border-border/60 text-foreground"
        }`}
      >
        <div className="flex items-center gap-1.5 mb-1.5">
          {refused ? (
            <ShieldAlert className="size-3.5 text-amber-600" />
          ) : (
            <ShieldCheck className="size-3.5 text-emerald-600" />
          )}
          <span className="text-[10px] uppercase tracking-wide font-semibold text-muted-foreground">
            {refused ? "Not in the record" : "Grounded"}
          </span>
        </div>
        <p className="leading-relaxed whitespace-pre-wrap">{content}</p>
        {data?.caveats && (
          <p className="mt-2 text-[11px] text-amber-700 italic">⚠ {data.caveats}</p>
        )}
      </div>

      {data && data.citations.length > 0 && (
        <div className="flex flex-wrap gap-1 pl-1">
          {data.citations.map((c, j) => (
            <span
              key={j}
              className="inline-flex items-center gap-1 rounded-full border border-border/60 bg-card/60 px-2 py-0.5 text-[10px] text-muted-foreground"
              title={`${c.name} · ${c.fact.field}`}
            >
              <Quote className="size-2.5" />
              {c.name} · {c.fact.field}
            </span>
          ))}
        </div>
      )}

      {data && (data.citations.length > 0 || data.accounts_used.length > 0) && (
        <div className="pl-1 text-[10px] text-muted-foreground/70">
          {data.facts_considered} facts considered · {data.provider} memory
        </div>
      )}
    </div>
  );
}
