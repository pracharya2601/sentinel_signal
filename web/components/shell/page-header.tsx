// PageHeader — the top of every routed page.
//
// Renders an optional breadcrumb row, a title block (h1 + meta), and
// an optional right-side actions slot for chips/pills/buttons. Server
// component — pages compose it inline.

import Link from "next/link";
import type { ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { cn } from "@/lib/utils";

type Crumb = { href?: string; label: string };

export function PageHeader({
  breadcrumb,
  title,
  meta,
  actions,
  className,
}: {
  breadcrumb?: Crumb[];
  title: ReactNode;
  meta?: ReactNode;
  actions?: ReactNode;
  className?: string;
}) {
  return (
    <header className={cn("flex flex-col gap-1.5", className)}>
      {breadcrumb && breadcrumb.length > 0 && (
        <nav
          aria-label="Breadcrumb"
          className="flex items-center gap-1 text-xs text-muted-foreground"
        >
          {breadcrumb.map((c, i) => {
            const isLast = i === breadcrumb.length - 1;
            return (
              <span key={i} className="flex items-center gap-1">
                {c.href && !isLast ? (
                  <Link
                    href={c.href}
                    className="hover:text-foreground transition-colors"
                  >
                    {c.label}
                  </Link>
                ) : (
                  <span className={isLast ? "text-foreground" : ""}>
                    {c.label}
                  </span>
                )}
                {!isLast && (
                  <ChevronRight className="size-3 text-muted-foreground/60" />
                )}
              </span>
            );
          })}
        </nav>
      )}

      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0">
          <h1 className="text-xl font-semibold tracking-tight truncate">
            {title}
          </h1>
          {meta && (
            <div className="text-xs text-muted-foreground mt-0.5">{meta}</div>
          )}
        </div>
        {actions && (
          <div className="shrink-0 flex items-center gap-2">{actions}</div>
        )}
      </div>
    </header>
  );
}
