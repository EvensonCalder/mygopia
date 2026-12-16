// @scope.file service.core
// @hash sha256:d58bdf53eaae61a7
// @implements spec.architecture sha256:4ebf85bc431921b3
// @ref default config.store sha256:add1bd0d0a6c1212
// @ref default index.diff sha256:bffd1e6ac38d6e3a
// @ref default index.engine sha256:1aea8ec7725d31ae
// @ref default index.local_diff sha256:73771143aa5aa7f2
// @ref default index.search sha256:dee0e6b0225186a9
// @ref default kopia.cli sha256:f11fd6c9a799ad7e
// @ref default kopia.client sha256:c1253141ff6ec455
// @ref default kopia.manager sha256:c3304fcdd20012d4
// @ref default kopia.task_history sha256:ef3b7dfb49128887
// @ref default kopia.types sha256:06dd81559d688041
// @ref default service.types sha256:0eb9d36f6e74d335
// UI-independent Mygopia application service shared by desktop GUI, local IPC, CLI, and MCP.

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"mygopia/internal/config"
	"mygopia/internal/index"
	"mygopia/internal/kopia"
)

// Options configures a standalone or GUI-attached Service instance.
type Options struct {
	Version          string
	UserDataDir      string
	CacheDir         string
	LogDir           string
	Settings         *config.Settings
	Manager          *kopia.Manager // optional: reuse GUI's live Manager
	Indexer          *index.Engine  // optional: reuse GUI's live Engine
	DisableServers   bool           // true in unit tests without kopia binary
	OnSettingsChange func(config.Settings)
	OnRepoActivated  func(repoID string)
	OnStateMutated   func()
}

// Service exposes full read/write repository, backup, snapshot, diff, search, policy, task, and settings operations.
type Service struct {
	mu               sync.RWMutex
	version          string
	userDataDir      string
	cacheDir         string
	logDir           string
	settings         config.Settings
	settingsModTime  time.Time
	disableServers   bool
	kopiaBin         string
	rcloneBin        string
	manager          *kopia.Manager
	ownsManager      bool
	indexer          *index.Engine
	ownsIndexer      bool
	history          *kopia.TaskHistoryStore
	onSettingsChange func(config.Settings)
	onRepoActivated  func(repoID string)
	onStateMutated   func()
}

// DefaultDirs resolves the OS-standard Mygopia data, cache, and log directories matching the desktop GUI.
func DefaultDirs() (userDataDir, cacheDir, logDir string, err error) {
	cfgBase, err := os.UserConfigDir()
	if err != nil {
		return "", "", "", fmt.Errorf("resolve user config dir: %w", err)
	}
	cacheBase, err := os.UserCacheDir()
	if err != nil {
		cacheBase = cfgBase
	}
	userDataDir = filepath.Join(cfgBase, "Mygopia")
	cacheDir = filepath.Join(cacheBase, "Mygopia")
	logDir = filepath.Join(userDataDir, "logs")
	return userDataDir, cacheDir, logDir, nil
}

// New creates a UI-independent Service instance.
func New(opts Options) (*Service, error) {
	if opts.UserDataDir == "" || opts.CacheDir == "" || opts.LogDir == "" {
		ud, cd, ld, err := DefaultDirs()
		if err != nil {
			return nil, err
		}
		if opts.UserDataDir == "" {
			opts.UserDataDir = ud
		}
		if opts.CacheDir == "" {
			opts.CacheDir = cd
		}
		if opts.LogDir == "" {
			opts.LogDir = ld
		}
	}

	var cfg config.Settings
	if opts.Settings != nil {
		cfg = *opts.Settings
	} else {
		var err error
		cfg, err = config.Load(opts.UserDataDir)
		if err != nil {
			cfg = config.DefaultSettings()
		}
	}
	cfg.Repositories = config.DiscoverProfiles(cfg.Repositories, cfg.EffectiveConfigDir())
	if cfg.ActiveRepoID == "" && len(cfg.Repositories) > 0 {
		cfg.ActiveRepoID = cfg.Repositories[0].ID
	}

	kopiaBin, _ := config.ResolveKopiaBinary(cfg.KopiaBinary)
	rcloneBin, _ := config.ResolveRcloneBinary(cfg.RcloneBinary)
	histDir := filepath.Join(opts.UserDataDir, "task_history")

	svc := &Service{
		version:          opts.Version,
		userDataDir:      opts.UserDataDir,
		cacheDir:         opts.CacheDir,
		logDir:           opts.LogDir,
		settings:         cfg,
		settingsModTime:  fileModTime(filepath.Join(opts.UserDataDir, "settings.json")),
		disableServers:   opts.DisableServers,
		kopiaBin:         kopiaBin,
		rcloneBin:        rcloneBin,
		history:          kopia.NewTaskHistoryStore(histDir),
		onSettingsChange: opts.OnSettingsChange,
		onRepoActivated:  opts.OnRepoActivated,
		onStateMutated:   opts.OnStateMutated,
	}

	if opts.Indexer != nil {
		svc.indexer = opts.Indexer
	} else {
		svc.indexer = index.NewEngine(opts.CacheDir, nil)
		svc.indexer.SetMaxCacheMB(cfg.CacheMaxMB)
		svc.ownsIndexer = true
	}

	if opts.Manager != nil {
		svc.manager = opts.Manager
	} else if !opts.DisableServers {
		svc.manager = kopia.NewManager(kopiaBin, opts.LogDir, nil, nil)
		svc.manager.SetRcloneBinary(rcloneBin)
		svc.manager.SetTaskHistoryDir(histDir)
		svc.manager.SyncProfiles(cfg.Repositories)
		svc.ownsManager = true
	}

	return svc, nil
}

func fileModTime(path string) time.Time {
	if path == "" {
		return time.Time{}
	}
	if fi, err := os.Stat(path); err == nil {
		return fi.ModTime()
	}
	return time.Time{}
}

// SyncSettings updates the in-memory settings snapshot (used when GUI modifies settings directly).
func (s *Service) SyncSettings(cfg config.Settings) {
	cfg.Repositories = slices.Clone(cfg.Repositories)
	s.mu.Lock()
	s.settings = cfg
	s.settingsModTime = fileModTime(filepath.Join(s.userDataDir, "settings.json"))
	s.kopiaBin, _ = config.ResolveKopiaBinary(cfg.KopiaBinary)
	s.rcloneBin, _ = config.ResolveRcloneBinary(cfg.RcloneBinary)
	s.mu.Unlock()
}

