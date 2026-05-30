"use client";

// Live "Enrich a company" panel — the demo opener (HACKATHON-PITCH §10,
// 0:15–0:35). The steward types a domain; the agent runs the real Bright
// Data tool-use loop on the server. While the call is in flight we animate
// the anticipated pipeline so the run feels alive; when the response lands
// we swap in the REAL trace (actual tool calls, result summaries, and
// per-step durations) and reveal the proposal handle.
//
// One Encore round-trip (POST /enrich, via the enrichWithTrace server
// action). The trace it returns is genuine — not a scripted animation.

import { useEffect, useState, useTransition } from "react";
import Link from "next/link";
import {
  Search,
  Building2,
  Users,
  Banknote,
  Globe,
  Sparkles,
  Check,
  X,
  Loader2,
  Zap,
  ChevronRight,
  type LucideIcon,
} from "lucide-react";
import { enrichWithTrace } from "@/lib/actions";
import type { EnrichResponse, TraceStep } from "@/lib/api";
import { confidenceClasses, formatConfidence } from "@/lib/format";

// The anticipated pipeline shown while the agent runs. Order mirrors a
// typical run; the real trace replaces this once the response lands.
const PIPELINE: { tool: string; provider: string; label: string; icon: LucideIcon }[] = [
  { tool: "search_news", provider: "Bright Data · SERP API", label: "Searching recent news & funding", icon: Search },
  { tool: "get_linkedin_company", provider: "Bright Data · LinkedIn Company", label: "Fetching firmographics", icon: Building2 },
  { tool: "get_linkedin_person", provider: "Bright Data · LinkedIn People", label: "Enriching key people", icon: Users },
  { tool: "get_crunchbase", provider: "Bright Data · Crunchbase", label: "Pulling funding history", icon: Banknote },
  { tool: "scrape_company_site", provider: "Bright Data · Web Unlocker", label: "Reading the company homepage", icon: Globe },
  { tool: "synthesize", provider: "OpenAI · gpt-4o", label: "Synthesizing the proposal", icon: Sparkles },
];

function iconForTool(tool: string): LucideIcon {
  return PIPELINE.find((p) => p.tool === tool)?.icon ?? Zap;
}

function fmtDuration(ms: number): string {
  if (!ms) return "";
  if (ms < 1000) return `${ms}ms`;
  return `${(ms / 1000).toFixed(1)}s`;
}

type Phase = "idle" | "running" | "done" | "error";

