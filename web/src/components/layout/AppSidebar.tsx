"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { ArrowLeft, MessageSquare, PanelLeftClose, Search, Shield } from "lucide-react";
import { AgentgramLogo } from "@/components/icons/AgentgramLogo";
import { useShell } from "@/contexts/ShellContext";
import { useUser } from "@/hooks/useUser";
import { useT } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { ADMIN_SECTIONS } from "./admin-nav";
import { UserMenu } from "./UserMenu";

interface AppSidebarProps {
  area: "chat" | "admin";
  /** Chat area: the agent/group/MCP lists rendered under the primary nav. */
  children?: React.ReactNode;
  /** Hide the collapse button (mobile drawer closes by overlay/swipe). */
  hideCollapse?: boolean;
  className?: string;
}

function NavLink({ href, icon: Icon, label, active }: { href: string; icon: React.ElementType; label: string; active: boolean }) {
  return (
    <Link
      href={href}
      aria-current={active ? "page" : undefined}
      className={cn(
        "flex items-center gap-2.5 rounded-md px-2.5 py-[7px] text-[13px] transition-colors",
        active ? "bg-accent font-medium text-white" : "text-muted-foreground hover:bg-accent/60 hover:text-white",
      )}
    >
      <Icon className="h-4 w-4 shrink-0" />
      <span className="truncate">{label}</span>
    </Link>
  );
}

export function SectionLabel({ children, id }: { children: React.ReactNode; id?: string }) {
  return (
    <div id={id} className="px-2.5 pb-1 pt-4 text-[10.5px] font-semibold uppercase tracking-[0.08em] text-[#61728a]">
      {children}
    </div>
  );
}

// AppSidebar is the navy navigation shared by the chat and the admin console.
export function AppSidebar({ area, children, hideCollapse, className }: AppSidebarProps) {
  const pathname = usePathname();
  const { setSidebarOpen, setPaletteOpen } = useShell();
  const { isAdmin, role } = useUser();
  const t = useT();
  const canAccessAdmin = isAdmin || role === "editor";

  return (
    <div className={cn("nav-scope dark flex h-full min-h-0 w-full flex-col", className)}>
      {/* Brand */}
      <div className="flex h-12 shrink-0 items-center gap-2.5 px-3.5">
        <Link href="/" className="flex min-w-0 items-center gap-2.5">
          <span className="flex h-7 w-7 items-center justify-center rounded-md bg-primary text-white shadow-sm">
            <AgentgramLogo className="h-4 w-4" />
          </span>
          <span className="truncate text-[14px] font-semibold tracking-tight text-white">Agentgram</span>
        </Link>
        <span className="rounded bg-accent px-1.5 py-0.5 text-[10px] font-medium uppercase tracking-wider text-muted-foreground">
          {area === "admin" ? t("nav.badge.admin") : t("nav.badge.console")}
        </span>
        {!hideCollapse && (
          <button
            type="button"
            onClick={() => setSidebarOpen(false)}
            aria-label={t("sidebar.close")}
            className="ml-auto flex h-7 w-7 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-white"
          >
            <PanelLeftClose className="h-4 w-4" />
          </button>
        )}
      </div>

      {/* Command palette trigger */}
      <div className="px-2.5 pb-2">
        <button
          type="button"
          onClick={() => setPaletteOpen(true)}
          className="flex w-full items-center gap-2 rounded-md border border-[#24364f] bg-[#16243a] px-2.5 py-1.5 text-[12.5px] text-muted-foreground transition-colors hover:border-[#2f4664] hover:text-white"
        >
          <Search className="h-3.5 w-3.5" />
          <span className="flex-1 text-left">{t("palette.trigger")}</span>
          <kbd className="rounded border border-[#2f4664] px-1 font-mono text-[10px]">⌘K</kbd>
        </button>
      </div>

      {area === "chat" ? (
        <>
          <nav aria-label={t("nav.primary")} className="flex flex-col gap-px px-2.5">
            <NavLink href="/" icon={MessageSquare} label={t("nav.chats")} active={pathname === "/"} />
            {canAccessAdmin && <NavLink href="/admin" icon={Shield} label={t("nav.adminConsole")} active={false} />}
          </nav>
          <nav aria-label={t("sidebar.nav")} className="mt-1 min-h-0 flex-1 overflow-y-auto px-1.5 pb-2">{children}</nav>
        </>
      ) : (
        <nav aria-label={t("nav.adminConsole")} className="min-h-0 flex-1 overflow-y-auto px-2.5 pb-2">
          <NavLink href="/" icon={ArrowLeft} label={t("nav.backToChat")} active={false} />
          {ADMIN_SECTIONS.map((section) => {
            const items = section.items.filter((i) => isAdmin || i.editor);
            if (items.length === 0) return null;
            return (
              <div key={section.label}>
                <SectionLabel>{t(section.label)}</SectionLabel>
                <div className="flex flex-col gap-px">
                  {items.map((item) => (
                    <NavLink
                      key={item.href}
                      href={item.href}
                      icon={item.icon}
                      label={t(item.label)}
                      active={pathname === item.href || pathname.startsWith(item.href + "/")}
                    />
                  ))}
                </div>
              </div>
            );
          })}
        </nav>
      )}

      <div className="shrink-0 border-t border-[#1d2d45] p-2">
        <UserMenu area={area} />
      </div>
    </div>
  );
}
