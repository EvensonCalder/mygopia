// @scope.file kopia.manager
// @hash sha256:c66ee1f41b67a67c
// @implements spec.kopia_engine sha256:44f993b3db7e5386
// @ref default config.store sha256:add1bd0d0a6c1212
// @ref default kopia.cli sha256:f11fd6c9a799ad7e
// @ref default kopia.client sha256:c1253141ff6ec455
// @ref default kopia.server sha256:34a91cc7439819ec
// @ref default kopia.task_history sha256:ef3b7dfb49128887
// @ref default kopia.types sha256:06dd81559d688041
// Multi-repository Kopia server lifecycle coordinator and background state poller.

package kopia

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mygopia/internal/config"
)

// RepoSnapshotState is an immutable, UI-friendly snapshot of a repository's runtime state.
type RepoSnapshotState struct {
	Profile       config.RepoProfile
	ServerRunning bool
	ServerAddress string
	Starting      bool
	LastError     string
	LastUpdated   time.Time

	Status               *StatusResponse
	Algorithms           *SupportedAlgorithmsResponse
	Sources              *SourcesResponse
	Policies             []*PolicyListEntry
	Tasks                []TaskInfo
	Mounts               []*MountedSnapshot
	Throttle             *ThrottleLimits
	NotificationProfiles []NotificationProfile
	Maintenance          *MaintenanceInfo
	ContentStats         *ContentStats
	ServerLogs           []string
}

func (st RepoSnapshotState) Connected() bool {
	return st.Status != nil && st.Status.Connected
}

func isInternalLifecycleTask(t TaskInfo) bool {
	if !strings.EqualFold(t.Kind, "Repository") {
		return false
	}
	desc := strings.TrimSpace(t.Description)
	return strings.EqualFold(desc, "Open") ||
		strings.EqualFold(desc, "Connect") ||
		strings.EqualFold(desc, "Disconnect")
}

func (st RepoSnapshotState) ActiveTaskCount() int {
	n := 0
	for _, t := range st.Tasks {
		if t.IsRunning() && !isInternalLifecycleTask(t) {
			n++
		}
	}
	for _, src := range st.SourceList() {
		if src.Status == "UPLOADING" || src.Status == "PENDING" {
			n++
		}
	}
	return n
}

func (st RepoSnapshotState) SourceList() []*SourceStatus {
	if st.Sources == nil {
		return nil
	}
	return st.Sources.Sources
}

type managedRepo struct {
	profile config.RepoProfile
	runner  *ServerRunner
	cli     CLIHelper

	refreshMu       sync.Mutex
	refreshInFlight atomic.Bool

	mu               sync.RWMutex
	state            RepoSnapshotState
	autoRestartCount int
}

func (mr *managedRepo) runnerRef() *ServerRunner {
	mr.mu.RLock()
	defer mr.mu.RUnlock()
	return mr.runner
}

// Manager orchestrates local kopia servers and background state refreshes across one or more repositories.
type Manager struct {
	mu        sync.RWMutex
	kopiaBin  string
	rcloneBin string
	logDir    string
	history   *TaskHistoryStore
	repos     map[string]*managedRepo
	order     []string
	onChange  func()
	onNotify  func(repoName string, payload DesktopNotificationPayload)

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewManager creates a multi-repository Kopia manager.
func NewManager(kopiaBin, logDir string, onChange func(), onNotify func(string, DesktopNotificationPayload)) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		kopiaBin: kopiaBin,
		logDir:   logDir,
		repos:    make(map[string]*managedRepo),
		onChange: onChange,
		onNotify: onNotify,
		ctx:      ctx,
		cancel:   cancel,
	}
	m.wg.Add(1)
	go m.pollLoop()
	return m
}

// SetKopiaBinary updates the kopia binary path for future server starts.
func (m *Manager) SetKopiaBinary(bin string) {
	m.mu.Lock()
	m.kopiaBin = bin
	for _, mr := range m.repos {
		mr.mu.Lock()
		mr.cli.KopiaBin = bin
		r := mr.runner
		mr.mu.Unlock()
		r.SetKopiaBinary(bin)
	}
	m.mu.Unlock()
}

