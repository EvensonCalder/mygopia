// @scope.file app.view_tasks_repo_settings
// @hash sha256:c59bcac763cba6fe
// @implements spec.desktop_ui sha256:3041bbdcf0b5a494
// @ref default github.com/egoist/mygo@1.0.0-beta.13
// @ref default github.com/egoist/mygo/ui@1.0.0-beta.13
// @ref default config.store sha256:add1bd0d0a6c1212
// @ref default index.engine sha256:1aea8ec7725d31ae
// @ref default kopia.cli sha256:f11fd6c9a799ad7e
// @ref default kopia.client sha256:c1253141ff6ec455
// @ref default kopia.manager sha256:8e9544af3ec965fd
// @ref default kopia.types sha256:06dd81559d688041
// @ref default app.cache sha256:071637d041aabb5a
// @ref default app.command_palette sha256:5c37de0303a0f7ee
// @ref default app.fda_darwin sha256:ed322570bf45fcfc
// @ref default app.fda_other sha256:4d634706dad1b06e
// @ref default app.core sha256:eeb7ee4fa08cb614
// @ref default app.locale sha256:0ce2d55e5d85d9b3
// @ref default app.signals sha256:97e939efffd20a9f
// @ref default app.theme sha256:4dcb782a392be18d
// @ref default app.view_connect sha256:09aab3e63b0eb131
// @ref default app.view_diff sha256:ba494c208a5ff0aa
// Tasks/logs inspector, repository settings (format, bandwidth, maintenance, notifications), and app preferences view.

package app

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mygopia/internal/config"
	"mygopia/internal/index"
	"mygopia/internal/kopia"
	"mygopia/locales"
)

type throttleFormDraft struct {
	uploadKBps   float64
	downloadKBps float64
	readsPerSec  float64
	writesPerSec float64
	listsPerSec  float64
}

type maintFormDraft struct {
	owner         string
	enableQuick   bool
	quickHours    float64
	enableFull    bool
	fullHours     float64
	runningAction bool
}

type notifyProfileDraft struct {
	name         string
	method       string // webhook, email, pushover
	minSeverity  string
	webhookURL   string
	httpMethod   string
	smtpServer   string
	smtpPort     string
	smtpUser     string
	smtpPassword string
	mailFrom     string
	mailTo       string
	pushToken    string
	pushUserKey  string
}

// ============================================================================
// Tasks & Server Logs View
// ============================================================================

func taskKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "snapshot":
		return locales.TaskKindSnapshot()
	case "restore":
		return locales.TaskKindRestore()
	case "maintenance":
		return locales.TaskKindMaintenance()
	case "estimate":
		return locales.TaskKindEstimate()
	case "sync":
		return locales.TaskKindSync()
	default:
		return kind
	}
}

func (a *App) renderTasksView() {
	p := paletteOf()

	watchChange(a.tasksTabSig.Get, func(v, _ int) {
		a.tasksTab = v
	})
	watchChange(a.selectedTaskIDSig.Get, func(tid, _ string) {
		a.selectedTaskID = tid
		if tid != "" {
			a.loadTaskLogsAsync(tid)
		}
	})

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16, 20), s.Gap(12)).Children(func() {
		ui.Tabs(a.tasksTabSig, locales.BackgroundTasks(), locales.ServerOutput())

		ui.DynamicOn(a.tasksTabSig.Get, func(tab int) {
			if tab == 1 {
				card(func() {
					ui.ScrollView().Key("srv-log-scroll").Style(s.Grow(1)).Children(func() {
						ui.Text(func() string {
							a.stateRev.Get()
							_, st := a.activeRepoState()
							if len(st.ServerLogs) == 0 {
								return "—"
							}
							return strings.Join(st.ServerLogs, "\n")
						}).Selectable().Style(s.Font("monospace"), s.FontSize(11.5))
					})
				}).Style(s.Grow(1))
				return
			}

			tasksMemo := ui.NewMemoFunc(func() []kopia.TaskInfo {
				a.stateRev.Get()
				_, st := a.activeRepoState()
				return st.Tasks
			}, nil)

			ui.Show(func() bool { return len(tasksMemo.Get()) == 0 }, func() {
				card(func() {
					emptyState(iconTasks, locales.NoTasksRecordedYet(), "", "", nil)
				}).Style(s.Grow(1))
			}, func() {
				cols := []ui.TableColumn{
					{ID: "kind", Title: locales.Kind(), Width: 105},
					{ID: "desc", Title: locales.Description(), Width: 255, MinWidth: 150},
					{ID: "status", Title: locales.Status(), Width: 98},
					{ID: "started", Title: locales.Started(), Width: 172},
					{ID: "dur", Title: locales.Duration(), Width: 82, Align: s.End},
					{ID: "prog", Title: locales.Progress(), Width: 220},
				}

				card(func() {
					tbl := ui.Table(tasksMemo, func(tk kopia.TaskInfo) string { return tk.ID }, cols, func(tk kopia.TaskInfo, col int) {
						isSel := func() bool { return a.selectedTaskIDSig.Get() == tk.ID }
						primaryCol := func() s.Color {
							c1, _, _ := tableRowColors(isSel())
							return c1
						}
						secondaryCol := func() s.Color {
							_, c2, _ := tableRowColors(isSel())
							return c2
						}
						switch col {
						case 0:
							ui.Text(taskKindLabel(tk.Kind)).Style(s.FontWeight(500), s.TextColor(primaryCol), s.SingleLine(true))
						case 1:
							ui.Text(tk.Description).Tooltip(tk.Description).Style(s.TextColor(primaryCol), s.SingleLine(true))
						case 2:
							switch tk.Status {
							case "RUNNING":
								tableStatusPillDyn(isSel, locales.Running(), s.Palette.Accent, p.accentSoft)
							case "CANCELING":
								tableStatusPillDyn(isSel, locales.Canceling(), s.Palette.Warning, p.warningSoft)
							case "SUCCESS":
								tableStatusPillDyn(isSel, locales.Succeeded(), s.Palette.Success, p.successSoft)
							case "FAILED":
								tableStatusPillDyn(isSel, locales.Failed(), s.Palette.Danger, p.dangerSoft)
							case "CANCELED":
								tableStatusPillDyn(isSel, locales.Canceled(), p.muted, p.subtleBg)
							default:
								tableStatusPillDyn(isSel, tk.Status, p.muted, p.subtleBg)
							}
						case 3:
							ui.Text(formatTimestamp(tk.StartTime.Time)).Style(s.FontFeatures("tnum"), s.TextColor(secondaryCol), s.SingleLine(true))
						case 4:
							if tk.StartTime.IsZero() {
								ui.Text("—").Style(s.TextColor(secondaryCol), s.SingleLine(true))
							} else {
								end := time.Now()
								if tk.EndTime != nil && !tk.EndTime.IsZero() {
									end = tk.EndTime.Time
								}
								ui.Text(formatDuration(end.Sub(tk.StartTime.Time))).Style(s.FontFeatures("tnum"), s.TextColor(primaryCol), s.SingleLine(true))
							}
						case 5:
							msg := tk.ProgressInfo
							if tk.ErrorMessage != "" {
								msg = tk.ErrorMessage
							}
							ui.Text(msg).Tooltip(msg).Style(s.TextColor(secondaryCol), s.SingleLine(true))
						}
					}).Select(a.selectedTaskIDSig).Style(s.Grow(1))
					tbl.Rows.KeepAccent()
				}).Style(s.Grow(1), s.Padding(0))

				// Selected task log panel
				ui.Dynamic(func() {
					tid := a.selectedTaskIDSig.Get()
					a.tasksDataRevSig.Get()
					a.stateRev.Get()
					if tid == "" {
						return
					}
					_, st := a.activeRepoState()
					var selTask *kopia.TaskInfo
					for i := range st.Tasks {
						if st.Tasks[i].ID == tid {
							selTask = &st.Tasks[i]
							break
						}
					}
					if selTask == nil {
						return
					}
					card(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
							ui.Text(locales.TaskLogs()+" — "+selTask.Description).Style(s.FontSize(13), s.FontWeight(600), s.Grow(1), s.SingleLine(true))
							if selTask.IsRunning() {
								compactButton(locales.CancelTask()).Style(s.TextColor(s.Palette.Danger)).OnClick(func() {
									a.cancelTaskAction(selTask.ID)
								})
							}
						})
						ui.ScrollView().Key("task-log-" + selTask.ID).Style(s.Height(160)).Children(func() {
							if len(a.selectedTaskLogs) == 0 {
								if selTask.ErrorMessage != "" {
									ui.Text(selTask.ErrorMessage).Style(s.TextColor(s.Palette.Danger)).Selectable()
								} else {
									ui.Text("—").Style(s.TextColor(p.muted))
								}
								return
							}
							var lines []string
							for _, l := range a.selectedTaskLogs {
								lines = append(lines, l.Text)
							}
							ui.Text(strings.Join(lines, "\n")).Selectable().Style(s.Font("monospace"), s.FontSize(11.5))
						})
					})
				})
			})
		})
	})
}

