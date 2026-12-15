// @scope.file service.types
// @hash sha256:0eb9d36f6e74d335
// @implements spec.architecture sha256:4ebf85bc431921b3
// @ref default config.store sha256:add1bd0d0a6c1212
// @ref default index.diff sha256:bffd1e6ac38d6e3a
// @ref default index.engine sha256:1aea8ec7725d31ae
// @ref default kopia.types sha256:06dd81559d688041
// Shared JSON-RPC request and response models for GUI, local IPC, CLI, and MCP.

package service

import (
	"mygopia/internal/config"
	"mygopia/internal/index"
	"mygopia/internal/kopia"
)

// TargetLocalDir is the virtual target snapshot ID representing the live local folder on disk.
const TargetLocalDir = "__LOCAL_DIR__"

// StatusResult summarizes active repository health, binaries, and index statistics.
type StatusResult struct {
	Version        string            `json:"version"`
	IPCMode        string            `json:"ipcMode"`
	UserDataDir    string            `json:"userDataDir,omitempty"`
	ActiveRepoID   string            `json:"activeRepoId"`
	ActiveRepoName string            `json:"activeRepoName"`
	Connected      bool              `json:"connected"`
	Storage        string            `json:"storage,omitempty"`
	APIServerURL   string            `json:"apiServerURL,omitempty"`
	Description    string            `json:"description,omitempty"`
	Username       string            `json:"username,omitempty"`
	Hostname       string            `json:"hostname,omitempty"`
	KopiaBinary    string            `json:"kopiaBinary,omitempty"`
	RcloneBinary   string            `json:"rcloneBinary,omitempty"`
	SourceCount    int               `json:"sourceCount"`
	ActiveTasks    int               `json:"activeTasks"`
	LastError      string            `json:"lastError,omitempty"`
	IndexStats     *index.RepoIndexStats `json:"indexStats,omitempty"`
}

// RepoSummary is a secret-free summary of a configured Kopia repository profile.
type RepoSummary struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	ConfigFile   string `json:"configFile"`
	StorageHint  string `json:"storageHint,omitempty"`
	Active       bool   `json:"active"`
	Connected    bool   `json:"connected"`
	Storage      string `json:"storage,omitempty"`
	APIServerURL string `json:"apiServerURL,omitempty"`
	Description  string `json:"description,omitempty"`
	LastError    string `json:"lastError,omitempty"`
	SourceCount  int    `json:"sourceCount"`
	ActiveTasks  int    `json:"activeTasks"`
}

// RepoRef identifies a repository (empty RepoID defaults to the active repository).
type RepoRef struct {
	RepoID string `json:"repoId,omitempty"`
}

// ConnectRepoRequest connects to an existing repository or creates a new one.
// Credentials may be provided directly or via PasswordEnv / TokenEnv environment variable names.
type ConnectRepoRequest struct {
	Name                  string         `json:"name,omitempty"`
	Create                bool           `json:"create,omitempty"`
	Provider              string         `json:"provider"` // filesystem, s3, b2, gcs, azure, sftp, webdav, rclone, server
	StorageConfig         map[string]any `json:"storageConfig,omitempty"`
	ServerURL             string         `json:"serverUrl,omitempty"`
	ServerCertFingerprint string         `json:"serverCertFingerprint,omitempty"`
	Password              string         `json:"password,omitempty"`
	PasswordEnv           string         `json:"passwordEnv,omitempty"`
	Token                 string         `json:"token,omitempty"`
	TokenEnv              string         `json:"tokenEnv,omitempty"`
	Description           string         `json:"description,omitempty"`
	Username              string         `json:"username,omitempty"`
	Hostname              string         `json:"hostname,omitempty"`
	ReadOnly              bool           `json:"readonly,omitempty"`
	ConfigFile            string         `json:"configFile,omitempty"`
	SetActive             *bool          `json:"setActive,omitempty"`
}

// SourceRef identifies a backup source within a repository.
type SourceRef struct {
	RepoID   string `json:"repoId,omitempty"`
	UserName string `json:"userName,omitempty"`
	Host     string `json:"host,omitempty"`
	Path     string `json:"path,omitempty"`
}

// AddSourceRequest adds a local folder backup source.
type AddSourceRequest struct {
	RepoID      string        `json:"repoId,omitempty"`
	Path        string        `json:"path"`
	SnapshotNow bool          `json:"snapshotNow,omitempty"`
	Policy      *kopia.Policy `json:"policy,omitempty"`
}

// BackupRequest triggers or cancels a backup for one source or all sources (when Path is empty).
type BackupRequest struct {
	RepoID   string `json:"repoId,omitempty"`
	UserName string `json:"userName,omitempty"`
	Host     string `json:"host,omitempty"`
	Path     string `json:"path,omitempty"`
}

