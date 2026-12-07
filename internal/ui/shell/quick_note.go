package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/editor"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

type qnDestKind uint8

const (
	qnDestHome qnDestKind = iota
	qnDestFolder
	qnDestCollection
)

const (
	qnHeaderH              float32 = 44
	qnFooterH              float32 = 44
	quickNoteDraftFilename         = "quick_note_draft.json"
)

type quickNoteDraftFile struct {
	Title              string          `json:"title,omitempty"`
	ContentJSON        json.RawMessage `json:"content_json,omitempty"`
	Tags               []string        `json:"tags,omitempty"`
	DestKind           qnDestKind      `json:"dest_kind,omitempty"`
	DestID             string          `json:"dest_id,omitempty"`
	Pinned             bool            `json:"pinned,omitempty"`
	PinToDesktopOnSave bool            `json:"pin_to_desktop_on_save,omitempty"`
}

func (a *App) quickNoteDraftPath() string {
	if a.st == nil {
		return ""
	}
	dir := strings.TrimSpace(a.st.DataDir())
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, quickNoteDraftFilename)
}

// FlushQuickNoteDraft persists any unsaved Quick Note scratchpad draft to disk.
func (a *App) FlushQuickNoteDraft() {
	a.persistQuickNoteDraft()
}

func (a *App) persistQuickNoteDraft() {
	path := a.quickNoteDraftPath()
	if path == "" {
		return
	}
	var contentJSON json.RawMessage
	if a.qnEditor != nil {
		a.qnEditor.Flush()
		contentJSON = a.qnEditor.GetDocumentJSON()
	}
	plainText := ""
	if len(bytes.TrimSpace(contentJSON)) > 0 {
		plainText, _, _, _ = tiptap.ExtractProjection(contentJSON)
	}
	title := strings.TrimSpace(a.qnTitle)
	hasBody := strings.TrimSpace(plainText) != "" || hasQuickNoteRichContent(contentJSON)
	if title == "" && !hasBody && len(a.qnTags) == 0 && !a.qnPinned && !a.qnPinToDesktopOnSave {
		_ = os.Remove(path)
		return
	}
	payload := quickNoteDraftFile{
		Title:              a.qnTitle,
		ContentJSON:        contentJSON,
		Tags:               append([]string(nil), a.qnTags...),
		DestKind:           a.qnDestKind,
		DestID:             a.qnDestID,
		Pinned:             a.qnPinned,
		PinToDesktopOnSave: a.qnPinToDesktopOnSave,
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

func (a *App) clearQuickNoteDraft() {
	path := a.quickNoteDraftPath()
	if path == "" {
		return
	}
	_ = os.Remove(path)
}

func (a *App) loadQuickNoteDraft() {
	path := a.quickNoteDraftPath()
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return
	}
	var payload quickNoteDraftFile
	if err := json.Unmarshal(raw, &payload); err != nil {
		return
	}
	a.qnTitle = payload.Title
	a.qnTags = append([]string(nil), payload.Tags...)
	a.qnDestKind = payload.DestKind
	a.qnDestID = payload.DestID
	a.qnPinned = payload.Pinned
	a.qnPinToDesktopOnSave = payload.PinToDesktopOnSave
	if len(bytes.TrimSpace(payload.ContentJSON)) > 0 {
		ed := a.ensureQuickNoteEditor()
		ed.SetDocument(a.quickNoteDraftID(), payload.ContentJSON)
		plain, _, _, _ := tiptap.ExtractProjection(payload.ContentJSON)
		a.qnPlainText = plain
	}
}

func (a *App) quickNoteDraftID() string {
	return fmt.Sprintf("quick-note-%d", a.qnDraftSeq)
}

func (a *App) ensureQuickNoteEditor() contracts.BlockEditorHandle {
	if a.qnEditor == nil {
		qnDeps := a.buildEditorDeps()
		qnDeps.RenderHTMLBlock = nil
		a.qnEditor = editor.New(qnDeps)
		a.wireNoteEditorDirectActions(a.qnEditor)
		a.qnEditor.SetDocument(a.quickNoteDraftID(), tiptap.EmptyDocBytes())
		a.qnFocusBody = true
	}
	return a.qnEditor
}

func qnHeaderLeftInset(c *ui.Context) float32 {
	bar := c.TitleBar()
	if bar.Left > 0 {
		return bar.Left + 10
	}
	if theme.TrafficLightsW > 20 {
		// Calibrated for Quick Note's compact macOS TrafficLightPosition{X: 16, Y: 18}.
		return 78
	}
	return 16
}

type qnDestInfo struct {
	kind    qnDestKind
	id      string
	label   string
	icon    string
	tooltip string
}

func (a *App) resolveQuickNoteDestination(snap state.WorkspaceSnapshot) qnDestInfo {
	switch a.qnDestKind {
	case qnDestFolder:
		if id := strings.TrimSpace(a.qnDestID); id != "" {
			for _, f := range snap.Folders {
				if f.ID == id && f.DeletedAt == nil {
					tip := f.Name
					if strings.TrimSpace(f.Path) != "" {
						tip = f.Path
					}
					return qnDestInfo{
						kind:    qnDestFolder,
						id:      f.ID,
						label:   truncateRunes(f.Name, 22),
						icon:    "folder",
						tooltip: "Save to folder: " + tip,
					}
				}
			}
		}
	case qnDestCollection:
		if id := strings.TrimSpace(a.qnDestID); id != "" {
			for _, db := range snap.Databases {
				if db.ID == id && isVisibleCollection(db) {
					name := strings.TrimSpace(db.Name)
					if name == "" {
						name = "Collection"
					}
					return qnDestInfo{
						kind:    qnDestCollection,
						id:      db.ID,
						label:   truncateRunes(name, 22),
						icon:    "layers",
						tooltip: "Save to collection: " + name,
					}
				}
			}
		}
	}
	return qnDestInfo{
		kind:    qnDestHome,
		id:      "",
		label:   "Home",
		icon:    "home",
		tooltip: "Save to Home (workspace root)",
	}
}

type qnFolderOption struct {
	id    string
	label string
	depth int
}

func collectQuickNoteFolderOptions(snap state.WorkspaceSnapshot) []qnFolderOption {
	tree := buildWorkspaceTree(snap.Folders, nil, nil)
	var out []qnFolderOption
	var walk func(nodes []*folderTreeNode, depth int, prefix string)
	walk = func(nodes []*folderTreeNode, depth int, prefix string) {
		for _, n := range nodes {
			if n == nil {
				continue
			}
			label := n.Info.Name
			if prefix != "" {
				label = prefix + " / " + n.Info.Name
			}
			out = append(out, qnFolderOption{
				id:    n.Info.ID,
				label: truncateRunes(label, 30),
				depth: depth,
			})
			walk(n.Children, depth+1, label)
		}
	}
	walk(tree.RootFolders, 0, "")
	return out
}

func collectQuickNoteCollections(snap state.WorkspaceSnapshot) []model.Database {
	var out []model.Database
	for _, db := range snap.Databases {
		if !isVisibleCollection(db) {
			continue
		}
		out = append(out, db)
	}
	return out
}

// QuickNoteView renders the redesigned frameless Apple Glass / Crafted Minimal floating
// Quick Note capture scratchpad with a borderless 22pt title, native rich BlockEditor body,
// destination picker (Home / Folder / Collection), inline tag chips, and frosted footer.
func (a *App) QuickNoteView(c *ui.Context) {
	a.st.ApplyTheme(c)
	design.ApplyThemeScrollbar(c)
	theme.SetNativeHeaderSupported(c.Vibrancy())

	prefs := a.st.Prefs()
	snap := a.st.Snapshot()
	isGlass := theme.IsGlassSurface()
	dark := theme.Dark()
	ed := a.ensureQuickNoteEditor()

	submittedThisFrame := false
	escapedThisFrame := false
	triggerSave := func(closeAfter bool) {
		if submittedThisFrame || a.qnDestMenuOpen {
			return
		}
		submittedThisFrame = true
		a.saveQuickNote(closeAfter)
	}
	triggerEscape := func() {
		if escapedThisFrame {
			return
		}
		escapedThisFrame = true
		a.handleQuickNoteEscape()
	}

	// Root surface background (supports translucent macOS vibrancy in Apple Glass
	// and pure warm editorial paper in Crafted Minimal).
	if isGlass {
		if c.Vibrancy() && !theme.OpaqueWindow() {
			c.Root().Background(ui.Transparent)
		} else {
			c.Root().Background(design.Pick(0xfbfcfe, 0x161a24))
		}
	} else {
		c.Root().Background(design.ColorBackground())
	}

	root := ui.Column(c).Key("qn-root").Fill()
	if isGlass {
		useVibrant := c.Vibrancy() && !theme.OpaqueWindow()
		alphaMul := float32(1.0)
		if useVibrant {
			alphaMul = 0.86
		}
		root.Draw(func(p *ui.Painter, r ui.Rect) {
			if dark {
				p.Fill(r, design.Alpha(theme.Hex(0x161a24), alphaMul), 0)
				p.FillGradient(r, ui.LinearGradient{
					Angle: 180,
					Stops: []ui.GradientStop{
						{Color: theme.RGBF(58, 96, 174, 0.13*alphaMul), At: 0.0},
						{Color: theme.RGBF(58, 96, 174, 0.03*alphaMul), At: 0.34},
						{Color: ui.Transparent, At: 0.65},
					},
				}, 0)
				p.FillGradient(r, ui.LinearGradient{
					Angle: 225,
					Stops: []ui.GradientStop{
						{Color: theme.RGBF(108, 78, 162, 0.09*alphaMul), At: 0.0},
						{Color: ui.Transparent, At: 0.55},
					},
				}, 0)
			} else {
				p.Fill(r, design.Alpha(theme.Hex(0xfbfcfe), alphaMul), 0)
				p.FillGradient(r, ui.LinearGradient{
					Angle: 180,
					Stops: []ui.GradientStop{
						{Color: theme.RGBF(214, 230, 250, 0.24*alphaMul), At: 0.0},
						{Color: theme.RGBF(214, 230, 250, 0.05*alphaMul), At: 0.34},
						{Color: ui.Transparent, At: 0.65},
					},
				}, 0)
				p.FillGradient(r, ui.LinearGradient{
					Angle: 225,
					Stops: []ui.GradientStop{
						{Color: theme.RGBF(230, 222, 246, 0.14*alphaMul), At: 0.0},
						{Color: ui.Transparent, At: 0.55},
					},
				}, 0)
			}
		})
	} else {
		root.Background(design.ColorBackground())
	}

	dest := a.resolveQuickNoteDestination(snap)

	root.Children(func() {
		// 1. Minimal Draggable Header (44pt, hairline-free calm chrome)
		a.renderQuickNoteHeader(c, isGlass, dest)

		// 2. Frameless Writing Surface (22pt Bold Title + Compact Rich BlockEditor in unified scroll)
		a.renderQuickNoteEditorCanvas(c, snap, prefs, ed, triggerSave, triggerEscape)

		// 3. Calm Inline Tag Bar (compact #tag pills + borderless inline + Tag trigger/input)
		a.renderQuickNoteTagsBar(c, isGlass, triggerSave, triggerEscape)

		// 4. Understated Frosted Footer (44pt, 0.5pt top rim)
		a.renderQuickNoteFooter(c, isGlass, dark, triggerSave)
	})

	// 5. Floating Destination Selector Popover & Inline Tag Suggestions (pure-value Rect anchored)
	if a.qnDestMenuOpen {
		a.renderQuickNoteDestPopover(c, snap, dest)
	}
	if a.qnTagEditing {
		a.renderQuickNoteTagSuggestPopover(c, snap)
	}

	// 6. Root fallback keyboard shortcuts (only fires when no focused child consumed the key)
	saveEnter := c.Shortcut(ui.Cmd, ui.KeyEnter)
	saveCmdS := c.Shortcut(ui.Cmd, ui.KeyS)
	if !submittedThisFrame && (saveEnter || saveCmdS) {
		triggerSave(true)
	}
	if !escapedThisFrame && c.Shortcut(0, ui.KeyEscape) {
		triggerEscape()
	}

	a.toaster.Render(c)
}

func (a *App) renderQuickNoteHeader(c *ui.Context, isGlass bool, dest qnDestInfo) {
	a.mu.Lock()
	hasDesktopPin := a.onPinNoteToDesktop != nil
	a.mu.Unlock()

	header := ui.Row(c).Key("qn-header").
		FillWidth().
		Height(qnHeaderH).
		Padding(0, 12, 0, qnHeaderLeftInset(c)).
		Gap(8).
		AlignItems(ui.Center).
		Shrink(0)

	header.Children(func() {
		// Left: Destination Selector Pill (Home / Folder / Collection)
		pillR := design.SurfaceRadiusControl()
		pillBg := design.ColorSurfaceSubtle()
		pillBorder := ui.Transparent
		if isGlass {
			pillR = design.RadiusPill
			pillBg = design.ColorSurfaceGlassPill()
			pillBorder = design.ColorCardBorder()
		}

		destBtn := ui.ButtonBase(c.Key("qn-dest-btn")).
			Label("Destination: "+dest.label).
			Tooltip(dest.tooltip).
			Height(26).
			MaxWidth(220).
			Padding(0, 8, 0, 9).
			Radius(pillR).
			Row().
			Gap(5).
			AlignItems(ui.Center).
			FocusRing(false).
			Cursor(ui.CursorPointer).
			Shrink(0).
			Transition(design.WithMotion(c, design.TransitionColors())).
			OnClick(func() {
				a.qnDestMenuOpen = !a.qnDestMenuOpen
				if a.qnDestMenuOpen {
					a.qnTagEditing = false
					a.qnDestQuery = ""
					a.qnDestSelectedIdx = 0
					a.qnDestScrollToSel = false
					a.qnDestFocus = true
				} else {
					a.qnDestQuery = ""
				}
			})

		destHovered := destBtn.Hovered()
		if a.qnDestMenuOpen {
			if isGlass {
				destBtn.Background(design.ColorCard()).Border(0.5, design.ColorRing())
			} else {
				destBtn.Background(design.ColorAccent()).Border(0.5, design.ColorBorder())
			}
		} else if destHovered {
			if isGlass {
				destBtn.Background(design.ColorCard()).Border(0.5, design.ColorCardBorder())
			} else {
				destBtn.Background(design.ColorAccent()).Border(0.5, pillBorder)
			}
		} else {
			destBtn.Background(pillBg).Border(0.5, pillBorder)
		}
		if isGlass {
			design.ApplyShadows(destBtn, design.ShadowGlassPill())
		}

		iconCol := design.ColorMutedForeground()
		if dest.kind != qnDestHome {
			iconCol = design.ColorBrandAccent()
		}
		destBtn.Children(func() {
			design.Icon(c, dest.icon, 12.5, iconCol)
			ui.Text(c, dest.label).
				SingleLine().
				Shrink(1).
				MinWidth(0).
				Font(theme.UIFamily()).
				FontSize(12).
				FontWeight(500).
				TextColor(design.ColorForeground())
			design.Icon(c, "chevron-down", 11, design.ColorMutedForeground())
		})
		a.qnDestMenuRect = destBtn.Bounds()

		// Middle: Frameless draggable window handle
		ui.Box(c).Key("qn-header-drag").Grow(1).FillHeight().DragWindow()

		// Right: Compact Pin to Desktop affordance (native macOS traffic lights handle window close)
		iconR := design.SurfaceRadiusControl()
		if isGlass {
			iconR = design.RadiusPill
		}

		ui.Row(c).Key("qn-header-actions").Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
			pinActive := a.qnPinned || a.qnPinToDesktopOnSave
			pinTooltip := "Pin note"
			if hasDesktopPin {
				if a.qnPinToDesktopOnSave {
					pinTooltip = "Will pin to desktop on save"
				} else {
					pinTooltip = "Save & pin to desktop"
				}
			} else if a.qnPinned {
				pinTooltip = "Pinned in Mote"
			}

			pinBtn := ui.ButtonBase(c.Key("qn-pin-btn")).
				Label("Pin to desktop").
				Tooltip(pinTooltip).
				Size(26, 26).
				Radius(iconR).
				Center().
				FocusRing(false).
				Cursor(ui.CursorPointer).
				Shrink(0).
				Transition(design.WithMotion(c, design.TransitionColors())).
				OnClick(func() { a.handleQuickNotePinClick() })

			pinHovered := pinBtn.Hovered()
			pinIconCol := design.ColorMutedForeground()
			if pinActive {
				pinBtn.Background(design.ColorBrandAccentSoft())
				pinIconCol = design.ColorBrandAccent()
			} else if pinHovered {
				pinBtn.Background(design.ColorWashHover())
				pinIconCol = design.ColorForeground()
			}
			pinBtn.Children(func() {
				design.Icon(c, "pin", 13.5, pinIconCol)
			})
		})
	})
}

