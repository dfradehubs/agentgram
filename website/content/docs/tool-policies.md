---
title: Tool policies & toolsets
weight: 8
---

Server-level access decides **which MCP servers** a person can reach. A **tool policy** goes one
level deeper: which of that server's tools each user or group may call, and **with which
arguments**. Toolsets and search mode then decide how much of the catalog a client loads.

This guide builds one realistic policy end to end, first from the console and then from an MCP
client through the admin tools:

> Members of the group `team-x` may call `search_logs` on the **Logs search** server only on indices
> that start with `logs-team-x`, and only in `stg` or `dev`. Nobody may call `delete_*` tools.
> Contractors can't run queries that mention passwords.

![Tool policy editor](/images/screenshots/admin-tool-policy.webp)

## How rules are evaluated

A policy is an **ordered list of rules**. Each rule has a tool-name glob (`search_logs`, `delete_*`,
`*`), an effect (`allow` or `deny`), the users and groups it applies to (empty means everyone) and,
optionally, **argument constraints**. Rules run top to bottom and the **first decisive rule wins**;
when no rule decides, the call is allowed (server-level access still applies first).

| Rule | Constraints hold | Constraints fail |
| ---- | ---------------- | ---------------- |
| `allow` without constraints | allowed | — |
| `allow` with constraints ("allow only if") | allowed | **denied**, with the rule's message |
| `deny` without constraints | denied | — |
| `deny` with constraints ("deny when") | denied | rule skipped, evaluation continues |

Constraints are checked on every call: over `/mcp`, through `call_tool` in search mode, inside
toolsets, and from the web chat. When a client lists tools there are no arguments yet, so a rule
with constraints never hides a tool. Only an unconditional `deny` does.

### Argument conditions

A condition points at an argument with a dot path (`index`, `filters.env`) and applies an operator:

