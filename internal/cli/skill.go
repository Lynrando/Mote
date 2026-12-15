package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	moteskills "github.com/Lynrando/Mote/skills"
)

const (
	bundledSkillName = "mote"
	bundledSkillRoot = "mote"
)

type skillTargetSpec struct {
	Name   string
	RelDir []string // path components under user home dir
}

var knownSkillTargets = []skillTargetSpec{
	{Name: "agents", RelDir: []string{".agents", "skills", bundledSkillName}},
	{Name: "claude", RelDir: []string{".claude", "skills", bundledSkillName}},
	{Name: "codex", RelDir: []string{".codex", "skills", bundledSkillName}},
	{Name: "cursor", RelDir: []string{".cursor", "skills", bundledSkillName}},
	{Name: "agy", RelDir: []string{".gemini", "antigravity", "skills", bundledSkillName}},
}

type bundledSkillFile struct {
	RelPath string // slash-separated relative path inside skills/mote/
	Data    []byte
}

type skillTargetResult struct {
	Target string   `json:"target"`
	Dir    string   `json:"dir"`
	Status string   `json:"status"`
	Files  []string `json:"files,omitempty"`
}

func loadBundledSkill() ([]bundledSkillFile, string, error) {
	var files []bundledSkillFile
	err := fs.WalkDir(moteskills.MoteSkillFS, bundledSkillRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := fs.ReadFile(moteskills.MoteSkillFS, p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, bundledSkillRoot+"/")
		files = append(files, bundledSkillFile{RelPath: rel, Data: data})
		return nil
	})
	if err != nil {
		return nil, "", fmt.Errorf("read embedded skill bundle: %w", err)
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].RelPath < files[j].RelPath
	})
	if len(files) == 0 {
		return nil, "", fmt.Errorf("embedded skill bundle is empty")
	}

	h := sha256.New()
	for _, f := range files {
		h.Write([]byte(f.RelPath))
		h.Write([]byte{0})
		h.Write(f.Data)
		h.Write([]byte{0})
	}
	return files, hex.EncodeToString(h.Sum(nil)), nil
}

func bundledSkillRelPaths(files []bundledSkillFile) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = f.RelPath
	}
	return out
}

func (r *Runner) runSkill(ctx context.Context, opts GlobalOptions, args []string) error {
	if len(args) == 0 {
		return r.runVaultSkillList(ctx, opts, nil)
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "ls", "list":
		return r.runVaultSkillList(ctx, opts, rest)
	case "show", "cat", "print":
		// Preserve legacy `mote skill show [--file ...] [--json]` for bundled mote skill,
		// while `mote skill show <slug>` inspects a managed Skill inside Mote's Vault.
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			return r.runVaultSkillShow(ctx, opts, rest[0], rest[1:])
		}
		return r.runSkillShow(opts, rest)
	case "create", "add", "new":
		return r.runVaultSkillCreate(ctx, opts, rest)
	case "update", "edit":
		return r.runVaultSkillUpdate(ctx, opts, rest)
	case "enable":
		return r.runVaultSkillSetEnabled(ctx, opts, rest, true)
	case "disable":
		return r.runVaultSkillSetEnabled(ctx, opts, rest, false)
	case "reset":
		return r.runVaultSkillReset(ctx, opts, rest)
	case "sync":
		return r.runVaultSkillSync(ctx, opts, rest)
	case "import":
		return r.runVaultSkillImport(ctx, opts, rest)
	case "install":
		return r.runSkillInstall(opts, rest)
	case "status", "check":
		return r.runSkillStatus(opts, rest)
	case "rm", "remove":
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			return r.runVaultSkillDelete(ctx, opts, rest)
		}
		return r.runSkillUninstall(opts, rest)
	case "uninstall":
		return r.runSkillUninstall(opts, rest)
	default:
		return fmt.Errorf("unknown skill subcommand %q (expected ls, show, create, update, enable, disable, rm, reset, sync, import, install, status, or uninstall)", sub)
	}
}

func (r *Runner) runSkillShow(opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("skill show", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var relFile string
	fs.StringVar(&relFile, "file", "SKILL.md", "Relative file inside the bundled mote skill (e.g. SKILL.md, references/commands.md)")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}

	files, digest, err := loadBundledSkill()
	if err != nil {
		return err
	}

	cleanRel := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(strings.TrimSpace(relFile), "\\", "/")), "/")
	if cleanRel == "" || cleanRel == "." {
		cleanRel = "SKILL.md"
	}

	var matched *bundledSkillFile
	for i := range files {
		if files[i].RelPath == cleanRel {
			matched = &files[i]
			break
		}
	}
	if matched == nil {
		return fmt.Errorf("file %q not found in bundled skill (available: %s)", relFile, strings.Join(bundledSkillRelPaths(files), ", "))
	}

	if opts.JSONOut {
		return r.writeJSON(map[string]any{
			"name":    bundledSkillName,
			"file":    matched.RelPath,
			"files":   bundledSkillRelPaths(files),
			"sha256":  digest,
			"content": string(matched.Data),
		})
	}
	_, err = r.Out.Write(matched.Data)
	if err == nil && len(matched.Data) > 0 && matched.Data[len(matched.Data)-1] != '\n' {
		_, err = fmt.Fprintln(r.Out)
	}
	return err
}

