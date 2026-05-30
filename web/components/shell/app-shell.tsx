"use client";

// AppShell — Tier-2 grid root.
//
// The server <RootLayout> renders <AppShell><PageChildren/></AppShell>.
// Everything inside the shell except <main> stays fixed; only <main>
// scrolls. Sidebar collapse state lives here via context and is mirrored
// to <html data-sidebar="…"> so the CSS variable in :root reflows the
// grid without any JS layout math.

import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import { Sidebar } from "./sidebar";
import { Topbar } from "./topbar";
import { AgentChat } from "@/components/agent/agent-chat";

type SidebarState = {
  collapsed: boolean;
  toggle: () => void;
};

const SidebarStateCtx = createContext<SidebarState | null>(null);

export function useSidebar(): SidebarState {
  const ctx = useContext(SidebarStateCtx);
  if (!ctx) throw new Error("useSidebar must be used within <AppShell>");
  return ctx;
}

export function AppShell({
  pendingCount,
  children,
}: {
  pendingCount?: number;
  children: ReactNode;
}) {
  // Initial render must match SSR: start expanded, then sync from
  // localStorage on the client after mount.
  const [collapsed, setCollapsed] = useState(false);

  useEffect(() => {
    // Hydrate from localStorage post-mount. SSR can't read it, so the
    // first paint matches the default; this triggers exactly one extra
    // render to reconcile. The set-state-in-effect lint is the
    // documented pattern for storage-backed UI state at hydration.
    const stored = localStorage.getItem("shell:sidebar");
    // eslint-disable-next-line react-hooks/set-state-in-effect
    if (stored === "collapsed") setCollapsed(true);
  }, []);

  useEffect(() => {
    document.documentElement.dataset.sidebar = collapsed
      ? "collapsed"
      : "expanded";
    localStorage.setItem(
      "shell:sidebar",
      collapsed ? "collapsed" : "expanded",
    );
  }, [collapsed]);

  const toggle = useCallback(() => setCollapsed((v) => !v), []);
  const value = useMemo(() => ({ collapsed, toggle }), [collapsed, toggle]);

  return (
    <SidebarStateCtx.Provider value={value}>
      <div
        className="grid h-svh w-svw bg-background text-foreground transition-[grid-template-columns] duration-150"
        style={{
          gridTemplateColumns: "var(--sidebar-w) 1fr",
          gridTemplateRows: "3rem 1fr",
        }}
      >
        <Sidebar
          className="row-span-2 border-r border-sidebar-border bg-sidebar"
          pendingCount={pendingCount}
        />
        <Topbar className="border-b border-border bg-background" />
        <main className="overflow-y-auto min-w-0">{children}</main>
      </div>
      <AgentChat />
    </SidebarStateCtx.Provider>
  );
}
