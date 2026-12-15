// @scope.file app.view_diff
// @hash sha256:b282549bfa2d04b5
// @implements spec.desktop_ui sha256:3041bbdcf0b5a494
// @ref default github.com/egoist/mygo@1.0.0-beta.13
// @ref default github.com/egoist/mygo/ui@1.0.0-beta.13
// @ref default config.store sha256:b49642aa028d360a
// @ref default index.diff sha256:bffd1e6ac38d6e3a
// @ref default index.engine sha256:1aea8ec7725d31ae
// @ref default index.local_diff sha256:73771143aa5aa7f2
// @ref default kopia.client sha256:c1253141ff6ec455
// @ref default kopia.manager sha256:332d271a00525eae
// @ref default kopia.types sha256:06dd81559d688041
// @ref default app.cache sha256:6e5e1b91e6872ef4
// @ref default app.core sha256:4b20b4583728fa8f
// @ref default app.icons sha256:639721f195807998
// @ref default app.signals sha256:0be1f28dd5b20172
// @ref default app.theme sha256:a48a3ed3a37a7f99
// @ref default app.view_policies sha256:6b5f9d2f219d09b3
// @ref default app.view_snapshots sha256:163afbc0f55f66c9
// Snapshot-to-snapshot and snapshot-to-local-folder comparison view with inline LCS line diff preview.

package app

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mygopia/internal/index"
	"mygopia/internal/kopia"
	"mygopia/locales"
)

const (
	defaultTablePageSize    = 150
	defaultSnapshotPageSize = 40
	defaultVersionPageSize  = 25
)

// Shared time-range preset indices used by Snapshot Browser and Global Search.
const (
	timePresetAll = iota
	timePreset24h
	timePreset7d
	timePreset30d
	timePreset90d
	timePreset1y
	timePresetCustom
)

func timeRangePresetLabels() []string {
	return []string{
		locales.AllTime(),
		locales.Last24Hours(),
		locales.Last7Days(),
		locales.Last30Days(),
		locales.Last90Days(),
		locales.Last1Year(),
		locales.CustomDateRange(),
	}
}

func resolveTimeRangeBounds(preset int, customFrom, customTo time.Time) (after, before time.Time) {
	now := time.Now()
	switch preset {
	case timePreset24h:
		return now.Add(-24 * time.Hour), time.Time{}
	case timePreset7d:
		return now.AddDate(0, 0, -7), time.Time{}
	case timePreset30d:
		return now.AddDate(0, 0, -30), time.Time{}
	case timePreset90d:
		return now.AddDate(0, 0, -90), time.Time{}
	case timePreset1y:
		return now.AddDate(-1, 0, 0), time.Time{}
	case timePresetCustom:
		var a, b time.Time
		if !customFrom.IsZero() {
			y, m, d := customFrom.Date()
			a = time.Date(y, m, d, 0, 0, 0, 0, customFrom.Location())
		}
		if !customTo.IsZero() {
			y, m, d := customTo.Date()
			b = time.Date(y, m, d, 23, 59, 59, int(time.Second-time.Nanosecond), customTo.Location())
		}
		return a, b
	default:
		return time.Time{}, time.Time{}
	}
}

// parseFlexibleDate parses "YYYY-MM-DD", "YYYY/MM/DD", "YYYY-MM", or "YYYY" for fast 10-year date jumping.
func parseFlexibleDate(raw string, endOfPeriod bool) (time.Time, bool) {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "/", "-"))
	if s == "" {
		return time.Time{}, false
	}
	loc := time.Local
	if t, err := time.ParseInLocation("2006-01-02", s, loc); err == nil {
		return t, true
	}
	if t, err := time.ParseInLocation("2006-01", s, loc); err == nil {
		if endOfPeriod {
			return t.AddDate(0, 1, -1), true
		}
		return t, true
	}
	if len(s) == 4 {
		if y, err := strconv.Atoi(s); err == nil && y >= 1970 && y <= 2100 {
			if endOfPeriod {
				return time.Date(y, 12, 31, 0, 0, 0, 0, loc), true
			}
			return time.Date(y, 1, 1, 0, 0, 0, 0, loc), true
		}
	}
	return time.Time{}, false
}

// renderDateRangeInputs renders a unified fast-type ("YYYY-MM-DD" / "YYYY") input + compact calendar popover button pair.
func renderDateRangeInputs(
	keyPrefix string,
	fromDate *time.Time,
	fromTextSig *ui.Signal[string],
	toDate *time.Time,
	toTextSig *ui.Signal[string],
	onChange func(),
) {
	c := ui.Current()
	p := paletteOf()
	now := time.Now()

	initFrom := *fromDate
	if txt := fromTextSig.Peek(); txt != "" {
		if parsed, ok := parseFlexibleDate(txt, false); ok && initFrom.IsZero() {
			initFrom = parsed
		}
	}
	if initFrom.IsZero() {
		initFrom = now.AddDate(0, -1, 0)
		*fromDate = initFrom
	}
	if fromTextSig.Peek() == "" {
		defFromStr := initFrom.Format("2006-01-02")
		c.Post(func() {
			if fromTextSig.Peek() == "" {
				fromTextSig.Set(defFromStr)
			}
		})
	}

	initTo := *toDate
	if txt := toTextSig.Peek(); txt != "" {
		if parsed, ok := parseFlexibleDate(txt, true); ok && initTo.IsZero() {
			initTo = parsed
		}
	}
	if initTo.IsZero() {
		initTo = now
		*toDate = initTo
	}
	if toTextSig.Peek() == "" {
		defToStr := initTo.Format("2006-01-02")
		c.Post(func() {
			if toTextSig.Peek() == "" {
				toTextSig.Set(defToStr)
			}
		})
	}

	renderOneDateField := func(subKey, label string, initVal time.Time, dateVal *time.Time, textSig *ui.Signal[string], endOfPeriod bool) {
		calDateSig := ui.NewSignal(initVal)
		calOpenSig := ui.NewSignal(false)

		watchChange(textSig.Get, func(txt, prev string) {
			if txt == prev {
				return
			}
			if parsed, ok := parseFlexibleDate(txt, endOfPeriod); ok {
				*dateVal = parsed
				calDateSig.Set(parsed)
				if onChange != nil {
					onChange()
				}
			}
		})

		ui.Row().Key(keyPrefix+"-grp-"+subKey).Style(style.Align(style.Center), style.Gap(4)).Children(func() {
			ui.Text(label).Style(style.FontSize(11.5), style.TextColor(p.muted), style.SingleLine(true))
			ui.TextInput(textSig).
				Placeholder("YYYY-MM-DD").Key(keyPrefix+"-"+subKey+"-txt").
				Style(style.Width(100), style.MinWidth(0))
			calBtn := ui.Button("").Key(keyPrefix + "-" + subKey + "-calbtn").
				Label(label).
				Tooltip(label).
				Style(style.Padding(5, 7))
			calBtn.Children(func() {
				ui.Icon(iconCalendar).Style(style.FontSize(13.5), style.TextColor(p.muted))
			})
			calBtn.OnClick(func() {
				calOpenSig.Set(!calOpenSig.Peek())
			})
			ui.Popover(calBtn, calOpenSig, func(_ ui.Element) {
				ui.Calendar(calDateSig).OnChoose(func(day time.Time) {
					*dateVal = day
					textSig.Set(day.Format("2006-01-02"))
					calOpenSig.Set(false)
					if onChange != nil {
						onChange()
					}
				})
			})
		})
	}

	ui.Row().Style(style.Align(style.Center), style.Wrap(true), style.Gap(8)).Children(func() {
		renderOneDateField("from", locales.From(), initFrom, fromDate, fromTextSig, false)
		renderOneDateField("to", locales.To(), initTo, toDate, toTextSig, true)
	})
}

// renderPaginationBar renders a reactive page navigation footer whenever total > pageSize.
func renderPaginationBar(keyPrefix string, offsetSig *ui.Signal[int], pageSize int, totalFn func() int, onPageChange func(int)) {
	if pageSize <= 0 {
		pageSize = defaultTablePageSize
	}
	p := paletteOf()

	clampedOffset := func() (off, total, maxOffset int) {
		total = totalFn()
		off = offsetSig.Get()
		maxOffset = max(0, ((total-1)/pageSize)*pageSize)
		if off > maxOffset {
			off = maxOffset
		}
		if off < 0 {
			off = 0
		}
		return off, total, maxOffset
	}

	ui.Show(func() bool {
		total := totalFn()
		return total > pageSize || offsetSig.Get() > 0
	}, func() {
		ui.Row().Key(keyPrefix+"-pager").Style(style.Align(style.Center), style.Gap(8), style.Padding(2, 2, 0, 2)).Children(func() {
			ui.Text(func() string {
				off, total, _ := clampedOffset()
				if total <= 0 {
					return locales.ShowingRangeOfTotal(0, 0, 0)
				}
				return locales.ShowingRangeOfTotal(off+1, min(total, off+pageSize), total)
			}).Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(p.muted))
			ui.Spacer()
			compactButton(locales.Prev()).Disabled(func() bool {
				off, _, _ := clampedOffset()
				return off <= 0
			}).OnClick(func() {
				off, _, _ := clampedOffset()
				next := max(0, off-pageSize)
				offsetSig.Set(next)
				if onPageChange != nil {
					onPageChange(next)
				}
			})
			ui.Text(func() string {
				off, total, _ := clampedOffset()
				curPage := (off / pageSize) + 1
				totalPages := max(1, (total+pageSize-1)/pageSize)
				return locales.PageOfTotal(curPage, totalPages)
			}).Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(p.muted))
			compactButton(locales.Next()).Disabled(func() bool {
				off, total, _ := clampedOffset()
				return off+pageSize >= total
			}).OnClick(func() {
				off, _, maxOffset := clampedOffset()
				next := min(maxOffset, off+pageSize)
				offsetSig.Set(next)
				if onPageChange != nil {
					onPageChange(next)
				}
			})
		})
	})
}

