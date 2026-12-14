package editor

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	mygoeditor "github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/renderers"
)

// codeBlockState caches the mygo/ui/editor.State and Mermaid view mode for a codeBlock node.
type codeBlockState struct {
	edState                 *mygoeditor.State
	mermaidMode             int // 0 = Split, 1 = Preview, 2 = Code
	mermaidPreviewSrc       string
	mermaidPreviewReady     bool
	mermaidPendingSrc       string
	mermaidPendingSince     time.Time
	lastCode                string
	lastLang                string
	lastBufVer              uint64
	lastSelAnchor           int
	lastSelCaret            int
	copiedUntil             time.Time
	lastFindScrolledMatch   int
	lastFindScrolledVersion int
	findHLBufVer            uint64
	findHLGen               int
	findHLActive            int
	findHLDark              bool
	findHLHadMatch          bool
	lastUsedFrame           uint64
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

func (e *BlockEditor) isMermaidPreviewCodeBlock(blk *BlockNode) bool {
	if blk == nil || blk.Type != "codeBlock" {
		return false
	}
	if tiptap.NormalizeCodeLanguage(blk.AttrString("language")) != "mermaid" {
		return false
	}
	readOnly := e.hasLastProps && e.lastProps.ReadOnly
	cs := e.getOrSyncCodeState(blk, readOnly)
	return cs != nil && cs.mermaidMode == 1
}

func (e *BlockEditor) beginBlockMathEdit(blk *BlockNode, anchor ui.Rect) {
	if blk == nil || blk.Type != "blockMath" {
		return
	}
	orig := blk.AttrString("latex")
	e.history.BreakCoalescing()
	e.mathEditBlockID = blk.ID
	e.mathEditLatex = orig
	e.mathEditOrigLatex = orig
	e.mathEditHadLiveMut = false
	e.mathEditFocusInput = true
	if anchor.W > 0 || anchor.H > 0 {
		e.mathEditAnchorRect = anchor
	}
}

func (e *BlockEditor) cancelBlockMathEdit(props contracts.BlockEditorProps) {
	mathID := e.mathEditBlockID
	orig := e.mathEditOrigLatex
	hadLiveMut := e.mathEditHadLiveMut
	e.mathEditBlockID = ""
	e.mathEditLatex = ""
	e.mathEditOrigLatex = ""
	e.mathEditHadLiveMut = false
	e.mathEditFocusInput = false
	e.mathEditLayout = nil
	e.mathEditLayoutText = ""
	e.mathEditLayoutFont = ""
	e.mathEditLayoutSize = 0
	if mathID == "" {
		return
	}
	if loc, ok := e.doc.FindBlock(mathID); ok && loc.Block != nil && loc.Block.Type == "blockMath" {
		changed := loc.Block.AttrString("latex") != orig
		if changed {
			if w := e.ensureBlockWritable(mathID); w != nil {
				w.SetAttr("latex", orig)
			} else {
				loc.Block.SetAttr("latex", orig)
			}
		}
		if hadLiveMut {
			cKey := "math:" + mathID
			e.history.DropUndoWithCoalesceKey(cKey)
			e.history.BreakCoalescing()
		}
		if changed {
			if e.find.open {
				e.recomputeFindMatches()
			}
			e.emitChangeWithFlags(props, false, false)
		}
		e.selectBlock(mathID)
		return
	}
	e.invalidate()
}

func (e *BlockEditor) openBlockMathEditor(blk *BlockNode) {
	if blk == nil || blk.Type != "blockMath" {
		return
	}
	e.closeInlineMenus()
	e.blockMenuID = ""
	e.selectedBlockID = ""
	e.requestSelectFocusID = ""
	e.lastSelectedFocusedID = ""
	e.dismissedSelectedBlockID = ""
	e.focusedBlockID = ""
	e.beginBlockMathEdit(blk, e.selectedBlockAnchorRect)
	e.invalidate()
}

func (e *BlockEditor) blockInlineMathExtents(blk *BlockNode) (maxAscent, maxDescent float32) {
	if blk == nil || !hasInlineMathNode(blk.Inlines) {
		return 0, 0
	}
	st := e.getOrSyncRichState(blk)
	if st == nil || st.reg == nil {
		return 0, 0
	}
	for _, m := range st.reg.mathMetrics {
		if m.ascent > maxAscent {
			maxAscent = m.ascent
		}
		if m.descent > maxDescent {
			maxDescent = m.descent
		}
	}
	return maxAscent, maxDescent
}

func hasInlineMathNode(inlines []InlineNode) bool {
	for _, in := range inlines {
		if in.Type == "inlineMath" {
			return true
		}
	}
	return false
}

// --- Code Block & Mermaid Tri-Mode (theme.CodeBg / theme.CodeBorder + design.Popover + design.GhostButton) ---

var (
	moteCodeThemeMu        sync.Mutex
	moteCodeThemeDark      bool
	moteCodeThemeBg        ui.Color
	moteCodeThemeText      ui.Color
	moteCodeThemeFocused   *mygoeditor.Theme
	moteCodeThemeUnfocused *mygoeditor.Theme
)

func moteCodeTheme(focused bool) *mygoeditor.Theme {
	dark := theme.Dark()
	bg := theme.CodeBg()
	fg := theme.Text()
	moteCodeThemeMu.Lock()
	if moteCodeThemeFocused != nil && moteCodeThemeUnfocused != nil &&
		moteCodeThemeDark == dark && moteCodeThemeBg == bg && moteCodeThemeText == fg {
		ct := moteCodeThemeUnfocused
		if focused {
			ct = moteCodeThemeFocused
		}
		moteCodeThemeMu.Unlock()
		return ct
	}
	moteCodeThemeMu.Unlock()

	ct := &mygoeditor.Theme{Background: bg, Text: fg}
	set := func(k mygoeditor.TokenKind, col ui.Color) { ct.Tokens[k] = mygoeditor.TokenStyle{Color: col} }

	blue := themeHueOrText("blue")
	green := themeHueOrText("green")
	orange := themeHueOrText("orange")
	purple := themeHueOrText("purple")
	red := themeHueOrText("red")
	yellow := themeHueOrText("yellow")

	for _, k := range []mygoeditor.TokenKind{mygoeditor.TokenText, mygoeditor.TokenVariable, mygoeditor.TokenEscape} {
		set(k, fg)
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

	// Non-zero RGB with A=0 bypasses mygoeditor Theme.resolve's `== (ui.Color{})` default fill
	// so resting unfocused code blocks paint zero active-line band or bracket-match box.
	ctUnfocused := *ct
	transparentSentinel := ui.Color{R: 1, G: 0, B: 0, A: 0}
	ctUnfocused.ActiveLine = transparentSentinel
	ctUnfocused.MatchingBracket = transparentSentinel

	moteCodeThemeMu.Lock()
	moteCodeThemeDark = dark
	moteCodeThemeBg = bg
	moteCodeThemeText = fg
	moteCodeThemeFocused = ct
	moteCodeThemeUnfocused = &ctUnfocused
	out := moteCodeThemeUnfocused
	if focused {
		out = moteCodeThemeFocused
	}
	moteCodeThemeMu.Unlock()
	return out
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
	softWrap := blk.AttrBool("wrap", true)
	lineNums := mygoeditor.LineNumbersOff
	if blk.AttrBool("lineNumbers", false) {
		lineNums = mygoeditor.LineNumbersOn
	}
	st, ok := e.codeStates[blk.ID]
	if !ok {
		buf := mygoeditor.NewBuffer(src)
		if l := mygoeditor.LanguageNamed(lang); l != nil {
			buf.SetLanguage(l)
		}
		initMermaidMode := 0
		if lang == "mermaid" && strings.TrimSpace(src) != "" {
			initMermaidMode = 1
		}
		st = &codeBlockState{
			edState: &mygoeditor.State{
				Buffer:       buf,
				Font:         ui.Font{Family: theme.MonoFamily(), Size: 13},
				LineHeight:   1.55,
				SoftWrap:     softWrap,
				FitContent:   true,
				NoScrollbars: softWrap,
				NoFolding:    true,
				ReadOnly:     readOnly,
				LineNumbers:  lineNums,
				NoActiveLine: e.focusedBlockID != blk.ID,
				Theme:        moteCodeTheme(e.focusedBlockID == blk.ID),
				Placeholder:  "Write code…",
			},
			mermaidMode:           initMermaidMode,
			mermaidPreviewSrc:     src,
			mermaidPreviewReady:   true,
			mermaidPendingSrc:     src,
			lastCode:              src,
			lastLang:              lang,
			lastBufVer:            buf.Version(),
			lastFindScrolledMatch: -1,
			lastUsedFrame:         e.frameSeq,
		}
		e.codeStates[blk.ID] = st
		return st
	}
	st.lastUsedFrame = e.frameSeq
	isFocused := e.focusedBlockID == blk.ID
	st.edState.ReadOnly = readOnly
	st.edState.SoftWrap = softWrap
	st.edState.NoScrollbars = softWrap
	st.edState.LineNumbers = lineNums
	st.edState.NoActiveLine = !isFocused
	st.edState.Theme = moteCodeTheme(isFocused)
	if st.lastLang != lang {
		st.edState.Buffer.SetLanguage(mygoeditor.LanguageNamed(lang))
		st.lastLang = lang
	}
	if src != st.lastCode && st.edState.Buffer.String() != src {
		st.edState.Buffer.Reset(src)
		st.lastCode = src
		st.mermaidPreviewSrc = src
		st.mermaidPreviewReady = true
		st.mermaidPendingSrc = src
		st.lastBufVer = st.edState.Buffer.Version()
		sel := st.edState.Selection()
		st.lastSelAnchor, st.lastSelCaret = sel.Anchor, sel.Head
	}
	return st
}

func (e *BlockEditor) navigateFromCodeBlock(blk *BlockNode, key ui.Key, props contracts.BlockEditorProps) bool {
	var navs []*BlockNode
	collectNavigableBlocks(e.doc.Blocks, &navs)
	idx := -1
	for i, nb := range navs {
		if nb.ID == blk.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	if key == ui.KeyUp || key == ui.KeyDown {
		if loc, hasLoc := e.doc.FindBlock(blk.ID); hasLoc {
			if cl, col, _, inCol := EnclosingColumn(loc); inCol {
				var colNavs []*BlockNode
				collectNavigableBlocks(col.Children, &colNavs)
				colNavIdx := -1
				for i, nb := range colNavs {
					if nb.ID == blk.ID {
						colNavIdx = i
						break
					}
				}
				clFirstIdx, clLastIdx := e.navigableSpanForBlock(navs, cl)
				if key == ui.KeyUp {
					if colNavIdx > 0 {
						e.focusBlockWithCaret(colNavs[colNavIdx-1], true)
						return true
					}
					if clFirstIdx > 0 {
						e.focusBlockWithCaret(navs[clFirstIdx-1], true)
						return true
					}
					if clFirstIdx == 0 && props.OnUpAtDocStart != nil {
						e.closeInlineMenus()
						e.selectedBlockID = ""
						clear(e.selectedBlockIDs)
						e.focusedBlockID = ""
						props.OnUpAtDocStart()
						return true
					}
					return false
				}
				if key == ui.KeyDown {
					if colNavIdx >= 0 && colNavIdx+1 < len(colNavs) {
						e.focusBlockWithCaret(colNavs[colNavIdx+1], false)
						return true
					}
					if clLastIdx >= 0 && clLastIdx+1 < len(navs) {
						e.focusBlockWithCaret(navs[clLastIdx+1], false)
						return true
					}
					return false
				}
			}
		}
	}
	if key == ui.KeyUp || key == ui.KeyLeft {
		if idx > 0 {
			e.focusBlockWithCaret(navs[idx-1], true)
			return true
		}
		if idx == 0 && key == ui.KeyUp && props.OnUpAtDocStart != nil {
			e.closeInlineMenus()
			e.selectedBlockID = ""
			clear(e.selectedBlockIDs)
			e.focusedBlockID = ""
			props.OnUpAtDocStart()
			return true
		}
	}
	if (key == ui.KeyDown || key == ui.KeyRight) && idx+1 < len(navs) {
		e.focusBlockWithCaret(navs[idx+1], false)
		return true
	}
	return false
}

func (e *BlockEditor) renderCodeBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps) {
	lang := tiptap.NormalizeCodeLanguage(blk.AttrString("language"))
	st := e.getOrSyncCodeState(blk, props.ReadOnly)
	isMermaid := lang == "mermaid"
	isMermaidPreview := isMermaid && st.mermaidMode == 1

	st.edState.OnInput = func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputPointerMove && e.mouseSel.active && e.mouseSel.crossedBlock {
			return true
		}
		if ev.Kind == ui.InputCommand {
			switch ev.Text {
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
			case "selectAll":
				if len(e.selectedBlockIDs) > 0 {
					if !e.allSelectableUnitsSelected() {
						e.selectAllBlocks()
					}
					return true
				}
				sel := st.edState.Selection()
				n := st.edState.Buffer.Len()
				if n > 0 && !(sel.Start() == 0 && sel.End() == n) {
					return false
				}
				e.selectAllBlocks()
				return true
			case "copy":
				if len(e.selectedBlockIDs) > 0 {
					e.copySelectedBlocks(c)
					return true
				}
			case "cut":
				if len(e.selectedBlockIDs) > 0 && !props.ReadOnly {
					if e.copySelectedBlocks(c) {
						e.deleteSelectedBlocks(props)
					}
					return true
				}
			case "paste":
				if len(e.selectedBlockIDs) > 0 && !props.ReadOnly {
					return e.pasteOverSelectedBlocks(c, false, props)
				}
			case "pasteAndMatchStyle":
				if len(e.selectedBlockIDs) > 0 && !props.ReadOnly {
					return e.pasteOverSelectedBlocks(c, true, props)
				}
			}
			return false
		}
		if ev.Kind != ui.InputKeyDown {
			if ev.Kind == ui.InputText && len(e.selectedBlockIDs) > 0 {
				if !props.ReadOnly && ev.Text != "" {
					return e.replaceSelectedBlocksWithText(ev.Text, props)
				}
				e.clearMultiBlockSelection()
			}
			return false
		}
		if ev.Mods == ui.Cmd && ev.Key == ui.KeyF {
			e.OpenFindReplace(false)
			return true
		}
		if ev.Mods == (ui.Cmd|ui.Alt) && ev.Key == ui.KeyF {
			e.OpenFindReplace(true)
			return true
		}
		if (e.find.open || e.find.query != "") && ev.Key == ui.KeyG && (ev.Mods == ui.Cmd || ev.Mods == (ui.Cmd|ui.Shift)) {
			if !e.find.open {
				e.find.open = true
				e.recomputeFindMatches()
			}
			if ev.Mods&ui.Shift != 0 {
				e.FindNavigate(-1, props)
			} else {
				e.FindNavigate(1, props)
			}
			return true
		}
		if !props.ReadOnly && !props.DisableComments && ev.Mods == (ui.Cmd|ui.Shift) && ev.Key == ui.KeyM {
			e.OpenSelectionOrBlockComment(props)
			return true
		}
		if isUndoKey(ev.Key, ev.Mods) {
			if !props.ReadOnly {
				e.Undo()
			}
			return true
		}
		if isRedoKey(ev.Key, ev.Mods) {
			if !props.ReadOnly {
				e.Redo()
			}
			return true
		}
		if len(e.selectedBlockIDs) > 0 {
			if e.handleMultiSelectionKey(c, ev.Key, ev.Mods, props) {
				return true
			}
		}
		if ev.Key == ui.KeyEscape && ev.Mods == 0 {
			return e.handleEscape(props)
		}
		if ev.Mods == ui.Cmd && ev.Key == ui.KeyA {
			sel := st.edState.Selection()
			n := st.edState.Buffer.Len()
			if n > 0 && !(sel.Start() == 0 && sel.End() == n) {
				return false
			}
			e.selectAllBlocks()
			return true
		}
		if ev.Mods == ui.Shift && (ev.Key == ui.KeyUp || ev.Key == ui.KeyDown || ev.Key == ui.KeyLeft || ev.Key == ui.KeyRight) {
			switch ev.Key {
			case ui.KeyUp:
				if st.edState.CursorPos().Line == 0 {
					if e.startMultiBlockSelectionFrom(blk.ID, -1) {
						return true
					}
				}
			case ui.KeyDown:
				lastLine := max(0, st.edState.Buffer.LineCount()-1)
				if st.edState.CursorPos().Line >= lastLine {
					if e.startMultiBlockSelectionFrom(blk.ID, +1) {
						return true
					}
				}
			case ui.KeyLeft:
				if st.edState.Selection().Head <= 0 {
					if e.startMultiBlockSelectionFrom(blk.ID, -1) {
						return true
					}
				}
			case ui.KeyRight:
				if st.edState.Selection().Head >= st.edState.Buffer.Len() {
					if e.startMultiBlockSelectionFrom(blk.ID, +1) {
						return true
					}
				}
			}
		}
		if !props.ReadOnly && ev.Mods == ui.Cmd && ev.Key == ui.KeyD {
			return e.duplicateBlockByID(blk.ID, false, props)
		}
		if !props.ReadOnly && ev.Mods == (ui.Cmd|ui.Shift) && ev.Key == ui.KeyUp {
			return e.moveBlockByShortcut(blk.ID, -1, false, props)
		}
		if !props.ReadOnly && ev.Mods == (ui.Cmd|ui.Shift) && ev.Key == ui.KeyDown {
			return e.moveBlockByShortcut(blk.ID, +1, false, props)
		}
		if ev.Mods == ui.Cmd && ev.Key == ui.KeyEnter {
			if props.OnSubmitShortcut != nil {
				props.OnSubmitShortcut()
				return true
			}
			if !props.ReadOnly {
				e.flushPendingEditsToHistory(false)
				e.history.BreakCoalescing()
				var newP *BlockNode
				e.mutateStructural(props, func() bool {
					newP = NewParagraphBlock("")
					e.doc.InsertBlockAfter(blk.ID, newP)
					return true
				})
				if newP != nil {
					e.rebuildRichStateFromAST(newP, 0)
					e.focusedBlockID = newP.ID
					e.requestFocusBlockID = newP.ID
					e.invalidate()
				}
				return true
			}
		}
		if props.ReadOnly {
			return false
		}
		if ev.Mods == 0 && ev.Key == ui.KeyBackspace && st.edState.Buffer.Len() == 0 {
			var nextID string
			e.mutateStructural(props, func() bool {
				var ok bool
				nextID, ok = e.doc.ConvertBlock(blk.ID, "paragraph")
				if ok {
					delete(e.codeStates, blk.ID)
				}
				return ok
			})
			if nextID != "" {
				if tLoc, found := e.doc.FindBlock(nextID); found {
					e.rebuildRichStateFromAST(tLoc.Block, 0)
					e.focusedBlockID = nextID
					e.requestFocusBlockID = nextID
					e.invalidate()
				}
			}
			return true
		}
		if ev.Mods == 0 && ev.Key == ui.KeyUp {
			sel := st.edState.Selection()
			if sel.Empty() && st.edState.CursorPos().Line == 0 {
				return e.navigateFromCodeBlock(blk, ui.KeyUp, props)
			}
		}
		if ev.Mods == 0 && ev.Key == ui.KeyDown {
			sel := st.edState.Selection()
			lastLine := max(0, st.edState.Buffer.LineCount()-1)
			if sel.Empty() && st.edState.CursorPos().Line >= lastLine {
				return e.navigateFromCodeBlock(blk, ui.KeyDown, props)
			}
		}
		if ev.Mods == 0 && ev.Key == ui.KeyLeft {
			sel := st.edState.Selection()
			if sel.Empty() && sel.Start() == 0 {
				return e.navigateFromCodeBlock(blk, ui.KeyLeft, props)
			}
		}
		if ev.Mods == 0 && ev.Key == ui.KeyRight {
			sel := st.edState.Selection()
			if sel.Empty() && sel.End() >= st.edState.Buffer.Len() {
				return e.navigateFromCodeBlock(blk, ui.KeyRight, props)
			}
		}
		return false
	}

	isSelected := e.selectedBlockID == blk.ID
	copied := c.Now().Before(st.copiedUntil)
	if copied {
		c.After(st.copiedUntil.Sub(c.Now()))
	}

	card := ui.Column(c.Key("code-card-" + blk.ID)).
		Radius(design.SurfaceRadiusBlock()).
		Clip().
		Transition(design.WithMotion(c, design.TransitionColors()))

	// Reveal floating corner pill on hover, block selection, active language menu, or brief Copy confirmation —
	// NOT while typing inside the code editor, so lines 1-2 stay unobstructed on long lines.
	cardHovered := card.Hovered()
	showChrome := cardHovered || isSelected || e.codeLangMenuID == blk.ID || copied

	cardBg := theme.CodeBg()
	cardBorder := theme.CodeBorder()
	if isMermaidPreview {
		cardBg = ui.Color{}
		// Keep populated Mermaid preview borderless at rest (matching whiteboard & display math);
		// reveal subtle rim only on hover, selection, or open header controls.
		cardBorder = ui.Color{}
		if showChrome {
			cardBorder = design.ColorSurfaceRim()
		}
	}
	card.Background(cardBg).Border(1, cardBorder)

	card.Children(func() {
		cardW := card.Bounds().W
		if cardW <= 0 {
			if e.curPaperInnerW > 0 {
				cardW = e.curPaperInnerW
			} else {
				cardW = float32(max(460, props.PaperWidth-48))
			}
		}
		minCodeH := float32(22)
		if isMermaid {
			minCodeH = 44
		}
		renderCodeEditor := func() {
			e.syncCodeBlockFindHighlights(blk, st)
			ev := mygoeditor.View(c, st.edState).MinHeight(minCodeH)
			ev.ObserveInput(func(ie ui.InputEvent) {
				if isBufferMutatingInput(ie.Kind) {
					e.markCodeBlockDirty(blk.ID)
				}
				if ie.Kind == ui.InputPointerDown && ie.Button == 0 && ie.Clicks == 1 && ie.Mods == 0 {
					if u, _, ok := e.selectableUnitForID(blk.ID); ok {
						e.armCrossBlockMouseDrag(u.ID, blk.ID, ie)
					}
				}
			})
			if e.mouseSel.active && e.mouseSel.mode == mouseSelCrossBlock && e.mouseSel.pressBlockID == blk.ID {
				if btn, ok := ev.PressedButton(); ok && btn == 0 {
					e.mouseSel.pressAliveThisFrame = true
				}
			}
			if e.requestFocusBlockID == blk.ID {
				ev.Focus()
				e.requestFocusBlockID = ""
			}
			if ev.Focused() && (e.requestFocusBlockID == "" || e.requestFocusBlockID == blk.ID) && e.requestSelectFocusID == "" {
				if e.selectedBlockID != "" {
					e.selectedBlockID = ""
				}
				e.dismissedSelectedBlockID = ""
				e.lastSelectedFocusedID = ""
				if e.focusedBlockID != blk.ID {
					e.recordIfBlockBufferDirty(e.focusedBlockID)
				}
				e.focusedBlockID = blk.ID
				e.anyEditorFocused = true
			} else if ev.Focused() {
				e.anyEditorFocused = true
			}
			if curVer := st.edState.Buffer.Version(); curVer != st.lastBufVer {
				cur := st.edState.Buffer.String()
				st.lastBufVer = curVer
				if cur != st.lastCode {
					now := e.now()
					key := "code:" + blk.ID
					canCoalesce := e.history.CanCoalesce(key, now)
					prevA, prevZ := st.lastSelAnchor, st.lastSelCaret
					if canCoalesce {
						if w := e.ensureBlockWritable(blk.ID); w != nil {
							blk = w
						}
						st.lastCode = cur
						blk.SetCodeText(cur)
						e.history.TouchCoalesce(now)
					} else {
						before, w, overhead := e.cowForkBlock(blk.ID)
						if w != nil {
							blk = w
						}
						if before == nil {
							before = e.snapshotBeforeArbitraryMutation()
						}
						st.lastCode = cur
						blk.SetCodeText(cur)
						e.history.PushOwnedBytes(before, blk.ID, prevA, prevZ, key, now, overhead+estimateBlockShallowBytes(blk))
					}
					e.emitChangeWithFlags(props, false, false)
				}
			}
			delete(e.dirtyCodeIDs, blk.ID)
			sel := st.edState.Selection()
			st.lastSelAnchor, st.lastSelCaret = sel.Anchor, sel.Head
		}

		var mermaidZoomFn func()
		if isMermaid {
			renderer := e.activeRenderer(props)
			src := blk.CodeText()
			dark := theme.Dark()
			ui.Column(c.Key(fmt.Sprintf("mmd-stage-%s-%d", blk.ID, st.mermaidMode))).
				FillWidth().
				Children(func() {
					switch st.mermaidMode {
					case 0:
						ui.Row(c).FillWidth().AlignItems(ui.Stretch).Children(func() {
							ui.Column(c).Grow(1).Shrink(1).Basis(0).Padding(12, 14).
								BorderWidth(0, 1, 0, 0).BorderColor(theme.CodeBorder()).
								Children(func() {
									renderCodeEditor()
								})
							ui.Column(c).Grow(1).Shrink(1).Basis(0).Padding(10, 12).
								AlignItems(ui.Center).Justify(ui.Center).
								Children(func() {
									const mermaidSplitDebounce = 150 * time.Millisecond
									curSrc := blk.CodeText()
									previewSrc := curSrc
									if !st.mermaidPreviewReady {
										st.mermaidPreviewSrc = curSrc
										st.mermaidPreviewReady = true
										st.mermaidPendingSrc = curSrc
									} else if curSrc != st.mermaidPreviewSrc {
										now := e.now()
										if curSrc != st.mermaidPendingSrc {
											st.mermaidPendingSrc = curSrc
											st.mermaidPendingSince = now
										}
										elapsed := now.Sub(st.mermaidPendingSince)
										if elapsed >= mermaidSplitDebounce {
											st.mermaidPreviewSrc = curSrc
										} else {
											c.After(mermaidSplitDebounce - elapsed)
										}
										previewSrc = st.mermaidPreviewSrc
									} else {
										st.mermaidPendingSrc = curSrc
									}
									renderer.RenderMermaid(c, previewSrc, max(180, cardW/2-24), dark)
								})
						})
					case 1:
						st.mermaidPreviewSrc = src
						st.mermaidPreviewReady = true
						st.mermaidPendingSrc = src
						prevBox := ui.Box(c.Key("mmd-prev-"+blk.ID)).FillWidth().Padding(12, 12).Center()
						prevBox.Children(func() {
							// Consolidate Zoom into the single floating corner pill so hovering anywhere
							// on the preview diagram reveals every control cleanly with zero clipping.
							if emb, ok := renderer.(interface {
								RenderMermaidEmbedded(c *ui.Context, source string, maxWidth float32, dark, suppressZoomPill bool) func()
							}); ok && !props.ReadOnly {
								mermaidZoomFn = emb.RenderMermaidEmbedded(c, src, max(240, cardW-24), dark, true)
							} else {
								renderer.RenderMermaid(c, src, max(240, cardW-24), dark)
							}
							if !props.ReadOnly {
								// Intercept clicks on the diagram surface so 1× selects the block and
								// 2× switches straight into Split editing; corner pill sits above at ZIndex(10).
								shield := ui.Box(c.Key("mmd-click-" + blk.ID)).
									Absolute().
									Top(0).Left(0).Right(0).Bottom(0).
									Cursor(ui.CursorPointer).
									Tooltip("Double-click to edit diagram")
								if mermaidZoomFn == nil {
									shield.HitTest(func(x, y float32, r ui.Rect) bool {
										return !(x >= r.X+r.W-52 && y <= r.Y+44)
									})
								}
								shield.HandleInput(func(ev ui.InputEvent) bool {
									if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
										if ev.Clicks >= 2 {
											st.mermaidMode = 0
											e.selectedBlockID = ""
											e.focusedBlockID = blk.ID
											e.requestFocusBlockID = blk.ID
											e.invalidate()
											return true
										}
										e.selectBlock(blk.ID)
										return true
									}
									return false
								})
							}
						})
					default:
						ui.Column(c).FillWidth().Padding(12, 14).Children(func() {
							renderCodeEditor()
						})
					}
				})
		} else {
			ui.Column(c).FillWidth().Padding(12, 14).Children(func() {
				renderCodeEditor()
			})
		}

		// Unified floating corner pill revealed progressively on hover / selection
		// (0pt layout jitter and balanced vertical padding at rest). When Zoom is consolidated
		// into the pill in Mermaid preview mode, keep it top-right like every other block pill.
		alignPillLeft := isMermaidPreview && mermaidZoomFn == nil
		renderBlockCornerPillAt(c, "code-hdr-"+blk.ID, showChrome, alignPillLeft, func(btnR float32) {
			if props.ReadOnly {
				ui.Box(c).Padding(0, 6).Center().Children(func() {
					ui.Text(c, codeLanguageName(lang)).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(theme.TextCaption())
				})
			} else {
				var langRect ui.Rect
				btn := design.GhostButton("code-lang-" + blk.ID).
					Size(design.ButtonXs).
					Radius(btnR).
					Label(codeLanguageName(lang)).
					IconEnd("chevron-down").
					Tooltip("Change language").
					Selected(e.codeLangMenuID == blk.ID).
					KeepFocus().
					OnClick(func() {
						if !showChrome {
							return
						}
						if e.codeLangMenuID == blk.ID {
							e.codeLangMenuID = ""
						} else {
							e.blockMenuID = ""
							e.calloutMenuID = ""
							e.closeTableMenu()
							e.codeLangMenuID = blk.ID
							e.codeLangQuery = ""
							e.codeLangSelectedIdx = 0
							e.codeLangLastHovered = 0
							e.codeLangScrollToSel = false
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
			if isMermaid {
				design.SegmentedCompactOf(c, "mmd-mode-"+blk.ID, []string{"Split", "Preview", "Code"}, st.mermaidMode, func(idx int) {
					if !showChrome {
						return
					}
					st.mermaidMode = idx
					e.invalidate()
				})
				if mermaidZoomFn != nil {
					zoomAction := mermaidZoomFn
					design.GhostButton("mmd-zoom-" + blk.ID).
						Size(design.ButtonXs).
						Radius(btnR).
						Icon("zoom-in").
						Tooltip("Zoom diagram").
						KeepFocus().
						OnClick(func() {
							if !showChrome {
								return
							}
							zoomAction()
						}).
						Render(c).
						Label("Expand diagram")
				}
			}
			if !isMermaidPreview {
				wrapOn := blk.AttrBool("wrap", true)
				linesOn := blk.AttrBool("lineNumbers", false)
				design.GhostButton("code-wrap-" + blk.ID).
					Size(design.ButtonXs).
					Radius(btnR).
					Icon("text-wrap").
					Tooltip("Toggle word wrap").
					Selected(wrapOn).
					KeepFocus().
					OnClick(func() {
						if !showChrome {
							return
						}
						if w := e.ensureBlockWritable(blk.ID); w != nil {
							w.SetAttr("wrap", !wrapOn)
						} else {
							blk.SetAttr("wrap", !wrapOn)
						}
						if !props.ReadOnly {
							e.emitChangeWithFlags(props, false, false)
						}
						e.invalidate()
					}).
					Render(c).
					Label("Toggle word wrap")
				design.GhostButton("code-lines-" + blk.ID).
					Size(design.ButtonXs).
					Radius(btnR).
					Icon("hash").
					Tooltip("Toggle line numbers").
					Selected(linesOn).
					KeepFocus().
					OnClick(func() {
						if !showChrome {
							return
						}
						if w := e.ensureBlockWritable(blk.ID); w != nil {
							w.SetAttr("lineNumbers", !linesOn)
						} else {
							blk.SetAttr("lineNumbers", !linesOn)
						}
						if !props.ReadOnly {
							e.emitChangeWithFlags(props, false, false)
						}
						e.invalidate()
					}).
					Render(c).
					Label("Toggle line numbers")
			}
			if strings.TrimSpace(blk.CodeText()) != "" || copied {
				copyLabel := "Copy"
				copyIcon := "copy"
				if copied {
					copyLabel = "Copied"
					copyIcon = "check"
				}
				design.GhostButton("code-copy-" + blk.ID).
					Size(design.ButtonXs).
					Radius(btnR).
					Width(68).
					Icon(copyIcon).
					Label(copyLabel).
					Tooltip("Copy code").
					KeepFocus().
					OnClick(func() {
						if !showChrome {
							return
						}
						c.WriteClipboard(blk.CodeText())
						st.copiedUntil = c.Now().Add(1500 * time.Millisecond)
					}).
					Render(c)
			}
		})
	})
}

func runeRangeToUTF8ByteRange(s string, startRune, endRune int) (int, int, bool) {
	if startRune < 0 || endRune <= startRune {
		return 0, 0, false
	}
	startByte := -1
	endByte := -1
	rIdx := 0
	for bIdx := range s {
		if rIdx == startRune {
			startByte = bIdx
		}
		if rIdx == endRune {
			endByte = bIdx
			break
		}
		rIdx++
	}
	if startByte < 0 && rIdx == startRune {
		startByte = len(s)
	}
	if endByte < 0 && rIdx == endRune {
		endByte = len(s)
	}
	if startByte < 0 {
		return 0, 0, false
	}
	if endByte < 0 {
		endByte = len(s)
	}
	if endByte <= startByte {
		return 0, 0, false
	}
	return startByte, endByte, true
}

func (e *BlockEditor) syncCodeBlockFindHighlights(blk *BlockNode, st *codeBlockState) {
	if blk == nil || st == nil || st.edState == nil || st.edState.Buffer == nil {
		return
	}
	matches := e.matchesForBlock(blk.ID)
	if len(matches) == 0 {
		if st.findHLHadMatch || len(st.edState.TextBackgrounds) > 0 {
			st.edState.TextBackgrounds = nil
			st.lastFindScrolledMatch = -1
			st.findHLHadMatch = false
		}
		return
	}
	bufVer := st.edState.Buffer.Version()
	dark := theme.Dark()
	activeMatch := -1
	if e.find.Current >= matches[0].GlobalIndex && e.find.Current <= matches[len(matches)-1].GlobalIndex {
		activeMatch = e.find.Current
	}
	if st.findHLHadMatch &&
		st.findHLBufVer == bufVer &&
		st.findHLGen == e.findVersion &&
		st.findHLActive == activeMatch &&
		st.findHLDark == dark {
		return
	}
	normalBg, okN := theme.BgColor("light-yellow")
	if !okN {
		normalBg = theme.Selection()
	}
	activeBg, okA := theme.BgColor("orange")
	if !okA {
		activeBg = theme.Selection()
	}
	cur := st.edState.Buffer.String()
	bgs := make([]mygoeditor.TextBackground, 0, len(matches))
	activeFound := false
	activeStartByte := 0

	// Single forward pass over UTF-8 bytes for sorted matches: O(L + M) instead of O(M * L).
	cursorByte := 0
	cursorRune := 0
	advanceToRune := func(target int) (int, bool) {
		if target < cursorRune {
			return 0, false
		}
		for cursorRune < target && cursorByte < len(cur) {
			if cur[cursorByte] < utf8.RuneSelf {
				cursorByte++
			} else {
				_, sz := utf8.DecodeRuneInString(cur[cursorByte:])
				cursorByte += sz
			}
			cursorRune++
		}
		return cursorByte, true
	}
	for _, m := range matches {
		if m.StartRune < 0 || m.EndRune <= m.StartRune {
			continue
		}
		var sb, eb int
		var ok bool
		if m.StartRune >= cursorRune {
			if sb, ok = advanceToRune(m.StartRune); ok {
				eb, ok = advanceToRune(m.EndRune)
				ok = ok && eb > sb
			}
		} else {
			sb, eb, ok = runeRangeToUTF8ByteRange(cur, m.StartRune, m.EndRune)
		}
		if !ok {
			continue
		}
		col := normalBg
		if m.GlobalIndex == e.find.Current {
			col = activeBg
			activeFound = true
			activeStartByte = sb
		}
		bgs = append(bgs, mygoeditor.TextBackground{
			Start: sb,
			End:   eb,
			Color: col,
		})
	}
	st.edState.TextBackgrounds = bgs
	st.findHLBufVer = bufVer
	st.findHLGen = e.findVersion
	st.findHLActive = activeMatch
	st.findHLDark = dark
	st.findHLHadMatch = true
	if e.find.open && activeFound {
		if st.lastFindScrolledMatch != e.find.Current || st.lastFindScrolledVersion != e.findVersion {
			st.edState.ScrollTo(st.edState.Buffer.Pos(activeStartByte).Line)
			st.lastFindScrolledMatch = e.find.Current
			st.lastFindScrolledVersion = e.findVersion
		}
	} else {
		st.lastFindScrolledMatch = -1
	}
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

	filterCodeLangs := func(query string) []codeLanguageOption {
		return filterSupportedCodeLanguages(query)
	}
	filtered := filterCodeLangs(e.codeLangQuery)

	if len(filtered) > 0 {
		e.codeLangSelectedIdx = clampInt(e.codeLangSelectedIdx, 0, len(filtered)-1)
	} else {
		e.codeLangSelectedIdx = 0
	}

	applyCodeLang := func(chosen codeLanguageOption) {
		e.codeLangMenuID = ""
		e.codeLangQuery = ""
		e.codeLangSelectedIdx = 0
		e.codeLangLastHovered = 0
		e.codeLangScrollToSel = false
		if chosen.Value != curLang {
			e.mutateStructural(props, func() bool {
				blk.SetAttr("language", chosen.Value)
				return true
			})
		}
		e.rememberCodeLanguage(chosen.Value)
		e.focusBlockWithCaret(blk, false)
	}

	ui.Overlay(c, func() {
		align := design.AlignEnd
		if curLang == "mermaid" {
			if st := e.codeStates[blk.ID]; st != nil && st.mermaidMode == 1 {
				align = design.AlignStart
			}
		}
		left, top, fitH, _ := e.placePopover(c, anchor, align, 224, 300, 320)
		pop := design.NewPopover("code-lang-popover").
			Menu().
			Width(224).
			OnClickOutside(func() {
				e.codeLangMenuID = ""
				e.codeLangQuery = ""
				e.codeLangSelectedIdx = 0
				e.codeLangLastHovered = 0
				e.codeLangScrollToSel = false
			}).
			Render(c, func(c *ui.Context) {
				ui.Box(c).Padding(4, 6, 6, 6).Children(func() {
					var langIn ui.Element
					langField := design.NewField("code-lang-search").
						Size(design.FieldSm).
						LeadingIcon("search").
						PaddingRight(7).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("code-lang-search-input"), &e.codeLangQuery).
								Grow(1).FillHeight().MinWidth(0).
								Font(theme.UIFamily()).FontSize(design.GeoOf().Text).
								TextColor(design.ColorForeground()).
								Placeholder("Search languages…").PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).SelectionColor(theme.Selection()).
								FocusRing(false).
								Label("Search languages…")
							langIn = in
							if e.codeLangFocusSearch {
								in.Focus()
								e.codeLangFocusSearch = false
							}
							if e.codeLangQuery != "" {
								design.FieldClearButton(c, "code-lang-search-clear", "Clear", func() {
									e.codeLangQuery = ""
									filtered = filterCodeLangs("")
									e.codeLangSelectedIdx = 0
									e.codeLangLastHovered = 0
									e.codeLangScrollToSel = true
									in.Focus()
								})
							}
							if in.Changed() {
								filtered = filterCodeLangs(e.codeLangQuery)
								e.codeLangSelectedIdx = 0
								e.codeLangLastHovered = 0
								e.codeLangScrollToSel = true
							}
							if in.Shortcut(0, ui.KeyEscape) {
								e.codeLangMenuID = ""
								e.codeLangQuery = ""
								e.codeLangSelectedIdx = 0
								e.codeLangLastHovered = 0
								e.codeLangScrollToSel = false
								e.focusBlockWithCaret(blk, false)
							}
							if len(filtered) > 0 && in.Shortcut(0, ui.KeyDown) {
								e.codeLangSelectedIdx = (e.codeLangSelectedIdx + 1) % len(filtered)
								e.codeLangScrollToSel = true
								e.invalidate()
							}
							if len(filtered) > 0 && in.Shortcut(0, ui.KeyUp) {
								e.codeLangSelectedIdx = (e.codeLangSelectedIdx - 1 + len(filtered)) % len(filtered)
								e.codeLangScrollToSel = true
								e.invalidate()
							}
							if in.Shortcut(0, ui.KeyEnter) || in.Submitted() {
								filtered = filterCodeLangs(e.codeLangQuery)
								if len(filtered) > 0 {
									idx := clampInt(e.codeLangSelectedIdx, 0, len(filtered)-1)
									applyCodeLang(filtered[idx])
								}
							}
						})
					design.AttachFieldFocus(langField, langIn)
				})

				sc := ui.Scroll(c).MaxHeight(max(design.MenuRowHMin, fitH-52))
				design.ApplyScrollbar(sc, design.GeoOf().MenuR)
				sc.Children(func() {
					ui.Column(c).Children(func() {
						if len(filtered) == 0 {
							ui.Row(c).Height(design.MenuRowH).Padding(0, 12).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "No matching languages").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
							})
							return
						}
						activeIdx := clampInt(e.codeLangSelectedIdx, 0, len(filtered)-1)
						hoveredRow := 0
						for idx, opt := range filtered {
							chosen := opt
							el := design.NewMenuItem("lang-" + chosen.Value).
								Label(chosen.Label).
								Checked(chosen.Value == curLang).
								Selected(idx == activeIdx).
								KeepFocus().
								OnClick(func() {
									applyCodeLang(chosen)
								}).
								Render(c)
							if idx == activeIdx && e.codeLangScrollToSel {
								el.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
								e.codeLangScrollToSel = false
							}
							if el.Hovered() {
								hoveredRow = idx + 1
							}
						}
						if hoveredRow != e.codeLangLastHovered {
							e.codeLangLastHovered = hoveredRow
							if hoveredRow > 0 {
								e.codeLangSelectedIdx = hoveredRow - 1
								e.codeLangScrollToSel = false
								e.invalidate()
							}
						}
					})
				})
			})
		pop.Absolute().Left(left).Top(top)
		e.trackOverlay(pop)
	})
}

