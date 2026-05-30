import Link from "next/link";
import { api, type AuditLogEntry } from "@/lib/api";
import { formatRelativeTime } from "@/lib/format";
import { PageHeader } from "@/components/shell/page-header";
import { ExportAuditButton } from "@/components/audit/export-button";
import { Bot, User, Server, FileText, Check, X, Upload, History } from "lucide-react";
import type { LucideIcon } from "lucide-react";

export const dynamic = "force-dynamic";

export default async function AuditPage() {
  const { events } = await api.enrichment.ListAudit();

  return (
    <div className="flex flex-col gap-5 px-5 py-5">
      <PageHeader
        title="Audit log"
        meta="Append-only history of every proposal lifecycle event. This is the provenance trail — every golden fact traces back to an event here. Export produces a SHA-256-hashed snapshot an auditor can verify."
        actions={<ExportAuditButton />}
      />

      <div className="rounded-lg border border-border bg-card overflow-hidden">
        {events.length === 0 ? (
          <EmptyState />
        ) : (
          <ol className="divide-y divide-border">
            {events.map((e) => (
              <AuditRow key={e.id} e={e} />
            ))}
          </ol>
        )}
      </div>
    </div>
  );
}

// DynIcon renders a lucide icon passed as a prop. Defined at module scope so
// the dynamic icon selection in AuditRow doesn't create a component during
// render (react-hooks/static-components).
function DynIcon({ icon: Icon, className }: { icon: LucideIcon; className?: string }) {
  return <Icon className={className} />;
}

// actionMeta maps the lifecycle action to its dot color + verb + icon.
function actionMeta(action: string): {
  dot: string;
  icon: LucideIcon;
  verb: string;
} {
  switch (action) {
    case "proposed":
      return { dot: "bg-blue-500", icon: FileText, verb: "Proposed" };
    case "approved":
      return { dot: "bg-emerald-500", icon: Check, verb: "Approved" };
    case "rejected":
      return { dot: "bg-amber-500", icon: X, verb: "Rejected" };
    case "promoted":
      return { dot: "bg-violet-500", icon: Upload, verb: "Promoted to golden" };
    default:
      return { dot: "bg-muted-foreground", icon: History, verb: action };
  }
}

function actorIcon(actorType: string): LucideIcon {
  switch (actorType) {
    case "agent":
      return Bot;
    case "human":
      return User;
    default:
      return Server;
  }
}

function AuditRow({ e }: { e: AuditLogEntry }) {
  const { dot, icon, verb } = actionMeta(e.action);

  const company = (
    <span className="font-medium text-foreground">
      {e.company_name || e.target_domain || "—"}
    </span>
  );

  return (
    <li className="flex items-start gap-3 px-4 py-3 hover:bg-muted/30 transition-colors">
      <span className="relative mt-1 flex shrink-0">
        <span className={`size-2.5 rounded-full ${dot}`} />
      </span>

      <div className="flex items-center justify-center size-7 rounded-md bg-muted text-muted-foreground shrink-0">
        <DynIcon icon={icon} className="size-3.5" />
      </div>

      <div className="min-w-0 flex-1">
        <div className="text-sm text-foreground">
          <span className="font-medium">{verb}</span>
          {" · "}
          {e.proposal_id ? (
            <Link
              href={`/proposals/${e.proposal_id}`}
              className="hover:underline underline-offset-2"
            >
              {company}
            </Link>
          ) : e.account_id ? (
            <Link
              href={`/accounts/${e.account_id}`}
              className="hover:underline underline-offset-2"
            >
              {company}
            </Link>
          ) : (
            company
          )}
          {e.target_domain && (
            <span className="text-xs text-muted-foreground font-mono">
              {" "}
              · {e.target_domain}
            </span>
          )}
        </div>
        <div className="mt-0.5 flex items-center gap-1.5 text-xs text-muted-foreground">
          <DynIcon icon={actorIcon(e.actor_type)} className="size-3" />
          <span className="font-mono">{e.actor_id}</span>
          <span className="text-muted-foreground/50">·</span>
          <span className="capitalize">{e.actor_type}</span>
          {e.reason && (
            <>
              <span className="text-muted-foreground/50">·</span>
              <span className="italic truncate">“{e.reason}”</span>
            </>
          )}
        </div>
      </div>

      <span className="text-xs text-muted-foreground whitespace-nowrap shrink-0 mt-0.5">
        {formatRelativeTime(e.created_at)}
      </span>
    </li>
  );
}

function EmptyState() {
  return (
    <div className="flex flex-col items-center justify-center py-14 px-6 text-center">
      <div className="h-11 w-11 rounded-full bg-muted text-muted-foreground flex items-center justify-center mb-3">
        <History className="size-5" />
      </div>
      <h2 className="text-sm font-medium text-foreground">No audit events yet</h2>
      <p className="text-xs text-muted-foreground mt-1 max-w-sm">
        Every proposal, approval, rejection, and promotion is recorded here as
        an immutable event.
      </p>
    </div>
  );
}
