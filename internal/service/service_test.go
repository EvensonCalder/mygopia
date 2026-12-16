package service

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mygopia/internal/config"
	"mygopia/internal/index"
	"mygopia/internal/kopia"
)

func TestServiceIPCRoundTripSettingsSearchTasksAndDryRunRestore(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.DefaultSettings()
	cfg.Language = config.LangEN
	cfg.Repositories = []config.RepoProfile{
		{ID: "repo-1", Name: "Primary Vault", ConfigFile: filepath.Join(tmp, "repo.config"), StorageHint: "filesystem"},
	}
	cfg.ActiveRepoID = "repo-1"

	svc, err := New(Options{
		Version:        "0.4.0-test",
		UserDataDir:    tmp,
		CacheDir:       tmp,
		LogDir:         tmp,
		Settings:       &cfg,
		DisableServers: true,
	})
	if err != nil {
		t.Fatalf("New service: %v", err)
	}
	defer svc.Close()

	// Seed search catalog & persisted task history
	svc.indexer.SeedRepo("repo-1", "Primary Vault", []index.SearchItem{
		{
			RepoID:         "repo-1",
			RepoName:       "Primary Vault",
			Source:         kopia.SourceInfo{UserName: "alex", Host: "mac", Path: "/Users/alex/Docs"},
			Path:           "Specs/architecture.md",
			Name:           "architecture.md",
			Ext:            "md",
			OnDisk:         true,
			LatestSize:     4096,
			Versions:       2,
			LatestObjectID: "obj-arch-2",
		},
	})
	_ = svc.history.Upsert("repo-1", kopia.TaskInfo{
		ID:          "task-hist-1",
		Kind:        "Snapshot",
		Description: "/Users/alex/Docs",
		Status:      "SUCCESS",
		StartTime:   kopia.FlexTime{Time: time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)},
	}, []kopia.TaskLogEntry{
		{Timestamp: 1700000100, Level: 0, Text: "uploaded 12 files"},
	})

	// Start real local IPC server (Unix socket on macOS/Linux; bearer-token loopback on Windows)
	srv, err := StartIPCServer(tmp, svc)
	if err != nil {
		t.Fatalf("StartIPCServer: %v", err)
	}
	defer srv.Close()

	ctx := context.Background()
	client, err := DialIPC(ctx, tmp)
	if err != nil {
		t.Fatalf("DialIPC: %v", err)
	}
	defer client.Close()

	// 1. Status over IPC
	var st StatusResult
	if err := client.Call(ctx, "status", RepoRef{}, &st); err != nil {
		t.Fatalf("IPC status: %v", err)
	}
	if st.ActiveRepoID != "repo-1" || st.Version != "0.4.0-test" {
		t.Fatalf("unexpected status: %+v", st)
	}

	// 2. Settings update over IPC + disk persistence
	newTheme := config.ThemeDark
	var updated SettingsResult
	if err := client.Call(ctx, "settings.update", SettingsUpdateRequest{Theme: &newTheme}, &updated); err != nil {
		t.Fatalf("IPC settings.update: %v", err)
	}
	if updated.Settings.Theme != config.ThemeDark {
		t.Fatalf("expected theme=dark, got %q", updated.Settings.Theme)
	}

	// 3. Search over IPC
	var searchRes index.Result
	if err := client.Call(ctx, "search", SearchRequest{Query: "architecture"}, &searchRes); err != nil {
		t.Fatalf("IPC search: %v", err)
	}
	if searchRes.TotalMatched != 1 || searchRes.Items[0].Name != "architecture.md" {
		t.Fatalf("unexpected search result: %+v", searchRes)
	}

	// 4. Persisted task list & logs over IPC
	var tasks []kopia.TaskInfo
	if err := client.Call(ctx, "task.list", TaskListRequest{}, &tasks); err != nil {
		t.Fatalf("IPC task.list: %v", err)
	}
	if len(tasks) != 1 || tasks[0].ID != "task-hist-1" {
		t.Fatalf("expected persisted task-hist-1, got %+v", tasks)
	}
	var logs []kopia.TaskLogEntry
	if err := client.Call(ctx, "task.logs", TaskLogsRequest{TaskID: "task-hist-1"}, &logs); err != nil {
		t.Fatalf("IPC task.logs: %v", err)
	}
	if len(logs) != 1 || logs[0].Text != "uploaded 12 files" {
		t.Fatalf("unexpected task logs: %+v", logs)
	}

	// 5. Dry-run restore over IPC
	var restoreRes RestoreResult
	if err := client.Call(ctx, "restore.start", RestoreRequest{
		ObjectID:   "obj-arch-2",
		TargetPath: filepath.Join(tmp, "out"),
		Mode:       "folder",
		DryRun:     true,
	}, &restoreRes); err != nil {
		t.Fatalf("IPC restore dry-run: %v", err)
	}
	if !restoreRes.DryRun || restoreRes.ObjectID != "obj-arch-2" {
		t.Fatalf("unexpected dry-run restore result: %+v", restoreRes)
	}
}

