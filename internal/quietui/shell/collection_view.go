package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/quietui/editor"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

// --- Multi-Collection Pure-Value UI State (Zero Cross-Frame ui.Element References) ---

type collectionPropDraftOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Color string `json:"color"`
	Group string `json:"group,omitempty"`
}

type collectionViewState struct {
	activeDBID   string
	activeViewID string
	selectedRows map[string]bool

	// Editable in-page Collection H1 title state
	titleDBID            string
	collectionTitle      string
	lastSavedTitle       string
	focusCollectionTitle bool

	// Generic property filter (consumed by #14 + #15; active filter is inherited by "+ New")
	filterPropID string
	filterValue  string
	filterOpen   bool
	filterRect   ui.Rect
	filterStep   int // 0 = pick property, 1 = pick value

	// Properties visibility popover (persisted per-view in model.View.VisiblePropsJSON)
	propsMenuOpen bool
	propsMenuRect ui.Rect

	// Inline anchored New / Edit Property popover
	propEditorOpen       bool
	propEditorRect       ui.Rect
	propEditorDBID       string
	propEditorPropID     string // empty when creating a new property
	propEditorName       string
	propEditorType       string // text | number | select | multi_select | status | date | checkbox | url | email | phone | created_time | updated_time
	propEditorVisibility string // always_show | hide_when_empty | always_hide
	propEditorOpts       []collectionPropDraftOption
	propEditorNewOpt     string
	propEditorFocus      bool

	// Inline Table cell editing & Select / Status / Multi-select popovers
	editingRowID     string
	editingPropID    string // "__title__" for Title, or property ID
	editingText      string
	editingFocus     bool
	selectCellRow    string
	selectCellProp   string
	selectCellRect   ui.Rect
	selectNewOpt     string
	multiSelectRow   string
	multiSelectProp  string
	multiSelectRect  ui.Rect
	multiSelectQuery string
	multiSelectFocus bool

	// Side-Peek Drawer & Notion Record Layout / Property Visibility state
	peekNoteID            string
	peekTitle             string
	peekFocusTitle        bool
	peekContentJSON       json.RawMessage
	peekLoadedID          string
	rightDetailsOpen      bool
	showHiddenRecordProps bool
	recPropMenuOpen       bool
	recPropMenuDBID       string
	recPropMenuPropID     string
	recPropMenuRect       ui.Rect
	layoutMenuOpen        bool
	layoutMenuDBID        string
	layoutMenuRect        ui.Rect

	// Schema-agnostic Floating Batch Bar -> 2-step "Edit property" popover
	batchEditOpen     bool
	batchEditPropID   string // empty = Step 1 (pick property), non-empty = Step 2 (pick/enter value)
	batchEditValue    string
	batchEditMultiIDs []string
	batchEditRect     ui.Rect

	// Add View popover (#15)
	addViewOpen        bool
	addViewRect        ui.Rect
	addViewTargetDB    string
	addViewTargetBlock string

	// Board groupBy override per view (#15)
	groupByMenuOpen   bool
	groupByMenuRect   ui.Rect
	groupByTargetView string

	// Board "+ Add group" inline anchored popover (#21)
	boardAddGroupOpen  bool
	boardAddGroupRect  ui.Rect
	boardAddGroupDBID  string
	boardAddGroupView  string
	boardAddGroupName  string
	boardAddGroupFocus bool

	// Per-view interactive Table column resizing (#21)
	resizingViewID string
	resizingColKey string
	resizingStartX float32
	resizingStartW float32
	resizingLiveW  float32
	lastTableRect  map[string]ui.Rect

	// Per-embed independent active view ID (blockID -> viewID)
	embedActiveViews map[string]string
}

type boardCardDragPayload struct {
	NoteID string
	DBID   string
}

var (
	colStatesMu sync.Mutex
	colStates   = make(map[*App]*collectionViewState)
)

func (a *App) colState() *collectionViewState {
	colStatesMu.Lock()
	defer colStatesMu.Unlock()
	st, ok := colStates[a]
	if !ok {
		st = &collectionViewState{
			selectedRows:     make(map[string]bool),
			embedActiveViews: make(map[string]string),
			lastTableRect:    make(map[string]ui.Rect),
		}
		colStates[a] = st
	}
	if st.embedActiveViews == nil {
		st.embedActiveViews = make(map[string]string)
	}
	if st.lastTableRect == nil {
		st.lastTableRect = make(map[string]ui.Rect)
	}
	return st
}

// --- Collection Semantic Tag Colors & Property Type Metadata ---

var collectionSemanticPalette = []string{"blue", "green", "amber", "purple", "rose", "slate"}

func nextSemanticColor(cur string) string {
	for i, name := range collectionSemanticPalette {
		if name == cur {
			return collectionSemanticPalette[(i+1)%len(collectionSemanticPalette)]
		}
	}
	return collectionSemanticPalette[0]
}

func newOptionID() string {
	raw := strings.ReplaceAll(model.NewUUIDv7(), "-", "")
	if len(raw) >= 16 {
		return "opt_" + raw[len(raw)-12:]
	}
	return "opt_" + raw
}

type propTypeMeta struct {
	Key   string
	Label string
	Icon  string
}

var collectionPropTypes = []propTypeMeta{
	{Key: "text", Label: "Text", Icon: "type"},
	{Key: "number", Label: "Number", Icon: "hash"},
	{Key: "select", Label: "Select", Icon: "tag"},
	{Key: "multi_select", Label: "Multi-select", Icon: "tags"},
	{Key: "status", Label: "Status", Icon: "circle-dashed"},
	{Key: "date", Label: "Date", Icon: "calendar"},
	{Key: "checkbox", Label: "Checkbox", Icon: "square-check"},
	{Key: "url", Label: "URL", Icon: "link"},
	{Key: "email", Label: "Email", Icon: "mail"},
	{Key: "phone", Label: "Phone", Icon: "phone"},
	{Key: "created_time", Label: "Created time", Icon: "clock"},
	{Key: "updated_time", Label: "Last edited time", Icon: "history"},
}

func isOptionBasedPropType(t string) bool {
	return t == "select" || t == "multi_select" || t == "status"
}

func defaultStatusDraftOptions() []collectionPropDraftOption {
	return []collectionPropDraftOption{
		{ID: "opt_not_started", Label: "Not started", Color: "slate", Group: model.StatusGroupTodo},
		{ID: "opt_in_progress", Label: "In progress", Color: "blue", Group: model.StatusGroupInProgress},
		{ID: "opt_done", Label: "Done", Color: "green", Group: model.StatusGroupComplete},
	}
}

func inferStatusGroup(label string) string {
	l := strings.ToLower(strings.TrimSpace(label))
	switch {
	case strings.Contains(l, "done") || strings.Contains(l, "complete") || strings.Contains(l, "finish") || strings.Contains(l, "closed"):
		return model.StatusGroupComplete
	case strings.Contains(l, "not started") || strings.Contains(l, "todo") || strings.Contains(l, "to-do") || strings.Contains(l, "to do") || strings.Contains(l, "backlog"):
		return model.StatusGroupTodo
	default:
		return model.StatusGroupInProgress
	}
}

func effectiveStatusGroup(opt collectionPropDraftOption) string {
	switch strings.TrimSpace(opt.Group) {
	case model.StatusGroupTodo, model.StatusGroupInProgress, model.StatusGroupComplete:
		return strings.TrimSpace(opt.Group)
	default:
		return inferStatusGroup(opt.Label)
	}
}

func propTypeIcon(t string) string {
	for _, m := range collectionPropTypes {
		if m.Key == t {
			return m.Icon
		}
	}
	return "type"
}

func propTypeLabel(t string) string {
	for _, m := range collectionPropTypes {
		if m.Key == t {
			return m.Label
		}
	}
	return "Text"
}

func parsePropertyOptionsOrdered(cfgJSON string) []collectionPropDraftOption {
	raw := strings.TrimSpace(cfgJSON)
	if raw == "" || raw == "{}" {
		return nil
	}
	// First try array format: {"options": [{"id":...,"label":...,"color":...}]}
	var arrForm struct {
		Options []collectionPropDraftOption `json:"options"`
	}
	if err := json.Unmarshal([]byte(raw), &arrForm); err == nil && len(arrForm.Options) > 0 {
		for i := range arrForm.Options {
			if arrForm.Options[i].Color == "" {
				arrForm.Options[i].Color = collectionSemanticPalette[i%len(collectionSemanticPalette)]
			}
			if arrForm.Options[i].ID == "" {
				arrForm.Options[i].ID = "opt_" + strconv.Itoa(i+1)
			}
		}
		return arrForm.Options
	}
	// Fallback map format: {"options": {"id": {"id":...,"label":...,"color":...}}}
	var mapForm struct {
		Options map[string]collectionPropDraftOption `json:"options"`
	}
	if err := json.Unmarshal([]byte(raw), &mapForm); err == nil && len(mapForm.Options) > 0 {
		out := make([]collectionPropDraftOption, 0, len(mapForm.Options))
		for k, opt := range mapForm.Options {
			if opt.ID == "" {
				opt.ID = k
			}
			if opt.Label == "" {
				opt.Label = k
			}
			if opt.Color == "" {
				opt.Color = "slate"
			}
			out = append(out, opt)
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].Label < out[j].Label })
		return out
	}
	return nil
}

func parsePropertyRecordVisibility(cfgJSON string) string {
	raw := strings.TrimSpace(cfgJSON)
	if raw == "" || raw == "{}" {
		return model.PropVisibilityAlwaysShow
	}
	var obj struct {
		Visibility string `json:"visibility"`
	}
	if json.Unmarshal([]byte(raw), &obj) == nil {
		switch strings.TrimSpace(obj.Visibility) {
		case model.PropVisibilityHideWhenEmpty:
			return model.PropVisibilityHideWhenEmpty
		case model.PropVisibilityAlwaysHide:
			return model.PropVisibilityAlwaysHide
		case model.PropVisibilityAlwaysShow:
			return model.PropVisibilityAlwaysShow
		}
	}
	return model.PropVisibilityAlwaysShow
}

func normalizeRecordVisibility(v string) string {
	switch strings.TrimSpace(v) {
	case model.PropVisibilityHideWhenEmpty:
		return model.PropVisibilityHideWhenEmpty
	case model.PropVisibilityAlwaysHide:
		return model.PropVisibilityAlwaysHide
	default:
		return model.PropVisibilityAlwaysShow
	}
}

func encodePropertyConfig(opts []collectionPropDraftOption, visibility string, includeOptions bool) json.RawMessage {
	payload := make(map[string]any, 2)
	if includeOptions {
		if opts == nil {
			opts = []collectionPropDraftOption{}
		}
		payload["options"] = opts
	}
	vis := normalizeRecordVisibility(visibility)
	if vis != model.PropVisibilityAlwaysShow {
		payload["visibility"] = vis
	}
	if len(payload) == 0 {
		return json.RawMessage(`{}`)
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(b)
}

func encodePropertyOptionsConfig(opts []collectionPropDraftOption) json.RawMessage {
	return encodePropertyConfig(opts, model.PropVisibilityAlwaysShow, true)
}

func decodeMultiSelectIDs(valueJSON string) []string {
	raw := strings.TrimSpace(valueJSON)
	if raw == "" || raw == "null" {
		return nil
	}
	if strings.HasPrefix(raw, "[") {
		var ids []string
		if json.Unmarshal([]byte(raw), &ids) == nil {
			out := make([]string, 0, len(ids))
			seen := make(map[string]struct{}, len(ids))
			for _, id := range ids {
				id = strings.TrimSpace(id)
				if id == "" {
					continue
				}
				if _, dup := seen[id]; dup {
					continue
				}
				seen[id] = struct{}{}
				out = append(out, id)
			}
			return out
		}
	}
	if strings.HasPrefix(raw, "{") {
		var m map[string]struct {
			Present bool `json:"present"`
		}
		if json.Unmarshal([]byte(raw), &m) == nil {
			var ids []string
			for id, entry := range m {
				if entry.Present && strings.TrimSpace(id) != "" {
					ids = append(ids, strings.TrimSpace(id))
				}
			}
			sort.Strings(ids)
			return ids
		}
	}
	var single string
	if json.Unmarshal([]byte(raw), &single) == nil {
		if s := strings.TrimSpace(single); s != "" {
			return []string{s}
		}
	}
	return nil
}

func encodeMultiSelectJSON(ids []string) string {
	clean := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			continue
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		clean = append(clean, trimmed)
	}
	b, err := json.Marshal(clean)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func formatPropertyTimestamp(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	return formatDateTime(ms)
}

func placeholderForPropType(propType string) string {
	switch propType {
	case "number":
		return "0"
	case "date":
		return "YYYY-MM-DD"
	case "url":
		return "https://…"
	case "email":
		return "name@example.com"
	case "phone":
		return "+1 (555) 000-0000"
	default:
		return "Enter text…"
	}
}

func normalizeOpenableURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "://") || strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "tel:") {
		return trimmed
	}
	return "https://" + trimmed
}

func editableBatchProps(props []model.PropertyDefinition) []model.PropertyDefinition {
	var out []model.PropertyDefinition
	for _, p := range props {
		if model.IsComputedTimestampPropType(p.Type) {
			continue
		}
		out = append(out, p)
	}
	return out
}

func isPropertyVisibleOnRecord(prop model.PropertyDefinition, rowVals map[string]model.NotePropertyValue) bool {
	vis := parsePropertyRecordVisibility(prop.ConfigJSON)
	switch vis {
	case model.PropVisibilityAlwaysHide:
		return false
	case model.PropVisibilityHideWhenEmpty:
		switch prop.Type {
		case "created_time", "updated_time":
			return true
		case "multi_select":
			return len(decodeMultiSelectIDs(rowVals[prop.ID].ValueJSON)) > 0
		case "checkbox":
			_, b := decodeCellRawValue(prop.Type, rowVals[prop.ID].ValueJSON)
			return b
		default:
			txt, _ := decodeCellRawValue(prop.Type, rowVals[prop.ID].ValueJSON)
			return strings.TrimSpace(txt) != ""
		}
	default:
		return true
	}
}

func decodeCellRawValue(propType, valueJSON string) (textVal string, boolVal bool) {
	raw := strings.TrimSpace(valueJSON)
	if raw == "" || raw == "null" {
		return "", false
	}
	switch propType {
	case "checkbox":
		var b bool
		if json.Unmarshal([]byte(raw), &b) == nil {
			return "", b
		}
		return "", raw == "true" || raw == "1"
	case "number":
		var f float64
		if json.Unmarshal([]byte(raw), &f) == nil {
			return strconv.FormatFloat(f, 'f', -1, 64), false
		}
		var s string
		if json.Unmarshal([]byte(raw), &s) == nil {
			return s, false
		}
		return raw, false
	default:
		var s string
		if json.Unmarshal([]byte(raw), &s) == nil {
			return s, false
		}
		return raw, false
	}
}

func encodeCellValueJSON(propType, rawInput string, boolVal bool) string {
	switch propType {
	case "checkbox":
		if boolVal {
			return "true"
		}
		return "false"
	case "number":
		trimmed := strings.TrimSpace(rawInput)
		if trimmed == "" {
			return "null"
		}
		if f, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return strconv.FormatFloat(f, 'f', -1, 64)
		}
		b, _ := json.Marshal(trimmed)
		return string(b)
	default:
		b, _ := json.Marshal(strings.TrimSpace(rawInput))
		return string(b)
	}
}

// --- Public App Collection Actions ---

func (a *App) createInstantCollectionAndOpen(folderID *string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	a.flushActiveWork()
	var cleanFolderID *string
	if folderID != nil && strings.TrimSpace(*folderID) != "" {
		id := strings.TrimSpace(*folderID)
		cleanFolderID = &id
	}
	contentOn := true
	created, err := ops.CreateDatabase(context.Background(), noteops.CreateDatabaseInput{
		Name:           "Untitled",
		FolderID:       cleanFolderID,
		Template:       "instant",
		ContentEnabled: &contentOn,
	})
	if err != nil {
		a.ToastError("Failed to create collection", err.Error())
		return
	}
	if cleanFolderID != nil && *cleanFolderID != "" {
		a.folderOpen[*cleanFolderID] = true
	}
	_ = a.st.Refresh(context.Background())
	if created != nil {
		cs := a.colState()
		cs.activeDBID = created.ID
		cs.activeViewID = ""
		clear(cs.selectedRows)
		cs.filterPropID = ""
		cs.filterValue = ""
		cs.peekNoteID = ""
		cs.peekLoadedID = ""
		cs.titleDBID = created.ID
		cs.collectionTitle = ""
		cs.lastSavedTitle = created.Name
		cs.focusCollectionTitle = true
		a.OpenCollection(created.ID)
	}
}

// RenameCollection renames a Collection by ID.
func (a *App) RenameCollection(dbID, newName string) {
	ops := a.st.NoteOps()
	name := strings.TrimSpace(newName)
	if ops == nil || strings.TrimSpace(dbID) == "" || name == "" {
		return
	}
	if _, err := ops.UpdateCollection(context.Background(), dbID, noteops.UpdateDatabaseInput{Name: &name}); err != nil {
		a.ToastError("Failed to rename collection", err.Error())
		return
	}
	cs := a.colState()
	if cs.titleDBID == dbID {
		cs.lastSavedTitle = name
		if name == "Untitled" {
			cs.collectionTitle = ""
		} else {
			cs.collectionTitle = name
		}
	}
	_ = a.st.Refresh(context.Background())
}

// MoveCollectionToFolder moves a Collection into folderID (nil moves to workspace root).
func (a *App) MoveCollectionToFolder(dbID string, folderID *string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(dbID) == "" {
		return
	}
	if _, err := ops.UpdateDatabaseByID(context.Background(), dbID, noteops.UpdateDatabaseInput{
		FolderID:    folderID,
		HasFolderID: true,
	}); err != nil {
		a.ToastError("Failed to move collection", err.Error())
		return
	}
	if folderID != nil && *folderID != "" {
		a.folderOpen[*folderID] = true
	}
	_ = a.st.Refresh(context.Background())
	a.ToastSuccess("Collection moved")
}

