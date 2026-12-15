// @scope.file cli.runner
// @hash sha256:ab3ac3c8862786c9
// @implements spec.architecture sha256:4ebf85bc431921b3
// @ref default kopia.types sha256:06dd81559d688041
// @ref default mcp.server sha256:2166c25c64859fac
// @ref default service.core sha256:4d4e1a14018c941f
// @ref default service.ipc sha256:ba8e0360a023371f
// @ref default service.types sha256:0eb9d36f6e74d335
// Single-binary command-line interface and MCP stdio entrypoint for Mygopia.

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"mygopia/internal/index"
	"mygopia/internal/kopia"
	"mygopia/internal/mcp"
	"mygopia/internal/service"
)

// Options configures a CLI invocation (overridable for unit tests).
type Options struct {
	Version        string
	Stdin          io.Reader
	Stdout         io.Writer
	Stderr         io.Writer
	Caller         service.Caller // optional pre-bound caller (tests)
	DisableServers bool
}

// Run executes the Mygopia CLI for args (os.Args[1:]) and returns an OS exit code.
func Run(ctx context.Context, args []string, opts Options) int {
	if opts.Stdin == nil {
		opts.Stdin = os.Stdin
	}
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = os.Stderr
	}
	if opts.Version == "" {
		opts.Version = "0.4.0"
	}

	// Extract leading global flags (--json, --repo, --data-dir) so they work before or after subcommands.
	jsonOut := false
	repoFlag := ""
	dataDirFlag := ""
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--json":
			jsonOut = true
		case a == "--repo" && i+1 < len(args):
			i++
			repoFlag = args[i]
		case strings.HasPrefix(a, "--repo="):
			repoFlag = strings.TrimPrefix(a, "--repo=")
		case a == "--data-dir" && i+1 < len(args):
			i++
			dataDirFlag = args[i]
		case strings.HasPrefix(a, "--data-dir="):
			dataDirFlag = strings.TrimPrefix(a, "--data-dir=")
		default:
			rest = append(rest, a)
		}
	}

	if len(rest) == 0 || rest[0] == "help" || rest[0] == "-h" || rest[0] == "--help" {
		printHelp(opts.Stdout, opts.Version)
		return 0
	}
	if rest[0] == "version" || rest[0] == "-v" || rest[0] == "--version" {
		if jsonOut {
			_ = writeJSON(opts.Stdout, map[string]string{"version": opts.Version})
		} else {
			fmt.Fprintf(opts.Stdout, "mygopia %s\n", opts.Version)
		}
		return 0
	}

	var caller service.Caller
	var ownsCaller bool
	if opts.Caller != nil {
		caller = opts.Caller
	} else {
		var err error
		caller, err = service.ConnectOrHeadless(ctx, service.Options{
			Version:        opts.Version,
			UserDataDir:    dataDirFlag,
			CacheDir:       dataDirFlag,
			LogDir:         dataDirFlag,
			DisableServers: opts.DisableServers,
		})
		if err != nil {
			fmt.Fprintf(opts.Stderr, "error: %v\n", err)
			return 1
		}
		ownsCaller = true
	}
	if ownsCaller {
		defer caller.Close()
	}

	cmd := strings.ToLower(rest[0])
	subArgs := rest[1:]

	var err error
	switch cmd {
	case "mcp":
		err = runMCP(ctx, subArgs, opts, caller)
	case "status":
		err = runStatus(ctx, repoFlag, jsonOut, opts.Stdout, caller)
	case "repo":
		err = runRepo(ctx, subArgs, repoFlag, jsonOut, opts.Stdout, caller)
	case "source":
		err = runSource(ctx, subArgs, repoFlag, jsonOut, opts.Stdout, caller)
	case "backup":
		err = runBackup(ctx, subArgs, repoFlag, jsonOut, opts.Stdout, caller)
	case "snapshot":
		err = runSnapshot(ctx, subArgs, repoFlag, jsonOut, opts.Stdout, caller)
	case "restore":
		err = runRestore(ctx, subArgs, repoFlag, jsonOut, opts.Stdout, caller)
	case "policy":
		err = runPolicy(ctx, subArgs, repoFlag, jsonOut, opts.Stdout, caller)
	case "search":
		err = runSearch(ctx, subArgs, repoFlag, jsonOut, opts.Stdout, caller)
	case "diff":
		err = runDiff(ctx, subArgs, repoFlag, jsonOut, opts.Stdout, caller)
	case "task":
		err = runTask(ctx, subArgs, repoFlag, jsonOut, opts.Stdout, caller)
	case "maintenance":
		err = runMaintenance(ctx, subArgs, repoFlag, jsonOut, opts.Stdout, caller)
	case "config":
		err = runConfig(ctx, subArgs, jsonOut, opts.Stdout, caller)
	default:
		err = fmt.Errorf("unknown command %q (run 'mygopia help' for usage)", cmd)
	}
	if err != nil {
		if jsonOut {
			_ = writeJSON(opts.Stderr, map[string]string{"error": err.Error()})
		} else {
			fmt.Fprintf(opts.Stderr, "error: %v\n", err)
		}
		return 1
	}
	return 0
}

