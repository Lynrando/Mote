package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

// --- `mote block` Subcommands ---

func (r *Runner) runBlock(ctx context.Context, opts GlobalOptions, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: mote block <ls|get|append|insert|update|convert|move|rm> [args...]")
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "ls", "list":
		return r.runBlockList(ctx, opts, rest)
	case "get", "show":
		return r.runBlockGet(ctx, opts, rest)
	case "append":
		return r.runBlockInsertOrAppend(ctx, opts, rest, true)
	case "insert", "add":
		return r.runBlockInsertOrAppend(ctx, opts, rest, false)
	case "update", "edit":
		return r.runBlockUpdate(ctx, opts, rest)
	case "convert":
		return r.runBlockConvert(ctx, opts, rest)
	case "move", "mv":
		return r.runBlockMove(ctx, opts, rest)
	case "rm", "delete":
		return r.runBlockDelete(ctx, opts, rest)
	default:
		return fmt.Errorf("unknown block subcommand %q (expected ls, get, append, insert, update, convert, move, or rm)", sub)
	}
}

func (r *Runner) runBlockList(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("block ls", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote block ls <note-ref> [--json]")
	}
	noteRef := strings.Join(fs.Args(), " ")

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.ListNoteBlocks(ctx, noteRef)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	if len(res.Blocks) == 0 {
		fmt.Fprintln(r.Out, "(no blocks)")
		return nil
	}
	r.printBlockTree(res.Blocks, 0)
	return nil
}

func (r *Runner) printBlockTree(blocks []noteops.DocumentBlockDTO, depth int) {
	indent := strings.Repeat("  ", depth)
	for _, b := range blocks {
		summary := strings.TrimSpace(strings.ReplaceAll(b.Text, "\n", " ↵ "))
		if runes := []rune(summary); len(runes) > 72 {
			summary = string(runes[:71]) + "…"
		}
		typeBadge := b.Type
		if lvl, ok := b.Attrs["level"]; ok {
			typeBadge = fmt.Sprintf("%s(h%v)", b.Type, lvl)
		} else if lang, ok := b.Attrs["language"]; ok && lang != "" {
			typeBadge = fmt.Sprintf("%s(%v)", b.Type, lang)
		} else if v, ok := b.Attrs["variant"]; ok && v != "" {
			typeBadge = fmt.Sprintf("%s(%v)", b.Type, v)
		} else if w, ok := b.Attrs["width"]; ok {
			typeBadge = fmt.Sprintf("%s(%v%%)", b.Type, w)
		}
		if summary != "" {
			fmt.Fprintf(r.Out, "%s[%s] %-10s %-20s %s\n", indent, b.Path, b.ID, typeBadge, summary)
		} else {
			fmt.Fprintf(r.Out, "%s[%s] %-10s %s\n", indent, b.Path, b.ID, typeBadge)
		}
		if len(b.Children) > 0 {
			r.printBlockTree(b.Children, depth+1)
		}
	}
}

func (r *Runner) runBlockGet(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("block get", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return fmt.Errorf("usage: mote block get <note-ref> <block-ref> [--json]")
	}
	noteRef := fs.Arg(0)
	blockRef := fs.Arg(1)

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	blk, err := client.GetNoteBlock(ctx, noteRef, blockRef)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(blk)
	}
	fmt.Fprintf(r.Out, "ID:       %s\nPath:     %s\nType:     %s\n", blk.ID, blk.Path, blk.Type)
	if len(blk.Attrs) > 0 {
		fmt.Fprintf(r.Out, "Attrs:    %v\n", blk.Attrs)
	}
	fmt.Fprintln(r.Out, "---")
	fmt.Fprintln(r.Out, blk.Markdown)
	return nil
}

