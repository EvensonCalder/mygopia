// @scope.file app.view_policies
// @hash sha256:a1508ddf3101c100
// @implements spec.desktop_ui sha256:3041bbdcf0b5a494
// @ref default github.com/egoist/mygo/ui@1.0.0-beta.13
// @ref default config.store sha256:add1bd0d0a6c1212
// @ref default kopia.client sha256:c1253141ff6ec455
// @ref default kopia.manager sha256:8e9544af3ec965fd
// @ref default kopia.types sha256:06dd81559d688041
// @ref default app.cache sha256:071637d041aabb5a
// @ref default app.core sha256:eeb7ee4fa08cb614
// @ref default app.signals sha256:97e939efffd20a9f
// @ref default app.theme sha256:4dcb782a392be18d
// @ref default app.view_connect sha256:09aab3e63b0eb131
// Retention, scheduling, compression, ignore-rule, error-handling, and hook policy editor view.

package app

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mygopia/internal/config"
	"mygopia/internal/kopia"
	"mygopia/locales"
)

type policyFormDraft struct {
	// Retention (0 = inherit)
	keepLatest  float64
	keepHourly  float64
	keepDaily   float64
	keepWeekly  float64
	keepMonthly float64
	keepAnnual  float64
	ignoreIdent bool

	// Schedule
	manual          bool
	intervalMinutes float64
	timesOfDayText  string
	cronText        string
	runMissed       bool

	// Files & Ignores
	ignoreRulesText string
	noParentIgnore  bool
	dotIgnoreText   string
	ignoreCacheDirs bool
	oneFileSystem   bool
	maxFileSizeMB   float64

	// Compression
	compressorName string
	metaCompressor string
	minCompBytes   float64
	maxCompBytes   float64
	onlyCompText   string
	neverCompText  string

	// Upload & Errors
	maxParallelReads float64
	maxParallelSnaps float64
	parallelAboveMB  float64
	ignoreFileErr    bool
	ignoreDirErr     bool
	ignoreUnknown    bool

	// Actions & Logging
	beforeRootScript string
	afterRootScript  string
	hookMode         string
	hookTimeoutSec   float64
	logDirSnap       float64
	logDirIgnored    float64
	logEntrySnap     float64
	logEntryIgnored  float64
}

func (a *App) openPolicyForTarget(target kopia.SourceInfo) {
	a.policyTargetStr = target.String()
	a.policyLoadedTarget = ""
	a.switchNavTo(navPolicies)
	bumpSig(a.policyDataRevSig)
}

func parseTargetKey(key string, st kopia.RepoSnapshotState) kopia.SourceInfo {
	if key == "" || key == "(global)" {
		return kopia.SourceInfo{}
	}
	for _, s := range st.SourceList() {
		if s.Source.String() == key {
			return s.Source
		}
	}
	for _, p := range st.Policies {
		if p.Target.String() == key {
			return p.Target
		}
	}
	if atIdx := strings.IndexByte(key, '@'); atIdx > 0 {
		rest := key[atIdx+1:]
		if colonIdx := strings.IndexByte(rest, ':'); colonIdx > 0 {
			return kopia.SourceInfo{
				UserName: key[:atIdx],
				Host:     rest[:colonIdx],
				Path:     filepath.Clean(rest[colonIdx+1:]),
			}
		}
	}
	user := "local"
	host := "localhost"
	if st.Sources != nil {
		if st.Sources.LocalUsername != "" {
			user = st.Sources.LocalUsername
		}
		if st.Sources.LocalHost != "" {
			host = st.Sources.LocalHost
		}
	} else if st.Status != nil {
		if st.Status.Username != "" {
			user = st.Status.Username
		}
		if st.Status.Hostname != "" {
			host = st.Status.Hostname
		}
	}
	return kopia.SourceInfo{UserName: user, Host: host, Path: filepath.Clean(key)}
}

func (a *App) loadPolicyTargetAsync(target kopia.SourceInfo) {
	repoID := a.settings.ActiveRepoID
	targetStr := target.String()
	a.policyLoadedTarget = targetStr

	if a.manager == nil || repoID == "" {
		if a.policyDraft.hookMode == "" {
			a.policyDraft = draftFromPolicy(nil, nil)
		}
		a.policyCleanDraft = a.policyDraft
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cli, err := a.manager.ClientFor(ctx, repoID)
		if err != nil {
			return
		}
		resolved, err := cli.ResolvePolicy(ctx, target, nil, 5)
		if err != nil {
			return
		}
		draft := draftFromPolicy(resolved.Defined, resolved.Effective)
		a.uiUpdate(func() {
			if a.policyTargetStr == targetStr {
				a.policyResolved = resolved
				a.policyDraft = draft
				a.policyCleanDraft = draft
				bumpSig(a.policyDataRevSig)
			}
		})
	}()
}

