package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
)

func jsonUnmarshal(raw []byte, dst any) error {
	return json.Unmarshal(raw, dst)
}

func (r *Runner) runGraph(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("graph", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		focus         string
		hops          int
		includeHidden bool
	)
	fs.StringVar(&focus, "focus", "", "Center graph around note ID/prefix/title")
	fs.IntVar(&hops, "hops", 2, "Hops around focus note")
	fs.BoolVar(&includeHidden, "hidden", false, "Include hidden items")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.GetGraph(ctx, focus, hops, includeHidden)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Graph: %d nodes, %d edges\n", len(res.Nodes), len(res.Edges))
	for _, n := range res.Nodes {
		fmt.Fprintf(r.Out, "  [%-10s] deg=%-2d %s (%s)\n", n.Kind, n.Degree, n.Label, n.ID)
	}
	return nil
}

func (r *Runner) runTrash(ctx context.Context, opts GlobalOptions, args []string) error {
	sub := "ls"
	rest := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
		rest = args[1:]
	}
	switch sub {
	case "ls", "list":
		fs := flag.NewFlagSet("trash ls", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var includeHidden bool
		fs.BoolVar(&includeHidden, "hidden", false, "Include hidden items")
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		inv, err := client.ListTrash(ctx, includeHidden)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(inv)
		}
		fmt.Fprintf(r.Out, "Trash (%d total: %d notes, %d folders, %d collections, %d whiteboards)\n",
			inv.Total, len(inv.Notes), len(inv.Folders), len(inv.Collections), len(inv.Whiteboards))
		for _, n := range inv.Notes {
			fmt.Fprintf(r.Out, "  [note] %-8s %s\n", n.ShortID, n.Title)
		}
		for _, f := range inv.Folders {
			fmt.Fprintf(r.Out, "  [dir ] %s (%s)\n", f.Name, f.ID)
		}
		return nil

	case "empty", "purge":
		fs := flag.NewFlagSet("trash empty", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var (
			yes           bool
			includeHidden bool
		)
		fs.BoolVar(&yes, "yes", false, "Confirm permanent deletion")
		fs.BoolVar(&includeHidden, "hidden", false, "Include hidden items")
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if !yes {
			return fmt.Errorf("pass --yes to permanently empty Trash")
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		res, err := client.EmptyTrash(ctx, includeHidden)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(res)
		}
		fmt.Fprintf(r.Out, "Emptied Trash: %v\n", res)
		return nil

	default:
		return fmt.Errorf("unknown trash subcommand %q (expected ls or empty)", sub)
	}
}

func (r *Runner) runTags(ctx context.Context, opts GlobalOptions, args []string) error {
	sub := "ls"
	rest := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
		rest = args[1:]
	}
	switch sub {
	case "ls", "list":
		fs := flag.NewFlagSet("tags ls", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()
		tags, err := client.ListTags(ctx)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(map[string]any{"tags": tags})
		}
		for _, t := range tags {
			fmt.Fprintf(r.Out, "  #%-24s (%d)\n", t.Label, t.Count)
		}
		return nil

	case "rename", "merge":
		fs := flag.NewFlagSet("tags "+sub, flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote tags %s <old-tag> <new-tag>", sub)
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()
		res, err := client.RenameTag(ctx, fs.Arg(0), fs.Arg(1))
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(res)
		}
		fmt.Fprintf(r.Out, "Renamed #%s -> #%s\n", fs.Arg(0), fs.Arg(1))
		return nil

	case "rm", "delete":
		fs := flag.NewFlagSet("tags rm", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: mote tags rm <tag>")
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()
		res, err := client.DeleteTag(ctx, fs.Arg(0))
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(res)
		}
		fmt.Fprintf(r.Out, "Deleted tag #%s\n", fs.Arg(0))
		return nil

	default:
		return fmt.Errorf("unknown tags subcommand %q (expected ls, rename, merge, rm)", sub)
	}
}

