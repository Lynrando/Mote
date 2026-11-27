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
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/nativeui/contracts"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

// codeBlockState caches the mygo/ui/editor.State and Mermaid view mode for a codeBlock node.
type codeBlockState struct {
	edState     *mygoeditor.State
	mermaidMode int // 0 = 分栏, 1 = 预览, 2 = 代码
	lastCode    string
	lastLang    string
	copiedUntil time.Time
}

var supportedCodeLanguages = []field.SelectOption{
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

func itoa(n int) string { return strconv.Itoa(n) }

// renderBlockList renders a vertical sequence of sibling blocks (top-level or nested).
func (e *BlockEditor) renderBlockList(c *ui.Context, list *[]*BlockNode, props contracts.BlockEditorProps, p theme.Palette, depth int) {
	if list == nil {
		return
	}
	metrics := theme.MetricsFor(props.Typography)
	gap := metrics.ParagraphGap
	if props.Compact {
		gap = max(4, gap*0.65)
	}
	col := ui.Column(c).Gap(gap)
	col.Children(func() {
		// Snapshot slice length/pointers safely; mutations take effect on next frame.
		blocks := *list
		for idx, blk := range blocks {
			if blk == nil {
				continue
			}
			e.renderBlockItem(c, list, idx, blk, props, p, depth)
		}
	})
}

// renderBlockItem wraps a block with Quiet 6-dot drag handle, drop indicator, scroll-into-view,
// highlight pulse, and block action popover menu.
func (e *BlockEditor) renderBlockItem(c *ui.Context, list *[]*BlockNode, idx int, blk *BlockNode, props contracts.BlockEditorProps, p theme.Palette, depth int) {
	c.Key(blk.ID)
	row := ui.Column(c).Radius(6)

	// Scroll into view on demand (TOC click / Find match navigation).
	if e.scrollTargetBlockID == blk.ID {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollCenter, Animation: &ui.Smooth})
		e.scrollTargetBlockID = ""
	}

	// Highlight pulse after TOC jump or Find navigation.
	if e.pulseBlockID == blk.ID {
		elapsed := c.Now().Sub(e.pulseStart)
		if elapsed < 1200*time.Millisecond {
			alpha := float32(1.0 - float64(elapsed)/float64(1200*time.Millisecond))
			pulseCol := p.Primary.Alpha(0.14 * alpha)
			row.Background(pulseCol)
			c.After(40 * time.Millisecond)
		} else {
			e.pulseBlockID = ""
		}
	}

	// Drag-and-drop reorder target for sibling blocks.
	if !props.ReadOnly {
		if _, over := ui.DragOver[state.DragBlockPayload](row); over && e.draggingBlockID != "" && e.draggingBlockID != blk.ID {
			row.BorderWidth(2, 0, 0, 0).BorderColor(p.Primary)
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
	menuOpen := e.blockMenuID == blk.ID

	row.Children(func() {
		lineGap := float32(2)
		if !props.Compact && depth == 0 {
			lineGap = 4
		}
		line := ui.Row(c).AlignItems(ui.Start).Gap(lineGap)
		line.Children(func() {
			// Left Quiet.md floating [Type ::] drag & block menu micro-capsule handle.
			if !props.ReadOnly && depth <= 2 {
				e.renderBlockHandle(c, idx, blk, props, p, depth, isHovered, isFocused, menuOpen)
			}

			// Main block body
			body := ui.Column(c).Key("blk-body").Grow(1).Shrink(1).MinWidth(0)
			body.Children(func() {
				e.renderBlockContent(c, blk, props, p, depth)
			})
		})
	})
}

func handleTopMargin(blk *BlockNode, compact bool) float32 {
	if blk == nil {
		return 2
	}
	var m float32 = 2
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
	p theme.Palette,
	depth int,
	isHovered bool,
	isFocused bool,
	menuOpen bool,
) {
	showTypeBadge := !props.Compact && depth <= 1
	gutterW := float32(40)
	gutterH := float32(22)
	if !showTypeBadge {
		gutterW = 18
		gutterH = 22
	} else if depth > 0 {
		gutterW = 34
		gutterH = 20
	}

	topM := handleTopMargin(blk, props.Compact)
	handle := ui.ButtonBase(c.Key("blk-handle-"+blk.ID)).
		Label("块操作手柄").
		Size(gutterW, gutterH).
		Margin(topM, 0, 0, 0).
		Shrink(0).
		Radius(6).
		Row().
		Gap(2).
		Padding(0, 3).
		Justify(ui.Center).
		AlignItems(ui.Center).
		Cursor(ui.CursorGrab).
		KeepFocus().
		Drag(state.DragBlockPayload{NoteID: e.noteID, BlockIndex: idx})
	if handle.Dragging() {
		e.draggingBlockID = blk.ID
	}
	handleHovered := handle.Hovered()
	showHandle := isHovered || isFocused || menuOpen || handleHovered || handle.Dragging()

	if showHandle {
		if showTypeBadge {
			var bg ui.Color
			var borderCol ui.Color
			if handleHovered || menuOpen || handle.Dragging() {
				if p.Dark {
					bg = p.BgPillActive
				} else {
					bg = p.BgCardHover
				}
				borderCol = p.BorderStrong
			} else {
				if p.Dark {
					bg = p.BgElevated
				} else {
					bg = p.BgSubtle
				}
				borderCol = p.RingHairline
			}
			handle.Background(bg).Border(theme.BorderHairline, borderCol)
		} else if handleHovered || menuOpen {
			handle.Background(p.BgHover)
		}

		fgCol := p.TextSecondary
		if !isHovered && !handleHovered && !menuOpen && !handle.Dragging() {
			fgCol = p.TextTertiary
		}
		handle.Children(func() {
			if showTypeBadge {
				renderBlockTypeMiniBadge(c, blk, fgCol)
			}
			ui.Icon(c, lucide.GripVertical()).Size(11, 11).TextColor(fgCol)
		})
	}

	if handle.Clicked() {
		if e.blockMenuID == blk.ID {
			e.blockMenuID = ""
		} else {
			e.blockMenuID = blk.ID
		}
	}
	if menuOpen {
		e.renderBlockActionPopover(c, handle, blk, props, p)
	}
}

func renderBlockTypeMiniBadge(c *ui.Context, blk *BlockNode, col ui.Color) {
	if blk == nil {
		ui.Text(c, "T").FontSize(10).FontWeight(600).TextColor(col).SingleLine()
		return
	}
	switch blk.Type {
	case "paragraph":
		ui.Text(c, "T").FontSize(10.5).FontWeight(600).TextColor(col).SingleLine()
	case "heading":
		ui.Text(c, fmt.Sprintf("H%d", blk.HeadingLevel())).FontSize(9).FontWeight(700).TextColor(col).SingleLine()
	case "toggleHeading", "toggleBlock":
		ui.Icon(c, lucide.ChevronRight()).Size(11, 11).TextColor(col)
	case "taskList":
		ui.Icon(c, lucide.CheckSquare()).Size(10.5, 10.5).TextColor(col)
	case "bulletList":
		ui.Icon(c, lucide.List()).Size(11, 11).TextColor(col)
	case "orderedList":
		ui.Text(c, "1.").FontSize(9.5).FontWeight(600).TextColor(col).SingleLine()
	case "blockquote":
		ui.Icon(c, lucide.Quote()).Size(10, 10).TextColor(col)
	case "callout":
		ui.Icon(c, lucide.Sparkles()).Size(10.5, 10.5).TextColor(col)
	case "codeBlock":
		ui.Icon(c, lucide.Code()).Size(11, 11).TextColor(col)
	case "table":
		ui.Icon(c, lucide.Table()).Size(10.5, 10.5).TextColor(col)
	case "columnList":
		ui.Icon(c, lucide.Columns2()).Size(11, 11).TextColor(col)
	case "blockMath":
		ui.Icon(c, lucide.Sigma()).Size(10.5, 10.5).TextColor(col)
	case "horizontalRule":
		ui.Icon(c, lucide.Minus()).Size(11, 11).TextColor(col)
	case "moteImage":
		ui.Icon(c, lucide.Image()).Size(10.5, 10.5).TextColor(col)
	case "moteAttachment":
		ui.Icon(c, lucide.Paperclip()).Size(10.5, 10.5).TextColor(col)
	case "moteWhiteboard":
		ui.Icon(c, lucide.PenTool()).Size(10.5, 10.5).TextColor(col)
	default:
		ui.Text(c, "T").FontSize(10.5).FontWeight(600).TextColor(col).SingleLine()
	}
}

func (e *BlockEditor) renderBlockActionPopover(c *ui.Context, anchor ui.Element, blk *BlockNode, props contracts.BlockEditorProps, p theme.Palette) {
	open := true
	ui.PopoverBase(c, anchor, &open, func(panel ui.Element) {
		panel.AttachTo(anchor, ui.AnchorBottomStart, ui.AnchorTopStart).
			Margin(4, 0, 0, 0).
			Padding(6).
			MinWidth(188).
			Radius(10).
			Background(p.BgElevated).
			Border(0.5, p.Border).
			Shadow(0, 6, 18, 0, ui.RGBA(0, 0, 0, 0.12)).
			KeepFocus()
		panel.Children(func() {
			col := ui.Column(c).Gap(2)
			col.Children(func() {
				ui.Text(c, "转换为").FontSize(11).TextColor(p.TextTertiary).Padding(2, 8)
				conversions := []struct {
					label string
					kind  string
				}{
					{"正文", "paragraph"},
					{"标题 1", "h1"},
					{"标题 2", "h2"},
					{"标题 3", "h3"},
					{"折叠标题 2", "toggleH2"},
					{"折叠块", "toggleBlock"},
					{"待办列表", "taskList"},
					{"无序列表", "bulletList"},
					{"引用块", "blockquote"},
					{"提示块 Callout", "callout"},
					{"代码块", "codeBlock"},
					{"双栏布局", "columns2"},
				}
				convRow := ui.Row(c).Wrap().Gap(3).Padding(2, 4)
				convRow.Children(func() {
					for _, cv := range conversions {
						item := ui.ButtonBase(c.Key("conv-"+cv.kind)).
							Padding(3, 6).Radius(5).Cursor(ui.CursorPointer).
							Background(p.BgSubtle).KeepFocus()
						if item.Hovered() {
							item.Background(p.BgHover)
						}
						item.Children(func() {
							ui.Text(c, cv.label).FontSize(11.5).TextColor(p.Text).SingleLine()
						})
						if item.Clicked() {
							kind := cv.kind
							e.blockMenuID = ""
							e.mutateStructural(props, func() bool {
								nextID, ok := e.doc.ConvertBlock(blk.ID, kind)
								if ok {
									delete(e.richStates, blk.ID)
									e.focusedBlockID = nextID
									e.requestFocusBlockID = nextID
								}
								return ok
							})
						}
					}
				})

				ui.Box(c).Height(1).Background(p.BorderSubtle).MarginY(4)

				menuAction := func(icon *ui.SVG, label string, danger bool, fn func()) {
					btn := ui.ButtonBase(c.Key("blkact-"+label)).
						WidthPercent(100).
						Padding(5, 8).Radius(6).Gap(8).
						Justify(ui.Start).
						AlignItems(ui.Center).Cursor(ui.CursorPointer).
						KeepFocus()
					if btn.Hovered() {
						if danger {
							btn.Background(p.DangerSoft)
						} else {
							btn.Background(p.BgHover)
						}
					}
					fg := p.Text
					if danger {
						fg = p.Danger
					}
					btn.Children(func() {
						ui.Icon(c, icon).Size(13, 13).TextColor(fg)
						ui.Text(c, label).FontSize(12.5).TextColor(fg).SingleLine()
					})
					if btn.Clicked() {
						e.blockMenuID = ""
						fn()
					}
				}

				menuAction(lucide.Copy(), "复制块", false, func() {
					e.mutateStructural(props, func() bool {
						dupID, ok := e.doc.DuplicateBlock(blk.ID)
						if ok {
							e.requestFocusBlockID = dupID
						}
						return ok
					})
				})
				menuAction(lucide.ArrowUp(), "上移", false, func() {
					e.mutateStructural(props, func() bool {
						return e.doc.MoveBlockByID(blk.ID, -1)
					})
				})
				menuAction(lucide.ArrowDown(), "下移", false, func() {
					e.mutateStructural(props, func() bool {
						return e.doc.MoveBlockByID(blk.ID, +1)
					})
				})
				menuAction(lucide.Trash2(), "删除块", true, func() {
					e.mutateStructural(props, func() bool {
						nextID, ok := e.doc.DeleteBlock(blk.ID)
						if ok && nextID != "" {
							e.requestFocusBlockID = nextID
						}
						return ok
					})
				})
			})
		})
	})
	if !open {
		e.blockMenuID = ""
	}
}

// renderBlockContent dispatches rendering to the specialized GPU renderer for blk.Type.
func (e *BlockEditor) renderBlockContent(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, p theme.Palette, depth int) {
	switch blk.Type {
	case "paragraph":
		placeholder := ""
		if depth == 0 && len(e.doc.Blocks) == 1 && e.doc.Blocks[0].ID == blk.ID {
			placeholder = props.Placeholder
			if placeholder == "" {
				placeholder = "开始写作，输入 / 插入块，[[ 链接笔记…"
			}
		}
		e.renderRichTextBlock(c, blk, props, p, placeholder, 0, false)
	case "heading":
		lvl := blk.HeadingLevel()
		e.renderRichTextBlock(c, blk, props, p, fmt.Sprintf("标题 %d", lvl), lvl, false)
	case "toggleHeading":
		e.renderToggleContainer(c, blk, props, p, depth, true)
	case "toggleBlock":
		e.renderToggleContainer(c, blk, props, p, depth, false)
	case "bulletList":
		e.renderListBlock(c, blk, props, p, depth, "bullet")
	case "orderedList":
		e.renderListBlock(c, blk, props, p, depth, "ordered")
	case "taskList":
		e.renderListBlock(c, blk, props, p, depth, "task")
	case "blockquote":
		e.renderBlockquote(c, blk, props, p, depth)
	case "callout":
		e.renderCallout(c, blk, props, p, depth)
	case "codeBlock":
		e.renderCodeBlock(c, blk, props, p)
	case "horizontalRule":
		e.renderHorizontalRule(c, blk, props, p)
	case "blockMath":
		e.renderBlockMath(c, blk, props, p)
	case "table":
		e.renderTable(c, blk, props, p, depth)
	case "moteImage":
		e.renderImageBlock(c, blk, props, p)
	case "moteAttachment":
		e.renderAttachmentBlock(c, blk, props, p)
	case "moteWhiteboard":
		e.renderWhiteboardBlock(c, blk, props, p)
	case "columnList":
		e.renderColumnList(c, blk, props, p, depth)
	default:
		// Unrecognized block node preserved losslessly in RawJSON.
		box := ui.Row(c).
			Background(p.BgSubtle).
			Border(0.5, p.Border).
			Radius(6).
			Padding(6, 10).
			Gap(6).
			AlignItems(ui.Center)
		box.Children(func() {
			ui.Text(c, "未识别块").FontSize(11).TextColor(p.TextTertiary)
			ui.Text(c, blk.Type).Font("monospace").FontSize(11.5).TextColor(p.TextSecondary)
		})
	}
}

// --- RichText Block Renderer (Paragraph / Heading / Toggle Summary) ---

func (e *BlockEditor) getOrSyncRichState(blk *BlockNode, p theme.Palette) *blockRichState {
	st, ok := e.richStates[blk.ID]
	if !ok {
		st = newBlockRichState(blk.Inlines, p)
		e.richStates[blk.ID] = st
		return st
	}
	if st.darkCached != p.Dark {
		anchor, caret := st.doc.Selection()
		reg := newInlineRegistry()
		txt := InlinesToRichText(blk.Inlines, p, reg)
		st.reg = reg
		st.doc.SetText(txt)
		st.doc.SetSelection(anchor, caret)
		st.syncedVer = st.doc.Version()
		st.darkCached = p.Dark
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
	p theme.Palette,
	placeholder string,
	headingLevel int,
	checkedStrike bool,
) {
	e.renderRichTextBlockWithPad(c, blk, props, p, placeholder, headingLevel, checkedStrike, false)
}

func (e *BlockEditor) renderRichTextBlockWithPad(
	c *ui.Context,
	blk *BlockNode,
	props contracts.BlockEditorProps,
	p theme.Palette,
	placeholder string,
	headingLevel int,
	checkedStrike bool,
	tightVertical bool,
) {
	st := e.getOrSyncRichState(blk, p)
	metrics := theme.MetricsFor(props.Typography)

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
	}
	if props.Compact {
		topPad *= 0.5
		bottomPad *= 0.5
	}
	if tightVertical {
		topPad = 2
		bottomPad = 2
	}

	textCol := p.Text
	if checkedStrike {
		textCol = p.TextTertiary
	}

	rtTheme := &richtext.Theme{
		Text:           textCol,
		Muted:          p.TextTertiary,
		Link:           p.Link,
		Caret:          p.Primary,
		Selection:      p.Selection,
		CodeFont:       "monospace",
		CodeSize:       0.90,
		Code:           p.Text,
		CodeBackground: p.BgInlineCode,
		QuoteBar:       p.BorderStrong,
		QuoteText:      p.TextSecondary,
	}

	blockMatches := e.matchesForBlock(blk.ID)
	spansVer := e.findVersion*100000 + e.find.Current + 1

	opts := richtext.EditorOptions{
		Label:        blk.Type,
		Placeholder:  placeholder,
		ReadOnly:     props.ReadOnly,
		NoMarkdown:   true,
		NoScrollbar:  true,
		Font:         ui.Font{Size: fontSize, Weight: fontWeight, LineHeight: lineHeight},
		Theme:        rtTheme,
		SpansVersion: spansVer,
		TagStyle: func(tag string, s *ui.Span) {
			StyleNoteLinkSpan(tag, s, p)
		},
		Spans: func(paraIdx int, _ richtext.ParagraphStyle, spans []ui.Span) []ui.Span {
			if checkedStrike {
				for i := range spans {
					spans[i].Strikethrough = true
				}
			}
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
			return HighlightSpansForMatches(spans, paraStart, blockMatches, e.find.Current, p)
		},
		OnLink: func(rawURL string) {
			if strings.HasPrefix(rawURL, noteLinkScheme) {
				key := strings.TrimPrefix(rawURL, noteLinkScheme)
				if nl, ok := st.reg.noteLinks[key]; ok && e.deps.OnOpenNoteLink != nil {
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
				e.linkInputOpen = true
				e.linkInputBlockID = blk.ID
				e.linkInputText = st.doc.Formatting().Link
			}
		},
		OnKey: func(key ui.Key, mods ui.Modifiers) bool {
			return e.handleRichBlockKey(blk, st, key, mods, props, p)
		},
		OnCommand: func(name string) bool {
			return e.handleRichBlockCommand(c, blk, st, name, props, p)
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

		// Sync changes from richtext.Document back into AST.
		if ed.Changed() || st.doc.Version() != st.syncedVer {
			e.syncRichDocToAST(blk, st, props, p)
		}

		// Paint Quiet.md micro blue document/whiteboard icon right before every inline [[noteLink]].
		if hasAnyNoteLink(blk.Inlines) {
			drawFont := opts.Font
			drawPal := p
			ed.DrawOver(func(pt *ui.Painter, r ui.Rect) {
				e.drawInlineNoteLinkIcons(pt, r, st, drawFont, drawPal)
			})
		}

		// Inline 250ms hover preview hit-testing directly over resolved [[noteLink]] runs
		// inside the richtext paragraph (zero duplicate chips below the paragraph).
		if hasResolvedNoteLink(blk.Inlines) {
			e.trackInlineNoteLinkHover(c, blk, st, ed, opts.Font, p)
		}
	})
}

func (e *BlockEditor) syncRichDocToAST(blk *BlockNode, st *blockRichState, props contracts.BlockEditorProps, p theme.Palette) {
	before := e.doc.Clone()
	anchor, caret := st.doc.Selection()
	newInlines := RichTextToInlines(st.doc.Text(), p, st.reg)

	// 1. Check inline math shortcut ($...$)
	if converted, didMath := ConvertInlineMathShortcut(newInlines); didMath {
		blk.Inlines = converted
		e.history.Push(before, blk.ID, anchor, caret, "", e.now())
		e.rebuildRichStateFromAST(blk, p, -1)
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
				e.applyMarkdownShortcut(blk, sc, props, p)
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

func (e *BlockEditor) applyMarkdownShortcut(blk *BlockNode, sc MarkdownShortcutResult, props contracts.BlockEditorProps, p theme.Palette) {
	loc, ok := e.doc.FindBlock(blk.ID)
	if !ok || loc.List == nil {
		return
	}
	var next *BlockNode
	focusID := ""
	switch sc.TargetKind {
	case "h1", "h2", "h3", "h4":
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

func (e *BlockEditor) rebuildRichStateFromAST(blk *BlockNode, p theme.Palette, caretAt int) {
	reg := newInlineRegistry()
	txt := InlinesToRichText(blk.Inlines, p, reg)
	st, ok := e.richStates[blk.ID]
	if !ok {
		st = &blockRichState{doc: richtext.NewDocument(txt), reg: reg, darkCached: p.Dark}
		e.richStates[blk.ID] = st
	} else {
		st.reg = reg
		st.doc.SetText(txt)
		st.darkCached = p.Dark
	}
	if caretAt >= 0 {
		pos := min(caretAt, txt.Len())
		st.doc.SetSelection(pos, pos)
	}
	st.syncedVer = st.doc.Version()
}

func (e *BlockEditor) handleRichBlockKey(blk *BlockNode, st *blockRichState, key ui.Key, mods ui.Modifiers, props contracts.BlockEditorProps, p theme.Palette) bool {
	// 1. Active slash menu or noteLink menu intercepts navigation keys first.
	if e.slashMenu.open && e.slashMenu.blockID == blk.ID {
		if e.handleSlashMenuKey(key, props, p) {
			return true
		}
	}
	if e.linkMenu.open && e.linkMenu.blockID == blk.ID {
		if e.handleNoteLinkMenuKey(key, props, p) {
			return true
		}
	}

	// 2. Global editor shortcuts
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

	// 3. Enter splits block (Shift+Enter inserts hardBreak inside block via richtext default).
	if key == ui.KeyEnter && mods == 0 {
		e.splitRichBlockAtCaret(blk, st, props, p)
		return true
	}

	// 4. Backspace at offset 0 converts heading/list/quote or merges with previous sibling.
	if key == ui.KeyBackspace && mods == 0 {
		a, z := st.doc.Selection()
		if a == 0 && z == 0 {
			return e.handleBackspaceAtStart(blk, props, p)
		}
	}

	return false
}

func (e *BlockEditor) handleRichBlockCommand(c *ui.Context, blk *BlockNode, st *blockRichState, name string, props contracts.BlockEditorProps, p theme.Palette) bool {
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
		// Check clipboard PNG image first -> upload via deps.OnUploadBlob and insert moteImage!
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
		// Check if pasted text is a direct external image URL -> fetch via deps.OnFetchExternalImage!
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

func (e *BlockEditor) splitRichBlockAtCaret(blk *BlockNode, st *blockRichState, props contracts.BlockEditorProps, p theme.Palette) {
	before := e.doc.Clone()
	a, z := st.doc.Selection()
	lo, hi := min(a, z), max(a, z)
	full := st.doc.Text()
	leftText := full.Slice(0, lo)
	rightText := full.Slice(hi, full.Len())

	leftInlines := RichTextToInlines(leftText, p, st.reg)
	rightInlines := RichTextToInlines(rightText, p, st.reg)

	// If inside a listItem or taskItem, Enter inserts a new sibling item (or exits list if empty).
	if loc, ok := e.doc.FindBlock(blk.ID); ok && loc.Parent != nil {
		if loc.Parent.Type == "listItem" || loc.Parent.Type == "taskItem" {
			itemLoc, okItem := e.doc.FindBlock(loc.Parent.ID)
			if okItem && itemLoc.List != nil && itemLoc.Parent != nil {
				// Empty item at end exits list by inserting a paragraph after the list.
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
				// Split into a new listItem/taskItem
				e.history.Push(before, blk.ID, a, z, "", e.now())
				blk.Inlines = leftInlines
				e.rebuildRichStateFromAST(blk, p, len([]rune(InlinesPlainText(leftInlines))))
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
	e.rebuildRichStateFromAST(blk, p, lo)

	newP := &BlockNode{ID: nextBlockID(), Type: "paragraph", Inlines: rightInlines}
	e.doc.InsertBlockAfter(blk.ID, newP)
	e.requestFocusBlockID = newP.ID
	e.closeInlineMenus()
	e.emitChange(props)
}

func (e *BlockEditor) handleBackspaceAtStart(blk *BlockNode, props contracts.BlockEditorProps, p theme.Palette) bool {
	loc, ok := e.doc.FindBlock(blk.ID)
	if !ok || loc.List == nil {
		return false
	}
	// Heading -> convert back to paragraph on backspace at start.
	if blk.Type == "heading" {
		e.mutateStructural(props, func() bool {
			blk.Type = "paragraph"
			blk.Attrs = nil
			e.rebuildRichStateFromAST(blk, p, 0)
			return true
		})
		return true
	}
	// Merge with previous sibling paragraph/heading if both are inline-bearing.
	if loc.Index > 0 {
		prev := (*loc.List)[loc.Index-1]
		if prev != nil && (prev.Type == "paragraph" || prev.Type == "heading") {
			e.mutateStructural(props, func() bool {
				joinAt := utf8.RuneCountInString(InlinesPlainText(prev.Inlines))
				prev.Inlines = append(prev.Inlines, blk.Inlines...)
				*loc.List = slices.Delete(*loc.List, loc.Index, loc.Index+1)
				delete(e.richStates, blk.ID)
				e.rebuildRichStateFromAST(prev, p, joinAt)
				e.requestFocusBlockID = prev.ID
				return true
			})
			return true
		}
	}
	// Backspace at offset 0 of the very first top-level paragraph -> smoothly return focus to title when enabled.
	if loc.Parent == nil && loc.Index == 0 && blk.Type == "paragraph" && e.onBackspaceAtDocStart != nil {
		e.onBackspaceAtDocStart()
		return true
	}
	return false
}

// --- Toggle Heading & Toggle Block ---

func (e *BlockEditor) renderToggleContainer(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, p theme.Palette, depth int, isHeading bool) {
	ensureToggleChildren(blk)
	summary, content := blk.ToggleParts()
	open := blk.IsToggleOpen()

	topPad := toggleHeadingTopPad(blk, isHeading, props.Compact)
	col := ui.Column(c).Gap(2).Padding(topPad, 0, 0, 0)
	col.Children(func() {
		var parts ui.CollapsibleParts
		header := ui.Row(c).AlignItems(ui.Center).Gap(6)
		header.Children(func() {
			// Build CollapsibleBase INSIDE header so parts.Trigger sits horizontally
			// to the left of the heading title on the exact same row.
			parts = ui.CollapsibleBase(c, &open)
			trig := parts.Trigger.
				Size(24, 24).
				Radius(5).
				Justify(ui.Center).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer)
			if trig.Hovered() {
				trig.Background(p.BgHover)
			}
			deg := 90 * parts.Progress()
			trig.Children(func() {
				ui.Box(c).Size(14, 14).Draw(func(pt *ui.Painter, r ui.Rect) {
					drawChevronTriangle(pt, r, deg, p.TextSecondary)
				})
			})
			if trig.Changed() {
				nextOpen := open
				e.mutateStructural(props, func() bool {
					blk.SetToggleOpen(nextOpen)
					return true
				})
			}

			// Editable summary line aligned horizontally with the rotating disclosure triangle
			sumBox := ui.Column(c).Grow(1).Shrink(1).MinWidth(0)
			sumBox.Children(func() {
				lvl := 0
				ph := "折叠块标题"
				if isHeading {
					lvl = blk.HeadingLevel()
					ph = fmt.Sprintf("折叠标题 %d", lvl)
				}
				e.renderRichTextBlockWithPad(c, summary, props, p, ph, lvl, false, true)
			})
		})

		// Panel is invoked directly inside col (outside header) so nested child blocks flow below header.
		if panel := parts.Panel(func() {
			if content != nil {
				e.renderBlockList(c, &content.Children, props, p, depth+1)
			}
		}); panel != (ui.Element{}) {
			panel.Padding(2, 0, 4, 0).PaddingStart(8).
				BorderWidth(0, 0, 0, 1).BorderColor(p.BorderSubtle).MarginStart(11)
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
	// Normalize to [-pi, pi] and compute accurate Taylor/identity for 0..90 deg.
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

// --- Lists (Bullet / Ordered / Task) ---

func (e *BlockEditor) renderListBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, p theme.Palette, depth int, kind string) {
	start := blk.AttrInt("start", 1)
	col := ui.Column(c).Gap(3).PaddingStart(4)
	col.Children(func() {
		for idx, item := range blk.Children {
			if item == nil {
				continue
			}
			c.Key(item.ID)
			checked := kind == "task" && item.AttrBool("checked", false)
			row := ui.Row(c).AlignItems(ui.Start).Gap(8)
			row.Children(func() {
				switch kind {
				case "bullet":
					ui.Box(c).Width(16).Height(24).Shrink(0).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(5, 5).Radius(3).Background(p.TextSecondary)
					})
				case "ordered":
					ui.Text(c, fmt.Sprintf("%d.", start+idx)).
						FontSize(14).
						TextColor(p.TextSecondary).
						MinWidth(20).
						Padding(3, 0, 0, 0).
						SingleLine()
				case "task":
					cbVal := checked
					cbBox := ui.Box(c).Padding(4, 0, 0, 0).Shrink(0)
					cbBox.Children(func() {
						cb := renderTaskCheckbox(c, &cbVal, p)
						if cb.Changed() && !props.ReadOnly {
							nextChecked := cbVal
							e.mutateStructural(props, func() bool {
								item.SetAttr("checked", nextChecked)
								return true
							})
						}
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
							e.renderRichTextBlock(c, child, props, p, "", 0, checked)
						} else {
							e.renderBlockContent(c, child, props, p, depth+1)
						}
					}
				})
			})
		}
	})
}

func renderTaskCheckbox(c *ui.Context, checked *bool, p theme.Palette) ui.Element {
	tk := lobetheme.TokensOf(c)
	st := ui.CheckOff
	if *checked {
		st = ui.CheckOn
	}
	row := ui.CheckboxStateBase(c, &st).Cursor(ui.CursorPointer)
	if row.Changed() {
		*checked = st == ui.CheckOn
	}

	filled := st != ui.CheckOff
	border, bg := ui.Hex("#b8b8c0"), p.BgPaper
	if p.Dark {
		border = ui.RGBA(255, 255, 255, 0.28)
	}
	switch {
	case filled:
		border, bg = tk.Primary, tk.Primary
	case row.Hovered():
		if p.Dark {
			border = ui.RGBA(255, 255, 255, 0.45)
		} else {
			border = p.TextTertiary
		}
	}

	row.Children(func() {
		box := ui.Box(c).
			Size(15, 15).
			Radius(4).
			Border(1, border).
			Background(bg).
			TextColor(tk.PrimaryForeground).
			Center()
		box.Children(func() {
			if filled {
				ui.Icon(c, lucide.Check()).FontSize(11)
			}
		})
	})
	return row
}

// --- Blockquote & Callout ---

func (e *BlockEditor) renderBlockquote(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, p theme.Palette, depth int) {
	box := ui.Column(c).
		BorderWidth(0, 0, 0, 3).
		BorderColor(p.BorderStrong).
		PaddingStart(14).
		PaddingY(3)
	box.Children(func() {
		if len(blk.Children) == 0 {
			blk.Children = []*BlockNode{NewParagraphBlock("")}
		}
		e.renderBlockList(c, &blk.Children, props, p, depth+1)
	})
}

func (e *BlockEditor) renderCallout(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, p theme.Palette, depth int) {
	variant := normalizeCalloutVariant(blk.AttrString("variant"))
	emoji := blk.AttrString("emoji")
	if emoji == "" {
		emoji = defaultCalloutEmoji(variant)
	}
	tone := p.CalloutTone(variant)

	card := ui.Row(c).
		Background(tone.Bg).
		Border(0.5, tone.Border).
		Radius(8).
		Padding(10, 12).
		Gap(10).
		AlignItems(ui.Start)

	card.Children(func() {
		// Emoji button -> opens Quiet variant & emoji picker popover
		emojiBtn := ui.ButtonBase(c).
			Size(26, 26).Radius(6).Shrink(0).
			Justify(ui.Center).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).KeepFocus()
		if emojiBtn.Hovered() && !props.ReadOnly {
			emojiBtn.Background(p.BgHover)
		}
		emojiBtn.Children(func() {
			ui.Text(c, emoji).FontSize(16)
		})
		if emojiBtn.Clicked() && !props.ReadOnly {
			if e.calloutMenuID == blk.ID {
				e.calloutMenuID = ""
			} else {
				e.calloutMenuID = blk.ID
			}
		}
		if e.calloutMenuID == blk.ID && !props.ReadOnly {
			open := true
			ui.PopoverBase(c, emojiBtn, &open, func(panel ui.Element) {
				panel.AttachTo(emojiBtn, ui.AnchorBottomStart, ui.AnchorTopStart).
					Margin(4, 0, 0, 0).Padding(8).Radius(10).
					Background(p.BgElevated).Border(0.5, p.Border).
					Shadow(0, 6, 18, 0, ui.RGBA(0, 0, 0, 0.12)).
					KeepFocus()
				panel.Children(func() {
					col := ui.Column(c).Gap(8)
					col.Children(func() {
						// 4 variant pills
						vRow := ui.Row(c).Gap(4)
						vRow.Children(func() {
							for _, vName := range theme.CalloutVariantOrder {
								vt := p.CalloutTone(vName)
								pill := ui.ButtonBase(c).
									Padding(4, 8).Radius(6).Cursor(ui.CursorPointer).
									Background(vt.Bg).Border(0.5, vt.Border).KeepFocus()
								if vName == variant {
									pill.Border(1, vt.Accent)
								}
								pill.Children(func() {
									ui.Text(c, vt.Label).FontSize(11.5).TextColor(vt.Text)
								})
								if pill.Clicked() {
									nextVar := vName
									e.mutateStructural(props, func() bool {
										blk.SetAttr("variant", nextVar)
										blk.SetAttr("emoji", defaultCalloutEmoji(nextVar))
										return true
									})
									e.calloutMenuID = ""
								}
							}
						})
						// Quick emoji row
						eRow := ui.Row(c).Gap(4)
						eRow.Children(func() {
							for _, em := range calloutQuickEmojis {
								eb := ui.ButtonBase(c).Size(26, 26).Radius(5).Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).KeepFocus()
								if eb.Hovered() {
									eb.Background(p.BgHover)
								}
								eb.Children(func() {
									ui.Text(c, em).FontSize(14)
								})
								if eb.Clicked() {
									nextEm := em
									e.mutateStructural(props, func() bool {
										blk.SetAttr("emoji", nextEm)
										return true
									})
									e.calloutMenuID = ""
								}
							}
						})
					})
				})
			})
			if !open {
				e.calloutMenuID = ""
			}
		}

		// Callout body
		body := ui.Column(c).Grow(1).Shrink(1).MinWidth(0)
		body.Children(func() {
			if len(blk.Children) == 0 {
				blk.Children = []*BlockNode{NewParagraphBlock("")}
			}
			e.renderBlockList(c, &blk.Children, props, p, depth+1)
		})
	})
}

// --- Code Block & Mermaid Tri-Mode (Split / Preview / Code) ---

// quietCodeTheme builds a Quiet.md + lobe-mygo token palette for mygo/ui/editor syntax highlighting.
func quietCodeTheme(tk *lobetheme.Tokens, p theme.Palette) *mygoeditor.Theme {
	ct := &mygoeditor.Theme{Background: p.BgCode, Text: p.Text}
	if tk == nil {
		return ct
	}
	set := func(k mygoeditor.TokenKind, col ui.Color) { ct.Tokens[k] = mygoeditor.TokenStyle{Color: col} }
	for _, k := range []mygoeditor.TokenKind{mygoeditor.TokenText, mygoeditor.TokenVariable, mygoeditor.TokenEscape} {
		set(k, p.Text)
	}
	for _, k := range []mygoeditor.TokenKind{mygoeditor.TokenKeyword, mygoeditor.TokenOperator, mygoeditor.TokenPunctuation, mygoeditor.TokenConstant, mygoeditor.TokenHeading} {
		set(k, tk.Info)
	}
	for _, k := range []mygoeditor.TokenKind{mygoeditor.TokenString, mygoeditor.TokenRegexp, mygoeditor.TokenInserted, mygoeditor.TokenCode} {
		set(k, tk.Success)
	}
	for _, k := range []mygoeditor.TokenKind{mygoeditor.TokenProperty, mygoeditor.TokenNumber, mygoeditor.TokenTag, mygoeditor.TokenLink, mygoeditor.TokenDeleted} {
		set(k, tk.Volcano)
	}
	set(mygoeditor.TokenType, tk.Warning)
	set(mygoeditor.TokenFunction, tk.Geekblue)
	set(mygoeditor.TokenAttribute, tk.Purple)
	set(mygoeditor.TokenMeta, tk.TextQuaternary)
	set(mygoeditor.TokenInvalid, tk.Error)
	ct.Tokens[mygoeditor.TokenComment] = mygoeditor.TokenStyle{Color: tk.TextQuaternary, Italic: true}
	return ct
}

func codeLanguageName(lang string) string {
	if strings.EqualFold(strings.TrimSpace(lang), "mermaid") {
		return "Mermaid"
	}
	if l := mygoeditor.LanguageNamed(lang); l != nil {
		return l.Name
	}
	return "Plaintext"
}

func (e *BlockEditor) getOrSyncCodeState(blk *BlockNode, tk *lobetheme.Tokens, p theme.Palette, readOnly bool) *codeBlockState {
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
				Font:         ui.Font{Family: "monospace", Size: 13},
				LineHeight:   1.55,
				SoftWrap:     true,
				FitContent:   true,
				NoScrollbars: true,
				NoFolding:    true,
				ReadOnly:     readOnly,
				LineNumbers:  mygoeditor.LineNumbersOff,
				Theme:        quietCodeTheme(tk, p),
				Placeholder:  "输入代码…",
			},
			mermaidMode: 0, // default Split (分栏) for Mermaid
			lastCode:    src,
			lastLang:    lang,
		}
		e.codeStates[blk.ID] = st
		return st
	}
	st.edState.ReadOnly = readOnly
	st.edState.Theme = quietCodeTheme(tk, p)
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

func (e *BlockEditor) renderCodeBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, p theme.Palette) {
	tk := theme.TokensOf(c)
	lang := tiptap.NormalizeCodeLanguage(blk.AttrString("language"))
	st := e.getOrSyncCodeState(blk, tk, p, props.ReadOnly)
	isMermaid := lang == "mermaid"

	card := ui.Column(c).
		Background(p.BgCode).
		Border(0.5, p.BorderCode).
		Radius(8).
		Clip()

	card.Children(func() {
		// Header bar
		hdr := ui.Row(c).
			Background(p.BgCodeHeader).
			BorderWidth(0, 0, 0.5, 0).
			BorderColor(p.BorderCode).
			Padding(5, 10).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(8)
		hdr.Children(func() {
			left := ui.Row(c).AlignItems(ui.Center).Gap(8)
			left.Children(func() {
				if props.ReadOnly {
					ui.Text(c, codeLanguageName(lang)).FontSize(11.5).TextColor(p.TextSecondary)
				} else {
					selectedLang := lang
					sel := field.Select(c, &selectedLang, field.SelectProps{
						Options: supportedCodeLanguages,
						Variant: field.InputBorderless,
						Size:    lobetheme.Small,
					})
					if sel.Changed() && selectedLang != lang {
						nextLang := selectedLang
						e.mutateStructural(props, func() bool {
							blk.SetAttr("language", nextLang)
							return true
						})
					}
				}
			})

			right := ui.Row(c).AlignItems(ui.Center).Gap(6)
			right.Children(func() {
				if isMermaid {
					action.Segmented(c, &st.mermaidMode, []string{"分栏", "预览", "代码"}, action.SegmentedProps{
						Variant: action.SegmentedFilled,
						Size:    lobetheme.Small,
					})
				}
				copied := c.Now().Before(st.copiedUntil)
				copyLabel := "复制"
				copyIcon := lucide.Copy()
				if copied {
					copyLabel = "已复制"
					copyIcon = lucide.Check()
					c.After(st.copiedUntil.Sub(c.Now()))
				}
				copyBtn := ui.ButtonBase(c).
					Padding(3, 7).Radius(5).Gap(4).
					AlignItems(ui.Center).Cursor(ui.CursorPointer)
				if copyBtn.Hovered() {
					copyBtn.Background(p.BgHover)
				}
				copyBtn.Children(func() {
					ui.Icon(c, copyIcon).Size(12, 12).TextColor(p.TextSecondary)
					ui.Text(c, copyLabel).FontSize(11).TextColor(p.TextSecondary).SingleLine()
				})
				if copyBtn.Clicked() {
					c.WriteClipboard(blk.CodeText())
					st.copiedUntil = c.Now().Add(1500 * time.Millisecond)
				}
			})
		})

		// Body
		cardW := card.Bounds().W
		if cardW <= 0 {
			cardW = float32(max(460, props.PaperWidth-48))
		}
		renderCodeEditor := func(parent ui.Element) {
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
			_ = parent
		}

		if isMermaid {
			renderer := e.activeRenderer(props)
			src := blk.CodeText()
			switch st.mermaidMode {
			case 0: // 分栏 (Split: code + live preview)
				split := ui.Row(c).AlignItems(ui.Stretch)
				split.Children(func() {
					leftPane := ui.Column(c).Grow(1).Shrink(1).Basis(0).Padding(10).
						BorderWidth(0, 0.5, 0, 0).BorderColor(p.BorderCode)
					leftPane.Children(func() {
						renderCodeEditor(leftPane)
					})
					rightPane := ui.Column(c).Grow(1).Shrink(1).Basis(0).Padding(12).
						Background(p.BgPaper).AlignItems(ui.Center).Justify(ui.Center)
					rightPane.Children(func() {
						renderer.RenderMermaid(c, src, max(180, cardW/2-28), p.Dark)
					})
				})
			case 1: // 预览 (Preview only)
				prev := ui.Column(c).Padding(14).Background(p.BgPaper).AlignItems(ui.Center)
				prev.Children(func() {
					renderer.RenderMermaid(c, src, max(240, cardW-28), p.Dark)
				})
			default: // 代码 (Code only)
				edWrap := ui.Column(c).Padding(10)
				edWrap.Children(func() {
					renderCodeEditor(edWrap)
				})
			}
		} else {
			edWrap := ui.Column(c).Padding(10)
			edWrap.Children(func() {
				renderCodeEditor(edWrap)
			})
		}
	})
}

// --- Horizontal Rule ---

func (e *BlockEditor) renderHorizontalRule(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, p theme.Palette) {
	wrap := ui.Box(c).PaddingY(10)
	wrap.Children(func() {
		ui.Box(c).Height(1).Background(p.Border)
	})
}

// --- Block Math & Quiet Edit Popover ---

func (e *BlockEditor) renderBlockMath(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, p theme.Palette) {
	latex := blk.AttrString("latex")
	renderer := e.activeRenderer(props)
	empty := strings.TrimSpace(latex) == ""

	// RenderBlockMath already paints its own Quiet paper frame; avoid adding a second outer border/padding.
	box := ui.ButtonBase(c).
		WidthPercent(100).
		Radius(8).
		Justify(ui.Center).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer)
	if empty {
		box.Background(p.BgSubtle).Border(0.5, p.BorderSubtle).Padding(12, 16)
	}
	if box.Hovered() && !props.ReadOnly {
		box.Background(p.BgHover)
	}
	maxW := box.Bounds().W
	if maxW <= 0 {
		maxW = float32(max(360, props.PaperWidth-64))
	}
	box.Children(func() {
		if empty {
			ui.Text(c, "点击输入 LaTeX 块级公式…").FontSize(13).TextColor(p.TextTertiary)
		} else {
			renderer.RenderBlockMath(c, latex, maxW, p.Dark)
		}
	})

	if box.Clicked() && !props.ReadOnly {
		e.mathEditBlockID = blk.ID
		e.mathEditLatex = latex
	}

	if e.mathEditBlockID == blk.ID && !props.ReadOnly {
		open := true
		ui.PopoverBase(c, box, &open, func(panel ui.Element) {
			panel.AttachTo(box, ui.AnchorBottom, ui.AnchorTop).
				Margin(6, 0, 0, 0).Padding(12).MinWidth(360).MaxWidth(520).Radius(10).
				Background(p.BgElevated).Border(0.5, p.Border).
				Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.14))
			panel.Children(func() {
				col := ui.Column(c).Gap(8)
				col.Children(func() {
					hdr := ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center)
					hdr.Children(func() {
						ui.Text(c, "编辑块级公式 (LaTeX)").FontSize(12).FontWeight(500).TextColor(p.TextSecondary)
						doneBtn := action.Button(c, "完成", action.ButtonProps{Variant: action.Primary, Size: lobetheme.Small})
						if doneBtn.Clicked() {
							open = false
						}
					})
					ta := ui.TextAreaBase(c, &e.mathEditLatex).
						Font("monospace").FontSize(13).TextColor(p.Text).
						Background(p.BgCode).Border(0.5, p.BorderCode).
						Radius(6).Padding(8).Lines(2, 6).
						Placeholder(`\int_{-\infty}^{\infty} e^{-x^2}\,dx = \sqrt{\pi}`)
					if ta.Changed() {
						nextLatex := e.mathEditLatex
						e.mutateCoalesced(props, "math:"+blk.ID, func() bool {
							blk.SetAttr("latex", nextLatex)
							return true
						})
					}
					if strings.TrimSpace(e.mathEditLatex) != "" {
						prevBox := ui.Column(c).Padding(8).Radius(6).Background(p.BgPaper).Border(0.5, p.BorderSubtle).AlignItems(ui.Center)
						prevBox.Children(func() {
							renderer.RenderBlockMath(c, e.mathEditLatex, 440, p.Dark)
						})
					}
				})
			})
		})
		if !open {
			e.mathEditBlockID = ""
		}
	}
}

