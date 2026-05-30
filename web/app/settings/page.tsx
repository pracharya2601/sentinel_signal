import { api, type RefreshPolicyView } from "@/lib/api";
import { PageHeader } from "@/components/shell/page-header";
import { RefreshPolicyEditor } from "@/components/settings/refresh-policy-editor";

export const dynamic = "force-dynamic";

// Settings → the data-refresh control plane. This is where the "how do you
// scale scraping to millions?" answer becomes configurable, not just spoken:
// scope, change signals, the TTL floor, and a daily budget the scheduler
// (v2) would spend on the highest-priority due accounts first.
export default async function SettingsPage() {
  const view: RefreshPolicyView = await api.enrichment.GetRefreshPolicy();

  return (
    <div className="flex flex-col gap-5 px-5 py-5">
      <PageHeader
        title="Refresh policy"
        meta="Control how the system of record stays fresh — which accounts are in scope, what change signals trigger a re-verification, and the budget it runs within. We never sweep the whole CRM; we refresh what matters, when the world says it changed."
      />
      <RefreshPolicyEditor initial={view} />
    </div>
  );
}
