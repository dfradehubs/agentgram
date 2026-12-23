import { test, expect, type APIRequestContext } from "@playwright/test";

// Configures an MCP tool policy and a toolset through the admin UI, then checks
// the effect over MCP. Runs against docker/e2e/docker-compose.yaml (auth off,
// mock-mcp upstream). See mcp-tool-policy.spec.ts for the API-level coverage.

const API = process.env.E2E_API_URL || "http://localhost:8080";
const MOCK_URL = process.env.E2E_MOCK_INTERNAL_URL || "http://mock-mcp:9100/mcp";
const SERVER = `e2e-ui-${Date.now().toString(36)}`;
const ME = "anonymous@localhost";

async function mcpCall(request: APIRequestContext, path: string, name: string, args: Record<string, unknown>) {
  const headers = { "Content-Type": "application/json", Accept: "application/json, text/event-stream" };
  const init = await request.post(`${API}${path}`, {
    headers,
    data: { jsonrpc: "2.0", id: 1, method: "initialize", params: { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "e2e-ui", version: "1" } } },
  });
  const sid = init.headers()["mcp-session-id"];
  const res = await request.post(`${API}${path}`, {
    headers: { ...headers, "Mcp-Session-Id": sid },
    data: { jsonrpc: "2.0", id: 2, method: name === "tools/list" ? "tools/list" : "tools/call", params: name === "tools/list" ? {} : { name, arguments: args } },
  });
  const text = await res.text();
  const body = text.trimStart().startsWith("{") ? text : text.split("\n").filter((l) => l.startsWith("data:")).map((l) => l.slice(5)).pop() || "{}";
  return JSON.parse(body) as { result?: { isError?: boolean; content?: { text?: string }[]; tools?: { name: string }[] } };
}

test.describe.serial("Admin UI: tool policies and toolsets", () => {
  test.beforeAll(async ({ request }) => {
    const res = await request.post("/api/admin/mcp", {
      data: { id: SERVER, name: "E2E UI logs", transport: "http", url: MOCK_URL, allowed_users: ["*"] },
    });
    expect(res.status(), await res.text()).toBe(201);
  });

  test.afterAll(async ({ request }) => {
    await request.delete(`/api/admin/mcp/${SERVER}`);
  });

  test("build an argument-constrained rule, dry-run it and save it", async ({ page, request }) => {
    await page.goto(`/admin/mcp?edit=${SERVER}`);
    const editor = page.getByTestId("tool-policy-editor");
    await expect(editor).toBeVisible({ timeout: 15_000 });

    await editor.getByRole("button", { name: "Add rule" }).click();
    const rule = editor.getByTestId("policy-rule").last();
    await rule.getByLabel("Tool pattern").fill("search_logs");
    await rule.getByLabel("Effect").selectOption("allow");
    const toggle = rule.getByRole("button", { name: /Show details of rule/ });
    if (!(await rule.getByTestId("conditions-editor").isVisible())) await toggle.click();

    const users = rule.getByLabel("Users", { exact: true });
    await users.fill(ME);
    await users.press("Enter");

    await rule.getByRole("button", { name: "Add condition" }).click();
    const cond = rule.getByTestId("condition-row").last();
    await cond.getByLabel("Parameter").fill("index");
    await cond.getByLabel("Operator").selectOption("regex");
    await cond.getByLabel("Value").fill("^logs-team-x(-[A-Za-z0-9_.*-]+)?$");
    await rule.getByLabel(/Denial message/).fill("you may only search logs-team-x-* indices");

    // Dry-run the unsaved policy.
    const panel = page.getByTestId("policy-test-panel");
    await panel.getByLabel("Tool", { exact: true }).fill("search_logs");
    await panel.getByLabel("Caller email").fill(ME);
    await panel.getByLabel("Arguments (JSON)").fill('{"index":"logs-billing"}');
    await panel.getByRole("button", { name: "Evaluate" }).click();
    const result = page.getByTestId("policy-test-result");
    await expect(result).toContainText("Denied");
    await expect(result).toContainText("you may only search logs-team-x-* indices");

    await panel.getByLabel("Arguments (JSON)").fill('{"index":"logs-team-x-api"}');
    await panel.getByRole("button", { name: "Evaluate" }).click();
    await expect(result).toContainText("Allowed");

    await page.getByRole("button", { name: "Save changes" }).click();

    // Stored as the contract shape…
    await expect
      .poll(async () => (await (await request.get(`/api/admin/mcp/${SERVER}`)).json()).tool_policy?.rules?.[0], { timeout: 10_000 })
      .toMatchObject({
        pattern: "search_logs",
        effect: "allow",
        users: [ME],
        conditions: [{ param: "index", op: "regex", value: "^logs-team-x(-[A-Za-z0-9_.*-]+)?$" }],
        message: "you may only search logs-team-x-* indices",
      });

    // …and enforced over MCP.
    const toolName = `mcp_${SERVER}__search_logs`;
    await expect
      .poll(async () => ((await mcpCall(request, "/mcp", "tools/list", {})).result?.tools || []).map((t) => t.name), { timeout: 30_000 })
      .toContain(toolName);
    const denied = await mcpCall(request, "/mcp", toolName, { index: "logs-billing", query: "x" });
    expect(denied.result?.isError).toBe(true);
    expect(denied.result?.content?.[0]?.text).toContain("you may only search logs-team-x-* indices");
    const ok = await mcpCall(request, "/mcp", toolName, { index: "logs-team-x-api", query: "x" });
    expect(ok.result?.isError).toBeFalsy();
  });

  test("the tool policies overview lists the server's rules", async ({ page }) => {
    await page.goto("/admin/policies");
    await expect(page.getByText(SERVER).or(page.getByText("E2E UI logs")).first()).toBeVisible({ timeout: 15_000 });
  });

  test("create a toolset from the UI and serve it at /mcp/t/<id>", async ({ page, request }) => {
    const id = `e2e-ui-ts-${Date.now().toString(36)}`;
    await page.goto("/admin/toolsets");
    await page.getByRole("button", { name: "New toolset" }).first().click();

    const form = page.locator("form").last();
    await form.getByPlaceholder("sre").fill(id);
    await form.locator("input").nth(1).fill("E2E UI toolset");
    const tools = form.getByPlaceholder(/published tool names or globs/);
    await tools.fill(`mcp_${SERVER}__search_*`);
    await tools.press("Enter");
    await form.locator('button[type="submit"]').click();

    await expect(page.getByText(id).first()).toBeVisible({ timeout: 10_000 });
    try {
      await expect
        .poll(async () => ((await mcpCall(request, `/mcp/t/${id}`, "tools/list", {})).result?.tools || []).map((t) => t.name), { timeout: 30_000 })
        .toEqual([`mcp_${SERVER}__search_logs`]);
    } finally {
      await request.delete(`/api/admin/toolsets/${id}`);
    }
  });
});