// --- Table Block (Editable Cells + Add/Delete Rows & Columns) ---

func (e *BlockEditor) renderTable(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, p theme.Palette, depth int) {
	if len(blk.Children) == 0 {
		blk.Children = NewTableBlock(2, 2).Children
	}
	outer := ui.Column(c).Gap(4)
	showControls := !props.ReadOnly && (outer.Hovered() || outer.FocusWithin())

	outer.Children(func() {
		if !props.ReadOnly {
			ctrlRow := ui.Row(c).Height(22).Justify(ui.End).AlignItems(ui.Center).Gap(4)
			if showControls {
				ctrlRow.Children(func() {
					miniBtn := func(label string, fn func()) {
						b := ui.ButtonBase(c).Padding(2, 6).Radius(4).Background(p.BgSubtle).Border(0.5, p.Border).Cursor(ui.CursorPointer).KeepFocus()
						if b.Hovered() {
							b.Background(p.BgHover)
						}
						b.Children(func() {
							ui.Text(c, label).FontSize(11).TextColor(p.TextSecondary).SingleLine()
						})
						if b.Clicked() {
							e.mutateStructural(props, func() bool {
								fn()
								return true
							})
						}
					}
					miniBtn("+ 行", func() { AddTableRow(blk) })
					miniBtn("+ 列", func() { AddTableColumn(blk) })
					if len(blk.Children) > 1 {
						miniBtn("− 行", func() { DeleteTableRow(blk, len(blk.Children)-1) })
					}
					if len(blk.Children[0].Children) > 1 {
						miniBtn("− 列", func() { DeleteTableColumn(blk, len(blk.Children[0].Children)-1) })
					}
				})
			}
		}

		grid := ui.Column(c).
			Border(0.5, p.Border).
			Radius(6).
			Clip()
		grid.Children(func() {
			for rIdx, rowNode := range blk.Children {
				if rowNode == nil {
					continue
				}
				c.Key(rowNode.ID)
				rowEl := ui.Row(c).AlignItems(ui.Stretch)
				if rIdx > 0 {
					rowEl.BorderWidth(0.5, 0, 0, 0).BorderColor(p.Border)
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
							cellEl.Background(p.BgSubtle)
						}
						if cIdx > 0 {
							cellEl.BorderWidth(0, 0, 0, 0.5).BorderColor(p.Border)
						}
						cellEl.Children(func() {
							if len(cell.Children) == 0 {
								cell.Children = []*BlockNode{NewParagraphBlock("")}
							}
							for _, ch := range cell.Children {
								if ch.Type == "paragraph" {
									e.renderRichTextBlock(c, ch, props, p, "", 0, false)
								} else {
									e.renderBlockContent(c, ch, props, p, depth+1)
								}
							}
						})
					}
				})
			}
		})
	})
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

