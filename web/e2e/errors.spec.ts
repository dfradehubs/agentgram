import { test, expect, type Page } from "@playwright/test";
import { AGENTS, gotoApp, openNewChat, MOCK_REPLY } from "./fixtures";

const CHAT_ROUTE = "**/api/agents/*/chat";

// The error banner (role=alert) carries the Retry action.
const errorBanner = (page: Page) =>
  page.getByRole("alert").filter({ has: page.getByRole("button", { name: "Retry", exact: true }) });

async function send(page: Page, text: string) {
  await page.getByPlaceholder("Type your message...").fill(text);
  await page.getByRole("button", { name: "Send message" }).click();
}

test.describe("Error handling", () => {
  test.beforeEach(async ({ page }) => {
    await gotoApp(page);
  });

  test("upstream agent error is shown to the user", async ({ page }) => {
    await openNewChat(page, AGENTS.failing.name);
    await send(page, "This agent always fails");

    // The agent's 503 becomes RUN_ERROR: shown at once (agent errors are not
    // retried), with a Retry action and no assistant reply.
    const alert = errorBanner(page);
    await expect(alert).toBeVisible({ timeout: 10000 });
    await expect(alert).toContainText("The agent response could not be completed.");
    // The user's message stays in the thread; there is no assistant reply.
    await expect(page.getByTestId("user-message")).toContainText("This agent always fails");
    await expect(page.getByTestId("assistant-message")).toHaveCount(0);
  });

  test("show error when agent does not respond", async ({ page }) => {
    // Route interception only works when the browser talks to the app directly.
    test.skip(!!process.env.STAGING, "Route interception does not work against staging (server-side proxy)");

    await openNewChat(page, AGENTS.errors.name);
    let attempts = 0;
    await page.route(CHAT_ROUTE, (route) => {
      attempts++;
      return route.abort("connectionrefused");
    });

    await send(page, "This message should fail");

    await expect(errorBanner(page)).toBeVisible({ timeout: 10000 });
    await expect(page.getByTestId("user-message")).toContainText("This message should fail");
    // Single-agent sends are not retried behind the user's back.
    expect(attempts).toBe(1);
  });

  test("retry after error", async ({ page }) => {
    test.skip(!!process.env.STAGING, "Route interception does not work against staging (server-side proxy)");

    await openNewChat(page, AGENTS.errors.name);
    await page.route(CHAT_ROUTE, (route) => route.abort("connectionrefused"));

    await send(page, "Message with retry");
    const banner = errorBanner(page);
    await expect(banner).toBeVisible({ timeout: 10000 });

    // The network is back: Retry resends the message and the reply arrives.
    await page.unroute(CHAT_ROUTE);
    await banner.getByRole("button", { name: "Retry", exact: true }).click();
    await expect(page.getByTestId("assistant-message").last()).toContainText(MOCK_REPLY, { timeout: 15000 });
    await expect(banner).toHaveCount(0);
  });
});
