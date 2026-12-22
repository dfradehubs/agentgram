"use client";

import { useState } from "react";
import type {
  MCPToolAnnotation,
  MCPToolCondition,
  MCPToolConditionOp,
  MCPToolPolicy,
  MCPToolRule,
} from "@/lib/types";
import { Button } from "@/components/ui/button";
import { useT } from "@/lib/i18n";
import type { TranslationKey } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import {
  CONDITION_OPS,
  MAX_CONDITIONS_PER_RULE,
  changeConditionOp,
  conditionArity,
  ruleHasConstraints,
  summarizePolicy,
} from "@/lib/tool-policy";
import { TagInput } from "./TagInput";
import { ToolPolicyTestPanel } from "./ToolPolicyTestPanel";
import {
  ArrowDown,
  ArrowUp,
  ChevronRight,
  Code2,
  Eye,
  FlaskConical,
  ListFilter,
  Plus,
  ShieldCheck,
  Tag,
  Trash2,
} from "lucide-react";

interface ToolPolicyEditorProps {
  policy: MCPToolPolicy;
  onChange: (policy: MCPToolPolicy) => void;
  /** Saved server id; enables the "Test a call" panel. */
  serverId?: string;
}

const fieldCls =
  "h-8 rounded-md border border-input bg-card px-2.5 text-[13px] outline-none transition focus:border-ring focus:ring-[3px] focus:ring-ring/15";

export function opLabelKey(op: MCPToolConditionOp): TranslationKey {
  return `policy.op.${op}` as TranslationKey;
}

