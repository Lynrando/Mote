package shell

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
)

type noteTagsUIState struct {
	editingNoteID    string
	draft            string
	needFocus        bool
	selectedIdx      int
	navigated        bool
	editorRect       ui.Rect
	editorPressedOut bool
	blurRequested    bool
	tagsCollapsed    bool
}

var (
	noteTagsStateMu  sync.Mutex
	noteTagsStateMap = make(map[*App]*noteTagsUIState)
)

func (a *App) noteTagsUI() *noteTagsUIState {
	noteTagsStateMu.Lock()
	defer noteTagsStateMu.Unlock()
	st, ok := noteTagsStateMap[a]
	if !ok {
		st = &noteTagsUIState{}
		noteTagsStateMap[a] = st
	}
	return st
}

func (a *App) closeNoteTagEditor() {
	st := a.noteTagsUI()
	noteTagsStateMu.Lock()
	st.editingNoteID = ""
	st.draft = ""
	st.needFocus = false
	st.selectedIdx = 0
	st.navigated = false
	st.editorRect = ui.Rect{}
	st.editorPressedOut = false
	st.blurRequested = false
	noteTagsStateMu.Unlock()
}

func (a *App) isNoteTagEditorOpen() bool {
	st := a.noteTagsUI()
	noteTagsStateMu.Lock()
	open := st.editingNoteID != ""
	noteTagsStateMu.Unlock()
	return open
}

func (a *App) startNoteTagEditing(noteID string) {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return
	}
	st := a.noteTagsUI()
	noteTagsStateMu.Lock()
	st.editingNoteID = id
	st.draft = ""
	st.needFocus = true
	st.selectedIdx = 0
	st.navigated = false
	st.editorPressedOut = false
	st.blurRequested = false
	noteTagsStateMu.Unlock()
	a.st.Invalidate()
}

func parseTagInputTokens(raw string) []string {
	raw = strings.ReplaceAll(raw, "，", ",")
	parts := strings.Split(raw, ",")
	var out []string
	for _, p := range parts {
		for _, tok := range strings.Fields(p) {
			clean := strings.TrimSpace(strings.TrimLeft(tok, "#"))
			if clean == "" {
				continue
			}
			dup := false
			for _, ex := range out {
				if strings.EqualFold(ex, clean) {
					dup = true
					break
				}
			}
			if !dup {
				out = append(out, clean)
			}
		}
	}
	return out
}

// addNoteTags persists one or more tags onto noteID, updates active note state immediately,
// and refreshes workspace tags/snapshots.
func (a *App) addNoteTags(noteID string, rawTags ...string) bool {
	ops := a.st.NoteOps()
	id := strings.TrimSpace(noteID)
	if ops == nil || id == "" {
		return false
	}
	var cleaned []string
	for _, raw := range rawTags {
		cleaned = append(cleaned, parseTagInputTokens(raw)...)
	}
	if len(cleaned) == 0 {
		return false
	}

	updated, err := ops.UpdateNote(context.Background(), id, noteops.UpdateNoteInput{
		AddTags: cleaned,
	})
	if err != nil {
		a.ToastError("Failed to add tag", err.Error())
		return false
	}
	if updated != nil {
		a.mu.Lock()
		if a.activeNote != nil && a.activeNote.ID == id {
			a.activeNote.Tags = append([]string(nil), updated.Tags...)
		}
		a.mu.Unlock()
	}
	_ = a.st.Refresh(context.Background())
	a.st.Invalidate()
	return true
}

