package shell

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"maps"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/state"
)

type parsedPropMeta struct {
	Options       []collectionPropDraftOption
	OptionByID    map[string]collectionPropDraftOption
	OptionByExact map[string]collectionPropDraftOption
	RecordVis     string
	HasOptions    bool
}

func (m parsedPropMeta) resolveDisplay(val string) (label, color string) {
	if val == "" {
		return "", ""
	}
	if opt, ok := m.OptionByExact[val]; ok {
		if opt.Label != "" {
			return opt.Label, opt.Color
		}
		return opt.ID, opt.Color
	}
	v := strings.TrimSpace(val)
	if v == "" {
		return "", ""
	}
	if v != val {
		if opt, ok := m.OptionByExact[v]; ok {
			if opt.Label != "" {
				return opt.Label, opt.Color
			}
			return opt.ID, opt.Color
		}
	}
	if opt, ok := m.OptionByID[strings.ToLower(v)]; ok {
		if opt.Label != "" {
			return opt.Label, opt.Color
		}
		return opt.ID, opt.Color
	}
	return v, "slate"
}

type resolvedOptionBadge struct {
	Label string
	Color string
}

type decodedCellVal struct {
	RawJSON      json.RawMessage
	HasValue     bool
	Bool         bool
	Text         string
	DisplayText  string                // pre-formatted date for "date", or resolved option label for "select"/"status"
	DisplayColor string                // resolved option color for "select"/"status"
	MultiIDs     []string              // raw option IDs for "multi_select"
	MultiBadges  []resolvedOptionBadge // pre-resolved option badges for "multi_select"
}

type cachedTableRowKeys struct {
	ready        bool
	dispTitle    string
	isEmptyTitle bool
	rowKey       string
	selSlotKey   string
	selKey       string
	titleCellKey string
	titleBtnKey  string
	openSlotKey  string
	openPeekKey  string
	openLabel    string
	tagsWrapKey  string
	tagsBtnKey   string
	tagsLabel    string
	createdReady bool
	createdTS    string
	updatedReady bool
	updatedTS    string
}

type cachedTableCellKeys struct {
	ready    bool
	wrapKey  string
	innerKey string
	label    string
}

const denseCellMatrixLimit = 16384

var nextDBColIndexGen atomic.Uint64

// dbCollectionIndex holds lazily constructed schema, view, row, template, and
// pre-decoded cell metadata for a single Collection database so editing one
// collection never decodes or invalidates unrelated databases.
type dbCollectionIndex struct {
	dbID            string
	schemaVer       uint64
	schemaGlobalVer uint64
	databasesVer    uint64
	notesVer        uint64
	propsVer        uint64
	gen             uint64
	propsSig        uint64

	props         []model.PropertyDefinition
	propByID      map[string]model.PropertyDefinition
	propIdxByID   map[string]int
	propMeta      map[string]parsedPropMeta
	propMetaSlice []parsedPropMeta
	views         []model.View
	rows          []noteops.NoteSummary
	rowIdxByID    map[string]int
	templates     []model.Template
	defaultTpl    model.Template
	hasDefaultTpl bool

	useDense    bool
	denseCols   int
	denseCells  []decodedCellVal
	sparseCells map[string]map[string]decodedCellVal
	extraCells  map[string]map[string]decodedCellVal

	rowKeyCache    []cachedTableRowKeys
	cellKeyCache   []cachedTableCellKeys
	sparseKeyCache map[uint64]cachedTableCellKeys
}

func newEmptyDBCollectionIndex(snap state.WorkspaceSnapshot, dbID string) *dbCollectionIndex {
	return &dbCollectionIndex{
		dbID:            dbID,
		schemaVer:       snap.SchemaVerByDB[dbID],
		schemaGlobalVer: snap.SchemaVerByDB[""],
		databasesVer:    snap.DatabasesVer,
		notesVer:        snap.NotesVer,
		propsVer:        snap.PropsVerByDB[dbID],
		gen:             nextDBColIndexGen.Add(1),
	}
}

func (d *dbCollectionIndex) matchesSnap(snap state.WorkspaceSnapshot) bool {
	return d != nil &&
		d.schemaVer == snap.SchemaVerByDB[d.dbID] &&
		d.schemaGlobalVer == snap.SchemaVerByDB[""] &&
		d.databasesVer == snap.DatabasesVer &&
		d.notesVer == snap.NotesVer &&
		d.propsVer == snap.PropsVerByDB[d.dbID]
}

func buildParsedPropMeta(p model.PropertyDefinition) parsedPropMeta {
	meta := parsedPropMeta{
		RecordVis: parsePropertyRecordVisibility(p.ConfigJSON),
	}
	if p.Type == "select" || p.Type == "status" || p.Type == "multi_select" {
		opts := parsePropertyOptionsOrdered(p.ConfigJSON)
		optMap := make(map[string]collectionPropDraftOption, len(opts)*2)
		exactMap := make(map[string]collectionPropDraftOption, len(opts)*2)
		for _, o := range opts {
			if o.ID != "" {
				exactMap[o.ID] = o
				optMap[strings.ToLower(o.ID)] = o
			}
			if o.Label != "" {
				if _, exists := exactMap[o.Label]; !exists {
					exactMap[o.Label] = o
				}
				low := strings.ToLower(o.Label)
				if _, exists := optMap[low]; !exists {
					optMap[low] = o
				}
			}
		}
		meta.Options = opts
		meta.OptionByID = optMap
		meta.OptionByExact = exactMap
		meta.HasOptions = true
	}
	return meta
}

