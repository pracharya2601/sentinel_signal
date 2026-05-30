// "Powered by Bright Data" attribution badge.
//
// Lists the 5 Bright Data products that participate in a single enrichment
// run. Pure presentation — no data binding. Mounted at the bottom of the
// proposal detail page.

const PRODUCTS = [
  { name: "SERP API", role: "news + signals" },
  { name: "LinkedIn Companies", role: "firmographics" },
  { name: "LinkedIn People", role: "key contacts" },
  { name: "Crunchbase", role: "funding intel" },
  { name: "Web Unlocker", role: "homepage scrape" },
];

export function BrightDataFooter() {
  return (
    <div className="rounded-lg border border-amber-200 bg-amber-50/40 px-5 py-4">
      <div className="flex items-baseline gap-2 mb-2">
        <span className="text-[10px] uppercase tracking-[0.18em] text-amber-700 font-semibold">
          Powered by Bright Data
        </span>
        <span className="text-[10px] text-amber-600">
          5 products in concert per enrichment
        </span>
      </div>
      <div className="flex flex-wrap gap-1.5">
        {PRODUCTS.map((p) => (
          <div
            key={p.name}
            className="inline-flex items-baseline gap-1.5 px-2 py-1 rounded bg-white border border-amber-200 text-xs"
          >
            <span className="font-medium text-amber-900">{p.name}</span>
            <span className="text-[10px] text-amber-600">· {p.role}</span>
          </div>
        ))}
      </div>
    </div>
  );
}
