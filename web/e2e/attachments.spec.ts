import { test, expect, type Page } from "@playwright/test";
import { AGENTS, gotoApp, openNewChat, sendAndWaitForReply } from "./fixtures";

// Minimal 1x1 PNG.
const png = {
  name: "test-image.png",
  mimeType: "image/png",
  buffer: Buffer.from(
    "89504e470d0a1a0a0000000d4948445200000001000000010802000000907753de" +
      "0000000c4944415408d763f8cfc0000000020001e221bc330000000049454e44ae426082",
    "hex",
  ),
};

async function attach(page: Page) {
  const [chooser] = await Promise.all([
    page.waitForEvent("filechooser"),
    page.getByRole("button", { name: "Attach file" }).click(),
  ]);
  await chooser.setFiles(png);
}

test.describe("File attachments", () => {
  test.beforeEach(async ({ page }) => {
    await gotoApp(page);
    await openNewChat(page, AGENTS.attachments.name);
  });

  test("upload image and send with message", async ({ page }) => {
    await attach(page);
    // Preview in the composer, with the image thumbnail.
    await expect(page.getByRole("img", { name: png.name })).toBeVisible({ timeout: 3000 });

    const chatRequest = page.waitForRequest((r) => r.method() === "POST" && /\/api\/agents\/[^/]+\/chat$/.test(r.url()));
    await sendAndWaitForReply(page, "Look at this image");

    // The attachment travels with the message...
    const body = (await chatRequest).postDataJSON() as {
      messages: { role: string; content: string; attachments?: { filename: string; content_type: string; data: string }[] }[];
    };
    const sent = body.messages[body.messages.length - 1];
    expect(sent.content).toBe("Look at this image");
    expect(sent.attachments).toEqual([
      expect.objectContaining({ filename: png.name, content_type: png.mimeType, data: png.buffer.toString("base64") }),
    ]);
    // ...is shown in the user's message, and leaves the composer.
    await expect(page.getByTestId("user-message").last()).toContainText(png.name);
    await expect(page.getByRole("button", { name: `Remove ${png.name}` })).toHaveCount(0);
  });

  test("remove attachment before sending", async ({ page }) => {
    await attach(page);
    const remove = page.getByRole("button", { name: `Remove ${png.name}` });
    await expect(remove).toBeVisible({ timeout: 3000 });

    await remove.click();

    await expect(remove).toHaveCount(0);
    await expect(page.getByRole("img", { name: png.name })).toHaveCount(0);
  });
});
