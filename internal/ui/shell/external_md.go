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
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/editor"
	"github.com/Lynrando/Mote/internal/ui/state"
)

const (
	extMDHeaderH              float32 = 46
	extMDDiskCheckInterval            = 1500 * time.Millisecond
	extMDDirtyVerifyDebounce          = 600 * time.Millisecond
	maxExternalDiskCheckBytes int64   = 50 << 20
	maxExternalImageBytes     int64   = 50 << 20 // 50 MiB safety cap for local images
	externalBitmapConcurrency         = 4
	externalPrewarmImageLimit         = 6
	externalEditorImageMax            = 1600
)

// ErrExternalFileModified is returned by SaveToDisk when the underlying file changed on disk
// after the session loaded or last saved it and the user has not confirmed overwriting that version.
var ErrExternalFileModified = errors.New("file changed on disk since it was last loaded")

type externalDiskCheckResult struct {
	changed bool
	modTime time.Time
	size    int64
	hash    [32]byte
}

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
	SetDocumentEdited    func(edited bool)
	OpenNoteInMainWindow func(noteID string)
	CloseWindow          func()
	ForceCloseWindow     func()
	Invalidate           func()
	RenderHTMLBlock      func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool
	RenderHTMLBlockState func(c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool
	OnPreviewPDF         func(sha256, filename string, pageCount int) bool
	RenderPDFView        func(c *ui.Context, sha256 string) bool
	OnClosePDFView       func()
	OnToggleAudio        func(sha256, filename string) bool
	OnSeekAudio          func(sha256 string, ratio float64)
	GetAudioState        func(sha256 string) contracts.InlineAudioState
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
	parentDirName    string
	displayParentDir string
	displayFullPath  string
	hooks            ExternalMDHooks
	editor           contracts.BlockEditorHandle
	toaster          *design.Toaster

	mu                         sync.Mutex
	closed                     bool
	loadErr                    string
	useCRLF                    bool
	frontmatter                externalFrontmatter
	initialJSON                json.RawMessage
	lastSavedJSON              json.RawMessage
	lastSavedNormJSON          json.RawMessage
	lastSavedEditorJSON        json.RawMessage
	dirty                      bool
	pendingDirtyVerify         bool
	dirtyVerifyDue             bool
	dirtyVerifyTimer           *time.Timer
	dirtyVerifyGen             uint64
	editorGate                 editorAccessGate
	lastSavedAt                time.Time
	localImages                map[string]*externalLocalImage
	localBitmaps               map[externalBitmapKey]*ui.Bitmap
	localBitmapsInFlight       map[externalBitmapKey]bool
	localBitmapsFailed         map[string]bool
	localBitmapSem             chan struct{}
	localLoadGen               uint64
	importedNoteID             string
	importedFolderID           *string
	importedFolderLabel        string
	importedSnapshotJSON       json.RawMessage
	importedOutOfSync          bool
	closePromptOpen            bool
	confirmOverwriteExternal   bool
	pendingCloseAfterOverwrite bool
	externalChangedOnDisk      bool
	diskModTime                time.Time
	diskSize                   int64
	diskHash                   [32]byte
	hasDiskFingerprint         bool
	externalDiskHash           [32]byte
	dismissedExternalHash      [32]byte
	confirmedOverwriteHash     [32]byte
	lastDiskCheckAt            time.Time
	diskCheckInFlight          bool
	pendingDiskCheck           *externalDiskCheckResult
	folderMenuOpen             bool
	pathPopoverOpen            bool
	revealPathFn               func(path string) error

	// UI-thread layout & popover anchor bounds
	headerH         float32
	folderMenuRect  ui.Rect
	pathPopoverRect ui.Rect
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
		app:                  a,
		st:                   a.st,
		filePath:             cleanPath,
		fileName:             filepath.Base(cleanPath),
		parentDir:            parent,
		parentDirName:        compactParentDirName(parent),
		displayParentDir:     abbreviateHomeDir(parent),
		displayFullPath:      abbreviateHomeDir(cleanPath),
		hooks:                hooks,
		toaster:              design.NewToaster(),
		localImages:          make(map[string]*externalLocalImage),
		localBitmaps:         make(map[externalBitmapKey]*ui.Bitmap),
		localBitmapsInFlight: make(map[externalBitmapKey]bool),
		localBitmapsFailed:   make(map[string]bool),
		localBitmapSem:       make(chan struct{}, externalBitmapConcurrency),
	}
	s.editor = editor.New(s.buildEditorDeps())
	wireEditorDirectActions(
		s.editor,
		s.pickImageFileForExternal,
		s.openAttachmentForExternal,
		s.isBlobUnavailable,
		func(kind, title, detail string) {
			switch kind {
			case "error":
				t := design.NewToast(design.ToastError, title)
				if strings.TrimSpace(detail) != "" {
					t.Description(detail)
				}
				s.toaster.Show(t)
			case "success":
				t := design.NewToast(design.ToastSuccess, title)
				if strings.TrimSpace(detail) != "" {
					t.Description(detail)
				}
				s.toaster.Show(t)
			default:
				t := design.NewToast(design.ToastInfo, title)
				if strings.TrimSpace(detail) != "" {
					t.Description(detail)
				}
				s.toaster.Show(t)
			}
			s.invalidate()
		},
	)
	wireEditorAttachmentPicker(s.editor, a.pickAttachmentFileForEditor)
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
	deps.RenderHTMLBlock = s.hooks.RenderHTMLBlock
	deps.RenderHTMLBlockState = s.hooks.RenderHTMLBlockState
	deps.OnPreviewPDF = s.hooks.OnPreviewPDF
	deps.IsPDFPreviewActive = nil
	deps.RenderPDFView = s.hooks.RenderPDFView
	deps.OnClosePDFView = s.hooks.OnClosePDFView
	deps.OnToggleAudio = s.hooks.OnToggleAudio
	deps.OnSeekAudio = s.hooks.OnSeekAudio
	deps.GetAudioState = s.hooks.GetAudioState
	deps.GetBlobBitmap = func(sha string, maxSide int) *ui.Bitmap {
		if bmp, known := s.getLocalImageBitmap(sha, maxSide); known {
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
	deps.ListCollections = nil
	deps.OnCreateCollection = nil
	deps.OnOpenCollection = nil
	deps.OnCreateWhiteboard = nil
	deps.OnOpenWhiteboardModal = nil
	deps.OnEditTags = nil
	deps.OnReplyComment = nil
	deps.OnEditCommentMessage = nil
	deps.OnDeleteComment = nil
	deps.OnResolveComment = nil
	deps.OnActiveCommentChange = nil
	deps.OnCreateComment = func(_ string, _ noteops.CreateCommentInput) (*model.CommentThread, error) {
		msg := "Save this Markdown file to Mote first to add comments"
		s.toaster.Show(design.NewToast(design.ToastInfo, msg))
		s.invalidate()
		return nil, errors.New(strings.ToLower(msg[:1]) + msg[1:])
	}
	deps.OnUploadBlob = s.uploadLocalImageBlob
	return deps
}

func (s *ExternalMDSession) uploadLocalImageBlob(filename, mimeType string, data []byte) (*contracts.UploadedBlob, error) {
	// Keep pasted/dropped/picked images strictly in-memory until SaveToDisk or Save to Mote.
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
		rawTarget = "assets/" + sha + externalImageExtForMime(mimeType)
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
	delete(s.localBitmapsFailed, sha)
	s.mu.Unlock()
	return &contracts.UploadedBlob{
		SHA256:    sha,
		MimeType:  mimeType,
		SizeBytes: int64(len(cp)),
		Width:     wPtr,
		Height:    hPtr,
	}, nil
}

func externalImageExtForMime(mimeType string) string {
	mt := strings.ToLower(strings.TrimSpace(mimeType))
	if idx := strings.IndexByte(mt, ';'); idx >= 0 {
		mt = strings.TrimSpace(mt[:idx])
	}
	switch mt {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/svg+xml":
		return ".svg"
	case "image/bmp":
		return ".bmp"
	default:
		return ""
	}
}

func (s *ExternalMDSession) pickImageFileForExternal(onPicked func(uploaded *contracts.UploadedBlob, err error)) {
	if s.app == nil {
		if onPicked != nil {
			onPicked(nil, errors.New("image picker unavailable"))
		}
		return
	}
	s.app.pickImageFileWithUpload(s.uploadLocalImageBlob, func(uploaded *contracts.UploadedBlob, err error) {
		if onPicked != nil {
			onPicked(uploaded, err)
		}
		s.invalidate()
	})
}

func (s *ExternalMDSession) openAttachmentForExternal(sha, filename, mimeType string, action editor.AttachmentAction) error {
	s.mu.Lock()
	localImg := s.localImages[strings.TrimSpace(sha)]
	s.mu.Unlock()
	if localImg != nil && len(localImg.Data) > 0 && s.app != nil {
		name := strings.TrimSpace(filename)
		if name == "" {
			name = filepath.Base(localImg.RawTarget)
		}
		return s.app.openAttachmentBytes(sha, name, localImg.Data, action)
	}
	if s.app != nil {
		return s.app.openAttachmentForEditor(sha, filename, mimeType, action)
	}
	return errors.New("attachment unavailable")
}

func (s *ExternalMDSession) invalidate() {
	if s.hooks.Invalidate != nil {
		s.hooks.Invalidate()
		return
	}
	if s.st != nil {
		s.st.Invalidate()
	}
}

func (s *ExternalMDSession) syncDocumentEdited(edited bool) {
	if s.hooks.SetDocumentEdited != nil {
		s.hooks.SetDocumentEdited(edited)
	}
}

func (s *ExternalMDSession) forceCloseWindow() {
	if s.hooks.ForceCloseWindow != nil {
		s.hooks.ForceCloseWindow()
		return
	}
	if s.hooks.CloseWindow != nil {
		s.hooks.CloseWindow()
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
		s.hasDiskFingerprint = false
		s.externalChangedOnDisk = false
		s.confirmOverwriteExternal = false
		s.pendingCloseAfterOverwrite = false
		s.pendingDiskCheck = nil
		s.initialJSON = tiptap.EmptyDocBytes()
		s.lastSavedJSON = append(json.RawMessage(nil), s.initialJSON...)
		s.lastSavedNormJSON = normalizedNoteJSON(s.initialJSON)
		s.lastSavedEditorJSON = nil
		s.dirty = false
		s.stopDirtyVerifyLocked()
		s.closePromptOpen = false
		s.mu.Unlock()
		s.syncDocumentEdited(false)
		if s.editor != nil {
			var edRaw []byte
			s.editorGate.withUI(func() {
				s.editor.SetDocument(s.editorDocID(), tiptap.EmptyDocBytes())
				edRaw = bytes.TrimSpace(s.editor.GetDocumentJSON())
			})
			if len(edRaw) > 0 {
				s.mu.Lock()
				s.lastSavedEditorJSON = append(json.RawMessage(nil), edRaw...)
				s.mu.Unlock()
			}
		}
		return
	}

	diskHash := sha256.Sum256(rawBytes)
	diskSize := int64(len(rawBytes))
	var diskModTime time.Time
	if info, statErr := os.Stat(s.filePath); statErr == nil {
		diskModTime = info.ModTime()
		diskSize = info.Size()
	}

	raw := string(rawBytes)
	useCRLF := strings.Contains(raw, "\r\n")
	fm, bodyMD := splitExternalFrontmatter(raw)

	localImgs := make(map[string]*externalLocalImage)
	var localOrder []string
	seenOrder := make(map[string]bool)
	docJSON := tiptap.MarkdownToDocBytesWithImages(bodyMD, func(rawTarget, alt string) *tiptap.ImageNodeAttrs {
		attrs := resolveDiskImageInMemory(s.parentDir, rawTarget, alt, localImgs)
		if attrs != nil && attrs.SHA256 != "" && !seenOrder[attrs.SHA256] {
			seenOrder[attrs.SHA256] = true
			localOrder = append(localOrder, attrs.SHA256)
		}
		return attrs
	})
	if len(bytes.TrimSpace(docJSON)) == 0 {
		docJSON = tiptap.EmptyDocBytes()
	} else {
		// Populate localImgs for standalone assets/<sha256>.<ext> images parsed directly by
		// tiptap's CAS shortcut without invoking resolveImage (e.g. pasted images saved via SaveToDisk).
		_, _, _, parsedBlobs := tiptap.ExtractProjection(docJSON)
		for _, rawSHA := range parsedBlobs {
			cleanSHA := strings.ToLower(strings.TrimSpace(rawSHA))
			if cleanSHA == "" {
				continue
			}
			if _, exists := localImgs[cleanSHA]; exists {
				continue
			}
			for _, ext := range []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".bmp"} {
				if img := loadLocalImageFromDisk(s.parentDir, "assets/"+cleanSHA+ext); img != nil && img.SHA256 == cleanSHA {
					localImgs[cleanSHA] = img
					if !seenOrder[cleanSHA] {
						seenOrder[cleanSHA] = true
						localOrder = append(localOrder, cleanSHA)
					}
					break
				}
			}
		}
	}

	s.mu.Lock()
	importedID := s.importedNoteID
	importedSnap := s.importedSnapshotJSON
	s.mu.Unlock()

	normDoc := normalizedNoteJSON(docJSON)
	var importedOutOfSync bool
	if importedID != "" {
		importedOutOfSync = !bytes.Equal(normDoc, importedSnap)
	}

	s.mu.Lock()
	s.loadErr = ""
	s.useCRLF = useCRLF
	s.frontmatter = fm
	s.localImages = localImgs
	s.localBitmaps = make(map[externalBitmapKey]*ui.Bitmap)
	s.localBitmapsInFlight = make(map[externalBitmapKey]bool)
	s.localBitmapsFailed = make(map[string]bool)
	s.localLoadGen++
	s.initialJSON = append(json.RawMessage(nil), docJSON...)
	s.lastSavedJSON = append(json.RawMessage(nil), docJSON...)
	s.lastSavedNormJSON = append(json.RawMessage(nil), normDoc...)
	s.lastSavedEditorJSON = nil
	s.dirty = false
	s.stopDirtyVerifyLocked()
	s.closePromptOpen = false
	s.confirmOverwriteExternal = false
	s.pendingCloseAfterOverwrite = false
	s.externalChangedOnDisk = false
	s.diskModTime = diskModTime
	s.diskSize = diskSize
	s.diskHash = diskHash
	s.hasDiskFingerprint = true
	s.externalDiskHash = [32]byte{}
	s.dismissedExternalHash = [32]byte{}
	s.confirmedOverwriteHash = [32]byte{}
	s.lastDiskCheckAt = time.Now()
	s.pendingDiskCheck = nil
	if s.importedNoteID != "" {
		s.importedOutOfSync = importedOutOfSync
	}
	s.mu.Unlock()

	// Kick off bounded off-UI-thread pre-warming for the first few above-the-fold local images
	// so they decode in parallel with native OS window creation instead of blocking Frame 1.
	for i := 0; i < len(localOrder) && i < externalPrewarmImageLimit; i++ {
		_, _ = s.getLocalImageBitmap(localOrder[i], externalEditorImageMax)
	}

	s.syncDocumentEdited(false)
	if s.editor != nil {
		var edRaw []byte
		s.editorGate.withUI(func() {
			s.editor.SetDocument(s.editorDocID(), docJSON)
			edRaw = bytes.TrimSpace(s.editor.GetDocumentJSON())
		})
		if len(edRaw) > 0 {
			s.mu.Lock()
			s.lastSavedEditorJSON = append(json.RawMessage(nil), edRaw...)
			s.mu.Unlock()
		}
	}
	s.invalidate()
}

