package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/mcp"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/updater"
)

// GlobalOptions holds CLI-wide transport & formatting settings.
type GlobalOptions struct {
	Server             string
	ServerFlagExplicit bool
	ServerEnvExplicit  bool
	Token              string
	DataDir            string
	DataFlagExplicit   bool
	DataEnvExplicit    bool
	Direct             bool
	JSONOut            bool
}

// Runner executes user-facing Mote CLI subcommands against a local/remote Mote HTTP server
// or directly against the local SQLite WAL database in-process when no server is running.
type Runner struct {
	In               io.Reader
	Out              io.Writer
	ErrOut           io.Writer
	StdinIsTTY       bool
	HTTPClient       *http.Client
	DefaultServerURL string
	BuildVersion     string
	CLIOnly          bool
	UpdaterClient    *updater.Client
}

// DefaultRunner builds a Runner wired to os.Stdin / os.Stdout / os.Stderr.
func DefaultRunner() *Runner {
	isTTY := true
	if info, err := os.Stdin.Stat(); err == nil {
		isTTY = (info.Mode() & os.ModeCharDevice) != 0
	}
	return &Runner{
		In:         os.Stdin,
		Out:        os.Stdout,
		ErrOut:     os.Stderr,
		StdinIsTTY: isTTY,
	}
}

// IsCLISubcommand reports whether cmd is a user-facing note/MCP/skill/upgrade CLI subcommand.
func IsCLISubcommand(cmd string) bool {
	switch cmd {
	case "add", "update", "edit", "append", "ls", "show", "backlinks", "link-mention", "search", "mv", "tag", "tags", "pin", "unpin", "hide", "unhide", "note", "rm", "restore", "block", "blocks", "history", "revisions", "folder", "collection", "db", "template", "board", "canvas", "comment", "comments", "export", "export-note", "import", "demo", "seed", "sync", "watch", "open", "mcp", "skill", "skills", "inbox", "lint", "memory", "memories", "graph", "trash", "blob", "blobs", "config", "vault", "vaults", "status", "upgrade", "self-update":
		return true
	default:
		return false
	}
}

func defaultGlobalOptions() GlobalOptions {
	serverEnv := strings.TrimSpace(os.Getenv("MOTE_SERVER"))
	serverURL := serverEnv
	if serverURL == "" {
		serverURL = defaultLocalServerURL
	}

	dataEnv := strings.TrimSpace(os.Getenv("MOTE_DATA_DIR"))
	if dataEnv == "" {
		dataEnv = strings.TrimSpace(os.Getenv("MOTE_DATA"))
	}
	dataDir := dataEnv
	if dataDir == "" {
		if savedDir := config.LoadBootstrapDataDir(); savedDir != "" {
			dataDir = savedDir
		} else {
			dataDir = config.DefaultDataDir()
		}
	}

	return GlobalOptions{
		Server:            serverURL,
		ServerEnvExplicit: serverEnv != "",
		Token:             strings.TrimSpace(os.Getenv("MOTE_TOKEN")),
		DataDir:           dataDir,
		DataEnvExplicit:   dataEnv != "",
	}
}

func bindGlobalFlags(fs *flag.FlagSet, opts *GlobalOptions) {
	fs.StringVar(&opts.Server, "server", opts.Server, "Mote server URL (env: MOTE_SERVER)")
	fs.StringVar(&opts.Token, "token", opts.Token, "Auth bearer token (env: MOTE_TOKEN)")
	fs.StringVar(&opts.DataDir, "data", opts.DataDir, "Local data directory path (env: MOTE_DATA_DIR, default ~/.mote)")
	fs.BoolVar(&opts.Direct, "direct", opts.Direct, "Force direct in-process local SQLite WAL mode (skip HTTP probe)")
	fs.BoolVar(&opts.JSONOut, "json", opts.JSONOut, "Emit machine-readable JSON output")
}

