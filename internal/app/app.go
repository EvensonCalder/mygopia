// @scope.file app.core
// @hash sha256:18ce67fefb42ea26
// @implements spec.desktop_ui sha256:3041bbdcf0b5a494
// @ref default github.com/egoist/mygo@1.0.0-beta.13
// @ref default github.com/egoist/mygo/ui@1.0.0-beta.13
// @ref default golang.org/x/sync@0.25.0
// @ref default config.store sha256:add1bd0d0a6c1212
// @ref default index.engine sha256:1aea8ec7725d31ae
// @ref default kopia.client sha256:c1253141ff6ec455
// @ref default kopia.manager sha256:c66ee1f41b67a67c
// @ref default kopia.types sha256:06dd81559d688041
// @ref default app.cache sha256:071637d041aabb5a
// @ref default app.command_palette sha256:773591e54bc4c924
// @ref default service.core sha256:d58bdf53eaae61a7
// @ref default service.ipc sha256:ba8e0360a023371f
// @ref default app.fda_darwin sha256:ed322570bf45fcfc
// @ref default app.fda_other sha256:4d634706dad1b06e
// @ref default app.icons sha256:639721f195807998
// @ref default app.locale sha256:0ce2d55e5d85d9b3
// @ref default app.signals sha256:97e939efffd20a9f
// @ref default app.theme sha256:4dcb782a392be18d
// @ref default app.view_backups sha256:8eb3e2d53a0e5e1b
// @ref default app.view_connect sha256:92da1e76047edf0d
// @ref default app.view_diff sha256:ba494c208a5ff0aa
// @ref default app.view_policies sha256:a1508ddf3101c100
// @ref default app.view_search sha256:ce9aefb500a4869a
// @ref default app.view_snapshots sha256:1ea6208991e5b279
// @ref default app.view_tasks_repo_settings sha256:6e786b7dbf63b3e5
// Root retained signal-driven desktop application controller, window/tray lifecycle, and two-phase repository refresh.

package app

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/sync/singleflight"

	"mygopia/internal/config"
	"mygopia/internal/index"
	"mygopia/internal/kopia"
	"mygopia/internal/service"
	"mygopia/locales"
)

const sidebarRailWidth float32 = 52

// Navigation section IDs.
const (
	navBackups   = "backups"
	navSnapshots = "snapshots"
	navSearch    = "search"
	navDiff      = "diff"
	navPolicies  = "policies"
	navTasks     = "tasks"
	navRepo      = "repo"
	navSettings  = "settings"
)

// Options configures an App instance (both desktop runtime and headless tests).
type Options struct {
	UserDataDir    string
	CacheDir       string
	LogDir         string
	Settings       *config.Settings
	PreferredLangs []string
	DisableServers bool
}

// App holds the main-thread UI state and coordinates async backend operations.
type App struct {
	appSignals

	userDataDir    string
	cacheDir       string
	logDir         string
	detectedKopia  string
	detectedRclone string
	preferredLangs []string
	desktopRunning bool

	settings  config.Settings
	manager   *kopia.Manager
	indexer   *index.Engine
	ipcSvc    *service.Service
	ipcServer *service.IPCServer

	window      *mygo.Window
	winAtom     atomic.Pointer[mygo.Window]
	desktopMode atomic.Bool
	notifyAtom  atomic.Bool
	uiMu        sync.Mutex
	uiQueueMu   sync.Mutex
	uiBusy      bool
	uiQueue     []func()
	tray        *mygo.Tray
	trayReady   bool
	quitting    bool

	// Pending toast emitted from async goroutines.
	pendingToast    string
	pendingToastErr bool

	// Shell & sidebar state
	activeNav        string
	sidebarLiveWidth float32
	lastSidebarWidth float32
	refreshing       bool
	refreshSlow      bool
	refreshPhase     string
	refreshSeq       uint64
	refreshCancel    context.CancelFunc
	snapLoadSeq      uint64
	snapLoadSlow     bool
	browserLoadSeq   uint64
	browserLoadSlow  bool
	diffLoadSeq      uint64
	diffSnapLoading  bool
	diffSnapSlow     bool
	diffCalcSeq      uint64
	diffCalcSlow     bool

	// Add Repository / Connect wizard state
	connectModalOpen      bool
	connectAsNewRepo      bool
	forceOnboardingRepoID string
	repoActivating        bool
	connectForm           connectFormState

	// Backups view state
	addSourceModalOpen bool
	newSourcePath      string
	newSourceSnapNow   bool

	// Snapshots & File Browser state
	snapSourceStr       string
	snapShowIdentical   bool
	snapLoading         bool
	snapshots           []*kopia.Snapshot
	selectedSnapIdx     int
	snapSplitWidth      float32
	snapTimePreset      int
	snapYearFilter      string
	snapDateFrom        time.Time
	snapDateFromText    string
	snapDateTo          time.Time
	snapDateToText      string
	snapFilterText      string
	snapPinnedOnly      bool
	snapDisplayLimit    int
	browserBreadcrumbs  []dirCrumb
	browserEntries      []*kopia.DirEntry
	browserFilter       string
	browserKindSeg      int
	browserSizePreset   int
	browserTimePreset   int
	browserDateFrom     time.Time
	browserDateFromText string
	browserDateTo       time.Time
	browserDateToText   string
	browserPageOffset   int
	browserSelectedRow  int
	browserSort         ui.SortOrder
	browserLoading      bool
	// Restore & Edit Snapshot state
	editSnapModalOpen  bool
	editSnapID         string
	editSnapDesc       string
	editSnapPinned     bool
	restoreModalOpen   bool
	restoreRepoID      string
	restoreTargetOID   string
	restoreDefaultName string
	restoreMode        int // 0 folder, 1 zip, 2 tar
	restoreDestPath    string
	restoreOverwriteF  bool
	restoreOverwriteD  bool
	restoreIncremental bool
	restoreDeleteExtra bool
	restoreIgnorePerm  bool
	restoreSkipOwners  bool

	// KopiaLens-style Search state
	focusSearchNextFrame bool
	searchQuery          string
	searchAllRepos       bool
	searchSourceFilter   string
	searchKindSeg        int // 0 All, 1 Files, 2 Folders
	searchStatusSeg      int // 0 All, 1 On Disk Only, 2 Deleted Only
	searchDeletedOnly    bool
	searchMultiVersion   bool
	searchSizePreset     int // 0 Any, 1 >1MB, 2 >10MB, 3 >100MB, 4 >1GB
	searchMaxSizePreset  int // 0 Any, 1 <1MB, 2 <10MB, 3 <100MB, 4 <1GB
	searchTimePreset     int
	searchDateFrom       time.Time
	searchDateFromText   string
	searchDateTo         time.Time
	searchDateToText     string
	searchPathPrefix     string
	searchIncludeExts    string
	searchExcludeExts    string
	searchShowAdvanced   bool
	searchPageOffset     int
	searchSelectedRow    int
	searchSort           ui.SortOrder
	searchDetailSplit    float32
	searchDirty          bool
	searchResult         index.Result
	searchVerFilter      string
	searchVerLimit       int
	searchVerItemPath    string
	searchVerHistKey     string
	searchVerHistSlice   []index.VersionRecord

	// Snapshot Diff state
	diffSourceStr    string
	diffSnapshots    []*kopia.Snapshot
	diffBaseSnapID   string
	diffTargetSnapID string
	diffActivePreset int // 0 custom, 1 prev, 2 7d, 3 30d, 4 oldest
	diffYearFilter   string
	diffSnapSearch   string
	diffLoading      bool
	diffSummary      index.DiffSummary
	diffChangeSeg    int // 0 All, 1 Added, 2 Modified, 3 Deleted
	diffKindSeg      int // 0 All, 1 Files, 2 Folders
	diffSizePreset   int
	diffTimePreset   int
	diffDateFrom     time.Time
	diffDateFromText string
	diffDateTo       time.Time
	diffDateToText   string
	diffFilterQuery  string
	diffIncludeExts  string
	diffSelectedRow  int
	diffSort         ui.SortOrder
	diffPageOffset   int

	// Policies Studio state
	policySplitWidth    float32
	policyTargetStr     string
	policyTab           int
	policyDraft         policyFormDraft
	policyCleanDraft    policyFormDraft
	policyResolved      *kopia.ResolvePolicyResponse
	policyLoadedTarget  string
	addPolicyModalOpen  bool
	newPolicyFolderPath string

	// Tasks & Logs state
	tasksTab         int // 0 Tasks, 1 Server Logs
	selectedTaskRow  int
	selectedTaskID   string
	selectedTaskLogs []kopia.TaskLogEntry

	// Repository & Maintenance state
	repoTab          int // 0 Overview & Stats, 1 Bandwidth, 2 Maintenance, 3 Notifications
	repoDescDraft    string
	repoDescLoadedID string
	throttleDraft    throttleFormDraft
	throttleLoadedID string
	maintDraft       maintFormDraft
	maintLoadedID    string
	notifyForm       notifyProfileDraft

	// Settings draft state
	settingsThemeSeg       int
	settingsLangSeg        int
	settingsScaleSeg       int
	settingsCacheMaxIdx    int
	settingsCacheUsedBytes int64
	settingsCacheUsedAt    time.Time
	settingsKopiaBin       string
	settingsRcloneBin      string
	settingsCfgDir         string
	settingsLoaded         bool

	// Coalesced request singleflight, bounded snapshot/policy hot caches & frame memoization
	sfGroup               singleflight.Group
	cacheMu               sync.RWMutex
	snapListCache         map[snapCacheKey][]*kopia.Snapshot
	policyCache           map[string]*kopia.Policy
	diskRepoStates        map[string]cachedRepoState
	lastDiskRepoCacheJSON string
	snapshotsRev       uint64
	browserEntriesRev  uint64
	diffSummaryRev     uint64
	diffActiveCalcKey  string
	snapMemoKey        snapTimelineMemoKey
	snapMemoIdx        []int
	browserMemoKey     browserFilterMemoKey
	browserMemoEntries []*kopia.DirEntry
	diffMemoKey        diffFilterMemoKey
	diffMemoEntries    []index.DiffEntry

	// Display geometry for resolution-adaptive UI/font scaling
	displayBounds mygo.Rectangle

	// Optional seeded states & local folder overrides for headless UI testing & visual verification
	seededStates      map[string]kopia.RepoSnapshotState
	localDirOverrides map[string]string
}