func (a *App) loadTaskLogsAsync(taskID string) {
	repoID := a.settings.ActiveRepoID
	if a.manager == nil || repoID == "" || taskID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		logs, err := a.manager.TaskLogs(ctx, repoID, taskID)
		if err == nil {
			a.uiUpdate(func() {
				if a.selectedTaskID == taskID {
					a.selectedTaskLogs = logs
					bumpSig(a.tasksDataRevSig)
				}
			})
		}
	}()
}

func (a *App) cancelTaskAction(taskID string) {
	repoID := a.settings.ActiveRepoID
	if a.manager == nil || repoID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cli, err := a.manager.ClientFor(ctx, repoID)
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		if err := cli.CancelTask(ctx, taskID); err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.manager.RefreshRepo(ctx, repoID, false)
	}()
}

// ============================================================================
// Repository, Throttling, Maintenance & Notifications View
// ============================================================================

func (a *App) renderRepoView() {
	p := paletteOf()

	syncDrafts := func(prof config.RepoProfile, st kopia.RepoSnapshotState) {
		if st.Status != nil && a.repoDescLoadedID != prof.ID {
			a.repoDescLoadedID = prof.ID
			a.repoDescDraft = st.Status.Description
		}
		if st.Throttle != nil && a.throttleLoadedID != prof.ID {
			a.throttleLoadedID = prof.ID
			a.throttleDraft = throttleFormDraft{
				uploadKBps:   st.Throttle.UploadBytesPerSecond / 1024.0,
				downloadKBps: st.Throttle.DownloadBytesPerSecond / 1024.0,
				readsPerSec:  st.Throttle.ReadsPerSecond,
				writesPerSec: st.Throttle.WritesPerSecond,
				listsPerSec:  st.Throttle.ListsPerSecond,
			}
		}
		if st.Maintenance != nil && a.maintLoadedID != prof.ID {
			a.maintLoadedID = prof.ID
			a.maintDraft = maintFormDraft{
				owner:       st.Maintenance.Owner,
				enableQuick: st.Maintenance.QuickCycle.Enabled,
				quickHours:  float64(time.Duration(st.Maintenance.QuickCycle.Interval).Hours()),
				enableFull:  st.Maintenance.FullCycle.Enabled,
				fullHours:   float64(time.Duration(st.Maintenance.FullCycle.Interval).Hours()),
			}
			if a.maintDraft.quickHours <= 0 {
				a.maintDraft.quickHours = 1
			}
			if a.maintDraft.fullHours <= 0 {
				a.maintDraft.fullHours = 24
			}
		}
		if a.notifyForm.method == "" {
			a.notifyForm.method = "webhook"
			a.notifyForm.httpMethod = "POST"
			a.notifyForm.smtpPort = "587"
			a.notifyForm.minSeverity = "0 (Info)"
		}
	}

	watchChange(a.repoTabSig.Get, func(v, _ int) {
		a.repoTab = v
	})

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16, 20), s.Gap(12)).Children(func() {
		ui.Tabs(a.repoTabSig,
			locales.ConnectionFormat(),
			locales.BandwidthRateLimits(),
			locales.Maintenance(),
			locales.Notifications(),
		)

		ui.ScrollView().Key("repo-scroll").Style(s.Grow(1), s.Padding(0, 4, 8, 0)).Children(func() {
			ui.Column().Style(s.Gap(14), s.MaxWidth(760)).Children(func() {
				ui.DynamicOn(a.repoTabSig.Get, func(tab int) {
					prof, st := a.activeRepoState()
					syncDrafts(prof, st)

					switch tab {
					case 0:
						ui.Dynamic(func() {
							a.stateRev.Get()
							curProf, curSt := a.activeRepoState()
							if curSt.ContentStats != nil {
								savedBytes := max(int64(0), curSt.ContentStats.OriginalBytes-curSt.ContentStats.PackedBytes)
								savedSub := ""
								if curSt.ContentStats.OriginalBytes > 0 && savedBytes > 0 {
									pct := float64(savedBytes) * 100.0 / float64(curSt.ContentStats.OriginalBytes)
									savedSub = fmt.Sprintf("-%.1f%%", pct)
								}
								ui.Row().Style(s.Wrap(true), s.Gap(12)).Children(func() {
									metricCard(locales.OriginalLogicalData(), formatBytes(curSt.ContentStats.OriginalBytes), "")
									metricCard(locales.DeduplicatedPackedSize(), formatBytes(curSt.ContentStats.PackedBytes), "")
									metricCard(locales.SpaceSaved(), formatBytes(savedBytes), savedSub)
									metricCard(locales.ContentChunks(), fmt.Sprintf("%d", curSt.ContentStats.Count), "")
								})
							}

							card(func() {
								ui.Text(locales.ConnectionFormat()).Style(s.FontSize(14), s.FontWeight(600))
								if curSt.Status != nil {
									storageTitle, storageDetail := storageBackendSummary(curProf, curSt)
									storageVal := storageTitle
									if curSt.Status.Storage == "" && storageDetail != "" {
										storageVal = storageTitle + " (" + storageDetail + ")"
									}
									kvRow(locales.Storage(), storageVal)
									kvRow(locales.ConfigFile(), curProf.ConfigFile)
									kvRow(locales.FormatVersion(), intToStr(curSt.Status.FormatVersion))
									kvRow(locales.EncryptionAlgorithm(), curSt.Status.Encryption)
									kvRow(locales.HashAlgorithm(), curSt.Status.Hash)
									kvRow(locales.ContentSplitter(), curSt.Status.Splitter)
									if curSt.Status.ECC != "" {
										kvRow(locales.ReedSolomonECC(), fmt.Sprintf("%s (%d%%)", curSt.Status.ECC, curSt.Status.ECCOverheadPercent))
									}
									kvRow(locales.ClientIdentity(), curSt.Status.Username+"@"+curSt.Status.Hostname)
								}
							})
						})

						card(func() {
							ui.Form(func() {
								ui.Field(locales.ClientDescription(), func() {
									ui.Row().Style(s.Gap(8)).Children(func() {
										ui.TextInput(fieldSignal(&a.repoDescDraft)).Key("repo-edit-desc").Style(s.Grow(1))
										ui.Button(locales.Save()).OnClick(func() {
											a.saveRepoDescriptionAction(a.repoDescDraft)
										})
									})
								})
							})

							ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
								if a.desktopRunning && prof.ConfigFile != "" {
									ui.Button(locales.RevealInFileManager()).OnClick(func() {
										mygo.Shell.ShowItemInFolder(prof.ConfigFile)
									})
								}
								ui.Button(locales.SyncRefresh()).OnClick(func() {
									a.triggerManualRefresh()
								})
								ui.Button(locales.DisconnectRepository()).Style(s.TextColor(s.Palette.Danger)).OnClick(func() {
									a.disconnectRepoAction()
								})
							})
						})

					case 1:
						card(func() {
							ui.Text(locales.BandwidthRateLimits()).Style(s.FontSize(14), s.FontWeight(600))
							td := &a.throttleDraft
							ui.Form(func() {
								ui.Field(locales.MaxUploadSpeedKBS0Unlimited(), func() {
									ui.NumberInput(fieldSignal(&td.uploadKBps), 0, 10485760, 256).Key("th-up").Style(s.Width(180))
								})
								ui.Field(locales.MaxDownloadSpeedKBS0Unlimited(), func() {
									ui.NumberInput(fieldSignal(&td.downloadKBps), 0, 10485760, 256).Key("th-down").Style(s.Width(180))
								})
								ui.Field(locales.MaxReadsSec(), func() {
									ui.NumberInput(fieldSignal(&td.readsPerSec), 0, 100000, 10).Key("th-r").Style(s.Width(180))
								})
								ui.Field(locales.MaxWritesSec(), func() {
									ui.NumberInput(fieldSignal(&td.writesPerSec), 0, 100000, 10).Key("th-w").Style(s.Width(180))
								})
								ui.Field(locales.MaxListsSec(), func() {
									ui.NumberInput(fieldSignal(&td.listsPerSec), 0, 100000, 5).Key("th-l").Style(s.Width(180))
								})
							})
							ui.Row().Style(s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
								ui.PrimaryButton(locales.SaveBandwidthLimits()).OnClick(func() {
									a.saveThrottleAction()
								})
							})
						})

					case 2:
						card(func() {
							ui.Text(locales.Maintenance()).Style(s.FontSize(14), s.FontWeight(600))
							md := &a.maintDraft
							ui.Dynamic(func() {
								a.stateRev.Get()
								_, curSt := a.activeRepoState()
								if curSt.Maintenance != nil {
									kvRow(locales.NextQuickRun(), formatTimestamp(curSt.Maintenance.Schedule.NextQuickMaintenanceTime.Time))
									kvRow(locales.NextFullRun(), formatTimestamp(curSt.Maintenance.Schedule.NextFullMaintenanceTime.Time))
									ui.Box().Style(s.Height(1), s.Background(p.border))
								}
							})
							enQuickSig := fieldSignal(&md.enableQuick)
							enFullSig := fieldSignal(&md.enableFull)
							ui.Form(func() {
								ui.Field(locales.MaintenanceOwner(), func() {
									ui.TextInput(fieldSignal(&md.owner)).Placeholder("user@host").Key("mnt-owner")
								})
								ui.Field("", func() {
									ui.Checkbox(enQuickSig, locales.EnableQuickMaintenance())
								})
								ui.Field(locales.QuickIntervalHours(), func() {
									ui.NumberInput(fieldSignal(&md.quickHours), 0.25, 720, 1).Key("mnt-qh").Style(s.Width(150)).Disabled(func() bool { return !enQuickSig.Get() })
								})
								ui.Field("", func() {
									ui.Checkbox(enFullSig, locales.EnableFullMaintenance())
								})
								ui.Field(locales.FullIntervalHours(), func() {
									ui.NumberInput(fieldSignal(&md.fullHours), 1, 2160, 6).Key("mnt-fh").Style(s.Width(150)).Disabled(func() bool { return !enFullSig.Get() })
								})
							})
							runningMaint := func() bool {
								a.repoDataRevSig.Get()
								return md.runningAction
							}
							ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Wrap(true), s.Padding(4, 0, 0, 0)).Children(func() {
								ui.Button(locales.RunQuickMaintenance()).Disabled(runningMaint).OnClick(func() {
									a.runMaintenanceAction(false)
								})
								ui.Button(locales.RunFullMaintenance()).Disabled(runningMaint).OnClick(func() {
									a.runMaintenanceAction(true)
								})
								ui.PrimaryButton(locales.SaveMaintenanceConfig()).OnClick(func() {
									a.saveMaintenanceAction()
								})
							})
						})

					case 3:
						ui.Dynamic(func() {
							a.stateRev.Get()
							_, curSt := a.activeRepoState()
							if len(curSt.NotificationProfiles) > 0 {
								card(func() {
									ui.Text(locales.NotificationProfiles()).Style(s.FontSize(14), s.FontWeight(600))
									for _, np := range curSt.NotificationProfiles {
										profItem := np
										ui.Row().Key("np-"+profItem.ProfileName).Style(s.Align(s.Center), s.Gap(10), s.Padding(6, 0)).Children(func() {
											ui.Text(profItem.ProfileName).Style(s.FontWeight(600), s.Grow(1))
											statusPill(profItem.MethodConfig.Type, p.text, p.subtleBg)
											compactButton(locales.Delete()).Style(s.TextColor(s.Palette.Danger)).OnClick(func() {
												a.deleteNotificationProfileAction(profItem.ProfileName)
											})
										})
									}
								})
							}
						})

						card(func() {
							ui.Text(locales.NewNotificationProfile()).Style(s.FontSize(14), s.FontWeight(600))
							nf := &a.notifyForm
							nameSig := fieldSignal(&nf.name)
							methodSig := fieldSignal(&nf.method)
							ui.Form(func() {
								ui.Field(locales.ProfileName(), func() {
									ui.TextInput(nameSig).Placeholder("ops-alerts").Key("nf-name")
								})
								ui.Field(locales.NotificationMethod(), func() {
									ui.Select(methodSig, []string{"webhook", "email", "pushover"}).Key("nf-method")
								})
								ui.Field(locales.MinimumSeverity(), func() {
									ui.Select(fieldSignal(&nf.minSeverity), []string{"-100 (Verbose)", "-10 (Report)", "0 (Info)", "10 (Warning)", "20 (Error)"}).Key("nf-sev")
								})

								ui.DynamicOn(methodSig.Get, func(m string) {
									switch m {
									case "webhook":
										ui.Field(locales.WebhookURL(), func() {
											ui.TextInput(fieldSignal(&nf.webhookURL)).Placeholder("https://hooks.example.com/kopia").Key("nf-wh-url")
										})
										ui.Field(locales.HttpMethod(), func() {
											ui.Select(fieldSignal(&nf.httpMethod), []string{"POST", "PUT"}).Key("nf-wh-m")
										})
									case "email":
										ui.Field(locales.SmtpServer(), func() {
											ui.Row().Style(s.Gap(8)).Children(func() {
												ui.TextInput(fieldSignal(&nf.smtpServer)).Placeholder("smtp.example.com").Key("nf-smtp-s").Style(s.Grow(1))
												ui.TextInput(fieldSignal(&nf.smtpPort)).Placeholder("587").Key("nf-smtp-p").Style(s.Width(80))
											})
										})
										ui.Field(locales.SmtpUsername(), func() {
											ui.TextInput(fieldSignal(&nf.smtpUser)).Key("nf-smtp-u")
										})
										ui.Field(locales.SmtpPassword(), func() {
											ui.TextInput(fieldSignal(&nf.smtpPassword)).Password(true).Key("nf-smtp-pw")
										})
										ui.Field(locales.MailFrom(), func() {
											ui.TextInput(fieldSignal(&nf.mailFrom)).Key("nf-from")
										})
										ui.Field(locales.MailTo(), func() {
											ui.TextInput(fieldSignal(&nf.mailTo)).Key("nf-to")
										})
									case "pushover":
										ui.Field(locales.PushoverAppToken(), func() {
											ui.TextInput(fieldSignal(&nf.pushToken)).Password(true).Key("nf-po-tok")
										})
										ui.Field(locales.PushoverUserKey(), func() {
											ui.TextInput(fieldSignal(&nf.pushUserKey)).Key("nf-po-uk")
										})
									}
								})
							})
							ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
								ui.Button(locales.SendTest()).OnClick(func() {
									a.saveOrTestNotificationAction(true)
								})
								ui.PrimaryButton(locales.SaveProfile()).Disabled(func() bool { return strings.TrimSpace(nameSig.Get()) == "" }).OnClick(func() {
									a.saveOrTestNotificationAction(false)
								})
							})
						})
					}
				})
			})
		})
	})
}

