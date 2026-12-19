package noteops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
	moteskills "github.com/Lynrando/Mote/skills"
)

const skillManifestFileName = ".mote-skill.json"

// SkillTargetInfo describes an external AI agent skill target directory.
type SkillTargetInfo struct {
	Name      string   `json:"name"`
	Label     string   `json:"label"`
	RelDir    []string `json:"-"`
	DetectDir []string `json:"-"`
	BaseDir   string   `json:"base_dir"`
	Detected  bool     `json:"detected"`
}

var knownExternalSkillTargets = []struct {
	Name      string
	Label     string
	RelDir    []string
	DetectDir []string
}{
	{Name: "agents", Label: "Agents Standard", RelDir: []string{".agents", "skills"}, DetectDir: []string{".agents"}},
	{Name: "claude", Label: "Claude Code", RelDir: []string{".claude", "skills"}, DetectDir: []string{".claude"}},
	{Name: "codex", Label: "Codex CLI", RelDir: []string{".codex", "skills"}, DetectDir: []string{".codex"}},
	{Name: "cursor", Label: "Cursor", RelDir: []string{".cursor", "skills"}, DetectDir: []string{".cursor"}},
	{Name: "agy", Label: "Antigravity", RelDir: []string{".gemini", "antigravity", "skills"}, DetectDir: []string{".gemini", "antigravity"}},
	{Name: "opencode", Label: "OpenCode", RelDir: []string{".config", "opencode", "skills"}, DetectDir: []string{".config", "opencode"}},
	{Name: "windsurf", Label: "Windsurf", RelDir: []string{".codeium", "windsurf", "skills"}, DetectDir: []string{".codeium", "windsurf"}},
}

// SkillFile represents one file in a skill bundle (relative slash path, e.g. SKILL.md or references/commands.md).
type SkillFile struct {
	RelPath string `json:"rel_path"`
	NoteID  string `json:"note_id,omitempty"`
	Content string `json:"content"`
}

// SkillTargetStatus reports the sync status of a skill in one external app target.
type SkillTargetStatus struct {
	Target string `json:"target"`
	Label  string `json:"label"`
	Dir    string `json:"dir"`
	Status string `json:"status"` // synced | outdated | not_installed | unmanaged_conflict | pruned | installed | updated | up_to_date
}

// SkillSummary represents one managed skill inside Mote's Skills system folder.
type SkillSummary struct {
	ID              string              `json:"id"`
	PrimaryNoteID   string              `json:"primary_note_id"`
	Slug            string              `json:"slug"`
	Name            string              `json:"name"`
	Description     string              `json:"description"`
	Enabled         bool                `json:"enabled"`
	IsMultiFile     bool                `json:"is_multi_file"`
	FileCount       int                 `json:"file_count"`
	Files           []string            `json:"files"`
	BuiltinID       string              `json:"builtin_id,omitempty"`
	BuiltinVersion  string              `json:"builtin_version,omitempty"`
	UpdateAvailable bool                `json:"update_available,omitempty"`
	Targets         []string            `json:"targets,omitempty"`
	SHA256          string              `json:"sha256"`
	UpdatedAt       int64               `json:"updated_at"`
	SyncStatus      []SkillTargetStatus `json:"sync_status,omitempty"`
}

// SkillDetail extends SkillSummary with full file contents.
type SkillDetail struct {
	SkillSummary
	FileContents []SkillFile `json:"file_contents"`
}

// ListSkillsResult returns all vault skills, sync config, and known target definitions.
type ListSkillsResult struct {
	Skills     []SkillSummary        `json:"skills"`
	Config     model.SkillSyncConfig `json:"config"`
	Targets    []SkillTargetInfo     `json:"targets"`
	Total      int                   `json:"total"`
	SkillsDir  string                `json:"skills_folder_id"`
}

// CreateSkillInput creates a new custom skill inside Skills/.
type CreateSkillInput struct {
	Slug        string   `json:"slug"`
	Description string   `json:"description,omitempty"`
	Content     string   `json:"content"`
	Enabled     *bool    `json:"enabled,omitempty"`
	Targets     []string `json:"targets,omitempty"`
}

// UpdateSkillInput modifies a skill's metadata and/or primary SKILL.md content.
type UpdateSkillInput struct {
	Description *string  `json:"description,omitempty"`
	Content     *string  `json:"content,omitempty"`
	Enabled     *bool    `json:"enabled,omitempty"`
	Targets     []string `json:"targets,omitempty"`
	SetTargets  bool     `json:"set_targets,omitempty"`
}

// SyncSkillsInput configures syncing vault skills to external agent directories.
type SyncSkillsInput struct {
	Skill           string   `json:"skill,omitempty"`   // empty or "all" syncs all enabled skills
	Targets         []string `json:"targets,omitempty"` // empty uses SkillSyncConfig.EnabledTargets
	CustomDir       string   `json:"custom_dir,omitempty"`
	Prune           bool     `json:"prune,omitempty"`
	Force           bool     `json:"force,omitempty"`
	DryRun          bool     `json:"dry_run,omitempty"`
	HomeDirOverride string   `json:"-"`
}

