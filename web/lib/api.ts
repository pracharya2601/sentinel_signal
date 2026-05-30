// Server-side Encore API client.
//
// We instantiate the typed Encore client once and call it from Server
// Components and Server Actions. Browser code never talks to Encore
// directly — that keeps us out of CORS land and means the demo URL
// (NEXT_PUBLIC_… not required) stays simple.

import Client, { Local, enrichment, steward } from "./client";

// SENTINEL_API_URL is the server-side base URL. Falls back to Encore's
// Local constant ("http://localhost:4000") so dev "just works".
const baseURL = process.env.SENTINEL_API_URL ?? Local;

export const api = new Client(baseURL);

// The Encore generator nests types in the `enrichment` namespace. Re-export
// them as plain type aliases so pages can `import { ProposalSummary } from
// "@/lib/api"` without reaching into the generated file.
export type ProposalSummary = enrichment.ProposalSummary;
export type ProposalRecord = enrichment.ProposalRecord;
export type CurrentGoldenSnapshot = enrichment.CurrentGoldenSnapshot;
export type AuditEvent = enrichment.AuditEvent;
export type Payload = enrichment.Payload;
export type FieldValue = enrichment.FieldValue;
export type Source = enrichment.Source;
export type Conflict = enrichment.Conflict;
export type Alternative = enrichment.Alternative;
export type ContactProposal = enrichment.ContactProposal;
export type ApproveResponse = enrichment.ApproveResponse;
export type RejectResponse = enrichment.RejectResponse;
export type EnrichResponse = enrichment.EnrichResponse;
export type TraceStep = enrichment.TraceStep;
export type AccountSummary = enrichment.AccountSummary;
export type AuditLogEntry = enrichment.AuditLogEntry;
export type OverviewMetrics = enrichment.OverviewMetrics;
export type RefreshPolicy = enrichment.RefreshPolicy;
export type RefreshPolicyView = enrichment.RefreshPolicyView;

// Agent Context API + grounded ask (the "Data for Agents" surface).
export type AgentContext = enrichment.AgentContext;
export type ContextFact = enrichment.ContextFact;
export type AskRequest = enrichment.AskRequest;
export type AskResponse = enrichment.AskResponse;

// Real-time change signals.
export type Signal = enrichment.Signal;
export type ListSignalsResponse = enrichment.ListSignalsResponse;
export type AckResponse = enrichment.AckResponse;

// Trust & lineage.
export type AuditExport = enrichment.AuditExport;

// Steward chat surface.
export type SessionRecord = steward.SessionRecord;
export type SessionResponse = steward.SessionResponse;
export type ChatMessage = steward.ChatMessage;
export type ProposalContext = steward.ProposalContext;
export type Decisions = steward.Decisions;
export type ConsoleSessionRecord = steward.ConsoleSessionRecord;
export type PendingAction = steward.PendingAction;
export type PendingItem = steward.PendingItem;
export type AccountRecord = enrichment.AccountRecord;
export type ContactRecord = enrichment.ContactRecord;

// Outbound connections (§4.5) — sinks, push receipts, the push log, and the
// simulated-warehouse mirror.
export type Sink = enrichment.Sink;
export type ListSinksResponse = enrichment.ListSinksResponse;
export type UpdateSinkRequest = enrichment.UpdateSinkRequest;
export type PushResponse = enrichment.PushResponse;
export type Receipt = enrichment.Receipt;
export type OutboundEvent = enrichment.OutboundEvent;
export type MirrorRow = enrichment.MirrorRow;

// Grounded agent chat (the floating "Ask SentinelSignal" surface).
export type ChatTurn = enrichment.ChatTurn;
export type AgentChatRequest = enrichment.AgentChatRequest;
export type AgentChatResponse = enrichment.AgentChatResponse;
export type ChatCitation = enrichment.ChatCitation;
export type AccountRef = enrichment.AccountRef;