type dirCrumb struct {
	Name string
	OID  string
}

// New constructs an App ready to render via ui.View(app.View) orui.NewTester.
func New(opts Options) *App {
	var cfg config.Settings
	if opts.Settings != nil {
		cfg = *opts.Settings
		cfg.Normalize()
	} else {
		loaded, err := config.Load(opts.UserDataDir)
		if err == nil {
			cfg = loaded
		} else {
			cfg = config.DefaultSettings()
		}
	}

	var resDirs []string
	if opts.UserDataDir != "" {
		if rd, err := mygo.App.Path(mygo.PathResources); err == nil && rd != "" {
			resDirs = append(resDirs, rd)
		}
	}
	kopiaBin, _ := config.ResolveKopiaBinary(cfg.KopiaBinary, resDirs...)
	rcloneBin, _ := config.ResolveRcloneBinary(cfg.RcloneBinary, resDirs...)
	cfg.Repositories = config.DiscoverProfiles(cfg.Repositories, cfg.EffectiveConfigDir())
	if cfg.ActiveRepoID == "" && len(cfg.Repositories) > 0 {
		cfg.ActiveRepoID = cfg.Repositories[0].ID
	}

	a := &App{
		userDataDir:        opts.UserDataDir,
		cacheDir:           opts.CacheDir,
		logDir:             opts.LogDir,
		detectedKopia:      kopiaBin,
		detectedRclone:     rcloneBin,
		preferredLangs:     opts.PreferredLangs,
		settings:           cfg,
		activeNav:          navBackups,
		newSourceSnapNow:   true,
		selectedSnapIdx:    -1,
		snapSplitWidth:     285,
		snapDisplayLimit:   defaultSnapshotPageSize,
		browserSelectedRow: -1,
		browserSort:        ui.SortOrder{Column: "name", Descending: false},
		searchSelectedRow:  -1,
		searchSort:         ui.SortOrder{Column: "size", Descending: true},
		searchDetailSplit:  65,
		searchDirty:        true,
		searchVerLimit:     defaultVersionPageSize,
		diffSelectedRow:    -1,
		diffSort:           ui.SortOrder{Column: "path", Descending: false},
		policySplitWidth:   208,
		selectedTaskRow:    -1,
		restoreOverwriteF:  true,
		restoreOverwriteD:  true,
		restoreIncremental: true,
		restoreIgnorePerm:  true,
		restoreSkipOwners:  true,
	}

	a.initSignals()
	a.notifyAtom.Store(a.settings.Notify)
	a.initConnectForm()
	a.syncSettingsDraft()
	a.loadDiskRepoStateCache()
	if !opts.DisableServers && runtime.GOOS == "darwin" {
		a.fdaGrantedSig.Set(checkFullDiskAccess())
	}

	a.indexer = index.NewEngine(opts.CacheDir, func() {
		a.uiUpdate(func() {
			a.searchDirty = true
			bumpSig(a.searchDataRevSig)
		})
	})
	a.indexer.SetMaxCacheMB(a.settings.CacheMaxMB)
	a.indexer.SetOnSourceSnapshots(func(repoID string, src kopia.SourceInfo, snaps []*kopia.Snapshot) {
		a.putCachedSnapshots(repoID, src.String(), true, snaps)
	})

	if !opts.DisableServers {
		a.manager = kopia.NewManager(kopiaBin, opts.LogDir, func() {
			a.persistConnectedRepoStatesAsync()
			a.uiInvalidate()
		}, func(repoName string, payload kopia.DesktopNotificationPayload) {
			a.showDesktopNotification(repoName, payload)
		})
		a.manager.SetRcloneBinary(a.detectedRclone)
		if opts.UserDataDir != "" {
			a.manager.SetTaskHistoryDir(filepath.Join(opts.UserDataDir, "task_history"))
		}
		a.manager.SyncProfiles(a.settings.Repositories)
	}

	setCurrentLanguage(ResolveLanguage(a.settings.Language, a.preferredLangs))
	return a
}

// Engine exposes the underlying snapshot search engine (useful for tests & preload).
func (a *App) Engine() *index.Engine {
	return a.indexer
}

// SetDisplayBounds sets the active monitor DIP bounds (used by desktop runtime and resolution tests).
func (a *App) SetDisplayBounds(width, height int) {
	a.displayBounds = mygo.Rectangle{Width: width, Height: height}
	if a.displayBoundsSig != nil {
		a.displayBoundsSig.Set(a.displayBounds)
	}
}

func initialWindowSize(workArea mygo.Rectangle) (int, int) {
	w, h := 1180, 760
	if workArea.Width >= 3000 {
		w, h = 1480, 940
	} else if workArea.Width >= 2200 {
		w, h = 1320, 840
	}
	if workArea.Width > 400 && w > workArea.Width-48 {
		w = max(860, workArea.Width-48)
	}
	if workArea.Height > 360 && h > workArea.Height-48 {
		h = max(560, workArea.Height-48)
	}
	return w, h
}

// SeedRepoState populates a repository state snapshot for headless UI tests.
func (a *App) SeedRepoState(repoID string, st kopia.RepoSnapshotState) {
	if a.seededStates == nil {
		a.seededStates = make(map[string]kopia.RepoSnapshotState)
	}
	a.seededStates[repoID] = st
	a.bumpState()
}

// SeedSnapshotsAndEntries populates snapshots and directory entries for headless UI tests.
func (a *App) SeedSnapshotsAndEntries(sourceStr string, snaps []*kopia.Snapshot, entries []*kopia.DirEntry) {
	a.snapSourceStr = sourceStr
	a.snapSourceSig.Set(sourceStr)
	a.setSnapshotsSlice(snaps)
	if len(snaps) > 0 {
		a.selectedSnapIdx = 0
		a.selectedSnapIDSig.Set(snaps[0].ID)
		a.browserBreadcrumbs = []dirCrumb{{Name: "", OID: snaps[0].RootID}}
	}
	a.setBrowserEntriesSlice(entries)
	a.diffSourceStr = sourceStr
	a.diffSourceSig.Set(sourceStr)
	a.diffSnapshots = slices.Clone(snaps)
	a.diffActiveCalcKey = ""
	a.ensureDefaultDiffPair()
	bumpSig(a.snapDataRevSig)
	bumpSig(a.diffDataRevSig)
	a.bumpState()
}

// AppVersion is the current application version of Mygopia.
const AppVersion = "0.4.0"

// RunDesktop launches the native desktop application window, menus, tray, and lifecycle hooks.
func RunDesktop() error {
	mygo.App.SetName("Mygopia")
	mygo.App.SetVersion(AppVersion)
	mygo.App.SetLanguages("en", "zh-Hans", "zh-Hant", "ja", "fr", "de", "es")

	if !mygo.App.RequestSingleInstanceLock() {
		return nil
	}

	userDataDir, _ := mygo.App.Path(mygo.PathUserData)
	cacheDir, _ := mygo.App.Path(mygo.PathCache)
	logDir, _ := mygo.App.Path(mygo.PathLogs)

	cfg, _ := config.Load(userDataDir)
	applyNativeThemeSource(cfg.Theme)
	applyNativeLocale(cfg.Language)

	app := New(Options{
		UserDataDir:    userDataDir,
		CacheDir:       cacheDir,
		LogDir:         logDir,
		Settings:       &cfg,
		PreferredLangs: mygo.App.PreferredLanguages(),
	})
	app.desktopRunning = true
	app.desktopMode.Store(true)

	mygo.App.OnSecondInstance(func(_ []string, _ string) {
		app.showMainWindow()
	})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		app.quitting = true
	})
	mygo.App.OnWindowAllClosed(func() {
		if !app.canRunInBackground() {
			mygo.App.Quit()
			return
		}
		app.trimCachesForBackground()
	})
	mygo.App.OnActivate(func(hasVisible bool) {
		if !hasVisible {
			app.showMainWindow()
		}
	})
	mygo.App.OnDidBecomeActive(func() {
		mygo.ClearNotifications()
		if runtime.GOOS == "darwin" {
			app.fdaGrantedSig.Set(checkFullDiskAccess())
		}
	})
	mygo.App.OnQuit(func() {
		if app.ipcServer != nil {
			_ = app.ipcServer.Close()
		}
		if app.manager != nil {
			app.manager.Shutdown()
		}
		if app.indexer != nil {
			_ = app.indexer.Close()
		}
	})

	mygo.App.WhenReady(func() {
		app.preferredLangs = mygo.App.PreferredLanguages()
		resolved := ResolveLanguage(app.settings.Language, app.preferredLangs)
		setCurrentLanguage(resolved)
		app.langSig.Set(resolved)
		mygo.App.OnLocaleChanged(func(_ string) {
			app.preferredLangs = mygo.App.PreferredLanguages()
			nextLang := ResolveLanguage(app.settings.Language, app.preferredLangs)
			setCurrentLanguage(nextLang)
			app.langSig.Set(nextLang)
			app.setupMenus()
			app.refreshTrayMenu()
			app.bumpState()
		})

		// Sync OS login-item registration with persisted preference.
		if mygo.App.OpenAtLogin() {
			app.settings.OpenAtLogin = true
		} else if app.settings.OpenAtLogin {
			if err := mygo.App.SetOpenAtLogin(true); err != nil && mygo.App.IsPackaged() {
				app.settings.OpenAtLogin = false
			}
		}

		app.setupMenus()
		app.syncTrayVisibility()

		primary := mygo.Screen.PrimaryDisplay()
		app.displayBounds = primary.Bounds
		winW, winH := initialWindowSize(primary.WorkArea)

		winOpts := mygo.WindowOptions{
			Title:          "Mygopia",
			Width:          winW,
			Height:         winH,
			MinWidth:       860,
			MinHeight:      560,
			StateKey:       "main",
			Hidden:         mygo.App.WasOpenedAtLogin() && app.canRunInBackground(),
			TitleBarStyle:  mygo.TitleBarHidden,
			TitleBarHeight: windowHeaderDIP,
			Content:        ui.View(app.View),
		}
		if runtime.GOOS == "darwin" {
			winOpts.TitleBarStyle = mygo.TitleBarHiddenInset
			winOpts.TrafficLightPosition = &mygo.Point{X: 16, Y: windowBarMid - 7}
		}

		win := mygo.NewWindow(winOpts)
		app.window = win
		app.winAtom.Store(win)

		refreshDisplay := func() {
			if win.IsDestroyed() {
				return
			}
			d := mygo.Screen.DisplayMatching(win.Bounds())
			if d.Bounds.Width > 0 && d.Bounds != app.displayBounds {
				app.SetDisplayBounds(d.Bounds.Width, d.Bounds.Height)
			}
		}
		refreshDisplay()
		win.OnMove(refreshDisplay)
		mygo.Screen.OnDisplaysChanged(refreshDisplay)

		win.OnClose(func(e *mygo.CloseEvent) {
			if !app.quitting && app.canRunInBackground() {
				e.PreventDefault()
				win.Hide()
			}
		})

		if app.settings.ActiveRepoID != "" {
			app.activateRepo(app.settings.ActiveRepoID)
		}

		// Start single-user local IPC server so CLI & MCP automatically share this live GUI session.
		if svc, err := service.New(service.Options{
			Version:     AppVersion,
			UserDataDir: userDataDir,
			CacheDir:    cacheDir,
			LogDir:      logDir,
			Settings:    &app.settings,
			Manager:     app.manager,
			Indexer:     app.indexer,
			OnSettingsChange: func(nextCfg config.Settings) {
				app.uiUpdate(func() {
					app.settings = nextCfg
					app.syncSettingsDraft()
					app.applyAppearanceImmediately()
					app.fdaDismissedSig.Set(nextCfg.DismissFDAPrompt)
					bumpSig(app.settingsRevSig)
					bumpSig(app.stateRev)
				})
			},
			OnRepoActivated: func(repoID string) {
				app.uiUpdate(func() {
					app.activateRepo(repoID)
				})
			},
			OnStateMutated: func() {
				app.uiUpdate(func() {
					app.searchDirty = true
					bumpSig(app.snapDataRevSig)
					bumpSig(app.diffDataRevSig)
					bumpSig(app.searchDataRevSig)
					bumpSig(app.policyDataRevSig)
				})
			},
		}); err == nil {
			app.ipcSvc = svc
			if srv, err := service.StartIPCServer(userDataDir, svc); err == nil {
				app.ipcServer = srv
			}
		}
	})

	return mygo.App.Run()
}

