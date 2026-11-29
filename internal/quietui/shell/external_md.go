package shell

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/quietui/editor"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const (
	extMDHeaderH          float32 = 48
	maxExternalImageBytes int64   = 50 << 20 // 50 MiB safety cap for local images
)

var externalImageMimeByExt = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".svg":  "image/svg+xml",
	".bmp":  "image/bmp",
}

// ExternalMDHooks links an independent ExternalMDSession to its hosting standalone OS window
// and the main Mote desktop shell.
type ExternalMDHooks struct {
	SetWindowTitle       func(title string)
	OpenNoteInMainWindow func(noteID string)
	CloseWindow          func()
	Invalidate           func()
}

type externalLocalImage struct {
	SHA256    string
	RawTarget string
	AbsPath   string
	MimeType  string
	Data      []byte
	Width     *int
	Height    *int
}

type externalBitmapKey struct {
	sha256  string
	maxSide int
}

type externalFrontmatter struct {
	Raw    string
	Title  string
	Tags   []string
	Pinned bool
}

// ExternalMDSession owns the standalone block editor, disk round-trip persistence, in-memory
// local relative image preview cache, and explicit "Save to Mote" import flow for a single
// external local Markdown file. Merely opening, viewing, or editing an external file NEVER writes
// to Mote's SQLite workspace database or CAS blob storage.
type ExternalMDSession struct {
	app              *App
	st               *state.AppState
	filePath         string
	fileName         string
	parentDir        string
	displayParentDir string
	hooks            ExternalMDHooks
	editor           contracts.BlockEditorHandle
	toaster          *design.Toaster

	mu                  sync.Mutex
	closed              bool
	loadErr             string
	useCRLF             bool
	frontmatter         externalFrontmatter
	initialJSON         json.RawMessage
	lastSavedJSON       json.RawMessage
	dirty               bool
	lastSavedAt         time.Time
	saveToastShow       bool
	saveToastUntil      time.Time
	localImages         map[string]*externalLocalImage
	localBitmaps        map[externalBitmapKey]*ui.Bitmap
	importedNoteID      string
	importedFolderLabel string
	extVer              uint64

	// UI-thread popover state
	folderMenuOpen bool
	folderMenuRect ui.Rect
}

// NewExternalMDSession creates an independent standalone document window session for filePath.
// It loads filePath directly from disk without touching Mote's SQLite workspace database.
func (a *App) NewExternalMDSession(filePath string, hooks ExternalMDHooks) *ExternalMDSession {
	cleanPath := strings.TrimSpace(filePath)
	if cleanPath != "" {
		if abs, err := filepath.Abs(cleanPath); err == nil {
			cleanPath = abs
		}
		cleanPath = filepath.Clean(cleanPath)
	}
	parent := filepath.Dir(cleanPath)
	s := &ExternalMDSession{
		app:              a,
		st:               a.st,
		filePath:         cleanPath,
		fileName:         filepath.Base(cleanPath),
		parentDir:        parent,
		displayParentDir: abbreviateHomeDir(parent),
		hooks:            hooks,
		toaster:          design.NewToaster(),
		localImages:      make(map[string]*externalLocalImage),
		localBitmaps:     make(map[externalBitmapKey]*ui.Bitmap),
	}
	s.editor = editor.New(s.buildEditorDeps())
	s.loadFromDisk()
	a.registerExternalMDSession(s)
	return s
}

func (s *ExternalMDSession) editorDocID() string {
	return "extmd:" + s.filePath
}

func (s *ExternalMDSession) buildEditorDeps() contracts.BlockEditorDeps {
	deps := s.app.buildEditorDeps()
	deps.Invalidate = s.invalidate
	deps.GetBlobBitmap = func(sha string, maxSide int) *ui.Bitmap {
		if bmp := s.getLocalImageBitmap(sha, maxSide); bmp != nil {
			return bmp
		}
		if s.st != nil {
			return s.st.GetBlobBitmap(sha, maxSide)
		}
		return nil
	}
	deps.OnBlockDeleted = func(label string, undo func()) {
		if strings.TrimSpace(label) == "" {
			label = "block"
		}
		t := design.NewToast(design.ToastInfo, "Deleted "+label)
		if undo != nil {
			t.Action("Undo", undo)
		}
		s.toaster.Show(t)
		s.invalidate()
	}
	// External standalone document sessions never auto-mutate Mote's SQLite workspace!
	deps.OnOpenNoteLink = func(targetID, label, heading string) {
		id := strings.TrimSpace(targetID)
		if id != "" && s.st != nil {
			if _, ok := s.st.FindNote(id); ok {
				if s.hooks.OpenNoteInMainWindow != nil {
					s.hooks.OpenNoteInMainWindow(id)
				} else if s.app != nil {
					s.app.FocusPinnedNoteInMain(id)
				}
			}
		}
	}
	deps.OnCreateAndLink = func(_ string) (string, string, error) {
		return "", "", errors.New("save this Markdown file to Mote first to create workspace links")
	}
	deps.OnCreateWhiteboard = func() (string, string, error) {
		return "", "", errors.New("save this Markdown file to Mote first to embed a canvas")
	}
	deps.OnCreateCollection = func() (string, string, error) {
		return "", "", errors.New("save this Markdown file to Mote first to embed a collection")
	}
	deps.OnCreateComment = func(_ string, _ noteops.CreateCommentInput) (*model.CommentThread, error) {
		return nil, errors.New("save this Markdown file to Mote first to add comments")
	}
	deps.OnUploadBlob = func(filename, mimeType string, data []byte) (*contracts.UploadedBlob, error) {
		// Keep pasted/dropped images strictly in-memory for this standalone session until Save to Mote.
		if len(data) == 0 {
			return nil, errors.New("empty image payload")
		}
		sum := sha256.Sum256(data)
		sha := hex.EncodeToString(sum[:])
		var wPtr, hPtr *int
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
			w, h := cfg.Width, cfg.Height
			wPtr, hPtr = &w, &h
		}
		rawTarget := strings.TrimSpace(filename)
		if rawTarget == "" {
			rawTarget = "assets/" + sha
		}
		cp := append([]byte(nil), data...)
		s.mu.Lock()
		s.localImages[sha] = &externalLocalImage{
			SHA256:    sha,
			RawTarget: rawTarget,
			MimeType:  mimeType,
			Data:      cp,
			Width:     wPtr,
			Height:    hPtr,
		}
		s.mu.Unlock()
		return &contracts.UploadedBlob{
			SHA256:    sha,
			MimeType:  mimeType,
			SizeBytes: int64(len(cp)),
			Width:     wPtr,
			Height:    hPtr,
		}, nil
	}
	return deps
}

