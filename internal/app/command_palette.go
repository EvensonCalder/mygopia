// @scope.file app.command_palette
// @hash sha256:773591e54bc4c924
// @implements spec.desktop_ui sha256:3041bbdcf0b5a494
// @ref default github.com/egoist/mygo@1.0.0-beta.13
// @ref default github.com/egoist/mygo/ui@1.0.0-beta.13
// @ref default config.store sha256:add1bd0d0a6c1212
// @ref default index.engine sha256:1aea8ec7725d31ae
// @ref default index.search sha256:dee0e6b0225186a9
// @ref default app.core sha256:18ce67fefb42ea26
// @ref default app.signals sha256:97e939efffd20a9f
// @ref default app.theme sha256:4dcb782a392be18d
// @ref default app.view_backups sha256:8eb3e2d53a0e5e1b
// @ref default app.view_connect sha256:92da1e76047edf0d
// @ref default app.view_search sha256:ce9aefb500a4869a
// @ref default app.view_tasks_repo_settings sha256:6e786b7dbf63b3e5
// Command Palette (Cmd+K / Ctrl+K) and shared CLI/MCP configuration snippet helpers.

package app

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"mygopia/internal/config"
	"mygopia/internal/index"
	"mygopia/locales"
)

// resolveCLIExecutablePath returns the preferred path to invoke `mygopia` from shell/MCP clients.
func resolveCLIExecutablePath() string {
	if p, err := exec.LookPath("mygopia"); err == nil && strings.TrimSpace(p) != "" {
		return p
	}
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		if resolved, rErr := filepath.EvalSymlinks(exe); rErr == nil && resolved != "" {
			exe = resolved
		}
		if !strings.HasSuffix(exe, ".test") {
			return exe
		}
	}
	if runtime.GOOS == "darwin" {
		return "/Applications/Mygopia.app/Contents/MacOS/Mygopia"
	}
	if runtime.GOOS == "windows" {
		return "mygopia.exe"
	}
	return "mygopia"
}

