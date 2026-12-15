package noteops

import (
	"context"
	"encoding/json"
	"io/fs"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
	moteskills "github.com/Lynrando/Mote/skills"
)

const (
	prefKeySystemSpacesBootstrapped = "system.spaces_bootstrapped_v1"
	prefKeyInboxPolicy              = "inbox.policy"
	prefKeySkillsSyncConfig         = "skills.sync_config"
	prefKeySkillMetaPrefix          = "skill.meta."
)

// EnsureSystemSpaces idempotently initializes Mote's built-in system containers:
//   - Inbox system folder (SysFolderInboxID)
//   - Skills system folder (SysFolderSkillsID) + 4 canonical built-in skills on first bootstrap
//   - Memory system Collection (SysCollectionMemoryID) with 9 structured properties and 4 saved views
//
// Safe to call repeatedly at startup or before Inbox/Skills/Memory operations; never overwrites
// user edits and respects user deletions of individual built-in skills after initial seeding.
func (s *Service) EnsureSystemSpaces(ctx context.Context) error {
	nowMs := s.nowMs()
	prefs, err := s.ListWorkspacePrefs(ctx)
	if err != nil {
		return err
	}
	alreadyBootstrapped := false
	if _, ok := prefs[prefKeySystemSpacesBootstrapped]; ok {
		alreadyBootstrapped = true
	}

	mutated := false

	// 1. Ensure Inbox & Skills system folders.
	if err := s.store.WithTx(ctx, func(tx db.Tx) error {
		if err := ensureSystemFolderTx(ctx, tx, model.SysFolderInboxID, "Inbox", "inbox", "00", nowMs, &mutated); err != nil {
			return err
		}
		if err := ensureSystemFolderTx(ctx, tx, model.SysFolderSkillsID, "Skills", "blocks", "01", nowMs, &mutated); err != nil {
			return err
		}
		if err := ensureMemoryCollectionTx(ctx, tx, nowMs, &mutated); err != nil {
			return err
		}
		return nil
	}); err != nil {
		return err
	}

	// 2. Seed default bundled skills into Skills/ only on first bootstrap (or if Skills folder has zero skills and never seeded).
	if !alreadyBootstrapped {
		if err := s.seedBuiltinSkills(ctx, false, nowMs); err != nil {
			return err
		}
		mutated = true
		_, _ = s.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
			{
				Key:       prefKeySystemSpacesBootstrapped,
				ValueJSON: `{"version":"` + moteskills.BuiltinSkillVersion + `"}`,
				UpdatedAt: nowMs,
			},
		}, nil)
	}

	// 3. Ensure default InboxPolicy pref exists if absent (synced across devices).
	// NOTE: skills.sync_config is intentionally machine-local (<data_dir>/skills_sync_local.json)
	// and MUST NOT be written into synced workspace_prefs so per-machine installed AI apps
	// and local filesystem paths never collide across computers.
	if _, ok := prefs[prefKeyInboxPolicy]; !ok {
		if b, mErr := json.Marshal(model.DefaultInboxPolicy()); mErr == nil {
			_, _ = s.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
				{
					Key:       prefKeyInboxPolicy,
					ValueJSON: string(b),
					UpdatedAt: nowMs,
				},
			}, nil)
		}
	}

	if mutated {
		s.publish("workspace", "system_spaces", "upsert")
	}
	return nil
}

func ensureSystemFolderTx(ctx context.Context, tx db.Tx, id, name, icon, sortOrder string, nowMs int64, mutated *bool) error {
	existing, err := tx.GetFolder(ctx, id)
	if err != nil {
		return err
	}
	if existing != nil && existing.DeletedAt == nil {
		return nil
	}
	createdAt := nowMs
	if existing != nil && existing.CreatedAt > 0 {
		createdAt = existing.CreatedAt
	}
	*mutated = true
	return tx.UpsertFolder(ctx, model.Folder{
		ID:        id,
		ParentID:  nil,
		Name:      name,
		Icon:      icon,
		SortOrder: sortOrder,
		CreatedAt: createdAt,
		UpdatedAt: nowMs,
		DeletedAt: nil,
	})
}

func memoryOptionJSON(opts []PropertyOption) string {
	return memoryOptionJSONWithVisibility(opts, "")
}

