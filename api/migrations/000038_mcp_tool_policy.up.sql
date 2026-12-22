-- Per-tool policy for MCP servers: ordered allow/deny rules by tool-name glob
-- and subject, read-only subjects, and admin overrides of tool annotations.
-- See models.MCPToolPolicy. '{}' means no restriction.
ALTER TABLE mcp_servers
    ADD COLUMN tool_policy JSONB NOT NULL DEFAULT '{}';
