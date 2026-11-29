package cli

import (
	"context"
	"flag"
	"fmt"
	"sort"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func (r *Runner) printCollectionTemplateLine(prefix string, tpl model.Template) {
	icon := strings.TrimSpace(tpl.Icon)
	if icon != "" {
		icon += " "
	}
	var meta []string
	if tpl.IsDefault {
		meta = append(meta, "[default]")
	}
	if strings.TrimSpace(tpl.TitlePattern) != "" {
		meta = append(meta, "pattern="+tpl.TitlePattern)
	}
	if len(tpl.Properties) > 0 {
		meta = append(meta, fmt.Sprintf("%d props", len(tpl.Properties)))
	}
	extra := ""
	if len(meta) > 0 {
		extra = "  (" + strings.Join(meta, ", ") + ")"
	}
	fmt.Fprintf(r.Out, "%s%s  %s%s%s\n", prefix, shortID(tpl.ID), icon, tpl.Name, extra)
}

func (r *Runner) runCollectionTemplate(ctx context.Context, opts GlobalOptions, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: mote collection template <ls|create|get|update|duplicate|set-default|rm|new> <col-ref> [args...]")
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "ls", "list":
		return r.runCollectionTemplateList(ctx, opts, rest)
	case "get", "show":
		return r.runCollectionTemplateGet(ctx, opts, rest)
	case "create", "add":
		return r.runCollectionTemplateCreate(ctx, opts, rest)
	case "update", "edit":
		return r.runCollectionTemplateUpdate(ctx, opts, rest)
	case "duplicate", "dup":
		return r.runCollectionTemplateDuplicate(ctx, opts, rest)
	case "set-default", "default":
		return r.runCollectionTemplateSetDefault(ctx, opts, rest)
	case "rm", "delete":
		return r.runCollectionTemplateDelete(ctx, opts, rest)
	case "new", "use", "instantiate":
		return r.runCollectionTemplateInstantiate(ctx, opts, rest)
	default:
		return fmt.Errorf("unknown collection template subcommand %q (expected ls, create, get, update, duplicate, set-default, rm, or new)", sub)
	}
}

func (r *Runner) runCollectionTemplateList(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("collection template ls", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote collection template ls <col-ref> [--json]")
	}
	colRef := strings.TrimSpace(strings.Join(fs.Args(), " "))

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	tpls, err := client.ListCollectionTemplates(ctx, colRef)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(map[string]any{"templates": tpls})
	}
	if len(tpls) == 0 {
		fmt.Fprintln(r.Out, "(no templates)")
		return nil
	}
	for _, tpl := range tpls {
		r.printCollectionTemplateLine("", tpl)
	}
	return nil
}

func (r *Runner) runCollectionTemplateGet(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("collection template get", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return fmt.Errorf("usage: mote collection template get <col-ref> <tpl-ref> [--json]")
	}
	colRef := fs.Arg(0)
	tplRef := strings.TrimSpace(strings.Join(fs.Args()[1:], " "))

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	tpl, err := client.GetCollectionTemplate(ctx, colRef, tplRef)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(tpl)
	}
	fmt.Fprintf(r.Out, "ID:        %s\nName:      %s\nDefault:   %v\n", tpl.ID, tpl.Name, tpl.IsDefault)
	if tpl.Icon != "" {
		fmt.Fprintf(r.Out, "Icon:      %s\n", tpl.Icon)
	}
	if tpl.Description != "" {
		fmt.Fprintf(r.Out, "Desc:      %s\n", tpl.Description)
	}
	if tpl.TitlePattern != "" {
		fmt.Fprintf(r.Out, "Pattern:   %s\n", tpl.TitlePattern)
	}
	if len(tpl.ResolvedProperties) > 0 {
		keys := make([]string, 0, len(tpl.ResolvedProperties))
		for k := range tpl.ResolvedProperties {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Fprintln(r.Out, "Properties:")
		for _, k := range keys {
			fmt.Fprintf(r.Out, "  %s: %v\n", k, tpl.ResolvedProperties[k])
		}
	}
	fmt.Fprintln(r.Out, "---")
	fmt.Fprintln(r.Out, tpl.Markdown)
	return nil
}

