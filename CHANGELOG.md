# Changelog

All notable changes to **Mygopia** are documented in this file.

## [0.4.1] - 2026-12-16

### Added
- **Edit Repository Configuration Modal (`internal/app/view_connect.go`, `internal/app/app.go`, `internal/app/command_palette.go`)**:
  - Added **Edit Configuration…** entry points in the sidebar repository switcher menu/context menu, connecting/error card, Repository Overview card, and `⌘K` Command Palette across all 7 locales.
  - Pre-fills existing repository settings (name, storage provider, URL, bucket/path, credentials, Rclone/SFTP options, description, read-only flag) directly from Kopia's `.config` file.
  - Supports **Save Name Only** (instant rename without re-entering repository password or disconnecting) and **Save & Reconnect** with automatic `.mygopia.bak` config backup and rollback on connection errors.

### Changed
- **Full-Width Sidebar Repository Switcher & Aligned Dropdown (`internal/app/app.go`)**: Removed the redundant `+` button beside the sidebar repository switcher so the repository button fills the sidebar width and its dropdown menu aligns pixel-for-pixel with the button width (dynamically tracking sidebar resizes).
- **Parallel Multi-Repository Polling & Faster Initial Connect (`internal/kopia/manager.go`)**: Switched background repository polling to per-repository concurrent goroutines, parallelized per-refresh Kopia API calls (`ListTasks`, `SupportedAlgorithms`, `ListSources`, `ListPolicies`, `ListMounts`), and added a fast `400ms` initial connect watcher so one slow remote backend never stalls another.

### Fixed
- **Live Repository Sync Between GUI, Disk, and MCP Sessions (`internal/service/service.go`, `internal/app/`)**: Routed all GUI settings persistence through `persistSettings()` / `syncIPCSettings()`, added `settings.json` mtime change detection and live `repository*.config` auto-discovery in `service.Service`, and bumped GUI `stateRev` on MCP-initiated settings updates.
- **Kopia Server Startup Crash Detection & Recovery (`internal/kopia/server.go`, `internal/kopia/manager.go`, `internal/app/app.go`, `internal/app/view_connect.go`)**:
  - Fixed `ServerRunner.Start` dropping `waitErr` during startup (`kopia server exited during startup: %!w(<nil>)`), added panic/error summary line extraction (`pickErrorSummaryLine`), and added automatic short-backoff startup/post-ready crash recovery retries (protecting against transient LAN WebDAV / upstream `gowebdav` crashes).
  - Guarded `isRepoActivelyConnecting` with `st.ServerRunning` and wired `ServerRunner.SetOnExit` so crashed Kopia servers never leave the UI stuck on "Connecting to repository…", and moved the Retry button's `StopRepo` call off the main UI thread.

## [0.4.0] - 2026-12-16

### Added
- **Single-Binary CLI & Shared Service / Local IPC (`internal/service/`, `internal/cli/`, `cmd/mygopia/main.go`)**:
  - Run `mygopia` with no arguments to open the desktop GUI, or pass subcommands (`status`, `repo`, `source`, `backup`, `snapshot`, `restore`, `policy`, `search`, `diff`, `task`, `maintenance`, `config`, `mcp`) with optional `--json`, `--repo`, and `--data-dir`.
  - Automatically attaches to the running desktop GUI over a single-user local IPC channel (0700/0600 Unix domain socket on macOS/Linux; 256-bit bearer-token loopback on Windows) with auto-redial and seamless headless fallback when the GUI is closed.
  - Homebrew Cask now exports the `mygopia` CLI binary directly into `PATH`.
- **Official MCP Server & Bundled Agent Skill (`internal/mcp/`, `skills/mygopia/SKILL.md`, `internal/app/view_tasks_repo_settings.go`)**:
  - Powered by the official Model Context Protocol Go SDK (`github.com/modelcontextprotocol/go-sdk/mcp` `v1.9.1`) over stdio (`mygopia mcp`, optional `--read-only`).
  - Exposes 33 tools, 3 resources (`mygopia://status`, `mygopia://repos`, `mygopia://settings`), and 3 confirmation-gated operational prompts (`backup_health_check`, `safe_restore_workflow`, `configure_backup_policy`).
  - Added an **AI / MCP & CLI Integration** card in Settings with a Full / Read-Only mode toggle, detected CLI path copy, and one-click MCP JSON config copy.
