package noteops

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/crdt"
	syncsvc "github.com/Lynrando/Mote/internal/service/sync"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/yjsutil"
)

const (
	defaultListLimit = 20
	maxListLimit     = 200
	pageBatchSize    = 1000
	baselineSysHLC   = "0000000000000-0000-00000000"
)

var (
	// ErrNotFound indicates the requested note or folder does not exist.
	ErrNotFound = errors.New("not found")
	// ErrAmbiguousID indicates a short UUID prefix or folder name matched multiple records.
	ErrAmbiguousID = errors.New("ambiguous identifier")
)

// BadRequestError represents a caller input validation error (HTTP 400).
type BadRequestError struct {
	Message string
}

func (e *BadRequestError) Error() string { return e.Message }

// IsBadRequest reports whether err is a BadRequestError.
func IsBadRequest(err error) bool {
	var br *BadRequestError
	return errors.As(err, &br)
}

// Service implements high-level user-facing note, folder, and tag operations
// shared by the MCP server, REST endpoints, and CLI. All mutations go strictly
// through syncsvc.Service and crdt.Service so server_seq, HLC, applied_ops
// idempotency, Edit-Wins revival, and real-time SSE broadcast stay 100% consistent.
type Service struct {
	store   db.Store
	syncSvc *syncsvc.Service
	crdtSvc *crdt.Service
	nowFn   func() time.Time

	hlcMu   sync.Mutex
	lastHLC string
}

// NewService constructs a noteops Service.
func NewService(store db.Store, syncSvc *syncsvc.Service, crdtSvc *crdt.Service) *Service {
	return &Service{
		store:   store,
		syncSvc: syncSvc,
		crdtSvc: crdtSvc,
		nowFn:   time.Now,
	}
}

// SetNowFunc overrides the wall clock (for deterministic tests).
func (s *Service) SetNowFunc(fn func() time.Time) {
	if fn != nil {
		s.nowFn = fn
	}
}

func (s *Service) nowMs() int64 { return s.nowFn().UnixMilli() }

func (s *Service) nextHLC(deviceID string, minHLCs ...string) string {
	node := strings.TrimSpace(deviceID)
	if node == "" {
		node = model.ServerNodePrefix
	}
	s.hlcMu.Lock()
	defer s.hlcMu.Unlock()

	others := make([]string, 0, len(minHLCs)+1)
	if s.lastHLC != "" {
		others = append(others, s.lastHLC)
	}
	for _, h := range minHLCs {
		if h != "" {
			others = append(others, h)
		}
	}
	hlc := model.MaxHLCPlusOne(s.nowMs(), node, others...)
	s.lastHLC = hlc
	return hlc
}

// --- DTOs ---

// TagInfo represents a global tag option under SYS_PROP_TAGS_ID.
type TagInfo struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Color     string `json:"color"`
	NoteCount int    `json:"note_count"`
}

// FolderInfo represents an alive folder with resolved two-phase tree metadata.
type FolderInfo struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Icon              string  `json:"icon"`
	ParentID          *string `json:"parent_id"`
	EffectiveParentID *string `json:"effective_parent_id"`
	Path              string  `json:"path"`
	Depth             int     `json:"depth"`
	SortOrder         string  `json:"sort_order"`
	NoteCount         int     `json:"note_count"`
	CreatedAt         int64   `json:"created_at"`
	UpdatedHLC        string  `json:"updated_hlc"`
}

// NoteSummary is a compact note representation returned in list/search results.
type NoteSummary struct {
	ID            string   `json:"id"`
	ShortID       string   `json:"short_id"`
	Title         string   `json:"title"`
	Excerpt       string   `json:"excerpt"`
	FolderID      *string  `json:"folder_id"`
	FolderPath    string   `json:"folder_path,omitempty"`
	DatabaseID    *string  `json:"database_id"`
	DatabaseName  string   `json:"database_name,omitempty"`
	Pinned        bool     `json:"pinned"`
	Tags          []string `json:"tags"`
	CoverBlobHash string   `json:"cover_blob_hash,omitempty"`
	CreatedAt     int64    `json:"created_at"`
	UpdatedHLC    string   `json:"updated_hlc"`
	DeletedAt     *int64   `json:"deleted_at,omitempty"`
	ServerSeq     int64    `json:"server_seq,omitempty"`
}

// NoteDetail extends NoteSummary with full text, rendered Markdown, attachments, and custom properties.
type NoteDetail struct {
	NoteSummary
	PlainText  string         `json:"plain_text"`
	Markdown   string         `json:"markdown"`
	BlobHashes []string       `json:"blob_hashes,omitempty"`
	Properties map[string]any `json:"properties,omitempty"`
}

// NoteListResult wraps paginated note summaries.
type NoteListResult struct {
	Notes   []NoteSummary `json:"notes"`
	Total   int           `json:"total"`
	Limit   int           `json:"limit"`
	Offset  int           `json:"offset"`
	HasMore bool          `json:"has_more"`
}

// --- Input structs ---

type ListNotesInput struct {
	Scope             string // all | inbox | folder | database | pinned | trash
	Folder            string // folder path or ID
	IncludeSubfolders *bool
	Tag               string // tag label or option ID
	Limit             int
	Offset            int
}

type SearchNotesInput struct {
	Query             string
	Scope             string
	Folder            string
	IncludeSubfolders *bool
	Tag               string
	Limit             int
	Offset            int
}

type CreateNoteInput struct {
	Title      string   `json:"title"`
	Content    string   `json:"content"`
	Folder     string   `json:"folder"`
	Database   bool     `json:"database"`
	DatabaseID string   `json:"database_id"`
	Tags       []string `json:"tags"`
	Pinned     bool     `json:"pinned"`
}

type UpdateNoteMetaInput struct {
	Title      *string  `json:"title,omitempty"`
	Pinned     *bool    `json:"pinned,omitempty"`
	ToInbox    bool     `json:"inbox,omitempty"`
	Folder     *string  `json:"folder,omitempty"`
	ToDatabase bool     `json:"database,omitempty"`
	AddTags    []string `json:"add_tags,omitempty"`
	RemoveTags []string `json:"remove_tags,omitempty"`
}

type CreateFolderInput struct {
	Name   string `json:"name"`
	Parent string `json:"parent"`
	Icon   string `json:"icon"`
}

// --- Snapshot loader for consistent read queries ---

type workspaceSnapshot struct {
	databases    []model.Database
	dbByID       map[string]model.Database
	folders      []model.Folder
	folderByID   map[string]model.Folder
	folderTree   *syncsvc.FolderTreeIndex
	folderPaths  map[string]string
	folderDepths map[string]int
	propDefs     []model.PropertyDefinition
	propDefByID  map[string]model.PropertyDefinition
	notes        []model.Note
	propVals     []model.NotePropertyValue
	valsByNote   map[string][]model.NotePropertyValue
	tagOptions   map[string]PropertyOption
	tagLabelByID map[string]string
	tagIDByNorm  map[string]string
}

