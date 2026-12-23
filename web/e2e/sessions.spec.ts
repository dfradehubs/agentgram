import { test, expect, type Page } from "@playwright/test";
import { AGENTS, gotoApp, openNewChat, sendAndWaitForReply } from "./fixtures";

// Sessions are shared by every spec (auth is off: one anonymous user), so each
// test names its conversations uniquely.
const unique = (label: string) => `${label} ${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`;

const sessionRow = (page: Page, name: string) =>
  page.getByRole("navigation").getByRole("listitem").filter({ hasText: name });

test.describe("Sessions", () => {
  test.beforeEach(async ({ page }) => {
    await gotoApp(page);
  });

  test("create new session by sending a message", async ({ page }) => {
    const name = unique("First session");
    await openNewChat(page, AGENTS.sessions.name);
    await sendAndWaitForReply(page, name);

    // The conversation shows up under the agent in the sidebar.
    await expect(sessionRow(page, name)).toBeVisible({ timeout: 10000 });
  });

  test("navigating between sessions keeps messages", async ({ page }) => {
    const a = unique("Session A");
    const b = unique("Session B");

    await openNewChat(page, AGENTS.sessions.name);
    await sendAndWaitForReply(page, a);
    await expect(sessionRow(page, a)).toBeVisible({ timeout: 10000 });

    // Second conversation with the same agent.
    await openNewChat(page, AGENTS.sessions.name);
    await expect(page.getByRole("main").getByText(a)).toHaveCount(0);
    await sendAndWaitForReply(page, b);
    await expect(sessionRow(page, b)).toBeVisible({ timeout: 10000 });

    // Back to the first one: its messages are loaded, the second's are not.
    // Look in the messages only: the chat header also shows the session name.
    await sessionRow(page, a).getByRole("button").first().click();
    await expect(page.getByTestId("user-message").getByText(a, { exact: true })).toBeVisible({ timeout: 10000 });
    await expect(page.getByRole("main").getByText(b, { exact: true })).toHaveCount(0);

    // And forth again.
    await sessionRow(page, b).getByRole("button").first().click();
    await expect(page.getByTestId("user-message").getByText(b, { exact: true })).toBeVisible({ timeout: 10000 });
  });

  test("delete session", async ({ page }) => {
    const keep = unique("Keep");
    const name = unique("Delete");
    await openNewChat(page, AGENTS.sessions.name);
    await sendAndWaitForReply(page, keep);
    await openNewChat(page, AGENTS.sessions.name);
    await sendAndWaitForReply(page, name);

    const row = sessionRow(page, name);
    await expect(row).toBeVisible({ timeout: 10000 });
    await row.hover();
    await row.getByRole("button", { name: "Session options" }).click();
    await page.getByRole("menuitem", { name: "Delete" }).click();

    // An undo bar replaces the row for a few seconds, then the session is
    // deleted server-side.
    const nav = page.getByRole("navigation");
    await expect(nav.getByRole("button", { name: "Undo" })).toBeVisible();
    await expect(nav.getByText(name)).toHaveCount(0);
    const deleted = await page.waitForResponse(
      (r) => r.request().method() === "DELETE" && /\/api\/agents\/[^/]+\/sessions\//.test(r.url()),
      { timeout: 15000 },
    );
    expect(deleted.ok()).toBeTruthy();
    await expect(nav.getByRole("button", { name: "Undo" })).toHaveCount(0);

    // Deleted server-side too: it does not come back after a reload.
    await gotoApp(page);
    await page.getByRole("navigation").getByRole("button").filter({ hasText: AGENTS.sessions.name }).first().click();
    await expect(sessionRow(page, keep)).toBeVisible({ timeout: 10000 });
    await expect(page.getByRole("navigation").getByText(name)).toHaveCount(0);
  });
});
