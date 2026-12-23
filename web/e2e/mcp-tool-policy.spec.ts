import { test, expect, type APIRequestContext } from "@playwright/test";

// End-to-end coverage for MCP tool policies (incl. argument conditions and CEL),
// toolsets and search mode. Runs against docker/e2e/docker-compose.yaml:
// auth is off (every request is anonymous@localhost, an admin) and mock-mcp is
// a deterministic upstream exposing search_logs, get_pod_logs, delete_pod and
// restart_deployment.
//
// Admin calls go through the web proxy (baseURL); MCP calls go straight to the
// API, like an MCP client would.

const API = process.env.E2E_API_URL || "http://localhost:8080";
const MOCK_URL = process.env.E2E_MOCK_INTERNAL_URL || "http://mock-mcp:9100/mcp";
const SERVER = `e2e-logs-${Date.now().toString(36)}`;
const ME = "anonymous@localhost";

const policy = {
  rules: [
    {
      pattern: "search_logs",
      effect: "allow",
      users: [ME],
      conditions: [{ param: "index", op: "regex", value: "^logs-team-x(-[A-Za-z0-9_.*-]+)?$" }],
      message: "you may only search logs-team-x-* indices",
    },
    {
      pattern: "delete_*",
      effect: "deny",
      cel: "args.namespace.startsWith('prod')",
      message: "deleting in production namespaces is not allowed",
    },
    { pattern: "restart_deployment", effect: "deny", message: "restarts are disabled" },
  ],
};

type RPC = { result?: Record<string, unknown>; error?: { code: number; message: string } };

class MCP {
  private sid = "";
  private id = 0;
  constructor(private request: APIRequestContext, private path = "/mcp") {}

  async rpc(method: string, params: Record<string, unknown> = {}): Promise<RPC> {
    const res = await this.request.post(`${API}${this.path}`, {
      headers: {
        "Content-Type": "application/json",
        Accept: "application/json, text/event-stream",
        ...(this.sid ? { "Mcp-Session-Id": this.sid } : {}),
      },
      data: { jsonrpc: "2.0", id: ++this.id, method, params },
    });
    const sid = res.headers()["mcp-session-id"];
    if (sid) this.sid = sid;
    const text = await res.text();
    // Streamable HTTP may answer as SSE: take the last data: line.
    const body = text.trimStart().startsWith("{")
      ? text
      : text.split("\n").filter((l) => l.startsWith("data:")).map((l) => l.slice(5)).pop() || "{}";
    return JSON.parse(body) as RPC;
  }

  async init() {
    const r = await this.rpc("initialize", {
      protocolVersion: "2025-06-18",
      capabilities: {},
      clientInfo: { name: "e2e", version: "1" },
    });
    expect(r.error, JSON.stringify(r.error)).toBeUndefined();
    await this.rpc("notifications/initialized");
    return this;
  }

  async toolNames(): Promise<string[]> {
    const r = await this.rpc("tools/list");
    return ((r.result?.tools as { name: string }[]) || []).map((t) => t.name);
  }

  async call(name: string, args: Record<string, unknown>) {
    const r = await this.rpc("tools/call", { name, arguments: args });
    const result = (r.result || {}) as { isError?: boolean; content?: { text?: string }[] };
    return {
      isError: !!result.isError || !!r.error,
      text: (result.content || []).map((c) => c.text || "").join("\n") || r.error?.message || "",
    };
  }
}

const tool = (t: string) => `mcp_${SERVER}__${t}`;