// --- Block Math & Streamlined Mote Equation Bar (Single Live Preview on Canvas) ---

func (e *BlockEditor) renderBlockMath(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps) {
	latex := blk.AttrString("latex")
	renderer := e.activeRenderer(props)
	empty := strings.TrimSpace(latex) == ""
	dark := theme.Dark()
	active := !props.ReadOnly && e.mathEditBlockID == blk.ID
	isSelected := e.selectedBlockID == blk.ID
	rad := design.SurfaceRadiusBlock()

	box := ui.ButtonBase(c.Key("bmath-" + blk.ID)).
		WidthPercent(100).
		Radius(rad).
		FocusRing(false).
		Transition(design.WithMotion(c, design.TransitionColors()))
	if !props.ReadOnly {
		box.Cursor(ui.CursorPointer)
	}
	hovered := !props.ReadOnly && box.Hovered()

	if empty {
		box.Padding(10, 14).
			Justify(ui.Start).
			AlignItems(ui.Center).
			Gap(10).
			Border(1, design.ColorBorder()).
			BorderStyle(ui.BorderDashed).
			Label("Add an equation")
		if hovered || active {
			box.Background(design.ColorWashHover())
		} else {
			box.Background(design.ColorSurfaceSubtle())
		}
	} else {
		// Populated blockMath stays borderless & transparent at rest (blending into document paper);
		// reserve constant 1pt border for 0pt jitter and reveal subtle rim + hover wash on hover/active/select.
		box.Justify(ui.Center).
			AlignItems(ui.Center).
			Padding(8, 12).
			Label("Equation")
		if !props.ReadOnly {
			box.Tooltip("Click to edit equation")
		}
		if hovered || active {
			box.Background(design.ColorWashHover()).Border(1, design.ColorSurfaceRim())
		} else if isSelected {
			box.Border(1, design.ColorSurfaceRim())
		} else {
			box.Border(1, ui.Color{})
		}
	}

	maxW := box.Bounds().W
	if maxW <= 0 {
		if e.curPaperInnerW > 0 {
			maxW = max(float32(160), e.curPaperInnerW-24)
		} else {
			maxW = float32(max(360, props.PaperWidth-64))
		}
	}
	box.Children(func() {
		if empty {
			muted := design.ColorMutedForeground()
			ui.Text(c, "TeX").
				SingleLine().
				Font("Times New Roman, Georgia, STIXGeneral, serif").
				FontSize(design.TextCompact).
				TextColor(muted)
			ui.Text(c, "Add an equation").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(design.TextCompact).
				TextColor(muted)
		} else {
			mathErr := validateBlockMathLatex(latex, renderer)
			if mathErr != "" {
				ui.Column(c).AlignItems(ui.Center).Gap(4).Children(func() {
					renderer.RenderBlockMath(c, latex, maxW, dark)
					ui.Text(c, mathErr).
						Font(theme.UIFamily()).
						FontSize(11).
						TextColor(design.ColorDestructive())
				})
			} else {
				renderer.RenderBlockMath(c, latex, maxW, dark)
			}
		}
	})

	boxRect := box.Bounds()
	if box.Clicked() && !props.ReadOnly {
		e.beginBlockMathEdit(blk, boxRect)
	}
	if e.mathEditBlockID == blk.ID && (boxRect.W > 0 || boxRect.H > 0) {
		e.mathEditAnchorRect = boxRect
	}
}

