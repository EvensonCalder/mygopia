// @scope.file mcp.server
// @hash sha256:2166c25c64859fac
// @implements spec.architecture sha256:4ebf85bc431921b3
// @ref default service.core sha256:4d4e1a14018c941f
// @ref default service.ipc sha256:ba8e0360a023371f
// @ref default service.types sha256:0eb9d36f6e74d335
// @ref default mcp.tools sha256:9ebebb628346a7f1
// Official Model Context Protocol Go SDK stdio MCP server exposing Mygopia tools, resources, and safety prompts.

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"mygopia/internal/service"
)

// Options configures an MCP stdio server session.
type Options struct {
	Version  string
	ReadOnly bool
	Caller   service.Caller
}

// Server wraps an official Model Context Protocol Go SDK server backed by a Mygopia service.Caller.
type Server struct {
	version  string
	readOnly bool
	caller   service.Caller
	sdk      *sdkmcp.Server
}

type nopWriteCloser struct {
	io.Writer
}

func (nopWriteCloser) Close() error { return nil }

// NewServer constructs a standard MCP Server backed by opts.Caller using github.com/modelcontextprotocol/go-sdk/mcp.
func NewServer(opts Options) *Server {
	v := opts.Version
	if v == "" {
		v = "0.4.0"
	}
	sdkSrv := sdkmcp.NewServer(
		&sdkmcp.Implementation{
			Name:    "mygopia",
			Title:   "Mygopia",
			Version: v,
		},
		&sdkmcp.ServerOptions{
			Instructions: serverInstructions(opts.ReadOnly),
		},
	)

	s := &Server{
		version:  v,
		readOnly: opts.ReadOnly,
		caller:   opts.Caller,
		sdk:      sdkSrv,
	}
	s.registerTools()
	s.registerResources()
	s.registerPrompts()
	return s
}

// SDKServer returns the underlying official *sdkmcp.Server (useful for in-memory client tests or custom transports).
func (s *Server) SDKServer() *sdkmcp.Server {
	return s.sdk
}

// ServeStdio serves MCP over newline-delimited JSON-RPC stdio (using official StdioTransport for os.Stdin/os.Stdout
// or IOTransport for custom streams).
func (s *Server) ServeStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	var transport sdkmcp.Transport
	if in == os.Stdin && out == os.Stdout {
		transport = &sdkmcp.StdioTransport{}
	} else {
		rc, ok := in.(io.ReadCloser)
		if !ok {
			rc = io.NopCloser(in)
		}
		wc, ok := out.(io.WriteCloser)
		if !ok {
			wc = nopWriteCloser{Writer: out}
		}
		transport = &sdkmcp.IOTransport{
			Reader: rc,
			Writer: wc,
		}
	}
	err := s.sdk.Run(ctx, transport)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func (s *Server) registerTools() {
	for _, td := range buildToolDefs() {
		if s.readOnly && !td.ReadOnly {
			continue
		}
		toolDef := td
		destructive := toolDef.Destructive
		openWorld := false
		s.sdk.AddTool(
			&sdkmcp.Tool{
				Name:        toolDef.Name,
				Description: toolDef.Description,
				InputSchema: toolDef.InputSchema,
				Annotations: &sdkmcp.ToolAnnotations{
					ReadOnlyHint:    toolDef.ReadOnly,
					DestructiveHint: &destructive,
					OpenWorldHint:   &openWorld,
				},
			},
			func(ctx context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
				if s.readOnly && !toolDef.ReadOnly {
					return toolErrorResult(fmt.Sprintf("tool %q is disabled in --read-only mode", toolDef.Name)), nil
				}
				callCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
				defer cancel()

				var rawArgs json.RawMessage
				if req != nil && req.Params != nil {
					rawArgs = req.Params.Arguments
				}

				var result any
				var err error
				if toolDef.CustomHandler != nil {
					result, err = toolDef.CustomHandler(callCtx, s.caller, rawArgs)
				} else {
					var argMap map[string]any
					trimmed := strings.TrimSpace(string(rawArgs))
					if trimmed != "" && trimmed != "null" {
						if uErr := json.Unmarshal(rawArgs, &argMap); uErr != nil {
							return toolErrorResult("invalid arguments JSON: " + uErr.Error()), nil
						}
					}
					var out any
					err = s.caller.Call(callCtx, toolDef.ServiceMethod, argMap, &out)
					result = out
				}
				if err != nil {
					return toolErrorResult(err.Error()), nil
				}
				pretty, err := json.MarshalIndent(result, "", "  ")
				if err != nil {
					pretty = []byte(`{"ok":true}`)
				}
				return &sdkmcp.CallToolResult{
					Content: []sdkmcp.Content{
						&sdkmcp.TextContent{Text: string(pretty)},
					},
				}, nil
			},
		)
	}
}

func toolErrorResult(msg string) *sdkmcp.CallToolResult {
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{
			&sdkmcp.TextContent{Text: "Error: " + msg},
		},
		IsError: true,
	}
}

