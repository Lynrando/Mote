package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/editor"
	"github.com/Lynrando/Mote/internal/ui/state"
)

const (
	linksTabBacklinks = 0 // Backlinks (N): incoming note backlinks + attached standalone whiteboards
	linksTabOutgoing  = 1 // References (M): outgoing noteLink references extracted from ContentJSON
	linksTabUnlinked  = 2 // Unlinked (K): active notes mentioning this note's title without an explicit link
)

var noteLinkMarkerBytes = []byte("noteLink")

type refItemKind uint8

const (
	refKindNote refItemKind = iota
	refKindWhiteboard
)

type refLinkItem struct {
	Kind     refItemKind
	TargetID string
	Title    string
	Heading  string
	Context  string
}

type linksPanelState struct {
	noteID      string
	activeTab   int
	userSetTab  bool
	collapsed   bool
	userToggled bool

	cachedValid          bool
	cachedLastSavedVer   uint64
	cachedExtVer         uint64
	cachedJSONLen        int
	cachedJSONHash       uint64
	cachedNotesVer       uint64
	cachedWBVer          uint64
	cachedIncludesHidden bool
	cachedOutgoing       []refLinkItem

	cachedUnlinkedValid    bool
	cachedUnlinkedNotesVer uint64
	cachedUnlinkedHidden   bool
	cachedUnlinkedTitle    string
	cachedUnlinked         []model.UnlinkedMention

	deletedValid    bool
	deletedNotesVer uint64
	deletedWBVer    uint64
	deletedIDs      map[string]struct{}
}

func linksSnapVersions(snap state.WorkspaceSnapshot) (notesVer, wbVer uint64) {
	if snap.NotesVer > 0 || snap.WhiteboardsVer > 0 {
		return snap.NotesVer, snap.WhiteboardsVer
	}
	return snap.Version, snap.Version
}

var (
	linksPanelMu    sync.Mutex
	linksPanelByApp = make(map[*App]*linksPanelState)
)

func getLinksPanelState(a *App, noteID string) *linksPanelState {
	linksPanelMu.Lock()
	defer linksPanelMu.Unlock()
	st, ok := linksPanelByApp[a]
	if !ok {
		st = &linksPanelState{noteID: noteID}
		linksPanelByApp[a] = st
		return st
	}
	if st.noteID != noteID {
		st.noteID = noteID
		st.activeTab = linksTabBacklinks
		st.userSetTab = false
		st.collapsed = false
		st.userToggled = false
		st.cachedValid = false
		st.cachedLastSavedVer = 0
		st.cachedExtVer = 0
		st.cachedJSONLen = 0
		st.cachedJSONHash = 0
		st.cachedNotesVer = 0
		st.cachedWBVer = 0
		st.cachedOutgoing = nil
		st.cachedUnlinkedValid = false
		st.cachedUnlinkedNotesVer = 0
		st.cachedUnlinkedTitle = ""
		st.cachedUnlinked = nil
	}
	return st
}

func getDeletedIDSet(st *linksPanelState, snap state.WorkspaceSnapshot) map[string]struct{} {
	total := len(snap.DeletedNotes) + len(snap.DeletedHiddenNotes) + len(snap.DeletedWhiteboards) + len(snap.DeletedHiddenWhiteboards)
	if total == 0 {
		return nil
	}
	notesVer, wbVer := linksSnapVersions(snap)
	hasVer := notesVer > 0 || wbVer > 0
	if st != nil && hasVer {
		linksPanelMu.Lock()
		if st.deletedValid && st.deletedNotesVer == notesVer && st.deletedWBVer == wbVer {
			cached := st.deletedIDs
			linksPanelMu.Unlock()
			return cached
		}
		linksPanelMu.Unlock()
	}
	set := make(map[string]struct{}, total)
	for _, dn := range snap.DeletedNotes {
		set[dn.ID] = struct{}{}
	}
	for _, dn := range snap.DeletedHiddenNotes {
		set[dn.ID] = struct{}{}
	}
	for _, dwb := range snap.DeletedWhiteboards {
		set[dwb.ID] = struct{}{}
	}
	for _, dwb := range snap.DeletedHiddenWhiteboards {
		set[dwb.ID] = struct{}{}
	}
	if st != nil && hasVer {
		linksPanelMu.Lock()
		st.deletedIDs = set
		st.deletedNotesVer = notesVer
		st.deletedWBVer = wbVer
		st.deletedValid = true
		linksPanelMu.Unlock()
	}
	return set
}