func (s *ExternalMDSession) invalidate() {
	if s.hooks.Invalidate != nil {
		s.hooks.Invalidate()
	}
	if s.st != nil {
		s.st.Invalidate()
	}
}

func (s *ExternalMDSession) loadFromDisk() {
	if s.filePath == "" {
		s.mu.Lock()
		s.loadErr = "No Markdown file path provided."
		s.mu.Unlock()
		return
	}
	rawBytes, err := os.ReadFile(s.filePath)
	if err != nil {
		s.mu.Lock()
		s.loadErr = err.Error()
		s.initialJSON = tiptap.EmptyDocBytes()
		s.lastSavedJSON = append(json.RawMessage(nil), s.initialJSON...)
		s.dirty = false
		s.mu.Unlock()
		if s.editor != nil {
			s.editor.SetDocument(s.editorDocID(), tiptap.EmptyDocBytes())
		}
		return
	}

	raw := string(rawBytes)
	useCRLF := strings.Contains(raw, "\r\n")
	fm, bodyMD := splitExternalFrontmatter(raw)

	localImgs := make(map[string]*externalLocalImage)
	docJSON := tiptap.MarkdownToDocBytesWithImages(bodyMD, func(rawTarget, alt string) *tiptap.ImageNodeAttrs {
		return resolveDiskImageInMemory(s.parentDir, rawTarget, alt, localImgs)
	})
	if len(bytes.TrimSpace(docJSON)) == 0 {
		docJSON = tiptap.EmptyDocBytes()
	}

	s.mu.Lock()
	s.loadErr = ""
	s.useCRLF = useCRLF
	s.frontmatter = fm
	s.localImages = localImgs
	s.localBitmaps = make(map[externalBitmapKey]*ui.Bitmap)
	s.initialJSON = append(json.RawMessage(nil), docJSON...)
	s.lastSavedJSON = append(json.RawMessage(nil), docJSON...)
	s.dirty = false
	s.extVer++
	s.mu.Unlock()

	if s.editor != nil {
		s.editor.SetDocument(s.editorDocID(), docJSON)
	}
	s.invalidate()
}

// ReloadFromDisk reloads the external Markdown file from disk, discarding unsaved in-memory edits.
func (s *ExternalMDSession) ReloadFromDisk() {
	s.loadFromDisk()
}

// FilePath returns the absolute disk path bound to this standalone session.
func (s *ExternalMDSession) FilePath() string { return s.filePath }

// FileName returns the base filename (e.g. "readme.md").
func (s *ExternalMDSession) FileName() string { return s.fileName }

// Editor returns the independent BlockEditorHandle owned by this session.
func (s *ExternalMDSession) Editor() contracts.BlockEditorHandle { return s.editor }

// IsDirty reports whether unsaved edits exist relative to the file on disk.
func (s *ExternalMDSession) IsDirty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dirty
}

// LoadError returns any error encountered while reading the file from disk.
func (s *ExternalMDSession) LoadError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadErr
}

// ImportedNoteID returns the Mote note ID once this file has been saved into Mote (empty beforehand).
func (s *ExternalMDSession) ImportedNoteID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.importedNoteID
}

// DisplayTitle resolves the human-readable title for this document:
// YAML frontmatter title -> leading H1 heading in editor -> filename stem without Markdown extension.
func (s *ExternalMDSession) DisplayTitle() string {
	var docJSON json.RawMessage
	if s.editor != nil {
		docJSON = s.editor.GetDocumentJSON()
	}
	s.mu.Lock()
	fmTitle := strings.TrimSpace(s.frontmatter.Title)
	if len(docJSON) == 0 {
		docJSON = s.initialJSON
	}
	s.mu.Unlock()

	if fmTitle != "" {
		return fmTitle
	}
	if h1, ok := extractLeadingH1Text(docJSON); ok && h1 != "" {
		return h1
	}
	return externalFileStem(s.fileName)
}

// Close releases in-memory caches and unregisters this session from shell.App.
// Unlike PinnedNoteSession, Close does NOT silently overwrite the user's disk file.
func (s *ExternalMDSession) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	clear(s.localBitmaps)
	s.mu.Unlock()

	if s.app != nil {
		s.app.unregisterExternalMDSession(s)
	}
}

func (s *ExternalMDSession) onEditorChange(ch contracts.EditorChange) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	same := bytes.Equal(normalizedNoteJSON(ch.ContentJSON), normalizedNoteJSON(s.lastSavedJSON))
	changedDirty := s.dirty != !same
	s.dirty = !same
	s.mu.Unlock()

	if changedDirty {
		s.invalidate()
	}
}

func (s *ExternalMDSession) assetURLForDisk(sha string) string {
	clean := strings.ToLower(strings.TrimSpace(sha))
	s.mu.Lock()
	img := s.localImages[clean]
	s.mu.Unlock()
	if img != nil && strings.TrimSpace(img.RawTarget) != "" {
		return img.RawTarget
	}
	return "assets/" + clean
}