func kvRow(k, v string) {
	p := paletteOf()
	ui.Row().Style(s.Align(s.Center), s.Gap(12)).Children(func() {
		ui.Text(k).Style(s.Width(170), s.NoShrink(true), s.TextColor(p.muted), s.FontSize(12.5))
		ui.Text(v).Selectable().Style(s.FontSize(12.5), s.Grow(1))
	})
}

func (a *App) saveRepoDescriptionAction(desc string) {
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
		if _, err := cli.SetDescription(ctx, strings.TrimSpace(desc)); err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.manager.RefreshRepo(ctx, repoID, false)
		a.toast(locales.SettingsSaved(), false)
	}()
}

func (a *App) disconnectRepoAction() {
	repoID := a.settings.ActiveRepoID
	if a.manager == nil || repoID == "" {
		return
	}
	go func() {
		if !a.confirmDestructive(locales.DisconnectRepository()+"?", locales.DisconnectRepository()) {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cli, err := a.manager.ClientFor(ctx, repoID)
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		if err := cli.DisconnectRepo(ctx); err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.indexer.RemoveRepo(repoID)
		a.invalidateRepoSnapshotsCache(repoID)
		a.invalidateRepoPolicyCache(repoID)
		a.manager.RefreshRepo(ctx, repoID, false)
		a.uiUpdate(func() {
			a.settings.Repositories = config.DiscoverProfiles(a.settings.Repositories, a.settings.EffectiveConfigDir())
			if a.manager != nil {
				a.manager.SyncProfiles(a.settings.Repositories)
			}
			a.forceOnboardingRepoID = repoID
			if a.settings.ActiveRepoID == repoID {
				a.setSnapshotsSlice(nil)
				a.selectedSnapIdx = -1
				a.browserBreadcrumbs = nil
				a.setBrowserEntriesSlice(nil)
				a.diffSnapshots = nil
				a.diffBaseSnapID = ""
				a.diffTargetSnapID = ""
				a.diffActiveCalcKey = ""
				a.setDiffSummary(index.DiffSummary{})
				a.searchDirty = true
				a.searchVerHistKey = ""
			}
		})
	}()
}

func (a *App) saveThrottleAction() {
	repoID := a.settings.ActiveRepoID
	if a.manager == nil || repoID == "" {
		return
	}
	td := a.throttleDraft
	limits := kopia.ThrottleLimits{
		UploadBytesPerSecond:   td.uploadKBps * 1024,
		DownloadBytesPerSecond: td.downloadKBps * 1024,
		ReadsPerSecond:         td.readsPerSec,
		WritesPerSecond:        td.writesPerSec,
		ListsPerSecond:         td.listsPerSec,
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cli, err := a.manager.ClientFor(ctx, repoID)
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		if err := cli.SetThrottle(ctx, limits); err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.manager.RefreshRepo(ctx, repoID, true)
		a.toast(locales.ThrottleLimitsUpdated(), false)
	}()
}

func (a *App) saveMaintenanceAction() {
	repoID := a.settings.ActiveRepoID
	if a.manager == nil || repoID == "" {
		return
	}
	helper, ok := a.manager.CLIFor(repoID)
	if !ok {
		return
	}
	md := a.maintDraft
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		err := helper.SetMaintenance(
			ctx,
			strings.TrimSpace(md.owner),
			md.enableQuick,
			time.Duration(md.quickHours*float64(time.Hour)),
			md.enableFull,
			time.Duration(md.fullHours*float64(time.Hour)),
		)
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.manager.RefreshMaintenanceAndStats(ctx, repoID)
		a.toast(locales.SettingsSaved(), false)
	}()
}

