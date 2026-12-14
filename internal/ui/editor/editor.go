package editor

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"mime"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/renderers"
)

// AttachmentAction selects how a host should open or reveal a document attachment block.
type AttachmentAction string

const (
	AttachmentActionOpen   AttachmentAction = "open"
	AttachmentActionReveal AttachmentAction = "reveal"
)

type pendingImagePick struct {
	blockID  string
	uploaded *contracts.UploadedBlob
	err      error
}

type pendingAttachmentPick struct {
	blockID  string
	uploaded *contracts.UploadedBlob
	filename string
	err      error
}

type collectionPickerState struct {
	open             bool
	blockID          string
	replaceBlockID   string // non-empty when linking an existing unlinked moteCollection block in place
	startRune        int
	endRune          int
	fromHandle       bool
	anchorRect       ui.Rect
	query            string
	selectedIdx      int
	lastHoveredRow   int
	scrollToSelected bool
	focusSearch      bool
}

type embedPickerState struct {
	open             bool
	blockID          string
	replaceBlockID   string // non-empty when linking an existing unlinked moteEmbed block in place
	startRune        int
	endRune          int
	fromHandle       bool
	anchorRect       ui.Rect
	query            string
	selectedIdx      int
	lastHoveredRow   int
	scrollToSelected bool
	focusSearch      bool
}

var _ contracts.BlockEditorHandle = (*BlockEditor)(nil)

func curGoroutineID() int64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	const prefix = "goroutine "
	if n <= len(prefix) {
		return -1
	}
	var id int64
	for i := len(prefix); i < n; i++ {
		ch := buf[i]
		if ch < '0' || ch > '9' {
			break
		}
		id = id*10 + int64(ch-'0')
	}
	if id <= 0 {
		return -1
	}
	return id
}

// editorAccessGate serializes AST mutations, frame rendering, background JSON snapshots,
// and async WebView IPC state callbacks across goroutines while allowing re-entrant calls
// on the current owning goroutine (e.g. Render -> SetDocument or Render -> OnSubmitShortcut -> Flush).
type editorAccessGate struct {
	mu       sync.Mutex
	cond     *sync.Cond
	ownerGID int64
	depth    int
}

func (g *editorAccessGate) enter() {
	gid := curGoroutineID()
	g.mu.Lock()
	if g.depth > 0 && gid > 0 && g.ownerGID == gid {
		g.depth++
		g.mu.Unlock()
		return
	}
	for g.depth > 0 {
		if g.cond == nil {
			g.cond = sync.NewCond(&g.mu)
		}
		g.cond.Wait()
	}
	g.ownerGID = gid
	g.depth = 1
	g.mu.Unlock()
}

func (g *editorAccessGate) leave() {
	g.mu.Lock()
	g.depth--
	if g.depth <= 0 {
		g.depth = 0
		g.ownerGID = 0
		if g.cond != nil {
			g.cond.Broadcast()
		}
	}
	g.mu.Unlock()
}

func (g *editorAccessGate) withUI(fn func()) {
	g.enter()
	defer g.leave()
	fn()
}

// toolbarDropdownKind tracks which sub-popover of the floating selection toolbar is open.
type toolbarDropdownKind uint8

const (
	tbDropNone toolbarDropdownKind = iota
	tbDropTurn
	tbDropColor
	tbDropLink
)

// BlockEditor is Mote's pure-MyGo Mote native GPU rich-text block editor implementing
// contracts.BlockEditorHandle with zero lobe-mygo imports, zero internal/nativeui imports,
// and zero cross-frame ui.Element references.
type BlockEditor struct {
	gate            editorAccessGate
	deps            contracts.BlockEditorDeps
	defaultRenderer *renderers.Renderer

	noteID            string
	doc               *DocumentAST
	history           HistoryStack
	lastExternalVer   uint64
	lastRawJSON       json.RawMessage
	lastEncodedJSON   json.RawMessage
	lastEncodedDocVer uint64
	lastEncodedLen    int
	dirtySinceEncode  bool
	lastProps         contracts.BlockEditorProps
	hasLastProps      bool

	// Per-block native UI states
	richStates   map[string]*blockRichState
	codeStates   map[string]*codeBlockState
	dirtyRichIDs map[string]struct{}
	dirtyCodeIDs map[string]struct{}
	scroll       ui.ScrollState

	// Pure-value focus & anchor geometry (NEVER store ui.Element across frames!)
	focusedBlockID               string
	selectedBlockID              string
	selectedBlockIDs             map[string]bool
	multiSelAnchorID             string
	multiSelHeadID               string
	suppressSelectBlockID        string
	suppressSelectBlockFrames    int
	requestFocusBlockID          string
	requestSelectFocusID         string
	requestMultiSelFocus         bool
	mouseSel                     mouseSelState
	selectableRects              map[string]ui.Rect
	selectableRectsVer           uint64
	outerContentOrigin           ui.Rect
	lastSelectedFocusedID        string
	dismissedSelectedBlockID     string
	selectedBodyFocusedThisFrame bool
	selectedBlockAnchorRect      ui.Rect
	focusedAnchorBounds          ui.Rect
	focusedCaretRect             ui.Rect
	focusedTableID               string
	focusedTableRow              int
	focusedTableCol              int
	anyEditorFocused             bool
	wasFocused                   bool

	// Block drag & floating popovers (anchored exclusively via pure ui.Rect)
	draggingBlockID        string
	pressedHandleBlockID   string
	dragActiveThisFrame    bool
	handlePressedThisFrame bool
	lastDropTargetID       string
	lastDropSide           blockDropSide
	renderingColList       *BlockNode
	renderingColIdx        int
	renderingParent        *BlockNode
	renderingListDepth     int
	renderingTableID       string
	renderingTableRow      int
	renderingTableCol      int
	typingHideHandles      bool
	hidePtrRecorded        bool
	hidePtrWasOver         bool
	hidePtrX               float32
	hidePtrY               float32
	innerHoveredThisFrame  bool
	blockMenuID            string
	blockMenuSubTurn       bool
	blockMenuIdx           int
	blockMenuSubIdx        int
	blockMenuAnchorRect    ui.Rect
	calloutMenuID          string
	calloutMenuIdx         int
	calloutMenuAnchorRect  ui.Rect
	codeLangMenuID         string
	codeLangQuery          string
	codeLangFocusSearch    bool
	codeLangSelectedIdx    int
	codeLangLastHovered    int
	codeLangScrollToSel    bool
	codeLangAnchorRect     ui.Rect
	lastCodeLanguage       string
	tableMenuID            string
	tableMenuKind          tableMenuKind
	tableMenuRow           int
	tableMenuCol           int
	tableMenuIdx           int
	tableMenuAnchorRect    ui.Rect
	pendingTableScrollID   string
	pendingTableScrollCol  int

	// Per-table hover, horizontal scroll, and interactive column width resize state
	tableHoverID  string
	tableHoverRow int
	tableHoverCol int
	tableResize   tableColResizeState
	tableDrag     tableAxisDragState
	tableScrolls  map[string]*ui.ScrollState

	// Multi-column divider drag state
	colDrag columnDragState

	// Inline menus & selection toolbar popovers
	slashMenu                   slashMenuState
	linkMenu                    noteLinkMenuState
	collectionPicker            collectionPickerState
	embedPicker                 embedPickerState
	toolbarDropdown             toolbarDropdownKind
	tbTurnIdx                   int
	tbColorIdx                  int
	menuNavScrollPending        bool
	linkInputBlock              string
	linkInputText               string
	linkInputFocus              bool
	linkSelectedIdx             int
	linkNoteNavigated           bool
	linkScrollToSelected        bool
	commentPop                  commentPopoverState
	commentSpanRects            map[string]ui.Rect
	commentBlockRects           map[string]ui.Rect
	marginReplyDrafts           map[string]*string
	marginCardHeights           map[string]float32
	hoveredCommentThreadID      string
	hoverCommentSpanThisFrame   string
	hoverCommentBlockThisFrame  string
	hoverCommentAnchorThisFrame ui.Rect
	hoverCommentCardThisFrame   string
	hoverPreviewThreadID        string
	hoverPreviewBlockID         string
	hoverPreviewAnchor          ui.Rect
	hoverPreviewUntil           time.Time
	useMarginRailThisFrame      bool
	localComments               []model.CommentThread

	// Formula editing popovers
	mathEditBlockID       string
	mathEditLatex         string
	mathEditOrigLatex     string
	mathEditHadLiveMut    bool
	mathEditFocusInput    bool
	mathEditAnchorRect    ui.Rect
	mathEditLayout        *ui.TextLayout
	mathEditLayoutText    string
	mathEditLayoutFont    string
	mathEditLayoutSize    float32
	inlineMathEditBlockID string
	inlineMathEditKey     string
	inlineMathEditIndex   int
	inlineMathEditLatex   string
	inlineMathOrigLatex   string
	inlineMathHadLiveMut  bool
	inlineMathEditFocus   bool
	inlineMathAnchorRect  ui.Rect

	// Image loading / caption focus & Lightbox state
	imageLoadStarted            map[string]time.Time
	focusedCaptionBlockID       string
	captionOrigBlockID          string
	captionOrigText             string
	lightboxImageSHA            string
	lightboxImageCaption        string
	lightboxImageFailedNotified string
	lightboxHTMLKey             string
	lightboxHTMLBlockID         string
	lightboxHTMLTitle           string
	lightboxHTMLRaw             string
	lightboxHTMLProps           contracts.BlockEditorProps
	lightboxPDFSHA              string
	lightboxPDFFilename         string
	lightboxPDFMimeType         string
	lightboxPDFPages            int
	previewWhiteboardID         string
	previewWhiteboardTitle      string

	// Overlay interaction tracking (for Side-Peek coordination) and root viewport rect
	rootBounds                 ui.Rect
	overlayInteractedThisFrame bool
	overlayInteractedPending   bool

	// NoteLink >=260ms hover preview card & modifier click tracking
	hoverNoteKey              string
	hoverNoteTargetID         string
	hoverNoteLabel            string
	hoverNoteIsWhiteboard     bool
	hoverNoteSince            time.Time
	hoverNoteRect             ui.Rect
	hoverNoteMatchedThisFrame bool
	lastHoverScrollY          float32
	lastLinkClickMods         ui.Modifiers

	// Find & Replace
	find                 findReplaceState
	findVersion          int
	findRecomputePending bool
	findLastRecomputeAt  time.Time

	// TOC & heading scroll / pulse
	activeHeadingBlockID          string
	lastScrollHeading             string
	scrollTargetBlockID           string
	scrollNearestBlockID          string
	scrollTargetPrepositioned     bool
	scrollTargetIsArrival         bool
	scrollTargetMountWait         int
	scrollTargetSettleID          string
	scrollTargetSettleLeft        int
	scrollLastGlideTargetY        float32
	scrollHadGlideTarget          bool
	pulseBlockID                  string
	pulseStart                    time.Time
	tocHoverSticky                bool
	tocSuppressHover              bool
	tocOpen                       bool
	tocSelectedIdx                int
	tocWasExpanded                bool
	tocScrollToActive             bool
	glassOverlayActive            bool
	glassOverlayRenderedThisFrame bool
	headingContentY               map[string]float32
	headingContentYVer            uint64
	lastActiveHeadingDocVer       uint64
	lastActiveHeadingScrollQ      int
	lastActiveHeadingFocusID      string
	framePaperLeftX               float32

	// Cached depth-0 selectable units (keyed by doc pointer, version, and endpoints)
	cachedUnitsDoc     *DocumentAST
	cachedUnitsVer     uint64
	cachedUnitsDocLen  int
	cachedUnitsFirstID string
	cachedUnitsLastID  string
	cachedUnits        []selectableUnit
	cachedUnitIdxByID  map[string]int

	// Optional host callbacks wired via setters
	onBackspaceAtDocStart func()
	onPickImageFile       func(onPicked func(uploaded *contracts.UploadedBlob, err error))
	onPickAttachmentFile  func(onPicked func(uploaded *contracts.UploadedBlob, filename string, err error))
	onOpenAttachment      func(sha256, filename, mimeType string, action AttachmentAction) error
	onToast               func(kind, title, detail string)
	onCheckBlobFailed     func(sha256 string) bool

	pendingImageMu         sync.Mutex
	pendingImagePicks      []pendingImagePick
	pendingAttachmentPicks []pendingAttachmentPick

	attachmentMetaMu   sync.Mutex
	attachmentCache    *boundedFIFOCache[attachmentMetaCacheKey, AttachmentMeta]
	attachmentInflight map[string]bool

	// First-frame richtext measurement estimation & post-paint settle trigger
	curPaperInnerW              float32
	frameViewportH              float32
	frameScrollTopY             float32
	frameHeaderH                float32
	frameEstY                   float32
	curBlockBodyBounds          ui.Rect
	curBlockGatedOffscreen      bool
	needsMeasureSettle          bool
	topLevelVirtActiveThisFrame bool

	// Frame counter (for richStates/codeStates LRU eviction) and non-top scroll delta anchor state
	frameSeq                 uint64
	prevFrameScrollY         float32
	hasPrevFrameScrollY      bool
	programmaticScrollActive bool
	programmaticScrollGrace  bool
	scrollJumpFrame          bool
	scrollJumpGrace          bool
	frameScrollAnchorDelta   float32
	lastPaperInnerW          float32
	topWidthChangedThisFrame bool
	topWidthChangeGrace      bool
	curTopBlockIdx           int
	curTopBlockID            string
	curTopBlockTopY          float32
	curTopBlockEstH          float32
	curTopBlockKnownH        float32
	hasCurTopBlock           bool
	focusedTopBlockID        string

	// Per-frame cached comment index, theme structs, heading TOC, and measured heights
	docVersion                 uint64
	structureVersion           uint64
	headingVersion             uint64
	commentAnchorVersion       uint64
	cachedHeadingRefsVer       uint64
	cachedHeadingRefs          []HeadingRef
	docBlockOrderDoc           *DocumentAST
	docBlockOrderVer           uint64
	docBlockOrderLen           int
	docBlockOrder              map[string]int
	totalBlockCountDoc         *DocumentAST
	totalBlockCountVer         uint64
	totalBlockCountLen         int
	totalBlockCount            int
	frameCommentIndexReady     bool
	commentIndexDoc            *DocumentAST
	commentIndexDocVer         uint64
	commentIndexAnchorVer      uint64
	commentIndexDocLen         int
	commentIndexDark           bool
	commentIndexActiveID       string
	commentIndexThreadsSig     uint64
	commentIndexThreadsVer     uint64
	commentIndexUsedThreadsVer bool
	commentIndexThreadsLen     int
	commentIndexHasOpenMap     bool
	commentIndexOpenCount      int
	commentIndexOpenSum        uint64
	commentIndexOpenXor        uint64
	frameVisibleThreads        []model.CommentThread
	frameActiveCommentID       string
	frameCommentStyleVer       int
	frameOpenCommentSet        map[string]bool
	frameOpenCommentOwned      map[string]bool
	cachedFilteredOpenComments map[string]bool
	frameCommentMarkBlocks     map[string]string
	frameDocBlockIDs           map[string]bool
	frameBlockCommentMap       map[string][]model.CommentThread
	frameRTThemeNormal         *richtext.Theme
	frameRTThemeTodoDone       *richtext.Theme
	frameRTThemeText           ui.Color
	frameRTThemeTodoCol        ui.Color
	frameRTThemeDark           bool
	topBlockHeights            map[string]float32
	topBlockKnownHeights       map[string]float32
	toggleChildHeights         map[string]float32
	embedInnerHeights          map[string]float32
	heavyEmbedMounted          map[string]bool
	frameHeavyEmbedSeen        map[string]struct{}
	listItemHeights            map[string]float32
	tableRowHeights            map[string]float32
	restoredRichHeights        map[string]cachedRichHeight
	noteHeightCache            map[noteHeightCacheKey]*cachedNoteHeights
	noteHeightCacheSeq         uint64
	lastDecodedDoc             *DocumentAST
	lastDecodedNoteID          string
	lastDecodedHash            uint64
	lastDecodedLen             int
	lastDecodedDocVer          uint64
	virtPinnedIDs              map[string]bool
	virtExtraIndices           []int
	topBIT                     heightFenwick
	topBITValid                bool
	topBITDoc                  *DocumentAST
	topBITStructVer            uint64
	topBITLen                  int
	topBITGap                  float32
	topBITWidth                float32
	topBITMeasuredLen          int
	topBITFirstID              string
	topBITLastID               string
	listPinnedIDs              map[string]bool
	tablePinnedRows            map[int]bool
	listScratch                [][]*BlockNode
	selAnchorCache             selectionAnchorCache

	instanceID string
	clock      func() time.Time
}

var nextEditorInstanceID atomic.Uint64

// EditorTopHandleGutterWidth is the horizontal width (in DIPs) reserved to the left of top-level blocks
// for structured 44pt hover gutter controls (+ / ⋮⋮) plus 4pt gap, exported so shell views align title and cards cleanly.
const EditorTopHandleGutterWidth float32 = 48

// EditorHorizontalPadding is the outer horizontal padding (in DIPs) of the non-compact editor canvas,
// keeping the left-edge ≡ outline trigger completely clear of the block handle at every viewport width.
const EditorHorizontalPadding float32 = 48

// New creates a new pure-MyGo Mote BlockEditor wired to deps.
func New(deps contracts.BlockEditorDeps) *BlockEditor {
	return &BlockEditor{
		deps:                 deps,
		doc:                  NewEmptyDocumentAST(),
		structureVersion:     1,
		headingVersion:       1,
		commentAnchorVersion: 1,
		richStates:           make(map[string]*blockRichState),
		codeStates:           make(map[string]*codeBlockState),
		selectedBlockIDs:     make(map[string]bool),
		selectableRects:      make(map[string]ui.Rect),
		commentSpanRects:     make(map[string]ui.Rect),
		tableScrolls:         make(map[string]*ui.ScrollState),
		imageLoadStarted:     make(map[string]time.Time),
		attachmentCache:      newBoundedFIFOCache[attachmentMetaCacheKey, AttachmentMeta](256),
		attachmentInflight:   make(map[string]bool),
		instanceID:           fmt.Sprintf("ed%d", nextEditorInstanceID.Add(1)),
	}
}

// Factory returns a contracts.BlockEditorFactory constructing *BlockEditor instances.
func Factory() contracts.BlockEditorFactory {
	return func(deps contracts.BlockEditorDeps) contracts.BlockEditorHandle {
		return New(deps)
	}
}

// ScrollY returns the editor viewport's current vertical scroll offset in DIPs.
func (e *BlockEditor) ScrollY() float32 {
	if e == nil {
		return 0
	}
	e.gate.enter()
	defer e.gate.leave()
	return e.scroll.Y
}

func (e *BlockEditor) preferredCodeLanguage() string {
	raw := e.lastCodeLanguage
	if e.deps.GetLastCodeLanguage != nil {
		if hostLang := strings.TrimSpace(e.deps.GetLastCodeLanguage()); hostLang != "" {
			raw = hostLang
		}
	}
	norm := tiptap.NormalizeCodeLanguage(raw)
	if norm == "" || norm == "mermaid" {
		return "plaintext"
	}
	return norm
}

func (e *BlockEditor) rememberCodeLanguage(lang string) {
	norm := tiptap.NormalizeCodeLanguage(lang)
	if norm == "" || norm == "mermaid" {
		return
	}
	e.lastCodeLanguage = norm
	if e.deps.OnCodeLanguageUsed != nil {
		e.deps.OnCodeLanguageUsed(norm)
	}
}