// --- Image Block (CAS Bitmap + lobe-mygo Lightbox + Caption) ---

func (e *BlockEditor) renderImageBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, p theme.Palette) {
	sha := blk.AttrString("sha256")
	caption := blk.AttrString("caption")
	w := float32(blk.AttrInt("width", 0))
	h := float32(blk.AttrInt("height", 0))

	col := ui.Column(c).Gap(6).AlignItems(ui.Center).PaddingY(4)
	col.Children(func() {
		var bmp *ui.Bitmap
		if sha != "" && e.deps.GetBlobBitmap != nil {
			bmp = e.deps.GetBlobBitmap(sha, 1600)
		}
		if bmp != nil {
			dispW := w
			dispH := h
			if dispW > float32(props.PaperWidth-48) && props.PaperWidth > 120 {
				ratio := float32(props.PaperWidth-48) / dispW
				dispW *= ratio
				dispH *= ratio
			}
			display.Image(c, bmp, display.ImageProps{
				Width:   dispW,
				Height:  dispH,
				Contain: true,
				Variant: display.ImageOutlined,
				Alt:     caption,
			})
		} else {
			ph := ui.Row(c).
				Height(120).MinWidth(260).
				Background(p.BgSubtle).
				Border(0.5, p.Border).
				Radius(8).
				Justify(ui.Center).
				AlignItems(ui.Center).
				Gap(8).PaddingX(16)
			ph.Children(func() {
				ui.Icon(c, lucide.Image()).Size(18, 18).TextColor(p.TextTertiary)
				label := "图片加载中…"
				if sha == "" {
					label = "空图片块"
				}
				ui.Text(c, label).FontSize(12.5).TextColor(p.TextTertiary)
			})
		}

		if props.ReadOnly {
			if strings.TrimSpace(caption) != "" {
				ui.Text(c, caption).FontSize(12).TextColor(p.TextTertiary)
			}
		} else {
			capVal := caption
			capIn := ui.TextInputBase(c, &capVal).
				FontSize(12).TextColor(p.TextSecondary).
				Placeholder("添加图片说明…").PlaceholderColor(p.TextFaint).
				Padding(2, 6).MinWidth(180)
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

// --- Attachment Block ---

func (e *BlockEditor) renderAttachmentBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, p theme.Palette) {
	filename := blk.AttrString("filename")
	if filename == "" {
		filename = "未命名附件"
	}
	sizeBytes := blk.AttrInt64("sizeBytes", 0)
	mimeType := blk.AttrString("mimeType")

	card := ui.Row(c).
		Background(p.BgSubtle).
		Border(0.5, p.Border).
		Radius(8).
		Padding(10, 12).
		Gap(10).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween)
	card.Children(func() {
		left := ui.Row(c).AlignItems(ui.Center).Gap(10)
		left.Children(func() {
			ui.Box(c).Size(32, 32).Radius(6).Background(p.BgPaper).Border(0.5, p.BorderSubtle).
				Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.Paperclip()).Size(15, 15).TextColor(p.TextSecondary)
			})
			meta := ui.Column(c).Gap(2)
			meta.Children(func() {
				ui.Text(c, filename).FontSize(13.5).FontWeight(500).TextColor(p.Text).SingleLine()
				sub := formatBytes(sizeBytes)
				if mimeType != "" {
					sub += " · " + mimeType
				}
				ui.Text(c, sub).FontSize(11.5).TextColor(p.TextTertiary).SingleLine()
			})
		})
		if !props.ReadOnly {
			del := ui.ButtonBase(c).Padding(4, 6).Radius(5).Cursor(ui.CursorPointer)
			if del.Hovered() {
				del.Background(p.DangerSoft)
			}
			del.Children(func() {
				ui.Icon(c, lucide.Trash2()).Size(13, 13).TextColor(p.TextTertiary)
			})
			if del.Clicked() {
				e.mutateStructural(props, func() bool {
					_, ok := e.doc.DeleteBlock(blk.ID)
					return ok
				})
			}
		}
	})
}

