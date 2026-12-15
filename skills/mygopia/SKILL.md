---
name: mygopia
description: Manage encrypted Kopia backup repositories, sources, snapshots, diffs, file search, restores, policies, task logs, and settings through the Mygopia CLI or MCP server.
---

# Mygopia Backup & Recovery Skill

Use this skill whenever the user wants to inspect, configure, trigger, search, diff, maintain, or restore backups managed by **Mygopia**.

## Connection Modes
- **MCP Server (preferred for AI agents)**: configure `mygopia mcp` (or `mygopia mcp --read-only` for audit-only sessions) over `stdio`.
- **CLI (shell workflows)**: run `mygopia <command> --json` (e.g. `mygopia status --json`, `mygopia search "roadmap" --json`, `mygopia task list --json`).
- Both CLI and MCP automatically route through the running Mygopia desktop app over single-user local IPC (keeping the GUI live-synced and preventing `bbolt` lock contention), and fall back to headless execution when the GUI is closed.

## Mandatory Safety & Confirmation Rules
Always ask the user for **explicit confirmation** before executing any destructive or high-impact operation:
1. **`delete_snapshots` / `mygopia snapshot delete`**: show the exact source path and snapshot IDs before deleting.
2. **`remove_source` / `mygopia source remove`**: confirm that removing the source and its policy is intended.
3. **`disconnect_repo` / `mygopia repo disconnect`**: confirm which repository profile is being disconnected.
4. **`restore` / `mygopia restore`**:
   - Always run with `dryRun=true` (`--dry-run`) first and show the exact `objectId`, snapshot timestamp, restore mode (`folder`/`zip`/`tar`), and destination `targetPath`.
   - Ask for confirmation before running with `dryRun=false`, especially when overwriting existing files.
5. **`set_policy` / `delete_policy` / `run_maintenance (full=true)`**: summarize the policy change or full compaction impact and confirm before executing.
6. **Credentials**: NEVER print or log raw repository passwords or tokens. Prefer `passwordEnv` / `tokenEnv` when connecting or creating repositories.

## Common Workflows
- **Health check**: `get_status` -> `list_sources` -> `list_tasks` -> inspect any failed task via `get_task_logs`.
- **Find & restore a deleted file**: `search_files(status="deleted", query=...)` -> pick `latestObjectId` -> `restore(dryRun=true)` -> confirm with user -> `restore(dryRun=false)`.
- **Check pending local changes before backing up**: `diff_snapshots(targetSnapshotId="__LOCAL_DIR__")`.
- **Trigger backup**: confirm source path with user -> `trigger_backup` -> monitor via `list_tasks` & `get_task_logs`.
