"use client";

// "Re-enrich" button on the golden record page — kicks off a fresh
// enrichment of the same domain and redirects the steward to the new
// proposal. Used to demonstrate the drift story: golden may be stale, so
// you can trigger a new agent run and review what changed.

import { useTransition } from "react";
import { useRouter } from "next/navigation";
import { reEnrichDomain } from "@/lib/actions";

export function ReEnrichButton({ domain }: { domain: string }) {
  const router = useRouter();
  const [isPending, startTransition] = useTransition();
  return (
    <button
      disabled={isPending}
      onClick={() =>
        startTransition(async () => {
          const res = await reEnrichDomain(domain);
          router.push(`/proposals/${res.proposal_id}`);
        })
      }
      className="text-xs px-3 py-1.5 rounded-md border border-emerald-300 bg-emerald-50 text-emerald-900 font-medium hover:bg-emerald-100 transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
    >
      {isPending ? "Re-enriching…" : "Re-enrich →"}
    </button>
  );
}