// DeleteCollection soft-deletes a Collection by ID and navigates Home if currently viewing it.
func (a *App) DeleteCollection(dbID string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(dbID) == "" {
		return
	}
	if _, err := ops.DeleteDatabaseByID(context.Background(), dbID, false); err != nil {
		a.ToastError("Failed to move collection to Trash", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	if cur := a.CurrentTarget(); cur.Kind == state.NavDatabase && cur.ID == dbID {
		a.OpenHome()
	}
	a.ToastSuccess("Collection moved to Trash")
}

func (a *App) closeCollectionPopovers() bool {
	cs := a.colState()
	closed := false
	if cs.propsMenuOpen {
		cs.propsMenuOpen = false
		closed = true
	}
	if cs.recPropMenuOpen {
		cs.recPropMenuOpen = false
		cs.recPropMenuPropID = ""
		closed = true
	}
	if cs.layoutMenuOpen {
		cs.layoutMenuOpen = false
		closed = true
	}
	if cs.propEditorOpen {
		cs.propEditorOpen = false
		closed = true
	}
	if cs.selectCellRow != "" {
		cs.selectCellRow = ""
		cs.selectCellProp = ""
		cs.selectNewOpt = ""
		closed = true
	}
	if cs.multiSelectRow != "" {
		cs.multiSelectRow = ""
		cs.multiSelectProp = ""
		cs.multiSelectQuery = ""
		cs.multiSelectFocus = false
		closed = true
	}
	if cs.batchEditOpen {
		cs.batchEditOpen = false
		cs.batchEditPropID = ""
		cs.batchEditMultiIDs = nil
		closed = true
	}
	if cs.filterOpen {
		cs.filterOpen = false
		cs.filterStep = 0
		closed = true
	}
	if cs.addViewOpen {
		cs.addViewOpen = false
		closed = true
	}
	if cs.groupByMenuOpen {
		cs.groupByMenuOpen = false
		closed = true
	}
	if cs.boardAddGroupOpen {
		cs.boardAddGroupOpen = false
		closed = true
	}
	return closed
}

func (a *App) closeCollectionDialogsOrPeek() bool {
	cs := a.colState()
	if cs.peekNoteID != "" {
		a.flushPeekNote()
		cs.peekNoteID = ""
		cs.peekLoadedID = ""
		return true
	}
	return false
}

// --- Per-View Property Visibility & Column Width Config (Persisted on model.View.VisiblePropsJSON) ---

const (
	viewSysPropTitle   = "__title__"
	viewSysPropEdited  = "__edited__"
	viewSysPropCreated = "__created__"
)

type viewVisiblePropsConfig struct {
	Hidden       []string           `json:"hidden,omitempty"`
	Shown        []string           `json:"shown,omitempty"`
	ColumnWidths map[string]float32 `json:"columnWidths,omitempty"`
}

func defaultCollectionColumnWidth(colKey, propType string) float32 {
	switch colKey {
	case viewSysPropTitle:
		return 300
	case viewSysPropEdited, viewSysPropCreated:
		return 132
	default:
		switch propType {
		case "checkbox":
			return 120
		case "multi_select":
			return 184
		case "created_time", "updated_time":
			return 148
		default:
			return 160
		}
	}
}

func clampCollectionColumnWidth(colKey, propType string, w float32) float32 {
	if w <= 0 {
		return defaultCollectionColumnWidth(colKey, propType)
	}
	switch colKey {
	case viewSysPropTitle:
		return min(max(w, 180), 680)
	case viewSysPropEdited, viewSysPropCreated:
		return min(max(w, 100), 320)
	default:
		return min(max(w, 100), 520)
	}
}

func parseViewVisiblePropsConfig(rawJSON string) viewVisiblePropsConfig {
	raw := strings.TrimSpace(rawJSON)
	if !strings.HasPrefix(raw, "{") {
		return viewVisiblePropsConfig{}
	}
	var cfg viewVisiblePropsConfig
	if json.Unmarshal([]byte(raw), &cfg) != nil {
		return viewVisiblePropsConfig{}
	}
	return cfg
}

func resolveCollectionColumnWidth(
	cs *collectionViewState,
	view model.View,
	colWidths map[string]float32,
	colKey string,
	propType string,
) float32 {
	if cs != nil && view.ID != "" && cs.resizingViewID == view.ID && cs.resizingColKey == colKey {
		return clampCollectionColumnWidth(colKey, propType, cs.resizingLiveW)
	}
	if w, ok := colWidths[colKey]; ok && w > 0 {
		return clampCollectionColumnWidth(colKey, propType, w)
	}
	return defaultCollectionColumnWidth(colKey, propType)
}

func isSelectLikePropType(t string) bool {
	return t == "select" || t == "status"
}

func parseViewVisibleState(
	view model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
) (visibleProps []model.PropertyDefinition, hiddenSet map[string]bool, showEdited bool, showCreated bool) {
	hiddenSet = make(map[string]bool)
	showEdited = sysProps.Edited
	showCreated = sysProps.Created

	raw := strings.TrimSpace(view.VisiblePropsJSON)
	if raw == "" || raw == "[]" || raw == "{}" || raw == "null" {
		visibleProps = append(visibleProps, allProps...)
		return visibleProps, hiddenSet, showEdited, showCreated
	}

	if strings.HasPrefix(raw, "{") {
		var cfg viewVisiblePropsConfig
		if json.Unmarshal([]byte(raw), &cfg) == nil {
			for _, id := range cfg.Hidden {
				hiddenSet[id] = true
			}
			shownSet := make(map[string]bool, len(cfg.Shown))
			for _, id := range cfg.Shown {
				shownSet[id] = true
			}
			for _, p := range allProps {
				if !hiddenSet[p.ID] {
					visibleProps = append(visibleProps, p)
				}
			}
			if hiddenSet[viewSysPropEdited] {
				showEdited = false
			} else if shownSet[viewSysPropEdited] {
				showEdited = true
			}
			if hiddenSet[viewSysPropCreated] {
				showCreated = false
			} else if shownSet[viewSysPropCreated] {
				showCreated = true
			}
			return visibleProps, hiddenSet, showEdited, showCreated
		}
	}

	if strings.HasPrefix(raw, "[") {
		var legacyIDs []string
		if json.Unmarshal([]byte(raw), &legacyIDs) == nil {
			if len(legacyIDs) == 0 {
				visibleProps = append(visibleProps, allProps...)
				return visibleProps, hiddenSet, showEdited, showCreated
			}
			allow := make(map[string]bool, len(legacyIDs))
			for _, id := range legacyIDs {
				allow[id] = true
			}
			for _, p := range allProps {
				if allow[p.ID] {
					visibleProps = append(visibleProps, p)
				} else {
					hiddenSet[p.ID] = true
				}
			}
			showEdited = allow[viewSysPropEdited]
			showCreated = allow[viewSysPropCreated]
			return visibleProps, hiddenSet, showEdited, showCreated
		}
	}

	visibleProps = append(visibleProps, allProps...)
	return visibleProps, hiddenSet, showEdited, showCreated
}

func buildViewVisiblePropsCfg(
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	hiddenSet map[string]bool,
	showEdited bool,
	showCreated bool,
	colWidths map[string]float32,
) json.RawMessage {
	var cfg viewVisiblePropsConfig
	for _, p := range allProps {
		if hiddenSet[p.ID] {
			cfg.Hidden = append(cfg.Hidden, p.ID)
		}
	}
	if !showEdited && sysProps.Edited {
		cfg.Hidden = append(cfg.Hidden, viewSysPropEdited)
	} else if showEdited && !sysProps.Edited {
		cfg.Shown = append(cfg.Shown, viewSysPropEdited)
	}
	if !showCreated && sysProps.Created {
		cfg.Hidden = append(cfg.Hidden, viewSysPropCreated)
	} else if showCreated && !sysProps.Created {
		cfg.Shown = append(cfg.Shown, viewSysPropCreated)
	}
	if len(colWidths) > 0 {
		cfg.ColumnWidths = make(map[string]float32, len(colWidths))
		for k, v := range colWidths {
			if v > 0 {
				cfg.ColumnWidths[k] = float32(math.Round(float64(v)))
			}
		}
	}
	if len(cfg.Hidden) == 0 && len(cfg.Shown) == 0 && len(cfg.ColumnWidths) == 0 {
		return json.RawMessage(`[]`)
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return json.RawMessage(`[]`)
	}
	return json.RawMessage(b)
}

func (a *App) saveViewVisiblePropsJSON(db model.Database, view model.View, rawJSON json.RawMessage) {
	ops := a.st.NoteOps()
	if ops == nil || view.ID == "" {
		return
	}
	if view.ID == "default-table" || strings.HasPrefix(view.ID, "embed-default-") {
		dbCopy := db.ID
		created, err := ops.CreateView(context.Background(), noteops.CreateViewInput{
			DatabaseID:       &dbCopy,
			Name:             "Table",
			ViewType:         "table",
			VisiblePropsJSON: rawJSON,
		})
		if err != nil {
			a.ToastError("Failed to update view properties", err.Error())
			return
		}
		if created != nil {
			if blockID, ok := strings.CutPrefix(view.ID, "embed-default-"); ok && blockID != "" {
				a.colState().embedActiveViews[blockID] = created.ID
			} else {
				a.colState().activeViewID = created.ID
			}
		}
	} else {
		if _, err := ops.UpdateViewVisibleProps(context.Background(), view.ID, rawJSON); err != nil {
			a.ToastError("Failed to update view properties", err.Error())
			return
		}
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) toggleViewPropertyVisibility(
	db model.Database,
	view model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	propKey string,
) {
	if a.st.NoteOps() == nil || view.ID == "" {
		return
	}
	_, hiddenSet, showEdited, showCreated := parseViewVisibleState(view, sysProps, allProps)
	existingCfg := parseViewVisiblePropsConfig(view.VisiblePropsJSON)
	switch propKey {
	case viewSysPropEdited:
		showEdited = !showEdited
	case viewSysPropCreated:
		showCreated = !showCreated
	default:
		if hiddenSet[propKey] {
			delete(hiddenSet, propKey)
		} else {
			hiddenSet[propKey] = true
		}
	}
	rawJSON := buildViewVisiblePropsCfg(sysProps, allProps, hiddenSet, showEdited, showCreated, existingCfg.ColumnWidths)
	a.saveViewVisiblePropsJSON(db, view, rawJSON)
}

func (a *App) persistViewColumnWidth(
	db model.Database,
	view model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	colKey string,
	propType string,
	width float32,
) {
	if a.st.NoteOps() == nil || view.ID == "" || colKey == "" {
		return
	}
	_, hiddenSet, showEdited, showCreated := parseViewVisibleState(view, sysProps, allProps)
	existingCfg := parseViewVisiblePropsConfig(view.VisiblePropsJSON)
	widths := make(map[string]float32, len(existingCfg.ColumnWidths)+1)
	for k, v := range existingCfg.ColumnWidths {
		if v > 0 {
			widths[k] = v
		}
	}
	widths[colKey] = clampCollectionColumnWidth(colKey, propType, width)
	rawJSON := buildViewVisiblePropsCfg(sysProps, allProps, hiddenSet, showEdited, showCreated, widths)
	a.saveViewVisiblePropsJSON(db, view, rawJSON)
}

// --- Data Query Helpers for Active Collection ---

func collectionPropsForDB(snap state.WorkspaceSnapshot, dbID string) []model.PropertyDefinition {
	var out []model.PropertyDefinition
	for _, p := range snap.Properties {
		if p.DeletedAt != nil || p.ID == model.SysPropTagsID {
			continue
		}
		if p.DatabaseID != nil && *p.DatabaseID == dbID {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

func collectionViewsForDB(snap state.WorkspaceSnapshot, dbID string) []model.View {
	var out []model.View
	for _, v := range snap.Views {
		if v.DeletedAt != nil {
			continue
		}
		if v.DatabaseID != nil && *v.DatabaseID == dbID {
			out = append(out, v)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

func collectionRowsForDB(snap state.WorkspaceSnapshot, dbID string) []noteops.NoteSummary {
	var out []noteops.NoteSummary
	for _, n := range snap.Notes {
		if n.DeletedAt != nil {
			continue
		}
		if n.DatabaseID != nil && *n.DatabaseID == dbID {
			out = append(out, n)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	return out
}

func buildPropValueMap(snap state.WorkspaceSnapshot) map[string]map[string]model.NotePropertyValue {
	res := make(map[string]map[string]model.NotePropertyValue)
	for _, pv := range snap.PropertyValues {
		if pv.DeletedAt != nil {
			continue
		}
		m, ok := res[pv.NoteID]
		if !ok {
			m = make(map[string]model.NotePropertyValue)
			res[pv.NoteID] = m
		}
		m[pv.PropertyID] = pv
	}
	return res
}

func filterCollectionRows(
	rows []noteops.NoteSummary,
	props []model.PropertyDefinition,
	valMap map[string]map[string]model.NotePropertyValue,
	filterPropID, filterVal string,
) []noteops.NoteSummary {
	if filterPropID == "" || filterVal == "" {
		return rows
	}
	var prop *model.PropertyDefinition
	for i := range props {
		if props[i].ID == filterPropID {
			prop = &props[i]
			break
		}
	}
	if prop == nil {
		return rows
	}
	var out []noteops.NoteSummary
	for _, r := range rows {
		pv := valMap[r.ID][filterPropID]
		txt, b := decodeCellRawValue(prop.Type, pv.ValueJSON)
		switch prop.Type {
		case "checkbox":
			if (filterVal == "true" && b) || (filterVal == "false" && !b) {
				out = append(out, r)
			}
		case "multi_select":
			ids := decodeMultiSelectIDs(pv.ValueJSON)
			if slices.Contains(ids, filterVal) {
				out = append(out, r)
			}
		default:
			if txt == filterVal {
				out = append(out, r)
			}
		}
	}
	return out
}

// renderCreateCollectionDialog is a no-op stub retained for dialogs.go compatibility;
// Collection creation is instant and zero-modal (#18).
func (a *App) renderCreateCollectionDialog(*ui.Context, state.WorkspaceSnapshot) {}

// --- Main Collection View (RouteCollection) ---

func (a *App) renderCollectionView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	dbID string,
) {
	db, found := a.st.FindDatabase(dbID)
	if !found {
		ui.Column(c).Fill().Center().Gap(10).Background(design.ColorSurfaceCanvas()).Children(func() {
			design.Icon(c, "layers", 28, design.ColorMutedForeground())
			ui.Text(c, "Collection not found").Font(theme.UIFamily()).FontSize(design.TextSM).FontWeight(500).TextColor(design.ColorForeground())
			design.OutlineButton("col-missing-home").Size(design.ButtonSm).Label("Back to Home").OnClick(func() { a.OpenHome() }).Render(c)
		})
		return
	}

	cs := a.colState()
	if cs.activeDBID != db.ID {
		cs.activeDBID = db.ID
		cs.activeViewID = ""
		clear(cs.selectedRows)
		cs.filterPropID = ""
		cs.filterValue = ""
		cs.peekNoteID = ""
		cs.peekLoadedID = ""
		a.closeCollectionPopovers()
	}

	sysProps := db.ParseSystemProps()
	props := collectionPropsForDB(snap, db.ID)
	views := collectionViewsForDB(snap, db.ID)
	allRows := collectionRowsForDB(snap, db.ID)
	valMap := buildPropValueMap(snap)

	// Resolve active view (always has at least 1 default Table view).
	var activeView model.View
	if len(views) > 0 {
		activeView = views[0]
		for _, v := range views {
			if v.ID == cs.activeViewID {
				activeView = v
				break
			}
		}
		cs.activeViewID = activeView.ID
	} else {
		activeView = model.View{ID: "default-table", Name: "Table", ViewType: "table"}
	}

	rows := filterCollectionRows(allRows, props, valMap, cs.filterPropID, cs.filterValue)

	// Prune stale selections.
	if len(cs.selectedRows) > 0 {
		present := make(map[string]struct{}, len(allRows))
		for _, r := range allRows {
			present[r.ID] = struct{}{}
		}
		for id := range cs.selectedRows {
			if _, ok := present[id]; !ok {
				delete(cs.selectedRows, id)
			}
		}
	}

	// Resolve per-view visible custom properties & system columns from activeView.VisiblePropsJSON.
	visibleProps, _, showEdited, showCreated := parseViewVisibleState(activeView, sysProps, props)

	ui.Box(c).Key("quiet-collection-root-" + db.ID).Fill().Children(func() {
		// Primary Collection surface
		mainCol := ui.Column(c).Fill()
		mainCol.Children(func() {
			// 1. Editable H1 Title + Flush Notion View Bar (Tabs + Filter + Properties + "+ New")
			a.renderCollectionHeaderAndToolbar(c, snap, db, views, activeView, props, len(allRows))

			// 2. Active Filter Chip (when filtering)
			if cs.filterPropID != "" && cs.filterValue != "" {
				a.renderCollectionActiveFilterChip(c, props)
			}

			// 3. Body (Flush full-width Table even when 0 records, or Board / Gallery)
			sc := ui.Scroll(c).Key("col-scroll-" + db.ID).Grow(1).Shrink(1).MinHeight(0).FillWidth()
			design.ApplyScrollbar(sc, 0)
			sc.Children(func() {
				bottomPad := float32(48)
				if len(cs.selectedRows) > 0 {
					bottomPad = 92
				}
				ui.Column(c).FillWidth().Padding(0, 28, bottomPad, 28).Children(func() {
					switch activeView.ViewType {
					case "board":
						a.renderCollectionBoardPlaceholderOrView(c, snap, db, activeView, props, visibleProps, showEdited, rows, valMap)
					case "gallery":
						if len(allRows) == 0 {
							a.renderCollectionEmptyState(c, db, props)
							return
						}
						a.renderCollectionGalleryPlaceholderOrView(c, snap, db, sysProps, props, visibleProps, showEdited, rows, valMap)
					default:
						a.renderCollectionTable(c, snap, prefs, db, activeView, sysProps, showEdited, showCreated, props, visibleProps, rows, len(allRows), valMap, false)
					}
				})
			})
		})

		// Floating Notion-Style Side-Peek Overlay Drawer
		if cs.peekNoteID != "" {
			a.renderCollectionSidePeek(c, snap, prefs, db, sysProps, props, valMap)
		}

		// Schema-agnostic Floating Batch Bar (bottom centered)
		if len(cs.selectedRows) > 0 {
			a.renderCollectionBatchBar(c, db, props)
		}
	})

	// Floating Anchored Popovers for Collection (Zero heavy blocking modals!)
	a.renderCollectionPropsPopover(c, db, activeView, sysProps, props)
	a.renderCollectionFilterPopover(c, props)
	a.renderAddViewPopover(c, db)
	a.renderBoardGroupByPopover(c, db, views, props)
	a.renderBoardAddGroupPopover(c, db, views, props)
	a.renderPropertyEditorPopover(c, db)
	a.renderSelectCellPopover(c, db, props, valMap)
	a.renderMultiSelectCellPopover(c, db, props, valMap)
	a.renderBatchEditPropertyPopover(c, db, props)
	a.renderRecordPropVisibilityPopover(c, db, props)
	a.renderRecordLayoutPopover(c, db)
}

func (a *App) renderCollectionHeaderAndToolbar(
	c *ui.Context,
	_ state.WorkspaceSnapshot,
	db model.Database,
	views []model.View,
	activeView model.View,
	props []model.PropertyDefinition,
	totalCount int,
) {
	cs := a.colState()
	dbName := strings.TrimSpace(db.Name)
	if dbName == "" {
		dbName = "Untitled"
	}
	if cs.titleDBID != db.ID {
		cs.titleDBID = db.ID
		cs.lastSavedTitle = dbName
		if dbName == "Untitled" {
			cs.collectionTitle = ""
		} else {
			cs.collectionTitle = dbName
		}
	} else if dbName != cs.lastSavedTitle {
		cs.lastSavedTitle = dbName
		if dbName == "Untitled" {
			cs.collectionTitle = ""
		} else {
			cs.collectionTitle = dbName
		}
	}

	persistTitle := func(trimInput bool) {
		ops := a.st.NoteOps()
		if ops == nil {
			return
		}
		desired := strings.TrimSpace(cs.collectionTitle)
		if trimInput {
			cs.collectionTitle = desired
		}
		if desired == "" {
			desired = "Untitled"
		}
		if desired == cs.lastSavedTitle && desired == dbName {
			return
		}
		cs.lastSavedTitle = desired
		if _, err := ops.UpdateCollection(context.Background(), db.ID, noteops.UpdateDatabaseInput{Name: &desired}); err != nil {
			a.ToastError("Failed to rename collection", err.Error())
			return
		}
		_ = a.st.Refresh(context.Background())
	}

	_ = totalCount
	ui.Column(c).FillWidth().Padding(14, 28, 0, 28).Gap(10).Shrink(0).Children(func() {
		// Clean borderless Notion-style in-page H1 title input
		prevTitle := cs.collectionTitle
		titleInp := ui.TextInputBase(c.Key("col-h1-title-"+db.ID), &cs.collectionTitle).
			Label("Collection title").
			FillWidth().
			Font(theme.UIFamily()).
			FontSize(28).
			FontWeight(700).
			TextColor(design.ColorForeground()).
			Placeholder("Untitled").
			PlaceholderColor(theme.BlockPlaceholder()).
			CaretColor(theme.Caret()).
			SelectionColor(theme.Selection()).
			FocusRing(false)
		if cs.focusCollectionTitle {
			titleInp.Focus()
			cs.focusCollectionTitle = false
		}
		if titleInp.Submitted() || titleInp.FocusLeft() {
			persistTitle(true)
		} else if cs.collectionTitle != prevTitle {
			persistTitle(false)
		}

		// Clean horizontal View Bar with 1px bottom hairline (Zero "+ Collection" button inside active Collection!)
		isGlass := theme.IsGlassSurface()
		tabR := design.SurfaceRadiusControl()
		newBtnR := design.SurfaceRadiusControl()
		if isGlass {
			newBtnR = design.RadiusPill
		}

		ui.Row(c).
			Key("col-view-toolbar-"+db.ID).
			FillWidth().
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Padding(0, 0, 6, 0).
			BorderWidth(0, 0, 1, 0).
			BorderColor(design.ColorSurfaceRim()).
			Children(func() {
				// Left: View Tabs + "+" Add View button
				ui.Row(c).Key("col-vtabs-track").Gap(2).AlignItems(ui.Center).Children(func() {
					if len(views) == 0 {
						views = []model.View{activeView}
					}
					canRemove := len(views) > 1
					for _, v := range views {
						vw := v
						active := vw.ID == activeView.ID
						icon := viewTypeIcon(vw.ViewType)
						tabWrap := ui.Row(c).Key("col-vtab-wrap-"+vw.ID).
							Height(28).
							Padding(0, 6, 0, 10).
							AlignItems(ui.Center).
							Gap(4).
							Radius(tabR)
						tabHovered := tabWrap.Hovered()
						if active || tabHovered {
							tabWrap.Background(design.ColorWashHover())
						}
						tabWrap.Children(func() {
							fg := design.ColorMutedForeground()
							weight := 400
							if active {
								fg = design.ColorForeground()
								weight = 600
							} else if tabHovered {
								fg = design.ColorForeground()
							}
							tBtn := ui.ButtonBase(c.Key("col-vtab-" + vw.ID)).
								Label(vw.Name).
								FillHeight().
								Row().Gap(5).AlignItems(ui.Center).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								OnClick(func() {
									cs.activeViewID = vw.ID
									a.st.Invalidate()
								})
							tBtn.Children(func() {
								design.Icon(c, icon, 13, fg)
								ui.Text(c, vw.Name).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FontWeight(weight).
									TextColor(fg)
							})
							if canRemove && (tabHovered || active) {
								rmBtn := ui.ButtonBase(c.Key("col-rm-view-" + vw.ID)).
									Label("Remove view: " + vw.Name).
									Tooltip("Remove view").
									Size(16, 16).
									Radius(design.RadiusPill).
									Center().
									FocusRing(false).
									Cursor(ui.CursorPointer).
									OnClick(func() {
										a.deleteCollectionView(vw.ID)
									})
								if rmBtn.Hovered() {
									rmBtn.Background(design.ColorWashActive())
								}
								rmBtn.Children(func() {
									design.Icon(c, "x", 10, design.ColorMutedForeground())
								})
							} else {
								ui.Box(c).Width(4)
							}
						})
					}

					var addViewBtn ui.Element
					addViewBtn = design.GhostButton("col-add-view-btn").
						Size(design.ButtonXs).
						Width(26).Height(26).Radius(tabR).
						Icon("plus").
						Tooltip("Add view").
						Selected(cs.addViewOpen && cs.addViewTargetBlock == "").
						OnClick(func() {
							was := cs.addViewOpen && cs.addViewTargetBlock == ""
							a.closeCollectionPopovers()
							if !was {
								cs.addViewOpen = true
								cs.addViewTargetDB = db.ID
								cs.addViewTargetBlock = ""
								cs.addViewRect = addViewBtn.Bounds()
							}
						}).
						Render(c).
						Label("Add view")
				})

				// Right: Filter, Properties, and "+ New" accent pill button
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					var filterBtn ui.Element
					filterBtn = design.GhostButton("col-filter-btn").
						Size(design.ButtonXs).
						Icon("list-filter").
						Label("Filter").
						Selected(cs.filterOpen || cs.filterPropID != "").
						Tooltip("Filter").
						OnClick(func() {
							was := cs.filterOpen
							a.closeCollectionPopovers()
							if !was {
								cs.filterOpen = true
								cs.filterStep = 0
								cs.filterRect = filterBtn.Bounds()
							}
						}).
						Render(c).
						Label("Filter")

					var propsBtn ui.Element
					propsBtn = design.GhostButton("col-props-btn").
						Size(design.ButtonXs).
						Icon("eye").
						Label("Properties").
						Selected(cs.propsMenuOpen).
						Tooltip("Properties").
						OnClick(func() {
							was := cs.propsMenuOpen
							a.closeCollectionPopovers()
							if !was {
								cs.propsMenuOpen = true
								cs.propsMenuRect = propsBtn.Bounds()
							}
						}).
						Render(c).
						Label("Properties")

					design.AccentButton("col-new-record-btn").
						Size(design.ButtonSm).
						Radius(newBtnR).
						Icon("plus").
						Label("New").
						OnClick(func() {
							a.createCollectionRecordAndPeek(db.ID, props, cs.filterPropID, cs.filterValue)
						}).
						Render(c).
						Label("New")
				})
			})
	})
}

func (a *App) renderCollectionActiveFilterChip(c *ui.Context, props []model.PropertyDefinition) {
	cs := a.colState()
	propName := "Property"
	valLabel := cs.filterValue
	for _, p := range props {
		if p.ID == cs.filterPropID {
			propName = p.Name
			if isOptionBasedPropType(p.Type) {
				for _, opt := range parsePropertyOptionsOrdered(p.ConfigJSON) {
					if opt.ID == cs.filterValue || opt.Label == cs.filterValue {
						valLabel = opt.Label
						break
					}
				}
			} else if p.Type == "checkbox" {
				if cs.filterValue == "true" {
					valLabel = "Checked"
				} else {
					valLabel = "Unchecked"
				}
			}
			break
		}
	}
	ui.Row(c).FillWidth().Padding(8, 28, 2, 28).Children(func() {
		chip := ui.Row(c).
			Padding(3, 8, 3, 10).
			Gap(6).
			Radius(design.RadiusPill).
			Background(design.ColorWashActive()).
			Border(1, design.Alpha(design.ColorBrandAccent(), 0.35)).
			AlignItems(ui.Center)
		chip.Children(func() {
			design.Icon(c, "list-filter", 12, design.ColorBrandAccent())
			ui.Text(c, fmt.Sprintf("%s: %s", propName, valLabel)).
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				FontWeight(500).
				TextColor(design.ColorBrandAccent()).
				SingleLine()
			design.GhostButton("col-clear-filter").
				Size(design.ButtonXs).
				Width(18).Height(18).PaddingX(0).
				Icon("x").
				Tooltip("Clear filter").
				OnClick(func() {
					cs.filterPropID = ""
					cs.filterValue = ""
					a.st.Invalidate()
				}).
				Render(c).
				Label("Clear filter")
		})
	})
}

func (a *App) renderCollectionEmptyState(c *ui.Context, db model.Database, props []model.PropertyDefinition) {
	cs := a.colState()
	ui.Column(c).FillWidth().Padding(48, 24).Center().Gap(10).Children(func() {
		design.Icon(c, "layers", 28, design.ColorMutedForeground())
		ui.Text(c, "No records yet").Font(theme.UIFamily()).FontSize(design.TextSM).FontWeight(600).TextColor(design.ColorForeground())
		design.MutedLabel(c, "Create your first record and add custom properties anytime.")
		design.AccentButton("col-empty-new").
			Size(design.ButtonSm).
			Icon("plus").
			Label("New record").
			OnClick(func() {
				a.createCollectionRecordAndPeek(db.ID, props, cs.filterPropID, cs.filterValue)
			}).
			Render(c)
	})
}

// --- Flush Full-Width Resizable Notion Table (100% width even with 0 properties, per-view column widths) ---

func (a *App) renderColumnResizeHandle(
	c *ui.Context,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	colKey string,
	colLabel string,
	propType string,
	curW float32,
	showAffordance bool,
) {
	cs := a.colState()
	handle := ui.Box(c).Key("col-resize-" + colKey).
		Label("Resize column: " + colLabel).
		Width(6).
		Shrink(0).
		FillHeight().
		Cursor(ui.CursorResizeEW)
	hBounds := handle.Bounds()
	handle.HandleInput(func(ev ui.InputEvent) bool {
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button != 0 {
				return false
			}
			cs.resizingViewID = activeView.ID
			cs.resizingColKey = colKey
			cs.resizingStartX = hBounds.X + ev.X
			cs.resizingStartW = curW
			cs.resizingLiveW = curW
			a.st.Invalidate()
			return true
		case ui.InputPointerMove:
			if cs.resizingViewID != activeView.ID || cs.resizingColKey != colKey {
				return false
			}
			winX := hBounds.X + ev.X
			nextW := clampCollectionColumnWidth(colKey, propType, cs.resizingStartW+(winX-cs.resizingStartX))
			if nextW != cs.resizingLiveW {
				cs.resizingLiveW = nextW
				a.st.Invalidate()
			}
			return true
		case ui.InputPointerUp:
			if cs.resizingViewID != activeView.ID || cs.resizingColKey != colKey {
				return false
			}
			finalW := clampCollectionColumnWidth(colKey, propType, cs.resizingLiveW)
			cs.resizingViewID = ""
			cs.resizingColKey = ""
			if !ev.Canceled {
				a.persistViewColumnWidth(db, activeView, sysProps, allProps, colKey, propType, finalW)
			}
			a.st.Invalidate()
			return true
		}
		return false
	})

	activeDrag := cs.resizingViewID == activeView.ID && cs.resizingColKey == colKey
	hovered := handle.Hovered()
	handle.Children(func() {
		if activeDrag || hovered {
			ui.Row(c).Fill().Center().Children(func() {
				ui.Box(c).Width(2).FillHeight().Radius(1).Background(design.ColorBrandAccent())
			})
		} else if showAffordance {
			ui.Row(c).Fill().Center().Children(func() {
				ui.Box(c).Width(1).Height(16).Background(design.ColorBorder())
			})
		}
	})
}

func (a *App) renderCollectionTable(
	c *ui.Context,
	_ state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	showEdited bool,
	showCreated bool,
	allProps []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	rows []noteops.NoteSummary,
	totalRows int,
	valMap map[string]map[string]model.NotePropertyValue,
	isEmbedded bool,
) {
	cs := a.colState()
	allSelected := len(rows) > 0
	for _, r := range rows {
		if !cs.selectedRows[r.ID] {
			allSelected = false
			break
		}
	}

	viewCfg := parseViewVisiblePropsConfig(activeView.VisiblePropsJSON)
	nameColW := resolveCollectionColumnWidth(cs, activeView, viewCfg.ColumnWidths, viewSysPropTitle, "title")
	propColWidths := make([]float32, len(visibleProps))
	var sumCustomW float32
	for i, p := range visibleProps {
		w := resolveCollectionColumnWidth(cs, activeView, viewCfg.ColumnWidths, p.ID, p.Type)
		propColWidths[i] = w
		sumCustomW += w
	}
	editedColW := resolveCollectionColumnWidth(cs, activeView, viewCfg.ColumnWidths, viewSysPropEdited, "date")
	createdColW := resolveCollectionColumnWidth(cs, activeView, viewCfg.ColumnWidths, viewSysPropCreated, "date")

	minTableW := float32(32) + nameColW + sumCustomW + 44
	if showEdited {
		minTableW += editedColW
	}
	if showCreated {
		minTableW += createdColW
	}

	tableOuter := ui.Box(c).Key("col-table-wrap-" + db.ID).FillWidth()
	availW := tableOuter.Bounds().W
	if availW <= 0 {
		winW, _ := c.Size()
		if winW <= 0 {
			winW = 1280
		}
		shellPad := float32(0)
		if theme.IsGlassSurface() {
			shellPad = 30
			if prefs.SidebarCollapsed || a.focusMode {
				shellPad = 20
			}
		}
		sbW := float32(0)
		if !prefs.SidebarCollapsed && !a.focusMode {
			sbW = a.sidebarWidth
		}
		scrollPad := float32(56)
		if isEmbedded {
			scrollPad = 120
		}
		availW = max(320, winW-shellPad-sbW-scrollPad)
	}
	targetTableW := max(minTableW, availW)

	renderTableColumns := func() {
		tableBox := ui.Column(c).Key("col-table-" + db.ID).FillWidth().MinWidth(targetTableW)
		cs.lastTableRect[db.ID] = tableBox.Bounds()

		tableBox.Children(func() {
			// Header Row (Height 36, 1px bottom hairline, zero outer box)
			hasSelection := len(cs.selectedRows) > 0
			hdrRow := ui.Row(c).Key("col-table-hdr").
				FillWidth().
				Height(36).
				BorderWidth(0, 0, 1, 0).
				BorderColor(design.ColorSurfaceRim()).
				AlignItems(ui.Center)
			hdrHovered := hdrRow.Hovered()
			hdrRow.Children(func() {
				// Leading 32pt hover-revealed Select-All Checkbox
				hdrCbOpacity := float32(0)
				if allSelected || hasSelection || hdrHovered {
					hdrCbOpacity = 1
				}
				ui.Row(c).Width(32).FillHeight().Center().Shrink(0).Opacity(hdrCbOpacity).Children(func() {
					design.Checkbox(c, allSelected,
						design.WithCheckboxID("col-select-all"),
						design.WithSurfaceStyle(),
						design.WithCheckboxOnClick(func() {
							if allSelected {
								clear(cs.selectedRows)
							} else {
								for _, r := range rows {
									cs.selectedRows[r.ID] = true
								}
							}
							a.st.Invalidate()
						}),
					)
				})

				// Name Column Header — explicit resizable width with 6pt right-edge drag handle
				nameHdrCell := ui.Row(c).Key("col-hdr-cell-title").
					Width(nameColW).Shrink(0).FillHeight().
					AlignItems(ui.Center)
				nameHdrHovered := nameHdrCell.Hovered()
				nameHdrCell.Children(func() {
					ui.Row(c).
						Grow(1).Shrink(1).MinWidth(0).FillHeight().
						Padding(0, 4, 0, 6).
						Gap(6).
						AlignItems(ui.Center).
						Children(func() {
							ui.Text(c, "Name").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(design.ColorMutedForeground()).
								SingleLine()
						})
					a.renderColumnResizeHandle(c, db, activeView, sysProps, allProps, viewSysPropTitle, "Name", "title", nameColW, hdrHovered || nameHdrHovered)
				})

				// Visible Custom Property Column Headers (explicit resizable width + non-overlapping 6pt drag handle!)
				for i, p := range visibleProps {
					prop := p
					colW := propColWidths[i]
					hdrCell := ui.Row(c).Key("col-hdr-cell-" + prop.ID).
						Width(colW).Shrink(0).FillHeight().
						AlignItems(ui.Center)
					hdrCellHovered := hdrCell.Hovered()
					hdrCell.Children(func() {
						hdrBtn := ui.ButtonBase(c.Key("col-hdr-" + prop.ID)).
							Label("Edit property: " + prop.Name).
							Grow(1).Shrink(1).MinWidth(0).FillHeight().
							Padding(0, 4, 0, 10).
							Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorPointer)
						hdrBtn.OnClick(func() {
							a.openEditPropertyPopover(db.ID, prop, hdrCell.Bounds())
						})
						if hdrBtn.Hovered() {
							hdrBtn.Background(design.ColorWashHover())
						}
						hdrBtn.Children(func() {
							design.Icon(c, propTypeIcon(prop.Type), 13, design.ColorMutedForeground())
							ui.Text(c, prop.Name).
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(design.ColorMutedForeground()).
								SingleLine().
								Shrink(1)
						})

						a.renderColumnResizeHandle(c, db, activeView, sysProps, allProps, prop.ID, prop.Name, prop.Type, colW, hdrHovered || hdrCellHovered)
					})
				}

				if showEdited {
					edHdr := ui.Row(c).Key("col-hdr-cell-edited").
						Width(editedColW).Shrink(0).FillHeight().AlignItems(ui.Center)
					edHovered := edHdr.Hovered()
					edHdr.Children(func() {
						ui.Row(c).Grow(1).Shrink(1).MinWidth(0).FillHeight().Padding(0, 4, 0, 10).Gap(5).AlignItems(ui.Center).
							Children(func() {
								ui.Text(c, "Last edited").
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FontWeight(500).
									TextColor(design.ColorMutedForeground()).
									SingleLine().
									Shrink(1)
							})
						a.renderColumnResizeHandle(c, db, activeView, sysProps, allProps, viewSysPropEdited, "Last edited", "date", editedColW, hdrHovered || edHovered)
					})
				}
				if showCreated {
					crHdr := ui.Row(c).Key("col-hdr-cell-created").
						Width(createdColW).Shrink(0).FillHeight().AlignItems(ui.Center)
					crHovered := crHdr.Hovered()
					crHdr.Children(func() {
						ui.Row(c).Grow(1).Shrink(1).MinWidth(0).FillHeight().Padding(0, 4, 0, 10).Gap(5).AlignItems(ui.Center).
							Children(func() {
								ui.Text(c, "Created").
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FontWeight(500).
									TextColor(design.ColorMutedForeground()).
									SingleLine().
									Shrink(1)
							})
						a.renderColumnResizeHandle(c, db, activeView, sysProps, allProps, viewSysPropCreated, "Created", "date", createdColW, hdrHovered || crHovered)
					})
				}

				// Trailing "+" Column (Grow 1, MinWidth 44 -> places "+" right beside last column while extending header hairline 100% edge-to-edge!)
				ui.Row(c).Key("col-hdr-trailing").
					Grow(1).MinWidth(44).FillHeight().
					Justify(ui.Start).AlignItems(ui.Center).
					Padding(0, 8).
					Children(func() {
						var addPropBtn ui.Element
						addPropBtn = design.GhostButton("col-hdr-add-prop").
							Size(design.ButtonXs).
							Icon("plus").
							Tooltip("Add a property").
							Selected(cs.propEditorOpen && cs.propEditorPropID == "" && cs.propEditorDBID == db.ID).
							OnClick(func() {
								a.openNewPropertyPopover(db.ID, addPropBtn.Bounds())
							}).
							Render(c).
							Label("Add a property")
					})
			})

			// Filtered-out notice when records exist in Collection but none match active filter
			if len(rows) == 0 && totalRows > 0 && cs.filterPropID != "" {
				ui.Row(c).
					FillWidth().
					Height(40).
					Padding(0, 10, 0, 38).
					Gap(10).
					BorderWidth(0, 0, 0.5, 0).
					BorderColor(design.ColorSurfaceRim()).
					AlignItems(ui.Center).
					Children(func() {
						design.MutedLabel(c, "No records match the current filter.")
						design.OutlineButton("col-table-clear-flt").
							Size(design.ButtonXs).
							Label("Clear filter").
							OnClick(func() {
								cs.filterPropID = ""
								cs.filterValue = ""
								a.st.Invalidate()
							}).
							Render(c)
					})
			}

			// Data Rows (Height 40, 0.5px edge-to-edge hairline, hover & selected wash)
			for _, r := range rows {
				row := r
				isSel := cs.selectedRows[row.ID]
				isPeek := cs.peekNoteID == row.ID
				tr := ui.Row(c).Key("col-row-" + row.ID).
					FillWidth().
					Height(40).
					BorderWidth(0, 0, 0.5, 0).
					BorderColor(design.ColorSurfaceRim()).
					AlignItems(ui.Center)
				hovered := tr.Hovered()
				if isSel || isPeek {
					tr.Background(design.ColorBrandAccentSoft())
				} else if hovered {
					tr.Background(design.ColorWashHover())
				}

				tr.Children(func() {
					// 1. Leading 32pt Row Selection Checkbox (strictly for batch row selection!)
					cbOpacity := float32(0)
					if isSel || hovered || hasSelection {
						cbOpacity = 1
					}
					ui.Row(c).Width(32).FillHeight().Center().Shrink(0).Opacity(cbOpacity).Children(func() {
						design.Checkbox(c, isSel,
							design.WithCheckboxID("col-sel-"+row.ID),
							design.WithSurfaceStyle(),
							design.WithCheckboxOnClick(func() {
								if cs.selectedRows[row.ID] {
									delete(cs.selectedRows, row.ID)
								} else {
									cs.selectedRows[row.ID] = true
								}
								a.st.Invalidate()
							}),
						)
					})

					// 2. Name Cell (explicit Width(nameColW).Shrink(0)): inline edit title + hover-revealed "Open" chip button
					titleCell := ui.Row(c).Key("col-title-cell-" + row.ID).
						Width(nameColW).Shrink(0).
						FillHeight().
						Padding(0, 8, 0, 6).
						Gap(8).
						AlignItems(ui.Center)
					titleCell.Children(func() {
						if cs.editingRowID == row.ID && cs.editingPropID == "__title__" {
							inp := ui.TextInputBase(c.Key("col-title-inp-"+row.ID), &cs.editingText).
								Grow(1).MinWidth(0).
								Font(theme.UIFamily()).FontSize(design.TextSM).FontWeight(500).
								TextColor(design.ColorForeground()).
								Placeholder("Untitled").PlaceholderColor(design.ColorPlaceholder()).
								CaretColor(theme.Caret()).SelectionColor(theme.Selection()).
								FocusRing(false)
							if cs.editingFocus {
								inp.Focus()
								cs.editingFocus = false
							}
							if inp.Submitted() || inp.FocusLeft() {
								nextTitle := strings.TrimSpace(cs.editingText)
								cs.editingRowID = ""
								cs.editingPropID = ""
								if nextTitle != row.Title {
									a.RenameNote(row.ID, nextTitle)
								}
							} else if inp.Shortcut(0, ui.KeyEscape) {
								cs.editingRowID = ""
								cs.editingPropID = ""
							}
						} else {
							disp := noteDisplayTitle(row.Title, row.Excerpt)
							isEmptyTitle := strings.TrimSpace(row.Title) == "" && strings.TrimSpace(row.Excerpt) == ""
							fg := design.ColorForeground()
							if isEmptyTitle {
								fg = design.ColorMutedForeground()
							}
							tBtn := ui.ButtonBase(c.Key("col-title-btn-" + row.ID)).
								Label(disp).
								Grow(1).Shrink(1).MinWidth(0).FillHeight().
								Row().Justify(ui.Start).AlignItems(ui.Center).
								FocusRing(false).
								Cursor(ui.CursorText).
								OnClick(func() {
									cs.editingRowID = row.ID
									cs.editingPropID = "__title__"
									cs.editingText = row.Title
									cs.editingFocus = true
									a.st.Invalidate()
								})
							tBtn.Children(func() {
								ui.Text(c, disp).
									Font(theme.UIFamily()).
									FontSize(design.TextSM).
									FontWeight(500).
									TextColor(fg).
									SingleLine().
									Shrink(1)
							})

							openOpacity := float32(0)
							if hovered || isPeek {
								openOpacity = 1
							}
							ui.Box(c).Shrink(0).Opacity(openOpacity).Children(func() {
								openBtn := ui.ButtonBase(c.Key("col-open-peek-" + row.ID)).
									Label("Open: " + disp).
									Tooltip("Open record").
									Height(22).
									Padding(0, 8).
									Radius(design.SurfaceRadiusControl()).
									Background(design.ColorSurfaceCard()).
									Border(0.5, design.ColorCardBorder()).
									Row().Center().
									FocusRing(false).
									Cursor(ui.CursorPointer).
									OnClick(func() {
										a.openCollectionSidePeek(row.ID, false)
									})
								if openBtn.Hovered() {
									openBtn.Background(design.ColorWashHover())
								}
								openBtn.Children(func() {
									ui.Text(c, "Open").
										Font(theme.UIFamily()).
										FontSize(11).
										FontWeight(500).
										TextColor(design.ColorMutedForeground()).
										SingleLine()
								})
							})
						}
					})

					// 3. Custom Property Cells (explicit Width(colW).Shrink(0))
					rowVals := valMap[row.ID]
					for i, p := range visibleProps {
						a.renderCollectionTableCell(c, db, row, p, rowVals[p.ID], propColWidths[i])
					}

					// 4. Optional System Columns (Last edited / Created)
					if showEdited {
						ui.Row(c).Width(editedColW).Shrink(0).FillHeight().Padding(0, 10).AlignItems(ui.Center).
							Children(func() {
								ui.Text(c, formatRelativeTime(row.UpdatedAt)).
									Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine().Shrink(1)
							})
					}
					if showCreated {
						ui.Row(c).Width(createdColW).Shrink(0).FillHeight().Padding(0, 10).AlignItems(ui.Center).
							Children(func() {
								ui.Text(c, formatRelativeTime(row.CreatedAt)).
									Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine().Shrink(1)
							})
					}

					// Trailing flex cell so row hairline AND full-row hover highlight stretch 100% edge-to-edge!
					ui.Box(c).Grow(1).MinWidth(44).FillHeight()
				})
			}

			// Bottom "+ New record" Row (Height 36, quiet Notion-style full-width row)
			newRowBtn := ui.ButtonBase(c.Key("col-table-new-row-" + db.ID)).
				Label("New record").
				FillWidth().
				Height(36).
				Padding(0, 10, 0, 38).
				Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(func() {
					a.createCollectionRecordAndPeek(db.ID, allProps, cs.filterPropID, cs.filterValue)
				})
			if newRowBtn.Hovered() {
				newRowBtn.Background(design.ColorWashHover())
			}
			newRowBtn.Children(func() {
				design.Icon(c, "plus", 13.5, design.ColorMutedForeground())
				ui.Text(c, "New record").
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					FontWeight(400).
					TextColor(design.ColorMutedForeground()).
					SingleLine()
			})
		})
	}

	tableOuter.Children(func() {
		hsc := ui.ScrollHorizontal(c).Key("col-table-hscroll-" + db.ID).FillWidth()
		hsc.Children(renderTableColumns)
	})
}

func (a *App) renderCellTrailingActionBtn(
	c *ui.Context,
	key string,
	prop model.PropertyDefinition,
	textVal string,
	parentHovered bool,
) {
	if strings.TrimSpace(textVal) == "" {
		return
	}
	if prop.Type != "url" && prop.Type != "email" && prop.Type != "phone" {
		return
	}
	iconName := "copy"
	tooltip := "Copy"
	label := "Copy " + prop.Name
	if prop.Type == "url" {
		iconName = "external-link"
		tooltip = "Open link"
		label = "Open link: " + prop.Name
	}
	valCopy := textVal
	propType := prop.Type

	actBtn := ui.ButtonBase(c.Key(key)).
		Label(label).
		Tooltip(tooltip).
		Size(20, 20).
		Shrink(0).
		Radius(design.SurfaceRadiusControl()).
		Center().
		FocusRing(false).
		Cursor(ui.CursorPointer).
		OnClick(func() {
			if propType == "url" {
				if target := normalizeOpenableURL(valCopy); target != "" {
					c.OpenURL(target)
				}
			} else {
				c.WriteClipboard(valCopy)
				a.ToastSuccess("Copied")
			}
		})
	btnHovered := actBtn.Hovered()
	if btnHovered {
		actBtn.Background(design.ColorWashHover())
	}
	opacity := float32(0)
	if parentHovered || btnHovered {
		opacity = 1
	}
	actBtn.Opacity(opacity)
	actBtn.Children(func() {
		fg := design.ColorMutedForeground()
		if btnHovered {
			fg = design.ColorForeground()
		}
		design.Icon(c, iconName, 12, fg)
	})
}

func (a *App) renderCollectionTableCell(
	c *ui.Context,
	db model.Database,
	row noteops.NoteSummary,
	prop model.PropertyDefinition,
	pv model.NotePropertyValue,
	colW float32,
) {
	cs := a.colState()
	cell := ui.Row(c).Key("cell-"+row.ID+"-"+prop.ID).
		Width(colW).Shrink(0).FillHeight().
		Padding(0, 10).AlignItems(ui.Center).Gap(4)
	cellHovered := cell.Hovered()

	textVal, boolVal := decodeCellRawValue(prop.Type, pv.ValueJSON)

	cell.Children(func() {
		switch prop.Type {
		case "checkbox":
			next := !boolVal
			design.Checkbox(c, boolVal,
				design.WithCheckboxID("cell-cb-"+row.ID+"-"+prop.ID),
				design.WithSurfaceStyle(),
				design.WithCheckboxOnClick(func() {
					a.saveCollectionCellValue(row.ID, prop, "", next)
				}),
			)

		case "select", "status":
			opts := parsePropertyOptionsOrdered(prop.ConfigJSON)
			optLabel, optColor := resolveSelectOptionDisplay(opts, textVal)
			btn := ui.ButtonBase(c.Key("cell-sel-" + row.ID + "-" + prop.ID)).
				Label("Select " + prop.Name + " " + row.ID).
				FillWidth().FillHeight().
				Row().Justify(ui.Start).AlignItems(ui.Center).
				FocusRing(false).
				Cursor(ui.CursorPointer)
			btn.OnClick(func() {
				wasSame := cs.selectCellRow == row.ID && cs.selectCellProp == prop.ID
				a.closeCollectionPopovers()
				if !wasSame {
					cs.selectCellRow = row.ID
					cs.selectCellProp = prop.ID
					cs.selectCellRect = btn.Bounds()
					cs.selectNewOpt = ""
				}
			})
			btn.Children(func() {
				if optLabel != "" {
					renderSemanticPill(c, optLabel, optColor)
				} else {
					ui.Text(c, "—").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder()).SingleLine()
				}
			})

		case "multi_select":
			ids := decodeMultiSelectIDs(pv.ValueJSON)
			opts := parsePropertyOptionsOrdered(prop.ConfigJSON)
			btn := ui.ButtonBase(c.Key("cell-ms-" + row.ID + "-" + prop.ID)).
				Label("Select " + prop.Name + " " + row.ID).
				FillWidth().FillHeight().
				Row().Justify(ui.Start).AlignItems(ui.Center).Gap(4).Clip().
				FocusRing(false).
				Cursor(ui.CursorPointer)
			btn.OnClick(func() {
				wasSame := cs.multiSelectRow == row.ID && cs.multiSelectProp == prop.ID
				a.closeCollectionPopovers()
				if !wasSame {
					cs.multiSelectRow = row.ID
					cs.multiSelectProp = prop.ID
					cs.multiSelectRect = btn.Bounds()
					cs.multiSelectQuery = ""
					cs.multiSelectFocus = true
				}
			})
			btn.Children(func() {
				if len(ids) == 0 {
					ui.Text(c, "—").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder()).SingleLine()
					return
				}
				for _, id := range ids {
					if lbl, col := resolveSelectOptionDisplay(opts, id); lbl != "" {
						renderSemanticPill(c, lbl, col)
					}
				}
			})

		case "created_time":
			ui.Text(c, formatPropertyTimestamp(row.CreatedAt)).
				Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine().Shrink(1)

		case "updated_time":
			ui.Text(c, formatPropertyTimestamp(row.UpdatedAt)).
				Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine().Shrink(1)

		default:
			// text, number, date, url, email, phone: click for inline edit + hover trailing 20x20 action icon button
			if cs.editingRowID == row.ID && cs.editingPropID == prop.ID {
				ph := placeholderForPropType(prop.Type)
				inp := ui.TextInputBase(c.Key("cell-inp-"+row.ID+"-"+prop.ID), &cs.editingText).
					Grow(1).MinWidth(0).
					Font(theme.UIFamily()).FontSize(design.TextXS).
					TextColor(design.ColorForeground()).
					Placeholder(ph).PlaceholderColor(design.ColorPlaceholder()).
					CaretColor(theme.Caret()).SelectionColor(theme.Selection()).
					FocusRing(false)
				if cs.editingFocus {
					inp.Focus()
					cs.editingFocus = false
				}
				if inp.Submitted() || inp.FocusLeft() {
					val := cs.editingText
					cs.editingRowID = ""
					cs.editingPropID = ""
					a.saveCollectionCellValue(row.ID, prop, val, false)
				} else if inp.Shortcut(0, ui.KeyEscape) {
					cs.editingRowID = ""
					cs.editingPropID = ""
				}
				return
			}

			btn := ui.ButtonBase(c.Key("cell-btn-"+row.ID+"-"+prop.ID)).
				Label("Edit "+prop.Name+" "+row.ID).
				Grow(1).Shrink(1).MinWidth(0).FillHeight().
				Row().Justify(ui.Start).AlignItems(ui.Center).Gap(4).
				FocusRing(false).
				Cursor(ui.CursorText).
				OnClick(func() {
					cs.editingRowID = row.ID
					cs.editingPropID = prop.ID
					cs.editingText = textVal
					cs.editingFocus = true
					a.st.Invalidate()
				})
			btn.Children(func() {
				if textVal == "" {
					ui.Text(c, "—").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder()).SingleLine()
				} else if prop.Type == "url" {
					ui.Text(c, textVal).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(theme.Link()).SingleLine().Shrink(1)
				} else if prop.Type == "number" {
					ui.Text(c, textVal).Font(theme.MonoFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground()).SingleLine().Shrink(1)
				} else {
					ui.Text(c, textVal).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground()).SingleLine().Shrink(1)
				}
			})

			a.renderCellTrailingActionBtn(c, "cell-act-"+row.ID+"-"+prop.ID, prop, textVal, cellHovered)
		}
		_ = db
	})
}

func resolveSelectOptionDisplay(opts []collectionPropDraftOption, val string) (label, color string) {
	v := strings.TrimSpace(val)
	if v == "" {
		return "", ""
	}
	for _, o := range opts {
		if o.ID == v || o.Label == v {
			return o.Label, o.Color
		}
	}
	return v, "slate"
}

func renderSemanticPill(c *ui.Context, label, colorName string) {
	bg, fg, dot := design.SemanticTagColors(colorName)
	ui.Row(c).
		Padding(2, 8).
		Radius(design.RadiusPill).
		Background(bg).
		AlignItems(ui.Center).
		Gap(5).
		Shrink(0).
		Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(dot).Shrink(0)
			ui.Text(c, label).Font(theme.UIFamily()).FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
		})
}

