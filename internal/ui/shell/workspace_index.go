package shell

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/state"
)

type parsedPropMeta struct {
	Options    []collectionPropDraftOption
	OptionByID map[string]collectionPropDraftOption
}

func (m parsedPropMeta) resolveDisplay(val string) (label, color string) {
	v := strings.TrimSpace(val)
	if v == "" {
		return "", ""
	}
	if opt, ok := m.OptionByID[strings.ToLower(v)]; ok {
		if opt.Label != "" {
			return opt.Label, opt.Color
		}
		return opt.ID, opt.Color
	}
	return v, "slate"
}

type decodedCellVal struct {
	Text     string
	Bool     bool
	MultiIDs []string
}

type viewJSONCacheKey struct {
	id  string
	raw string
}

type viewVisStateKey struct {
	id           string
	raw          string
	propCount    int
	sysEdited    bool
	sysCreated   bool
	sysContent   bool
	sysRecordLay string
}

type cachedViewVisibleState struct {
	visibleProps []model.PropertyDefinition
	hiddenSet    map[string]bool
	showTags     bool
	showEdited   bool
	showCreated  bool
}

// workspaceIndex caches derived workspace structures keyed by snap.Version so
// Sidebar, Home, Folder Cards, Tags, Topbar, Settings Trash, and Collection views do zero
// redundant tree builds, full-workspace scans, or per-cell JSON unmarshaling during 120fps frames.
type workspaceIndex struct {
	version               uint64
	tree                  workspaceTree
	folderByID            map[string]noteops.FolderInfo
	unifiedDocs           []state.DocItem
	favDocs               []state.DocItem // pre-filtered & sorted by SortModeUpdated once per snapshot
	docsByFolder          map[string][]state.DocItem
	colsByFolder          map[string][]model.Database
	colsByFolderByUpdated map[string][]model.Database // lazily populated per folder
	activeDBCount         int
	activeTagCount        int
	tagByLower            map[string]noteops.TagInfo
	tagsSorted            []noteops.TagInfo
	tagsSortedReady       bool
	deletedDocs           []state.DocItem
	deletedDocsReady      bool
	folderCounts          map[string]int // direct children count (matches state.FolderItemCount)
	folderTotalItems      map[string]int // recursive active docs + standalone canvases + visible collections count
	folderPeekDocs        map[string][]state.DocItem
	folderDescCache       map[string]map[string]bool // lazily cached self+descendant sets for DnD
	colRowCounts          map[string]int

	// Lazily populated Collection caches (built on first Collection access per snap.Version).
	colReady          bool
	propsByDB         map[string][]model.PropertyDefinition
	viewsByDB         map[string][]model.View
	rowsByDB          map[string][]noteops.NoteSummary
	templatesByDB     map[string][]model.Template
	defaultTplByDB    map[string]model.Template
	propMeta          map[string]parsedPropMeta
	decodedCells      map[string]map[string]decodedCellVal
	sysPropsByDB      map[string]model.CollectionSystemProps
	viewFilterCache   map[viewJSONCacheKey]viewFilterConfig
	viewSortCache     map[viewJSONCacheKey][]viewSortRule
	viewVisCfgCache   map[viewJSONCacheKey]viewVisiblePropsConfig
	viewVisStateCache map[viewVisStateKey]cachedViewVisibleState
	propValMap        map[string]map[string]model.NotePropertyValue
}

func (a *App) workspaceIdx(snap state.WorkspaceSnapshot) *workspaceIndex {
	if snap.IncludesHidden {
		if a.hiddenWsIdx != nil && snap.Version > 0 && a.hiddenWsIdx.version == snap.Version {
			return a.hiddenWsIdx
		}
		idx := buildWorkspaceIndex(snap)
		a.hiddenWsIdx = idx
		return idx
	}
	if a.wsIdx != nil && snap.Version > 0 && a.wsIdx.version == snap.Version {
		return a.wsIdx
	}
	idx := buildWorkspaceIndex(snap)
	a.wsIdx = idx
	return idx
}

