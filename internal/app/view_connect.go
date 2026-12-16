// @scope.file app.view_connect
// @hash sha256:92da1e76047edf0d
// @implements spec.desktop_ui sha256:3041bbdcf0b5a494
// @ref default github.com/egoist/mygo/ui@1.0.0-beta.13
// @ref default config.store sha256:add1bd0d0a6c1212
// @ref default kopia.client sha256:c1253141ff6ec455
// @ref default kopia.manager sha256:c66ee1f41b67a67c
// @ref default kopia.types sha256:06dd81559d688041
// @ref default app.core sha256:aa7838312eea0d1a
// @ref default app.icons sha256:639721f195807998
// @ref default app.signals sha256:97e939efffd20a9f
// @ref default app.theme sha256:4dcb782a392be18d
// Repository connection and initialization wizard supporting 11 storage backends and profile management.

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mygopia/internal/config"
	"mygopia/internal/kopia"
	"mygopia/locales"
)

type connectFormState struct {
	modeSeg              int // 0 Connect Existing, 1 Create New
	repoName             string
	provider             string
	password             string
	passwordRepeat       string
	description          string
	readOnly             bool
	showAdvanced         bool
	connecting           bool
	errMsg               string
	pendingCreatedRepoID string
	editingRepoID        string

	// Local filesystem
	fsPath string

	// S3 / S3-compatible
	s3Bucket         string
	s3Endpoint       string
	s3Region         string
	s3AccessKey      string
	s3SecretKey      string
	s3SessionToken   string
	s3Prefix         string
	s3DoNotUseTLS    bool
	s3DoNotVerifyTLS bool

	// B2
	b2Bucket string
	b2KeyID  string
	b2Key    string
	b2Prefix string

	// SFTP
	sftpHost        string
	sftpPort        string
	sftpUsername    string
	sftpPassword    string
	sftpKeyfile     string
	sftpKnownHosts  string
	sftpPath        string
	sftpExternalSSH bool
	sftpSSHCommand  string
	sftpSSHArgs     string

	// WebDAV
	webdavURL  string
	webdavUser string
	webdavPass string

	// Rclone
	rcloneRemotePath string
	rcloneExe        string
	rcloneArgs       string

	// GCS
	gcsBucket          string
	gcsPrefix          string
	gcsCredentialsFile string

	// Azure
	azContainer string
	azAccount   string
	azKey       string
	azSASToken  string
	azDomain    string
	azPrefix    string

	// Kopia Server & Token
	serverURL         string
	serverFingerprint string
	token             string

	// Create-mode format options
	encryption string
	hash       string
	splitter   string
	ecc        string
	eccPercent float64
}

var providerKeys = []string{
	"filesystem",
	"s3",
	"b2",
	"sftp",
	"webdav",
	"rclone",
	"gcs",
	"azureBlob",
	"kopia-server",
	"token",
}

func providerLabel(key string) string {
	switch key {
	case "filesystem":
		return locales.LocalFolderNAS()
	case "s3":
		return locales.S3S3Compatible()
	case "b2":
		return locales.BackblazeB2()
	case "sftp":
		return locales.SftpSSH()
	case "webdav":
		return locales.Webdav()
	case "rclone":
		return locales.RcloneRemote()
	case "gcs":
		return locales.GoogleCloudStorage()
	case "azureBlob":
		return locales.AzureBlobStorage()
	case "kopia-server":
		return locales.KopiaServer()
	case "token":
		return locales.RepositoryToken()
	default:
		return key
	}
}

func (a *App) initConnectForm() {
	var defKnownHosts string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		kh := filepath.Join(home, ".ssh", "known_hosts")
		if st, err := os.Stat(kh); err == nil && !st.IsDir() {
			defKnownHosts = kh
		}
	}
	a.connectForm = connectFormState{
		provider:       "filesystem",
		sftpPort:       "22",
		sftpKnownHosts: defKnownHosts,
		sftpSSHCommand: "ssh",
		rcloneExe:      strings.TrimSpace(a.settings.RcloneBinary),
	}
}

func (a *App) openConnectWizard(asNewRepoProfile bool) {
	a.initConnectForm()
	a.connectAsNewRepo = asNewRepoProfile
	if asNewRepoProfile {
		a.connectForm.repoName = fmt.Sprintf("Vault %d", len(a.settings.Repositories)+1)
	} else {
		prof, _ := a.activeRepoState()
		a.connectForm.repoName = prof.Name
	}
	a.connectModalOpen = true
	a.connectModalOpenSig.Set(true)
	bumpSig(a.connectRevSig)
}

func (a *App) openEditRepoWizard(prof config.RepoProfile) {
	if prof.ID == "" {
		a.openConnectWizard(true)
		return
	}
	a.initConnectForm()
	a.connectAsNewRepo = false
	a.connectForm.editingRepoID = prof.ID
	a.connectForm.repoName = prof.Name
	populateConnectFormFromConfig(&a.connectForm, prof.ConfigFile)
	a.connectModalOpen = true
	a.connectModalOpenSig.Set(true)
	bumpSig(a.connectRevSig)
}

