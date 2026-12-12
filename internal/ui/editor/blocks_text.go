package editor

import (
	"fmt"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/assets"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
)

var calloutQuickEmojis = []string{"ℹ️", "💡", "⚠️", "📝", "✨", "📌", "🔥", "✅"}

var calloutQuickEmojiNames = []string{"Info", "Idea", "Warning", "Note", "Highlight", "Pin", "Important", "Done"}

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

// --- RichText Block Renderer (Paragraph / Heading / Toggle Summary) ---

func (e *BlockEditor) getOrSyncRichState(blk *BlockNode) *blockRichState {
	dark := theme.Dark()
	st, ok := e.richStates[blk.ID]
	if !ok {
		st = newBlockRichState(blk.Inlines)
		st.lastUsedFrame = e.frameSeq
		e.richStates[blk.ID] = st
		return st
	}
	st.lastUsedFrame = e.frameSeq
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
	clear(e.dirtyRichIDs)
	clear(e.dirtyCodeIDs)
}

type richBlockRenderOpts struct {
	placeholder   string
	headingLevel  int
	checkedStrike bool
	tightVertical bool
	tableCell     bool
	tableHeader   bool
	tableAlign    string
}

func (e *BlockEditor) renderRichTextBlock(
	c *ui.Context,
	blk *BlockNode,
	props contracts.BlockEditorProps,
	placeholder string,
	headingLevel int,
	checkedStrike bool,
) {
	e.renderRichTextBlockOpts(c, blk, props, richBlockRenderOpts{
		placeholder:   placeholder,
		headingLevel:  headingLevel,
		checkedStrike: checkedStrike,
	})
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
	e.renderRichTextBlockOpts(c, blk, props, richBlockRenderOpts{
		placeholder:   placeholder,
		headingLevel:  headingLevel,
		checkedStrike: checkedStrike,
		tightVertical: tightVertical,
	})
}

func (e *BlockEditor) renderTableCellParagraph(
	c *ui.Context,
	blk *BlockNode,
	props contracts.BlockEditorProps,
	isHeader bool,
) {
	e.renderTableCellParagraphAligned(c, blk, props, isHeader, "")
}

func (e *BlockEditor) renderTableCellParagraphAligned(
	c *ui.Context,
	blk *BlockNode,
	props contracts.BlockEditorProps,
	isHeader bool,
	align string,
) {
	e.renderRichTextBlockOpts(c, blk, props, richBlockRenderOpts{
		tableCell:   true,
		tableHeader: isHeader,
		tableAlign:  align,
	})
}

