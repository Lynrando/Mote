package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/updater"
)

func (r *Runner) runUpgrade(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("upgrade", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		checkOnly   bool
		targetVer   string
		repo        string
		noSkillSync bool
		force       bool
	)
	fs.BoolVar(&checkOnly, "check", false, "Only check for available updates without installing")
	fs.StringVar(&targetVer, "version", "", "Install a specific release tag (e.g. v0.0.2; defaults to latest)")
	fs.StringVar(&repo, "repo", "", "Override GitHub repository (default: Lynrando/Mote)")
	fs.BoolVar(&noSkillSync, "no-skill-sync", false, "Do not sync already-installed Agent Skills after upgrading")
	fs.BoolVar(&force, "force", false, "Reinstall even if already on the target version")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}

	client := r.UpdaterClient
	if client == nil {
		ver := strings.TrimSpace(r.BuildVersion)
		if ver == "" {
			ver = "0.0.1-dev"
		}
		client = updater.NewClient(ver, r.CLIOnly)
		if r.HTTPClient != nil {
			client.HTTPClient = r.HTTPClient
		}
	}
	if strings.TrimSpace(repo) != "" {
		client.Repo = strings.TrimSpace(repo)
	}

	chk, err := client.Check(ctx, targetVer)
	if err != nil {
		return err
	}

	// Best-effort record check timestamp in dataDir.
	_ = updater.SaveState(normalizeDataDir(opts.DataDir), updater.State{
		LastCheckedUnix: time.Now().Unix(),
		LastLatestTag:   chk.LatestVersion,
	})

	if checkOnly {
		if opts.JSONOut {
			return r.writeJSON(chk)
		}
		if chk.UpdateAvailable {
			fmt.Fprintf(r.Out, "Update available: %s -> %s\n", displayVer(chk.CurrentVersion), chk.LatestVersion)
			if chk.Release != nil && chk.Release.HTMLURL != "" {
				fmt.Fprintf(r.Out, "Release: %s\n", chk.Release.HTMLURL)
			}
			fmt.Fprintln(r.Out, "Run 'mote upgrade' to install.")
		} else {
			fmt.Fprintf(r.Out, "Mote is up to date (%s)\n", displayVer(chk.CurrentVersion))
		}
		return nil
	}

	if !chk.UpdateAvailable && !force && strings.TrimSpace(targetVer) == "" {
		if opts.JSONOut {
			return r.writeJSON(map[string]any{
				"updated":         false,
				"current_version": chk.CurrentVersion,
				"latest_version":  chk.LatestVersion,
				"message":         "already up to date",
			})
		}
		fmt.Fprintf(r.Out, "Mote is already up to date (%s)\n", displayVer(chk.CurrentVersion))
		return nil
	}

	var lastPct int = -1
	var onProgress updater.ProgressFunc
	if !opts.JSONOut {
		fmt.Fprintf(r.ErrOut, "Downloading %s (%s -> %s)...\n", chk.AssetName(), displayVer(chk.CurrentVersion), chk.LatestVersion)
		onProgress = func(dl, total int64) {
			if total <= 0 {
				return
			}
			pct := int((dl * 100) / total)
			if pct >= lastPct+20 || pct == 100 {
				lastPct = pct
				fmt.Fprintf(r.ErrOut, "  %d%% (%d / %d KB)\n", pct, dl/1024, total/1024)
			}
		}
	}

	res, err := client.Apply(ctx, chk, onProgress)
	if err != nil {
		return err
	}

	var syncedSkills []string
	if !noSkillSync && res.Method != updater.ApplyMethodDMGOpened {
		syncedSkills = syncInstalledSkillsWithBinary(ctx, upgradedBinaryPath(res))
	}

	if opts.JSONOut {
		return r.writeJSON(map[string]any{
			"updated":       true,
			"result":        res,
			"synced_skills": syncedSkills,
		})
	}

	switch res.Method {
	case updater.ApplyMethodDMGOpened:
		fmt.Fprintf(r.Out, "Downloaded and verified %s -> %s\nOpened installer: %s\n",
			displayVer(res.PreviousVersion), res.NewVersion, res.InstallerPath)
	case updater.ApplyMethodAppBundle:
		fmt.Fprintf(r.Out, "Updated Mote.app (%s -> %s) at %s\nRestart Mote to finish applying the update.\n",
			displayVer(res.PreviousVersion), res.NewVersion, res.TargetPath)
	default:
		fmt.Fprintf(r.Out, "Updated mote (%s -> %s) at %s\n",
			displayVer(res.PreviousVersion), res.NewVersion, res.TargetPath)
	}
	if len(syncedSkills) > 0 {
		fmt.Fprintf(r.Out, "Synced Agent Skill for: %s\n", strings.Join(syncedSkills, ", "))
	}
	return nil
}

func displayVer(v string) string {
	n := updater.NormalizeVersion(v)
	if n == "" {
		return "unknown"
	}
	return n
}

func upgradedBinaryPath(res *updater.ApplyResult) string {
	if res == nil {
		return ""
	}
	if res.Method == updater.ApplyMethodAppBundle {
		return filepath.Join(res.TargetPath, "Contents", "MacOS", "mote")
	}
	return res.TargetPath
}

// syncInstalledSkillsWithBinary updates any standard Agent Skill directory where the
// Mote skill is already installed, invoking the freshly upgraded binary so the skill
// matches the new release.
func syncInstalledSkillsWithBinary(ctx context.Context, binPath string) []string {
	if strings.TrimSpace(binPath) == "" {
		return nil
	}
	targets, err := resolveSkillTargets("all", "", true)
	if err != nil {
		return nil
	}
	var existingTargets []string
	for _, tgt := range targets {
		if _, statErr := os.Stat(filepath.Join(tgt.Dir, "SKILL.md")); statErr == nil && looksLikeMoteSkillDir(tgt.Dir) {
			existingTargets = append(existingTargets, tgt.Name)
		}
	}
	if len(existingTargets) == 0 {
		return nil
	}
	syncCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(syncCtx, binPath, "skill", "install", "--target", strings.Join(existingTargets, ","))
	if err := cmd.Run(); err != nil {
		return nil
	}
	return existingTargets
}