func renderEquationDoneButton(c *ui.Context, id string, onClick func()) ui.Element {
	fg := design.ColorBrandAccentForeground()
	btn := design.AccentButton(id).
		Height(28).
		Radius(6).
		PaddingX(10).
		Tooltip("Done (Enter)").
		OnClick(onClick).
		Child(func(c *ui.Context) {
			ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
				ui.Text(c, "Done").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(13).
					FontWeight(500).
					TextColor(fg)
				ui.Text(c, "↵").
					SingleLine().
					Font(theme.MonoFamily()).
					FontSize(12).
					TextColor(design.Alpha(fg, 0.78))
			})
		}).
		Render(c)
	btn.Label("Done")
	return btn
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

	anchor := e.mathEditAnchorRect
	if anchor.W == 0 && anchor.H == 0 {
		anchor = e.focusedAnchorBounds
	}
	if anchor.W == 0 && anchor.H == 0 {
		anchor = ui.Rect{X: 120, Y: 160, W: 360, H: 44}
	}

	const popW float32 = 420
	const mathFontSize float32 = 13
	const mathWrapW float32 = 312
	monoFam := theme.MonoFamily()
	lineCount := 1 + strings.Count(e.mathEditLatex, "\n")
	if strings.TrimSpace(e.mathEditLatex) != "" {
		if e.mathEditLayout == nil ||
			e.mathEditLayoutText != e.mathEditLatex ||
			e.mathEditLayoutFont != monoFam ||
			e.mathEditLayoutSize != mathFontSize {
			e.mathEditLayout = ui.ShapeText(e.mathEditLatex, ui.Font{Family: monoFam, Size: mathFontSize}, mathWrapW)
			e.mathEditLayoutText = e.mathEditLatex
			e.mathEditLayoutFont = monoFam
			e.mathEditLayoutSize = mathFontSize
		}
		if e.mathEditLayout != nil {
			if n := len(e.mathEditLayout.Lines()); n > lineCount {
				lineCount = n
			}
		}
	}
	visLines := min(max(lineCount, 1), 8)
	taH := float32(visLines)*19 + 4
	estH := max(66, taH+36)

	commitAndClose := func(nextLatex string, restoreFocus bool) {
		if nextLatex != blk.AttrString("latex") {
			e.mathEditLatex = nextLatex
			e.mutateBlockCoalesced(props, blk.ID, "math:"+blk.ID, false, false, func(w *BlockNode) bool {
				w.SetAttr("latex", nextLatex)
				return true
			})
		}
		e.history.BreakCoalescing()
		e.mathEditBlockID = ""
		e.mathEditOrigLatex = ""
		e.mathEditHadLiveMut = false
		e.mathEditFocusInput = false
		e.mathEditLayout = nil
		e.mathEditLayoutText = ""
		e.mathEditLayoutFont = ""
		e.mathEditLayoutSize = 0
		if restoreFocus {
			e.selectBlock(blk.ID)
		} else {
			e.invalidate()
		}
	}

	ui.Overlay(c, func() {
		left, top, _, _ := e.placePopover(c, anchor, design.AlignStart, popW, estH, 240)
		pop := design.NewPopover("block-math-popover").
			Width(popW).
			OnClickOutside(func() {
				shouldRestore := !e.anyEditorFocused && e.requestFocusBlockID == ""
				commitAndClose(e.mathEditLatex, shouldRestore)
			}).
			Render(c, func(c *ui.Context) {
				rowAlign := ui.Center
				if lineCount > 1 {
					rowAlign = ui.Start
				}
				ui.Column(c).Padding(10, 12, 7, 12).Gap(5).Children(func() {
					ui.Row(c).FillWidth().Gap(10).AlignItems(rowAlign).Children(func() {
						ui.Box(c).Grow(1).MinWidth(0).Children(func() {
							ta := ui.TextAreaBase(c.Key("bmath-input-"+blk.ID+":textarea"), &e.mathEditLatex).
								FillWidth().
								Height(taH).
								Font(theme.MonoFamily()).
								FontSize(13).
								FixedLineHeight(19).
								TextColor(design.ColorForeground()).
								Placeholder(`E = mc^2`).
								PlaceholderColor(design.ColorPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								Label("LaTeX equation").
								OnChange(func() {
									nextLatex := e.mathEditLatex
									if e.mutateBlockCoalesced(props, blk.ID, "math:"+blk.ID, false, false, func(w *BlockNode) bool {
										w.SetAttr("latex", nextLatex)
										return true
									}) {
										e.mathEditHadLiveMut = true
									}
								}).
								OnTextKey(func(k ui.TextKey) bool {
									if k.Key == ui.KeyEscape {
										k.SetText("")
										e.cancelBlockMathEdit(props)
										return true
									}
									if k.Key == ui.KeyEnter && k.Mods&ui.Shift == 0 {
										commitAndClose(k.Text(), true)
										return true
									}
									return false
								})
							design.ApplyScrollbar(ta, 0)
							if ta.Shortcut(0, ui.KeyEscape) {
								e.cancelBlockMathEdit(props)
							}
							if e.mathEditFocusInput {
								ta.Focus()
								e.mathEditFocusInput = false
							}
						})

						renderEquationDoneButton(c, "bmath-done", func() {
							commitAndClose(e.mathEditLatex, true)
						})
					})
					if mathErr := validateBlockMathLatex(e.mathEditLatex, e.activeRenderer(props)); mathErr != "" {
						ui.Text(c, mathErr).
							Font(theme.UIFamily()).
							FontSize(11).
							TextColor(design.ColorDestructive())
					}
					ui.Text(c, "⇧↵ newline · Esc cancel").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(10.5).
						TextColor(design.ColorMutedForeground())
				})
			})
		pop.Absolute().Left(left).Top(top)
		if pop.Shortcut(0, ui.KeyEscape) {
			e.cancelBlockMathEdit(props)
		}
		e.trackOverlay(pop)
	})
}