func parseSubcommandFlags(fs *flag.FlagSet, opts *GlobalOptions, args []string) (map[string]bool, error) {
	bindGlobalFlags(fs, opts)
	if err := parseInterspersed(fs, args); err != nil {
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

// Run dispatches a CLI invocation (may contain global flags before or after the subcommand).
func (r *Runner) Run(ctx context.Context, args []string) error {
	opts := defaultGlobalOptions()

	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		a := args[i]
		switch {
		case a == "--json" || a == "-json":
			opts.JSONOut = true
			i++
		case strings.HasPrefix(a, "--json=") || strings.HasPrefix(a, "-json="):
			opts.JSONOut = strings.SplitN(a, "=", 2)[1] == "true"
			i++
		case a == "--direct" || a == "-direct":
			opts.Direct = true
			i++
		case strings.HasPrefix(a, "--direct=") || strings.HasPrefix(a, "-direct="):
			opts.Direct = strings.SplitN(a, "=", 2)[1] == "true"
			i++
		case a == "--server" || a == "-server":
			if i+1 >= len(args) {
				return fmt.Errorf("--server requires a value")
			}
			opts.Server = args[i+1]
			opts.ServerFlagExplicit = true
			i += 2
		case strings.HasPrefix(a, "--server=") || strings.HasPrefix(a, "-server="):
			opts.Server = strings.SplitN(a, "=", 2)[1]
			opts.ServerFlagExplicit = true
			i++
		case a == "--data" || a == "-data":
			if i+1 >= len(args) {
				return fmt.Errorf("--data requires a value")
			}
			opts.DataDir = args[i+1]
			opts.DataFlagExplicit = true
			i += 2
		case strings.HasPrefix(a, "--data=") || strings.HasPrefix(a, "-data="):
			opts.DataDir = strings.SplitN(a, "=", 2)[1]
			opts.DataFlagExplicit = true
			i++
		case a == "--token" || a == "-token":
			if i+1 >= len(args) {
				return fmt.Errorf("--token requires a value")
			}
			opts.Token = args[i+1]
			i += 2
		case strings.HasPrefix(a, "--token=") || strings.HasPrefix(a, "-token="):
			opts.Token = strings.SplitN(a, "=", 2)[1]
			i++
		default:
			return fmt.Errorf("unknown flag %q", a)
		}
	}

	if i >= len(args) {
		return fmt.Errorf("missing subcommand")
	}
	cmd := args[i]
	rest := args[i+1:]

	switch cmd {
	case "add":
		return r.runAdd(ctx, opts, rest)
	case "update", "edit":
		return r.runUpdate(ctx, opts, rest)
	case "append":
		return r.runAppend(ctx, opts, rest)
	case "ls":
		return r.runList(ctx, opts, rest)
	case "show":
		return r.runShow(ctx, opts, rest)
	case "backlinks":
		return r.runBacklinks(ctx, opts, rest)
	case "link-mention":
		return r.runLinkMention(ctx, opts, rest)
	case "search":
		return r.runSearch(ctx, opts, rest)
	case "mv":
		return r.runMove(ctx, opts, rest)
	case "tag":
		return r.runTag(ctx, opts, rest)
	case "pin":
		return r.runPin(ctx, opts, rest, true)
	case "unpin":
		return r.runPin(ctx, opts, rest, false)
	case "hide":
		return r.runHide(ctx, opts, rest, true)
	case "unhide":
		return r.runHide(ctx, opts, rest, false)
	case "note":
		return r.runNoteNamespace(ctx, opts, rest)
	case "rm":
		return r.runDelete(ctx, opts, rest)
	case "restore":
		return r.runRestore(ctx, opts, rest)
	case "block", "blocks":
		return r.runBlock(ctx, opts, rest)
	case "history", "revisions":
		return r.runHistory(ctx, opts, rest)
	case "folder":
		return r.runFolder(ctx, opts, rest)
	case "collection", "db":
		return r.runCollection(ctx, opts, rest)
	case "template":
		return r.runTemplate(ctx, opts, rest)
	case "board", "canvas":
		return r.runBoard(ctx, opts, rest)
	case "comment", "comments":
		return r.runComment(ctx, opts, rest)
	case "export":
		return r.runExport(ctx, opts, rest)
	case "export-note":
		return r.runExportNote(ctx, opts, rest)
	case "import":
		return r.runImport(ctx, opts, rest)
	case "demo", "seed":
		return r.runDemo(ctx, opts, rest)
	case "sync":
		return r.runSync(ctx, opts, rest)
	case "watch":
		return r.runWatch(ctx, opts, rest)
	case "open":
		return r.runOpen(ctx, opts, rest)
	case "mcp":
		return r.runMCP(ctx, opts, rest)
	case "skill", "skills":
		return r.runSkill(ctx, opts, rest)
	case "inbox":
		return r.runInbox(ctx, opts, rest)
	case "lint":
		return r.runLint(ctx, opts, rest)
	case "memory", "memories":
		return r.runMemory(ctx, opts, rest)
	case "graph":
		return r.runGraph(ctx, opts, rest)
	case "trash":
		return r.runTrash(ctx, opts, rest)
	case "tags":
		return r.runTags(ctx, opts, rest)
	case "blob", "blobs":
		return r.runBlob(ctx, opts, rest)
	case "config":
		return r.runConfig(ctx, opts, rest)
	case "vault", "vaults":
		return r.runVault(ctx, opts, rest)
	case "status":
		return r.runStatus(ctx, opts, rest)
	case "upgrade", "self-update":
		return r.runUpgrade(ctx, opts, rest)
	default:
		return fmt.Errorf("unknown subcommand %q", cmd)
	}
}

func (r *Runner) writeJSON(v any) error {
	enc := json.NewEncoder(r.Out)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func (r *Runner) readPipedInput() (string, error) {
	if r.In == nil || r.StdinIsTTY {
		return "", nil
	}
	raw, err := io.ReadAll(r.In)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(raw), "\r\n"), nil
}

// --- Subcommands ---

func (r *Runner) runAdd(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		title    string
		folder   string
		tags     csvFlag
		pin      bool
		hidden   bool
		inDB     bool
		filePath string
		template string
	)
	fs.StringVar(&title, "title", "", "Optional note title")
	fs.StringVar(&folder, "folder", "", "Target folder path or ID")
	fs.Var(&tags, "tag", "Comma-separated tags (repeatable)")
	fs.BoolVar(&pin, "pin", false, "Pin the created note")
	fs.BoolVar(&hidden, "hidden", false, "Hide the created note from desktop foreground views")
	fs.BoolVar(&inDB, "db", false, "Place note in the default Database")
	fs.StringVar(&filePath, "file", "", "Read note content from file (use '-' for stdin)")
	fs.StringVar(&template, "template", "", "Instantiate note from template name or ID")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}

	var content string
	switch {
	case filePath == "-":
		raw, err := io.ReadAll(r.In)
		if err != nil {
			return fmt.Errorf("read stdin: %w", err)
		}
		content = strings.TrimRight(string(raw), "\r\n")
	case filePath != "":
		raw, err := os.ReadFile(filePath)
		if err != nil {
			return fmt.Errorf("read file %s: %w", filePath, err)
		}
		content = strings.TrimRight(string(raw), "\r\n")
	case fs.NArg() > 0:
		content = strings.Join(fs.Args(), " ")
	default:
		piped, err := r.readPipedInput()
		if err != nil {
			return err
		}
		content = piped
	}

	if strings.TrimSpace(template) != "" {
		if strings.TrimSpace(folder) != "" && inDB {
			return fmt.Errorf("--folder and --db are mutually exclusive")
		}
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

		note, err := client.InstantiateTemplate(ctx, template, noteops.InstantiateTemplateInput{
			Target:    target,
			Folder:    folder,
			Title:     title,
			ExtraTags: tags,
			Pinned:    model.FlexBool(pin),
		})
		if err != nil {
			return err
		}
		if strings.TrimSpace(content) != "" {
			note, err = client.AppendNote(ctx, note.ID, content)
			if err != nil {
				return err
			}
		}
		if hidden {
			h := model.FlexBool(true)
			note, err = client.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Hidden: &h})
			if err != nil {
				return err
			}
		}
		if opts.JSONOut {
			return r.writeJSON(note)
		}
		r.printNoteOneLine("Created", note.NoteSummary)
		return nil
	}

	if strings.TrimSpace(title) == "" && strings.TrimSpace(content) == "" {
		return fmt.Errorf("usage: mote add [text...] [--title ...] [--folder <path|id>] [--tag t1,t2] [--pin] [--db] [--file <path>] [--template <name|id>]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	note, err := client.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    title,
		Content:  content,
		Folder:   folder,
		Database: inDB,
		Tags:     tags,
		Pinned:   model.FlexBool(pin),
		Hidden:   model.FlexBool(hidden),
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(note)
	}
	r.printNoteOneLine("Created", note.NoteSummary)
	return nil
}

