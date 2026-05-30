---
name: enterprise-app-shell
description: Tier-2 enterprise app shell pattern for Next.js App Router projects — persistent left sidebar, topbar with search/workspace/user, main content pane, optional right slide-over panel, and sticky action bar. Use whenever building a multi-page tool that needs steady orientation (queues, browsers, detail pages) instead of a hero/marketing layout. Stack assumption: Next.js 16+ App Router, React 19, Tailwind 4, shadcn (neutral/base-nova) with sidebar tokens wired, base-ui primitives, lucide icons. Companion to any SentinelSignal frontend phase.
---

# Enterprise App Shell — Tier 2

This skill encodes the "looks like a real enterprise tool" shell. Pick it up whenever you're building a frontend that has:

- More than one top-level surface (queue + detail + browser + settings)
- A primary "work item" the user iterates through (proposals, tickets, leads, accounts)
- A demo or sales motion where the product has to read as **production**, not prototype

Skip it for: marketing pages, single-screen tools, embedded widgets, and anything whose primary UX is a hero + form.

---

## Anatomy in one diagram

```
┌──────┬──────────────────────────────────────────────────────────┐
│      │  Topbar                                                  │
│      │  brand · breadcrumb           search · workspace · user  │
│ Side ├──────────────────────────────────────────────────────────┤
│ bar  │  Main pane                              ┌──────────────┐ │
│      │  (page content + queue rail)            │  Right pane  │ │
│      │                                         │  (chat/help, │ │
│      │                                         │   collapsible│ │
│      │                                         │   per page)  │ │
│      │                                         └──────────────┘ │
│      ├──────────────────────────────────────────────────────────┤
│      │  Sticky action bar (per-page; only on item-detail pages) │
└──────┴──────────────────────────────────────────────────────────┘
```

Five regions. Each has a fixed responsibility — keep them separate.

| Region | Responsibility | Always present? |
|---|---|---|
| Sidebar | Top-level navigation. Section labels + counts. | Yes |
| Topbar | Brand, breadcrumb, search, workspace, user | Yes |
| Main pane | The page itself (queue table, detail page, browser) | Yes |
| Right pane | Page-scoped slide-out (chat, help, history) | Optional, collapsible |
| Action bar | Per-item commit actions on detail pages | Only on detail pages |

---

## Layout grid (do this exactly)

Use CSS grid on `<body>`. Avoid stacking flexes; they fight you on the right-panel slide-over.

```tsx
// layout.tsx — root
<body className="grid h-svh w-svw grid-cols-[var(--sidebar-w)_1fr] grid-rows-[3rem_1fr] bg-background text-foreground">
  <Sidebar className="row-span-2 border-r border-sidebar-border bg-sidebar" />
  <Topbar  className="border-b border-border bg-background" />
  <main    className="overflow-y-auto">{children}</main>
</body>
```

CSS variable widths (write into `:root` in `globals.css`):

```css
:root {
  --sidebar-w: 14rem;       /* expanded */
  --sidebar-w-collapsed: 3.5rem;
  --rightpane-w: 22rem;     /* right pane when open */
  --actionbar-h: 3.5rem;
}
[data-sidebar="collapsed"] { --sidebar-w: var(--sidebar-w-collapsed); }
```

This means: toggling `data-sidebar` on `<html>` re-flows the whole grid. No JS layout math. No flexbox dance.

---

## Detail-page column anatomy (the one most people get wrong)

The grid above defines the OUTER frame (sidebar | topbar | main). Inside `<main>`, an item-detail page is a **second flex column** with three regions: pinned header, scrolling body, pinned footer (action bar, optionally with a drawer above it). Get this wrong and either the header scrolls away or the action bar floats mid-page.

```
<main className="overflow-y-auto">                   ← OUTER scroll, usually inert on detail pages
  <div className="flex h-full">                      ← row of [rail | center | right panel]
    <QueueRail />                                    ← own sticky header + scrollable list
    <div className="flex-1 min-w-0 flex flex-col">   ← THE column
      ┌─ shrink-0 ──────────────────────────────┐
      │ <PageHeader />  (breadcrumb/title/meta) │ ← pinned top
      └─────────────────────────────────────────┘
      ┌─ flex-1 min-h-0 overflow-y-auto ────────┐
      │  conflict banner                         │
      │  agent notes                             │ ← SCROLL REEL
      │  diff / cards / content                  │
      │  bright data footer                      │
      └─────────────────────────────────────────┘
      ┌─ shrink-0 ──────────────────────────────┐
      │ <FooterDrawer /> (collapsible)          │ ← pinned bottom, expands UP
      ├─────────────────────────────────────────┤
      │ <ActionBar />   (Approve / Reject)      │ ← pinned bottom
      └─────────────────────────────────────────┘
    </div>
    <RightPanel kind="chat" />                       ← own sticky header + scrollable reel
  </div>
</main>
```

