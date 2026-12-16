package noteops_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func TestSystemSpacesBootstrapIdempotentAndProtected(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)

	if err := ops.EnsureSystemSpaces(ctx); err != nil {
		t.Fatalf("EnsureSystemSpaces first call: %v", err)
	}
	// Idempotent second call
	if err := ops.EnsureSystemSpaces(ctx); err != nil {
		t.Fatalf("EnsureSystemSpaces second call: %v", err)
	}

	// Verify built-in skills exist
	skillsRes, err := ops.ListSkills(ctx, t.TempDir())
	if err != nil {
		t.Fatalf("ListSkills: %v", err)
	}
	if len(skillsRes.Skills) != 4 {
		t.Fatalf("expected 4 built-in skills, got %d: %+v", len(skillsRes.Skills), skillsRes.Skills)
	}
	slugSet := map[string]bool{}
	for _, sk := range skillsRes.Skills {
		slugSet[sk.Slug] = true
		if sk.BuiltinID == "" {
			t.Errorf("expected skill %q to have builtin_id", sk.Slug)
		}
		if !sk.Enabled {
			t.Errorf("expected skill %q to be enabled by default", sk.Slug)
		}
	}
	for _, want := range []string{"mote", "mote-inbox-organizer", "mote-workspace-lint", "mote-agent-memory"} {
		if !slugSet[want] {
			t.Errorf("missing built-in skill %q", want)
		}
	}

	// Verify user edits to built-in skill survive EnsureSystemSpaces
	customBody := "---\nname: mote\ndescription: Custom edited Mote skill\n---\n\n# My Custom Mote Skill\n"
	if _, err := ops.UpdateSkill(ctx, "mote", noteops.UpdateSkillInput{Content: &customBody}); err != nil {
		t.Fatalf("UpdateSkill(mote): %v", err)
	}
	if err := ops.EnsureSystemSpaces(ctx); err != nil {
		t.Fatalf("EnsureSystemSpaces after edit: %v", err)
	}
	moteSkill, err := ops.GetSkill(ctx, "mote", t.TempDir())
	if err != nil {
		t.Fatalf("GetSkill(mote): %v", err)
	}
	if !strings.Contains(moteSkill.FileContents[0].Content, "My Custom Mote Skill") {
		t.Fatalf("EnsureSystemSpaces overwrote user edit to built-in skill: %q", moteSkill.FileContents[0].Content)
	}

	// ResetBuiltinSkill restores canonical content
	resetSkill, err := ops.ResetBuiltinSkill(ctx, "mote")
	if err != nil {
		t.Fatalf("ResetBuiltinSkill(mote): %v", err)
	}
	if strings.Contains(resetSkill.FileContents[0].Content, "My Custom Mote Skill") {
		t.Fatalf("ResetBuiltinSkill did not restore canonical content")
	}

	// Verify system folders and Memory collection cannot be deleted
	if _, err := ops.DeleteFolder(ctx, model.SysFolderInboxID, false); err == nil {
		t.Fatalf("expected deleting Inbox system folder to fail")
	}
	if _, err := ops.DeleteFolder(ctx, model.SysFolderSkillsID, false); err == nil {
		t.Fatalf("expected deleting Skills system folder to fail")
	}
	if _, err := ops.DeleteCollection(ctx, model.SysCollectionMemoryID, false); err == nil {
		t.Fatalf("expected deleting Memory system collection to fail")
	}

	// Verify lean Memory Collection schema: 5 properties (Kind, Source Agent, Status, Pinned, optional Project) & 3 saved views
	memCol, err := ops.GetCollection(ctx, model.SysCollectionMemoryID)
	if err != nil {
		t.Fatalf("GetCollection(Memory): %v", err)
	}
	if len(memCol.Properties) != 5 {
		t.Fatalf("expected 5 lean Memory properties, got %d", len(memCol.Properties))
	}
	for _, p := range memCol.Properties {
		switch p.ID {
		case model.SysMemoryPropScopeID, model.SysMemoryPropConfidenceID, model.SysMemoryPropLastVerifiedID, model.SysMemoryPropExternalRefID:
			t.Fatalf("retired hidden Memory property %q (%s) must not be seeded", p.Name, p.ID)
		}
	}
	if len(memCol.Views) != 3 {
		t.Fatalf("expected 3 lean Memory views, got %d", len(memCol.Views))
	}
}