func runMCP(ctx context.Context, args []string, opts Options, caller service.Caller) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(opts.Stderr)
	readOnly := fs.Bool("read-only", false, "expose read-only inspection, search, diff, and log tools only")
	if err := fs.Parse(args); err != nil {
		return err
	}
	srv := mcp.NewServer(mcp.Options{
		Version:  opts.Version,
		ReadOnly: *readOnly,
		Caller:   caller,
	})
	return srv.ServeStdio(ctx, opts.Stdin, opts.Stdout)
}

func runStatus(ctx context.Context, repoID string, jsonOut bool, out io.Writer, caller service.Caller) error {
	var res service.StatusResult
	if err := caller.Call(ctx, "status", service.RepoRef{RepoID: repoID}, &res); err != nil {
		return err
	}
	res.IPCMode = caller.Mode()
	if jsonOut {
		return writeJSON(out, res)
	}
	fmt.Fprintf(out, "Mygopia %s (%s mode)\n", res.Version, res.IPCMode)
	fmt.Fprintf(out, "Active Repo : %s (%s)\n", res.ActiveRepoName, res.ActiveRepoID)
	fmt.Fprintf(out, "Connected   : %v\n", res.Connected)
	if res.APIServerURL != "" {
		fmt.Fprintf(out, "Backend     : Kopia Server (%s)\n", res.APIServerURL)
	} else if res.Storage != "" {
		fmt.Fprintf(out, "Backend     : %s\n", res.Storage)
	}
	fmt.Fprintf(out, "Sources     : %d\n", res.SourceCount)
	fmt.Fprintf(out, "Active Tasks: %d\n", res.ActiveTasks)
	if res.IndexStats != nil {
		fmt.Fprintf(out, "Search Index: %d files across %d snapshots\n", res.IndexStats.FileCount, res.IndexStats.SnapshotCount)
	}
	if res.LastError != "" {
		fmt.Fprintf(out, "Last Error  : %s\n", res.LastError)
	}
	return nil
}

