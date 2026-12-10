package shell

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func isVisibleCollection(db model.Database) bool {
	if db.DeletedAt != nil {
		return false
	}
	if (db.ID == model.DefaultDatabaseID || db.ID == model.SysDefaultDatabaseID) && strings.TrimSpace(db.Name) == "" {
		return false
	}
	return true
}

func collectionDisplayTitle(db model.Database) string {
	if name := strings.TrimSpace(db.Name); name != "" {
		return name
	}
	return "Untitled"
}

func collectionFolderPath(snap state.WorkspaceSnapshot, db model.Database) string {
	if db.FolderID == nil {
		return ""
	}
	fid := strings.TrimSpace(*db.FolderID)
	if fid == "" {
		return ""
	}
	for _, f := range snap.Folders {
		if f.ID == fid && f.DeletedAt == nil {
			if p := strings.TrimSpace(f.Path); p != "" {
				return p
			}
			return strings.TrimSpace(f.Name)
		}
	}
	return ""
}

func collectionSearchSubtitle(snap state.WorkspaceSnapshot, db model.Database) string {
	meta := formatRecordCount(countCollectionRows(snap, db.ID))
	if fp := collectionFolderPath(snap, db); fp != "" {
		return fp + " · " + meta
	}
	return meta
}

const (
	maxSearchDocItems     = 40
	maxSearchColItems     = 20
	maxSearchFolderItems  = 20
	maxSearchTagItems     = 20
	maxSearchHeadingItems = 16
	searchVirtThreshold   = 24
	searchHeadingCacheCap = 64
)

type searchHeadingCacheKey struct {
	ops     *noteops.Service
	snapVer uint64
	noteID  string
}

var (
	searchHeadingCacheMu sync.Mutex
	searchHeadingCache   = make(map[searchHeadingCacheKey][]tiptap.HeadingItem, 16)
)

func cachedSearchNoteHeadings(ops *noteops.Service, snapVer uint64, noteID string) ([]tiptap.HeadingItem, bool) {
	key := searchHeadingCacheKey{ops: ops, snapVer: snapVer, noteID: noteID}
	searchHeadingCacheMu.Lock()
	if hs, ok := searchHeadingCache[key]; ok {
		searchHeadingCacheMu.Unlock()
		return hs, true
	}
	searchHeadingCacheMu.Unlock()

	hs, err := ops.GetNoteHeadings(context.Background(), noteID)
	if err != nil {
		return nil, false
	}
	searchHeadingCacheMu.Lock()
	if len(searchHeadingCache) >= searchHeadingCacheCap {
		clear(searchHeadingCache)
	}
	searchHeadingCache[key] = hs
	searchHeadingCacheMu.Unlock()
	return hs, true
}

func buildSearchFolderPathMap(snap state.WorkspaceSnapshot) map[string]string {
	m := make(map[string]string, len(snap.Folders))
	for _, f := range snap.Folders {
		if f.DeletedAt != nil {
			continue
		}
		if p := strings.TrimSpace(f.Path); p != "" {
			m[f.ID] = p
		} else {
			m[f.ID] = strings.TrimSpace(f.Name)
		}
	}
	return m
}

func buildSearchColRowCounts(snap state.WorkspaceSnapshot) map[string]int {
	counts := make(map[string]int, len(snap.Databases))
	for _, n := range snap.Notes {
		if n.DeletedAt == nil && n.DatabaseID != nil && *n.DatabaseID != "" {
			counts[*n.DatabaseID]++
		}
	}
	return counts
}

func collectionSearchSubtitleFast(folderPaths map[string]string, colCounts map[string]int, db model.Database) string {
	meta := formatRecordCount(colCounts[db.ID])
	if db.FolderID != nil {
		if fp := folderPaths[strings.TrimSpace(*db.FolderID)]; fp != "" {
			return fp + " · " + meta
		}
	}
	return meta
}

type searchItem struct {
	key       string
	section   string
	title     string
	subtitle  string
	icon      string
	iconColor ui.Color
	keys      []string
	isCommand bool
	score     int
	run       func()
}

// matchSearchScore checks whether every whitespace-separated lowercase token appears in
// title or extra, returning a relevance score favoring exact, prefix, word-boundary, and
// title-contained hits.
func matchSearchScore(title, extra, q string, tokens []string) (int, bool) {
	if len(tokens) == 0 {
		return 1, true
	}
	tl := strings.ToLower(strings.TrimSpace(title))
	el := strings.ToLower(extra)
	combined := tl
	if el != "" {
		combined = tl + " " + el
	}
	for _, tok := range tokens {
		if !strings.Contains(combined, tok) {
			return 0, false
		}
	}
	score := 120
	if q != "" {
		switch {
		case tl == q:
			score = 1000
		case strings.HasPrefix(tl, q):
			score = 760
		case strings.Contains(tl, q):
			score = 540
		}
	}
	allInTitle := true
	titleWords := strings.Fields(tl)
	for _, tok := range tokens {
		if strings.Contains(tl, tok) {
			score += 45
			for _, w := range titleWords {
				if strings.HasPrefix(w, tok) {
					score += 30
					break
				}
			}
		} else {
			allInTitle = false
			score += 10
		}
	}
	if allInTitle && score < 400 {
		score += 200
	}
	return score, true
}

func sortSearchSectionByScore(section []searchItem) []searchItem {
	if len(section) > 1 {
		sort.SliceStable(section, func(i, j int) bool {
			return section[i].score > section[j].score
		})
	}
	return section
}