Three rules make this work:

1. **`min-h-0` on the scroll body.** Without it, flex children default to `min-height: auto` (= content size). The body then grows past viewport and `overflow-y-auto` never triggers. `flex-1 min-h-0 overflow-y-auto` together — all three or none.
2. **`shrink-0` on header and footer.** Stops the header from shrinking when content is short, and stops the footer (drawer + action bar) from collapsing when the drawer expands.
3. **No `sticky` inside the column.** The pin-effect is achieved by flex layout, not `position: sticky`. If a child component (chat panel, embedded card) carries its own `sticky top-N max-h-[calc(...)]` wrapper from a prior layout, **strip it on adoption** — see Gotchas below.

The outer `<main>` keeps `overflow-y-auto` so non-detail pages (the queue, accounts) still scroll the natural way. Detail pages use `h-full` on the inner row, which makes the outer main scroll inert (content fits the viewport exactly because the inner column does its own scrolling).

## Collapsible footer drawer (sticky-bottom-with-rows)

A common shape on detail pages: a thin pinned bar at the bottom that **expands upward** to reveal rows (downstream side-effects, deploy targets, automation hooks, lineage events). It lives above the action bar in the pinned-footer cluster.

Behavior:

- Collapsed (default): one row, ~36px high. `▴ Label (count)` on the left, status hint on the right. Whole bar is the click target.
- Expanded: rows panel renders ABOVE the bar in flex order — the scroll body (`flex-1`) shrinks to fit. Bar's chevron flips to `▾`.
- Rows panel has its own internal `max-h-56 overflow-y-auto` so it never pushes the action bar off-screen on a short window.

Shape:

```tsx
"use client";
import { useState } from "react";
import { ChevronUp, ChevronDown } from "lucide-react";

export function FooterDrawer({ label, items, status }: {
  label: string;
  items: { name: string; detail?: string; tag?: string }[];
  status?: string;
}) {
  const [expanded, setExpanded] = useState(false);
  return (
    <div className="shrink-0 border-t border-border bg-background">
      {expanded && (
        <ul className="divide-y divide-border max-h-56 overflow-y-auto">
          {items.map((it) => (
            <li key={it.name} className="px-5 py-2.5 text-sm">…</li>
          ))}
        </ul>
      )}
      <button
        type="button"
        onClick={() => setExpanded(v => !v)}
        aria-expanded={expanded}
        className="w-full h-9 px-5 flex items-center justify-between hover:bg-muted/40"
      >
        <span className="flex items-center gap-2">
          {expanded ? <ChevronDown className="size-3.5" /> : <ChevronUp className="size-3.5" />}
          <span className="text-[10px] uppercase tracking-[0.14em] text-muted-foreground">{label}</span>
          <span className="inline-flex items-center justify-center min-w-[1.25rem] h-5 px-1.5 rounded-full text-[10px] bg-muted">{items.length}</span>
        </span>
        {status && <span className="text-[10px] uppercase tracking-wider text-muted-foreground/80">{status}</span>}
      </button>
    </div>
  );
}
```

**Don't:** make this an overlay that floats over the scroll body. It looks dramatic but every interaction (where do clicks go, does the scroll body's last visible row become un-clickable, what does Esc do) gets harder. Flex re-flow is correct.

**Don't:** use multiple stacked drawers. One drawer per pinned-footer cluster. If you need more action groups, escalate to Tier 3 (slide-over drawer or modal).

## Tokens (shadcn neutral / base-nova)

If `components.json` says `"baseColor": "neutral"`, the project already has these variables in `globals.css`. Use them — don't hardcode zinc/slate hex.

| Use case | Token | Notes |
|---|---|---|
| Sidebar surface | `bg-sidebar` | Slightly off-white in light, near-black in dark |
| Sidebar text | `text-sidebar-foreground` | |
| Sidebar item hover | `hover:bg-sidebar-accent` | |
| Sidebar item active | `bg-sidebar-accent text-sidebar-accent-foreground` | |
| Sidebar border | `border-sidebar-border` | |
| Topbar surface | `bg-background` | Same as main pane — borders, not fills, separate them |
| Card surface | `bg-card` | |
| Muted text | `text-muted-foreground` | Captions, timestamps, source chips |
| Destructive (reject) | `text-destructive` / `bg-destructive/10` | |
| Positive (approve) | Reach for emerald-600/700 — neutral theme has no semantic positive | |

