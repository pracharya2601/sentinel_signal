"use client";

// RefreshPolicyEditor — the steward-owned data-freshness control plane.
//
// Real, persisted config (scope rules, signals, TTL floor, daily budget) +
// two stat zones: a LIVE zone computed from our own golden records (accounts
// managed, due-for-refresh now) and an ILLUSTRATIVE "projected load at scale"
// zone that makes the 1M→<1k story visible. The projection recomputes
// instantly as you toggle; the live "due now" refreshes after Save (it needs
// a DB read against the new TTL). The scheduler/signal pipeline that CONSUMES
// this policy is v2 — labeled as such.

import { useMemo, useState, useTransition } from "react";
import {
  Radar,
  Newspaper,
  Clock,
  Gauge,
  Save,
  Check,
  Info,
} from "lucide-react";
import { saveRefreshPolicy } from "@/lib/actions";
import type { RefreshPolicyView } from "@/lib/api";
import { cn } from "@/lib/utils";

// Mirrors enrichment/refresh_policy.go so the projection updates live before a
// save round-trip. The server recomputes authoritatively on Save.
const SCOPE_WEIGHTS: Record<string, number> = {
  open_opportunities: 4000,
  renewals_90d: 1500,
  icp_tier1: 30000,
  watchlist: 200,
};
const REFRESH_INTERVAL_DAYS = 7;
const CHANGE_DRIFT_RATE = 0.3;

const SCOPE_META: { key: string; label: string; note: string }[] = [
  { key: "open_opportunities", label: "Open opportunities", note: "Accounts with an active deal in flight." },
  { key: "renewals_90d", label: "Renewals ≤ 90 days", note: "Contracts approaching renewal." },
  { key: "icp_tier1", label: "ICP tier-1 targets", note: "Top-fit prospects, even pre-deal." },
  { key: "watchlist", label: "Steward watchlist", note: "Accounts a steward pinned manually." },
];

const SIGNAL_META: { key: string; label: string }[] = [
  { key: "funding", label: "Funding events" },
  { key: "leadership", label: "Leadership changes" },
  { key: "ma", label: "M&A activity" },
  { key: "layoffs", label: "Layoffs / RIF" },
  { key: "headcount", label: "Headcount delta" },
  { key: "news", label: "General news mentions" },
];