func (e *BlockEditor) now() time.Time {
	if e.clock != nil {
		return e.clock()
	}
	if e.deps.Now != nil {
		return e.deps.Now()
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
	if e.defaultRenderer == nil {
		e.defaultRenderer = renderers.New()
	}
	return e.defaultRenderer
}

// --- contracts.BlockEditorHandle implementation ---

// SetOnBackspaceAtStart registers an optional callback invoked when Backspace is pressed
// at offset 0 of the first top-level paragraph (used for UIPrefs.BackspaceToTitle).
func (e *BlockEditor) SetOnBackspaceAtStart(fn func()) {
	e.onBackspaceAtDocStart = fn
}

// SetOnBackspaceToTitle is an alias for SetOnBackspaceAtStart.
func (e *BlockEditor) SetOnBackspaceToTitle(fn func()) {
	e.onBackspaceAtDocStart = fn
}

// SetOnPickImageFile registers an optional host callback that lets the user choose an image
// file (e.g. via native file dialog) and returns the uploaded blob via onPicked.
func (e *BlockEditor) SetOnPickImageFile(fn func(onPicked func(uploaded *contracts.UploadedBlob, err error))) {
	e.onPickImageFile = fn
}

// SetOnPickAttachmentFile registers an optional host callback that lets the user choose any file
// attachment (e.g. via native file dialog) and returns the uploaded blob and filename via onPicked.
func (e *BlockEditor) SetOnPickAttachmentFile(fn func(onPicked func(uploaded *contracts.UploadedBlob, filename string, err error))) {
	e.onPickAttachmentFile = fn
}

// SetOnOpenAttachment registers an optional host callback invoked when clicking an attachment
// card or its Open/Reveal actions.
func (e *BlockEditor) SetOnOpenAttachment(fn func(sha256, filename, mimeType string, action AttachmentAction) error) {
	e.onOpenAttachment = fn
}

// SetOnToast registers an optional host toast notifier (kind: "info" | "success" | "error").
func (e *BlockEditor) SetOnToast(fn func(kind, title, detail string)) {
	e.onToast = fn
}

// SetOnCheckBlobFailed registers an optional non-blocking host check that reports true when
// a CAS image blob has already failed to load or is missing on disk.
func (e *BlockEditor) SetOnCheckBlobFailed(fn func(sha256 string) bool) {
	e.onCheckBlobFailed = fn
}

// HasOpenOverlay reports whether ANY floating overlay/menu/popover inside BlockEditor is open.
// Host containers (such as Record/Template Side-Peek drawers) check this alongside
// OverlayInteractedThisFrame so clicks on editor overlays never close the host drawer.
func (e *BlockEditor) HasOpenOverlay() bool {
	if e == nil {
		return false
	}
	return e.hasActiveOverlay()
}

// OverlayInteractedThisFrame reports whether a pointer press/click hit any BlockEditor floating
// overlay during the current frame (even if clicking an item closed the overlay on that frame).
func (e *BlockEditor) OverlayInteractedThisFrame() bool {
	if e == nil {
		return false
	}
	return e.overlayInteractedThisFrame
}

// HasGlassOverlay reports whether BlockEditor currently shows any floating translucent
// overlay (expanded Outline/TOC, popover, menu, find bar, selection toolbar, or hover card)
// that can overlap a live native htmlBlock WebView and trigger transparent-black OpHole blur.
func (e *BlockEditor) HasGlassOverlay() bool {
	if e == nil {
		return false
	}
	return e.hasActiveOverlay() || e.glassOverlayActive
}

func (e *BlockEditor) trackOverlay(el ui.Element) {
	e.glassOverlayRenderedThisFrame = true
	if el.PressedInside() || el.Pressed() || el.Clicked() {
		e.overlayInteractedThisFrame = true
	}
	el.ObserveInput(func(ev ui.InputEvent) {
		if ev.Kind == ui.InputPointerDown || ev.Kind == ui.InputPointerUp {
			e.overlayInteractedPending = true
		}
	})
}

func (e *BlockEditor) notifyToast(kind, title, detail string) {
	if e.onToast != nil {
		e.onToast(kind, title, detail)
	}
}

func (e *BlockEditor) notifyToastUndo(props contracts.BlockEditorProps, msg, undoLabel string, undo func()) {
	if undoLabel == "" {
		undoLabel = "Undo"
	}
	if props.OnToastUndo != nil {
		props.OnToastUndo(msg, undoLabel, undo)
		return
	}
	e.notifyToast("info", msg, "")
}

func (e *BlockEditor) notifyDeleteUndo(props contracts.BlockEditorProps, msg, fallbackBlockLabel string, undo func()) {
	if props.OnToastUndo != nil {
		props.OnToastUndo(msg, "Undo", undo)
		return
	}
	if e.deps.OnBlockDeleted != nil && fallbackBlockLabel != "" {
		e.deps.OnBlockDeleted(fallbackBlockLabel, undo)
		return
	}
	e.notifyToast("info", msg, "")
}

// SetDocument loads a new Tiptap ProseMirror JSON document for noteID, clearing undo history.
func (e *BlockEditor) SetDocument(noteID string, contentJSON json.RawMessage) {
	e.gate.enter()
	defer e.gate.leave()
	contentHash, contentLen := hashNoteJSONBytes(contentJSON)
	if e.doc != nil &&
		e.lastDecodedDoc == e.doc &&
		noteID == e.noteID &&
		e.lastDecodedDocVer > 0 &&
		e.docVersion == e.lastDecodedDocVer &&
		contentHash == e.lastDecodedHash &&
		contentLen == e.lastDecodedLen &&
		!e.dirtySinceEncode &&
		!e.hasPendingBufferEdits() {
		return
	}
	e.saveCurrentNoteHeights()
	if e.noteID != noteID {
		e.scroll = ui.ScrollState{}
	}
	e.noteID = noteID
	e.doc = DecodeDocument(contentJSON)
	e.docVersion++
	e.structureVersion++
	e.headingVersion++
	e.commentAnchorVersion++
	e.lastDecodedDoc = e.doc
	e.lastDecodedNoteID = noteID
	e.lastDecodedHash = contentHash
	e.lastDecodedLen = contentLen
	e.lastDecodedDocVer = e.docVersion
	if e.topBlockHeights != nil {
		clear(e.topBlockHeights)
	}
	if e.topBlockKnownHeights != nil {
		clear(e.topBlockKnownHeights)
	}
	if e.toggleChildHeights != nil {
		clear(e.toggleChildHeights)
	}
	e.topBITValid = false
	e.hasPrevFrameScrollY = false
	e.prevFrameScrollY = 0
	e.programmaticScrollActive = false
	e.programmaticScrollGrace = false
	e.scrollTargetPrepositioned = false
	e.scrollTargetIsArrival = false
	e.scrollTargetMountWait = 0
	e.scrollTargetSettleID = ""
	e.scrollTargetSettleLeft = 0
	e.scrollLastGlideTargetY = 0
	e.scrollHadGlideTarget = false
	e.scrollJumpFrame = false
	e.scrollJumpGrace = false
	e.frameScrollAnchorDelta = 0
	e.topWidthChangedThisFrame = false
	e.topWidthChangeGrace = false
	if e.embedInnerHeights != nil {
		clear(e.embedInnerHeights)
	}
	if e.heavyEmbedMounted != nil {
		clear(e.heavyEmbedMounted)
	}
	if e.frameHeavyEmbedSeen != nil {
		clear(e.frameHeavyEmbedSeen)
	}
	if e.listItemHeights != nil {
		clear(e.listItemHeights)
	}
	if e.tableRowHeights != nil {
		clear(e.tableRowHeights)
	}
	if e.restoredRichHeights != nil {
		clear(e.restoredRichHeights)
	}
	e.lastRawJSON = nil
	e.lastEncodedJSON = nil
	e.lastEncodedDocVer = 0
	e.lastEncodedLen = len(contentJSON)
	e.dirtySinceEncode = false
	e.docBlockOrderDoc = nil
	e.docBlockOrderVer = 0
	e.docBlockOrderLen = 0
	if e.docBlockOrder != nil {
		clear(e.docBlockOrder)
	}
	e.totalBlockCountDoc = nil
	e.totalBlockCountVer = 0
	e.totalBlockCountLen = 0
	e.totalBlockCount = 0
	e.selAnchorCache = selectionAnchorCache{}
	e.history.Clear()
	e.resetAllRichStates()
	e.restoreCachedNoteHeights(noteID, contentHash, contentLen)
	e.closeInlineMenus()
	e.clearNoteLinkHover()
	e.blockMenuID = ""
	e.blockMenuSubTurn = false
	e.calloutMenuID = ""
	e.codeLangMenuID = ""
	e.codeLangQuery = ""
	e.codeLangSelectedIdx = 0
	e.codeLangLastHovered = 0
	e.codeLangScrollToSel = false
	e.tableMenuID = ""
	e.tableMenuKind = tableMenuAll
	e.tableMenuRow = 0
	e.tableMenuCol = 0
	e.tableMenuAnchorRect = ui.Rect{}
	e.tableHoverID = ""
	e.tableHoverRow = -1
	e.tableHoverCol = -1
	e.tableResize = tableColResizeState{}
	e.tableDrag = tableAxisDragState{}
	clear(e.tableScrolls)
	e.mathEditBlockID = ""
	e.mathEditOrigLatex = ""
	e.mathEditHadLiveMut = false
	e.mathEditFocusInput = false
	e.mathEditLayout = nil
	e.mathEditLayoutText = ""
	e.mathEditLayoutFont = ""
	e.mathEditLayoutSize = 0
	e.inlineMathEditBlockID = ""
	e.inlineMathEditKey = ""
	e.inlineMathOrigLatex = ""
	e.inlineMathHadLiveMut = false
	e.inlineMathEditFocus = false
	e.inlineMathAnchorRect = ui.Rect{}
	e.typingHideHandles = false
	e.hidePtrRecorded = false
	e.innerHoveredThisFrame = false
	e.draggingBlockID = ""
	e.pressedHandleBlockID = ""
	e.lastDropTargetID = ""
	e.lastDropSide = dropNone
	e.colDrag = columnDragState{}
	e.collectionPicker = collectionPickerState{}
	e.embedPicker = embedPickerState{}
	e.toolbarDropdown = tbDropNone
	e.linkInputBlock = ""
	e.linkInputText = ""
	e.linkInputFocus = false
	e.linkSelectedIdx = 0
	e.linkNoteNavigated = false
	e.linkScrollToSelected = false
	e.commentPop = commentPopoverState{}
	clear(e.commentSpanRects)
	clear(e.commentBlockRects)
	clear(e.headingContentY)
	e.headingContentYVer = 0
	e.cachedUnitsDoc = nil
	e.cachedUnits = nil
	clear(e.cachedUnitIdxByID)
	e.blockMenuIdx = 0
	e.blockMenuSubIdx = 0
	e.calloutMenuIdx = 0
	e.tableMenuIdx = 0
	e.tbTurnIdx = 0
	e.tbColorIdx = 0
	e.pendingTableScrollID = ""
	e.pendingTableScrollCol = -1
	e.findRecomputePending = false
	e.localComments = nil
	clear(e.imageLoadStarted)
	e.focusedCaptionBlockID = ""
	e.captionOrigBlockID = ""
	e.captionOrigText = ""
	e.lightboxImageSHA = ""
	e.lightboxImageCaption = ""
	e.lightboxImageFailedNotified = ""
	e.lightboxHTMLKey = ""
	e.lightboxHTMLBlockID = ""
	e.lightboxHTMLTitle = ""
	e.lightboxHTMLRaw = ""
	e.lightboxHTMLProps = contracts.BlockEditorProps{}
	if e.lightboxPDFSHA != "" {
		e.lightboxPDFSHA = ""
		e.lightboxPDFFilename = ""
		e.lightboxPDFMimeType = ""
		e.lightboxPDFPages = 0
		if e.deps.OnClosePDFView != nil {
			e.deps.OnClosePDFView()
		}
	}
	e.previewWhiteboardID = ""
	e.previewWhiteboardTitle = ""
	e.overlayInteractedThisFrame = false
	e.overlayInteractedPending = false
	e.glassOverlayActive = false
	e.glassOverlayRenderedThisFrame = false
	e.pendingImageMu.Lock()
	e.pendingImagePicks = nil
	e.pendingAttachmentPicks = nil
	e.pendingImageMu.Unlock()
	e.activeHeadingBlockID = ""
	e.scrollTargetBlockID = ""
	e.scrollNearestBlockID = ""
	e.scrollTargetPrepositioned = false
	e.scrollTargetIsArrival = false
	e.scrollTargetMountWait = 0
	e.scrollTargetSettleID = ""
	e.scrollTargetSettleLeft = 0
	e.scrollLastGlideTargetY = 0
	e.scrollHadGlideTarget = false
	e.pulseBlockID = ""
	e.tocOpen = false
	e.tocHoverSticky = false
	e.tocSuppressHover = false
	e.focusedBlockID = ""
	e.selectedBlockID = ""
	e.clearMultiBlockSelection()
	e.cancelMouseSelection()
	e.requestMultiSelFocus = false
	clear(e.selectableRects)
	e.selectableRectsVer = 0
	e.requestFocusBlockID = ""
	e.requestSelectFocusID = ""
	e.lastSelectedFocusedID = ""
	e.dismissedSelectedBlockID = ""
	e.selectedBodyFocusedThisFrame = false
	e.selectedBlockAnchorRect = ui.Rect{}
	e.focusedTableID = ""
	e.focusedTableRow = 0
	e.focusedTableCol = 0
	e.focusedAnchorBounds = ui.Rect{}
	e.focusedCaretRect = ui.Rect{}
	if e.find.open {
		e.recomputeFindMatches()
	}
	e.invalidate()
}

func (e *BlockEditor) encodeCapHint() int {
	if e.lastEncodedLen > 0 {
		return e.lastEncodedLen + 256
	}
	return 0
}

func (e *BlockEditor) encodeCurrentDoc() json.RawMessage {
	raw := json.RawMessage(EncodeDocumentWithCap(e.doc, e.encodeCapHint()))
	e.lastEncodedLen = len(raw)
	return raw
}

func (e *BlockEditor) recordEncodedSnapshot(raw json.RawMessage) {
	e.lastEncodedLen = len(raw)
	e.lastEncodedJSON = raw
	e.lastEncodedDocVer = e.docVersion
}

// GetDocumentJSON returns the latest lossless Tiptap ProseMirror JSON bytes.
func (e *BlockEditor) GetDocumentJSON() json.RawMessage {
	e.gate.enter()
	defer e.gate.leave()
	if e.doc == nil {
		e.doc = NewEmptyDocumentAST()
	}
	raw := e.encodeCurrentDoc()
	if !e.hasPendingBufferEdits() {
		e.recordEncodedSnapshot(raw)
	}
	return raw
}

// isUndoKey reports whether (key, mods) is a canonical Undo chord (⌘Z or Ctrl+Z).
func isUndoKey(key ui.Key, mods ui.Modifiers) bool {
	return key == ui.KeyZ && (mods == ui.Cmd || mods == ui.Ctrl)
}

// isRedoKey reports whether (key, mods) is a canonical Redo chord
// (⌘⇧Z, Ctrl+Shift+Z, ⌘Y, or Ctrl+Y).
func isRedoKey(key ui.Key, mods ui.Modifiers) bool {
	if key == ui.KeyZ && (mods == (ui.Cmd|ui.Shift) || mods == (ui.Ctrl|ui.Shift)) {
		return true
	}
	return key == ui.KeyY && (mods == ui.Cmd || mods == ui.Ctrl)
}

func (e *BlockEditor) clearMultiBlockSelection() {
	clear(e.selectedBlockIDs)
	e.multiSelAnchorID = ""
	e.multiSelHeadID = ""
	e.suppressSelectBlockID = ""
	e.suppressSelectBlockFrames = 0
}

func (e *BlockEditor) activeFocusSelection() (int, int) {
	if st, exists := e.richStates[e.focusedBlockID]; exists && st != nil && st.doc != nil {
		return st.doc.Selection()
	}
	if cs, exists := e.codeStates[e.focusedBlockID]; exists && cs != nil && cs.edState != nil {
		sel := cs.edState.Selection()
		return sel.Anchor, sel.Head
	}
	return 0, 0
}

// flushPendingEditsToHistory commits any unsynced rich-text or code-block edits into e.doc
// and pushes their pre-edit AST snapshot onto e.history before Undo/Redo or structural edits.
// When emit is true and any edit was flushed, OnChange is notified so persistence never drifts.
func (e *BlockEditor) flushPendingEditsToHistory(emit bool) bool {
	if e.doc == nil {
		return false
	}
	e.recordIfBlockBufferDirty(e.focusedBlockID)
	e.recordIfBlockBufferDirty(e.requestFocusBlockID)
	if len(e.richStates)+len(e.codeStates) <= 16 {
		for id, st := range e.richStates {
			if st != nil && st.doc != nil && st.doc.Version() != st.syncedVer {
				e.markRichBlockDirty(id)
			}
		}
		for id, cs := range e.codeStates {
			if cs != nil && cs.edState != nil && cs.edState.Buffer != nil && cs.edState.Buffer.Version() != cs.lastBufVer {
				e.markCodeBlockDirty(id)
			}
		}
	}
	if len(e.dirtyRichIDs) == 0 && len(e.dirtyCodeIDs) == 0 {
		return false
	}
	now := e.now()
	flushed := false
	headingChanged := false
	commentChanged := false
	for id := range e.dirtyRichIDs {
		delete(e.dirtyRichIDs, id)
		st := e.richStates[id]
		if st == nil || st.doc == nil || st.doc.Version() == st.syncedVer {
			continue
		}
		loc, ok := e.doc.FindBlock(id)
		if !ok || loc.Block == nil || !isRichTextBlock(loc.Block.Type) {
			st.syncedVer = st.doc.Version()
			continue
		}
		blk := loc.Block
		hadComment := blockHasAnyCommentMark(blk)
		newInlines := RichTextToInlines(st.doc.Text(), st.reg)
		oldPlain := InlinesPlainText(blk.Inlines)
		newPlain := InlinesPlainText(newInlines)
		if oldPlain == newPlain && inlineSlicesEqual(blk.Inlines, newInlines) {
			st.syncedVer = st.doc.Version()
			st.lastSelAnchor, st.lastSelCaret = st.doc.Selection()
			continue
		}
		coalesceKey := "type:" + blk.ID
		if oldPlain == newPlain {
			// Format-only edit (Bold/Italic/Underline/Color/Link): keep as a separate undo step.
			coalesceKey = ""
		}
		canCoalesce := e.history.CanCoalesce(coalesceKey, now)
		if canCoalesce {
			if w := e.ensureBlockWritable(blk.ID); w != nil {
				blk = w
			}
			blk.Inlines = newInlines
			st.syncedVer = st.doc.Version()
			st.lastSelAnchor, st.lastSelCaret = st.doc.Selection()
			e.history.TouchCoalesce(now)
			e.docVersion++
		} else {
			before, w, delta := e.cowForkBlock(blk.ID)
			if w != nil {
				blk = w
			}
			if before == nil {
				before = e.snapshotBeforeArbitraryMutation()
			}
			prevA, prevZ := st.lastSelAnchor, st.lastSelCaret
			blk.Inlines = newInlines
			delta += estimateBlockShallowBytes(blk)
			st.syncedVer = st.doc.Version()
			st.lastSelAnchor, st.lastSelCaret = st.doc.Selection()
			e.history.PushOwnedBytes(before, blk.ID, prevA, prevZ, coalesceKey, now, delta)
			e.docVersion++
		}
		if isHeadingTextBlockType(blk.Type) {
			headingChanged = true
		}
		if hadComment || blockHasAnyCommentMark(blk) {
			commentChanged = true
		}
		flushed = true
	}
	for id := range e.dirtyCodeIDs {
		delete(e.dirtyCodeIDs, id)
		cs := e.codeStates[id]
		if cs == nil || cs.edState == nil || cs.edState.Buffer == nil {
			continue
		}
		curVer := cs.edState.Buffer.Version()
		if curVer == cs.lastBufVer {
			continue
		}
		loc, ok := e.doc.FindBlock(id)
		if !ok || loc.Block == nil || loc.Block.Type != "codeBlock" {
			cs.lastBufVer = curVer
			continue
		}
		cur := cs.edState.Buffer.String()
		cs.lastBufVer = curVer
		if cur == cs.lastCode {
			sel := cs.edState.Selection()
			cs.lastSelAnchor, cs.lastSelCaret = sel.Anchor, sel.Head
			continue
		}
		key := "code:" + id
		canCoalesce := e.history.CanCoalesce(key, now)
		if canCoalesce {
			codeBlk := loc.Block
			if w := e.ensureBlockWritable(id); w != nil {
				codeBlk = w
			}
			cs.lastCode = cur
			codeBlk.SetCodeText(cur)
			sel := cs.edState.Selection()
			cs.lastSelAnchor, cs.lastSelCaret = sel.Anchor, sel.Head
			e.history.TouchCoalesce(now)
			e.docVersion++
		} else {
			before, w, delta := e.cowForkBlock(id)
			codeBlk := loc.Block
			if w != nil {
				codeBlk = w
			}
			if before == nil {
				before = e.snapshotBeforeArbitraryMutation()
			}
			prevA, prevZ := cs.lastSelAnchor, cs.lastSelCaret
			cs.lastCode = cur
			codeBlk.SetCodeText(cur)
			delta += estimateBlockShallowBytes(codeBlk)
			sel := cs.edState.Selection()
			cs.lastSelAnchor, cs.lastSelCaret = sel.Anchor, sel.Head
			e.history.PushOwnedBytes(before, id, prevA, prevZ, key, now, delta)
			e.docVersion++
		}
		flushed = true
	}
	if flushed {
		e.dirtySinceEncode = true
		if headingChanged {
			e.headingVersion++
		}
		if commentChanged {
			e.commentAnchorVersion++
		}
	}
	if emit && flushed && e.hasLastProps {
		e.emitChangeWithFlags(e.lastProps, false, false)
	} else if flushed && e.find.open {
		e.recomputeFindMatches()
	}
	return flushed
}

// Flush synchronizes any pending in-memory block buffers and breaks undo coalescing.
func (e *BlockEditor) Flush() {
	e.gate.enter()
	defer e.gate.leave()
	flushed := e.flushPendingEditsToHistory(false)
	e.history.BreakCoalescing()
	if !e.hasLastProps {
		return
	}
	if e.lastProps.OnChange != nil {
		if !e.dirtySinceEncode && !flushed {
			return
		}
		if e.lastProps.EmitJSONOnly {
			next := e.encodeCurrentDoc()
			e.recordEncodedSnapshot(next)
			if !bytes.Equal(next, e.lastRawJSON) {
				e.lastRawJSON = next
				e.lastProps.OnChange(contracts.EditorChange{ContentJSON: next})
			}
		} else {
			change := computeEditorChangeWithCap(e.doc, e.encodeCapHint())
			e.recordEncodedSnapshot(change.ContentJSON)
			if !bytes.Equal(change.ContentJSON, e.lastRawJSON) {
				e.lastRawJSON = change.ContentJSON
				e.lastProps.OnChange(change)
			}
		}
		e.dirtySinceEncode = false
		return
	}
	if flushed && e.lastProps.OnDirty != nil {
		e.lastProps.OnDirty()
	}
}

// Focus directs keyboard focus to the currently active block (or the first navigable block),
// preserving the existing caret/selection when re-focusing an already-active text block.
func (e *BlockEditor) Focus() {
	e.gate.enter()
	defer e.gate.leave()
	if e.focusedBlockID != "" {
		if loc, ok := e.doc.FindBlock(e.focusedBlockID); ok {
			if isLeafNonTextBlock(loc.Block) || e.isMermaidPreviewCodeBlock(loc.Block) {
				e.selectBlock(loc.Block.ID)
				return
			}
			e.requestFocusBlockID = e.focusedBlockID
			e.invalidate()
			return
		}
	}
	if e.selectedBlockID != "" {
		if _, ok := e.doc.FindBlock(e.selectedBlockID); ok {
			e.requestSelectFocusID = e.selectedBlockID
			e.invalidate()
			return
		}
	}
	if e.doc != nil {
		if id := firstFocusableBlockID(e.doc.Blocks); id != "" {
			if loc, ok := e.doc.FindBlock(id); ok {
				e.focusBlockWithCaret(loc.Block, false)
				return
			}
			e.requestFocusBlockID = id
			e.invalidate()
			return
		}
		if len(e.doc.Blocks) > 0 {
			e.focusBlockWithCaret(e.doc.Blocks[0], false)
			return
		}
	}
	e.invalidate()
}

// FocusStart directs keyboard focus to the first navigable block in the document with caret at offset 0.
func (e *BlockEditor) FocusStart() {
	e.gate.enter()
	defer e.gate.leave()
	if e.doc == nil {
		e.doc = NewEmptyDocumentAST()
	}
	if len(e.doc.Blocks) == 0 {
		newP := NewParagraphBlock("")
		e.doc.Blocks = []*BlockNode{newP}
	}
	var navs []*BlockNode
	collectNavigableBlocks(e.doc.Blocks, &navs)
	if len(navs) > 0 {
		e.focusBlockWithCaret(navs[0], false)
		return
	}
	if len(e.doc.Blocks) > 0 {
		e.focusBlockWithCaret(e.doc.Blocks[0], false)
		return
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
// if the trailing block is non-editable (divider, image, math, whiteboard, columns, table).
func (e *BlockEditor) focusTrailingEditableBlock(props contracts.BlockEditorProps) {
	if props.ReadOnly {
		return
	}
	e.closeInlineMenus()
	e.blockMenuID = ""
	e.blockMenuSubTurn = false
	e.calloutMenuID = ""
	e.codeLangMenuID = ""
	e.closeTableMenu()
	e.toolbarDropdown = tbDropNone
	e.selectedBlockID = ""
	e.requestSelectFocusID = ""
	e.lastSelectedFocusedID = ""
	e.dismissedSelectedBlockID = ""
	e.clearMultiBlockSelection()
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
	if last != nil && isRichTextBlock(last.Type) {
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

func (e *BlockEditor) selectedSingleLineText() string {
	if e.focusedBlockID == "" {
		return ""
	}
	var raw string
	if st, ok := e.richStates[e.focusedBlockID]; ok && st != nil && st.doc != nil {
		a, z := st.doc.Selection()
		if a != z {
			raw = st.doc.Text().Slice(min(a, z), max(a, z)).String()
		}
	} else if cs, ok := e.codeStates[e.focusedBlockID]; ok && cs != nil && cs.edState != nil && cs.edState.Buffer != nil {
		sel := cs.edState.Selection()
		if !sel.Empty() {
			s := cs.edState.Buffer.String()
			if lo, hi, okR := runeRangeToUTF8ByteRange(s, sel.Start(), sel.End()); okR {
				raw = s[lo:hi]
			}
		}
	}
	raw = strings.ReplaceAll(raw, "\r", "")
	if raw == "" || strings.ContainsRune(raw, '\n') || strings.ContainsRune(raw, richtext.ObjectReplacement) {
		return ""
	}
	if len([]rune(raw)) > 200 {
		return ""
	}
	return raw
}

// OpenFindReplace opens the Calm in-page Find / Replace overlay bar.
func (e *BlockEditor) OpenFindReplace(withReplace bool) {
	e.gate.enter()
	defer e.gate.leave()
	if sel := e.selectedSingleLineText(); sel != "" {
		e.find.query = sel
	}
	e.find.open = true
	e.find.withReplace = withReplace
	e.find.focusSearch = true
	e.findRecomputePending = false
	e.closeInlineMenus()
	e.blockMenuID = ""
	e.recomputeFindMatches()
	e.invalidate()
}

// CanUndo reports whether there is an undo step available.
func (e *BlockEditor) CanUndo() bool {
	e.gate.enter()
	defer e.gate.leave()
	return e.history.CanUndo()
}

// CanRedo reports whether there is a redo step available.
func (e *BlockEditor) CanRedo() bool {
	e.gate.enter()
	defer e.gate.leave()
	return e.history.CanRedo()
}

// Undo restores the previous immutable document snapshot.
func (e *BlockEditor) Undo() {
	e.gate.enter()
	defer e.gate.leave()
	if e.hasLastProps && e.lastProps.ReadOnly {
		return
	}
	e.flushPendingEditsToHistory(false)
	curA, curZ := e.activeFocusSelection()
	prevDoc := e.doc
	entry, ok := e.history.UndoWithSelectionOwned(prevDoc, e.focusedBlockID, e.selectedBlockID, curA, curZ)
	if !ok {
		return
	}
	e.applyHistoryEntry(prevDoc, entry)
}

// Redo re-applies the latest undone document snapshot.
func (e *BlockEditor) Redo() {
	e.gate.enter()
	defer e.gate.leave()
	if e.hasLastProps && e.lastProps.ReadOnly {
		return
	}
	e.flushPendingEditsToHistory(false)
	curA, curZ := e.activeFocusSelection()
	prevDoc := e.doc
	entry, ok := e.history.RedoWithSelectionOwned(prevDoc, e.focusedBlockID, e.selectedBlockID, curA, curZ)
	if !ok {
		return
	}
	e.applyHistoryEntry(prevDoc, entry)
}

func (e *BlockEditor) reconcileRichStatesAfterHistory(prevDoc, nextDoc *DocumentAST) {
	if prevDoc == nil || nextDoc == nil {
		e.resetAllRichStates()
		return
	}
	for id, st := range e.richStates {
		if st == nil || st.doc == nil || st.doc.Version() != st.syncedVer {
			delete(e.richStates, id)
			continue
		}
		newLoc, okNew := nextDoc.FindBlock(id)
		if !okNew || newLoc.Block == nil || !isRichTextBlock(newLoc.Block.Type) {
			delete(e.richStates, id)
			continue
		}
		oldLoc, okOld := prevDoc.FindBlock(id)
		if okOld && oldLoc.Block == newLoc.Block {
			continue
		}
		if !okOld || oldLoc.Block == nil ||
			oldLoc.Block.Type != newLoc.Block.Type ||
			!inlineSlicesEqual(oldLoc.Block.Inlines, newLoc.Block.Inlines) ||
			!attrMapsEqual(oldLoc.Block.Attrs, newLoc.Block.Attrs) {
			delete(e.richStates, id)
		}
	}
	for id, cs := range e.codeStates {
		if cs == nil || cs.edState == nil || cs.edState.Buffer == nil || cs.edState.Buffer.Version() != cs.lastBufVer {
			delete(e.codeStates, id)
			continue
		}
		newLoc, okNew := nextDoc.FindBlock(id)
		if !okNew || newLoc.Block == nil || newLoc.Block.Type != "codeBlock" {
			delete(e.codeStates, id)
			continue
		}
		if oldLoc, okOld := prevDoc.FindBlock(id); okOld && oldLoc.Block == newLoc.Block {
			continue
		}
		if newLoc.Block.CodeText() != cs.lastCode ||
			tiptap.NormalizeCodeLanguage(newLoc.Block.AttrString("language")) != cs.lastLang {
			delete(e.codeStates, id)
		}
	}
}

func (e *BlockEditor) clearStaleMenuAndDragIDs() {
	e.closeInlineMenus()
	e.closeTableMenu()
	e.blockMenuID = ""
	e.blockMenuSubTurn = false
	e.calloutMenuID = ""
	e.codeLangMenuID = ""
	e.codeLangQuery = ""
	e.codeLangSelectedIdx = 0
	e.codeLangLastHovered = 0
	e.codeLangScrollToSel = false
	e.mathEditBlockID = ""
	e.mathEditOrigLatex = ""
	e.mathEditHadLiveMut = false
	e.mathEditFocusInput = false
	e.mathEditLayout = nil
	e.mathEditLayoutText = ""
	e.mathEditLayoutFont = ""
	e.mathEditLayoutSize = 0
	e.inlineMathEditBlockID = ""
	e.inlineMathEditKey = ""
	e.inlineMathEditIndex = -1
	e.inlineMathOrigLatex = ""
	e.inlineMathHadLiveMut = false
	e.inlineMathEditFocus = false
	e.toolbarDropdown = tbDropNone
	e.collectionPicker = collectionPickerState{}
	e.embedPicker = embedPickerState{}
	e.draggingBlockID = ""
	e.pressedHandleBlockID = ""
	e.lastDropTargetID = ""
	e.lastDropSide = dropNone
	e.tableResize = tableColResizeState{}
	e.tableDrag = tableAxisDragState{}
	e.colDrag = columnDragState{}
	e.focusedCaptionBlockID = ""
	e.captionOrigBlockID = ""
	e.captionOrigText = ""
}

func (e *BlockEditor) applyHistoryEntry(prevDoc *DocumentAST, entry historyEntry) {
	e.doc = entry.Doc
	e.docVersion++
	e.structureVersion++
	e.headingVersion++
	e.commentAnchorVersion++
	e.topBITValid = false
	clear(e.dirtyRichIDs)
	clear(e.dirtyCodeIDs)
	e.selAnchorCache = selectionAnchorCache{}
	e.reconcileRichStatesAfterHistory(prevDoc, e.doc)
	e.clearStaleMenuAndDragIDs()
	e.selectedBlockID = ""
	e.requestSelectFocusID = ""
	e.lastSelectedFocusedID = ""
	e.dismissedSelectedBlockID = ""
	e.clearMultiBlockSelection()
	e.cancelMouseSelection()
	e.requestMultiSelFocus = false
	if entry.FocusBlockID != "" {
		if loc, found := e.doc.FindBlock(entry.FocusBlockID); found {
			if isRichTextBlock(loc.Block.Type) {
				e.focusedBlockID = entry.FocusBlockID
				e.requestFocusBlockID = entry.FocusBlockID
				st := e.getOrSyncRichState(loc.Block)
				n := st.doc.Text().Len()
				a := clampInt(entry.SelAnchor, 0, n)
				z := clampInt(entry.SelCaret, 0, n)
				st.doc.SetSelection(a, z)
				st.lastSelAnchor, st.lastSelCaret = a, z
			} else if loc.Block.Type == "codeBlock" && !e.isMermaidPreviewCodeBlock(loc.Block) {
				e.focusedBlockID = entry.FocusBlockID
				e.requestFocusBlockID = entry.FocusBlockID
				readOnly := e.hasLastProps && e.lastProps.ReadOnly
				cs := e.getOrSyncCodeState(loc.Block, readOnly)
				n := cs.edState.Buffer.Len()
				a := clampInt(entry.SelAnchor, 0, n)
				z := clampInt(entry.SelCaret, 0, n)
				cs.edState.Select(a, z)
				cs.lastSelAnchor, cs.lastSelCaret = a, z
			} else {
				e.focusBlockWithCaret(loc.Block, false)
			}
		} else {
			e.focusedBlockID = entry.FocusBlockID
			e.requestFocusBlockID = entry.FocusBlockID
		}
	} else if entry.SelectedBlockID != "" {
		if _, found := e.doc.FindBlock(entry.SelectedBlockID); found {
			e.selectBlock(entry.SelectedBlockID)
		}
	}
	if e.find.open {
		e.recomputeFindMatches()
	}
	if e.hasLastProps {
		e.emitChange(e.lastProps)
	}
	e.invalidate()
}

// ScrollState returns a snapshot of the editor's outer vertical scroll metrics.
func (e *BlockEditor) ScrollState() ui.ScrollState {
	if e == nil {
		return ui.ScrollState{}
	}
	return e.scroll
}

// ScrollToHeading finds the first matching heading or Toggle heading by text, auto-expands
// any collapsed Toggle ancestor, schedules smooth scrolling into view, and triggers a pulse.
func (e *BlockEditor) ScrollToHeading(heading string) {
	e.gate.enter()
	defer e.gate.leave()
	target := strings.TrimSpace(heading)
	if target == "" || e.doc == nil {
		return
	}
	refs := e.cachedDocHeadingRefs()
	for _, ref := range refs {
		if strings.EqualFold(strings.TrimSpace(ref.Item.Text), target) {
			e.scrollToHeadingRef(ref, e.lastProps)
			return
		}
	}
	low := strings.ToLower(target)
	for _, ref := range refs {
		if strings.Contains(strings.ToLower(ref.Item.Text), low) {
			e.scrollToHeadingRef(ref, e.lastProps)
			return
		}
	}
}

func resolvePaperWidth(props contracts.BlockEditorProps) (paperW float32, fullBleed bool) {
	pw := strings.ToLower(strings.TrimSpace(props.PageWidth))
	if pw == "full" {
		return 0, true
	}
	if props.PaperWidth > 0 {
		return float32(props.PaperWidth), false
	}
	switch pw {
	case "wide":
		return float32(contracts.WidthWide), false
	case "standard":
		return float32(contracts.WidthStandard), false
	default:
		return float32(contracts.WidthStandard), false
	}
}

// --- Frame Rendering ---

// Render paints the complete Mote pure-MyGo GPU block editor for the current frame.
func (e *BlockEditor) Render(c *ui.Context, props contracts.BlockEditorProps) {
	e.gate.enter()
	defer e.gate.leave()
	prevGlassOverlay := e.HasGlassOverlay()
	e.glassOverlayRenderedThisFrame = false
	e.lastProps = props
	e.hasLastProps = true
	e.frameSeq++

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
		e.SetDocument(props.NoteID, props.ExternalJSON)
	} else if e.doc == nil {
		e.SetDocument(props.NoteID, props.InitialJSON)
		e.lastExternalVer = props.ExternalVersion
	}

	e.prepareFrameCommentIndex(props)
	e.ensureFrameRTThemes()

	// 2. Reactive ScrollToHeading prop
	if props.ScrollToHeading != "" && props.ScrollToHeading != e.lastScrollHeading {
		e.lastScrollHeading = props.ScrollToHeading
		e.ScrollToHeading(props.ScrollToHeading)
	}
	e.focusedTopBlockID = e.focusedBlockID
	if e.focusedBlockID != "" && e.doc != nil {
		if loc, ok := e.doc.FindBlock(e.focusedBlockID); ok && len(loc.Ancestors) > 0 && loc.Ancestors[0] != nil {
			e.focusedTopBlockID = loc.Ancestors[0].ID
		}
	}
	e.anyEditorFocused = false
	e.needsMeasureSettle = false
	e.updateScrollAnchorTracking()
	e.focusedCaptionBlockID = ""
	e.mouseSel.pressAliveThisFrame = false
	if e.findRecomputePending && e.find.open {
		elapsed := e.now().Sub(e.findLastRecomputeAt)
		if elapsed >= 80*time.Millisecond {
			e.recomputeFindMatches()
		} else {
			c.After(80*time.Millisecond - elapsed)
		}
	}
	if e.selectableRectsVer != e.docVersion {
		clear(e.selectableRects)
		e.selectableRectsVer = e.docVersion
	}
	if e.headingContentYVer != e.docVersion {
		clear(e.headingContentY)
		e.headingContentYVer = e.docVersion
	}
	if e.suppressSelectBlockFrames > 0 {
		e.suppressSelectBlockFrames--
		if e.suppressSelectBlockFrames == 0 {
			e.suppressSelectBlockID = ""
		}
	}
	if e.frameHeavyEmbedSeen != nil {
		clear(e.frameHeavyEmbedSeen)
	}
	e.selectedBodyFocusedThisFrame = false
	e.innerHoveredThisFrame = false
	e.dragActiveThisFrame = false
	e.handlePressedThisFrame = false
	e.renderingColList = nil
	e.renderingColIdx = -1
	e.renderingParent = nil
	e.renderingListDepth = 0
	e.renderingTableID = ""
	e.renderingTableRow = 0
	e.renderingTableCol = 0
	e.topLevelVirtActiveThisFrame = false
	e.hoverNoteMatchedThisFrame = false
	e.overlayInteractedThisFrame = e.overlayInteractedPending
	e.overlayInteractedPending = false
	e.drainPendingImagePicks(props)
	e.drainPendingAttachmentPicks(props)
	if props.DisableComments && e.commentPop.mode == commentPopCompose {
		e.closeCommentPopover()
	}
	clear(e.commentSpanRects)
	clear(e.commentBlockRects)
	e.hoverCommentSpanThisFrame = ""
	e.hoverCommentBlockThisFrame = ""
	e.hoverCommentAnchorThisFrame = ui.Rect{}
	e.hoverCommentCardThisFrame = ""
	if e.scroll.Y != e.lastHoverScrollY || e.scroll.Scrolling() {
		e.lastHoverScrollY = e.scroll.Y
		e.clearNoteLinkHover()
	}
	if !props.ReadOnly && !e.typingHideHandles && e.hasPendingBufferEdits() {
		e.markTypingHideHandles()
	}

	// 3. Root container with Finder file drop + keyboard shortcuts + pointer-move handle reveal
	root := ui.Box(c).Grow(1).Shrink(1).MinHeight(0)
	e.rootBounds = root.Bounds()
	root.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputPointerMove && e.typingHideHandles {
			e.typingHideHandles = false
			e.hidePtrRecorded = false
			e.invalidate()
		}
		return false
	})
	root.ObserveInput(func(ev ui.InputEvent) {
		if ev.Kind == ui.InputPointerUp && ev.Button == 0 && e.mouseSel.active && e.mouseSel.mode == mouseSelCrossBlock {
			if !ev.Canceled {
				// Catch fast Press(A) -> Release(B) gestures with zero intermediate PointerMove frames.
				scLocalY := ev.Y - (e.outerContentOrigin.Y - e.rootBounds.Y + e.scroll.Y)
				e.updateCrossBlockDrag(nil, ui.Rect{}, scLocalY)
			}
			e.finishCrossBlockDrag(ev.Canceled)
		}
	})
	if e.typingHideHandles {
		px, py, over := root.PointerPosition()
		if !e.hidePtrRecorded {
			e.hidePtrRecorded = true
			e.hidePtrWasOver = over
			e.hidePtrX = px
			e.hidePtrY = py
		} else if over && (!e.hidePtrWasOver || px != e.hidePtrX || py != e.hidePtrY) {
			e.typingHideHandles = false
			e.hidePtrRecorded = false
		}
	}

	if root.Shortcut(ui.Cmd, ui.KeyF) {
		e.OpenFindReplace(false)
	}
	if root.Shortcut(ui.Cmd|ui.Alt, ui.KeyF) {
		e.OpenFindReplace(true)
	}
	if e.find.open || e.find.query != "" {
		if root.Shortcut(ui.Cmd, ui.KeyG) {
			if !e.find.open {
				e.find.open = true
				e.recomputeFindMatches()
			}
			e.FindNavigate(1, props)
		}
		if root.Shortcut(ui.Cmd|ui.Shift, ui.KeyG) {
			if !e.find.open {
				e.find.open = true
				e.recomputeFindMatches()
			}
			e.FindNavigate(-1, props)
		}
	}
	if !props.ReadOnly && !props.DisableComments {
		if root.Shortcut(ui.Cmd|ui.Shift, ui.KeyM) {
			e.OpenSelectionOrBlockComment(props)
		}
	}
	if props.OnSubmitShortcut != nil && root.Shortcut(ui.Cmd, ui.KeyEnter) {
		props.OnSubmitShortcut()
	}
	if e.canHandleEscape(c, props) && root.Shortcut(0, ui.KeyEscape) {
		e.handleEscape(props)
	}

	if !props.ReadOnly {
		if root.FileDragOver() {
			root.Border(1.5, theme.Primary()).BorderStyle(ui.BorderDashed)
		}
		if files := root.DroppedFiles(); len(files) > 0 {
			e.handleDroppedFiles(files, props)
		}
	}

	paperW, fullBleed := resolvePaperWidth(props)
	padLeft := EditorHorizontalPadding
	padRight := EditorHorizontalPadding
	padTop := float32(18)
	padBottom := float32(24)
	useBalancedGutter := !props.Compact && !props.SidePeek && !props.ReadOnly
	paperOuterW := paperW
	if !fullBleed && useBalancedGutter {
		paperOuterW = paperW + 2*EditorTopHandleGutterWidth
	}
	if props.Compact {
		padLeft = 10
		padRight = 10
		padTop = 8
		padBottom = 8
	} else if props.SidePeek {
		// Align block body text (2 + 44 handle + 4 gap = 50) directly with Side-Peek Title & Properties.
		padLeft = 2
		padRight = 28
		padTop = 18
		padBottom = 24
	}
	if props.Header != nil {
		padTop = 0
	}

	root.Children(func() {
		e.prepareLongJumpScroll(c, props)
		sc := ui.Scroll(c).Grow(1).Shrink(1).MinHeight(0).FillWidth().TrackScroll(&e.scroll)
		e.syncProgrammaticScrollAfterTrack()
		if !props.Compact && !props.SidePeek {
			design.ApplyScrollbarCorners(sc, 0, design.ScrollWindowR)
		} else {
			design.ApplyScrollbar(sc, 0)
		}
		scBounds := sc.Bounds()
		e.frameScrollTopY = scBounds.Y
		var scPtrY float32
		if e.mouseSel.active {
			_, scPtrY, _ = sc.PointerPosition()
		}
		if e.mouseSel.active && e.mouseSel.mode == mouseSelMarquee && e.mouseSel.movedPastThreshold {
			sc.DrawOver(func(pt *ui.Painter, r ui.Rect) {
				e.paintMarqueeOverlay(pt, r)
			})
		}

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
		} else if props.Header != nil {
			if sb := sc.Bounds(); sb.H > minOuterH {
				minOuterH = sb.H - 2
			}
		}

		sc.Children(func() {
			marginThreads := e.frameVisibleThreads
			marginComposerActive := e.commentPop.mode == commentPopCompose && e.commentPop.scope != model.CommentScopePage
			scW := sc.Bounds().W
			preferPropW := !props.Compact && !props.SidePeek && props.ViewportWidth > 0 && (scW <= 0 || c.Instant())
			if preferPropW {
				scW = props.ViewportWidth
			} else if scW <= 0 {
				if props.ViewportWidth > 0 {
					scW = props.ViewportWidth
				} else if winW, _ := c.Size(); winW > 0 {
					scW = winW
				}
			}
			effectiveScW := scW - props.RightOverlayWidth
			const (
				marginRightGap  float32 = 16
				marginMinCardW  float32 = 212
				marginMaxCardW  float32 = 268
				marginOuterPadL float32 = 4
				marginOuterPadR float32 = 8
			)
			// Keep docMainCol at the exact paperOuterW (48 + paperW + 48) so Header (Title,
			// #tags, Page Comments, Record Properties), Paper, and Footer (Backlinks) share
			// identical 0.0pt-aligned inner width, while overlapping the margin rail into the
			// unused 32pt of docMainCol's right padding (leaving 16pt visual gap to prose).
			railOverlapLeft := EditorTopHandleGutterWidth - marginRightGap
			docEffectiveW := paperOuterW - railOverlapLeft
			minSpreadScW := marginOuterPadL + docEffectiveW + marginMinCardW + marginOuterPadR
			useMarginRail := useBalancedGutter && !fullBleed &&
				props.RightOverlayWidth <= 0 &&
				(len(marginThreads) > 0 || marginComposerActive) &&
				effectiveScW >= minSpreadScW
			e.useMarginRailThisFrame = useMarginRail

			outerPadL, outerPadR := padLeft, padRight
			marginCardW := float32(0)
			if useMarginRail {
				outerPadL = marginOuterPadL
				outerPadR = marginOuterPadR
				marginCardW = min(marginMaxCardW, max(marginMinCardW, effectiveScW-marginOuterPadL-marginOuterPadR-docEffectiveW))
			} else if props.SidePeek && len(marginThreads) > 0 {
				// Reserve outer gutter space on both Header and Paper equally in Side-Peek.
				outerPadR = 40
			} else if props.RightOverlayWidth > 0 && !props.Compact && !props.SidePeek {
				// Keep the note header, callouts, prose text, and right-gutter comment badges
				// cleanly unobstructed to the left of an open slide-over drawer (Comments / History).
				outerPadR = max(padRight, props.RightOverlayWidth+8)
				if effectiveScW < paperOuterW+padLeft+8 {
					outerPadL = 8
				}
			}

			renderPaperBlock := func(paperPadEnd float32, paperMaxW float32, inColumn bool) ui.Element {
				paper := ui.Column(c.Key("editor-paper"))
				if inColumn {
					paper.FillWidth().Shrink(0)
				} else {
					paper.Grow(1).Shrink(1).MinWidth(0)
				}
				if !props.Compact {
					if !fullBleed && paperMaxW > 0 {
						paper.MaxWidth(paperMaxW)
					}
					if paperPadEnd > 0 {
						paper.PaddingEnd(paperPadEnd)
					}
				}
				// Track expected inner text column width so newly mounted richtext blocks can shape
				// accurate multi-line heights on Frame 1 before paint populates ContentHeight().
				estOuterW := float32(0)
				if useMarginRail {
					estOuterW = paperOuterW
				} else if preferPropW {
					estOuterW = props.ViewportWidth - outerPadL - outerPadR
				} else if sb := sc.Bounds(); sb.W > 0 {
					estOuterW = sb.W - outerPadL - outerPadR
				} else if props.ViewportWidth > 0 {
					estOuterW = props.ViewportWidth - outerPadL - outerPadR
				} else if winW, _ := c.Size(); winW > 0 {
					estOuterW = winW - outerPadL - outerPadR
				}
				if !useMarginRail && !props.Compact && !fullBleed && paperMaxW > 0 && (estOuterW <= 0 || estOuterW > paperMaxW) {
					estOuterW = paperMaxW
				}
				estInnerW := estOuterW
				if !props.Compact && !props.ReadOnly {
					estInnerW -= EditorTopHandleGutterWidth + paperPadEnd
				}
				newInnerW := max(160, estInnerW)
				widthDelta := newInnerW - e.lastPaperInnerW
				if widthDelta < 0 {
					widthDelta = -widthDelta
				}
				if e.lastPaperInnerW > 0 && widthDelta >= 0.5 {
					e.topWidthChangedThisFrame = true
					e.topWidthChangeGrace = true
				} else if e.topWidthChangeGrace {
					e.topWidthChangedThisFrame = true
					e.topWidthChangeGrace = false
				} else {
					e.topWidthChangedThisFrame = false
				}
				e.lastPaperInnerW = newInnerW
				e.curPaperInnerW = newInnerW
				if sb := sc.Bounds(); sb.H > 0 {
					e.frameViewportH = sb.H
				} else if _, winH := c.Size(); winH > 0 {
					e.frameViewportH = winH
				} else {
					e.frameViewportH = 800
				}
				e.frameEstY = e.frameHeaderH
				paper.Children(func() {
					// Dedicated focus sink for mouse-driven multi-block selection so keyboard actions
					// (Backspace, ⌘C/X/V/D, Shift+Arrows, type-to-replace) fire immediately after marquee/drag.
					msFocus := ui.Box(c.Key("editor-multisel-focus")).
						Absolute().Size(0, 0).
						Focusable().TabStop(false).FocusRing(false)
					if !props.ReadOnly {
						msFocus.TextCaret(ui.Rect{})
					}
					if e.requestMultiSelFocus {
						msFocus.Focus(ui.FocusOptions{PreventScroll: true})
						e.requestMultiSelFocus = false
					}
					if msFocus.Focused() {
						e.anyEditorFocused = true
					}
					msFocus.HandleInput(func(ev ui.InputEvent) bool {
						switch ev.Kind {
						case ui.InputCommand:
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
								e.selectAllBlocks()
								return true
							case "copy":
								if len(e.selectedBlockIDs) > 0 {
									return e.copySelectedBlocks(c)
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
							case "delete":
								if len(e.selectedBlockIDs) > 0 && !props.ReadOnly {
									return e.deleteSelectedBlocks(props)
								}
							}
							return false
						case ui.InputText:
							if len(e.selectedBlockIDs) > 0 && !props.ReadOnly && ev.Text != "" {
								return e.replaceSelectedBlocksWithText(ev.Text, props)
							}
							return false
						case ui.InputKeyDown:
							if ev.Mods == ui.Cmd && ev.Key == ui.KeyF {
								e.OpenFindReplace(false)
								return true
							}
							if ev.Mods == (ui.Cmd|ui.Alt) && ev.Key == ui.KeyF {
								e.OpenFindReplace(true)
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
							if ev.Mods == 0 && ev.Key == ui.KeyEscape {
								return e.handleEscape(props)
							}
						}
						return false
					})

					e.renderBlockList(c, &e.doc.Blocks, props, 0)
					e.commitScrollAnchor()
					if !useMarginRail {
						e.renderPaperRightGutterCommentPills(c, paper, props)
					}
				})
				// Register paper-scoped shortcuts AFTER children render so e.focusedCaptionBlockID
				// and e.anyEditorFocused reflect the current frame accurately (preventing caption
				// inputs or embedded Collection inputs inside paper from having Undo hijacked).
				if e.canHandleEscape(c, props) && paper.Shortcut(0, ui.KeyEscape) {
					e.handleEscape(props)
				}
				nonBlockTextFocused := e.focusedCaptionBlockID != "" || (c.FocusTakesText() && !e.anyEditorFocused)
				if !props.ReadOnly && !e.hasActiveOverlay() && !nonBlockTextFocused {
					if paper.Shortcut(ui.Cmd, ui.KeyZ) || paper.Shortcut(ui.Ctrl, ui.KeyZ) {
						e.Undo()
					}
					if paper.Shortcut(ui.Cmd|ui.Shift, ui.KeyZ) || paper.Shortcut(ui.Ctrl|ui.Shift, ui.KeyZ) ||
						paper.Shortcut(ui.Cmd, ui.KeyY) || paper.Shortcut(ui.Ctrl, ui.KeyY) {
						e.Redo()
					}
				}
				if !e.hasActiveOverlay() && len(e.selectedBlockIDs) > 0 {
					if paper.Shortcut(ui.Cmd, ui.KeyC) {
						e.copySelectedBlocks(c)
					}
					if !props.ReadOnly {
						if paper.Shortcut(0, ui.KeyBackspace) || paper.Shortcut(0, ui.KeyDelete) {
							e.deleteSelectedBlocks(props)
						}
						if paper.Shortcut(ui.Cmd, ui.KeyX) {
							if e.copySelectedBlocks(c) {
								e.deleteSelectedBlocks(props)
							}
						}
						if paper.Shortcut(ui.Cmd, ui.KeyV) {
							e.pasteOverSelectedBlocks(c, false, props)
						}
						if paper.Shortcut(ui.Cmd|ui.Shift, ui.KeyV) || paper.Shortcut(ui.Cmd|ui.Shift|ui.Alt, ui.KeyV) {
							e.pasteOverSelectedBlocks(c, true, props)
						}
						if paper.Shortcut(ui.Cmd, ui.KeyD) {
							e.duplicateSelectedBlocks(props)
						}
						if paper.Shortcut(ui.Cmd|ui.Shift, ui.KeyUp) {
							e.moveSelectedBlocksByShortcut(-1, props)
						}
						if paper.Shortcut(ui.Cmd|ui.Shift, ui.KeyDown) {
							e.moveSelectedBlocksByShortcut(+1, props)
						}
						if paper.Shortcut(0, ui.KeyTab) {
							e.indentSelectedBlocks(1, props)
						}
						if paper.Shortcut(ui.Shift, ui.KeyTab) {
							e.indentSelectedBlocks(-1, props)
						}
						if paper.Shortcut(ui.Cmd, ui.KeyB) {
							e.toggleInlineMarkOnSelectedBlocks("bold", props)
						}
						if paper.Shortcut(ui.Cmd, ui.KeyI) {
							e.toggleInlineMarkOnSelectedBlocks("italic", props)
						}
						if paper.Shortcut(ui.Cmd, ui.KeyU) {
							e.toggleInlineMarkOnSelectedBlocks("underline", props)
						}
						if paper.Shortcut(ui.Cmd, ui.KeyE) {
							e.toggleInlineMarkOnSelectedBlocks("code", props)
						}
						if paper.Shortcut(ui.Cmd|ui.Shift, ui.KeyS) {
							e.toggleInlineMarkOnSelectedBlocks("strike", props)
						}
					}
				}
				return paper
			}

			// Unified stable document hierarchy (outer -> marqueeCanvas -> spreadRow -> [docMainCol, marginRailHost]):
			// 1. Keeps editor-paper under ONE permanent parent so toggling margin comments or side drawers
			//    NEVER remounts the editor tree or teleports prose horizontally.
			// 2. Gives blank side margins, outer padding, and tail area smooth rubber-band marquee drag
			//    via innermost-first Dragged() while preserving all button, text, and blank-click interactions.
			outer := ui.Column(c.Key("editor-outer")).FillWidth().AlignItems(ui.Stretch).MinHeight(minOuterH)
			animPadL := outerPadL
			animPadR := outerPadR
			if !c.Preferences().ReduceMotion {
				animPadL = max(0, outer.AnimateTo("pad-l", outerPadL, design.AnimLayout))
				animPadR = max(0, outer.AnimateTo("pad-r", outerPadR, design.AnimLayout))
			}
			e.outerContentOrigin = outer.Bounds()

			var paperEl ui.Element
			var blankTailEl ui.Element
			var headerBounds, footerBounds, railBounds ui.Rect
			outer.Children(func() {
				marqueeCanvas := ui.Column(c.Key("editor-marquee-canvas")).
					FillWidth().
					Grow(1).
					Padding(padTop, animPadR, padBottom, animPadL).
					AlignItems(ui.Stretch).
					Cursor(ui.CursorText)

				marqueeCanvas.Children(func() {
					spreadRow := ui.Row(c.Key("editor-spread-row")).FillWidth().Grow(1).Justify(ui.Center).AlignItems(ui.Stretch)
					spreadRow.Children(func() {
						docMainCol := ui.Column(c.Key("editor-doc-main-col"))
						if !props.Compact && !props.SidePeek && !fullBleed {
							docMainCol.Width(paperOuterW).Shrink(1).MinWidth(0)
						} else {
							docMainCol.Grow(1).Shrink(1).MinWidth(0)
						}
						docMainCol.Children(func() {
							if props.Header != nil {
								hSlot := ui.Column(c.Key("editor-header-slot")).FillWidth().AlignItems(ui.Start).Shrink(0)
								headerBounds = hSlot.Bounds()
								hSlot.Children(func() {
									props.Header(c)
								})
							}
							e.frameHeaderH = padTop + headerBounds.H
							padEnd := float32(0)
							if useBalancedGutter {
								padEnd = EditorTopHandleGutterWidth
							}
							paperEl = renderPaperBlock(padEnd, paperOuterW, true)
							if preferPropW {
								innerSpreadW := max(0, scW-animPadL-animPadR)
								colW := innerSpreadW
								if !fullBleed {
									colW = min(innerSpreadW, paperOuterW)
								}
								spreadW := colW
								if useMarginRail {
									spreadW = colW + marginCardW - railOverlapLeft
								}
								e.framePaperLeftX = animPadL + max(0, (innerSpreadW-spreadW)/2)
							} else if pb := paperEl.Bounds(); pb.W > 0 {
								e.framePaperLeftX = pb.X - e.rootBounds.X
							}
							blankTailEl = ui.Box(c.Key("editor-blank-tail")).FillWidth().Grow(1).MinHeight(tailMinH).Cursor(ui.CursorText)
							if props.Footer != nil {
								fSlot := ui.Column(c.Key("editor-footer-slot")).FillWidth().AlignItems(ui.Start).Shrink(0)
								footerBounds = fSlot.Bounds()
								fSlot.Children(func() {
									props.Footer(c)
								})
							}
						})

						// Smooth pre-layout margin comment rail host (glides width 0 <-> marginCardW in lockstep
						// with docMainCol centering; zero remount and zero horizontal prose teleport).
						railHost := ui.Box(c.Key("comment-margin-rail-host")).Shrink(0)
						if useMarginRail {
							railBounds = railHost.Bounds()
						}
						lastCardW := ui.Local(railHost, "cardW", func() float32 { return marginMinCardW })
						lastThreads := ui.Local(railHost, "threads", func() []model.CommentThread { return nil })
						if useMarginRail {
							if marginCardW > 0 {
								*lastCardW = marginCardW
							}
							*lastThreads = marginThreads
						}
						railTarget := float32(0)
						if useMarginRail {
							railTarget = 1
						}
						railP := railTarget
						if !c.Preferences().ReduceMotion {
							railP = max(0, min(1, railHost.AnimateTo("rail-open", railTarget, design.AnimLayout)))
						}
						if !useMarginRail && railP <= 0.001 {
							railHost.Width(0)
						} else {
							curCardW := *lastCardW
							if useMarginRail && marginCardW > 0 {
								curCardW = marginCardW
							}
							railHost.Width(railP * curCardW)
							if railOverlapLeft > 0 {
								railHost.Margin(0, 0, 0, -railP*railOverlapLeft)
							}
							if railP < 1 {
								railHost.ClipX().Opacity(min(1, railP*1.65))
								if !useMarginRail {
									railHost.IgnoreInput(true)
								}
							}
							renderThreads := *lastThreads
							if useMarginRail {
								renderThreads = marginThreads
							}
							railHost.Children(func() {
								e.renderCommentMarginRail(c, docMainCol.Bounds(), curCardW, 0, renderThreads, props)
							})
						}
					})
				})

				// Drive Mode 1 (Marquee rubber-band drag from blank margins / tail) cleanly after layout.
				_, _, marqueeHeld := marqueeCanvas.Dragged()
				paperBounds := paperEl.Bounds()
				tailBounds := blankTailEl.Bounds()
				inRect := func(r ui.Rect, x, y float32) bool {
					return r.W > 0 && r.H > 0 && x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H
				}
				isInChromeSlot := func(winX, winY float32) bool {
					return inRect(headerBounds, winX, winY) || inRect(footerBounds, winX, winY) || inRect(railBounds, winX, winY)
				}
				isInBlankArea := func(winX, winY float32) bool {
					if isInChromeSlot(winX, winY) {
						return false
					}
					if inRect(tailBounds, winX, winY) {
						return true
					}
					if paperBounds.W > 0 && (winX < paperBounds.X || winX > paperBounds.X+paperBounds.W) {
						return true
					}
					if paperBounds.H > 0 && winY > paperBounds.Y+paperBounds.H {
						return true
					}
					return false
				}
				if marqueeHeld && e.canStartMouseSelection() {
					px, py, _ := sc.PointerPosition()
					winX := scBounds.X + px
					winY := scBounds.Y + py
					if !e.mouseSel.active || (e.mouseSel.mode == mouseSelCrossBlock && !e.mouseSel.pressAliveThisFrame) {
						if !isInChromeSlot(winX, winY) {
							if c.Modifiers()&ui.Shift == 0 {
								e.clearMultiBlockSelection()
							}
							e.mouseSel = mouseSelState{
								active:           true,
								mode:             mouseSelMarquee,
								startContentX:    px + e.scroll.X,
								startContentY:    py + e.scroll.Y,
								curContentX:      px + e.scroll.X,
								curContentY:      py + e.scroll.Y,
								clickedBlankTail: isInBlankArea(winX, winY),
							}
						}
					}
					if e.mouseSel.active && e.mouseSel.mode == mouseSelMarquee {
						e.updateMarqueeSelection(c, scBounds, px, py)
					}
				} else if e.mouseSel.active && e.mouseSel.mode == mouseSelMarquee {
					if marqueeCanvas.PressCanceled() {
						e.clearMultiBlockSelection()
						e.cancelMouseSelection()
					} else if e.mouseSel.movedPastThreshold {
						e.requestMultiSelFocus = len(e.selectedBlockIDs) > 0
						e.cancelMouseSelection()
						e.invalidate()
					} else {
						wasBlank := e.mouseSel.clickedBlankTail
						e.cancelMouseSelection()
						if wasBlank && !props.ReadOnly {
							if props.RightOverlayWidth == 0 && strings.TrimSpace(props.ActiveCommentThreadID) != "" {
								e.notifyActiveComment("")
							}
							e.focusTrailingEditableBlock(props)
						}
					}
				} else if !marqueeHeld && marqueeCanvas.Clicked() && !e.mouseSel.active && !props.ReadOnly && e.canStartMouseSelection() {
					px, py, _ := sc.PointerPosition()
					if isInBlankArea(scBounds.X+px, scBounds.Y+py) {
						if props.RightOverlayWidth == 0 && strings.TrimSpace(props.ActiveCommentThreadID) != "" {
							e.notifyActiveComment("")
						}
						e.focusTrailingEditableBlock(props)
					}
				}

				// Drive Mode 2 (Cross-block drag started inside a text/code/non-text block).
				if e.mouseSel.active && e.mouseSel.mode == mouseSelCrossBlock {
					if !e.mouseSel.pressAliveThisFrame {
						e.finishCrossBlockDrag(false)
					} else {
						e.updateCrossBlockDrag(c, scBounds, scPtrY)
					}
				}
			})
		})

		// Left-edge minimal ≡ FloatingToc trigger & calm outline popover (hidden in Compact mode or zero headings)
		e.renderFloatingToc(c, root, props)
	})

	// 4. Floating overlays (all pure-value ui.Rect anchored via design.Hang + design.Popover/design.Toolbar)
	e.renderBlockActionPopoverOverlay(c, props)
	e.renderCalloutPopoverOverlay(c, props)
	e.renderCodeLangPopoverOverlay(c, props)
	e.renderTablePopoverOverlay(c, props)
	e.renderBlockMathPopoverOverlay(c, props)
	e.renderSlashMenuOverlay(c, props)
	e.renderNoteLinkMenuOverlay(c, props)
	e.renderCollectionPickerOverlay(c, props)
	e.renderEmbedPickerOverlay(c, props)
	e.renderSelectionToolbarOverlay(c, props)
	e.renderMultiBlockToolbarOverlay(c, props)
	e.finalizeCommentHoverState()
	e.renderCommentPopoverOverlay(c, props)
	e.renderInlineMathPopoverOverlay(c, props)
	if !e.hoverNoteMatchedThisFrame {
		e.clearNoteLinkHover()
	}
	e.renderNoteLinkHoverOverlay(c, props)
	e.renderImageLightboxOverlay(c)
	e.renderHTMLLightboxOverlay(c)
	e.renderPDFLightboxOverlay(c)
	e.renderWhiteboardLightboxOverlay(c)
	e.renderFindReplaceOverlay(c, props)

	// 5. Sweep unrendered heavy embeds, LRU-evict offscreen block editor states, ended block-drag transient state & selected-block blur cleanup
	for id := range e.heavyEmbedMounted {
		if _, seen := e.frameHeavyEmbedSeen[id]; !seen {
			delete(e.heavyEmbedMounted, id)
		}
	}
	if len(e.richStates) > maxCachedRichStates || len(e.codeStates) > maxCachedCodeStates {
		e.evictBlockStatesLRU()
	}
	if e.selectedBlockID != "" && e.requestSelectFocusID == "" &&
		e.lastSelectedFocusedID == e.selectedBlockID && !e.selectedBodyFocusedThisFrame &&
		!e.keepSelectionOverlayOpen(e.selectedBlockID) {
		e.selectedBlockID = ""
		e.lastSelectedFocusedID = ""
	}
	if !e.handlePressedThisFrame {
		e.pressedHandleBlockID = ""
	}
	if !e.dragActiveThisFrame {
		e.draggingBlockID = ""
		if !e.handlePressedThisFrame {
			e.lastDropTargetID = ""
			e.lastDropSide = dropNone
		}
	}

	// 6. Focus-change edge notification
	focusedNow := e.anyEditorFocused || root.FocusWithin()
	if focusedNow != e.wasFocused {
		e.wasFocused = focusedNow
		if props.OnFocusChange != nil {
			props.OnFocusChange(focusedNow)
		}
	}

	// 7. Synchronize floating glass overlay presence for live htmlBlock OpHole masking (overlays
	// render after block rows, so state transitions schedule one immediate follow-up frame).
	e.glassOverlayActive = e.glassOverlayRenderedThisFrame
	if e.needsMeasureSettle || e.HasGlassOverlay() != prevGlassOverlay {
		c.Services().Invalidate()
	}
}

func (e *BlockEditor) bindEditorMenuNav(c *ui.Context, nav design.MenuNav) {
	if nav.Count > 0 && nav.OnIndex != nil {
		c.OnWindowShortcut(0, ui.KeyDown, func() {
			next := nav.Index + 1
			if nav.Index < 0 || next >= nav.Count {
				next = 0
			}
			e.menuNavScrollPending = true
			nav.OnIndex(next)
		})
		c.OnWindowShortcut(0, ui.KeyUp, func() {
			prev := nav.Index - 1
			if prev < 0 || prev >= nav.Count {
				prev = nav.Count - 1
			}
			e.menuNavScrollPending = true
			nav.OnIndex(prev)
		})
	}
	if nav.Count > 0 && nav.Index >= 0 && nav.Index < nav.Count && nav.OnSelect != nil {
		idx := nav.Index
		c.OnWindowShortcut(0, ui.KeyEnter, func() { nav.OnSelect(idx) })
	}
	if nav.OnClose != nil {
		c.OnWindowShortcut(0, ui.KeyEscape, nav.OnClose)
	}
	if nav.Count > 0 && nav.Index >= 0 && nav.Index < nav.Count && nav.OnSubmenu != nil {
		idx := nav.Index
		c.OnWindowShortcut(0, ui.KeyRight, func() { nav.OnSubmenu(idx) })
	}
	if nav.OnParentMenu != nil {
		c.OnWindowShortcut(0, ui.KeyLeft, nav.OnParentMenu)
	}
}

func (e *BlockEditor) popoverBounds(c *ui.Context, props contracts.BlockEditorProps) (winW, winH, minTop, availRight float32) {
	winW, winH = c.Size()
	if winW <= 0 {
		winW = 1000
	}
	if winH <= 0 {
		winH = 700
	}
	minTop = design.MenuEdge
	if !props.Compact {
		minTop = max(design.SurfaceHeaderBottom()+4, e.rootBounds.Y+4)
	}
	rightOverlay := max(float32(0), props.RightOverlayWidth)
	availRight = max(design.MenuEdge+120, winW-rightOverlay-design.MenuEdge)
	return winW, winH, minTop, availRight
}

func (e *BlockEditor) placePopover(c *ui.Context, anchor ui.Rect, align design.MenuAlign, menuW, estH, maxH float32) (left, top, fitH float32, above bool) {
	_, _, minTop, availRight := e.popoverBounds(c, e.lastProps)
	return placePopoverClamped(c, anchor, align, menuW, estH, maxH, minTop, availRight)
}

// placePopover computes window-clamped coordinates (left, top, fitH, above) for a floating
// popover anchored to anchorRect using Mote's design.Hang and design.MenuRoom rules.
func placePopover(c *ui.Context, anchor ui.Rect, align design.MenuAlign, menuW, estH, maxH float32) (left, top, fitH float32, above bool) {
	winW, _ := c.Size()
	if winW <= 0 {
		winW = 1000
	}
	return placePopoverClamped(c, anchor, align, menuW, estH, maxH, design.MenuEdge, winW-design.MenuEdge)
}

func placePopoverClamped(c *ui.Context, anchor ui.Rect, align design.MenuAlign, menuW, estH, maxH, minTop, availRight float32) (left, top, fitH float32, above bool) {
	winW, winH := c.Size()
	if winW <= 0 {
		winW = 1000
	}
	if winH <= 0 {
		winH = 700
	}
	effW := min(winW, availRight+design.MenuEdge)
	wantH := estH
	if maxH > 0 && (wantH <= 0 || wantH > maxH) {
		wantH = maxH
	}
	pos, isAbove := design.Hang(anchor, align, wantH, design.Size{W: effW, H: winH})
	var room float32
	if isAbove {
		room = max(0, pos.Y-minTop)
	} else {
		room = max(0, winH-design.MenuEdge-max(pos.Y, minTop))
	}
	menuGap := design.GeoOf().MenuGap
	belowRoom := max(0, winH-design.MenuEdge-max(anchor.Y+anchor.H+menuGap, minTop))
	aboveRoom := max(0, anchor.Y-menuGap-minTop)
	if isAbove && room < wantH && belowRoom > room {
		isAbove = false
		pos.Y = anchor.Y + anchor.H + menuGap
		room = belowRoom
	} else if !isAbove && room < wantH && aboveRoom > room {
		isAbove = true
		pos.Y = anchor.Y - menuGap
		room = aboveRoom
	}
	fitH = room
	if maxH > 0 && fitH > maxH {
		fitH = maxH
	}
	actualH := wantH
	if actualH <= 0 || actualH > fitH {
		actualH = fitH
	}

	left = pos.X
	if align == design.AlignEnd {
		left = pos.X - menuW
	}
	if left+menuW > availRight {
		left = availRight - menuW
	}
	if left < design.MenuEdge {
		left = design.MenuEdge
	}

	if isAbove {
		top = pos.Y - actualH
		if top < minTop {
			top = minTop
		}
	} else {
		top = max(minTop, pos.Y)
		if top+actualH > winH-design.MenuEdge {
			top = max(minTop, winH-actualH-design.MenuEdge)
		}
	}
	maxAvailH := max(design.MenuRowHMin, winH-top-design.MenuEdge)
	if fitH <= 0 || fitH > maxAvailH {
		fitH = maxAvailH
	}
	return left, top, fitH, isAbove
}

func (e *BlockEditor) markTypingHideHandles() {
	e.typingHideHandles = true
	e.hidePtrRecorded = false
}

func (e *BlockEditor) ensureFrameRTThemes() {
	dark := theme.Dark()
	textCol := theme.Text()
	todoCol := theme.TodoDone()
	if e.frameRTThemeNormal != nil &&
		e.frameRTThemeDark == dark &&
		e.frameRTThemeText == textCol &&
		e.frameRTThemeTodoCol == todoCol {
		return
	}
	base := richtext.Theme{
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
	normal := base
	todo := base
	todo.Text = todoCol
	e.frameRTThemeNormal = &normal
	e.frameRTThemeTodoDone = &todo
	e.frameRTThemeDark = dark
	e.frameRTThemeText = textCol
	e.frameRTThemeTodoCol = todoCol
}

const (
	maxCachedRichStates = 96
	maxCachedCodeStates = 32
)

type blockStateLRUItem struct {
	id        string
	lastFrame uint64
}

func (e *BlockEditor) collectProtectedStateIDs() map[string]struct{} {
	prot := make(map[string]struct{}, 16+len(e.selectedBlockIDs))
	add := func(id string) {
		if id != "" {
			prot[id] = struct{}{}
		}
	}
	add(e.focusedBlockID)
	add(e.requestFocusBlockID)
	add(e.selectedBlockID)
	add(e.requestSelectFocusID)
	add(e.lastSelectedFocusedID)
	add(e.multiSelAnchorID)
	add(e.multiSelHeadID)
	add(e.mouseSel.anchorUnitID)
	add(e.mouseSel.pressBlockID)
	add(e.scrollTargetBlockID)
	add(e.scrollTargetSettleID)
	add(e.scrollNearestBlockID)
	add(e.pulseBlockID)
	add(e.draggingBlockID)
	add(e.pressedHandleBlockID)
	add(e.lastDropTargetID)
	add(e.blockMenuID)
	add(e.calloutMenuID)
	add(e.codeLangMenuID)
	add(e.tableMenuID)
	add(e.mathEditBlockID)
	add(e.inlineMathEditBlockID)
	add(e.linkInputBlock)
	add(e.hoverPreviewBlockID)
	add(e.focusedCaptionBlockID)
	add(e.captionOrigBlockID)
	if e.slashMenu.open {
		add(e.slashMenu.blockID)
	}
	if e.linkMenu.open {
		add(e.linkMenu.blockID)
	}
	if e.collectionPicker.open {
		add(e.collectionPicker.blockID)
		add(e.collectionPicker.replaceBlockID)
	}
	if e.embedPicker.open {
		add(e.embedPicker.blockID)
		add(e.embedPicker.replaceBlockID)
	}
	for id, sel := range e.selectedBlockIDs {
		if sel {
			add(id)
		}
	}
	e.pinActiveCommentAnchors(add)
	return prot
}

func (e *BlockEditor) evictBlockStatesLRU() {
	if len(e.richStates) <= maxCachedRichStates && len(e.codeStates) <= maxCachedCodeStates {
		return
	}
	prot := e.collectProtectedStateIDs()
	if excess := len(e.richStates) - maxCachedRichStates; excess > 0 {
		candidates := make([]blockStateLRUItem, 0, len(e.richStates))
		for id, st := range e.richStates {
			if st == nil {
				delete(e.richStates, id)
				excess--
				continue
			}
			if e.frameSeq > 0 && st.lastUsedFrame == e.frameSeq {
				continue
			}
			if _, ok := prot[id]; ok {
				continue
			}
			if _, dirty := e.dirtyRichIDs[id]; dirty {
				continue
			}
			if st.doc != nil {
				if st.doc.Version() != st.syncedVer {
					continue
				}
				if a, z := st.doc.Selection(); a != z {
					continue
				}
			}
			candidates = append(candidates, blockStateLRUItem{id: id, lastFrame: st.lastUsedFrame})
		}
		if excess > 0 && len(candidates) > 0 {
			slices.SortFunc(candidates, func(a, b blockStateLRUItem) int {
				if c := cmp.Compare(a.lastFrame, b.lastFrame); c != 0 {
					return c
				}
				return cmp.Compare(a.id, b.id)
			})
			evictN := min(excess, len(candidates))
			for i := 0; i < evictN; i++ {
				id := candidates[i].id
				if st := e.richStates[id]; st != nil && st.doc != nil && st.estW > 0 && st.estFontSize > 0 {
					if h, hasH := st.doc.ContentHeight(); hasH && h > 0 {
						if e.restoredRichHeights == nil {
							e.restoredRichHeights = make(map[string]cachedRichHeight, 32)
						}
						e.restoredRichHeights[id] = cachedRichHeight{h: h, w: st.estW, fontSize: st.estFontSize}
					}
				}
				delete(e.richStates, id)
			}
		}
	}
	if excess := len(e.codeStates) - maxCachedCodeStates; excess > 0 {
		candidates := make([]blockStateLRUItem, 0, len(e.codeStates))
		for id, cs := range e.codeStates {
			if cs == nil {
				delete(e.codeStates, id)
				excess--
				continue
			}
			if e.frameSeq > 0 && cs.lastUsedFrame == e.frameSeq {
				continue
			}
			if _, ok := prot[id]; ok {
				continue
			}
			if _, dirty := e.dirtyCodeIDs[id]; dirty {
				continue
			}
			if cs.mermaidPendingSrc != cs.mermaidPreviewSrc {
				continue
			}
			if cs.edState != nil {
				if cs.edState.Buffer != nil && cs.edState.Buffer.Version() != cs.lastBufVer {
					continue
				}
				if !cs.edState.Selection().Empty() {
					continue
				}
			}
			candidates = append(candidates, blockStateLRUItem{id: id, lastFrame: cs.lastUsedFrame})
		}
		if excess > 0 && len(candidates) > 0 {
			slices.SortFunc(candidates, func(a, b blockStateLRUItem) int {
				if c := cmp.Compare(a.lastFrame, b.lastFrame); c != 0 {
					return c
				}
				return cmp.Compare(a.id, b.id)
			})
			evictN := min(excess, len(candidates))
			for i := 0; i < evictN; i++ {
				delete(e.codeStates, candidates[i].id)
			}
		}
	}
}

// heightFenwick stores 1-indexed prefix sums of slot spans (height + gap) in float64 to avoid
// cumulative rounding drift across O(log N) incremental height updates.
type heightFenwick struct {
	n      int
	gap    float32
	hasNil bool
	values []float64
	tree   []float64
}

func (f *heightFenwick) build(n int, gap float32, hasNil bool, spanAt func(i int) float64) {
	f.n = n
	f.gap = gap
	f.hasNil = hasNil
	if cap(f.values) < n {
		f.values = make([]float64, n)
	} else {
		f.values = f.values[:n]
	}
	if cap(f.tree) < n+1 {
		f.tree = make([]float64, n+1)
	} else {
		f.tree = f.tree[:n+1]
		clear(f.tree)
	}
	for i := 0; i < n; i++ {
		v := spanAt(i)
		if v < 0 {
			v = 0
		}
		f.values[i] = v
	}
	for i := 1; i <= n; i++ {
		f.tree[i] += f.values[i-1]
		if j := i + (i & -i); j <= n {
			f.tree[j] += f.tree[i]
		}
	}
}

func (f *heightFenwick) set(idx int, span float64) {
	if idx < 0 || idx >= f.n {
		return
	}
	if span < 0 {
		span = 0
	}
	delta := span - f.values[idx]
	if delta == 0 {
		return
	}
	f.values[idx] = span
	for i := idx + 1; i <= f.n; i += i & -i {
		f.tree[i] += delta
	}
}

func (f *heightFenwick) prefixSum(count int) float64 {
	if count <= 0 {
		return 0
	}
	if count > f.n {
		count = f.n
	}
	var sum float64
	for i := count; i > 0; i -= i & -i {
		sum += f.tree[i]
	}
	return sum
}

func (f *heightFenwick) rangeSum(lo, hi int) float64 {
	if hi <= lo {
		return 0
	}
	s := f.prefixSum(hi) - f.prefixSum(lo)
	if s < 0 {
		return 0
	}
	return s
}

func (f *heightFenwick) firstPrefixAtLeast(target float64) int {
	if target <= 0 || f.n == 0 {
		return 0
	}
	threshold := target - 1e-6
	pos := 0
	var acc float64
	bit := 1
	for bit<<1 <= f.n {
		bit <<= 1
	}
	for ; bit > 0; bit >>= 1 {
		next := pos + bit
		if next <= f.n && acc+f.tree[next] < threshold {
			pos = next
			acc += f.tree[next]
		}
	}
	return pos
}

func (f *heightFenwick) lastPrefixAtMost(limit float64) int {
	if limit < 0 || f.n == 0 {
		return -1
	}
	threshold := limit + 1e-6
	pos := 0
	var acc float64
	bit := 1
	for bit<<1 <= f.n {
		bit <<= 1
	}
	for ; bit > 0; bit >>= 1 {
		next := pos + bit
		if next <= f.n && acc+f.tree[next] <= threshold {
			pos = next
			acc += f.tree[next]
		}
	}
	return pos
}

// visibleRange returns the inclusive [first, last] range satisfying
// curY + estH >= viewTop && curY <= viewBot (matching the linear virtualization loop).
func (f *heightFenwick) visibleRange(viewTop, viewBot float32) (first, last int) {
	if f.n == 0 || viewBot < 0 {
		return 0, -1
	}
	first = f.firstPrefixAtLeast(float64(viewTop) + float64(f.gap))
	if first >= f.n {
		return f.n, f.n - 1
	}
	last = f.lastPrefixAtMost(float64(viewBot))
	if last >= f.n {
		last = f.n - 1
	}
	return first, last
}

func (e *BlockEditor) ensureTopBIT(blocks []*BlockNode, gap float32) {
	n := len(blocks)
	var firstID, lastID string
	if n > 0 {
		if blocks[0] != nil {
			firstID = blocks[0].ID
		}
		if blocks[n-1] != nil {
			lastID = blocks[n-1].ID
		}
	}
	dw := e.topBITWidth - e.curPaperInnerW
	if dw < 0 {
		dw = -dw
	}
	if e.topBITValid &&
		e.topBITDoc == e.doc &&
		e.topBITStructVer == e.structureVersion &&
		e.topBITLen == n &&
		e.topBITGap == gap &&
		dw < 0.5 &&
		e.topBITMeasuredLen == len(e.topBlockHeights) &&
		e.topBITFirstID == firstID &&
		e.topBITLastID == lastID {
		return
	}
	hasNil := false
	e.topBIT.build(n, gap, false, func(i int) float64 {
		blk := blocks[i]
		if blk == nil {
			hasNil = true
			return 0
		}
		est := e.estimateTopLevelBlockHeight(blk)
		if est < 0 {
			est = 0
		}
		return float64(est) + float64(gap)
	})
	e.topBIT.hasNil = hasNil
	e.topBITValid = true
	e.topBITDoc = e.doc
	e.topBITStructVer = e.structureVersion
	e.topBITLen = n
	e.topBITGap = gap
	e.topBITWidth = e.curPaperInnerW
	e.topBITMeasuredLen = len(e.topBlockHeights)
	e.topBITFirstID = firstID
	e.topBITLastID = lastID
}

func (e *BlockEditor) updateTopBITHeight(idx int, blockID string, h float32) {
	if !e.topBITValid || e.doc == nil || e.topBITDoc != e.doc {
		return
	}
	if idx < 0 || idx >= len(e.doc.Blocks) || idx >= e.topBIT.n || e.doc.Blocks[idx] == nil || e.doc.Blocks[idx].ID != blockID {
		return
	}
	e.topBIT.set(idx, float64(h)+float64(e.topBITGap))
	e.topBITMeasuredLen = len(e.topBlockHeights)
}

func (e *BlockEditor) beginProgrammaticBlockJump(blockID string) {
	e.scrollTargetBlockID = blockID
	e.scrollTargetPrepositioned = false
	e.scrollTargetIsArrival = false
	e.scrollTargetMountWait = 0
	e.scrollTargetSettleID = ""
	e.scrollTargetSettleLeft = 0
	e.scrollLastGlideTargetY = 0
	e.scrollHadGlideTarget = false
	e.programmaticScrollActive = true
	e.programmaticScrollGrace = true
}

func (e *BlockEditor) estimateBlockCenterScrollY(blockID string, props contracts.BlockEditorProps) (targetY, estMaxY float32, ok bool) {
	if blockID == "" || e.doc == nil || len(e.doc.Blocks) == 0 {
		return 0, 0, false
	}
	loc, found := e.doc.FindBlock(blockID)
	if !found || loc == nil || loc.Block == nil {
		return 0, 0, false
	}
	viewH := e.frameViewportH
	if viewH <= 0 {
		viewH = 700
	}
	gap := float32(2)
	if props.Compact {
		gap = 1
	}

	var blockY, blockH float32
	var totalContentH float32
	hasBlockY := false

	// Prefer exact measured Y for non-virtualized documents when already laid out.
	if len(e.doc.Blocks) <= editorTopLevelVirtThreshold {
		if y, hasH := e.headingContentY[blockID]; hasH {
			blockY = y
			blockH = e.estimateTopLevelBlockHeight(loc.Block)
			hasBlockY = true
		} else if r, hasSel := e.selectableRects[blockID]; hasSel && (r.W > 0 || r.H > 0) {
			blockY = r.Y
			blockH = r.H
			hasBlockY = true
		}
		totalContentH = e.scroll.MaxY + viewH
	}

	if !hasBlockY {
		topIdx := loc.Index
		topBlk := loc.Block
		if loc.Parent != nil && len(loc.Ancestors) > 0 && loc.Ancestors[0] != nil {
			topBlk = loc.Ancestors[0]
			if ancLoc, okA := e.doc.FindBlock(topBlk.ID); okA && ancLoc.Parent == nil {
				topIdx = ancLoc.Index
			}
		}
		if topIdx < 0 || topIdx >= len(e.doc.Blocks) {
			return 0, 0, false
		}
		if len(e.doc.Blocks) > editorTopLevelVirtThreshold {
			e.ensureTopBIT(e.doc.Blocks, gap)
			if e.topBITValid && topIdx < e.topBIT.n {
				blockY = e.frameHeaderH + float32(e.topBIT.prefixSum(topIdx))
				blockH = max(float32(24), float32(e.topBIT.values[topIdx])-gap)
				totalContentH = e.frameHeaderH + float32(e.topBIT.prefixSum(len(e.doc.Blocks)))
				hasBlockY = true
			}
		}
		if !hasBlockY {
			curY := e.frameHeaderH
			for i, b := range e.doc.Blocks {
				if b == nil {
					continue
				}
				h := e.estimateTopLevelBlockHeight(b)
				if i == topIdx {
					blockY = curY
					blockH = h
					hasBlockY = true
				}
				curY += h + gap
			}
			totalContentH = curY
		}
		// If targeting a nested heading/block whose exact Y was already measured, prefer it
		// when it falls within the top-level ancestor's span.
		if loc.Parent != nil {
			if y, hasH := e.headingContentY[blockID]; hasH && y >= blockY && y <= blockY+blockH {
				blockY = y
				blockH = e.estimateTopLevelBlockHeight(loc.Block)
			}
		}
	}
	if !hasBlockY {
		return 0, 0, false
	}

	estMaxY = e.scroll.MaxY
	if estFromTotal := max(float32(0), totalContentH-viewH); estFromTotal > estMaxY {
		estMaxY = estFromTotal
	}
	targetY = max(float32(0), min(estMaxY, blockY+blockH/2-viewH/2))
	return targetY, estMaxY, true
}

// prepareLongJumpScroll teleports e.scroll.Y directly to the destination neighborhood on
// long-distance programmatic jumps (> 1.5 viewports) before sc.TrackScroll and block
// virtualization run. This avoids sweeping through thousands of pixels of intermediate
// code blocks, tables, and live HTML WebViews over 14 frames while preserving a crisp
// directional arrival glide into the target block.
func (e *BlockEditor) prepareLongJumpScroll(c *ui.Context, props contracts.BlockEditorProps) {
	if e.scrollTargetBlockID == "" || e.scrollTargetPrepositioned || props.Compact || e.doc == nil {
		return
	}
	viewH := e.frameViewportH
	if viewH <= 0 {
		if _, winH := c.Size(); winH > 0 {
			viewH = winH
		} else {
			viewH = 700
		}
	}
	estTargetY, estMaxY, ok := e.estimateBlockCenterScrollY(e.scrollTargetBlockID, props)
	if !ok {
		return
	}
	dist := estTargetY - e.scroll.Y
	absDist := dist
	if absDist < 0 {
		absDist = -absDist
	}
	longJumpThreshold := max(float32(1200), viewH*1.5)
	if absDist <= longJumpThreshold {
		return
	}

	preY := estTargetY
	if c != nil && !c.Preferences().ReduceMotion && !c.Instant() {
		const arrivalOffset float32 = 88
		if dist > 0 {
			preY = max(float32(0), estTargetY-arrivalOffset)
		} else {
			preY = min(estMaxY, estTargetY+arrivalOffset)
		}
	}
	preY = max(float32(0), min(estMaxY, preY))
	e.scroll.Y = preY
	e.prevFrameScrollY = preY
	e.lastHoverScrollY = preY
	e.scrollJumpFrame = true
	e.scrollJumpGrace = false
	e.programmaticScrollActive = true
	e.programmaticScrollGrace = true
	e.scrollTargetPrepositioned = true
	e.scrollTargetIsArrival = true
}

func (e *BlockEditor) applyScrollTargetForBlock(c *ui.Context, blockID string, row ui.Element, rowBounds ui.Rect) {
	isPrimary := e.scrollTargetBlockID == blockID
	isSettle := e.scrollTargetSettleID == blockID
	if !isPrimary && !isSettle {
		return
	}

	instant := c == nil || c.Preferences().ReduceMotion || c.Instant()
	hasOrigin := e.outerContentOrigin.W > 0 || e.outerContentOrigin.H > 0
	if rowBounds.H <= 0 || !hasOrigin {
		if !isPrimary {
			return
		}
		// Newly mounted block (cold virtualization or freshly expanded toggle): let this frame
		// lay out rowBounds so the next frame launches an exact e.scroll.ScrollTo glide.
		if instant {
			row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollCenter})
			e.scrollTargetBlockID = ""
			if e.scrollTargetPrepositioned {
				e.scrollTargetSettleID = blockID
				e.scrollTargetSettleLeft = 1
			}
			e.needsMeasureSettle = true
			return
		}
		e.scrollTargetMountWait++
		if e.scrollTargetMountWait >= 2 {
			// Fallback if bounds still unavailable after 2 frames.
			row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollCenter})
			e.scrollTargetBlockID = ""
			e.scrollTargetMountWait = 0
		}
		e.needsMeasureSettle = true
		return
	}

	viewH := e.frameViewportH
	if viewH <= 0 {
		viewH = 700
	}
	contentY := rowBounds.Y - e.outerContentOrigin.Y
	maxY := e.scroll.MaxY
	if neededMax := contentY + rowBounds.H - viewH; neededMax > maxY {
		maxY = neededMax
	}
	exactTargetY := max(float32(0), min(maxY, contentY+rowBounds.H/2-viewH/2))
	anim := design.AnimSmoothScroll
	if e.scrollTargetIsArrival {
		anim = ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut}
	}

	if isPrimary {
		e.scrollTargetBlockID = ""
		e.scrollTargetMountWait = 0
		if instant {
			if delta := exactTargetY - e.scroll.Y; delta >= 0.5 || delta <= -0.5 {
				e.scroll.Y = exactTargetY
				e.prevFrameScrollY = exactTargetY
				e.lastHoverScrollY = exactTargetY
				e.needsMeasureSettle = true
			}
			if e.scrollTargetPrepositioned {
				e.scrollTargetSettleID = blockID
				e.scrollTargetSettleLeft = 1
			}
			return
		}
		delta := exactTargetY - e.scroll.Y
		if delta >= 1 || delta <= -1 {
			// Use ScrollState.ScrollTo (not ScrollIntoView's wheelGlide) so e.scroll.Scrolling()
			// accurately reports true for the entire glide and commitScrollAnchor never aborts it.
			e.scroll.ScrollTo(0, exactTargetY, anim)
			e.scrollLastGlideTargetY = exactTargetY
			e.scrollHadGlideTarget = true
			e.scrollTargetSettleID = blockID
			e.scrollTargetSettleLeft = 3
			e.programmaticScrollActive = true
			e.programmaticScrollGrace = true
			e.needsMeasureSettle = true
		}
		return
	}

	// Post-mount settle refinement: if cold neighbors right above the destination heading refine
	// their measured height on frame 1-3 while our ScrollTo glide is still in flight, smoothly
	// retarget ScrollTo so the heading lands dead-center without fighting manual wheel scrolls.
	if instant {
		e.scrollTargetSettleID = ""
		e.scrollTargetSettleLeft = 0
		if delta := exactTargetY - e.scroll.Y; delta >= 1 || delta <= -1 {
			e.scroll.Y = exactTargetY
			e.prevFrameScrollY = exactTargetY
			e.lastHoverScrollY = exactTargetY
			e.needsMeasureSettle = true
		}
		return
	}
	if !e.scroll.Scrolling() {
		e.scrollTargetSettleID = ""
		e.scrollTargetSettleLeft = 0
		return
	}
	if e.scrollTargetSettleLeft <= 0 {
		e.scrollTargetSettleID = ""
		return
	}
	e.scrollTargetSettleLeft--
	if drift := exactTargetY - e.scrollLastGlideTargetY; drift >= 4 || drift <= -4 {
		e.scroll.ScrollTo(0, exactTargetY, anim)
		e.scrollLastGlideTargetY = exactTargetY
		e.needsMeasureSettle = true
	}
}

