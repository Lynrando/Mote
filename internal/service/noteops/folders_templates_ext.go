package noteops

import (
	"context"
	"fmt"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/tiptap"
)

// TemplateDetail extends model.Template with rendered lossless Markdown and human-readable properties for CLI and MCP.
type TemplateDetail struct {
	model.Template
	ShortID            string         `json:"short_id,omitempty"`
	Markdown           string         `json:"markdown"`
	ResolvedProperties map[string]any `json:"resolved_properties,omitempty"`
}

// BuildTemplateDetail enriches a model.Template with its rendered Markdown body.
func BuildTemplateDetail(tpl model.Template) TemplateDetail {
	norm := normalizeTemplateOutput(tpl)
	return TemplateDetail{
		Template: norm,
		Markdown: tiptap.DocToMarkdown(norm.ContentJSON),
	}
}

// GetTemplateDetail fetches a single active template by ID, unique prefix, or name with rendered Markdown.
func (s *Service) GetTemplateDetail(ctx context.Context, idOrRef string) (*TemplateDetail, error) {
	tpl, err := s.GetTemplate(ctx, idOrRef)
	if err != nil {
		return nil, err
	}
	d := BuildTemplateDetail(*tpl)
	return &d, nil
}

// MoveFolder moves a folder to a new parent folder (by path, UUID, prefix, or name) or to root when toRoot is true.
func (s *Service) MoveFolder(ctx context.Context, folderRef string, parentRef string, toRoot bool) (*FolderInfo, error) {
	if toRoot {
		return s.UpdateFolder(ctx, folderRef, UpdateFolderInput{
			MoveToRoot: true,
		})
	}
	p := strings.TrimSpace(parentRef)
	if p == "" {
		return nil, &BadRequestError{Message: "target parent folder or --root is required"}
	}
	return s.UpdateFolder(ctx, folderRef, UpdateFolderInput{
		Parent: &p,
	})
}

// resolveFolderRefForRestore prefers soft-deleted folders when resolving by path, prefix, or name,
// falling back to all folders so restoring an already-active folder remains idempotent.
func (ws *workspaceSnapshot) resolveFolderRefForRestore(ref string) (*model.Folder, error) {
	trimmed := strings.Trim(strings.TrimSpace(ref), "/")
	if trimmed == "" {
		return nil, &BadRequestError{Message: "folder reference cannot be empty"}
	}
	if f, ok := ws.folderByID[trimmed]; ok {
		cp := f
		return &cp, nil
	}
	lower := strings.ToLower(trimmed)

	var delPathMatches []model.Folder
	for _, f := range ws.folders {
		if f.DeletedAt == nil {
			continue
		}
		if strings.ToLower(ws.folderPaths[f.ID]) == lower {
			delPathMatches = append(delPathMatches, f)
		}
	}
	if len(delPathMatches) == 1 {
		return &delPathMatches[0], nil
	}

	if len(trimmed) >= 4 && !strings.Contains(trimmed, "/") {
		var delIDMatches []model.Folder
		for _, f := range ws.folders {
			if f.DeletedAt == nil {
				continue
			}
			if strings.HasPrefix(strings.ToLower(f.ID), lower) {
				delIDMatches = append(delIDMatches, f)
			}
		}
		if len(delIDMatches) == 1 {
			return &delIDMatches[0], nil
		}
	}

	if !strings.Contains(trimmed, "/") {
		var delNameMatches []model.Folder
		for _, f := range ws.folders {
			if f.DeletedAt == nil {
				continue
			}
			if strings.ToLower(strings.TrimSpace(f.Name)) == lower {
				delNameMatches = append(delNameMatches, f)
			}
		}
		if len(delNameMatches) == 1 {
			return &delNameMatches[0], nil
		}
	}

	return ws.resolveFolderRef(ref, true)
}

