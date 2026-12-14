package shell

import (
	"context"
	"fmt"
	"hash/fnv"
	"math"
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/state"
)

// GraphNodeKind identifies the workspace entity represented by a Knowledge Graph node.
type GraphNodeKind string

const (
	GraphNodeNote   GraphNodeKind = "note"
	GraphNodeRecord GraphNodeKind = "record"
	GraphNodeBoard  GraphNodeKind = "board"
)

// GraphColorMode controls how nodes are colored in the Knowledge Graph View.
type GraphColorMode string

const (
	GraphColorByType   GraphColorMode = "type"
	GraphColorByFolder GraphColorMode = "folder"
	GraphColorByTag    GraphColorMode = "tag"
)

const (
	graphMinZoom         = 0.25
	graphMaxZoom         = 3.00
	graphInitialSteps    = 75
	graphMaxLiveSteps    = 260
	graphSettleEnergy    = 0.045
	graphDragClickThresh = 4.0
)

// GraphNode represents a single positioned node in the force-directed Knowledge Graph.
type GraphNode struct {
	ID         string
	Kind       GraphNodeKind
	Title      string
	FolderID   string
	FolderPath string
	PrimaryTag string
	Tags       []string
	Degree     int

	X  float64
	Y  float64
	VX float64
	VY float64
}

// GraphEdge represents a connection between two workspace nodes (wikilink or attached noteCard).
type GraphEdge struct {
	SourceID string
	TargetID string
	FromIdx  int
	ToIdx    int
}

type cachedNoteOutlinks struct {
	updatedAt int64
	links     []tiptap.ExtractedNoteLink
}

type graphDragKind uint8

const (
	graphDragNone graphDragKind = iota
	graphDragPan
	graphDragNode
)

type graphViewState struct {
	focusedNoteID     string
	lastContextNoteID string
	localMode         bool
	localHops         int // default 2 (1-2 hop neighborhood)
	searchQuery       string
	colorMode         GraphColorMode

	// Viewport (world (0,0) maps to canvas center + (panX, panY))
	panX    float64
	panY    float64
	zoom    float64
	canvasW float32
	canvasH float32

	// Cached graph topology & physics state
	cacheValid          bool
	cacheNotesVer       uint64
	cacheWBVer          uint64
	cacheFoldersVer     uint64
	cacheIncludesHidden bool
	cacheNodeCount      int
	nodes               []GraphNode
	edges               []GraphEdge
	nodeIdxByID         map[string]int
	adj                 [][]int
	noteLinkCache       map[string]cachedNoteOutlinks

	// Physics energy & damping
	temp     float64
	simSteps int
	settled  bool

	// Pointer interaction state
	hoveredIdx   int
	dragKind     graphDragKind
	dragNodeIdx  int
	dragStartX   float32
	dragStartY   float32
	dragStartPan [2]float64
	dragMoved    bool
	lastMods     ui.Modifiers
}

var (
	graphStateMu  sync.Mutex
	graphStateMap = make(map[*App]*graphViewState)
)

func (a *App) graphUI() *graphViewState {
	graphStateMu.Lock()
	defer graphStateMu.Unlock()
	st, ok := graphStateMap[a]
	if !ok {
		st = &graphViewState{
			localHops:     2,
			colorMode:     GraphColorByType,
			zoom:          1.0,
			hoveredIdx:    -1,
			dragNodeIdx:   -1,
			noteLinkCache: make(map[string]cachedNoteOutlinks),
		}
		graphStateMap[a] = st
	}
	return st
}

func cleanupGraphState(a *App) {
	graphStateMu.Lock()
	delete(graphStateMap, a)
	graphStateMu.Unlock()
}

func (a *App) resetGraphViewState() {
	if a == nil {
		return
	}
	graphStateMu.Lock()
	delete(graphStateMap, a)
	graphStateMu.Unlock()
}

func (a *App) graphFocusedNoteID() string {
	if a == nil {
		return ""
	}
	gs := a.graphUI()
	graphStateMu.Lock()
	id := gs.focusedNoteID
	graphStateMu.Unlock()
	return id
}

// OpenGraphView navigates to the Native GPU Knowledge Graph View, optionally focusing focusNoteID.
func (a *App) OpenGraphView(focusNoteID string) {
	if a == nil || a.st == nil {
		return
	}
	focusID := strings.TrimSpace(focusNoteID)

	// Enforce Hidden Space anti-leak if focusID points to a hidden note outside RouteHidden.
	if focusID != "" && a.route != RouteHidden {
		if _, isHidden := a.st.FindHiddenNote(focusID); isHidden {
			a.ToastInfo("Hidden Space", "Unlock or open Hidden Space (⌘⇧H) to view this item")
			return
		}
	}

	contextNote := focusID
	if contextNote == "" && a.route == RouteNote && strings.TrimSpace(a.activeNoteID) != "" {
		if _, isHidden := a.st.FindHiddenNote(a.activeNoteID); !isHidden {
			contextNote = strings.TrimSpace(a.activeNoteID)
		}
	}

	gs := a.graphUI()
	graphStateMu.Lock()
	gs.focusedNoteID = focusID
	if contextNote != "" {
		gs.lastContextNoteID = contextNote
	}
	if focusID != "" {
		gs.localMode = true
		gs.panX = 0
		gs.panY = 0
	}
	graphStateMu.Unlock()

	a.NavigateTo(state.NavTarget{Kind: state.NavGraph, ID: focusID})
}

// GraphSnapshot builds (or returns the up-to-date) Knowledge Graph nodes and edges for snap,
// strictly excluding EffectiveHidden items unless includeHidden is true.
func (a *App) GraphSnapshot(includeHidden bool) ([]GraphNode, []GraphEdge) {
	if a == nil || a.st == nil {
		return nil, nil
	}
	snap := a.st.Snapshot()
	gs := a.graphUI()
	a.ensureGraphModel(gs, snap, includeHidden)
	graphStateMu.Lock()
	nodes := append([]GraphNode(nil), gs.nodes...)
	edges := append([]GraphEdge(nil), gs.edges...)
	graphStateMu.Unlock()
	return nodes, edges
}

// IsGraphSimulationSettled reports whether the force-directed physics layout has settled to 0% idle CPU.
func (a *App) IsGraphSimulationSettled() bool {
	if a == nil {
		return true
	}
	gs := a.graphUI()
	graphStateMu.Lock()
	settled := gs.settled
	graphStateMu.Unlock()
	return settled
}