func (s *Service) loadWorkspace(ctx context.Context) (*workspaceSnapshot, error) {
	dbs, err := s.listAllDatabases(ctx)
	if err != nil {
		return nil, err
	}
	folders, err := s.listAllFolders(ctx)
	if err != nil {
		return nil, err
	}
	propDefs, err := s.listAllPropertyDefs(ctx)
	if err != nil {
		return nil, err
	}
	notes, err := s.listAllNotes(ctx)
	if err != nil {
		return nil, err
	}
	propVals, err := s.listAllNotePropertyValues(ctx)
	if err != nil {
		return nil, err
	}

	ws := &workspaceSnapshot{
		databases:    dbs,
		dbByID:       make(map[string]model.Database, len(dbs)),
		folders:      folders,
		folderByID:   make(map[string]model.Folder, len(folders)),
		folderTree:   syncsvc.ResolveFolderTree(folders),
		folderPaths:  make(map[string]string),
		folderDepths: make(map[string]int),
		propDefs:     propDefs,
		propDefByID:  make(map[string]model.PropertyDefinition, len(propDefs)),
		notes:        notes,
		propVals:     propVals,
		valsByNote:   make(map[string][]model.NotePropertyValue),
		tagOptions:   make(map[string]PropertyOption),
		tagLabelByID: make(map[string]string),
		tagIDByNorm:  make(map[string]string),
	}

	for _, d := range dbs {
		ws.dbByID[d.ID] = d
	}
	for _, f := range folders {
		ws.folderByID[f.ID] = f
	}
	ws.computeFolderPaths()

	for _, p := range propDefs {
		ws.propDefByID[p.ID] = p
	}
	if tagsDef, ok := ws.propDefByID[model.SysPropTagsID]; ok {
		cfg := parsePropertyConfig(tagsDef.ConfigJSON)
		for id, opt := range cfg.Options {
			if opt.DeletedHLC != nil && *opt.DeletedHLC != "" {
				continue
			}
			if opt.ID == "" {
				opt.ID = id
			}
			ws.tagOptions[id] = opt
			ws.tagLabelByID[id] = opt.Label
			if norm := model.NormalizeTagLabel(opt.Label); norm != "" {
				ws.tagIDByNorm[norm] = id
			}
		}
	}

	for _, pv := range propVals {
		if pv.DeletedAt != nil {
			continue
		}
		ws.valsByNote[pv.NoteID] = append(ws.valsByNote[pv.NoteID], pv)
	}

	return ws, nil
}

func (ws *workspaceSnapshot) computeFolderPaths() {
	var resolve func(id string, guard int) (string, int)
	resolve = func(id string, guard int) (string, int) {
		if p, ok := ws.folderPaths[id]; ok {
			return p, ws.folderDepths[id]
		}
		if guard > 64 {
			f := ws.folderByID[id]
			return f.Name, 0
		}
		f, ok := ws.folderByID[id]
		if !ok || f.DeletedAt != nil {
			return "", 0
		}
		effParent := ws.folderTree.EffectiveParent[id]
		if effParent == nil || *effParent == "" {
			ws.folderPaths[id] = f.Name
			ws.folderDepths[id] = 0
			return f.Name, 0
		}
		parentPath, parentDepth := resolve(*effParent, guard+1)
		full := f.Name
		if parentPath != "" {
			full = parentPath + "/" + f.Name
		}
		ws.folderPaths[id] = full
		ws.folderDepths[id] = parentDepth + 1
		return full, parentDepth + 1
	}

	for _, f := range ws.folders {
		if f.DeletedAt == nil {
			resolve(f.ID, 0)
		}
	}
}

func (ws *workspaceSnapshot) folderSubtreeSet(rootID string) map[string]bool {
	set := map[string]bool{rootID: true}
	changed := true
	for changed {
		changed = false
		for _, f := range ws.folders {
			if f.DeletedAt != nil || set[f.ID] {
				continue
			}
			effParent := ws.folderTree.EffectiveParent[f.ID]
			if effParent != nil && set[*effParent] {
				set[f.ID] = true
				changed = true
			}
		}
	}
	return set
}

func (ws *workspaceSnapshot) resolveFolderRef(ref string) (*model.Folder, error) {
	trimmed := strings.Trim(strings.TrimSpace(ref), "/")
	if trimmed == "" {
		return nil, &BadRequestError{Message: "folder reference cannot be empty"}
	}
	// 1. Exact ID match
	if f, ok := ws.folderByID[trimmed]; ok && f.DeletedAt == nil {
		return &f, nil
	}
	// 2. Case-insensitive full path match
	lower := strings.ToLower(trimmed)
	var pathMatches []model.Folder
	for _, f := range ws.folders {
		if f.DeletedAt != nil {
			continue
		}
		if strings.ToLower(ws.folderPaths[f.ID]) == lower {
			pathMatches = append(pathMatches, f)
		}
	}
	if len(pathMatches) == 1 {
		return &pathMatches[0], nil
	}
	if len(pathMatches) > 1 {
		return nil, fmt.Errorf("%w: folder path %q matched %d folders", ErrAmbiguousID, ref, len(pathMatches))
	}
	// 3. Unique ID prefix match (at least 4 hex/uuid chars)
	if len(trimmed) >= 4 && !strings.Contains(trimmed, "/") {
		var idMatches []model.Folder
		for _, f := range ws.folders {
			if f.DeletedAt != nil {
				continue
			}
			if strings.HasPrefix(strings.ToLower(f.ID), lower) {
				idMatches = append(idMatches, f)
			}
		}
		if len(idMatches) == 1 {
			return &idMatches[0], nil
		}
		if len(idMatches) > 1 {
			return nil, fmt.Errorf("%w: folder prefix %q matched %d folders", ErrAmbiguousID, ref, len(idMatches))
		}
	}
	// 4. Unique folder name match (when no '/' in ref)
	if !strings.Contains(trimmed, "/") {
		var nameMatches []model.Folder
		for _, f := range ws.folders {
			if f.DeletedAt != nil {
				continue
			}
			if strings.ToLower(strings.TrimSpace(f.Name)) == lower {
				nameMatches = append(nameMatches, f)
			}
		}
		if len(nameMatches) == 1 {
			return &nameMatches[0], nil
		}
		if len(nameMatches) > 1 {
			paths := make([]string, 0, len(nameMatches))
			for _, m := range nameMatches {
				paths = append(paths, ws.folderPaths[m.ID])
			}
			sort.Strings(paths)
			return nil, fmt.Errorf("%w: folder name %q is ambiguous (%s)", ErrAmbiguousID, ref, strings.Join(paths, ", "))
		}
	}
	return nil, fmt.Errorf("%w: folder %q", ErrNotFound, ref)
}

func (ws *workspaceSnapshot) resolveNoteRef(idOrPrefix string) (*model.Note, error) {
	trimmed := strings.TrimSpace(idOrPrefix)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "note id is required"}
	}
	lower := strings.ToLower(trimmed)
	var matches []model.Note
	for _, n := range ws.notes {
		if n.ID == trimmed {
			cp := n
			return &cp, nil
		}
		if strings.HasPrefix(strings.ToLower(n.ID), lower) {
			matches = append(matches, n)
		}
	}
	if len(matches) == 1 {
		return &matches[0], nil
	}
	if len(matches) > 1 {
		ids := make([]string, 0, min(len(matches), 5))
		for i := 0; i < len(matches) && i < 5; i++ {
			ids = append(ids, ws.uniqueShortID(matches[i].ID))
		}
		return nil, fmt.Errorf("%w: note prefix %q matched %d notes (%s)", ErrAmbiguousID, idOrPrefix, len(matches), strings.Join(ids, ", "))
	}
	return nil, fmt.Errorf("%w: note %q", ErrNotFound, idOrPrefix)
}

func (ws *workspaceSnapshot) noteTagIDs(noteID string) []string {
	for _, pv := range ws.valsByNote[noteID] {
		if pv.PropertyID == model.SysPropTagsID && pv.DeletedAt == nil {
			return extractActiveMultiSelectIDs(pv.ValueJSON)
		}
	}
	return nil
}

func (ws *workspaceSnapshot) noteTagLabels(noteID string) []string {
	ids := ws.noteTagIDs(noteID)
	if len(ids) == 0 {
		return []string{}
	}
	labels := make([]string, 0, len(ids))
	for _, id := range ids {
		if lbl, ok := ws.tagLabelByID[id]; ok && lbl != "" {
			labels = append(labels, lbl)
		} else {
			labels = append(labels, id)
		}
	}
	return labels
}