func populateConnectFormFromConfig(f *connectFormState, configFile string) {
	if f == nil || strings.TrimSpace(configFile) == "" {
		return
	}
	data, err := os.ReadFile(configFile)
	if err != nil {
		return
	}
	var raw struct {
		Storage *struct {
			Type   string         `json:"type"`
			Config map[string]any `json:"config"`
		} `json:"storage"`
		APIServer *struct {
			URL                   string `json:"url"`
			ServerCertFingerprint string `json:"serverCertFingerprint"`
		} `json:"apiServer"`
		Description string `json:"description"`
		ReadOnly    bool   `json:"readonly"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return
	}
	f.description = raw.Description
	f.readOnly = raw.ReadOnly

	strVal := func(m map[string]any, key string) string {
		if m == nil {
			return ""
		}
		if v, ok := m[key].(string); ok {
			return v
		}
		return ""
	}
	boolVal := func(m map[string]any, key string) bool {
		if m == nil {
			return false
		}
		if v, ok := m[key].(bool); ok {
			return v
		}
		return false
	}

	if raw.APIServer != nil && strings.TrimSpace(raw.APIServer.URL) != "" {
		f.provider = "kopia-server"
		f.serverURL = raw.APIServer.URL
		f.serverFingerprint = raw.APIServer.ServerCertFingerprint
		return
	}
	if raw.Storage == nil {
		return
	}
	cfg := raw.Storage.Config
	switch raw.Storage.Type {
	case "filesystem":
		f.provider = "filesystem"
		f.fsPath = strVal(cfg, "path")
	case "s3":
		f.provider = "s3"
		f.s3Bucket = strVal(cfg, "bucket")
		f.s3Endpoint = strVal(cfg, "endpoint")
		f.s3Region = strVal(cfg, "region")
		f.s3AccessKey = strVal(cfg, "accessKeyID")
		f.s3SecretKey = strVal(cfg, "secretAccessKey")
		f.s3SessionToken = strVal(cfg, "sessionToken")
		f.s3Prefix = strVal(cfg, "prefix")
		f.s3DoNotUseTLS = boolVal(cfg, "doNotUseTLS")
		f.s3DoNotVerifyTLS = boolVal(cfg, "doNotVerifyTLS")
	case "b2":
		f.provider = "b2"
		f.b2Bucket = strVal(cfg, "bucket")
		f.b2KeyID = strVal(cfg, "keyID")
		f.b2Key = strVal(cfg, "key")
		f.b2Prefix = strVal(cfg, "prefix")
	case "sftp":
		f.provider = "sftp"
		f.sftpHost = strVal(cfg, "host")
		if pNum, ok := cfg["port"].(float64); ok && pNum > 0 {
			f.sftpPort = strconv.Itoa(int(pNum))
		}
		f.sftpUsername = strVal(cfg, "username")
		f.sftpPassword = strVal(cfg, "password")
		f.sftpKeyfile = strVal(cfg, "keyfile")
		f.sftpKnownHosts = strVal(cfg, "knownHostsFile")
		f.sftpPath = strVal(cfg, "path")
		f.sftpExternalSSH = boolVal(cfg, "externalSSH")
		if cmd := strVal(cfg, "sshCommand"); cmd != "" {
			f.sftpSSHCommand = cmd
		}
		if argsRaw, ok := cfg["sshArguments"].([]any); ok && len(argsRaw) > 0 {
			parts := make([]string, 0, len(argsRaw))
			for _, a := range argsRaw {
				if s, ok := a.(string); ok {
					parts = append(parts, s)
				}
			}
			f.sftpSSHArgs = strings.Join(parts, " ")
		}
	case "webdav":
		f.provider = "webdav"
		f.webdavURL = strVal(cfg, "url")
		f.webdavUser = strVal(cfg, "username")
		f.webdavPass = strVal(cfg, "password")
	case "rclone":
		f.provider = "rclone"
		f.rcloneRemotePath = strVal(cfg, "remotePath")
		if exe := strVal(cfg, "rcloneExe"); exe != "" {
			f.rcloneExe = exe
		}
		if argsRaw, ok := cfg["rcloneArgs"].([]any); ok && len(argsRaw) > 0 {
			parts := make([]string, 0, len(argsRaw))
			for _, a := range argsRaw {
				if s, ok := a.(string); ok {
					parts = append(parts, s)
				}
			}
			f.rcloneArgs = strings.Join(parts, " ")
		}
	case "gcs":
		f.provider = "gcs"
		f.gcsBucket = strVal(cfg, "bucket")
		f.gcsPrefix = strVal(cfg, "prefix")
		f.gcsCredentialsFile = strVal(cfg, "credentialsFile")
	case "azureBlob":
		f.provider = "azureBlob"
		f.azContainer = strVal(cfg, "container")
		f.azAccount = strVal(cfg, "storageAccount")
		f.azKey = strVal(cfg, "storageKey")
		f.azSASToken = strVal(cfg, "sasToken")
		f.azDomain = strVal(cfg, "storageDomain")
		f.azPrefix = strVal(cfg, "prefix")
	}
}

func (a *App) saveEditedRepoNameOnly() {
	id := strings.TrimSpace(a.connectForm.editingRepoID)
	name := strings.TrimSpace(a.connectForm.repoName)
	if id == "" || name == "" {
		return
	}
	for i := range a.settings.Repositories {
		if a.settings.Repositories[i].ID == id {
			a.settings.Repositories[i].Name = name
			break
		}
	}
	a.persistSettings()
	if a.manager != nil {
		a.manager.SyncProfiles(a.settings.Repositories)
	}
	a.connectForm.clearSecrets()
	a.connectForm.editingRepoID = ""
	a.connectModalOpen = false
	a.connectModalOpenSig.Set(false)
	a.bumpState()
	a.toast(locales.SettingsSaved(), false)
}

func formatRepoConnectError(st kopia.RepoSnapshotState) string {
	raw := strings.TrimSpace(st.LastError)
	if raw != "" {
		lower := strings.ToLower(raw)
		if strings.Contains(raw, "127.0.0.1:") &&
			(strings.Contains(lower, "context deadline exceeded") || strings.Contains(lower, "client.timeout")) {
			return locales.RepositoryConnectionTimedOut()
		}
		return raw
	}
	for i := len(st.Tasks) - 1; i >= 0; i-- {
		if msg := strings.TrimSpace(st.Tasks[i].ErrorMessage); msg != "" {
			return msg
		}
	}
	return locales.RepositoryConnectionTimedOut()
}

func (a *App) renderRepoConnecting() {
	p := paletteOf()

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(28), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Dynamic(func() {
			a.stateRev.Get()
			prof, st := a.activeRepoState()
			activelyConnecting := a.isRepoActivelyConnecting(prof, st)
			subline := strings.TrimSpace(prof.StorageHint)
			if subline == "" {
				subline = prof.ConfigFile
			}

			card(func() {
				ui.Row().Style(style.Align(style.Center), style.Gap(12)).Children(func() {
					if activelyConnecting {
						spinLoop := ui.Loop(900*time.Millisecond, ui.Linear)
						ui.Icon(iconRefresh).Key("repo-connecting-spin").Style(
							style.FontSize(20),
							style.TextColor(style.Palette.Accent),
							style.Dynamic(func() style.Attr {
								return style.Rotate(spinLoop.Get() * 360)
							}),
						)
					} else {
						ui.Icon(iconRepo).Style(style.FontSize(20), style.TextColor(style.Palette.Warning))
					}
					ui.Column().Style(style.Grow(1), style.Gap(3)).Children(func() {
						title := locales.ConnectingToRepository()
						if !activelyConnecting {
							title = prof.Name
						}
						ui.Text(title).Style(style.FontSize(15.5), style.FontWeight(600))
						ui.Text(subline).Style(style.FontSize(12), style.TextColor(p.muted), style.SingleLine(true))
					})
				})

				if activelyConnecting {
					ui.Text(locales.EstablishingStorageConnectionHint()).Style(style.FontSize(12.5), style.TextColor(p.muted))
					ui.Row().Style(style.Justify(style.End), style.Padding(4, 0, 0, 0)).Children(func() {
						compactButton(locales.EditRepositoryConfig()).OnClick(func() {
							a.openEditRepoWizard(prof)
						})
					})
					return
				}

				errMsg := formatRepoConnectError(st)
				if errMsg != "" {
					ui.Row().Style(style.Padding(10, 14), style.Radius(8), style.Background(p.dangerSoft), style.BorderWidth(1), style.BorderColor(style.Palette.Danger)).Children(func() {
						ui.Text(errMsg).Style(style.TextColor(style.Palette.Danger), style.FontSize(12.5))
					})
				}

				ui.Row().Style(style.Gap(8), style.Justify(style.End), style.Padding(4, 0, 0, 0)).Children(func() {
					ui.Button(locales.EditRepositoryConfig()).OnClick(func() {
						a.openEditRepoWizard(prof)
					})
					ui.PrimaryButton(locales.RetryConnection()).OnClick(func() {
						repoID := prof.ID
						a.repoActivating = true
						a.bumpState()
						go func() {
							if a.manager != nil {
								a.manager.StopRepo(repoID)
							}
							a.uiUpdate(func() {
								if a.settings.ActiveRepoID == repoID {
									a.activateRepo(repoID)
								}
							})
						}()
					})
				})
			}).Style(style.Width(520), style.Gap(14))
		})
	})
}

func (a *App) renderRepoOnboarding() {
	p := paletteOf()
	prof, st := a.activeRepoState()
	a.connectAsNewRepo = false

	ui.ScrollView().Key("onboarding-scroll").Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(28)).Children(func() {
		ui.Column().Style(style.MaxWidth(640), style.Margin(0, 0), style.Gap(16)).Children(func() {
			ui.Dynamic(func() {
				a.stateRev.Get()
				curProf, curSt := a.activeRepoState()
				if curSt.LastError != "" && a.forceOnboardingRepoID != curProf.ID {
					errMsg := formatRepoConnectError(curSt)
					ui.Row().Style(style.Padding(10, 14), style.Radius(8), style.Background(p.dangerSoft), style.BorderWidth(1), style.BorderColor(style.Palette.Danger)).Children(func() {
						ui.Text(errMsg).Style(style.TextColor(style.Palette.Danger), style.FontSize(12.5))
					})
				}
			})
			card(func() {
				ui.Row().Style(style.Align(style.Center), style.Gap(10)).Children(func() {
					ui.Icon(iconRepo).Style(style.FontSize(20), style.TextColor(p.accent))
					ui.Column().Style(style.Grow(1), style.Gap(2)).Children(func() {
						ui.Text(locales.ConnectOrCreate()).Style(style.FontSize(16), style.FontWeight(600))
						ui.Text(prof.ConfigFile).Style(style.FontSize(11.5), style.TextColor(p.muted), style.SingleLine(true))
					})
				})
				ui.Box().Style(style.Height(1), style.Background(p.border))
				modeSegSig := a.renderConnectFormFields(st.Algorithms)
				ui.Box().Style(style.Height(1), style.Background(p.border))
				a.renderConnectFormActions(false, modeSegSig)
			})
		})
	})
}

func (a *App) renderConnectModal() {
	p := paletteOf()
	watchChange(a.connectModalOpenSig.Get, func(open, _ bool) {
		a.connectModalOpen = open
		if !open && a.connectForm.pendingCreatedRepoID != "" {
			a.removeRepoProfileFromList(a.connectForm.pendingCreatedRepoID)
			a.connectForm.pendingCreatedRepoID = ""
		}
	})
	ui.Dialog(a.connectModalOpenSig, func(panel ui.Element) {
		_, st := a.activeRepoState()
		panel.Style(style.Width(560), style.MaxHeight(640), style.Gap(14))
		title := locales.ConnectOrCreate()
		if a.connectForm.editingRepoID != "" {
			title = strings.TrimRight(locales.EditRepositoryConfig(), "….")
		}
		ui.Text(title).Style(style.FontSize(16), style.FontWeight(600))
		var modeSegSig *ui.Signal[int]
		ui.ScrollView().Key("connect-modal-scroll").Style(style.Grow(1), style.Padding(2, 6, 4, 2)).Children(func() {
			modeSegSig = a.renderConnectFormFields(st.Algorithms)
		})
		ui.Box().Style(style.Height(1), style.Background(p.border), style.NoShrink(true))
		a.renderConnectFormActions(true, modeSegSig)
	})
}

func (a *App) renderConnectFormFields(algos *kopia.SupportedAlgorithmsResponse) *ui.Signal[int] {
	p := paletteOf()
	f := &a.connectForm

	modeSegSig := fieldSignal(&f.modeSeg)
	providerSig := fieldSignal(&f.provider)
	showAdvSig := fieldSignal(&f.showAdvanced)

	watchChange(modeSegSig.Get, func(mode, _ int) {
		if mode == 1 {
			cur := providerSig.Peek()
			if cur == "token" || cur == "kopia-server" {
				f.provider = "filesystem"
				providerSig.Set("filesystem")
			}
		}
	})

	isEdit := f.editingRepoID != ""
	ui.Column().Style(style.Gap(16)).Children(func() {
		if !isEdit {
			ui.Row().Children(func() {
				ui.Segmented(modeSegSig, locales.ConnectExisting(), locales.CreateNew()).Label(locales.ConnectOrCreate())
			})
		}

		ui.Show(func() bool {
			a.connectRevSig.Get()
			return f.errMsg != ""
		}, func() {
			ui.Row().Style(style.Padding(8, 12), style.Radius(7), style.Background(p.dangerSoft), style.BorderWidth(1), style.BorderColor(style.Palette.Danger)).Children(func() {
				ui.Text(func() string {
					a.connectRevSig.Get()
					return f.errMsg
				}).Style(style.TextColor(style.Palette.Danger), style.FontSize(12))
			})
		})

		ui.Form(func() {
			if a.connectAsNewRepo || isEdit {
				ui.Field(locales.RepositoryName(), func() {
					ui.TextInput(fieldSignal(&f.repoName)).Placeholder("Work Backups").Key("conn-reponame")
				})
			}

			ui.Field(locales.StorageProvider(), func() {
				availKeys := func() []string {
					if modeSegSig.Get() == 1 {
						return providerKeys[:8]
					}
					return providerKeys
				}
				ui.SelectNamed(providerSig, availKeys, providerLabel).Key("conn-provider")
			})

			ui.DynamicOn(providerSig.Get, func(prov string) {
				switch prov {
				case "filesystem":
					ui.Field(locales.RepositoryDirectory(), func() {
						ui.Row().Style(style.Gap(8)).Children(func() {
							fsPathSig := fieldSignal(&f.fsPath)
							ui.TextInput(fsPathSig).Placeholder("/Volumes/BackupDrive/kopia-repo").Key("fs-path").Style(style.Grow(1))
							if a.desktopRunning {
								ui.Button(locales.BrowsePicker()).OnClick(func() {
									go a.pickDirectoryIntoSig(fsPathSig)
								})
							}
						})
					})

				case "s3":
					ui.Field(locales.BucketName(), func() {
						ui.TextInput(fieldSignal(&f.s3Bucket)).Placeholder("my-kopia-backups").Key("s3-bucket")
					})
					ui.Field(locales.Endpoint(), func() {
						ui.TextInput(fieldSignal(&f.s3Endpoint)).Placeholder("s3.amazonaws.com / <account>.r2.cloudflarestorage.com").Key("s3-endpoint")
					})
					ui.Field(locales.Region(), func() {
						ui.TextInput(fieldSignal(&f.s3Region)).Placeholder("us-east-1 / auto").Key("s3-region")
					})
					ui.Field(locales.AccessKeyID(), func() {
						ui.TextInput(fieldSignal(&f.s3AccessKey)).Key("s3-ak")
					})
					ui.Field(locales.SecretAccessKey(), func() {
						ui.TextInput(fieldSignal(&f.s3SecretKey)).Password(true).Key("s3-sk")
					})
					ui.Field(locales.SessionToken(), func() {
						ui.TextInput(fieldSignal(&f.s3SessionToken)).Password(true).Placeholder(locales.Optional()).Key("s3-stok")
					})
					ui.Field(locales.ObjectPrefix(), func() {
						ui.TextInput(fieldSignal(&f.s3Prefix)).Placeholder(locales.Optional()).Key("s3-prefix")
					})
					ui.Field("", func() {
						ui.Column().Style(style.Gap(6)).Children(func() {
							ui.Checkbox(fieldSignal(&f.s3DoNotUseTLS), locales.UseHTTPDisableTLS())
							ui.Checkbox(fieldSignal(&f.s3DoNotVerifyTLS), locales.SkipTLSCertificateVerification())
						})
					})

				case "b2":
					ui.Field(locales.BucketName(), func() {
						ui.TextInput(fieldSignal(&f.b2Bucket)).Key("b2-bucket")
					})
					ui.Field(locales.KeyID(), func() {
						ui.TextInput(fieldSignal(&f.b2KeyID)).Key("b2-keyid")
					})
					ui.Field(locales.ApplicationKey(), func() {
						ui.TextInput(fieldSignal(&f.b2Key)).Password(true).Key("b2-key")
					})
					ui.Field(locales.ObjectPrefix(), func() {
						ui.TextInput(fieldSignal(&f.b2Prefix)).Placeholder(locales.Optional()).Key("b2-prefix")
					})

				case "sftp":
					sftpExtSig := fieldSignal(&f.sftpExternalSSH)
					ui.Field(locales.Host(), func() {
						ui.Row().Style(style.Gap(8)).Children(func() {
							ui.TextInput(fieldSignal(&f.sftpHost)).Placeholder("nas.local").Key("sftp-host").Style(style.Grow(1))
							ui.TextInput(fieldSignal(&f.sftpPort)).Placeholder("22").Key("sftp-port").Style(style.Width(80))
						})
					})
					ui.Field(locales.Username(), func() {
						ui.TextInput(fieldSignal(&f.sftpUsername)).Key("sftp-user")
					})
					ui.Field(locales.RemotePath(), func() {
						ui.TextInput(fieldSignal(&f.sftpPath)).Placeholder("/mnt/backups/kopia").Key("sftp-path")
					})
					ui.Field("", func() {
						ui.Checkbox(sftpExtSig, locales.UseExternalSSHCommandAgentSSHConfig())
					})
					ui.Show(sftpExtSig, func() {
						ui.Field(locales.SshCommand(), func() {
							ui.TextInput(fieldSignal(&f.sftpSSHCommand)).Placeholder("ssh").Key("sftp-ext-cmd")
						})
						ui.Field(locales.SshArguments(), func() {
							ui.TextInput(fieldSignal(&f.sftpSSHArgs)).Placeholder(locales.Optional()).Key("sftp-ext-args")
						})
					}, func() {
						ui.Field(locales.Password(), func() {
							ui.TextInput(fieldSignal(&f.sftpPassword)).Password(true).Placeholder(locales.Optional()).Key("sftp-pass")
						})
						ui.Field(locales.SshKeyFile(), func() {
							ui.Row().Style(style.Gap(8)).Children(func() {
								keySig := fieldSignal(&f.sftpKeyfile)
								ui.TextInput(keySig).Placeholder("~/.ssh/id_ed25519").Key("sftp-key").Style(style.Grow(1))
								if a.desktopRunning {
									ui.Button(locales.BrowsePicker()).OnClick(func() {
										go a.pickFileIntoSig(keySig)
									})
								}
							})
						})
						ui.Field(locales.KnownHostsFile(), func() {
							ui.Row().Style(style.Gap(8)).Children(func() {
								khSig := fieldSignal(&f.sftpKnownHosts)
								ui.TextInput(khSig).Placeholder("~/.ssh/known_hosts").Key("sftp-kh").Style(style.Grow(1))
								if a.desktopRunning {
									ui.Button(locales.BrowsePicker()).OnClick(func() {
										go a.pickFileIntoSig(khSig)
									})
								}
							})
						})
					})

				case "webdav":
					ui.Field(locales.ServerURL(), func() {
						ui.TextInput(fieldSignal(&f.webdavURL)).Placeholder("https://dav.example.com/kopia").Key("dav-url")
					})
					ui.Field(locales.Username(), func() {
						ui.TextInput(fieldSignal(&f.webdavUser)).Key("dav-user")
					})
					ui.Field(locales.Password(), func() {
						ui.TextInput(fieldSignal(&f.webdavPass)).Password(true).Key("dav-pass")
					})

				case "rclone":
					ui.Field(locales.RcloneRemotePathRemotePath(), func() {
						ui.TextInput(fieldSignal(&f.rcloneRemotePath)).Placeholder("gdrive:kopia-backup").Key("rclone-path")
					})
					detRclone := a.detectedRclone
					if detRclone == "" {
						detRclone = locales.NotDetected()
					}
					rclonePlaceholder := config.ExampleRcloneBinaryPath()
					if a.detectedRclone != "" {
						rclonePlaceholder = a.detectedRclone
					}
					ui.Field(locales.RcloneBinaryPath(), func() {
						ui.Row().Style(style.Gap(8)).Children(func() {
							exeSig := fieldSignal(&f.rcloneExe)
							ui.TextInput(exeSig).Placeholder(rclonePlaceholder).Key("rclone-exe").Style(style.Grow(1))
							if a.desktopRunning {
								ui.Button(locales.BrowsePicker()).OnClick(func() {
									go a.pickFileIntoSig(exeSig)
								})
							}
						})
					}).Description(locales.AutoDetectBinaryHint(detRclone))
					ui.Field(locales.RcloneArguments(), func() {
						ui.TextInput(fieldSignal(&f.rcloneArgs)).Placeholder("--config ~/.config/rclone/rclone.conf").Key("rclone-args")
					})

				case "gcs":
					ui.Field(locales.BucketName(), func() {
						ui.TextInput(fieldSignal(&f.gcsBucket)).Key("gcs-bucket")
					})
					ui.Field(locales.ObjectPrefix(), func() {
						ui.TextInput(fieldSignal(&f.gcsPrefix)).Placeholder(locales.Optional()).Key("gcs-prefix")
					})
					ui.Field(locales.ServiceAccountJSONFile(), func() {
						ui.Row().Style(style.Gap(8)).Children(func() {
							saSig := fieldSignal(&f.gcsCredentialsFile)
							ui.TextInput(saSig).Placeholder(locales.Optional()).Key("gcs-sa").Style(style.Grow(1))
							if a.desktopRunning {
								ui.Button(locales.BrowsePicker()).OnClick(func() {
									go a.pickFileIntoSig(saSig)
								})
							}
						})
					})

				case "azureBlob":
					ui.Field(locales.ContainerName(), func() {
						ui.TextInput(fieldSignal(&f.azContainer)).Key("az-container")
					})
					ui.Field(locales.StorageAccount(), func() {
						ui.TextInput(fieldSignal(&f.azAccount)).Key("az-acct")
					})
					ui.Field(locales.StorageAccessKey(), func() {
						ui.TextInput(fieldSignal(&f.azKey)).Password(true).Placeholder(locales.Optional()).Key("az-key")
					})
					ui.Field(locales.SasToken(), func() {
						ui.TextInput(fieldSignal(&f.azSASToken)).Password(true).Placeholder(locales.Optional()).Key("az-sas")
					})
					ui.Field(locales.StorageDomain(), func() {
						ui.TextInput(fieldSignal(&f.azDomain)).Placeholder("blob.core.windows.net").Key("az-domain")
					})
					ui.Field(locales.ObjectPrefix(), func() {
						ui.TextInput(fieldSignal(&f.azPrefix)).Placeholder(locales.Optional()).Key("az-prefix")
					})

				case "kopia-server":
					ui.Field(locales.ServerURL(), func() {
						ui.TextInput(fieldSignal(&f.serverURL)).Placeholder("https://kopia.example.com:51515").Key("ks-url")
					})
					ui.Field(locales.TlsCertFingerprintSHA256(), func() {
						ui.TextInput(fieldSignal(&f.serverFingerprint)).Placeholder("64-hex SHA256").Key("ks-fp")
					})

				case "token":
					ui.Field(locales.PasteKopiaToken(), func() {
						ui.TextInput(fieldSignal(&f.token)).Password(true).Placeholder("eyJ...").Key("ks-token")
					})
				}
			})

			ui.Show(func() bool { return providerSig.Get() != "token" }, func() {
				ui.Field(locales.RepositoryPassword(), func() {
					ui.TextInput(fieldSignal(&f.password)).Password(true).Key("repo-pass")
				})
				ui.Show(func() bool { return modeSegSig.Get() == 1 }, func() {
					ui.Field(locales.ConfirmPassword(), func() {
						ui.TextInput(fieldSignal(&f.passwordRepeat)).Password(true).Key("repo-pass2")
					})
				})
			})

			ui.Field(locales.ClientDescription(), func() {
				ui.TextInput(fieldSignal(&f.description)).Placeholder("My Mac").Key("repo-desc")
			})

			ui.Show(func() bool { return modeSegSig.Get() == 0 }, func() {
				ui.Field("", func() {
					ui.Checkbox(fieldSignal(&f.readOnly), locales.ReadOnlyConnection())
				})
			})
		})

		// Advanced repository format options in Create mode
		ui.Show(func() bool { return modeSegSig.Get() == 1 }, func() {
			ui.Column().Style(style.Gap(10)).Children(func() {
				ui.Checkbox(showAdvSig, locales.AdvancedFormatOptions())
				ui.Show(showAdvSig, func() {
					encChoices := algorithmNames(algosField(algos, "enc"), "AES256-GCM-HMAC-SHA256", "CHACHA20-POLY1305-HMAC-SHA256")
					hashChoices := algorithmNames(algosField(algos, "hash"), "BLAKE2B-256-128", "BLAKE3-256-128", "HMAC-SHA256-128")
					splitChoices := algorithmNames(algosField(algos, "split"), "DYNAMIC-4M-BUZHASH", "FIXED-4M")
					eccDisabledLabel := locales.DisabledDefault()
					eccKeys := append([]string{""}, algorithmNames(algosField(algos, "ecc"), "REED-SOLOMON-CRC32")...)

					if f.encryption == "" && len(encChoices) > 0 {
						if algos != nil && algos.DefaultEncryption != "" {
							f.encryption = algos.DefaultEncryption
						} else {
							f.encryption = encChoices[0]
						}
					}
					if f.hash == "" && len(hashChoices) > 0 {
						if algos != nil && algos.DefaultHash != "" {
							f.hash = algos.DefaultHash
						} else {
							f.hash = hashChoices[0]
						}
					}
					if f.splitter == "" && len(splitChoices) > 0 {
						if algos != nil && algos.DefaultSplitter != "" {
							f.splitter = algos.DefaultSplitter
						} else {
							f.splitter = splitChoices[0]
						}
					}

					eccSig := fieldSignal(&f.ecc)
					ui.Column().Style(style.Padding(14), style.Radius(8), style.Background(p.subtleBg), style.BorderWidth(1), style.BorderColor(p.borderSoft)).Children(func() {
						ui.Form(func() {
							ui.Field(locales.EncryptionAlgorithm(), func() {
								ui.Select(fieldSignal(&f.encryption), encChoices).Key("adv-enc")
							})
							ui.Field(locales.HashAlgorithm(), func() {
								ui.Select(fieldSignal(&f.hash), hashChoices).Key("adv-hash")
							})
							ui.Field(locales.ContentSplitter(), func() {
								ui.Select(fieldSignal(&f.splitter), splitChoices).Key("adv-split")
							})
							ui.Field(locales.ReedSolomonECC(), func() {
								ui.SelectNamed(eccSig, eccKeys, func(v string) string {
									if v == "" {
										return eccDisabledLabel
									}
									return v
								}).Key("adv-ecc")
							})
							ui.Show(func() bool { return eccSig.Get() != "" }, func() {
								ui.Field(locales.EccOverheadPercent(), func() {
									ui.NumberInput(fieldSignal(&f.eccPercent), 0, 20, 1).Key("adv-ecc-pct").Style(style.Width(140))
								})
							})
						})
					})
				})
			})
		})
	})

	return modeSegSig
}

func (f *connectFormState) clearSecrets() {
	f.password = ""
	f.passwordRepeat = ""
	f.token = ""
	f.s3SecretKey = ""
	f.s3SessionToken = ""
	f.b2Key = ""
	f.sftpPassword = ""
	f.webdavPass = ""
	f.azKey = ""
	f.azSASToken = ""
}

func (a *App) renderConnectFormActions(insideModal bool, modeSegSig *ui.Signal[int]) {
	f := &a.connectForm
	isBusy := func() bool {
		a.connectRevSig.Get()
		return f.connecting
	}
	ui.Row().Style(style.Gap(8), style.Justify(style.End), style.NoShrink(true)).Children(func() {
		if insideModal {
			ui.Button(locales.Cancel()).Disabled(isBusy).OnClick(func() {
				f.clearSecrets()
				f.editingRepoID = ""
				a.connectModalOpen = false
				a.connectModalOpenSig.Set(false)
			})
		}
		if f.editingRepoID != "" {
			ui.Button(locales.SaveNameOnly()).Disabled(isBusy).OnClick(func() {
				a.saveEditedRepoNameOnly()
			})
		}
		ui.PrimaryButton(func() string {
			if f.editingRepoID != "" {
				return locales.SaveAndReconnect()
			}
			if modeSegSig != nil && modeSegSig.Get() == 1 {
				return locales.InitializeConnect()
			}
			return locales.ConnectRepository()
		}).Disabled(isBusy).OnClick(func() {
			a.submitConnectOrCreate()
		})
	})
}

func algosField(a *kopia.SupportedAlgorithmsResponse, kind string) []kopia.AlgorithmInfo {
	if a == nil {
		return nil
	}
	switch kind {
	case "enc":
		return a.SupportedEncryptionAlgorithms
	case "hash":
		return a.SupportedHashAlgorithms
	case "split":
		return a.SupportedSplitterAlgorithms
	case "ecc":
		return a.SupportedECCAlgorithms
	case "comp":
		return a.SupportedCompressionAlgorithms
	}
	return nil
}

func algorithmNames(list []kopia.AlgorithmInfo, fallbacks ...string) []string {
	if len(list) == 0 {
		return fallbacks
	}
	out := make([]string, 0, len(list))
	for _, it := range list {
		if !it.Deprecated && it.ID != "" {
			out = append(out, it.ID)
		}
	}
	if len(out) == 0 {
		return fallbacks
	}
	return out
}

// splitCommandArgs splits shell-style CLI arguments (supporting single/double quotes) and expands ~/ paths.
func splitCommandArgs(raw string) []string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	var out []string
	var cur strings.Builder
	var quote rune
	inToken := false
	for i := 0; i < len(s); {
		ch, width := utf8.DecodeRuneInString(s[i:])
		i += width
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else if ch == '\\' && quote == '"' && i < len(s) {
				nextCh, nextW := utf8.DecodeRuneInString(s[i:])
				i += nextW
				cur.WriteRune(nextCh)
			} else {
				cur.WriteRune(ch)
			}
			continue
		}
		switch ch {
		case '\'', '"':
			quote = ch
			inToken = true
		case ' ', '\t', '\r', '\n':
			if inToken {
				out = append(out, expandFlagHomePath(cur.String()))
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteRune(ch)
			inToken = true
		}
	}
	if inToken {
		out = append(out, expandFlagHomePath(cur.String()))
	}
	return out
}

func expandFlagHomePath(tok string) string {
	if k, v, ok := strings.Cut(tok, "="); ok && strings.HasPrefix(k, "-") && strings.HasPrefix(v, "~") {
		return k + "=" + config.ExpandPath(v)
	}
	if strings.HasPrefix(tok, "~") {
		return config.ExpandPath(tok)
	}
	return tok
}

func (a *App) submitConnectOrCreate() {
	f := a.connectForm
	if f.provider != "token" && strings.TrimSpace(f.password) == "" {
		a.connectForm.errMsg = locales.PasswordIsRequired()
		bumpSig(a.connectRevSig)
		return
	}
	if f.modeSeg == 1 && f.password != f.passwordRepeat {
		a.connectForm.errMsg = locales.PasswordsDoNotMatch()
		bumpSig(a.connectRevSig)
		return
	}

	connReq, err := buildConnectRequest(f, a.detectedRclone)
	if err != nil {
		a.connectForm.errMsg = err.Error()
		bumpSig(a.connectRevSig)
		return
	}

	a.connectForm.errMsg = ""
	a.connectForm.connecting = true
	bumpSig(a.connectRevSig)

	targetRepoID := a.settings.ActiveRepoID
	editingRepoID := strings.TrimSpace(f.editingRepoID)
	var editConfigFile string
	if editingRepoID != "" {
		targetRepoID = editingRepoID
		for i := range a.settings.Repositories {
			if a.settings.Repositories[i].ID == editingRepoID {
				editConfigFile = a.settings.Repositories[i].ConfigFile
				if strings.TrimSpace(f.repoName) != "" {
					a.settings.Repositories[i].Name = strings.TrimSpace(f.repoName)
				}
				break
			}
		}
	}
	createProfile := a.connectAsNewRepo && editingRepoID == ""
	if createProfile {
		if a.connectForm.pendingCreatedRepoID != "" {
			targetRepoID = a.connectForm.pendingCreatedRepoID
			for i := range a.settings.Repositories {
				if a.settings.Repositories[i].ID == targetRepoID && strings.TrimSpace(f.repoName) != "" {
					a.settings.Repositories[i].Name = strings.TrimSpace(f.repoName)
				}
			}
		} else {
			createdProf := config.NewRepoProfile(a.settings.EffectiveConfigDir(), f.repoName)
			a.connectForm.pendingCreatedRepoID = createdProf.ID
			a.settings.Repositories = append(a.settings.Repositories, createdProf)
			a.settings.ActiveRepoID = createdProf.ID
			targetRepoID = createdProf.ID
		}
		a.persistSettings()
		if a.manager != nil {
			a.manager.SyncProfiles(a.settings.Repositories)
		}
	}

	isCreate := f.modeSeg == 1 && editingRepoID == ""
	newOpts := kopia.NewRepositoryOptions{
		BlockFormat: kopia.BlockFormatOptions{
			Encryption:         f.encryption,
			Hash:               f.hash,
			ECC:                f.ecc,
			ECCOverheadPercent: int(f.eccPercent),
		},
		ObjectFormat: kopia.ObjectFormatOptions{
			Splitter: f.splitter,
		},
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()

		if a.manager == nil {
			a.uiUpdate(func() {
				a.connectForm.connecting = false
				bumpSig(a.connectRevSig)
			})
			return
		}

		// When editing an existing profile, safely move the old .config to a backup before reconnecting
		// so a broken/crashing old config never blocks server startup and we can roll back on error.
		var backupCfgFile string
		if editingRepoID != "" {
			a.manager.StopRepo(targetRepoID)
			if editConfigFile != "" {
				if _, statErr := os.Stat(editConfigFile); statErr == nil {
					bak := editConfigFile + ".mygopia.bak"
					_ = os.Remove(bak)
					if os.Rename(editConfigFile, bak) == nil {
						backupCfgFile = bak
					}
				}
			}
		}
		restoreBackup := func() {
			if backupCfgFile != "" {
				_ = os.Remove(editConfigFile)
				_ = os.Rename(backupCfgFile, editConfigFile)
			}
		}

		cli, err := a.manager.EnsureStarted(ctx, targetRepoID)
		if err != nil {
			restoreBackup()
			a.uiUpdate(func() {
				a.connectForm.connecting = false
				a.connectForm.errMsg = err.Error()
				bumpSig(a.connectRevSig)
			})
			return
		}

		if isCreate {
			err = cli.CreateRepo(ctx, kopia.CreateRepositoryRequest{
				ConnectRepositoryRequest: connReq,
				NewRepositoryOptions:     newOpts,
			})
		} else {
			err = cli.ConnectRepo(ctx, connReq)
		}
		if err != nil {
			a.manager.StopRepo(targetRepoID)
			restoreBackup()
			a.uiUpdate(func() {
				a.connectForm.connecting = false
				a.connectForm.errMsg = err.Error()
				bumpSig(a.connectRevSig)
			})
			return
		}
		if backupCfgFile != "" {
			_ = os.Remove(backupCfgFile)
		}

		a.manager.RefreshRepo(ctx, targetRepoID, true)
		a.uiUpdate(func() {
			a.connectForm.connecting = false
			a.connectForm.pendingCreatedRepoID = ""
			a.connectForm.editingRepoID = ""
			a.connectForm.clearSecrets()
			a.connectModalOpen = false
			a.connectModalOpenSig.Set(false)
			a.forceOnboardingRepoID = ""
			bumpSig(a.connectRevSig)
			if editingRepoID != "" && editConfigFile != "" {
				_, hint, _ := config.InspectConfigFile(editConfigFile)
				for i := range a.settings.Repositories {
					if a.settings.Repositories[i].ID == editingRepoID {
						if hint != "" {
							a.settings.Repositories[i].StorageHint = hint
						}
						break
					}
				}
			}
			a.settings.Repositories = config.DiscoverProfiles(a.settings.Repositories, a.settings.EffectiveConfigDir())
			a.persistSettings()
			if a.manager != nil {
				a.manager.SyncProfiles(a.settings.Repositories)
			}
			a.bumpState()
			if isCreate {
				a.toast(locales.RepositoryCreatedAndConnected(), false)
			} else {
				a.toast(locales.RepositoryConnected(), false)
			}
		})
	}()
}

func buildConnectRequest(f connectFormState, detectedRclone string) (kopia.ConnectRepositoryRequest, error) {
	req := kopia.ConnectRepositoryRequest{
		Password: f.password,
		ClientOptions: kopia.ClientOptions{
			Description: strings.TrimSpace(f.description),
			ReadOnly:    f.readOnly && f.modeSeg == 0,
		},
	}

	switch f.provider {
	case "token":
		tok := strings.TrimSpace(f.token)
		if tok == "" {
			return req, fmt.Errorf("%s", locales.TokenIsRequired())
		}
		req.Token = tok
		return req, nil

	case "kopia-server":
		u := strings.TrimSpace(f.serverURL)
		if u == "" {
			return req, fmt.Errorf("%s", locales.ServerURLIsRequired())
		}
		req.APIServer = &kopia.APIServerInfo{
			BaseURL:                             u,
			TrustedServerCertificateFingerprint: strings.TrimSpace(f.serverFingerprint),
		}
		return req, nil

	case "filesystem":
		p := config.ExpandPath(f.fsPath)
		if p == "" {
			return req, fmt.Errorf("%s", locales.RepositoryDirectoryPathIsRequired())
		}
		req.Storage = kopia.StorageConnection{
			Type:   "filesystem",
			Config: map[string]any{"path": p},
		}

	case "s3":
		if strings.TrimSpace(f.s3Bucket) == "" {
			return req, fmt.Errorf("%s", locales.S3BucketNameIsRequired())
		}
		endpoint := strings.TrimSpace(f.s3Endpoint)
		if endpoint == "" {
			endpoint = "s3.amazonaws.com"
		}
		cfg := map[string]any{
			"bucket":          strings.TrimSpace(f.s3Bucket),
			"endpoint":        endpoint,
			"region":          strings.TrimSpace(f.s3Region),
			"accessKeyID":     strings.TrimSpace(f.s3AccessKey),
			"secretAccessKey": f.s3SecretKey,
			"prefix":          strings.TrimSpace(f.s3Prefix),
			"doNotUseTLS":     f.s3DoNotUseTLS,
			"doNotVerifyTLS":  f.s3DoNotVerifyTLS,
		}
		if st := strings.TrimSpace(f.s3SessionToken); st != "" {
			cfg["sessionToken"] = st
		}
		req.Storage = kopia.StorageConnection{
			Type:   "s3",
			Config: cfg,
		}

	case "b2":
		if strings.TrimSpace(f.b2Bucket) == "" {
			return req, fmt.Errorf("%s", locales.B2BucketNameIsRequired())
		}
		req.Storage = kopia.StorageConnection{
			Type: "b2",
			Config: map[string]any{
				"bucket": strings.TrimSpace(f.b2Bucket),
				"keyId":  strings.TrimSpace(f.b2KeyID),
				"key":    f.b2Key,
				"prefix": strings.TrimSpace(f.b2Prefix),
			},
		}

	case "sftp":
		host := strings.TrimSpace(f.sftpHost)
		user := strings.TrimSpace(f.sftpUsername)
		remotePath := strings.TrimSpace(f.sftpPath)
		if host == "" {
			return req, fmt.Errorf("%s", locales.SftpHostIsRequired())
		}
		if user == "" || remotePath == "" {
			return req, fmt.Errorf("%s", locales.SftpUsernameAndRemotePathAreRequired())
		}
		if strings.HasPrefix(host, "-") || strings.ContainsAny(host, " \t\r\n\x00") {
			return req, fmt.Errorf("invalid SFTP host %q", host)
		}
		if strings.HasPrefix(user, "-") || strings.ContainsAny(user, " \t\r\n\x00") {
			return req, fmt.Errorf("invalid SFTP username %q", user)
		}
		port, _ := strconv.Atoi(strings.TrimSpace(f.sftpPort))
		if port <= 0 {
			port = 22
		}
		cfg := map[string]any{
			"host":        host,
			"port":        port,
			"username":    user,
			"path":        remotePath,
			"externalSSH": f.sftpExternalSSH,
		}
		if f.sftpExternalSSH {
			sshCmd := config.ExpandPath(f.sftpSSHCommand)
			if sshCmd == "" {
				sshCmd = "ssh"
			}
			if strings.HasPrefix(sshCmd, "-") || (sshCmd != "ssh" && !filepath.IsAbs(sshCmd)) {
				return req, fmt.Errorf("invalid SSH command path %q", sshCmd)
			}
			cfg["sshCommand"] = sshCmd
			if args := strings.TrimSpace(f.sftpSSHArgs); args != "" {
				cfg["sshArguments"] = args
			}
		} else {
			keyPath := config.ExpandPath(f.sftpKeyfile)
			khPath := config.ExpandPath(f.sftpKnownHosts)
			if f.sftpPassword == "" && keyPath == "" {
				return req, fmt.Errorf("%s", locales.SftpPasswordOrSSHKeyFileIs())
			}
			if khPath == "" {
				return req, fmt.Errorf("%s", locales.SftpKnownHostsFileIsRequired())
			}
			cfg["password"] = f.sftpPassword
			cfg["keyfile"] = keyPath
			cfg["knownHostsFile"] = khPath
		}
		req.Storage = kopia.StorageConnection{
			Type:   "sftp",
			Config: cfg,
		}

	case "webdav":
		if strings.TrimSpace(f.webdavURL) == "" {
			return req, fmt.Errorf("%s", locales.WebdavServerURLIsRequired())
		}
		req.Storage = kopia.StorageConnection{
			Type: "webdav",
			Config: map[string]any{
				"url":      strings.TrimSpace(f.webdavURL),
				"username": strings.TrimSpace(f.webdavUser),
				"password": f.webdavPass,
			},
		}

	case "rclone":
		if strings.TrimSpace(f.rcloneRemotePath) == "" {
			return req, fmt.Errorf("%s", locales.RcloneRemotePathIsRequired())
		}
		rcloneCfg := map[string]any{
			"remotePath": strings.TrimSpace(f.rcloneRemotePath),
		}
		exePath := config.ExpandPath(f.rcloneExe)
		if exePath != "" {
			if strings.HasPrefix(exePath, "-") || (strings.ContainsAny(exePath, `/\`) && !filepath.IsAbs(exePath)) {
				return req, fmt.Errorf("invalid rclone binary path %q", exePath)
			}
		} else if strings.TrimSpace(detectedRclone) != "" {
			exePath = strings.TrimSpace(detectedRclone)
		}
		if exePath != "" {
			rcloneCfg["rcloneExe"] = exePath
		}
		if args := splitCommandArgs(f.rcloneArgs); len(args) > 0 {
			rcloneCfg["rcloneArgs"] = args
		}
		req.Storage = kopia.StorageConnection{
			Type:   "rclone",
			Config: rcloneCfg,
		}

	case "gcs":
		if strings.TrimSpace(f.gcsBucket) == "" {
			return req, fmt.Errorf("%s", locales.GcsBucketNameIsRequired())
		}
		req.Storage = kopia.StorageConnection{
			Type: "gcs",
			Config: map[string]any{
				"bucket":          strings.TrimSpace(f.gcsBucket),
				"prefix":          strings.TrimSpace(f.gcsPrefix),
				"credentialsFile": config.ExpandPath(f.gcsCredentialsFile),
			},
		}

	case "azureBlob":
		if strings.TrimSpace(f.azContainer) == "" || strings.TrimSpace(f.azAccount) == "" {
			return req, fmt.Errorf("%s", locales.AzureContainerAndStorageAccountAreRequired())
		}
		if strings.TrimSpace(f.azKey) == "" && strings.TrimSpace(f.azSASToken) == "" {
			return req, fmt.Errorf("%s", locales.AzureStorageAccessKeyOrSASToken())
		}
		azCfg := map[string]any{
			"container":      strings.TrimSpace(f.azContainer),
			"storageAccount": strings.TrimSpace(f.azAccount),
			"storageKey":     f.azKey,
			"prefix":         strings.TrimSpace(f.azPrefix),
		}
		if sas := strings.TrimSpace(f.azSASToken); sas != "" {
			azCfg["sasToken"] = sas
		}
		if dom := strings.TrimSpace(f.azDomain); dom != "" {
			azCfg["storageDomain"] = dom
		}
		req.Storage = kopia.StorageConnection{
			Type:   "azureBlob",
			Config: azCfg,
		}
	}

	return req, nil
}