// SerializeMarkdown renders the current editor document back to lossless Markdown,
// preserving any original YAML frontmatter and local relative image paths verbatim.
func (s *ExternalMDSession) SerializeMarkdown() string {
	if s.editor != nil {
		s.editor.Flush()
	}
	var docJSON json.RawMessage
	if s.editor != nil {
		docJSON = s.editor.GetDocumentJSON()
	}
	s.mu.Lock()
	fmRaw := s.frontmatter.Raw
	useCRLF := s.useCRLF
	if len(docJSON) == 0 {
		docJSON = s.initialJSON
	}
	s.mu.Unlock()

	body := tiptap.DocToMarkdownWithAssets(docJSON, s.assetURLForDisk)
	var out string
	switch {
	case fmRaw != "" && body != "":
		out = strings.TrimRight(fmRaw, "\n") + "\n\n" + body + "\n"
	case fmRaw != "":
		out = strings.TrimRight(fmRaw, "\n") + "\n"
	case body != "":
		out = body + "\n"
	default:
		out = ""
	}
	if useCRLF && out != "" {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	return out
}

// SaveToDisk flushes the block editor AST, serializes back to lossless Markdown, writes
// atomically to the exact original filePath on disk, clears dirty state, and displays a
// calm "Saved to disk" pill toast. Never modifies Mote's SQLite database.
func (s *ExternalMDSession) SaveToDisk() error {
	if s.filePath == "" {
		return errors.New("no file path bound to session")
	}
	if s.editor != nil {
		s.editor.Flush()
	}
	docJSON := tiptap.EmptyDocBytes()
	if s.editor != nil {
		if raw := s.editor.GetDocumentJSON(); len(bytes.TrimSpace(raw)) > 0 {
			docJSON = raw
		}
	}

	md := s.SerializeMarkdown()
	if err := writeFileAtomically(s.filePath, []byte(md)); err != nil {
		s.toaster.Show(design.NewToast(design.ToastError, "Failed to save file").Description(err.Error()))
		s.invalidate()
		return err
	}

	s.mu.Lock()
	s.loadErr = ""
	s.lastSavedJSON = append(json.RawMessage(nil), docJSON...)
	s.dirty = false
	s.lastSavedAt = time.Now()
	s.saveToastShow = true
	s.saveToastUntil = time.Time{}
	s.mu.Unlock()

	s.invalidate()
	return nil
}

// SaveToMote imports the external Markdown document (including any current in-memory edits
// and all referenced local relative images uploaded into blob.Service) into Mote's SQLite
// workspace library, optionally into folderID (nil = Home/root). Refreshes AppState so the
// main Mote window reflects the newly archived note immediately.
func (s *ExternalMDSession) SaveToMote(folderID *string) (string, error) {
	s.mu.Lock()
	if s.importedNoteID != "" {
		id := s.importedNoteID
		s.mu.Unlock()
		return id, nil
	}
	s.mu.Unlock()

	if s.st == nil || s.st.NoteOps() == nil {
		err := errors.New("workspace note service unavailable")
		s.toaster.Show(design.NewToast(design.ToastError, "Failed to save to Mote").Description(err.Error()))
		s.invalidate()
		return "", err
	}
	if s.editor != nil {
		s.editor.Flush()
	}

	docJSON := tiptap.EmptyDocBytes()
	if s.editor != nil {
		if raw := s.editor.GetDocumentJSON(); len(bytes.TrimSpace(raw)) > 0 {
			docJSON = raw
		}
	}

	s.mu.Lock()
	fm := s.frontmatter
	localCopy := make(map[string]*externalLocalImage, len(s.localImages))
	for k, v := range s.localImages {
		localCopy[k] = v
	}
	s.mu.Unlock()

	ctx := context.Background()
	blobSvc := s.st.BlobService()
	uploadedSHAs := make(map[string]struct{})
	shaRemap := make(map[string]string)

	// 1. Upload all local relative images already materialized as moteImage blocks in the AST.
	if blobSvc != nil {
		_, _, _, blobHashes := tiptap.ExtractProjection(docJSON)
		for _, sha := range blobHashes {
			img, ok := localCopy[sha]
			if !ok || img == nil {
				continue
			}
			var data []byte
			if img.AbsPath != "" {
				if fresh, err := os.ReadFile(img.AbsPath); err == nil && len(fresh) > 0 {
					data = fresh
				}
			}
			if len(data) == 0 {
				data = img.Data
			}
			if len(data) == 0 {
				continue
			}
			res, err := blobSvc.Upload(ctx, img.MimeType, bytes.NewReader(data), img.Width, img.Height)
			if err != nil {
				continue
			}
			uploadedSHAs[res.SHA256] = struct{}{}
			if res.SHA256 != sha {
				shaRemap[sha] = res.SHA256
			}
		}
	}

	importDocJSON := append(json.RawMessage(nil), docJSON...)
	if len(shaRemap) > 0 {
		importDocJSON = remapDocImageSHAs(importDocJSON, shaRemap)
	}

	// 2. If the user typed any brand-new relative Markdown image syntax (e.g. ![alt](img.png))
	// during editing, resolve and upload those local images into blobSvc as well.
	if blobSvc != nil && bytes.Contains(importDocJSON, []byte("![")) {
		curMD := tiptap.DocToMarkdownWithAssets(importDocJSON, func(sha string) string {
			clean := strings.ToLower(strings.TrimSpace(sha))
			if img, ok := localCopy[clean]; ok && img != nil && img.AbsPath != "" && img.RawTarget != "" {
				return img.RawTarget
			}
			return "assets/" + clean
		})
		importDocJSON = tiptap.MarkdownToDocBytesWithImages(curMD, func(rawTarget, alt string) *tiptap.ImageNodeAttrs {
			// Preserve already-uploaded CAS references directly.
			if strings.HasPrefix(rawTarget, "assets/") {
				cand := strings.ToLower(strings.TrimPrefix(rawTarget, "assets/"))
				if meta, err := blobSvc.GetMetadata(ctx, cand); err == nil && meta != nil {
					return &tiptap.ImageNodeAttrs{
						SHA256:  meta.SHA256,
						Caption: strings.TrimSpace(alt),
						Width:   meta.Width,
						Height:  meta.Height,
					}
				}
			}
			localImg := loadLocalImageFromDisk(s.parentDir, rawTarget)
			if localImg == nil || len(localImg.Data) == 0 {
				return nil
			}
			res, err := blobSvc.Upload(ctx, localImg.MimeType, bytes.NewReader(localImg.Data), localImg.Width, localImg.Height)
			if err != nil {
				return nil
			}
			uploadedSHAs[res.SHA256] = struct{}{}
			caption := strings.TrimSpace(alt)
			if isAllDigits(caption) {
				caption = ""
			}
			return &tiptap.ImageNodeAttrs{
				SHA256:  res.SHA256,
				Caption: caption,
				Width:   res.Width,
				Height:  res.Height,
			}
		})
	}

	// 3. Determine imported note title and avoid duplicating a leading H1 when title came from it.
	title := strings.TrimSpace(fm.Title)
	titleFromH1 := false
	if title == "" {
		if h1, ok := extractLeadingH1Text(importDocJSON); ok && h1 != "" {
			title = h1
			titleFromH1 = true
		}
	}
	if title == "" {
		title = externalFileStem(s.fileName)
	}
	if titleFromH1 {
		importDocJSON = stripLeadingH1IfHasBody(importDocJSON)
	}

	// 4. Merge frontmatter tags and inline #tags from the document body.
	inlineTags := noteops.ExtractInlineTags(tiptap.DocToMarkdown(importDocJSON))
	mergedTags := noteops.MergeTagLists(fm.Tags, inlineTags)

	var cleanFolderID *string
	destLabel := "Home"
	if folderID != nil {
		if fid := strings.TrimSpace(*folderID); fid != "" {
			cleanFolderID = &fid
			if info, ok := s.st.FindFolder(fid); ok && strings.TrimSpace(info.Name) != "" {
				destLabel = info.Name
			} else {
				destLabel = "Folder"
			}
		}
	}

	created, err := s.st.NoteOps().CreateNote(ctx, noteops.CreateNoteInput{
		Title:       title,
		ContentJSON: importDocJSON,
		FolderID:    cleanFolderID,
		Tags:        mergedTags,
		Pinned:      model.FlexBool(fm.Pinned),
	})
	if err != nil {
		s.toaster.Show(design.NewToast(design.ToastError, "Failed to save to Mote").Description(err.Error()))
		s.invalidate()
		return "", err
	}

	// Synchronously refresh AppState so the main Mote window shows the archived note immediately.
	_ = s.st.Refresh(ctx)

	s.mu.Lock()
	s.importedNoteID = created.ID
	s.importedFolderLabel = destLabel
	s.mu.Unlock()
	s.folderMenuOpen = false

	desc := "Archived into " + destLabel
	if n := len(uploadedSHAs); n == 1 {
		desc += " · 1 local image imported"
	} else if n > 1 {
		desc += fmt.Sprintf(" · %d local images imported", n)
	}
	t := design.NewToast(design.ToastSuccess, "Saved to Mote").
		Description(desc).
		Action("Open", func() { s.OpenImportedInMain() })
	s.toaster.Show(t)
	s.invalidate()
	return created.ID, nil
}

// OpenImportedInMain focuses the main Mote window directly on the note created by SaveToMote.
func (s *ExternalMDSession) OpenImportedInMain() {
	noteID := s.ImportedNoteID()
	if noteID == "" {
		return
	}
	if s.hooks.OpenNoteInMainWindow != nil {
		s.hooks.OpenNoteInMainWindow(noteID)
		return
	}
	if s.app != nil {
		s.app.FocusPinnedNoteInMain(noteID)
	}
}

func (s *ExternalMDSession) getLocalImageBitmap(sha string, maxSide int) *ui.Bitmap {
	clean := strings.ToLower(strings.TrimSpace(sha))
	if clean == "" {
		return nil
	}
	if maxSide < 0 {
		maxSide = 0
	}
	key := externalBitmapKey{sha256: clean, maxSide: maxSide}

	s.mu.Lock()
	if bmp, ok := s.localBitmaps[key]; ok {
		s.mu.Unlock()
		return bmp
	}
	img := s.localImages[clean]
	s.mu.Unlock()

	if img == nil || len(img.Data) == 0 {
		return nil
	}

	var (
		bmp *ui.Bitmap
		err error
	)
	if maxSide > 0 {
		bmp, err = ui.DecodeBitmapScaled(img.Data, maxSide)
	} else {
		bmp, err = ui.DecodeBitmap(img.Data)
	}
	if err != nil || bmp == nil {
		return nil
	}

	s.mu.Lock()
	if !s.closed {
		s.localBitmaps[key] = bmp
	}
	s.mu.Unlock()
	return bmp
}

func (s *ExternalMDSession) dismissOverlaysOrToasts() {
	if s.folderMenuOpen {
		s.folderMenuOpen = false
		s.invalidate()
		return
	}
	s.mu.Lock()
	s.saveToastShow = false
	s.saveToastUntil = time.Time{}
	s.mu.Unlock()
	s.toaster.DismissFront()
	s.invalidate()
}

// --- Standalone External Markdown Window UI ---

func extMDHeaderLeftInset(c *ui.Context) float32 {
	bar := c.TitleBar()
	if bar.Left > 0 {
		return bar.Left + 12
	}
	if theme.TrafficLightsW > 20 {
		// Calibrated for macOS TrafficLightPosition{X: 16, Y: 18}.
		return 78
	}
	return 16
}

// View renders the complete standalone external Markdown document window with calm 48pt topbar,
// "Save to Mote" split import control, full BlockEditor canvas, and status pills.
func (s *ExternalMDSession) View(c *ui.Context) {
	if s.st != nil {
		s.st.ApplyTheme(c)
	}
	theme.SetNativeHeaderSupported(c.Vibrancy())

	prefs := state.DefaultUIPrefs()
	var snap state.WorkspaceSnapshot
	if s.st != nil {
		prefs = s.st.Prefs()
		snap = s.st.Snapshot()
	}

	isGlass := theme.IsGlassSurface()
	dark := theme.Dark()

	// Root surface background matching Mote's Apple Glass vibrancy / Crafted Minimal editorial paper.
	if isGlass {
		if c.Vibrancy() && !theme.OpaqueWindow() {
			c.Root().Background(ui.Transparent)
		} else {
			c.Root().Background(design.Pick(0xfbfcfe, 0x161a24))
		}
	} else {
		c.Root().Background(design.ColorBackground())
	}

	root := ui.Column(c).Key("extmd-root-" + s.filePath).Fill()
	if isGlass {
		useVibrant := c.Vibrancy() && !theme.OpaqueWindow()
		alphaMul := float32(1.0)
		if useVibrant {
			alphaMul = 0.88
		}
		root.Draw(func(p *ui.Painter, r ui.Rect) {
			if dark {
				p.Fill(r, design.Alpha(theme.Hex(0x161a24), alphaMul), 0)
				p.FillGradient(r, ui.LinearGradient{
					Angle: 180,
					Stops: []ui.GradientStop{
						{Color: theme.RGBF(58, 96, 174, 0.11*alphaMul), At: 0.0},
						{Color: theme.RGBF(58, 96, 174, 0.02*alphaMul), At: 0.30},
						{Color: ui.Transparent, At: 0.60},
					},
				}, 0)
			} else {
				p.Fill(r, design.Alpha(theme.Hex(0xfbfcfe), alphaMul), 0)
				p.FillGradient(r, ui.LinearGradient{
					Angle: 180,
					Stops: []ui.GradientStop{
						{Color: theme.RGBF(214, 230, 250, 0.20*alphaMul), At: 0.0},
						{Color: theme.RGBF(214, 230, 250, 0.04*alphaMul), At: 0.30},
						{Color: ui.Transparent, At: 0.60},
					},
				}, 0)
			}
		})
	} else {
		root.Background(design.ColorBackground())
	}

	s.mu.Lock()
	loadErr := s.loadErr
	dirty := s.dirty
	importedID := s.importedNoteID
	importedFolder := s.importedFolderLabel
	initialJSON := append(json.RawMessage(nil), s.initialJSON...)
	extVer := s.extVer
	s.mu.Unlock()

	savedThisFrame := false
	triggerDiskSave := func() {
		if savedThisFrame || loadErr != "" {
			return
		}
		savedThisFrame = true
		_ = s.SaveToDisk()
	}

	root.Children(func() {
		// 1. Calm 48pt Draggable Topbar (traffic-light cleared)
		s.renderHeader(c, isGlass, loadErr != "", dirty, importedID, importedFolder, triggerDiskSave)

		// 2. Document Body: Error state OR full BlockEditor canvas (Compact: false)
		if loadErr != "" {
			s.renderLoadErrorState(c, loadErr)
		} else {
			s.renderEditorCanvas(c, snap, prefs, initialJSON, extVer)
		}
	})

	// 3. Optional Destination Folder Picker Popover for "Save to Mote ▾"
	if s.folderMenuOpen && importedID == "" {
		s.renderFolderPickerPopover(c, snap)
	}

	// 4. Keyboard shortcuts (⌘S writes to disk; Esc closes popover / dismisses toast)
	if !savedThisFrame && loadErr == "" && c.Shortcut(ui.Cmd, ui.KeyS) {
		triggerDiskSave()
	}
	if c.Shortcut(0, ui.KeyEscape) {
		s.dismissOverlaysOrToasts()
	}

	// 5. Calm bottom "Saved to disk" pill toast + per-window Toaster
	s.renderSavedDiskToast(c, isGlass)
	s.toaster.Render(c)
}

func (s *ExternalMDSession) renderHeader(
	c *ui.Context,
	isGlass bool,
	hasLoadErr bool,
	dirty bool,
	importedID string,
	importedFolder string,
	triggerDiskSave func(),
) {
	btnRadius := design.SurfaceRadiusControl()
	if isGlass {
		btnRadius = design.RadiusPill
	}

	ui.Row(c).Key("extmd-header").
		FillWidth().
		Height(extMDHeaderH).
		Padding(0, 14, 0, extMDHeaderLeftInset(c)).
		Gap(10).
		AlignItems(ui.Center).
		BorderWidth(0, 0, 0.5, 0).
		BorderColor(design.ColorSurfaceRim()).
		Shrink(0).
		Children(func() {
			// Left: subtle file icon + filename + muted parent folder + optional amber Unsaved dot (draggable)
			ui.Row(c).Key("extmd-file-meta").
				Gap(7).
				AlignItems(ui.Center).
				Shrink(1).
				MinWidth(0).
				DragWindow().
				Children(func() {
					design.Icon(c, "file-text", 14, design.ColorMutedForeground())

					ui.Text(c, s.fileName).
						Key("extmd-filename").
						SingleLine().
						Shrink(0).
						Font(theme.UIFamily()).
						FontSize(13).
						FontWeight(600).
						TextColor(design.ColorForeground())

					if s.displayParentDir != "" {
						ui.Text(c, s.displayParentDir).
							Key("extmd-parent-dir").
							SingleLine().
							Shrink(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(11.5).
							TextColor(design.ColorMutedForeground())
					}

					if dirty {
						ui.Row(c).Key("extmd-unsaved-badge").
							Height(20).
							Padding(0, 7, 0, 6).
							Gap(5).
							Radius(design.RadiusPill).
							Background(design.Alpha(design.Pick(0xd97706, 0xfbbf24), 0.14)).
							AlignItems(ui.Center).
							Shrink(0).
							Children(func() {
								ui.Box(c).Key("extmd-unsaved-dot").
									Size(6, 6).
									Radius(3).
									Background(design.Pick(0xd97706, 0xfbbf24)).
									Shrink(0)
								ui.Text(c, "Unsaved").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(11).
									FontWeight(500).
									TextColor(design.Pick(0xb45309, 0xfcd34d))
							})
					}
				})

			// Middle: generous draggable handle
			ui.Box(c).Key("extmd-header-drag").Grow(1).FillHeight().DragWindow()

			// Right: Save (⌘S) + Primary "Save to Mote" split control (or "Saved in Mote · Open" pill)
			ui.Row(c).Key("extmd-header-actions").
				Gap(8).
				AlignItems(ui.Center).
				Shrink(0).
				Children(func() {
					if !hasLoadErr {
						saveBtn := ui.ButtonBase(c.Key("extmd-save-btn")).
							Label("Save").
							Tooltip("Save to disk (⌘S)").
							Height(28).
							Padding(0, 9, 0, 9).
							Radius(btnRadius).
							Row().
							Gap(5).
							AlignItems(ui.Center).
							Justify(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Shrink(0).
							Transition(design.WithMotion(c, design.TransitionColors())).
							OnClick(triggerDiskSave)

						saveFg := design.ColorMutedForeground()
						if dirty {
							saveFg = design.ColorForeground()
							if saveBtn.Hovered() {
								saveBtn.Background(design.ColorAccent()).Border(0.5, design.ColorBorder())
							} else {
								saveBtn.Background(design.ColorSurfaceSubtle()).Border(0.5, design.ColorCardBorder())
							}
						} else if saveBtn.Hovered() {
							saveBtn.Background(design.ColorWashHover())
							saveFg = design.ColorForeground()
						}
						if saveBtn.Pressed() {
							saveBtn.Translate(0, 1)
						}
						saveBtn.Children(func() {
							design.Icon(c, "save", 13, saveFg)
							ui.Text(c, "Save").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(12).
								FontWeight(500).
								TextColor(saveFg)
							ui.Text(c, "⌘S").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(10.5).
								TextColor(design.Alpha(saveFg, 0.72))
						})
					}

					if importedID != "" {
						// Post-import state: calm confirmation pill to jump straight to the archived note in Mote.
						tip := "Open imported note in Mote"
						if importedFolder != "" {
							tip = "Open imported note in Mote (" + importedFolder + ")"
						}
						openBtn := ui.ButtonBase(c.Key("extmd-open-in-mote-btn")).
							Label("Saved in Mote · Open").
							Tooltip(tip).
							Height(28).
							Padding(0, 10, 0, 10).
							Radius(btnRadius).
							Row().
							Gap(6).
							AlignItems(ui.Center).
							Justify(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Shrink(0).
							Transition(design.WithMotion(c, design.TransitionColors())).
							OnClick(func() { s.OpenImportedInMain() })

						checkCol := design.Pick(0x16a34a, 0x4ade80)
						pillBg := design.Alpha(checkCol, 0.12)
						if openBtn.Hovered() {
							pillBg = design.Alpha(checkCol, 0.20)
						}
						openBtn.Background(pillBg).Border(0.5, design.Alpha(checkCol, 0.34))
						if openBtn.Pressed() {
							openBtn.Translate(0, 1)
						}
						openBtn.Children(func() {
							design.Icon(c, "check", 13, checkCol)
							ui.Text(c, "Saved in Mote · Open").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(12).
								FontWeight(500).
								TextColor(design.ColorForeground())
							design.Icon(c, "external-link", 11.5, design.ColorMutedForeground())
						})
					} else if !hasLoadErr {
						// Pre-import state: prominent calm primary/accent "Save to Mote" split button + folder picker chevron ▾
						accentFg := design.ColorBrandAccentForeground()
						splitGroup := ui.Row(c).Key("extmd-save-to-mote-split").
							Height(28).
							AlignItems(ui.Center).
							Radius(btnRadius).
							Shrink(0)
						if isGlass {
							design.ApplyShadows(splitGroup, design.ShadowXs())
						}
						splitGroup.Children(func() {
							mainBtn := ui.ButtonBase(c.Key("extmd-save-to-mote-btn")).
								Label("Save to Mote").
								Tooltip("Import this Markdown file into Mote (Home)").
								Height(28).
								Padding(0, 10, 0, 11).
								Radius(btnRadius, 0, 0, btnRadius).
								Row().
								Gap(6).
								AlignItems(ui.Center).
								Justify(ui.Center).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								Shrink(0).
								Transition(design.WithMotion(c, design.TransitionColors())).
								OnClick(func() {
									s.folderMenuOpen = false
									_, _ = s.SaveToMote(nil)
								})

							if mainBtn.Hovered() {
								mainBtn.Background(design.ColorBrandAccentHover())
							} else {
								mainBtn.Background(design.ColorBrandAccent())
							}
							if mainBtn.Pressed() {
								mainBtn.Translate(0, 1)
							}
							mainBtn.Children(func() {
								design.Icon(c, "import", 13, accentFg)
								ui.Text(c, "Save to Mote").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(12.5).
									FontWeight(500).
									TextColor(accentFg)
							})

							// Crisp subtle divider between direct save and folder picker chevron
							ui.Box(c).Key("extmd-split-sep").
								Width(1).
								Height(28).
								Background(design.ColorBrandAccent()).
								Center().
								Shrink(0).
								Children(func() {
									ui.Box(c).Width(1).Height(14).Background(design.Alpha(accentFg, 0.28))
								})

							chevBtn := ui.ButtonBase(c.Key("extmd-save-to-mote-menu-btn")).
								Label("Choose destination folder").
								Tooltip("Save to a specific Mote folder…").
								Height(28).
								Width(26).
								Radius(0, btnRadius, btnRadius, 0).
								Center().
								FocusRing(false).
								Cursor(ui.CursorPointer).
								Shrink(0).
								Transition(design.WithMotion(c, design.TransitionColors())).
								OnClick(func() {
									s.folderMenuOpen = !s.folderMenuOpen
								})

							if s.folderMenuOpen || chevBtn.Hovered() {
								chevBtn.Background(design.ColorBrandAccentHover())
							} else {
								chevBtn.Background(design.ColorBrandAccent())
							}
							chevBtn.Children(func() {
								design.Icon(c, "chevron-down", 12, accentFg)
							})
						})
						s.folderMenuRect = splitGroup.Bounds()
					}
				})
		})
}

func (s *ExternalMDSession) renderFolderPickerPopover(c *ui.Context, snap state.WorkspaceSnapshot) {
	folders := collectQuickNoteFolderOptions(snap)
	rowCount := 2 + len(folders)
	if len(folders) > 0 {
		rowCount += 1
	}
	estH := float32(rowCount)*design.MenuRowH + 24
	if estH > 300 {
		estH = 300
	}

	left, top, fitH, _ := placePopover(c, s.folderMenuRect, design.AlignEnd, design.MenuWMD, estH, 300)
	ui.Overlay(c, func() {
		design.NewPopover("extmd-folder-popover").
			Menu().
			Width(design.MenuWMD).
			Fit(fitH).
			OnClickOutside(func() { s.folderMenuOpen = false }).
			Render(c, func(c *ui.Context) {
				design.MenuLabel(c, "Save to Mote")
				design.NewMenuItem("extmd-dest-home").
					Icon("home").
					Label("Home (Root)").
					OnClick(func() {
						s.folderMenuOpen = false
						_, _ = s.SaveToMote(nil)
					}).
					Render(c)

				if len(folders) > 0 {
					design.MenuSeparator(c)
					design.MenuLabel(c, "Folders")
					for _, f := range folders {
						fid := f.id
						design.NewMenuItem("extmd-dest-folder-" + fid).
							Icon("folder").
							Label(f.label).
							OnClick(func() {
								s.folderMenuOpen = false
								target := fid
								_, _ = s.SaveToMote(&target)
							}).
							Render(c)
					}
				}
			}).
			Left(left).
			Top(top)
	})
}

func (s *ExternalMDSession) renderEditorCanvas(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	initialJSON json.RawMessage,
	extVer uint64,
) {
	pageWidth := state.NormalizePageWidth(prefs.PageWidth)
	colMaxW := NoteColumnMaxWidth(pageWidth)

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

	if len(bytes.TrimSpace(initialJSON)) == 0 {
		initialJSON = tiptap.EmptyDocBytes()
	}

	ui.Box(c).Key("extmd-canvas").
		FillWidth().
		Grow(1).
		Shrink(1).
		MinHeight(0).
		Children(func() {
			s.editor.Render(c, contracts.BlockEditorProps{
				NoteID:          s.editorDocID(),
				InitialJSON:     initialJSON,
				ExternalJSON:    initialJSON,
				ExternalVersion: extVer,
				Compact:         false,
				ReadOnly:        false,
				ShowTOC:         false,
				Placeholder:     "Start writing, or press '/' for commands…",
				Typography:      prefs.Typography,
				PageWidth:       pageWidth,
				PaperWidth:      int(colMaxW),
				Templates:       tplSummaries,
				Renderer:        s.app.renderer,
				OnChange: func(ch contracts.EditorChange) {
					s.onEditorChange(ch)
				},
				OnEscape: func() {
					s.dismissOverlaysOrToasts()
				},
			})
		})
}

func (s *ExternalMDSession) renderLoadErrorState(c *ui.Context, errMsg string) {
	ui.Column(c).Key("extmd-error-state").
		FillWidth().
		Grow(1).
		Center().
		Padding(28).
		Gap(10).
		Children(func() {
			design.Icon(c, "file-text", 30, design.ColorMutedForeground())
			ui.Text(c, "Could not open Markdown file").
				Font(theme.UIFamily()).
				FontSize(15).
				FontWeight(600).
				TextColor(design.ColorForeground())
			ui.Text(c, errMsg).
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				TextColor(design.ColorMutedForeground())

			ui.Row(c).Key("extmd-error-actions").
				Margin(8, 0, 0, 0).
				Gap(8).
				AlignItems(ui.Center).
				Children(func() {
					design.OutlineButton("extmd-retry-btn").
						Size(design.ButtonSm).
						Label("Retry").
						OnClick(func() { s.ReloadFromDisk() }).
						Render(c)
					if s.hooks.CloseWindow != nil {
						design.OutlineButton("extmd-error-close-btn").
							Size(design.ButtonSm).
							Label("Close").
							OnClick(func() { s.hooks.CloseWindow() }).
							Render(c)
					}
				})
		})
}

func (s *ExternalMDSession) renderSavedDiskToast(c *ui.Context, isGlass bool) {
	now := c.Now()
	s.mu.Lock()
	show := s.saveToastShow
	until := s.saveToastUntil
	if show && until.IsZero() {
		until = now.Add(1800 * time.Millisecond)
		s.saveToastUntil = until
	}
	if show && !now.Before(until) {
		s.saveToastShow = false
		s.saveToastUntil = time.Time{}
		show = false
	}
	s.mu.Unlock()

	if !show {
		return
	}
	if rem := until.Sub(now); rem > 0 {
		c.After(rem)
	}

	ui.Overlay(c, func() {
		ui.Box(c).Key("extmd-saved-toast-wrap").
			Absolute().
			Bottom(16).
			Left(0).
			Right(0).
			AlignItems(ui.Center).
			PassThrough().
			Children(func() {
				pillBg := design.ColorPopover()
				if isGlass {
					pillBg = design.ColorSurfaceGlassPill()
				}
				pill := ui.Row(c).Key("extmd-saved-toast-pill").
					Height(28).
					Padding(0, 12, 0, 10).
					Gap(6).
					Radius(design.RadiusPill).
					Background(pillBg).
					Border(0.5, design.ColorCardBorder()).
					AlignItems(ui.Center).
					PassThrough()
				design.ApplyShadows(pill, design.ShadowSm())
				pill.Children(func() {
					design.Icon(c, "check", 13, design.Pick(0x16a34a, 0x4ade80))
					ui.Text(c, "Saved to disk").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(12).
						FontWeight(500).
						TextColor(design.ColorForeground())
				})
			})
	})
}

// --- Pure Helpers for External Markdown Frontmatter, Images, Titles & Atomic Save ---

func abbreviateHomeDir(dir string) string {
	clean := strings.TrimSpace(dir)
	if clean == "" {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cleanHome := filepath.Clean(home)
		if clean == cleanHome {
			return "~"
		}
		prefix := cleanHome + string(filepath.Separator)
		if strings.HasPrefix(clean, prefix) {
			return "~" + string(filepath.Separator) + strings.TrimPrefix(clean, prefix)
		}
	}
	return clean
}

func externalFileStem(filename string) string {
	base := strings.TrimSpace(filepath.Base(strings.TrimSpace(filename)))
	ext := strings.ToLower(filepath.Ext(base))
	switch ext {
	case ".md", ".markdown", ".mdown", ".mkd":
		base = base[:len(base)-len(ext)]
	}
	base = strings.TrimSpace(base)
	if base == "" {
		return "Untitled"
	}
	return base
}

func splitExternalFrontmatter(raw string) (externalFrontmatter, string) {
	normalized := strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	normalized = strings.TrimPrefix(normalized, "\uFEFF")

	if !strings.HasPrefix(normalized, "---\n") && normalized != "---" {
		return externalFrontmatter{}, normalized
	}
	lines := strings.Split(normalized, "\n")
	closeIdx := -1
	for i := 1; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if t == "---" || t == "..." {
			closeIdx = i
			break
		}
	}
	if closeIdx == -1 {
		return externalFrontmatter{}, normalized
	}

	fm := externalFrontmatter{
		Raw: strings.Join(lines[:closeIdx+1], "\n"),
	}
	inTagsList := false
	for i := 1; i < closeIdx; i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if inTagsList && strings.HasPrefix(trimmed, "-") {
			item := strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))
			if tag := cleanExtYAMLTag(unquoteExtYAMLScalar(item)); tag != "" {
				fm.Tags = append(fm.Tags, tag)
			}
			continue
		}
		colonIdx := strings.IndexByte(line, ':')
		if colonIdx <= 0 {
			inTagsList = false
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:colonIdx]))
		val := strings.TrimSpace(line[colonIdx+1:])
		inTagsList = false
		switch key {
		case "title":
			fm.Title = unquoteExtYAMLScalar(val)
		case "pinned":
			fm.Pinned = strings.EqualFold(unquoteExtYAMLScalar(val), "true")
		case "tags", "tag":
			if val == "" {
				inTagsList = true
				continue
			}
			fm.Tags = append(fm.Tags, parseExtYAMLInlineList(val)...)
		}
	}

	body := strings.Join(lines[closeIdx+1:], "\n")
	body = strings.TrimLeft(body, "\n")
	return fm, body
}

