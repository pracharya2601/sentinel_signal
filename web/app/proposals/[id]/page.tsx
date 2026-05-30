import { notFound } from "next/navigation";
import {
  api,
  type FieldValue,
  type Source,
  type Decisions,
  type CurrentGoldenSnapshot,
} from "@/lib/api";
import {
  confidenceClasses,
  formatConfidence,
  formatFieldValue,
  formatRelativeTime,
  providerLabel,
} from "@/lib/format";
import { Card } from "@/components/ui/card";
import { Separator } from "@/components/ui/separator";
import { ReviewActions } from "@/components/proposal/review-actions";
import {
  ConflictResolver,
  type ConflictField,
} from "@/components/proposal/conflict-resolver";
import { DownstreamActions } from "@/components/proposal/downstream-actions";
import { BrightDataFooter } from "@/components/proposal/brightdata-footer";
import { StewardChat } from "@/components/proposal/steward-chat";
import { openChatSession } from "@/lib/actions";
import { PageHeader } from "@/components/shell/page-header";
import { QueueRail, type QueueRailItem } from "@/components/shell/queue-rail";
import { RightPanel } from "@/components/shell/right-panel";

export const dynamic = "force-dynamic";

export default async function ProposalDetailPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  let proposal;
  try {
    proposal = await api.enrichment.GetProposal(id);
  } catch {
    notFound();
  }

  const payload = proposal.parsed_payload;
  if (!payload) {
    return (
      <div className="px-5 py-5 text-sm text-destructive">
        Failed to parse proposal payload. See server logs.
      </div>
    );
  }

  const fields = Object.entries(payload.fields ?? {}).sort(([a], [b]) =>
    a.localeCompare(b),
  );

  // The scorer persisted a per-field breakdown (confidence_breakdown). Parse
  // it so we can explain "why this score?" — proposal confidence is the MIN
  // of all field finals, so we also surface the weakest field that drives it.
  const breakdowns = parseBreakdowns(proposal.confidence_breakdown);
  const weakest = weakestField(breakdowns);

  // Conflicted fields drive the interactive resolver (master-data
  // "sources disagree → a human picks the winner" workflow).
  const conflicts: ConflictField[] = fields
    .filter(([, f]) => (f.conflict?.alternatives?.length ?? 0) > 0)
    .map(([name, f]) => ({
      name,
      primary: { value: f.value, sources: f.sources ?? [] },
      alternatives: (f.conflict?.alternatives ?? []).map((a) => ({
        value: a.value,
        sources: a.sources ?? [],
      })),
    }));

  // Load the pending queue alongside the proposal so we can render the
  // QueueRail and feed prev/next targets to ActionBar. Failure to list
  // (e.g. Encore offline mid-demo) shouldn't kill the detail view, so
  // we degrade to an empty rail.
  let queueItems: QueueRailItem[] = [];
  try {
    const { proposals } = await api.enrichment.ListProposals();
    queueItems = proposals.map((p) => ({
      id: p.id,
      company_name: p.company_name,
      target_domain: p.target_domain,
      confidence: p.confidence,
      has_conflict: p.has_conflict,
    }));
  } catch {
    queueItems = [];
  }

  const currentIndex = queueItems.findIndex((p) => p.id === proposal.id);
  const prevTarget =
    currentIndex > 0
      ? {
          id: queueItems[currentIndex - 1].id,
          domain: queueItems[currentIndex - 1].target_domain,
        }
      : null;
  const nextTarget =
    currentIndex >= 0 && currentIndex < queueItems.length - 1
      ? {
          id: queueItems[currentIndex + 1].id,
          domain: queueItems[currentIndex + 1].target_domain,
        }
      : null;

  // Open (or load) the chat session for this proposal — Server Component
  // pre-renders the seeded greeting + any prior conversation so the chat
  // panel hydrates instantly on the client.
  const chatSession = await openChatSession(proposal.id);

  const displayName = extractName(payload, proposal.target_domain);

  return (
    <div className="flex h-full">
      {queueItems.length > 0 && (
        <QueueRail items={queueItems} currentId={proposal.id} />
      )}

      <div className="flex-1 min-w-0 flex">
        <div className="flex-1 min-w-0 flex flex-col">
          <div className="shrink-0 px-5 py-3 border-b border-border bg-background">
            <PageHeader
              breadcrumb={[
                { href: "/", label: "Queue" },
                { label: proposal.target_domain },
              ]}
              title={displayName}
              meta={
                <span className="flex items-center gap-2 flex-wrap">
                  <span className="font-mono">{proposal.target_domain}</span>
                  <span aria-hidden>·</span>
                  <span>
                    Proposed by{" "}
                    <span className="font-mono">
                      {proposal.created_by_agent}
                    </span>{" "}
                    {formatRelativeTime(proposal.created_at)}
                  </span>
                </span>
              }
              actions={
                <span
                  className={`inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium border ${confidenceClasses(
                    proposal.confidence,
                  )}`}
                >
                  Confidence {formatConfidence(proposal.confidence)}
                </span>
              }
            />
          </div>

          <div className="flex-1 min-h-0 overflow-y-auto px-5 py-4 flex flex-col gap-5">
            {conflicts.length > 0 && proposal.status === "PENDING" ? (
              <ConflictResolver proposalId={proposal.id} conflicts={conflicts} />
            ) : (
              proposal.has_conflict && <ConflictBanner />
            )}

            <ConfidenceRationale
              confidence={proposal.confidence}
              weakest={weakest}
              fieldCount={fields.length}
            />

            {payload.agent_notes && (
              <div className="rounded-r-md border-l-2 border-l-amber-500 bg-amber-50/70 pl-3 pr-4 py-2 text-sm text-amber-900">
                <div className="text-[10px] uppercase tracking-[0.14em] mb-0.5 text-amber-700 font-medium">
                  Agent notes
                </div>
                {payload.agent_notes}
              </div>
            )}

            <DiffView
              proposalFields={fields}
              breakdowns={breakdowns}
              currentGolden={proposal.current_golden}
              stagedDecisions={chatSession.session.staged_decisions}
            />

            <Separator />

            <BrightDataFooter />
          </div>

          <DownstreamActions
            status={proposal.status as "PENDING" | "APPROVED" | "REJECTED"}
          />

          <ReviewActions
            proposalId={proposal.id}
            status={proposal.status as "PENDING" | "APPROVED" | "REJECTED"}
            accountId={proposal.account_id}
            queuePosition={
              currentIndex >= 0
                ? { index: currentIndex, total: queueItems.length }
                : undefined
            }
            prevTarget={prevTarget}
            nextTarget={nextTarget}
          />
        </div>

        <RightPanel kind="chat" defaultOpen>
          <StewardChat initial={chatSession} />
        </RightPanel>
      </div>
    </div>
  );
}

