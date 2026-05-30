"use client";

// SidebarItem — one nav row.
//
// Active/inactive driven by current pathname. Disabled items render with
// reduced opacity, a "soon" pill, and refuse to navigate — those are the
// coming-soon rows.

import Link from "next/link";
import { usePathname } from "next/navigation";
import type { ComponentType, SVGProps } from "react";
import { cn } from "@/lib/utils";
import { useSidebar } from "./app-shell";

type LucideIcon = ComponentType<SVGProps<SVGSVGElement> & { size?: number }>;

type Props = {
  href: string;
  icon: LucideIcon;
  label: string;
  count?: number;
  disabled?: boolean;
  exact?: boolean;
  soon?: boolean;
};

export function SidebarItem({
  href,
  icon: Icon,
  label,
  count,
  disabled = false,
  exact = false,
  soon = false,
}: Props) {
  const pathname = usePathname();
  const { collapsed } = useSidebar();
  const isActive = !disabled && (exact ? pathname === href : pathname.startsWith(href));

  const inner = (
    <>
      <Icon className="size-4 shrink-0" aria-hidden />
      {!collapsed && (
        <>
          <span className="flex-1 truncate text-left">{label}</span>
          {typeof count === "number" && count > 0 && (
            <span
              className={cn(
                "inline-flex items-center justify-center min-w-[1.25rem] h-5 px-1.5 rounded-full text-[10px] font-medium",
                isActive
                  ? "bg-sidebar-foreground/10 text-sidebar-accent-foreground"
                  : "bg-sidebar-accent text-sidebar-accent-foreground",
              )}
            >
              {count}
            </span>
          )}
          {soon && (
            <span className="text-[9px] uppercase tracking-wider text-muted-foreground font-medium">
              soon
            </span>
          )}
        </>
      )}
    </>
  );

  const sharedClasses = cn(
    "flex items-center gap-2 h-8 px-2 rounded-md text-sm transition-colors",
    collapsed && "justify-center px-0",
    isActive
      ? "bg-sidebar-accent text-sidebar-accent-foreground font-medium"
      : "text-sidebar-foreground/80 hover:bg-sidebar-accent hover:text-sidebar-accent-foreground",
    disabled && "opacity-50 cursor-not-allowed hover:bg-transparent hover:text-sidebar-foreground/80",
  );

  if (disabled) {
    return (
      <div
        className={sharedClasses}
        aria-disabled="true"
        title={`${label} — coming soon`}
      >
        {inner}
      </div>
    );
  }

  return (
    <Link
      href={href}
      className={sharedClasses}
      aria-current={isActive ? "page" : undefined}
      title={label}
    >
      {inner}
    </Link>
  );
}
