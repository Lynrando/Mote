package cli

import (
	"archive/zip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	syncsvc "github.com/Lynrando/Mote/internal/service/sync"
	"github.com/Lynrando/Mote/internal/yjsutil"
)

var (
	sanitizeSegRe    = regexp.MustCompile(`[/\\:*?"<>|\x00-\x1f]`)
	multiSpaceRe     = regexp.MustCompile(`\s+`)
	yamlSpecialRe    = regexp.MustCompile(`[:#\[\]{}&*!|>'"%@` + "`" + `\n\r]`)
	yamlAmbiguousRe  = regexp.MustCompile(`(?i)^(true|false|null|yes|no|~|\d+(\.\d+)?)$`)
	validSHA256Re    = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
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

// ExportResult summarizes a completed `mote export` archive.
type ExportResult struct {
	OutPath   string   `json:"out"`
	NoteCount int      `json:"note_count"`
	BlobCount int      `json:"blob_count"`
	Files     []string `json:"files"`
}

// ExportZip fetches the full workspace over HTTP (bootstrap + CRDT states + CAS blobs),
// resolves the two-phase folder tree, renders Markdown + YAML Frontmatter, and writes a `.zip` archive.
func ExportZip(ctx context.Context, client *Client, outPath string, includeTrash bool) (*ExportResult, error) {
	if strings.TrimSpace(outPath) == "" {
		return nil, fmt.Errorf("--out <backup.zip> is required")
	}

	var (
		allDBs      []model.Database
		allFolders  []model.Folder
		allPropDefs []model.PropertyDefinition
		allNotes    []model.Note
		allPropVals []model.NotePropertyValue
	)

	stage := "databases"
	afterID := ""
	for {
		page, err := client.FetchBootstrapPage(ctx, stage, afterID, 500)
		if err != nil {
			return nil, fmt.Errorf("bootstrap stage=%s: %w", stage, err)
		}
		switch page.Stage {
		case "databases":
			var batch []model.Database
			_ = json.Unmarshal(page.Items, &batch)
			allDBs = append(allDBs, batch...)
		case "folders":
			var batch []model.Folder
			_ = json.Unmarshal(page.Items, &batch)
			allFolders = append(allFolders, batch...)
		case "property_definitions":
			var batch []model.PropertyDefinition
			_ = json.Unmarshal(page.Items, &batch)
			allPropDefs = append(allPropDefs, batch...)
		case "notes":
			var batch []model.Note
			_ = json.Unmarshal(page.Items, &batch)
			allNotes = append(allNotes, batch...)
		case "note_property_values":
			var batch []model.NotePropertyValue
			_ = json.Unmarshal(page.Items, &batch)
			allPropVals = append(allPropVals, batch...)
		}
		if !page.HasMore || page.NextStage == "" {
			break
		}
		stage = page.NextStage
		afterID = page.NextAfterID
	}

	tree := syncsvc.ResolveFolderTree(allFolders)
	folderPathMap := buildExportFolderPaths(allFolders, tree)

	dbByID := make(map[string]model.Database, len(allDBs))
	for _, d := range allDBs {
		dbByID[d.ID] = d
	}
	propDefByID := make(map[string]model.PropertyDefinition, len(allPropDefs))
	for _, p := range allPropDefs {
		propDefByID[p.ID] = p
	}
	propValsByNote := make(map[string][]model.NotePropertyValue)
	for _, pv := range allPropVals {
		propValsByNote[pv.NoteID] = append(propValsByNote[pv.NoteID], pv)
	}

	var notesToExport []model.Note
	for _, n := range allNotes {
		if includeTrash || n.DeletedAt == nil {
			notesToExport = append(notesToExport, n)
		}
	}
	sort.Slice(notesToExport, func(i, j int) bool {
		return notesToExport[i].ID < notesToExport[j].ID
	})

	type blobEntry struct {
		bytes []byte
		ext   string
	}
	blobCache := make(map[string]*blobEntry)
	ensureBlob := func(sha string) string {
		sha = strings.ToLower(strings.TrimSpace(sha))
		if !validSHA256Re.MatchString(sha) {
			return sha + ".bin"
		}
		if entry, ok := blobCache[sha]; ok {
			return sha + "." + entry.ext
		}
		data, ct, err := client.DownloadBlob(ctx, sha)
		ext := "bin"
		if err == nil && len(data) > 0 {
			ext = extensionForContentType(ct)
			blobCache[sha] = &blobEntry{bytes: data, ext: ext}
		} else {
			blobCache[sha] = &blobEntry{bytes: nil, ext: ext}
		}
		return sha + "." + ext
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return nil, err
	}
	tmpPath := outPath + ".tmp"
	f, err := os.Create(tmpPath)
	if err != nil {
		return nil, err
	}
	zw := zip.NewWriter(f)

	usedPaths := make(map[string]bool)
	var fileList []string

	for _, note := range notesToExport {
		var dirPath string
		switch {
		case note.DeletedAt != nil:
			dirPath = "Trash"
		case note.DatabaseID != nil:
			dirPath = "Database"
		default:
			eff := tree.ResolveNoteFolder(note.FolderID)
			if eff != nil && folderPathMap[*eff] != "" {
				dirPath = folderPathMap[*eff]
			} else {
				dirPath = "Inbox"
			}
		}

		depth := len(strings.Split(dirPath, "/"))
		assetPrefix := strings.Repeat("../", depth) + "assets/"

		baseName := sanitizeSegment(note.Title, "note-"+shortID(note.ID))
		filePath := dirPath + "/" + baseName + ".md"
		for dup := 2; usedPaths[strings.ToLower(filePath)]; dup++ {
			filePath = fmt.Sprintf("%s/%s-%d.md", dirPath, baseName, dup)
		}
		usedPaths[strings.ToLower(filePath)] = true

		// Fetch CRDT state and render Markdown + collect referenced blobs.
		var body string
		state, err := client.GetCRDTState(ctx, note.ID)
		if err == nil && state != nil && (state.SnapshotB64 != "" || len(state.Updates) > 0) {
			var snapBytes []byte
			if state.SnapshotB64 != "" {
				snapBytes, _ = base64.StdEncoding.DecodeString(state.SnapshotB64)
			}
			updates := make([][]byte, 0, len(state.Updates))
			for _, u := range state.Updates {
				if raw, decErr := base64.StdEncoding.DecodeString(u.UpdateB64); decErr == nil && len(raw) > 0 {
					updates = append(updates, raw)
				}
			}
			if md, _, mdErr := yjsutil.ExtractMarkdown(snapBytes, updates, func(sha string) string {
				return assetPrefix + ensureBlob(sha)
			}); mdErr == nil && md != "" {
				body = md
			}
		}
		if body == "" {
			body = note.PlainText
		}
		if validSHA256Re.MatchString(note.CoverBlobHash) {
			_ = ensureBlob(note.CoverBlobHash)
		}

		var dbRec *model.Database
		if note.DatabaseID != nil {
			if d, ok := dbByID[*note.DatabaseID]; ok {
				cp := d
				dbRec = &cp
			}
		}
		fm := buildExportYAMLFrontmatter(note, dbRec, propDefByID, propValsByNote[note.ID])
		heading := ""
		if note.Title != "" {
			heading = "# " + note.Title + "\n\n"
		}
		content := fm + "\n\n" + heading + body + "\n"

		w, err := zw.Create(filePath)
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return nil, err
		}
		if _, err := w.Write([]byte(content)); err != nil {
			_ = zw.Close()
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return nil, err
		}
		fileList = append(fileList, filePath)
	}

	// Write downloaded blobs into assets/<sha256>.<ext>
	blobSHAs := make([]string, 0, len(blobCache))
	for sha := range blobCache {
		blobSHAs = append(blobSHAs, sha)
	}
	sort.Strings(blobSHAs)

	blobCount := 0
	for _, sha := range blobSHAs {
		entry := blobCache[sha]
		if len(entry.bytes) == 0 {
			continue
		}
		assetPath := "assets/" + sha + "." + entry.ext
		w, err := zw.Create(assetPath)
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return nil, err
		}
		if _, err := w.Write(entry.bytes); err != nil {
			_ = zw.Close()
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return nil, err
		}
		fileList = append(fileList, assetPath)
		blobCount++
	}

	if err := zw.Close(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return nil, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}

	sort.Strings(fileList)
	return &ExportResult{
		OutPath:   outPath,
		NoteCount: len(notesToExport),
		BlobCount: blobCount,
		Files:     fileList,
	}, nil
}