func clampGraphZoom(z float64) float64 {
	if math.IsNaN(z) || math.IsInf(z, 0) || z <= 0 {
		return 1.0
	}
	if z < graphMinZoom {
		return graphMinZoom
	}
	if z > graphMaxZoom {
		return graphMaxZoom
	}
	return z
}

func (a *App) ensureGraphModel(gs *graphViewState, snap state.WorkspaceSnapshot, includeHidden bool) {
	notesVer := snap.NotesVer
	wbVer := snap.WhiteboardsVer
	foldersVer := snap.FoldersVer
	if notesVer == 0 && wbVer == 0 {
		notesVer = snap.Version
		wbVer = snap.Version
		foldersVer = snap.Version
	}

	expectedCount := len(snap.Notes) + len(snap.Whiteboards)
	if includeHidden {
		expectedCount += len(snap.HiddenNotes) + len(snap.HiddenWhiteboards)
	}

	graphStateMu.Lock()
	if gs.cacheValid &&
		notesVer > 0 &&
		gs.cacheNotesVer == notesVer &&
		gs.cacheWBVer == wbVer &&
		gs.cacheFoldersVer == foldersVer &&
		gs.cacheIncludesHidden == includeHidden &&
		gs.cacheNodeCount == expectedCount {
		graphStateMu.Unlock()
		return
	}

	prevPos := make(map[string][2]float64, len(gs.nodes))
	for _, n := range gs.nodes {
		prevPos[n.ID] = [2]float64{n.X, n.Y}
	}
	if gs.noteLinkCache == nil {
		gs.noteLinkCache = make(map[string]cachedNoteOutlinks)
	}
	linkCacheCopy := make(map[string]cachedNoteOutlinks, len(gs.noteLinkCache))
	for k, v := range gs.noteLinkCache {
		linkCacheCopy[k] = v
	}
	graphStateMu.Unlock()

	// Folder lookup for folder coloring & display
	folderNameByID := make(map[string]string, len(snap.Folders)+len(snap.HiddenFolders))
	for _, f := range snap.Folders {
		if f.DeletedAt == nil {
			p := strings.TrimSpace(f.Path)
			if p == "" {
				p = strings.TrimSpace(f.Name)
			}
			folderNameByID[f.ID] = p
		}
	}
	if includeHidden {
		for _, f := range snap.HiddenFolders {
			if f.DeletedAt == nil {
				p := strings.TrimSpace(f.Path)
				if p == "" {
					p = strings.TrimSpace(f.Name)
				}
				folderNameByID[f.ID] = p
			}
		}
	}

	var nodes []GraphNode
	nodeIdxByID := make(map[string]int)
	nodeIdxByLowTitle := make(map[string]int)
	var noteSummaries []noteops.NoteSummary

	addNoteNode := func(n noteops.NoteSummary) {
		if n.DeletedAt != nil {
			return
		}
		if !includeHidden {
			if n.EffectiveHidden || n.Hidden {
				return
			}
			if a.st != nil {
				if _, isHid := a.st.FindHiddenNote(n.ID); isHid {
					return
				}
			}
		}
		if _, dup := nodeIdxByID[n.ID]; dup {
			return
		}
		kind := GraphNodeNote
		if n.DatabaseID != nil && strings.TrimSpace(*n.DatabaseID) != "" {
			// Also ensure parent collection isn't hidden when !includeHidden
			if !includeHidden && a.st != nil {
				if _, isHidDB := a.st.FindHiddenDatabase(strings.TrimSpace(*n.DatabaseID)); isHidDB {
					return
				}
			}
			kind = GraphNodeRecord
		}
		fid := ""
		fp := strings.TrimSpace(n.FolderPath)
		if n.FolderID != nil && strings.TrimSpace(*n.FolderID) != "" {
			fid = strings.TrimSpace(*n.FolderID)
			if !includeHidden && a.st != nil {
				if _, isHidF := a.st.FindHiddenFolder(fid); isHidF {
					return
				}
			}
			if fp == "" {
				fp = folderNameByID[fid]
			}
		}
		var tags []string
		for _, rawTag := range n.Tags {
			cleanTag := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rawTag), "#"))
			if cleanTag != "" {
				tags = append(tags, cleanTag)
			}
		}
		primaryTag := ""
		if len(tags) > 0 {
			primaryTag = tags[0]
		}
		title := noteDisplayTitle(n.Title, n.Excerpt)
		idx := len(nodes)
		nodeIdxByID[n.ID] = idx
		if low := strings.ToLower(strings.TrimSpace(n.Title)); low != "" {
			if _, exists := nodeIdxByLowTitle[low]; !exists {
				nodeIdxByLowTitle[low] = idx
			}
		}
		nodes = append(nodes, GraphNode{
			ID:         n.ID,
			Kind:       kind,
			Title:      title,
			FolderID:   fid,
			FolderPath: fp,
			PrimaryTag: primaryTag,
			Tags:       tags,
		})
		noteSummaries = append(noteSummaries, n)
	}

	for _, n := range snap.Notes {
		addNoteNode(n)
	}
	if includeHidden {
		for _, n := range snap.HiddenNotes {
			addNoteNode(n)
		}
	}

	type boardAttach struct {
		boardIdx int
		attached []string
	}
	var boardAttaches []boardAttach

	addBoardNode := func(wbID, rawTitle string, folderID *string, isEmbedded, hidden bool, attached []string) {
		if isEmbedded {
			return
		}
		if !includeHidden {
			if hidden {
				return
			}
			if a.st != nil {
				if _, isHid := a.st.FindHiddenWhiteboard(wbID); isHid {
					return
				}
			}
		}
		if _, dup := nodeIdxByID[wbID]; dup {
			return
		}
		fid := ""
		fp := ""
		if folderID != nil && strings.TrimSpace(*folderID) != "" {
			fid = strings.TrimSpace(*folderID)
			if !includeHidden && a.st != nil {
				if _, isHidF := a.st.FindHiddenFolder(fid); isHidF {
					return
				}
			}
			fp = folderNameByID[fid]
		}
		idx := len(nodes)
		nodeIdxByID[wbID] = idx
		nodes = append(nodes, GraphNode{
			ID:         wbID,
			Kind:       GraphNodeBoard,
			Title:      whiteboardDisplayTitle(rawTitle),
			FolderID:   fid,
			FolderPath: fp,
		})
		if len(attached) > 0 {
			boardAttaches = append(boardAttaches, boardAttach{
				boardIdx: idx,
				attached: attached,
			})
		}
	}

	for _, wb := range snap.Whiteboards {
		if wb.DeletedAt == nil {
			addBoardNode(wb.ID, wb.Title, wb.FolderID, wb.IsEmbedded, wb.EffectiveHidden || wb.Hidden, wb.AttachedNoteIDs)
		}
	}
	if includeHidden {
		for _, wb := range snap.HiddenWhiteboards {
			if wb.DeletedAt == nil {
				addBoardNode(wb.ID, wb.Title, wb.FolderID, wb.IsEmbedded, true, wb.AttachedNoteIDs)
			}
		}
	}

	// Assign initial deterministic golden-angle spiral positions (preserving existing coordinates).
	const goldenAngle = 2.399963229728653
	hadNewNodes := false
	for i := range nodes {
		if pos, ok := prevPos[nodes[i].ID]; ok {
			nodes[i].X = pos[0]
			nodes[i].Y = pos[1]
		} else {
			hadNewNodes = true
			r := 78.0 * math.Sqrt(float64(i+1))
			theta := float64(i) * goldenAngle
			nodes[i].X = r * math.Cos(theta) * 1.25
			nodes[i].Y = r * math.Sin(theta) * 0.85
		}
	}

	// Build edges strictly between nodes present in nodeIdxByID (guaranteed Hidden Space anti-leak!).
	edgeSeen := make(map[[2]int]struct{})
	var edges []GraphEdge
	adj := make([][]int, len(nodes))
	addEdge := func(u, v int) {
		if u < 0 || v < 0 || u >= len(nodes) || v >= len(nodes) || u == v {
			return
		}
		aIdx, bIdx := u, v
		if aIdx > bIdx {
			aIdx, bIdx = bIdx, aIdx
		}
		key := [2]int{aIdx, bIdx}
		if _, exists := edgeSeen[key]; exists {
			return
		}
		edgeSeen[key] = struct{}{}
		edges = append(edges, GraphEdge{
			SourceID: nodes[u].ID,
			TargetID: nodes[v].ID,
			FromIdx:  u,
			ToIdx:    v,
		})
		adj[u] = append(adj[u], v)
		adj[v] = append(adj[v], u)
		nodes[u].Degree++
		nodes[v].Degree++
	}

	ops := a.st.NoteOps()
	nextLinkCache := make(map[string]cachedNoteOutlinks, len(noteSummaries))
	for _, n := range noteSummaries {
		srcIdx, ok := nodeIdxByID[n.ID]
		if !ok {
			continue
		}
		cached, hit := linkCacheCopy[n.ID]
		if !hit || cached.updatedAt != n.UpdatedAt {
			var extracted []tiptap.ExtractedNoteLink
			if detail, _ := a.noteDetailCache.getMatching(n, false); detail != nil {
				extracted = tiptap.ExtractNoteLinks(detail.ContentJSON)
			} else if ops != nil {
				if detail, err := ops.GetNoteSkipMarkdown(context.Background(), n.ID); err == nil && detail != nil {
					extracted = tiptap.ExtractNoteLinks(detail.ContentJSON)
				}
			}
			cached = cachedNoteOutlinks{
				updatedAt: n.UpdatedAt,
				links:     extracted,
			}
		}
		nextLinkCache[n.ID] = cached
		for _, lnk := range cached.links {
			tid := strings.TrimSpace(lnk.TargetID)
			if tid != "" {
				if dstIdx, exists := nodeIdxByID[tid]; exists {
					addEdge(srcIdx, dstIdx)
					continue
				}
			}
			for _, candidateTitle := range []string{lnk.Label, lnk.RawTarget} {
				low := strings.ToLower(strings.TrimSpace(candidateTitle))
				if low != "" {
					if dstIdx, exists := nodeIdxByLowTitle[low]; exists {
						addEdge(srcIdx, dstIdx)
						break
					}
				}
			}
		}
	}

	for _, ba := range boardAttaches {
		for _, noteID := range ba.attached {
			if dstIdx, exists := nodeIdxByID[strings.TrimSpace(noteID)]; exists {
				addEdge(ba.boardIdx, dstIdx)
			}
		}
	}

	// Pre-settle initial layout when new nodes appear so the first rendered frame is already clean.
	temp := 0.45
	settled := len(nodes) <= 1
	simSteps := 0
	if hadNewNodes && len(nodes) > 1 {
		temp = 1.0
		for step := 0; step < graphInitialSteps; step++ {
			energy := stepForceDirectedGraph(nodes, edges, temp, -1)
			temp *= 0.94
			simSteps++
			if energy < graphSettleEnergy {
				settled = true
				break
			}
		}
	} else if len(nodes) > 1 {
		settled = false
		temp = 0.25
	}

	graphStateMu.Lock()
	gs.nodes = nodes
	gs.edges = edges
	gs.nodeIdxByID = nodeIdxByID
	gs.adj = adj
	gs.noteLinkCache = nextLinkCache
	gs.cacheNotesVer = notesVer
	gs.cacheWBVer = wbVer
	gs.cacheFoldersVer = foldersVer
	gs.cacheIncludesHidden = includeHidden
	gs.cacheNodeCount = expectedCount
	gs.cacheValid = true
	gs.temp = temp
	gs.simSteps = simSteps
	gs.settled = settled
	if gs.hoveredIdx >= len(nodes) {
		gs.hoveredIdx = -1
	}
	if gs.dragNodeIdx >= len(nodes) {
		gs.dragNodeIdx = -1
		gs.dragKind = graphDragNone
	}
	graphStateMu.Unlock()
}

