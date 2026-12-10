package noteops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
)

// BacklinkItem represents one incoming reference from another active note.
type BacklinkItem struct {
	NoteID          string  `json:"note_id"`
	Title           string  `json:"title"`
	Excerpt         string  `json:"excerpt"`
	FolderID        *string `json:"folder_id"`
	FolderPath      string  `json:"folder_path"`
	Heading         string  `json:"heading"`
	Context         string  `json:"context"`
	UpdatedAt       int64   `json:"updated_at"`
	EffectiveHidden bool    `json:"effective_hidden,omitempty"`
}

// OutlinkItem represents one outgoing link from a note (resolved or unresolved).
type OutlinkItem struct {
	NoteID          string  `json:"note_id"`
	Title           string  `json:"title"`
	FolderID        *string `json:"folder_id"`
	FolderPath      string  `json:"folder_path"`
	Heading         string  `json:"heading"`
	Exists          bool    `json:"exists"`
	EffectiveHidden bool    `json:"effective_hidden,omitempty"`
}

// NoteBacklinksResult wraps incoming backlinks and outgoing links for a single note.
type NoteBacklinksResult struct {
	Backlinks []BacklinkItem `json:"backlinks"`
	Outlinks  []OutlinkItem  `json:"outlinks"`
}

// GetBacklinks returns incoming backlinks (from active notes only) and outgoing links
// for the note identified by exact UUID or unique short prefix.
func (s *Service) GetBacklinks(ctx context.Context, idOrPrefix string) (*NoteBacklinksResult, error) {
	return s.GetBacklinksWithVisibility(ctx, idOrPrefix, VisibilityAll)
}

// GetBacklinksWithVisibility returns incoming backlinks filtered by vis and outgoing links
// for the note identified by exact UUID or unique short prefix.
func (s *Service) GetBacklinksWithVisibility(ctx context.Context, idOrPrefix string, vis VisibilityFilter) (*NoteBacklinksResult, error) {
	trimmed := strings.TrimSpace(idOrPrefix)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "note id is required"}
	}
	checker, hasExists := s.store.(noteExistenceChecker)
	blLister, hasBL := s.store.(backlinkSourcesLister)
	metaBatcher, hasMetaBatch := s.store.(notesMetadataBatchLister)
	if hasExists && hasBL && hasMetaBatch {
		var (
			found  bool
			result *NoteBacklinksResult
		)
		err := s.withReadTx(ctx, func(rctx context.Context) error {
			exists, err := checker.NoteExists(rctx, trimmed)
			if err != nil || !exists {
				return err
			}
			found = true
			blRows, err := blLister.ListBacklinkSources(rctx, trimmed)
			if err != nil {
				return err
			}
			rawOutlinks, err := s.store.ListOutlinks(rctx, trimmed)
			if err != nil {
				return err
			}
			if len(blRows) == 0 && len(rawOutlinks) == 0 {
				result = &NoteBacklinksResult{
					Backlinks: []BacklinkItem{},
					Outlinks:  []OutlinkItem{},
				}
				return nil
			}
			rawBacklinks := make([]model.NoteLink, len(blRows))
			linkedNotes := make([]model.Note, 0, len(blRows)+len(rawOutlinks))
			seenNotes := make(map[string]struct{}, len(blRows)+len(rawOutlinks))
			for i, row := range blRows {
				rawBacklinks[i] = row.Link
				if _, dup := seenNotes[row.Source.ID]; !dup {
					seenNotes[row.Source.ID] = struct{}{}
					linkedNotes = append(linkedNotes, row.Source)
				}
			}
			var missingTargets []string
			for _, edge := range rawOutlinks {
				if edge.TargetNoteID == "" || edge.TargetNoteID == trimmed {
					continue
				}
				if _, dup := seenNotes[edge.TargetNoteID]; !dup {
					seenNotes[edge.TargetNoteID] = struct{}{}
					missingTargets = append(missingTargets, edge.TargetNoteID)
				}
			}
			if len(missingTargets) > 0 {
				targets, err := metaBatcher.ListNotesMetadataByIDs(rctx, missingTargets)
				if err != nil {
					return err
				}
				linkedNotes = append(linkedNotes, targets...)
			}
			needDBs := false
			needFolders := false
			for _, ln := range linkedNotes {
				if ln.DatabaseID != nil && *ln.DatabaseID != "" {
					needDBs = true
				}
				if ln.FolderID != nil && *ln.FolderID != "" {
					needFolders = true
				}
			}
			var dbs []model.Database
			if needDBs {
				dbs, err = s.store.ListDatabases(rctx)
				if err != nil {
					return err
				}
				if !needFolders {
					for _, d := range dbs {
						if d.FolderID != nil && *d.FolderID != "" {
							needFolders = true
							break
						}
					}
				}
			}
			var folders []model.Folder
			if needFolders {
				folders, err = s.store.ListFolders(rctx)
				if err != nil {
					return err
				}
			}
			ws := buildWorkspaceSnapshot(dbs, folders, nil, nil, linkedNotes, nil, nil)
			result = buildNoteLinksResultWithKnownLinks(ws, model.Note{ID: trimmed}, vis, rawBacklinks, rawOutlinks)
			return nil
		})
		if err != nil {
			return nil, err
		}
		if found {
			return result, nil
		}
	}
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	note, err := ws.resolveNoteRef(idOrPrefix)
	if err != nil {
		return nil, err
	}
	return s.buildNoteLinksResultWithVisibility(ctx, ws, *note, vis)
}