- **Command Palette (`⌘K` / `⌘⇧P`) with Instant Global Search (`internal/app/command_palette.go`)**:
  - Fuzzy-search views, actions, repository switches, and live indexed historical files/folders right from `⌘K`.
  - Pressing `Enter` on any search term jumps directly to **Global Search** with the query pre-filled (or directly opens the selected file's version history inspector).
- **Persistent Task History & Logs (`internal/kopia/task_history.go`)**:
  - Secret-redacted backup, restore, and maintenance tasks and log streams are persisted per repository (up to 200 tasks / 2,000 log entries) and remain inspectable across app restarts.
- **Unified Non-Native Popover Controls, Calendar Snapshot Picker & Pagination (`internal/app/view_diff.go`, `internal/app/view_snapshots.go`, `internal/app/theme.go`)**:
  - Replaced mixed native/custom dropdowns with unified MyGo `PopoverMenu` controls across all views.
  - Added a 2-pane Calendar + Snapshot Picker popover in Snapshot Diff, a compact single-row Diff summary strip, and an enhanced pagination bar with per-page size selector (`50`–`1000`) and direct page jump.
  - Added disk-persisted startup cache hydration (`repo_state_cache.json` + up to 500 cached snapshots per source) with non-blocking dimmed connecting state and a non-intrusive macOS Full Disk Access status banner.

### Changed
- **MyGo `v1.0.0-beta.13` & Visual Polish (`go.mod`, `internal/app/`)**:
  - Upgraded to `github.com/egoist/mygo v1.0.0-beta.13`, `mela 0.2.3` governance (`42` scopes / `215` refs), and expanded all 7 locale catalogs to 553 messages.
  - Refined optical vertical text centering in badges/buttons, moved the Snapshot Directory Path Bar onto the file browser header below filters, and excluded internal `Repository / Open` lifecycle tasks from active task counts.

### Fixed
- **GUI Quit Deadlock with Active IPC Clients (`internal/service/ipc.go`)**: Tracked and forcibly closed active client sockets on `IPCServer.Close()` with a bounded shutdown wait so long-lived MCP processes never block quitting the desktop app.
- **Command Palette Theme Toggle & Empty-State Height Jump (`internal/app/command_palette.go`)**: Synced `settingsThemeSeg` on `⌘K` light/dark toggle and prevented empty-result height jumps via the always-available Global Search jump action.

## [0.3.3] - 2026-11-16

### Added
- **Bounded `bbolt` + S2 Cache Engine & Configurable Disk Cap (`internal/index/store.go`, `internal/config/config.go`, `internal/app/view_tasks_repo_settings.go`)**:
  - Replaced monolithic `gob` directory-map deserialization with a pure-Go `bbolt` B+Tree + `klauspost/compress/s2` block-compressed delta-varint store (`~6.7 µs` cold directory decode, `~31 ns` L1 LRU hit) and automatic `80ms` idle unmap.
  - Moved per-file `VersionRecord` histories off the Go heap into on-demand `bbolt` point reads and persisted search catalogs for `< 5ms` cold-start recovery (`EnsureCatalogLoaded`).
  - Added user-configurable maximum disk cache size defaulting to `1 GB` (`128 MB` – `8 GB` in Settings -> Index & Cache) with newest-first rank eviction, `bbolt.Compact` physical space reclamation, live cache usage display, and one-click cache clear.
- **Real-Time Incremental Streaming & Incomplete-Load Visual Feedback (`internal/index/diff.go`, `internal/index/local_diff.go`, `internal/app/view_diff.go`, `internal/app/view_search.go`, `internal/app/view_snapshots.go`)**:
  - Added progressive BFS streaming (`CompareRootsStream` and 8-worker concurrent `CompareRootWithLocalDirStream`) and source-by-source search catalog streaming.
  - Added upfront storage-locality & directory-scale cost estimation (`300ms` threshold) so fast `< 0.3s` operations update silently without toolbar spinner flashes, while any not-yet-complete file/folder rows render filenames in muted gray until 100% loaded.
- **Configured Repository Connecting Transition View (`internal/app/view_connect.go`, `internal/kopia/manager.go`)**:
  - Added a dedicated "Connecting to repository…" transition card (with retry & reconfigure actions and serialized `RefreshRepo` polling) so configured remote/server repositories no longer flash `Disconnected` or raw loopback timeout errors during startup handshakes.

### Fixed
- **Duplicate RPCs & Redundant Diff Executions (`internal/app/cache.go`, `internal/app/view_diff.go`, `internal/app/view_snapshots.go`)**: Coalesced concurrent `ListSnapshots`, `GetDirectory`, and `ResolvePolicy` calls via `singleflight`, eliminated double `CompareRoots` execution on Diff source load, and added 60fps table filter/sort memoization.
- **Kopia Repository Server `apiServer.url` Discovery & macOS Traffic-Light Tooltip Placement (`internal/config/config.go`, `internal/app/theme.go`, `internal/app/app.go`)**:
  - Fixed `InspectConfigFile` to parse Kopia's `apiServer.url` field and self-heal fallback `"repository"` profile names.
  - Directed top-bar and sidebar header tooltips downward (`tooltipBelow`) and collapsed rail tooltips rightward (`tooltipRight`) so hover tooltips never overlap macOS window traffic lights.

## [0.3.2] - 2026-11-16

### Added
- **Meta-lang Native Architecture Governance (`DESIGN.md`, `.mela/`, `.melaignore`)**: Added architectural specifications (`spec.architecture`, `spec.kopia_engine`, `spec.dag_index`, `spec.desktop_ui`) and verified `@scope.file` / `@hash` / `@implements` / `@ref` contracts across all 27 scopes and 126 cross-module dependencies (`0` errors and `0` warnings under `mela check --strict` and `melao check --strict`).
- **Regression Test Coverage (`internal/index/`)**: Added `TestIndexRepoCancelDuringTreeWalkResetsIndexingFlag` (verifying canceled tree walks reset `Indexing = false` cleanly) and `.kopiaignore` exclusion assertions in `TestLocalDiffWithIgnoreRulesAndCacheTag`.

### Fixed
- **Permanent `Indexing = true` Wedge on Context Cancellation (`internal/index/index.go`)**: Fixed `IndexRepo` snapshot tree expansion to return via `finishWithErr(err)` when `ctx.Err() != nil`, preventing canceled index runs from leaving `Indexing = true` stuck until app restart.
- **`.kopiaignore` Rule Filtering in Local Folder Diff (`internal/index/local_diff.go`)**: Removed the `dotIgnoreSet` exemption after `.kopiaignore` rules are loaded so `.kopiaignore` files themselves are excluded from next-backup diffs when matched by policy `IgnoreRules`.
- **`ServerRunner` Pointer Data Race & State Persistence (`internal/kopia/manager.go`)**:
  - Synchronized `managedRepo.runner` reads and `SyncProfiles` reassignments under `mr.mu` (`runnerRef()`).
  - Preserved cached `Tasks`, `Mounts`, and `NotificationProfiles` across transient Kopia REST API errors during `RefreshRepo`.
  - Cleared cached `Sources`, `Policies`, `Mounts`, and `Tasks` on `StopRepo`.
- **Snapshot Navigation Race & Maintenance Timeouts (`internal/app/view_snapshots.go`, `internal/app/view_tasks_repo_settings.go`)**:
  - Added `snapLoadSeq`, active repository, and source guards in `openSnapshotByID` so concurrent repository activations cannot overwrite targeted snapshot navigation.
  - Added bounded `context.WithTimeout` budgets to `saveMaintenanceAction` (`20s`) and `runMaintenanceAction` (`15m`), and cleared cached snapshot/browser/diff UI slices on `disconnectRepoAction`.

### Changed
- **Framework & Toolchain Upgrades (`go.mod`)**: Upgraded Go toolchain to `1.27.4`, `github.com/egoist/mygo` to `v0.9.1`, `purego` to `v0.11.3`, and `golang.org/x/*` (`sys v0.50.0`, `text v0.44.0`, `net v0.62.0`, `crypto v0.58.0`, `image v0.48.0`).

## [0.3.1] - 2026-11-12

### Added
- **Native ARB / JSON Localization Catalogs (`locales/`, `internal/app/locale.go`)**: Migrated all 517 UI strings to structured JSON catalogs (`en`, `de`, `es`, `fr`, `ja`, `zh-Hans`, `zh-Hant`) with compile-time `mygo i18n check` parity verification and generated strongly typed accessors (`locales/catalog_gen.go`).
- **Automated README Showcase Screenshots (`internal/app/docs_screenshots_test.go`, `docs/screenshots/`)**: Added deterministic synthetic screenshot generation in English and Simplified Chinese, and refined macOS Dock and menu bar template icons.

### Changed
- **Compact Backup Source Cards (`internal/app/view_backups.go`)**: Streamlined backup source status layout, action controls, and localized relative/timestamp formatting across all views.

## [0.3.0] - 2026-11-11

### Added
- **Initial Cross-Platform Release**: Native desktop GUI client for Kopia built with `Mygo` across macOS (Universal `.dmg`), Windows (`amd64` & `arm64` NSIS installer + portable `.zip`), and Linux (`amd64` & `arm64` `.deb` + `.tar.gz`).
- **Multi-Repository Lifecycle & 11 Storage Backends (`internal/kopia/`, `internal/app/view_connect.go`)**: Ephemeral loopback TLS `kopia server` orchestration, automatic local profile discovery, and connection/initialization wizard for Filesystem, S3 / MinIO / R2, B2, SFTP, WebDAV, GCS, Azure, Rclone, Kopia Server, and Token repositories.
- **Content-Addressed DAG Search & Diff Engine (`internal/index/`)**: Incremental `k...` directory OID caching, cross-repository file & deleted-item version search, snapshot-to-snapshot diffing, and zero-subprocess local folder diff preview with `.kopiaignore` and `CACHEDIR.TAG` support.
- **Full Backup Operations (`internal/app/`)**: Source management, retention/schedule/compression/ignore/hook policy editor, FUSE/WebDAV snapshot mounting, selective & archive restore, bandwidth rate limiting, maintenance scheduling, notifications, system tray mode, 7 accent colors, and adaptive DPI scaling.
