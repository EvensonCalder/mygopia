// @scope.file app.view_snapshots
// @hash sha256:1ea6208991e5b279
// @implements spec.desktop_ui sha256:3041bbdcf0b5a494
// @ref default github.com/egoist/mygo@1.0.0-beta.13
// @ref default github.com/egoist/mygo/ui@1.0.0-beta.13
// @ref default config.store sha256:add1bd0d0a6c1212
// @ref default index.diff sha256:bffd1e6ac38d6e3a
// @ref default index.engine sha256:1aea8ec7725d31ae
// @ref default kopia.client sha256:c1253141ff6ec455
// @ref default kopia.manager sha256:c66ee1f41b67a67c
// @ref default kopia.types sha256:06dd81559d688041
// @ref default app.cache sha256:071637d041aabb5a
// @ref default app.core sha256:18ce67fefb42ea26
// @ref default app.icons sha256:639721f195807998
// @ref default app.signals sha256:97e939efffd20a9f
// @ref default app.theme sha256:4dcb782a392be18d
// @ref default app.view_connect sha256:92da1e76047edf0d
// @ref default app.view_diff sha256:ba494c208a5ff0aa
// @ref default app.view_policies sha256:a1508ddf3101c100
// Snapshot timeline, directory tree browser, FUSE/WebDAV mount integration, and file restore modal.

package app

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mygopia/internal/config"
	"mygopia/internal/index"
	"mygopia/internal/kopia"
	"mygopia/locales"
)

func (a *App) syncSelectedSnapSignal() {
	if a.selectedSnapIdx >= 0 && a.selectedSnapIdx < len(a.snapshots) && a.snapshots[a.selectedSnapIdx] != nil {
		a.selectedSnapIDSig.Set(a.snapshots[a.selectedSnapIdx].ID)
	} else {
		a.selectedSnapIDSig.Set("")
	}
}

func (a *App) openSnapshotsForSource(src kopia.SourceInfo) {
	srcStr := src.String()
	if a.snapSourceStr != srcStr {
		a.snapSourceStr = srcStr
		a.snapSourceSig.Set(srcStr)
		a.selectedSnapIdx = -1
		a.selectedSnapIDSig.Set("")
		a.browserBreadcrumbs = nil
		a.setBrowserEntriesSlice(nil)
		bumpSig(a.snapDataRevSig)
	}
	a.activeNav = navSnapshots
	a.activeNavSig.Set(navSnapshots)
	a.reloadSnapshotsAsync()
}

func (a *App) openSnapshotByID(repoID string, src kopia.SourceInfo, snapID string) {
	if repoID != "" && repoID != a.settings.ActiveRepoID {
		a.activateRepo(repoID)
	}
	a.snapSourceStr = src.String()
	a.snapSourceSig.Set(a.snapSourceStr)
	a.activeNav = navSnapshots
	a.activeNavSig.Set(navSnapshots)

	if a.manager == nil {
		for i, sn := range a.snapshots {
			if sn.ID == snapID {
				a.selectedSnapIdx = i
				a.selectedSnapIDSig.Set(sn.ID)
				a.openSnapshotRoot(sn)
				break
			}
		}
		bumpSig(a.snapDataRevSig)
		return
	}

	targetRepo := a.settings.ActiveRepoID
	targetSourceStr := a.snapSourceStr
	includeIdentical := a.snapShowIdentical

	// Instant first-frame render if source snapshots are already cached
	seeded := false
	if cached, ok := a.lookupCachedSnapshots(targetRepo, targetSourceStr, includeIdentical); ok && len(cached) > 0 {
		seeded = true
		a.setSnapshotsSlice(cached)
		for i, sn := range cached {
			if sn.ID == snapID {
				a.selectedSnapIdx = i
				a.selectedSnapIDSig.Set(sn.ID)
				a.openSnapshotRoot(sn)
				bumpSig(a.snapDataRevSig)
				return
			}
		}
	}

	prof, st := a.activeRepoState()
	a.snapLoadSeq++
	seq := a.snapLoadSeq
	a.snapLoading = true
	a.snapLoadSlow = a.estimateSnapListSlow(prof, st, seeded)
	bumpSig(a.snapDataRevSig)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		snaps, err := a.fetchSnapshotsCoalesced(ctx, targetRepo, src, includeIdentical)
		if err != nil {
			a.uiUpdate(func() {
				if a.snapLoadSeq == seq {
					a.snapLoading = false
					a.snapLoadSlow = false
					bumpSig(a.snapDataRevSig)
				}
			})
			return
		}
		a.uiUpdate(func() {
			if a.snapLoadSeq != seq || a.settings.ActiveRepoID != targetRepo || a.snapSourceStr != targetSourceStr {
				return
			}
			a.snapLoading = false
			a.snapLoadSlow = false
			a.setSnapshotsSlice(snaps)
			idx := 0
			for i, sn := range snaps {
				if sn.ID == snapID {
					idx = i
					break
				}
			}
			if len(snaps) > 0 {
				a.selectedSnapIdx = idx
				a.selectedSnapIDSig.Set(snaps[idx].ID)
				a.openSnapshotRoot(snaps[idx])
			} else {
				a.selectedSnapIdx = -1
				a.selectedSnapIDSig.Set("")
				a.browserBreadcrumbs = nil
				a.setBrowserEntriesSlice(nil)
			}
			bumpSig(a.snapDataRevSig)
		})
	}()
}