func estimateSearchRowH(it searchItem) float32 {
	if strings.TrimSpace(it.subtitle) != "" {
		return 48
	}
	return 36
}

func (a *App) buildSearchItems(snap state.WorkspaceSnapshot, prefs state.UIPrefs) []searchItem {
	items, _, _ := a.buildSearchItemsDetailed(snap, prefs)
	return items
}

func (a *App) buildSearchItemsWithMeta(snap state.WorkspaceSnapshot, prefs state.UIPrefs) ([]searchItem, bool) {
	items, truncated, _ := a.buildSearchItemsDetailed(snap, prefs)
	return items, truncated
}

func (a *App) buildSearchItemsDetailed(snap state.WorkspaceSnapshot, prefs state.UIPrefs) ([]searchItem, bool, string) {
	truncated := false
	queryErr := ""
	qRaw := strings.TrimSpace(a.searchQuery)
	commandsOnly := strings.HasPrefix(qRaw, ">")
	if commandsOnly {
		qRaw = strings.TrimSpace(strings.TrimPrefix(qRaw, ">"))
	}
	q := strings.ToLower(qRaw)
	tokens := strings.Fields(q)
	curFolder := a.activeContextFolderID()

	_, hasPinnedHome := a.validHomeNote(snap, prefs)
	goHomeTitle := "Go to Workspace"
	if hasPinnedHome {
		goHomeTitle = "Go to Home"
	}

	createActions := []searchItem{
		{
			key: "act-new-note", section: "Create", title: "New Note", subtitle: "Create a blank note in the current location",
			icon: "file-plus", keys: design.FormatShortcutTokens("⌘N"), isCommand: true,
			run: func() { a.CreateNoteAndOpen(curFolder) },
		},
		{
			key: "act-new-folder", section: "Create", title: "New Folder", subtitle: "Organize notes, canvases, and collections",
			icon: "folder-plus", isCommand: true,
			run: func() { a.BeginCreateFolder(curFolder) },
		},
		{
			key: "act-new-wb", section: "Create", title: "New Canvas", subtitle: "Create an infinite canvas",
			icon: "board", isCommand: true,
			run: func() { a.CreateWhiteboardAndOpen(curFolder) },
		},
		{
			key: "act-new-col", section: "Create", title: "New Collection", subtitle: "Create a multi-view structured collection",
			icon: "layers", isCommand: true,
			run: func() { a.OpenCreateCollectionDialog(curFolder) },
		},
	}

	templateActions := make([]searchItem, 0, 1+len(snap.NoteTemplates))
	templateActions = append(templateActions, searchItem{
		key:       "act-new-note-tpl",
		section:   "Templates",
		title:     "New Note Template",
		subtitle:  "Create a reusable note template",
		icon:      "template",
		isCommand: true,
		run:       func() { a.CreateAndOpenNoteTemplate() },
	})
	for _, tpl := range snap.NoteTemplates {
		t := tpl
		name := strings.TrimSpace(t.Name)
		if name == "" {
			name = "Template"
		}
		templateActions = append(templateActions, searchItem{
			key:       "act-tpl-" + t.ID,
			section:   "Templates",
			title:     "New from " + name,
			subtitle:  "Create a new note from saved template",
			icon:      "template",
			isCommand: true,
			run:       func() { a.InstantiateNoteTemplateAndOpen(t.ID, curFolder) },
		})
	}

	navActions := []searchItem{
		{
			key: "act-home", section: "Navigate", title: goHomeTitle,
			icon: "home",
			run: func() {
				if hasPinnedHome {
					a.OpenHome()
				} else {
					a.OpenWorkspaceRoot()
				}
			},
		},
		{
			key: "act-tags", section: "Navigate", title: "Browse All Tags",
			subtitle: "View and filter all #tags across folders",
			icon:     "hash",
			run:      func() { a.OpenTags() },
		},
		{
			key: "act-trash", section: "Navigate", title: "Open Trash", subtitle: "Restore or empty deleted notes, folders, canvases, and collections",
			icon: "bin",
			run:  func() { a.OpenSettingsSection(settingsSecTrash) },
		},
		{
			key: "act-settings", section: "Navigate", title: "Open Settings",
			icon: "settings", keys: design.FormatShortcutTokens("⌘,"),
			run: func() { a.OpenSettings() },
		},
	}

	utilityActions := []searchItem{
		{
			key: "act-dark", section: "Actions", title: "Toggle Dark / Light Mode",
			icon: "moon", keys: design.FormatShortcutTokens("⌃⌘D"), isCommand: true,
			run: func() { a.ToggleDarkMode() },
		},
		{
			key: "act-sidebar", section: "Actions", title: "Toggle Sidebar",
			icon: "sidebar", keys: design.FormatShortcutTokens("⌘\\"), isCommand: true,
			run: func() { a.ToggleSidebar() },
		},
		{
			key: "act-focus", section: "Actions", title: "Toggle Focus Mode",
			icon: "maximize", keys: design.FormatShortcutTokens("⌘."), isCommand: true,
			run: func() { a.ToggleFocusMode() },
		},
		{
			key: "act-import-files", section: "Actions", title: "Import Markdown Files…", subtitle: "Markdown files or .zip backups",
			icon: "upload", isCommand: true,
			run: func() { a.TriggerImport() },
		},
		{
			key: "act-import-folder", section: "Actions", title: "Import Markdown Folder…", subtitle: "Import folder and subfolders with local images",
			icon: "folder-open", isCommand: true,
			run: func() { a.TriggerImportFolder() },
		},
		{
			key: "act-export-zip", section: "Actions", title: "Export Workspace Backup (.zip)…", subtitle: "Save a full portable archive of all notes and assets",
			icon: "download", isCommand: true,
			run: func() { a.ExportWorkspaceZip() },
		},
		{
			key: "act-shortcuts", section: "Actions", title: "Keyboard Shortcuts",
			icon: "keyboard", keys: design.FormatShortcutTokens("⌘/"), isCommand: true,
			run: func() { a.OpenShortcuts() },
		},
	}

	var items []searchItem

	if commandsOnly {
		for _, group := range [][]searchItem{createActions, templateActions, navActions, utilityActions} {
			var matched []searchItem
			for _, act := range group {
				if score, ok := matchSearchScore(act.title, act.subtitle, q, tokens); ok {
					act.score = score
					matched = append(matched, act)
				}
			}
			items = append(items, sortSearchSectionByScore(matched)...)
		}
		return items, false, ""
	}

	if q == "" {
		// Empty state: Recently viewed docs (notes, whiteboards, & collections) + quick actions.
		folderPaths := buildSearchFolderPathMap(snap)
		colCounts := buildSearchColRowCounts(snap)
		colByID := make(map[string]model.Database, len(snap.Databases))
		for _, db := range snap.Databases {
			if isVisibleCollection(db) {
				colByID[db.ID] = db
			}
		}
		// Batch-resolve all candidate doc IDs in a single pass instead of rebuilding maps per item.
		recentDocIDs := make([]string, 0, len(prefs.RecentNoteIDs))
		for _, rawID := range prefs.RecentNoteIDs {
			id := strings.TrimSpace(rawID)
			if id == "" || strings.HasPrefix(id, "col:") || strings.HasPrefix(id, "db:") {
				continue
			}
			recentDocIDs = append(recentDocIDs, id)
		}
		resolvedRecent := make(map[string]state.DocItem, len(recentDocIDs))
		if len(recentDocIDs) > 0 {
			for _, d := range state.ResolveRecentDocs(snap, recentDocIDs) {
				if _, exists := resolvedRecent[d.ID]; !exists {
					resolvedRecent[d.ID] = d
				}
			}
		}
		seenRecent := make(map[string]bool, len(prefs.RecentNoteIDs))
		appendRecentCol := func(db model.Database) {
			rk := "col:" + db.ID
			if seenRecent[rk] {
				return
			}
			seenRecent[rk] = true
			dbID := db.ID
			items = append(items, searchItem{
				key:      "recent-col-" + dbID,
				section:  "Recent",
				title:    collectionDisplayTitle(db),
				subtitle: collectionSearchSubtitleFast(folderPaths, colCounts, db),
				icon:     "layers",
				run:      func() { a.OpenCollection(dbID) },
			})
		}
		for _, rawID := range prefs.RecentNoteIDs {
			id := strings.TrimSpace(rawID)
			if id == "" {
				continue
			}
			if strings.HasPrefix(id, "col:") {
				if db, ok := colByID[strings.TrimPrefix(id, "col:")]; ok {
					appendRecentCol(db)
				}
				continue
			}
			if strings.HasPrefix(id, "db:") {
				if db, ok := colByID[strings.TrimPrefix(id, "db:")]; ok {
					appendRecentCol(db)
				}
				continue
			}
			if d, ok := resolvedRecent[id]; ok {
				rk := string(d.Kind) + ":" + d.ID
				if seenRecent[rk] {
					continue
				}
				seenRecent[rk] = true
				sub := d.FolderPath
				if d.Kind == state.DocKindWhiteboard {
					meta := formatElementCount(d.ElementCount)
					if sub != "" {
						sub += " · " + meta
					} else {
						sub = meta
					}
				} else if sub == "" {
					sub = formatRelativeTime(d.UpdatedAt)
				}
				items = append(items, searchItem{
					key:      "recent-" + string(d.Kind) + "-" + d.ID,
					section:  "Recent",
					title:    d.DisplayTitle(),
					subtitle: sub,
					icon:     docKindIconName(d.Kind),
					run: func() {
						if d.Kind == state.DocKindWhiteboard {
							a.OpenWhiteboard(d.ID)
						} else {
							a.OpenNote(d.ID)
						}
					},
				})
				continue
			}
			if db, ok := colByID[id]; ok {
				appendRecentCol(db)
			}
		}
		items = append(items, createActions...)
		items = append(items, templateActions...)
		items = append(items, navActions...)
		items = append(items, utilityActions...)
		return items, false, ""
	}

	folderPaths := buildSearchFolderPathMap(snap)
	colCounts := buildSearchColRowCounts(snap)

	// 1. Notes (FTS via noteops.SearchDetailed + local active notes including Collection records) & Whiteboards
	seenNote := make(map[string]bool)
	var docItems []searchItem
	var headingCandidates []struct {
		id    string
		title string
	}

	if ops := a.st.NoteOps(); ops != nil {
		res, err := ops.SearchDetailedWithVisibility(context.Background(), qRaw, maxSearchDocItems, noteops.VisibilityExcludeHidden)
		if err != nil {
			queryErr = "Full-text search unavailable — showing local matches"
		} else if res != nil {
			if len(res.Results) >= maxSearchDocItems {
				truncated = true
			}
			for rank, hit := range res.Results {
				seenNote[hit.ID] = true
				nid := hit.ID
				title := noteDisplayTitle(hit.Title, hit.Excerpt)
				sub := hit.FolderPath
				if sn := strings.TrimSpace(hit.Snippet); sn != "" {
					if sub != "" {
						sub += " · " + truncateRunes(sn, 44)
					} else {
						sub = truncateRunes(sn, 52)
					}
				}
				score, ok := matchSearchScore(title, hit.FolderPath+" "+hit.Excerpt+" "+hit.Snippet, q, tokens)
				if !ok {
					score = max(100, 320-rank*4)
				} else {
					score += max(0, 120-rank*2)
				}
				docItems = append(docItems, searchItem{
					key:      "fts-note-" + nid,
					section:  "Documents",
					title:    title,
					subtitle: sub,
					icon:     "doc",
					score:    score,
					run:      func() { a.OpenNote(nid) },
				})
				if len(headingCandidates) < 16 {
					headingCandidates = append(headingCandidates, struct {
						id    string
						title string
					}{id: nid, title: title})
				}
			}
		}
	}

	// Merge all active notes (including Collection records) with standalone whiteboards for local fallback.
	allDocs := state.BuildAllActiveNoteDocs(snap)
	for _, d := range state.BuildUnifiedDocs(snap) {
		if d.Kind == state.DocKindWhiteboard {
			allDocs = append(allDocs, d)
		}
	}
	type scoredDoc struct {
		doc   state.DocItem
		score int
	}
	var matchedDocs []scoredDoc
	for _, d := range allDocs {
		if d.Kind == state.DocKindNote && seenNote[d.ID] {
			continue
		}
		extra := d.FolderPath + " " + d.Excerpt
		if len(d.Tags) > 0 {
			extra += " " + strings.Join(d.Tags, " ")
		}
		if score, ok := matchSearchScore(d.DisplayTitle(), extra, q, tokens); ok {
			matchedDocs = append(matchedDocs, scoredDoc{doc: d, score: score})
		}
	}
	sort.SliceStable(matchedDocs, func(i, j int) bool {
		if matchedDocs[i].score != matchedDocs[j].score {
			return matchedDocs[i].score > matchedDocs[j].score
		}
		return matchedDocs[i].doc.UpdatedAt > matchedDocs[j].doc.UpdatedAt
	})
	for _, md := range matchedDocs {
		d := md.doc
		if len(docItems) >= maxSearchDocItems {
			truncated = true
			break
		}
		if d.Kind == state.DocKindNote {
			seenNote[d.ID] = true
			docItems = append(docItems, searchItem{
				key:      "doc-note-" + d.ID,
				section:  "Documents",
				title:    d.DisplayTitle(),
				subtitle: d.FolderPath,
				icon:     "doc",
				score:    md.score,
				run:      func() { a.OpenNote(d.ID) },
			})
			if len(headingCandidates) < 16 {
				headingCandidates = append(headingCandidates, struct {
					id    string
					title string
				}{id: d.ID, title: d.DisplayTitle()})
			}
			continue
		}
		sub := formatElementCount(d.ElementCount)
		if d.FolderPath != "" {
			sub = d.FolderPath + " · " + sub
		}
		docItems = append(docItems, searchItem{
			key:      "doc-wb-" + d.ID,
			section:  "Documents",
			title:    d.DisplayTitle(),
			subtitle: sub,
			icon:     "board",
			score:    md.score,
			run:      func() { a.OpenWhiteboard(d.ID) },
		})
	}
	items = append(items, sortSearchSectionByScore(docItems)...)

	// 2. Collections (excluding soft-deleted and unnamed DefaultDatabaseID, matching Sidebar)
	colNameByID := make(map[string]string, len(snap.Databases))
	var colItems []searchItem
	for _, db := range snap.Databases {
		if !isVisibleCollection(db) {
			continue
		}
		title := collectionDisplayTitle(db)
		colNameByID[db.ID] = title
		fp := ""
		if db.FolderID != nil {
			fp = folderPaths[strings.TrimSpace(*db.FolderID)]
		}
		if score, ok := matchSearchScore(title, fp+" "+db.Description, q, tokens); ok {
			dbID := db.ID
			colItems = append(colItems, searchItem{
				key:      "col-" + dbID,
				section:  "Collections",
				title:    title,
				subtitle: collectionSearchSubtitleFast(folderPaths, colCounts, db),
				icon:     "layers",
				score:    score,
				run:      func() { a.OpenCollection(dbID) },
			})
		}
	}
	sortSearchSectionByScore(colItems)
	if len(colItems) > maxSearchColItems {
		colItems = colItems[:maxSearchColItems]
		truncated = true
	}
	items = append(items, colItems...)

	// 2b. Templates (create from / edit existing Note Templates or Collection Templates directly via ⌘K)
	var tplItems []searchItem
	for _, act := range templateActions {
		if score, ok := matchSearchScore(act.title, act.subtitle, q, tokens); ok {
			act.score = score
			tplItems = append(tplItems, act)
		}
	}
	for _, tpl := range snap.NoteTemplates {
		t := tpl
		name := strings.TrimSpace(t.Name)
		if name == "" {
			name = "Untitled"
		}
		if score, ok := matchSearchScore("Edit template: "+name, "note template "+t.TitlePattern, q, tokens); ok {
			tplItems = append(tplItems, searchItem{
				key:      "edit-ntpl-" + t.ID,
				section:  "Templates",
				title:    "Edit template: " + name,
				subtitle: "Note template",
				icon:     "template",
				score:    score,
				run:      func() { a.openNoteTemplateEditor(t.ID, false) },
			})
		}
	}
	for _, tpl := range snap.Templates {
		if tpl.DeletedAt != nil || tpl.DatabaseID == nil || strings.TrimSpace(*tpl.DatabaseID) == "" {
			continue
		}
		t := tpl
		dbID := strings.TrimSpace(*t.DatabaseID)
		colName := colNameByID[dbID]
		if colName == "" {
			continue
		}
		name := strings.TrimSpace(t.Name)
		if name == "" {
			name = "Untitled"
		}
		if score, ok := matchSearchScore("Edit template: "+name, colName+" template "+t.TitlePattern, q, tokens); ok {
			tplItems = append(tplItems, searchItem{
				key:      "edit-ctpl-" + t.ID,
				section:  "Templates",
				title:    "Edit template: " + name,
				subtitle: colName + " template",
				icon:     "template",
				score:    score,
				run: func() {
					a.OpenCollection(dbID)
					a.openCollectionTemplateEditor(dbID, t.ID, false)
				},
			})
		}
	}
	items = append(items, sortSearchSectionByScore(tplItems)...)

	// 3. Folders
	wsIdx := a.workspaceIdx(snap)
	var folderItems []searchItem
	for _, f := range snap.Folders {
		if f.DeletedAt != nil {
			continue
		}
		if score, ok := matchSearchScore(f.Name, f.Path, q, tokens); ok {
			fid := f.ID
			sub := f.Path
			if sub == "" || sub == f.Name {
				sub = folderDisplayCountLabel(wsIdx, fid)
			}
			folderItems = append(folderItems, searchItem{
				key:      "folder-" + fid,
				section:  "Folders",
				title:    f.Name,
				subtitle: sub,
				icon:     "folder",
				score:    score,
				run:      func() { a.OpenFolder(fid) },
			})
		}
	}
	sortSearchSectionByScore(folderItems)
	if len(folderItems) > maxSearchFolderItems {
		folderItems = folderItems[:maxSearchFolderItems]
		truncated = true
	}
	items = append(items, folderItems...)

	// 3b. Tags (matches "#tag" or plain tag name query; hides unused 0-count tags)
	tagQuery := strings.TrimLeft(q, "#")
	tagTokens := strings.Fields(tagQuery)
	var tagItems []searchItem
	for _, ti := range snap.Tags {
		name := strings.TrimSpace(ti.Label)
		if name == "" || ti.Count <= 0 {
			continue
		}
		score := 100
		matched := strings.HasPrefix(q, "#") && tagQuery == ""
		if !matched && tagQuery != "" {
			score, matched = matchSearchScore(name, "", tagQuery, tagTokens)
		}
		if matched {
			tagName := name
			_, _, tagDot := design.TagColors(tagName, ti.Color)
			tagItems = append(tagItems, searchItem{
				key:       "tag-" + tagName,
				section:   "Tags",
				title:     tagName,
				subtitle:  formatItemCount(ti.Count),
				icon:      "hash",
				iconColor: tagDot,
				score:     score,
				run:       func() { a.OpenTag(tagName) },
			})
		}
	}
	sortSearchSectionByScore(tagItems)
	if len(tagItems) > maxSearchTagItems {
		tagItems = tagItems[:maxSearchTagItems]
		truncated = true
	}
	items = append(items, tagItems...)

	// 3c. Headings (active note first, plus candidate hits; cached per (ops, snap.Version, noteID))
	if ops := a.st.NoteOps(); ops != nil {
		checkedHeadings := make(map[string]bool)
		var headingItems []searchItem
		checkNoteHeadings := func(noteID, noteTitle string) {
			if noteID == "" || checkedHeadings[noteID] || (len(headingItems) >= maxSearchHeadingItems && truncated) {
				return
			}
			checkedHeadings[noteID] = true
			hs, ok := cachedSearchNoteHeadings(ops, snap.Version, noteID)
			if !ok {
				return
			}
			for hi, h := range hs {
				ht := strings.TrimSpace(h.Text)
				if ht == "" {
					continue
				}
				score, matched := matchSearchScore(ht, "", q, tokens)
				if !matched {
					continue
				}
				if len(headingItems) >= maxSearchHeadingItems {
					truncated = true
					return
				}
				nid := noteID
				headingText := ht
				headingIcon := "heading-1"
				if h.Level >= 1 && h.Level <= 6 {
					headingIcon = fmt.Sprintf("heading-%d", h.Level)
				}
				headingItems = append(headingItems, searchItem{
					key:      fmt.Sprintf("heading-%s-%d", nid, hi),
					section:  "Headings",
					title:    headingText,
					subtitle: noteTitle,
					icon:     headingIcon,
					score:    score,
					run: func() {
						if a.activeNoteID == nid && a.route == RouteNote && a.noteEditor != nil {
							a.noteEditor.ScrollToHeading(headingText)
							return
						}
						a.noteScrollHeading = headingText
						a.OpenNote(nid)
					},
				})
			}
		}

		if a.route != RouteHidden {
			if curID, active := a.currentActiveNote(); curID != "" && active != nil && !active.EffectiveHidden {
				checkNoteHeadings(curID, noteDisplayTitle(active.Title, active.Excerpt))
			}
		}
		for _, cand := range headingCandidates {
			checkNoteHeadings(cand.id, cand.title)
		}
		for _, n := range snap.Notes {
			if n.DeletedAt != nil || checkedHeadings[n.ID] {
				continue
			}
			if len(checkedHeadings) >= 32 {
				break
			}
			checkNoteHeadings(n.ID, noteDisplayTitle(n.Title, n.Excerpt))
		}
		items = append(items, sortSearchSectionByScore(headingItems)...)
	}

	// 4. Grouped Commands (Create / Navigate / Actions; Templates already matched in section 2b)
	for _, group := range [][]searchItem{createActions, navActions, utilityActions} {
		var matched []searchItem
		for _, act := range group {
			if score, ok := matchSearchScore(act.title, act.subtitle, q, tokens); ok {
				act.score = score
				matched = append(matched, act)
			}
		}
		items = append(items, sortSearchSectionByScore(matched)...)
	}

	return items, truncated, queryErr
}