func (a *App) runMaintenanceAction(full bool) {
	repoID := a.settings.ActiveRepoID
	if a.manager == nil || repoID == "" {
		return
	}
	helper, ok := a.manager.CLIFor(repoID)
	if !ok {
		return
	}
	a.maintDraft.runningAction = true
	bumpSig(a.repoDataRevSig)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		_, err := helper.RunMaintenance(ctx, full)
		a.uiUpdate(func() {
			a.maintDraft.runningAction = false
			bumpSig(a.repoDataRevSig)
		})
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.manager.RefreshMaintenanceAndStats(ctx, repoID)
		a.toast(locales.MaintenanceCompleted(), false)
	}()
}

func (a *App) saveOrTestNotificationAction(testOnly bool) {
	repoID := a.settings.ActiveRepoID
	if a.manager == nil || repoID == "" {
		return
	}
	nf := a.notifyForm
	sev := 0
	if fields := strings.Fields(nf.minSeverity); len(fields) > 0 {
		sev, _ = strconv.Atoi(fields[0])
	}
	cfgMap := map[string]any{}
	switch nf.method {
	case "webhook":
		cfgMap["endpoint"] = strings.TrimSpace(nf.webhookURL)
		cfgMap["method"] = nf.httpMethod
	case "email":
		port, _ := strconv.Atoi(strings.TrimSpace(nf.smtpPort))
		if port <= 0 {
			port = 587
		}
		cfgMap["smtpServer"] = strings.TrimSpace(nf.smtpServer)
		cfgMap["smtpPort"] = port
		cfgMap["smtpUsername"] = strings.TrimSpace(nf.smtpUser)
		cfgMap["smtpPassword"] = nf.smtpPassword
		cfgMap["from"] = strings.TrimSpace(nf.mailFrom)
		cfgMap["to"] = strings.TrimSpace(nf.mailTo)
	case "pushover":
		cfgMap["appToken"] = strings.TrimSpace(nf.pushToken)
		cfgMap["userKey"] = strings.TrimSpace(nf.pushUserKey)
	}
	profName := strings.TrimSpace(nf.name)
	if profName == "" {
		profName = "test-profile"
	}
	payload := kopia.NotificationProfile{
		ProfileName: profName,
		MinSeverity: sev,
		MethodConfig: kopia.NotificationMethodConfig{
			Type:   nf.method,
			Config: cfgMap,
		},
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cli, err := a.manager.ClientFor(ctx, repoID)
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		if testOnly {
			if err := cli.TestNotificationProfile(ctx, payload); err != nil {
				a.toast(err.Error(), true)
				return
			}
			a.toast(locales.TestNotificationSent(), false)
			return
		}
		if err := cli.SaveNotificationProfile(ctx, payload); err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.manager.RefreshRepo(ctx, repoID, true)
		a.uiUpdate(func() {
			a.notifyForm.smtpPassword = ""
			a.notifyForm.pushToken = ""
		})
		a.toast(locales.NotificationProfileSaved(), false)
	}()
}

