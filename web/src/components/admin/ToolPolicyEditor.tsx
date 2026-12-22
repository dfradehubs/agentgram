"use client";

import { useState } from "react";
import type { MCPToolAnnotation, MCPToolPolicy, MCPToolRule } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { TagInput } from "./TagInput";
import { ArrowDown, ArrowUp, Plus, Trash2 } from "lucide-react";

interface ToolPolicyEditorProps {
  policy: MCPToolPolicy;
  onChange: (policy: MCPToolPolicy) => void;
}

// ToolPolicyEditor edits the per-tool access policy of an MCP server:
// ordered allow/deny rules, read-only subjects and annotation overrides.
// Deliberately plain — it maps 1:1 onto the API's tool_policy object.
export function ToolPolicyEditor({ policy, onChange }: ToolPolicyEditorProps) {
  const rules = policy.rules || [];
  const overrides = Object.entries(policy.annotation_overrides || {});
  const [overrideTool, setOverrideTool] = useState("");
  const [overrideValue, setOverrideValue] = useState<MCPToolAnnotation>("read_only");

  const setRules = (next: MCPToolRule[]) => onChange({ ...policy, rules: next });

  const updateRule = (i: number, patch: Partial<MCPToolRule>) =>
    setRules(rules.map((r, idx) => (idx === i ? { ...r, ...patch } : r)));

  const moveRule = (i: number, delta: number) => {
    const j = i + delta;
    if (j < 0 || j >= rules.length) return;
    const next = [...rules];
    [next[i], next[j]] = [next[j], next[i]];
    setRules(next);
  };

  const setOverrides = (entries: [string, MCPToolAnnotation][]) =>
    onChange({ ...policy, annotation_overrides: Object.fromEntries(entries) });

  const addOverride = () => {
    const tool = overrideTool.trim();
    if (!tool) return;
    const rest = overrides.filter(([name]) => name !== tool) as [string, MCPToolAnnotation][];
    setOverrides([...rest, [tool, overrideValue]]);
    setOverrideTool("");
  };

  return (
    <div className="space-y-4 rounded-lg border border-dashed p-4">
      <div>
        <h3 className="text-sm font-semibold">Tool policy</h3>
        <p className="text-xs text-muted-foreground">
          Narrows which of this server&apos;s tools each caller can see and call, on top of the
          server-level access above. Rules are evaluated top to bottom and the first match wins;
          when no rule matches, the tool is allowed. Patterns are globs over the upstream tool name
          (e.g. <code>delete_*</code>). Empty users and groups means everyone.
        </p>
      </div>

      <div className="space-y-3">
        {rules.map((rule, i) => (
          <div key={i} className="space-y-2 rounded-md border p-3">
            <div className="flex items-center gap-2">
              <select
                className="rounded-md border bg-background px-2 py-1.5 text-sm"
                value={rule.effect}
                onChange={e => updateRule(i, { effect: e.target.value as MCPToolRule["effect"] })}
              >
                <option value="deny">Deny</option>
                <option value="allow">Allow</option>
              </select>
              <input
                className="flex-1 rounded-md border bg-background px-3 py-1.5 font-mono text-sm"
                value={rule.pattern}
                onChange={e => updateRule(i, { pattern: e.target.value })}
                placeholder="tool name or glob, e.g. delete_*"
                required
              />
              <Button type="button" variant="ghost" size="icon" className="h-7 w-7" onClick={() => moveRule(i, -1)} disabled={i === 0} aria-label="Move rule up">
                <ArrowUp className="h-3.5 w-3.5" />
              </Button>
              <Button type="button" variant="ghost" size="icon" className="h-7 w-7" onClick={() => moveRule(i, 1)} disabled={i === rules.length - 1} aria-label="Move rule down">
                <ArrowDown className="h-3.5 w-3.5" />
              </Button>
              <Button type="button" variant="ghost" size="icon" className="h-7 w-7 text-destructive" onClick={() => setRules(rules.filter((_, idx) => idx !== i))} aria-label="Remove rule">
                <Trash2 className="h-3.5 w-3.5" />
              </Button>
            </div>
            <div className="grid grid-cols-2 gap-3">
              <TagInput
                label="Users"
                values={rule.users || []}
                onChange={v => updateRule(i, { users: v })}
                placeholder="emails (empty = everyone)"
              />
              <TagInput
                label="Groups"
                values={rule.groups || []}
                onChange={v => updateRule(i, { groups: v })}
                placeholder="groups (empty = everyone)"
              />
            </div>
          </div>
        ))}
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={() => setRules([...rules, { pattern: "", effect: "deny", users: [], groups: [] }])}
        >
          <Plus className="mr-1 h-4 w-4" />
          Add rule
        </Button>
      </div>

      <div className="space-y-2">
        <h4 className="text-sm font-medium">Read-only callers</h4>
        <p className="text-xs text-muted-foreground">
          These users and groups only get read-only tools. A tool is read-only when the upstream
          server marks it with <code>readOnlyHint</code> or an override below says so; tools without
          annotations are treated as not read-only.
        </p>
        <div className="grid grid-cols-2 gap-3">
          <TagInput
            label="Users"
            values={policy.read_only_users || []}
            onChange={v => onChange({ ...policy, read_only_users: v })}
            placeholder="emails"
          />
          <TagInput
            label="Groups"
            values={policy.read_only_groups || []}
            onChange={v => onChange({ ...policy, read_only_groups: v })}
            placeholder="groups"
          />
        </div>
      </div>

      <div className="space-y-2">
        <h4 className="text-sm font-medium">Annotation overrides</h4>
        <p className="text-xs text-muted-foreground">
          Correct what the upstream server declares about a tool. Overrides drive the read-only
          checks and the annotations published to MCP clients.
        </p>
        {overrides.length > 0 && (
          <ul className="space-y-1">
            {overrides.map(([tool, value]) => (
              <li key={tool} className="flex items-center gap-2 text-sm">
                <code className="flex-1 truncate">{tool}</code>
                <span className="text-xs text-muted-foreground">{value === "read_only" ? "read-only" : "destructive"}</span>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="h-7 w-7 text-destructive"
                  onClick={() => setOverrides(overrides.filter(([name]) => name !== tool) as [string, MCPToolAnnotation][])}
                  aria-label={`Remove override for ${tool}`}
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </Button>
              </li>
            ))}
          </ul>
        )}
        <div className="flex items-center gap-2">
          <input
            className="flex-1 rounded-md border bg-background px-3 py-1.5 font-mono text-sm"
            value={overrideTool}
            onChange={e => setOverrideTool(e.target.value)}
            onKeyDown={e => { if (e.key === "Enter") { e.preventDefault(); addOverride(); } }}
            placeholder="exact upstream tool name"
          />
          <select
            className="rounded-md border bg-background px-2 py-1.5 text-sm"
            value={overrideValue}
            onChange={e => setOverrideValue(e.target.value as MCPToolAnnotation)}
          >
            <option value="read_only">Read-only</option>
            <option value="destructive">Destructive</option>
          </select>
          <Button type="button" variant="outline" size="sm" onClick={addOverride}>
            Add
          </Button>
        </div>
      </div>
    </div>
  );
}