// buildMCPConfigJSON generates a ready-to-paste standard MCP server config block.
func buildMCPConfigJSON(readOnly bool) string {
	type mcpServerEntry struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	type mcpConfigDoc struct {
		MCPServers map[string]mcpServerEntry `json:"mcpServers"`
	}
	args := []string{"mcp"}
	if readOnly {
		args = append(args, "--read-only")
	}
	cfg := mcpConfigDoc{
		MCPServers: map[string]mcpServerEntry{
			"mygopia": {
				Command: resolveCLIExecutablePath(),
				Args:    args,
			},
		},
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(b)
}

func (a *App) openCommandPalette() {
	if a.cmdPalette == nil {
		return
	}
	a.cmdPalette.Label = locales.CommandPalette()
	a.cmdPalette.Placeholder = locales.CommandPalettePlaceholder()
	a.cmdPalette.Open.Set(true)
}

func (a *App) buildCommandPaletteItems(rawQuery string) []command.Item {
	prof, st := a.activeRepoState()
	connected := st.Connected()
	hasSources := len(st.SourceList()) > 0

	items := []command.Item{
		// Navigation
		{ID: "nav:backups", Title: locales.NavBackups(), Detail: prof.Name, Keywords: "backups sources folders 备份源", Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.Key1}},
		{ID: "nav:snapshots", Title: locales.NavSnapshots(), Detail: prof.Name, Keywords: "snapshots timeline browse 浏览 快照", Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.Key2}},
		{ID: "nav:search", Title: locales.NavSearch(), Detail: prof.Name, Keywords: "search files versions deleted 全局搜索", Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.KeyF}},
		{ID: "nav:diff", Title: locales.NavSnapshotDiff(), Detail: prof.Name, Keywords: "diff compare changes local 快照对比", Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.Key4}},
		{ID: "nav:policies", Title: locales.NavPolicies(), Detail: prof.Name, Keywords: "policy retention schedule ignore 备份策略", Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.Key5}},
		{ID: "nav:tasks", Title: locales.NavTasksLogs(), Detail: prof.Name, Keywords: "tasks logs history background 任务 日志", Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.Key6}},
		{ID: "nav:repo", Title: locales.NavRepository(), Detail: prof.Name, Keywords: "repository maintenance throttle notifications 仓库 维护", Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.Key7}},
		{ID: "nav:settings", Title: locales.NavSettings(), Keywords: "settings preferences theme language mcp 设置", Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.KeyComma}},

		// Quick Actions
		{ID: "act:refresh", Title: locales.Refresh(), Detail: prof.Name, Keywords: "sync reload refresh 刷新 同步", Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.KeyR}},
		{ID: "act:backup-all", Title: locales.BackupAll(), Detail: prof.Name, Keywords: "backup snapshot now run 立即备份 全部备份", Disabled: !connected || !hasSources},
		{ID: "act:add-source", Title: locales.AddFolder(), Detail: prof.Name, Keywords: "add folder source backup 添加目录", Disabled: !connected},
		{ID: "act:update-index", Title: locales.UpdateIndex(), Detail: prof.Name, Keywords: "index catalog search 更新索引", Disabled: !connected},
		{ID: "act:quick-maint", Title: locales.CmdRunQuickMaintenance(), Detail: prof.Name, Keywords: "maintenance quick compact 维护", Disabled: !connected || a.manager == nil},
		{ID: "act:edit-repo", Title: locales.EditRepositoryConfig(), Detail: prof.Name, Keywords: "edit repo config rename reconnect 编辑 仓库 配置 重命名", Disabled: prof.ID == ""},
		{ID: "act:connect-repo", Title: locales.AddRepository(), Detail: locales.ConnectOrCreate(), Keywords: "connect create add repository 添加仓库 连接"},
		{ID: "act:copy-mcp", Title: locales.CopyMcpConfig(), Detail: "MCP / AI JSON", Keywords: "mcp ai claude cursor antigravity cli json 复制"},
		{ID: "act:toggle-theme", Title: locales.CmdToggleTheme(), Detail: locales.Appearance(), Keywords: "dark light theme appearance 深色 浅色 主题"},
		{ID: "act:toggle-sidebar", Title: locales.CmdToggleSidebar(), Keywords: "sidebar rail collapse expand 侧边栏", Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.KeyB}},
	}

	// Repository switching
	for _, rp := range a.settings.Repositories {
		if rp.ID == "" || rp.ID == a.settings.ActiveRepoID {
			continue
		}
		items = append(items, command.Item{
			ID:       "repo:" + rp.ID,
			Title:    locales.CmdSwitchToRepo(rp.Name),
			Detail:   rp.StorageHint,
			Keywords: "repo switch repository 切换 仓库 " + rp.Name,
		})
	}

	// Live global file search + always-available "jump to Global Search" fallback.
	// Keeping at least one matched item whenever query != "" also prevents ui/command's
	// empty-state text from expanding the palette height below the fixed 320px list.
	if q := strings.TrimSpace(rawQuery); q != "" {
		if a.indexer != nil {
			repoScope := a.settings.ActiveRepoID
			if a.searchAllReposSig.Peek() {
				repoScope = ""
			}
			res := a.indexer.Search(index.Query{
				Text:   q,
				RepoID: repoScope,
				SortBy: index.SortSize,
				Limit:  6,
			})
			seen := make(map[string]struct{}, len(res.Items))
			for _, hit := range res.Items {
				key := searchItemKey(hit)
				if _, dup := seen[key]; dup {
					continue
				}
				seen[key] = struct{}{}
				title := hit.Name
				if title == "" {
					title = hit.Path
				}
				detailParts := make([]string, 0, 3)
				if hit.Path != "" {
					detailParts = append(detailParts, hit.Path)
				}
				if !hit.IsDir && hit.LatestSize > 0 {
					detailParts = append(detailParts, formatBytes(hit.LatestSize))
				}
				if !hit.OnDisk {
					detailParts = append(detailParts, locales.Deleted())
				} else if hit.Versions > 1 {
					detailParts = append(detailParts, strconv.Itoa(hit.Versions)+" "+locales.Versions())
				}
				items = append(items, command.Item{
					ID:       "search-hit:" + q + "\x1f" + key,
					Title:    title,
					Detail:   strings.Join(detailParts, " · "),
					Keywords: hit.Name + " " + hit.Path + " " + q,
				})
			}
		}

		items = append(items, command.Item{
			ID:       "search-query:" + q,
			Title:    locales.CmdGlobalSearchFor(q),
			Detail:   locales.CmdGlobalSearchHint(),
			Keywords: q + " " + locales.NavSearch() + " search global",
		})
	}
	return items
}