// ReloadFromDisk reloads the external Markdown file from disk, discarding unsaved in-memory edits.
func (s *ExternalMDSession) ReloadFromDisk() {
	s.loadFromDisk()
}

// CheckDiskChanged triggers a lightweight non-blocking background probe comparing the file on disk
// against the fingerprint captured on load or last save (invoked on window focus/activation).
func (s *ExternalMDSession) CheckDiskChanged() {
	s.startDiskCheckAsync(true)
}

func (s *ExternalMDSession) maybeScheduleDiskCheck() {
	s.startDiskCheckAsync(false)
}

func (s *ExternalMDSession) startDiskCheckAsync(force bool) {
	if s == nil || s.filePath == "" {
		return
	}
	now := time.Now()
	s.mu.Lock()
	if s.closed || !s.hasDiskFingerprint || s.loadErr != "" || s.diskCheckInFlight {
		s.mu.Unlock()
		return
	}
	if !force && !s.lastDiskCheckAt.IsZero() && now.Sub(s.lastDiskCheckAt) < extMDDiskCheckInterval {
		s.mu.Unlock()
		return
	}
	s.diskCheckInFlight = true
	s.lastDiskCheckAt = now
	baseHash := s.diskHash
	filePath := s.filePath
	s.mu.Unlock()

	go func() {
		var result *externalDiskCheckResult
		if info, err := os.Stat(filePath); err == nil && info.Mode().IsRegular() && info.Size() <= maxExternalDiskCheckBytes {
			if data, rErr := os.ReadFile(filePath); rErr == nil {
				sum := sha256.Sum256(data)
				result = &externalDiskCheckResult{
					changed: sum != baseHash,
					modTime: info.ModTime(),
					size:    info.Size(),
					hash:    sum,
				}
			}
		}

		needInvalidate := false
		s.mu.Lock()
		s.diskCheckInFlight = false
		s.lastDiskCheckAt = time.Now()
		if !s.closed && result != nil && s.hasDiskFingerprint && s.diskHash == baseHash {
			if result.changed || s.externalChangedOnDisk || s.confirmOverwriteExternal {
				s.pendingDiskCheck = result
				needInvalidate = true
			} else {
				s.diskModTime = result.modTime
				s.diskSize = result.size
			}
		}
		s.mu.Unlock()

		if needInvalidate {
			s.invalidate()
		}
	}()
}

func (s *ExternalMDSession) applyPendingDiskCheck() {
	s.mu.Lock()
	res := s.pendingDiskCheck
	s.pendingDiskCheck = nil
	if res == nil || s.closed || !s.hasDiskFingerprint || s.loadErr != "" {
		s.mu.Unlock()
		return
	}
	sameAsBase := res.hash == s.diskHash
	if sameAsBase {
		s.diskModTime = res.modTime
		s.diskSize = res.size
		s.externalChangedOnDisk = false
		s.externalDiskHash = [32]byte{}
		s.dismissedExternalHash = [32]byte{}
		s.confirmOverwriteExternal = false
		s.pendingCloseAfterOverwrite = false
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	if !s.hasUnsavedEdits() {
		s.loadFromDisk()
		s.mu.Lock()
		ok := s.loadErr == ""
		s.mu.Unlock()
		if ok {
			s.toaster.Show(design.NewToast(design.ToastInfo, "Reloaded changes from disk"))
			s.invalidate()
		}
		return
	}

	s.mu.Lock()
	s.externalDiskHash = res.hash
	if res.hash != s.dismissedExternalHash {
		s.externalChangedOnDisk = true
	}
	s.mu.Unlock()
}

func (s *ExternalMDSession) checkDiskConflictBeforeSave() error {
	s.mu.Lock()
	hasFP := s.hasDiskFingerprint
	baseHash := s.diskHash
	confirmedHash := s.confirmedOverwriteHash
	filePath := s.filePath
	s.mu.Unlock()
	if !hasFP || filePath == "" {
		return nil
	}
	curBytes, err := os.ReadFile(filePath)
	if err != nil {
		// If the file was removed externally, allow saving to recreate it cleanly.
		return nil
	}
	curHash := sha256.Sum256(curBytes)
	if curHash == baseHash || curHash == confirmedHash {
		return nil
	}
	s.mu.Lock()
	s.externalChangedOnDisk = true
	s.externalDiskHash = curHash
	s.dismissedExternalHash = [32]byte{}
	s.confirmOverwriteExternal = true
	s.folderMenuOpen = false
	s.pathPopoverOpen = false
	s.mu.Unlock()
	s.invalidate()
	return ErrExternalFileModified
}

// FilePath returns the absolute disk path bound to this standalone session.
func (s *ExternalMDSession) FilePath() string { return s.filePath }

// FileName returns the base filename (e.g. "readme.md").
func (s *ExternalMDSession) FileName() string { return s.fileName }

// ParentDirName returns the compact parent directory name displayed in the topbar badge.
func (s *ExternalMDSession) ParentDirName() string { return s.parentDirName }

// Editor returns the independent BlockEditorHandle owned by this session.
func (s *ExternalMDSession) Editor() contracts.BlockEditorHandle { return s.editor }

// IsDirty reports whether unsaved edits exist relative to the file on disk.
func (s *ExternalMDSession) IsDirty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dirty
}