// --- Dynamic Multi-Views: Board View (Any Select GroupBy), Gallery View & Document Embeds (#15) ---

func viewTypeIcon(vt string) string {
	switch vt {
	case "board":
		return "layout-dashboard"
	case "gallery":
		return "layout-grid"
	default:
		return "table"
	}
}

func parseViewGroupByPropID(view model.View) string {
	raw := strings.TrimSpace(view.FilterJSON)
	if raw == "" || raw == "{}" {
		return ""
	}
	var cfg struct {
		GroupBy string `json:"groupBy"`
	}
	if json.Unmarshal([]byte(raw), &cfg) == nil {
		return strings.TrimSpace(cfg.GroupBy)
	}
	return ""
}

func (a *App) addCollectionView(dbID, viewType, name, embedBlockID string) {
	ops := a.st.NoteOps()
	if ops == nil || dbID == "" {
		return
	}
	dbCopy := dbID
	created, err := ops.CreateView(context.Background(), noteops.CreateViewInput{
		DatabaseID: &dbCopy,
		Name:       name,
		ViewType:   viewType,
	})
	if err != nil {
		a.ToastError("Failed to add view", err.Error())
		return
	}
	cs := a.colState()
	cs.addViewOpen = false
	if created != nil {
		if embedBlockID != "" {
			cs.embedActiveViews[embedBlockID] = created.ID
		} else {
			cs.activeViewID = created.ID
		}
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) deleteCollectionView(viewID string) {
	ops := a.st.NoteOps()
	if ops == nil || viewID == "" {
		return
	}
	if err := ops.DeleteView(context.Background(), viewID, false); err != nil {
		a.ToastError("Failed to remove view", err.Error())
		return
	}
	cs := a.colState()
	if cs.activeViewID == viewID {
		cs.activeViewID = ""
	}
	for k, vid := range cs.embedActiveViews {
		if vid == viewID {
			delete(cs.embedActiveViews, k)
		}
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) setViewGroupByProp(view model.View, propID string) {
	ops := a.st.NoteOps()
	if ops == nil || view.ID == "" {
		return
	}
	raw, _ := json.Marshal(map[string]any{"groupBy": propID})
	cfg := json.RawMessage(raw)
	if _, err := ops.UpdateView(context.Background(), view.ID, noteops.UpdateViewInput{
		FilterJSON: &cfg,
	}); err != nil {
		a.ToastError("Failed to update group property", err.Error())
		return
	}
	a.colState().groupByMenuOpen = false
	_ = a.st.Refresh(context.Background())
}

func (a *App) renderAddViewPopover(c *ui.Context, db model.Database) {
	cs := a.colState()
	if !cs.addViewOpen || cs.addViewTargetDB != db.ID {
		return
	}
	left, top, fitH, _ := placePopover(c, cs.addViewRect, design.AlignStart, 204, 150, 220)
	targetBlock := cs.addViewTargetBlock
	ui.Overlay(c, func() {
		design.NewPopover("col-add-view-popover").
			Menu().
			Width(204).
			Fit(fitH).
			OnClickOutside(func() { cs.addViewOpen = false }).
			Render(c, func(c *ui.Context) {
				design.MenuLabel(c, "Add view")
				design.NewMenuItem("add-v-table").Icon("table").Label("Table view").OnClick(func() {
					a.addCollectionView(db.ID, "table", "Table", targetBlock)
				}).Render(c)
				design.NewMenuItem("add-v-board").Icon("layout-dashboard").Label("Board view").OnClick(func() {
					a.addCollectionView(db.ID, "board", "Board", targetBlock)
				}).Render(c)
				design.NewMenuItem("add-v-gallery").Icon("layout-grid").Label("Gallery view").OnClick(func() {
					a.addCollectionView(db.ID, "gallery", "Gallery", targetBlock)
				}).Render(c)
			}).
			Absolute().Left(left).Top(top)
	})
}

func (a *App) renderBoardGroupByPopover(c *ui.Context, _ model.Database, views []model.View, props []model.PropertyDefinition) {
	cs := a.colState()
	if !cs.groupByMenuOpen {
		return
	}
	var targetView model.View
	for _, v := range views {
		if v.ID == cs.groupByTargetView {
			targetView = v
			break
		}
	}
	if targetView.ID == "" {
		cs.groupByMenuOpen = false
		return
	}
	curGroupBy := parseViewGroupByPropID(targetView)
	left, top, fitH, _ := placePopover(c, cs.groupByMenuRect, design.AlignStart, 212, 180, 280)
	ui.Overlay(c, func() {
		design.NewPopover("col-groupby-popover").
			Menu().
			Width(212).
			Fit(fitH).
			OnClickOutside(func() { cs.groupByMenuOpen = false }).
			Render(c, func(c *ui.Context) {
				design.MenuLabel(c, "Group by")
				for _, p := range props {
					if !isSelectLikePropType(p.Type) {
						continue
					}
					prop := p
					design.NewMenuItem("gb-prop-"+prop.ID).
						Icon(propTypeIcon(prop.Type)).
						Label(prop.Name).
						Checked(curGroupBy == prop.ID).
						OnClick(func() {
							a.setViewGroupByProp(targetView, prop.ID)
						}).
						Render(c).
						Label("Group by: " + prop.Name)
				}
			}).
			Absolute().Left(left).Top(top)
	})
}

func (a *App) renderBoardAddGroupPopover(c *ui.Context, db model.Database, views []model.View, props []model.PropertyDefinition) {
	cs := a.colState()
	if !cs.boardAddGroupOpen || cs.boardAddGroupDBID != db.ID {
		return
	}
	closePop := func() {
		cs.boardAddGroupOpen = false
		cs.boardAddGroupName = ""
	}
	commitGroup := func() {
		lbl := strings.TrimSpace(cs.boardAddGroupName)
		if lbl == "" {
			return
		}
		ops := a.st.NoteOps()
		if ops == nil {
			closePop()
			return
		}
		var groupable []model.PropertyDefinition
		for _, p := range props {
			if isSelectLikePropType(p.Type) {
				groupable = append(groupable, p)
			}
		}
		if len(groupable) == 0 {
			newOpt := collectionPropDraftOption{
				ID:    newOptionID(),
				Label: lbl,
				Color: "blue",
				Group: inferStatusGroup(lbl),
			}
			cfgJSON := encodePropertyConfig([]collectionPropDraftOption{newOpt}, model.PropVisibilityAlwaysShow, true)
			dbIDCopy := db.ID
			if _, err := ops.CreateProperty(context.Background(), noteops.CreatePropertyInput{
				DatabaseID: &dbIDCopy,
				Name:       "Status",
				Type:       "status",
				ConfigJSON: cfgJSON,
			}); err != nil {
				a.ToastError("Failed to create Status property", err.Error())
				return
			}
		} else {
			groupProp := groupable[0]
			for _, v := range views {
				if v.ID == cs.boardAddGroupView {
					if wantID := parseViewGroupByPropID(v); wantID != "" {
						for _, gp := range groupable {
							if gp.ID == wantID {
								groupProp = gp
								break
							}
						}
					}
					break
				}
			}
			existingOpts := parsePropertyOptionsOrdered(groupProp.ConfigJSON)
			color := collectionSemanticPalette[len(existingOpts)%len(collectionSemanticPalette)]
			grp := ""
			if groupProp.Type == "status" {
				grp = inferStatusGroup(lbl)
			}
			newOpt := collectionPropDraftOption{
				ID:    newOptionID(),
				Label: lbl,
				Color: color,
				Group: grp,
			}
			updatedOpts := append(existingOpts, newOpt)
			cfgJSON := encodePropertyConfig(updatedOpts, parsePropertyRecordVisibility(groupProp.ConfigJSON), true)
			if _, err := ops.UpdateProperty(context.Background(), groupProp.ID, noteops.UpdatePropertyInput{
				ConfigJSON: &cfgJSON,
			}); err != nil {
				a.ToastError("Failed to add group", err.Error())
				return
			}
		}
		closePop()
		_ = a.st.Refresh(context.Background())
	}

	anchor := cs.boardAddGroupRect
	if anchor.W <= 0 {
		anchor = ui.Rect{X: 320, Y: 180, W: 220, H: 32}
	}
	left, top, fitH, _ := placePopover(c, anchor, design.AlignStart, 240, 120, 180)
	ui.Overlay(c, func() {
		design.NewPopover("col-board-add-group-popover").
			Padded().
			Width(240).
			Fit(fitH).
			OnClickOutside(closePop).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Text(c, "New group").
						Font(theme.UIFamily()).
						FontSize(11.5).
						FontWeight(600).
						TextColor(design.ColorMutedForeground())

					design.NewField("board-add-group-input").
						Size(design.FieldSm).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("board-add-group-input:input"), &cs.boardAddGroupName).
								Label("Group name…").
								Grow(1).
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorForeground()).
								Placeholder("Group name…").
								PlaceholderColor(design.ColorPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								OnSubmit(func() { commitGroup() })
							if cs.boardAddGroupFocus {
								in.Focus()
								cs.boardAddGroupFocus = false
							}
						})

					ui.Row(c).FillWidth().Justify(ui.End).Gap(6).AlignItems(ui.Center).Children(func() {
						design.GhostButton("board-add-group-cancel").Size(design.ButtonXs).Label("Cancel").OnClick(closePop).Render(c)
						design.PrimaryButton("board-add-group-create").Size(design.ButtonXs).Label("Create").OnClick(commitGroup).Render(c)
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

func (a *App) renderCollectionBoardPlaceholderOrView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	db model.Database,
	activeView model.View,
	props []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	showEdited bool,
	rows []noteops.NoteSummary,
	valMap map[string]map[string]model.NotePropertyValue,
) {
	a.renderCollectionBoardView(c, snap, db, activeView, db.ParseSystemProps(), props, visibleProps, showEdited, rows, valMap, false)
}

func (a *App) renderCollectionBoardView(
	c *ui.Context,
	_ state.WorkspaceSnapshot,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	showEdited bool,
	rows []noteops.NoteSummary,
	valMap map[string]map[string]model.NotePropertyValue,
	isEmbedded bool,
) {
	cs := a.colState()
	var groupableProps []model.PropertyDefinition
	for _, p := range allProps {
		if isSelectLikePropType(p.Type) {
			groupableProps = append(groupableProps, p)
		}
	}

	hasGroupProp := len(groupableProps) > 0
	var groupProp model.PropertyDefinition
	var opts []collectionPropDraftOption
	if hasGroupProp {
		groupProp = groupableProps[0]
		if wantID := parseViewGroupByPropID(activeView); wantID != "" {
			for _, gp := range groupableProps {
				if gp.ID == wantID {
					groupProp = gp
					break
				}
			}
		}
		opts = parsePropertyOptionsOrdered(groupProp.ConfigJSON)
	}

	ui.Column(c).Key("col-board-"+activeView.ID).FillWidth().Gap(10).Children(func() {
		// Group by switcher bar when > 1 groupable properties exist
		if len(groupableProps) > 1 {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				var gbBtn ui.Element
				gbBtn = design.OutlineButton("board-groupby-"+activeView.ID).
					Size(design.ButtonXs).
					Icon(propTypeIcon(groupProp.Type)).
					Label("Group by: " + groupProp.Name).
					IconEnd("chevron-down").
					OnClick(func() {
						was := cs.groupByMenuOpen && cs.groupByTargetView == activeView.ID
						a.closeCollectionPopovers()
						if !was {
							cs.groupByMenuOpen = true
							cs.groupByTargetView = activeView.ID
							cs.groupByMenuRect = gbBtn.Bounds()
						}
					}).
					Render(c).
					Label("Group by")
			})
		}

		if len(rows) == 0 && cs.filterPropID != "" {
			ui.Column(c).FillWidth().Padding(28, 16).Center().Gap(8).
				Radius(design.SurfaceRadiusCard()).Border(1, design.ColorBorder()).
				Children(func() {
					design.MutedLabel(c, "No records match the current filter.")
					design.OutlineButton("board-clear-flt").
						Size(design.ButtonXs).
						Label("Clear filter").
						OnClick(func() {
							cs.filterPropID = ""
							cs.filterValue = ""
							a.st.Invalidate()
						}).
						Render(c)
				})
			return
		}

		// Bucket rows by groupProp value when groupable property exists, else all rows go into "No status".
		buckets := make(map[string][]noteops.NoteSummary, len(opts)+1)
		optIDByVal := make(map[string]string, len(opts)*2)
		for _, o := range opts {
			optIDByVal[o.ID] = o.ID
			optIDByVal[o.Label] = o.ID
		}
		var ungrouped []noteops.NoteSummary
		if hasGroupProp {
			for _, r := range rows {
				val, _ := decodeCellRawValue(groupProp.Type, valMap[r.ID][groupProp.ID].ValueJSON)
				if oid, ok := optIDByVal[val]; ok {
					buckets[oid] = append(buckets[oid], r)
				} else {
					ungrouped = append(ungrouped, r)
				}
			}
		} else {
			ungrouped = rows
		}

		// Horizontal columns layout
		colScroll := ui.ScrollHorizontal(c).Key("board-hscroll-" + activeView.ID).FillWidth()
		colScroll.Children(func() {
			ui.Row(c).Gap(12).AlignItems(ui.Start).Padding(2, 2, 8, 2).Children(func() {
				renderColumn := func(colKey, optID, label, colorName string, colRows []noteops.NoteSummary) {
					colBox := ui.Column(c).Key("board-col-"+colKey).
						Width(256).
						Shrink(0).
						Padding(10).
						Gap(8).
						Radius(design.SurfaceRadiusCard()).
						Background(design.ColorSurfaceSubtle()).
						Border(1, design.ColorBorder())

					if hasGroupProp {
						dragOver := false
						if p, ok := ui.DragOver[boardCardDragPayload](colBox); ok && p.NoteID != "" && p.DBID == db.ID {
							dragOver = true
						}
						if p, ok := ui.Drop[boardCardDragPayload](colBox); ok && p.NoteID != "" && p.DBID == db.ID {
							curVal, _ := decodeCellRawValue(groupProp.Type, valMap[p.NoteID][groupProp.ID].ValueJSON)
							curOptID := optIDByVal[curVal]
							if curOptID != optID {
								a.saveCollectionCellValue(p.NoteID, groupProp, optID, false)
							}
						}
						if dragOver {
							colBox.Background(design.ColorBrandAccentSoft()).
								Border(1, design.ColorBrandAccent())
						}
					}

					colHovered := colBox.Hovered()
					cardR := design.InnerRadius(design.SurfaceRadiusCard(), 6)

					colBox.Children(func() {
						// Column Header + "+" quick-create into this group
						ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
								if optID != "" {
									renderSemanticPill(c, label, colorName)
								} else {
									ui.Text(c, label).Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(600).TextColor(design.ColorMutedForeground())
								}
								ui.Text(c, strconv.Itoa(len(colRows))).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground())
							})

							hdrPlusOpacity := float32(0)
							if colHovered || len(colRows) == 0 || !hasGroupProp {
								hdrPlusOpacity = 1
							}
							ui.Box(c).Shrink(0).Opacity(hdrPlusOpacity).Children(func() {
								design.GhostButton("board-add-" + colKey).
									Size(design.ButtonXs).
									Icon("plus").
									Tooltip("New record in group").
									OnClick(func() {
										propID := ""
										if hasGroupProp {
											propID = groupProp.ID
										}
										a.createCollectionRecordAndPeek(db.ID, allProps, propID, optID)
									}).
									Render(c).
									Label("New in " + label)
							})
						})

						// Cards in column (draggable across columns!)
						for _, r := range colRows {
							row := r
							card := ui.ButtonBase(c.Key("board-card-" + row.ID)).
								Label("Card: " + noteDisplayTitle(row.Title, row.Excerpt)).
								FillWidth().
								Padding(10, 12).
								Radius(cardR).
								Column().Gap(6).AlignItems(ui.Start).
								Background(design.ColorCard()).
								Border(1, design.ColorBorder()).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								Drag(boardCardDragPayload{NoteID: row.ID, DBID: db.ID}).
								OnClick(func() {
									if isEmbedded {
										a.OpenCollection(db.ID)
									}
									a.openCollectionSidePeek(row.ID, false)
								})
							if card.Hovered() {
								design.ApplyShadows(card, design.ShadowCardHover())
							}
							card.Children(func() {
								ui.Text(c, noteDisplayTitle(row.Title, row.Excerpt)).
									Font(theme.UIFamily()).FontSize(design.TextSM).FontWeight(600).
									TextColor(design.ColorForeground()).SingleLine()

								if sysProps.Content && strings.TrimSpace(row.Excerpt) != "" {
									ui.Text(c, truncateRunes(row.Excerpt, 72)).
										Font(theme.UIFamily()).FontSize(11.5).
										TextColor(design.ColorMutedForeground())
								}

								excludeID := ""
								if hasGroupProp {
									excludeID = groupProp.ID
								}
								a.renderCardPropSummaryChips(c, row, visibleProps, excludeID, valMap[row.ID])

								if showEdited {
									ui.Text(c, formatRelativeTime(row.UpdatedAt)).
										Font(theme.UIFamily()).FontSize(10.5).
										TextColor(design.ColorMutedForeground()).SingleLine()
								}
							})
						}

						// Quiet Notion-style bottom "+ New" button inside each column
						newCardBtn := ui.ButtonBase(c.Key("board-new-" + colKey)).
							Label("New card in " + label).
							FillWidth().
							Height(30).
							Padding(0, 8).
							Radius(cardR).
							Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							OnClick(func() {
								propID := ""
								if hasGroupProp {
									propID = groupProp.ID
								}
								a.createCollectionRecordAndPeek(db.ID, allProps, propID, optID)
							})
						if newCardBtn.Hovered() {
							newCardBtn.Background(design.ColorWashHover())
						}
						newCardBtn.Children(func() {
							design.Icon(c, "plus", 13, design.ColorMutedForeground())
							ui.Text(c, "New").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(design.ColorMutedForeground()).
								SingleLine()
						})
					})
				}

				if !hasGroupProp {
					renderColumn("no-status", "", "No status", "slate", ungrouped)
				} else {
					for _, o := range opts {
						renderColumn(o.ID, o.ID, o.Label, o.Color, buckets[o.ID])
					}
					if len(ungrouped) > 0 || len(opts) == 0 {
						renderColumn("no-status", "", "No status", "slate", ungrouped)
					}
				}

				// Trailing Notion-style "+ Add group" column button
				ui.Column(c).Key("board-add-group-col-" + activeView.ID).Width(220).Shrink(0).Children(func() {
					var addGroupBtn ui.Element
					addGroupBtn = design.GhostButton("board-add-group-" + activeView.ID).
						Size(design.ButtonSm).
						Icon("plus").
						Label("Add group").
						JustifyStart().
						Selected(cs.boardAddGroupOpen && cs.boardAddGroupDBID == db.ID && cs.boardAddGroupView == activeView.ID).
						OnClick(func() {
							was := cs.boardAddGroupOpen && cs.boardAddGroupDBID == db.ID && cs.boardAddGroupView == activeView.ID
							a.closeCollectionPopovers()
							if !was {
								cs.boardAddGroupOpen = true
								cs.boardAddGroupDBID = db.ID
								cs.boardAddGroupView = activeView.ID
								cs.boardAddGroupName = ""
								cs.boardAddGroupFocus = true
								cs.boardAddGroupRect = addGroupBtn.Bounds()
								a.st.Invalidate()
							}
						}).
						Render(c).
						FillWidth()
				})
			})
		})
	})
}

