package contracts

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

// ThemeMode selects light, dark, or system-following appearance.
type ThemeMode string

const (
	ThemeSystem ThemeMode = "system"
	ThemeLight  ThemeMode = "light"
	ThemeDark   ThemeMode = "dark"
)

// ParseThemeMode normalizes a persisted or user-supplied theme mode string.
func ParseThemeMode(raw string) ThemeMode {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(ThemeLight):
		return ThemeLight
	case string(ThemeDark):
		return ThemeDark
	default:
		return ThemeSystem
	}
}

// Paper width presets in logical DIPs (Mote-calibrated 740pt standard reading measure & 960pt wide).
const (
	WidthStandard = 740
	WidthWide     = 960
)

// NormalizePaperWidth clamps/snaps a persisted width to one of the supported presets.
func NormalizePaperWidth(w int) int {
	if w >= (WidthStandard+WidthWide)/2 {
		return WidthWide
	}
	return WidthStandard
}

// TypographyMetrics describes Mote's document font sizes, line height, and heading weight.
type TypographyMetrics struct {
	BodySize      float32
	LineHeight    float32
	H1Size        float32
	H2Size        float32
	H3Size        float32
	H4Size        float32
	HeadingWeight float32
}

// DefaultTypographyMetrics returns Mote's calibrated document typography scale.
func DefaultTypographyMetrics() TypographyMetrics {
	return TypographyMetrics{
		BodySize:      15,
		LineHeight:    1.72,
		H1Size:        26,
		H2Size:        22,
		H3Size:        18.5,
		H4Size:        16.5,
		HeadingWeight: 600,
	}
}

// MathMermaidRenderer renders LaTeX formulas and Mermaid diagrams directly onto
// a MyGo native GPU UI context.
type MathMermaidRenderer interface {
	RenderInlineMath(c *ui.Context, latex string, fontSize float32, dark bool)
	RenderBlockMath(c *ui.Context, latex string, maxWidth float32, dark bool)
	RenderMermaid(c *ui.Context, source string, maxWidth float32, dark bool)
}

// NoopMathMermaidRenderer is a safe fallback renderer displaying monospaced source
// when no dedicated math/mermaid renderer is wired yet.
type NoopMathMermaidRenderer struct{}

func (NoopMathMermaidRenderer) RenderInlineMath(c *ui.Context, latex string, fontSize float32, dark bool) {
	if c == nil {
		return
	}
	if fontSize <= 0 {
		fontSize = 14
	}
	theme.WithDark(dark, func() {
		ui.Text(c, "$"+strings.TrimSpace(latex)+"$").
			Font(theme.MonoFamily()).
			FontSize(fontSize).
			TextColor(theme.Text()).
			Background(theme.CodeChip()).
			Border(0.5, theme.CodeChipBorder()).
			Padding(1, 4).
			Radius(4)
	})
}

func (NoopMathMermaidRenderer) RenderBlockMath(c *ui.Context, latex string, maxWidth float32, dark bool) {
	if c == nil {
		return
	}
	theme.WithDark(dark, func() {
		box := ui.Column(c).
			Background(theme.CodeBg()).
			Border(1, theme.CodeBorder()).
			Radius(10).
			Padding(10, 14)
		if maxWidth > 0 {
			box.MaxWidth(maxWidth)
		}
		box.Children(func() {
			ui.Text(c, strings.TrimSpace(latex)).
				Font(theme.MonoFamily()).
				FontSize(13).
				TextColor(theme.CodeText())
		})
	})
}