func (a *App) syncIPCSettings() {
	if a.ipcSvc != nil {
		a.ipcSvc.SyncSettings(a.settings)
	}
}

func (a *App) persistSettings() {
	_ = config.Save(a.userDataDir, a.settings)
	a.syncIPCSettings()
}

func applyNativeThemeSource(mode string) {
	switch mode {
	case config.ThemeLight:
		mygo.Theme.SetSource(mygo.ThemeLight)
	case config.ThemeDark:
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

func applyNativeLocale(mode string) {
	switch mode {
	case config.LangEN, config.LangZhHans, config.LangZhHant, config.LangJA, config.LangFR, config.LangDE, config.LangES:
		mygo.App.SetLocale(mode)
	default:
		mygo.App.SetLocale("")
	}
}

func (a *App) enterHeadlessUI() {
	a.uiMu.Lock()
	a.uiQueueMu.Lock()
	a.uiBusy = true
	q := a.uiQueue
	a.uiQueue = nil
	a.uiQueueMu.Unlock()
	for _, fn := range q {
		fn()
	}
}

func (a *App) exitHeadlessUI() {
	for {
		a.uiQueueMu.Lock()
		rem := a.uiQueue
		a.uiQueue = nil
		if len(rem) == 0 {
			a.uiBusy = false
			a.uiQueueMu.Unlock()
			break
		}
		a.uiQueueMu.Unlock()
		for _, fn := range rem {
			fn()
		}
	}
	a.uiMu.Unlock()
}

func (a *App) uiUpdate(fn func()) {
	wrapped := func() {
		if fn != nil {
			fn()
		}
		a.bumpState()
	}
	win := a.winAtom.Load()
	if win != nil && !win.IsDestroyed() {
		win.Update(wrapped)
		return
	}
	if a.desktopMode.Load() {
		return
	}
	if ctx := a.uiCtxAtom.Load(); ctx != nil {
		ctx.Post(wrapped)
		return
	}
	a.uiQueueMu.Lock()
	if a.uiBusy {
		a.uiQueue = append(a.uiQueue, wrapped)
		a.uiQueueMu.Unlock()
		return
	}
	a.uiQueueMu.Unlock()
	a.enterHeadlessUI()
	defer a.exitHeadlessUI()
	wrapped()
}

func (a *App) uiInvalidate() {
	a.uiUpdate(nil)
}

func (a *App) toast(msg string, isErr bool) {
	a.uiUpdate(func() {
		a.pendingToast = msg
		a.pendingToastErr = isErr
		a.toastSeq++
		a.toastSig.Set(toastEvent{Seq: a.toastSeq, Msg: msg, IsErr: isErr})
	})
}

// confirmDestructive prompts the user with a native warning dialog on desktop before executing
// a destructive operation. In headless unit tests it returns true immediately.
func (a *App) confirmDestructive(message, confirmLabel string) bool {
	win := a.winAtom.Load()
	if !a.desktopRunning || win == nil || win.IsDestroyed() {
		return true
	}
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent:             win,
		Type:               mygo.MessageWarning,
		Message:            message,
		Buttons:            []string{locales.Cancel(), confirmLabel},
		DestructiveButtons: []int{1},
	})
	return err == nil && res.Button == 1
}

func (a *App) showMainWindow() {
	win := a.winAtom.Load()
	if win == nil || win.IsDestroyed() {
		return
	}
	if win.IsMinimized() {
		win.Restore()
	}
	win.Show()
	win.Focus()
}

func (a *App) showDesktopNotification(repoName string, payload kopia.DesktopNotificationPayload) {
	if !a.desktopMode.Load() || !a.notifyAtom.Load() || !mygo.NotificationsSupported() {
		return
	}
	title := payload.Subject
	if title == "" {
		title = "Mygopia — " + repoName
	}
	n := mygo.NewNotification(mygo.NotificationOptions{
		Title: title,
		Body:  payload.Body,
	})
	n.OnClick(func() {
		a.showMainWindow()
		n.Close()
	})
	_ = n.Show()
}

func (a *App) setupMenus() {
	if !a.desktopRunning {
		return
	}
	menu := mygo.NewMenu([]*mygo.MenuItem{
		{
			Label: "Mygopia",
			Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleAbout},
				mygo.Separator(),
				{
					Label:       locales.NavSettings(),
					Accelerator: "CmdOrCtrl+,",
					Click: func(*mygo.MenuItem, *mygo.Window) {
						a.uiUpdate(func() { a.switchNavTo(navSettings) })
					},
				},
				mygo.Separator(),
				{Role: mygo.RoleHide},
				{Role: mygo.RoleHideOthers},
				{Role: mygo.RoleUnhide},
				mygo.Separator(),
				{Role: mygo.RoleQuit},
			},
		},
		{Role: mygo.RoleEditMenu},
		{
			Label: locales.View(),
			Submenu: []*mygo.MenuItem{
				{
					Label:       locales.ToggleSidebar(),
					Accelerator: "CmdOrCtrl+B",
					Click:       func(*mygo.MenuItem, *mygo.Window) { a.uiUpdate(func() { a.toggleSidebarCollapsed() }) },
				},
				mygo.Separator(),
				{
					Label:       locales.NavBackups(),
					Accelerator: "CmdOrCtrl+1",
					Click:       func(*mygo.MenuItem, *mygo.Window) { a.uiUpdate(func() { a.switchNavTo(navBackups) }) },
				},
				{
					Label:       locales.NavSnapshots(),
					Accelerator: "CmdOrCtrl+2",
					Click:       func(*mygo.MenuItem, *mygo.Window) { a.uiUpdate(func() { a.switchNavTo(navSnapshots) }) },
				},
				{
					Label:       locales.NavSearch(),
					Accelerator: "CmdOrCtrl+3",
					Click:       func(*mygo.MenuItem, *mygo.Window) { a.uiUpdate(func() { a.switchNavTo(navSearch) }) },
				},
				{
					Label:       locales.NavSnapshotDiff(),
					Accelerator: "CmdOrCtrl+4",
					Click:       func(*mygo.MenuItem, *mygo.Window) { a.uiUpdate(func() { a.switchNavTo(navDiff) }) },
				},
				{
					Label:       locales.NavPolicies(),
					Accelerator: "CmdOrCtrl+5",
					Click:       func(*mygo.MenuItem, *mygo.Window) { a.uiUpdate(func() { a.switchNavTo(navPolicies) }) },
				},
				{
					Label:       locales.NavTasksLogs(),
					Accelerator: "CmdOrCtrl+6",
					Click:       func(*mygo.MenuItem, *mygo.Window) { a.uiUpdate(func() { a.switchNavTo(navTasks) }) },
				},
				{
					Label:       locales.NavRepository(),
					Accelerator: "CmdOrCtrl+7",
					Click:       func(*mygo.MenuItem, *mygo.Window) { a.uiUpdate(func() { a.switchNavTo(navRepo) }) },
				},
				mygo.Separator(),
				{
					Label:       locales.ZoomIn(),
					Accelerator: "CmdOrCtrl+=",
					Click:       func(*mygo.MenuItem, *mygo.Window) { a.uiUpdate(func() { a.stepUIScale(1) }) },
				},
				{
					Label:       locales.ZoomOut(),
					Accelerator: "CmdOrCtrl+-",
					Click:       func(*mygo.MenuItem, *mygo.Window) { a.uiUpdate(func() { a.stepUIScale(-1) }) },
				},
				{
					Label:       locales.DefaultSize(),
					Accelerator: "CmdOrCtrl+0",
					Click:       func(*mygo.MenuItem, *mygo.Window) { a.uiUpdate(func() { a.stepUIScale(0) }) },
				},
				mygo.Separator(),
				{
					Label:       locales.Refresh(),
					Accelerator: "CmdOrCtrl+R",
					Click:       func(*mygo.MenuItem, *mygo.Window) { a.uiUpdate(func() { a.triggerManualRefresh() }) },
				},
			},
		},
		{Role: mygo.RoleWindowMenu},
	})
	mygo.App.SetMenu(menu)
}