// SnapshotListRequest lists snapshots for a source.
type SnapshotListRequest struct {
	RepoID           string `json:"repoId,omitempty"`
	UserName         string `json:"userName,omitempty"`
	Host             string `json:"host,omitempty"`
	Path             string `json:"path,omitempty"`
	IncludeIdentical bool   `json:"includeIdentical,omitempty"`
	Limit            int    `json:"limit,omitempty"`
}

// BrowseRequest inspects a snapshot directory ObjectID (and optional relative subpath).
type BrowseRequest struct {
	RepoID   string `json:"repoId,omitempty"`
	ObjectID string `json:"objectId"`
	Subpath  string `json:"subpath,omitempty"`
}

// EditSnapshotRequest updates description or pins on one or more snapshots.
type EditSnapshotRequest struct {
	RepoID      string   `json:"repoId,omitempty"`
	SnapshotIDs []string `json:"snapshotIds"`
	Description *string  `json:"description,omitempty"`
	AddPins     []string `json:"addPins,omitempty"`
	RemovePins  []string `json:"removePins,omitempty"`
}

// DeleteSnapshotsRequest deletes specific snapshot manifest IDs or an entire source.
type DeleteSnapshotsRequest struct {
	RepoID                string   `json:"repoId,omitempty"`
	UserName              string   `json:"userName,omitempty"`
	Host                  string   `json:"host,omitempty"`
	Path                  string   `json:"path"`
	SnapshotManifestIDs   []string `json:"snapshotManifestIds,omitempty"`
	DeleteSourceAndPolicy bool     `json:"deleteSourceAndPolicy,omitempty"`
}

// RestoreRequest restores a snapshot root or object to a local folder, zip, or tar archive.
type RestoreRequest struct {
	RepoID           string `json:"repoId,omitempty"`
	ObjectID         string `json:"objectId"`
	TargetPath       string `json:"targetPath"`
	Mode             string `json:"mode,omitempty"` // folder (default), zip, tar
	OverwriteFiles   *bool  `json:"overwriteFiles,omitempty"`
	OverwriteDirs    *bool  `json:"overwriteDirs,omitempty"`
	Incremental      *bool  `json:"incremental,omitempty"`
	IgnorePermErrors *bool  `json:"ignorePermErrors,omitempty"`
	SkipOwners       *bool  `json:"skipOwners,omitempty"`
	DryRun           bool   `json:"dryRun,omitempty"`
}

// RestoreResult returns either a dry-run preview plan or the started Kopia restore task.
type RestoreResult struct {
	DryRun     bool            `json:"dryRun"`
	RepoID     string          `json:"repoId"`
	ObjectID   string          `json:"objectId"`
	TargetPath string          `json:"targetPath"`
	Mode       string          `json:"mode"`
	Message    string          `json:"message,omitempty"`
	Task       *kopia.TaskInfo `json:"task,omitempty"`
}

// PolicyTargetRequest selects a policy target ("global" or source path).
type PolicyTargetRequest struct {
	RepoID   string `json:"repoId,omitempty"`
	Target   string `json:"target,omitempty"` // "" or "global" -> global policy; otherwise path or user@host:path
	UserName string `json:"userName,omitempty"`
	Host     string `json:"host,omitempty"`
	Path     string `json:"path,omitempty"`
}

// SetPolicyRequest updates a Kopia policy on a target.
type SetPolicyRequest struct {
	RepoID   string        `json:"repoId,omitempty"`
	Target   string        `json:"target,omitempty"`
	UserName string        `json:"userName,omitempty"`
	Host     string        `json:"host,omitempty"`
	Path     string        `json:"path,omitempty"`
	Policy   *kopia.Policy `json:"policy"`
}

// SearchRequest queries the local bbolt catalog index.
type SearchRequest struct {
	RepoID       string `json:"repoId,omitempty"`
	AllRepos     bool   `json:"allRepos,omitempty"`
	Query        string `json:"query,omitempty"`
	Source       string `json:"source,omitempty"`
	Kind         string `json:"kind,omitempty"`   // all, files, folders
	Status       string `json:"status,omitempty"` // all, on_disk, deleted
	PathPrefix   string `json:"pathPrefix,omitempty"`
	IncludeExts  string `json:"includeExts,omitempty"`
	ExcludeExts  string `json:"excludeExts,omitempty"`
	MinSize      int64  `json:"minSize,omitempty"`
	MaxSize      int64  `json:"maxSize,omitempty"`
	MultiVersion bool   `json:"multiVersion,omitempty"`
	SortBy       string `json:"sortBy,omitempty"` // size, path, versions, last_seen, first_seen, source
	SortDesc     *bool  `json:"sortDesc,omitempty"`
	Offset       int    `json:"offset,omitempty"`
	Limit        int    `json:"limit,omitempty"`
}

