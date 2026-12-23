-- Toolsets: named slices of the MCP catalog served at /mcp/t/<id>. tools holds
-- glob patterns over published tool names (see models.Toolset).
CREATE TABLE IF NOT EXISTS toolsets (
    id          VARCHAR(255) PRIMARY KEY,
    name        VARCHAR(255) NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    tools       JSONB NOT NULL DEFAULT '[]',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
