package editor

import (
	"bytes"
	"encoding/json"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/nativeui/contracts"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
)

var _ contracts.BlockEditorHandle = (*BlockEditor)(nil)

// BlockEditor is Mote's pure-native GPU rich-text block editor implementing contracts.BlockEditorHandle.
// It operates with zero WebView and zero JS, maintaining 100% lossless Tiptap ProseMirror JSON compatibility.
type BlockEditor struct {
	deps contracts.BlockEditorDeps

	noteID          string
	doc             *DocumentAST
	history         HistoryStack
	lastExternalVer uint64
	lastRawJSON     json.RawMessage
	lastProps       contracts.BlockEditorProps
	hasLastProps    bool

	// Per-block native UI states
	richStates map[string]*blockRichState
	codeStates map[string]*codeBlockState
	scroll     ui.ScrollState

	// Focus & anchor tracking
	focusedBlockID      string
	requestFocusBlockID string
	focusedAnchorBounds ui.Rect
	focusedCaretRect    ui.Rect
	anyEditorFocused    bool
	wasFocused          bool

	// Block drag & menus
	draggingBlockID string
	blockMenuID     string
	calloutMenuID   string

	// Multi-column divider drag state
	colDrag columnDragState

	// Inline menus & formatting popovers
	slashMenu           slashMenuState
	linkMenu            noteLinkMenuState
	bubbleColorOpen     bool
	bubbleHighlightOpen bool
	linkInputOpen       bool
	linkInputBlockID    string
	linkInputText       string

	// Formula editing popovers
	mathEditBlockID       string
	mathEditLatex         string
	inlineMathEditBlockID string
	inlineMathEditKey     string
	inlineMathEditIndex   int
	inlineMathEditLatex   string

	// NoteLink 250ms hover preview card
	hoverNoteKey      string
	hoverNoteTargetID string
	hoverNoteSince    time.Time
	hoverNoteRect     ui.Rect

	// Find & Replace
	find        findReplaceState
	findVersion int

	// TOC & heading scroll / pulse
	activeHeadingBlockID string
	lastScrollHeading    string
	scrollTargetBlockID  string
	pulseBlockID         string
	pulseStart           time.Time
	tocHoverSticky       bool
	tocOpen              bool

	// Optional host callback invoked when Backspace is pressed at offset 0 of the first top-level paragraph.
	onBackspaceAtDocStart func()

	clock func() time.Time
}

// EditorTopHandleGutterWidth is the horizontal width (in DIPs) reserved to the left of top-level blocks
// for Quiet.md's floating [T ::] handle micro-capsule, exported so shell views align title and cards cleanly.
const EditorTopHandleGutterWidth float32 = 44

// EditorHorizontalPadding is the outer horizontal padding (in DIPs) of the non-compact editor canvas,
// keeping the left-edge ≡ outline trigger completely clear of the [T ::] block handle at every viewport width.
const EditorHorizontalPadding float32 = 48

// New creates a new native GPU BlockEditor wired to deps.
func New(deps contracts.BlockEditorDeps) *BlockEditor {
	return &BlockEditor{
		deps:       deps,
		doc:        NewEmptyDocumentAST(),
		richStates: make(map[string]*blockRichState),
		codeStates: make(map[string]*codeBlockState),
		clock:      time.Now,
	}
}

// Factory returns a contracts.BlockEditorFactory constructing *BlockEditor instances.
func Factory() contracts.BlockEditorFactory {
	return func(deps contracts.BlockEditorDeps) contracts.BlockEditorHandle {
		return New(deps)
	}
}

func (e *BlockEditor) now() time.Time {
	if e.clock != nil {
		return e.clock()
	}
	return time.Now()
}

func (e *BlockEditor) invalidate() {
	if e.deps.Invalidate != nil {
		e.deps.Invalidate()
	}
}

func (e *BlockEditor) activeRenderer(props contracts.BlockEditorProps) contracts.MathMermaidRenderer {
	if props.Renderer != nil {
		return props.Renderer
	}
	if e.deps.Renderer != nil {
		return e.deps.Renderer
	}
	return contracts.NoopMathMermaidRenderer{}
}

// --- contracts.BlockEditorHandle implementation ---

// SetOnBackspaceAtStart registers an optional callback invoked when Backspace is pressed
// at offset 0 of the first top-level paragraph (used to support UIPrefs.BackspaceToTitle).
func (e *BlockEditor) SetOnBackspaceAtStart(fn func()) {
	e.onBackspaceAtDocStart = fn
}