// stepForceDirectedGraph advances one damped Fruchterman-Reingold / spring-electrical step
// and returns the total kinetic energy of free nodes.
func stepForceDirectedGraph(nodes []GraphNode, edges []GraphEdge, temp float64, pinnedIdx int) float64 {
	n := len(nodes)
	if n <= 1 {
		return 0
	}

	const (
		kRepel    = 24000.0
		kSpring   = 0.030
		idealLen  = 176.0
		kGravityX = 0.0034
		kGravityY = 0.0062
		damping   = 0.78
		maxStep   = 36.0
	)

	// 1. Pairwise Coulomb repulsion + gentle wide-aspect centering gravity
	for i := 0; i < n; i++ {
		if i != pinnedIdx {
			nodes[i].VX = (nodes[i].VX - nodes[i].X*kGravityX) * damping
			nodes[i].VY = (nodes[i].VY - nodes[i].Y*kGravityY) * damping
		} else {
			nodes[i].VX = 0
			nodes[i].VY = 0
		}
	}

	for i := 0; i < n; i++ {
		xi, yi := nodes[i].X, nodes[i].Y
		for j := i + 1; j < n; j++ {
			dx := xi - nodes[j].X
			dy := yi - nodes[j].Y
			distSq := dx*dx + dy*dy
			if distSq < 1.0 {
				// Deterministic slight separation nudge for coincident coordinates
				dx = float64((i+1)*7%13 - 6)
				dy = float64((j+1)*11%13 - 6)
				if dx == 0 && dy == 0 {
					dx = 1
				}
				distSq = dx*dx + dy*dy
			}
			// Cutoff very distant pairs beyond 900pt for O(N) scaling on large vaults
			if distSq > 810_000 {
				continue
			}
			dist := math.Sqrt(distSq)
			force := (kRepel / math.Max(distSq, 144.0)) * temp
			fx := (dx / dist) * force
			fy := (dy / dist) * force
			if i != pinnedIdx {
				nodes[i].VX += fx
				nodes[i].VY += fy
			}
			if j != pinnedIdx {
				nodes[j].VX -= fx
				nodes[j].VY -= fy
			}
		}
	}

	// 2. Hooke spring attraction along edges
	for _, e := range edges {
		u, v := e.FromIdx, e.ToIdx
		if u < 0 || v < 0 || u >= n || v >= n {
			continue
		}
		dx := nodes[v].X - nodes[u].X
		dy := nodes[v].Y - nodes[u].Y
		dist := math.Hypot(dx, dy)
		if dist < 0.001 {
			continue
		}
		disp := (dist - idealLen) * kSpring * math.Max(0.35, temp)
		fx := (dx / dist) * disp
		fy := (dy / dist) * disp
		if u != pinnedIdx {
			nodes[u].VX += fx
			nodes[u].VY += fy
		}
		if v != pinnedIdx {
			nodes[v].VX -= fx
			nodes[v].VY -= fy
		}
	}

	// 3. Integrate velocities with per-step displacement cap and compute kinetic energy
	var totalEnergy float64
	limit := maxStep * math.Max(0.25, temp)
	for i := 0; i < n; i++ {
		if i == pinnedIdx {
			continue
		}
		vx, vy := nodes[i].VX, nodes[i].VY
		speed := math.Hypot(vx, vy)
		if speed > limit && speed > 0 {
			scale := limit / speed
			vx *= scale
			vy *= scale
			nodes[i].VX = vx
			nodes[i].VY = vy
		}
		nodes[i].X += vx
		nodes[i].Y += vy
		totalEnergy += vx*vx + vy*vy
	}
	return totalEnergy / float64(n)
}

