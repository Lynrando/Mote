package noteops

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"path"
	"sort"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const (
	maxImportZipEntries     = 5000
	maxImportMarkdownBytes  = 10 << 20 // 10 MiB per markdown file
	maxImportImageBytes     = 50 << 20 // 50 MiB per image entry
	maxImportTotalTextBytes = 64 << 20 // 64 MiB combined markdown bytes
)

var importImageMimeByExt = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".svg":  "image/svg+xml",
}

// ImportMarkdownFile represents a single Markdown document payload for POST /api/v1/import/markdown.
type ImportMarkdownFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// ImportMarkdownInput is the request payload for POST /api/v1/import/markdown.
type ImportMarkdownInput struct {
	Files    []ImportMarkdownFile `json:"files"`
	FolderID *string              `json:"folder_id,omitempty"`
	Folder   string               `json:"folder,omitempty"`
}

// ImportResult summarizes the outcome of a Markdown or Zip import operation.
type ImportResult struct {
	FoldersCreated int      `json:"folders_created"`
	NotesCreated   int      `json:"notes_created"`
	BlobsCreated   int      `json:"blobs_created"`
	LinksResolved  int      `json:"links_resolved"`
	NoteIDs        []string `json:"note_ids"`
}

// ImportMarkdown imports a list of Markdown files (with YAML frontmatter, folder hierarchy,
// and two-pass global wikilink resolution).
func (s *Service) ImportMarkdown(ctx context.Context, in ImportMarkdownInput) (*ImportResult, error) {
	if len(in.Files) == 0 {
		return nil, &BadRequestError{Message: "import requires at least one markdown file"}
	}
	targetFolder := strings.TrimSpace(in.Folder)
	if in.FolderID != nil && strings.TrimSpace(*in.FolderID) != "" {
		targetFolder = strings.TrimSpace(*in.FolderID)
	}

	var entries []importDocEntry
	var totalBytes int64
	for idx, f := range in.Files {
		normPath := normalizeImportPath(f.Path)
		if normPath == "" {
			normPath = fmt.Sprintf("note-%d.md", idx+1)
		}
		if isIgnoredImportPath(normPath) {
			continue
		}
		totalBytes += int64(len(f.Content))
		if totalBytes > maxImportTotalTextBytes {
			return nil, &BadRequestError{Message: "combined markdown payload exceeds size limit"}
		}
		entries = append(entries, importDocEntry{
			relPath: normPath,
			content: f.Content,
		})
	}
	if len(entries) == 0 {
		return nil, &BadRequestError{Message: "no importable markdown files found"}
	}

	return s.runImport(ctx, entries, nil, nil, targetFolder)
}

// ImportZipBytes imports a Markdown/Obsidian .zip archive from raw bytes.
func (s *Service) ImportZipBytes(ctx context.Context, blobSvc *blob.Service, rawZip []byte, targetFolderRef string) (*ImportResult, error) {
	if len(rawZip) == 0 {
		return nil, &BadRequestError{Message: "zip payload cannot be empty"}
	}
	return s.ImportZip(ctx, blobSvc, bytes.NewReader(rawZip), int64(len(rawZip)), targetFolderRef)
}