func (a *App) canRunInBackground() bool {
	return a.settings.CloseToTray && (a.trayReady || runtime.GOOS == "darwin")
}

func (a *App) syncTrayVisibility() {
	if !a.desktopRunning || a.window == nil {
		return
	}
	if a.settings.ShowInMenuBar {
		if a.tray != nil && a.trayReady {
			return
		}
		a.setupTray()
		return
	}
	if a.tray != nil {
		a.tray.Destroy()
		a.tray = nil
	}
	a.trayReady = false
}

func (a *App) setupTray() {
	if !a.desktopRunning || !a.settings.ShowInMenuBar {
		return
	}
	iconBytes, isTemplate := loadOrGenerateTrayIcon()
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "mygopia",
		Icon:           iconBytes,
		IconIsTemplate: isTemplate,
		ToolTip:        "Mygopia",
		Menu:           a.buildTrayMenu(),
	})
	if err != nil {
		return
	}
	a.tray = tray
	a.trayReady = true
}

func (a *App) refreshTrayMenu() {
	if a.tray != nil {
		a.tray.SetMenu(a.buildTrayMenu())
	}
}

func (a *App) buildTrayMenu() *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{
			Label: locales.OpenMygopia(),
			Click: func(*mygo.MenuItem, *mygo.Window) { a.showMainWindow() },
		},
		{
			Label: locales.BackupAllSources(),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				a.uiUpdate(func() { a.triggerSnapshotAction(nil) })
			},
		},
		mygo.Separator(),
		{
			Label: locales.Quit(),
			Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() },
		},
	})
}

