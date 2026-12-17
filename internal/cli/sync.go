package cli

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/config"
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
	case "unlock":
		return r.runSyncUnlock(ctx, opts, subArgs)
	case "lock":
		return r.runSyncLock(ctx, opts, subArgs)
	case "passwd", "passphrase", "change-passphrase":
		return r.runSyncPasswd(ctx, opts, subArgs)
	case "gc":
		return r.runSyncGC(ctx, opts, subArgs)
	case "off", "disable", "disconnect":
		return r.runSyncOff(ctx, opts, subArgs)
	case "relay":
		return r.runSyncRelay(ctx, opts, subArgs)
	default:
		return fmt.Errorf("usage: mote sync [status | now | set <dir> | unlock | lock | passwd | gc | off] [--json]")
	}
}

func (r *Runner) readStdinLine() (string, error) {
	if r.In == nil {
		return "", fmt.Errorf("stdin is not available")
	}
	line, err := bufio.NewReader(r.In).ReadString('\n')
	trimmed := strings.TrimRight(line, "\r\n")
	if trimmed == "" && err != nil {
		return "", fmt.Errorf("failed to read secret from stdin: %w", err)
	}
	return trimmed, nil
}

// resolveUnlockOrSetupCredential builds a strongly typed UnlockCredential from explicit CLI flags,
// stdin, or MOTE_SYNC_PASSPHRASE env fallback. Rejects passing both --passphrase and --recovery-key.
func (r *Runner) resolveUnlockOrSetupCredential(passFlag, recFlag string, fromStdin bool) (syncfolder.UnlockCredential, error) {
	if passFlag != "" && recFlag != "" {
		return syncfolder.UnlockCredential{}, fmt.Errorf("cannot specify both --passphrase and --recovery-key")
	}
	if passFlag != "" {
		return syncfolder.PassphraseCredential(passFlag), nil
	}
	if recFlag != "" {
		return syncfolder.RecoveryCredential(recFlag), nil
	}
	if fromStdin {
		line, err := r.readStdinLine()
		if err != nil {
			return syncfolder.UnlockCredential{}, err
		}
		return syncfolder.AutoCredential(line), nil
	}
	if envSecret := os.Getenv(config.EnvSyncPassphrase); envSecret != "" {
		return syncfolder.AutoCredential(envSecret), nil
	}
	return syncfolder.UnlockCredential{}, nil
}

// resolveNewPassphrase reads a new passphrase strictly from --passphrase or --passphrase-stdin
// and NEVER falls back to MOTE_SYNC_PASSPHRASE (preventing accidental reuse of old secrets).
func (r *Runner) resolveNewPassphrase(passFlag string, fromStdin bool) (string, error) {
	if passFlag != "" {
		return passFlag, nil
	}
	if fromStdin {
		return r.readStdinLine()
	}
	return "", fmt.Errorf("new passphrase is required (use --passphrase or --passphrase-stdin)")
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
		return fmt.Errorf("usage: mote sync [status | now | set <dir> | unlock | lock | passwd | off] [--json]")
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
	var passphrase string
	var recoveryKey string
	var passStdin bool
	fs.StringVar(&passphrase, "passphrase", "", "sync passphrase (min 8 chars for new folder)")
	fs.StringVar(&recoveryKey, "recovery-key", "", "recovery key to unlock an existing encrypted sync folder")
	fs.BoolVar(&passStdin, "passphrase-stdin", false, "read passphrase or recovery key from stdin")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: mote sync set <folder> [--passphrase <pw> | --recovery-key <rk> | --passphrase-stdin] [--json]")
	}
	dir := strings.TrimSpace(fs.Arg(0))
	if dir == "" {
		return fmt.Errorf("sync folder path cannot be empty")
	}

	cred, err := r.resolveUnlockOrSetupCredential(passphrase, recoveryKey, passStdin)
	if err != nil {
		return err
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.SetSyncConfig(ctx, dir, true, cred)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	r.printSyncAction("Encrypted sync folder configured", res)
	return nil
}

