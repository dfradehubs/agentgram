import { test, expect } from "@playwright/test";
import { AGENTS } from "./fixtures";

// Admin calls go through the web proxy (baseURL); /metrics is served by the
// API itself, which the web does not proxy.
const API = process.env.STAGING
  ? process.env.STAGING_API_URL || "https://agentgram.example.com"
  : process.env.E2E_API_URL || "http://localhost:8080";

const agent = AGENTS.metrics;

test.describe("Admin Metrics API", () => {
  // Window ends a minute ahead so events written just now are inside it.
  const range = () => {
    const to = new Date(Date.now() + 60_000).toISOString();
    const from = new Date(Date.now() - 24 * 60 * 60 * 1000).toISOString();
    return `from=${from}&to=${to}`;
  };

  // One worker: the per-resource and Prometheus checks count the chat sent here.
  test.describe.configure({ mode: "serial" });

  test.beforeAll(async ({ playwright }, testInfo) => {
    test.skip(!!process.env.STAGING, "needs the E2E mock agents");
    const request = await playwright.request.newContext({ baseURL: testInfo.project.use.baseURL });
    const res = await request.post(`/api/agents/${agent.id}/chat`, {
      data: { messages: [{ role: "user", content: "metrics api seed" }] },
    });
    expect(res.status()).toBe(200);
    expect(await res.text()).toContain("RUN_FINISHED");
    await expect
      .poll(async () => {
        const r = await request.get(`/api/admin/metrics/agents/${agent.id}?${range()}`);
        return r.ok() ? (await r.json()).total_requests : 0;
      }, { timeout: 10000 })
      .toBeGreaterThan(0);
    await request.dispose();
  });

  test("GET /api/admin/metrics/overview returns global stats", async ({ request }) => {
    const response = await request.get(`/api/admin/metrics/overview?${range()}`);
    expect(response.status()).toBe(200);

    const body = await response.json();
    expect(body).toHaveProperty("total_requests");
    expect(body).toHaveProperty("error_rate");
    expect(body).toHaveProperty("unique_users");
    expect(body.total_requests).toBeGreaterThan(0);
    expect(body.unique_users).toBeGreaterThan(0);
  });

  test("GET /api/admin/metrics/overview/timeline returns buckets", async ({ request }) => {
    const response = await request.get(`/api/admin/metrics/overview/timeline?${range()}&interval=1h`);
    expect(response.status()).toBe(200);

    const body = await response.json();
    expect(Array.isArray(body)).toBe(true);
    expect(body.length).toBeGreaterThan(0);
    expect(body[0]).toHaveProperty("timestamp");
    expect(body[0]).toHaveProperty("requests");
  });

  test("GET /api/admin/metrics/overview/top returns resource ranking", async ({ request }) => {
    const response = await request.get(`/api/admin/metrics/overview/top?${range()}&limit=100`);
    expect(response.status()).toBe(200);

    const body = (await response.json()) as { resource_type: string; resource_id: string; requests: number }[];
    expect(Array.isArray(body)).toBe(true);
    const row = body.find((r) => r.resource_type === "agent" && r.resource_id === agent.id);
    expect(row, `${agent.id} in the ranking`).toBeDefined();
    expect(row!.requests).toBeGreaterThan(0);
  });

  test("per-resource endpoints return correct data", async ({ request }) => {
    const base = `/api/admin/metrics/agents/${agent.id}`;

    const stats = await (await request.get(`${base}?${range()}`)).json();
    expect(stats.total_requests).toBeGreaterThan(0);
    expect(stats.error_rate).toBe(0);

    const timelineResp = await request.get(`${base}/timeline?${range()}&interval=1h`);
    expect(timelineResp.status()).toBe(200);
    const timeline = await timelineResp.json();
    expect(timeline.reduce((n: number, b: { requests: number }) => n + b.requests, 0)).toBe(stats.total_requests);

    const usersResp = await request.get(`${base}/users?${range()}`);
    expect(usersResp.status()).toBe(200);
    const users = (await usersResp.json()) as { user_email: string }[];
    expect(users.map((u) => u.user_email)).toContain("anonymous@localhost");

    const errorsResp = await request.get(`${base}/errors?${range()}`);
    expect(errorsResp.status()).toBe(200);
    expect(await errorsResp.json()).toEqual([]);
  });

  test("Prometheus /metrics endpoint accessible", async ({ request }) => {
    const response = await request.get(`${API}/metrics`);
    expect(response.status()).toBe(200);

    const body = await response.text();
    expect(body).toContain("agentgram_chat_requests_total");
    expect(body).toMatch(new RegExp(`agentgram_chat_requests_total\\{[^}]*resource_id="${agent.id}"[^}]*\\} [1-9]`));
  });
});