func (r *Runner) runBlockInsertOrAppend(ctx context.Context, opts GlobalOptions, args []string, isAppend bool) error {
	cmdName := "block insert"
	if isAppend {
		cmdName = "block append"
	}
	fs := flag.NewFlagSet(cmdName, flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		targetRef  string
		pos        string
		colIndex   int
		kind       string
		level      int
		lang        string
		code        string
		latex       string
		htmlSrc     string
		contentFlag string
		cols        int
		ratiosRaw   string
		variant     string
		emoji       string
		openStr     string
		checkedStr  string
		colRef      string
		boardRef    string
		title       string
		filePath    string
	)
	fs.StringVar(&targetRef, "target", "", "Target block ID or hierarchical path (e.g. 0, 2.1)")
	fs.StringVar(&pos, "pos", "", "Insertion position (start|end|before|after|inside)")
	fs.IntVar(&colIndex, "col-index", 0, "Target column index when inserting inside a columnList")
	fs.StringVar(&kind, "type", "", "Structured block type (paragraph|heading|toggleHeading|toggleBlock|bulletList|orderedList|taskList|blockquote|callout|codeBlock|mermaid|blockMath|htmlBlock|table|horizontalRule|columnList|moteCollection|moteWhiteboard)")
	fs.IntVar(&level, "level", 0, "Heading or toggleHeading level (1-4)")
	fs.StringVar(&lang, "lang", "", "Code block language (e.g. go, ts, mermaid)")
	fs.StringVar(&code, "code", "", "Code block source")
	fs.StringVar(&latex, "latex", "", "Block math LaTeX expression")
	fs.StringVar(&htmlSrc, "html", "", "Raw HTML content for rendered htmlBlock")
	fs.StringVar(&contentFlag, "content", "", "Block content alias")
	fs.IntVar(&cols, "cols", 0, "Column count (2-4) for multi-column block or table")
	fs.StringVar(&ratiosRaw, "ratios", "", "Comma-separated column ratios (e.g. 0.4,0.6)")
	fs.StringVar(&variant, "variant", "", "Callout variant (info|tip|warn|note)")
	fs.StringVar(&emoji, "emoji", "", "Callout emoji")
	fs.StringVar(&openStr, "open", "", "Toggle initial open state (true|false)")
	fs.StringVar(&checkedStr, "checked", "", "Task item checked state (true|false)")
	fs.StringVar(&colRef, "collection", "", "Collection ID, prefix, or name for embedded collection block")
	fs.StringVar(&boardRef, "board", "", "Whiteboard ID, prefix, or title for embedded whiteboard block")
	fs.StringVar(&title, "title", "", "Optional title/summary for toggle or embedded block")
	fs.StringVar(&filePath, "file", "", "Read Markdown content from file (use '-' for stdin)")

	visited, err := parseBlockFlags(fs, &opts, args)
	if err != nil {
		return err
	}
	if fs.NArg() < 1 {
		if isAppend {
			return fmt.Errorf("usage: mote block append <note-ref> [markdown...] [--type <kind>] [--level N] [--lang ...] [--latex ...] [--html ...] [--content ...] [--cols 2|3] [--collection <ref>] [--board <ref>] [--file <path>] [--json]")
		}
		return fmt.Errorf("usage: mote block insert <note-ref> --target <block-ref> [--pos before|after|inside] [markdown...] [--type <kind>] [--html ...] [--json]")
	}
	noteRef := fs.Arg(0)

	text, err := r.readPositionalOrFileContent(filePath, fs.Args()[1:])
	if err != nil {
		return err
	}
	if visited["content"] && text == "" {
		text = contentFlag
	}

	ratios, err := parseFloatCSV(ratiosRaw)
	if err != nil {
		return err
	}

	effectivePos := strings.TrimSpace(pos)
	if isAppend && effectivePos == "" {
		effectivePos = "end"
	} else if !isAppend && effectivePos == "" {
		if strings.TrimSpace(targetRef) != "" {
			effectivePos = "after"
		} else {
			return fmt.Errorf("--target <block-ref> (or --pos start|end) is required for mote block insert")
		}
	}

	// Infer structured type when convenience flags are used without --type
	inferredKind := strings.TrimSpace(kind)
	if inferredKind == "" {
		switch {
		case strings.TrimSpace(colRef) != "":
			inferredKind = "moteCollection"
		case strings.TrimSpace(boardRef) != "":
			inferredKind = "moteWhiteboard"
		case visited["latex"]:
			inferredKind = "blockMath"
		case visited["html"]:
			inferredKind = "htmlBlock"
		case visited["cols"] || len(ratios) > 0:
			inferredKind = "columnList"
		case visited["lang"] || visited["code"]:
			inferredKind = "codeBlock"
		case visited["variant"] || visited["emoji"]:
			inferredKind = "callout"
		case visited["level"]:
			inferredKind = "heading"
		case visited["checked"]:
			inferredKind = "taskList"
		}
	}

	in := noteops.InsertBlocksInput{
		Position:    effectivePos,
		TargetBlock: targetRef,
	}
	if visited["col-index"] {
		in.ColumnIndex = &colIndex
	}

	if inferredKind != "" {
		spec := noteops.BlockSpecInput{
			Type:         inferredKind,
			Markdown:     text,
			Level:        level,
			Language:     lang,
			Code:         code,
			Latex:        latex,
			HTML:         htmlSrc,
			Columns:      cols,
			Cols:         cols,
			Ratios:       ratios,
			Variant:      variant,
			Emoji:        emoji,
			CollectionID: colRef,
			WhiteboardID: boardRef,
			Title:        title,
		}
		if openStr != "" {
			b, err := strconv.ParseBool(openStr)
			if err != nil {
				return fmt.Errorf("invalid --open value %q: %w", openStr, err)
			}
			spec.Open = &b
		}
		if checkedStr != "" {
			b, err := strconv.ParseBool(checkedStr)
			if err != nil {
				return fmt.Errorf("invalid --checked value %q: %w", checkedStr, err)
			}
			spec.Checked = &b
		}
		in.Blocks = []noteops.BlockSpecInput{spec}
	} else {
		if strings.TrimSpace(text) == "" {
			return fmt.Errorf("block markdown or --type <kind> is required")
		}
		in.Markdown = text
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.InsertNoteBlocks(ctx, noteRef, in)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	verb := "Inserted"
	if isAppend {
		verb = "Appended"
	}
	if res.Block != nil {
		fmt.Fprintf(r.Out, "%s block %s [%s] (%s) in note %s\n", verb, res.Block.ID, res.Block.Path, res.Block.Type, shortID(res.NoteID))
	} else {
		fmt.Fprintf(r.Out, "%s %d blocks in note %s\n", verb, len(res.Inserted), shortID(res.NoteID))
	}
	return nil
}

func (r *Runner) runBlockUpdate(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("block update", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		latex       string
		htmlSrc     string
		contentFlag string
		code        string
		lang        string
		level       int
		openStr     string
		checkedStr  string
		variant     string
		emoji       string
		hue         string
		title       string
		height      int
		ratiosRaw   string
		filePath    string
	)
	fs.StringVar(&latex, "latex", "", "Updated LaTeX expression")
	fs.StringVar(&htmlSrc, "html", "", "Updated HTML source for htmlBlock")
	fs.StringVar(&contentFlag, "content", "", "Updated block content alias")
	fs.StringVar(&code, "code", "", "Updated code block source")
	fs.StringVar(&lang, "lang", "", "Updated code block language")
	fs.IntVar(&level, "level", 0, "Updated heading/toggleHeading level (1-4)")
	fs.StringVar(&openStr, "open", "", "Updated toggle open state (true|false)")
	fs.StringVar(&checkedStr, "checked", "", "Updated task checked state (true|false)")
	fs.StringVar(&variant, "variant", "", "Updated callout variant (info|tip|warn|note)")
	fs.StringVar(&emoji, "emoji", "", "Updated callout emoji")
	fs.StringVar(&hue, "hue", "", "Updated callout hue")
	fs.StringVar(&title, "title", "", "Updated block title/summary")
	fs.IntVar(&height, "height", 0, "Updated embedded whiteboard height")
	fs.StringVar(&ratiosRaw, "ratios", "", "Updated comma-separated column ratios (e.g. 0.4,0.6)")
	fs.StringVar(&filePath, "file", "", "Read replacement Markdown from file (use '-' for stdin)")

	visited, err := parseBlockFlags(fs, &opts, args)
	if err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return fmt.Errorf("usage: mote block update <note-ref> <block-ref> [markdown...] [--latex ...] [--html ...] [--content ...] [--code ...] [--lang ...] [--open true|false] [--checked true|false] [--variant ...] [--emoji ...] [--ratios 0.4,0.6] [--json]")
	}
	noteRef := fs.Arg(0)
	blockRef := fs.Arg(1)

	var (
		text    string
		hasText bool
	)
	if visited["file"] || fs.NArg() > 2 || (r.In != nil && !r.StdinIsTTY) {
		t, err := r.readPositionalOrFileContent(filePath, fs.Args()[2:])
		if err != nil {
			return err
		}
		if visited["file"] || fs.NArg() > 2 || t != "" {
			text = t
			hasText = true
		}
	}

	ratios, err := parseFloatCSV(ratiosRaw)
	if err != nil {
		return err
	}

	in := noteops.UpdateBlockInput{
		Ratios: ratios,
	}
	if hasText {
		in.Markdown = &text
	} else if visited["content"] {
		in.Content = &contentFlag
	}
	if visited["latex"] {
		in.Latex = &latex
	}
	if visited["html"] {
		in.HTML = &htmlSrc
	}
	if visited["code"] {
		in.Code = &code
	}
	if visited["lang"] {
		in.Language = &lang
	}
	if visited["level"] {
		in.Level = &level
	}
	if visited["open"] {
		b, err := strconv.ParseBool(openStr)
		if err != nil {
			return fmt.Errorf("invalid --open value %q: %w", openStr, err)
		}
		in.Open = &b
	}
	if visited["checked"] {
		b, err := strconv.ParseBool(checkedStr)
		if err != nil {
			return fmt.Errorf("invalid --checked value %q: %w", checkedStr, err)
		}
		in.Checked = &b
	}
	if visited["variant"] {
		in.Variant = &variant
	}
	if visited["emoji"] {
		in.Emoji = &emoji
	}
	if visited["hue"] {
		in.Hue = &hue
	}
	if visited["title"] {
		in.Title = &title
	}
	if visited["height"] {
		in.Height = &height
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.UpdateNoteBlock(ctx, noteRef, blockRef, in)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	if res.Block != nil {
		fmt.Fprintf(r.Out, "Updated block %s [%s] (%s)\n", res.Block.ID, res.Block.Path, res.Block.Type)
	} else {
		fmt.Fprintf(r.Out, "Updated block %s in note %s\n", blockRef, shortID(res.NoteID))
	}
	return nil
}

func (r *Runner) runBlockConvert(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("block convert", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		level     int
		variant   string
		emoji     string
		lang      string
		ratiosRaw string
	)
	fs.IntVar(&level, "level", 0, "Optional target heading level (1-4)")
	fs.StringVar(&variant, "variant", "", "Optional target callout variant")
	fs.StringVar(&emoji, "emoji", "", "Optional target callout emoji")
	fs.StringVar(&lang, "lang", "", "Optional target codeBlock language")
	fs.StringVar(&ratiosRaw, "ratios", "", "Optional column ratios (e.g. 0.4,0.6)")

	visited, err := parseBlockFlags(fs, &opts, args)
	if err != nil {
		return err
	}
	if fs.NArg() < 3 {
		return fmt.Errorf("usage: mote block convert <note-ref> <block-ref> <target-kind> [--json]")
	}
	noteRef := fs.Arg(0)
	blockRef := fs.Arg(1)
	targetKind := fs.Arg(2)

	attrs := map[string]any{}
	if visited["level"] {
		attrs["level"] = level
	}
	if visited["variant"] {
		attrs["variant"] = variant
	}
	if visited["emoji"] {
		attrs["emoji"] = emoji
	}
	if visited["lang"] {
		attrs["language"] = lang
	}
	if visited["ratios"] {
		ratios, err := parseFloatCSV(ratiosRaw)
		if err != nil {
			return err
		}
		attrs["ratios"] = ratios
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.ConvertNoteBlock(ctx, noteRef, blockRef, targetKind, attrs)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	if res.Block != nil {
		fmt.Fprintf(r.Out, "Converted block %s [%s] -> %s\n", res.Block.ID, res.Block.Path, res.Block.Type)
	} else {
		fmt.Fprintf(r.Out, "Converted block %s -> %s\n", blockRef, targetKind)
	}
	return nil
}

func (r *Runner) runBlockMove(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("block move", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		targetRef string
		pos       string
	)
	fs.StringVar(&targetRef, "target", "", "Target block ID or hierarchical path")
	fs.StringVar(&pos, "pos", "after", "Move position relative to target (before|after|inside)")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 2 || strings.TrimSpace(targetRef) == "" {
		return fmt.Errorf("usage: mote block move <note-ref> <block-ref> --target <block-ref> [--pos before|after|inside] [--json]")
	}
	noteRef := fs.Arg(0)
	blockRef := fs.Arg(1)

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.MoveNoteBlock(ctx, noteRef, blockRef, targetRef, pos)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	if res.Block != nil {
		fmt.Fprintf(r.Out, "Moved block %s to [%s]\n", res.Block.ID, res.Block.Path)
	} else {
		fmt.Fprintf(r.Out, "Moved block %s %s %s\n", blockRef, pos, targetRef)
	}
	return nil
}

func (r *Runner) runBlockDelete(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("block rm", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return fmt.Errorf("usage: mote block rm <note-ref> <block-ref> [--json]")
	}
	noteRef := fs.Arg(0)
	blockRef := fs.Arg(1)

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.DeleteNoteBlock(ctx, noteRef, blockRef)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Deleted block %s (%d blocks remaining)\n", res.DeletedID, res.BlockCount)
	return nil
}

// --- `mote history` Subcommands ---

func (r *Runner) runHistory(ctx context.Context, opts GlobalOptions, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: mote history <ls|show|restore> <note-ref> [rev-id-or-prefix] [--json]")
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "ls", "list":
		fs := flag.NewFlagSet("history ls", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: mote history ls <note-ref> [--json]")
		}
		noteRef := strings.Join(fs.Args(), " ")

		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		revs, err := client.ListNoteRevisions(ctx, noteRef)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(map[string]any{"revisions": revs})
		}
		if len(revs) == 0 {
			fmt.Fprintln(r.Out, "(no revisions)")
			return nil
		}
		for _, rv := range revs {
			ts := time.UnixMilli(rv.CreatedAt).Local().Format(time.RFC3339)
			title := rv.Title
			if title == "" {
				title = firstNonEmptyLine(rv.Excerpt)
			}
			if title == "" {
				title = "(untitled)"
			}
			fmt.Fprintf(r.Out, "%s  %s  [%-14s]  %s\n", uniqueRevisionShortID(revs, rv.ID), ts, rv.Reason, title)
		}
		return nil

	case "show", "get":
		fs := flag.NewFlagSet("history show", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote history show <note-ref> <rev-id-or-prefix> [--json]")
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		rev, err := client.GetNoteRevision(ctx, fs.Arg(0), fs.Arg(1))
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(rev)
		}
		fmt.Fprintf(r.Out, "Revision:  %s\nNote ID:   %s\nReason:    %s\nCreated:   %s\n",
			rev.ID, rev.NoteID, rev.Reason, time.UnixMilli(rev.CreatedAt).Local().Format(time.RFC3339))
		if rev.Title != "" {
			fmt.Fprintf(r.Out, "Title:     %s\n", rev.Title)
		}
		fmt.Fprintln(r.Out, "---")
		body := rev.Markdown
		if body == "" {
			body = rev.PlainText
		}
		fmt.Fprintln(r.Out, body)
		return nil

	case "restore":
		fs := flag.NewFlagSet("history restore", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote history restore <note-ref> <rev-id-or-prefix> [--json]")
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		note, err := client.RestoreNoteRevision(ctx, fs.Arg(0), fs.Arg(1))
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(note)
		}
		r.printNoteOneLine("Restored", note.NoteSummary)
		return nil

	case "snapshot", "save":
		fs := flag.NewFlagSet("history snapshot", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: mote history snapshot <note-ref> [--json]")
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		rev, err := client.CreateNoteRevision(ctx, strings.Join(fs.Args(), " "))
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(rev)
		}
		fmt.Fprintf(r.Out, "Saved revision %s for note %s\n", rev.ID, rev.NoteID)
		return nil

	default:
		return fmt.Errorf("unknown history subcommand %q (expected ls, show, restore, or snapshot)", sub)
	}
}

