package editor

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	mygoeditor "github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/assets"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

// codeBlockState caches the mygo/ui/editor.State and Mermaid view mode for a codeBlock node.
type codeBlockState struct {
	edState     *mygoeditor.State
	mermaidMode int // 0 = Split, 1 = Preview, 2 = Code
	lastCode    string
	lastLang    string
	copiedUntil time.Time
}

type codeLanguageOption struct {
	Value string
	Label string
}

var supportedCodeLanguages = []codeLanguageOption{
	{Value: "plaintext", Label: "Plaintext"},
	{Value: "mermaid", Label: "Mermaid"},
	{Value: "go", Label: "Go"},
	{Value: "typescript", Label: "TypeScript"},
	{Value: "javascript", Label: "JavaScript"},
	{Value: "python", Label: "Python"},
	{Value: "rust", Label: "Rust"},
	{Value: "sql", Label: "SQL"},
	{Value: "json", Label: "JSON"},
	{Value: "yaml", Label: "YAML"},
	{Value: "bash", Label: "Bash"},
	{Value: "markdown", Label: "Markdown"},
	{Value: "html", Label: "HTML"},
	{Value: "css", Label: "CSS"},
	{Value: "cpp", Label: "C++"},
	{Value: "c", Label: "C"},
	{Value: "java", Label: "Java"},
	{Value: "kotlin", Label: "Kotlin"},
	{Value: "swift", Label: "Swift"},
	{Value: "ruby", Label: "Ruby"},
	{Value: "php", Label: "PHP"},
	{Value: "csharp", Label: "C#"},
	{Value: "toml", Label: "TOML"},
	{Value: "xml", Label: "XML"},
	{Value: "dockerfile", Label: "Dockerfile"},
	{Value: "graphql", Label: "GraphQL"},
	{Value: "diff", Label: "Diff"},
}

var calloutQuickEmojis = []string{"ℹ️", "💡", "⚠️", "📝", "✨", "📌", "🔥", "✅"}

var calloutVariantMeta = []struct {
	Key   string
	Label string
	Hue   string
}{
	{Key: "info", Label: "Info", Hue: "blue"},
	{Key: "tip", Label: "Tip", Hue: "green"},
	{Key: "warn", Label: "Warning", Hue: "orange"},
	{Key: "note", Label: "Note", Hue: "purple"},
}

func itoa(n int) string { return strconv.Itoa(n) }

// blockKindIcon returns the canonical Lucide/Quiet.md icon name for blk.
func blockKindIcon(blk *BlockNode) string {
	if blk == nil {
		return "type"
	}
	switch blk.Type {
	case "paragraph":
		return "type"
	case "heading":
		lvl := clampInt(blk.HeadingLevel(), 1, 6)
		return fmt.Sprintf("heading-%d", lvl)
	case "toggleHeading":
		lvl := clampInt(blk.HeadingLevel(), 1, 6)
		return fmt.Sprintf("heading-%d", lvl)
	case "toggleBlock":
		return "book-open"
	case "bulletList":
		return "list"
	case "orderedList":
		return "list-ordered"
	case "taskList":
		return "todo"
	case "blockquote":
		return "quote"
	case "callout":
		return "callout"
	case "codeBlock":
		return "braces"
	case "horizontalRule":
		return "divider"
	case "table":
		return "table"
	case "columnList":
		return "columns-2"
	case "blockMath":
		return "sigma"
	case "moteImage":
		return "image"
	case "moteAttachment":
		return "paperclip"
	case "moteWhiteboard":
		return "board"
	case "moteCollection":
		return "layers"
	default:
		return "file-text"
	}
}

// blockKindColor returns the Quiet.md per-family icon tint derived exclusively from internal/theme.
func blockKindColor(blk *BlockNode) ui.Color {
	if blk == nil {
		return themeHueOrText("blue")
	}
	switch blk.Type {
	case "bulletList", "orderedList", "taskList", "columnList":
		return themeHueOrText("purple")
	case "codeBlock", "moteWhiteboard":
		return themeHueOrText("green")
	case "horizontalRule", "callout":
		return themeHueOrText("orange")
	case "moteImage":
		return themeHueOrText("yellow")
	case "table":
		return themeHueOrText("blue")
	case "blockMath":
		return theme.Text()
	default:
		return themeHueOrText("blue")
	}
}

func themeHueOrText(hue string) ui.Color {
	if col, ok := theme.TextColor(hue); ok {
		return col
	}
	return theme.Text()
}

// renderBlockList renders a vertical sequence of sibling blocks (top-level or nested).
func (e *BlockEditor) renderBlockList(c *ui.Context, list *[]*BlockNode, props contracts.BlockEditorProps, depth int) {
	if list == nil {
		return
	}
	metrics := contracts.MetricsFor(props.Typography)
	gap := metrics.ParagraphGap
	if props.Compact {
		gap = max(4, gap*0.65)
	}
	col := ui.Column(c).Gap(gap)
	col.Children(func() {
		blocks := *list
		for idx, blk := range blocks {
			if blk == nil {
				continue
			}
			e.renderBlockItem(c, list, idx, blk, props, depth)
		}
	})
}

func isVisualBreathingBlock(t string) bool {
	switch t {
	case "moteImage", "moteWhiteboard", "callout", "codeBlock", "table", "blockMath", "moteAttachment", "columnList", "moteCollection":
		return true
	default:
		return false
	}
}

func isNonTextSelectableBlock(t string) bool {
	switch t {
	case "moteImage", "moteWhiteboard", "horizontalRule", "blockMath", "moteAttachment", "codeBlock", "table", "moteCollection":
		return true
	default:
		return false
	}
}

func blockDisplayName(t string) string {
	switch t {
	case "moteImage":
		return "Image"
	case "moteWhiteboard":
		return "Canvas"
	case "horizontalRule":
		return "Divider"
	case "blockMath":
		return "Math equation"
	case "moteAttachment":
		return "Attachment"
	case "codeBlock":
		return "Code block"
	case "table":
		return "Table"
	case "moteCollection":
		return "Collection"
	default:
		return "Block"
	}
}

// renderBlockItem wraps a block with Quiet.md's design.BlockHandle, drag-and-drop reorder target,
// scroll-into-view, visual-block breathing rhythm, non-text selection ring, and TOC/Find pulse.
func (e *BlockEditor) renderBlockItem(c *ui.Context, list *[]*BlockNode, idx int, blk *BlockNode, props contracts.BlockEditorProps, depth int) {
	c.Key(blk.ID)
	row := ui.Column(c).Radius(design.SurfaceRadiusControl())
	if !props.Compact && depth == 0 && isVisualBreathingBlock(blk.Type) {
		// Combine with 14pt ParagraphGap -> ~20pt breathing around visual blocks.
		row.Margin(6, 0, 6, 0)
	}

	if e.scrollTargetBlockID == blk.ID {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollCenter, Animation: &ui.Smooth})
		e.scrollTargetBlockID = ""
	}

	if e.pulseBlockID == blk.ID {
		elapsed := c.Now().Sub(e.pulseStart)
		if elapsed < 1200*time.Millisecond {
			alpha := float32(1.0 - float64(elapsed)/float64(1200*time.Millisecond))
			row.Background(design.Alpha(theme.Primary(), 0.14*alpha))
			c.After(40 * time.Millisecond)
		} else {
			e.pulseBlockID = ""
		}
	}

	if !props.ReadOnly {
		if _, over := ui.DragOver[state.DragBlockPayload](row); over && e.draggingBlockID != "" && e.draggingBlockID != blk.ID {
			row.BorderWidth(2, 0, 0, 0).BorderColor(theme.Primary())
		}
		if payload, dropped := ui.Drop[state.DragBlockPayload](row); dropped {
			srcID := e.draggingBlockID
			e.draggingBlockID = ""
			if srcID == "" && payload.NoteID == e.noteID && payload.BlockIndex >= 0 && payload.BlockIndex < len(*list) {
				srcID = (*list)[payload.BlockIndex].ID
			}
			if srcID != "" && srcID != blk.ID {
				e.mutateStructural(props, func() bool {
					return e.doc.ReorderSiblingByID(srcID, blk.ID)
				})
			}
		}
	}

	isHovered := row.Hovered()
	isFocused := e.focusedBlockID == blk.ID || row.FocusWithin()
	isSelected := e.selectedBlockID == blk.ID
	menuOpen := e.blockMenuID == blk.ID || (e.slashMenu.open && e.slashMenu.fromHandle && e.slashMenu.blockID == blk.ID)

	if isSelected {
		row.Background(design.Alpha(design.ColorBrandAccent(), 0.08)).
			Border(1.5, design.ColorBrandAccent())
	} else if e.blockMenuID == blk.ID {
		row.Background(theme.BlockHover())
	}

	row.Children(func() {
		lineGap := float32(4)
		if props.Compact {
			lineGap = 2
		}
		line := ui.Row(c).AlignItems(ui.Start).Gap(lineGap)
		line.Children(func() {
			if !props.ReadOnly && !props.Compact && depth == 0 {
				e.renderBlockHandle(c, idx, blk, props, depth, isHovered, isFocused || isSelected, menuOpen)
			}

			body := ui.Column(c).Key("blk-body").Grow(1).Shrink(1).MinWidth(0)
			if !props.ReadOnly && isNonTextSelectableBlock(blk.Type) {
				body.HandleInput(func(ev ui.InputEvent) bool {
					if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
						e.selectedBlockID = blk.ID
						e.invalidate()
					}
					return false
				})
			}
			body.Children(func() {
				e.renderBlockContent(c, blk, props, depth)
			})
		})
	})
}

func handleTopMargin(blk *BlockNode, compact bool) float32 {
	if blk == nil {
		return 1
	}
	var m float32 = 1
	switch blk.Type {
	case "heading":
		switch blk.HeadingLevel() {
		case 1:
			m = 16
		case 2:
			m = 13
		case 3:
			m = 8
		default:
			m = 6
		}
	case "toggleHeading":
		m = toggleHeadingTopPad(blk, true, compact) + 1
	}
	if compact {
		return m * 0.5
	}
	return m
}

func (e *BlockEditor) renderBlockHandle(
	c *ui.Context,
	idx int,
	blk *BlockNode,
	props contracts.BlockEditorProps,
	depth int,
	isHovered bool,
	isFocused bool,
	menuOpen bool,
) {
	gutterW := float32(42)
	if depth > 0 {
		gutterW = 42
	}
	topM := handleTopMargin(blk, props.Compact)
	isEmptyLine := blk.IsEmptyParagraph()

	slot := ui.Row(c).
		Key("blk-gutter-"+blk.ID).
		Width(gutterW).
		Height(design.HandleH).
		Margin(topM, 0, 0, 0).
		Justify(ui.End).
		AlignItems(ui.Center).
		Shrink(0)

	slashFromHandle := isEmptyLine && e.slashMenu.open && e.slashMenu.fromHandle && e.slashMenu.blockID == blk.ID
	showHandle := isHovered || slot.Hovered() || menuOpen || e.draggingBlockID == blk.ID || slashFromHandle
	if !isEmptyLine && isFocused {
		showHandle = true
	}
	if !showHandle {
		return
	}

	slot.Children(func() {
		glyphName := ""
		var glyphColor ui.Color
		if !isEmptyLine {
			glyphName = blockKindIcon(blk)
			glyphColor = blockKindColor(blk)
		}

		// Record the gutter rect safely as pure value for popover anchoring (never store ui.Element).
		var handleRect ui.Rect
		onClick := func() {
			if isEmptyLine {
				if e.slashMenu.open && e.slashMenu.fromHandle && e.slashMenu.blockID == blk.ID {
					e.slashMenu.open = false
					return
				}
				e.blockMenuID = ""
				e.blockMenuSubTurn = false
				e.slashMenu = slashMenuState{
					open:             true,
					blockID:          blk.ID,
					startRune:        0,
					endRune:          0,
					query:            "",
					selectedIdx:      0,
					fromHandle:       true,
					handleAnchorRect: handleRect,
				}
				e.focusedBlockID = blk.ID
				e.invalidate()
				return
			}
			if e.blockMenuID == blk.ID {
				e.blockMenuID = ""
				e.blockMenuSubTurn = false
			} else {
				e.slashMenu.open = false
				e.calloutMenuID = ""
				e.codeLangMenuID = ""
				e.tableMenuID = ""
				e.blockMenuID = blk.ID
				e.blockMenuSubTurn = false
				e.blockMenuAnchorRect = handleRect
			}
			e.invalidate()
		}

		var el ui.Element
		if isEmptyLine {
			el = design.GhostButton("blk-handle-" + blk.ID).
				Size(design.ButtonXs).
				Width(26).
				Height(design.HandleH).
				PaddingX(0).
				Icon("plus").
				Selected(slashFromHandle).
				Still().
				KeepFocus().
				OnClick(onClick).
				Render(c).
				Label("Add block below")
		} else {
			el = design.BlockHandle(c, "blk-handle-"+blk.ID, glyphName, glyphColor, menuOpen, onClick)
			el.Label("Drag or click for options").Drag(state.DragBlockPayload{NoteID: e.noteID, BlockIndex: idx})
			if el.Dragging() {
				e.draggingBlockID = blk.ID
			}
		}

		handleRect = el.Bounds()
		if handleRect.W == 0 && handleRect.H == 0 {
			handleRect = slot.Bounds()
		}
		if e.blockMenuID == blk.ID && (handleRect.W > 0 || handleRect.H > 0) {
			e.blockMenuAnchorRect = handleRect
		}
		if e.slashMenu.open && e.slashMenu.fromHandle && e.slashMenu.blockID == blk.ID && (handleRect.W > 0 || handleRect.H > 0) {
			e.slashMenu.handleAnchorRect = handleRect
		}
	})
}

func blockTurnIntoItems() []struct {
	Kind  string
	Icon  string
	Label string
} {
	return []struct {
		Kind  string
		Icon  string
		Label string
	}{
		{Kind: "paragraph", Icon: "type", Label: "Text"},
		{Kind: "h1", Icon: "heading-1", Label: "Heading 1"},
		{Kind: "h2", Icon: "heading-2", Label: "Heading 2"},
		{Kind: "h3", Icon: "heading-3", Label: "Heading 3"},
		{Kind: "toggleBlock", Icon: "chevron-right", Label: "Toggle heading"},
		{Kind: "taskList", Icon: "todo", Label: "To-do list"},
		{Kind: "bulletList", Icon: "list", Label: "Bulleted list"},
		{Kind: "orderedList", Icon: "list-ordered", Label: "Numbered list"},
		{Kind: "blockquote", Icon: "quote", Label: "Quote"},
		{Kind: "callout", Icon: "callout", Label: "Callout"},
		{Kind: "codeBlock", Icon: "braces", Label: "Code block"},
		{Kind: "columns2", Icon: "columns-2", Label: "Two columns"},
	}
}

func blockMatchesTurnKind(blk *BlockNode, kind string) bool {
	if blk == nil {
		return false
	}
	switch kind {
	case "paragraph":
		return blk.Type == "paragraph"
	case "h1", "h2", "h3", "h4", "h5", "h6":
		return blk.Type == "heading" && blk.HeadingLevel() == int(kind[1]-'0')
	case "toggleBlock":
		return blk.Type == "toggleBlock" || blk.Type == "toggleHeading"
	case "columns2":
		return blk.Type == "columnList"
	default:
		return blk.Type == kind
	}
}

