package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

var knownCLIColors = map[string]bool{
	"blue":    true,
	"green":   true,
	"amber":   true,
	"purple":  true,
	"rose":    true,
	"slate":   true,
	"emerald": true,
	"violet":  true,
	"teal":    true,
	"orange":  true,
}

type multiStringFlag []string

func (m *multiStringFlag) String() string { return strings.Join(*m, "; ") }

func (m *multiStringFlag) Set(val string) error {
	if s := strings.TrimSpace(val); s != "" {
		*m = append(*m, s)
	}
	return nil
}

func parseCLIOptionSpecs(specs []string) []noteops.CollectionPropertyOption {
	out := make([]noteops.CollectionPropertyOption, 0, len(specs))
	for _, raw := range specs {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		opt := noteops.CollectionPropertyOption{Label: s}
		if idx := strings.LastIndexByte(s, ':'); idx > 0 {
			candColor := strings.ToLower(strings.TrimSpace(s[idx+1:]))
			if knownCLIColors[candColor] {
				opt.Label = strings.TrimSpace(s[:idx])
				opt.Color = candColor
			}
		}
		if opt.Label != "" {
			out = append(out, opt)
		}
	}
	return out
}

func parseCLIFilterSpecs(specs []string) ([]noteops.CollectionViewFilterRule, error) {
	rules := make([]noteops.CollectionViewFilterRule, 0, len(specs))
	for _, raw := range specs {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		parts := strings.SplitN(s, ":", 3)
		if len(parts) < 2 {
			return nil, fmt.Errorf("invalid --filter %q (expected <prop>:<op>[:<value>])", raw)
		}
		rule := noteops.CollectionViewFilterRule{
			PropID: strings.TrimSpace(parts[0]),
			Op:     strings.TrimSpace(parts[1]),
		}
		if len(parts) == 3 {
			rule.Value = strings.TrimSpace(parts[2])
		}
		rules = append(rules, rule)
	}
	return rules, nil
}

func parseCLISortSpecs(specs []string) ([]noteops.CollectionViewSortRule, error) {
	var rules []noteops.CollectionViewSortRule
	for _, rawGroup := range specs {
		for _, part := range strings.Split(rawGroup, ",") {
			s := strings.TrimSpace(part)
			if s == "" {
				continue
			}
			pieces := strings.SplitN(s, ":", 2)
			prop := strings.TrimSpace(pieces[0])
			if prop == "" {
				return nil, fmt.Errorf("invalid --sort %q (expected <prop>[:asc|desc])", part)
			}
			dir := "asc"
			if len(pieces) == 2 && strings.TrimSpace(pieces[1]) != "" {
				dir = strings.ToLower(strings.TrimSpace(pieces[1]))
				if dir != "asc" && dir != "desc" {
					return nil, fmt.Errorf("invalid sort direction in %q (expected asc or desc)", part)
				}
			}
			rules = append(rules, noteops.CollectionViewSortRule{PropID: prop, Dir: dir})
		}
	}
	return rules, nil
}

func parseCLIKeyValuePairs(pairs []string) (map[string]any, error) {
	out := make(map[string]any, len(pairs))
	for _, raw := range pairs {
		eq := strings.IndexByte(raw, '=')
		if eq <= 0 {
			return nil, fmt.Errorf("invalid property assignment %q (expected <Property>=<Value>)", raw)
		}
		key := strings.TrimSpace(raw[:eq])
		val := strings.TrimSpace(raw[eq+1:])
		if key == "" {
			return nil, fmt.Errorf("invalid property assignment %q (property name cannot be empty)", raw)
		}
		out[key] = val
	}
	return out, nil
}

func (r *Runner) runCollection(ctx context.Context, opts GlobalOptions, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: mote collection <ls|create|show|update|hide|unhide|rm|restore|prop|view|row|template> [args...]")
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "ls", "list":
		return r.runCollectionList(ctx, opts, rest)
	case "create", "new":
		return r.runCollectionCreate(ctx, opts, rest)
	case "show", "get", "info":
		return r.runCollectionShow(ctx, opts, rest)
	case "update", "edit", "rename":
		return r.runCollectionUpdate(ctx, opts, rest)
	case "hide":
		return r.runCollectionHide(ctx, opts, rest, true)
	case "unhide":
		return r.runCollectionHide(ctx, opts, rest, false)
	case "rm", "delete":
		return r.runCollectionDelete(ctx, opts, rest)
	case "restore":
		return r.runCollectionRestore(ctx, opts, rest)
	case "prop", "props", "property", "properties":
		return r.runCollectionProp(ctx, opts, rest)
	case "view", "views":
		return r.runCollectionView(ctx, opts, rest)
	case "row", "rows", "record", "records":
		return r.runCollectionRow(ctx, opts, rest)
	case "template", "templates", "tpl":
		return r.runCollectionTemplate(ctx, opts, rest)
	default:
		return fmt.Errorf("unknown collection subcommand %q (expected ls, create, show, update, hide, unhide, rm, restore, prop, view, row, or template)", sub)
	}
}