func (a *App) renderQuickNoteEditorCanvas(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	ed contracts.BlockEditorHandle,
	triggerSave func(closeAfter bool),
	triggerEscape func(),
) {
	// Wire Backspace at offset 0 of block 0 smoothly up to the borderless Title input.
	if setter, ok := ed.(backspaceToTitleSetter); ok {
		setter.SetOnBackspaceToTitle(func() {
			a.qnFocusTitle = true
			a.st.Invalidate()
		})
	}

	tplSummaries := make([]contracts.TemplateSummary, 0, len(snap.Templates))
	for _, tpl := range snap.Templates {
		if tpl.DeletedAt != nil {
			continue
		}
		tplSummaries = append(tplSummaries, contracts.TemplateSummary{
			ID:          tpl.ID,
			Name:        tpl.Name,
			Icon:        tpl.Icon,
			Description: tpl.Description,
			Scope:       tpl.Scope,
		})
	}

	renderTitleHeader := func(c *ui.Context) {
		ui.Column(c).Key("qn-title-wrap").
			FillWidth().
			Padding(8, 0, 6, 0).
			Shrink(0).
			Children(func() {
				titleInp := ui.TextInputBase(c.Key(fmt.Sprintf("qn-title-%d", a.qnDraftSeq)), &a.qnTitle).
					Label("Note title").
					FillWidth().
					Font(theme.UIFamily()).
					FontSize(22).
					FixedLineHeight(28).
					FontWeight(700).
					TextColor(design.ColorForeground()).
					Placeholder("Untitled").
					PlaceholderColor(theme.BlockPlaceholder()).
					CaretColor(theme.Caret()).
					SelectionColor(theme.Selection()).
					FocusRing(false)

				if a.qnFocusTitle {
					titleInp.Focus()
					a.qnFocusTitle = false
				}
				saveEnter := titleInp.Shortcut(ui.Cmd, ui.KeyEnter)
				saveCmdS := titleInp.Shortcut(ui.Cmd, ui.KeyS)
				if saveEnter || saveCmdS {
					triggerSave(true)
					return
				}
				if titleInp.Shortcut(0, ui.KeyEscape) {
					triggerEscape()
					return
				}
				if titleInp.Submitted() || titleInp.Shortcut(0, ui.KeyDown) {
					focusEditorStart(ed)
				}
			})
	}

	// Auto-focus body editor immediately on open or after Save & New.
	if a.qnFocusBody && !a.qnFocusTitle && !a.qnTagEditing && !a.qnDestMenuOpen {
		focusEditorStart(ed)
		a.qnFocusBody = false
	}

	ui.Box(c).Key("qn-canvas").
		FillWidth().
		Grow(1).
		Shrink(1).
		MinHeight(0).
		Padding(0, 12).
		Children(func() {
			ed.Render(c, contracts.BlockEditorProps{
				NoteID:      a.quickNoteDraftID(),
				InitialJSON: tiptap.EmptyDocBytes(),
				Compact:     true,
				ReadOnly:    false,
				ShowTOC:     false,
				Placeholder: "Start writing, or press '/' for commands…",
				Typography:  prefs.Typography,
				Templates:   tplSummaries,
				Renderer:    a.renderer,
				Header:      renderTitleHeader,
				OnUpAtDocStart: func() {
					a.qnFocusTitle = true
					a.st.Invalidate()
				},
				OnChange: func(ch contracts.EditorChange) {
					a.qnPlainText = ch.PlainText
				},
				OnSubmitShortcut: func() {
					triggerSave(true)
				},
				OnEscape: func() {
					triggerEscape()
				},
			})
		})
}