func (r *Runner) runBlob(ctx context.Context, opts GlobalOptions, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: mote blob <upload|fetch-url|get> ...")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "upload":
		fs := flag.NewFlagSet("blob upload", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: mote blob upload <file-path>")
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()
		res, err := client.UploadBlobFile(ctx, fs.Arg(0))
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(res)
		}
		fmt.Fprintf(r.Out, "Uploaded blob: %v\n", res["sha256"])
		return nil

	case "fetch-url":
		fs := flag.NewFlagSet("blob fetch-url", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: mote blob fetch-url <url>")
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()
		res, err := client.FetchBlobURL(ctx, fs.Arg(0))
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(res)
		}
		fmt.Fprintf(r.Out, "Fetched blob: %v\n", res["sha256"])
		return nil

	case "get":
		fs := flag.NewFlagSet("blob get", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var outPath string
		fs.StringVar(&outPath, "out", "", "Output file path")
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: mote blob get <sha256> [--out <path>]")
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()
		data, err := client.DownloadBlob(ctx, fs.Arg(0))
		if err != nil {
			return err
		}
		if outPath != "" {
			if err := os.WriteFile(outPath, data, 0o644); err != nil {
				return err
			}
			fmt.Fprintf(r.Out, "Wrote %d bytes to %s\n", len(data), outPath)
			return nil
		}
		_, err = r.Out.Write(data)
		return err

	default:
		return fmt.Errorf("unknown blob subcommand %q (expected upload, fetch-url, get)", sub)
	}
}

func (r *Runner) runConfig(ctx context.Context, opts GlobalOptions, args []string) error {
	sub := "get"
	rest := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
		rest = args[1:]
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	switch sub {
	case "get", "ls":
		fs := flag.NewFlagSet("config get", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		prefs, err := client.GetUIPrefs(ctx)
		if err != nil {
			return err
		}
		if fs.NArg() > 0 {
			k := fs.Arg(0)
			v, ok := prefs[k]
			if !ok {
				return fmt.Errorf("config key %q not found", k)
			}
			if opts.JSONOut {
				return r.writeJSON(map[string]any{k: v})
			}
			fmt.Fprintf(r.Out, "%s = %v\n", k, v)
			return nil
		}
		return r.writeJSON(prefs)

	case "set":
		fs := flag.NewFlagSet("config set", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote config set <key> <json-or-string-value>")
		}
		key := fs.Arg(0)
		rawVal := fs.Arg(1)
		var val any = rawVal
		var parsed any
		if json.Unmarshal([]byte(rawVal), &parsed) == nil {
			val = parsed
		}
		updated, err := client.PatchUIPrefs(ctx, map[string]any{key: val})
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(updated)
		}
		fmt.Fprintf(r.Out, "Set %s = %v\n", key, updated[key])
		return nil

	default:
		return fmt.Errorf("unknown config subcommand %q (expected get or set)", sub)
	}
}

func (r *Runner) runVault(ctx context.Context, opts GlobalOptions, args []string) error {
	sub := "ls"
	rest := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
		rest = args[1:]
	}
	fs := flag.NewFlagSet("vault "+sub, flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
		return err
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.ListVaults(ctx)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Current vault: %v (%v)\n", res["current_name"], res["current"])
	return nil
}

func (r *Runner) runStatus(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	st, err := client.GetWorkspaceStatus(ctx)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(st)
	}
	fmt.Fprintf(r.Out, "Mote Workspace Status\n  Notes: %d | Folders: %d | Collections: %d | Whiteboards: %d | Tags: %d\n  Inbox: %d active, %d stale | Skills: %d | Memory: %d active (%d needs review)\n  Trash: %d | Open Comments: %d\n",
		st.Notes, st.Folders, st.Collections, st.Whiteboards, st.Tags,
		st.InboxActive, st.InboxStale, st.SkillsCount, st.MemoriesActive, st.MemoriesReview,
		st.TrashTotal, st.OpenCommentsTotal)
	return nil
}