func (ws *workspaceSnapshot) resolveTagOptionID(tag string) string {
	trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(tag), "#"))
	if trimmed == "" {
		return ""
	}
	if _, ok := ws.tagOptions[trimmed]; ok {
		return trimmed
	}
	norm := model.NormalizeTagLabel(trimmed)
	if id, ok := ws.tagIDByNorm[norm]; ok {
		return id
	}
	if id, err := model.TagOptionID(norm); err == nil {
		return id
	}
	return ""
}

func (ws *workspaceSnapshot) buildNoteSummary(n model.Note) NoteSummary {
	var folderPath string
	effFolder := ws.folderTree.ResolveNoteFolder(n.FolderID)
	if n.DatabaseID == nil && effFolder != nil {
		folderPath = ws.folderPaths[*effFolder]
	}
	var dbName string
	if n.DatabaseID != nil {
		if d, ok := ws.dbByID[*n.DatabaseID]; ok {
			dbName = d.Name
		}
	}
	return NoteSummary{
		ID:            n.ID,
		ShortID:       ws.uniqueShortID(n.ID),
		Title:         n.Title,
		Excerpt:       n.Excerpt,
		FolderID:      effFolder,
		FolderPath:    folderPath,
		DatabaseID:    n.DatabaseID,
		DatabaseName:  dbName,
		Pinned:        bool(n.Pinned),
		Tags:          ws.noteTagLabels(n.ID),
		CoverBlobHash: n.CoverBlobHash,
		CreatedAt:     n.CreatedAt,
		UpdatedHLC:    n.UpdatedHLC,
		DeletedAt:     n.DeletedAt,
		ServerSeq:     n.ServerSeq,
	}
}

func (ws *workspaceSnapshot) buildNoteProperties(noteID string) map[string]any {
	vals := ws.valsByNote[noteID]
	if len(vals) == 0 {
		return nil
	}
	out := make(map[string]any)
	for _, pv := range vals {
		if pv.DeletedAt != nil || pv.PropertyID == model.SysPropTagsID {
			continue
		}
		def, hasDef := ws.propDefByID[pv.PropertyID]
		if hasDef && def.DeletedAt != nil {
			continue
		}
		key := pv.PropertyID
		if hasDef && strings.TrimSpace(def.Name) != "" {
			key = def.Name
		}
		if pv.ValueType == "multi_select" {
			ids := extractActiveMultiSelectIDs(pv.ValueJSON)
			if len(ids) == 0 {
				continue
			}
			opts := map[string]PropertyOption{}
			if hasDef {
				opts = parsePropertyConfig(def.ConfigJSON).Options
			}
			labels := make([]string, 0, len(ids))
			for _, id := range ids {
				if opt, ok := opts[id]; ok && opt.Label != "" {
					labels = append(labels, opt.Label)
				} else {
					labels = append(labels, id)
				}
			}
			out[key] = labels
			continue
		}
		val := unwrapScalarValue(pv.ValueJSON)
		if val == nil {
			continue
		}
		if hasDef && def.Type == "select" {
			if s, ok := val.(string); ok {
				opts := parsePropertyConfig(def.ConfigJSON).Options
				if opt, ok := opts[s]; ok && opt.Label != "" {
					val = opt.Label
				}
			}
		}
		out[key] = val
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func unwrapScalarValue(raw string) any {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var parsed any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return raw
	}
	if m, ok := parsed.(map[string]any); ok {
		if _, hasT := m["t"]; hasT {
			if v, hasV := m["v"]; hasV {
				return v
			}
		}
	}
	return parsed
}

// --- Read Operations ---

// ListNotes lists notes filtered by scope (all|inbox|folder|database|pinned|trash),
// folder path/ID, and tag, sorted by updated_hlc descending.
func (s *Service) ListNotes(ctx context.Context, in ListNotesInput) (*NoteListResult, error) {
	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	scope := strings.ToLower(strings.TrimSpace(in.Scope))
	if scope == "" {
		if strings.TrimSpace(in.Folder) != "" {
			scope = "folder"
		} else {
			scope = "all"
		}
	}

	var targetFolderSet map[string]bool
	if strings.TrimSpace(in.Folder) != "" {
		f, err := ws.resolveFolderRef(in.Folder)
		if err != nil {
			return nil, err
		}
		includeSub := true
		if in.IncludeSubfolders != nil {
			includeSub = *in.IncludeSubfolders
		}
		if includeSub {
			targetFolderSet = ws.folderSubtreeSet(f.ID)
		} else {
			targetFolderSet = map[string]bool{f.ID: true}
		}
		if scope == "all" {
			scope = "folder"
		}
	} else if scope == "folder" {
		return nil, &BadRequestError{Message: "folder parameter is required when scope=folder"}
	}

	targetTagID := ""
	if strings.TrimSpace(in.Tag) != "" {
		targetTagID = ws.resolveTagOptionID(in.Tag)
	}

	var matched []model.Note
	for _, n := range ws.notes {
		if !matchesScope(ws, n, scope, targetFolderSet) {
			continue
		}
		if targetTagID != "" && !noteHasTag(ws, n.ID, targetTagID) {
			continue
		}
		matched = append(matched, n)
	}

	sort.Slice(matched, func(i, j int) bool {
		if c := model.CompareHLC(matched[j].UpdatedHLC, matched[i].UpdatedHLC); c != 0 {
			return c < 0
		}
		return matched[j].ID < matched[i].ID
	})

	limit, offset := clampPagination(in.Limit, in.Offset)
	total := len(matched)
	end := min(offset+limit, total)
	start := min(offset, total)

	summaries := make([]NoteSummary, 0, end-start)
	for _, n := range matched[start:end] {
		summaries = append(summaries, ws.buildNoteSummary(n))
	}

	return &NoteListResult{
		Notes:   summaries,
		Total:   total,
		Limit:   limit,
		Offset:  offset,
		HasMore: end < total,
	}, nil
}

// SearchNotes performs full-text ranked search across note titles, bodies, tags, and folder paths.
func (s *Service) SearchNotes(ctx context.Context, in SearchNotesInput) (*NoteListResult, error) {
	query := strings.TrimSpace(in.Query)
	if query == "" {
		return s.ListNotes(ctx, ListNotesInput{
			Scope:             in.Scope,
			Folder:            in.Folder,
			IncludeSubfolders: in.IncludeSubfolders,
			Tag:               in.Tag,
			Limit:             in.Limit,
			Offset:            in.Offset,
		})
	}

	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}

	scope := strings.ToLower(strings.TrimSpace(in.Scope))
	if scope == "" {
		if strings.TrimSpace(in.Folder) != "" {
			scope = "folder"
		} else {
			scope = "all"
		}
	}

	var targetFolderSet map[string]bool
	if strings.TrimSpace(in.Folder) != "" {
		f, err := ws.resolveFolderRef(in.Folder)
		if err != nil {
			return nil, err
		}
		includeSub := true
		if in.IncludeSubfolders != nil {
			includeSub = *in.IncludeSubfolders
		}
		if includeSub {
			targetFolderSet = ws.folderSubtreeSet(f.ID)
		} else {
			targetFolderSet = map[string]bool{f.ID: true}
		}
	}

	targetTagID := ""
	if strings.TrimSpace(in.Tag) != "" {
		targetTagID = ws.resolveTagOptionID(in.Tag)
	}

	terms := strings.Fields(strings.ToLower(query))
	type scoredNote struct {
		note  model.Note
		score int
	}
	var scored []scoredNote

	for _, n := range ws.notes {
		if !matchesScope(ws, n, scope, targetFolderSet) {
			continue
		}
		if targetTagID != "" && !noteHasTag(ws, n.ID, targetTagID) {
			continue
		}
		titleLower := strings.ToLower(n.Title)
		bodyLower := strings.ToLower(n.PlainText)
		tagsLower := strings.ToLower(strings.Join(ws.noteTagLabels(n.ID), " "))
		effFolder := ws.folderTree.ResolveNoteFolder(n.FolderID)
		folderLower := ""
		if effFolder != nil {
			folderLower = strings.ToLower(ws.folderPaths[*effFolder])
		}

		totalScore := 0
		allMatched := true
		for _, term := range terms {
			termScore := 0
			if strings.Contains(titleLower, term) {
				termScore += 10
			}
			if strings.Contains(tagsLower, term) {
				termScore += 6
			}
			if strings.Contains(folderLower, term) {
				termScore += 4
			}
			if strings.Contains(bodyLower, term) {
				termScore += 3
			}
			if termScore == 0 {
				allMatched = false
				break
			}
			totalScore += termScore
		}
		if !allMatched {
			continue
		}
		scored = append(scored, scoredNote{note: n, score: totalScore})
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		if c := model.CompareHLC(scored[j].note.UpdatedHLC, scored[i].note.UpdatedHLC); c != 0 {
			return c < 0
		}
		return scored[j].note.ID < scored[i].note.ID
	})

	limit, offset := clampPagination(in.Limit, in.Offset)
	total := len(scored)
	end := min(offset+limit, total)
	start := min(offset, total)

	summaries := make([]NoteSummary, 0, end-start)
	for _, sItem := range scored[start:end] {
		summaries = append(summaries, ws.buildNoteSummary(sItem.note))
	}
	return &NoteListResult{
		Notes:   summaries,
		Total:   total,
		Limit:   limit,
		Offset:  offset,
		HasMore: end < total,
	}, nil
}