function ConflictBanner() {
  return (
    <div className="rounded-lg border border-red-200 bg-red-50 px-4 py-2.5 text-sm text-red-900 flex items-center gap-2">
      <span className="h-2 w-2 rounded-full bg-red-500 inline-block" />
      <span className="font-medium">Source conflict detected.</span>
      <span className="text-red-700 text-xs">
        Two or more sources disagreed on at least one field. Review
        alternatives below before approving.
      </span>
    </div>
  );
}

function extractName(
  payload: { fields?: Record<string, FieldValue> },
  fallback: string,
): string {
  const nameValue = payload.fields?.name?.value;
  if (typeof nameValue === "string" && nameValue.length > 0) return nameValue;
  return fallback;
}

type DecisionState = "accepted" | "rejected" | "undecided";

function decisionForField(name: string, d: Decisions): DecisionState {
  for (const rf of d.rejected_fields ?? []) {
    if (rf.name === name) return "rejected";
  }
  for (const af of d.accepted_fields ?? []) {
    if (af === name) return "accepted";
  }
  return "undecided";
}

function DiffView({
  proposalFields,
  breakdowns,
  currentGolden,
  stagedDecisions,
}: {
  proposalFields: [string, FieldValue][];
  breakdowns: Record<string, Breakdown>;
  currentGolden?: CurrentGoldenSnapshot;
  stagedDecisions: Decisions;
}) {
  // The current golden record is resolved by DOMAIN on the server, so a
  // pending re-enrichment shows the real before-state. Absent ⇒ first sighting.
  const isNewAccount = !currentGolden;
  // Parse the current golden blob once so we can show it AND tag each proposed
  // field as new vs. an update.
  const currentData: Record<string, unknown> =
    (currentGolden?.data as Record<string, unknown> | undefined) ?? {};

  return (
    <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
      <Card className="p-4 bg-muted/30">
        <header className="flex items-center justify-between mb-3">
          <h3 className="text-[10px] uppercase tracking-[0.14em] text-muted-foreground font-medium">
            Current golden record
          </h3>
          {isNewAccount ? (
            <span className="text-[10px] uppercase tracking-wider text-muted-foreground">
              First sighting
            </span>
          ) : (
            <a
              href={`/accounts/${currentGolden!.id}`}
              className="text-[10px] uppercase tracking-wider text-muted-foreground hover:text-foreground"
            >
              {currentGolden!.field_count} fields · view →
            </a>
          )}
        </header>
        {isNewAccount ? (
          <div className="text-xs text-muted-foreground italic py-6 text-center">
            No record exists for this domain yet.
            <br />
            Approving will create one.
          </div>
        ) : (
          <CurrentGoldenFields data={currentData} />
        )}
      </Card>

      <Card className="p-4 bg-card">
        <header className="flex items-center justify-between mb-3">
          <h3 className="text-[10px] uppercase tracking-[0.14em] text-muted-foreground font-medium">
            Proposed
          </h3>
          <span className="text-[10px] uppercase tracking-wider text-emerald-600 font-medium">
            {proposalFields.length} fields
          </span>
        </header>
        <div className="flex flex-col gap-2.5">
          {proposalFields.map(([name, field]) => (
            <FieldRow
              key={name}
              name={name}
              field={field}
              breakdown={breakdowns[name]}
              isNew={isNewAccount || !(name in currentData)}
              decision={decisionForField(name, stagedDecisions)}
            />
          ))}
        </div>
      </Card>
    </div>
  );
}

