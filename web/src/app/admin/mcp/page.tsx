"use client";

import { useEffect, useState, useCallback } from "react";
import type { AdminMCPServer, MCPOAuth2ScopeMapping } from "@/lib/types";
import { getAdminMCPServers, deleteAdminMCPServer, createAdminMCPServer, updateAdminMCPServer, getMCPScopeMappings, upsertMCPScopeMapping, deleteMCPScopeMapping } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { MCPForm } from "@/components/admin/MCPForm";
import { Plus, Pencil, Trash2, Activity, Server } from "lucide-react";
import { PageHeader, Panel, EmptyPanel, SearchInput } from "@/components/admin/PageHeader";
import { summarizePolicy } from "@/lib/tool-policy";
import { useT } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import Link from "next/link";
import { toast } from "sonner";
import { AdminTableSkeleton } from "@/components/admin/AdminTableSkeleton";
import { useUser } from "@/hooks/useUser";

export default function AdminMCPPage() {
  const [servers, setServers] = useState<AdminMCPServer[]>([]);
  const [loading, setLoading] = useState(true);
  const [editingServer, setEditingServer] = useState<AdminMCPServer | null>(null);
  const [creatingServer, setCreatingServer] = useState(false);
  const { isAdmin } = useUser();
  const t = useT();
  const [query, setQuery] = useState("");

  const fetchServers = useCallback(async () => {
    try {
      const data = await getAdminMCPServers();
      setServers(data.sort((a, b) => a.name.localeCompare(b.name)));
      // Deep link from the policies page: /admin/mcp?edit=<id>
      const editId = new URLSearchParams(window.location.search).get("edit");
      if (editId) {
        const target = data.find((s) => s.id === editId);
        if (target) setEditingServer(target);
        window.history.replaceState(null, "", window.location.pathname);
      }
    } catch {
      toast.error("Error loading MCP servers");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    fetchServers();
  }, [fetchServers]);

  const handleDelete = async (id: string) => {
    if (!confirm(`Delete MCP server "${id}"?`)) return;
    try {
      await deleteAdminMCPServer(id);
      toast.success("MCP server deleted");
      fetchServers();
    } catch {
      toast.error("Error deleting MCP server");
    }
  };

  const handleSave = async (server: Partial<AdminMCPServer>) => {
    try {
      if (editingServer) {
        await updateAdminMCPServer(editingServer.id, server);
        toast.success("MCP server updated");
      } else {
        await createAdminMCPServer(server);
        toast.success("MCP server created");
      }
      setEditingServer(null);
      setCreatingServer(false);
      fetchServers();
    } catch {
      toast.error("Error saving MCP server");
    }
  };

  const close = () => { setEditingServer(null); setCreatingServer(false); };

  if (creatingServer || editingServer) {
    return (
      <div>
        <PageHeader
          back={{ label: "Back to MCP servers", onClick: close }}
          title={editingServer ? `Edit: ${editingServer.name}` : "New MCP server"}
          description={t("admin.mcp.formDescription")}
        />
        <MCPForm
          server={editingServer || undefined}
          onSave={handleSave}
          onCancel={close}
        />
        {editingServer && editingServer.auth_type === "oauth2" && (
          <ScopeMappingSection serverId={editingServer.id} />
        )}
      </div>
    );
  }

  const q = query.trim().toLowerCase();
  const visible = q
    ? servers.filter((s) => [s.id, s.name, s.url, s.description].some((v) => v?.toLowerCase().includes(q)))
    : servers;

  return (
    <div>
      <PageHeader
        title="MCP Servers"
        description={t("admin.mcp.description")}
        actions={
          <>
            <SearchInput value={query} onChange={setQuery} placeholder={t("admin.mcp.search")} />
            <Button onClick={() => setCreatingServer(true)} size="sm">
              <Plus className="mr-1 h-4 w-4" />
              New server
            </Button>
          </>
        }
      />

      {loading ? (
        <AdminTableSkeleton columns={6} rows={3} />
      ) : servers.length === 0 ? (
        <Panel>
          <EmptyPanel
            icon={Server}
            title={t("admin.mcp.emptyTitle")}
            description={t("admin.mcp.emptyDescription")}
            action={
              <Button onClick={() => setCreatingServer(true)} size="sm">
                <Plus className="mr-1 h-4 w-4" />
                New server
              </Button>
            }
          />
        </Panel>
      ) : (
        <Panel className="overflow-x-auto">
          <table className="console-table">
            <thead>
              <tr>
                <th>{t("admin.col.server")}</th>
                <th>Transport</th>
                <th>{t("admin.col.auth")}</th>
                <th>{t("admin.col.access")}</th>
                <th>{t("admin.col.toolPolicy")}</th>
                <th className="text-right">Actions</th>
              </tr>
            </thead>
            <tbody>
              {visible.map((server) => {
                const policy = summarizePolicy(server.tool_policy);
                const everyone = server.allowed_users?.includes("*");
                return (
                  <tr key={server.id}>
                    <td className="max-w-[340px]">
                      <button type="button" onClick={() => setEditingServer(server)} className="block max-w-full text-left">
                        <span className="block truncate font-medium hover:text-primary">{server.name}</span>
                        <span className="block truncate font-mono text-[11.5px] text-muted-foreground">{server.id} · {server.url}</span>
                      </button>
                    </td>
                    <td><span className="pill pill-neutral uppercase">{server.transport}</span></td>
                    <td><span className={cn("pill", server.auth_type && server.auth_type !== "none" ? "pill-info" : "pill-neutral")}>{authLabel(server.auth_type)}</span></td>
                    <td className="text-[12.5px] text-muted-foreground">
                      {everyone ? (
                        <span className="pill pill-success">{t("admin.access.everyone")}</span>
                      ) : (
                        t("admin.access.counts", { users: server.allowed_users?.length || 0, groups: server.allowed_groups?.length || 0 })
                      )}
                    </td>
                    <td>
                      {policy.rules === 0 && policy.readOnlySubjects === 0 ? (
                        <span className="text-[12.5px] text-muted-foreground">—</span>
                      ) : (
                        <div className="flex flex-wrap gap-1">
                          {policy.rules > 0 && <span className="pill pill-neutral">{t("policy.summary.rules", { n: policy.rules })}</span>}
                          {policy.constrained > 0 && <span className="pill pill-info">{t("policy.summary.constrained", { n: policy.constrained })}</span>}
                          {policy.readOnlySubjects > 0 && <span className="pill pill-warning">{t("policy.readOnlyTag")}</span>}
                        </div>
                      )}
                    </td>
                    <td className="text-right">
                      <div className="flex items-center justify-end gap-0.5">
                        <Button asChild variant="ghost" size="icon" className="h-7 w-7 text-muted-foreground hover:text-foreground" title="View metrics">
                          <Link href={`/admin/observability?r=mcp:${server.id}`} aria-label="View metrics">
                            <Activity className="h-3.5 w-3.5" />
                          </Link>
                        </Button>
                        <Button variant="ghost" size="icon" className="h-7 w-7 text-muted-foreground hover:text-foreground" onClick={() => setEditingServer(server)} aria-label={`Edit ${server.name}`}>
                          <Pencil className="h-3.5 w-3.5" />
                        </Button>
                        {isAdmin && (
                          <Button variant="ghost" size="icon" className="h-7 w-7 text-muted-foreground hover:text-destructive" onClick={() => handleDelete(server.id)} aria-label={`Delete ${server.name}`}>
                            <Trash2 className="h-3.5 w-3.5" />
                          </Button>
                        )}
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
          {visible.length === 0 && (
            <p className="px-4 py-8 text-center text-[13px] text-muted-foreground">{t("admin.noMatches")}</p>
          )}
        </Panel>
      )}
    </div>
  );
}

function authLabel(type?: string): string {
  switch (type) {
    case "forward": return "Forward JWT";
    case "oauth2": return "OAuth 2.1";
    case "bearer": return "Bearer";
    default: return "None";
  }
}

function ScopeMappingSection({ serverId }: { serverId: string }) {
  const [mappings, setMappings] = useState<MCPOAuth2ScopeMapping[]>([]);
  const [newGroup, setNewGroup] = useState("");
  const [newScopes, setNewScopes] = useState("");
  const [loading, setLoading] = useState(true);

  const fetchMappings = useCallback(async () => {
    try {
      const data = await getMCPScopeMappings(serverId);
      setMappings(data);
    } catch {
      toast.error("Error loading scope mappings");
    } finally {
      setLoading(false);
    }
  }, [serverId]);

  useEffect(() => { fetchMappings(); }, [fetchMappings]);

  const handleAdd = async () => {
    if (!newGroup.trim() || !newScopes.trim()) return;
    try {
      await upsertMCPScopeMapping(serverId, newGroup.trim(), newScopes.trim());
      setNewGroup("");
      setNewScopes("");
      fetchMappings();
      toast.success("Scope mapping saved");
    } catch {
      toast.error("Error saving scope mapping");
    }
  };

  const handleDelete = async (id: string) => {
    try {
      await deleteMCPScopeMapping(serverId, id);
      fetchMappings();
    } catch {
      toast.error("Error deleting scope mapping");
    }
  };

  return (
    <div className="form-section mt-4 max-w-4xl">
      <h3 className="form-section-title">Scope Mappings by Group</h3>
      <p className="text-[13px] text-muted-foreground">
        Assign additional OAuth2 scopes based on the user&apos;s group. The base scopes (configured above) always apply.
      </p>

      {loading ? (
        <div className="text-sm text-muted-foreground">Loading...</div>
      ) : (
        <>
          {mappings.length > 0 && (
            <div className="mb-4 overflow-x-auto rounded-lg border">
              <table className="w-full text-sm">
                <thead className="bg-muted/50">
                  <tr>
                    <th className="px-4 py-2 text-left font-medium">Group</th>
                    <th className="px-4 py-2 text-left font-medium">Additional scopes</th>
                    <th className="px-4 py-2 text-right font-medium"></th>
                  </tr>
                </thead>
                <tbody className="divide-y">
                  {mappings.map((m) => (
                    <tr key={m.id}>
                      <td className="px-4 py-2 font-mono text-xs">{m.group_name}</td>
                      <td className="px-4 py-2 text-xs">{m.scopes}</td>
                      <td className="px-4 py-2 text-right">
                        <Button variant="ghost" size="icon" className="h-7 w-7 text-destructive" onClick={() => handleDelete(m.id)}>
                          <Trash2 className="h-3.5 w-3.5" />
                        </Button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}

          <div className="flex items-end gap-2">
            <div className="flex-1">
              <label className="mb-1 block text-xs font-medium">Group</label>
              <input
                className="w-full rounded-md border bg-background px-3 py-1.5 text-sm"
                value={newGroup}
                onChange={e => setNewGroup(e.target.value)}
                placeholder="/google-workspace/sre@example.com"
              />
            </div>
            <div className="flex-1">
              <label className="mb-1 block text-xs font-medium">Scopes</label>
              <input
                className="w-full rounded-md border bg-background px-3 py-1.5 text-sm"
                value={newScopes}
                onChange={e => setNewScopes(e.target.value)}
                placeholder="admin:write deploy:execute"
              />
            </div>
            <Button size="sm" onClick={handleAdd} disabled={!newGroup.trim() || !newScopes.trim()}>
              <Plus className="mr-1 h-3 w-3" />
              Add
            </Button>
          </div>
        </>
      )}
    </div>
  );
}
