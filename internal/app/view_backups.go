// @scope.file app.view_backups
// @hash sha256:8eb3e2d53a0e5e1b
// @implements spec.desktop_ui sha256:3041bbdcf0b5a494
// @ref default github.com/egoist/mygo@1.0.0-beta.13
// @ref default github.com/egoist/mygo/ui@1.0.0-beta.13
// @ref default config.store sha256:add1bd0d0a6c1212
// @ref default index.engine sha256:1aea8ec7725d31ae
// @ref default kopia.client sha256:c1253141ff6ec455
// @ref default kopia.manager sha256:c66ee1f41b67a67c
// @ref default kopia.types sha256:06dd81559d688041
// @ref default app.cache sha256:071637d041aabb5a
// @ref default app.core sha256:ff1528fa880e29a3
// @ref default app.signals sha256:97e939efffd20a9f
// @ref default app.theme sha256:4dcb782a392be18d
// @ref default app.view_connect sha256:92da1e76047edf0d
// @ref default app.view_diff sha256:ba494c208a5ff0aa
// @ref default app.view_policies sha256:a1508ddf3101c100
// @ref default app.view_snapshots sha256:1ea6208991e5b279
// Backups dashboard view rendering repository summary metrics, backup sources, and snapshot/pause/delete actions.

package app

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mygopia/internal/config"
	"mygopia/internal/kopia"
	"mygopia/locales"
)