// CurrentGoldenFields renders the existing golden record's fields — the
// before-state of the diff. Sorted to line up with the proposed panel.
function CurrentGoldenFields({ data }: { data: Record<string, unknown> }) {
  const entries = Object.entries(data).sort(([a], [b]) => a.localeCompare(b));
  if (entries.length === 0) {
    return (
      <div className="text-xs text-muted-foreground italic py-6 text-center">
        Record exists but has no stored fields yet.
      </div>
    );
  }
  return (
    <dl className="flex flex-col gap-2.5">
      {entries.map(([k, v]) => (
        <div key={k} className="border-l-2 border-l-border pl-3 py-0.5">
          <dt className="text-[10px] uppercase tracking-wider text-muted-foreground font-medium font-mono">
            {k}
          </dt>
          <dd className="text-sm text-foreground mt-0.5 break-words">
            {formatFieldValue(v)}
          </dd>
        </div>
      ))}
    </dl>
  );
}

function FieldRow({
  name,
  field,
  breakdown,
  isNew,
  decision,
}: {
  name: string;
  field: FieldValue;
  breakdown?: Breakdown;
  isNew: boolean;
  decision: DecisionState;
}) {
  // Border tone reflects staged decision; falls back to "new" when undecided.
  let toneClasses = isNew
    ? "border-l-2 border-l-emerald-400 bg-emerald-50/40"
    : "border-l-2 border-l-border";
  if (decision === "accepted") {
    toneClasses = "border-l-2 border-l-emerald-500 bg-emerald-50";
  } else if (decision === "rejected") {
    toneClasses = "border-l-2 border-l-red-400 bg-red-50/60 opacity-70";
  }

  const finalScore = breakdown?.final ?? field.ai_confidence;

  return (
    <div className={`pl-3 py-1.5 rounded-r ${toneClasses}`}>
      <div className="flex items-baseline justify-between gap-3">
        <div className="flex items-center gap-2">
          <DecisionBadge decision={decision} />
          <span className="text-[10px] uppercase tracking-wider text-muted-foreground font-medium font-mono">
            {name}
          </span>
        </div>
        {typeof finalScore === "number" && (
          <span
            className={`text-[10px] font-mono px-1.5 py-0.5 rounded-full border ${confidenceClasses(
              finalScore,
            )}`}
            title="Field confidence (after scoring)"
          >
            {finalScore.toFixed(2)}
          </span>
        )}
      </div>
      <div className="text-sm text-foreground mt-0.5 break-words">
        {formatFieldValue(field.value)}
      </div>
      {breakdown && <FieldScoreBreakdown breakdown={breakdown} />}
      {field.conflict?.alternatives &&
        field.conflict.alternatives.length > 0 && (
          <div className="mt-2 ml-3 pl-3 border-l-2 border-red-300 bg-red-50/50 py-1 text-xs">
            <div className="font-medium text-red-700 uppercase tracking-wider text-[10px]">
              Alternative
            </div>
            {field.conflict.alternatives.map((alt, i) => (
              <div key={i} className="text-red-900 mt-0.5">
                {formatFieldValue(alt.value)}
              </div>
            ))}
          </div>
        )}
      {field.sources && field.sources.length > 0 && (
        <div className="mt-1.5 flex flex-wrap gap-1.5">
          {field.sources.map((s, i) => (
            <SourceChip key={i} source={s} />
          ))}
        </div>
      )}
    </div>
  );
}

