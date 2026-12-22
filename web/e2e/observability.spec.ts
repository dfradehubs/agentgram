import { test, expect, type Page, type APIRequestContext } from "@playwright/test";
import { AGENTS, gotoApp, openNewChat, sendAndWaitForReply } from "./fixtures";

// The dashboard reads chat_events, which the API records for every chat. To
// have something to show, the suite first chats with the observability agent
// (success) and the failing agent (error) through the API.

const ME = "anonymous@localhost";

async function chat(request: APIRequestContext, agentId: string, text: string) {
  const res = await request.post(`/api/agents/${agentId}/chat`, {
    data: { messages: [{ role: "user", content: text }] },
  });
  expect(res.status()).toBe(200);
  return res.text(); // the whole SSE stream: the run has finished
}

async function agentRequests(request: APIRequestContext, agentId: string): Promise<number> {
  const to = new Date(Date.now() + 60_000).toISOString();
  const from = new Date(Date.now() - 24 * 3600_000).toISOString();
  const res = await request.get(`/api/admin/metrics/agents/${agentId}?from=${from}&to=${to}`);
  return res.ok() ? ((await res.json()).total_requests as number) : 0;
}

const kpi = (page: Page, label: string) =>
  page.getByTestId("kpi-strip").locator(":scope > div").filter({ has: page.getByText(label, { exact: true }) });

const rangeSelect = (page: Page) => page.getByRole("combobox").filter({ has: page.locator("option[value='90d']") });

// One worker: the tests share the traffic generated once in beforeAll.
test.describe.configure({ mode: "serial" });

test.beforeAll(async ({ playwright }, testInfo) => {
  const request = await playwright.request.newContext({ baseURL: testInfo.project.use.baseURL });
  const stream = await chat(request, AGENTS.observability.id, "Observability seed");
  expect(stream).toContain("RUN_FINISHED");
  expect(await chat(request, AGENTS.failing.id, "Observability seed error")).toContain("RUN_ERROR");
  // chat_events are written asynchronously.
  await expect.poll(() => agentRequests(request, AGENTS.observability.id), { timeout: 10000 }).toBeGreaterThan(0);
  await expect.poll(() => agentRequests(request, AGENTS.failing.id), { timeout: 10000 }).toBeGreaterThan(0);
  await request.dispose();
});

