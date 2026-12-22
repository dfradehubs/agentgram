"use client";

import { PanelLeft } from "lucide-react";
import { useShell } from "@/contexts/ShellContext";
import { useT } from "@/lib/i18n";
import { cn } from "@/lib/utils";

// SidebarToggle reopens the navigation. On desktop it only shows while the
// sidebar is collapsed; on mobile the sidebar is a drawer, so it always shows.
export function SidebarToggle({ className }: { className?: string }) {
  const { sidebarOpen, setSidebarOpen } = useShell();
  const t = useT();
  return (
    <button
      type="button"
      onClick={() => setSidebarOpen(true)}
      aria-label={t("sidebar.open")}
      className={cn(
        "-ml-1 flex h-8 w-8 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground",
        sidebarOpen && "md:hidden",
        className,
      )}
    >
      <PanelLeft className="h-4 w-4" />
    </button>
  );
}
