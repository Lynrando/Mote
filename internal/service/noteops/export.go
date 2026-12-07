package noteops

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/tiptap"
)

var (
	sanitizeSegRe   = regexp.MustCompile(`[/\\:*?"<>|\x00-\x1f]`)
	exportSpacesRe  = regexp.MustCompile(`\s+`)
	yamlSpecialRe   = regexp.MustCompile(`[:#\[\]{}&*!|>'"%@` + "`" + `\n\r]`)
	yamlAmbiguousRe = regexp.MustCompile(`(?i)^(true|false|null|yes|no|~|\d+(\.\d+)?)$`)
	validSHA256Re   = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

	mimeToExtMapping = map[string]string{
		"image/png":       "png",
		"image/jpeg":      "jpg",
		"image/jpg":       "jpg",
		"image/webp":      "webp",
		"image/gif":       "gif",
		"image/svg+xml":   "svg",
		"application/pdf": "pdf",
		"text/plain":      "txt",
		"text/markdown":   "md",
	}
)

// ExportNoteMarkdown renders one note as YAML Frontmatter + Markdown along with a safe filename.
func (s *Service) ExportNoteMarkdown(ctx context.Context, idOrPrefix string) (filename string, markdown string, err error) {
	ws, note, err := s.loadMetadataAndFullNote(ctx, idOrPrefix)
	if err != nil {
		return "", "", err
	}

	var dbRec *model.Database
	if note.DatabaseID != nil {
		if d, ok := ws.dbByID[*note.DatabaseID]; ok {
			cp := d
			dbRec = &cp
		}
	}

	fm := buildExportYAMLFrontmatter(*note, dbRec, ws.propDefByID, ws.valsByNote[note.ID])
	body := tiptap.DocToMarkdown(note.ContentJSON)
	if body == "" {
		body = note.PlainText
	}
	heading := ""
	if note.Title != "" {
		heading = "# " + note.Title + "\n\n"
	}
	content := fm + "\n\n" + heading + body
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	base := sanitizeSegment(note.Title, "note-"+ws.uniqueShortID(note.ID))
	return base + ".md", content, nil
}