func (NoopMathMermaidRenderer) RenderMermaid(c *ui.Context, source string, maxWidth float32, dark bool) {
	if c == nil {
		return
	}
	theme.WithDark(dark, func() {
		box := ui.Column(c).
			Background(theme.CodeBg()).
			Border(1, theme.CodeBorder()).
			Radius(10).
			Padding(10, 14).
			Gap(4)
		if maxWidth > 0 {
			box.MaxWidth(maxWidth)
		}
		box.Children(func() {
			ui.Text(c, "Mermaid").
				Font(theme.UIFamily()).
				FontSize(11).
				TextColor(theme.TextCaption())
			ui.Text(c, strings.TrimSpace(source)).
				Font(theme.MonoFamily()).
				FontSize(12.5).
				TextColor(theme.CodeText())
		})
	})
}

// --- Shared Editor / Whiteboard DTOs ---

// EditorChange carries an updated Tiptap ProseMirror JSON document alongside derived projections.
type EditorChange struct {
	ContentJSON   json.RawMessage
	PlainText     string
	Excerpt       string
	CoverBlobHash string
	BlobHashes    []string
}

// UploadedBlob represents a binary attachment stored in local CAS.
type UploadedBlob struct {
	SHA256    string
	URL       string
	MimeType  string
	SizeBytes int64
	Width     *int
	Height    *int
}

// LinkableNote describes an active note offered in [[wikilink]] and @mention pickers.
type LinkableNote struct {
	ID         string
	Title      string
	Excerpt    string
	FolderID   *string
	FolderPath string
	UpdatedAt  int64
}

// TemplateSummary describes a template shown in the editor's "/" slash command menu.
type TemplateSummary struct {
	ID          string
	Name        string
	Icon        string
	Description string
	Scope       string
}

// CollectionSummary describes an active Collection offered for document embedded views.
type CollectionSummary struct {
	ID          string
	Name        string
	RecordCount int
}

// TranscludedPreview carries a read-only preview of a transcluded note or section (`![[Note#Heading]]`).
type TranscludedPreview struct {
	NoteID       string
	Title        string
	Heading      string
	Lines        []string
	PlainExcerpt string
	Found        bool
	NoteExists   bool
}

// InlineAudioState reports live playback progress for an in-app audio attachment card.
type InlineAudioState struct {
	Playing     bool
	CurrentSec  float64
	DurationSec float64
	Progress    float32
}

// NoteHoverPreview carries metadata and a short excerpt for inline `[[wikilink]]` hover cards.
type NoteHoverPreview struct {
	NoteID       string
	Title        string
	FolderPath   string
	Tags         []string
	Excerpt      string
	UpdatedLabel string
}

// --- Native Block Editor Contracts ---