// snapshotYears extracts distinct years (descending) from a snapshot list for instant multi-year jumping.
func snapshotYears(snaps []*kopia.Snapshot) []string {
	seen := make(map[int]bool, 8)
	var years []int
	for _, s := range snaps {
		if s == nil || s.StartTime.IsZero() {
			continue
		}
		y := s.StartTime.Local().Year()
		if !seen[y] {
			seen[y] = true
			years = append(years, y)
		}
	}
	slices.SortFunc(years, func(a, b int) int { return cmp.Compare(b, a) })
	out := make([]string, 0, len(years)+1)
	out = append(out, locales.AllYears())
	for _, y := range years {
		out = append(out, strconv.Itoa(y))
	}
	return out
}

// snapshotMatchesTextQuery checks if a snapshot matches a lowercase search query by timestamp, date, note, pin, or ID.
func snapshotMatchesTextQuery(sn *kopia.Snapshot, q string) bool {
	if sn == nil || q == "" {
		return true
	}
	t := sn.StartTime.Local()
	hay := strings.ToLower(
		formatTimestamp(sn.StartTime.Time) + " " +
			t.Format("2006/01/02 15:04:05") + " " +
			t.Format("2006-1-2") + " " +
			t.Format("2006/1/2") + " " +
			sn.Description + " " +
			strings.Join(sn.Pins, " ") + " " +
			sn.ID,
	)
	return strings.Contains(hay, q)
}

// ============================================================================
// Snapshot Diff View (Compare Two Snapshots of the Same Backup Source)
// ============================================================================

// diffTargetLocalDir is the virtual target snapshot ID representing the live local directory on disk
// (i.e. pending working-tree changes that the next backup will capture).
const diffTargetLocalDir = "__LOCAL_DIR__"

const (
	diffPresetNone = iota
	diffPresetLocal
	diffPresetPrev
	diffPreset7d
	diffPreset30d
	diffPresetOldest
)

// resolveLocalDiffDir returns the accessible local directory path for src when src belongs to this host
// (or has an explicit headless-test override in a.localDirOverrides).
func (a *App) resolveLocalDiffDir(src kopia.SourceInfo, st kopia.RepoSnapshotState) (string, bool) {
	if a.localDirOverrides != nil {
		if dir, ok := a.localDirOverrides[src.String()]; ok && dir != "" {
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				return dir, true
			}
		}
		if dir, ok := a.localDirOverrides[src.Path]; ok && dir != "" {
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				return dir, true
			}
		}
		return "", false
	}
	if a.manager == nil || strings.TrimSpace(src.Path) == "" {
		return "", false
	}
	if st.Sources != nil && (st.Sources.LocalHost != "" || st.Sources.LocalUsername != "") {
		if src.Host != "" && src.Host != st.Sources.LocalHost {
			return "", false
		}
		if src.UserName != "" && st.Sources.LocalUsername != "" && src.UserName != st.Sources.LocalUsername {
			return "", false
		}
	}
	clean := filepath.Clean(src.Path)
	info, err := os.Stat(clean)
	if err != nil || !info.IsDir() {
		return "", false
	}
	return clean, true
}

func localDiffOptionsFromPolicy(localDir string, pol *kopia.Policy) index.LocalDiffOptions {
	opts := index.LocalDiffOptions{
		LocalPath:              localDir,
		DotIgnoreFiles:         []string{".kopiaignore"},
		IgnoreCacheDirectories: true,
	}
	if pol == nil {
		return opts
	}
	fp := pol.FilesPolicy
	if len(fp.IgnoreRules) > 0 {
		opts.IgnoreRules = slices.Clone(fp.IgnoreRules)
	}
	if len(fp.DotIgnoreFiles) > 0 {
		opts.DotIgnoreFiles = slices.Clone(fp.DotIgnoreFiles)
	}
	if fp.IgnoreCacheDirectories != nil {
		opts.IgnoreCacheDirectories = *fp.IgnoreCacheDirectories
	}
	if fp.MaxFileSize > 0 {
		opts.MaxFileSize = fp.MaxFileSize
	}
	return opts
}

func (a *App) syncDiffPairSignals() {
	a.diffBaseSnapIDSig.Set(a.diffBaseSnapID)
	a.diffTargetSnapIDSig.Set(a.diffTargetSnapID)
	bumpSig(a.diffDataRevSig)
}

func (a *App) openDiffForSource(src kopia.SourceInfo, baseSnapID, targetSnapID string) {
	nextSrc := src.String()
	if a.diffSourceStr != nextSrc {
		a.diffSnapshots = nil
		a.diffActiveCalcKey = ""
	}
	a.diffSourceStr = nextSrc
	a.diffSourceSig.Set(nextSrc)
	a.diffBaseSnapID = baseSnapID
	a.diffTargetSnapID = targetSnapID
	a.diffActivePreset = diffPresetNone
	a.syncDiffPairSignals()
	a.activeNav = navDiff
	a.activeNavSig.Set(navDiff)
	a.reloadDiffSnapshotsAsync()
}

func (a *App) reloadDiffSnapshotsAsync() {
	repoID := a.settings.ActiveRepoID
	prof, st := a.activeRepoState()
	sources := st.SourceList()

	if a.manager == nil {
		// Headless / seeded mode: use seeded a.snapshots
		a.diffSnapshots = slices.Clone(a.snapshots)
		if a.diffSourceStr == "" && len(sources) > 0 {
			a.diffSourceStr = sources[0].Source.String()
			a.diffSourceSig.Set(a.diffSourceStr)
		}
		a.ensureDefaultDiffPair()
		a.runSnapshotDiffAsync()
		return
	}
	if repoID == "" || len(sources) == 0 {
		return
	}

	var chosen *kopia.SourceInfo
	for _, s := range sources {
		if s.Source.String() == a.diffSourceStr {
			cp := s.Source
			chosen = &cp
			break
		}
	}
	if chosen == nil {
		cp := sources[0].Source
		chosen = &cp
		a.diffSourceStr = cp.String()
		a.diffSourceSig.Set(a.diffSourceStr)
	}

	targetSource := *chosen
	targetSourceStr := targetSource.String()
	// Seed synchronously on Frame 0 from multi-source snapshot cache (or active Snapshot Browser list) for zero-wait switching.
	if len(a.diffSnapshots) == 0 {
		if cached, ok := a.lookupCachedSnapshots(repoID, targetSourceStr, true); ok && len(cached) > 0 {
			a.diffSnapshots = cached
		} else if a.snapSourceStr == targetSourceStr && len(a.snapshots) > 0 {
			a.diffSnapshots = slices.Clone(a.snapshots)
		}
	}
	seeded := len(a.diffSnapshots) > 0
	if seeded {
		a.ensureDefaultDiffPair()
		if makeDiffCalcKey(repoID, a.diffBaseSnapID, a.diffTargetSnapID) != a.diffActiveCalcKey {
			a.runSnapshotDiffAsync()
		}
	}
	initialBase := a.diffBaseSnapID
	initialTarget := a.diffTargetSnapID
	a.diffLoadSeq++
	seq := a.diffLoadSeq
	a.diffSnapLoading = true
	a.diffSnapSlow = a.estimateSnapListSlow(prof, st, seeded)
	bumpSig(a.diffDataRevSig)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		snaps, err := a.fetchSnapshotsCoalesced(ctx, repoID, targetSource, true)
		if err != nil {
			a.uiUpdate(func() {
				if a.diffLoadSeq == seq {
					a.diffSnapLoading = false
					a.diffSnapSlow = false
					bumpSig(a.diffDataRevSig)
				}
			})
			if !seeded {
				a.toast(err.Error(), true)
			}
			return
		}
		a.uiUpdate(func() {
			if a.diffLoadSeq != seq || a.settings.ActiveRepoID != repoID || a.diffSourceStr != targetSourceStr {
				return
			}
			a.diffSnapLoading = false
			a.diffSnapSlow = false
			if seeded && snapshotsEqual(a.diffSnapshots, snaps) {
				bumpSig(a.diffDataRevSig)
				return
			}
			a.diffSnapshots = snaps
			userChangedPair := (a.diffBaseSnapID != "" && a.diffBaseSnapID != initialBase) ||
				(a.diffTargetSnapID != "" && a.diffTargetSnapID != initialTarget)
			a.ensureDefaultDiffPair()
			if !userChangedPair && makeDiffCalcKey(repoID, a.diffBaseSnapID, a.diffTargetSnapID) != a.diffActiveCalcKey {
				a.runSnapshotDiffAsync()
			}
			bumpSig(a.diffDataRevSig)
		})
	}()
}