func decodeCellValForProp(propType, valueJSON string, meta parsedPropMeta) decodedCellVal {
	dv := decodedCellVal{HasValue: true}
	if valueJSON != "" {
		dv.RawJSON = json.RawMessage(valueJSON)
	}
	switch propType {
	case "multi_select":
		dv.MultiIDs = decodeMultiSelectIDs(valueJSON)
		if meta.HasOptions && len(dv.MultiIDs) > 0 {
			badges := make([]resolvedOptionBadge, 0, len(dv.MultiIDs))
			for _, id := range dv.MultiIDs {
				if lbl, col := meta.resolveDisplay(id); lbl != "" {
					badges = append(badges, resolvedOptionBadge{Label: lbl, Color: col})
				}
			}
			dv.MultiBadges = badges
		}
	case "select", "status":
		dv.Text, dv.Bool = decodeCellRawValue(propType, valueJSON)
		if meta.HasOptions && dv.Text != "" {
			dv.DisplayText, dv.DisplayColor = meta.resolveDisplay(dv.Text)
		}
	case "date":
		dv.Text, dv.Bool = decodeCellRawValue(propType, valueJSON)
		if dv.Text != "" {
			dv.DisplayText = formatDisplayDate(dv.Text)
		}
	default:
		dv.Text, dv.Bool = decodeCellRawValue(propType, valueJSON)
	}
	return dv
}

func hashDBPropsSchema(props []model.PropertyDefinition) uint64 {
	h := fnv.New64a()
	var sep = [1]byte{0}
	for _, p := range props {
		_, _ = h.Write([]byte(p.ID))
		_, _ = h.Write(sep[:])
		_, _ = h.Write([]byte(p.Type))
		_, _ = h.Write(sep[:])
		_, _ = h.Write([]byte(p.ConfigJSON))
		_, _ = h.Write(sep[:])
	}
	return h.Sum64()
}

func finalizeDBCollectionIndex(d *dbCollectionIndex) {
	if len(d.props) > 1 {
		sort.SliceStable(d.props, func(i, j int) bool {
			if d.props[i].SortOrder != d.props[j].SortOrder {
				return d.props[i].SortOrder < d.props[j].SortOrder
			}
			return d.props[i].CreatedAt < d.props[j].CreatedAt
		})
	}
	if len(d.props) > 0 {
		d.propByID = make(map[string]model.PropertyDefinition, len(d.props))
		d.propIdxByID = make(map[string]int, len(d.props))
		d.propMeta = make(map[string]parsedPropMeta, len(d.props))
		d.propMetaSlice = make([]parsedPropMeta, len(d.props))
		for i, p := range d.props {
			d.propByID[p.ID] = p
			d.propIdxByID[p.ID] = i
			meta := buildParsedPropMeta(p)
			d.propMeta[p.ID] = meta
			d.propMetaSlice[i] = meta
		}
		d.propsSig = hashDBPropsSchema(d.props)
	}

	if len(d.views) > 1 {
		sort.SliceStable(d.views, func(i, j int) bool {
			if d.views[i].SortOrder != d.views[j].SortOrder {
				return d.views[i].SortOrder < d.views[j].SortOrder
			}
			return d.views[i].CreatedAt < d.views[j].CreatedAt
		})
	}

	// Sort each DB's rows strictly once in canonical CreatedAt ASC, ID ASC order
	// matching collectionRowsForDB and default unsorted view order.
	if len(d.rows) > 1 {
		sort.SliceStable(d.rows, func(i, j int) bool {
			if d.rows[i].CreatedAt != d.rows[j].CreatedAt {
				return d.rows[i].CreatedAt < d.rows[j].CreatedAt
			}
			return d.rows[i].ID < d.rows[j].ID
		})
	}
	if len(d.rows) > 0 {
		d.rowIdxByID = make(map[string]int, len(d.rows))
		for i, n := range d.rows {
			d.rowIdxByID[n.ID] = i
		}
	}

	if len(d.templates) > 1 {
		sort.SliceStable(d.templates, func(i, j int) bool {
			if d.templates[i].SortOrder != d.templates[j].SortOrder {
				return d.templates[i].SortOrder < d.templates[j].SortOrder
			}
			if d.templates[i].CreatedAt != d.templates[j].CreatedAt {
				return d.templates[i].CreatedAt < d.templates[j].CreatedAt
			}
			return d.templates[i].ID < d.templates[j].ID
		})
	}
	for _, t := range d.templates {
		if t.IsDefault {
			d.defaultTpl = t
			d.hasDefaultTpl = true
			break
		}
	}

	numRows := len(d.rows)
	numProps := len(d.props)
	if numRows > 0 && numProps > 0 && numRows <= denseCellMatrixLimit/numProps {
		d.useDense = true
		d.denseCols = numProps
		d.denseCells = make([]decodedCellVal, numRows*numProps)
	}
}