// IsClosePromptOpen reports whether the unsaved-changes close confirmation dialog is open.
func (s *ExternalMDSession) IsClosePromptOpen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closePromptOpen
}

// IsPathPopoverOpen reports whether the compact parent folder path info popover is open.
func (s *ExternalMDSession) IsPathPopoverOpen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pathPopoverOpen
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

// IsImportedOutOfSync reports whether this document has diverged from the last copy synced to Mote.
func (s *ExternalMDSession) IsImportedOutOfSync() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.importedNoteID != "" && s.importedOutOfSync
}

// SetRevealPathFunc overrides the OS reveal handler (used by tests to avoid opening Finder).
func (s *ExternalMDSession) SetRevealPathFunc(fn func(path string) error) {
	s.mu.Lock()
	s.revealPathFn = fn
	s.mu.Unlock()
}

// RevealInFinder reveals the bound external Markdown file in macOS Finder (or the platform file manager).
func (s *ExternalMDSession) RevealInFinder() error {
	if s.filePath == "" {
		return errors.New("no file path bound to session")
	}
	s.mu.Lock()
	fn := s.revealPathFn
	s.mu.Unlock()
	if fn == nil {
		fn = revealFileInOS
	}
	if err := fn(s.filePath); err != nil {
		s.toaster.Show(design.NewToast(design.ToastError, "Could not reveal file").Description(err.Error()))
		s.invalidate()
		return err
	}
	return nil
}

func (s *ExternalMDSession) hasUnsavedEdits() bool {
	s.mu.Lock()
	if s.closed || s.loadErr != "" {
		s.mu.Unlock()
		return false
	}
	dirty := s.dirty
	pendingVerify := s.pendingDirtyVerify
	s.mu.Unlock()

	var pulled json.RawMessage
	if s.editor != nil {
		s.editorGate.withUI(func() {
			s.editor.Flush()
			s.mu.Lock()
			needPull := s.pendingDirtyVerify || !s.dirty
			s.mu.Unlock()
			if needPull || pendingVerify || !dirty {
				pulled = s.editor.GetDocumentJSON()
			}
		})
	}
	if len(bytes.TrimSpace(pulled)) > 0 {
		s.reconcileEditorJSON(pulled, 0)
	}
	return s.IsDirty()
}

// RequestClose is the OnClose guard for the standalone OS window hosting this session.
// It returns true when the window may close immediately (no unsaved disk edits, closed, or load error).
// When unsaved edits exist, it opens the in-window Save / Discard / Cancel prompt and returns false
// so the host window prevents immediate destruction.
func (s *ExternalMDSession) RequestClose() bool {
	if !s.hasUnsavedEdits() {
		return true
	}
	s.mu.Lock()
	s.closePromptOpen = true
	s.folderMenuOpen = false
	s.pathPopoverOpen = false
	s.mu.Unlock()
	s.invalidate()
	return false
}

// DisplayTitle resolves the human-readable title for this document:
// YAML frontmatter title -> leading H1 heading in editor -> filename stem without Markdown extension.
func (s *ExternalMDSession) DisplayTitle() string {
	var docJSON json.RawMessage
	if s.editor != nil {
		s.editorGate.withUI(func() {
			docJSON = s.editor.GetDocumentJSON()
		})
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
	s.stopDirtyVerifyLocked()
	s.localLoadGen++
	clear(s.localBitmaps)
	clear(s.localBitmapsInFlight)
	clear(s.localBitmapsFailed)
	s.mu.Unlock()

	if s.app != nil {
		s.app.unregisterExternalMDSession(s)
	}
}

func (s *ExternalMDSession) stopDirtyVerifyLocked() {
	if s.dirtyVerifyTimer != nil {
		s.dirtyVerifyTimer.Stop()
		s.dirtyVerifyTimer = nil
	}
	s.pendingDirtyVerify = false
	s.dirtyVerifyDue = false
	s.dirtyVerifyGen++
}

func (s *ExternalMDSession) onEditorDirty() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	changedDirty := !s.dirty
	s.dirty = true
	changedSync := false
	if s.importedNoteID != "" && !s.importedOutOfSync {
		s.importedOutOfSync = true
		changedSync = true
	}
	s.pendingDirtyVerify = true
	s.dirtyVerifyDue = false
	s.dirtyVerifyGen++
	gen := s.dirtyVerifyGen
	if s.dirtyVerifyTimer != nil {
		s.dirtyVerifyTimer.Stop()
	}
	s.dirtyVerifyTimer = time.AfterFunc(extMDDirtyVerifyDebounce, func() {
		s.onDirtyVerifyTimer(gen)
	})
	s.mu.Unlock()

	if changedDirty {
		s.syncDocumentEdited(true)
	}
	if changedDirty || changedSync {
		s.invalidate()
	}
}