// DiffRequest compares two snapshots of a source or compares a snapshot against the live local directory.
type DiffRequest struct {
	RepoID           string `json:"repoId,omitempty"`
	UserName         string `json:"userName,omitempty"`
	Host             string `json:"host,omitempty"`
	Path             string `json:"path,omitempty"`
	BaseSnapshotID   string `json:"baseSnapshotId,omitempty"`
	TargetSnapshotID string `json:"targetSnapshotId,omitempty"` // "" -> latest; "__LOCAL_DIR__" -> live local folder
	Limit            int    `json:"limit,omitempty"`
}

// DiffResult summarizes differences between base and target.
type DiffResult struct {
	RepoID           string            `json:"repoId"`
	Source           string            `json:"source"`
	BaseSnapshotID   string            `json:"baseSnapshotId"`
	TargetSnapshotID string            `json:"targetSnapshotId"`
	TotalEntries     int               `json:"totalEntries"`
	Truncated        bool              `json:"truncated,omitempty"`
	Summary          index.DiffSummary `json:"summary"`
}

// TaskListRequest lists live + persisted historical tasks for a repository.
type TaskListRequest struct {
	RepoID string `json:"repoId,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Status string `json:"status,omitempty"` // optional filter: running, success, failed, canceled
}

// TaskLogsRequest fetches logs for a specific live or historical task.
type TaskLogsRequest struct {
	RepoID string `json:"repoId,omitempty"`
	TaskID string `json:"taskId"`
}

// CancelTaskRequest cancels an active background task.
type CancelTaskRequest struct {
	RepoID string `json:"repoId,omitempty"`
	TaskID string `json:"taskId"`
}

// ThrottleUpdateRequest updates bandwidth & IOPS throttle limits.
type ThrottleUpdateRequest struct {
	RepoID string               `json:"repoId,omitempty"`
	Limits kopia.ThrottleLimits `json:"limits"`
}

// MaintenanceUpdateRequest updates automatic Quick/Full maintenance schedules.
type MaintenanceUpdateRequest struct {
	RepoID      string  `json:"repoId,omitempty"`
	Owner       string  `json:"owner,omitempty"`
	EnableQuick *bool   `json:"enableQuick,omitempty"`
	QuickHours  float64 `json:"quickHours,omitempty"`
	EnableFull  *bool   `json:"enableFull,omitempty"`
	FullHours   float64 `json:"fullHours,omitempty"`
}

// RunMaintenanceRequest triggers immediate Quick or Full repository maintenance.
type RunMaintenanceRequest struct {
	RepoID string `json:"repoId,omitempty"`
	Full   bool   `json:"full,omitempty"`
}

// RunMaintenanceResult contains CLI output from repository maintenance.
type RunMaintenanceResult struct {
	RepoID string `json:"repoId"`
	Full   bool   `json:"full"`
	Output string `json:"output"`
}

// SettingsUpdateRequest applies partial updates to persisted Mygopia preferences.
type SettingsUpdateRequest struct {
	Theme            *string `json:"theme,omitempty"`
	AccentColor      *string `json:"accentColor,omitempty"`
	Language         *string `json:"language,omitempty"`
	UIScale          *string `json:"uiScale,omitempty"`
	OpenAtLogin      *bool   `json:"openAtLogin,omitempty"`
	ShowInMenuBar    *bool   `json:"showInMenuBar,omitempty"`
	CloseToTray      *bool   `json:"closeToTray,omitempty"`
	Notify           *bool   `json:"notify,omitempty"`
	AutoIndex        *bool   `json:"autoIndex,omitempty"`
	CacheMaxMB       *int    `json:"cacheMaxMB,omitempty"`
	KopiaBinary      *string `json:"kopiaBinary,omitempty"`
	RcloneBinary     *string `json:"rcloneBinary,omitempty"`
	ConfigDir        *string `json:"configDir,omitempty"`
	ActiveRepoID     *string `json:"activeRepoId,omitempty"`
	DismissFDAPrompt *bool   `json:"dismissFdaPrompt,omitempty"`
}

// SettingsResult wraps persisted settings with detected binary paths.
type SettingsResult struct {
	Settings       config.Settings `json:"settings"`
	DetectedKopia  string          `json:"detectedKopia,omitempty"`
	DetectedRclone string          `json:"detectedRclone,omitempty"`
	UserDataDir    string          `json:"userDataDir,omitempty"`
	CacheDir       string          `json:"cacheDir,omitempty"`
}

// ActionOK is a standard acknowledgement response for write commands.
type ActionOK struct {
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
	RepoID  string `json:"repoId,omitempty"`
}