// --- Pure-Preview Rendered HTML Block (Zero Code / Edit Chrome) ---

func (e *BlockEditor) renderHTMLBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int) {
	rawHTML := blk.AttrString("html")
	isSelected := e.selectedBlockID == blk.ID
	if !isSelected && e.lightboxHTMLKey == "" && e.lightboxPDFSHA == "" {
		fallbackH := float32(max(80, cachedSummarizeHTMLBlock(rawHTML).EstimatedHeight)) + 2
		estH := e.embedOffscreenInnerHeight(blk, depth, props, fallbackH)
		if !e.isHeavyEmbedNearViewport(blk, props, estH) {
			e.curBlockGatedOffscreen = true
			e.setTopBlockKnownHeight(blk.ID, estH+visualBreathingPadV(blk.Type, depth, props.Compact))
			ui.Box(c.Key("html-blk-offscreen-" + blk.ID)).FillWidth().Height(estH)
			return
		}
	}

	availW := e.curPaperInnerW
	if availW < 200 {
		availW = 740
	}
	slotKey := e.instanceID + ":" + e.noteID + ":" + blk.ID

	// Keep outer frame border transparent — body's single combined DrawOver renders the crisp 1.5pt
	// selection ring (and/or comment amber overlay) with zero double stroke!
	// Do not force a rounded .Clip() onto transparent HTML WebViews so self-styled HTML cards with
	// smaller CSS border-radius never have corner arcs sliced off.
	frame := ui.Box(c.Key("html-blk-"+blk.ID)).
		FillWidth().
		Radius(design.SurfaceRadiusCard()).
		Border(1, ui.Color{}).
		Transition(design.WithMotion(c, design.TransitionColors()))
	hovered := frame.Hovered() || frame.FocusWithin()
	frame.Children(func() {
		renderedLive := false
		// While a full-size HTML or PDF lightbox is open, keep delegating inline htmlBlocks
		// to the host HTML pool in snapshot-only mode so they preserve their formatted Retina
		// snapshot and exact height in the background instead of degrading into unformatted
		// plain-text fallback, while yielding native OS WebViews beneath the modal scrim.
		if e.deps.RenderHTMLBlockState != nil || e.deps.RenderHTMLBlock != nil {
			stateJSON := blk.AttrString("state")
			yieldNative := e.lightboxHTMLKey != "" || e.lightboxPDFSHA != "" || e.programmaticScrollActive
			var htmlH float32
			renderFn := func() bool {
				if e.deps.RenderHTMLBlockState != nil {
					blockID := blk.ID
					noteID := e.noteID
					return e.deps.RenderHTMLBlockState(c, slotKey, rawHTML, stateJSON, availW, theme.Dark(), func(nextStateJSON string) {
						e.applyHTMLBlockStateUpdate(props, noteID, blockID, nextStateJSON)
					})
				}
				return e.deps.RenderHTMLBlock(c, slotKey, rawHTML, availW, theme.Dark())
			}
			renderedLive, htmlH = contracts.CaptureHTMLBlockHeight(c, slotKey, func() bool {
				if yieldNative {
					return contracts.WithHTMLBlockSnapshotOnly(c, slotKey, renderFn)
				}
				return renderFn()
			})
			if renderedLive && htmlH > 0 {
				e.setTopBlockKnownHeight(blk.ID, htmlH+2+visualBreathingPadV(blk.Type, depth, props.Compact))
			}
		}
		if !renderedLive {
			e.renderNativeHTMLPreviewFallback(c, blk, rawHTML, props)
		}

		// Unified floating corner pill (0pt layout jitter, invisible at rest, zero code/edit chrome).
		showExpand := e.lightboxHTMLKey == "" && (hovered || isSelected)
		renderBlockCornerPill(c, "html-blk-expand-wrap-"+blk.ID, showExpand, func(btnR float32) {
			design.GhostButton("html-blk-expand-" + blk.ID).
				Size(design.ButtonXs).
				Radius(btnR).
				Icon("maximize").
				Tooltip("Expand preview").
				KeepFocus().
				OnClick(func() {
					if !showExpand {
						return
					}
					sum := cachedSummarizeHTMLBlock(rawHTML)
					e.lightboxHTMLKey = slotKey + ":lightbox"
					e.lightboxHTMLBlockID = blk.ID
					e.lightboxHTMLTitle = sum.Title
					e.lightboxHTMLRaw = rawHTML
					e.lightboxHTMLProps = props
					e.invalidate()
				}).
				Render(c).
				Label("Expand preview")
		})
	})
}

