"use client";

// Approve / Reject control surface for the proposal detail page.
//
// PENDING proposals render via the Tier-2 <ActionBar> — sticky at the
// bottom of the main pane, primary=Approve (A), secondary=Reject (R),
// j/k step the queue rail. The bar itself owns the keyboard shortcut
// registration via useKeyboard.
//
// Already-reviewed proposals render an inline status row instead — there
// is nothing to commit, so no sticky bar.
//
// The server actions themselves are unchanged (see lib/actions.ts).

import { useTransition } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import { approveProposal, rejectProposal } from "@/lib/actions";
import { ActionBar } from "@/components/shell/action-bar";

type Status = "PENDING" | "APPROVED" | "REJECTED";

type NavTarget = {
  id: string;
  domain: string;
} | null;

export function ReviewActions({
  proposalId,
  status,
  accountId,
  queuePosition,
  prevTarget,
  nextTarget,
}: {
  proposalId: string;
  status: Status;
  accountId?: string;
  queuePosition?: { index: number; total: number };
  prevTarget?: NavTarget;
  nextTarget?: NavTarget;
}) {
  const router = useRouter();
  const [isPending, startTransition] = useTransition();

  if (status !== "PENDING") {
    return (
      <div
        className="shrink-0 border-t border-border bg-background/95 backdrop-blur px-5 flex items-center gap-3"
        style={{ height: "var(--actionbar-h)" }}
      >
        <span
          className={`inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium border ${
            status === "APPROVED"
              ? "bg-emerald-50 text-emerald-700 border-emerald-200"
              : "bg-muted text-muted-foreground border-border"
          }`}
        >
          {status}
        </span>
        {status === "APPROVED" && accountId ? (
          <Link
            href={`/accounts/${accountId}`}
            className="text-sm font-medium text-emerald-700 hover:text-emerald-900 underline-offset-2 hover:underline"
          >
            View golden record →
          </Link>
        ) : (
          <span className="text-sm text-muted-foreground">
            This proposal has already been reviewed.
          </span>
        )}
      </div>
    );
  }

  const approve = () =>
    startTransition(async () => {
      await approveProposal(proposalId);
      router.push("/");
    });

  const reject = () =>
    startTransition(async () => {
      await rejectProposal(proposalId);
      router.push("/");
    });

  const goPrev = prevTarget
    ? () => router.push(`/proposals/${prevTarget.id}`)
    : undefined;
  const goNext = nextTarget
    ? () => router.push(`/proposals/${nextTarget.id}`)
    : undefined;

  return (
    <ActionBar
      left={
        queuePosition ? (
          <span>
            <span className="font-mono">
              {queuePosition.index + 1}
            </span>{" "}
            of <span className="font-mono">{queuePosition.total}</span> pending
          </span>
        ) : undefined
      }
      primary={{
        label: "Approve",
        onClick: approve,
        kbd: "a",
        loading: isPending,
        variant: "approve",
      }}
      secondary={{
        label: "Reject",
        onClick: reject,
        kbd: "r",
        loading: isPending,
        variant: "reject",
      }}
      navigate={{ prev: goPrev, next: goNext }}
    />
  );
}
