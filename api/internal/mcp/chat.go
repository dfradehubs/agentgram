package mcp

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/dfradehubs/agentgram-api/internal/langfuse"
	"github.com/dfradehubs/agentgram-api/internal/llm"
	"github.com/dfradehubs/agentgram-api/internal/models"
	"github.com/dfradehubs/agentgram-api/internal/repository"
	"github.com/dfradehubs/agentgram-api/internal/store"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// ChatMessage is used in chat request bodies
type ChatMessage = models.ChatMessage

// ChatOrchestrator handles the LLM + tool calling loop for MCP chat
type ChatOrchestrator struct {
	llmRepo     repository.LLMModelRepository
	maxRoundsFn func() int // resolves the max LLM ↔ tool rounds per request (runtime setting)
	logger      *zap.Logger
	// newProvider overrides the LLM provider construction; nil uses llm.NewProvider.
	newProvider func(*models.LLMModel) (llm.Provider, error)
}

// SetProviderFactory overrides how the orchestrator builds its LLM provider.
func (o *ChatOrchestrator) SetProviderFactory(f func(*models.LLMModel) (llm.Provider, error)) {
	o.newProvider = f
}

// maxRounds resolves the current max tool-call rounds (0 if unset → default).
func (o *ChatOrchestrator) maxRounds() int {
	if o.maxRoundsFn == nil {
		return 0
	}
	return o.maxRoundsFn()
}

// NewChatOrchestrator creates a new chat orchestrator.
// maxRoundsFn resolves the LLM ↔ tool iteration limit per request; a nil fn or
// a value <= 0 falls back to DefaultMaxToolCallRounds.
func NewChatOrchestrator(llmRepo repository.LLMModelRepository, maxRoundsFn func() int, logger *zap.Logger) *ChatOrchestrator {
	return &ChatOrchestrator{
		llmRepo:     llmRepo,
		maxRoundsFn: maxRoundsFn,
		logger:      logger,
	}
}

// ChatRequest represents the request body for MCP chat
type ChatRequest struct {
	Messages  []ChatMessage `json:"messages"`
	ModelID   string        `json:"model_id"`
	SessionID string        `json:"session_id,omitempty"`
}

// MultiChatRequest represents the request body for multi-MCP chat
type MultiChatRequest struct {
	Messages  []ChatMessage `json:"messages"`
	ModelID   string        `json:"model_id"`
	ServerIDs []string      `json:"server_ids"`
	SessionID string        `json:"session_id,omitempty"`
}

// Caller is who a chat runs for. The server tool policy is applied for it: the
// model is only offered the tools the caller may use, and a call to any other
// tool (a model can name a tool it was never offered) is refused and reported
// through OnDenied.
type Caller struct {
	Email    string
	Groups   []string
	OnDenied func(server *ServerInfo, tool string, args map[string]interface{}, reason string)
}

// deniedText is what the model gets back for a tool call the policy refuses.
const deniedText = "Error: access to this tool is denied by policy"

// guard checks a tool call, arguments included, against the server's tool
// policy for the caller. On denial it returns the text for the model.
func (c Caller) guard(server *ServerInfo, tool string, args map[string]interface{}) (string, bool) {
	decision := server.ToolAccess(tool, args, c.Email, c.Groups)
	if decision.Allowed {
		return "", true
	}
	if c.OnDenied != nil {
		c.OnDenied(server, tool, args, decision.Reason)
	}
	text := deniedText
	if msg := decision.CallerReason(); msg != "" {
		text += ": " + msg
	}
	return text, false
}

