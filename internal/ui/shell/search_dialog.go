package shell

import (
	"container/list"
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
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
	searchHeadingCacheCap = 128
	searchAsyncDebounce   = 75 * time.Millisecond
)

type searchHeadingLRUKey struct {
	noteID    string
	updatedAt int64
}

type searchHeadingLRUEntry struct {
	key      searchHeadingLRUKey
	headings []tiptap.HeadingItem
}

// searchHeadingLRU is a per-App bounded LRU cache (strict leaf lock) keyed by (noteID, updatedAt)
// so closed *noteops.Service instances are never pinned in a package-global map.
type searchHeadingLRU struct {
	mu      sync.Mutex
	cap     int
	order   *list.List
	entries map[searchHeadingLRUKey]*list.Element
}

func (c *searchHeadingLRU) limit() int {
	if c.cap > 0 {
		return c.cap
	}
	return searchHeadingCacheCap
}

func normalizeHeadingItems(in []tiptap.HeadingItem) []tiptap.HeadingItem {
	if len(in) == 0 {
		return nil
	}
	out := make([]tiptap.HeadingItem, len(in))
	for i, h := range in {
		h.Text = strings.TrimSpace(h.Text)
		out[i] = h
	}
	return out
}

func (c *searchHeadingLRU) get(noteID string, updatedAt int64) ([]tiptap.HeadingItem, bool) {
	if noteID == "" {
		return nil, false
	}
	key := searchHeadingLRUKey{noteID: noteID, updatedAt: updatedAt}
	c.mu.Lock()
	defer c.mu.Unlock()
	el := c.entries[key]
	if el == nil {
		return nil, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*searchHeadingLRUEntry).headings, true
}

func (c *searchHeadingLRU) put(noteID string, updatedAt int64, headings []tiptap.HeadingItem) {
	if noteID == "" {
		return
	}
	key := searchHeadingLRUKey{noteID: noteID, updatedAt: updatedAt}
	norm := normalizeHeadingItems(headings)
	lim := c.limit()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[searchHeadingLRUKey]*list.Element, lim)
	}
	if c.order == nil {
		c.order = list.New()
	}
	if el := c.entries[key]; el != nil {
		el.Value.(*searchHeadingLRUEntry).headings = norm
		c.order.MoveToFront(el)
		return
	}
	c.entries[key] = c.order.PushFront(&searchHeadingLRUEntry{
		key:      key,
		headings: norm,
	})
	for c.order.Len() > lim {
		back := c.order.Back()
		if back == nil {
			break
		}
		c.order.Remove(back)
		delete(c.entries, back.Value.(*searchHeadingLRUEntry).key)
	}
}

func (c *searchHeadingLRU) invalidateNote(noteID string) {
	if noteID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, el := range c.entries {
		if k.noteID == noteID {
			c.order.Remove(el)
			delete(c.entries, k)
		}
	}
}

func (c *searchHeadingLRU) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.order != nil {
		c.order.Init()
	}
	clear(c.entries)
}

func (c *searchHeadingLRU) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

func (a *App) cachedSearchNoteHeadings(ctx context.Context, ops *noteops.Service, noteID string, updatedAt int64) ([]tiptap.HeadingItem, bool) {
	if updatedAt > 0 {
		if hs, ok := a.searchHeadingLRU.get(noteID, updatedAt); ok {
			return hs, true
		}
	}
	if ctx.Err() != nil {
		return nil, false
	}
	hs, err := ops.GetNoteHeadings(ctx, noteID)
	if err != nil {
		return nil, false
	}
	norm := normalizeHeadingItems(hs)
	if updatedAt > 0 {
		a.searchHeadingLRU.put(noteID, updatedAt, norm)
	}
	return norm, true
}

type searchHeadingCandidate struct {
	id        string
	title     string
	updatedAt int64
}

type searchHeadingMatch struct {
	noteID    string
	noteTitle string
	index     int
	level     int
	text      string
	score     int
}

type searchAsyncKey struct {
	query       string
	snapVer     uint64
	notesVer    uint64
	activeID    string
	routeHidden bool
}

type searchAsyncPayload struct {
	key               searchAsyncKey
	gen               uint64
	ftsResults        []noteops.SearchHit
	ftsErr            bool
	ftsTruncated      bool
	headings          []searchHeadingMatch
	headingsTruncated bool
}

// topKSelector retains at most limit items ordered by better(a, b) == true using a binary heap
// with the worst retained element at index 0, giving O(N log K) selection with deterministic tie-breaks.
type topKSelector[T any] struct {
	limit    int
	better   func(a, b T) bool
	items    []T
	overflow bool
}

func newTopKSelector[T any](limit int, better func(a, b T) bool) topKSelector[T] {
	var items []T
	if limit > 0 {
		items = make([]T, 0, min(limit, 40))
	}
	return topKSelector[T]{
		limit:  limit,
		better: better,
		items:  items,
	}
}

func (s *topKSelector[T]) worse(i, j int) bool {
	return s.better(s.items[j], s.items[i])
}

func (s *topKSelector[T]) siftUp(i int) {
	for i > 0 {
		p := (i - 1) / 2
		if !s.worse(i, p) {
			break
		}
		s.items[i], s.items[p] = s.items[p], s.items[i]
		i = p
	}
}

func (s *topKSelector[T]) siftDown(i int) {
	n := len(s.items)
	for {
		l := 2*i + 1
		if l >= n {
			break
		}
		w := l
		if r := l + 1; r < n && s.worse(r, l) {
			w = r
		}
		if !s.worse(w, i) {
			break
		}
		s.items[i], s.items[w] = s.items[w], s.items[i]
		i = w
	}
}

func (s *topKSelector[T]) push(v T) {
	if s.limit <= 0 {
		s.overflow = true
		return
	}
	if len(s.items) < s.limit {
		s.items = append(s.items, v)
		s.siftUp(len(s.items) - 1)
		return
	}
	s.overflow = true
	if s.better(v, s.items[0]) {
		s.items[0] = v
		s.siftDown(0)
	}
}

func (s *topKSelector[T]) sorted() []T {
	if len(s.items) > 1 {
		sort.Slice(s.items, func(i, j int) bool {
			return s.better(s.items[i], s.items[j])
		})
	}
	return s.items
}

type scoredSearchDoc struct {
	isWB         bool
	id           string
	title        string
	folderPath   string
	elementCount int
	updatedAt    int64
	score        int
	order        int
}