func (a *App) renderBackupsView() {
	p := paletteOf()

	ui.ScrollView().Key("backups-scroll").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16, 20)).Children(func() {
		ui.Dynamic(func() {
			a.stateRev.Get()
			prof, st := a.activeRepoState()
			sources := st.SourceList()
			idxStats, hasIdx := a.indexer.Stats(prof.ID)
			syncingOffline := a.isActiveRepoSyncingOffline(prof, st)

			ui.Column().Style(s.Gap(14)).Children(func() {
				// Summary metrics strip (live cards dim cleanly while connecting; local search index stays crisp)
				ui.Row().Style(s.Wrap(true), s.Gap(12)).Children(func() {
					storageTitle, storageSub := storageBackendSummary(prof, st)
					if st.ContentStats != nil && st.ContentStats.PackedBytes > 0 {
						storageSub = formatBytes(st.ContentStats.PackedBytes)
					}
					cStorage := metricCard(locales.Storage(), storageTitle, storageSub)
					if syncingOffline {
						cStorage.Style(s.Opacity(0.5))
					}

					srcVal := intToStr(len(sources))
					if syncingOffline && len(sources) == 0 {
						srcVal = "—"
					}
					srcSub := ""
					if st.Sources != nil && st.Sources.LocalHost != "" {
						srcSub = st.Sources.LocalUsername + "@" + st.Sources.LocalHost
					}
					cSources := metricCard(locales.ActiveSources(), srcVal, srcSub)
					if syncingOffline {
						cSources.Style(s.Opacity(0.5))
					}

					idxVal := locales.NotIndexedYet()
					idxSub := ""
					if idxStats.Indexing {
						idxVal = locales.Indexing()
					} else if hasIdx {
						if idxStats.SnapshotCount == 1 {
							idxVal = locales.N1Snapshot()
						} else {
							idxVal = locales.SnapshotCount(idxStats.SnapshotCount)
						}
						idxSub = locales.IndexFilesDeletedSummary(idxStats.FileCount, idxStats.DeletedCount)
					}
					cIdx := metricCard(locales.SearchIndex(), idxVal, idxSub)
					if syncingOffline && !hasIdx {
						cIdx.Style(s.Opacity(0.5))
					}

					activeTasks := st.ActiveTaskCount()
					taskVal := intToStr(activeTasks)
					taskSub := locales.AllTasksIdle()
					if syncingOffline && activeTasks == 0 {
						taskVal = "—"
						taskSub = locales.ConnectingToRepository()
					} else if activeTasks > 0 {
						taskSub = locales.ActiveTasksCount(activeTasks)
					}
					cTasks := metricCard(locales.RunningTasks(), taskVal, taskSub)
					if syncingOffline {
						cTasks.Style(s.Opacity(0.5))
					}
				})

				// Action bar above Sources
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text(locales.NavBackups()).Style(s.FontSize(14), s.FontWeight(600))
					ui.Spacer()
					if len(sources) > 0 {
						ui.Button(locales.BackupAll()).Disabled(syncingOffline).OnClick(func() {
							a.triggerSnapshotAction(nil)
						})
					}
					ui.PrimaryButton("").Disabled(syncingOffline).Style(s.Gap(6)).Children(func() {
						ui.Icon(iconPlus).Style(s.FontSize(13.5))
						ui.Text(locales.AddFolder()).Style(s.SingleLine(true))
					}).OnClick(func() {
						a.newSourcePath = ""
						a.newSourceSnapNow = true
						a.newSourcePathSig.Set("")
						a.newSourceSnapNowSig.Set(true)
						a.addSourceModalOpen = true
						a.addSourceModalOpenSig.Set(true)
					})
				})

				if len(sources) == 0 {
					if syncingOffline {
						card(func() {
							ui.Column().Style(s.Align(s.Center), s.Justify(s.Center), s.Padding(32, 24), s.Gap(6)).Children(func() {
								ui.Text(locales.ConnectingToRepository()).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(p.muted))
								ui.Text(locales.EstablishingStorageConnectionHint()).Style(s.FontSize(12), s.TextColor(p.muted))
							})
						}).Style(s.Opacity(0.6))
						return
					}
					card(func() {
						emptyState(
							iconFolder,
							locales.NoBackupSourcesYet(),
							locales.AddALocalFolderToStartEncrypted(),
							locales.AddFolder(),
							func() {
								a.newSourcePath = ""
								a.newSourceSnapNow = true
								a.newSourcePathSig.Set("")
								a.newSourceSnapNowSig.Set(true)
								a.addSourceModalOpen = true
								a.addSourceModalOpenSig.Set(true)
							},
						)
					})
					return
				}

				// Source cards (dimmed while stale/connecting until live refresh lands)
				srcListCol := ui.Column().Style(s.Gap(8))
				if syncingOffline {
					srcListCol.Style(s.Opacity(0.55))
				}
				srcListCol.Children(func() {
					for _, item := range sources {
						src := item
						srcKey := src.Source.String()
						ui.Column().Key("src-"+srcKey).
							Style(s.Padding(11, 14), s.Gap(6), s.Radius(8), s.Background(p.cardBg), s.BorderWidth(1), s.BorderColor(p.border)).
							Children(func() {
								ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
									ui.Icon(iconFolder).Style(s.FontSize(16.5), s.TextColor(p.accent))
									ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
										ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
											ui.Text(src.Source.Path).Tooltip(src.Source.Path).Style(s.FontSize(13.5), s.FontWeight(600), s.SingleLine(true))
											a.renderSourceStatusBadge(src.Status)
										})
										hostLine := src.Source.UserName + "@" + src.Source.Host
										ui.Text(hostLine).Style(s.FontSize(11.5), s.TextColor(p.muted), s.SingleLine(true))
									})

									// Quick ergonomic actions
									ui.Row().Style(s.Gap(6), s.NoShrink(true)).Children(func() {
										isRunning := src.Status == "UPLOADING" || src.Status == "PENDING"
										if isRunning {
											ui.Button(locales.CancelBackup()).Disabled(syncingOffline).OnClick(func() {
												sCopy := src.Source
												a.cancelSnapshotAction(&sCopy)
											})
										} else {
											ui.PrimaryButton(locales.BackupNow()).Disabled(syncingOffline).OnClick(func() {
												sCopy := src.Source
												a.triggerSnapshotAction(&sCopy)
											})
										}

										if src.Status == "PAUSED" {
											ui.Button(locales.Resume()).Disabled(syncingOffline).OnClick(func() {
												sCopy := src.Source
												a.pauseResumeSourceAction(sCopy, false)
											})
										} else {
											ui.Button(locales.Pause()).Disabled(syncingOffline).OnClick(func() {
												sCopy := src.Source
												a.pauseResumeSourceAction(sCopy, true)
											})
										}

										ui.Button(locales.Browse()).Disabled(syncingOffline).OnClick(func() {
											a.openSnapshotsForSource(src.Source)
										})
										ui.Button(locales.Policy()).Disabled(syncingOffline).OnClick(func() {
											a.openPolicyForTarget(src.Source)
										})
									})
								})

								// Live Upload Progress Bar when UPLOADING
								if src.Upload != nil && (src.Status == "UPLOADING" || src.Status == "PENDING") {
									done := src.Upload.CachedBytes + src.Upload.HashedBytes
									var frac float64 = -1
									if src.Upload.EstimatedBytes > 0 {
										frac = min(1.0, float64(done)/float64(src.Upload.EstimatedBytes))
									}
									ui.Column().Style(s.Gap(4), s.Padding(2, 0, 0, 0)).Children(func() {
										ui.ProgressBar(frac).Label(locales.Uploading())
										ui.Row().Style(s.Gap(12)).Children(func() {
											ui.Textf("%s / %s", formatBytes(done), formatBytes(src.Upload.EstimatedBytes)).
												Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(p.muted))
											if src.Upload.CurrentDirectory != "" {
												ui.Text(src.Upload.CurrentDirectory).
													Tooltip(src.Upload.CurrentDirectory).
													Style(s.FontSize(11.5), s.TextColor(p.muted), s.SingleLine(true))
											}
										})
									})
								}

								// Metadata footer row
								ui.Row().Style(s.Align(s.Center), s.Gap(12)).Children(func() {
									if src.LastSnapshot != nil && !src.LastSnapshot.StartTime.IsZero() {
										lastStr := formatShortTime(src.LastSnapshot.StartTime.Time)
										if src.LastSnapshot.RootEntry != nil && src.LastSnapshot.RootEntry.DirSummary != nil {
											lastStr += " · " + formatBytes(src.LastSnapshot.RootEntry.DirSummary.TotalFileSize)
										}
										ui.Text(locales.LastBackupTime(lastStr)).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(p.muted))
									} else {
										ui.Text(locales.NeverBackedUp()).Style(s.FontSize(11.5), s.TextColor(p.muted))
									}

									if src.NextSnapshotTime != nil && !src.NextSnapshotTime.IsZero() {
										ui.Text(locales.NextRunTime(formatShortTime(src.NextSnapshotTime.Time))).
											Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(p.muted))
									} else if src.Schedule.Manual {
										ui.Text(locales.ManualSchedule()).Style(s.FontSize(11.5), s.TextColor(p.muted))
									}

									ui.Spacer()
									ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
										localDir, hasLocal := a.resolveLocalDiffDir(src.Source, st)
										if src.LastSnapshot != nil && hasLocal {
											compactButton(locales.DiffLocal()).Disabled(syncingOffline).OnClick(func() {
												a.openDiffForSource(src.Source, "", diffTargetLocalDir)
											})
										}
										if a.desktopRunning && hasLocal {
											compactButton(locales.RevealInFileManager()).OnClick(func() {
												_ = mygo.Shell.OpenPath(localDir)
											})
										}
										compactButton(locales.RemoveSource()).Disabled(syncingOffline).Style(s.TextColor(s.Palette.Danger)).OnClick(func() {
											a.removeSourceAction(src.Source)
										})
									})
								})
							})
					}
				})
			})
		})
	})
}

