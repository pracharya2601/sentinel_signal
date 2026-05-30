"use client";

// Agent context console — the interactive "Data for Agents" demo.
//
// Pick a company, ask a question. The answer comes back grounded ONLY in that
// company's governed facts, with the exact facts it cited, freshness warnings,
// and a clean refusal when the record can't answer (or doesn't exist). This is
// the surface that makes "governed memory for agents" tangible to a judge.

import { useState } from "react";
import { askGrounded } from "@/lib/actions";
import type { AskResponse, AccountSummary } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { formatFieldValue, providerLabel, formatRelativeTime } from "@/lib/format";
import {
  Sparkles,
  ShieldCheck,
  ShieldAlert,
  Quote,
  Database,
  Clock,
  Loader2,
  CornerDownLeft,
} from "lucide-react";

const SAMPLE_QUESTIONS = [
  "What does this company do?",
  "Who are the key people I should know?",
  "How big is this company and where are they based?",
  "What's their latest funding situation?",
];

export function AskConsole({ accounts }: { accounts: AccountSummary[] }) {
  const [domain, setDomain] = useState(accounts[0]?.domain ?? "");
  const [question, setQuestion] = useState("");
  const [loading, setLoading] = useState(false);
  const [result, setResult] = useState<AskResponse | null>(null);
  const [error, setError] = useState<string | null>(null);

  const selected = accounts.find((a) => a.domain === domain);

  async function run(q: string) {
    const ask = q.trim();
    if (!ask || !domain || loading) return;
    setLoading(true);
    setError(null);
    setResult(null);
    try {
      const res = await askGrounded(domain, ask);
      setResult(res);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Something went wrong.");
    } finally {
      setLoading(false);
    }
  }

  return (
    <div className="flex flex-col gap-4">
      {/* Query bar */}
      <div className="rounded-lg border border-border bg-card p-4 flex flex-col gap-3">
        <div className="flex flex-col sm:flex-row gap-2">
          <label className="flex flex-col gap-1 sm:w-64">
            <span className="text-[10px] uppercase tracking-wider text-muted-foreground font-medium">
              Governed record
            </span>
            <select
              value={domain}
              onChange={(e) => {
                setDomain(e.target.value);
                setResult(null);
              }}
              className="h-9 rounded-md border border-border bg-background px-2 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring/40"
            >
              {accounts.map((a) => (
                <option key={a.id} value={a.domain}>
                  {a.name} · {a.domain}
                </option>
              ))}
            </select>
          </label>

          <label className="flex flex-col gap-1 flex-1">
            <span className="text-[10px] uppercase tracking-wider text-muted-foreground font-medium">
              Question
            </span>
            <div className="flex gap-2">
              <input
                value={question}
                onChange={(e) => setQuestion(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") run(question);
                }}
                placeholder={`Ask anything about ${selected?.name ?? "this company"}…`}
                className="h-9 flex-1 rounded-md border border-border bg-background px-3 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring/40"
              />
              <Button onClick={() => run(question)} disabled={loading || !question.trim()}>
                {loading ? (
                  <Loader2 className="size-4 animate-spin" />
                ) : (
                  <Sparkles className="size-4" />
                )}
                Ask
              </Button>
            </div>
          </label>
        </div>

        {/* Sample questions */}
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-[10px] uppercase tracking-wider text-muted-foreground font-medium mr-1">
            Try
          </span>
          {SAMPLE_QUESTIONS.map((q) => (
            <button
              key={q}
              type="button"
              onClick={() => {
                setQuestion(q);
                run(q);
              }}
              disabled={loading}
              className="rounded-full border border-border bg-muted/40 px-2.5 py-1 text-[11px] text-foreground hover:bg-muted transition-colors disabled:opacity-50"
            >
              {q}
            </button>
          ))}
        </div>
      </div>

      {error && (
        <div className="rounded-lg border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-800">
          {error}
        </div>
      )}

      {result && <AnswerCard result={result} />}

      {!result && !error && !loading && (
        <div className="rounded-lg border border-dashed border-border px-4 py-10 text-center text-sm text-muted-foreground">
          Ask a question to see a grounded answer — sourced from the golden
          record, never the open web.
        </div>
      )}
    </div>
  );
}