func (d *dbCollectionIndex) insertPropertyValue(pv model.NotePropertyValue) {
	rowIdx, hasRow := d.rowIdxByID[pv.NoteID]
	propIdx, hasProp := d.propIdxByID[pv.PropertyID]
	if !hasRow && !hasProp {
		return
	}
	pt := pv.ValueType
	var meta parsedPropMeta
	if hasProp {
		pt = d.props[propIdx].Type
		meta = d.propMetaSlice[propIdx]
	}
	dv := decodeCellValForProp(pt, pv.ValueJSON, meta)
	if hasRow && hasProp {
		if d.useDense {
			d.denseCells[rowIdx*d.denseCols+propIdx] = dv
			return
		}
		if d.sparseCells == nil {
			d.sparseCells = make(map[string]map[string]decodedCellVal, min(len(d.rows), 64))
		}
		rm := d.sparseCells[pv.NoteID]
		if rm == nil {
			rm = make(map[string]decodedCellVal, min(len(d.props), 8))
			d.sparseCells[pv.NoteID] = rm
		}
		rm[pv.PropertyID] = dv
		return
	}
	if d.extraCells == nil {
		d.extraCells = make(map[string]map[string]decodedCellVal, 4)
	}
	rm := d.extraCells[pv.NoteID]
	if rm == nil {
		rm = make(map[string]decodedCellVal, 4)
		d.extraCells[pv.NoteID] = rm
	}
	rm[pv.PropertyID] = dv
}

func (d *dbCollectionIndex) rowIndex(noteID string) int {
	if d == nil || d.rowIdxByID == nil {
		return -1
	}
	if i, ok := d.rowIdxByID[noteID]; ok {
		return i
	}
	return -1
}

func (d *dbCollectionIndex) propIndex(propID string) int {
	if d == nil || d.propIdxByID == nil {
		return -1
	}
	if i, ok := d.propIdxByID[propID]; ok {
		return i
	}
	return -1
}

func (d *dbCollectionIndex) decodedCellAt(rowIdx, propIdx int) decodedCellVal {
	if d == nil || rowIdx < 0 || propIdx < 0 {
		return decodedCellVal{}
	}
	if d.useDense {
		idx := rowIdx*d.denseCols + propIdx
		if idx >= 0 && idx < len(d.denseCells) {
			return d.denseCells[idx]
		}
		return decodedCellVal{}
	}
	if rowIdx < len(d.rows) && propIdx < len(d.props) && d.sparseCells != nil {
		if rm := d.sparseCells[d.rows[rowIdx].ID]; rm != nil {
			return rm[d.props[propIdx].ID]
		}
	}
	return decodedCellVal{}
}

func (d *dbCollectionIndex) decodedCell(noteID, propID string) (decodedCellVal, bool) {
	if d == nil {
		return decodedCellVal{}, false
	}
	if d.useDense {
		if ri, okR := d.rowIdxByID[noteID]; okR {
			if pi, okP := d.propIdxByID[propID]; okP {
				dv := d.denseCells[ri*d.denseCols+pi]
				return dv, dv.HasValue
			}
		}
	} else if d.sparseCells != nil {
		if rm := d.sparseCells[noteID]; rm != nil {
			if dv, ok := rm[propID]; ok {
				return dv, dv.HasValue
			}
		}
	}
	if d.extraCells != nil {
		if rm := d.extraCells[noteID]; rm != nil {
			if dv, ok := rm[propID]; ok {
				return dv, dv.HasValue
			}
		}
	}
	return decodedCellVal{}, false
}

func (d *dbCollectionIndex) tableRowKeys(rowIdx int, row *noteops.NoteSummary) *cachedTableRowKeys {
	if d == nil || rowIdx < 0 || rowIdx >= len(d.rows) {
		return nil
	}
	if d.rowKeyCache == nil {
		d.rowKeyCache = make([]cachedTableRowKeys, len(d.rows))
	}
	rk := &d.rowKeyCache[rowIdx]
	if !rk.ready {
		id := row.ID
		disp := noteDisplayTitle(row.Title, row.Excerpt)
		rk.ready = true
		rk.dispTitle = disp
		rk.isEmptyTitle = strings.TrimSpace(row.Title) == "" && strings.TrimSpace(row.Excerpt) == ""
		rk.rowKey = "col-row-" + id
		rk.selSlotKey = "col-sel-slot-" + id
		rk.selKey = "col-sel-" + id
		rk.titleCellKey = "col-title-cell-" + id
		rk.titleBtnKey = "col-title-btn-" + id
		rk.openSlotKey = "col-open-slot-" + id
		rk.openPeekKey = "col-open-peek-" + id
		rk.openLabel = "Open: " + disp
		rk.tagsWrapKey = "cell-wrap-tags-" + id
		rk.tagsBtnKey = "cell-tags-" + id
		rk.tagsLabel = "Edit Tags " + id
	}
	return rk
}

func (d *dbCollectionIndex) tableRowCreatedTS(rowIdx int, createdAt int64) string {
	if d == nil || rowIdx < 0 || rowIdx >= len(d.rows) {
		return formatPropertyTimestamp(createdAt)
	}
	if d.rowKeyCache == nil {
		d.rowKeyCache = make([]cachedTableRowKeys, len(d.rows))
	}
	rk := &d.rowKeyCache[rowIdx]
	if !rk.createdReady {
		rk.createdReady = true
		rk.createdTS = formatPropertyTimestamp(createdAt)
	}
	return rk.createdTS
}

