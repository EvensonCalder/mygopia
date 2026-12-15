// @scope.file app.view_search
// @hash sha256:1706f9bd7ebc15af
// @implements spec.desktop_ui sha256:3041bbdcf0b5a494
// @ref default github.com/egoist/mygo@1.0.0-beta.13
// @ref default github.com/egoist/mygo/ui@1.0.0-beta.13
// @ref default config.store sha256:b49642aa028d360a
// @ref default index.engine sha256:1aea8ec7725d31ae
// @ref default index.search sha256:dee0e6b0225186a9
// @ref default kopia.manager sha256:332d271a00525eae
// @ref default kopia.types sha256:06dd81559d688041
// @ref default app.core sha256:af54835ed886638c
// @ref default app.icons sha256:639721f195807998
// @ref default app.signals sha256:049977b3c317000e
// @ref default app.theme sha256:a48a3ed3a37a7f99
// @ref default app.view_diff sha256:d14c18e33f11fc4e
// @ref default app.view_snapshots sha256:3e336293f668144f
// Cross-repository file/folder version search view with version history inspection and one-click restore.

package app

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mygopia/internal/index"
	"mygopia/locales"
)

func searchItemKey(it index.SearchItem) string {
	return it.RepoID + "\x00" + it.Source.String() + "\x00" + it.Path
}

func (a *App) triggerIndexActiveRepo() {
	repoID := a.settings.ActiveRepoID
	if a.manager == nil || repoID == "" {
		return
	}
	prof, _ := a.activeRepoState()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		cli, err := a.manager.ClientFor(ctx, repoID)
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		if err := a.indexer.IndexRepo(ctx, repoID, prof.Name, cli); err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.uiUpdate(func() {
			a.searchDirty = true
			a.searchVerHistKey = ""
			bumpSig(a.searchDataRevSig)
		})
		if stats, ok := a.indexer.Stats(repoID); ok {
			a.toast(locales.IndexUpdatedSummary(stats.FileCount, stats.FolderCount), false)
		}
	}()
}

func (a *App) computeSearchResult(
	query string,
	allRepos bool,
	sourceFilter string,
	kindSeg int,
	statusSeg int,
	multiVersion bool,
	sizePreset int,
	maxSizePreset int,
	timePreset int,
	dateFromText string,
	dateToText string,
	pathPrefix string,
	includeExts string,
	excludeExts string,
	sortOrder ui.SortOrder,
	pageOffset int,
	pageSize int,
) index.Result {
	if a.indexer == nil {
		return index.Result{}
	}
	if allRepos {
		for _, r := range a.settings.Repositories {
			a.indexer.EnsureCatalogLoaded(r.ID)
		}
	} else if a.settings.ActiveRepoID != "" {
		a.indexer.EnsureCatalogLoaded(a.settings.ActiveRepoID)
	}

	repoScope := a.settings.ActiveRepoID
	if allRepos {
		repoScope = ""
	}
	srcFilter := sourceFilter
	if srcFilter == locales.AllSources() {
		srcFilter = ""
	}

	var kind index.ItemKind
	switch kindSeg {
	case 1:
		kind = index.KindFiles
	case 2:
		kind = index.KindFolders
	default:
		kind = index.KindBoth
	}

	minSize := sizePresetBytes(sizePreset)
	var maxSize int64
	switch maxSizePreset {
	case 1:
		maxSize = 1 * 1024 * 1024
	case 2:
		maxSize = 10 * 1024 * 1024
	case 3:
		maxSize = 100 * 1024 * 1024
	case 4:
		maxSize = 1024 * 1024 * 1024
	}

	var status index.StatusFilter
	deletedOnly := false
	switch statusSeg {
	case 1:
		status = index.StatusOnDiskOnly
	case 2:
		status = index.StatusDeletedOnly
		deletedOnly = true
	default:
		status = index.StatusAll
	}

	minVer := 0
	if multiVersion {
		minVer = 2
	}

	fromDate := a.searchDateFrom
	if parsed, ok := parseFlexibleDate(dateFromText, false); ok {
		fromDate = parsed
	}
	toDate := a.searchDateTo
	if parsed, ok := parseFlexibleDate(dateToText, true); ok {
		toDate = parsed
	}
	after, before := resolveTimeRangeBounds(timePreset, fromDate, toDate)

	var sortBy index.SortField
	switch sortOrder.Column {
	case "path":
		sortBy = index.SortPath
	case "versions":
		sortBy = index.SortVersions
	case "last":
		sortBy = index.SortLastSeen
	case "first":
		sortBy = index.SortFirstSeen
	case "source":
		sortBy = index.SortSource
	default:
		sortBy = index.SortSize
	}

	if pageSize <= 0 {
		pageSize = defaultTablePageSize
	}
	q := index.Query{
		Text:         query,
		RepoID:       repoScope,
		SourceFilter: srcFilter,
		PathPrefix:   pathPrefix,
		Kind:         kind,
		Status:       status,
		DeletedOnly:  deletedOnly,
		MinSize:      minSize,
		MaxSize:      maxSize,
		MinVersions:  minVer,
		IncludeExts:  includeExts,
		ExcludeExts:  excludeExts,
		SeenAfter:    after,
		SeenBefore:   before,
		SortBy:       sortBy,
		SortDesc:     sortOrder.Descending,
		Offset:       pageOffset,
		Limit:        pageSize,
	}
	res := a.indexer.Search(q)
	if pageOffset > 0 && len(res.Items) == 0 && res.TotalMatched > 0 {
		q.Offset = 0
		res = a.indexer.Search(q)
	}
	return res
}