// SyncSkillItemResult records the outcome of syncing one skill to one target.
type SyncSkillItemResult struct {
	Slug   string   `json:"slug"`
	Target string   `json:"target"`
	Dir    string   `json:"dir"`
	Status string   `json:"status"`
	Files  []string `json:"files,omitempty"`
	Error  string   `json:"error,omitempty"`
}

// SyncSkillsResult summarizes a multi-app skills sync operation.
type SyncSkillsResult struct {
	DryRun  bool                  `json:"dry_run"`
	Results []SyncSkillItemResult `json:"results"`
	Pruned  []SyncSkillItemResult `json:"pruned,omitempty"`
}

type skillManifest struct {
	ManagedBy string `json:"managed_by"`
	Slug      string `json:"slug"`
	SHA256    string `json:"sha256"`
	SyncedAt  int64  `json:"synced_at"`
}

var nonSlugRe = regexp.MustCompile(`[^a-z0-9-]+`)

// NormalizeSkillSlug converts an arbitrary title into a clean kebab-case directory name.
func NormalizeSkillSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimSuffix(s, ".md")
	s = strings.ReplaceAll(s, "_", "-")
	s = strings.ReplaceAll(s, " ", "-")
	s = nonSlugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	return s
}

const localSkillSyncConfigFile = "skills_sync_local.json"

func dirExists(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func defaultDetectedSkillSyncConfig(homeOverride string) model.SkillSyncConfig {
	targets, err := resolveSkillBaseTargets([]string{"all"}, nil, homeOverride)
	detected := make([]string, 0, len(targets))
	if err == nil {
		for _, t := range targets {
			if t.Detected {
				detected = append(detected, t.Name)
			}
		}
	}
	if len(detected) == 0 {
		detected = []string{"agents"}
	}
	return model.SkillSyncConfig{
		EnabledTargets: detected,
		CustomDirs:     []string{},
		AutoSync:       false,
	}
}

// GetSkillSyncConfig loads the machine-local Skills sync configuration (<data_dir>/skills_sync_local.json).
// It is intentionally kept out of E2EE synced workspace_prefs so per-machine installed AI tools
// and local filesystem paths never collide across different computers.
func (s *Service) GetSkillSyncConfig(ctx context.Context) (model.SkillSyncConfig, error) {
	return s.getSkillSyncConfigForHome(ctx, "")
}

func (s *Service) getSkillSyncConfigForHome(_ context.Context, homeOverride string) (model.SkillSyncConfig, error) {
	s.skillSyncMu.Lock()
	defer s.skillSyncMu.Unlock()

	if s.dataDir != "" {
		p := filepath.Join(s.dataDir, localSkillSyncConfigFile)
		if raw, err := os.ReadFile(p); err == nil && len(bytes.TrimSpace(raw)) > 0 {
			var cfg model.SkillSyncConfig
			if json.Unmarshal(raw, &cfg) == nil {
				if cfg.EnabledTargets == nil {
					cfg.EnabledTargets = []string{}
				}
				if cfg.CustomDirs == nil {
					cfg.CustomDirs = []string{}
				}
				return cfg, nil
			}
		}
		return defaultDetectedSkillSyncConfig(homeOverride), nil
	}

	if s.skillSyncFallback != nil {
		cp := *s.skillSyncFallback
		return cp, nil
	}
	return defaultDetectedSkillSyncConfig(homeOverride), nil
}

// UpdateSkillSyncConfig persists the machine-local Skills sync configuration atomically.
func (s *Service) UpdateSkillSyncConfig(ctx context.Context, cfg model.SkillSyncConfig) (model.SkillSyncConfig, error) {
	if cfg.EnabledTargets == nil {
		cfg.EnabledTargets = []string{}
	}
	if cfg.CustomDirs == nil {
		cfg.CustomDirs = []string{}
	}
	s.skillSyncMu.Lock()
	if s.dataDir != "" {
		if err := os.MkdirAll(s.dataDir, 0o755); err != nil {
			s.skillSyncMu.Unlock()
			return cfg, err
		}
		raw, err := json.MarshalIndent(cfg, "", "  ")
		if err != nil {
			s.skillSyncMu.Unlock()
			return cfg, err
		}
		raw = append(raw, '\n')
		tmp, err := os.CreateTemp(s.dataDir, ".skills_sync_local-*.tmp")
		if err != nil {
			s.skillSyncMu.Unlock()
			return cfg, err
		}
		tmpName := tmp.Name()
		if _, err := tmp.Write(raw); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
			s.skillSyncMu.Unlock()
			return cfg, err
		}
		if err := tmp.Close(); err != nil {
			_ = os.Remove(tmpName)
			s.skillSyncMu.Unlock()
			return cfg, err
		}
		if err := os.Rename(tmpName, filepath.Join(s.dataDir, localSkillSyncConfigFile)); err != nil {
			_ = os.Remove(tmpName)
			s.skillSyncMu.Unlock()
			return cfg, err
		}
	} else {
		cp := cfg
		s.skillSyncFallback = &cp
	}
	s.skillSyncMu.Unlock()

	s.publish("workspace", "skills_sync_config", "upsert")
	if cfg.AutoSync {
		_, _ = s.AutoSyncSkillsIfEnabled(ctx)
	}
	return cfg, nil
}