func TestInboxTwoStageLifecycleSweepAndExemption(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)

	now := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	ops.SetNowFunc(func() time.Time { return now })

	if err := ops.EnsureSystemSpaces(ctx); err != nil {
		t.Fatalf("EnsureSystemSpaces: %v", err)
	}

	// Capture 3 memos: normal, starred (exempt), and one to graduate out
	normal, err := ops.CaptureInbox(ctx, noteops.CaptureInboxInput{
		Content: "Check SQLite WAL compaction #ops",
		Tags:    []string{"todo"},
	})
	if err != nil {
		t.Fatalf("CaptureInbox(normal): %v", err)
	}
	if normal.InboxState != model.InboxStateActive {
		t.Fatalf("expected active state, got %q", normal.InboxState)
	}

	starred, err := ops.CaptureInbox(ctx, noteops.CaptureInboxInput{
		Content: "Important pinned idea that should never auto-expire",
		Pinned:  true,
	})
	if err != nil {
		t.Fatalf("CaptureInbox(starred): %v", err)
	}
	if !starred.Pinned {
		t.Fatalf("expected starred note to be pinned")
	}

	graduate, err := ops.CaptureInbox(ctx, noteops.CaptureInboxInput{
		Title:   "Architecture RFC",
		Content: "Promote me to permanent Notes folder",
	})
	if err != nil {
		t.Fatalf("CaptureInbox(graduate): %v", err)
	}

	// Move `graduate` into a real user folder -> timers cleared
	projFolder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Projects"})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	moved, err := ops.TriageInboxItem(ctx, graduate.ID, noteops.TriageInboxInput{
		Action: "move",
		Folder: projFolder.ID,
	})
	if err != nil {
		t.Fatalf("TriageInboxItem(move): %v", err)
	}
	if moved.InboxState != "" || moved.InboxEnteredAt != nil || moved.InboxStageChangedAt != nil {
		t.Fatalf("expected cleared inbox metadata after move, got state=%q entered=%v stage=%v", moved.InboxState, moved.InboxEnteredAt, moved.InboxStageChangedAt)
	}

	// Advance +8 days (> 7d T1) -> normal becomes Stale, starred stays Active
	now = now.Add(8 * 24 * time.Hour)
	sweep1, err := ops.SweepInbox(ctx, false)
	if err != nil {
		t.Fatalf("SweepInbox(stage1): %v", err)
	}
	if len(sweep1.TransitionedIDs) != 1 || sweep1.TransitionedIDs[0] != normal.ID {
		t.Fatalf("expected only normal to transition to stale, got %+v", sweep1)
	}
	if sweep1.SkippedExempt != 1 {
		t.Fatalf("expected 1 exempt starred item skipped, got %d", sweep1.SkippedExempt)
	}

	listRes, err := ops.ListInbox(ctx, noteops.ListInboxInput{State: "all"})
	if err != nil {
		t.Fatalf("ListInbox: %v", err)
	}
	if listRes.ActiveCount != 1 || listRes.StaleCount != 1 {
		t.Fatalf("expected 1 active + 1 stale, got active=%d stale=%d", listRes.ActiveCount, listRes.StaleCount)
	}

	// Snooze restores Stale -> Active
	snoozed, err := ops.SnoozeInboxItem(ctx, normal.ID, 7)
	if err != nil {
		t.Fatalf("SnoozeInboxItem: %v", err)
	}
	if snoozed.InboxState != model.InboxStateActive {
		t.Fatalf("expected snoozed note back to active, got %q", snoozed.InboxState)
	}

	// Advance +8 days -> Stale again; then advance +31 days (> 30d T2) -> soft-deleted to Trash
	now = now.Add(8 * 24 * time.Hour)
	if _, err := ops.SweepInbox(ctx, false); err != nil {
		t.Fatalf("SweepInbox(re-stale): %v", err)
	}
	now = now.Add(31 * 24 * time.Hour)
	sweep2, err := ops.SweepInbox(ctx, false)
	if err != nil {
		t.Fatalf("SweepInbox(stage2): %v", err)
	}
	if len(sweep2.TrashedIDs) != 1 || sweep2.TrashedIDs[0] != normal.ID {
		t.Fatalf("expected normal to be soft-deleted to Trash, got %+v", sweep2)
	}

	// RestoreNote puts it back in Active with reset clock
	restored, err := ops.RestoreNote(ctx, normal.ID)
	if err != nil {
		t.Fatalf("RestoreNote: %v", err)
	}
	if restored.InboxState != model.InboxStateActive {
		t.Fatalf("expected restored inbox note to reset to active, got %q", restored.InboxState)
	}

	// Promote to Memory works and moves original memo to Trash
	memNote, err := ops.TriageInboxItem(ctx, restored.ID, noteops.TriageInboxInput{
		Action:     "promote_memory",
		MemoryKind: "decision",
	})
	if err != nil {
		t.Fatalf("TriageInboxItem(promote_memory): %v", err)
	}
	if memNote.DatabaseID == nil || *memNote.DatabaseID != model.SysCollectionMemoryID {
		t.Fatalf("expected promoted memory record in Memory collection, got db=%v", memNote.DatabaseID)
	}
}