func buildWorkspaceIndex(snap state.WorkspaceSnapshot) *workspaceIndex {
	tree := buildWorkspaceTree(snap.Folders, snap.Notes, snap.Whiteboards)
	allDocs := state.BuildUnifiedDocs(snap)

	folderByID := make(map[string]noteops.FolderInfo, len(snap.Folders))
	for _, f := range snap.Folders {
		folderByID[f.ID] = f
	}

	favDocs := make([]state.DocItem, 0, 8)
	docsByFolder := make(map[string][]state.DocItem, len(tree.ByID)+1)
	for _, d := range allDocs {
		if d.Pinned {
			favDocs = append(favDocs, d)
		}
		fid := ""
		if d.FolderID != nil {
			fid = strings.TrimSpace(*d.FolderID)
		}
		docsByFolder[fid] = append(docsByFolder[fid], d)
	}
	if len(favDocs) > 1 {
		state.SortUnifiedDocs(favDocs, state.SortModeUpdated, nil)
	}
	for fid := range docsByFolder {
		list := docsByFolder[fid]
		if len(list) > 1 {
			state.SortUnifiedDocs(list, state.SortModeUpdated, nil)
		}
		docsByFolder[fid] = list
	}

	tagByLower := make(map[string]noteops.TagInfo, len(snap.Tags))
	activeTags := 0
	for _, ti := range snap.Tags {
		lbl := strings.TrimSpace(ti.Label)
		if lbl == "" {
			continue
		}
		tagByLower[strings.ToLower(lbl)] = ti
		if ti.Count > 0 {
			activeTags++
		}
	}

	colRowCounts := make(map[string]int, len(snap.Databases))
	folderCounts := make(map[string]int, len(snap.Folders)+1)
	colsByFolder := make(map[string][]model.Database, len(snap.Databases))
	activeDBCount := 0

	// Match state.FolderItemCount(snap, fid) exactly in a single O(F+N+W+D) pass:
	// direct child folders + direct non-DB notes + direct standalone whiteboards + direct visible collections.
	for _, f := range snap.Folders {
		if f.DeletedAt != nil {
			continue
		}
		pid := ""
		if f.ParentID != nil {
			pid = strings.TrimSpace(*f.ParentID)
		}
		folderCounts[pid]++
	}
	for _, n := range snap.Notes {
		if n.DeletedAt != nil {
			continue
		}
		if n.DatabaseID != nil && strings.TrimSpace(*n.DatabaseID) != "" {
			colRowCounts[strings.TrimSpace(*n.DatabaseID)]++
			continue
		}
		fid := ""
		if n.FolderID != nil {
			fid = strings.TrimSpace(*n.FolderID)
		}
		folderCounts[fid]++
	}
	for _, wb := range snap.Whiteboards {
		if wb.DeletedAt != nil || wb.IsEmbedded {
			continue
		}
		fid := ""
		if wb.FolderID != nil {
			fid = strings.TrimSpace(*wb.FolderID)
		}
		folderCounts[fid]++
	}
	for _, db := range snap.Databases {
		if !isVisibleCollection(db) {
			continue
		}
		activeDBCount++
		fid := ""
		if db.FolderID != nil {
			fid = strings.TrimSpace(*db.FolderID)
		}
		folderCounts[fid]++
		colsByFolder[fid] = append(colsByFolder[fid], db)
	}

	// Bottom-up post-order recursive counts of active docs + sidebar-visible collections per folder subtree.
	folderTotalItems := make(map[string]int, len(tree.ByID))
	var computeTotal func(node *folderTreeNode) int
	computeTotal = func(node *folderTreeNode) int {
		if node == nil {
			return 0
		}
		if v, done := folderTotalItems[node.Info.ID]; done {
			return v
		}
		folderTotalItems[node.Info.ID] = 0 // cycle guard
		total := len(docsByFolder[node.Info.ID]) + len(colsByFolder[node.Info.ID])
		for _, ch := range node.Children {
			total += computeTotal(ch)
		}
		folderTotalItems[node.Info.ID] = total
		return total
	}
	for _, rf := range tree.RootFolders {
		computeTotal(rf)
	}

	return &workspaceIndex{
		version:          snap.Version,
		tree:             tree,
		folderByID:       folderByID,
		unifiedDocs:      allDocs,
		favDocs:          favDocs,
		docsByFolder:     docsByFolder,
		colsByFolder:     colsByFolder,
		activeDBCount:    activeDBCount,
		activeTagCount:   activeTags,
		tagByLower:       tagByLower,
		folderCounts:     folderCounts,
		folderTotalItems: folderTotalItems,
		folderPeekDocs:   make(map[string][]state.DocItem),
		colRowCounts:     colRowCounts,
	}
}

func formatRecordCount(n int) string {
	if n == 1 {
		return "1 record"
	}
	return fmt.Sprintf("%d records", n)
}

