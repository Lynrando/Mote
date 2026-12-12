package shell

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/state"
)

type deepLinkState struct {
	queue                    []string
	pendingClipboard         string
	pendingNoteScrollBlockID string
	pendingSplitHeading      string
	pendingSplitBlockID      string
}

var (
	deepLinkMu  sync.Mutex
	deepLinkMap = make(map[*App]*deepLinkState)
)

func (a *App) deepLinkUI() *deepLinkState {
	deepLinkMu.Lock()
	defer deepLinkMu.Unlock()
	st, ok := deepLinkMap[a]
	if !ok {
		st = &deepLinkState{}
		deepLinkMap[a] = st
	}
	return st
}

func cleanupDeepLinkState(a *App) {
	deepLinkMu.Lock()
	delete(deepLinkMap, a)
	deepLinkMu.Unlock()
}

func (a *App) setPendingNoteScrollBlock(blockID string) {
	dl := a.deepLinkUI()
	deepLinkMu.Lock()
	dl.pendingNoteScrollBlockID = strings.TrimSpace(blockID)
	deepLinkMu.Unlock()
}

func (a *App) consumePendingNoteScrollBlock() string {
	dl := a.deepLinkUI()
	deepLinkMu.Lock()
	blk := dl.pendingNoteScrollBlockID
	dl.pendingNoteScrollBlockID = ""
	deepLinkMu.Unlock()
	return blk
}

func (a *App) setPendingSplitScroll(heading, blockID string) {
	dl := a.deepLinkUI()
	deepLinkMu.Lock()
	if strings.TrimSpace(heading) != "" {
		dl.pendingSplitHeading = strings.TrimSpace(heading)
	}
	if strings.TrimSpace(blockID) != "" {
		dl.pendingSplitBlockID = strings.TrimSpace(blockID)
	}
	deepLinkMu.Unlock()
}

func (a *App) consumePendingSplitScroll() (heading, blockID string) {
	dl := a.deepLinkUI()
	deepLinkMu.Lock()
	heading = dl.pendingSplitHeading
	blockID = dl.pendingSplitBlockID
	dl.pendingSplitHeading = ""
	dl.pendingSplitBlockID = ""
	deepLinkMu.Unlock()
	return heading, blockID
}

// EnqueueDeepLink validates rawURL and queues it to be opened safely on the MainView UI thread.
func (a *App) EnqueueDeepLink(rawURL string) error {
	if a == nil {
		return fmt.Errorf("app is nil")
	}
	trimmed := strings.TrimSpace(rawURL)
	if _, err := model.ParseDeepLink(trimmed); err != nil {
		return err
	}
	dl := a.deepLinkUI()
	deepLinkMu.Lock()
	dl.queue = append(dl.queue, trimmed)
	deepLinkMu.Unlock()
	if a.st != nil {
		a.st.Invalidate()
	}
	return nil
}

func (a *App) applyPendingDeepLinks(c *ui.Context) {
	if a == nil {
		return
	}
	dl := a.deepLinkUI()
	deepLinkMu.Lock()
	clip := dl.pendingClipboard
	dl.pendingClipboard = ""
	var queued []string
	if !a.IsWorkspaceDeferred() && !a.shouldShowOnboarding() && len(dl.queue) > 0 {
		queued = append([]string(nil), dl.queue...)
		dl.queue = dl.queue[:0]
	}
	deepLinkMu.Unlock()

	if c != nil && clip != "" {
		c.WriteClipboard(clip)
	}
	for _, rawURL := range queued {
		if err := a.OpenDeepLink(rawURL); err != nil {
			a.ToastError("Cannot open link", err.Error())
		}
	}
}

// OpenCommandSearchWithQuery opens the ⌘K Command Palette pre-populated with query.
func (a *App) OpenCommandSearchWithQuery(query string) {
	a.closeAllMenus()
	a.searchOpen = true
	a.searchQuery = query
	a.searchLastQuery = ""
	a.searchIndex = 0
	a.searchFocus = true
	a.searchScrollToSelected = true
	if a.st != nil {
		a.st.Invalidate()
	}
}