func (a *App) ensureDefaultDiffPair() {
	a.normalizeDiffPair("")
}

// normalizeDiffPair enforces chronological forward order (Base = Older, Target = Newer)
// so +Added and -Deleted semantics are never inverted.
// preferChangedSide may be "base", "target", or "".
func (a *App) normalizeDiffPair(preferChangedSide string) {
	snaps := a.diffSnapshots
	n := len(snaps)
	if n == 0 {
		a.diffBaseSnapID = ""
		a.diffTargetSnapID = ""
		a.diffActivePreset = diffPresetNone
		a.diffActiveCalcKey = ""
		a.setDiffSummary(index.DiffSummary{})
		a.syncDiffPairSignals()
		return
	}

	_, st := a.activeRepoState()
	src := parseTargetKey(a.diffSourceStr, st)
	_, hasLocal := a.resolveLocalDiffDir(src, st)

	indexOf := func(id string) int {
		if id == "" {
			return -1
		}
		for i, s := range snaps {
			if s.ID == id {
				return i
			}
		}
		return -1
	}

	// Virtual live local directory target is strictly newer than every snapshot (0 .. n-1).
	if a.diffTargetSnapID == diffTargetLocalDir {
		if hasLocal {
			idxBase := indexOf(a.diffBaseSnapID)
			if idxBase < 0 {
				idxBase = 0
			}
			a.diffBaseSnapID = snaps[idxBase].ID
			if idxBase == 0 {
				a.diffActivePreset = diffPresetLocal
			} else if a.diffActivePreset == diffPresetLocal {
				a.diffActivePreset = diffPresetNone
			}
			a.syncDiffPairSignals()
			return
		}
		a.diffTargetSnapID = ""
	}

	if n == 1 {
		if hasLocal {
			a.diffBaseSnapID = snaps[0].ID
			a.diffTargetSnapID = diffTargetLocalDir
			a.diffActivePreset = diffPresetLocal
			a.syncDiffPairSignals()
			return
		}
		a.diffTargetSnapID = snaps[0].ID
		a.diffBaseSnapID = snaps[0].ID
		a.diffActivePreset = diffPresetNone
		a.diffActiveCalcKey = ""
		a.setDiffSummary(index.DiffSummary{})
		a.syncDiffPairSignals()
		return
	}

	// snaps is sorted newest first: index 0 is newest, index n-1 is oldest.
	// Valid forward chronological order requires idxTarget < idxBase.
	idxTarget := indexOf(a.diffTargetSnapID)
	idxBase := indexOf(a.diffBaseSnapID)

	if idxTarget < 0 && idxBase < 0 {
		if hasLocal {
			a.diffBaseSnapID = snaps[0].ID
			a.diffTargetSnapID = diffTargetLocalDir
			a.diffActivePreset = diffPresetLocal
			a.syncDiffPairSignals()
			return
		}
		idxTarget = 0
		idxBase = 1
	} else if idxTarget < 0 {
		if idxBase == 0 {
			idxTarget = 0
			idxBase = 1
		} else {
			idxTarget = 0
		}
	} else if idxBase < 0 {
		if idxTarget >= n-1 {
			idxTarget = n - 2
			idxBase = n - 1
		} else {
			idxBase = idxTarget + 1
		}
	}

	if idxTarget > idxBase {
		switch preferChangedSide {
		case "base":
			if idxBase == 0 {
				idxTarget = 0
				idxBase = 1
			} else {
				idxTarget = 0
			}
		case "target":
			if idxTarget >= n-1 {
				idxTarget = n - 2
				idxBase = n - 1
			} else {
				idxBase = idxTarget + 1
			}
		default:
			idxTarget, idxBase = idxBase, idxTarget
		}
	}

	if idxTarget == idxBase {
		if preferChangedSide == "target" && idxTarget < n-1 {
			idxBase = idxTarget + 1
		} else if idxBase > 0 {
			idxTarget = 0
		} else {
			idxTarget = 0
			idxBase = 1
		}
	}

	a.diffTargetSnapID = snaps[idxTarget].ID
	a.diffBaseSnapID = snaps[idxBase].ID

	if a.diffActivePreset != diffPresetNone {
		if a.diffTargetSnapID != snaps[0].ID || a.diffBaseSnapID != a.presetDiffBaseID(a.diffActivePreset) {
			a.diffActivePreset = diffPresetNone
		}
	}
	if a.diffActivePreset == diffPresetNone && idxTarget == 0 && idxBase == 1 {
		a.diffActivePreset = diffPresetPrev
	}
	a.syncDiffPairSignals()
}

func (a *App) presetDiffBaseID(preset int) string {
	snaps := a.diffSnapshots
	if preset == diffPresetLocal {
		if len(snaps) >= 1 {
			return snaps[0].ID
		}
		return ""
	}
	if len(snaps) < 2 {
		return ""
	}
	switch preset {
	case diffPresetPrev:
		return snaps[1].ID
	case diffPresetOldest:
		return snaps[len(snaps)-1].ID
	case diffPreset7d, diffPreset30d:
		days := 7
		if preset == diffPreset30d {
			days = 30
		}
		cutoff := snaps[0].StartTime.Time.AddDate(0, 0, -days)
		chosen := snaps[len(snaps)-1]
		for _, s := range snaps[1:] {
			if !s.StartTime.Time.After(cutoff) {
				chosen = s
				break
			}
		}
		return chosen.ID
	default:
		return ""
	}
}

func (a *App) applyDiffQuickPreset(preset int) {
	snaps := a.diffSnapshots
	if preset == diffPresetLocal {
		if len(snaps) < 1 {
			return
		}
		_, st := a.activeRepoState()
		src := parseTargetKey(a.diffSourceStr, st)
		if _, ok := a.resolveLocalDiffDir(src, st); !ok {
			return
		}
		a.diffBaseSnapID = snaps[0].ID
		a.diffTargetSnapID = diffTargetLocalDir
		a.diffActivePreset = diffPresetLocal
		a.syncDiffPairSignals()
		a.runSnapshotDiffAsync()
		return
	}
	if len(snaps) < 2 {
		return
	}
	baseID := a.presetDiffBaseID(preset)
	if baseID == "" {
		return
	}
	a.diffTargetSnapID = snaps[0].ID
	a.diffBaseSnapID = baseID
	a.diffActivePreset = preset
	a.syncDiffPairSignals()
	a.runSnapshotDiffAsync()
}

func (a *App) findDiffSnapshot(id string) *kopia.Snapshot {
	for _, s := range a.diffSnapshots {
		if s.ID == id {
			return s
		}
	}
	return nil
}