func scoredSearchDocBetter(a, b scoredSearchDoc) bool {
	if a.score != b.score {
		return a.score > b.score
	}
	if a.updatedAt != b.updatedAt {
		return a.updatedAt > b.updatedAt
	}
	return a.order < b.order
}

type orderedSearchItem struct {
	item  searchItem
	order int
}

func orderedSearchItemBetter(a, b orderedSearchItem) bool {
	if a.item.score != b.item.score {
		return a.item.score > b.item.score
	}
	return a.order < b.order
}

func unwrapOrderedSearchItems(in []orderedSearchItem) []searchItem {
	if len(in) == 0 {
		return nil
	}
	out := make([]searchItem, len(in))
	for i, oi := range in {
		out[i] = oi.item
	}
	return out
}

func searchFolderPathFromIdx(wsIdx *workspaceIndex, folderID *string) string {
	if wsIdx == nil || folderID == nil {
		return ""
	}
	fid := strings.TrimSpace(*folderID)
	if fid == "" {
		return ""
	}
	f, ok := wsIdx.folderByID[fid]
	if !ok || f.DeletedAt != nil {
		return ""
	}
	if p := strings.TrimSpace(f.Path); p != "" {
		return p
	}
	return strings.TrimSpace(f.Name)
}

func noteSummaryFolderPath(n noteops.NoteSummary, wsIdx *workspaceIndex) string {
	if fp := strings.TrimSpace(n.FolderPath); fp != "" {
		return fp
	}
	return searchFolderPathFromIdx(wsIdx, n.FolderID)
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

func collectionSearchSubtitleIdx(wsIdx *workspaceIndex, colCounts map[string]int, db model.Database) string {
	meta := formatRecordCount(colCounts[db.ID])
	if fp := searchFolderPathFromIdx(wsIdx, db.FolderID); fp != "" {
		return fp + " · " + meta
	}
	return meta
}

func noteSearchExtra(fp, excerpt string, tags []string) string {
	switch len(tags) {
	case 0:
		if excerpt == "" {
			return fp
		}
		if fp == "" {
			return excerpt
		}
		return fp + " " + excerpt
	case 1:
		return fp + " " + excerpt + " " + tags[0]
	default:
		return fp + " " + excerpt + " " + strings.Join(tags, " ")
	}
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
	runSplit  func()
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
	items, truncated, queryErr, _ := a.buildSearchItemsCore(snap, prefs, nil, true)
	return items, truncated, queryErr
}

func (a *App) headingMatchesToItems(matches []searchHeadingMatch) []searchItem {
	if len(matches) == 0 {
		return nil
	}
	out := make([]searchItem, 0, len(matches))
	for _, m := range matches {
		nid := m.noteID
		headingText := m.text
		headingIcon := "heading-1"
		if m.level >= 1 && m.level <= 6 {
			headingIcon = fmt.Sprintf("heading-%d", m.level)
		}
		out = append(out, searchItem{
			key:      fmt.Sprintf("heading-%s-%d", nid, m.index),
			section:  "Headings",
			title:    headingText,
			subtitle: m.noteTitle,
			icon:     headingIcon,
			score:    m.score,
			run: func() {
				if a.activeNoteID == nid && a.route == RouteNote && a.noteEditor != nil {
					a.noteEditor.ScrollToHeading(headingText)
					return
				}
				a.noteScrollHeading = headingText
				a.OpenNote(nid)
			},
			runSplit: func() {
				a.OpenSplitNote(nid)
				a.setPendingSplitScroll(headingText, "")
				if a.split.noteEditor != nil && a.split.noteID == nid {
					a.split.noteEditor.ScrollToHeading(headingText)
				}
			},
		})
	}
	return sortSearchSectionByScore(out)
}

func (a *App) buildSearchItemsCore(
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	remote *searchAsyncPayload,
	allowSyncRemote bool,
) ([]searchItem, bool, string, []searchHeadingCandidate) {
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
			key: "act-graph", section: "Navigate", title: "Open Knowledge Graph",
			subtitle: "Visualize note wikilinks, backlinks, and canvases",
			icon:     "share",
			run:      func() { a.OpenGraphView("") },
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
			key: "act-split-open", section: "Actions", title: "Open Split View",
			subtitle: "Edit a second note, collection, or canvas side-by-side",
			icon:     "columns-2", keys: design.FormatShortcutTokens("⌘⌥\\"), isCommand: true,
			run: func() {
				if !a.IsSplitOpen() {
					a.ToggleSplitView()
				}
			},
		},
		{
			key: "act-split-swap", section: "Actions", title: "Swap Split Panes",
			subtitle: "Swap left and right workspace panes",
			icon:     "arrow-left", isCommand: true,
			run:      func() { a.SwapSplitPanes() },
		},
		{
			key: "act-split-close", section: "Actions", title: "Close Split View",
			subtitle: "Close the secondary right-hand pane",
			icon:     "x", isCommand: true,
			run:      func() { a.CloseSplitView() },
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
			key: "act-switch-vault", section: "Actions", title: "Switch Vault…", subtitle: "Open another Mote vault folder or recent workspace",
			icon: "folder-open", isCommand: true,
			run: func() { a.OpenVaultSwitcher() },
		},
		{
			key: "act-copy-deeplink", section: "Actions", title: "Copy Deep Link", subtitle: "Copy canonical mote:// URL for the current view",
			icon: "link", isCommand: true,
			run: func() { a.CopyCurrentDeepLink(nil) },
		},
		{
			key: "act-shortcuts", section: "Actions", title: "Keyboard Shortcuts",
			icon: "keyboard", keys: design.FormatShortcutTokens("⌘/"), isCommand: true,
			run: func() { a.OpenShortcuts() },
		},
	}

	if exportNoteID := a.activeExportableNoteID(snap, prefs); exportNoteID != "" {
		targetNoteID := exportNoteID
		isHome := strings.TrimSpace(prefs.HomeNoteID) == targetNoteID
		homeTitle := "Set as Home page"
		homeSub := "Pin current note as your custom Home starting page"
		if isHome {
			homeTitle = "Remove from Home"
			homeSub = "Restore the default Workspace gallery on Home"
		}
		utilityActions = append(utilityActions,
			searchItem{
				key: "act-note-save-tpl", section: "Actions", title: "Save as template",
				subtitle: "Save current note structure as a reusable template",
				icon:     "template", isCommand: true,
				run: func() { a.SaveNoteAsTemplate(targetNoteID) },
			},
			searchItem{
				key: "act-note-home-toggle", section: "Actions", title: homeTitle,
				subtitle: homeSub,
				icon:     "home", isCommand: true,
				run: func() {
					if isHome {
						a.SetHomeNote("")
					} else {
						a.SetHomeNote(targetNoteID)
					}
				},
			},
			searchItem{
				key: "act-export-note-html", section: "Actions", title: "Export Note as HTML…",
				subtitle: "Save standalone HTML with embedded images and styles",
				icon:     "file-code", isCommand: true,
				run: func() { a.ExportNoteHTML(targetNoteID) },
			},
			searchItem{
				key: "act-export-note-pdf", section: "Actions", title: "Export Note as PDF…",
				subtitle: "Save pure-Go formatted PDF document",
				icon:     "file-text", isCommand: true,
				run: func() { a.ExportNotePDF(targetNoteID) },
			},
		)
	}

	if wbHandle, wbID, wbTitle := a.activeExportableWhiteboard(snap); wbID != "" {
		targetHandle := wbHandle
		targetWBID := wbID
		targetWBTitle := wbTitle
		utilityActions = append(utilityActions,
			searchItem{
				key: "act-wb-copy-mermaid", section: "Actions", title: "Copy Mermaid",
				subtitle: "Convert current canvas scene to Mermaid flowchart on clipboard",
				icon:     "code", isCommand: true,
				run: func() { a.CopyWhiteboardMermaid(nil, targetHandle, targetWBID) },
			},
			searchItem{
				key: "act-wb-export-mermaid", section: "Actions", title: "Export Mermaid…",
				subtitle: "Save current canvas scene as a Mermaid (.mmd) file",
				icon:     "file-code", isCommand: true,
				run: func() { a.ExportWhiteboardMermaid(targetHandle, targetWBID, targetWBTitle) },
			},
		)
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
		return items, false, "", nil
	}

	if q == "" {
		// Empty state: Recently viewed docs (notes, whiteboards, & collections) + quick actions.
		if len(prefs.RecentNoteIDs) > 0 {
			var (
				wsIdx     *workspaceIndex
				colCounts map[string]int
			)
			ensureIdx := func() *workspaceIndex {
				if wsIdx == nil {
					wsIdx = a.workspaceIdx(snap)
				}
				return wsIdx
			}
			ensureColCounts := func() map[string]int {
				if colCounts == nil {
					idx := ensureIdx()
					if idx != nil && idx.colRowCounts != nil {
						colCounts = idx.colRowCounts
					} else {
						colCounts = buildSearchColRowCounts(snap)
					}
				}
				return colCounts
			}
			seenRecent := make(map[string]bool, len(prefs.RecentNoteIDs))
			appendRecentCol := func(db model.Database) {
				rk := "col:" + db.ID
				if seenRecent[rk] {
					return
				}
				seenRecent[rk] = true
				dbID := db.ID
				idx := ensureIdx()
				items = append(items, searchItem{
					key:      "recent-col-" + dbID,
					section:  "Recent",
					title:    collectionDisplayTitle(db),
					subtitle: collectionSearchSubtitleIdx(idx, ensureColCounts(), db),
					icon:     "layers",
					run:      func() { a.OpenCollection(dbID) },
					runSplit: func() { a.OpenSplitCollection(dbID) },
				})
			}
			appendRecentNote := func(n noteops.NoteSummary) {
				rk := string(state.DocKindNote) + ":" + n.ID
				if seenRecent[rk] {
					return
				}
				seenRecent[rk] = true
				sub := strings.TrimSpace(n.FolderPath)
				if sub == "" && n.FolderID != nil && strings.TrimSpace(*n.FolderID) != "" {
					sub = searchFolderPathFromIdx(ensureIdx(), n.FolderID)
				}
				if sub == "" {
					sub = formatRelativeTime(n.UpdatedAt)
				}
				nid := n.ID
				items = append(items, searchItem{
					key:      "recent-" + string(state.DocKindNote) + "-" + nid,
					section:  "Recent",
					title:    noteDisplayTitle(n.Title, n.Excerpt),
					subtitle: sub,
					icon:     docKindIconName(state.DocKindNote),
					run:      func() { a.OpenNote(nid) },
					runSplit: func() { a.OpenSplitNote(nid) },
				})
			}
			appendRecentWB := func(wb model.WhiteboardSummary) {
				rk := string(state.DocKindWhiteboard) + ":" + wb.ID
				if seenRecent[rk] {
					return
				}
				seenRecent[rk] = true
				sub := ""
				if wb.FolderID != nil && strings.TrimSpace(*wb.FolderID) != "" {
					sub = searchFolderPathFromIdx(ensureIdx(), wb.FolderID)
				}
				meta := formatElementCount(wb.ElementCount)
				if sub != "" {
					sub += " · " + meta
				} else {
					sub = meta
				}
				wbID := wb.ID
				items = append(items, searchItem{
					key:      "recent-" + string(state.DocKindWhiteboard) + "-" + wbID,
					section:  "Recent",
					title:    whiteboardDisplayTitle(wb.Title),
					subtitle: sub,
					icon:     docKindIconName(state.DocKindWhiteboard),
					run:      func() { a.OpenWhiteboard(wbID) },
					runSplit: func() { a.OpenSplitWhiteboard(wbID) },
				})
			}

			useDirectLookup := a.st != nil && !snap.IncludesHidden && snap.Version > 0 && a.st.Snapshot().Version == snap.Version
			if useDirectLookup {
				for _, rawID := range prefs.RecentNoteIDs {
					id := strings.TrimSpace(rawID)
					if id == "" {
						continue
					}
					if colID, ok := strings.CutPrefix(id, "col:"); ok {
						if db, found := a.st.FindDatabase(colID); found && isVisibleCollection(db) {
							appendRecentCol(db)
						}
						continue
					}
					if colID, ok := strings.CutPrefix(id, "db:"); ok {
						if db, found := a.st.FindDatabase(colID); found && isVisibleCollection(db) {
							appendRecentCol(db)
						}
						continue
					}
					if wbID, ok := strings.CutPrefix(id, "wb:"); ok {
						if wb, found := a.st.FindWhiteboard(wbID); found && wb.DeletedAt == nil && !wb.IsEmbedded {
							appendRecentWB(wb)
						}
						continue
					}
					if noteID, ok := strings.CutPrefix(id, "note:"); ok {
						if n, found := a.st.FindNote(noteID); found && n.DeletedAt == nil {
							appendRecentNote(n)
						}
						continue
					}
					if n, found := a.st.FindNote(id); found && n.DeletedAt == nil {
						appendRecentNote(n)
						continue
					}
					if wb, found := a.st.FindWhiteboard(id); found && wb.DeletedAt == nil && !wb.IsEmbedded {
						appendRecentWB(wb)
						continue
					}
					if db, found := a.st.FindDatabase(id); found && isVisibleCollection(db) {
						appendRecentCol(db)
					}
				}
			} else {
				colByID := make(map[string]model.Database, len(snap.Databases))
				for _, db := range snap.Databases {
					if isVisibleCollection(db) {
						colByID[db.ID] = db
					}
				}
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
				for _, rawID := range prefs.RecentNoteIDs {
					id := strings.TrimSpace(rawID)
					if id == "" {
						continue
					}
					if colID, ok := strings.CutPrefix(id, "col:"); ok {
						if db, found := colByID[colID]; found {
							appendRecentCol(db)
						}
						continue
					}
					if colID, ok := strings.CutPrefix(id, "db:"); ok {
						if db, found := colByID[colID]; found {
							appendRecentCol(db)
						}
						continue
					}
					lookupID := strings.TrimPrefix(strings.TrimPrefix(id, "wb:"), "note:")
					if d, ok := resolvedRecent[lookupID]; ok {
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
						doc := d
						items = append(items, searchItem{
							key:      "recent-" + string(doc.Kind) + "-" + doc.ID,
							section:  "Recent",
							title:    doc.DisplayTitle(),
							subtitle: sub,
							icon:     docKindIconName(doc.Kind),
							run: func() {
								if doc.Kind == state.DocKindWhiteboard {
									a.OpenWhiteboard(doc.ID)
								} else {
									a.OpenNote(doc.ID)
								}
							},
							runSplit: func() {
								if doc.Kind == state.DocKindWhiteboard {
									a.OpenSplitWhiteboard(doc.ID)
								} else {
									a.OpenSplitNote(doc.ID)
								}
							},
						})
						continue
					}
					if db, ok := colByID[id]; ok {
						appendRecentCol(db)
					}
				}
			}
		}
		items = append(items, createActions...)
		items = append(items, templateActions...)
		items = append(items, navActions...)
		items = append(items, utilityActions...)
		return items, false, "", nil
	}

	wsIdx := a.workspaceIdx(snap)
	colCounts := wsIdx.colRowCounts
	if colCounts == nil {
		colCounts = buildSearchColRowCounts(snap)
	}

	// 1. Notes (FTS via noteops.SearchDetailed + local active notes including Collection records) & Whiteboards
	seenNote := make(map[string]bool)
	var docItems []searchItem
	var headingCandidates []searchHeadingCandidate
	noteUpdatedAt := func(noteID string) int64 {
		if a.st != nil {
			if n, ok := a.st.FindNote(noteID); ok {
				return n.UpdatedAt
			}
		}
		return 0
	}
	appendFTSHits := func(results []noteops.SearchHit, wasTruncated, hadErr bool) {
		if hadErr {
			queryErr = "Full-text search unavailable — showing local matches"
			return
		}
		if wasTruncated || len(results) >= maxSearchDocItems {
			truncated = true
		}
		for rank, hit := range results {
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
				runSplit: func() { a.OpenSplitNote(nid) },
			})
			if len(headingCandidates) < 16 {
				headingCandidates = append(headingCandidates, searchHeadingCandidate{
					id:        nid,
					title:     title,
					updatedAt: noteUpdatedAt(nid),
				})
			}
		}
	}

	if remote != nil {
		appendFTSHits(remote.ftsResults, remote.ftsTruncated, remote.ftsErr)
	} else if allowSyncRemote {
		if ops := a.st.NoteOps(); ops != nil {
			res, err := ops.SearchDetailedWithVisibility(context.Background(), qRaw, maxSearchDocItems, noteops.VisibilityExcludeHidden)
			if err != nil {
				appendFTSHits(nil, false, true)
			} else if res != nil {
				appendFTSHits(res.Results, len(res.Results) >= maxSearchDocItems, false)
			}
		}
	}

	// Scan active notes (including Collection records) directly from snap.Notes and standalone
	// whiteboards from cached wsIdx.unifiedDocs using top-K heap selection (no double workspace copy or full sort).
	if len(docItems) < maxSearchDocItems {
		docTop := newTopKSelector(maxSearchDocItems-len(docItems), scoredSearchDocBetter)
		order := 0
		for _, n := range snap.Notes {
			if n.DeletedAt != nil || seenNote[n.ID] {
				continue
			}
			title := noteDisplayTitle(n.Title, n.Excerpt)
			fp := noteSummaryFolderPath(n, wsIdx)
			extra := noteSearchExtra(fp, n.Excerpt, n.Tags)
			if score, ok := matchSearchScore(title, extra, q, tokens); ok {
				docTop.push(scoredSearchDoc{
					id:         n.ID,
					title:      title,
					folderPath: fp,
					updatedAt:  n.UpdatedAt,
					score:      score,
					order:      order,
				})
				order++
			}
		}
		for _, d := range wsIdx.unifiedDocs {
			if d.Kind != state.DocKindWhiteboard {
				continue
			}
			title := d.DisplayTitle()
			extra := noteSearchExtra(d.FolderPath, d.Excerpt, d.Tags)
			if score, ok := matchSearchScore(title, extra, q, tokens); ok {
				docTop.push(scoredSearchDoc{
					isWB:         true,
					id:           d.ID,
					title:        title,
					folderPath:   d.FolderPath,
					elementCount: d.ElementCount,
					updatedAt:    d.UpdatedAt,
					score:        score,
					order:        order,
				})
				order++
			}
		}
		if docTop.overflow {
			truncated = true
		}
		for _, md := range docTop.sorted() {
			if !md.isWB {
				nid := md.id
				seenNote[nid] = true
				docItems = append(docItems, searchItem{
					key:      "doc-note-" + nid,
					section:  "Documents",
					title:    md.title,
					subtitle: md.folderPath,
					icon:     "doc",
					score:    md.score,
					run:      func() { a.OpenNote(nid) },
					runSplit: func() { a.OpenSplitNote(nid) },
				})
				if len(headingCandidates) < 16 {
					headingCandidates = append(headingCandidates, searchHeadingCandidate{
						id:        nid,
						title:     md.title,
						updatedAt: md.updatedAt,
					})
				}
				continue
			}
			wbID := md.id
			sub := formatElementCount(md.elementCount)
			if md.folderPath != "" {
				sub = md.folderPath + " · " + sub
			}
			docItems = append(docItems, searchItem{
				key:      "doc-wb-" + wbID,
				section:  "Documents",
				title:    md.title,
				subtitle: sub,
				icon:     "board",
				score:    md.score,
				run:      func() { a.OpenWhiteboard(wbID) },
				runSplit: func() { a.OpenSplitWhiteboard(wbID) },
			})
		}
	}
	items = append(items, sortSearchSectionByScore(docItems)...)

	// 2. Collections (excluding soft-deleted and unnamed DefaultDatabaseID, matching Sidebar)
	colNameByID := make(map[string]string, len(snap.Databases))
	colTop := newTopKSelector(maxSearchColItems, orderedSearchItemBetter)
	colOrder := 0
	for _, db := range snap.Databases {
		if !isVisibleCollection(db) {
			continue
		}
		title := collectionDisplayTitle(db)
		colNameByID[db.ID] = title
		fp := searchFolderPathFromIdx(wsIdx, db.FolderID)
		if score, ok := matchSearchScore(title, fp+" "+db.Description, q, tokens); ok {
			dbID := db.ID
			colTop.push(orderedSearchItem{
				item: searchItem{
					key:      "col-" + dbID,
					section:  "Collections",
					title:    title,
					subtitle: collectionSearchSubtitleIdx(wsIdx, colCounts, db),
					icon:     "layers",
					score:    score,
					run:      func() { a.OpenCollection(dbID) },
					runSplit: func() { a.OpenSplitCollection(dbID) },
				},
				order: colOrder,
			})
			colOrder++
		}
	}
	if colTop.overflow {
		truncated = true
	}
	items = append(items, unwrapOrderedSearchItems(colTop.sorted())...)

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
	folderTop := newTopKSelector(maxSearchFolderItems, orderedSearchItemBetter)
	folderOrder := 0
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
			folderTop.push(orderedSearchItem{
				item: searchItem{
					key:      "folder-" + fid,
					section:  "Folders",
					title:    f.Name,
					subtitle: sub,
					icon:     "folder",
					score:    score,
					run:      func() { a.OpenFolder(fid) },
				},
				order: folderOrder,
			})
			folderOrder++
		}
	}
	if folderTop.overflow {
		truncated = true
	}
	items = append(items, unwrapOrderedSearchItems(folderTop.sorted())...)

	// 3b. Tags (matches "#tag" or plain tag name query; hides unused 0-count tags)
	tagQuery := strings.TrimLeft(q, "#")
	tagTokens := strings.Fields(tagQuery)
	tagTop := newTopKSelector(maxSearchTagItems, orderedSearchItemBetter)
	tagOrder := 0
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
			tagTop.push(orderedSearchItem{
				item: searchItem{
					key:       "tag-" + tagName,
					section:   "Tags",
					title:     tagName,
					subtitle:  formatItemCount(ti.Count),
					icon:      "hash",
					iconColor: tagDot,
					score:     score,
					run:       func() { a.OpenTag(tagName) },
				},
				order: tagOrder,
			})
			tagOrder++
		}
	}
	if tagTop.overflow {
		truncated = true
	}
	items = append(items, unwrapOrderedSearchItems(tagTop.sorted())...)

	// 3c. Headings (active note first, plus candidate hits; cached in per-App bounded LRU keyed by (noteID, updatedAt))
	if remote != nil {
		if remote.headingsTruncated {
			truncated = true
		}
		items = append(items, a.headingMatchesToItems(remote.headings)...)
	} else if allowSyncRemote {
		if ops := a.st.NoteOps(); ops != nil {
			checkedHeadings := make(map[string]bool)
			var headingMatches []searchHeadingMatch
			checkNoteHeadings := func(noteID, noteTitle string, updatedAt int64) {
				if noteID == "" || checkedHeadings[noteID] || (len(headingMatches) >= maxSearchHeadingItems && truncated) {
					return
				}
				checkedHeadings[noteID] = true
				hs, ok := a.cachedSearchNoteHeadings(context.Background(), ops, noteID, updatedAt)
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
					if len(headingMatches) >= maxSearchHeadingItems {
						truncated = true
						return
					}
					headingMatches = append(headingMatches, searchHeadingMatch{
						noteID:    noteID,
						noteTitle: noteTitle,
						index:     hi,
						level:     h.Level,
						text:      ht,
						score:     score,
					})
				}
			}

			if a.route != RouteHidden {
				if curID, active := a.currentActiveNote(); curID != "" && active != nil && !active.EffectiveHidden {
					checkNoteHeadings(curID, noteDisplayTitle(active.Title, active.Excerpt), active.UpdatedAt)
				}
			}
			for _, cand := range headingCandidates {
				checkNoteHeadings(cand.id, cand.title, cand.updatedAt)
			}
			for _, n := range snap.Notes {
				if n.DeletedAt != nil || checkedHeadings[n.ID] {
					continue
				}
				if len(checkedHeadings) >= 32 {
					break
				}
				checkNoteHeadings(n.ID, noteDisplayTitle(n.Title, n.Excerpt), n.UpdatedAt)
			}
			items = append(items, a.headingMatchesToItems(headingMatches)...)
		}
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

	return items, truncated, queryErr, headingCandidates
}