// ImportZip imports a Markdown/Obsidian .zip archive:
//   - Parses YAML frontmatter (title, tags, pinned)
//   - Creates/reuses nested folders matching the archive's directory structure
//   - Uploads referenced local images (.png/.jpg/.jpeg/.gif/.webp/.svg) into CAS assets/ and
//     converts Markdown/Obsidian image references into moteImage nodes
//   - Performs a unified second pass to resolve all [[wikilinks]] and refresh note_links across
//     imported and pre-existing notes.
func (s *Service) ImportZip(ctx context.Context, blobSvc *blob.Service, r io.ReaderAt, size int64, targetFolderRef string) (*ImportResult, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, &BadRequestError{Code: "invalid_zip", Message: "invalid zip archive: " + err.Error()}
	}
	if len(zr.File) > maxImportZipEntries {
		return nil, &BadRequestError{Message: fmt.Sprintf("zip archive exceeds maximum entry limit (%d)", maxImportZipEntries)}
	}

	var (
		docs           []importDocEntry
		imagesByPath   = make(map[string]*zip.File)
		imagesByBase   = make(map[string][]*zip.File)
		totalTextBytes int64
	)

	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		normPath := normalizeImportPath(f.Name)
		if normPath == "" || isIgnoredImportPath(normPath) {
			continue
		}
		ext := strings.ToLower(path.Ext(normPath))
		if ext == ".md" || ext == ".markdown" {
			data, err := readZipEntryBounded(f, maxImportMarkdownBytes)
			if err != nil {
				return nil, &BadRequestError{Message: fmt.Sprintf("read %q: %v", normPath, err)}
			}
			totalTextBytes += int64(len(data))
			if totalTextBytes > maxImportTotalTextBytes {
				return nil, &BadRequestError{Message: "combined markdown size in zip exceeds limit"}
			}
			docs = append(docs, importDocEntry{
				relPath: normPath,
				content: string(data),
			})
			continue
		}
		if _, isImg := importImageMimeByExt[ext]; isImg {
			lower := strings.ToLower(normPath)
			imagesByPath[lower] = f
			base := strings.ToLower(path.Base(normPath))
			imagesByBase[base] = append(imagesByBase[base], f)
		}
	}

	if len(docs) == 0 {
		return nil, &BadRequestError{Message: "zip archive contains no markdown (.md) files"}
	}
	sort.Slice(docs, func(i, j int) bool {
		return docs[i].relPath < docs[j].relPath
	})

	imgLookup := &zipImageResolver{
		blobSvc:      blobSvc,
		imagesByPath: imagesByPath,
		imagesByBase: imagesByBase,
		uploaded:     make(map[string]*blob.UploadResult),
		seenBlobs:    make(map[string]struct{}),
	}

	return s.runImport(ctx, docs, imgLookup, blobSvc, targetFolderRef)
}

type importDocEntry struct {
	relPath string
	content string
}

type zipImageResolver struct {
	blobSvc      *blob.Service
	imagesByPath map[string]*zip.File
	imagesByBase map[string][]*zip.File
	uploaded     map[string]*blob.UploadResult
	seenBlobs    map[string]struct{}
	blobsCreated int
}

func (z *zipImageResolver) resolve(ctx context.Context, mdRelPath, rawTarget, alt string) *tiptap.ImageNodeAttrs {
	if z == nil || z.blobSvc == nil {
		return nil
	}
	trimmed := strings.TrimSpace(rawTarget)
	if trimmed == "" {
		return nil
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "data:") {
		return nil
	}

	// Strip optional #fragment or ?query
	if idx := strings.IndexAny(trimmed, "#?"); idx >= 0 {
		trimmed = trimmed[:idx]
	}
	if unescaped, err := url.PathUnescape(trimmed); err == nil && unescaped != "" {
		trimmed = unescaped
	}
	trimmed = strings.ReplaceAll(trimmed, "\\", "/")

	zf, matchedKey := z.findZipImage(mdRelPath, trimmed)
	if zf == nil {
		return nil
	}

	res, ok := z.uploaded[matchedKey]
	if !ok {
		data, err := readZipEntryBounded(zf, maxImportImageBytes)
		if err != nil || len(data) == 0 {
			return nil
		}
		ext := strings.ToLower(path.Ext(matchedKey))
		mimeType := importImageMimeByExt[ext]
		uploaded, err := z.blobSvc.Upload(ctx, mimeType, bytes.NewReader(data), nil, nil)
		if err != nil {
			return nil
		}
		z.uploaded[matchedKey] = uploaded
		if _, seen := z.seenBlobs[uploaded.SHA256]; !seen {
			z.seenBlobs[uploaded.SHA256] = struct{}{}
			z.blobsCreated++
		}
		res = uploaded
	}

	caption := strings.TrimSpace(alt)
	// Obsidian ![[image.png|300]] uses numeric alias for display width rather than caption.
	if isPureDigits(caption) {
		caption = ""
	}
	return &tiptap.ImageNodeAttrs{
		SHA256:  res.SHA256,
		Caption: caption,
		Width:   res.Width,
		Height:  res.Height,
	}
}