func (e *BlockEditor) renderHTMLLightboxOverlay(c *ui.Context) {
	if e.lightboxHTMLKey == "" {
		return
	}
	winW, _ := c.Size()
	if winW <= 0 {
		winW = 1080
	}
	cardW := min(max(460, winW-96), 1120)
	title := strings.TrimSpace(e.lightboxHTMLTitle)
	if title == "" {
		title = "HTML preview"
	}
	e.renderBlockLightbox(c, blockLightboxOpts{
		prefix:      "html",
		title:       title,
		leadingIcon: "code",
		closeLabel:  "Close preview",
		width:       cardW,
		onClose: func() {
			e.lightboxHTMLKey = ""
			e.lightboxHTMLBlockID = ""
			e.lightboxHTMLTitle = ""
			e.lightboxHTMLRaw = ""
			e.lightboxHTMLProps = contracts.BlockEditorProps{}
			if e.selectedBlockID != "" {
				e.requestSelectFocusID = e.selectedBlockID
			}
			e.invalidate()
		},
		body: func(c *ui.Context, _, wh float32) {
			maxBodyH := max(260, wh-168)
			bodyW := max(300, cardW-32)
			ui.Box(c).FillWidth().Padding(12, 16, 16, 16).Children(func() {
				sc := ui.Scroll(c.Key("html-lightbox-scroll")).FillWidth().MaxHeight(maxBodyH)
				design.ApplyScrollbar(sc, 0)
				sc.Children(func() {
					renderedLive := false
					stateJSON := ""
					if e.lightboxHTMLBlockID != "" && e.doc != nil {
						if loc, ok := e.doc.FindBlock(e.lightboxHTMLBlockID); ok && loc.Block != nil {
							stateJSON = loc.Block.AttrString("state")
						}
					}
					if e.deps.RenderHTMLBlockState != nil {
						blockID := e.lightboxHTMLBlockID
						noteID := e.noteID
						lbProps := e.lightboxHTMLProps
						renderedLive = e.deps.RenderHTMLBlockState(c, e.lightboxHTMLKey, e.lightboxHTMLRaw, stateJSON, bodyW, theme.Dark(), func(nextStateJSON string) {
							e.applyHTMLBlockStateUpdate(lbProps, noteID, blockID, nextStateJSON)
						})
					} else if e.deps.RenderHTMLBlock != nil {
						renderedLive = e.deps.RenderHTMLBlock(c, e.lightboxHTMLKey, e.lightboxHTMLRaw, bodyW, theme.Dark())
					}
					if !renderedLive {
						fakeBlk := &BlockNode{ID: "lightbox", Type: "htmlBlock"}
						e.renderNativeHTMLPreviewFallback(c, fakeBlk, e.lightboxHTMLRaw, contracts.BlockEditorProps{ReadOnly: true})
					}
				})
			})
		},
	})
}