func (a *App) cancelAsyncSearch(clearTyped bool) {
	if clearTyped {
		a.searchAsyncTyped = false
	}
	if !a.searchAsyncActive.Load() {
		return
	}
	a.searchAsyncMu.Lock()
	a.searchAsyncGen++
	if a.searchAsyncTimer != nil {
		a.searchAsyncTimer.Stop()
		a.searchAsyncTimer = nil
	}
	cancel := a.searchAsyncCancel
	a.searchAsyncCancel = nil
	a.searchAsyncHasPending = false
	a.searchAsyncPendingKey = searchAsyncKey{}
	a.searchAsyncRes = nil
	a.searchAsyncActive.Store(false)
	a.searchAsyncMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (a *App) closeAsyncSearch() {
	a.searchAsyncMu.Lock()
	a.searchAsyncClosed = true
	a.searchAsyncGen++
	if a.searchAsyncTimer != nil {
		a.searchAsyncTimer.Stop()
		a.searchAsyncTimer = nil
	}
	cancel := a.searchAsyncCancel
	a.searchAsyncCancel = nil
	a.searchAsyncHasPending = false
	a.searchAsyncPendingKey = searchAsyncKey{}
	a.searchAsyncRes = nil
	a.searchAsyncActive.Store(false)
	a.searchAsyncMu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.searchAsyncWG.Wait()
}

func (a *App) lookupAsyncSearch(key searchAsyncKey) (res *searchAsyncPayload, gen uint64, hasRes, pending bool) {
	if !a.searchAsyncActive.Load() {
		return nil, 0, false, false
	}
	a.searchAsyncMu.Lock()
	defer a.searchAsyncMu.Unlock()
	if a.searchAsyncRes != nil && a.searchAsyncRes.key == key {
		return a.searchAsyncRes, a.searchAsyncRes.gen, true, false
	}
	if a.searchAsyncHasPending && a.searchAsyncPendingKey == key {
		return nil, 0, false, true
	}
	return nil, 0, false, false
}

func (a *App) scheduleAsyncSearch(key searchAsyncKey, snap state.WorkspaceSnapshot, localCandidates []searchHeadingCandidate) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	var activeCand searchHeadingCandidate
	if !key.routeHidden {
		if curID, active := a.currentActiveNote(); curID != "" && active != nil && !active.EffectiveHidden {
			activeCand = searchHeadingCandidate{
				id:        curID,
				title:     noteDisplayTitle(active.Title, active.Excerpt),
				updatedAt: active.UpdatedAt,
			}
		}
	}
	localCopy := append([]searchHeadingCandidate(nil), localCandidates...)
	fallbackCands := make([]searchHeadingCandidate, 0, min(32, len(snap.Notes)))
	for _, n := range snap.Notes {
		if n.DeletedAt != nil {
			continue
		}
		fallbackCands = append(fallbackCands, searchHeadingCandidate{
			id:        n.ID,
			title:     noteDisplayTitle(n.Title, n.Excerpt),
			updatedAt: n.UpdatedAt,
		})
		if len(fallbackCands) >= 32 {
			break
		}
	}

	a.searchAsyncMu.Lock()
	if a.searchAsyncClosed {
		a.searchAsyncMu.Unlock()
		return
	}
	if a.searchAsyncTimer != nil {
		a.searchAsyncTimer.Stop()
		a.searchAsyncTimer = nil
	}
	prevCancel := a.searchAsyncCancel
	a.searchAsyncGen++
	gen := a.searchAsyncGen
	ctx, cancel := context.WithCancel(context.Background())
	a.searchAsyncCancel = cancel
	a.searchAsyncHasPending = true
	a.searchAsyncPendingKey = key
	a.searchAsyncActive.Store(true)
	a.searchAsyncTimer = time.AfterFunc(searchAsyncDebounce, func() {
		a.searchAsyncMu.Lock()
		if a.searchAsyncClosed || a.searchAsyncGen != gen || ctx.Err() != nil {
			a.searchAsyncMu.Unlock()
			return
		}
		a.searchAsyncTimer = nil
		a.searchAsyncWG.Add(1)
		a.searchAsyncMu.Unlock()
		defer a.searchAsyncWG.Done()

		a.runAsyncSearch(ctx, gen, key, ops, activeCand, localCopy, fallbackCands)
	})
	a.searchAsyncMu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}
}