func (a *App) cachedSearchItems(snap state.WorkspaceSnapshot, prefs state.UIPrefs) ([]searchItem, bool) {
	items, truncated, _ := a.cachedSearchItemsDetailed(snap, prefs)
	return items, truncated
}

func (a *App) cachedSearchItemsDetailed(snap state.WorkspaceSnapshot, prefs state.UIPrefs) ([]searchItem, bool, string) {
	recentKey := strings.Join(prefs.RecentNoteIDs, ",") + "|" + strings.TrimSpace(prefs.HomeNoteID)
	a.mu.Lock()
	activeID := a.activeNoteID
	a.mu.Unlock()
	if a.searchCacheValid &&
		a.searchCacheQuery == a.searchQuery &&
		a.searchCacheSnapVer == snap.Version &&
		a.searchCacheRoute == a.route &&
		a.searchCacheActiveID == activeID &&
		a.searchCacheTheme == string(prefs.ThemeMode) &&
		a.searchCacheSidebarCol == prefs.SidebarCollapsed &&
		a.searchCacheRecentKey == recentKey {
		return a.searchCacheItems, a.searchCacheTruncated, a.searchCacheErr
	}
	items, truncated, queryErr := a.buildSearchItemsDetailed(snap, prefs)
	a.searchCacheValid = true
	a.searchCacheQuery = a.searchQuery
	a.searchCacheSnapVer = snap.Version
	a.searchCacheRoute = a.route
	a.searchCacheActiveID = activeID
	a.searchCacheTheme = string(prefs.ThemeMode)
	a.searchCacheSidebarCol = prefs.SidebarCollapsed
	a.searchCacheRecentKey = recentKey
	a.searchCacheItems = items
	a.searchCacheTruncated = truncated
	a.searchCacheErr = queryErr
	return items, truncated, queryErr
}