func (a *App) renderCollectionGalleryPlaceholderOrView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	db model.Database,
	sysProps model.CollectionSystemProps,
	props []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	showEdited bool,
	rows []noteops.NoteSummary,
	valMap map[string]map[string]model.NotePropertyValue,
) {
	a.renderCollectionGalleryView(c, snap, db, sysProps, props, visibleProps, showEdited, rows, valMap, false)
}

func (a *App) renderCollectionGalleryView(
	c *ui.Context,
	_ state.WorkspaceSnapshot,
	db model.Database,
	sysProps model.CollectionSystemProps,
	_ []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	showEdited bool,
	rows []noteops.NoteSummary,
	valMap map[string]map[string]model.NotePropertyValue,
	isEmbedded bool,
) {
	cs := a.colState()
	if len(rows) == 0 && cs.filterPropID != "" {
		ui.Column(c).FillWidth().Padding(28, 16).Center().Gap(8).
			Radius(design.SurfaceRadiusCard()).Border(1, design.ColorBorder()).
			Children(func() {
				design.MutedLabel(c, "No records match the current filter.")
				design.OutlineButton("gallery-clear-flt").
					Size(design.ButtonXs).
					Label("Clear filter").
					OnClick(func() {
						cs.filterPropID = ""
						cs.filterValue = ""
						a.st.Invalidate()
					}).
					Render(c)
			})
		return
	}

	cols := 3
	if cs.peekNoteID != "" || isEmbedded {
		cols = 2
	}

	// Find first visible Select / Status property for top tag badge.
	var firstSelect *model.PropertyDefinition
	for i := range visibleProps {
		if isSelectLikePropType(visibleProps[i].Type) {
			firstSelect = &visibleProps[i]
			break
		}
	}

	ui.Column(c).Key("col-gallery-"+db.ID).FillWidth().Gap(12).Children(func() {
		for start := 0; start < len(rows); start += cols {
			end := min(len(rows), start+cols)
			ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Stretch).Children(func() {
				for i := start; i < end; i++ {
					row := rows[i]
					rowVals := valMap[row.ID]
					card := ui.ButtonBase(c.Key("gal-card-"+row.ID)).
						Label("Gallery card: "+noteDisplayTitle(row.Title, row.Excerpt)).
						Grow(1).Shrink(1).Basis(0).MinWidth(0).
						Padding(14, 16).
						Radius(design.SurfaceRadiusCard()).
						Column().Gap(8).AlignItems(ui.Start).
						Background(design.ColorCard()).
						Border(1, design.ColorBorder()).
						FocusRing(false).
						Cursor(ui.CursorPointer).
						OnClick(func() {
							if isEmbedded {
								a.OpenCollection(db.ID)
							}
							a.openCollectionSidePeek(row.ID, false)
						})
					if card.Hovered() {
						design.ApplyShadows(card, design.ShadowCardHover())
					}
					card.Children(func() {
						// Title + first visible Select pill
						ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
							ui.Text(c, noteDisplayTitle(row.Title, row.Excerpt)).
								Font(theme.UIFamily()).FontSize(14).FontWeight(600).
								TextColor(design.ColorForeground()).SingleLine().Shrink(1)
							if firstSelect != nil {
								v, _ := decodeCellRawValue("select", rowVals[firstSelect.ID].ValueJSON)
								if lbl, col := resolveSelectOptionDisplay(parsePropertyOptionsOrdered(firstSelect.ConfigJSON), v); lbl != "" {
									renderSemanticPill(c, lbl, col)
								}
							}
						})

						if sysProps.Content && strings.TrimSpace(row.Excerpt) != "" {
							ui.Text(c, truncateRunes(row.Excerpt, 96)).
								Font(theme.UIFamily()).FontSize(12).
								TextColor(design.ColorMutedForeground())
						}

						excludeID := ""
						if firstSelect != nil {
							excludeID = firstSelect.ID
						}
						a.renderCardPropSummaryChips(c, row, visibleProps, excludeID, rowVals)

						if showEdited {
							ui.Row(c).FillWidth().Padding(4, 0, 0, 0).AlignItems(ui.Center).Gap(4).Children(func() {
								design.Icon(c, "clock", 11, design.ColorMutedForeground())
								ui.Text(c, "Edited "+formatRelativeTime(row.UpdatedAt)).
									Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground()).SingleLine()
							})
						}
					})
				}
				// Pad incomplete final row so cards keep uniform column width
				for pad := end - start; pad < cols; pad++ {
					ui.Box(c).Grow(1).Shrink(1).Basis(0)
				}
			})
		}
	})
}