// GetNoteHeadings extracts all non-empty H1-H4 and Toggle H1-H4 headings from a note in document order.
func (s *Service) GetNoteHeadings(ctx context.Context, idOrPrefix string) ([]tiptap.HeadingItem, error) {
	ref := strings.TrimSpace(idOrPrefix)
	if ref == "" {
		return nil, fmt.Errorf("%w: note %q", ErrNotFound, idOrPrefix)
	}
	// Fast path: direct single-row lookup by exact ID avoids dumping the full workspace.
	note, err := s.store.GetNote(ctx, ref)
	if err != nil {
		return nil, err
	}
	if note == nil {
		ws, err := s.loadWorkspaceMetadata(ctx)
		if err != nil {
			return nil, err
		}
		meta, err := ws.resolveNoteRef(ref)
		if err != nil {
			return nil, err
		}
		note, err = s.store.GetNote(ctx, meta.ID)
		if err != nil {
			return nil, err
		}
		if note == nil {
			return nil, fmt.Errorf("%w: note %q", ErrNotFound, idOrPrefix)
		}
	}
	headings := tiptap.ExtractHeadings(note.ContentJSON)
	if headings == nil {
		return []tiptap.HeadingItem{}, nil
	}
	return headings, nil
}

// ResolvePendingLinksForNote scans active notes under a service-level lock to resolve:
//  1. Unresolved outgoing noteLink nodes on noteID itself (covering concurrent note creation races).
//  2. Unresolved noteLink nodes (targetId == "") across all other active notes whose rawTarget/label
//     now resolves to noteID (case-insensitive, path-aware, same-folder priority).
//
// Matching source notes have targetId backfilled into content_json, note_links refreshed, and SSE published.
func (s *Service) ResolvePendingLinksForNote(ctx context.Context, noteID string) (int, error) {
	return s.resolvePendingLinksForNotes(ctx, []string{noteID})
}

// ResolveAllPendingLinks resolves all currently unresolved noteLink nodes across active notes
// flagged with has_unresolved_links = 1. When no active notes have unresolved links, it returns
// (0, nil) in O(1) via HasUnresolvedNoteLinks without loading the workspace.
func (s *Service) ResolveAllPendingLinks(ctx context.Context) (int, error) {
	return s.resolvePendingLinks(ctx, nil, true)
}

func (s *Service) resolvePendingLinksForNotes(ctx context.Context, noteIDs []string) (int, error) {
	if len(noteIDs) == 0 {
		return 0, nil
	}
	return s.resolvePendingLinks(ctx, noteIDs, false)
}