func (e *BlockEditor) renderRichTextBlockOpts(
	c *ui.Context,
	blk *BlockNode,
	props contracts.BlockEditorProps,
	ro richBlockRenderOpts,
) {
	placeholder := ro.placeholder
	headingLevel := ro.headingLevel
	checkedStrike := ro.checkedStrike
	tightVertical := ro.tightVertical

	st := e.getOrSyncRichState(blk)
	if st.reg != nil {
		if e.inlineMathEditBlockID == blk.ID {
			st.reg.activeMathKey = e.inlineMathEditKey
		} else {
			st.reg.activeMathKey = ""
		}
	}
	metrics := contracts.DefaultTypographyMetrics()

	fontSize := metrics.BodySize
	fontWeight := 400
	lineHeight := metrics.LineHeight
	topPad := float32(3)
	bottomPad := float32(3)
	if ro.tableCell {
		fontSize = max(13, metrics.BodySize-1)
		lineHeight = 1.45
		topPad = 0
		bottomPad = 0
		if ro.tableHeader {
			fontWeight = 600
		}
	}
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
		fontWeight = int(metrics.HeadingWeight)
		lineHeight = 1.44
		topPad = 4
		bottomPad = 2
	}
	if st.reg != nil {
		st.reg.mathFontSize = fontSize
		if len(st.reg.inlineMaths) > 0 && st.mathFontSize != fontSize {
			anchor, caret := st.doc.Selection()
			reg := newInlineRegistry()
			reg.mathFontSize = fontSize
			reg.activeMathKey = st.reg.activeMathKey
			txt := InlinesToRichText(blk.Inlines, reg)
			st.reg = reg
			st.doc.SetText(txt)
			st.doc.SetSelection(anchor, caret)
			st.syncedVer = st.doc.Version()
			st.spansVersion++
			st.mathFontSize = fontSize
		} else if st.mathFontSize == 0 {
			st.mathFontSize = fontSize
		}
	}
	if tightVertical {
		topPad = 2
		bottomPad = 2
	}
	if props.Compact {
		topPad *= 0.5
		bottomPad *= 0.5
	}

	e.ensureFrameRTThemes()
	rtTheme := e.frameRTThemeNormal
	if checkedStrike {
		rtTheme = e.frameRTThemeTodoDone
	}

	blockMatches := e.matchesForBlock(blk.ID)
	isTemplateDoc := strings.HasPrefix(props.NoteID, "tpl:") || strings.HasPrefix(e.noteID, "tpl:")
	hasCommentMarks := blockHasAnyCommentMark(blk)
	spansVer := 1
	if len(blockMatches) > 0 || st.hadFindMatches {
		spansVer += e.findVersion * 100000
		activeLocal := -1
		if len(blockMatches) > 0 &&
			e.find.Current >= blockMatches[0].GlobalIndex &&
			e.find.Current <= blockMatches[len(blockMatches)-1].GlobalIndex {
			for i, m := range blockMatches {
				if m.GlobalIndex == e.find.Current {
					activeLocal = i
					break
				}
			}
		}
		if activeLocal >= 0 {
			spansVer += (activeLocal + 1) * 31
			st.hadActiveFindMatch = true
		} else if st.hadActiveFindMatch {
			st.hadActiveFindMatch = false
		}
		st.hadFindMatches = len(blockMatches) > 0
	}
	if hasCommentMarks || st.hadCommentMarks {
		cVer := e.frameCommentStyleVer
		if !e.frameCommentIndexReady {
			cVer = e.commentStyleVersion(props)
		}
		spansVer += cVer * 17
		st.hadCommentMarks = hasCommentMarks
	}
	if ro.tableHeader {
		spansVer += 3
	}
	if isTemplateDoc {
		spansVer += 7
	}
	activeCommentTID := e.frameActiveCommentID
	if !e.frameCommentIndexReady {
		activeCommentTID = e.activeCommentThreadID(props)
	}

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
			StyleInlineMathSpan(tag, s, st.reg)
			StyleCommentSpan(tag, s, func(tid string) bool {
				return e.isOpenCommentThread(tid, props)
			}, activeCommentTID)
		},
		Spans: func(paraIdx int, _ richtext.ParagraphStyle, spans []ui.Span) []ui.Span {
			spans = NormalizeAttachmentBaselineSpans(spans)
			if isTemplateDoc {
				spans = StyleTemplateMentionSpans(spans)
			}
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
				if nl, ok := st.reg.noteLinks[key]; ok {
					splitOpen := e.lastLinkClickMods&(ui.Cmd|ui.Ctrl) != 0
					e.lastLinkClickMods = 0
					lbl := strings.TrimSpace(attrStr(nl.Attrs, "label"))
					if lbl == "" {
						lbl = strings.TrimSpace(attrStr(nl.Attrs, "rawTarget"))
					}
					e.openNoteLinkTarget(
						attrStr(nl.Attrs, "targetId"),
						lbl,
						attrStr(nl.Attrs, "heading"),
						splitOpen,
					)
				}
				return
			}
			if strings.HasPrefix(rawURL, inlineMathScheme) {
				if !props.ReadOnly {
					key := strings.TrimPrefix(rawURL, inlineMathScheme)
					if im, ok := st.reg.inlineMaths[key]; ok {
						e.openInlineMathPopover(blk.ID, key, attrStr(im.Attrs, "latex"))
					}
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
				e.linkInputText = initialLinkInputText(st, st.doc.Formatting().Link)
				e.linkInputFocus = true
				e.linkSelectedIdx = 0
				e.linkNoteNavigated = false
				e.linkScrollToSelected = false
				e.invalidate()
			}
		},
		OnKey: func(key ui.Key, mods ui.Modifiers) bool {
			e.clearNoteLinkHover()
			handled := e.handleRichBlockKey(c, blk, st, key, mods, props)
			if !handled {
				e.markRichBlockDirty(blk.ID)
			}
			return handled
		},
		OnCommand: func(name string) bool {
			e.markRichBlockDirty(blk.ID)
			return e.handleRichBlockCommand(c, blk, st, name, props)
		},
	}

	wrap := ui.Column(c).Padding(topPad, 0, bottomPad, 0).Gap(4)
	wrap.ObserveInput(func(ev ui.InputEvent) {
		if isBufferMutatingInput(ev.Kind) {
			e.markRichBlockDirty(blk.ID)
		}
		if (ev.Kind == ui.InputPointerDown || ev.Kind == ui.InputPointerUp) && ev.Button == 0 {
			if ev.Kind == ui.InputPointerDown {
				e.lastLinkClickMods = ev.Mods
			} else if ev.Mods != 0 {
				e.lastLinkClickMods = ev.Mods
			}
		}
		if ev.Kind == ui.InputPointerDown && ev.Button == 0 && ev.Clicks == 1 && ev.Mods == 0 {
			if u, _, ok := e.selectableUnitForID(blk.ID); ok {
				e.armCrossBlockMouseDrag(u.ID, blk.ID, ev)
			}
		}
	})
	wrap.Children(func() {
		ed := richtext.EditorBase(c.Key("rt-"+blk.ID), st.doc, opts)
		if e.mouseSel.active && e.mouseSel.mode == mouseSelCrossBlock && e.mouseSel.pressBlockID == blk.ID {
			if btn, ok := ed.PressedButton(); ok && btn == 0 {
				e.mouseSel.pressAliveThisFrame = true
			}
		}
		minH := max(22, fontSize*lineHeight+4)
		extraH := float32(4)
		if ro.tableCell {
			minH = max(20, fontSize*lineHeight)
			extraH = 2
		}
		var blockH float32
		if h, ok := st.doc.ContentHeight(); ok && h > 0 {
			blockH = max(minH, h+extraH)
			ed.Height(blockH)
			availW := e.estimateRichBlockWidth(ro)
			st.estH = h
			st.estW = availW
			st.estFontSize = fontSize
			st.estVer = st.doc.Version()
			st.estExact = true
			delete(e.restoredRichHeights, blk.ID)
		} else {
			availW := e.estimateRichBlockWidth(ro)
			viewTop := e.scroll.Y - 620
			viewBot := e.scroll.Y + max(e.frameViewportH, 800) + 500
			nearViewport := e.frameEstY >= viewTop && e.frameEstY <= viewBot
			docVer := st.doc.Version()
			if rh, hasRestored := e.restoredRichHeights[blk.ID]; hasRestored && rh.h > 0 {
				rdw := rh.w - availW
				if rdw < 0 {
					rdw = -rdw
				}
				rdf := rh.fontSize - fontSize
				if rdf < 0 {
					rdf = -rdf
				}
				if rdw < 1 && rdf < 0.01 {
					st.estH = rh.h
					st.estW = availW
					st.estFontSize = fontSize
					st.estVer = docVer
					st.estExact = true
					// Exact measured height from prior visit matches width & font; skip forced
					// double-frame measure settle unless content/width changes.
					st.settleRequested = true
				}
				delete(e.restoredRichHeights, blk.ID)
			}
			dw := st.estW - availW
			if dw < 0 {
				dw = -dw
			}
			df := st.estFontSize - fontSize
			if df < 0 {
				df = -df
			}
			if st.estH > 0 && st.estVer == docVer && dw < 1 && df < 0.01 && (!nearViewport || st.estExact) {
				blockH = max(minH, st.estH+extraH)
			} else {
				var estH float32
				useExact := nearViewport && !c.Instant()
				if useExact {
					estH = e.estimateRichBlockFirstFrameHeight(st.doc.Text(), opts, rtTheme, availW, minH)
				} else {
					estH = estimateRichBlockFastHeight(st.doc.Text(), opts.Font, availW, minH)
				}
				st.estH = estH
				st.estW = availW
				st.estFontSize = fontSize
				st.estVer = docVer
				st.estExact = useExact
				blockH = max(minH, estH+extraH)
			}
			ed.Height(blockH)
			if !st.settleRequested {
				visH := e.frameViewportH
				if visH <= 0 {
					visH = 800
				}
				if eb := ed.Bounds(); eb.H > 0 && (e.outerContentOrigin.W > 0 || e.outerContentOrigin.H > 0) {
					contentY := eb.Y - e.outerContentOrigin.Y
					if contentY+eb.H > e.scroll.Y && contentY < e.scroll.Y+visH {
						st.settleRequested = true
						e.needsMeasureSettle = true
					}
				} else {
					blkBottom := e.frameEstY + blockH + topPad + bottomPad
					if blkBottom > e.scroll.Y && e.frameEstY < e.scroll.Y+visH {
						if props.Header == nil || e.frameHeaderH > 0 || e.frameEstY < e.scroll.Y+visH-220 {
							st.settleRequested = true
						}
						e.needsMeasureSettle = true
					}
				}
			}
		}
		e.setTopBlockKnownHeight(blk.ID, blockH+topPad+bottomPad)
		if !ro.tableCell {
			e.frameEstY += blockH + topPad + bottomPad + 2
		}

		if ro.tableCell && ro.tableAlign != "" && ro.tableAlign != "left" {
			switch ro.tableAlign {
			case "center":
				ed.TextAlign(ui.Center)
				wrap.AlignItems(ui.Center)
			case "right":
				ed.TextAlign(ui.End)
				wrap.AlignItems(ui.End)
			}
		}
		if e.requestFocusBlockID == blk.ID {
			ed.Focus()
			e.focusedBlockID = blk.ID
			e.requestFocusBlockID = ""
		}

		if ed.Focused() && (e.requestFocusBlockID == "" || e.requestFocusBlockID == blk.ID) && e.requestSelectFocusID == "" {
			if e.selectedBlockID != "" {
				e.selectedBlockID = ""
			}
			e.dismissedSelectedBlockID = ""
			e.lastSelectedFocusedID = ""
			if e.focusedBlockID != "" && e.focusedBlockID != blk.ID {
				if e.slashMenu.open && e.slashMenu.blockID != blk.ID {
					e.slashMenu.open = false
				}
				if e.linkMenu.open && e.linkMenu.blockID != blk.ID {
					e.linkMenu.open = false
				}
			}
			if e.focusedBlockID != blk.ID {
				e.recordIfBlockBufferDirty(e.focusedBlockID)
			}
			e.focusedBlockID = blk.ID
			if e.renderingTableID != "" {
				e.focusedTableID = e.renderingTableID
				e.focusedTableRow = e.renderingTableRow
				e.focusedTableCol = e.renderingTableCol
			} else if ro.tableCell {
				if fLoc, okF := e.doc.FindBlock(blk.ID); okF {
					if fTbl, rI, cI, inT := EnclosingTableCell(fLoc); inT {
						e.focusedTableID = fTbl.ID
						e.focusedTableRow = rI
						e.focusedTableCol = cI
					}
				}
			}
			if b := ed.Bounds(); b.W > 0 || b.H > 0 {
				e.focusedAnchorBounds = b
			}
			if r, ok := st.doc.CaretRect(); ok {
				e.focusedCaretRect = r
			}
			e.anyEditorFocused = true
		} else if ed.Focused() {
			e.anyEditorFocused = true
		} else if e.focusedBlockID == blk.ID {
			if b := ed.Bounds(); b.W > 0 || b.H > 0 {
				e.focusedAnchorBounds = b
			}
		}

		if b := ed.Bounds(); b.W > 0 || b.H > 0 {
			// Record every rendered rich-text node (including paragraphs inside list items,
			// table cells, toggle summaries, callouts, and blockquotes) so inline comment
			// composers and thread cards stay anchored beside the selection instead of jumping to y=16.
			e.recordCommentBlockAnchor(blk, b)
			if isHeadingTextBlockType(blk.Type) {
				e.recordHeadingContentY(blk.ID, b)
				if blk.Type == "toggleHeadingSummary" && e.doc != nil {
					if hLoc, okH := e.doc.FindBlock(blk.ID); okH && hLoc.Parent != nil {
						e.recordHeadingContentY(hLoc.Parent.ID, b)
					}
				}
			}
		}

		if ed.Changed() || st.doc.Version() != st.syncedVer {
			e.syncRichDocToAST(blk, st, props)
		}
		if curSt, okCur := e.richStates[blk.ID]; okCur && curSt != nil && curSt.doc != nil {
			if curSt.doc.Version() == curSt.syncedVer {
				delete(e.dirtyRichIDs, blk.ID)
			} else {
				e.markRichBlockDirty(blk.ID)
			}
			curSt.lastSelAnchor, curSt.lastSelCaret = curSt.doc.Selection()
		} else {
			delete(e.dirtyRichIDs, blk.ID)
		}

		hasLinks := hasAnyNoteLink(blk.Inlines)
		hasOpenComments := hasAnyOpenCommentInlines(blk.Inlines, func(tid string) bool {
			return e.isOpenCommentThread(tid, props)
		})
		if hasOpenComments {
			edFont := opts.Font
			e.recordAndTrackInlineComments(c, blk, st, ed, edFont, props)
			wrap.HandleInput(func(ev ui.InputEvent) bool {
				e.checkInlineCommentClick(blk, st, ed, edFont, ev, props)
				return false
			})
		}
		if hasLinks || checkedStrike || hasOpenComments {
			drawFont := opts.Font
			hasStrikeText := checkedStrike && st.doc.Text().Len() > 0
			strikeCol := design.Alpha(theme.TodoDone(), 0.85)
			ed.DrawOver(func(pt *ui.Painter, r ui.Rect) {
				if hasOpenComments {
					e.drawInlineCommentUnderlines(pt, r, st, drawFont, props)
				}
				if hasStrikeText {
					for _, lr := range st.todoStrikeLines(drawFont, r.W) {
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

		if hasLinks {
			e.trackInlineNoteLinkHover(c, blk, st, ed, opts.Font)
		}
	})
}

func trimLeadingRunesFromInlines(inlines []InlineNode, dropRunes int) []InlineNode {
	if dropRunes <= 0 {
		return cloneInlines(inlines)
	}
	var out []InlineNode
	rem := dropRunes
	for _, in := range inlines {
		if rem <= 0 {
			out = append(out, in.Clone())
			continue
		}
		if in.Type != "text" {
			n := utf8.RuneCountInString(InlinesPlainText([]InlineNode{in}))
			if n <= rem {
				rem -= n
			} else {
				rem = 0
				out = append(out, in.Clone())
			}
			continue
		}
		rs := []rune(in.Text)
		if len(rs) <= rem {
			rem -= len(rs)
			continue
		}
		cp := in.Clone()
		cp.Text = string(rs[rem:])
		rem = 0
		out = append(out, cp)
	}
	return out
}

func (e *BlockEditor) estimateRichBlockWidth(ro richBlockRenderOpts) float32 {
	w := e.curPaperInnerW
	if w <= 0 {
		w = 680
		if e.renderingColList != nil && e.renderingColIdx >= 0 && e.renderingColIdx < len(e.renderingColList.Children) {
			col := e.renderingColList.Children[e.renderingColIdx]
			n := len(e.renderingColList.Children)
			if n > 1 {
				pct := 100.0 / float64(n)
				if col != nil {
					if v, ok := col.Attrs["width"].(float64); ok && v > 0 && v <= 100 {
						pct = v
					}
				}
				w = (w - float32(n-1)*16) * float32(pct/100.0)
			}
		}
		if ro.tableCell {
			return max(100, w/3)
		}
		return max(120, w)
	}
	if ro.tableCell {
		return max(40, w)
	}
	return max(120, w)
}

func estimateRichBlockFastHeight(
	txt richtext.Text,
	baseFont ui.Font,
	availW float32,
	minH float32,
) float32 {
	if txt.Len() == 0 {
		if lineH := baseFont.Size * baseFont.LineHeight; lineH > 0 {
			return lineH
		}
		return minH
	}
	lineH := baseFont.Size * baseFont.LineHeight
	if lineH <= 0 {
		lineH = minH
	}
	if availW < 40 {
		availW = 40
	}
	var totalH float32
	for _, para := range txt.Paragraphs() {
		if len(para.Runs) == 0 {
			totalH += lineH
			continue
		}
		var runW float32
		for _, r := range para.Runs {
			if at := r.Attributes.Attachment; at != nil && at.Width > 0 {
				runW += min(at.Width, availW)
				continue
			}
			for _, ch := range r.Text {
				if ch >= 0x1100 {
					runW += baseFont.Size
				} else {
					runW += baseFont.Size * 0.56
				}
			}
		}
		lines := int(runW/availW) + 1
		if lines < 1 {
			lines = 1
		}
		totalH += float32(lines) * lineH
	}
	if totalH < lineH {
		return lineH
	}
	return totalH
}

func (e *BlockEditor) estimateRichBlockFirstFrameHeight(
	txt richtext.Text,
	opts richtext.EditorOptions,
	rtTheme *richtext.Theme,
	availW float32,
	minH float32,
) float32 {
	baseFont := opts.Font
	lineH := baseFont.Size * baseFont.LineHeight
	if lineH <= 0 {
		lineH = minH
	}
	if txt.Len() == 0 {
		return lineH
	}
	codeFamily := ""
	codeScale := float32(0.90)
	if rtTheme != nil {
		codeFamily = rtTheme.CodeFont
		if rtTheme.CodeSize > 0 {
			codeScale = rtTheme.CodeSize
		}
	}
	wrapW := richtextWrapWidth(availW)
	var totalH float32
	for _, para := range txt.Paragraphs() {
		if len(para.Runs) == 0 {
			totalH += baseFont.Size * baseFont.LineHeight
			continue
		}
		spans := make([]ui.Span, 0, len(para.Runs))
		for _, r := range para.Runs {
			if r.Text == "" {
				continue
			}
			sp := ui.Span{
				Text:   r.Text,
				Font:   r.Attributes.Font,
				Size:   r.Attributes.Size,
				Weight: r.Attributes.Weight,
				Italic: r.Attributes.Italic,
			}
			if r.Attributes.Code {
				if codeFamily != "" {
					sp.Font = codeFamily
				}
				if sp.Size == 0 {
					sp.Size = baseFont.Size * codeScale
				}
				sp.Radius = max(3, sp.Size/4)
			}
			if r.Attributes.Tag != "" && opts.TagStyle != nil {
				opts.TagStyle(r.Attributes.Tag, &sp)
			}
			if at := r.Attributes.Attachment; at != nil && at.Width > 0 {
				w, h := at.Width, at.Height
				if wrapW > 0 && w > wrapW {
					h = h * wrapW / w
					w = wrapW
				}
				sp.ObjectWidth = w
				sp.ObjectHeight = h
			}
			spans = append(spans, sp)
		}
		if len(spans) == 0 {
			totalH += baseFont.Size * baseFont.LineHeight
			continue
		}
		layout := ui.ShapeRichTextWith(spans, baseFont, ui.TextShape{Width: wrapW})
		_, lh := layout.Size()
		if lh <= 0 {
			lh = baseFont.Size * baseFont.LineHeight
		}
		totalH += lh
	}
	if totalH < lineH {
		return lineH
	}
	return totalH
}

func (e *BlockEditor) syncRichDocToAST(blk *BlockNode, st *blockRichState, props contracts.BlockEditorProps) {
	e.clearNoteLinkHover()
	e.markTypingHideHandles()
	now := e.now()
	anchor, caret := st.doc.Selection()
	prevAnchor, prevCaret := st.lastSelAnchor, st.lastSelCaret
	rawText := st.doc.Text()
	hadComment := blockHasAnyCommentMark(blk)
	nlModified, nlDeletedCaret := hasModifiedNoteLinkRun(rawText, st.reg)
	newInlines := RichTextToInlines(rawText, st.reg)
	oldPlain := InlinesPlainText(blk.Inlines)
	newPlain := InlinesPlainText(newInlines)

	if len(e.selectedBlockIDs) > 0 {
		// Only replace multi-selected blocks when the plain text actually changed (typing / IME
		// commit), never on inline-format shortcuts (e.g. Cmd+B/I/U) that leave plain text identical.
		if oldPlain == newPlain {
			e.rebuildRichStateFromAST(blk, caret)
			return
		}
		prevLo := min(prevAnchor, prevCaret)
		if !props.ReadOnly && caret > prevLo && caret <= rawText.Len() {
			if inserted := rawText.Slice(prevLo, caret).String(); inserted != "" {
				// Mark st clean before mutateStructural so flushPendingEditsToHistory does not
				// copy the transient keystroke onto blk prior to cloning the pre-replace Undo snapshot.
				st.syncedVer = st.doc.Version()
				e.replaceSelectedBlocksWithText(inserted, props)
				return
			}
		}
		e.clearMultiBlockSelection()
	}

	if !nlModified && oldPlain == newPlain && inlineSlicesEqual(blk.Inlines, newInlines) {
		st.syncedVer = st.doc.Version()
		st.lastSelAnchor, st.lastSelCaret = anchor, caret
		return
	}

	coalesceKey := "type:" + blk.ID
	if oldPlain == newPlain {
		// Pure inline formatting change (Bold/Italic/Underline/Color/Link): distinct undo step.
		coalesceKey = ""
	}
	canCoalesce := e.history.CanCoalesce(coalesceKey, now)
	var before *DocumentAST
	ensureBefore := func() *DocumentAST {
		if before == nil {
			before = e.snapshotBeforeArbitraryMutation()
		}
		return before
	}
	forkSingle := func() (*DocumentAST, int64) {
		b, w, overhead := e.cowForkBlock(blk.ID)
		if w != nil {
			blk = w
		}
		if b == nil {
			b = e.snapshotBeforeArbitraryMutation()
			return b, estimateDocumentBytes(b)
		}
		return b, overhead
	}

	if nlModified {
		snap, overhead := forkSingle()
		nextCaret := caret
		if nlDeletedCaret >= 0 {
			nextCaret = nlDeletedCaret
		}
		blk.Inlines = newInlines
		e.history.PushOwnedBytes(snap, blk.ID, anchor, caret, "", now, overhead+estimateBlockShallowBytes(blk))
		e.rebuildRichStateFromAST(blk, nextCaret)
		if nextSt, okSt := e.richStates[blk.ID]; okSt && nextSt != nil && nextSt.doc != nil {
			nextSt.doc.SetTypingAttributes(richtext.Attributes{})
			if nlDeletedCaret < 0 {
				e.updateInlineMenuTrigger(blk, nextSt)
			}
		}
		e.emitInlineTypingChange(blk, hadComment, props)
		e.invalidate()
		return
	}

	// 1a. Check inline math shortcut ($...$)
	if converted, didMath := ConvertInlineMathShortcut(newInlines); didMath {
		snap, overhead := forkSingle()
		blk.Inlines = converted
		e.history.PushOwnedBytes(snap, blk.ID, anchor, caret, "", now, overhead+estimateBlockShallowBytes(blk))
		e.rebuildRichStateFromAST(blk, -1)
		e.emitInlineTypingChange(blk, hadComment, props)
		return
	}

	// 1b. Check live inline Markdown delimiters (**bold**, __bold__, *italic*, `code`, ~~strike~~)
	if mdConverted, newCaret, baseMarks, didMD := ConvertInlineMarkdownShortcut(newInlines, caret); didMD {
		// Push the exact literal state right before auto-formatting using a CoW path fork so a single
		// ⌘Z restores the literal Markdown characters without cloning unmodified sibling blocks.
		if w := e.ensureBlockWritable(blk.ID); w != nil {
			blk = w
		}
		blk.Inlines = newInlines
		if canCoalesce {
			e.history.TouchCoalesce(now)
		}
		beforeAuto, overhead := forkSingle()
		blk.Inlines = mdConverted
		e.history.PushOwnedBytes(beforeAuto, blk.ID, caret, caret, "", now, overhead+estimateBlockShallowBytes(blk))

		e.rebuildRichStateFromAST(blk, newCaret)
		if nextSt, okSt := e.richStates[blk.ID]; okSt && nextSt != nil && nextSt.doc != nil {
			nextSt.doc.SetTypingAttributes(marksToRichAttrs(baseMarks, nextSt.reg))
		}
		e.closeInlineMenus()
		e.emitInlineTypingChange(blk, hadComment, props)
		e.invalidate()
		return
	}

	// 1c. Check live inline Markdown link shortcut ([label](https://...))
	if linkConverted, newCaret, baseMarks, didLink := ConvertInlineLinkShortcut(newInlines, caret); didLink {
		if w := e.ensureBlockWritable(blk.ID); w != nil {
			blk = w
		}
		blk.Inlines = newInlines
		if canCoalesce {
			e.history.TouchCoalesce(now)
		}
		beforeAuto, overhead := forkSingle()
		blk.Inlines = linkConverted
		e.history.PushOwnedBytes(beforeAuto, blk.ID, caret, caret, "", now, overhead+estimateBlockShallowBytes(blk))

		e.rebuildRichStateFromAST(blk, newCaret)
		if nextSt, okSt := e.richStates[blk.ID]; okSt && nextSt != nil && nextSt.doc != nil {
			nextSt.doc.SetTypingAttributes(marksToRichAttrs(baseMarks, nextSt.reg))
		}
		e.closeInlineMenus()
		e.emitInlineTypingChange(blk, hadComment, props)
		e.invalidate()
		return
	}

	// 1d. Check live closed wikilink shortcut ([[Title]], [[Title#Heading]], [[Title|Alias]])
	if wl, okWL := findClosedWikilinkAtCaret(newInlines, caret); okWL {
		ensureBefore()
		blk.Inlines = newInlines
		st.syncedVer = st.doc.Version()
		if e.tryConvertClosedWikilink(blk, st, before, anchor, caret, wl, props) {
			return
		}
	}

	// 2a. Check instant Markdown heading shortcuts (# .. ####) inside any Toggle summary!
	if (blk.Type == "toggleHeadingSummary" || blk.Type == "toggleBlockSummary") && len(newInlines) > 0 {
		plain := newPlain
		if len(plain) >= 2 && (plain[0] == '#' || plain[0] == '>') && strings.IndexByte(plain, '\n') < 0 {
			matchedLvl := 0
			prefixRunes := 0
			startOff := 0
			if plain[0] == '>' {
				startOff = 1
			}
			lvl := 0
			for startOff+lvl < len(plain) && plain[startOff+lvl] == '#' && lvl < 4 {
				lvl++
			}
			if lvl >= 1 && startOff+lvl < len(plain) && plain[startOff+lvl] == ' ' {
				matchedLvl = lvl
				prefixRunes = startOff + lvl + 1
			}
			if matchedLvl > 0 {
				if loc, ok := e.doc.FindBlock(blk.ID); ok && loc.Parent != nil &&
					(loc.Parent.Type == "toggleBlock" || loc.Parent.Type == "toggleHeading") {
					ensureBefore()
					parent := loc.Parent
					open := parent.IsToggleOpen()
					parent.Type = "toggleHeading"
					parent.SetAttr("level", matchedLvl)
					parent.SetAttr("open", open)
					blk.Inlines = trimLeadingRunesFromInlines(newInlines, prefixRunes)
					st.syncedVer = st.doc.Version()
					newCaret := max(0, caret-prefixRunes)
					e.history.PushOwned(before, blk.ID, anchor, caret, "", now)
					e.rebuildRichStateFromAST(blk, newCaret)
					e.closeInlineMenus()
					e.emitChange(props)
					e.invalidate()
					return
				}
			}
		}
	}

	// 2b. Check instant Markdown block shortcuts when editing a paragraph
	if blk.Type == "paragraph" && len(newInlines) > 0 {
		plain := newPlain
		if strings.IndexByte(plain, '\n') < 0 {
			if trimmedPlain := strings.TrimSpace(plain); strings.HasPrefix(trimmedPlain, "![[") && strings.HasSuffix(trimmedPlain, "]]") {
				if embTarget, embHeading, embBlockID, okEmb := tiptap.ParseMoteEmbedSyntax(trimmedPlain); okEmb {
					if loc, okLoc := e.doc.FindBlock(blk.ID); okLoc && loc.List != nil {
						ensureBefore()
						blk.Inlines = newInlines
						st.syncedVer = st.doc.Version()
						e.history.PushOwned(before, blk.ID, anchor, caret, "", now)
						emb := NewEmbedBlock(embTarget, embHeading, embBlockID)
						after := NewParagraphBlock("")
						e.doc.ReplaceBlock(blk.ID, emb, after)
						delete(e.richStates, blk.ID)
						e.rebuildRichStateFromAST(after, 0)
						e.focusedBlockID = after.ID
						e.requestFocusBlockID = after.ID
						e.closeInlineMenus()
						e.emitChange(props)
						e.invalidate()
						return
					}
				}
			}
			if sc := DetectMarkdownBlockShortcut(plain); sc.Matched {
				ensureBefore()
				blk.Inlines = newInlines
				st.syncedVer = st.doc.Version()
				e.history.PushOwned(before, blk.ID, anchor, caret, "", now)
				e.applyMarkdownShortcut(blk, sc, props)
				return
			}
		}
	}

	// 3. Push coalesced typing undo entry (zero node clone when coalescing within 1s, CoW path fork otherwise!)
	if canCoalesce {
		if w := e.ensureBlockWritable(blk.ID); w != nil {
			blk = w
		}
		blk.Inlines = newInlines
		st.syncedVer = st.doc.Version()
		st.lastSelAnchor, st.lastSelCaret = anchor, caret
		e.history.TouchCoalesce(now)
	} else if before != nil {
		blk.Inlines = newInlines
		st.syncedVer = st.doc.Version()
		st.lastSelAnchor, st.lastSelCaret = anchor, caret
		e.history.PushOwned(before, blk.ID, prevAnchor, prevCaret, coalesceKey, now)
	} else {
		snap, overhead := forkSingle()
		blk.Inlines = newInlines
		st.syncedVer = st.doc.Version()
		st.lastSelAnchor, st.lastSelCaret = anchor, caret
		e.history.PushOwnedBytes(snap, blk.ID, prevAnchor, prevCaret, coalesceKey, now, overhead+estimateBlockShallowBytes(blk))
	}
	e.emitInlineTypingChange(blk, hadComment, props)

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
		lang := sc.Language
		if sc.LanguageExplicit {
			e.rememberCodeLanguage(lang)
		} else {
			lang = e.preferredCodeLanguage()
		}
		next = NewCodeBlock(lang, "")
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
		e.beginBlockMathEdit(next, e.focusedAnchorBounds)
	default:
		return
	}
	delete(e.richStates, blk.ID)
	(*loc.List)[loc.Index] = next
	e.doc.InvalidateIndex()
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
	st.lastSelAnchor, st.lastSelCaret = st.doc.Selection()
	st.lastUsedFrame = e.frameSeq
}

func (st *blockRichState) todoStrikeLines(font ui.Font, width float32) []ui.Rect {
	if st == nil || st.doc == nil || width <= 0 {
		return nil
	}
	ver := st.doc.Version()
	wBkt := layoutWidthBucket(width)
	if st.todoStrikeValid &&
		st.todoStrikeVer == ver &&
		st.todoStrikeWidthBkt == wBkt &&
		st.todoStrikeFontSz == font.Size &&
		st.todoStrikeLineH == font.LineHeight &&
		st.todoStrikeFamily == font.Family &&
		st.todoStrikeWeight == font.Weight {
		return st.todoStrikeRects
	}
	rects := computeTodoStrikeLines(st.doc.Text().String(), font, width)
	st.todoStrikeValid = true
	st.todoStrikeVer = ver
	st.todoStrikeWidthBkt = wBkt
	st.todoStrikeFontSz = font.Size
	st.todoStrikeLineH = font.LineHeight
	st.todoStrikeFamily = font.Family
	st.todoStrikeWeight = font.Weight
	st.todoStrikeRects = rects
	return rects
}

// computeTodoStrikeLines returns optically centered strikethrough line rectangles (relative to
// the editor's top-left corner) for each rendered line of a completed todo item.
func computeTodoStrikeLines(text string, font ui.Font, width float32) []ui.Rect {
	if strings.TrimSpace(text) == "" || width <= 0 {
		return nil
	}
	tl := ui.ShapeText(text, font, richtextWrapWidth(width))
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

// --- Toggle Heading & Toggle Block ---

func toggleSummaryFont(blk *BlockNode, isHeading bool, props contracts.BlockEditorProps) ui.Font {
	metrics := contracts.DefaultTypographyMetrics()
	fontSize := metrics.BodySize
	fontWeight := 400
	lineHeight := metrics.LineHeight
	if isHeading && blk != nil {
		switch blk.HeadingLevel() {
		case 1:
			fontSize = metrics.H1Size
			fontWeight = int(metrics.HeadingWeight)
			lineHeight = 1.32
		case 2:
			fontSize = metrics.H2Size
			fontWeight = int(metrics.HeadingWeight)
			lineHeight = 1.35
		case 3:
			fontSize = metrics.H3Size
			fontWeight = int(metrics.HeadingWeight)
			lineHeight = 1.38
		case 4:
			fontSize = metrics.H4Size
			fontWeight = int(metrics.HeadingWeight)
			lineHeight = 1.4
		case 5, 6:
			hm := theme.HeadingMetrics(blk.HeadingLevel())
			fontSize = hm.Size
			fontWeight = int(metrics.HeadingWeight)
			lineHeight = 1.44
		}
	}
	return ui.Font{Family: theme.UIFamily(), Size: fontSize, Weight: fontWeight, LineHeight: lineHeight}
}

func (e *BlockEditor) toggleChevronTopMargin(blk *BlockNode, summary *BlockNode, isHeading bool, props contracts.BlockEditorProps) float32 {
	font := toggleSummaryFont(blk, isHeading, props)
	extraA, extraD := e.blockInlineMathExtents(summary)
	_, centerY := firstLineOpticalMetrics(font, extraA, extraD)
	summaryTopPad := float32(2) // tightVertical=true in renderToggleContainer
	if props.Compact {
		summaryTopPad *= 0.5
	}
	return max(0, summaryTopPad+centerY-11) // 22×22 trigger centered on centerY
}

func (e *BlockEditor) renderToggleContainer(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int, isHeading bool) {
	ensureToggleChildren(blk)
	summary, content := blk.ToggleParts()
	open := blk.IsToggleOpen()

	topPad := toggleHeadingTopPad(blk, isHeading, props.Compact)
	chevronTopM := e.toggleChevronTopMargin(blk, summary, isHeading, props)
	col := ui.Column(c).Gap(0).Padding(topPad, 0, 0, 0)
	col.Children(func() {
		header := ui.Row(c).AlignItems(ui.Start).Gap(6)
		header.Children(func() {
			toggleLabel := "Expand toggle"
			if open {
				toggleLabel = "Collapse toggle"
			}
			trig := ui.ButtonBase(c.Key("toggle-trig-"+blk.ID)).
				Label(toggleLabel).
				Size(22, 22).
				Margin(chevronTopM, 0, 0, 0).
				Shrink(0).
				Radius(5).
				Justify(ui.Center).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				FocusRing(false).
				KeepFocus().
				Transition(design.WithMotion(c, design.TransitionColors())).
				OnClick(func() {
					nextOpen := !open
					if w := e.ensureBlockWritable(blk.ID); w != nil {
						w.SetToggleOpen(nextOpen)
					} else {
						blk.SetToggleOpen(nextOpen)
					}
					e.topBITValid = false
					if !props.ReadOnly {
						// Persist toggle fold state without pushing onto Undo or clearing Redo.
						e.emitChangeWithFlags(props, false, true)
					}
					e.invalidate()
				})
			if trig.Hovered() {
				trig.Background(design.ColorWashHover())
			}
			targetDeg := float32(0)
			if open {
				targetDeg = 90
			}
			deg := targetDeg
			if !c.Preferences().ReduceMotion && !c.Instant() {
				anim := design.AnimDisclosure
				if !open {
					anim = design.AnimDisclosureOut
				}
				deg = trig.AnimateTo("chev-rot", targetDeg, anim)
			}
			trig.Children(func() {
				ui.Box(c).Size(14, 14).Draw(func(pt *ui.Painter, r ui.Rect) {
					drawChevronTriangle(pt, r, deg, design.ColorMutedForeground())
				})
			})

			sumBox := ui.Column(c).Grow(1).Shrink(1).MinWidth(0)
			sumBox.Children(func() {
				lvl := 0
				ph := "Toggle"
				if isHeading {
					lvl = blk.HeadingLevel()
					ph = fmt.Sprintf("Toggle heading %d", lvl)
				}
				e.withNarrowedWidth(28, func() {
					e.renderRichTextBlockWithPad(c, summary, props, ph, lvl, false, true)
				})
			})
		})

		hasToggleBody := content != nil && (len(content.Children) > 0 || !props.ReadOnly)
		design.Disclosure(c, "toggle-body-"+blk.ID, open && hasToggleBody, func() {
			if !hasToggleBody {
				return
			}
			ui.Column(c).FillWidth().Padding(4, 0, 2, 28).Children(func() {
				if len(content.Children) == 0 {
					if !props.ReadOnly {
						emptyRow := ui.ButtonBase(c.Key("toggle-empty-"+blk.ID)).
							FillWidth().
							MinHeight(26).
							Padding(3, 6).
							Radius(5).
							AlignItems(ui.Center).
							Justify(ui.Start).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Label("Empty toggle. Click or drop blocks inside.").
							KeepFocus().
							Transition(design.WithMotion(c, design.TransitionColors()))
						if emptyRow.Hovered() {
							emptyRow.Background(design.ColorWashHover())
						}
						activeDragID := e.draggingBlockID
						if activeDragID == "" {
							activeDragID = e.pressedHandleBlockID
						}
						if _, over := ui.DragOver[state.DragBlockPayload](emptyRow); over && activeDragID != "" && activeDragID != blk.ID {
							emptyRow.Background(design.ColorBrandAccentSoft())
						}
						if _, dropped := ui.Drop[state.DragBlockPayload](emptyRow); dropped && activeDragID != "" && activeDragID != blk.ID {
							srcID := activeDragID
							e.draggingBlockID = ""
							e.pressedHandleBlockID = ""
							e.lastDropTargetID = ""
							e.lastDropSide = dropNone
							e.mutateStructural(props, func() bool {
								return e.doc.MoveBlockIntoContainer(srcID, content.ID)
							})
						}
						emptyRow.Children(func() {
							ui.Text(c, "Empty toggle. Click or drop blocks inside.").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(contracts.DefaultTypographyMetrics().BodySize).
								TextColor(design.ColorPlaceholder())
						})
						if emptyRow.Clicked() {
							e.mutateStructural(props, func() bool {
								newP := NewParagraphBlock("")
								content.Children = append(content.Children, newP)
								e.rebuildRichStateFromAST(newP, 0)
								e.focusedBlockID = newP.ID
								e.requestFocusBlockID = newP.ID
								return true
							})
						}
					}
					return
				}
				e.frameEstY += 4
				e.withNarrowedWidth(28, func() {
					e.renderBlockListIn(c, content, &content.Children, props, depth+1)
				})
				e.frameEstY += 2
			})
		})
	})
}

func toggleHeadingTopPad(blk *BlockNode, isHeading bool, compact bool) float32 {
	// Subtract the 2pt tightVertical topPad already applied inside renderRichTextBlockWithPad
	// so toggleHeading matches heading (14/12/8/6/4) and toggleBlock matches paragraph (3).
	pad := float32(1)
	if isHeading {
		switch blk.HeadingLevel() {
		case 1:
			pad = 12
		case 2:
			pad = 10
		case 3:
			pad = 6
		case 4:
			pad = 4
		default:
			pad = 2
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

const editorListVirtThreshold = 48

func (e *BlockEditor) estimateListItemHeight(item *BlockNode) float32 {
	if item == nil {
		return 30
	}
	if h, ok := e.listItemHeights[item.ID]; ok && h > 0 {
		return h
	}
	if len(item.Children) == 1 && item.Children[0] != nil && item.Children[0].Type == "paragraph" {
		if st, ok := e.richStates[item.Children[0].ID]; ok && st != nil {
			if ch, hasH := st.doc.ContentHeight(); hasH && ch > 0 {
				return ch + 8
			}
			if st.estH > 0 {
				return st.estH + 8
			}
		}
		return 30
	}
	total := float32(0)
	for _, ch := range item.Children {
		if ch == nil {
			continue
		}
		if ch.Type == "paragraph" {
			if st, ok := e.richStates[ch.ID]; ok && st != nil {
				if ph, hasH := st.doc.ContentHeight(); hasH && ph > 0 {
					total += ph + 8
					continue
				}
				if st.estH > 0 {
					total += st.estH + 8
					continue
				}
			}
			total += 30
		} else {
			total += e.estimateTopLevelBlockHeight(ch)
		}
	}
	if total < 30 {
		return 30
	}
	return total
}

func (e *BlockEditor) listPinnedItemIDs(listBlk *BlockNode) map[string]bool {
	if e.listPinnedIDs == nil {
		e.listPinnedIDs = make(map[string]bool, 8)
	} else {
		clear(e.listPinnedIDs)
	}
	pinned := e.listPinnedIDs
	if listBlk == nil || e.doc == nil {
		return pinned
	}
	pinID := func(id string) {
		if id == "" {
			return
		}
		loc, ok := e.doc.FindBlock(id)
		if !ok || loc == nil {
			return
		}
		if loc.Parent == listBlk && loc.Block != nil {
			pinned[loc.Block.ID] = true
			return
		}
		for i, anc := range loc.Ancestors {
			if anc == listBlk {
				if i+1 < len(loc.Ancestors) && loc.Ancestors[i+1] != nil {
					pinned[loc.Ancestors[i+1].ID] = true
				} else if loc.Block != nil {
					pinned[loc.Block.ID] = true
				}
				return
			}
		}
	}
	pinID(e.focusedBlockID)
	pinID(e.selectedBlockID)
	pinID(e.requestFocusBlockID)
	pinID(e.requestSelectFocusID)
	pinID(e.scrollTargetBlockID)
	pinID(e.scrollNearestBlockID)
	pinID(e.multiSelAnchorID)
	pinID(e.multiSelHeadID)
	pinID(e.mouseSel.anchorUnitID)
	pinID(e.mouseSel.pressBlockID)
	pinID(e.pulseBlockID)
	pinID(e.draggingBlockID)
	pinID(e.pressedHandleBlockID)
	pinID(e.lastDropTargetID)
	pinID(e.blockMenuID)
	pinID(e.calloutMenuID)
	pinID(e.codeLangMenuID)
	pinID(e.tableMenuID)
	pinID(e.mathEditBlockID)
	pinID(e.inlineMathEditBlockID)
	if e.slashMenu.open {
		pinID(e.slashMenu.blockID)
	}
	if e.linkMenu.open {
		pinID(e.linkMenu.blockID)
	}
	if e.collectionPicker.open {
		pinID(e.collectionPicker.blockID)
	}
	e.pinActiveCommentAnchors(pinID)
	if len(e.selectedBlockIDs) > 0 {
		pinID(e.multiSelAnchorID)
		pinID(e.multiSelHeadID)
	}
	return pinned
}

func (e *BlockEditor) listItemGutterSpec(listBlk, listParent *BlockNode, depth int) (showGutter bool, leftOff, slotW, rightBridge, slotGap float32) {
	inCol := e.renderingColList != nil && e.renderingColIdx >= 0
	const gutterW float32 = 44
	slotW = gutterW
	slotGap = 1
	if depth == 0 {
		return true, -EditorTopHandleGutterWidth, gutterW, 0, 1
	}
	if inCol {
		if depth == 1 && e.renderingColIdx == 0 {
			return true, -EditorTopHandleGutterWidth, gutterW, 0, 1
		}
		if depth == 1 && e.renderingColIdx > 0 {
			return true, -columnInnerGutterW, columnInnerSlotW, 0, 0
		}
	}
	if listParent == nil && listBlk != nil && e.doc != nil {
		if loc, ok := e.doc.FindBlock(listBlk.ID); ok {
			listParent = loc.Parent
		}
	}
	leftOff = nestedGutterLeftOffset(listParent, depth)
	if leftOff == -46 {
		slotW = 46
		rightBridge = 2
	}
	return true, leftOff, slotW, rightBridge, slotGap
}

func (e *BlockEditor) renderListBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int, kind string) {
	start := blk.AttrInt("start", 1)
	listDepth := e.renderingListDepth
	gap := float32(2)
	if props.Compact {
		gap = 1
	}
	showItemGutter := false
	var gutterLeftOff, gutterSlotW, gutterBridge, gutterGap float32
	if !props.ReadOnly && !props.Compact {
		showItemGutter, gutterLeftOff, gutterSlotW, gutterBridge, gutterGap = e.listItemGutterSpec(blk, e.renderingParent, depth)
	}

	col := ui.Column(c).Gap(gap)
	colBounds := col.Bounds()
	col.Children(func() {
		items := e.acquireBlockSlice(blk.Children)
		defer e.releaseBlockSlice(items)

		useListVirt := depth == 0 && !props.Compact &&
			len(items) > editorListVirtThreshold &&
			e.frameViewportH > 0
		var pinned map[string]bool
		var viewTop, viewBot float32
		if useListVirt {
			e.topLevelVirtActiveThisFrame = true
			pinned = e.listPinnedItemIDs(blk)
			if colBounds.W > 0 || colBounds.H > 0 {
				relTop := e.frameScrollTopY - colBounds.Y
				viewTop = relTop - 600
				viewBot = relTop + max(e.frameViewportH, 600) + 800
			} else {
				viewTop = e.scroll.Y - e.frameEstY - 600
				viewBot = e.scroll.Y - e.frameEstY + max(e.frameViewportH, 600) + 800
			}
		}

		curY := float32(0)
		skippedStart := -1
		skippedH := float32(0)
		skippedCount := 0
		flushSkipped := func() {
			if skippedCount > 0 {
				totalH := skippedH + float32(skippedCount-1)*gap
				if totalH > 0 {
					ui.Box(c).Key("ed-list-virt-" + blk.ID + "-" + itoa(skippedStart)).Height(totalH).Shrink(0)
				}
				skippedStart = -1
				skippedH = 0
				skippedCount = 0
			}
		}

		lastIdx := len(items) - 1
		for idx, item := range items {
			if item == nil {
				continue
			}
			var estH float32
			if useListVirt {
				estH = e.estimateListItemHeight(item)
				inView := (curY+estH >= viewTop && curY <= viewBot) || idx == 0 || idx == lastIdx || pinned[item.ID]
				if !inView {
					if skippedStart < 0 {
						skippedStart = idx
					}
					skippedH += estH
					skippedCount++
					curY += estH + gap
					e.frameEstY += estH + gap
					continue
				}
				flushSkipped()
			}
			c.Key(item.ID)
			checked := kind == "task" && item.AttrBool("checked", false)

			itemWrap := ui.Column(c).Radius(design.SurfaceRadiusControl())
			if e.scrollTargetBlockID == item.ID {
				itemWrap.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollCenter, Animation: &design.AnimSmoothScroll})
				e.scrollTargetBlockID = ""
			} else if e.scrollNearestBlockID == item.ID {
				itemWrap.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
				e.scrollNearestBlockID = ""
			}
			itemBounds := itemWrap.Bounds()
			if itemBounds.W > 0 || itemBounds.H > 0 {
				e.recordCommentBlockAnchor(item, itemBounds)
				if depth == 0 {
					e.recordSelectableRect(item.ID, itemBounds)
				}
				if useListVirt && itemBounds.H > 0 {
					e.recordListItemHeight(item.ID, itemBounds.H)
				}
			}
			itemID := item.ID
			itemDepth := depth
			itemWrap.ObserveInput(func(ev ui.InputEvent) {
				if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
					if ev.Mods == ui.Shift {
						anchor := e.multiSelAnchorID
						if anchor == "" {
							anchor = e.focusedBlockID
						}
						if anchor == "" {
							anchor = e.selectedBlockID
						}
						if anchor != "" {
							if subA, itemA, _, okA := e.nestedListItemScope(anchor); okA {
								if subB, itemB, _, okB := e.nestedListItemScope(itemID); okB && subA.ID == subB.ID {
									if itemA.ID != itemB.ID || len(e.selectedBlockIDs) > 0 {
										if e.setMultiBlockRange(anchor, itemID) {
											e.requestMultiSelFocus = true
										}
									}
									return
								}
							}
							if itemDepth == 0 {
								aUnit, _, okA := e.selectableUnitForID(anchor)
								bUnit, _, okB := e.selectableUnitForID(itemID)
								if okA && okB && (aUnit.ID != bUnit.ID || len(e.selectedBlockIDs) > 0) {
									if e.setMultiBlockRange(aUnit.ID, bUnit.ID) {
										e.requestMultiSelFocus = true
									}
								}
							}
						}
						return
					}
					if len(e.selectedBlockIDs) > 0 {
						e.clearMultiBlockSelection()
						e.invalidate()
					}
				}
			})

			var overSide blockDropSide
			if !props.ReadOnly {
				activeDragID := e.draggingBlockID
				if activeDragID == "" {
					activeDragID = e.pressedHandleBlockID
				}
				if _, over := ui.DragOver[state.DragBlockPayload](itemWrap); over && activeDragID != "" && activeDragID != item.ID {
					b := itemWrap.Bounds()
					_, py, okPtr := itemWrap.PointerPosition()
					h := b.H
					if h <= 0 {
						h = 26
					}
					if okPtr {
						overSide = listItemDropSide(e.doc, &blk.Children, activeDragID, idx, py, h)
						e.lastDropTargetID = item.ID
						e.lastDropSide = overSide
					}
				}
				if payload, dropped := ui.Drop[state.DragBlockPayload](itemWrap); dropped {
					srcID := activeDragID
					if srcID == "" && payload.NoteID == e.noteID && payload.BlockIndex >= 0 && payload.BlockIndex < len(blk.Children) {
						srcID = blk.Children[payload.BlockIndex].ID
					}
					dropSide := dropBefore
					if _, py, okPtr := itemWrap.PointerPosition(); okPtr {
						h := max(float32(26), itemWrap.Bounds().H)
						dropSide = listItemDropSide(e.doc, &blk.Children, srcID, idx, py, h)
					} else if e.lastDropTargetID == item.ID && e.lastDropSide != dropNone {
						dropSide = e.lastDropSide
					}
					e.draggingBlockID = ""
					e.pressedHandleBlockID = ""
					e.lastDropTargetID = ""
					e.lastDropSide = dropNone
					if srcID != "" && srcID != item.ID {
						e.mutateStructural(props, func() bool {
							return e.doc.MoveBlockToTarget(srcID, item.ID, dropSide)
						})
					}
				}
			}

			isItemMultiSel := e.selectedBlockIDs[item.ID]
			selTarget := float32(0)
			if isItemMultiSel {
				selTarget = 1
			}
			selAlpha := selTarget
			if !c.Preferences().ReduceMotion && !c.Instant() {
				selAlpha = itemWrap.AnimateTo("sel-alpha", selTarget, design.AnimMicro)
			}
			if overSide != dropNone || selAlpha > 0.01 {
				indicatorCol := design.ColorBrandAccent()
				selWash := design.Alpha(indicatorCol, 0.08*selAlpha)
				selRad := design.SurfaceRadiusControl()
				drawSel := selAlpha > 0.01
				sideSnap := overSide
				itemWrap.DrawOver(func(pt *ui.Painter, r ui.Rect) {
					if drawSel {
						pt.Fill(r, selWash, selRad)
					}
					if sideSnap == dropBefore {
						pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, indicatorCol, 1)
					} else if sideSnap == dropAfter {
						pt.Fill(ui.Rect{X: r.X, Y: max(r.Y, r.Y+r.H-2), W: r.W, H: 2}, indicatorCol, 1)
					}
				})
			}

			itemHovered := itemWrap.Hovered()
			itemMenuOpen := e.blockMenuID == item.ID
			if itemMenuOpen {
				itemWrap.Background(theme.BlockHover())
			}

			itemWrap.Children(func() {
				savedInner := e.innerHoveredThisFrame
				e.innerHoveredThisFrame = false

				// Zero outer vertical padding so list items match paragraph block height/pitch exactly
				// and never accumulate extra bottom gap across nested sublists.
				// Unified 28pt left text-start (2pt pad + 20pt marker slot + 6pt gap = 28pt, matching toggleBlock).
				row := ui.Row(c).AlignItems(ui.Start).Gap(6).Padding(0, 0, 0, 2)
				e.decorateBlockForComments(row, item, blk, len(blk.Children), design.SurfaceRadiusControl(), itemHovered, props)
				row.Children(func() {
					metrics := contracts.DefaultTypographyMetrics()
					bodyFont := ui.Font{
						Family:     theme.UIFamily(),
						Size:       metrics.BodySize,
						Weight:     400,
						LineHeight: metrics.LineHeight,
					}
					var firstPara *BlockNode
					if len(item.Children) > 0 && item.Children[0] != nil && item.Children[0].Type == "paragraph" {
						firstPara = item.Children[0]
					}
					extraA, extraD := e.blockInlineMathExtents(firstPara)
					textBaseline, textCenterY := firstLineOpticalMetrics(bodyFont, extraA, extraD)
					itemTextTopPad := float32(3) // matches normal paragraph topPad in renderRichTextBlockOpts
					if props.Compact {
						itemTextTopPad *= 0.5
					}
					markerCenterY := itemTextTopPad + textCenterY

					switch kind {
					case "bullet":
						dotSize := float32(5)
						if listDepth%3 == 2 {
							dotSize = 4.5
						}
						dotTop := max(0, markerCenterY-dotSize/2)
						dotInk := design.Alpha(theme.Text(), 0.72)
						ui.Column(c).Width(20).Shrink(0).Padding(dotTop, 0, 0, 0).AlignItems(ui.Center).Children(func() {
							switch listDepth % 3 {
							case 0:
								ui.Box(c).Size(5, 5).Radius(3).Background(dotInk)
							case 1:
								ui.Box(c).Size(5, 5).Radius(3).Border(1, dotInk)
							default:
								ui.Box(c).Size(4.5, 4.5).Radius(1).Background(dotInk)
							}
						})
					case "ordered":
						numBaseline, _ := firstLineOpticalMetrics(bodyFont, 0, 0)
						numTop := max(0, itemTextTopPad+textBaseline-numBaseline)
						ui.Text(c, fmt.Sprintf("%d.", start+idx)).
							Font(theme.UIFamily()).
							FontSize(metrics.BodySize).
							LineHeight(metrics.LineHeight).
							TextColor(design.ColorMutedForeground()).
							MinWidth(20).
							Padding(numTop, 0, 0, 0).
							SingleLine()
					case "task":
						it := item
						nextVal := !checked
						cbTopPad := max(0, markerCenterY-design.GeoOf().Checkbox/2)
						cbBox := ui.Column(c).Width(20).Padding(cbTopPad, 0, 0, 0).AlignItems(ui.Center).Shrink(0)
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
									e.mutateBlockSingle(props, it.ID, false, false, func(w *BlockNode) bool {
										w.SetAttr("checked", nextVal)
										return true
									})
								}),
							)
							cb.KeepFocus()
						})
					}

					contentCol := ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(gap)
					contentCol.Children(func() {
						if len(item.Children) == 0 {
							item.Children = []*BlockNode{NewParagraphBlock("")}
						}
						markerDelta := float32(28)
						e.withNarrowedWidth(markerDelta, func() {
							savedListDepth := e.renderingListDepth
							savedParent := e.renderingParent
							e.renderingListDepth = listDepth + 1
							e.renderingParent = item
							children := e.acquireBlockSlice(item.Children)
							for cIdx, child := range children {
								if child == nil {
									continue
								}
								if cIdx == 0 && child.Type == "paragraph" {
									c.Key(child.ID)
									e.renderRichTextBlock(c, child, props, "", 0, checked)
								} else if isFlatListContainer(child.Type) {
									c.Key(child.ID)
									e.renderBlockContent(c, child, props, depth+1)
								} else {
									e.renderBlockItem(c, item, &item.Children, cIdx, child, props, depth+1)
								}
							}
							e.releaseBlockSlice(children)
							e.renderingListDepth = savedListDepth
							e.renderingParent = savedParent
						})
					})
				})

				childClaimedHover := e.innerHoveredThisFrame
				thisClaimed := false
				if showItemGutter {
					thisClaimed = e.renderBlockHandleSlot(
						c,
						blk,
						idx,
						item,
						props,
						gutterLeftOff,
						handleTopMargin(item, props.Compact),
						gutterSlotW,
						gutterBridge,
						gutterGap,
						itemHovered && !childClaimedHover,
						itemMenuOpen,
					)
				}
				e.innerHoveredThisFrame = savedInner || childClaimedHover || thisClaimed
			})
			if useListVirt {
				if itemBounds.H > 0 {
					curY += itemBounds.H + gap
				} else {
					curY += estH + gap
				}
			}
		}
		if useListVirt {
			flushSkipped()
		}
	})
}

