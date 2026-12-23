# Agentgram MCP - Integrate agents into Claude Code, Cursor and Codex

Agentgram exposes an MCP (Model Context Protocol) endpoint that lets you use the deployed agents as tools from Claude Code, Cursor, or any compatible MCP client.

The server implements the OAuth flow in a standard way: **Protected Resource Metadata (RFC 9728)** pointing at the real **Authorization Server (RFC 8414)**, Keycloak. Every client needs the URL `https://agentgram.example.com/mcp`; how it identifies itself to the IdP is described in [Client registration](#client-registration). The per-client instructions below use a pre-registered public client, **`agentgram-mcp`** (`mcp_server.client_id`), which works for every client from any network. The examples assume Keycloak with a realm `mcp-servers` and a client scope `mcp:agentgram` that puts Agentgram's URL in the token audience (`mcp_server.extra_scopes`); adapt names to your IdP.

## Client registration

The MCP specification (2026-07-28) lists three ways for a client to identify itself to the authorization server, and conformant clients try them in this order. Agentgram never registers clients itself: all three happen at your IdP.

| Order | Mechanism | Status here |
|---|---|---|
| 1 | **Pre-registered client** | e.g. `agentgram-mcp` (public, PKCE). Recommended: works from anywhere, for every client. |
| 2 | **Client ID Metadata Document (CIMD)** | The `client_id` is an https URL whose JSON describes the client; the IdP fetches it. Keycloak supports it behind the `cimd` feature; restrict it to an allow-list of client domains (e.g. claude.ai), and Claude and Claude Code connect with no setup at all. |
| 3 | **Dynamic Client Registration (RFC 7591)** | Deprecated by the spec, kept for older clients. Many deployments restrict the IdP's registration endpoint to trusted networks, in which case it answers `403` to a laptop. |

Members of a Claude organization can also connect without any login at all through **Enterprise-Managed Authorization** (XAA): see [XAA](#xaa-claude-enterprise-managed-authorization).

## Requirements

- [Claude Code](https://claude.com/claude-code) (CLI) or any compatible MCP client
- An account at the identity provider Agentgram is configured with, with access to at least one agent or MCP server

## Setup

### Claude Code

```bash
claude mcp add --transport http agentgram https://agentgram.example.com/mcp --client-id agentgram-mcp
```

Then log in:

```bash
claude mcp login agentgram
```

(or, inside a session, `/mcp`, select agentgram, **Authenticate**). Claude Code follows the protected-resource metadata to the IdP, opens the browser for the login and requests exactly the scopes the metadata advertises — the authorize URL carries `client_id=agentgram-mcp`, the scopes and `resource=https://agentgram.example.com/`. `--client-id` is what keeps it from attempting Dynamic Client Registration, which fails with `403` wherever the IdP's registration endpoint is network-restricted.

**Already had agentgram configured without `--client-id`?** The stored entry has no client id, so every (re)authentication goes to DCR and fails. Remove and re-add it:

```bash
claude mcp remove agentgram
claude mcp add --transport http agentgram https://agentgram.example.com/mcp --client-id agentgram-mcp
claude mcp login agentgram
```

Equivalently, add `"oauth": {"clientId": "agentgram-mcp"}` to the `agentgram` entry under `mcpServers` in `~/.claude.json` (or in the project's `.mcp.json`).

**Recommended**: increase the MCP output token limit for long agent responses. Add this to `~/.claude/settings.json`:

```json
{
  "env": {
    "MAX_MCP_OUTPUT_TOKENS": "50000"
  }
}
```

This allows responses of up to 50K tokens (the default is 25K). Agents like logs-agent or sentry-agent can return detailed responses with tables and breakdowns that need more space.

**Recommended**: allow the agentgram tools automatically to prevent the confirmation prompt from blocking the parallel execution of multiple agents:

```json
{
  "permissions": {
    "allow": [
      "mcp__agentgram__*"
    ]
  }
}
```

Without this, Claude Code asks for confirmation on every tool call, which prevents running several agents in parallel (the first agent's prompt blocks the second).

### Cursor

In `~/.cursor/mcp.json` (global) or `.cursor/mcp.json` (project):

```json
{
  "mcpServers": {
    "agentgram": {
      "type": "http",
      "url": "https://agentgram.example.com/mcp",
      "client_id": "agentgram-mcp"
    }
  }
}
```

> Without `client_id`, Cursor runs Dynamic Client Registration (RFC 7591) against the `registration_endpoint` advertised by the IdP, which fails if that endpoint is network-restricted. With it, Cursor skips DCR.

### Cursor automations

Cursor's **automations** (background agents) reuse the same MCP configuration (`~/.cursor/mcp.json` or `.cursor/mcp.json`). Once the `agentgram` block above is added, it is also available to the automations; each one will use the already-authorized OAuth token.

### Codex CLI

Put the server in `~/.codex/config.toml` **with its scopes**, then log in:

```toml
[mcp_servers.agentgram]
url = "https://agentgram.example.com/mcp"
scopes = ["openid", "profile", "email", "groups", "offline_access", "mcp:agentgram"]

[mcp_servers.agentgram.oauth]
client_id = "agentgram-mcp"
```

```bash
codex mcp login agentgram
```

One browser tab, the IdP login, done. Each setting avoids a different failure:

- **`oauth.client_id`.** Without it Codex tries Dynamic Client Registration against the IdP's `registration_endpoint`, which fails if that endpoint is network-restricted. Name the pre-registered public client instead.
- **`scopes`.** Without it Codex requests the *union* of the `scopes_supported` advertised by the authorization server and by the protected resource. When the IdP realm is shared by several MCP servers, that union includes scopes (`basic`, other servers' `mcp:*`) the `agentgram-mcp` client may not request, and Keycloak answers `error=invalid_scope`. Codex then **retries with no scopes at all** and reports `Successfully logged in`, but that second token lacks `mcp:agentgram`, the scope that puts `https://agentgram.example.com` in the token's audience, so every tool call is rejected by the agent with `401`. Listing the six scopes is what makes the first attempt succeed and the token usable.

> **Why not `codex mcp add`?** It works, but it starts the OAuth flow immediately and has no `--scopes` flag, so you get two browser tabs: one with `invalid_scope`, one that says "Authentication complete", and a token that cannot call tools. If you used it, finish with `codex mcp login agentgram --scopes openid,profile,email,groups,offline_access,mcp:agentgram`, which replaces the stored token; adding `scopes` to `config.toml` as above makes every future login right without the flag.

Codex listens on `http://127.0.0.1:<random port>/callback`; the Keycloak client accepts any port there. Requires Agentgram **0.15.0 or later**: older releases published authorization-server metadata under their own origin and Codex rejected it (see [Troubleshooting](#oauth-authorization-server-issuer-does-not-match-authorization-metadata-origin)).

### Generic (any MCP client)

The Agentgram MCP server uses HTTP Streamable transport with OAuth2 PKCE:

| Parameter | Value |
|---|---|
| **URL** | `https://agentgram.example.com/mcp` |
| **Transport** | HTTP (Streamable) |
| **OAuth2 Authorization Server (effective)** | `https://keycloak.example.com/realms/mcp-servers` (the `authorize`/`token` endpoints point there) |
| **Client ID** | `agentgram-mcp` (public, PKCE, no secret) |
| **Callback** | `http://localhost:<port>/callback` (dynamic port; the Keycloak client allows a wildcard in `redirectUris`) |
| **Scopes** | `openid profile email groups offline_access mcp:agentgram` (exactly these; see the Codex note about `scopes_supported` unions) |
| **Protected Resource Metadata** | `https://agentgram.example.com/.well-known/oauth-protected-resource` |
| **Authorization Server Metadata** | `https://keycloak.example.com/.well-known/oauth-authorization-server/realms/mcp-servers` (served by the IdP, not by Agentgram) |
| **Client registration** | Pre-registered `agentgram-mcp`, CIMD or the IdP's DCR; see [Client registration](#client-registration) |

> **The client only needs the `/mcp` URL.** The `oauth-protected-resource` document names the real authorization server (`https://keycloak.example.com/realms/mcp-servers`), and RFC 8414 discovery resolves against the IdP. Agentgram does **not** publish authorization-server metadata under its own domain: doing so means returning a document whose `issuer` belongs to another origin, which RFC 8414 §3.3 requires clients to reject (mix-up / impersonation, §6.2) and which broke strict clients such as Codex CLI.
>
> Practical consequence: a client that supports neither a configured `client_id` nor CIMD, and demands DCR, depends on the IdP's registration endpoint being reachable. Agentgram used to answer DCR itself with a canned `/register` (and the `mcp_server.dcr_mode` setting); that facade is gone, because clients only reached it through the non-compliant metadata described above.

## Authentication

The first time you use the MCP, your client will redirect you to the identity provider to log in. The token is stored locally and refreshed automatically.

In Claude Code:

```
/mcp
# Select agentgram -> Authenticate
# The browser opens -> Log in with Google -> Done
```

To re-authenticate or clear credentials:

```
/mcp
# Select agentgram -> Clear authentication
```

## Available tools

Tools are generated dynamically based on the agents you have access to. Each agent is exposed as an `ask_<agent-id>` tool:

| Tool | Agent | Description |
|---|---|---|
| `ask_docs-agent` | Docs Agent | Knowledge base search across runbooks and documentation |
| `ask_db-agent` | Database Agent | Database infrastructure (instances, secrets, metadata) |
| `ask_kube-agent` | Kubernetes Agent | Management of K8s clusters, pods, deployments, logs |
| `ask_metrics-agent` | Metrics Agent | Querying Prometheus/Grafana metrics |
| `ask_logs-agent` | Logs Agent | Log analysis in OpenSearch |
| `ask_traces-agent` | Traces Agent | Distributed traces with Grafana Tempo |
| `ask_coding-agent` | Coding Agent | Code and PR operations on GitHub |
| `ask_sentry-agent` | Sentry Agent | Errors, stack traces, and performance in Sentry |
| `list_agents` | (utility) | Lists all available agents |

Each tool accepts:
- `question` (required): The question or task for the agent
- `session_id` (optional): Session ID to continue a previous conversation

Beyond agents, the same endpoint exposes:

| Tool pattern | What it is |
|---|---|
| `group__<group-id>` | A moderated multi-agent debate across an agent group |
| `mcp_<server-id>__<tool>` | A tool of an upstream MCP server registered in Agentgram |
| `skill__<skill-id>` | A stored instruction document, returned verbatim on call |
| `admin_*` | Administration tools (see below) |

## Administration tools

If your role is `editor` or `admin`, the toolset also includes the administration
surface, so you can manage the instance from your MCP client. Ordinary users see
none of these tools.

| Tool | Role | Operation |
|---|---|---|
| `admin_list_agents` / `admin_get_agent` | editor | Read the full admin configuration of agents |
| `admin_create_agent` / `admin_update_agent` | editor | Register or reconfigure an agent |
| `admin_delete_agent` | admin | Delete an agent |
| `admin_list_mcp_servers` / `admin_get_mcp_server` | editor | Read the full admin configuration of MCP servers |
| `admin_create_mcp_server` / `admin_update_mcp_server` | editor | Register or reconfigure an MCP server |
| `admin_delete_mcp_server` | admin | Delete an MCP server |
| `admin_query_audit` | admin | Query the audit log (filters: `from`, `to`, `user`, `group`, `resource_type`, `session`, `limit`, `offset`) |
| `admin_metrics` | admin | Query observability metrics (`scope`: `global`/`user`/`agent`/`mcp`, `view`: `stats`/`timeline`/`top`/`users`/`errors`/`error_events`) |
| `admin_get_settings` / `admin_update_settings` | admin | Read and change the instance-wide runtime settings |
| `admin_evaluate_tool_policy` | editor | Test whether a caller may call a tool with given arguments (stored or unsaved policy; nothing is called upstream) |
| `admin_list_toolsets` / `admin_get_toolset` | editor | Read toolsets |
| `admin_create_toolset` / `admin_update_toolset` | editor | Create or change a toolset |
| `admin_delete_toolset` | admin | Delete a toolset |

Notes:

- **Same code path as the web admin.** A tool call is replayed against the
  `/api/admin` router in-process, so validation, permissions and side effects
  (such as reloading the agent registry) behave identically.
- **Write tools are annotated.** They carry the MCP `destructiveHint` /
  `readOnlyHint` annotations and an explicit warning in their description, so a
  conformant client asks you to confirm before running one. Only your explicit
  request should trigger them.
- **Credentials are redacted.** Bearer tokens, API keys, OAuth2 client secrets and
  header values come back as `"***"`. Sending a redacted value back in an update
  keeps the stored credential, so a read-edit-write round-trip is safe.
- **Everything is audited.** Every administrative change — from the web admin or
  from these tools — is recorded with your identity, the payload (redacted), the
  outcome and the originating surface. Denied attempts are recorded too.
- `admin_query_audit` truncates conversation text to 500 characters; the web admin
  shows it in full.

## Per-tool policy on upstream MCP servers

Access to an upstream MCP server (`allowed_users` / `allowed_groups`) is all or
nothing. A **tool policy** narrows it per tool, so you can, for example, register
a Kubernetes MCP server for the whole team but keep `delete_*` and
`exec_command` to the SRE group. It is edited in the admin panel (MCP server
form → *Tool policy*) or sent as `tool_policy` to
`POST/PUT /api/admin/mcp` and `admin_create_mcp_server` /
`admin_update_mcp_server`:

```json
{
  "tool_policy": {
    "rules": [
      { "pattern": "delete_*",     "effect": "allow", "groups": ["/sre"] },
      { "pattern": "delete_*",     "effect": "deny" },
      { "pattern": "exec_command", "effect": "deny", "users": ["intern@example.com"] }
    ],
    "read_only_groups": ["/support"],
    "read_only_users": [],
    "annotation_overrides": { "get_secret": "destructive" }
  }
}
```

- **Rules** are evaluated top to bottom and the **first match wins**. `pattern` is
  a glob over the upstream tool name (`*`, `?`, `[a-z]`). A rule with no users and
  no groups applies to everyone; `"*"` in `users` also means everyone. When no rule
  matches, the tool is allowed — an empty policy changes nothing.
- **Read-only callers** (`read_only_users` / `read_only_groups`) only get tools
  classified as read-only, even when a rule allows something else. A tool is
  read-only when its `annotation_overrides` entry says `read_only`, or — absent an
  override — when the upstream server declares `readOnlyHint: true`. Tools with no
  annotations are treated as **not** read-only (fail closed).
- **Annotation overrides** (keyed by exact upstream tool name, value `read_only`
  or `destructive`) correct what the upstream declares. They feed the read-only
  check and the `readOnlyHint` / `destructiveHint` annotations Agentgram publishes
  to MCP clients (upstream annotations are passed through otherwise).
- **Enforced everywhere.** Denied tools disappear from `tools/list` and from the
  tool list the web chat offers to the model, and a call by name is refused on
  both the MCP endpoint and the web chat paths (single and multi-server). The
  policy narrows the server-level permission; admins are not exempt.
- **Every denial is audited** (`audit_events`, `status=denied`,
  `error_type=tool_policy`, `source=mcp|web`).
- On update, omitting `tool_policy` keeps the stored policy; `{}` clears it. Every
  other omitted field is reset, so send the complete server back.

### Argument conditions and CEL

A rule can also look at the **arguments** of a call. Example: the `logs-mcp`
server has a `search_logs(index, query)` tool, and members of `team-x` may only
search their own indices:

```json
{
  "pattern": "search_logs",
  "effect": "allow",
  "groups": ["team-x"],
  "conditions": [
    { "param": "index", "op": "regex", "value": "^logs-team-x(-[A-Za-z0-9_.*-]+)?$" }
  ],
  "message": "team-x may only search logs-team-x-* indices"
}
```

- **`conditions`** — all must hold. `param` is a dot path into the call's
  `arguments` (`index`, `filters.env`). Operators: `equals`, `not_equals`,
  `prefix`, `regex`, `not_regex` (with `value`), `in`, `not_in` (with `values`),
  `exists`, `not_exists`. Non-string arguments compare as their JSON text (`42`,
  `true`). Regexes are RE2 and are **not** anchored for you: write `^…$`, and allow
  only the characters you expect: with `.*` or `prefix`, a value such as
  `logs-team-x-a,logs-billing` passes and many search APIs read it as two indices. A missing
  argument makes the positive operators false and the negative ones
  (`not_equals`, `not_in`, `not_regex`, `not_exists`) true. Wrapping a value in a
  list or object (or in JSON inside a string) doesn't get past a rule: a `deny` rule matches if any nested value
  does, and `prefix`, `regex` and the negative operators in an `allow` rule must hold for all of them.
- **`cel`** — a [CEL](https://cel.dev) boolean expression for anything the
  operators can't say. Variables: `args` (the arguments), `tool`, `server` and
  `user` (`user.email`, `user.groups`). E.g.
  `args.owner == user.email` or
  `'sre' in user.groups || !args.namespace.startsWith('prod')`. Expressions are
  type-checked when the policy is saved (a syntax error is a `400`), run with a
  cost limit and a 50 ms timeout. **An evaluation error denies the call**, for
  allow and deny rules alike (fail closed): e.g. `args.region == 'eu'` when the
  call has no `region`. Guard optional arguments with `has(args.region)`. A
  comparison that doesn't match while the value is nested in the argument
  (`args.env == 'prod'` with `["prod"]`), or has the same text in another type
  (`args.force == true` with `"true"`), is an error too. So is one against an
  argument too large to inspect: over 5,000 values, or a JSON string over 64 KB
  (the same limit makes a `deny` rule with conditions match).
- **`message`** — what the caller is told when the rule denies a call (the model
  in the web chat, or the MCP client as an `isError` result).

How a rule with conditions/CEL ("constraints") decides, for a caller and tool it
matches:

| Rule | Constraints hold | Constraints fail |
|---|---|---|
| `allow` + constraints | allowed (stop) | **denied** (stop) — "allow only if" |
| `deny` + constraints | **denied** (stop) | rule skipped, evaluation continues |

Constraints are checked **at call time** on every path (direct `tools/call`,
`call_tool` in search mode, toolsets, web chat). `tools/list` has no arguments,
so constrained rules never hide a tool there. Denials are audited with the
refused arguments.

**Testing a policy before saving it.** The admin form's *Test a call* box, the
`admin_evaluate_tool_policy` tool and
`POST /api/admin/mcp/{id}/tool-policy/evaluate` all take
`{tool, arguments, email, groups, tool_policy?}` and answer
`{allowed, reason, message, rule}` without calling the upstream:

```bash
curl -s -X POST https://agentgram.example.com/api/admin/mcp/logs-mcp/tool-policy/evaluate \
  -H 'Content-Type: application/json' \
  -d '{"tool":"search_logs","arguments":{"index":"logs-billing"},"email":"ana@example.com","groups":["team-x"]}'
# {"allowed":false,"reason":"tool rule 1 (search_logs) only allows calls where index regex \"^logs-team-x(-[A-Za-z0-9_.*-]+)?$\"",
#  "message":"team-x may only search logs-team-x-* indices","rule":1}
```

## Progressive tool discovery

With many upstream servers a caller can face hundreds of tools: every schema costs
client context, models pick the wrong tool more often, and some clients cap the
tool count. Agentgram offers two remedies.

### Search mode

In search mode `tools/list` returns just two meta-tools:

| Tool | Arguments | What it does |
|---|---|---|
| `search_tools` | `query` (required), `limit` (default 10, max 50) | Ranks the caller's catalog by name and description and returns matching tools with their `inputSchema` |
| `call_tool` | `name` (required), `arguments` (object) | Calls a tool found with `search_tools` |

Search results and `call_tool` go through exactly the same permission, tool-policy
and toolset checks as a direct call; calling a tool directly by its real name
keeps working too. An empty query lists the catalog alphabetically.

Search mode is chosen per connection, in this order:

1. `?mode=search` or `?mode=full` on the URL (`https://agentgram.example.com/mcp?mode=search`);
2. the `X-Agentgram-Tool-Mode: search|full` request header;
3. the runtime setting **`mcp_search_mode_threshold`** (*General configuration* →
   *MCP* → "Search mode above N tools"): when the caller's catalog has more than N
   tools, search mode kicks in. `0` (the default) disables the automatic switch.

### Toolsets

A **toolset** is an admin-defined slice of the catalog served at its own URL:

```
https://agentgram.example.com/mcp/t/<toolset-id>
```

It lists glob patterns over *published* tool names (e.g. `mcp_kubernetes__*`,
`ask_logs-agent`, `skill__*`). Through that URL a client sees and can call only
matching tools — always intersected with the caller's own permissions and tool
policies, never widening them. Search mode works inside a toolset too
(`/mcp/t/sre?mode=search`). An unknown toolset id answers HTTP 404 with a JSON-RPC
error; a failed lookup answers 500. Toolsets are cached for 30 seconds per API
replica (changes made through the same replica apply at once).

Toolsets are managed in the admin panel (*Toolsets*), with the
`admin_*_toolset(s)` MCP tools, or via `GET/POST /api/admin/toolsets` and
`GET/PUT/DELETE /api/admin/toolsets/{id}` (editors create and edit, admins delete). Toolset URLs share the host's OAuth
protected-resource metadata and token audience with `/mcp`, so a client that is
already signed in to `/mcp` reuses the same login.

## Usage examples

### Investigate an incident

```
Ask logs-agent if there are errors in the last 30 minutes of the payment-api service.
Then ask traces-agent for traces with 5xx errors in the same service.
Finally, ask metrics-agent for the CPU and memory usage of payment-api in the last hour.
```

### Kubernetes operations

```
Ask kube-agent how many pods there are in the production namespace and whether any are in CrashLoopBackOff.
```

### Query internal knowledge

```
Ask docs-agent about the rollback procedure for the main database.
```

### Analyze errors in Sentry

```
Ask sentry-agent for the most frequent errors in the last hour in the example-web project.
```

### Query database infrastructure

```
Ask db-agent about the status of the database instances and whether there are any active alerts.
```

### Combining agents

```
I need to investigate why the search-api service is slow:
1. Ask metrics-agent for the p99 latency metrics of search-api in the last hour
2. Ask traces-agent for the slowest traces of search-api
3. Ask logs-agent if there are any related errors or warnings
```

## XAA: Claude Enterprise-Managed Authorization

Members of a Claude organization can use the agentgram connector **without logging in**: Claude vouches for the user with a signed assertion (an ID-JAG, [Identity Assertion JWT Authorization Grant](https://datatracker.ietf.org/doc/draft-ietf-oauth-identity-assertion-authz-grant/)) and gets a token silently. Agentgram implements the **Claude-issued** mode, which works with any IdP (the IdP-issued mode needs an IdP that can mint ID-JAGs itself); the only trusted issuer is your Claude organization (`mcp_server.xaa.issuer`). It currently requires Keycloak as the authorization server.

### How it works

```
Claude ──POST token (jwt-bearer, ID-JAG, private_key_jwt)──▶ proxy in front of Keycloak
                                                                  │ client_id is Claude's
                                                                  ▼
                                                     agentgram /oauth/xaa/token
   1. Claude's client:  private_key_jwt, keys from its CIMD document (fixed URL)
   2. The ID-JAG:       trusted issuer only, ES256/RS256, typ oauth-id-jag+jwt,
                        aud = Keycloak issuer, client_id, exp/iat/nbf (60 s skew),
                        jti single use (Redis), email in xaa.allowed_email_domains
   3. The user:         found in Keycloak by email, linked to the IdP `agentgram-xaa`
   4. The token:        agentgram signs its own assertion for that user and trades
                        it with Keycloak (JWT authorization grant, client agentgram-xaa,
                        on the public token endpoint: Keycloak derives the audience
                        it accepts from the URL the request arrives on)
                                                                  │
Claude ◀──────────── Keycloak access token of the user (groups, aud), no refresh token
```

Keycloak cannot take Claude's assertion directly: its JWT authorization grant only resolves users already linked to the assertion's identity provider, and Claude identifies users by email. The token Claude ends up with is a normal Keycloak token of the user, so groups, permissions and the audience the agents check work as with an interactive login. A request that fails on Agentgram's side (Keycloak or Claude's keys unreachable) answers `temporarily_unavailable` and does not consume the assertions, so Claude can retry them.

`/oauth/xaa/token` should **not** be exposed publicly: route only `/mcp` and `/.well-known/` to the API from outside, and let only the proxy in front of Keycloak reach `/oauth/xaa/token` (e.g. with a network policy).

### Turning it on

1. **Key pair**, as single-line base64 DER (a quoted YAML string would fold a PEM's newlines):

   ```bash
   openssl ecparam -name prime256v1 -genkey -noout -out xaa.pem
   openssl pkcs8 -topk8 -nocrypt -in xaa.pem -outform DER | base64 | tr -d '\n'   # signing_key
   openssl ec -in xaa.pem -pubout -out xaa.pub.pem                                 # for Keycloak
   ```
2. **Keycloak**, in the realm of `mcp_server.issuer`:
   - enable the `cimd` feature (Claude authenticates with its CIMD confidential client);
   - create an identity provider `agentgram-xaa` of type JWT authorization grant, issuer `https://<server.host>/oauth/xaa`, verifying signatures with `xaa.pub.pem`;
   - create a confidential client `agentgram-xaa` allowed to use that grant and to request the scope that carries Agentgram's audience (e.g. `mcp:agentgram`); note its secret;
   - give that client's service account the `view-users` and `manage-users` roles of `realm-management` (agentgram looks users up by email and links them to the identity provider).
3. **Proxy in front of Keycloak**: forward `POST /realms/<realm>/protocol/openid-connect/token` requests with `grant_type=urn:ietf:params:oauth:grant-type:jwt-bearer` and Claude's `client_id` (`https://claude.ai/oauth/mcp-oauth-client-metadata/confidential_client`) to Agentgram's `/oauth/xaa/token`; everything else goes to Keycloak as usual.
4. **Claude**: Organization settings → Connectors → agentgram → Managed authorization → Set up → **Claude-issued**. Copy the **Issuer URL**.
5. **Agentgram**:

   ```yaml
   mcp_server:
     xaa:
       issuer: "https://identity.anthropic.com/issuers/<id>"   # from step 4
       allowed_email_domains: ["example.com"]
       # keycloak_url: "http://keycloak.internal:8080"         # defaults to the origin of mcp_server.issuer
       client_id: "agentgram-xaa"
       client_secret: "${ENV:XAA_CLIENT_SECRET}"
       signing_key: "${ENV:XAA_SIGNING_KEY}"
   ```

   Restart the API, then **Run test** in Claude.

The API logs `XAA token exchange enabled` at startup, or `XAA disabled: invalid configuration` with the reason. Every exchange logs `xaa: token issued` or `xaa: exchange rejected` with `reason` (for example `untrusted issuer`, `unknown user`, `assertion replayed`). Turning it off is emptying `issuer`: the route disappears and Claude falls back to the interactive login.

`api/internal/xaa/keycloak_e2e_test.go` runs the exchange against a real Keycloak configured as above when `XAA_E2E_KEYCLOAK`, `XAA_E2E_SECRET` and `XAA_E2E_KEY` are set.

## Architecture

```
Claude Code / Cursor / MCP Client
        |
        | POST /mcp (JSON-RPC 2.0 + Bearer JWT)
        v
   Agentgram API (/mcp endpoint)
        |
        | 1. Validates JWT (IdP, signature + issuer)
        | 2. Resolves tool -> agent
        | 3. Verifies the user's permissions
        | 4. Proxies to the agent (A2A / ADK / Custom)
        | 5. Returns the response as an MCP tool result
        v
   Remote agent / upstream MCP server
```

## Troubleshooting

### "OAuth authorization server issuer does not match authorization metadata origin"

The server is older than 0.15.0. Those releases answered `/.well-known/oauth-authorization-server` on Agentgram's own origin with Keycloak's `issuer`, which RFC 8414 §3.3 tells clients to reject. Upgrade the server; there is nothing to fix on the client.

### "invalid_scope" redirect from Keycloak before the login page

The client asked for scopes the `agentgram-mcp` client cannot request, usually because it merged the IdP's `scopes_supported` (shared by every MCP server in a shared realm) with Agentgram's. Request exactly `openid profile email groups offline_access mcp:agentgram`; in Codex CLI that is `scopes = [...]` in `config.toml` or `codex mcp login agentgram --scopes …`.

### Logged in, but every tool call fails with 401

The token was issued without `mcp:agentgram`, so it has no `https://agentgram.example.com` audience and the upstream agent rejects it. Codex does this when its first attempt is rejected with `invalid_scope` and it silently retries with no scopes (two browser tabs, then "Successfully logged in"). Log in again requesting the six scopes above; the new token replaces the old one.

### Dynamic client registration fails, or the IdP answers 403 on its registration endpoint

In Claude Code the message is:

```
Couldn't complete authentication for "agentgram": SDK auth failed: HTTP 403: Invalid OAuth error response:
SyntaxError: JSON Parse error: Unexpected identifier "RBAC". Raw body: RBAC: access denied
```

The client had no client id, so it tried to register itself at the IdP's `registration_endpoint`, and that endpoint is restricted (for example, a network policy that only admits trusted networks and the egress ranges of web connectors such as claude.ai). Give the client the public client id instead: `--client-id agentgram-mcp` in Claude Code (see the re-add steps in [Claude Code](#claude-code) if the server was already configured), `"client_id": "agentgram-mcp"` in Cursor's `mcp.json`, `oauth.client_id` in Codex's `config.toml`.

This is the change that 0.15.0 made visible: until then the protected-resource metadata pointed at Agentgram itself, so DCR landed on the `/register` facade and worked without any client id. Since 0.15.0 the metadata names the real authorization server (required by spec-strict clients such as Codex), so discovery reaches Keycloak's own registration endpoint and the client id must be configured.

### XAA: "Run test" fails, or Claude still shows the Connect card

Look for `xaa: exchange rejected` in the API logs; `reason` names the failed check. `untrusted issuer` means `mcp_server.xaa.issuer` does not match the Issuer URL in Claude's setup; `unknown user` means the member's email has no enabled user in the realm (users appear there after their first interactive login, or through your user sync); `keycloak refused the exchange` usually means the identity provider `agentgram-xaa` holds another public key than the one agentgram signs with. No log line at all means the request never reached agentgram: check the proxy rule in front of Keycloak.

### "needs authentication"

Run `/mcp` in Claude Code, select agentgram, and re-authenticate.

### "Agent call failed"

Verify that the agent is healthy:

```bash
curl -s https://agentgram.example.com/api/agents | jq '.[] | {id, status}'
```

### Tools do not appear

Restart Claude Code or run `/mcp` to reconnect. Tools are discovered during the initial handshake.

### Permission error

The visible agents depend on your identity provider groups and the per-agent permissions set in the admin panel. Ask an Agentgram admin if you need access to a specific agent.