func loadOrGenerateTrayIcon() ([]byte, bool) {
	if resDir, err := mygo.App.Path(mygo.PathResources); err == nil && resDir != "" {
		if runtime.GOOS == "darwin" {
			if b, err := os.ReadFile(filepath.Join(resDir, "tray-template.png")); err == nil {
				return b, true
			}
		}
		if b, err := os.ReadFile(filepath.Join(resDir, "tray.png")); err == nil {
			return b, false
		}
	}
	// Fallback crisp 36x36 monochrome template glyph in memory.
	img := image.NewNRGBA(image.Rect(0, 0, 36, 36))
	ink := color.NRGBA{R: 0, G: 0, B: 0, A: 235}
	for y := 6; y <= 30; y++ {
		for x := 6; x <= 30; x++ {
			border := x == 6 || x == 30 || y == 6 || y == 30 || y == 14
			center := x >= 14 && x <= 22 && y >= 20 && y <= 24
			if border || center {
				img.SetNRGBA(x, y, ink)
			}
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes(), runtime.GOOS == "darwin"
}

func (a *App) repoStateFor(repoID string) (kopia.RepoSnapshotState, bool) {
	if a.manager != nil && repoID != "" {
		if st, ok := a.manager.State(repoID); ok {
			return st, true
		}
	}
	if a.seededStates != nil {
		if st, ok := a.seededStates[repoID]; ok {
			return st, true
		}
	}
	return kopia.RepoSnapshotState{}, false
}

// activeRepoState returns the current repository profile and cached server state.
func (a *App) activeRepoState() (config.RepoProfile, kopia.RepoSnapshotState) {
	var prof config.RepoProfile
	for _, p := range a.settings.Repositories {
		if p.ID == a.settings.ActiveRepoID {
			prof = p
			break
		}
	}
	if prof.ID == "" && len(a.settings.Repositories) > 0 {
		prof = a.settings.Repositories[0]
		a.settings.ActiveRepoID = prof.ID
	}
	if st, ok := a.repoStateFor(prof.ID); ok {
		if st.Profile.ID == "" {
			st.Profile = prof
		}
		if !st.Connected() && a.isRepoActivelyConnecting(prof, st) {
			if cached, hasCached := a.lookupDiskRepoState(prof.ID); hasCached {
				if st.Status == nil && cached.Status != nil {
					cp := *cached.Status
					cp.Connected = false
					st.Status = &cp
				}
				if st.Sources == nil && cached.Sources != nil {
					st.Sources = cached.Sources
				}
				if st.ContentStats == nil && cached.ContentStats != nil {
					st.ContentStats = cached.ContentStats
				}
			}
		}
		if a.indexer != nil && prof.ID != "" {
			a.indexer.SetRepoRemote(prof.ID, isRemoteRepository(prof, st))
		}
		return prof, st
	}
	empty := kopia.RepoSnapshotState{Profile: prof}
	if a.isRepoActivelyConnecting(prof, empty) {
		if cached, hasCached := a.lookupDiskRepoState(prof.ID); hasCached {
			if cached.Status != nil {
				cp := *cached.Status
				cp.Connected = false
				empty.Status = &cp
			}
			empty.Sources = cached.Sources
			empty.ContentStats = cached.ContentStats
		}
	}
	if a.indexer != nil && prof.ID != "" {
		a.indexer.SetRepoRemote(prof.ID, isRemoteRepository(prof, empty))
	}
	return prof, empty
}

func (a *App) removeRepoProfileFromList(repoID string) {
	if len(a.settings.Repositories) <= 1 {
		return
	}
	var kept []config.RepoProfile
	for _, r := range a.settings.Repositories {
		if r.ID != repoID {
			kept = append(kept, r)
		}
	}
	if len(kept) == 0 {
		return
	}
	a.settings.Repositories = kept
	if a.manager != nil {
		a.manager.SetRcloneBinary(a.detectedRclone)
		a.manager.SyncProfiles(a.settings.Repositories)
	}
	a.indexer.RemoveRepo(repoID)
	if a.settings.ActiveRepoID == repoID {
		a.activateRepo(kept[0].ID)
	} else {
		a.persistSettings()
	}
}

func (a *App) confirmRemoveRepoProfileAction(repoID, repoName string) {
	if len(a.settings.Repositories) <= 1 {
		return
	}
	go func() {
		if !a.confirmDestructive(locales.RemoveFromList()+": "+repoName+"?", locales.Remove()) {
			return
		}
		a.uiUpdate(func() {
			a.removeRepoProfileFromList(repoID)
		})
	}()
}

func (a *App) activateRepo(repoID string) {
	if a.refreshCancel != nil {
		a.refreshCancel()
		a.refreshCancel = nil
	}
	a.refreshing = false
	a.refreshSlow = false
	a.refreshPhase = ""
	a.refreshSeq++
	a.snapLoadSeq++
	a.browserLoadSeq++
	a.diffLoadSeq++
	a.diffCalcSeq++
	a.snapLoading = false
	a.snapLoadSlow = false
	a.browserLoading = false
	a.browserLoadSlow = false
	a.diffSnapLoading = false
	a.diffSnapSlow = false
	a.diffLoading = false
	a.diffCalcSlow = false

	a.settings.ActiveRepoID = repoID
	a.persistSettings()
	a.forceOnboardingRepoID = ""
	a.repoActivating = false
	a.setSnapshotsSlice(nil)
	a.selectedSnapIdx = -1
	a.browserBreadcrumbs = nil
	a.setBrowserEntriesSlice(nil)
	a.diffSourceStr = ""
	a.diffSnapshots = nil
	a.diffBaseSnapID = ""
	a.diffTargetSnapID = ""
	a.diffActivePreset = 0
	a.diffActiveCalcKey = ""
	a.setDiffSummary(index.DiffSummary{})
	a.policyLoadedTarget = ""
	a.repoDescLoadedID = ""
	a.throttleLoadedID = ""
	a.maintLoadedID = ""
	a.searchDirty = true
	a.bumpState()
	bumpSig(a.snapDataRevSig)
	bumpSig(a.diffDataRevSig)
	bumpSig(a.policyDataRevSig)
	bumpSig(a.repoDataRevSig)
	bumpSig(a.searchDataRevSig)

	if a.manager == nil || repoID == "" {
		return
	}
	// Restore persisted catalog stats & search items in < 5ms from bbolt if already indexed on disk
	a.indexer.EnsureCatalogLoaded(repoID)
	seq := a.refreshSeq
	autoIndex := a.settings.AutoIndex
	a.repoActivating = true
	a.bumpState()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		cli, err := a.manager.EnsureStarted(ctx, repoID)
		a.uiUpdate(func() {
			if a.refreshSeq == seq {
				a.repoActivating = false
			}
		})
		if err != nil {
			return
		}
		a.preloadFirstSourceDefaults(ctx, repoID, cli)
		st, ok := a.manager.State(repoID)
		if ok && st.Connected() && autoIndex {
			if stats, indexed := a.indexer.Stats(repoID); !indexed || time.Since(stats.UpdatedAt) > 2*time.Minute {
				idxCtx, idxCancel := context.WithTimeout(context.Background(), 2*time.Minute)
				_ = a.indexer.IndexRepo(idxCtx, repoID, st.Profile.Name, cli)
				idxCancel()
				a.uiUpdate(func() {
					if a.refreshSeq == seq {
						a.searchDirty = true
					}
				})
			}
		}
	}()
}

// preloadFirstSourceDefaults fetches the snapshot list for the first backup source right after connecting or fast-refreshing,
// so that both Snapshot Timeline and Snapshot Diff immediately have default selections (First Source + Latest vs Previous) ready.
func (a *App) preloadFirstSourceDefaults(ctx context.Context, repoID string, cli *kopia.Client) {
	if cli == nil || repoID == "" {
		return
	}
	st, ok := a.manager.State(repoID)
	if !ok || !st.Connected() {
		return
	}
	sources := st.SourceList()
	if len(sources) == 0 {
		return
	}
	firstSrc := sources[0].Source
	firstSrcStr := firstSrc.String()
	snaps, err := a.fetchSnapshotsCoalesced(ctx, repoID, firstSrc, true)
	if err != nil {
		return
	}
	a.uiUpdate(func() {
		if a.settings.ActiveRepoID != repoID {
			return
		}
		if a.snapSourceStr == "" {
			a.snapSourceStr = firstSrcStr
			a.snapSourceSig.Set(firstSrcStr)
		}
		if len(a.snapshots) == 0 && a.snapSourceStr == firstSrcStr {
			if a.snapShowIdentical {
				a.setSnapshotsSlice(slices.Clone(snaps))
			} else {
				a.setSnapshotsSlice(filterUniqueRootSnapshots(snaps))
			}
			if len(a.snapshots) > 0 {
				a.selectedSnapIdx = 0
				a.selectedSnapIDSig.Set(a.snapshots[0].ID)
				a.openSnapshotRoot(a.snapshots[0])
			}
			bumpSig(a.snapDataRevSig)
		}
		if a.diffSourceStr == "" {
			a.diffSourceStr = firstSrcStr
			a.diffSourceSig.Set(firstSrcStr)
		}
		if len(a.diffSnapshots) == 0 && a.diffSourceStr == firstSrcStr {
			a.diffSnapshots = slices.Clone(snaps)
			if a.activeNav == navDiff {
				a.ensureDefaultDiffPair()
				a.runSnapshotDiffAsync()
			}
			bumpSig(a.diffDataRevSig)
		}
	})

	// Silently warm remaining sources (up to 6) into memory + disk cache so switching sources is 0ms instant.
	for i := 1; i < len(sources) && i < 6; i++ {
		if ctx.Err() != nil {
			return
		}
		_, _ = a.fetchSnapshotsCoalesced(ctx, repoID, sources[i].Source, true)
	}
}

// activeRefreshStatus reports whether any >=0.3s estimated slow operation is running in the current repo,
// along with a concise localized status label for the top-right toolbar (preventing <0.3s spinner flashes).
func (a *App) activeRefreshStatus(prof config.RepoProfile, st kopia.RepoSnapshotState) (bool, string) {
	if a.refreshing && (a.refreshSlow || isRemoteRepository(prof, st)) {
		if a.refreshPhase != "" {
			return true, a.refreshPhase
		}
		return true, locales.Refreshing()
	}
	if a.diffLoading && a.diffCalcSlow {
		if n := len(a.diffSummary.Entries); n > 0 {
			return true, locales.ComparingItemsFound(n)
		}
		if a.diffTargetSnapID == diffTargetLocalDir {
			return true, locales.ComparingWithLocalFolder()
		}
		return true, locales.ComparingSnapshots()
	}
	if (a.diffSnapLoading && a.diffSnapSlow) || (a.snapLoading && a.snapLoadSlow) || (a.browserLoading && a.browserLoadSlow) {
		return true, locales.LoadingSnapshots()
	}
	if prof.ID != "" {
		if idxStats, ok := a.indexer.Stats(prof.ID); ok && idxStats.Indexing && idxStats.SlowOp {
			if idxStats.ProgressDirs > 0 {
				return true, locales.IndexingDirsProgress(int(idxStats.ProgressDirs))
			}
			return true, locales.Indexing()
		}
	}
	if st.Starting {
		return true, locales.Starting()
	}
	if a.isRepoActivelyConnecting(prof, st) {
		return true, locales.ConnectingToRepository()
	}
	return false, ""
}

func (a *App) isRepoActivelyConnecting(prof config.RepoProfile, st kopia.RepoSnapshotState) bool {
	if a.manager == nil || st.Connected() || a.forceOnboardingRepoID == prof.ID || strings.TrimSpace(prof.StorageHint) == "" {
		return false
	}
	return a.repoActivating ||
		st.Starting ||
		(st.ServerRunning && st.Status == nil && st.LastError == "") ||
		(st.ServerRunning && st.Status != nil && st.Status.InitRepoTaskID != "") ||
		(st.ServerRunning && !st.Connected() && st.LastError == "")
}

func (a *App) isActiveRepoSyncingOffline(prof config.RepoProfile, st kopia.RepoSnapshotState) bool {
	return a.manager != nil && !st.Connected() && a.isRepoActivelyConnecting(prof, st)
}

func (a *App) triggerManualRefresh() {
	// If a refresh is already running, cancel its stale context and restart cleanly.
	if a.refreshCancel != nil {
		a.refreshCancel()
		a.refreshCancel = nil
	}

	// Reset form-loaded markers and invalidate mutable snapshot/policy caches synchronously at refresh start.
	a.searchDirty = true
	a.policyLoadedTarget = ""
	a.repoDescLoadedID = ""
	a.throttleLoadedID = ""
	a.maintLoadedID = ""
	a.settings.Repositories = config.DiscoverProfiles(a.settings.Repositories, a.settings.EffectiveConfigDir())
	a.syncIPCSettings()
	if a.manager != nil {
		a.manager.SetRcloneBinary(a.detectedRclone)
		a.manager.SyncProfiles(a.settings.Repositories)
	}

	repoID := a.settings.ActiveRepoID
	a.invalidateRepoSnapshotsCache(repoID)
	a.invalidateRepoPolicyCache(repoID)
	if a.manager == nil || repoID == "" {
		if a.activeNav == navDiff {
			a.runSnapshotDiffAsync()
		}
		a.toast(locales.Refreshed(), false)
		return
	}

	a.refreshSeq++
	seq := a.refreshSeq
	activeNav := a.activeNav
	selectedTaskID := a.selectedTaskID
	autoIndex := a.settings.AutoIndex
	prof, st := a.activeRepoState()
	a.refreshing = true
	a.refreshSlow = a.estimateManualRefreshSlow(prof, st, autoIndex || activeNav == navSearch)
	a.refreshPhase = locales.Refreshing()
	a.bumpState()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	a.refreshCancel = cancel

	go func() {
		defer cancel()
		defer a.uiUpdate(func() {
			if a.refreshSeq == seq {
				a.refreshing = false
				a.refreshSlow = false
				a.refreshPhase = ""
				a.refreshCancel = nil
			}
		})

		cli, err := a.manager.EnsureStarted(ctx, repoID)
		if err != nil {
			if ctx.Err() == nil {
				a.toast(err.Error(), true)
			}
			return
		}

		// Phase 1 (Fast <100ms): Refresh local Kopia server state and reload active view once before remote blob sync.
		a.manager.RefreshRepo(ctx, repoID, false)
		if ctx.Err() != nil {
			return
		}
		a.preloadFirstSourceDefaults(ctx, repoID, cli)
		a.uiUpdate(func() {
			if a.refreshSeq != seq || a.settings.ActiveRepoID != repoID {
				return
			}
			if a.activeNav == navSnapshots {
				a.reloadSnapshotsAsync()
			} else if a.activeNav == navDiff {
				a.reloadDiffSnapshotsAsync()
			}
		})

		if activeNav == navTasks && selectedTaskID != "" {
			if logs, err := cli.GetTaskLogs(ctx, selectedTaskID); err == nil {
				a.uiUpdate(func() {
					if a.refreshSeq == seq && a.selectedTaskID == selectedTaskID {
						a.selectedTaskLogs = logs
					}
				})
			}
		}

		// Phase 2: Sync repository index blobs from storage & refresh maintenance/stats if needed
		prevSnapMarker := ""
		if stBefore, ok := a.manager.State(repoID); ok {
			for _, s := range stBefore.SourceList() {
				if s.LastSnapshot != nil {
					prevSnapMarker += s.Source.String() + ":" + s.LastSnapshot.ID + ";"
				}
			}
		}
		a.uiUpdate(func() {
			if a.refreshSeq == seq {
				a.refreshPhase = locales.SyncingRepository()
			}
		})
		_ = cli.SyncRepo(ctx)
		if ctx.Err() != nil {
			return
		}
		a.manager.RefreshRepo(ctx, repoID, activeNav == navRepo)
		if ctx.Err() != nil {
			return
		}
		nextSnapMarker := ""
		if stAfter, ok := a.manager.State(repoID); ok {
			for _, s := range stAfter.SourceList() {
				if s.LastSnapshot != nil {
					nextSnapMarker += s.Source.String() + ":" + s.LastSnapshot.ID + ";"
				}
			}
		}

		// Only trigger a second view reload if remote blob sync actually discovered new snapshots!
		if nextSnapMarker != prevSnapMarker {
			a.invalidateRepoSnapshotsCache(repoID)
			a.uiUpdate(func() {
				if a.refreshSeq != seq || a.settings.ActiveRepoID != repoID {
					return
				}
				if a.activeNav == navSnapshots {
					a.reloadSnapshotsAsync()
				} else if a.activeNav == navDiff {
					a.reloadDiffSnapshotsAsync()
				}
			})
		}

		// Phase 3: Incrementally sync Global Search DAG index (cached directory OIDs are skipped in O(1))
		if autoIndex || activeNav == navSearch {
			a.uiUpdate(func() {
				if a.refreshSeq == seq {
					a.refreshPhase = locales.Indexing()
				}
			})
			_ = a.indexer.IndexRepo(ctx, repoID, prof.Name, cli)
			a.uiUpdate(func() {
				if a.refreshSeq == seq {
					a.searchDirty = true
				}
			})
		}

		if ctx.Err() == nil {
			a.toast(locales.Refreshed(), false)
		}
	}()
}

type routeState struct {
	nav    string
	repoID string
	mode   string
}

// View builds the Mygopia 1.0 retained reactive interface.
func (a *App) View() {
	c := ui.Current()
	a.uiCtxAtom.Store(c)
	ui.OnCleanup(func() {
		a.uiCtxAtom.CompareAndSwap(c, nil)
	})

	// Reactive DPI / accessibility / user scale zoom
	ui.Effect(func() {
		scale := a.uiScaleSig.Get()
		bounds := a.displayBoundsSig.Get()
		textScale := c.Preferences().TextScale
		c.SetZoom(ComputeEffectiveZoom(scale, bounds.Width, bounds.Height, textScale))
	})

	// Reactive Light / Dark / System theme + Accent color
	ui.Effect(func() {
		mode := a.themeModeSig.Get()
		acc := a.accentSig.Get()
		light := buildAppTheme(false, acc)
		dark := buildAppTheme(true, acc)
		switch mode {
		case config.ThemeDark:
			c.SetTheme(dark)
		case config.ThemeLight:
			c.SetTheme(light)
		default:
			c.SetThemes(light, dark)
		}
	})

	// Drain any pending toast queued before mount, then watch future toasts.
	if a.pendingToast != "" {
		msg, isErr := a.pendingToast, a.pendingToastErr
		a.pendingToast = ""
		a.pendingToastErr = false
		if isErr {
			c.AddToast(ui.Toast{Title: msg, Type: "error", Timeout: 5 * time.Second})
		} else {
			c.Toast(msg)
		}
	}
	watchChange(a.toastSig.Get, func(ev, _ toastEvent) {
		if ev.Msg == "" {
			return
		}
		a.pendingToast = ""
		a.pendingToastErr = false
		if ev.IsErr {
			c.AddToast(ui.Toast{Title: ev.Msg, Type: "error", Timeout: 5 * time.Second})
		} else {
			c.Toast(ev.Msg)
		}
	})

	// Persist sidebar custom width when user drags the splitter.
	watchChange(a.sidebarLiveWidthSig.Get, func(w, _ float32) {
		if a.sidebarCollapsedSig.Peek() {
			return
		}
		adaptiveW := a.adaptiveSidebarWidth()
		var newCustom float32
		if math.Abs(float64(w-adaptiveW)) < 1.5 {
			newCustom = 0
		} else {
			newCustom = min(max(w, config.SidebarMinWidth), config.SidebarMaxWidth)
		}
		a.sidebarLiveWidth = w
		a.lastSidebarWidth = w
		if a.settings.SidebarCustomWidth != newCustom {
			a.settings.SidebarCustomWidth = newCustom
			a.persistSettings()
		}
	})

	// Global keyboard shortcuts
	ui.Shortcut(ui.Cmd, ui.KeyB, func() {
		a.toggleSidebarCollapsed()
	})
	ui.Shortcut(ui.Cmd, ui.Key1, func() {
		a.switchNavTo(navBackups)
	})
	ui.Shortcut(ui.Cmd, ui.Key2, func() {
		a.switchNavTo(navSnapshots)
	})
	focusSearch := func() {
		a.switchNavTo(navSearch)
		a.focusSearchNextFrame = true
		bumpSig(a.searchFocusSeqSig)
	}
	ui.Shortcut(ui.Cmd, ui.Key3, focusSearch)
	ui.Shortcut(ui.Cmd, ui.KeyF, focusSearch)
	ui.Shortcut(ui.Cmd, ui.KeyK, func() {
		a.openCommandPalette()
	})
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyP, func() {
		a.openCommandPalette()
	})
	ui.Shortcut(ui.Cmd, ui.Key4, func() {
		a.switchNavTo(navDiff)
	})
	ui.Shortcut(ui.Cmd, ui.Key5, func() {
		a.switchNavTo(navPolicies)
	})
	ui.Shortcut(ui.Cmd, ui.Key6, func() {
		a.switchNavTo(navTasks)
	})
	ui.Shortcut(ui.Cmd, ui.Key7, func() {
		a.switchNavTo(navRepo)
	})
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() {
		a.switchNavTo(navSettings)
	})
	ui.Shortcut(ui.Cmd, ui.KeyR, func() {
		a.triggerManualRefresh()
	})
	ui.Shortcut(ui.Cmd, ui.KeyEqual, func() {
		a.stepUIScale(1)
	})
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyEqual, func() {
		a.stepUIScale(1)
	})
	ui.Shortcut(ui.Cmd, ui.KeyMinus, func() {
		a.stepUIScale(-1)
	})
	ui.Shortcut(ui.Cmd, ui.Key0, func() {
		a.stepUIScale(0)
	})

	p := paletteOf()
	c.SetMenuPresentation(ui.PopoverMenus)
	c.Root().Style(style.Background(p.canvas))

	ui.DynamicOn(a.langSig.Get, func(_ string) {
		ui.Show(a.sidebarCollapsedSig, a.renderCollapsedShell, func() {
			adaptiveW := a.adaptiveSidebarWidth()
			initW := adaptiveW
			if a.settings.SidebarCustomWidth > 0 {
				initW = min(max(a.settings.SidebarCustomWidth, config.SidebarMinWidth), config.SidebarMaxWidth)
			}
			a.sidebarLiveWidth = initW
			a.lastSidebarWidth = initW
			if a.sidebarLiveWidthSig.Peek() != initW {
				targetW := initW
				c.Post(func() {
					a.sidebarLiveWidthSig.Set(targetW)
				})
			}
			ui.Split(a.sidebarLiveWidthSig, func() {
				a.renderSidebar()
			}, func() {
				a.renderMainPane()
			}).Reset(adaptiveW).
				Limits(ui.SplitLimits{FirstMin: config.SidebarMinWidth, FirstMax: config.SidebarMaxWidth}).
				Style(style.Width(style.Fill), style.Height(style.Fill))
		})

		// Shared Modals & Command Palette
		a.renderConnectModal()
		a.renderAddSourceModal()
		a.renderSnapshotModals()
		a.renderPolicyModals()
		a.renderCommandPalette()
	})
}

