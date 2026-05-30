import Link from "next/link";
import { api, type OverviewMetrics, type AuditLogEntry } from "@/lib/api";
import { formatRelativeTime } from "@/lib/format";
import { PageHeader } from "@/components/shell/page-header";
import {
  Building2,
  Database,
  Inbox,
  AlertTriangle,
  GitMerge,
  CheckCircle2,
  Users,
  ShieldCheck,
  Clock,
  Activity,
  TrendingUp,
  ArrowRight,
  type LucideIcon,
} from "lucide-react";

export const dynamic = "force-dynamic";

export default async function OverviewPage() {
  const m: OverviewMetrics = await api.enrichment.Overview();

  let recent: AuditLogEntry[] = [];
  try {
    const { events } = await api.enrichment.ListAudit();
    recent = events.slice(0, 8);
  } catch {
    recent = [];
  }

  return (
    <div className="flex flex-col gap-6 px-5 py-5">
      <PageHeader
        title="Command center"
        meta="Live state of the system of record — every number below is computed from the database unless tagged as an estimate."
      />

      {/* Hero KPIs */}
      <section className="grid grid-cols-2 lg:grid-cols-4 gap-3">
        <Hero
          icon={Building2}
          label="Accounts under management"
          value={m.accounts_under_management}
          sub={`${m.facts_under_management} verified facts`}
        />
        <Hero
          icon={Database}
          label="Facts in system of record"
          value={m.facts_under_management}
          sub={`across ${m.accounts_under_management} accounts · ${m.contacts_total} contacts`}
        />
        <Hero
          icon={Inbox}
          label="Awaiting review"
          value={m.pending_review}
          sub="in the steward queue"
          href="/"
          tone={m.pending_review > 0 ? "amber" : "default"}
        />
        <Hero
          icon={AlertTriangle}
          label="Open conflicts"
          value={m.open_conflicts}
          sub="sources disagree — needs a human"
          href="/"
          tone={m.open_conflicts > 0 ? "red" : "default"}
        />
      </section>

      {/* Throughput & health */}
      <section className="flex flex-col gap-3">
        <h2 className="text-xs uppercase tracking-wider text-muted-foreground font-medium">
          Throughput &amp; health
        </h2>
        <div className="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-6 gap-3">
          <Stat icon={CheckCircle2} label="Approved" value={m.approved_total} tone="emerald" />
          <Stat icon={GitMerge} label="Merges" value={m.merges_total} />
          <Stat icon={Activity} label="Events · 7d" value={m.activity_7d} />
          <Stat
            icon={ShieldCheck}
            label="Avg confidence"
            value={`${Math.round(m.avg_confidence * 100)}%`}
            tone="emerald"
          />
          <Stat
            icon={Clock}
            label="Stale records"
            value={m.stale_records}
            sub={`>${m.staleness_window_days}d old`}
            tone={m.stale_records > 0 ? "amber" : "default"}
          />
          <Stat icon={Users} label="Contacts" value={m.contacts_total} />
        </div>
      </section>

      {/* Value estimate + recent activity */}
      <section className="grid grid-cols-1 lg:grid-cols-3 gap-3">
        <ValueCard hours={m.est_analyst_hours_saved} minutesPerFact={m.minutes_per_fact} facts={m.facts_under_management} />
        <RecentActivity entries={recent} className="lg:col-span-2" />
      </section>
    </div>
  );
}

const toneMap: Record<string, { ring: string; icon: string; value: string }> = {
  default: { ring: "border-border", icon: "bg-muted text-muted-foreground", value: "text-foreground" },
  emerald: { ring: "border-emerald-200", icon: "bg-emerald-100 text-emerald-700", value: "text-foreground" },
  amber: { ring: "border-amber-200", icon: "bg-amber-100 text-amber-700", value: "text-foreground" },
  red: { ring: "border-red-200", icon: "bg-red-100 text-red-700", value: "text-foreground" },
};

function Hero({
  icon: Icon,
  label,
  value,
  sub,
  href,
  tone = "default",
}: {
  icon: LucideIcon;
  label: string;
  value: number | string;
  sub?: string;
  href?: string;
  tone?: "default" | "emerald" | "amber" | "red";
}) {
  const t = toneMap[tone];
  const inner = (
    <div
      className={`group relative h-full rounded-lg border ${t.ring} bg-card p-4 flex flex-col gap-3 ${
        href ? "hover:shadow-sm transition-shadow" : ""
      }`}
    >
      <div className="flex items-center justify-between">
        <span className={`flex items-center justify-center size-8 rounded-md ${t.icon}`}>
          <Icon className="size-4" />
        </span>
        {href && (
          <ArrowRight className="size-4 text-muted-foreground/50 group-hover:text-foreground transition-colors" />
        )}
      </div>
      <div>
        <div className={`text-3xl font-semibold tabular-nums ${t.value}`}>{value}</div>
        <div className="text-xs font-medium text-foreground mt-1">{label}</div>
        {sub && <div className="text-[11px] text-muted-foreground mt-0.5">{sub}</div>}
      </div>
    </div>
  );
  return href ? <Link href={href}>{inner}</Link> : inner;
}