// --- `mote folder mv` & `mote folder restore` ---

func (r *Runner) runFolderMove(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("folder mv", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		parent string
		toRoot bool
	)
	fs.StringVar(&parent, "parent", "", "New parent folder path or ID")
	fs.BoolVar(&toRoot, "root", false, "Move folder to workspace root")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 || (strings.TrimSpace(parent) == "" && !toRoot) || (strings.TrimSpace(parent) != "" && toRoot) {
		return fmt.Errorf("usage: mote folder mv <folder-ref> (--parent <folder-ref> | --root) [--json]")
	}
	folderRef := strings.Join(fs.Args(), " ")

	in := noteops.UpdateFolderInput{
		SetParent:  true,
		MoveToRoot: toRoot,
	}
	if !toRoot {
		p := strings.TrimSpace(parent)
		in.Parent = &p
		in.ParentID = &p
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	folder, err := client.UpdateFolder(ctx, folderRef, in)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(folder)
	}
	fmt.Fprintf(r.Out, "Moved folder %s  %s\n", shortID(folder.ID), folder.Path)
	return nil
}

func (r *Runner) runFolderRestore(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("folder restore", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote folder restore <folder-ref> [--json]")
	}
	folderRef := strings.Join(fs.Args(), " ")

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	folder, err := client.RestoreFolder(ctx, folderRef)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(folder)
	}
	fmt.Fprintf(r.Out, "Restored folder %s  %s\n", shortID(folder.ID), folder.Path)
	return nil
}