// renderBlockActionPopoverOverlay renders Quiet.md's design.Popover.Menu (Width 224) for the active BlockHandle.
func (e *BlockEditor) renderBlockActionPopoverOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if e.blockMenuID == "" || props.ReadOnly {
		return
	}
	loc, ok := e.doc.FindBlock(e.blockMenuID)
	if !ok {
		e.blockMenuID = ""
		e.blockMenuSubTurn = false
		return
	}
	blk := loc.Block
	anchor := e.blockMenuAnchorRect
	if anchor.W == 0 && anchor.H == 0 {
		anchor = ui.Rect{X: 48, Y: 100, W: 42, H: design.HandleH}
	}

	ui.Overlay(c, func() {
		left, top, _, _ := placePopover(c, anchor, design.AlignStart, design.MenuWSM, 236, 360)

		wrap := ui.Row(c).
			Key("block-menu-wrap").
			Absolute().
			Left(left).
			Top(top).
			AlignItems(ui.Start).
			Gap(4).
			KeepFocus()

		wrap.Children(func() {
			pop := design.NewPopover("block-action-menu").
				Menu().
				Width(design.MenuWSM).
				Render(c, func(c *ui.Context) {
					turnEl := design.NewMenuItem("bm-turn").
						Icon("chevrons-left-right").
						Label("Turn into").
						Submenu(true).
						Open(e.blockMenuSubTurn).
						KeepFocus().
						OnClick(func() {
							e.blockMenuSubTurn = !e.blockMenuSubTurn
							e.invalidate()
						}).
						Render(c)
					if turnEl.Hovered() && !e.blockMenuSubTurn {
						e.blockMenuSubTurn = true
						e.invalidate()
					}

					design.MenuSeparator(c)

					upEl := design.NewMenuItem("bm-up").
						Icon("arrow-up").
						Label("Move up").
						Disabled(loc.Index <= 0).
						KeepFocus().
						OnClick(func() {
							e.blockMenuID = ""
							e.blockMenuSubTurn = false
							e.mutateStructural(props, func() bool {
								return e.doc.MoveBlockByID(blk.ID, -1)
							})
						}).
						Render(c)

					downEl := design.NewMenuItem("bm-down").
						Icon("arrow-down").
						Label("Move down").
						Disabled(loc.List == nil || loc.Index >= len(*loc.List)-1).
						KeepFocus().
						OnClick(func() {
							e.blockMenuID = ""
							e.blockMenuSubTurn = false
							e.mutateStructural(props, func() bool {
								return e.doc.MoveBlockByID(blk.ID, +1)
							})
						}).
						Render(c)

					dupEl := design.NewMenuItem("bm-dup").
						Icon("copy").
						Label("Duplicate").
						KeepFocus().
						OnClick(func() {
							e.blockMenuID = ""
							e.blockMenuSubTurn = false
							e.mutateStructural(props, func() bool {
								dupID, ok := e.doc.DuplicateBlock(blk.ID)
								if ok {
									e.requestFocusBlockID = dupID
								}
								return ok
							})
						}).
						Render(c)

					linkEl := design.NewMenuItem("bm-copy-link").
						Icon("link").
						Label("Copy link").
						KeepFocus().
						OnClick(func() {
							linkRef := "mote://note/" + e.noteID + "#" + blk.ID
							if blk.Type == "heading" || blk.Type == "toggleHeading" {
								if headingTxt := strings.TrimSpace(blk.PlainText()); headingTxt != "" {
									linkRef = "#" + headingTxt
								}
							}
							c.WriteClipboard(linkRef)
							e.blockMenuID = ""
							e.blockMenuSubTurn = false
						}).
						Render(c)

					design.MenuSeparator(c)

					delEl := design.NewMenuItem("bm-del").
						Icon("trash-2").
						Label("Delete").
						Destructive(true).
						KeepFocus().
						OnClick(func() {
							e.blockMenuID = ""
							e.blockMenuSubTurn = false
							e.mutateStructural(props, func() bool {
								nextID, ok := e.doc.DeleteBlock(blk.ID)
								if ok && nextID != "" {
									e.requestFocusBlockID = nextID
								}
								return ok
							})
						}).
						Render(c)

					if e.blockMenuSubTurn && (upEl.Hovered() || downEl.Hovered() || dupEl.Hovered() || linkEl.Hovered() || delEl.Hovered()) {
						e.blockMenuSubTurn = false
						e.invalidate()
					}
				})
			pop.KeepFocus()

			if e.blockMenuSubTurn {
				_, winH := c.Size()
				subMaxH := float32(432)
				if winH > 0 {
					if avail := winH - top - design.MenuEdge; avail > design.MenuRowHMin && avail < subMaxH {
						subMaxH = avail
					}
				}
				subPop := design.NewPopover("block-turn-submenu").
					Menu().
					Width(design.MenuWSM).
					Fit(subMaxH).
					Render(c, func(c *ui.Context) {
						design.MenuLabel(c, "Turn into")
						for _, cv := range blockTurnIntoItems() {
							kind := cv.Kind
							design.NewMenuItem("bm-turn-"+kind).
								Icon(cv.Icon).
								Label(cv.Label).
								Checked(blockMatchesTurnKind(blk, kind)).
								KeepFocus().
								OnClick(func() {
									e.blockMenuID = ""
									e.blockMenuSubTurn = false
									e.mutateStructural(props, func() bool {
										nextID, ok := e.doc.ConvertBlock(blk.ID, kind)
										if ok {
											delete(e.richStates, blk.ID)
											e.focusedBlockID = nextID
											e.requestFocusBlockID = nextID
										}
										return ok
									})
								}).
								Render(c)
						}
					})
				subPop.KeepFocus()
			}
		})

		if wrap.PressedOutside() {
			e.blockMenuID = ""
			e.blockMenuSubTurn = false
		}
	})
}

// renderBlockContent dispatches rendering to the specialized GPU renderer for blk.Type.
func (e *BlockEditor) renderBlockContent(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int) {
	switch blk.Type {
	case "paragraph":
		placeholder := ""
		if depth == 0 && len(e.doc.Blocks) == 1 && e.doc.Blocks[0].ID == blk.ID {
			placeholder = props.Placeholder
			if placeholder == "" {
				placeholder = "Press '/' for commands, or start writing…"
			}
		} else if len(blk.Inlines) == 0 && !e.slashMenu.open {
			if depth > 0 {
				if loc, ok := e.doc.FindBlock(blk.ID); ok && loc.Parent != nil && len(*loc.List) == 1 {
					switch loc.Parent.Type {
					case "blockquote":
						placeholder = "Empty quote"
					case "callout":
						placeholder = "Callout…"
					}
				}
			}
			if placeholder == "" && e.focusedBlockID == blk.ID {
				placeholder = "Press '/' for commands…"
			}
		}
		e.renderRichTextBlock(c, blk, props, placeholder, 0, false)
	case "heading":
		lvl := blk.HeadingLevel()
		e.renderRichTextBlock(c, blk, props, fmt.Sprintf("Heading %d", lvl), lvl, false)
	case "toggleHeading":
		e.renderToggleContainer(c, blk, props, depth, true)
	case "toggleBlock":
		e.renderToggleContainer(c, blk, props, depth, false)
	case "bulletList":
		e.renderListBlock(c, blk, props, depth, "bullet")
	case "orderedList":
		e.renderListBlock(c, blk, props, depth, "ordered")
	case "taskList":
		e.renderListBlock(c, blk, props, depth, "task")
	case "blockquote":
		e.renderBlockquote(c, blk, props, depth)
	case "callout":
		e.renderCallout(c, blk, props, depth)
	case "codeBlock":
		e.renderCodeBlock(c, blk, props)
	case "horizontalRule":
		e.renderHorizontalRule(c, blk)
	case "blockMath":
		e.renderBlockMath(c, blk, props)
	case "table":
		e.renderTable(c, blk, props, depth)
	case "moteImage":
		e.renderImageBlock(c, blk, props)
	case "moteAttachment":
		e.renderAttachmentBlock(c, blk, props)
	case "moteWhiteboard":
		e.renderWhiteboardBlock(c, blk, props)
	case "moteCollection":
		e.renderCollectionBlock(c, blk, props)
	case "columnList":
		e.renderColumnList(c, blk, props, depth)
	default:
		box := ui.Row(c).
			Background(design.ColorMuted()).
			Border(1, design.ColorBorder()).
			Radius(design.GeoOf().MenuRowR).
			Padding(6, 10).
			Gap(6).
			AlignItems(ui.Center)
		box.Children(func() {
			ui.Text(c, "Unsupported block").Font(theme.UIFamily()).FontSize(11.5).TextColor(design.ColorMutedForeground())
			ui.Text(c, blk.Type).Font(theme.MonoFamily()).FontSize(11.5).TextColor(design.ColorForeground())
		})
	}
}

// --- RichText Block Renderer (Paragraph / Heading / Toggle Summary) ---

func (e *BlockEditor) getOrSyncRichState(blk *BlockNode) *blockRichState {
	dark := theme.Dark()
	st, ok := e.richStates[blk.ID]
	if !ok {
		st = newBlockRichState(blk.Inlines)
		e.richStates[blk.ID] = st
		return st
	}
	if st.darkCached != dark {
		anchor, caret := st.doc.Selection()
		reg := newInlineRegistry()
		txt := InlinesToRichText(blk.Inlines, reg)
		st.reg = reg
		st.doc.SetText(txt)
		st.doc.SetSelection(anchor, caret)
		st.syncedVer = st.doc.Version()
		st.darkCached = dark
		st.spansVersion++
	}
	return st
}

func (e *BlockEditor) resetAllRichStates() {
	clear(e.richStates)
	clear(e.codeStates)
}

func (e *BlockEditor) renderRichTextBlock(
	c *ui.Context,
	blk *BlockNode,
	props contracts.BlockEditorProps,
	placeholder string,
	headingLevel int,
	checkedStrike bool,
) {
	e.renderRichTextBlockWithPad(c, blk, props, placeholder, headingLevel, checkedStrike, false)
}

func (e *BlockEditor) renderRichTextBlockWithPad(
	c *ui.Context,
	blk *BlockNode,
	props contracts.BlockEditorProps,
	placeholder string,
	headingLevel int,
	checkedStrike bool,
	tightVertical bool,
) {
	st := e.getOrSyncRichState(blk)
	metrics := contracts.MetricsFor(props.Typography)

	fontSize := metrics.BodySize
	fontWeight := 400
	lineHeight := metrics.LineHeight
	topPad := float32(2)
	bottomPad := float32(2)
	switch headingLevel {
	case 1:
		fontSize = metrics.H1Size
		fontWeight = int(metrics.HeadingWeight)
		lineHeight = 1.32
		topPad = 14
		bottomPad = 4
	case 2:
		fontSize = metrics.H2Size
		fontWeight = int(metrics.HeadingWeight)
		lineHeight = 1.35
		topPad = 12
		bottomPad = 3
	case 3:
		fontSize = metrics.H3Size
		fontWeight = int(metrics.HeadingWeight)
		lineHeight = 1.38
		topPad = 8
		bottomPad = 2
	case 4:
		fontSize = metrics.H4Size
		fontWeight = int(metrics.HeadingWeight)
		lineHeight = 1.4
		topPad = 6
		bottomPad = 2
	case 5, 6:
		hm := theme.HeadingMetrics(headingLevel)
		fontSize = hm.Size
		fontWeight = theme.HeadingWeight(headingLevel)
		lineHeight = 1.44
		topPad = 4
		bottomPad = 2
	}
	if props.Compact {
		topPad *= 0.5
		bottomPad *= 0.5
	}
	if tightVertical {
		topPad = 2
		bottomPad = 2
	}

	textCol := theme.Text()
	if checkedStrike {
		textCol = theme.TodoDone()
	}

	rtTheme := &richtext.Theme{
		Text:           textCol,
		Muted:          theme.TextPlaceholder(),
		Link:           theme.Link(),
		Caret:          theme.Caret(),
		Selection:      theme.Selection(),
		CodeFont:       theme.MonoFamily(),
		CodeSize:       0.90,
		Code:           theme.CodeText(),
		CodeBackground: theme.CodeChip(),
		QuoteBar:       theme.QuoteBar(),
		QuoteText:      theme.TextCaption(),
	}

	blockMatches := e.matchesForBlock(blk.ID)
	spansVer := e.findVersion*100000 + e.find.Current + 1

	opts := richtext.EditorOptions{
		Label:        blk.Type,
		Placeholder:  placeholder,
		ReadOnly:     props.ReadOnly,
		NoMarkdown:   true,
		NoScrollbar:  true,
		Font:         ui.Font{Family: theme.UIFamily(), Size: fontSize, Weight: fontWeight, LineHeight: lineHeight},
		Theme:        rtTheme,
		SpansVersion: spansVer,
		TagStyle: func(tag string, s *ui.Span) {
			StyleNoteLinkSpan(tag, s)
		},
		Spans: func(paraIdx int, _ richtext.ParagraphStyle, spans []ui.Span) []ui.Span {
			// Note: checkedStrike uses an optically centered DrawOver line instead of
			// spans[i].Strikethrough, because native baseline strikethrough sits too low on CJK glyphs.
			if len(blockMatches) == 0 {
				return spans
			}
			paraStart := 0
			idx := 0
			for start := range st.doc.Text().Paragraphs() {
				if idx == paraIdx {
					paraStart = start
					break
				}
				idx++
			}
			return HighlightSpansForMatches(spans, paraStart, blockMatches, e.find.Current)
		},
		OnLink: func(rawURL string) {
			if strings.HasPrefix(rawURL, noteLinkScheme) {
				key := strings.TrimPrefix(rawURL, noteLinkScheme)
				if nl, ok := st.reg.noteLinks[key]; ok && e.deps.OnOpenNoteLink != nil {
					e.clearNoteLinkHover()
					e.deps.OnOpenNoteLink(
						attrStr(nl.Attrs, "targetId"),
						attrStr(nl.Attrs, "label"),
						attrStr(nl.Attrs, "heading"),
					)
				}
				return
			}
			if strings.HasPrefix(rawURL, inlineMathScheme) {
				key := strings.TrimPrefix(rawURL, inlineMathScheme)
				if im, ok := st.reg.inlineMaths[key]; ok {
					e.openInlineMathPopover(blk.ID, key, attrStr(im.Attrs, "latex"))
				}
				return
			}
			if ui.SafeToOpen(rawURL) {
				c.Services().OpenURL(rawURL)
			}
		},
		OnLinkCommand: func() {
			if !props.ReadOnly {
				e.toolbarDropdown = tbDropLink
				e.linkInputBlock = blk.ID
				e.linkInputText = st.doc.Formatting().Link
			}
		},
		OnKey: func(key ui.Key, mods ui.Modifiers) bool {
			return e.handleRichBlockKey(blk, st, key, mods, props)
		},
		OnCommand: func(name string) bool {
			return e.handleRichBlockCommand(c, blk, st, name, props)
		},
	}

	wrap := ui.Column(c).Padding(topPad, 0, bottomPad, 0).Gap(4)
	wrap.Children(func() {
		ed := richtext.EditorBase(c.Key("rt-"+blk.ID), st.doc, opts)
		minH := max(22, fontSize*lineHeight+4)
		if h, ok := st.doc.ContentHeight(); ok && h > 0 {
			ed.Height(max(minH, h+4))
		} else {
			ed.MinHeight(minH)
		}

		if e.requestFocusBlockID == blk.ID {
			ed.Focus()
			e.focusedBlockID = blk.ID
			e.requestFocusBlockID = ""
		}

		if ed.Focused() {
			if e.selectedBlockID != "" {
				e.selectedBlockID = ""
			}
			if e.focusedBlockID != "" && e.focusedBlockID != blk.ID {
				if e.slashMenu.open && e.slashMenu.blockID != blk.ID {
					e.slashMenu.open = false
				}
				if e.linkMenu.open && e.linkMenu.blockID != blk.ID {
					e.linkMenu.open = false
				}
			}
			e.focusedBlockID = blk.ID
			if b := ed.Bounds(); b.W > 0 || b.H > 0 {
				e.focusedAnchorBounds = b
			}
			if r, ok := st.doc.CaretRect(); ok {
				e.focusedCaretRect = r
			}
			e.anyEditorFocused = true
		} else if e.focusedBlockID == blk.ID {
			if b := ed.Bounds(); b.W > 0 || b.H > 0 {
				e.focusedAnchorBounds = b
			}
		}

		if ed.Changed() || st.doc.Version() != st.syncedVer {
			e.syncRichDocToAST(blk, st, props)
		}

		hasLinks := hasAnyNoteLink(blk.Inlines)
		if hasLinks || checkedStrike {
			drawFont := opts.Font
			plainForStrike := ""
			if checkedStrike {
				plainForStrike = st.doc.Text().String()
			}
			strikeCol := design.Alpha(theme.TodoDone(), 0.85)
			ed.DrawOver(func(pt *ui.Painter, r ui.Rect) {
				if checkedStrike && strings.TrimSpace(plainForStrike) != "" {
					for _, lr := range computeTodoStrikeLines(plainForStrike, drawFont, r.W) {
						pt.Fill(ui.Rect{
							X: r.X + lr.X,
							Y: r.Y + lr.Y,
							W: lr.W,
							H: lr.H,
						}, strikeCol, 0.5)
					}
				}
				if hasLinks {
					e.drawInlineNoteLinkIcons(pt, r, st, drawFont)
				}
			})
		}

		if hasResolvedNoteLink(blk.Inlines) {
			e.trackInlineNoteLinkHover(c, blk, st, ed, opts.Font)
		}
	})
}