func (a *App) reloadSnapshotsAsync() {
	repoID := a.settings.ActiveRepoID
	if a.manager == nil || repoID == "" {
		return
	}
	prof, st := a.activeRepoState()
	sources := st.SourceList()
	if len(sources) == 0 {
		return
	}
	var chosen *kopia.SourceInfo
	for _, s := range sources {
		if s.Source.String() == a.snapSourceStr {
			cp := s.Source
			chosen = &cp
			break
		}
	}
	if chosen == nil {
		cp := sources[0].Source
		chosen = &cp
		a.snapSourceStr = cp.String()
		a.snapSourceSig.Set(a.snapSourceStr)
	}

	includeIdentical := a.snapShowIdentical
	targetSource := *chosen
	targetSourceStr := targetSource.String()

	// Stale-While-Revalidate: if target source is already cached, render immediately in 0ms!
	seeded := false
	if cached, ok := a.lookupCachedSnapshots(repoID, targetSourceStr, includeIdentical); ok && len(cached) > 0 {
		seeded = true
		if !snapshotsEqual(a.snapshots, cached) {
			a.setSnapshotsSlice(cached)
			if a.selectedSnapIdx < 0 || a.selectedSnapIdx >= len(cached) {
				a.selectedSnapIdx = 0
				a.selectedSnapIDSig.Set(cached[0].ID)
				a.openSnapshotRoot(cached[0])
			}
		} else if a.selectedSnapIdx < 0 {
			a.selectedSnapIdx = 0
			a.selectedSnapIDSig.Set(cached[0].ID)
			a.openSnapshotRoot(cached[0])
		} else if len(a.browserBreadcrumbs) == 0 {
			a.openSnapshotRoot(cached[a.selectedSnapIdx])
		}
		bumpSig(a.snapDataRevSig)
	}

	if a.isActiveRepoSyncingOffline(prof, st) {
		a.snapLoading = false
		a.snapLoadSlow = false
		bumpSig(a.snapDataRevSig)
		return
	}

	var initialSnapID string
	if a.selectedSnapIdx >= 0 && a.selectedSnapIdx < len(a.snapshots) {
		initialSnapID = a.snapshots[a.selectedSnapIdx].ID
	}
	initialLeafOID := a.currentBrowserOID()

	a.snapLoadSeq++
	seq := a.snapLoadSeq
	a.snapLoading = true
	a.snapLoadSlow = a.estimateSnapListSlow(prof, st, seeded)
	bumpSig(a.snapDataRevSig)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		snaps, err := a.fetchSnapshotsCoalesced(ctx, repoID, targetSource, includeIdentical)
		if err != nil {
			a.uiUpdate(func() {
				if a.snapLoadSeq == seq {
					a.snapLoading = false
					a.snapLoadSlow = false
					bumpSig(a.snapDataRevSig)
				}
			})
			a.toast(err.Error(), true)
			return
		}
		a.uiUpdate(func() {
			if a.snapLoadSeq != seq || a.settings.ActiveRepoID != repoID || a.snapSourceStr != targetSourceStr {
				return
			}
			a.snapLoading = false
			a.snapLoadSlow = false

			// Fast no-op exit when background revalidation confirms cached snapshot list is already identical!
			if snapshotsEqual(a.snapshots, snaps) && a.selectedSnapIdx >= 0 && a.selectedSnapIdx < len(snaps) && len(a.browserBreadcrumbs) > 0 && len(a.browserEntries) > 0 {
				bumpSig(a.snapDataRevSig)
				return
			}

			var currentSnapID string
			if a.selectedSnapIdx >= 0 && a.selectedSnapIdx < len(a.snapshots) {
				currentSnapID = a.snapshots[a.selectedSnapIdx].ID
			}
			userChangedSelection := (currentSnapID != "" && currentSnapID != initialSnapID) ||
				(a.currentBrowserOID() != "" && a.currentBrowserOID() != initialLeafOID)

			wantSnapID := currentSnapID
			if wantSnapID == "" {
				wantSnapID = initialSnapID
			}

			a.setSnapshotsSlice(snaps)
			if len(snaps) == 0 {
				a.selectedSnapIdx = -1
				a.selectedSnapIDSig.Set("")
				a.browserBreadcrumbs = nil
				a.setBrowserEntriesSlice(nil)
				bumpSig(a.snapDataRevSig)
				return
			}
			preserved := -1
			if wantSnapID != "" {
				for i, sn := range snaps {
					if sn.ID == wantSnapID {
						preserved = i
						break
					}
				}
			}
			if preserved >= 0 {
				a.selectedSnapIdx = preserved
				a.selectedSnapIDSig.Set(snaps[preserved].ID)
				if userChangedSelection && len(a.browserBreadcrumbs) > 0 {
					bumpSig(a.snapDataRevSig)
					return
				}
				if len(a.browserBreadcrumbs) == 0 {
					a.openSnapshotRoot(snaps[preserved])
				} else {
					curOID := a.browserBreadcrumbs[len(a.browserBreadcrumbs)-1].OID
					if len(a.browserEntries) == 0 {
						a.loadDirectoryEntriesAsync(curOID)
					}
				}
			} else {
				a.selectedSnapIdx = 0
				a.selectedSnapIDSig.Set(snaps[0].ID)
				a.openSnapshotRoot(snaps[0])
			}
			bumpSig(a.snapDataRevSig)
		})
	}()
}

func (a *App) currentBrowserOID() string {
	if len(a.browserBreadcrumbs) > 0 {
		return a.browserBreadcrumbs[len(a.browserBreadcrumbs)-1].OID
	}
	if a.selectedSnapIdx >= 0 && a.selectedSnapIdx < len(a.snapshots) && a.snapshots[a.selectedSnapIdx] != nil {
		return a.snapshots[a.selectedSnapIdx].RootID
	}
	return ""
}

func (a *App) openSnapshotRoot(sn *kopia.Snapshot) {
	if sn == nil || sn.RootID == "" {
		return
	}
	a.browserBreadcrumbs = []dirCrumb{{Name: "", OID: sn.RootID}}
	a.browserFilter = ""
	a.browserFilterSig.Set("")
	a.browserPageOffset = 0
	a.browserPageOffsetSig.Set(0)
	a.browserSelectedRow = -1
	a.browserSelectedKeySig.Set("")
	a.loadDirectoryEntriesWithHint(sn.RootID, sn.Summary)
	bumpSig(a.snapDataRevSig)
}

func (a *App) loadDirectoryEntriesAsync(dirOID string) {
	a.loadDirectoryEntriesWithHint(dirOID, nil)
}

func (a *App) loadDirectoryEntriesWithHint(dirOID string, summary *kopia.DirectorySummary) {
	repoID := a.settings.ActiveRepoID
	if repoID == "" || dirOID == "" {
		return
	}
	a.browserLoadSeq++
	seq := a.browserLoadSeq
	a.browserSelectedRow = -1
	a.browserSelectedKeySig.Set("")

	// Fast synchronous path (< 20 µs): hit L1 LRU or bbolt DAG cache with zero network RPC or loading flicker!
	if a.indexer != nil {
		if cached, ok := a.indexer.LookupDirectory(repoID, dirOID); ok {
			a.browserLoading = false
			a.browserLoadSlow = false
			a.setBrowserEntriesSlice(index.ToKopiaDirEntries(cached))
			bumpSig(a.snapDataRevSig)
			return
		}
	}

	if a.manager == nil {
		bumpSig(a.snapDataRevSig)
		return
	}
	prof, st := a.activeRepoState()
	if a.isActiveRepoSyncingOffline(prof, st) {
		a.browserLoading = false
		a.browserLoadSlow = false
		bumpSig(a.snapDataRevSig)
		return
	}
	a.browserLoading = true
	a.browserLoadSlow = a.estimateDirLoadSlow(prof, st, summary)
	bumpSig(a.snapDataRevSig)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		entries, err := a.fetchDirectoryCoalesced(ctx, repoID, dirOID)
		if err != nil {
			a.uiUpdate(func() {
				if a.browserLoadSeq == seq {
					a.browserLoading = false
					a.browserLoadSlow = false
					a.setBrowserEntriesSlice(nil)
					bumpSig(a.snapDataRevSig)
				}
			})
			a.toast(err.Error(), true)
			return
		}
		a.uiUpdate(func() {
			if a.browserLoadSeq != seq || a.settings.ActiveRepoID != repoID || a.currentBrowserOID() != dirOID {
				return
			}
			a.browserLoading = false
			a.browserLoadSlow = false
			a.setBrowserEntriesSlice(entries)
			bumpSig(a.snapDataRevSig)
		})
	}()
}

func (a *App) renderSnapshotsView() {
	c := ui.Current()
	hasSourcesMemo := ui.NewMemo(func() bool {
		a.stateRev.Get()
		_, st := a.activeRepoState()
		return len(st.SourceList()) > 0
	})

	// Ensure initial source selection & snapshot fetch happens outside view construction.
	ensureInitialSnap := func() {
		_, st := a.activeRepoState()
		sources := st.SourceList()
		if len(sources) > 0 && a.snapSourceStr == "" {
			a.snapSourceStr = sources[0].Source.String()
			a.snapSourceSig.Set(a.snapSourceStr)
			a.reloadSnapshotsAsync()
		}
	}
	if hasSourcesMemo.Peek() && a.snapSourceStr == "" {
		c.Post(ensureInitialSnap)
	}
	watchChange(a.stateRev.Get, func(_, _ uint64) {
		ensureInitialSnap()
	})
	watchChange(a.snapSplitWidthSig.Get, func(v, _ float32) {
		a.snapSplitWidth = v
	})

	ui.Show(func() bool { return !hasSourcesMemo.Get() }, func() {
		ui.Dynamic(func() {
			a.stateRev.Get()
			prof, st := a.activeRepoState()
			if a.isActiveRepoSyncingOffline(prof, st) {
				emptyState(iconSnapshots, locales.ConnectingToRepository(), locales.EstablishingStorageConnectionHint(), "", nil)
				return
			}
			emptyState(iconSnapshots, locales.NoBackupSourcesYet(), locales.AddALocalFolderToStartEncrypted(), locales.AddFolder(), func() {
				a.switchNavTo(navBackups)
				a.addSourceModalOpen = true
				a.addSourceModalOpenSig.Set(true)
			})
		})
	}, func() {
		ui.Split(a.snapSplitWidthSig, func() {
			a.renderSnapshotTimelinePane()
		}, func() {
			a.renderSnapshotBrowserPane()
		}).Reset(285).
			Limits(ui.SplitLimits{FirstMin: 220, FirstMax: 460}).
			Style(style.Width(style.Fill), style.Height(style.Fill))
	})
}