test.describe("Admin Observability", () => {
  test.beforeEach(async ({ page }) => {
    await page.goto("/admin/observability");
    await expect(page.getByRole("heading", { name: "Observability" })).toBeVisible({ timeout: 10000 });
  });

  test("show global view with cards and range controls", async ({ page }) => {
    // Range selector: 1h … 90d, 24h by default.
    const range = rangeSelect(page);
    await expect(range).toHaveValue("24h");
    await expect(range.locator("option")).toHaveText(["1h", "4h", "12h", "24h", "7d", "30d", "90d"]);

    for (const label of ["Total Requests", "Error Rate", "P95 latency", "Active users"]) {
      await expect(kpi(page, label)).toBeVisible({ timeout: 10000 });
    }
    await expect(kpi(page, "Total Requests")).not.toContainText(/^Total Requests0$/);
    await expect(kpi(page, "Active users")).not.toContainText(/^Active users0$/);
  });

  test("changing time range updates data", async ({ page }) => {
    await expect(kpi(page, "Total Requests")).toBeVisible({ timeout: 10000 });

    for (const [value, days] of [["7d", 7], ["30d", 30]] as const) {
      const refetch = page.waitForRequest((r) => r.url().includes("/api/admin/metrics/overview?"));
      await rangeSelect(page).selectOption(value);
      const from = new Date(new URL((await refetch).url()).searchParams.get("from")!);
      const spanDays = (Date.now() - from.getTime()) / 86_400_000;
      expect(spanDays).toBeGreaterThan(days - 0.1);
      expect(spanDays).toBeLessThan(days + 0.1);
      await expect(kpi(page, "Total Requests")).toBeVisible();
    }
  });

  test("show timeline activity section", async ({ page }) => {
    await expect(page.getByRole("heading", { name: "Activity", exact: true })).toBeVisible({ timeout: 10000 });
    await expect(page.getByRole("heading", { name: "Average latency", exact: true })).toBeVisible();
  });

  test("show top resources table", async ({ page }) => {
    await expect(page.getByRole("heading", { name: "Top Resources" })).toBeVisible({ timeout: 10000 });
    await expect(page.getByRole("link", { name: AGENTS.observability.name })).toBeVisible();
    await expect(page.getByRole("link", { name: AGENTS.failing.name })).toBeVisible();
  });

  test("navigate to agent detail from top resources", async ({ page }) => {
    await page.getByRole("link", { name: AGENTS.observability.name }).click();

    await expect(page).toHaveURL(new RegExp(`[?&]r=agent:${AGENTS.observability.id}$`));
    // The resource filter now shows the agent, and the cards are its own.
    // (trigger and removable chip both carry the name)
    await expect(page.getByRole("button", { name: AGENTS.observability.name }).first()).toBeVisible();
    await expect(page.getByRole("button", { name: "Clear filters" })).toBeVisible();
    await expect(kpi(page, "Total Requests")).toBeVisible();
    await expect(page.getByRole("heading", { name: "Recent errors" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Users", exact: true })).toBeVisible();
    await expect(page.getByText(ME).first()).toBeVisible();
  });
});

test.describe("Admin Observability - Resource detail", () => {
  test("agent detail shows timeline, errors, and users", async ({ page }) => {
    await page.goto(`/admin/observability?r=agent:${AGENTS.failing.id}`);
    await expect(page.getByRole("heading", { name: "Observability" })).toBeVisible({ timeout: 10000 });

    await expect(page.getByRole("button", { name: AGENTS.failing.name }).first()).toBeVisible({ timeout: 10000 });
    await expect(rangeSelect(page)).toHaveValue("24h");
    // Every chat with this agent failed.
    await expect(kpi(page, "Error Rate")).toContainText("100.0%", { timeout: 10000 });
    await expect(page.getByRole("heading", { name: "Activity", exact: true })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Recent errors" })).toBeVisible();
    await expect(page.getByText("No errors in the period")).toHaveCount(0);
    await expect(page.getByRole("heading", { name: "Users", exact: true })).toBeVisible();
    await expect(page.getByText(ME).first()).toBeVisible();
  });

  test("return to global view from detail", async ({ page }) => {
    await page.goto("/admin/observability");
    await page.getByRole("link", { name: AGENTS.observability.name }).click();
    await expect(page).toHaveURL(/[?&]r=agent:/);

    await page.getByRole("button", { name: "Clear filters" }).click();

    await expect(page).toHaveURL(/\/admin\/observability$/);
    await expect(page.getByRole("button", { name: "All resources" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Top Resources" })).toBeVisible();
  });
});

test.describe("Observability - Chat → metrics flow", () => {
  test("send chat and verify metrics update", async ({ page, request }) => {
    const before = await agentRequests(request, AGENTS.observability.id);

    await gotoApp(page);
    await openNewChat(page, AGENTS.observability.name);
    await sendAndWaitForReply(page, "Observability test");

    await expect.poll(() => agentRequests(request, AGENTS.observability.id), { timeout: 10000 }).toBe(before + 1);

    // The agent's detail view shows the new count.
    await page.goto(`/admin/observability?r=agent:${AGENTS.observability.id}`);
    await expect(kpi(page, "Total Requests")).toContainText(String(before + 1), { timeout: 10000 });
  });
});

test.describe("Web Metrics Endpoint", () => {
  test("GET /api/web-metrics returns Prometheus format", async ({ request }) => {
    const response = await request.get("/api/web-metrics");
    expect(response.status()).toBe(200);
    expect(response.headers()["content-type"]).toContain("text/plain");
    expect(await response.text()).toContain("agentgram_web");
  });

  test("POST /api/web-metrics accepts metrics", async ({ request }) => {
    const response = await request.post("/api/web-metrics", {
      data: { name: "ttfb", labels: { agent_id: "test-agent" }, value: 0.5 },
    });
    expect(response.status()).toBe(200);
    expect((await response.json()).ok).toBe(true);
  });

  test("POST /api/web-metrics rejects unknown metrics", async ({ request }) => {
    const response = await request.post("/api/web-metrics", {
      data: { name: "unknown_metric", labels: {}, value: 1 },
    });
    expect(response.status()).toBe(400);
  });
});