**Rule:** never hardcode `bg-zinc-*` once neutral tokens are wired. If you need positive (approve, success), it's the one place you reach outside the palette — use a single emerald shade and stay consistent.

---

## Component contracts

Six components, six files. Keep them headless of business data — they take children and render layout only.

```
components/shell/
  app-shell.tsx        # the grid root + provider for sidebar state
  sidebar.tsx          # nav + section labels + collapse toggle
  sidebar-item.tsx     # one nav row (icon + label + optional badge)
  topbar.tsx           # left slot + spacer + right slot
  page-header.tsx      # breadcrumb + title + meta + actions row
  action-bar.tsx       # sticky bottom; left meta + right action cluster
  queue-rail.tsx       # narrow item list with prev/next + n-of-m
  right-panel.tsx      # collapsible right slide-out
```

### Sidebar item

```tsx
type Props = {
  href: string;
  icon: LucideIcon;
  label: string;
  count?: number;      // shows a small count badge
  disabled?: boolean;  // greyed coming-soon teaser items
  exact?: boolean;     // path match strategy
};
```

A disabled item gets `aria-disabled` + `cursor-not-allowed` + reduced opacity + a tiny "soon" pill if you want. Do NOT navigate.

### Action bar

```tsx
type Props = {
  left?: ReactNode;        // status/meta (e.g. "3 of 12")
  primary: {
    label: string;
    onClick: () => void;
    kbd?: string;          // "A" — renders a <kbd> hint
    loading?: boolean;
    variant?: "approve" | "default";
  };
  secondary?: {
    label: string;
    onClick: () => void;
    kbd?: string;
    variant?: "reject" | "default";
  };
  navigate?: {
    prev?: () => void;     // shows ← Prev
    next?: () => void;     // shows Next →
  };
};
```

The bar pins to the bottom of the detail-page column as a real flex footer with `shrink-0`. **Do not** use `sticky bottom-0` + bleed margins (`-mx-N mt-N`) — that pattern was for a single scrolling pane, and breaks the moment you add a footer drawer above the bar.

```tsx
<div
  className="shrink-0 border-t border-border bg-background/95 backdrop-blur px-5 flex items-center justify-between gap-3"
  style={{ height: "var(--actionbar-h)" }}
>
  …
</div>
```

### Queue rail

The queue rail is the rail that turns "navigate back to list, click next item" into "press J". Two layout modes:

- **Inline** (Tier 2 default): rail is the leftmost column of the detail page, ~14rem wide, scrollable. Detail content uses the rest.
- **Floating** (Tier 3): rail is a fly-out from the sidebar; detail uses full width.

Default to inline — it's what people picture when they say "Linear-style triage."

```tsx
<aside className="hidden xl:flex flex-col w-56 shrink-0 border-r border-border overflow-y-auto">
  <header className="px-3 py-2 text-xs font-medium text-muted-foreground">
    Queue · {total} pending
  </header>
  {items.map(item => (
    <QueueRailItem key={item.id} item={item} active={item.id === currentId} />
  ))}
</aside>
```

`xl:` breakpoint hides it on narrow screens — keeps mobile usable.

---

## Density rules

Enterprise tools tolerate **more density** than consumer products. Defaults to apply:

| Element | Loose (default shadcn) | Dense (use this) |
|---|---|---|
| Table row | `py-4` | `py-2` |
| Card padding | `p-6` | `p-4` (header) / `p-5` (body) |
| Section gap | `gap-8` | `gap-6` or `gap-5` |
| Page horizontal pad | `px-6` | `px-5` (`px-4` if rail is showing) |
| Heading size | `text-3xl` | `text-xl` to `text-2xl` |
| Body text | `text-base` | `text-sm` |
| Caption | `text-sm text-muted-foreground` | `text-xs text-muted-foreground` |
| Mono micro-labels | `text-xs uppercase tracking-wider` | Keep — looks great enterprise |

The rule: a steward should fit **8–12 queue rows** on a 13" laptop without scrolling.

---

## Keyboard shortcuts

Tier 2 ships with a minimal shortcut layer. Don't build a full command palette unless you're going Tier 3.

| Key | Action | Where |
|---|---|---|
| `j` / `k` | Next / prev item | Queue + detail with rail |
| `a` | Primary action (Approve/Submit) | Detail with action bar |
| `r` | Secondary action (Reject) | Detail with action bar |
| `⌘K` / `Ctrl+K` | Open search/palette (Tier 3 only — Tier 2 just focuses search input) | Anywhere |
| `?` | Show shortcut help | Anywhere |
| `Esc` | Close right panel / drawer | Anywhere |