func (a *App) hasActiveSnapTimelineFiltersReactive() bool {
	return a.snapTimePresetSig.Get() != timePresetAll ||
		strings.TrimSpace(a.snapYearFilterSig.Get()) != "" ||
		strings.TrimSpace(a.snapFilterTextSig.Get()) != "" ||
		a.snapPinnedOnlySig.Get()
}

func (a *App) resetSnapTimelineFilters() {
	a.snapTimePreset = timePresetAll
	a.snapYearFilter = ""
	a.snapDateFrom = time.Time{}
	a.snapDateFromText = ""
	a.snapDateTo = time.Time{}
	a.snapDateToText = ""
	a.snapFilterText = ""
	a.snapPinnedOnly = false
	a.snapDisplayLimit = defaultSnapshotPageSize

	a.snapTimePresetSig.Set(timePresetAll)
	a.snapYearFilterSig.Set("")
	a.snapDateFromTextSig.Set("")
	a.snapDateToTextSig.Set("")
	a.snapFilterTextSig.Set("")
	a.snapPinnedOnlySig.Set(false)
	a.snapDisplayLimitSig.Set(defaultSnapshotPageSize)
	bumpSig(a.snapDataRevSig)
}

func (a *App) ensureSelectedSnapInFiltered() {
	filteredIdx := a.filteredSnapshotIndices()
	if len(filteredIdx) == 0 {
		return
	}
	if !slices.Contains(filteredIdx, a.selectedSnapIdx) {
		a.selectedSnapIdx = filteredIdx[0]
		sn := a.snapshots[a.selectedSnapIdx]
		a.selectedSnapIDSig.Set(sn.ID)
		a.openSnapshotRoot(sn)
	}
}

