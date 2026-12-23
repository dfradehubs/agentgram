---
title: Model Context Protocol (MCP)
weight: 7
---

Agentgram ships a standard **MCP server** that turns your agents into tools for any
MCP-compatible IDE or CLI. It implements the discovery flow defined by the spec — protected
resource metadata (RFC 9728) pointing at your identity provider's authorization server (RFC 8414) —
so a conformant client connects with **just the URL** and registers itself through whatever your IdP
offers: **Client ID Metadata Documents** (CIMD), **Dynamic Client Registration** (RFC 7591), or a
pre-registered client id. Claude organizations can also skip the login entirely with
**Enterprise-Managed Authorization** (XAA).

That includes editors and agents such as **Claude Code**, **Cursor**, and any other tool that speaks
the MCP HTTP transport with OAuth.

## Add the server

The only thing a client needs is the `/mcp` URL.

**Claude Code:**

```bash
claude mcp add --transport http agentgram http://localhost:8080/mcp
```

**Cursor** (or any client using an `mcp.json`) — in `~/.cursor/mcp.json` (global) or
`.cursor/mcp.json` (project):

```json
{
  "mcpServers": {
    "agentgram": {
      "type": "http",
      "url": "http://localhost:8080/mcp"
    }
  }
}
```

Other MCP clients follow the same pattern: point them at the `/mcp` endpoint and let the standard
discovery flow do the rest. If your IdP offers neither CIMD nor open DCR, give the client your
pre-registered public client id (`--client-id` in Claude Code, `"client_id"` in Cursor's `mcp.json`).

## Authenticate

On first use the client runs the OAuth flow automatically (it discovers your IdP and registers itself
via CIMD or DCR, or uses the client id you configured). In Claude Code, run `/mcp`, select `agentgram`, and sign in once.

## Use it

The exposed toolset is generated dynamically from what **you** are allowed to use:

- **One `ask_<agent-id>` tool per agent** you have access to.
- **One `group__<group-id>` tool per [agent group]({{< relref "collaboration" >}}#moderated-group-debates)**
  you can participate in: the question triggers a **moderated debate** where an LLM moderator picks
  the most relevant agents to answer in sequence, and you get their combined replies (plus an
  optional synthesis when several agents contribute) as one result.
- **The tools of every MCP server registered in Agentgram** (from the admin panel) that you have
  permission to use. Agentgram aggregates those upstream MCP servers and re-exposes their tools
  through its own endpoint, so a single connection gives your client both the agents and the tools.
- **One `skill__<skill-id>` tool per skill** you can read: calling it returns the skill's stored
  instructions verbatim.
- **The `admin_*` tools**, if your role is `editor` or `admin` (see below).

Everything is filtered by your identity and permissions — you only ever see what you're entitled to.

```text
Ask logs-agent for the errors in the last 30 minutes of the payment-api service.
Then ask metrics-agent for its CPU and memory usage in the last hour.
```

## Administer from your client

Editors and admins also get the administration surface as tools, so managing the instance doesn't
require leaving your editor. Ordinary users see none of these.

| Tools | Role | What they do |
|---|---|---|
| `admin_list_agents`, `admin_get_agent`, `admin_create_agent`, `admin_update_agent` | editor | Full agent configuration: read, register, reconfigure |
| `admin_list_mcp_servers`, `admin_get_mcp_server`, `admin_create_mcp_server`, `admin_update_mcp_server` | editor | Same, for upstream MCP servers |
| `admin_delete_agent`, `admin_delete_mcp_server` | admin | Delete a resource |
| `admin_query_audit` | admin | Query the audit log |
| `admin_metrics` | admin | Query observability metrics (per instance, user, agent or MCP server) |
| `admin_get_settings`, `admin_update_settings` | admin | Read and change the runtime settings |
| `admin_evaluate_tool_policy` | editor | Test a tool policy against a sample call |
| `admin_list_toolsets`, `admin_get_toolset`, `admin_create_toolset`, `admin_update_toolset` | editor | Manage toolsets |
| `admin_delete_toolset` | admin | Delete a toolset |

These tools replay their request against the same `/api/admin` endpoints the admin panel uses, so
validation, permissions and side effects behave identically. Three things make them safe to expose:

- **Credentials never leave the server.** Bearer tokens, API keys, OAuth2 secrets and header values
  come back as `"***"`. Sending a redacted value back in an update keeps the stored credential, so a
  read-edit-write round-trip can't wipe it.
- **Write tools ask for confirmation.** They carry the MCP `destructiveHint` annotation and an
  explicit warning, so a conformant client checks with you before running one.
- **Everything is audited.** Every configuration change — from the admin panel *or* from these
  tools — lands in the audit log with your identity, the payload, the outcome and which surface it
  came from. Denied attempts included.

## Fine-grained tool access

Registering an upstream MCP server is no longer all or nothing. Each server can carry a **tool
policy**, edited in the admin panel:

- **Ordered allow/deny rules** on glob patterns (`delete_*`, `exec_command`), scoped to users and
  groups — the first matching rule wins, and with no match the tool is allowed.
- **Read-only callers**: users or groups that only get tools the upstream marks with `readOnlyHint`
  (or that an admin override marks as read-only). Tools without annotations count as not read-only.
- **Annotation overrides** that correct what the upstream server declares, and are re-published to
  your MCP client.
- **Argument conditions and CEL**: a rule can look at the call's arguments — e.g. members of
  `team-x` may call `search_logs` only when `index` matches `^logs-team-x(-[A-Za-z0-9_.*-]+)?$`. Conditions
  (`equals`, `in`, `prefix`, `regex`, `exists` and their negations, on any dot path into the
  arguments) or a [CEL](https://cel.dev) expression over `args`, `tool`, `server` and `user`; an
  allow rule with them means "allow only if", and the rule's message is what the caller sees.
  Test a policy before saving it from the form or with `admin_evaluate_tool_policy`.

The policy applies to `tools/list` and to every call — over MCP and in the web chat — and each denial
lands in the audit log.

Step-by-step walkthrough, from the console and from the admin tools: [Tool policies & toolsets](../tool-policies/).

## Hundreds of tools? Search instead of listing

Add `?mode=search` to the URL (or send `X-Agentgram-Tool-Mode: search`) and the server exposes just
two tools: `search_tools(query, limit)` to find what you need and `call_tool(name, arguments)` to run
it, with the same permission checks as a direct call. Admins can also turn this on automatically
above a catalog size with the **`mcp_search_mode_threshold`** runtime setting.

```bash
claude mcp add --transport http agentgram "http://localhost:8080/mcp?mode=search"
```

For a curated slice instead, admins define **toolsets** — named sets of tool-name globs served at
`/mcp/t/<toolset-id>`:

```bash
claude mcp add --transport http agentgram-sre http://localhost:8080/mcp/t/sre
```

A toolset only narrows the catalog; you still see only what you are entitled to, and the same login
works for every toolset URL.

## Tips

- Bump `MAX_MCP_OUTPUT_TOKENS` (e.g. to `50000`) in your client settings for agents that return
  long, tabular responses.
- Agentgram sends progress notifications every 15s to keep long-running calls alive.

The full guide (client specifics, OAuth internals, tuning) is in
[`docs/MCP.md`](https://github.com/dfradehubs/agentgram/blob/main/docs/MCP.md).