func buildIncomingRefItems(
	backlinks []noteops.BacklinkItem,
	attachedBoards []model.WhiteboardSummary,
	snap state.WorkspaceSnapshot,
	appState *state.AppState,
) []refLinkItem {
	if len(backlinks) == 0 && len(attachedBoards) == 0 {
		return nil
	}

	useStateIdx := snap.Version > 0 && appState != nil && appState.SnapshotVersion() == snap.Version
	var noteTitles map[string]string
	lookupFreshTitle := func(id string) (string, bool) {
		if useStateIdx {
			var (
				n  noteops.NoteSummary
				ok bool
			)
			if snap.IncludesHidden {
				n, ok = appState.FindNoteAny(id)
			} else {
				n, ok = appState.FindNote(id)
			}
			if ok && n.DeletedAt == nil {
				return noteDisplayTitle(n.Title, n.Excerpt), true
			}
			return "", false
		}
		if noteTitles == nil {
			noteTitles = make(map[string]string, len(snap.Notes))
			for _, n := range snap.Notes {
				if n.DeletedAt == nil {
					noteTitles[n.ID] = noteDisplayTitle(n.Title, n.Excerpt)
				}
			}
		}
		t, ok := noteTitles[id]
		return t, ok
	}

	out := make([]refLinkItem, 0, len(backlinks)+len(attachedBoards))
	seen := make(map[string]struct{}, len(backlinks)+len(attachedBoards))

	for _, bl := range backlinks {
		if !snap.IncludesHidden && bl.EffectiveHidden {
			continue
		}
		id := strings.TrimSpace(bl.NoteID)
		if id == "" {
			continue
		}
		key := "n:" + id
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		title := noteDisplayTitle(bl.Title, bl.Excerpt)
		if fresh, ok := lookupFreshTitle(id); ok {
			title = fresh
		}
		out = append(out, refLinkItem{
			Kind:     refKindNote,
			TargetID: id,
			Title:    title,
			Context:  strings.TrimSpace(bl.Context),
		})
	}

	for _, wb := range attachedBoards {
		id := strings.TrimSpace(wb.ID)
		if id == "" || wb.DeletedAt != nil || wb.IsEmbedded {
			continue
		}
		if !snap.IncludesHidden && wb.EffectiveHidden {
			continue
		}
		key := "wb:" + id
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, refLinkItem{
			Kind:     refKindWhiteboard,
			TargetID: id,
			Title:    whiteboardDisplayTitle(wb.Title),
		})
	}
	return out
}

func extractOutgoingRefItems(contentJSON []byte, snap state.WorkspaceSnapshot) []refLinkItem {
	return extractOutgoingRefItemsWithState(contentJSON, snap, nil)
}

func extractOutgoingRefItemsWithState(contentJSON []byte, snap state.WorkspaceSnapshot, appState *state.AppState) []refLinkItem {
	return extractOutgoingRefItemsCached(contentJSON, snap, appState, nil)
}