// --- Embedded Whiteboard Block (Quiet Dot-Grid Card + Hover Toolbar) ---

func (e *BlockEditor) renderWhiteboardBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, p theme.Palette) {
	wbID := blk.AttrString("whiteboardId")
	title := blk.AttrString("title")
	height := float32(clampInt(blk.AttrInt("height", 320), 180, 720))

	summaryTitle := title
	elemCount := 0
	attachedCount := 0
	if wbID != "" && e.deps.GetWhiteboardSummary != nil {
		if sum, ok := e.deps.GetWhiteboardSummary(wbID); ok && sum != nil {
			if strings.TrimSpace(sum.Title) != "" {
				summaryTitle = sum.Title
			}
			elemCount = sum.ElementCount
			attachedCount = len(sum.AttachedNoteIDs)
		}
	}
	if strings.TrimSpace(summaryTitle) == "" {
		summaryTitle = "未命名白板"
	}

	card := ui.Column(c).
		Background(p.WhiteboardBg).
		Border(0.5, p.Border).
		Radius(10).
		Clip()
	hovered := card.Hovered() || card.FocusWithin()

	card.Children(func() {
		// Top Quiet bar with title + hover actions (Edit Modal / Height / Remove)
		topBar := ui.Row(c).
			Background(p.BgElevated).
			BorderWidth(0, 0, 0.5, 0).
			BorderColor(p.BorderSubtle).
			Padding(6, 12).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(8)
		topBar.Children(func() {
			left := ui.Row(c).AlignItems(ui.Center).Gap(6)
			left.Children(func() {
				ui.Icon(c, lucide.PenTool()).Size(13, 13).TextColor(p.TextSecondary)
				ui.Text(c, summaryTitle).FontSize(12.5).FontWeight(500).TextColor(p.Text).SingleLine()
				if elemCount > 0 || attachedCount > 0 {
					ui.Text(c, fmt.Sprintf("%d 元素 · %d 关联笔记", elemCount, attachedCount)).
						FontSize(11).TextColor(p.TextTertiary).SingleLine()
				}
			})

			right := ui.Row(c).AlignItems(ui.Center).Gap(4)
			right.Children(func() {
				// Place hover-only controls to the LEFT of the primary "编辑画板" button so
				// hovering never shifts the primary action button out from under the pointer.
				// Key dynamic siblings explicitly so editBtn keeps its stable identity across hover transitions.
				if !props.ReadOnly && hovered {
					for _, presetH := range []int{240, 360, 480} {
						hVal := presetH
						c.Key("wb_h_" + itoa(hVal))
						hBtn := ui.ButtonBase(c).Padding(2, 5).Radius(4).Cursor(ui.CursorPointer)
						if int(height) == hVal {
							hBtn.Background(p.BgActive)
						} else if hBtn.Hovered() {
							hBtn.Background(p.BgHover)
						}
						hBtn.Children(func() {
							ui.Text(c, itoa(hVal)).FontSize(10.5).TextColor(p.TextTertiary)
						})
						if hBtn.Clicked() {
							e.mutateStructural(props, func() bool {
								blk.SetAttr("height", hVal)
								return true
							})
						}
					}
					c.Key("wb_rm")
					rmBtn := ui.ButtonBase(c).Padding(3, 5).Radius(4).Cursor(ui.CursorPointer)
					if rmBtn.Hovered() {
						rmBtn.Background(p.DangerSoft)
					}
					rmBtn.Children(func() {
						ui.Icon(c, lucide.Trash2()).Size(12, 12).TextColor(p.Danger)
					})
					if rmBtn.Clicked() {
						e.mutateStructural(props, func() bool {
							_, ok := e.doc.DeleteBlock(blk.ID)
							return ok
						})
					}
				}
				if e.deps.OnOpenWhiteboardModal != nil && wbID != "" {
					c.Key("wb_edit_btn")
					editBtn := ui.ButtonBase(c).
						Padding(3, 8).Radius(5).Gap(4).
						Background(p.PrimarySoft).
						AlignItems(ui.Center).Cursor(ui.CursorPointer)
					if editBtn.Hovered() {
						editBtn.Background(p.Primary.Alpha(0.18))
					}
					editBtn.Children(func() {
						ui.Icon(c, lucide.Maximize2()).Size(11, 11).TextColor(p.Primary)
						ui.Text(c, "编辑画板").FontSize(11.5).FontWeight(500).TextColor(p.Primary).SingleLine()
					})
					if editBtn.Clicked() {
						e.deps.OnOpenWhiteboardModal(wbID)
					}
				}
			})
		})

		// Whiteboard canvas preview surface
		body := ui.Box(c).Height(height).Justify(ui.Center).AlignItems(ui.Center)
		if e.deps.RenderEmbeddedWhiteboard != nil && wbID != "" {
			body.Children(func() {
				e.deps.RenderEmbeddedWhiteboard(c, wbID, height)
			})
		} else {
			// Quiet dot-grid preview card fallback when RenderEmbeddedWhiteboard is not injected.
			body.Draw(func(pt *ui.Painter, r ui.Rect) {
				const step = float32(20)
				for y := r.Y + 12; y < r.Y+r.H-6; y += step {
					for x := r.X + 12; x < r.X+r.W-6; x += step {
						pt.Fill(ui.Rect{X: x, Y: y, W: 1.5, H: 1.5}, p.WhiteboardDot, 1)
					}
				}
			})
			body.Children(func() {
				cardInner := ui.Column(c).
					Background(p.BgElevated.Alpha(0.92)).
					Border(0.5, p.Border).
					Radius(8).
					Padding(12, 18).
					Gap(6).
					AlignItems(ui.Center)
				cardInner.Children(func() {
					ui.Icon(c, lucide.PenTool()).Size(20, 20).TextColor(p.TextSecondary)
					ui.Text(c, summaryTitle).FontSize(14).FontWeight(500).TextColor(p.Text)
					ui.Text(c, fmt.Sprintf("原生白板 · %d 个画布元素", elemCount)).FontSize(11.5).TextColor(p.TextTertiary)
				})
			})
		}
	})
}