export function RefreshPolicyEditor({ initial }: { initial: RefreshPolicyView }) {
  const [scope, setScope] = useState<Record<string, boolean>>(initial.policy.scope_rules ?? {});
  const [signals, setSignals] = useState<Record<string, boolean>>(initial.policy.signals ?? {});
  const [ttl, setTtl] = useState(initial.policy.ttl_days);
  const [budget, setBudget] = useState(initial.policy.daily_budget);
  const [view, setView] = useState<RefreshPolicyView>(initial);
  const [saved, setSaved] = useState(false);
  const [pending, startTransition] = useTransition();

  // Live projection (instant; server recomputes on Save).
  const proj = useMemo(() => {
    const inScope = SCOPE_META.reduce(
      (sum, m) => sum + (scope[m.key] ? SCOPE_WEIGHTS[m.key] ?? 0 : 0),
      0,
    );
    const duePerDay = Math.floor(inScope / REFRESH_INTERVAL_DAYS);
    const deepPerDay = Math.floor(duePerDay * CHANGE_DRIFT_RATE);
    return { inScope, duePerDay, deepPerDay, within: deepPerDay <= budget };
  }, [scope, budget]);

  const dirty =
    JSON.stringify(scope) !== JSON.stringify(view.policy.scope_rules) ||
    JSON.stringify(signals) !== JSON.stringify(view.policy.signals) ||
    ttl !== view.policy.ttl_days ||
    budget !== view.policy.daily_budget;

  function save() {
    setSaved(false);
    startTransition(async () => {
      const res = await saveRefreshPolicy({
        scope_rules: scope,
        signals,
        ttl_days: ttl,
        daily_budget: budget,
      });
      setView(res);
      setScope(res.policy.scope_rules ?? {});
      setSignals(res.policy.signals ?? {});
      setTtl(res.policy.ttl_days);
      setBudget(res.policy.daily_budget);
      setSaved(true);
    });
  }

  return (
    <div className="flex flex-col gap-5">
      {/* Live system-of-record stats (REAL) */}
      <section className="grid grid-cols-2 sm:grid-cols-3 gap-3">
        <LiveStat label="Accounts under management" value={view.accounts_managed} tone="default" />
        <LiveStat
          label={`Due for refresh now (> ${view.policy.ttl_days}d)`}
          value={view.due_now}
          tone={view.due_now > 0 ? "amber" : "emerald"}
        />
        <LiveStat label="Daily scrape budget" value={budget} tone="default" suffix="/day" />
      </section>

      <div className="grid grid-cols-1 lg:grid-cols-2 gap-5">
        {/* Scope */}
        <Panel icon={Radar} title="Scope" subtitle="Which accounts are eligible for refresh.">
          <div className="flex flex-col divide-y divide-border">
            {SCOPE_META.map((m) => (
              <ToggleRow
                key={m.key}
                label={m.label}
                note={m.note}
                on={!!scope[m.key]}
                onToggle={() => setScope((s) => ({ ...s, [m.key]: !s[m.key] }))}
              />
            ))}
          </div>
        </Panel>

        {/* Signals */}
        <Panel
          icon={Newspaper}
          title="Change signals"
          subtitle="What triggers a refresh of an in-scope account."
          badge="ingestion: v2"
        >
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-x-4">
            {SIGNAL_META.map((m) => (
              <ToggleRow
                key={m.key}
                label={m.label}
                on={!!signals[m.key]}
                onToggle={() => setSignals((s) => ({ ...s, [m.key]: !s[m.key] }))}
                compact
              />
            ))}
          </div>
        </Panel>
      </div>

      <div className="grid grid-cols-1 lg:grid-cols-2 gap-5">
        {/* TTL + budget */}
        <Panel icon={Clock} title="Fallback & budget" subtitle="The safety floor and the hard ceiling.">
          <div className="flex flex-col gap-4">
            <NumberField
              label="TTL floor (max staleness)"
              hint="Re-verify anything older than this even if no signal fired."
              value={ttl}
              onChange={setTtl}
              min={1}
              suffix="days"
            />
            <NumberField
              label="Daily budget"
              hint="Hard ceiling on deep scrapes per day."
              value={budget}
              onChange={setBudget}
              min={0}
              suffix="scrapes/day"
            />
          </div>
        </Panel>

        {/* Projected load (ILLUSTRATIVE) */}
        <Panel
          icon={Gauge}
          title="Projected load at scale"
          subtitle="Illustrative — assumes a connected CRM (v2 connector)."
        >
          <div className="flex flex-col gap-2 text-sm">
            <CalcRow label="Companies in scope" value={proj.inScope.toLocaleString()} note="from enabled scope rules" />
            <CalcRow label={`÷ ${REFRESH_INTERVAL_DAYS}-day refresh interval`} value={proj.duePerDay.toLocaleString()} note="due per day" />
            <CalcRow label={`× ${Math.round(CHANGE_DRIFT_RATE * 100)}% show real drift`} value={proj.deepPerDay.toLocaleString()} note="deep scrapes per day" emphasize />
            <div
              className={cn(
                "mt-1 rounded-md px-3 py-2 text-xs font-medium flex items-center gap-2",
                proj.within
                  ? "bg-emerald-50 text-emerald-800 border border-emerald-200"
                  : "bg-red-50 text-red-800 border border-red-200",
              )}
            >
              {proj.within ? <Check className="size-3.5" /> : <Info className="size-3.5" />}
              {proj.deepPerDay.toLocaleString()} / {budget.toLocaleString()} daily budget —{" "}
              {proj.within ? "within budget" : "over budget, tighten scope or raise budget"}
            </div>
            <p className="text-[11px] text-muted-foreground mt-1 leading-snug">
              A brute-force sweep of a 1M-record CRM would be millions of requests/day.
              Scope + signal-triggered refresh collapses it to the figure above.
            </p>
          </div>
        </Panel>
      </div>

      {/* Save bar */}
      <div className="flex items-center gap-3">
        <button
          type="button"
          onClick={save}
          disabled={pending || !dirty}
          className="inline-flex items-center gap-1.5 rounded-md bg-emerald-600 px-3.5 py-2 text-white text-sm font-medium hover:bg-emerald-700 disabled:opacity-50 transition-colors"
        >
          <Save className="size-3.5" />
          {pending ? "Saving…" : "Save policy"}
        </button>
        {saved && !dirty && (
          <span className="text-xs text-emerald-700 inline-flex items-center gap-1">
            <Check className="size-3.5" /> Saved · live counts recomputed
          </span>
        )}
        {dirty && !pending && (
          <span className="text-xs text-muted-foreground">Unsaved changes</span>
        )}
      </div>
    </div>
  );
}