func (d *dbCollectionIndex) tableRowUpdatedTS(rowIdx int, updatedAt int64) string {
	if d == nil || rowIdx < 0 || rowIdx >= len(d.rows) {
		return formatPropertyTimestamp(updatedAt)
	}
	if d.rowKeyCache == nil {
		d.rowKeyCache = make([]cachedTableRowKeys, len(d.rows))
	}
	rk := &d.rowKeyCache[rowIdx]
	if !rk.updatedReady {
		rk.updatedReady = true
		rk.updatedTS = formatPropertyTimestamp(updatedAt)
	}
	return rk.updatedTS
}

func buildStandaloneCellKeys(rowID, propID, propType, propName string) cachedTableCellKeys {
	suffix := rowID + "-" + propID
	ck := cachedTableCellKeys{
		ready:   true,
		wrapKey: "cell-" + suffix,
	}
	switch propType {
	case "checkbox":
		ck.innerKey = "cell-cb-" + suffix
		ck.label = "cell-cb-host-" + suffix
	case "select", "status":
		ck.innerKey = "cell-sel-" + suffix
		ck.label = "Select " + propName + " " + rowID
	case "multi_select":
		ck.innerKey = "cell-ms-" + suffix
		ck.label = "Select " + propName + " " + rowID
	case "date":
		ck.innerKey = "cell-date-" + suffix
		ck.label = "Edit " + propName + " " + rowID
	case "created_time", "updated_time":
	default:
		ck.innerKey = "cell-btn-" + suffix
		ck.label = "Edit " + propName + " " + rowID
	}
	return ck
}

func (d *dbCollectionIndex) tableCellKeys(rowIdx, propIdx int, rowID, propID, propType, propName string) (wrapKey, innerKey, label string) {
	if d == nil || rowIdx < 0 || propIdx < 0 || rowIdx >= len(d.rows) || propIdx >= len(d.props) {
		ck := buildStandaloneCellKeys(rowID, propID, propType, propName)
		return ck.wrapKey, ck.innerKey, ck.label
	}
	if d.useDense {
		if d.cellKeyCache == nil {
			d.cellKeyCache = make([]cachedTableCellKeys, len(d.denseCells))
		}
		slot := &d.cellKeyCache[rowIdx*d.denseCols+propIdx]
		if !slot.ready {
			*slot = buildStandaloneCellKeys(rowID, propID, propType, propName)
		}
		return slot.wrapKey, slot.innerKey, slot.label
	}
	k := uint64(rowIdx)<<32 | uint64(uint32(propIdx))
	if ck, ok := d.sparseKeyCache[k]; ok {
		return ck.wrapKey, ck.innerKey, ck.label
	}
	ck := buildStandaloneCellKeys(rowID, propID, propType, propName)
	if d.sparseKeyCache == nil {
		d.sparseKeyCache = make(map[uint64]cachedTableCellKeys, 64)
	} else if len(d.sparseKeyCache) >= denseCellMatrixLimit {
		clear(d.sparseKeyCache)
	}
	d.sparseKeyCache[k] = ck
	return ck.wrapKey, ck.innerKey, ck.label
}

// cellLookup wraps read-only cell access over a dbCollectionIndex (or legacy
// NotePropertyValue map) with an optional single-note overlay for draft
// template editing, avoiding cloning the workspace property map every frame.
type cellLookup struct {
	dbIdx        *dbCollectionIndex
	overrideNote string
	overrideVals map[string]decodedCellVal
	fallbackMap  map[string]map[string]model.NotePropertyValue
	singleNote   string
	singleRow    map[string]model.NotePropertyValue
}

func newDBCellLookup(dbIdx *dbCollectionIndex) cellLookup {
	return cellLookup{dbIdx: dbIdx}
}

func newMapCellLookup(m map[string]map[string]model.NotePropertyValue) cellLookup {
	return cellLookup{fallbackMap: m}
}

func newSingleRowCellLookup(dbIdx *dbCollectionIndex, noteID string, rowVals map[string]model.NotePropertyValue) cellLookup {
	return cellLookup{dbIdx: dbIdx, singleNote: noteID, singleRow: rowVals}
}

func (l cellLookup) withTemplateDrafts(noteKey string, drafts map[string]model.TemplatePropertyDraft, tplDBIdx *dbCollectionIndex) cellLookup {
	out := l
	out.overrideNote = noteKey
	if len(drafts) == 0 {
		out.overrideVals = nil
		return out
	}
	ov := make(map[string]decodedCellVal, len(drafts))
	metaSrc := tplDBIdx
	if metaSrc == nil {
		metaSrc = l.dbIdx
	}
	for propID, draft := range drafts {
		pt := draft.ValueType
		var meta parsedPropMeta
		if metaSrc != nil {
			if p, ok := metaSrc.propByID[propID]; ok {
				pt = p.Type
			}
			meta = metaSrc.propMeta[propID]
		}
		ov[propID] = decodeCellValForProp(pt, draft.ValueJSON, meta)
	}
	out.overrideVals = ov
	return out
}

