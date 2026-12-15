// @scope.file mcp.server
// @hash sha256:1ccc26584b459235
// @implements spec.architecture sha256:4ebf85bc431921b3
// @ref default service.core sha256:4d4e1a14018c941f
// @ref default service.ipc sha256:ba8e0360a023371f
// @ref default service.types sha256:0eb9d36f6e74d335
// @ref default mcp.tools sha256:9ebebb628346a7f1
// Standard JSON-RPC 2.0 stdio MCP server exposing Mygopia tools, resources, and safety prompts.

package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"mygopia/internal/service"
)

const (
	protocolVersion = "2025-03-26"
	maxStdioBytes   = 16 << 20
)

// Options configures an MCP stdio server session.
type Options struct {
	Version  string
	ReadOnly bool
	Caller   service.Caller
}

// Server serves JSON-RPC 2.0 MCP requests over stdio.
type Server struct {
	version  string
	readOnly bool
	caller   service.Caller
	tools    []toolDef
	toolMap  map[string]toolDef
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// NewServer constructs an MCP Server backed by opts.Caller.
func NewServer(opts Options) *Server {
	all := buildToolDefs()
	var exposed []toolDef
	byName := make(map[string]toolDef, len(all))
	for _, t := range all {
		if opts.ReadOnly && !t.ReadOnly {
			continue
		}
		exposed = append(exposed, t)
		byName[t.Name] = t
	}
	v := opts.Version
	if v == "" {
		v = "0.4.0"
	}
	return &Server{
		version:  v,
		readOnly: opts.ReadOnly,
		caller:   opts.Caller,
		tools:    exposed,
		toolMap:  byName,
	}
}

// ServeStdio reads newline-delimited JSON-RPC 2.0 messages from in and writes responses to out.
func (s *Server) ServeStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	reader := bufio.NewReaderSize(in, 64*1024)
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line, err := readLineBounded(reader, maxStdioBytes)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		trimmed := strings.TrimSpace(string(line))
		if trimmed == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(trimmed), &req); err != nil {
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
			})
			continue
		}
		// Notifications have no ID and expect no response.
		if len(req.ID) == 0 || strings.TrimSpace(string(req.ID)) == "null" {
			continue
		}
		resp := s.handleRequest(ctx, req)
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
}

func readLineBounded(r *bufio.Reader, limit int) ([]byte, error) {
	var out []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		out = append(out, chunk...)
		if len(out) > limit {
			return nil, fmt.Errorf("JSON-RPC frame exceeds %d bytes", limit)
		}
		if !isPrefix {
			return out, nil
		}
	}
}

func negotiateProtocolVersion(rawParams json.RawMessage) string {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(rawParams) > 0 && json.Unmarshal(rawParams, &p) == nil {
		switch strings.TrimSpace(p.ProtocolVersion) {
		case "2024-10-07", "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25":
			return strings.TrimSpace(p.ProtocolVersion)
		}
	}
	return protocolVersion
}

func (s *Server) handleRequest(ctx context.Context, req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		negotiated := negotiateProtocolVersion(req.Params)
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": negotiated,
				"capabilities": map[string]any{
					"tools":     map[string]any{},
					"resources": map[string]any{},
					"prompts":   map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "mygopia",
					"version": s.version,
				},
				"instructions": serverInstructions(s.readOnly),
			},
		}
	case "ping":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "logging/setLevel":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "resources/templates/list":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"resourceTemplates": []any{}}}
	case "tools/list":
		list := make([]map[string]any, 0, len(s.tools))
		for _, t := range s.tools {
			list = append(list, map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"inputSchema": t.InputSchema,
				"annotations": map[string]any{
					"readOnlyHint":    t.ReadOnly,
					"destructiveHint": t.Destructive,
				},
			})
		}
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"tools": list}}
	case "tools/call":
		return s.handleToolCall(ctx, req)
	case "resources/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"resources": []map[string]any{
					{
						"uri":         "mygopia://status",
						"name":        "Active Repository Status",
						"description": "Live status, binaries, source counts, active tasks, and search index stats for the active Mygopia repository.",
						"mimeType":    "application/json",
					},
					{
						"uri":         "mygopia://repos",
						"name":        "Configured Repositories",
						"description": "Secret-free summary of all Kopia repositories configured in Mygopia.",
						"mimeType":    "application/json",
					},
					{
						"uri":         "mygopia://settings",
						"name":        "Mygopia Settings",
						"description": "Persisted Mygopia application preferences and detected Kopia/rclone paths.",
						"mimeType":    "application/json",
					},
				},
			},
		}
	case "resources/read":
		return s.handleResourceRead(ctx, req)
	case "prompts/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"prompts": listPrompts(),
			},
		}
	case "prompts/get":
		return s.handlePromptGet(req)
	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}
	}
}