func (a *App) renderCardPropSummaryChips(
	c *ui.Context,
	row noteops.NoteSummary,
	visibleProps []model.PropertyDefinition,
	excludePropID string,
	rowVals map[string]model.NotePropertyValue,
) {
	hasAny := false
	for _, p := range visibleProps {
		if p.ID == excludePropID {
			continue
		}
		switch p.Type {
		case "checkbox":
			if _, b := decodeCellRawValue(p.Type, rowVals[p.ID].ValueJSON); b {
				hasAny = true
			}
		case "multi_select":
			if len(decodeMultiSelectIDs(rowVals[p.ID].ValueJSON)) > 0 {
				hasAny = true
			}
		case "created_time":
			if row.CreatedAt > 0 {
				hasAny = true
			}
		case "updated_time":
			if row.UpdatedAt > 0 {
				hasAny = true
			}
		default:
			if txt, _ := decodeCellRawValue(p.Type, rowVals[p.ID].ValueJSON); strings.TrimSpace(txt) != "" {
				hasAny = true
			}
		}
		if hasAny {
			break
		}
	}
	if !hasAny {
		return
	}
	ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
		for _, p := range visibleProps {
			if p.ID == excludePropID {
				continue
			}
			txt, b := decodeCellRawValue(p.Type, rowVals[p.ID].ValueJSON)
			switch p.Type {
			case "select", "status":
				if lbl, col := resolveSelectOptionDisplay(parsePropertyOptionsOrdered(p.ConfigJSON), txt); lbl != "" {
					renderSemanticPill(c, lbl, col)
				}
			case "multi_select":
				opts := parsePropertyOptionsOrdered(p.ConfigJSON)
				for _, id := range decodeMultiSelectIDs(rowVals[p.ID].ValueJSON) {
					if lbl, col := resolveSelectOptionDisplay(opts, id); lbl != "" {
						renderSemanticPill(c, lbl, col)
					}
				}
			case "checkbox":
				if b {
					ui.Row(c).Padding(2, 6).Radius(4).Background(design.ColorSurfaceSubtle()).Gap(4).AlignItems(ui.Center).Children(func() {
						design.Icon(c, "check", 11, design.ColorBrandAccent())
						ui.Text(c, p.Name).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorForeground()).SingleLine()
					})
				}
			case "created_time":
				if row.CreatedAt > 0 {
					ui.Row(c).Padding(2, 6).Radius(4).Background(design.ColorSurfaceSubtle()).Gap(4).AlignItems(ui.Center).Children(func() {
						ui.Text(c, p.Name+":").Font(theme.UIFamily()).FontSize(10.5).TextColor(design.ColorMutedForeground()).SingleLine()
						ui.Text(c, formatPropertyTimestamp(row.CreatedAt)).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorForeground()).SingleLine()
					})
				}
			case "updated_time":
				if row.UpdatedAt > 0 {
					ui.Row(c).Padding(2, 6).Radius(4).Background(design.ColorSurfaceSubtle()).Gap(4).AlignItems(ui.Center).Children(func() {
						ui.Text(c, p.Name+":").Font(theme.UIFamily()).FontSize(10.5).TextColor(design.ColorMutedForeground()).SingleLine()
						ui.Text(c, formatPropertyTimestamp(row.UpdatedAt)).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorForeground()).SingleLine()
					})
				}
			default:
				if strings.TrimSpace(txt) != "" {
					ui.Row(c).Padding(2, 6).Radius(4).Background(design.ColorSurfaceSubtle()).Gap(4).AlignItems(ui.Center).Children(func() {
						ui.Text(c, p.Name+":").Font(theme.UIFamily()).FontSize(10.5).TextColor(design.ColorMutedForeground()).SingleLine()
						ui.Text(c, truncateRunes(txt, 20)).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorForeground()).SingleLine()
					})
				}
			}
		}
	})
}

// --- Document Embedded Live Collection View Block (moteCollection) ---

func (a *App) renderEmbeddedCollectionBlock(c *ui.Context, blockID, dbID string) {
	snap := a.st.Snapshot()
	db, found := a.st.FindDatabase(dbID)
	if !found {
		ui.Row(c).Key("embed-col-missing-"+blockID).
			FillWidth().Padding(12, 16).
			Radius(design.SurfaceRadiusCard()).
			Background(design.ColorSurfaceSubtle()).
			Border(1, design.ColorBorder()).
			AlignItems(ui.Center).Gap(8).
			Children(func() {
				design.Icon(c, "layers", 15, design.ColorMutedForeground())
				design.MutedLabel(c, "Linked collection was deleted or could not be found")
			})
		return
	}

	cs := a.colState()
	sysProps := db.ParseSystemProps()
	props := collectionPropsForDB(snap, db.ID)
	views := collectionViewsForDB(snap, db.ID)
	rows := collectionRowsForDB(snap, db.ID)
	valMap := buildPropValueMap(snap)

	var activeView model.View
	if len(views) > 0 {
		wantVID := cs.embedActiveViews[blockID]
		activeView = views[0]
		for _, v := range views {
			if v.ID == wantVID {
				activeView = v
				break
			}
		}
		cs.embedActiveViews[blockID] = activeView.ID
	} else {
		activeView = model.View{ID: "embed-default-" + blockID, Name: "Table", ViewType: "table"}
	}

	title := strings.TrimSpace(db.Name)
	if title == "" {
		title = "Untitled"
	}

	card := ui.Column(c).Key("embed-col-card-"+blockID).
		FillWidth().
		Radius(design.SurfaceRadiusCard()).
		Background(design.ColorCard()).
		Border(1, design.ColorBorder()).
		Clip()

	card.Children(func() {
		// Embedded header: Collection name + independent view tabs + "+" add view + "+ New" + "↗" Open collection
		ui.Row(c).
			FillWidth().
			Padding(8, 12).
			Gap(8).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Background(design.ColorSurfaceSubtle()).
			BorderWidth(0, 0, 1, 0).
			BorderColor(design.ColorBorder()).
			Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(1).MinWidth(0).Children(func() {
					design.Icon(c, "layers", 14, design.ColorBrandAccent())
					ui.Text(c, title).
						Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(600).
						TextColor(design.ColorForeground()).SingleLine()

					ui.Box(c).Height(12).Margin(0, 2).Children(func() { design.VerticalSeparator(c) })

					for _, v := range views {
						vw := v
						design.GhostButton("embed-vtab-"+blockID+"-"+vw.ID).
							Size(design.ButtonXs).
							Icon(viewTypeIcon(vw.ViewType)).
							Label(vw.Name).
							Selected(vw.ID == activeView.ID).
							OnClick(func() {
								cs.embedActiveViews[blockID] = vw.ID
								a.st.Invalidate()
							}).
							Render(c).
							Label("Embedded view: " + vw.Name)
					}

					var addVBtn ui.Element
					addVBtn = design.GhostButton("embed-add-v-"+blockID).
						Size(design.ButtonXs).
						Icon("plus").
						Tooltip("Add view").
						OnClick(func() {
							was := cs.addViewOpen && cs.addViewTargetBlock == blockID
							a.closeCollectionPopovers()
							if !was {
								cs.addViewOpen = true
								cs.addViewTargetDB = db.ID
								cs.addViewTargetBlock = blockID
								cs.addViewRect = addVBtn.Bounds()
							}
						}).
						Render(c).
						Label("Add embedded view")
				})

				ui.Row(c).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
					design.GhostButton("embed-new-"+blockID).
						Size(design.ButtonXs).
						Icon("plus").
						Tooltip("New record").
						OnClick(func() {
							a.OpenCollection(db.ID)
							a.createCollectionRecordAndPeek(db.ID, props, "", "")
						}).
						Render(c).
						Label("New embedded record")

					design.GhostButton("embed-open-full-"+blockID).
						Size(design.ButtonXs).
						Icon("external-link").
						Tooltip("Open collection").
						OnClick(func() {
							a.OpenCollection(db.ID)
						}).
						Render(c).
						Label("Open collection")
				})
			})

		// Embedded live view body
		embedVisProps, _, embedShowEdited, embedShowCreated := parseViewVisibleState(activeView, sysProps, props)
		ui.Column(c).FillWidth().Padding(6, 12, 10, 12).Children(func() {
			switch activeView.ViewType {
			case "board":
				a.renderCollectionBoardView(c, snap, db, activeView, sysProps, props, embedVisProps, embedShowEdited, rows, valMap, true)
			case "gallery":
				if len(rows) == 0 {
					ui.Row(c).FillWidth().Padding(16, 12).Center().Gap(8).Children(func() {
						design.MutedLabel(c, "No records yet")
					})
					return
				}
				a.renderCollectionGalleryView(c, snap, db, sysProps, props, embedVisProps, embedShowEdited, rows, valMap, true)
			default:
				a.renderCollectionTable(c, snap, a.st.Prefs(), db, activeView, sysProps, embedShowEdited, embedShowCreated, props, embedVisProps, rows, len(rows), valMap, true)
			}
		})
	})

	// Ensure interactive popovers (add view, select cell, property edit, board groupBy, add group) render inside RouteNote too!
	a.renderAddViewPopover(c, db)
	a.renderBoardGroupByPopover(c, db, views, props)
	a.renderBoardAddGroupPopover(c, db, views, props)
	a.renderSelectCellPopover(c, db, props, valMap)
	a.renderMultiSelectCellPopover(c, db, props, valMap)
	a.renderPropertyEditorPopover(c, db)
}

// --- Side-Peek Drawer (Mounts Exact Same editor.BlockEditor as Standalone Documents!) ---

func (a *App) openCollectionSidePeek(noteID string, focusTitle bool) {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return
	}
	a.flushPeekNote()
	cs := a.colState()
	if cs.peekNoteID != id {
		cs.rightDetailsOpen = false
		cs.showHiddenRecordProps = false
	}
	cs.peekNoteID = id
	cs.peekFocusTitle = focusTitle
	cs.peekLoadedID = ""
	a.ensurePeekNoteLoaded(id)
	a.st.Invalidate()
}

func (a *App) ensurePeekNoteLoaded(noteID string) {
	cs := a.colState()
	if cs.peekLoadedID == noteID {
		return
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	detail, err := ops.GetNote(context.Background(), noteID)
	if err != nil || detail == nil {
		return
	}
	raw := detail.ContentJSON
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = tiptap.EmptyDocBytes()
	}
	cs.peekLoadedID = detail.ID
	cs.peekTitle = detail.Title
	cs.peekContentJSON = append(json.RawMessage(nil), raw...)
	if a.peekEditor != nil {
		a.peekEditor.SetDocument(detail.ID, raw)
	}
}

func (a *App) flushPeekNote() {
	cs := a.colState()
	if cs.peekLoadedID == "" {
		return
	}
	if a.peekEditor != nil {
		a.peekEditor.Flush()
		cs.peekContentJSON = a.peekEditor.GetDocumentJSON()
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	title := cs.peekTitle
	raw := cs.peekContentJSON
	_, _ = ops.UpdateNote(context.Background(), cs.peekLoadedID, noteops.UpdateNoteInput{
		Title:       &title,
		ContentJSON: &raw,
	})
}

func (a *App) renderCollectionSidePeek(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	db model.Database,
	sysProps model.CollectionSystemProps,
	props []model.PropertyDefinition,
	valMap map[string]map[string]model.NotePropertyValue,
) {
	cs := a.colState()
	a.ensurePeekNoteLoaded(cs.peekNoteID)
	rowID := cs.peekNoteID
	isRightLayout := sysProps.EffectiveRecordLayout() == model.RecordLayoutRightDetails

	drawerW := float32(520)
	if isRightLayout && cs.rightDetailsOpen {
		drawerW = 684
	}
	if winW, _ := c.Size(); winW > 360 && drawerW > winW-32 {
		drawerW = max(360, winW-32)
	}

	var rowSummary *noteops.NoteSummary
	for i := range snap.Notes {
		if snap.Notes[i].ID == rowID {
			rowSummary = &snap.Notes[i]
			break
		}
	}
	var updatedAt, createdAt int64
	if rowSummary != nil {
		updatedAt = rowSummary.UpdatedAt
		createdAt = rowSummary.CreatedAt
	} else if sum, ok := a.st.FindNote(rowID); ok {
		updatedAt = sum.UpdatedAt
		createdAt = sum.CreatedAt
	}

	drawer := ui.Column(c).Key("col-side-peek-"+rowID).
		Absolute().
		Top(10).
		Right(10).
		Bottom(10).
		Width(drawerW).
		ZIndex(20).
		Radius(design.SurfaceRadiusPopover()).
		Background(design.ColorSurfaceCard()).
		Border(0.75, design.ColorCardBorder()).
		Clip()
	design.ApplyShadows(drawer, design.ShadowDialog())

	drawer.Children(func() {
		// Top action bar: Collection Name (left) + Details (when Right layout) + Layout + Expand + Delete + Close
		colLabel := strings.TrimSpace(db.Name)
		if colLabel == "" {
			colLabel = "Untitled"
		}
		ui.Row(c).
			FillWidth().
			Height(42).
			Padding(0, 14).
			Gap(4).
			AlignItems(ui.Center).
			BorderWidth(0, 0, 0.5, 0).
			BorderColor(design.ColorSurfaceRim()).
			Shrink(0).
			Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
					design.Icon(c, "layers", 13.5, design.ColorBrandAccent())
					ui.Text(c, truncateRunes(colLabel, 24)).
						SingleLine().
						Shrink(1).
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						FontWeight(500).
						TextColor(design.ColorMutedForeground())
				})

				ui.Spacer(c)

				if isRightLayout {
					detBtn := ui.ButtonBase(c.Key("peek-details-btn")).
						Label("Details").
						Tooltip("Toggle right properties panel").
						Height(26).Padding(0, 8).
						Radius(design.RadiusPill).
						Row().Gap(5).AlignItems(ui.Center).
						FocusRing(false).Cursor(ui.CursorPointer).
						OnClick(func() {
							cs.rightDetailsOpen = !cs.rightDetailsOpen
							a.st.Invalidate()
						})
					if cs.rightDetailsOpen {
						detBtn.Background(design.ColorBrandAccentSoft())
					} else if detBtn.Hovered() {
						detBtn.Background(design.ColorWashHover())
					}
					detFg := design.ColorMutedForeground()
					if cs.rightDetailsOpen {
						detFg = design.ColorBrandAccent()
					}
					detBtn.Children(func() {
						design.Icon(c, "details-panel", 13, detFg)
						ui.Text(c, "Details").Font(theme.UIFamily()).FontSize(11.5).FontWeight(500).TextColor(detFg).SingleLine()
					})
				}

				var layoutBtn ui.Element
				layoutBtn = design.GhostButton("peek-layout-btn").
					Size(design.ButtonXs).
					Label("Layout").
					Tooltip("Customize record layout").
					Selected(cs.layoutMenuOpen).
					OnClick(func() {
						was := cs.layoutMenuOpen
						a.closeCollectionPopovers()
						if !was {
							cs.layoutMenuOpen = true
							cs.layoutMenuDBID = db.ID
							cs.layoutMenuRect = layoutBtn.Bounds()
						}
					}).
					Render(c)

				if sysProps.Content {
					design.GhostButton("peek-expand-full").
						Size(design.ButtonXs).
						Icon("maximize").
						Tooltip("Open in full page").
						OnClick(func() {
							a.flushPeekNote()
							targetID := rowID
							keepDetailsOpen := cs.rightDetailsOpen
							cs.peekNoteID = ""
							cs.peekLoadedID = ""
							_ = a.st.Refresh(context.Background())
							a.OpenNote(targetID)
							cs.rightDetailsOpen = keepDetailsOpen
						}).
						Render(c).
						Label("Open in full page")
				}

				delBtn := ui.ButtonBase(c.Key("peek-delete-rec")).
					Label("Move to Trash").
					Tooltip("Move to Trash").
					Size(26, 26).
					Radius(design.SurfaceRadiusControl()).
					Center().
					FocusRing(false).
					Cursor(ui.CursorPointer).
					OnClick(func() {
						targetID := rowID
						cs.peekNoteID = ""
						cs.peekLoadedID = ""
						a.DeleteNoteToTrash(targetID)
					})
				if delBtn.Hovered() {
					delBtn.Background(design.ColorDestructiveSoft())
				}
				delBtn.Children(func() {
					design.Icon(c, "bin", 13.5, design.ColorDestructive())
				})

				design.GhostButton("peek-close").
					Size(design.ButtonXs).
					Icon("x").
					Tooltip("Close").
					OnClick(func() {
						a.flushPeekNote()
						cs.peekNoteID = ""
						cs.peekLoadedID = ""
						_ = a.st.Refresh(context.Background())
						a.st.Invalidate()
					}).
					Render(c).
					Label("Close")
			})

		// Body: Pure Distraction-Free Document Column + Optional Click-to-Show Right Details Panel
		ui.Row(c).FillWidth().Grow(1).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).FillHeight().Children(func() {
				// Title (+ Top Inline properties ONLY when layout == top_inline!)
				ui.Column(c).FillWidth().Padding(18, 28, 10, 50).Gap(10).Shrink(0).Children(func() {
					prevTitle := cs.peekTitle
					titleInp := ui.TextInputBase(c.Key("peek-title-"+rowID), &cs.peekTitle).
						Label("Record title").
						FillWidth().
						Font(theme.UIFamily()).
						FontSize(24).
						FontWeight(700).
						TextColor(design.ColorForeground()).
						Placeholder("Untitled").
						PlaceholderColor(theme.BlockPlaceholder()).
						CaretColor(theme.Caret()).
						SelectionColor(theme.Selection()).
						FocusRing(false)
					if cs.peekFocusTitle {
						titleInp.Focus()
						cs.peekFocusTitle = false
					}
					if cs.peekTitle != prevTitle {
						a.RenameNote(rowID, cs.peekTitle)
					}
					if titleInp.Submitted() && a.peekEditor != nil {
						a.peekEditor.Focus()
					}

					if !isRightLayout {
						a.renderRecordPropertiesList(c, db, rowID, updatedAt, createdAt, props, valMap[rowID], true, false)
						ui.Box(c).FillWidth().Height(0.5).Margin(4, 0, 0, 0).Background(design.ColorSurfaceRim())
					}
				})

				if sysProps.Content {
					ui.Box(c).Key("peek-editor-host-"+rowID).FillWidth().Grow(1).Shrink(1).MinHeight(180).Children(func() {
						if a.peekEditor == nil {
							a.peekEditor = editor.New(a.buildEditorDeps())
						}
						a.peekEditor.Render(c, contracts.BlockEditorProps{
							NoteID:      rowID,
							InitialJSON: cs.peekContentJSON,
							Compact:     false,
							SidePeek:    true,
							ReadOnly:    false,
							ShowTOC:     false,
							Typography:  prefs.Typography,
							PageWidth:   "full",
							Placeholder: "Press '/' for commands, or start writing…",
							Renderer:    a.renderer,
							OnChange: func(ch contracts.EditorChange) {
								cs.peekContentJSON = append(json.RawMessage(nil), ch.ContentJSON...)
								if ops := a.st.NoteOps(); ops != nil {
									raw := ch.ContentJSON
									_, _ = ops.UpdateNote(context.Background(), rowID, noteops.UpdateNoteInput{
										ContentJSON: &raw,
									})
								}
							},
						})
					})
				} else {
					ui.Column(c).FillWidth().Padding(24, 20).Center().Gap(8).Children(func() {
						design.MutedLabel(c, "Document body is turned off for this collection.")
						design.OutlineButton("peek-enable-content").
							Size(design.ButtonXs).
							Icon("file-text").
							Label("Enable Content").
							OnClick(func() {
								a.toggleCollectionSystemProp(db, "content")
							}).
							Render(c)
					})
				}
			})

			if isRightLayout && cs.rightDetailsOpen {
				a.renderRecordRightDetailsPanel(c, db, sysProps, rowID, updatedAt, createdAt, props, valMap[rowID], true)
			}
		})
	})
}