func (l cellLookup) get(noteID, propID, propType string) (decodedCellVal, bool) {
	if l.overrideNote != "" && noteID == l.overrideNote {
		dv, ok := l.overrideVals[propID]
		return dv, ok
	}
	if l.dbIdx != nil {
		if dv, ok := l.dbIdx.decodedCell(noteID, propID); ok {
			return dv, true
		}
		if l.singleRow == nil && l.fallbackMap == nil {
			return decodedCellVal{}, false
		}
	}
	if l.singleRow != nil && noteID == l.singleNote {
		pv, ok := l.singleRow[propID]
		if !ok {
			return decodedCellVal{}, false
		}
		var meta parsedPropMeta
		if l.dbIdx != nil {
			meta = l.dbIdx.propMeta[propID]
		}
		return decodeCellValForProp(propType, pv.ValueJSON, meta), true
	}
	if l.fallbackMap != nil {
		pv, ok := l.fallbackMap[noteID][propID]
		if !ok {
			return decodedCellVal{}, false
		}
		var meta parsedPropMeta
		if l.dbIdx != nil {
			meta = l.dbIdx.propMeta[propID]
		}
		return decodeCellValForProp(propType, pv.ValueJSON, meta), true
	}
	return decodedCellVal{}, false
}

func (l cellLookup) metaFor(propID string) (parsedPropMeta, bool) {
	if l.dbIdx == nil || l.dbIdx.propMeta == nil {
		return parsedPropMeta{}, false
	}
	m, ok := l.dbIdx.propMeta[propID]
	return m, ok
}

func (l cellLookup) optionsFor(prop model.PropertyDefinition) []collectionPropDraftOption {
	if m, ok := l.metaFor(prop.ID); ok && m.HasOptions {
		return m.Options
	}
	return parsePropertyOptionsOrdered(prop.ConfigJSON)
}

func buildDBCollectionIndex(snap state.WorkspaceSnapshot, dbID string) *dbCollectionIndex {
	d := newEmptyDBCollectionIndex(snap, dbID)
	if dbID == "" {
		return d
	}
	for _, p := range snap.Properties {
		if p.DeletedAt != nil || p.ID == model.SysPropTagsID || p.DatabaseID == nil || *p.DatabaseID != dbID {
			continue
		}
		d.props = append(d.props, p)
	}
	for _, v := range snap.Views {
		if v.DeletedAt != nil || v.DatabaseID == nil || *v.DatabaseID != dbID {
			continue
		}
		d.views = append(d.views, v)
	}
	for _, n := range snap.Notes {
		if n.DeletedAt != nil || n.DatabaseID == nil || *n.DatabaseID != dbID {
			continue
		}
		d.rows = append(d.rows, n)
	}
	for _, t := range snap.Templates {
		if t.DeletedAt != nil || t.DatabaseID == nil || *t.DatabaseID != dbID {
			continue
		}
		d.templates = append(d.templates, t)
	}
	finalizeDBCollectionIndex(d)
	if len(d.rows) > 0 || len(d.props) > 0 {
		for _, pv := range snap.PropertyValues {
			if pv.DeletedAt != nil {
				continue
			}
			d.insertPropertyValue(pv)
		}
	}
	return d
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
	version        uint64
	includesHidden bool
	notesVer       uint64
	foldersVer     uint64
	whiteboardsVer uint64
	databasesVer   uint64
	propsVer       uint64
	propsVerByDB   map[string]uint64
	schemaVerByDB  map[string]uint64
	tagsVer        uint64

	tree                  workspaceTree
	folderByID            map[string]noteops.FolderInfo
	hiddenFolderByID      map[string]noteops.FolderInfo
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

	// Lazily populated per-DB Collection caches keyed individually across snapshots.
	canReuseDBIdx  bool
	propsVerGlobal uint64
	dbIndexes      map[string]*dbCollectionIndex

	// Legacy workspace-wide Collection mirrors populated only when ensureCollectionIndex(snap)
	// is invoked by callers outside the Collection view (Home, Folder Cards, Note right-details).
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
}

func (a *App) workspaceIdx(snap state.WorkspaceSnapshot) *workspaceIndex {
	if snap.IncludesHidden {
		if a.hiddenWsIdx != nil && snap.Version > 0 && a.hiddenWsIdx.version == snap.Version && a.hiddenWsIdx.includesHidden {
			return a.hiddenWsIdx
		}
		idx := buildWorkspaceIndexFrom(a.hiddenWsIdx, snap)
		a.hiddenWsIdx = idx
		return idx
	}
	if a.wsIdx != nil && snap.Version > 0 && a.wsIdx.version == snap.Version && !a.wsIdx.includesHidden {
		return a.wsIdx
	}
	idx := buildWorkspaceIndexFrom(a.wsIdx, snap)
	a.wsIdx = idx
	return idx
}

func sameUint64Map(a, b map[string]uint64) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	if reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer() {
		return true
	}
	return maps.Equal(a, b)
}

func buildWorkspaceIndex(snap state.WorkspaceSnapshot) *workspaceIndex {
	return buildWorkspaceIndexFrom(nil, snap)
}