func (e *BlockEditor) syncRichDocToAST(blk *BlockNode, st *blockRichState, props contracts.BlockEditorProps) {
	before := e.doc.Clone()
	anchor, caret := st.doc.Selection()
	newInlines := RichTextToInlines(st.doc.Text(), st.reg)

	// 1. Check inline math shortcut ($...$)
	if converted, didMath := ConvertInlineMathShortcut(newInlines); didMath {
		blk.Inlines = converted
		e.history.Push(before, blk.ID, anchor, caret, "", e.now())
		e.rebuildRichStateFromAST(blk, -1)
		e.emitChange(props)
		return
	}

	blk.Inlines = newInlines
	st.syncedVer = st.doc.Version()

	// 2. Check instant Markdown block shortcuts when editing a paragraph
	if blk.Type == "paragraph" && len(blk.Inlines) > 0 {
		plain := InlinesPlainText(blk.Inlines)
		if !strings.Contains(plain, "\n") {
			if sc := DetectMarkdownBlockShortcut(plain); sc.Matched {
				e.history.Push(before, blk.ID, anchor, caret, "", e.now())
				e.applyMarkdownShortcut(blk, sc, props)
				return
			}
		}
	}

	// 3. Push coalesced typing undo entry
	e.history.Push(before, blk.ID, anchor, caret, "type:"+blk.ID, e.now())
	e.emitChange(props)

	// 4. Detect "/", "[[", "@" completion triggers at caret
	e.updateInlineMenuTrigger(blk, st)
}

func (e *BlockEditor) applyMarkdownShortcut(blk *BlockNode, sc MarkdownShortcutResult, props contracts.BlockEditorProps) {
	loc, ok := e.doc.FindBlock(blk.ID)
	if !ok || loc.List == nil {
		return
	}
	var next *BlockNode
	focusID := ""
	switch sc.TargetKind {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		lvl := int(sc.TargetKind[1] - '0')
		next = NewHeadingBlock(lvl, sc.Remaining)
		focusID = next.ID
	case "toggleH1", "toggleH2", "toggleH3", "toggleH4":
		lvl := int(sc.TargetKind[7] - '0')
		next = NewToggleHeadingBlock(lvl, sc.Remaining, true)
		if sum, _ := next.ToggleParts(); sum != nil {
			focusID = sum.ID
		}
	case "blockquote":
		next = NewBlockquoteBlock(sc.Remaining)
		focusID = next.Children[0].ID
	case "bulletList":
		next = NewBulletListBlock(sc.Remaining)
		focusID = next.Children[0].Children[0].ID
	case "orderedList":
		next = NewOrderedListBlock(sc.StartNum, sc.Remaining)
		focusID = next.Children[0].Children[0].ID
	case "taskList":
		next = NewTaskListBlock(sc.Checked, sc.Remaining)
		focusID = next.Children[0].Children[0].ID
	case "codeBlock":
		next = NewCodeBlock(sc.Language, "")
		focusID = next.ID
	case "horizontalRule":
		hr := NewHorizontalRuleBlock()
		after := NewParagraphBlock("")
		e.doc.ReplaceBlock(blk.ID, hr, after)
		delete(e.richStates, blk.ID)
		e.requestFocusBlockID = after.ID
		e.closeInlineMenus()
		e.emitChange(props)
		return
	case "blockMath":
		next = NewBlockMathBlock("")
		focusID = next.ID
		e.mathEditBlockID = next.ID
		e.mathEditLatex = ""
		e.mathEditAnchorRect = e.focusedAnchorBounds
	default:
		return
	}
	delete(e.richStates, blk.ID)
	(*loc.List)[loc.Index] = next
	if focusID != "" {
		e.requestFocusBlockID = focusID
	}
	e.closeInlineMenus()
	e.emitChange(props)
}

func (e *BlockEditor) rebuildRichStateFromAST(blk *BlockNode, caretAt int) {
	reg := newInlineRegistry()
	txt := InlinesToRichText(blk.Inlines, reg)
	st, ok := e.richStates[blk.ID]
	if !ok {
		st = &blockRichState{doc: richtext.NewDocument(txt), reg: reg, darkCached: theme.Dark()}
		e.richStates[blk.ID] = st
	} else {
		st.reg = reg
		st.doc.SetText(txt)
		st.darkCached = theme.Dark()
	}
	if caretAt >= 0 {
		pos := min(caretAt, txt.Len())
		st.doc.SetSelection(pos, pos)
	}
	st.syncedVer = st.doc.Version()
}

func (e *BlockEditor) handleRichBlockKey(blk *BlockNode, st *blockRichState, key ui.Key, mods ui.Modifiers, props contracts.BlockEditorProps) bool {
	if e.slashMenu.open && e.slashMenu.blockID == blk.ID {
		if e.handleSlashMenuKey(key, props) {
			return true
		}
	}
	if e.linkMenu.open && e.linkMenu.blockID == blk.ID {
		if e.handleNoteLinkMenuKey(key, props) {
			return true
		}
	}

	if mods == ui.Cmd && key == ui.KeyF {
		e.OpenFindReplace(false)
		return true
	}
	if mods == (ui.Cmd|ui.Alt) && key == ui.KeyF {
		e.OpenFindReplace(true)
		return true
	}
	if mods == ui.Cmd && key == ui.KeyZ {
		e.Undo()
		return true
	}
	if mods == (ui.Cmd|ui.Shift) && key == ui.KeyZ {
		e.Redo()
		return true
	}
	if mods == ui.Cmd && key == ui.KeyEnter && props.OnSubmitShortcut != nil {
		props.OnSubmitShortcut()
		return true
	}
	if key == ui.KeyEscape {
		if e.dismissOverlays() {
			return true
		}
		if props.OnEscape != nil {
			props.OnEscape()
			return true
		}
		return false
	}

	if props.ReadOnly {
		return false
	}

	if key == ui.KeyEnter && mods == 0 {
		e.splitRichBlockAtCaret(blk, st, props)
		return true
	}

	if key == ui.KeyBackspace && mods == 0 {
		if e.selectedBlockID != "" {
			return e.deleteSelectedBlock(props)
		}
		a, z := st.doc.Selection()
		if a == 0 && z == 0 {
			return e.handleBackspaceAtStart(blk, props)
		}
	}

	if key == ui.KeyDelete && mods == 0 {
		if e.selectedBlockID != "" {
			return e.deleteSelectedBlock(props)
		}
		a, z := st.doc.Selection()
		end := st.doc.Text().Len()
		if a == end && z == end {
			return e.handleDeleteAtEnd(blk, props)
		}
	}

	if (key == ui.KeyUp || key == ui.KeyDown) && mods == 0 {
		return e.handleUpDownCrossBlock(blk, st, key, props)
	}

	return false
}

func (e *BlockEditor) handleRichBlockCommand(c *ui.Context, blk *BlockNode, _ *blockRichState, name string, props contracts.BlockEditorProps) bool {
	switch name {
	case "undo":
		if !props.ReadOnly {
			e.Undo()
		}
		return true
	case "redo":
		if !props.ReadOnly {
			e.Redo()
		}
		return true
	case "paste":
		if props.ReadOnly {
			return true
		}
		svc := c.Services()
		data := svc.ReadClipboardData(transfer.PNG)
		if pngBytes, err := data.Read(transfer.PNG); err == nil && len(pngBytes) > 0 && e.deps.OnUploadBlob != nil {
			if uploaded, upErr := e.deps.OnUploadBlob("pasted-image.png", "image/png", pngBytes); upErr == nil && uploaded != nil {
				e.mutateStructural(props, func() bool {
					imgBlk := NewImageBlock(uploaded.SHA256, uploaded.Width, uploaded.Height, "")
					e.doc.InsertBlockAfter(blk.ID, imgBlk)
					return true
				})
				return true
			}
		}
		clipText := strings.TrimSpace(svc.ReadClipboard())
		if looksLikeExternalImageURL(clipText) && e.deps.OnFetchExternalImage != nil {
			if uploaded, err := e.deps.OnFetchExternalImage(clipText); err == nil && uploaded != nil {
				e.mutateStructural(props, func() bool {
					imgBlk := NewImageBlock(uploaded.SHA256, uploaded.Width, uploaded.Height, "")
					e.doc.InsertBlockAfter(blk.ID, imgBlk)
					return true
				})
				return true
			}
		}
		return false
	}
	return false
}

func looksLikeExternalImageURL(s string) bool {
	if strings.ContainsAny(s, " \t\n\r") {
		return false
	}
	low := strings.ToLower(s)
	if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
		return false
	}
	pathPart := low
	if q := strings.IndexByte(pathPart, '?'); q >= 0 {
		pathPart = pathPart[:q]
	}
	switch filepath.Ext(pathPart) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".avif":
		return true
	default:
		return false
	}
}

func (e *BlockEditor) splitRichBlockAtCaret(blk *BlockNode, st *blockRichState, props contracts.BlockEditorProps) {
	before := e.doc.Clone()
	a, z := st.doc.Selection()
	lo, hi := min(a, z), max(a, z)
	full := st.doc.Text()
	leftText := full.Slice(0, lo)
	rightText := full.Slice(hi, full.Len())

	leftInlines := RichTextToInlines(leftText, st.reg)
	rightInlines := RichTextToInlines(rightText, st.reg)

	if loc, ok := e.doc.FindBlock(blk.ID); ok && loc.Parent != nil {
		if loc.Parent.Type == "listItem" || loc.Parent.Type == "taskItem" {
			itemLoc, okItem := e.doc.FindBlock(loc.Parent.ID)
			if okItem && itemLoc.List != nil && itemLoc.Parent != nil {
				if full.Len() == 0 {
					e.history.Push(before, blk.ID, a, z, "", e.now())
					*itemLoc.List = slices.Delete(*itemLoc.List, itemLoc.Index, itemLoc.Index+1)
					newP := NewParagraphBlock("")
					if len(*itemLoc.List) == 0 {
						e.doc.ReplaceBlock(itemLoc.Parent.ID, newP)
					} else {
						e.doc.InsertBlockAfter(itemLoc.Parent.ID, newP)
					}
					delete(e.richStates, blk.ID)
					e.requestFocusBlockID = newP.ID
					e.emitChange(props)
					return
				}
				e.history.Push(before, blk.ID, a, z, "", e.now())
				blk.Inlines = leftInlines
				e.rebuildRichStateFromAST(blk, len([]rune(InlinesPlainText(leftInlines))))
				newP := &BlockNode{ID: nextBlockID(), Type: "paragraph", Inlines: rightInlines}
				newItem := &BlockNode{
					ID:       nextBlockID(),
					Type:     loc.Parent.Type,
					Children: []*BlockNode{newP},
				}
				if loc.Parent.Type == "taskItem" {
					newItem.Attrs = map[string]any{"checked": false}
				}
				*itemLoc.List = slices.Insert(*itemLoc.List, itemLoc.Index+1, newItem)
				e.requestFocusBlockID = newP.ID
				e.emitChange(props)
				return
			}
		}
	}

	e.history.Push(before, blk.ID, a, z, "", e.now())
	blk.Inlines = leftInlines
	e.rebuildRichStateFromAST(blk, lo)

	newP := &BlockNode{ID: nextBlockID(), Type: "paragraph", Inlines: rightInlines}
	e.doc.InsertBlockAfter(blk.ID, newP)
	e.requestFocusBlockID = newP.ID
	e.closeInlineMenus()
	e.emitChange(props)
}

// computeTodoStrikeLines returns optically centered strikethrough line rectangles (relative to
// the editor's top-left corner) for each rendered line of a completed todo item.
func computeTodoStrikeLines(text string, font ui.Font, width float32) []ui.Rect {
	if strings.TrimSpace(text) == "" || width <= 0 {
		return nil
	}
	tl := ui.ShapeText(text, font, width)
	if tl == nil {
		return nil
	}
	lines := tl.Lines()
	out := make([]ui.Rect, 0, len(lines))
	for _, line := range lines {
		if line.Rect.W <= 0 {
			continue
		}
		var y float32
		if line.Baseline > 0 && line.Ascent > 0 {
			// Optical center across CJK ideographs and Latin x-height/cap-height.
			y = line.Baseline - line.Ascent*0.34
		} else {
			y = line.Rect.Y + line.Rect.H*0.50
		}
		minY := line.Rect.Y + 1
		maxY := line.Rect.Y + line.Rect.H - 1
		if maxY > minY {
			if y < minY {
				y = minY
			}
			if y > maxY {
				y = maxY
			}
		}
		w := min(line.Rect.W, width)
		out = append(out, ui.Rect{X: line.Rect.X, Y: y, W: w, H: 1.15})
	}
	return out
}

func firstInlineBearingBlock(blk *BlockNode) *BlockNode {
	if blk == nil {
		return nil
	}
	if isInlineBearingBlock(blk.Type) {
		return blk
	}
	for _, ch := range blk.Children {
		if found := firstInlineBearingBlock(ch); found != nil {
			return found
		}
	}
	return nil
}