func (r *Runner) runUpdate(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		title      string
		clearTitle bool
		filePath   string
		hidden     bool
	)
	fs.StringVar(&title, "title", "", "New note title")
	fs.BoolVar(&clearTitle, "clear-title", false, "Clear the note title")
	fs.StringVar(&filePath, "file", "", "Read replacement Markdown body from file (use '-' for stdin)")
	fs.BoolVar(&hidden, "hidden", false, "Set note hidden state (--hidden or --hidden=false)")

	visited, err := parseSubcommandFlags(fs, &opts, args)
	if err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote update <id-prefix> [text...] [--title <title>] [--clear-title] [--file <path>] [--json]")
	}
	if visited["title"] && clearTitle {
		return fmt.Errorf("--title and --clear-title are mutually exclusive")
	}

	idPrefix := fs.Arg(0)
	var (
		content    string
		hasContent bool
	)
	switch {
	case filePath == "-":
		raw, err := io.ReadAll(r.In)
		if err != nil {
			return fmt.Errorf("read stdin: %w", err)
		}
		content = strings.TrimRight(string(raw), "\r\n")
		hasContent = true
	case filePath != "":
		raw, err := os.ReadFile(filePath)
		if err != nil {
			return fmt.Errorf("read file %s: %w", filePath, err)
		}
		content = strings.TrimRight(string(raw), "\r\n")
		hasContent = true
	case fs.NArg() == 2 && fs.Arg(1) == "-":
		raw, err := io.ReadAll(r.In)
		if err != nil {
			return fmt.Errorf("read stdin: %w", err)
		}
		content = strings.TrimRight(string(raw), "\r\n")
		hasContent = true
	case fs.NArg() > 1:
		content = strings.Join(fs.Args()[1:], " ")
		hasContent = true
	default:
		if r.In != nil && !r.StdinIsTTY {
			raw, err := io.ReadAll(r.In)
			if err != nil {
				return fmt.Errorf("read stdin: %w", err)
			}
			if len(raw) > 0 {
				content = strings.TrimRight(string(raw), "\r\n")
				hasContent = true
			}
		}
	}

	patch := noteops.UpdateNoteInput{}
	if clearTitle {
		empty := ""
		patch.Title = &empty
	} else if visited["title"] {
		patch.Title = &title
	}
	if hasContent {
		patch.Content = &content
	}
	if visited["hidden"] {
		h := model.FlexBool(hidden)
		patch.Hidden = &h
	}
	if patch.Title == nil && patch.Content == nil && patch.Hidden == nil {
		return fmt.Errorf("usage: mote update <id-prefix> [text...] [--title <title>] [--clear-title] [--hidden[=false]] [--file <path>] [--json]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	note, err := client.UpdateNote(ctx, idPrefix, patch)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(note)
	}
	r.printNoteOneLine("Updated", note.NoteSummary)
	return nil
}

func (r *Runner) runAppend(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("append", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote append <id-prefix> [text...] [--json]")
	}
	idPrefix := fs.Arg(0)
	var text string
	if fs.NArg() > 1 {
		text = strings.Join(fs.Args()[1:], " ")
	} else {
		piped, err := r.readPipedInput()
		if err != nil {
			return err
		}
		text = piped
	}
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("append text is required (pass positional args or pipe via stdin)")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	note, err := client.AppendNote(ctx, idPrefix, text)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(note)
	}
	r.printNoteOneLine("Appended", note.NoteSummary)
	return nil
}

func (r *Runner) runList(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		inbox         bool
		folder        string
		tag           string
		pinned        bool
		inDB          bool
		trash         bool
		onlyHidden    bool
		excludeHidden bool
		limit         int
		offset        int
	)
	fs.BoolVar(&inbox, "inbox", false, "List root (unfoldered) notes")
	fs.StringVar(&folder, "folder", "", "Filter by folder path or ID")
	fs.StringVar(&tag, "tag", "", "Filter by tag name")
	fs.BoolVar(&pinned, "pinned", false, "List pinned notes")
	fs.BoolVar(&inDB, "db", false, "List Database notes")
	fs.BoolVar(&trash, "trash", false, "List soft-deleted Trash notes")
	fs.BoolVar(&onlyHidden, "hidden", false, "List only hidden notes")
	fs.BoolVar(&excludeHidden, "exclude-hidden", false, "Exclude hidden notes")
	fs.IntVar(&limit, "limit", 20, "Maximum number of notes to return")
	fs.IntVar(&offset, "offset", 0, "Pagination offset")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	vis, err := resolveCLIVisibility(onlyHidden, excludeHidden)
	if err != nil {
		return err
	}

	scope := "all"
	switch {
	case trash:
		scope = "trash"
	case inbox:
		scope = "inbox"
	case inDB:
		scope = "database"
	case pinned:
		scope = "pinned"
	case folder != "":
		scope = "folder"
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.ListOrSearchNotes(ctx, "", scope, folder, tag, limit, offset, vis)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	r.printNoteList(res)
	return nil
}

func (r *Runner) runShow(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote show <id-prefix> [--json]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	note, err := client.GetNote(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(note)
	}
	fmt.Fprintf(r.Out, "ID:        %s\n", note.ID)
	if note.Title != "" {
		fmt.Fprintf(r.Out, "Title:     %s\n", note.Title)
	}
	loc := "Notes"
	if note.DatabaseID != nil {
		if note.DatabaseName != "" {
			loc = "Database (" + note.DatabaseName + ")"
		} else {
			loc = "Database"
		}
	} else if note.FolderPath != "" {
		loc = note.FolderPath
	}
	fmt.Fprintf(r.Out, "Location:  %s\n", loc)
	if note.Pinned {
		fmt.Fprintf(r.Out, "Pinned:    yes\n")
	}
	if note.Hidden {
		fmt.Fprintf(r.Out, "Hidden:    yes\n")
	} else if note.EffectiveHidden {
		fmt.Fprintf(r.Out, "Hidden:    inherited\n")
	}
	if note.DeletedAt != nil {
		fmt.Fprintf(r.Out, "Deleted:   %s\n", time.UnixMilli(*note.DeletedAt).Local().Format(time.RFC3339))
	}
	if len(note.Tags) > 0 {
		fmt.Fprintf(r.Out, "Tags:      %s\n", formatTags(note.Tags))
	}
	fmt.Fprintf(r.Out, "Created:   %s\n", time.UnixMilli(note.CreatedAt).Local().Format(time.RFC3339))
	if len(note.Properties) > 0 {
		raw, _ := json.Marshal(note.Properties)
		fmt.Fprintf(r.Out, "Props:     %s\n", string(raw))
	}
	fmt.Fprintln(r.Out, "---")
	body := note.Markdown
	if body == "" {
		body = note.PlainText
	}
	fmt.Fprintln(r.Out, body)
	if len(note.Backlinks) > 0 {
		fmt.Fprintf(r.Out, "\nBacklinks (%d):\n", len(note.Backlinks))
		for _, b := range note.Backlinks {
			r.printBacklinkItem(b)
		}
	}
	return nil
}