function Stat({
  icon: Icon,
  label,
  value,
  sub,
  tone = "default",
}: {
  icon: LucideIcon;
  label: string;
  value: number | string;
  sub?: string;
  tone?: "default" | "emerald" | "amber" | "red";
}) {
  const t = toneMap[tone];
  return (
    <div className={`rounded-lg border ${t.ring} bg-card p-3 flex flex-col gap-2`}>
      <span className={`flex items-center justify-center size-7 rounded-md ${t.icon}`}>
        <Icon className="size-3.5" />
      </span>
      <div>
        <div className="text-xl font-semibold tabular-nums text-foreground">{value}</div>
        <div className="text-[11px] text-muted-foreground leading-tight mt-0.5">{label}</div>
        {sub && <div className="text-[10px] text-muted-foreground/70">{sub}</div>}
      </div>
    </div>
  );
}

function ValueCard({
  hours,
  minutesPerFact,
  facts,
}: {
  hours: number;
  minutesPerFact: number;
  facts: number;
}) {
  return (
    <div className="rounded-lg border border-emerald-200 bg-gradient-to-br from-emerald-50/80 via-card to-card p-4 flex flex-col gap-2">
      <div className="flex items-center gap-2">
        <span className="flex items-center justify-center size-7 rounded-md bg-emerald-600 text-white">
          <TrendingUp className="size-4" />
        </span>
        <span className="text-[10px] uppercase tracking-[0.16em] text-emerald-700 font-semibold">
          Estimated analyst time saved
        </span>
      </div>
      <div className="text-3xl font-semibold tabular-nums text-foreground">
        {hours.toFixed(1)} <span className="text-lg font-medium text-muted-foreground">hrs</span>
      </div>
      <p className="text-[11px] text-muted-foreground leading-snug">
        Estimate — {facts} verified facts × {minutesPerFact} min of manual sourcing,
        cross-checking &amp; CRM entry per fact. Illustrative, not measured.
      </p>
    </div>
  );
}

const ACTION_GLYPH: Record<string, { sym: string; cls: string }> = {
  proposed: { sym: "?", cls: "bg-blue-50 border-blue-200 text-blue-700" },
  approved: { sym: "✓", cls: "bg-emerald-50 border-emerald-200 text-emerald-700" },
  rejected: { sym: "✗", cls: "bg-red-50 border-red-200 text-red-700" },
  promoted: { sym: "↑", cls: "bg-muted border-border text-foreground" },
};

function RecentActivity({
  entries,
  className,
}: {
  entries: AuditLogEntry[];
  className?: string;
}) {
  return (
    <div className={`rounded-lg border border-border bg-card p-4 ${className ?? ""}`}>
      <header className="flex items-center justify-between mb-3">
        <h3 className="text-[10px] uppercase tracking-[0.14em] text-muted-foreground font-medium">
          Recent activity
        </h3>
        <Link
          href="/audit"
          className="text-[11px] text-muted-foreground hover:text-foreground inline-flex items-center gap-1"
        >
          Full audit log <ArrowRight className="size-3" />
        </Link>
      </header>
      {entries.length === 0 ? (
        <div className="text-xs text-muted-foreground italic py-5 text-center">
          No activity recorded yet.
        </div>
      ) : (
        <ol className="space-y-1.5">
          {entries.map((e) => {
            const g = ACTION_GLYPH[e.action] ?? {
              sym: "·",
              cls: "bg-muted border-border text-muted-foreground",
            };
            return (
              <li key={e.id} className="flex items-center gap-3 text-sm">
                <span
                  className={`shrink-0 inline-flex items-center justify-center h-5 w-5 rounded-full border text-[10px] font-bold ${g.cls}`}
                >
                  {g.sym}
                </span>
                <span className="font-medium text-foreground capitalize">{e.action}</span>
                <span className="text-foreground/80 truncate">
                  {e.company_name || e.target_domain}
                </span>
                <span className="text-[10px] uppercase tracking-wider text-muted-foreground font-mono ml-auto shrink-0">
                  {e.actor_type}
                </span>
                <span className="text-[10px] text-muted-foreground font-mono whitespace-nowrap shrink-0">
                  {formatRelativeTime(e.created_at)}
                </span>
              </li>
            );
          })}
        </ol>
      )}
    </div>
  );
}