func (r *Runner) runCollectionList(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("collection ls", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		includeEmbedded bool
		includeDeleted  bool
		onlyHidden      bool
		excludeHidden   bool
	)
	fs.BoolVar(&includeEmbedded, "include-embedded", false, "Include embedded collections")
	fs.BoolVar(&includeDeleted, "include-deleted", false, "Include soft-deleted collections in Trash")
	fs.BoolVar(&onlyHidden, "hidden", false, "List only hidden collections")
	fs.BoolVar(&excludeHidden, "exclude-hidden", false, "Exclude hidden collections")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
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

	cols, err := client.ListCollections(ctx, includeDeleted, includeEmbedded, vis)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(map[string]any{"collections": cols})
	}
	if len(cols) == 0 {
		fmt.Fprintln(r.Out, "(no collections)")
		return nil
	}
	for _, col := range cols {
		icon := col.Icon
		if icon != "" {
			icon += " "
		}
		var meta []string
		meta = append(meta, fmt.Sprintf("%d records", col.RecordCount))
		meta = append(meta, fmt.Sprintf("%d props", len(col.Properties)))
		meta = append(meta, fmt.Sprintf("%d views", len(col.Views)))
		if col.FolderPath != "" {
			meta = append(meta, "["+col.FolderPath+"]")
		}
		if col.RecordLayout == model.RecordLayoutTopInline {
			meta = append(meta, "[top_inline]")
		}
		if col.IsEmbedded {
			meta = append(meta, "[embedded]")
		}
		if col.EffectiveHidden {
			meta = append(meta, "[hidden]")
		}
		if col.DeletedAt != nil {
			meta = append(meta, "[trash]")
		}
		fmt.Fprintf(r.Out, "%s  %s%s  (%s)\n", col.ShortID, icon, col.Name, strings.Join(meta, ", "))
	}
	return nil
}

func (r *Runner) runCollectionCreate(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("collection create", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		folder      string
		icon        string
		description string
		layout      string
		embedded    bool
		hidden      bool
		template    string
	)
	fs.StringVar(&folder, "folder", "", "Optional target folder path or ID")
	fs.StringVar(&icon, "icon", "", "Optional collection emoji/icon")
	fs.StringVar(&description, "description", "", "Optional collection description")
	fs.StringVar(&layout, "layout", "", "Record page layout (right_details|top_inline)")
	fs.BoolVar(&embedded, "embedded", false, "Mark collection as embedded")
	fs.BoolVar(&hidden, "hidden", false, "Hide the created collection from desktop foreground views")
	fs.StringVar(&template, "template", "", "Optional starter schema template (blank|tasks|reading|tracker|instant)")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote collection create <name> [--folder <ref>] [--icon ...] [--layout right_details|top_inline] [--embedded] [--hidden] [--json]")
	}
	name := strings.TrimSpace(strings.Join(fs.Args(), " "))

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	col, err := client.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name:         name,
		Folder:       folder,
		Icon:         icon,
		Description:  description,
		RecordLayout: layout,
		IsEmbedded:   model.FlexBool(embedded),
		Hidden:       model.FlexBool(hidden),
		Template:     template,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(col)
	}
	loc := "Root"
	if col.FolderPath != "" {
		loc = col.FolderPath
	}
	fmt.Fprintf(r.Out, "Created collection %s [%s]  %s (layout=%s)\n", col.ShortID, loc, col.Name, col.RecordLayout)
	return nil
}

func (r *Runner) runCollectionShow(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("collection show", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote collection show <col-ref> [--json]")
	}
	colRef := strings.TrimSpace(strings.Join(fs.Args(), " "))

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	col, err := client.GetCollection(ctx, colRef)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(col)
	}
	fmt.Fprintf(r.Out, "ID:        %s (%s)\n", col.ID, col.ShortID)
	fmt.Fprintf(r.Out, "Name:      %s\n", col.Name)
	if col.Icon != "" {
		fmt.Fprintf(r.Out, "Icon:      %s\n", col.Icon)
	}
	if col.Description != "" {
		fmt.Fprintf(r.Out, "Desc:      %s\n", col.Description)
	}
	loc := "Root"
	if col.FolderPath != "" {
		loc = col.FolderPath
	}
	fmt.Fprintf(r.Out, "Location:  %s\n", loc)
	fmt.Fprintf(r.Out, "Layout:    %s\n", col.RecordLayout)
	if col.IsEmbedded {
		fmt.Fprintf(r.Out, "Embedded:  yes\n")
	}
	if col.Hidden {
		fmt.Fprintf(r.Out, "Hidden:    yes\n")
	} else if col.EffectiveHidden {
		fmt.Fprintf(r.Out, "Hidden:    inherited\n")
	}
	fmt.Fprintf(r.Out, "Records:   %d\n", col.RecordCount)
	fmt.Fprintf(r.Out, "Created:   %s\n", time.UnixMilli(col.CreatedAt).Local().Format(time.RFC3339))
	if col.DeletedAt != nil {
		fmt.Fprintf(r.Out, "Deleted:   %s\n", time.UnixMilli(*col.DeletedAt).Local().Format(time.RFC3339))
	}
	fmt.Fprintf(r.Out, "\nProperties (%d):\n", len(col.Properties))
	if len(col.Properties) == 0 {
		fmt.Fprintln(r.Out, "  (none)")
	} else {
		for _, p := range col.Properties {
			r.printCollectionPropertyLine("  ", p)
		}
	}
	fmt.Fprintf(r.Out, "\nViews (%d):\n", len(col.Views))
	if len(col.Views) == 0 {
		fmt.Fprintln(r.Out, "  (none)")
	} else {
		for _, v := range col.Views {
			r.printCollectionViewLine("  ", v)
		}
	}
	fmt.Fprintf(r.Out, "\nTemplates (%d):\n", len(col.Templates))
	if len(col.Templates) == 0 {
		fmt.Fprintln(r.Out, "  (none)")
	} else {
		for _, tpl := range col.Templates {
			r.printCollectionTemplateLine("  ", tpl)
		}
	}
	return nil
}