func (a *App) runAsyncSearch(
	ctx context.Context,
	gen uint64,
	key searchAsyncKey,
	ops *noteops.Service,
	activeCand searchHeadingCandidate,
	localCands []searchHeadingCandidate,
	fallbackCands []searchHeadingCandidate,
) {
	payload := &searchAsyncPayload{
		key: key,
		gen: gen,
	}
	res, err := ops.SearchDetailedWithVisibility(ctx, key.query, maxSearchDocItems, noteops.VisibilityExcludeHidden)
	if ctx.Err() != nil {
		return
	}
	var ftsHeadingCands []searchHeadingCandidate
	if err != nil {
		payload.ftsErr = true
	} else if res != nil {
		payload.ftsResults = res.Results
		payload.ftsTruncated = len(res.Results) >= maxSearchDocItems
		limit := min(16, len(res.Results))
		ftsHeadingCands = make([]searchHeadingCandidate, 0, limit)
		for _, hit := range res.Results[:limit] {
			var updatedAt int64
			if a.st != nil {
				if n, ok := a.st.FindNote(hit.ID); ok {
					updatedAt = n.UpdatedAt
				}
			}
			ftsHeadingCands = append(ftsHeadingCands, searchHeadingCandidate{
				id:        hit.ID,
				title:     noteDisplayTitle(hit.Title, hit.Excerpt),
				updatedAt: updatedAt,
			})
		}
	}

	q := strings.ToLower(key.query)
	tokens := strings.Fields(q)
	checked := make(map[string]bool, 32)
	checkCand := func(cand searchHeadingCandidate) bool {
		if ctx.Err() != nil {
			return false
		}
		if cand.id == "" || checked[cand.id] {
			return true
		}
		if len(payload.headings) >= maxSearchHeadingItems && payload.headingsTruncated {
			return false
		}
		checked[cand.id] = true
		hs, ok := a.cachedSearchNoteHeadings(ctx, ops, cand.id, cand.updatedAt)
		if !ok {
			return ctx.Err() == nil
		}
		for hi, h := range hs {
			if h.Text == "" {
				continue
			}
			score, matched := matchSearchScore(h.Text, "", q, tokens)
			if !matched {
				continue
			}
			if len(payload.headings) >= maxSearchHeadingItems {
				payload.headingsTruncated = true
				return false
			}
			payload.headings = append(payload.headings, searchHeadingMatch{
				noteID:    cand.id,
				noteTitle: cand.title,
				index:     hi,
				level:     h.Level,
				text:      h.Text,
				score:     score,
			})
		}
		return true
	}

	if activeCand.id != "" && !checkCand(activeCand) {
		if ctx.Err() != nil {
			return
		}
	}
	for _, cand := range ftsHeadingCands {
		if !checkCand(cand) {
			break
		}
	}
	if ctx.Err() != nil {
		return
	}
	for _, cand := range localCands {
		if !checkCand(cand) {
			break
		}
	}
	if ctx.Err() != nil {
		return
	}
	for _, cand := range fallbackCands {
		if len(checked) >= 32 {
			break
		}
		if !checkCand(cand) {
			break
		}
	}
	if ctx.Err() != nil {
		return
	}

	commit := false
	a.searchAsyncMu.Lock()
	if !a.searchAsyncClosed && a.searchAsyncGen == gen && ctx.Err() == nil {
		a.searchAsyncHasPending = false
		a.searchAsyncPendingKey = searchAsyncKey{}
		a.searchAsyncCancel = nil
		a.searchAsyncRes = payload
		commit = true
	}
	a.searchAsyncMu.Unlock()
	if commit && a.st != nil {
		a.st.InvalidateScoped(state.InvalidateMain, "")
	}
}