func (r *Runner) runBacklinks(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("backlinks", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		unlinked      bool
		onlyHidden    bool
		excludeHidden bool
	)
	fs.BoolVar(&unlinked, "unlinked", false, "Show unlinked plain-text mentions instead of explicit backlinks")
	fs.BoolVar(&onlyHidden, "hidden", false, "Show only hidden backlinks/mentions")
	fs.BoolVar(&excludeHidden, "exclude-hidden", false, "Exclude hidden backlinks/mentions")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	vis, err := resolveCLIVisibility(onlyHidden, excludeHidden)
	if err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote backlinks <id-prefix> [--unlinked] [--hidden | --exclude-hidden] [--json]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	if unlinked {
		umRes, err := client.GetUnlinkedMentions(ctx, fs.Arg(0), vis)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(umRes)
		}
		if len(umRes.UnlinkedMentions) == 0 {
			fmt.Fprintln(r.Out, "(no unlinked mentions)")
			return nil
		}
		fmt.Fprintf(r.Out, "Unlinked Mentions (%d):\n", len(umRes.UnlinkedMentions))
		for _, m := range umRes.UnlinkedMentions {
			title := strings.TrimSpace(m.SourceTitle)
			if title == "" {
				title = "(untitled)"
			}
			fmt.Fprintf(r.Out, "  %s  %s (x%d)\n", shortID(m.SourceNoteID), title, m.Count)
			if snippet := strings.TrimSpace(m.Context); snippet != "" {
				fmt.Fprintf(r.Out, "            %s\n", snippet)
			}
		}
		return nil
	}

	res, err := client.GetBacklinks(ctx, fs.Arg(0), vis)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	if len(res.Backlinks) == 0 && len(res.Outlinks) == 0 {
		fmt.Fprintln(r.Out, "(no backlinks)")
		return nil
	}
	fmt.Fprintf(r.Out, "Backlinks (%d):\n", len(res.Backlinks))
	if len(res.Backlinks) == 0 {
		fmt.Fprintln(r.Out, "  (none)")
	} else {
		for _, b := range res.Backlinks {
			r.printBacklinkItem(b)
		}
	}
	if len(res.Outlinks) > 0 {
		fmt.Fprintf(r.Out, "\nOutlinks (%d):\n", len(res.Outlinks))
		for _, o := range res.Outlinks {
			idCol := "--------"
			if o.NoteID != "" {
				idCol = shortID(o.NoteID)
			}
			title := strings.TrimSpace(o.Title)
			if title == "" {
				title = "(untitled)"
			}
			var meta []string
			if o.FolderPath != "" {
				meta = append(meta, "["+o.FolderPath+"]")
			}
			if o.Heading != "" {
				meta = append(meta, "#"+o.Heading)
			}
			if !o.Exists {
				meta = append(meta, "(missing)")
			}
			suffix := ""
			if len(meta) > 0 {
				suffix = " " + strings.Join(meta, " ")
			}
			fmt.Fprintf(r.Out, "  %s  %s%s\n", idCol, title, suffix)
		}
	}
	return nil
}

func (r *Runner) runLinkMention(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("link-mention", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return fmt.Errorf("usage: mote link-mention <source-ref> <target-ref> [--json]")
	}
	sourceRef := fs.Arg(0)
	targetRef := fs.Arg(1)

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.LinkUnlinkedMention(ctx, sourceRef, targetRef)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Linked %d mention(s) in %s -> %s\n", res.LinkedCount, shortID(res.SourceNoteID), shortID(res.TargetNoteID))
	return nil
}

func (r *Runner) printBacklinkItem(b noteops.BacklinkItem) {
	title := strings.TrimSpace(b.Title)
	if title == "" {
		title = firstNonEmptyLine(b.Excerpt)
	}
	if title == "" {
		title = "(untitled)"
	}
	if runes := []rune(title); len(runes) > 64 {
		title = string(runes[:63]) + "…"
	}
	var meta []string
	if b.FolderPath != "" {
		meta = append(meta, "["+b.FolderPath+"]")
	}
	if b.Heading != "" {
		meta = append(meta, "#"+b.Heading)
	}
	suffix := ""
	if len(meta) > 0 {
		suffix = " " + strings.Join(meta, " ")
	}
	fmt.Fprintf(r.Out, "  %s  %s%s\n", shortID(b.NoteID), title, suffix)
	if ctx := strings.TrimSpace(b.Context); ctx != "" {
		if runes := []rune(ctx); len(runes) > 100 {
			ctx = string(runes[:99]) + "…"
		}
		fmt.Fprintf(r.Out, "            %s\n", ctx)
	}
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

func (r *Runner) runSearch(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		folder        string
		tag           string
		hybrid        bool
		onlyHidden    bool
		excludeHidden bool
		limit         int
		offset        int
	)
	fs.StringVar(&folder, "folder", "", "Filter by folder path or ID")
	fs.StringVar(&tag, "tag", "", "Filter by tag name")
	fs.BoolVar(&hybrid, "hybrid", false, "Use local hybrid search (OR-term recall + TF-IDF cosine reranking)")
	fs.BoolVar(&onlyHidden, "hidden", false, "Search only hidden notes")
	fs.BoolVar(&excludeHidden, "exclude-hidden", false, "Exclude hidden notes from search")
	fs.IntVar(&limit, "limit", 20, "Maximum number of results")
	fs.IntVar(&offset, "offset", 0, "Pagination offset")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	vis, err := resolveCLIVisibility(onlyHidden, excludeHidden)
	if err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote search <query> [--hybrid] [--folder <path|id>] [--tag <tag>] [--hidden | --exclude-hidden] [--limit 20] [--json]")
	}
	query := strings.Join(fs.Args(), " ")
	mode := ""
	if hybrid {
		mode = noteops.SearchModeHybrid
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.SearchNotesWithMode(ctx, query, mode, "", folder, tag, limit, offset, vis)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	r.printNoteList(res)
	return nil
}