// SetRcloneBinary updates the optional rclone binary path for future server/CLI starts.
func (m *Manager) SetRcloneBinary(bin string) {
	m.mu.Lock()
	m.rcloneBin = bin
	for _, mr := range m.repos {
		mr.mu.Lock()
		mr.cli.RcloneBin = bin
		r := mr.runner
		mr.mu.Unlock()
		r.SetRcloneBinary(bin)
	}
	m.mu.Unlock()
}

// SetTaskHistoryDir enables persistent disk-backed task & log history across restarts.
func (m *Manager) SetTaskHistoryDir(dir string) {
	store := NewTaskHistoryStore(dir)
	m.mu.Lock()
	m.history = store
	for id, mr := range m.repos {
		mr.mu.Lock()
		mr.state.Tasks = store.MergeWithLive(id, mr.state.Tasks)
		mr.mu.Unlock()
	}
	m.mu.Unlock()
	m.notifyChange()
}

// TaskLogs returns log entries for taskID in repoID from the running server if available,
// seamlessly falling back to persisted disk history when offline or after restarts.
func (m *Manager) TaskLogs(ctx context.Context, repoID, taskID string) ([]TaskLogEntry, error) {
	if repoID == "" || taskID == "" {
		return nil, nil
	}
	m.mu.RLock()
	hist := m.history
	m.mu.RUnlock()

	if mr := m.getManaged(repoID); mr != nil {
		runner := mr.runnerRef()
		if cli := runner.Client(); cli != nil && runner.Running() {
			if logs, err := cli.GetTaskLogs(ctx, taskID); err == nil && len(logs) > 0 {
				if hist != nil {
					mr.mu.RLock()
					var match *TaskInfo
					for i := range mr.state.Tasks {
						if mr.state.Tasks[i].ID == taskID {
							cp := mr.state.Tasks[i]
							match = &cp
							break
						}
					}
					mr.mu.RUnlock()
					if match != nil && ShouldPersistTask(*match) {
						_ = hist.Upsert(repoID, *match, logs)
					}
				}
				return logs, nil
			}
		}
	}
	if hist != nil {
		if logs, ok := hist.Logs(repoID, taskID); ok {
			return logs, nil
		}
	}
	return nil, nil
}

// SyncProfiles registers/updates the set of repository profiles managed by the app.
func (m *Manager) SyncProfiles(profiles []config.RepoProfile) {
	m.mu.Lock()
	newOrder := make([]string, 0, len(profiles))
	keep := make(map[string]bool, len(profiles))
	var toStop []*ServerRunner

	newRunnerFor := func(mr *managedRepo, cfgFile string) *ServerRunner {
		r := NewServerRunner(m.kopiaBin, cfgFile, m.logDir, func(n DesktopNotificationPayload) {
			if m.onNotify != nil {
				mr.mu.RLock()
				repoName := mr.profile.Name
				mr.mu.RUnlock()
				m.onNotify(repoName, n)
			}
		})
		r.SetRcloneBinary(m.rcloneBin)
		r.SetOnExit(func(waitErr error, summary string) {
			m.handleRunnerExit(mr, waitErr, summary)
		})
		return r
	}

	for _, p := range profiles {
		keep[p.ID] = true
		newOrder = append(newOrder, p.ID)
		if existing, ok := m.repos[p.ID]; ok {
			var nextRunner *ServerRunner
			existing.mu.RLock()
			cfgChanged := existing.profile.ConfigFile != p.ConfigFile
			existing.mu.RUnlock()
			if cfgChanged {
				nextRunner = newRunnerFor(existing, p.ConfigFile)
			}
			existing.mu.Lock()
			existing.profile = p
			existing.state.Profile = p
			existing.cli.ConfigFile = p.ConfigFile
			if nextRunner != nil {
				toStop = append(toStop, existing.runner)
				existing.runner = nextRunner
			}
			existing.mu.Unlock()
			continue
		}
		var initTasks []TaskInfo
		if m.history != nil {
			initTasks = m.history.MergeWithLive(p.ID, nil)
		}
		mr := &managedRepo{
			profile: p,
			cli:     CLIHelper{KopiaBin: m.kopiaBin, RcloneBin: m.rcloneBin, ConfigFile: p.ConfigFile},
			state: RepoSnapshotState{
				Profile: p,
				Tasks:   initTasks,
			},
		}
		mr.runner = newRunnerFor(mr, p.ConfigFile)
		m.repos[p.ID] = mr
	}

	for id, mr := range m.repos {
		if !keep[id] {
			toStop = append(toStop, mr.runnerRef())
			delete(m.repos, id)
		}
	}
	m.order = newOrder
	m.mu.Unlock()

	for _, r := range toStop {
		r.Stop()
	}
}