func (s *ExternalMDSession) onDirtyVerifyTimer(gen uint64) {
	s.mu.Lock()
	if s.closed || !s.pendingDirtyVerify || s.dirtyVerifyGen != gen {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	var raw json.RawMessage
	ok := s.editorGate.trySnapshot(func() {
		s.mu.Lock()
		ed := s.editor
		valid := !s.closed && s.pendingDirtyVerify && s.dirtyVerifyGen == gen
		s.mu.Unlock()
		if valid && ed != nil {
			raw = ed.GetDocumentJSON()
		}
	})
	if !ok {
		s.mu.Lock()
		if !s.closed && s.pendingDirtyVerify && s.dirtyVerifyGen == gen {
			s.dirtyVerifyDue = true
		}
		s.mu.Unlock()
		s.invalidate()
		return
	}
	if raw != nil {
		s.reconcileEditorJSON(raw, gen)
	}
}

func (s *ExternalMDSession) drainDueDirtyVerify() {
	s.mu.Lock()
	if s.closed || !s.dirtyVerifyDue {
		s.mu.Unlock()
		return
	}
	gen := s.dirtyVerifyGen
	s.dirtyVerifyDue = false
	ed := s.editor
	s.mu.Unlock()

	if ed == nil {
		return
	}
	var raw json.RawMessage
	s.editorGate.withUI(func() {
		raw = ed.GetDocumentJSON()
	})
	s.reconcileEditorJSON(raw, gen)
}

func (s *ExternalMDSession) onEditorChange(ch contracts.EditorChange) {
	s.reconcileEditorJSON(ch.ContentJSON, 0)
}

func (s *ExternalMDSession) reconcileEditorJSON(contentJSON json.RawMessage, expectedGen uint64) {
	trimmedCur := bytes.TrimSpace(contentJSON)
	if len(trimmedCur) == 0 {
		trimmedCur = tiptap.EmptyDocBytes()
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	lastSavedTrim := bytes.TrimSpace(s.lastSavedJSON)
	lastSavedNorm := s.lastSavedNormJSON
	lastSavedEd := s.lastSavedEditorJSON
	importedID := s.importedNoteID
	importedSnap := s.importedSnapshotJSON
	s.mu.Unlock()

	if len(lastSavedNorm) == 0 && len(lastSavedTrim) > 0 {
		lastSavedNorm = normalizedNoteJSON(lastSavedTrim)
	}

	var normCur []byte
	var nextDirty bool
	isExactClean := bytes.Equal(trimmedCur, lastSavedTrim) ||
		bytes.Equal(trimmedCur, lastSavedNorm) ||
		(len(lastSavedEd) > 0 && bytes.Equal(trimmedCur, lastSavedEd))
	if isExactClean {
		nextDirty = false
		normCur = lastSavedNorm
	} else {
		normCur = normalizedNoteJSON(trimmedCur)
		nextDirty = !bytes.Equal(normCur, lastSavedNorm)
	}

	var nextOutOfSync bool
	if importedID != "" {
		if len(normCur) == 0 {
			if bytes.Equal(trimmedCur, importedSnap) {
				nextOutOfSync = false
			} else {
				normCur = normalizedNoteJSON(trimmedCur)
				nextOutOfSync = !bytes.Equal(normCur, importedSnap)
			}
		} else {
			nextOutOfSync = !bytes.Equal(normCur, importedSnap)
		}
	}

	s.mu.Lock()
	if s.closed || (expectedGen != 0 && s.dirtyVerifyGen != expectedGen) {
		s.mu.Unlock()
		return
	}
	s.pendingDirtyVerify = false
	s.dirtyVerifyDue = false
	if expectedGen == 0 {
		if s.dirtyVerifyTimer != nil {
			s.dirtyVerifyTimer.Stop()
			s.dirtyVerifyTimer = nil
		}
		s.dirtyVerifyGen++
	}
	if len(s.lastSavedNormJSON) == 0 && len(lastSavedNorm) > 0 {
		s.lastSavedNormJSON = lastSavedNorm
	}
	if !nextDirty && len(s.lastSavedEditorJSON) == 0 {
		s.lastSavedEditorJSON = append(json.RawMessage(nil), trimmedCur...)
	}
	changedDirty := s.dirty != nextDirty
	s.dirty = nextDirty

	changedSync := false
	if s.importedNoteID != "" {
		changedSync = s.importedOutOfSync != nextOutOfSync
		s.importedOutOfSync = nextOutOfSync
	}
	s.mu.Unlock()

	if changedDirty {
		s.syncDocumentEdited(nextDirty)
	}
	if changedDirty || changedSync {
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
	var docJSON json.RawMessage
	if s.editor != nil {
		s.editorGate.withUI(func() {
			s.editor.Flush()
			docJSON = s.editor.GetDocumentJSON()
		})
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

func pathWithinBase(base, candidate string) bool {
	rel, err := filepath.Rel(base, candidate)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func resolveSafeExternalAssetPath(baseDir, mdFilePath, rawTarget string) (string, error) {
	cleanBase := strings.TrimSpace(baseDir)
	if cleanBase == "" {
		return "", errors.New("missing parent directory for local image")
	}
	absBase, err := filepath.Abs(cleanBase)
	if err != nil {
		return "", fmt.Errorf("resolve parent directory: %w", err)
	}
	absBase = filepath.Clean(absBase)

	trimmed := strings.TrimSpace(rawTarget)
	if trimmed == "" {
		return "", errors.New("empty image path")
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "data:") {
		return "", fmt.Errorf("invalid local image path %q", rawTarget)
	}
	cleanTarget := trimmed
	if idx := strings.IndexAny(cleanTarget, "#?"); idx >= 0 {
		cleanTarget = cleanTarget[:idx]
	}
	if unescaped, uErr := url.PathUnescape(cleanTarget); uErr == nil && unescaped != "" {
		cleanTarget = unescaped
	}
	cleanTarget = strings.TrimSpace(cleanTarget)
	if cleanTarget == "" {
		return "", fmt.Errorf("invalid local image path %q", rawTarget)
	}
	if strings.HasPrefix(cleanTarget, "/") || strings.HasPrefix(cleanTarget, `\`) {
		return "", fmt.Errorf("image path %q escapes document folder", rawTarget)
	}
	nativeRel := filepath.FromSlash(strings.ReplaceAll(cleanTarget, `\`, "/"))
	if filepath.IsAbs(nativeRel) {
		return "", fmt.Errorf("image path %q escapes document folder", rawTarget)
	}

	joined := filepath.Clean(filepath.Join(absBase, nativeRel))
	rel, err := filepath.Rel(absBase, joined)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("image path %q escapes document folder", rawTarget)
	}
	if strings.TrimSpace(mdFilePath) != "" {
		if absMD, mErr := filepath.Abs(mdFilePath); mErr == nil && filepath.Clean(absMD) == joined {
			return "", fmt.Errorf("image path %q cannot overwrite Markdown file", rawTarget)
		}
	}

	realBase := absBase
	if rb, rErr := filepath.EvalSymlinks(absBase); rErr == nil && rb != "" {
		realBase = filepath.Clean(rb)
	}
	// Verify deepest existing ancestor stays within the document directory (blocks symlink escape).
	anc := filepath.Dir(joined)
	for {
		if _, sErr := os.Lstat(anc); sErr == nil {
			realAnc, eErr := filepath.EvalSymlinks(anc)
			if eErr != nil {
				return "", fmt.Errorf("invalid image directory for %q: %w", rawTarget, eErr)
			}
			if !pathWithinBase(realBase, filepath.Clean(realAnc)) {
				return "", fmt.Errorf("image path %q escapes document folder via symlink", rawTarget)
			}
			break
		}
		parent := filepath.Dir(anc)
		if parent == anc {
			break
		}
		anc = parent
	}
	if info, lErr := os.Lstat(joined); lErr == nil && info.Mode()&os.ModeSymlink != 0 {
		realDest, eErr := filepath.EvalSymlinks(joined)
		if eErr != nil || !pathWithinBase(realBase, filepath.Clean(realDest)) {
			return "", fmt.Errorf("image path %q escapes document folder via symlink", rawTarget)
		}
	}
	return joined, nil
}

func disambiguateExternalRawTarget(rawTarget, sha string, attempt int) string {
	slash := strings.ReplaceAll(strings.TrimSpace(rawTarget), `\`, "/")
	dir := ""
	base := slash
	if idx := strings.LastIndexByte(slash, '/'); idx >= 0 {
		dir = slash[:idx+1]
		base = slash[idx+1:]
	}
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		stem = "image"
	}
	short := sha
	if len(short) > 8 {
		short = short[:8]
	}
	if attempt <= 0 {
		return dir + stem + "-" + short + ext
	}
	return fmt.Sprintf("%s%s-%s-%d%s", dir, stem, short, attempt+1, ext)
}

// materializePendingLocalImages writes any in-memory pasted/picked local images referenced by
// docJSON safely under s.parentDir before the Markdown file itself is written to disk.
func (s *ExternalMDSession) materializePendingLocalImages(docJSON json.RawMessage) error {
	_, _, _, blobHashes := tiptap.ExtractProjection(docJSON)
	referenced := make(map[string]struct{}, len(blobHashes))
	for _, h := range blobHashes {
		if clean := strings.ToLower(strings.TrimSpace(h)); clean != "" {
			referenced[clean] = struct{}{}
		}
	}

	type pendingImg struct {
		key       string
		sha       string
		rawTarget string
		mimeType  string
		data      []byte
		entry     *externalLocalImage
	}

	s.mu.Lock()
	keys := make([]string, 0, len(s.localImages))
	for k := range s.localImages {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var pending []pendingImg
	for _, k := range keys {
		img := s.localImages[k]
		if img == nil || strings.TrimSpace(img.AbsPath) != "" || len(img.Data) == 0 {
			continue
		}
		cleanKey := strings.ToLower(strings.TrimSpace(k))
		cleanSHA := strings.ToLower(strings.TrimSpace(img.SHA256))
		if cleanSHA == "" {
			cleanSHA = cleanKey
		}
		if _, ok := referenced[cleanKey]; !ok {
			if _, okSHA := referenced[cleanSHA]; !okSHA {
				continue
			}
		}
		pending = append(pending, pendingImg{
			key:       k,
			sha:       cleanSHA,
			rawTarget: strings.TrimSpace(img.RawTarget),
			mimeType:  img.MimeType,
			data:      append([]byte(nil), img.Data...),
			entry:     img,
		})
	}
	s.mu.Unlock()

	for _, item := range pending {
		rawTarget := item.rawTarget
		if rawTarget == "" {
			rawTarget = "assets/" + item.sha + externalImageExtForMime(item.mimeType)
		}
		sum := sha256.Sum256(item.data)
		wantSHA := hex.EncodeToString(sum[:])

		finalTarget := rawTarget
		destPath, err := resolveSafeExternalAssetPath(s.parentDir, s.filePath, finalTarget)
		if err != nil {
			return err
		}

		needWrite := true
		for attempt := 0; attempt < 64; attempt++ {
			info, statErr := os.Stat(destPath)
			if statErr != nil {
				break
			}
			if info.IsDir() {
				return fmt.Errorf("image path %q is a directory", finalTarget)
			}
			if existing, rErr := os.ReadFile(destPath); rErr == nil {
				exSum := sha256.Sum256(existing)
				if hex.EncodeToString(exSum[:]) == wantSHA {
					needWrite = false
					break
				}
			}
			// Existing file has different bytes: disambiguate instead of clobbering user assets.
			candTarget := disambiguateExternalRawTarget(rawTarget, wantSHA, attempt)
			candPath, cErr := resolveSafeExternalAssetPath(s.parentDir, s.filePath, candTarget)
			if cErr != nil {
				return cErr
			}
			finalTarget = candTarget
			destPath = candPath
		}

		if needWrite {
			if err := writeFileAtomically(destPath, item.data); err != nil {
				return fmt.Errorf("write %s: %w", finalTarget, err)
			}
		}

		s.mu.Lock()
		if cur := s.localImages[item.key]; cur == item.entry {
			cur.AbsPath = destPath
			cur.RawTarget = finalTarget
		}
		s.mu.Unlock()
	}
	return nil
}

// SaveToDisk flushes the block editor AST, materializes any pending pasted/picked local images
// under parentDir, serializes back to lossless Markdown, writes atomically to the exact original
// filePath on disk, clears dirty state, and displays a unified "Saved" toast.
// Never modifies Mote's SQLite database.
func (s *ExternalMDSession) SaveToDisk() error {
	if s.filePath == "" {
		return errors.New("no file path bound to session")
	}
	docJSON := tiptap.EmptyDocBytes()
	if s.editor != nil {
		var raw json.RawMessage
		s.editorGate.withUI(func() {
			s.editor.Flush()
			raw = s.editor.GetDocumentJSON()
		})
		if len(bytes.TrimSpace(raw)) > 0 {
			docJSON = raw
		}
	} else {
		s.mu.Lock()
		if len(bytes.TrimSpace(s.initialJSON)) > 0 {
			docJSON = append(json.RawMessage(nil), s.initialJSON...)
		}
		s.mu.Unlock()
	}

	if err := s.checkDiskConflictBeforeSave(); err != nil {
		return err
	}

	if err := s.materializePendingLocalImages(docJSON); err != nil {
		s.toaster.Show(design.NewToast(design.ToastError, "Failed to save image").Description(err.Error()))
		s.invalidate()
		return err
	}

	md := s.SerializeMarkdown()
	mdBytes := []byte(md)
	if err := s.checkDiskConflictBeforeSave(); err != nil {
		return err
	}
	if err := writeFileAtomically(s.filePath, mdBytes); err != nil {
		s.toaster.Show(design.NewToast(design.ToastError, "Failed to save file").Description(err.Error()))
		s.invalidate()
		return err
	}

	writtenHash := sha256.Sum256(mdBytes)
	writtenSize := int64(len(mdBytes))
	writtenModTime := time.Now()
	if info, statErr := os.Stat(s.filePath); statErr == nil {
		writtenModTime = info.ModTime()
		writtenSize = info.Size()
	}

	normDoc := normalizedNoteJSON(docJSON)
	trimmedSaved := bytes.TrimSpace(docJSON)
	s.mu.Lock()
	s.loadErr = ""
	s.lastSavedJSON = append(json.RawMessage(nil), docJSON...)
	s.lastSavedNormJSON = append(json.RawMessage(nil), normDoc...)
	s.lastSavedEditorJSON = append(json.RawMessage(nil), trimmedSaved...)
	s.dirty = false
	s.stopDirtyVerifyLocked()
	s.lastSavedAt = time.Now()
	s.diskModTime = writtenModTime
	s.diskSize = writtenSize
	s.diskHash = writtenHash
	s.hasDiskFingerprint = true
	s.externalChangedOnDisk = false
	s.externalDiskHash = [32]byte{}
	s.dismissedExternalHash = [32]byte{}
	s.confirmOverwriteExternal = false
	s.confirmedOverwriteHash = [32]byte{}
	s.pendingCloseAfterOverwrite = false
	s.lastDiskCheckAt = time.Now()
	s.pendingDiskCheck = nil
	if s.importedNoteID != "" {
		s.importedOutOfSync = !bytes.Equal(normDoc, s.importedSnapshotJSON)
	}
	s.mu.Unlock()

	s.syncDocumentEdited(false)
	s.toaster.Show(design.NewToast(design.ToastInfo, "Saved"))
	s.invalidate()
	return nil
}

type preparedExternalImport struct {
	rawDocJSON    json.RawMessage
	importDocJSON json.RawMessage
	title         string
	mergedTags    []string
	pinned        bool
	uploadedCount int
	skippedImages int
}

func (s *ExternalMDSession) prepareImportPayload(ctx context.Context) preparedExternalImport {
	docJSON := tiptap.EmptyDocBytes()
	if s.editor != nil {
		var raw json.RawMessage
		s.editorGate.withUI(func() {
			s.editor.Flush()
			raw = s.editor.GetDocumentJSON()
		})
		if len(bytes.TrimSpace(raw)) > 0 {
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

	blobSvc := s.st.BlobService()
	uploadedSHAs := make(map[string]struct{})
	shaRemap := make(map[string]string)
	skippedImages := 0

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
				skippedImages++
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
				skippedImages++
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

	// 4. Import explicit YAML frontmatter tags (body #tokens remain literal text).
	mergedTags := noteops.MergeTagLists(fm.Tags)

	return preparedExternalImport{
		rawDocJSON:    append(json.RawMessage(nil), docJSON...),
		importDocJSON: importDocJSON,
		title:         title,
		mergedTags:    mergedTags,
		pinned:        fm.Pinned,
		uploadedCount: len(uploadedSHAs),
		skippedImages: skippedImages,
	}
}

func copyStringPtr(in *string) *string {
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}

func (s *ExternalMDSession) resolveTargetFolder(folderID *string) (*string, string) {
	if folderID == nil {
		return nil, "Workspace"
	}
	fid := strings.TrimSpace(*folderID)
	if fid == "" {
		return nil, "Workspace"
	}
	if s.st != nil {
		if info, ok := s.st.FindFolder(fid); ok && info.DeletedAt == nil {
			name := strings.TrimSpace(info.Name)
			if name == "" {
				name = "Folder"
			}
			return &fid, name
		}
		// Fallback gracefully to Home if the previously chosen folder was deleted.
		return nil, "Home"
	}
	return &fid, "Folder"
}

// SaveToMote imports the external Markdown document (including any current in-memory edits
// and all referenced local relative images uploaded into blob.Service) into Mote's SQLite
// workspace library, optionally into folderID (nil = Home/root). Refreshes AppState so the
// main Mote window reflects the newly archived note immediately.
func (s *ExternalMDSession) SaveToMote(folderID *string) (string, error) {
	s.mu.Lock()
	existingID := s.importedNoteID
	outOfSync := s.importedOutOfSync
	s.mu.Unlock()
	if existingID != "" {
		if outOfSync {
			return s.UpdateInMote()
		}
		return existingID, nil
	}

	if s.st != nil && s.st.NoteOps() == nil && s.app != nil {
		if err := s.app.EnsureWorkspaceActive(); err != nil {
			s.toaster.Show(design.NewToast(design.ToastError, "Failed to save to Mote").Description(err.Error()))
			s.invalidate()
			return "", err
		}
	}

	if s.st == nil || s.st.NoteOps() == nil {
		err := errors.New("workspace note service unavailable")
		s.toaster.Show(design.NewToast(design.ToastError, "Failed to save to Mote").Description(err.Error()))
		s.invalidate()
		return "", err
	}

	ctx := context.Background()
	payload := s.prepareImportPayload(ctx)
	cleanFolderID, destLabel := s.resolveTargetFolder(folderID)

	created, err := s.st.NoteOps().CreateNote(ctx, noteops.CreateNoteInput{
		Title:       payload.title,
		ContentJSON: payload.importDocJSON,
		FolderID:    cleanFolderID,
		Tags:        payload.mergedTags,
		Pinned:      model.FlexBool(payload.pinned),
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
	s.importedFolderID = copyStringPtr(cleanFolderID)
	s.importedFolderLabel = destLabel
	s.importedSnapshotJSON = append(json.RawMessage(nil), normalizedNoteJSON(payload.rawDocJSON)...)
	s.importedOutOfSync = false
	s.folderMenuOpen = false
	s.mu.Unlock()

	desc := "Copied into " + destLabel
	if n := payload.uploadedCount; n == 1 {
		desc += " · 1 local image imported"
	} else if n > 1 {
		desc += fmt.Sprintf(" · %d local images imported", n)
	}
	toastKind := design.ToastSuccess
	toastTitle := "Imported copy to Mote"
	if sk := payload.skippedImages; sk == 1 {
		toastKind = design.ToastInfo
		desc += " · 1 image couldn't be uploaded"
	} else if sk > 1 {
		toastKind = design.ToastInfo
		desc += fmt.Sprintf(" · %d images couldn't be uploaded", sk)
	}
	t := design.NewToast(toastKind, toastTitle).
		Description(desc).
		Action("Open", func() { s.OpenImportedInMain() })
	s.toaster.Show(t)
	s.invalidate()
	return created.ID, nil
}

// UpdateInMote re-syncs subsequent edits (and any newly referenced local images) into the
// previously imported Mote note. If the imported note was deleted or trashed in Mote,
// UpdateInMote gracefully creates a fresh archived copy and links the session to it.
func (s *ExternalMDSession) UpdateInMote() (string, error) {
	s.mu.Lock()
	existingID := s.importedNoteID
	prevFolderID := copyStringPtr(s.importedFolderID)
	destLabel := s.importedFolderLabel
	s.mu.Unlock()

	if existingID == "" {
		return s.SaveToMote(nil)
	}
	if s.st != nil && s.st.NoteOps() == nil && s.app != nil {
		if err := s.app.EnsureWorkspaceActive(); err != nil {
			s.toaster.Show(design.NewToast(design.ToastError, "Failed to save to Mote").Description(err.Error()))
			s.invalidate()
			return "", err
		}
	}

	if s.st == nil || s.st.NoteOps() == nil {
		err := errors.New("workspace note service unavailable")
		s.toaster.Show(design.NewToast(design.ToastError, "Failed to update in Mote").Description(err.Error()))
		s.invalidate()
		return "", err
	}
	if destLabel == "" {
		destLabel = "Workspace"
	}

	ctx := context.Background()
	ops := s.st.NoteOps()
	payload := s.prepareImportPayload(ctx)

	existing, getErr := ops.GetNote(ctx, existingID)
	missingOrTrashed := getErr != nil || existing == nil || existing.DeletedAt != nil

	if !missingOrTrashed {
		tags := payload.mergedTags
		docCopy := payload.importDocJSON
		titleCopy := payload.title
		_, err := ops.UpdateNote(ctx, existingID, noteops.UpdateNoteInput{
			Title:       &titleCopy,
			ContentJSON: &docCopy,
			Tags:        &tags,
		})
		if err != nil {
			if errors.Is(err, noteops.ErrNotFound) {
				missingOrTrashed = true
			} else {
				s.toaster.Show(design.NewToast(design.ToastError, "Failed to update in Mote").Description(err.Error()))
				s.invalidate()
				return "", err
			}
		} else {
			_ = s.st.Refresh(ctx)
			s.mu.Lock()
			s.importedSnapshotJSON = append(json.RawMessage(nil), normalizedNoteJSON(payload.rawDocJSON)...)
			s.importedOutOfSync = false
			s.mu.Unlock()

			desc := "Copied update to " + destLabel + " (disk file unchanged)"
			if n := payload.uploadedCount; n == 1 {
				desc += " · 1 local image copied"
			} else if n > 1 {
				desc += fmt.Sprintf(" · %d local images copied", n)
			}
			toastKind := design.ToastSuccess
			if sk := payload.skippedImages; sk == 1 {
				toastKind = design.ToastInfo
				desc += " · 1 image couldn't be uploaded"
			} else if sk > 1 {
				toastKind = design.ToastInfo
				desc += fmt.Sprintf(" · %d images couldn't be uploaded", sk)
			}
			t := design.NewToast(toastKind, "Updated copy in Mote").
				Description(desc).
				Action("Open", func() { s.OpenImportedInMain() })
			s.toaster.Show(t)
			s.invalidate()
			return existingID, nil
		}
	}

	// Graceful fallback: the linked Mote note was deleted or trashed; create a fresh archived copy.
	cleanFolderID, fallbackLabel := s.resolveTargetFolder(prevFolderID)
	created, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       payload.title,
		ContentJSON: payload.importDocJSON,
		FolderID:    cleanFolderID,
		Tags:        payload.mergedTags,
		Pinned:      model.FlexBool(payload.pinned),
	})
	if err != nil {
		s.toaster.Show(design.NewToast(design.ToastError, "Failed to update in Mote").Description(err.Error()))
		s.invalidate()
		return "", err
	}

	_ = s.st.Refresh(ctx)

	s.mu.Lock()
	s.importedNoteID = created.ID
	s.importedFolderID = copyStringPtr(cleanFolderID)
	s.importedFolderLabel = fallbackLabel
	s.importedSnapshotJSON = append(json.RawMessage(nil), normalizedNoteJSON(payload.rawDocJSON)...)
	s.importedOutOfSync = false
	s.mu.Unlock()

	desc := "Previous copy was removed · saved fresh copy to " + fallbackLabel
	t := design.NewToast(design.ToastSuccess, "Saved fresh copy to Mote").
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

func (s *ExternalMDSession) getLocalImageBitmap(sha string, maxSide int) (*ui.Bitmap, bool) {
	clean := strings.ToLower(strings.TrimSpace(sha))
	if clean == "" {
		return nil, false
	}
	if maxSide < 0 {
		maxSide = 0
	}
	key := externalBitmapKey{sha256: clean, maxSide: maxSide}

	s.mu.Lock()
	if bmp, ok := s.localBitmaps[key]; ok {
		s.mu.Unlock()
		return bmp, true
	}
	img := s.localImages[clean]
	if img == nil {
		s.mu.Unlock()
		return nil, false
	}
	if s.closed || len(img.Data) == 0 || s.localBitmapsFailed[clean] || s.localBitmapsInFlight[key] {
		s.mu.Unlock()
		return nil, true
	}
	s.localBitmapsInFlight[key] = true
	gen := s.localLoadGen
	data := img.Data
	sem := s.localBitmapSem
	s.mu.Unlock()

	go s.decodeLocalImageAsync(key, gen, data, sem)
	return nil, true
}

func (s *ExternalMDSession) decodeLocalImageAsync(key externalBitmapKey, gen uint64, data []byte, sem chan struct{}) {
	if sem != nil {
		sem <- struct{}{}
		defer func() { <-sem }()
	}

	s.mu.Lock()
	stale := s.closed || s.localLoadGen != gen
	if stale {
		delete(s.localBitmapsInFlight, key)
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	var (
		bmp *ui.Bitmap
		err error
	)
	if key.maxSide > 0 {
		bmp, err = ui.DecodeBitmapScaled(data, key.maxSide)
	} else {
		bmp, err = ui.DecodeBitmap(data)
	}

	s.mu.Lock()
	delete(s.localBitmapsInFlight, key)
	if s.closed || s.localLoadGen != gen {
		s.mu.Unlock()
		return
	}
	if err != nil || bmp == nil {
		s.localBitmapsFailed[key.sha256] = true
	} else {
		s.localBitmaps[key] = bmp
	}
	s.mu.Unlock()
	s.invalidate()
}

func (s *ExternalMDSession) isBlobUnavailable(sha string) bool {
	clean := strings.ToLower(strings.TrimSpace(sha))
	if clean == "" {
		return false
	}
	s.mu.Lock()
	if img := s.localImages[clean]; img != nil {
		failed := len(img.Data) == 0 || s.localBitmapsFailed[clean]
		s.mu.Unlock()
		return failed
	}
	s.mu.Unlock()
	if s.app != nil {
		return s.app.isBlobUnavailableForEditor(sha)
	}
	return false
}

func (s *ExternalMDSession) dismissOverlaysOrToasts() {
	s.mu.Lock()
	if s.confirmOverwriteExternal {
		s.confirmOverwriteExternal = false
		s.pendingCloseAfterOverwrite = false
		s.mu.Unlock()
		s.invalidate()
		return
	}
	if s.closePromptOpen {
		s.closePromptOpen = false
		s.mu.Unlock()
		s.invalidate()
		return
	}
	if s.folderMenuOpen {
		s.folderMenuOpen = false
		s.mu.Unlock()
		s.invalidate()
		return
	}
	if s.pathPopoverOpen {
		s.pathPopoverOpen = false
		s.mu.Unlock()
		s.invalidate()
		return
	}
	s.mu.Unlock()
	s.toaster.DismissFront()
	s.invalidate()
}

// --- Standalone External Markdown Window UI ---

// View renders the complete standalone external Markdown document window with unified 46pt topbar,
// "Save to Mote" split import control, full BlockEditor canvas, and status pills.
func (s *ExternalMDSession) View(c *ui.Context) {
	s.editorGate.enterUI()
	defer s.editorGate.leaveUI()

	if s.st != nil {
		s.st.ApplyTheme(c)
	}
	design.ApplyThemeScrollbar(c)
	theme.SetNativeHeaderSupported(c.Vibrancy() && design.UseLiquidGlass(c))

	s.applyPendingDiskCheck()
	s.drainDueDirtyVerify()
	s.maybeScheduleDiskCheck()

	prefs := state.DefaultUIPrefs()
	var snap state.WorkspaceSnapshot
	if s.st != nil {
		prefs = s.st.Prefs()
		snap = s.st.Snapshot()
	}

	dark := theme.Dark()

	// Root surface background with native Liquid Glass vibrancy.
	if c.Vibrancy() && design.UseLiquidGlass(c) {
		c.Root().Background(ui.Transparent)
	} else {
		c.Root().Background(design.ColorSurfaceCompanionBackdrop())
	}

	root := ui.Column(c).Key("extmd-root-" + s.filePath).Fill()
	applySecondaryWindowBackdrop(c, root, dark)

	s.mu.Lock()
	loadErr := s.loadErr
	dirty := s.dirty
	importedID := s.importedNoteID
	importedFolder := s.importedFolderLabel
	importedOutOfSync := s.importedNoteID != "" && s.importedOutOfSync
	closePromptOpen := s.closePromptOpen
	confirmOverwrite := s.confirmOverwriteExternal
	externalChanged := s.externalChangedOnDisk
	folderMenuOpen := s.folderMenuOpen
	pathPopoverOpen := s.pathPopoverOpen
	initialJSON := append(json.RawMessage(nil), s.initialJSON...)
	s.mu.Unlock()
	modalOpen := closePromptOpen || confirmOverwrite

	savedThisFrame := false
	escapedThisFrame := false
	triggerDiskSave := func() {
		if savedThisFrame || loadErr != "" {
			return
		}
		if !s.hasUnsavedEdits() {
			return
		}
		savedThisFrame = true
		_ = s.SaveToDisk()
	}
	triggerEscape := func() {
		if escapedThisFrame {
			return
		}
		escapedThisFrame = true
		s.dismissOverlaysOrToasts()
	}

	root.Children(func() {
		// 1. Unified Draggable Topbar (traffic-light and window-caption cleared)
		s.renderHeader(c, loadErr != "", dirty, importedID, importedFolder, importedOutOfSync, folderMenuOpen, pathPopoverOpen, triggerDiskSave)

		// 1b. Non-blocking floating Liquid Glass banner when file changed on disk while dirty
		if externalChanged && !confirmOverwrite && loadErr == "" {
			s.renderExternalChangeBanner(c)
		}

		// 2. Document Body: Error state OR full BlockEditor canvas (Compact: false)
		if loadErr != "" {
			s.renderLoadErrorState(c, loadErr)
		} else {
			s.renderEditorCanvas(c, snap, prefs, initialJSON, triggerEscape)
		}
	})

	// 3. Optional Destination Folder Picker & Compact Path Info Popovers
	if !modalOpen {
		if folderMenuOpen && importedID == "" {
			s.renderFolderPickerPopover(c, snap)
		}
		if pathPopoverOpen {
			s.renderPathInfoPopover(c)
		}
	}

	// 4. Unsaved-Changes Close Guard & External-Change Overwrite Modals
	if confirmOverwrite {
		s.renderOverwriteExternalDialog(c)
	} else if closePromptOpen {
		s.renderUnsavedCloseDialog(c)
	}

	// 5. Keyboard shortcuts (Save, Find / Replace, Close via guard, Esc closes popovers/toasts)
	if !modalOpen {
		if !savedThisFrame && loadErr == "" && c.Shortcut(ui.Cmd, ui.KeyS) {
			triggerDiskSave()
		}
		if loadErr == "" && s.editor != nil {
			if c.Shortcut(ui.Cmd|ui.Alt, ui.KeyF) {
				s.editor.OpenFindReplace(true)
			}
			if c.Shortcut(ui.Cmd, ui.KeyF) {
				s.editor.OpenFindReplace(false)
			}
		}
		if c.Shortcut(ui.Cmd, ui.KeyW) {
			if s.RequestClose() {
				s.forceCloseWindow()
			}
		}
		if !escapedThisFrame && c.Shortcut(0, ui.KeyEscape) {
			triggerEscape()
		}
	}

	// 6. Per-window Toaster (unified Save, copy path, reload, sync, and error feedback)
	s.toaster.Render(c)
}

func (s *ExternalMDSession) renderExternalChangeBanner(c *ui.Context) {
	ui.Row(c).Key("extmd-external-change-wrap").
		FillWidth().
		Padding(8, 16, 2, 16).
		Justify(ui.Center).
		Shrink(0).
		Children(func() {
			banner := ui.Row(c).Key("extmd-external-change-banner").
				MaxWidth(640).
				Padding(6, 10, 6, 12).
				Gap(10).
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween)
			design.ApplyLiquidGlass(c, banner, design.GlassPopover, design.RadiusPill)
			banner.Children(func() {
				design.InRaised(func() {
					ui.Row(c).Gap(7).AlignItems(ui.Center).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						design.Icon(c, "triangle-alert", 13.5, design.ColorWarningIcon())
						ui.Text(c, "This file changed on disk.").
							SingleLine().
							Shrink(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(12).
							FontWeight(500).
							TextColor(design.ColorForeground())
					})
					ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
						design.GhostButton("extmd-banner-keep-btn").
							Size(design.ButtonXs).
							Label("Keep mine").
							OnClick(func() {
								s.mu.Lock()
								s.dismissedExternalHash = s.externalDiskHash
								s.externalChangedOnDisk = false
								s.mu.Unlock()
								s.invalidate()
							}).
							Render(c)
						design.OutlineButton("extmd-banner-reload-btn").
							Size(design.ButtonXs).
							Icon("rotate-cw").
							Label("Reload from disk").
							OnClick(func() {
								s.ReloadFromDisk()
								s.mu.Lock()
								ok := s.loadErr == ""
								s.mu.Unlock()
								if ok {
									s.toaster.Show(design.NewToast(design.ToastInfo, "Reloaded changes from disk"))
									s.invalidate()
								}
							}).
							Render(c)
					})
				})
			})
		})
}

func (s *ExternalMDSession) renderHeader(
	c *ui.Context,
	hasLoadErr bool,
	dirty bool,
	importedID string,
	importedFolder string,
	importedOutOfSync bool,
	folderMenuOpen bool,
	pathPopoverOpen bool,
	triggerDiskSave func(),
) {
	btnRadius := design.RadiusPill
	pillRadius := design.RadiusPill
	hdrH, padLeft, padRight := companionTitleBarMetrics(c, extMDHeaderH, 16, 14)
	s.headerH = hdrH

	ui.Row(c).Key("extmd-header").
		FillWidth().
		Height(hdrH).
		Padding(0, padRight, 0, padLeft).
		Gap(10).
		AlignItems(ui.Center).
		BorderWidth(0, 0, 0.5, 0).
		BorderColor(design.ColorSurfaceRim()).
		Shrink(0).
		Children(func() {
			// Left: crisp filename + compact clickable parent folder badge + optional amber Unsaved dot
			ui.Row(c).Key("extmd-file-meta").
				Gap(7).
				AlignItems(ui.Center).
				Shrink(1).
				MinWidth(0).
				Children(func() {
					ui.Row(c).Key("extmd-file-title-drag").
						Gap(6).
						AlignItems(ui.Center).
						Shrink(1).
						MinWidth(0).
						DragWindow().
						Children(func() {
							design.Icon(c, "file-text", 14, design.ColorMutedForeground())

							ui.Text(c, s.fileName).
								Key("extmd-filename").
								SingleLine().
								Shrink(1).
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(13).
								FontWeight(600).
								TextColor(design.ColorForeground())
						})

					if s.parentDirName != "" {
						parentBtn := ui.ButtonBase(c.Key("extmd-parent-pill")).
							Label(s.parentDirName).
							Tooltip(s.displayFullPath).
							Height(22).
							Padding(0, 8, 0, 7).
							Radius(pillRadius).
							Row().
							Gap(4.5).
							AlignItems(ui.Center).
							Justify(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Shrink(0).
							Transition(design.WithMotion(c, design.TransitionColors())).
							OnClick(func() {
								s.mu.Lock()
								s.pathPopoverOpen = !s.pathPopoverOpen
								if s.pathPopoverOpen {
									s.folderMenuOpen = false
								}
								s.mu.Unlock()
								s.invalidate()
							})

						pillFg := design.ColorMutedForeground()
						if pathPopoverOpen || parentBtn.Hovered() {
							pillFg = design.ColorForeground()
							parentBtn.Background(design.ColorAccent()).Border(0.5, design.ColorBorder())
						} else {
							parentBtn.Background(design.ColorSurfaceSubtle()).Border(0.5, design.ColorCardBorder())
						}
						if parentBtn.Pressed() {
							parentBtn.Translate(0, 1)
						}
						parentBtn.Children(func() {
							design.Icon(c, "folder", 11.5, pillFg)
							ui.Text(c, s.parentDirName).
								Key("extmd-parent-dir").
								SingleLine().
								MaxWidth(130).
								Font(theme.UIFamily()).
								FontSize(11.5).
								FontWeight(500).
								TextColor(pillFg)
						})
						s.pathPopoverRect = parentBtn.Bounds()
					}

					if strings.TrimSpace(s.frontmatter.Raw) != "" {
						ui.Row(c).Key("extmd-frontmatter-pill").
							Height(22).
							Padding(0, 7).
							Radius(design.RadiusPill).
							Background(design.ColorSurfaceSubtle()).
							Border(0.5, design.ColorCardBorder()).
							AlignItems(ui.Center).
							Tooltip("Hidden YAML frontmatter will be preserved when saving to disk").
							Children(func() {
								ui.Text(c, "YAML").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(10.5).
									FontWeight(500).
									TextColor(design.ColorMutedForeground())
							})
					}
					if dirty {
						renderUnsavedStatusPill(c, "extmd", "Unsaved changes")
					}
				})

			// Middle: generous draggable handle
			ui.Box(c).Key("extmd-header-drag").Grow(1).FillHeight().DragWindow()

			// Right: Honest Save (⌘S) + Mote sync control (Save to Mote / Update in Mote / Saved in Mote · Open)
			ui.Row(c).Key("extmd-header-actions").
				Gap(8).
				AlignItems(ui.Center).
				Shrink(0).
				Children(func() {
					if !hasLoadErr {
						saveShortcut := design.FormatShortcut("⌘S")
						saveTip := "All changes saved to disk"
						if dirty {
							saveTip = "Save changes to disk (" + saveShortcut + ")"
						}
						saveBtn := ui.ButtonBase(c.Key("extmd-save-btn")).
							Label("Save").
							Tooltip(saveTip).
							Height(28).
							Padding(0, 9, 0, 9).
							Radius(btnRadius).
							Row().
							Gap(5).
							AlignItems(ui.Center).
							Justify(ui.Center).
							FocusRing(false).
							Shrink(0).
							Transition(design.WithMotion(c, design.TransitionColors()))

						saveFg := design.ColorMutedForeground()
						if dirty {
							saveFg = design.ColorBrandAccentForeground()
							saveBtn.Cursor(ui.CursorPointer).OnClick(triggerDiskSave)
							if saveBtn.Hovered() {
								saveBtn.Background(design.ColorBrandAccentHover()).Border(0.5, design.ColorBrandAccentHover())
							} else {
								saveBtn.Background(design.ColorBrandAccent()).Border(0.5, design.ColorBrandAccent())
							}
							if saveBtn.Pressed() {
								saveBtn.Translate(0, 1)
							}
						} else {
							// Clean state: dimmed & disabled with reserved hairline border so dirty transition causes 0pt reflow.
							saveBtn.Disabled(true).DimDisabled(false).Opacity(0.45).Cursor(ui.CursorDefault).Border(0.5, ui.Transparent)
						}
						saveBtn.Children(func() {
							design.Icon(c, "save", 13, saveFg)
							ui.Text(c, "Save").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(12).
								FontWeight(500).
								TextColor(saveFg)
							ui.Text(c, saveShortcut).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(10.5).
								TextColor(design.Alpha(saveFg, 0.72))
						})
					}

					if importedID != "" && importedOutOfSync && !hasLoadErr {
						// Post-import edited state: secondary "Update copy" split control (distinct from disk Save ⌘S).
						secFg := design.ColorForeground()
						secBg := design.ColorSurfaceSubtle()
						secHover := design.ColorAccent()
						secBorder := design.ColorCardBorder()
						openTip := "Open copied note in Mote"
						if importedFolder != "" {
							openTip = "Open copied note in Mote (" + importedFolder + ")"
						}
						syncGroup := ui.Row(c).Key("extmd-update-in-mote-split").
							Height(28).
							AlignItems(ui.Center).
							Radius(btnRadius).
							Border(0.5, secBorder).
							Clip().
							Shrink(0)
						syncGroup.Children(func() {
							updateBtn := ui.ButtonBase(c.Key("extmd-update-in-mote-btn")).
								Label("Update copy").
								Tooltip("Copy current edits into the Mote note (does not save the disk file)").
								Height(28).
								Padding(0, 10, 0, 10).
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
									_, _ = s.UpdateInMote()
								})

							if updateBtn.Hovered() {
								updateBtn.Background(secHover)
							} else {
								updateBtn.Background(secBg)
							}
							if updateBtn.Pressed() {
								updateBtn.Translate(0, 1)
							}
							updateBtn.Children(func() {
								design.Icon(c, "rotate-cw", 12.5, secFg)
								ui.Text(c, "Update copy").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(12).
									FontWeight(500).
									TextColor(secFg)
							})

							ui.Box(c).Key("extmd-update-split-sep").
								Width(1).
								Height(28).
								Background(secBg).
								Center().
								Shrink(0).
								Children(func() {
									ui.Box(c).Width(1).Height(14).Background(secBorder)
								})

							openSeg := ui.ButtonBase(c.Key("extmd-open-in-mote-btn")).
								Label("Open in Mote").
								Tooltip(openTip).
								Height(28).
								Width(28).
								Radius(0, btnRadius, btnRadius, 0).
								Center().
								FocusRing(false).
								Cursor(ui.CursorPointer).
								Shrink(0).
								Transition(design.WithMotion(c, design.TransitionColors())).
								OnClick(func() { s.OpenImportedInMain() })

							if openSeg.Hovered() {
								openSeg.Background(secHover)
							} else {
								openSeg.Background(secBg)
							}
							if openSeg.Pressed() {
								openSeg.Translate(0, 1)
							}
							openSeg.Children(func() {
								design.Icon(c, "external-link", 12, secFg)
							})
						})
					} else if importedID != "" {
						// Post-import state: calm confirmation pill to jump straight to the copied note in Mote.
						tip := "Open imported copy in Mote"
						if importedFolder != "" {
							tip = "Open imported copy in Mote (" + importedFolder + ")"
						}
						openBtn := ui.ButtonBase(c.Key("extmd-open-in-mote-btn")).
							Label("In Mote · Open").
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

						checkCol := design.ColorSuccess()
						pillBg := design.ColorSuccessSoft()
						if openBtn.Hovered() {
							pillBg = design.Alpha(checkCol, 0.20)
						}
						openBtn.Background(pillBg).Border(0.5, design.Alpha(checkCol, 0.34))
						if openBtn.Pressed() {
							openBtn.Translate(0, 1)
						}
						openBtn.Children(func() {
							design.Icon(c, "check", 13, checkCol)
							ui.Text(c, "In Mote · Open").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(12).
								FontWeight(500).
								TextColor(design.ColorForeground())
							design.Icon(c, "external-link", 11.5, design.ColorMutedForeground())
						})
					} else if !hasLoadErr {
						// Pre-import state: secondary "Import copy" split button so disk Save (⌘S) stays unambiguous.
						secFg := design.ColorForeground()
						secBg := design.ColorSurfaceSubtle()
						secHover := design.ColorAccent()
						secBorder := design.ColorCardBorder()
						splitGroup := ui.Row(c).Key("extmd-save-to-mote-split").
							Height(28).
							AlignItems(ui.Center).
							Radius(btnRadius).
							Border(0.5, secBorder).
							Clip().
							Shrink(0)
						splitGroup.Children(func() {
							mainBtn := ui.ButtonBase(c.Key("extmd-save-to-mote-btn")).
								Label("Import copy").
								Tooltip("Import a detached copy into your Mote Workspace (does not save the disk file)").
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
									s.mu.Lock()
									s.folderMenuOpen = false
									s.mu.Unlock()
									_, _ = s.SaveToMote(nil)
								})

							if mainBtn.Hovered() {
								mainBtn.Background(secHover)
							} else {
								mainBtn.Background(secBg)
							}
							if mainBtn.Pressed() {
								mainBtn.Translate(0, 1)
							}
							mainBtn.Children(func() {
								design.Icon(c, "import", 13, secFg)
								ui.Text(c, "Import copy").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(12).
									FontWeight(500).
									TextColor(secFg)
							})

							// Crisp subtle divider between direct import and folder picker chevron
							ui.Box(c).Key("extmd-split-sep").
								Width(1).
								Height(28).
								Background(secBg).
								Center().
								Shrink(0).
								Children(func() {
									ui.Box(c).Width(1).Height(14).Background(secBorder)
								})

							chevBtn := ui.ButtonBase(c.Key("extmd-save-to-mote-menu-btn")).
								Label("Choose destination folder").
								Tooltip("Import copy to a specific folder…").
								Height(28).
								Width(26).
								Radius(0, btnRadius, btnRadius, 0).
								Center().
								FocusRing(false).
								Cursor(ui.CursorPointer).
								Shrink(0).
								Transition(design.WithMotion(c, design.TransitionColors())).
								OnClick(func() {
									s.mu.Lock()
									s.folderMenuOpen = !s.folderMenuOpen
									if s.folderMenuOpen {
										s.pathPopoverOpen = false
									}
									s.mu.Unlock()
									s.invalidate()
								})

							if folderMenuOpen || chevBtn.Hovered() {
								chevBtn.Background(secHover)
							} else {
								chevBtn.Background(secBg)
							}
							chevBtn.Children(func() {
								design.Icon(c, "chevron-down", 12, secFg)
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

	hdrH := s.headerH
	if hdrH <= 0 {
		hdrH = extMDHeaderH
	}
	left, top, fitH, _ := placePopover(c, s.folderMenuRect, design.AlignEnd, design.MenuWMD, estH, 300)
	if minTop := hdrH + design.MenuSideOffset; top < minTop {
		top = minTop
	}
	closeFolderMenu := func() {
		s.mu.Lock()
		s.folderMenuOpen = false
		s.mu.Unlock()
		s.invalidate()
	}
	ui.Overlay(c, func() {
		pop := design.NewPopover("extmd-folder-popover").
			Menu().
			Width(design.MenuWMD).
			Fit(fitH).
			OnClickOutside(closeFolderMenu).
			Render(c, func(c *ui.Context) {
				if c.Shortcut(0, ui.KeyEscape) {
					closeFolderMenu()
					return
				}
				design.MenuLabel(c, "Import copy to")
				design.NewMenuItem("extmd-dest-home").
					Icon("home").
					Label("Workspace").
					OnClick(func() {
						s.mu.Lock()
						s.folderMenuOpen = false
						s.mu.Unlock()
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
								s.mu.Lock()
								s.folderMenuOpen = false
								s.mu.Unlock()
								target := fid
								_, _ = s.SaveToMote(&target)
							}).
							Render(c)
					}
				}
			})
		pop.Modal().Focusable().FocusRing(false).AutoFocus().
			Absolute().
			Left(left).
			Top(top)
	})
}

func (s *ExternalMDSession) renderPathInfoPopover(c *ui.Context) {
	const popW float32 = 300
	const estH float32 = 186

	closePopover := func() {
		s.mu.Lock()
		s.pathPopoverOpen = false
		s.mu.Unlock()
		s.invalidate()
	}

	hdrH := s.headerH
	if hdrH <= 0 {
		hdrH = extMDHeaderH
	}
	left, top, fitH, _ := placePopover(c, s.pathPopoverRect, design.AlignStart, popW, estH, 260)
	if minTop := hdrH + design.MenuSideOffset; top < minTop {
		top = minTop
	}
	ui.Overlay(c, func() {
		pop := design.NewPopover("extmd-path-popover").
			Menu().
			Width(popW).
			Fit(fitH).
			OnClickOutside(closePopover).
			Render(c, func(c *ui.Context) {
				if c.Shortcut(0, ui.KeyEscape) {
					closePopover()
					return
				}
				ui.Column(c).Key("extmd-path-popover-info").
					FillWidth().
					Padding(6, 12, 6, 12).
					Gap(5).
					Children(func() {
						ui.Text(c, "File location").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(11).
							FontWeight(500).
							TextColor(design.ColorMutedForeground())
						ui.Box(c).Key("extmd-path-popover-full").
							FillWidth().
							Padding(6, 8).
							Radius(6).
							Background(design.Pick(0xf4f5f7, 0x1a1c22)).
							Border(0.5, design.ColorCardBorder()).
							Children(func() {
								ui.Text(c, s.displayFullPath).
									MaxLines(3).
									Font(theme.UIFamily()).
									FontSize(11.5).
									FixedLineHeight(16).
									TextColor(design.ColorForeground())
							})
					})

				design.MenuSeparator(c)

				design.NewMenuItem("extmd-reveal-in-finder").
					Icon("folder-open").
					Label(revealInFinderLabel()).
					OnClick(func() {
						closePopover()
						_ = s.RevealInFinder()
					}).
					Render(c)

				design.NewMenuItem("extmd-copy-path").
					Icon("copy").
					Label("Copy path").
					OnClick(func() {
						c.WriteClipboard(s.filePath)
						closePopover()
						s.toaster.Show(design.NewToast(design.ToastSuccess, "Path copied"))
						s.invalidate()
					}).
					Render(c)

				design.NewMenuItem("extmd-reload-from-disk").
					Icon("rotate-cw").
					Label("Reload from disk").
					OnClick(func() {
						closePopover()
						s.ReloadFromDisk()
						s.mu.Lock()
						ok := s.loadErr == ""
						s.mu.Unlock()
						if ok {
							s.toaster.Show(design.NewToast(design.ToastInfo, "Reloaded changes from disk"))
							s.invalidate()
						}
					}).
					Render(c)
			})
		pop.Modal().Focusable().FocusRing(false).AutoFocus().
			Absolute().
			Left(left).
			Top(top)
	})
}

func (s *ExternalMDSession) renderUnsavedCloseDialog(c *ui.Context) {
	titleName := strings.TrimSpace(s.fileName)
	if titleName == "" {
		titleName = "this file"
	}
	title := fmt.Sprintf("Save changes to %s?", titleName)
	desc := "Your edits haven't been saved to disk yet."

	cancelClose := func() {
		s.mu.Lock()
		s.closePromptOpen = false
		s.mu.Unlock()
		s.invalidate()
	}
	discardAndClose := func() {
		s.mu.Lock()
		s.closePromptOpen = false
		s.mu.Unlock()
		s.forceCloseWindow()
	}
	saveAndClose := func() {
		if err := s.SaveToDisk(); err != nil {
			s.mu.Lock()
			s.closePromptOpen = false
			if errors.Is(err, ErrExternalFileModified) {
				s.pendingCloseAfterOverwrite = true
			}
			s.mu.Unlock()
			s.invalidate()
			return
		}
		s.mu.Lock()
		s.closePromptOpen = false
		s.mu.Unlock()
		s.forceCloseWindow()
	}

	ui.Overlay(c, func() {
		design.Scrim(c, "extmd-close-scrim", cancelClose, func(c *ui.Context) {
			// Intentionally omit OnEnter and remove Discard from modal auto-focus/tab order so
			// bare Enter NEVER triggers Discard or silently mutates disk.
			dlg := design.NewAlertDialog("extmd-unsaved-close-dialog").
				Destructive(true).
				Width(440).
				Title(title).
				Description(desc).
				OnEscape(cancelClose).
				Footer(func(c *ui.Context) {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						discardBtn := design.DestructiveButton("extmd-close-discard-btn").
							Size(design.ButtonSm).
							Label("Discard changes").
							OnClick(discardAndClose).
							Render(c)
						discardBtn.TabStop(false)
						ui.Spacer(c)
						design.OutlineButton("extmd-close-cancel-btn").
							Size(design.ButtonSm).
							Label("Cancel").
							OnClick(cancelClose).
							Render(c)
						design.AccentButton("extmd-close-save-btn").
							Size(design.ButtonSm).
							Label("Save & Close").
							OnClick(saveAndClose).
							Render(c)
					})
				}).
				Render(c, nil)
			dlg.Focusable().FocusRing(false).AutoFocus()
		})
	})
}

func (s *ExternalMDSession) renderOverwriteExternalDialog(c *ui.Context) {
	titleName := strings.TrimSpace(s.fileName)
	if titleName == "" {
		titleName = "this file"
	}
	title := fmt.Sprintf("%s changed on disk", titleName)
	desc := "Another app updated this file after you opened it. Overwriting will replace those changes on disk."

	cancelOverwrite := func() {
		s.mu.Lock()
		s.confirmOverwriteExternal = false
		s.pendingCloseAfterOverwrite = false
		s.mu.Unlock()
		s.invalidate()
	}
	reloadDisk := func() {
		s.ReloadFromDisk()
		s.mu.Lock()
		ok := s.loadErr == ""
		s.mu.Unlock()
		if ok {
			s.toaster.Show(design.NewToast(design.ToastInfo, "Reloaded changes from disk"))
			s.invalidate()
		}
	}
	confirmOverwrite := func() {
		s.mu.Lock()
		s.confirmedOverwriteHash = s.externalDiskHash
		s.confirmOverwriteExternal = false
		closeAfter := s.pendingCloseAfterOverwrite
		s.pendingCloseAfterOverwrite = false
		s.mu.Unlock()
		if err := s.SaveToDisk(); err == nil && closeAfter {
			s.forceCloseWindow()
		}
	}

	ui.Overlay(c, func() {
		design.Scrim(c, "extmd-overwrite-scrim", cancelOverwrite, func(c *ui.Context) {
			design.NewAlertDialog("extmd-overwrite-dialog").
				Destructive(true).
				Width(460).
				Title(title).
				Description(desc).
				OnEscape(cancelOverwrite).
				Footer(func(c *ui.Context) {
					row := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8)
					focusedOnce := ui.Local(row, "cancelFocused", func() bool { return false })
					row.Children(func() {
						design.DestructiveButton("extmd-overwrite-confirm-btn").
							Size(design.ButtonSm).
							Label("Overwrite file").
							OnClick(confirmOverwrite).
							Render(c)
						ui.Spacer(c)
						design.OutlineButton("extmd-overwrite-reload-btn").
							Size(design.ButtonSm).
							Label("Reload from disk").
							OnClick(reloadDisk).
							Render(c)
						cancelBtn := design.OutlineButton("extmd-overwrite-cancel-btn").
							Size(design.ButtonSm).
							Label("Cancel").
							OnClick(cancelOverwrite).
							Render(c)
						if !*focusedOnce {
							*focusedOnce = true
							cancelBtn.Focus()
						}
					})
				}).
				Render(c, nil)
		})
	})
}

func (s *ExternalMDSession) renderEditorCanvas(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	initialJSON json.RawMessage,
	onEscape func(),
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
				NoteID:                 s.editorDocID(),
				InitialJSON:            initialJSON,
				Compact:                false,
				ReadOnly:               false,
				DisableComments:        true,
				DisableWorkspaceEmbeds: true,
				ShowTOC:                true,
				Placeholder:            "Press '/' for commands, or start writing…",
				PageWidth:              pageWidth,
				PaperWidth:             int(colMaxW),
				Templates:              tplSummaries,
				Renderer:               s.app.renderer,
				OnChange:               nil,
				OnDirty: func() {
					s.onEditorDirty()
				},
				OnEscape: func() {
					if onEscape != nil {
						onEscape()
					} else {
						s.dismissOverlaysOrToasts()
					}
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

// --- Pure Helpers for External Markdown Frontmatter, Images, Titles & Atomic Save ---

func compactParentDirName(parentDir string) string {
	clean := filepath.Clean(strings.TrimSpace(parentDir))
	if clean == "" || clean == "." {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if clean == filepath.Clean(home) {
			return "~"
		}
	}
	base := filepath.Base(clean)
	if base == "" || base == "." || base == string(filepath.Separator) {
		return clean
	}
	return base
}

func revealInFinderLabel() string {
	switch runtime.GOOS {
	case "darwin":
		return "Reveal in Finder"
	case "windows":
		return "Show in Explorer"
	default:
		return "Show in Files"
	}
}

func revealFileInOS(filePath string) error {
	clean := strings.TrimSpace(filePath)
	if clean == "" {
		return errors.New("empty file path")
	}
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", "-R", clean).Start()
	case "windows":
		return exec.Command("explorer", "/select,"+clean).Start()
	default:
		return exec.Command("xdg-open", filepath.Dir(clean)).Start()
	}
}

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