// Chat handles the full chat loop: LLM -> tool calls -> LLM -> ... -> final response
// Emits AG-UI SSE events to the ResponseWriter.
// extraHeaders are passed to MCP tool calls (used for forward_auth servers).
func (o *ChatOrchestrator) Chat(ctx context.Context, w http.ResponseWriter, server *ServerInfo, req *ChatRequest, sessionID string, sessionStore store.SessionStore, extraHeaders map[string]string, caller Caller) (*RunResult, error) {
	// Check server connectivity before proceeding
	status, statusErr := server.GetStatus()
	if status != "connected" {
		flusher, ok := w.(http.Flusher)
		if !ok {
			return nil, fmt.Errorf("streaming not supported")
		}
		SetupSSEHeaders(w)
		errMsg := fmt.Sprintf("MCP server '%s' not connected", server.config().Name)
		if statusErr != "" {
			errMsg += ": " + statusErr
		}
		WriteSSE(w, flusher, models.NewAGUIRunErrorEvent(errMsg))
		return nil, fmt.Errorf("%s", errMsg)
	}

	modelCfg, err := ResolveModel(ctx, o.llmRepo, req.ModelID)
	if err != nil {
		return nil, err
	}

	// Save user message to session
	if sessionStore != nil && len(req.Messages) > 0 {
		lastMsg := req.Messages[len(req.Messages)-1]
		if lastMsg.Role == "user" {
			_ = sessionStore.AddMessage(ctx, sessionID, lastMsg)
		}
	}

	handler := ToolHandler{
		Resolve: func(tc LLMToolCall) (string, string, bool) {
			return tc.Name, "", false
		},
		Execute: func(ctx context.Context, tc LLMToolCall) string {
			if denied, ok := caller.guard(server, tc.Name, tc.Arguments); !ok {
				return denied
			}
			result, err := server.Client.CallToolWithHeaders(ctx, tc.Name, tc.Arguments, extraHeaders)
			if err != nil {
				o.logger.Warn("MCP tool call failed", zap.String("tool", tc.Name), zap.Error(err))
				return fmt.Sprintf("Error: %v", err)
			}
			var text string
			for _, c := range result.Content {
				if c.Type == "text" {
					text += c.Text
				}
			}
			return text
		},
	}

	return RunLoop(ctx, w, LoopParams{
		SessionID:         sessionID,
		SessionStore:      sessionStore,
		LLMClient:         o.newTracedLLMClient(modelCfg, "mcp-chat"),
		Tools:             server.VisibleTools(caller.Email, caller.Groups),
		Messages:          ConvertToLLMMessages(req.Messages),
		Handler:           handler,
		Parallel:          false,
		MaxToolCallRounds: o.maxRounds(),
		Logger:            o.logger,
	})
}

