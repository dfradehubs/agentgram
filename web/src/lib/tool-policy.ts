import type {
  MCPToolCondition,
  MCPToolConditionOp,
  MCPToolPolicy,
  MCPToolRule,
} from "./types";

// Arity of each condition operator, per the API contract: scalar ops take
// `value`, set ops take `values`, existence ops take neither.
export type ConditionArity = "value" | "values" | "none";

export const CONDITION_OPS: { op: MCPToolConditionOp; arity: ConditionArity }[] = [
  { op: "equals", arity: "value" },
  { op: "not_equals", arity: "value" },
  { op: "in", arity: "values" },
  { op: "not_in", arity: "values" },
  { op: "prefix", arity: "value" },
  { op: "regex", arity: "value" },
  { op: "not_regex", arity: "value" },
  { op: "exists", arity: "none" },
  { op: "not_exists", arity: "none" },
];

export const MAX_CONDITIONS_PER_RULE = 20;

export function conditionArity(op: MCPToolConditionOp): ConditionArity {
  return CONDITION_OPS.find((o) => o.op === op)?.arity ?? "value";
}

/**
 * Re-shapes a condition after an operator change so it only carries the
 * field its new operator reads: switching `equals` → `in` turns the value into
 * a one-element list, `in` → `equals` keeps the first value, and existence
 * operators drop both.
 */
export function changeConditionOp(c: MCPToolCondition, op: MCPToolConditionOp): MCPToolCondition {
  const arity = conditionArity(op);
  const carried = c.value ?? c.values?.[0] ?? "";
  if (arity === "none") return { param: c.param, op };
  if (arity === "values") {
    const values = c.values?.length ? c.values : carried ? [carried] : [];
    return { param: c.param, op, values };
  }
  return { param: c.param, op, value: carried };
}

/** Serializes one condition into the exact contract shape. */
export function serializeCondition(c: MCPToolCondition): MCPToolCondition {
  const param = c.param.trim();
  const arity = conditionArity(c.op);
  if (arity === "none") return { param, op: c.op };
  if (arity === "values") {
    return { param, op: c.op, values: (c.values || []).map((v) => v.trim()).filter(Boolean) };
  }
  return { param, op: c.op, value: c.value ?? "" };
}

/**
 * Serializes a rule for the API: conditions in contract shape (rows with no
 * param dropped), and empty optional fields omitted rather than sent blank.
 */
export function serializeRule(rule: MCPToolRule): MCPToolRule {
  const out: MCPToolRule = {
    pattern: rule.pattern.trim(),
    effect: rule.effect,
    users: rule.users || [],
    groups: rule.groups || [],
  };
  const conditions = (rule.conditions || [])
    .filter((c) => c.param.trim() !== "")
    .map(serializeCondition);
  if (conditions.length) out.conditions = conditions;
  const cel = rule.cel?.trim();
  if (cel) out.cel = cel;
  const message = rule.message?.trim();
  if (message) out.message = message;
  return out;
}

export function serializePolicy(policy: MCPToolPolicy): MCPToolPolicy {
  return { ...policy, rules: (policy.rules || []).map(serializeRule) };
}

export function ruleHasConstraints(rule: MCPToolRule): boolean {
  return (rule.conditions?.length ?? 0) > 0 || !!rule.cel?.trim();
}

export interface PolicySummary {
  rules: number;
  allow: number;
  deny: number;
  constrained: number;
  readOnlySubjects: number;
  overrides: number;
}

export function summarizePolicy(policy?: MCPToolPolicy | null): PolicySummary {
  const rules = policy?.rules || [];
  return {
    rules: rules.length,
    allow: rules.filter((r) => r.effect === "allow").length,
    deny: rules.filter((r) => r.effect === "deny").length,
    constrained: rules.filter(ruleHasConstraints).length,
    readOnlySubjects: (policy?.read_only_users?.length ?? 0) + (policy?.read_only_groups?.length ?? 0),
    overrides: Object.keys(policy?.annotation_overrides || {}).length,
  };
}

/** One-line, human-readable rendering of a condition (`index =~ ^logs-`). */
export function describeCondition(c: MCPToolCondition): string {
  const sym: Record<MCPToolConditionOp, string> = {
    equals: "==",
    not_equals: "!=",
    in: "in",
    not_in: "not in",
    prefix: "starts with",
    regex: "=~",
    not_regex: "!~",
    exists: "exists",
    not_exists: "is missing",
  };
  const arity = conditionArity(c.op);
  if (arity === "none") return `${c.param} ${sym[c.op]}`;
  if (arity === "values") return `${c.param} ${sym[c.op]} [${(c.values || []).join(", ")}]`;
  return `${c.param} ${sym[c.op]} ${c.value ?? ""}`;
}

/**
 * Parses the "Test a call" arguments box. Returns the object or an error
 * message; the arguments of an MCP tool call are always a JSON object.
 */
export function parseArgumentsJSON(text: string): { ok: true; value: Record<string, unknown> } | { ok: false; error: string } {
  if (!text.trim()) return { ok: true, value: {} };
  try {
    const v = JSON.parse(text);
    if (v === null || typeof v !== "object" || Array.isArray(v)) {
      return { ok: false, error: "Arguments must be a JSON object" };
    }
    return { ok: true, value: v as Record<string, unknown> };
  } catch (e) {
    return { ok: false, error: e instanceof Error ? e.message : "Invalid JSON" };
  }
}