// AutoSyncSkillsIfEnabled runs a safe non-destructive sync to this machine's configured targets
// whenever machine-local auto_sync is enabled.
func (s *Service) AutoSyncSkillsIfEnabled(ctx context.Context) (*SyncSkillsResult, error) {
	if s == nil {
		return nil, nil
	}
	cfg, err := s.GetSkillSyncConfig(ctx)
	if err != nil || !cfg.AutoSync {
		return nil, err
	}
	if len(cfg.EnabledTargets) == 0 && len(cfg.CustomDirs) == 0 {
		return nil, nil
	}
	return s.SyncSkills(ctx, SyncSkillsInput{
		Targets: cfg.EnabledTargets,
	})
}

func resolveSkillBaseTargets(names []string, customDirs []string, homeOverride string) ([]SkillTargetInfo, error) {
	home := strings.TrimSpace(homeOverride)
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("resolve home directory: %w", err)
		}
	}

	knownMap := make(map[string]SkillTargetInfo, len(knownExternalSkillTargets))
	allKnown := make([]SkillTargetInfo, 0, len(knownExternalSkillTargets))
	for _, k := range knownExternalSkillTargets {
		parts := append([]string{home}, k.RelDir...)
		detectParts := append([]string{home}, k.DetectDir...)
		info := SkillTargetInfo{
			Name:      k.Name,
			Label:     k.Label,
			RelDir:    k.RelDir,
			DetectDir: k.DetectDir,
			BaseDir:   filepath.Join(parts...),
			Detected:  dirExists(filepath.Join(detectParts...)),
		}
		knownMap[k.Name] = info
		allKnown = append(allKnown, info)
	}

	seen := make(map[string]bool)
	var out []SkillTargetInfo
	add := func(info SkillTargetInfo) {
		key := info.BaseDir
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, info)
	}

	if len(names) == 0 && len(customDirs) == 0 {
		for _, k := range allKnown {
			add(k)
		}
		return out, nil
	}

	for _, raw := range names {
		for _, tok := range strings.Split(raw, ",") {
			name := strings.ToLower(strings.TrimSpace(tok))
			if name == "" {
				continue
			}
			if name == "all" {
				for _, k := range allKnown {
					add(k)
				}
				continue
			}
			if info, ok := knownMap[name]; ok {
				add(info)
			} else {
				return nil, &BadRequestError{Message: fmt.Sprintf("unknown skill target %q", tok)}
			}
		}
	}

	for _, dir := range customDirs {
		d := expandUserPath(dir, home)
		if d == "" {
			continue
		}
		add(SkillTargetInfo{
			Name:    "custom",
			Label:   filepath.Base(d),
			BaseDir: d,
		})
	}
	return out, nil
}