func TestInboxPolicyDisallowsTurningOffAutoTransitions(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)

	base, err := ops.GetInboxPolicy(ctx)
	if err != nil {
		t.Fatalf("GetInboxPolicy: %v", err)
	}

	// Reject turning off master switch or either automatic transition stage.
	disabled := base
	disabled.Enabled = false
	if _, err := ops.UpdateInboxPolicy(ctx, disabled); err == nil {
		t.Fatalf("expected error when disabling inbox policy enabled=false")
	}

	zeroStale := base
	zeroStale.StaleAfterDays = 0
	if _, err := ops.UpdateInboxPolicy(ctx, zeroStale); err == nil {
		t.Fatalf("expected error when setting stale_after_days=0")
	}

	zeroDelete := base
	zeroDelete.AutoDeleteAfterDays = 0
	if _, err := ops.UpdateInboxPolicy(ctx, zeroDelete); err == nil {
		t.Fatalf("expected error when setting auto_delete_after_days=0")
	}

	// Legacy persisted pref with enabled=false / 0 days heals safely on read.
	if _, err := ops.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
		{
			Key:       "inbox.policy",
			ValueJSON: `{"enabled":false,"stale_after_days":0,"auto_delete_after_days":0,"delete_mode":"trash"}`,
			UpdatedAt: 1,
		},
	}, nil); err != nil {
		t.Fatalf("ApplyWorkspacePrefChanges: %v", err)
	}
	healed, err := ops.GetInboxPolicy(ctx)
	if err != nil {
		t.Fatalf("GetInboxPolicy(healed): %v", err)
	}
	if !healed.Enabled || healed.StaleAfterDays < 1 || healed.AutoDeleteAfterDays < 1 {
		t.Fatalf("expected legacy disabled policy to heal to mandatory defaults, got %+v", healed)
	}
}

func TestSkillsCRUDManagedSyncGuardAndImport(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)

	if err := ops.EnsureSystemSpaces(ctx); err != nil {
		t.Fatalf("EnsureSystemSpaces: %v", err)
	}

	// Create a custom skill
	created, err := ops.CreateSkill(ctx, noteops.CreateSkillInput{
		Slug:        "deploy-checklist",
		Description: "Pre-flight deployment verification steps",
		Content:     "---\nname: deploy-checklist\ndescription: Pre-flight deployment verification steps\n---\n\n# Deploy Checklist\n\n1. Run tests\n",
	})
	if err != nil {
		t.Fatalf("CreateSkill: %v", err)
	}
	if created.Slug != "deploy-checklist" {
		t.Fatalf("unexpected slug %q", created.Slug)
	}

	// Sync to a hermetic custom directory
	syncRoot := t.TempDir()
	res1, err := ops.SyncSkills(ctx, noteops.SyncSkillsInput{
		CustomDir: syncRoot,
	})
	if err != nil {
		t.Fatalf("SyncSkills first: %v", err)
	}
	if len(res1.Results) != 5 {
		t.Fatalf("expected 5 synced skills (4 builtin + 1 custom), got %d", len(res1.Results))
	}
	// Verify SKILL.md and .mote-skill.json exist
	skillMD := filepath.Join(syncRoot, "deploy-checklist", "SKILL.md")
	manifestPath := filepath.Join(syncRoot, "deploy-checklist", ".mote-skill.json")
	if _, err := os.Stat(skillMD); err != nil {
		t.Fatalf("missing synced SKILL.md: %v", err)
	}
	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("missing .mote-skill.json: %v", err)
	}
	var mf map[string]any
	if err := json.Unmarshal(manifestBytes, &mf); err != nil || mf["managed_by"] != "mote" {
		t.Fatalf("unexpected manifest: %s", string(manifestBytes))
	}

	// Second sync reports up_to_date
	res2, err := ops.SyncSkills(ctx, noteops.SyncSkillsInput{CustomDir: syncRoot})
	if err != nil {
		t.Fatalf("SyncSkills second: %v", err)
	}
	for _, r := range res2.Results {
		if r.Status != "up_to_date" {
			t.Errorf("expected up_to_date for %s, got %s", r.Slug, r.Status)
		}
	}

	// Safety guard: unmanaged directory without .mote-skill.json must NOT be overwritten unless Force=true
	unmanagedDir := filepath.Join(syncRoot, "unmanaged-skill")
	if err := os.MkdirAll(unmanagedDir, 0o755); err != nil {
		t.Fatalf("mkdir unmanaged: %v", err)
	}
	if err := os.WriteFile(filepath.Join(unmanagedDir, "SKILL.md"), []byte("DO NOT CLOBBER"), 0o644); err != nil {
		t.Fatalf("write unmanaged: %v", err)
	}
	if _, err := ops.CreateSkill(ctx, noteops.CreateSkillInput{
		Slug:    "unmanaged-skill",
		Content: "# Overwrite attempt\n",
	}); err != nil {
		t.Fatalf("CreateSkill(unmanaged-skill): %v", err)
	}
	resGuard, err := ops.SyncSkills(ctx, noteops.SyncSkillsInput{Skill: "unmanaged-skill", CustomDir: syncRoot})
	if err != nil {
		t.Fatalf("SyncSkills(guard): %v", err)
	}
	if len(resGuard.Results) != 1 || resGuard.Results[0].Status != "skipped_unmanaged" {
		t.Fatalf("expected skipped_unmanaged, got %+v", resGuard.Results)
	}
	raw, _ := os.ReadFile(filepath.Join(unmanagedDir, "SKILL.md"))
	if string(raw) != "DO NOT CLOBBER" {
		t.Fatalf("safety guard clobbered unmanaged file!")
	}
	// With Force=true it overrides and writes manifest
	resForce, err := ops.SyncSkills(ctx, noteops.SyncSkillsInput{Skill: "unmanaged-skill", CustomDir: syncRoot, Force: true})
	if err != nil {
		t.Fatalf("SyncSkills(force): %v", err)
	}
	if len(resForce.Results) != 1 || (resForce.Results[0].Status != "updated" && resForce.Results[0].Status != "installed") {
		t.Fatalf("expected updated/installed with force, got %+v", resForce.Results)
	}

	// Prune removes disabled Mote-managed skill, leaves unmanaged untouched
	disabled := false
	if _, err := ops.UpdateSkill(ctx, "deploy-checklist", noteops.UpdateSkillInput{Enabled: &disabled}); err != nil {
		t.Fatalf("disable deploy-checklist: %v", err)
	}
	resPrune, err := ops.SyncSkills(ctx, noteops.SyncSkillsInput{CustomDir: syncRoot, Prune: true})
	if err != nil {
		t.Fatalf("SyncSkills(prune): %v", err)
	}
	if len(resPrune.Pruned) != 1 || resPrune.Pruned[0].Slug != "deploy-checklist" {
		t.Fatalf("expected deploy-checklist pruned, got %+v", resPrune.Pruned)
	}
	if _, err := os.Stat(filepath.Join(syncRoot, "deploy-checklist")); !os.IsNotExist(err) {
		t.Fatalf("expected deploy-checklist dir removed")
	}

	// Import external skill directory into Mote Skills/
	extSkill := filepath.Join(t.TempDir(), "my-ext-skill")
	if err := os.MkdirAll(filepath.Join(extSkill, "references"), 0o755); err != nil {
		t.Fatalf("mkdir extSkill: %v", err)
	}
	_ = os.WriteFile(filepath.Join(extSkill, "SKILL.md"), []byte("---\nname: my-ext-skill\ndescription: Imported from disk\n---\n\n# External Skill\n"), 0o644)
	_ = os.WriteFile(filepath.Join(extSkill, "references", "guide.md"), []byte("# Extra Ref\n"), 0o644)

	imported, err := ops.ImportSkillDir(ctx, extSkill, "")
	if err != nil {
		t.Fatalf("ImportSkillDir: %v", err)
	}
	if imported.Slug != "my-ext-skill" || !imported.IsMultiFile || imported.FileCount != 2 {
		t.Fatalf("unexpected imported skill: %+v", imported)
	}
}