// SetDocument loads a new Tiptap ProseMirror JSON document for noteID, clearing undo history.
func (e *BlockEditor) SetDocument(noteID string, contentJSON json.RawMessage) {
	e.noteID = noteID
	e.doc = DecodeDocument(contentJSON)
	e.lastRawJSON = EncodeDocument(e.doc)
	e.history.Clear()
	e.resetAllRichStates()
	e.closeInlineMenus()
	e.blockMenuID = ""
	e.calloutMenuID = ""
	e.mathEditBlockID = ""
	e.inlineMathEditBlockID = ""
	e.linkInputOpen = false
	e.activeHeadingBlockID = ""
	e.scrollTargetBlockID = ""
	e.pulseBlockID = ""
	e.tocOpen = false
	e.focusedBlockID = ""
	e.focusedAnchorBounds = ui.Rect{}
	e.focusedCaretRect = ui.Rect{}
	if e.find.open {
		e.recomputeFindMatches()
	}
	e.invalidate()
}

// GetDocumentJSON returns the latest lossless Tiptap ProseMirror JSON bytes.
func (e *BlockEditor) GetDocumentJSON() json.RawMessage {
	if e.doc == nil {
		e.doc = NewEmptyDocumentAST()
	}
	return EncodeDocument(e.doc)
}

// Flush synchronizes any pending in-memory block buffers and breaks undo coalescing.
func (e *BlockEditor) Flush() {
	e.history.BreakCoalescing()
	for id, st := range e.codeStates {
		if loc, ok := e.doc.FindBlock(id); ok && loc.Block.Type == "codeBlock" {
			cur := st.edState.Buffer.String()
			if cur != st.lastCode {
				loc.Block.SetCodeText(cur)
				st.lastCode = cur
			}
		}
	}
	if e.hasLastProps && e.lastProps.OnChange != nil {
		next := EncodeDocument(e.doc)
		if !bytes.Equal(next, e.lastRawJSON) {
			e.lastRawJSON = next
			e.lastProps.OnChange(ComputeEditorChange(e.doc))
		}
	}
}

// Focus directs keyboard focus to the currently active block (or the first focusable block).
func (e *BlockEditor) Focus() {
	if e.focusedBlockID != "" {
		if _, ok := e.doc.FindBlock(e.focusedBlockID); ok {
			e.requestFocusBlockID = e.focusedBlockID
			e.invalidate()
			return
		}
	}
	if e.doc != nil {
		if id := firstFocusableBlockID(e.doc.Blocks); id != "" {
			e.requestFocusBlockID = id
		}
	}
	e.invalidate()
}

func firstFocusableBlockID(blocks []*BlockNode) string {
	for _, b := range blocks {
		if b == nil {
			continue
		}
		if isInlineBearingBlock(b.Type) {
			return b.ID
		}
		if id := firstFocusableBlockID(b.Children); id != "" {
			return id
		}
	}
	return ""
}

// focusTrailingEditableBlock focuses the last directly editable block (paragraph/heading)
// when clicking the blank paper surface below the content, or appends a new empty paragraph
// if the trailing block is non-editable (e.g. divider, image, math, whiteboard, columns, table).
func (e *BlockEditor) focusTrailingEditableBlock(props contracts.BlockEditorProps) {
	if props.ReadOnly {
		return
	}
	e.closeInlineMenus()
	e.blockMenuID = ""
	e.calloutMenuID = ""
	if e.doc == nil {
		e.doc = NewEmptyDocumentAST()
	}
	if len(e.doc.Blocks) == 0 {
		newP := NewParagraphBlock("")
		e.doc.Blocks = []*BlockNode{newP}
		e.focusedBlockID = newP.ID
		e.requestFocusBlockID = newP.ID
		e.emitChange(props)
		e.invalidate()
		return
	}
	last := e.doc.Blocks[len(e.doc.Blocks)-1]
	if last != nil && isInlineBearingBlock(last.Type) {
		if st, ok := e.richStates[last.ID]; ok {
			end := st.doc.Text().Len()
			st.doc.SetSelection(end, end)
		}
		e.focusedBlockID = last.ID
		e.requestFocusBlockID = last.ID
		e.invalidate()
		return
	}
	e.mutateStructural(props, func() bool {
		newP := NewParagraphBlock("")
		e.doc.Blocks = append(e.doc.Blocks, newP)
		e.focusedBlockID = newP.ID
		e.requestFocusBlockID = newP.ID
		return true
	})
}

