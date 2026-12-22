"use client";

import { useEffect, useState, useCallback } from "react";
import type { AdminToolset } from "@/lib/types";
import { getAdminToolsets, deleteAdminToolset, createAdminToolset, updateAdminToolset } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { ToolsetForm } from "@/components/admin/ToolsetForm";
import { Plus, Pencil, Trash2, ArrowLeft } from "lucide-react";
import { toast } from "sonner";
import { AdminTableSkeleton } from "@/components/admin/AdminTableSkeleton";
import { useUser } from "@/hooks/useUser";

export default function AdminToolsetsPage() {
  const [toolsets, setToolsets] = useState<AdminToolset[]>([]);
  const [loading, setLoading] = useState(true);
  const [editingToolset, setEditingToolset] = useState<AdminToolset | null>(null);
  const [creatingToolset, setCreatingToolset] = useState(false);
  const { isAdmin } = useUser();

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

  if (creatingToolset || editingToolset) {
    return (
      <div>
        <button
          onClick={() => { setEditingToolset(null); setCreatingToolset(false); }}
          className="mb-4 flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
        >
          <ArrowLeft className="h-4 w-4" />
          Back to toolsets
        </button>
        <h1 className="mb-6 text-2xl font-bold">
          {editingToolset ? `Edit: ${editingToolset.name}` : "New toolset"}
        </h1>
        <ToolsetForm
          toolset={editingToolset || undefined}
          onSave={handleSave}
          onCancel={() => { setEditingToolset(null); setCreatingToolset(false); }}
        />
      </div>
    );
  }

  return (
    <div>
      <div className="mb-6 flex items-center justify-between">
        <h1 className="text-2xl font-bold">Toolsets</h1>
        <Button onClick={() => setCreatingToolset(true)} size="sm">
          <Plus className="mr-1 h-4 w-4" />
          New toolset
        </Button>
      </div>

      {loading ? (
        <AdminTableSkeleton columns={4} rows={3} />
      ) : (
        <div className="overflow-x-auto rounded-lg border">
          <table className="w-full text-sm">
            <thead className="bg-muted/50">
              <tr>
                <th className="px-4 py-3 text-left font-medium">ID</th>
                <th className="px-4 py-3 text-left font-medium">Name</th>
                <th className="px-4 py-3 text-left font-medium">Description</th>
                <th className="px-4 py-3 text-left font-medium">Tools</th>
                <th className="px-4 py-3 text-right font-medium">Actions</th>
              </tr>
            </thead>
            <tbody className="divide-y">
              {toolsets.map((toolset) => (
                <tr key={toolset.id} className="hover:bg-muted/30">
                  <td className="px-4 py-3 font-mono text-xs">{toolset.id}</td>
                  <td className="px-4 py-3">{toolset.name}</td>
                  <td className="max-w-xs truncate px-4 py-3 text-xs text-muted-foreground">{toolset.description}</td>
                  <td className="px-4 py-3 text-xs text-muted-foreground">
                    {`${toolset.tools?.length || 0} pattern${toolset.tools?.length === 1 ? "" : "s"}`}
                  </td>
                  <td className="px-4 py-3 text-right">
                    <div className="flex items-center justify-end gap-1">
                      <Button variant="ghost" size="icon" className="h-7 w-7" onClick={() => setEditingToolset(toolset)}>
                        <Pencil className="h-3.5 w-3.5" />
                      </Button>
                      {isAdmin && (
                        <Button variant="ghost" size="icon" className="h-7 w-7 text-destructive" onClick={() => handleDelete(toolset.id)}>
                          <Trash2 className="h-3.5 w-3.5" />
                        </Button>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {toolsets.length === 0 && (
            <div className="px-4 py-8 text-center text-muted-foreground">No toolsets configured</div>
          )}
        </div>
      )}
    </div>
  );
}
