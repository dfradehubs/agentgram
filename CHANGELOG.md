# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/), and this project adheres to [Semantic Versioning](https://semver.org/).

## [0.16.1] - 2026-12-23

### Fixed

- **CEL rules that use `size()`.** `size()` counts the characters of an argument sent as JSON text, not its elements, so a `deny` rule such as `size(args.ids) == 0` could be avoided by sending `"[]"`. The call is now denied when the two sizes give different answers. Update if any of your tool policies use `size()`; other rules are not affected.

---

## [0.16.0] - 2026-12-23

### Added

- **Per-tool policies for MCP servers.** Ordered allow/deny rules by tool name (globs), user and group, with conditions on the call arguments (`equals`, `in`, `prefix`, `regex`…) or a CEL expression: for example, a group can call `search_logs` only on its own index. Also read-only callers, tool annotation overrides, a custom denial message and a dry-run. Policies apply on `/mcp`, toolsets, search mode and the web chat; anything that can't be evaluated is denied, and denials are audited.
- **Toolsets.** Named groups of tools served at their own endpoint, `/mcp/t/<id>`.
- **Search mode.** `?mode=search`, the `X-Agentgram-Tool-Mode` header or the `mcp_search_mode_threshold` setting replace a long tool list with `search_tools` and `call_tool`.
- **Admin tools over MCP** to manage toolsets and to test a tool policy.

### Changed

- **New enterprise console.** Redesigned shell, chat and admin pages in light and dark, a ⌘K command palette, a tool policy editor with a test panel, and a toolsets page.
- **Database migrations `000038` and `000039`** add the tool policy column and the toolsets table.

### Fixed

- **LLM models open again in the admin.** `GET /api/admin/llm/{id}` always returned 404.
- **A failed first message is no longer lost** together with its error, and the chat doesn't resend by itself while an error is shown.
- **Observability** drill-down and "Clear filters" update the view.
- **MCP access checks** no longer race with a configuration reload.