func (r *Runner) runCollectionUpdate(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("collection update", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		name        string
		icon        string
		description string
		folder      string
		toRoot      bool
		layout      string
		embedded    bool
		hidden      bool
		sortOrder   string
	)
	fs.StringVar(&name, "name", "", "New collection name")
	fs.StringVar(&icon, "icon", "", "New collection icon")
	fs.StringVar(&description, "description", "", "New collection description")
	fs.StringVar(&folder, "folder", "", "Move collection to folder path or ID")
	fs.BoolVar(&toRoot, "root", false, "Move collection to workspace root")
	fs.StringVar(&layout, "layout", "", "Record page layout (right_details|top_inline)")
	fs.BoolVar(&embedded, "embedded", false, "Set collection embedded flag")
	fs.BoolVar(&hidden, "hidden", false, "Set collection hidden state (--hidden or --hidden=false)")
	fs.StringVar(&sortOrder, "sort-order", "", "Custom sort order token")

	visited, err := parseSubcommandFlags(fs, &opts, args)
	if err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote collection update <col-ref> [--name ...] [--icon ...] [--folder <ref>|--root] [--layout right_details|top_inline] [--json]")
	}
	if visited["folder"] && toRoot {
		return fmt.Errorf("--folder and --root are mutually exclusive")
	}

	colRef := fs.Arg(0)
	patch := noteops.UpdateDatabaseInput{}
	anyField := false
	if visited["name"] {
		patch.Name = &name
		anyField = true
	} else if fs.NArg() > 1 {
		joined := strings.TrimSpace(strings.Join(fs.Args()[1:], " "))
		patch.Name = &joined
		anyField = true
	}
	if visited["icon"] {
		patch.Icon = &icon
		anyField = true
	}
	if visited["description"] {
		patch.Description = &description
		anyField = true
	}
	if toRoot {
		patch.MoveToRoot = true
		anyField = true
	} else if visited["folder"] {
		patch.Folder = &folder
		anyField = true
	}
	if visited["layout"] {
		patch.RecordLayout = &layout
		anyField = true
	}
	if visited["embedded"] {
		eb := model.FlexBool(embedded)
		patch.IsEmbedded = &eb
		anyField = true
	}
	if visited["hidden"] {
		hb := model.FlexBool(hidden)
		patch.Hidden = &hb
		anyField = true
	}
	if visited["sort-order"] {
		patch.SortOrder = &sortOrder
		anyField = true
	}
	if !anyField {
		return fmt.Errorf("usage: mote collection update <col-ref> [--name ...] [--icon ...] [--folder <ref>|--root] [--layout right_details|top_inline] [--json]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	col, err := client.UpdateCollection(ctx, colRef, patch)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(col)
	}
	fmt.Fprintf(r.Out, "Updated collection %s  %s (layout=%s)\n", col.ShortID, col.Name, col.RecordLayout)
	return nil
}

