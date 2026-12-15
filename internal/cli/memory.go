package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

func (r *Runner) runMemory(ctx context.Context, opts GlobalOptions, args []string) error {
	if len(args) == 0 {
		return r.runMemoryList(ctx, opts, nil)
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "ls", "list":
		return r.runMemoryList(ctx, opts, rest)
	case "recall", "search":
		return r.runMemoryRecall(ctx, opts, rest)
	case "add", "remember", "new":
		return r.runMemoryAdd(ctx, opts, rest)
	case "show", "get":
		return r.runMemoryShow(ctx, opts, rest)
	case "update", "edit":
		return r.runMemoryUpdate(ctx, opts, rest)
	case "verify":
		return r.runMemoryVerify(ctx, opts, rest)
	case "supersede":
		return r.runMemorySupersede(ctx, opts, rest)
	case "rm", "delete":
		return r.runMemoryDelete(ctx, opts, rest)
	case "import":
		return r.runMemoryImport(ctx, opts, rest)
	case "export":
		return r.runMemoryExport(ctx, opts, rest)
	case "sync":
		return r.runMemorySync(ctx, opts, rest)
	default:
		if strings.HasPrefix(sub, "-") {
			return r.runMemoryList(ctx, opts, args)
		}
		return fmt.Errorf("unknown memory subcommand %q (expected ls, recall, add, show, update, verify, supersede, rm, import, export, sync)", sub)
	}
}