func (a *App) renderSnapshotTimelinePane() {
	p := paletteOf()

	timePresetStrSig := ui.NewSignal(strconv.Itoa(a.snapTimePresetSig.Peek()))

	watchChange(a.snapSourceSig.Get, func(srcStr, prev string) {
		if srcStr == "" || srcStr == prev {
			return
		}
		if a.snapSourceStr != srcStr {
			a.snapSourceStr = srcStr
			a.selectedSnapIdx = -1
			a.selectedSnapIDSig.Set("")
			a.browserBreadcrumbs = nil
			a.setBrowserEntriesSlice(nil)
			a.snapDisplayLimit = defaultSnapshotPageSize
			a.snapDisplayLimitSig.Set(defaultSnapshotPageSize)
			a.reloadSnapshotsAsync()
		}
	})
	watchChange(timePresetStrSig.Get, func(v, _ string) {
		if idx, err := strconv.Atoi(v); err == nil {
			a.snapTimePreset = idx
			a.snapTimePresetSig.Set(idx)
			a.snapDisplayLimit = defaultSnapshotPageSize
			a.snapDisplayLimitSig.Set(defaultSnapshotPageSize)
			a.ensureSelectedSnapInFiltered()
		}
	})
	watchChange(a.snapTimePresetSig.Get, func(v, _ int) {
		a.snapTimePreset = v
		timePresetStrSig.Set(strconv.Itoa(v))
		a.ensureSelectedSnapInFiltered()
	})
	watchChange(a.snapYearFilterSig.Get, func(v, _ string) {
		a.snapYearFilter = v
		a.snapDisplayLimit = defaultSnapshotPageSize
		a.snapDisplayLimitSig.Set(defaultSnapshotPageSize)
		a.ensureSelectedSnapInFiltered()
	})
	watchChange(a.snapFilterTextSig.Get, func(v, _ string) {
		a.snapFilterText = v
		a.snapDisplayLimit = defaultSnapshotPageSize
		a.snapDisplayLimitSig.Set(defaultSnapshotPageSize)
		a.ensureSelectedSnapInFiltered()
	})
	watchChange(a.snapShowIdenticalSig.Get, func(v, prev bool) {
		if v == prev {
			return
		}
		a.snapShowIdentical = v
		a.reloadSnapshotsAsync()
	})
	watchChange(a.snapPinnedOnlySig.Get, func(v, _ bool) {
		a.snapPinnedOnly = v
		a.snapDisplayLimit = defaultSnapshotPageSize
		a.snapDisplayLimitSig.Set(defaultSnapshotPageSize)
		a.ensureSelectedSnapInFiltered()
	})
	watchChange(a.snapDisplayLimitSig.Get, func(v, _ int) {
		a.snapDisplayLimit = v
	})
	watchChange(a.selectedSnapIDSig.Get, func(snapID, prev string) {
		if snapID == "" || snapID == prev {
			return
		}
		for i, sn := range a.snapshots {
			if sn != nil && sn.ID == snapID {
				if a.selectedSnapIdx != i {
					a.selectedSnapIdx = i
					a.openSnapshotRoot(sn)
				}
				break
			}
		}
	})

	filteredSnapsMemo := ui.NewMemoFunc(func() []*kopia.Snapshot {
		a.snapDataRevSig.Get()
		a.stateRev.Get()
		a.snapTimePresetSig.Get()
		a.snapYearFilterSig.Get()
		a.snapDateFromTextSig.Get()
		a.snapDateToTextSig.Get()
		a.snapFilterTextSig.Get()
		a.snapPinnedOnlySig.Get()
		idxs := a.filteredSnapshotIndices()
		out := make([]*kopia.Snapshot, len(idxs))
		for i, idx := range idxs {
			out[i] = a.snapshots[idx]
		}
		return out
	}, nil)

	visibleSnapsMemo := ui.NewMemoFunc(func() []*kopia.Snapshot {
		all := filteredSnapsMemo.Get()
		lim := a.snapDisplayLimitSig.Get()
		if lim <= 0 {
			lim = defaultSnapshotPageSize
		}
		if len(all) > lim {
			return all[:lim]
		}
		return all
	}, nil)

	yearsMemo := ui.NewMemoFunc(func() []string {
		a.snapDataRevSig.Get()
		a.stateRev.Get()
		return snapshotYears(a.snapshots)
	}, nil)

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12), style.Gap(8), style.Background(p.cardBg)).Children(func() {
		// Source selector
		ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
			ui.SelectNamed(a.snapSourceSig, func() []string {
				a.stateRev.Get()
				_, st := a.activeRepoState()
				srcKeys, _ := sourceSelectOptions(st.SourceList(), st)
				return srcKeys
			}, func(v string) string {
				_, st := a.activeRepoState()
				srcKeys, srcLabels := sourceSelectOptions(st.SourceList(), st)
				for i, k := range srcKeys {
					if k == v && i < len(srcLabels) {
						return srcLabels[i]
					}
				}
				return v
			}).Key("snap-source-sel").Label(locales.SelectSource()).Tooltip(func() string {
				v := a.snapSourceSig.Get()
				if v == "" {
					return ""
				}
				a.stateRev.Get()
				_, st := a.activeRepoState()
				srcKeys, srcLabels := sourceSelectOptions(st.SourceList(), st)
				for i, k := range srcKeys {
					if k == v && i < len(srcLabels) {
						return srcLabels[i]
					}
				}
				return v
			}).Style(style.MinWidth(0), style.Grow(1))
		})

		// Time-range & multi-year quick jumper
		ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
			timeValues := []string{"0", "1", "2", "3", "4", "5", "6"}
			ui.SelectNamed(timePresetStrSig, timeValues, func(v string) string {
				labels := timeRangePresetLabels()
				if idx, err := strconv.Atoi(v); err == nil && idx >= 0 && idx < len(labels) {
					return labels[idx]
				}
				return labels[0]
			}).Key("snap-time-sel").Label(locales.TimeRange()).Style(style.MinWidth(0), style.Grow(1))

			ui.Show(func() bool { return len(yearsMemo.Get()) > 2 }, func() {
				ui.SelectNamed(a.snapYearFilterSig, func() []string {
					yrs := yearsMemo.Get()
					vals := make([]string, 0, len(yrs))
					vals = append(vals, "")
					if len(yrs) > 1 {
						vals = append(vals, yrs[1:]...)
					}
					return vals
				}, func(v string) string {
					if v == "" {
						return locales.AllYears()
					}
					return v
				}).Key("snap-year-sel").Style(style.MinWidth(0), style.Width(104), style.NoShrink(true))
			})
		})

		ui.Show(func() bool { return a.snapTimePresetSig.Get() == timePresetCustom }, func() {
			renderDateRangeInputs("snap", &a.snapDateFrom, a.snapDateFromTextSig, &a.snapDateTo, a.snapDateToTextSig, func() {
				a.snapDateFromText = a.snapDateFromTextSig.Peek()
				a.snapDateToText = a.snapDateToTextSig.Peek()
				a.snapDisplayLimit = defaultSnapshotPageSize
				a.snapDisplayLimitSig.Set(defaultSnapshotPageSize)
				a.ensureSelectedSnapInFiltered()
				bumpSig(a.snapDataRevSig)
			})
		})

		ui.SearchField(a.snapFilterTextSig).
			Placeholder(locales.FilterNotesOrTime()).Key("snap-note-filter")

		ui.Row().Style(style.Align(style.Center), style.Wrap(true), style.Gap(10)).Children(func() {
			ui.Checkbox(a.snapShowIdenticalSig, locales.ShowIdenticalSnapshots())
			ui.Checkbox(a.snapPinnedOnlySig, locales.PinnedOnly())
			ui.Show(a.hasActiveSnapTimelineFiltersReactive, func() {
				ui.Spacer()
				compactButton(locales.ResetFilters()).OnClick(func() {
					a.resetSnapTimelineFilters()
				})
			})
		})

		ui.Box().Style(style.Height(1), style.Background(p.border), style.NoShrink(true))

		// Snapshot list body
		listStateMemo := ui.NewMemo(func() int {
			a.snapDataRevSig.Get()
			if a.snapLoading && len(a.snapshots) == 0 {
				return 0 // loading
			}
			if len(a.snapshots) == 0 {
				return 1 // no snapshots
			}
			if len(filteredSnapsMemo.Get()) == 0 {
				return 2 // no matching filter results
			}
			return 3 // list ready
		})

		ui.DynamicOn(listStateMemo.Get, func(state int) {
			switch state {
			case 0:
				ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Text(locales.Loading()).Style(style.TextColor(p.muted))
				})
			case 1:
				emptyState(iconSnapshots, locales.NoSnapshotsForThisSource(), "", "", nil)
			case 2:
				emptyState(iconSearch, locales.NoMatchingItems(), "", locales.ResetFilters(), func() {
					a.resetSnapTimelineFilters()
				})
			default:
				ui.List(visibleSnapsMemo, func(sn *kopia.Snapshot) string { return sn.ID }, func(sn *kopia.Snapshot, r ui.ListRow) {
					fg := func() style.Color {
						c1, _, _ := tableRowColors(r.Selected())
						return c1
					}
					subFg := func() style.Color {
						_, c2, _ := tableRowColors(r.Selected())
						return c2
					}
					row := ui.Column().Key("snap-"+sn.ID).Style(style.Padding(8, 10), style.Gap(3)).Children(func() {
						ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
							ui.Text(formatTimestamp(sn.StartTime.Time)).Style(style.FontSize(12.5), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(fg), style.Grow(1), style.SingleLine(true))
							if len(sn.Pins) > 0 {
								tableStatusPillDyn(r.Selected, locales.Pinned(), p.accent, p.accentSoft)
							}
						})
						sizeStr := "—"
						filesStr := ""
						if sn.Summary != nil {
							sizeStr = formatBytes(sn.Summary.TotalFileSize)
							filesStr = intToStr(int(sn.Summary.TotalFileCount)) + " " + locales.Files()
						}
						ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
							ui.Text(sizeStr).Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(subFg))
							if filesStr != "" {
								ui.Text("· "+filesStr).Style(style.FontSize(11.5), style.TextColor(subFg), style.SingleLine(true))
							}
						})
						if sn.Description != "" {
							ui.Text(sn.Description).Tooltip(sn.Description).Style(style.FontSize(11), style.TextColor(subFg), style.SingleLine(true))
						}
					})

					row.ContextMenu(func(m *ui.Menu) {
						isPinned := len(sn.Pins) > 0
						pinLabel := locales.Pin()
						if isPinned {
							pinLabel = locales.Unpin()
						}
						m.Item(pinLabel).OnClick(func() {
							a.toggleSnapshotPinAction(sn)
						})
						m.Item(locales.EditNote()).OnClick(func() {
							a.editSnapID = sn.ID
							a.editSnapDesc = sn.Description
							a.editSnapPinned = isPinned
							a.editSnapModalOpen = true
							a.editSnapModalOpenSig.Set(true)
						})
						if len(a.snapshots) >= 2 && sn.ID != a.snapshots[0].ID {
							m.Item(locales.CompareWithLatest()).OnClick(func() {
								_, st := a.activeRepoState()
								src := parseTargetKey(a.snapSourceStr, st)
								a.openDiffForSource(src, sn.ID, a.snapshots[0].ID)
							})
						}
						m.Item(locales.Restore()).OnClick(func() {
							a.openRestoreModal(a.settings.ActiveRepoID, sn.RootID, "snapshot-"+sn.StartTime.Local().Format("20060102-1504"))
						})
						m.Separator()
						m.Item(locales.DeleteSnapshot()).OnClick(func() {
							a.deleteSnapshotAction(sn)
						})
					})
				}).Select(a.selectedSnapIDSig).KeepAccent().Style(style.Grow(1))

				// Lazy load / filter count footer
				ui.Dynamic(func() {
					totalFiltered := len(filteredSnapsMemo.Get())
					shownCount := len(visibleSnapsMemo.Get())
					remaining := totalFiltered - shownCount
					if remaining > 0 {
						ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
							compactButton(locales.LoadMoreRemaining(remaining)).Style(style.Grow(1)).OnClick(func() {
								next := a.snapDisplayLimitSig.Peek() + defaultSnapshotPageSize
								a.snapDisplayLimit = next
								a.snapDisplayLimitSig.Set(next)
							})
							if remaining > defaultSnapshotPageSize {
								compactButton(locales.ShowAllCount(totalFiltered)).OnClick(func() {
									a.snapDisplayLimit = totalFiltered
									a.snapDisplayLimitSig.Set(totalFiltered)
								})
							}
						})
					} else if totalFiltered != len(a.snapshots) {
						ui.Text(locales.FilteredOfTotalSnapshots(totalFiltered, len(a.snapshots))).Style(style.FontSize(11), style.TextColor(p.muted))
					}
				})
			}
		})
	})
}

func (a *App) filteredSnapshotIndices() []int {
	q := strings.ToLower(strings.TrimSpace(a.snapFilterText))
	yearFilter := strings.TrimSpace(a.snapYearFilter)
	fromDate := a.snapDateFrom
	if parsed, ok := parseFlexibleDate(a.snapDateFromText, false); ok {
		fromDate = parsed
	}
	toDate := a.snapDateTo
	if parsed, ok := parseFlexibleDate(a.snapDateToText, true); ok {
		toDate = parsed
	}
	mkey := snapTimelineMemoKey{
		rev:        a.snapshotsRev,
		timePreset: a.snapTimePreset,
		yearFilter: yearFilter,
		dateFrom:   fromDate.UnixNano(),
		dateTo:     toDate.UnixNano(),
		query:      q,
		pinnedOnly: a.snapPinnedOnly,
	}
	if a.snapMemoIdx != nil && a.snapMemoKey == mkey && a.snapTimePreset == timePresetAll {
		return a.snapMemoIdx
	}

	after, before := resolveTimeRangeBounds(a.snapTimePreset, fromDate, toDate)
	out := make([]int, 0, len(a.snapshots))
	for i, sn := range a.snapshots {
		if sn == nil {
			continue
		}
		if a.snapPinnedOnly && len(sn.Pins) == 0 {
			continue
		}
		t := sn.StartTime.Time
		if !after.IsZero() && t.Before(after) {
			continue
		}
		if !before.IsZero() && t.After(before) {
			continue
		}
		if yearFilter != "" && strconv.Itoa(sn.StartTime.Local().Year()) != yearFilter {
			continue
		}
		if q != "" && !snapshotMatchesTextQuery(sn, q) {
			continue
		}
		out = append(out, i)
	}
	a.snapMemoKey = mkey
	a.snapMemoIdx = out
	return out
}