| Operator | Value | True when |
| -------- | ----- | --------- |
| `equals` / `not_equals` | `value` | the argument equals (or doesn't equal) the value |
| `in` / `not_in` | `values` | the argument is (or isn't) one of the values |
| `prefix` | `value` | the argument starts with the value |
| `regex` / `not_regex` | `value` | the argument matches (or doesn't match) an RE2 regex |
| `exists` / `not_exists` | — | the argument is present (or absent) |

All conditions in a rule must hold. Regexes are **not anchored for you**: write `^logs-team-x(-[A-Za-z0-9_.*-]+)?$`,
not `logs-team-x`. Non-string arguments are compared by their JSON text (`42`, `true`). A missing
argument makes the positive operators false and the negative ones true.

Lists and objects can't be used to get past a rule: a `deny` rule also matches if any value nested in
the argument does (`["prod"]`, `{"eq": "prod"}`, or the same JSON inside a string), and a negative
operator in an `allow` rule must hold for every nested value. `equals` and `in` in an
`allow` rule only look at the argument itself, so a list doesn't pass where the policy expects a string;
`prefix` and `regex` must also match every nested value.

> **Constrain the whole value.** Many search APIs accept a list in a single string: Elasticsearch and
> OpenSearch read `logs-team-x-api,logs-billing` as two indices. `prefix`, `startsWith` and a loose
> `.*` all accept that value. Allow only the characters you expect, as in the regex above, which
> rejects commas.
>
> Prefer `allow` rules with constraints ("allow only if") to restrict access. A `deny` rule with
> constraints is skipped when the argument is missing, so it is easier to avoid. In CEL, a
> comparison that fails while the value it looks for is nested in the argument is an error, so the
> call is denied.

### CEL expressions

For logic conditions can't express, add a [CEL](https://cel.dev) expression. It must return a
boolean and can use:

- `args`: the call's arguments
- `tool`: the upstream tool name
- `server`: the MCP server id
- `user.email` and `user.groups`

```cel
args.index.matches('^logs-team-x(-[A-Za-z0-9_.*-]+)?$') && size(args.query) < 500
'sre' in user.groups || args.namespace != 'production'
```

Expressions are compiled when you save, so a typo is rejected with the compiler's error instead of
failing at call time. At call time they run with a cost limit and a 50 ms timeout. If an expression
can't be evaluated (for example, it reads an argument the call didn't send), the call is **denied**:
policies fail closed.

A comparison is also treated as an error when the argument might hide another value:

- It doesn't match, but the value is nested in a list, an object or JSON inside a string: `args.env == 'prod'` with `["prod"]`.
- A text function matches JSON inside a string, but not all its values: `args.index.contains('team-x')`
  with `'["team-x", "billing"]'`.
- The types differ but the text is the same: `args.force == true` with `"true"`.
- `size()` gives a different answer for JSON text and for the list or object in it: `size(args.ids) == 0` with `"[]"`.
- The argument is too large to inspect in full: more than 5,000 values, or a JSON string over 64 KB.
  Conditions have the same limit: a `deny` rule matches, and `prefix`, `regex` and
  the negative operators in an `allow` rule fail.

Some upstreams convert more than that: `1` or `"yes"` to `true`, or `["5"]` to `[5]`. A `deny` rule can't
foresee every spelling, so use an `allow` rule with the values you accept, such as `args.force == false`.

### Read-only callers and annotation overrides

- **Read-only callers**: users or groups that only get tools the upstream marks with
  `readOnlyHint`. Tools without annotations count as not read-only.
- **Annotation overrides**: correct what the upstream server declares (`read_only` or
  `destructive`). Overrides drive the read-only check and are re-published to MCP clients.

## From the console

1. Go to **Admin console → MCP servers**, edit **Logs search** and scroll to **Tool policy**.
2. Click **Add rule**. Set the effect to **Allow**, the tool pattern to `search_logs`, and add
   `team-x` under **Groups**.
3. Click **Add condition** twice:
   - `index` · **matches regex** · `^logs-team-x(-[A-Za-z0-9_.*-]+)?$`
   - `filters.env` · **is one of** · `stg`, `dev`
4. Optionally add a **Denial message**, such as *"team-x may only search logs-team-x-\* indices in
   stg/dev"*. This is what the caller sees when a call is refused.
5. Add a second rule: **Deny** · `delete_*`, with no users or groups (everyone).
6. Add a third rule: **Deny** · `*` · group `contractors`, with the CEL expression
   `has(args.query) && args.query.contains('password')`.
7. Use the **Test a call** panel before saving. It dry-runs the policy as edited, unsaved changes
   included, without calling the upstream server:

   | Tool | Groups | Arguments | Result |
   | ---- | ------ | --------- | ------ |
   | `search_logs` | `team-x` | `{"index":"logs-payments","filters":{"env":"stg"}}` | **Denied** by rule 1 |
   | `search_logs` | `team-x` | `{"index":"logs-team-x-api","filters":{"env":"stg"}}` | **Allowed** by rule 1 |

8. Click **Save changes**. The policy applies immediately, with no restart.

**Admin console → Tool policies** shows every rule across every server, with a link to edit each
one:

![Tool policies overview](/images/screenshots/admin-policies.webp)

Each denial is recorded in **Audit log** with status `denied`, `error_type=tool_policy`, the rule
that decided and the caller's identity.

## From an MCP client (admin tools)

Editors and admins get `admin_*` tools on the same `/mcp` endpoint, so you can manage policies from
Claude Code, Cursor or any other client. Write tools take the resource id and a `body`.

**An update replaces the whole server.** Read it first with `admin_get_mcp_server`, change
`tool_policy` and send the complete object back: any other field you leave out is reset, including the
URL and who has access. Credentials come back as `"***"`, and sending that value back keeps the stored
one. `tool_policy` itself is the exception: omitting it keeps the stored policy, and `{}` clears it.

```jsonc
// admin_update_mcp_server
{
  "id": "logs",
  "body": {
    "id": "logs", "name": "Logs search", "transport": "http",
    "url": "https://logs-mcp.example.com/mcp", "allowed_users": ["*"],
    // ...every other field admin_get_mcp_server returned
    "tool_policy": {
      "rules": [
        {
          "pattern": "search_logs", "effect": "allow", "groups": ["team-x"],
          "conditions": [
            { "param": "index", "op": "regex", "value": "^logs-team-x(-[A-Za-z0-9_.*-]+)?$" },
            { "param": "filters.env", "op": "in", "values": ["stg", "dev"] }
          ],
          "message": "team-x may only search logs-team-x-* indices in stg/dev"
        },
        { "pattern": "delete_*", "effect": "deny" },
        {
          "pattern": "*", "effect": "deny", "groups": ["contractors"],
          "cel": "has(args.query) && args.query.contains('password')",
          "message": "Queries mentioning credentials are blocked"
        }
      ],
      "read_only_groups": ["viewers"],
      "annotation_overrides": { "search_logs": "read_only" }
    }
  }
}
```

Dry-run a call with `admin_evaluate_tool_policy`. Pass `tool_policy` to test an unsaved draft, or
leave it out to test the stored policy:

```jsonc
// admin_evaluate_tool_policy
{ "id": "logs",
  "body": { "tool": "search_logs", "email": "ana@example.com", "groups": ["team-x"],
            "arguments": { "index": "logs-payments", "filters": { "env": "stg" } } } }
```

```json
{ "allowed": false, "rule": 1,
  "message": "team-x may only search logs-team-x-* indices in stg/dev",
  "reason": "tool rule 1 (search_logs) only allows calls where index regex ..." }
```

When a member of `team-x` then calls the tool from their client, the call comes back as an MCP
error result carrying the rule's message:

```text
mcp_logs__search_logs(index="logs-payments")  →  error: team-x may only search logs-team-x-* indices in stg/dev
mcp_logs__search_logs(index="logs-team-x-api", filters={env:"stg"})  →  ok
```

The same operations are available over REST: `PUT /api/admin/mcp/{id}` with the complete server, and
`POST /api/admin/mcp/{id}/tool-policy/evaluate`. Both require the `editor` role.

## Toolsets

A **toolset** is a named list of tool-name globs served at its own MCP URL. Use it to hand a team or
an automation just the tools it needs:

![Toolsets](/images/screenshots/admin-toolsets.webp)

```bash
claude mcp add --transport http agentgram-oncall https://agentgram.example.com/mcp/t/oncall
```

Patterns match the names `/mcp` publishes: `mcp_<server>__<tool>`, `ask_<agent>`, `group__<group>`,
`skill__<skill>`. A toolset only **narrows** the catalog. Server access, tool policies and roles
still apply to the caller on top of it. Create toolsets in **Admin console → Toolsets**, with the
`admin_*_toolset` MCP tools, or through `/api/admin/toolsets`:

```jsonc
// admin_create_toolset
{ "body": { "id": "oncall", "name": "On-call",
            "description": "Read-only incident tooling for the on-call rotation",
            "tools": ["mcp_logs__search_logs", "mcp_kubernetes__get_*", "ask_log-explorer", "group__oncall-squad"] } }
```

Each API replica caches toolsets for up to 30 seconds, so a change can take that long to reach every
replica.

## Search mode

With hundreds of tools, loading every schema into the model's context is expensive. In **search
mode** the endpoint exposes just two tools:

- `search_tools(query, limit)`: ranks the caller's catalog by name and description.
- `call_tool(name, arguments)`: runs a tool found that way, with the same permission and policy
  checks as a direct call.

Turn it on per client with `?mode=search` (or the `X-Agentgram-Tool-Mode: search` header), inside a
toolset (`/mcp/t/oncall?mode=search`), or for everyone above a catalog size with the
`mcp_search_mode_threshold` runtime setting (**Admin console → Settings**). `?mode=full` forces
the full list.

See [MCP](../mcp/) for client setup and the full list of admin tools.
