// @scope.file mcp.tools
// @hash sha256:9ebebb628346a7f1
// @implements spec.architecture sha256:4ebf85bc431921b3
// @ref default service.ipc sha256:2b147934392b9c5f
// @ref default service.types sha256:0eb9d36f6e74d335
// MCP tool definitions, JSON schemas, read-only annotations, and confirmation safety guidance.

package mcp

import (
	"context"
	"encoding/json"

	"mygopia/internal/service"
)

type toolDef struct {
	Name          string
	Description   string
	ServiceMethod string
	ReadOnly      bool
	Destructive   bool
	InputSchema   map[string]any
	CustomHandler func(ctx context.Context, caller service.Caller, args json.RawMessage) (any, error)
}

func objSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func strProp(desc string) map[string]any  { return map[string]any{"type": "string", "description": desc} }
func boolProp(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }
func intProp(desc string) map[string]any  { return map[string]any{"type": "integer", "description": desc} }
func numProp(desc string) map[string]any  { return map[string]any{"type": "number", "description": desc} }
func strArrProp(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}

func buildToolDefs() []toolDef {
	return []toolDef{
		// ---- Read-only tools ----
		{
			Name:          "get_status",
			Description:   "Get active (or specified) repository status, storage backend, connection state, source count, active tasks, and search index stats.",
			ServiceMethod: "status",
			ReadOnly:      true,
			InputSchema:   objSchema(map[string]any{"repoId": strProp("Optional repository ID or name (defaults to active repository)")}),
		},
		{
			Name:          "list_repos",
			Description:   "List all Kopia repositories configured in Mygopia (secret-free summary).",
			ServiceMethod: "repo.list",
			ReadOnly:      true,
			InputSchema:   objSchema(map[string]any{}),
		},
		{
			Name:          "list_sources",
			Description:   "List all backup source folders in a repository along with their schedule, status, and latest snapshot summary.",
			ServiceMethod: "source.list",
			ReadOnly:      true,
			InputSchema:   objSchema(map[string]any{"repoId": strProp("Optional repository ID or name")}),
		},
		{
			Name:          "list_snapshots",
			Description:   "List snapshots for a backup source (newest first) with timestamps, root ObjectIDs, sizes, pins, and notes.",
			ServiceMethod: "snapshot.list",
			ReadOnly:      true,
			InputSchema: objSchema(map[string]any{
				"repoId":           strProp("Optional repository ID or name"),
				"path":             strProp("Backup source path (defaults to first source if omitted)"),
				"userName":         strProp("Optional source username"),
				"host":             strProp("Optional source hostname"),
				"includeIdentical": boolProp("Include consecutive snapshots with identical content root"),
				"limit":            intProp("Maximum number of snapshots to return"),
			}),
		},
		{
			Name:          "browse_snapshot",
			Description:   "List files and subdirectories inside a snapshot root or directory ObjectID (optionally navigating into a relative subpath).",
			ServiceMethod: "snapshot.browse",
			ReadOnly:      true,
			InputSchema: objSchema(map[string]any{
				"repoId":   strProp("Optional repository ID or name"),
				"objectId": strProp("Snapshot rootID or directory ObjectID"),
				"subpath":  strProp("Optional relative subdirectory path (e.g. 'Designs/2026')"),
			}, "objectId"),
		},
		{
			Name:          "list_policies",
			Description:   "List all configured policy targets (global and per-source/folder overrides) in a repository.",
			ServiceMethod: "policy.list",
			ReadOnly:      true,
			InputSchema:   objSchema(map[string]any{"repoId": strProp("Optional repository ID or name")}),
		},
		{
			Name:          "get_policy",
			Description:   "Retrieve the Kopia backup policy (retention, scheduling, ignore rules, compression, hooks) for 'global' or a specific source path.",
			ServiceMethod: "policy.get",
			ReadOnly:      true,
			InputSchema: objSchema(map[string]any{
				"repoId": strProp("Optional repository ID or name"),
				"target": strProp("'global' (default) or backup source path"),
			}),
		},
		{
			Name:          "search_files",
			Description:   "Search across indexed historical snapshots (including deleted files and multi-version files) in the local bbolt catalog.",
			ServiceMethod: "search",
			ReadOnly:      true,
			InputSchema: objSchema(map[string]any{
				"repoId":       strProp("Optional repository ID or name"),
				"allRepos":     boolProp("Search across all indexed repositories"),
				"query":        strProp("Filename or path search tokens"),
				"source":       strProp("Optional source filter (user@host:path)"),
				"kind":         strProp("Filter kind: all, files, or folders"),
				"status":       strProp("Filter status: all, on_disk, or deleted"),
				"pathPrefix":   strProp("Filter by relative path prefix"),
				"includeExts":  strProp("Comma-separated extensions to include (e.g. 'pdf,md')"),
				"excludeExts":  strProp("Comma-separated extensions to exclude"),
				"minSize":      intProp("Minimum file size in bytes"),
				"maxSize":      intProp("Maximum file size in bytes"),
				"multiVersion": boolProp("Only return items with >= 2 versions"),
				"sortBy":       strProp("Sort field: size, path, versions, last_seen, first_seen, source"),
				"offset":       intProp("Pagination offset"),
				"limit":        intProp("Maximum results to return (default 50)"),
			}),
		},
		{
			Name:          "diff_snapshots",
			Description:   "Compare two snapshots of a source, or compare a snapshot against the live local directory (targetSnapshotId='__LOCAL_DIR__').",
			ServiceMethod: "diff",
			ReadOnly:      true,
			InputSchema: objSchema(map[string]any{
				"repoId":           strProp("Optional repository ID or name"),
				"path":             strProp("Backup source path (defaults to first source)"),
				"baseSnapshotId":   strProp("Older base snapshot ID (defaults to previous snapshot or latest when comparing with __LOCAL_DIR__)"),
				"targetSnapshotId": strProp("Newer target snapshot ID, or '__LOCAL_DIR__' for pending local folder changes (defaults to latest)"),
				"limit":            intProp("Maximum changed entries to return (default 200)"),
			}),
		},
		{
			Name:          "list_tasks",
			Description:   "List live background tasks merged with persisted historical backup/restore/maintenance tasks (survives restarts).",
			ServiceMethod: "task.list",
			ReadOnly:      true,
			InputSchema: objSchema(map[string]any{
				"repoId": strProp("Optional repository ID or name"),
				"status": strProp("Optional status filter: RUNNING, SUCCESS, FAILED, CANCELED"),
				"limit":  intProp("Maximum tasks to return"),
			}),
		},
		{
			Name:          "get_task_logs",
			Description:   "Retrieve detailed log lines for a live or historical persisted task ID.",
			ServiceMethod: "task.logs",
			ReadOnly:      true,
			InputSchema: objSchema(map[string]any{
				"repoId": strProp("Optional repository ID or name"),
				"taskId": strProp("Task ID from list_tasks"),
			}, "taskId"),
		},
		{
			Name:          "get_throttle",
			Description:   "Get repository bandwidth and IOPS throttle limits.",
			ServiceMethod: "throttle.get",
			ReadOnly:      true,
			InputSchema:   objSchema(map[string]any{"repoId": strProp("Optional repository ID or name")}),
		},
		{
			Name:          "get_maintenance",
			Description:   "Get repository Quick/Full maintenance owner, schedules, and recent runs.",
			ServiceMethod: "maintenance.get",
			ReadOnly:      true,
			InputSchema:   objSchema(map[string]any{"repoId": strProp("Optional repository ID or name")}),
		},
		{
			Name:          "get_settings",
			Description:   "Get persisted Mygopia desktop/CLI preferences and detected Kopia/rclone executable paths.",
			ServiceMethod: "settings.get",
			ReadOnly:      true,
			InputSchema:   objSchema(map[string]any{}),
		},

		// ---- Write / operational tools ----
		{
			Name:          "set_active_repo",
			Description:   "Switch the active repository profile in Mygopia.",
			ServiceMethod: "repo.setActive",
			InputSchema:   objSchema(map[string]any{"repoId": strProp("Repository ID or display name")}, "repoId"),
		},
		{
			Name:          "connect_or_create_repo",
			Description:   "Connect to an existing Kopia repository or create a new one (create=true). Prefer passwordEnv/tokenEnv over raw secrets. Ask user confirmation before creating a new repository.",
			ServiceMethod: "repo.connect",
			InputSchema: objSchema(map[string]any{
				"name":                  strProp("Display name for the repository profile"),
				"create":                boolProp("Set true to initialize a new repository instead of connecting to an existing one"),
				"provider":              strProp("Storage provider: filesystem, s3, b2, gcs, azure, sftp, webdav, rclone, or server"),
				"storageConfig":         map[string]any{"type": "object", "description": "Provider-specific storage config (e.g. {\"path\":\"/backups\"} or S3 bucket/endpoint)"},
				"serverUrl":             strProp("Kopia Repository Server URL (for provider='server')"),
				"serverCertFingerprint": strProp("Optional TLS SHA-256 fingerprint for provider='server'"),
				"passwordEnv":           strProp("Environment variable name containing the repository password (preferred)"),
				"tokenEnv":              strProp("Environment variable name containing the repository token"),
				"description":           strProp("Optional repository description"),
				"readonly":              boolProp("Connect in read-only mode"),
			}, "provider"),
		},
		{
			Name:          "disconnect_repo",
			Description:   "DESTRUCTIVE / HIGH-IMPACT: Disconnect a Kopia repository configuration. ALWAYS ask for explicit user confirmation before calling.",
			ServiceMethod: "repo.disconnect",
			Destructive:   true,
			InputSchema:   objSchema(map[string]any{"repoId": strProp("Optional repository ID or name")}),
		},
		{
			Name:          "add_source",
			Description:   "Add a local folder as a Kopia backup source (optionally starting an immediate first snapshot).",
			ServiceMethod: "source.add",
			InputSchema: objSchema(map[string]any{
				"repoId":      strProp("Optional repository ID or name"),
				"path":        strProp("Local directory path to back up"),
				"snapshotNow": boolProp("Immediately trigger an initial backup after adding"),
			}, "path"),
		},
		{
			Name:          "remove_source",
			Description:   "DESTRUCTIVE: Remove a backup source and its policy from the repository. ALWAYS ask for explicit user confirmation before calling.",
			ServiceMethod: "source.remove",
			Destructive:   true,
			InputSchema: objSchema(map[string]any{
				"repoId": strProp("Optional repository ID or name"),
				"path":   strProp("Backup source path to remove"),
			}, "path"),
		},
		{
			Name:        "set_source_paused",
			Description: "Pause (paused=true) or resume (paused=false) scheduled backups for a backup source.",
			InputSchema: objSchema(map[string]any{
				"repoId": strProp("Optional repository ID or name"),
				"path":   strProp("Backup source path"),
				"paused": boolProp("true to pause scheduled backups, false to resume"),
			}, "path", "paused"),
			CustomHandler: func(ctx context.Context, caller service.Caller, args json.RawMessage) (any, error) {
				var p struct {
					RepoID   string `json:"repoId"`
					UserName string `json:"userName"`
					Host     string `json:"host"`
					Path     string `json:"path"`
					Paused   bool   `json:"paused"`
				}
				if err := json.Unmarshal(args, &p); err != nil {
					return nil, err
				}
				method := "source.resume"
				if p.Paused {
					method = "source.pause"
				}
				var out service.ActionOK
				err := caller.Call(ctx, method, service.SourceRef{
					RepoID:   p.RepoID,
					UserName: p.UserName,
					Host:     p.Host,
					Path:     p.Path,
				}, &out)
				return out, err
			},
		},
		{
			Name:          "trigger_backup",
			Description:   "Trigger an immediate backup snapshot for a specific source path (or all sources when path is omitted). Confirm with the user before triggering large backups.",
			ServiceMethod: "backup.trigger",
			InputSchema: objSchema(map[string]any{
				"repoId": strProp("Optional repository ID or name"),
				"path":   strProp("Optional source path (omit to back up all sources)"),
			}),
		},
		{
			Name:          "cancel_backup",
			Description:   "Cancel an in-progress backup snapshot for a specific source path (or all sources when path is omitted).",
			ServiceMethod: "backup.cancel",
			InputSchema: objSchema(map[string]any{
				"repoId": strProp("Optional repository ID or name"),
				"path":   strProp("Optional source path (omit to cancel all running backups)"),
			}),
		},
		{
			Name:          "edit_snapshot",
			Description:   "Update description/note or add/remove retention pins on one or more snapshots.",
			ServiceMethod: "snapshot.edit",
			InputSchema: objSchema(map[string]any{
				"repoId":      strProp("Optional repository ID or name"),
				"snapshotIds": strArrProp("Snapshot IDs to update"),
				"description": strProp("Optional new snapshot note/description"),
				"addPins":     strArrProp("Optional pin labels to add (prevents retention pruning)"),
				"removePins":  strArrProp("Optional pin labels to remove"),
			}, "snapshotIds"),
		},
		{
			Name:          "delete_snapshots",
			Description:   "DESTRUCTIVE: Permanently delete specific snapshot manifest IDs. ALWAYS ask for explicit user confirmation and show the exact snapshot IDs before calling.",
			ServiceMethod: "snapshot.delete",
			Destructive:   true,
			InputSchema: objSchema(map[string]any{
				"repoId":              strProp("Optional repository ID or name"),
				"path":                strProp("Backup source path"),
				"snapshotManifestIds": strArrProp("List of snapshot manifest IDs to delete"),
			}, "path", "snapshotManifestIds"),
		},
		{
			Name:          "restore",
			Description:   "HIGH-IMPACT: Restore a snapshot directory or file ObjectID to a local folder, zip, or tar archive. Prefer calling with dryRun=true first, and ALWAYS ask for explicit user confirmation before writing/overwriting files with dryRun=false.",
			ServiceMethod: "restore.start",
			Destructive:   true,
			InputSchema: objSchema(map[string]any{
				"repoId":           strProp("Optional repository ID or name"),
				"objectId":         strProp("Snapshot rootID or file/directory ObjectID"),
				"targetPath":       strProp("Destination local folder path or .zip/.tar file path"),
				"mode":             strProp("Restore mode: 'folder' (default), 'zip', or 'tar'"),
				"overwriteFiles":   boolProp("Overwrite existing files (default true)"),
				"overwriteDirs":    boolProp("Overwrite existing directories (default true)"),
				"incremental":      boolProp("Skip unchanged files (default true)"),
				"ignorePermErrors": boolProp("Ignore permission errors (default true)"),
				"skipOwners":       boolProp("Skip restoring file owners (default true)"),
				"dryRun":           boolProp("If true, validate and preview restore target without modifying disk"),
			}, "objectId", "targetPath"),
		},
		{
			Name:          "set_policy",
			Description:   "HIGH-IMPACT: Update Kopia retention, schedule, ignore rules, compression, or hook policy on 'global' or a specific source path. Ask user confirmation before tightening retention rules.",
			ServiceMethod: "policy.set",
			InputSchema: objSchema(map[string]any{
				"repoId": strProp("Optional repository ID or name"),
				"target": strProp("'global' or source path"),
				"policy": map[string]any{"type": "object", "description": "Kopia Policy JSON object (retention, files, compression, scheduling, etc.)"},
			}, "policy"),
		},
		{
			Name:          "delete_policy",
			Description:   "DESTRUCTIVE: Delete a custom policy override on a target so it reverts to inherited policy. Ask user confirmation first.",
			ServiceMethod: "policy.delete",
			Destructive:   true,
			InputSchema: objSchema(map[string]any{
				"repoId": strProp("Optional repository ID or name"),
				"target": strProp("Source path whose custom policy should be deleted"),
			}, "target"),
		},
		{
			Name:          "update_index",
			Description:   "Incrementally rebuild/update the local bbolt file search index for a repository.",
			ServiceMethod: "index.update",
			InputSchema:   objSchema(map[string]any{"repoId": strProp("Optional repository ID or name")}),
		},
		{
			Name:          "cancel_task",
			Description:   "Cancel a currently running background task by task ID.",
			ServiceMethod: "task.cancel",
			InputSchema: objSchema(map[string]any{
				"repoId": strProp("Optional repository ID or name"),
				"taskId": strProp("Running task ID to cancel"),
			}, "taskId"),
		},
		{
			Name:          "set_throttle",
			Description:   "Update repository upload/download bandwidth (bytes/sec) and IOPS throttle limits (0 = unlimited).",
			ServiceMethod: "throttle.set",
			InputSchema: objSchema(map[string]any{
				"repoId": strProp("Optional repository ID or name"),
				"limits": map[string]any{"type": "object", "description": "ThrottleLimits JSON (uploadBytesPerSecond, downloadBytesPerSecond, readsPerSecond, writesPerSecond, listsPerSecond)"},
			}, "limits"),
		},
		{
			Name:          "set_maintenance",
			Description:   "Update automatic Quick/Full repository maintenance intervals and owner.",
			ServiceMethod: "maintenance.set",
			InputSchema: objSchema(map[string]any{
				"repoId":      strProp("Optional repository ID or name"),
				"owner":       strProp("Maintenance owner (user@host)"),
				"enableQuick": boolProp("Enable Quick maintenance cycle"),
				"quickHours":  numProp("Quick maintenance interval in hours"),
				"enableFull":  boolProp("Enable Full maintenance cycle"),
				"fullHours":   numProp("Full maintenance interval in hours"),
			}),
		},
		{
			Name:          "run_maintenance",
			Description:   "HIGH-IMPACT: Execute immediate Quick (full=false) or Full (full=true) repository maintenance. Ask user confirmation before running Full maintenance.",
			ServiceMethod: "maintenance.run",
			Destructive:   true,
			InputSchema: objSchema(map[string]any{
				"repoId": strProp("Optional repository ID or name"),
				"full":   boolProp("Set true for Full maintenance (compacts packs & garbage collects); false for Quick"),
			}),
		},
		{
			Name:          "update_settings",
			Description:   "Update persisted Mygopia preferences (theme, accentColor, language, uiScale, autoIndex, cacheMaxMB, kopiaBinary, rcloneBinary, configDir, etc.).",
			ServiceMethod: "settings.update",
			InputSchema: objSchema(map[string]any{
				"theme":         strProp("system, light, or dark"),
				"accentColor":   strProp("blue, indigo, violet, teal, emerald, orange, or rose"),
				"language":      strProp("system, en, zh-Hans, zh-Hant, ja, fr, de, or es"),
				"uiScale":       strProp("small, medium, or large"),
				"openAtLogin":   boolProp("Launch Mygopia at OS login"),
				"showInMenuBar": boolProp("Show tray/menu bar icon"),
				"closeToTray":   boolProp("Keep running in background when window closes"),
				"notify":        boolProp("Enable desktop notifications"),
				"autoIndex":     boolProp("Auto-update local search index after backups"),
				"cacheMaxMB":    intProp("Local cache cap in MiB (32..16384)"),
				"kopiaBinary":   strProp("Custom Kopia executable path (empty for auto-detect)"),
				"rcloneBinary":  strProp("Custom rclone executable path (empty for auto-detect)"),
				"configDir":     strProp("Custom Kopia config directory"),
			}),
		},
	}
}