func computeLocalNeighborhood(centerIdx, maxHops int, adj [][]int, total int) []bool {
	if centerIdx < 0 || centerIdx >= total {
		return nil
	}
	vis := make([]bool, total)
	vis[centerIdx] = true
	frontier := []int{centerIdx}
	for hop := 0; hop < maxHops && len(frontier) > 0; hop++ {
		var next []int
		for _, u := range frontier {
			if u >= 0 && u < len(adj) {
				for _, v := range adj[u] {
					if v >= 0 && v < total && !vis[v] {
						vis[v] = true
						next = append(next, v)
					}
				}
			}
		}
		frontier = next
	}
	return vis
}

var graphPaletteColors = []ui.Color{
	theme.Hex(0x3b82f6), // Blue
	theme.Hex(0x10b981), // Emerald
	theme.Hex(0xf59e0b), // Amber
	theme.Hex(0x8b5cf6), // Violet
	theme.Hex(0xec4899), // Pink
	theme.Hex(0x06b6d4), // Cyan
	theme.Hex(0xf97316), // Orange
	theme.Hex(0x6366f1), // Indigo
}

func hashPaletteColor(key string, fallback ui.Color) ui.Color {
	trimmed := strings.ToLower(strings.TrimSpace(key))
	if trimmed == "" {
		return fallback
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(trimmed))
	return graphPaletteColors[int(h.Sum32())%len(graphPaletteColors)]
}

func graphNodeColor(node GraphNode, mode GraphColorMode, dark bool) ui.Color {
	mutedFallback := theme.Hex(0x64748b)
	if dark {
		mutedFallback = theme.Hex(0x94a3b8)
	}
	switch mode {
	case GraphColorByFolder:
		if node.FolderPath != "" {
			return hashPaletteColor(node.FolderPath, mutedFallback)
		}
		return mutedFallback
	case GraphColorByTag:
		if node.PrimaryTag != "" {
			return hashPaletteColor(node.PrimaryTag, mutedFallback)
		}
		return mutedFallback
	default:
		switch node.Kind {
		case GraphNodeBoard:
			return theme.Hex(0x8b5cf6)
		case GraphNodeRecord:
			return theme.Hex(0x10b981)
		default:
			return design.ColorBrandAccent()
		}
	}
}

func graphNodeRadius(node GraphNode) float64 {
	base := 6.5
	if node.Kind == GraphNodeBoard {
		base = 7.5
	}
	if node.Degree > 0 {
		base += math.Min(7.5, math.Sqrt(float64(node.Degree))*2.1)
	}
	return base
}

func (a *App) activateGraphNode(node GraphNode, split bool) {
	switch node.Kind {
	case GraphNodeBoard:
		if split {
			a.OpenSplitWhiteboard(node.ID)
		} else {
			a.OpenWhiteboard(node.ID)
		}
	default:
		if split {
			a.OpenSplitNote(node.ID)
		} else {
			a.OpenNote(node.ID)
		}
	}
}