func (z *zipImageResolver) findZipImage(mdRelPath, target string) (*zip.File, string) {
	mdDir := path.Dir(mdRelPath)
	if mdDir == "." {
		mdDir = ""
	}

	candidates := make([]string, 0, 3)
	// 1. Relative to the Markdown file's directory
	if !strings.HasPrefix(target, "/") {
		joined := strings.TrimPrefix(path.Clean(path.Join(mdDir, target)), "/")
		if joined != "" && !strings.HasPrefix(joined, "..") {
			candidates = append(candidates, strings.ToLower(joined))
		}
	}
	// 2. From archive root
	rootClean := strings.TrimPrefix(path.Clean("/"+target), "/")
	if rootClean != "" {
		candidates = append(candidates, strings.ToLower(rootClean))
	}

	for _, cand := range candidates {
		if zf, ok := z.imagesByPath[cand]; ok {
			return zf, cand
		}
	}

	// 3. Obsidian-style basename fallback (prefer same-dir/closest match if multiple exist)
	base := strings.ToLower(path.Base(target))
	if matches := z.imagesByBase[base]; len(matches) > 0 {
		if len(matches) == 1 {
			key := strings.ToLower(normalizeImportPath(matches[0].Name))
			return matches[0], key
		}
		sort.Slice(matches, func(i, j int) bool {
			return matches[i].Name < matches[j].Name
		})
		key := strings.ToLower(normalizeImportPath(matches[0].Name))
		return matches[0], key
	}
	return nil, ""
}