// resolveNoteRefOrTitle resolves a note by exact UUID, unique UUID prefix, unique active "Folder/Title" path,
// or unique active case-insensitive title.
func (ws *workspaceSnapshot) resolveNoteRefOrTitle(ref string) (*model.Note, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "note reference is required"}
	}
	if n, err := ws.resolveNoteRef(trimmed); err == nil {
		return n, nil
	} else if !isNotFoundErr(err) {
		return nil, err
	}

	norm := strings.Trim(trimmed, "/")
	lower := strings.ToLower(norm)

	// Check "FolderPath/Title" match across active notes
	if strings.Contains(norm, "/") {
		var pathMatches []model.Note
		for _, n := range ws.notes {
			if n.DeletedAt != nil || strings.TrimSpace(n.Title) == "" {
				continue
			}
			eff := ws.resolveNoteFolder(n.FolderID)
			if eff == nil {
				continue
			}
			fp := ws.folderPaths[*eff]
			if fp != "" && strings.ToLower(fp+"/"+strings.TrimSpace(n.Title)) == lower {
				pathMatches = append(pathMatches, n)
			}
		}
		if len(pathMatches) == 1 {
			cp := pathMatches[0]
			return &cp, nil
		}
		if len(pathMatches) > 1 {
			return nil, fmt.Errorf("%w: note path %q matched %d notes", ErrAmbiguousID, ref, len(pathMatches))
		}
	}

	// Check unique case-insensitive title match across active notes
	var titleMatches []model.Note
	for _, n := range ws.notes {
		if n.DeletedAt != nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(n.Title), trimmed) {
			titleMatches = append(titleMatches, n)
		}
	}
	if len(titleMatches) == 1 {
		cp := titleMatches[0]
		return &cp, nil
	}
	if len(titleMatches) > 1 {
		return nil, fmt.Errorf("%w: note title %q matched %d notes", ErrAmbiguousID, ref, len(titleMatches))
	}

	return nil, fmt.Errorf("%w: note %q", ErrNotFound, ref)
}

func uniqueRevisionPrefix(rows []model.NoteRevision, id string) string {
	for _, length := range []int{8, 12, 16, 20, len(id)} {
		if length >= len(id) {
			return id
		}
		prefix := id[:length]
		count := 0
		for _, r := range rows {
			if strings.HasPrefix(r.ID, prefix) {
				count++
				if count > 1 {
					break
				}
			}
		}
		if count <= 1 {
			return prefix
		}
	}
	return id
}

// resolveNoteRevisionRef resolves a revision for noteID by exact UUID or unique prefix.
func (s *Service) resolveNoteRevisionRef(ctx context.Context, noteID, revIDOrPrefix string) (*model.NoteRevision, error) {
	trimmed := strings.TrimSpace(revIDOrPrefix)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "revision id is required"}
	}
	exact, err := s.store.GetNoteRevision(ctx, noteID, trimmed)
	if err != nil {
		return nil, err
	}
	if exact != nil {
		return exact, nil
	}

	limit := max(s.maxRevisions, 200)
	var revs []model.NoteRevision
	if metaLister, ok := s.store.(revisionsMetadataLister); ok {
		revs, err = metaLister.ListNoteRevisionsMetadata(ctx, noteID, limit)
	} else {
		revs, err = s.store.ListNoteRevisions(ctx, noteID, limit)
	}
	if err != nil {
		return nil, err
	}
	lower := strings.ToLower(trimmed)
	var matches []model.NoteRevision
	for _, r := range revs {
		if strings.HasPrefix(strings.ToLower(r.ID), lower) {
			matches = append(matches, r)
		}
	}
	if len(matches) == 1 {
		full, err := s.store.GetNoteRevision(ctx, noteID, matches[0].ID)
		if err != nil {
			return nil, err
		}
		if full != nil {
			return full, nil
		}
	}
	if len(matches) > 1 {
		ids := make([]string, 0, min(len(matches), 5))
		for i := 0; i < len(matches) && i < 5; i++ {
			ids = append(ids, matches[i].ID[:min(12, len(matches[i].ID))])
		}
		return nil, fmt.Errorf("%w: revision prefix %q matched %d revisions (%s)", ErrAmbiguousID, revIDOrPrefix, len(matches), strings.Join(ids, ", "))
	}
	return nil, fmt.Errorf("%w: revision %q", ErrNotFound, revIDOrPrefix)
}
