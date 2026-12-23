package mcp

import "github.com/dfradehubs/agentgram-api/internal/models"

// ToolAccess decides whether the caller may call the server tool toolName with
// args under the server's tool policy, argument constraints included. It does
// not check server-level access (HasAccess); callers check that first. The
// upstream readOnlyHint comes from the cached tool list, so a tool the server
// no longer lists is judged without one.
func (s *ServerInfo) ToolAccess(toolName string, args map[string]interface{}, userEmail string, userGroups []string) models.ToolDecision {
	cfg := s.config()
	policy := cfg.ToolPolicy
	if policy.IsEmpty() {
		return models.ToolDecision{Allowed: true}
	}
	var readOnly *bool
	for _, t := range s.GetTools() {
		if t.Name == toolName {
			readOnly = t.ReadOnly()
			break
		}
	}
	if args == nil {
		args = map[string]interface{}{}
	}
	return policy.Decide(models.ToolRequest{
		Tool: toolName, Server: cfg.ID, Email: userEmail, Groups: userGroups,
		Args: args, UpstreamReadOnly: readOnly,
	})
}

// VisibleTools returns the cached tools the caller may use under the server's
// tool policy. Server-level access is the caller's to check.
func (s *ServerInfo) VisibleTools(userEmail string, userGroups []string) []Tool {
	tools := s.GetTools()
	policy := s.config().ToolPolicy
	if policy.IsEmpty() {
		return tools
	}
	visible := make([]Tool, 0, len(tools))
	for _, t := range tools {
		if policy.Evaluate(t.Name, t.ReadOnly(), userEmail, userGroups).Allowed {
			visible = append(visible, t)
		}
	}
	return visible
}

// IsReadOnlyTool reports how the policy classifies a cached tool (override
// first, then the upstream readOnlyHint).
func (s *ServerInfo) IsReadOnlyTool(t Tool) bool {
	return s.config().ToolPolicy.IsReadOnlyTool(t.Name, t.ReadOnly())
}

// AnnotationOverride returns the admin's classification of a tool
// ("read_only" or "destructive"), if any.
func (s *ServerInfo) AnnotationOverride(toolName string) (string, bool) {
	policy := s.config().ToolPolicy
	if policy == nil {
		return "", false
	}
	v, ok := policy.AnnotationOverrides[toolName]
	return v, ok
}