// ExportWorkspaceZip writes a folder-tree organized Markdown + YAML Frontmatter + assets/ .zip archive to w.
func (s *Service) ExportWorkspaceZip(ctx context.Context, blobSvc *blob.Service, w io.Writer, includeTrash bool) error {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return err
	}

	folderPathMap := buildExportFolderPaths(ws)

	var notesToExport []model.Note
	for _, n := range ws.notes {
		if includeTrash || n.DeletedAt == nil {
			notesToExport = append(notesToExport, n)
		}
	}
	sort.Slice(notesToExport, func(i, j int) bool {
		return notesToExport[i].ID < notesToExport[j].ID
	})

	// Track only blob metadata + chosen extension so blobs stream directly into the zip
	// instead of holding all attachment bytes in memory simultaneously.
	type blobRef struct {
		meta *model.Blob
		ext  string
	}
	blobRefs := make(map[string]*blobRef)
	ensureBlob := func(sha string) string {
		sha = strings.ToLower(strings.TrimSpace(sha))
		if !validSHA256Re.MatchString(sha) {
			return sha + ".bin"
		}
		if ref, ok := blobRefs[sha]; ok {
			return sha + "." + ref.ext
		}
		ext := "bin"
		if blobSvc != nil {
			meta, err := blobSvc.GetMetadata(ctx, sha)
			if err == nil && meta != nil && meta.SizeBytes > 0 {
				ext = extensionForContentType(meta.MimeType)
				blobRefs[sha] = &blobRef{meta: meta, ext: ext}
				return sha + "." + ext
			}
		}
		blobRefs[sha] = &blobRef{meta: nil, ext: ext}
		return sha + "." + ext
	}

	zw := zip.NewWriter(w)
	usedPaths := make(map[string]bool)

	for _, noteMeta := range notesToExport {
		note := noteMeta
		if full, err := s.store.GetNote(ctx, noteMeta.ID); err != nil {
			_ = zw.Close()
			return err
		} else if full != nil {
			note = *full
		}
		var dirPath string
		switch {
		case note.DeletedAt != nil:
			dirPath = "Trash"
		case note.DatabaseID != nil:
			dirPath = "Database"
		default:
			eff := ws.resolveNoteFolder(note.FolderID)
			if eff != nil && folderPathMap[*eff] != "" {
				dirPath = folderPathMap[*eff]
			} else {
				dirPath = "Notes"
			}
		}

		depth := len(strings.Split(dirPath, "/"))
		assetPrefix := strings.Repeat("../", depth) + "assets/"

		baseName := sanitizeSegment(note.Title, "note-"+ws.uniqueShortID(note.ID))
		filePath := dirPath + "/" + baseName + ".md"
		for dup := 2; usedPaths[strings.ToLower(filePath)]; dup++ {
			filePath = fmt.Sprintf("%s/%s-%d.md", dirPath, baseName, dup)
		}
		usedPaths[strings.ToLower(filePath)] = true

		body := tiptap.DocToMarkdownWithAssets(note.ContentJSON, func(sha string) string {
			return assetPrefix + ensureBlob(sha)
		})
		if body == "" {
			body = note.PlainText
		}
		if validSHA256Re.MatchString(note.CoverBlobHash) {
			_ = ensureBlob(note.CoverBlobHash)
		}

		var dbRec *model.Database
		if note.DatabaseID != nil {
			if d, ok := ws.dbByID[*note.DatabaseID]; ok {
				cp := d
				dbRec = &cp
			}
		}
		fm := buildExportYAMLFrontmatter(note, dbRec, ws.propDefByID, ws.valsByNote[note.ID])
		heading := ""
		if note.Title != "" {
			heading = "# " + note.Title + "\n\n"
		}
		content := fm + "\n\n" + heading + body + "\n"

		fw, err := zw.Create(filePath)
		if err != nil {
			_ = zw.Close()
			return err
		}
		if _, err := fw.Write([]byte(content)); err != nil {
			_ = zw.Close()
			return err
		}
	}

	blobSHAs := make([]string, 0, len(blobRefs))
	for sha := range blobRefs {
		blobSHAs = append(blobSHAs, sha)
	}
	sort.Strings(blobSHAs)

	for _, sha := range blobSHAs {
		ref := blobRefs[sha]
		if ref == nil || ref.meta == nil || blobSvc == nil {
			continue
		}
		rc, _, err := blobSvc.Open(ctx, ref.meta)
		if err != nil {
			continue
		}
		fw, err := zw.Create("assets/" + sha + "." + ref.ext)
		if err != nil {
			_ = rc.Close()
			_ = zw.Close()
			return err
		}
		if _, err := io.Copy(fw, rc); err != nil {
			_ = rc.Close()
			_ = zw.Close()
			return err
		}
		_ = rc.Close()
	}

	// Export all non-deleted whiteboards (standalone & embedded) into _whiteboards/.
	whiteboards, err := s.store.ListWhiteboards(ctx, false, true)
	if err != nil {
		_ = zw.Close()
		return err
	}
	sort.Slice(whiteboards, func(i, j int) bool {
		return whiteboards[i].ID < whiteboards[j].ID
	})
	for _, wb := range whiteboards {
		safeTitle := sanitizeSegment(wb.Title, "whiteboard")
		shortID := uniqueShortWhiteboardID(whiteboards, wb.ID)
		basePath := fmt.Sprintf("_whiteboards/%s-%s", safeTitle, shortID)
		jsonPath := basePath + ".mote-board.json"
		svgPath := basePath + ".svg"
		for dup := 2; usedPaths[strings.ToLower(jsonPath)]; dup++ {
			basePath = fmt.Sprintf("_whiteboards/%s-%s-%d", safeTitle, shortID, dup)
			jsonPath = basePath + ".mote-board.json"
			svgPath = basePath + ".svg"
		}
		usedPaths[strings.ToLower(jsonPath)] = true

		payload, err := json.MarshalIndent(wb, "", "  ")
		if err != nil {
			_ = zw.Close()
			return err
		}
		fw, err := zw.Create(jsonPath)
		if err != nil {
			_ = zw.Close()
			return err
		}
		if _, err := fw.Write(payload); err != nil {
			_ = zw.Close()
			return err
		}

		if thumb := strings.TrimSpace(wb.ThumbnailSVG); thumb != "" {
			usedPaths[strings.ToLower(svgPath)] = true
			sw, err := zw.Create(svgPath)
			if err != nil {
				_ = zw.Close()
				return err
			}
			if _, err := sw.Write([]byte(thumb)); err != nil {
				_ = zw.Close()
				return err
			}
		}
	}

	return zw.Close()
}