func (a *App) renderSnapshotBrowserPane() {
	p := paletteOf()

	// Cmd+Up navigates up one directory level when inside a subdirectory.
	ui.Shortcut(ui.Cmd, ui.KeyUp, func() {
		if len(a.browserBreadcrumbs) > 1 {
			prevIdx := len(a.browserBreadcrumbs) - 2
			a.browserBreadcrumbs = a.browserBreadcrumbs[:prevIdx+1]
			a.browserPageOffset = 0
			a.browserPageOffsetSig.Set(0)
			a.loadDirectoryEntriesAsync(a.browserBreadcrumbs[prevIdx].OID)
			bumpSig(a.snapDataRevSig)
		}
	})

	sizePresetStrSig := ui.NewSignal(strconv.Itoa(a.browserSizePresetSig.Peek()))
	timePresetStrSig := ui.NewSignal(strconv.Itoa(a.browserTimePresetSig.Peek()))

	watchChange(a.browserFilterSig.Get, func(v, _ string) {
		a.browserFilter = v
		a.browserPageOffset = 0
		a.browserPageOffsetSig.Set(0)
	})
	watchChange(a.browserKindSegSig.Get, func(v, _ int) {
		a.browserKindSeg = v
		a.browserPageOffset = 0
		a.browserPageOffsetSig.Set(0)
	})
	watchChange(sizePresetStrSig.Get, func(v, _ string) {
		if idx, err := strconv.Atoi(v); err == nil {
			a.browserSizePreset = idx
			a.browserSizePresetSig.Set(idx)
			a.browserPageOffset = 0
			a.browserPageOffsetSig.Set(0)
		}
	})
	watchChange(a.browserSizePresetSig.Get, func(v, _ int) {
		a.browserSizePreset = v
		sizePresetStrSig.Set(strconv.Itoa(v))
	})
	watchChange(timePresetStrSig.Get, func(v, _ string) {
		if idx, err := strconv.Atoi(v); err == nil {
			a.browserTimePreset = idx
			a.browserTimePresetSig.Set(idx)
			a.browserPageOffset = 0
			a.browserPageOffsetSig.Set(0)
		}
	})
	watchChange(a.browserTimePresetSig.Get, func(v, _ int) {
		a.browserTimePreset = v
		timePresetStrSig.Set(strconv.Itoa(v))
	})
	watchChange(a.browserSortSig.Get, func(v, _ ui.SortOrder) {
		a.browserSort = v
	})
	watchChange(a.browserPageOffsetSig.Get, func(v, _ int) {
		a.browserPageOffset = v
	})

	selectedSnapMemo := ui.NewMemoFunc(func() *kopia.Snapshot {
		a.snapDataRevSig.Get()
		id := a.selectedSnapIDSig.Get()
		if id != "" {
			for _, sn := range a.snapshots {
				if sn != nil && sn.ID == id {
					return sn
				}
			}
		}
		if a.selectedSnapIdx >= 0 && a.selectedSnapIdx < len(a.snapshots) {
			return a.snapshots[a.selectedSnapIdx]
		}
		return nil
	}, nil)

	crumbsMemo := ui.NewMemoFunc(func() []string {
		a.snapDataRevSig.Get()
		a.langSig.Get()
		names := make([]string, len(a.browserBreadcrumbs))
		for i, cr := range a.browserBreadcrumbs {
			if i == 0 && cr.Name == "" {
				names[i] = locales.Root()
			} else {
				names[i] = cr.Name
			}
		}
		return names
	}, nil)

	filteredEntriesMemo := ui.NewMemoFunc(func() []*kopia.DirEntry {
		a.snapDataRevSig.Get()
		a.browserFilterSig.Get()
		a.browserKindSegSig.Get()
		a.browserSizePresetSig.Get()
		a.browserTimePresetSig.Get()
		a.browserDateFromTextSig.Get()
		a.browserDateToTextSig.Get()
		a.browserSortSig.Get()
		return a.filteredBrowserEntries()
	}, nil)

	pageEntriesMemo := ui.NewMemoFunc(func() []*kopia.DirEntry {
		filtered := filteredEntriesMemo.Get()
		total := len(filtered)
		if total == 0 {
			return nil
		}
		ps := a.browserPageSizeSig.Get()
		if ps <= 0 {
			ps = defaultTablePageSize
		}
		off := a.browserPageOffsetSig.Get()
		if off >= total {
			off = max(0, ((total-1)/ps)*ps)
		}
		if off < 0 {
			off = 0
		}
		end := min(total, off+ps)
		return filtered[off:end]
	}, nil)

	ui.Show(func() bool { return selectedSnapMemo.Get() == nil }, func() {
		emptyState(iconFolder, locales.SelectASnapshotToBrowseFiles(), "", "", nil)
	}, func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(14, 16), style.Gap(10)).Children(func() {
			// Snapshot Action Header (selected snapshot info on left, unbroken Action Toolbar on right)
			ui.Row().Style(style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8), style.Wrap(true)).Children(func() {
				ui.Dynamic(func() {
					a.stateRev.Get()
					a.snapDataRevSig.Get()
					sn := selectedSnapMemo.Get()
					if sn == nil {
						return
					}
					meta := formatTimestamp(sn.StartTime.Time)
					if sn.Summary != nil {
						meta += " · " + formatBytes(sn.Summary.TotalFileSize)
					}
					ui.Row().Style(style.Align(style.Center), style.Gap(8), style.NoShrink(true)).Children(func() {
						ui.Text(meta).Tooltip(meta).Style(style.FontSize(13), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true))
						if len(sn.Pins) > 0 {
							statusPill(locales.Pinned(), style.Palette.Accent, p.accentSoft)
						}
					})
				})

				ui.Dynamic(func() {
					a.stateRev.Get()
					a.snapDataRevSig.Get()
					sn := selectedSnapMemo.Get()
					if sn == nil {
						return
					}
					_, st := a.activeRepoState()
					currentOID := sn.RootID
					if len(a.browserBreadcrumbs) > 0 {
						currentOID = a.browserBreadcrumbs[len(a.browserBreadcrumbs)-1].OID
					}
					var mountedPath string
					for _, m := range st.Mounts {
						if m.Root == currentOID || m.Root == sn.RootID {
							mountedPath = m.Path
							break
						}
					}

					ui.Row().Style(style.Align(style.Center), style.Gap(6), style.NoShrink(true)).Children(func() {
						curSnapSrc := parseTargetKey(a.snapSourceStr, st)
						_, snapHasLocal := a.resolveLocalDiffDir(curSnapSrc, st)
						if len(a.snapshots) >= 2 || (len(a.snapshots) == 1 && snapHasLocal) {
							compactButton(locales.CompareProgress()).OnClick(func() {
								if sn.ID == a.snapshots[0].ID {
									if snapHasLocal {
										a.openDiffForSource(curSnapSrc, sn.ID, diffTargetLocalDir)
									} else if len(a.snapshots) >= 2 {
										a.openDiffForSource(curSnapSrc, a.snapshots[1].ID, a.snapshots[0].ID)
									}
								} else {
									a.openDiffForSource(curSnapSrc, sn.ID, a.snapshots[0].ID)
								}
							})
						}

						if mountedPath != "" {
							if a.desktopRunning {
								compactButton(locales.OpenMount()).OnClick(func() {
									_ = mygo.Shell.OpenPath(mountedPath)
								})
							}
							compactButton(locales.Unmount()).OnClick(func() {
								a.unmountAction(sn.RootID)
							})
						} else {
							compactButton(locales.Mount()).OnClick(func() {
								a.mountAction(sn.RootID)
							})
						}

						isPinned := len(sn.Pins) > 0
						pinBtnText := locales.Pin()
						if isPinned {
							pinBtnText = locales.Unpin()
						}
						compactButton(pinBtnText).OnClick(func() {
							a.toggleSnapshotPinAction(sn)
						})

						compactButton(locales.EditNote()).OnClick(func() {
							a.editSnapID = sn.ID
							a.editSnapDesc = sn.Description
							a.editSnapPinned = isPinned
							a.editSnapModalOpen = true
							a.editSnapModalOpenSig.Set(true)
						})

						compactPrimaryButton(locales.Restore()).OnClick(func() {
							defName := "restore"
							if len(a.browserBreadcrumbs) > 1 {
								defName = a.browserBreadcrumbs[len(a.browserBreadcrumbs)-1].Name
							}
							a.openRestoreModal(a.settings.ActiveRepoID, currentOID, defName)
						})
					})
				})
			})

			// Directory Entry Filter Bar (statically mounted)
			ui.Row().Style(style.Align(style.Center), style.Wrap(true), style.Gap(8)).Children(func() {
				ui.SearchField(a.browserFilterSig).
					Placeholder(locales.FilterCurrentFolder()).Key("dir-filter").
					Style(style.Grow(1), style.MinWidth(150))

				ui.Segmented(a.browserKindSegSig, locales.All(), locales.Files(), locales.Folders())

				sizeValues := []string{"0", "1", "2", "3", "4"}
				ui.SelectNamed(sizePresetStrSig, sizeValues, func(v string) string {
					labels := []string{locales.AnySize(), locales.SizeOver1MB(), locales.SizeOver10MB(), locales.SizeOver100MB(), locales.SizeOver1GB()}
					if idx, err := strconv.Atoi(v); err == nil && idx >= 0 && idx < len(labels) {
						return labels[idx]
					}
					return labels[0]
				}).Key("dir-size-sel").Style(style.Width(104))

				timeValues := []string{"0", "1", "2", "3", "4", "5", "6"}
				ui.SelectNamed(timePresetStrSig, timeValues, func(v string) string {
					labels := timeRangePresetLabels()
					if idx, err := strconv.Atoi(v); err == nil && idx >= 0 && idx < len(labels) {
						return labels[idx]
					}
					return labels[0]
				}).Key("dir-time-sel").Style(style.Width(118))

				ui.Show(func() bool {
					return a.browserFilterSig.Get() != "" ||
						a.browserKindSegSig.Get() != 0 ||
						a.browserSizePresetSig.Get() != 0 ||
						a.browserTimePresetSig.Get() != 0
				}, func() {
					compactButton(locales.ResetFilters()).OnClick(func() {
						a.browserFilter = ""
						a.browserKindSeg = 0
						a.browserSizePreset = 0
						a.browserTimePreset = 0
						a.browserDateFrom = time.Time{}
						a.browserDateFromText = ""
						a.browserDateTo = time.Time{}
						a.browserDateToText = ""
						a.browserPageOffset = 0

						a.browserFilterSig.Set("")
						a.browserKindSegSig.Set(0)
						a.browserSizePresetSig.Set(0)
						a.browserTimePresetSig.Set(0)
						a.browserDateFromTextSig.Set("")
						a.browserDateToTextSig.Set("")
						a.browserPageOffsetSig.Set(0)
						bumpSig(a.snapDataRevSig)
					})
				})
			})

			ui.Show(func() bool { return a.browserTimePresetSig.Get() == timePresetCustom }, func() {
				renderDateRangeInputs("dir", &a.browserDateFrom, a.browserDateFromTextSig, &a.browserDateTo, a.browserDateToTextSig, func() {
					a.browserDateFromText = a.browserDateFromTextSig.Peek()
					a.browserDateToText = a.browserDateToTextSig.Peek()
					a.browserPageOffset = 0
					a.browserPageOffsetSig.Set(0)
					bumpSig(a.snapDataRevSig)
				})
			})

			cols := []ui.TableColumn{
				{ID: "name", Title: locales.Name(), Width: 270, MinWidth: 160, Sortable: true},
				{ID: "size", Title: locales.Size(), Width: 96, Align: style.End, Sortable: true},
				{ID: "mtime", Title: locales.Modified(), Width: 172, Sortable: true},
				{ID: "oid", Title: locales.ObjectID(), Width: 150},
			}

			card(func() {
				// Integrated Directory Path Bar right atop the file list (keeps hierarchy navigation right next to files)
				ui.Row().Style(
					style.Align(style.Center), style.Gap(8), style.Wrap(true),
					style.Padding(7, 12), style.Background(p.subtleBg), style.NoShrink(true),
				).Children(func() {
					ui.Show(func() bool {
						a.snapDataRevSig.Get()
						return len(a.browserBreadcrumbs) > 1
					}, func() {
						compactButton(locales.Up()).OnClick(func() {
							if len(a.browserBreadcrumbs) > 1 {
								prevIdx := len(a.browserBreadcrumbs) - 2
								a.browserBreadcrumbs = a.browserBreadcrumbs[:prevIdx+1]
								a.browserPageOffset = 0
								a.browserPageOffsetSig.Set(0)
								a.loadDirectoryEntriesAsync(a.browserBreadcrumbs[prevIdx].OID)
								bumpSig(a.snapDataRevSig)
							}
						})
					})

					ui.Show(func() bool { return len(crumbsMemo.Get()) > 0 }, func() {
						ui.Breadcrumbs(crumbsMemo, func(chosenCrumb int) {
							if chosenCrumb >= 0 && chosenCrumb < len(a.browserBreadcrumbs) {
								a.browserBreadcrumbs = a.browserBreadcrumbs[:chosenCrumb+1]
								a.browserPageOffset = 0
								a.browserPageOffsetSig.Set(0)
								a.loadDirectoryEntriesAsync(a.browserBreadcrumbs[chosenCrumb].OID)
								bumpSig(a.snapDataRevSig)
							}
						}).Label(locales.Path()).Style(style.Wrap(true))
					})
				})
				ui.Box().Style(style.Height(1), style.Background(p.border), style.NoShrink(true))

				tbl := ui.Table(pageEntriesMemo, func(ent *kopia.DirEntry) string {
					return ent.Name + "\x00" + ent.ObjectID
				}, cols, func(ent *kopia.DirEntry, col int) {
					key := ent.Name + "\x00" + ent.ObjectID
					isSel := func() bool { return a.browserSelectedKeySig.Get() == key }
					primaryCol := func() style.Color {
						c1, _, _ := tableRowColors(isSel())
						return c1
					}
					secondaryCol := func() style.Color {
						_, c2, _ := tableRowColors(isSel())
						return c2
					}
					isIncomplete := func() bool {
						a.snapDataRevSig.Get()
						return a.browserLoading || (a.snapLoading && len(a.snapshots) == 0)
					}

					switch col {
					case 0:
						nameColor := func() style.Color {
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
						dirIconColor := func() style.Color {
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
						ui.Row().Style(style.Align(style.Center), style.Gap(7)).Children(func() {
							if ent.IsDir() {
								ui.Icon(iconFolder).Style(style.FontSize(14), style.TextColor(dirIconColor))
							} else {
								ui.Icon(iconFile).Style(style.FontSize(14), style.TextColor(secondaryCol))
							}
							ui.Text(ent.Name).Tooltip(ent.Name).Style(style.TextColor(nameColor), style.SingleLine(true))
						})
					case 1:
						ui.Text(formatBytes(ent.LogicalSize())).Style(style.FontFeatures("tnum"), style.TextColor(primaryCol), style.SingleLine(true))
					case 2:
						ui.Text(formatTimestamp(ent.ModTime.Time)).Style(style.FontFeatures("tnum"), style.TextColor(secondaryCol), style.SingleLine(true))
					case 3:
						ui.Text(shortenMiddle(ent.ObjectID, 16)).Tooltip(ent.ObjectID).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(secondaryCol), style.SingleLine(true))
					}
				}).Sort(a.browserSortSig).Select(a.browserSelectedKeySig).OnActivate(func(chosen *kopia.DirEntry) {
					if chosen == nil {
						return
					}
					if chosen.IsDir() {
						a.enterSubdirectory(chosen)
					} else if a.desktopRunning {
						go a.saveSingleObjectInteractive(a.settings.ActiveRepoID, chosen.ObjectID, chosen.Name)
					}
				}).CellMenu(func(m *ui.Menu, ent *kopia.DirEntry, _ int) {
					if ent.IsDir() {
						m.Item(locales.Browse()).OnClick(func() {
							a.enterSubdirectory(ent)
						})
					} else if a.desktopRunning {
						m.Item(locales.SaveFile()).OnClick(func() {
							go a.saveSingleObjectInteractive(a.settings.ActiveRepoID, ent.ObjectID, ent.Name)
						})
					}
					m.Item(locales.Restore()).OnClick(func() {
						a.openRestoreModal(a.settings.ActiveRepoID, ent.ObjectID, ent.Name)
					})
					m.Separator()
					m.Item(locales.CopyObjectID()).OnClick(func() {
						if a.desktopRunning {
							mygo.Clipboard.WriteText(ent.ObjectID)
						}
						a.toast(locales.CopiedToClipboard(), false)
					})
				}).Style(style.Grow(1))
				tbl.Rows.KeepAccent()
			}).Style(style.Grow(1), style.Padding(0), style.Gap(0))

			renderPaginationBar("dir-browser", a.browserPageOffsetSig, a.browserPageSizeSig, func() int {
				return len(filteredEntriesMemo.Get())
			}, func(next int) {
				a.browserPageOffset = next
				a.browserSelectedRow = -1
				a.browserSelectedKeySig.Set("")
			})
		})
	})
}