func (e *BlockEditor) syncProgrammaticScrollAfterTrack() {
	if !e.programmaticScrollActive {
		return
	}
	if e.scrollTargetBlockID != "" || e.scrollNearestBlockID != "" {
		e.programmaticScrollGrace = true
		return
	}
	if e.scroll.Scrolling() {
		e.programmaticScrollGrace = false
		return
	}
	if e.programmaticScrollGrace {
		e.programmaticScrollGrace = false
		return
	}
	e.programmaticScrollActive = false
	e.scrollTargetSettleID = ""
	e.scrollTargetSettleLeft = 0
	e.scrollTargetPrepositioned = false
	e.scrollTargetIsArrival = false
	e.scrollHadGlideTarget = false
	// Latch syncActiveHeading at the landed scroll position so a centered/bottom-clamped
	// Outline heading stays calmly highlighted (zero spurious Outline color-transition repaint)
	// until the user scrolls or edits.
	e.latchActiveHeadingAtCurrentScroll()
}

func (e *BlockEditor) updateScrollAnchorTracking() {
	if e.scrollTargetBlockID != "" || e.scrollNearestBlockID != "" {
		e.programmaticScrollActive = true
		e.programmaticScrollGrace = true
	} else if e.programmaticScrollActive {
		if e.scroll.Scrolling() || e.programmaticScrollGrace {
			// Keep programmaticScrollActive armed until syncProgrammaticScrollAfterTrack()
			// observes TrackScroll's glide completion (or a direct non-Render test calls
			// updateScrollAnchorTracking twice).
			if !e.scroll.Scrolling() {
				e.programmaticScrollGrace = false
			}
		} else {
			e.programmaticScrollActive = false
			e.scrollTargetSettleID = ""
			e.scrollTargetSettleLeft = 0
			e.scrollTargetPrepositioned = false
			e.scrollTargetIsArrival = false
			e.scrollHadGlideTarget = false
		}
	}
	if e.scrollJumpFrame {
		e.scrollJumpFrame = false
		e.scrollJumpGrace = true
	} else {
		e.scrollJumpGrace = false
	}
	if e.hasPrevFrameScrollY {
		jump := e.scroll.Y - e.prevFrameScrollY
		if jump < 0 {
			jump = -jump
		}
		if jump > max(float32(600), e.frameViewportH) {
			e.scrollJumpFrame = true
			e.scrollJumpGrace = false
		}
	}
	e.prevFrameScrollY = e.scroll.Y
	e.hasPrevFrameScrollY = true
	e.frameScrollAnchorDelta = 0
}

