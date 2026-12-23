import { test as setup, expect, type APIRequestContext } from "@playwright/test";
import { AGENTS, LLM, MOCK_AGENT_URL } from "./fixtures";

// Registers the agents and the LLM model the specs rely on, through the admin
// API (via the web proxy, like the admin UI). Idempotent: existing resources
// are updated in place, so it can run against a stack that is already seeded.
// Skipped against staging, which has its own agents.

async function upsert(request: APIRequestContext, path: string, id: string, body: Record<string, unknown>) {
  const existing = await request.get(`${path}/${id}`);
  const res = existing.ok()
    ? await request.put(`${path}/${id}`, { data: body })
    : await request.post(path, { data: body });
  expect(res.ok(), `upsert ${path}/${id}: ${res.status()} ${await res.text()}`).toBeTruthy();
}

setup("seed agents and LLM model", async ({ request }) => {
  setup.skip(!!process.env.STAGING, "staging has its own agents");

  const common = {
    category: "e2e",
    protocol: "custom",
    allowed_groups: ["*"],
  };
  for (const agent of Object.values(AGENTS)) {
    await upsert(request, "/api/admin/agents", agent.id, {
      ...common,
      id: agent.id,
      name: agent.name,
      description: agent.path === "/chat"
        ? "Mock REST agent: streams tool calls and an echo reply."
        : "Mock REST agent whose upstream always answers 503.",
      endpoint: `${MOCK_AGENT_URL}${agent.path}`,
    });
  }

  await upsert(request, "/api/admin/llm-providers", LLM.provider.id, {
    id: LLM.provider.id,
    name: LLM.provider.name,
    provider_type: "custom",
    endpoint: `${MOCK_AGENT_URL}/v1/chat/completions`,
    enabled: true,
  });
  await upsert(request, "/api/admin/llm", LLM.model.id, {
    id: LLM.model.id,
    name: LLM.model.name,
    provider_id: LLM.provider.id,
    model: LLM.model.model,
    role: "moderator",
    enabled: true,
  });
});