func expandUserPath(raw, home string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if p == "~" {
		p = home
	} else if strings.HasPrefix(p, "~/") {
		p = filepath.Join(home, p[2:])
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return abs
}

// ListSkills enumerates all skills stored in SysFolderSkillsID along with live sync drift across configured targets.
func (s *Service) ListSkills(ctx context.Context, homeOverride string) (*ListSkillsResult, error) {
	if err := s.EnsureSystemSpaces(ctx); err != nil {
		return nil, err
	}
	cfg, err := s.getSkillSyncConfigForHome(ctx, homeOverride)
	if err != nil {
		return nil, err
	}
	allTargets, err := resolveSkillBaseTargets([]string{"all"}, cfg.CustomDirs, homeOverride)
	if err != nil {
		return nil, err
	}
	// Inspect all known + custom targets on THIS machine so UI can surface installed/outdated
	// status accurately even when a target is toggled off, without ever displaying uninstalled noise.
	details, err := s.loadAllSkillDetails(ctx, allTargets)
	if err != nil {
		return nil, err
	}
	summaries := make([]SkillSummary, len(details))
	for i, d := range details {
		summaries[i] = d.SkillSummary
	}
	return &ListSkillsResult{
		Skills:    summaries,
		Config:    cfg,
		Targets:   allTargets,
		Total:     len(summaries),
		SkillsDir: model.SysFolderSkillsID,
	}, nil
}

// GetSkill resolves one skill by slug, ID, or primary note ID and returns full file contents.
func (s *Service) GetSkill(ctx context.Context, slugOrID string, homeOverride string) (*SkillDetail, error) {
	if err := s.EnsureSystemSpaces(ctx); err != nil {
		return nil, err
	}
	cfg, _ := s.GetSkillSyncConfig(ctx)
	targets, _ := resolveSkillBaseTargets(cfg.EnabledTargets, cfg.CustomDirs, homeOverride)
	details, err := s.loadAllSkillDetails(ctx, targets)
	if err != nil {
		return nil, err
	}
	ref := strings.TrimSpace(slugOrID)
	normRef := NormalizeSkillSlug(ref)
	for i := range details {
		d := &details[i]
		if d.ID == ref || d.PrimaryNoteID == ref || strings.EqualFold(d.Slug, ref) || d.Slug == normRef {
			return d, nil
		}
	}
	return nil, fmt.Errorf("%w: skill %q", ErrNotFound, slugOrID)
}

func (s *Service) loadAllSkillDetails(ctx context.Context, inspectTargets []SkillTargetInfo) ([]SkillDetail, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	prefs, err := s.ListWorkspacePrefs(ctx)
	if err != nil {
		return nil, err
	}

	// Build folder children index under SysFolderSkillsID.
	childFoldersByParent := make(map[string][]model.Folder)
	for _, f := range ws.folders {
		if f.DeletedAt != nil || f.ParentID == nil {
			continue
		}
		childFoldersByParent[*f.ParentID] = append(childFoldersByParent[*f.ParentID], f)
	}

	skillFolderIDs := map[string]bool{model.SysFolderSkillsID: true}
	var markSkillSubtree func(parentID string)
	markSkillSubtree = func(parentID string) {
		for _, child := range childFoldersByParent[parentID] {
			if !skillFolderIDs[child.ID] {
				skillFolderIDs[child.ID] = true
				markSkillSubtree(child.ID)
			}
		}
	}
	markSkillSubtree(model.SysFolderSkillsID)

	var skillMetaNotes []model.Note
	var skillNoteIDs []string
	for _, n := range ws.notes {
		if n.DeletedAt != nil || n.DatabaseID != nil || n.FolderID == nil || !skillFolderIDs[*n.FolderID] {
			continue
		}
		skillMetaNotes = append(skillMetaNotes, n)
		skillNoteIDs = append(skillNoteIDs, n.ID)
	}
	fullByID, err := s.loadFullNotesByIDs(ctx, skillNoteIDs)
	if err != nil {
		return nil, err
	}

	notesByFolder := make(map[string][]model.Note)
	for _, n := range skillMetaNotes {
		if full, ok := fullByID[n.ID]; ok {
			n = full
		}
		notesByFolder[*n.FolderID] = append(notesByFolder[*n.FolderID], n)
	}

	readMeta := func(id, defaultSlug string) model.SkillMeta {
		meta := model.SkillMeta{Slug: defaultSlug, Enabled: true}
		if row, ok := prefs[prefKeySkillMetaPrefix+id]; ok && strings.TrimSpace(row.ValueJSON) != "" {
			_ = json.Unmarshal([]byte(row.ValueJSON), &meta)
		}
		if strings.TrimSpace(meta.Slug) == "" {
			meta.Slug = defaultSlug
		}
		return meta
	}

	var out []SkillDetail

	// A. Multi-file skills: direct child folders of SysFolderSkillsID.
	for _, dir := range childFoldersByParent[model.SysFolderSkillsID] {
		slug := NormalizeSkillSlug(dir.Name)
		if slug == "" {
			continue
		}
		meta := readMeta(dir.ID, slug)
		var files []SkillFile
		primaryNoteID := ""
		var maxUpdated int64 = dir.UpdatedAt

		var walkFolder func(folderID, prefix string)
		walkFolder = func(folderID, prefix string) {
			for _, n := range notesByFolder[folderID] {
				name := strings.TrimSpace(n.Title)
				if name == "" {
					name = "untitled.md"
				}
				if !strings.Contains(name, ".") {
					name += ".md"
				}
				rel := name
				if prefix != "" {
					rel = prefix + "/" + name
				}
				md := renderSkillNoteMarkdown(n, meta.Slug, meta.Description, strings.EqualFold(rel, "SKILL.md"))
				if strings.EqualFold(rel, "SKILL.md") {
					rel = "SKILL.md"
					primaryNoteID = n.ID
				}
				if n.UpdatedAt > maxUpdated {
					maxUpdated = n.UpdatedAt
				}
				files = append(files, SkillFile{RelPath: rel, NoteID: n.ID, Content: md})
			}
			for _, sub := range childFoldersByParent[folderID] {
				subPrefix := sub.Name
				if prefix != "" {
					subPrefix = prefix + "/" + sub.Name
				}
				walkFolder(sub.ID, subPrefix)
			}
		}
		walkFolder(dir.ID, "")
		if len(files) == 0 {
			continue
		}
		sort.Slice(files, func(i, j int) bool { return files[i].RelPath < files[j].RelPath })
		if primaryNoteID == "" {
			primaryNoteID = files[0].NoteID
		}
		out = append(out, buildSkillDetail(dir.ID, primaryNoteID, dir.Name, true, meta, files, maxUpdated, inspectTargets))
	}

	// B. Single-file skills: direct notes inside SysFolderSkillsID.
	for _, n := range notesByFolder[model.SysFolderSkillsID] {
		rawTitle := strings.TrimSpace(n.Title)
		if rawTitle == "" {
			rawTitle = "skill-" + n.ID[:8]
		}
		slug := NormalizeSkillSlug(rawTitle)
		meta := readMeta(n.ID, slug)
		md := renderSkillNoteMarkdown(n, meta.Slug, meta.Description, true)
		files := []SkillFile{{RelPath: "SKILL.md", NoteID: n.ID, Content: md}}
		out = append(out, buildSkillDetail(n.ID, n.ID, rawTitle, false, meta, files, n.UpdatedAt, inspectTargets))
	}

	sort.Slice(out, func(i, j int) bool {
		// Built-in skills first in canonical order, then alphabetical custom skills.
		bi := out[i].BuiltinID != ""
		bj := out[j].BuiltinID != ""
		if bi != bj {
			return bi
		}
		return out[i].Slug < out[j].Slug
	})
	return out, nil
}

func renderSkillNoteMarkdown(n model.Note, slug, fallbackDesc string, ensureFrontmatter bool) string {
	md := ""
	if len(n.ContentJSON) > 0 {
		md = strings.TrimSpace(tiptap.DocToMarkdown(n.ContentJSON))
	}
	if md == "" {
		md = strings.TrimSpace(n.PlainText)
	}
	if !ensureFrontmatter {
		return md + "\n"
	}
	norm := strings.ReplaceAll(md, "\r\n", "\n")
	if strings.HasPrefix(norm, "---\n") && strings.Contains(norm[4:], "\n---") {
		return norm + "\n"
	}
	desc := strings.TrimSpace(fallbackDesc)
	if desc == "" {
		desc = firstLineSummary(n.PlainText, 120)
	}
	desc = strings.ReplaceAll(desc, "\n", " ")
	return fmt.Sprintf("---\nname: %s\ndescription: %q\n---\n\n%s\n", slug, desc, norm)
}

func hashSkillFiles(files []SkillFile) string {
	h := sha256.New()
	for _, f := range files {
		h.Write([]byte(f.RelPath))
		h.Write([]byte{0})
		h.Write([]byte(f.Content))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func buildSkillDetail(
	id, primaryNoteID, displayName string,
	multiFile bool,
	meta model.SkillMeta,
	files []SkillFile,
	updatedAt int64,
	inspectTargets []SkillTargetInfo,
) SkillDetail {
	fmName, fmDesc := "", ""
	for _, f := range files {
		if f.RelPath == "SKILL.md" {
			fmName, fmDesc = parseSkillFrontmatter(f.Content)
			break
		}
	}
	slug := meta.Slug
	if slug == "" && fmName != "" {
		slug = NormalizeSkillSlug(fmName)
	}
	desc := strings.TrimSpace(fmDesc)
	if desc == "" {
		desc = strings.TrimSpace(meta.Description)
	}
	digest := hashSkillFiles(files)
	relPaths := make([]string, len(files))
	for i, f := range files {
		relPaths[i] = f.RelPath
	}
	updateAvail := meta.BuiltinID != "" && meta.BuiltinVersion != "" && meta.BuiltinVersion != moteskills.BuiltinSkillVersion

	statuses := make([]SkillTargetStatus, 0, len(inspectTargets))
	for _, tgt := range inspectTargets {
		destDir := filepath.Join(tgt.BaseDir, slug)
		statuses = append(statuses, SkillTargetStatus{
			Target: tgt.Name,
			Label:  tgt.Label,
			Dir:    destDir,
			Status: inspectSyncedSkillDir(destDir, files),
		})
	}

	return SkillDetail{
		SkillSummary: SkillSummary{
			ID:              id,
			PrimaryNoteID:   primaryNoteID,
			Slug:            slug,
			Name:            displayName,
			Description:     desc,
			Enabled:         meta.Enabled,
			IsMultiFile:     multiFile,
			FileCount:       len(files),
			Files:           relPaths,
			BuiltinID:       meta.BuiltinID,
			BuiltinVersion:  meta.BuiltinVersion,
			UpdateAvailable: updateAvail,
			Targets:         meta.Targets,
			SHA256:          digest,
			UpdatedAt:       updatedAt,
			SyncStatus:      statuses,
		},
		FileContents: files,
	}
}

func inspectSyncedSkillDir(dir string, files []SkillFile) string {
	skillMD := filepath.Join(dir, "SKILL.md")
	if _, err := os.Stat(skillMD); err != nil {
		return "not_installed"
	}
	if !isMoteManagedSkillDir(dir) {
		return "unmanaged_conflict"
	}
	for _, f := range files {
		dest := filepath.Join(dir, filepath.FromSlash(f.RelPath))
		existing, err := os.ReadFile(dest)
		if err != nil || !bytes.Equal(existing, []byte(f.Content)) {
			return "outdated"
		}
	}
	return "synced"
}

func isMoteManagedSkillDir(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, skillManifestFileName))
	if err == nil {
		var mf skillManifest
		if json.Unmarshal(raw, &mf) == nil && mf.ManagedBy == "mote" {
			return true
		}
	}
	// Back-compat with legacy CLI-installed `mote` skill directory without .mote-skill.json.
	md, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return false
	}
	name, _ := parseSkillFrontmatter(string(md))
	return name == "mote"
}