func draftFromPolicy(def, eff *kopia.Policy) policyFormDraft {
	if def == nil {
		def = &kopia.Policy{}
	}
	if eff == nil {
		eff = def
	}
	d := policyFormDraft{
		keepLatest:       optIntFloat(def.RetentionPolicy.KeepLatest),
		keepHourly:       optIntFloat(def.RetentionPolicy.KeepHourly),
		keepDaily:        optIntFloat(def.RetentionPolicy.KeepDaily),
		keepWeekly:       optIntFloat(def.RetentionPolicy.KeepWeekly),
		keepMonthly:      optIntFloat(def.RetentionPolicy.KeepMonthly),
		keepAnnual:       optIntFloat(def.RetentionPolicy.KeepAnnual),
		ignoreIdent:      optBoolVal(def.RetentionPolicy.IgnoreIdenticalSnapshots, optBoolVal(eff.RetentionPolicy.IgnoreIdenticalSnapshots, false)),
		manual:           def.SchedulingPolicy.Manual,
		intervalMinutes:  float64(def.SchedulingPolicy.IntervalSeconds) / 60.0,
		runMissed:        optBoolVal(def.SchedulingPolicy.RunMissed, optBoolVal(eff.SchedulingPolicy.RunMissed, true)),
		ignoreRulesText:  strings.Join(def.FilesPolicy.IgnoreRules, "\n"),
		noParentIgnore:   def.FilesPolicy.NoParentIgnoreRules,
		dotIgnoreText:    strings.Join(def.FilesPolicy.DotIgnoreFiles, "\n"),
		ignoreCacheDirs:  optBoolVal(def.FilesPolicy.IgnoreCacheDirectories, optBoolVal(eff.FilesPolicy.IgnoreCacheDirectories, true)),
		oneFileSystem:    optBoolVal(def.FilesPolicy.OneFileSystem, false),
		maxFileSizeMB:    float64(def.FilesPolicy.MaxFileSize) / (1024 * 1024),
		compressorName:   def.CompressionPolicy.CompressorName,
		metaCompressor:   def.MetadataCompressionPolicy.CompressorName,
		minCompBytes:     float64(def.CompressionPolicy.MinSize),
		maxCompBytes:     float64(def.CompressionPolicy.MaxSize),
		onlyCompText:     strings.Join(def.CompressionPolicy.OnlyCompress, "\n"),
		neverCompText:    strings.Join(def.CompressionPolicy.NeverCompress, "\n"),
		maxParallelReads: optIntFloat(def.UploadPolicy.MaxParallelFileReads),
		maxParallelSnaps: optIntFloat(def.UploadPolicy.MaxParallelSnapshots),
		ignoreFileErr:    optBoolVal(def.ErrorHandlingPolicy.IgnoreFileErrors, false),
		ignoreDirErr:     optBoolVal(def.ErrorHandlingPolicy.IgnoreDirectoryErrors, false),
		ignoreUnknown:    optBoolVal(def.ErrorHandlingPolicy.IgnoreUnknownTypes, true),
		hookMode:         "optional",
		hookTimeoutSec:   30,
		logDirSnap:       optIntFloat(def.LoggingPolicy.Directories.Snapshotted),
		logDirIgnored:    optIntFloat(def.LoggingPolicy.Directories.Ignored),
		logEntrySnap:     optIntFloat(def.LoggingPolicy.Entries.Snapshotted),
		logEntryIgnored:  optIntFloat(def.LoggingPolicy.Entries.Ignored),
	}
	if def.UploadPolicy.ParallelUploadAboveSize != nil {
		d.parallelAboveMB = float64(*def.UploadPolicy.ParallelUploadAboveSize) / (1024 * 1024)
	}
	var todLines []string
	for _, t := range def.SchedulingPolicy.TimesOfDay {
		todLines = append(todLines, t.String())
	}
	d.timesOfDayText = strings.Join(todLines, "\n")
	d.cronText = strings.Join(def.SchedulingPolicy.Cron, "\n")

	if def.Actions.BeforeSnapshotRoot != nil {
		d.beforeRootScript = def.Actions.BeforeSnapshotRoot.Script
		if def.Actions.BeforeSnapshotRoot.Mode != "" {
			d.hookMode = def.Actions.BeforeSnapshotRoot.Mode
		}
		if def.Actions.BeforeSnapshotRoot.TimeoutSeconds > 0 {
			d.hookTimeoutSec = float64(def.Actions.BeforeSnapshotRoot.TimeoutSeconds)
		}
	}
	if def.Actions.AfterSnapshotRoot != nil {
		d.afterRootScript = def.Actions.AfterSnapshotRoot.Script
		if def.Actions.BeforeSnapshotRoot == nil {
			if def.Actions.AfterSnapshotRoot.Mode != "" {
				d.hookMode = def.Actions.AfterSnapshotRoot.Mode
			}
			if def.Actions.AfterSnapshotRoot.TimeoutSeconds > 0 {
				d.hookTimeoutSec = float64(def.Actions.AfterSnapshotRoot.TimeoutSeconds)
			}
		}
	}
	return d
}