func (r *Runner) runCollectionTemplateCreate(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("collection template create", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		titlePattern string
		icon         string
		desc         string
		content      string
		filePath     string
		fromNote     string
		isDefault    bool
		props        multiStringFlag
	)
	fs.StringVar(&titlePattern, "title-pattern", "", "Title pattern supporting {{date}}, {{time}}, {{datetime}}, {{weekday}}")
	fs.StringVar(&icon, "icon", "", "Template emoji/icon")
	fs.StringVar(&desc, "desc", "", "Template description")
	fs.StringVar(&content, "content", "", "Template Markdown body")
	fs.StringVar(&filePath, "file", "", "Read template Markdown body from file (use '-' for stdin)")
	fs.StringVar(&fromNote, "from-note", "", "Clone template from an existing record/note ID, prefix, or title")
	fs.BoolVar(&isDefault, "default", false, "Set this template as the Collection's default template")
	fs.Var(&props, "prop", "Pre-filled property value (<Property>=<Value>, repeatable)")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 || (fs.NArg() < 2 && strings.TrimSpace(fromNote) == "") {
		return fmt.Errorf("usage: mote collection template create <col-ref> <name> [--title-pattern ...] [--icon ...] [--content ... | --file ...] [--prop Key=Val ...] [--from-note <ref>] [--default] [--json]")
	}
	colRef := fs.Arg(0)
	name := ""
	if fs.NArg() >= 2 {
		name = strings.TrimSpace(strings.Join(fs.Args()[1:], " "))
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

	propMap, err := parseCLIKeyValuePairs(props)
	if err != nil {
		return err
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	tpl, err := client.CreateCollectionTemplate(ctx, colRef, noteops.CreateCollectionTemplateInput{
		FromNoteID:     fromNote,
		Name:           name,
		Icon:           icon,
		Description:    desc,
		TitlePattern:   titlePattern,
		Content:        content,
		PropertyValues: propMap,
		IsDefault:      isDefault,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(tpl)
	}
	fmt.Fprintf(r.Out, "Created template ")
	r.printCollectionTemplateLine("", tpl.Template)
	return nil
}

func (r *Runner) runCollectionTemplateUpdate(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("collection template update", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		name         string
		titlePattern string
		icon         string
		desc         string
		content      string
		filePath     string
		isDefault    bool
		noDefault    bool
		props        multiStringFlag
		unsets       multiStringFlag
	)
	fs.StringVar(&name, "name", "", "Updated template name")
	fs.StringVar(&titlePattern, "title-pattern", "", "Updated title pattern")
	fs.StringVar(&icon, "icon", "", "Updated emoji/icon")
	fs.StringVar(&desc, "desc", "", "Updated description")
	fs.StringVar(&content, "content", "", "Updated Markdown body")
	fs.StringVar(&filePath, "file", "", "Read updated Markdown body from file (use '-' for stdin)")
	fs.BoolVar(&isDefault, "default", false, "Set as Collection default template")
	fs.BoolVar(&noDefault, "no-default", false, "Unset as Collection default template")
	fs.Var(&props, "prop", "Set/update pre-filled property (<Property>=<Value>, repeatable)")
	fs.Var(&unsets, "unset", "Remove pre-filled property (<Property>, repeatable)")

	visited, err := parseSubcommandFlags(fs, &opts, args)
	if err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return fmt.Errorf("usage: mote collection template update <col-ref> <tpl-ref> [--name ...] [--title-pattern ...] [--icon ...] [--content ...] [--prop Key=Val ...] [--unset Key ...] [--default|--no-default] [--json]")
	}
	if isDefault && noDefault {
		return fmt.Errorf("--default and --no-default are mutually exclusive")
	}
	colRef := fs.Arg(0)
	tplRef := strings.TrimSpace(strings.Join(fs.Args()[1:], " "))

	in := noteops.UpdateCollectionTemplateInput{}
	if visited["name"] {
		in.Name = &name
	}
	if visited["title-pattern"] {
		in.TitlePattern = &titlePattern
	}
	if visited["icon"] {
		in.Icon = &icon
	}
	if visited["desc"] {
		in.Description = &desc
	}
	if visited["file"] {
		body, err := r.readPositionalOrFileContent(filePath, nil)
		if err != nil {
			return err
		}
		in.Content = &body
	} else if visited["content"] {
		in.Content = &content
	}
	if visited["default"] {
		b := isDefault
		in.IsDefault = &b
	} else if visited["no-default"] && noDefault {
		b := false
		in.IsDefault = &b
	}
	if len(props) > 0 {
		propMap, err := parseCLIKeyValuePairs(props)
		if err != nil {
			return err
		}
		in.PropertyValues = propMap
	}
	if len(unsets) > 0 {
		in.UnsetProperties = []string(unsets)
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	tpl, err := client.UpdateCollectionTemplate(ctx, colRef, tplRef, in)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(tpl)
	}
	fmt.Fprintf(r.Out, "Updated template ")
	r.printCollectionTemplateLine("", tpl.Template)
	return nil
}

func (r *Runner) runCollectionTemplateDuplicate(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("collection template duplicate", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return fmt.Errorf("usage: mote collection template duplicate <col-ref> <tpl-ref> [--json]")
	}
	colRef := fs.Arg(0)
	tplRef := strings.TrimSpace(strings.Join(fs.Args()[1:], " "))

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	tpl, err := client.DuplicateCollectionTemplate(ctx, colRef, tplRef)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(tpl)
	}
	fmt.Fprintf(r.Out, "Duplicated template ")
	r.printCollectionTemplateLine("", tpl.Template)
	return nil
}

func (r *Runner) runCollectionTemplateSetDefault(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("collection template set-default", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var clearDefault bool
	fs.BoolVar(&clearDefault, "clear", false, "Clear default template back to blank record")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 || (!clearDefault && fs.NArg() < 2) {
		return fmt.Errorf("usage: mote collection template set-default <col-ref> (<tpl-ref> | --clear) [--json]")
	}
	colRef := fs.Arg(0)
	tplRef := ""
	if !clearDefault && fs.NArg() >= 2 {
		tplRef = strings.TrimSpace(strings.Join(fs.Args()[1:], " "))
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	tpl, err := client.SetDefaultCollectionTemplate(ctx, colRef, tplRef)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		if tpl == nil {
			return r.writeJSON(map[string]any{"cleared": true})
		}
		return r.writeJSON(tpl)
	}
	if tpl == nil {
		fmt.Fprintln(r.Out, "Cleared default template")
		return nil
	}
	fmt.Fprintf(r.Out, "Default template ")
	r.printCollectionTemplateLine("", tpl.Template)
	return nil
}

func (r *Runner) runCollectionTemplateDelete(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("collection template rm", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var permanent bool
	fs.BoolVar(&permanent, "permanent", false, "Permanently delete template")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return fmt.Errorf("usage: mote collection template rm <col-ref> <tpl-ref> [--permanent] [--json]")
	}
	colRef := fs.Arg(0)
	tplRef := strings.TrimSpace(strings.Join(fs.Args()[1:], " "))

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.DeleteCollectionTemplate(ctx, colRef, tplRef, permanent)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Deleted template %v\n", res["id"])
	return nil
}

func (r *Runner) runCollectionTemplateInstantiate(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("collection template new", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		title string
		pin   bool
		tags  csvFlag
		props multiStringFlag
	)
	fs.StringVar(&title, "title", "", "Optional record title override")
	fs.BoolVar(&pin, "pin", false, "Pin created record")
	fs.Var(&tags, "tag", "Extra comma-separated tags")
	fs.Var(&props, "prop", "Override property value (<Property>=<Value>, repeatable)")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote collection template new <col-ref> [<tpl-ref>] [--title ...] [--prop Key=Val ...] [--tag t1,t2] [--pin] [--json]")
	}
	colRef := fs.Arg(0)
	tplRef := ""
	if fs.NArg() >= 2 {
		tplRef = strings.TrimSpace(strings.Join(fs.Args()[1:], " "))
	}

	propMap, err := parseCLIKeyValuePairs(props)
	if err != nil {
		return err
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	note, err := client.InstantiateCollectionTemplate(ctx, colRef, tplRef, noteops.InstantiateCollectionTemplateInput{
		Title:      title,
		ExtraTags:  tags,
		Properties: propMap,
		Pinned:     model.FlexBool(pin),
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
