package noteops

import (
	"context"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
)

// TrashInventory lists all soft-deleted workspace items across Notes, Folders, Collections, and Whiteboards.
type TrashInventory struct {
	Notes       []NoteSummary           `json:"notes"`
	Folders     []FolderInfo            `json:"folders"`
	Collections []model.Database        `json:"collections"`
	Whiteboards []model.WhiteboardSummary `json:"whiteboards"`
	Total       int                     `json:"total"`
}

// WorkspaceStatusSummary returns an overall inventory and health snapshot of the vault.
type WorkspaceStatusSummary struct {
	Notes             int `json:"notes"`
	Folders           int `json:"folders"`
	Collections       int `json:"collections"`
	Whiteboards       int `json:"whiteboards"`
	Tags              int `json:"tags"`
	InboxActive       int `json:"inbox_active"`
	InboxStale        int `json:"inbox_stale"`
	SkillsCount       int `json:"skills_count"`
	MemoriesActive    int `json:"memories_active"`
	MemoriesReview    int `json:"memories_needs_review"`
	TrashTotal        int `json:"trash_total"`
	OpenCommentsTotal int `json:"open_comments_total"`
}

// GraphNode represents one node in the workspace Knowledge Graph.
type GraphNode struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"` // note | collection | whiteboard
	Label    string   `json:"label"`
	FolderID *string  `json:"folder_id,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Degree   int      `json:"degree"`
}

// GraphEdge represents one edge in the workspace Knowledge Graph.
type GraphEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Kind   string `json:"kind"` // wikilink | whiteboard_note | collection_record
}

// GraphResult is the canonical Knowledge Graph payload shared by REST, CLI, and MCP.
type GraphResult struct {
	Nodes []GraphNode `json:"nodes"`
	Edges []GraphEdge `json:"edges"`
}

// ListTrash returns all soft-deleted entities across Notes, Folders, Collections, and Whiteboards.
func (s *Service) ListTrash(ctx context.Context, vis VisibilityFilter) (*TrashInventory, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	inv := &TrashInventory{
		Notes:       []NoteSummary{},
		Folders:     []FolderInfo{},
		Collections: []model.Database{},
		Whiteboards: []model.WhiteboardSummary{},
	}
	for _, n := range ws.notes {
		if n.DeletedAt == nil {
			continue
		}
		if !vis.Matches(ws.isNoteEffectiveHidden(n)) {
			continue
		}
		inv.Notes = append(inv.Notes, ws.buildNoteSummary(n))
	}
	for _, f := range ws.folders {
		if f.DeletedAt == nil {
			continue
		}
		if !vis.Matches(ws.isFolderEffectiveHidden(f.ID)) {
			continue
		}
		effHidden := ws.isFolderEffectiveHidden(f.ID)
		inv.Folders = append(inv.Folders, FolderInfo{
			ID:              f.ID,
			ParentID:        f.ParentID,
			Name:            f.Name,
			Icon:            f.Icon,
			SortOrder:       f.SortOrder,
			Path:            ws.folderPaths[f.ID],
			Depth:           ws.folderDepths[f.ID],
			CreatedAt:       f.CreatedAt,
			UpdatedAt:       f.UpdatedAt,
			HiddenAt:        f.HiddenAt,
			Hidden:          f.HiddenAt != nil,
			EffectiveHidden: effHidden,
			DeletedAt:       f.DeletedAt,
		})
	}
	for _, d := range ws.databases {
		if d.DeletedAt != nil {
			continue
		}
		if !vis.Matches(ws.isDatabaseEffectiveHidden(d.ID)) {
			continue
		}
		inv.Collections = append(inv.Collections, d)
	}
	if wbs, wErr := s.store.ListWhiteboardSummaries(ctx, true, false); wErr == nil {
		for _, w := range wbs {
			if w.DeletedAt == nil {
				continue
			}
			if !vis.Matches(ws.isWhiteboardEffectiveHidden(w.HiddenAt, w.FolderID)) {
				continue
			}
			inv.Whiteboards = append(inv.Whiteboards, w)
		}
	}
	inv.Total = len(inv.Notes) + len(inv.Folders) + len(inv.Collections) + len(inv.Whiteboards)
	return inv, nil
}

// GetWorkspaceStatus returns a concise workspace count and health overview for CLI `mote status` & MCP `get_workspace_status`.
func (s *Service) GetWorkspaceStatus(ctx context.Context) (*WorkspaceStatusSummary, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	sum := &WorkspaceStatusSummary{}
	skillSubtree := ws.folderSubtreeSet(model.SysFolderSkillsID)

	for _, n := range ws.notes {
		if n.DeletedAt != nil {
			sum.TrashTotal++
			continue
		}
		sum.Notes++
		if n.DatabaseID == nil && n.FolderID != nil && *n.FolderID == model.SysFolderInboxID {
			if effectiveInboxState(n) == model.InboxStateStale {
				sum.InboxStale++
			} else {
				sum.InboxActive++
			}
		} else if n.DatabaseID != nil && *n.DatabaseID == model.SysCollectionMemoryID {
			st := memoryPropString(ws, n.ID, model.SysMemoryPropStatusID)
			if st == "needs_review" {
				sum.MemoriesReview++
			} else if st == "" || st == "active" {
				sum.MemoriesActive++
			}
		}
	}
	for _, f := range ws.folders {
		if f.DeletedAt != nil {
			sum.TrashTotal++
			continue
		}
		sum.Folders++
		if f.ParentID != nil && *f.ParentID == model.SysFolderSkillsID {
			sum.SkillsCount++
		}
	}
	// Also count direct single-file skills inside Skills/.
	for _, n := range ws.notes {
		if n.DeletedAt == nil && n.DatabaseID == nil && n.FolderID != nil && *n.FolderID == model.SysFolderSkillsID {
			sum.SkillsCount++
		}
	}
	_ = skillSubtree
	for _, d := range ws.databases {
		if d.DeletedAt != nil {
			sum.TrashTotal++
			continue
		}
		sum.Collections++
	}
	if wbs, wErr := s.store.ListWhiteboardSummaries(ctx, true, false); wErr == nil {
		for _, w := range wbs {
			if w.DeletedAt != nil {
				sum.TrashTotal++
			} else {
				sum.Whiteboards++
			}
		}
	}
	if tags, tErr := s.ListTags(ctx); tErr == nil {
		sum.Tags = len(tags)
	}
	if cc, cErr := s.store.ListAllOpenCommentCounts(ctx); cErr == nil {
		for _, c := range cc {
			sum.OpenCommentsTotal += c
		}
	}
	return sum, nil
}

// GetGraph computes the full workspace Knowledge Graph or an N-hop local subgraph centered on focusRef.
func (s *Service) GetGraph(ctx context.Context, focusRef string, hops int, vis VisibilityFilter) (*GraphResult, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}

	normalizeFolderID := func(fid *string) *string {
		if fid == nil || strings.TrimSpace(*fid) == "" {
			return nil
		}
		return fid
	}

	nodeMap := make(map[string]*GraphNode)
	var activeNoteIDs []string
	for _, n := range ws.notes {
		if n.DeletedAt != nil || !vis.Matches(ws.isNoteEffectiveHidden(n)) {
			continue
		}
		lbl := strings.TrimSpace(n.Title)
		if lbl == "" {
			lbl = "Untitled"
		}
		nodeMap[n.ID] = &GraphNode{
			ID:       n.ID,
			Kind:     "note",
			Label:    lbl,
			FolderID: normalizeFolderID(n.FolderID),
			Tags:     ws.noteTagLabels(n.ID),
		}
		activeNoteIDs = append(activeNoteIDs, n.ID)
	}
	for _, d := range ws.databases {
		if d.DeletedAt != nil || !vis.Matches(ws.isDatabaseEffectiveHidden(d.ID)) {
			continue
		}
		nodeMap[d.ID] = &GraphNode{
			ID:       d.ID,
			Kind:     "collection",
			Label:    d.Name,
			FolderID: normalizeFolderID(d.FolderID),
		}
	}
	wbs, _ := s.store.ListWhiteboardSummaries(ctx, false, false)
	for _, w := range wbs {
		if w.DeletedAt != nil || w.IsEmbedded || !vis.Matches(ws.isWhiteboardEffectiveHidden(w.HiddenAt, w.FolderID)) {
			continue
		}
		nodeMap[w.ID] = &GraphNode{
			ID:       w.ID,
			Kind:     "whiteboard",
			Label:    w.Title,
			FolderID: normalizeFolderID(w.FolderID),
		}
	}

	edges := make([]GraphEdge, 0)
	seenEdge := make(map[string]bool)
	addEdge := func(src, dst, kind string) {
		if src == "" || dst == "" || src == dst {
			return
		}
		if _, ok1 := nodeMap[src]; !ok1 {
			return
		}
		if _, ok2 := nodeMap[dst]; !ok2 {
			return
		}
		key := src + "->" + dst + ":" + kind
		if seenEdge[key] {
			return
		}
		seenEdge[key] = true
		edges = append(edges, GraphEdge{Source: src, Target: dst, Kind: kind})
		nodeMap[src].Degree++
		nodeMap[dst].Degree++
	}

	// 1. Wikilinks between notes (single batched IN query when supported by store).
	type batchOutlinksLister interface {
		ListOutlinksForNotes(ctx context.Context, noteIDs []string) ([]model.NoteLink, error)
	}
	batchedOutlinks := false
	if len(activeNoteIDs) > 0 {
		if batcher, ok := s.store.(batchOutlinksLister); ok {
			if outlinks, lErr := batcher.ListOutlinksForNotes(ctx, activeNoteIDs); lErr == nil {
				batchedOutlinks = true
				for _, ol := range outlinks {
					addEdge(ol.SourceNoteID, ol.TargetNoteID, "wikilink")
				}
			}
		}
	}
	if !batchedOutlinks {
		for _, nid := range activeNoteIDs {
			outlinks, lErr := s.store.ListOutlinks(ctx, nid)
			if lErr != nil {
				continue
			}
			for _, ol := range outlinks {
				addEdge(ol.SourceNoteID, ol.TargetNoteID, "wikilink")
			}
		}
	}
	// 2. Collection membership edges.
	for _, n := range ws.notes {
		if n.DeletedAt == nil && n.DatabaseID != nil {
			addEdge(*n.DatabaseID, n.ID, "collection_record")
		}
	}
	// 3. Whiteboard -> attached note edges.
	for _, w := range wbs {
		if w.DeletedAt != nil {
			continue
		}
		for _, nid := range w.AttachedNoteIDs {
			addEdge(w.ID, nid, "whiteboard_note")
		}
	}

	// Optional N-hop local subgraph filter around focusRef.
	if f := strings.TrimSpace(focusRef); f != "" {
		centerID := ""
		if _, ok := nodeMap[f]; ok {
			centerID = f
		} else if note, nErr := s.GetNoteByRefOrTitle(ctx, f); nErr == nil && note != nil {
			centerID = note.ID
		}
		if centerID != "" {
			if hops <= 0 {
				hops = 2
			}
			adj := make(map[string][]string)
			for _, e := range edges {
				adj[e.Source] = append(adj[e.Source], e.Target)
				adj[e.Target] = append(adj[e.Target], e.Source)
			}
			keep := map[string]bool{centerID: true}
			frontier := []string{centerID}
			for h := 0; h < hops; h++ {
				var next []string
				for _, u := range frontier {
					for _, v := range adj[u] {
						if !keep[v] {
							keep[v] = true
							next = append(next, v)
						}
					}
				}
				frontier = next
			}
			filteredNodes := make([]GraphNode, 0, len(keep))
			for id := range keep {
				if nd, ok := nodeMap[id]; ok {
					filteredNodes = append(filteredNodes, *nd)
				}
			}
			filteredEdges := make([]GraphEdge, 0)
			for _, e := range edges {
				if keep[e.Source] && keep[e.Target] {
					filteredEdges = append(filteredEdges, e)
				}
			}
			return &GraphResult{Nodes: filteredNodes, Edges: filteredEdges}, nil
		}
	}

	nodes := make([]GraphNode, 0, len(nodeMap))
	for _, nd := range nodeMap {
		nodes = append(nodes, *nd)
	}
	return &GraphResult{Nodes: nodes, Edges: edges}, nil
}
