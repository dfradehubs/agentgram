import { test, expect, type Page } from "@playwright/test";
import { LLM } from "./fixtures";

// seed.setup.ts registers the LLM.provider (custom, OpenAI-compatible, served
// by mock-agent) and the LLM.model (role moderator) these tests rely on.

const row = (page: Page, text: string) => page.locator("tbody tr").filter({ hasText: text });

test.describe("Admin LLM", () => {
  test.beforeEach(async ({ page }) => {
    await page.goto("/admin/llm");
    await expect(page.getByRole("heading", { name: "LLM Models" })).toBeVisible({ timeout: 10000 });
  });

  test("show LLM models table", async ({ page }) => {
    for (const name of ["ID", "Name", "Provider", "Model", "Role", "Status", "Actions"]) {
      await expect(page.getByRole("columnheader", { name, exact: true })).toBeVisible();
    }

    const seeded = row(page, LLM.model.id);
    await expect(seeded).toContainText(LLM.model.name);
    await expect(seeded).toContainText(`${LLM.provider.name} (custom)`);
    await expect(seeded).toContainText(LLM.model.model);
    await expect(seeded).toContainText("Group Moderator");
    await expect(seeded).toContainText("Active");
  });

  test("create and delete an LLM model", async ({ page, request }) => {
    const id = `e2e-chat-${Date.now().toString(36)}`;
    await page.getByRole("button", { name: "New model" }).first().click();
    await expect(page.getByRole("heading", { name: "New LLM model" })).toBeVisible();

    await page.getByLabel("ID", { exact: true }).fill(id);
    await page.getByLabel("Name", { exact: true }).fill("Test Model E2E");
    await page.getByLabel("Provider", { exact: true }).selectOption(LLM.provider.id);
    await page.getByLabel("Model", { exact: true }).fill("mock-chat");
    await page.getByLabel("Role", { exact: true }).selectOption("chat");
    await page.getByRole("button", { name: "Create model" }).click();

    // Back on the list, with the new row.
    await expect(page.getByRole("heading", { name: "LLM Models" })).toBeVisible();
    const created = row(page, id);
    await expect(created).toContainText("Test Model E2E");
    await expect(created).toContainText("mock-chat");
    const stored = await (await request.get(`/api/admin/llm/${id}`)).json();
    expect(stored).toMatchObject({ id, name: "Test Model E2E", provider_id: LLM.provider.id, model: "mock-chat", role: "chat" });

    // Delete it (behind a confirm dialog).
    page.once("dialog", (dialog) => dialog.accept());
    await created.getByRole("button", { name: "Delete Test Model E2E" }).click();
    await expect(created).toHaveCount(0);
    expect((await request.get(`/api/admin/llm/${id}`)).status()).toBe(404);
  });

  test("edit an existing model", async ({ page, request }) => {
    await row(page, LLM.model.id).getByRole("button", { name: `Edit ${LLM.model.name}` }).click();

    await expect(page.getByRole("heading", { name: `Edit: ${LLM.model.name}` })).toBeVisible({ timeout: 5000 });
    await expect(page.getByText("Back to LLM models")).toBeVisible();
    // The ID is immutable; the form is prefilled.
    await expect(page.getByLabel("ID", { exact: true })).toBeDisabled();
    await expect(page.getByLabel("ID", { exact: true })).toHaveValue(LLM.model.id);
    await expect(page.getByLabel("Provider", { exact: true })).toHaveValue(LLM.provider.id);

    const maxTokens = String(1000 + Math.floor(Math.random() * 9000));
    await page.getByLabel("Max tokens", { exact: true }).fill(maxTokens);
    await page.getByRole("button", { name: "Save changes" }).click();

    await expect(page.getByRole("heading", { name: "LLM Models" })).toBeVisible();
    const stored = await (await request.get(`/api/admin/llm/${LLM.model.id}`)).json();
    expect(stored.max_tokens).toBe(Number(maxTokens));
  });

  test("return to list from form", async ({ page }) => {
    await page.getByRole("button", { name: "New model" }).first().click();
    await expect(page.getByRole("heading", { name: "New LLM model" })).toBeVisible();

    await page.getByText("Back to LLM models").click();

    await expect(page.getByRole("heading", { name: "LLM Models" })).toBeVisible();
    await expect(page.getByRole("columnheader", { name: "ID", exact: true })).toBeVisible();
  });
});