func (r *Runner) runMove(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("mv", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		inbox  bool
		folder string
		inDB   bool
	)
	fs.BoolVar(&inbox, "inbox", false, "Move note to root (unfoldered)")
	fs.StringVar(&folder, "folder", "", "Move note to folder path or ID")
	fs.BoolVar(&inDB, "db", false, "Move note to the default Database")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote mv <id-prefix> [--inbox | --folder <path|id> | --db]")
	}
	targets := 0
	if inbox {
		targets++
	}
	if folder != "" {
		targets++
	}
	if inDB {
		targets++
	}
	if targets != 1 {
		return fmt.Errorf("specify exactly one target: --inbox, --folder <path|id>, or --db")
	}

	patch := noteops.UpdateNoteInput{
		ToInbox:    inbox,
		ToDatabase: inDB,
	}
	if folder != "" {
		patch.Folder = &folder
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	note, err := client.UpdateNote(ctx, fs.Arg(0), patch)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(note)
	}
	r.printNoteOneLine("Moved", note.NoteSummary)
	return nil
}

func (r *Runner) runTag(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("tag", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		addTags csvFlag
		rmTags  csvFlag
	)
	fs.Var(&addTags, "add", "Comma-separated tags to add")
	fs.Var(&rmTags, "rm", "Comma-separated tags to remove")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 || (len(addTags) == 0 && len(rmTags) == 0) {
		return fmt.Errorf("usage: mote tag <id-prefix> [--add t1,t2] [--rm t3]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	note, err := client.UpdateNote(ctx, fs.Arg(0), noteops.UpdateNoteInput{
		AddTags:    addTags,
		RemoveTags: rmTags,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(note)
	}
	r.printNoteOneLine("Tagged", note.NoteSummary)
	return nil
}

func (r *Runner) runPin(ctx context.Context, opts GlobalOptions, args []string, pinned bool) error {
	name := "pin"
	if !pinned {
		name = "unpin"
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote %s <id-prefix>", name)
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	p := model.FlexBool(pinned)
	note, err := client.UpdateNote(ctx, fs.Arg(0), noteops.UpdateNoteInput{Pinned: &p})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(note)
	}
	label := "Pinned"
	if !pinned {
		label = "Unpinned"
	}
	r.printNoteOneLine(label, note.NoteSummary)
	return nil
}

func resolveCLIVisibility(onlyHidden, excludeHidden bool) (noteops.VisibilityFilter, error) {
	if onlyHidden && excludeHidden {
		return "", fmt.Errorf("--hidden and --exclude-hidden are mutually exclusive")
	}
	if onlyHidden {
		return noteops.VisibilityOnlyHidden, nil
	}
	if excludeHidden {
		return noteops.VisibilityExcludeHidden, nil
	}
	return noteops.VisibilityAll, nil
}

func (r *Runner) runHide(ctx context.Context, opts GlobalOptions, args []string, hidden bool) error {
	name := "hide"
	if !hidden {
		name = "unhide"
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote %s <id-prefix> [--json]", name)
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	h := model.FlexBool(hidden)
	note, err := client.UpdateNote(ctx, fs.Arg(0), noteops.UpdateNoteInput{Hidden: &h})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(note)
	}
	label := "Hidden"
	if !hidden {
		label = "Unhidden"
	}
	r.printNoteOneLine(label, note.NoteSummary)
	return nil
}

func (r *Runner) runNoteNamespace(ctx context.Context, opts GlobalOptions, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: mote note <create|ls|show|update|append|mv|tag|pin|unpin|hide|unhide|rm|restore> [args...]")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "create", "add", "new":
		return r.runAdd(ctx, opts, rest)
	case "ls", "list":
		return r.runList(ctx, opts, rest)
	case "show", "get":
		return r.runShow(ctx, opts, rest)
	case "update", "edit":
		return r.runUpdate(ctx, opts, rest)
	case "append":
		return r.runAppend(ctx, opts, rest)
	case "mv", "move":
		return r.runMove(ctx, opts, rest)
	case "tag":
		return r.runTag(ctx, opts, rest)
	case "pin":
		return r.runPin(ctx, opts, rest, true)
	case "unpin":
		return r.runPin(ctx, opts, rest, false)
	case "hide":
		return r.runHide(ctx, opts, rest, true)
	case "unhide":
		return r.runHide(ctx, opts, rest, false)
	case "rm", "delete":
		return r.runDelete(ctx, opts, rest)
	case "restore":
		return r.runRestore(ctx, opts, rest)
	default:
		return fmt.Errorf("unknown note subcommand %q (expected create, ls, show, update, append, mv, tag, pin, unpin, hide, unhide, rm, or restore)", sub)
	}
}

func (r *Runner) runDelete(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("rm", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote rm <id-prefix>")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	note, err := client.DeleteNote(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(note)
	}
	r.printNoteOneLine("Deleted", note.NoteSummary)
	return nil
}

func (r *Runner) runRestore(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote restore <id-prefix>")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	note, err := client.RestoreNote(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(note)
	}
	r.printNoteOneLine("Restored", note.NoteSummary)
	return nil
}