// removeNoteTagWithUndo removes tagName from noteID immediately and offers a one-click Undo toast.
func (a *App) removeNoteTagWithUndo(noteID, tagName string) {
	ops := a.st.NoteOps()
	id := strings.TrimSpace(noteID)
	tag := strings.TrimSpace(strings.TrimLeft(tagName, "#"))
	if ops == nil || id == "" || tag == "" {
		return
	}

	updated, err := ops.UpdateNote(context.Background(), id, noteops.UpdateNoteInput{
		RemoveTags: []string{tag},
	})
	if err != nil {
		a.ToastError("Failed to remove tag", err.Error())
		return
	}
	if updated != nil {
		a.mu.Lock()
		if a.activeNote != nil && a.activeNote.ID == id {
			a.activeNote.Tags = append([]string(nil), updated.Tags...)
		}
		a.mu.Unlock()
	}
	_ = a.st.Refresh(context.Background())
	a.ToastUndo("Removed #"+tag, func() {
		a.addNoteTags(id, tag)
	})
}

// removeNoteTagQuiet detaches tagName from noteID without firing a toast,
// used inside multi-select tag picker popovers where toggling a checkbox is directly reversible.
func (a *App) removeNoteTagQuiet(noteID, tagName string) bool {
	ops := a.st.NoteOps()
	id := strings.TrimSpace(noteID)
	tag := strings.TrimSpace(strings.TrimLeft(tagName, "#"))
	if ops == nil || id == "" || tag == "" {
		return false
	}
	updated, err := ops.UpdateNote(context.Background(), id, noteops.UpdateNoteInput{
		RemoveTags: []string{tag},
	})
	if err != nil {
		a.ToastError("Failed to remove tag", err.Error())
		return false
	}
	if updated != nil {
		a.mu.Lock()
		if a.activeNote != nil && a.activeNote.ID == id {
			a.activeNote.Tags = append([]string(nil), updated.Tags...)
		}
		a.mu.Unlock()
	}
	_ = a.st.Refresh(context.Background())
	a.st.Invalidate()
	return true
}

// deleteWorkspaceTagWithUndo deletes tagName from the workspace Tags property and all
// notes carrying it, navigating back to Tags Index if currently viewing that tag,
// and offers a one-click ToastUndo that restores the tag and re-attaches it to every note.
func (a *App) deleteWorkspaceTagWithUndo(tagName string) {
	ops := a.st.NoteOps()
	tag := strings.TrimSpace(strings.TrimLeft(tagName, "#"))
	if ops == nil || tag == "" {
		return
	}
	ctx := context.Background()
	res, err := ops.DeleteTag(ctx, tag)
	if err != nil {
		a.ToastError("Failed to delete tag", err.Error())
		return
	}

	// Keep in-memory activeNote in sync if it held the deleted tag.
	a.mu.Lock()
	if a.activeNote != nil && len(a.activeNote.Tags) > 0 {
		next := make([]string, 0, len(a.activeNote.Tags))
		for _, existing := range a.activeNote.Tags {
			if !strings.EqualFold(strings.TrimSpace(existing), res.Label) && !strings.EqualFold(strings.TrimSpace(existing), tag) {
				next = append(next, existing)
			}
		}
		a.activeNote.Tags = next
	}
	a.mu.Unlock()

	_ = a.st.Refresh(ctx)
	cur := a.CurrentTarget()
	if cur.Kind == state.NavTag && (strings.EqualFold(cur.ID, res.Label) || strings.EqualFold(cur.ID, tag)) {
		a.OpenTags()
	}

	label := res.Label
	color := res.Color
	affected := append([]string(nil), res.AffectedNoteIDs...)
	a.ToastUndo("Deleted #"+label, func() {
		uCtx := context.Background()
		if uErr := ops.RestoreTag(uCtx, label, color, affected); uErr != nil {
			a.ToastError("Failed to restore tag", uErr.Error())
			return
		}
		a.mu.Lock()
		if a.activeNote != nil {
			for _, nid := range affected {
				if nid == a.activeNote.ID {
					has := false
					for _, ex := range a.activeNote.Tags {
						if strings.EqualFold(ex, label) {
							has = true
							break
						}
					}
					if !has {
						a.activeNote.Tags = append(a.activeNote.Tags, label)
					}
					break
				}
			}
		}
		a.mu.Unlock()
		_ = a.st.Refresh(uCtx)
		a.st.Invalidate()
	})
}