func buildPolicyFromDraft(d policyFormDraft, isGlobalOrHost bool) *kopia.Policy {
	pol := &kopia.Policy{
		RetentionPolicy: kopia.RetentionPolicy{
			KeepLatest:               floatOptInt(d.keepLatest),
			KeepHourly:               floatOptInt(d.keepHourly),
			KeepDaily:                floatOptInt(d.keepDaily),
			KeepWeekly:               floatOptInt(d.keepWeekly),
			KeepMonthly:              floatOptInt(d.keepMonthly),
			KeepAnnual:               floatOptInt(d.keepAnnual),
			IgnoreIdenticalSnapshots: boolPtr(d.ignoreIdent),
		},
		SchedulingPolicy: kopia.SchedulingPolicy{
			Manual:          d.manual,
			IntervalSeconds: int64(d.intervalMinutes * 60),
			Cron:            trimLines(d.cronText),
			RunMissed:       boolPtr(d.runMissed),
		},
		FilesPolicy: kopia.FilesPolicy{
			IgnoreRules:            trimLines(d.ignoreRulesText),
			NoParentIgnoreRules:    d.noParentIgnore,
			DotIgnoreFiles:         trimLines(d.dotIgnoreText),
			IgnoreCacheDirectories: boolPtr(d.ignoreCacheDirs),
			OneFileSystem:          boolPtr(d.oneFileSystem),
			MaxFileSize:            int64(d.maxFileSizeMB * 1024 * 1024),
		},
		CompressionPolicy: kopia.CompressionPolicy{
			CompressorName: strings.TrimSpace(d.compressorName),
			MinSize:        int64(d.minCompBytes),
			MaxSize:        int64(d.maxCompBytes),
			OnlyCompress:   trimLines(d.onlyCompText),
			NeverCompress:  trimLines(d.neverCompText),
		},
		MetadataCompressionPolicy: kopia.MetadataCompressionPolicy{
			CompressorName: strings.TrimSpace(d.metaCompressor),
		},
		ErrorHandlingPolicy: kopia.ErrorHandlingPolicy{
			IgnoreFileErrors:      boolPtr(d.ignoreFileErr),
			IgnoreDirectoryErrors: boolPtr(d.ignoreDirErr),
			IgnoreUnknownTypes:    boolPtr(d.ignoreUnknown),
		},
		UploadPolicy: kopia.UploadPolicy{
			MaxParallelFileReads: floatOptInt(d.maxParallelReads),
		},
		LoggingPolicy: kopia.LoggingPolicy{
			Directories: kopia.DirLoggingPolicy{
				Snapshotted: floatOptInt(d.logDirSnap),
				Ignored:     floatOptInt(d.logDirIgnored),
			},
			Entries: kopia.EntryLoggingPolicy{
				Snapshotted: floatOptInt(d.logEntrySnap),
				Ignored:     floatOptInt(d.logEntryIgnored),
			},
		},
	}

	if isGlobalOrHost {
		pol.UploadPolicy.MaxParallelSnapshots = floatOptInt(d.maxParallelSnaps)
	}
	if d.parallelAboveMB > 0 {
		v := int64(d.parallelAboveMB * 1024 * 1024)
		pol.UploadPolicy.ParallelUploadAboveSize = &v
	}

	for _, line := range trimLines(d.timesOfDayText) {
		if tod, err := kopia.ParseTimeOfDay(line); err == nil {
			pol.SchedulingPolicy.TimesOfDay = append(pol.SchedulingPolicy.TimesOfDay, tod)
		}
	}

	mode := d.hookMode
	if mode == "" {
		mode = "optional"
	}
	timeout := int(d.hookTimeoutSec)
	if timeout <= 0 {
		timeout = 30
	}
	if s := strings.TrimSpace(d.beforeRootScript); s != "" {
		pol.Actions.BeforeSnapshotRoot = &kopia.ActionCommand{
			Script:         s,
			Mode:           mode,
			TimeoutSeconds: timeout,
		}
	}
	if s := strings.TrimSpace(d.afterRootScript); s != "" {
		pol.Actions.AfterSnapshotRoot = &kopia.ActionCommand{
			Script:         s,
			Mode:           mode,
			TimeoutSeconds: timeout,
		}
	}
	return pol
}

