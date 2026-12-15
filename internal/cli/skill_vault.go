package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

func (r *Runner) runVaultSkillList(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("skill ls", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.ListSkills(ctx)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Vault Skills (%d total; default targets: %s)\n", res.Total, strings.Join(res.Config.EnabledTargets, ", "))
	for _, sk := range res.Skills {
		state := "enabled "
		if !sk.Enabled {
			state = "disabled"
		}
		kind := "custom "
		if sk.BuiltinID != "" {
			kind = "builtin"
		}
		fmt.Fprintf(r.Out, "  %-24s [%s | %s] %s\n", sk.Slug, kind, state, sk.Description)
	}
	return nil
}

func (r *Runner) runVaultSkillShow(ctx context.Context, opts GlobalOptions, slug string, args []string) error {
	fs := flag.NewFlagSet("skill show", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var relFile string
	fs.StringVar(&relFile, "file", "SKILL.md", "Relative file inside the skill bundle")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	sk, err := client.GetSkill(ctx, slug)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(sk)
	}
	for _, f := range sk.FileContents {
		if f.RelPath == relFile {
			fmt.Fprintln(r.Out, f.Content)
			return nil
		}
	}
	if len(sk.FileContents) > 0 {
		fmt.Fprintln(r.Out, sk.FileContents[0].Content)
		return nil
	}
	return fmt.Errorf("skill %q has no readable content", slug)
}

func (r *Runner) runVaultSkillCreate(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("skill create", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		desc    string
		file    string
		content string
		targets string
	)
	fs.StringVar(&desc, "desc", "", "Short skill description")
	fs.StringVar(&file, "file", "", "Read SKILL.md content from file")
	fs.StringVar(&content, "content", "", "Inline SKILL.md body")
	fs.StringVar(&targets, "target", "", "Optional target app overrides (comma-separated)")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote skill create <slug> [--desc ...] [--file path | --content text]")
	}
	slug := fs.Arg(0)
	if file != "" {
		raw, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		content = string(raw)
	} else if content == "" && fs.NArg() > 1 {
		content = strings.Join(fs.Args()[1:], " ")
	} else if content == "" && !r.StdinIsTTY {
		piped, err := r.readPipedInput()
		if err != nil {
			return err
		}
		content = piped
	}
	if strings.TrimSpace(content) == "" {
		content = fmt.Sprintf("# %s\n\nDescribe when and how agents should use this skill.\n", slug)
	}
	var targetList []string
	if strings.TrimSpace(targets) != "" {
		for _, t := range strings.Split(targets, ",") {
			if clean := strings.TrimSpace(t); clean != "" {
				targetList = append(targetList, clean)
			}
		}
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	sk, err := client.CreateSkill(ctx, noteops.CreateSkillInput{
		Slug:        slug,
		Description: desc,
		Content:     content,
		Targets:     targetList,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(sk)
	}
	fmt.Fprintf(r.Out, "Created skill %q (%s)\n", sk.Slug, sk.PrimaryNoteID)
	return nil
}

func (r *Runner) runVaultSkillUpdate(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("skill update", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		desc    string
		file    string
		content string
		enabled bool
		targets string
	)
	fs.StringVar(&desc, "desc", "", "Updated description")
	fs.StringVar(&file, "file", "", "Read updated SKILL.md from file")
	fs.StringVar(&content, "content", "", "Updated inline Markdown body")
	fs.BoolVar(&enabled, "enabled", true, "Enable or disable skill")
	fs.StringVar(&targets, "target", "", "Target app overrides (comma-separated)")
	visited, err := parseSubcommandFlags(fs, &opts, args)
	if err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote skill update <slug> [--desc ...] [--file ...] [--content ...] [--enabled=true|false]")
	}
	slug := fs.Arg(0)
	var in noteops.UpdateSkillInput
	if visited["desc"] {
		in.Description = &desc
	}
	if file != "" {
		raw, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		s := string(raw)
		in.Content = &s
	} else if visited["content"] {
		in.Content = &content
	}
	if visited["enabled"] {
		in.Enabled = &enabled
	}
	if visited["target"] {
		in.SetTargets = true
		for _, t := range strings.Split(targets, ",") {
			if clean := strings.TrimSpace(t); clean != "" {
				in.Targets = append(in.Targets, clean)
			}
		}
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	sk, err := client.UpdateSkill(ctx, slug, in)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(sk)
	}
	fmt.Fprintf(r.Out, "Updated skill %q (enabled=%v)\n", sk.Slug, sk.Enabled)
	return nil
}

func (r *Runner) runVaultSkillSetEnabled(ctx context.Context, opts GlobalOptions, args []string, enabled bool) error {
	fs := flag.NewFlagSet("skill toggle", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote skill enable|disable <slug>")
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	sk, err := client.UpdateSkill(ctx, fs.Arg(0), noteops.UpdateSkillInput{Enabled: &enabled})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(sk)
	}
	fmt.Fprintf(r.Out, "Skill %q enabled=%v\n", sk.Slug, sk.Enabled)
	return nil
}

func (r *Runner) runVaultSkillDelete(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("skill rm", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var permanent bool
	fs.BoolVar(&permanent, "permanent", false, "Permanently delete instead of moving to Trash")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote skill rm <slug> [--permanent]")
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	if err := client.DeleteSkill(ctx, fs.Arg(0), permanent); err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(map[string]any{"deleted": true, "slug": fs.Arg(0)})
	}
	fmt.Fprintf(r.Out, "Removed skill %q\n", fs.Arg(0))
	return nil
}

func (r *Runner) runVaultSkillReset(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("skill reset", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote skill reset <builtin-slug>")
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	sk, err := client.ResetBuiltinSkill(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(sk)
	}
	fmt.Fprintf(r.Out, "Reset built-in skill %q to canonical v%s\n", sk.Slug, sk.BuiltinVersion)
	return nil
}

func (r *Runner) runVaultSkillSync(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("skill sync", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		skill     string
		target    string
		customDir string
		prune     bool
		force     bool
		dryRun    bool
	)
	fs.StringVar(&skill, "skill", "", "Single skill slug to sync (default: all enabled)")
	fs.StringVar(&target, "target", "", "Target apps: agents, claude, codex, cursor, agy, opencode, windsurf, all (comma-separated)")
	fs.StringVar(&customDir, "dir", "", "Sync all skills into a custom root directory")
	fs.BoolVar(&prune, "prune", false, "Remove Mote-managed directories for disabled/deleted skills")
	fs.BoolVar(&force, "force", false, "Override non-Mote unmanaged skill directories")
	fs.BoolVar(&dryRun, "dry-run", false, "Preview sync without writing files")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if skill == "" && fs.NArg() > 0 {
		skill = fs.Arg(0)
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

	res, err := client.SyncSkills(ctx, noteops.SyncSkillsInput{
		Skill:     skill,
		Targets:   targets,
		CustomDir: customDir,
		Prune:     prune,
		Force:     force,
		DryRun:    dryRun,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	for _, it := range res.Results {
		extra := ""
		if it.Error != "" {
			extra = " (" + it.Error + ")"
		}
		fmt.Fprintf(r.Out, "  [%-17s] %-22s -> %-9s %s%s\n", it.Status, it.Slug, it.Target, it.Dir, extra)
	}
	for _, p := range res.Pruned {
		fmt.Fprintf(r.Out, "  [%-17s] %-22s -> %-9s %s\n", p.Status, p.Slug, p.Target, p.Dir)
	}
	return nil
}

func (r *Runner) runVaultSkillImport(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("skill import", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var slug string
	fs.StringVar(&slug, "slug", "", "Optional override skill slug")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote skill import <dir-path> [--slug <name>]")
	}
	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	sk, err := client.ImportSkillDir(ctx, fs.Arg(0), slug)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(sk)
	}
	fmt.Fprintf(r.Out, "Imported skill %q (%d file(s)) into Skills/\n", sk.Slug, sk.FileCount)
	return nil
}