func (a *App) syncActiveNoteTagRename(oldLabel, newLabel string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeNote == nil || len(a.activeNote.Tags) == 0 {
		return
	}
	hasNew := false
	for _, ex := range a.activeNote.Tags {
		if strings.EqualFold(strings.TrimSpace(ex), newLabel) && !strings.EqualFold(strings.TrimSpace(ex), oldLabel) {
			hasNew = true
			break
		}
	}
	next := make([]string, 0, len(a.activeNote.Tags))
	for _, ex := range a.activeNote.Tags {
		if strings.EqualFold(strings.TrimSpace(ex), oldLabel) {
			if !hasNew {
				next = append(next, newLabel)
				hasNew = true
			}
			continue
		}
		next = append(next, ex)
	}
	a.activeNote.Tags = next
}

// renameWorkspaceTagWithUndo renames oldTag to newTag across the workspace with 1-click Undo.
func (a *App) renameWorkspaceTagWithUndo(oldTag, newTag string) bool {
	ops := a.st.NoteOps()
	oldClean := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(oldTag), "#"))
	newClean := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(newTag), "#"))
	if ops == nil || oldClean == "" || newClean == "" || oldClean == newClean {
		return false
	}
	// Block case-insensitive rename collisions against another existing workspace tag
	// so renaming never silently merges unrelated tags or corrupts Undo.
	if !strings.EqualFold(oldClean, newClean) {
		snap := a.st.Snapshot()
		for _, ti := range snap.Tags {
			if ti.Count <= 0 {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(ti.Label), newClean) {
				a.ToastError("Tag already exists", fmt.Sprintf("#%s already exists. Choose a different name.", strings.TrimSpace(ti.Label)))
				return false
			}
		}
	}
	ctx := context.Background()
	res, err := ops.RenameTag(ctx, oldClean, newClean)
	if err != nil {
		a.ToastError("Failed to rename tag", err.Error())
		return false
	}

	// Keep in-memory activeNote in sync if it held the renamed tag.
	a.syncActiveNoteTagRename(res.OldLabel, res.NewLabel)

	_ = a.st.Refresh(ctx)
	cur := a.CurrentTarget()
	if cur.Kind == state.NavTag && strings.EqualFold(cur.ID, res.OldLabel) {
		a.OpenTag(res.NewLabel)
	}

	oldLbl := res.OldLabel
	newLbl := res.NewLabel
	a.ToastUndo(fmt.Sprintf("Renamed #%s to #%s", oldLbl, newLbl), func() {
		uCtx := context.Background()
		if _, uErr := ops.RenameTag(uCtx, newLbl, oldLbl); uErr != nil {
			a.ToastError("Failed to undo rename", uErr.Error())
			return
		}
		a.syncActiveNoteTagRename(newLbl, oldLbl)
		_ = a.st.Refresh(uCtx)
		if cCur := a.CurrentTarget(); cCur.Kind == state.NavTag && strings.EqualFold(cCur.ID, newLbl) {
			a.OpenTag(oldLbl)
		}
		a.st.Invalidate()
	})
	return true
}

func (a *App) resolveTagColors(snap state.WorkspaceSnapshot, label string) (bg, fg, dot ui.Color) {
	norm := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(label), "#"))
	hint := ""
	if ti, ok := a.workspaceIdx(snap).tagByLower[norm]; ok {
		hint = ti.Color
	}
	return design.TagColors(label, hint)
}

func tagHoverFill(dot ui.Color) ui.Color {
	if theme.Dark() {
		return design.Alpha(dot, 0.28)
	}
	return design.Alpha(dot, 0.20)
}

type noteTagSuggestion struct {
	Name   string
	Color  string
	Count  int
	Create bool
}

