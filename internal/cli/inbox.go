package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

func (r *Runner) runInbox(ctx context.Context, opts GlobalOptions, args []string) error {
	if len(args) == 0 {
		return r.runInboxList(ctx, opts, nil)
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "ls", "list":
		return r.runInboxList(ctx, opts, rest)
	case "add", "capture", "new":
		return r.runInboxAdd(ctx, opts, rest)
	case "move", "mv":
		return r.runInboxTriage(ctx, opts, "move", rest)
	case "archive", "stale":
		return r.runInboxTriage(ctx, opts, "archive", rest)
	case "restore", "active":
		return r.runInboxTriage(ctx, opts, "restore_active", rest)
	case "promote", "promote-memory":
		return r.runInboxTriage(ctx, opts, "promote_memory", rest)
	case "trash", "rm":
		return r.runInboxTriage(ctx, opts, "trash", rest)
	case "snooze":
		return r.runInboxSnooze(ctx, opts, rest)
	case "sweep":
		return r.runInboxSweep(ctx, opts, rest)
	case "policy":
		return r.runInboxPolicy(ctx, opts, rest)
	default:
		// Allow `mote inbox --state stale` directly
		if strings.HasPrefix(sub, "-") {
			return r.runInboxList(ctx, opts, args)
		}
		return fmt.Errorf("unknown inbox subcommand %q (expected ls, add, move, snooze, archive, restore, promote, trash, sweep, policy)", sub)
	}
}