// renderFullPageRecordProperties mounts clean borderless Notion property rows inside RouteNote
// ONLY when the Collection's record layout is set to "top_inline" (zero gray wrapper box!).
func (a *App) renderFullPageRecordProperties(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	db model.Database,
	note *noteops.NoteDetail,
	colMaxW float32,
	fullWidth bool,
) {
	props := collectionPropsForDB(snap, db.ID)
	valMap := buildPropValueMap(snap)

	ui.Column(c).Key("fullpage-rec-props-"+note.ID).
		FillWidth().
		AlignItems(ui.Center).
		Padding(2, editor.EditorHorizontalPadding, 8, editor.EditorHorizontalPadding).
		Shrink(0).
		Children(func() {
			col := ui.Column(c).FillWidth().Padding(0, editor.EditorTopHandleGutterWidth).Gap(8)
			if !fullWidth {
				col.MaxWidth(colMaxW + 2*editor.EditorTopHandleGutterWidth)
			}
			col.Children(func() {
				a.renderRecordPropertiesList(c, db, note.ID, note.UpdatedAt, note.CreatedAt, props, valMap[note.ID], false, false)
				ui.Box(c).FillWidth().Height(0.5).Margin(2, 0, 0, 0).Background(design.ColorSurfaceRim())
			})
		})
}

// renderCollectionRecordOverlays mounts all interactive record popovers (Select cell, Property editor,
// 3-state Property visibility, and Page Layout switcher) when viewing a Collection record on RouteNote.
func (a *App) renderCollectionRecordOverlays(c *ui.Context, snap state.WorkspaceSnapshot, db model.Database) {
	props := collectionPropsForDB(snap, db.ID)
	valMap := buildPropValueMap(snap)
	a.renderSelectCellPopover(c, db, props, valMap)
	a.renderMultiSelectCellPopover(c, db, props, valMap)
	a.renderPropertyEditorPopover(c, db)
	a.renderRecordPropVisibilityPopover(c, db, props)
	a.renderRecordLayoutPopover(c, db)
}

func (a *App) renderRecordRightDetailsPanel(
	c *ui.Context,
	db model.Database,
	sysProps model.CollectionSystemProps,
	rowID string,
	updatedAt int64,
	createdAt int64,
	props []model.PropertyDefinition,
	rowVals map[string]model.NotePropertyValue,
	inPeek bool,
) {
	cs := a.colState()
	panelW := float32(260)
	prefix := "full-det"
	if inPeek {
		panelW = 232
		prefix = "peek-det"
	}

	panel := ui.Column(c).Key(prefix + "-panel-" + rowID).
		Width(panelW).
		Shrink(0).
		FillHeight().
		Background(design.ColorSurfaceSubtle()).
		BorderWidth(0, 0, 0, 0.5).
		BorderColor(design.ColorSurfaceRim())

	panel.Children(func() {
		sc := ui.Scroll(c).Key(prefix + "-scroll-" + rowID).Grow(1).Shrink(1).MinHeight(0).FillWidth()
		design.ApplyScrollbar(sc, 0)
		sc.Children(func() {
			ui.Column(c).FillWidth().Padding(14, 14, 20, 14).Gap(12).Children(func() {
				// Panel Header: "Details" + quick "Move to top" + Close "×"
				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Text(c, "Details").
						Font(theme.UIFamily()).
						FontSize(11.5).
						FontWeight(600).
						TextColor(design.ColorMutedForeground()).
						SingleLine()
					ui.Row(c).AlignItems(ui.Center).Gap(2).Children(func() {
						design.GhostButton(prefix + "-close").
							Size(design.ButtonXs).
							Width(24).Height(24).
							Icon("x").
							Tooltip("Hide Details").
							OnClick(func() {
								cs.rightDetailsOpen = false
								a.st.Invalidate()
							}).
							Render(c).
							Label("Hide Details")
					})
				})

				a.renderRecordPropertiesList(c, db, rowID, updatedAt, createdAt, props, rowVals, inPeek, true)

				if (sysProps.Edited && updatedAt > 0) || (sysProps.Created && createdAt > 0) {
					ui.Box(c).FillWidth().Height(0.5).Background(design.ColorSurfaceRim())
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						if sysProps.Edited && updatedAt > 0 {
							ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "Last edited").Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground())
								ui.Text(c, formatRelativeTime(updatedAt)).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground())
							})
						}
						if sysProps.Created && createdAt > 0 {
							ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "Created").Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground())
								ui.Text(c, formatRelativeTime(createdAt)).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground())
							})
						}
					})
				}
			})
		})
	})
}

func (a *App) renderRecordPropertiesList(
	c *ui.Context,
	db model.Database,
	rowID string,
	updatedAt int64,
	createdAt int64,
	props []model.PropertyDefinition,
	rowVals map[string]model.NotePropertyValue,
	inPeek bool,
	compactStack bool,
) {
	cs := a.colState()
	prefix := "full"
	if inPeek {
		prefix = "peek"
	}

	var primaryProps, hiddenProps []model.PropertyDefinition
	for _, p := range props {
		if isPropertyVisibleOnRecord(p, rowVals) {
			primaryProps = append(primaryProps, p)
		} else {
			hiddenProps = append(hiddenProps, p)
		}
	}

	renderPropItem := func(prop model.PropertyDefinition, mutedHidden bool) {
		pv := rowVals[prop.ID]
		textVal, boolVal := decodeCellRawValue(prop.Type, pv.ValueJSON)
		vis := parsePropertyRecordVisibility(prop.ConfigJSON)

		renderLabelBtn := func(fillW bool) {
			lblBtn := ui.ButtonBase(c.Key(prefix + "-prop-lbl-" + prop.ID)).
				Label("Property: " + prop.Name).
				Tooltip("Click to configure visibility or edit property").
				Height(26).Padding(0, 6).Radius(6).
				Row().Gap(6).AlignItems(ui.Center).
				FocusRing(false).Cursor(ui.CursorPointer)
			if fillW {
				lblBtn.FillWidth().Justify(ui.SpaceBetween)
			} else {
				lblBtn.Width(132).Shrink(0).Justify(ui.Start)
			}
			lblBtn.OnClick(func() {
				was := cs.recPropMenuOpen && cs.recPropMenuPropID == prop.ID
				a.closeCollectionPopovers()
				if !was {
					cs.recPropMenuOpen = true
					cs.recPropMenuDBID = db.ID
					cs.recPropMenuPropID = prop.ID
					cs.recPropMenuRect = lblBtn.Bounds()
					a.st.Invalidate()
				}
			})
			if lblBtn.Hovered() || (cs.recPropMenuOpen && cs.recPropMenuPropID == prop.ID) {
				lblBtn.Background(design.ColorWashHover())
			}
			lblBtn.Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
					design.Icon(c, propTypeIcon(prop.Type), 12, design.ColorMutedForeground())
					ui.Text(c, prop.Name).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine().Shrink(1)
				})
				if mutedHidden {
					badgeTxt := "Empty"
					if vis == model.PropVisibilityAlwaysHide {
						badgeTxt = "Hidden"
					}
					ui.Text(c, badgeTxt).Font(theme.UIFamily()).FontSize(10).TextColor(design.ColorPlaceholder()).SingleLine().Shrink(0)
				}
			})
		}

		renderValueControl := func(rowHovered bool) {
			switch prop.Type {
			case "checkbox":
				next := !boolVal
				design.Checkbox(c, boolVal,
					design.WithCheckboxID(prefix+"-cb-"+rowID+"-"+prop.ID),
					design.WithSurfaceStyle(),
					design.WithCheckboxOnClick(func() { a.saveCollectionCellValue(rowID, prop, "", next) }),
				)
			case "select", "status":
				opts := parsePropertyOptionsOrdered(prop.ConfigJSON)
				optLabel, optColor := resolveSelectOptionDisplay(opts, textVal)
				selBtn := ui.ButtonBase(c.Key(prefix + "-sel-" + rowID + "-" + prop.ID)).
					Label(prefix + "-select-" + prop.Name).
					Height(26).Padding(0, 6).Radius(6).
					Row().AlignItems(ui.Center).
					FocusRing(false).Cursor(ui.CursorPointer)
				selBtn.OnClick(func() {
					wasSame := cs.selectCellRow == rowID && cs.selectCellProp == prop.ID
					a.closeCollectionPopovers()
					if !wasSame {
						cs.selectCellRow = rowID
						cs.selectCellProp = prop.ID
						cs.selectCellRect = selBtn.Bounds()
						cs.selectNewOpt = ""
						a.st.Invalidate()
					}
				})
				if selBtn.Hovered() {
					selBtn.Background(design.ColorWashHover())
				}
				selBtn.Children(func() {
					if optLabel != "" {
						renderSemanticPill(c, optLabel, optColor)
					} else {
						ui.Text(c, "Empty").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
					}
				})
			case "multi_select":
				ids := decodeMultiSelectIDs(pv.ValueJSON)
				opts := parsePropertyOptionsOrdered(prop.ConfigJSON)
				msBtn := ui.ButtonBase(c.Key(prefix + "-ms-" + rowID + "-" + prop.ID)).
					Label(prefix + "-select-" + prop.Name).
					Grow(1).MinHeight(26).Padding(3, 6).Radius(6).
					Row().Wrap().Gap(4).Justify(ui.Start).AlignItems(ui.Center).
					FocusRing(false).Cursor(ui.CursorPointer)
				msBtn.OnClick(func() {
					wasSame := cs.multiSelectRow == rowID && cs.multiSelectProp == prop.ID
					a.closeCollectionPopovers()
					if !wasSame {
						cs.multiSelectRow = rowID
						cs.multiSelectProp = prop.ID
						cs.multiSelectRect = msBtn.Bounds()
						cs.multiSelectQuery = ""
						cs.multiSelectFocus = true
						a.st.Invalidate()
					}
				})
				if msBtn.Hovered() {
					msBtn.Background(design.ColorWashHover())
				}
				msBtn.Children(func() {
					if len(ids) == 0 {
						ui.Text(c, "Empty").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
						return
					}
					for _, id := range ids {
						if lbl, col := resolveSelectOptionDisplay(opts, id); lbl != "" {
							renderSemanticPill(c, lbl, col)
						}
					}
				})
			case "created_time":
				ui.Row(c).Height(26).Padding(0, 6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, formatPropertyTimestamp(createdAt)).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine()
				})
			case "updated_time":
				ui.Row(c).Height(26).Padding(0, 6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, formatPropertyTimestamp(updatedAt)).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine()
				})
			default:
				editKey := prefix + ":" + rowID
				if cs.editingRowID == editKey && cs.editingPropID == prop.ID {
					inp := ui.TextInputBase(c.Key(prefix+"-inp-"+rowID+"-"+prop.ID), &cs.editingText).
						Grow(1).MinWidth(0).
						Font(theme.UIFamily()).FontSize(design.TextXS).
						TextColor(design.ColorForeground()).
						Placeholder(placeholderForPropType(prop.Type)).PlaceholderColor(design.ColorPlaceholder()).
						CaretColor(theme.Caret()).SelectionColor(theme.Selection()).
						FocusRing(false)
					if cs.editingFocus {
						inp.Focus()
						cs.editingFocus = false
					}
					if inp.Submitted() || inp.FocusLeft() {
						v := cs.editingText
						cs.editingRowID = ""
						cs.editingPropID = ""
						a.saveCollectionCellValue(rowID, prop, v, false)
					} else if inp.Shortcut(0, ui.KeyEscape) {
						cs.editingRowID = ""
						cs.editingPropID = ""
					}
				} else {
					vBtn := ui.ButtonBase(c.Key(prefix+"-val-"+rowID+"-"+prop.ID)).
						Label(prefix+"-edit-"+prop.Name).
						Grow(1).Shrink(1).MinWidth(0).Height(26).Padding(0, 6).Radius(6).
						Row().Justify(ui.Start).AlignItems(ui.Center).
						FocusRing(false).Cursor(ui.CursorText).
						OnClick(func() {
							cs.editingRowID = editKey
							cs.editingPropID = prop.ID
							cs.editingText = textVal
							cs.editingFocus = true
							a.st.Invalidate()
						})
					vHovered := vBtn.Hovered()
					if vHovered {
						vBtn.Background(design.ColorWashHover())
					}
					vBtn.Children(func() {
						if textVal == "" {
							ui.Text(c, "Empty").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
						} else if prop.Type == "url" {
							ui.Text(c, textVal).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(theme.Link()).SingleLine().Shrink(1)
						} else if prop.Type == "number" {
							ui.Text(c, textVal).Font(theme.MonoFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground()).SingleLine().Shrink(1)
						} else {
							ui.Text(c, textVal).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground()).SingleLine().Shrink(1)
						}
					})
					a.renderCellTrailingActionBtn(c, prefix+"-act-"+rowID+"-"+prop.ID, prop, textVal, rowHovered || vHovered)
				}
			}
		}

		if compactStack {
			itemBox := ui.Column(c).Key(prefix+"-prop-row-"+prop.ID).FillWidth().Gap(2).Padding(2, 0)
			itemHovered := itemBox.Hovered()
			itemBox.Children(func() {
				renderLabelBtn(true)
				valRow := ui.Row(c).FillWidth().MinHeight(26).AlignItems(ui.Center).Gap(4)
				valHovered := valRow.Hovered()
				valRow.Children(func() { renderValueControl(itemHovered || valHovered) })
			})
		} else {
			itemRow := ui.Row(c).Key(prefix+"-prop-row-"+prop.ID).FillWidth().MinHeight(30).AlignItems(ui.Center).Gap(8)
			itemHovered := itemRow.Hovered()
			itemRow.Children(func() {
				renderLabelBtn(false)
				valRow := ui.Row(c).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Gap(4)
				valHovered := valRow.Hovered()
				valRow.Children(func() { renderValueControl(itemHovered || valHovered) })
			})
		}
	}

	ui.Column(c).FillWidth().Gap(3).Children(func() {
		for _, p := range primaryProps {
			renderPropItem(p, false)
		}
		if cs.showHiddenRecordProps {
			for _, p := range hiddenProps {
				renderPropItem(p, true)
			}
		}

		// Quiet Notion-style bottom actions: "N hidden properties" expander + "+ Add a property"
		ui.Row(c).FillWidth().Wrap().Gap(4).Padding(2, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			if len(hiddenProps) > 0 {
				noun := "properties"
				if len(hiddenProps) == 1 {
					noun = "property"
				}
				lbl := fmt.Sprintf("%d hidden %s", len(hiddenProps), noun)
				chevronIcon := "chevron-down"
				if cs.showHiddenRecordProps {
					lbl = fmt.Sprintf("Hide %d %s", len(hiddenProps), noun)
					chevronIcon = "chevron-up"
				}
				design.GhostButton(prefix + "-toggle-hidden-props").
					Size(design.ButtonXs).
					Icon(chevronIcon).
					Label(lbl).
					OnClick(func() {
						cs.showHiddenRecordProps = !cs.showHiddenRecordProps
						a.st.Invalidate()
					}).
					Render(c)
			}

			var addBtn ui.Element
			addBtn = design.GhostButton(prefix + "-add-prop").
				Size(design.ButtonXs).
				Icon("plus").
				Label("Add a property").
				OnClick(func() { a.openNewPropertyPopover(db.ID, addBtn.Bounds()) }).
				Render(c)
		})
	})
}

func (a *App) renderRecordPropVisibilityPopover(c *ui.Context, db model.Database, props []model.PropertyDefinition) {
	cs := a.colState()
	if !cs.recPropMenuOpen || cs.recPropMenuDBID != db.ID || cs.recPropMenuPropID == "" {
		return
	}
	var target *model.PropertyDefinition
	for i := range props {
		if props[i].ID == cs.recPropMenuPropID {
			target = &props[i]
			break
		}
	}
	if target == nil {
		cs.recPropMenuOpen = false
		return
	}
	prop := *target
	curVis := parsePropertyRecordVisibility(prop.ConfigJSON)
	anchor := cs.recPropMenuRect
	left, top, fitH, _ := placePopover(c, anchor, design.AlignStart, 224, 210, 320)

	ui.Overlay(c, func() {
		design.NewPopover("col-rec-prop-menu").
			Menu().
			Width(224).
			Fit(fitH).
			OnClickOutside(func() {
				cs.recPropMenuOpen = false
				cs.recPropMenuPropID = ""
			}).
			Render(c, func(c *ui.Context) {
				design.MenuLabel(c, "Property visibility")
				for _, item := range []struct {
					key   string
					label string
				}{
					{model.PropVisibilityAlwaysShow, "Always show"},
					{model.PropVisibilityHideWhenEmpty, "Hide when empty"},
					{model.PropVisibilityAlwaysHide, "Always hide"},
				} {
					it := item
					design.NewMenuItem("rpv-" + it.key).
						Label(it.label).
						Checked(curVis == it.key).
						OnClick(func() {
							cs.recPropMenuOpen = false
							cs.recPropMenuPropID = ""
							a.setPropertyRecordVisibility(prop, it.key)
						}).
						Render(c)
				}
				design.MenuSeparator(c)
				design.NewMenuItem("rpv-edit").
					Icon("pencil").
					Label("Edit property…").
					OnClick(func() {
						cs.recPropMenuOpen = false
						cs.recPropMenuPropID = ""
						a.openEditPropertyPopover(db.ID, prop, anchor)
					}).
					Render(c)
			}).
			Absolute().Left(left).Top(top)
	})
}

func (a *App) renderRecordLayoutPopover(c *ui.Context, db model.Database) {
	cs := a.colState()
	if !cs.layoutMenuOpen || cs.layoutMenuDBID != db.ID {
		return
	}
	curLayout := db.ParseSystemProps().EffectiveRecordLayout()
	left, top, fitH, _ := placePopover(c, cs.layoutMenuRect, design.AlignEnd, 244, 150, 260)

	ui.Overlay(c, func() {
		design.NewPopover("col-rec-layout-menu").
			Menu().
			Width(244).
			Fit(fitH).
			OnClickOutside(func() { cs.layoutMenuOpen = false }).
			Render(c, func(c *ui.Context) {
				design.MenuLabel(c, "Customize page layout")
				design.NewMenuItem("rl-right").
					Icon("details-panel").
					Label("Right panel (click to show)").
					Checked(curLayout == model.RecordLayoutRightDetails).
					OnClick(func() {
						cs.layoutMenuOpen = false
						a.setCollectionRecordLayout(db, model.RecordLayoutRightDetails)
					}).
					Render(c)
				design.NewMenuItem("rl-top").
					Icon("sliders-horizontal").
					Label("Top inline (above content)").
					Checked(curLayout == model.RecordLayoutTopInline).
					OnClick(func() {
						cs.layoutMenuOpen = false
						a.setCollectionRecordLayout(db, model.RecordLayoutTopInline)
					}).
					Render(c)
			}).
			Absolute().Left(left).Top(top)
	})
}