func parseExtYAMLInlineList(raw string) []string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = strings.TrimSpace(s[1 : len(s)-1])
		if s == "" {
			return nil
		}
	}
	var out []string
	for _, part := range strings.Split(s, ",") {
		if tag := cleanExtYAMLTag(unquoteExtYAMLScalar(part)); tag != "" {
			out = append(out, tag)
		}
	}
	return out
}

func unquoteExtYAMLScalar(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var out string
		if err := json.Unmarshal([]byte(s), &out); err == nil {
			return strings.TrimSpace(out)
		}
		return strings.TrimSpace(s[1 : len(s)-1])
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.TrimSpace(strings.ReplaceAll(s[1:len(s)-1], "''", "'"))
	}
	return s
}

func cleanExtYAMLTag(s string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "#"))
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func loadLocalImageFromDisk(baseDir, rawTarget string) *externalLocalImage {
	trimmed := strings.TrimSpace(rawTarget)
	if trimmed == "" {
		return nil
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "data:") {
		return nil
	}

	cleanTarget := trimmed
	if idx := strings.IndexAny(cleanTarget, "#?"); idx >= 0 {
		cleanTarget = cleanTarget[:idx]
	}
	if unescaped, err := url.PathUnescape(cleanTarget); err == nil && unescaped != "" {
		cleanTarget = unescaped
	}
	cleanTarget = strings.TrimSpace(cleanTarget)
	if cleanTarget == "" {
		return nil
	}

	ext := strings.ToLower(filepath.Ext(cleanTarget))
	mimeType, supported := externalImageMimeByExt[ext]
	if !supported {
		return nil
	}

	var candidates []string
	nativeRel := filepath.FromSlash(cleanTarget)
	if filepath.IsAbs(nativeRel) {
		candidates = append(candidates, filepath.Clean(nativeRel))
	} else {
		candidates = append(candidates, filepath.Clean(filepath.Join(baseDir, nativeRel)))
		// Obsidian-style bare filename fallback under ./assets/<name>
		if !strings.Contains(cleanTarget, "/") && !strings.Contains(cleanTarget, `\`) {
			candidates = append(candidates, filepath.Clean(filepath.Join(baseDir, "assets", nativeRel)))
		}
	}

	var matchedPath string
	for _, cand := range candidates {
		info, err := os.Stat(cand)
		if err == nil && info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= maxExternalImageBytes {
			matchedPath = cand
			break
		}
	}
	if matchedPath == "" {
		return nil
	}

	data, err := os.ReadFile(matchedPath)
	if err != nil || len(data) == 0 || int64(len(data)) > maxExternalImageBytes {
		return nil
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])

	var wPtr, hPtr *int
	if cfg, _, decErr := image.DecodeConfig(bytes.NewReader(data)); decErr == nil && cfg.Width > 0 && cfg.Height > 0 {
		w, h := cfg.Width, cfg.Height
		wPtr, hPtr = &w, &h
	}

	return &externalLocalImage{
		SHA256:    sha,
		RawTarget: trimmed,
		AbsPath:   matchedPath,
		MimeType:  mimeType,
		Data:      data,
		Width:     wPtr,
		Height:    hPtr,
	}
}

func resolveDiskImageInMemory(
	baseDir, rawTarget, alt string,
	out map[string]*externalLocalImage,
) *tiptap.ImageNodeAttrs {
	img := loadLocalImageFromDisk(baseDir, rawTarget)
	if img == nil {
		return nil
	}
	if out != nil {
		if _, exists := out[img.SHA256]; !exists {
			out[img.SHA256] = img
		}
	}
	caption := strings.TrimSpace(alt)
	if isAllDigits(caption) {
		caption = ""
	}
	return &tiptap.ImageNodeAttrs{
		SHA256:  img.SHA256,
		Caption: caption,
		Width:   img.Width,
		Height:  img.Height,
	}
}

func extractLeadingH1Text(docJSON []byte) (string, bool) {
	if len(bytes.TrimSpace(docJSON)) == 0 {
		return "", false
	}
	var doc struct {
		Type    string `json:"type"`
		Content []struct {
			Type    string         `json:"type"`
			Attrs   map[string]any `json:"attrs"`
			Content []any          `json:"content"`
		} `json:"content"`
	}
	if err := json.Unmarshal(docJSON, &doc); err != nil || len(doc.Content) == 0 {
		return "", false
	}
	first := doc.Content[0]
	if first.Type != "heading" {
		return "", false
	}
	level := 0
	if v, ok := first.Attrs["level"].(float64); ok {
		level = int(v)
	}
	if level != 1 {
		return "", false
	}
	var b strings.Builder
	collectRawInlineText(first.Content, &b)
	text := strings.TrimSpace(b.String())
	if text == "" {
		return "", false
	}
	return text, true
}

func collectRawInlineText(nodes []any, b *strings.Builder) {
	for _, raw := range nodes {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if t, ok := m["text"].(string); ok {
			b.WriteString(t)
		}
		if children, ok := m["content"].([]any); ok {
			collectRawInlineText(children, b)
		}
	}
}

func stripLeadingH1IfHasBody(docJSON []byte) json.RawMessage {
	var doc map[string]any
	if err := json.Unmarshal(docJSON, &doc); err != nil {
		return docJSON
	}
	content, ok := doc["content"].([]any)
	if !ok || len(content) <= 1 {
		return docJSON
	}
	first, ok := content[0].(map[string]any)
	if !ok || first["type"] != "heading" {
		return docJSON
	}
	attrs, _ := first["attrs"].(map[string]any)
	if lvl, _ := attrs["level"].(float64); int(lvl) != 1 {
		return docJSON
	}
	doc["content"] = content[1:]
	out, err := json.Marshal(doc)
	if err != nil {
		return docJSON
	}
	return out
}

func remapDocImageSHAs(docJSON []byte, remap map[string]string) json.RawMessage {
	if len(remap) == 0 {
		return docJSON
	}
	var doc any
	if err := json.Unmarshal(docJSON, &doc); err != nil {
		return docJSON
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if t, _ := x["type"].(string); t == "moteImage" {
				if attrs, ok := x["attrs"].(map[string]any); ok {
					if cur, ok := attrs["sha256"].(string); ok {
						if next, found := remap[strings.ToLower(strings.TrimSpace(cur))]; found && next != "" {
							attrs["sha256"] = next
						}
					}
				}
			}
			if children, ok := x["content"].([]any); ok {
				for _, child := range children {
					walk(child)
				}
			}
		case []any:
			for _, item := range x {
				walk(item)
			}
		}
	}
	walk(doc)
	out, err := json.Marshal(doc)
	if err != nil {
		return docJSON
	}
	return out
}

func writeFileAtomically(filePath string, data []byte) error {
	targetPath := filePath
	perm := os.FileMode(0o644)
	if info, err := os.Lstat(filePath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			if resolved, rErr := filepath.EvalSymlinks(filePath); rErr == nil && resolved != "" {
				targetPath = resolved
				if tInfo, sErr := os.Stat(targetPath); sErr == nil {
					perm = tInfo.Mode().Perm()
				}
			}
		} else {
			perm = info.Mode().Perm()
		}
	}

	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".mote-md-*.tmp")
	if err != nil {
		return os.WriteFile(targetPath, data, perm)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		// Non-fatal on filesystems that restrict chmod; proceed to sync+rename.
		_ = err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return os.WriteFile(targetPath, data, perm)
	}
	cleanup = false
	return nil
}