func (a *App) renderPoliciesView() {
	if a.policyTargetStr == "" {
		a.policyTargetStr = "(global)"
	}
	_, st := a.activeRepoState()
	target := parseTargetKey(a.policyTargetStr, st)
	if a.policyLoadedTarget != target.String() {
		a.loadPolicyTargetAsync(target)
	}

	watchChange(a.policyTabSig.Get, func(v, _ int) {
		a.policyTab = v
	})
	watchChange(a.policySplitWidthSig.Get, func(v, _ float32) {
		a.policySplitWidth = v
	})

	ui.Split(a.policySplitWidthSig, func() {
		a.renderPolicyTargetsSidebar()
	}, func() {
		a.renderPolicyEditorPane()
	}).Reset(208).
		Limits(ui.SplitLimits{FirstMin: 172, FirstMax: 360}).
		Style(style.Width(style.Fill), style.Height(style.Fill))
}

func (a *App) renderPolicyTargetsSidebar() {
	p := paletteOf()

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12), style.Gap(8), style.Background(p.cardBg)).Children(func() {
		ui.Row().Style(style.Align(style.Center)).Children(func() {
			ui.Text(locales.PolicyTargets()).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.muted), style.Grow(1))
			ui.Button("").Label(locales.AddPathPolicy()).Tooltip(locales.AddPathPolicy()).Style(style.Padding(4, 6), style.Radius(6)).Children(func() {
				ui.Icon(iconPlus).Style(style.FontSize(13))
			}).OnClick(func() {
				a.newPolicyFolderPath = ""
				a.newPolicyFolderPathSig.Set("")
				a.addPolicyModalOpen = true
				a.addPolicyModalOpenSig.Set(true)
			})
		})

		ui.ScrollView().Key("pol-targets").Style(style.Grow(1)).Children(func() {
			ui.Dynamic(func() {
				a.stateRev.Get()
				a.policyDataRevSig.Get()
				_, st := a.activeRepoState()
				seen := map[string]bool{"(global)": true}
				targets := []kopia.SourceInfo{{}}

				for _, s := range st.SourceList() {
					k := s.Source.String()
					if !seen[k] {
						seen[k] = true
						targets = append(targets, s.Source)
					}
				}
				for _, pol := range st.Policies {
					k := pol.Target.String()
					if !seen[k] {
						seen[k] = true
						targets = append(targets, pol.Target)
					}
				}

				ui.Column().Style(style.Gap(4)).Children(func() {
					for _, tgt := range targets {
						tCopy := tgt
						key := tCopy.String()
						selected := key == a.policyTargetStr
						label := locales.GlobalPolicy()
						sub := "(global)"
						if !tCopy.IsGlobal() {
							if tCopy.Path != "" {
								label = tCopy.Path
								sub = tCopy.UserName + "@" + tCopy.Host
							} else {
								label = key
								sub = ""
							}
						}

						bg := style.Transparent
						if selected {
							bg = p.accentSoft
						}
						btn := ui.ButtonBase().Key("pol-tgt-"+key).
							Tooltip(label).
							Style(
								style.Padding(7, 9), style.Radius(7), style.Background(bg),
								style.Hover(style.Background(style.Palette.SurfaceHover)),
							).
							Children(func() {
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
									ui.Text(label).Style(style.FontSize(12.5), style.FontWeight(500), style.SingleLine(true))
									if sub != "" {
										ui.Text(sub).Style(style.FontSize(10.5), style.TextColor(p.muted), style.SingleLine(true))
									}
								})
							})
						btn.OnClick(func() {
							if key != a.policyTargetStr {
								a.policyTargetStr = key
								a.policyLoadedTarget = ""
								a.loadPolicyTargetAsync(tCopy)
								bumpSig(a.policyDataRevSig)
							}
						})
					}
				})
			})
		})
	})
}

type policyPaneKey struct {
	tab int
	rev uint64
}

