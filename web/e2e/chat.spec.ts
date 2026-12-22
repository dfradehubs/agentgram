import { test, expect } from "@playwright/test";
import { AGENTS, gotoApp, openNewChat, sendAndWaitForReply, MOCK_REPLY } from "./fixtures";

test.describe("Basic chat", () => {
  test.beforeEach(async ({ page }) => {
    await gotoApp(page);
  });

  test("send message and receive streaming response", async ({ page }) => {
    await openNewChat(page, AGENTS.chat.name);

    const reply = await sendAndWaitForReply(page, "Hi, how are you?");

    // The user message is shown in the thread...
    await expect(page.getByTestId("user-message").last()).toContainText("Hi, how are you?");
    // ...and the mock agent's streamed reply echoes it (the API prefixes the
    // sender, e.g. "[anonymous]: ").
    await expect(reply).toContainText(/I received your message: ".*Hi, how are you\?"/);
    await expect(reply).toContainText(MOCK_REPLY);
  });

  test("input clears after sending", async ({ page }) => {
    const textarea = await openNewChat(page, AGENTS.chat.name);

    await textarea.fill("Test message");
    await page.getByRole("button", { name: "Send message" }).click();

    await expect(textarea).toHaveValue("");
  });

  test("copy conversation", async ({ page, context }) => {
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    await openNewChat(page, AGENTS.chat.name);
    await sendAndWaitForReply(page, "Test to copy");

    await page.getByRole("button", { name: "Copy conversation" }).click();

    // The conversation lands on the clipboard: the user message and the reply.
    await expect
      .poll(() => page.evaluate(() => navigator.clipboard.readText()), { timeout: 5000 })
      .toContain("Test to copy");
    const copied = await page.evaluate(() => navigator.clipboard.readText());
    expect(copied).toContain(MOCK_REPLY);
  });
});