func lastInlineBearingBlock(blk *BlockNode) *BlockNode {
	if blk == nil {
		return nil
	}
	if isInlineBearingBlock(blk.Type) {
		return blk
	}
	for i := len(blk.Children) - 1; i >= 0; i-- {
		if found := lastInlineBearingBlock(blk.Children[i]); found != nil {
			return found
		}
	}
	return nil
}

func (e *BlockEditor) focusBlockWithCaret(blk *BlockNode, atEnd bool) {
	if blk == nil {
		return
	}
	target := blk
	if !isInlineBearingBlock(target.Type) {
		if atEnd {
			target = lastInlineBearingBlock(blk)
		} else {
			target = firstInlineBearingBlock(blk)
		}
	}
	if target == nil {
		if isNonTextSelectableBlock(blk.Type) {
			e.selectedBlockID = blk.ID
			e.invalidate()
		}
		return
	}
	st := e.getOrSyncRichState(target)
	pos := 0
	if atEnd {
		pos = st.doc.Text().Len()
	}
	st.doc.SetSelection(pos, pos)
	e.selectedBlockID = ""
	e.focusedBlockID = target.ID
	e.requestFocusBlockID = target.ID
	e.invalidate()
}

func (e *BlockEditor) deleteSelectedBlock(props contracts.BlockEditorProps) bool {
	if props.ReadOnly || e.selectedBlockID == "" || e.doc == nil {
		return false
	}
	loc, ok := e.doc.FindBlock(e.selectedBlockID)
	if !ok {
		e.selectedBlockID = ""
		return false
	}
	deletedID := loc.Block.ID
	deletedType := loc.Block.Type
	var nextID string
	changed := e.mutateStructural(props, func() bool {
		var delOK bool
		nextID, delOK = e.doc.DeleteBlock(deletedID)
		delete(e.richStates, deletedID)
		delete(e.codeStates, deletedID)
		return delOK
	})
	e.selectedBlockID = ""
	if !changed {
		return false
	}
	if nextID != "" {
		if nextLoc, found := e.doc.FindBlock(nextID); found {
			e.focusBlockWithCaret(nextLoc.Block, true)
		}
	}
	if e.deps.OnBlockDeleted != nil {
		e.deps.OnBlockDeleted(blockDisplayName(deletedType), func() {
			e.Undo()
		})
	}
	return true
}

func (e *BlockEditor) handleBackspaceAtStart(blk *BlockNode, props contracts.BlockEditorProps) bool {
	loc, ok := e.doc.FindBlock(blk.ID)
	if !ok || loc.List == nil {
		return false
	}
	// 1. Heading degrades to paragraph first.
	if blk.Type == "heading" {
		e.mutateStructural(props, func() bool {
			blk.Type = "paragraph"
			blk.Attrs = nil
			e.rebuildRichStateFromAST(blk, 0)
			e.requestFocusBlockID = blk.ID
			return true
		})
		return true
	}

	// 2. Inside listItem / taskItem: unwrap to paragraph or merge with previous sibling item.
	if loc.Parent != nil && (loc.Parent.Type == "listItem" || loc.Parent.Type == "taskItem") && loc.Index == 0 {
		itemLoc, okItem := e.doc.FindBlock(loc.Parent.ID)
		if okItem && itemLoc.List != nil && itemLoc.Parent != nil {
			listNode := itemLoc.Parent
			listLoc, okList := e.doc.FindBlock(listNode.ID)
			if okList && listLoc.List != nil {
				// Empty item OR first item in list: unwrap cleanly into a normal paragraph.
				if blk.IsEmptyParagraph() || itemLoc.Index == 0 {
					e.mutateStructural(props, func() bool {
						newP := &BlockNode{ID: blk.ID, Type: "paragraph", Inlines: cloneInlines(blk.Inlines)}
						items := *itemLoc.List
						idx := itemLoc.Index
						var replacements []*BlockNode
						if idx > 0 {
							beforeList := &BlockNode{
								ID:       nextBlockID(),
								Type:     listNode.Type,
								Attrs:    cloneAttrMap(listNode.Attrs),
								Children: slices.Clone(items[:idx]),
							}
							replacements = append(replacements, beforeList)
						}
						replacements = append(replacements, newP)
						if idx+1 < len(items) {
							afterList := &BlockNode{
								ID:       nextBlockID(),
								Type:     listNode.Type,
								Attrs:    cloneAttrMap(listNode.Attrs),
								Children: slices.Clone(items[idx+1:]),
							}
							replacements = append(replacements, afterList)
						}
						*listLoc.List = slices.Replace(*listLoc.List, listLoc.Index, listLoc.Index+1, replacements...)
						e.rebuildRichStateFromAST(newP, 0)
						e.focusedBlockID = newP.ID
						e.requestFocusBlockID = newP.ID
						return true
					})
					return true
				}
				// Non-empty non-first list item: merge into end of previous sibling item's paragraph.
				prevItem := (*itemLoc.List)[itemLoc.Index-1]
				if prevP := lastInlineBearingBlock(prevItem); prevP != nil {
					e.mutateStructural(props, func() bool {
						joinAt := utf8.RuneCountInString(InlinesPlainText(prevP.Inlines))
						prevP.Inlines = append(prevP.Inlines, blk.Inlines...)
						*itemLoc.List = slices.Delete(*itemLoc.List, itemLoc.Index, itemLoc.Index+1)
						delete(e.richStates, blk.ID)
						e.rebuildRichStateFromAST(prevP, joinAt)
						e.focusedBlockID = prevP.ID
						e.requestFocusBlockID = prevP.ID
						return true
					})
					return true
				}
			}
		}
	}

	// 3. Inside blockquote / callout at first child: unwrap container into normal paragraph.
	if loc.Parent != nil && (loc.Parent.Type == "blockquote" || loc.Parent.Type == "callout") && loc.Index == 0 {
		parentLoc, okParent := e.doc.FindBlock(loc.Parent.ID)
		if okParent && parentLoc.List != nil {
			e.mutateStructural(props, func() bool {
				newP := &BlockNode{ID: blk.ID, Type: "paragraph", Inlines: cloneInlines(blk.Inlines)}
				if len(*loc.List) <= 1 {
					*parentLoc.List = slices.Replace(*parentLoc.List, parentLoc.Index, parentLoc.Index+1, newP)
				} else {
					*loc.List = slices.Delete(*loc.List, 0, 1)
					*parentLoc.List = slices.Insert(*parentLoc.List, parentLoc.Index, newP)
				}
				e.rebuildRichStateFromAST(newP, 0)
				e.focusedBlockID = newP.ID
				e.requestFocusBlockID = newP.ID
				return true
			})
			return true
		}
	}

	// 4. Preceding sibling in the same list.
	if loc.Index > 0 {
		prev := (*loc.List)[loc.Index-1]
		if prev != nil {
			// Direct text block: merge or remove empty paragraph.
			if prev.Type == "paragraph" || prev.Type == "heading" {
				e.mutateStructural(props, func() bool {
					joinAt := utf8.RuneCountInString(InlinesPlainText(prev.Inlines))
					prev.Inlines = append(prev.Inlines, blk.Inlines...)
					*loc.List = slices.Delete(*loc.List, loc.Index, loc.Index+1)
					delete(e.richStates, blk.ID)
					e.rebuildRichStateFromAST(prev, joinAt)
					e.focusedBlockID = prev.ID
					e.requestFocusBlockID = prev.ID
					return true
				})
				return true
			}
			// Non-text selectable block (whiteboard, image, HR, math, attachment, code, table, collection):
			// First Backspace selects it; second Backspace deletes it (with Undo toast).
			if isNonTextSelectableBlock(prev.Type) {
				if e.selectedBlockID == prev.ID {
					return e.deleteSelectedBlock(props)
				}
				e.selectedBlockID = prev.ID
				e.invalidate()
				return true
			}
			// Container with trailing inline-bearing block (list, quote, callout, toggle):
			if prevTarget := lastInlineBearingBlock(prev); prevTarget != nil {
				e.mutateStructural(props, func() bool {
					joinAt := utf8.RuneCountInString(InlinesPlainText(prevTarget.Inlines))
					prevTarget.Inlines = append(prevTarget.Inlines, blk.Inlines...)
					*loc.List = slices.Delete(*loc.List, loc.Index, loc.Index+1)
					delete(e.richStates, blk.ID)
					e.rebuildRichStateFromAST(prevTarget, joinAt)
					e.focusedBlockID = prevTarget.ID
					e.requestFocusBlockID = prevTarget.ID
					return true
				})
				return true
			}
		}
	}

	// 5. At offset 0 of first top-level paragraph: BackspaceToTitle hook.
	if loc.Parent == nil && loc.Index == 0 && blk.Type == "paragraph" && e.onBackspaceAtDocStart != nil {
		e.onBackspaceAtDocStart()
		return true
	}
	return false
}

func (e *BlockEditor) handleDeleteAtEnd(blk *BlockNode, props contracts.BlockEditorProps) bool {
	loc, ok := e.doc.FindBlock(blk.ID)
	if !ok || loc.List == nil {
		return false
	}

	// 1. Inside listItem / taskItem: merge with next sibling listItem if present.
	if loc.Parent != nil && (loc.Parent.Type == "listItem" || loc.Parent.Type == "taskItem") && loc.Index == len(*loc.List)-1 {
		itemLoc, okItem := e.doc.FindBlock(loc.Parent.ID)
		if okItem && itemLoc.List != nil && itemLoc.Index+1 < len(*itemLoc.List) {
			nextItem := (*itemLoc.List)[itemLoc.Index+1]
			if nextP := firstInlineBearingBlock(nextItem); nextP != nil {
				e.mutateStructural(props, func() bool {
					joinAt := utf8.RuneCountInString(InlinesPlainText(blk.Inlines))
					blk.Inlines = append(blk.Inlines, nextP.Inlines...)
					*itemLoc.List = slices.Delete(*itemLoc.List, itemLoc.Index+1, itemLoc.Index+2)
					delete(e.richStates, nextP.ID)
					e.rebuildRichStateFromAST(blk, joinAt)
					e.focusedBlockID = blk.ID
					e.requestFocusBlockID = blk.ID
					return true
				})
				return true
			}
		}
	}

	// 2. Determine next sibling in loc.List (or walk up if at end of a container like list/blockquote/callout).
	targetList := loc.List
	nextIdx := loc.Index + 1
	if nextIdx >= len(*targetList) && loc.Parent != nil {
		cur := loc.Parent
		for cur != nil {
			pLoc, okP := e.doc.FindBlock(cur.ID)
			if !okP || pLoc.List == nil {
				break
			}
			if pLoc.Index+1 < len(*pLoc.List) {
				targetList = pLoc.List
				nextIdx = pLoc.Index + 1
				break
			}
			cur = pLoc.Parent
		}
	}
	if nextIdx >= len(*targetList) {
		return false
	}

	next := (*targetList)[nextIdx]
	if next == nil {
		return false
	}
	if next.Type == "paragraph" || next.Type == "heading" {
		e.mutateStructural(props, func() bool {
			joinAt := utf8.RuneCountInString(InlinesPlainText(blk.Inlines))
			blk.Inlines = append(blk.Inlines, next.Inlines...)
			*targetList = slices.Delete(*targetList, nextIdx, nextIdx+1)
			delete(e.richStates, next.ID)
			e.rebuildRichStateFromAST(blk, joinAt)
			e.focusedBlockID = blk.ID
			e.requestFocusBlockID = blk.ID
			return true
		})
		return true
	}
	if isNonTextSelectableBlock(next.Type) {
		if e.selectedBlockID == next.ID {
			return e.deleteSelectedBlock(props)
		}
		e.selectedBlockID = next.ID
		e.invalidate()
		return true
	}
	if nextTarget := firstInlineBearingBlock(next); nextTarget != nil {
		e.mutateStructural(props, func() bool {
			joinAt := utf8.RuneCountInString(InlinesPlainText(blk.Inlines))
			blk.Inlines = append(blk.Inlines, nextTarget.Inlines...)
			// Remove the consumed block (and empty ancestor listItem/list if needed).
			if nextLoc, found := e.doc.FindBlock(nextTarget.ID); found && nextLoc.List != nil {
				if nextLoc.Parent != nil && (nextLoc.Parent.Type == "listItem" || nextLoc.Parent.Type == "taskItem") && len(*nextLoc.List) <= 1 {
					if itemLoc, okI := e.doc.FindBlock(nextLoc.Parent.ID); okI && itemLoc.List != nil {
						*itemLoc.List = slices.Delete(*itemLoc.List, itemLoc.Index, itemLoc.Index+1)
						if len(*itemLoc.List) == 0 && itemLoc.Parent != nil {
							e.doc.DeleteBlock(itemLoc.Parent.ID)
						}
					}
				} else {
					*nextLoc.List = slices.Delete(*nextLoc.List, nextLoc.Index, nextLoc.Index+1)
					if len(*nextLoc.List) == 0 && nextLoc.Parent != nil {
						e.doc.DeleteBlock(nextLoc.Parent.ID)
					}
				}
			}
			delete(e.richStates, nextTarget.ID)
			e.rebuildRichStateFromAST(blk, joinAt)
			e.focusedBlockID = blk.ID
			e.requestFocusBlockID = blk.ID
			return true
		})
		return true
	}
	return false
}

func collectFocusableBlocks(blocks []*BlockNode, out *[]*BlockNode) {
	for _, b := range blocks {
		if b == nil {
			continue
		}
		if isInlineBearingBlock(b.Type) {
			*out = append(*out, b)
			continue
		}
		if (b.Type == "toggleHeading" || b.Type == "toggleBlock") && !b.IsToggleOpen() {
			if sum, _ := b.ToggleParts(); sum != nil {
				*out = append(*out, sum)
			}
			continue
		}
		if len(b.Children) > 0 {
			collectFocusableBlocks(b.Children, out)
		}
	}
}

