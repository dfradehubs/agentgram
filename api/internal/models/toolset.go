package models

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
)

// MaxToolsetIDLength bounds toolset IDs, which appear in the /mcp/t/<id> URL.
const MaxToolsetIDLength = 56

const maxToolsetPatterns = 200

var validToolsetID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,55}$`)

// ValidateToolsetID keeps toolset IDs safe as a URL path segment.
func ValidateToolsetID(id string) error {
	if !validToolsetID.MatchString(id) {
		return fmt.Errorf("toolset id must start with a letter or digit and contain at most %d ASCII letters, digits, underscores, or hyphens", MaxToolsetIDLength)
	}
	return nil
}

// Toolset is a named, admin-defined slice of the MCP catalog, served on its own
// endpoint (/mcp/t/<id>) so a client connects only to the tools it needs.
//
// Tools holds glob patterns over the tool names the /mcp endpoint publishes:
// "ask_logs-agent", "mcp_kubernetes__get_*", "mcp_prometheus__*", "group__*",
// "skill__runbook-*", "list_agents". A toolset only narrows the catalog: every
// permission (agent, MCP server, tool policy, group, skill, admin role) still
// applies to the caller on top of it.
type Toolset struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Tools       []string  `json:"tools"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Validate checks an admin-submitted toolset.
func (t *Toolset) Validate() error {
	if err := ValidateToolsetID(t.ID); err != nil {
		return err
	}
	if strings.TrimSpace(t.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if len(t.Tools) == 0 {
		return fmt.Errorf("at least one tool pattern is required")
	}
	if len(t.Tools) > maxToolsetPatterns {
		return fmt.Errorf("too many tool patterns (max %d)", maxToolsetPatterns)
	}
	for _, p := range t.Tools {
		if strings.TrimSpace(p) == "" || len(p) > maxToolPatternLen {
			return fmt.Errorf("invalid tool pattern %q", p)
		}
		if _, err := path.Match(p, ""); err != nil {
			return fmt.Errorf("invalid tool pattern %q", p)
		}
	}
	return nil
}

// Allows reports whether a published tool name belongs to the toolset.
func (t *Toolset) Allows(toolName string) bool {
	if t == nil {
		return true
	}
	for _, p := range t.Tools {
		if globMatch(p, toolName) {
			return true
		}
	}
	return false
}

// globMatch matches a tool-name glob (path.Match syntax) against a tool name,
// letting '*' and '?' span '/' too: MCP tool names may contain '/', and
// path.Match would otherwise never match them, so a catch-all deny like "*"
// would silently skip "admin/delete_namespace". Malformed patterns never match.
func globMatch(pattern, name string) bool {
	const sep = "\x00"
	ok, err := path.Match(strings.ReplaceAll(pattern, "/", sep), strings.ReplaceAll(name, "/", sep))
	return err == nil && ok
}
