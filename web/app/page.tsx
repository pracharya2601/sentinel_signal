import Link from "next/link";
import { api, type ProposalSummary } from "@/lib/api";
import {
  confidenceClasses,
  formatConfidence,
  formatRelativeTime,
} from "@/lib/format";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { buttonVariants } from "@/components/ui/button";
import { PageHeader } from "@/components/shell/page-header";
import { EnrichPanel } from "@/components/enrich/enrich-panel";
import { ConsolePanel } from "@/components/console/console-panel";
import type { ConsoleSessionRecord } from "@/lib/api";

export const dynamic = "force-dynamic";

export default async function QueuePage() {
  const { proposals } = await api.enrichment.ListProposals();

  // Open (get-or-create) the steward's queue console. Guarded so a console
  // hiccup never blocks the queue from rendering.
  let consoleSession: ConsoleSessionRecord | null = null;
  try {
    consoleSession = await api.steward.OpenConsole();
  } catch {
    consoleSession = null;
  }

  return (
    <div className="flex h-full">
      <div className="flex-1 min-w-0 flex flex-col">
        <div className="shrink-0 px-5 py-3 border-b border-border bg-background">
          <PageHeader
            title="Steward queue"
            meta={
              proposals.length === 1
                ? "1 proposal awaiting review."
                : `${proposals.length} proposals awaiting review.`
            }
          />
        </div>

        <div className="flex-1 min-h-0 overflow-y-auto px-5 py-4 flex flex-col gap-5">
          <EnrichPanel />

          <div className="rounded-lg border border-border bg-card overflow-hidden">
            {proposals.length === 0 ? (
              <EmptyState />
            ) : (
              <Table>
                <TableHeader>
                  <TableRow className="bg-muted/50 hover:bg-muted/50">
                    <TableHead className="w-[40%] text-muted-foreground font-medium h-9">
                      Company
                    </TableHead>
                    <TableHead className="text-muted-foreground font-medium h-9">
                      Confidence
                    </TableHead>
                    <TableHead className="text-muted-foreground font-medium h-9">
                      Flags
                    </TableHead>
                    <TableHead className="text-muted-foreground font-medium h-9">
                      Created
                    </TableHead>
                    <TableHead className="text-right text-muted-foreground font-medium h-9">
                      Action
                    </TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {proposals.map((p) => (
                    <ProposalRow key={p.id} p={p} />
                  ))}
                </TableBody>
              </Table>
            )}
          </div>
        </div>
      </div>

      {consoleSession && <ConsolePanel initial={consoleSession} />}
    </div>
  );
}

function ProposalRow({ p }: { p: ProposalSummary }) {
  return (
    <TableRow className="hover:bg-muted/40">
      <TableCell className="py-2">
        <div className="flex flex-col">
          <span className="font-medium text-foreground text-sm">
            {p.company_name}
          </span>
          <span className="text-xs text-muted-foreground font-mono">
            {p.target_domain}
          </span>
        </div>
      </TableCell>
      <TableCell className="py-2">
        <span
          className={`inline-flex items-center px-2 py-0.5 rounded-full text-xs font-medium border ${confidenceClasses(
            p.confidence,
          )}`}
        >
          {formatConfidence(p.confidence)}
        </span>
      </TableCell>
      <TableCell className="py-2">
        {p.has_conflict ? (
          <span className="inline-flex items-center gap-1.5 text-xs text-red-700 font-medium">
            <span className="h-1.5 w-1.5 rounded-full bg-red-500" />
            Conflict
          </span>
        ) : (
          <span className="text-xs text-muted-foreground">—</span>
        )}
      </TableCell>
      <TableCell className="py-2 text-xs text-muted-foreground">
        {formatRelativeTime(p.created_at)}
      </TableCell>
      <TableCell className="py-2 text-right">
        <Link
          href={`/proposals/${p.id}`}
          className={buttonVariants({ size: "sm", variant: "outline" })}
        >
          Review
        </Link>
      </TableCell>
    </TableRow>
  );
}

function EmptyState() {
  return (
    <div className="flex flex-col items-center justify-center py-14 px-6 text-center">
      <div className="h-11 w-11 rounded-full bg-emerald-100 text-emerald-700 flex items-center justify-center mb-3 text-lg">
        ✓
      </div>
      <h2 className="text-sm font-medium text-foreground">Queue is clear</h2>
      <p className="text-xs text-muted-foreground mt-1 max-w-sm">
        No proposals pending review. New enrichments will appear here when
        agents propose updates.
      </p>
    </div>
  );
}
