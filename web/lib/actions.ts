"use server";

// Server Actions for proposal review mutations.
//
// Called from Client Components (the approve/reject buttons on the detail
// page). Running on the server means the Encore client talks to localhost
// directly with no CORS worry. revalidatePath nukes the queue cache so the
// list page reflects the new state on next render.

import { revalidatePath } from "next/cache";
import { redirect } from "next/navigation";
import { api } from "./api";

export async function approveProposal(id: string) {
  const res = await api.enrichment.ApproveProposal(id, emptyApproveBody());
  revalidatePath("/");
  revalidatePath(`/proposals/${id}`);
  return res;
}

// approveWithResolutions approves a proposal after the steward picks a winning
// value for each conflicted field. `resolutions` maps field name → the chosen
// alternative index (omit a field to keep its primary value). The backend
// swaps the chosen alternative into the golden record and clears the conflict
// (see golden.go::filterPayloadByDecisions). Returns the ApproveResponse so
// the caller can navigate to the freshly-merged golden record.
export async function approveWithResolutions(
  id: string,
  resolutions: Record<string, number>,
  reason?: string,
) {
  const body = emptyApproveBody();
  body.decisions.conflict_resolutions = resolutions;
  body.decisions.steward_reason =
    reason || "Resolved source conflict during steward review.";
  const res = await api.enrichment.ApproveProposal(id, body);
  revalidatePath("/");
  revalidatePath(`/proposals/${id}`);
  return res;
}

export async function rejectProposal(id: string) {
  const res = await api.enrichment.RejectProposal(id, { reason: "" });
  revalidatePath("/");
  revalidatePath(`/proposals/${id}`);
  return res;
}

// approveAndReturn is the form-action variant — used when the button posts
// a form. After commit, redirect back to the queue so the steward sees the
// list update without needing a manual nav.
export async function approveAndReturn(id: string) {
  await api.enrichment.ApproveProposal(id, emptyApproveBody());
  revalidatePath("/");
  redirect("/");
}

export async function rejectAndReturn(id: string) {
  await api.enrichment.RejectProposal(id, { reason: "" });
  revalidatePath("/");
  redirect("/");
}

// emptyApproveBody builds the legacy "accept all" body shape. The Encore
// client generator marks every field required even when the Go side
// treats empty/zero as "no selective decisions" — so we have to supply
// the structure explicitly.
function emptyApproveBody(): import("./client").enrichment.ApproveRequest {
  return {
    decisions: {
      accepted_fields: [],
      rejected_fields: [],
      conflict_resolutions: {},
      accepted_contacts: [],
      rejected_contacts: [],
      steward_reason: "",
    },
  };
}

// -----------------------------------------------------------------------------
// Steward chat
// -----------------------------------------------------------------------------

export async function openChatSession(proposalId: string) {
  return await api.steward.OpenSession(proposalId);
}

export async function reEnrichDomain(domain: string) {
  const res = await api.enrichment.Enrich({ domain });
  revalidatePath("/");
  return res;
}

// enrichWithTrace powers the live "Enrich a company" panel on the queue. It
// runs the full agent loop and returns the proposal handle plus the real
// step-by-step Bright Data trace the panel replays. Same Enrich endpoint as
// reEnrichDomain — this variant just keeps the (trace-carrying) response.
export async function enrichWithTrace(domain: string) {
  const clean = domain.trim().toLowerCase().replace(/^https?:\/\//, "").replace(/\/$/, "");
  if (!clean) throw new Error("domain is required");
  const res = await api.enrichment.Enrich({ domain: clean });
  revalidatePath("/");
  return res;
}

// -----------------------------------------------------------------------------
// Queue console (queue-level steward chat with stage-then-confirm bulk actions)
// -----------------------------------------------------------------------------

export async function openConsole() {
  return await api.steward.OpenConsole();
}

export async function sendConsoleMessage(sessionId: string, text: string) {
  return await api.steward.SendConsoleMessage(sessionId, { text });
}

export async function confirmConsoleAction(sessionId: string) {
  const res = await api.steward.ConfirmConsoleAction(sessionId);
  // The bulk action mutated the queue — bust the list + layout badge cache.
  revalidatePath("/");
  return res;
}

export async function cancelConsoleAction(sessionId: string) {
  return await api.steward.CancelConsoleAction(sessionId);
}

export async function sendChatMessage(sessionId: string, text: string) {
  const res = await api.steward.SendMessage(sessionId, { text });
  // Decisions or status might have changed; bust the proposal cache.
  revalidatePath(`/proposals/${res.proposal.proposal_id}`);
  revalidatePath("/");
  return res;
}

// saveRefreshPolicy persists the steward's data-freshness policy and returns
// the recomputed view (live + projected stats).
export async function saveRefreshPolicy(
  policy: import("./client").enrichment.RefreshPolicy,
) {
  const res = await api.enrichment.UpdateRefreshPolicy(policy);
  revalidatePath("/settings");
  return res;
}

// -----------------------------------------------------------------------------
// Agent Context API — grounded ask
// -----------------------------------------------------------------------------

// askGrounded runs a question against a company's GOVERNED context only. The
// backend recalls the golden record + provenance and constrains gpt-4o to
// those facts — it cites what it used and refuses when the record is missing
// or the facts don't cover the question. This is the "Data for Agents" demo.
export async function askGrounded(domain: string, question: string) {
  const clean = domain.trim().toLowerCase().replace(/^https?:\/\//, "").replace(/\/$/, "");
  if (!clean) throw new Error("pick a company first");
  if (!question.trim()) throw new Error("ask a question");
  return await api.enrichment.Ask({ domain: clean, question: question.trim() });
}

// -----------------------------------------------------------------------------
// Change signals
// -----------------------------------------------------------------------------

// ackSignal marks a signal acknowledged — the steward closing the loop on a
// triggered action.
export async function ackSignal(id: string) {
  const res = await api.enrichment.AckSignal(id);
  revalidatePath("/signals");
  return res;
}

// -----------------------------------------------------------------------------
// Audit export
// -----------------------------------------------------------------------------

// exportAudit returns the full, integrity-hashed audit snapshot for download.
export async function exportAudit() {
  return await api.enrichment.ExportAudit();
}
