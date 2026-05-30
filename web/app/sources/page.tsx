import { revalidatePath } from "next/cache";
import {
  api,
  type Sink,
  type OutboundEvent,
  type MirrorRow,
} from "@/lib/api";
import { PageHeader } from "@/components/shell/page-header";
import {
  Globe,
  Database,
  Cloud,
  Cylinder,
  Webhook,
  Building2,
  Users,
  Package,
  Truck,
  IdCard,
  MapPin,
  Check,
  Send,
  ArrowUpRight,
  type LucideIcon,
} from "lucide-react";

export const dynamic = "force-dynamic";

// The Sources page is the connections surface (SYSTEM-DESIGN.md §4.5).
// INBOUND sources feed the golden record; OUTBOUND destinations project a
// settled golden record back out. Bright Data is the one live inbound source;
// outbound has a live Webhook sink plus simulated Snowflake / Databricks / MDM
// sinks that render the exact SQL / API payload and land rows in a mirror.

// ---- Server Actions (form-driven, no client JS) ----

async function toggleSink(formData: FormData) {
  "use server";
  const id = String(formData.get("id"));
  const enabled = formData.get("enabled") === "true";
  await api.enrichment.UpdateSink(id, { enabled });
  revalidatePath("/sources");
}

async function pushLatest() {
  "use server";
  await api.enrichment.DemoPush();
  revalidatePath("/sources");
}

// ---- Inbound (static) ----

type Connector = { name: string; kind: string; icon: LucideIcon; status: "connected" | "soon"; note: string };

const INBOUND: Connector[] = [
  { name: "Bright Data", kind: "Public web", icon: Globe, status: "connected", note: "SERP · LinkedIn · Crunchbase · Web Unlocker — the enrichment source." },
  { name: "Salesforce", kind: "CRM system of record", icon: Database, status: "soon", note: "Import accounts; an LLM drafts the field mapping, a steward approves it." },
  { name: "Snowflake", kind: "Cloud data warehouse", icon: Cloud, status: "soon", note: "Reconcile golden records against warehouse tables." },
];

const SINK_ICON: Record<string, LucideIcon> = {
  snowflake_sim: Cloud,
  databricks_sim: Cylinder,
  mdm_sim: Database,
  webhook: Webhook,
};

type ObjectType = { name: string; icon: LucideIcon; status: "active" | "soon" };
const OBJECTS: ObjectType[] = [
  { name: "Accounts", icon: Building2, status: "active" },
  { name: "Contacts", icon: Users, status: "active" },
  { name: "Products", icon: Package, status: "soon" },
  { name: "Suppliers", icon: Truck, status: "soon" },
  { name: "Employees", icon: IdCard, status: "soon" },
  { name: "Locations", icon: MapPin, status: "soon" },
];

export default async function SourcesPage() {
  let sinks: Sink[] = [];
  let log: OutboundEvent[] = [];
  let mirror: MirrorRow[] = [];
  try {
    [sinks, log, mirror] = await Promise.all([
      api.enrichment.ListSinks().then((r) => r.sinks),
      api.enrichment.ListOutboundLog().then((r) => r.events),
      api.enrichment.ListWarehouseMirror().then((r) => r.rows),
    ]);
  } catch {
    // backend down — render the chrome with empty state
  }

  const enabledCount = sinks.filter((s) => s.enabled).length;

  return (
    <div className="flex flex-col gap-6 px-5 py-5">
      <PageHeader
        title="Connections"
        meta="Bring data IN (sources) and push settled golden records OUT (destinations). AI proposes, a steward approves, then the clean record flows to your systems — §4.5."
      />

      {/* Inbound */}
      <section className="flex flex-col gap-3">
        <h2 className="text-xs uppercase tracking-wider text-muted-foreground font-medium">
          Sources (inbound)
        </h2>
        <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
          {INBOUND.map((c) => (
            <ConnectorCard key={c.name} c={c} />
          ))}
        </div>
      </section>

      {/* Outbound */}
      <section className="flex flex-col gap-3">
        <div className="flex items-center justify-between">
          <h2 className="text-xs uppercase tracking-wider text-muted-foreground font-medium">
            Destinations (outbound) · {enabledCount} enabled
          </h2>
          <form action={pushLatest}>
            <button
              type="submit"
              className="inline-flex items-center gap-1.5 text-xs px-3 py-1.5 rounded-md bg-foreground text-background font-medium hover:opacity-90"
            >
              <Send className="size-3.5" /> Push latest golden record
            </button>
          </form>
        </div>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          {sinks.map((s) => (
            <SinkCard key={s.id} s={s} />
          ))}
          {sinks.length === 0 && (
            <p className="text-xs text-muted-foreground col-span-full">
              No sinks configured (is the backend running on :4000?).
            </p>
          )}
        </div>
      </section>

      {/* Simulated warehouse */}
      <section className="flex flex-col gap-3">
        <h2 className="text-xs uppercase tracking-wider text-muted-foreground font-medium">
          Simulated warehouse — what landed
        </h2>
        <MirrorTable rows={mirror} />
      </section>

      {/* Push log */}
      <section className="flex flex-col gap-3">
        <h2 className="text-xs uppercase tracking-wider text-muted-foreground font-medium">
          Outbound activity
        </h2>
        <LogList events={log} />
      </section>

      {/* Object catalog */}
      <section className="flex flex-col gap-3">
        <h2 className="text-xs uppercase tracking-wider text-muted-foreground font-medium">
          Object catalog
        </h2>
        <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-6 gap-3">
          {OBJECTS.map((o) => (
            <ObjectCard key={o.name} o={o} />
          ))}
        </div>
      </section>
    </div>
  );
}