func (a *App) runSnapshotDiffAsync() {
	snapA := a.findDiffSnapshot(a.diffBaseSnapID)
	a.diffPageOffset = 0
	a.diffPageOffsetSig.Set(0)
	a.diffSelectedRow = -1
	a.diffSelectedKeySig.Set("")

	repoID := a.settings.ActiveRepoID
	prof, st := a.activeRepoState()
	src := parseTargetKey(a.diffSourceStr, st)

	if a.diffTargetSnapID == diffTargetLocalDir {
		localDir, hasLocal := a.resolveLocalDiffDir(src, st)
		if snapA == nil || !hasLocal {
			a.diffCalcSeq++
			a.diffLoading = false
			a.diffCalcSlow = false
			a.diffActiveCalcKey = ""
			a.setDiffSummary(index.DiffSummary{})
			bumpSig(a.diffDataRevSig)
			return
		}
		a.diffActiveCalcKey = makeDiffCalcKey(repoID, snapA.ID, diffTargetLocalDir)
		if a.manager == nil {
			var effPol *kopia.Policy
			for _, p := range st.Policies {
				if p.Target.String() == src.String() && p.Policy != nil {
					effPol = p.Policy
					break
				}
			}
			sum, err := a.indexer.CompareSeededSnapshotWithLocalDir(repoID, src, snapA, localDiffOptionsFromPolicy(localDir, effPol))
			if err != nil {
				a.toast(err.Error(), true)
			}
			a.setDiffSummary(sum)
			bumpSig(a.diffDataRevSig)
			return
		}

		wantBaseID := snapA.ID
		rootA := snapA.RootID
		a.diffCalcSeq++
		seq := a.diffCalcSeq
		a.diffCalcSlow = a.estimateLocalDiffSlow(prof, st, repoID, snapA)
		a.diffLoading = true
		if a.diffCalcSlow {
			a.setDiffSummary(index.DiffSummary{})
		}
		bumpSig(a.diffDataRevSig)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			cli, err := a.manager.ClientFor(ctx, repoID)
			if err != nil {
				a.uiUpdate(func() {
					if a.diffCalcSeq == seq {
						a.diffLoading = false
						a.diffCalcSlow = false
						a.diffActiveCalcKey = ""
						a.setDiffSummary(index.DiffSummary{})
						bumpSig(a.diffDataRevSig)
					}
				})
				a.toast(err.Error(), true)
				return
			}
			effPol := a.fetchEffectivePolicyCoalesced(ctx, repoID, src)
			summary, err := a.indexer.CompareRootWithLocalDirStream(
				ctx,
				repoID,
				cli,
				rootA,
				localDiffOptionsFromPolicy(localDir, effPol),
				func(partial index.DiffSummary) {
					a.uiUpdate(func() {
						if a.diffCalcSeq != seq || a.settings.ActiveRepoID != repoID || a.diffBaseSnapID != wantBaseID || a.diffTargetSnapID != diffTargetLocalDir {
							return
						}
						a.setDiffSummary(partial)
						bumpSig(a.diffDataRevSig)
					})
				},
			)
			if err != nil {
				a.uiUpdate(func() {
					if a.diffCalcSeq == seq {
						a.diffLoading = false
						a.diffCalcSlow = false
						a.diffActiveCalcKey = ""
						a.setDiffSummary(index.DiffSummary{})
						bumpSig(a.diffDataRevSig)
					}
				})
				a.toast(err.Error(), true)
				return
			}
			a.uiUpdate(func() {
				if a.diffCalcSeq != seq || a.settings.ActiveRepoID != repoID || a.diffBaseSnapID != wantBaseID || a.diffTargetSnapID != diffTargetLocalDir {
					return
				}
				a.diffLoading = false
				a.diffCalcSlow = false
				a.setDiffSummary(summary)
				bumpSig(a.diffDataRevSig)
			})
		}()
		return
	}

	snapB := a.findDiffSnapshot(a.diffTargetSnapID)
	if snapA == nil || snapB == nil || snapA.ID == snapB.ID {
		a.diffCalcSeq++
		a.diffLoading = false
		a.diffCalcSlow = false
		a.diffActiveCalcKey = ""
		a.setDiffSummary(index.DiffSummary{})
		bumpSig(a.diffDataRevSig)
		return
	}

	a.diffActiveCalcKey = makeDiffCalcKey(repoID, snapA.ID, snapB.ID)
	if a.manager == nil {
		a.setDiffSummary(a.indexer.CompareSeededSnapshots(repoID, src, snapA, snapB))
		bumpSig(a.diffDataRevSig)
		return
	}

	wantBaseID, wantTargetID := snapA.ID, snapB.ID
	rootA, rootB := snapA.RootID, snapB.RootID
	if a.indexer != nil {
		if cached, ok := a.indexer.LookupDiff(repoID, rootA, rootB); ok {
			a.diffCalcSeq++
			a.diffLoading = false
			a.diffCalcSlow = false
			a.setDiffSummary(cached)
			bumpSig(a.diffDataRevSig)
			return
		}
	}

	a.diffCalcSeq++
	seq := a.diffCalcSeq
	a.diffCalcSlow = a.estimateSnapDiffSlow(prof, st, repoID, snapA, snapB)
	a.diffLoading = true
	if a.diffCalcSlow {
		a.setDiffSummary(index.DiffSummary{})
	}
	bumpSig(a.diffDataRevSig)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cli, err := a.manager.ClientFor(ctx, repoID)
		if err != nil {
			a.uiUpdate(func() {
				if a.diffCalcSeq == seq {
					a.diffLoading = false
					a.diffCalcSlow = false
					a.diffActiveCalcKey = ""
					a.setDiffSummary(index.DiffSummary{})
					bumpSig(a.diffDataRevSig)
				}
			})
			a.toast(err.Error(), true)
			return
		}
		summary, err := a.indexer.CompareRootsStream(
			ctx,
			repoID,
			cli,
			rootA,
			rootB,
			func(partial index.DiffSummary) {
				a.uiUpdate(func() {
					if a.diffCalcSeq != seq || a.settings.ActiveRepoID != repoID || a.diffBaseSnapID != wantBaseID || a.diffTargetSnapID != wantTargetID {
						return
					}
					a.setDiffSummary(partial)
					bumpSig(a.diffDataRevSig)
				})
			},
		)
		if err != nil {
			a.uiUpdate(func() {
				if a.diffCalcSeq == seq {
					a.diffLoading = false
					a.diffCalcSlow = false
					a.diffActiveCalcKey = ""
					a.setDiffSummary(index.DiffSummary{})
					bumpSig(a.diffDataRevSig)
				}
			})
			a.toast(err.Error(), true)
			return
		}
		a.uiUpdate(func() {
			if a.diffCalcSeq != seq || a.settings.ActiveRepoID != repoID || a.diffBaseSnapID != wantBaseID || a.diffTargetSnapID != wantTargetID {
				return
			}
			a.diffLoading = false
			a.diffCalcSlow = false
			a.setDiffSummary(summary)
			bumpSig(a.diffDataRevSig)
		})
	}()
}

// filteredDiffSnapshots returns all snapshots in diffSnapshots matching the active diffYearFilter and diffSnapSearch.
func (a *App) filteredDiffSnapshots() []*kopia.Snapshot {
	years := snapshotYears(a.diffSnapshots)
	curYear := a.diffYearFilter
	if curYear == "" || !slices.Contains(years, curYear) {
		curYear = years[0]
	}
	snapQuery := strings.ToLower(strings.TrimSpace(a.diffSnapSearch))
	var matched []*kopia.Snapshot
	for _, sn := range a.diffSnapshots {
		if curYear != years[0] && strconv.Itoa(sn.StartTime.Local().Year()) != curYear {
			continue
		}
		if snapQuery != "" && !snapshotMatchesTextQuery(sn, snapQuery) {
			continue
		}
		matched = append(matched, sn)
	}
	return matched
}

// applyDiffSnapshotFilterSelection automatically selects the best matching snapshot(s) when the user filters by year or note/time.
func (a *App) applyDiffSnapshotFilterSelection(matched []*kopia.Snapshot) {
	if len(matched) == 0 || len(a.diffSnapshots) == 0 {
		return
	}
	// If Target is the live local directory, filtering snapshots simply jumps Base Snapshot (Older) to the matched snapshot.
	if a.diffTargetSnapID == diffTargetLocalDir {
		for _, s := range matched {
			if s.ID == a.diffBaseSnapID {
				return
			}
		}
		chosenBase := matched[0]
		if a.diffBaseSnapID != chosenBase.ID {
			a.diffBaseSnapID = chosenBase.ID
			a.diffActivePreset = diffPresetNone
			a.normalizeDiffPair("base")
			a.runSnapshotDiffAsync()
		}
		return
	}
	if len(a.diffSnapshots) < 2 {
		return
	}
	// Keep Target on the latest snapshot unless the filter matched >= 2 snapshots and the user is browsing within a filtered year/group
	targetInMatched := false
	baseInMatched := false
	for _, s := range matched {
		if s.ID == a.diffTargetSnapID {
			targetInMatched = true
		}
		if s.ID == a.diffBaseSnapID {
			baseInMatched = true
		}
	}
	if baseInMatched && targetInMatched && a.diffBaseSnapID != a.diffTargetSnapID {
		return
	}
	if a.diffTargetSnapID == "" {
		a.diffTargetSnapID = a.diffSnapshots[0].ID
	}
	// Pick the first matched snapshot that differs from diffTargetSnapID as Base Snapshot (Older)
	chosenBase := matched[0]
	if chosenBase.ID == a.diffTargetSnapID {
		if len(matched) > 1 {
			chosenBase = matched[1]
		} else if a.diffSnapshots[0].ID != chosenBase.ID {
			a.diffTargetSnapID = a.diffSnapshots[0].ID
		} else if len(a.diffSnapshots) > 1 {
			a.diffTargetSnapID = chosenBase.ID
			chosenBase = a.diffSnapshots[1]
		}
	}
	if a.diffBaseSnapID != chosenBase.ID {
		a.diffBaseSnapID = chosenBase.ID
		a.diffActivePreset = diffPresetNone
		a.normalizeDiffPair("base")
		a.runSnapshotDiffAsync()
	}
}

func formatSnapshotOptionLabel(sn *kopia.Snapshot) string {
	if sn == nil {
		return "—"
	}
	parts := []string{formatTimestamp(sn.StartTime.Time)}
	if sn.Summary != nil {
		parts = append(parts, formatBytes(sn.Summary.TotalFileSize))
	}
	if sn.Description != "" {
		parts = append(parts, shortenMiddle(sn.Description, 26))
	}
	return strings.Join(parts, " · ")
}

func formatSnapshotOptionLabels(snaps []*kopia.Snapshot) []string {
	raw := make([]string, len(snaps))
	counts := make(map[string]int, len(snaps))
	for i, sn := range snaps {
		raw[i] = formatSnapshotOptionLabel(sn)
		counts[raw[i]]++
	}
	out := make([]string, len(snaps))
	for i, sn := range snaps {
		if sn != nil && counts[raw[i]] > 1 {
			out[i] = fmt.Sprintf("%s [%s]", raw[i], shortenMiddle(sn.ID, 8))
		} else {
			out[i] = raw[i]
		}
	}
	return out
}