// GetNote resolves a note by exact UUID or unique prefix and returns its full metadata,
// plain_text, rendered Markdown (from Yjs state), tags, and properties.
func (s *Service) GetNote(ctx context.Context, idOrPrefix string) (*NoteDetail, error) {
	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	note, err := ws.resolveNoteRef(idOrPrefix)
	if err != nil {
		return nil, err
	}
	return s.buildNoteDetail(ctx, ws, *note)
}

func (s *Service) buildNoteDetail(ctx context.Context, ws *workspaceSnapshot, note model.Note) (*NoteDetail, error) {
	snapBytes, updateBytes, err := s.loadRawCRDTState(ctx, note.ID)
	if err != nil {
		return nil, err
	}
	var (
		markdown   string
		blobHashes []string
	)
	if len(snapBytes) > 0 || len(updateBytes) > 0 {
		md, blobs, err := yjsutil.ExtractMarkdown(snapBytes, updateBytes, nil)
		if err == nil {
			markdown = md
			blobHashes = blobs
		}
	}
	if markdown == "" {
		markdown = note.PlainText
	}
	if note.CoverBlobHash != "" {
		found := false
		for _, h := range blobHashes {
			if h == note.CoverBlobHash {
				found = true
				break
			}
		}
		if !found {
			blobHashes = append([]string{note.CoverBlobHash}, blobHashes...)
		}
	}
	return &NoteDetail{
		NoteSummary: ws.buildNoteSummary(note),
		PlainText:   note.PlainText,
		Markdown:    markdown,
		BlobHashes:  blobHashes,
		Properties:  ws.buildNoteProperties(note.ID),
	}, nil
}

