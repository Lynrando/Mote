package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/syncfolder"
)

func (r *Runner) runSync(ctx context.Context, opts GlobalOptions, args []string) error {
	sub := "now"
	subArgs := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
		subArgs = args[1:]
	}

	switch sub {
	case "status":
		return r.runSyncStatus(ctx, opts, subArgs)
	case "now", "run":
		return r.runSyncNow(ctx, opts, subArgs)
	case "set", "connect":
		return r.runSyncSet(ctx, opts, subArgs)
	case "off", "disable", "disconnect":
		return r.runSyncOff(ctx, opts, subArgs)
	default:
		return fmt.Errorf("usage: mote sync [status | now | set <dir> | off] [--json]")
	}
}

func (r *Runner) runSyncStatus(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("sync status", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("usage: mote sync status [--json]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	st, err := client.GetSyncStatus(ctx)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(st)
	}
	r.printSyncStatus(st)
	return nil
}

func (r *Runner) runSyncNow(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("usage: mote sync [status | now | set <dir> | off] [--json]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.TriggerSyncNow(ctx)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	r.printSyncAction("Synced", res)
	return nil
}

func (r *Runner) runSyncSet(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("sync set", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: mote sync set <folder> [--json]")
	}
	dir := strings.TrimSpace(fs.Arg(0))
	if dir == "" {
		return fmt.Errorf("sync folder path cannot be empty")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.SetSyncConfig(ctx, dir, true)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	r.printSyncAction("Sync folder configured", res)
	return nil
}

func (r *Runner) runSyncOff(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("sync off", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("usage: mote sync off [--json]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.SetSyncConfig(ctx, "", false)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Folder sync disabled (local database stays in %s).\n", res.Status.LocalDataDir)
	return nil
}

func (r *Runner) printSyncStatus(st *syncfolder.SyncStatus) {
	if st == nil {
		return
	}
	if !st.Enabled {
		fmt.Fprintf(r.Out, "Sync:        disabled (local only)\n")
		if st.LocalDataDir != "" {
			fmt.Fprintf(r.Out, "Local DB:    %s\n", st.LocalDataDir)
		}
		if st.DeviceID != "" {
			fmt.Fprintf(r.Out, "Device ID:   %s\n", st.DeviceID)
		}
		fmt.Fprintln(r.Out, "Configure:   mote sync set <folder>")
		return
	}
	fmt.Fprintf(r.Out, "Sync:        enabled (%s)\n", st.State)
	fmt.Fprintf(r.Out, "Sync folder: %s\n", st.SyncDir)
	if st.LocalDataDir != "" {
		fmt.Fprintf(r.Out, "Local DB:    %s\n", st.LocalDataDir)
	}
	if st.VaultID != "" {
		fmt.Fprintf(r.Out, "Vault ID:    %s\n", st.VaultID)
	}
	if st.DeviceID != "" {
		fmt.Fprintf(r.Out, "Device ID:   %s\n", st.DeviceID)
	}
	if st.LastSyncedAt > 0 {
		fmt.Fprintf(r.Out, "Last synced: %s\n", time.UnixMilli(st.LastSyncedAt).Local().Format(time.RFC3339))
	}
	if st.PendingOps > 0 {
		fmt.Fprintf(r.Out, "Pending ops: %d\n", st.PendingOps)
	}
	if st.LastError != "" {
		fmt.Fprintf(r.Out, "Last error:  %s\n", st.LastError)
	}
}

func (r *Runner) printSyncAction(heading string, res *SyncActionResult) {
	if res == nil {
		return
	}
	fmt.Fprintf(r.Out, "%s: %s\n", heading, res.Status.SyncDir)
	if res.Status.LocalDataDir != "" {
		fmt.Fprintf(r.Out, "Local DB: %s\n", res.Status.LocalDataDir)
	}
	if rep := res.Report; rep != nil {
		fmt.Fprintf(r.Out, "Pushed: %d ops (%d chunks, %d blobs) | Pulled: %d ops (%d chunks, %d snapshots, %d blobs)",
			rep.PushedOps, rep.PushedChunks, rep.BlobsPushed,
			rep.PulledOps, rep.PulledChunks, rep.PulledSnapshots, rep.BlobsPulled,
		)
		if rep.ConflictsSaved > 0 {
			fmt.Fprintf(r.Out, " | Conflicts preserved in history: %d", rep.ConflictsSaved)
		}
		fmt.Fprintln(r.Out)
	}
}