// OpenFindReplace opens the Quiet in-page Find / Replace overlay bar.
func (e *BlockEditor) OpenFindReplace(withReplace bool) {
	e.find.open = true
	e.find.withReplace = withReplace
	e.find.focusSearch = true
	e.recomputeFindMatches()
	e.invalidate()
}

// CanUndo reports whether there is an undo step available.
func (e *BlockEditor) CanUndo() bool {
	return e.history.CanUndo()
}

// CanRedo reports whether there is a redo step available.
func (e *BlockEditor) CanRedo() bool {
	return e.history.CanRedo()
}

// Undo restores the previous immutable document snapshot.
func (e *BlockEditor) Undo() {
	entry, ok := e.history.Undo(e.doc, e.focusedBlockID, 0, 0)
	if !ok {
		return
	}
	e.doc = entry.Doc
	e.resetAllRichStates()
	e.closeInlineMenus()
	if entry.FocusBlockID != "" {
		e.focusedBlockID = entry.FocusBlockID
		e.requestFocusBlockID = entry.FocusBlockID
	}
	if e.find.open {
		e.recomputeFindMatches()
	}
	if e.hasLastProps {
		e.emitChange(e.lastProps)
	}
	e.invalidate()
}

// Redo re-applies the latest undone document snapshot.
func (e *BlockEditor) Redo() {
	entry, ok := e.history.Redo(e.doc, e.focusedBlockID, 0, 0)
	if !ok {
		return
	}
	e.doc = entry.Doc
	e.resetAllRichStates()
	e.closeInlineMenus()
	if entry.FocusBlockID != "" {
		e.focusedBlockID = entry.FocusBlockID
		e.requestFocusBlockID = entry.FocusBlockID
	}
	if e.find.open {
		e.recomputeFindMatches()
	}
	if e.hasLastProps {
		e.emitChange(e.lastProps)
	}
	e.invalidate()
}

// ScrollToHeading finds the first matching H1-H4 or Toggle heading by text, auto-expands any
// collapsed Toggle ancestor, schedules smooth scrolling into view, and triggers a highlight pulse.
func (e *BlockEditor) ScrollToHeading(heading string) {
	target := strings.TrimSpace(heading)
	if target == "" || e.doc == nil {
		return
	}
	refs := ExtractHeadingRefs(e.doc)
	for _, ref := range refs {
		if strings.EqualFold(strings.TrimSpace(ref.Item.Text), target) {
			e.scrollToHeadingRef(ref, e.lastProps)
			return
		}
	}
	// Fallback substring match.
	low := strings.ToLower(target)
	for _, ref := range refs {
		if strings.Contains(strings.ToLower(ref.Item.Text), low) {
			e.scrollToHeadingRef(ref, e.lastProps)
			return
		}
	}
}

// --- Frame Rendering ---