// syncFromDiskIfChanged reloads settings.json if modified externally (e.g., GUI or CLI added a repo while
// a long-lived MCP session is running) and discovers newly created repository*.config profiles on disk.
func (s *Service) syncFromDiskIfChanged() {
	if s == nil {
		return
	}
	settingsPath := filepath.Join(s.userDataDir, "settings.json")
	diskMod := fileModTime(settingsPath)

	s.mu.Lock()
	changed := false
	if !diskMod.IsZero() && !diskMod.Equal(s.settingsModTime) {
		if loaded, err := config.Load(s.userDataDir); err == nil {
			loaded.Repositories = slices.Clone(loaded.Repositories)
			s.settings = loaded
			s.settingsModTime = diskMod
			s.kopiaBin, _ = config.ResolveKopiaBinary(loaded.KopiaBinary)
			s.rcloneBin, _ = config.ResolveRcloneBinary(loaded.RcloneBinary)
			changed = true
		}
	}

	if !s.disableServers || strings.TrimSpace(s.settings.ConfigDir) != "" {
		discovered := config.DiscoverProfiles(s.settings.Repositories, s.settings.EffectiveConfigDir())
		if !slices.Equal(discovered, s.settings.Repositories) {
			s.settings.Repositories = discovered
			if s.settings.ActiveRepoID == "" && len(discovered) > 0 {
				s.settings.ActiveRepoID = discovered[0].ID
			}
			changed = true
		}
	}
	var syncRepos []config.RepoProfile
	if changed && s.manager != nil {
		syncRepos = slices.Clone(s.settings.Repositories)
	}
	s.mu.Unlock()

	if len(syncRepos) > 0 {
		s.manager.SyncProfiles(syncRepos)
	}
}

// Close releases resources owned by this Service (no-op for GUI-borrowed Manager/Engine).
func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	if s.ownsManager && s.manager != nil {
		s.manager.Shutdown()
	}
	if s.ownsIndexer && s.indexer != nil {
		_ = s.indexer.Close()
	}
	return nil
}

// Mode identifies execution mode ("gui" when attached to the live desktop Manager, "headless" otherwise).
func (s *Service) Mode() string {
	if s != nil && !s.ownsManager && s.manager != nil {
		return "gui"
	}
	return "headless"
}

// Call executes a named RPC method against this Service, decoding rawParams JSON as needed.
func (s *Service) Call(ctx context.Context, method string, rawParams json.RawMessage) (any, error) {
	decode := func(dst any) error {
		if len(rawParams) == 0 || string(rawParams) == "null" {
			return nil
		}
		return json.Unmarshal(rawParams, dst)
	}

	switch method {
	case "ping":
		return map[string]any{"ok": true, "version": s.version}, nil
	case "status":
		var req RepoRef
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.Status(ctx, req.RepoID)
	case "repo.list":
		return s.ListRepos(ctx)
	case "repo.setActive":
		var req RepoRef
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.SetActiveRepo(ctx, req.RepoID)
	case "repo.connect":
		var req ConnectRepoRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.ConnectOrCreateRepo(ctx, req)
	case "repo.disconnect":
		var req RepoRef
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.DisconnectRepo(ctx, req.RepoID)
	case "source.list":
		var req RepoRef
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.ListSources(ctx, req.RepoID)
	case "source.add":
		var req AddSourceRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.AddSource(ctx, req)
	case "source.remove":
		var req SourceRef
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.RemoveSource(ctx, req)
	case "source.pause":
		var req SourceRef
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.SetSourcePaused(ctx, req, true)
	case "source.resume":
		var req SourceRef
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.SetSourcePaused(ctx, req, false)
	case "backup.trigger":
		var req BackupRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.TriggerBackup(ctx, req)
	case "backup.cancel":
		var req BackupRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.CancelBackup(ctx, req)
	case "snapshot.list":
		var req SnapshotListRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.ListSnapshots(ctx, req)
	case "snapshot.browse":
		var req BrowseRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.BrowseSnapshot(ctx, req)
	case "snapshot.edit":
		var req EditSnapshotRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.EditSnapshot(ctx, req)
	case "snapshot.delete":
		var req DeleteSnapshotsRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.DeleteSnapshots(ctx, req)
	case "restore.start":
		var req RestoreRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.Restore(ctx, req)
	case "policy.list":
		var req RepoRef
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.ListPolicies(ctx, req.RepoID)
	case "policy.get":
		var req PolicyTargetRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.GetPolicy(ctx, req)
	case "policy.set":
		var req SetPolicyRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.SetPolicy(ctx, req)
	case "policy.delete":
		var req PolicyTargetRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.DeletePolicy(ctx, req)
	case "search":
		var req SearchRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.Search(ctx, req)
	case "index.update":
		var req RepoRef
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.UpdateIndex(ctx, req.RepoID)
	case "diff":
		var req DiffRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.Diff(ctx, req)
	case "task.list":
		var req TaskListRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.ListTasks(ctx, req)
	case "task.logs":
		var req TaskLogsRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.GetTaskLogs(ctx, req)
	case "task.cancel":
		var req CancelTaskRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.CancelTask(ctx, req)
	case "throttle.get":
		var req RepoRef
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.GetThrottle(ctx, req.RepoID)
	case "throttle.set":
		var req ThrottleUpdateRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.SetThrottle(ctx, req)
	case "maintenance.get":
		var req RepoRef
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.GetMaintenance(ctx, req.RepoID)
	case "maintenance.set":
		var req MaintenanceUpdateRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.SetMaintenance(ctx, req)
	case "maintenance.run":
		var req RunMaintenanceRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.RunMaintenance(ctx, req)
	case "settings.get":
		return s.GetSettings(), nil
	case "settings.update":
		var req SettingsUpdateRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return s.UpdateSettings(req)
	default:
		return nil, fmt.Errorf("unknown service method %q", method)
	}
}

func (s *Service) resolveRepoProfile(repoID string) (config.RepoProfile, error) {
	s.syncFromDiskIfChanged()
	s.mu.RLock()
	defer s.mu.RUnlock()
	id := strings.TrimSpace(repoID)
	if id == "" {
		id = s.settings.ActiveRepoID
	}
	for _, r := range s.settings.Repositories {
		if r.ID == id || strings.EqualFold(r.Name, id) {
			return r, nil
		}
	}
	if len(s.settings.Repositories) > 0 && id == "" {
		return s.settings.Repositories[0], nil
	}
	return config.RepoProfile{}, fmt.Errorf("repository %q not found", id)
}

func (s *Service) ensureClient(ctx context.Context, repoID string) (config.RepoProfile, *kopia.Client, error) {
	prof, err := s.resolveRepoProfile(repoID)
	if err != nil {
		return prof, nil, err
	}
	if s.manager == nil {
		return prof, nil, errors.New("kopia server manager unavailable in offline test mode")
	}
	cli, err := s.manager.EnsureStarted(ctx, prof.ID)
	if err != nil {
		return prof, nil, err
	}
	return prof, cli, nil
}

func (s *Service) resolveSource(ctx context.Context, cli *kopia.Client, repoID, userName, host, path string) (kopia.SourceInfo, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return kopia.SourceInfo{}, errors.New("source path is required")
	}
	// Support canonical "user@host:/path" shorthand directly.
	if userName == "" && host == "" && strings.Contains(p, "@") && strings.Contains(p, ":") {
		at := strings.Index(p, "@")
		colon := strings.Index(p[at+1:], ":")
		if at > 0 && colon > 0 {
			userName = p[:at]
			host = p[at+1 : at+1+colon]
			p = p[at+1+colon+1:]
		}
	}
	if (userName == "" || host == "") && cli != nil {
		if srcs, err := cli.ListSources(ctx); err == nil && srcs != nil {
			cleanTarget := filepath.Clean(p)
			for _, item := range srcs.Sources {
				if item.Source.Path == p || filepath.Clean(item.Source.Path) == cleanTarget {
					return item.Source, nil
				}
			}
			if userName == "" {
				userName = srcs.LocalUsername
			}
			if host == "" {
				host = srcs.LocalHost
			}
		}
	}
	if (userName == "" || host == "") && s.manager != nil {
		if st, ok := s.manager.State(repoID); ok && st.Status != nil {
			if userName == "" {
				userName = st.Status.Username
			}
			if host == "" {
				host = st.Status.Hostname
			}
		}
	}
	return kopia.SourceInfo{UserName: userName, Host: host, Path: p}, nil
}