function DecisionBadge({ decision }: { decision: DecisionState }) {
  if (decision === "accepted") {
    return (
      <span className="inline-flex items-center justify-center h-4 w-4 rounded-full bg-emerald-500 text-white text-[9px] font-bold">
        ✓
      </span>
    );
  }
  if (decision === "rejected") {
    return (
      <span className="inline-flex items-center justify-center h-4 w-4 rounded-full bg-red-500 text-white text-[9px] font-bold">
        ✗
      </span>
    );
  }
  return (
    <span className="inline-flex items-center justify-center h-4 w-4 rounded-full border border-border text-muted-foreground text-[9px]" />
  );
}

function SourceChip({ source }: { source: Source }) {
  // Provenance: provider + when we scraped it. The scrape time is the §1.3
  // "every fact has provenance" promise made visible — hover shows the URL.
  const scraped =
    typeof source.scraped_at === "string" && source.scraped_at
      ? formatRelativeTime(source.scraped_at)
      : null;
  const content = (
    <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-[10px] bg-muted text-muted-foreground font-medium border border-border">
      <span className="h-1 w-1 rounded-full bg-emerald-500" />
      {providerLabel(source.provider)}
      {scraped && <span className="text-muted-foreground/60">· {scraped}</span>}
    </span>
  );
  if (!source.url) return content;
  return (
    <a
      href={source.url}
      target="_blank"
      rel="noopener noreferrer"
      className="hover:opacity-70 transition-opacity"
      title={`${source.provider} — ${source.url}`}
    >
      {content}
    </a>
  );
}

// --- Explainable confidence ---------------------------------------------

// Breakdown mirrors enrichment.Breakdown (scorer.go). final = ai_self ×
// source_count_multiplier × source_quality × recency_decay, capped at 0.95.
type Breakdown = {
  ai_self: number;
  source_count_multiplier: number;
  source_quality: number;
  recency_decay: number;
  final: number;
};