func (a *App) setPropertyRecordVisibility(prop model.PropertyDefinition, visibility string) {
	ops := a.st.NoteOps()
	if ops == nil || prop.ID == "" {
		return
	}
	opts := parsePropertyOptionsOrdered(prop.ConfigJSON)
	cfg := encodePropertyConfig(opts, visibility, isOptionBasedPropType(prop.Type))
	if _, err := ops.UpdateProperty(context.Background(), prop.ID, noteops.UpdatePropertyInput{
		ConfigJSON: &cfg,
	}); err != nil {
		a.ToastError("Failed to update property visibility", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) setCollectionRecordLayout(db model.Database, layout string) {
	ops := a.st.NoteOps()
	if ops == nil || db.ID == "" {
		return
	}
	sp := db.ParseSystemProps()
	if layout == model.RecordLayoutTopInline {
		sp.RecordLayout = model.RecordLayoutTopInline
	} else {
		sp.RecordLayout = model.RecordLayoutRightDetails
		a.colState().rightDetailsOpen = false
	}
	encoded := model.EncodeCollectionSystemProps(sp)
	if _, err := ops.UpdateDatabaseByID(context.Background(), db.ID, noteops.UpdateDatabaseInput{
		SystemPropsJSON: &encoded,
	}); err != nil {
		a.ToastError("Failed to update record layout", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
}

// --- Per-View Properties Column Toggles Popover ("Shown in view") ---

func (a *App) renderCollectionPropsPopover(
	c *ui.Context,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	props []model.PropertyDefinition,
) {
	cs := a.colState()
	if !cs.propsMenuOpen {
		return
	}
	_, hiddenSet, showEdited, showCreated := parseViewVisibleState(activeView, sysProps, props)
	left, top, fitH, _ := placePopover(c, cs.propsMenuRect, design.AlignEnd, 248, 280, 420)

	ui.Overlay(c, func() {
		design.NewPopover("col-props-popover").
			Padded().
			Width(248).
			Fit(fitH).
			OnClickOutside(func() { cs.propsMenuOpen = false }).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Row(c).FillWidth().Padding(2, 6, 4, 6).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						ui.Text(c, "Shown in view").
							Font(theme.UIFamily()).
							FontSize(11).
							FontWeight(600).
							TextColor(design.ColorMutedForeground())
					})

					renderToggleRow := func(key, label, icon string, shown bool, propKey string) {
						rowBtn := ui.ButtonBase(c.Key(key)).
							Label("Toggle in view: " + label).
							FillWidth().
							Height(30).
							Padding(0, 8).
							Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
							Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							OnClick(func() {
								a.toggleViewPropertyVisibility(db, activeView, sysProps, props, propKey)
							})
						if rowBtn.Hovered() {
							rowBtn.Background(design.ColorWashHover())
						}
						rowBtn.Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(1).MinWidth(0).Children(func() {
								design.Icon(c, icon, 13, design.ColorMutedForeground())
								ui.Text(c, label).
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									TextColor(design.ColorForeground()).
									SingleLine().
									Shrink(1)
							})
							if shown {
								design.Icon(c, "eye", 13.5, design.ColorBrandAccent())
							} else {
								design.Icon(c, "eye-off", 13.5, design.ColorMutedForeground())
							}
						})
					}

					for _, p := range props {
						prop := p
						renderToggleRow("pm-vis-"+prop.ID, prop.Name, propTypeIcon(prop.Type), !hiddenSet[prop.ID], prop.ID)
					}

					if len(props) > 0 {
						design.Separator(c)
					}
					renderToggleRow("pm-vis-edited", "Last edited", "clock", showEdited, viewSysPropEdited)
					renderToggleRow("pm-vis-created", "Created", "calendar", showCreated, viewSysPropCreated)

					design.Separator(c)
					design.GhostButton("pm-new-prop").
						Size(design.ButtonXs).
						Icon("plus").
						Label("New property").
						OnClick(func() {
							anchor := cs.propsMenuRect
							cs.propsMenuOpen = false
							a.openNewPropertyPopover(db.ID, anchor)
						}).
						Render(c).
						FillWidth()
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

// --- Inline Anchored Property Popover (Replaces heavy centered modal!) ---

func (a *App) openNewPropertyPopover(dbID string, anchor ui.Rect) {
	cs := a.colState()
	a.closeCollectionPopovers()
	cs.propEditorOpen = true
	cs.propEditorRect = anchor
	cs.propEditorDBID = dbID
	cs.propEditorPropID = ""
	cs.propEditorName = ""
	cs.propEditorType = "text"
	cs.propEditorVisibility = model.PropVisibilityAlwaysShow
	cs.propEditorOpts = nil
	cs.propEditorNewOpt = ""
	cs.propEditorFocus = true
	a.st.Invalidate()
}

func (a *App) openEditPropertyPopover(dbID string, prop model.PropertyDefinition, anchor ui.Rect) {
	cs := a.colState()
	a.closeCollectionPopovers()
	cs.propEditorOpen = true
	cs.propEditorRect = anchor
	cs.propEditorDBID = dbID
	cs.propEditorPropID = prop.ID
	cs.propEditorName = prop.Name
	cs.propEditorType = prop.Type
	cs.propEditorVisibility = parsePropertyRecordVisibility(prop.ConfigJSON)
	cs.propEditorOpts = parsePropertyOptionsOrdered(prop.ConfigJSON)
	cs.propEditorNewOpt = ""
	cs.propEditorFocus = true
	a.st.Invalidate()
}

func (a *App) renderPropertyEditorPopover(c *ui.Context, db model.Database) {
	cs := a.colState()
	if !cs.propEditorOpen || cs.propEditorDBID != db.ID {
		return
	}
	isEdit := cs.propEditorPropID != ""
	title := "New property"
	if isEdit {
		title = "Edit property"
	}
	closePop := func() {
		cs.propEditorOpen = false
	}
	addDraftOpt := func() {
		lbl := strings.TrimSpace(cs.propEditorNewOpt)
		if lbl == "" {
			return
		}
		col := collectionSemanticPalette[len(cs.propEditorOpts)%len(collectionSemanticPalette)]
		grp := ""
		if cs.propEditorType == "status" {
			grp = inferStatusGroup(lbl)
		}
		cs.propEditorOpts = append(cs.propEditorOpts, collectionPropDraftOption{
			ID:    newOptionID(),
			Label: lbl,
			Color: col,
			Group: grp,
		})
		cs.propEditorNewOpt = ""
		a.st.Invalidate()
	}
	save := func() {
		ops := a.st.NoteOps()
		if ops == nil {
			closePop()
			return
		}
		name := strings.TrimSpace(cs.propEditorName)
		if name == "" {
			name = propTypeLabel(cs.propEditorType)
		}
		hasOptions := isOptionBasedPropType(cs.propEditorType)
		// Auto-commit pending option draft if user typed one before hitting Save.
		if hasOptions && strings.TrimSpace(cs.propEditorNewOpt) != "" {
			addDraftOpt()
		}
		if cs.propEditorType == "status" && len(cs.propEditorOpts) == 0 {
			cs.propEditorOpts = defaultStatusDraftOptions()
		}
		cfgJSON := encodePropertyConfig(cs.propEditorOpts, cs.propEditorVisibility, hasOptions)
		if isEdit {
			t := cs.propEditorType
			_, err := ops.UpdateProperty(context.Background(), cs.propEditorPropID, noteops.UpdatePropertyInput{
				Name:       &name,
				Type:       &t,
				ConfigJSON: &cfgJSON,
			})
			if err != nil {
				a.ToastError("Failed to update property", err.Error())
				return
			}
		} else {
			dbIDCopy := db.ID
			_, err := ops.CreateProperty(context.Background(), noteops.CreatePropertyInput{
				DatabaseID: &dbIDCopy,
				Name:       name,
				Type:       cs.propEditorType,
				ConfigJSON: cfgJSON,
			})
			if err != nil {
				a.ToastError("Failed to create property", err.Error())
				return
			}
		}
		closePop()
		_ = a.st.Refresh(context.Background())
	}

	anchor := cs.propEditorRect
	if anchor.W <= 0 {
		winW, _ := c.Size()
		if winW <= 0 {
			winW = 1024
		}
		anchor = ui.Rect{X: winW - 64, Y: 132, W: 28, H: 28}
	}
	estH := float32(340)
	if isOptionBasedPropType(cs.propEditorType) {
		estH = 500
	}
	left, top, fitH, _ := placePopover(c, anchor, design.AlignStart, 324, estH, 660)

	ui.Overlay(c, func() {
		design.NewPopover("col-prop-editor-popover").
			Padded().
			Width(324).
			Fit(fitH).
			OnClickOutside(closePop).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					// 1. Header label ("New property" or "Edit property")
					ui.Text(c, title).
						Font(theme.UIFamily()).
						FontSize(11.5).
						FontWeight(600).
						TextColor(design.ColorMutedForeground())

					// 2. Auto-focused Property Name TextField (submits on Enter!)
					design.NewField("pe-name-field").
						Size(design.FieldSm).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("pe-name-field:input"), &cs.propEditorName).
								Label("Property name…").
								Grow(1).
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorForeground()).
								Placeholder("Property name…").
								PlaceholderColor(design.ColorPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								OnSubmit(func() { save() })
							if cs.propEditorFocus {
								in.Focus()
								cs.propEditorFocus = false
							}
						})

					// 3. Compact Notion-style 2-column grid of all 12 property types with icons & active checkmark
					ui.Column(c).FillWidth().Gap(3).Children(func() {
						ui.Text(c, "Type").
							Font(theme.UIFamily()).
							FontSize(10.5).
							FontWeight(500).
							TextColor(design.ColorMutedForeground())
						for start := 0; start < len(collectionPropTypes); start += 2 {
							end := min(len(collectionPropTypes), start+2)
							ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
								for idx := start; idx < end; idx++ {
									m := collectionPropTypes[idx]
									selected := cs.propEditorType == m.Key
									rowBtn := ui.ButtonBase(c.Key("pe-type-" + m.Key)).
										Label("Type: " + m.Label).
										Grow(1).Shrink(1).Basis(0).MinWidth(0).
										Height(27).
										Padding(0, 7).
										Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
										Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(4).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										OnClick(func() {
											cs.propEditorType = m.Key
											if m.Key == "status" && len(cs.propEditorOpts) == 0 {
												cs.propEditorOpts = defaultStatusDraftOptions()
											}
											a.st.Invalidate()
										})
									if selected {
										rowBtn.Background(design.ColorWashActive())
									} else if rowBtn.Hovered() {
										rowBtn.Background(design.ColorWashHover())
									}
									rowBtn.Children(func() {
										icCol := design.ColorMutedForeground()
										if selected {
											icCol = design.ColorBrandAccent()
										}
										ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(1).MinWidth(0).Children(func() {
											design.Icon(c, m.Icon, 13, icCol)
											ui.Text(c, m.Label).
												Font(theme.UIFamily()).
												FontSize(11.5).
												FontWeight(500).
												TextColor(design.ColorForeground()).
												SingleLine().
												Shrink(1)
										})
										if selected {
											design.Icon(c, "check", 12, design.ColorBrandAccent())
										}
									})
								}
							})
						}
					})

					// 4. Inline Options Builder (when type == "select" | "multi_select" | "status")
					if isOptionBasedPropType(cs.propEditorType) {
						design.Separator(c)
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							ui.Text(c, "Options").
								Font(theme.UIFamily()).
								FontSize(10.5).
								FontWeight(500).
								TextColor(design.ColorMutedForeground())

							for idx := range cs.propEditorOpts {
								i := idx
								opt := cs.propEditorOpts[i]
								_, _, dotFg := design.SemanticTagColors(opt.Color)
								ui.Row(c).Key("pe-opt-"+opt.ID).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
									dot := ui.ButtonBase(c.Key("pe-opt-col-" + opt.ID)).
										Label("Change color: " + opt.Label).
										Size(18, 18).Radius(9).Center().
										FocusRing(false).Cursor(ui.CursorPointer).
										OnClick(func() {
											cs.propEditorOpts[i].Color = nextSemanticColor(cs.propEditorOpts[i].Color)
											a.st.Invalidate()
										})
									if dot.Hovered() {
										dot.Background(design.ColorWashHover())
									}
									dot.Children(func() {
										ui.Box(c).Size(9, 9).Radius(4.5).Background(dotFg)
									})

									renderSemanticPill(c, opt.Label, opt.Color)
									ui.Spacer(c)

									design.GhostButton("pe-opt-rm-" + opt.ID).
										Size(design.ButtonXs).
										Icon("x").
										Tooltip("Remove option").
										OnClick(func() {
											cs.propEditorOpts = append(cs.propEditorOpts[:i], cs.propEditorOpts[i+1:]...)
											a.st.Invalidate()
										}).
										Render(c).
										Label("Remove option: " + opt.Label)
								})
							}

							ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
								design.TextField(c, "pe-new-opt", &cs.propEditorNewOpt, "Add option…",
									design.WithFieldSize(design.FieldSm),
									design.WithOnSubmit(func(string) { addDraftOpt() }),
								).Grow(1).MinWidth(0)
								design.OutlineButton("pe-add-opt-btn").
									Size(design.ButtonXs).
									Icon("plus").
									Label("Add").
									OnClick(addDraftOpt).
									Render(c)
							})
						})
					}

					// 5. Action footer: Delete (when editing) + Cancel + Save
					design.Separator(c)
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
						if isEdit {
							delBtn := ui.ButtonBase(c.Key("pe-delete")).
								Label("Delete").
								Height(26).Padding(0, 8).
								Radius(design.SurfaceRadiusControl()).
								Row().Gap(5).AlignItems(ui.Center).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								OnClick(func() {
									ops := a.st.NoteOps()
									pid := cs.propEditorPropID
									closePop()
									if ops != nil {
										if err := ops.DeleteProperty(context.Background(), pid, false); err != nil {
											a.ToastError("Failed to delete property", err.Error())
											return
										}
										_ = a.st.Refresh(context.Background())
										a.ToastSuccess("Property deleted")
									}
								})
							if delBtn.Hovered() {
								delBtn.Background(design.ColorDestructiveSoft())
							}
							delBtn.Children(func() {
								design.Icon(c, "trash-2", 12.5, design.ColorDestructive())
								ui.Text(c, "Delete").
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FontWeight(500).
									TextColor(design.ColorDestructive()).
									SingleLine()
							})
						} else {
							ui.Box(c).Width(1)
						}

						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							design.GhostButton("pe-cancel").Size(design.ButtonXs).Label("Cancel").OnClick(closePop).Render(c)
							design.PrimaryButton("pe-save").Size(design.ButtonXs).Label("Save").OnClick(save).Render(c)
						})
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

// --- Inline Select Cell Popover (with instant "Add option…"!) ---

func (a *App) renderSelectCellPopover(
	c *ui.Context,
	db model.Database,
	props []model.PropertyDefinition,
	valMap map[string]map[string]model.NotePropertyValue,
) {
	cs := a.colState()
	if cs.selectCellRow == "" || cs.selectCellProp == "" {
		return
	}
	var prop *model.PropertyDefinition
	for i := range props {
		if props[i].ID == cs.selectCellProp {
			prop = &props[i]
			break
		}
	}
	if prop == nil {
		cs.selectCellRow = ""
		cs.selectCellProp = ""
		return
	}
	opts := parsePropertyOptionsOrdered(prop.ConfigJSON)
	curVal, _ := decodeCellRawValue(prop.Type, valMap[cs.selectCellRow][prop.ID].ValueJSON)
	rowID := cs.selectCellRow
	propCopy := *prop

	addAndSelectOption := func() {
		lbl := strings.TrimSpace(cs.selectNewOpt)
		if lbl == "" {
			return
		}
		ops := a.st.NoteOps()
		if ops == nil {
			return
		}
		grp := ""
		if propCopy.Type == "status" {
			grp = inferStatusGroup(lbl)
		}
		newOpt := collectionPropDraftOption{
			ID:    newOptionID(),
			Label: lbl,
			Color: collectionSemanticPalette[len(opts)%len(collectionSemanticPalette)],
			Group: grp,
		}
		updatedOpts := append(opts, newOpt)
		cfg := encodePropertyConfig(updatedOpts, parsePropertyRecordVisibility(propCopy.ConfigJSON), true)
		if _, err := ops.UpdateProperty(context.Background(), propCopy.ID, noteops.UpdatePropertyInput{
			ConfigJSON: &cfg,
		}); err != nil {
			a.ToastError("Failed to add option", err.Error())
			return
		}
		a.saveCollectionCellValue(rowID, propCopy, newOpt.ID, false)
		cs.selectCellRow = ""
		cs.selectCellProp = ""
		cs.selectNewOpt = ""
	}

	renderOptRow := func(c *ui.Context, opt collectionPropDraftOption) {
		active := curVal == opt.ID || curVal == opt.Label
		rowBtn := ui.ButtonBase(c.Key("sel-opt-"+opt.ID)).
			Label("Option: " + opt.Label).
			FillWidth().Height(28).Padding(0, 6).Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
			Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
			FocusRing(false).Cursor(ui.CursorPointer).
			OnClick(func() {
				a.saveCollectionCellValue(rowID, propCopy, opt.ID, false)
				cs.selectCellRow = ""
				cs.selectCellProp = ""
			})
		if rowBtn.Hovered() || active {
			rowBtn.Background(design.ColorWashHover())
		}
		rowBtn.Children(func() {
			renderSemanticPill(c, opt.Label, opt.Color)
			if active {
				design.Icon(c, "check", 13, design.ColorBrandAccent())
			}
		})
	}

	left, top, fitH, _ := placePopover(c, cs.selectCellRect, design.AlignStart, 232, 260, 360)
	ui.Overlay(c, func() {
		design.NewPopover("col-select-cell-pop").
			Padded().
			Width(232).
			Fit(fitH).
			OnClickOutside(func() {
				cs.selectCellRow = ""
				cs.selectCellProp = ""
				cs.selectNewOpt = ""
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					if propCopy.Type == "status" {
						groups := []struct {
							key   string
							label string
						}{
							{model.StatusGroupTodo, "To-do"},
							{model.StatusGroupInProgress, "In progress"},
							{model.StatusGroupComplete, "Complete"},
						}
						for _, g := range groups {
							var groupOpts []collectionPropDraftOption
							for _, o := range opts {
								if effectiveStatusGroup(o) == g.key {
									groupOpts = append(groupOpts, o)
								}
							}
							if len(groupOpts) == 0 {
								continue
							}
							ui.Text(c, g.label).
								Font(theme.UIFamily()).
								FontSize(10.5).
								FontWeight(600).
								TextColor(design.ColorMutedForeground()).
								Padding(2, 6, 0, 6)
							for _, o := range groupOpts {
								renderOptRow(c, o)
							}
						}
					} else {
						for _, o := range opts {
							renderOptRow(c, o)
						}
					}
					if curVal != "" {
						design.GhostButton("sel-opt-clear").
							Size(design.ButtonXs).
							Label("Clear").
							OnClick(func() {
								a.saveCollectionCellValue(rowID, propCopy, "", false)
								cs.selectCellRow = ""
								cs.selectCellProp = ""
							}).
							Render(c).FillWidth()
					}
					design.Separator(c)
					ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
						design.TextField(c, "sel-new-opt-in", &cs.selectNewOpt, "Add option…",
							design.WithFieldSize(design.FieldSm),
							design.WithOnSubmit(func(string) { addAndSelectOption() }),
						).Grow(1).MinWidth(0)
						design.OutlineButton("sel-new-opt-ok").
							Size(design.ButtonXs).
							Icon("plus").
							OnClick(addAndSelectOption).
							Render(c).
							Label("Add option")
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
	_ = db
}

// --- Inline Multi-select Cell Popover (selected pills with × removal + search/create on Enter + rapid checkmark toggle!) ---

func (a *App) renderMultiSelectCellPopover(
	c *ui.Context,
	db model.Database,
	props []model.PropertyDefinition,
	valMap map[string]map[string]model.NotePropertyValue,
) {
	cs := a.colState()
	if cs.multiSelectRow == "" || cs.multiSelectProp == "" {
		return
	}
	var prop *model.PropertyDefinition
	for i := range props {
		if props[i].ID == cs.multiSelectProp {
			prop = &props[i]
			break
		}
	}
	if prop == nil || prop.Type != "multi_select" {
		cs.multiSelectRow = ""
		cs.multiSelectProp = ""
		return
	}

	rowID := cs.multiSelectRow
	propCopy := *prop
	opts := parsePropertyOptionsOrdered(propCopy.ConfigJSON)
	selectedIDs := decodeMultiSelectIDs(valMap[rowID][propCopy.ID].ValueJSON)
	selectedSet := make(map[string]bool, len(selectedIDs))
	for _, id := range selectedIDs {
		selectedSet[id] = true
	}

	removeOption := func(targetID string) {
		next := make([]string, 0, len(selectedIDs))
		for _, id := range selectedIDs {
			if id != targetID {
				next = append(next, id)
			}
		}
		cs.multiSelectFocus = true
		a.saveMultiSelectCellValue(rowID, propCopy, next)
	}

	toggleOption := func(targetID string) {
		if selectedSet[targetID] {
			removeOption(targetID)
			return
		}
		cs.multiSelectFocus = true
		next := append(append([]string(nil), selectedIDs...), targetID)
		a.saveMultiSelectCellValue(rowID, propCopy, next)
	}

	submitSearchOrCreate := func() {
		q := strings.TrimSpace(cs.multiSelectQuery)
		if q == "" {
			return
		}
		for _, o := range opts {
			if strings.EqualFold(strings.TrimSpace(o.Label), q) {
				if !selectedSet[o.ID] {
					next := append(append([]string(nil), selectedIDs...), o.ID)
					a.saveMultiSelectCellValue(rowID, propCopy, next)
				}
				cs.multiSelectQuery = ""
				cs.multiSelectFocus = true
				a.st.Invalidate()
				return
			}
		}
		ops := a.st.NoteOps()
		if ops == nil {
			return
		}
		newOpt := collectionPropDraftOption{
			ID:    newOptionID(),
			Label: q,
			Color: collectionSemanticPalette[len(opts)%len(collectionSemanticPalette)],
		}
		updatedOpts := append(opts, newOpt)
		cfg := encodePropertyConfig(updatedOpts, parsePropertyRecordVisibility(propCopy.ConfigJSON), true)
		if _, err := ops.UpdateProperty(context.Background(), propCopy.ID, noteops.UpdatePropertyInput{
			ConfigJSON: &cfg,
		}); err != nil {
			a.ToastError("Failed to add option", err.Error())
			return
		}
		next := append(append([]string(nil), selectedIDs...), newOpt.ID)
		a.saveMultiSelectCellValue(rowID, propCopy, next)
		cs.multiSelectQuery = ""
		cs.multiSelectFocus = true
	}

	queryTrim := strings.TrimSpace(cs.multiSelectQuery)
	queryLower := strings.ToLower(queryTrim)
	var filteredOpts []collectionPropDraftOption
	exactMatchExists := false
	for _, o := range opts {
		if strings.EqualFold(strings.TrimSpace(o.Label), queryTrim) {
			exactMatchExists = true
		}
		if queryLower == "" || strings.Contains(strings.ToLower(o.Label), queryLower) {
			filteredOpts = append(filteredOpts, o)
		}
	}

	left, top, fitH, _ := placePopover(c, cs.multiSelectRect, design.AlignStart, 268, 280, 380)
	ui.Overlay(c, func() {
		design.NewPopover("col-multiselect-cell-pop").
			Padded().
			Width(268).
			Fit(fitH).
			OnClickOutside(func() {
				cs.multiSelectRow = ""
				cs.multiSelectProp = ""
				cs.multiSelectQuery = ""
				cs.multiSelectFocus = false
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					// Top area: currently selected pills with × remove button + search/create input
					if len(selectedIDs) > 0 {
						ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
							for _, sid := range selectedIDs {
								id := sid
								lbl, colName := resolveSelectOptionDisplay(opts, id)
								if lbl == "" {
									continue
								}
								bg, fg, dot := design.SemanticTagColors(colName)
								ui.Row(c).Key("ms-sel-pill-"+id).
									Padding(2, 4, 2, 8).
									Radius(design.RadiusPill).
									Background(bg).
									AlignItems(ui.Center).
									Gap(4).
									Shrink(0).
									Children(func() {
										ui.Box(c).Size(6, 6).Radius(3).Background(dot).Shrink(0)
										ui.Text(c, lbl).Font(theme.UIFamily()).FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
										rmBtn := ui.ButtonBase(c.Key("ms-rm-" + id)).
											Label("Remove option: " + lbl).
											Tooltip("Remove " + lbl).
											Size(16, 16).
											Radius(design.RadiusPill).
											Center().
											KeepFocus().
											FocusRing(false).
											Cursor(ui.CursorPointer).
											OnClick(func() {
												removeOption(id)
											})
										if rmBtn.Hovered() {
											rmBtn.Background(design.ColorWashActive())
										}
										rmBtn.Children(func() {
											design.Icon(c, "x", 10, fg)
										})
									})
							}
						})
					}

					design.NewField("ms-search-in").
						Size(design.FieldSm).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("ms-search-in:input"), &cs.multiSelectQuery).
								Label("Search or create option…").
								Grow(1).
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorForeground()).
								Placeholder("Search or create option…").
								PlaceholderColor(design.ColorPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								OnSubmit(func() { submitSearchOrCreate() })
							if cs.multiSelectFocus {
								in.Focus()
								cs.multiSelectFocus = false
							}
						})

					design.Separator(c)

					// Below: filtered list of all options with checkmarks (✓) for rapid toggling without closing
					if len(filteredOpts) == 0 && queryTrim == "" {
						design.MutedLabel(c, "Type an option name and press Enter to create.")
					}
					for _, o := range filteredOpts {
						opt := o
						active := selectedSet[opt.ID]
						rowBtn := ui.ButtonBase(c.Key("ms-opt-" + opt.ID)).
							Label("Toggle option: " + opt.Label).
							FillWidth().Height(28).Padding(0, 6).Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
							Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
							KeepFocus().
							FocusRing(false).Cursor(ui.CursorPointer).
							OnClick(func() {
								toggleOption(opt.ID)
							})
						if rowBtn.Hovered() || active {
							rowBtn.Background(design.ColorWashHover())
						}
						rowBtn.Children(func() {
							renderSemanticPill(c, opt.Label, opt.Color)
							if active {
								design.Icon(c, "check", 13, design.ColorBrandAccent())
							}
						})
					}

					if queryTrim != "" && !exactMatchExists {
						createBtn := ui.ButtonBase(c.Key("ms-create-opt")).
							Label("Create option: " + queryTrim).
							FillWidth().Height(28).Padding(0, 6).Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
							Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
							KeepFocus().
							FocusRing(false).Cursor(ui.CursorPointer).
							OnClick(submitSearchOrCreate)
						if createBtn.Hovered() {
							createBtn.Background(design.ColorWashHover())
						}
						createBtn.Children(func() {
							design.Icon(c, "plus", 12.5, design.ColorBrandAccent())
							ui.Text(c, fmt.Sprintf("Create %q", queryTrim)).
								Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(500).TextColor(design.ColorForeground()).SingleLine()
						})
					}
				})
			}).
			Absolute().Left(left).Top(top)
	})
	_ = db
}