func (a *App) renderQuickNoteTagsBar(
	c *ui.Context,
	isGlass bool,
	triggerSave func(closeAfter bool),
	triggerEscape func(),
) {
	ui.Row(c).Key("qn-tags-bar").
		FillWidth().
		Padding(4, 22, 10, 22).
		Gap(6).
		Wrap().
		AlignItems(ui.Center).
		Shrink(0).
		Children(func() {
			var qnSnap state.WorkspaceSnapshot
			if a.st != nil {
				qnSnap = a.st.Snapshot()
			}
			for idx, tg := range a.qnTags {
				tagName := tg
				chipBg, chipFg, chipDot := a.resolveTagColors(qnSnap, tagName)
				chipBorder := ui.Transparent
				if isGlass {
					chipBorder = design.Alpha(chipDot, 0.22)
				}

				ui.Row(c).Key(fmt.Sprintf("qn-tag-%d", idx)).
					Height(22).
					Padding(0, 4, 0, 8).
					Radius(design.RadiusPill).
					Background(chipBg).
					Border(0.5, chipBorder).
					AlignItems(ui.Center).
					Gap(3).
					Shrink(0).
					Children(func() {
						ui.Text(c, "#"+tagName).
							SingleLine().
							MaxWidth(150).
							Font(theme.UIFamily()).
							FontSize(11.5).
							FontWeight(500).
							TextColor(chipFg)

						rmBtn := ui.ButtonBase(c.Key(fmt.Sprintf("qn-tag-%d:close", idx))).
							Label("Remove #"+tagName).
							Size(15, 15).
							Radius(design.RadiusPill).
							Center().
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Shrink(0).
							OnClick(func() { a.removeQuickNoteTag(tagName) })

						rmIconCol := design.Alpha(chipFg, 0.58)
						if rmBtn.Hovered() {
							rmBtn.Background(design.Alpha(chipDot, 0.22))
							rmIconCol = chipFg
						}
						rmBtn.Children(func() {
							design.Icon(c, "x", 10, rmIconCol)
						})
					})
			}

			if a.qnTagEditing {
				suggestions := a.quickNoteTagSuggestions(a.st.Snapshot())
				if a.qnTagSuggestIdx >= len(suggestions) {
					a.qnTagSuggestIdx = 0
				}
				tagEditorRow := ui.Row(c).Key("qn-tag-editor").
					Height(22).
					Padding(0, 8, 0, 7).
					Radius(design.RadiusPill).
					AlignItems(ui.Center).
					Gap(3).
					Shrink(0).
					Cursor(ui.CursorText)
				design.ApplyFieldSurface(tagEditorRow, tagEditorRow.Hovered(), true, false)
				tagEditorRow.Children(func() {
					design.Icon(c, "hash", 11, design.ColorMutedForeground())
					prevDraft := a.qnTagDraft
					suggestionPicked := false
					tagInp := ui.TextInputBase(c.Key("qn-tag-input"), &a.qnTagDraft).
						Label("Add tag").
						Width(96).
						Height(18).
						Font(theme.UIFamily()).
						FontSize(11.5).
						TextColor(design.ColorForeground()).
						Placeholder("tag…").
						PlaceholderColor(design.ColorPlaceholder()).
						CaretColor(theme.Caret()).
						SelectionColor(theme.Selection()).
						FocusRing(false).
						OnTextKey(func(k ui.TextKey) bool {
							if len(suggestions) == 0 {
								return false
							}
							switch k.Key {
							case ui.KeyDown:
								a.qnTagSuggestIdx = (a.qnTagSuggestIdx + 1) % len(suggestions)
								return true
							case ui.KeyUp:
								a.qnTagSuggestIdx = (a.qnTagSuggestIdx - 1 + len(suggestions)) % len(suggestions)
								return true
							case ui.KeyTab:
								idx := min(max(a.qnTagSuggestIdx, 0), len(suggestions)-1)
								a.qnTagDraft = suggestions[idx]
								a.commitQuickNoteTagDraft()
								k.SetText(a.qnTagDraft)
								a.qnTagSuggestIdx = 0
								suggestionPicked = true
								return true
							}
							return false
						})
					if a.qnTagDraft != prevDraft {
						a.qnTagSuggestIdx = 0
					}

					justFocused := false
					if a.qnTagFocus {
						tagInp.Focus()
						a.qnTagFocus = false
						justFocused = true
					}
					committedComma := false
					if strings.Contains(a.qnTagDraft, ",") {
						a.commitQuickNoteTagDraft()
						committedComma = true
					}
					saveEnter := tagInp.Shortcut(ui.Cmd, ui.KeyEnter)
					saveCmdS := tagInp.Shortcut(ui.Cmd, ui.KeyS)
					if saveEnter || saveCmdS {
						triggerSave(true)
						return
					}
					if tagInp.Shortcut(0, ui.KeyEscape) {
						triggerEscape()
						return
					}
					if a.qnTagDraft == "" && len(a.qnTags) > 0 && tagInp.Shortcut(0, ui.KeyBackspace) {
						a.qnTags = a.qnTags[:len(a.qnTags)-1]
					}
					if tagInp.Submitted() {
						if !suggestionPicked {
							if len(suggestions) > 0 && strings.TrimSpace(a.qnTagDraft) != "" {
								idx := min(max(a.qnTagSuggestIdx, 0), len(suggestions)-1)
								a.qnTagDraft = suggestions[idx]
								a.commitQuickNoteTagDraft()
								a.qnTagSuggestIdx = 0
							} else if strings.TrimSpace(a.qnTagDraft) != "" {
								a.commitQuickNoteTagDraft()
							} else if !committedComma {
								a.qnTagEditing = false
								a.qnFocusBody = true
							}
						}
					} else if !justFocused && tagInp.FocusLeft() {
						a.commitQuickNoteTagDraft()
						a.qnTagEditing = false
					}
				})
				a.qnTagAnchorRect = tagEditorRow.Bounds()
			} else {
				addBtn := ui.ButtonBase(c.Key("qn-tag-add-btn")).
					Label("Add tag").
					Tooltip("Add inline tag").
					Height(22).
					Padding(0, 8, 0, 6).
					Radius(design.RadiusPill).
					Row().
					AlignItems(ui.Center).
					Gap(3).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					Shrink(0).
					Transition(design.WithMotion(c, design.TransitionColors())).
					OnClick(func() {
						a.qnDestMenuOpen = false
						a.qnDestQuery = ""
						a.qnTagEditing = true
						a.qnTagFocus = true
					})

				hovered := addBtn.Hovered()
				fg := design.ColorMutedForeground()
				if hovered {
					addBtn.Background(design.ColorSurfaceSubtle())
					fg = design.ColorForeground()
				} else {
					addBtn.Background(design.ColorWashSubtle())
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
		})
}

func (a *App) renderQuickNoteFooter(
	c *ui.Context,
	isGlass bool,
	dark bool,
	triggerSave func(closeAfter bool),
) {
	var footerBg ui.Color
	if isGlass {
		if dark {
			footerBg = theme.RGBF(15, 19, 29, 0.52)
		} else {
			footerBg = theme.RGBF(242, 246, 252, 0.58)
		}
	} else {
		footerBg = design.Pick(0xfbfbfa, 0x18181a)
	}

	combined := strings.TrimSpace(a.qnTitle)
	bodyPlain := strings.TrimSpace(a.qnPlainText)
	if bodyPlain != "" {
		if combined != "" {
			combined += "\n" + bodyPlain
		} else {
			combined = bodyPlain
		}
	}
	words := countWords(combined)
	chars := countChars(combined)

	wUnit := "words"
	if words == 1 {
		wUnit = "word"
	}
	cUnit := "chars"
	if chars == 1 {
		cUnit = "char"
	}
	metaText := fmt.Sprintf("%d %s · %d %s", words, wUnit, chars, cUnit)

	ui.Row(c).Key("qn-footer").
		FillWidth().
		Height(qnFooterH).
		Padding(0, 14, 0, 22).
		Gap(8).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Background(footerBg).
		BorderWidth(0.5, 0, 0, 0).
		BorderColor(design.ColorSurfaceRim()).
		Shrink(0).
		Children(func() {
			ui.Text(c, metaText).
				Key("qn-footer-meta").
				SingleLine().
				Shrink(1).
				MinWidth(0).
				Font(theme.UIFamily()).
				FontSize(11.5).
				TextColor(design.ColorMutedForeground())

			ui.Row(c).Key("qn-footer-actions").Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
				btnRadius := design.SurfaceRadiusControl()
				if isGlass {
					btnRadius = design.RadiusPill
				}

				saveNewBtn := ui.ButtonBase(c.Key("qn-save-new-btn")).
					Label("Save & New").
					Tooltip("Save and start another quick note").
					Height(28).
					Padding(0, 10).
					Radius(btnRadius).
					Center().
					FocusRing(false).
					Cursor(ui.CursorPointer).
					Shrink(0).
					Transition(design.WithMotion(c, design.TransitionColors())).
					OnClick(func() { triggerSave(false) })

				saveNewFg := design.ColorMutedForeground()
				if saveNewBtn.Hovered() {
					saveNewBtn.Background(design.ColorWashHover())
					saveNewFg = design.ColorForeground()
				}
				if saveNewBtn.Pressed() {
					saveNewBtn.Translate(0, 1)
				}
				saveNewBtn.Children(func() {
					ui.Text(c, "Save & New").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(12.5).
						FontWeight(500).
						TextColor(saveNewFg)
				})

				saveFg := design.ColorBrandAccentForeground()
				saveBtn := ui.ButtonBase(c.Key("qn-save-btn")).
					Label("Save").
					Tooltip("Save & Close (⌘↵ / ⌘S)").
					Height(28).
					Padding(0, 11, 0, 12).
					Radius(btnRadius).
					Row().
					Gap(6).
					AlignItems(ui.Center).
					Justify(ui.Center).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					Shrink(0).
					Transition(design.WithMotion(c, design.TransitionColors())).
					OnClick(func() { triggerSave(true) })

				if saveBtn.Hovered() {
					saveBtn.Background(design.ColorBrandAccentHover())
				} else {
					saveBtn.Background(design.ColorBrandAccent())
				}
				if isGlass {
					design.ApplyShadows(saveBtn, design.ShadowXs())
				}
				if saveBtn.Pressed() {
					saveBtn.Translate(0, 1)
				}
				saveBtn.Children(func() {
					ui.Text(c, "Save").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(12.5).
						FontWeight(500).
						TextColor(saveFg)
					ui.Text(c, "⌘↵").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(11).
						FontWeight(500).
						TextColor(design.Alpha(saveFg, 0.76))
				})
			})
		})
}