func runRepo(ctx context.Context, args []string, repoFlag string, jsonOut bool, out io.Writer, caller service.Caller) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch strings.ToLower(args[0]) {
	case "list":
		var repos []service.RepoSummary
		if err := caller.Call(ctx, "repo.list", nil, &repos); err != nil {
			return err
		}
		if jsonOut {
			return writeJSON(out, repos)
		}
		tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ACTIVE\tID\tNAME\tCONNECTED\tBACKEND")
		for _, r := range repos {
			mark := ""
			if r.Active {
				mark = "*"
			}
			backend := r.Storage
			if r.APIServerURL != "" {
				backend = r.APIServerURL
			} else if backend == "" {
				backend = r.StorageHint
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%v\t%s\n", mark, r.ID, r.Name, r.Connected, backend)
		}
		return tw.Flush()
	case "use", "activate":
		if len(args) < 2 {
			return errors.New("usage: mygopia repo use <repo-id-or-name>")
		}
		var res service.ActionOK
		if err := caller.Call(ctx, "repo.setActive", service.RepoRef{RepoID: args[1]}, &res); err != nil {
			return err
		}
		return printAction(out, jsonOut, res)
	case "disconnect":
		target := repoFlag
		if len(args) >= 2 {
			target = args[1]
		}
		var res service.ActionOK
		if err := caller.Call(ctx, "repo.disconnect", service.RepoRef{RepoID: target}, &res); err != nil {
			return err
		}
		return printAction(out, jsonOut, res)
	case "connect", "create":
		fs := flag.NewFlagSet("repo "+args[0], flag.ContinueOnError)
		name := fs.String("name", "", "display name")
		provider := fs.String("provider", "", "filesystem|s3|b2|gcs|azure|sftp|webdav|rclone|server")
		serverURL := fs.String("server-url", "", "Kopia repository server URL")
		certFP := fs.String("cert-fingerprint", "", "optional TLS SHA-256 fingerprint")
		passEnv := fs.String("password-env", "", "env var containing repository password")
		tokenEnv := fs.String("token-env", "", "env var containing repository token")
		cfgJSON := fs.String("storage-json", "", "JSON object for provider storage config")
		desc := fs.String("description", "", "repository description")
		ro := fs.Bool("read-only", false, "connect read-only")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		var sc map[string]any
		if *cfgJSON != "" {
			if err := json.Unmarshal([]byte(*cfgJSON), &sc); err != nil {
				return fmt.Errorf("parse --storage-json: %w", err)
			}
		}
		var res service.RepoSummary
		if err := caller.Call(ctx, "repo.connect", service.ConnectRepoRequest{
			Name:                  *name,
			Create:                strings.EqualFold(args[0], "create"),
			Provider:              *provider,
			StorageConfig:         sc,
			ServerURL:             *serverURL,
			ServerCertFingerprint: *certFP,
			PasswordEnv:           *passEnv,
			TokenEnv:              *tokenEnv,
			Description:           *desc,
			ReadOnly:              *ro,
		}, &res); err != nil {
			return err
		}
		if jsonOut {
			return writeJSON(out, res)
		}
		fmt.Fprintf(out, "Connected repository %s (%s)\n", res.Name, res.ID)
		return nil
	default:
		return fmt.Errorf("unknown repo subcommand %q (want list|use|connect|create|disconnect)", args[0])
	}
}

func runSource(ctx context.Context, args []string, repoFlag string, jsonOut bool, out io.Writer, caller service.Caller) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch strings.ToLower(args[0]) {
	case "list":
		var srcs []*kopia.SourceStatus
		if err := caller.Call(ctx, "source.list", service.RepoRef{RepoID: repoFlag}, &srcs); err != nil {
			return err
		}
		if jsonOut {
			return writeJSON(out, srcs)
		}
		tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "STATUS\tSOURCE\tLAST SNAPSHOT")
		for _, s := range srcs {
			last := "never"
			if s.LastSnapshot != nil && !s.LastSnapshot.StartTime.IsZero() {
				last = s.LastSnapshot.StartTime.Local().Format("2006-01-02 15:04:05")
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\n", s.Status, s.Source.String(), last)
		}
		return tw.Flush()
	case "add":
		fs := flag.NewFlagSet("source add", flag.ContinueOnError)
		snapNow := fs.Bool("snapshot-now", true, "trigger immediate snapshot after adding")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return errors.New("usage: mygopia source add [--snapshot-now=true|false] <folder-path>")
		}
		var resp kopia.CreateSnapshotSourceResponse
		if err := caller.Call(ctx, "source.add", service.AddSourceRequest{
			RepoID:      repoFlag,
			Path:        fs.Arg(0),
			SnapshotNow: *snapNow,
		}, &resp); err != nil {
			return err
		}
		if jsonOut {
			return writeJSON(out, resp)
		}
		fmt.Fprintf(out, "Added source %s\n", fs.Arg(0))
		return nil
	case "remove":
		if len(args) < 2 {
			return errors.New("usage: mygopia source remove <path>")
		}
		var res service.ActionOK
		if err := caller.Call(ctx, "source.remove", service.SourceRef{RepoID: repoFlag, Path: args[1]}, &res); err != nil {
			return err
		}
		return printAction(out, jsonOut, res)
	case "pause", "resume":
		if len(args) < 2 {
			return fmt.Errorf("usage: mygopia source %s <path>", args[0])
		}
		method := "source.resume"
		if strings.EqualFold(args[0], "pause") {
			method = "source.pause"
		}
		var res service.ActionOK
		if err := caller.Call(ctx, method, service.SourceRef{RepoID: repoFlag, Path: args[1]}, &res); err != nil {
			return err
		}
		return printAction(out, jsonOut, res)
	default:
		return fmt.Errorf("unknown source subcommand %q (want list|add|remove|pause|resume)", args[0])
	}
}