func (a *App) toggleSidebarCollapsed() {
	a.settings.SidebarCollapsed = !a.settings.SidebarCollapsed
	a.sidebarCollapsedSig.Set(a.settings.SidebarCollapsed)
	a.persistSettings()
}

func (a *App) switchNavTo(nav string) {
	if a.activeNav == nav {
		return
	}
	a.activeNav = nav
	a.activeNavSig.Set(nav)
	if nav == navSnapshots && len(a.snapshots) == 0 {
		a.reloadSnapshotsAsync()
	}
	if nav == navDiff && len(a.diffSnapshots) == 0 {
		a.reloadDiffSnapshotsAsync()
	}
	if nav == navRepo && a.manager != nil && a.settings.ActiveRepoID != "" {
		go a.manager.RefreshMaintenanceAndStats(context.Background(), a.settings.ActiveRepoID)
	}
}

func allSectionTitles() []string {
	return []string{
		locales.NavBackups(),
		locales.NavSnapshots(),
		locales.NavSearch(),
		locales.NavSnapshotDiff(),
		locales.NavPolicies(),
		locales.NavTasksLogs(),
		locales.NavRepository(),
		locales.NavSettings(),
	}
}

// sectionTitleSlotWidth computes a constant pixel-exact slot width for the top toolbar's
// section title across all 8 views in the active language, preventing horizontal jitter
// of the adjacent repository name & status badge when switching tabs.
func sectionTitleSlotWidth() float32 {
	var maxW float32 = 64
	titleStyle := style.Of(style.FontSize(15), style.FontWeight(600))
	for _, title := range allSectionTitles() {
		w := ui.ShapeText(title, titleStyle, 0).Width
		if w > maxW {
			maxW = w
		}
	}
	return float32(math.Ceil(float64(maxW))) + 4
}

func modShortcutHint(key string) string {
	if runtime.GOOS == "darwin" {
		return " (⌘" + key + ")"
	}
	return " (Ctrl+" + key + ")"
}

func (a *App) adaptiveSidebarWidth() float32 {
	w := float32(162)
	navStyle := style.Of(style.FontSize(13), style.FontWeight(500))
	for _, title := range allSectionTitles() {
		tw := ui.ShapeText(title, navStyle, 0).Width
		need := tw + 74 // 8 left pad + 36 icon slot + label + optional badge + 10 right pad
		if need > w {
			w = need
		}
	}
	prof, _ := a.activeRepoState()
	if prof.Name != "" {
		tw := ui.ShapeText(prof.Name, style.Of(style.FontSize(12.5), style.FontWeight(600)), 0).Width
		need := tw + 108 // 8 pad + 36 icon + name + gap + chevron + pad + gap + 30 [+] btn + 8 pad
		if need > w {
			w = min(need, 216)
		}
	}
	return min(max(float32(math.Ceil(float64(w))), config.SidebarMinWidth), 240)
}

func (a *App) renderSidebar() {
	c := ui.Current()
	p := paletteOf()

	ui.Column().
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.sidebarBg), style.BorderWidth(0), style.BorderColor(p.border)).
		Children(func() {
			// Window traffic-light aligned header row (matches main toolbar midline & divider)
			ui.Row().
				Style(
					style.NoShrink(true),
					style.Align(style.Center),
					style.Dynamic(func() style.Attr {
						bar := c.TitleBar().Get()
						leftPad := float32(12)
						if bar.Left > 0 {
							leftPad = bar.Left + 8
						}
						return style.Of(style.Height(topBarHeight()), style.Padding(0, 10, 0, leftPad))
					}),
				).
				DragWindow().
				Children(func() {
					ui.Text("Mygopia").Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(p.text), style.SingleLine(true))
					ui.Spacer()
				})

			ui.Box().Style(style.Height(1), style.Background(p.border), style.NoShrink(true))

			a.renderSidebarNavBody(false)
		})
}

func (a *App) renderCollapsedShell() {
	p := paletteOf()

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.canvas)).Children(func() {
		a.renderTopToolbar(true)
		ui.Box().Style(style.Height(1), style.Background(p.border), style.NoShrink(true))
		ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
			a.renderSidebarNavBody(true)
			ui.Box().Style(style.Width(1), style.Background(p.border), style.NoShrink(true))
			a.renderRouteBody()
		})
	})
}