// ListFolders returns all alive folders resolved via two-phase ResolveFolderTree.
func (s *Service) ListFolders(ctx context.Context) ([]FolderInfo, error) {
	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int)
	for _, n := range ws.notes {
		if n.DeletedAt != nil || n.DatabaseID != nil {
			continue
		}
		if eff := ws.folderTree.ResolveNoteFolder(n.FolderID); eff != nil {
			counts[*eff]++
		}
	}

	out := make([]FolderInfo, 0, len(ws.folders))
	for _, f := range ws.folders {
		if f.DeletedAt != nil {
			continue
		}
		out = append(out, FolderInfo{
			ID:                f.ID,
			Name:              f.Name,
			Icon:              f.Icon,
			ParentID:          f.ParentID,
			EffectiveParentID: ws.folderTree.EffectiveParent[f.ID],
			Path:              ws.folderPaths[f.ID],
			Depth:             ws.folderDepths[f.ID],
			SortOrder:         f.SortOrder,
			NoteCount:         counts[f.ID],
			CreatedAt:         f.CreatedAt,
			UpdatedHLC:        f.UpdatedHLC,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if strings.ToLower(out[i].Path) != strings.ToLower(out[j].Path) {
			return strings.ToLower(out[i].Path) < strings.ToLower(out[j].Path)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// ListTags returns all active global tags under SYS_PROP_TAGS_ID along with note counts.
func (s *Service) ListTags(ctx context.Context) ([]TagInfo, error) {
	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int)
	for _, n := range ws.notes {
		if n.DeletedAt != nil {
			continue
		}
		for _, optID := range ws.noteTagIDs(n.ID) {
			counts[optID]++
		}
	}
	out := make([]TagInfo, 0, len(ws.tagOptions))
	for id, opt := range ws.tagOptions {
		out = append(out, TagInfo{
			ID:        id,
			Label:     opt.Label,
			Color:     opt.Color,
			NoteCount: counts[id],
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].NoteCount != out[j].NoteCount {
			return out[i].NoteCount > out[j].NoteCount
		}
		return strings.ToLower(out[i].Label) < strings.ToLower(out[j].Label)
	})
	return out, nil
}

// --- Write Operations ---

// CreateNote creates a new note with real Yjs v1 Y.XmlFragment("content"),
// automatic inline #tag extraction + explicit tags, container placement,
// projection persistence, and real-time SSE broadcast.
func (s *Service) CreateNote(ctx context.Context, deviceID string, in CreateNoteInput) (*NoteDetail, error) {
	deviceID = normalizeDeviceID(deviceID)
	if strings.TrimSpace(in.Title) == "" && strings.TrimSpace(in.Content) == "" {
		return nil, &BadRequestError{Message: "note title or content is required"}
	}
	useDB := in.Database || strings.TrimSpace(in.DatabaseID) != ""
	if strings.TrimSpace(in.Folder) != "" && useDB {
		return nil, &BadRequestError{Message: "note cannot belong to both a folder and a database"}
	}

	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}

	var (
		folderID   *string
		databaseID *string
		ops        []syncsvc.PushOp
	)
	nowMs := s.nowMs()

	if strings.TrimSpace(in.Folder) != "" {
		f, err := ws.resolveFolderRef(in.Folder)
		if err != nil {
			return nil, err
		}
		fid := f.ID
		folderID = &fid
	} else if useDB {
		dbID := strings.TrimSpace(in.DatabaseID)
		if dbID == "" {
			dbID = model.SysDefaultDatabaseID
		}
		databaseID = &dbID
		if dbOp, ok := s.maybeEnsureDefaultDatabaseOp(ws, dbID, deviceID, nowMs); ok {
			ops = append(ops, dbOp)
		}
	}

	// Build real Yjs v1 update + compute matching projection.
	yjsUpdate, err := yjsutil.CreateDocUpdate(in.Content)
	if err != nil {
		return nil, fmt.Errorf("encode yjs update: %w", err)
	}
	proj, err := yjsutil.ExtractProjection(nil, [][]byte{yjsUpdate})
	if err != nil {
		return nil, fmt.Errorf("extract yjs projection: %w", err)
	}

	noteID := model.NewUUIDv7()
	hlc := s.nextHLC(deviceID)

	// Extract inline #tags from content and combine with explicit tags.
	allTags := MergeTagLists(in.Tags, ExtractInlineTags(in.Content))
	var tagOpIDs []string
	if len(allTags) > 0 {
		propDefOp, optIDs, err := s.buildEnsureTagsOp(ws, allTags, deviceID, nowMs)
		if err != nil {
			return nil, err
		}
		if propDefOp != nil {
			ops = append(ops, *propDefOp)
		}
		tagOpIDs = optIDs
	}

	note := model.Note{
		ID:            noteID,
		FolderID:      folderID,
		DatabaseID:    databaseID,
		PlacementHLC:  hlc,
		Title:         strings.TrimSpace(in.Title),
		TitleHLC:      hlc,
		PlainText:     proj.PlainText,
		Excerpt:       proj.Excerpt,
		CoverBlobHash: proj.CoverBlobHash,
		ProjectionHLC: hlc,
		Pinned:        model.FlexBool(in.Pinned),
		PinnedHLC:     hlc,
		CreatedAt:     nowMs,
		UpdatedHLC:    hlc,
	}
	noteRaw, _ := json.Marshal(note)
	ops = append(ops, syncsvc.PushOp{
		OpID:       model.NewUUIDv7(),
		EntityType: "note_meta",
		EntityID:   noteID,
		HLC:        hlc,
		Payload:    noteRaw,
	})

	if len(tagOpIDs) > 0 {
		msMap := make(map[string]model.MultiSelectEntry, len(tagOpIDs))
		for _, optID := range tagOpIDs {
			msMap[optID] = model.MultiSelectEntry{Present: true, HLC: hlc}
		}
		valJSON, _ := json.Marshal(msMap)
		pv := model.NotePropertyValue{
			NoteID:     noteID,
			PropertyID: model.SysPropTagsID,
			ValueType:  "multi_select",
			ValueJSON:  string(valJSON),
			UpdatedHLC: hlc,
		}
		pvRaw, _ := json.Marshal(pv)
		ops = append(ops, syncsvc.PushOp{
			OpID:       model.NewUUIDv7(),
			EntityType: "property_val",
			EntityID:   noteID + ":" + model.SysPropTagsID,
			HLC:        hlc,
			Payload:    pvRaw,
		})
	}

	if _, err := s.syncSvc.Push(ctx, deviceID, ops); err != nil {
		return nil, err
	}

	// Persist real Yjs v1 update via crdtSvc (broadcasts crdt_notice + syncs blob_refs).
	crdtHLC := s.nextHLC(deviceID, hlc)
	if _, err := s.crdtSvc.AppendUpdate(ctx, noteID, deviceID, crdt.AppendUpdateRequest{
		OpID:      model.NewUUIDv7(),
		UpdateB64: base64.StdEncoding.EncodeToString(yjsUpdate),
		Projection: &crdt.ProjectionInput{
			Title:         note.Title,
			PlainText:     proj.PlainText,
			Excerpt:       proj.Excerpt,
			CoverBlobHash: proj.CoverBlobHash,
			BlobHashes:    proj.BlobHashes,
			HLC:           crdtHLC,
		},
	}); err != nil {
		return nil, err
	}

	return s.GetNote(ctx, noteID)
}

// AppendNote appends new paragraphs/blocks to an existing note's Yjs Y.XmlFragment("content"),
// updates plain_text/excerpt projection, triggers Edit-Wins revival if the note was soft-deleted,
// extracts any newly appended inline #tags, and broadcasts real-time SSE updates.
func (s *Service) AppendNote(ctx context.Context, deviceID, idOrPrefix, text string) (*NoteDetail, error) {
	deviceID = normalizeDeviceID(deviceID)
	if strings.TrimSpace(text) == "" {
		return nil, &BadRequestError{Message: "append text cannot be empty"}
	}

	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	note, err := ws.resolveNoteRef(idOrPrefix)
	if err != nil {
		return nil, err
	}

	snapBytes, existingUpdates, err := s.loadRawCRDTState(ctx, note.ID)
	if err != nil {
		return nil, err
	}

	incUpdate, err := yjsutil.AppendParagraphsUpdate(snapBytes, existingUpdates, text)
	if err != nil {
		return nil, fmt.Errorf("encode append yjs update: %w", err)
	}

	allUpdates := make([][]byte, 0, len(existingUpdates)+1)
	allUpdates = append(allUpdates, existingUpdates...)
	allUpdates = append(allUpdates, incUpdate)
	proj, err := yjsutil.ExtractProjection(snapBytes, allUpdates)
	if err != nil {
		return nil, fmt.Errorf("extract appended projection: %w", err)
	}

	delHLC := ""
	if note.DeletedHLC != nil {
		delHLC = *note.DeletedHLC
	}
	crdtHLC := s.nextHLC(deviceID, note.UpdatedHLC, note.ProjectionHLC, delHLC)

	// 1. Append CRDT update (automatically performs Edit-Wins dual-event revival if deleted + emits crdt_notice SSE).
	if _, err := s.crdtSvc.AppendUpdate(ctx, note.ID, deviceID, crdt.AppendUpdateRequest{
		OpID:      model.NewUUIDv7(),
		UpdateB64: base64.StdEncoding.EncodeToString(incUpdate),
		Projection: &crdt.ProjectionInput{
			Title:         note.Title,
			PlainText:     proj.PlainText,
			Excerpt:       proj.Excerpt,
			CoverBlobHash: proj.CoverBlobHash,
			BlobHashes:    proj.BlobHashes,
			HLC:           crdtHLC,
		},
	}); err != nil {
		return nil, err
	}

	// 2. Also emit a note_meta projection sync_event (plus any inline #tags from appended text)
	// so browser clients viewing Inbox/Folder cards (with the note closed) refresh immediately via SSE!
	nowMs := s.nowMs()
	metaHLC := s.nextHLC(deviceID, crdtHLC)
	var ops []syncsvc.PushOp

	inlineTags := ExtractInlineTags(text)
	var tagOptIDs []string
	if len(inlineTags) > 0 {
		propDefOp, optIDs, err := s.buildEnsureTagsOp(ws, inlineTags, deviceID, nowMs)
		if err != nil {
			return nil, err
		}
		if propDefOp != nil {
			ops = append(ops, *propDefOp)
		}
		tagOptIDs = optIDs
	}

	metaPatch := *note
	metaPatch.PlainText = proj.PlainText
	metaPatch.Excerpt = proj.Excerpt
	metaPatch.CoverBlobHash = proj.CoverBlobHash
	metaPatch.ProjectionHLC = metaHLC
	metaPatch.UpdatedHLC = metaHLC
	if note.DeletedAt != nil {
		metaPatch.DeletedAt = nil
		r := metaHLC
		metaPatch.RevivedHLC = &r
	}
	metaRaw, _ := json.Marshal(metaPatch)
	ops = append(ops, syncsvc.PushOp{
		OpID:       model.NewUUIDv7(),
		EntityType: "note_meta",
		EntityID:   note.ID,
		HLC:        metaHLC,
		Payload:    metaRaw,
	})

	if len(tagOptIDs) > 0 {
		msMap := make(map[string]model.MultiSelectEntry, len(tagOptIDs))
		for _, optID := range tagOptIDs {
			msMap[optID] = model.MultiSelectEntry{Present: true, HLC: metaHLC}
		}
		valJSON, _ := json.Marshal(msMap)
		pv := model.NotePropertyValue{
			NoteID:     note.ID,
			PropertyID: model.SysPropTagsID,
			ValueType:  "multi_select",
			ValueJSON:  string(valJSON),
			UpdatedHLC: metaHLC,
		}
		pvRaw, _ := json.Marshal(pv)
		ops = append(ops, syncsvc.PushOp{
			OpID:       model.NewUUIDv7(),
			EntityType: "property_val",
			EntityID:   note.ID + ":" + model.SysPropTagsID,
			HLC:        metaHLC,
			Payload:    pvRaw,
		})
	}

	if _, err := s.syncSvc.Push(ctx, deviceID, ops); err != nil {
		return nil, err
	}

	return s.GetNote(ctx, note.ID)
}

// UpdateNoteMeta atomically updates a note's title, pin state, container placement (via placement_hlc),
// and/or tags (via Add-Wins multi_select under SYS_PROP_TAGS_ID).
func (s *Service) UpdateNoteMeta(ctx context.Context, deviceID, idOrPrefix string, in UpdateNoteMetaInput) (*NoteDetail, error) {
	deviceID = normalizeDeviceID(deviceID)

	placementTargets := 0
	if in.ToInbox {
		placementTargets++
	}
	if in.Folder != nil {
		placementTargets++
	}
	if in.ToDatabase {
		placementTargets++
	}
	if placementTargets > 1 {
		return nil, &BadRequestError{Message: "only one container target (inbox, folder, or database) may be specified"}
	}

	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	note, err := ws.resolveNoteRef(idOrPrefix)
	if err != nil {
		return nil, err
	}

	nowMs := s.nowMs()
	delHLC := ""
	if note.DeletedHLC != nil {
		delHLC = *note.DeletedHLC
	}
	hlc := s.nextHLC(deviceID, note.UpdatedHLC, note.TitleHLC, note.PinnedHLC, note.PlacementHLC, delHLC)

	var ops []syncsvc.PushOp
	metaChanged := false
	updated := *note

	if in.Title != nil {
		updated.Title = strings.TrimSpace(*in.Title)
		updated.TitleHLC = hlc
		metaChanged = true
	}
	if in.Pinned != nil {
		updated.Pinned = model.FlexBool(*in.Pinned)
		updated.PinnedHLC = hlc
		metaChanged = true
	}
	if in.ToInbox {
		updated.FolderID = nil
		updated.DatabaseID = nil
		updated.PlacementHLC = hlc
		metaChanged = true
	} else if in.Folder != nil {
		f, err := ws.resolveFolderRef(*in.Folder)
		if err != nil {
			return nil, err
		}
		fid := f.ID
		updated.FolderID = &fid
		updated.DatabaseID = nil
		updated.PlacementHLC = hlc
		metaChanged = true
	} else if in.ToDatabase {
		dbID := model.SysDefaultDatabaseID
		if dbOp, ok := s.maybeEnsureDefaultDatabaseOp(ws, dbID, deviceID, nowMs); ok {
			ops = append(ops, dbOp)
		}
		updated.FolderID = nil
		updated.DatabaseID = &dbID
		updated.PlacementHLC = hlc
		metaChanged = true
	}

	if metaChanged {
		updated.UpdatedHLC = hlc
		raw, _ := json.Marshal(updated)
		ops = append(ops, syncsvc.PushOp{
			OpID:       model.NewUUIDv7(),
			EntityType: "note_meta",
			EntityID:   note.ID,
			HLC:        hlc,
			Payload:    raw,
		})
	}

	addTags := MergeTagLists(in.AddTags)
	removeTags := MergeTagLists(in.RemoveTags)
	if len(addTags) > 0 || len(removeTags) > 0 {
		// Ensure existing tag HLCs are strictly dominated.
		var existingTagVal *model.NotePropertyValue
		for _, pv := range ws.valsByNote[note.ID] {
			if pv.PropertyID == model.SysPropTagsID {
				cp := pv
				existingTagVal = &cp
				break
			}
		}
		tagMinHLCs := []string{hlc}
		if existingTagVal != nil {
			tagMinHLCs = append(tagMinHLCs, existingTagVal.UpdatedHLC)
			for _, e := range parseMultiSelectMap(existingTagVal.ValueJSON) {
				if e.HLC != "" {
					tagMinHLCs = append(tagMinHLCs, e.HLC)
				}
			}
		}
		tagHLC := s.nextHLC(deviceID, tagMinHLCs...)

		msDelta := make(map[string]model.MultiSelectEntry)
		if len(addTags) > 0 {
			propDefOp, optIDs, err := s.buildEnsureTagsOp(ws, addTags, deviceID, nowMs)
			if err != nil {
				return nil, err
			}
			if propDefOp != nil {
				ops = append(ops, *propDefOp)
			}
			for _, optID := range optIDs {
				msDelta[optID] = model.MultiSelectEntry{Present: true, HLC: tagHLC}
			}
		}
		for _, rm := range removeTags {
			optID := ws.resolveTagOptionID(rm)
			if optID != "" {
				msDelta[optID] = model.MultiSelectEntry{Present: false, HLC: tagHLC}
			}
		}
		if len(msDelta) > 0 {
			valJSON, _ := json.Marshal(msDelta)
			pv := model.NotePropertyValue{
				NoteID:     note.ID,
				PropertyID: model.SysPropTagsID,
				ValueType:  "multi_select",
				ValueJSON:  string(valJSON),
				UpdatedHLC: tagHLC,
			}
			pvRaw, _ := json.Marshal(pv)
			ops = append(ops, syncsvc.PushOp{
				OpID:       model.NewUUIDv7(),
				EntityType: "property_val",
				EntityID:   note.ID + ":" + model.SysPropTagsID,
				HLC:        tagHLC,
				Payload:    pvRaw,
			})
		}
	}

	if len(ops) == 0 {
		return s.GetNote(ctx, note.ID)
	}
	if _, err := s.syncSvc.Push(ctx, deviceID, ops); err != nil {
		return nil, err
	}
	return s.GetNote(ctx, note.ID)
}

// DeleteNote soft-deletes a note into Trash.
func (s *Service) DeleteNote(ctx context.Context, deviceID, idOrPrefix string) (*NoteDetail, error) {
	deviceID = normalizeDeviceID(deviceID)
	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	note, err := ws.resolveNoteRef(idOrPrefix)
	if err != nil {
		return nil, err
	}
	nowMs := s.nowMs()
	hlc := s.nextHLC(deviceID, note.UpdatedHLC, strPtr(note.DeletedHLC), strPtr(note.RevivedHLC))
	deleted := *note
	deleted.DeletedAt = &nowMs
	deleted.DeletedHLC = &hlc
	deleted.UpdatedHLC = hlc

	raw, _ := json.Marshal(deleted)
	if _, err := s.syncSvc.Push(ctx, deviceID, []syncsvc.PushOp{{
		OpID:       model.NewUUIDv7(),
		EntityType: "note_meta",
		EntityID:   note.ID,
		HLC:        hlc,
		Payload:    raw,
	}}); err != nil {
		return nil, err
	}
	return s.GetNote(ctx, note.ID)
}

// RestoreNote restores a soft-deleted note from Trash using explicit revived_hlc > deleted_hlc.
func (s *Service) RestoreNote(ctx context.Context, deviceID, idOrPrefix string) (*NoteDetail, error) {
	deviceID = normalizeDeviceID(deviceID)
	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	note, err := ws.resolveNoteRef(idOrPrefix)
	if err != nil {
		return nil, err
	}
	hlc := s.nextHLC(deviceID, note.UpdatedHLC, strPtr(note.DeletedHLC), strPtr(note.RevivedHLC))
	restored := *note
	restored.DeletedAt = nil
	restored.RevivedHLC = &hlc
	restored.UpdatedHLC = hlc

	raw, _ := json.Marshal(restored)
	if _, err := s.syncSvc.Push(ctx, deviceID, []syncsvc.PushOp{{
		OpID:       model.NewUUIDv7(),
		EntityType: "note_meta",
		EntityID:   note.ID,
		HLC:        hlc,
		Payload:    raw,
	}}); err != nil {
		return nil, err
	}
	return s.GetNote(ctx, note.ID)
}

// CreateFolder creates a folder by name (or nested slash-separated path) and optional parent path/ID.
func (s *Service) CreateFolder(ctx context.Context, deviceID string, in CreateFolderInput) (*FolderInfo, error) {
	deviceID = normalizeDeviceID(deviceID)
	rawName := strings.Trim(strings.TrimSpace(in.Name), "/")
	if rawName == "" {
		return nil, &BadRequestError{Message: "folder name is required"}
	}

	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}

	var parentID *string
	if strings.TrimSpace(in.Parent) != "" {
		p, err := ws.resolveFolderRef(in.Parent)
		if err != nil {
			return nil, err
		}
		pid := p.ID
		parentID = &pid
	}

	segments := strings.Split(rawName, "/")
	cleanSegs := make([]string, 0, len(segments))
	for _, seg := range segments {
		seg = strings.TrimSpace(seg)
		if seg != "" {
			cleanSegs = append(cleanSegs, seg)
		}
	}
	if len(cleanSegs) == 0 {
		return nil, &BadRequestError{Message: "folder name is required"}
	}

	var (
		ops       []syncsvc.PushOp
		nowMs     = s.nowMs()
		leafID    string
		curParent = parentID
	)

	// Track existing siblings by effective parent so intermediate path segments reuse existing folders cleanly.
	findAliveChild := func(pID *string, name string) *model.Folder {
		target := strings.ToLower(name)
		for _, f := range ws.folders {
			if f.DeletedAt != nil {
				continue
			}
			effP := ws.folderTree.EffectiveParent[f.ID]
			sameParent := (pID == nil && effP == nil) || (pID != nil && effP != nil && *pID == *effP)
			if sameParent && strings.ToLower(strings.TrimSpace(f.Name)) == target {
				cp := f
				return &cp
			}
		}
		return nil
	}

	siblingSortOrders := func(pID *string) []string {
		var orders []string
		for _, f := range ws.folders {
			if f.DeletedAt != nil {
				continue
			}
			effP := ws.folderTree.EffectiveParent[f.ID]
			sameParent := (pID == nil && effP == nil) || (pID != nil && effP != nil && *pID == *effP)
			if sameParent {
				orders = append(orders, f.SortOrder)
			}
		}
		return orders
	}

	for idx, seg := range cleanSegs {
		isLeaf := idx == len(cleanSegs)-1
		if existing := findAliveChild(curParent, seg); existing != nil {
			id := existing.ID
			curParent = &id
			leafID = id
			if isLeaf {
				// Idempotently return existing folder when creating a nested path or same folder.
				break
			}
			continue
		}
		hlc := s.nextHLC(deviceID)
		id := model.NewUUIDv7()
		icon := ""
		if isLeaf {
			icon = strings.TrimSpace(in.Icon)
		}
		folder := model.Folder{
			ID:         id,
			ParentID:   curParent,
			Name:       seg,
			Icon:       icon,
			SortOrder:  nextSortOrder(siblingSortOrders(curParent)),
			CreatedAt:  nowMs,
			UpdatedHLC: hlc,
			ParentHLC:  hlc,
			NameHLC:    hlc,
			SortHLC:    hlc,
		}
		raw, _ := json.Marshal(folder)
		ops = append(ops, syncsvc.PushOp{
			OpID:       model.NewUUIDv7(),
			EntityType: "folder",
			EntityID:   id,
			HLC:        hlc,
			Payload:    raw,
		})
		idCopy := id
		curParent = &idCopy
		leafID = id
	}

	if len(ops) > 0 {
		if _, err := s.syncSvc.Push(ctx, deviceID, ops); err != nil {
			return nil, err
		}
	}

	folders, err := s.ListFolders(ctx)
	if err != nil {
		return nil, err
	}
	for _, f := range folders {
		if f.ID == leafID {
			cp := f
			return &cp, nil
		}
	}
	return nil, fmt.Errorf("%w: folder %q", ErrNotFound, leafID)
}

// DeleteFolder performs a non-cascading soft delete on a folder resolved by path or ID.
// Child folders and notes are NOT deleted; ResolveFolderTree automatically lifts them to
// the nearest alive ancestor (or Inbox).
func (s *Service) DeleteFolder(ctx context.Context, deviceID, ref string) (*FolderInfo, error) {
	deviceID = normalizeDeviceID(deviceID)
	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	folder, err := ws.resolveFolderRef(ref)
	if err != nil {
		return nil, err
	}
	info := &FolderInfo{
		ID:                folder.ID,
		Name:              folder.Name,
		Icon:              folder.Icon,
		ParentID:          folder.ParentID,
		EffectiveParentID: ws.folderTree.EffectiveParent[folder.ID],
		Path:              ws.folderPaths[folder.ID],
		Depth:             ws.folderDepths[folder.ID],
		SortOrder:         folder.SortOrder,
		CreatedAt:         folder.CreatedAt,
		UpdatedHLC:        folder.UpdatedHLC,
	}

	nowMs := s.nowMs()
	hlc := s.nextHLC(deviceID, folder.UpdatedHLC, strPtr(folder.DeletedHLC), strPtr(folder.RevivedHLC))
	deleted := *folder
	deleted.DeletedAt = &nowMs
	deleted.DeletedHLC = &hlc
	deleted.UpdatedHLC = hlc

	raw, _ := json.Marshal(deleted)
	if _, err := s.syncSvc.Push(ctx, deviceID, []syncsvc.PushOp{{
		OpID:       model.NewUUIDv7(),
		EntityType: "folder",
		EntityID:   folder.ID,
		HLC:        hlc,
		Payload:    raw,
	}}); err != nil {
		return nil, err
	}
	return info, nil
}

// --- Internal helpers ---

func (s *Service) maybeEnsureDefaultDatabaseOp(ws *workspaceSnapshot, dbID, deviceID string, nowMs int64) (syncsvc.PushOp, bool) {
	existing, ok := ws.dbByID[dbID]
	if ok && existing.DeletedAt == nil {
		return syncsvc.PushOp{}, false
	}
	if dbID != model.SysDefaultDatabaseID {
		return syncsvc.PushOp{}, false
	}
	hlc := s.nextHLC(deviceID, existing.UpdatedHLC, strPtr(existing.DeletedHLC))
	name := "数据表"
	icon := "⊞"
	sortOrder := "a0"
	createdAt := nowMs
	if ok {
		if existing.Name != "" {
			name = existing.Name
		}
		if existing.Icon != "" {
			icon = existing.Icon
		}
		if existing.SortOrder != "" {
			sortOrder = existing.SortOrder
		}
		if existing.CreatedAt > 0 {
			createdAt = existing.CreatedAt
		}
	}
	rec := model.Database{
		ID:         dbID,
		Name:       name,
		Icon:       icon,
		SortOrder:  sortOrder,
		CreatedAt:  createdAt,
		UpdatedHLC: hlc,
		DeletedAt:  nil,
		DeletedHLC: existing.DeletedHLC,
	}
	raw, _ := json.Marshal(rec)
	return syncsvc.PushOp{
		OpID:       model.NewUUIDv7(),
		EntityType: "database",
		EntityID:   dbID,
		HLC:        hlc,
		Payload:    raw,
	}, true
}

func (s *Service) buildEnsureTagsOp(ws *workspaceSnapshot, labels []string, deviceID string, nowMs int64) (*syncsvc.PushOp, []string, error) {
	tagsDef, exists := ws.propDefByID[model.SysPropTagsID]
	cfg := PropertyConfig{Options: make(map[string]PropertyOption)}
	if exists {
		parsed := parsePropertyConfig(tagsDef.ConfigJSON)
		if parsed.Options != nil {
			cfg.Options = parsed.Options
		}
	}

	optIDs := make([]string, 0, len(labels))
	changed := !exists
	hlc := s.nextHLC(deviceID, tagsDef.UpdatedHLC)

	existingOrders := make([]string, 0, len(cfg.Options))
	for _, opt := range cfg.Options {
		existingOrders = append(existingOrders, opt.Order)
	}

	for _, rawLabel := range labels {
		trimmed := strings.TrimSpace(rawLabel)
		optID, err := model.TagOptionID(trimmed)
		if err != nil {
			continue
		}
		optIDs = append(optIDs, optID)
		if ex, ok := cfg.Options[optID]; ok && (ex.DeletedHLC == nil || *ex.DeletedHLC == "") {
			continue
		}
		order := nextSortOrder(existingOrders)
		existingOrders = append(existingOrders, order)
		color := tagPalette[len(cfg.Options)%len(tagPalette)]
		cfg.Options[optID] = PropertyOption{
			ID:         optID,
			Label:      trimmed,
			Color:      color,
			Order:      order,
			UpdatedHLC: hlc,
			DeletedHLC: nil,
		}
		changed = true
	}

	if !changed {
		return nil, optIDs, nil
	}

	cfgBytes, _ := json.Marshal(cfg)
	def := model.PropertyDefinition{
		ID:            model.SysPropTagsID,
		DatabaseID:    nil,
		Name:          "Tags",
		Type:          "multi_select",
		ConfigJSON:    string(cfgBytes),
		SortOrder:     "a0",
		SchemaVersion: 1,
		CreatedAt:     nowMs,
		UpdatedHLC:    hlc,
	}
	if exists {
		if tagsDef.CreatedAt > 0 {
			def.CreatedAt = tagsDef.CreatedAt
		}
		if tagsDef.SortOrder != "" {
			def.SortOrder = tagsDef.SortOrder
		}
		if tagsDef.SchemaVersion > 0 {
			def.SchemaVersion = tagsDef.SchemaVersion
		}
		if tagsDef.Name != "" {
			def.Name = tagsDef.Name
		}
	}
	raw, _ := json.Marshal(def)
	op := syncsvc.PushOp{
		OpID:       model.NewUUIDv7(),
		EntityType: "property_def",
		EntityID:   model.SysPropTagsID,
		HLC:        hlc,
		Payload:    raw,
	}
	return &op, optIDs, nil
}

func (s *Service) loadRawCRDTState(ctx context.Context, noteID string) ([]byte, [][]byte, error) {
	snap, err := s.store.GetLatestSnapshot(ctx, noteID)
	if err != nil {
		return nil, nil, err
	}
	var (
		snapBytes []byte
		afterSeq  int64
	)
	if snap != nil {
		snapBytes = snap.SnapshotBytes
		afterSeq = snap.CoversSeq
	}
	updates, err := s.store.ListCRDTUpdatesAfter(ctx, noteID, afterSeq)
	if err != nil {
		return nil, nil, err
	}
	rawUpdates := make([][]byte, 0, len(updates))
	for _, u := range updates {
		if len(u.UpdateBytes) > 0 {
			rawUpdates = append(rawUpdates, u.UpdateBytes)
		}
	}
	return snapBytes, rawUpdates, nil
}

func (s *Service) listAllDatabases(ctx context.Context) ([]model.Database, error) {
	var all []model.Database
	afterID := ""
	for {
		page, err := s.store.ListDatabasesPage(ctx, afterID, 0, pageBatchSize)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < pageBatchSize {
			break
		}
		afterID = page[len(page)-1].ID
	}
	return all, nil
}

func (s *Service) listAllFolders(ctx context.Context) ([]model.Folder, error) {
	var all []model.Folder
	afterID := ""
	for {
		page, err := s.store.ListFoldersPage(ctx, afterID, 0, pageBatchSize)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < pageBatchSize {
			break
		}
		afterID = page[len(page)-1].ID
	}
	return all, nil
}

func (s *Service) listAllPropertyDefs(ctx context.Context) ([]model.PropertyDefinition, error) {
	var all []model.PropertyDefinition
	afterID := ""
	for {
		page, err := s.store.ListPropertyDefsPage(ctx, afterID, 0, pageBatchSize)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < pageBatchSize {
			break
		}
		afterID = page[len(page)-1].ID
	}
	return all, nil
}

func (s *Service) listAllNotes(ctx context.Context) ([]model.Note, error) {
	var all []model.Note
	afterID := ""
	for {
		page, err := s.store.ListNotesPage(ctx, afterID, 0, pageBatchSize)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < pageBatchSize {
			break
		}
		afterID = page[len(page)-1].ID
	}
	return all, nil
}

func (s *Service) listAllNotePropertyValues(ctx context.Context) ([]model.NotePropertyValue, error) {
	var all []model.NotePropertyValue
	afterNote, afterProp := "", ""
	for {
		page, err := s.store.ListNotePropertyValuesPage(ctx, afterNote, afterProp, 0, pageBatchSize)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < pageBatchSize {
			break
		}
		last := page[len(page)-1]
		afterNote, afterProp = last.NoteID, last.PropertyID
	}
	return all, nil
}

func matchesScope(ws *workspaceSnapshot, n model.Note, scope string, folderSet map[string]bool) bool {
	if scope == "trash" {
		return n.DeletedAt != nil
	}
	if n.DeletedAt != nil {
		return false
	}
	switch scope {
	case "all", "":
		if folderSet != nil {
			if n.DatabaseID != nil {
				return false
			}
			eff := ws.folderTree.ResolveNoteFolder(n.FolderID)
			return eff != nil && folderSet[*eff]
		}
		return true
	case "inbox":
		if n.DatabaseID != nil {
			return false
		}
		return ws.folderTree.ResolveNoteFolder(n.FolderID) == nil
	case "folder":
		if n.DatabaseID != nil || folderSet == nil {
			return false
		}
		eff := ws.folderTree.ResolveNoteFolder(n.FolderID)
		return eff != nil && folderSet[*eff]
	case "database":
		return n.DatabaseID != nil
	case "pinned":
		return bool(n.Pinned)
	default:
		return true
	}
}

func noteHasTag(ws *workspaceSnapshot, noteID, tagOptID string) bool {
	for _, id := range ws.noteTagIDs(noteID) {
		if id == tagOptID {
			return true
		}
	}
	return false
}

func clampPagination(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = defaultListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

// uniqueShortID returns an unambiguous UUIDv7 display prefix (at least 18 chars so the
// 48-bit ms timestamp + 12-bit random portion distinguish notes created in the same minute).
func (ws *workspaceSnapshot) uniqueShortID(id string) string {
	const minLen = 18
	if len(id) <= minLen {
		return id
	}
	lowerID := strings.ToLower(id)
	for length := minLen; length <= len(id); length++ {
		prefix := lowerID[:length]
		collision := false
		for _, n := range ws.notes {
			if n.ID == id {
				continue
			}
			if strings.HasPrefix(strings.ToLower(n.ID), prefix) {
				collision = true
				break
			}
		}
		if !collision {
			return id[:length]
		}
	}
	return id
}

func shortID(id string) string {
	if len(id) <= 18 {
		return id
	}
	return id[:18]
}

func strPtr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func normalizeDeviceID(deviceID string) string {
	d := strings.TrimSpace(deviceID)
	if d == "" {
		return model.SysMCPDeviceID
	}
	return d
}