// --- `mote template show|create|update|rm|use` ---

func (r *Runner) runTemplateShow(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("template show", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote template show <tpl-ref> [--json]")
	}
	tplRef := strings.Join(fs.Args(), " ")

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	tpl, err := client.GetTemplate(ctx, tplRef)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(tpl)
	}
	fmt.Fprintf(r.Out, "ID:        %s\nName:      %s\nScope:     %s\n", tpl.ID, tpl.Name, tpl.Scope)
	if tpl.Icon != "" {
		fmt.Fprintf(r.Out, "Icon:      %s\n", tpl.Icon)
	}
	if tpl.Description != "" {
		fmt.Fprintf(r.Out, "Desc:      %s\n", tpl.Description)
	}
	if tpl.TitlePattern != "" {
		fmt.Fprintf(r.Out, "Pattern:   %s\n", tpl.TitlePattern)
	}
	if len(tpl.Tags) > 0 {
		fmt.Fprintf(r.Out, "Tags:      %s\n", formatTags(tpl.Tags))
	}
	fmt.Fprintln(r.Out, "---")
	fmt.Fprintln(r.Out, tpl.Markdown)
	return nil
}

func (r *Runner) runTemplateCreate(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("template create", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		content      string
		filePath     string
		scope        string
		icon         string
		desc         string
		titlePattern string
		fromNote     string
		tags         csvFlag
	)
	fs.StringVar(&content, "content", "", "Template Markdown body")
	fs.StringVar(&filePath, "file", "", "Read template Markdown body from file (use '-' for stdin)")
	fs.StringVar(&scope, "scope", "any", "Template scope (note|database|any)")
	fs.StringVar(&icon, "icon", "", "Template emoji/icon")
	fs.StringVar(&desc, "desc", "", "Template description")
	fs.StringVar(&titlePattern, "title-pattern", "", "Default title pattern (supports @Today, @Now, @Time, @Weekday)")
	fs.StringVar(&fromNote, "from-note", "", "Clone template from an existing note ID or prefix")
	fs.Var(&tags, "tag", "Comma-separated default tags")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	name := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if name == "" && strings.TrimSpace(fromNote) == "" {
		return fmt.Errorf("usage: mote template create <name> [--content ... | --file ...] [--scope note|database|any] [--icon ...] [--desc ...] [--title-pattern ...] [--json]")
	}

	if filePath != "" {
		body, err := r.readPositionalOrFileContent(filePath, nil)
		if err != nil {
			return err
		}
		content = body
	} else if content == "" {
		if piped, err := r.readPipedInput(); err == nil && piped != "" {
			content = piped
		}
	}

	in := noteops.CreateTemplateInput{
		FromNoteID:   fromNote,
		Name:         name,
		Icon:         icon,
		Description:  desc,
		Scope:        scope,
		TitlePattern: titlePattern,
		Content:      content,
	}
	if len(tags) > 0 {
		tagSlice := []string(tags)
		in.Tags = &tagSlice
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	tpl, err := client.CreateTemplate(ctx, in)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(tpl)
	}
	fmt.Fprintf(r.Out, "Created template %s  %s [%s]\n", shortID(tpl.ID), tpl.Name, tpl.Scope)
	return nil
}