// renderSidebarNavBody renders both the expanded sidebar body and the collapsed 52px icon rail
// using an identical vertical & horizontal grid (Padding(10, 8), Gap(6), 36x36 left icon slots),
// guaranteeing 0.0px icon position shift when toggling collapsed/expanded and pinning Settings to the bottom.
func (a *App) renderSidebarNavBody(collapsed bool) {
	p := paletteOf()

	colStyle := style.Of(style.Background(p.sidebarBg), style.Padding(10, 8), style.Gap(6), style.Align(style.Stretch))
	if collapsed {
		colStyle = style.Of(colStyle, style.Width(sidebarRailWidth), style.NoShrink(true))
	} else {
		colStyle = style.Of(colStyle, style.Grow(1), style.MinHeight(0))
	}

	ui.Column().Style(colStyle).Children(func() {
		// 1. Active Repository Switcher Row (Height 36, 36x36 icon slot at X=8)
		repoTipFn := func() string {
			a.stateRev.Get()
			prof, _ := a.activeRepoState()
			if prof.Name != "" && prof.StorageHint != "" {
				return prof.Name + " · " + prof.StorageHint
			}
			if prof.Name != "" {
				return prof.Name
			}
			return locales.Repositories()
		}

		attachRepoMenus := func(btn ui.Element) {
			btn.Menu(func(m *ui.Menu) {
				prof, _ := a.activeRepoState()
				for _, rp := range a.settings.Repositories {
					repoItem := rp
					isCurrent := repoItem.ID == a.settings.ActiveRepoID
					m.Item(repoItem.Name).ID(repoItem.ID).Checked(isCurrent).OnClick(func() {
						if !isCurrent {
							a.activateRepo(repoItem.ID)
						}
					})
				}
				if len(a.settings.Repositories) > 0 {
					m.Separator()
				}
				if prof.ID != "" {
					m.Item(locales.EditRepositoryConfig()).OnClick(func() {
						a.openEditRepoWizard(prof)
					})
				}
				m.Item(locales.AddRepository()).OnClick(func() {
					a.openConnectWizard(true)
				})
				if len(a.settings.Repositories) > 1 && prof.ID != "" {
					m.Separator()
					m.Item(locales.RemoveFromList()).OnClick(func() {
						a.confirmRemoveRepoProfileAction(prof.ID, prof.Name)
					})
				}
			})
			btn.ContextMenu(func(m *ui.Menu) {
				prof, _ := a.activeRepoState()
				if prof.ID != "" {
					m.Item(locales.EditRepositoryConfig()).OnClick(func() {
						a.openEditRepoWizard(prof)
					})
				}
				if len(a.settings.Repositories) > 1 && prof.ID != "" {
					m.Separator()
					m.Item(locales.RemoveFromList()).OnClick(func() {
						a.confirmRemoveRepoProfileAction(prof.ID, prof.Name)
					})
				}
			})
		}

		renderRepoIconSlot := func() {
			ui.Row().Style(style.Width(36), style.Height(36), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Icon(iconRepo).Key("sidebar-icon-repo-top").Style(style.FontSize(16.5), style.TextColor(p.muted))
				ui.Box().Style(
					style.Position(style.Absolute), style.Right(6), style.Bottom(6), style.Width(6), style.Height(6), style.Radius(99),
					style.Background(func() style.Color {
						a.stateRev.Get()
						prof, activeState := a.activeRepoState()
						if activeState.Connected() {
							return style.Palette.Success
						}
						if activeState.Starting || a.isRepoActivelyConnecting(prof, activeState) {
							return style.Palette.Warning
						}
						return p.muted
					}),
				)
			})
		}

		if collapsed {
			repoBtn := ui.ButtonBase().Key("sidebar-repo-switcher").
				Style(
					style.Height(36), style.NoShrink(true), style.Padding(0), style.Radius(8), style.Align(style.Center),
					style.Background(style.Transparent),
					style.Hover(style.Background(style.Palette.SurfaceHover)),
				).
				Label(locales.Repositories()).
				Tooltip(repoTipFn).TooltipPlacement(ui.Placement{Side: ui.SideRight, Offset: 6})
			repoBtn.Children(renderRepoIconSlot)
			attachRepoMenus(repoBtn)
		} else {
			ui.Row().Style(style.Height(36), style.NoShrink(true), style.Align(style.Center), style.Gap(4)).Children(func() {
				repoBtn := ui.ButtonBase().Key("sidebar-repo-switcher").
					Style(
						style.Grow(1), style.MinWidth(0), style.Height(36), style.Padding(0), style.Radius(8), style.Align(style.Center),
						style.Background(p.cardBg), style.BorderWidth(1), style.BorderColor(p.border),
						style.Hover(style.Background(style.Palette.SurfaceHover)),
					).
					Label(locales.Repositories()).
					Tooltip(repoTipFn).TooltipPlacement(ui.Placement{Side: ui.SideBottom, Offset: 6})
				repoBtn.Children(func() {
					renderRepoIconSlot()
					ui.Text(func() string {
						a.stateRev.Get()
						prof, _ := a.activeRepoState()
						if prof.Name == "" {
							return locales.Repositories()
						}
						return prof.Name
					}).Style(style.FontSize(12.5), style.FontWeight(600), style.Grow(1), style.SingleLine(true))
					ui.Box().Style(style.Width(4), style.NoShrink(true))
					ui.Icon(iconChevronDown).Style(style.FontSize(13.5), style.TextColor(p.muted), style.NoShrink(true))
					ui.Box().Style(style.Width(8), style.NoShrink(true))
				})
				attachRepoMenus(repoBtn)

				addRepoBtn := ui.Button("").
					Label(locales.AddRepository()).
					Style(style.Width(30), style.Height(30), style.NoShrink(true), style.Padding(0), style.Radius(7)).
					Children(func() {
						ui.Icon(iconPlus).Style(style.FontSize(13))
					})
				tooltipBelow(addRepoBtn, locales.AddRepository())
				addRepoBtn.OnClick(func() {
					a.openConnectWizard(true)
				})
			})
		}

		// 2. Top Divider (identical vertical footprint in both collapsed & expanded states)
		ui.Box().Style(style.Height(1), style.Margin(2, 4), style.Background(p.borderSoft), style.NoShrink(true))

		// 3. Shared Navigation Item Row Builder (Height 36, 36x36 left icon slot at X=8)
		navItem := func(navID string, icon *ui.SVG, label string, badgeFn func() string, badgeAccent bool) {
			isChosen := func() bool { return a.activeNavSig.Get() == navID }
			btn := ui.ButtonBase().Key("nav-"+navID).
				Style(
					style.Height(36), style.NoShrink(true), style.Padding(0), style.Radius(8), style.Align(style.Center),
					style.Background(style.Transparent),
					style.Hover(style.Background(style.Palette.SurfaceHover)),
					style.When(isChosen, style.Background(style.Palette.SurfacePressed)),
				).
				Label(label)
			if collapsed {
				tooltipRight(btn, label)
			}
			btn.Children(func() {
				ui.Row().Style(style.Width(36), style.Height(36), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Icon(icon).Key("nav-icon-"+navID).Style(style.FontSize(16.5), style.TextColor(p.accent))
					if collapsed && badgeAccent && badgeFn != nil {
						ui.Show(func() bool { return badgeFn() != "" }, func() {
							ui.Box().Style(style.Position(style.Absolute), style.Right(6), style.Top(6), style.Width(6), style.Height(6), style.Radius(99), style.Background(style.Palette.Accent))
						})
					}
				})
				if !collapsed {
					ui.Text(label).Style(
						style.FontSize(13), style.FontWeight(500), style.TextColor(p.text), style.Grow(1), style.SingleLine(true),
						style.When(isChosen, style.FontWeight(600)),
					)
					if badgeFn != nil {
						ui.Show(func() bool { return badgeFn() != "" }, func() {
							pillBadge(badgeFn, badgeAccent)
						})
					}
					ui.Box().Style(style.Width(10), style.NoShrink(true))
				}
			})
			btn.OnClick(func() {
				a.switchNavTo(navID)
			})
		}

		srcBadgeFn := func() string {
			a.stateRev.Get()
			_, st := a.activeRepoState()
			if n := len(st.SourceList()); n > 0 {
				return intToStr(n)
			}
			return ""
		}
		taskBadgeFn := func() string {
			a.stateRev.Get()
			_, st := a.activeRepoState()
			if active := st.ActiveTaskCount(); active > 0 {
				return intToStr(active)
			}
			return ""
		}

		navItem(navBackups, iconBackups, locales.NavBackups(), srcBadgeFn, false)
		navItem(navSnapshots, iconSnapshots, locales.NavSnapshots(), nil, false)
		navItem(navSearch, iconSearch, locales.NavSearch(), nil, false)
		navItem(navDiff, iconDiff, locales.NavSnapshotDiff(), nil, false)
		navItem(navPolicies, iconPolicies, locales.NavPolicies(), nil, false)
		navItem(navTasks, iconTasks, locales.NavTasksLogs(), taskBadgeFn, true)
		navItem(navRepo, iconRepo, locales.NavRepository(), nil, false)

		// 4. Flexible Spacer + Bottom Divider + Bottom-Pinned Settings (identical in both states)
		ui.Spacer()
		ui.Box().Style(style.Height(1), style.Margin(2, 4), style.Background(p.borderSoft), style.NoShrink(true))
		navItem(navSettings, iconSettings, locales.NavSettings(), nil, false)
	})
}

func (a *App) renderMainPane() {
	p := paletteOf()

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.canvas)).Children(func() {
		a.renderTopToolbar(false)
		ui.Box().Style(style.Height(1), style.Background(p.border), style.NoShrink(true))
		a.renderRouteBody()
	})
}