func (r *Runner) runCollectionHide(ctx context.Context, opts GlobalOptions, args []string, hidden bool) error {
	subName := "collection hide"
	if !hidden {
		subName = "collection unhide"
	}
	fs := flag.NewFlagSet(subName, flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote %s <col-ref> [--json]", subName)
	}
	colRef := strings.TrimSpace(strings.Join(fs.Args(), " "))

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	h := model.FlexBool(hidden)
	col, err := client.UpdateCollection(ctx, colRef, noteops.UpdateDatabaseInput{
		Hidden: &h,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(col)
	}
	verb := "Hidden"
	if !hidden {
		verb = "Unhidden"
	}
	fmt.Fprintf(r.Out, "%s collection %s  %s\n", verb, col.ShortID, col.Name)
	return nil
}

func (r *Runner) runCollectionDelete(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("collection rm", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var permanent bool
	fs.BoolVar(&permanent, "permanent", false, "Permanently delete collection and its records instead of moving to Trash")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote collection rm <col-ref> [--permanent] [--json]")
	}
	colRef := strings.TrimSpace(strings.Join(fs.Args(), " "))

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	col, err := client.DeleteCollection(ctx, colRef, permanent)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		if permanent {
			return r.writeJSON(map[string]any{"deleted": true, "id": col.ID})
		}
		return r.writeJSON(col)
	}
	if permanent {
		fmt.Fprintf(r.Out, "Permanently deleted collection %s\n", shortID(col.ID))
		return nil
	}
	fmt.Fprintf(r.Out, "Deleted collection %s  %s\n", col.ShortID, col.Name)
	return nil
}

func (r *Runner) runCollectionRestore(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("collection restore", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote collection restore <col-ref> [--json]")
	}
	colRef := strings.TrimSpace(strings.Join(fs.Args(), " "))

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	col, err := client.RestoreCollection(ctx, colRef)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(col)
	}
	fmt.Fprintf(r.Out, "Restored collection %s  %s\n", col.ShortID, col.Name)
	return nil
}

// --- Property Subcommands (`mote collection prop ...`) ---

func (r *Runner) printCollectionPropertyLine(indent string, p noteops.CollectionPropertyInfo) {
	extra := ""
	if len(p.Options) > 0 {
		lbls := make([]string, 0, len(p.Options))
		for _, o := range p.Options {
			lbls = append(lbls, o.Label)
		}
		extra = " [" + strings.Join(lbls, ", ") + "]"
	}
	vis := ""
	if p.Visibility != "" && p.Visibility != model.PropVisibilityAlwaysShow {
		vis = " (" + p.Visibility + ")"
	}
	fmt.Fprintf(r.Out, "%s%s  %s  <%s>%s%s\n", indent, p.ShortID, p.Name, p.Type, extra, vis)
}

func (r *Runner) runCollectionProp(ctx context.Context, opts GlobalOptions, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: mote collection prop <ls|add|update|rm> <col-ref> [args...]")
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "ls", "list":
		fs := flag.NewFlagSet("collection prop ls", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: mote collection prop ls <col-ref> [--json]")
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		props, err := client.ListCollectionProperties(ctx, strings.TrimSpace(strings.Join(fs.Args(), " ")))
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(map[string]any{"properties": props})
		}
		if len(props) == 0 {
			fmt.Fprintln(r.Out, "(no properties)")
			return nil
		}
		for _, p := range props {
			r.printCollectionPropertyLine("", p)
		}
		return nil

	case "add", "create":
		fs := flag.NewFlagSet("collection prop add", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var (
			propType   string
			options    csvFlag
			visibility string
		)
		fs.StringVar(&propType, "type", "text", "Property type (text|number|select|multi_select|status|date|checkbox|url|email|phone|created_time|updated_time)")
		fs.Var(&options, "options", "Comma-separated option labels for select/multi_select/status")
		fs.StringVar(&visibility, "visibility", "", "Record visibility (always_show|hide_when_empty|always_hide)")
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote collection prop add <col-ref> <name> --type <type> [--options a,b,c] [--visibility always_show|hide_when_empty|always_hide] [--json]")
		}
		colRef := fs.Arg(0)
		name := strings.TrimSpace(strings.Join(fs.Args()[1:], " "))

		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		prop, err := client.CreateCollectionProperty(ctx, colRef, noteops.CreateCollectionPropertyInput{
			Name:       name,
			Type:       propType,
			Options:    parseCLIOptionSpecs(options),
			Visibility: visibility,
		})
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(prop)
		}
		fmt.Fprintf(r.Out, "Created property ")
		r.printCollectionPropertyLine("", *prop)
		return nil

	case "update", "edit":
		fs := flag.NewFlagSet("collection prop update", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var (
			name       string
			propType   string
			options    csvFlag
			addOptions csvFlag
			visibility string
			sortOrder  string
		)
		fs.StringVar(&name, "name", "", "New property name")
		fs.StringVar(&propType, "type", "", "New property type")
		fs.Var(&options, "options", "Replace options list (comma-separated)")
		fs.Var(&addOptions, "add-options", "Append options to existing list (comma-separated)")
		fs.StringVar(&visibility, "visibility", "", "Record visibility (always_show|hide_when_empty|always_hide)")
		fs.StringVar(&sortOrder, "sort-order", "", "Sort order token")
		visited, err := parseSubcommandFlags(fs, &opts, rest)
		if err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote collection prop update <col-ref> <prop-ref> [--name ...] [--type ...] [--options ...] [--add-options ...] [--visibility ...] [--json]")
		}
		colRef := fs.Arg(0)
		propRef := fs.Arg(1)

		patch := noteops.UpdateCollectionPropertyInput{}
		anyField := false
		if visited["name"] {
			patch.Name = &name
			anyField = true
		}
		if visited["type"] {
			patch.Type = &propType
			anyField = true
		}
		if visited["options"] {
			parsed := parseCLIOptionSpecs(options)
			patch.Options = &parsed
			anyField = true
		}
		if visited["add-options"] {
			patch.AddOptions = parseCLIOptionSpecs(addOptions)
			anyField = true
		}
		if visited["visibility"] {
			patch.Visibility = &visibility
			anyField = true
		}
		if visited["sort-order"] {
			patch.SortOrder = &sortOrder
			anyField = true
		}
		if !anyField {
			return fmt.Errorf("usage: mote collection prop update <col-ref> <prop-ref> [--name ...] [--type ...] [--options ...] [--add-options ...] [--visibility ...] [--json]")
		}

		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		prop, err := client.UpdateCollectionProperty(ctx, colRef, propRef, patch)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(prop)
		}
		fmt.Fprintf(r.Out, "Updated property ")
		r.printCollectionPropertyLine("", *prop)
		return nil

	case "rm", "delete":
		fs := flag.NewFlagSet("collection prop rm", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var permanent bool
		fs.BoolVar(&permanent, "permanent", false, "Permanently delete property and all stored values")
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote collection prop rm <col-ref> <prop-ref> [--permanent] [--json]")
		}
		colRef := fs.Arg(0)
		propRef := strings.TrimSpace(strings.Join(fs.Args()[1:], " "))

		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		res, err := client.DeleteCollectionProperty(ctx, colRef, propRef, permanent)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(res)
		}
		fmt.Fprintf(r.Out, "Deleted property %v\n", res["name"])
		return nil

	default:
		return fmt.Errorf("unknown collection prop subcommand %q (expected ls, add, update, or rm)", sub)
	}
}