// OpenDeepLink resolves and navigates to a mote:// deep link URL on the UI thread,
// enforcing strict Hidden Space anti-leak guards when outside RouteHidden.
func (a *App) OpenDeepLink(rawURL string) error {
	if a == nil || a.st == nil {
		return fmt.Errorf("workspace is not active")
	}
	target, err := model.ParseDeepLink(rawURL)
	if err != nil {
		return err
	}

	snap := a.st.Snapshot()
	if snap.Version == 0 && a.st.NoteOps() != nil {
		_ = a.st.Refresh(context.Background())
		snap = a.st.Snapshot()
	}

	inHidden := a.route == RouteHidden
	denyHidden := func() error {
		a.ToastInfo("Hidden Space", "Unlock or open Hidden Space (⌘⇧H) to view this item")
		return nil
	}

	switch target.Kind {
	case model.DeepLinkHome:
		if inHidden {
			a.CloseHidden()
		}
		a.OpenWorkspaceRoot()
		return nil

	case model.DeepLinkSearch:
		a.OpenCommandSearchWithQuery(target.Query)
		return nil

	case model.DeepLinkGraph:
		focusID := ""
		if strings.TrimSpace(target.Note) != "" {
			n, isHidden, ok := a.resolveDeepLinkNote(snap, target.Note, inHidden)
			if !ok {
				return fmt.Errorf("note %q not found", target.Note)
			}
			if isHidden && !inHidden {
				return denyHidden()
			}
			focusID = n.ID
		}
		a.OpenGraphView(focusID)
		return nil

	case model.DeepLinkNote:
		n, isHidden, ok := a.resolveDeepLinkNote(snap, target.Ref, inHidden)
		if !ok {
			return fmt.Errorf("note %q not found", target.Ref)
		}
		if isHidden && !inHidden {
			return denyHidden()
		}
		if target.Split && !inHidden {
			a.OpenSplitNote(n.ID)
			if target.Heading != "" || target.Block != "" {
				a.setPendingSplitScroll(target.Heading, target.Block)
				if a.split.noteEditor != nil && a.split.noteID == n.ID {
					if target.Heading != "" {
						a.split.noteEditor.ScrollToHeading(target.Heading)
					}
					if target.Block != "" {
						a.split.noteEditor.ScrollToCommentThread("", target.Block, false)
					}
				}
			}
			return nil
		}
		if inHidden && isHidden {
			if target.Heading != "" {
				a.noteScrollHeading = target.Heading
			}
			if target.Block != "" {
				a.setPendingNoteScrollBlock(target.Block)
			}
			a.openHiddenItem("note", n.ID)
			if a.activeNoteID == n.ID && a.noteEditor != nil {
				if target.Heading != "" {
					a.noteEditor.ScrollToHeading(target.Heading)
				}
				if target.Block != "" {
					a.noteEditor.ScrollToCommentThread("", target.Block, false)
				}
			}
			return nil
		}
		if inHidden && !isHidden {
			a.CloseHidden()
		}
		if target.Heading != "" {
			a.noteScrollHeading = target.Heading
		}
		if target.Block != "" {
			a.setPendingNoteScrollBlock(target.Block)
		}
		a.OpenNote(n.ID)
		if a.activeNoteID == n.ID && a.noteEditor != nil {
			if target.Heading != "" {
				a.noteEditor.ScrollToHeading(target.Heading)
			}
			if target.Block != "" {
				a.noteEditor.ScrollToCommentThread("", target.Block, false)
			}
		}
		return nil

	case model.DeepLinkCollection:
		db, isHidden, ok := a.resolveDeepLinkCollection(snap, target.Ref, inHidden)
		if !ok {
			return fmt.Errorf("collection %q not found", target.Ref)
		}
		if isHidden && !inHidden {
			return denyHidden()
		}
		if target.Split && !inHidden {
			a.OpenSplitCollection(db.ID, target.View)
		} else if inHidden && isHidden {
			a.prepareCollectionSwitchForDeepLink(db.ID)
			a.openHiddenItem("collection", db.ID)
			a.selectCollectionViewByRef(snap, db.ID, target.View)
		} else {
			if inHidden && !isHidden {
				a.CloseHidden()
			}
			a.prepareCollectionSwitchForDeepLink(db.ID)
			a.OpenCollection(db.ID)
			a.selectCollectionViewByRef(snap, db.ID, target.View)
		}
		if strings.TrimSpace(target.Row) != "" {
			row, rowHidden, rowOK := a.resolveDeepLinkCollectionRow(snap, db.ID, target.Row, inHidden)
			if !rowOK {
				return fmt.Errorf("record %q not found in collection %q", target.Row, collectionDisplayTitle(db))
			}
			if rowHidden && !inHidden {
				return denyHidden()
			}
			a.openCollectionSidePeek(row.ID, false)
		}
		return nil

	case model.DeepLinkBoard:
		wb, isHidden, ok := a.resolveDeepLinkBoard(snap, target.Ref, inHidden)
		if !ok {
			return fmt.Errorf("board %q not found", target.Ref)
		}
		if isHidden && !inHidden {
			return denyHidden()
		}
		if target.Split && !inHidden {
			a.OpenSplitWhiteboard(wb.ID)
			return nil
		}
		if inHidden && isHidden {
			a.openHiddenItem("whiteboard", wb.ID)
			return nil
		}
		if inHidden && !isHidden {
			a.CloseHidden()
		}
		a.OpenWhiteboard(wb.ID)
		return nil

	default:
		return fmt.Errorf("unsupported deep link kind %q", target.Kind)
	}
}