func TestIPCServerCloseWithIdleClientAndRedial(t *testing.T) {
	tmp := t.TempDir()
	svc, err := New(Options{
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

	srv1, err := StartIPCServer(tmp, svc)
	if err != nil {
		t.Fatalf("StartIPCServer #1: %v", err)
	}

	ctx := context.Background()
	client, err := DialIPC(ctx, tmp)
	if err != nil {
		_ = srv1.Close()
		t.Fatalf("DialIPC: %v", err)
	}
	defer client.Close()

	// Closing server while a long-lived idle client (e.g. MCP process) stays connected must never deadlock.
	closed := make(chan struct{})
	go func() {
		_ = srv1.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("IPCServer.Close deadlocked with an active idle client connection")
	}

	// Starting a new server (GUI relaunch) lets the existing IPCClient auto-redial transparently.
	srv2, err := StartIPCServer(tmp, svc)
	if err != nil {
		t.Fatalf("StartIPCServer #2: %v", err)
	}
	defer srv2.Close()

	var st StatusResult
	if err := client.Call(ctx, "status", RepoRef{}, &st); err != nil {
		t.Fatalf("IPCClient failed to auto-redial after server restart: %v", err)
	}
	if st.Version != "0.4.0-test" {
		t.Fatalf("unexpected status after redial: %+v", st)
	}
}

func TestServiceLiveRepoSyncViaSyncSettingsAndDiskReload(t *testing.T) {
	tmp := t.TempDir()
	kopiaDir := filepath.Join(tmp, "kopia-cfg")
	if err := os.MkdirAll(kopiaDir, 0o700); err != nil {
		t.Fatalf("mkdir kopiaDir: %v", err)
	}

	cfg := config.DefaultSettings()
	cfg.ConfigDir = kopiaDir
	cfg.Repositories = []config.RepoProfile{
		{ID: "repo-1", Name: "Primary", ConfigFile: filepath.Join(kopiaDir, "repository.config"), StorageHint: "filesystem"},
	}
	cfg.ActiveRepoID = "repo-1"
	if err := config.Save(tmp, cfg); err != nil {
		t.Fatalf("config.Save initial: %v", err)
	}

	svc, err := New(Options{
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

	// 1. GUI adds a repo and calls SyncSettings -> ListRepos sees it immediately
	cfgWithSecond := cfg
	cfgWithSecond.Repositories = append(slices.Clone(cfg.Repositories), config.RepoProfile{
		ID: "repo-2", Name: "Cloud Backup", ConfigFile: filepath.Join(kopiaDir, "repository-cloud.config"), StorageHint: "s3: bucket",
	})
	svc.SyncSettings(cfgWithSecond)

	repos, err := svc.ListRepos(ctx)
	if err != nil {
		t.Fatalf("ListRepos after SyncSettings: %v", err)
	}
	if len(repos) != 2 || repos[1].ID != "repo-2" {
		t.Fatalf("expected repo-2 immediately after SyncSettings, got %+v", repos)
	}

	// 2. External save to settings.json (e.g. GUI saves while MCP is headless) -> auto-reloads on next ListRepos
	time.Sleep(15 * time.Millisecond) // ensure filesystem mtime advances
	cfgWithThird := cfgWithSecond
	cfgWithThird.Repositories = append(slices.Clone(cfgWithSecond.Repositories), config.RepoProfile{
		ID: "repo-3", Name: "NAS Archive", ConfigFile: filepath.Join(kopiaDir, "repository-nas.config"), StorageHint: "sftp: nas",
	})
	if err := config.Save(tmp, cfgWithThird); err != nil {
		t.Fatalf("config.Save third: %v", err)
	}
	repos, err = svc.ListRepos(ctx)
	if err != nil {
		t.Fatalf("ListRepos after disk settings.json change: %v", err)
	}
	if len(repos) != 3 || repos[2].ID != "repo-3" {
		t.Fatalf("expected repo-3 after disk settings.json change, got %+v", repos)
	}

	// 3. New repository-*.config file created directly in ConfigDir -> auto-discovered on next ListRepos
	extraCfgPath := filepath.Join(kopiaDir, "repository-extra.config")
	if err := os.WriteFile(extraCfgPath, []byte(`{"storage":{"type":"filesystem","config":{"path":"/tmp/b"}},"description":"Extra Vault"}`), 0o600); err != nil {
		t.Fatalf("write extra config: %v", err)
	}
	repos, err = svc.ListRepos(ctx)
	if err != nil {
		t.Fatalf("ListRepos after new kopia config file: %v", err)
	}
	foundExtra := false
	for _, r := range repos {
		if r.ConfigFile == extraCfgPath {
			foundExtra = true
			break
		}
	}
	if !foundExtra {
		t.Fatalf("expected auto-discovered %s in ListRepos, got %+v", extraCfgPath, repos)
	}
}