func buildNoteTagSuggestions(allTags []noteops.TagInfo, existing []string, draft string) []noteTagSuggestion {
	existingSet := make(map[string]struct{}, len(existing))
	for _, t := range existing {
		existingSet[strings.ToLower(strings.TrimSpace(t))] = struct{}{}
	}
	q := strings.ToLower(strings.TrimSpace(strings.TrimLeft(draft, "#")))
	var out []noteTagSuggestion
	exactMatch := false
	for _, ti := range allTags {
		name := strings.TrimSpace(ti.Label)
		if name == "" || ti.Count <= 0 {
			continue
		}
		lower := strings.ToLower(name)
		if _, has := existingSet[lower]; has {
			if q != "" && lower == q {
				exactMatch = true
			}
			continue
		}
		if q == "" || strings.Contains(lower, q) {
			if q != "" && lower == q {
				exactMatch = true
			}
			if len(out) < 7 {
				out = append(out, noteTagSuggestion{
					Name:  name,
					Color: ti.Color,
					Count: ti.Count,
				})
			}
		}
	}
	if q != "" && !exactMatch {
		tokens := parseTagInputTokens(draft)
		cleanNew := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(draft), "#"))
		if len(tokens) > 1 {
			cleanNew = strings.Join(tokens, " ")
		} else if len(tokens) == 1 {
			cleanNew = tokens[0]
		}
		if cleanNew != "" {
			if _, has := existingSet[strings.ToLower(cleanNew)]; !has {
				out = append(out, noteTagSuggestion{
					Name:   cleanNew,
					Create: true,
				})
			}
		}
	}
	return out
}

func (a *App) isNoteTagEditorOpenFor(noteID string) bool {
	st := a.noteTagsUI()
	noteTagsStateMu.Lock()
	open := st.editingNoteID != "" && st.editingNoteID == noteID
	noteTagsStateMu.Unlock()
	return open
}