func (e *BlockEditor) canAnchorScroll() bool {
	return !e.programmaticScrollActive &&
		e.scrollTargetBlockID == "" &&
		e.scrollNearestBlockID == "" &&
		!e.topWidthChangedThisFrame &&
		e.scroll.Y > 0
}

func (e *BlockEditor) setTopBlockKnownHeight(blockID string, h float32) {
	if e.hasCurTopBlock && blockID != "" && e.curTopBlockID == blockID && h > 0 {
		e.curTopBlockKnownH = h
	}
}

func (e *BlockEditor) computeTopBlockAnchorTop(fallbackTop float32, rowBounds ui.Rect) float32 {
	if rowBounds.H > 0 && (e.outerContentOrigin.W > 0 || e.outerContentOrigin.H > 0) {
		return rowBounds.Y - e.outerContentOrigin.Y
	}
	return fallbackTop
}

func (e *BlockEditor) isTopBlockContainer(idx int, blockID string) bool {
	if e.doc == nil || idx < 0 || idx >= len(e.doc.Blocks) {
		return false
	}
	blk := e.doc.Blocks[idx]
	return blk != nil && blk.ID == blockID && len(blk.Children) > 0
}

func (e *BlockEditor) shouldAnchorTopBlock(blockID string, isContainer bool, blockTop, oldH float32) bool {
	if oldH <= 0 || blockID == "" || blockID == e.focusedBlockID || blockID == e.focusedTopBlockID || !e.canAnchorScroll() {
		return false
	}
	if isContainer {
		// A container spanning across scroll.Y (e.g. a tall list, toggle, or table) can change
		// height because descendants below the viewport mounted; only anchor once strictly above.
		return blockTop+oldH <= e.scroll.Y+0.5
	}
	return blockTop < e.scroll.Y
}