func (a *App) renderSourceStatusBadge(status string) {
	p := paletteOf()

	switch status {
	case "UPLOADING":
		statusPill(locales.Uploading(), s.Palette.Accent, p.accentSoft)
	case "PENDING":
		statusPill(locales.Pending(), s.Palette.Warning, p.warningSoft)
	case "PAUSED":
		statusPill(locales.Paused(), s.Palette.Warning, p.warningSoft)
	case "FAILED":
		statusPill(locales.Failed(), s.Palette.Danger, p.dangerSoft)
	default:
		statusPill(locales.Idle(), s.Palette.Success, p.successSoft)
	}
}

func (a *App) renderAddSourceModal() {
	ui.Dialog(a.addSourceModalOpenSig, func(panel ui.Element) {
		panel.Style(s.Width(460), s.Gap(16))
		ui.Text(locales.AddBackupSource()).Style(s.FontSize(15.5), s.FontWeight(600))
		ui.Form(func() {
			ui.Field(locales.FolderPath(), func() {
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.TextInput(a.newSourcePathSig).
						Placeholder("/Users/you/Documents").Key("new-src-path").
						AutoFocus().
						Style(s.Grow(1))
					if a.desktopRunning {
						ui.Button(locales.BrowsePicker()).OnClick(func() {
							go a.pickDirectoryIntoSig(a.newSourcePathSig)
						})
					}
				})
			})
			ui.Field("", func() {
				ui.Checkbox(a.newSourceSnapNowSig, locales.StartFirstBackupImmediately())
			})
		})
		ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
			ui.Button(locales.Cancel()).OnClick(func() {
				a.addSourceModalOpen = false
				a.addSourceModalOpenSig.Set(false)
			})
			ui.PrimaryButton(locales.AddBackup()).
				Disabled(func() bool { return strings.TrimSpace(a.newSourcePathSig.Get()) == "" }).
				OnClick(func() {
					a.newSourcePath = a.newSourcePathSig.Peek()
					a.newSourceSnapNow = a.newSourceSnapNowSig.Peek()
					folder := filepath.Clean(config.ExpandPath(a.newSourcePath))
					snapNow := a.newSourceSnapNow
					a.addSourceModalOpen = false
					a.addSourceModalOpenSig.Set(false)
					a.createSourceAction(folder, snapNow)
				})
		})
	})
}