// renderNoteTagsInlineItems renders the calm inline #tag chips and "+ Tag" / "Add tag" control
// directly inside the unified 24pt note header row alongside "Add comment" (zero extra row height).
func (a *App) renderNoteTagsInlineItems(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	noteID string,
	tags []string,
	headerHovered bool,
) {
	st := a.noteTagsUI()
	noteTagsStateMu.Lock()
	editing := st.editingNoteID == noteID
	draft := st.draft
	needFocus := st.needFocus
	if editing && needFocus {
		st.needFocus = false
	}
	selIdx := st.selectedIdx
	navigated := st.navigated
	noteTagsStateMu.Unlock()

	if len(tags) == 0 && !editing {
		tagBtn := ui.ButtonBase(c.Key("page-add-tag-"+noteID)).
			Label("Add tag").
			Tooltip("Add tag").
			Height(24).
			Padding(0, 7).
			Radius(design.G.MenuRowR).
			Row().
			Gap(5).
			AlignItems(ui.Center).
			FocusRing(false).
			Cursor(ui.CursorPointer).
			Transition(design.WithMotion(c, design.TransitionColors())).
			OnClick(func() {
				a.startNoteTagEditing(noteID)
			})
		tagHovered := tagBtn.Hovered()
		tagFg := design.ColorMutedForeground()
		// Keep a calm whisper-quiet resting affordance (instead of an invisible opacity==0 click trap)
		// matching the "+ Tag" pill on tagged notes; full opacity on hover.
		targetOp := float32(0.45)
		if tagHovered {
			tagBtn.Background(design.ColorWashHover())
			tagFg = design.ColorForeground()
			targetOp = 1
		} else if headerHovered {
			targetOp = 1
		}
		design.AnimateOpacity(c, tagBtn, targetOp)
		tagBtn.Children(func() {
			design.Icon(c, "hash", 12, tagFg)
			ui.Text(c, "Add tag").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(12).
				FontWeight(500).
				TextColor(tagFg)
		})
		return
	}

	isGlass := theme.IsGlassSurface()

	for idx, tg := range tags {
		tagName := tg
		chipBg, chipFg, chipDot := a.resolveTagColors(snap, tagName)
		chipBorder := ui.Transparent
		if isGlass {
			chipBorder = design.Alpha(chipDot, 0.22)
		}
		pill := ui.Row(c).Key(fmt.Sprintf("note-tag-%s-%d", noteID, idx)).
			Height(22).
			Padding(0, 4, 0, 8).
			Radius(design.RadiusPill).
			Background(chipBg).
			Border(0.5, chipBorder).
			AlignItems(ui.Center).
			Gap(3).
			Shrink(0).
			Transition(design.WithMotion(c, design.TransitionColors()))
		if pill.Hovered() {
			pill.Background(tagHoverFill(chipDot))
		}
		pill.Children(func() {
			linkBtn := ui.ButtonBase(c.Key(fmt.Sprintf("note-tag-%s-%d:open", noteID, idx))).
				Label("#" + tagName).
				Tooltip("Filter by #" + tagName).
				Height(20).
				Row().
				AlignItems(ui.Center).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(func() {
					a.closeNoteTagEditor()
					a.OpenTag(tagName)
				})
			linkBtn.Children(func() {
				ui.Text(c, "#"+tagName).
					SingleLine().
					MaxWidth(160).
					Font(theme.UIFamily()).
					FontSize(11.5).
					FontWeight(500).
					TextColor(chipFg)
			})

			// Reserved 15x15 remove slot keeps 0pt hover jitter.
			rmBtn := ui.ButtonBase(c.Key(fmt.Sprintf("note-tag-%s-%d:rm", noteID, idx))).
				Label("Remove #"+tagName).
				Tooltip("Remove #"+tagName).
				Size(15, 15).
				Radius(design.RadiusPill).
				Center().
				FocusRing(false).
				Cursor(ui.CursorPointer).
				Shrink(0).
				OnClick(func() {
					a.removeNoteTagWithUndo(noteID, tagName)
				})
			rmIconCol := design.Alpha(chipFg, 0.55)
			if rmBtn.Hovered() {
				rmBtn.Background(design.Alpha(chipDot, 0.22))
				rmIconCol = chipFg
			} else if pill.Hovered() {
				rmIconCol = design.Alpha(chipFg, 0.85)
			}
			rmBtn.Children(func() {
				design.Icon(c, "x", 10, rmIconCol)
			})
		})
	}

	if editing {
		suggestions := buildNoteTagSuggestions(snap.Tags, tags, draft)
		if selIdx >= len(suggestions) {
			selIdx = max(0, len(suggestions)-1)
		}
		if selIdx < 0 {
			selIdx = 0
		}

		editorPill := ui.Row(c).Key("note-tag-editor-"+noteID).
			Height(22).
			Padding(0, 8, 0, 7).
			Radius(design.RadiusPill).
			AlignItems(ui.Center).
			Gap(3).
			Shrink(0).
			Cursor(ui.CursorText)
		design.ApplyFieldSurface(editorPill, editorPill.Hovered(), true, false)

		var tagInpEl ui.Element
		editorPill.Children(func() {
			design.Icon(c, "hash", 11, design.ColorMutedForeground())
			curDraft := draft
			tagInp := ui.TextInputBase(c.Key("note-tag-input-"+noteID), &curDraft).
				Label("Tag name").
				Width(148).
				FillHeight().
				Font(theme.UIFamily()).
				FontSize(11.5).
				TextColor(design.ColorForeground()).
				Placeholder("Add tag (space or ↵)…").
				PlaceholderColor(design.ColorFieldPlaceholder()).
				CaretColor(theme.Caret()).
				SelectionColor(theme.Selection()).
				FocusRing(false).
				OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyBackspace && k.Mods == 0 && k.Text() == "" && len(tags) > 0 {
						a.removeNoteTagWithUndo(noteID, tags[len(tags)-1])
						return true
					}
					return false
				})
			tagInpEl = tagInp

			if curDraft != draft {
				draft = curDraft
				noteTagsStateMu.Lock()
				st.draft = curDraft
				st.selectedIdx = 0
				st.navigated = false
				noteTagsStateMu.Unlock()
			}

			justFocused := false
			if needFocus {
				tagInp.Focus()
				justFocused = true
			}

			if strings.Contains(draft, ",") || strings.Contains(draft, "，") {
				tokens := parseTagInputTokens(draft)
				noteTagsStateMu.Lock()
				st.draft = ""
				st.selectedIdx = 0
				st.navigated = false
				noteTagsStateMu.Unlock()
				if len(tokens) > 0 {
					a.addNoteTags(noteID, tokens...)
				}
			} else if tagInp.Shortcut(0, ui.KeyEscape) {
				a.closeNoteTagEditor()
			} else if tagInp.Shortcut(0, ui.KeyDown) && len(suggestions) > 0 {
				next := (selIdx + 1) % len(suggestions)
				noteTagsStateMu.Lock()
				st.selectedIdx = next
				st.navigated = true
				noteTagsStateMu.Unlock()
				a.st.Invalidate()
			} else if tagInp.Shortcut(0, ui.KeyUp) && len(suggestions) > 0 {
				prev := (selIdx - 1 + len(suggestions)) % len(suggestions)
				noteTagsStateMu.Lock()
				st.selectedIdx = prev
				st.navigated = true
				noteTagsStateMu.Unlock()
				a.st.Invalidate()
			} else if draft == "" && len(tags) > 0 && tagInp.Shortcut(0, ui.KeyBackspace) {
				a.removeNoteTagWithUndo(noteID, tags[len(tags)-1])
			} else if tagInp.Submitted() {
				if len(suggestions) > 0 && selIdx >= 0 && selIdx < len(suggestions) && (strings.TrimSpace(draft) != "" || navigated) {
					chosen := suggestions[selIdx].Name
					noteTagsStateMu.Lock()
					st.draft = ""
					st.selectedIdx = 0
					st.navigated = false
					noteTagsStateMu.Unlock()
					a.addNoteTags(noteID, chosen)
				} else if strings.TrimSpace(draft) != "" {
					toAdd := draft
					noteTagsStateMu.Lock()
					st.draft = ""
					st.selectedIdx = 0
					st.navigated = false
					noteTagsStateMu.Unlock()
					a.addNoteTags(noteID, toAdd)
				} else {
					a.closeNoteTagEditor()
				}
			} else if !justFocused && tagInp.FocusLeft() {
				noteTagsStateMu.Lock()
				st.blurRequested = true
				noteTagsStateMu.Unlock()
			}
		})
		design.AttachFieldFocus(editorPill, tagInpEl)

		pressedOut := editorPill.PressedOutside()
		noteTagsStateMu.Lock()
		st.editorRect = editorPill.Bounds()
		if pressedOut {
			st.editorPressedOut = true
		}
		noteTagsStateMu.Unlock()
	} else {
		addBtn := ui.ButtonBase(c.Key("note-tag-add-"+noteID)).
			Label("Add tag").
			Tooltip("Add tag").
			Height(22).
			Padding(0, 8, 0, 6).
			Radius(design.RadiusPill).
			Row().
			AlignItems(ui.Center).
			Gap(3).
			FocusRing(false).
			Cursor(ui.CursorPointer).
			Shrink(0).
			OnClick(func() {
				a.startNoteTagEditing(noteID)
			})
		fg := design.Alpha(design.ColorMutedForeground(), 0.55)
		if addBtn.Hovered() {
			addBtn.Background(design.ColorWashHover())
			fg = design.ColorForeground()
		} else if headerHovered {
			fg = design.ColorMutedForeground()
		}
		addBtn.Children(func() {
			design.Icon(c, "plus", 11, fg)
			ui.Text(c, "Tag").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(11.5).
				FontWeight(500).
				TextColor(fg)
		})
	}
}

