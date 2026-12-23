"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { Bot, CornerDownLeft, Layers, MessageSquare, Moon, Plus, Search, Server, Users, Zap } from "lucide-react";
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog";
import { useShell } from "@/contexts/ShellContext";
import { useAgentContext } from "@/contexts/AgentContext";
import { useMCPContext } from "@/contexts/MCPContext";
import { useSessions } from "@/hooks/useSessions";
import { useUser } from "@/hooks/useUser";
import { usePreferencesContext } from "@/contexts/PreferencesContext";
import { useT, type TranslationKey } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { filterPaletteItems, type PaletteGroup, type PaletteItem } from "@/lib/command-palette";
import { ADMIN_ITEMS } from "./admin-nav";

const GROUP_LABEL: Record<PaletteGroup, TranslationKey> = {
  actions: "palette.group.actions",
  agents: "palette.group.agents",
  groups: "palette.group.groups",
  mcp: "palette.group.mcp",
  sessions: "palette.group.sessions",
  admin: "palette.group.admin",
};

const GROUP_ICON: Record<PaletteGroup, React.ElementType> = {
  actions: Zap,
  agents: Bot,
  groups: Users,
  mcp: Server,
  sessions: MessageSquare,
  admin: Layers,
};

// CommandPalette (⌘K / Ctrl+K) jumps to any agent, group, MCP server, recent
// conversation or admin page the caller can reach.
export function CommandPalette() {
  const { paletteOpen, setPaletteOpen } = useShell();
  const router = useRouter();
  const t = useT();
  const { agents, selectAgent } = useAgentContext();
  const { mcpServers, selectMCPServer } = useMCPContext();
  const { sessions, multiAgentGroups, selectGroup, selectSession, createNewSession, clearCurrentSession } = useSessions();
  const { isAdmin, role } = useUser();
  const { preferences, updatePreference } = usePreferencesContext();
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const listRef = useRef<HTMLDivElement>(null);

  // Opening or closing always starts from an empty query.
  const setOpen = useCallback((open: boolean) => {
    setQuery("");
    setActive(0);
    setPaletteOpen(open);
  }, [setPaletteOpen]);

  // Global shortcut.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setOpen(!paletteOpen);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [paletteOpen, setOpen]);

  const canAccessAdmin = isAdmin || role === "editor";

  const actions = useMemo(() => {
    const map = new Map<string, () => void>();
    const items: PaletteItem[] = [];
    const add = (item: PaletteItem, run: () => void) => {
      items.push(item);
      map.set(item.id, run);
    };

    add({ id: "action:new-chat", group: "actions", label: t("palette.newConversation"), keywords: ["new", "chat", "nueva"] }, () => {
      createNewSession();
      router.push("/");
    });
    add({ id: "action:theme", group: "actions", label: t("palette.toggleTheme"), keywords: ["dark", "light", "theme", "tema"] }, () => {
      updatePreference("theme", preferences.theme === "dark" ? "light" : "dark");
    });

    for (const a of agents) {
      add({ id: `agent:${a.id}`, group: "agents", label: a.name, hint: a.description, keywords: [a.id, a.category, a.protocol] }, () => {
        clearCurrentSession();
        selectMCPServer(null);
        selectAgent(a.id);
        router.push("/");
      });
    }
    for (const g of multiAgentGroups) {
      add({ id: `group:${g.id}`, group: "groups", label: g.name, hint: g.description, keywords: [g.id] }, () => {
        selectMCPServer(null);
        selectGroup(g.id);
        router.push("/");
      });
    }
    for (const s of mcpServers) {
      add({ id: `mcp:${s.id}`, group: "mcp", label: s.name, hint: s.description, keywords: [s.id, "mcp"] }, () => {
        clearCurrentSession();
        selectAgent("");
        selectMCPServer(s.id);
        router.push("/");
      });
    }
    for (const s of sessions.slice(0, 30)) {
      const label = s.session_name || t("palette.untitled");
      add({ id: `session:${s.session_id}`, group: "sessions", label, keywords: s.agent_ids || [] }, () => {
        selectSession(s.session_id);
        router.push("/");
      });
    }
    if (canAccessAdmin) {
      for (const item of ADMIN_ITEMS.filter((i) => isAdmin || i.editor)) {
        add({ id: `admin:${item.href}`, group: "admin", label: t(item.label), hint: item.href, keywords: ["admin"] }, () => router.push(item.href));
      }
    }
    return { items, map };
  }, [t, agents, multiAgentGroups, mcpServers, sessions, canAccessAdmin, isAdmin, preferences.theme, router, createNewSession, updatePreference, clearCurrentSession, selectMCPServer, selectAgent, selectGroup, selectSession]);

  const results = useMemo(() => filterPaletteItems(actions.items, query), [actions.items, query]);

  useEffect(() => {
    listRef.current?.querySelector<HTMLElement>(`[data-index="${active}"]`)?.scrollIntoView({ block: "nearest" });
  }, [active]);

  const run = (item: PaletteItem | undefined) => {
    if (!item) return;
    setOpen(false);
    actions.map.get(item.id)?.();
  };

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setActive((i) => Math.min(i + 1, results.length - 1));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActive((i) => Math.max(i - 1, 0));
    } else if (e.key === "Enter") {
      e.preventDefault();
      run(results[active]);
    }
  };

  return (
    <Dialog open={paletteOpen} onOpenChange={setOpen}>
      <DialogContent showCloseButton={false} className="top-[18%] translate-y-0 gap-0 overflow-hidden p-0 sm:max-w-[560px]">
        <DialogTitle className="sr-only">{t("palette.title")}</DialogTitle>
        <div className="flex items-center gap-2.5 border-b px-4">
          <Search className="h-4 w-4 shrink-0 text-muted-foreground" />
          <input
            autoFocus
            value={query}
            onChange={(e) => { setQuery(e.target.value); setActive(0); }}
            onKeyDown={onKeyDown}
            placeholder={t("palette.placeholder")}
            aria-label={t("palette.placeholder")}
            role="combobox"
            aria-expanded="true"
            aria-controls="command-palette-list"
            aria-activedescendant={results[active] ? `palette-${active}` : undefined}
            className="h-12 flex-1 bg-transparent text-sm outline-none placeholder:text-muted-foreground"
          />
          <kbd className="rounded border px-1.5 font-mono text-[10px] text-muted-foreground">Esc</kbd>
        </div>
        <div ref={listRef} id="command-palette-list" role="listbox" className="max-h-[380px] overflow-y-auto p-1.5">
          {results.length === 0 && (
            <div className="px-3 py-10 text-center text-sm text-muted-foreground">{t("palette.empty")}</div>
          )}
          {results.map((item, index) => {
            const header = index === 0 || results[index - 1].group !== item.group ? item.group : null;
            const Icon = item.id === "action:new-chat" ? Plus : item.id === "action:theme" ? Moon
              : (item.group === "admin" && ADMIN_ITEMS.find((a) => `admin:${a.href}` === item.id)?.icon) || GROUP_ICON[item.group];
            return (
              <div key={item.id}>
                {header && (
                  <div className="px-2.5 pb-1 pt-2.5 text-[10.5px] font-semibold uppercase tracking-[0.08em] text-muted-foreground">
                    {t(GROUP_LABEL[header])}
                  </div>
                )}
                <div
                  id={`palette-${index}`}
                  data-index={index}
                  role="option"
                  aria-selected={index === active}
                  onMouseMove={() => setActive(index)}
                  onClick={() => run(item)}
                  className={cn(
                    "flex cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-sm",
                    index === active ? "bg-primary text-primary-foreground" : "text-foreground",
                  )}
                >
                  <Icon className={cn("h-4 w-4 shrink-0", index === active ? "text-primary-foreground" : "text-muted-foreground")} />
                  <span className="truncate font-medium">{item.label}</span>
                  {item.hint && (
                    <span className={cn("truncate text-xs", index === active ? "text-primary-foreground/75" : "text-muted-foreground")}>
                      {item.hint}
                    </span>
                  )}
                  {index === active && <CornerDownLeft className="ml-auto h-3.5 w-3.5 shrink-0" />}
                </div>
              </div>
            );
          })}
        </div>
        <div className="flex items-center gap-4 border-t bg-muted/40 px-4 py-2 text-[11px] text-muted-foreground">
          <span><kbd className="font-mono">↑↓</kbd> {t("palette.navigate")}</span>
          <span><kbd className="font-mono">↵</kbd> {t("palette.open")}</span>
          <span><kbd className="font-mono">Esc</kbd> {t("palette.close")}</span>
        </div>
      </DialogContent>
    </Dialog>
  );
}