// ToolPolicyEditor edits the per-tool access policy of an MCP server:
// ordered allow/deny rules (with optional argument conditions, a CEL
// expression and a denial message), read-only subjects and annotation
// overrides. It maps 1:1 onto the API's tool_policy object.
export function ToolPolicyEditor({ policy, onChange, serverId }: ToolPolicyEditorProps) {
  const t = useT();
  const rules = policy.rules || [];
  const overrides = Object.entries(policy.annotation_overrides || {});
  const [overrideTool, setOverrideTool] = useState("");
  const [overrideValue, setOverrideValue] = useState<MCPToolAnnotation>("read_only");
  const [open, setOpen] = useState<Set<number>>(new Set());
  const summary = summarizePolicy(policy);

  const setRules = (next: MCPToolRule[]) => onChange({ ...policy, rules: next });

  const updateRule = (i: number, patch: Partial<MCPToolRule>) =>
    setRules(rules.map((r, idx) => (idx === i ? { ...r, ...patch } : r)));

  const toggle = (i: number) =>
    setOpen((prev) => {
      const next = new Set(prev);
      if (next.has(i)) next.delete(i);
      else next.add(i);
      return next;
    });

  // Expanded state follows the rule when it moves or a rule above is removed.
  const remapOpen = (fn: (i: number) => number | null) =>
    setOpen((prev) => {
      const next = new Set<number>();
      prev.forEach((i) => {
        const j = fn(i);
        if (j !== null) next.add(j);
      });
      return next;
    });

  const moveRule = (i: number, delta: number) => {
    const j = i + delta;
    if (j < 0 || j >= rules.length) return;
    const next = [...rules];
    [next[i], next[j]] = [next[j], next[i]];
    setRules(next);
    remapOpen((k) => (k === i ? j : k === j ? i : k));
  };

  const removeRule = (i: number) => {
    setRules(rules.filter((_, idx) => idx !== i));
    remapOpen((k) => (k === i ? null : k > i ? k - 1 : k));
  };

  const addRule = () => {
    setRules([...rules, { pattern: "", effect: "deny", users: [], groups: [] }]);
    setOpen((prev) => new Set(prev).add(rules.length));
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
    <section className="overflow-hidden rounded-lg border bg-card" aria-labelledby="tool-policy-heading" data-testid="tool-policy-editor">
      <header className="flex flex-wrap items-start justify-between gap-3 border-b px-4 py-3">
        <div className="flex min-w-0 gap-3">
          <span className="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-md bg-primary/10 text-primary">
            <ShieldCheck className="h-4 w-4" />
          </span>
          <div className="min-w-0">
            <h3 id="tool-policy-heading" className="text-sm font-semibold">{t("policy.title")}</h3>
            <p className="mt-0.5 max-w-2xl text-xs text-muted-foreground">{t("policy.description")}</p>
          </div>
        </div>
        <div className="flex flex-wrap gap-1.5 text-[11px]">
          <span className="pill pill-neutral">{t("policy.summary.rules", { n: summary.rules })}</span>
          {summary.constrained > 0 && (
            <span className="pill pill-info">{t("policy.summary.constrained", { n: summary.constrained })}</span>
          )}
          {summary.readOnlySubjects > 0 && (
            <span className="pill pill-warning">{t("policy.summary.readOnly", { n: summary.readOnlySubjects })}</span>
          )}
        </div>
      </header>

      {/* Rules */}
      <div>
        <div className="flex items-center justify-between bg-muted/50 px-4 py-2">
          <h4 className="text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">{t("policy.rules")}</h4>
          <span className="text-[11px] text-muted-foreground">{t("policy.rulesHint")}</span>
        </div>
        {rules.length === 0 ? (
          <p className="px-4 py-6 text-center text-[13px] text-muted-foreground">{t("policy.noRules")}</p>
        ) : (
          <ol className="divide-y">
            {rules.map((rule, i) => {
              const expanded = open.has(i);
              const nConds = rule.conditions?.length ?? 0;
              const subjects = [...(rule.users || []), ...(rule.groups || [])];
              return (
                <li key={i} data-testid="policy-rule" className={cn(expanded && "bg-muted/25")}>
                  <div className="flex items-center gap-2 px-3 py-2">
                    <button
                      type="button"
                      onClick={() => toggle(i)}
                      aria-expanded={expanded}
                      aria-label={t("policy.toggleRule", { n: i + 1 })}
                      className="flex h-6 w-6 shrink-0 items-center justify-center rounded text-muted-foreground hover:bg-muted hover:text-foreground"
                    >
                      <ChevronRight className={cn("h-3.5 w-3.5 transition-transform", expanded && "rotate-90")} />
                    </button>
                    <span className="w-5 shrink-0 text-center font-mono text-[11px] text-muted-foreground">{i + 1}</span>
                    <select
                      aria-label={t("policy.effect")}
                      className={cn(
                        fieldCls,
                        "w-[84px] shrink-0 font-medium",
                        rule.effect === "allow" ? "text-success" : "text-destructive",
                      )}
                      value={rule.effect}
                      onChange={(e) => updateRule(i, { effect: e.target.value as MCPToolRule["effect"] })}
                    >
                      <option value="deny">{t("policy.deny")}</option>
                      <option value="allow">{t("policy.allow")}</option>
                    </select>
                    <input
                      aria-label={t("policy.pattern")}
                      className={cn(fieldCls, "min-w-0 flex-1 font-mono")}
                      value={rule.pattern}
                      onChange={(e) => updateRule(i, { pattern: e.target.value })}
                      placeholder={t("policy.patternPlaceholder")}
                      required
                    />
                    <div className="hidden min-w-0 max-w-[34%] flex-wrap items-center gap-1 lg:flex">
                      {subjects.length === 0 ? (
                        <span className="text-[11.5px] text-muted-foreground">{t("policy.everyone")}</span>
                      ) : (
                        <>
                          {subjects.slice(0, 2).map((s) => (
                            <span key={s} className="max-w-[140px] truncate rounded bg-muted px-1.5 py-0.5 font-mono text-[11px]">{s}</span>
                          ))}
                          {subjects.length > 2 && (
                            <span className="text-[11px] text-muted-foreground">+{subjects.length - 2}</span>
                          )}
                        </>
                      )}
                    </div>
                    {ruleHasConstraints(rule) && (
                      <span className="pill pill-info shrink-0" title={t("policy.constrainedTitle")}>
                        <ListFilter className="h-3 w-3" />
                        {nConds > 0 && nConds}
                        {rule.cel?.trim() ? (nConds > 0 ? " + CEL" : "CEL") : ""}
                      </span>
                    )}
                    <div className="flex shrink-0 items-center">
                      <Button type="button" variant="ghost" size="icon" className="h-7 w-7" onClick={() => moveRule(i, -1)} disabled={i === 0} aria-label={t("policy.moveUp")}>
                        <ArrowUp className="h-3.5 w-3.5" />
                      </Button>
                      <Button type="button" variant="ghost" size="icon" className="h-7 w-7" onClick={() => moveRule(i, 1)} disabled={i === rules.length - 1} aria-label={t("policy.moveDown")}>
                        <ArrowDown className="h-3.5 w-3.5" />
                      </Button>
                      <Button type="button" variant="ghost" size="icon" className="h-7 w-7 text-muted-foreground hover:text-destructive" onClick={() => removeRule(i)} aria-label={t("policy.removeRule")}>
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                  </div>

                  {expanded && (
                    <div className="space-y-4 border-t border-dashed px-4 pb-4 pl-[4.25rem] pt-3">
                      <div className="grid gap-3 sm:grid-cols-2">
                        <TagInput
                          label={t("policy.users")}
                          values={rule.users || []}
                          onChange={(v) => updateRule(i, { users: v })}
                          placeholder={t("policy.usersPlaceholder")}
                        />
                        <TagInput
                          label={t("policy.groups")}
                          values={rule.groups || []}
                          onChange={(v) => updateRule(i, { groups: v })}
                          placeholder={t("policy.groupsPlaceholder")}
                        />
                      </div>

                      <ConditionsEditor
                        conditions={rule.conditions || []}
                        onChange={(conditions) => updateRule(i, { conditions })}
                      />

                      <div>
                        <label htmlFor={`rule-${i}-cel`} className="mb-1 flex items-center gap-1.5 text-[13px] font-medium">
                          <Code2 className="h-3.5 w-3.5 text-muted-foreground" />
                          {t("policy.cel")}
                          <span className="font-normal text-muted-foreground">· {t("common.optional")}</span>
                        </label>
                        <textarea
                          id={`rule-${i}-cel`}
                          rows={2}
                          spellCheck={false}
                          className="w-full rounded-md border border-input bg-card px-2.5 py-1.5 font-mono text-[12.5px] outline-none focus:border-ring focus:ring-[3px] focus:ring-ring/15"
                          value={rule.cel || ""}
                          onChange={(e) => updateRule(i, { cel: e.target.value })}
                          placeholder="args.index.startsWith('logs-team-x') && size(args.query) < 500"
                        />
                        <p className="mt-1 text-[11.5px] text-muted-foreground">{t("policy.celHint")}</p>
                      </div>

                      <div>
                        <label htmlFor={`rule-${i}-message`} className="mb-1 block text-[13px] font-medium">
                          {t("policy.message")} <span className="font-normal text-muted-foreground">· {t("common.optional")}</span>
                        </label>
                        <input
                          id={`rule-${i}-message`}
                          className={cn(fieldCls, "w-full")}
                          value={rule.message || ""}
                          onChange={(e) => updateRule(i, { message: e.target.value })}
                          placeholder={t("policy.messagePlaceholder")}
                        />
                      </div>

                      <p className="rounded-md bg-primary/5 px-3 py-2 text-[12px] text-muted-foreground">
                        {ruleHasConstraints(rule)
                          ? t(rule.effect === "allow" ? "policy.semantics.allowConstrained" : "policy.semantics.denyConstrained")
                          : t(rule.effect === "allow" ? "policy.semantics.allow" : "policy.semantics.deny")}
                      </p>
                    </div>
                  )}
                </li>
              );
            })}
          </ol>
        )}
        <div className="border-t px-4 py-2.5">
          <Button type="button" variant="outline" size="sm" onClick={addRule}>
            <Plus className="mr-1 h-3.5 w-3.5" />
            {t("policy.addRule")}
          </Button>
        </div>
      </div>

      {/* Read-only callers */}
      <div className="space-y-2 border-t px-4 py-3">
        <h4 className="flex items-center gap-1.5 text-[13px] font-semibold">
          <Eye className="h-3.5 w-3.5 text-muted-foreground" />
          {t("policy.readOnly")}
        </h4>
        <p className="text-xs text-muted-foreground">{t("policy.readOnlyHint")}</p>
        <div className="grid gap-3 sm:grid-cols-2">
          <TagInput
            label={t("policy.users")}
            values={policy.read_only_users || []}
            onChange={(v) => onChange({ ...policy, read_only_users: v })}
            placeholder={t("policy.emails")}
          />
          <TagInput
            label={t("policy.groups")}
            values={policy.read_only_groups || []}
            onChange={(v) => onChange({ ...policy, read_only_groups: v })}
            placeholder={t("policy.groupNames")}
          />
        </div>
      </div>

      {/* Annotation overrides */}
      <div className="space-y-2 border-t px-4 py-3">
        <h4 className="flex items-center gap-1.5 text-[13px] font-semibold">
          <Tag className="h-3.5 w-3.5 text-muted-foreground" />
          {t("policy.overrides")}
        </h4>
        <p className="text-xs text-muted-foreground">{t("policy.overridesHint")}</p>
        {overrides.length > 0 && (
          <ul className="divide-y rounded-md border">
            {overrides.map(([tool, value]) => (
              <li key={tool} className="flex items-center gap-2 px-3 py-1.5 text-sm">
                <code className="flex-1 truncate font-mono text-[12.5px]">{tool}</code>
                <span className={cn("pill", value === "read_only" ? "pill-success" : "pill-danger")}>
                  {value === "read_only" ? t("policy.readOnlyTag") : t("policy.destructiveTag")}
                </span>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="h-7 w-7 text-muted-foreground hover:text-destructive"
                  onClick={() => setOverrides(overrides.filter(([name]) => name !== tool) as [string, MCPToolAnnotation][])}
                  aria-label={t("policy.removeOverride", { tool })}
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </Button>
              </li>
            ))}
          </ul>
        )}
        <div className="flex items-center gap-2">
          <input
            aria-label={t("policy.overrideTool")}
            className={cn(fieldCls, "min-w-0 flex-1 font-mono")}
            value={overrideTool}
            onChange={(e) => setOverrideTool(e.target.value)}
            onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); addOverride(); } }}
            placeholder={t("policy.overrideTool")}
          />
          <select
            aria-label={t("policy.overrideValue")}
            className={fieldCls}
            value={overrideValue}
            onChange={(e) => setOverrideValue(e.target.value as MCPToolAnnotation)}
          >
            <option value="read_only">{t("policy.readOnlyTag")}</option>
            <option value="destructive">{t("policy.destructiveTag")}</option>
          </select>
          <Button type="button" variant="outline" size="sm" onClick={addOverride}>
            {t("common.add")}
          </Button>
        </div>
      </div>

      {/* Test a call */}
      <div className="border-t bg-muted/30 px-4 py-3">
        <h4 className="mb-2 flex items-center gap-1.5 text-[13px] font-semibold">
          <FlaskConical className="h-3.5 w-3.5 text-muted-foreground" />
          {t("policy.test.title")}
        </h4>
        {serverId ? (
          <ToolPolicyTestPanel serverId={serverId} policy={policy} />
        ) : (
          <p className="text-xs text-muted-foreground">{t("policy.test.saveFirst")}</p>
        )}
      </div>
    </section>
  );
}

