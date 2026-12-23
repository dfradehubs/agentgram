package mcpserver

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dfradehubs/agentgram-api/internal/models"
)

// Progressive tool discovery. A caller with access to many MCP servers can face
// hundreds of tools: every schema costs context in the client, models pick the
// wrong tool more often, and some clients cap the tool count. Two remedies:
//
//   - Search mode: tools/list returns only search_tools and call_tool. The
//     client searches the caller's catalog and calls what it found through
//     call_tool, with every permission and tool-policy check of a direct call.
//   - Toolsets: admin-defined slices of the catalog served at /mcp/t/<id>.

const (
	searchToolName = "search_tools"
	callToolName   = "call_tool"

	// ToolModeSearch and ToolModeFull are the explicit per-connection choices
	// (?mode= or the X-Agentgram-Tool-Mode header). Empty means "decide from
	// the mcp_search_mode_threshold runtime setting".
	ToolModeSearch = "search"
	ToolModeFull   = "full"

	toolModeHeader = "X-Agentgram-Tool-Mode"

	defaultSearchLimit = 10
	maxSearchLimit     = 50
)

// ToolView is what one /mcp request sees of the catalog.
type ToolView struct {
	Mode    string          // "", ToolModeSearch or ToolModeFull
	Toolset *models.Toolset // nil: the whole catalog
}

type toolViewKey struct{}

func withToolView(ctx context.Context, v ToolView) context.Context {
	return context.WithValue(ctx, toolViewKey{}, v)
}

func toolViewFrom(ctx context.Context) ToolView {
	v, _ := ctx.Value(toolViewKey{}).(ToolView)
	return v
}

// requestedToolMode reads the caller's explicit choice, if any.
func requestedToolMode(r *http.Request) string {
	mode := r.URL.Query().Get("mode")
	if mode == "" {
		mode = r.Header.Get(toolModeHeader)
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case ToolModeSearch:
		return ToolModeSearch
	case ToolModeFull:
		return ToolModeFull
	}
	return ""
}

// viewCatalog is the caller's catalog narrowed to the view's toolset.
func (s *Server) viewCatalog(userEmail string, userGroups []string, view ToolView) []interface{} {
	catalog := s.Catalog(userEmail, userGroups)
	if view.Toolset == nil {
		return catalog
	}
	kept := make([]interface{}, 0, len(catalog))
	for _, tool := range catalog {
		if view.Toolset.Allows(toolName(tool)) {
			kept = append(kept, tool)
		}
	}
	return kept
}

// useSearchMode decides whether tools/list returns the meta tools.
func useSearchMode(view ToolView, catalogSize, threshold int) bool {
	switch view.Mode {
	case ToolModeSearch:
		return true
	case ToolModeFull:
		return false
	}
	return threshold > 0 && catalogSize > threshold
}

func (s *Server) handleToolsListView(req jsonRPCRequest, userEmail string, userGroups []string, view ToolView, searchThreshold int) []byte {
	catalog := s.viewCatalog(userEmail, userGroups, view)
	tools := catalog
	if useSearchMode(view, len(catalog), searchThreshold) {
		tools = []interface{}{buildSearchToolsTool(len(catalog), view.Toolset), buildCallToolTool()}
	}
	return s.marshalResult(req.ID, map[string]interface{}{"tools": tools})
}

// HandleToolsList answers tools/list for a view (handler entry point).
func (s *Server) HandleToolsList(id []byte, userEmail string, userGroups []string, view ToolView, searchThreshold int) []byte {
	return s.handleToolsListView(jsonRPCRequest{JSONRPC: "2.0", ID: id, Method: "tools/list"}, userEmail, userGroups, view, searchThreshold)
}

// SearchResult is the search_tools answer.
type SearchResult struct {
	Query        string        `json:"query"`
	TotalMatches int           `json:"total_matches"`
	Tools        []interface{} `json:"tools"`
	Hint         string        `json:"hint"`
}

// SearchTools ranks the caller's catalog (in this view) against query.
func (s *Server) SearchTools(userEmail string, userGroups []string, view ToolView, query string, limit int) SearchResult {
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	if limit > maxSearchLimit {
		limit = maxSearchLimit
	}
	matches := rankTools(s.viewCatalog(userEmail, userGroups, view), query)
	result := SearchResult{
		Query:        query,
		TotalMatches: len(matches),
		Hint:         "Call a tool with call_tool(name, arguments), using the name and inputSchema returned here.",
	}
	if len(matches) > limit {
		matches = matches[:limit]
	}
	result.Tools = matches
	if result.Tools == nil {
		result.Tools = []interface{}{}
	}
	return result
}