func (r *Runner) runInboxList(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("inbox ls", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		state string
		query string
		tag   string
		limit int
	)
	fs.StringVar(&state, "state", "all", "Filter state: active, stale, all")
	fs.StringVar(&query, "q", "", "Filter text query")
	fs.StringVar(&tag, "tag", "", "Filter tag")
	fs.IntVar(&limit, "limit", 50, "Maximum items")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.ListInbox(ctx, noteops.ListInboxInput{
		State: state,
		Query: query,
		Tag:   tag,
		Limit: limit,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Inbox (%d active, %d stale | policy: stale %dd -> trash %dd)\n",
		res.ActiveCount, res.StaleCount, res.Policy.StaleAfterDays, res.Policy.AutoDeleteAfterDays)
	if len(res.Items) == 0 {
		fmt.Fprintln(r.Out, "  (empty — Inbox Zero)")
		return nil
	}
	for _, it := range res.Items {
		ttl := ""
		if it.Exempt {
			ttl = "pinned/exempt"
		} else if it.DaysUntilTrash != nil {
			ttl = fmt.Sprintf("trash in %dd", *it.DaysUntilTrash)
		} else if it.DaysUntilStale != nil {
			ttl = fmt.Sprintf("stale in %dd", *it.DaysUntilStale)
		}
		summary := it.Title
		if summary == "" {
			summary = it.Excerpt
		}
		fmt.Fprintf(r.Out, "  %-8s [%-6s] %-14s %s\n", it.ShortID, it.InboxState, ttl, summary)
	}
	return nil
}

func (r *Runner) runInboxAdd(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("inbox add", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		title  string
		tags   string
		pinned bool
	)
	fs.StringVar(&title, "title", "", "Optional memo title")
	fs.StringVar(&tags, "tag", "", "Comma-separated tags")
	fs.BoolVar(&pinned, "pin", false, "Pin/star memo (exempt from auto-expiration)")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	content := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if content == "" && !r.StdinIsTTY {
		piped, err := r.readPipedInput()
		if err != nil {
			return err
		}
		content = strings.TrimSpace(piped)
	}
	if content == "" && strings.TrimSpace(title) == "" {
		return fmt.Errorf("usage: mote inbox add <text...> [--title ...] [--tag a,b] [--pin]")
	}
	var tagList []string
	if strings.TrimSpace(tags) != "" {
		for _, t := range strings.Split(tags, ",") {
			if clean := strings.TrimSpace(t); clean != "" {
				tagList = append(tagList, clean)
			}
		}
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	created, err := client.CaptureInbox(ctx, noteops.CaptureInboxInput{
		Title:   title,
		Content: content,
		Tags:    tagList,
		Pinned:  pinned,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(created)
	}
	fmt.Fprintf(r.Out, "Captured to Inbox: %s\n", created.ShortID)
	return nil
}

func (r *Runner) runInboxTriage(ctx context.Context, opts GlobalOptions, action string, args []string) error {
	fs := flag.NewFlagSet("inbox "+action, flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		folder     string
		collection string
		title      string
		tags       string
		memKind    string
		memScope   string
		memProj    string
	)
	fs.StringVar(&folder, "folder", "", "Destination folder path or ID")
	fs.StringVar(&collection, "collection", "", "Destination collection name or ID")
	fs.StringVar(&title, "title", "", "Optional new title")
	fs.StringVar(&tags, "tag", "", "Comma-separated tags to add")
	fs.StringVar(&memKind, "kind", "", "Memory kind (when promoting to Memory)")
	fs.StringVar(&memScope, "scope", "", "Memory scope (global|project|temporary)")
	fs.StringVar(&memProj, "project", "", "Memory project name")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote inbox %s <note-id-or-prefix> [flags]", action)
	}
	id := fs.Arg(0)
	var tagList []string
	if strings.TrimSpace(tags) != "" {
		for _, t := range strings.Split(tags, ",") {
			if clean := strings.TrimSpace(t); clean != "" {
				tagList = append(tagList, clean)
			}
		}
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.TriageInboxItem(ctx, id, noteops.TriageInboxInput{
		Action:      action,
		Folder:      folder,
		Collection:  collection,
		Title:       title,
		Tags:        tagList,
		MemoryKind:  memKind,
		MemoryScope: memScope,
		MemoryProj:  memProj,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Inbox %s completed for %s\n", action, res.ShortID)
	return nil
}

func (r *Runner) runInboxSnooze(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("inbox snooze", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var days int
	fs.IntVar(&days, "days", 7, "Days to snooze")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote inbox snooze <note-id-or-prefix> [--days 7]")
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.SnoozeInboxItem(ctx, fs.Arg(0), days)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Snoozed %s (state=%s)\n", res.ShortID, res.InboxState)
	return nil
}

func (r *Runner) runInboxSweep(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("inbox sweep", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var dryRun bool
	fs.BoolVar(&dryRun, "dry-run", false, "Preview transitions without modifying notes")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.SweepInbox(ctx, dryRun)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	prefix := "Sweep"
	if res.DryRun {
		prefix = "Sweep (dry-run)"
	}
	fmt.Fprintf(r.Out, "%s: %d -> stale, %d -> trash (%d exempt skipped)\n",
		prefix, len(res.TransitionedIDs), len(res.TrashedIDs), res.SkippedExempt)
	return nil
}

func (r *Runner) runInboxPolicy(ctx context.Context, opts GlobalOptions, args []string) error {
	sub := "get"
	rest := args
	if len(args) > 0 && (args[0] == "get" || args[0] == "set") {
		sub = args[0]
		rest = args[1:]
	}
	fs := flag.NewFlagSet("inbox policy", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		staleDays        int
		deleteDays       int
		deleteMode       string
		enabled          bool
		quickNoteDefault bool
		exemptFavorites  bool
		resetOnEdit      bool
	)
	fs.IntVar(&staleDays, "stale-days", 0, "Days in Active before moving to Stale (>= 1; cannot be turned off)")
	fs.IntVar(&deleteDays, "delete-days", 0, "Days in Stale before moving to Trash (>= 1; cannot be turned off)")
	fs.StringVar(&deleteMode, "delete-mode", "", "Delete mode: trash | permanent")
	fs.BoolVar(&enabled, "enabled", true, "Automatic lifecycle is always enabled (cannot be disabled)")
	fs.BoolVar(&quickNoteDefault, "quick-note-default", true, "Route Quick Note to Inbox by default")
	fs.BoolVar(&exemptFavorites, "exempt-favorites", true, "Exempt starred/pinned items from auto-expiration")
	fs.BoolVar(&resetOnEdit, "reset-on-edit", true, "Reset lifecycle timer when editing an Inbox item")
	visited, err := parseSubcommandFlags(fs, &opts, rest)
	if err != nil {
		return err
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	pol, err := client.GetInboxPolicy(ctx)
	if err != nil {
		return err
	}
	mutated := sub == "set" || visited["stale-days"] || visited["delete-days"] || visited["delete-mode"] ||
		visited["enabled"] || visited["quick-note-default"] || visited["exempt-favorites"] || visited["reset-on-edit"]
	if mutated {
		if visited["stale-days"] {
			pol.StaleAfterDays = staleDays
		}
		if visited["delete-days"] {
			pol.AutoDeleteAfterDays = deleteDays
		}
		if visited["delete-mode"] {
			pol.DeleteMode = deleteMode
		}
		if visited["enabled"] {
			pol.Enabled = enabled
		}
		if visited["quick-note-default"] {
			pol.QuickNoteDefault = quickNoteDefault
		}
		if visited["exempt-favorites"] {
			pol.ExemptFavorites = exemptFavorites
		}
		if visited["reset-on-edit"] {
			pol.ResetTimerOnEdit = resetOnEdit
		}
		pol, err = client.UpdateInboxPolicy(ctx, *pol)
		if err != nil {
			return err
		}
	}
	if opts.JSONOut {
		return r.writeJSON(pol)
	}
	fmt.Fprintf(r.Out, "Inbox Policy: enabled=%v, quick_note_default=%v, stale_after=%dd, delete_after=%dd (%s), exempt_favorites=%v, reset_on_edit=%v\n",
		pol.Enabled, pol.QuickNoteDefault, pol.StaleAfterDays, pol.AutoDeleteAfterDays, pol.DeleteMode, pol.ExemptFavorites, pol.ResetTimerOnEdit)
	return nil
}