func (a *App) enterSubdirectory(ent *kopia.DirEntry) {
	if ent == nil || !ent.IsDir() || ent.ObjectID == "" {
		return
	}
	a.browserBreadcrumbs = append(a.browserBreadcrumbs, dirCrumb{Name: ent.Name, OID: ent.ObjectID})
	a.browserFilter = ""
	a.browserFilterSig.Set("")
	a.browserPageOffset = 0
	a.browserPageOffsetSig.Set(0)
	a.loadDirectoryEntriesWithHint(ent.ObjectID, ent.DirSummary)
	bumpSig(a.snapDataRevSig)
}

func (a *App) filteredBrowserEntries() []*kopia.DirEntry {
	q := strings.ToLower(strings.TrimSpace(a.browserFilter))
	col := a.browserSort.Column
	desc := a.browserSort.Descending
	fromDate := a.browserDateFrom
	if parsed, ok := parseFlexibleDate(a.browserDateFromText, false); ok {
		fromDate = parsed
	}
	toDate := a.browserDateTo
	if parsed, ok := parseFlexibleDate(a.browserDateToText, true); ok {
		toDate = parsed
	}
	mkey := browserFilterMemoKey{
		rev:        a.browserEntriesRev,
		query:      q,
		kindSeg:    a.browserKindSeg,
		sizePreset: a.browserSizePreset,
		timePreset: a.browserTimePreset,
		dateFrom:   fromDate.UnixNano(),
		dateTo:     toDate.UnixNano(),
		sortCol:    col,
		sortDesc:   desc,
	}
	if a.browserMemoEntries != nil && a.browserMemoKey == mkey && a.browserTimePreset == timePresetAll {
		return a.browserMemoEntries
	}

	minBytes := sizePresetBytes(a.browserSizePreset)
	after, before := resolveTimeRangeBounds(a.browserTimePreset, fromDate, toDate)

	out := make([]*kopia.DirEntry, 0, len(a.browserEntries))
	for _, e := range a.browserEntries {
		if a.browserKindSeg == 1 && e.IsDir() {
			continue
		}
		if a.browserKindSeg == 2 && !e.IsDir() {
			continue
		}
		if minBytes > 0 && e.LogicalSize() < minBytes {
			continue
		}
		if !after.IsZero() && e.ModTime.Time.Before(after) {
			continue
		}
		if !before.IsZero() && e.ModTime.Time.After(before) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(e.Name), q) {
			continue
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(x, y *kopia.DirEntry) int {
		if col == "name" || col == "" {
			if x.IsDir() != y.IsDir() {
				if x.IsDir() {
					return -1
				}
				return 1
			}
		}
		var c int
		switch col {
		case "size":
			c = cmp.Compare(x.LogicalSize(), y.LogicalSize())
		case "mtime":
			c = x.ModTime.Compare(y.ModTime.Time)
		default:
			c = index.CompareFoldPath(x.Name, y.Name)
		}
		if desc {
			c = -c
		}
		return c
	})
	a.browserMemoKey = mkey
	a.browserMemoEntries = out
	return out
}