func (s *Service) resolvePendingLinks(ctx context.Context, noteIDs []string, resolveAll bool) (int, error) {
	if !resolveAll && len(noteIDs) == 0 {
		return 0, nil
	}
	s.linkResolveMu.Lock()
	defer s.linkResolveMu.Unlock()

	var (
		ws           *workspaceSnapshot
		candidates   []model.Note
		staleFlags   map[string]int64
		err          error
		usedFastPath bool
	)
	if uStore, ok := s.store.(unresolvedLinksStore); ok {
		hasAny, hErr := uStore.HasUnresolvedNoteLinks(ctx)
		if hErr != nil {
			return 0, hErr
		}
		if !hasAny {
			return 0, nil
		}
		candIDs, lErr := uStore.ListNoteIDsWithUnresolvedLinks(ctx)
		if lErr != nil {
			return 0, lErr
		}
		if len(candIDs) == 0 {
			return 0, nil
		}
		ws, err = s.loadWorkspaceMetadata(ctx)
		if err != nil {
			return 0, err
		}
		var (
			targetSet         map[string]struct{}
			anyTargetHasTitle bool
		)
		if !resolveAll {
			targetSet = make(map[string]struct{}, len(noteIDs))
			for _, id := range noteIDs {
				t, exists := ws.noteByID[id]
				if !exists || t.DeletedAt != nil {
					continue
				}
				targetSet[id] = struct{}{}
				if effectiveNoteTitle(t) != "" {
					anyTargetHasTitle = true
				}
			}
			if len(targetSet) == 0 {
				return 0, nil
			}
		}
		fetchIDs := make([]string, 0, len(candIDs))
		for _, cid := range candIDs {
			if !resolveAll {
				_, isSelf := targetSet[cid]
				if !isSelf && !anyTargetHasTitle {
					continue
				}
			}
			fetchIDs = append(fetchIDs, cid)
		}
		candidates = make([]model.Note, 0, len(fetchIDs))
		if batcher, ok := s.store.(notesBatchLister); ok {
			if len(fetchIDs) > 0 {
				fetched, gErr := batcher.ListNotesByIDs(ctx, fetchIDs)
				if gErr != nil {
					return 0, gErr
				}
				byID := make(map[string]model.Note, len(fetched))
				for _, n := range fetched {
					if n.DeletedAt == nil {
						byID[n.ID] = n
					}
				}
				for _, cid := range fetchIDs {
					if n, ok := byID[cid]; ok {
						candidates = append(candidates, n)
					}
				}
			}
		} else {
			for _, cid := range fetchIDs {
				full, gErr := s.store.GetNote(ctx, cid)
				if gErr != nil {
					return 0, gErr
				}
				if full != nil && full.DeletedAt == nil {
					candidates = append(candidates, *full)
				}
			}
		}
		usedFastPath = true
	} else {
		ws, err = s.loadWorkspace(ctx)
		if err != nil {
			return 0, err
		}
		candidates = ws.notes
	}

	var (
		targetSet         map[string]struct{}
		anyTargetHasTitle bool
	)
	if !resolveAll {
		targetSet = make(map[string]struct{}, len(noteIDs))
		for _, id := range noteIDs {
			t, ok := ws.noteByID[id]
			if !ok || t.DeletedAt != nil {
				continue
			}
			targetSet[id] = struct{}{}
			if effectiveNoteTitle(t) != "" {
				anyTargetHasTitle = true
			}
		}
		if len(targetSet) == 0 {
			return 0, nil
		}
	}

	nowMs := s.nowMs()
	type pendingPatch struct {
		note          model.Note
		dbLinks       []model.NoteLink
		hasUnresolved bool
	}
	var (
		patches       []pendingPatch
		resolvedCount int
	)

	for _, src := range candidates {
		if src.DeletedAt != nil {
			continue
		}
		isSelf := resolveAll
		if !resolveAll {
			_, isSelf = targetSet[src.ID]
			if !isSelf && !anyTargetHasTitle {
				continue
			}
		}
		if !bytes.Contains(src.ContentJSON, []byte(`"noteLink"`)) {
			if usedFastPath {
				if staleFlags == nil {
					staleFlags = make(map[string]int64)
				}
				staleFlags[src.ID] = src.UpdatedAt
			}
			continue
		}
		var srcEffFolder *string
		if src.DatabaseID == nil {
			srcEffFolder = ws.resolveNoteFolder(src.FolderID)
		}

		matchedHere := 0
		sawUnresolved := false
		updatedDoc, extracted, changed, err := tiptap.ResolveNoteLinks(src.ContentJSON, func(link tiptap.ExtractedNoteLink) (string, bool) {
			// Only backfill currently unresolved links so intentional links to other/trashed notes stay intact.
			if link.TargetID != "" {
				return link.TargetID, false
			}
			query := strings.TrimSpace(link.RawTarget)
			if query == "" {
				query = strings.TrimSpace(link.Label)
			}
			if query == "" {
				return "", false
			}
			sawUnresolved = true
			matchedID := ws.resolveNoteLinkByTarget(query, srcEffFolder, src.DatabaseID)
			if matchedID == "" || matchedID == src.ID {
				return "", false
			}
			if !isSelf {
				if _, isTarget := targetSet[matchedID]; !isTarget {
					return "", false
				}
			}
			matchedHere++
			return matchedID, true
		})
		if err != nil {
			continue
		}
		if !changed || matchedHere == 0 {
			if usedFastPath && !sawUnresolved {
				if staleFlags == nil {
					staleFlags = make(map[string]int64)
				}
				staleFlags[src.ID] = src.UpdatedAt
			}
			continue
		}

		updatedNote := src
		updatedNote.ContentJSON = json.RawMessage(updatedDoc)
		updatedNote.UpdatedAt = max(src.UpdatedAt+1, nowMs)
		dbLinks := ws.buildDBLinksFromExtracted(src.ID, extracted, nowMs)
		patches = append(patches, pendingPatch{
			note:          updatedNote,
			dbLinks:       dbLinks,
			hasUnresolved: extractedHasUnresolvedNoteLinks(extracted),
		})
		resolvedCount += matchedHere
	}

	if len(staleFlags) > 0 {
		if clearer, ok := s.store.(staleUnresolvedLinksClearer); ok {
			_ = clearer.ClearStaleUnresolvedLinksFlags(ctx, staleFlags)
		}
	}

	if len(patches) == 0 {
		return 0, nil
	}

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		for _, p := range patches {
			if existing, gErr := tx.GetNote(ctx, p.note.ID); gErr == nil && existing != nil {
				p.note.UpdatedAt = max(existing.UpdatedAt+1, nowMs)
			}
			if err := upsertNoteWithKnownLinkFlag(ctx, tx, p.note, p.hasUnresolved); err != nil {
				return err
			}
			if err := tx.ReplaceNoteLinks(ctx, p.note.ID, p.dbLinks); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}

	for _, p := range patches {
		s.publish("note", p.note.ID, "upsert")
	}
	return resolvedCount, nil
}