func formatFolderCount(n int) string {
	if n == 1 {
		return "1 folder"
	}
	return fmt.Sprintf("%d folders", n)
}

func folderDirectSubfolderCount(idx *workspaceIndex, folderID string) int {
	if idx == nil || folderID == "" {
		return 0
	}
	if node := idx.tree.ByID[folderID]; node != nil {
		return len(node.Children)
	}
	return 0
}

// folderDisplayCountLabel returns the unified recursive content count label for a folder
// (matching sidebar folderTotalItems and folder card fanned sheets). When a folder has zero
// recursive notes/canvases/collections but contains direct empty subfolders, it reports
// "N folder(s)" instead of a misleading "0 items".
func folderDisplayCountLabel(idx *workspaceIndex, folderID string) string {
	if idx == nil {
		return formatItemCount(0)
	}
	if total := idx.folderTotalItems[folderID]; total > 0 {
		return formatItemCount(total)
	}
	if subs := folderDirectSubfolderCount(idx, folderID); subs > 0 {
		return formatFolderCount(subs)
	}
	return formatItemCount(0)
}

func (idx *workspaceIndex) getFolderColsByUpdated(folderID string) []model.Database {
	cols := idx.colsByFolder[folderID]
	if len(cols) <= 1 {
		return cols
	}
	if cached, ok := idx.colsByFolderByUpdated[folderID]; ok {
		return cached
	}
	sorted := make([]model.Database, len(cols))
	copy(sorted, cols)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].UpdatedAt != sorted[j].UpdatedAt {
			return sorted[i].UpdatedAt > sorted[j].UpdatedAt
		}
		return sorted[i].ID < sorted[j].ID
	})
	if idx.colsByFolderByUpdated == nil {
		idx.colsByFolderByUpdated = make(map[string][]model.Database, 4)
	}
	idx.colsByFolderByUpdated[folderID] = sorted
	return sorted
}

func (idx *workspaceIndex) getFolderDescendants(rootID string) map[string]bool {
	if rootID == "" {
		return nil
	}
	if cached, ok := idx.folderDescCache[rootID]; ok {
		return cached
	}
	out := map[string]bool{rootID: true}
	if rootNode, ok := idx.tree.ByID[rootID]; ok && rootNode != nil {
		stack := append([]*folderTreeNode(nil), rootNode.Children...)
		for len(stack) > 0 {
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if n == nil || out[n.Info.ID] {
				continue
			}
			out[n.Info.ID] = true
			stack = append(stack, n.Children...)
		}
	}
	if idx.folderDescCache == nil {
		idx.folderDescCache = make(map[string]map[string]bool, 2)
	}
	idx.folderDescCache[rootID] = out
	return out
}

func (idx *workspaceIndex) getTagsSorted(snap state.WorkspaceSnapshot) []noteops.TagInfo {
	if idx.tagsSortedReady {
		return idx.tagsSorted
	}
	idx.tagsSortedReady = true
	tags := activeTagInfos(snap)
	sort.SliceStable(tags, func(i, j int) bool {
		if tags[i].Count != tags[j].Count {
			return tags[i].Count > tags[j].Count
		}
		return strings.ToLower(tags[i].Label) < strings.ToLower(tags[j].Label)
	})
	idx.tagsSorted = tags
	return tags
}

func (idx *workspaceIndex) getDeletedDocs(snap state.WorkspaceSnapshot) []state.DocItem {
	if idx.deletedDocsReady {
		return idx.deletedDocs
	}
	idx.deletedDocsReady = true
	idx.deletedDocs = state.BuildDeletedUnifiedDocs(snap)
	return idx.deletedDocs
}

func (idx *workspaceIndex) dbSystemProps(db model.Database) model.CollectionSystemProps {
	if idx.sysPropsByDB != nil {
		if sp, ok := idx.sysPropsByDB[db.ID]; ok {
			return sp
		}
	}
	sp := db.ParseSystemProps()
	if idx.sysPropsByDB == nil {
		idx.sysPropsByDB = make(map[string]model.CollectionSystemProps, 4)
	}
	idx.sysPropsByDB[db.ID] = sp
	return sp
}

func (idx *workspaceIndex) viewFilterConfig(view model.View) viewFilterConfig {
	key := viewJSONCacheKey{id: view.ID, raw: view.FilterJSON}
	if idx.viewFilterCache != nil {
		if cfg, ok := idx.viewFilterCache[key]; ok {
			return cfg
		}
	}
	cfg := parseViewFilterConfig(view.FilterJSON)
	if idx.viewFilterCache == nil {
		idx.viewFilterCache = make(map[viewJSONCacheKey]viewFilterConfig, 4)
	}
	idx.viewFilterCache[key] = cfg
	return cfg
}