function SinkCard({ s }: { s: Sink }) {
  const Icon = SINK_ICON[s.kind] ?? Webhook;
  return (
    <div
      className={`flex items-start gap-3 rounded-lg border p-4 ${
        s.enabled ? "border-border bg-card" : "border-dashed border-border bg-muted/20"
      }`}
    >
      <span
        className={`flex items-center justify-center size-9 rounded-md shrink-0 ${
          s.enabled ? "bg-emerald-100 text-emerald-700" : "bg-muted text-muted-foreground"
        }`}
      >
        <Icon className="size-5" />
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2 flex-wrap">
          <span className="text-sm font-medium text-foreground">{s.name}</span>
          {s.simulated ? (
            <span className="text-[10px] uppercase tracking-wide font-medium text-amber-700 bg-amber-100 px-1.5 py-0.5 rounded">
              Simulated
            </span>
          ) : (
            <span className="text-[10px] uppercase tracking-wide font-medium text-sky-700 bg-sky-100 px-1.5 py-0.5 rounded">
              Live
            </span>
          )}
          {s.enabled && (
            <span className="inline-flex items-center gap-1 text-[10px] uppercase tracking-wide font-medium text-emerald-700">
              <Check className="size-3" /> Enabled
            </span>
          )}
        </div>
        <p className="text-[11px] text-muted-foreground mt-1 font-mono break-all leading-snug">
          {sinkTarget(s)}
        </p>
      </div>
      <form action={toggleSink} className="shrink-0">
        <input type="hidden" name="id" value={s.id} />
        <input type="hidden" name="enabled" value={s.enabled ? "false" : "true"} />
        <button
          type="submit"
          className={`text-xs px-2.5 py-1 rounded-md border ${
            s.enabled
              ? "border-border text-muted-foreground hover:bg-muted"
              : "border-foreground bg-foreground text-background hover:opacity-90"
          }`}
        >
          {s.enabled ? "Disable" : "Enable"}
        </button>
      </form>
    </div>
  );
}

function sinkTarget(s: Sink): string {
  try {
    const c = JSON.parse(typeof s.config === "string" ? s.config : JSON.stringify(s.config)) as Record<string, string>;
    if (s.kind === "snowflake_sim") return `${c.database}.${c.schema}.${c.table}`;
    if (s.kind === "databricks_sim") return `${c.catalog}.${c.schema}.${c.table}`;
    if (s.kind === "mdm_sim") return c.endpoint || "(no endpoint)";
    if (s.kind === "webhook") return c.url ? c.url : "no URL configured — set one to go live";
  } catch {
    /* fall through */
  }
  return s.kind;
}