func (r *Runner) runFolder(ctx context.Context, opts GlobalOptions, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: mote folder <ls|create|rename|mv|hide|unhide|rm|restore> [args...]")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "mv", "move":
		return r.runFolderMove(ctx, opts, rest)
	case "restore":
		return r.runFolderRestore(ctx, opts, rest)
	case "hide":
		return r.runFolderHide(ctx, opts, rest, true)
	case "unhide":
		return r.runFolderHide(ctx, opts, rest, false)
	case "ls":
		fs := flag.NewFlagSet("folder ls", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var (
			onlyHidden    bool
			excludeHidden bool
		)
		fs.BoolVar(&onlyHidden, "hidden", false, "List only hidden folders")
		fs.BoolVar(&excludeHidden, "exclude-hidden", false, "Exclude hidden folders")
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		vis, err := resolveCLIVisibility(onlyHidden, excludeHidden)
		if err != nil {
			return err
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		folders, err := client.ListFolders(ctx, vis)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(map[string]any{"folders": folders})
		}
		if len(folders) == 0 {
			fmt.Fprintln(r.Out, "(no folders)")
			return nil
		}
		for _, f := range folders {
			icon := f.Icon
			if icon != "" {
				icon += " "
			}
			extra := ""
			if f.EffectiveHidden {
				extra = " [hidden]"
			}
			fmt.Fprintf(r.Out, "%s  %s%s (%d)%s\n", shortID(f.ID), icon, f.Path, f.NoteCount, extra)
		}
		return nil

	case "create":
		fs := flag.NewFlagSet("folder create", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var (
			parent string
			icon   string
			hidden bool
		)
		fs.StringVar(&parent, "parent", "", "Parent folder path or ID")
		fs.StringVar(&icon, "icon", "", "Optional folder icon/emoji")
		fs.BoolVar(&hidden, "hidden", false, "Hide the created folder from desktop foreground views")
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: mote folder create <name> [--parent <path|id>] [--icon ...] [--hidden]")
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		folder, err := client.CreateFolder(ctx, noteops.CreateFolderInput{
			Name:   strings.Join(fs.Args(), " "),
			Parent: parent,
			Icon:   icon,
			Hidden: model.FlexBool(hidden),
		})
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(folder)
		}
		fmt.Fprintf(r.Out, "Created folder %s  %s\n", shortID(folder.ID), folder.Path)
		return nil

	case "rename":
		fs := flag.NewFlagSet("folder rename", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote folder rename <path|id> <new-name> [--json]")
		}
		ref := fs.Arg(0)
		newName := strings.TrimSpace(strings.Join(fs.Args()[1:], " "))
		if newName == "" {
			return fmt.Errorf("new folder name cannot be empty")
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		folder, err := client.UpdateFolder(ctx, ref, noteops.UpdateFolderInput{
			Name: &newName,
		})
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(folder)
		}
		fmt.Fprintf(r.Out, "Renamed folder %s  %s\n", shortID(folder.ID), folder.Path)
		return nil

	case "rm":
		fs := flag.NewFlagSet("folder rm", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: mote folder rm <path|id>")
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		folder, err := client.DeleteFolder(ctx, strings.Join(fs.Args(), " "))
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(folder)
		}
		fmt.Fprintf(r.Out, "Deleted folder %s  %s\n", shortID(folder.ID), folder.Path)
		return nil

	default:
		return fmt.Errorf("unknown folder subcommand %q (expected ls, create, rename, mv, hide, unhide, rm, or restore)", sub)
	}
}

func (r *Runner) runFolderHide(ctx context.Context, opts GlobalOptions, args []string, hidden bool) error {
	subName := "folder hide"
	if !hidden {
		subName = "folder unhide"
	}
	fs := flag.NewFlagSet(subName, flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote %s <path|id> [--json]", subName)
	}
	ref := strings.Join(fs.Args(), " ")

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	h := model.FlexBool(hidden)
	folder, err := client.UpdateFolder(ctx, ref, noteops.UpdateFolderInput{
		Hidden: &h,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(folder)
	}
	verb := "Hidden"
	if !hidden {
		verb = "Unhidden"
	}
	fmt.Fprintf(r.Out, "%s folder %s  %s\n", verb, shortID(folder.ID), folder.Path)
	return nil
}

func (r *Runner) runTemplate(ctx context.Context, opts GlobalOptions, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: mote template <ls|show|create|update|rm|use> [args...]")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "show", "get":
		return r.runTemplateShow(ctx, opts, rest)
	case "create", "new":
		return r.runTemplateCreate(ctx, opts, rest)
	case "update", "edit":
		return r.runTemplateUpdate(ctx, opts, rest)
	case "rm", "delete":
		return r.runTemplateDelete(ctx, opts, rest)
	case "use", "instantiate":
		return r.runTemplateUse(ctx, opts, rest)
	case "ls":
		fs := flag.NewFlagSet("template ls", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var scope string
		fs.StringVar(&scope, "scope", "", "Filter templates by scope (note|database|any)")
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		templates, err := client.ListTemplates(ctx, scope)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(map[string]any{"templates": templates})
		}
		if len(templates) == 0 {
			fmt.Fprintln(r.Out, "(no templates)")
			return nil
		}
		for _, tpl := range templates {
			icon := tpl.Icon
			if icon != "" {
				icon += " "
			}
			extra := ""
			if tpl.TitlePattern != "" {
				extra = "  " + tpl.TitlePattern
			}
			fmt.Fprintf(r.Out, "%s  %s%s [%s]%s\n", tpl.ID, icon, tpl.Name, tpl.Scope, extra)
		}
		return nil
	default:
		return fmt.Errorf("unknown template subcommand %q (expected ls, show, create, update, rm, or use)", sub)
	}
}