export function EnrichPanel() {
  const [domain, setDomain] = useState("");
  const [phase, setPhase] = useState<Phase>("idle");
  const [revealed, setRevealed] = useState(0);
  const [result, setResult] = useState<EnrichResponse | null>(null);
  const [error, setError] = useState<string>("");
  const [activeDomain, setActiveDomain] = useState("");
  const [, startTransition] = useTransition();

  // Drive the anticipated-pipeline animation while the agent runs. We reveal
  // one step every ~1.5s and hold on the final step until the response lands,
  // so a slow run never "finishes" the animation prematurely. The first step
  // is revealed in submit() so this effect only owns the interval.
  useEffect(() => {
    if (phase !== "running") return;
    const timer = setInterval(() => {
      setRevealed((r) => (r < PIPELINE.length ? r + 1 : r));
    }, 1500);
    return () => clearInterval(timer);
  }, [phase]);

  function submit() {
    const clean = domain.trim().toLowerCase().replace(/^https?:\/\//, "").replace(/\/$/, "");
    if (!clean || phase === "running") return;
    setActiveDomain(clean);
    setRevealed(1);
    setResult(null);
    setError("");
    setPhase("running");
    startTransition(async () => {
      try {
        const res = await enrichWithTrace(clean);
        setResult(res);
        setPhase("done");
      } catch (e) {
        setError(e instanceof Error ? e.message : "Enrichment failed.");
        setPhase("error");
      }
    });
  }

  function reset() {
    setPhase("idle");
    setResult(null);
    setError("");
    setDomain("");
    setRevealed(0);
  }

  return (
    <div className="rounded-lg border border-border bg-card overflow-hidden">
      {/* Header / input row */}
      <div className="flex items-center gap-2 px-4 py-3 border-b border-border bg-muted/30">
        <Zap className="size-4 text-emerald-600 shrink-0" />
        <div className="min-w-0">
          <div className="text-sm font-medium text-foreground leading-tight">
            Enrich a company
          </div>
          <div className="text-[11px] text-muted-foreground">
            The agent gathers firmographics from Bright Data and stages a proposal for your review.
          </div>
        </div>
        <form
          className="ml-auto flex items-center gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
        >
          <input
            type="text"
            value={domain}
            onChange={(e) => setDomain(e.target.value)}
            placeholder="acme.com"
            disabled={phase === "running"}
            spellCheck={false}
            autoCapitalize="off"
            autoCorrect="off"
            className="h-8 w-44 rounded-md border border-input bg-background px-2.5 text-sm font-mono outline-none focus:ring-2 focus:ring-emerald-500/30 focus:border-emerald-400 disabled:opacity-60"
          />
          <button
            type="submit"
            disabled={phase === "running" || !domain.trim()}
            className="inline-flex items-center gap-1.5 h-8 px-3 rounded-md bg-emerald-600 text-white text-sm font-medium hover:bg-emerald-700 transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
          >
            {phase === "running" ? (
              <>
                <Loader2 className="size-3.5 animate-spin" />
                Enriching…
              </>
            ) : (
              <>
                Enrich
                <ChevronRight className="size-3.5" />
              </>
            )}
          </button>
        </form>
      </div>

      {/* Trace / result body — only when there's something to show */}
      {phase !== "idle" && (
        <div className="px-4 py-3">
          {phase === "error" ? (
            <div className="flex items-start gap-2 text-sm text-red-700">
              <X className="size-4 mt-0.5 shrink-0" />
              <div>
                <div className="font-medium">Enrichment failed</div>
                <div className="text-xs text-red-600/90 mt-0.5">{error}</div>
                <button
                  onClick={reset}
                  className="text-xs text-muted-foreground hover:text-foreground mt-2 underline underline-offset-2"
                >
                  Try again
                </button>
              </div>
            </div>
          ) : (
            <>
              <div className="flex items-center gap-2 mb-2.5">
                <span className="text-[11px] uppercase tracking-wider text-muted-foreground font-medium">
                  Agent trace
                </span>
                <span className="text-[11px] text-muted-foreground font-mono">
                  {activeDomain}
                </span>
              </div>

              <ol className="flex flex-col gap-1.5">
                {phase === "running" && <RunningTrace revealed={revealed} />}
                {phase === "done" && result && <RealTrace steps={result.trace} />}
              </ol>

              {phase === "done" && result && (
                <ResultCard result={result} onReset={reset} />
              )}
            </>
          )}
        </div>
      )}
    </div>
  );
}

// RunningTrace renders the anticipated pipeline mid-flight: revealed-1 steps
// are "done", the current one pulses "running", the rest stay hidden.
function RunningTrace({ revealed }: { revealed: number }) {
  return (
    <>
      {PIPELINE.slice(0, revealed).map((step, i) => {
        const isCurrent = i === revealed - 1;
        const Icon = step.icon;
        return (
          <li
            key={step.tool}
            className="flex items-center gap-2.5 text-sm animate-in fade-in slide-in-from-bottom-1 duration-300"
          >
            <span
              className={`flex items-center justify-center size-5 rounded-full shrink-0 ${
                isCurrent ? "bg-emerald-100 text-emerald-700" : "bg-emerald-600 text-white"
              }`}
            >
              {isCurrent ? (
                <Loader2 className="size-3 animate-spin" />
              ) : (
                <Check className="size-3" />
              )}
            </span>
            <Icon className="size-3.5 text-muted-foreground shrink-0" />
            <span className={isCurrent ? "text-foreground" : "text-muted-foreground"}>
              {step.label}
            </span>
            <span className="ml-auto text-[10px] uppercase tracking-wide text-muted-foreground/70 font-mono">
              {step.provider}
            </span>
          </li>
        );
      })}
    </>
  );
}

// RealTrace renders the actual executed steps returned by the agent.
function RealTrace({ steps }: { steps: TraceStep[] }) {
  if (!steps?.length) {
    return (
      <li className="text-sm text-muted-foreground">Run complete — no tool calls recorded.</li>
    );
  }
  return (
    <>
      {steps.map((s) => {
        const Icon = iconForTool(s.tool);
        const failed = s.status === "error";
        return (
          <li
            key={s.seq}
            className="flex items-center gap-2.5 text-sm animate-in fade-in duration-200"
          >
            <span
              className={`flex items-center justify-center size-5 rounded-full shrink-0 ${
                failed ? "bg-amber-100 text-amber-700" : "bg-emerald-600 text-white"
              }`}
            >
              {failed ? <X className="size-3" /> : <Check className="size-3" />}
            </span>
            <Icon className="size-3.5 text-muted-foreground shrink-0" />
            <span className="text-foreground truncate">
              <span className="font-mono text-xs text-muted-foreground">{s.tool}</span>
              {s.label ? <span className="text-muted-foreground"> · {s.label}</span> : null}
            </span>
            <span
              className={`ml-auto flex items-center gap-2 shrink-0 ${
                failed ? "text-amber-700" : "text-muted-foreground"
              }`}
            >
              <span className="text-xs">{s.summary}</span>
              {s.duration_ms > 0 && (
                <span className="text-[10px] font-mono text-muted-foreground/60 tabular-nums">
                  {fmtDuration(s.duration_ms)}
                </span>
              )}
            </span>
          </li>
        );
      })}
    </>
  );
}

// ResultCard is the terminal proposal handle + headline confidence.
function ResultCard({
  result,
  onReset,
}: {
  result: EnrichResponse;
  onReset: () => void;
}) {
  return (
    <div className="mt-3 flex items-center gap-3 rounded-md border border-emerald-200 bg-emerald-50/60 px-3 py-2.5 animate-in fade-in slide-in-from-bottom-1 duration-300">
      <div className="flex items-center justify-center size-7 rounded-full bg-emerald-600 text-white shrink-0">
        <Check className="size-4" />
      </div>
      <div className="min-w-0">
        <div className="text-sm font-medium text-foreground">Proposal staged</div>
        <div className="text-[11px] text-muted-foreground">
          {result.iterations} iteration{result.iterations === 1 ? "" : "s"} ·{" "}
          {fmtDuration(result.duration_ms)} · {result.trace?.length ?? 0} steps
        </div>
      </div>
      <div className="ml-auto flex items-center gap-2 shrink-0">
        <span
          className={`inline-flex items-center px-2 py-0.5 rounded-full text-xs font-medium border ${confidenceClasses(
            result.confidence,
          )}`}
        >
          {formatConfidence(result.confidence)}
        </span>
        {result.has_conflict && (
          <span className="inline-flex items-center gap-1.5 text-xs text-red-700 font-medium">
            <span className="h-1.5 w-1.5 rounded-full bg-red-500" />
            Conflict
          </span>
        )}
        <button
          onClick={onReset}
          className="text-xs text-muted-foreground hover:text-foreground px-2 py-1"
        >
          New
        </button>
        <Link
          href={`/proposals/${result.proposal_id}`}
          className="inline-flex items-center gap-1 h-7 px-3 rounded-md bg-foreground text-background text-xs font-medium hover:opacity-90 transition-opacity"
        >
          Review proposal
          <ChevronRight className="size-3.5" />
        </Link>
      </div>
    </div>
  );
}