func (e *BlockEditor) handleUpDownCrossBlock(blk *BlockNode, st *blockRichState, key ui.Key, props contracts.BlockEditorProps) bool {
	a, z := st.doc.Selection()
	if a != z {
		return false
	}
	plain := st.doc.Text().String()
	total := st.doc.Text().Len()
	onBoundary := false

	// Check visual lines when we have layout width, otherwise fall back to newline/offset boundary.
	metrics := contracts.MetricsFor(props.Typography)
	font := ui.Font{Family: theme.UIFamily(), Size: metrics.BodySize, LineHeight: metrics.LineHeight}
	if key == ui.KeyUp {
		if a == 0 {
			onBoundary = true
		} else if e.focusedAnchorBounds.W > 16 {
			tl := ui.ShapeText(plain, font, e.focusedAnchorBounds.W)
			if tl != nil {
				lines := tl.Lines()
				if len(lines) <= 1 || a <= lines[0].End {
					onBoundary = true
				}
			}
		} else if !strings.ContainsRune(plain[:min(len(plain), runeOffsetToByteOffset(plain, a))], '\n') {
			onBoundary = true
		}
	} else if key == ui.KeyDown {
		if a >= total {
			onBoundary = true
		} else if e.focusedAnchorBounds.W > 16 {
			tl := ui.ShapeText(plain, font, e.focusedAnchorBounds.W)
			if tl != nil {
				lines := tl.Lines()
				if len(lines) <= 1 || a >= lines[len(lines)-1].Start {
					onBoundary = true
				}
			}
		} else if !strings.ContainsRune(plain[min(len(plain), runeOffsetToByteOffset(plain, a)):], '\n') {
			onBoundary = true
		}
	}
	if !onBoundary {
		return false
	}

	var focusables []*BlockNode
	collectFocusableBlocks(e.doc.Blocks, &focusables)
	idx := -1
	for i, fb := range focusables {
		if fb.ID == blk.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	if key == ui.KeyUp && idx > 0 {
		e.focusBlockWithCaret(focusables[idx-1], true)
		return true
	}
	if key == ui.KeyDown && idx+1 < len(focusables) {
		e.focusBlockWithCaret(focusables[idx+1], false)
		return true
	}
	return false
}

func runeOffsetToByteOffset(s string, runeOff int) int {
	if runeOff <= 0 {
		return 0
	}
	n := 0
	for i := range s {
		if n == runeOff {
			return i
		}
		n++
	}
	return len(s)
}

func cloneInlines(in []InlineNode) []InlineNode {
	if len(in) == 0 {
		return nil
	}
	out := make([]InlineNode, len(in))
	for i, n := range in {
		out[i] = n.Clone()
	}
	return out
}

// --- Toggle Heading & Toggle Block ---

func (e *BlockEditor) renderToggleContainer(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int, isHeading bool) {
	ensureToggleChildren(blk)
	summary, content := blk.ToggleParts()
	open := blk.IsToggleOpen()

	topPad := toggleHeadingTopPad(blk, isHeading, props.Compact)
	col := ui.Column(c).Gap(2).Padding(topPad, 0, 0, 0)
	col.Children(func() {
		var parts ui.CollapsibleParts
		header := ui.Row(c).AlignItems(ui.Center).Gap(6)
		header.Children(func() {
			parts = ui.CollapsibleBase(c, &open)
			trig := parts.Trigger.
				Size(24, 24).
				Radius(design.GeoOf().MenuRowR).
				Justify(ui.Center).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				FocusRing(false).
				KeepFocus()
			if trig.Hovered() {
				trig.Background(design.ColorAccent())
			}
			deg := 90 * parts.Progress()
			trig.Children(func() {
				ui.Box(c).Size(14, 14).Draw(func(pt *ui.Painter, r ui.Rect) {
					drawChevronTriangle(pt, r, deg, design.ColorMutedForeground())
				})
			})
			if trig.Changed() {
				nextOpen := open
				e.mutateStructural(props, func() bool {
					blk.SetToggleOpen(nextOpen)
					return true
				})
			}

			sumBox := ui.Column(c).Grow(1).Shrink(1).MinWidth(0)
			sumBox.Children(func() {
				lvl := 0
				ph := "Toggle"
				if isHeading {
					lvl = blk.HeadingLevel()
					ph = fmt.Sprintf("Toggle heading %d", lvl)
				}
				e.renderRichTextBlockWithPad(c, summary, props, ph, lvl, false, true)
			})
		})

		if panel := parts.Panel(func() {
			if content != nil {
				e.renderBlockList(c, &content.Children, props, depth+1)
			}
		}); panel != (ui.Element{}) {
			panel.Padding(2, 0, 4, 0).PaddingStart(10).
				BorderWidth(0, 0, 0, 1).BorderColor(design.ColorBorder()).MarginStart(11)
		}
	})
}

func toggleHeadingTopPad(blk *BlockNode, isHeading bool, compact bool) float32 {
	pad := float32(2)
	if isHeading {
		switch blk.HeadingLevel() {
		case 1:
			pad = 14
		case 2:
			pad = 12
		case 3:
			pad = 8
		default:
			pad = 6
		}
	}
	if compact {
		pad *= 0.5
	}
	return pad
}

func drawChevronTriangle(pt *ui.Painter, r ui.Rect, deg float32, col ui.Color) {
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	rad := float64(deg) * 3.141592653589793 / 180.0
	sinA := float32(sinApprox(rad))
	cosA := float32(cosApprox(rad))
	rot := func(x, y float32) (float32, float32) {
		return cx + x*cosA - y*sinA, cy + x*sinA + y*cosA
	}
	var path ui.Path
	x0, y0 := rot(-2.5, -4)
	x1, y1 := rot(3.5, 0)
	x2, y2 := rot(-2.5, 4)
	path.MoveTo(x0, y0).LineTo(x1, y1).LineTo(x2, y2).Close()
	pt.FillPath(&path, col)
}

func sinApprox(rad float64) float64 {
	const pi = 3.141592653589793
	for rad > pi {
		rad -= 2 * pi
	}
	for rad < -pi {
		rad += 2 * pi
	}
	x2 := rad * rad
	return rad * (1 - x2/6*(1-x2/20*(1-x2/42)))
}

func cosApprox(rad float64) float64 {
	const pi = 3.141592653589793
	return sinApprox(pi/2 - rad)
}

// --- Lists (Bullet / Ordered / Task using design.Checkbox) ---

func (e *BlockEditor) renderListBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int, kind string) {
	start := blk.AttrInt("start", 1)
	col := ui.Column(c).Gap(6).PaddingStart(4)
	col.Children(func() {
		for idx, item := range blk.Children {
			if item == nil {
				continue
			}
			c.Key(item.ID)
			checked := kind == "task" && item.AttrBool("checked", false)
			row := ui.Row(c).AlignItems(ui.Start).Gap(8)
			if kind == "task" {
				row.Radius(6).Padding(1, 4)
				if row.Hovered() {
					row.Background(theme.BlockBgArea())
				}
			}
			row.Children(func() {
				switch kind {
				case "bullet":
					ui.Box(c).Width(18).Height(24).Shrink(0).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
						switch depth % 3 {
						case 0:
							ui.Box(c).Size(5, 5).Radius(3).Background(theme.Text())
						case 1:
							ui.Box(c).Size(5, 5).Radius(3).Border(1, theme.Text())
						default:
							ui.Box(c).Size(4.5, 4.5).Radius(1).Background(theme.Text())
						}
					})
				case "ordered":
					ui.Text(c, fmt.Sprintf("%d.", start+idx)).
						Font(theme.UIFamily()).
						FontSize(14).
						TextColor(theme.TextCaption()).
						MinWidth(20).
						Padding(3, 0, 0, 0).
						SingleLine()
				case "task":
					it := item
					nextVal := !checked
					cbBox := ui.Box(c).Padding(5, 0, 0, 0).Shrink(0)
					cbBox.Children(func() {
						cb := design.Checkbox(
							c,
							checked,
							design.WithCheckboxID("task-cb-"+it.ID),
							design.WithSurfaceStyle(),
							design.WithCheckboxDisabled(props.ReadOnly),
							design.WithCheckboxOnClick(func() {
								if props.ReadOnly {
									return
								}
								e.mutateStructural(props, func() bool {
									it.SetAttr("checked", nextVal)
									return true
								})
							}),
						)
						cb.KeepFocus()
					})
				}

				contentCol := ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2)
				contentCol.Children(func() {
					if len(item.Children) == 0 {
						item.Children = []*BlockNode{NewParagraphBlock("")}
					}
					for cIdx, child := range item.Children {
						if child == nil {
							continue
						}
						c.Key(child.ID)
						if cIdx == 0 && child.Type == "paragraph" {
							e.renderRichTextBlock(c, child, props, "", 0, checked)
						} else {
							e.renderBlockContent(c, child, props, depth+1)
						}
					}
				})
			})
		}
	})
}

// --- Blockquote & Callout (theme.QuoteBar, theme.CalloutBg / theme.CalloutBorder) ---

func (e *BlockEditor) renderBlockquote(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int) {
	box := ui.Column(c).
		BorderWidth(0, 0, 0, 3).
		BorderColor(theme.QuoteBar()).
		PaddingStart(14).
		PaddingY(3)
	box.Children(func() {
		if len(blk.Children) == 0 {
			blk.Children = []*BlockNode{NewParagraphBlock("")}
		}
		e.renderBlockList(c, &blk.Children, props, depth+1)
	})
}

func resolveCalloutColors(blk *BlockNode) (bg, border ui.Color, hue string) {
	variant := normalizeCalloutVariant(blk.AttrString("variant"))
	hue = strings.TrimSpace(blk.AttrString("hue"))
	if hue == "" {
		hue = calloutHueForVariant(variant)
	}
	var okBg, okBd bool
	bg, okBg = theme.CalloutBg("light-" + hue)
	if !okBg {
		bg, _ = theme.CalloutBg("light-orange")
	}
	border, okBd = theme.CalloutBorder(hue)
	if !okBd {
		border, _ = theme.CalloutBorder("orange")
	}
	return bg, border, hue
}

func (e *BlockEditor) renderCallout(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int) {
	variant := normalizeCalloutVariant(blk.AttrString("variant"))
	emoji := blk.AttrString("emoji")
	if emoji == "" {
		emoji = defaultCalloutEmoji(variant)
	}
	bgCol, borderCol, _ := resolveCalloutColors(blk)

	card := ui.Row(c).
		Background(bgCol).
		Border(1, design.Alpha(borderCol, 0.55)).
		Radius(design.GeoOf().MenuRowR).
		Padding(10, 14).
		Gap(10).
		AlignItems(ui.Start)

	card.Children(func() {
		var emojiRect ui.Rect
		emojiBtn := design.GhostButton("callout-emoji-"+blk.ID).
			Size(design.ButtonXs).
			Width(26).
			Height(26).
			PaddingX(0).
			Selected(e.calloutMenuID == blk.ID).
			Disabled(props.ReadOnly).
			KeepFocus().
			Child(func(c *ui.Context) {
				ui.Text(c, emoji).FontSize(16).SingleLine()
			}).
			OnClick(func() {
				if e.calloutMenuID == blk.ID {
					e.calloutMenuID = ""
				} else {
					e.blockMenuID = ""
					e.codeLangMenuID = ""
					e.tableMenuID = ""
					e.calloutMenuID = blk.ID
					e.calloutMenuAnchorRect = emojiRect
				}
				e.invalidate()
			}).
			Render(c)

		emojiRect = emojiBtn.Bounds()
		if e.calloutMenuID == blk.ID && (emojiRect.W > 0 || emojiRect.H > 0) {
			e.calloutMenuAnchorRect = emojiRect
		}

		body := ui.Column(c).Grow(1).Shrink(1).MinWidth(0)
		body.Children(func() {
			if len(blk.Children) == 0 {
				blk.Children = []*BlockNode{NewParagraphBlock("")}
			}
			e.renderBlockList(c, &blk.Children, props, depth+1)
		})
	})
}

func (e *BlockEditor) renderCalloutPopoverOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if e.calloutMenuID == "" || props.ReadOnly {
		return
	}
	loc, ok := e.doc.FindBlock(e.calloutMenuID)
	if !ok || loc.Block.Type != "callout" {
		e.calloutMenuID = ""
		return
	}
	blk := loc.Block
	variant := normalizeCalloutVariant(blk.AttrString("variant"))
	_, _, curHue := resolveCalloutColors(blk)

	anchor := e.calloutMenuAnchorRect
	if anchor.W == 0 && anchor.H == 0 {
		anchor = ui.Rect{X: 80, Y: 140, W: 26, H: 26}
	}

	ui.Overlay(c, func() {
		left, top, _, _ := placePopover(c, anchor, design.AlignStart, 252, 168, 220)
		pop := design.NewPopover("callout-menu").
			Width(252).
			OnClickOutside(func() {
				e.calloutMenuID = ""
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).Padding(10, 12).Gap(10).Children(func() {
					// Variant presets
					ui.Row(c).Gap(4).Children(func() {
						for _, vm := range calloutVariantMeta {
							v := vm
							design.GhostButton("co-var-"+v.Key).
								Size(design.ButtonXs).
								Label(v.Label).
								Selected(v.Key == variant && blk.AttrString("hue") == "").
								KeepFocus().
								OnClick(func() {
									e.mutateStructural(props, func() bool {
										blk.SetAttr("variant", v.Key)
										blk.SetAttr("hue", v.Hue)
										blk.SetAttr("emoji", defaultCalloutEmoji(v.Key))
										return true
									})
									e.calloutMenuID = ""
								}).
								Render(c)
						}
					})

					// Hue swatches (design.Swatch)
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						for _, h := range theme.Hues {
							hueName := h
							fill, _ := theme.CalloutBg("light-" + hueName)
							design.Swatch(c, "co-hue-"+hueName, fill, 22, curHue == hueName, func() {
								e.mutateStructural(props, func() bool {
									blk.SetAttr("hue", hueName)
									return true
								})
								e.calloutMenuID = ""
							}, nil).KeepFocus()
						}
					})

					design.Separator(c)

					// Quick emoji picker
					ui.Row(c).Gap(2).Wrap().Children(func() {
						for i, em := range calloutQuickEmojis {
							nextEm := em
							design.GhostButton("co-em-"+itoa(i)).
								Size(design.ButtonXs).
								Width(26).
								Height(26).
								PaddingX(0).
								KeepFocus().
								Child(func(c *ui.Context) {
									ui.Text(c, nextEm).FontSize(14).SingleLine()
								}).
								OnClick(func() {
									e.mutateStructural(props, func() bool {
										blk.SetAttr("emoji", nextEm)
										return true
									})
									e.calloutMenuID = ""
								}).
								Render(c)
						}
					})
				})
			})
		pop.Absolute().Left(left).Top(top).KeepFocus()
	})
}

// --- Code Block & Mermaid Tri-Mode (theme.CodeBg / theme.CodeBorder + design.Popover + design.GhostButton) ---

func quietCodeTheme() *mygoeditor.Theme {
	ct := &mygoeditor.Theme{Background: theme.CodeBg(), Text: theme.Text()}
	set := func(k mygoeditor.TokenKind, col ui.Color) { ct.Tokens[k] = mygoeditor.TokenStyle{Color: col} }

	blue := themeHueOrText("blue")
	green := themeHueOrText("green")
	orange := themeHueOrText("orange")
	purple := themeHueOrText("purple")
	red := themeHueOrText("red")
	yellow := themeHueOrText("yellow")

	for _, k := range []mygoeditor.TokenKind{mygoeditor.TokenText, mygoeditor.TokenVariable, mygoeditor.TokenEscape} {
		set(k, theme.Text())
	}
	for _, k := range []mygoeditor.TokenKind{mygoeditor.TokenKeyword, mygoeditor.TokenOperator, mygoeditor.TokenPunctuation, mygoeditor.TokenConstant, mygoeditor.TokenHeading} {
		set(k, blue)
	}
	for _, k := range []mygoeditor.TokenKind{mygoeditor.TokenString, mygoeditor.TokenRegexp, mygoeditor.TokenInserted, mygoeditor.TokenCode} {
		set(k, green)
	}
	for _, k := range []mygoeditor.TokenKind{mygoeditor.TokenProperty, mygoeditor.TokenNumber, mygoeditor.TokenTag, mygoeditor.TokenLink, mygoeditor.TokenDeleted} {
		set(k, orange)
	}
	set(mygoeditor.TokenType, yellow)
	set(mygoeditor.TokenFunction, blue)
	set(mygoeditor.TokenAttribute, purple)
	set(mygoeditor.TokenMeta, theme.TextCaption())
	set(mygoeditor.TokenInvalid, red)
	ct.Tokens[mygoeditor.TokenComment] = mygoeditor.TokenStyle{Color: theme.TextCaption(), Italic: true}
	return ct
}