func (a *App) renderPolicyEditorPane() {
	p := paletteOf()
	d := &a.policyDraft
	dirtySig := ui.NewSignal(a.policyDraft != a.policyCleanDraft)
	markDirty := func() {
		dirtySig.Set(a.policyDraft != a.policyCleanDraft)
	}
	onFloat := func(float64) { markDirty() }
	onBool := func(bool) { markDirty() }
	onStr := func(string) { markDirty() }

	watchChange(a.policyDataRevSig.Get, func(_, _ uint64) {
		dirtySig.Set(a.policyDraft != a.policyCleanDraft)
	})

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16, 20), style.Gap(12)).Children(func() {
		// Header bar
		ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(func() string {
				a.policyDataRevSig.Get()
				a.stateRev.Get()
				_, st := a.activeRepoState()
				target := parseTargetKey(a.policyTargetStr, st)
				if target.IsGlobal() {
					return locales.GlobalPolicy()
				}
				if target.Path != "" {
					return target.Path
				}
				return target.String()
			}).Style(style.FontSize(15), style.FontWeight(600), style.SingleLine(true))

			ui.Show(dirtySig, func() {
				statusPill(locales.UnsavedChanges(), style.Palette.Warning, p.warningSoft)
			})
			ui.Spacer()

			ui.Show(func() bool {
				a.policyDataRevSig.Get()
				a.stateRev.Get()
				_, st := a.activeRepoState()
				return !parseTargetKey(a.policyTargetStr, st).IsGlobal()
			}, func() {
				ui.Button(locales.DeleteOverride()).Style(style.TextColor(style.Palette.Danger)).OnClick(func() {
					_, st := a.activeRepoState()
					a.deletePolicyAction(parseTargetKey(a.policyTargetStr, st))
				})
			})
			ui.Button(locales.ResetChanges()).Disabled(func() bool { return !dirtySig.Get() }).OnClick(func() {
				_, st := a.activeRepoState()
				target := parseTargetKey(a.policyTargetStr, st)
				a.policyDraft = a.policyCleanDraft
				dirtySig.Set(false)
				a.loadPolicyTargetAsync(target)
				bumpSig(a.policyDataRevSig)
			})
			ui.PrimaryButton(locales.SavePolicy()).OnClick(func() {
				_, st := a.activeRepoState()
				a.savePolicyAction(parseTargetKey(a.policyTargetStr, st))
			})
		})

		ui.Tabs(a.policyTabSig,
			locales.Retention(),
			locales.Schedule(),
			locales.FilesIgnores(),
			locales.Compression(),
			locales.UploadErrors(),
			locales.ActionsLogging(),
		)

		paneKey := ui.NewMemo(func() policyPaneKey {
			return policyPaneKey{tab: a.policyTabSig.Get(), rev: a.policyDataRevSig.Get()}
		})

		ui.ScrollView().Key("pol-editor-scroll").Style(style.Grow(1), style.Padding(0, 4, 8, 0)).Children(func() {
			ui.DynamicOn(paneKey.Get, func(pk policyPaneKey) {
				_, st := a.activeRepoState()
				target := parseTargetKey(a.policyTargetStr, st)
				var eff *kopia.Policy
				if a.policyResolved != nil {
					eff = a.policyResolved.Effective
				}

				card(func() {
					switch pk.tab {
					case 0:
						ui.Form(func() {
							ui.Field(locales.KeepLatestSnapshots(), func() {
								ui.NumberInput(fieldSignal(&d.keepLatest, onFloat), 0, 9999, 1).Key("ret-latest").Style(style.Width(150))
							}).Description(locales.PolicyInheritZeroEffective(effIntStr(eff, func(p *kopia.Policy) *int { return p.RetentionPolicy.KeepLatest })))
							ui.Field(locales.KeepHourly(), func() {
								ui.NumberInput(fieldSignal(&d.keepHourly, onFloat), 0, 9999, 1).Key("ret-hourly").Style(style.Width(150))
							}).Description(locales.PolicyInheritZeroEffective(effIntStr(eff, func(p *kopia.Policy) *int { return p.RetentionPolicy.KeepHourly })))
							ui.Field(locales.KeepDaily(), func() {
								ui.NumberInput(fieldSignal(&d.keepDaily, onFloat), 0, 9999, 1).Key("ret-daily").Style(style.Width(150))
							}).Description(locales.PolicyInheritZeroEffective(effIntStr(eff, func(p *kopia.Policy) *int { return p.RetentionPolicy.KeepDaily })))
							ui.Field(locales.KeepWeekly(), func() {
								ui.NumberInput(fieldSignal(&d.keepWeekly, onFloat), 0, 9999, 1).Key("ret-weekly").Style(style.Width(150))
							}).Description(locales.PolicyInheritZeroEffective(effIntStr(eff, func(p *kopia.Policy) *int { return p.RetentionPolicy.KeepWeekly })))
							ui.Field(locales.KeepMonthly(), func() {
								ui.NumberInput(fieldSignal(&d.keepMonthly, onFloat), 0, 9999, 1).Key("ret-monthly").Style(style.Width(150))
							}).Description(locales.PolicyInheritZeroEffective(effIntStr(eff, func(p *kopia.Policy) *int { return p.RetentionPolicy.KeepMonthly })))
							ui.Field(locales.KeepAnnual(), func() {
								ui.NumberInput(fieldSignal(&d.keepAnnual, onFloat), 0, 9999, 1).Key("ret-annual").Style(style.Width(150))
							}).Description(locales.PolicyInheritZeroEffective(effIntStr(eff, func(p *kopia.Policy) *int { return p.RetentionPolicy.KeepAnnual })))
							ui.Field("", func() {
								ui.Checkbox(fieldSignal(&d.ignoreIdent, onBool), locales.IgnoreIdenticalSnapshots())
							})
						})

					case 1:
						manualSig := fieldSignal(&d.manual, onBool)
						intervalSig := fieldSignal(&d.intervalMinutes, onFloat)
						ui.Form(func() {
							ui.Field("", func() {
								ui.Checkbox(manualSig, locales.ManualBackupsOnly())
							})
							ui.Field(locales.BackupIntervalMinutes(), func() {
								ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
									ui.NumberInput(intervalSig, 0, 10080, 15).Key("sch-int").Style(style.Width(150)).Disabled(manualSig)
									renderIntervalBtn := func(label string, mins float64) {
										ui.Show(func() bool { return !manualSig.Get() && intervalSig.Get() == mins }, func() {
											compactPrimaryButton(label).OnClick(func() {
												intervalSig.Set(mins)
											})
										}, func() {
											compactButton(label).Disabled(manualSig).OnClick(func() {
												intervalSig.Set(mins)
											})
										})
									}
									renderIntervalBtn(locales.Every15m(), 15)
									renderIntervalBtn(locales.Hourly(), 60)
									renderIntervalBtn(locales.Every6h(), 360)
									renderIntervalBtn(locales.Daily(), 1440)
								})
							})
							ui.Field(locales.FixedTimesOfDayHHMMOne(), func() {
								ui.TextArea(fieldSignal(&d.timesOfDayText, onStr)).Placeholder("09:00\n21:00").Key("sch-tod").Style(style.Height(72)).Disabled(manualSig)
							})
							ui.Field(locales.CronExpressionsOnePerLine(), func() {
								ui.TextArea(fieldSignal(&d.cronText, onStr)).Placeholder("0 */4 * * *").Key("sch-cron").Style(style.Height(64)).Disabled(manualSig)
							})
							ui.Field("", func() {
								ui.Checkbox(fieldSignal(&d.runMissed, onBool), locales.RunMissedBackupsOnStartup())
							})
						})

						// Upcoming schedule preview
						ui.Box().Style(style.Height(1), style.Background(p.border))
						ui.Text(locales.UpcomingScheduledRuns()).Style(style.FontSize(12.5), style.FontWeight(600))
						if a.policyResolved != nil && len(a.policyResolved.UpcomingSnapshotTimes) > 0 {
							ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
								for _, ft := range a.policyResolved.UpcomingSnapshotTimes {
									statusPill(formatTimestamp(ft.Time), p.text, p.subtleBg)
								}
							})
						} else {
							ui.Text(locales.NoAutomaticRunsScheduled()).Style(style.FontSize(12), style.TextColor(p.muted))
						}

					case 2:
						ignoreRulesSig := fieldSignal(&d.ignoreRulesText, onStr)
						ui.Form(func() {
							ui.Field(locales.IgnoreRulesOnePatternPerLine(), func() {
								ui.Column().Style(style.Gap(6)).Children(func() {
									ui.TextArea(ignoreRulesSig).Placeholder("node_modules/\n.DS_Store\n*.tmp").Key("fil-ignore").Style(style.Height(120), style.Font("monospace"))
									ui.Button(locales.AddCommonIgnores()).OnClick(func() {
										preset := "node_modules/\n.DS_Store\nThumbs.db\n*.tmp\n.Trash/\n__pycache__/"
										cur := ignoreRulesSig.Peek()
										if strings.TrimSpace(cur) == "" {
											ignoreRulesSig.Set(preset)
										} else {
											ignoreRulesSig.Set(cur + "\n" + preset)
										}
									})
								})
							})
							ui.Field("", func() {
								ui.Checkbox(fieldSignal(&d.noParentIgnore, onBool), locales.DoNotInheritParentIgnoreRules())
							})
							ui.Field(locales.DotIgnoreFilesEGKopiaignoreGitignore(), func() {
								ui.TextArea(fieldSignal(&d.dotIgnoreText, onStr)).Placeholder(".kopiaignore\n.gitignore").Key("fil-dot").Style(style.Height(68), style.Font("monospace"))
							})
							ui.Field(locales.MaxFileSizeMB0Unlimited(), func() {
								ui.NumberInput(fieldSignal(&d.maxFileSizeMB, onFloat), 0, 1048576, 10).Key("fil-maxmb").Style(style.Width(160))
							})
							ui.Field("", func() {
								ui.Column().Style(style.Gap(6)).Children(func() {
									ui.Checkbox(fieldSignal(&d.ignoreCacheDirs, onBool), locales.SkipCacheDirectoriesCachedirTAG())
									ui.Checkbox(fieldSignal(&d.oneFileSystem, onBool), locales.StayOnOneFilesystem())
								})
							})
						})

					case 3:
						inheritLabel := locales.InheritDefault()
						compKeys := append([]string{"", "none"}, algorithmNames(algosField(st.Algorithms, "comp"), "zstd", "zstd-fastest", "zstd-better-compression", "s2-default", "pgzip")...)
						compLabel := func(v string) string {
							if v == "" {
								return inheritLabel
							}
							return v
						}
						ui.Form(func() {
							ui.Field(locales.CompressionAlgorithm(), func() {
								ui.SelectNamed(fieldSignal(&d.compressorName, onStr), compKeys, compLabel).Key("cmp-algo")
							})
							ui.Field(locales.MetadataCompression(), func() {
								ui.SelectNamed(fieldSignal(&d.metaCompressor, onStr), compKeys, compLabel).Key("cmp-meta")
							})
							ui.Field(locales.MinCompressSizeBytes(), func() {
								ui.NumberInput(fieldSignal(&d.minCompBytes, onFloat), 0, 1e9, 1024).Key("cmp-min").Style(style.Width(180))
							})
							ui.Field(locales.MaxCompressSizeBytes0NoMax(), func() {
								ui.NumberInput(fieldSignal(&d.maxCompBytes, onFloat), 0, 1e12, 1048576).Key("cmp-max").Style(style.Width(180))
							})
							ui.Field(locales.OnlyCompressExtensionsOnePerLineE(), func() {
								ui.TextArea(fieldSignal(&d.onlyCompText, onStr)).Key("cmp-only").Style(style.Height(70), style.Font("monospace"))
							})
							ui.Field(locales.NeverCompressExtensionsOnePerLineE(), func() {
								ui.TextArea(fieldSignal(&d.neverCompText, onStr)).Placeholder(".mp4\n.zip\n.jpg").Key("cmp-never").Style(style.Height(70), style.Font("monospace"))
							})
						})

					case 4:
						isGlobalOrHost := target.IsGlobal() || target.IsHostLevel()
						ui.Form(func() {
							ui.Field(locales.MaxParallelFileReads(), func() {
								ui.NumberInput(fieldSignal(&d.maxParallelReads, onFloat), 0, 128, 1).Key("up-reads").Style(style.Width(150))
							})
							if isGlobalOrHost {
								ui.Field(locales.MaxParallelSnapshotsGlobalHost(), func() {
									ui.NumberInput(fieldSignal(&d.maxParallelSnaps, onFloat), 0, 64, 1).Key("up-snaps").Style(style.Width(150))
								})
							}
							ui.Field(locales.ParallelUploadAboveSizeMB(), func() {
								ui.NumberInput(fieldSignal(&d.parallelAboveMB, onFloat), 0, 65536, 16).Key("up-above").Style(style.Width(150))
							})
							ui.Field("", func() {
								ui.Column().Style(style.Gap(6)).Children(func() {
									ui.Checkbox(fieldSignal(&d.ignoreFileErr, onBool), locales.IgnoreFileReadErrors())
									ui.Checkbox(fieldSignal(&d.ignoreDirErr, onBool), locales.IgnoreDirectoryReadErrors())
									ui.Checkbox(fieldSignal(&d.ignoreUnknown, onBool), locales.IgnoreUnknownEntryTypes())
								})
							})
						})

					case 5:
						ui.Column().Style(style.Gap(4)).Children(func() {
							ui.Text(locales.HookActions()).Style(style.FontSize(13), style.FontWeight(600))
							ui.Text(locales.EnableHookActionsOnClient()).Style(style.FontSize(11.5), style.TextColor(p.muted))
						})
						ui.Form(func() {
							ui.Field(locales.BeforeSnapshotRootScript(), func() {
								ui.TextArea(fieldSignal(&d.beforeRootScript, onStr)).Key("act-before").Style(style.Height(68), style.Font("monospace"))
							})
							ui.Field(locales.AfterSnapshotRootScript(), func() {
								ui.TextArea(fieldSignal(&d.afterRootScript, onStr)).Key("act-after").Style(style.Height(68), style.Font("monospace"))
							})
							ui.Field(locales.HookExecutionMode(), func() {
								ui.Select(fieldSignal(&d.hookMode, onStr), []string{"optional", "essential", "async"}).Key("act-mode")
							})
							ui.Field(locales.HookTimeoutSeconds(), func() {
								ui.NumberInput(fieldSignal(&d.hookTimeoutSec, onFloat), 1, 3600, 5).Key("act-timeout").Style(style.Width(140))
							})
						})
						ui.Box().Style(style.Height(1), style.Background(p.border))
						ui.Text(locales.LoggingLevels()).Style(style.FontSize(13), style.FontWeight(600))
						ui.Form(func() {
							ui.Field(locales.DirSnapshottedLogLevel(), func() {
								ui.NumberInput(fieldSignal(&d.logDirSnap, onFloat), 0, 10, 1).Key("log-ds").Style(style.Width(140))
							})
							ui.Field(locales.DirIgnoredLogLevel(), func() {
								ui.NumberInput(fieldSignal(&d.logDirIgnored, onFloat), 0, 10, 1).Key("log-di").Style(style.Width(140))
							})
							ui.Field(locales.EntrySnapshottedLogLevel(), func() {
								ui.NumberInput(fieldSignal(&d.logEntrySnap, onFloat), 0, 10, 1).Key("log-es").Style(style.Width(140))
							})
							ui.Field(locales.EntryIgnoredLogLevel(), func() {
								ui.NumberInput(fieldSignal(&d.logEntryIgnored, onFloat), 0, 10, 1).Key("log-ei").Style(style.Width(140))
							})
						})
					}
				}).Style(style.MaxWidth(780))
			})
		})
	})
}