func (a *App) quickNoteTagSuggestions(snap state.WorkspaceSnapshot) []string {
	q := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(a.qnTagDraft), "#")))
	if q == "" || len(snap.Tags) == 0 {
		return nil
	}
	var prefixHits, subHits []string
	for _, t := range snap.Tags {
		name := strings.TrimSpace(t.Label)
		if name == "" || t.Count <= 0 || slices.Contains(a.qnTags, name) {
			continue
		}
		low := strings.ToLower(name)
		if strings.HasPrefix(low, q) {
			prefixHits = append(prefixHits, name)
		} else if strings.Contains(low, q) {
			subHits = append(subHits, name)
		}
	}
	out := append(prefixHits, subHits...)
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

func (a *App) renderQuickNoteTagSuggestPopover(c *ui.Context, snap state.WorkspaceSnapshot) {
	suggestions := a.quickNoteTagSuggestions(snap)
	if len(suggestions) == 0 {
		return
	}
	estH := float32(len(suggestions))*design.MenuRowH + 10
	left, top, fitH, _ := placePopover(c, a.qnTagAnchorRect, design.AlignStart, 180, estH, 200)
	ui.Overlay(c, func() {
		design.NewPopover("qn-tag-suggest-pop").
			Menu().
			Width(180).
			Fit(fitH).
			Render(c, func(c *ui.Context) {
				for i, tg := range suggestions {
					tagName := tg
					isSel := i == a.qnTagSuggestIdx
					_, _, tagDot := a.resolveTagColors(snap, tagName)
					design.NewMenuItem("qn-tag-sug-" + tagName).
						Leading(func(c *ui.Context) {
							design.Icon(c, "hash", 15, tagDot)
						}).
						Label(tagName).
						Selected(isSel).
						KeepFocus().
						OnClick(func() {
							a.qnTagDraft = tagName
							a.commitQuickNoteTagDraft()
							a.qnTagSuggestIdx = 0
							a.qnTagFocus = true
							a.st.Invalidate()
						}).
						Render(c)
				}
			}).
			Absolute().
			Left(left).
			Top(top).
			KeepFocus()
	})
}