func (a *App) openRestoreModal(repoID, rootOID, defaultName string) {
	if repoID == "" {
		repoID = a.settings.ActiveRepoID
	}
	a.restoreRepoID = repoID
	a.restoreTargetOID = rootOID
	a.restoreDefaultName = defaultName
	a.restoreMode = 0
	a.restoreDestPath = ""
	a.restoreModalOpen = true
	a.restoreModalOpenSig.Set(true)
}

func (a *App) renderSnapshotModals() {
	p := paletteOf()

	ui.Dialog(a.editSnapModalOpenSig, func(_ ui.Element) {
		descSig := fieldSignal(&a.editSnapDesc)
		pinnedSig := fieldSignal(&a.editSnapPinned)

		ui.Column().Style(style.Width(420), style.Gap(16)).Children(func() {
			ui.Text(locales.EditNote()).Style(style.FontSize(15.5), style.FontWeight(600))
			ui.Form(func() {
				ui.Field(locales.SnapshotNote(), func() {
					ui.TextInput(descSig).Key("snap-note-in").AutoFocus()
				})
				ui.Field("", func() {
					ui.Checkbox(pinnedSig, locales.Pinned())
				})
			})
			ui.Row().Style(style.Gap(8), style.Justify(style.End), style.Padding(4, 0, 0, 0)).Children(func() {
				ui.Button(locales.Cancel()).OnClick(func() {
					a.editSnapModalOpen = false
					a.editSnapModalOpenSig.Set(false)
				})
				ui.PrimaryButton(locales.SaveNote()).OnClick(func() {
					a.editSnapModalOpen = false
					a.editSnapModalOpenSig.Set(false)
					a.saveSnapshotEditAction(a.editSnapID, descSig.Peek(), pinnedSig.Peek())
				})
			})
		})
	})

	ui.Dialog(a.restoreModalOpenSig, func(_ ui.Element) {
		modeSig := fieldSignal(&a.restoreMode)
		destSig := fieldSignal(&a.restoreDestPath)
		overwriteFSig := fieldSignal(&a.restoreOverwriteF)
		overwriteDSig := fieldSignal(&a.restoreOverwriteD)
		incrementalSig := fieldSignal(&a.restoreIncremental)
		deleteExtraSig := fieldSignal(&a.restoreDeleteExtra)
		ignorePermSig := fieldSignal(&a.restoreIgnorePerm)
		skipOwnersSig := fieldSignal(&a.restoreSkipOwners)

		ui.Column().Style(style.Width(500), style.Gap(16)).Children(func() {
			ui.Text(locales.RestoreFromSnapshot()).Style(style.FontSize(15.5), style.FontWeight(600))
			ui.Row().Children(func() {
				ui.Segmented(modeSig, locales.RestoreToFolder(), locales.ExportAsZIPArchive(), locales.ExportAsTARArchive())
			})

			ui.Form(func() {
				ui.Field(locales.TargetDestination(), func() {
					ui.Row().Style(style.Gap(8)).Children(func() {
						ui.TextInput(destSig).Placeholder(func() string {
							placeholder := defaultRestorePlaceholder(a.restoreDefaultName)
							switch modeSig.Get() {
							case 1:
								placeholder += ".zip"
							case 2:
								placeholder += ".tar"
							}
							return placeholder
						}).Key("restore-dest").Style(style.Grow(1))
						if a.desktopRunning {
							ui.Button(locales.BrowsePicker()).OnClick(func() {
								if modeSig.Peek() == 0 {
									go a.pickDirectoryIntoSig(destSig)
								} else {
									ext := ".zip"
									if modeSig.Peek() == 2 {
										ext = ".tar"
									}
									go func() {
										savedPath, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
											Parent:      a.window,
											DefaultPath: a.restoreDefaultName + ext,
										})
										if err == nil && savedPath != "" {
											a.uiUpdate(func() {
												a.restoreDestPath = savedPath
												destSig.Set(savedPath)
											})
										}
									}()
								}
							})
						}
					})
				})
			})

			ui.Show(func() bool { return modeSig.Get() == 0 }, func() {
				ui.Column().Style(style.Padding(12, 14), style.Gap(8), style.Radius(8), style.Background(p.subtleBg), style.BorderWidth(1), style.BorderColor(p.borderSoft)).Children(func() {
					ui.Checkbox(overwriteFSig, locales.OverwriteExistingFiles())
					ui.Checkbox(overwriteDSig, locales.OverwriteExistingDirectories())
					ui.Checkbox(incrementalSig, locales.IncrementalSkipUnchangedFiles())
					ui.Checkbox(deleteExtraSig, locales.DeleteExtraFilesInTarget())
					ui.Checkbox(ignorePermSig, locales.IgnorePermissionErrors())
					ui.Checkbox(skipOwnersSig, locales.SkipRestoringFileOwners())
				})
			})

			ui.Row().Style(style.Gap(8), style.Justify(style.End), style.Padding(4, 0, 0, 0)).Children(func() {
				ui.Button(locales.Cancel()).OnClick(func() {
					a.restoreModalOpen = false
					a.restoreModalOpenSig.Set(false)
				})
				ui.PrimaryButton(locales.StartRestore()).Disabled(func() bool {
					return strings.TrimSpace(destSig.Get()) == ""
				}).OnClick(func() {
					a.restoreModalOpen = false
					a.restoreModalOpenSig.Set(false)
					a.executeRestoreAction()
				})
			})
		})
	})
}