// BlockEditorDeps injects host services and callbacks into a native block editor instance.
// Consumed uniformly by the Mote shell and expanded whiteboard note cards.
type BlockEditorDeps struct {
	Renderer                     MathMermaidRenderer
	Now                          func() time.Time
	GetBlobBitmap                func(sha256 string, maxSide int) *ui.Bitmap
	GetBlobBytes                 func(sha256 string, maxBytes int) []byte
	OnOpenNoteLink               func(targetID, label, heading string)
	OnOpenNoteLinkSplit          func(targetID, label, heading string)
	GetNoteHoverPreview          func(targetID, label string) (*NoteHoverPreview, bool)
	FetchNotePreview             func(target, heading, blockID string) (*TranscludedPreview, bool)
	OnCreateAndLink              func(title string) (id, createdTitle string, err error)
	FetchHeadings                func(noteID string) []tiptap.HeadingItem
	ListLinkableNotes            func() []LinkableNote
	Templates                    func() []TemplateSummary
	OnInsertTemplate             func(templateID string) (json.RawMessage, error)
	OnUploadBlob                 func(filename, mimeType string, data []byte) (*UploadedBlob, error)
	OnFetchExternalImage         func(rawURL string) (*UploadedBlob, error)
	OnCreateWhiteboard           func() (id, title string, err error)
	OnConvertMermaidToWhiteboard func(mermaidCode string) (wbID, title string, err error)
	OnOpenWhiteboardModal        func(wbID string)
	GetWhiteboardSummary         func(wbID string) (*model.WhiteboardSummary, bool)
	RenderEmbeddedWhiteboard     func(c *ui.Context, wbID string, height float32)
	ListCollections              func() []CollectionSummary
	OnCreateCollection           func() (id, title string, err error)
	OnOpenCollection             func(dbID string)
	RenderEmbeddedCollection     func(c *ui.Context, blockID, dbID string, readOnly, compact bool)
	RenderHTMLBlock              func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool
	RenderHTMLBlockState         func(c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool
	OnPreviewPDF                 func(sha256, filename string, pageCount int) bool
	IsPDFPreviewActive           func(sha256 string) bool
	RenderPDFView                func(c *ui.Context, sha256 string) bool
	OnClosePDFView               func()
	OnToggleAudio                func(sha256, filename string) bool
	OnSeekAudio                  func(sha256 string, ratio float64)
	GetAudioState                func(sha256 string) InlineAudioState
	OnBlockDeleted               func(label string, undo func())
	// OnCreateComment persists a newly created comment thread. The host is responsible
	// for surfacing ToastError when returning a non-nil error so only one error toast fires.
	OnCreateComment       func(noteID string, in noteops.CreateCommentInput) (*model.CommentThread, error)
	OnReplyComment        func(threadID, body string) (*model.CommentThread, error)
	OnEditCommentMessage  func(messageID, body string) (*model.CommentThread, error)
	OnResolveComment      func(threadID string, resolved bool) (*model.CommentThread, error)
	OnDeleteComment       func(id string) error
	OnActiveCommentChange func(threadID string)
	OnEditTags            func()
	GetLastCodeLanguage   func() string
	OnCodeLanguageUsed    func(lang string)
	Invalidate            func()
}

// BlockEditorProps configures per-frame rendering of a native block editor instance.
type BlockEditorProps struct {
	NoteID          string
	InitialJSON     json.RawMessage
	ExternalJSON    json.RawMessage
	ExternalVersion uint64
	Compact         bool
	SidePeek        bool
	ReadOnly        bool
	// DisableComments hides/disables comment actions and composers in hosts where
	// database-backed comment threads are unavailable (e.g. External .md, Template Side-Peek, Quick Note).
	DisableComments bool
	// DisableWorkspaceEmbeds hides/disables workspace-only slash items (e.g. /collection, /board, /tag)
	// when editing standalone external files.
	DisableWorkspaceEmbeds bool
	ShowTOC                bool
	Placeholder            string
	ScrollToHeading        string
	PaperWidth             int
	PageWidth              string  // "standard" | "wide" | "full" (optional; falls back to PaperWidth)
	ViewportWidth          float32 // Known workspace content viewport width (prevents Frame-0 winW overestimate when sidebar is open)
	Templates              []TemplateSummary
	CommentThreads         []model.CommentThread
	CommentThreadsVersion  uint64 // Optional monotonic version bypassing per-frame thread body digesting when non-zero.
	OpenCommentThreads     map[string]bool
	ActiveCommentThreadID  string
	// RightOverlayWidth reserves right-edge space covered by floating host drawers (e.g. Comments/History)
	// so BlockEditor falls back cleanly from side-by-side margin comment cards to compact gutter badges.
	RightOverlayWidth float32
	Renderer          MathMermaidRenderer
	Header            func(c *ui.Context)
	Footer            func(c *ui.Context)
	OnChange          func(change EditorChange)
	// OnDirty, when set and OnChange is nil, notifies the host that the document
	// changed without synchronously serializing ContentJSON or projection fields
	// on every keystroke; the host calls GetDocumentJSON()/Flush() when saving.
	OnDirty func()
	// EmitJSONOnly skips PlainText/Excerpt/CoverBlobHash/BlobHashes projection inside
	// OnChange when the host only consumes EditorChange.ContentJSON.
	EmitJSONOnly  bool
	OnFocusChange func(focused bool)
	// OnToastUndo, when set, displays a toast notification with an inline undo action button
	// (used for Replace All and reversible table row/column or multi-column removals).
	OnToastUndo      func(msg, undoLabel string, undo func())
	OnSubmitShortcut func()
	OnEscape         func()
	OnUpAtDocStart   func()
}

// BlockEditorHandle is the stateful controller interface for a native Tiptap-compatible block editor.
type BlockEditorHandle interface {
	Render(c *ui.Context, props BlockEditorProps)
	SetDocument(noteID string, contentJSON json.RawMessage)
	GetDocumentJSON() json.RawMessage
	Flush()
	Focus()
	OpenFindReplace(withReplace bool)
	Undo()
	Redo()
	CanUndo() bool
	CanRedo() bool
	ScrollToHeading(heading string)
	ScrollToCommentThread(threadID, blockID string, openPopover bool)
	ScrollY() float32
}

// BlockEditorFactory constructs a new BlockEditorHandle wired to deps.
type BlockEditorFactory func(deps BlockEditorDeps) BlockEditorHandle

// --- Native Infinite Whiteboard Contracts ---

// WhiteboardSavePayload carries updated scene state and thumbnail SVG to persist via noteops.
type WhiteboardSavePayload struct {
	Title        *string
	SceneJSON    json.RawMessage
	ThumbnailSVG string
}

// EmbeddedNoteEditorParams configures the live native rich-text editor rendered inside an
// expanded whiteboard NoteCard element.
type EmbeddedNoteEditorParams struct {
	NoteID          string
	InitialJSON     json.RawMessage
	ExternalJSON    json.RawMessage
	ExternalVersion uint64
	ReadOnly        bool
	OnChange        func(change EditorChange)
}

// WhiteboardDeps injects host services and callbacks into a native whiteboard canvas instance.
// Consumed uniformly by the Mote shell and editor whiteboard blocks.
type WhiteboardDeps struct {
	LoadWhiteboard           func(wbID string) (*model.Whiteboard, error)
	SaveWhiteboard           func(wbID string, payload WhiteboardSavePayload) (*model.Whiteboard, error)
	ListNotes                func() []noteops.NoteSummary
	ListFolders              func() []noteops.FolderInfo
	FetchNoteJSON            func(noteID string) (title string, contentJSON json.RawMessage, err error)
	SaveNoteJSON             func(noteID string, contentJSON json.RawMessage) error
	RenameNote               func(noteID, title string) error
	CreateNoteForAttach      func(title string, folderID *string) (*noteops.NoteSummary, error)
	OpenNote                 func(noteID string)
	UploadBlob               func(filename, mimeType string, data []byte) (*UploadedBlob, error)
	GetBlobBitmap            func(sha256 string, maxSide int) *ui.Bitmap
	RenderEmbeddedNoteEditor func(c *ui.Context, params EmbeddedNoteEditorParams)
	Invalidate               func()
}

// WhiteboardProps configures per-frame rendering of a native whiteboard instance.
type WhiteboardProps struct {
	WhiteboardID  string
	NotesVersion  uint64 // Optional workspace notes version bypassing per-frame full-note-list hashing when non-zero.
	ReadOnly      bool
	Embedded      bool // true when rendered inline inside a note's moteWhiteboard block
	Height        float32
	OnTitleChange func(nextTitle string)
	OnOpenModal   func(wbID string)
}

// WhiteboardHandle is the stateful controller interface for a native GPU infinite whiteboard.
type WhiteboardHandle interface {
	Render(c *ui.Context, props WhiteboardProps)
	OpenNotePicker()
	ZoomIn()
	ZoomOut()
	ZoomFit()
	ResetZoom()
	ZoomPercent() int
	Undo()
	Redo()
	CanUndo() bool
	CanRedo() bool
	ExportSVG() string
	ExportPNG() ([]byte, error)
	FlushSave() error
	FlushSaveAsync()
	AttachNote(noteID string, x, y float64, mode string) error
}

// WhiteboardFactory constructs a new WhiteboardHandle wired to deps.
type WhiteboardFactory func(deps WhiteboardDeps) WhiteboardHandle

type htmlHeightCaptureKey struct {
	ctx     *ui.Context
	slotKey string
}

var (
	htmlHeightCaptureMu sync.Mutex
	htmlHeightCaptures  = make(map[htmlHeightCaptureKey]*float32)

	htmlSnapshotOnlyMu   sync.Mutex
	htmlSnapshotOnlyKeys = make(map[htmlHeightCaptureKey]int)
)

// WithHTMLBlockSnapshotOnly executes fn while marking (c, slotKey) as snapshot-only so
// host HTML pools paint their cached Retina snapshot at exact layout height without
// mounting a native OS WebView (OpHole) beneath an active full-size modal lightbox.
func WithHTMLBlockSnapshotOnly(c *ui.Context, slotKey string, fn func() bool) bool {
	if c == nil || slotKey == "" {
		return fn()
	}
	key := htmlHeightCaptureKey{ctx: c, slotKey: slotKey}
	htmlSnapshotOnlyMu.Lock()
	htmlSnapshotOnlyKeys[key]++
	htmlSnapshotOnlyMu.Unlock()
	defer func() {
		htmlSnapshotOnlyMu.Lock()
		if n := htmlSnapshotOnlyKeys[key]; n <= 1 {
			delete(htmlSnapshotOnlyKeys, key)
		} else {
			htmlSnapshotOnlyKeys[key] = n - 1
		}
		htmlSnapshotOnlyMu.Unlock()
	}()
	return fn()
}

// IsHTMLBlockSnapshotOnly reports whether (c, slotKey) is currently executing inside
// WithHTMLBlockSnapshotOnly.
func IsHTMLBlockSnapshotOnly(c *ui.Context, slotKey string) bool {
	if c == nil || slotKey == "" {
		return false
	}
	key := htmlHeightCaptureKey{ctx: c, slotKey: slotKey}
	htmlSnapshotOnlyMu.Lock()
	active := htmlSnapshotOnlyKeys[key] > 0
	htmlSnapshotOnlyMu.Unlock()
	return active
}

// CaptureHTMLBlockHeight executes fn while capturing the synchronous DIP height reported via
// ReportHTMLBlockHeight for the same (ui.Context, slotKey) pair so BlockEditor can anchor scroll
// offsets on the exact frame an embedded htmlBlock resizes.
func CaptureHTMLBlockHeight(c *ui.Context, slotKey string, fn func() bool) (rendered bool, height float32) {
	if c == nil || slotKey == "" {
		return fn(), 0
	}
	key := htmlHeightCaptureKey{ctx: c, slotKey: slotKey}
	var out float32
	htmlHeightCaptureMu.Lock()
	prev, hadPrev := htmlHeightCaptures[key]
	htmlHeightCaptures[key] = &out
	htmlHeightCaptureMu.Unlock()
	defer func() {
		htmlHeightCaptureMu.Lock()
		if hadPrev {
			htmlHeightCaptures[key] = prev
		} else {
			delete(htmlHeightCaptures, key)
		}
		htmlHeightCaptureMu.Unlock()
	}()
	return fn(), out
}

// ReportHTMLBlockHeight records the rendered DIP height of slotKey during an active
// CaptureHTMLBlockHeight call on c. Calling it outside a capture window is a cheap no-op.
func ReportHTMLBlockHeight(c *ui.Context, slotKey string, height float32) {
	if c == nil || slotKey == "" || height <= 0 {
		return
	}
	key := htmlHeightCaptureKey{ctx: c, slotKey: slotKey}
	htmlHeightCaptureMu.Lock()
	if dst := htmlHeightCaptures[key]; dst != nil {
		*dst = height
	}
	htmlHeightCaptureMu.Unlock()
}