func (a *App) jumpToGlobalSearch(query, selectKey string) {
	q := strings.TrimSpace(query)
	a.resetSearchFilters()
	a.searchQuery = q
	a.searchQuerySig.Set(q)
	a.searchSelectedKeySig.Set(selectKey)
	a.switchNavTo(navSearch)
	a.focusSearchNextFrame = true
	bumpSig(a.searchFocusSeqSig)
}

func (a *App) executePaletteCommand(id string) {
	switch {
	case strings.HasPrefix(id, "search-query:"):
		a.jumpToGlobalSearch(strings.TrimPrefix(id, "search-query:"), "")
		return
	case strings.HasPrefix(id, "search-hit:"):
		payload := strings.TrimPrefix(id, "search-hit:")
		query, key, _ := strings.Cut(payload, "\x1f")
		a.jumpToGlobalSearch(query, key)
		return
	case strings.HasPrefix(id, "nav:"):
		target := strings.TrimPrefix(id, "nav:")
		switch target {
		case "backups":
			a.switchNavTo(navBackups)
		case "snapshots":
			a.switchNavTo(navSnapshots)
		case "search":
			a.switchNavTo(navSearch)
			a.focusSearchNextFrame = true
			bumpSig(a.searchFocusSeqSig)
		case "diff":
			a.switchNavTo(navDiff)
		case "policies":
			a.switchNavTo(navPolicies)
		case "tasks":
			a.switchNavTo(navTasks)
		case "repo":
			a.switchNavTo(navRepo)
		case "settings":
			a.switchNavTo(navSettings)
		}
	case strings.HasPrefix(id, "repo:"):
		repoID := strings.TrimPrefix(id, "repo:")
		if repoID != "" && repoID != a.settings.ActiveRepoID {
			a.activateRepo(repoID)
		}
	case id == "act:refresh":
		a.triggerManualRefresh()
	case id == "act:backup-all":
		a.triggerSnapshotAction(nil)
	case id == "act:add-source":
		a.switchNavTo(navBackups)
		a.newSourcePath = ""
		a.newSourceSnapNow = true
		a.newSourcePathSig.Set("")
		a.newSourceSnapNowSig.Set(true)
		a.addSourceModalOpen = true
		a.addSourceModalOpenSig.Set(true)
	case id == "act:update-index":
		a.triggerIndexActiveRepo()
	case id == "act:quick-maint":
		a.runMaintenanceAction(false)
	case id == "act:edit-repo":
		prof, _ := a.activeRepoState()
		a.openEditRepoWizard(prof)
	case id == "act:connect-repo":
		a.openConnectWizard(true)
	case id == "act:copy-mcp":
		cfgJSON := buildMCPConfigJSON(a.mcpReadOnlySig.Peek())
		if a.desktopRunning {
			mygo.Clipboard.WriteText(cfgJSON)
		}
		a.toast(locales.CopiedToClipboard(), false)
	case id == "act:toggle-theme":
		currentlyDark := a.settings.Theme == config.ThemeDark ||
			(a.settings.Theme == config.ThemeSystem && mygo.Theme.IsDark())
		if currentlyDark {
			a.settings.Theme = config.ThemeLight
			a.settingsThemeSeg = 1
		} else {
			a.settings.Theme = config.ThemeDark
			a.settingsThemeSeg = 2
		}
		a.applyAppearanceImmediately()
		bumpSig(a.settingsRevSig)
	case id == "act:toggle-sidebar":
		a.toggleSidebarCollapsed()
	}
}

func (a *App) renderCommandPalette() {
	if a.cmdPalette == nil {
		return
	}
	a.cmdPalette.Label = locales.CommandPalette()
	a.cmdPalette.Placeholder = locales.CommandPalettePlaceholder()
	itemsMemo := ui.NewMemoFunc(func() []command.Item {
		a.stateRev.Get()
		a.langSig.Get()
		a.searchDataRevSig.Get()
		q := strings.TrimSpace(a.cmdPalette.Query.Get())
		return a.buildCommandPaletteItems(q)
	}, nil)
	command.Palette(a.cmdPalette, itemsMemo, a.executePaletteCommand)
}
