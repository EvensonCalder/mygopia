package cli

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

func TestCLISubcommandsJSONAndMCPStdio(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.DefaultSettings()
	cfg.Language = config.LangEN
	cfg.Repositories = []config.RepoProfile{
		{ID: "r1", Name: "Studio NAS", ConfigFile: filepath.Join(tmp, "repo.config"), StorageHint: "filesystem"},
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
	caller := &service.LocalCaller{Svc: svc}

	// 1. status --json
	var out, errBuf bytes.Buffer
	code := Run(context.Background(), []string{"status", "--json"}, Options{
		Version: "0.4.0-test",
		Stdout:  &out,
		Stderr:  &errBuf,
		Caller:  caller,
	})
	if code != 0 {
		t.Fatalf("status --json exited %d: %s", code, errBuf.String())
	}
	var st service.StatusResult
	if err := json.Unmarshal(out.Bytes(), &st); err != nil || st.ActiveRepoName != "Studio NAS" {
		t.Fatalf("unexpected status JSON: err=%v out=%s", err, out.String())
	}

	// 2. config set --theme dark
	out.Reset()
	errBuf.Reset()
	code = Run(context.Background(), []string{"config", "set", "--theme", "dark", "--json"}, Options{
		Version: "0.4.0-test",
		Stdout:  &out,
		Stderr:  &errBuf,
		Caller:  caller,
	})
	if code != 0 || !strings.Contains(out.String(), `"dark"`) {
		t.Fatalf("config set failed (code=%d): out=%s err=%s", code, out.String(), errBuf.String())
	}

	// 3. restore --dry-run --json
	out.Reset()
	errBuf.Reset()
	code = Run(context.Background(), []string{"restore", "--object", "obj-1", "--target", filepath.Join(tmp, "restore"), "--dry-run", "--json"}, Options{
		Version: "0.4.0-test",
		Stdout:  &out,
		Stderr:  &errBuf,
		Caller:  caller,
	})
	if code != 0 || !strings.Contains(out.String(), `"dryRun": true`) {
		t.Fatalf("restore --dry-run failed (code=%d): out=%s err=%s", code, out.String(), errBuf.String())
	}

	// 4. mcp --read-only stdio handshake
	out.Reset()
	errBuf.Reset()
	code = Run(context.Background(), []string{"mcp", "--read-only"}, Options{
		Version: "0.4.0-test",
		Stdin:   strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}` + "\n"),
		Stdout:  &out,
		Stderr:  &errBuf,
		Caller:  caller,
	})
	if code != 0 || !strings.Contains(out.String(), `"mygopia"`) || !strings.Contains(out.String(), `--read-only`) {
		t.Fatalf("mcp --read-only failed (code=%d): out=%s err=%s", code, out.String(), errBuf.String())
	}
}