function LiveStat({
  label,
  value,
  tone,
  suffix,
}: {
  label: string;
  value: number;
  tone: "default" | "emerald" | "amber";
  suffix?: string;
}) {
  const tones: Record<string, string> = {
    default: "border-border",
    emerald: "border-emerald-200",
    amber: "border-amber-200",
  };
  return (
    <div className={`rounded-lg border ${tones[tone]} bg-card p-3`}>
      <div className="text-2xl font-semibold tabular-nums text-foreground">
        {value.toLocaleString()}
        {suffix && <span className="text-sm font-normal text-muted-foreground"> {suffix}</span>}
      </div>
      <div className="text-[11px] text-muted-foreground mt-0.5 leading-tight">{label}</div>
    </div>
  );
}

function Panel({
  icon: Icon,
  title,
  subtitle,
  badge,
  children,
}: {
  icon: React.ComponentType<{ className?: string }>;
  title: string;
  subtitle: string;
  badge?: string;
  children: React.ReactNode;
}) {
  return (
    <div className="rounded-lg border border-border bg-card p-4">
      <header className="flex items-start gap-2 mb-3">
        <span className="flex items-center justify-center size-7 rounded-md bg-muted text-muted-foreground shrink-0">
          <Icon className="size-4" />
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <h3 className="text-sm font-medium text-foreground">{title}</h3>
            {badge && (
              <span className="text-[9px] uppercase tracking-wider text-muted-foreground border border-border rounded px-1.5 py-0.5">
                {badge}
              </span>
            )}
          </div>
          <p className="text-[11px] text-muted-foreground mt-0.5">{subtitle}</p>
        </div>
      </header>
      {children}
    </div>
  );
}

function ToggleRow({
  label,
  note,
  on,
  onToggle,
  compact,
}: {
  label: string;
  note?: string;
  on: boolean;
  onToggle: () => void;
  compact?: boolean;
}) {
  return (
    <div className={cn("flex items-center justify-between gap-3", compact ? "py-1.5" : "py-2.5")}>
      <div className="min-w-0">
        <div className="text-sm text-foreground">{label}</div>
        {note && <div className="text-[11px] text-muted-foreground">{note}</div>}
      </div>
      <button
        type="button"
        role="switch"
        aria-checked={on}
        onClick={onToggle}
        className={cn(
          "relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors",
          on ? "bg-emerald-600" : "bg-muted-foreground/30",
        )}
      >
        <span
          className={cn(
            "inline-block size-4 transform rounded-full bg-white transition-transform",
            on ? "translate-x-4" : "translate-x-0.5",
          )}
        />
      </button>
    </div>
  );
}

function NumberField({
  label,
  hint,
  value,
  onChange,
  min,
  suffix,
}: {
  label: string;
  hint?: string;
  value: number;
  onChange: (n: number) => void;
  min?: number;
  suffix?: string;
}) {
  return (
    <div>
      <label className="text-sm text-foreground">{label}</label>
      {hint && <p className="text-[11px] text-muted-foreground mb-1">{hint}</p>}
      <div className="flex items-center gap-2">
        <input
          type="number"
          value={value}
          min={min}
          onChange={(e) => onChange(Math.max(min ?? 0, Number(e.target.value) || 0))}
          className="w-28 rounded-md border border-input bg-background px-2.5 py-1.5 text-sm outline-none focus:ring-2 focus:ring-emerald-500/30 focus:border-emerald-400"
        />
        {suffix && <span className="text-xs text-muted-foreground">{suffix}</span>}
      </div>
    </div>
  );
}

function CalcRow({
  label,
  value,
  note,
  emphasize,
}: {
  label: string;
  value: string;
  note?: string;
  emphasize?: boolean;
}) {
  return (
    <div className="flex items-baseline justify-between gap-3">
      <span className="text-xs text-muted-foreground">{label}</span>
      <span className="flex items-baseline gap-2">
        <span className={cn("tabular-nums", emphasize ? "text-base font-semibold text-foreground" : "text-sm text-foreground")}>
          {value}
        </span>
        {note && <span className="text-[10px] text-muted-foreground w-28 text-right">{note}</span>}
      </span>
    </div>
  );
}