func (s *Service) buildNoteDetailWithLinks(ctx context.Context, ws *workspaceSnapshot, n model.Note) (*NoteDetail, error) {
	detail := ws.buildNoteDetail(n)
	linksRes, err := s.buildNoteLinksResult(ctx, ws, n)
	if err != nil {
		return nil, err
	}
	detail.Backlinks = linksRes.Backlinks
	detail.Outlinks = linksRes.Outlinks
	return detail, nil
}

func (s *Service) buildNoteLinksResult(ctx context.Context, ws *workspaceSnapshot, n model.Note) (*NoteBacklinksResult, error) {
	return s.buildNoteLinksResultWithVisibility(ctx, ws, n, VisibilityAll)
}

func (s *Service) buildNoteLinksResultWithVisibility(ctx context.Context, ws *workspaceSnapshot, n model.Note, vis VisibilityFilter) (*NoteBacklinksResult, error) {
	rawOutlinks, err := s.store.ListOutlinks(ctx, n.ID)
	if err != nil {
		return nil, err
	}
	return s.buildNoteLinksResultWithKnownOutlinks(ctx, ws, n, vis, rawOutlinks)
}

func (s *Service) buildNoteLinksResultWithKnownOutlinks(ctx context.Context, ws *workspaceSnapshot, n model.Note, vis VisibilityFilter, rawOutlinks []model.NoteLink) (*NoteBacklinksResult, error) {
	rawBacklinks, err := s.store.ListBacklinks(ctx, n.ID)
	if err != nil {
		return nil, err
	}
	return buildNoteLinksResultWithKnownLinks(ws, n, vis, rawBacklinks, rawOutlinks), nil
}

func buildNoteLinksResultWithKnownLinks(ws *workspaceSnapshot, n model.Note, vis VisibilityFilter, rawBacklinks, rawOutlinks []model.NoteLink) *NoteBacklinksResult {
	backlinks := make([]BacklinkItem, 0, len(rawBacklinks))
	for _, bl := range rawBacklinks {
		src, ok := ws.noteByID[bl.SourceNoteID]
		if !ok || src.DeletedAt != nil {
			continue
		}
		effHidden := ws.isNoteEffectiveHidden(src)
		if !vis.Matches(effHidden) {
			continue
		}
		effFolder := ws.resolveNoteFolder(src.FolderID)
		folderPath := ""
		if src.DatabaseID == nil && effFolder != nil {
			folderPath = ws.folderPaths[*effFolder]
		}
		backlinks = append(backlinks, BacklinkItem{
			NoteID:          src.ID,
			Title:           src.Title,
			Excerpt:         src.Excerpt,
			FolderID:        effFolder,
			FolderPath:      folderPath,
			Heading:         bl.Heading,
			Context:         bl.Context,
			UpdatedAt:       src.UpdatedAt,
			EffectiveHidden: effHidden,
		})
	}

	outlinks := ws.buildOutlinkItems(n, rawOutlinks)

	return &NoteBacklinksResult{
		Backlinks: backlinks,
		Outlinks:  outlinks,
	}
}