func (a *App) renderGraphView(c *ui.Context, snap state.WorkspaceSnapshot, _ state.UIPrefs) {
	includeHidden := a.route == RouteHidden && snap.IncludesHidden
	gs := a.graphUI()
	a.ensureGraphModel(gs, snap, includeHidden)

	graphStateMu.Lock()
	// Advance physics simulation ONLY while kinetic energy hasn't settled (strictly 0% idle CPU once settled!).
	draggingNode := gs.dragKind == graphDragNode && gs.dragNodeIdx >= 0 && gs.dragNodeIdx < len(gs.nodes)
	if len(gs.nodes) > 1 && (!gs.settled || draggingNode) {
		pinned := -1
		if draggingNode {
			pinned = gs.dragNodeIdx
		}
		energy := stepForceDirectedGraph(gs.nodes, gs.edges, gs.temp, pinned)
		if !draggingNode {
			gs.temp = math.Max(0.08, gs.temp*0.97)
			gs.simSteps++
			if energy < graphSettleEnergy || gs.simSteps >= graphMaxLiveSteps {
				gs.settled = true
			} else {
				c.Invalidate()
			}
		} else if energy >= graphSettleEnergy {
			c.Invalidate()
		}
	}

	centerID := gs.focusedNoteID
	if centerID == "" {
		centerID = gs.lastContextNoteID
	}
	centerIdx := -1
	if centerID != "" {
		if idx, ok := gs.nodeIdxByID[centerID]; ok {
			centerIdx = idx
		}
	}
	localActive := gs.localMode && centerIdx >= 0
	var localMask []bool
	if localActive {
		localMask = computeLocalNeighborhood(centerIdx, max(1, gs.localHops), gs.adj, len(gs.nodes))
	}

	queryLow := strings.ToLower(strings.TrimSpace(gs.searchQuery))
	colorMode := gs.colorMode
	zoom := clampGraphZoom(gs.zoom)
	panX, panY := gs.panX, gs.panY
	hoveredIdx := gs.hoveredIdx
	if hoveredIdx >= 0 && hoveredIdx < len(gs.nodes) && localMask != nil && !localMask[hoveredIdx] {
		hoveredIdx = -1
	}

	// Build 1-hop neighbor highlight lookup for hovered node
	var hoverNeighbors map[int]bool
	if hoveredIdx >= 0 && hoveredIdx < len(gs.adj) {
		hoverNeighbors = make(map[int]bool, len(gs.adj[hoveredIdx])+1)
		hoverNeighbors[hoveredIdx] = true
		for _, nb := range gs.adj[hoveredIdx] {
			hoverNeighbors[nb] = true
		}
	}
	nodeCount := len(gs.nodes)
	graphStateMu.Unlock()

	dark := theme.Dark()
	root := ui.Box(c.Key("mote-graph-root")).Fill().Clip()

	root.Children(func() {
		if nodeCount == 0 {
			ui.Column(c.Key("graph-empty-state")).Fill().Center().Gap(10).Children(func() {
				design.Icon(c, "share", 28, design.ColorMutedForeground())
				ui.Text(c, "No notes or canvases yet").
					Font(theme.UIFamily()).
					FontSize(design.TextSM).
					FontWeight(500).
					TextColor(design.ColorForeground())
				ui.Text(c, "Create notes and link related ideas to see them connected here.").
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					TextColor(design.ColorMutedForeground())
				design.PrimaryButton("graph-empty-new-note").
					Size(design.ButtonSm).
					Icon("plus").
					Label("New Note").
					OnClick(func() {
						a.createNewNoteInCurrentContext()
					}).
					Render(c)
			})
			return
		}

		// 1. Pure-Go MyGo GPU Interactive Force-Directed Canvas
		canvas := ui.Box(c.Key("mote-graph-canvas")).
			Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Focusable().
			FocusRing(false)

		cur := ui.CursorDefault
		if gs.dragKind == graphDragPan {
			cur = ui.CursorGrabbing
		} else if hoveredIdx >= 0 || gs.dragKind == graphDragNode {
			cur = ui.CursorPointer
		}
		canvas.Cursor(cur)

		hitTestNode := func(localX, localY, rectW, rectH float32) int {
			graphStateMu.Lock()
			defer graphStateMu.Unlock()
			z := clampGraphZoom(gs.zoom)
			cx := float64(rectW)*0.5 + gs.panX
			cy := float64(rectH)*0.5 + gs.panY
			wx := (float64(localX) - cx) / z
			wy := (float64(localY) - cy) / z

			bestIdx := -1
			bestDist := 1e18
			for i := len(gs.nodes) - 1; i >= 0; i-- {
				if localMask != nil && !localMask[i] {
					continue
				}
				nd := gs.nodes[i]
				hitR := graphNodeRadius(nd) + 6.0/z
				dx := wx - nd.X
				dy := wy - nd.Y
				dSq := dx*dx + dy*dy
				if dSq <= hitR*hitR && dSq < bestDist {
					bestDist = dSq
					bestIdx = i
				}
			}
			return bestIdx
		}

		// Read canvas bounds during the build pass (inFrame == true); HandleInput runs
		// asynchronously during event delivery after ui.Element handles expire in mygo v0.11.
		canvasRect := canvas.Bounds()
		if canvasRect.W > 0 && canvasRect.H > 0 {
			graphStateMu.Lock()
			gs.canvasW = canvasRect.W
			gs.canvasH = canvasRect.H
			graphStateMu.Unlock()
		}

		canvas.HandleInput(func(ev ui.InputEvent) bool {
			rw, rh := canvasRect.W, canvasRect.H
			if rw <= 0 || rh <= 0 {
				graphStateMu.Lock()
				rw, rh = gs.canvasW, gs.canvasH
				graphStateMu.Unlock()
			}
			if rw <= 0 || rh <= 0 {
				rw, rh = 960, 640
			}
			switch ev.Kind {
			case ui.InputScroll:
				factor := math.Exp(-float64(ev.DY) * 0.008)
				if !ev.Precise {
					if ev.DY < 0 {
						factor = 1.14
					} else if ev.DY > 0 {
						factor = 1.0 / 1.14
					}
				}
				graphStateMu.Lock()
				oldZ := clampGraphZoom(gs.zoom)
				newZ := clampGraphZoom(oldZ * factor)
				// Cursor-centered zoom: preserve world point under (ev.X, ev.Y)
				cx := float64(rw)*0.5 + gs.panX
				cy := float64(rh)*0.5 + gs.panY
				wx := (float64(ev.X) - cx) / oldZ
				wy := (float64(ev.Y) - cy) / oldZ
				gs.zoom = newZ
				gs.panX = float64(ev.X) - float64(rw)*0.5 - wx*newZ
				gs.panY = float64(ev.Y) - float64(rh)*0.5 - wy*newZ
				graphStateMu.Unlock()
				return true

			case ui.InputZoom:
				scale := float64(ev.Scale)
				if scale > 0 && !math.IsNaN(scale) && !math.IsInf(scale, 0) {
					graphStateMu.Lock()
					oldZ := clampGraphZoom(gs.zoom)
					newZ := clampGraphZoom(oldZ * scale)
					cx := float64(rw)*0.5 + gs.panX
					cy := float64(rh)*0.5 + gs.panY
					wx := (float64(ev.X) - cx) / oldZ
					wy := (float64(ev.Y) - cy) / oldZ
					gs.zoom = newZ
					gs.panX = float64(ev.X) - float64(rw)*0.5 - wx*newZ
					gs.panY = float64(ev.Y) - float64(rh)*0.5 - wy*newZ
					graphStateMu.Unlock()
				}
				return true

			case ui.InputPointerMove:
				graphStateMu.Lock()
				dKind := gs.dragKind
				dIdx := gs.dragNodeIdx
				startX, startY := gs.dragStartX, gs.dragStartY
				startPan := gs.dragStartPan
				z := clampGraphZoom(gs.zoom)
				px, py := gs.panX, gs.panY
				graphStateMu.Unlock()

				if dKind == graphDragNode && dIdx >= 0 {
					moved := math.Hypot(float64(ev.X-startX), float64(ev.Y-startY)) >= graphDragClickThresh
					cx := float64(rw)*0.5 + px
					cy := float64(rh)*0.5 + py
					wx := (float64(ev.X) - cx) / z
					wy := (float64(ev.Y) - cy) / z
					graphStateMu.Lock()
					if dIdx < len(gs.nodes) {
						gs.nodes[dIdx].X = wx
						gs.nodes[dIdx].Y = wy
						gs.nodes[dIdx].VX = 0
						gs.nodes[dIdx].VY = 0
						if moved {
							gs.dragMoved = true
							gs.temp = 0.35
							gs.simSteps = 0
							gs.settled = false
						}
					}
					graphStateMu.Unlock()
					return true
				}
				if dKind == graphDragPan {
					dx := float64(ev.X - startX)
					dy := float64(ev.Y - startY)
					graphStateMu.Lock()
					gs.panX = startPan[0] + dx
					gs.panY = startPan[1] + dy
					if math.Hypot(dx, dy) >= graphDragClickThresh {
						gs.dragMoved = true
					}
					graphStateMu.Unlock()
					return true
				}

				hit := hitTestNode(ev.X, ev.Y, rw, rh)
				graphStateMu.Lock()
				changed := gs.hoveredIdx != hit
				gs.hoveredIdx = hit
				graphStateMu.Unlock()
				if changed {
					c.Invalidate()
				}
				return changed

			case ui.InputPointerDown:
				hit := hitTestNode(ev.X, ev.Y, rw, rh)
				graphStateMu.Lock()
				gs.lastMods = ev.Mods
				gs.dragStartX = ev.X
				gs.dragStartY = ev.Y
				gs.dragMoved = false
				if hit >= 0 {
					gs.dragKind = graphDragNode
					gs.dragNodeIdx = hit
					gs.hoveredIdx = hit
				} else {
					gs.dragKind = graphDragPan
					gs.dragNodeIdx = -1
					gs.dragStartPan = [2]float64{gs.panX, gs.panY}
				}
				graphStateMu.Unlock()
				return true

			case ui.InputPointerUp:
				graphStateMu.Lock()
				dKind := gs.dragKind
				dIdx := gs.dragNodeIdx
				wasMoved := gs.dragMoved
				mods := gs.lastMods | ev.Mods
				var clickedNode *GraphNode
				if ev.Kind == ui.InputPointerUp && dKind == graphDragNode && !wasMoved && dIdx >= 0 && dIdx < len(gs.nodes) {
					cp := gs.nodes[dIdx]
					clickedNode = &cp
					if cp.Kind != GraphNodeBoard {
						gs.lastContextNoteID = cp.ID
					}
				}
				if dKind == graphDragNode && wasMoved {
					gs.temp = 0.22
					gs.simSteps = 0
					gs.settled = false
				}
				gs.dragKind = graphDragNone
				gs.dragNodeIdx = -1
				gs.dragMoved = false
				graphStateMu.Unlock()

				if clickedNode != nil {
					splitOpen := mods&(ui.Cmd|ui.Ctrl) != 0
					a.activateGraphNode(*clickedNode, splitOpen)
				}
				return dKind != graphDragNone
			}
			return false
		})

		canvas.Draw(func(p *ui.Painter, r ui.Rect) {
			graphStateMu.Lock()
			if r.W > 0 && r.H > 0 {
				gs.canvasW = r.W
				gs.canvasH = r.H
			}
			nodesSnap := append([]GraphNode(nil), gs.nodes...)
			edgesSnap := append([]GraphEdge(nil), gs.edges...)
			graphStateMu.Unlock()

			cx := float64(r.X) + float64(r.W)*0.5 + panX
			cy := float64(r.Y) + float64(r.H)*0.5 + panY

			matchesFilter := func(nd GraphNode) bool {
				return graphNodeMatchesFilter(nd, queryLow)
			}

			edgeBaseCol := theme.RGBF(100, 116, 139, 0.24)
			edgeHiCol := design.Alpha(design.ColorBrandAccent(), 0.80)
			edgeDimCol := theme.RGBF(100, 116, 139, 0.06)
			if dark {
				edgeBaseCol = theme.RGBF(148, 163, 184, 0.22)
				edgeDimCol = theme.RGBF(148, 163, 184, 0.05)
			}

			p.Clip(r, 0, func() {
				// Draw edges
				for _, e := range edgesSnap {
					if e.FromIdx < 0 || e.ToIdx < 0 || e.FromIdx >= len(nodesSnap) || e.ToIdx >= len(nodesSnap) {
						continue
					}
					if localMask != nil && (!localMask[e.FromIdx] || !localMask[e.ToIdx]) {
						continue
					}
					u := nodesSnap[e.FromIdx]
					v := nodesSnap[e.ToIdx]
					x1 := float32(cx + u.X*zoom)
					y1 := float32(cy + u.Y*zoom)
					x2 := float32(cx + v.X*zoom)
					y2 := float32(cy + v.Y*zoom)

					col := edgeBaseCol
					sw := float32(1.15)
					if hoverNeighbors != nil {
						if e.FromIdx == hoveredIdx || e.ToIdx == hoveredIdx {
							col = edgeHiCol
							sw = 1.9
						} else {
							col = edgeDimCol
						}
					} else if queryLow != "" && (!matchesFilter(u) && !matchesFilter(v)) {
						col = edgeDimCol
					}

					seg := [2][2]float32{{x1, y1}, {x2, y2}}
					p.StrokePolyline(seg[:], sw, col)
				}

				// Draw nodes & crisp labels
				textBaseCol := design.ColorForeground()
				rimBaseCol := theme.RGBF(255, 255, 255, 0.85)
				if dark {
					rimBaseCol = theme.RGBF(15, 23, 42, 0.85)
				}

				type pendingGraphLabel struct {
					priority int
					x        float32
					y        float32
					box      ui.Rect
					text     string
					fontSize float32
					col      ui.Color
					force    bool
				}
				var labels []pendingGraphLabel

				for i, nd := range nodesSnap {
					if localMask != nil && !localMask[i] {
						continue
					}
					sx := float32(cx + nd.X*zoom)
					sy := float32(cy + nd.Y*zoom)
					rad := float32(graphNodeRadius(nd) * math.Max(0.75, math.Min(1.45, math.Sqrt(zoom))))
					if sx+rad < r.X-120 || sx-rad > r.X+r.W+120 || sy+rad < r.Y-60 || sy-rad > r.Y+r.H+60 {
						continue
					}

					isHovered := i == hoveredIdx
					isFocused := i == centerIdx && centerID != ""
					isDimmed := false
					if hoverNeighbors != nil && !hoverNeighbors[i] {
						isDimmed = true
					} else if queryLow != "" && !matchesFilter(nd) {
						isDimmed = true
					}

					fillCol := graphNodeColor(nd, colorMode, dark)
					rimCol := rimBaseCol
					labelCol := textBaseCol
					if isDimmed {
						fillCol = design.Alpha(fillCol, 0.18)
						rimCol = design.Alpha(rimCol, 0.18)
						labelCol = design.Alpha(labelCol, 0.22)
					}

					if isHovered || isFocused {
						haloR := rad + 4.5
						haloRect := ui.Rect{X: sx - haloR, Y: sy - haloR, W: haloR * 2, H: haloR * 2}
						p.Fill(haloRect, design.Alpha(fillCol, 0.22), haloR)
					}

					nodeRect := ui.Rect{X: sx - rad, Y: sy - rad, W: rad * 2, H: rad * 2}
					cornerR := rad
					if nd.Kind == GraphNodeBoard {
						// Rounded square badge distinguishes Whiteboards from circular Notes at a glance!
						cornerR = max(3, rad*0.42)
					}
					p.Fill(nodeRect, fillCol, cornerR)
					p.Stroke(nodeRect, rimCol, cornerR, 1.35)

					showLabel := isHovered || isFocused || zoom >= 0.62 || (queryLow != "" && !isDimmed)
					if showLabel && !isDimmed {
						lbl := truncateRunes(nd.Title, 26)
						fontSize := float32(11.5)
						if isHovered || isFocused {
							fontSize = 12.5
						}
						tw, _ := p.MeasureText(0, ui.Span{Text: lbl, Size: fontSize})
						if tw <= 0 {
							tw = float32(len([]rune(lbl))) * fontSize * 0.54
						}
						lx := sx - tw*0.5
						ly := sy + rad + 14
						prio := nd.Degree
						if isFocused {
							prio += 1000
						}
						if isHovered {
							prio += 2000
						}
						labels = append(labels, pendingGraphLabel{
							priority: prio,
							x:        lx,
							y:        ly,
							box:      ui.Rect{X: lx - 4, Y: ly - fontSize, W: tw + 8, H: fontSize + 5},
							text:     lbl,
							fontSize: fontSize,
							col:      labelCol,
							force:    isHovered || isFocused,
						})
					}
				}

				sort.SliceStable(labels, func(aIdx, bIdx int) bool {
					return labels[aIdx].priority > labels[bIdx].priority
				})
				placedBoxes := make([]ui.Rect, 0, len(labels))
				rectsOverlap := func(aBox, bBox ui.Rect) bool {
					return aBox.X < bBox.X+bBox.W && aBox.X+aBox.W > bBox.X &&
						aBox.Y < bBox.Y+bBox.H && aBox.Y+aBox.H > bBox.Y
				}
				for _, lb := range labels {
					if !lb.force {
						collides := false
						for _, pb := range placedBoxes {
							if rectsOverlap(lb.box, pb) {
								collides = true
								break
							}
						}
						if collides {
							continue
						}
					}
					placedBoxes = append(placedBoxes, lb.box)
					p.Text(lb.x, lb.y, lb.text, lb.fontSize, lb.col)
				}
			})
		})

		// 2. Calm Floating Liquid Glass Controls Bar (below topbar, 0pt hover reflow)
		a.renderGraphControlsBar(c, gs, centerIdx >= 0, localActive)

		// 3. Subtle Legend / Stats Pill (bottom-left)
		a.renderGraphLegendPill(c, gs, colorMode)
	})
}