// renderSearchDialog renders Mote's ⌘K / ⌘J Command & Search Palette built strictly on
// design.Scrim + design.NewDialog (w=560) + design.TextField + design.ApplyScrollbar + design.Kbd.
func (a *App) renderSearchDialog(c *ui.Context, snap state.WorkspaceSnapshot, prefs state.UIPrefs) {
	if !a.searchOpen {
		a.searchCacheValid = false
		return
	}
	if a.searchQuery != a.searchLastQuery {
		a.searchLastQuery = a.searchQuery
		a.searchIndex = 0
		a.searchScrollToSelected = true
	}

	items, truncated, queryErr := a.cachedSearchItemsDetailed(snap, prefs)
	commandsOnly := strings.HasPrefix(strings.TrimSpace(a.searchQuery), ">")
	if a.searchIndex >= len(items) {
		a.searchIndex = max(0, len(items)-1)
	}
	if a.searchIndex < 0 {
		a.searchIndex = 0
	}

	closeDlg := func() { a.searchOpen = false }
	createNoteFromQuery := func(rawQuery string) {
		q := strings.TrimSpace(rawQuery)
		if q == "" {
			return
		}
		curFolder := a.activeContextFolderID()
		a.searchOpen = false
		ops := a.st.NoteOps()
		if ops == nil {
			a.ToastError("Failed to create note", "Workspace service unavailable")
			return
		}
		a.flushActiveWork()
		created, err := ops.CreateNote(context.Background(), noteops.CreateNoteInput{
			Title:    q,
			FolderID: curFolder,
		})
		if err != nil {
			a.ToastError("Failed to create note", err.Error())
			return
		}
		_ = a.st.Refresh(context.Background())
		a.loadNoteDetailIntoEditor(created)
		a.recordLastCreatedKind(state.DocKindNote)
		a.OpenNote(created.ID)
	}
	createWhiteboardFromQuery := func(rawQuery string) {
		q := strings.TrimSpace(rawQuery)
		if q == "" {
			return
		}
		curFolder := a.activeContextFolderID()
		a.searchOpen = false
		ops := a.st.NoteOps()
		if ops == nil {
			a.ToastError("Failed to create canvas", "Workspace service unavailable")
			return
		}
		a.flushActiveWork()
		created, err := ops.CreateWhiteboard(context.Background(), noteops.CreateWhiteboardInput{
			Title:    q,
			FolderID: curFolder,
		})
		if err != nil {
			a.ToastError("Failed to create canvas", err.Error())
			return
		}
		_ = a.st.Refresh(context.Background())
		a.recordLastCreatedKind(state.DocKindWhiteboard)
		a.OpenWhiteboard(created.ID)
	}
	runSelected := func() {
		if !a.searchOpen {
			return
		}
		curItems, _, _ := a.cachedSearchItemsDetailed(snap, prefs)
		if len(curItems) == 0 {
			qTrim := strings.TrimSpace(a.searchQuery)
			if qTrim != "" && !strings.HasPrefix(qTrim, ">") {
				createNoteFromQuery(qTrim)
			}
			return
		}
		idx := a.searchIndex
		if idx < 0 || idx >= len(curItems) {
			idx = 0
		}
		chosen := curItems[idx]
		a.searchOpen = false
		if chosen.run != nil {
			chosen.run()
		}
	}

	ui.Overlay(c, func() {
		design.Scrim(c, "search-scrim", closeDlg, func(c *ui.Context) {
			// Toggle-close and arrow-key navigation MUST live inside the .Modal() scrim scope
			// so mygo/ui delivers them while the Command Palette modal is active.
			toggleK := c.Shortcut(ui.Cmd, ui.KeyK)
			toggleJ := c.Shortcut(ui.Cmd, ui.KeyJ)
			if toggleK || toggleJ {
				closeDlg()
				return
			}
			keyDown := c.Shortcut(0, ui.KeyDown)
			keyUp := c.Shortcut(0, ui.KeyUp)
			if keyDown && len(items) > 0 {
				a.searchIndex = (a.searchIndex + 1) % len(items)
				a.searchScrollToSelected = true
			}
			if keyUp && len(items) > 0 {
				a.searchIndex = (a.searchIndex - 1 + len(items)) % len(items)
				a.searchScrollToSelected = true
			}

			dlg := design.NewDialog("search-dialog").
				Width(560).
				OnEscape(closeDlg).
				OnEnter(runSelected).
				Render(c, func(c *ui.Context) {
					if theme.Dark() && design.UseLiquidGlass(c) {
						// Subtle neutral tint veil preserves dark legibility over vivid backdrop folders
						// without disabling the sheet's native Liquid Glass backdrop material.
						ui.Box(c).Key("search-dark-veil").
							Absolute().Top(0).Right(0).Bottom(0).Left(0).
							ZIndex(-1).
							PassThrough().
							Radius(design.SurfaceRadiusSheet).
							Background(theme.RGBF(14, 20, 34, 0.30))
					}

					// Frameless embedded Spotlight search header above a single calm bottom divider.
					prevQ := a.searchQuery
					wantFocus := a.searchFocus
					a.searchFocus = false
					const searchPlaceholder = "Search notes, #tags, or > commands…"
					var searchIn ui.Element
					searchRow := ui.Row(c).Key("search-input").
						FillWidth().
						Height(38).
						Padding(0, 10).
						Gap(10).
						AlignItems(ui.Center).
						Children(func() {
							design.Icon(c, "search", 16, design.ColorMutedForeground())
							searchIn = ui.TextInputBase(c.Key("search-input:input"), &a.searchQuery).
								Label(searchPlaceholder).
								Grow(1).
								FillHeight().
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(15).
								TextColor(design.ColorForeground()).
								Placeholder(searchPlaceholder).
								PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								Bind(&a.searchInputHandle).
								OnSubmit(func() { runSelected() })
							if wantFocus {
								design.FocusSelectAll(c, &a.searchInputHandle, searchIn)
							}
							if a.searchQuery != "" {
								design.FieldClearButton(c, "search-input:clear", "Clear search", func() {
									a.searchQuery = ""
									a.searchLastQuery = ""
									a.searchIndex = 0
									a.searchScrollToSelected = true
									searchIn.Focus()
								})
							}
						})
					design.AttachFieldFocus(searchRow, searchIn)
					if a.searchQuery != prevQ {
						a.searchLastQuery = a.searchQuery
						a.searchIndex = 0
						a.searchScrollToSelected = true
					}

					design.Separator(c)

					if queryErr != "" {
						ui.Row(c).Key("search-query-err").
							FillWidth().
							Padding(2, 10).
							Gap(6).
							AlignItems(ui.Center).
							Children(func() {
								design.Icon(c, "triangle-alert", 12, design.ColorMutedForeground())
								ui.Text(c, queryErr).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									TextColor(design.ColorMutedForeground())
							})
					}

					// Scrollable results area (fixed height so typing never jumps the dialog vertically)
					sc := ui.Scroll(c).Key("search-results-scroll").FillWidth().Height(340).TrackScroll(&a.searchScroll)
					design.ApplyScrollbar(sc, 0)
					sc.Children(func() {
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							topAnchor := ui.Box(c).Key("search-results-top").Height(0)
							if len(items) == 0 {
								a.searchScrollToSelected = false
								ui.Column(c).FillWidth().Padding(28, 12).Center().Gap(10).Children(func() {
									emptyMsg := "No matching results"
									if commandsOnly {
										emptyMsg = "No matching commands"
									}
									design.MutedLabel(c, emptyMsg)
									if q := strings.TrimSpace(a.searchQuery); q != "" && !commandsOnly {
										ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
											design.PrimaryButton("search-create-note").
												Size(design.ButtonSm).
												Icon("file-plus").
												Label(fmt.Sprintf("New Note \"%s\"", truncateRunes(q, 16))).
												OnClick(func() { createNoteFromQuery(q) }).
												Render(c)
											design.OutlineButton("search-create-wb").
												Size(design.ButtonSm).
												Icon("board").
												Label(fmt.Sprintf("New Canvas \"%s\"", truncateRunes(q, 16))).
												OnClick(func() { createWhiteboardFromQuery(q) }).
												Render(c)
										})
									}
								})
								return
							}

							// Virtualize long result lists using per-row 1-line vs 2-line height estimates while
							// always keeping the selected index mounted for ScrollIntoView.
							const (
								estSearchSectionH float32 = 24
								estSearchOverscan float32 = 240
							)
							virt := len(items) > searchVirtThreshold
							startIdx, endIdx := 0, len(items)
							var topGap, botGap float32
							if virt {
								viewTop := a.searchScroll.Y - estSearchOverscan
								viewBot := a.searchScroll.Y + 340 + estSearchOverscan
								var curY float32
								prevSec := ""
								foundStart := false
								for i, it := range items {
									rowH := estimateSearchRowH(it)
									if it.section != prevSec {
										prevSec = it.section
										rowH += estSearchSectionH
									}
									rowBot := curY + rowH
									if !foundStart && (rowBot >= viewTop || i == a.searchIndex) {
										startIdx = i
										topGap = curY
										foundStart = true
									}
									if foundStart && curY > viewBot && i > a.searchIndex {
										endIdx = i
										break
									}
									curY = rowBot
								}
								if !foundStart {
									startIdx = max(0, len(items)-1)
								}
								if endIdx < len(items) {
									var tailY float32
									tailSec := items[endIdx-1].section
									for i := endIdx; i < len(items); i++ {
										tailY += estimateSearchRowH(items[i])
										if items[i].section != tailSec {
											tailSec = items[i].section
											tailY += estSearchSectionH
										}
									}
									botGap = tailY
								}
							}
							if topGap > 0 {
								ui.Box(c).Key("search-virt-top").FillWidth().Height(topGap)
							}

							lastSection := ""
							if startIdx > 0 {
								lastSection = items[startIdx-1].section
							}
							dark := theme.Dark()
							for idx := startIdx; idx < endIdx; idx++ {
								it := items[idx]
								item := it
								i := idx
								if item.section != lastSection {
									lastSection = item.section
									design.MenuLabel(c, item.section)
								}
								selected := i == a.searchIndex
								row := ui.ButtonBase(c.Key("search-row-"+item.key)).
									Label(item.title).
									FillWidth().
									Padding(7, 10).
									Radius(design.G.MenuRowR).
									Border(0.75, ui.Transparent).
									Row().
									Gap(10).
									AlignItems(ui.Center).
									FocusRing(false).
									Cursor(ui.CursorPointer).
									Transition(design.WithMotion(c, design.TransitionColors())).
									OnClick(func() {
										a.searchOpen = false
										if item.run != nil {
											item.run()
										}
									})
								if selected {
									if dark {
										row.Background(design.Alpha(design.ColorBrandAccent(), 0.24)).
											Border(0.75, design.Alpha(theme.Hex(0x93c5fd), 0.26))
									} else {
										row.Background(design.ColorBrandAccentSoft()).
											Border(0.75, design.Alpha(design.ColorBrandAccent(), 0.20))
									}
									if a.searchScrollToSelected {
										if i == 0 {
											topAnchor.ScrollIntoView(ui.ScrollIntoViewOptions{
												Block:     ui.ScrollStart,
												Animation: &design.AnimSmoothScroll,
											})
										} else {
											row.ScrollIntoView(ui.ScrollIntoViewOptions{
												Block:     ui.ScrollNearest,
												Animation: &design.AnimSmoothScroll,
											})
										}
										a.searchScrollToSelected = false
									}
								} else if row.Hovered() {
									row.Background(design.ColorWashHover())
								}
								row.Children(func() {
									icCol := design.ColorMutedForeground()
									if item.iconColor.A > 0 {
										icCol = item.iconColor
									} else if selected {
										icCol = design.ColorForeground()
									}
									design.Icon(c, item.icon, 16, icCol)
									ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
										ui.Text(c, item.title).
											SingleLine().
											Font(theme.UIFamily()).
											FontSize(design.TextSM).
											FontWeight(500).
											TextColor(design.ColorForeground())
										if strings.TrimSpace(item.subtitle) != "" {
											subCol := design.ColorMutedForeground()
											if selected {
												if dark {
													subCol = theme.RGBF(226, 232, 240, 0.88)
												} else {
													subCol = design.Alpha(design.ColorForeground(), 0.72)
												}
											}
											ui.Text(c, item.subtitle).
												SingleLine().
												Font(theme.UIFamily()).
												FontSize(design.TextXS).
												TextColor(subCol)
										}
									})
									if len(item.keys) > 0 {
										ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(0).Children(func() {
											for _, k := range item.keys {
												design.Kbd(c, k)
											}
										})
									}
								})
							}
							if botGap > 0 {
								ui.Box(c).Key("search-virt-bot").FillWidth().Height(botGap)
							}
							if truncated {
								ui.Box(c).Key("search-truncated-hint").FillWidth().Padding(8, 10, 4, 10).Center().Children(func() {
									ui.Text(c, "Showing top matches — type more to refine").
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										TextColor(design.ColorMutedForeground())
								})
							}
						})
					})

					design.Separator(c)

					// Keyboard hints footer (10pt horizontal padding aligns with section headings and row icons).
					enterHint := "Open"
					if len(items) == 0 && strings.TrimSpace(a.searchQuery) != "" && !commandsOnly {
						enterHint = "New Note"
					} else if a.searchIndex >= 0 && a.searchIndex < len(items) && items[a.searchIndex].isCommand {
						enterHint = "Run"
					}
					ui.Row(c).FillWidth().Padding(0, 10).Gap(16).AlignItems(ui.Center).Children(func() {
						ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
							design.Kbd(c, "↑")
							design.Kbd(c, "↓")
							ui.Text(c, "Navigate").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
						})
						ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
							design.Kbd(c, design.FormatShortcut("↵"))
							ui.Text(c, enterHint).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
						})
						ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
							design.Kbd(c, "Esc")
							ui.Text(c, "Close").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
						})
					})
				})
			// Tighter vertical rhythm for the command palette dialog
			dlg.Padding(16).Gap(10)
		})
	})
}
