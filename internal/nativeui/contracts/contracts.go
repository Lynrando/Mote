package contracts

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/tiptap"
)

// MathMermaidRenderer renders LaTeX formulas and Mermaid diagrams directly onto
// a MyGo native GPU UI context (implemented in Wave 2 by native-math-mermaid-dev).
type MathMermaidRenderer interface {
	RenderInlineMath(c *ui.Context, latex string, fontSize float32, dark bool)
	RenderBlockMath(c *ui.Context, latex string, maxWidth float32, dark bool)
	RenderMermaid(c *ui.Context, source string, maxWidth float32, dark bool)
}

// NoopMathMermaidRenderer is a safe fallback renderer displaying monospaced source
// when no dedicated math/mermaid renderer is wired yet.
type NoopMathMermaidRenderer struct{}

func (NoopMathMermaidRenderer) RenderInlineMath(c *ui.Context, latex string, fontSize float32, dark bool) {
	p := theme.PaletteFor(dark)
	if fontSize <= 0 {
		fontSize = 14
	}
	ui.Text(c, "$"+strings.TrimSpace(latex)+"$").
		Font("monospace").
		FontSize(fontSize).
		TextColor(p.Text).
		Background(p.BgInlineCode).
		Padding(1, 4).
		Radius(4)
}

func (NoopMathMermaidRenderer) RenderBlockMath(c *ui.Context, latex string, maxWidth float32, dark bool) {
	p := theme.PaletteFor(dark)
	box := ui.Column(c).
		Background(p.BgCode).
		Border(0.5, p.BorderCode).
		Radius(8).
		Padding(10, 14)
	if maxWidth > 0 {
		box.MaxWidth(maxWidth)
	}
	box.Children(func() {
		ui.Text(c, strings.TrimSpace(latex)).
			Font("monospace").
			FontSize(13).
			TextColor(p.Text)
	})
}

func (NoopMathMermaidRenderer) RenderMermaid(c *ui.Context, source string, maxWidth float32, dark bool) {
	p := theme.PaletteFor(dark)
	box := ui.Column(c).
		Background(p.BgCode).
		Border(0.5, p.BorderCode).
		Radius(8).
		Padding(10, 14).
		Gap(4)
	if maxWidth > 0 {
		box.MaxWidth(maxWidth)
	}
	box.Children(func() {
		ui.Text(c, "Mermaid").
			FontSize(11).
			TextColor(p.TextTertiary)
		ui.Text(c, strings.TrimSpace(source)).
			Font("monospace").
			FontSize(12.5).
			TextColor(p.TextSecondary)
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

// --- Native Block Editor Contracts ---

// BlockEditorDeps injects host services and callbacks into a native block editor instance.
// Implemented by native-editor-dev and consumed uniformly by shell and expanded whiteboard note cards.
type BlockEditorDeps struct {
	Renderer                 MathMermaidRenderer
	GetBlobBitmap            func(sha256 string, maxSide int) *ui.Bitmap
	OnOpenNoteLink           func(targetID, label, heading string)
	OnCreateAndLink          func(title string) (id, createdTitle string, err error)
	FetchHeadings            func(noteID string) []tiptap.HeadingItem
	ListLinkableNotes        func() []LinkableNote
	Templates                func() []TemplateSummary
	OnInsertTemplate         func(templateID string) (json.RawMessage, error)
	OnUploadBlob             func(filename, mimeType string, data []byte) (*UploadedBlob, error)
	OnFetchExternalImage     func(rawURL string) (*UploadedBlob, error)
	OnCreateWhiteboard       func() (id, title string, err error)
	OnOpenWhiteboardModal    func(wbID string)
	GetWhiteboardSummary     func(wbID string) (*model.WhiteboardSummary, bool)
	RenderEmbeddedWhiteboard func(c *ui.Context, wbID string, height float32)
	Invalidate               func()
}

// BlockEditorProps configures per-frame rendering of a native block editor instance.
type BlockEditorProps struct {
	NoteID           string
	InitialJSON      json.RawMessage
	ExternalJSON     json.RawMessage
	ExternalVersion  uint64
	Compact          bool
	ReadOnly         bool
	ShowTOC          bool
	Placeholder      string
	ScrollToHeading  string
	Typography       theme.TypographyPreset
	PaperWidth       int
	Templates        []TemplateSummary
	Renderer         MathMermaidRenderer
	OnChange         func(change EditorChange)
	OnFocusChange    func(focused bool)
	OnSubmitShortcut func()
	OnEscape         func()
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
// Implemented by native-whiteboard-dev and consumed uniformly by shell and editor whiteboard blocks.
type WhiteboardDeps struct {
	LoadWhiteboard           func(wbID string) (*model.Whiteboard, error)
	SaveWhiteboard           func(wbID string, payload WhiteboardSavePayload) (*model.Whiteboard, error)
	ListNotes                func() []noteops.NoteSummary
	ListFolders              func() []noteops.FolderInfo
	FetchNoteJSON            func(noteID string) (title string, contentJSON json.RawMessage, err error)
	SaveNoteJSON             func(noteID string, contentJSON json.RawMessage) error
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
	AttachNote(noteID string, x, y float64, mode string) error
}

// WhiteboardFactory constructs a new WhiteboardHandle wired to deps.
type WhiteboardFactory func(deps WhiteboardDeps) WhiteboardHandle
