import { describe, expect, it } from "vitest";
import {
  changeConditionOp,
  describeCondition,
  parseArgumentsJSON,
  serializePolicy,
  serializeRule,
  summarizePolicy,
} from "../tool-policy";
import type { MCPToolRule } from "../types";

describe("changeConditionOp", () => {
  it("turns a scalar value into a one-element list for set operators", () => {
    expect(changeConditionOp({ param: "index", op: "equals", value: "logs-a" }, "in")).toEqual({
      param: "index", op: "in", values: ["logs-a"],
    });
  });

  it("keeps the first value when going back to a scalar operator", () => {
    expect(changeConditionOp({ param: "env", op: "in", values: ["stg", "dev"] }, "prefix")).toEqual({
      param: "env", op: "prefix", value: "stg",
    });
  });

  it("drops value and values for existence operators", () => {
    expect(changeConditionOp({ param: "q", op: "regex", value: "^a" }, "exists")).toEqual({ param: "q", op: "exists" });
  });
});

describe("serializeRule", () => {
  it("produces the contract shape", () => {
    const rule: MCPToolRule = {
      pattern: " search_logs ",
      effect: "allow",
      groups: ["team-x"],
      conditions: [
        { param: "index", op: "regex", value: "^logs-team-x(-[A-Za-z0-9_.*-]+)?$", values: ["stale"] },
        { param: "filters.env", op: "in", values: ["stg", " dev ", ""], value: "stale" },
        { param: "dry_run", op: "not_exists", value: "x" },
        { param: "  ", op: "equals", value: "dropped" },
      ],
      cel: "  args.index.startsWith('logs-team-x')  ",
      message: " team-x may only search logs-team-x-* indices ",
    };
    expect(serializeRule(rule)).toEqual({
      pattern: "search_logs",
      effect: "allow",
      users: [],
      groups: ["team-x"],
      conditions: [
        { param: "index", op: "regex", value: "^logs-team-x(-[A-Za-z0-9_.*-]+)?$" },
        { param: "filters.env", op: "in", values: ["stg", "dev"] },
        { param: "dry_run", op: "not_exists" },
      ],
      cel: "args.index.startsWith('logs-team-x')",
      message: "team-x may only search logs-team-x-* indices",
    });
  });

  it("omits empty optional fields", () => {
    const out = serializeRule({ pattern: "delete_*", effect: "deny", conditions: [], cel: " ", message: "" });
    expect(out).toEqual({ pattern: "delete_*", effect: "deny", users: [], groups: [] });
    expect(JSON.stringify(out)).not.toMatch(/conditions|cel|message/);
  });

  it("keeps an empty string value for equals (matches an empty argument)", () => {
    expect(serializeRule({ pattern: "x", effect: "deny", conditions: [{ param: "a", op: "equals" }] }).conditions)
      .toEqual([{ param: "a", op: "equals", value: "" }]);
  });
});

describe("serializePolicy / summarizePolicy", () => {
  const policy = {
    rules: [
      { pattern: "search_logs", effect: "allow" as const, conditions: [{ param: "index", op: "prefix" as const, value: "logs-" }] },
      { pattern: "delete_*", effect: "deny" as const },
      { pattern: "*", effect: "deny" as const, cel: "tool == 'x'" },
    ],
    read_only_groups: ["viewers"],
    annotation_overrides: { search_logs: "read_only" as const },
  };

  it("serializes every rule and keeps the rest of the policy", () => {
    const out = serializePolicy(policy);
    expect(out.read_only_groups).toEqual(["viewers"]);
    expect(out.annotation_overrides).toEqual({ search_logs: "read_only" });
    expect(out.rules?.[0].conditions).toEqual([{ param: "index", op: "prefix", value: "logs-" }]);
  });

  it("counts rules, constrained rules and read-only subjects", () => {
    expect(summarizePolicy(policy)).toEqual({ rules: 3, allow: 1, deny: 2, constrained: 2, readOnlySubjects: 1, overrides: 1 });
    expect(summarizePolicy(undefined).rules).toBe(0);
  });
});

describe("describeCondition", () => {
  it("renders each arity", () => {
    expect(describeCondition({ param: "index", op: "regex", value: "^a" })).toBe("index =~ ^a");
    expect(describeCondition({ param: "env", op: "in", values: ["a", "b"] })).toBe("env in [a, b]");
    expect(describeCondition({ param: "q", op: "exists" })).toBe("q exists");
  });
});

describe("parseArgumentsJSON", () => {
  it("accepts objects and blank input", () => {
    expect(parseArgumentsJSON('{"index":"logs-a"}')).toEqual({ ok: true, value: { index: "logs-a" } });
    expect(parseArgumentsJSON("  ")).toEqual({ ok: true, value: {} });
  });

  it("rejects arrays, scalars and invalid JSON", () => {
    expect(parseArgumentsJSON("[1]").ok).toBe(false);
    expect(parseArgumentsJSON("42").ok).toBe(false);
    expect(parseArgumentsJSON("{nope").ok).toBe(false);
  });
});