// CreateSkill creates a new single-file skill inside Skills/.
func (s *Service) CreateSkill(ctx context.Context, in CreateSkillInput) (*SkillDetail, error) {
	if err := s.EnsureSystemSpaces(ctx); err != nil {
		return nil, err
	}
	slug := NormalizeSkillSlug(in.Slug)
	if slug == "" {
		return nil, &BadRequestError{Message: "valid skill slug is required"}
	}
	if existing, _ := s.GetSkill(ctx, slug, ""); existing != nil {
		return nil, &BadRequestError{Code: "duplicate_skill", Message: fmt.Sprintf("skill %q already exists", slug)}
	}

	body := strings.TrimSpace(in.Content)
	desc := strings.TrimSpace(in.Description)
	if desc == "" {
		desc = "Custom Mote agent skill."
	}
	if body == "" {
		body = fmt.Sprintf("---\nname: %s\ndescription: %q\n---\n\n# %s\n\n## When to use\n\nDescribe when agents should activate this skill.\n\n## Workflow\n\n1. Step one\n2. Step two\n", slug, desc, slug)
	} else if !strings.HasPrefix(strings.ReplaceAll(body, "\r\n", "\n"), "---\n") {
		body = fmt.Sprintf("---\nname: %s\ndescription: %q\n---\n\n%s\n", slug, desc, body)
	}

	skillsDirID := model.SysFolderSkillsID
	created, err := s.CreateNote(ctx, CreateNoteInput{
		Title:    slug,
		Content:  body,
		FolderID: &skillsDirID,
	})
	if err != nil {
		return nil, err
	}

	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	meta := model.SkillMeta{
		Slug:        slug,
		Description: desc,
		Enabled:     enabled,
		Targets:     in.Targets,
	}
	raw, _ := json.Marshal(meta)
	_, _ = s.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
		{Key: prefKeySkillMetaPrefix + created.ID, ValueJSON: string(raw), UpdatedAt: s.nowMs()},
	}, nil)
	_, _ = s.AutoSyncSkillsIfEnabled(ctx)

	return s.GetSkill(ctx, created.ID, "")
}