func (a *App) closeCommandSearch() {
	a.searchOpen = false
	a.clearSearchCacheOnClose()
}

func (a *App) clearSearchCacheOnClose() {
	a.cancelAsyncSearch(true)
	if !a.searchCacheValid && a.searchCacheItems == nil && a.searchCacheRecentIDs == nil {
		return
	}
	a.searchCacheValid = false
	a.searchCacheQuery = ""
	a.searchCacheItems = nil
	a.searchCacheRecentIDs = nil
	a.searchCacheRecentKey = ""
	a.searchCacheHomeNoteID = ""
	a.searchCacheTruncated = false
	a.searchCacheErr = ""
	a.searchCacheAsyncGen = 0
}

func (a *App) cachedSearchItems(snap state.WorkspaceSnapshot, prefs state.UIPrefs) ([]searchItem, bool) {
	items, truncated, _ := a.cachedSearchItemsDetailed(snap, prefs)
	return items, truncated
}

func (a *App) cachedSearchItemsDetailed(snap state.WorkspaceSnapshot, prefs state.UIPrefs) ([]searchItem, bool, string) {
	items, truncated, queryErr, _ := a.cachedSearchItemsWithMode(snap, prefs, nil, 0, true)
	return items, truncated, queryErr
}

func (a *App) cachedSearchItemsForDialog(snap state.WorkspaceSnapshot, prefs state.UIPrefs) ([]searchItem, bool, string) {
	qRaw := strings.TrimSpace(a.searchQuery)
	if qRaw != "" && !strings.HasPrefix(qRaw, ">") && a.searchAsyncTyped {
		a.mu.Lock()
		activeID := a.activeNoteID
		a.mu.Unlock()
		key := searchAsyncKey{
			query:       qRaw,
			snapVer:     snap.Version,
			notesVer:    snap.NotesVer,
			activeID:    activeID,
			routeHidden: a.route == RouteHidden,
		}
		remote, remoteGen, hasRemote, isPending := a.lookupAsyncSearch(key)
		items, truncated, queryErr, localCands := a.cachedSearchItemsWithMode(snap, prefs, remote, remoteGen, false)
		if !hasRemote && !isPending {
			a.scheduleAsyncSearch(key, snap, localCands)
		}
		return items, truncated, queryErr
	}
	items, truncated, queryErr, _ := a.cachedSearchItemsWithMode(snap, prefs, nil, 0, true)
	return items, truncated, queryErr
}