function parseBreakdowns(raw: unknown): Record<string, Breakdown> {
  if (!raw || typeof raw !== "object") return {};
  return raw as Record<string, Breakdown>;
}

function weakestField(
  breakdowns: Record<string, Breakdown>,
): { name: string; final: number } | null {
  let weakest: { name: string; final: number } | null = null;
  for (const [name, b] of Object.entries(breakdowns)) {
    if (typeof b?.final !== "number") continue;
    if (!weakest || b.final < weakest.final) weakest = { name, final: b.final };
  }
  return weakest;
}

// ConfidenceRationale answers "why this number?" up-front: proposal
// confidence is the MIN of every field's score, so it names the weakest
// field that drags the whole proposal down.
function ConfidenceRationale({
  confidence,
  weakest,
  fieldCount,
}: {
  confidence: number;
  weakest: { name: string; final: number } | null;
  fieldCount: number;
}) {
  return (
    <div className="rounded-lg border border-border bg-muted/30 px-4 py-3">
      <div className="flex items-center gap-2 mb-1.5">
        <span className="text-[10px] uppercase tracking-[0.14em] text-muted-foreground font-medium">
          Why this confidence?
        </span>
        <span
          className={`inline-flex items-center px-2 py-0.5 rounded-full text-xs font-medium border ${confidenceClasses(
            confidence,
          )}`}
        >
          {formatConfidence(confidence)}
        </span>
      </div>
      <p className="text-xs text-muted-foreground leading-snug">
        A proposal is only as strong as its weakest fact, so the score is the{" "}
        <span className="font-medium text-foreground">minimum</span> across all{" "}
        {fieldCount} fields.
        {weakest && (
          <>
            {" "}
            Here it&apos;s driven by{" "}
            <span className="font-mono text-foreground">{weakest.name}</span> at{" "}
            <span className="font-medium text-foreground">
              {weakest.final.toFixed(2)}
            </span>
            .
          </>
        )}{" "}
        Each field scores on AI self-rating × source corroboration × source
        quality × recency — expand any field to see the math.
      </p>
    </div>
  );
}

// FieldScoreBreakdown shows the four multipliers behind a field's final
// score. Native <details> keeps it server-rendered (no client JS).
function FieldScoreBreakdown({ breakdown }: { breakdown: Breakdown }) {
  const factors: { label: string; value: number }[] = [
    { label: "AI self-rating", value: breakdown.ai_self },
    { label: "Source corroboration", value: breakdown.source_count_multiplier },
    { label: "Source quality", value: breakdown.source_quality },
    { label: "Recency", value: breakdown.recency_decay },
  ];
  return (
    <details className="mt-1.5 group">
      <summary className="cursor-pointer text-[10px] uppercase tracking-wider text-muted-foreground hover:text-foreground select-none list-none flex items-center gap-1">
        <span className="transition-transform group-open:rotate-90">▸</span>
        Score breakdown
      </summary>
      <div className="mt-1.5 ml-3 flex flex-col gap-1">
        {factors.map((f) => (
          <div key={f.label} className="flex items-center gap-2">
            <span className="text-[10px] text-muted-foreground w-32 shrink-0">
              {f.label}
            </span>
            <div className="flex-1 h-1.5 rounded-full bg-muted overflow-hidden">
              <div
                className="h-full rounded-full bg-emerald-400"
                style={{ width: `${Math.round(f.value * 100)}%` }}
              />
            </div>
            <span className="text-[10px] font-mono text-muted-foreground w-9 text-right">
              {f.value.toFixed(2)}
            </span>
          </div>
        ))}
        <div className="flex items-center gap-2 pt-0.5 border-t border-border/60 mt-0.5">
          <span className="text-[10px] font-medium text-foreground w-32 shrink-0">
            = Final (×, capped 0.95)
          </span>
          <div className="flex-1" />
          <span className="text-[10px] font-mono font-medium text-foreground w-9 text-right">
            {breakdown.final.toFixed(2)}
          </span>
        </div>
      </div>
    </details>
  );
}
