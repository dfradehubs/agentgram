package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/dfradehubs/agentgram-api/internal/agents"
	"github.com/dfradehubs/agentgram-api/internal/mcp"
	"github.com/dfradehubs/agentgram-api/internal/models"
	"github.com/dfradehubs/agentgram-api/internal/repository"
	"github.com/dfradehubs/agentgram-api/internal/service"
	"go.uber.org/zap"
)

const (
	// ProtocolVersion is the MCP protocol version we implement
	ProtocolVersion = "2025-03-26"
	// ServerName identifies this MCP server
	ServerName = "agentgram"
	// ServerVersion is the version of this MCP server
	ServerVersion = "1.0.0"
)

// jsonRPCRequest represents a JSON-RPC 2.0 request
type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// jsonRPCResponse represents a JSON-RPC 2.0 response
type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  interface{}     `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

// jsonRPCError represents a JSON-RPC 2.0 error
type jsonRPCError struct {
	Code    int         `json:"code"`
	Message string      `json:"message"`
	Data    interface{} `json:"data,omitempty"`
}

// Standard JSON-RPC error codes
const (
	errCodeParse          = -32700
	errCodeInvalidRequest = -32600
	errCodeMethodNotFound = -32601
	errCodeInvalidParams  = -32602
	errCodeInternal       = -32603
)

// mcpToolPrefix is used to namespace MCP server tools: mcp_{serverID}__{toolName}
const mcpToolPrefix = "mcp_"

// groupToolPrefix is deliberately disjoint from ask_<agentID> and
// mcp_<serverID>__<tool>. This makes collisions impossible regardless of
// valid agent/group IDs.
const groupToolPrefix = "group__"

// skillToolPrefix namespaces skill tools: skill__<skillID>. Disjoint from all
// other tool prefixes so routing never depends on precedence.
const skillToolPrefix = "skill__"

// validToolName is the rule LLM providers enforce on every entry of a request's
// tools array (Anthropic: tools.N.custom.name must match ^[a-zA-Z0-9_-]{1,128}$).
// One name outside it makes the provider reject the WHOLE request, so a client
// that forwards this server's catalog to a model loses every turn, not just the
// one tool. Names are built from admin data (agent and MCP server IDs) and from
// upstream MCP servers (the MCP spec allows "." and "/"), so they are checked on
// the way out.
var validToolName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// Server is the MCP protocol server that exposes agents, agent groups and MCP server tools
type Server struct {
	registry    *agents.Registry
	mcpRegistry *mcp.Registry
	userService *service.UserService
	groupRepo   repository.GroupRepository
	skillRepo   repository.SkillRepository
	sessions    *SessionStore
	// adminEnabled mirrors Handler.adminRouter so tools/list and tools/call agree
	// on whether the administration tools exist. Set via Handler.SetAdminRouter.
	adminEnabled bool
	logger       *zap.Logger
}

// NewServer creates a new MCP server
func NewServer(registry *agents.Registry, mcpRegistry *mcp.Registry, userService *service.UserService, groupRepo repository.GroupRepository, skillRepo repository.SkillRepository, logger *zap.Logger) *Server {
	return &Server{
		registry:    registry,
		mcpRegistry: mcpRegistry,
		userService: userService,
		groupRepo:   groupRepo,
		skillRepo:   skillRepo,
		logger:      logger,
	}
}

// HandleMessage processes a JSON-RPC 2.0 message and returns the response.
// userEmail and userGroups come from the authenticated JWT. Sessions are the
// HTTP layer's concern (see Handler.HandleMCP).
func (s *Server) HandleMessage(raw []byte, userEmail string, userGroups []string) ([]byte, error) {
	var req jsonRPCRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return s.marshalError(nil, errCodeParse, "parse error"), nil
	}

	if req.JSONRPC != "2.0" {
		return s.marshalError(req.ID, errCodeInvalidRequest, "invalid jsonrpc version"), nil
	}

	switch req.Method {
	case "initialize":
		return s.handleInitialize(req), nil
	case "notifications/initialized":
		// Client acknowledgement — no response needed
		return nil, nil
	case "tools/list":
		return s.handleToolsList(req, userEmail, userGroups), nil
	case "tools/call":
		// Handled by the HTTP handler since it needs access to the proxy
		return s.marshalError(req.ID, errCodeInternal, "tools/call handled at HTTP layer"), nil
	case "ping":
		return s.marshalResult(req.ID, map[string]interface{}{}), nil
	default:
		return s.marshalError(req.ID, errCodeMethodNotFound, fmt.Sprintf("method not found: %s", req.Method)), nil
	}
}

// handleInitialize handles the MCP initialize handshake.
// listChanged is false: the server never sends notifications/tools/list_changed,
// so advertising it would promise updates the client never gets.
func (s *Server) handleInitialize(req jsonRPCRequest) []byte {
	result := map[string]interface{}{
		"protocolVersion": ProtocolVersion,
		"capabilities": map[string]interface{}{
			"tools": map[string]interface{}{
				"listChanged": false,
			},
		},
		"serverInfo": map[string]interface{}{
			"name":    ServerName,
			"version": ServerVersion,
		},
	}
	return s.marshalResult(req.ID, result)
}

// handleToolsList returns the list of available tools (agents + MCP servers) for this user
func (s *Server) handleToolsList(req jsonRPCRequest, userEmail string, userGroups []string) []byte {
	return s.handleToolsListView(req, userEmail, userGroups, ToolView{}, 0)
}

// Catalog returns every tool the caller may use, in tools/list shape: agents,
// MCP server tools (after the server's tool policy), groups, skills, admin
// tools and list_agents. Names LLM providers would reject are dropped.
func (s *Server) Catalog(userEmail string, userGroups []string) []interface{} {
	agentList := s.registry.List()

	var tools []interface{}
	for _, agent := range agentList {
		if !agents.HasAccess(agent, userEmail, userGroups) {
			continue
		}

		tool := buildAgentTool(agent)
		tools = append(tools, tool)
	}

	// Add MCP server tools
	if s.mcpRegistry != nil {
		for _, server := range s.mcpRegistry.List() {
			if !mcp.HasAccess(server, userEmail, userGroups) {
				continue
			}
			status, _ := server.GetStatus()
			if status != "connected" {
				continue
			}
			for _, t := range server.VisibleTools(userEmail, userGroups) {
				tool := buildMCPServerTool(server, t)
				tools = append(tools, tool)
			}
		}
	}

	// Add agent group tools (moderated multi-agent debates)
	for _, group := range s.AccessibleGroups(userEmail, userGroups) {
		toolName, err := groupToolName(group.ID)
		if err != nil {
			s.logger.Warn("skipping group with invalid MCP tool id", zap.String("group_id", group.ID), zap.Error(err))
			continue
		}
		tools = append(tools, s.buildGroupTool(group, toolName))
	}

	// Add skill tools (instruction documents served verbatim on call)
	for _, skill := range s.AccessibleSkills(userEmail, userGroups) {
		tools = append(tools, buildSkillTool(skill))
	}

	// Add administration tools, only for the roles that can use them. Ordinary
	// users see none, so their tool list is unchanged. The admin router enforces
	// the same limit on every call.
	for _, t := range adminToolsForRole(s.adminRole(userEmail, userGroups)) {
		tools = append(tools, t.definition())
	}

	// Add utility tools
	tools = append(tools, buildListAgentsTool())

	return s.dropUnnamableTools(tools)
}

// dropUnnamableTools leaves out each tool whose name breaks validToolName, so one
// bad agent ID or upstream tool name costs that tool and not the whole catalog.
func (s *Server) dropUnnamableTools(tools []interface{}) []interface{} {
	kept := make([]interface{}, 0, len(tools))
	for _, tool := range tools {
		def, _ := tool.(map[string]interface{})
		name, _ := def["name"].(string)
		if validToolName.MatchString(name) {
			kept = append(kept, tool)
			continue
		}
		s.logger.Warn("dropping MCP tool whose name LLM providers reject",
			zap.String("tool", name), zap.String("rule", validToolName.String()))
	}
	return kept
}

// adminRole resolves the caller's effective admin role, or "" when the
// administration surface isn't available on this instance.
func (s *Server) adminRole(userEmail string, userGroups []string) string {
	if !s.adminEnabled || s.userService == nil {
		return ""
	}
	return s.userService.ResolveRole(context.Background(), userEmail, userGroups)
}

// AccessibleGroups returns the agent groups the user can participate in.
func (s *Server) AccessibleGroups(userEmail string, userGroups []string) []*models.AgentGroup {
	return s.AccessibleGroupsContext(context.Background(), userEmail, userGroups)
}

// AccessibleGroupsContext is the deadline-aware variant used by tool calls.
func (s *Server) AccessibleGroupsContext(ctx context.Context, userEmail string, userGroups []string) []*models.AgentGroup {
	if s.groupRepo == nil {
		return nil
	}
	groups, err := s.groupRepo.ListAccessible(ctx, userEmail, userGroups)
	if err != nil {
		s.logger.Warn("failed to list accessible groups for MCP tools", zap.Error(err))
		return nil
	}
	return groups
}

// buildGroupTool creates an MCP tool definition from an agent group
func (s *Server) buildGroupTool(group *models.AgentGroup, toolName string) map[string]interface{} {
	// Resolve member names for a useful description
	var members []string
	for _, agentID := range group.AgentIDs {
		if agent, err := s.registry.Get(agentID); err == nil {
			members = append(members, agent.Name)
		}
	}

	purpose := strings.TrimSpace(group.Description)
	if purpose == "" {
		purpose = "Use this moderated multi-agent group when its combined members are better suited than a single agent."
	}
	description := fmt.Sprintf(
		"[Group: %s] Purpose: %s Members: %s. A moderator selects the agents best suited to answer, and they can build on previous contributions.",
		group.Name, purpose, strings.Join(members, ", "))

	return map[string]interface{}{
		"name":        toolName,
		"description": description,
		"inputSchema": map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"question": map[string]interface{}{
					"type":        "string",
					"description": "The question or task to send to the group",
				},
				"session_id": map[string]interface{}{
					"type":        "string",
					"description": "Optional session ID to continue a previous group conversation. Omit to start a new one.",
				},
			},
			"required": []string{"question"},
		},
	}
}

// AccessibleSkills returns the skills the user can see, filtered by permissions.
// Skills live in the DB (no in-memory registry), so we query per request like
// AccessibleGroups does.
func (s *Server) AccessibleSkills(userEmail string, userGroups []string) []*models.Skill {
	if s.skillRepo == nil {
		return nil
	}
	all, err := s.skillRepo.List(context.Background())
	if err != nil {
		s.logger.Warn("failed to list skills for MCP tools", zap.Error(err))
		return nil
	}
	var out []*models.Skill
	for _, skill := range all {
		if skill.HasAccess(userEmail, userGroups) {
			out = append(out, skill)
		}
	}
	return out
}

// buildSkillTool creates an MCP tool definition from a skill. The tool takes no
// arguments — calling it returns the skill's instruction content.
func buildSkillTool(skill *models.Skill) map[string]interface{} {
	desc := strings.TrimSpace(skill.Description)
	if desc == "" {
		desc = skill.Name
	}
	return map[string]interface{}{
		"name":        skillToolPrefix + skill.ID,
		"description": fmt.Sprintf("[Skill: %s] %s Call this tool to load its full instructions.", skill.Name, desc),
		"inputSchema": map[string]interface{}{
			"type":       "object",
			"properties": map[string]interface{}{},
		},
	}
}

// GetSkillIDFromToolName extracts the skill ID from skill__<skill-id>.
func GetSkillIDFromToolName(toolName string) (string, bool) {
	if strings.HasPrefix(toolName, skillToolPrefix) && len(toolName) > len(skillToolPrefix) {
		id := toolName[len(skillToolPrefix):]
		return id, models.ValidateSkillID(id) == nil
	}
	return "", false
}

func groupToolName(groupID string) (string, error) {
	if err := models.ValidateGroupID(groupID); err != nil {
		return "", err
	}
	return groupToolPrefix + groupID, nil
}

// buildAgentTool creates an MCP tool definition from an agent
func buildAgentTool(agent *models.Agent) map[string]interface{} {
	toolName := "ask_" + agent.ID

	return map[string]interface{}{
		"name":        toolName,
		"description": fmt.Sprintf("[%s] %s", agent.Name, agent.Description),
		"inputSchema": map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"question": map[string]interface{}{
					"type":        "string",
					"description": "The question or task to send to the agent",
				},
				"session_id": map[string]interface{}{
					"type":        "string",
					"description": "Optional session ID to continue a previous conversation. Omit to start a new conversation.",
				},
			},
			"required": []string{"question"},
		},
	}
}

// buildListAgentsTool creates the list_agents utility tool
func buildListAgentsTool() map[string]interface{} {
	return map[string]interface{}{
		"name":        "list_agents",
		"description": "List all available agents and their descriptions",
		"inputSchema": map[string]interface{}{
			"type":       "object",
			"properties": map[string]interface{}{},
		},
	}
}

// buildMCPServerTool creates an MCP tool definition from an MCP server tool.
// Tool name format: mcp_{serverID}__{toolName}
func buildMCPServerTool(server *mcp.ServerInfo, tool mcp.Tool) map[string]interface{} {
	toolName := fmt.Sprintf("%s%s__%s", mcpToolPrefix, server.GetConfig().ID, tool.Name)

	description := tool.Description
	if description == "" {
		description = tool.Name
	}
	description = fmt.Sprintf("[MCP: %s] %s", server.GetConfig().Name, description)

	result := map[string]interface{}{
		"name":        toolName,
		"description": description,
	}
	if tool.InputSchema != nil {
		result["inputSchema"] = tool.InputSchema
	} else {
		result["inputSchema"] = map[string]interface{}{
			"type":       "object",
			"properties": map[string]interface{}{},
		}
	}
	if annotations := effectiveAnnotations(server, tool); annotations != nil {
		result["annotations"] = annotations
	}
	return result
}

// effectiveAnnotations publishes the upstream annotations, corrected by the
// admin's override when there is one, so clients that ask for confirmation on
// destructive tools see the same classification the tool policy uses.
func effectiveAnnotations(server *mcp.ServerInfo, tool mcp.Tool) map[string]interface{} {
	out := map[string]interface{}{}
	if a := tool.Annotations; a != nil {
		if a.Title != "" {
			out["title"] = a.Title
		}
		if a.ReadOnlyHint != nil {
			out["readOnlyHint"] = *a.ReadOnlyHint
		}
		if a.DestructiveHint != nil {
			out["destructiveHint"] = *a.DestructiveHint
		}
		if a.IdempotentHint != nil {
			out["idempotentHint"] = *a.IdempotentHint
		}
		if a.OpenWorldHint != nil {
			out["openWorldHint"] = *a.OpenWorldHint
		}
	}
	if override, ok := server.AnnotationOverride(tool.Name); ok {
		readOnly := override == models.ToolAnnotationReadOnly
		out["readOnlyHint"] = readOnly
		out["destructiveHint"] = !readOnly
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// GetAgentIDFromToolName extracts the agent ID from a tool name (ask_<agent-id>)
func GetAgentIDFromToolName(toolName string) (string, bool) {
	if len(toolName) > 4 && toolName[:4] == "ask_" {
		return toolName[4:], true
	}
	return "", false
}

// GetGroupIDFromToolName extracts the group ID from group__<group-id>.
func GetGroupIDFromToolName(toolName string) (string, bool) {
	if strings.HasPrefix(toolName, groupToolPrefix) && len(toolName) > len(groupToolPrefix) {
		id := toolName[len(groupToolPrefix):]
		return id, models.ValidateGroupID(id) == nil
	}
	return "", false
}

// GetMCPToolFromName extracts the server ID and tool name from an MCP tool name (mcp_{serverID}__{toolName})
func GetMCPToolFromName(toolName string) (serverID, mcpToolName string, ok bool) {
	if !strings.HasPrefix(toolName, mcpToolPrefix) {
		return "", "", false
	}
	rest := toolName[len(mcpToolPrefix):]
	parts := strings.SplitN(rest, "__", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// marshalResult creates a JSON-RPC success response
func (s *Server) marshalResult(id json.RawMessage, result interface{}) []byte {
	resp := jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	}
	data, err := json.Marshal(resp)
	if err != nil {
		s.logger.Error("failed to marshal JSON-RPC response", zap.Error(err))
		return []byte(`{"jsonrpc":"2.0","error":{"code":-32603,"message":"internal marshal error"}}`)
	}
	return data
}

// marshalError creates a JSON-RPC error response
func (s *Server) marshalError(id json.RawMessage, code int, message string) []byte {
	resp := jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &jsonRPCError{
			Code:    code,
			Message: message,
		},
	}
	data, err := json.Marshal(resp)
	if err != nil {
		s.logger.Error("failed to marshal JSON-RPC error", zap.Error(err))
		return []byte(`{"jsonrpc":"2.0","error":{"code":-32603,"message":"internal marshal error"}}`)
	}
	return data
}

// MarshalToolResult creates a JSON-RPC response for a tools/call result
func (s *Server) MarshalToolResult(id json.RawMessage, text string, isError bool) []byte {
	content := []map[string]interface{}{
		{
			"type": "text",
			"text": text,
		},
	}
	result := map[string]interface{}{
		"content": content,
		"isError": isError,
	}
	return s.marshalResult(id, result)
}

// MarshalError exposes marshalError for the handler
func (s *Server) MarshalError(id json.RawMessage, code int, message string) []byte {
	return s.marshalError(id, code, message)
}

// ListAccessibleAgents returns agents the user can access (for list_agents tool)
func (s *Server) ListAccessibleAgents(userEmail string, userGroups []string) []models.AgentResponse {
	agentList := s.registry.List()
	var result []models.AgentResponse
	for _, agent := range agentList {
		if !agents.HasAccess(agent, userEmail, userGroups) {
			continue
		}
		result = append(result, agent.ToResponse())
	}
	return result
}
