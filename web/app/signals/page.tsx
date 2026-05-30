import Link from "next/link";
import { api, type ListSignalsResponse } from "@/lib/api";
import { PageHeader } from "@/components/shell/page-header";
import { SignalsFeed } from "@/components/signals/signals-feed";
import { BrightDataFooter } from "@/components/proposal/brightdata-footer";
import { Radio, Flame, Inbox, Info, ArrowRight } from "lucide-react";

export const dynamic = "force-dynamic";

export default async function SignalsPage() {
  let data: ListSignalsResponse = { signals: [], new_count: 0, high_count: 0 };
  try {
    data = await api.enrichment.ListSignals();
  } catch {
    // leave empty
  }

  return (
    <div className="flex flex-col gap-5 px-5 py-5">
      <PageHeader
        title={
          <span className="flex items-center gap-2">
            Signals
            <span className="text-[10px] uppercase tracking-[0.18em] text-emerald-700 font-semibold bg-emerald-50 border border-emerald-200 rounded px-2 py-0.5">
              Real-time intelligence
            </span>
          </span>
        }
        meta="What changed in the system of record, why it matters, and the triggered action. Every signal is a verified field-level delta against a governed record — not a guess."
        actions={
          <div className="flex items-center gap-2">
            <Stat icon={Inbox} label="new" value={data.new_count} />
            <Stat icon={Flame} label="high" value={data.high_count} tone="red" />
          </div>
        }
      />

      {/* Honest framing: detection is real and fires on approval; the
          autonomous refresh cadence is the v2 piece the policy configures. */}
      <div className="flex items-start gap-2 rounded-lg border border-border bg-muted/30 px-3 py-2.5 text-[11px] text-muted-foreground leading-snug">
        <Info className="size-3.5 shrink-0 mt-0.5 text-muted-foreground/70" />
        <p>
          Signals fire the moment a re-enrichment is{" "}
          <span className="font-medium text-foreground">approved</span> and a
          field changes — detection is atomic with the merge. The{" "}
          <span className="font-medium text-foreground">automated refresh
          cadence</span>{" "}
          (which records to re-verify, and how often) is configured under{" "}
          <Link
            href="/settings"
            className="inline-flex items-center gap-0.5 text-foreground underline underline-offset-2 hover:no-underline"
          >
            Settings → Refresh policy <ArrowRight className="size-3" />
          </Link>
          ; the scheduler that drives it on a timer is the next milestone.
        </p>
      </div>

      {data.signals.length === 0 ? (
        <div className="rounded-lg border border-dashed border-border px-4 py-12 text-center">
          <Radio className="size-6 text-muted-foreground/50 mx-auto mb-2" />
          <p className="text-sm text-muted-foreground">
            No signals yet. They appear when a re-enrichment changes a field on
            an existing golden record.
          </p>
        </div>
      ) : (
        <SignalsFeed initial={data.signals} />
      )}

      <BrightDataFooter />
    </div>
  );
}

function Stat({
  icon: Icon,
  label,
  value,
  tone = "default",
}: {
  icon: typeof Radio;
  label: string;
  value: number;
  tone?: "default" | "red";
}) {
  return (
    <span
      className={`inline-flex items-center gap-1.5 rounded-md border px-2 py-1 text-xs ${
        tone === "red" && value > 0
          ? "border-red-200 bg-red-50 text-red-700"
          : "border-border bg-card text-foreground"
      }`}
    >
      <Icon className="size-3.5" />
      <span className="font-semibold tabular-nums">{value}</span>
      <span className="text-[10px] uppercase tracking-wider text-muted-foreground">
        {label}
      </span>
    </span>
  );
}