type deepLinkCandidate[T any] struct {
	item   T
	hidden bool
}

// resolveDeepLinkItem resolves rawRef across visible/hidden pools using a uniform 3-pass
// precedence: (1) exact case-insensitive ID, (2) exact case-insensitive title/name,
// (3) case-insensitive ID prefix (ranked by betterPrefix when non-nil).
func resolveDeepLinkItem[T any](
	rawRef string,
	visPool, hidPool []deepLinkCandidate[T],
	preferHidden bool,
	idFn func(T) string,
	titleFn func(T) string,
	betterPrefix func(cand, best T) bool,
) (T, bool, bool) {
	var zero T
	ref := strings.TrimSpace(rawRef)
	if ref == "" {
		return zero, false, false
	}
	lowRef := strings.ToLower(ref)

	pools := [][]deepLinkCandidate[T]{visPool, hidPool}
	if preferHidden {
		pools = [][]deepLinkCandidate[T]{hidPool, visPool}
	}

	// 1. Exact ID match
	for _, pool := range pools {
		for _, c := range pool {
			if strings.EqualFold(idFn(c.item), ref) {
				return c.item, c.hidden, true
			}
		}
	}
	// 2. Exact case-insensitive Title/Name match
	for _, pool := range pools {
		for _, c := range pool {
			if strings.ToLower(strings.TrimSpace(titleFn(c.item))) == lowRef {
				return c.item, c.hidden, true
			}
		}
	}
	// 3. ID prefix match
	for _, pool := range pools {
		var best *deepLinkCandidate[T]
		for i := range pool {
			c := &pool[i]
			if strings.HasPrefix(strings.ToLower(idFn(c.item)), lowRef) {
				if best == nil {
					best = c
				} else if betterPrefix != nil && betterPrefix(c.item, best.item) {
					best = c
				}
			}
		}
		if best != nil {
			return best.item, best.hidden, true
		}
	}
	return zero, false, false
}

func (a *App) resolveDeepLinkNote(snap state.WorkspaceSnapshot, rawRef string, preferHidden bool) (noteops.NoteSummary, bool, bool) {
	visPool := make([]deepLinkCandidate[noteops.NoteSummary], 0, len(snap.Notes))
	for _, n := range snap.Notes {
		if n.DeletedAt == nil {
			visPool = append(visPool, deepLinkCandidate[noteops.NoteSummary]{item: n, hidden: n.EffectiveHidden})
		}
	}
	hidPool := make([]deepLinkCandidate[noteops.NoteSummary], 0, len(snap.HiddenNotes))
	for _, n := range snap.HiddenNotes {
		if n.DeletedAt == nil {
			hidPool = append(hidPool, deepLinkCandidate[noteops.NoteSummary]{item: n, hidden: true})
		}
	}
	return resolveDeepLinkItem(
		rawRef,
		visPool,
		hidPool,
		preferHidden,
		func(n noteops.NoteSummary) string { return n.ID },
		func(n noteops.NoteSummary) string { return n.Title },
		func(cand, best noteops.NoteSummary) bool {
			cStandalone := cand.DatabaseID == nil || *cand.DatabaseID == ""
			bStandalone := best.DatabaseID == nil || *best.DatabaseID == ""
			if cStandalone != bStandalone {
				return cStandalone
			}
			return cand.UpdatedAt > best.UpdatedAt
		},
	)
}