func (a *App) renderGraphControlsBar(c *ui.Context, gs *graphViewState, hasFocusNote, localActive bool) {
	barWrap := ui.Row(c.Key("graph-controls-layer")).
		Absolute().
		Top(HeaderH + 14).
		Left(16).
		Right(16).
		Justify(ui.Center).
		AlignItems(ui.Center).
		PassThrough().
		ZIndex(2)

	barWrap.Children(func() {
		bar := ui.Row(c.Key("graph-controls-pill")).
			Height(38).
			Padding(0, 10).
			Gap(8).
			AlignItems(ui.Center)
		design.ApplyLiquidGlass(c, bar, design.GlassPill, design.RadiusPill)

		bar.Children(func() {
			// 1. Global vs Local toggle
			renderScopeBtn := func(key, label string, active, enabled bool, onClick func()) {
				btn := ui.ButtonBase(c.Key(key)).
					Label(label).
					Height(26).
					Padding(0, 10).
					Radius(design.RadiusPill).
					Row().
					Center().
					FocusRing(false)
				if enabled {
					btn.Cursor(ui.CursorPointer).OnClick(onClick)
				}
				fg := design.ColorMutedForeground()
				if !enabled {
					fg = design.Alpha(fg, 0.45)
				} else if active {
					btn.Background(design.ColorWashActive())
					fg = design.ColorForeground()
				} else if btn.Hovered() {
					btn.Background(design.ColorWashHover())
					fg = design.ColorForeground()
				}
				btn.Children(func() {
					// Uniform FontWeight(500) guarantees 0pt horizontal reflow when switching pills.
					ui.Text(c, label).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						FontWeight(500).
						TextColor(fg)
				})
			}

			renderScopeBtn("graph-scope-global", "Global", !localActive, true, func() {
				graphStateMu.Lock()
				gs.localMode = false
				graphStateMu.Unlock()
				c.Invalidate()
			})
			renderScopeBtn("graph-scope-local", "Local", localActive, hasFocusNote, func() {
				graphStateMu.Lock()
				gs.localMode = true
				graphStateMu.Unlock()
				c.Invalidate()
			})

			ui.Box(c).Width(1).Height(16).Background(design.ColorSurfaceRim())

			// 2. Search filter input
			graphStateMu.Lock()
			localQuery := gs.searchQuery
			curColor := gs.colorMode
			graphStateMu.Unlock()

			ui.Row(c.Key("graph-search-box")).
				Width(176).
				Height(26).
				Padding(0, 8).
				Radius(design.RadiusPill).
				Background(design.ColorSurfaceSubtle()).
				Border(0.5, design.ColorBorder()).
				AlignItems(ui.Center).
				Gap(5).
				Children(func() {
					design.Icon(c, "search", 12, design.ColorMutedForeground())
					prevQ := localQuery
					_ = ui.TextInputBase(c.Key("graph-search-input"), &localQuery).
						Label("Filter graph nodes").
						Grow(1).
						MinWidth(0).
						FillHeight().
						Font(theme.UIFamily()).
						FontSize(12).
						TextColor(design.ColorForeground()).
						Placeholder("Filter nodes…").
						PlaceholderColor(design.ColorFieldPlaceholder()).
						CaretColor(theme.Caret()).
						SelectionColor(theme.Selection()).
						FocusRing(false)
					if localQuery != prevQ {
						graphStateMu.Lock()
						gs.searchQuery = localQuery
						graphStateMu.Unlock()
						c.Invalidate()
					}
					// Fixed 16×16 clear slot guarantees 0pt reflow
					ui.Box(c).Size(16, 16).Center().Shrink(0).Children(func() {
						if localQuery != "" {
							clr := ui.ButtonBase(c.Key("graph-search-clear")).
								Label("Clear graph filter").
								Size(16, 16).
								Radius(8).
								Center().
								FocusRing(false).
								Cursor(ui.CursorPointer).
								OnClick(func() {
									graphStateMu.Lock()
									gs.searchQuery = ""
									graphStateMu.Unlock()
									c.Invalidate()
								})
							clr.Children(func() {
								design.Icon(c, "x", 11, design.ColorMutedForeground())
							})
						}
					})
				})

			ui.Box(c).Width(1).Height(16).Background(design.ColorSurfaceRim())

			// 3. Color-by toggle (Type / Folder / Tag)
			for _, opt := range []struct {
				mode  GraphColorMode
				label string
			}{
				{GraphColorByType, "Type"},
				{GraphColorByFolder, "Folder"},
				{GraphColorByTag, "Tag"},
			} {
				m := opt.mode
				lbl := opt.label
				isAct := curColor == m
				btn := ui.ButtonBase(c.Key("graph-color-"+string(m))).
					Label("Color by "+lbl).
					Height(26).
					Padding(0, 8).
					Radius(design.RadiusPill).
					Row().
					Center().
					FocusRing(false).
					Cursor(ui.CursorPointer).
					OnClick(func() {
						graphStateMu.Lock()
						gs.colorMode = m
						graphStateMu.Unlock()
						c.Invalidate()
					})
				fg := design.ColorMutedForeground()
				if isAct {
					btn.Background(design.ColorWashActive())
					fg = design.ColorForeground()
				} else if btn.Hovered() {
					btn.Background(design.ColorWashHover())
					fg = design.ColorForeground()
				}
				btn.Children(func() {
					// Uniform FontWeight(500) guarantees 0pt horizontal reflow when switching pills.
					ui.Text(c, lbl).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						FontWeight(500).
						TextColor(fg)
				})
			}

			ui.Box(c).Width(1).Height(16).Background(design.ColorSurfaceRim())

			// 4. Reset view
			resetBtn := design.GhostButton("graph-reset-view").
				Size(design.ButtonXs).
				Height(26).
				Radius(design.RadiusPill).
				Icon("rotate-ccw").
				Label("Reset view").
				OnClick(func() {
					graphStateMu.Lock()
					gs.panX = 0
					gs.panY = 0
					gs.zoom = 1.0
					gs.temp = 0.45
					gs.simSteps = 0
					gs.settled = len(gs.nodes) <= 1
					graphStateMu.Unlock()
					c.Invalidate()
				}).
				Render(c)
			design.TooltipBelow(c, resetBtn, "Reset pan, zoom, and layout")
		})
	})
}