Implement with a single `useKeyboard` hook listening on `document`, scoped to a context (`<KeyScope>`) so the proposal detail can register `a`/`r` and the queue page can't accidentally fire them.

```tsx
useKeyboard({
  a: () => primary.onClick(),
  r: () => secondary?.onClick(),
  j: () => navigate?.next?.(),
  k: () => navigate?.prev?.(),
}, { enabled: !isTyping });
```

`isTyping` = focus is on `<input>` or `<textarea>`. Never fire shortcuts when typing.

---

## Right panel collapse

Two states: open (page is `[1fr_var(--rightpane-w)]`), closed (`1fr`). Persist the per-page choice in `localStorage` keyed by page kind, so a steward who closes it once stays closed.

```tsx
const [open, setOpen] = useState(() =>
  typeof window === "undefined" ? true : localStorage.getItem(`rp:${kind}`) !== "0"
);
useEffect(() => { localStorage.setItem(`rp:${kind}`, open ? "1" : "0"); }, [open, kind]);
```

When closed, render a thin vertical tab on the right edge with the panel's icon (chat bubble, history clock) — click to reopen. Don't unmount the panel on close — preserves chat scroll position.

---

## Feedback (toasts, optimistic state)

Don't ship a heavy toast library at Tier 2. The minimal viable pattern:

1. Approve/reject buttons use `useTransition` + `isPending`.
2. On success, set a 2.5s `flash` state that renders a tiny banner top-right of the main pane:
   ```
   ✓ Stripe approved · undo
   ```
3. The `undo` link is a 5-second window that POSTs a revert. After 5s it disappears.

If you're integrating an existing toast (e.g. `sonner`), match the same shape — "primary action succeeded + undo + auto-dismiss."

---

## Greyed nav items (the coming-soon teaser pattern)

When the product has a wedge demo but the broader vision is the pitch, render unimplemented sections as **greyed but visible** items in the sidebar. This is intentional — judges and prospects see the platform shape without you having to verbally narrate.

```tsx
<SidebarItem
  href="#"
  icon={LayersIcon}
  label="Sources"
  disabled
  rightAdornment={<span className="text-[10px] uppercase tracking-wider text-muted-foreground">soon</span>}
/>
```

Don't grey out the items you actually ship — that defeats the purpose. Greyed items = roadmap; live items = today.

---

## Stack assumptions and gotchas

- **Next.js 16 App Router** — the `params` prop is a Promise. Awaiting it inside async server components is required.
- **shadcn `base-nova` style** — buttons use `base-ui/react/button`, not shadcn's vanilla. Don't `import { Button } from "@radix-ui/..."`.
- **Tailwind 4** — the `@theme inline { ... }` block in `globals.css` is where you add layout variables (`--sidebar-w` etc). Don't edit `tailwind.config.ts` (there isn't one in v4 setups).
- **No `useState` in server components** — sidebar collapse state must live in a small client wrapper. Put the client wrapper at `<body>` level by extracting `<AppShell>` as a client component and importing it from the server `layout.tsx`.
- **Hydration mismatch from `localStorage`** — sidebar collapse state read from storage will diverge from SSR. Render the initial server pass with the default state, then sync after `useEffect`. Don't read `localStorage` during render.
- **`lucide-react` 1.x** — icon imports are `import { ChevronLeft } from "lucide-react"`. Keep icons at `size-4` inside sidebar items.
- **The `min-h-0` requirement on flex scroll bodies.** Flexbox default is `min-height: auto` = content size. A `flex-1 overflow-y-auto` child grows to content, the overflow never triggers, and the page scrolls instead of the inner pane. The fix is always the same triple: `flex-1 min-h-0 overflow-y-auto`. Same with `min-w-0` on horizontal flex children that contain potentially overflowing text or `truncate`.
- **Strip inner `sticky` wrappers when adopting an existing component into a shell-positioned slot.** A chat panel, comment thread, or card-stack written before the shell existed often carries its own `sticky top-N max-h-[calc(100vh-N)] bg-white border rounded-lg` wrapper. Inside `<RightPanel>` (or any shell slot), that double-sticky fights the shell's flex column — the inner thing scrolls with the page instead of pinning. The recipe: convert the outer `<aside>` to a plain `<div className="flex flex-col h-full min-h-0 overflow-hidden">`, mark its header `shrink-0`, mark its content `flex-1 min-h-0 overflow-y-auto`, mark its composer/footer `shrink-0`. Drop the rounded-lg / border / bg — the shell slot provides those.
- **Don't `sticky bottom-0` inside a flex column.** Sticky needs a scroll container; in a non-scrolling flex column it acts like `position: relative` and stops being useful the moment you add a footer drawer above it. Make pinned footers real flex children (`shrink-0`).