type diffCandidateSet struct {
	localDir        string
	hasLocal        bool
	isTargetLocal   bool
	years           []string
	hasSnapFilter   bool
	matchedSnaps    []*kopia.Snapshot
	baseCandidates  []*kopia.Snapshot
	baseLabels      map[string]string
	baseIDs         []string
	targetOptionIDs []string
	targetLabels    map[string]string
}

func (a *App) computeDiffCandidates() diffCandidateSet {
	_, st := a.activeRepoState()
	curSrc := parseTargetKey(a.diffSourceStr, st)
	localDir, hasLocal := a.resolveLocalDiffDir(curSrc, st)
	isTargetLocal := a.diffTargetSnapID == diffTargetLocalDir && hasLocal

	years := snapshotYears(a.diffSnapshots)
	curYear := a.diffYearFilter
	if curYear == "" || !slices.Contains(years, curYear) {
		curYear = years[0]
	}

	snapQuery := strings.ToLower(strings.TrimSpace(a.diffSnapSearch))
	hasSnapFilter := curYear != years[0] || snapQuery != ""

	var matchedSnaps []*kopia.Snapshot
	var baseCandidates []*kopia.Snapshot
	var targetSnapCandidates []*kopia.Snapshot
	nSnaps := len(a.diffSnapshots)
	for idx, sn := range a.diffSnapshots {
		matches := true
		if curYear != years[0] && strconv.Itoa(sn.StartTime.Local().Year()) != curYear {
			matches = false
		}
		if matches && snapQuery != "" && !snapshotMatchesTextQuery(sn, snapQuery) {
			matches = false
		}
		if matches {
			matchedSnaps = append(matchedSnaps, sn)
		}
		if isTargetLocal || nSnaps < 2 || idx > 0 {
			if matches || sn.ID == a.diffBaseSnapID {
				baseCandidates = append(baseCandidates, sn)
			}
		}
		if nSnaps < 2 || idx < nSnaps-1 {
			if matches || sn.ID == a.diffTargetSnapID {
				targetSnapCandidates = append(targetSnapCandidates, sn)
			}
		}
	}

	baseLabelSlice := formatSnapshotOptionLabels(baseCandidates)
	targetSnapLabelSlice := formatSnapshotOptionLabels(targetSnapCandidates)

	baseIDs := make([]string, len(baseCandidates))
	baseLabels := make(map[string]string, len(baseCandidates))
	for i, sn := range baseCandidates {
		baseIDs[i] = sn.ID
		baseLabels[sn.ID] = baseLabelSlice[i]
	}

	var targetOptionIDs []string
	targetLabels := make(map[string]string, len(targetSnapCandidates)+1)
	if hasLocal && nSnaps >= 1 {
		targetOptionIDs = append(targetOptionIDs, diffTargetLocalDir)
		targetLabels[diffTargetLocalDir] = locales.CurrentLocalFolderNextBackup()
	}
	for i, sn := range targetSnapCandidates {
		if nSnaps == 1 && hasLocal {
			continue
		}
		targetOptionIDs = append(targetOptionIDs, sn.ID)
		targetLabels[sn.ID] = targetSnapLabelSlice[i]
	}

	return diffCandidateSet{
		localDir:        localDir,
		hasLocal:        hasLocal,
		isTargetLocal:   isTargetLocal,
		years:           years,
		hasSnapFilter:   hasSnapFilter,
		matchedSnaps:    matchedSnaps,
		baseCandidates:  baseCandidates,
		baseLabels:      baseLabels,
		baseIDs:         baseIDs,
		targetOptionIDs: targetOptionIDs,
		targetLabels:    targetLabels,
	}
}