func (a *App) cachedSearchItemsWithMode(
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	remote *searchAsyncPayload,
	asyncGen uint64,
	allowSyncRemote bool,
) ([]searchItem, bool, string, []searchHeadingCandidate) {
	var prefsVer uint64
	if a.st != nil {
		prefsVer = a.st.PrefsVersion()
	}
	homeID := strings.TrimSpace(prefs.HomeNoteID)
	a.mu.Lock()
	activeID := a.activeNoteID
	a.mu.Unlock()
	_, activeWBID, _ := a.activeExportableWhiteboard(snap)
	ctxKey := a.activeExportableNoteID(snap, prefs) + "|" + activeWBID
	if allowSyncRemote {
		asyncGen = ^uint64(0)
	}
	prefsMatch := (prefsVer == 0 || a.searchCachePrefsVer == prefsVer) &&
		a.searchCacheHomeNoteID == homeID &&
		a.searchCacheRecentKey == ctxKey &&
		slices.Equal(a.searchCacheRecentIDs, prefs.RecentNoteIDs)
	if a.searchCacheValid &&
		a.searchCacheQuery == a.searchQuery &&
		a.searchCacheSnapVer == snap.Version &&
		a.searchCacheNotesVer == snap.NotesVer &&
		a.searchCacheWBsVer == snap.WhiteboardsVer &&
		a.searchCacheIncHidden == snap.IncludesHidden &&
		a.searchCacheRoute == a.route &&
		a.searchCacheActiveID == activeID &&
		a.searchCacheTheme == string(prefs.ThemeMode) &&
		a.searchCacheSidebarCol == prefs.SidebarCollapsed &&
		a.searchCacheAsyncGen == asyncGen &&
		prefsMatch {
		return a.searchCacheItems, a.searchCacheTruncated, a.searchCacheErr, nil
	}
	items, truncated, queryErr, localCands := a.buildSearchItemsCore(snap, prefs, remote, allowSyncRemote)
	a.searchCacheValid = true
	a.searchCacheQuery = a.searchQuery
	a.searchCacheSnapVer = snap.Version
	a.searchCacheNotesVer = snap.NotesVer
	a.searchCacheWBsVer = snap.WhiteboardsVer
	a.searchCacheIncHidden = snap.IncludesHidden
	a.searchCachePrefsVer = prefsVer
	a.searchCacheRoute = a.route
	a.searchCacheActiveID = activeID
	a.searchCacheTheme = string(prefs.ThemeMode)
	a.searchCacheSidebarCol = prefs.SidebarCollapsed
	a.searchCacheHomeNoteID = homeID
	a.searchCacheRecentKey = ctxKey
	a.searchCacheRecentIDs = append(a.searchCacheRecentIDs[:0], prefs.RecentNoteIDs...)
	a.searchCacheAsyncGen = asyncGen
	a.searchCacheItems = items
	a.searchCacheTruncated = truncated
	a.searchCacheErr = queryErr
	return items, truncated, queryErr, localCands
}