func extractOutgoingRefItemsCached(contentJSON []byte, snap state.WorkspaceSnapshot, appState *state.AppState, st *linksPanelState) []refLinkItem {
	extracted := tiptap.ExtractNoteLinks(contentJSON)
	if len(extracted) == 0 {
		return nil
	}

	useStateIdx := snap.Version > 0 && appState != nil && appState.SnapshotVersion() == snap.Version

	var (
		activeNotes       map[string]noteops.NoteSummary
		activeNoteByTitle map[string]noteops.NoteSummary
		activeBoards      map[string]model.WhiteboardSummary
		deletedIDs        map[string]struct{}
		deletedLoaded     bool
	)

	findActiveNote := func(id string) (noteops.NoteSummary, bool) {
		if useStateIdx {
			var (
				n  noteops.NoteSummary
				ok bool
			)
			if snap.IncludesHidden {
				n, ok = appState.FindNoteAny(id)
			} else {
				n, ok = appState.FindNote(id)
			}
			if ok && n.DeletedAt == nil {
				return n, true
			}
			return noteops.NoteSummary{}, false
		}
		if activeNotes == nil {
			activeNotes = make(map[string]noteops.NoteSummary, len(snap.Notes)+len(snap.HiddenNotes))
			for _, n := range snap.Notes {
				if n.DeletedAt == nil {
					activeNotes[n.ID] = n
				}
			}
			if snap.IncludesHidden {
				for _, n := range snap.HiddenNotes {
					if n.DeletedAt == nil {
						activeNotes[n.ID] = n
					}
				}
			}
		}
		n, ok := activeNotes[id]
		return n, ok
	}

	findActiveNoteByTitle := func(lowTitle string) (noteops.NoteSummary, bool) {
		if activeNoteByTitle == nil {
			activeNoteByTitle = make(map[string]noteops.NoteSummary, len(snap.Notes)+len(snap.HiddenNotes))
			add := func(n noteops.NoteSummary) {
				if n.DeletedAt != nil {
					return
				}
				if low := strings.ToLower(strings.TrimSpace(n.Title)); low != "" {
					if _, exists := activeNoteByTitle[low]; !exists {
						activeNoteByTitle[low] = n
					}
				}
			}
			for _, n := range snap.Notes {
				add(n)
			}
			if snap.IncludesHidden {
				for _, n := range snap.HiddenNotes {
					add(n)
				}
			}
		}
		n, ok := activeNoteByTitle[lowTitle]
		return n, ok
	}

	findActiveBoard := func(id string) (model.WhiteboardSummary, bool) {
		if useStateIdx {
			var (
				wb model.WhiteboardSummary
				ok bool
			)
			if snap.IncludesHidden {
				wb, ok = appState.FindWhiteboardAny(id)
			} else {
				wb, ok = appState.FindWhiteboard(id)
			}
			if ok && wb.DeletedAt == nil && !wb.IsEmbedded {
				return wb, true
			}
			return model.WhiteboardSummary{}, false
		}
		if activeBoards == nil {
			activeBoards = make(map[string]model.WhiteboardSummary, len(snap.Whiteboards)+len(snap.HiddenWhiteboards))
			for _, wb := range snap.Whiteboards {
				if wb.DeletedAt == nil && !wb.IsEmbedded {
					activeBoards[wb.ID] = wb
				}
			}
			if snap.IncludesHidden {
				for _, wb := range snap.HiddenWhiteboards {
					if wb.DeletedAt == nil && !wb.IsEmbedded {
						activeBoards[wb.ID] = wb
					}
				}
			}
		}
		wb, ok := activeBoards[id]
		return wb, ok
	}

	isHiddenOrDeletedID := func(id string) bool {
		if !snap.IncludesHidden {
			if useStateIdx {
				if _, ok := appState.FindHiddenNote(id); ok {
					return true
				}
				if _, ok := appState.FindHiddenWhiteboard(id); ok {
					return true
				}
			} else {
				for _, hn := range snap.HiddenNotes {
					if hn.ID == id {
						return true
					}
				}
				for _, hwb := range snap.HiddenWhiteboards {
					if hwb.ID == id {
						return true
					}
				}
			}
		}
		if !deletedLoaded {
			deletedIDs = getDeletedIDSet(st, snap)
			deletedLoaded = true
		}
		_, isDeleted := deletedIDs[id]
		return isDeleted
	}

	out := make([]refLinkItem, 0, len(extracted))
	seen := make(map[string]struct{}, len(extracted))
	for _, nl := range extracted {
		tid := strings.TrimSpace(nl.TargetID)
		heading := strings.TrimSpace(nl.Heading)
		label := strings.TrimSpace(nl.Label)
		if label == "" {
			label = strings.TrimSpace(nl.RawTarget)
		}

		var item refLinkItem
		resolved := false

		if tid != "" {
			if n, ok := findActiveNote(tid); ok {
				item = refLinkItem{
					Kind:     refKindNote,
					TargetID: n.ID,
					Title:    noteDisplayTitle(n.Title, n.Excerpt),
					Heading:  heading,
				}
				resolved = true
			} else if wb, ok := findActiveBoard(tid); ok {
				item = refLinkItem{
					Kind:     refKindWhiteboard,
					TargetID: wb.ID,
					Title:    whiteboardDisplayTitle(wb.Title),
				}
				resolved = true
			} else if label != "" && !isHiddenOrDeletedID(tid) {
				item = refLinkItem{
					Kind:     refKindNote,
					TargetID: tid,
					Title:    label,
					Heading:  heading,
				}
				resolved = true
			}
		} else if label != "" {
			if n, ok := findActiveNoteByTitle(strings.ToLower(label)); ok {
				item = refLinkItem{
					Kind:     refKindNote,
					TargetID: n.ID,
					Title:    noteDisplayTitle(n.Title, n.Excerpt),
					Heading:  heading,
				}
				resolved = true
			}
		}

		if !resolved {
			continue
		}
		dedupeKey := fmt.Sprintf("%d:%s#%s", item.Kind, item.TargetID, strings.ToLower(item.Heading))
		if _, dup := seen[dedupeKey]; dup {
			continue
		}
		seen[dedupeKey] = struct{}{}
		out = append(out, item)
	}
	return out
}