func codeLanguageName(lang string) string {
	norm := tiptap.NormalizeCodeLanguage(lang)
	for _, opt := range supportedCodeLanguages {
		if opt.Value == norm {
			return opt.Label
		}
	}
	if l := mygoeditor.LanguageNamed(norm); l != nil {
		return l.Name
	}
	return "Plaintext"
}

func (e *BlockEditor) getOrSyncCodeState(blk *BlockNode, readOnly bool) *codeBlockState {
	lang := tiptap.NormalizeCodeLanguage(blk.AttrString("language"))
	src := blk.CodeText()
	st, ok := e.codeStates[blk.ID]
	if !ok {
		buf := mygoeditor.NewBuffer(src)
		if l := mygoeditor.LanguageNamed(lang); l != nil {
			buf.SetLanguage(l)
		}
		st = &codeBlockState{
			edState: &mygoeditor.State{
				Buffer:       buf,
				Font:         ui.Font{Family: theme.MonoFamily(), Size: 13},
				LineHeight:   1.55,
				SoftWrap:     true,
				FitContent:   true,
				NoScrollbars: true,
				NoFolding:    true,
				ReadOnly:     readOnly,
				LineNumbers:  mygoeditor.LineNumbersOff,
				Theme:        quietCodeTheme(),
				Placeholder:  "Write code…",
			},
			mermaidMode: 0,
			lastCode:    src,
			lastLang:    lang,
		}
		e.codeStates[blk.ID] = st
		return st
	}
	st.edState.ReadOnly = readOnly
	st.edState.Theme = quietCodeTheme()
	if st.lastLang != lang {
		st.edState.Buffer.SetLanguage(mygoeditor.LanguageNamed(lang))
		st.lastLang = lang
	}
	if src != st.lastCode && st.edState.Buffer.String() != src {
		st.edState.Buffer.Reset(src)
		st.lastCode = src
	}
	return st
}

func (e *BlockEditor) renderCodeBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps) {
	lang := tiptap.NormalizeCodeLanguage(blk.AttrString("language"))
	st := e.getOrSyncCodeState(blk, props.ReadOnly)
	isMermaid := lang == "mermaid"

	card := ui.Column(c).
		Background(theme.CodeBg()).
		Border(1, theme.CodeBorder()).
		Radius(design.GeoOf().MenuRowR).
		Clip()

	card.Children(func() {
		hdr := ui.Row(c).
			Background(theme.CodeGutter()).
			BorderWidth(0, 0, 1, 0).
			BorderColor(theme.CodeGutterLine()).
			Padding(5, 10).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(8)
		hdr.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				if props.ReadOnly {
					ui.Text(c, codeLanguageName(lang)).Font(theme.UIFamily()).FontSize(12).TextColor(theme.TextCaption())
				} else {
					var langRect ui.Rect
					btn := design.GhostButton("code-lang-"+blk.ID).
						Size(design.ButtonXs).
						Label(codeLanguageName(lang)).
						IconEnd("chevron-down").
						Selected(e.codeLangMenuID == blk.ID).
						KeepFocus().
						OnClick(func() {
							if e.codeLangMenuID == blk.ID {
								e.codeLangMenuID = ""
							} else {
								e.blockMenuID = ""
								e.calloutMenuID = ""
								e.tableMenuID = ""
								e.codeLangMenuID = blk.ID
								e.codeLangQuery = ""
								e.codeLangFocusSearch = true
								e.codeLangAnchorRect = langRect
							}
							e.invalidate()
						}).
						Render(c)
					langRect = btn.Bounds()
					if e.codeLangMenuID == blk.ID && (langRect.W > 0 || langRect.H > 0) {
						e.codeLangAnchorRect = langRect
					}
				}
			})

			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				if isMermaid {
					design.SegmentedOf(c, "mmd-mode-"+blk.ID, []string{"Split", "Preview", "Code"}, st.mermaidMode, func(idx int) {
						st.mermaidMode = idx
						e.invalidate()
					})
				}
				copied := c.Now().Before(st.copiedUntil)
				copyLabel := "Copy"
				copyIcon := "copy"
				if copied {
					copyLabel = "Copied"
					copyIcon = "check"
					c.After(st.copiedUntil.Sub(c.Now()))
				}
				design.GhostButton("code-copy-"+blk.ID).
					Size(design.ButtonXs).
					Icon(copyIcon).
					Label(copyLabel).
					KeepFocus().
					OnClick(func() {
						c.WriteClipboard(blk.CodeText())
						st.copiedUntil = c.Now().Add(1500 * time.Millisecond)
					}).
					Render(c)
			})
		})

		cardW := card.Bounds().W
		if cardW <= 0 {
			cardW = float32(max(460, props.PaperWidth-48))
		}
		renderCodeEditor := func() {
			ev := mygoeditor.View(c, st.edState).MinHeight(56)
			if e.requestFocusBlockID == blk.ID {
				ev.Focus()
				e.requestFocusBlockID = ""
			}
			if ev.Focused() {
				e.focusedBlockID = blk.ID
				e.anyEditorFocused = true
			}
			cur := st.edState.Buffer.String()
			if cur != st.lastCode {
				before := e.doc.Clone()
				st.lastCode = cur
				blk.SetCodeText(cur)
				e.history.Push(before, blk.ID, 0, 0, "code:"+blk.ID, e.now())
				e.emitChange(props)
			}
		}

		if isMermaid {
			renderer := e.activeRenderer(props)
			src := blk.CodeText()
			dark := theme.Dark()
			switch st.mermaidMode {
			case 0:
				ui.Row(c).AlignItems(ui.Stretch).Children(func() {
					ui.Column(c).Grow(1).Shrink(1).Basis(0).Padding(10).
						BorderWidth(0, 1, 0, 0).BorderColor(theme.CodeBorder()).
						Children(func() {
							renderCodeEditor()
						})
					ui.Column(c).Grow(1).Shrink(1).Basis(0).Padding(12).
						Background(design.ColorBackground()).AlignItems(ui.Center).Justify(ui.Center).
						Children(func() {
							renderer.RenderMermaid(c, src, max(180, cardW/2-28), dark)
						})
				})
			case 1:
				ui.Column(c).Padding(14).Background(design.ColorBackground()).AlignItems(ui.Center).Children(func() {
					renderer.RenderMermaid(c, src, max(240, cardW-28), dark)
				})
			default:
				ui.Column(c).Padding(10).Children(func() {
					renderCodeEditor()
				})
			}
		} else {
			ui.Column(c).Padding(10).Children(func() {
				renderCodeEditor()
			})
		}
	})
}

func (e *BlockEditor) renderCodeLangPopoverOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if e.codeLangMenuID == "" || props.ReadOnly {
		return
	}
	loc, ok := e.doc.FindBlock(e.codeLangMenuID)
	if !ok || loc.Block.Type != "codeBlock" {
		e.codeLangMenuID = ""
		return
	}
	blk := loc.Block
	curLang := tiptap.NormalizeCodeLanguage(blk.AttrString("language"))
	anchor := e.codeLangAnchorRect
	if anchor.W == 0 && anchor.H == 0 {
		anchor = ui.Rect{X: 80, Y: 140, W: 90, H: 24}
	}

	q := strings.ToLower(strings.TrimSpace(e.codeLangQuery))
	var filtered []codeLanguageOption
	for _, opt := range supportedCodeLanguages {
		if q == "" || strings.Contains(strings.ToLower(opt.Label), q) || strings.Contains(strings.ToLower(opt.Value), q) {
			filtered = append(filtered, opt)
		}
	}

	ui.Overlay(c, func() {
		left, top, fitH, _ := placePopover(c, anchor, design.AlignStart, 224, 300, 320)
		pop := design.NewPopover("code-lang-popover").
			Menu().
			Width(224).
			OnClickOutside(func() {
				e.codeLangMenuID = ""
				e.codeLangQuery = ""
			}).
			Render(c, func(c *ui.Context) {
				ui.Box(c).Padding(4, 6, 6, 6).Children(func() {
					design.NewField("code-lang-search").
						Size(design.FieldSm).
						LeadingIcon("search").
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("code-lang-search-input"), &e.codeLangQuery).
								Grow(1).MinWidth(0).
								Font(theme.UIFamily()).FontSize(design.GeoOf().Text).
								TextColor(design.ColorForeground()).
								Placeholder("Search languages…").PlaceholderColor(design.ColorPlaceholder()).
								CaretColor(theme.Caret()).SelectionColor(theme.Selection()).
								FocusRing(false)
							if e.codeLangFocusSearch {
								in.Focus()
								e.codeLangFocusSearch = false
							}
							if in.Shortcut(0, ui.KeyEscape) {
								e.codeLangMenuID = ""
								e.codeLangQuery = ""
							}
						})
				})

				sc := ui.Scroll(c).MaxHeight(max(120, fitH-52))
				design.ApplyScrollbar(sc, design.GeoOf().MenuR)
				sc.Children(func() {
					ui.Column(c).Children(func() {
						if len(filtered) == 0 {
							ui.Row(c).Height(design.MenuRowH).Padding(0, 12).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "No matching languages").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
							})
							return
						}
						for _, opt := range filtered {
							chosen := opt
							design.NewMenuItem("lang-"+chosen.Value).
								Label(chosen.Label).
								Checked(chosen.Value == curLang).
								KeepFocus().
								OnClick(func() {
									e.codeLangMenuID = ""
									e.codeLangQuery = ""
									if chosen.Value != curLang {
										e.mutateStructural(props, func() bool {
											blk.SetAttr("language", chosen.Value)
											return true
										})
									}
								}).
								Render(c)
						}
					})
				})
			})
		pop.Absolute().Left(left).Top(top)
	})
}

// --- Horizontal Rule (design.Separator) ---

func (e *BlockEditor) renderHorizontalRule(c *ui.Context, blk *BlockNode) {
	hr := ui.Box(c).Key("hr-"+blk.ID).PaddingY(10).Cursor(ui.CursorPointer)
	hr.Children(func() {
		design.Separator(c)
	})
}

// --- Block Math & Quiet Edit Popover (design.Popover + design.TextAreaField) ---

func (e *BlockEditor) renderBlockMath(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps) {
	latex := blk.AttrString("latex")
	renderer := e.activeRenderer(props)
	empty := strings.TrimSpace(latex) == ""
	dark := theme.Dark()

	box := ui.ButtonBase(c.Key("bmath-"+blk.ID)).
		WidthPercent(100).
		Radius(design.GeoOf().MenuRowR).
		Justify(ui.Center).
		AlignItems(ui.Center).
		FocusRing(false).
		Cursor(ui.CursorPointer)
	if empty {
		box.Background(theme.CodeBg()).Border(1, theme.CodeBorder()).Padding(12, 16)
	}
	if box.Hovered() && !props.ReadOnly {
		box.Background(design.ColorMuted())
	}
	maxW := box.Bounds().W
	if maxW <= 0 {
		maxW = float32(max(360, props.PaperWidth-64))
	}
	box.Children(func() {
		if empty {
			ui.Text(c, "Enter LaTeX formula…").Font(theme.UIFamily()).FontSize(13).TextColor(design.ColorMutedForeground())
		} else {
			renderer.RenderBlockMath(c, latex, maxW, dark)
		}
	})

	boxRect := box.Bounds()
	if box.Clicked() && !props.ReadOnly {
		e.mathEditBlockID = blk.ID
		e.mathEditLatex = latex
		e.mathEditAnchorRect = boxRect
	}
	if e.mathEditBlockID == blk.ID && (boxRect.W > 0 || boxRect.H > 0) {
		e.mathEditAnchorRect = boxRect
	}
}

func (e *BlockEditor) renderBlockMathPopoverOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if e.mathEditBlockID == "" || props.ReadOnly {
		return
	}
	loc, ok := e.doc.FindBlock(e.mathEditBlockID)
	if !ok || loc.Block.Type != "blockMath" {
		e.mathEditBlockID = ""
		return
	}
	blk := loc.Block
	renderer := e.activeRenderer(props)
	dark := theme.Dark()

	anchor := e.mathEditAnchorRect
	if anchor.W == 0 && anchor.H == 0 {
		anchor = e.focusedAnchorBounds
	}
	if anchor.W == 0 && anchor.H == 0 {
		anchor = ui.Rect{X: 120, Y: 160, W: 360, H: 44}
	}

	ui.Overlay(c, func() {
		left, top, _, _ := placePopover(c, anchor, design.AlignStart, 420, 230, 340)
		pop := design.NewPopover("block-math-popover").
			Padded().
			Width(420).
			OnClickOutside(func() {
				e.mathEditBlockID = ""
			}).
			Render(c, func(c *ui.Context) {
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "Math equation (LaTeX)").
						Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(500).
						TextColor(design.ColorMutedForeground())
					design.PrimaryButton("bmath-done").
						Size(design.ButtonXs).
						Label("Done").
						OnClick(func() {
							e.mathEditBlockID = ""
						}).
						Render(c)
				})

				design.TextAreaField(
					c,
					"bmath-input-"+blk.ID,
					&e.mathEditLatex,
					`\int_{-\infty}^{\infty} e^{-x^2}\,dx = \sqrt{\pi}`,
					design.WithFieldMinHeight(72),
					design.WithOnChange(func(nextLatex string) {
						e.mutateCoalesced(props, "math:"+blk.ID, func() bool {
							blk.SetAttr("latex", nextLatex)
							return true
						})
					}),
				)

				if strings.TrimSpace(e.mathEditLatex) != "" {
					ui.Column(c).
						FillWidth().
						Padding(10).
						Radius(design.GeoOf().MenuRowR).
						Background(design.ColorBackground()).
						Border(1, design.ColorBorder()).
						AlignItems(ui.Center).
						Children(func() {
							renderer.RenderBlockMath(c, e.mathEditLatex, 376, dark)
						})
				}
			})
		pop.Absolute().Left(left).Top(top)
	})
}

// --- Table Block (Editable Cells + Add/Delete Rows & Columns via design.GhostButton / design.Popover) ---