---

## Migration recipe (existing Next.js app → Tier 2 shell)

When applied to an existing app, work in this order:

1. **Inventory the routes.** List top-level routes. They become sidebar sections. Demote anything that isn't a top-level concept (e.g. `/proposals/[id]` is a detail of `/`, not a section).
2. **Verify shadcn tokens.** Open `globals.css`. If you don't see `--sidebar` and friends, install the shadcn sidebar primitive: `pnpm dlx shadcn@latest add sidebar`. (Skip this if tokens are already wired — your `components.json` setup likely added them.)
3. **Create `components/shell/`** with the seven files listed above. Start them as inert skeletons (no business data).
4. **Rewrite `app/layout.tsx`** to use `<AppShell>` instead of `<TopNav>`. Keep brand string + user chip; everything else relocates.
5. **Refactor the queue page** to use the new density tokens. Don't restructure data — just classes.
6. **Refactor a detail page** to use `<PageHeader>` + `<QueueRail>` + `<ActionBar>` + `<RightPanel>`. The old layout grid (`lg:grid-cols-[1fr_22rem]`) is replaced by the rail + main + right-panel grid.
7. **Wire keyboard shortcuts.** Start with `j`/`k`/`a`/`r` on detail pages.
8. **Audit copy.** Kill placeholder copy ("coming Saturday", "TBD"). Replace with terse, finished sentences or hide the section entirely.
9. **Run `pnpm dev`** and test the demo flow click-by-click. Then test it from `j`/`k`/`a`/`r`. Both must work.

---

## When to escalate to Tier 3

Stay at Tier 2 unless the user explicitly asks for one of these:

- Slide-over drawer for the right panel (not a column — overlays main)
- Command palette with object-jump and tool-invocation
- Multi-pane bulk operations (select N proposals, batch approve)
- Optimistic state with rollback animations
- Theme switcher (dark mode toggle, not just dark mode support)

Each of those is a half-day. Tier 2 should be a half-day total.

---

## Anti-patterns (don't do these)

- **Don't put navigation inside a sticky header band that scrolls with content.** Sidebar is fixed; topbar is fixed; only main scrolls.
- **Don't use a centered `max-w-7xl` inside the main pane.** The sidebar already provides horizontal anchoring. Centered content inside the shell looks small and amateur.
- **Don't add a footer.** Enterprise tools don't have marketing footers. Version info goes in the bottom of the sidebar or a tiny chip in the topbar.
- **Don't animate the sidebar collapse.** A clean `transition-[grid-template-columns] duration-150` on `<body>` is enough. Spring animations on layout grids cause layout thrash.
- **Don't expose every secondary action.** Detail pages should have exactly two primary actions (e.g. Approve/Reject) and everything else in a `...` menu.
- **Don't show empty-state copy that references future work.** "Coming Saturday" is a tell.
- **Don't make the page header float over content with `sticky top-0`.** On a detail page it lives in the column's `shrink-0` slot — the layout pins it for free. `sticky` here only adds a backdrop-blur the design doesn't need.
- **Don't stack two collapsible drawers in the pinned footer.** One drawer per cluster. If you need more action groups, escalate to Tier 3 (slide-over) instead.
- **Don't overlay-expand the footer drawer over the scroll body.** Flex re-flow (rows panel above the bar, scroll body shrinks) is correct. Overlays make click targets ambiguous and Esc-handling fiddly.

---

## Reference: file tree this skill produces

```
app/
  layout.tsx                       # root — imports <AppShell>
  page.tsx                         # queue (uses new density tokens)
  [item]/[id]/page.tsx             # detail (uses rail + action bar + right panel)
components/
  shell/
    app-shell.tsx                  # client; grid + sidebar state context
    sidebar.tsx
    sidebar-item.tsx
    topbar.tsx
    page-header.tsx
    action-bar.tsx
    queue-rail.tsx
    right-panel.tsx
    footer-drawer.tsx              # optional — collapsible bottom drawer (downstream actions, etc.)
  hooks/
    use-keyboard.ts
globals.css                        # + --sidebar-w, --rightpane-w, --actionbar-h
```

If you're applying this skill to SentinelSignal specifically, the sidebar sections are:

- Queue (active, pending count badge)
- Accounts (active, links to `/accounts/[id]`)
- Audit log (greyed)
- Sources (greyed — Bright Data integrations teaser)
- Settings (greyed — MCP tools teaser)

Greyed items are the coming-soon teaser. Don't remove them — they ARE the pitch.