// EnsureStarted starts the kopia server for repoID if not already running and refreshes its state.
func (m *Manager) EnsureStarted(ctx context.Context, repoID string) (*Client, error) {
	mr := m.getManaged(repoID)
	if mr == nil {
		return nil, fmt.Errorf("unknown repository %q", repoID)
	}
	m.mu.RLock()
	bin := m.kopiaBin
	m.mu.RUnlock()
	if bin == "" {
		err := fmt.Errorf("kopia executable not found")
		mr.mu.Lock()
		mr.state.LastError = err.Error()
		mr.mu.Unlock()
		m.notifyChange()
		return nil, err
	}

	runner := mr.runnerRef()
	if cli := runner.Client(); cli != nil && runner.Running() {
		return cli, nil
	}

	mr.mu.Lock()
	mr.state.Starting = true
	mr.state.LastError = ""
	mr.autoRestartCount = 0
	mr.mu.Unlock()
	runner.SetKopiaBinary(bin)
	m.notifyChange()

	cli, err := runner.Start(ctx)
	mr.mu.Lock()
	mr.state.Starting = false
	mr.state.ServerRunning = runner.Running()
	mr.state.ServerAddress = runner.Address()
	mr.state.ServerLogs = runner.Logs()
	if err != nil {
		mr.state.LastError = err.Error()
	}
	mr.mu.Unlock()

	if err != nil {
		m.notifyChange()
		return nil, err
	}

	m.RefreshRepo(ctx, repoID, false)
	go m.watchInitialConnect(repoID)
	go m.RefreshMaintenanceAndStats(m.ctx, repoID)
	return cli, nil
}

// watchInitialConnect polls quickly (every 400ms for up to 15s) while Kopia's --async-repo-connect
// is still initializing a newly started repository, so the UI flips to Connected immediately.
func (m *Manager) watchInitialConnect(repoID string) {
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	for {
		mr := m.getManaged(repoID)
		if mr == nil || !mr.runnerRef().Running() {
			return
		}
		mr.mu.RLock()
		connected := mr.state.Connected()
		initPending := mr.state.Status == nil || mr.state.Status.InitRepoTaskID != ""
		mr.mu.RUnlock()
		if connected || !initPending {
			return
		}
		select {
		case <-m.ctx.Done():
			return
		case <-deadline.C:
			return
		case <-ticker.C:
			m.tryRefreshRepo(m.ctx, repoID)
		}
	}
}

