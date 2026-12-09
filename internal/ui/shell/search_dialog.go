package shell

import (
	"context"
	"fmt"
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
	run       func()
}

func (a *App) buildSearchItems(snap state.WorkspaceSnapshot, prefs state.UIPrefs) []searchItem {
	items, _ := a.buildSearchItemsWithMeta(snap, prefs)
	return items
}

func (a *App) buildSearchItemsWithMeta(snap state.WorkspaceSnapshot, prefs state.UIPrefs) ([]searchItem, bool) {
	truncated := false
	qRaw := strings.TrimSpace(a.searchQuery)
	q := strings.ToLower(qRaw)
	curFolder := a.activeContextFolderID()

	_, hasPinnedHome := a.validHomeNote(snap, prefs)
	goHomeTitle := "Go to Workspace"
	if hasPinnedHome {
		goHomeTitle = "Go to Home"
	}

	createActions := []searchItem{
		{
			key: "act-new-note", section: "Create", title: "New Note", subtitle: "Create a blank note in the current location",
			icon: "file-plus", keys: []string{"⌘", "N"}, isCommand: true,
			run: func() { a.CreateNoteAndOpen(curFolder) },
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
		{
			key: "act-new-folder", section: "Create", title: "New Folder", subtitle: "Organize notes, canvases, and collections",
			icon: "folder-plus", isCommand: true,
			run: func() { a.OpenCreateFolderDialog(curFolder) },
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
			icon: "settings", keys: []string{"⌘", ","},
			run: func() { a.OpenSettings() },
		},
	}

	utilityActions := []searchItem{
		{
			key: "act-dark", section: "Actions", title: "Toggle Dark / Light Mode",
			icon: "moon", keys: []string{"⌃", "⌘", "D"}, isCommand: true,
			run: func() { a.ToggleDarkMode() },
		},
		{
			key: "act-sidebar", section: "Actions", title: "Toggle Sidebar",
			icon: "sidebar", keys: []string{"⌘", "\\"}, isCommand: true,
			run: func() { a.ToggleSidebar() },
		},
		{
			key: "act-focus", section: "Actions", title: "Toggle Focus Mode",
			icon: "maximize", keys: []string{"⌘", "."}, isCommand: true,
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
			icon: "keyboard", keys: []string{"⌘", "/"}, isCommand: true,
			run: func() { a.OpenShortcuts() },
		},
	}

	var items []searchItem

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
		return items, false
	}

	folderPaths := buildSearchFolderPathMap(snap)
	colCounts := buildSearchColRowCounts(snap)

	// 1. Notes (FTS via noteops.SearchDetailed + local unified docs fallback) & Whiteboards
	seenNote := make(map[string]bool)
	var headingCandidates []struct {
		id    string
		title string
	}

	if ops := a.st.NoteOps(); ops != nil {
		if res, err := ops.SearchDetailedWithVisibility(context.Background(), qRaw, 12, noteops.VisibilityExcludeHidden); err == nil && res != nil {
			if len(res.Results) >= 12 {
				truncated = true
			}
			for _, hit := range res.Results {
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
				items = append(items, searchItem{
					key:      "fts-note-" + nid,
					section:  "Documents",
					title:    title,
					subtitle: sub,
					icon:     "doc",
					run:      func() { a.OpenNote(nid) },
				})
				if len(headingCandidates) < 6 {
					headingCandidates = append(headingCandidates, struct {
						id    string
						title string
					}{id: nid, title: title})
				}
			}
		}
	}

	docItemsAdded := len(items)
	allDocs := state.BuildUnifiedDocs(snap)
	matchedDocs := state.FilterUnifiedDocs(allDocs, state.DocFilterOptions{Query: qRaw})
	state.SortUnifiedDocs(matchedDocs, state.SortModeUpdated, nil)
	for _, doc := range matchedDocs {
		d := doc
		if d.Kind == state.DocKindNote && seenNote[d.ID] {
			continue
		}
		if docItemsAdded >= maxSearchDocItems {
			truncated = true
			break
		}
		if d.Kind == state.DocKindNote {
			seenNote[d.ID] = true
			docItemsAdded++
			items = append(items, searchItem{
				key:      "doc-note-" + d.ID,
				section:  "Documents",
				title:    d.DisplayTitle(),
				subtitle: d.FolderPath,
				icon:     "doc",
				run:      func() { a.OpenNote(d.ID) },
			})
			if len(headingCandidates) < 6 {
				headingCandidates = append(headingCandidates, struct {
					id    string
					title string
				}{id: d.ID, title: d.DisplayTitle()})
			}
			continue
		}
		docItemsAdded++
		sub := formatElementCount(d.ElementCount)
		if d.FolderPath != "" {
			sub = d.FolderPath + " · " + sub
		}
		items = append(items, searchItem{
			key:      "doc-wb-" + d.ID,
			section:  "Documents",
			title:    d.DisplayTitle(),
			subtitle: sub,
			icon:     "board",
			run:      func() { a.OpenWhiteboard(d.ID) },
		})
	}

	// 2. Collections (excluding soft-deleted and unnamed DefaultDatabaseID, matching Sidebar)
	colNameByID := make(map[string]string, len(snap.Databases))
	colItemsAdded := 0
	for _, db := range snap.Databases {
		if !isVisibleCollection(db) {
			continue
		}
		title := collectionDisplayTitle(db)
		colNameByID[db.ID] = title
		if colItemsAdded >= maxSearchColItems && truncated {
			continue
		}
		fp := ""
		if db.FolderID != nil {
			fp = folderPaths[strings.TrimSpace(*db.FolderID)]
		}
		hay := strings.ToLower(title + " " + fp + " " + db.Description)
		if strings.Contains(hay, q) {
			if colItemsAdded >= maxSearchColItems {
				truncated = true
				continue
			}
			dbID := db.ID
			colItemsAdded++
			items = append(items, searchItem{
				key:      "col-" + dbID,
				section:  "Collections",
				title:    title,
				subtitle: collectionSearchSubtitleFast(folderPaths, colCounts, db),
				icon:     "layers",
				run:      func() { a.OpenCollection(dbID) },
			})
		}
	}

	// 2b. Templates (create from / edit existing Note Templates or Collection Templates directly via ⌘K)
	for _, act := range templateActions {
		hay := strings.ToLower(act.title + " " + act.subtitle)
		if strings.Contains(hay, q) {
			items = append(items, act)
		}
	}
	for _, tpl := range snap.NoteTemplates {
		t := tpl
		name := strings.TrimSpace(t.Name)
		if name == "" {
			name = "Untitled"
		}
		hay := strings.ToLower("template edit " + name + " " + t.TitlePattern)
		if strings.Contains(hay, q) {
			items = append(items, searchItem{
				key:      "edit-ntpl-" + t.ID,
				section:  "Templates",
				title:    "Edit template: " + name,
				subtitle: "Note template",
				icon:     "template",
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
		hay := strings.ToLower("template edit " + name + " " + colName + " " + t.TitlePattern)
		if strings.Contains(hay, q) {
			items = append(items, searchItem{
				key:      "edit-ctpl-" + t.ID,
				section:  "Templates",
				title:    "Edit template: " + name,
				subtitle: colName + " template",
				icon:     "template",
				run: func() {
					a.OpenCollection(dbID)
					a.openCollectionTemplateEditor(dbID, t.ID, false)
				},
			})
		}
	}

	// 3. Folders
	wsIdx := a.workspaceIdx(snap)
	folderItemsAdded := 0
	for _, f := range snap.Folders {
		if f.DeletedAt != nil {
			continue
		}
		hay := strings.ToLower(f.Name + " " + f.Path)
		if strings.Contains(hay, q) {
			if folderItemsAdded >= maxSearchFolderItems {
				truncated = true
				break
			}
			fid := f.ID
			sub := f.Path
			if sub == "" || sub == f.Name {
				sub = folderDisplayCountLabel(wsIdx, fid)
			}
			folderItemsAdded++
			items = append(items, searchItem{
				key:      "folder-" + fid,
				section:  "Folders",
				title:    f.Name,
				subtitle: sub,
				icon:     "folder",
				run:      func() { a.OpenFolder(fid) },
			})
		}
	}

	// 3b. Tags (matches "#tag" or plain tag name query; hides unused 0-count tags)
	tagQuery := strings.TrimLeft(q, "#")
	tagItemsAdded := 0
	for _, ti := range snap.Tags {
		name := strings.TrimSpace(ti.Label)
		if name == "" || ti.Count <= 0 {
			continue
		}
		if strings.HasPrefix(q, "#") && tagQuery == "" || (tagQuery != "" && strings.Contains(strings.ToLower(name), tagQuery)) {
			if tagItemsAdded >= maxSearchTagItems {
				truncated = true
				break
			}
			tagName := name
			_, _, tagDot := design.TagColors(tagName, ti.Color)
			tagItemsAdded++
			items = append(items, searchItem{
				key:       "tag-" + tagName,
				section:   "Tags",
				title:     tagName,
				subtitle:  formatItemCount(ti.Count),
				icon:      "hash",
				iconColor: tagDot,
				run:       func() { a.OpenTag(tagName) },
			})
		}
	}

	// 3. Headings (active note first, plus candidate hits; cached per (ops, snap.Version, noteID))
	if ops := a.st.NoteOps(); ops != nil {
		checkedHeadings := make(map[string]bool)
		headingItemsAdded := 0
		checkNoteHeadings := func(noteID, noteTitle string) {
			if noteID == "" || checkedHeadings[noteID] || (headingItemsAdded >= maxSearchHeadingItems && truncated) {
				return
			}
			checkedHeadings[noteID] = true
			hs, ok := cachedSearchNoteHeadings(ops, snap.Version, noteID)
			if !ok {
				return
			}
			for hi, h := range hs {
				ht := strings.TrimSpace(h.Text)
				if ht == "" || !strings.Contains(strings.ToLower(ht), q) {
					continue
				}
				if headingItemsAdded >= maxSearchHeadingItems {
					truncated = true
					return
				}
				nid := noteID
				headingText := ht
				headingItemsAdded++
				headingIcon := "heading-1"
				if h.Level >= 1 && h.Level <= 6 {
					headingIcon = fmt.Sprintf("heading-%d", h.Level)
				}
				items = append(items, searchItem{
					key:      fmt.Sprintf("heading-%s-%d", nid, hi),
					section:  "Headings",
					title:    headingText,
					subtitle: noteTitle,
					icon:     headingIcon,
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
			if len(checkedHeadings) >= 8 {
				break
			}
			checkNoteHeadings(n.ID, noteDisplayTitle(n.Title, n.Excerpt))
		}
	}

	// 4. Grouped Commands (Create / Navigate / Actions; Templates already matched in section 2b)
	for _, group := range [][]searchItem{createActions, navActions, utilityActions} {
		for _, act := range group {
			hay := strings.ToLower(act.title + " " + act.subtitle)
			if strings.Contains(hay, q) {
				items = append(items, act)
			}
		}
	}

	return items, truncated
}

func (a *App) cachedSearchItems(snap state.WorkspaceSnapshot, prefs state.UIPrefs) ([]searchItem, bool) {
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
		return a.searchCacheItems, a.searchCacheTruncated
	}
	items, truncated := a.buildSearchItemsWithMeta(snap, prefs)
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
	return items, truncated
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

	items, truncated := a.cachedSearchItems(snap, prefs)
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
		curItems, _ := a.cachedSearchItems(snap, prefs)
		if len(curItems) == 0 {
			if q := strings.TrimSpace(a.searchQuery); q != "" {
				createNoteFromQuery(q)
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
					// Top search input
					prevQ := a.searchQuery
					wantFocus := a.searchFocus
					a.searchFocus = false
					design.TextField(c, "search-input", &a.searchQuery, "Search notes, #tags, or commands…",
						design.WithLeadingIcon("search"),
						design.WithClearable(true),
						design.WithClearTooltip("Clear search"),
						design.WithFieldHandle(&a.searchInputHandle),
						design.WithAutoFocus(wantFocus),
						design.WithSelectAll(true),
						design.WithOnSubmit(func(string) { runSelected() }),
					)
					if a.searchQuery != prevQ {
						a.searchLastQuery = a.searchQuery
						a.searchIndex = 0
						a.searchScrollToSelected = true
					}

					design.Separator(c)

					// Scrollable results area (fixed height so typing never jumps the dialog vertically)
					sc := ui.Scroll(c).Key("search-results-scroll").FillWidth().Height(340).TrackScroll(&a.searchScroll)
					design.ApplyScrollbar(sc, 0)
					sc.Children(func() {
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							topAnchor := ui.Box(c).Key("search-results-top").Height(0)
							if len(items) == 0 {
								a.searchScrollToSelected = false
								ui.Column(c).FillWidth().Padding(28, 12).Center().Gap(10).Children(func() {
									design.MutedLabel(c, "No matching results")
									if q := strings.TrimSpace(a.searchQuery); q != "" {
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

							// Virtualize long result lists while always keeping the selected index mounted for ScrollIntoView.
							const (
								estSearchRowH     float32 = 34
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
									rowH := estSearchRowH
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
										tailY += estSearchRowH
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
									row.Background(design.ColorAccent())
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
									row.Background(design.ColorAccentHover())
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
											ui.Text(c, item.subtitle).
												SingleLine().
												Font(theme.UIFamily()).
												FontSize(design.TextXS).
												TextColor(design.ColorMutedForeground())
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

					// Keyboard hints footer
					enterHint := "Open"
					if len(items) == 0 && strings.TrimSpace(a.searchQuery) != "" {
						enterHint = "New Note"
					} else if a.searchIndex >= 0 && a.searchIndex < len(items) && items[a.searchIndex].isCommand {
						enterHint = "Run"
					}
					ui.Row(c).FillWidth().Gap(16).AlignItems(ui.Center).Children(func() {
						ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
							design.Kbd(c, "↑")
							design.Kbd(c, "↓")
							ui.Text(c, "Navigate").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
						})
						ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
							design.Kbd(c, "↵")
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
