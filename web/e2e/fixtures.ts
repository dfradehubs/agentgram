import { expect, type Page } from "@playwright/test";

// Fixtures registered by seed.setup.ts against docker/e2e/docker-compose.yaml.
// The agents live on mock-agent (api/test/mock-agent), reachable from the API
// container at MOCK_AGENT_URL.
export const MOCK_AGENT_URL = process.env.E2E_MOCK_AGENT_INTERNAL_URL || "http://mock-agent:9000";

// The API rate-limits chat per agent and user (60/min, burst 6) and auth is
// off, so every spec is the same anonymous user: each spec chats with its own
// mock agent to stay within the burst. They all stream a SearchTool call (two
// calls when asked for "several tools") and then a text reply that echoes the
// user message.
const mockAgent = (id: string, name: string) => ({ id, name, path: "/chat" });

export const AGENTS = {
  chat: mockAgent("e2e-chat", "E2E Chat Agent"),
  sessions: mockAgent("e2e-sessions", "E2E Sessions Agent"),
  toolcalls: mockAgent("e2e-toolcalls", "E2E Tools Agent"),
  errors: mockAgent("e2e-errors", "E2E Errors Agent"),
  attachments: mockAgent("e2e-attachments", "E2E Attachments Agent"),
  observability: mockAgent("e2e-observability", "E2E Observability Agent"),
  metrics: mockAgent("e2e-metrics", "E2E Metrics Agent"),
  // Answers every chat with HTTP 503 {"error":"mock upstream unavailable"}.
  failing: { id: "e2e-failing", name: "E2E Failing Agent", path: "/chat/error" },
} as const;

export const LLM = {
  provider: { id: "e2e-mock-llm", name: "E2E Mock LLM" },
  model: { id: "e2e-moderator", name: "E2E Moderator", model: "mock-moderator" },
} as const;

// The mock agent's text reply always ends with this sentence.
export const MOCK_REPLY = "This is a mock response from the REST agent.";

/** Loads the app and waits for the sidebar agent list. */
export async function gotoApp(page: Page) {
  await page.goto("/");
  await expect(page.getByRole("navigation").getByText("Agents", { exact: true }).first()).toBeVisible({ timeout: 15000 });
}

/**
 * Selects an agent in the sidebar and starts a new conversation with it;
 * returns the message textarea.
 */
export async function openNewChat(page: Page, agentName: string) {
  const entry = page.getByRole("navigation").getByRole("option").filter({ hasText: agentName });
  const agentButton = entry.getByRole("button").filter({ hasText: agentName }).first();
  // Clicking an expanded agent collapses it: only expand when needed.
  if ((await agentButton.getAttribute("aria-expanded")) !== "true") await agentButton.click();
  await entry.getByRole("button", { name: "New conversation" }).click();
  const textarea = page.getByPlaceholder("Type your message...");
  await expect(textarea).toBeVisible({ timeout: 10000 });
  return textarea;
}

/** Sends a message and waits until the assistant reply has finished streaming. */
export async function sendAndWaitForReply(page: Page, text: string) {
  const textarea = page.getByPlaceholder("Type your message...");
  await textarea.fill(text);
  await page.getByRole("button", { name: "Send message" }).click();
  const reply = page.getByTestId("assistant-message").last();
  await expect(reply).toContainText(MOCK_REPLY, { timeout: 15000 });
  // Streaming done: the send button is back (the stop button replaces it while streaming).
  await expect(page.getByRole("button", { name: "Send message" })).toBeVisible({ timeout: 15000 });
  return reply;
}