// rankTools scores each tool by how many query terms its name and description
// contain (name hits weigh more, whole-word name hits most) and returns the
// ones that hit at least once, best first. An empty query lists everything by
// name. One-letter terms count only when the query has nothing longer, and
// match whole words.
func rankTools(catalog []interface{}, query string) []interface{} {
	listAll := strings.TrimSpace(query) == ""
	terms := longTerms(tokenize(query))
	type scored struct {
		tool  interface{}
		name  string
		score int
	}
	var hits []scored
	for _, tool := range catalog {
		name := toolName(tool)
		if listAll {
			hits = append(hits, scored{tool: tool, name: name, score: 1})
			continue
		}
		lowerName := strings.ToLower(name)
		nameTokens := map[string]bool{}
		for _, t := range tokenize(name) {
			nameTokens[t] = true
		}
		description := strings.ToLower(toolDescription(tool))
		descriptionTokens := map[string]bool{}
		for _, t := range tokenize(description) {
			descriptionTokens[t] = true
		}
		score := 0
		for _, term := range terms {
			oneLetter := utf8.RuneCountInString(term) == 1
			if nameTokens[term] {
				score += 5
			} else if !oneLetter && strings.Contains(lowerName, term) {
				score += 3
			}
			if descriptionTokens[term] || (!oneLetter && strings.Contains(description, term)) {
				score++
			}
		}
		if score > 0 {
			hits = append(hits, scored{tool: tool, name: name, score: score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].name < hits[j].name
	})
	out := make([]interface{}, len(hits))
	for i, h := range hits {
		out[i] = h.tool
	}
	return out
}

// tokenize lowercases and splits on anything that is not a letter or digit.
func tokenize(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// longTerms drops one-letter noise, unless there is nothing else.
func longTerms(terms []string) []string {
	var long []string
	for _, t := range terms {
		if utf8.RuneCountInString(t) > 1 {
			long = append(long, t)
		}
	}
	if len(long) == 0 {
		return terms
	}
	return long
}

func toolName(tool interface{}) string {
	def, _ := tool.(map[string]interface{})
	name, _ := def["name"].(string)
	return name
}

func toolDescription(tool interface{}) string {
	def, _ := tool.(map[string]interface{})
	desc, _ := def["description"].(string)
	return desc
}

func isMetaTool(name string) bool {
	return name == searchToolName || name == callToolName
}

func buildSearchToolsTool(catalogSize int, toolset *models.Toolset) map[string]interface{} {
	scope := "agents, MCP server tools, groups and skills"
	if toolset != nil {
		scope = "the tools of the " + toolset.Name + " toolset"
	}
	return map[string]interface{}{
		"name": searchToolName,
		"description": "Search the " + strconv.Itoa(catalogSize) + " tools available to you (" + scope + ") by keywords, " +
			"e.g. \"kubernetes pod logs\" or \"create jira issue\". Returns matching tool names, descriptions and input " +
			"schemas. Then run one with call_tool. Search again with other words if nothing fits.",
		"inputSchema": map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"query": map[string]interface{}{
					"type":        "string",
					"description": "Keywords describing what you want to do. Empty lists tools alphabetically.",
				},
				"limit": map[string]interface{}{
					"type":        "integer",
					"description": "Max tools to return (default 10, max 50).",
				},
			},
			"required": []string{"query"},
		},
		"annotations": map[string]interface{}{"readOnlyHint": true},
	}
}

func buildCallToolTool() map[string]interface{} {
	return map[string]interface{}{
		"name": callToolName,
		"description": "Run a tool found with search_tools. Pass its exact name and an arguments object that " +
			"matches its inputSchema. The same permissions apply as calling the tool directly. Tools marked " +
			"destructive in search results change things: confirm with the user first.",
		"inputSchema": map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"name": map[string]interface{}{
					"type":        "string",
					"description": "Exact tool name from search_tools",
				},
				"arguments": map[string]interface{}{
					"type":        "object",
					"description": "Arguments for the tool, matching its inputSchema",
				},
			},
			"required": []string{"name"},
		},
	}
}