// renderBacklinksCard renders the structured transparent in-flow bottom references section:
//   - Mounted inside BlockEditor's scroll container below the document body (never sticky/docked)
//   - Completely transparent (ui.Transparent) with a subtle 0.5pt top divider, aligned 0.0pt flush with colMaxW
//   - Two calm tabs ("Backlinks (N)" + "References (M)"); clicking either while collapsed auto-expands
//   - Right-side chevron collapse/expand toggle (zero "?" help icon, zero "×" close icon)
//   - Strictly zero footprint when N==0 && M==0.
func (a *App) renderBacklinksCard(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	colMaxW float32,
	fullWidth bool,
	note *noteops.NoteDetail,
	attachedBoards []model.WhiteboardSummary,
) {
	if note == nil {
		return
	}
	noteID := note.ID

	a.mu.Lock()
	var backlinks []noteops.BacklinkItem
	if a.noteBacklinksID == noteID && len(a.noteBacklinks) > 0 {
		backlinks = a.noteBacklinks
	}
	var (
		savedJSON    json.RawMessage
		lastSavedVer uint64
		extVer       uint64
		useVerKey    bool
	)
	if a.activeNoteID == noteID {
		lastSavedVer = a.noteLastSavedVer
		extVer = a.noteExtVer
		useVerKey = lastSavedVer > 0
		savedJSON = a.noteLastSavedJSON
	}
	a.mu.Unlock()

	if len(savedJSON) == 0 {
		savedJSON = note.ContentJSON
	}

	st := getLinksPanelState(a, noteID)
	incoming := buildIncomingRefItems(backlinks, attachedBoards, snap, a.st)

	// Parse outgoing links strictly from the last saved JSON snapshot (skipping live unsaved edits
	// and bypassing FNV hashing + JSON decoding altogether when no "noteLink" token is present).
	needParse := true
	hasMarker := false
	var jsonHash uint64
	var outgoing []refLinkItem
	notesVer, wbVer := linksSnapVersions(snap)
	if useVerKey {
		linksPanelMu.Lock()
		exactHit := st.cachedValid &&
			st.cachedExtVer == extVer &&
			st.cachedNotesVer == notesVer &&
			st.cachedWBVer == wbVer &&
			st.cachedIncludesHidden == snap.IncludesHidden &&
			st.cachedJSONLen == len(savedJSON) &&
			st.cachedLastSavedVer == lastSavedVer
		if exactHit {
			outgoing = st.cachedOutgoing
			needParse = false
		}
		linksPanelMu.Unlock()
	}
	if needParse {
		hasMarker = bytes.Contains(savedJSON, noteLinkMarkerBytes)
		if hasMarker && !useVerKey {
			h := fnv.New64a()
			_, _ = h.Write(savedJSON)
			jsonHash = h.Sum64()
		}
		linksPanelMu.Lock()
		exactHit := !useVerKey &&
			st.cachedValid &&
			st.cachedExtVer == extVer &&
			st.cachedNotesVer == notesVer &&
			st.cachedWBVer == wbVer &&
			st.cachedIncludesHidden == snap.IncludesHidden &&
			st.cachedJSONLen == len(savedJSON) &&
			st.cachedLastSavedVer == 0 &&
			st.cachedJSONHash == jsonHash
		if exactHit {
			outgoing = st.cachedOutgoing
			needParse = false
		} else if !hasMarker {
			if st.noteID == noteID {
				st.cachedLastSavedVer = lastSavedVer
				st.cachedExtVer = extVer
				st.cachedJSONLen = len(savedJSON)
				st.cachedJSONHash = 0
				st.cachedNotesVer = notesVer
				st.cachedWBVer = wbVer
				st.cachedIncludesHidden = snap.IncludesHidden
				st.cachedOutgoing = nil
				st.cachedValid = true
			}
			needParse = false
		}
		linksPanelMu.Unlock()
	}

	if needParse {
		parsed := extractOutgoingRefItemsCached(savedJSON, snap, a.st, st)
		linksPanelMu.Lock()
		if st.noteID == noteID {
			st.cachedLastSavedVer = lastSavedVer
			st.cachedExtVer = extVer
			st.cachedJSONLen = len(savedJSON)
			st.cachedJSONHash = jsonHash
			st.cachedNotesVer = notesVer
			st.cachedWBVer = wbVer
			st.cachedIncludesHidden = snap.IncludesHidden
			st.cachedOutgoing = parsed
			st.cachedValid = true
		}
		outgoing = parsed
	} else {
		linksPanelMu.Lock()
	}

	// Cache Unlinked Mentions cleanly per (noteID, notesVer, includesHidden, trimmedTitle).
	includeHidden := snap.IncludesHidden || a.route == RouteHidden
	trimmedTitle := strings.TrimSpace(note.Title)
	needUnlinked := !st.cachedUnlinkedValid ||
		st.cachedUnlinkedNotesVer != notesVer ||
		st.cachedUnlinkedHidden != includeHidden ||
		st.cachedUnlinkedTitle != trimmedTitle
	var unlinked []model.UnlinkedMention
	if !needUnlinked {
		unlinked = st.cachedUnlinked
	}
	linksPanelMu.Unlock()

	if needUnlinked {
		var fetched []model.UnlinkedMention
		if ops := a.st.NoteOps(); ops != nil && utf8.RuneCountInString(trimmedTitle) >= 2 {
			vis := noteops.VisibilityExcludeHidden
			if includeHidden {
				vis = noteops.VisibilityAll
			}
			if list, err := ops.GetUnlinkedMentions(context.Background(), noteID, vis); err == nil {
				fetched = list
			}
		}
		linksPanelMu.Lock()
		if st.noteID == noteID {
			st.cachedUnlinked = fetched
			st.cachedUnlinkedNotesVer = notesVer
			st.cachedUnlinkedHidden = includeHidden
			st.cachedUnlinkedTitle = trimmedTitle
			st.cachedUnlinkedValid = true
		}
		linksPanelMu.Unlock()
		unlinked = fetched
	}

	linksPanelMu.Lock()
	if !st.userSetTab {
		if len(incoming) > 0 {
			st.activeTab = linksTabBacklinks
		} else if len(outgoing) > 0 {
			st.activeTab = linksTabOutgoing
		} else if len(unlinked) > 0 {
			st.activeTab = linksTabUnlinked
		} else {
			st.activeTab = linksTabBacklinks
		}
	}
	activeTab := st.activeTab
	collapsed := st.collapsed
	linksPanelMu.Unlock()

	inCount := len(incoming)
	outCount := len(outgoing)
	unlinkedCount := len(unlinked)
	if inCount == 0 && outCount == 0 && unlinkedCount == 0 {
		return
	}

	outer := ui.Column(c).Key("note-backlinks-sec-"+noteID).
		FillWidth().
		Background(ui.Transparent).
		AlignItems(ui.Center).
		Padding(16, 0, 8, 0).
		Shrink(0)

	outer.Children(func() {
		col := ui.Column(c).Key("note-links-col-"+noteID).
			FillWidth().
			Background(ui.Transparent).
			Padding(0, editor.EditorTopHandleGutterWidth).
			AlignItems(ui.Stretch)
		if !fullWidth && colMaxW > 0 {
			col.MaxWidth(colMaxW + 2*editor.EditorTopHandleGutterWidth)
		}

		col.Children(func() {
			expanded := !collapsed
			sec := ui.Column(c).Key("note-links-inner-"+noteID).
				FillWidth().
				Background(ui.Transparent).
				BorderWidth(0.5, 0, 0, 0).
				BorderColor(design.ColorSurfaceRim()).
				AlignItems(ui.Stretch)

			sec.Children(func() {
				// Calm 40pt transparent header bar aligned 0.0pt flush with the reading column (UI_UX_SPEC.md §2.3 & §5).
				hdr := ui.Row(c).Key("links-tab-bar").
					FillWidth().
					Height(40).
					Background(ui.Transparent).
					AlignItems(ui.Center)
				hdr.Children(func() {
					renderTab := func(key, label, tooltip string, count, tabIdx int) {
						active := activeTab == tabIdx && expanded
						btn := ui.ButtonBase(c.Key(key)).
							Label(label).
							Tooltip(tooltip).
							FillHeight().
							Background(ui.Transparent).
							Padding(0, 0).
							Margin(0, 16, 0, 0).
							Column().
							Justify(ui.SpaceBetween).
							AlignItems(ui.Stretch).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							OnClick(func() {
								linksPanelMu.Lock()
								st.activeTab = tabIdx
								st.userSetTab = true
								if st.collapsed {
									st.collapsed = false
									st.userToggled = true
								}
								linksPanelMu.Unlock()
							})
						fg := design.ColorMutedForeground()
						weight := 400
						if active {
							fg = design.ColorForeground()
							weight = 600
						} else if btn.Hovered() {
							fg = design.ColorForeground()
						} else if count == 0 {
							fg = design.Alpha(design.ColorMutedForeground(), 0.55)
						}
						btn.Children(func() {
							ui.Box(c).Height(1.5)
							ui.Text(c, label).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(weight).
								TextColor(fg)
							ui.Box(c).FillWidth().Height(1.5).Children(func() {
								if active {
									ui.Box(c).Key("links-active-bar-" + noteID).
										Fill().
										Radius(1).
										PassThrough().
										Background(design.ColorBrandAccent()).
										Transition(design.WithMotion(c, design.TransitionMatchedIndicator("links-tab:"+noteID)))
								}
							})
						})
					}

					renderTab("links-tab-in", fmt.Sprintf("Backlinks (%d)", inCount), "Notes & canvases linking to this page", inCount, linksTabBacklinks)
					renderTab("links-tab-out", fmt.Sprintf("References (%d)", outCount), "Pages linked from this page", outCount, linksTabOutgoing)
					renderTab("links-tab-unlinked", fmt.Sprintf("Unlinked (%d)", unlinkedCount), "Notes mentioning this page's title without a link", unlinkedCount, linksTabUnlinked)

					ui.Spacer(c)

					// Subtle "View in Graph" icon action in References header (26x26 fixed slot, 0pt hover reflow).
					graphBtn := ui.ButtonBase(c.Key("links-view-graph-btn")).
						Label("View in Graph").
						Tooltip("View in Knowledge Graph").
						Size(26, 26).
						Margin(0, 2, 0, 0).
						Radius(design.SurfaceRadiusControl()).
						Center().
						FocusRing(false).
						Cursor(ui.CursorPointer).
						Transition(design.WithMotion(c, design.TransitionColors())).
						OnClick(func() {
							a.OpenGraphView(noteID)
						})
					if graphBtn.Hovered() {
						graphBtn.Background(design.ColorWashHover())
					} else {
						graphBtn.Background(ui.Transparent)
					}
					graphBtn.Children(func() {
						design.Icon(c, "share", 13.5, design.ColorMutedForeground())
					})

					// Right chevron toggle (same width, smooth pre-layout expand/collapse, zero "?" or "×").
					toggleLabel := "Collapse references"
					if !expanded {
						toggleLabel = "Expand references"
					}
					trig := ui.ButtonBase(c.Key("links-collapse-btn")).
						Label(toggleLabel).
						Tooltip(toggleLabel).
						Size(26, 26).
						Radius(design.SurfaceRadiusControl()).
						Center().
						FocusRing(false).
						Cursor(ui.CursorPointer).
						Transition(design.WithMotion(c, design.TransitionColors())).
						OnClick(func() {
							nextCollapsed := expanded
							linksPanelMu.Lock()
							st.collapsed = nextCollapsed
							st.userToggled = true
							linksPanelMu.Unlock()
						})
					if trig.Hovered() {
						trig.Background(design.ColorWashHover())
					} else {
						trig.Background(ui.Transparent)
					}
					rotTarget := float32(0)
					if expanded {
						rotTarget = 180
					}
					rotDeg := rotTarget
					if !c.Preferences().ReduceMotion && !c.Instant() {
						anim := design.AnimDisclosure
						if !expanded {
							anim = design.AnimDisclosureOut
						}
						rotDeg = trig.AnimateTo("chev-rot", rotTarget, anim)
					}
					trig.Children(func() {
						ui.Box(c).Size(14, 14).Center().TransformOrigin(0.5, 0.5).Rotate(rotDeg).Children(func() {
							design.Icon(c, "chevron-down", 14, design.ColorMutedForeground())
						})
					})
				})

				// Smooth pre-layout collapsible transparent body flowing naturally inside the page scroll.
				design.Disclosure(c, "links-panel-disclosure-"+noteID, expanded, func() {
					if activeTab == linksTabUnlinked {
						a.renderUnlinkedMentionsTabBody(c, st, noteID, unlinked)
						return
					}

					activeList := incoming
					emptyHint := "No backlinks yet"
					if activeTab == linksTabOutgoing {
						activeList = outgoing
						emptyHint = "No outgoing references"
					}

					if len(activeList) == 0 {
						ui.Row(c).FillWidth().Background(ui.Transparent).Padding(8, 0).Children(func() {
							ui.Text(c, emptyHint).
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorMutedForeground())
						})
						return
					}

					ui.Column(c).Key("links-list-items").FillWidth().Background(ui.Transparent).Padding(4, 0, 4, 0).Gap(2).Children(func() {
						for idx, ref := range activeList {
							item := ref
							rowKey := fmt.Sprintf("links-row-%d-%d-%s", activeTab, idx, item.TargetID)
							hasCtx := item.Context != ""
							var row ui.Element
							row = ui.ButtonBase(c.Key(rowKey)).
								Label(item.Title).
								FillWidth().
								Radius(design.SurfaceRadiusControl()).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								Transition(design.WithMotion(c, design.TransitionColors())).
								OnClick(func() {
									if isSplitModifierClick(c, row) {
										a.openReferenceLinkSplit(item)
										return
									}
									a.openReferenceLink(noteID, item)
								})
							if hasCtx {
								row.Column().Padding(6, 8).Gap(2).AlignItems(ui.Stretch)
							} else {
								row.Row().Height(30).Padding(0, 8).Gap(8).Justify(ui.Start).AlignItems(ui.Center)
							}

							hovered := row.Hovered()
							linkCol := theme.Link()
							if hovered {
								row.Background(design.ColorWashHover())
								linkCol = theme.LinkHover()
							} else {
								row.Background(ui.Transparent)
							}
							renderTitleLine := func() {
								iconName := "doc-blue-lines"
								if item.Kind == refKindWhiteboard {
									iconName = "board"
								}
								design.Icon(c, iconName, 14, linkCol)
								ui.Text(c, item.Title).
									SingleLine().
									Shrink(1).
									MinWidth(0).
									Font(theme.UIFamily()).
									FontSize(design.TextSM).
									TextColor(linkCol)
								if item.Heading != "" {
									ui.Text(c, "› "+item.Heading).
										SingleLine().
										Shrink(1).
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										TextColor(design.ColorMutedForeground())
								}
								if item.Kind == refKindWhiteboard {
									ui.Spacer(c)
									design.NewBadge("Canvas").Render(c)
								}
							}
							row.Children(func() {
								if hasCtx {
									ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(renderTitleLine)
									ui.Text(c, truncateRunes(item.Context, 96)).
										SingleLine().
										Padding(0, 0, 0, 22).
										Font(theme.UIFamily()).
										FontSize(11.5).
										TextColor(design.ColorMutedForeground())
								} else {
									renderTitleLine()
								}
							})
						}
					})
				})
			})
		})
	})
}