func (e *BlockEditor) applyHTMLBlockStateUpdate(props contracts.BlockEditorProps, noteID, blockID, nextStateJSON string) {
	if blockID == "" {
		return
	}
	normNext := strings.TrimSpace(nextStateJSON)
	if normNext == "{}" {
		normNext = ""
	}
	e.gate.withUI(func() {
		activeProps := props
		if e.hasLastProps && e.lastProps.NoteID == noteID {
			activeProps = e.lastProps
		}
		if activeProps.ReadOnly || e.noteID != noteID {
			return
		}
		e.mutateBlockCoalesced(activeProps, blockID, "html-state:"+blockID, false, false, func(w *BlockNode) bool {
			cur := strings.TrimSpace(w.AttrString("state"))
			if cur == "{}" {
				cur = ""
			}
			if cur == normNext {
				return false
			}
			if normNext == "" {
				if w.Attrs != nil {
					delete(w.Attrs, "state")
				}
			} else {
				w.SetAttr("state", normNext)
			}
			return true
		})
	})
}

const maxHTMLSummaryCacheEntries = 256

var htmlSummaryCache = newBoundedFIFOCache[htmlCacheKey, tiptap.HTMLPreviewSummary](maxHTMLSummaryCacheEntries)

func cachedSummarizeHTMLBlock(rawHTML string) tiptap.HTMLPreviewSummary {
	key := makeHTMLCacheKey(rawHTML)
	if sum, ok := htmlSummaryCache.Get(key); ok {
		return sum
	}
	sum := tiptap.SummarizeHTMLBlock(rawHTML)
	htmlSummaryCache.Set(key, sum)
	return sum
}

