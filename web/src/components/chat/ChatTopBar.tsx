"use client";

import { ChevronRight } from "lucide-react";
import { SidebarToggle } from "@/components/layout/SidebarToggle";
import { useT } from "@/lib/i18n";

// ChatTopBar is the console top bar for chat views that have no conversation
// header yet (welcome, agent/group/MCP overview).
export function ChatTopBar({ title, kind }: { title?: string; kind?: string }) {
  const t = useT();
  return (
    <div className="flex h-12 shrink-0 items-center gap-2 border-b bg-card px-4">
      <SidebarToggle />
      <nav aria-label="Breadcrumb" className="flex min-w-0 items-center gap-1.5 text-[13px]">
        <span className="text-muted-foreground">{t("nav.chats")}</span>
        {kind && (
          <>
            <ChevronRight className="h-3.5 w-3.5 text-muted-foreground/60" />
            <span className="text-muted-foreground">{kind}</span>
          </>
        )}
        {title && (
          <>
            <ChevronRight className="h-3.5 w-3.5 text-muted-foreground/60" />
            <span className="truncate font-medium">{title}</span>
          </>
        )}
      </nav>
      <kbd className="ml-auto hidden rounded border bg-muted/50 px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground sm:block">⌘K</kbd>
    </div>
  );
}
