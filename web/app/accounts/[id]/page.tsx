import { notFound } from "next/navigation";
import { api, type AccountRecord, type ContactRecord } from "@/lib/api";
import { formatRelativeTime, formatFieldValue } from "@/lib/format";
import { Card } from "@/components/ui/card";
import { Separator } from "@/components/ui/separator";
import { ReEnrichButton } from "@/components/account/re-enrich-button";
import { FreshnessBadge } from "@/components/account/freshness-badge";
import { MergeHistory } from "@/components/account/merge-history";
import { ProvenanceGraph } from "@/components/account/provenance-graph";
import type { AgentContext } from "@/lib/api";
import { BrightDataFooter } from "@/components/proposal/brightdata-footer";
import { PageHeader } from "@/components/shell/page-header";

export const dynamic = "force-dynamic";

export default async function GoldenRecordPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  let account: AccountRecord;
  try {
    account = await api.enrichment.GetAccount(id);
  } catch {
    notFound();
  }

  const data: Record<string, unknown> =
    (account.data as Record<string, unknown>) || {};
  const fieldEntries = Object.entries(data).sort(([a], [b]) =>
    a.localeCompare(b),
  );

  // Governed context bundle — the per-field provenance + confidence that
  // powers the lineage graph (and the same bundle an agent recalls). Best
  // effort: a failure here shouldn't blank the whole record.
  let context: AgentContext | null = null;
  try {
    context = await api.enrichment.GetContext(account.domain);
  } catch {
    context = null;
  }

  return (
    <div className="flex flex-col gap-5 px-5 py-5">
      <PageHeader
        breadcrumb={[
          { href: "/", label: "Queue" },
          { label: "Accounts" },
          { label: account.name },
        ]}
        title={
          <span className="flex items-center gap-2">
            {account.name}
            <span className="text-[10px] uppercase tracking-[0.18em] text-emerald-700 font-semibold bg-emerald-50 border border-emerald-200 rounded px-2 py-0.5">
              Golden record
            </span>
          </span>
        }
        meta={
          <span className="flex items-center gap-2">
            <span className="font-mono">{account.domain}</span>
            <span aria-hidden>·</span>
            <span>Last updated {formatRelativeTime(account.updated_at)}</span>
            <span aria-hidden>·</span>
            <span className="font-mono uppercase tracking-wider">
              {account.id.slice(0, 8)}
            </span>
          </span>
        }
        actions={
          <span className="flex items-center gap-3">
            <FreshnessBadge updatedAt={account.updated_at} />
            <ReEnrichButton domain={account.domain} />
          </span>
        }
      />

      <Card className="p-4 bg-card">
        <header className="flex items-center justify-between mb-3">
          <h3 className="text-[10px] uppercase tracking-[0.14em] text-muted-foreground font-medium">
            Firmographics
          </h3>
          <span className="text-[10px] uppercase tracking-wider text-muted-foreground font-medium">
            {fieldEntries.length} fields
          </span>
        </header>
        {fieldEntries.length === 0 ? (
          <div className="text-xs text-muted-foreground italic py-6 text-center">
            No fields stored on this golden record yet.
          </div>
        ) : (
          <dl className="grid grid-cols-1 sm:grid-cols-2 gap-x-6 gap-y-3">
            {fieldEntries.map(([k, v]) => (
              <div key={k} className="flex flex-col">
                <dt className="text-[10px] uppercase tracking-wider text-muted-foreground font-medium font-mono">
                  {k}
                </dt>
                <dd className="text-sm text-foreground mt-0.5 break-words">
                  {formatFieldValue(v)}
                </dd>
              </div>
            ))}
          </dl>
        )}
      </Card>

      {context && context.facts.length > 0 && (
        <ProvenanceGraph context={context} />
      )}

      <MergeHistory events={account.audit_events || []} />

      <ContactsCard contacts={account.contacts || []} />

      <AuditTimeline events={account.audit_events || []} />

      <Separator />

      <BrightDataFooter />
    </div>
  );
}