func (e *BlockEditor) accumulateScrollAnchorDelta(blockID string, isContainer bool, blockTop, oldH, delta float32) {
	if !e.shouldAnchorTopBlock(blockID, isContainer, blockTop, oldH) {
		return
	}
	if delta >= 0.5 || delta <= -0.5 {
		e.frameScrollAnchorDelta += delta
	}
}

func (e *BlockEditor) commitScrollAnchor() {
	delta := e.frameScrollAnchorDelta
	e.frameScrollAnchorDelta = 0
	if delta == 0 || !e.canAnchorScroll() {
		return
	}
	nextY := max(float32(0), e.scroll.Y+delta)
	if nextY != e.scroll.Y {
		e.scroll.Y = nextY
		e.prevFrameScrollY = nextY
		e.lastHoverScrollY = nextY
		e.needsMeasureSettle = true
	}
}

func (e *BlockEditor) recordTopBlockHeight(blockID string, h float32) {
	if blockID == "" || h <= 0 {
		return
	}
	if e.topBlockHeights == nil {
		e.topBlockHeights = make(map[string]float32, 64)
	}
	e.topBlockHeights[blockID] = h
	if e.topBITValid && e.doc != nil && e.topBITDoc == e.doc {
		if loc, ok := e.doc.FindBlock(blockID); ok && loc.Parent == nil {
			e.updateTopBITHeight(loc.Index, blockID, h)
		} else {
			e.topBITMeasuredLen = len(e.topBlockHeights)
		}
	}
}