func TestWorkspaceLintAndAutoFix(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)

	if err := ops.EnsureSystemSpaces(ctx); err != nil {
		t.Fatalf("EnsureSystemSpaces: %v", err)
	}

	// 1. Target note for unlinked mention + orphan check
	target, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Electron Sidecar Architecture",
		Content: "Core design of the Go sidecar bridge.",
		Tags:    []string{"Architecture"},
	})
	if err != nil {
		t.Fatalf("CreateNote(target): %v", err)
	}
	// 2. Source note with broken wikilink, unlinked mention, and tag case drift ("architecture" vs "Architecture")
	_, err = ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Migration Notes",
		Content: "We rely on Electron Sidecar Architecture and reference [[Missing Ghost Doc]].",
		Tags:    []string{"architecture"},
	})
	if err != nil {
		t.Fatalf("CreateNote(source): %v", err)
	}
	// 3. Duplicate title
	_, err = ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Migration Notes",
		Content: "Second copy with same title.",
	})
	if err != nil {
		t.Fatalf("CreateNote(dup): %v", err)
	}

	report, err := ops.LintWorkspace(ctx, "all")
	if err != nil {
		t.Fatalf("LintWorkspace: %v", err)
	}
	cats := map[string]int{}
	for _, f := range report.Findings {
		cats[f.Category]++
	}
	if cats["broken_link"] == 0 {
		t.Errorf("expected broken_link finding, got %+v", cats)
	}
	if cats["unlinked_mention"] == 0 {
		t.Errorf("expected unlinked_mention finding for %q, got %+v", target.Title, cats)
	}
	if cats["duplicate_title"] == 0 {
		t.Errorf("expected duplicate_title finding, got %+v", cats)
	}

	// Apply safe auto-fixes (unlinked mentions + tag drift)
	dry, err := ops.ApplyLintFixes(ctx, noteops.ApplyLintFixesInput{Scope: "all", DryRun: true})
	if err != nil {
		t.Fatalf("ApplyLintFixes(dry): %v", err)
	}
	if dry.Count == 0 {
		t.Fatalf("expected at least 1 dry-run auto-fix")
	}
	applied, err := ops.ApplyLintFixes(ctx, noteops.ApplyLintFixesInput{Scope: "all", DryRun: false})
	if err != nil {
		t.Fatalf("ApplyLintFixes(apply): %v", err)
	}
	if applied.Count == 0 {
		t.Fatalf("expected at least 1 applied fix")
	}
}