func (r *Runner) runSkillInstall(opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("skill install", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		target string
		dir    string
		force  bool
	)
	fs.StringVar(&target, "target", "agents", "Install target: agents, claude, codex, cursor, agy, all (or comma-separated)")
	fs.StringVar(&dir, "dir", "", "Install directly into a custom skill directory (overrides --target)")
	fs.BoolVar(&force, "force", false, "Overwrite target directory even if non-Mote files exist")

	visited, err := parseSubcommandFlags(fs, &opts, args)
	if err != nil {
		return err
	}
	if visited["target"] && visited["dir"] {
		return fmt.Errorf("--target and --dir are mutually exclusive")
	}

	files, digest, err := loadBundledSkill()
	if err != nil {
		return err
	}

	targets, err := resolveSkillTargets(target, dir, false)
	if err != nil {
		return err
	}

	relPaths := bundledSkillRelPaths(files)
	results := make([]skillTargetResult, 0, len(targets))
	for _, tgt := range targets {
		status, err := installBundledSkillDir(tgt.Dir, files, force)
		if err != nil {
			return err
		}
		results = append(results, skillTargetResult{
			Target: tgt.Name,
			Dir:    tgt.Dir,
			Status: status,
			Files:  relPaths,
		})
	}

	if opts.JSONOut {
		return r.writeJSON(map[string]any{
			"name":    bundledSkillName,
			"sha256":  digest,
			"results": results,
		})
	}
	for _, res := range results {
		fmt.Fprintf(r.Out, "%-10s %-10s %s (%d files)\n", res.Status, res.Target, res.Dir, len(res.Files))
	}
	return nil
}

func (r *Runner) runSkillStatus(opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("skill status", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		target string
		dir    string
	)
	fs.StringVar(&target, "target", "", "Target to inspect: agents, claude, codex, cursor, agy, all (default: all)")
	fs.StringVar(&dir, "dir", "", "Inspect a custom skill directory (overrides --target)")

	visited, err := parseSubcommandFlags(fs, &opts, args)
	if err != nil {
		return err
	}
	if visited["target"] && visited["dir"] {
		return fmt.Errorf("--target and --dir are mutually exclusive")
	}

	files, digest, err := loadBundledSkill()
	if err != nil {
		return err
	}

	targets, err := resolveSkillTargets(target, dir, true)
	if err != nil {
		return err
	}

	results := make([]skillTargetResult, 0, len(targets))
	for _, tgt := range targets {
		status := inspectInstalledSkillDir(tgt.Dir, files)
		results = append(results, skillTargetResult{
			Target: tgt.Name,
			Dir:    tgt.Dir,
			Status: status,
		})
	}

	if opts.JSONOut {
		return r.writeJSON(map[string]any{
			"name":    bundledSkillName,
			"sha256":  digest,
			"files":   bundledSkillRelPaths(files),
			"results": results,
		})
	}
	fmt.Fprintf(r.Out, "Bundled skill: %s (sha256: %s)\n", bundledSkillName, digest[:12])
	for _, res := range results {
		fmt.Fprintf(r.Out, "  %-13s %-8s %s\n", res.Status, res.Target, res.Dir)
	}
	return nil
}

func (r *Runner) runSkillUninstall(opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("skill uninstall", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		target string
		dir    string
		force  bool
	)
	fs.StringVar(&target, "target", "agents", "Target to uninstall from: agents, claude, codex, cursor, agy, all")
	fs.StringVar(&dir, "dir", "", "Uninstall from a custom skill directory (overrides --target)")
	fs.BoolVar(&force, "force", false, "Remove directory even if it does not look like a Mote skill")

	visited, err := parseSubcommandFlags(fs, &opts, args)
	if err != nil {
		return err
	}
	if visited["target"] && visited["dir"] {
		return fmt.Errorf("--target and --dir are mutually exclusive")
	}

	targets, err := resolveSkillTargets(target, dir, false)
	if err != nil {
		return err
	}

	results := make([]skillTargetResult, 0, len(targets))
	for _, tgt := range targets {
		status, err := uninstallSkillDir(tgt.Dir, force)
		if err != nil {
			return err
		}
		results = append(results, skillTargetResult{
			Target: tgt.Name,
			Dir:    tgt.Dir,
			Status: status,
		})
	}

	if opts.JSONOut {
		return r.writeJSON(map[string]any{
			"name":    bundledSkillName,
			"results": results,
		})
	}
	for _, res := range results {
		fmt.Fprintf(r.Out, "%-13s %-8s %s\n", res.Status, res.Target, res.Dir)
	}
	return nil
}

