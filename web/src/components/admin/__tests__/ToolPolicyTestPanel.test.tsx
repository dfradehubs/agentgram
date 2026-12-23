import React from "react";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ToolPolicyTestPanel } from "../ToolPolicyTestPanel";
import type { MCPToolPolicy } from "@/lib/types";

vi.mock("@/lib/i18n", () => ({
  useT: () => (key: string, vars?: Record<string, string | number>) =>
    vars ? `${key}:${Object.values(vars).join(",")}` : key,
}));

const policy: MCPToolPolicy = {
  rules: [
    {
      pattern: "search_logs",
      effect: "allow",
      groups: ["team-x"],
      conditions: [{ param: "index", op: "prefix", value: "logs-team-x", values: ["stale"] }],
      cel: " ",
    },
  ],
};

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

describe("ToolPolicyTestPanel", () => {
  const fetchMock = vi.fn();
  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal("fetch", fetchMock);
  });
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  function fill(args = '{"index":"logs-other"}') {
    fireEvent.change(screen.getByLabelText("policy.test.tool"), { target: { value: "search_logs" } });
    fireEvent.change(screen.getByLabelText("policy.test.email"), { target: { value: "ana@example.com" } });
    const groups = screen.getByLabelText("policy.groups");
    fireEvent.change(groups, { target: { value: "team-x" } });
    fireEvent.keyDown(groups, { key: "Enter" });
    fireEvent.change(screen.getByLabelText("policy.test.arguments"), { target: { value: args } });
  }

  it("posts the call with the unsaved, serialized policy and shows a denial", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({
      allowed: false,
      reason: "denied by rule 1: index does not start with logs-team-x",
      message: "team-x may only search its own indices",
      rule: 1,
    }));
    render(<ToolPolicyTestPanel serverId="logs mcp" policy={policy} />);
    fill();
    fireEvent.click(screen.getByRole("button", { name: "policy.test.run" }));

    const result = await screen.findByTestId("policy-test-result");
    expect(result).toHaveTextContent("policy.test.denied");
    expect(result).toHaveTextContent("policy.test.byRule:1");
    expect(result).toHaveTextContent("index does not start with logs-team-x");
    expect(result).toHaveTextContent("team-x may only search its own indices");

    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toMatch(/\/api\/admin\/mcp\/logs%20mcp\/tool-policy\/evaluate$/);
    expect(init.method).toBe("POST");
    expect(JSON.parse(init.body)).toEqual({
      tool: "search_logs",
      arguments: { index: "logs-other" },
      email: "ana@example.com",
      groups: ["team-x"],
      tool_policy: {
        rules: [{
          pattern: "search_logs",
          effect: "allow",
          users: [],
          groups: ["team-x"],
          conditions: [{ param: "index", op: "prefix", value: "logs-team-x" }],
        }],
      },
    });
  });

  it("shows an allowed decision with no deciding rule", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ allowed: true, reason: "allowed: no rule denies this call", rule: null }));
    render(<ToolPolicyTestPanel serverId="logs" policy={{}} />);
    fill('{"index":"logs-team-x-app"}');
    fireEvent.click(screen.getByRole("button", { name: "policy.test.run" }));
    const result = await screen.findByTestId("policy-test-result");
    expect(result).toHaveTextContent("policy.test.allowed");
    expect(result).toHaveTextContent("policy.test.noRule");
  });

  it("blocks invalid JSON arguments", () => {
    render(<ToolPolicyTestPanel serverId="logs" policy={{}} />);
    fill("[1, 2]");
    expect(screen.getByLabelText("policy.test.arguments")).toHaveAttribute("aria-invalid", "true");
    expect(screen.getByRole("button", { name: "policy.test.run" })).toBeDisabled();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("reports API errors", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ error: "invalid tool_policy: bad regex" }, 400));
    render(<ToolPolicyTestPanel serverId="logs" policy={{}} />);
    fill();
    fireEvent.click(screen.getByRole("button", { name: "policy.test.run" }));
    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("invalid tool_policy: bad regex"));
  });
});