func (a *App) activeExportableNoteID(snap state.WorkspaceSnapshot, prefs state.UIPrefs) string {
	if a == nil || a.st == nil {
		return ""
	}
	if cs := a.colState(); cs != nil && strings.TrimSpace(cs.peekNoteID) != "" {
		return strings.TrimSpace(cs.peekNoteID)
	}
	if a.IsSplitOpen() && a.split.focused && a.split.target.Kind == state.NavNote && strings.TrimSpace(a.split.target.ID) != "" {
		return strings.TrimSpace(a.split.target.ID)
	}
	if a.route == RouteHidden {
		if hidNote, ok := a.isHiddenOpenNote(); ok && hidNote != "" {
			return hidNote
		}
		return ""
	}
	if a.route == RouteNote {
		a.mu.Lock()
		id := strings.TrimSpace(a.activeNoteID)
		a.mu.Unlock()
		if id == "" {
			id = strings.TrimSpace(a.st.History().Current().ID)
		}
		if id != "" {
			return id
		}
	}
	if a.route == RouteHome && !a.homeState().showAllBrowse {
		if hn, ok := a.validHomeNote(snap, prefs); ok && hn.ID != "" {
			return hn.ID
		}
	}
	if a.IsSplitOpen() && a.split.target.Kind == state.NavNote && strings.TrimSpace(a.split.target.ID) != "" {
		return strings.TrimSpace(a.split.target.ID)
	}
	return ""
}