interface ConditionsEditorProps {
  conditions: MCPToolCondition[];
  onChange: (conditions: MCPToolCondition[]) => void;
}

// ConditionsEditor edits a rule's argument conditions — all must hold (AND).
export function ConditionsEditor({ conditions, onChange }: ConditionsEditorProps) {
  const t = useT();
  const update = (i: number, next: MCPToolCondition) =>
    onChange(conditions.map((c, idx) => (idx === i ? next : c)));

  return (
    <div data-testid="conditions-editor">
      <div className="mb-1 flex items-center gap-1.5 text-[13px] font-medium">
        <ListFilter className="h-3.5 w-3.5 text-muted-foreground" />
        {t("policy.conditions")}
        <span className="font-normal text-muted-foreground">· {t("policy.conditionsAnd")}</span>
      </div>
      {conditions.length > 0 && (
        <div className="mb-2 space-y-1.5">
          {conditions.map((c, i) => {
            const arity = conditionArity(c.op);
            return (
              <div key={i} className="flex flex-wrap items-start gap-1.5" data-testid="condition-row">
                <input
                  aria-label={t("policy.param")}
                  className={cn(fieldCls, "w-40 font-mono")}
                  value={c.param}
                  onChange={(e) => update(i, { ...c, param: e.target.value })}
                  placeholder={t("policy.paramPlaceholder")}
                />
                <select
                  aria-label={t("policy.operator")}
                  className={cn(fieldCls, "w-36")}
                  value={c.op}
                  onChange={(e) => update(i, changeConditionOp(c, e.target.value as MCPToolConditionOp))}
                >
                  {CONDITION_OPS.map(({ op }) => (
                    <option key={op} value={op}>{t(opLabelKey(op))}</option>
                  ))}
                </select>
                <div className="min-w-[180px] flex-1">
                  {arity === "value" && (
                    <input
                      aria-label={t("policy.value")}
                      className={cn(fieldCls, "w-full font-mono")}
                      value={c.value ?? ""}
                      onChange={(e) => update(i, { ...c, value: e.target.value })}
                      placeholder={c.op.endsWith("regex") ? "^logs-team-x(-.*)?$" : t("policy.valuePlaceholder")}
                    />
                  )}
                  {arity === "values" && (
                    <TagInput
                      values={c.values || []}
                      onChange={(values) => update(i, { ...c, values })}
                      placeholder={t("policy.valuesPlaceholder")}
                    />
                  )}
                  {arity === "none" && (
                    <span className="flex h-8 items-center text-[12px] text-muted-foreground">{t("policy.noValue")}</span>
                  )}
                </div>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="h-8 w-8 text-muted-foreground hover:text-destructive"
                  onClick={() => onChange(conditions.filter((_, idx) => idx !== i))}
                  aria-label={t("policy.removeCondition")}
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </Button>
              </div>
            );
          })}
        </div>
      )}
      <Button
        type="button"
        variant="ghost"
        size="sm"
        className="h-7 px-2 text-primary hover:text-primary"
        disabled={conditions.length >= MAX_CONDITIONS_PER_RULE}
        onClick={() => onChange([...conditions, { param: "", op: "equals", value: "" }])}
      >
        <Plus className="mr-1 h-3.5 w-3.5" />
        {t("policy.addCondition")}
      </Button>
    </div>
  );
}