// appendMergedListItemChildren re-parents surviving nested children (sublists, secondary
// paragraphs, cards) onto dstItem when two sibling listItem/taskItem nodes merge, coalescing
// adjacent same-type sublists so ProseMirror list invariants remain clean.
func appendMergedListItemChildren(dstItem *BlockNode, extras []*BlockNode) {
	if dstItem == nil || len(extras) == 0 {
		return
	}
	for _, ch := range extras {
		if ch == nil {
			continue
		}
		if n := len(dstItem.Children); n > 0 && isFlatListContainer(ch.Type) &&
			dstItem.Children[n-1] != nil && dstItem.Children[n-1].Type == ch.Type {
			dstItem.Children[n-1].Children = append(dstItem.Children[n-1].Children, ch.Children...)
			continue
		}
		dstItem.Children = append(dstItem.Children, ch)
	}
}

// --- Blockquote & Callout (theme.QuoteBar, theme.CalloutBg / theme.CalloutBorder) ---

func (e *BlockEditor) renderBlockquote(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int) {
	barCol := theme.QuoteBar()
	box := ui.Column(c).
		PaddingStart(14).
		PaddingY(4).
		Draw(func(pt *ui.Painter, r ui.Rect) {
			if r.H <= 2 {
				return
			}
			pt.Fill(ui.Rect{X: r.X, Y: r.Y + 2, W: 3, H: max(4, r.H-4)}, barCol, 1.5)
		})
	box.Children(func() {
		if len(blk.Children) == 0 {
			blk.Children = []*BlockNode{NewParagraphBlock("")}
		}
		e.withNarrowedWidth(17, func() {
			e.renderBlockListIn(c, blk, &blk.Children, props, depth+1)
		})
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
		Radius(design.SurfaceRadiusBlock()).
		Padding(10, 14).
		Gap(10).
		AlignItems(ui.Start)

	card.Children(func() {
		var emojiRect ui.Rect
		emojiBtn := design.GhostButton("callout-emoji-" + blk.ID).
			Size(design.ButtonXs).
			Width(26).
			Height(26).
			PaddingX(0).
			Selected(e.calloutMenuID == blk.ID).
			Disabled(props.ReadOnly).
			Tooltip("Change icon & style").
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
					e.closeTableMenu()
					e.calloutMenuID = blk.ID
					e.calloutMenuIdx = 0
					e.calloutMenuAnchorRect = emojiRect
				}
				e.invalidate()
			}).
			Render(c)
		emojiBtn.Label("Callout style")

		emojiRect = emojiBtn.Bounds()
		if e.calloutMenuID == blk.ID && (emojiRect.W > 0 || emojiRect.H > 0) {
			e.calloutMenuAnchorRect = emojiRect
		}

		body := ui.Column(c).Grow(1).Shrink(1).MinWidth(0)
		body.Children(func() {
			if len(blk.Children) == 0 {
				blk.Children = []*BlockNode{NewParagraphBlock("")}
			}
			e.withNarrowedWidth(66, func() {
				e.renderBlockListIn(c, blk, &blk.Children, props, depth+1)
			})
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
		left, top, _, _ := e.placePopover(c, anchor, design.AlignStart, 252, 168, 220)
		numVars := len(calloutVariantMeta)
		numHues := len(theme.Hues)
		numEmojis := len(calloutQuickEmojis)
		totalCalloutItems := numVars + numHues + numEmojis
		e.calloutMenuIdx = clampInt(e.calloutMenuIdx, 0, totalCalloutItems-1)
		applyCalloutIdx := func(idx int) {
			if idx < numVars {
				v := calloutVariantMeta[idx]
				e.mutateStructural(props, func() bool {
					blk.SetAttr("variant", v.Key)
					blk.SetAttr("hue", v.Hue)
					blk.SetAttr("emoji", defaultCalloutEmoji(v.Key))
					return true
				})
			} else if idx < numVars+numHues {
				hueName := theme.Hues[idx-numVars]
				e.mutateStructural(props, func() bool {
					blk.SetAttr("hue", hueName)
					return true
				})
			} else {
				nextEm := calloutQuickEmojis[idx-numVars-numHues]
				e.mutateStructural(props, func() bool {
					blk.SetAttr("emoji", nextEm)
					return true
				})
			}
			e.calloutMenuID = ""
		}
		pop := design.NewPopover("callout-menu").
			Width(252).
			OnClickOutside(func() {
				e.calloutMenuID = ""
			}).
			Render(c, func(c *ui.Context) {
				e.bindEditorMenuNav(c, design.MenuNav{
					Count:     totalCalloutItems,
					Index:     e.calloutMenuIdx,
					KeepFocus: true,
					OnIndex: func(next int) {
						e.calloutMenuIdx = next
						e.invalidate()
					},
					OnSelect: func(idx int) {
						applyCalloutIdx(idx)
					},
					OnClose: func() {
						e.calloutMenuID = ""
						e.invalidate()
					},
				})
				ui.Column(c).Padding(10, 12).Gap(10).Children(func() {
					// Variant presets
					ui.Row(c).Gap(4).Children(func() {
						for i, vm := range calloutVariantMeta {
							idx := i
							v := vm
							isSel := (v.Key == variant && (blk.AttrString("hue") == "" || blk.AttrString("hue") == v.Hue)) || e.calloutMenuIdx == idx
							el := design.GhostButton("co-var-" + v.Key).
								Size(design.ButtonXs).
								Label(v.Label).
								Selected(isSel).
								KeepFocus().
								OnClick(func() {
									applyCalloutIdx(idx)
								}).
								Render(c)
							if el.Hovered() {
								e.calloutMenuIdx = idx
							}
						}
					})

					// Hue swatches (design.Swatch)
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						for i, h := range theme.Hues {
							idx := numVars + i
							hueName := h
							hueLabel := friendlyColorName(hueName, "Default")
							fill, _ := theme.CalloutBg("light-" + hueName)
							el := design.Swatch(c, "co-hue-"+hueName, fill, 22, curHue == hueName || e.calloutMenuIdx == idx, func() {
								applyCalloutIdx(idx)
							}, nil).Tooltip(hueLabel).Label("Callout color: " + hueLabel).KeepFocus()
							if el.Hovered() {
								e.calloutMenuIdx = idx
							}
						}
					})

					design.Separator(c)

					// Quick emoji picker
					ui.Row(c).Gap(2).Wrap().Children(func() {
						for i, em := range calloutQuickEmojis {
							idx := numVars + numHues + i
							nextEm := em
							emLabel := nextEm
							if i < len(calloutQuickEmojiNames) {
								emLabel = calloutQuickEmojiNames[i]
							}
							el := design.GhostButton("co-em-" + itoa(i)).
								Size(design.ButtonXs).
								Width(26).
								Height(26).
								PaddingX(0).
								Selected(e.calloutMenuIdx == idx).
								Tooltip(emLabel).
								KeepFocus().
								Child(func(c *ui.Context) {
									ui.Text(c, nextEm).FontSize(14).SingleLine()
								}).
								OnClick(func() {
									applyCalloutIdx(idx)
								}).
								Render(c).
								Label(emLabel)
							if el.Hovered() {
								e.calloutMenuIdx = idx
							}
						}
					})
				})
			})
		pop.Absolute().Left(left).Top(top).KeepFocus()
		e.trackOverlay(pop)
	})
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