func (a *App) renderGraphLegendPill(c *ui.Context, gs *graphViewState, mode GraphColorMode) {
	graphStateMu.Lock()
	nCount := len(gs.nodes)
	eCount := len(gs.edges)
	z := clampGraphZoom(gs.zoom)
	graphStateMu.Unlock()

	pill := ui.Row(c.Key("graph-legend-pill")).
		Absolute().
		Bottom(14).
		Left(16).
		Height(28).
		Padding(0, 12).
		Gap(10).
		AlignItems(ui.Center).
		PassThrough().
		ZIndex(2)
	design.ApplyLiquidGlass(c, pill, design.GlassPill, design.RadiusPill)

	pill.Children(func() {
		if mode == GraphColorByType {
			renderLegendDot := func(col ui.Color, label string, square bool) {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					r := float32(4)
					if square {
						r = 2
					}
					ui.Box(c).Size(8, 8).Radius(r).Background(col)
					ui.Text(c, label).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(11).
						TextColor(design.ColorMutedForeground())
				})
			}
			renderLegendDot(design.ColorBrandAccent(), "Notes", false)
			renderLegendDot(theme.Hex(0x10b981), "Records", false)
			renderLegendDot(theme.Hex(0x8b5cf6), "Canvases", true)
			ui.Box(c).Width(1).Height(12).Background(design.ColorSurfaceRim())
		}
		ui.Text(c, fmt.Sprintf("%d nodes · %d links · %d%%", nCount, eCount, int(math.Round(z*100)))).
			SingleLine().
			Font(theme.UIFamily()).
			FontSize(11).
			TextColor(design.ColorMutedForeground())
	})
}

