import React, { useState } from "react";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ToolPolicyEditor } from "../ToolPolicyEditor";
import { serializePolicy } from "@/lib/tool-policy";
import type { MCPToolPolicy } from "@/lib/types";

vi.mock("@/lib/i18n", () => ({ useT: () => (key: string) => key }));

afterEach(cleanup);

function Harness({ initial = {}, onPolicy }: { initial?: MCPToolPolicy; onPolicy: (p: MCPToolPolicy) => void }) {
  const [policy, setPolicy] = useState<MCPToolPolicy>(initial);
  return (
    <ToolPolicyEditor
      policy={policy}
      onChange={(p) => { setPolicy(p); onPolicy(p); }}
    />
  );
}

describe("ToolPolicyEditor conditions", () => {
  it("builds a rule with conditions, CEL and message in the contract shape", () => {
    let latest: MCPToolPolicy = {};
    render(<Harness onPolicy={(p) => { latest = p; }} />);

    fireEvent.click(screen.getByRole("button", { name: "policy.addRule" }));
    const rule = screen.getByTestId("policy-rule");
    fireEvent.change(within(rule).getByLabelText("policy.effect"), { target: { value: "allow" } });
    fireEvent.change(within(rule).getByLabelText("policy.pattern"), { target: { value: "search_logs" } });

    // New rules open expanded; add two conditions.
    const conditions = within(rule).getByTestId("conditions-editor");
    fireEvent.click(within(conditions).getByRole("button", { name: "policy.addCondition" }));
    fireEvent.click(within(conditions).getByRole("button", { name: "policy.addCondition" }));
    const [first, second] = within(conditions).getAllByTestId("condition-row");

    fireEvent.change(within(first).getByLabelText("policy.param"), { target: { value: "index" } });
    fireEvent.change(within(first).getByLabelText("policy.operator"), { target: { value: "regex" } });
    fireEvent.change(within(first).getByLabelText("policy.value"), { target: { value: "^logs-team-x(-[A-Za-z0-9_.*-]+)?$" } });

    fireEvent.change(within(second).getByLabelText("policy.param"), { target: { value: "filters.env" } });
    fireEvent.change(within(second).getByLabelText("policy.operator"), { target: { value: "in" } });
    const valuesInput = within(second).getByLabelText("policy.valuesPlaceholder");
    fireEvent.change(valuesInput, { target: { value: "stg" } });
    fireEvent.keyDown(valuesInput, { key: "Enter" });
    fireEvent.change(valuesInput, { target: { value: "dev" } });
    fireEvent.keyDown(valuesInput, { key: "Enter" });

    fireEvent.change(within(rule).getByLabelText(/policy.cel/), { target: { value: "size(args.query) < 500" } });
    fireEvent.change(within(rule).getByLabelText(/policy.message/), { target: { value: "team-x only" } });

    expect(serializePolicy(latest).rules).toEqual([
      {
        pattern: "search_logs",
        effect: "allow",
        users: [],
        groups: [],
        conditions: [
          { param: "index", op: "regex", value: "^logs-team-x(-[A-Za-z0-9_.*-]+)?$" },
          { param: "filters.env", op: "in", values: ["stg", "dev"] },
        ],
        cel: "size(args.query) < 500",
        message: "team-x only",
      },
    ]);
  });

  it("hides the value input for existence operators and drops the value", () => {
    let latest: MCPToolPolicy = {};
    render(
      <Harness
        initial={{ rules: [{ pattern: "x", effect: "deny", conditions: [{ param: "q", op: "equals", value: "a" }] }] }}
        onPolicy={(p) => { latest = p; }}
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: "policy.toggleRule" }));
    const row = screen.getByTestId("condition-row");
    fireEvent.change(within(row).getByLabelText("policy.operator"), { target: { value: "not_exists" } });
    expect(within(row).queryByLabelText("policy.value")).toBeNull();
    expect(latest.rules?.[0].conditions).toEqual([{ param: "q", op: "not_exists" }]);
  });

  it("reorders rules and shows the constraint badge", () => {
    let latest: MCPToolPolicy = {};
    render(
      <Harness
        initial={{ rules: [
          { pattern: "a", effect: "deny" },
          { pattern: "b", effect: "allow", cel: "true" },
        ] }}
        onPolicy={(p) => { latest = p; }}
      />,
    );
    expect(screen.getByTitle("policy.constrainedTitle")).toHaveTextContent("CEL");
    fireEvent.click(screen.getAllByRole("button", { name: "policy.moveUp" })[1]);
    expect(latest.rules?.map((r) => r.pattern)).toEqual(["b", "a"]);
  });

  it("asks to save first when the server has no id yet", () => {
    render(<Harness onPolicy={() => {}} />);
    expect(screen.getByText("policy.test.saveFirst")).toBeInTheDocument();
    expect(screen.queryByTestId("policy-test-panel")).toBeNull();
  });
});