type inlineNoteLinkHit struct {
	key          string
	targetID     string
	label        string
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
	if st == nil || st.doc == nil || width <= 0 {
		return nil, nil
	}
	wrapW := richtextWrapWidth(width)
	textVer := st.doc.Version()
	wBkt := layoutWidthBucket(wrapW)
	dark := theme.Dark()
	var mathVer uint32
	if st.reg != nil {
		mathVer = st.reg.mathMetricsVer
	}
	if st.noteLinkLayoutValid &&
		st.noteLinkLayoutVer == textVer &&
		st.noteLinkLayoutWidthBkt == wBkt &&
		st.noteLinkLayoutFontSz == font.Size &&
		st.noteLinkLayoutLineH == font.LineHeight &&
		st.noteLinkLayoutFamily == font.Family &&
		st.noteLinkLayoutWeight == font.Weight &&
		st.noteLinkLayoutDark == dark &&
		st.noteLinkLayoutMathVer == mathVer {
		return st.noteLinkLayout, st.noteLinkLayoutHits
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
				StyleInlineMathSpan(r.Attributes.Tag, &sp, st.reg)
			}
			if at := r.Attributes.Attachment; at != nil {
				sp.ObjectWidth, sp.ObjectHeight = at.Width, at.Height
				if sp.ObjectDescent > 0 && sp.ObjectDescent < sp.ObjectHeight {
					sp.ObjectHeight -= sp.ObjectDescent
				}
			}
			u16Len := 0
			for _, rn := range r.Text {
				u16Len += utf16.RuneLen(rn)
			}
			if strings.HasPrefix(r.Attributes.Link, noteLinkScheme) {
				key := strings.TrimPrefix(r.Attributes.Link, noteLinkScheme)
				if nl, exists := st.reg.noteLinks[key]; exists {
					tid := strings.TrimSpace(attrStr(nl.Attrs, "targetId"))
					lbl := strings.TrimSpace(attrStr(nl.Attrs, "label"))
					if lbl == "" {
						lbl = strings.TrimSpace(attrStr(nl.Attrs, "rawTarget"))
					}
					hits = append(hits, inlineNoteLinkHit{
						key:          key,
						targetID:     tid,
						label:        lbl,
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
	var tl *ui.TextLayout
	if len(hits) > 0 {
		tl = ui.ShapeRichTextWith(spans, font, ui.TextShape{Width: wrapW})
	} else {
		hits = nil
	}
	st.noteLinkLayoutValid = true
	st.noteLinkLayoutVer = textVer
	st.noteLinkLayoutWidthBkt = wBkt
	st.noteLinkLayoutFontSz = font.Size
	st.noteLinkLayoutLineH = font.LineHeight
	st.noteLinkLayoutFamily = font.Family
	st.noteLinkLayoutWeight = font.Weight
	st.noteLinkLayoutDark = dark
	st.noteLinkLayoutMathVer = mathVer
	st.noteLinkLayout = tl
	st.noteLinkLayoutHits = hits
	return tl, hits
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

const noteLinkHoverDelay = 260 * time.Millisecond

func (e *BlockEditor) openNoteLinkTarget(targetID, label, heading string, split bool) {
	e.clearNoteLinkHover()
	if split && e.deps.OnOpenNoteLinkSplit != nil {
		e.deps.OnOpenNoteLinkSplit(targetID, label, heading)
		return
	}
	if e.deps.OnOpenNoteLink != nil {
		e.deps.OnOpenNoteLink(targetID, label, heading)
	}
}

func (e *BlockEditor) clearNoteLinkHover() {
	e.hoverNoteKey = ""
	e.hoverNoteTargetID = ""
	e.hoverNoteLabel = ""
	e.hoverNoteIsWhiteboard = false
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
		if h.targetID == "" && h.label == "" {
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
					e.hoverNoteLabel = h.label
					e.hoverNoteIsWhiteboard = h.isWhiteboard
					e.hoverNoteSince = c.Now()
					c.After(noteLinkHoverDelay)
				} else if elapsed := c.Now().Sub(e.hoverNoteSince); elapsed < noteLinkHoverDelay {
					c.After(noteLinkHoverDelay - elapsed)
				}
				return
			}
		}
	}
	if strings.HasPrefix(e.hoverNoteKey, prefix) {
		e.clearNoteLinkHover()
	}
}

func (e *BlockEditor) resolveNoteHoverPreview(targetID, label string) (*contracts.NoteHoverPreview, bool) {
	if e.deps.GetNoteHoverPreview != nil {
		if prev, ok := e.deps.GetNoteHoverPreview(targetID, label); ok && prev != nil {
			return prev, true
		}
	}
	if targetID != "" {
		if note, ok := e.findLinkableNoteByID(targetID); ok {
			return &contracts.NoteHoverPreview{
				NoteID:     note.ID,
				Title:      note.Title,
				FolderPath: note.FolderPath,
				Excerpt:    note.Excerpt,
			}, true
		}
	}
	if trimmedLabel := strings.TrimSpace(label); trimmedLabel != "" && e.deps.ListLinkableNotes != nil {
		for _, n := range e.deps.ListLinkableNotes() {
			if strings.EqualFold(strings.TrimSpace(n.Title), trimmedLabel) {
				return &contracts.NoteHoverPreview{
					NoteID:     n.ID,
					Title:      n.Title,
					FolderPath: n.FolderPath,
					Excerpt:    n.Excerpt,
				}, true
			}
		}
	}
	return nil, false
}

func splitOpenShortcutHint() string {
	if runtime.GOOS == "darwin" {
		return "Click to open · ⌘Click for Split View"
	}
	return "Click to open · Ctrl+Click for Split View"
}

func (e *BlockEditor) renderNoteLinkHoverOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if e.hoverNoteKey == "" || (e.hoverNoteTargetID == "" && e.hoverNoteLabel == "") {
		return
	}
	if c.Now().Sub(e.hoverNoteSince) < noteLinkHoverDelay {
		return
	}
	prev, ok := e.resolveNoteHoverPreview(e.hoverNoteTargetID, e.hoverNoteLabel)
	if !ok || prev == nil {
		e.clearNoteLinkHover()
		return
	}
	title := strings.TrimSpace(prev.Title)
	if title == "" {
		title = strings.TrimSpace(e.hoverNoteLabel)
	}
	if title == "" {
		title = "Untitled"
	}
	leadingIcon := "doc-blue-lines"
	if e.hoverNoteIsWhiteboard {
		leadingIcon = "board"
	}
	hasPills := strings.TrimSpace(prev.FolderPath) != "" || len(prev.Tags) > 0
	hasExcerpt := strings.TrimSpace(prev.Excerpt) != ""

	ui.Overlay(c, func() {
		e.glassOverlayRenderedThisFrame = true
		_, _, _, _ = props.NoteID, hasPills, hasExcerpt, leadingIcon
		estH := float32(78)
		if hasPills {
			estH += 22
		}
		if hasExcerpt {
			estH += 46
		}
		left, top, _, _ := e.placePopover(c, e.hoverNoteRect, design.AlignStart, 316, estH, 220)
		pop := design.NewPopover("notelink-hover-card").
			Width(316).
			Render(c, func(c *ui.Context) {
				ui.Column(c).Padding(10, 12).Gap(6).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						design.Icon(c, leadingIcon, 14, theme.Link())
						ui.Text(c, title).
							Grow(1).MinWidth(0).
							Font(theme.UIFamily()).FontSize(13).FontWeight(600).
							TextColor(design.ColorForeground()).SingleLine()
						if upd := strings.TrimSpace(prev.UpdatedLabel); upd != "" {
							ui.Text(c, upd).
								Shrink(0).
								Font(theme.UIFamily()).FontSize(10.5).
								TextColor(design.ColorMutedForeground()).SingleLine()
						}
					})
					if hasPills {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Wrap().Children(func() {
							if fp := strings.TrimSpace(prev.FolderPath); fp != "" {
								ui.Row(c).AlignItems(ui.Center).Gap(4).
									Background(design.ColorSurfaceSubtle()).
									Border(0.5, design.ColorSurfaceRim()).
									Radius(4).Padding(1, 6).
									Children(func() {
										design.Icon(c, "folder", 10, design.ColorMutedForeground())
										ui.Text(c, fp).Font(theme.UIFamily()).FontSize(10.5).TextColor(design.ColorMutedForeground()).SingleLine()
									})
							}
							maxTags := min(len(prev.Tags), 3)
							for i := 0; i < maxTags; i++ {
								tg := strings.TrimSpace(strings.TrimPrefix(prev.Tags[i], "#"))
								if tg == "" {
									continue
								}
								ui.Row(c).AlignItems(ui.Center).
									Background(design.ColorSurfaceSubtle()).
									Border(0.5, design.ColorSurfaceRim()).
									Radius(4).Padding(1, 6).
									Children(func() {
										ui.Text(c, "#"+tg).Font(theme.UIFamily()).FontSize(10.5).TextColor(design.ColorMutedForeground()).SingleLine()
									})
							}
							if extra := len(prev.Tags) - maxTags; extra > 0 {
								ui.Text(c, fmt.Sprintf("+%d", extra)).Font(theme.UIFamily()).FontSize(10.5).TextColor(design.ColorMutedForeground()).SingleLine()
							}
						})
					}
					if hasExcerpt {
						ui.Text(c, strings.TrimSpace(prev.Excerpt)).
							Font(theme.UIFamily()).FontSize(12).
							TextColor(design.ColorMutedForeground()).
							MaxLines(3)
					}
					ui.Text(c, splitOpenShortcutHint()).
						Font(theme.UIFamily()).FontSize(10.5).
						TextColor(design.Alpha(design.ColorMutedForeground(), 0.78)).
						SingleLine()
				})
			})
		pop.Absolute().Left(left).Top(top).IgnoreInput(true).PassThrough()
	})
}

// listItemDropSide resolves vertical drop placement inside a list with 35%/65% hysteresis
// for same-list drags, shared identically by DragOver and Drop handlers.
func listItemDropSide(doc *DocumentAST, list *[]*BlockNode, activeDragID string, targetIdx int, py, h float32) blockDropSide {
	if h <= 0 {
		h = 26
	}
	side := dropBefore
	if py >= h*0.5 {
		side = dropAfter
	}
	if doc != nil && list != nil && activeDragID != "" {
		if srcLoc, okS := doc.FindBlock(activeDragID); okS && srcLoc.List == list {
			if srcLoc.Index < targetIdx && py >= h*0.35 {
				side = dropAfter
			} else if srcLoc.Index > targetIdx && py <= h*0.65 {
				side = dropBefore
			}
		}
	}
	return side
}