// renderNoteTagSuggestOverlay renders the floating autocomplete popover below the active
// inline Note tag input so users can pick existing workspace tags or create a new tag in one click.
func (a *App) renderNoteTagSuggestOverlay(c *ui.Context, snap state.WorkspaceSnapshot) {
	st := a.noteTagsUI()
	noteTagsStateMu.Lock()
	editingNoteID := st.editingNoteID
	draft := st.draft
	selIdx := st.selectedIdx
	navigated := st.navigated
	anchor := st.editorRect
	blurReq := st.blurRequested
	editorPressedOut := st.editorPressedOut
	st.blurRequested = false
	st.editorPressedOut = false
	noteTagsStateMu.Unlock()

	if editingNoteID == "" {
		return
	}
	var existingTags []string
	curID, note := a.currentActiveNote()
	_, isHiddenNote := a.isHiddenOpenNote()
	isPeekNote := a.colState() != nil && a.colState().peekNoteID == editingNoteID
	if (a.route == RouteNote || isHiddenNote) && curID == editingNoteID && note != nil {
		existingTags = note.Tags
	} else if isPeekNote {
		if sum, ok := a.st.FindNoteAny(editingNoteID); ok {
			existingTags = sum.Tags
		}
	} else {
		return
	}
	suggestions := buildNoteTagSuggestions(snap.Tags, existingTags, draft)
	if len(suggestions) == 0 || anchor.W <= 0 || anchor.H <= 0 {
		if blurReq || editorPressedOut {
			if strings.TrimSpace(draft) != "" {
				a.addNoteTags(editingNoteID, draft)
			}
			a.closeNoteTagEditor()
		}
		return
	}
	if selIdx < 0 || selIdx >= len(suggestions) {
		selIdx = 0
	}

	winW, winH := c.Size()
	popW := float32(216)
	estH := float32(len(suggestions)*28 + 12)
	left := anchor.X
	if left+popW > winW-12 {
		left = max(12, winW-popW-12)
	}
	if left < 12 {
		left = 12
	}
	top := anchor.Y + anchor.H + 4
	if top+estH > winH-16 {
		top = max(HeaderH+8, anchor.Y-estH-4)
	}

	ui.Overlay(c, func() {
		pop := ui.Column(c).Key("note-tag-suggest-pop").
			Absolute().
			Left(left).
			Top(top).
			Width(popW).
			Padding(5).
			Gap(2).
			Radius(design.SurfaceRadiusPopover()).
			Background(design.ColorPopover()).
			Border(0.5, design.ColorBorder()).
			Transition(design.WithMotion(c, design.TransitionPopover()))
		design.ApplyShadows(pop, design.ShadowPopover())

		clickedRow := false
		pop.Children(func() {
			for i, sug := range suggestions {
				item := sug
				idx := i
				active := idx == selIdx && (strings.TrimSpace(draft) != "" || navigated)
				a11yLabel := "Add #" + item.Name
				createDisplay := "Create #" + item.Name
				if item.Create {
					if parts := parseTagInputTokens(item.Name); len(parts) > 1 {
						formatted := make([]string, len(parts))
						for pi, p := range parts {
							formatted[pi] = "#" + p
						}
						createDisplay = "Create " + strings.Join(formatted, ", ")
					}
					a11yLabel = createDisplay
				}
				row := ui.ButtonBase(c.Key(fmt.Sprintf("note-tag-sug-%d-%s", idx, item.Name))).
					Label(a11yLabel).
					FillWidth().
					Height(28).
					Padding(0, 8).
					Radius(design.G.MenuRowR).
					Row().
					AlignItems(ui.Center).
					Justify(ui.SpaceBetween).
					Gap(8).
					KeepFocus().
					FocusRing(false).
					Cursor(ui.CursorPointer).
					Transition(design.WithMotion(c, design.TransitionColors())).
					OnClick(func() {
						clickedRow = true
						noteTagsStateMu.Lock()
						st.draft = ""
						st.selectedIdx = 0
						st.navigated = false
						st.needFocus = true
						st.blurRequested = false
						st.editorPressedOut = false
						noteTagsStateMu.Unlock()
						a.addNoteTags(editingNoteID, item.Name)
					})
				if row.Hovered() {
					row.Background(design.ColorWashHover())
					if idx != selIdx || !navigated {
						noteTagsStateMu.Lock()
						st.selectedIdx = idx
						st.navigated = true
						noteTagsStateMu.Unlock()
					}
				} else if active {
					row.Background(design.ColorSurfaceSubtle())
				}
				row.Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
						icon := "hash"
						_, _, iconCol := design.TagColors(item.Name, item.Color)
						label := item.Name
						if item.Create {
							icon = "plus"
							iconCol = design.ColorBrandAccent()
							label = createDisplay
						}
						design.Icon(c, icon, 12, iconCol)
						ui.Text(c, label).
							SingleLine().
							Shrink(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(12.5).
							FontWeight(500).
							TextColor(design.ColorForeground())
					})
					if !item.Create && item.Count > 0 {
						ui.Text(c, fmt.Sprintf("%d", item.Count)).
							SingleLine().
							Shrink(0).
							Font(theme.UIFamily()).
							FontSize(11).
							TextColor(design.ColorMutedForeground())
					}
				})
			}
		})

		if !clickedRow && ((editorPressedOut && pop.PressedOutside()) || (blurReq && !pop.Hovered())) {
			if strings.TrimSpace(draft) != "" {
				a.addNoteTags(editingNoteID, draft)
			}
			a.closeNoteTagEditor()
		}
	})
}

