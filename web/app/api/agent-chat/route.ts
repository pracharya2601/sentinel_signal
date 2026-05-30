// Route-handler bridge for the floating agent chat.
//
// The chat widget is a client component, but the Encore client lives
// server-side (lib/api). This handler is the thin bridge: it forwards the
// browser's POST to enrichment.AgentChat and returns the grounded reply.
// Keeps the backend URL/credentials server-side, same pattern as the rest
// of the app's data access.

import { api } from "@/lib/api";
import type { ChatTurn } from "@/lib/api";

export async function POST(req: Request) {
  try {
    const { question, history } = (await req.json()) as {
      question?: string;
      history?: ChatTurn[];
    };
    if (!question || !question.trim()) {
      return Response.json({ error: "question is required" }, { status: 400 });
    }
    const res = await api.enrichment.AgentChat({
      question,
      history: history ?? [],
    });
    return Response.json(res);
  } catch (e) {
    return Response.json(
      { error: e instanceof Error ? e.message : "agent chat failed" },
      { status: 500 },
    );
  }
}