// handleRunnerExit reconciles repository state immediately when a kopia server process crashes
// after becoming ready (for example, an upstream WebDAV panic during --async-repo-connect).
// If the crash happens during initial connect, it transparently auto-restarts up to 4 times.
func (m *Manager) handleRunnerExit(mr *managedRepo, waitErr error, summary string) {
	if mr == nil || m.ctx.Err() != nil {
		return
	}
	runner := mr.runnerRef()
	mr.mu.Lock()
	repoID := mr.profile.ID
	wasConnected := mr.state.Connected()
	canAutoRestart := !wasConnected && mr.autoRestartCount < 4
	mr.state.ServerRunning = false
	mr.state.ServerLogs = runner.Logs()
	if canAutoRestart {
		mr.autoRestartCount++
		mr.state.Starting = true
		mr.state.LastError = ""
	} else {
		mr.state.Starting = false
		if mr.state.Status != nil {
			cp := *mr.state.Status
			cp.Connected = false
			cp.InitRepoTaskID = ""
			mr.state.Status = &cp
		}
		mr.state.LastError = formatStartupExitError(waitErr, summary).Error()
	}
	mr.mu.Unlock()
	m.notifyChange()

	if !canAutoRestart {
		return
	}
	go func() {
		select {
		case <-m.ctx.Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
		rctx, cancel := context.WithTimeout(m.ctx, 20*time.Second)
		defer cancel()
		_, err := runner.Start(rctx)
		mr.mu.Lock()
		mr.state.Starting = false
		mr.state.ServerRunning = runner.Running()
		mr.state.ServerAddress = runner.Address()
		mr.state.ServerLogs = runner.Logs()
		if err != nil {
			if mr.state.Status != nil {
				cp := *mr.state.Status
				cp.Connected = false
				cp.InitRepoTaskID = ""
				mr.state.Status = &cp
			}
			mr.state.LastError = err.Error()
		}
		mr.mu.Unlock()
		if err != nil {
			m.notifyChange()
			return
		}
		m.RefreshRepo(rctx, repoID, false)
		go m.watchInitialConnect(repoID)
	}()
}

// ClientFor returns an active Client for repoID, starting its server if necessary.
func (m *Manager) ClientFor(ctx context.Context, repoID string) (*Client, error) {
	return m.EnsureStarted(ctx, repoID)
}

// CLIFor returns a CLIHelper for repoID.
func (m *Manager) CLIFor(repoID string) (CLIHelper, bool) {
	mr := m.getManaged(repoID)
	if mr == nil {
		return CLIHelper{}, false
	}
	mr.mu.RLock()
	defer mr.mu.RUnlock()
	return mr.cli, true
}

// State returns a snapshot of repoID's cached state for immediate-mode rendering.
func (m *Manager) State(repoID string) (RepoSnapshotState, bool) {
	mr := m.getManaged(repoID)
	if mr == nil {
		return RepoSnapshotState{}, false
	}
	mr.mu.RLock()
	st := mr.state
	runner := mr.runner
	mr.mu.RUnlock()
	st.ServerRunning = runner.Running()
	st.ServerAddress = runner.Address()
	st.ServerLogs = runner.Logs()
	return st, true
}

// AllStates returns cached states for all configured repositories in display order.
func (m *Manager) AllStates() []RepoSnapshotState {
	m.mu.RLock()
	ids := make([]string, len(m.order))
	copy(ids, m.order)
	m.mu.RUnlock()

	out := make([]RepoSnapshotState, 0, len(ids))
	for _, id := range ids {
		if st, ok := m.State(id); ok {
			out = append(out, st)
		}
	}
	return out
}

// RefreshRepo queries the Kopia server API and updates the cached state for repoID.
func (m *Manager) RefreshRepo(ctx context.Context, repoID string, includeHeavy bool) {
	mr := m.getManaged(repoID)
	if mr == nil {
		return
	}
	mr.refreshMu.Lock()
	mr.refreshInFlight.Store(true)
	defer func() {
		mr.refreshInFlight.Store(false)
		mr.refreshMu.Unlock()
	}()
	m.refreshRepoLocked(ctx, mr, includeHeavy)
}

func (m *Manager) tryRefreshRepo(ctx context.Context, repoID string) {
	mr := m.getManaged(repoID)
	if mr == nil || mr.refreshInFlight.Load() {
		return
	}
	if !mr.refreshMu.TryLock() {
		return
	}
	mr.refreshInFlight.Store(true)
	defer func() {
		mr.refreshInFlight.Store(false)
		mr.refreshMu.Unlock()
	}()
	m.refreshRepoLocked(ctx, mr, false)
}

func (m *Manager) refreshRepoLocked(ctx context.Context, mr *managedRepo, includeHeavy bool) {
	runner := mr.runnerRef()
	cli := runner.Client()
	if cli == nil || !runner.Running() {
		mr.mu.Lock()
		mr.state.ServerRunning = false
		mr.state.ServerLogs = runner.Logs()
		mr.mu.Unlock()
		return
	}

	mr.mu.RLock()
	initialStatus := mr.state.Status == nil
	mr.mu.RUnlock()

	timeout := 15 * time.Second
	if includeHeavy {
		timeout = 45 * time.Second
	} else if initialStatus {
		timeout = 20 * time.Second
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	status, err := cli.Status(rctx)
	if err != nil {
		mr.mu.Lock()
		mr.state.LastError = err.Error()
		mr.state.ServerRunning = runner.Running()
		mr.state.ServerLogs = runner.Logs()
		mr.mu.Unlock()
		m.notifyChange()
		return
	}

	mr.mu.RLock()
	needAlgos := mr.state.Algorithms == nil
	cliHelper := mr.cli
	mr.mu.RUnlock()

	var (
		tasks       []TaskInfo
		tasksErr    error
		algos       *SupportedAlgorithmsResponse
		sources     *SourcesResponse
		policies    []*PolicyListEntry
		mounts      []*MountedSnapshot
		mountsErr   error
		throttle    *ThrottleLimits
		profiles    []NotificationProfile
		profilesErr error
		maint       *MaintenanceInfo
		cstats      *ContentStats
	)

	var fetchWG sync.WaitGroup
	fetchWG.Add(1)
	go func() {
		defer fetchWG.Done()
		tasks, tasksErr = cli.ListTasks(rctx)
	}()
	if needAlgos {
		fetchWG.Add(1)
		go func() {
			defer fetchWG.Done()
			algos, _ = cli.SupportedAlgorithms(rctx)
		}()
	}

	if status.Connected {
		fetchWG.Add(3)
		go func() {
			defer fetchWG.Done()
			sResp, _ := cli.ListSources(rctx)
			if sResp != nil && len(sResp.Sources) > 1 {
				slices.SortFunc(sResp.Sources, func(a, b *SourceStatus) int {
					return strings.Compare(a.Source.String(), b.Source.String())
				})
			}
			sources = sResp
		}()
		go func() {
			defer fetchWG.Done()
			policies, _ = cli.ListPolicies(rctx)
		}()
		go func() {
			defer fetchWG.Done()
			mounts, mountsErr = cli.ListMounts(rctx)
		}()
		if includeHeavy {
			fetchWG.Add(4)
			go func() {
				defer fetchWG.Done()
				throttle, _ = cli.GetThrottle(rctx)
			}()
			go func() {
				defer fetchWG.Done()
				profiles, profilesErr = cli.ListNotificationProfiles(rctx)
			}()
			go func() {
				defer fetchWG.Done()
				maint, _ = cliHelper.GetMaintenanceInfo(rctx)
			}()
			go func() {
				defer fetchWG.Done()
				cstats, _ = cliHelper.GetContentStats(rctx)
			}()
		}
	}
	fetchWG.Wait()

	mr.mu.Lock()
	repoID := mr.profile.ID
	mr.state.ServerRunning = runner.Running()
	mr.state.ServerAddress = runner.Address()
	mr.state.ServerLogs = runner.Logs()
	mr.state.Status = status
	m.mu.RLock()
	hist := m.history
	m.mu.RUnlock()
	if tasksErr == nil {
		if hist != nil {
			mr.state.Tasks = hist.MergeWithLive(repoID, tasks)
		} else {
			mr.state.Tasks = tasks
		}
	}
	mr.state.LastError = ""
	mr.state.LastUpdated = time.Now()
	if algos != nil {
		mr.state.Algorithms = algos
	}
	if status.Connected {
		if sources != nil {
			mr.state.Sources = sources
		}
		if policies != nil {
			mr.state.Policies = policies
		}
		if mountsErr == nil {
			mr.state.Mounts = mounts
		}
		if includeHeavy {
			if throttle != nil {
				mr.state.Throttle = throttle
			}
			if profilesErr == nil {
				mr.state.NotificationProfiles = profiles
			}
			if maint != nil {
				mr.state.Maintenance = maint
			}
			if cstats != nil {
				mr.state.ContentStats = cstats
			}
		}
	} else {
		mr.state.Sources = nil
		mr.state.Policies = nil
		mr.state.Mounts = nil
	}
	mr.mu.Unlock()
	if tasksErr == nil && hist != nil && repoID != "" {
		for _, t := range tasks {
			if !ShouldPersistTask(t) {
				continue
			}
			_ = hist.Upsert(repoID, t, nil)
			if hist.NeedsLogCapture(repoID, t) {
				tCopy := t
				go func(rid string, tk TaskInfo, c *Client, h *TaskHistoryStore) {
					defer h.ReleaseLogCapture(rid, tk.ID)
					lctx, lcancel := context.WithTimeout(m.ctx, 8*time.Second)
					defer lcancel()
					if logs, err := c.GetTaskLogs(lctx, tk.ID); err == nil && len(logs) > 0 {
						_ = h.Upsert(rid, tk, logs)
					}
				}(repoID, tCopy, cli, hist)
			}
		}
	}
	m.notifyChange()
}

// RefreshMaintenanceAndStats refreshes CLI-sourced maintenance info and deduplication stats concurrently.
func (m *Manager) RefreshMaintenanceAndStats(ctx context.Context, repoID string) {
	mr := m.getManaged(repoID)
	if mr == nil {
		return
	}
	mr.mu.RLock()
	cliHelper := mr.cli
	mr.mu.RUnlock()
	var (
		maint  *MaintenanceInfo
		cstats *ContentStats
		wg     sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		maint, _ = cliHelper.GetMaintenanceInfo(ctx)
	}()
	go func() {
		defer wg.Done()
		cstats, _ = cliHelper.GetContentStats(ctx)
	}()
	wg.Wait()
	mr.mu.Lock()
	if maint != nil {
		mr.state.Maintenance = maint
	}
	if cstats != nil {
		mr.state.ContentStats = cstats
	}
	mr.mu.Unlock()
	m.notifyChange()
}

// StopRepo stops the kopia server for a single repository.
func (m *Manager) StopRepo(repoID string) {
	mr := m.getManaged(repoID)
	if mr == nil {
		return
	}
	mr.runnerRef().Stop()
	m.mu.RLock()
	hist := m.history
	m.mu.RUnlock()
	mr.mu.Lock()
	mr.state.ServerRunning = false
	mr.state.Status = nil
	mr.state.Sources = nil
	mr.state.Policies = nil
	mr.state.Mounts = nil
	if hist != nil {
		mr.state.Tasks = hist.MergeWithLive(repoID, nil)
	} else {
		mr.state.Tasks = nil
	}
	mr.mu.Unlock()
	m.notifyChange()
}

// Shutdown stops background polling and cleanly terminates every spawned kopia server.
func (m *Manager) Shutdown() {
	m.cancel()
	m.wg.Wait()

	m.mu.RLock()
	runners := make([]*ServerRunner, 0, len(m.repos))
	for _, mr := range m.repos {
		runners = append(runners, mr.runnerRef())
	}
	m.mu.RUnlock()

	var stopWG sync.WaitGroup
	for _, r := range runners {
		stopWG.Add(1)
		go func(sr *ServerRunner) {
			defer stopWG.Done()
			sr.Stop()
		}(r)
	}
	stopWG.Wait()
}

func (m *Manager) pollLoop() {
	defer m.wg.Done()
	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()

	ticks := 0
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			ticks++
			m.mu.RLock()
			ids := make([]string, len(m.order))
			copy(ids, m.order)
			m.mu.RUnlock()

			for _, id := range ids {
				mr := m.getManaged(id)
				if mr == nil || mr.refreshInFlight.Load() {
					continue
				}
				if !mr.runnerRef().Running() {
					// Reconcile stale ServerRunning/InitRepoTaskID if the server died outside an active poll.
					mr.mu.Lock()
					stale := !mr.state.Starting && (mr.state.ServerRunning || (mr.state.Status != nil && mr.state.Status.InitRepoTaskID != ""))
					if stale {
						mr.state.ServerRunning = false
						if mr.state.Status != nil {
							cp := *mr.state.Status
							cp.Connected = false
							cp.InitRepoTaskID = ""
							mr.state.Status = &cp
						}
					}
					mr.mu.Unlock()
					if stale {
						m.notifyChange()
					}
					continue
				}
				mr.mu.RLock()
				starting := mr.state.Starting
				busy := mr.state.ActiveTaskCount() > 0 ||
					(mr.state.Status != nil && mr.state.Status.InitRepoTaskID != "") ||
					(mr.state.Status == nil && mr.state.Profile.StorageHint != "")
				mr.mu.RUnlock()
				if starting {
					continue
				}
				if busy || ticks%3 == 0 {
					// Refresh each running repository independently so one slow remote backend never stalls another.
					go m.tryRefreshRepo(m.ctx, id)
				}
			}
		}
	}
}

func (m *Manager) getManaged(repoID string) *managedRepo {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.repos[repoID]
}

func (m *Manager) notifyChange() {
	if m.onChange != nil {
		m.onChange()
	}
}