func (a *App) hasActiveSearchFiltersReactive() bool {
	return a.searchKindSegSig.Get() != 0 ||
		a.searchSourceFilterSig.Get() != "" ||
		a.searchTimePresetSig.Get() != timePresetAll ||
		a.searchSizePresetSig.Get() != 0 ||
		a.searchMaxSizePresetSig.Get() != 0 ||
		a.searchStatusSegSig.Get() != 0 ||
		a.searchMultiVersionSig.Get() ||
		strings.TrimSpace(a.searchIncludeExtsSig.Get()) != "" ||
		strings.TrimSpace(a.searchExcludeExtsSig.Get()) != "" ||
		strings.TrimSpace(a.searchPathPrefixSig.Get()) != ""
}

func (a *App) resetSearchFilters() {
	a.searchKindSeg = 0
	a.searchSourceFilter = ""
	a.searchTimePreset = timePresetAll
	a.searchDateFrom = time.Time{}
	a.searchDateFromText = ""
	a.searchDateTo = time.Time{}
	a.searchDateToText = ""
	a.searchSizePreset = 0
	a.searchMaxSizePreset = 0
	a.searchStatusSeg = 0
	a.searchDeletedOnly = false
	a.searchMultiVersion = false
	a.searchIncludeExts = ""
	a.searchExcludeExts = ""
	a.searchPathPrefix = ""
	a.searchPageOffset = 0
	a.searchSelectedRow = -1
	a.searchDirty = true

	a.searchKindSegSig.Set(0)
	a.searchSourceFilterSig.Set("")
	a.searchTimePresetSig.Set(timePresetAll)
	a.searchDateFromTextSig.Set("")
	a.searchDateToTextSig.Set("")
	a.searchSizePresetSig.Set(0)
	a.searchMaxSizePresetSig.Set(0)
	a.searchStatusSegSig.Set(0)
	a.searchMultiVersionSig.Set(false)
	a.searchIncludeExtsSig.Set("")
	a.searchExcludeExtsSig.Set("")
	a.searchPathPrefixSig.Set("")
	a.searchPageOffsetSig.Set(0)
	a.searchSelectedKeySig.Set("")
	bumpSig(a.searchDataRevSig)
}

