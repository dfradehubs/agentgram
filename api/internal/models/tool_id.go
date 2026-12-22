package models

import (
	"fmt"
	"regexp"
	"strings"
)

// MaxToolIDLength bounds agent and MCP server IDs, like MaxGroupIDLength and
// MaxSkillIDLength, so the MCP tool names built from them stay valid.
const MaxToolIDLength = 56

var validToolID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,55}$`)

// ValidateAgentID keeps agent IDs safe for URLs and for the ask_<agent-id> MCP
// tool name. LLM providers reject a whole request when one tool name has a dot,
// a space or a non-ASCII letter, so a single bad ID breaks every client that
// loads this server's tools.
func ValidateAgentID(id string) error {
	if !validToolID.MatchString(id) {
		return fmt.Errorf("agent id must start with a letter or digit and contain at most %d ASCII letters, digits, underscores, or hyphens", MaxToolIDLength)
	}
	return nil
}

// ValidateMCPServerID keeps MCP server IDs safe for the mcp_<server-id>__<tool>
// tool names. "__" is the separator GetMCPToolFromName splits on, so an ID that
// contains it would route calls to the wrong server.
func ValidateMCPServerID(id string) error {
	if !validToolID.MatchString(id) || strings.Contains(id, "__") {
		return fmt.Errorf("mcp server id must start with a letter or digit, contain at most %d ASCII letters, digits, underscores, or hyphens, and no double underscore", MaxToolIDLength)
	}
	return nil
}
