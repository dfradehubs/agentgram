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
//
// Conditions and CEL constrain the call's arguments ("constraints"; all must
// hold). With constraints an allow rule means "allow only if": a call that
// fails them is denied. A deny rule with constraints denies only the calls
// that meet them and is skipped otherwise. Constraints are checked at call
// time; they never hide a tool from tools/list.
type MCPToolRule struct {
	Pattern    string             `json:"pattern"`
	Effect     string             `json:"effect"`
	Users      []string           `json:"users,omitempty"`
	Groups     []string           `json:"groups,omitempty"`
	Conditions []MCPToolCondition `json:"conditions,omitempty"`
	// CEL is a boolean expression over args, tool, server and user
	// ({email, groups}), e.g. `args.index.startsWith('logs-team-x')`.
	CEL string `json:"cel,omitempty"`
	// Message is returned to the caller when the rule denies a call.
	Message string `json:"message,omitempty"`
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
		if len(rule.Conditions) > maxToolConditions {
			return fmt.Errorf("tool rule %d: too many conditions (max %d)", i+1, maxToolConditions)
		}
		for j, c := range rule.Conditions {
			if err := validateCondition(c); err != nil {
				return fmt.Errorf("tool rule %d, condition %d: %v", i+1, j+1, err)
			}
		}
		if expr := strings.TrimSpace(rule.CEL); expr != "" {
			if len(expr) > maxToolCELLen {
				return fmt.Errorf("tool rule %d: cel expression too long (max %d)", i+1, maxToolCELLen)
			}
			if _, err := CompileToolCEL(expr); err != nil {
				return fmt.Errorf("tool rule %d: invalid cel expression: %v", i+1, err)
			}
		}
		if len(rule.Message) > maxToolMessageLen {
			return fmt.Errorf("tool rule %d: message too long (max %d)", i+1, maxToolMessageLen)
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
	// Message is the denying rule's admin-written message, if any: what the
	// caller is told.
	Message string
	// Rule is the 1-based index of the rule that decided, 0 when none did.
	Rule int
}

// CallerReason is what to tell the caller about a denial.
func (d ToolDecision) CallerReason() string {
	if d.Message != "" {
		return d.Message
	}
	return d.Reason
}

// ToolRequest is one tool use to decide on. ListOnly marks a tools/list
// check: there are no arguments, so argument constraints are not applied.
type ToolRequest struct {
	Tool             string
	Server           string
	Email            string
	Groups           []string
	Args             map[string]interface{}
	UpstreamReadOnly *bool
	ListOnly         bool
}

// Evaluate decides whether the caller may see toolName in tools/list.
// upstreamReadOnly is the upstream readOnlyHint (nil when none was published).
func (p *MCPToolPolicy) Evaluate(toolName string, upstreamReadOnly *bool, userEmail string, userGroups []string) ToolDecision {
	return p.Decide(ToolRequest{Tool: toolName, UpstreamReadOnly: upstreamReadOnly, Email: userEmail, Groups: userGroups, ListOnly: true})
}

// Decide applies the policy to a tool use. Rules run in order and the first
// decisive one wins:
//
//   - allow, no constraints: allowed.
//   - allow with constraints: allowed if they hold, otherwise denied.
//   - deny, no constraints: denied.
//   - deny with constraints: denied if they hold, otherwise skipped.
//
// For a list check (no arguments) rules with constraints are never decisive:
// allow+constraints keeps the tool visible, deny+constraints is skipped. No
// decisive rule means allowed. The read-only check runs after the rules.
func (p *MCPToolPolicy) Decide(req ToolRequest) ToolDecision {
	if p == nil {
		return ToolDecision{Allowed: true}
	}

	groups := lowerSet(req.Groups)
	allowedBy := 0
	for i := range p.Rules {
		rule := &p.Rules[i]
		if ok, _ := path.Match(rule.Pattern, req.Tool); !ok {
			continue
		}
		if !subjectMatches(rule.Users, rule.Groups, req.Email, groups) {
			continue
		}
		n := i + 1
		if !rule.hasConstraints() {
			if rule.Effect == ToolRuleDeny {
				return ToolDecision{Allowed: false, Reason: fmt.Sprintf("denied by tool rule %d (%s)", n, rule.Pattern), Message: rule.Message, Rule: n}
			}
			allowedBy = n
			break
		}
		if req.ListOnly {
			if rule.Effect == ToolRuleAllow {
				allowedBy = n
				break
			}
			continue
		}
		holds, failed, evalErr := rule.constraintsHold(req)
		if evalErr != nil {
			// Fail closed: an expression we cannot evaluate denies the call
			// for allow and deny rules alike. Guard optional arguments with
			// has(args.x) to avoid this.
			return ToolDecision{Allowed: false, Reason: fmt.Sprintf("tool rule %d (%s): cel expression could not be evaluated: %v", n, rule.Pattern, evalErr), Message: rule.Message, Rule: n}
		}
		if rule.Effect == ToolRuleAllow {
			if holds {
				allowedBy = n
				break
			}
			return ToolDecision{Allowed: false, Reason: fmt.Sprintf("tool rule %d (%s) only allows calls where %s", n, rule.Pattern, failed), Message: rule.Message, Rule: n}
		}
		if holds {
			return ToolDecision{Allowed: false, Reason: fmt.Sprintf("denied by tool rule %d (%s): arguments match its conditions", n, rule.Pattern), Message: rule.Message, Rule: n}
		}
	}

	if (len(p.ReadOnlyUsers) > 0 || len(p.ReadOnlyGroups) > 0) &&
		subjectMatches(p.ReadOnlyUsers, p.ReadOnlyGroups, req.Email, groups) &&
		!p.IsReadOnlyTool(req.Tool, req.UpstreamReadOnly) {
		return ToolDecision{Allowed: false, Reason: "read-only access: tool is not marked read-only"}
	}

	if allowedBy > 0 {
		return ToolDecision{Allowed: true, Reason: fmt.Sprintf("allowed by tool rule %d (%s)", allowedBy, p.Rules[allowedBy-1].Pattern), Rule: allowedBy}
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
