// @scope.file app.signals
// @hash sha256:97e939efffd20a9f
// @implements spec.desktop_ui sha256:3041bbdcf0b5a494
// @ref default github.com/egoist/mygo@1.0.0-beta.13
// @ref default github.com/egoist/mygo/ui@1.0.0-beta.13
// @ref default app.core sha256:aa7838312eea0d1a
// @ref default app.locale sha256:0ce2d55e5d85d9b3
// Reactive MyGo 1.0 signal registry, change-only watch helpers, form field bindings, and async file/directory pickers.

package app

import (
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

type toastEvent struct {
	Seq   uint64
	Msg   string
	IsErr bool
}

// appSignals holds MyGo 1.0 reactive signals shared across App views and async handlers.
type appSignals struct {
	uiCtxAtom atomic.Pointer[ui.Context]

	// Global shell & theme/locale/zoom
	stateRev            *ui.Signal[uint64]
	activeNavSig        *ui.Signal[string]
	langSig             *ui.Signal[string]
	themeModeSig        *ui.Signal[string]
	accentSig           *ui.Signal[string]
	uiScaleSig          *ui.Signal[string]
	displayBoundsSig    *ui.Signal[mygo.Rectangle]
	sidebarCollapsedSig *ui.Signal[bool]
	sidebarLiveWidthSig *ui.Signal[float32]
	refreshRevSig       *ui.Signal[uint64]
	toastSig            *ui.Signal[toastEvent]
	fdaGrantedSig       *ui.Signal[bool]
	fdaDismissedSig     *ui.Signal[bool]
	mcpReadOnlySig      *ui.Signal[bool]
	cmdPalette          *command.State
	toastSeq            uint64

	// Modals
	connectModalOpenSig    *ui.Signal[bool]
	connectRevSig          *ui.Signal[uint64]
	addSourceModalOpenSig  *ui.Signal[bool]
	newSourcePathSig       *ui.Signal[string]
	newSourceSnapNowSig    *ui.Signal[bool]
	editSnapModalOpenSig   *ui.Signal[bool]
	restoreModalOpenSig    *ui.Signal[bool]
	addPolicyModalOpenSig  *ui.Signal[bool]
	newPolicyFolderPathSig *ui.Signal[string]

	// Snapshots & File Browser
	snapSplitWidthSig      *ui.Signal[float32]
	snapSourceSig          *ui.Signal[string]
	snapShowIdenticalSig   *ui.Signal[bool]
	snapTimePresetSig      *ui.Signal[int]
	snapYearFilterSig      *ui.Signal[string]
	snapDateFromTextSig    *ui.Signal[string]
	snapDateToTextSig      *ui.Signal[string]
	snapFilterTextSig      *ui.Signal[string]
	snapPinnedOnlySig      *ui.Signal[bool]
	snapDisplayLimitSig    *ui.Signal[int]
	selectedSnapIDSig      *ui.Signal[string]
	browserFilterSig       *ui.Signal[string]
	browserKindSegSig      *ui.Signal[int]
	browserSizePresetSig   *ui.Signal[int]
	browserTimePresetSig   *ui.Signal[int]
	browserDateFromTextSig *ui.Signal[string]
	browserDateToTextSig   *ui.Signal[string]
	browserPageOffsetSig   *ui.Signal[int]
	browserPageSizeSig     *ui.Signal[int]
	browserSelectedKeySig  *ui.Signal[string]
	browserSortSig         *ui.Signal[ui.SortOrder]
	snapDataRevSig         *ui.Signal[uint64]

	// Search
	searchQuerySig         *ui.Signal[string]
	searchAllReposSig      *ui.Signal[bool]
	searchSourceFilterSig  *ui.Signal[string]
	searchKindSegSig       *ui.Signal[int]
	searchStatusSegSig     *ui.Signal[int]
	searchMultiVersionSig  *ui.Signal[bool]
	searchSizePresetSig    *ui.Signal[int]
	searchMaxSizePresetSig *ui.Signal[int]
	searchTimePresetSig    *ui.Signal[int]
	searchDateFromTextSig  *ui.Signal[string]
	searchDateToTextSig    *ui.Signal[string]
	searchPathPrefixSig    *ui.Signal[string]
	searchIncludeExtsSig   *ui.Signal[string]
	searchExcludeExtsSig   *ui.Signal[string]
	searchShowAdvancedSig  *ui.Signal[bool]
	searchPageOffsetSig    *ui.Signal[int]
	searchPageSizeSig      *ui.Signal[int]
	searchSelectedKeySig   *ui.Signal[string]
	searchSortSig          *ui.Signal[ui.SortOrder]
	searchDetailSplitSig   *ui.Signal[float32]
	searchVerFilterSig     *ui.Signal[string]
	searchVerLimitSig      *ui.Signal[int]
	searchDataRevSig       *ui.Signal[uint64]
	searchFocusSeqSig      *ui.Signal[uint64]

	// Snapshot Diff
	diffSourceSig       *ui.Signal[string]
	diffBaseSnapIDSig   *ui.Signal[string]
	diffTargetSnapIDSig *ui.Signal[string]
	diffYearFilterSig   *ui.Signal[string]
	diffSnapSearchSig   *ui.Signal[string]
	diffChangeSegSig    *ui.Signal[int]
	diffKindSegSig      *ui.Signal[int]
	diffSizePresetSig   *ui.Signal[int]
	diffTimePresetSig   *ui.Signal[int]
	diffDateFromTextSig *ui.Signal[string]
	diffDateToTextSig   *ui.Signal[string]
	diffFilterQuerySig  *ui.Signal[string]
	diffIncludeExtsSig  *ui.Signal[string]
	diffSelectedKeySig  *ui.Signal[string]
	diffSortSig         *ui.Signal[ui.SortOrder]
	diffPageOffsetSig   *ui.Signal[int]
	diffPageSizeSig     *ui.Signal[int]
	diffDataRevSig      *ui.Signal[uint64]

	// Policies Studio
	policySplitWidthSig *ui.Signal[float32]
	policyTabSig        *ui.Signal[int]
	policyDataRevSig    *ui.Signal[uint64]

	// Tasks, Repository, Settings
	tasksTabSig       *ui.Signal[int]
	selectedTaskIDSig *ui.Signal[string]
	tasksDataRevSig   *ui.Signal[uint64]
	repoTabSig        *ui.Signal[int]
	repoDataRevSig    *ui.Signal[uint64]
	settingsRevSig    *ui.Signal[uint64]
}

func (a *App) initSignals() {
	resolvedLang := ResolveLanguage(a.settings.Language, a.preferredLangs)
	a.stateRev = ui.NewSignal(uint64(0))
	a.activeNavSig = ui.NewSignal(a.activeNav)
	a.langSig = ui.NewSignal(resolvedLang)
	a.themeModeSig = ui.NewSignal(a.settings.Theme)
	a.accentSig = ui.NewSignal(a.settings.AccentColor)
	a.uiScaleSig = ui.NewSignal(a.settings.UIScale)
	a.displayBoundsSig = ui.NewSignal(a.displayBounds)
	a.sidebarCollapsedSig = ui.NewSignal(a.settings.SidebarCollapsed)
	initSidebarW := a.settings.SidebarCustomWidth
	if initSidebarW <= 0 {
		initSidebarW = 196
	}
	a.sidebarLiveWidthSig = ui.NewSignal(initSidebarW)
	a.refreshRevSig = ui.NewSignal(uint64(0))
	a.toastSig = ui.NewSignal(toastEvent{})
	a.fdaGrantedSig = ui.NewSignal(true)
	a.fdaDismissedSig = ui.NewSignal(a.settings.DismissFDAPrompt)
	a.mcpReadOnlySig = ui.NewSignal(false)
	a.cmdPalette = command.NewState()
	a.cmdPalette.Width = 540
	a.cmdPalette.Height = 320

	a.connectModalOpenSig = ui.NewSignal(false)
	a.connectRevSig = ui.NewSignal(uint64(0))
	a.addSourceModalOpenSig = ui.NewSignal(false)
	a.newSourcePathSig = ui.NewSignal("")
	a.newSourceSnapNowSig = ui.NewSignal(true)
	a.editSnapModalOpenSig = ui.NewSignal(false)
	a.restoreModalOpenSig = ui.NewSignal(false)
	a.addPolicyModalOpenSig = ui.NewSignal(false)
	a.newPolicyFolderPathSig = ui.NewSignal("")

	a.snapSplitWidthSig = ui.NewSignal(a.snapSplitWidth)
	a.snapSourceSig = ui.NewSignal("")
	a.snapShowIdenticalSig = ui.NewSignal(false)
	a.snapTimePresetSig = ui.NewSignal(0)
	a.snapYearFilterSig = ui.NewSignal("")
	a.snapDateFromTextSig = ui.NewSignal("")
	a.snapDateToTextSig = ui.NewSignal("")
	a.snapFilterTextSig = ui.NewSignal("")
	a.snapPinnedOnlySig = ui.NewSignal(false)
	a.snapDisplayLimitSig = ui.NewSignal(a.snapDisplayLimit)
	a.selectedSnapIDSig = ui.NewSignal("")
	a.browserFilterSig = ui.NewSignal("")
	a.browserKindSegSig = ui.NewSignal(0)
	a.browserSizePresetSig = ui.NewSignal(0)
	a.browserTimePresetSig = ui.NewSignal(0)
	a.browserDateFromTextSig = ui.NewSignal("")
	a.browserDateToTextSig = ui.NewSignal("")
	a.browserPageOffsetSig = ui.NewSignal(0)
	a.browserPageSizeSig = ui.NewSignal(defaultTablePageSize)
	a.browserSelectedKeySig = ui.NewSignal("")
	a.browserSortSig = ui.NewSignal(a.browserSort)
	a.snapDataRevSig = ui.NewSignal(uint64(0))

	a.searchQuerySig = ui.NewSignal("")
	a.searchAllReposSig = ui.NewSignal(false)
	a.searchSourceFilterSig = ui.NewSignal("")
	a.searchKindSegSig = ui.NewSignal(0)
	a.searchStatusSegSig = ui.NewSignal(0)
	a.searchMultiVersionSig = ui.NewSignal(false)
	a.searchSizePresetSig = ui.NewSignal(0)
	a.searchMaxSizePresetSig = ui.NewSignal(0)
	a.searchTimePresetSig = ui.NewSignal(0)
	a.searchDateFromTextSig = ui.NewSignal("")
	a.searchDateToTextSig = ui.NewSignal("")
	a.searchPathPrefixSig = ui.NewSignal("")
	a.searchIncludeExtsSig = ui.NewSignal("")
	a.searchExcludeExtsSig = ui.NewSignal("")
	a.searchShowAdvancedSig = ui.NewSignal(false)
	a.searchPageOffsetSig = ui.NewSignal(0)
	a.searchPageSizeSig = ui.NewSignal(defaultTablePageSize)
	a.searchSelectedKeySig = ui.NewSignal("")
	a.searchSortSig = ui.NewSignal(a.searchSort)
	a.searchDetailSplitSig = ui.NewSignal(a.searchDetailSplit)
	a.searchVerFilterSig = ui.NewSignal("")
	a.searchVerLimitSig = ui.NewSignal(a.searchVerLimit)
	a.searchDataRevSig = ui.NewSignal(uint64(0))
	a.searchFocusSeqSig = ui.NewSignal(uint64(0))

	a.diffSourceSig = ui.NewSignal("")
	a.diffBaseSnapIDSig = ui.NewSignal("")
	a.diffTargetSnapIDSig = ui.NewSignal("")
	a.diffYearFilterSig = ui.NewSignal("")
	a.diffSnapSearchSig = ui.NewSignal("")
	a.diffChangeSegSig = ui.NewSignal(0)
	a.diffKindSegSig = ui.NewSignal(0)
	a.diffSizePresetSig = ui.NewSignal(0)
	a.diffTimePresetSig = ui.NewSignal(0)
	a.diffDateFromTextSig = ui.NewSignal("")
	a.diffDateToTextSig = ui.NewSignal("")
	a.diffFilterQuerySig = ui.NewSignal("")
	a.diffIncludeExtsSig = ui.NewSignal("")
	a.diffSelectedKeySig = ui.NewSignal("")
	a.diffSortSig = ui.NewSignal(a.diffSort)
	a.diffPageOffsetSig = ui.NewSignal(0)
	a.diffPageSizeSig = ui.NewSignal(defaultTablePageSize)
	a.diffDataRevSig = ui.NewSignal(uint64(0))

	a.policySplitWidthSig = ui.NewSignal(a.policySplitWidth)
	a.policyTabSig = ui.NewSignal(0)
	a.policyDataRevSig = ui.NewSignal(uint64(0))

	a.tasksTabSig = ui.NewSignal(0)
	a.selectedTaskIDSig = ui.NewSignal("")
	a.tasksDataRevSig = ui.NewSignal(uint64(0))
	a.repoTabSig = ui.NewSignal(0)
	a.repoDataRevSig = ui.NewSignal(uint64(0))
	a.settingsRevSig = ui.NewSignal(uint64(0))
}

func bumpSig(sig *ui.Signal[uint64]) {
	if sig != nil {
		sig.Update(func(n uint64) uint64 { return n + 1 })
	}
}

func (a *App) bumpState() {
	bumpSig(a.stateRev)
	bumpSig(a.refreshRevSig)
}

// watchChange invokes onChange only when get() changes after its initial evaluation.
func watchChange[T comparable](get func() T, onChange func(v, prev T)) {
	initialized := false
	ui.Watch(get, func(v, prev T) {
		if !initialized {
			initialized = true
			return
		}
		if v == prev {
			return
		}
		onChange(v, prev)
	})
}

// fieldSignal binds a local component signal to a struct field pointer so edits update *ptr
// immediately without remounting the form, and optionally invokes callbacks on subsequent changes.
func fieldSignal[T comparable](ptr *T, onChange ...func(T)) *ui.Signal[T] {
	sig := ui.NewSignal(*ptr)
	watchChange(sig.Get, func(v, _ T) {
		*ptr = v
		for _, fn := range onChange {
			if fn != nil {
				fn(v)
			}
		}
	})
	return sig
}

func (a *App) pickDirectoryIntoSig(sig *ui.Signal[string]) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:            a.window,
		Directory:         true,
		CreateDirectories: true,
	})
	if err != nil || len(paths) == 0 {
		return
	}
	chosen := paths[0]
	a.uiUpdate(func() {
		sig.Set(chosen)
	})
}

func (a *App) pickFileIntoSig(sig *ui.Signal[string]) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: a.window,
	})
	if err != nil || len(paths) == 0 {
		return
	}
	chosen := paths[0]
	a.uiUpdate(func() {
		sig.Set(chosen)
	})
}