func runBackup(ctx context.Context, args []string, repoFlag string, jsonOut bool, out io.Writer, caller service.Caller) error {
	sub := "run"
	rest := args
	if len(args) > 0 && (args[0] == "run" || args[0] == "cancel") {
		sub = args[0]
		rest = args[1:]
	}
	fs := flag.NewFlagSet("backup "+sub, flag.ContinueOnError)
	path := fs.String("path", "", "optional source path (omit for all sources)")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if *path == "" && fs.NArg() > 0 {
		*path = fs.Arg(0)
	}
	method := "backup.trigger"
	if sub == "cancel" {
		method = "backup.cancel"
	}
	var res service.ActionOK
	if err := caller.Call(ctx, method, service.BackupRequest{RepoID: repoFlag, Path: *path}, &res); err != nil {
		return err
	}
	return printAction(out, jsonOut, res)
}

func runSnapshot(ctx context.Context, args []string, repoFlag string, jsonOut bool, out io.Writer, caller service.Caller) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch strings.ToLower(args[0]) {
	case "list":
		fs := flag.NewFlagSet("snapshot list", flag.ContinueOnError)
		path := fs.String("path", "", "source path")
		identical := fs.Bool("all", false, "include identical consecutive snapshots")
		limit := fs.Int("limit", 30, "max snapshots to show")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		var snaps []*kopia.Snapshot
		if err := caller.Call(ctx, "snapshot.list", service.SnapshotListRequest{
			RepoID:           repoFlag,
			Path:             *path,
			IncludeIdentical: *identical,
			Limit:            *limit,
		}, &snaps); err != nil {
			return err
		}
		if jsonOut {
			return writeJSON(out, snaps)
		}
		tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tTIME\tROOT OID\tNOTE")
		for _, sn := range snaps {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", sn.ID, sn.StartTime.Local().Format("2006-01-02 15:04:05"), sn.RootID, sn.Description)
		}
		return tw.Flush()
	case "browse":
		fs := flag.NewFlagSet("snapshot browse", flag.ContinueOnError)
		oid := fs.String("object", "", "snapshot rootID or directory ObjectID")
		subpath := fs.String("subpath", "", "optional relative subpath")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *oid == "" && fs.NArg() > 0 {
			*oid = fs.Arg(0)
		}
		var entries []*kopia.DirEntry
		if err := caller.Call(ctx, "snapshot.browse", service.BrowseRequest{
			RepoID:   repoFlag,
			ObjectID: *oid,
			Subpath:  *subpath,
		}, &entries); err != nil {
			return err
		}
		if jsonOut {
			return writeJSON(out, entries)
		}
		tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "TYPE\tNAME\tSIZE\tOBJECT ID")
		for _, e := range entries {
			fmt.Fprintf(tw, "%s\t%s\t%d\t%s\n", e.Type, e.Name, e.FileSize, e.ObjectID)
		}
		return tw.Flush()
	case "edit":
		fs := flag.NewFlagSet("snapshot edit", flag.ContinueOnError)
		desc := fs.String("description", "", "new snapshot note")
		addPin := fs.String("add-pin", "", "comma-separated pins to add")
		rmPin := fs.String("remove-pin", "", "comma-separated pins to remove")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return errors.New("usage: mygopia snapshot edit [--description ...] [--add-pin ...] <snapshot-id>")
		}
		req := service.EditSnapshotRequest{
			RepoID:      repoFlag,
			SnapshotIDs: fs.Args(),
			AddPins:     splitCSV(*addPin),
			RemovePins:  splitCSV(*rmPin),
		}
		if *desc != "" {
			req.Description = desc
		}
		var res service.ActionOK
		if err := caller.Call(ctx, "snapshot.edit", req, &res); err != nil {
			return err
		}
		return printAction(out, jsonOut, res)
	case "delete":
		fs := flag.NewFlagSet("snapshot delete", flag.ContinueOnError)
		path := fs.String("path", "", "source path")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *path == "" || fs.NArg() < 1 {
			return errors.New("usage: mygopia snapshot delete --path <source-path> <snapshot-id>...")
		}
		var res service.ActionOK
		if err := caller.Call(ctx, "snapshot.delete", service.DeleteSnapshotsRequest{
			RepoID:              repoFlag,
			Path:                *path,
			SnapshotManifestIDs: fs.Args(),
		}, &res); err != nil {
			return err
		}
		return printAction(out, jsonOut, res)
	default:
		return fmt.Errorf("unknown snapshot subcommand %q (want list|browse|edit|delete)", args[0])
	}
}