func (a *App) createSourceAction(folder string, snapNow bool) {
	repoID := a.settings.ActiveRepoID
	if a.manager == nil || repoID == "" {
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
		if _, err := cli.CreateSource(ctx, folder, snapNow, &kopia.Policy{}); err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.invalidateRepoSnapshotsCache(repoID)
		a.invalidateRepoPolicyCache(repoID)
		a.manager.RefreshRepo(ctx, repoID, false)
		a.toast(locales.SourceAdded(), false)
	}()
}

func (a *App) triggerSnapshotAction(src *kopia.SourceInfo) {
	repoID := a.settings.ActiveRepoID
	autoIndex := a.settings.AutoIndex
	if a.manager == nil || repoID == "" {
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
		if err := cli.TriggerSnapshot(ctx, src); err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.invalidateRepoSnapshotsCache(repoID)
		a.manager.RefreshRepo(ctx, repoID, false)
		a.toast(locales.BackupTriggered(), false)

		if autoIndex {
			go func() {
				time.Sleep(3 * time.Second)
				a.invalidateRepoSnapshotsCache(repoID)
				st, ok := a.manager.State(repoID)
				if ok && st.Connected() {
					idxCtx, idxCancel := context.WithTimeout(context.Background(), 2*time.Minute)
					a.manager.RefreshRepo(idxCtx, repoID, false)
					_ = a.indexer.IndexRepo(idxCtx, repoID, st.Profile.Name, cli)
					idxCancel()
					a.uiUpdate(func() {
						a.searchDirty = true
						a.searchVerHistKey = ""
					})
				}
			}()
		}
	}()
}

func (a *App) cancelSnapshotAction(src *kopia.SourceInfo) {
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
		if err := cli.CancelSnapshot(ctx, src); err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.manager.RefreshRepo(ctx, repoID, false)
	}()
}

func (a *App) pauseResumeSourceAction(src kopia.SourceInfo, pause bool) {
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
		if pause {
			err = cli.PauseSource(ctx, &src)
		} else {
			err = cli.ResumeSource(ctx, &src)
		}
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.manager.RefreshRepo(ctx, repoID, false)
	}()
}

func (a *App) removeSourceAction(src kopia.SourceInfo) {
	repoID := a.settings.ActiveRepoID
	if a.manager == nil || repoID == "" {
		return
	}
	go func() {
		if !a.confirmDestructive(locales.RemoveSource()+": "+src.Path+"?", locales.Remove()) {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cli, err := a.manager.ClientFor(ctx, repoID)
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		snaps, err := cli.ListSnapshots(ctx, src, true)
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		ids := make([]string, 0, len(snaps.Snapshots))
		for _, sn := range snaps.Snapshots {
			ids = append(ids, sn.ID)
		}
		err = cli.DeleteSnapshots(ctx, kopia.DeleteSnapshotsRequest{
			Source:                src,
			SnapshotManifestIDs:   ids,
			DeleteSourceAndPolicy: true,
		})
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.invalidateRepoSnapshotsCache(repoID)
		a.invalidateRepoPolicyCache(repoID)
		a.manager.RefreshRepo(ctx, repoID, false)
		a.toast(locales.SourceRemoved(), false)
	}()
}