// renderCompactTagPills renders up to maxVisible subtle, clickable #tag pills (plus a "+N"
// overflow count when more exist) for Home document cards and list rows.
func (a *App) renderCompactTagPills(
	c *ui.Context,
	keyPrefix string,
	tags []string,
	maxVisible int,
	onTagClick func(tag string),
) {
	if len(tags) == 0 || maxVisible <= 0 {
		return
	}
	shown := tags
	extra := 0
	if len(shown) > maxVisible {
		extra = len(shown) - maxVisible
		shown = shown[:maxVisible]
	}

	var snap state.WorkspaceSnapshot
	if a.hasFrameSnap {
		snap = a.frameSnap
	} else if a.st != nil {
		snap = a.st.Snapshot()
	}

	ui.Row(c).Key(keyPrefix + "-tags").
		Gap(4).
		AlignItems(ui.Center).
		Shrink(1).
		MinWidth(0).
		Children(func() {
			for idx, raw := range shown {
				tagName := raw
				tagBg, tagFg, tagDot := a.resolveTagColors(snap, tagName)
				btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-tag-%d", keyPrefix, idx))).
					Label("#"+tagName).
					Tooltip("Filter by #"+tagName).
					Height(17).
					Padding(0, 6).
					Radius(design.RadiusPill).
					Row().
					AlignItems(ui.Center).
					Background(tagBg).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					Shrink(1).
					MinWidth(0).
					OnClick(func() {
						if onTagClick != nil {
							onTagClick(tagName)
						} else {
							a.OpenTag(tagName)
						}
					})
				if btn.Hovered() {
					btn.Background(tagHoverFill(tagDot))
				}
				btn.Children(func() {
					ui.Text(c, "#"+truncateRunes(tagName, 14)).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(10).
						FontWeight(500).
						TextColor(tagFg)
				})
			}
			if extra > 0 {
				hiddenTags := make([]string, 0, extra)
				for _, ht := range tags[maxVisible:] {
					hiddenTags = append(hiddenTags, "#"+ht)
				}
				ui.Text(c, fmt.Sprintf("+%d", extra)).
					SingleLine().
					Shrink(0).
					Tooltip(strings.Join(hiddenTags, ", ")).
					Font(theme.UIFamily()).
					FontSize(10).
					FontWeight(500).
					TextColor(design.ColorPlaceholder())
			}
		})
}

func cleanupNoteTagsState(a *App) {
	noteTagsStateMu.Lock()
	delete(noteTagsStateMap, a)
	noteTagsStateMu.Unlock()
}