func (a *App) resolveDeepLinkCollection(snap state.WorkspaceSnapshot, rawRef string, preferHidden bool) (model.Database, bool, bool) {
	visPool := make([]deepLinkCandidate[model.Database], 0, len(snap.Databases))
	for _, db := range snap.Databases {
		if isVisibleCollection(db) {
			isHid := db.HiddenAt != nil
			if !isHid && a.st != nil {
				_, isHid = a.st.FindHiddenDatabase(db.ID)
			}
			visPool = append(visPool, deepLinkCandidate[model.Database]{item: db, hidden: isHid})
		}
	}
	hidPool := make([]deepLinkCandidate[model.Database], 0, len(snap.HiddenDatabases))
	for _, db := range snap.HiddenDatabases {
		if isVisibleCollection(db) {
			hidPool = append(hidPool, deepLinkCandidate[model.Database]{item: db, hidden: true})
		}
	}
	return resolveDeepLinkItem(
		rawRef,
		visPool,
		hidPool,
		preferHidden,
		func(db model.Database) string { return db.ID },
		func(db model.Database) string { return db.Name },
		nil,
	)
}

func (a *App) resolveDeepLinkCollectionRow(snap state.WorkspaceSnapshot, dbID, rawRowRef string, preferHidden bool) (noteops.NoteSummary, bool, bool) {
	var visPool, hidPool []deepLinkCandidate[noteops.NoteSummary]
	for _, n := range snap.Notes {
		if n.DeletedAt == nil && n.DatabaseID != nil && *n.DatabaseID == dbID {
			visPool = append(visPool, deepLinkCandidate[noteops.NoteSummary]{item: n, hidden: n.EffectiveHidden})
		}
	}
	for _, n := range snap.HiddenNotes {
		if n.DeletedAt == nil && n.DatabaseID != nil && *n.DatabaseID == dbID {
			hidPool = append(hidPool, deepLinkCandidate[noteops.NoteSummary]{item: n, hidden: true})
		}
	}
	return resolveDeepLinkItem(
		rawRowRef,
		visPool,
		hidPool,
		preferHidden,
		func(n noteops.NoteSummary) string { return n.ID },
		func(n noteops.NoteSummary) string { return n.Title },
		nil,
	)
}

func (a *App) prepareCollectionSwitchForDeepLink(dbID string) {
	cs := a.colState()
	if cs.activeDBID == dbID {
		return
	}
	a.flushPendingCollectionTitle()
	_ = a.flushPeekNote()
	_ = a.flushTemplateEditor()
	cs.activeDBID = dbID
	cs.activeViewID = ""
	cs.peekNoteID = ""
	cs.peekDBID = ""
	cs.peekLoadedID = ""
	cs.peekLoadFailedID = ""
	a.closeCollectionPopovers()
}

func (a *App) selectCollectionViewByRef(snap state.WorkspaceSnapshot, dbID, rawViewRef string) {
	viewRef := strings.TrimSpace(rawViewRef)
	if viewRef == "" {
		return
	}
	low := strings.ToLower(viewRef)
	views := a.workspaceIdx(snap).ensureDBIndex(snap, dbID).views
	if len(views) == 0 && a.st != nil && a.st.NoteOps() != nil {
		if detail, err := a.st.NoteOps().GetCollection(context.Background(), dbID); err == nil && detail != nil {
			for _, vi := range detail.Views {
				views = append(views, model.View{
					ID:       vi.ID,
					Name:     vi.Name,
					ViewType: vi.ViewType,
				})
			}
		}
	}
	var matchedID string
	for _, v := range views {
		if strings.EqualFold(v.ID, viewRef) {
			matchedID = v.ID
			break
		}
	}
	if matchedID == "" {
		for _, v := range views {
			if strings.ToLower(strings.TrimSpace(v.Name)) == low {
				matchedID = v.ID
				break
			}
		}
	}
	if matchedID == "" {
		for _, v := range views {
			if strings.ToLower(strings.TrimSpace(v.ViewType)) == low || strings.HasPrefix(strings.ToLower(v.ID), low) {
				matchedID = v.ID
				break
			}
		}
	}
	if matchedID != "" {
		cs := a.colState()
		cs.activeDBID = dbID
		cs.activeViewID = matchedID
		if a.st != nil {
			a.st.Invalidate()
		}
	}
}