// --- View Subcommands (`mote collection view ...`) ---

func (r *Runner) printCollectionViewLine(indent string, v noteops.CollectionViewInfo) {
	var meta []string
	meta = append(meta, v.ViewType)
	if v.GroupBy != "" {
		meta = append(meta, "group_by="+shortID(v.GroupBy))
	}
	if len(v.Filters) > 0 {
		meta = append(meta, fmt.Sprintf("%d filters", len(v.Filters)))
	}
	if len(v.Sorts) > 0 {
		meta = append(meta, fmt.Sprintf("%d sorts", len(v.Sorts)))
	}
	fmt.Fprintf(r.Out, "%s%s  %s  [%s]\n", indent, v.ShortID, v.Name, strings.Join(meta, ", "))
}

func (r *Runner) runCollectionView(ctx context.Context, opts GlobalOptions, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: mote collection view <ls|add|update|duplicate|reorder|rm> <col-ref> [args...]")
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "ls", "list":
		fs := flag.NewFlagSet("collection view ls", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: mote collection view ls <col-ref> [--json]")
		}
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		views, err := client.ListCollectionViews(ctx, strings.TrimSpace(strings.Join(fs.Args(), " ")))
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(map[string]any{"views": views})
		}
		if len(views) == 0 {
			fmt.Fprintln(r.Out, "(no views)")
			return nil
		}
		for _, v := range views {
			r.printCollectionViewLine("", v)
		}
		return nil

	case "add", "create":
		fs := flag.NewFlagSet("collection view add", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var (
			viewType     string
			groupBy      string
			filterMatch  string
			filters      multiStringFlag
			sorts        multiStringFlag
			visibleProps csvFlag
		)
		fs.StringVar(&viewType, "type", "table", "View layout (table|board|gallery|list)")
		fs.StringVar(&groupBy, "group-by", "", "Board group-by property name or ID")
		fs.StringVar(&filterMatch, "match", "", "Filter match mode (and|or)")
		fs.Var(&filters, "filter", "Filter rule <prop>:<op>[:<val>] (repeatable)")
		fs.Var(&sorts, "sort", "Sort rule <prop>[:asc|desc] (repeatable or comma-separated)")
		fs.Var(&visibleProps, "visible-props", "Comma-separated visible property names or IDs")

		visited, err := parseSubcommandFlags(fs, &opts, rest)
		if err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote collection view add <col-ref> <name> [--type table|board|gallery|list] [--group-by <prop>] [--filter <prop:op:val>] [--sort <prop:asc|desc>] [--visible-props p1,p2] [--json]")
		}
		colRef := fs.Arg(0)
		name := strings.TrimSpace(strings.Join(fs.Args()[1:], " "))

		parsedFilters, err := parseCLIFilterSpecs(filters)
		if err != nil {
			return err
		}
		parsedSorts, err := parseCLISortSpecs(sorts)
		if err != nil {
			return err
		}
		in := noteops.CreateCollectionViewInput{
			Name:        name,
			ViewType:    viewType,
			GroupBy:     groupBy,
			FilterMatch: filterMatch,
			Filters:     parsedFilters,
			Sorts:       parsedSorts,
		}
		if visited["visible-props"] {
			vp := []string(visibleProps)
			in.VisibleProps = &vp
		}

		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		v, err := client.CreateCollectionView(ctx, colRef, in)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(v)
		}
		fmt.Fprintf(r.Out, "Created view ")
		r.printCollectionViewLine("", *v)
		return nil

	case "update", "edit":
		fs := flag.NewFlagSet("collection view update", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var (
			name              string
			viewType          string
			groupBy           string
			clearGroupBy      bool
			filterMatch       string
			filters           multiStringFlag
			clearFilters      bool
			sorts             multiStringFlag
			clearSorts        bool
			visibleProps      csvFlag
			clearVisibleProps bool
		)
		fs.StringVar(&name, "name", "", "New view name")
		fs.StringVar(&viewType, "type", "", "View layout (table|board|gallery|list)")
		fs.StringVar(&groupBy, "group-by", "", "Board group-by property name or ID")
		fs.BoolVar(&clearGroupBy, "clear-group-by", false, "Clear group-by property")
		fs.StringVar(&filterMatch, "match", "", "Filter match mode (and|or)")
		fs.Var(&filters, "filter", "Replace filter rules with <prop>:<op>[:<val>] (repeatable)")
		fs.BoolVar(&clearFilters, "clear-filters", false, "Clear all filter rules")
		fs.Var(&sorts, "sort", "Replace sort rules with <prop>[:asc|desc] (repeatable)")
		fs.BoolVar(&clearSorts, "clear-sorts", false, "Clear all sort rules")
		fs.Var(&visibleProps, "visible-props", "Comma-separated visible property names or IDs")
		fs.BoolVar(&clearVisibleProps, "clear-visible-props", false, "Reset visible properties to show all")

		visited, err := parseSubcommandFlags(fs, &opts, rest)
		if err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote collection view update <col-ref> <view-ref> [--name ...] [--type ...] [--group-by ...] [--filter ...] [--clear-filters] [--sort ...] [--clear-sorts] [--visible-props ...] [--json]")
		}
		colRef := fs.Arg(0)
		viewRef := fs.Arg(1)

		patch := noteops.UpdateCollectionViewInput{}
		anyField := false
		if visited["name"] {
			patch.Name = &name
			anyField = true
		}
		if visited["type"] {
			patch.ViewType = &viewType
			anyField = true
		}
		if clearGroupBy {
			patch.ClearGroupBy = true
			anyField = true
		} else if visited["group-by"] {
			patch.GroupBy = &groupBy
			anyField = true
		}
		if visited["match"] {
			patch.FilterMatch = &filterMatch
			anyField = true
		}
		if clearFilters {
			patch.ClearFilters = true
			anyField = true
		} else if visited["filter"] {
			parsedF, err := parseCLIFilterSpecs(filters)
			if err != nil {
				return err
			}
			patch.Filters = &parsedF
			anyField = true
		}
		if clearSorts {
			patch.ClearSorts = true
			anyField = true
		} else if visited["sort"] {
			parsedS, err := parseCLISortSpecs(sorts)
			if err != nil {
				return err
			}
			patch.Sorts = &parsedS
			anyField = true
		}
		if clearVisibleProps {
			emptyRaw := json.RawMessage("[]")
			patch.VisiblePropsJSON = &emptyRaw
			anyField = true
		} else if visited["visible-props"] {
			vp := []string(visibleProps)
			patch.VisibleProps = &vp
			anyField = true
		}
		if !anyField {
			return fmt.Errorf("usage: mote collection view update <col-ref> <view-ref> [--name ...] [--type ...] [--group-by ...] [--filter ...] [--clear-filters] [--sort ...] [--clear-sorts] [--visible-props ...] [--json]")
		}

		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		v, err := client.UpdateCollectionView(ctx, colRef, viewRef, patch)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(v)
		}
		fmt.Fprintf(r.Out, "Updated view ")
		r.printCollectionViewLine("", *v)
		return nil

	case "duplicate", "dup", "copy":
		fs := flag.NewFlagSet("collection view duplicate", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var newName string
		fs.StringVar(&newName, "name", "", "Optional name for duplicated view")
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote collection view duplicate <col-ref> <view-ref> [--name ...] [--json]")
		}
		colRef := fs.Arg(0)
		viewRef := strings.TrimSpace(strings.Join(fs.Args()[1:], " "))

		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		v, err := client.DuplicateCollectionView(ctx, colRef, viewRef, newName)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(v)
		}
		fmt.Fprintf(r.Out, "Duplicated view ")
		r.printCollectionViewLine("", *v)
		return nil

	case "reorder":
		fs := flag.NewFlagSet("collection view reorder", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote collection view reorder <col-ref> <v1,v2,...> [--json]")
		}
		colRef := fs.Arg(0)
		var ordered []string
		for _, arg := range fs.Args()[1:] {
			for _, part := range strings.Split(arg, ",") {
				if p := strings.TrimSpace(part); p != "" {
					ordered = append(ordered, p)
				}
			}
		}

		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		views, err := client.ReorderCollectionViews(ctx, colRef, ordered)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(map[string]any{"views": views})
		}
		fmt.Fprintf(r.Out, "Reordered %d views:\n", len(views))
		for _, v := range views {
			r.printCollectionViewLine("  ", v)
		}
		return nil

	case "rm", "delete":
		fs := flag.NewFlagSet("collection view rm", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var permanent bool
		fs.BoolVar(&permanent, "permanent", false, "Permanently delete view row")
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote collection view rm <col-ref> <view-ref> [--permanent] [--json]")
		}
		colRef := fs.Arg(0)
		viewRef := strings.TrimSpace(strings.Join(fs.Args()[1:], " "))

		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		res, err := client.DeleteCollectionView(ctx, colRef, viewRef, permanent)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(res)
		}
		fmt.Fprintf(r.Out, "Deleted view %v\n", res["name"])
		return nil

	default:
		return fmt.Errorf("unknown collection view subcommand %q (expected ls, add, update, duplicate, reorder, or rm)", sub)
	}
}