// UpdateSkill updates a skill's metadata (enabled/description/targets) and/or primary SKILL.md content.
func (s *Service) UpdateSkill(ctx context.Context, slugOrID string, in UpdateSkillInput) (*SkillDetail, error) {
	sk, err := s.GetSkill(ctx, slugOrID, "")
	if err != nil {
		return nil, err
	}
	if in.Content != nil {
		c := *in.Content
		if _, err := s.UpdateNote(ctx, sk.PrimaryNoteID, UpdateNoteInput{Content: &c}); err != nil {
			return nil, err
		}
	}

	meta := model.SkillMeta{
		Slug:           sk.Slug,
		Description:    sk.Description,
		Enabled:        sk.Enabled,
		Targets:        sk.Targets,
		BuiltinID:      sk.BuiltinID,
		BuiltinVersion: sk.BuiltinVersion,
	}
	if in.Description != nil {
		meta.Description = strings.TrimSpace(*in.Description)
	}
	if in.Enabled != nil {
		meta.Enabled = *in.Enabled
	}
	if in.SetTargets {
		meta.Targets = in.Targets
	}
	raw, _ := json.Marshal(meta)
	_, _ = s.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
		{Key: prefKeySkillMetaPrefix + sk.ID, ValueJSON: string(raw), UpdatedAt: s.nowMs()},
	}, nil)
	_, _ = s.AutoSyncSkillsIfEnabled(ctx)

	return s.GetSkill(ctx, sk.ID, "")
}

// DeleteSkill soft-deletes (or permanently deletes) a skill from Skills/.
func (s *Service) DeleteSkill(ctx context.Context, slugOrID string, permanent bool) error {
	sk, err := s.GetSkill(ctx, slugOrID, "")
	if err != nil {
		return err
	}
	if sk.IsMultiFile {
		// Delete child notes first, then skill subfolder.
		for _, f := range sk.FileContents {
			if f.NoteID != "" {
				_, _ = s.DeleteNote(ctx, f.NoteID, permanent)
			}
		}
		_, err = s.DeleteFolder(ctx, sk.ID, permanent)
		return err
	}
	_, err = s.DeleteNote(ctx, sk.PrimaryNoteID, permanent)
	return err
}

// ResetBuiltinSkill restores a bundled skill (`mote`, `mote-inbox-organizer`, `mote-workspace-lint`,
// `mote-agent-memory`) back to its embedded canonical version after recording a revision snapshot.
func (s *Service) ResetBuiltinSkill(ctx context.Context, slug string) (*SkillDetail, error) {
	if err := s.EnsureSystemSpaces(ctx); err != nil {
		return nil, err
	}
	norm := NormalizeSkillSlug(slug)
	found := false
	for _, b := range moteskills.BuiltinSkillSlugs() {
		if b == norm {
			found = true
			break
		}
	}
	if !found {
		return nil, &BadRequestError{Message: fmt.Sprintf("%q is not a built-in skill (available: %s)", slug, strings.Join(moteskills.BuiltinSkillSlugs(), ", "))}
	}
	nowMs := s.nowMs()
	skillsRoot := model.SysFolderSkillsID

	if norm == "mote" {
		if err := s.seedBuiltinSkills(ctx, true, nowMs); err != nil {
			return nil, err
		}
		_, _ = s.AutoSyncSkillsIfEnabled(ctx)
		return s.GetSkill(ctx, "mote", "")
	}

	var noteID string
	switch norm {
	case "mote-inbox-organizer":
		noteID = model.SysSkillInboxOrgNoteID
	case "mote-workspace-lint":
		noteID = model.SysSkillLintNoteID
	case "mote-agent-memory":
		noteID = model.SysSkillMemoryNoteID
	}
	raw, err := fs.ReadFile(moteskills.MoteSkillFS, norm+"/SKILL.md")
	if err != nil {
		return nil, err
	}
	if err := s.store.WithTx(ctx, func(tx db.Tx) error {
		return upsertBuiltinSkillNoteTx(ctx, tx, noteID, &skillsRoot, norm, string(raw), true, nowMs)
	}); err != nil {
		return nil, err
	}
	_, desc := parseSkillFrontmatter(string(raw))
	meta := model.SkillMeta{
		Slug:           norm,
		Description:    desc,
		Enabled:        true,
		BuiltinID:      norm,
		BuiltinVersion: moteskills.BuiltinSkillVersion,
	}
	encoded, _ := json.Marshal(meta)
	_, _ = s.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
		{Key: prefKeySkillMetaPrefix + noteID, ValueJSON: string(encoded), UpdatedAt: nowMs},
	}, nil)
	s.publish("note", noteID, "upsert")
	_, _ = s.AutoSyncSkillsIfEnabled(ctx)
	return s.GetSkill(ctx, noteID, "")
}