func (a *App) renderQuickNoteDestPopover(c *ui.Context, snap state.WorkspaceSnapshot, active qnDestInfo) {
	folders := collectQuickNoteFolderOptions(snap)
	collections := collectQuickNoteCollections(snap)
	qLow := strings.ToLower(strings.TrimSpace(a.qnDestQuery))

	type destRow struct {
		key      string
		section  string
		icon     string
		label    string
		checked  bool
		kind     qnDestKind
		targetID string
	}
	var rows []destRow
	if qLow == "" || strings.Contains("home (root)", qLow) {
		rows = append(rows, destRow{
			key:     "qn-dest-home",
			section: "",
			icon:    "home",
			label:   "Home (Root)",
			checked: active.kind == qnDestHome,
			kind:    qnDestHome,
		})
	}
	for _, f := range folders {
		if qLow != "" && !strings.Contains(strings.ToLower(f.label), qLow) {
			continue
		}
		rows = append(rows, destRow{
			key:      "qn-dest-folder-" + f.id,
			section:  "Folders",
			icon:     "folder",
			label:    f.label,
			checked:  active.kind == qnDestFolder && active.id == f.id,
			kind:     qnDestFolder,
			targetID: f.id,
		})
	}
	for _, db := range collections {
		name := strings.TrimSpace(db.Name)
		if name == "" {
			name = "Collection"
		}
		if qLow != "" && !strings.Contains(strings.ToLower(name), qLow) {
			continue
		}
		rows = append(rows, destRow{
			key:      "qn-dest-col-" + db.ID,
			section:  "Collections",
			icon:     "layers",
			label:    truncateRunes(name, 26),
			checked:  active.kind == qnDestCollection && active.id == db.ID,
			kind:     qnDestCollection,
			targetID: db.ID,
		})
	}
	if len(rows) == 0 {
		a.qnDestSelectedIdx = -1
	} else if a.qnDestSelectedIdx < 0 || a.qnDestSelectedIdx >= len(rows) {
		a.qnDestSelectedIdx = 0
	}

	chooseDest := func(r destRow) {
		a.qnDestKind = r.kind
		a.qnDestID = r.targetID
		a.qnDestMenuOpen = false
		a.qnDestQuery = ""
	}
	stepDest := func(delta int) {
		if len(rows) == 0 {
			return
		}
		a.qnDestSelectedIdx = (a.qnDestSelectedIdx + delta + len(rows)) % len(rows)
		a.qnDestScrollToSel = true
	}

	estH := float32(len(rows)+2)*design.MenuRowH + 56
	if estH > 300 {
		estH = 300
	}

	left, top, fitH, _ := placePopover(c, a.qnDestMenuRect, design.AlignStart, design.MenuWMD, estH, 300)
	ui.Overlay(c, func() {
		pop := design.NewPopover("qn-dest-popover").
			Menu().
			Width(design.MenuWMD).
			Fit(fitH).
			OnClickOutside(func() {
				a.qnDestMenuOpen = false
				a.qnDestQuery = ""
			}).
			Render(c, func(c *ui.Context) {
				keyUp := c.Shortcut(0, ui.KeyUp)
				keyDown := c.Shortcut(0, ui.KeyDown)
				keyEnter := c.Shortcut(0, ui.KeyEnter)
				keyEsc := c.Shortcut(0, ui.KeyEscape)
				if keyEsc {
					a.qnDestMenuOpen = false
					a.qnDestQuery = ""
					return
				}
				if keyDown {
					stepDest(1)
				} else if keyUp {
					stepDest(-1)
				} else if keyEnter && a.qnDestSelectedIdx >= 0 && a.qnDestSelectedIdx < len(rows) {
					chooseDest(rows[a.qnDestSelectedIdx])
					return
				}

				ui.Box(c).FillWidth().Padding(2, 4, 6, 4).Children(func() {
					prevQ := a.qnDestQuery
					design.TextField(c, "qn-dest-filter", &a.qnDestQuery, "Filter destination…",
						design.WithFieldSize(design.FieldSm),
						design.WithLeadingIcon("search"),
						design.WithClearable(true),
						design.WithAutoFocus(a.qnDestFocus),
						design.WithOnSubmit(func(_ string) {
							if a.qnDestSelectedIdx >= 0 && a.qnDestSelectedIdx < len(rows) {
								chooseDest(rows[a.qnDestSelectedIdx])
							}
						}),
					)
					a.qnDestFocus = false
					if a.qnDestQuery != prevQ {
						a.qnDestSelectedIdx = 0
						a.qnDestScrollToSel = true
					}
				})

				if len(rows) == 0 {
					ui.Text(c, "No matching destination").
						SingleLine().
						Padding(8, 10).
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground())
					return
				}
				lastSection := ""
				for i, r := range rows {
					row := r
					if row.section != "" && row.section != lastSection {
						if i > 0 {
							design.MenuSeparator(c)
						}
						design.MenuLabel(c, row.section)
						lastSection = row.section
					}
					isSel := i == a.qnDestSelectedIdx
					el := design.NewMenuItem(row.key).
						Icon(row.icon).
						Label(row.label).
						Checked(row.checked).
						Selected(isSel).
						OnClick(func() { chooseDest(row) }).
						Render(c)
					if isSel && a.qnDestScrollToSel {
						el.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
						a.qnDestScrollToSel = false
					}
				}
			})
		pop.Modal().
			Absolute().
			Left(left).
			Top(top)
	})
}