func (idx *workspaceIndex) viewSortRules(view model.View) []viewSortRule {
	key := viewJSONCacheKey{id: view.ID, raw: view.SortJSON}
	if idx.viewSortCache != nil {
		if rules, ok := idx.viewSortCache[key]; ok {
			return rules
		}
	}
	rules := parseViewSortRules(view.SortJSON)
	if idx.viewSortCache == nil {
		idx.viewSortCache = make(map[viewJSONCacheKey][]viewSortRule, 4)
	}
	idx.viewSortCache[key] = rules
	return rules
}

func (idx *workspaceIndex) viewVisiblePropsConfig(view model.View) viewVisiblePropsConfig {
	key := viewJSONCacheKey{id: view.ID, raw: view.VisiblePropsJSON}
	if idx.viewVisCfgCache != nil {
		if cfg, ok := idx.viewVisCfgCache[key]; ok {
			return cfg
		}
	}
	cfg := parseViewVisiblePropsConfig(view.VisiblePropsJSON)
	if idx.viewVisCfgCache == nil {
		idx.viewVisCfgCache = make(map[viewJSONCacheKey]viewVisiblePropsConfig, 4)
	}
	idx.viewVisCfgCache[key] = cfg
	return cfg
}

func (idx *workspaceIndex) viewVisibleState(
	view model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
) cachedViewVisibleState {
	key := viewVisStateKey{
		id:           view.ID,
		raw:          view.VisiblePropsJSON,
		propCount:    len(allProps),
		sysEdited:    sysProps.Edited,
		sysCreated:   sysProps.Created,
		sysContent:   sysProps.Content,
		sysRecordLay: sysProps.RecordLayout,
	}
	if idx.viewVisStateCache != nil {
		if st, ok := idx.viewVisStateCache[key]; ok {
			return st
		}
	}
	vp, hs, stTags, stEd, stCr := parseViewVisibleState(view, sysProps, allProps)
	res := cachedViewVisibleState{
		visibleProps: vp,
		hiddenSet:    hs,
		showTags:     stTags,
		showEdited:   stEd,
		showCreated:  stCr,
	}
	if idx.viewVisStateCache == nil {
		idx.viewVisStateCache = make(map[viewVisStateKey]cachedViewVisibleState, 4)
	}
	idx.viewVisStateCache[key] = res
	return res
}

func (idx *workspaceIndex) getPropValueMap(snap state.WorkspaceSnapshot) map[string]map[string]model.NotePropertyValue {
	if idx.propValMap != nil {
		return idx.propValMap
	}
	idx.propValMap = buildPropValueMap(snap)
	return idx.propValMap
}

func (idx *workspaceIndex) peekDocsForFolder(node *folderTreeNode, maxItems int) []state.DocItem {
	if node == nil || maxItems <= 0 {
		return nil
	}
	if cached, ok := idx.folderPeekDocs[node.Info.ID]; ok {
		if len(cached) > maxItems {
			return cached[:maxItems]
		}
		return cached
	}
	docs := collectFolderPeekDocs(node, max(maxItems, 3))
	idx.folderPeekDocs[node.Info.ID] = docs
	if len(docs) > maxItems {
		return docs[:maxItems]
	}
	return docs
}