// Render paints the complete Quiet.md pure-native GPU block editor for the current frame.
func (e *BlockEditor) Render(c *ui.Context, props contracts.BlockEditorProps) {
	e.lastProps = props
	e.hasLastProps = true
	p := theme.PaletteOf(c)

	// 1. Synchronize document when NoteID changes or ExternalVersion advances.
	if props.NoteID != e.noteID {
		initial := props.InitialJSON
		if len(initial) == 0 {
			initial = props.ExternalJSON
		}
		e.SetDocument(props.NoteID, initial)
		e.lastExternalVer = props.ExternalVersion
	} else if props.ExternalVersion > 0 && props.ExternalVersion != e.lastExternalVer && len(props.ExternalJSON) > 0 {
		e.lastExternalVer = props.ExternalVersion
		e.doc = DecodeDocument(props.ExternalJSON)
		e.lastRawJSON = EncodeDocument(e.doc)
		e.resetAllRichStates()
		if e.find.open {
			e.recomputeFindMatches()
		}
	} else if e.doc == nil {
		e.SetDocument(props.NoteID, props.InitialJSON)
	}

	// 2. Reactive ScrollToHeading prop
	if props.ScrollToHeading != "" && props.ScrollToHeading != e.lastScrollHeading {
		e.lastScrollHeading = props.ScrollToHeading
		e.ScrollToHeading(props.ScrollToHeading)
	}

	e.anyEditorFocused = false

	// 3. Root container with Finder file drop + keyboard shortcuts
	root := ui.Box(c).Grow(1).Shrink(1).MinHeight(0).Background(p.BgPaper)

	// Window/subtree shortcuts
	if root.Shortcut(ui.Cmd, ui.KeyF) {
		e.OpenFindReplace(false)
	}
	if root.Shortcut(ui.Cmd|ui.Alt, ui.KeyF) {
		e.OpenFindReplace(true)
	}
	if !props.ReadOnly {
		if root.Shortcut(ui.Cmd, ui.KeyZ) {
			e.Undo()
		}
		if root.Shortcut(ui.Cmd|ui.Shift, ui.KeyZ) {
			e.Redo()
		}
	}
	if root.Shortcut(ui.Cmd, ui.KeyEnter) && props.OnSubmitShortcut != nil {
		props.OnSubmitShortcut()
	}
	if root.Shortcut(0, ui.KeyEscape) {
		if !e.dismissOverlays() && props.OnEscape != nil {
			props.OnEscape()
		}
	}

	// Finder drag-and-drop image/attachment upload
	if !props.ReadOnly {
		if root.FileDragOver() {
			root.Border(1.5, p.Primary).BorderStyle(ui.BorderDashed)
		}
		if files := root.DroppedFiles(); len(files) > 0 {
			e.handleDroppedFiles(files, props)
		}
	}

	paperW := float32(theme.NormalizePaperWidth(props.PaperWidth))
	if props.PaperWidth <= 0 {
		paperW = float32(theme.WidthStandard)
	}
	padX := EditorHorizontalPadding
	padTop := float32(10)
	padBottom := float32(24)
	useBalancedGutter := !props.Compact && !props.ReadOnly
	paperOuterW := paperW
	if useBalancedGutter {
		paperOuterW = paperW + 2*EditorTopHandleGutterWidth
	}
	if props.Compact {
		padX = 10
		padTop = 8
		padBottom = 8
	}

	root.Children(func() {
		// Main scrollable paper viewport
		sc := ui.Scroll(c).Grow(1).Shrink(1).TrackScroll(&e.scroll)
		minOuterH := float32(120)
		tailMinH := float32(24)
		if !props.Compact {
			tailMinH = 120
			if sb := sc.Bounds(); sb.H > minOuterH {
				minOuterH = sb.H - 2
			} else if _, winH := c.Size(); winH > 180 {
				minOuterH = max(minOuterH, winH-180)
			} else {
				minOuterH = 360
			}
		}
		sc.Children(func() {
			outer := ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(padTop, padX, padBottom, padX).MinHeight(minOuterH)
			outer.Children(func() {
				bindBlankClick := func(el ui.Element) {
					el.Cursor(ui.CursorText).HandleInput(func(ev ui.InputEvent) bool {
						if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
							e.focusTrailingEditableBlock(props)
							return true
						}
						return false
					})
				}

				sideW := float32(0)
				if !props.Compact {
					if availW := sc.Bounds().W - 2*padX; availW > paperOuterW+8 {
						sideW = (availW - paperOuterW) / 2
					}
				}

				contentRow := ui.Row(c).Key("editor-content-row").FillWidth().Justify(ui.Center).AlignItems(ui.Stretch)
				contentRow.Children(func() {
					if !props.ReadOnly && sideW > 4 {
						bindBlankClick(ui.Box(c).Key("editor-blank-left").Width(sideW).Shrink(0))
					}
					paper := ui.Column(c).Key("editor-paper").Grow(1).Shrink(1).MinWidth(0)
					if !props.Compact {
						paper.MaxWidth(paperOuterW)
						if useBalancedGutter {
							paper.PaddingEnd(EditorTopHandleGutterWidth)
						}
					}
					paper.Children(func() {
						e.renderBlockList(c, &e.doc.Blocks, props, p, 0)
					})
					if !props.ReadOnly && sideW > 4 {
						bindBlankClick(ui.Box(c).Key("editor-blank-right").Width(sideW).Shrink(0))
					}
				})

				if !props.ReadOnly {
					bindBlankClick(ui.Box(c).Key("editor-blank-tail").FillWidth().Grow(1).MinHeight(tailMinH))
				}
			})
		})

		// Left-edge minimal ≡ FloatingToc trigger & quiet outline popover (hidden in Compact mode or zero headings)
		e.renderFloatingToc(c, props, p)
	})

	// 4. Floating overlays (SlashMenu, NoteLinkMenu, BubbleMenu, InlineMath Popover, NoteLink Hover Preview, FindReplaceBar)
	e.renderSlashMenuOverlay(c, props, p)
	e.renderNoteLinkMenuOverlay(c, props, p)
	e.renderBubbleMenuOverlay(c, props, p)
	e.renderInlineMathPopoverOverlay(c, props, p)
	e.renderNoteLinkHoverOverlay(c, p)
	e.renderFindReplaceOverlay(c, props, p)

	// 5. Focus-change edge notification
	focusedNow := e.anyEditorFocused || root.FocusWithin()
	if focusedNow != e.wasFocused {
		e.wasFocused = focusedNow
		if props.OnFocusChange != nil {
			props.OnFocusChange(focusedNow)
		}
	}
}