func (r *Runner) runBoard(ctx context.Context, opts GlobalOptions, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: mote board <ls|new|show|rename|mv|pin|unpin|hide|unhide|svg|from-mermaid|to-mermaid|clear|element|attach|detach|rm|restore> [args...]")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "rename":
		return r.runBoardRename(ctx, opts, rest)
	case "mv", "move":
		return r.runBoardMove(ctx, opts, rest)
	case "pin":
		return r.runBoardPin(ctx, opts, rest, true)
	case "unpin":
		return r.runBoardPin(ctx, opts, rest, false)
	case "hide":
		return r.runBoardHide(ctx, opts, rest, true)
	case "unhide":
		return r.runBoardHide(ctx, opts, rest, false)
	case "svg":
		return r.runBoardSVG(ctx, opts, rest)
	case "from-mermaid":
		return r.runBoardFromMermaid(ctx, opts, rest)
	case "to-mermaid":
		return r.runBoardToMermaid(ctx, opts, rest)
	case "clear":
		return r.runBoardClear(ctx, opts, rest)
	case "element", "elements", "el":
		return r.runBoardElement(ctx, opts, rest)
	case "ls":
		fs := flag.NewFlagSet("board ls", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var (
			includeEmbedded bool
			includeDeleted  bool
			onlyHidden      bool
			excludeHidden   bool
		)
		fs.BoolVar(&includeEmbedded, "include-embedded", false, "Include whiteboards embedded inside notes")
		fs.BoolVar(&includeDeleted, "include-deleted", false, "Include soft-deleted whiteboards in Trash")
		fs.BoolVar(&onlyHidden, "hidden", false, "List only hidden whiteboards")
		fs.BoolVar(&excludeHidden, "exclude-hidden", false, "Exclude hidden whiteboards")
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		vis, err := resolveCLIVisibility(onlyHidden, excludeHidden)
		if err != nil {
			return err
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		boards, err := client.ListWhiteboards(ctx, includeDeleted, includeEmbedded, vis)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(map[string]any{"whiteboards": boards})
		}
		if len(boards) == 0 {
			fmt.Fprintln(r.Out, "(no whiteboards)")
			return nil
		}
		for _, wb := range boards {
			pinMark := " "
			if wb.Pinned {
				pinMark = "*"
			}
			title := strings.TrimSpace(wb.Title)
			if title == "" {
				title = "(untitled)"
			}
			extra := fmt.Sprintf("(%d elements)", wb.ElementCount)
			if wb.IsEmbedded {
				extra += " [embedded]"
			}
			if wb.EffectiveHidden {
				extra += " [hidden]"
			}
			if wb.DeletedAt != nil {
				extra += " [trash]"
			}
			fmt.Fprintf(r.Out, "%s %s  %s  %s\n", pinMark, shortID(wb.ID), title, extra)
		}
		return nil

	case "new":
		fs := flag.NewFlagSet("board new", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var (
			folder   string
			pin      bool
			hidden   bool
			embedded bool
		)
		fs.StringVar(&folder, "folder", "", "Target folder path or ID")
		fs.BoolVar(&pin, "pin", false, "Pin the created whiteboard")
		fs.BoolVar(&hidden, "hidden", false, "Hide the created whiteboard from desktop foreground views")
		fs.BoolVar(&embedded, "embedded", false, "Mark whiteboard as embedded")
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: mote board new <title> [--folder <ref>] [--hidden] [--json]")
		}
		title := strings.TrimSpace(strings.Join(fs.Args(), " "))
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		wb, err := client.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
			Title:      title,
			Folder:     folder,
			Pinned:     model.FlexBool(pin),
			Hidden:     model.FlexBool(hidden),
			IsEmbedded: model.FlexBool(embedded),
		})
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(wb)
		}
		display := wb.Title
		if display == "" {
			display = "(untitled)"
		}
		fmt.Fprintf(r.Out, "Created whiteboard %s  %s\n", shortID(wb.ID), display)
		return nil

	case "show":
		fs := flag.NewFlagSet("board show", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: mote board show <id> [--json]")
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		wb, err := client.GetWhiteboard(ctx, fs.Arg(0))
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(wb)
		}
		fmt.Fprintf(r.Out, "ID:        %s\n", wb.ID)
		title := wb.Title
		if title == "" {
			title = "(untitled)"
		}
		fmt.Fprintf(r.Out, "Title:     %s\n", title)
		if wb.FolderID != nil {
			fmt.Fprintf(r.Out, "FolderID:  %s\n", *wb.FolderID)
		}
		if wb.Pinned {
			fmt.Fprintf(r.Out, "Pinned:    yes\n")
		}
		if wb.Hidden {
			fmt.Fprintf(r.Out, "Hidden:    yes\n")
		} else if wb.EffectiveHidden {
			fmt.Fprintf(r.Out, "Hidden:    inherited\n")
		}
		if wb.IsEmbedded {
			fmt.Fprintf(r.Out, "Embedded:  yes\n")
		}
		fmt.Fprintf(r.Out, "Elements:  %d\n", wb.ElementCount)
		if len(wb.AttachedNoteIDs) > 0 {
			fmt.Fprintf(r.Out, "Attached:  %d notes\n", len(wb.AttachedNoteIDs))
		}
		fmt.Fprintf(r.Out, "Created:   %s\n", time.UnixMilli(wb.CreatedAt).Local().Format(time.RFC3339))
		fmt.Fprintf(r.Out, "Updated:   %s\n", time.UnixMilli(wb.UpdatedAt).Local().Format(time.RFC3339))
		if wb.DeletedAt != nil {
			fmt.Fprintf(r.Out, "Deleted:   %s\n", time.UnixMilli(*wb.DeletedAt).Local().Format(time.RFC3339))
		}
		return nil

	case "attach":
		fs := flag.NewFlagSet("board attach", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var (
			posX float64
			posY float64
			mode string
		)
		fs.Float64Var(&posX, "x", 0, "Optional canvas X coordinate")
		fs.Float64Var(&posY, "y", 0, "Optional canvas Y coordinate")
		fs.StringVar(&mode, "mode", "", "Card display mode (compact|expanded)")
		visited, err := parseSubcommandFlags(fs, &opts, rest)
		if err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote board attach <board-id-prefix> <note-id-prefix> [--x N] [--y N] [--mode compact|expanded] [--json]")
		}
		boardRef := fs.Arg(0)
		noteRef := fs.Arg(1)

		in := noteops.AttachNoteToWhiteboardInput{
			NoteID: noteRef,
		}
		if visited["x"] {
			in.X = &posX
		}
		if visited["y"] {
			in.Y = &posY
		}
		if visited["mode"] {
			in.DisplayMode = mode
		}

		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		wb, err := client.AttachNoteToWhiteboard(ctx, boardRef, in)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(wb)
		}
		fmt.Fprintf(r.Out, "Attached note %s to whiteboard %s (%d elements)\n", shortID(noteRef), shortID(wb.ID), wb.ElementCount)
		return nil

	case "detach":
		fs := flag.NewFlagSet("board detach", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote board detach <board-id-prefix> <note-id-prefix> [--json]")
		}
		boardRef := fs.Arg(0)
		noteRef := fs.Arg(1)

		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		wb, err := client.DetachNoteFromWhiteboard(ctx, boardRef, noteRef)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(wb)
		}
		fmt.Fprintf(r.Out, "Detached note %s from whiteboard %s (%d elements)\n", shortID(noteRef), shortID(wb.ID), wb.ElementCount)
		return nil

	case "rm":
		fs := flag.NewFlagSet("board rm", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var permanent bool
		fs.BoolVar(&permanent, "permanent", false, "Permanently delete the whiteboard instead of moving to Trash")
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: mote board rm <id> [--permanent] [--json]")
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		wb, err := client.DeleteWhiteboard(ctx, fs.Arg(0), permanent)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			if permanent {
				return r.writeJSON(map[string]any{"deleted": true, "id": wb.ID})
			}
			return r.writeJSON(wb)
		}
		if permanent {
			fmt.Fprintf(r.Out, "Permanently deleted whiteboard %s\n", shortID(wb.ID))
			return nil
		}
		display := wb.Title
		if display == "" {
			display = "(untitled)"
		}
		fmt.Fprintf(r.Out, "Deleted whiteboard %s  %s\n", shortID(wb.ID), display)
		return nil

	case "restore":
		fs := flag.NewFlagSet("board restore", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: mote board restore <id> [--json]")
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		wb, err := client.RestoreWhiteboard(ctx, fs.Arg(0))
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(wb)
		}
		display := wb.Title
		if display == "" {
			display = "(untitled)"
		}
		fmt.Fprintf(r.Out, "Restored whiteboard %s  %s\n", shortID(wb.ID), display)
		return nil

	default:
		return fmt.Errorf("unknown board subcommand %q (expected ls, new, show, rename, mv, pin, unpin, hide, unhide, svg, clear, element, attach, detach, rm, or restore)", sub)
	}
}