func (e *BlockEditor) renderTable(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int) {
	if len(blk.Children) == 0 {
		blk.Children = NewTableBlock(2, 2).Children
	}
	outer := ui.Column(c).Gap(4)
	showControls := !props.ReadOnly && (outer.Hovered() || outer.FocusWithin() || e.tableMenuID == blk.ID)

	outer.Children(func() {
		if !props.ReadOnly {
			ctrlRow := ui.Row(c).Height(26).Justify(ui.End).AlignItems(ui.Center).Gap(4)
			if showControls {
				ctrlRow.Children(func() {
					design.GhostButton("tbl-add-row-"+blk.ID).
						Size(design.ButtonXs).
						Icon("row-add").
						Label("Add row").
						KeepFocus().
						OnClick(func() {
							e.mutateStructural(props, func() bool {
								AddTableRow(blk)
								return true
							})
						}).
						Render(c)

					design.GhostButton("tbl-add-col-"+blk.ID).
						Size(design.ButtonXs).
						Icon("column-add").
						Label("Add column").
						KeepFocus().
						OnClick(func() {
							e.mutateStructural(props, func() bool {
								AddTableColumn(blk)
								return true
							})
						}).
						Render(c)

					var moreRect ui.Rect
					moreBtn := design.GhostButton("tbl-more-"+blk.ID).
						Size(design.ButtonXs).
						Icon("more-horizontal").
						Selected(e.tableMenuID == blk.ID).
						KeepFocus().
						OnClick(func() {
							if e.tableMenuID == blk.ID {
								e.tableMenuID = ""
							} else {
								e.blockMenuID = ""
								e.calloutMenuID = ""
								e.codeLangMenuID = ""
								e.tableMenuID = blk.ID
								e.tableMenuAnchorRect = moreRect
							}
							e.invalidate()
						}).
						Render(c)
					moreRect = moreBtn.Bounds()
					if e.tableMenuID == blk.ID && (moreRect.W > 0 || moreRect.H > 0) {
						e.tableMenuAnchorRect = moreRect
					}
				})
			}
		}

		grid := ui.Column(c).
			Border(1, theme.TableLine()).
			Radius(design.GeoOf().MenuRowR).
			Clip()
		grid.Children(func() {
			for rIdx, rowNode := range blk.Children {
				if rowNode == nil {
					continue
				}
				c.Key(rowNode.ID)
				rowEl := ui.Row(c).AlignItems(ui.Stretch)
				if rIdx > 0 {
					rowEl.BorderWidth(1, 0, 0, 0).BorderColor(theme.TableLine())
				}
				rowEl.Children(func() {
					for cIdx, cell := range rowNode.Children {
						if cell == nil {
							continue
						}
						c.Key(cell.ID)
						isHeader := cell.Type == "tableHeader"
						cellEl := ui.Column(c).
							Grow(1).Shrink(1).Basis(0).MinWidth(60).
							Padding(6, 10)
						if isHeader {
							cellEl.Background(theme.TableHeader())
						}
						if cIdx > 0 {
							cellEl.BorderWidth(0, 0, 0, 1).BorderColor(theme.TableLine())
						}
						cellEl.Children(func() {
							if len(cell.Children) == 0 {
								cell.Children = []*BlockNode{NewParagraphBlock("")}
							}
							for _, ch := range cell.Children {
								if ch.Type == "paragraph" {
									e.renderRichTextBlock(c, ch, props, "", 0, false)
								} else {
									e.renderBlockContent(c, ch, props, depth+1)
								}
							}
						})
					}
				})
			}
		})
	})
}

func (e *BlockEditor) renderTablePopoverOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if e.tableMenuID == "" || props.ReadOnly {
		return
	}
	loc, ok := e.doc.FindBlock(e.tableMenuID)
	if !ok || loc.Block.Type != "table" {
		e.tableMenuID = ""
		return
	}
	blk := loc.Block
	hasHeaderRow := len(blk.Children) > 0 && len(blk.Children[0].Children) > 0 && blk.Children[0].Children[0].Type == "tableHeader"
	anchor := e.tableMenuAnchorRect
	if anchor.W == 0 && anchor.H == 0 {
		anchor = ui.Rect{X: 480, Y: 140, W: 24, H: 24}
	}

	ui.Overlay(c, func() {
		left, top, _, _ := placePopover(c, anchor, design.AlignEnd, 196, 190, 240)
		pop := design.NewPopover("table-actions-popover").
			Menu().
			Width(196).
			OnClickOutside(func() {
				e.tableMenuID = ""
			}).
			Render(c, func(c *ui.Context) {
				design.NewMenuItem("tbl-hdr-toggle").
					Icon("header-row").
					Label("Header row").
					Switch(hasHeaderRow).
					KeepFocus().
					OnClick(func() {
						e.mutateStructural(props, func() bool {
							ToggleTableHeaderRow(blk)
							return true
						})
					}).
					Render(c)

				design.MenuSeparator(c)

				design.NewMenuItem("tbl-m-add-row").
					Icon("row-add").
					Label("Add row").
					KeepFocus().
					OnClick(func() {
						e.tableMenuID = ""
						e.mutateStructural(props, func() bool {
							AddTableRow(blk)
							return true
						})
					}).
					Render(c)

				design.NewMenuItem("tbl-m-add-col").
					Icon("column-add").
					Label("Add column").
					KeepFocus().
					OnClick(func() {
						e.tableMenuID = ""
						e.mutateStructural(props, func() bool {
							AddTableColumn(blk)
							return true
						})
					}).
					Render(c)

				design.MenuSeparator(c)

				design.NewMenuItem("tbl-m-del-row").
					Icon("trash-2").
					Label("Delete last row").
					Disabled(len(blk.Children) <= 1).
					Destructive(true).
					KeepFocus().
					OnClick(func() {
						e.tableMenuID = ""
						e.mutateStructural(props, func() bool {
							DeleteTableRow(blk, len(blk.Children)-1)
							return true
						})
					}).
					Render(c)

				design.NewMenuItem("tbl-m-del-col").
					Icon("trash-2").
					Label("Delete last column").
					Disabled(len(blk.Children) == 0 || len(blk.Children[0].Children) <= 1).
					Destructive(true).
					KeepFocus().
					OnClick(func() {
						e.tableMenuID = ""
						e.mutateStructural(props, func() bool {
							DeleteTableColumn(blk, len(blk.Children[0].Children)-1)
							return true
						})
					}).
					Render(c)
			})
		pop.Absolute().Left(left).Top(top).KeepFocus()
	})
}

// ToggleTableHeaderRow switches the first row between tableHeader and tableCell nodes.
func ToggleTableHeaderRow(tbl *BlockNode) {
	if tbl == nil || tbl.Type != "table" || len(tbl.Children) == 0 {
		return
	}
	first := tbl.Children[0]
	if first == nil || len(first.Children) == 0 {
		return
	}
	nextType := "tableHeader"
	if first.Children[0].Type == "tableHeader" {
		nextType = "tableCell"
	}
	for _, cell := range first.Children {
		if cell != nil {
			cell.Type = nextType
		}
	}
}

// AddTableRow appends a new data row matching the table's column count.
func AddTableRow(tbl *BlockNode) {
	if tbl == nil || tbl.Type != "table" {
		return
	}
	cols := 2
	if len(tbl.Children) > 0 && len(tbl.Children[0].Children) > 0 {
		cols = len(tbl.Children[0].Children)
	}
	cells := make([]*BlockNode, cols)
	for i := 0; i < cols; i++ {
		cells[i] = &BlockNode{
			ID:       nextBlockID(),
			Type:     "tableCell",
			Children: []*BlockNode{NewParagraphBlock("")},
		}
	}
	tbl.Children = append(tbl.Children, &BlockNode{ID: nextBlockID(), Type: "tableRow", Children: cells})
}

// DeleteTableRow removes row at idx (keeps at least 1 row).
func DeleteTableRow(tbl *BlockNode, idx int) {
	if tbl == nil || len(tbl.Children) <= 1 || idx < 0 || idx >= len(tbl.Children) {
		return
	}
	tbl.Children = slices.Delete(tbl.Children, idx, idx+1)
}

// AddTableColumn appends a column to every row in tbl.
func AddTableColumn(tbl *BlockNode) {
	if tbl == nil || tbl.Type != "table" {
		return
	}
	for rIdx, row := range tbl.Children {
		ct := "tableCell"
		if rIdx == 0 && len(row.Children) > 0 && row.Children[0].Type == "tableHeader" {
			ct = "tableHeader"
		}
		row.Children = append(row.Children, &BlockNode{
			ID:       nextBlockID(),
			Type:     ct,
			Children: []*BlockNode{NewParagraphBlock("")},
		})
	}
}

// DeleteTableColumn removes column at idx from every row (keeps at least 1 column).
func DeleteTableColumn(tbl *BlockNode, idx int) {
	if tbl == nil || tbl.Type != "table" {
		return
	}
	for _, row := range tbl.Children {
		if len(row.Children) <= 1 || idx < 0 || idx >= len(row.Children) {
			continue
		}
		row.Children = slices.Delete(row.Children, idx, idx+1)
	}
}

// --- Image Block (Pure MyGo ui.Image + Lightbox + Caption) ---

func (e *BlockEditor) renderImageBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps) {
	sha := blk.AttrString("sha256")
	caption := blk.AttrString("caption")
	w := float32(blk.AttrInt("width", 0))
	h := float32(blk.AttrInt("height", 0))

	ui.Column(c).Gap(6).AlignItems(ui.Center).PaddingY(4).Children(func() {
		var bmp *ui.Bitmap
		if sha != "" && e.deps.GetBlobBitmap != nil {
			bmp = e.deps.GetBlobBitmap(sha, 1600)
		}
		if bmp != nil {
			bw, bh := bmp.Size()
			dispW := w
			dispH := h
			if dispW <= 0 && bw > 0 {
				dispW = float32(bw)
			}
			if dispH <= 0 && bh > 0 {
				dispH = float32(bh)
			}
			maxW := float32(max(240, props.PaperWidth-48))
			if dispW > maxW && dispW > 0 {
				ratio := maxW / dispW
				dispW *= ratio
				dispH *= ratio
			}
			imgWrap := ui.ButtonBase(c.Key("img-btn-"+blk.ID)).
				Radius(design.GeoOf().MenuRowR).
				Border(1, design.ColorBorder()).
				Clip().
				FocusRing(false).
				Cursor(ui.CursorPointer)
			imgWrap.Children(func() {
				imgEl := ui.Image(c, bmp).Fit(ui.Contain)
				if dispW > 0 {
					imgEl.Width(dispW)
				}
				if dispH > 0 {
					imgEl.Height(dispH)
				}
			})
			if imgWrap.Clicked() {
				e.lightboxImageSHA = sha
				e.lightboxImageCaption = caption
			}
		} else {
			ui.Row(c).
				Height(120).MinWidth(260).
				Background(design.ColorMuted()).
				Border(1, design.ColorBorder()).
				Radius(design.GeoOf().MenuRowR).
				Justify(ui.Center).
				AlignItems(ui.Center).
				Gap(8).PaddingX(16).
				Children(func() {
					design.Icon(c, "image", 18, design.ColorMutedForeground())
					label := "Loading image…"
					if sha == "" {
						label = "Drop or paste an image here"
					}
					ui.Text(c, label).Font(theme.UIFamily()).FontSize(12.5).TextColor(design.ColorMutedForeground())
				})
		}

		if props.ReadOnly {
			if strings.TrimSpace(caption) != "" {
				ui.Text(c, caption).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
			}
		} else {
			capVal := caption
			capIn := ui.TextInputBase(c.Key("img-cap-"+blk.ID), &capVal).
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				TextColor(design.ColorMutedForeground()).
				Placeholder("Write a caption…").
				PlaceholderColor(design.ColorPlaceholder()).
				CaretColor(theme.Caret()).
				SelectionColor(theme.Selection()).
				FocusRing(false).
				Padding(2, 6).
				MinWidth(180)
			if capIn.Changed() {
				nextCap := capVal
				e.mutateCoalesced(props, "imgcap:"+blk.ID, func() bool {
					blk.SetAttr("caption", nextCap)
					return true
				})
			}
		}
	})
}

func (e *BlockEditor) renderImageLightboxOverlay(c *ui.Context) {
	if e.lightboxImageSHA == "" || e.deps.GetBlobBitmap == nil {
		return
	}
	bmp := e.deps.GetBlobBitmap(e.lightboxImageSHA, 2400)
	if bmp == nil {
		e.lightboxImageSHA = ""
		return
	}
	ui.Overlay(c, func() {
		winW, winH := c.Size()
		if winW <= 0 {
			winW = 960
		}
		if winH <= 0 {
			winH = 720
		}
		veil := ui.Column(c).
			Key("img-lightbox-veil").
			Absolute().Left(0).Top(0).Width(winW).Height(winH).
			Background(design.ColorOverlay()).
			Center().
			Gap(12)
		veil.Children(func() {
			card := design.NewPopover("img-lightbox-card").
				Padded().
				MaxWidth(max(320, winW-80)).
				OnClickOutside(func() {
					e.lightboxImageSHA = ""
					e.lightboxImageCaption = ""
				}).
				Render(c, func(c *ui.Context) {
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
						title := e.lightboxImageCaption
						if strings.TrimSpace(title) == "" {
							title = "Image preview"
						}
						ui.Text(c, title).Font(theme.UIFamily()).FontSize(design.TextSM).TextColor(design.ColorForeground()).SingleLine()
						design.GhostButton("img-lightbox-close").
							Size(design.ButtonXs).
							Icon("x").
							Tooltip("Close").
							OnClick(func() {
								e.lightboxImageSHA = ""
								e.lightboxImageCaption = ""
							}).
							Render(c).
							Label("Close")
					})
					ui.Image(c, bmp).Fit(ui.Contain).MaxWidth(max(280, winW-120)).MaxHeight(max(220, winH-160))
				})
			_ = card
		})
	})
}

// --- Attachment Block ---

func (e *BlockEditor) renderAttachmentBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps) {
	filename := blk.AttrString("filename")
	if filename == "" {
		filename = "Untitled attachment"
	}
	sizeBytes := blk.AttrInt64("sizeBytes", 0)
	mimeType := blk.AttrString("mimeType")

	ui.Row(c).
		Background(design.ColorMuted()).
		Border(1, design.ColorBorder()).
		Radius(design.GeoOf().MenuRowR).
		Padding(10, 12).
		Gap(10).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Box(c).Size(32, 32).Radius(6).
					Background(design.ColorBackground()).
					Border(1, design.ColorBorder()).
					Center().
					Children(func() {
						design.Icon(c, "paperclip", 15, design.ColorMutedForeground())
					})
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, filename).Font(theme.UIFamily()).FontSize(13.5).FontWeight(500).TextColor(design.ColorForeground()).SingleLine()
					sub := formatBytes(sizeBytes)
					if mimeType != "" {
						sub += " · " + mimeType
					}
					ui.Text(c, sub).Font(theme.UIFamily()).FontSize(11.5).TextColor(design.ColorMutedForeground()).SingleLine()
				})
			})
			if !props.ReadOnly {
				design.GhostButton("att-del-"+blk.ID).
					Size(design.ButtonXs).
					Icon("trash-2").
					KeepFocus().
					OnClick(func() {
						e.mutateStructural(props, func() bool {
							_, ok := e.doc.DeleteBlock(blk.ID)
							return ok
						})
					}).
					Render(c)
			}
		})
}

// --- Seamless Transparent Embedded Whiteboard Block + Lightbox Preview ---