func (a *App) renderSearchView() {
	p := paletteOf()

	// Local synced widget signals derived from App's canonical search signals.
	initScope := 0
	if a.searchAllReposSig.Peek() {
		initScope = 1
	}
	scopeSegSig := ui.NewSignal(initScope)
	deletedOnlySig := ui.NewSignal(a.searchStatusSegSig.Peek() == 2)
	timePresetStrSig := ui.NewSignal(strconv.Itoa(a.searchTimePresetSig.Peek()))
	sizePresetStrSig := ui.NewSignal(strconv.Itoa(a.searchSizePresetSig.Peek()))
	maxSizePresetStrSig := ui.NewSignal(strconv.Itoa(a.searchMaxSizePresetSig.Peek()))

	// Keep App fields & derived signals in sync with user/programmatic changes.
	watchChange(a.searchQuerySig.Get, func(v, _ string) {
		a.searchQuery = v
		a.searchPageOffset = 0
		a.searchPageOffsetSig.Set(0)
	})
	watchChange(scopeSegSig.Get, func(v, _ int) {
		all := v == 1
		a.searchAllRepos = all
		a.searchAllReposSig.Set(all)
		a.searchPageOffset = 0
		a.searchPageOffsetSig.Set(0)
	})
	watchChange(a.searchAllReposSig.Get, func(all, _ bool) {
		a.searchAllRepos = all
		if all {
			scopeSegSig.Set(1)
		} else {
			scopeSegSig.Set(0)
		}
	})
	watchChange(a.searchKindSegSig.Get, func(v, _ int) {
		a.searchKindSeg = v
		a.searchPageOffset = 0
		a.searchPageOffsetSig.Set(0)
	})
	watchChange(a.searchSourceFilterSig.Get, func(v, _ string) {
		a.searchSourceFilter = v
		a.searchPageOffset = 0
		a.searchPageOffsetSig.Set(0)
	})
	watchChange(timePresetStrSig.Get, func(v, _ string) {
		if idx, err := strconv.Atoi(v); err == nil {
			a.searchTimePreset = idx
			a.searchTimePresetSig.Set(idx)
			a.searchPageOffset = 0
			a.searchPageOffsetSig.Set(0)
		}
	})
	watchChange(a.searchTimePresetSig.Get, func(v, _ int) {
		a.searchTimePreset = v
		timePresetStrSig.Set(strconv.Itoa(v))
	})
	watchChange(sizePresetStrSig.Get, func(v, _ string) {
		if idx, err := strconv.Atoi(v); err == nil {
			a.searchSizePreset = idx
			a.searchSizePresetSig.Set(idx)
			a.searchPageOffset = 0
			a.searchPageOffsetSig.Set(0)
		}
	})
	watchChange(a.searchSizePresetSig.Get, func(v, _ int) {
		a.searchSizePreset = v
		sizePresetStrSig.Set(strconv.Itoa(v))
	})
	watchChange(maxSizePresetStrSig.Get, func(v, _ string) {
		if idx, err := strconv.Atoi(v); err == nil {
			a.searchMaxSizePreset = idx
			a.searchMaxSizePresetSig.Set(idx)
			a.searchPageOffset = 0
			a.searchPageOffsetSig.Set(0)
		}
	})
	watchChange(a.searchMaxSizePresetSig.Get, func(v, _ int) {
		a.searchMaxSizePreset = v
		maxSizePresetStrSig.Set(strconv.Itoa(v))
	})
	watchChange(deletedOnlySig.Get, func(v, _ bool) {
		a.searchDeletedOnly = v
		if v {
			a.searchStatusSeg = 2
			a.searchStatusSegSig.Set(2)
		} else if a.searchStatusSegSig.Peek() == 2 {
			a.searchStatusSeg = 0
			a.searchStatusSegSig.Set(0)
		}
		a.searchPageOffset = 0
		a.searchPageOffsetSig.Set(0)
	})
	watchChange(a.searchStatusSegSig.Get, func(v, _ int) {
		a.searchStatusSeg = v
		a.searchDeletedOnly = v == 2
		deletedOnlySig.Set(v == 2)
		a.searchPageOffset = 0
		a.searchPageOffsetSig.Set(0)
	})
	watchChange(a.searchMultiVersionSig.Get, func(v, _ bool) {
		a.searchMultiVersion = v
		a.searchPageOffset = 0
		a.searchPageOffsetSig.Set(0)
	})
	watchChange(a.searchPathPrefixSig.Get, func(v, _ string) {
		a.searchPathPrefix = v
		a.searchPageOffset = 0
		a.searchPageOffsetSig.Set(0)
	})
	watchChange(a.searchIncludeExtsSig.Get, func(v, _ string) {
		a.searchIncludeExts = v
		a.searchPageOffset = 0
		a.searchPageOffsetSig.Set(0)
	})
	watchChange(a.searchExcludeExtsSig.Get, func(v, _ string) {
		a.searchExcludeExts = v
		a.searchPageOffset = 0
		a.searchPageOffsetSig.Set(0)
	})
	watchChange(a.searchSortSig.Get, func(v, _ ui.SortOrder) {
		a.searchSort = v
		a.searchPageOffset = 0
		a.searchPageOffsetSig.Set(0)
	})
	watchChange(a.searchPageOffsetSig.Get, func(v, _ int) {
		a.searchPageOffset = v
	})
	watchChange(a.searchDetailSplitSig.Get, func(v, _ float32) {
		a.searchDetailSplit = v
	})
	watchChange(a.searchShowAdvancedSig.Get, func(v, _ bool) {
		a.searchShowAdvanced = v
	})

	searchResultMemo := ui.NewMemoFunc(func() index.Result {
		a.stateRev.Get()
		a.searchDataRevSig.Get()
		return a.computeSearchResult(
			a.searchQuerySig.Get(),
			a.searchAllReposSig.Get(),
			a.searchSourceFilterSig.Get(),
			a.searchKindSegSig.Get(),
			a.searchStatusSegSig.Get(),
			a.searchMultiVersionSig.Get(),
			a.searchSizePresetSig.Get(),
			a.searchMaxSizePresetSig.Get(),
			a.searchTimePresetSig.Get(),
			a.searchDateFromTextSig.Get(),
			a.searchDateToTextSig.Get(),
			a.searchPathPrefixSig.Get(),
			a.searchIncludeExtsSig.Get(),
			a.searchExcludeExtsSig.Get(),
			a.searchSortSig.Get(),
			a.searchPageOffsetSig.Get(),
			a.searchPageSizeSig.Get(),
		)
	}, nil)

	itemsMemo := ui.NewMemoFunc(func() []index.SearchItem {
		return searchResultMemo.Get().Items
	}, nil)

	selectedItemMemo := ui.NewMemoFunc(func() *index.SearchItem {
		key := a.searchSelectedKeySig.Get()
		if key == "" {
			return nil
		}
		for _, it := range itemsMemo.Get() {
			if searchItemKey(it) == key {
				cp := it
				return &cp
			}
		}
		return nil
	}, nil)

	inspectorOpenMemo := ui.NewMemo(func() bool {
		return selectedItemMemo.Get() != nil
	})

	hasIndexMemo := ui.NewMemo(func() bool {
		a.stateRev.Get()
		a.searchDataRevSig.Get()
		prof, _ := a.activeRepoState()
		_, hasIdx := a.indexer.Stats(prof.ID)
		if hasIdx {
			return true
		}
		return a.searchAllReposSig.Get() && len(a.indexer.AllStats()) > 0
	})

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16, 18), s.Gap(10)).Children(func() {
		// Top Search Bar + Index Controls (statically mounted to preserve keyboard focus)
		ui.Row().Style(s.Align(s.Center), s.Gap(10)).Role(ui.RoleSearch).Children(func() {
			sf := ui.SearchField(a.searchQuerySig).
				Placeholder(locales.SearchFilesFoldersAcrossAllSnapshots()).
				Key("global-search").
				Label(locales.NavSearch()).
				AutoFocus().
				Style(s.Grow(1))

			lastFocusSeq := a.searchFocusSeqSig.Peek()
			watchChange(a.searchFocusSeqSig.Get, func(seq, _ uint64) {
				if seq != lastFocusSeq {
					lastFocusSeq = seq
					sf.Focus()
				}
			})

			ui.Segmented(scopeSegSig, locales.CurrentRepository(), locales.AllRepositories())

			ui.PrimaryButton(func() string {
				a.stateRev.Get()
				a.searchDataRevSig.Get()
				prof, _ := a.activeRepoState()
				idxStats, _ := a.indexer.Stats(prof.ID)
				if idxStats.Indexing && idxStats.SlowOp {
					return locales.Indexing()
				}
				return locales.UpdateIndex()
			}).
				Tooltip(locales.RefreshRSyncsRepositoryIncrementalIndexClick()).
				Disabled(func() bool {
					a.stateRev.Get()
					a.searchDataRevSig.Get()
					prof, st := a.activeRepoState()
					idxStats, _ := a.indexer.Stats(prof.ID)
					return idxStats.Indexing || a.manager == nil || !st.Connected()
				}).
				OnClick(func() {
					a.triggerIndexActiveRepo()
				})
		})

		// Primary Filter Row (statically mounted)
		ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
			ui.Segmented(a.searchKindSegSig, locales.All(), locales.Files(), locales.Folders())

			// Source dropdown (canonical source keys with path-first labels)
			ui.SelectNamed(a.searchSourceFilterSig, func() []string {
				a.stateRev.Get()
				_, st := a.activeRepoState()
				srcKeys, _ := sourceSelectOptions(st.SourceList(), st)
				return append([]string{""}, srcKeys...)
			}, func(v string) string {
				if v == "" {
					return locales.AllSources()
				}
				_, st := a.activeRepoState()
				srcKeys, srcLabels := sourceSelectOptions(st.SourceList(), st)
				for i, k := range srcKeys {
					if k == v && i < len(srcLabels) {
						return srcLabels[i]
					}
				}
				return v
			}).Key("search-src-sel").Style(s.Width(176))

			// Time Range Preset Dropdown
			timeValues := []string{"0", "1", "2", "3", "4", "5", "6"}
			ui.SelectNamed(timePresetStrSig, timeValues, func(v string) string {
				labels := timeRangePresetLabels()
				if idx, err := strconv.Atoi(v); err == nil && idx >= 0 && idx < len(labels) {
					return labels[idx]
				}
				return labels[0]
			}).Key("search-time-sel").Style(s.Width(124))

			// Min Size dropdown
			sizeValues := []string{"0", "1", "2", "3", "4"}
			ui.SelectNamed(sizePresetStrSig, sizeValues, func(v string) string {
				labels := []string{locales.AnySize(), locales.SizeOver1MB(), locales.SizeOver10MB(), locales.SizeOver100MB(), locales.SizeOver1GB()}
				if idx, err := strconv.Atoi(v); err == nil && idx >= 0 && idx < len(labels) {
					return labels[idx]
				}
				return labels[0]
			}).Key("search-size-sel").Style(s.Width(98))

			ui.Checkbox(deletedOnlySig, locales.DeletedFromDiskOnly())
			ui.Checkbox(a.searchMultiVersionSig, locales.VersionsAtLeastTwo())

			ui.Spacer()

			ui.Button(func() string {
				if a.searchShowAdvancedSig.Get() {
					return locales.HideFilters()
				}
				return locales.AdvancedFilters()
			}).Style(s.Padding(5, 12), s.Radius(6), s.FontSize(11.5)).OnClick(func() {
				a.searchShowAdvancedSig.Set(!a.searchShowAdvancedSig.Peek())
			})

			ui.Show(a.hasActiveSearchFiltersReactive, func() {
				compactButton(locales.ResetFilters()).OnClick(func() {
					a.resetSearchFilters()
				})
			})
		})

		// Custom Date Range Row
		ui.Show(func() bool { return a.searchTimePresetSig.Get() == timePresetCustom }, func() {
			renderDateRangeInputs("search", &a.searchDateFrom, a.searchDateFromTextSig, &a.searchDateTo, a.searchDateToTextSig, func() {
				a.searchDateFromText = a.searchDateFromTextSig.Peek()
				a.searchDateToText = a.searchDateToTextSig.Peek()
				a.searchPageOffset = 0
				a.searchPageOffsetSig.Set(0)
				bumpSig(a.searchDataRevSig)
			})
		})

		// Secondary Advanced Filter Row (Status, Max Size, Path Prefix, Extensions)
		ui.Show(a.searchShowAdvancedSig, func() {
			ui.Row().
				Style(s.Align(s.Center), s.Wrap(true), s.Gap(8), s.Padding(7, 10), s.Radius(7), s.Background(p.subtleBg), s.BorderWidth(1), s.BorderColor(p.borderSoft)).
				Children(func() {
					ui.Segmented(a.searchStatusSegSig, locales.AllStatus(), locales.OnDiskOnly(), locales.DeletedOnly())

					ui.Text(locales.MaxSize()).Style(s.FontSize(11.5), s.TextColor(p.muted), s.SingleLine(true))
					maxSizeValues := []string{"0", "1", "2", "3", "4"}
					ui.SelectNamed(maxSizePresetStrSig, maxSizeValues, func(v string) string {
						labels := []string{locales.AnySize(), locales.SizeUnder1MB(), locales.SizeUnder10MB(), locales.SizeUnder100MB(), locales.SizeUnder1GB()}
						if idx, err := strconv.Atoi(v); err == nil && idx >= 0 && idx < len(labels) {
							return labels[idx]
						}
						return labels[0]
					}).Key("search-max-size-sel").Style(s.MinWidth(0), s.Width(98))

					ui.TextInput(a.searchPathPrefixSig).
						Placeholder(locales.PathPrefixEGDesigns()).Key("search-path-prefix").
						Style(s.Grow(1), s.MinWidth(140), s.MaxWidth(210))

					ui.TextInput(a.searchIncludeExtsSig).
						Placeholder(locales.IncludeExtPdfZIP()).Key("inc-ext").
						Style(s.Grow(1), s.MinWidth(128), s.MaxWidth(175))

					ui.TextInput(a.searchExcludeExtsSig).
						Placeholder(locales.ExcludeExtTmpMp4()).Key("exc-ext").
						Style(s.Grow(1), s.MinWidth(128), s.MaxWidth(175))
				})
		})

		// Body: No Index / Summary + Results / Inspector
		ui.Show(func() bool { return !hasIndexMemo.Get() }, func() {
			card(func() {
				emptyState(
					iconSearch,
					locales.NoIndexedSnapshotsYet(),
					locales.ClickUpdateIndexToScanSnapshotTrees(),
					locales.UpdateIndex(),
					func() {
						_, st := a.activeRepoState()
						if a.manager != nil && st.Connected() {
							a.triggerIndexActiveRepo()
						} else {
							a.switchNavTo(navBackups)
						}
					},
				)
			}).Style(s.Grow(1))
		}, func() {
			// Summary bar
			ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Text(func() string {
					res := searchResultMemo.Get()
					return locales.MatchedItemsSummary(res.TotalMatched, formatBytes(res.TotalBytes))
				}).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(p.muted))
				ui.Spacer()
				ui.Text(func() string {
					a.stateRev.Get()
					a.searchDataRevSig.Get()
					prof, _ := a.activeRepoState()
					idxStats, hasIdx := a.indexer.Stats(prof.ID)
					if !hasIdx || idxStats.SnapshotCount <= 0 {
						return ""
					}
					return locales.IndexSyncedSnapshots(idxStats.SnapshotCount)
				}).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(p.muted))
				ui.Text(func() string {
					a.stateRev.Get()
					a.searchDataRevSig.Get()
					prof, _ := a.activeRepoState()
					idxStats, hasIdx := a.indexer.Stats(prof.ID)
					if !hasIdx || idxStats.UpdatedAt.IsZero() {
						return ""
					}
					return locales.DagCacheSummary(idxStats.CachedDirs, formatShortTime(idxStats.UpdatedAt))
				}).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(p.muted))
			})

			ui.Show(func() bool { return len(itemsMemo.Get()) == 0 }, func() {
				card(func() {
					ui.Dynamic(func() {
						a.stateRev.Get()
						a.searchDataRevSig.Get()
						prof, _ := a.activeRepoState()
						idxStats, _ := a.indexer.Stats(prof.ID)
						if idxStats.Indexing && !a.hasActiveSearchFiltersReactive() && strings.TrimSpace(a.searchQuerySig.Get()) == "" {
							lbl := locales.Indexing()
							if idxStats.ProgressDirs > 0 {
								lbl = locales.IndexingDirsProgress(int(idxStats.ProgressDirs))
							}
							ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
								ui.Text(lbl).Style(s.TextColor(p.muted))
							})
							return
						}
						emptyState(iconSearch, locales.NoMatchingItems(), "", "", nil)
					})
				}).Style(s.Grow(1))
			}, func() {
				buildTable := func(compact bool) {
					cols := []ui.TableColumn{
						{ID: "path", Title: locales.Path(), Width: 315, MinWidth: 160, Sortable: true},
						{ID: "status", Title: locales.Status(), Width: 86},
						{ID: "size", Title: locales.Size(), Width: 96, Align: s.End, Sortable: true},
						{ID: "versions", Title: locales.Versions(), Width: 78, Align: s.End, Sortable: true},
						{ID: "last", Title: locales.LastSeen(), Width: 144, Sortable: true},
						{ID: "source", Title: locales.Source(), Width: 205, Sortable: true},
					}
					if compact {
						cols = []ui.TableColumn{
							{ID: "path", Title: locales.Path(), Width: 180, MinWidth: 130, Sortable: true},
							{ID: "status", Title: locales.Status(), Width: 70},
							{ID: "size", Title: locales.Size(), Width: 80, Align: s.End, Sortable: true},
							{ID: "versions", Title: locales.Versions(), Width: 70, Align: s.End, Sortable: true},
							{ID: "last", Title: locales.LastSeen(), Width: 146, Sortable: true},
							{ID: "source", Title: locales.Source(), Width: 96, Sortable: true},
						}
					}

					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Gap(8)).Children(func() {
						card(func() {
							tbl := ui.Table(itemsMemo, searchItemKey, cols, func(it index.SearchItem, col int) {
								itemKey := searchItemKey(it)
								isSel := func() bool { return a.searchSelectedKeySig.Get() == itemKey }
								primaryCol := func() s.Color {
									c1, _, _ := tableRowColors(isSel())
									return c1
								}
								secondaryCol := func() s.Color {
									_, c2, _ := tableRowColors(isSel())
									return c2
								}
								iconAccentCol := func() s.Color {
									_, _, c3 := tableRowColors(isSel())
									return c3
								}

								switch col {
								case 0:
									isIncomplete := func() bool {
										a.stateRev.Get()
										if a.indexer == nil || it.RepoID == "" {
											return false
										}
										if st, ok := a.indexer.Stats(it.RepoID); ok && st.Indexing {
											return true
										}
										return false
									}
									nameColor := func() s.Color {
										sel := isSel()
										c1, c2, _ := tableRowColors(sel)
										if isIncomplete() {
											if sel {
												return c2
											}
											return p.muted
										}
										return c1
									}
									dirIconColor := func() s.Color {
										sel := isSel()
										_, c2, c3 := tableRowColors(sel)
										if isIncomplete() {
											if sel {
												return c2
											}
											return p.muted
										}
										return c3
									}
									ui.Row().Style(s.Align(s.Center), s.Gap(7)).Children(func() {
										if it.IsDir {
											ui.Icon(iconFolder).Style(s.FontSize(14), s.TextColor(dirIconColor))
										} else {
											ui.Icon(iconFile).Style(s.FontSize(14), s.TextColor(secondaryCol))
										}
										ui.Text(it.Path).Tooltip(it.FullHostPath()).Style(s.TextColor(nameColor), s.SingleLine(true))
									})
								case 1:
									if it.OnDisk {
										tableStatusPillDyn(isSel, locales.OnDisk(), s.Palette.Success, p.successSoft)
									} else {
										tableStatusPillDyn(isSel, locales.Deleted(), s.Palette.Danger, p.dangerSoft)
									}
								case 2:
									ui.Text(formatBytes(it.LatestSize)).Style(s.FontFeatures("tnum"), s.TextColor(primaryCol), s.SingleLine(true))
								case 3:
									ui.Text(intToStr(it.Versions)).Style(s.FontFeatures("tnum"), s.TextColor(primaryCol), s.SingleLine(true))
								case 4:
									ui.Text(formatShortTime(it.LastSeen)).Style(s.FontFeatures("tnum"), s.TextColor(secondaryCol), s.SingleLine(true))
								case 5:
									_ = iconAccentCol
									fullSrcText := it.Source.Path
									allRepos := a.searchAllReposSig.Peek()
									if allRepos && it.RepoName != "" {
										fullSrcText = "[" + it.RepoName + "] " + fullSrcText
									}
									srcText := fullSrcText
									if compact && !allRepos && it.Source.Path != "" && len([]rune(it.Source.Path)) > 16 {
										srcText = filepath.Base(it.Source.Path)
									}
									maxChars := 32
									if compact {
										maxChars = 18
									}
									ui.Text(shortenMiddle(srcText, maxChars)).Tooltip(fullSrcText).Style(s.TextColor(secondaryCol), s.SingleLine(true))
								}
							}).Sort(a.searchSortSig).Select(a.searchSelectedKeySig).CellMenu(func(m *ui.Menu, it index.SearchItem, _ int) {
								if !it.IsDir && a.desktopRunning {
									m.Item(locales.SaveFile()).OnClick(func() {
										go a.saveSingleObjectInteractive(it.RepoID, it.LatestObjectID, it.Name)
									})
								}
								m.Item(locales.Restore()).OnClick(func() {
									a.openRestoreModal(it.RepoID, it.LatestObjectID, it.Name)
								})
								if it.LatestSnapshotID != "" {
									m.Item(locales.OpenSnapshot()).OnClick(func() {
										a.openSnapshotByID(it.RepoID, it.Source, it.LatestSnapshotID)
									})
									m.Item(locales.CompareProgress()).OnClick(func() {
										a.openDiffForSource(it.Source, "", it.LatestSnapshotID)
									})
								}
								m.Separator()
								m.Item(locales.Copy()).OnClick(func() {
									if a.desktopRunning {
										mygo.Clipboard.WriteText(it.FullHostPath())
									}
									a.toast(locales.CopiedToClipboard(), false)
								})
							}).Style(s.Grow(1))
							tbl.Rows.KeepAccent()
						}).Style(s.Grow(1), s.Padding(0))

						renderPaginationBar("search", a.searchPageOffsetSig, a.searchPageSizeSig, func() int {
							return searchResultMemo.Get().TotalMatched
						}, func(next int) {
							a.searchPageOffset = next
							a.searchSelectedRow = -1
							a.searchSelectedKeySig.Set("")
						})
					})
				}

				ui.Show(inspectorOpenMemo, func() {
					ui.SplitPercent(a.searchDetailSplitSig, func() {
						ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Margin(0, 8, 0, 0)).Children(func() {
							buildTable(true)
						})
					}, func() {
						ui.Dynamic(func() {
							item := selectedItemMemo.Get()
							if item == nil {
								return
							}
							a.renderSearchInspector(*item)
						})
					}).Reset(64).Limits(ui.SplitLimits{FirstMin: 360, SecondMin: 280}).Style(s.Grow(1))
				}, func() {
					buildTable(false)
				})
			})
		})
	})
}