func (r *Runner) runExport(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		outPath      string
		includeTrash bool
	)
	fs.StringVar(&outPath, "out", "", "Destination .zip archive path")
	fs.BoolVar(&includeTrash, "include-trash", false, "Include soft-deleted notes in Trash/")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if strings.TrimSpace(outPath) == "" {
		return fmt.Errorf("usage: mote export --out <backup.zip> [--include-trash]")
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := ExportZip(ctx, client, outPath, includeTrash)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Exported %d notes and %d attachments to %s\n", res.NoteCount, res.BlobCount, res.OutPath)
	return nil
}

func (r *Runner) runImport(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var folder string
	fs.StringVar(&folder, "folder", "", "Optional target folder path or ID")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote import <path-to-md-or-dir-or-zip> [--folder <target>] [--json]")
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := ImportPath(ctx, client, fs.Arg(0), folder)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Imported %d notes, %d folders, %d images, %d links resolved\n",
		res.NotesCreated, res.FoldersCreated, res.BlobsCreated, res.LinksResolved)
	return nil
}

func (r *Runner) runMCP(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}

	switch resolveTransportMode(opts) {
	case transportStrictHTTP:
		return mcp.RunStdioBridge(ctx, mcp.StdioConfig{
			ServerURL:  opts.Server,
			Token:      opts.Token,
			HTTPClient: r.HTTPClient,
		}, r.In, r.Out, r.ErrOut)

	case transportDirectLocal:
		engine, cleanup, err := openDirectMCPEngine(ctx, opts.DataDir)
		if err != nil {
			return err
		}
		defer cleanup()
		return mcp.RunStdioDirect(ctx, engine, r.In, r.Out, r.ErrOut)

	default:
		dataDir := opts.DataDir
		allowDefaultFallback := !opts.DataFlagExplicit
		return mcp.RunStdioAuto(ctx, mcp.StdioAutoConfig{
			ResolveServerURL: func(probeCtx context.Context) (string, bool) {
				return r.probeLocalServer(probeCtx, dataDir, allowDefaultFallback)
			},
			OpenDirectEngine: func(openCtx context.Context) (*mcp.Engine, func(), error) {
				return openDirectMCPEngine(openCtx, dataDir)
			},
			Token:      opts.Token,
			HTTPClient: newAutoMCPHTTPClient(r.HTTPClient),
		}, r.In, r.Out, r.ErrOut)
	}
}

// --- Output & flag parsing helpers ---

func (r *Runner) printNoteList(res *noteops.NoteListResult) {
	if len(res.Notes) == 0 {
		fmt.Fprintln(r.Out, "(no notes)")
		return
	}
	for _, n := range res.Notes {
		pinMark := " "
		if n.Pinned {
			pinMark = "*"
		}
		summary := n.Title
		if summary == "" {
			summary = n.Excerpt
		}
		if summary == "" {
			summary = "(empty)"
		}
		if runes := []rune(summary); len(runes) > 72 {
			summary = string(runes[:71]) + "…"
		}
		var metaParts []string
		if n.DatabaseID != nil {
			metaParts = append(metaParts, "[db]")
		} else if n.FolderPath != "" {
			metaParts = append(metaParts, "["+n.FolderPath+"]")
		}
		if n.EffectiveHidden {
			metaParts = append(metaParts, "[hidden]")
		}
		if len(n.Tags) > 0 {
			metaParts = append(metaParts, formatTags(n.Tags))
		}
		meta := ""
		if len(metaParts) > 0 {
			meta = "  " + strings.Join(metaParts, " ")
		}
		fmt.Fprintf(r.Out, "%s %s  %s%s\n", pinMark, n.ShortID, summary, meta)
	}
	if res.HasMore {
		fmt.Fprintf(r.Out, "... showing %d of %d (use --limit / --offset for more)\n", len(res.Notes), res.Total)
	}
}

func (r *Runner) printNoteOneLine(verb string, n noteops.NoteSummary) {
	summary := n.Title
	if summary == "" {
		summary = n.Excerpt
	}
	if runes := []rune(summary); len(runes) > 60 {
		summary = string(runes[:59]) + "…"
	}
	loc := "Notes"
	if n.DatabaseID != nil {
		loc = "Database"
	} else if n.FolderPath != "" {
		loc = n.FolderPath
	}
	tags := ""
	if n.EffectiveHidden {
		tags += " [hidden]"
	}
	if len(n.Tags) > 0 {
		tags += " " + formatTags(n.Tags)
	}
	fmt.Fprintf(r.Out, "%s %s [%s]%s  %s\n", verb, n.ShortID, loc, tags, summary)
}

func formatTags(tags []string) string {
	out := make([]string, len(tags))
	for i, t := range tags {
		out[i] = "#" + t
	}
	return strings.Join(out, " ")
}

type csvFlag []string

func (c *csvFlag) String() string { return strings.Join(*c, ",") }

func (c *csvFlag) Set(val string) error {
	for _, part := range strings.Split(val, ",") {
		p := strings.TrimSpace(part)
		if p != "" {
			*c = append(*c, p)
		}
	}
	return nil
}

// parseInterspersed parses flags appearing before OR after positional arguments (GNU style).
func parseInterspersed(fs *flag.FlagSet, args []string) error {
	var flagArgs, posArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			posArgs = append(posArgs, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			name := strings.TrimLeft(a, "-")
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				flagArgs = append(flagArgs, a)
				continue
			}
			f := fs.Lookup(name)
			flagArgs = append(flagArgs, a)
			if f != nil {
				if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
					continue
				}
			}
			if i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
			continue
		}
		posArgs = append(posArgs, a)
	}
	reordered := append(flagArgs, posArgs...)
	return fs.Parse(reordered)
}