// --- Internal Mutation & File Upload Helpers ---

func (e *BlockEditor) mutateStructural(props contracts.BlockEditorProps, fn func() bool) bool {
	if props.ReadOnly {
		return false
	}
	before := e.doc.Clone()
	if !fn() {
		return false
	}
	e.history.Push(before, e.focusedBlockID, 0, 0, "", e.now())
	if e.find.open {
		e.recomputeFindMatches()
	}
	e.emitChange(props)
	e.invalidate()
	return true
}

func (e *BlockEditor) mutateCoalesced(props contracts.BlockEditorProps, key string, fn func() bool) bool {
	if props.ReadOnly {
		return false
	}
	before := e.doc.Clone()
	if !fn() {
		return false
	}
	e.history.Push(before, e.focusedBlockID, 0, 0, key, e.now())
	if e.find.open {
		e.recomputeFindMatches()
	}
	e.emitChange(props)
	e.invalidate()
	return true
}

func (e *BlockEditor) emitChange(props contracts.BlockEditorProps) {
	change := ComputeEditorChange(e.doc)
	e.lastRawJSON = change.ContentJSON
	if props.OnChange != nil {
		props.OnChange(change)
	}
}

func (e *BlockEditor) dismissOverlays() bool {
	dismissed := false
	if e.slashMenu.open {
		e.slashMenu.open = false
		dismissed = true
	}
	if e.linkMenu.open {
		e.linkMenu.open = false
		dismissed = true
	}
	if e.blockMenuID != "" {
		e.blockMenuID = ""
		dismissed = true
	}
	if e.calloutMenuID != "" {
		e.calloutMenuID = ""
		dismissed = true
	}
	if e.mathEditBlockID != "" {
		e.mathEditBlockID = ""
		dismissed = true
	}
	if e.inlineMathEditBlockID != "" {
		e.inlineMathEditBlockID = ""
		dismissed = true
	}
	if e.linkInputOpen {
		e.linkInputOpen = false
		dismissed = true
	}
	if e.bubbleColorOpen || e.bubbleHighlightOpen {
		e.bubbleColorOpen = false
		e.bubbleHighlightOpen = false
		dismissed = true
	}
	if e.find.open {
		e.closeFindReplace()
		dismissed = true
	}
	if e.tocOpen {
		e.tocOpen = false
		dismissed = true
	}
	return dismissed
}

func (e *BlockEditor) handleDroppedFiles(paths []string, props contracts.BlockEditorProps) {
	if e.deps.OnUploadBlob == nil || len(paths) == 0 {
		return
	}
	var added []*BlockNode
	for _, fp := range paths {
		data, err := os.ReadFile(fp)
		if err != nil || len(data) == 0 {
			continue
		}
		name := filepath.Base(fp)
		mimeType := mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		uploaded, err := e.deps.OnUploadBlob(name, mimeType, data)
		if err != nil || uploaded == nil {
			continue
		}
		if strings.HasPrefix(strings.ToLower(uploaded.MimeType), "image/") || strings.HasPrefix(strings.ToLower(mimeType), "image/") {
			added = append(added, NewImageBlock(uploaded.SHA256, uploaded.Width, uploaded.Height, ""))
		} else {
			added = append(added, NewAttachmentBlock(uploaded.SHA256, name, uploaded.SizeBytes, uploaded.MimeType))
		}
	}
	if len(added) == 0 {
		return
	}
	e.mutateStructural(props, func() bool {
		anchor := e.focusedBlockID
		if anchor == "" && len(e.doc.Blocks) > 0 {
			anchor = e.doc.Blocks[len(e.doc.Blocks)-1].ID
		}
		for _, blk := range added {
			e.doc.InsertBlockAfter(anchor, blk)
			anchor = blk.ID
		}
		return true
	})
}