func (a *App) handleQuickNoteEscape() {
	if a.qnDestMenuOpen {
		a.qnDestMenuOpen = false
		a.qnDestQuery = ""
		return
	}
	if a.qnTagEditing {
		a.qnTagDraft = ""
		a.qnTagEditing = false
		a.qnFocusBody = true
		return
	}
	if a.toaster.DismissFront() {
		return
	}
	a.closeQuickNoteWindow()
}

func (a *App) quickNoteHasUnsavedContent() bool {
	if strings.TrimSpace(a.qnTitle) != "" {
		return true
	}
	if a.qnEditor != nil {
		a.qnEditor.Flush()
		raw := a.qnEditor.GetDocumentJSON()
		if len(bytes.TrimSpace(raw)) > 0 {
			plain, _, _, _ := tiptap.ExtractProjection(raw)
			if strings.TrimSpace(plain) != "" || hasQuickNoteRichContent(raw) {
				return true
			}
		}
	}
	return false
}

func (a *App) handleQuickNotePinClick() {
	a.mu.Lock()
	pinFn := a.onPinNoteToDesktop
	a.mu.Unlock()
	if pinFn != nil {
		if a.quickNoteHasUnsavedContent() {
			a.qnPinToDesktopOnSave = false
			if created, ok := a.saveQuickNote(true); ok && created != nil {
				pinFn(created.ID)
			}
			return
		}
		a.qnPinToDesktopOnSave = !a.qnPinToDesktopOnSave
		a.st.Invalidate()
		return
	}
	a.qnPinned = !a.qnPinned
	a.st.Invalidate()
}