// --- Generic 2-Step Filter Popover ---

func (a *App) renderCollectionFilterPopover(c *ui.Context, props []model.PropertyDefinition) {
	cs := a.colState()
	if !cs.filterOpen {
		return
	}
	var filterable []model.PropertyDefinition
	for _, p := range props {
		if isOptionBasedPropType(p.Type) || p.Type == "checkbox" {
			filterable = append(filterable, p)
		}
	}

	left, top, fitH, _ := placePopover(c, cs.filterRect, design.AlignEnd, 240, 260, 360)
	ui.Overlay(c, func() {
		design.NewPopover("col-filter-popover").
			Padded().
			Width(240).
			Fit(fitH).
			OnClickOutside(func() {
				cs.filterOpen = false
				cs.filterStep = 0
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					if cs.filterStep == 0 || cs.filterPropID == "" {
						ui.Text(c, "Filter by property").Font(theme.UIFamily()).FontSize(11.5).FontWeight(600).TextColor(design.ColorMutedForeground())
						if len(filterable) == 0 {
							design.MutedLabel(c, "Add a Select or Checkbox property first.")
							return
						}
						for _, p := range filterable {
							prop := p
							design.NewMenuItem("flt-p-"+prop.ID).
								Icon(propTypeIcon(prop.Type)).
								Label(prop.Name).
								Submenu(true).
								OnClick(func() {
									cs.filterPropID = prop.ID
									cs.filterStep = 1
									a.st.Invalidate()
								}).
								Render(c)
						}
						return
					}

					var activeProp *model.PropertyDefinition
					for i := range filterable {
						if filterable[i].ID == cs.filterPropID {
							activeProp = &filterable[i]
							break
						}
					}
					if activeProp == nil {
						cs.filterStep = 0
						return
					}
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
						design.GhostButton("flt-back").
							Size(design.ButtonXs).
							Icon("chevron-left").
							OnClick(func() {
								cs.filterStep = 0
								a.st.Invalidate()
							}).
							Render(c).
							Label("Back to properties")
						ui.Text(c, activeProp.Name).Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(600).TextColor(design.ColorForeground())
					})
					if activeProp.Type == "checkbox" {
						design.NewMenuItem("flt-cb-true").Label("Checked").Checked(cs.filterValue == "true").OnClick(func() {
							cs.filterValue = "true"
							cs.filterOpen = false
							a.st.Invalidate()
						}).Render(c)
						design.NewMenuItem("flt-cb-false").Label("Unchecked").Checked(cs.filterValue == "false").OnClick(func() {
							cs.filterValue = "false"
							cs.filterOpen = false
							a.st.Invalidate()
						}).Render(c)
					} else {
						for _, o := range parsePropertyOptionsOrdered(activeProp.ConfigJSON) {
							opt := o
							design.NewMenuItem("flt-opt-"+opt.ID).
								Label(opt.Label).
								Checked(cs.filterValue == opt.ID).
								OnClick(func() {
									cs.filterValue = opt.ID
									cs.filterOpen = false
									a.st.Invalidate()
								}).
								Render(c)
						}
					}
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

// --- Schema-Agnostic Floating Batch Bar (ZERO hardcoded field values!) ---

func (a *App) renderCollectionBatchBar(
	c *ui.Context,
	db model.Database,
	props []model.PropertyDefinition,
) {
	cs := a.colState()
	count := len(cs.selectedRows)
	if count == 0 {
		return
	}
	pillR := design.SurfaceRadiusPopover()
	btnR := design.InnerRadius(pillR, 6)

	ui.Row(c).Key("col-batch-bar-wrap").
		Absolute().Left(0).Right(0).Bottom(20).
		Justify(ui.Center).
		PassThrough().
		Children(func() {
			bar := ui.Row(c).Key("col-batch-bar").
				Padding(6, 10).
				Gap(6).
				Radius(pillR).
				Background(design.ColorPopover()).
				Border(1, design.ColorBorder()).
				AlignItems(ui.Center)
			design.ApplyShadows(bar, design.ShadowPopover())
			bar.Children(func() {
				design.InRaised(func() {
					ui.Text(c, fmt.Sprintf("%d selected", count)).
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						FontWeight(600).
						TextColor(design.ColorForeground()).
						Padding(0, 6).
						SingleLine()

					design.ButtonGroupSeparator(c)

					var editPropBtn ui.Element
					editableProps := editableBatchProps(props)
					editPropBtn = design.OutlineButton("col-batch-edit-prop").
						Size(design.ButtonXs).
						Radius(btnR).
						Icon("sliders-horizontal").
						Label("Edit property").
						Disabled(len(editableProps) == 0).
						OnClick(func() {
							was := cs.batchEditOpen
							a.closeCollectionPopovers()
							if !was {
								cs.batchEditOpen = true
								cs.batchEditPropID = ""
								cs.batchEditValue = ""
								cs.batchEditMultiIDs = nil
								cs.batchEditRect = editPropBtn.Bounds()
							}
						}).
						Render(c)

					design.GhostButton("col-batch-dup").
						Size(design.ButtonXs).
						Radius(btnR).
						Icon("copy").
						Tooltip("Duplicate").
						OnClick(func() {
							a.batchDuplicateCollectionRows()
						}).
						Render(c).
						Label("Duplicate")

					design.GhostButton("col-batch-del").
						Size(design.ButtonXs).
						Radius(btnR).
						Icon("trash-2").
						Tooltip("Delete").
						OnClick(func() {
							a.batchDeleteCollectionRows()
						}).
						Render(c).
						Label("Delete")

					design.ButtonGroupSeparator(c)

					design.GhostButton("col-batch-clear").
						Size(design.ButtonXs).
						Radius(btnR).
						Icon("x").
						Tooltip("Cancel").
						OnClick(func() {
							clear(cs.selectedRows)
							cs.batchEditOpen = false
							a.st.Invalidate()
						}).
						Render(c).
						Label("Cancel")
				})
			})
		})
	_ = db
}

func (a *App) renderBatchEditPropertyPopover(
	c *ui.Context,
	_ model.Database,
	props []model.PropertyDefinition,
) {
	cs := a.colState()
	if !cs.batchEditOpen || len(cs.selectedRows) == 0 {
		return
	}
	editableProps := editableBatchProps(props)
	if len(editableProps) == 0 {
		cs.batchEditOpen = false
		return
	}
	count := len(cs.selectedRows)
	left, top, fitH, _ := placePopover(c, cs.batchEditRect, design.AlignStart, 256, 280, 360)

	ui.Overlay(c, func() {
		design.NewPopover("col-batch-edit-pop").
			Padded().
			Width(256).
			Fit(fitH).
			OnClickOutside(func() {
				cs.batchEditOpen = false
				cs.batchEditPropID = ""
				cs.batchEditMultiIDs = nil
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					// Step 1: Dynamically list THIS Collection's editable custom properties (skipping read-only created_time / updated_time)!
					if cs.batchEditPropID == "" {
						ui.Text(c, "Select property to edit").Font(theme.UIFamily()).FontSize(11.5).FontWeight(600).TextColor(design.ColorMutedForeground())
						for _, p := range editableProps {
							prop := p
							design.NewMenuItem("be-pick-"+prop.ID).
								Icon(propTypeIcon(prop.Type)).
								Label(prop.Name).
								Submenu(true).
								OnClick(func() {
									cs.batchEditPropID = prop.ID
									cs.batchEditValue = ""
									cs.batchEditMultiIDs = nil
									a.st.Invalidate()
								}).
								Render(c).
								Label("Batch edit: " + prop.Name)
						}
						return
					}

					// Step 2: Type-appropriate value editor for the chosen property
					var prop *model.PropertyDefinition
					for i := range editableProps {
						if editableProps[i].ID == cs.batchEditPropID {
							prop = &editableProps[i]
							break
						}
					}
					if prop == nil {
						cs.batchEditPropID = ""
						return
					}
					propCopy := *prop

					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
						design.GhostButton("be-back").
							Size(design.ButtonXs).
							Icon("chevron-left").
							OnClick(func() {
								cs.batchEditPropID = ""
								cs.batchEditMultiIDs = nil
								a.st.Invalidate()
							}).
							Render(c).
							Label("Back to properties")
						ui.Text(c, fmt.Sprintf("Set %s", propCopy.Name)).
							Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(600).TextColor(design.ColorForeground())
					})

					switch propCopy.Type {
					case "select", "status":
						opts := parsePropertyOptionsOrdered(propCopy.ConfigJSON)
						for _, o := range opts {
							opt := o
							rowBtn := ui.ButtonBase(c.Key("be-opt-"+opt.ID)).
								Label("Set to: " + opt.Label).
								FillWidth().Height(28).Padding(0, 6).Radius(6).
								Row().AlignItems(ui.Center).
								FocusRing(false).Cursor(ui.CursorPointer).
								OnClick(func() {
									a.applyBatchPropertyValue(propCopy, opt.ID, false)
								})
							if rowBtn.Hovered() {
								rowBtn.Background(design.ColorWashHover())
							}
							rowBtn.Children(func() {
								renderSemanticPill(c, opt.Label, opt.Color)
							})
						}
						design.GhostButton("be-opt-clear").
							Size(design.ButtonXs).
							Label("Clear property").
							OnClick(func() { a.applyBatchPropertyValue(propCopy, "", false) }).
							Render(c).FillWidth()

					case "multi_select":
						opts := parsePropertyOptionsOrdered(propCopy.ConfigJSON)
						for _, o := range opts {
							opt := o
							checked := slices.Contains(cs.batchEditMultiIDs, opt.ID)
							rowBtn := ui.ButtonBase(c.Key("be-ms-opt-"+opt.ID)).
								Label("Toggle batch option: " + opt.Label).
								FillWidth().Height(28).Padding(0, 6).Radius(6).
								Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
								FocusRing(false).Cursor(ui.CursorPointer).
								OnClick(func() {
									if slices.Contains(cs.batchEditMultiIDs, opt.ID) {
										next := make([]string, 0, len(cs.batchEditMultiIDs))
										for _, id := range cs.batchEditMultiIDs {
											if id != opt.ID {
												next = append(next, id)
											}
										}
										cs.batchEditMultiIDs = next
									} else {
										cs.batchEditMultiIDs = append(cs.batchEditMultiIDs, opt.ID)
									}
									a.st.Invalidate()
								})
							if rowBtn.Hovered() || checked {
								rowBtn.Background(design.ColorWashHover())
							}
							rowBtn.Children(func() {
								renderSemanticPill(c, opt.Label, opt.Color)
								if checked {
									design.Icon(c, "check", 13, design.ColorBrandAccent())
								}
							})
						}
						design.PrimaryButton("be-ms-apply").
							Size(design.ButtonXs).
							Label(fmt.Sprintf("Apply to %d", count)).
							OnClick(func() { a.applyBatchMultiSelectValue(propCopy, cs.batchEditMultiIDs) }).
							Render(c).FillWidth()
						design.GhostButton("be-opt-clear").
							Size(design.ButtonXs).
							Label("Clear property").
							OnClick(func() { a.applyBatchMultiSelectValue(propCopy, nil) }).
							Render(c).FillWidth()

					case "checkbox":
						design.OutlineButton("be-cb-true").
							Size(design.ButtonXs).
							Icon("check").
							Label("Check all").
							OnClick(func() { a.applyBatchPropertyValue(propCopy, "", true) }).
							Render(c).FillWidth()
						design.OutlineButton("be-cb-false").
							Size(design.ButtonXs).
							Icon("x").
							Label("Uncheck all").
							OnClick(func() { a.applyBatchPropertyValue(propCopy, "", false) }).
							Render(c).FillWidth()

					default:
						design.TextField(c, "be-val-input", &cs.batchEditValue, placeholderForPropType(propCopy.Type),
							design.WithFieldSize(design.FieldSm),
							design.WithOnSubmit(func(v string) { a.applyBatchPropertyValue(propCopy, v, false) }),
						)
						design.PrimaryButton("be-val-apply").
							Size(design.ButtonXs).
							Label(fmt.Sprintf("Apply to %d", count)).
							OnClick(func() { a.applyBatchPropertyValue(propCopy, cs.batchEditValue, false) }).
							Render(c).FillWidth()
					}
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

// --- Collection Persistence Mutations ---

func (a *App) createCollectionRecordAndPeek(dbID string, props []model.PropertyDefinition, inheritPropID, inheritVal string) {
	ops := a.st.NoteOps()
	if ops == nil || dbID == "" {
		return
	}
	dbIDCopy := dbID
	created, err := ops.CreateNote(context.Background(), noteops.CreateNoteInput{
		Title:      "",
		DatabaseID: &dbIDCopy,
	})
	if err != nil || created == nil {
		if err != nil {
			a.ToastError("Failed to create record", err.Error())
		}
		return
	}
	// Automatically inherit active filter condition when creating a record!
	if inheritPropID != "" && inheritVal != "" {
		for _, p := range props {
			if p.ID == inheritPropID {
				if p.Type == "multi_select" {
					a.saveMultiSelectCellValue(created.ID, p, []string{inheritVal})
				} else {
					bVal := inheritVal == "true"
					a.saveCollectionCellValue(created.ID, p, inheritVal, bVal)
				}
				break
			}
		}
	}
	_ = a.st.Refresh(context.Background())
	a.openCollectionSidePeek(created.ID, true)
}

func (a *App) saveMultiSelectCellValue(noteID string, prop model.PropertyDefinition, ids []string) {
	ops := a.st.NoteOps()
	if ops == nil || noteID == "" || prop.ID == "" {
		return
	}
	vj := encodeMultiSelectJSON(ids)
	if _, err := ops.SetNotePropertyValue(context.Background(), noteID, prop.ID, noteops.SetPropertyValueInput{
		ValueType: "multi_select",
		ValueJSON: &vj,
	}); err != nil {
		a.ToastError("Failed to save property", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) applyBatchMultiSelectValue(prop model.PropertyDefinition, ids []string) {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || len(cs.selectedRows) == 0 {
		return
	}
	vj := encodeMultiSelectJSON(ids)
	updated := 0
	for rowID := range cs.selectedRows {
		if _, err := ops.SetNotePropertyValue(context.Background(), rowID, prop.ID, noteops.SetPropertyValueInput{
			ValueType: "multi_select",
			ValueJSON: &vj,
		}); err == nil {
			updated++
		}
	}
	cs.batchEditOpen = false
	cs.batchEditPropID = ""
	cs.batchEditMultiIDs = nil
	_ = a.st.Refresh(context.Background())
	a.ToastSuccess(fmt.Sprintf("Updated %s on %s", prop.Name, formatItemCount(updated)))
}

func (a *App) saveCollectionCellValue(noteID string, prop model.PropertyDefinition, rawVal string, boolVal bool) {
	ops := a.st.NoteOps()
	if ops == nil || noteID == "" || prop.ID == "" {
		return
	}
	vj := encodeCellValueJSON(prop.Type, rawVal, boolVal)
	if _, err := ops.SetNotePropertyValue(context.Background(), noteID, prop.ID, noteops.SetPropertyValueInput{
		ValueType: prop.Type,
		ValueJSON: &vj,
	}); err != nil {
		a.ToastError("Failed to save property", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) toggleCollectionSystemProp(db model.Database, key string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	sp := db.ParseSystemProps()
	switch key {
	case "content":
		sp.Content = !sp.Content
	case "edited":
		sp.Edited = !sp.Edited
	case "created":
		sp.Created = !sp.Created
	}
	encoded := model.EncodeCollectionSystemProps(sp)
	if _, err := ops.UpdateDatabaseByID(context.Background(), db.ID, noteops.UpdateDatabaseInput{
		SystemPropsJSON: &encoded,
	}); err != nil {
		a.ToastError("Failed to update system property", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) applyBatchPropertyValue(prop model.PropertyDefinition, rawVal string, boolVal bool) {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || len(cs.selectedRows) == 0 {
		return
	}
	vj := encodeCellValueJSON(prop.Type, rawVal, boolVal)
	updated := 0
	for rowID := range cs.selectedRows {
		if _, err := ops.SetNotePropertyValue(context.Background(), rowID, prop.ID, noteops.SetPropertyValueInput{
			ValueType: prop.Type,
			ValueJSON: &vj,
		}); err == nil {
			updated++
		}
	}
	cs.batchEditOpen = false
	cs.batchEditPropID = ""
	_ = a.st.Refresh(context.Background())
	a.ToastSuccess(fmt.Sprintf("Updated %s on %s", prop.Name, formatItemCount(updated)))
}

func (a *App) batchDuplicateCollectionRows() {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || len(cs.selectedRows) == 0 {
		return
	}
	ids := make([]string, 0, len(cs.selectedRows))
	for id := range cs.selectedRows {
		ids = append(ids, id)
	}
	copied := 0
	for _, id := range ids {
		if _, err := ops.DuplicateNote(context.Background(), id); err == nil {
			copied++
		}
	}
	clear(cs.selectedRows)
	_ = a.st.Refresh(context.Background())
	a.ToastSuccess(fmt.Sprintf("Duplicated %s", formatItemCount(copied)))
}

func (a *App) batchDeleteCollectionRows() {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || len(cs.selectedRows) == 0 {
		return
	}
	ids := make([]string, 0, len(cs.selectedRows))
	for id := range cs.selectedRows {
		ids = append(ids, id)
	}
	var deletedIDs []string
	for _, id := range ids {
		if _, err := ops.DeleteNote(context.Background(), id, false); err == nil {
			deletedIDs = append(deletedIDs, id)
			if cs.peekNoteID == id {
				cs.peekNoteID = ""
				cs.peekLoadedID = ""
			}
		}
	}
	clear(cs.selectedRows)
	_ = a.st.Refresh(context.Background())
	if len(deletedIDs) > 0 {
		restoreIDs := append([]string(nil), deletedIDs...)
		a.ToastUndo(fmt.Sprintf("Moved %s to Trash", formatItemCount(len(restoreIDs))), func() {
			for _, rid := range restoreIDs {
				_, _ = ops.RestoreNote(context.Background(), rid)
			}
			_ = a.st.Refresh(context.Background())
			a.ToastSuccess(fmt.Sprintf("Restored %s", formatItemCount(len(restoreIDs))))
		})
	}
}