// SyncSkills exports enabled vault skills to external AI agent directories with .mote-skill.json safety guards.
func (s *Service) SyncSkills(ctx context.Context, in SyncSkillsInput) (*SyncSkillsResult, error) {
	if err := s.EnsureSystemSpaces(ctx); err != nil {
		return nil, err
	}
	cfg, err := s.getSkillSyncConfigForHome(ctx, in.HomeDirOverride)
	if err != nil {
		return nil, err
	}

	targetNames := in.Targets
	customDirs := cfg.CustomDirs
	if strings.TrimSpace(in.CustomDir) != "" {
		targetNames = nil
		customDirs = []string{in.CustomDir}
	} else if len(targetNames) == 0 {
		targetNames = cfg.EnabledTargets
	}

	targets, err := resolveSkillBaseTargets(targetNames, customDirs, in.HomeDirOverride)
	if err != nil {
		return nil, err
	}

	allSkills, err := s.loadAllSkillDetails(ctx, targets)
	if err != nil {
		return nil, err
	}

	skillFilter := strings.ToLower(strings.TrimSpace(in.Skill))
	activeSlugs := make(map[string]bool)
	var selected []SkillDetail
	for _, sk := range allSkills {
		if sk.Enabled {
			activeSlugs[sk.Slug] = true
		}
		if skillFilter != "" && skillFilter != "all" {
			if strings.EqualFold(sk.Slug, skillFilter) || sk.ID == in.Skill {
				selected = append(selected, sk)
			}
			continue
		}
		if sk.Enabled {
			selected = append(selected, sk)
		}
	}
	if skillFilter != "" && skillFilter != "all" && len(selected) == 0 {
		return nil, fmt.Errorf("%w: skill %q", ErrNotFound, in.Skill)
	}

	res := &SyncSkillsResult{
		DryRun:  in.DryRun,
		Results: []SyncSkillItemResult{},
	}
	nowMs := s.nowMs()

	for _, sk := range selected {
		for _, tgt := range targets {
			if len(sk.Targets) > 0 && tgt.Name != "custom" && !stringSliceContainsFold(sk.Targets, tgt.Name) {
				continue
			}
			destDir := filepath.Join(tgt.BaseDir, sk.Slug)
			curStatus := inspectSyncedSkillDir(destDir, sk.FileContents)

			item := SyncSkillItemResult{
				Slug:   sk.Slug,
				Target: tgt.Name,
				Dir:    destDir,
				Files:  sk.Files,
			}
			if curStatus == "synced" {
				item.Status = "up_to_date"
				res.Results = append(res.Results, item)
				continue
			}
			if curStatus == "unmanaged_conflict" && !in.Force {
				item.Status = "skipped_unmanaged"
				item.Error = "refusing to overwrite non-Mote directory (pass force=true to override)"
				res.Results = append(res.Results, item)
				continue
			}
			if in.DryRun {
				if curStatus == "not_installed" {
					item.Status = "would_install"
				} else {
					item.Status = "would_update"
				}
				res.Results = append(res.Results, item)
				continue
			}

			if err := writeManagedSkillDir(destDir, sk.Slug, sk.SHA256, sk.FileContents, nowMs); err != nil {
				item.Status = "error"
				item.Error = err.Error()
			} else if curStatus == "not_installed" {
				item.Status = "installed"
			} else {
				item.Status = "updated"
			}
			res.Results = append(res.Results, item)
		}
	}

	// Optional prune: remove Mote-managed skill dirs that were disabled or deleted in Mote.
	if in.Prune {
		for _, tgt := range targets {
			entries, readErr := os.ReadDir(tgt.BaseDir)
			if readErr != nil {
				continue
			}
			for _, ent := range entries {
				if !ent.IsDir() {
					continue
				}
				slug := ent.Name()
				if activeSlugs[slug] {
					continue
				}
				candDir := filepath.Join(tgt.BaseDir, slug)
				if !isMoteManagedSkillDir(candDir) {
					continue
				}
				prunedItem := SyncSkillItemResult{
					Slug:   slug,
					Target: tgt.Name,
					Dir:    candDir,
				}
				if in.DryRun {
					prunedItem.Status = "would_prune"
				} else if err := os.RemoveAll(candDir); err != nil {
					prunedItem.Status = "error"
					prunedItem.Error = err.Error()
				} else {
					prunedItem.Status = "pruned"
				}
				res.Pruned = append(res.Pruned, prunedItem)
			}
		}
	}

	return res, nil
}