type resolvedSkillTarget struct {
	Name string
	Dir  string
}

func resolveSkillTargets(targetFlag, dirFlag string, defaultAll bool) ([]resolvedSkillTarget, error) {
	if strings.TrimSpace(dirFlag) != "" {
		expanded, err := expandSkillPath(dirFlag)
		if err != nil {
			return nil, err
		}
		return []resolvedSkillTarget{{Name: "custom", Dir: expanded}}, nil
	}

	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return nil, fmt.Errorf("resolve user home directory: %w", err)
	}

	specByName := make(map[string]skillTargetSpec, len(knownSkillTargets))
	for _, s := range knownSkillTargets {
		specByName[s.Name] = s
	}

	raw := strings.TrimSpace(targetFlag)
	if raw == "" {
		if defaultAll {
			raw = "all"
		} else {
			raw = "agents"
		}
	}

	seen := make(map[string]bool)
	var out []resolvedSkillTarget
	addSpec := func(s skillTargetSpec) {
		if seen[s.Name] {
			return
		}
		seen[s.Name] = true
		parts := append([]string{home}, s.RelDir...)
		out = append(out, resolvedSkillTarget{
			Name: s.Name,
			Dir:  filepath.Join(parts...),
		})
	}

	for _, token := range strings.Split(raw, ",") {
		name := strings.ToLower(strings.TrimSpace(token))
		if name == "" {
			continue
		}
		if name == "all" {
			for _, s := range knownSkillTargets {
				addSpec(s)
			}
			continue
		}
		spec, ok := specByName[name]
		if !ok {
			return nil, fmt.Errorf("unknown skill target %q (expected agents, claude, codex, cursor, agy, or all)", token)
		}
		addSpec(spec)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no skill targets specified")
	}
	return out, nil
}

func expandSkillPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home dir: %w", err)
		}
		if p == "~" {
			p = home
		} else {
			p = filepath.Join(home, p[2:])
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("resolve path %q: %w", p, err)
	}
	return abs, nil
}

func looksLikeMoteSkillDir(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return false
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return false
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return false
	}
	fm := text[4 : 4+end]
	for _, line := range strings.Split(fm, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "name: "+bundledSkillName || trimmed == `name: "`+bundledSkillName+`"` || trimmed == "name: '"+bundledSkillName+"'" {
			return true
		}
	}
	return false
}

func inspectInstalledSkillDir(dir string, files []bundledSkillFile) string {
	skillMD := filepath.Join(dir, "SKILL.md")
	if _, err := os.Stat(skillMD); err != nil {
		return "not_installed"
	}
	for _, f := range files {
		dest := filepath.Join(dir, filepath.FromSlash(f.RelPath))
		existing, err := os.ReadFile(dest)
		if err != nil || !bytes.Equal(existing, f.Data) {
			return "outdated"
		}
	}
	return "installed"
}

func installBundledSkillDir(dir string, files []bundledSkillFile, force bool) (string, error) {
	info, err := os.Stat(dir)
	existed := false
	if err == nil {
		if !info.IsDir() {
			return "", fmt.Errorf("target path %s exists and is not a directory", dir)
		}
		entries, readErr := os.ReadDir(dir)
		if readErr != nil {
			return "", fmt.Errorf("read %s: %w", dir, readErr)
		}
		if len(entries) > 0 {
			existed = true
			if inspectInstalledSkillDir(dir, files) == "installed" {
				return "up_to_date", nil
			}
			if !force && !looksLikeMoteSkillDir(dir) {
				return "", fmt.Errorf("refusing to overwrite non-Mote directory %s (pass --force to override)", dir)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("stat %s: %w", dir, err)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create skill directory %s: %w", dir, err)
	}
	for _, f := range files {
		dest := filepath.Join(dir, filepath.FromSlash(f.RelPath))
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return "", fmt.Errorf("create directory for %s: %w", dest, err)
		}
		if err := os.WriteFile(dest, f.Data, 0o644); err != nil {
			return "", fmt.Errorf("write %s: %w", dest, err)
		}
	}
	if existed {
		return "updated", nil
	}
	return "installed", nil
}

func uninstallSkillDir(dir string, force bool) (string, error) {
	info, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "not_installed", nil
	}
	if err != nil {
		return "", fmt.Errorf("stat %s: %w", dir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("target path %s is not a directory", dir)
	}
	if !force && !looksLikeMoteSkillDir(dir) {
		return "", fmt.Errorf("refusing to remove %s because it does not look like a Mote skill (pass --force to override)", dir)
	}
	if err := os.RemoveAll(dir); err != nil {
		return "", fmt.Errorf("remove %s: %w", dir, err)
	}
	return "removed", nil
}