func (e *BlockEditor) recordTopBlockHeightAt(idx int, blockID string, blockTop, estBefore, newH float32) {
	if blockID == "" || newH <= 0 {
		return
	}
	oldH, hadPrev := e.topBlockHeights[blockID]
	if !hadPrev || oldH <= 0 {
		oldH = estBefore
	}
	if e.topBlockHeights == nil {
		e.topBlockHeights = make(map[string]float32, 64)
	}
	e.topBlockHeights[blockID] = newH
	e.updateTopBITHeight(idx, blockID, newH)
	if !hadPrev && (e.scrollJumpFrame || e.scrollJumpGrace) {
		return
	}
	e.accumulateScrollAnchorDelta(blockID, e.isTopBlockContainer(idx, blockID), blockTop, oldH, newH-oldH)
}

// applyTopBlockKnownHeight applies a deterministic current-frame height reported by a top-level
// block so scroll anchoring updates e.scroll.Y in the same frame layout runs (avoiding a 1-frame
// displaced flash while waiting for lagged row.Bounds()). Comparing successive knownH values when
// prevRowH > 0 prevents feedback drift if wrapper geometry differs slightly from knownH.
func (e *BlockEditor) applyTopBlockKnownHeight(
	idx int,
	blockID string,
	isContainer bool,
	blockTop, estBefore, prevRowH, knownH float32,
	persistMeasured, enteringLiveHeavy bool,
) {
	if blockID == "" {
		return
	}
	if knownH <= 0 {
		delete(e.topBlockKnownHeights, blockID)
		if prevRowH <= 0 && e.shouldAnchorTopBlock(blockID, isContainer, blockTop, estBefore) {
			e.needsMeasureSettle = true
		}
		return
	}
	if e.topBlockKnownHeights == nil {
		e.topBlockKnownHeights = make(map[string]float32, 64)
	}
	if prevRowH <= 0 {
		oldH, hadPrev := e.topBlockHeights[blockID]
		if !hadPrev || oldH <= 0 {
			oldH = estBefore
		}
		e.topBlockKnownHeights[blockID] = knownH
		if persistMeasured {
			if e.topBlockHeights == nil {
				e.topBlockHeights = make(map[string]float32, 64)
			}
			e.topBlockHeights[blockID] = knownH
		}
		e.updateTopBITHeight(idx, blockID, knownH)
		if !e.scrollJumpFrame {
			e.accumulateScrollAnchorDelta(blockID, isContainer, blockTop, oldH, knownH-oldH)
		}
		return
	}
	prevKnown, hasPrevKnown := e.topBlockKnownHeights[blockID]
	e.topBlockKnownHeights[blockID] = knownH
	if !hasPrevKnown {
		if !enteringLiveHeavy {
			return
		}
		prevKnown = prevRowH
	}
	delta := knownH - prevKnown
	if delta < 0.5 && delta > -0.5 {
		return
	}
	baseH := prevRowH
	if recorded, ok := e.topBlockHeights[blockID]; ok && recorded > 0 {
		baseH = recorded
	}
	nextH := max(float32(1), baseH+delta)
	if persistMeasured {
		if e.topBlockHeights == nil {
			e.topBlockHeights = make(map[string]float32, 64)
		}
		e.topBlockHeights[blockID] = nextH
		e.updateTopBITHeight(idx, blockID, nextH)
	}
	e.accumulateScrollAnchorDelta(blockID, isContainer, blockTop, baseH, delta)
}