test.describe.serial("MCP tool policies, toolsets and search mode", () => {
  test.beforeAll(async ({ request }) => {
    const res = await request.post("/api/admin/mcp", {
      data: { id: SERVER, name: "E2E logs", transport: "http", url: MOCK_URL, allowed_users: ["*"], tool_policy: policy },
    });
    expect(res.status(), await res.text()).toBe(201);
  });

  test.afterAll(async ({ request }) => {
    await request.delete(`/api/admin/mcp/${SERVER}`);
  });

  test("policy round-trips through the admin API", async ({ request }) => {
    const res = await request.get(`/api/admin/mcp/${SERVER}`);
    expect(res.ok()).toBeTruthy();
    const body = await res.json();
    expect(body.tool_policy.rules[0].conditions[0]).toEqual({
      param: "index",
      op: "regex",
      value: "^logs-team-x(-[A-Za-z0-9_.*-]+)?$",
    });
    expect(body.tool_policy.rules[1].cel).toBe("args.namespace.startsWith('prod')");
  });

  test("an invalid CEL expression is rejected on save", async ({ request }) => {
    const res = await request.put(`/api/admin/mcp/${SERVER}`, {
      data: {
        id: SERVER, name: "E2E logs", transport: "http", url: MOCK_URL,
        tool_policy: { rules: [{ pattern: "*", effect: "deny", cel: "args.index ==" }] },
      },
    });
    expect(res.status()).toBe(400);
  });

  test("argument conditions allow and deny calls over MCP", async ({ request }) => {
    const mcp = await new MCP(request).init();
    await expect.poll(() => mcp.toolNames(), { timeout: 30_000 }).toContain(tool("search_logs"));

    const ok = await mcp.call(tool("search_logs"), { index: "logs-team-x-api", query: "error" });
    expect(ok.isError, ok.text).toBe(false);
    expect(ok.text).toContain("logs-team-x-api");

    const denied = await mcp.call(tool("search_logs"), { index: "logs-billing", query: "error" });
    expect(denied.isError).toBe(true);
    expect(denied.text).toContain("you may only search logs-team-x-* indices");
  });

  test("CEL deny rule blocks production and fails closed without the argument", async ({ request }) => {
    const mcp = await new MCP(request).init();
    await expect.poll(() => mcp.toolNames(), { timeout: 30_000 }).toContain(tool("delete_pod"));

    const prod = await mcp.call(tool("delete_pod"), { namespace: "prod-eu", pod: "api-1" });
    expect(prod.isError).toBe(true);
    expect(prod.text).toContain("deleting in production namespaces is not allowed");

    const dev = await mcp.call(tool("delete_pod"), { namespace: "dev", pod: "api-1" });
    expect(dev.isError, dev.text).toBe(false);

    const missing = await mcp.call(tool("delete_pod"), { pod: "api-1" });
    expect(missing.isError).toBe(true);
  });

  test("a plain deny rule hides the tool and refuses calls by name", async ({ request }) => {
    const mcp = await new MCP(request).init();
    await expect.poll(() => mcp.toolNames(), { timeout: 30_000 }).toContain(tool("search_logs"));
    expect(await mcp.toolNames()).not.toContain(tool("restart_deployment"));
    const r = await mcp.call(tool("restart_deployment"), { namespace: "dev", name: "api" });
    expect(r.isError).toBe(true);
  });

  test("denials are recorded in the audit log", async ({ request }) => {
    await expect
      .poll(
        async () => {
          const res = await request.get(`/api/admin/audit?limit=200`);
          const body = await res.json();
          const events = (Array.isArray(body) ? body : body.events || []) as {
            status: string;
            error_type?: string;
            resource_id: string;
          }[];
          return events.filter(
            (e) => e.status === "denied" && e.error_type === "tool_policy" && e.resource_id.includes(SERVER),
          ).length;
        },
        { timeout: 15_000 },
      )
      .toBeGreaterThan(0);
  });

  test("evaluate endpoint explains decisions for other users and groups", async ({ request }) => {
    const teamPolicy = {
      rules: [
        {
          pattern: "search_logs",
          effect: "allow",
          groups: ["team-x"],
          conditions: [{ param: "index", op: "regex", value: "^logs-team-x(-[A-Za-z0-9_.*-]+)?$" }],
          message: "team-x may only search logs-team-x-* indices",
        },
      ],
    };
    const evaluate = (args: Record<string, unknown>, groups: string[]) =>
      request
        .post(`/api/admin/mcp/${SERVER}/tool-policy/evaluate`, {
          data: { tool: "search_logs", arguments: args, email: "bob@example.com", groups, tool_policy: teamPolicy },
        })
        .then((r) => r.json());

    const denied = await evaluate({ index: "logs-billing" }, ["team-x"]);
    expect(denied.allowed).toBe(false);
    expect(denied.rule).toBe(1);
    expect(denied.message).toBe("team-x may only search logs-team-x-* indices");

    expect((await evaluate({ index: "logs-team-x-web" }, ["team-x"])).allowed).toBe(true);
    // The rule only applies to team-x.
    expect((await evaluate({ index: "logs-billing" }, ["team-y"])).allowed).toBe(true);
  });

  test("toolsets narrow the catalog served at /mcp/t/<id>", async ({ request }) => {
    const id = `e2e-obs-${Date.now().toString(36)}`;
    const created = await request.post("/api/admin/toolsets", {
      data: { id, name: "E2E observability", tools: [`mcp_${SERVER}__search_*`, `mcp_${SERVER}__get_*`] },
    });
    expect(created.status(), await created.text()).toBe(201);
    try {
      const mcp = await new MCP(request, `/mcp/t/${id}`).init();
      await expect.poll(() => mcp.toolNames(), { timeout: 30_000 }).toContain(tool("search_logs"));
      const names = await mcp.toolNames();
      expect(names).toContain(tool("get_pod_logs"));
      expect(names).not.toContain(tool("delete_pod"));
      expect(names).not.toContain("list_agents");

      // Policies still apply inside a toolset.
      const denied = await mcp.call(tool("search_logs"), { index: "logs-billing", query: "x" });
      expect(denied.isError).toBe(true);
      // Tools outside the toolset cannot be called by name.
      const outside = await mcp.call(tool("delete_pod"), { namespace: "dev", pod: "a" });
      expect(outside.isError).toBe(true);
    } finally {
      await request.delete(`/api/admin/toolsets/${id}`);
    }

    const unknown = await request.post(`${API}/mcp/t/does-not-exist`, {
      headers: { "Content-Type": "application/json", Accept: "application/json, text/event-stream" },
      data: { jsonrpc: "2.0", id: 1, method: "tools/list" },
    });
    expect(unknown.status()).toBe(404);
  });

  test("search mode exposes search_tools + call_tool with the same policy", async ({ request }) => {
    const mcp = await new MCP(request, "/mcp?mode=search").init();
    expect((await mcp.toolNames()).sort()).toEqual(["call_tool", "search_tools"]);

    await expect
      .poll(async () => (await mcp.call("search_tools", { query: "search logs index", limit: 5 })).text, {
        timeout: 30_000,
      })
      .toContain(tool("search_logs"));

    const ok = await mcp.call("call_tool", { name: tool("search_logs"), arguments: { index: "logs-team-x-a", query: "q" } });
    expect(ok.isError, ok.text).toBe(false);
    const denied = await mcp.call("call_tool", { name: tool("search_logs"), arguments: { index: "logs-billing", query: "q" } });
    expect(denied.isError).toBe(true);
    expect(denied.text).toContain("you may only search logs-team-x-* indices");
  });

  test("admin MCP tools manage policies and toolsets", async ({ request }) => {
    const mcp = await new MCP(request).init();
    const names = await mcp.toolNames();
    for (const t of ["admin_get_mcp_server", "admin_update_mcp_server", "admin_evaluate_tool_policy", "admin_create_toolset"]) {
      expect(names).toContain(t);
    }

    const got = await mcp.call("admin_get_mcp_server", { id: SERVER });
    expect(got.isError, got.text).toBe(false);
    expect(got.text).toContain("^logs-team-x(-[A-Za-z0-9_.*-]+)?$");

    const evald = await mcp.call("admin_evaluate_tool_policy", {
      id: SERVER,
      body: { tool: "search_logs", arguments: { index: "logs-billing" }, email: ME, groups: [] },
    });
    expect(evald.isError, evald.text).toBe(false);
    expect(evald.text).toMatch(/"allowed":\s*false/);

    const tsId = `e2e-mcp-ts-${Date.now().toString(36)}`;
    const created = await mcp.call("admin_create_toolset", {
      body: { id: tsId, name: "From MCP", tools: [`mcp_${SERVER}__*`] },
    });
    expect(created.isError, created.text).toBe(false);
    const listed = await request.get(`/api/admin/toolsets/${tsId}`);
    expect(listed.ok()).toBeTruthy();
    await request.delete(`/api/admin/toolsets/${tsId}`);
  });
});
