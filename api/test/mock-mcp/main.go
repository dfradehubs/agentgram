// mock-mcp is a deterministic upstream MCP server (Streamable HTTP, JSON
// responses, no auth) for end-to-end tests of tool policies, search mode and
// toolsets. Every tool echoes its name and arguments.
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
)

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
}

func schema(required []string, props map[string]string) map[string]any {
	p := map[string]any{}
	for name, typ := range props {
		p[name] = map[string]any{"type": typ}
	}
	return map[string]any{"type": "object", "properties": p, "required": required}
}

var tools = []tool{
	{
		Name:        "search_logs",
		Description: "Search log lines in an index",
		InputSchema: schema([]string{"index", "query"}, map[string]string{"index": "string", "query": "string", "limit": "integer"}),
		Annotations: map[string]any{"readOnlyHint": true},
	},
	{
		Name:        "get_pod_logs",
		Description: "Get the logs of a pod",
		InputSchema: schema([]string{"namespace", "pod"}, map[string]string{"namespace": "string", "pod": "string"}),
		Annotations: map[string]any{"readOnlyHint": true},
	},
	{
		Name:        "delete_pod",
		Description: "Delete a pod",
		InputSchema: schema([]string{"namespace", "pod"}, map[string]string{"namespace": "string", "pod": "string"}),
		Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": true},
	},
	{
		Name:        "restart_deployment",
		Description: "Restart a deployment (no annotations published)",
		InputSchema: schema([]string{"namespace", "deployment"}, map[string]string{"namespace": "string", "deployment": "string"}),
	},
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// echo renders the arguments with sorted keys so the output is stable.
func echo(name string, args map[string]any) string {
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		b, _ := json.Marshal(args[k])
		parts = append(parts, k+"="+string(b))
	}
	return fmt.Sprintf("%s called with %s", name, strings.Join(parts, " "))
}

func handle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req rpcRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if len(req.ID) == 0 { // notification
		w.WriteHeader(http.StatusAccepted)
		return
	}

	var result any
	var rpcErr map[string]any
	switch req.Method {
	case "initialize":
		w.Header().Set("Mcp-Session-Id", "mock-session")
		result = map[string]any{
			"protocolVersion": "2025-06-18",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "mock-mcp", "version": "1.0.0"},
		}
	case "ping":
		result = map[string]any{}
	case "tools/list":
		result = map[string]any{"tools": tools}
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		known := false
		for _, t := range tools {
			known = known || t.Name == p.Name
		}
		if !known {
			rpcErr = map[string]any{"code": -32602, "message": "unknown tool: " + p.Name}
			break
		}
		log.Printf("tools/call %s", echo(p.Name, p.Arguments))
		result = map[string]any{"content": []map[string]any{{"type": "text", "text": echo(p.Name, p.Arguments)}}}
	default:
		rpcErr = map[string]any{"code": -32601, "message": "method not found: " + req.Method}
	}

	resp := map[string]any{"jsonrpc": "2.0", "id": req.ID}
	if rpcErr != nil {
		resp["error"] = rpcErr
	} else {
		resp["result"] = result
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "9100"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", handle)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	log.Printf("mock-mcp listening on :%s/mcp", port)
	log.Fatal(http.ListenAndServe(":"+port, mux))
}