func (a *App) activeExportableWhiteboard(snap state.WorkspaceSnapshot) (contracts.WhiteboardHandle, string, string) {
	_ = snap
	if a == nil || a.st == nil {
		return nil, "", ""
	}
	if a.wbModalOpen && strings.TrimSpace(a.wbModalID) != "" {
		return a.wbModalHandle, strings.TrimSpace(a.wbModalID), a.wbModalTitle
	}
	if a.IsSplitOpen() && a.split.focused && a.split.target.Kind == state.NavWhiteboard && strings.TrimSpace(a.split.target.ID) != "" {
		id := strings.TrimSpace(a.split.target.ID)
		title := "Canvas"
		if wb, ok := a.st.FindWhiteboard(id); ok {
			title = whiteboardDisplayTitle(wb.Title)
		}
		return a.split.wbHandle, id, title
	}
	if a.route == RouteHidden {
		if hidWB, ok := a.isHiddenOpenWhiteboard(); ok && hidWB != "" {
			title := a.wbTitle
			if wb, found := a.st.FindWhiteboardAny(hidWB); found {
				title = whiteboardDisplayTitle(wb.Title)
			}
			return a.wbHandle, hidWB, title
		}
		return nil, "", ""
	}
	if a.route == RouteWhiteboard {
		id := strings.TrimSpace(a.st.History().Current().ID)
		if id == "" {
			id = strings.TrimSpace(a.wbID)
		}
		if id != "" {
			title := a.wbTitle
			if wb, ok := a.st.FindWhiteboard(id); ok {
				title = whiteboardDisplayTitle(wb.Title)
			}
			return a.wbHandle, id, title
		}
	}
	if a.IsSplitOpen() && a.split.target.Kind == state.NavWhiteboard && strings.TrimSpace(a.split.target.ID) != "" {
		id := strings.TrimSpace(a.split.target.ID)
		title := "Canvas"
		if wb, ok := a.st.FindWhiteboard(id); ok {
			title = whiteboardDisplayTitle(wb.Title)
		}
		return a.split.wbHandle, id, title
	}
	return nil, "", ""
}

// renderSearchDialog renders Mote's ⌘K / ⌘J Command & Search Palette built strictly on
// design.Scrim + design.NewDialog (w=560) + design.TextField + design.ApplyScrollbar + design.Kbd.
func (a *App) renderSearchDialog(c *ui.Context, snap state.WorkspaceSnapshot, prefs state.UIPrefs) {
	if !a.searchOpen {
		a.clearSearchCacheOnClose()
		return
	}

	closeDlg := func() { a.closeCommandSearch() }
	createNoteFromQuery := func(rawQuery string) {
		q := strings.TrimSpace(rawQuery)
		if q == "" {
			return
		}
		curFolder := a.activeContextFolderID()
		a.closeCommandSearch()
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
		a.closeCommandSearch()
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
	runSelectedWithMode := func(split bool) {
		if !a.searchOpen {
			return
		}
		if a.searchQuery != a.searchLastQuery {
			a.searchLastQuery = a.searchQuery
			a.searchIndex = 0
			a.searchScrollToSelected = true
		}
		curItems, _, _ := a.cachedSearchItemsForDialog(snap, prefs)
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
		a.closeCommandSearch()
		if split && chosen.runSplit != nil {
			chosen.runSplit()
			return
		}
		if chosen.run != nil {
			chosen.run()
		}
	}
	runSelected := func() {
		runSelectedWithMode(false)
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
			if c.Shortcut(ui.Cmd, ui.KeyEnter) || c.Shortcut(ui.Ctrl, ui.KeyEnter) {
				runSelectedWithMode(true)
				return
			}
			keyDown := c.Shortcut(0, ui.KeyDown)
			keyUp := c.Shortcut(0, ui.KeyUp)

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
					// Evaluated BEFORE building search items so typed input updates results on the same frame (0-frame lag).
					prevQ := a.searchQuery
					clearClicked := false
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
									clearClicked = true
									searchIn.Focus()
								})
							}
						})
					design.AttachFieldFocus(searchRow, searchIn)
					queryChangedByInput := clearClicked || a.searchQuery != prevQ
					if a.searchQuery != a.searchLastQuery || queryChangedByInput {
						a.searchLastQuery = a.searchQuery
						a.searchIndex = 0
						a.searchScrollToSelected = true
						if queryChangedByInput {
							qTrim := strings.TrimSpace(a.searchQuery)
							if qTrim == "" || strings.HasPrefix(qTrim, ">") {
								a.cancelAsyncSearch(true)
							} else {
								a.searchAsyncTyped = true
							}
						} else {
							a.cancelAsyncSearch(true)
						}
					}

					items, truncated, queryErr := a.cachedSearchItemsForDialog(snap, prefs)
					commandsOnly := strings.HasPrefix(strings.TrimSpace(a.searchQuery), ">")
					if a.searchIndex >= len(items) {
						a.searchIndex = max(0, len(items)-1)
					}
					if a.searchIndex < 0 {
						a.searchIndex = 0
					}
					if keyDown && len(items) > 0 {
						a.searchIndex = (a.searchIndex + 1) % len(items)
						a.searchScrollToSelected = true
					}
					if keyUp && len(items) > 0 {
						a.searchIndex = (a.searchIndex - 1 + len(items)) % len(items)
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
								var row ui.Element
								row = ui.ButtonBase(c.Key("search-row-"+item.key)).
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
										splitClick := isSplitModifierClick(c, row)
										a.closeCommandSearch()
										if splitClick && item.runSplit != nil {
											item.runSplit()
											return
										}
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