function AnswerCard({ result }: { result: AskResponse }) {
  return (
    <div className="rounded-lg border border-border bg-card overflow-hidden">
      {/* Verdict strip */}
      <div
        className={`flex items-center gap-2 px-4 py-2 border-b text-xs font-medium ${
          result.refused
            ? "bg-amber-50 border-amber-200 text-amber-800"
            : "bg-emerald-50 border-emerald-200 text-emerald-800"
        }`}
      >
        {result.refused ? (
          <>
            <ShieldAlert className="size-4" />
            Refused to guess — answered only from what's governed
          </>
        ) : (
          <>
            <ShieldCheck className="size-4" />
            Grounded answer — every claim traces to a governed fact
          </>
        )}
        <span className="ml-auto inline-flex items-center gap-1 font-mono text-[10px] uppercase tracking-wider text-muted-foreground">
          <Database className="size-3" />
          {result.provider} memory · {result.facts_considered} facts
        </span>
      </div>

      {/* Answer */}
      <div className="px-4 py-4">
        <p className="text-sm text-foreground leading-relaxed whitespace-pre-wrap">
          {result.answer}
        </p>

        {result.stale_warning && (
          <div className="mt-3 inline-flex items-center gap-1.5 rounded-md border border-amber-200 bg-amber-50 px-2 py-1 text-[11px] text-amber-800">
            <Clock className="size-3" />
            Grounding record is past its re-verification window (verified{" "}
            {result.verified_at ? formatRelativeTime(result.verified_at) : "a while ago"}).
          </div>
        )}

        {result.caveats && (
          <p className="mt-3 text-[11px] text-muted-foreground italic border-l-2 border-border pl-2">
            Model caveat: {result.caveats}
          </p>
        )}
      </div>

      {/* Citations */}
      {result.citations.length > 0 && (
        <div className="border-t border-border bg-muted/20 px-4 py-3">
          <h4 className="text-[10px] uppercase tracking-[0.14em] text-muted-foreground font-medium mb-2 flex items-center gap-1">
            <Quote className="size-3" />
            Facts cited ({result.citations.length})
          </h4>
          <ul className="flex flex-col gap-2">
            {result.citations.map((c) => (
              <li key={c.field} className="flex flex-col gap-1 border-l-2 border-emerald-300 pl-2.5">
                <div className="flex items-baseline gap-2">
                  <span className="text-[10px] uppercase tracking-wider text-muted-foreground font-mono">
                    {c.field}
                  </span>
                  {c.confidence > 0 && (
                    <span className="text-[10px] font-mono tabular-nums text-muted-foreground">
                      conf {c.confidence.toFixed(2)}
                    </span>
                  )}
                </div>
                <div className="text-xs text-foreground break-words">
                  {formatFieldValue(c.value as unknown)}
                </div>
                {c.sources && c.sources.length > 0 && (
                  <div className="flex flex-wrap gap-1 mt-0.5">
                    {c.sources.map((s, i) => (
                      <span
                        key={i}
                        className="inline-flex items-center gap-1 rounded border border-border bg-card px-1.5 py-0.5 text-[10px] text-muted-foreground"
                        title={s.url}
                      >
                        <Database className="size-2.5" />
                        {providerLabel(s.provider)}
                      </span>
                    ))}
                  </div>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}

      {/* Footer hint */}
      <div className="border-t border-border px-4 py-2 text-[10px] text-muted-foreground flex items-center gap-1.5">
        <CornerDownLeft className="size-3" />
        This is the response shape an agent consumes from{" "}
        <code className="font-mono bg-muted px-1 rounded">POST /ask</code> —
        grounded, cited, and honest about what it doesn&apos;t know.
      </div>
    </div>
  );
}