// --- Record Subcommands (`mote collection row ...`) ---

func formatRecordPropsInline(props map[string]any) string {
	if len(props) == 0 {
		return ""
	}
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		switch v := props[k].(type) {
		case []any:
			var items []string
			for _, item := range v {
				items = append(items, fmt.Sprint(item))
			}
			parts = append(parts, fmt.Sprintf("%s=[%s]", k, strings.Join(items, ",")))
		case []string:
			parts = append(parts, fmt.Sprintf("%s=[%s]", k, strings.Join(v, ",")))
		default:
			parts = append(parts, fmt.Sprintf("%s=%v", k, v))
		}
	}
	return "  {" + strings.Join(parts, ", ") + "}"
}

func (r *Runner) printCollectionRecordLine(verb string, rec noteops.CollectionRecord) {
	title := strings.TrimSpace(rec.Title)
	if title == "" {
		title = "(untitled)"
	}
	prefix := ""
	if verb != "" {
		prefix = verb + " "
	}
	fmt.Fprintf(r.Out, "%s%s  %s%s\n", prefix, rec.ShortID, title, formatRecordPropsInline(rec.Properties))
}

func (r *Runner) runCollectionRow(ctx context.Context, opts GlobalOptions, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: mote collection row <ls|show|add|set|unset|rm> <col-ref> [args...]")
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "ls", "list":
		fs := flag.NewFlagSet("collection row ls", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var (
			viewRef string
			limit   int
			offset  int
		)
		fs.StringVar(&viewRef, "view", "", "Optional view name or ID to evaluate filters and sorts")
		fs.IntVar(&limit, "limit", 50, "Maximum number of records to return")
		fs.IntVar(&offset, "offset", 0, "Pagination offset")
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: mote collection row ls <col-ref> [--view <view>] [--limit N] [--json]")
		}
		colRef := strings.TrimSpace(strings.Join(fs.Args(), " "))

		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		res, err := client.ListCollectionRecords(ctx, colRef, viewRef, limit, offset)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(res)
		}
		if len(res.Records) == 0 {
			fmt.Fprintln(r.Out, "(no records)")
			return nil
		}
		for _, rec := range res.Records {
			r.printCollectionRecordLine("", rec)
		}
		if res.HasMore {
			fmt.Fprintf(r.Out, "... showing %d of %d (use --limit / --offset for more)\n", len(res.Records), res.Total)
		}
		return nil

	case "show", "get":
		fs := flag.NewFlagSet("collection row show", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote collection row show <col-ref> <row-ref> [--json]")
		}
		colRef := fs.Arg(0)
		rowRef := strings.TrimSpace(strings.Join(fs.Args()[1:], " "))

		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		rec, err := client.GetCollectionRecord(ctx, colRef, rowRef)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(rec)
		}
		fmt.Fprintf(r.Out, "ID:        %s (%s)\n", rec.ID, rec.ShortID)
		fmt.Fprintf(r.Out, "Title:     %s\n", rec.Title)
		if len(rec.Properties) > 0 {
			raw, _ := json.Marshal(rec.Properties)
			fmt.Fprintf(r.Out, "Props:     %s\n", string(raw))
		}
		if strings.TrimSpace(rec.Markdown) != "" {
			fmt.Fprintln(r.Out, "---")
			fmt.Fprintln(r.Out, rec.Markdown)
		}
		return nil

	case "add", "create", "new":
		fs := flag.NewFlagSet("collection row add", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var (
			title    string
			content  string
			filePath string
			pin      bool
			tags     csvFlag
			sets     multiStringFlag
		)
		fs.StringVar(&title, "title", "", "Record title")
		fs.StringVar(&content, "content", "", "Optional Markdown body content")
		fs.StringVar(&filePath, "file", "", "Read Markdown body content from file (use '-' for stdin)")
		fs.BoolVar(&pin, "pin", false, "Pin record")
		fs.Var(&tags, "tag", "Comma-separated tags")
		fs.Var(&sets, "set", "Property assignment <Prop>=<Val> (repeatable)")

		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: mote collection row add <col-ref> --title \"...\" [--set Prop=Val ...] [--content \"...\"] [--json]")
		}
		colRef := fs.Arg(0)
		if strings.TrimSpace(title) == "" && fs.NArg() > 1 {
			title = strings.TrimSpace(strings.Join(fs.Args()[1:], " "))
		}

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
		case content == "":
			piped, err := r.readPipedInput()
			if err != nil {
				return err
			}
			content = piped
		}

		propMap, err := parseCLIKeyValuePairs(sets)
		if err != nil {
			return err
		}

		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		rec, err := client.CreateCollectionRecord(ctx, colRef, noteops.CreateCollectionRecordInput{
			Title:      title,
			Content:    content,
			Pinned:     model.FlexBool(pin),
			Tags:       tags,
			Properties: propMap,
		})
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(rec)
		}
		r.printCollectionRecordLine("Created record", *rec)
		return nil

	case "set", "update":
		fs := flag.NewFlagSet("collection row set", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var (
			title   string
			content string
			sets    multiStringFlag
		)
		fs.StringVar(&title, "title", "", "Optional new record title")
		fs.StringVar(&content, "content", "", "Optional replacement Markdown body")
		fs.Var(&sets, "set", "Property assignment <Prop>=<Val> (repeatable)")

		visited, err := parseSubcommandFlags(fs, &opts, rest)
		if err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote collection row set <col-ref> <row-ref> <prop>=<val> ... [--title ...] [--content ...] [--json]")
		}
		colRef := fs.Arg(0)
		rowRef := fs.Arg(1)
		allPairs := append([]string(nil), sets...)
		allPairs = append(allPairs, fs.Args()[2:]...)

		propMap, err := parseCLIKeyValuePairs(allPairs)
		if err != nil {
			return err
		}
		patch := noteops.UpdateCollectionRecordInput{
			Properties: propMap,
		}
		if visited["title"] {
			patch.Title = &title
		}
		if visited["content"] {
			patch.Content = &content
		}
		if len(patch.Properties) == 0 && patch.Title == nil && patch.Content == nil {
			return fmt.Errorf("usage: mote collection row set <col-ref> <row-ref> <prop>=<val> ... [--title ...] [--content ...] [--json]")
		}

		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		rec, err := client.UpdateCollectionRecord(ctx, colRef, rowRef, patch)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(rec)
		}
		r.printCollectionRecordLine("Updated record", *rec)
		return nil

	case "unset", "clear":
		fs := flag.NewFlagSet("collection row unset", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 3 {
			return fmt.Errorf("usage: mote collection row unset <col-ref> <row-ref> <prop>... [--json]")
		}
		colRef := fs.Arg(0)
		rowRef := fs.Arg(1)
		var unsetProps []string
		for _, arg := range fs.Args()[2:] {
			for _, part := range strings.Split(arg, ",") {
				if p := strings.TrimSpace(part); p != "" {
					unsetProps = append(unsetProps, p)
				}
			}
		}

		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		rec, err := client.UpdateCollectionRecord(ctx, colRef, rowRef, noteops.UpdateCollectionRecordInput{
			UnsetProperties: unsetProps,
		})
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(rec)
		}
		r.printCollectionRecordLine("Updated record", *rec)
		return nil

	case "rm", "delete":
		fs := flag.NewFlagSet("collection row rm", flag.ContinueOnError)
		fs.SetOutput(r.ErrOut)
		var permanent bool
		fs.BoolVar(&permanent, "permanent", false, "Permanently delete record instead of moving to Trash")
		if _, err := parseSubcommandFlags(fs, &opts, rest); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: mote collection row rm <col-ref> <row-ref> [--permanent] [--json]")
		}
		colRef := fs.Arg(0)
		rowRef := strings.TrimSpace(strings.Join(fs.Args()[1:], " "))

		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		defer cleanup()

		rec, err := client.DeleteCollectionRecord(ctx, colRef, rowRef, permanent)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			if permanent {
				return r.writeJSON(map[string]any{"deleted": true, "id": rec.ID})
			}
			return r.writeJSON(rec)
		}
		if permanent {
			fmt.Fprintf(r.Out, "Permanently deleted record %s\n", shortID(rec.ID))
			return nil
		}
		r.printCollectionRecordLine("Deleted record", *rec)
		return nil

	default:
		return fmt.Errorf("unknown collection row subcommand %q (expected ls, show, add, set, unset, or rm)", sub)
	}
}