func memoryOptionJSONWithVisibility(opts []PropertyOption, visibility string) string {
	m := make(map[string]PropertyOption, len(opts))
	for _, o := range opts {
		m[o.ID] = o
	}
	payload := map[string]any{"options": m}
	if visibility != "" {
		payload["visibility"] = visibility
	}
	b, _ := json.Marshal(payload)
	return string(b)
}

func ensureMemoryCollectionTx(ctx context.Context, tx db.Tx, nowMs int64, mutated *bool) error {
	existing, err := tx.GetDatabase(ctx, model.SysCollectionMemoryID)
	if err != nil {
		return err
	}
	if existing == nil || existing.DeletedAt != nil {
		createdAt := nowMs
		if existing != nil && existing.CreatedAt > 0 {
			createdAt = existing.CreatedAt
		}
		*mutated = true
		if err := tx.UpsertDatabase(ctx, model.Database{
			ID:              model.SysCollectionMemoryID,
			FolderID:        nil,
			Name:            "Memory",
			Icon:            "brain",
			Description:     "Unified long-term memories shared across Mote and external AI agents.",
			SystemPropsJSON: model.EncodeCollectionSystemProps(model.DefaultCollectionSystemProps()),
			SortOrder:       "02",
			CreatedAt:       createdAt,
			UpdatedAt:       nowMs,
			DeletedAt:       nil,
		}); err != nil {
			return err
		}
	}

	dbID := model.SysCollectionMemoryID
	propSpecs := []model.PropertyDefinition{
		{
			ID:         model.SysMemoryPropKindID,
			DatabaseID: &dbID,
			Name:       "Kind",
			Type:       model.PropTypeSelect,
			ConfigJSON: memoryOptionJSON([]PropertyOption{
				{ID: "preference", Label: "Preference", Color: "blue", Order: "a0"},
				{ID: "fact", Label: "Fact", Color: "emerald", Order: "a1"},
				{ID: "decision", Label: "Decision", Color: "violet", Order: "a2"},
				{ID: "project", Label: "Project", Color: "amber", Order: "a3"},
				{ID: "workflow", Label: "Workflow", Color: "teal", Order: "a4"},
				{ID: "person", Label: "Person", Color: "rose", Order: "a5"},
				{ID: "rule", Label: "Rule", Color: "orange", Order: "a6"},
			}),
			SortOrder: "a0",
		},
		{
			ID:         model.SysMemoryPropScopeID,
			DatabaseID: &dbID,
			Name:       "Scope",
			Type:       model.PropTypeSelect,
			ConfigJSON: memoryOptionJSONWithVisibility([]PropertyOption{
				{ID: "global", Label: "Global", Color: "indigo", Order: "a0"},
				{ID: "project", Label: "Project", Color: "blue", Order: "a1"},
				{ID: "temporary", Label: "Temporary", Color: "amber", Order: "a2"},
			}, model.PropVisibilityAlwaysHide),
			SortOrder: "a5",
		},
		{
			ID:         model.SysMemoryPropProjectID,
			DatabaseID: &dbID,
			Name:       "Project",
			Type:       model.PropTypeText,
			ConfigJSON: `{"visibility":"hide_when_empty"}`,
			SortOrder:  "a4",
		},
		{
			ID:         model.SysMemoryPropSourceAgentID,
			DatabaseID: &dbID,
			Name:       "Source Agent",
			Type:       model.PropTypeSelect,
			ConfigJSON: memoryOptionJSON([]PropertyOption{
				{ID: "manual", Label: "Manual", Color: "blue", Order: "a0"},
				{ID: "claude", Label: "Claude Code", Color: "orange", Order: "a1"},
				{ID: "cursor", Label: "Cursor", Color: "violet", Order: "a2"},
				{ID: "codex", Label: "Codex", Color: "emerald", Order: "a3"},
				{ID: "agy", Label: "Antigravity", Color: "indigo", Order: "a4"},
				{ID: "opencode", Label: "OpenCode", Color: "teal", Order: "a5"},
				{ID: "other", Label: "Other", Color: "amber", Order: "a6"},
			}),
			SortOrder: "a1",
		},
		{
			ID:         model.SysMemoryPropStatusID,
			DatabaseID: &dbID,
			Name:       "Status",
			Type:       model.PropTypeStatus,
			ConfigJSON: memoryOptionJSON([]PropertyOption{
				{ID: "active", Label: "Active", Color: "emerald", Order: "a0", Group: model.StatusGroupInProgress},
				{ID: "needs_review", Label: "Needs Review", Color: "amber", Order: "a1", Group: model.StatusGroupTodo},
				{ID: "superseded", Label: "Superseded", Color: "rose", Order: "a2", Group: model.StatusGroupComplete},
				{ID: "archived", Label: "Archived", Color: "blue", Order: "a3", Group: model.StatusGroupComplete},
			}),
			SortOrder: "a2",
		},
		{
			ID:         model.SysMemoryPropConfidenceID,
			DatabaseID: &dbID,
			Name:       "Confidence",
			Type:       model.PropTypeSelect,
			ConfigJSON: memoryOptionJSONWithVisibility([]PropertyOption{
				{ID: "high", Label: "High", Color: "emerald", Order: "a0"},
				{ID: "medium", Label: "Medium", Color: "amber", Order: "a1"},
				{ID: "low", Label: "Low", Color: "rose", Order: "a2"},
			}, model.PropVisibilityAlwaysHide),
			SortOrder: "a6",
		},
		{
			ID:         model.SysMemoryPropPinnedID,
			DatabaseID: &dbID,
			Name:       "Pinned",
			Type:       model.PropTypeCheckbox,
			ConfigJSON: `{}`,
			SortOrder:  "a3",
		},
		{
			ID:         model.SysMemoryPropLastVerifiedID,
			DatabaseID: &dbID,
			Name:       "Last Verified",
			Type:       model.PropTypeDate,
			ConfigJSON: `{"visibility":"always_hide"}`,
			SortOrder:  "a7",
		},
		{
			ID:         model.SysMemoryPropExternalRefID,
			DatabaseID: &dbID,
			Name:       "External Ref",
			Type:       model.PropTypeText,
			ConfigJSON: `{"visibility":"always_hide"}`,
			SortOrder:  "a8",
		},
	}

	for _, p := range propSpecs {
		cur, gErr := tx.GetPropertyDef(ctx, p.ID)
		if gErr != nil {
			return gErr
		}
		if cur != nil && cur.DeletedAt == nil {
			continue
		}
		p.CreatedAt = nowMs
		p.UpdatedAt = nowMs
		*mutated = true
		if err := tx.UpsertPropertyDef(ctx, p); err != nil {
			return err
		}
	}

	// Lean default visible columns: 4 core fields upfront (no horizontal scrolling clutter).
	// Secondary metadata (Scope, Confidence, Last Verified, External Ref) remains available under hidden properties & CLI/MCP.
	defaultVisible := `["` + model.SysMemoryPropKindID + `","` + model.SysMemoryPropSourceAgentID + `","` + model.SysMemoryPropStatusID + `","` + model.SysMemoryPropPinnedID + `"]`
	viewSpecs := []model.View{
		{
			ID:               model.SysMemoryViewActiveID,
			DatabaseID:       &dbID,
			Name:             "Active",
			ViewType:         "table",
			FilterJSON:       `{"conjunction":"and","rules":[{"prop":"` + model.SysMemoryPropStatusID + `","op":"neq","value":"archived"},{"prop":"` + model.SysMemoryPropStatusID + `","op":"neq","value":"superseded"}]}`,
			SortJSON:         `[{"prop":"` + model.SysMemoryPropPinnedID + `","dir":"desc"},{"prop":"__sys_edited","dir":"desc"}]`,
			VisiblePropsJSON: defaultVisible,
			SortOrder:        "a0",
		},
		{
			ID:               model.SysMemoryViewByKindID,
			DatabaseID:       &dbID,
			Name:             "By Kind",
			ViewType:         "board",
			FilterJSON:       `{"groupBy":"` + model.SysMemoryPropKindID + `","conjunction":"and","rules":[{"prop":"` + model.SysMemoryPropStatusID + `","op":"neq","value":"archived"}]}`,
			SortJSON:         `[{"prop":"__sys_edited","dir":"desc"}]`,
			VisiblePropsJSON: defaultVisible,
			SortOrder:        "a1",
		},
		{
			ID:               model.SysMemoryViewByAgentID,
			DatabaseID:       &dbID,
			Name:             "By Agent",
			ViewType:         "board",
			FilterJSON:       `{"groupBy":"` + model.SysMemoryPropSourceAgentID + `","conjunction":"and","rules":[{"prop":"` + model.SysMemoryPropStatusID + `","op":"neq","value":"archived"}]}`,
			SortJSON:         `[{"prop":"__sys_edited","dir":"desc"}]`,
			VisiblePropsJSON: defaultVisible,
			SortOrder:        "a2",
		},
		{
			ID:               model.SysMemoryViewNeedsReviewID,
			DatabaseID:       &dbID,
			Name:             "Needs Review",
			ViewType:         "list",
			FilterJSON:       `{"conjunction":"and","rules":[{"prop":"` + model.SysMemoryPropStatusID + `","op":"eq","value":"needs_review"}]}`,
			SortJSON:         `[{"prop":"__sys_edited","dir":"desc"}]`,
			VisiblePropsJSON: defaultVisible,
			SortOrder:        "a3",
		},
	}

	for _, v := range viewSpecs {
		cur, gErr := tx.GetView(ctx, v.ID)
		if gErr != nil {
			return gErr
		}
		if cur != nil && cur.DeletedAt == nil {
			continue
		}
		v.CreatedAt = nowMs
		v.UpdatedAt = nowMs
		*mutated = true
		if err := tx.UpsertView(ctx, v); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) seedBuiltinSkills(ctx context.Context, forceReset bool, nowMs int64) error {
	skillsRoot := model.SysFolderSkillsID
	var metaUpserts []model.WorkspacePref

	// 1. Multi-file bundled skill: Skills/mote/SKILL.md + Skills/mote/references/commands.md
	if err := s.store.WithTx(ctx, func(tx db.Tx) error {
		moteFolderID := model.SysSkillMoteFolderID
		if cur, err := tx.GetFolder(ctx, moteFolderID); err != nil {
			return err
		} else if cur == nil || forceReset || cur.DeletedAt != nil {
			if err := tx.UpsertFolder(ctx, model.Folder{
				ID:        moteFolderID,
				ParentID:  &skillsRoot,
				Name:      "mote",
				Icon:      "blocks",
				SortOrder: "a0",
				CreatedAt: nowMs,
				UpdatedAt: nowMs,
			}); err != nil {
				return err
			}
		}

		refsFolderID := model.SysSkillMoteRefsFolderID
		if cur, err := tx.GetFolder(ctx, refsFolderID); err != nil {
			return err
		} else if cur == nil || forceReset || cur.DeletedAt != nil {
			if err := tx.UpsertFolder(ctx, model.Folder{
				ID:        refsFolderID,
				ParentID:  &moteFolderID,
				Name:      "references",
				Icon:      "folder",
				SortOrder: "a0",
				CreatedAt: nowMs,
				UpdatedAt: nowMs,
			}); err != nil {
				return err
			}
		}

		moteMD, err := fs.ReadFile(moteskills.MoteSkillFS, "mote/SKILL.md")
		if err != nil {
			return err
		}
		if err := upsertBuiltinSkillNoteTx(ctx, tx, model.SysSkillMoteMainNoteID, &moteFolderID, "SKILL.md", string(moteMD), forceReset, nowMs); err != nil {
			return err
		}

		if cmdMD, err := fs.ReadFile(moteskills.MoteSkillFS, "mote/references/commands.md"); err == nil {
			if err := upsertBuiltinSkillNoteTx(ctx, tx, model.SysSkillMoteCommandsNoteID, &refsFolderID, "commands.md", string(cmdMD), forceReset, nowMs); err != nil {
				return err
			}
		}

		// 2-4. Single-file bundled skills directly inside Skills/
		singles := []struct {
			noteID string
			slug   string
		}{
			{noteID: model.SysSkillInboxOrgNoteID, slug: "mote-inbox-organizer"},
			{noteID: model.SysSkillLintNoteID, slug: "mote-workspace-lint"},
			{noteID: model.SysSkillMemoryNoteID, slug: "mote-agent-memory"},
		}
		for _, item := range singles {
			raw, rErr := fs.ReadFile(moteskills.MoteSkillFS, item.slug+"/SKILL.md")
			if rErr != nil {
				return rErr
			}
			if err := upsertBuiltinSkillNoteTx(ctx, tx, item.noteID, &skillsRoot, item.slug, string(raw), forceReset, nowMs); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}

	// Register skill_meta entries in workspace_prefs for all 4 built-in skills.
	builtins := []struct {
		id   string
		slug string
	}{
		{id: model.SysSkillMoteFolderID, slug: "mote"},
		{id: model.SysSkillInboxOrgNoteID, slug: "mote-inbox-organizer"},
		{id: model.SysSkillLintNoteID, slug: "mote-workspace-lint"},
		{id: model.SysSkillMemoryNoteID, slug: "mote-agent-memory"},
	}
	existingPrefs, _ := s.ListWorkspacePrefs(ctx)
	for _, b := range builtins {
		key := prefKeySkillMetaPrefix + b.id
		if !forceReset {
			if _, ok := existingPrefs[key]; ok {
				continue
			}
		}
		raw, _ := fs.ReadFile(moteskills.MoteSkillFS, b.slug+"/SKILL.md")
		_, desc := parseSkillFrontmatter(string(raw))
		meta := model.SkillMeta{
			Slug:           b.slug,
			Description:    desc,
			Enabled:        true,
			BuiltinID:      b.slug,
			BuiltinVersion: moteskills.BuiltinSkillVersion,
		}
		encoded, _ := json.Marshal(meta)
		metaUpserts = append(metaUpserts, model.WorkspacePref{
			Key:       key,
			ValueJSON: string(encoded),
			UpdatedAt: nowMs,
		})
	}
	if len(metaUpserts) > 0 {
		_, _ = s.ApplyWorkspacePrefChanges(ctx, metaUpserts, nil)
	}
	return nil
}

func upsertBuiltinSkillNoteTx(ctx context.Context, tx db.Tx, noteID string, folderID *string, title, markdown string, forceReset bool, nowMs int64) error {
	existing, err := tx.GetNote(ctx, noteID)
	if err != nil {
		return err
	}
	if existing != nil && existing.DeletedAt == nil && !forceReset {
		return nil
	}
	// Preserve revision snapshot when resetting an existing user-edited skill.
	if existing != nil && forceReset {
		rev := model.NoteRevision{
			ID:          model.NewUUIDv7(),
			NoteID:      existing.ID,
			Title:       existing.Title,
			ContentJSON: existing.ContentJSON,
			PlainText:   existing.PlainText,
			Reason:      "skill_reset_backup",
			CreatedAt:   nowMs,
		}
		_ = tx.InsertNoteRevision(ctx, rev)
	}
	docJSON := tiptap.MarkdownToDocBytes(markdown)
	plainText, excerpt, coverHash, _ := tiptap.ExtractProjection(docJSON)
	createdAt := nowMs
	if existing != nil && existing.CreatedAt > 0 {
		createdAt = existing.CreatedAt
	}
	return tx.UpsertNote(ctx, model.Note{
		ID:            noteID,
		FolderID:      folderID,
		Title:         title,
		ContentJSON:   json.RawMessage(docJSON),
		PlainText:     plainText,
		Excerpt:       excerpt,
		CoverBlobHash: coverHash,
		CreatedAt:     createdAt,
		UpdatedAt:     nowMs,
		DeletedAt:     nil,
	})
}

// parseSkillFrontmatter extracts name and description from YAML frontmatter if present.
func parseSkillFrontmatter(md string) (name string, description string) {
	text := strings.ReplaceAll(md, "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return "", ""
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return "", ""
	}
	fm := text[4 : 4+end]
	for _, line := range strings.Split(fm, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "name:") {
			name = trimYAMLQuote(strings.TrimPrefix(trimmed, "name:"))
		} else if strings.HasPrefix(trimmed, "description:") {
			description = trimYAMLQuote(strings.TrimPrefix(trimmed, "description:"))
		}
	}
	return name, description
}

func trimYAMLQuote(s string) string {
	v := strings.TrimSpace(s)
	if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
		return v[1 : len(v)-1]
	}
	return v
}