func TestMemoryRecallSupersedeImportAndFencedExport(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)

	if err := ops.EnsureSystemSpaces(ctx); err != nil {
		t.Fatalf("EnsureSystemSpaces: %v", err)
	}

	m1, err := ops.Remember(ctx, noteops.RememberInput{
		Title:       "Prefer pnpm over npm in Mote",
		Content:     "Always run pnpm commands in desktop/.",
		Kind:        "preference",
		Scope:       "project",
		Project:     "Mote",
		SourceAgent: "claude",
		Confidence:  "high",
		Pinned:      true,
		Tags:        []string{"tooling"},
	})
	if err != nil {
		t.Fatalf("Remember(m1): %v", err)
	}
	m2, err := ops.Remember(ctx, noteops.RememberInput{
		Title:       "Global coffee preference",
		Content:     "Pour over light roast.",
		Kind:        "preference",
		Scope:       "global",
		SourceAgent: "manual",
		Confidence:  "low",
	})
	if err != nil {
		t.Fatalf("Remember(m2): %v", err)
	}

	// Recall prefers project-matched & pinned memory
	recalled, err := ops.RecallMemories(ctx, noteops.RecallMemoriesInput{
		Query:   "pnpm desktop preference",
		Project: "Mote",
		Limit:   5,
	})
	if err != nil {
		t.Fatalf("RecallMemories: %v", err)
	}
	if len(recalled.Items) == 0 || recalled.Items[0].ID != m1.ID {
		t.Fatalf("expected m1 ranked first in recall, got %+v", recalled.Items)
	}

	// Supersede m2 -> m2 becomes superseded and excluded from default active recall
	m3, err := ops.SupersedeMemory(ctx, m2.ID, noteops.RememberInput{
		Title:       "Global coffee preference v2",
		Content:     "Espresso tonic in summer.",
		Kind:        "preference",
		Scope:       "global",
		SourceAgent: "manual",
	})
	if err != nil {
		t.Fatalf("SupersedeMemory: %v", err)
	}
	oldLoaded, err := ops.GetMemory(ctx, m2.ID)
	if err != nil {
		t.Fatalf("GetMemory(m2): %v", err)
	}
	if oldLoaded.Status != "superseded" {
		t.Fatalf("expected superseded status on m2, got %q", oldLoaded.Status)
	}
	if m3.Status != "active" {
		t.Fatalf("expected active status on replacement m3, got %q", m3.Status)
	}

	// Verify memory refreshes last_verified
	verified, err := ops.VerifyMemory(ctx, m1.ID)
	if err != nil {
		t.Fatalf("VerifyMemory: %v", err)
	}
	if verified.LastVerified == "" {
		t.Fatalf("expected last_verified set")
	}

	// Hermetic external import from fake home dir (Claude + Cursor + Codex)
	fakeHome := t.TempDir()
	claudeDir := filepath.Join(fakeHome, ".claude")
	_ = os.MkdirAll(claudeDir, 0o755)
	_ = os.WriteFile(filepath.Join(claudeDir, "CLAUDE.md"), []byte("# Claude Rules\n\n## Code Style\nKeep Go functions concise and clear.\n\n## Testing\nAlways run go test before committing.\n"), 0o644)

	imp1, err := ops.ImportExternalMemories(ctx, noteops.ImportExternalMemoriesInput{
		From:            []string{"claude"},
		HomeDirOverride: fakeHome,
	})
	if err != nil {
		t.Fatalf("ImportExternalMemories first: %v", err)
	}
	if imp1.Imported == 0 {
		t.Fatalf("expected imported memories from fake CLAUDE.md, got %+v", imp1)
	}
	// Deduplicated second import should not create duplicates
	imp2, err := ops.ImportExternalMemories(ctx, noteops.ImportExternalMemoriesInput{
		From:            []string{"claude"},
		HomeDirOverride: fakeHome,
	})
	if err != nil {
		t.Fatalf("ImportExternalMemories second: %v", err)
	}
	if imp2.Imported != 0 {
		t.Fatalf("expected 0 newly imported on duplicate pass, got %+v", imp2)
	}

	// Fenced export preserves user prose and does NOT re-import on subsequent ImportExternalMemories
	exportPath := filepath.Join(fakeHome, ".claude", "CLAUDE.md")
	expRes, err := ops.ExportMemories(ctx, noteops.ExportMemoriesInput{
		FilePath:   exportPath,
		PinnedOnly: true,
	})
	if err != nil {
		t.Fatalf("ExportMemories: %v", err)
	}
	if len(expRes.Results) != 1 || expRes.Results[0].Status != "updated" {
		t.Fatalf("unexpected export result: %+v", expRes)
	}
	exportedBytes, _ := os.ReadFile(exportPath)
	exportedStr := string(exportedBytes)
	if !strings.Contains(exportedStr, "Keep Go functions concise") ||
		!strings.Contains(exportedStr, "<!-- mote:memory:start -->") ||
		!strings.Contains(exportedStr, "Prefer pnpm over npm in Mote") {
		t.Fatalf("unexpected exported CLAUDE.md content:\n%s", exportedStr)
	}

	// Re-import after export -> zero echo imports!
	imp3, err := ops.ImportExternalMemories(ctx, noteops.ImportExternalMemoriesInput{
		From:            []string{"claude"},
		HomeDirOverride: fakeHome,
	})
	if err != nil {
		t.Fatalf("ImportExternalMemories after export: %v", err)
	}
	if imp3.Imported != 0 {
		t.Fatalf("fenced mote:memory block echoed back into import! %+v", imp3)
	}
}