func (ws *workspaceSnapshot) buildOutlinkItems(n model.Note, storedOutlinks []model.NoteLink) []OutlinkItem {
	var extracted []tiptap.ExtractedNoteLink
	if bytes.Contains(n.ContentJSON, []byte(`"noteLink"`)) {
		extracted = tiptap.ExtractNoteLinks(n.ContentJSON)
	}
	if len(extracted) == 0 && len(storedOutlinks) == 0 {
		return []OutlinkItem{}
	}
	outlinks := make([]OutlinkItem, 0, max(len(extracted), len(storedOutlinks)))

	type outlinkKey struct {
		ref     string
		heading string
	}
	seen := make(map[outlinkKey]struct{}, len(extracted)+len(storedOutlinks))

	for _, link := range extracted {
		if link.TargetID != "" && link.TargetID == n.ID {
			continue
		}
		heading := strings.TrimSpace(link.Heading)
		if link.TargetID != "" {
			key := outlinkKey{ref: "id:" + link.TargetID, heading: heading}
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}

			target, ok := ws.noteByID[link.TargetID]
			if ok && target.DeletedAt == nil {
				effFolder := ws.resolveNoteFolder(target.FolderID)
				folderPath := ""
				if target.DatabaseID == nil && effFolder != nil {
					folderPath = ws.folderPaths[*effFolder]
				}
				title := strings.TrimSpace(target.Title)
				if title == "" {
					title = effectiveNoteTitle(target)
				}
				if title == "" {
					title = link.Label
				}
				outlinks = append(outlinks, OutlinkItem{
					NoteID:          target.ID,
					Title:           title,
					FolderID:        effFolder,
					FolderPath:      folderPath,
					Heading:         heading,
					Exists:          true,
					EffectiveHidden: ws.isNoteEffectiveHidden(target),
				})
				continue
			}

			title := link.Label
			if ok {
				if eff := effectiveNoteTitle(target); eff != "" {
					title = eff
				}
			}
			outlinks = append(outlinks, OutlinkItem{
				NoteID:     link.TargetID,
				Title:      title,
				FolderID:   nil,
				FolderPath: "",
				Heading:    heading,
				Exists:     false,
			})
			continue
		}

		// Unresolved wikilink (targetId empty/null)
		title := link.Label
		if title == "" {
			title = link.RawTarget
		}
		if title == "" {
			continue
		}
		key := outlinkKey{ref: "raw:" + strings.ToLower(title), heading: heading}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		outlinks = append(outlinks, OutlinkItem{
			NoteID:     "",
			Title:      title,
			FolderID:   nil,
			FolderPath: "",
			Heading:    heading,
			Exists:     false,
		})
	}

	// Merge any indexed edges not represented in content_json (e.g. direct store writes).
	for _, edge := range storedOutlinks {
		if edge.TargetNoteID == "" || edge.TargetNoteID == n.ID {
			continue
		}
		key := outlinkKey{ref: "id:" + edge.TargetNoteID, heading: edge.Heading}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}

		target, ok := ws.noteByID[edge.TargetNoteID]
		if ok && target.DeletedAt == nil {
			effFolder := ws.resolveNoteFolder(target.FolderID)
			folderPath := ""
			if target.DatabaseID == nil && effFolder != nil {
				folderPath = ws.folderPaths[*effFolder]
			}
			title := strings.TrimSpace(target.Title)
			if title == "" {
				title = effectiveNoteTitle(target)
			}
			outlinks = append(outlinks, OutlinkItem{
				NoteID:     target.ID,
				Title:      title,
				FolderID:   effFolder,
				FolderPath: folderPath,
				Heading:    edge.Heading,
				Exists:     true,
			})
		} else {
			title := ""
			if ok {
				title = effectiveNoteTitle(target)
			}
			outlinks = append(outlinks, OutlinkItem{
				NoteID:     edge.TargetNoteID,
				Title:      title,
				FolderID:   nil,
				FolderPath: "",
				Heading:    edge.Heading,
				Exists:     false,
			})
		}
	}

	return outlinks
}