func (r *Runner) runTemplateUpdate(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("template update", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		name         string
		content      string
		filePath     string
		scope        string
		icon         string
		desc         string
		titlePattern string
		tags         csvFlag
	)
	fs.StringVar(&name, "name", "", "Updated template name")
	fs.StringVar(&content, "content", "", "Updated template Markdown body")
	fs.StringVar(&filePath, "file", "", "Read updated Markdown body from file (use '-' for stdin)")
	fs.StringVar(&scope, "scope", "", "Updated scope (note|database|any)")
	fs.StringVar(&icon, "icon", "", "Updated icon")
	fs.StringVar(&desc, "desc", "", "Updated description")
	fs.StringVar(&titlePattern, "title-pattern", "", "Updated title pattern")
	fs.Var(&tags, "tag", "Replacement comma-separated default tags")

	visited, err := parseBlockFlags(fs, &opts, args)
	if err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote template update <tpl-ref> [--name ...] [--content ... | --file ...] [--scope ...] [--icon ...] [--desc ...] [--title-pattern ...] [--json]")
	}
	tplRef := fs.Arg(0)

	in := noteops.UpdateTemplateInput{}
	if visited["name"] {
		in.Name = &name
	}
	if visited["scope"] {
		in.Scope = &scope
	}
	if visited["icon"] {
		in.Icon = &icon
	}
	if visited["desc"] {
		in.Description = &desc
	}
	if visited["title-pattern"] {
		in.TitlePattern = &titlePattern
	}
	if visited["file"] {
		body, err := r.readPositionalOrFileContent(filePath, nil)
		if err != nil {
			return err
		}
		in.Content = &body
	} else if visited["content"] {
		in.Content = &content
	} else if fs.NArg() > 1 {
		joined := strings.Join(fs.Args()[1:], " ")
		in.Content = &joined
	}
	if visited["tag"] {
		tagSlice := []string(tags)
		in.Tags = &tagSlice
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	tpl, err := client.UpdateTemplate(ctx, tplRef, in)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(tpl)
	}
	fmt.Fprintf(r.Out, "Updated template %s  %s [%s]\n", shortID(tpl.ID), tpl.Name, tpl.Scope)
	return nil
}