func runRestore(ctx context.Context, args []string, repoFlag string, jsonOut bool, out io.Writer, caller service.Caller) error {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	oid := fs.String("object", "", "snapshot rootID or file/dir ObjectID")
	target := fs.String("target", "", "local destination folder or .zip/.tar path")
	mode := fs.String("mode", "folder", "folder|zip|tar")
	dryRun := fs.Bool("dry-run", false, "validate and preview restore without modifying disk")
	overwrite := fs.Bool("overwrite", true, "overwrite existing files and directories")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var res service.RestoreResult
	if err := caller.Call(ctx, "restore.start", service.RestoreRequest{
		RepoID:         repoFlag,
		ObjectID:       *oid,
		TargetPath:     *target,
		Mode:           *mode,
		OverwriteFiles: overwrite,
		OverwriteDirs:  overwrite,
		DryRun:         *dryRun,
	}, &res); err != nil {
		return err
	}
	if jsonOut {
		return writeJSON(out, res)
	}
	fmt.Fprintln(out, res.Message)
	if res.Task != nil {
		fmt.Fprintf(out, "Task ID: %s (%s)\n", res.Task.ID, res.Task.Status)
	}
	return nil
}

func runPolicy(ctx context.Context, args []string, repoFlag string, jsonOut bool, out io.Writer, caller service.Caller) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch strings.ToLower(args[0]) {
	case "list":
		var list []*kopia.PolicyListEntry
		if err := caller.Call(ctx, "policy.list", service.RepoRef{RepoID: repoFlag}, &list); err != nil {
			return err
		}
		if jsonOut {
			return writeJSON(out, list)
		}
		for _, p := range list {
			t := "(global)"
			if s := p.Target.String(); s != "" {
				t = s
			}
			fmt.Fprintln(out, t)
		}
		return nil
	case "get":
		target := "global"
		if len(args) >= 2 {
			target = args[1]
		}
		var pol kopia.Policy
		if err := caller.Call(ctx, "policy.get", service.PolicyTargetRequest{RepoID: repoFlag, Target: target}, &pol); err != nil {
			return err
		}
		return writeJSON(out, pol)
	case "set":
		fs := flag.NewFlagSet("policy set", flag.ContinueOnError)
		target := fs.String("target", "global", "policy target ('global' or source path)")
		polJSON := fs.String("json-policy", "", "Kopia Policy JSON object")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if strings.TrimSpace(*polJSON) == "" {
			return errors.New("usage: mygopia policy set --target <global|path> --json-policy '<json>'")
		}
		var pol kopia.Policy
		if err := json.Unmarshal([]byte(*polJSON), &pol); err != nil {
			return fmt.Errorf("invalid --json-policy: %w", err)
		}
		var res service.ActionOK
		if err := caller.Call(ctx, "policy.set", service.SetPolicyRequest{RepoID: repoFlag, Target: *target, Policy: &pol}, &res); err != nil {
			return err
		}
		return printAction(out, jsonOut, res)
	case "delete":
		if len(args) < 2 {
			return errors.New("usage: mygopia policy delete <source-path>")
		}
		var res service.ActionOK
		if err := caller.Call(ctx, "policy.delete", service.PolicyTargetRequest{RepoID: repoFlag, Target: args[1]}, &res); err != nil {
			return err
		}
		return printAction(out, jsonOut, res)
	default:
		return fmt.Errorf("unknown policy subcommand %q (want list|get|set|delete)", args[0])
	}
}

func runSearch(ctx context.Context, args []string, repoFlag string, jsonOut bool, out io.Writer, caller service.Caller) error {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	allRepos := fs.Bool("all-repos", false, "search all indexed repos")
	status := fs.String("status", "all", "all|on_disk|deleted")
	kind := fs.String("kind", "all", "all|files|folders")
	ext := fs.String("ext", "", "comma-separated extensions")
	limit := fs.Int("limit", 50, "max items")
	offset := fs.Int("offset", 0, "pagination offset")
	if err := fs.Parse(args); err != nil {
		return err
	}
	query := strings.Join(fs.Args(), " ")
	var res index.Result
	if err := caller.Call(ctx, "search", service.SearchRequest{
		RepoID:      repoFlag,
		AllRepos:    *allRepos,
		Query:       query,
		Kind:        *kind,
		Status:      *status,
		IncludeExts: *ext,
		Offset:      *offset,
		Limit:       *limit,
	}, &res); err != nil {
		return err
	}
	if jsonOut {
		return writeJSON(out, res)
	}
	fmt.Fprintf(out, "Matched %d items (%d bytes)\n", res.TotalMatched, res.TotalBytes)
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "STATUS\tSIZE\tVERS\tPATH\tOBJECT ID")
	for _, it := range res.Items {
		st := "deleted"
		if it.OnDisk {
			st = "on_disk"
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%s\t%s\n", st, it.LatestSize, it.Versions, it.Path, it.LatestObjectID)
	}
	return tw.Flush()
}