func (a *App) commitQuickNoteTagDraft() {
	raw := strings.TrimSpace(a.qnTagDraft)
	a.qnTagDraft = ""
	if raw == "" {
		return
	}
	for _, part := range strings.Split(raw, ",") {
		clean := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part), "#"))
		if clean == "" {
			continue
		}
		if !slices.Contains(a.qnTags, clean) {
			a.qnTags = append(a.qnTags, clean)
		}
	}
}

func (a *App) removeQuickNoteTag(tag string) {
	out := make([]string, 0, len(a.qnTags))
	for _, t := range a.qnTags {
		if t != tag {
			out = append(out, t)
		}
	}
	a.qnTags = out
}

func (a *App) closeQuickNoteWindow() {
	a.persistQuickNoteDraft()
	a.qnDestMenuOpen = false
	a.qnDestQuery = ""
	a.qnTagEditing = false
	a.qnTagFocus = false
	a.qnFocusTitle = false
	a.qnFocusBody = true

	a.mu.Lock()
	fn := a.qnCloseFn
	a.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (a *App) setQuickNoteBodyMarkdown(md string) {
	ed := a.ensureQuickNoteEditor()
	docJSON := tiptap.MarkdownToDocBytes(md)
	ed.SetDocument(a.quickNoteDraftID(), docJSON)
	plain, _, _, _ := tiptap.ExtractProjection(docJSON)
	a.qnPlainText = plain
}

func hasQuickNoteRichContent(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return false
	}
	var doc struct {
		Content []struct {
			Type    string          `json:"type"`
			Content json.RawMessage `json:"content"`
		} `json:"content"`
	}
	if err := json.Unmarshal(trimmed, &doc); err != nil {
		return false
	}
	for _, blk := range doc.Content {
		switch blk.Type {
		case "":
			continue
		case "paragraph":
			cTrim := bytes.TrimSpace(blk.Content)
			if len(cTrim) > 0 && string(cTrim) != "[]" && string(cTrim) != "null" {
				return true
			}
		default:
			return true
		}
	}
	return false
}