func buildWorkspaceIndexFrom(prev *workspaceIndex, snap state.WorkspaceSnapshot) *workspaceIndex {
	hasDomainVers := snap.NotesVer != 0 ||
		snap.FoldersVer != 0 ||
		snap.WhiteboardsVer != 0 ||
		snap.DatabasesVer != 0 ||
		snap.PropsVer != 0 ||
		snap.TagsVer != 0 ||
		snap.SettingsVer != 0 ||
		len(snap.PropsVerByDB) > 0 ||
		len(snap.SchemaVerByDB) > 0
	canReuse := prev != nil &&
		snap.Version > 0 &&
		prev.version > 0 &&
		prev.includesHidden == snap.IncludesHidden &&
		hasDomainVers

	foldersChanged := !canReuse || prev.foldersVer != snap.FoldersVer
	notesChanged := !canReuse || prev.notesVer != snap.NotesVer
	whiteboardsChanged := !canReuse || prev.whiteboardsVer != snap.WhiteboardsVer
	databasesChanged := !canReuse || prev.databasesVer != snap.DatabasesVer
	propsChanged := !canReuse || prev.propsVer != snap.PropsVer
	tagsChanged := !canReuse || prev.tagsVer != snap.TagsVer
	propsByDBChanged := !canReuse || !sameUint64Map(prev.propsVerByDB, snap.PropsVerByDB)
	schemaByDBChanged := !canReuse || !sameUint64Map(prev.schemaVerByDB, snap.SchemaVerByDB)
	docsGroupChanged := foldersChanged || notesChanged || whiteboardsChanged
	colCountsChanged := notesChanged || databasesChanged
	folderCountsChanged := docsGroupChanged || databasesChanged
	colChanged := notesChanged || databasesChanged || propsChanged || propsByDBChanged || schemaByDBChanged

	globalPropsChanged := propsChanged && !propsByDBChanged
	var propsVerGlobal uint64
	if canReuse {
		propsVerGlobal = prev.propsVerGlobal
		if globalPropsChanged {
			propsVerGlobal = snap.PropsVer
		}
	}

	idx := &workspaceIndex{
		version:        snap.Version,
		includesHidden: snap.IncludesHidden,
		notesVer:       snap.NotesVer,
		foldersVer:     snap.FoldersVer,
		whiteboardsVer: snap.WhiteboardsVer,
		databasesVer:   snap.DatabasesVer,
		propsVer:       snap.PropsVer,
		propsVerByDB:   snap.PropsVerByDB,
		schemaVerByDB:  snap.SchemaVerByDB,
		tagsVer:        snap.TagsVer,
		canReuseDBIdx:  snap.Version > 0 && hasDomainVers,
		propsVerGlobal: propsVerGlobal,
	}

	if foldersChanged {
		folderByID := make(map[string]noteops.FolderInfo, len(snap.Folders))
		for _, f := range snap.Folders {
			folderByID[f.ID] = f
		}
		idx.folderByID = folderByID
	} else {
		idx.folderByID = prev.folderByID
		idx.hiddenFolderByID = prev.hiddenFolderByID
		idx.folderDescCache = prev.folderDescCache
	}

	if docsGroupChanged {
		tree := buildWorkspaceTree(snap.Folders, snap.Notes, snap.Whiteboards)
		allDocs := state.BuildUnifiedDocs(snap)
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
		idx.tree = tree
		idx.unifiedDocs = allDocs
		idx.favDocs = favDocs
		idx.docsByFolder = docsByFolder
		idx.folderPeekDocs = make(map[string][]state.DocItem)
	} else {
		idx.tree = prev.tree
		idx.unifiedDocs = prev.unifiedDocs
		idx.favDocs = prev.favDocs
		idx.docsByFolder = prev.docsByFolder
		idx.folderPeekDocs = prev.folderPeekDocs
		if idx.folderPeekDocs == nil {
			idx.folderPeekDocs = make(map[string][]state.DocItem)
		}
		idx.deletedDocs = prev.deletedDocs
		idx.deletedDocsReady = prev.deletedDocsReady
	}

	if tagsChanged {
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
		idx.tagByLower = tagByLower
		idx.activeTagCount = activeTags
	} else {
		idx.tagByLower = prev.tagByLower
		idx.tagsSorted = prev.tagsSorted
		idx.tagsSortedReady = prev.tagsSortedReady
		idx.activeTagCount = prev.activeTagCount
	}

	if databasesChanged {
		colsByFolder := make(map[string][]model.Database, len(snap.Databases))
		activeDBCount := 0
		for _, db := range snap.Databases {
			if !isVisibleCollection(db) {
				continue
			}
			activeDBCount++
			fid := ""
			if db.FolderID != nil {
				fid = strings.TrimSpace(*db.FolderID)
			}
			colsByFolder[fid] = append(colsByFolder[fid], db)
		}
		idx.colsByFolder = colsByFolder
		idx.activeDBCount = activeDBCount
	} else {
		idx.colsByFolder = prev.colsByFolder
		idx.colsByFolderByUpdated = prev.colsByFolderByUpdated
		idx.activeDBCount = prev.activeDBCount
		idx.sysPropsByDB = prev.sysPropsByDB
	}

	var colRowCounts map[string]int
	if colCountsChanged {
		colRowCounts = make(map[string]int, len(snap.Databases))
	} else {
		idx.colRowCounts = prev.colRowCounts
	}
	var folderCounts map[string]int
	if folderCountsChanged {
		folderCounts = make(map[string]int, len(snap.Folders)+1)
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
	}
	if colCountsChanged || folderCountsChanged {
		for _, n := range snap.Notes {
			if n.DeletedAt != nil {
				continue
			}
			if n.DatabaseID != nil && strings.TrimSpace(*n.DatabaseID) != "" {
				if colCountsChanged {
					colRowCounts[strings.TrimSpace(*n.DatabaseID)]++
				}
				continue
			}
			if folderCountsChanged {
				fid := ""
				if n.FolderID != nil {
					fid = strings.TrimSpace(*n.FolderID)
				}
				folderCounts[fid]++
			}
		}
	}
	if colCountsChanged {
		idx.colRowCounts = colRowCounts
	}
	if folderCountsChanged {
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
		for fid, list := range idx.colsByFolder {
			folderCounts[fid] += len(list)
		}
		idx.folderCounts = folderCounts

		// Bottom-up post-order recursive counts of active docs + sidebar-visible collections per folder subtree.
		folderTotalItems := make(map[string]int, len(idx.tree.ByID))
		var computeTotal func(node *folderTreeNode) int
		computeTotal = func(node *folderTreeNode) int {
			if node == nil {
				return 0
			}
			if v, done := folderTotalItems[node.Info.ID]; done {
				return v
			}
			folderTotalItems[node.Info.ID] = 0 // cycle guard
			total := len(idx.docsByFolder[node.Info.ID]) + len(idx.colsByFolder[node.Info.ID])
			for _, ch := range node.Children {
				total += computeTotal(ch)
			}
			folderTotalItems[node.Info.ID] = total
			return total
		}
		for _, rf := range idx.tree.RootFolders {
			computeTotal(rf)
		}
		idx.folderTotalItems = folderTotalItems
	} else {
		idx.folderCounts = prev.folderCounts
		idx.folderTotalItems = prev.folderTotalItems
	}

	if canReuse && len(prev.dbIndexes) > 0 && !notesChanged && !databasesChanged && !globalPropsChanged {
		var kept map[string]*dbCollectionIndex
		for dbID, entry := range prev.dbIndexes {
			if entry.matchesSnap(snap) {
				if kept == nil {
					kept = make(map[string]*dbCollectionIndex, len(prev.dbIndexes))
				}
				kept[dbID] = entry
			}
		}
		idx.dbIndexes = kept
	}
	if !colChanged {
		idx.colReady = prev.colReady
		idx.propsByDB = prev.propsByDB
		idx.viewsByDB = prev.viewsByDB
		idx.rowsByDB = prev.rowsByDB
		idx.templatesByDB = prev.templatesByDB
		idx.defaultTplByDB = prev.defaultTplByDB
		idx.propMeta = prev.propMeta
		idx.decodedCells = prev.decodedCells
		idx.viewVisStateCache = prev.viewVisStateCache
	}
	if !databasesChanged && !schemaByDBChanged {
		idx.viewFilterCache = prev.viewFilterCache
		idx.viewSortCache = prev.viewSortCache
		idx.viewVisCfgCache = prev.viewVisCfgCache
	}

	return idx
}