func defaultRestorePlaceholder(defaultName string) string {
	name := strings.TrimSpace(defaultName)
	if name == "" {
		name = "restored-snapshot"
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "Downloads", name)
	}
	if runtime.GOOS == "windows" {
		return `C:\Users\User\Downloads\` + name
	}
	return "/home/user/Downloads/" + name
}

func (a *App) executeRestoreAction() {
	repoID := a.restoreRepoID
	if repoID == "" {
		repoID = a.settings.ActiveRepoID
	}
	if a.manager == nil || repoID == "" || a.restoreTargetOID == "" {
		return
	}
	dest := config.ExpandPath(a.restoreDestPath)
	req := kopia.RestoreRequest{
		Root: a.restoreTargetOID,
		Options: kopia.RestoreOptions{
			Incremental:  a.restoreIncremental,
			DeleteExtra:  a.restoreDeleteExtra,
			IgnoreErrors: false,
		},
	}
	switch a.restoreMode {
	case 1:
		req.ZipFile = dest
	case 2:
		req.TarFile = dest
	default:
		req.Filesystem = &kopia.FilesystemOutput{
			TargetPath:             dest,
			OverwriteFiles:         a.restoreOverwriteF,
			OverwriteDirectories:   a.restoreOverwriteD,
			OverwriteSymlinks:      true,
			IgnorePermissionErrors: a.restoreIgnorePerm,
			SkipOwners:             a.restoreSkipOwners,
		}
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cli, err := a.manager.ClientFor(ctx, repoID)
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		if _, err := cli.StartRestore(ctx, req); err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.manager.RefreshRepo(ctx, repoID, false)
		a.toast(locales.RestoreTaskStarted(), false)
	}()
}

func (a *App) saveSingleObjectInteractive(repoID, oid, defaultFilename string) {
	if !a.desktopRunning || oid == "" {
		return
	}
	if repoID == "" {
		repoID = a.settings.ActiveRepoID
	}
	savePath, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:      a.window,
		DefaultPath: filepath.Base(defaultFilename),
	})
	if err != nil || savePath == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cli, err := a.manager.ClientFor(ctx, repoID)
	if err != nil {
		a.toast(err.Error(), true)
		return
	}
	if err := cli.DownloadObjectToFile(ctx, oid, filepath.Base(defaultFilename), savePath); err != nil {
		a.toast(err.Error(), true)
		return
	}
	a.toast(locales.FileSavedTo(savePath), false)
}

func (a *App) toggleSnapshotPinAction(sn *kopia.Snapshot) {
	if sn == nil {
		return
	}
	req := kopia.EditSnapshotsRequest{Snapshots: []string{sn.ID}}
	if len(sn.Pins) > 0 {
		req.RemovePins = sn.Pins
	} else {
		req.AddPins = []string{"do-not-delete"}
	}
	a.runSnapshotEdit(req)
}

func (a *App) saveSnapshotEditAction(snapID, desc string, pinned bool) {
	req := kopia.EditSnapshotsRequest{
		Snapshots:      []string{snapID},
		NewDescription: &desc,
	}
	if pinned {
		req.AddPins = []string{"do-not-delete"}
	} else {
		req.RemovePins = []string{"do-not-delete"}
	}
	a.runSnapshotEdit(req)
}

func (a *App) runSnapshotEdit(req kopia.EditSnapshotsRequest) {
	repoID := a.settings.ActiveRepoID
	if a.manager == nil || repoID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cli, err := a.manager.ClientFor(ctx, repoID)
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		if err := cli.EditSnapshots(ctx, req); err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.invalidateRepoSnapshotsCache(repoID)
		a.toast(locales.SnapshotUpdated(), false)
		a.uiUpdate(func() {
			a.reloadSnapshotsAsync()
		})
	}()
}

func (a *App) deleteSnapshotAction(sn *kopia.Snapshot) {
	if sn == nil {
		return
	}
	repoID := a.settings.ActiveRepoID
	_, st := a.activeRepoState()
	var src kopia.SourceInfo
	for _, s := range st.SourceList() {
		if s.Source.String() == a.snapSourceStr {
			src = s.Source
			break
		}
	}
	go func() {
		if !a.confirmDestructive(locales.DeleteSnapshot()+" ("+formatTimestamp(sn.StartTime.Time)+")?", locales.Delete()) {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cli, err := a.manager.ClientFor(ctx, repoID)
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		err = cli.DeleteSnapshots(ctx, kopia.DeleteSnapshotsRequest{
			Source:              src,
			SnapshotManifestIDs: []string{sn.ID},
		})
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.invalidateRepoSnapshotsCache(repoID)
		a.toast(locales.SnapshotDeleted(), false)
		a.uiUpdate(func() {
			a.reloadSnapshotsAsync()
		})
	}()
}

func (a *App) mountAction(rootOID string) {
	repoID := a.settings.ActiveRepoID
	if a.manager == nil || repoID == "" || rootOID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cli, err := a.manager.ClientFor(ctx, repoID)
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		m, err := cli.MountSnapshot(ctx, rootOID)
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.manager.RefreshRepo(ctx, repoID, false)
		a.toast(locales.SnapshotMountedAt(m.Path), false)
		if a.desktopRunning && m.Path != "" {
			_ = mygo.Shell.OpenPath(m.Path)
		}
	}()
}

func (a *App) unmountAction(rootOID string) {
	repoID := a.settings.ActiveRepoID
	if a.manager == nil || repoID == "" || rootOID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cli, err := a.manager.ClientFor(ctx, repoID)
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		if err := cli.UnmountSnapshot(ctx, rootOID); err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.manager.RefreshRepo(ctx, repoID, false)
		a.toast(locales.SnapshotUnmounted(), false)
	}()
}