// renderNativeHTMLPreviewFallback renders a clean, zero-tag, theme-adaptive native GPU visual preview
// for headless tests, pre-first-paint frames, or overflow blocks without a live WebView slot.
func (e *BlockEditor) renderNativeHTMLPreviewFallback(c *ui.Context, blk *BlockNode, rawHTML string, props contracts.BlockEditorProps) {
	sum := cachedSummarizeHTMLBlock(rawHTML)
	card := ui.Column(c.Key("html-fallback-"+blk.ID)).
		FillWidth().
		Background(design.ColorSurfaceCard()).
		Border(1, design.ColorSurfaceRim()).
		Radius(design.SurfaceRadiusCard()).
		Padding(14, 16).
		Gap(8).
		OnClick(func() {
			if !props.ReadOnly {
				e.selectBlock(blk.ID)
			}
		})

	card.Children(func() {
		if sum.Title != "" {
			ui.Text(c, sum.Title).
				Font(theme.UIFamily()).
				FontSize(14.5).
				FontWeight(600).
				TextColor(design.ColorForeground())
		}

		if sum.HasTable && len(sum.TableRows) > 0 {
			tbl := ui.Column(c).
				FillWidth().
				Radius(design.SurfaceRadiusControl()).
				Border(1, design.ColorBorder()).
				Clip()
			tbl.Children(func() {
				for rIdx, row := range sum.TableRows {
					if rIdx > 0 {
						ui.Box(c).FillWidth().Height(1).Background(design.ColorBorder())
					}
					rowEl := ui.Row(c).FillWidth().Padding(6, 10).Gap(10).AlignItems(ui.Center)
					if rIdx == 0 {
						rowEl.Background(design.ColorMuted())
					}
					rCells := row
					isHeader := rIdx == 0
					rowEl.Children(func() {
						for _, cell := range rCells {
							txt := ui.Text(c, cell).
								Grow(1).
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextSM)
							if isHeader {
								txt.FontWeight(600).TextColor(design.ColorForeground())
							} else {
								txt.TextColor(design.ColorMutedForeground())
							}
						}
					})
				}
			})
		}

		if len(sum.Lines) > 0 && (!sum.HasTable || len(sum.TableRows) == 0) {
			for idx, line := range sum.Lines {
				col := design.ColorForeground()
				if idx > 0 || sum.Title != "" {
					col = design.ColorMutedForeground()
				}
				ui.Text(c, line).
					Font(theme.UIFamily()).
					FontSize(design.TextSM).
					TextColor(col)
			}
		}

		if sum.Title == "" && len(sum.Lines) == 0 && len(sum.TableRows) == 0 {
			emptyRow := ui.Row(c).FillWidth().Height(56).Center().Gap(8).Radius(design.SurfaceRadiusControl())
			canEditHTML := !props.ReadOnly && blk.ID != "lightbox"
			if canEditHTML {
				emptyRow.Cursor(ui.CursorPointer)
				if emptyRow.Hovered() {
					emptyRow.Background(design.ColorWashHover())
				}
				emptyRow.OnClick(func() {
					var target *BlockNode
					e.mutateStructural(props, func() bool {
						codeBlk := NewCodeBlock("html", rawHTML)
						if !e.doc.ReplaceBlock(blk.ID, codeBlk) {
							return false
						}
						target = codeBlk
						return true
					})
					if target != nil {
						e.selectedBlockID = ""
						e.focusedBlockID = target.ID
						e.requestFocusBlockID = target.ID
						e.invalidate()
					}
				})
			}
			emptyRow.Children(func() {
				design.Icon(c, "code", 15, design.ColorMutedForeground())
				label := "Empty HTML block"
				if canEditHTML {
					label = "Empty HTML block · Click to edit HTML"
				}
				ui.Text(c, label).
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					TextColor(design.ColorMutedForeground())
			})
		}
	})
}