func (idx *workspaceIndex) getHiddenFolderByID(snap state.WorkspaceSnapshot) map[string]noteops.FolderInfo {
	if idx == nil || len(snap.HiddenFolders) == 0 {
		return nil
	}
	if idx.hiddenFolderByID != nil {
		return idx.hiddenFolderByID
	}
	m := make(map[string]noteops.FolderInfo, len(snap.HiddenFolders))
	for _, f := range snap.HiddenFolders {
		m[f.ID] = f
	}
	idx.hiddenFolderByID = m
	return m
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
	if idx == nil {
		return db.ParseSystemProps()
	}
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

// getPropValueMap is retained solely for legacy read-only callers outside the
// Collection view package paths without storing a duplicate workspace map on workspaceIndex.
func (idx *workspaceIndex) getPropValueMap(snap state.WorkspaceSnapshot) map[string]map[string]model.NotePropertyValue {
	return buildPropValueMap(snap)
}

func (idx *workspaceIndex) ensureDBIndex(snap state.WorkspaceSnapshot, dbID string) *dbCollectionIndex {
	cacheable := idx != nil &&
		idx.canReuseDBIdx &&
		snap.Version > 0 &&
		idx.version == snap.Version &&
		idx.includesHidden == snap.IncludesHidden
	if cacheable && idx.dbIndexes != nil {
		if d := idx.dbIndexes[dbID]; d != nil && d.matchesSnap(snap) {
			return d
		}
	}
	d := buildDBCollectionIndex(snap, dbID)
	if cacheable {
		if idx.dbIndexes == nil {
			idx.dbIndexes = make(map[string]*dbCollectionIndex, 4)
		}
		idx.dbIndexes[dbID] = d
	}
	return d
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

	cacheable := idx.canReuseDBIdx &&
		snap.Version > 0 &&
		idx.version == snap.Version &&
		idx.includesHidden == snap.IncludesHidden
	allDBs := make(map[string]*dbCollectionIndex, len(snap.Databases))
	missing := make(map[string]*dbCollectionIndex, len(snap.Databases))
	getOrCreateMissing := func(dbID string) *dbCollectionIndex {
		if _, ok := allDBs[dbID]; ok {
			return missing[dbID]
		}
		if cacheable && idx.dbIndexes != nil {
			if existing := idx.dbIndexes[dbID]; existing != nil && existing.matchesSnap(snap) {
				allDBs[dbID] = existing
				return nil
			}
		}
		d := newEmptyDBCollectionIndex(snap, dbID)
		allDBs[dbID] = d
		missing[dbID] = d
		return d
	}
	for _, db := range snap.Databases {
		if db.ID != "" {
			getOrCreateMissing(db.ID)
		}
	}
	for _, p := range snap.Properties {
		if p.DeletedAt != nil || p.ID == model.SysPropTagsID || p.DatabaseID == nil || *p.DatabaseID == "" {
			continue
		}
		if d := getOrCreateMissing(*p.DatabaseID); d != nil {
			d.props = append(d.props, p)
		}
	}
	for _, v := range snap.Views {
		if v.DeletedAt != nil || v.DatabaseID == nil || *v.DatabaseID == "" {
			continue
		}
		if d := getOrCreateMissing(*v.DatabaseID); d != nil {
			d.views = append(d.views, v)
		}
	}
	for _, n := range snap.Notes {
		if n.DeletedAt != nil || n.DatabaseID == nil || *n.DatabaseID == "" {
			continue
		}
		if d := getOrCreateMissing(*n.DatabaseID); d != nil {
			d.rows = append(d.rows, n)
		}
	}
	for _, t := range snap.Templates {
		if t.DeletedAt != nil || t.DatabaseID == nil || *t.DatabaseID == "" {
			continue
		}
		if d := getOrCreateMissing(*t.DatabaseID); d != nil {
			d.templates = append(d.templates, t)
		}
	}
	if len(missing) > 0 {
		noteToMissing := make(map[string]*dbCollectionIndex, len(snap.Notes))
		propToMissing := make(map[string]*dbCollectionIndex, len(snap.Properties))
		for _, d := range missing {
			finalizeDBCollectionIndex(d)
			for _, n := range d.rows {
				noteToMissing[n.ID] = d
			}
			for _, p := range d.props {
				propToMissing[p.ID] = d
			}
		}
		for _, pv := range snap.PropertyValues {
			if pv.DeletedAt != nil {
				continue
			}
			dn := noteToMissing[pv.NoteID]
			dp := propToMissing[pv.PropertyID]
			if dn != nil {
				dn.insertPropertyValue(pv)
			}
			if dp != nil && dp != dn {
				dp.insertPropertyValue(pv)
			}
		}
	}
	if cacheable {
		if idx.dbIndexes == nil {
			idx.dbIndexes = make(map[string]*dbCollectionIndex, len(allDBs))
		}
		for dbID, d := range allDBs {
			idx.dbIndexes[dbID] = d
		}
	}

	idx.propsByDB = make(map[string][]model.PropertyDefinition, len(allDBs))
	idx.viewsByDB = make(map[string][]model.View, len(allDBs))
	idx.rowsByDB = make(map[string][]noteops.NoteSummary, len(allDBs))
	idx.templatesByDB = make(map[string][]model.Template, len(allDBs))
	idx.defaultTplByDB = make(map[string]model.Template, len(allDBs))
	idx.propMeta = make(map[string]parsedPropMeta, len(snap.Properties))
	idx.decodedCells = make(map[string]map[string]decodedCellVal, len(snap.Notes))
	for dbID, d := range allDBs {
		if len(d.props) > 0 {
			idx.propsByDB[dbID] = d.props
			for pid, meta := range d.propMeta {
				if meta.HasOptions {
					idx.propMeta[pid] = meta
				}
			}
		}
		if len(d.views) > 0 {
			idx.viewsByDB[dbID] = d.views
		}
		if len(d.rows) > 0 {
			idx.rowsByDB[dbID] = d.rows
		}
		if len(d.templates) > 0 {
			idx.templatesByDB[dbID] = d.templates
		}
		if d.hasDefaultTpl {
			idx.defaultTplByDB[dbID] = d.defaultTpl
		}
		if d.useDense {
			for ri, n := range d.rows {
				base := ri * d.denseCols
				var rowMap map[string]decodedCellVal
				for pi, p := range d.props {
					dv := d.denseCells[base+pi]
					if !dv.HasValue {
						continue
					}
					if rowMap == nil {
						rowMap = make(map[string]decodedCellVal, min(len(d.props), 6))
						idx.decodedCells[n.ID] = rowMap
					}
					rowMap[p.ID] = dv
				}
			}
		} else {
			for noteID, rm := range d.sparseCells {
				idx.decodedCells[noteID] = rm
			}
		}
		for noteID, rm := range d.extraCells {
			dst := idx.decodedCells[noteID]
			if dst == nil {
				dst = make(map[string]decodedCellVal, len(rm))
				idx.decodedCells[noteID] = dst
			}
			maps.Copy(dst, rm)
		}
	}
}
