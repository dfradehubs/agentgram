package mcp

import "github.com/dfradehubs/agentgram-api/internal/models"

// ToolAccess decides whether the caller may use the server tool toolName under
// the server's tool policy. It does not check server-level access (HasAccess);
// callers check that first. The upstream readOnlyHint comes from the cached
// tool list, so a tool the server no longer lists is judged without one.
func (s *ServerInfo) ToolAccess(toolName, userEmail string, userGroups []string) models.ToolDecision {
	policy := s.config().ToolPolicy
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
	return policy.Evaluate(toolName, readOnly, userEmail, userGroups)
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