func findInlineMathASTIndex(blk *BlockNode, st *blockRichState, key string) int {
	if blk == nil || st == nil || key == "" {
		return -1
	}
	occurrence := -1
	seen := 0
	for _, para := range st.doc.Text().Paragraphs() {
		for _, r := range para.Runs {
			if r.Attributes.Attachment != nil {
				if k, ok := r.Attributes.Attachment.Data.(string); ok {
					if _, isMath := st.reg.inlineMaths[k]; isMath {
						if k == key {
							occurrence = seen
							break
						}
						seen++
					}
				}
			}
		}
		if occurrence >= 0 {
			break
		}
	}
	if occurrence < 0 {
		return -1
	}
	cur := 0
	for i, in := range blk.Inlines {
		if in.Type == "inlineMath" {
			if cur == occurrence {
				return i
			}
			cur++
		}
	}
	return -1
}

func findInlineMathRuneOffset(st *blockRichState, key string) int {
	if st == nil || st.doc == nil || key == "" {
		return -1
	}
	txt := st.doc.Text()
	for start, r := range txt.Runs(0, txt.Len()) {
		if r.Attributes.Attachment != nil {
			if k, ok := r.Attributes.Attachment.Data.(string); ok && k == key {
				return start
			}
		}
	}
	return -1
}

func (e *BlockEditor) openInlineMathPopover(blockID, key, latex string) {
	idx := -1
	anchor := e.caretAnchorRect(64, 120)
	if loc, ok := e.doc.FindBlock(blockID); ok {
		if st, has := e.richStates[blockID]; has {
			idx = findInlineMathASTIndex(loc.Block, st, key)
			if st.reg != nil {
				if r, okRect := st.reg.mathRects[key]; okRect && (r.W > 0 || r.H > 0) {
					anchor = r
				}
			}
		}
	}
	e.inlineMathEditBlockID = blockID
	e.inlineMathEditKey = key
	e.inlineMathEditIndex = idx
	e.inlineMathEditLatex = latex
	e.inlineMathOrigLatex = latex
	e.inlineMathHadLiveMut = false
	e.inlineMathEditFocus = true
	e.inlineMathAnchorRect = anchor
}

func (e *BlockEditor) convertSelectionToInlineMath(blk *BlockNode, st *blockRichState, props contracts.BlockEditorProps) {
	if props.ReadOnly || blk == nil || st == nil {
		return
	}
	a, z := st.doc.Selection()
	lo, hi := min(a, z), max(a, z)
	selectedText := ""
	if lo < hi {
		selInlines := RichTextToInlines(st.doc.Text().Slice(lo, hi), st.reg)
		selectedText = strings.ReplaceAll(InlinesPlainText(selInlines), "\n", " ")
	}
	initialAnchor := e.caretAnchorRect(64, 120)

	before := e.snapshotBeforeArbitraryMutation()
	imNode := InlineNode{
		Type:  "inlineMath",
		Attrs: map[string]any{"latex": selectedText},
	}
	key := st.reg.nextKey("im_")
	st.reg.setInlineMath(key, imNode.Clone())
	att := makeInlineMathAttachmentWithReg(st.reg, key, selectedText)

	textLen := st.doc.Text().Len()
	s := clampInt(lo, 0, textLen)
	en := clampInt(hi, s, textLen)
	st.doc.Edit(func(ed *richtext.Edit) {
		ed.ReplaceString(s, en, string(richtext.ObjectReplacement), richtext.Attributes{
			Tag:        inlineMathTag + key,
			Link:       inlineMathScheme + key,
			Attachment: att,
		})
		ed.Select(s+1, s+1)
	})
	blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
	st.syncedVer = st.doc.Version()

	e.history.PushOwned(before, blk.ID, a, z, "", e.now())
	e.openInlineMathPopover(blk.ID, key, selectedText)
	if e.inlineMathAnchorRect.W == 0 && e.inlineMathAnchorRect.H == 0 {
		e.inlineMathAnchorRect = initialAnchor
	}
	if e.find.open {
		e.recomputeFindMatches()
	}
	e.emitChange(props)
	e.invalidate()
}

var codeLanguageSearchAliases = map[string][]string{
	"plaintext":  {"txt", "text", "plain"},
	"mermaid":    {"mmd", "diagram"},
	"go":         {"golang"},
	"typescript": {"ts", "tsx", "mts", "cts"},
	"javascript": {"js", "jsx", "mjs", "cjs", "node"},
	"python":     {"py", "py3"},
	"rust":       {"rs"},
	"yaml":       {"yml"},
	"bash":       {"sh", "zsh", "shell"},
	"markdown":   {"md", "mkd"},
	"cpp":        {"c++", "cxx", "cc", "hpp"},
	"csharp":     {"cs", "c#"},
	"kotlin":     {"kt", "kts"},
	"ruby":       {"rb"},
	"dockerfile": {"docker"},
	"graphql":    {"gql"},
	"diff":       {"patch"},
}

func filterSupportedCodeLanguages(query string) []codeLanguageOption {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return slices.Clone(supportedCodeLanguages)
	}
	normQ := tiptap.NormalizeCodeLanguage(q)
	var exact, rest []codeLanguageOption
	for _, opt := range supportedCodeLanguages {
		valLow := strings.ToLower(opt.Value)
		lblLow := strings.ToLower(opt.Label)
		aliases := codeLanguageSearchAliases[opt.Value]
		isExact := valLow == q || lblLow == q || (normQ != "" && normQ != "plaintext" && valLow == normQ)
		if !isExact {
			for _, al := range aliases {
				if al == q {
					isExact = true
					break
				}
			}
		}
		if isExact {
			exact = append(exact, opt)
			continue
		}
		matched := strings.Contains(lblLow, q) || strings.Contains(valLow, q)
		if !matched {
			for _, al := range aliases {
				if strings.HasPrefix(al, q) || strings.Contains(al, q) {
					matched = true
					break
				}
			}
		}
		if matched {
			rest = append(rest, opt)
		}
	}
	return append(exact, rest...)
}

const maxBlockMathValidationCacheEntries = 256

type blockMathValidationKey struct {
	renderer *renderers.Renderer
	latex    string
}

var blockMathValidationCache = newBoundedFIFOCache[blockMathValidationKey, string](maxBlockMathValidationCacheEntries)

func validateBlockMathLatex(latex string, renderer contracts.MathMermaidRenderer) string {
	trimmed := strings.TrimSpace(latex)
	if trimmed == "" {
		return ""
	}
	v, hasValidator := renderer.(interface{ ValidateBlockMath(string) error })
	var cacheKey blockMathValidationKey
	cacheable := true
	if hasValidator {
		if defR, ok := renderer.(*renderers.Renderer); ok {
			cacheKey = blockMathValidationKey{renderer: defR, latex: trimmed}
		} else {
			cacheable = false
		}
	} else {
		cacheKey = blockMathValidationKey{latex: trimmed}
	}
	if cacheable {
		if cached, ok := blockMathValidationCache.Get(cacheKey); ok {
			return cached
		}
	}
	res := computeBlockMathLatexValidation(trimmed, v)
	if cacheable {
		blockMathValidationCache.Set(cacheKey, res)
	}
	return res
}

func computeBlockMathLatexValidation(trimmed string, v interface{ ValidateBlockMath(string) error }) string {
	if v != nil {
		if err := v.ValidateBlockMath(trimmed); err != nil {
			return "Syntax error: " + err.Error()
		}
	}
	braceDepth := 0
	unescapedDollars := 0
	var envStack []string
	n := len(trimmed)
	for i := 0; i < n; i++ {
		ch := trimmed[i]
		if ch == '\\' {
			if strings.HasPrefix(trimmed[i:], `\begin{`) {
				start := i + len(`\begin{`)
				end := strings.IndexByte(trimmed[start:], '}')
				if end < 0 {
					return "LaTeX syntax error: unterminated \\begin{...}"
				}
				env := strings.TrimSpace(trimmed[start : start+end])
				if env == "" {
					return "LaTeX syntax error: empty \\begin{} environment"
				}
				envStack = append(envStack, env)
				i = start + end
				continue
			}
			if strings.HasPrefix(trimmed[i:], `\end{`) {
				start := i + len(`\end{`)
				end := strings.IndexByte(trimmed[start:], '}')
				if end < 0 {
					return "LaTeX syntax error: unterminated \\end{...}"
				}
				env := strings.TrimSpace(trimmed[start : start+end])
				if len(envStack) == 0 {
					return "LaTeX syntax error: unexpected \\end{" + env + "}"
				}
				top := envStack[len(envStack)-1]
				envStack = envStack[:len(envStack)-1]
				if top != env {
					return fmt.Sprintf("LaTeX syntax error: expected \\end{%s}, got \\end{%s}", top, env)
				}
				i = start + end
				continue
			}
			// Skip escaped single character (e.g. \{, \}, \$, \\).
			i++
			continue
		}
		switch ch {
		case '{':
			braceDepth++
		case '}':
			braceDepth--
			if braceDepth < 0 {
				return "LaTeX syntax error: unmatched closing '}'"
			}
		case '$':
			unescapedDollars++
		}
	}
	if braceDepth > 0 {
		return "LaTeX syntax error: missing closing '}'"
	}
	if unescapedDollars > 0 {
		return "LaTeX syntax error: unexpected '$' delimiter inside equation"
	}
	if len(envStack) > 0 {
		return "LaTeX syntax error: missing \\end{" + envStack[len(envStack)-1] + "}"
	}
	return ""
}