func (idx *workspaceIndex) ensureCollectionIndex(snap state.WorkspaceSnapshot) {
	if idx.colReady {
		return
	}
	idx.colReady = true

	// 1. Group & sort Properties by DB + pre-parse select/multi-select options once.
	idx.propsByDB = make(map[string][]model.PropertyDefinition, len(snap.Databases))
	idx.propMeta = make(map[string]parsedPropMeta, len(snap.Properties))
	propTypeByID := make(map[string]string, len(snap.Properties))
	for _, p := range snap.Properties {
		if p.DeletedAt != nil || p.ID == model.SysPropTagsID || p.DatabaseID == nil || *p.DatabaseID == "" {
			continue
		}
		dbID := *p.DatabaseID
		idx.propsByDB[dbID] = append(idx.propsByDB[dbID], p)
		propTypeByID[p.ID] = p.Type
		if p.Type == "select" || p.Type == "status" || p.Type == "multi_select" {
			opts := parsePropertyOptionsOrdered(p.ConfigJSON)
			optMap := make(map[string]collectionPropDraftOption, len(opts)*2)
			for _, o := range opts {
				if o.ID != "" {
					optMap[strings.ToLower(o.ID)] = o
				}
				if o.Label != "" {
					if _, exists := optMap[strings.ToLower(o.Label)]; !exists {
						optMap[strings.ToLower(o.Label)] = o
					}
				}
			}
			idx.propMeta[p.ID] = parsedPropMeta{Options: opts, OptionByID: optMap}
		}
	}
	for dbID := range idx.propsByDB {
		list := idx.propsByDB[dbID]
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].SortOrder != list[j].SortOrder {
				return list[i].SortOrder < list[j].SortOrder
			}
			return list[i].CreatedAt < list[j].CreatedAt
		})
		idx.propsByDB[dbID] = list
	}

	// 2. Group & sort Views by DB.
	idx.viewsByDB = make(map[string][]model.View, len(snap.Databases))
	for _, v := range snap.Views {
		if v.DeletedAt != nil || v.DatabaseID == nil || *v.DatabaseID == "" {
			continue
		}
		dbID := *v.DatabaseID
		idx.viewsByDB[dbID] = append(idx.viewsByDB[dbID], v)
	}
	for dbID := range idx.viewsByDB {
		list := idx.viewsByDB[dbID]
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].SortOrder != list[j].SortOrder {
				return list[i].SortOrder < list[j].SortOrder
			}
			return list[i].CreatedAt < list[j].CreatedAt
		})
		idx.viewsByDB[dbID] = list
	}

	// 3. Group & sort Rows by DB.
	idx.rowsByDB = make(map[string][]noteops.NoteSummary, len(snap.Databases))
	for _, n := range snap.Notes {
		if n.DeletedAt != nil || n.DatabaseID == nil || *n.DatabaseID == "" {
			continue
		}
		dbID := *n.DatabaseID
		idx.rowsByDB[dbID] = append(idx.rowsByDB[dbID], n)
	}
	for dbID := range idx.rowsByDB {
		list := idx.rowsByDB[dbID]
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].UpdatedAt != list[j].UpdatedAt {
				return list[i].UpdatedAt > list[j].UpdatedAt
			}
			return list[i].ID < list[j].ID
		})
		idx.rowsByDB[dbID] = list
	}

	// 4. Group & sort Collection Templates by DB.
	idx.templatesByDB = make(map[string][]model.Template, len(snap.Databases))
	idx.defaultTplByDB = make(map[string]model.Template, len(snap.Databases))
	for _, t := range snap.Templates {
		if t.DeletedAt != nil || t.DatabaseID == nil || *t.DatabaseID == "" {
			continue
		}
		dbID := *t.DatabaseID
		idx.templatesByDB[dbID] = append(idx.templatesByDB[dbID], t)
	}
	for dbID := range idx.templatesByDB {
		list := idx.templatesByDB[dbID]
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].IsDefault != list[j].IsDefault {
				return list[i].IsDefault
			}
			if list[i].SortOrder != list[j].SortOrder {
				return list[i].SortOrder < list[j].SortOrder
			}
			if list[i].CreatedAt != list[j].CreatedAt {
				return list[i].CreatedAt < list[j].CreatedAt
			}
			return list[i].ID < list[j].ID
		})
		idx.templatesByDB[dbID] = list
		for _, t := range list {
			if t.IsDefault {
				idx.defaultTplByDB[dbID] = t
				break
			}
		}
	}

	// 5. Pre-decode all active PropertyValues once so cells do 0 json.Unmarshal per frame.
	idx.decodedCells = make(map[string]map[string]decodedCellVal, len(snap.Notes))
	for _, pv := range snap.PropertyValues {
		if pv.DeletedAt != nil {
			continue
		}
		pt := propTypeByID[pv.PropertyID]
		if pt == "" {
			pt = pv.ValueType
		}
		var dv decodedCellVal
		if pt == "multi_select" {
			dv.MultiIDs = decodeMultiSelectIDs(pv.ValueJSON)
		} else {
			dv.Text, dv.Bool = decodeCellRawValue(pt, pv.ValueJSON)
		}
		rowMap := idx.decodedCells[pv.NoteID]
		if rowMap == nil {
			rowMap = make(map[string]decodedCellVal, 6)
			idx.decodedCells[pv.NoteID] = rowMap
		}
		rowMap[pv.PropertyID] = dv
	}
}
