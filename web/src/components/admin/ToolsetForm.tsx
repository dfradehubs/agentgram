"use client";

import { useState } from "react";
import type { AdminToolset } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { TagInput } from "./TagInput";

interface ToolsetFormProps {
  toolset?: AdminToolset;
  onSave: (toolset: Partial<AdminToolset>) => void;
  onCancel: () => void;
}

export function ToolsetForm({ toolset, onSave, onCancel }: ToolsetFormProps) {
  const [form, setForm] = useState({
    id: toolset?.id || "",
    name: toolset?.name || "",
    description: toolset?.description || "",
    tools: toolset?.tools || [],
  });

  const update = (field: "id" | "name" | "description", value: string) =>
    setForm(prev => ({ ...prev, [field]: value }));

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    onSave({ ...form });
  };

  return (
    <form onSubmit={handleSubmit} className="max-w-3xl space-y-4">
      <section className="form-section">
      <h3 className="form-section-title">General</h3>
      <div className="grid grid-cols-2 gap-4">
        <div>
          <label className="mb-1 block text-sm font-medium">ID</label>
          <input
            className="w-full rounded-md border bg-background px-3 py-2 text-sm"
            value={form.id}
            onChange={e => update("id", e.target.value)}
            disabled={!!toolset}
            placeholder="sre"
            pattern="[A-Za-z0-9][A-Za-z0-9_\-]{0,55}"
            title="Letters, digits, '-' and '_' (max 56 characters)"
            required
          />
          <p className="mt-1 text-xs text-muted-foreground">
            Served at <code className="rounded bg-muted px-1 font-mono">/mcp/t/{form.id || "<id>"}</code>
          </p>
        </div>
        <div>
          <label className="mb-1 block text-sm font-medium">Name</label>
          <input
            className="w-full rounded-md border bg-background px-3 py-2 text-sm"
            value={form.name}
            onChange={e => update("name", e.target.value)}
            required
          />
        </div>
      </div>

      <div>
        <label className="mb-1 block text-sm font-medium">Description</label>
        <textarea
          className="w-full rounded-md border bg-background px-3 py-2 text-sm"
          value={form.description}
          onChange={e => update("description", e.target.value)}
          rows={2}
        />
      </div>
      </section>

      <section className="form-section">
      <h3 className="form-section-title">Tools</h3>
      <TagInput
        label="Tools"
        values={form.tools}
        onChange={v => setForm(prev => ({ ...prev, tools: v }))}
        placeholder="published tool names or globs, e.g. mcp_kubernetes__* or ask_*"
      />
      <p className="text-xs text-muted-foreground">
        A toolset only narrows the catalog: callers still see just the tools their permissions and
        tool policies allow.
      </p>
      </section>

      <div className="flex gap-2 pt-4">
        <Button type="submit" disabled={form.tools.length === 0}>
          {toolset ? "Save changes" : "Create toolset"}
        </Button>
        <Button type="button" variant="outline" onClick={onCancel}>Cancel</Button>
      </div>
    </form>
  );
}