func runDiff(ctx context.Context, args []string, repoFlag string, jsonOut bool, out io.Writer, caller service.Caller) error {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	path := fs.String("path", "", "source path")
	base := fs.String("base", "", "base (older) snapshot ID")
	target := fs.String("target", "", "target (newer) snapshot ID or 'local'")
	limit := fs.Int("limit", 200, "max changed entries")
	if err := fs.Parse(args); err != nil {
		return err
	}
	tgt := *target
	if strings.EqualFold(tgt, "local") {
		tgt = service.TargetLocalDir
	}
	var res service.DiffResult
	if err := caller.Call(ctx, "diff", service.DiffRequest{
		RepoID:           repoFlag,
		Path:             *path,
		BaseSnapshotID:   *base,
		TargetSnapshotID: tgt,
		Limit:            *limit,
	}, &res); err != nil {
		return err
	}
	if jsonOut {
		return writeJSON(out, res)
	}
	fmt.Fprintf(out, "Diff %s -> %s (%d changes: +%d ~%d -%d)\n",
		res.BaseSnapshotID, res.TargetSnapshotID, res.TotalEntries,
		res.Summary.AddedCount, res.Summary.ModifiedCount, res.Summary.DeletedCount)
	for _, e := range res.Summary.Entries {
		kindStr := "modified"
		switch e.Kind {
		case index.DiffAdded:
			kindStr = "added"
		case index.DiffDeleted:
			kindStr = "deleted"
		}
		fmt.Fprintf(out, "  %-8s %s\n", kindStr, e.Path)
	}
	return nil
}

func runTask(ctx context.Context, args []string, repoFlag string, jsonOut bool, out io.Writer, caller service.Caller) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch strings.ToLower(args[0]) {
	case "list":
		fs := flag.NewFlagSet("task list", flag.ContinueOnError)
		status := fs.String("status", "", "optional filter: RUNNING|SUCCESS|FAILED|CANCELED")
		limit := fs.Int("limit", 30, "max tasks")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		var tasks []kopia.TaskInfo
		if err := caller.Call(ctx, "task.list", service.TaskListRequest{RepoID: repoFlag, Status: *status, Limit: *limit}, &tasks); err != nil {
			return err
		}
		if jsonOut {
			return writeJSON(out, tasks)
		}
		tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tKIND\tSTATUS\tSTARTED\tDESCRIPTION")
		for _, t := range tasks {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", t.ID, t.Kind, t.Status, t.StartTime.Local().Format("2006-01-02 15:04:05"), t.Description)
		}
		return tw.Flush()
	case "logs":
		if len(args) < 2 {
			return errors.New("usage: mygopia task logs <task-id>")
		}
		var logs []kopia.TaskLogEntry
		if err := caller.Call(ctx, "task.logs", service.TaskLogsRequest{RepoID: repoFlag, TaskID: args[1]}, &logs); err != nil {
			return err
		}
		if jsonOut {
			return writeJSON(out, logs)
		}
		for _, l := range logs {
			fmt.Fprintf(out, "[%s] %s\n", l.Module, l.Text)
		}
		return nil
	case "cancel":
		if len(args) < 2 {
			return errors.New("usage: mygopia task cancel <task-id>")
		}
		var res service.ActionOK
		if err := caller.Call(ctx, "task.cancel", service.CancelTaskRequest{RepoID: repoFlag, TaskID: args[1]}, &res); err != nil {
			return err
		}
		return printAction(out, jsonOut, res)
	default:
		return fmt.Errorf("unknown task subcommand %q (want list|logs|cancel)", args[0])
	}
}