// resolveAndBuildNoteLinks resolves noteLink nodes in docJSON according to Obsidian / Mote rules:
//  1. Prefer existing targetId if the target note exists and is active.
//  2. Otherwise match RawTarget / Label (case-insensitive, supporting folder/note and omitted path)
//     against active notes (including derived first-line titles for untitled notes), prioritizing
//     notes in the same folder as the source note, and backfill targetId into docJSON.
//  3. Skip self-links (source_note_id == target_note_id) and deduplicate by (target_note_id, heading).
func extractedHasUnresolvedNoteLinks(extracted []tiptap.ExtractedNoteLink) bool {
	for _, link := range extracted {
		if strings.TrimSpace(link.TargetID) == "" &&
			(strings.TrimSpace(link.RawTarget) != "" || strings.TrimSpace(link.Label) != "") {
			return true
		}
	}
	return false
}

func (ws *workspaceSnapshot) resolveAndBuildNoteLinks(
	sourceNoteID string,
	sourceFolderID *string,
	sourceDatabaseID *string,
	docJSON []byte,
	nowMs int64,
) (resolvedDoc []byte, dbLinks []model.NoteLink, changed bool, err error) {
	resolvedDoc, dbLinks, _, changed, _, err = ws.resolveAndBuildNoteLinksWithFlag(sourceNoteID, sourceFolderID, sourceDatabaseID, docJSON, nowMs)
	return resolvedDoc, dbLinks, changed, err
}

func (ws *workspaceSnapshot) resolveAndBuildNoteLinksWithFlag(
	sourceNoteID string,
	sourceFolderID *string,
	sourceDatabaseID *string,
	docJSON []byte,
	nowMs int64,
) (resolvedDoc []byte, dbLinks []model.NoteLink, extracted []tiptap.ExtractedNoteLink, changed bool, hasUnresolved bool, err error) {
	if !bytes.Contains(docJSON, []byte(`"noteLink"`)) {
		return docJSON, nil, nil, false, false, nil
	}
	var sourceEffFolder *string
	if sourceDatabaseID == nil {
		sourceEffFolder = ws.resolveNoteFolder(sourceFolderID)
	}

	resolvedDoc, extracted, changed, err = tiptap.ResolveNoteLinks(docJSON, func(link tiptap.ExtractedNoteLink) (string, bool) {
		if link.TargetID != "" {
			if link.TargetID == sourceNoteID {
				return link.TargetID, false
			}
			if target, ok := ws.noteByID[link.TargetID]; ok && target.DeletedAt == nil {
				return target.ID, false
			}
		}

		query := strings.TrimSpace(link.RawTarget)
		if query == "" {
			query = strings.TrimSpace(link.Label)
		}
		if query == "" {
			return link.TargetID, false
		}
		matchedID := ws.resolveNoteLinkByTarget(query, sourceEffFolder, sourceDatabaseID)
		if matchedID == "" || matchedID == sourceNoteID {
			return link.TargetID, false
		}
		return matchedID, true
	})
	if err != nil {
		return nil, nil, nil, false, false, err
	}

	dbLinks = ws.buildDBLinksFromExtracted(sourceNoteID, extracted, nowMs)
	return resolvedDoc, dbLinks, extracted, changed, extractedHasUnresolvedNoteLinks(extracted), nil
}