function ContactsCard({ contacts }: { contacts: ContactRecord[] }) {
  return (
    <Card className="p-4 bg-card">
      <header className="flex items-center justify-between mb-3">
        <h3 className="text-[10px] uppercase tracking-[0.14em] text-muted-foreground font-medium">
          Linked contacts
        </h3>
        <span className="text-[10px] uppercase tracking-wider text-muted-foreground font-medium">
          {contacts.length}
        </span>
      </header>
      {contacts.length === 0 ? (
        <div className="text-xs text-muted-foreground italic py-5 text-center">
          No contacts have been promoted onto this account yet.
        </div>
      ) : (
        <ul className="flex flex-col gap-2.5">
          {contacts.map((c) => (
            <li
              key={c.id}
              className="flex items-baseline justify-between gap-3 border-l-2 border-border pl-3"
            >
              <div>
                <div className="font-medium text-foreground text-sm">
                  {c.name}
                </div>
                {c.title && (
                  <div className="text-xs text-muted-foreground">
                    {c.title}
                  </div>
                )}
              </div>
              {c.linkedin && (
                <a
                  href={c.linkedin}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="text-xs text-muted-foreground hover:text-foreground underline-offset-2 hover:underline"
                >
                  LinkedIn →
                </a>
              )}
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

type AuditEvent = NonNullable<AccountRecord["audit_events"]>[number];

function AuditTimeline({ events }: { events: AuditEvent[] }) {
  return (
    <Card className="p-4 bg-card">
      <header className="flex items-center justify-between mb-3">
        <h3 className="text-[10px] uppercase tracking-[0.14em] text-muted-foreground font-medium">
          Audit timeline
        </h3>
        <span className="text-[10px] uppercase tracking-wider text-muted-foreground font-medium">
          last {events.length}
        </span>
      </header>
      {events.length === 0 ? (
        <div className="text-xs text-muted-foreground italic py-5 text-center">
          No audit events recorded yet.
        </div>
      ) : (
        <ol className="space-y-2">
          {events.map((ev) => (
            <li key={ev.id} className="flex items-start gap-3 text-sm">
              <ActionGlyph action={ev.action} />
              <div className="flex-1 min-w-0">
                <div className="flex items-baseline gap-2 flex-wrap">
                  <span className="font-medium text-foreground capitalize">
                    {ev.action}
                  </span>
                  <span className="text-[10px] uppercase tracking-wider text-muted-foreground font-mono">
                    {ev.actor_type}:{ev.actor_id}
                  </span>
                </div>
                {ev.reason && (
                  <div className="text-xs text-muted-foreground mt-0.5">
                    {ev.reason}
                  </div>
                )}
              </div>
              <span className="text-[10px] text-muted-foreground font-mono whitespace-nowrap">
                {formatRelativeTime(ev.created_at)}
              </span>
            </li>
          ))}
        </ol>
      )}
    </Card>
  );
}

function ActionGlyph({ action }: { action: string }) {
  const config: Record<string, { bg: string; text: string; sym: string }> = {
    proposed: {
      bg: "bg-blue-50 border-blue-200",
      text: "text-blue-700",
      sym: "?",
    },
    approved: {
      bg: "bg-emerald-50 border-emerald-200",
      text: "text-emerald-700",
      sym: "✓",
    },
    rejected: {
      bg: "bg-red-50 border-red-200",
      text: "text-red-700",
      sym: "✗",
    },
    promoted: {
      bg: "bg-muted border-border",
      text: "text-foreground",
      sym: "↑",
    },
  };
  const c = config[action] ?? {
    bg: "bg-muted border-border",
    text: "text-muted-foreground",
    sym: "·",
  };
  return (
    <span
      className={`shrink-0 inline-flex items-center justify-center h-5 w-5 rounded-full border text-[10px] font-bold ${c.bg} ${c.text}`}
    >
      {c.sym}
    </span>
  );
}