func writeManagedSkillDir(destDir, slug, digest string, files []SkillFile, nowMs int64) error {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	for _, f := range files {
		cleanRel := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(f.RelPath, "\\", "/")), "/")
		targetPath := filepath.Join(destDir, filepath.FromSlash(cleanRel))
		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(targetPath, []byte(f.Content), 0o644); err != nil {
			return err
		}
	}
	mfBytes, _ := json.MarshalIndent(skillManifest{
		ManagedBy: "mote",
		Slug:      slug,
		SHA256:    digest,
		SyncedAt:  nowMs,
	}, "", "  ")
	return os.WriteFile(filepath.Join(destDir, skillManifestFileName), append(mfBytes, '\n'), 0o644)
}

// ImportSkillDir imports an external skill directory (containing SKILL.md + optional references/*) into Mote's Skills/.
func (s *Service) ImportSkillDir(ctx context.Context, srcDir, slugOverride string) (*SkillDetail, error) {
	if err := s.EnsureSystemSpaces(ctx); err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()
	absDir := expandUserPath(srcDir, home)
	skillMDPath := filepath.Join(absDir, "SKILL.md")
	rawMain, err := os.ReadFile(skillMDPath)
	if err != nil {
		return nil, &BadRequestError{Message: fmt.Sprintf("read %s: %v", skillMDPath, err)}
	}
	fmName, fmDesc := parseSkillFrontmatter(string(rawMain))
	slug := NormalizeSkillSlug(slugOverride)
	if slug == "" {
		slug = NormalizeSkillSlug(fmName)
	}
	if slug == "" {
		slug = NormalizeSkillSlug(filepath.Base(absDir))
	}
	if slug == "" {
		return nil, &BadRequestError{Message: "could not determine skill slug from directory"}
	}

	// Collect any extra markdown files under srcDir.
	var extraFiles []struct {
		relDir string
		name   string
		body   string
	}
	_ = filepath.WalkDir(absDir, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil || d.IsDir() {
			return nil
		}
		rel, rErr := filepath.Rel(absDir, p)
		if rErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == "SKILL.md" || relSlash == skillManifestFileName || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext != ".md" && ext != ".txt" {
			return nil
		}
		data, fErr := os.ReadFile(p)
		if fErr != nil {
			return nil
		}
		dirPart := path.Dir(relSlash)
		if dirPart == "." {
			dirPart = ""
		}
		extraFiles = append(extraFiles, struct {
			relDir string
			name   string
			body   string
		}{relDir: dirPart, name: d.Name(), body: string(data)})
		return nil
	})

	// If skill already exists, update its primary SKILL.md content cleanly.
	if existing, _ := s.GetSkill(ctx, slug, ""); existing != nil {
		c := string(rawMain)
		return s.UpdateSkill(ctx, existing.ID, UpdateSkillInput{
			Content:     &c,
			Description: &fmDesc,
		})
	}

	if len(extraFiles) == 0 {
		return s.CreateSkill(ctx, CreateSkillInput{
			Slug:        slug,
			Description: fmDesc,
			Content:     string(rawMain),
		})
	}

	// Multi-file skill import: create subfolder Skills/<slug>/ + SKILL.md + extra files.
	skillsRoot := model.SysFolderSkillsID
	subFolder, err := s.CreateFolder(ctx, CreateFolderInput{
		Name:     slug,
		ParentID: &skillsRoot,
		Icon:     "blocks",
	})
	if err != nil {
		return nil, err
	}
	if _, err := s.CreateNote(ctx, CreateNoteInput{
		Title:    "SKILL.md",
		Content:  string(rawMain),
		FolderID: &subFolder.ID,
	}); err != nil {
		return nil, err
	}
	folderCache := map[string]string{"": subFolder.ID}
	for _, ef := range extraFiles {
		targetFID := subFolder.ID
		if ef.relDir != "" {
			if cached, ok := folderCache[ef.relDir]; ok {
				targetFID = cached
			} else {
				createdDir, dErr := s.CreateFolder(ctx, CreateFolderInput{
					Name:     ef.relDir,
					ParentID: &subFolder.ID,
				})
				if dErr == nil && createdDir != nil {
					targetFID = createdDir.ID
					folderCache[ef.relDir] = targetFID
				}
			}
		}
		_, _ = s.CreateNote(ctx, CreateNoteInput{
			Title:    ef.name,
			Content:  ef.body,
			FolderID: &targetFID,
		})
	}
	meta := model.SkillMeta{
		Slug:        slug,
		Description: fmDesc,
		Enabled:     true,
	}
	encoded, _ := json.Marshal(meta)
	_, _ = s.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
		{Key: prefKeySkillMetaPrefix + subFolder.ID, ValueJSON: string(encoded), UpdatedAt: s.nowMs()},
	}, nil)
	_, _ = s.AutoSyncSkillsIfEnabled(ctx)
	return s.GetSkill(ctx, subFolder.ID, "")
}

func stringSliceContainsFold(list []string, target string) bool {
	for _, s := range list {
		if strings.EqualFold(strings.TrimSpace(s), strings.TrimSpace(target)) {
			return true
		}
	}
	return false
}
