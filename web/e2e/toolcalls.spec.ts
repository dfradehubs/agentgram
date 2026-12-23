import { test, expect } from "@playwright/test";
import { AGENTS, gotoApp, openNewChat, sendAndWaitForReply } from "./fixtures";

// The mock agent streams a SearchTool call (args {"query": <message>}, result
// "Found 3 results for: <message>") before its text reply; asking for
// "several tools" adds a ProcessTool call.
test.describe("Tool calls", () => {
  test.beforeEach(async ({ page }) => {
    await gotoApp(page);
  });

  test("tool call streaming shows args and result", async ({ page }) => {
    await openNewChat(page, AGENTS.toolcalls.name);
    const reply = await sendAndWaitForReply(page, "Use a tool to search for information");

    const toolCall = reply.getByTestId("tool-call");
    await expect(toolCall).toHaveCount(1);
    await expect(toolCall).toContainText("SearchTool");
    await expect(toolCall).toContainText(/done/i);

    // Expand: arguments and result are shown.
    const header = toolCall.getByRole("button").first();
    await expect(header).toHaveAttribute("aria-expanded", "false");
    await header.click();
    await expect(header).toHaveAttribute("aria-expanded", "true");
    const panes = toolCall.locator("pre");
    await expect(panes.first()).toContainText('"query"');
    await expect(panes.first()).toContainText("Use a tool to search for information");
    await expect(panes.nth(1)).toContainText("Found 3 results for:");
  });

  test("multiple tool calls are shown in sequence", async ({ page }) => {
    await openNewChat(page, AGENTS.toolcalls.name);
    const reply = await sendAndWaitForReply(page, "Run several tools: search and process data");

    const toolCalls = reply.getByTestId("tool-call");
    await expect(toolCalls).toHaveCount(2);
    await expect(toolCalls.nth(0)).toContainText("SearchTool");
    await expect(toolCalls.nth(1)).toContainText("ProcessTool");
    for (const tc of await toolCalls.all()) await expect(tc).toContainText(/done/i);

    await expect(page.getByText("Unhandled Runtime Error")).toHaveCount(0);
  });
});