func (a *App) openReferenceLink(currentNoteID string, item refLinkItem) {
	switch item.Kind {
	case refKindWhiteboard:
		if item.TargetID != "" {
			if _, isHidden := a.st.FindHiddenWhiteboard(item.TargetID); isHidden {
				if a.route == RouteHidden {
					a.openHiddenItem("whiteboard", item.TargetID)
					return
				}
				a.ToastInfo("This canvas is in Hidden", "Open Hidden (⌘⇧H) to view it.")
				return
			}
			a.OpenWhiteboard(item.TargetID)
		}
	default:
		if item.TargetID == "" {
			return
		}
		if item.TargetID == currentNoteID && item.Heading != "" && a.noteEditor != nil {
			a.noteEditor.ScrollToHeading(item.Heading)
			return
		}
		if _, isHidden := a.st.FindHiddenNote(item.TargetID); isHidden {
			if a.route == RouteHidden {
				a.noteScrollHeading = item.Heading
				a.openHiddenItem("note", item.TargetID)
				return
			}
			a.ToastInfo("This note is in Hidden", "Open Hidden (⌘⇧H) to view it.")
			return
		}
		a.noteScrollHeading = item.Heading
		a.OpenNote(item.TargetID)
	}
}

func (a *App) openReferenceLinkSplit(item refLinkItem) {
	if item.TargetID == "" {
		return
	}
	switch item.Kind {
	case refKindWhiteboard:
		a.OpenSplitWhiteboard(item.TargetID)
	default:
		a.OpenSplitNote(item.TargetID)
		if h := strings.TrimSpace(item.Heading); h != "" {
			a.setPendingSplitScroll(h, "")
			if a.split.noteEditor != nil && a.split.noteID == item.TargetID {
				a.split.noteEditor.ScrollToHeading(h)
			}
		}
	}
}