func (r *Runner) runTemplateDelete(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("template rm", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var permanent bool
	fs.BoolVar(&permanent, "permanent", false, "Permanently delete template")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote template rm <tpl-ref> [--permanent] [--json]")
	}
	tplRef := strings.Join(fs.Args(), " ")

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	id, err := client.DeleteTemplate(ctx, tplRef, permanent)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(map[string]any{"deleted": true, "id": id})
	}
	fmt.Fprintf(r.Out, "Deleted template %s\n", shortID(id))
	return nil
}

func (r *Runner) runTemplateUse(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("template use", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		title  string
		folder string
		inDB   bool
		pin    bool
		tags   csvFlag
	)
	fs.StringVar(&title, "title", "", "Optional note title override")
	fs.StringVar(&folder, "folder", "", "Target folder path or ID")
	fs.BoolVar(&inDB, "db", false, "Instantiate into default Database")
	fs.BoolVar(&pin, "pin", false, "Pin created note")
	fs.Var(&tags, "tag", "Extra comma-separated tags")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote template use <tpl-ref> [--title ...] [--folder ... | --db] [--tag t1,t2] [--pin] [--json]")
	}
	if strings.TrimSpace(folder) != "" && inDB {
		return fmt.Errorf("--folder and --db are mutually exclusive")
	}
	tplRef := strings.Join(fs.Args(), " ")

	target := ""
	if inDB {
		target = "database"
	} else if strings.TrimSpace(folder) != "" {
		target = "note"
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	note, err := client.InstantiateTemplate(ctx, tplRef, noteops.InstantiateTemplateInput{
		Target:    target,
		Folder:    folder,
		Title:     title,
		ExtraTags: tags,
		Pinned:    model.FlexBool(pin),
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(note)
	}
	r.printNoteOneLine("Instantiated", note.NoteSummary)
	return nil
}

// --- Shared CLI Helpers ---

// parseBlockFlags wraps parseSubcommandFlags while keeping Markdown positional strings that begin
// with "- " (task/bullet items), "---" (horizontal rules), or "-1" (last block index) from being
// misinterpreted as CLI flags.
func parseBlockFlags(fs *flag.FlagSet, opts *GlobalOptions, args []string) (map[string]bool, error) {
	bindGlobalFlags(fs, opts)
	var flagPart, mdPosPart []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			mdPosPart = append(mdPosPart, args[i+1:]...)
			break
		}
		if isMarkdownDashPositional(fs, a) {
			mdPosPart = append(mdPosPart, a)
			continue
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			name := strings.TrimLeft(a, "-")
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				flagPart = append(flagPart, a)
				continue
			}
			f := fs.Lookup(name)
			flagPart = append(flagPart, a)
			if f != nil {
				if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
					continue
				}
			}
			if i+1 < len(args) {
				i++
				flagPart = append(flagPart, args[i])
			}
			continue
		}
		mdPosPart = append(mdPosPart, a)
	}
	combined := append(flagPart, "--")
	combined = append(combined, mdPosPart...)
	if err := fs.Parse(combined); err != nil {
		return nil, err
	}
	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})
	if visited["server"] {
		opts.ServerFlagExplicit = true
	}
	if visited["data"] {
		opts.DataFlagExplicit = true
	}
	return visited, nil
}

