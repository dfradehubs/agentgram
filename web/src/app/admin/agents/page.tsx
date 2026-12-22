"use client";

import { useEffect, useState, useCallback } from "react";
import type { AdminAgent, AdminGroup } from "@/lib/types";
import {
  getAdminAgents, deleteAdminAgent, createAdminAgent, updateAdminAgent, updateAdminAgentPermissions,
  getAdminGroups, createAdminGroup, updateAdminGroup, deleteAdminGroup, updateAdminGroupPermissions,
} from "@/lib/api";
import { Button } from "@/components/ui/button";
import { PageHeader, EmptyPanel } from "@/components/admin/PageHeader";
import { Bot as BotIcon, UsersRound as UsersRoundIcon } from "lucide-react";
import { useT } from "@/lib/i18n";
import { AgentForm } from "@/components/admin/AgentForm";
import { GroupForm } from "@/components/admin/GroupForm";
import { Plus, Pencil, Trash2, Eye } from "lucide-react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { toast } from "sonner";
import { AdminTableSkeleton } from "@/components/admin/AdminTableSkeleton";
import { useUser } from "@/hooks/useUser";

// Agents and Groups share this page; the active section is derived from the
// route (/admin/agents vs /admin/groups) so each has its own nav entry.
export default function AdminAgentsPage() {
  const t = useT();
  const pathname = usePathname();
  const tab: "agents" | "groups" = pathname.includes("/groups") ? "groups" : "agents";
  const { isAdmin } = useUser();

  // Agents state
  const [agents, setAgents] = useState<AdminAgent[]>([]);
  const [loadingAgents, setLoadingAgents] = useState(true);
  const [editingAgent, setEditingAgent] = useState<AdminAgent | null>(null);
  const [creatingAgent, setCreatingAgent] = useState(false);

  // Groups state
  const [groups, setGroups] = useState<AdminGroup[]>([]);
  const [loadingGroups, setLoadingGroups] = useState(true);
  const [editingGroup, setEditingGroup] = useState<AdminGroup | null>(null);
  const [creatingGroup, setCreatingGroup] = useState(false);

  const fetchAgents = useCallback(async () => {
    try {
      const data = await getAdminAgents();
      setAgents(data.sort((a, b) => a.name.localeCompare(b.name)));
    } catch {
      toast.error("Error loading agents");
    } finally {
      setLoadingAgents(false);
    }
  }, []);

  const fetchGroups = useCallback(async () => {
    try {
      const data = await getAdminGroups();
      setGroups(data.sort((a, b) => a.name.localeCompare(b.name)));
    } catch {
      toast.error("Error loading groups");
    } finally {
      setLoadingGroups(false);
    }
  }, []);

  useEffect(() => {
    fetchAgents();
    fetchGroups();
  }, [fetchAgents, fetchGroups]);

  // Agent handlers
  const handleDeleteAgent = async (id: string) => {
    if (!confirm(`Delete agent "${id}"?`)) return;
    try {
      await deleteAdminAgent(id);
      toast.success("Agent deleted");
      fetchAgents();
    } catch {
      toast.error("Error deleting agent");
    }
  };

  const handleSaveAgent = async (agent: Partial<AdminAgent>) => {
    try {
      if (editingAgent) {
        await updateAdminAgent(editingAgent.id, agent);
        await updateAdminAgentPermissions(
          editingAgent.id,
          agent.allowed_users || [],
          agent.allowed_groups || [],
        );
        toast.success("Agent updated");
      } else {
        await createAdminAgent(agent);
        toast.success("Agent created");
      }
      setEditingAgent(null);
      setCreatingAgent(false);
      fetchAgents();
    } catch {
      toast.error("Error saving agent");
    }
  };

  // Group handlers
  const handleDeleteGroup = async (id: string) => {
    if (!confirm(`Delete group "${id}"?`)) return;
    try {
      await deleteAdminGroup(id);
      toast.success("Group deleted");
      fetchGroups();
    } catch {
      toast.error("Error deleting group");
    }
  };

  const handleSaveGroup = async (group: Partial<AdminGroup>) => {
    try {
      if (editingGroup) {
        await updateAdminGroup(editingGroup.id, group);
        await updateAdminGroupPermissions(
          editingGroup.id,
          group.allowed_users || [],
          group.allowed_groups || [],
        );
        toast.success("Group updated");
      } else {
        await createAdminGroup(group);
        toast.success("Group created");
      }
      setEditingGroup(null);
      setCreatingGroup(false);
      fetchGroups();
    } catch {
      toast.error("Error saving group");
    }
  };

  // Agent form view
  if (creatingAgent || editingAgent) {
    return (
      <div>
        <PageHeader
          back={{ label: "Back to agents", onClick: () => { setEditingAgent(null); setCreatingAgent(false); } }}
          title={editingAgent ? `Edit: ${editingAgent.name}` : "New agent"}
        />
        <AgentForm
          agent={editingAgent || undefined}
          onSave={handleSaveAgent}
          onCancel={() => { setEditingAgent(null); setCreatingAgent(false); }}
        />
      </div>
    );
  }

  // Group form view
  if (creatingGroup || editingGroup) {
    return (
      <div>
        <PageHeader
          back={{ label: "Back to groups", onClick: () => { setEditingGroup(null); setCreatingGroup(false); } }}
          title={editingGroup ? `Edit: ${editingGroup.name}` : "New group"}
        />
        <GroupForm
          group={editingGroup || undefined}
          onSave={handleSaveGroup}
          onCancel={() => { setEditingGroup(null); setCreatingGroup(false); }}
        />
      </div>
    );
  }

  // Helper to get agent name by id
  const getAgentName = (id: string) => agents.find((a) => a.id === id)?.name || id;

  return (
    <div>
      {tab === "agents" && (
        <>
          <PageHeader
            title="Agents"
            description={t("admin.agents.description")}
            actions={
              <>
                <Button onClick={() => setCreatingAgent(true)} size="sm">
                <Plus className="mr-1 h-4 w-4" />
                New agent
                </Button>
              </>
            }
          />

          {loadingAgents ? (
            <AdminTableSkeleton columns={6} rows={4} />
          ) : (
            <div className="overflow-x-auto rounded-lg border">
              <table className="w-full text-sm">
                <thead className="bg-muted/50">
                  <tr>
                    <th className="px-4 py-3 text-left font-medium">ID</th>
                    <th className="px-4 py-3 text-left font-medium">Name</th>
                    <th className="px-4 py-3 text-left font-medium">Protocol</th>
                    <th className="px-4 py-3 text-left font-medium">Status</th>
                    <th className="px-4 py-3 text-left font-medium">Permissions</th>
                    <th className="px-4 py-3 text-right font-medium">Actions</th>
                  </tr>
                </thead>
                <tbody className="divide-y">
                  {agents.map((agent) => (
                    <tr key={agent.id} className="hover:bg-muted/30">
                      <td className="px-4 py-3 font-mono text-xs">{agent.id}</td>
                      <td className="px-4 py-3 font-medium">{agent.name}</td>
                      <td className="px-4 py-3">
                        <span className="pill pill-neutral uppercase">{agent.protocol}</span>
                      </td>
                      <td className="px-4 py-3">
                        <span className={`pill ${
                          agent.status === "healthy" ? "pill-success" :
                          agent.status === "unhealthy" ? "pill-danger" :
                          "pill-neutral"
                        }`}>
                          <span className="h-1.5 w-1.5 rounded-full bg-current" />
                          {agent.status}
                        </span>
                      </td>
                      <td className="px-4 py-3 text-xs text-muted-foreground">
                        {agent.allowed_users?.includes("*") ? "All" : `${(agent.allowed_users?.length || 0)} users, ${(agent.allowed_groups?.length || 0)} groups`}
                      </td>
                      <td className="px-4 py-3 text-right">
                        <div className="flex items-center justify-end gap-1">
                          <Link href={`/admin/observability?r=agent:${agent.id}`}>
                            <Button variant="ghost" size="icon" className="h-7 w-7" title="View metrics">
                              <Eye className="h-3.5 w-3.5" />
                            </Button>
                          </Link>
                          <Button variant="ghost" size="icon" className="h-7 w-7" onClick={() => setEditingAgent(agent)}>
                            <Pencil className="h-3.5 w-3.5" />
                          </Button>
                          {isAdmin && (
                            <Button variant="ghost" size="icon" className="h-7 w-7 text-muted-foreground hover:text-destructive" onClick={() => handleDeleteAgent(agent.id)}>
                              <Trash2 className="h-3.5 w-3.5" />
                            </Button>
                          )}
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {agents.length === 0 && (
                <EmptyPanel icon={BotIcon} title="No agents configured" action={<Button size="sm" variant="outline" onClick={() => setCreatingAgent(true)}><Plus className="mr-1 h-4 w-4" />New agent</Button>} />
              )}
            </div>
          )}
        </>
      )}

      {tab === "groups" && (
        <>
          <PageHeader
            title="Groups"
            description={t("admin.groups.description")}
            actions={
              <>
                <Button onClick={() => setCreatingGroup(true)} size="sm">
                <Plus className="mr-1 h-4 w-4" />
                New group
                </Button>
              </>
            }
          />

          {loadingGroups ? (
            <AdminTableSkeleton columns={6} rows={4} />
          ) : (
            <div className="overflow-x-auto rounded-lg border">
              <table className="w-full text-sm">
                <thead className="bg-muted/50">
                  <tr>
                    <th className="px-4 py-3 text-left font-medium">Name</th>
                    <th className="px-4 py-3 text-left font-medium">Members</th>
                    <th className="px-4 py-3 text-left font-medium">Permissions</th>
                    <th className="px-4 py-3 text-left font-medium">Created by</th>
                    <th className="px-4 py-3 text-right font-medium">Actions</th>
                  </tr>
                </thead>
                <tbody className="divide-y">
                  {groups.map((group) => (
                    <tr key={group.id} className="hover:bg-muted/30">
                      <td className="px-4 py-3 font-medium">{group.name}</td>
                      <td className="px-4 py-3 text-xs text-muted-foreground">
                        {group.agent_ids?.map((id) => getAgentName(id)).join(", ")}
                      </td>
                      <td className="px-4 py-3 text-xs text-muted-foreground">
                        {group.allowed_users?.includes("*") ? "All" : (
                          <div className="space-y-0.5">
                            {group.allowed_users?.slice(0, 5).map((u) => (
                              <div key={u} className="truncate max-w-[200px]">{u}</div>
                            ))}
                            {(group.allowed_users?.length || 0) > 5 && (
                              <div className="text-muted-foreground/60">+{group.allowed_users!.length - 5} more</div>
                            )}
                            {group.allowed_groups?.map((g) => (
                              <div key={g} className="truncate max-w-[200px] text-violet-500">{g}</div>
                            ))}
                          </div>
                        )}
                      </td>
                      <td className="px-4 py-3 text-xs text-muted-foreground">{group.created_by}</td>
                      <td className="px-4 py-3 text-right">
                        <div className="flex items-center justify-end gap-1">
                          <Button variant="ghost" size="icon" className="h-7 w-7" onClick={() => setEditingGroup(group)}>
                            <Pencil className="h-3.5 w-3.5" />
                          </Button>
                          <Button variant="ghost" size="icon" className="h-7 w-7 text-muted-foreground hover:text-destructive" onClick={() => handleDeleteGroup(group.id)}>
                            <Trash2 className="h-3.5 w-3.5" />
                          </Button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {groups.length === 0 && (
                <EmptyPanel icon={UsersRoundIcon} title="No groups configured" action={<Button size="sm" variant="outline" onClick={() => setCreatingGroup(true)}><Plus className="mr-1 h-4 w-4" />New group</Button>} />
              )}
            </div>
          )}
        </>
      )}
    </div>
  );
}