func (r *Runner) runMemoryList(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("memory ls", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var in noteops.ListMemoriesInput
	fs.StringVar(&in.Kind, "kind", "", "Filter kind")
	fs.StringVar(&in.Scope, "scope", "", "Filter scope")
	fs.StringVar(&in.Project, "project", "", "Filter project")
	fs.StringVar(&in.SourceAgent, "agent", "", "Filter source agent")
	fs.StringVar(&in.Status, "status", "", "Filter status (active|needs_review|superseded|archived)")
	fs.BoolVar(&in.PinnedOnly, "pinned", false, "Only pinned memories")
	fs.StringVar(&in.Query, "q", "", "Search text")
	fs.IntVar(&in.Limit, "limit", 50, "Max results")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.ListMemories(ctx, in)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Agent Memory (%d entries)\n", res.Total)
	for _, m := range res.Items {
		pin := " "
		if m.Pinned {
			pin = "*"
		}
		fmt.Fprintf(r.Out, "%s %-8s [%-10s/%-7s/%-7s] %s\n", pin, m.ShortID, m.Kind, m.Scope, m.SourceAgent, m.Title)
	}
	return nil
}

func (r *Runner) runMemoryRecall(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("memory recall", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var in noteops.RecallMemoriesInput
	fs.StringVar(&in.Project, "project", "", "Project boost context")
	fs.StringVar(&in.Kind, "kind", "", "Optional kind filter")
	fs.IntVar(&in.Limit, "limit", 12, "Max recalled entries")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	in.Query = strings.TrimSpace(strings.Join(fs.Args(), " "))
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.RecallMemories(ctx, in)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	for _, m := range res.Items {
		fmt.Fprintf(r.Out, "%.2f %-8s [%s/%s] %s\n", m.Score, m.ShortID, m.Kind, m.SourceAgent, m.Title)
	}
	return nil
}

func (r *Runner) runMemoryAdd(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("memory add", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		in   noteops.RememberInput
		tags string
	)
	fs.StringVar(&in.Content, "content", "", "Detailed Markdown body")
	fs.StringVar(&in.Kind, "kind", "", "Kind: preference|fact|decision|project|workflow|person|rule (default fact)")
	fs.StringVar(&in.Scope, "scope", "", "Scope: global|project|temporary (default global, or project when --project is set)")
	fs.StringVar(&in.Project, "project", "", "Project name")
	fs.StringVar(&in.SourceAgent, "agent", "", "Source agent: manual|claude|cursor|codex|agy|opencode|other (default manual)")
	fs.StringVar(&in.Status, "status", "", "Status: active|needs_review|superseded|archived (default active)")
	fs.StringVar(&in.Confidence, "confidence", "", "Confidence: high|medium|low (default high)")
	fs.BoolVar(&in.Pinned, "pin", false, "Pin memory")
	fs.BoolVar(&in.ForceNew, "force-new", false, "Create a new entry even if a duplicate memory already exists")
	fs.StringVar(&tags, "tag", "", "Comma-separated tags")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	in.Title = strings.TrimSpace(strings.Join(fs.Args(), " "))
	if in.Title == "" {
		return fmt.Errorf("usage: mote memory add <title> [--content ...] [--kind ...] [--scope ...] [--project ...] [--agent ...] [--pin]")
	}
	if strings.TrimSpace(tags) != "" {
		for _, t := range strings.Split(tags, ",") {
			if clean := strings.TrimSpace(t); clean != "" {
				in.Tags = append(in.Tags, clean)
			}
		}
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	item, err := client.Remember(ctx, in)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(item)
	}
	if item.Deduplicated {
		fmt.Fprintf(r.Out, "Updated existing memory %s: %s\n", item.ShortID, item.Title)
	} else {
		fmt.Fprintf(r.Out, "Remembered %s: %s\n", item.ShortID, item.Title)
	}
	return nil
}

func (r *Runner) runMemoryShow(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("memory show", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote memory show <id-or-prefix>")
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	item, err := client.GetMemory(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(item)
	}
	fmt.Fprintf(r.Out, "%s (%s)\nKind: %s | Scope: %s | Agent: %s | Status: %s | Confidence: %s | Pinned: %v\n\n%s\n",
		item.Title, item.ShortID, item.Kind, item.Scope, item.SourceAgent, item.Status, item.Confidence, item.Pinned, item.Content)
	return nil
}

func (r *Runner) runMemoryUpdate(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("memory update", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		title, content, kind, scope, project, agent, status, confidence, tags string
		pinned                                                                bool
	)
	fs.StringVar(&title, "title", "", "New title")
	fs.StringVar(&content, "content", "", "New content")
	fs.StringVar(&kind, "kind", "", "New kind")
	fs.StringVar(&scope, "scope", "", "New scope")
	fs.StringVar(&project, "project", "", "New project")
	fs.StringVar(&agent, "agent", "", "New source agent")
	fs.StringVar(&status, "status", "", "New status")
	fs.StringVar(&confidence, "confidence", "", "New confidence")
	fs.BoolVar(&pinned, "pin", false, "Set pinned")
	fs.StringVar(&tags, "tag", "", "Replace tags (comma-separated)")
	visited, err := parseSubcommandFlags(fs, &opts, args)
	if err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote memory update <id-or-prefix> [flags]")
	}
	var in noteops.UpdateMemoryInput
	if visited["title"] {
		in.Title = &title
	}
	if visited["content"] {
		in.Content = &content
	}
	if visited["kind"] {
		in.Kind = &kind
	}
	if visited["scope"] {
		in.Scope = &scope
	}
	if visited["project"] {
		in.Project = &project
	}
	if visited["agent"] {
		in.SourceAgent = &agent
	}
	if visited["status"] {
		in.Status = &status
	}
	if visited["confidence"] {
		in.Confidence = &confidence
	}
	if visited["pin"] {
		in.Pinned = &pinned
	}
	if visited["tag"] {
		in.SetTags = true
		for _, t := range strings.Split(tags, ",") {
			if clean := strings.TrimSpace(t); clean != "" {
				in.Tags = append(in.Tags, clean)
			}
		}
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	item, err := client.UpdateMemory(ctx, fs.Arg(0), in)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(item)
	}
	fmt.Fprintf(r.Out, "Updated memory %s\n", item.ShortID)
	return nil
}

func (r *Runner) runMemoryVerify(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("memory verify", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote memory verify <id-or-prefix>")
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	item, err := client.VerifyMemory(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(item)
	}
	fmt.Fprintf(r.Out, "Verified %s (last_verified=%s)\n", item.ShortID, item.LastVerified)
	return nil
}

func (r *Runner) runMemorySupersede(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("memory supersede", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var in noteops.RememberInput
	fs.StringVar(&in.Content, "content", "", "Replacement content")
	fs.StringVar(&in.Kind, "kind", "", "Replacement kind")
	fs.StringVar(&in.Scope, "scope", "", "Replacement scope")
	fs.StringVar(&in.Project, "project", "", "Replacement project")
	fs.StringVar(&in.SourceAgent, "agent", "manual", "Source agent")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return fmt.Errorf("usage: mote memory supersede <old-id> <new-title...> [--content ...]")
	}
	oldID := fs.Arg(0)
	in.Title = strings.TrimSpace(strings.Join(fs.Args()[1:], " "))
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	item, err := client.SupersedeMemory(ctx, oldID, in)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(item)
	}
	fmt.Fprintf(r.Out, "Superseded %s with %s (%s)\n", oldID, item.ShortID, item.Title)
	return nil
}

func (r *Runner) runMemoryDelete(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("memory rm", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var permanent bool
	fs.BoolVar(&permanent, "permanent", false, "Permanently delete instead of moving to Trash")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote memory rm <id-or-prefix> [--permanent]")
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	if err := client.DeleteMemory(ctx, fs.Arg(0), permanent); err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(map[string]any{"deleted": true, "id": fs.Arg(0)})
	}
	fmt.Fprintf(r.Out, "Deleted memory %s\n", fs.Arg(0))
	return nil
}

func (r *Runner) runMemoryImport(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("memory import", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		from       string
		customPath string
		review     bool
		dryRun     bool
	)
	fs.StringVar(&from, "from", "all", "Sources: all, claude, cursor, codex, agy (comma-separated)")
	fs.StringVar(&customPath, "path", "", "Custom file or directory path")
	fs.BoolVar(&review, "needs-review", false, "Mark imported memories as needs_review")
	fs.BoolVar(&dryRun, "dry-run", false, "Preview import without writing")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	var fromList []string
	for _, s := range strings.Split(from, ",") {
		if clean := strings.TrimSpace(s); clean != "" {
			fromList = append(fromList, clean)
		}
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.ImportMemories(ctx, noteops.ImportExternalMemoriesInput{
		From:            fromList,
		CustomPath:      customPath,
		MarkNeedsReview: review,
		DryRun:          dryRun,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Memory Import (dry_run=%v): scanned %d files -> %d imported, %d updated, %d skipped\n",
		res.DryRun, res.ScannedFiles, res.Imported, res.Updated, res.Skipped)
	return nil
}

func (r *Runner) runMemoryExport(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("memory export", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		target     string
		filePath   string
		project    string
		pinnedOnly bool
		dryRun     bool
	)
	fs.StringVar(&target, "target", "", "Target apps: claude, codex, cursor, agy, all (comma-separated)")
	fs.StringVar(&filePath, "file", "", "Explicit target Markdown file path")
	fs.StringVar(&project, "project", "", "Filter to project + global memories")
	fs.BoolVar(&pinnedOnly, "pinned", false, "Export only pinned memories")
	fs.BoolVar(&dryRun, "dry-run", false, "Preview export without modifying files")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	var targets []string
	if strings.TrimSpace(target) != "" {
		for _, t := range strings.Split(target, ",") {
			if clean := strings.TrimSpace(t); clean != "" {
				targets = append(targets, clean)
			}
		}
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.ExportMemories(ctx, noteops.ExportMemoriesInput{
		Targets:    targets,
		FilePath:   filePath,
		Project:    project,
		PinnedOnly: pinnedOnly,
		DryRun:     dryRun,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	for _, rItem := range res.Results {
		fmt.Fprintf(r.Out, "  [%-12s] %-8s %s (%d memories)\n", rItem.Status, rItem.Target, rItem.Path, rItem.Count)
	}
	if len(res.Results) == 0 {
		fmt.Fprintln(r.Out, res.Markdown)
	}
	return nil
}

func (r *Runner) runMemorySync(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("memory sync", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		target     string
		pinnedOnly bool
		dryRun     bool
	)
	fs.StringVar(&target, "target", "all", "Agents to import from and export to")
	fs.BoolVar(&pinnedOnly, "pinned", true, "Export only pinned memories")
	fs.BoolVar(&dryRun, "dry-run", false, "Preview bidirectional sync")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	var list []string
	for _, t := range strings.Split(target, ",") {
		if clean := strings.TrimSpace(t); clean != "" {
			list = append(list, clean)
		}
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	imp, err := client.ImportMemories(ctx, noteops.ImportExternalMemoriesInput{From: list, DryRun: dryRun})
	if err != nil {
		return err
	}
	exp, err := client.ExportMemories(ctx, noteops.ExportMemoriesInput{Targets: list, PinnedOnly: pinnedOnly, DryRun: dryRun})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(map[string]any{"import": imp, "export": exp})
	}
	fmt.Fprintf(r.Out, "Memory Sync: imported=%d updated=%d | exported to %d target(s)\n", imp.Imported, imp.Updated, len(exp.Results))
	return nil
}