func (s *Server) handleToolCall(ctx context.Context, req rpcRequest) rpcResponse {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32602, Message: "invalid tools/call params: " + err.Error()},
		}
	}
	td, ok := s.toolMap[params.Name]
	if !ok {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32602, Message: fmt.Sprintf("unknown or disabled tool %q", params.Name)},
		}
	}
	if s.readOnly && !td.ReadOnly {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  toolErrorResult(fmt.Sprintf("tool %q is disabled in --read-only mode", params.Name)),
		}
	}
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	var result any
	var err error
	if td.CustomHandler != nil {
		result, err = td.CustomHandler(callCtx, s.caller, params.Arguments)
	} else {
		var raw map[string]any
		if len(params.Arguments) > 0 && string(params.Arguments) != "null" {
			if uErr := json.Unmarshal(params.Arguments, &raw); uErr != nil {
				return rpcResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result:  toolErrorResult("invalid arguments JSON: " + uErr.Error()),
				}
			}
		}
		var out any
		err = s.caller.Call(callCtx, td.ServiceMethod, raw, &out)
		result = out
	}
	if err != nil {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  toolErrorResult(err.Error()),
		}
	}
	pretty, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		pretty = []byte(`{"ok":true}`)
	}
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": string(pretty)},
			},
			"isError": false,
		},
	}
}

func toolErrorResult(msg string) map[string]any {
	return map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": "Error: " + msg},
		},
		"isError": true,
	}
}

func (s *Server) handleResourceRead(ctx context.Context, req rpcRequest) rpcResponse {
	var params struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32602, Message: "invalid resources/read params: " + err.Error()},
		}
	}
	var method string
	switch params.URI {
	case "mygopia://status":
		method = "status"
	case "mygopia://repos":
		method = "repo.list"
	case "mygopia://settings":
		method = "settings.get"
	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32602, Message: "unknown resource URI: " + params.URI},
		}
	}
	var out any
	if err := s.caller.Call(ctx, method, nil, &out); err != nil {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32000, Message: err.Error()},
		}
	}
	pretty, _ := json.MarshalIndent(out, "", "  ")
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"contents": []map[string]any{
				{
					"uri":      params.URI,
					"mimeType": "application/json",
					"text":     string(pretty),
				},
			},
		},
	}
}

func serverInstructions(readOnly bool) string {
	base := "Mygopia MCP server manages encrypted Kopia backup repositories, backup sources, snapshots, diffs, file search, policies, maintenance, task history/logs, and application settings."
	if readOnly {
		return base + " This session is running in --read-only mode: only inspection, search, diff, and log tools are enabled."
	}
	return base + " SAFETY POLICY: Always ask for explicit user confirmation BEFORE calling destructive or high-impact tools — specifically delete_snapshots, remove_source, disconnect_repo, delete_policy, run_maintenance (full=true), or restore (especially when overwriting existing files; prefer running restore with dryRun=true first to preview the target path). Never echo raw repository passwords or tokens in responses; prefer passwordEnv/tokenEnv."
}

func listPrompts() []map[string]any {
	return []map[string]any{
		{
			"name":        "backup_health_check",
			"description": "Audit active repository status, backup sources, recent failed tasks, and maintenance health.",
		},
		{
			"name":        "safe_restore_workflow",
			"description": "Locate a file or folder in historical snapshots, preview with dryRun=true, confirm target path with user, then restore.",
			"arguments": []map[string]any{
				{"name": "query", "description": "Filename or path fragment to locate and restore", "required": true},
			},
		},
		{
			"name":        "configure_backup_policy",
			"description": "Inspect current retention/schedule/ignore policies and safely apply user-confirmed updates.",
			"arguments": []map[string]any{
				{"name": "target", "description": "Policy target ('global' or source path)", "required": false},
			},
		},
	}
}

func (s *Server) handlePromptGet(req rpcRequest) rpcResponse {
	var params struct {
		Name      string            `json:"name"`
		Arguments map[string]string `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32602, Message: "invalid prompts/get params: " + err.Error()},
		}
	}
	var text string
	switch params.Name {
	case "backup_health_check":
		text = "Run get_status, list_sources, list_tasks (limit=20), and get_maintenance. Summarize repository connectivity, last backup recency for each source, any failed tasks (inspect their logs via get_task_logs), and suggest concrete remediation steps. Ask the user for confirmation before triggering backups or full maintenance."
	case "safe_restore_workflow":
		q := strings.TrimSpace(params.Arguments["query"])
		text = fmt.Sprintf("1. Use search_files (query=%q) or list_snapshots + browse_snapshot to find the exact objectId and timestamp.\n2. Run restore with dryRun=true first and present the exact objectId, timestamp, mode, and destination targetPath to the user.\n3. Wait for explicit user confirmation before executing restore with dryRun=false (especially if overwriteFiles=true).", q)
	case "configure_backup_policy":
		target := strings.TrimSpace(params.Arguments["target"])
		if target == "" {
			target = "global"
		}
		text = fmt.Sprintf("1. Call get_policy for target=%q and summarize current retention, schedule, ignore rules, and compression.\n2. Propose the exact policy diff to the user and ask for confirmation.\n3. Only after user approval, call set_policy.", target)
	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32602, Message: "unknown prompt: " + params.Name},
		}
	}
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"messages": []map[string]any{
				{
					"role": "user",
					"content": map[string]any{
						"type": "text",
						"text": text,
					},
				},
			},
		},
	}
}