func runMaintenance(ctx context.Context, args []string, repoFlag string, jsonOut bool, out io.Writer, caller service.Caller) error {
	if len(args) == 0 {
		args = []string{"status"}
	}
	switch strings.ToLower(args[0]) {
	case "status", "get":
		var info kopia.MaintenanceInfo
		if err := caller.Call(ctx, "maintenance.get", service.RepoRef{RepoID: repoFlag}, &info); err != nil {
			return err
		}
		return writeJSON(out, info)
	case "run":
		fs := flag.NewFlagSet("maintenance run", flag.ContinueOnError)
		full := fs.Bool("full", false, "run Full maintenance instead of Quick")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		var res service.RunMaintenanceResult
		if err := caller.Call(ctx, "maintenance.run", service.RunMaintenanceRequest{RepoID: repoFlag, Full: *full}, &res); err != nil {
			return err
		}
		if jsonOut {
			return writeJSON(out, res)
		}
		fmt.Fprintln(out, res.Output)
		return nil
	default:
		return fmt.Errorf("unknown maintenance subcommand %q (want status|run)", args[0])
	}
}

func runConfig(ctx context.Context, args []string, jsonOut bool, out io.Writer, caller service.Caller) error {
	if len(args) == 0 {
		args = []string{"get"}
	}
	switch strings.ToLower(args[0]) {
	case "get":
		var res service.SettingsResult
		if err := caller.Call(ctx, "settings.get", nil, &res); err != nil {
			return err
		}
		return writeJSON(out, res)
	case "set":
		fs := flag.NewFlagSet("config set", flag.ContinueOnError)
		theme := fs.String("theme", "", "system|light|dark")
		accent := fs.String("accent", "", "blue|indigo|violet|teal|emerald|orange|rose")
		lang := fs.String("lang", "", "system|en|zh-Hans|zh-Hant|ja|fr|de|es")
		scale := fs.String("scale", "", "small|medium|large")
		cacheMB := fs.Int("cache-max-mb", 0, "local cache cap in MiB")
		kopiaBin := fs.String("kopia-bin", "", "custom kopia binary path")
		rcloneBin := fs.String("rclone-bin", "", "custom rclone binary path")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		req := service.SettingsUpdateRequest{}
		if *theme != "" {
			req.Theme = theme
		}
		if *accent != "" {
			req.AccentColor = accent
		}
		if *lang != "" {
			req.Language = lang
		}
		if *scale != "" {
			req.UIScale = scale
		}
		if *cacheMB > 0 {
			req.CacheMaxMB = cacheMB
		}
		if *kopiaBin != "" {
			req.KopiaBinary = kopiaBin
		}
		if *rcloneBin != "" {
			req.RcloneBinary = rcloneBin
		}
		var res service.SettingsResult
		if err := caller.Call(ctx, "settings.update", req, &res); err != nil {
			return err
		}
		return writeJSON(out, res)
	default:
		return fmt.Errorf("unknown config subcommand %q (want get|set)", args[0])
	}
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	var out []string
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func printAction(out io.Writer, jsonOut bool, res service.ActionOK) error {
	if jsonOut {
		return writeJSON(out, res)
	}
	if res.Message != "" {
		fmt.Fprintln(out, res.Message)
	} else {
		fmt.Fprintln(out, "ok")
	}
	return nil
}

func printHelp(out io.Writer, version string) {
	fmt.Fprintf(out, `Mygopia %s — Native Desktop GUI, CLI, and MCP Server for Kopia

Usage:
  mygopia                         Launch the desktop GUI
  mygopia [flags] <command> ...   Run a CLI subcommand or MCP server

Global Flags:
  --json               Emit machine-readable JSON output
  --repo <id|name>     Target repository ID or display name (defaults to active)
  --data-dir <path>    Override Mygopia data directory

Commands:
  status               Show active repository status, sources, tasks, and index stats
  repo                 Manage repositories (list | use | connect | create | disconnect)
  source               Manage backup sources (list | add | remove | pause | resume)
  backup               Trigger or cancel backups (run | cancel)
  snapshot             Inspect or manage snapshots (list | browse | edit | delete)
  restore              Restore a snapshot object (--object --target [--mode] [--dry-run])
  policy               Inspect or edit policies (list | get | set | delete)
  search               Search indexed historical files across snapshots
  diff                 Compare two snapshots or snapshot vs local folder (--target local)
  task                 Inspect live & persisted task history and logs (list | logs | cancel)
  maintenance          Inspect or run repository maintenance (status | run [--full])
  config               Get or update Mygopia settings (get | set)
  mcp [--read-only]    Start the JSON-RPC 2.0 stdio MCP server
  version              Print version information
`, version)
}
