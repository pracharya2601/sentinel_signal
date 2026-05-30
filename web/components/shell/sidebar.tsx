"use client";

// Sidebar — left rail with brand stamp, section nav, collapse toggle.
//
// Nav items are stable for SentinelSignal today; the Audit/Sources/Settings
// rows render disabled as "coming soon".

import Link from "next/link";
import {
  LayoutDashboard,
  Inbox,
  Building2,
  History,
  Layers,
  Settings,
  Bot,
  Radio,
  PanelLeftClose,
  PanelLeftOpen,
} from "lucide-react";
import { cn } from "@/lib/utils";
import { SidebarItem } from "./sidebar-item";
import { useSidebar } from "./app-shell";

export function Sidebar({
  className,
  pendingCount,
}: {
  className?: string;
  pendingCount?: number;
}) {
  const { collapsed, toggle } = useSidebar();

  return (
    <aside
      className={cn(
        "flex flex-col text-sidebar-foreground overflow-hidden",
        className,
      )}
    >
      <div className="h-12 px-3 flex items-center border-b border-sidebar-border">
        <Link
          href="/"
          className="flex items-baseline gap-2 group min-w-0"
          aria-label="SentinelSignal home"
        >
          <span className="text-sm font-semibold tracking-tight text-sidebar-foreground group-hover:opacity-80 transition-opacity">
            SentinelSignal
          </span>
        </Link>
      </div>

      <nav className="flex-1 overflow-y-auto py-2 px-2 flex flex-col gap-0.5">
        <SidebarItem href="/overview" icon={LayoutDashboard} label="Overview" />
        <SidebarItem
          href="/"
          icon={Inbox}
          label="Queue"
          count={pendingCount}
          exact
        />
        <SidebarItem href="/accounts" icon={Building2} label="Accounts" />
        <SidebarItem href="/ask" icon={Bot} label="Agent context" />
        <SidebarItem href="/signals" icon={Radio} label="Signals" />
        <SidebarItem href="/audit" icon={History} label="Audit log" />
        <SidebarItem href="/sources" icon={Layers} label="Sources" />
        <SidebarItem href="/settings" icon={Settings} label="Settings" />
      </nav>

      <div className="border-t border-sidebar-border px-2 py-2 flex items-center justify-between text-[10px] text-muted-foreground">
        {!collapsed && <span className="font-mono pl-1">v0.1.0</span>}
        <button
          type="button"
          onClick={toggle}
          className="ml-auto inline-flex items-center justify-center h-7 w-7 rounded-md hover:bg-sidebar-accent hover:text-sidebar-accent-foreground transition-colors"
          aria-label={collapsed ? "Expand sidebar" : "Collapse sidebar"}
          title={collapsed ? "Expand" : "Collapse"}
        >
          {collapsed ? (
            <PanelLeftOpen className="size-4" />
          ) : (
            <PanelLeftClose className="size-4" />
          )}
        </button>
      </div>
    </aside>
  );
}