func isMarkdownDashPositional(fs *flag.FlagSet, arg string) bool {
	if strings.HasPrefix(arg, "- ") || strings.HasPrefix(arg, "-\n") || strings.HasPrefix(arg, "-\t") {
		return true
	}
	if len(arg) >= 3 && strings.Trim(arg, "-") == "" {
		return true
	}
	if arg == "-1" && fs.Lookup("1") == nil {
		return true
	}
	return false
}

func uniqueRevisionShortID(revs []noteops.NoteRevisionSummary, id string) string {
	for _, length := range []int{8, 12, 16, 20, len(id)} {
		if length >= len(id) {
			return id
		}
		prefix := id[:length]
		matches := 0
		for _, r := range revs {
			if strings.HasPrefix(r.ID, prefix) {
				matches++
				if matches > 1 {
					break
				}
			}
		}
		if matches <= 1 {
			return prefix
		}
	}
	return id
}

func (r *Runner) readPositionalOrFileContent(filePath string, posArgs []string) (string, error) {
	switch {
	case filePath == "-":
		raw, err := io.ReadAll(r.In)
		if err != nil {
			return "", fmt.Errorf("read stdin: %w", err)
		}
		return strings.TrimRight(string(raw), "\r\n"), nil
	case filePath != "":
		raw, err := os.ReadFile(filePath)
		if err != nil {
			return "", fmt.Errorf("read file %s: %w", filePath, err)
		}
		return strings.TrimRight(string(raw), "\r\n"), nil
	case len(posArgs) == 1 && posArgs[0] == "-":
		raw, err := io.ReadAll(r.In)
		if err != nil {
			return "", fmt.Errorf("read stdin: %w", err)
		}
		return strings.TrimRight(string(raw), "\r\n"), nil
	case len(posArgs) > 0:
		return strings.Join(posArgs, " "), nil
	default:
		return r.readPipedInput()
	}
}

func parseFloatCSV(raw string) ([]float64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	parts := strings.Split(trimmed, ",")
	out := make([]float64, 0, len(parts))
	for _, p := range parts {
		s := strings.TrimSuffix(strings.TrimSpace(p), "%")
		if s == "" {
			continue
		}
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid numeric ratio %q: %w", p, err)
		}
		out = append(out, v)
	}
	return out, nil
}