// Status returns overall status for repoID (or the active repo).
func (s *Service) Status(ctx context.Context, repoID string) (*StatusResult, error) {
	s.syncFromDiskIfChanged()
	s.mu.RLock()
	res := &StatusResult{
		Version:      s.version,
		IPCMode:      s.Mode(),
		UserDataDir:  s.userDataDir,
		KopiaBinary:  s.kopiaBin,
		RcloneBinary: s.rcloneBin,
	}
	s.mu.RUnlock()

	prof, err := s.resolveRepoProfile(repoID)
	if err != nil {
		return res, nil
	}
	res.ActiveRepoID = prof.ID
	res.ActiveRepoName = prof.Name

	if s.indexer != nil {
		s.indexer.EnsureCatalogLoaded(prof.ID)
		if stats, ok := s.indexer.Stats(prof.ID); ok {
			cp := stats
			res.IndexStats = &cp
		}
	}

	if s.manager != nil {
		if _, err := s.manager.EnsureStarted(ctx, prof.ID); err != nil {
			res.LastError = err.Error()
		}
		if st, ok := s.manager.State(prof.ID); ok {
			res.Connected = st.Connected()
			res.SourceCount = len(st.SourceList())
			res.ActiveTasks = st.ActiveTaskCount()
			if st.LastError != "" {
				res.LastError = st.LastError
			}
			if st.Status != nil {
				res.Storage = st.Status.Storage
				res.APIServerURL = st.Status.APIServerURL
				res.Description = st.Status.Description
				res.Username = st.Status.Username
				res.Hostname = st.Status.Hostname
			}
		}
	}
	return res, nil
}

// ListRepos returns all configured repositories.
func (s *Service) ListRepos(_ context.Context) ([]RepoSummary, error) {
	s.syncFromDiskIfChanged()
	s.mu.RLock()
	repos := slices.Clone(s.settings.Repositories)
	activeID := s.settings.ActiveRepoID
	s.mu.RUnlock()

	out := make([]RepoSummary, 0, len(repos))
	for _, r := range repos {
		item := RepoSummary{
			ID:          r.ID,
			Name:        r.Name,
			ConfigFile:  r.ConfigFile,
			StorageHint: r.StorageHint,
			Active:      r.ID == activeID,
		}
		if s.manager != nil {
			if st, ok := s.manager.State(r.ID); ok {
				item.Connected = st.Connected()
				item.LastError = st.LastError
				item.SourceCount = len(st.SourceList())
				item.ActiveTasks = st.ActiveTaskCount()
				if st.Status != nil {
					item.Storage = st.Status.Storage
					item.APIServerURL = st.Status.APIServerURL
					item.Description = st.Status.Description
				}
			}
		}
		out = append(out, item)
	}
	return out, nil
}