// resolveTargetedNoteLinks avoids scanning all notes unless docJSON contains an unresolved noteLink
// or a targetId pointing to a missing/soft-deleted note that requires title-based resolution.
func (s *Service) resolveTargetedNoteLinks(
	ctx context.Context,
	sourceNoteID string,
	sourceFolderID *string,
	sourceDatabaseID *string,
	docJSON []byte,
	ensureFolders func() ([]model.Folder, error),
	nowMs int64,
) (resolvedDoc []byte, dbLinks []model.NoteLink, extracted []tiptap.ExtractedNoteLink, linkedNotes map[string]model.Note, changed bool, hasUnresolved bool, err error) {
	if !bytes.Contains(docJSON, []byte(`"noteLink"`)) {
		return docJSON, nil, nil, nil, false, false, nil
	}
	rawExtracted := tiptap.ExtractNoteLinks(docJSON)
	if len(rawExtracted) == 0 {
		return docJSON, nil, nil, nil, false, false, nil
	}
	allHaveTargetID := true
	seenTargets := make(map[string]struct{}, len(rawExtracted))
	targetIDs := make([]string, 0, len(rawExtracted))
	for _, link := range rawExtracted {
		tid := strings.TrimSpace(link.TargetID)
		if tid == "" {
			allHaveTargetID = false
			break
		}
		if tid == sourceNoteID {
			continue
		}
		if _, dup := seenTargets[tid]; !dup {
			seenTargets[tid] = struct{}{}
			targetIDs = append(targetIDs, tid)
		}
	}
	if allHaveTargetID {
		if len(targetIDs) == 0 {
			return docJSON, nil, rawExtracted, nil, false, false, nil
		}
		if metaBatcher, ok := s.store.(notesMetadataBatchLister); ok {
			targets, lErr := metaBatcher.ListNotesMetadataByIDs(ctx, targetIDs)
			if lErr != nil {
				return nil, nil, nil, nil, false, false, lErr
			}
			byID := make(map[string]model.Note, len(targets))
			allActive := len(targets) == len(targetIDs)
			for _, t := range targets {
				byID[t.ID] = t
				if t.DeletedAt != nil {
					allActive = false
				}
			}
			if allActive && len(byID) == len(targetIDs) {
				var folders []model.Folder
				if sourceDatabaseID == nil && sourceFolderID != nil {
					folders, err = ensureFolders()
					if err != nil {
						return nil, nil, nil, nil, false, false, err
					}
				}
				miniWS := buildWorkspaceSnapshot(nil, folders, nil, nil, targets, nil, nil)
				resolvedDoc, dbLinks, extracted, changed, hasUnresolved, err = miniWS.resolveAndBuildNoteLinksWithFlag(sourceNoteID, sourceFolderID, sourceDatabaseID, docJSON, nowMs)
				if err != nil {
					return nil, nil, nil, nil, false, false, err
				}
				return resolvedDoc, dbLinks, extracted, byID, changed, hasUnresolved, nil
			}
		}
	}

	folders, err := ensureFolders()
	if err != nil {
		return nil, nil, nil, nil, false, false, err
	}
	var allNotes []model.Note
	if lister, ok := s.store.(notesMetadataLister); ok {
		allNotes, err = lister.ListNotesMetadata(ctx)
	} else {
		allNotes, err = s.store.ListNotes(ctx)
	}
	if err != nil {
		return nil, nil, nil, nil, false, false, err
	}
	miniWS := buildWorkspaceSnapshot(nil, folders, nil, nil, allNotes, nil, nil)
	resolvedDoc, dbLinks, extracted, changed, hasUnresolved, err = miniWS.resolveAndBuildNoteLinksWithFlag(sourceNoteID, sourceFolderID, sourceDatabaseID, docJSON, nowMs)
	if err != nil {
		return nil, nil, nil, nil, false, false, err
	}
	linkedNotes = make(map[string]model.Note, len(extracted))
	for _, link := range extracted {
		tid := strings.TrimSpace(link.TargetID)
		if tid == "" || tid == sourceNoteID {
			continue
		}
		if target, ok := miniWS.noteByID[tid]; ok {
			linkedNotes[tid] = target
		}
	}
	return resolvedDoc, dbLinks, extracted, linkedNotes, changed, hasUnresolved, nil
}

func (ws *workspaceSnapshot) buildDBLinksFromExtracted(sourceNoteID string, extracted []tiptap.ExtractedNoteLink, nowMs int64) []model.NoteLink {
	type edgeKey struct {
		targetID string
		heading  string
	}
	seen := make(map[edgeKey]struct{}, len(extracted))
	dbLinks := make([]model.NoteLink, 0, len(extracted))
	for _, link := range extracted {
		targetID := strings.TrimSpace(link.TargetID)
		if targetID == "" || targetID == sourceNoteID {
			continue
		}
		if _, exists := ws.noteByID[targetID]; !exists {
			continue
		}
		heading := strings.TrimSpace(link.Heading)
		key := edgeKey{targetID: targetID, heading: heading}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		dbLinks = append(dbLinks, model.NoteLink{
			SourceNoteID: sourceNoteID,
			TargetNoteID: targetID,
			Heading:      heading,
			Context:      link.Context,
			CreatedAt:    nowMs,
		})
	}
	return dbLinks
}