func (a *App) renderTopToolbar(fullWindowSpan bool) {
	c := ui.Current()
	p := paletteOf()

	ui.Row().
		Style(
			style.NoShrink(true),
			style.Gap(10),
			style.Align(style.Center),
			style.Background(p.canvas),
			style.Dynamic(func() style.Attr {
				bar := c.TitleBar().Get()
				leftPad := float32(14)
				if fullWindowSpan && bar.Left > 0 {
					leftPad = bar.Left + 10
				}
				rightPad := float32(14)
				if bar.Right > 0 {
					rightPad = bar.Right + 10
				}
				return style.Of(style.Height(topBarHeight()), style.Padding(0, rightPad, 0, leftPad))
			}),
		).
		DragWindow().
		Children(func() {
			toggleBtn := ui.Button("").
				Label(locales.ToggleSidebar()).
				Tooltip(func() string {
					if a.sidebarCollapsedSig.Get() {
						return locales.ExpandSidebar() + modShortcutHint("B")
					}
					return locales.CollapseSidebar() + modShortcutHint("B")
				}).
				TooltipPlacement(ui.Placement{Side: ui.SideBottom, Offset: 6}).
				Style(style.Padding(5, 7)).
				Children(func() {
					ui.Icon(iconSidebar).Style(style.FontSize(15))
				})
			toggleBtn.OnClick(func() {
				a.toggleSidebarCollapsed()
			})

			ui.Row().Style(style.Width(sectionTitleSlotWidth()), style.NoShrink(true), style.Align(style.Center)).Children(func() {
				ui.Text(func() string {
					a.activeNavSig.Get()
					return a.currentSectionTitle()
				}).Style(style.FontSize(15), style.FontWeight(600), style.SingleLine(true))
			})

			ui.Dynamic(func() {
				a.stateRev.Get()
				prof, st := a.activeRepoState()
				if prof.Name != "" {
					ui.Text("·").Style(style.TextColor(p.muted))
					ui.Text(prof.Name).Style(style.FontSize(12.5), style.TextColor(p.muted), style.SingleLine(true))
				}
				if st.Starting {
					statusPill(locales.Starting(), style.Palette.Warning, p.warningSoft)
				} else if a.isRepoActivelyConnecting(prof, st) {
					statusPill(locales.ConnectingToRepository(), style.Palette.Warning, p.warningSoft)
				} else if st.Connected() {
					statusPill(locales.Connected(), style.Palette.Success, p.successSoft)
				} else if a.manager != nil {
					statusPill(locales.Disconnected(), p.muted, p.subtleBg)
				}
			})

			ui.Spacer()

			ui.Dynamic(func() {
				a.refreshRevSig.Get()
				a.stateRev.Get()
				prof, st := a.activeRepoState()
				spinning, spinStatus := a.activeRefreshStatus(prof, st)
				if spinning && spinStatus != "" && spinStatus != locales.ConnectingToRepository() {
					statusPill(spinStatus, style.Palette.Accent, p.accentSoft)
				}
			})

			isSpinning := ui.NewMemo(func() bool {
				a.refreshRevSig.Get()
				a.stateRev.Get()
				prof, st := a.activeRepoState()
				spinning, _ := a.activeRefreshStatus(prof, st)
				return spinning
			})

			cmdHint := "⌘K"
			if runtime.GOOS != "darwin" {
				cmdHint = "Ctrl+K"
			}
			cmdBtn := ui.Button("").Key("toolbar-cmd-btn").
				Label(locales.CommandPalette()).
				Tooltip(locales.CommandPalette() + modShortcutHint("K")).
				TooltipPlacement(ui.Placement{Side: ui.SideBottom, Offset: 6}).
				Style(style.Padding(4, 8, 5, 8), style.Gap(5), style.Align(style.Center)).
				Children(func() {
					ui.Icon(iconSearch).Style(style.FontSize(12.5), style.TextColor(p.muted))
					ui.Text(cmdHint).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(p.muted), style.SingleLine(true))
				})
			cmdBtn.OnClick(func() {
				a.openCommandPalette()
			})

			refreshBtn := ui.Button("").Key("toolbar-refresh-btn").
				Label(locales.Refresh()).
				Tooltip(func() string {
					a.refreshRevSig.Get()
					a.stateRev.Get()
					prof, st := a.activeRepoState()
					spinning, spinStatus := a.activeRefreshStatus(prof, st)
					if spinning && spinStatus != "" {
						return spinStatus + modShortcutHint("R")
					}
					return locales.Refresh() + modShortcutHint("R")
				}).
				TooltipPlacement(ui.Placement{Side: ui.SideBottom, Offset: 6}).
				Style(style.Padding(5, 7))
			refreshBtn.Children(func() {
				ui.Show(isSpinning, func() {
					spinLoop := ui.Loop(850*time.Millisecond, ui.Linear)
					ui.Icon(iconRefresh).Key("toolbar-refresh-icon").Style(
						style.FontSize(14),
						style.TextColor(style.Palette.Accent),
						style.Dynamic(func() style.Attr {
							return style.Rotate(spinLoop.Get() * 360)
						}),
					)
				}, func() {
					ui.Icon(iconRefresh).Key("toolbar-refresh-icon").Style(style.FontSize(14))
				})
			})
			refreshBtn.OnClick(func() {
				a.triggerManualRefresh()
			})
		})
}

func (a *App) renderRouteBody() {
	routeMemo := ui.NewMemo(func() routeState {
		nav := a.activeNavSig.Get()
		a.stateRev.Get()
		prof, st := a.activeRepoState()
		switch nav {
		case navSettings:
			return routeState{nav: nav, mode: "settings"}
		case navSearch:
			return routeState{nav: nav, repoID: prof.ID, mode: "search"}
		case navTasks:
			return routeState{nav: nav, repoID: prof.ID, mode: "tasks"}
		default:
			if !st.Connected() && a.manager != nil {
				if a.isRepoActivelyConnecting(prof, st) {
					return routeState{nav: nav, repoID: prof.ID, mode: "connected"}
				}
				if strings.TrimSpace(prof.StorageHint) != "" && a.forceOnboardingRepoID != prof.ID {
					return routeState{nav: nav, repoID: prof.ID, mode: "connecting"}
				}
				return routeState{nav: nav, repoID: prof.ID, mode: "onboarding"}
			}
			return routeState{nav: nav, repoID: prof.ID, mode: "connected"}
		}
	})

	isSyncingOfflineMemo := ui.NewMemo(func() bool {
		a.stateRev.Get()
		prof, st := a.activeRepoState()
		return a.isActiveRepoSyncingOffline(prof, st)
	})

	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
		// Non-intrusive macOS Full Disk Access guidance strip (only when missing and not dismissed)
		if runtime.GOOS == "darwin" {
			ui.Show(func() bool {
				return !a.fdaGrantedSig.Get() && !a.fdaDismissedSig.Get()
			}, func() {
				p := paletteOf()
				ui.Row().Key("fda-banner").Style(
					style.Align(style.Center), style.Wrap(true), style.Gap(8),
					style.Padding(7, 16), style.Background(p.warningSoft),
					style.NoShrink(true),
				).Children(func() {
					ui.Icon(iconRepo).Style(style.FontSize(13.5), style.TextColor(style.Palette.Warning), style.NoShrink(true))
					ui.Text(locales.FdaBannerMessage()).Style(style.FontSize(12), style.TextColor(p.text), style.Grow(1), style.MinWidth(220))
					ui.Row().Style(style.Align(style.Center), style.Gap(6), style.NoShrink(true)).Children(func() {
						compactPrimaryButton(locales.OpenSystemSettings()).OnClick(func() {
							openFullDiskAccessSettings()
						})
						compactButton(locales.RecheckPermission()).OnClick(func() {
							granted := checkFullDiskAccess()
							a.fdaGrantedSig.Set(granted)
							if granted {
								a.toast(locales.FullDiskAccess()+": "+locales.FdaGranted(), false)
							}
						})
						compactButton(locales.DontAskAgain()).OnClick(func() {
							a.settings.DismissFDAPrompt = true
							a.persistSettings()
							a.fdaDismissedSig.Set(true)
						})
					})
				})
				ui.Box().Style(style.Height(1), style.Background(p.border), style.NoShrink(true))
			})
		}

		ui.DynamicOn(routeMemo.Get, func(rs routeState) {
			switch rs.mode {
			case "settings":
				a.renderSettingsView()
			case "search":
				a.renderSearchView()
			case "tasks":
				a.renderTasksView()
			case "connecting":
				a.renderRepoConnecting()
			case "onboarding":
				a.renderRepoOnboarding()
			default:
				switch rs.nav {
				case navBackups:
					a.renderBackupsView()
				case navSnapshots:
					ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.When(isSyncingOfflineMemo.Get, style.Opacity(0.55))).Children(func() {
						a.renderSnapshotsView()
					})
				case navDiff:
					ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.When(isSyncingOfflineMemo.Get, style.Opacity(0.55))).Children(func() {
						a.renderDiffView()
					})
				case navPolicies:
					ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.When(isSyncingOfflineMemo.Get, style.Opacity(0.55))).Children(func() {
						a.renderPoliciesView()
					})
				case navRepo:
					ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.When(isSyncingOfflineMemo.Get, style.Opacity(0.55))).Children(func() {
						a.renderRepoView()
					})
				default:
					a.renderBackupsView()
				}
			}
		})
	})
}

func (a *App) currentSectionTitle() string {
	switch a.activeNav {
	case navBackups:
		return locales.NavBackups()
	case navSnapshots:
		return locales.NavSnapshots()
	case navSearch:
		return locales.NavSearch()
	case navDiff:
		return locales.NavSnapshotDiff()
	case navPolicies:
		return locales.NavPolicies()
	case navTasks:
		return locales.NavTasksLogs()
	case navRepo:
		return locales.NavRepository()
	case navSettings:
		return locales.NavSettings()
	default:
		return "Mygopia"
	}
}

func shortenMiddle(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes || maxRunes < 8 {
		return s
	}
	half := (maxRunes - 1) / 2
	return string(r[:half]) + "…" + string(r[len(r)-half:])
}

func intToStr(n int) string {
	return strconv.Itoa(n)
}

func trimLines(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(line)
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}
