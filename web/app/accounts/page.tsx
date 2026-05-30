import Link from "next/link";
import { api, type AccountSummary } from "@/lib/api";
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
import { FreshnessBadge } from "@/components/account/freshness-badge";
import { Building2 } from "lucide-react";

export const dynamic = "force-dynamic";

export default async function AccountsPage() {
  const { accounts } = await api.enrichment.ListAccounts();

  return (
    <div className="flex flex-col gap-5 px-5 py-5">
      <PageHeader
        title="Accounts"
        meta={
          accounts.length === 1
            ? "1 golden record."
            : `${accounts.length} golden records — the steward-approved system of record.`
        }
      />

      <div className="rounded-lg border border-border bg-card overflow-hidden">
        {accounts.length === 0 ? (
          <EmptyState />
        ) : (
          <Table>
            <TableHeader>
              <TableRow className="bg-muted/50 hover:bg-muted/50">
                <TableHead className="w-[45%] text-muted-foreground font-medium h-9">
                  Company
                </TableHead>
                <TableHead className="text-muted-foreground font-medium h-9">
                  Fields
                </TableHead>
                <TableHead className="text-muted-foreground font-medium h-9">
                  Contacts
                </TableHead>
                <TableHead className="text-muted-foreground font-medium h-9">
                  Data health
                </TableHead>
                <TableHead className="text-right text-muted-foreground font-medium h-9">
                  Action
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {accounts.map((a) => (
                <AccountRow key={a.id} a={a} />
              ))}
            </TableBody>
          </Table>
        )}
      </div>
    </div>
  );
}

function AccountRow({ a }: { a: AccountSummary }) {
  return (
    <TableRow className="hover:bg-muted/40">
      <TableCell className="py-2">
        <div className="flex items-center gap-2.5">
          <span className="flex items-center justify-center size-7 rounded-md bg-muted text-muted-foreground shrink-0">
            <Building2 className="size-3.5" />
          </span>
          <div className="flex flex-col">
            <span className="font-medium text-foreground text-sm">{a.name}</span>
            <span className="text-xs text-muted-foreground font-mono">
              {a.domain}
            </span>
          </div>
        </div>
      </TableCell>
      <TableCell className="py-2 text-sm text-muted-foreground tabular-nums">
        {a.field_count}
      </TableCell>
      <TableCell className="py-2 text-sm text-muted-foreground tabular-nums">
        {a.contact_count}
      </TableCell>
      <TableCell className="py-2">
        <FreshnessBadge updatedAt={a.updated_at} />
      </TableCell>
      <TableCell className="py-2 text-right">
        <Link
          href={`/accounts/${a.id}`}
          className={buttonVariants({ size: "sm", variant: "outline" })}
        >
          View
        </Link>
      </TableCell>
    </TableRow>
  );
}

function EmptyState() {
  return (
    <div className="flex flex-col items-center justify-center py-14 px-6 text-center">
      <div className="h-11 w-11 rounded-full bg-muted text-muted-foreground flex items-center justify-center mb-3">
        <Building2 className="size-5" />
      </div>
      <h2 className="text-sm font-medium text-foreground">No golden records yet</h2>
      <p className="text-xs text-muted-foreground mt-1 max-w-sm">
        Approve a proposal from the queue to promote it into the system of
        record. Approved accounts appear here.
      </p>
    </div>
  );
}
