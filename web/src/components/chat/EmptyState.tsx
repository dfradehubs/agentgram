"use client";

import { monogram } from "@/lib/utils";
import { Bot, Command, Server, Users } from "lucide-react";
import { useT } from "@/lib/i18n";
import { useAgentContext } from "@/contexts/AgentContext";
import { useMCPContext } from "@/contexts/MCPContext";
import { useSessions } from "@/hooks/useSessions";
import { useShell } from "@/contexts/ShellContext";
import { getEntityColor } from "@/lib/agent-colors";

// EmptyState is the chat home: what this console gives you access to and the
// fastest way to start a conversation.
export function EmptyState() {
  const t = useT();
  const { agents, selectAgent } = useAgentContext();
  const { mcpServers, selectMCPServer } = useMCPContext();
  const { multiAgentGroups, clearCurrentSession, selectGroup } = useSessions();
  const { setPaletteOpen } = useShell();

  const stats = [
    { icon: Bot, label: t("home.stat.agents"), value: agents.length },
    { icon: Users, label: t("home.stat.groups"), value: multiAgentGroups.length },
    { icon: Server, label: t("home.stat.mcp"), value: mcpServers.length },
  ];

  return (
    <div className="mx-auto w-full max-w-4xl px-6 py-10 animate-in fade-in duration-300">
      <div className="mb-6 space-y-1">
        <h1 className="text-xl font-semibold tracking-tight">{t("empty.selectAgent")}</h1>
        <p className="text-sm text-muted-foreground">{t("empty.selectAgentDescription")}</p>
      </div>

      <div className="mb-6 grid grid-cols-1 gap-3 sm:grid-cols-3">
        {stats.map(({ icon: Icon, label, value }) => (
          <div key={label} className="flex items-center gap-3 rounded-lg border bg-card px-4 py-3 shadow-[0_1px_2px_rgb(15_23_42/0.04)]">
            <span className="flex h-9 w-9 items-center justify-center rounded-md bg-primary/10 text-primary">
              <Icon className="h-4 w-4" />
            </span>
            <div>
              <div className="text-xl font-semibold leading-none tracking-tight">{value}</div>
              <div className="mt-1 text-xs text-muted-foreground">{label}</div>
            </div>
          </div>
        ))}
      </div>

      {agents.length > 0 && (
        <section className="mb-6">
          <h2 className="mb-2 text-xs font-semibold uppercase tracking-wider text-muted-foreground">{t("home.startWith")}</h2>
          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3">
            {agents.slice(0, 9).map((agent) => {
              const color = getEntityColor(agent.id);
              return (
                <button
                  key={agent.id}
                  type="button"
                  onClick={() => {
                    clearCurrentSession();
                    selectMCPServer(null);
                    selectAgent(agent.id);
                  }}
                  className="group flex items-start gap-3 rounded-lg border bg-card p-3 text-left transition-colors hover:border-primary/40 hover:bg-primary/[0.03]"
                >
                  <span
                    className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md text-[11px] font-bold text-white"
                    style={{ background: `linear-gradient(135deg, ${color.avatarFrom}, ${color.avatarTo})` }}
                  >
                    {monogram(agent.name)}
                  </span>
                  <span className="min-w-0">
                    <span className="flex items-center gap-1.5">
                      <span className="truncate text-sm font-medium">{agent.name}</span>
                      <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${agent.status === "healthy" ? "bg-success" : "bg-muted-foreground/40"}`} />
                    </span>
                    <span className="line-clamp-2 text-xs text-muted-foreground">{agent.description}</span>
                  </span>
                </button>
              );
            })}
            {multiAgentGroups.slice(0, 3).map((group) => (
              <button
                key={group.id}
                type="button"
                onClick={() => {
                  selectMCPServer(null);
                  selectGroup(group.id);
                }}
                className="flex items-start gap-3 rounded-lg border bg-card p-3 text-left transition-colors hover:border-primary/40 hover:bg-primary/[0.03]"
              >
                <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md bg-slate-700 text-white">
                  <Users className="h-4 w-4" />
                </span>
                <span className="min-w-0">
                  <span className="block truncate text-sm font-medium">{group.name}</span>
                  <span className="line-clamp-2 text-xs text-muted-foreground">{group.description}</span>
                </span>
              </button>
            ))}
          </div>
        </section>
      )}

      <button
        type="button"
        onClick={() => setPaletteOpen(true)}
        className="flex w-full items-center gap-3 rounded-lg border border-dashed bg-card/50 px-4 py-3 text-left text-sm text-muted-foreground transition-colors hover:border-primary/40 hover:text-foreground"
      >
        <Command className="h-4 w-4" />
        <span className="flex-1">{t("home.paletteHint")}</span>
        <kbd className="rounded border bg-muted/60 px-1.5 py-0.5 font-mono text-[10px]">⌘K</kbd>
      </button>
    </div>
  );
}