func (e *BlockEditor) renderWhiteboardBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps) {
	wbID := blk.AttrString("whiteboardId")
	title := blk.AttrString("title")
	height := float32(clampInt(blk.AttrInt("height", 280), 200, 420))

	summaryTitle := title
	if wbID != "" && e.deps.GetWhiteboardSummary != nil {
		if sum, ok := e.deps.GetWhiteboardSummary(wbID); ok && sum != nil && strings.TrimSpace(sum.Title) != "" {
			summaryTitle = sum.Title
		}
	}
	if strings.TrimSpace(summaryTitle) == "" {
		summaryTitle = "Untitled"
	}

	isSelected := e.selectedBlockID == blk.ID
	frame := ui.Box(c).Key("wb-blk-"+blk.ID).
		FillWidth().
		Height(height).
		Radius(design.SurfaceRadiusCard()).
		Clip()
	hovered := frame.Hovered() || frame.FocusWithin()
	if hovered || isSelected {
		frame.Border(1, design.ColorSurfaceRim())
	}

	// Double-click opens floating lightbox preview.
	if wbID != "" {
		frame.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputPointerDown && ev.Button == 0 && ev.Clicks >= 2 {
				e.previewWhiteboardID = wbID
				e.previewWhiteboardTitle = summaryTitle
				e.invalidate()
				return true
			}
			return false
		})
	}

	frame.Children(func() {
		// Transparent fit-all whiteboard overview (no dot grid, no redundant header/badges).
		body := ui.Box(c).Fill().Justify(ui.Center).AlignItems(ui.Center)
		if e.deps.RenderEmbeddedWhiteboard != nil && wbID != "" {
			body.Children(func() {
				e.deps.RenderEmbeddedWhiteboard(c, wbID, height)
			})
		} else {
			body.Children(func() {
				ui.Column(c).Center().Gap(6).Children(func() {
					design.Icon(c, "board", 22, design.ColorMutedForeground())
					emptyLabel := summaryTitle
					if wbID == "" || emptyLabel == "Untitled" {
						emptyLabel = "Empty canvas"
					}
					ui.Text(c, emptyLabel).
						Font(theme.UIFamily()).
						FontSize(design.TextSM).
						TextColor(design.ColorMutedForeground())
				})
			})
		}

		// Hover-only concentric floating icon action bar in top-right (Preview + Edit).
		if wbID != "" && e.previewWhiteboardID == "" && (hovered || isSelected) {
			pillR := design.SurfaceRadiusPopover()
			btnR := design.InnerRadius(pillR, 4)
			bar := ui.Row(c).Key("wb-hover-bar-"+blk.ID).
				Absolute().Top(10).Right(10).
				Padding(4).
				Gap(2).
				Radius(pillR).
				Background(design.ColorPopover()).
				Border(1, design.ColorBorder()).
				AlignItems(ui.Center)
			design.ApplyShadows(bar, design.ShadowPopover())
			bar.Children(func() {
				design.InRaised(func() {
					design.GhostButton("wb-preview-"+blk.ID).
						Size(design.ButtonXs).
						Radius(btnR).
						Icon("eye").
						Tooltip("Preview canvas").
						KeepFocus().
						OnClick(func() {
							e.previewWhiteboardID = wbID
							e.previewWhiteboardTitle = summaryTitle
							e.invalidate()
						}).
						Render(c).
						Label("Preview canvas")

					if !props.ReadOnly && e.deps.OnOpenWhiteboardModal != nil {
						design.GhostButton("wb-edit-"+blk.ID).
							Size(design.ButtonXs).
							Radius(btnR).
							Icon("pencil").
							Tooltip("Edit canvas").
							KeepFocus().
							OnClick(func() {
								e.deps.OnOpenWhiteboardModal(wbID)
							}).
							Render(c).
							Label("Edit canvas")
					}
				})
			})
		}
	})
}

func (e *BlockEditor) renderWhiteboardLightboxOverlay(c *ui.Context) {
	if e.previewWhiteboardID == "" {
		return
	}
	wbID := e.previewWhiteboardID
	title := e.previewWhiteboardTitle
	if strings.TrimSpace(title) == "" {
		title = "Untitled"
	}

	ui.Overlay(c, func() {
		winW, winH := c.Size()
		if winW <= 0 {
			winW = 1040
		}
		if winH <= 0 {
			winH = 740
		}
		cardW := max(480, min(1160, winW-96))
		canvasH := max(320, min(680, winH-168))

		veil := ui.Column(c).
			Key("wb-lightbox-veil").
			Absolute().Left(0).Top(0).Width(winW).Height(winH).
			Background(design.ColorOverlay()).
			Center()
		veil.Children(func() {
			card := design.NewPopover("wb-lightbox-card").
				Width(cardW).
				OnClickOutside(func() {
					e.previewWhiteboardID = ""
					e.previewWhiteboardTitle = ""
				}).
				Render(c, func(c *ui.Context) {
					ui.Row(c).
						FillWidth().
						Height(44).
						Padding(0, 14).
						AlignItems(ui.Center).
						Justify(ui.SpaceBetween).
						BorderWidth(0, 0, 1, 0).
						BorderColor(design.ColorBorder()).
						Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
								design.Icon(c, "board", 15, design.ColorMutedForeground())
								ui.Text(c, title).
									Font(theme.UIFamily()).
									FontSize(design.TextSM).
									FontWeight(500).
									TextColor(design.ColorForeground()).
									SingleLine()
							})
							ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
								if e.deps.OnOpenWhiteboardModal != nil {
									design.GhostButton("wb-lightbox-edit").
										Size(design.ButtonXs).
										Icon("pencil").
										Tooltip("Edit canvas").
										OnClick(func() {
											target := wbID
											e.previewWhiteboardID = ""
											e.previewWhiteboardTitle = ""
											e.deps.OnOpenWhiteboardModal(target)
										}).
										Render(c).
										Label("Edit canvas")
								}
								design.GhostButton("wb-lightbox-close").
									Size(design.ButtonXs).
									Icon("x").
									Tooltip("Done").
									OnClick(func() {
										e.previewWhiteboardID = ""
										e.previewWhiteboardTitle = ""
									}).
									Render(c).
									Label("Done")
							})
						})

					ui.Box(c).FillWidth().Height(canvasH).Background(design.ColorBackground()).Center().Children(func() {
						if e.deps.RenderEmbeddedWhiteboard != nil {
							e.deps.RenderEmbeddedWhiteboard(c, wbID, canvasH)
						}
					})
				})
			_ = card
		})
	})
}

// --- Embedded Collection View Block ---

func (e *BlockEditor) renderCollectionBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps) {
	dbID := blk.AttrString("databaseId")
	title := blk.AttrString("title")
	if strings.TrimSpace(title) == "" {
		title = "Untitled"
	}
	if e.deps.RenderEmbeddedCollection != nil && dbID != "" {
		e.deps.RenderEmbeddedCollection(c, blk.ID, dbID)
		return
	}
	card := ui.Row(c).Key("col-embed-fallback-"+blk.ID).
		FillWidth().
		Padding(14, 16).
		Radius(design.SurfaceRadiusCard()).
		Background(design.ColorCard()).
		Border(1, design.ColorBorder()).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Gap(10)
	card.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			design.Icon(c, "layers", 16, design.ColorBrandAccent())
			ui.Text(c, title).Font(theme.UIFamily()).FontSize(design.TextSM).FontWeight(600).TextColor(design.ColorForeground())
		})
		if e.deps.OnOpenCollection != nil && dbID != "" {
			design.GhostButton("col-embed-open-"+blk.ID).
				Size(design.ButtonXs).
				Icon("external-link").
				Tooltip("Open collection").
				OnClick(func() { e.deps.OnOpenCollection(dbID) }).
				Render(c).
				Label("Open collection")
		}
	})
	_ = props
}

// --- Inline Math & Clean Inline [[Wikilink]] Micro-Icon / Hover Preview ---

func hasAnyNoteLink(inlines []InlineNode) bool {
	for _, in := range inlines {
		if in.Type == "noteLink" {
			return true
		}
	}
	return false
}

func hasResolvedNoteLink(inlines []InlineNode) bool {
	for _, in := range inlines {
		if in.Type == "noteLink" && strings.TrimSpace(attrStr(in.Attrs, "targetId")) != "" {
			return true
		}
	}
	return false
}

func (e *BlockEditor) openInlineMathPopover(blockID, key, latex string) {
	e.inlineMathEditBlockID = blockID
	e.inlineMathEditKey = key
	e.inlineMathEditIndex = -1
	e.inlineMathEditLatex = latex
}

type inlineNoteLinkHit struct {
	key          string
	targetID     string
	resolved     bool
	isWhiteboard bool
	startU16     int
	endU16       int
}

func (e *BlockEditor) isWhiteboardNoteLink(nl InlineNode) bool {
	if strings.EqualFold(strings.TrimSpace(attrStr(nl.Attrs, "kind")), "whiteboard") {
		return true
	}
	if tid := strings.TrimSpace(attrStr(nl.Attrs, "targetId")); tid != "" && e.deps.GetWhiteboardSummary != nil {
		if _, ok := e.deps.GetWhiteboardSummary(tid); ok {
			return true
		}
	}
	return false
}

func (e *BlockEditor) buildInlineNoteLinkLayout(st *blockRichState, font ui.Font, width float32) (*ui.TextLayout, []inlineNoteLinkHit) {
	if st == nil || width <= 0 {
		return nil, nil
	}
	var (
		spans    []ui.Span
		hits     []inlineNoteLinkHit
		u16Pos   int
		firstPar = true
	)
	for _, para := range st.doc.Text().Paragraphs() {
		if !firstPar {
			spans = append(spans, ui.Span{Text: "\n"})
			u16Pos++
		}
		firstPar = false
		for _, r := range para.Runs {
			sp := ui.Span{
				Text:          r.Text,
				Weight:        r.Attributes.Weight,
				Italic:        r.Attributes.Italic,
				Underline:     r.Attributes.Underline,
				Strikethrough: r.Attributes.Strikethrough,
				Color:         r.Attributes.Color,
				Background:    r.Attributes.Background,
			}
			if r.Attributes.Code {
				sp.Font = theme.MonoFamily()
				sp.Size = font.Size * 0.90
				sp.Radius = max(3, sp.Size/4)
			}
			if r.Attributes.Tag != "" {
				StyleNoteLinkSpan(r.Attributes.Tag, &sp)
			}
			if at := r.Attributes.Attachment; at != nil {
				sp.ObjectWidth, sp.ObjectHeight = at.Width, at.Height
			}
			u16Len := 0
			for _, rn := range r.Text {
				u16Len += utf16.RuneLen(rn)
			}
			if strings.HasPrefix(r.Attributes.Link, noteLinkScheme) {
				key := strings.TrimPrefix(r.Attributes.Link, noteLinkScheme)
				if nl, exists := st.reg.noteLinks[key]; exists {
					tid := strings.TrimSpace(attrStr(nl.Attrs, "targetId"))
					hits = append(hits, inlineNoteLinkHit{
						key:          key,
						targetID:     tid,
						resolved:     tid != "",
						isWhiteboard: e.isWhiteboardNoteLink(nl),
						startU16:     u16Pos,
						endU16:       u16Pos + u16Len,
					})
				}
			}
			spans = append(spans, sp)
			u16Pos += u16Len
		}
	}
	if len(hits) == 0 {
		return nil, nil
	}
	return ui.ShapeRichTextWith(spans, font, ui.TextShape{Width: width}), hits
}

func (e *BlockEditor) drawInlineNoteLinkIcons(pt *ui.Painter, r ui.Rect, st *blockRichState, font ui.Font) {
	if r.W <= 0 {
		return
	}
	tl, hits := e.buildInlineNoteLinkLayout(st, font, r.W)
	if tl == nil || len(hits) == 0 {
		return
	}
	iconSz := min(float32(13), max(float32(11), font.Size*0.78))
	unresCol, _ := unresolvedNoteLinkColors()
	docIcon := assets.MustIcon("doc-blue-lines")
	boardIcon := assets.MustIcon("board")
	linkCol := theme.Link()

	for _, h := range hits {
		rects := tl.SelectionRects(ui.TextInputRange{Start: h.startU16, End: h.endU16})
		if len(rects) == 0 {
			continue
		}
		first := rects[0]
		iconSVG := docIcon
		if h.isWhiteboard {
			iconSVG = boardIcon
		}
		col := linkCol
		if !h.resolved {
			col = unresCol
		}
		ix := r.X + first.X - noteLinkIconPadStart + 0.5
		iy := r.Y + first.Y + (first.H-iconSz)/2 + 0.5
		pt.Icon(iconSVG, ui.Rect{X: ix, Y: iy, W: iconSz, H: iconSz}, col)
	}
}

func (e *BlockEditor) clearNoteLinkHover() {
	e.hoverNoteKey = ""
	e.hoverNoteTargetID = ""
	e.hoverNoteSince = time.Time{}
	e.hoverNoteRect = ui.Rect{}
	e.hoverNoteMatchedThisFrame = false
}

func (e *BlockEditor) trackInlineNoteLinkHover(c *ui.Context, blk *BlockNode, st *blockRichState, ed ui.Element, font ui.Font) {
	prefix := blk.ID + ":"
	if !ed.Hovered() {
		if strings.HasPrefix(e.hoverNoteKey, prefix) {
			e.clearNoteLinkHover()
		}
		return
	}
	px, py, ok := ed.PointerPosition()
	bounds := ed.Bounds()
	if !ok || bounds.W <= 0 {
		return
	}

	tl, hits := e.buildInlineNoteLinkLayout(st, font, bounds.W)
	if tl == nil || len(hits) == 0 {
		return
	}
	for _, h := range hits {
		if !h.resolved || h.targetID == "" {
			continue
		}
		for idx, rect := range tl.SelectionRects(ui.TextInputRange{Start: h.startU16, End: h.endU16}) {
			leftPad := float32(3)
			if idx == 0 {
				leftPad = noteLinkIconPadStart + 2
			}
			if px >= rect.X-leftPad && px <= rect.X+rect.W+3 && py >= rect.Y-2 && py <= rect.Y+rect.H+2 {
				hoverKey := prefix + h.key
				winRect := ui.Rect{X: bounds.X + rect.X - leftPad, Y: bounds.Y + rect.Y, W: rect.W + leftPad, H: rect.H}
				e.hoverNoteRect = winRect
				e.hoverNoteMatchedThisFrame = true
				if e.hoverNoteKey != hoverKey {
					e.hoverNoteKey = hoverKey
					e.hoverNoteTargetID = h.targetID
					e.hoverNoteSince = c.Now()
					c.After(250 * time.Millisecond)
				} else if elapsed := c.Now().Sub(e.hoverNoteSince); elapsed < 250*time.Millisecond {
					c.After(250*time.Millisecond - elapsed)
				}
				return
			}
		}
	}
	if strings.HasPrefix(e.hoverNoteKey, prefix) {
		e.clearNoteLinkHover()
	}
}

func (e *BlockEditor) renderNoteLinkHoverOverlay(c *ui.Context) {
	if e.hoverNoteKey == "" || e.hoverNoteTargetID == "" {
		return
	}
	if c.Now().Sub(e.hoverNoteSince) < 250*time.Millisecond {
		return
	}
	note, ok := e.findLinkableNoteByID(e.hoverNoteTargetID)
	if !ok {
		e.clearNoteLinkHover()
		return
	}
	ui.Overlay(c, func() {
		left, top, _, _ := placePopover(c, e.hoverNoteRect, design.AlignStart, 300, 108, 180)
		pop := design.NewPopover("notelink-hover-card").
			Width(300).
			Render(c, func(c *ui.Context) {
				ui.Column(c).Padding(10, 12).Gap(4).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						design.Icon(c, "doc-blue-lines", 14, theme.Link())
						ui.Text(c, note.Title).Font(theme.UIFamily()).FontSize(13).FontWeight(600).TextColor(design.ColorForeground()).SingleLine()
					})
					if note.FolderPath != "" {
						ui.Text(c, note.FolderPath).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground()).SingleLine()
					}
					if strings.TrimSpace(note.Excerpt) != "" {
						ui.Text(c, note.Excerpt).Font(theme.UIFamily()).FontSize(12).TextColor(design.ColorMutedForeground()).MaxLines(3)
					}
				})
			})
		pop.Absolute().Left(left).Top(top).IgnoreInput(true).PassThrough()
	})
}