// --- Inline Math & NoteLink Helpers ---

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

func (e *BlockEditor) buildInlineNoteLinkLayout(st *blockRichState, font ui.Font, width float32, p theme.Palette) (*ui.TextLayout, []inlineNoteLinkHit) {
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
				sp.Font = "monospace"
				sp.Size = font.Size * 0.90
				sp.Radius = max(3, sp.Size/4)
			}
			if r.Attributes.Tag != "" {
				StyleNoteLinkSpan(r.Attributes.Tag, &sp, p)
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

func (e *BlockEditor) drawInlineNoteLinkIcons(pt *ui.Painter, r ui.Rect, st *blockRichState, font ui.Font, p theme.Palette) {
	if r.W <= 0 {
		return
	}
	tl, hits := e.buildInlineNoteLinkLayout(st, font, r.W, p)
	if tl == nil || len(hits) == 0 {
		return
	}
	iconSz := min(float32(13), max(float32(11), font.Size*0.78))
	unresCol, _ := unresolvedNoteLinkColors(p.Dark)
	for _, h := range hits {
		rects := tl.SelectionRects(ui.TextInputRange{Start: h.startU16, End: h.endU16})
		if len(rects) == 0 {
			continue
		}
		first := rects[0]
		iconSVG := lucide.FileText()
		if h.isWhiteboard {
			iconSVG = lucide.PenTool()
		}
		col := p.Link
		if !h.resolved {
			col = unresCol
		}
		ix := r.X + first.X - noteLinkIconPadStart + 0.5
		iy := r.Y + first.Y + (first.H-iconSz)/2 + 0.5
		pt.Icon(iconSVG, ui.Rect{X: ix, Y: iy, W: iconSz, H: iconSz}, col)
	}
}

// trackInlineNoteLinkHover performs pixel-accurate hover hit-testing directly over
// resolved [[noteLink]] runs (including their leading blue micro-icon) inside a richtext.EditorBase
// paragraph, scheduling a 250ms Quiet preview card without rendering any duplicate chips below the paragraph.
func (e *BlockEditor) trackInlineNoteLinkHover(c *ui.Context, blk *BlockNode, st *blockRichState, ed ui.Element, font ui.Font, p theme.Palette) {
	prefix := blk.ID + ":"
	if !ed.Hovered() {
		if strings.HasPrefix(e.hoverNoteKey, prefix) {
			e.hoverNoteKey = ""
			e.hoverNoteTargetID = ""
		}
		return
	}
	px, py, ok := ed.PointerPosition()
	bounds := ed.Bounds()
	if !ok || bounds.W <= 0 {
		return
	}

	tl, hits := e.buildInlineNoteLinkLayout(st, font, bounds.W, p)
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
		e.hoverNoteKey = ""
		e.hoverNoteTargetID = ""
	}
}