func (a *App) renderPolicyModals() {
	ui.Dialog(a.addPolicyModalOpenSig, func(panel ui.Element) {
		panel.Style(style.Width(440), style.Gap(16))
		ui.Text(locales.AddPathPolicy()).Style(style.FontSize(15.5), style.FontWeight(600))
		ui.Form(func() {
			ui.Field(locales.TargetFolderPath(), func() {
				ui.Row().Style(style.Gap(8)).Children(func() {
					ui.TextInput(a.newPolicyFolderPathSig).Key("new-pol-path").AutoFocus().Style(style.Grow(1))
					if a.desktopRunning {
						ui.Button(locales.BrowsePicker()).OnClick(func() {
							go a.pickDirectoryIntoSig(a.newPolicyFolderPathSig)
						})
					}
				})
			})
		})
		ui.Row().Style(style.Gap(8), style.Justify(style.End), style.Padding(4, 0, 0, 0)).Children(func() {
			ui.Button(locales.Cancel()).OnClick(func() {
				a.addPolicyModalOpen = false
				a.addPolicyModalOpenSig.Set(false)
			})
			ui.PrimaryButton(locales.Apply()).
				Disabled(func() bool { return strings.TrimSpace(a.newPolicyFolderPathSig.Get()) == "" }).
				OnClick(func() {
					_, st := a.activeRepoState()
					a.newPolicyFolderPath = a.newPolicyFolderPathSig.Peek()
					tgt := parseTargetKey(filepath.Clean(config.ExpandPath(a.newPolicyFolderPath)), st)
					a.addPolicyModalOpen = false
					a.addPolicyModalOpenSig.Set(false)
					a.policyTargetStr = tgt.String()
					a.policyLoadedTarget = ""
					a.loadPolicyTargetAsync(tgt)
					bumpSig(a.policyDataRevSig)
				})
		})
	})
}