func (e *BlockEditor) recordToggleChildHeight(blockID string, h float32) {
	if blockID == "" || h <= 0 {
		return
	}
	if e.toggleChildHeights == nil {
		e.toggleChildHeights = make(map[string]float32, 64)
	}
	e.toggleChildHeights[blockID] = h
}

func (e *BlockEditor) recordEmbedInnerHeight(blockID string, h float32) {
	if blockID == "" || h <= 0 {
		return
	}
	if e.embedInnerHeights == nil {
		e.embedInnerHeights = make(map[string]float32, 16)
	}
	e.embedInnerHeights[blockID] = h
}

const maxCachedNoteHeightEntries = 32

type noteHeightCacheKey struct {
	noteID      string
	contentHash uint64
	contentLen  int
}

type cachedRichHeight struct {
	h        float32
	w        float32
	fontSize float32
}

type cachedNoteHeights struct {
	lastUsed   uint64
	top        map[int]float32
	embedInner map[int]float32
	listItem   map[int]float32
	tableRow   map[int]float32
	rich       map[int]cachedRichHeight
}

func hashNoteJSONBytes(raw json.RawMessage) (uint64, int) {
	trimmed := bytes.TrimSpace(raw)
	h := fnv.New64a()
	_, _ = h.Write(trimmed)
	return h.Sum64(), len(trimmed)
}

func walkBlocksDFS(list []*BlockNode, visit func(ord int, blk *BlockNode)) int {
	ord := 0
	var walk func(nodes []*BlockNode)
	walk = func(nodes []*BlockNode) {
		for _, blk := range nodes {
			if blk == nil {
				continue
			}
			visit(ord, blk)
			ord++
			if len(blk.Children) > 0 {
				walk(blk.Children)
			}
		}
	}
	walk(list)
	return ord
}

// saveCurrentNoteHeights snapshots measured block heights indexed by deterministic DFS ordinal
// so reopening a recently visited note restores exact heights even when transient blk.IDs rotate.
func (e *BlockEditor) saveCurrentNoteHeights() {
	if e.doc == nil || e.lastDecodedNoteID == "" || e.lastDecodedNoteID != e.noteID || e.hasPendingBufferEdits() {
		return
	}
	var contentHash uint64
	var contentLen int
	if e.docVersion == e.lastDecodedDocVer && !e.dirtySinceEncode {
		contentHash = e.lastDecodedHash
		contentLen = e.lastDecodedLen
	} else if e.docVersion == e.lastEncodedDocVer && len(e.lastEncodedJSON) > 0 {
		contentHash, contentLen = hashNoteJSONBytes(e.lastEncodedJSON)
	} else {
		return
	}
	if len(e.topBlockHeights) == 0 && len(e.embedInnerHeights) == 0 && len(e.listItemHeights) == 0 && len(e.tableRowHeights) == 0 && len(e.richStates) == 0 {
		return
	}
	entry := &cachedNoteHeights{}
	walkBlocksDFS(e.doc.Blocks, func(ord int, blk *BlockNode) {
		if h, ok := e.topBlockHeights[blk.ID]; ok && h > 0 {
			if entry.top == nil {
				entry.top = make(map[int]float32, len(e.topBlockHeights))
			}
			entry.top[ord] = h
		}
		if h, ok := e.embedInnerHeights[blk.ID]; ok && h > 0 {
			if entry.embedInner == nil {
				entry.embedInner = make(map[int]float32, len(e.embedInnerHeights))
			}
			entry.embedInner[ord] = h
		}
		if h, ok := e.listItemHeights[blk.ID]; ok && h > 0 {
			if entry.listItem == nil {
				entry.listItem = make(map[int]float32, len(e.listItemHeights))
			}
			entry.listItem[ord] = h
		}
		if h, ok := e.tableRowHeights[blk.ID]; ok && h > 0 {
			if entry.tableRow == nil {
				entry.tableRow = make(map[int]float32, len(e.tableRowHeights))
			}
			entry.tableRow[ord] = h
		}
		if st, ok := e.richStates[blk.ID]; ok && st != nil && st.doc != nil && st.estW > 0 && st.estFontSize > 0 {
			if h, hasH := st.doc.ContentHeight(); hasH && h > 0 {
				if entry.rich == nil {
					entry.rich = make(map[int]cachedRichHeight, len(e.richStates))
				}
				entry.rich[ord] = cachedRichHeight{h: h, w: st.estW, fontSize: st.estFontSize}
			}
		} else if rh, ok := e.restoredRichHeights[blk.ID]; ok && rh.h > 0 {
			if entry.rich == nil {
				entry.rich = make(map[int]cachedRichHeight, len(e.restoredRichHeights))
			}
			entry.rich[ord] = rh
		}
	})
	if len(entry.top) == 0 && len(entry.embedInner) == 0 && len(entry.listItem) == 0 && len(entry.tableRow) == 0 && len(entry.rich) == 0 {
		return
	}
	if e.noteHeightCache == nil {
		e.noteHeightCache = make(map[noteHeightCacheKey]*cachedNoteHeights, 8)
	}
	key := noteHeightCacheKey{
		noteID:      e.lastDecodedNoteID,
		contentHash: contentHash,
		contentLen:  contentLen,
	}
	e.noteHeightCacheSeq++
	entry.lastUsed = e.noteHeightCacheSeq
	e.noteHeightCache[key] = entry
	for len(e.noteHeightCache) > maxCachedNoteHeightEntries {
		var oldestKey noteHeightCacheKey
		var oldestSeq uint64 = ^uint64(0)
		found := false
		for k, v := range e.noteHeightCache {
			if k == key {
				continue
			}
			seq := uint64(0)
			if v != nil {
				seq = v.lastUsed
			}
			if !found || seq < oldestSeq {
				oldestKey = k
				oldestSeq = seq
				found = true
			}
		}
		if !found {
			break
		}
		delete(e.noteHeightCache, oldestKey)
	}
}

func (e *BlockEditor) restoreCachedNoteHeights(noteID string, contentHash uint64, contentLen int) {
	if e.doc == nil || noteID == "" || len(e.noteHeightCache) == 0 {
		return
	}
	key := noteHeightCacheKey{noteID: noteID, contentHash: contentHash, contentLen: contentLen}
	entry, ok := e.noteHeightCache[key]
	if !ok || entry == nil {
		return
	}
	e.noteHeightCacheSeq++
	entry.lastUsed = e.noteHeightCacheSeq
	e.topBITValid = false
	walkBlocksDFS(e.doc.Blocks, func(ord int, blk *BlockNode) {
		if h, has := entry.top[ord]; has && h > 0 {
			if e.topBlockHeights == nil {
				e.topBlockHeights = make(map[string]float32, len(entry.top))
			}
			e.topBlockHeights[blk.ID] = h
		}
		if h, has := entry.embedInner[ord]; has && h > 0 {
			if e.embedInnerHeights == nil {
				e.embedInnerHeights = make(map[string]float32, len(entry.embedInner))
			}
			e.embedInnerHeights[blk.ID] = h
		}
		if h, has := entry.listItem[ord]; has && h > 0 {
			if e.listItemHeights == nil {
				e.listItemHeights = make(map[string]float32, len(entry.listItem))
			}
			e.listItemHeights[blk.ID] = h
		}
		if h, has := entry.tableRow[ord]; has && h > 0 {
			if e.tableRowHeights == nil {
				e.tableRowHeights = make(map[string]float32, len(entry.tableRow))
			}
			e.tableRowHeights[blk.ID] = h
		}
		if rh, has := entry.rich[ord]; has && rh.h > 0 {
			if e.restoredRichHeights == nil {
				e.restoredRichHeights = make(map[string]cachedRichHeight, len(entry.rich))
			}
			e.restoredRichHeights[blk.ID] = rh
		}
	})
}

func (e *BlockEditor) recordListItemHeight(itemID string, h float32) {
	if itemID == "" || h <= 0 {
		return
	}
	if e.listItemHeights == nil {
		e.listItemHeights = make(map[string]float32, 64)
	}
	e.listItemHeights[itemID] = h
}

func (e *BlockEditor) recordTableRowHeight(rowID string, h float32) {
	if rowID == "" || h <= 0 {
		return
	}
	if e.tableRowHeights == nil {
		e.tableRowHeights = make(map[string]float32, 64)
	}
	e.tableRowHeights[rowID] = h
}

func (e *BlockEditor) acquireBlockSlice(src []*BlockNode) []*BlockNode {
	var buf []*BlockNode
	if n := len(e.listScratch); n > 0 {
		buf = e.listScratch[n-1]
		e.listScratch[n-1] = nil
		e.listScratch = e.listScratch[:n-1]
	}
	return append(buf[:0], src...)
}

func (e *BlockEditor) releaseBlockSlice(buf []*BlockNode) {
	clear(buf)
	if cap(buf) <= 4096 && len(e.listScratch) < 16 {
		e.listScratch = append(e.listScratch, buf[:0])
	}
}

func (e *BlockEditor) isBlockBufferDirty(id string) bool {
	if id == "" {
		return false
	}
	if st := e.richStates[id]; st != nil && st.doc != nil && st.doc.Version() != st.syncedVer {
		return true
	}
	if cs := e.codeStates[id]; cs != nil && cs.edState != nil && cs.edState.Buffer != nil && cs.edState.Buffer.Version() != cs.lastBufVer {
		return true
	}
	return false
}

func isBufferMutatingInput(kind ui.InputKind) bool {
	return kind == ui.InputKeyDown || kind == ui.InputText || kind == ui.InputCompose || kind == ui.InputCommand
}

func (e *BlockEditor) markRichBlockDirty(id string) {
	if id == "" {
		return
	}
	if e.dirtyRichIDs == nil {
		e.dirtyRichIDs = make(map[string]struct{}, 4)
	}
	e.dirtyRichIDs[id] = struct{}{}
}

func (e *BlockEditor) markCodeBlockDirty(id string) {
	if id == "" {
		return
	}
	if e.dirtyCodeIDs == nil {
		e.dirtyCodeIDs = make(map[string]struct{}, 4)
	}
	e.dirtyCodeIDs[id] = struct{}{}
}

func (e *BlockEditor) recordIfBlockBufferDirty(id string) {
	if id == "" {
		return
	}
	if st := e.richStates[id]; st != nil && st.doc != nil && st.doc.Version() != st.syncedVer {
		e.markRichBlockDirty(id)
	}
	if cs := e.codeStates[id]; cs != nil && cs.edState != nil && cs.edState.Buffer != nil && cs.edState.Buffer.Version() != cs.lastBufVer {
		e.markCodeBlockDirty(id)
	}
}

func (e *BlockEditor) hasPendingBufferEdits() bool {
	if e.isBlockBufferDirty(e.focusedBlockID) || e.isBlockBufferDirty(e.requestFocusBlockID) {
		return true
	}
	for id := range e.dirtyRichIDs {
		if e.isBlockBufferDirty(id) {
			return true
		}
	}
	for id := range e.dirtyCodeIDs {
		if e.isBlockBufferDirty(id) {
			return true
		}
	}
	if len(e.richStates)+len(e.codeStates) <= 16 {
		for _, st := range e.richStates {
			if st != nil && st.doc != nil && st.doc.Version() != st.syncedVer {
				return true
			}
		}
		for _, cs := range e.codeStates {
			if cs != nil && cs.edState != nil && cs.edState.Buffer != nil && cs.edState.Buffer.Version() != cs.lastBufVer {
				return true
			}
		}
	}
	return false
}

func isHeadingTextBlockType(t string) bool {
	return t == "heading" || t == "toggleHeadingSummary" || t == "toggleHeading"
}

// --- Internal Mutation & File Upload Helpers ---

func (e *BlockEditor) cowForkBlock(blockID string) (*DocumentAST, *BlockNode, int64) {
	return e.history.cowSnapshotForBlockEdit(e.doc, blockID)
}

func (e *BlockEditor) ensureBlockWritable(blockID string) *BlockNode {
	return e.history.ensureBlockWritableInLive(e.doc, blockID)
}

func (e *BlockEditor) expandAncestorsOf(blockID string) bool {
	if e.doc == nil {
		return false
	}
	loc, ok := e.doc.FindBlock(blockID)
	if !ok {
		return false
	}
	changed := false
	for _, anc := range loc.Ancestors {
		if (anc.Type == "toggleHeading" || anc.Type == "toggleBlock") && !anc.IsToggleOpen() {
			e.ensureBlockWritable(anc.ID)
			anc.SetToggleOpen(true)
			changed = true
		}
	}
	return changed
}

// snapshotBeforeArbitraryMutation returns an immutable snapshot of e.doc and detaches any
// CoW-shared references held in e.history so subsequent in-place mutations via arbitrary closures
// (including captured *BlockNode pointers) cannot alias or corrupt stored history snapshots.
func (e *BlockEditor) snapshotBeforeArbitraryMutation() *DocumentAST {
	return e.history.detachFromLive(e.doc)
}

func (e *BlockEditor) mutateBlockSingle(props contracts.BlockEditorProps, blockID string, bumpHeading, bumpComment bool, fn func(blk *BlockNode) bool) bool {
	if props.ReadOnly || e.doc == nil || blockID == "" {
		return false
	}
	flushed := e.flushPendingEditsToHistory(false)
	before, w, delta := e.cowForkBlock(blockID)
	if before == nil || w == nil {
		if flushed {
			e.emitChangeWithFlags(props, false, false)
		}
		return false
	}
	beforeFocus := e.focusedBlockID
	beforeSel := e.selectedBlockID
	beforeA, beforeZ := e.activeFocusSelection()
	if !fn(w) {
		if flushed {
			e.emitChangeWithFlags(props, false, false)
		}
		return false
	}
	delta += estimateBlockShallowBytes(w)
	if beforeFocus == "" && beforeSel == "" {
		beforeFocus = e.focusedBlockID
		beforeSel = e.selectedBlockID
	}
	e.history.PushWithSelectionOwnedBytes(before, beforeFocus, beforeSel, beforeA, beforeZ, "", e.now(), delta)
	e.emitChangeWithFlags(props, bumpHeading, bumpComment)
	e.invalidate()
	return true
}

func (e *BlockEditor) mutateBlockCoalesced(props contracts.BlockEditorProps, blockID, key string, bumpHeading, bumpComment bool, fn func(blk *BlockNode) bool) bool {
	if props.ReadOnly || e.doc == nil || blockID == "" {
		return false
	}
	now := e.now()
	if e.history.CanCoalesce(key, now) {
		w := e.ensureBlockWritable(blockID)
		if w == nil || !fn(w) {
			return false
		}
		e.history.TouchCoalesce(now)
	} else {
		before, w, delta := e.cowForkBlock(blockID)
		if before == nil || w == nil {
			return false
		}
		beforeFocus := e.focusedBlockID
		beforeSel := e.selectedBlockID
		if !fn(w) {
			return false
		}
		delta += estimateBlockShallowBytes(w)
		if beforeFocus == "" && beforeSel == "" {
			beforeFocus = e.focusedBlockID
			beforeSel = e.selectedBlockID
		}
		e.history.PushWithSelectionOwnedBytes(before, beforeFocus, beforeSel, 0, 0, key, now, delta)
	}
	e.emitChangeWithFlags(props, bumpHeading, bumpComment)
	e.invalidate()
	return true
}

func (e *BlockEditor) mutateStructural(props contracts.BlockEditorProps, fn func() bool) bool {
	if props.ReadOnly || e.doc == nil {
		return false
	}
	flushed := e.flushPendingEditsToHistory(false)
	before := e.snapshotBeforeArbitraryMutation()
	beforeFocus := e.focusedBlockID
	beforeSel := e.selectedBlockID
	beforeA, beforeZ := e.activeFocusSelection()
	if !fn() {
		if flushed {
			e.emitChangeWithFlags(props, false, false)
		}
		return false
	}
	if e.doc != nil {
		e.doc.InvalidateIndex()
		e.doc.invalidateAllCachedJSON()
	}
	if beforeFocus == "" && beforeSel == "" {
		beforeFocus = e.focusedBlockID
		beforeSel = e.selectedBlockID
	}
	e.history.PushWithSelectionOwned(before, beforeFocus, beforeSel, beforeA, beforeZ, "", e.now())
	e.emitChange(props)
	e.invalidate()
	return true
}

func (e *BlockEditor) mutateCoalesced(props contracts.BlockEditorProps, key string, fn func() bool) bool {
	return e.mutateCoalescedWithFlags(props, key, true, true, fn)
}

func (e *BlockEditor) mutateCoalescedWithFlags(props contracts.BlockEditorProps, key string, bumpHeading, bumpComment bool, fn func() bool) bool {
	if props.ReadOnly {
		return false
	}
	now := e.now()
	canCoalesce := e.history.CanCoalesce(key, now)
	var before *DocumentAST
	if !canCoalesce {
		before = e.snapshotBeforeArbitraryMutation()
	} else if e.doc != nil && e.doc.shared {
		_ = e.history.detachFromLive(e.doc)
	}
	beforeFocus := e.focusedBlockID
	beforeSel := e.selectedBlockID
	if !fn() {
		return false
	}
	if e.doc != nil {
		e.doc.invalidateAllCachedJSON()
	}
	if canCoalesce {
		e.history.TouchCoalesce(now)
	} else {
		if beforeFocus == "" && beforeSel == "" {
			beforeFocus = e.focusedBlockID
			beforeSel = e.selectedBlockID
		}
		e.history.PushWithSelectionOwned(before, beforeFocus, beforeSel, 0, 0, key, now)
	}
	if bumpHeading && bumpComment {
		e.emitChange(props)
	} else {
		e.emitChangeWithFlags(props, bumpHeading, bumpComment)
	}
	e.invalidate()
	return true
}