// ChatMulti handles multi-server MCP chat: combines tools from N servers, routes tool calls.
// headersByServer holds each per-user server's own credential, keyed by server ID;
// servers absent from it use their static client headers only.
func (o *ChatOrchestrator) ChatMulti(ctx context.Context, w http.ResponseWriter, servers []*ServerInfo, req *MultiChatRequest, sessionID string, sessionStore store.SessionStore, headersByServer map[string]map[string]string, caller Caller) (*RunResult, error) {
	// Separate connected vs disconnected servers
	var connectedServers []*ServerInfo
	var disconnectedNames []string
	for _, server := range servers {
		status, _ := server.GetStatus()
		if status == "connected" {
			connectedServers = append(connectedServers, server)
		} else {
			disconnectedNames = append(disconnectedNames, server.config().Name)
		}
	}

	// If no servers are connected, emit error via SSE and return
	if len(connectedServers) == 0 {
		flusher, ok := w.(http.Flusher)
		if !ok {
			return nil, fmt.Errorf("streaming not supported")
		}
		SetupSSEHeaders(w)
		errMsg := "No MCP servers are connected"
		WriteSSE(w, flusher, models.NewAGUIRunErrorEvent(errMsg))
		return nil, fmt.Errorf("%s", errMsg)
	}

	modelCfg, err := ResolveModel(ctx, o.llmRepo, req.ModelID)
	if err != nil {
		return nil, err
	}

	// Combine tools from connected servers, prefix with serverID__
	var allTools []Tool
	toolServerMap := make(map[string]*ServerInfo) // prefixedName -> server
	for _, server := range connectedServers {
		for _, t := range server.VisibleTools(caller.Email, caller.Groups) {
			prefixed := server.config().ID + "__" + t.Name
			allTools = append(allTools, Tool{
				Name:        prefixed,
				Description: fmt.Sprintf("[%s] %s", server.config().Name, t.Description),
				InputSchema: t.InputSchema,
			})
			toolServerMap[prefixed] = server
		}
	}

	// Save user message
	if sessionStore != nil && len(req.Messages) > 0 {
		lastMsg := req.Messages[len(req.Messages)-1]
		if lastMsg.Role == "user" {
			_ = sessionStore.AddMessage(ctx, sessionID, lastMsg)
		}
	}

	// route finds the server and tool a prefixed name refers to. offered is
	// false for a tool the model was never given: unknown, or hidden by policy.
	route := func(name string) (server *ServerInfo, tool string, offered bool) {
		if s := toolServerMap[name]; s != nil {
			return s, strings.TrimPrefix(name, s.config().ID+"__"), true
		}
		for _, s := range connectedServers {
			if t, ok := strings.CutPrefix(name, s.config().ID+"__"); ok && (server == nil || len(t) < len(tool)) {
				server, tool = s, t
			}
		}
		return server, tool, false
	}

	handler := ToolHandler{
		Resolve: func(tc LLMToolCall) (string, string, bool) {
			server, tool, offered := route(tc.Name)
			// A tool hidden by policy goes on to Execute, which refuses and
			// audits it, as in the single-server chat.
			if offered || (server != nil && !server.ToolAccess(tool, tc.Arguments, caller.Email, caller.Groups).Allowed) {
				return tool, server.config().ID, false
			}
			o.logger.Warn("unknown tool server", zap.String("tool", tc.Name))
			return tc.Name, "", true
		},
		Execute: func(ctx context.Context, tc LLMToolCall) string {
			targetServer, realToolName, offered := route(tc.Name)
			if targetServer == nil {
				return "Error: unknown tool server"
			}
			if denied, ok := caller.guard(targetServer, realToolName, tc.Arguments); !ok {
				return denied
			}
			if !offered {
				return "Error: unknown tool"
			}
			result, err := targetServer.Client.CallToolWithHeaders(ctx, realToolName, tc.Arguments, headersByServer[targetServer.config().ID])
			if err != nil {
				o.logger.Warn("MCP tool call failed",
					zap.String("tool", realToolName),
					zap.String("server", targetServer.config().ID),
					zap.Error(err))
				return fmt.Sprintf("Error: %v", err)
			}
			var text string
			for _, c := range result.Content {
				if c.Type == "text" {
					text += c.Text
				}
			}
			return text
		},
	}

	var onStart func(http.ResponseWriter, http.Flusher)
	if len(disconnectedNames) > 0 {
		onStart = func(w http.ResponseWriter, flusher http.Flusher) {
			warnMsgID := uuid.New().String()
			warnText := fmt.Sprintf("⚠️ Disconnected servers: %s. Using tools from the available servers.", strings.Join(disconnectedNames, ", "))
			WriteSSE(w, flusher, models.NewAGUITextMessageStartEvent(warnMsgID))
			WriteSSE(w, flusher, models.NewAGUITextMessageContentEvent(warnMsgID, warnText))
			WriteSSE(w, flusher, models.NewAGUITextMessageEndEvent(warnMsgID))
		}
	}

	return RunLoop(ctx, w, LoopParams{
		SessionID:         sessionID,
		SessionStore:      sessionStore,
		LLMClient:         o.newTracedLLMClient(modelCfg, "mcp-chat-multi"),
		Tools:             allTools,
		Messages:          ConvertToLLMMessages(req.Messages),
		Handler:           handler,
		Parallel:          false,
		MaxToolCallRounds: o.maxRounds(),
		Logger:            o.logger,
		OnStart:           onStart,
	})
}

// newTracedLLMClient creates an LLM client with Langfuse tracing wrapping.
// The TracedProvider checks for a trace in context at call time, so wrapping is safe even without an active trace.
func (o *ChatOrchestrator) newTracedLLMClient(model *models.LLMModel, genName string) *LLMClient {
	build := llm.NewProvider
	if o.newProvider != nil {
		build = o.newProvider
	}
	provider, err := build(model)
	if err != nil {
		return NewLLMClient(model)
	}
	traced := langfuse.WrapProvider(provider, genName, model.Model)
	return NewLLMClientWithProvider(traced)
}