func graphNodeMatchesFilter(nd GraphNode, rawQuery string) bool {
	queryLow := strings.ToLower(strings.TrimSpace(rawQuery))
	if queryLow == "" {
		return true
	}
	tagQuery := strings.TrimPrefix(queryLow, "#")
	if strings.HasPrefix(queryLow, "#") {
		if tagQuery == "" {
			return len(nd.Tags) > 0 || strings.TrimSpace(nd.PrimaryTag) != ""
		}
		for _, t := range nd.Tags {
			if strings.Contains(strings.ToLower(strings.TrimPrefix(t, "#")), tagQuery) {
				return true
			}
		}
		if nd.PrimaryTag != "" && strings.Contains(strings.ToLower(strings.TrimPrefix(nd.PrimaryTag, "#")), tagQuery) {
			return true
		}
		return strings.Contains(strings.ToLower(nd.Title), queryLow)
	}
	if strings.Contains(strings.ToLower(nd.Title), queryLow) ||
		strings.Contains(strings.ToLower(nd.FolderPath), queryLow) ||
		strings.Contains(strings.ToLower(string(nd.Kind)), queryLow) {
		return true
	}
	for _, t := range nd.Tags {
		if strings.Contains(strings.ToLower(strings.TrimPrefix(t, "#")), tagQuery) {
			return true
		}
	}
	return nd.PrimaryTag != "" && strings.Contains(strings.ToLower(strings.TrimPrefix(nd.PrimaryTag, "#")), tagQuery)
}