// SetActiveRepo switches the active repository and persists settings.
func (s *Service) SetActiveRepo(ctx context.Context, repoID string) (*ActionOK, error) {
	prof, err := s.resolveRepoProfile(repoID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.settings.ActiveRepoID = prof.ID
	cfgCopy := s.settings
	s.mu.Unlock()
	if err := config.Save(s.userDataDir, cfgCopy); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.settingsModTime = fileModTime(filepath.Join(s.userDataDir, "settings.json"))
	s.mu.Unlock()
	if s.onRepoActivated != nil {
		s.onRepoActivated(prof.ID)
	} else if s.manager != nil {
		_, _ = s.manager.EnsureStarted(ctx, prof.ID)
	}
	return &ActionOK{OK: true, RepoID: prof.ID, Message: "active repository switched to " + prof.Name}, nil
}

// ConnectOrCreateRepo connects to an existing repository or initializes a new one.
func (s *Service) ConnectOrCreateRepo(ctx context.Context, req ConnectRepoRequest) (*RepoSummary, error) {
	if s.manager == nil {
		return nil, errors.New("kopia server manager unavailable")
	}
	password := req.Password
	if password == "" && req.PasswordEnv != "" {
		password = os.Getenv(req.PasswordEnv)
	}
	token := req.Token
	if token == "" && req.TokenEnv != "" {
		token = os.Getenv(req.TokenEnv)
	}
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if provider == "" {
		if req.ServerURL != "" {
			provider = "server"
		} else {
			return nil, errors.New("provider is required (e.g. filesystem, s3, b2, gcs, azure, sftp, webdav, rclone, server)")
		}
	}
	if password == "" && token == "" {
		return nil, errors.New("repository password or token is required (pass password/passwordEnv or token/tokenEnv)")
	}

	s.mu.Lock()
	cfgDir := s.settings.EffectiveConfigDir()
	name := strings.TrimSpace(req.Name)
	if name == "" {
		if req.Description != "" {
			name = req.Description
		} else {
			name = provider + "-repo"
		}
	}
	cfgFile := strings.TrimSpace(req.ConfigFile)
	prof := config.NewRepoProfile(cfgDir, name)
	if cfgFile != "" {
		prof.ConfigFile = cfgFile
	}
	prof.StorageHint = provider
	if req.ServerURL != "" {
		prof.StorageHint = "server: " + req.ServerURL
	}
	exists := false
	for i, r := range s.settings.Repositories {
		if r.ID == prof.ID || r.ConfigFile == prof.ConfigFile {
			prof.ID = r.ID
			s.settings.Repositories[i] = prof
			exists = true
			break
		}
	}
	if !exists {
		s.settings.Repositories = append(s.settings.Repositories, prof)
	}
	setActive := req.SetActive == nil || *req.SetActive
	if setActive {
		s.settings.ActiveRepoID = prof.ID
	}
	cfgCopy := s.settings
	s.mu.Unlock()

	s.manager.SyncProfiles(cfgCopy.Repositories)
	cli, err := s.manager.EnsureStarted(ctx, prof.ID)
	if err != nil {
		return nil, err
	}

	clientOpts := kopia.ClientOptions{
		Description: req.Description,
		Username:    req.Username,
		Hostname:    req.Hostname,
		ReadOnly:    req.ReadOnly,
	}
	if provider == "server" {
		if strings.TrimSpace(req.ServerURL) == "" {
			return nil, errors.New("serverUrl is required for provider=server")
		}
		cReq := kopia.ConnectRepositoryRequest{
			Password: password,
			Token:    token,
			APIServer: &kopia.APIServerInfo{
				BaseURL:                             strings.TrimSpace(req.ServerURL),
				TrustedServerCertificateFingerprint: strings.TrimSpace(req.ServerCertFingerprint),
			},
			ClientOptions: clientOpts,
		}
		if err := cli.ConnectRepo(ctx, cReq); err != nil {
			return nil, err
		}
	} else {
		sc := kopia.StorageConnection{
			Type:   provider,
			Config: req.StorageConfig,
		}
		if req.Create {
			crReq := kopia.CreateRepositoryRequest{
				Storage:       sc,
				Password:      password,
				ClientOptions: clientOpts,
			}
			if err := cli.CreateRepo(ctx, crReq); err != nil {
				return nil, err
			}
		} else {
			cReq := kopia.ConnectRepositoryRequest{
				Storage:       sc,
				Password:      password,
				Token:         token,
				ClientOptions: clientOpts,
			}
			if err := cli.ConnectRepo(ctx, cReq); err != nil {
				return nil, err
			}
		}
	}

	s.manager.RefreshRepo(ctx, prof.ID, true)
	_ = config.Save(s.userDataDir, cfgCopy)
	s.mu.Lock()
	s.settingsModTime = fileModTime(filepath.Join(s.userDataDir, "settings.json"))
	s.mu.Unlock()
	if s.onSettingsChange != nil {
		s.onSettingsChange(cfgCopy)
	}
	if s.onStateMutated != nil {
		s.onStateMutated()
	}

	summary := &RepoSummary{
		ID:          prof.ID,
		Name:        prof.Name,
		ConfigFile:  prof.ConfigFile,
		StorageHint: prof.StorageHint,
		Active:      setActive,
		Connected:   true,
	}
	if st, ok := s.manager.State(prof.ID); ok && st.Status != nil {
		summary.Storage = st.Status.Storage
		summary.APIServerURL = st.Status.APIServerURL
		summary.Description = st.Status.Description
		summary.SourceCount = len(st.SourceList())
	}
	return summary, nil
}

// DisconnectRepo disconnects the Kopia repository config for repoID.
func (s *Service) DisconnectRepo(ctx context.Context, repoID string) (*ActionOK, error) {
	prof, cli, err := s.ensureClient(ctx, repoID)
	if err != nil {
		return nil, err
	}
	if err := cli.DisconnectRepo(ctx); err != nil {
		return nil, err
	}
	s.manager.RefreshRepo(ctx, prof.ID, false)
	if s.onStateMutated != nil {
		s.onStateMutated()
	}
	return &ActionOK{OK: true, RepoID: prof.ID, Message: "disconnected repository " + prof.Name}, nil
}

// ListSources returns all configured backup sources in repoID.
func (s *Service) ListSources(ctx context.Context, repoID string) ([]*kopia.SourceStatus, error) {
	_, cli, err := s.ensureClient(ctx, repoID)
	if err != nil {
		return nil, err
	}
	resp, err := cli.ListSources(ctx)
	if err != nil {
		return nil, err
	}
	if resp == nil {
		return nil, nil
	}
	return resp.Sources, nil
}

// AddSource registers a local directory as a backup source.
func (s *Service) AddSource(ctx context.Context, req AddSourceRequest) (*kopia.CreateSnapshotSourceResponse, error) {
	if strings.TrimSpace(req.Path) == "" {
		return nil, errors.New("path is required")
	}
	prof, cli, err := s.ensureClient(ctx, req.RepoID)
	if err != nil {
		return nil, err
	}
	cleanPath, err := filepath.Abs(expandUserPath(req.Path))
	if err != nil {
		cleanPath = filepath.Clean(req.Path)
	}
	resp, err := cli.CreateSource(ctx, cleanPath, req.SnapshotNow, req.Policy)
	if err != nil {
		return nil, err
	}
	s.manager.RefreshRepo(ctx, prof.ID, false)
	if s.onStateMutated != nil {
		s.onStateMutated()
	}
	return resp, nil
}

// RemoveSource removes a backup source and its policy from the repository.
func (s *Service) RemoveSource(ctx context.Context, req SourceRef) (*ActionOK, error) {
	prof, cli, err := s.ensureClient(ctx, req.RepoID)
	if err != nil {
		return nil, err
	}
	src, err := s.resolveSource(ctx, cli, prof.ID, req.UserName, req.Host, req.Path)
	if err != nil {
		return nil, err
	}
	if err := cli.DeleteSnapshots(ctx, kopia.DeleteSnapshotsRequest{
		Source:                src,
		DeleteSourceAndPolicy: true,
	}); err != nil {
		return nil, err
	}
	s.manager.RefreshRepo(ctx, prof.ID, false)
	if s.onStateMutated != nil {
		s.onStateMutated()
	}
	return &ActionOK{OK: true, RepoID: prof.ID, Message: "removed source " + src.String()}, nil
}

// SetSourcePaused pauses or resumes scheduled backups for a source.
func (s *Service) SetSourcePaused(ctx context.Context, req SourceRef, paused bool) (*ActionOK, error) {
	prof, cli, err := s.ensureClient(ctx, req.RepoID)
	if err != nil {
		return nil, err
	}
	src, err := s.resolveSource(ctx, cli, prof.ID, req.UserName, req.Host, req.Path)
	if err != nil {
		return nil, err
	}
	if paused {
		err = cli.PauseSource(ctx, &src)
	} else {
		err = cli.ResumeSource(ctx, &src)
	}
	if err != nil {
		return nil, err
	}
	s.manager.RefreshRepo(ctx, prof.ID, false)
	if s.onStateMutated != nil {
		s.onStateMutated()
	}
	verb := "resumed"
	if paused {
		verb = "paused"
	}
	return &ActionOK{OK: true, RepoID: prof.ID, Message: verb + " " + src.String()}, nil
}

// TriggerBackup triggers an immediate backup of one source (or all sources when Path is empty).
func (s *Service) TriggerBackup(ctx context.Context, req BackupRequest) (*ActionOK, error) {
	prof, cli, err := s.ensureClient(ctx, req.RepoID)
	if err != nil {
		return nil, err
	}
	var srcPtr *kopia.SourceInfo
	msg := "triggered backup for all sources"
	if strings.TrimSpace(req.Path) != "" {
		src, err := s.resolveSource(ctx, cli, prof.ID, req.UserName, req.Host, req.Path)
		if err != nil {
			return nil, err
		}
		srcPtr = &src
		msg = "triggered backup for " + src.String()
	}
	if err := cli.TriggerSnapshot(ctx, srcPtr); err != nil {
		return nil, err
	}
	s.manager.RefreshRepo(ctx, prof.ID, false)
	if s.onStateMutated != nil {
		s.onStateMutated()
	}
	return &ActionOK{OK: true, RepoID: prof.ID, Message: msg}, nil
}

// CancelBackup cancels an in-progress backup of one source (or all sources when Path is empty).
func (s *Service) CancelBackup(ctx context.Context, req BackupRequest) (*ActionOK, error) {
	prof, cli, err := s.ensureClient(ctx, req.RepoID)
	if err != nil {
		return nil, err
	}
	var srcPtr *kopia.SourceInfo
	if strings.TrimSpace(req.Path) != "" {
		src, err := s.resolveSource(ctx, cli, prof.ID, req.UserName, req.Host, req.Path)
		if err != nil {
			return nil, err
		}
		srcPtr = &src
	}
	if err := cli.CancelSnapshot(ctx, srcPtr); err != nil {
		return nil, err
	}
	s.manager.RefreshRepo(ctx, prof.ID, false)
	return &ActionOK{OK: true, RepoID: prof.ID, Message: "backup cancellation requested"}, nil
}

// ListSnapshots lists snapshots for a source (newest first).
func (s *Service) ListSnapshots(ctx context.Context, req SnapshotListRequest) ([]*kopia.Snapshot, error) {
	prof, cli, err := s.ensureClient(ctx, req.RepoID)
	if err != nil {
		return nil, err
	}
	path := strings.TrimSpace(req.Path)
	if path == "" {
		if srcs, err := cli.ListSources(ctx); err == nil && srcs != nil && len(srcs.Sources) > 0 {
			path = srcs.Sources[0].Source.Path
			req.UserName = srcs.Sources[0].Source.UserName
			req.Host = srcs.Sources[0].Source.Host
		}
	}
	src, err := s.resolveSource(ctx, cli, prof.ID, req.UserName, req.Host, path)
	if err != nil {
		return nil, err
	}
	resp, err := cli.ListSnapshots(ctx, src, req.IncludeIdentical)
	if err != nil {
		return nil, err
	}
	if resp == nil {
		return nil, nil
	}
	snaps := resp.Snapshots
	slices.SortFunc(snaps, func(a, b *kopia.Snapshot) int {
		if a == nil || b == nil {
			return 0
		}
		return b.StartTime.Time.Compare(a.StartTime.Time)
	})
	if req.Limit > 0 && len(snaps) > req.Limit {
		snaps = snaps[:req.Limit]
	}
	return snaps, nil
}

// BrowseSnapshot lists directory entries for a snapshot root or directory ObjectID (with optional relative subpath).
func (s *Service) BrowseSnapshot(ctx context.Context, req BrowseRequest) ([]*kopia.DirEntry, error) {
	oid := strings.TrimSpace(req.ObjectID)
	if oid == "" {
		return nil, errors.New("objectId is required")
	}
	prof, cli, err := s.ensureClient(ctx, req.RepoID)
	if err != nil {
		return nil, err
	}
	loadDir := func(id string) ([]*kopia.DirEntry, error) {
		if s.indexer != nil {
			if cached, ok := s.indexer.LookupDirectory(prof.ID, id); ok {
				return index.ToKopiaDirEntries(cached), nil
			}
		}
		m, err := cli.GetDirectory(ctx, id)
		if err != nil {
			return nil, err
		}
		if m == nil {
			return nil, nil
		}
		return m.Entries, nil
	}
	entries, err := loadDir(oid)
	if err != nil {
		return nil, err
	}
	sub := strings.Trim(strings.ReplaceAll(strings.TrimSpace(req.Subpath), "\\", "/"), "/")
	if sub == "" {
		return entries, nil
	}
	for _, seg := range strings.Split(sub, "/") {
		if seg == "" || seg == "." {
			continue
		}
		var nextOID string
		for _, e := range entries {
			if e != nil && e.Name == seg && e.IsDir() {
				nextOID = e.ObjectID
				break
			}
		}
		if nextOID == "" {
			return nil, fmt.Errorf("directory %q not found under %s", seg, oid)
		}
		oid = nextOID
		entries, err = loadDir(oid)
		if err != nil {
			return nil, err
		}
	}
	return entries, nil
}

// EditSnapshot updates description or pins on one or more snapshots.
func (s *Service) EditSnapshot(ctx context.Context, req EditSnapshotRequest) (*ActionOK, error) {
	if len(req.SnapshotIDs) == 0 {
		return nil, errors.New("snapshotIds is required")
	}
	prof, cli, err := s.ensureClient(ctx, req.RepoID)
	if err != nil {
		return nil, err
	}
	if err := cli.EditSnapshots(ctx, kopia.EditSnapshotsRequest{
		Snapshots:      req.SnapshotIDs,
		NewDescription: req.Description,
		AddPins:        req.AddPins,
		RemovePins:     req.RemovePins,
	}); err != nil {
		return nil, err
	}
	if s.onStateMutated != nil {
		s.onStateMutated()
	}
	return &ActionOK{OK: true, RepoID: prof.ID, Message: fmt.Sprintf("updated %d snapshot(s)", len(req.SnapshotIDs))}, nil
}

// DeleteSnapshots deletes specific snapshots or an entire backup source.
func (s *Service) DeleteSnapshots(ctx context.Context, req DeleteSnapshotsRequest) (*ActionOK, error) {
	prof, cli, err := s.ensureClient(ctx, req.RepoID)
	if err != nil {
		return nil, err
	}
	src, err := s.resolveSource(ctx, cli, prof.ID, req.UserName, req.Host, req.Path)
	if err != nil {
		return nil, err
	}
	if len(req.SnapshotManifestIDs) == 0 && !req.DeleteSourceAndPolicy {
		return nil, errors.New("snapshotManifestIds or deleteSourceAndPolicy=true is required")
	}
	if err := cli.DeleteSnapshots(ctx, kopia.DeleteSnapshotsRequest{
		Source:                src,
		SnapshotManifestIDs:   req.SnapshotManifestIDs,
		DeleteSourceAndPolicy: req.DeleteSourceAndPolicy,
	}); err != nil {
		return nil, err
	}
	s.manager.RefreshRepo(ctx, prof.ID, false)
	if s.onStateMutated != nil {
		s.onStateMutated()
	}
	return &ActionOK{OK: true, RepoID: prof.ID, Message: "snapshot deletion completed"}, nil
}

// Restore restores an object/directory to a local path or archive (with optional dry-run preview).
func (s *Service) Restore(ctx context.Context, req RestoreRequest) (*RestoreResult, error) {
	oid := strings.TrimSpace(req.ObjectID)
	target := strings.TrimSpace(req.TargetPath)
	if oid == "" || target == "" {
		return nil, errors.New("objectId and targetPath are required")
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "folder"
	}
	if mode != "folder" && mode != "zip" && mode != "tar" {
		return nil, fmt.Errorf("invalid restore mode %q (want folder, zip, or tar)", mode)
	}
	absTarget, err := filepath.Abs(expandUserPath(target))
	if err == nil {
		target = absTarget
	}

	prof, err := s.resolveRepoProfile(req.RepoID)
	if err != nil {
		return nil, err
	}
	if req.DryRun {
		return &RestoreResult{
			DryRun:     true,
			RepoID:     prof.ID,
			ObjectID:   oid,
			TargetPath: target,
			Mode:       mode,
			Message:    fmt.Sprintf("dry-run: would restore object %s into %s (%s)", oid, target, mode),
		}, nil
	}

	_, cli, err := s.ensureClient(ctx, prof.ID)
	if err != nil {
		return nil, err
	}
	boolOr := func(p *bool, def bool) bool {
		if p == nil {
			return def
		}
		return *p
	}
	kReq := kopia.RestoreRequest{
		Root: oid,
		Options: kopia.RestoreOptions{
			Incremental:            boolOr(req.Incremental, true),
			IgnoreErrors:           false,
			RestoreDirEntryAtDepth: 1000,
			MinSizeForPlaceholder:  0,
		},
	}
	switch mode {
	case "zip":
		kReq.ZipFile = target
	case "tar":
		kReq.TarFile = target
	default:
		kReq.Filesystem = &kopia.FilesystemOutput{
			TargetPath:             target,
			OverwriteFiles:         boolOr(req.OverwriteFiles, true),
			OverwriteDirectories:   boolOr(req.OverwriteDirs, true),
			OverwriteSymlinks:      true,
			IgnorePermissionErrors: boolOr(req.IgnorePermErrors, true),
			SkipOwners:             boolOr(req.SkipOwners, true),
		}
	}
	task, err := cli.StartRestore(ctx, kReq)
	if err != nil {
		return nil, err
	}
	s.manager.RefreshRepo(ctx, prof.ID, false)
	return &RestoreResult{
		DryRun:     false,
		RepoID:     prof.ID,
		ObjectID:   oid,
		TargetPath: target,
		Mode:       mode,
		Task:       task,
		Message:    "restore started",
	}, nil
}

// ListPolicies lists all configured policies in repoID.
func (s *Service) ListPolicies(ctx context.Context, repoID string) ([]*kopia.PolicyListEntry, error) {
	_, cli, err := s.ensureClient(ctx, repoID)
	if err != nil {
		return nil, err
	}
	return cli.ListPolicies(ctx)
}

func (s *Service) resolvePolicyTarget(ctx context.Context, cli *kopia.Client, repoID, target, userName, host, path string) (kopia.SourceInfo, error) {
	t := strings.TrimSpace(target)
	if t == "" && path == "" && userName == "" && host == "" {
		return kopia.SourceInfo{}, nil // global policy
	}
	if strings.EqualFold(t, "global") || t == "(global)" {
		return kopia.SourceInfo{}, nil
	}
	if path == "" && t != "" {
		path = t
	}
	return s.resolveSource(ctx, cli, repoID, userName, host, path)
}

// GetPolicy retrieves the policy for global or a specific source target.
func (s *Service) GetPolicy(ctx context.Context, req PolicyTargetRequest) (*kopia.Policy, error) {
	prof, cli, err := s.ensureClient(ctx, req.RepoID)
	if err != nil {
		return nil, err
	}
	target, err := s.resolvePolicyTarget(ctx, cli, prof.ID, req.Target, req.UserName, req.Host, req.Path)
	if err != nil {
		return nil, err
	}
	return cli.GetPolicy(ctx, target)
}

// SetPolicy saves a Kopia policy on a target.
func (s *Service) SetPolicy(ctx context.Context, req SetPolicyRequest) (*ActionOK, error) {
	if req.Policy == nil {
		return nil, errors.New("policy object is required")
	}
	prof, cli, err := s.ensureClient(ctx, req.RepoID)
	if err != nil {
		return nil, err
	}
	target, err := s.resolvePolicyTarget(ctx, cli, prof.ID, req.Target, req.UserName, req.Host, req.Path)
	if err != nil {
		return nil, err
	}
	if err := cli.SetPolicy(ctx, target, req.Policy); err != nil {
		return nil, err
	}
	s.manager.RefreshRepo(ctx, prof.ID, false)
	if s.onStateMutated != nil {
		s.onStateMutated()
	}
	label := "(global)"
	if target.String() != "" {
		label = target.String()
	}
	return &ActionOK{OK: true, RepoID: prof.ID, Message: "saved policy for " + label}, nil
}

// DeletePolicy deletes a custom target policy (falling back to inherited policy).
func (s *Service) DeletePolicy(ctx context.Context, req PolicyTargetRequest) (*ActionOK, error) {
	prof, cli, err := s.ensureClient(ctx, req.RepoID)
	if err != nil {
		return nil, err
	}
	target, err := s.resolvePolicyTarget(ctx, cli, prof.ID, req.Target, req.UserName, req.Host, req.Path)
	if err != nil {
		return nil, err
	}
	if err := cli.DeletePolicy(ctx, target); err != nil {
		return nil, err
	}
	s.manager.RefreshRepo(ctx, prof.ID, false)
	if s.onStateMutated != nil {
		s.onStateMutated()
	}
	return &ActionOK{OK: true, RepoID: prof.ID, Message: "deleted policy"}, nil
}

// Search queries the local bbolt file/version catalog.
func (s *Service) Search(_ context.Context, req SearchRequest) (index.Result, error) {
	if s.indexer == nil {
		return index.Result{}, errors.New("search index unavailable")
	}
	repoScope := ""
	if !req.AllRepos {
		prof, err := s.resolveRepoProfile(req.RepoID)
		if err == nil {
			repoScope = prof.ID
			s.indexer.EnsureCatalogLoaded(prof.ID)
		}
	} else {
		s.mu.RLock()
		repos := slices.Clone(s.settings.Repositories)
		s.mu.RUnlock()
		for _, r := range repos {
			s.indexer.EnsureCatalogLoaded(r.ID)
		}
	}

	kind := index.KindBoth
	switch strings.ToLower(strings.TrimSpace(req.Kind)) {
	case "file", "files":
		kind = index.KindFiles
	case "folder", "folders", "dir", "dirs":
		kind = index.KindFolders
	}
	status := index.StatusAll
	switch strings.ToLower(strings.TrimSpace(req.Status)) {
	case "on_disk", "ondisk", "present":
		status = index.StatusOnDiskOnly
	case "deleted", "deleted_only":
		status = index.StatusDeletedOnly
	}
	sortBy := index.SortSize
	switch strings.ToLower(strings.TrimSpace(req.SortBy)) {
	case "path":
		sortBy = index.SortPath
	case "versions":
		sortBy = index.SortVersions
	case "last_seen", "last":
		sortBy = index.SortLastSeen
	case "first_seen", "first":
		sortBy = index.SortFirstSeen
	case "source":
		sortBy = index.SortSource
	}
	sortDesc := true
	if req.SortDesc != nil {
		sortDesc = *req.SortDesc
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 50
	}
	minVer := 0
	if req.MultiVersion {
		minVer = 2
	}
	return s.indexer.Search(index.Query{
		Text:         req.Query,
		RepoID:       repoScope,
		SourceFilter: req.Source,
		PathPrefix:   req.PathPrefix,
		Kind:         kind,
		Status:       status,
		MinSize:      req.MinSize,
		MaxSize:      req.MaxSize,
		MinVersions:  minVer,
		IncludeExts:  req.IncludeExts,
		ExcludeExts:  req.ExcludeExts,
		SortBy:       sortBy,
		SortDesc:     sortDesc,
		Offset:       req.Offset,
		Limit:        limit,
	}), nil
}

// UpdateIndex refreshes the local bbolt search catalog for repoID.
func (s *Service) UpdateIndex(ctx context.Context, repoID string) (*index.RepoIndexStats, error) {
	prof, cli, err := s.ensureClient(ctx, repoID)
	if err != nil {
		return nil, err
	}
	if err := s.indexer.IndexRepo(ctx, prof.ID, prof.Name, cli); err != nil {
		return nil, err
	}
	stats, _ := s.indexer.Stats(prof.ID)
	if s.onStateMutated != nil {
		s.onStateMutated()
	}
	return &stats, nil
}

// Diff compares two snapshots or compares a snapshot against the live local directory.
func (s *Service) Diff(ctx context.Context, req DiffRequest) (*DiffResult, error) {
	prof, cli, err := s.ensureClient(ctx, req.RepoID)
	if err != nil {
		return nil, err
	}
	path := strings.TrimSpace(req.Path)
	if path == "" {
		if srcs, err := cli.ListSources(ctx); err == nil && srcs != nil && len(srcs.Sources) > 0 {
			path = srcs.Sources[0].Source.Path
			req.UserName = srcs.Sources[0].Source.UserName
			req.Host = srcs.Sources[0].Source.Host
		}
	}
	src, err := s.resolveSource(ctx, cli, prof.ID, req.UserName, req.Host, path)
	if err != nil {
		return nil, err
	}
	snaps, err := s.ListSnapshots(ctx, SnapshotListRequest{
		RepoID:           prof.ID,
		UserName:         src.UserName,
		Host:             src.Host,
		Path:             src.Path,
		IncludeIdentical: true,
	})
	if err != nil {
		return nil, err
	}
	if len(snaps) == 0 {
		return nil, errors.New("no snapshots found for source")
	}

	targetID := strings.TrimSpace(req.TargetSnapshotID)
	baseID := strings.TrimSpace(req.BaseSnapshotID)
	if targetID == "" {
		targetID = snaps[0].ID
	}
	if baseID == "" {
		if targetID == TargetLocalDir {
			baseID = snaps[0].ID
		} else if len(snaps) >= 2 {
			baseID = snaps[1].ID
		} else {
			return nil, errors.New("need at least 2 snapshots (or targetSnapshotId=__LOCAL_DIR__) to compare")
		}
	}

	findSnap := func(id string) *kopia.Snapshot {
		for _, sn := range snaps {
			if sn != nil && sn.ID == id {
				return sn
			}
		}
		return nil
	}
	baseSnap := findSnap(baseID)
	if baseSnap == nil {
		return nil, fmt.Errorf("base snapshot %q not found", baseID)
	}

	var summary index.DiffSummary
	if targetID == TargetLocalDir {
		opts := index.LocalDiffOptions{
			LocalPath:              filepath.Clean(src.Path),
			DotIgnoreFiles:         []string{".kopiaignore"},
			IgnoreCacheDirectories: true,
		}
		summary, err = s.indexer.CompareRootWithLocalDir(ctx, prof.ID, cli, baseSnap.RootID, opts)
	} else {
		targetSnap := findSnap(targetID)
		if targetSnap == nil {
			return nil, fmt.Errorf("target snapshot %q not found", targetID)
		}
		summary, err = s.indexer.CompareRoots(ctx, prof.ID, cli, baseSnap.RootID, targetSnap.RootID)
	}
	if err != nil {
		return nil, err
	}

	total := len(summary.Entries)
	truncated := false
	limit := req.Limit
	if limit <= 0 {
		limit = 200
	}
	if len(summary.Entries) > limit {
		summary.Entries = summary.Entries[:limit]
		truncated = true
	}
	return &DiffResult{
		RepoID:           prof.ID,
		Source:           src.String(),
		BaseSnapshotID:   baseID,
		TargetSnapshotID: targetID,
		TotalEntries:     total,
		Truncated:        truncated,
		Summary:          summary,
	}, nil
}

// ListTasks returns live + persisted historical tasks for repoID.
func (s *Service) ListTasks(ctx context.Context, req TaskListRequest) ([]kopia.TaskInfo, error) {
	prof, err := s.resolveRepoProfile(req.RepoID)
	if err != nil {
		return nil, err
	}
	var live []kopia.TaskInfo
	if s.manager != nil {
		if st, ok := s.manager.State(prof.ID); ok {
			live = st.Tasks
		}
		if cli, err := s.manager.EnsureStarted(ctx, prof.ID); err == nil {
			if fetched, err := cli.ListTasks(ctx); err == nil {
				live = fetched
			}
		}
	}
	merged := s.history.MergeWithLive(prof.ID, live)
	if filter := strings.ToUpper(strings.TrimSpace(req.Status)); filter != "" {
		filtered := merged[:0]
		for _, t := range merged {
			if strings.EqualFold(t.Status, filter) {
				filtered = append(filtered, t)
			}
		}
		merged = filtered
	}
	if req.Limit > 0 && len(merged) > req.Limit {
		merged = merged[:req.Limit]
	}
	return merged, nil
}

// GetTaskLogs returns logs for a live or persisted historical task.
func (s *Service) GetTaskLogs(ctx context.Context, req TaskLogsRequest) ([]kopia.TaskLogEntry, error) {
	if strings.TrimSpace(req.TaskID) == "" {
		return nil, errors.New("taskId is required")
	}
	prof, err := s.resolveRepoProfile(req.RepoID)
	if err != nil {
		return nil, err
	}
	if s.manager != nil {
		if logs, err := s.manager.TaskLogs(ctx, prof.ID, req.TaskID); err == nil && len(logs) > 0 {
			return logs, nil
		}
	}
	if logs, ok := s.history.Logs(prof.ID, req.TaskID); ok {
		return logs, nil
	}
	return nil, nil
}

// CancelTask cancels an active Kopia task.
func (s *Service) CancelTask(ctx context.Context, req CancelTaskRequest) (*ActionOK, error) {
	if strings.TrimSpace(req.TaskID) == "" {
		return nil, errors.New("taskId is required")
	}
	prof, cli, err := s.ensureClient(ctx, req.RepoID)
	if err != nil {
		return nil, err
	}
	if err := cli.CancelTask(ctx, req.TaskID); err != nil {
		return nil, err
	}
	s.manager.RefreshRepo(ctx, prof.ID, false)
	return &ActionOK{OK: true, RepoID: prof.ID, Message: "task cancellation requested"}, nil
}

// GetThrottle retrieves repository bandwidth & IOPS throttle limits.
func (s *Service) GetThrottle(ctx context.Context, repoID string) (*kopia.ThrottleLimits, error) {
	_, cli, err := s.ensureClient(ctx, repoID)
	if err != nil {
		return nil, err
	}
	return cli.GetThrottle(ctx)
}

// SetThrottle updates repository bandwidth & IOPS throttle limits.
func (s *Service) SetThrottle(ctx context.Context, req ThrottleUpdateRequest) (*ActionOK, error) {
	prof, cli, err := s.ensureClient(ctx, req.RepoID)
	if err != nil {
		return nil, err
	}
	if err := cli.SetThrottle(ctx, req.Limits); err != nil {
		return nil, err
	}
	s.manager.RefreshRepo(ctx, prof.ID, true)
	return &ActionOK{OK: true, RepoID: prof.ID, Message: "throttle limits updated"}, nil
}

// GetMaintenance retrieves maintenance configuration and schedule.
func (s *Service) GetMaintenance(ctx context.Context, repoID string) (*kopia.MaintenanceInfo, error) {
	prof, err := s.resolveRepoProfile(repoID)
	if err != nil {
		return nil, err
	}
	if s.manager == nil {
		return nil, errors.New("kopia manager unavailable")
	}
	cliHelper, ok := s.manager.CLIFor(prof.ID)
	if !ok {
		return nil, fmt.Errorf("CLI helper unavailable for %s", prof.ID)
	}
	return cliHelper.GetMaintenanceInfo(ctx)
}

// SetMaintenance updates Quick/Full maintenance intervals.
func (s *Service) SetMaintenance(ctx context.Context, req MaintenanceUpdateRequest) (*ActionOK, error) {
	prof, err := s.resolveRepoProfile(req.RepoID)
	if err != nil {
		return nil, err
	}
	if s.manager == nil {
		return nil, errors.New("kopia manager unavailable")
	}
	cliHelper, ok := s.manager.CLIFor(prof.ID)
	if !ok {
		return nil, fmt.Errorf("CLI helper unavailable for %s", prof.ID)
	}
	cur, _ := cliHelper.GetMaintenanceInfo(ctx)
	owner := strings.TrimSpace(req.Owner)
	enQuick := true
	quickDur := time.Hour
	enFull := true
	fullDur := 24 * time.Hour
	if cur != nil {
		if owner == "" {
			owner = cur.Owner
		}
		enQuick = cur.QuickCycle.Enabled
		if cur.QuickCycle.Interval > 0 {
			quickDur = time.Duration(cur.QuickCycle.Interval)
		}
		enFull = cur.FullCycle.Enabled
		if cur.FullCycle.Interval > 0 {
			fullDur = time.Duration(cur.FullCycle.Interval)
		}
	}
	if req.EnableQuick != nil {
		enQuick = *req.EnableQuick
	}
	if req.QuickHours > 0 {
		quickDur = time.Duration(req.QuickHours * float64(time.Hour))
	}
	if req.EnableFull != nil {
		enFull = *req.EnableFull
	}
	if req.FullHours > 0 {
		fullDur = time.Duration(req.FullHours * float64(time.Hour))
	}
	if err := cliHelper.SetMaintenance(ctx, owner, enQuick, quickDur, enFull, fullDur); err != nil {
		return nil, err
	}
	go s.manager.RefreshMaintenanceAndStats(context.Background(), prof.ID)
	return &ActionOK{OK: true, RepoID: prof.ID, Message: "maintenance schedule updated"}, nil
}

// RunMaintenance executes immediate Quick or Full repository maintenance.
func (s *Service) RunMaintenance(ctx context.Context, req RunMaintenanceRequest) (*RunMaintenanceResult, error) {
	prof, err := s.resolveRepoProfile(req.RepoID)
	if err != nil {
		return nil, err
	}
	if s.manager == nil {
		return nil, errors.New("kopia manager unavailable")
	}
	cliHelper, ok := s.manager.CLIFor(prof.ID)
	if !ok {
		return nil, fmt.Errorf("CLI helper unavailable for %s", prof.ID)
	}
	out, err := cliHelper.RunMaintenance(ctx, req.Full)
	if err != nil {
		return nil, err
	}
	go s.manager.RefreshMaintenanceAndStats(context.Background(), prof.ID)
	return &RunMaintenanceResult{RepoID: prof.ID, Full: req.Full, Output: strings.TrimSpace(out)}, nil
}

// GetSettings returns persisted application preferences and binary detection info.
func (s *Service) GetSettings() *SettingsResult {
	s.syncFromDiskIfChanged()
	s.mu.RLock()
	defer s.mu.RUnlock()
	return &SettingsResult{
		Settings:       s.settings,
		DetectedKopia:  s.kopiaBin,
		DetectedRclone: s.rcloneBin,
		UserDataDir:    s.userDataDir,
		CacheDir:       s.cacheDir,
	}
}

// UpdateSettings updates and persists one or more Mygopia settings.
func (s *Service) UpdateSettings(req SettingsUpdateRequest) (*SettingsResult, error) {
	s.mu.Lock()
	cfg := s.settings
	if req.Theme != nil {
		cfg.Theme = strings.TrimSpace(*req.Theme)
	}
	if req.AccentColor != nil {
		cfg.AccentColor = strings.TrimSpace(*req.AccentColor)
	}
	if req.Language != nil {
		cfg.Language = strings.TrimSpace(*req.Language)
	}
	if req.UIScale != nil {
		cfg.UIScale = strings.TrimSpace(*req.UIScale)
	}
	if req.OpenAtLogin != nil {
		cfg.OpenAtLogin = *req.OpenAtLogin
	}
	if req.ShowInMenuBar != nil {
		cfg.ShowInMenuBar = *req.ShowInMenuBar
	}
	if req.CloseToTray != nil {
		cfg.CloseToTray = *req.CloseToTray
	}
	if req.Notify != nil {
		cfg.Notify = *req.Notify
	}
	if req.AutoIndex != nil {
		cfg.AutoIndex = *req.AutoIndex
	}
	if req.CacheMaxMB != nil && *req.CacheMaxMB >= config.MinCacheMaxMB && *req.CacheMaxMB <= config.MaxCacheMaxMB {
		cfg.CacheMaxMB = *req.CacheMaxMB
	}
	if req.KopiaBinary != nil {
		cfg.KopiaBinary = strings.TrimSpace(*req.KopiaBinary)
	}
	if req.RcloneBinary != nil {
		cfg.RcloneBinary = strings.TrimSpace(*req.RcloneBinary)
	}
	if req.ConfigDir != nil {
		cfg.ConfigDir = strings.TrimSpace(*req.ConfigDir)
	}
	if req.ActiveRepoID != nil {
		cfg.ActiveRepoID = strings.TrimSpace(*req.ActiveRepoID)
	}
	if req.DismissFDAPrompt != nil {
		cfg.DismissFDAPrompt = *req.DismissFDAPrompt
	}
	s.settings = cfg
	s.kopiaBin, _ = config.ResolveKopiaBinary(cfg.KopiaBinary)
	s.rcloneBin, _ = config.ResolveRcloneBinary(cfg.RcloneBinary)
	if s.indexer != nil {
		s.indexer.SetMaxCacheMB(cfg.CacheMaxMB)
	}
	if s.manager != nil {
		s.manager.SetKopiaBinary(s.kopiaBin)
		s.manager.SetRcloneBinary(s.rcloneBin)
	}
	s.mu.Unlock()

	if err := config.Save(s.userDataDir, cfg); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.settingsModTime = fileModTime(filepath.Join(s.userDataDir, "settings.json"))
	s.mu.Unlock()
	if s.onSettingsChange != nil {
		s.onSettingsChange(cfg)
	}
	return s.GetSettings(), nil
}

func expandUserPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "~" || strings.HasPrefix(s, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if s == "~" {
				return home
			}
			return filepath.Join(home, s[2:])
		}
	}
	return s
}

func sanitizeSlug(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 && b.String()[b.Len()-1] != '-' {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return fmt.Sprintf("%d", time.Now().Unix())
	}
	return out
}