func (a *App) renderUnlinkedMentionsTabBody(
	c *ui.Context,
	st *linksPanelState,
	activeNoteID string,
	unlinked []model.UnlinkedMention,
) {
	if len(unlinked) == 0 {
		ui.Row(c).FillWidth().Background(ui.Transparent).Padding(8, 0).Children(func() {
			ui.Text(c, "No unlinked mentions").
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				TextColor(design.ColorMutedForeground())
		})
		return
	}

	ui.Column(c).Key("links-unlinked-items").FillWidth().Background(ui.Transparent).Padding(4, 0, 4, 0).Gap(3).Children(func() {
		for idx, mention := range unlinked {
			m := mention
			srcTitle := noteDisplayTitle(m.SourceTitle, m.Context)
			rowKey := fmt.Sprintf("links-unlinked-row-%d-%s", idx, m.SourceNoteID)

			rowWrap := ui.Row(c).Key(rowKey).
				FillWidth().
				Padding(4, 6, 4, 8).
				Radius(design.SurfaceRadiusControl()).
				AlignItems(ui.Center).
				Gap(8).
				Transition(design.WithMotion(c, design.TransitionColors()))
			if rowWrap.Hovered() {
				rowWrap.Background(design.ColorWashHover())
			} else {
				rowWrap.Background(ui.Transparent)
			}

			rowWrap.Children(func() {
				var navBtn ui.Element
				navBtn = ui.ButtonBase(c.Key(rowKey + ":open")).
					Label(srcTitle).
					Grow(1).
					Shrink(1).
					MinWidth(0).
					Column().
					Gap(2).
					AlignItems(ui.Stretch).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					OnClick(func() {
						if isSplitModifierClick(c, navBtn) {
							a.OpenSplitNote(m.SourceNoteID)
							return
						}
						a.openReferenceLink(activeNoteID, refLinkItem{
							Kind:     refKindNote,
							TargetID: m.SourceNoteID,
							Title:    srcTitle,
						})
					})
				linkCol := theme.Link()
				if navBtn.Hovered() {
					linkCol = theme.LinkHover()
				}
				navBtn.Children(func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						design.Icon(c, "file-text", 14, linkCol)
						ui.Text(c, srcTitle).
							SingleLine().
							Shrink(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(design.TextSM).
							TextColor(linkCol)
					})
					if snippet := strings.TrimSpace(m.Context); snippet != "" {
						ui.Text(c, truncateRunes(snippet, 96)).
							SingleLine().
							Padding(0, 0, 0, 22).
							Font(theme.UIFamily()).
							FontSize(11.5).
							TextColor(design.ColorMutedForeground())
					}
				})

				// Fixed-geometry Link action button (0pt hover reflow).
				linkBtn := design.OutlineButton(rowKey + ":link").
					Size(design.ButtonXs).
					Height(24).
					Icon("link").
					Label("Link").
					OnClick(func() {
						a.linkUnlinkedMentionWithUndo(st, m.SourceNoteID, activeNoteID, srcTitle)
					}).
					Render(c)
				design.TooltipBelow(c, linkBtn, "Convert mention to [[wikilink]]")
			})
		}
	})
}