const findThrottleBlockLimit = 80

func countBlocksCapped(list []*BlockNode, limit int) int {
	count := 0
	var walk func(nodes []*BlockNode)
	walk = func(nodes []*BlockNode) {
		for _, b := range nodes {
			if b == nil {
				continue
			}
			count++
			if count > limit {
				return
			}
			if len(b.Children) > 0 {
				walk(b.Children)
				if count > limit {
					return
				}
			}
		}
	}
	walk(list)
	return count
}

// cachedTotalBlockCount returns the recursive block count capped at findThrottleBlockLimit+1,
// cached per document pointer, structureVersion, and root block slice length.
func (e *BlockEditor) cachedTotalBlockCount() int {
	if e.doc == nil {
		return 0
	}
	docLen := len(e.doc.Blocks)
	if e.totalBlockCountDoc == e.doc &&
		e.totalBlockCountVer == e.structureVersion &&
		e.totalBlockCountLen == docLen {
		return e.totalBlockCount
	}
	e.totalBlockCount = countBlocksCapped(e.doc.Blocks, findThrottleBlockLimit)
	e.totalBlockCountDoc = e.doc
	e.totalBlockCountVer = e.structureVersion
	e.totalBlockCountLen = docLen
	return e.totalBlockCount
}

func (e *BlockEditor) emitChange(props contracts.BlockEditorProps) {
	if e.doc != nil {
		e.doc.invalidateAllCachedJSON()
	}
	e.structureVersion++
	e.topBITValid = false
	e.emitChangeWithFlags(props, true, true)
}

func (e *BlockEditor) emitInlineTypingChange(blk *BlockNode, hadComment bool, props contracts.BlockEditorProps) {
	if e.doc != nil && blk != nil {
		e.doc.invalidateCachedJSONPath(blk.ID)
	}
	bumpHeading := blk != nil && isHeadingTextBlockType(blk.Type)
	bumpComment := hadComment || blockHasAnyCommentMark(blk)
	e.emitChangeWithFlags(props, bumpHeading, bumpComment)
}

func (e *BlockEditor) emitChangeWithFlags(props contracts.BlockEditorProps, bumpHeading, bumpComment bool) {
	e.docVersion++
	if bumpHeading {
		e.headingVersion++
	}
	if bumpComment {
		e.commentAnchorVersion++
	}
	e.dirtySinceEncode = true
	if e.find.open {
		if e.doc != nil && e.cachedTotalBlockCount() > findThrottleBlockLimit && !bumpHeading && !bumpComment && e.now().Sub(e.findLastRecomputeAt) < 80*time.Millisecond {
			e.findRecomputePending = true
		} else {
			e.recomputeFindMatches()
		}
	}
	if props.OnChange == nil {
		if props.OnDirty != nil {
			props.OnDirty()
		}
		return
	}
	if props.EmitJSONOnly {
		raw := e.encodeCurrentDoc()
		e.lastRawJSON = raw
		e.recordEncodedSnapshot(raw)
		e.dirtySinceEncode = false
		props.OnChange(contracts.EditorChange{ContentJSON: raw})
		return
	}
	change := computeEditorChangeWithCap(e.doc, e.encodeCapHint())
	e.lastRawJSON = change.ContentJSON
	e.recordEncodedSnapshot(change.ContentJSON)
	e.dirtySinceEncode = false
	props.OnChange(change)
}

func (e *BlockEditor) hasNonTOCOverlay() bool {
	return e.lightboxImageSHA != "" ||
		e.lightboxHTMLKey != "" ||
		e.lightboxPDFSHA != "" ||
		e.previewWhiteboardID != "" ||
		e.slashMenu.open ||
		e.linkMenu.open ||
		e.collectionPicker.open ||
		e.embedPicker.open ||
		e.blockMenuID != "" ||
		e.calloutMenuID != "" ||
		e.codeLangMenuID != "" ||
		e.tableMenuID != "" ||
		e.mathEditBlockID != "" ||
		e.inlineMathEditBlockID != "" ||
		e.toolbarDropdown != tbDropNone ||
		e.commentPop.mode != commentPopNone ||
		e.find.open
}

func (e *BlockEditor) hasActiveOverlay() bool {
	return e.hasNonTOCOverlay() ||
		e.tocOpen ||
		e.tocHoverSticky
}

func (e *BlockEditor) keepSelectionOverlayOpen(blkID string) bool {
	if blkID == "" {
		return false
	}
	return e.blockMenuID == blkID ||
		e.lightboxImageSHA != "" ||
		e.lightboxHTMLKey != "" ||
		e.previewWhiteboardID != "" ||
		e.mathEditBlockID == blkID ||
		e.commentPop.mode != commentPopNone ||
		e.tableMenuID == blkID ||
		e.codeLangMenuID == blkID ||
		(e.embedPicker.open && e.embedPicker.replaceBlockID == blkID) ||
		(e.collectionPicker.open && e.collectionPicker.replaceBlockID == blkID)
}

func (e *BlockEditor) canHandleEscape(c *ui.Context, props contracts.BlockEditorProps) bool {
	if props.OnEscape != nil ||
		e.hasNonTOCOverlay() ||
		e.tocOpen ||
		e.hoverNoteKey != "" ||
		e.hoverNoteTargetID != "" ||
		e.hoverNoteLabel != "" ||
		e.tableResize.active ||
		e.colDrag.active ||
		e.tableDrag.pressed ||
		e.commentPop.editingMsgID != "" ||
		e.selectedBlockID != "" ||
		len(e.selectedBlockIDs) > 0 {
		return true
	}
	if e.tocHoverSticky && props.RightOverlayWidth <= 0 && (c == nil || !c.FocusTakesText()) {
		return true
	}
	if !props.ReadOnly && e.focusedBlockID != "" && e.doc != nil {
		if loc, ok := e.doc.FindBlock(e.focusedBlockID); ok && loc.Block != nil {
			if loc.Block.Type == "codeBlock" {
				return true
			}
			if tbl, _, _, inTbl := EnclosingTableCell(loc); inTbl && tbl != nil {
				return true
			}
		}
	}
	return false
}

func (e *BlockEditor) handleEscape(props contracts.BlockEditorProps) bool {
	if e.dismissOverlays() {
		return true
	}
	if !props.ReadOnly && e.focusedBlockID != "" {
		if loc, ok := e.doc.FindBlock(e.focusedBlockID); ok && loc.Block != nil {
			if loc.Block.Type == "codeBlock" {
				e.selectBlock(loc.Block.ID)
				return true
			}
			if tbl, _, _, inTbl := EnclosingTableCell(loc); inTbl && tbl != nil {
				e.selectBlock(tbl.ID)
				return true
			}
		}
	}
	if props.OnEscape != nil {
		props.OnEscape()
		return true
	}
	return false
}

func (e *BlockEditor) dismissOverlays() bool {
	hoverDismissed := false
	if e.hoverNoteKey != "" || e.hoverNoteTargetID != "" || e.hoverNoteLabel != "" {
		e.clearNoteLinkHover()
		hoverDismissed = true
	}

	restoreSelection := func() {
		if e.selectedBlockID != "" {
			e.requestSelectFocusID = e.selectedBlockID
		}
		e.invalidate()
	}

	// Dismiss strictly ONE topmost layer per Esc press (highest to lowest priority).
	if e.lightboxImageSHA != "" {
		e.lightboxImageSHA = ""
		e.lightboxImageCaption = ""
		e.lightboxImageFailedNotified = ""
		restoreSelection()
		return true
	}
	if e.lightboxHTMLKey != "" {
		e.lightboxHTMLKey = ""
		e.lightboxHTMLBlockID = ""
		e.lightboxHTMLTitle = ""
		e.lightboxHTMLRaw = ""
		e.lightboxHTMLProps = contracts.BlockEditorProps{}
		restoreSelection()
		return true
	}
	if e.previewWhiteboardID != "" {
		e.previewWhiteboardID = ""
		e.previewWhiteboardTitle = ""
		restoreSelection()
		return true
	}
	if e.tableResize.active {
		e.tableResize = tableColResizeState{}
		e.invalidate()
		return true
	}
	if e.colDrag.active {
		e.colDrag = columnDragState{}
		e.invalidate()
		return true
	}
	if e.tableDrag.pressed {
		e.tableDrag = tableAxisDragState{}
		e.invalidate()
		return true
	}
	if e.blockMenuID != "" {
		if e.blockMenuSubTurn {
			e.blockMenuSubTurn = false
			e.invalidate()
			return true
		}
		e.blockMenuID = ""
		e.blockMenuSubTurn = false
		e.invalidate()
		return true
	}
	if e.slashMenu.open {
		e.slashMenu.open = false
		e.slashMenu.fromHandle = false
		e.invalidate()
		return true
	}
	if e.linkMenu.open {
		e.linkMenu.open = false
		e.invalidate()
		return true
	}
	if e.collectionPicker.open {
		blkID := e.collectionPicker.blockID
		e.collectionPicker = collectionPickerState{}
		if blkID != "" {
			e.focusedBlockID = blkID
			e.requestFocusBlockID = blkID
		}
		e.invalidate()
		return true
	}
	if e.embedPicker.open {
		blkID := e.embedPicker.blockID
		replaceID := e.embedPicker.replaceBlockID
		e.embedPicker = embedPickerState{}
		if replaceID != "" {
			e.selectBlock(replaceID)
		} else if blkID != "" {
			e.focusedBlockID = blkID
			e.requestFocusBlockID = blkID
		}
		e.invalidate()
		return true
	}
	if e.calloutMenuID != "" {
		e.calloutMenuID = ""
		e.invalidate()
		return true
	}
	if e.codeLangMenuID != "" {
		e.codeLangMenuID = ""
		e.codeLangQuery = ""
		e.codeLangSelectedIdx = 0
		e.codeLangLastHovered = 0
		e.codeLangScrollToSel = false
		e.invalidate()
		return true
	}
	if e.tableMenuID != "" {
		e.closeTableMenu()
		e.invalidate()
		return true
	}
	if e.mathEditBlockID != "" {
		e.cancelBlockMathEdit(e.lastProps)
		e.invalidate()
		return true
	}
	if e.inlineMathEditBlockID != "" {
		e.cancelInlineMathEdit(e.lastProps)
		e.invalidate()
		return true
	}
	if e.toolbarDropdown != tbDropNone {
		e.toolbarDropdown = tbDropNone
		e.linkNoteNavigated = false
		e.linkScrollToSelected = false
		e.invalidate()
		return true
	}
	if e.commentPop.editingMsgID != "" {
		e.commentPop.editingMsgID = ""
		e.commentPop.editingMsgText = ""
		e.invalidate()
		return true
	}
	if e.commentPop.mode != commentPopNone {
		e.closeCommentPopover()
		return true
	}
	if e.find.open {
		e.closeFindReplace()
		e.invalidate()
		return true
	}
	if e.tocOpen || e.tocHoverSticky {
		e.tocOpen = false
		e.tocHoverSticky = false
		e.tocSuppressHover = true
		e.invalidate()
		return true
	}

	// Only clear block selection if no floating popover/lightbox was open above it.
	selectionDismissed := false
	if e.selectedBlockID != "" {
		e.dismissedSelectedBlockID = e.selectedBlockID
		e.selectedBlockID = ""
		e.requestSelectFocusID = ""
		e.lastSelectedFocusedID = ""
		selectionDismissed = true
	}
	if len(e.selectedBlockIDs) > 0 {
		anchorID := e.multiSelAnchorID
		e.clearMultiBlockSelection()
		if anchorID != "" && e.doc != nil {
			if loc, ok := e.doc.FindBlock(anchorID); ok && loc.Block != nil {
				e.focusBlockWithCaret(loc.Block, false)
			}
		}
		selectionDismissed = true
	}
	if selectionDismissed {
		e.invalidate()
		return true
	}
	return hoverDismissed
}

func (e *BlockEditor) handleDroppedFiles(paths []string, props contracts.BlockEditorProps) {
	if e.deps.OnUploadBlob == nil || len(paths) == 0 {
		return
	}
	type uploadedFile struct {
		uploaded *contracts.UploadedBlob
		name     string
		isImage  bool
	}
	var items []uploadedFile
	for _, fp := range paths {
		name := filepath.Base(fp)
		data, err := os.ReadFile(fp)
		if err != nil {
			e.notifyToast("error", "Failed to read file", name+": "+err.Error())
			continue
		}
		if len(data) == 0 {
			e.notifyToast("error", "Empty file skipped", name+" is 0 bytes.")
			continue
		}
		mimeType := mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		uploaded, err := e.deps.OnUploadBlob(name, mimeType, data)
		if err != nil {
			e.notifyToast("error", "Failed to upload file", name+": "+err.Error())
			continue
		}
		if uploaded == nil {
			continue
		}
		isImg := strings.HasPrefix(strings.ToLower(uploaded.MimeType), "image/") || strings.HasPrefix(strings.ToLower(mimeType), "image/")
		items = append(items, uploadedFile{uploaded: uploaded, name: name, isImage: isImg})
	}
	if len(items) == 0 {
		return
	}
	e.mutateStructural(props, func() bool {
		anchor := e.focusedBlockID
		if anchor == "" && e.selectedBlockID != "" {
			anchor = e.selectedBlockID
		}
		startIdx := 0
		if e.selectedBlockID != "" {
			if loc, ok := e.doc.FindBlock(e.selectedBlockID); ok && loc.Block != nil && strings.TrimSpace(loc.Block.AttrString("sha256")) == "" {
				first := items[0]
				if loc.Block.Type == "moteImage" && first.isImage {
					loc.Block.SetAttr("sha256", first.uploaded.SHA256)
					if first.uploaded.Width != nil && *first.uploaded.Width > 0 {
						loc.Block.SetAttr("width", *first.uploaded.Width)
					} else {
						delete(loc.Block.Attrs, "width")
					}
					if first.uploaded.Height != nil && *first.uploaded.Height > 0 {
						loc.Block.SetAttr("height", *first.uploaded.Height)
					} else {
						delete(loc.Block.Attrs, "height")
					}
					delete(e.imageLoadStarted, first.uploaded.SHA256)
					anchor = loc.Block.ID
					startIdx = 1
				} else if loc.Block.Type == "moteAttachment" && !first.isImage {
					loc.Block.SetAttr("sha256", first.uploaded.SHA256)
					loc.Block.SetAttr("filename", first.name)
					loc.Block.SetAttr("sizeBytes", first.uploaded.SizeBytes)
					loc.Block.SetAttr("mimeType", first.uploaded.MimeType)
					anchor = loc.Block.ID
					startIdx = 1
				}
			}
		}
		if anchor == "" && len(e.doc.Blocks) > 0 {
			anchor = e.doc.Blocks[len(e.doc.Blocks)-1].ID
		}
		for _, it := range items[startIdx:] {
			var blk *BlockNode
			if it.isImage {
				blk = NewImageBlock(it.uploaded.SHA256, it.uploaded.Width, it.uploaded.Height, "")
			} else {
				blk = NewAttachmentBlock(it.uploaded.SHA256, it.name, it.uploaded.SizeBytes, it.uploaded.MimeType)
			}
			e.doc.InsertBlockAfter(anchor, blk)
			anchor = blk.ID
		}
		return true
	})
}

func (e *BlockEditor) pickImageForBlock(blockID string, props contracts.BlockEditorProps) {
	if props.ReadOnly || blockID == "" || e.onPickImageFile == nil {
		return
	}
	inSyncCall := true
	e.onPickImageFile(func(uploaded *contracts.UploadedBlob, err error) {
		if inSyncCall {
			e.applyPickedImage(blockID, uploaded, err, props)
			return
		}
		e.pendingImageMu.Lock()
		e.pendingImagePicks = append(e.pendingImagePicks, pendingImagePick{
			blockID:  blockID,
			uploaded: uploaded,
			err:      err,
		})
		e.pendingImageMu.Unlock()
		e.invalidate()
	})
	inSyncCall = false
}

func (e *BlockEditor) drainPendingImagePicks(props contracts.BlockEditorProps) {
	e.pendingImageMu.Lock()
	if len(e.pendingImagePicks) == 0 {
		e.pendingImageMu.Unlock()
		return
	}
	picks := append([]pendingImagePick(nil), e.pendingImagePicks...)
	e.pendingImagePicks = nil
	e.pendingImageMu.Unlock()

	for _, p := range picks {
		e.applyPickedImage(p.blockID, p.uploaded, p.err, props)
	}
}

func (e *BlockEditor) applyPickedImage(blockID string, uploaded *contracts.UploadedBlob, err error, props contracts.BlockEditorProps) {
	if err != nil {
		e.notifyToast("error", "Failed to add image", err.Error())
		e.invalidate()
		return
	}
	if uploaded == nil || strings.TrimSpace(uploaded.SHA256) == "" || e.doc == nil {
		return
	}
	loc, ok := e.doc.FindBlock(blockID)
	if !ok || loc.Block == nil || loc.Block.Type != "moteImage" {
		return
	}
	e.mutateStructural(props, func() bool {
		loc.Block.SetAttr("sha256", uploaded.SHA256)
		if uploaded.Width != nil && *uploaded.Width > 0 {
			loc.Block.SetAttr("width", *uploaded.Width)
		} else {
			delete(loc.Block.Attrs, "width")
		}
		if uploaded.Height != nil && *uploaded.Height > 0 {
			loc.Block.SetAttr("height", *uploaded.Height)
		} else {
			delete(loc.Block.Attrs, "height")
		}
		delete(e.imageLoadStarted, uploaded.SHA256)
		return true
	})
}

func (e *BlockEditor) pickAttachmentForBlock(blockID string, props contracts.BlockEditorProps) {
	if props.ReadOnly || blockID == "" || e.onPickAttachmentFile == nil {
		return
	}
	inSyncCall := true
	e.onPickAttachmentFile(func(uploaded *contracts.UploadedBlob, filename string, err error) {
		if inSyncCall {
			e.applyPickedAttachment(blockID, uploaded, filename, err, props)
			return
		}
		e.pendingImageMu.Lock()
		e.pendingAttachmentPicks = append(e.pendingAttachmentPicks, pendingAttachmentPick{
			blockID:  blockID,
			uploaded: uploaded,
			filename: filename,
			err:      err,
		})
		e.pendingImageMu.Unlock()
		e.invalidate()
	})
	inSyncCall = false
}

func (e *BlockEditor) drainPendingAttachmentPicks(props contracts.BlockEditorProps) {
	e.pendingImageMu.Lock()
	if len(e.pendingAttachmentPicks) == 0 {
		e.pendingImageMu.Unlock()
		return
	}
	picks := append([]pendingAttachmentPick(nil), e.pendingAttachmentPicks...)
	e.pendingAttachmentPicks = nil
	e.pendingImageMu.Unlock()

	for _, p := range picks {
		e.applyPickedAttachment(p.blockID, p.uploaded, p.filename, p.err, props)
	}
}

func (e *BlockEditor) applyPickedAttachment(blockID string, uploaded *contracts.UploadedBlob, filename string, err error, props contracts.BlockEditorProps) {
	if err != nil {
		e.notifyToast("error", "Failed to attach file", err.Error())
		e.invalidate()
		return
	}
	if uploaded == nil || strings.TrimSpace(uploaded.SHA256) == "" || e.doc == nil {
		return
	}
	loc, ok := e.doc.FindBlock(blockID)
	if !ok || loc.Block == nil || loc.Block.Type != "moteAttachment" {
		return
	}
	name := strings.TrimSpace(filename)
	if name == "" {
		name = "Attachment"
	}
	e.mutateStructural(props, func() bool {
		loc.Block.SetAttr("sha256", uploaded.SHA256)
		loc.Block.SetAttr("filename", name)
		loc.Block.SetAttr("sizeBytes", uploaded.SizeBytes)
		loc.Block.SetAttr("mimeType", uploaded.MimeType)
		return true
	})
}

func (e *BlockEditor) openAttachment(sha, filename, mimeType string, action AttachmentAction) {
	if strings.TrimSpace(sha) == "" || e.onOpenAttachment == nil {
		return
	}
	if err := e.onOpenAttachment(sha, filename, mimeType, action); err != nil {
		e.notifyToast("error", "Failed to open attachment", err.Error())
	}
}