function MirrorTable({ rows }: { rows: MirrorRow[] }) {
  if (rows.length === 0) {
    return (
      <p className="text-xs text-muted-foreground rounded-lg border border-dashed p-4">
        Nothing landed yet. Enable a warehouse sink and hit “Push latest golden record”.
      </p>
    );
  }
  return (
    <div className="rounded-lg border overflow-hidden">
      <table className="w-full text-xs">
        <thead className="bg-muted/40 text-muted-foreground">
          <tr className="text-left">
            <th className="px-3 py-2 font-medium">Target</th>
            <th className="px-3 py-2 font-medium">Domain</th>
            <th className="px-3 py-2 font-medium">Name</th>
            <th className="px-3 py-2 font-medium">Headcount</th>
            <th className="px-3 py-2 font-medium">HQ</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={`${r.account_id}-${r.target}`} className="border-t">
              <td className="px-3 py-2 font-mono text-[11px]">{r.target.replace("_sim", "")}</td>
              <td className="px-3 py-2">{r.domain}</td>
              <td className="px-3 py-2">{r.name}</td>
              <td className="px-3 py-2">{r.headcount || "—"}</td>
              <td className="px-3 py-2 text-muted-foreground">{r.hq_location || "—"}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function LogList({ events }: { events: OutboundEvent[] }) {
  if (events.length === 0) {
    return (
      <p className="text-xs text-muted-foreground rounded-lg border border-dashed p-4">
        No pushes yet.
      </p>
    );
  }
  const tone: Record<string, string> = {
    pushed: "text-emerald-700 bg-emerald-100",
    skipped: "text-amber-700 bg-amber-100",
    failed: "text-red-700 bg-red-100",
    invalid: "text-red-700 bg-red-100",
  };
  return (
    <div className="flex flex-col gap-2">
      {events.map((e) => (
        <details key={e.id} className="rounded-lg border bg-card">
          <summary className="flex items-center gap-2 px-3 py-2 cursor-pointer text-xs list-none">
            <span className={`text-[10px] uppercase tracking-wide font-medium px-1.5 py-0.5 rounded ${tone[e.status] ?? "bg-muted"}`}>
              {e.status}
            </span>
            <span className="font-medium">{e.sink_name}</span>
            <ArrowUpRight className="size-3 text-muted-foreground" />
            <span className="text-muted-foreground">{e.domain}</span>
            <span className="ml-auto text-muted-foreground tabular-nums">
              {new Date(e.created_at).toLocaleTimeString()}
            </span>
          </summary>
          <pre className="px-3 pb-3 pt-1 text-[11px] text-muted-foreground whitespace-pre-wrap break-words font-mono border-t">
            {e.detail}
          </pre>
        </details>
      ))}
    </div>
  );
}

function ConnectorCard({ c }: { c: Connector }) {
  const Icon = c.icon;
  const connected = c.status === "connected";
  return (
    <div
      className={`flex items-start gap-3 rounded-lg border p-4 ${
        connected ? "border-border bg-card" : "border-dashed border-border bg-muted/20"
      }`}
    >
      <span
        className={`flex items-center justify-center size-9 rounded-md shrink-0 ${
          connected ? "bg-emerald-100 text-emerald-700" : "bg-muted text-muted-foreground"
        }`}
      >
        <Icon className="size-5" />
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2">
          <span className="text-sm font-medium text-foreground">{c.name}</span>
          {connected ? (
            <span className="inline-flex items-center gap-1 text-[10px] uppercase tracking-wide font-medium text-emerald-700">
              <Check className="size-3" /> Connected
            </span>
          ) : (
            <span className="text-[10px] uppercase tracking-wide font-medium text-muted-foreground">
              Coming soon
            </span>
          )}
        </div>
        <div className="text-[11px] text-muted-foreground mt-0.5">{c.kind}</div>
        <p className="text-xs text-muted-foreground mt-1.5 leading-snug">{c.note}</p>
      </div>
    </div>
  );
}

function ObjectCard({ o }: { o: ObjectType }) {
  const Icon = o.icon;
  const active = o.status === "active";
  return (
    <div
      className={`flex flex-col items-center justify-center gap-2 rounded-lg border p-4 text-center ${
        active ? "border-border bg-card" : "border-dashed border-border bg-muted/20"
      }`}
    >
      <span
        className={`flex items-center justify-center size-8 rounded-md ${
          active ? "bg-emerald-100 text-emerald-700" : "bg-muted text-muted-foreground"
        }`}
      >
        <Icon className="size-4" />
      </span>
      <span className={`text-xs font-medium ${active ? "text-foreground" : "text-muted-foreground"}`}>
        {o.name}
      </span>
      <span className="text-[9px] uppercase tracking-wider text-muted-foreground">
        {active ? "Active" : "Soon"}
      </span>
    </div>
  );
}