func (a *App) renderDiffView() {
	c := ui.Current()
	p := paletteOf()

	ensureInitialDiff := func() {
		_, st := a.activeRepoState()
		sources := st.SourceList()
		if len(sources) == 0 {
			return
		}
		srcKeys, _ := sourceSelectOptions(sources, st)
		if a.diffSourceStr == "" || !slices.Contains(srcKeys, a.diffSourceStr) {
			a.diffSourceStr = srcKeys[0]
			a.diffSourceSig.Set(srcKeys[0])
			a.diffSnapshots = nil
			a.diffActiveCalcKey = ""
			a.diffBaseSnapID = ""
			a.diffTargetSnapID = ""
			a.diffActivePreset = diffPresetNone
			a.reloadDiffSnapshotsAsync()
		} else if len(a.diffSnapshots) == 0 && !a.diffSnapLoading && !a.diffLoading {
			a.reloadDiffSnapshotsAsync()
		} else if len(a.diffSnapshots) > 0 {
			prevBase, prevTarget := a.diffBaseSnapID, a.diffTargetSnapID
			a.normalizeDiffPair("")
			if a.diffBaseSnapID != prevBase || a.diffTargetSnapID != prevTarget || a.diffActiveCalcKey == "" {
				a.runSnapshotDiffAsync()
			}
		}
	}

	c.Post(ensureInitialDiff)
	watchChange(a.stateRev.Get, func(_, _ uint64) {
		ensureInitialDiff()
	})

	sizePresetStrSig := ui.NewSignal(strconv.Itoa(a.diffSizePresetSig.Peek()))
	timePresetStrSig := ui.NewSignal(strconv.Itoa(a.diffTimePresetSig.Peek()))

	watchChange(a.diffSourceSig.Get, func(srcStr, prev string) {
		if srcStr == "" || srcStr == prev || srcStr == a.diffSourceStr {
			return
		}
		a.diffSourceStr = srcStr
		a.diffSnapshots = nil
		a.diffActiveCalcKey = ""
		a.diffBaseSnapID = ""
		a.diffTargetSnapID = ""
		a.diffActivePreset = diffPresetNone
		a.reloadDiffSnapshotsAsync()
	})
	watchChange(a.diffBaseSnapIDSig.Get, func(baseID, prev string) {
		if baseID == "" || baseID == prev || baseID == a.diffBaseSnapID {
			return
		}
		a.diffBaseSnapID = baseID
		a.diffActivePreset = diffPresetNone
		a.normalizeDiffPair("base")
		a.runSnapshotDiffAsync()
	})
	watchChange(a.diffTargetSnapIDSig.Get, func(targetID, prev string) {
		if targetID == "" || targetID == prev || targetID == a.diffTargetSnapID {
			return
		}
		a.diffTargetSnapID = targetID
		a.diffActivePreset = diffPresetNone
		a.normalizeDiffPair("target")
		a.runSnapshotDiffAsync()
	})
	watchChange(a.diffYearFilterSig.Get, func(yr, prev string) {
		if yr == prev {
			return
		}
		a.diffYearFilter = yr
		a.applyDiffSnapshotFilterSelection(a.filteredDiffSnapshots())
		bumpSig(a.diffDataRevSig)
	})
	watchChange(a.diffSnapSearchSig.Get, func(q, prev string) {
		if q == prev {
			return
		}
		a.diffSnapSearch = q
		a.applyDiffSnapshotFilterSelection(a.filteredDiffSnapshots())
		bumpSig(a.diffDataRevSig)
	})
	watchChange(a.diffChangeSegSig.Get, func(v, _ int) {
		a.diffChangeSeg = v
		a.diffPageOffset = 0
		a.diffPageOffsetSig.Set(0)
	})
	watchChange(a.diffKindSegSig.Get, func(v, _ int) {
		a.diffKindSeg = v
		a.diffPageOffset = 0
		a.diffPageOffsetSig.Set(0)
	})
	watchChange(sizePresetStrSig.Get, func(v, _ string) {
		if idx, err := strconv.Atoi(v); err == nil {
			a.diffSizePreset = idx
			a.diffSizePresetSig.Set(idx)
			a.diffPageOffset = 0
			a.diffPageOffsetSig.Set(0)
		}
	})
	watchChange(a.diffSizePresetSig.Get, func(v, _ int) {
		a.diffSizePreset = v
		sizePresetStrSig.Set(strconv.Itoa(v))
	})
	watchChange(timePresetStrSig.Get, func(v, _ string) {
		if idx, err := strconv.Atoi(v); err == nil {
			a.diffTimePreset = idx
			a.diffTimePresetSig.Set(idx)
			a.diffPageOffset = 0
			a.diffPageOffsetSig.Set(0)
		}
	})
	watchChange(a.diffTimePresetSig.Get, func(v, _ int) {
		a.diffTimePreset = v
		timePresetStrSig.Set(strconv.Itoa(v))
	})
	watchChange(a.diffFilterQuerySig.Get, func(v, _ string) {
		a.diffFilterQuery = v
		a.diffPageOffset = 0
		a.diffPageOffsetSig.Set(0)
	})
	watchChange(a.diffIncludeExtsSig.Get, func(v, _ string) {
		a.diffIncludeExts = v
		a.diffPageOffset = 0
		a.diffPageOffsetSig.Set(0)
	})
	watchChange(a.diffSortSig.Get, func(v, _ ui.SortOrder) {
		a.diffSort = v
	})
	watchChange(a.diffPageOffsetSig.Get, func(v, _ int) {
		a.diffPageOffset = v
	})

	hasSourcesMemo := ui.NewMemo(func() bool {
		a.stateRev.Get()
		_, st := a.activeRepoState()
		return len(st.SourceList()) > 0
	})

	candidatesMemo := ui.NewMemoFunc(func() diffCandidateSet {
		a.stateRev.Get()
		a.diffDataRevSig.Get()
		a.diffSourceSig.Get()
		a.diffBaseSnapIDSig.Get()
		a.diffTargetSnapIDSig.Get()
		a.diffYearFilterSig.Get()
		a.diffSnapSearchSig.Get()
		a.langSig.Get()
		return a.computeDiffCandidates()
	}, nil)

	diffBodyStateMemo := ui.NewMemo(func() int {
		a.diffDataRevSig.Get()
		cand := candidatesMemo.Get()
		if (a.diffSnapLoading || a.diffLoading) && len(a.diffSnapshots) == 0 {
			return 0 // loading snapshots
		}
		if len(a.diffSnapshots) == 0 || (len(a.diffSnapshots) == 1 && !cand.hasLocal) {
			return 1 // need at least 2 snapshots
		}
		if a.diffBaseSnapID == a.diffTargetSnapID {
			return 2 // same snapshot selected
		}
		if a.diffLoading && len(a.diffSummary.Entries) == 0 {
			return 3 // comparing
		}
		return 4 // ready
	})

	filteredDiffMemo := ui.NewMemoFunc(func() []index.DiffEntry {
		a.diffDataRevSig.Get()
		a.diffChangeSegSig.Get()
		a.diffKindSegSig.Get()
		a.diffSizePresetSig.Get()
		a.diffTimePresetSig.Get()
		a.diffDateFromTextSig.Get()
		a.diffDateToTextSig.Get()
		a.diffFilterQuerySig.Get()
		a.diffIncludeExtsSig.Get()
		a.diffSortSig.Get()
		return a.filteredDiffEntries()
	}, nil)

	pageDiffMemo := ui.NewMemoFunc(func() []index.DiffEntry {
		filtered := filteredDiffMemo.Get()
		total := len(filtered)
		if total == 0 {
			return nil
		}
		off := a.diffPageOffsetSig.Get()
		if off >= total {
			off = max(0, ((total-1)/defaultTablePageSize)*defaultTablePageSize)
		}
		if off < 0 {
			off = 0
		}
		end := min(total, off+defaultTablePageSize)
		return filtered[off:end]
	}, nil)

	ui.Show(func() bool { return !hasSourcesMemo.Get() }, func() {
		emptyState(iconDiff, locales.NoBackupSourcesYet(), locales.AddALocalFolderToStartEncrypted(), locales.AddFolder(), func() {
			a.switchNavTo(navBackups)
			a.addSourceModalOpen = true
			a.addSourceModalOpenSig.Set(true)
		})
	}, func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16, 18), style.Gap(12)).Children(func() {
			// Top Snapshot Selector & Quick Presets Card (statically mounted)
			card(func() {
				// Row 1: Backup Source (left, grows to fit full path) + Quick Comparison Presets (right)
				ui.Row().Style(style.Align(style.Center), style.Wrap(true), style.Gap(10)).Children(func() {
					ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Grow(1), style.MinWidth(240)).Children(func() {
						ui.Text(locales.SelectSource()).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.muted), style.NoShrink(true))
						ui.SelectNamed(a.diffSourceSig, func() []string {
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
						}).Key("diff-src-sel").Tooltip(func() string {
							v := a.diffSourceSig.Get()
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
						}).Style(style.Grow(1), style.MinWidth(180), style.MaxWidth(420))
					})

					ui.Dynamic(func() {
						a.diffDataRevSig.Get()
						cand := candidatesMemo.Get()
						if !((cand.hasLocal && len(a.diffSnapshots) >= 1) || len(a.diffSnapshots) >= 2) {
							return
						}
						ui.Row().Style(style.Align(style.Center), style.Gap(5)).Children(func() {
							renderPresetBtn := func(label string, preset int) {
								if a.diffActivePreset == preset {
									compactPrimaryButton(label).OnClick(func() {
										a.applyDiffQuickPreset(preset)
									})
								} else {
									compactButton(label).OnClick(func() {
										a.applyDiffQuickPreset(preset)
									})
								}
							}
							if cand.hasLocal && len(a.diffSnapshots) >= 1 {
								renderPresetBtn(locales.LocalVsLatest(), diffPresetLocal)
							}
							if len(a.diffSnapshots) >= 2 {
								renderPresetBtn(locales.LatestVsPrevious(), diffPresetPrev)
								renderPresetBtn(locales.LatestVs7dAgo(), diffPreset7d)
								renderPresetBtn(locales.LatestVs30dAgo(), diffPreset30d)
								renderPresetBtn(locales.LatestVsOldest(), diffPresetOldest)
							}
						})
					})
				})

				// Row 2: Chronologically Fixed Base Snapshot (Older) -> Target Snapshot (Newer)
				ui.Show(func() bool {
					cand := candidatesMemo.Get()
					return len(cand.baseIDs) >= 1 && len(cand.targetOptionIDs) >= 1
				}, func() {
					ui.Row().Style(style.Align(style.Center), style.Wrap(true), style.Gap(10)).Children(func() {
						ui.Row().Style(style.Align(style.Center), style.Gap(6), style.Grow(1), style.MinWidth(240)).Children(func() {
							ui.Text(locales.BaseSnapshotOlder()).Style(style.FontSize(12), style.TextColor(p.muted), style.NoShrink(true))
							ui.SelectNamed(a.diffBaseSnapIDSig, func() []string {
								return candidatesMemo.Get().baseIDs
							}, func(id string) string {
								if lb, ok := candidatesMemo.Get().baseLabels[id]; ok {
									return lb
								}
								return id
							}).Key("diff-base-sel").Tooltip(func() string {
								id := a.diffBaseSnapIDSig.Get()
								if lb, ok := candidatesMemo.Get().baseLabels[id]; ok {
									return lb
								}
								return id
							}).Style(style.Grow(1))
						})

						ui.Text("→").Style(style.FontSize(14), style.FontWeight(600), style.TextColor(p.muted), style.Padding(0, 2), style.NoShrink(true))

						ui.Row().Style(style.Align(style.Center), style.Gap(6), style.Grow(1), style.MinWidth(240)).Children(func() {
							ui.Text(locales.TargetSnapshotNewer()).Style(style.FontSize(12), style.TextColor(p.muted), style.NoShrink(true))
							ui.SelectNamed(a.diffTargetSnapIDSig, func() []string {
								return candidatesMemo.Get().targetOptionIDs
							}, func(id string) string {
								if lb, ok := candidatesMemo.Get().targetLabels[id]; ok {
									return lb
								}
								return id
							}).Key("diff-target-sel").Tooltip(func() string {
								id := a.diffTargetSnapIDSig.Get()
								if lb, ok := candidatesMemo.Get().targetLabels[id]; ok {
									return lb
								}
								return id
							}).Style(style.Grow(1))
						})
					})
				})

				// Row 3: Multi-Year Jumper & Snapshot Note/Time Narrowing
				ui.Show(func() bool {
					a.diffDataRevSig.Get()
					return len(a.diffSnapshots) >= 2
				}, func() {
					ui.Row().Style(style.Align(style.Center), style.Wrap(true), style.Gap(8)).Children(func() {
						ui.Text(locales.FilterSnapshots()).Style(style.FontSize(12), style.TextColor(p.muted))
						ui.Show(func() bool { return len(candidatesMemo.Get().years) > 2 }, func() {
							ui.SelectNamed(a.diffYearFilterSig, func() []string {
								yrs := candidatesMemo.Get().years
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
							}).Key("diff-year-sel").Style(style.MinWidth(0), style.Width(108))
						})
						ui.SearchField(a.diffSnapSearchSig).
							Placeholder(locales.FilterSnapshotNotesOrTime()).Key("diff-snap-filter").
							Style(style.MinWidth(160), style.Width(236))

						ui.Show(func() bool { return candidatesMemo.Get().hasSnapFilter }, func() {
							ui.Dynamic(func() {
								cand := candidatesMemo.Get()
								if len(cand.matchedSnaps) == 0 {
									statusPill(locales.NoMatchingSnapshots(), style.Palette.Warning, p.warningSoft)
								} else {
									ui.Text(locales.FilteredOfTotalSnapshots(len(cand.matchedSnaps), len(a.diffSnapshots))).
										Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(p.muted), style.SingleLine(true))
								}
							})
							compactButton(locales.ResetFilters()).OnClick(func() {
								a.diffYearFilter = ""
								a.diffSnapSearch = ""
								a.diffYearFilterSig.Set("")
								a.diffSnapSearchSig.Set("")
								a.applyDiffSnapshotFilterSelection(a.filteredDiffSnapshots())
								bumpSig(a.diffDataRevSig)
							})
						})
					})
				})
			}).Style(style.Padding(12, 14), style.Gap(8))

			// Body section
			ui.DynamicOn(diffBodyStateMemo.Get, func(state int) {
				switch state {
				case 0:
					card(func() {
						ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
							ui.Text(locales.LoadingSnapshots()).Style(style.TextColor(p.muted))
						})
					}).Style(style.Grow(1))
				case 1:
					card(func() {
						emptyState(iconDiff, locales.NeedAtLeast2SnapshotsToCompare(), "", "", nil)
					}).Style(style.Grow(1))
				case 2:
					card(func() {
						emptyState(iconDiff, locales.SelectTwoDifferentSnapshotsToCompare(), "", "", nil)
					}).Style(style.Grow(1))
				case 3:
					card(func() {
						ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
							ui.Text(func() string {
								if candidatesMemo.Get().isTargetLocal {
									return locales.ComparingWithLocalFolder()
								}
								return locales.ComparingSnapshots()
							}).Style(style.TextColor(p.muted))
						})
					}).Style(style.Grow(1))
				default:
					// Summary Metric Cards (reactive on diffDataRevSig)
					ui.Dynamic(func() {
						a.diffDataRevSig.Get()
						sum := a.diffSummary
						totalChanged := len(sum.Entries)
						netSign := ""
						if sum.NetDeltaBytes > 0 {
							netSign = "+"
						} else if sum.NetDeltaBytes < 0 {
							netSign = "-"
						}
						netStr := netSign + formatBytes(absInt64(sum.NetDeltaBytes))
						if sum.NetDeltaBytes == 0 {
							netStr = "0 B"
						}
						ui.Row().Style(style.Wrap(true), style.Gap(12)).Children(func() {
							metricCard(locales.ChangedItems(), intToStr(totalChanged), locales.LabeledValue(locales.NetSizeDelta(), netStr))
							metricCard(locales.AddedFiles(), "+"+intToStr(sum.AddedCount), "+"+formatBytes(sum.AddedBytes))
							metricCard(locales.ModifiedFiles(), "~"+intToStr(sum.ModifiedCount), "")
							metricCard(locales.DeletedFiles(), "-"+intToStr(sum.DeletedCount), "-"+formatBytes(sum.RemovedBytes))
						})
					})

					// Diff Filter Row (statically mounted so typing never loses focus)
					ui.Row().Style(style.Align(style.Center), style.Wrap(true), style.Gap(6)).Children(func() {
						ui.Segmented(a.diffChangeSegSig, locales.AllChanges(), locales.Added(), locales.Changed(), locales.Deleted())
						ui.Segmented(a.diffKindSegSig, locales.All(), locales.Files(), locales.Folders())

						sizeValues := []string{"0", "1", "2", "3", "4"}
						ui.SelectNamed(sizePresetStrSig, sizeValues, func(v string) string {
							labels := []string{locales.AnySize(), locales.SizeOver1MB(), locales.SizeOver10MB(), locales.SizeOver100MB(), locales.SizeOver1GB()}
							if idx, err := strconv.Atoi(v); err == nil && idx >= 0 && idx < len(labels) {
								return labels[idx]
							}
							return labels[0]
						}).Key("diff-size-sel").Style(style.MinWidth(0), style.Width(104))

						timeValues := []string{"0", "1", "2", "3", "4", "5", "6"}
						ui.SelectNamed(timePresetStrSig, timeValues, func(v string) string {
							labels := timeRangePresetLabels()
							if idx, err := strconv.Atoi(v); err == nil && idx >= 0 && idx < len(labels) {
								return labels[idx]
							}
							return labels[0]
						}).Key("diff-time-sel").Style(style.MinWidth(0), style.Width(116))

						ui.SearchField(a.diffFilterQuerySig).
							Placeholder(locales.FilterPathNameOrTime()).Key("diff-path-q").
							Style(style.Grow(1), style.MinWidth(120))

						ui.TextInput(a.diffIncludeExtsSig).
							Placeholder(locales.ExtPdfZIP()).Key("diff-ext-q").
							Style(style.MinWidth(0), style.Width(112))

						ui.Show(func() bool {
							return a.diffChangeSegSig.Get() != 0 ||
								a.diffKindSegSig.Get() != 0 ||
								a.diffSizePresetSig.Get() != 0 ||
								a.diffTimePresetSig.Get() != 0 ||
								a.diffFilterQuerySig.Get() != "" ||
								a.diffIncludeExtsSig.Get() != ""
						}, func() {
							compactButton(locales.ResetFilters()).OnClick(func() {
								a.diffChangeSeg = 0
								a.diffKindSeg = 0
								a.diffSizePreset = 0
								a.diffTimePreset = 0
								a.diffDateFrom = time.Time{}
								a.diffDateFromText = ""
								a.diffDateTo = time.Time{}
								a.diffDateToText = ""
								a.diffFilterQuery = ""
								a.diffIncludeExts = ""
								a.diffPageOffset = 0

								a.diffChangeSegSig.Set(0)
								a.diffKindSegSig.Set(0)
								a.diffSizePresetSig.Set(0)
								a.diffTimePresetSig.Set(0)
								a.diffDateFromTextSig.Set("")
								a.diffDateToTextSig.Set("")
								a.diffFilterQuerySig.Set("")
								a.diffIncludeExtsSig.Set("")
								a.diffPageOffsetSig.Set(0)
								bumpSig(a.diffDataRevSig)
							})
						})
					})

					ui.Show(func() bool { return a.diffTimePresetSig.Get() == timePresetCustom }, func() {
						renderDateRangeInputs("diff", &a.diffDateFrom, a.diffDateFromTextSig, &a.diffDateTo, a.diffDateToTextSig, func() {
							a.diffDateFromText = a.diffDateFromTextSig.Peek()
							a.diffDateToText = a.diffDateToTextSig.Peek()
							a.diffPageOffset = 0
							a.diffPageOffsetSig.Set(0)
							bumpSig(a.diffDataRevSig)
						})
					})

					ui.Show(func() bool { return len(filteredDiffMemo.Get()) == 0 }, func() {
						card(func() {
							ui.Dynamic(func() {
								a.diffDataRevSig.Get()
								if len(a.diffSummary.Entries) == 0 {
									emptyState(iconDiff, locales.NoDifferencesBetweenTheSelectedSnapshots(), "", "", nil)
								} else {
									emptyState(iconSearch, locales.NoMatchingItems(), "", "", nil)
								}
							})
						}).Style(style.Grow(1))
					}, func() {
						cols := []ui.TableColumn{
							{ID: "kind", Title: locales.Change(), Width: 92, Sortable: true},
							{ID: "path", Title: locales.Path(), Width: 310, MinWidth: 160, Sortable: true},
							{ID: "old", Title: locales.OldSize(), Width: 102, Align: style.End, Sortable: true},
							{ID: "new", Title: locales.NewSize(), Width: 102, Align: style.End, Sortable: true},
							{ID: "delta", Title: locales.SizeDelta(), Width: 110, Align: style.End, Sortable: true},
							{ID: "mtime", Title: locales.Modified(), Width: 172, Sortable: true},
						}

						card(func() {
							tbl := ui.Table(pageDiffMemo, func(ent index.DiffEntry) string {
								return ent.Path
							}, cols, func(ent index.DiffEntry, col int) {
								isSel := func() bool { return a.diffSelectedKeySig.Get() == ent.Path }
								primaryCol := func() style.Color {
									c1, _, _ := tableRowColors(isSel())
									return c1
								}
								secondaryCol := func() style.Color {
									_, c2, _ := tableRowColors(isSel())
									return c2
								}
								isIncomplete := func() bool {
									a.diffDataRevSig.Get()
									return a.diffLoading || (a.diffSnapLoading && len(a.diffSnapshots) == 0)
								}

								switch col {
								case 0:
									switch ent.Kind {
									case index.DiffAdded:
										tableStatusPillDyn(isSel, "+ "+locales.Added(), style.Palette.Success, p.successSoft)
									case index.DiffModified:
										tableStatusPillDyn(isSel, "~ "+locales.Changed(), style.Palette.Warning, p.warningSoft)
									case index.DiffDeleted:
										tableStatusPillDyn(isSel, "- "+locales.Deleted(), style.Palette.Danger, p.dangerSoft)
									}
								case 1:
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
										if ent.IsDir {
											ui.Icon(iconFolder).Style(style.FontSize(14), style.TextColor(dirIconColor))
										} else {
											ui.Icon(iconFile).Style(style.FontSize(14), style.TextColor(secondaryCol))
										}
										ui.Text(ent.Path).Tooltip(ent.Path).Style(style.TextColor(nameColor), style.SingleLine(true))
									})
								case 2:
									if ent.Kind == index.DiffAdded {
										ui.Text("—").Style(style.TextColor(secondaryCol), style.SingleLine(true))
									} else {
										ui.Text(formatBytes(ent.OldSize)).Style(style.FontFeatures("tnum"), style.TextColor(secondaryCol), style.SingleLine(true))
									}
								case 3:
									if ent.Kind == index.DiffDeleted {
										ui.Text("—").Style(style.TextColor(secondaryCol), style.SingleLine(true))
									} else {
										ui.Text(formatBytes(ent.NewSize)).Style(style.FontFeatures("tnum"), style.TextColor(primaryCol), style.SingleLine(true))
									}
								case 4:
									deltaTxt := "0 B"
									if ent.SizeDelta > 0 {
										deltaTxt = "+" + formatBytes(ent.SizeDelta)
									} else if ent.SizeDelta < 0 {
										deltaTxt = "-" + formatBytes(absInt64(ent.SizeDelta))
									}
									deltaColor := func() style.Color {
										sel := isSel()
										c1, c2, _ := tableRowColors(sel)
										if ent.SizeDelta > 0 {
											if sel {
												return c1
											}
											return style.Palette.Success
										}
										if ent.SizeDelta < 0 {
											if sel {
												return c1
											}
											return style.Palette.Danger
										}
										return c2
									}
									ui.Text(deltaTxt).Style(style.FontFeatures("tnum"), style.TextColor(deltaColor), style.SingleLine(true))
								case 5:
									ui.Text(formatTimestamp(ent.EffectiveModTime())).Style(style.FontFeatures("tnum"), style.TextColor(secondaryCol), style.SingleLine(true))
								}
							}).Sort(a.diffSortSig).Select(a.diffSelectedKeySig).OnActivate(func(chosen index.DiffEntry) {
								cand := candidatesMemo.Peek()
								oid := chosen.NewObjectID
								if oid == "" {
									oid = chosen.OldObjectID
								}
								if oid != "" {
									if chosen.IsDir {
										a.openRestoreModal(a.settings.ActiveRepoID, oid, chosen.Name)
									} else if a.desktopRunning {
										go a.saveSingleObjectInteractive(a.settings.ActiveRepoID, oid, chosen.Name)
									}
								} else if cand.isTargetLocal && cand.hasLocal && chosen.Kind != index.DiffDeleted && a.desktopRunning {
									fullPath := filepath.Join(cand.localDir, filepath.FromSlash(chosen.Path))
									if chosen.IsDir {
										_ = mygo.Shell.OpenPath(fullPath)
									} else {
										mygo.Shell.ShowItemInFolder(fullPath)
									}
								}
							}).CellMenu(func(m *ui.Menu, ent index.DiffEntry, _ int) {
								cand := candidatesMemo.Peek()
								hasAction := false
								if cand.isTargetLocal && cand.hasLocal && ent.Kind != index.DiffDeleted && a.desktopRunning {
									hasAction = true
									m.Item(locales.RevealInFileManager()).OnClick(func() {
										fullPath := filepath.Join(cand.localDir, filepath.FromSlash(ent.Path))
										if ent.IsDir {
											_ = mygo.Shell.OpenPath(fullPath)
										} else {
											mygo.Shell.ShowItemInFolder(fullPath)
										}
									})
								}
								if ent.NewObjectID != "" {
									hasAction = true
									if !ent.IsDir && a.desktopRunning {
										m.Item(locales.SaveNewVersion()).OnClick(func() {
											go a.saveSingleObjectInteractive(a.settings.ActiveRepoID, ent.NewObjectID, ent.Name)
										})
									}
									m.Item(locales.RestoreNewVersion()).OnClick(func() {
										a.openRestoreModal(a.settings.ActiveRepoID, ent.NewObjectID, ent.Name)
									})
								}
								if ent.OldObjectID != "" {
									hasAction = true
									if !ent.IsDir && a.desktopRunning {
										m.Item(locales.SaveOldVersion()).OnClick(func() {
											go a.saveSingleObjectInteractive(a.settings.ActiveRepoID, ent.OldObjectID, ent.Name)
										})
									}
									m.Item(locales.RestoreOldVersion()).OnClick(func() {
										a.openRestoreModal(a.settings.ActiveRepoID, ent.OldObjectID, ent.Name)
									})
								}
								if hasAction {
									m.Separator()
								}
								m.Item(locales.Copy()).OnClick(func() {
									if a.desktopRunning {
										mygo.Clipboard.WriteText(ent.Path)
									}
									a.toast(locales.CopiedToClipboard(), false)
								})
							}).Style(style.Grow(1))
							tbl.Rows.KeepAccent()
						}).Style(style.Grow(1), style.Padding(0))

						renderPaginationBar("diff", a.diffPageOffsetSig, defaultTablePageSize, func() int {
							return len(filteredDiffMemo.Get())
						}, func(next int) {
							a.diffPageOffset = next
							a.diffSelectedRow = -1
							a.diffSelectedKeySig.Set("")
						})
					})
				}
			})
		})
	})
}