func (a *App) savePolicyAction(target kopia.SourceInfo) {
	repoID := a.settings.ActiveRepoID
	if a.manager == nil || repoID == "" {
		return
	}
	pol := buildPolicyFromDraft(a.policyDraft, target.IsGlobal() || target.IsHostLevel())
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cli, err := a.manager.ClientFor(ctx, repoID)
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		if err := cli.SetPolicy(ctx, target, pol); err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.invalidateRepoPolicyCache(repoID)
		a.manager.RefreshRepo(ctx, repoID, false)
		a.uiUpdate(func() {
			a.loadPolicyTargetAsync(target)
		})
		a.toast(locales.PolicySaved(), false)
	}()
}

func (a *App) deletePolicyAction(target kopia.SourceInfo) {
	repoID := a.settings.ActiveRepoID
	if a.manager == nil || repoID == "" || target.IsGlobal() {
		return
	}
	label := target.String()
	if target.Path != "" {
		label = target.Path
	}
	go func() {
		if !a.confirmDestructive(locales.DeleteOverride()+": "+label+"?", locales.Delete()) {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cli, err := a.manager.ClientFor(ctx, repoID)
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		if err := cli.DeletePolicy(ctx, target); err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.invalidateRepoPolicyCache(repoID)
		a.manager.RefreshRepo(ctx, repoID, false)
		a.uiUpdate(func() {
			a.policyTargetStr = "(global)"
			a.policyLoadedTarget = ""
			a.loadPolicyTargetAsync(kopia.SourceInfo{})
			bumpSig(a.policyDataRevSig)
		})
		a.toast(locales.PolicyOverrideDeleted(), false)
	}()
}

func optIntFloat(v *int) float64 {
	if v == nil || *v < 0 {
		return 0
	}
	return float64(*v)
}

func floatOptInt(f float64) *int {
	n := int(f)
	if n <= 0 {
		return nil
	}
	return &n
}

func optBoolVal(v *bool, def bool) bool {
	if v == nil {
		return def
	}
	return *v
}

func boolPtr(b bool) *bool {
	return &b
}

func effIntStr(eff *kopia.Policy, fn func(*kopia.Policy) *int) string {
	if eff == nil {
		return "—"
	}
	v := fn(eff)
	if v == nil {
		return "—"
	}
	return intToStr(*v)
}
