import { api, type AccountSummary } from "@/lib/api";
import { PageHeader } from "@/components/shell/page-header";
import { AskConsole } from "@/components/ask/ask-console";
import { BrightDataFooter } from "@/components/proposal/brightdata-footer";
import { Bot } from "lucide-react";

export const dynamic = "force-dynamic";

export default async function AskPage() {
  let accounts: AccountSummary[] = [];
  try {
    const res = await api.enrichment.ListAccounts();
    accounts = res.accounts;
  } catch {
    accounts = [];
  }

  return (
    <div className="flex flex-col gap-5 px-5 py-5">
      <PageHeader
        title={
          <span className="flex items-center gap-2">
            Agent context
            <span className="text-[10px] uppercase tracking-[0.18em] text-emerald-700 font-semibold bg-emerald-50 border border-emerald-200 rounded px-2 py-0.5">
              Data for agents
            </span>
          </span>
        }
        meta="Ask a question; get an answer grounded only in the governed record — cited, freshness-aware, and honest when it doesn't know. The same context an AI agent recalls instead of guessing off the open web."
      />

      {accounts.length === 0 ? (
        <div className="rounded-lg border border-dashed border-border px-4 py-10 text-center text-sm text-muted-foreground">
          No governed records yet. Enrich and approve a company first, then ask
          about it here.
        </div>
      ) : (
        <AskConsole accounts={accounts} />
      )}

      {/* Why this matters */}
      <section className="grid grid-cols-1 md:grid-cols-3 gap-3">
        <Pillar
          title="Recall, don't hallucinate"
          body="The agent reads verified, steward-approved facts — not whatever the open web says today."
        />
        <Pillar
          title="Cite every claim"
          body="Each answer carries the exact fields it used and the Bright Data sources behind them."
        />
        <Pillar
          title="Refuse cleanly"
          body="No governed record, or facts don't cover the question? It says so — it doesn't fill the gap with a guess."
        />
      </section>

      <BrightDataFooter />
    </div>
  );
}

function Pillar({ title, body }: { title: string; body: string }) {
  return (
    <div className="rounded-lg border border-border bg-card p-3">
      <div className="flex items-center gap-1.5 mb-1">
        <Bot className="size-3.5 text-emerald-600" />
        <h3 className="text-xs font-medium text-foreground">{title}</h3>
      </div>
      <p className="text-[11px] text-muted-foreground leading-snug">{body}</p>
    </div>
  );
}