func (r *Runner) runSyncUnlock(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("sync unlock", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var passphrase string
	var recoveryKey string
	var passStdin bool
	fs.StringVar(&passphrase, "passphrase", "", "sync passphrase")
	fs.StringVar(&recoveryKey, "recovery-key", "", "sync recovery key")
	fs.BoolVar(&passStdin, "passphrase-stdin", false, "read passphrase or recovery key from stdin")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("usage: mote sync unlock [--passphrase <pw> | --recovery-key <rk> | --passphrase-stdin] [--json]")
	}

	cred, err := r.resolveUnlockOrSetupCredential(passphrase, recoveryKey, passStdin)
	if err != nil {
		return err
	}
	if cred.IsEmpty() {
		return fmt.Errorf("passphrase or recovery key is required (use --passphrase, --recovery-key, --passphrase-stdin, or %s)", config.EnvSyncPassphrase)
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.UnlockSync(ctx, cred)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	r.printSyncAction("Sync folder unlocked", res)
	return nil
}

func (r *Runner) runSyncLock(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("sync lock", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("usage: mote sync lock [--json]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.LockSync(ctx)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Sync folder locked on this machine (local edits remain queued in %s).\n", res.Status.LocalDataDir)
	return nil
}

func (r *Runner) runSyncPasswd(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("sync passwd", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var newPass string
	var passStdin bool
	var rotateRecovery bool
	fs.StringVar(&newPass, "passphrase", "", "new sync passphrase (8+ characters)")
	fs.BoolVar(&passStdin, "passphrase-stdin", false, "read new passphrase from stdin")
	fs.BoolVar(&rotateRecovery, "rotate-recovery", false, "also generate a new recovery key")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("usage: mote sync passwd [--passphrase <new_pw> | --passphrase-stdin] [--rotate-recovery] [--json]")
	}

	pass, err := r.resolveNewPassphrase(newPass, passStdin)
	if err != nil {
		return err
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.ChangeSyncPassphrase(ctx, pass, rotateRecovery)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintln(r.Out, "Sync passphrase updated (manifest re-wrapped in O(1), no files re-uploaded).")
	if res.RecoveryKey != "" {
		fmt.Fprintf(r.Out, "New recovery key (save in a safe place): %s\n", res.RecoveryKey)
	}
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

	res, err := client.SetSyncConfig(ctx, "", false, syncfolder.UnlockCredential{})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Folder sync disabled (local database stays in %s).\n", res.Status.LocalDataDir)
	return nil
}

func (r *Runner) runSyncGC(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("sync gc", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var dryRun bool
	var keepSnapshots int
	fs.BoolVar(&dryRun, "dry-run", false, "calculate reclaimable files and bytes without deleting")
	fs.IntVar(&keepSnapshots, "keep-snapshots", 2, "minimum number of newest valid snapshots to retain")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("usage: mote sync gc [--dry-run] [--keep-snapshots N] [--json]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	rep, err := client.SyncGC(ctx, syncfolder.GCOptions{
		DryRun:        dryRun,
		KeepSnapshots: keepSnapshots,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(rep)
	}
	r.printSyncGC(rep)
	return nil
}

func (r *Runner) printSyncGC(rep *syncfolder.GCReport) {
	if rep == nil {
		return
	}
	prefix := "Sync GC completed"
	if rep.DryRun {
		prefix = "Sync GC (dry-run)"
	}
	fmt.Fprintf(r.Out, "%s: retained %d snapshots | deleted %d snapshots, %d chunks, %d blobs | reclaimed %d bytes",
		prefix, rep.RetainedSnapshots, rep.DeletedSnapshots, rep.DeletedChunks, rep.DeletedBlobs, rep.ReclaimedBytes)
	if rep.SnapshotCompacted {
		fmt.Fprint(r.Out, " (snapshot compacted)")
	}
	fmt.Fprintln(r.Out)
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
		fmt.Fprintln(r.Out, "Configure:   mote sync set <folder> --passphrase <passphrase>")
		return
	}
	if st.Locked || st.State == syncfolder.StateLocked {
		fmt.Fprintf(r.Out, "Sync:        enabled (locked — run 'mote sync unlock')\n")
	} else {
		fmt.Fprintf(r.Out, "Sync:        enabled (%s)\n", st.State)
	}
	if st.Encrypted {
		fmt.Fprintln(r.Out, "Encryption:  end-to-end (XChaCha20-Poly1305)")
	}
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
	if res.RecoveryKey != "" {
		fmt.Fprintf(r.Out, "Recovery key (save in a safe place): %s\n", res.RecoveryKey)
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

func (r *Runner) runSyncRelay(ctx context.Context, opts GlobalOptions, args []string) error {
	sub := "status"
	subArgs := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
		subArgs = args[1:]
	}

	switch sub {
	case "status":
		return r.runSyncRelayStatus(ctx, opts, subArgs)
	case "now", "run":
		return r.runSyncRelayNow(ctx, opts, subArgs)
	case "off", "disable", "disconnect":
		return r.runSyncRelayOff(ctx, opts, subArgs)
	case "set", "connect":
		return r.runSyncRelaySet(ctx, opts, subArgs)
	default:
		return fmt.Errorf("usage: mote sync relay [status | now | set <url> --token-stdin [--mode merge|replace] | off] [--json]")
	}
}

func (r *Runner) runSyncRelayStatus(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("sync relay status", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("usage: mote sync relay status [--json]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	st, err := client.GetRelayStatus(ctx)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(st)
	}
	r.printRelayStatus(st)
	return nil
}

func (r *Runner) runSyncRelayNow(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("sync relay now", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("usage: mote sync relay now [--json]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.TriggerRelaySyncNow(ctx)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	r.printRelayAction("Peer relay synced", res)
	return nil
}

func (r *Runner) runSyncRelayOff(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("sync relay off", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("usage: mote sync relay off [--json]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.DisconnectRelay(ctx)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintln(r.Out, "Peer relay disconnected (local data remains intact).")
	return nil
}

func (r *Runner) runSyncRelaySet(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("sync relay set", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var tokenStdin bool
	var mode string
	fs.BoolVar(&tokenStdin, "token-stdin", false, "read bearer token from stdin")
	fs.StringVar(&mode, "mode", "merge", "initial sync mode: merge or replace")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: mote sync relay set <url> --token-stdin [--mode merge|replace] [--json]")
	}
	if !tokenStdin {
		return fmt.Errorf("--token-stdin is required to supply the relay token safely")
	}
	endpoint := strings.TrimSpace(fs.Arg(0))
	if endpoint == "" {
		return fmt.Errorf("relay endpoint URL cannot be empty")
	}
	normMode := strings.ToLower(strings.TrimSpace(mode))
	if normMode != "merge" && normMode != "replace" {
		return fmt.Errorf("unsupported --mode %q (expected merge or replace)", mode)
	}

	token, err := r.readStdinLine()
	if err != nil {
		return err
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return fmt.Errorf("relay token from stdin cannot be empty")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.ConnectRelayWithToken(ctx, endpoint, token, normMode)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	r.printRelayAction("Peer relay connected", res)
	return nil
}

func (r *Runner) printRelayStatus(st *syncfolder.RelayStatus) {
	if st == nil {
		return
	}
	if !st.Enabled {
		fmt.Fprintln(r.Out, "Peer relay:  disabled")
		return
	}
	fmt.Fprintf(r.Out, "Peer relay:  enabled (%s)\n", st.State)
	if st.Endpoint != "" {
		fmt.Fprintf(r.Out, "Endpoint:    %s\n", st.Endpoint)
	}
	if st.Mode != "" {
		fmt.Fprintf(r.Out, "Mode:        %s\n", st.Mode)
	}
	if st.DeviceID != "" {
		fmt.Fprintf(r.Out, "Device ID:   %s\n", st.DeviceID)
	}
	if st.LastSyncAt > 0 {
		fmt.Fprintf(r.Out, "Last synced: %s\n", time.UnixMilli(st.LastSyncAt).Local().Format(time.RFC3339))
	}
	if st.PendingOps > 0 {
		fmt.Fprintf(r.Out, "Pending ops: %d\n", st.PendingOps)
	}
	if st.LastError != "" {
		fmt.Fprintf(r.Out, "Last error:  %s\n", st.LastError)
	}
}

func (r *Runner) printRelayAction(heading string, res *syncfolder.RelayConnectResult) {
	if res == nil {
		return
	}
	if res.Status.Endpoint != "" {
		fmt.Fprintf(r.Out, "%s: %s\n", heading, res.Status.Endpoint)
	} else {
		fmt.Fprintln(r.Out, heading)
	}
	if res.BackupPath != "" {
		fmt.Fprintf(r.Out, "Backup saved: %s\n", res.BackupPath)
	}
	if rep := res.Report; rep != nil {
		fmt.Fprintf(r.Out, "Pushed: %d ops (%d blobs) | Pulled: %d ops (%d blobs)\n",
			rep.PushedOps, rep.BlobsPushed, rep.PulledOps, rep.BlobsPulled)
	}
}