// renderNoteLinkHoverOverlay renders the 250ms Quiet hover preview card directly under the
// hovered inline [[noteLink]] pill.
func (e *BlockEditor) renderNoteLinkHoverOverlay(c *ui.Context, p theme.Palette) {
	if e.hoverNoteKey == "" || e.hoverNoteTargetID == "" {
		return
	}
	if c.Now().Sub(e.hoverNoteSince) < 250*time.Millisecond {
		return
	}
	note, ok := e.findLinkableNoteByID(e.hoverNoteTargetID)
	if !ok {
		return
	}
	ui.Overlay(c, func() {
		left := max(float32(12), e.hoverNoteRect.X)
		top := max(float32(12), e.hoverNoteRect.Y+e.hoverNoteRect.H+6)
		winW, winH := c.Size()
		if winW > 0 && left+320 > winW-12 {
			left = max(float32(12), winW-320-12)
		}
		if winH > 0 && top+110 > winH-12 {
			if above := e.hoverNoteRect.Y - 110 - 6; above >= 12 {
				top = above
			} else {
				top = max(float32(12), winH-110-12)
			}
		}
		panel := ui.Column(c).
			Absolute().
			Left(left).
			Top(top).
			MinWidth(220).
			MaxWidth(320).
			Padding(10, 12).
			Gap(4).
			Radius(10).
			Background(p.BgElevated).
			Border(0.5, p.Border).
			Shadow(0, 6, 18, 0, ui.RGBA(0, 0, 0, 0.12))
		panel.Children(func() {
			ui.Text(c, note.Title).FontSize(13).FontWeight(600).TextColor(p.Text)
			if note.FolderPath != "" {
				ui.Text(c, note.FolderPath).FontSize(11).TextColor(p.TextTertiary)
			}
			if strings.TrimSpace(note.Excerpt) != "" {
				ui.Text(c, note.Excerpt).FontSize(12).TextColor(p.TextSecondary)
			}
		})
	})
}