func (s *Service) runImport(
	ctx context.Context,
	docs []importDocEntry,
	imgLookup *zipImageResolver,
	_ *blob.Service,
	targetFolderRef string,
) (*ImportResult, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}

	var baseFolderID *string
	if strings.TrimSpace(targetFolderRef) != "" {
		f, err := ws.resolveFolderRef(targetFolderRef, false)
		if err != nil {
			return nil, err
		}
		id := f.ID
		baseFolderID = &id
	}

	// Prepare converted documents & upload local images BEFORE opening the DB write transaction
	// so blob I/O never holds the SQLite writer lock.
	type preparedNote struct {
		folderSegments []string
		title          string
		docJSON        []byte
		plainText      string
		excerpt        string
		coverBlobHash  string
		tags           []string
		pinned         model.FlexBool
	}

	prepared := make([]preparedNote, 0, len(docs))
	for _, doc := range docs {
		fm, body := parseYAMLFrontmatter(doc.content)
		title := strings.TrimSpace(fm.Title)
		if title == "" {
			title = stemFromImportPath(doc.relPath)
		}

		var resolver tiptap.ImageResolver
		if imgLookup != nil {
			mdPath := doc.relPath
			resolver = func(rawTarget, alt string) *tiptap.ImageNodeAttrs {
				return imgLookup.resolve(ctx, mdPath, rawTarget, alt)
			}
		}

		docJSON := tiptap.MarkdownToDocBytesWithImages(body, resolver)
		plainText, excerpt, coverHash, _ := tiptap.ExtractProjection(docJSON)
		mergedTags := MergeTagLists(fm.Tags)

		var segs []string
		dir := path.Dir(doc.relPath)
		if dir != "." && dir != "/" && dir != "" {
			for _, seg := range strings.Split(dir, "/") {
				if cleanSeg := strings.TrimSpace(seg); cleanSeg != "" && cleanSeg != "." {
					segs = append(segs, cleanSeg)
				}
			}
		}

		prepared = append(prepared, preparedNote{
			folderSegments: segs,
			title:          title,
			docJSON:        docJSON,
			plainText:      plainText,
			excerpt:        excerpt,
			coverBlobHash:  coverHash,
			tags:           mergedTags,
			pinned:         model.FlexBool(fm.Pinned),
		})
	}

	nowMs := s.nowMs()
	var (
		createdFolderIDs []string
		createdNoteIDs   = make([]string, 0, len(prepared))
	)

	// Pass 1: Create/reuse folders and insert all imported notes atomically.
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		allFolders, err := tx.ListFolders(ctx)
		if err != nil {
			return err
		}

		ensureFolderSegment := func(parentID *string, name string) (string, error) {
			var siblingOrders []string
			for _, f := range allFolders {
				if f.DeletedAt != nil {
					continue
				}
				if ptrEqual(f.ParentID, parentID) {
					siblingOrders = append(siblingOrders, f.SortOrder)
					if strings.EqualFold(strings.TrimSpace(f.Name), name) {
						return f.ID, nil
					}
				}
			}
			newFolder := model.Folder{
				ID:        model.NewUUIDv7(),
				ParentID:  parentID,
				Name:      name,
				Icon:      "",
				SortOrder: nextSortOrder(siblingOrders),
				CreatedAt: nowMs,
				UpdatedAt: nowMs,
				DeletedAt: nil,
			}
			if err := tx.UpsertFolder(ctx, newFolder); err != nil {
				return "", err
			}
			allFolders = append(allFolders, newFolder)
			createdFolderIDs = append(createdFolderIDs, newFolder.ID)
			return newFolder.ID, nil
		}

		for _, item := range prepared {
			curParent := baseFolderID
			for _, seg := range item.folderSegments {
				fid, err := ensureFolderSegment(curParent, seg)
				if err != nil {
					return err
				}
				idCopy := fid
				curParent = &idCopy
			}

			noteID := model.NewUUIDv7()
			note := model.Note{
				ID:            noteID,
				FolderID:      curParent,
				DatabaseID:    nil,
				Title:         item.title,
				ContentJSON:   json.RawMessage(item.docJSON),
				PlainText:     item.plainText,
				Excerpt:       item.excerpt,
				CoverBlobHash: item.coverBlobHash,
				Pinned:        item.pinned,
				CreatedAt:     nowMs,
				UpdatedAt:     nowMs,
				DeletedAt:     nil,
			}
			if err := tx.UpsertNote(ctx, note); err != nil {
				return err
			}
			if len(item.tags) > 0 {
				if err := setNoteTagsTx(ctx, tx, noteID, item.tags, nowMs); err != nil {
					return err
				}
			}
			createdNoteIDs = append(createdNoteIDs, noteID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Pass 2: Reload workspace metadata (including all newly imported folders & notes) and resolve
	// all [[wikilinks]] across imported notes AND any pre-existing notes with pending unresolved links.
	importedSet := make(map[string]struct{}, len(createdNoteIDs))
	for _, id := range createdNoteIDs {
		importedSet[id] = struct{}{}
	}

	var (
		wsAfter    *workspaceSnapshot
		candidates []model.Note
	)
	if uStore, ok := s.store.(unresolvedLinksStore); ok {
		wsAfter, err = s.loadWorkspaceMetadata(ctx)
		if err != nil {
			return nil, err
		}
		seenCand := make(map[string]struct{}, len(createdNoteIDs))
		for i, id := range createdNoteIDs {
			if i < len(prepared) && bytes.Contains(prepared[i].docJSON, []byte(`"noteLink"`)) {
				seenCand[id] = struct{}{}
			}
		}
		if pendingIDs, pErr := uStore.ListNoteIDsWithUnresolvedLinks(ctx); pErr == nil {
			for _, id := range pendingIDs {
				seenCand[id] = struct{}{}
			}
		}
		candidates = make([]model.Note, 0, len(seenCand))
		for id := range seenCand {
			full, gErr := s.store.GetNote(ctx, id)
			if gErr != nil {
				return nil, gErr
			}
			if full != nil && full.DeletedAt == nil {
				candidates = append(candidates, *full)
			}
		}
	} else {
		wsAfter, err = s.loadWorkspace(ctx)
		if err != nil {
			return nil, err
		}
		candidates = wsAfter.notes
	}

	type linkUpdate struct {
		note    model.Note
		dbLinks []model.NoteLink
		docMod  bool
	}
	var (
		updates       []linkUpdate
		linksResolved int
	)

	for _, n := range candidates {
		if n.DeletedAt != nil {
			continue
		}
		_, isImported := importedSet[n.ID]
		if !bytes.Contains(n.ContentJSON, []byte(`"noteLink"`)) {
			if isImported {
				updates = append(updates, linkUpdate{note: n, dbLinks: nil, docMod: false})
			}
			continue
		}

		var srcEffFolder *string
		if n.DatabaseID == nil {
			srcEffFolder = wsAfter.resolveNoteFolder(n.FolderID)
		}

		resolvedHere := 0
		updatedDoc, extracted, changed, err := tiptap.ResolveNoteLinks(n.ContentJSON, func(link tiptap.ExtractedNoteLink) (string, bool) {
			if link.TargetID != "" {
				if link.TargetID == n.ID {
					return link.TargetID, false
				}
				if target, ok := wsAfter.noteByID[link.TargetID]; ok && target.DeletedAt == nil {
					return target.ID, false
				}
				if !isImported {
					return link.TargetID, false
				}
			}
			query := strings.TrimSpace(link.RawTarget)
			if query == "" {
				query = strings.TrimSpace(link.Label)
			}
			if query == "" {
				return link.TargetID, false
			}
			matchedID := wsAfter.resolveNoteLinkByTarget(query, srcEffFolder, n.DatabaseID)
			if matchedID == "" || matchedID == n.ID {
				return link.TargetID, false
			}
			// For pre-existing notes, only backfill links targeting newly imported notes.
			if !isImported {
				if _, targetsImported := importedSet[matchedID]; !targetsImported {
					return link.TargetID, false
				}
			}
			if matchedID != link.TargetID {
				resolvedHere++
				return matchedID, true
			}
			return link.TargetID, false
		})
		if err != nil {
			continue
		}

		if isImported || changed {
			updatedNote := n
			if changed {
				updatedNote.ContentJSON = json.RawMessage(updatedDoc)
			}
			dbLinks := wsAfter.buildDBLinksFromExtracted(n.ID, extracted, nowMs)
			updates = append(updates, linkUpdate{
				note:    updatedNote,
				dbLinks: dbLinks,
				docMod:  changed,
			})
			linksResolved += resolvedHere
		}
	}

	var backfilledExistingIDs []string
	if len(updates) > 0 {
		err = s.store.WithTx(ctx, func(tx db.Tx) error {
			for _, u := range updates {
				if u.docMod {
					if err := tx.UpsertNote(ctx, u.note); err != nil {
						return err
					}
					if _, isImported := importedSet[u.note.ID]; !isImported {
						backfilledExistingIDs = append(backfilledExistingIDs, u.note.ID)
					}
				}
				if err := tx.ReplaceNoteLinks(ctx, u.note.ID, u.dbLinks); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	for _, fid := range createdFolderIDs {
		s.publish("folder", fid, "upsert")
	}
	for _, nid := range createdNoteIDs {
		s.publish("note", nid, "upsert")
	}
	for _, nid := range backfilledExistingIDs {
		s.publish("note", nid, "upsert")
	}

	blobsCreated := 0
	if imgLookup != nil {
		blobsCreated = imgLookup.blobsCreated
	}

	return &ImportResult{
		FoldersCreated: len(createdFolderIDs),
		NotesCreated:   len(createdNoteIDs),
		BlobsCreated:   blobsCreated,
		LinksResolved:  linksResolved,
		NoteIDs:        createdNoteIDs,
	}, nil
}

// --- Frontmatter & Path Helpers ---

type parsedFrontmatter struct {
	Title  string
	Tags   []string
	Pinned bool
}

// parseYAMLFrontmatter extracts common YAML frontmatter fields (title, tags/tag, pinned)
// and returns the remaining Markdown body. Handles quoted strings, inline arrays ([a, b]),
// comma-separated tags, and multi-line YAML lists (- item).
func parseYAMLFrontmatter(raw string) (parsedFrontmatter, string) {
	normalized := strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	// Strip UTF-8 BOM if present.
	normalized = strings.TrimPrefix(normalized, "\uFEFF")

	if !strings.HasPrefix(normalized, "---\n") && normalized != "---" {
		return parsedFrontmatter{}, raw
	}
	lines := strings.Split(normalized, "\n")
	closeIdx := -1
	for i := 1; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if t == "---" || t == "..." {
			closeIdx = i
			break
		}
	}
	if closeIdx == -1 {
		return parsedFrontmatter{}, raw
	}

	var fm parsedFrontmatter
	inTagsList := false

	for i := 1; i < closeIdx; i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		// Multi-line YAML sequence item under tags:
		if inTagsList && strings.HasPrefix(trimmed, "-") {
			item := strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))
			if tag := cleanYAMLTag(unquoteYAMLScalar(item)); tag != "" {
				fm.Tags = append(fm.Tags, tag)
			}
			continue
		}

		colonIdx := strings.IndexByte(line, ':')
		if colonIdx <= 0 {
			inTagsList = false
			continue
		}

		key := strings.ToLower(strings.TrimSpace(line[:colonIdx]))
		val := strings.TrimSpace(line[colonIdx+1:])
		inTagsList = false

		switch key {
		case "title":
			fm.Title = unquoteYAMLScalar(val)
		case "pinned":
			fm.Pinned = strings.EqualFold(unquoteYAMLScalar(val), "true")
		case "tags", "tag":
			if val == "" {
				inTagsList = true
				continue
			}
			fm.Tags = append(fm.Tags, parseYAMLInlineList(val)...)
		}
	}

	body := strings.Join(lines[closeIdx+1:], "\n")
	body = strings.TrimLeft(body, "\n")
	return fm, body
}

func parseYAMLInlineList(raw string) []string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		inner := strings.TrimSpace(s[1 : len(s)-1])
		if inner == "" {
			return nil
		}
		parts := splitYAMLListItems(inner)
		var out []string
		for _, p := range parts {
			if tag := cleanYAMLTag(unquoteYAMLScalar(p)); tag != "" {
				out = append(out, tag)
			}
		}
		return out
	}
	// Comma-separated or single scalar tag (e.g. "tags: go, notes" or "tags: go")
	var out []string
	for _, p := range splitYAMLListItems(s) {
		if tag := cleanYAMLTag(unquoteYAMLScalar(p)); tag != "" {
			out = append(out, tag)
		}
	}
	return out
}

