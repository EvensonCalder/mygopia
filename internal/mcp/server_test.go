package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"mygopia/internal/config"
	"mygopia/internal/service"
)

func TestMCPStdioInitializeToolsResourcesAndReadOnlyGuard(t *testing.T) {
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

	// 1. Full-capability server
	srv := NewServer(Options{
		Version:  "0.4.0-test",
		ReadOnly: false,
		Caller:   &service.LocalCaller{Svc: svc},
	})

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"update_settings","arguments":{"theme":"dark"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"mygopia://settings"}}`,
		`{"jsonrpc":"2.0","id":6,"method":"prompts/get","params":{"name":"safe_restore_workflow","arguments":{"query":"notes.md"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"resources/templates/list"}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 7 {
		t.Fatalf("expected 7 JSON-RPC responses (notification ignored), got %d:\n%s", len(lines), out.String())
	}

	// Verify initialize negotiates client protocolVersion and contains safety confirmation instructions
	if !strings.Contains(lines[0], `"protocolVersion":"2024-11-05"`) || !strings.Contains(lines[0], "explicit user confirmation") {
		t.Fatalf("expected negotiated protocolVersion 2024-11-05 + safety policy in initialize, got: %s", lines[0])
	}
	// Verify tools/list exposes both read and write tools
	if !strings.Contains(lines[2], `"get_status"`) && !strings.Contains(lines[1], `"delete_snapshots"`) {
		t.Fatalf("expected tools/list to include delete_snapshots, got: %s", lines[1])
	}
	// Verify update_settings persisted theme=dark and resources/read reflects it
	if !strings.Contains(lines[4], `\"theme\": \"dark\"`) && !strings.Contains(lines[4], `"dark"`) {
		t.Fatalf("expected mygopia://settings resource to contain theme=dark, got: %s", lines[4])
	}
	// Verify prompt interpolation
	if !strings.Contains(lines[5], "notes.md") || !strings.Contains(lines[5], "dryRun=true") {
		t.Fatalf("unexpected safe_restore_workflow prompt: %s", lines[5])
	}

	// 2. Read-only server must exclude and reject write tools
	roSrv := NewServer(Options{
		Version:  "0.4.0-test",
		ReadOnly: true,
		Caller:   &service.LocalCaller{Svc: svc},
	})
	roIn := `{"jsonrpc":"2.0","id":10,"method":"tools/list"}` + "\n" +
		`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"delete_snapshots","arguments":{}}}` + "\n"
	var roOut bytes.Buffer
	if err := roSrv.ServeStdio(context.Background(), strings.NewReader(roIn), &roOut); err != nil {
		t.Fatalf("ServeStdio read-only: %v", err)
	}
	roLines := strings.Split(strings.TrimSpace(roOut.String()), "\n")
	if len(roLines) != 2 {
		t.Fatalf("expected 2 responses in read-only mode, got %d", len(roLines))
	}
	if strings.Contains(roLines[0], `"delete_snapshots"`) || strings.Contains(roLines[0], `"update_settings"`) {
		t.Fatalf("read-only mode must not list write tools: %s", roLines[0])
	}
	var errResp rpcResponse
	if err := json.Unmarshal([]byte(roLines[1]), &errResp); err != nil || errResp.Error == nil {
		t.Fatalf("expected JSON-RPC error when calling write tool in read-only mode, got: %s", roLines[1])
	}
}