func (a *App) linkUnlinkedMentionWithUndo(st *linksPanelState, sourceNoteID, targetNoteID, sourceTitle string) {
	if a == nil || a.st == nil {
		return
	}
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(sourceNoteID) == "" || strings.TrimSpace(targetNoteID) == "" {
		return
	}
	a.flushActiveNote()
	_ = a.FlushSplitView()
	ctx := context.Background()

	// Capture prior revision of sourceNoteID BEFORE mutating so ToastUndo can restore it cleanly.
	prevDetail, prevErr := ops.GetNoteSkipMarkdown(ctx, sourceNoteID)
	var prevTitle string
	var prevJSON json.RawMessage
	if prevErr == nil && prevDetail != nil {
		prevTitle = prevDetail.Title
		prevJSON = append(json.RawMessage(nil), prevDetail.ContentJSON...)
	}

	_, linkedCount, err := ops.LinkUnlinkedMention(ctx, sourceNoteID, targetNoteID)
	if err != nil {
		a.ToastError("Failed to link mention", err.Error())
		return
	}
	if linkedCount == 0 {
		a.ToastInfo("No unlinked mentions found to convert")
		return
	}

	refreshAfterLink := func() {
		a.noteDetailCache.clear()
		if st != nil {
			linksPanelMu.Lock()
			st.cachedUnlinkedValid = false
			linksPanelMu.Unlock()
		}
		_ = a.st.Refresh(context.Background())
		vis := noteops.VisibilityExcludeHidden
		if a.route == RouteHidden {
			vis = noteops.VisibilityAll
		}
		if bl, blErr := ops.GetBacklinksWithVisibility(context.Background(), targetNoteID, vis); blErr == nil && bl != nil {
			a.mu.Lock()
			if a.activeNoteID == targetNoteID {
				a.noteBacklinks = bl.Backlinks
				a.noteBacklinksID = targetNoteID
			}
			a.mu.Unlock()
		}
		if a.split.open && a.split.noteID == sourceNoteID {
			a.ensureSplitNoteLoaded(sourceNoteID, true)
		}
		a.st.Invalidate()
	}
	refreshAfterLink()

	msg := fmt.Sprintf("Linked mention in %q", sourceTitle)
	if len(prevJSON) == 0 {
		a.ToastSuccess(msg)
		return
	}
	a.showToastUndo(msg, "Undo", func() {
		restoreTitle := prevTitle
		restoreJSON := append(json.RawMessage(nil), prevJSON...)
		if _, uErr := ops.UpdateNote(context.Background(), sourceNoteID, noteops.UpdateNoteInput{
			Title:       &restoreTitle,
			ContentJSON: &restoreJSON,
		}); uErr != nil {
			a.ToastError("Failed to undo link", uErr.Error())
			return
		}
		refreshAfterLink()
	})
}