func (s *Server) registerResources() {
	resources := []struct {
		uri    string
		name   string
		desc   string
		method string
	}{
		{
			uri:    "mygopia://status",
			name:   "Active Repository Status",
			desc:   "Live status, binaries, source counts, active tasks, and search index stats for the active Mygopia repository.",
			method: "status",
		},
		{
			uri:    "mygopia://repos",
			name:   "Configured Repositories",
			desc:   "Secret-free summary of all Kopia repositories configured in Mygopia.",
			method: "repo.list",
		},
		{
			uri:    "mygopia://settings",
			name:   "Mygopia Settings",
			desc:   "Persisted Mygopia application preferences and detected Kopia/rclone paths.",
			method: "settings.get",
		},
	}

	for _, r := range resources {
		resSpec := r
		s.sdk.AddResource(
			&sdkmcp.Resource{
				URI:         resSpec.uri,
				Name:        resSpec.name,
				Description: resSpec.desc,
				MIMEType:    "application/json",
			},
			func(ctx context.Context, _ *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
				var out any
				if err := s.caller.Call(ctx, resSpec.method, nil, &out); err != nil {
					return nil, err
				}
				pretty, _ := json.MarshalIndent(out, "", "  ")
				return &sdkmcp.ReadResourceResult{
					Contents: []*sdkmcp.ResourceContents{
						{
							URI:      resSpec.uri,
							MIMEType: "application/json",
							Text:     string(pretty),
						},
					},
				}, nil
			},
		)
	}
}

func (s *Server) registerPrompts() {
	s.sdk.AddPrompt(
		&sdkmcp.Prompt{
			Name:        "backup_health_check",
			Description: "Audit active repository status, backup sources, recent failed tasks, and maintenance health.",
		},
		func(_ context.Context, _ *sdkmcp.GetPromptRequest) (*sdkmcp.GetPromptResult, error) {
			return &sdkmcp.GetPromptResult{
				Description: "Audit active repository health",
				Messages: []*sdkmcp.PromptMessage{
					{
						Role: "user",
						Content: &sdkmcp.TextContent{
							Text: "Run get_status, list_sources, list_tasks (limit=20), and get_maintenance. Summarize repository connectivity, last backup recency for each source, any failed tasks (inspect their logs via get_task_logs), and suggest concrete remediation steps. Ask the user for confirmation before triggering backups or full maintenance.",
						},
					},
				},
			}, nil
		},
	)

	s.sdk.AddPrompt(
		&sdkmcp.Prompt{
			Name:        "safe_restore_workflow",
			Description: "Locate a file or folder in historical snapshots, preview with dryRun=true, confirm target path with user, then restore.",
			Arguments: []*sdkmcp.PromptArgument{
				{Name: "query", Description: "Filename or path fragment to locate and restore", Required: true},
			},
		},
		func(_ context.Context, req *sdkmcp.GetPromptRequest) (*sdkmcp.GetPromptResult, error) {
			q := ""
			if req != nil && req.Params != nil {
				q = strings.TrimSpace(req.Params.Arguments["query"])
			}
			text := fmt.Sprintf("1. Use search_files (query=%q) or list_snapshots + browse_snapshot to find the exact objectId and timestamp.\n2. Run restore with dryRun=true first and present the exact objectId, timestamp, mode, and destination targetPath to the user.\n3. Wait for explicit user confirmation before executing restore with dryRun=false (especially if overwriteFiles=true).", q)
			return &sdkmcp.GetPromptResult{
				Description: "Safe restore workflow with dry-run confirmation",
				Messages: []*sdkmcp.PromptMessage{
					{Role: "user", Content: &sdkmcp.TextContent{Text: text}},
				},
			}, nil
		},
	)

	s.sdk.AddPrompt(
		&sdkmcp.Prompt{
			Name:        "configure_backup_policy",
			Description: "Inspect current retention/schedule/ignore policies and safely apply user-confirmed updates.",
			Arguments: []*sdkmcp.PromptArgument{
				{Name: "target", Description: "Policy target ('global' or source path)", Required: false},
			},
		},
		func(_ context.Context, req *sdkmcp.GetPromptRequest) (*sdkmcp.GetPromptResult, error) {
			target := ""
			if req != nil && req.Params != nil {
				target = strings.TrimSpace(req.Params.Arguments["target"])
			}
			if target == "" {
				target = "global"
			}
			text := fmt.Sprintf("1. Call get_policy for target=%q and summarize current retention, schedule, ignore rules, and compression.\n2. Propose the exact policy diff to the user and ask for confirmation.\n3. Only after user approval, call set_policy.", target)
			return &sdkmcp.GetPromptResult{
				Description: "Inspect and confirm backup policy updates",
				Messages: []*sdkmcp.PromptMessage{
					{Role: "user", Content: &sdkmcp.TextContent{Text: text}},
				},
			}, nil
		},
	)
}

func serverInstructions(readOnly bool) string {
	base := "Mygopia MCP server manages encrypted Kopia backup repositories, backup sources, snapshots, diffs, file search, policies, maintenance, task history/logs, and application settings."
	if readOnly {
		return base + " This session is running in --read-only mode: only inspection, search, diff, and log tools are enabled."
	}
	return base + " SAFETY POLICY: Always ask for explicit user confirmation BEFORE calling destructive or high-impact tools — specifically delete_snapshots, remove_source, disconnect_repo, delete_policy, run_maintenance (full=true), or restore (especially when overwriting existing files; prefer running restore with dryRun=true first to preview the target path). Never echo raw repository passwords or tokens in responses; prefer passwordEnv/tokenEnv."
}
