package mcp

import (
	"bufio"
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"mygopia/internal/config"
	"mygopia/internal/service"
)

func TestMCPOfficialClientEndToEndAndReadOnlyGuard(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.DefaultSettings()
	cfg.Language = config.LangEN
	cfg.Repositories = []config.RepoProfile{
		{ID: "r1", Name: "Local Vault", ConfigFile: filepath.Join(tmp, "repo.config"), StorageHint: "filesystem"},
	}
	cfg.ActiveRepoID = "r1"

	svc, err := service.New(service.Options{
		Version:        "0.4.0-test",
		UserDataDir:    tmp,
		CacheDir:       tmp,
		LogDir:         tmp,
		Settings:       &cfg,
		DisableServers: true,
	})
	if err != nil {
		t.Fatalf("service.New: %v", err)
	}
	defer svc.Close()

	ctx := context.Background()

	// 1. Full-capability server tested via official MCP Go SDK client
	srv := NewServer(Options{
		Version:  "0.4.0-test",
		ReadOnly: false,
		Caller:   &service.LocalCaller{Svc: svc},
	})
	serverTransport, clientTransport := sdkmcp.NewInMemoryTransports()
	serverSession, err := srv.SDKServer().Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server Connect: %v", err)
	}
	defer serverSession.Close()

	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client Connect: %v", err)
	}
	defer session.Close()

	initRes := session.InitializeResult()
	if initRes == nil || !strings.Contains(initRes.Instructions, "explicit user confirmation") {
		t.Fatalf("expected safety policy instructions in InitializeResult, got: %+v", initRes)
	}

	toolsRes, err := session.ListTools(ctx, &sdkmcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	hasStatus, hasDelete := false, false
	for _, tl := range toolsRes.Tools {
		if tl.Name == "get_status" {
			hasStatus = true
		}
		if tl.Name == "delete_snapshots" {
			hasDelete = true
		}
	}
	if !hasStatus || !hasDelete {
		t.Fatalf("expected get_status and delete_snapshots in ListTools, got %d tools", len(toolsRes.Tools))
	}

	// Call get_status
	stRes, err := session.CallTool(ctx, &sdkmcp.CallToolParams{Name: "get_status", Arguments: map[string]any{}})
	if err != nil || stRes.IsError || len(stRes.Content) == 0 {
		t.Fatalf("CallTool get_status failed: err=%v res=%+v", err, stRes)
	}
	if tc, ok := stRes.Content[0].(*sdkmcp.TextContent); !ok || !strings.Contains(tc.Text, "Local Vault") {
		t.Fatalf("unexpected get_status content: %+v", stRes.Content[0])
	}

	// Call update_settings and verify via mygopia://settings resource
	updRes, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
		Name:      "update_settings",
		Arguments: map[string]any{"theme": "dark"},
	})
	if err != nil || updRes.IsError {
		t.Fatalf("CallTool update_settings failed: err=%v res=%+v", err, updRes)
	}
	resRead, err := session.ReadResource(ctx, &sdkmcp.ReadResourceParams{URI: "mygopia://settings"})
	if err != nil || len(resRead.Contents) == 0 || !strings.Contains(resRead.Contents[0].Text, `"dark"`) {
		t.Fatalf("expected mygopia://settings to contain theme=dark, err=%v res=%+v", err, resRead)
	}

	// Verify prompt interpolation
	promptRes, err := session.GetPrompt(ctx, &sdkmcp.GetPromptParams{
		Name:      "safe_restore_workflow",
		Arguments: map[string]string{"query": "notes.md"},
	})
	if err != nil || len(promptRes.Messages) == 0 {
		t.Fatalf("GetPrompt failed: err=%v res=%+v", err, promptRes)
	}
	if tc, ok := promptRes.Messages[0].Content.(*sdkmcp.TextContent); !ok || !strings.Contains(tc.Text, "notes.md") || !strings.Contains(tc.Text, "dryRun=true") {
		t.Fatalf("unexpected safe_restore_workflow prompt: %+v", promptRes.Messages[0].Content)
	}

	// 2. Read-only server must exclude and reject write tools
	roSrv := NewServer(Options{
		Version:  "0.4.0-test",
		ReadOnly: true,
		Caller:   &service.LocalCaller{Svc: svc},
	})
	roSrvT, roCliT := sdkmcp.NewInMemoryTransports()
	roServerSession, err := roSrv.SDKServer().Connect(ctx, roSrvT, nil)
	if err != nil {
		t.Fatalf("ro server Connect: %v", err)
	}
	defer roServerSession.Close()

	roSession, err := client.Connect(ctx, roCliT, nil)
	if err != nil {
		t.Fatalf("ro client Connect: %v", err)
	}
	defer roSession.Close()

	roTools, err := roSession.ListTools(ctx, &sdkmcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ro ListTools: %v", err)
	}
	for _, tl := range roTools.Tools {
		if tl.Name == "delete_snapshots" || tl.Name == "update_settings" {
			t.Fatalf("read-only mode must not list write tool %q", tl.Name)
		}
	}
	if _, err := roSession.CallTool(ctx, &sdkmcp.CallToolParams{Name: "delete_snapshots", Arguments: map[string]any{}}); err == nil {
		t.Fatal("expected error when calling write tool in read-only mode")
	}
}

func TestMCPStdioLegacy2024ProtocolHandshake(t *testing.T) {
	tmp := t.TempDir()
	svc, err := service.New(service.Options{
		Version:        "0.4.0-test",
		UserDataDir:    tmp,
		CacheDir:       tmp,
		LogDir:         tmp,
		DisableServers: true,
	})
	if err != nil {
		t.Fatalf("service.New: %v", err)
	}
	defer svc.Close()

	srv := NewServer(Options{
		Version: "0.4.0-test",
		Caller:  &service.LocalCaller{Svc: svc},
	})

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		defer outW.Close()
		done <- srv.ServeStdio(context.Background(), inR, outW)
	}()

	reader := bufio.NewReader(outR)
	send := func(msg string) {
		if _, err := io.WriteString(inW, msg+"\n"); err != nil {
			t.Fatalf("write stdin: %v", err)
		}
	}
	readLine := func() string {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read stdout: %v", err)
		}
		return strings.TrimSpace(line)
	}

	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"legacy","version":"1.0"}}}`)
	initLine := readLine()
	if !strings.Contains(initLine, `"protocolVersion":"2024-11-05"`) {
		t.Fatalf("expected negotiated protocolVersion 2024-11-05, got: %s", initLine)
	}

	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	toolsLine := readLine()
	if !strings.Contains(toolsLine, `"get_status"`) {
		t.Fatalf("expected get_status in tools/list, got: %s", toolsLine)
	}

	send(`{"jsonrpc":"2.0","id":3,"method":"resources/templates/list","params":{}}`)
	tmplLine := readLine()
	if !strings.Contains(tmplLine, `"resourceTemplates"`) {
		t.Fatalf("expected resourceTemplates in response, got: %s", tmplLine)
	}

	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
}
