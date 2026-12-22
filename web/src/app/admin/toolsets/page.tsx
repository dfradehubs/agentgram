"use client";

import { useEffect, useState, useCallback } from "react";
import type { AdminToolset } from "@/lib/types";
import { getAdminToolsets, deleteAdminToolset, createAdminToolset, updateAdminToolset } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { ToolsetForm } from "@/components/admin/ToolsetForm";
import { Plus, Pencil, Trash2, Boxes } from "lucide-react";
import { PageHeader, Panel, EmptyPanel, SearchInput } from "@/components/admin/PageHeader";
import { useT } from "@/lib/i18n";
import { toast } from "sonner";
import { AdminTableSkeleton } from "@/components/admin/AdminTableSkeleton";
import { useUser } from "@/hooks/useUser";

export default function AdminToolsetsPage() {
  const [toolsets, setToolsets] = useState<AdminToolset[]>([]);
  const [loading, setLoading] = useState(true);
  const [editingToolset, setEditingToolset] = useState<AdminToolset | null>(null);
  const [creatingToolset, setCreatingToolset] = useState(false);
  const { isAdmin } = useUser();
  const t = useT();
  const [query, setQuery] = useState("");

  const fetchToolsets = useCallback(async () => {
    try {
      const data = await getAdminToolsets();
      setToolsets(data.sort((a, b) => a.name.localeCompare(b.name)));
    } catch {
      toast.error("Error loading toolsets");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    fetchToolsets();
  }, [fetchToolsets]);

  const handleDelete = async (id: string) => {
    if (!confirm(`Delete toolset "${id}"?`)) return;
    try {
      await deleteAdminToolset(id);
      toast.success("Toolset deleted");
      fetchToolsets();
    } catch {
      toast.error("Error deleting toolset");
    }
  };

  const handleSave = async (toolset: Partial<AdminToolset>) => {
    try {
      if (editingToolset) {
        await updateAdminToolset(editingToolset.id, toolset);
        toast.success("Toolset updated");
      } else {
        await createAdminToolset(toolset);
        toast.success("Toolset created");
      }
      setEditingToolset(null);
      setCreatingToolset(false);
      fetchToolsets();
    } catch {
      toast.error("Error saving toolset");
    }
  };

  const close = () => { setEditingToolset(null); setCreatingToolset(false); };

  if (creatingToolset || editingToolset) {
    return (
      <div>
        <PageHeader
          back={{ label: "Back to toolsets", onClick: close }}
          title={editingToolset ? `Edit: ${editingToolset.name}` : "New toolset"}
          description={t("admin.toolsets.formDescription")}
        />
        <ToolsetForm
          toolset={editingToolset || undefined}
          onSave={handleSave}
          onCancel={close}
        />
      </div>
    );
  }

  const q = query.trim().toLowerCase();
  const visible = q
    ? toolsets.filter((ts) => [ts.id, ts.name, ts.description, ...(ts.tools || [])].some((v) => v?.toLowerCase().includes(q)))
    : toolsets;

  return (
    <div>
      <PageHeader
        title="Toolsets"
        description={t("admin.toolsets.description")}
        actions={
          <>
            <SearchInput value={query} onChange={setQuery} placeholder={t("admin.toolsets.search")} />
            <Button onClick={() => setCreatingToolset(true)} size="sm">
              <Plus className="mr-1 h-4 w-4" />
              New toolset
            </Button>
          </>
        }
      />

      {loading ? (
        <AdminTableSkeleton columns={4} rows={3} />
      ) : toolsets.length === 0 ? (
        <Panel>
          <EmptyPanel
            icon={Boxes}
            title={t("admin.toolsets.emptyTitle")}
            description={t("admin.toolsets.emptyDescription")}
            action={
              <Button onClick={() => setCreatingToolset(true)} size="sm">
                <Plus className="mr-1 h-4 w-4" />
                New toolset
              </Button>
            }
          />
        </Panel>
      ) : (
        <Panel className="overflow-x-auto">
          <table className="console-table">
            <thead>
              <tr>
                <th>{t("admin.col.toolset")}</th>
                <th>{t("admin.col.endpoint")}</th>
                <th>Tools</th>
                <th className="text-right">Actions</th>
              </tr>
            </thead>
            <tbody>
              {visible.map((toolset) => (
                <tr key={toolset.id}>
                  <td className="max-w-[320px]">
                    <button type="button" onClick={() => setEditingToolset(toolset)} className="block max-w-full text-left">
                      <span className="block truncate font-medium hover:text-primary">{toolset.name}</span>
                      <span className="block truncate text-[12px] text-muted-foreground">{toolset.description || "—"}</span>
                    </button>
                  </td>
                  <td><code className="rounded bg-muted px-1.5 py-0.5 font-mono text-[12px]">/mcp/t/{toolset.id}</code></td>
                  <td>
                    <div className="flex max-w-md flex-wrap gap-1">
                      {(toolset.tools || []).slice(0, 4).map((tool) => (
                        <span key={tool} className="rounded bg-primary/10 px-1.5 py-0.5 font-mono text-[11.5px] text-primary">{tool}</span>
                      ))}
                      {(toolset.tools?.length || 0) > 4 && (
                        <span className="pill pill-neutral">+{(toolset.tools?.length || 0) - 4}</span>
                      )}
                    </div>
                  </td>
                  <td className="text-right">
                    <div className="flex items-center justify-end gap-0.5">
                      <Button variant="ghost" size="icon" className="h-7 w-7 text-muted-foreground hover:text-foreground" onClick={() => setEditingToolset(toolset)} aria-label={`Edit ${toolset.name}`}>
                        <Pencil className="h-3.5 w-3.5" />
                      </Button>
                      {isAdmin && (
                        <Button variant="ghost" size="icon" className="h-7 w-7 text-muted-foreground hover:text-destructive" onClick={() => handleDelete(toolset.id)} aria-label={`Delete ${toolset.name}`}>
                          <Trash2 className="h-3.5 w-3.5" />
                        </Button>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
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