type linkCandidate struct {
	note          model.Note
	sameFolder    bool
	explicitTitle bool
}

func (ws *workspaceSnapshot) resolveNoteLinkByTarget(rawQuery string, sourceEffFolder, sourceDatabaseID *string) string {
	query := strings.Trim(strings.TrimSpace(rawQuery), "/")
	if query == "" {
		return ""
	}
	if id := ws.matchNoteLinkQuery(query, sourceEffFolder, sourceDatabaseID); id != "" {
		return id
	}
	if strings.HasSuffix(strings.ToLower(query), ".md") {
		trimmed := strings.TrimSpace(query[:len(query)-3])
		if trimmed != "" {
			return ws.matchNoteLinkQuery(trimmed, sourceEffFolder, sourceDatabaseID)
		}
	}
	return ""
}

func (ws *workspaceSnapshot) matchNoteLinkQuery(query string, sourceEffFolder, sourceDatabaseID *string) string {
	queryLower := strings.ToLower(query)
	hasSlash := strings.Contains(query, "/")
	wantDir := ""
	wantTitle := queryLower
	if hasSlash {
		lastSlash := strings.LastIndexByte(query, '/')
		wantDir = strings.ToLower(strings.Trim(strings.TrimSpace(query[:lastSlash]), "/"))
		wantTitle = strings.ToLower(strings.TrimSpace(query[lastSlash+1:]))
	}

	var (
		exactPathMatches    []linkCandidate
		suffixPathMatches   []linkCandidate
		literalTitleMatches []linkCandidate
	)

	for _, n := range ws.notes {
		if n.DeletedAt != nil {
			continue
		}
		effTitle := effectiveNoteTitle(n)
		if effTitle == "" {
			continue
		}
		titleLower := strings.ToLower(effTitle)
		effFolder := ws.resolveNoteFolder(n.FolderID)
		folderPathLower := ""
		if n.DatabaseID == nil && effFolder != nil {
			folderPathLower = strings.ToLower(strings.Trim(ws.folderPaths[*effFolder], "/"))
		}

		sameFolder := false
		if sourceDatabaseID != nil {
			sameFolder = n.DatabaseID != nil && *n.DatabaseID == *sourceDatabaseID
		} else {
			sameFolder = n.DatabaseID == nil && ptrEqual(effFolder, sourceEffFolder)
		}
		cand := linkCandidate{
			note:          n,
			sameFolder:    sameFolder,
			explicitTitle: strings.TrimSpace(n.Title) != "",
		}

		if hasSlash {
			if wantDir != "" && wantTitle != "" && titleLower == wantTitle {
				if folderPathLower == wantDir {
					exactPathMatches = append(exactPathMatches, cand)
					continue
				}
				if strings.HasSuffix(folderPathLower, "/"+wantDir) {
					suffixPathMatches = append(suffixPathMatches, cand)
					continue
				}
			}
			if titleLower == queryLower {
				literalTitleMatches = append(literalTitleMatches, cand)
			}
		} else if titleLower == queryLower {
			literalTitleMatches = append(literalTitleMatches, cand)
		}
	}

	var chosen []linkCandidate
	switch {
	case len(exactPathMatches) > 0:
		chosen = exactPathMatches
	case len(suffixPathMatches) > 0:
		chosen = suffixPathMatches
	case len(literalTitleMatches) > 0:
		chosen = literalTitleMatches
	default:
		return ""
	}

	sort.Slice(chosen, func(i, j int) bool {
		if chosen[i].sameFolder != chosen[j].sameFolder {
			return chosen[i].sameFolder
		}
		if chosen[i].explicitTitle != chosen[j].explicitTitle {
			return chosen[i].explicitTitle
		}
		if chosen[i].note.UpdatedAt != chosen[j].note.UpdatedAt {
			return chosen[i].note.UpdatedAt > chosen[j].note.UpdatedAt
		}
		return chosen[i].note.ID > chosen[j].note.ID
	})
	return chosen[0].note.ID
}

// effectiveNoteTitle returns the note's explicit trimmed title, or derives it from the first
// non-empty line of plain_text / excerpt for untitled notes.
func effectiveNoteTitle(n model.Note) string {
	if t := strings.TrimSpace(n.Title); t != "" {
		return t
	}
	src := n.PlainText
	if strings.TrimSpace(src) == "" {
		src = n.Excerpt
	}
	normalized := strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
	for _, line := range strings.Split(normalized, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}