func uniqueShortWhiteboardID(all []model.Whiteboard, id string) string {
	for _, length := range []int{8, 12, 16, len(id)} {
		if length >= len(id) {
			return id
		}
		prefix := id[:length]
		count := 0
		for _, wb := range all {
			if strings.HasPrefix(wb.ID, prefix) {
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

func buildExportFolderPaths(ws *workspaceSnapshot) map[string]string {
	childrenMap := make(map[string][]string)
	for _, f := range ws.folders {
		if f.DeletedAt != nil {
			continue
		}
		pKey := ""
		if eff := ws.effectiveParent(f.ID); eff != nil {
			pKey = *eff
		}
		childrenMap[pKey] = append(childrenMap[pKey], f.ID)
	}
	for k, kids := range childrenMap {
		sort.Slice(kids, func(i, j int) bool {
			a, b := ws.folderByID[kids[i]], ws.folderByID[kids[j]]
			if a.SortOrder != b.SortOrder {
				return a.SortOrder < b.SortOrder
			}
			return a.ID < b.ID
		})
		childrenMap[k] = kids
	}

	pathByID := make(map[string]string)
	used := map[string]bool{"notes": true, "database": true, "assets": true, "trash": true, "_whiteboards": true}

	var visit func(parentKey, prefix string)
	visit = func(parentKey, prefix string) {
		for _, fid := range childrenMap[parentKey] {
			f := ws.folderByID[fid]
			baseSeg := sanitizeSegment(f.Name, "folder-"+fid[:min(8, len(fid))])
			candidate := baseSeg
			if prefix != "" {
				candidate = prefix + "/" + baseSeg
			}
			for suffix := 2; used[strings.ToLower(candidate)]; suffix++ {
				if prefix != "" {
					candidate = fmt.Sprintf("%s/%s (%d)", prefix, baseSeg, suffix)
				} else {
					candidate = fmt.Sprintf("%s (%d)", baseSeg, suffix)
				}
			}
			used[strings.ToLower(candidate)] = true
			pathByID[fid] = candidate
			visit(fid, candidate)
		}
	}
	visit("", "")
	return pathByID
}

func buildExportYAMLFrontmatter(
	note model.Note,
	dbRec *model.Database,
	propDefs map[string]model.PropertyDefinition,
	propVals []model.NotePropertyValue,
) string {
	lines := []string{"---"}
	lines = append(lines, "id: "+escapeYAMLString(note.ID))
	if note.Title != "" {
		lines = append(lines, "title: "+escapeYAMLString(note.Title))
	}
	lines = append(lines, "created_at: "+escapeYAMLString(time.UnixMilli(note.CreatedAt).UTC().Format(time.RFC3339)))
	lines = append(lines, "updated_at: "+escapeYAMLString(time.UnixMilli(note.UpdatedAt).UTC().Format(time.RFC3339)))
	if note.Pinned {
		lines = append(lines, "pinned: true")
	}
	if dbRec != nil {
		lines = append(lines, "database: "+escapeYAMLString(dbRec.Name))
	}

	// Global tags
	if tagsDef, ok := propDefs[model.SysPropTagsID]; ok {
		cfg := parsePropertyConfig(tagsDef.ConfigJSON)
		for _, pv := range propVals {
			if pv.PropertyID == model.SysPropTagsID && pv.DeletedAt == nil {
				labels := resolveMultiSelectLabels(pv.ValueJSON, cfg.Options)
				if len(labels) > 0 {
					lines = append(lines, "tags: "+formatYAMLSlice(labels))
				}
				break
			}
		}
	}

	// Custom properties
	type kv struct {
		key string
		val string
	}
	var custom []kv
	for _, pv := range propVals {
		if pv.DeletedAt != nil || pv.PropertyID == model.SysPropTagsID {
			continue
		}
		def, ok := propDefs[pv.PropertyID]
		if !ok || def.DeletedAt != nil {
			continue
		}
		cfg := parsePropertyConfig(def.ConfigJSON)
		key := strings.TrimSpace(def.Name)
		if key == "" {
			key = def.ID
		}
		if pv.ValueType == "multi_select" {
			labels := resolveMultiSelectLabels(pv.ValueJSON, cfg.Options)
			if len(labels) > 0 {
				custom = append(custom, kv{key: key, val: formatYAMLSlice(labels)})
			}
			continue
		}
		parsed := unwrapScalarValue(pv.ValueJSON)
		if parsed == nil {
			continue
		}
		if def.Type == "select" || def.Type == "status" {
			if s, ok := parsed.(string); ok {
				if opt, exists := cfg.Options[s]; exists && opt.Label != "" {
					parsed = opt.Label
				}
			}
		}
		custom = append(custom, kv{key: key, val: formatYAMLScalar(parsed)})
	}
	sort.Slice(custom, func(i, j int) bool { return custom[i].key < custom[j].key })
	for _, c := range custom {
		lines = append(lines, escapeYAMLString(c.key)+": "+c.val)
	}
	lines = append(lines, "---")
	return strings.Join(lines, "\n")
}

func resolveMultiSelectLabels(valueJSON string, opts map[string]PropertyOption) []string {
	ids := extractActiveMultiSelectIDs(valueJSON)
	if len(ids) == 0 {
		return nil
	}
	labels := make([]string, 0, len(ids))
	for _, id := range ids {
		if opt, ok := opts[id]; ok && opt.Label != "" {
			labels = append(labels, opt.Label)
		} else {
			labels = append(labels, id)
		}
	}
	return labels
}

func sanitizeSegment(name, fallback string) string {
	s := sanitizeSegRe.ReplaceAllString(name, "_")
	s = exportSpacesRe.ReplaceAllString(s, " ")
	s = strings.TrimRight(strings.TrimSpace(s), ".")
	if s == "" {
		return fallback
	}
	return s
}

func escapeYAMLString(val string) string {
	if val == "" || yamlSpecialRe.MatchString(val) || strings.TrimSpace(val) != val || yamlAmbiguousRe.MatchString(val) {
		raw, _ := json.Marshal(val)
		return string(raw)
	}
	return val
}

func formatYAMLSlice(vals []string) string {
	escaped := make([]string, len(vals))
	for i, v := range vals {
		escaped[i] = escapeYAMLString(v)
	}
	return "[" + strings.Join(escaped, ", ") + "]"
}

func formatYAMLScalar(v any) string {
	switch val := v.(type) {
	case bool:
		if val {
			return "true"
		}
		return "false"
	case float64:
		if val == float64(int64(val)) {
			return fmt.Sprintf("%d", int64(val))
		}
		return fmt.Sprintf("%v", val)
	case string:
		return escapeYAMLString(val)
	default:
		return escapeYAMLString(fmt.Sprint(v))
	}
}

func extensionForContentType(ct string) string {
	if ct == "" {
		return "bin"
	}
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		mediaType = strings.TrimSpace(ct)
	}
	if ext, ok := mimeToExtMapping[strings.ToLower(mediaType)]; ok {
		return ext
	}
	return "bin"
}