Guide: [Tool policies & toolsets](https://agentgram.eu/docs/tool-policies/).

---

## [0.15.1] - 2026-12-22

### Fixed

- **All-in-one image starts the API again.** `start-allinone.sh` exported `PORT=3000` for Next.js before starting the API, which then tried to bind the same port and exited, so `ghcr.io/dfradehubs/agentgram` served only the UI. Each process now gets its own port (`API_PORT`/`PORT`, default 8080; `WEB_PORT`, default 3000).

---

## [0.15.0] - 2026-12-22

### Added

- **Claude Enterprise-Managed Authorization (XAA).** Members of a Claude organization use the MCP connector without an interactive login: `POST /oauth/xaa/token` validates Claude's ID-JAG (Claude-issued mode) and its `private_key_jwt` client, finds the user in Keycloak by email and returns a regular Keycloak token of that user. Configured under `mcp_server.xaa`; off unless `issuer` is set. Setup in `docs/MCP.md`.

### Changed

- **Spec-compliant OAuth discovery (breaking).** `/.well-known/oauth-protected-resource` names the real authorization server, and Agentgram no longer serves RFC 8414 metadata for a foreign issuer (the mix-up RFC 8414 §3.3 tells clients to reject; it broke Codex CLI). The `/register` facade and `mcp_server.dcr_mode` are removed: clients register at the IdP (CIMD, DCR) or use a pre-registered `client_id`. Remove `MCP_SERVER_DCR_MODE` and any `/register` ingress rule.

### Fixed

- **MCP sessions survive API pod rotations.** Sessions live in Redis, owned by the caller and updated atomically; upstream tool lists are warmed up after a restart, so clients keep working across deploys.
- **Per-server credentials in the web MCP handlers.** Multi-server chats sent the first server's headers to every server; per-user servers without a credential for the caller are now refused instead of reusing someone else's client.
- **Tool names LLM providers accept.** Agent and MCP server IDs are validated so no listed tool name is rejected by Anthropic/OpenAI/Google.
- **Path traversal in the web `/auth` and `/api` proxies** closed.
- **HEIF decoding chain** patched (Next 16.3.3, sharp 0.35.4; `next/image` optimization off).

---

## [0.14.1] - 2026-11-09

### Fixed

- **MCP servers' tool lists stay fresh on every API pod.** Each pod listed a server's tools once, on first connect, and reused that list until it restarted: tools added upstream never showed up, and with more than one replica clients saw different catalogs depending on the pod they reached (saving the server in admin did not help). Shared servers now re-list their tools in the background every 5 minutes, riding the 30 s registry reload; a failed refresh keeps the previous list, and a server whose first initialize failed is retried. Per-user servers (forward auth, OAuth2, per-user bearer) still refresh on reconnect, since listing needs the caller's credentials.
- **Changed headers or auth take effect without a restart.** A server whose headers (e.g. a rotated static key), bearer token, OAuth2 settings, forward auth or per-user bearer rules change gets a new client; before, the old one kept the old credentials until the pod restarted.
- **No overlapping handshakes.** Init, background refresh, lazy init and reconnect of a server are serialized, so a reload during the first initialize no longer starts a second one, and an older listing never overwrites a reconnect's.
- **Data race on server config.** The registry rewrote each server's config on every reload without a lock while requests read it; it is now written only when it changes, under the server lock.

---

## [0.14.0] - 2026-08-21

### Added

- **Quickstart is one Compose file.** `curl` the root `docker-compose.yaml` and `docker compose up -d` opens the UI on `:3000`. A built-in demo agent is seeded so the first chat works without the admin panel. MCP snippets point at `http://localhost:8080/mcp` (the docs site `/mcp` was a 404).
- **First-run wizard** when no agents are registered: paste a REST, A2A or ADK URL. OIDC uses `{issuer}/.well-known/openid-configuration` (Keycloak paths remain as fallback). Basic auth is the documented production path before an IdP.
- **All-in-one image** `ghcr.io/dfradehubs/agentgram` (API + web). Laptop mode embeds Redis and PostgreSQL (`config.laptop.yaml`). The API can serve a static UI from `WEB_STATIC_DIR`.
- README demo GIF, compare page vs Open WebUI / MCPJungle / ContextForge / agentgateway, CONTRIBUTING, issue templates, and paste-ready Show HN notes.

---

---

## [0.13.0] - 2026-07-31

### Added

- **Administration tools on the MCP facade** (14 `admin_*` tools). Editors get agent and MCP-server CRUD; admins also get delete, audit log, observability metrics and global settings. Users with role `user` or `viewer` see none of them, so their tool list is unchanged. A tool call is replayed in-process against the existing `/api/admin` router, so validation, role gating, registry reloads and auditing stay in the handlers the web admin already uses. Credentials come back redacted, and sending a redacted value back in an update keeps the stored one, so a read-edit-write round-trip is safe. Write tools carry the MCP `readOnlyHint`/`destructiveHint`/`idempotentHint` annotations and an explicit "only on the user's specific request" warning so a conformant client asks for confirmation.
- **Admin operations are now in the audit log.** Every configuration change — from the web admin *or* from the new MCP tools — is recorded in `audit_events` with `resource_type="admin"`, `action=admin_create|admin_update|admin_delete` and `source=web|mcp`, including denied attempts. Request and response payloads are stored with credentials redacted. Previously these changes only reached the `audit_log` table, which has no HTTP endpoint, so they never appeared in the audit panel. The audit page gained an `admin` category filter.


---

## [0.12.2] - 2026-07-27

### Fixed

- MCP servers whose `tools/list` response exceeds 64KiB no longer fail with "unexpected end of JSON input". The SSE reader used the default `bufio.Scanner` token limit, which gzipped responses overflow easily, and returned an empty body silently instead of an error.


---

## [0.12.1] - 2026-07-24

### Fixed

- Assigning a non-admin role (e.g. editor) in Admin → Users no longer fails with "could not verify the user's groups in Keycloak". The redundant Keycloak group lookup was removed; bootstrap admins are still protected.
- Removed `viewer` from the role selector (identical to `user` today); the role remains in the backend for future read-only use.


---

## [0.12.0] - 2026-07-24

### Added

- **Granular roles** (`admin` > `editor` > `viewer` > `user`). Editors can view, create and edit agents, MCP servers and skills, but cannot delete them, manage their permissions, or access observability, audit, settings, users, LLM/providers or groups. Viewers have no admin-panel access. Roles are assigned by Google Workspace group (`editor_groups` / `viewer_groups` in config) or per-user in Admin → Users (now a role selector).

### Changed

- The `/admin` API and UI enforce per-role, per-action authorization instead of a binary admin gate. `GET /api/me` returns the caller's resolved role.


---

## [0.11.0] - 2026-07-24

### Added

- **Audit log** (Admin → Audit): detailed activity log of who ran what — the prompt sent, the response returned, tool calls (name/arguments/result), errors, duration, resource (agent/MCP/skill/group), MCP client and session. Captured across all surfaces (web chat, MCP chat, group debates, and the MCP facade used by Claude/Cursor/Codex). Filter by time range, member, category, and session; numeric pagination.
- Configurable retention from the central admin settings for both audit events and observability metrics (`audit_retention_days`, `observability_retention_days`), plus a content-truncation limit (`audit_max_content_chars`). The cleanup job reads retention from settings.

### Changed

- Skills reader: wider panel with proper scrolling, collapsible sidebar section, and frontmatter stripped from the displayed content.


---

## [0.10.0] - 2026-07-24

### Added

- **Skills**: reusable instruction documents managed centrally in Agentgram and served to MCP clients (Claude Code, Cursor, Codex) as tools. Admins create and edit skills from the Admin → Skills page, with access controlled per user and group like agents and MCP servers. Each skill is exposed as its own MCP tool (`skill__<id>`) that only appears for users who can access it; its content loads on demand when the tool is called.
- Sidebar **Skills** section so users can browse the skills they have access to and read their content, alongside Agents and Groups.


---

## [0.9.0] - 2026-07-23

### Added

- Per-model `Max tokens` override on the Admin LLM page (`0 = auto` uses the built-in per-role default). Applied across every role — moderator, summarizer, session namer, file processor, chart extractor, and MCP chat — and reloaded without restarting Agentgram.

### Fixed

- Group debates no longer abort with "moderator returned an invalid next-speaker response: empty response" when the moderator is a reasoning/thinking model. Such models spend hidden thinking tokens before their visible answer, and the previous 64-token cap left no room for the routing decision. Moderator and synthesis token budgets were raised accordingly.


---

## [0.8.0] - 2026-07-18

### Added

- Shared LLM Providers for Anthropic, Google, OpenAI, and OpenAI-compatible Custom Endpoints, with encrypted reusable credentials and an Admin Providers page.
- Configurable group descriptions published as MCP tool purposes so clients can choose the right group.

### Changed

- LLM models now reference a Provider instead of duplicating API keys and endpoints. Existing configurations are migrated losslessly and legacy columns remain synchronized for rollback.
- Summarizer, file processor, session namer, Slack summarizer, chart extractor, and group moderator configurations resolve dynamically, so Provider edits apply without restarting Agentgram.
- Group agents receive one bounded, attributed prompt containing the original request and previous agent contributions, including with custom templates that only consume the last message.

### Security

- Custom Endpoints use SSRF-safe transports, reject redirects and unsafe endpoint forms, and omit Authorization when no API key is configured.
- Disabled Providers cannot be bypassed by selecting a model explicitly, and Providers referenced by models cannot be deleted.

## [0.7.1] - 2026-07-17

### Added

- Typing `@` in a group chat now opens an accessible, keyboard-navigable list of agents and inserts the selected agent's canonical ID.

### Changed

- Moderator configuration is resolved for each web and MCP group request, so creating, enabling, changing, or deleting the moderator model takes effect without restarting Agentgram.
- Group moderation now treats replies that lack access, evidence, tooling, or certainty as unresolved and hands the request to another suitable agent when one remains.

### Fixed

- New LLM configurations default to enabled when the field is omitted, invalid roles are rejected, explicit default models are selected deterministically, and database iteration errors are no longer ignored.

## [0.7.0] - 2026-07-17

### Added

- **Moderated agent-group debates.** Groups now use a dedicated streaming endpoint where an LLM moderator selects speakers, agents share the evolving transcript, and multi-speaker runs can end with a concise synthesis. Optional `@mentions` constrain the roster without bypassing moderation.
- **Agent groups as MCP tools.** Every accessible group is exposed as a `group__<groupId>` tool with personal session continuity and bounded debate execution.
- **Runtime administration.** Administrators can configure debate timeouts, turn limits, and MCP execution limits from the new General Configuration panel. LLM models also support a custom OpenAI-compatible endpoint and the new `moderator` role.

### Changed

- Group creation and editing moved to the admin surface. Group sessions are personal, reconnectable, and consistently attributed by agent across text, tools, charts, and error events.
- Context propagation, deadlines, persistence finalization, and public error handling are now shared and bounded consistently across web and MCP group surfaces.

### Fixed

- Prevented direct 1:1 endpoints and transport retries from bypassing or duplicating moderated group runs.
- Fixed lost or misattributed chart-only responses, stale group selection, duplicated user prompts, expired MCP save contexts, and silent moderator/session-mapping persistence failures.
- Invalid moderator output now ends as an explicit incomplete/error result instead of a false successful debate.

## [0.6.1] - 2026-06-12

### Fixed

- **Agent response header timeout raised from 60s to 5 minutes.** Agents that fan out work (e.g. querying multiple providers at once) can take >150s before emitting the first byte; the previous 60s `ResponseHeaderTimeout` in the outbound transport aborted those requests with `net/http: timeout awaiting response headers`, and each automatic retry launched a duplicate full run against the agent. Applies to all agent protocols (REST/A2A/ADK). MCP tool calls keep their own `tool_call_timeout` cap.

## [0.6.0] - 2026-06-11

### Added

- **User identity forwarded to agents and MCP servers.** Every outbound request now carries `X-User-Email` and `X-User-Groups` headers with the calling user's email and groups, taken from the validated JWT/session claims. This applies to all agent protocols (REST/A2A/ADK), all MCP server calls (tool calls and the initialize handshake), and Slack-originated chats. Header values are sanitized against injection and the groups list is capped at 4KB (whole groups dropped past the limit, never truncated mid-value).

### Security

- The new identity headers are plain, unsigned assertions: downstream services should trust them only when the caller is provably agentgram (private network and/or the bearer API key). For cryptographic proof of identity, use `auth_type: forward`, where the service receives the user's signed JWT and can verify it itself.

## [0.5.0] - 2026-06-10

### Added

- **Explicit `priority` field on API key rules** (agents and MCP servers). When a user belongs to several groups that each have a rule, the matching group rule with the **lowest priority number** wins (evaluated ascending). A user-exact rule still always wins over group rules. The admin UI exposes a per-rule priority input (disabled for user rules, where it does not apply).

### Changed

- API key rule ordering is now driven by the explicit `priority` value instead of the implicit row order. Migration `000028` renames the internal `position` column to `priority` on `agent_api_key_rules` and `mcp_api_key_rules` (existing values preserved).

## [0.4.0] - 2026-06-10

### Added

- **MCP servers now have the same outbound auth model as agents.** Bearer mode gains a configurable auth header (`auth_header_name` — `Authorization` with `Bearer ` prefix by default, or any custom header such as `X-API-Key` verbatim) and **per user/group API key rules** (`api_key_rules`), resolved with precedence exact-user > first matching group (ordered) > the server's fallback key. agentgram can now authenticate to an MCP server as a service while sending a different key per calling user or group.
- Admin UI: the MCP form bearer section gains the auth header field and a per user/group rules editor (the rules editor component is now shared between the agent and MCP forms).

### Changed

- Bearer MCP servers configured with `api_key_rules` initialize lazily per user (like forward/oauth2 servers), so each request carries the calling user's resolved key. Static bearer servers (no rules) keep eager initialization with the shared token. API clients that omit `api_key_rules` on update do not wipe existing rules.

## [0.3.0] - 2026-06-10

### Added

- **Per-agent outbound authentication method**, mirroring the MCP server auth model. Agents now have an `auth_type` (`none` | `forward` | `bearer`; `oauth2` reserved for a future release) replacing the lone forward-authorization checkbox. In **bearer** mode, agentgram authenticates to the agent as a service with an API key sent on a **configurable header** (`Authorization` with `Bearer ` prefix by default, or any custom header such as `X-API-Key` verbatim).
- **Per user/group API key rules** (bearer mode): map a user email or group to a specific API key, with precedence exact-user > first matching group (ordered) > agent-level fallback key. This lets a gateway deployment authenticate to upstream agents with service keys while preserving per-user identity, instead of forwarding the user's JWT across token audiences/issuers the agent may not trust.
- Admin UI: authentication type selector on the agent form with a conditional bearer section (fallback key, auth header, and a rules editor).

### Compatibility

- Existing agents keep working: `forward_authorization: true` still means forward (`GetAuthType` fallback), the legacy flag stays in sync, and API clients that omit `api_key_rules` on update do not wipe existing rules.

## [0.2.3] - 2026-06-10

### Fixed

- MCP OAuth metadata now advertises a configurable set of extra scopes (`mcp_server.extra_scopes`) on top of the required base set, surfaced in both `oauth-protected-resource` (RFC 9728) and `oauth-authorization-server` (RFC 8414). Strict MCP clients request only the scopes advertised in the metadata, so an audience-mapper client scope was never requested and the upstream agent rejected the forwarded token with `401`. Deployments that enforce a token audience on the agent can now advertise their audience scope and have clients include it, while the gateway keeps a curated base scope set instead of exposing every realm scope.

## [0.2.2] - 2026-06-03

### Fixed

- Scroll-up during a streaming response now works. The scroll listeners were attached in a mount-time effect that captured a null container (the messages container renders conditionally), so they were never bound and the user's scroll could not detach auto-scroll. They are now attached via a callback ref when the container actually mounts.
- Switching agent and returning during an active run no longer corrupts the message (it used to show only the tail, mislabelled as "thinking"). Single-agent runs are buffered server-side, so the browser no longer resumes from the partial background reader — it reconnects via the same full-replay path used after a reload.

## [0.2.1] - 2026-06-03

### Fixed

- Live reconnect after a real page reload (F5) now works. Two bugs prevented it: the recovery effect ran before the restored session's messages had loaded and never retried (messages was not a dependency), and the per-session run-event buffer was reused across runs, so the replay hit a previous run's `RUN_FINISHED` and closed before the current run's events. The buffer is now reset at run start and recovery fires once messages arrive.

## [0.2.0] - 2026-06-03

### Added

- **Live reconnect to an in-flight run after a page reload.** Runs already survive a client disconnect on the server; now every AG-UI event is buffered in a Redis stream (`run_events:{sessionId}`, 10-min TTL) and a new endpoint `GET /api/agents/{agentId}/sessions/{sessionId}/stream` replays what was written and continues streaming live until the run finishes. The web client detects an active run on load and reconnects, so the agent's reply appears and keeps flowing token by token instead of only showing up when complete. Falls back to session polling when there is no active run to reconnect to. Applies to 1:1 agent chat; MCP and group sessions keep their existing behaviour.

## [0.1.3] - 2026-06-03

### Fixed

- Streaming responses now render incrementally (token by token) again. Next.js gzip compression was buffering `text/event-stream` responses and flushing them in large blocks, so the agent's reply only appeared once it was fully written. Compression is now disabled in Next (`compress: false`); static asset compression should be handled at the edge (ingress/CDN/service mesh).
- Reloading the page during an active run no longer fires a duplicate run. The backend keeps the run alive and persists the full reply when it finishes, so the client now polls the session for that reply and shows it once the run completes, only re-sending as a last resort if nothing arrives.

## [0.1.2] - 2026-06-03

### Fixed

- Chat auto-scroll robustness: the previous fix did not fully release the viewport while an agent was streaming. Reworked it into a pin-to-bottom model that distinguishes the app's own programmatic scroll from the user's, so scrolling up during streaming now reliably keeps the viewport in place and auto-scroll only re-engages when the user returns to the bottom or sends a new message.

## [0.1.1] - 2026-06-03

### Fixed

- Chat auto-scroll no longer traps the viewport at the bottom while an agent is streaming a response. Scrolling up now reliably yields control (detected via wheel/touch events), and auto-scroll only re-engages when the user returns to the bottom.

## [0.1.0] - 2026-06-03

### Added

- Initial public release.
