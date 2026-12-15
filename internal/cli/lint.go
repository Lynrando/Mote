package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

func (r *Runner) runLint(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("lint", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		scope  string
		fix    bool
		dryRun bool
		ids    string
	)
	fs.StringVar(&scope, "scope", "all", "Lint scope: all, links, structure, hygiene, inbox, memory")
	fs.BoolVar(&fix, "fix", false, "Apply safe deterministic auto-fixes")
	fs.BoolVar(&dryRun, "dry-run", false, "Preview auto-fixes without modifying notes")
	fs.StringVar(&ids, "ids", "", "Optional comma-separated finding IDs to fix")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	if fix {
		var idList []string
		if strings.TrimSpace(ids) != "" {
			for _, id := range strings.Split(ids, ",") {
				if clean := strings.TrimSpace(id); clean != "" {
					idList = append(idList, clean)
				}
			}
		}
		res, err := client.ApplyLintFixes(ctx, noteops.ApplyLintFixesInput{
			Scope:  scope,
			IDs:    idList,
			DryRun: dryRun,
		})
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(res)
		}
		fmt.Fprintf(r.Out, "Lint fixes (dry_run=%v): %d processed\n", res.DryRun, res.Count)
		for _, a := range res.Applied {
			fmt.Fprintf(r.Out, "  [%-9s] %-18s %s\n", a.Status, a.Category, a.Detail)
		}
		return nil
	}

	report, err := client.LintWorkspace(ctx, scope)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(report)
	}
	fmt.Fprintf(r.Out, "Workspace Lint (%s): scanned %d notes in %dms — %d errors, %d warnings, %d suggestions (%d auto-fixable)\n",
		report.Scope, report.ScannedNotes, report.DurationMs,
		report.Summary.Errors, report.Summary.Warnings, report.Summary.Suggestions, report.Summary.AutoFixable)
	for _, f := range report.Findings {
		fixMark := ""
		if f.AutoFixable {
			fixMark = " [fixable]"
		}
		fmt.Fprintf(r.Out, "  [%-10s] %-18s%s %s — %s\n", f.Severity, f.Category, fixMark, f.NoteTitle, f.Message)
	}
	return nil
}