func splitYAMLListItems(s string) []string {
	var (
		parts   []string
		cur     strings.Builder
		inQuote byte
	)
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inQuote != 0 {
			if ch == '\\' && inQuote == '"' && i+1 < len(s) {
				cur.WriteByte(ch)
				i++
				cur.WriteByte(s[i])
				continue
			}
			if ch == inQuote {
				inQuote = 0
			}
			cur.WriteByte(ch)
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			cur.WriteByte(ch)
			continue
		}
		if ch == ',' {
			parts = append(parts, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if rest := strings.TrimSpace(cur.String()); rest != "" {
		parts = append(parts, rest)
	}
	return parts
}

func unquoteYAMLScalar(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var out string
		if err := json.Unmarshal([]byte(s), &out); err == nil {
			return strings.TrimSpace(out)
		}
		return strings.TrimSpace(s[1 : len(s)-1])
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		inner := strings.ReplaceAll(s[1:len(s)-1], "''", "'")
		return strings.TrimSpace(inner)
	}
	return s
}

func cleanYAMLTag(s string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "#"))
}

func normalizeImportPath(raw string) string {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	s = strings.TrimPrefix(s, "./")
	s = path.Clean("/" + s)
	s = strings.TrimPrefix(s, "/")
	if s == "" || s == "." {
		return ""
	}
	return s
}

func isIgnoredImportPath(normPath string) bool {
	for _, seg := range strings.Split(normPath, "/") {
		if seg == "" {
			continue
		}
		if seg == "__MACOSX" || strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

func stemFromImportPath(normPath string) string {
	base := path.Base(normPath)
	ext := path.Ext(base)
	if strings.EqualFold(ext, ".md") || strings.EqualFold(ext, ".markdown") {
		base = base[:len(base)-len(ext)]
	}
	return strings.TrimSpace(base)
}

func readZipEntryBounded(f *zip.File, maxBytes int64) ([]byte, error) {
	if f.UncompressedSize64 > uint64(maxBytes) {
		return nil, fmt.Errorf("entry exceeds size limit (%d bytes)", maxBytes)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("entry exceeds size limit (%d bytes)", maxBytes)
	}
	return data, nil
}

func isPureDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