func TestParityTrashStatusAndGraph(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)

	if err := ops.EnsureSystemSpaces(ctx); err != nil {
		t.Fatalf("EnsureSystemSpaces: %v", err)
	}
	a, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Alpha", Content: "Links to [[Beta]]."})
	if err != nil {
		t.Fatalf("CreateNote(Alpha): %v", err)
	}
	b, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Beta", Content: "Target note."})
	if err != nil {
		t.Fatalf("CreateNote(Beta): %v", err)
	}
	c, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Gamma", Content: "Unconnected note."})
	if err != nil {
		t.Fatalf("CreateNote(Gamma): %v", err)
	}
	if _, err := ops.DeleteNote(ctx, c.ID, false); err != nil {
		t.Fatalf("DeleteNote(Gamma): %v", err)
	}

	trash, err := ops.ListTrash(ctx, noteops.VisibilityAll)
	if err != nil {
		t.Fatalf("ListTrash: %v", err)
	}
	if len(trash.Notes) != 1 || trash.Notes[0].ID != c.ID {
		t.Fatalf("expected Gamma in trash, got %+v", trash)
	}

	status, err := ops.GetWorkspaceStatus(ctx)
	if err != nil {
		t.Fatalf("GetWorkspaceStatus: %v", err)
	}
	if status.SkillsCount != 4 || status.TrashTotal < 1 {
		t.Fatalf("unexpected workspace status: %+v", status)
	}

	graph, err := ops.GetGraph(ctx, a.ID, 1, noteops.VisibilityAll)
	if err != nil {
		t.Fatalf("GetGraph: %v", err)
	}
	nodeIDs := map[string]bool{}
	for _, nd := range graph.Nodes {
		nodeIDs[nd.ID] = true
	}
	if !nodeIDs[a.ID] || !nodeIDs[b.ID] {
		t.Fatalf("expected Alpha and Beta in 1-hop graph around Alpha, got %+v", graph)
	}
}


func TestSkillsMachineLocalConfigAutoDetectAndAutoSync(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)
	dataDir := t.TempDir()
	ops.SetDataDir(dataDir)

	if err := ops.EnsureSystemSpaces(ctx); err != nil {
		t.Fatalf("EnsureSystemSpaces: %v", err)
	}

	// 1. skills.sync_config MUST NOT exist in synced workspace_prefs!
	prefs, err := ops.ListWorkspacePrefs(ctx)
	if err != nil {
		t.Fatalf("ListWorkspacePrefs: %v", err)
	}
	if _, leaked := prefs["skills.sync_config"]; leaked {
		t.Fatalf("skills.sync_config must stay machine-local and NOT be written to synced workspace_prefs")
	}

	// 2. Auto-detect installed apps on a hermetic fake HOME containing ONLY .claude and .cursor
	fakeHome := t.TempDir()
	_ = os.MkdirAll(filepath.Join(fakeHome, ".claude"), 0o755)
	_ = os.MkdirAll(filepath.Join(fakeHome, ".cursor"), 0o755)

	listRes, err := ops.ListSkills(ctx, fakeHome)
	if err != nil {
		t.Fatalf("ListSkills(fakeHome): %v", err)
	}
	detectedSet := map[string]bool{}
	for _, tgt := range listRes.Targets {
		if tgt.Detected {
			detectedSet[tgt.Name] = true
		}
	}
	if !detectedSet["claude"] || !detectedSet["cursor"] || detectedSet["codex"] || detectedSet["windsurf"] {
		t.Fatalf("unexpected detected targets: %+v", detectedSet)
	}
	if len(listRes.Config.EnabledTargets) != 2 {
		t.Fatalf("expected default enabled_targets to match 2 detected apps (claude, cursor), got %+v", listRes.Config.EnabledTargets)
	}

	// 3. Persist machine-local config with AutoSync=true and hermetic custom dir -> edits auto-sync!
	autoSyncDir := t.TempDir()
	if _, err := ops.UpdateSkillSyncConfig(ctx, model.SkillSyncConfig{
		EnabledTargets: []string{},
		CustomDirs:     []string{autoSyncDir},
		AutoSync:       true,
	}); err != nil {
		t.Fatalf("UpdateSkillSyncConfig: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "skills_sync_local.json")); err != nil {
		t.Fatalf("expected machine-local skills_sync_local.json: %v", err)
	}
	// Verify still zero leakage into workspace_prefs
	prefsAfter, _ := ops.ListWorkspacePrefs(ctx)
	if _, leaked := prefsAfter["skills.sync_config"]; leaked {
		t.Fatalf("UpdateSkillSyncConfig leaked into workspace_prefs!")
	}
	// Enabling AutoSync should have synced built-in skills immediately
	if _, err := os.Stat(filepath.Join(autoSyncDir, "mote", "SKILL.md")); err != nil {
		t.Fatalf("expected AutoSync to write built-in mote skill: %v", err)
	}
	// Creating & editing a custom skill via UpdateNote should auto-sync too!
	sk, err := ops.CreateSkill(ctx, noteops.CreateSkillInput{
		Slug:    "auto-synced-skill",
		Content: "# Initial Auto Sync\n",
	})
	if err != nil {
		t.Fatalf("CreateSkill: %v", err)
	}
	if _, err := os.Stat(filepath.Join(autoSyncDir, "auto-synced-skill", "SKILL.md")); err != nil {
		t.Fatalf("expected CreateSkill to trigger AutoSync: %v", err)
	}
	updatedBody := "---\nname: auto-synced-skill\ndescription: Updated body\n---\n\n# Updated Auto Sync V2\n"
	if _, err := ops.UpdateNote(ctx, sk.PrimaryNoteID, noteops.UpdateNoteInput{Content: &updatedBody}); err != nil {
		t.Fatalf("UpdateNote on skill: %v", err)
	}
	syncedRaw, err := os.ReadFile(filepath.Join(autoSyncDir, "auto-synced-skill", "SKILL.md"))
	if err != nil || !strings.Contains(string(syncedRaw), "Updated Auto Sync V2") {
		t.Fatalf("expected UpdateNote on skill to trigger AutoSync, got (%v): %s", err, string(syncedRaw))
	}
}