func (a *App) deleteNotificationProfileAction(name string) {
	repoID := a.settings.ActiveRepoID
	if a.manager == nil || repoID == "" {
		return
	}
	go func() {
		if !a.confirmDestructive(locales.Delete()+" "+name+"?", locales.Delete()) {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cli, err := a.manager.ClientFor(ctx, repoID)
		if err != nil {
			a.toast(err.Error(), true)
			return
		}
		if err := cli.DeleteNotificationProfile(ctx, name); err != nil {
			a.toast(err.Error(), true)
			return
		}
		a.manager.RefreshRepo(ctx, repoID, true)
		a.toast(locales.NotificationProfileDeleted(), false)
	}()
}

// ============================================================================
// Application Settings View (Theme: System/Light/Dark, Language: System/中文/EN)
// ============================================================================

type languageChoice struct {
	Code  string
	Label string
}

var languageChoices = []languageChoice{
	{Code: config.LangSystem, Label: ""},
	{Code: config.LangEN, Label: "English"},
	{Code: config.LangZhHans, Label: "简体中文"},
	{Code: config.LangZhHant, Label: "繁體中文"},
	{Code: config.LangJA, Label: "日本語"},
	{Code: config.LangFR, Label: "Français"},
	{Code: config.LangDE, Label: "Deutsch"},
	{Code: config.LangES, Label: "Español"},
}

type cacheSizePreset struct {
	MB    int
	Label string
}

var cacheSizePresets = []cacheSizePreset{
	{MB: 128, Label: "128 MB"},
	{MB: 256, Label: "256 MB"},
	{MB: 512, Label: "512 MB"},
	{MB: 1024, Label: "1 GB"},
	{MB: 2048, Label: "2 GB"},
	{MB: 4096, Label: "4 GB"},
	{MB: 8192, Label: "8 GB"},
}

func nearestCachePresetIndex(mb int) int {
	if mb <= 0 {
		mb = config.DefaultCacheMaxMB
	}
	bestIdx := 3 // 1 GB default
	bestDiff := int(absInt64(int64(mb - cacheSizePresets[bestIdx].MB)))
	for i, p := range cacheSizePresets {
		d := int(absInt64(int64(mb - p.MB)))
		if d < bestDiff {
			bestDiff = d
			bestIdx = i
		}
	}
	return bestIdx
}

func (a *App) refreshSettingsCacheUsage(force bool) {
	if a.indexer == nil {
		return
	}
	if !force && !a.settingsCacheUsedAt.IsZero() && time.Since(a.settingsCacheUsedAt) < 2*time.Second {
		return
	}
	a.settingsCacheUsedBytes = a.indexer.DiskUsageBytes()
	a.settingsCacheUsedAt = time.Now()
}

func (a *App) syncSettingsDraft() {
	switch a.settings.Theme {
	case config.ThemeLight:
		a.settingsThemeSeg = 1
	case config.ThemeDark:
		a.settingsThemeSeg = 2
	default:
		a.settingsThemeSeg = 0
	}

	a.settingsLangSeg = 0
	for i, ch := range languageChoices {
		if ch.Code == a.settings.Language {
			a.settingsLangSeg = i
			break
		}
	}

	switch a.settings.UIScale {
	case config.ScaleSmall:
		a.settingsScaleSeg = 0
	case config.ScaleLarge:
		a.settingsScaleSeg = 2
	default:
		a.settingsScaleSeg = 1
	}

	a.settingsCacheMaxIdx = nearestCachePresetIndex(a.settings.CacheMaxMB)
	a.refreshSettingsCacheUsage(true)

	a.settingsKopiaBin = a.settings.KopiaBinary
	a.settingsRcloneBin = a.settings.RcloneBinary
	a.settingsCfgDir = a.settings.ConfigDir
	a.settingsLoaded = true
}

func (a *App) applyAppearanceImmediately() {
	modes := []string{config.ThemeSystem, config.ThemeLight, config.ThemeDark}
	if a.settingsThemeSeg >= 0 && a.settingsThemeSeg < len(modes) {
		a.settings.Theme = modes[a.settingsThemeSeg]
	}
	if a.themeModeSig != nil {
		a.themeModeSig.Set(a.settings.Theme)
	}
	if a.desktopRunning && a.window != nil {
		applyNativeThemeSource(a.settings.Theme)
	}
	_ = config.Save(a.userDataDir, a.settings)
}

func (a *App) applyAccentImmediately(accentKey string) {
	a.settings.AccentColor = accentKey
	a.settings.Normalize()
	if a.accentSig != nil {
		a.accentSig.Set(a.settings.AccentColor)
	}
	_ = config.Save(a.userDataDir, a.settings)
}

func (a *App) applyUIScaleImmediately() {
	scales := []string{config.ScaleSmall, config.ScaleMedium, config.ScaleLarge}
	if a.settingsScaleSeg >= 0 && a.settingsScaleSeg < len(scales) {
		a.settings.UIScale = scales[a.settingsScaleSeg]
	}
	if a.uiScaleSig != nil {
		a.uiScaleSig.Set(a.settings.UIScale)
	}
	_ = config.Save(a.userDataDir, a.settings)
}

// stepUIScale steps interface scale by delta (-1 smaller, +1 larger, 0 reset to Medium).
func (a *App) stepUIScale(delta int) {
	if !a.settingsLoaded {
		a.syncSettingsDraft()
	}
	if delta == 0 {
		a.settingsScaleSeg = 1
	} else {
		a.settingsScaleSeg = min(max(a.settingsScaleSeg+delta, 0), 2)
	}
	a.applyUIScaleImmediately()
	bumpSig(a.settingsRevSig)
}

func (a *App) applyLanguageImmediately() {
	if a.settingsLangSeg >= 0 && a.settingsLangSeg < len(languageChoices) {
		a.settings.Language = languageChoices[a.settingsLangSeg].Code
	}
	resolved := ResolveLanguage(a.settings.Language, a.preferredLangs)
	setCurrentLanguage(resolved)
	if a.langSig != nil {
		a.langSig.Set(resolved)
	}
	if a.desktopRunning && a.window != nil {
		applyNativeLocale(a.settings.Language)
		a.setupMenus()
		a.refreshTrayMenu()
	}
	_ = config.Save(a.userDataDir, a.settings)
}

func (a *App) renderSettingsView() {
	c := ui.Current()
	if !a.settingsLoaded {
		a.syncSettingsDraft()
	}
	a.refreshSettingsCacheUsage(false)
	p := paletteOf()

	themeSegSig := fieldSignal(&a.settingsThemeSeg, func(int) {
		a.applyAppearanceImmediately()
	})
	scaleSegSig := fieldSignal(&a.settingsScaleSeg, func(int) {
		a.applyUIScaleImmediately()
	})
	watchChange(a.settingsRevSig.Get, func(_, _ uint64) {
		if scaleSegSig.Peek() != a.settingsScaleSeg {
			scaleSegSig.Set(a.settingsScaleSeg)
		}
	})

	langCodes := make([]string, len(languageChoices))
	for i, ch := range languageChoices {
		langCodes[i] = ch.Code
	}
	langCodeSig := ui.NewSignal(a.settings.Language)
	watchChange(langCodeSig.Get, func(code, _ string) {
		for i, ch := range languageChoices {
			if ch.Code == code {
				a.settingsLangSeg = i
				break
			}
		}
		a.applyLanguageImmediately()
	})

	openAtLoginSig := ui.NewSignal(a.settings.OpenAtLogin)
	watchChange(openAtLoginSig.Get, func(v, _ bool) {
		a.settings.OpenAtLogin = v
		if a.desktopRunning && a.window != nil {
			if err := mygo.App.SetOpenAtLogin(a.settings.OpenAtLogin); err != nil {
				actual := mygo.App.OpenAtLogin()
				a.settings.OpenAtLogin = actual
				openAtLoginSig.Set(actual)
				c.AddToast(ui.Toast{
					Title:   err.Error(),
					Type:    "error",
					Timeout: 5 * time.Second,
				})
			}
		}
		_ = config.Save(a.userDataDir, a.settings)
	})

	showMenuBarSig := fieldSignal(&a.settings.ShowInMenuBar, func(bool) {
		a.syncTrayVisibility()
		_ = config.Save(a.userDataDir, a.settings)
	})
	closeToTraySig := fieldSignal(&a.settings.CloseToTray, func(bool) {
		_ = config.Save(a.userDataDir, a.settings)
	})
	notifySig := fieldSignal(&a.settings.Notify, func(v bool) {
		a.notifyAtom.Store(v)
		_ = config.Save(a.userDataDir, a.settings)
	})
	autoIndexSig := fieldSignal(&a.settings.AutoIndex, func(bool) {
		_ = config.Save(a.userDataDir, a.settings)
	})

	cacheLabels := make([]string, len(cacheSizePresets))
	for i, pr := range cacheSizePresets {
		cacheLabels[i] = pr.Label
	}
	presetIdx := min(max(a.settingsCacheMaxIdx, 0), len(cacheSizePresets)-1)
	cacheLabelSig := ui.NewSignal(cacheLabels[presetIdx])
	watchChange(cacheLabelSig.Get, func(lbl, _ string) {
		for i, candidate := range cacheLabels {
			if candidate == lbl {
				a.settingsCacheMaxIdx = i
				a.settings.CacheMaxMB = cacheSizePresets[i].MB
				break
			}
		}
		a.settings.Normalize()
		_ = config.Save(a.userDataDir, a.settings)
		bumpSig(a.settingsRevSig)
		if a.indexer != nil {
			a.indexer.SetMaxCacheMB(a.settings.CacheMaxMB)
			go func() {
				a.indexer.EnforceCacheBudget()
				a.uiUpdate(func() {
					a.refreshSettingsCacheUsage(true)
					bumpSig(a.settingsRevSig)
				})
			}()
		}
	})

	kopiaBinSig := fieldSignal(&a.settingsKopiaBin)
	rcloneBinSig := fieldSignal(&a.settingsRcloneBin)
	cfgDirSig := fieldSignal(&a.settingsCfgDir)

	ui.ScrollView().Key("settings-scroll").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20, 24)).Children(func() {
		ui.Column().Style(s.MaxWidth(680), s.Gap(16)).Children(func() {
			// Appearance, Accent Color, Language & UI Scale (applies immediately!)
			card(func() {
				ui.Text(locales.AppearanceLanguage()).Style(s.FontSize(14), s.FontWeight(600))
				ui.Form(func() {
					ui.Field(locales.Appearance(), func() {
						ui.Row().Children(func() {
							ui.Segmented(themeSegSig, locales.FollowSystem(), locales.Light(), locales.Dark()).Key("set-theme").
								Label(locales.Appearance())
						})
					})
					ui.Field(locales.AccentColor(), func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Wrap(true)).Children(func() {
							for _, opt := range accentOptions {
								optCopy := opt
								swatchCol := s.LightDark(optCopy.LightAccent, optCopy.DarkAccent)
								isSel := func() bool { return a.accentSig.Get() == optCopy.Key }
								ui.Row().Key("accent-"+optCopy.Key).
									Style(
										s.Width(24), s.Height(24), s.Radius(999),
										s.Background(swatchCol),
										s.BorderWidth(2),
										s.BorderColor(s.Transparent),
										s.When(isSel, s.BorderColor(p.text)),
										s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
									).
									Role(ui.RoleButton).
									Label(optCopy.Label()).
									Tooltip(optCopy.Label()).
									OnClick(func() {
										a.applyAccentImmediately(optCopy.Key)
									}).
									Children(func() {
										ui.Show(isSel, func() {
											ui.Icon(iconCheck).Style(s.FontSize(13), s.TextColor(s.Hex("#ffffff")))
										})
									})
							}
							ui.Text(func() string {
								return resolveAccentOption(a.accentSig.Get()).Label()
							}).Style(s.FontSize(12), s.TextColor(p.muted), s.Margin(0, 0, 0, 4))
						})
					})
					ui.Field(locales.DisplayLanguage(), func() {
						ui.Row().Children(func() {
							ui.SelectNamed(langCodeSig, langCodes, func(code string) string {
								for _, ch := range languageChoices {
									if ch.Code == code {
										if ch.Label == "" {
											return locales.FollowSystem()
										}
										return ch.Label
									}
								}
								return code
							}).Key("set-lang").Label(locales.DisplayLanguage()).Style(s.Width(210))
						})
					})
					ui.Field(locales.InterfaceFontSize(), func() {
						ui.Row().Children(func() {
							ui.Segmented(scaleSegSig, locales.Small(), locales.Medium(), locales.Large()).Key("set-scale").
								Label(locales.InterfaceFontSize())
						})
					})
				})
			})

			// Desktop Behavior
			card(func() {
				ui.Text(locales.DesktopBehavior()).Style(s.FontSize(14), s.FontWeight(600))
				ui.Checkbox(openAtLoginSig, locales.LaunchAtSystemLogin())
				trayLabel := locales.ShowIconInSystemTray()
				if runtime.GOOS == "darwin" {
					trayLabel = locales.ShowIconInMenuBar()
				}
				ui.Checkbox(showMenuBarSig, trayLabel)
				ui.Checkbox(closeToTraySig, locales.KeepRunningInBackgroundWhenWindowCloses())
				ui.Checkbox(notifySig, locales.ShowDesktopNotificationsForKopiaEvents())
				if runtime.GOOS == "darwin" {
					ui.Box().Style(s.Height(1), s.Background(p.border), s.NoShrink(true))
					ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
						ui.Text(locales.FullDiskAccess()).Style(s.FontSize(13), s.FontWeight(500))
						ui.Dynamic(func() {
							if a.fdaGrantedSig.Get() {
								statusPill(locales.FdaGranted(), s.Palette.Success, p.successSoft)
							} else {
								statusPill(locales.FdaNotGranted(), s.Palette.Warning, p.warningSoft)
							}
						})
						ui.Spacer()
						compactButton(locales.RecheckPermission()).OnClick(func() {
							granted := checkFullDiskAccess()
							a.fdaGrantedSig.Set(granted)
							if granted {
								a.toast(locales.FullDiskAccess()+": "+locales.FdaGranted(), false)
							}
						})
						compactPrimaryButton(locales.OpenSystemSettings()).OnClick(func() {
							openFullDiskAccessSettings()
						})
					})
				}
			})

			// Index & Cache
			card(func() {
				ui.Text(locales.IndexAndCache()).Style(s.FontSize(14), s.FontWeight(600))
				ui.Checkbox(autoIndexSig, locales.AutomaticallyUpdateSearchIndexAfterBackups())
				ui.Form(func() {
					ui.Field(locales.MaxCacheSize(), func() {
						ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(10)).Children(func() {
							ui.Select(cacheLabelSig, cacheLabels).Key("set-cache-max").
								Label(locales.MaxCacheSize()).
								Style(s.Width(140))
							ui.Text(func() string {
								a.settingsRevSig.Get()
								a.stateRev.Get()
								maxBytes := int64(a.settings.CacheMaxMB) << 20
								if maxBytes <= 0 {
									maxBytes = int64(config.DefaultCacheMaxMB) << 20
								}
								return locales.CacheUsageOfMax(formatBytes(a.settingsCacheUsedBytes), formatBytes(maxBytes))
							}).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(p.muted))
							ui.Spacer()
							compactButton(locales.ClearCache()).OnClick(func() {
								if a.indexer != nil {
									_ = a.indexer.ClearDiskCache()
								}
								a.clearDiskRepoStateCache()
								a.trimCachesForBackground()
								a.searchDirty = true
								a.refreshSettingsCacheUsage(true)
								bumpSig(a.settingsRevSig)
								bumpSig(a.searchDataRevSig)
								c.Toast(locales.CacheCleared())
							})
						})
					})
				})
			})

			// Kopia Engine Paths
			card(func() {
				ui.Text(locales.KopiaEngine()).Style(s.FontSize(14), s.FontWeight(600))
				ui.Form(func() {
					ui.Field(locales.KopiaBinaryPath(), func() {
						ui.Row().Style(s.Gap(8)).Children(func() {
							ui.TextInput(kopiaBinSig).Placeholder(config.ExampleKopiaBinaryPath()).Key("set-kopia-bin").Style(s.Grow(1))
							if a.desktopRunning {
								ui.Button(locales.BrowsePicker()).OnClick(func() {
									go a.pickFileIntoSig(kopiaBinSig)
								})
							}
						})
					}).Description(func() string {
						a.settingsRevSig.Get()
						det := a.detectedKopia
						if det == "" {
							det = locales.NotDetected()
						}
						return locales.AutoDetectBinaryHint(det)
					})

					ui.Field(locales.RcloneBinaryPath(), func() {
						ui.Row().Style(s.Gap(8)).Children(func() {
							ui.TextInput(rcloneBinSig).Placeholder(config.ExampleRcloneBinaryPath()).Key("set-rclone-bin").Style(s.Grow(1))
							if a.desktopRunning {
								ui.Button(locales.BrowsePicker()).OnClick(func() {
									go a.pickFileIntoSig(rcloneBinSig)
								})
							}
						})
					}).Description(func() string {
						a.settingsRevSig.Get()
						detRclone := a.detectedRclone
						if detRclone == "" {
							detRclone = locales.NotDetected()
						}
						return locales.AutoDetectBinaryHint(detRclone)
					})

					ui.Field(locales.KopiaConfigDirectory(), func() {
						ui.Row().Style(s.Gap(8)).Children(func() {
							ui.TextInput(cfgDirSig).Placeholder(config.DefaultKopiaConfigDir()).Key("set-cfg-dir").Style(s.Grow(1))
							if a.desktopRunning {
								ui.Button(locales.BrowsePicker()).OnClick(func() {
									go a.pickDirectoryIntoSig(cfgDirSig)
								})
							}
						})
					})
				})
				ui.Row().Style(s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
					ui.PrimaryButton(locales.SaveSettings()).OnClick(func() {
						rawKopia := config.ExpandPath(a.settingsKopiaBin)
						rawRclone := config.ExpandPath(a.settingsRcloneBin)
						rawCfgDir := config.ExpandPath(a.settingsCfgDir)

						resolvedKopia, err := config.ResolveKopiaBinary(rawKopia)
						if rawKopia != "" && err != nil {
							c.AddToast(ui.Toast{Title: err.Error(), Type: "error", Timeout: 5 * time.Second})
							return
						}
						resolvedRclone, errRclone := config.ResolveRcloneBinary(rawRclone)
						if rawRclone != "" && errRclone != nil {
							c.AddToast(ui.Toast{Title: errRclone.Error(), Type: "error", Timeout: 5 * time.Second})
							return
						}

						wasMissingKopia := a.detectedKopia == ""
						a.settings.KopiaBinary = rawKopia
						a.settings.RcloneBinary = rawRclone
						a.settings.ConfigDir = rawCfgDir
						a.settingsKopiaBin = rawKopia
						a.settingsRcloneBin = rawRclone
						a.settingsCfgDir = rawCfgDir
						kopiaBinSig.Set(rawKopia)
						rcloneBinSig.Set(rawRclone)
						cfgDirSig.Set(rawCfgDir)
						a.detectedKopia = resolvedKopia
						a.detectedRclone = resolvedRclone
						bumpSig(a.settingsRevSig)

						if a.manager != nil {
							if resolvedKopia != "" {
								a.manager.SetKopiaBinary(resolvedKopia)
							}
							a.manager.SetRcloneBinary(resolvedRclone)
						}
						a.settings.Repositories = config.DiscoverProfiles(a.settings.Repositories, a.settings.EffectiveConfigDir())
						if a.manager != nil {
							a.manager.SyncProfiles(a.settings.Repositories)
						}
						_ = config.Save(a.userDataDir, a.settings)
						if wasMissingKopia && resolvedKopia != "" && a.settings.ActiveRepoID != "" {
							a.activateRepo(a.settings.ActiveRepoID)
						}
						c.Toast(locales.SettingsSaved())
					})
				})
			})

			// AI / MCP & CLI Integration
			card(func() {
				initMCPMode := 0
				if a.mcpReadOnlySig.Peek() {
					initMCPMode = 1
				}
				mcpModeSegSig := ui.NewSignal(initMCPMode)
				watchChange(mcpModeSegSig.Get, func(v, _ int) {
					a.mcpReadOnlySig.Set(v == 1)
				})
				watchChange(a.mcpReadOnlySig.Get, func(ro, _ bool) {
					want := 0
					if ro {
						want = 1
					}
					if mcpModeSegSig.Peek() != want {
						mcpModeSegSig.Set(want)
					}
				})

				ui.Text(locales.AiMcpIntegration()).Style(s.FontSize(14), s.FontWeight(600))
				ui.Text(locales.McpIntegrationHint()).Style(s.FontSize(12), s.TextColor(p.muted))

				cliPath := resolveCLIExecutablePath()
				ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
					ui.Text(locales.CliExecutablePath()).Style(s.FontSize(12.5), s.TextColor(p.muted), s.NoShrink(true))
					ui.Text(cliPath).Tooltip(cliPath).Selectable().Style(s.Font("monospace"), s.FontSize(11.5), s.Grow(1), s.SingleLine(true))
					compactButton(locales.CopyCliPath()).Key("set-copy-cli-path").OnClick(func() {
						if a.desktopRunning {
							mygo.Clipboard.WriteText(cliPath)
						}
						a.toast(locales.CopiedToClipboard(), false)
					})
				})

				ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
					ui.Text(locales.McpAccessMode()).Style(s.FontSize(12.5), s.TextColor(p.muted), s.NoShrink(true))
					ui.Segmented(mcpModeSegSig, locales.McpFullAccess(), locales.McpReadOnlyMode()).Key("set-mcp-mode")
					ui.Spacer()
					compactPrimaryButton(locales.CopyMcpConfig()).Key("set-copy-mcp-cfg").OnClick(func() {
						cfgJSON := buildMCPConfigJSON(a.mcpReadOnlySig.Peek())
						if a.desktopRunning {
							mygo.Clipboard.WriteText(cfgJSON)
						}
						a.toast(locales.CopiedToClipboard(), false)
					})
				})

				ui.Box().Style(
					s.Padding(10, 12), s.Radius(7),
					s.Background(p.subtleBg), s.BorderWidth(1), s.BorderColor(p.borderSoft),
				).Children(func() {
					ui.Text(func() string {
						return buildMCPConfigJSON(a.mcpReadOnlySig.Get())
					}).Selectable().Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(p.text))
				})
			})

			// About & License
			card(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text(locales.AboutMygopia()).Style(s.FontSize(14), s.FontWeight(600))
					pillBadge("v"+AppVersion+" · MIT", false)
					ui.Spacer()
					ui.Link("GitHub ↗", "https://github.com/EvensonCalder/mygopia").Style(s.FontSize(12.5))
					ui.Text("·").Style(s.FontSize(12.5), s.TextColor(p.muted))
					ui.Link("Changelog ↗", "https://github.com/EvensonCalder/mygopia/blob/main/CHANGELOG.md").Style(s.FontSize(12.5))
				})
				if a.userDataDir != "" {
					kvRow(locales.DataDirectory(), filepath.Clean(a.userDataDir))
				}
			})
		})
	})
}