func (a *App) resolveDeepLinkBoard(snap state.WorkspaceSnapshot, rawRef string, preferHidden bool) (model.WhiteboardSummary, bool, bool) {
	visPool := make([]deepLinkCandidate[model.WhiteboardSummary], 0, len(snap.Whiteboards))
	for _, wb := range snap.Whiteboards {
		if wb.DeletedAt == nil && !wb.IsEmbedded {
			visPool = append(visPool, deepLinkCandidate[model.WhiteboardSummary]{item: wb, hidden: wb.EffectiveHidden})
		}
	}
	hidPool := make([]deepLinkCandidate[model.WhiteboardSummary], 0, len(snap.HiddenWhiteboards))
	for _, wb := range snap.HiddenWhiteboards {
		if wb.DeletedAt == nil && !wb.IsEmbedded {
			hidPool = append(hidPool, deepLinkCandidate[model.WhiteboardSummary]{item: wb, hidden: true})
		}
	}
	return resolveDeepLinkItem(
		rawRef,
		visPool,
		hidPool,
		preferHidden,
		func(wb model.WhiteboardSummary) string { return wb.ID },
		func(wb model.WhiteboardSummary) string { return wb.Title },
		func(cand, best model.WhiteboardSummary) bool {
			return cand.UpdatedAt > best.UpdatedAt
		},
	)
}

// CurrentDeepLinkTarget returns the canonical DeepLinkTarget for the active workspace view.
func (a *App) CurrentDeepLinkTarget() (model.DeepLinkTarget, bool) {
	if a == nil || a.st == nil {
		return model.DeepLinkTarget{}, false
	}
	if a.route == RouteHidden {
		if hidNote, ok := a.isHiddenOpenNote(); ok && hidNote != "" {
			return model.DeepLinkTarget{Kind: model.DeepLinkNote, Ref: hidNote}, true
		}
		if hidWB, ok := a.isHiddenOpenWhiteboard(); ok && hidWB != "" {
			return model.DeepLinkTarget{Kind: model.DeepLinkBoard, Ref: hidWB}, true
		}
		if a.isHiddenOpenCollection() {
			hs := a.hiddenUI()
			hiddenStateMu.Lock()
			colID := hs.openID
			hiddenStateMu.Unlock()
			if colID != "" {
				return model.DeepLinkTarget{Kind: model.DeepLinkCollection, Ref: colID}, true
			}
		}
		return model.DeepLinkTarget{}, false
	}

	switch a.route {
	case RouteNote:
		id := strings.TrimSpace(a.st.History().Current().ID)
		if id == "" {
			id = strings.TrimSpace(a.activeNoteID)
		}
		if id == "" {
			return model.DeepLinkTarget{}, false
		}
		return model.DeepLinkTarget{Kind: model.DeepLinkNote, Ref: id}, true

	case RouteCollection:
		id := strings.TrimSpace(a.st.History().Current().ID)
		if id == "" {
			return model.DeepLinkTarget{}, false
		}
		return model.DeepLinkTarget{Kind: model.DeepLinkCollection, Ref: id}, true

	case RouteWhiteboard:
		id := strings.TrimSpace(a.st.History().Current().ID)
		if id == "" {
			id = strings.TrimSpace(a.wbID)
		}
		if id == "" {
			return model.DeepLinkTarget{}, false
		}
		return model.DeepLinkTarget{Kind: model.DeepLinkBoard, Ref: id}, true

	case RouteGraph:
		return model.DeepLinkTarget{Kind: model.DeepLinkGraph, Note: a.graphFocusedNoteID()}, true

	case RouteHome:
		return model.DeepLinkTarget{Kind: model.DeepLinkHome}, true

	default:
		return model.DeepLinkTarget{}, false
	}
}

// CopyDeepLink formats target into its canonical mote:// URL, writes it to the clipboard,
// and shows a single "Link copied" confirmation toast.
func (a *App) CopyDeepLink(c *ui.Context, target model.DeepLinkTarget) string {
	formatted := model.FormatDeepLink(target)
	if formatted == "" {
		return ""
	}
	if c != nil {
		c.WriteClipboard(formatted)
	} else {
		dl := a.deepLinkUI()
		deepLinkMu.Lock()
		dl.pendingClipboard = formatted
		deepLinkMu.Unlock()
		if a != nil && a.st != nil {
			a.st.Invalidate()
		}
	}
	if a != nil {
		a.ToastSuccess("Link copied")
	}
	return formatted
}

// CopyCurrentDeepLink copies the canonical mote:// deep link for the currently open item.
func (a *App) CopyCurrentDeepLink(c *ui.Context) string {
	target, ok := a.CurrentDeepLinkTarget()
	if !ok {
		return ""
	}
	return a.CopyDeepLink(c, target)
}
