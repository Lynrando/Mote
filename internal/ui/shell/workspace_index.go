package shell

import (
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

// workspaceIndex caches derived workspace structures keyed by snap.Version so
// Sidebar, Home, Folder Cards, Tags, Topbar, and Collection views do zero redundant
// tree builds, full-workspace scans, or per-cell JSON unmarshaling during 120fps frames.
type workspaceIndex struct {
	version        uint64
	tree           workspaceTree
	unifiedDocs    []state.DocItem
	favDocs        []state.DocItem
	activeTagCount int
	tagByLower     map[string]noteops.TagInfo
	folderCounts   map[string]int
	folderPeekDocs map[string][]state.DocItem
	colRowCounts   map[string]int

	// Lazily populated Collection caches (built on first Collection access per snap.Version).
	colReady       bool
	propsByDB      map[string][]model.PropertyDefinition
	viewsByDB      map[string][]model.View
	rowsByDB       map[string][]noteops.NoteSummary
	templatesByDB  map[string][]model.Template
	defaultTplByDB map[string]model.Template
	propMeta       map[string]parsedPropMeta
	decodedCells   map[string]map[string]decodedCellVal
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

	favDocs := make([]state.DocItem, 0, 8)
	for _, d := range allDocs {
		if d.Pinned {
			favDocs = append(favDocs, d)
		}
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
		if db.DeletedAt != nil {
			continue
		}
		if (db.ID == model.DefaultDatabaseID || db.ID == model.SysDefaultDatabaseID) && strings.TrimSpace(db.Name) == "" {
			continue
		}
		fid := ""
		if db.FolderID != nil {
			fid = strings.TrimSpace(*db.FolderID)
		}
		folderCounts[fid]++
	}

	return &workspaceIndex{
		version:        snap.Version,
		tree:           tree,
		unifiedDocs:    allDocs,
		favDocs:        favDocs,
		activeTagCount: activeTags,
		tagByLower:     tagByLower,
		folderCounts:   folderCounts,
		folderPeekDocs: make(map[string][]state.DocItem),
		colRowCounts:   colRowCounts,
	}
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
			return list[i].CreatedAt < list[j].CreatedAt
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
