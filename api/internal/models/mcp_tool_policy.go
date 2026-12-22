package models

import (
	"fmt"
	"path"
	"strings"
)

// Tool policy effects.
const (
	ToolRuleAllow = "allow"
	ToolRuleDeny  = "deny"
)

// Tool annotation overrides: what an admin says a tool does, regardless of the
// annotations the upstream MCP server publishes.
const (
	ToolAnnotationReadOnly    = "read_only"
	ToolAnnotationDestructive = "destructive"
)

// Limits keep a policy cheap to evaluate on every tools/list and tools/call.
const (
	maxToolRules        = 200
	maxToolRuleSubjects = 200
	maxToolPatternLen   = 256
)

// MCPToolPolicy narrows which tools of an MCP server each caller can see and
// call. Server-level access (AllowedUsers/AllowedGroups) is checked first; the
// policy only ever removes tools from what server access grants.
//
// Evaluation for a caller and a tool:
//
//  1. Rules, in order: the first rule whose pattern matches the tool name and
//     whose subjects include the caller decides (allow or deny). No matching
//     rule means allow, so an empty policy changes nothing.
//  2. Read-only: if the caller is a read-only subject, only tools classified
//     read-only stay available, even when a rule allowed them.
//
// A tool is read-only when an annotation override says so, or, without an
// override, when the upstream server marks it readOnlyHint=true. Everything
// else (no annotations at all included) counts as potentially destructive.
type MCPToolPolicy struct {
	Rules          []MCPToolRule `json:"rules,omitempty"`
	ReadOnlyUsers  []string      `json:"read_only_users,omitempty"`
	ReadOnlyGroups []string      `json:"read_only_groups,omitempty"`
	// AnnotationOverrides maps an upstream tool name (exact, not a pattern) to
	// "read_only" or "destructive".
	AnnotationOverrides map[string]string `json:"annotation_overrides,omitempty"`
}

// MCPToolRule allows or denies the tools whose name matches Pattern (a glob:
// `*`, `?`, `[a-z]`; e.g. `delete_*`) for the listed users and groups. With no
// users and no groups the rule applies to everyone.
type MCPToolRule struct {
	Pattern string   `json:"pattern"`
	Effect  string   `json:"effect"`
	Users   []string `json:"users,omitempty"`
	Groups  []string `json:"groups,omitempty"`
}

// IsEmpty reports whether the policy grants every tool to every caller.
func (p *MCPToolPolicy) IsEmpty() bool {
	return p == nil || (len(p.Rules) == 0 && len(p.ReadOnlyUsers) == 0 && len(p.ReadOnlyGroups) == 0)
}

// Validate checks the policy an admin submitted.
func (p *MCPToolPolicy) Validate() error {
	if p == nil {
		return nil
	}
	if len(p.Rules) > maxToolRules {
		return fmt.Errorf("too many tool rules (max %d)", maxToolRules)
	}
	for i, rule := range p.Rules {
		if strings.TrimSpace(rule.Pattern) == "" {
			return fmt.Errorf("tool rule %d: pattern is required", i+1)
		}
		if len(rule.Pattern) > maxToolPatternLen {
			return fmt.Errorf("tool rule %d: pattern too long", i+1)
		}
		if _, err := path.Match(rule.Pattern, ""); err != nil {
			return fmt.Errorf("tool rule %d: invalid pattern %q", i+1, rule.Pattern)
		}
		if rule.Effect != ToolRuleAllow && rule.Effect != ToolRuleDeny {
			return fmt.Errorf("tool rule %d: effect must be %q or %q", i+1, ToolRuleAllow, ToolRuleDeny)
		}
		if len(rule.Users)+len(rule.Groups) > maxToolRuleSubjects {
			return fmt.Errorf("tool rule %d: too many subjects", i+1)
		}
	}
	if len(p.ReadOnlyUsers)+len(p.ReadOnlyGroups) > maxToolRuleSubjects {
		return fmt.Errorf("too many read-only subjects (max %d)", maxToolRuleSubjects)
	}
	for tool, v := range p.AnnotationOverrides {
		if strings.TrimSpace(tool) == "" {
			return fmt.Errorf("annotation override with empty tool name")
		}
		if v != ToolAnnotationReadOnly && v != ToolAnnotationDestructive {
			return fmt.Errorf("annotation override for %q must be %q or %q", tool, ToolAnnotationReadOnly, ToolAnnotationDestructive)
		}
	}
	return nil
}

// ToolDecision explains why a caller may or may not use a tool.
type ToolDecision struct {
	Allowed bool
	Reason  string
}

// Evaluate decides whether the caller may use toolName. upstreamReadOnly is
// the upstream readOnlyHint (nil when the server published none).
func (p *MCPToolPolicy) Evaluate(toolName string, upstreamReadOnly *bool, userEmail string, userGroups []string) ToolDecision {
	if p == nil {
		return ToolDecision{Allowed: true}
	}

	groups := lowerSet(userGroups)
	for i, rule := range p.Rules {
		if ok, _ := path.Match(rule.Pattern, toolName); !ok {
			continue
		}
		if !subjectMatches(rule.Users, rule.Groups, userEmail, groups) {
			continue
		}
		if rule.Effect == ToolRuleDeny {
			return ToolDecision{Allowed: false, Reason: fmt.Sprintf("denied by tool rule %d (%s)", i+1, rule.Pattern)}
		}
		break
	}

	if (len(p.ReadOnlyUsers) > 0 || len(p.ReadOnlyGroups) > 0) &&
		subjectMatches(p.ReadOnlyUsers, p.ReadOnlyGroups, userEmail, groups) &&
		!p.IsReadOnlyTool(toolName, upstreamReadOnly) {
		return ToolDecision{Allowed: false, Reason: "read-only access: tool is not marked read-only"}
	}

	return ToolDecision{Allowed: true}
}

// IsReadOnlyTool classifies a tool: the admin override wins, otherwise the
// upstream readOnlyHint, otherwise not read-only.
func (p *MCPToolPolicy) IsReadOnlyTool(toolName string, upstreamReadOnly *bool) bool {
	if p != nil {
		switch p.AnnotationOverrides[toolName] {
		case ToolAnnotationReadOnly:
			return true
		case ToolAnnotationDestructive:
			return false
		}
	}
	return upstreamReadOnly != nil && *upstreamReadOnly
}

// subjectMatches: empty users and groups mean everyone; "*" in users matches
// anyone; emails and groups compare case-insensitively.
func subjectMatches(users, groups []string, userEmail string, userGroups map[string]bool) bool {
	if len(users) == 0 && len(groups) == 0 {
		return true
	}
	for _, u := range users {
		if u == "*" || (userEmail != "" && strings.EqualFold(u, userEmail)) {
			return true
		}
	}
	for _, g := range groups {
		if userGroups[strings.ToLower(g)] {
			return true
		}
	}
	return false
}

func lowerSet(values []string) map[string]bool {
	set := make(map[string]bool, len(values))
	for _, v := range values {
		set[strings.ToLower(v)] = true
	}
	return set
}