func buildExportFolderPaths(folders []model.Folder, tree *syncsvc.FolderTreeIndex) map[string]string {
	byID := make(map[string]model.Folder, len(folders))
	childrenMap := make(map[string][]string)
	for _, f := range folders {
		byID[f.ID] = f
		if f.DeletedAt != nil {
			continue
		}
		pKey := ""
		if eff := tree.EffectiveParent[f.ID]; eff != nil {
			pKey = *eff
		}
		childrenMap[pKey] = append(childrenMap[pKey], f.ID)
	}
	for k, kids := range childrenMap {
		sort.Slice(kids, func(i, j int) bool {
			a, b := byID[kids[i]], byID[kids[j]]
			if a.SortOrder != b.SortOrder {
				return a.SortOrder < b.SortOrder
			}
			return a.ID < b.ID
		})
		childrenMap[k] = kids
	}

	pathByID := make(map[string]string)
	used := map[string]bool{"inbox": true, "database": true, "assets": true, "trash": true}

	var visit func(parentKey, prefix string)
	visit = func(parentKey, prefix string) {
		for _, fid := range childrenMap[parentKey] {
			f := byID[fid]
			baseSeg := sanitizeSegment(f.Name, "folder-"+shortID(fid))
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
	if note.Pinned {
		lines = append(lines, "pinned: true")
	}
	if dbRec != nil {
		lines = append(lines, "database: "+escapeYAMLString(dbRec.Name))
	}

	// Global tags
	if tagsDef, ok := propDefs[model.SysPropTagsID]; ok {
		var cfg noteops.PropertyConfig
		_ = json.Unmarshal([]byte(tagsDef.ConfigJSON), &cfg)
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
		var cfg noteops.PropertyConfig
		_ = json.Unmarshal([]byte(def.ConfigJSON), &cfg)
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
		var parsed any
		if err := json.Unmarshal([]byte(pv.ValueJSON), &parsed); err != nil {
			continue
		}
		if m, ok := parsed.(map[string]any); ok {
			if v, has := m["v"]; has {
				parsed = v
			}
		}
		if parsed == nil {
			continue
		}
		if def.Type == "select" {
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

func resolveMultiSelectLabels(valueJSON string, opts map[string]noteops.PropertyOption) []string {
	var m map[string]model.MultiSelectEntry
	if err := json.Unmarshal([]byte(valueJSON), &m); err != nil {
		return nil
	}
	type item struct {
		id  string
		hlc string
	}
	var active []item
	for id, e := range m {
		if e.Present {
			active = append(active, item{id: id, hlc: e.HLC})
		}
	}
	sort.Slice(active, func(i, j int) bool {
		if c := model.CompareHLC(active[i].hlc, active[j].hlc); c != 0 {
			return c < 0
		}
		return active[i].id < active[j].id
	})
	labels := make([]string, 0, len(active))
	for _, a := range active {
		if opt, ok := opts[a.id]; ok && opt.Label != "" {
			labels = append(labels, opt.Label)
		} else {
			labels = append(labels, a.id)
		}
	}
	return labels
}

func sanitizeSegment(name, fallback string) string {
	s := sanitizeSegRe.ReplaceAllString(name, "_")
	s = multiSpaceRe.ReplaceAllString(s, " ")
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

func shortID(id string) string {
	if len(id) <= 18 {
		return id
	}
	return id[:18]
}