func TestMemoryMultilingualHybridRecallAndDedup(t *testing.T) {
	ctx := context.Background()
	ops, _, _ := setupNoteOps(t)

	if err := ops.EnsureSystemSpaces(ctx); err != nil {
		t.Fatalf("EnsureSystemSpaces: %v", err)
	}

	// Seed multilingual memories across projects & agents
	mIcon, err := ops.Remember(ctx, noteops.RememberInput{
		Title:       "禁止使用 sparkles 图标",
		Content:     "桌面端所有页面与工具栏均不可使用 lucide sparkles 图标。",
		Kind:        "rule",
		Project:     "Mote",
		SourceAgent: "claude",
		Tags:        []string{"ux", "icons"},
	})
	if err != nil || mIcon.Deduplicated {
		t.Fatalf("Remember(mIcon): err=%v item=%+v", err, mIcon)
	}

	mCheckbox, err := ops.Remember(ctx, noteops.RememberInput{
		Title:       "前端采用 Tahoe 玻璃拟态风格与统一圆角 Checkbox",
		Content:     "所有勾选框必须复用统一的 macOS 26 Tahoe 圆形 Checkbox 组件。",
		Kind:        "preference",
		Project:     "Mote",
		SourceAgent: "agy",
		Tags:        []string{"ui", "checkbox"},
	})
	if err != nil {
		t.Fatalf("Remember(mCheckbox): %v", err)
	}

	// Unrelated Pinned memory in same project
	_, err = ops.Remember(ctx, noteops.RememberInput{
		Title:       "Prefer pnpm over npm in Mote",
		Content:     "Always run pnpm commands inside desktop/.",
		Kind:        "preference",
		Project:     "Mote",
		SourceAgent: "codex",
		Pinned:      true,
	})
	if err != nil {
		t.Fatalf("Remember(pnpm): %v", err)
	}

	// Non-pinned memory in a different project (should not leak into empty-query Mote context pack)
	mOther, err := ops.Remember(ctx, noteops.RememberInput{
		Title:       "Deploy OtherRepo on Kubernetes",
		Content:     "Use helm chart v3.",
		Kind:        "project",
		Project:     "OtherRepo",
		SourceAgent: "cursor",
	})
	if err != nil {
		t.Fatalf("Remember(mOther): %v", err)
	}

	// 1. Natural-language unspaced Chinese query should rank the matching Chinese memory #1
	//    ahead of unrelated Pinned memories.
	recCJK, err := ops.RecallMemories(ctx, noteops.RecallMemoriesInput{
		Query:   "不要用哪些图标",
		Project: "Mote",
		Limit:   5,
	})
	if err != nil {
		t.Fatalf("RecallMemories(CJK): %v", err)
	}
	if len(recCJK.Items) == 0 || recCJK.Items[0].ID != mIcon.ID {
		t.Fatalf("expected Chinese icon rule ranked #1 for '不要用哪些图标', got %+v", recCJK.Items)
	}

	// 2. Mixed CJK + English query ranks Checkbox preference #1.
	recMixed, err := ops.RecallMemories(ctx, noteops.RecallMemoriesInput{
		Query:   "前端样式Checkbox规范",
		Project: "Mote",
		Limit:   5,
	})
	if err != nil {
		t.Fatalf("RecallMemories(mixed): %v", err)
	}
	if len(recMixed.Items) == 0 || recMixed.Items[0].ID != mCheckbox.ID {
		t.Fatalf("expected Checkbox memory ranked #1 for mixed query, got %+v", recMixed.Items)
	}

	// 3. Empty-query project context pack excludes unrelated non-pinned project memories.
	recPack, err := ops.RecallMemories(ctx, noteops.RecallMemoriesInput{
		Project: "Mote",
		Limit:   10,
	})
	if err != nil {
		t.Fatalf("RecallMemories(pack): %v", err)
	}
	for _, it := range recPack.Items {
		if it.ID == mOther.ID {
			t.Fatalf("unrelated project memory %q leaked into Mote context pack", it.Title)
		}
	}

	// 4. Cross-agent exact normalized-title deduplication (punctuation/whitespace ignored, tags merged, pinned promoted).
	dupExact, err := ops.Remember(ctx, noteops.RememberInput{
		Title:       "禁止使用sparkles图标！",
		Content:     "桌面端与所有弹窗均不可使用 lucide sparkles 图标（Cursor 复核确认）。",
		Kind:        "rule",
		Project:     "Mote",
		SourceAgent: "cursor",
		Pinned:      true,
		Tags:        []string{"UX", "guardrail"},
	})
	if err != nil {
		t.Fatalf("Remember(dupExact): %v", err)
	}
	if !dupExact.Deduplicated || dupExact.ID != mIcon.ID {
		t.Fatalf("expected exact normalized dedup onto %s, got id=%s dedup=%v", mIcon.ID, dupExact.ID, dupExact.Deduplicated)
	}
	if dupExact.Title != mIcon.Title {
		t.Fatalf("expected original title preserved for wikilink stability (%q), got %q", mIcon.Title, dupExact.Title)
	}
	if !dupExact.Pinned {
		t.Fatalf("expected Pinned promoted to true on upsert")
	}
	if !strings.Contains(dupExact.Content, "Cursor 复核确认") {
		t.Fatalf("expected content updated on upsert, got %q", dupExact.Content)
	}
	if len(dupExact.Tags) != 3 { // ux, icons, guardrail (UX deduplicated case-insensitively)
		t.Fatalf("expected 3 merged tags, got %+v", dupExact.Tags)
	}

	// 5. High-similarity near-duplicate within same project & kind merges cleanly.
	mBase, err := ops.Remember(ctx, noteops.RememberInput{
		Title:       "前端界面不要使用 sparkles 图标",
		Kind:        "rule",
		Project:     "DesignSys",
		SourceAgent: "claude",
	})
	if err != nil || mBase.Deduplicated {
		t.Fatalf("Remember(mBase): err=%v item=%+v", err, mBase)
	}
	mNear, err := ops.Remember(ctx, noteops.RememberInput{
		Title:       "前端不要使用 sparkles 图标",
		Content:     "统一改用清晰语义图标。",
		Kind:        "rule",
		Project:     "DesignSys",
		SourceAgent: "codex",
	})
	if err != nil {
		t.Fatalf("Remember(mNear): %v", err)
	}
	if !mNear.Deduplicated || mNear.ID != mBase.ID {
		t.Fatalf("expected near-duplicate dedup onto %s, got id=%s dedup=%v", mBase.ID, mNear.ID, mNear.Deduplicated)
	}

	// 6. Digit-identity guard: versioned/numeric titles MUST NOT falsely merge.
	mGo23, err := ops.Remember(ctx, noteops.RememberInput{
		Title:   "Use Go runtime version 1.23",
		Kind:    "project",
		Project: "Backend",
	})
	if err != nil {
		t.Fatalf("Remember(mGo23): %v", err)
	}
	mGo24, err := ops.Remember(ctx, noteops.RememberInput{
		Title:   "Use Go runtime version 1.24",
		Kind:    "project",
		Project: "Backend",
	})
	if err != nil {
		t.Fatalf("Remember(mGo24): %v", err)
	}
	if mGo24.Deduplicated || mGo24.ID == mGo23.ID {
		t.Fatalf("digit-guarded memories falsely merged: %+v vs %+v", mGo23, mGo24)
	}

	// 7. Different-project guard: identical titles in different projects MUST NOT merge.
	mAlpha, err := ops.Remember(ctx, noteops.RememberInput{
		Title:   "Use PostgreSQL in production",
		Kind:    "decision",
		Project: "Alpha",
	})
	if err != nil {
		t.Fatalf("Remember(mAlpha): %v", err)
	}
	mBeta, err := ops.Remember(ctx, noteops.RememberInput{
		Title:   "Use PostgreSQL in production",
		Kind:    "decision",
		Project: "Beta",
	})
	if err != nil {
		t.Fatalf("Remember(mBeta): %v", err)
	}
	if mBeta.Deduplicated || mBeta.ID == mAlpha.ID {
		t.Fatalf("different-project memories falsely merged: %+v vs %+v", mAlpha, mBeta)
	}

	// 8. ForceNew bypasses dedup; SupersedeMemory with same title creates replacement cleanly.
	mForced, err := ops.Remember(ctx, noteops.RememberInput{
		Title:    "Use PostgreSQL in production",
		Kind:     "decision",
		Project:  "Beta",
		ForceNew: true,
	})
	if err != nil || mForced.Deduplicated || mForced.ID == mBeta.ID {
		t.Fatalf("ForceNew should create a distinct entry, got err=%v item=%+v", err, mForced)
	}
	mSup, err := ops.SupersedeMemory(ctx, mAlpha.ID, noteops.RememberInput{
		Title:   "Use PostgreSQL in production",
		Content: "Upgraded to PostgreSQL 17 with pgvector.",
	})
	if err != nil || mSup.ID == mAlpha.ID {
		t.Fatalf("SupersedeMemory with same title failed: err=%v sup=%+v", err, mSup)
	}
	oldAlpha, err := ops.GetMemory(ctx, mAlpha.ID)
	if err != nil || oldAlpha.Status != "superseded" {
		t.Fatalf("expected old Alpha superseded, got err=%v status=%q", err, oldAlpha.Status)
	}
}