func (a *App) filteredDiffEntries() []index.DiffEntry {
	fromDate := a.diffDateFrom
	if parsed, ok := parseFlexibleDate(a.diffDateFromText, false); ok {
		fromDate = parsed
	}
	toDate := a.diffDateTo
	if parsed, ok := parseFlexibleDate(a.diffDateToText, true); ok {
		toDate = parsed
	}

	canMemo := a.diffTimePreset == timePresetAll || a.diffTimePreset == timePresetCustom
	var mkey diffFilterMemoKey
	if canMemo {
		var fromUnix, toUnix int64
		if a.diffTimePreset == timePresetCustom {
			fromUnix = fromDate.UnixNano()
			toUnix = toDate.UnixNano()
		}
		mkey = diffFilterMemoKey{
			rev:         a.diffSummaryRev,
			changeSeg:   a.diffChangeSeg,
			kindSeg:     a.diffKindSeg,
			sizePreset:  a.diffSizePreset,
			timePreset:  a.diffTimePreset,
			dateFrom:    fromUnix,
			dateTo:      toUnix,
			query:       a.diffFilterQuery,
			includeExts: a.diffIncludeExts,
			sortCol:     a.diffSort.Column,
			sortDesc:    a.diffSort.Descending,
		}
		if a.diffMemoEntries != nil && a.diffMemoKey == mkey {
			return a.diffMemoEntries
		}
	}

	q := strings.ToLower(strings.TrimSpace(a.diffFilterQuery))
	exts := parseSimpleExtFilter(a.diffIncludeExts)
	minBytes := sizePresetBytes(a.diffSizePreset)
	after, before := resolveTimeRangeBounds(a.diffTimePreset, fromDate, toDate)

	out := make([]index.DiffEntry, 0, len(a.diffSummary.Entries))
	for _, e := range a.diffSummary.Entries {
		switch a.diffChangeSeg {
		case 1:
			if e.Kind != index.DiffAdded {
				continue
			}
		case 2:
			if e.Kind != index.DiffModified {
				continue
			}
		case 3:
			if e.Kind != index.DiffDeleted {
				continue
			}
		}
		switch a.diffKindSeg {
		case 1:
			if e.IsDir {
				continue
			}
		case 2:
			if !e.IsDir {
				continue
			}
		}
		if minBytes > 0 && max(e.NewSize, e.OldSize) < minBytes {
			continue
		}
		mtime := e.EffectiveModTime()
		if !after.IsZero() && !mtime.IsZero() && mtime.Before(after) {
			continue
		}
		if !before.IsZero() && !mtime.IsZero() && mtime.After(before) {
			continue
		}
		if len(exts) > 0 && (e.IsDir || !exts[e.Ext]) {
			continue
		}
		if q != "" {
			mtLocal := mtime.Local()
			hay := strings.ToLower(
				e.Path + " " +
					formatTimestamp(mtime) + " " +
					mtLocal.Format("2006/01/02 15:04:05") + " " +
					mtLocal.Format("2006-1-2"),
			)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, e)
	}

	col := a.diffSort.Column
	desc := a.diffSort.Descending
	slices.SortFunc(out, func(x, y index.DiffEntry) int {
		var c int
		switch col {
		case "kind":
			c = cmp.Compare(x.Kind, y.Kind)
		case "old":
			c = cmp.Compare(x.OldSize, y.OldSize)
		case "new":
			c = cmp.Compare(x.NewSize, y.NewSize)
		case "delta":
			c = cmp.Compare(absInt64(x.SizeDelta), absInt64(y.SizeDelta))
		case "mtime":
			c = x.EffectiveModTime().Compare(y.EffectiveModTime())
		default:
			c = index.CompareFoldPath(x.Path, y.Path)
		}
		if desc {
			c = -c
		}
		if c != 0 {
			return c
		}
		return strings.Compare(x.Path, y.Path)
	})
	if canMemo {
		a.diffMemoKey = mkey
		a.diffMemoEntries = out
	}
	return out
}

func sizePresetBytes(preset int) int64 {
	switch preset {
	case 1:
		return 1024 * 1024
	case 2:
		return 10 * 1024 * 1024
	case 3:
		return 100 * 1024 * 1024
	case 4:
		return 1024 * 1024 * 1024
	default:
		return 0
	}
}

func parseSimpleExtFilter(raw string) map[string]bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t'
	})
	out := make(map[string]bool, len(parts))
	for _, p := range parts {
		clean := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(p), "."))
		if clean != "" {
			out[clean] = true
		}
	}
	return out
}

func absInt64(v int64) int64 {
	if v == math.MinInt64 {
		return math.MaxInt64
	}
	if v < 0 {
		return -v
	}
	return v
}