func mergeTiptapDocContent(baseJSON, appendJSON json.RawMessage) json.RawMessage {
	if !hasQuickNoteRichContent(baseJSON) {
		return appendJSON
	}
	if !hasQuickNoteRichContent(appendJSON) {
		return baseJSON
	}
	var baseDoc, extraDoc struct {
		Type    string            `json:"type"`
		Content []json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(baseJSON, &baseDoc); err != nil || len(baseDoc.Content) == 0 {
		return appendJSON
	}
	if err := json.Unmarshal(appendJSON, &extraDoc); err != nil || len(extraDoc.Content) == 0 {
		return baseJSON
	}
	if baseDoc.Type == "" {
		baseDoc.Type = "doc"
	}
	baseDoc.Content = append(baseDoc.Content, extraDoc.Content...)
	merged, err := json.Marshal(baseDoc)
	if err != nil {
		return appendJSON
	}
	return merged
}

func (a *App) saveQuickNote(closeAfter bool) (*noteops.NoteDetail, bool) {
	if a.IsWorkspaceDeferred() {
		if err := a.EnsureWorkspaceActive(); err != nil {
			a.ToastError("Failed to save note", err.Error())
			return nil, false
		}
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return nil, false
	}
	ed := a.ensureQuickNoteEditor()
	ed.Flush()
	a.commitQuickNoteTagDraft()

	contentJSON := ed.GetDocumentJSON()
	if len(bytes.TrimSpace(contentJSON)) == 0 {
		contentJSON = tiptap.EmptyDocBytes()
	}
	plainText, _, _, _ := tiptap.ExtractProjection(contentJSON)

	title := strings.TrimSpace(a.qnTitle)
	hasBody := strings.TrimSpace(plainText) != "" || hasQuickNoteRichContent(contentJSON)
	if title == "" && !hasBody {
		a.ToastInfo("Enter content before saving")
		return nil, false
	}

	snap := a.st.Snapshot()
	dest := a.resolveQuickNoteDestination(snap)
	pinAfter := a.qnPinToDesktopOnSave

	var (
		created *noteops.NoteDetail
		err     error
	)
	if dest.kind == qnDestCollection {
		if defaultTpl, hasDefault := defaultCollectionTemplateForDB(snap, dest.id); hasDefault {
			created, err = ops.InstantiateCollectionTemplate(context.Background(), dest.id, defaultTpl.ID, noteops.InstantiateCollectionTemplateInput{
				Title:     title,
				ExtraTags: append([]string(nil), a.qnTags...),
				Pinned:    model.FlexBool(a.qnPinned),
			})
			if err == nil && created != nil && hasBody {
				merged := mergeTiptapDocContent(created.ContentJSON, contentJSON)
				updated, uErr := ops.UpdateNote(context.Background(), created.ID, noteops.UpdateNoteInput{
					ContentJSON: &merged,
				})
				if uErr != nil {
					a.st.RefreshAsync()
					a.ToastError("Failed to save Quick Note", fmt.Sprintf("Created record from template, but failed to save body: %v", uErr))
					return nil, false
				}
				if updated != nil {
					created = updated
				}
			}
		}
	}
	if created == nil && err == nil {
		in := noteops.CreateNoteInput{
			Title:       title,
			ContentJSON: contentJSON,
			Tags:        append([]string(nil), a.qnTags...),
			Pinned:      model.FlexBool(a.qnPinned),
		}
		switch dest.kind {
		case qnDestFolder:
			in.FolderID = strPtr(dest.id)
		case qnDestCollection:
			in.DatabaseID = strPtr(dest.id)
		}
		created, err = ops.CreateNote(context.Background(), in)
	}
	if err != nil {
		a.ToastError("Failed to save Quick Note", err.Error())
		return nil, false
	}

	if dest.kind == qnDestFolder && dest.id != "" {
		a.expandFolderAncestors(&dest.id)
	}

	// Reset draft cleanly for the next capture (keeping selected destination for rapid capture).
	a.qnTitle = ""
	a.qnPlainText = ""
	a.qnTags = nil
	a.qnTagDraft = ""
	a.qnTagEditing = false
	a.qnTagFocus = false
	a.qnDestMenuOpen = false
	a.qnDestQuery = ""
	a.qnPinned = false
	a.qnPinToDesktopOnSave = false
	a.qnDraftSeq++
	ed.SetDocument(a.quickNoteDraftID(), tiptap.EmptyDocBytes())
	a.qnFocusTitle = false
	a.qnFocusBody = true
	a.clearQuickNoteDraft()

	_ = a.st.Refresh(context.Background())
	a.ToastSuccess("Saved to Mote", noteDisplayTitle(created.Title, created.Excerpt))
	if pinAfter && created != nil {
		a.mu.Lock()
		pinFn := a.onPinNoteToDesktop
		a.mu.Unlock()
		if pinFn != nil {
			pinFn(created.ID)
		}
	}
	if closeAfter {
		a.closeQuickNoteWindow()
	}
	return created, true
}