func (a *App) renderSearchInspector(item index.SearchItem) {
	p := paletteOf()

	verFilterSig := ui.NewSignal("")
	verLimitSig := ui.NewSignal(defaultVersionPageSize)

	watchChange(verFilterSig.Get, func(v, _ string) {
		a.searchVerFilter = v
		verLimitSig.Set(defaultVersionPageSize)
	})

	history := item.History
	if len(history) == 0 && a.indexer != nil {
		histKey := item.RepoID + "\x00" + item.Source.String() + "\x00" + item.Path + "\x00" + intToStr(item.Versions) + "\x00" + item.LatestSnapshotID
		if a.searchVerHistKey != histKey {
			a.searchVerHistKey = histKey
			a.searchVerHistSlice = a.indexer.ItemHistory(item)
		}
		history = a.searchVerHistSlice
	}
	verBadgeCount := max(item.Versions, len(history))

	itemIncomplete := false
	if a.indexer != nil && item.RepoID != "" {
		if st, ok := a.indexer.Stats(item.RepoID); ok && st.Indexing {
			itemIncomplete = true
		}
	}
	titleColor := p.text
	if itemIncomplete {
		titleColor = p.muted
	}

	card(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			if item.IsDir {
				ui.Icon(iconFolder).Style(s.FontSize(16), s.TextColor(p.accent))
			} else {
				ui.Icon(iconFile).Style(s.FontSize(16), s.TextColor(p.accent))
			}
			ui.Text(item.Name).Tooltip(item.Name).Style(s.FontSize(14), s.FontWeight(600), s.TextColor(titleColor), s.Grow(1), s.SingleLine(true))
			compactButton(locales.Close()).OnClick(func() {
				a.searchSelectedRow = -1
				a.searchSelectedKeySig.Set("")
			})
		})

		ui.Text(item.FullHostPath()).Selectable().Style(s.FontSize(11.5), s.TextColor(p.muted))

		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			if item.OnDisk {
				statusPill(locales.OnDisk(), s.Palette.Success, p.successSoft)
			} else {
				statusPill(locales.Deleted(), s.Palette.Danger, p.dangerSoft)
			}
			ui.Text(locales.FirstLastSeenSummary(formatShortTime(item.FirstSeen), formatShortTime(item.LastSeen))).
				Style(s.FontSize(11.5), s.TextColor(p.muted))
		})

		ui.Box().Style(s.Height(1), s.Background(p.border), s.NoShrink(true))
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(locales.VersionHistory()).Style(s.FontSize(12.5), s.FontWeight(600), s.Grow(1))
			ui.Badge(intToStr(verBadgeCount))
		})

		if len(history) > 4 {
			ui.SearchField(verFilterSig).
				Placeholder(locales.FilterNotesOrTime()).Key("ver-filter-" + item.Path)
		}

		ui.ScrollView().Key("ver-hist-" + item.Path).Style(s.Grow(1)).Children(func() {
			ui.Dynamic(func() {
				verFilter := strings.ToLower(strings.TrimSpace(verFilterSig.Get()))
				verLimit := verLimitSig.Get()
				if verLimit <= 0 {
					verLimit = defaultVersionPageSize
				}

				var matchedHistory []index.VersionRecord
				for _, ver := range history {
					if verFilter != "" {
						tsStr := strings.ToLower(formatTimestamp(ver.SnapshotTime))
						oidStr := strings.ToLower(ver.ObjectID)
						if !strings.Contains(tsStr, verFilter) && !strings.Contains(oidStr, verFilter) {
							continue
						}
					}
					matchedHistory = append(matchedHistory, ver)
				}

				totalVers := len(matchedHistory)
				visVers := matchedHistory
				if len(visVers) > verLimit {
					visVers = visVers[:verLimit]
				}

				ui.Column().Style(s.Gap(8)).Children(func() {
					for idx, ver := range visVers {
						v := ver
						ui.Column().Key(idx).
							Style(s.Padding(10, 12), s.Gap(6), s.Radius(7), s.Background(p.subtleBg)).
							Children(func() {
								ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
									ui.Text(formatTimestamp(v.SnapshotTime)).Style(s.FontSize(12), s.FontWeight(600), s.FontFeatures("tnum"), s.Grow(1), s.SingleLine(true))
									ui.Text(formatBytes(v.Size)).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(p.muted))
								})
								ui.Text(shortenMiddle(v.ObjectID, 28)).Tooltip(v.ObjectID).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.muted), s.SingleLine(true))
								ui.Row().Style(s.Gap(6), s.Justify(s.End), s.Wrap(true), s.Padding(2, 0, 0, 0)).Children(func() {
									if v.SnapshotID != "" && item.LatestSnapshotID != "" && v.SnapshotID != item.LatestSnapshotID {
										compactButton(locales.DiffLatest()).Tooltip(locales.CompareWithLatest()).Style(s.Padding(4, 10)).OnClick(func() {
											a.openDiffForSource(item.Source, v.SnapshotID, item.LatestSnapshotID)
										})
									}
									if v.SnapshotID != "" {
										compactButton(locales.Locate()).Tooltip(locales.OpenSnapshot()).Style(s.Padding(4, 10)).OnClick(func() {
											a.openSnapshotByID(item.RepoID, item.Source, v.SnapshotID)
										})
									}
									if !item.IsDir && a.desktopRunning {
										compactButton(locales.SaveProgress()).Tooltip(locales.SaveVersion()).Style(s.Padding(4, 10)).OnClick(func() {
											go a.saveSingleObjectInteractive(item.RepoID, v.ObjectID, item.Name)
										})
									}
									compactPrimaryButton(locales.Restore()).Style(s.Padding(4, 10)).OnClick(func() {
										a.openRestoreModal(item.RepoID, v.ObjectID, item.Name)
									})
								})
							})
					}

					if rem := totalVers - len(visVers); rem > 0 {
						ui.Row().Style(s.Gap(6), s.Justify(s.Center), s.Padding(4, 0)).Children(func() {
							compactButton(locales.LoadMoreRemaining(rem)).OnClick(func() {
								verLimitSig.Set(verLimit + defaultVersionPageSize)
							})
							if rem > defaultVersionPageSize {
								compactButton(locales.ShowAllCount(totalVers)).OnClick(func() {
									verLimitSig.Set(totalVers)
								})
							}
						})
					}
				})
			})
		})
	}).Style(s.Width(s.Fill), s.Height(s.Fill), s.Margin(0, 0, 0, 8))
}
