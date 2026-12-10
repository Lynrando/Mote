package desktop

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/assets"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
)

const (
	// ExternalMDDefaultTitle is the fallback native OS window title for standalone external Markdown windows.
	ExternalMDDefaultTitle = "Markdown — Mote"
	// ExternalMDWidth and ExternalMDHeight define the default standalone document window geometry.
	ExternalMDWidth     = 820
	ExternalMDHeight    = 720
	ExternalMDMinWidth  = 520
	ExternalMDMinHeight = 400
	// ExternalMDCascadeStepX and ExternalMDCascadeStepY offset simultaneously opened standalone
	// Markdown windows so opening multiple files never stacks them invisibly on top of each other.
	ExternalMDCascadeStepX = 28
	ExternalMDCascadeStepY = 28
	// ExternalMDCascadeWrap wraps cascade offsets after 8 open steps so windows stay on-screen.
	ExternalMDCascadeWrap = 8
)

// ExternalMDHooks connects an independent ExternalMDSession UI view to its native OS window
// and the main Mote desktop shell.
type ExternalMDHooks struct {
	// SetWindowTitle updates the native OS window title.
	SetWindowTitle func(title string)
	// SetDocumentEdited updates the native OS edited indicator (e.g. macOS close-button dot).
	SetDocumentEdited func(edited bool)
	// OpenNoteInMainWindow brings the main Mote window forward and focuses noteID.
	OpenNoteInMainWindow func(noteID string)
	// CloseWindow requests closing this standalone Markdown window through its close guard.
	CloseWindow func()
	// ForceCloseWindow bypasses the unsaved-changes close guard and closes the window immediately
	// (used after Save & Close or Discard confirmation).
	ForceCloseWindow func()
	// RegisterCloseGuard registers a callback consulted on window close. Returning true allows
	// immediate close; returning false prevents destruction so the session can prompt the user.
	RegisterCloseGuard func(fn func() bool)
	// RegisterCloseCleanup registers the session's teardown callback (invoked once on window close / shutdown).
	RegisterCloseCleanup func(fn func())
	// RegisterFocusHook registers a callback invoked whenever the standalone Markdown window receives focus.
	RegisterFocusHook func(fn func())
	// Invalidate requests a repaint of this standalone Markdown window.
	Invalidate func()
	// RenderHTMLBlock renders an htmlBlock inside this standalone window's sandboxed WebView pool.
	RenderHTMLBlock func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool
}

type externalMDDocumentEditedSetter interface {
	SetDocumentEdited(edited bool)
}

type externalMDRepresentedFileSetter interface {
	SetRepresentedFile(path string)
}

// ExternalMDWindow abstracts the subset of *mygo.Window used by ExternalMDWindowManager so the
// standalone document window lifecycle can be unit tested without a live GUI event loop.
type ExternalMDWindow interface {
	Show()
	Focus()
	Close()
	Invalidate()
	IsDestroyed() bool
	SetTitle(title string)
	SetIcon(png []byte) error
	OnClose(fn func(e *mygo.CloseEvent)) (off func())
	OnClosed(fn func()) (off func())
}

// ExternalMDWindowDriver creates native ExternalMDWindow instances and reports primary display bounds.
type ExternalMDWindowDriver interface {
	NewWindow(opts mygo.WindowOptions) ExternalMDWindow
	WorkArea() mygo.Rectangle
}

type mygoExternalMDWindowDriver struct{}

func (mygoExternalMDWindowDriver) NewWindow(opts mygo.WindowOptions) ExternalMDWindow {
	return mygo.NewWindow(opts)
}

func (mygoExternalMDWindowDriver) WorkArea() mygo.Rectangle {
	return mygo.Screen.PrimaryDisplay().WorkArea
}

// IsMarkdownExtension reports whether p ends with a recognized Markdown file extension
// (.md, .markdown, .mdown, .mkd), case-insensitively.
func IsMarkdownExtension(p string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(p))) {
	case ".md", ".markdown", ".mdown", ".mkd":
		return true
	default:
		return false
	}
}

func decodeFilePathArg(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "file://") {
		if u, err := url.Parse(s); err == nil && strings.EqualFold(u.Scheme, "file") {
			decoded := u.Path
			if unescaped, err := url.PathUnescape(decoded); err == nil {
				decoded = unescaped
			}
			p := filepath.FromSlash(decoded)
			if runtime.GOOS == "windows" && strings.HasPrefix(p, `\`) && len(p) > 2 && p[2] == ':' {
				p = strings.TrimPrefix(p, `\`)
			}
			return p
		}
	}
	if s == "~" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return home
		}
	} else if strings.HasPrefix(s, "~/") || strings.HasPrefix(s, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, s[2:])
		}
	}
	return s
}

// ResolveExternalMarkdownPath classifies raw as an external local Markdown file path, resolving
// relative paths against workingDir (or the current working directory if empty).
// Returns the cleaned absolute path and true if raw has a Markdown extension (and is not a directory)
// or exists on disk as a regular file / symlink resolving to a Markdown file.
func ResolveExternalMarkdownPath(raw, workingDir string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "-") {
		return "", false
	}

	decoded := decodeFilePathArg(trimmed)
	if decoded == "" {
		return "", false
	}

	absPath := decoded
	if !filepath.IsAbs(absPath) {
		base := strings.TrimSpace(workingDir)
		if base != "" {
			absPath = filepath.Join(base, absPath)
		}
		if resolved, err := filepath.Abs(absPath); err == nil {
			absPath = resolved
		}
	}
	absPath = filepath.Clean(absPath)

	if IsMarkdownExtension(absPath) {
		if info, err := os.Stat(absPath); err == nil && info.IsDir() {
			return "", false
		}
		return absPath, true
	}

	// Non-standard filename (e.g. extensionless symlink pointing to a .md file on disk).
	if info, err := os.Stat(absPath); err == nil && info.Mode().IsRegular() {
		if target, err := filepath.EvalSymlinks(absPath); err == nil && IsMarkdownExtension(target) {
			return absPath, true
		}
	}
	return "", false
}

// CanonicalExternalMDPath returns the deduplication key for an external Markdown file path:
// cleaned absolute path with symlink resolution fallback when the file exists on disk.
func CanonicalExternalMDPath(rawPath string) string {
	decoded := decodeFilePathArg(rawPath)
	if decoded == "" {
		return ""
	}
	clean := decoded
	if !filepath.IsAbs(clean) {
		if abs, err := filepath.Abs(clean); err == nil {
			clean = abs
		}
	}
	clean = filepath.Clean(clean)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil && strings.TrimSpace(resolved) != "" {
		clean = filepath.Clean(resolved)
	}
	return clean
}

// IsDesktopValueFlag reports whether flagArg is a desktop/server flag that consumes the next CLI token.
func IsDesktopValueFlag(flagArg string) bool {
	switch flagArg {
	case "--data", "-data",
		"--addr", "-addr",
		"--cors-origins", "-cors-origins",
		"--max-blob-mb", "-max-blob-mb",
		"--thumb-cache-mb", "-thumb-cache-mb",
		"--quicknote-hotkey", "-quicknote-hotkey":
		return true
	default:
		return false
	}
}

// ExtractExternalMarkdownPaths extracts all external Markdown file arguments from a desktop or
// second-instance argument slice, resolving relative paths against workingDir and deduplicating
// by canonical path while preserving order.
func ExtractExternalMarkdownPaths(args []string, workingDir string) []string {
	if len(args) == 0 {
		return nil
	}
	var (
		out         []string
		seen        = make(map[string]struct{})
		afterDouble bool
	)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !afterDouble {
			if i == 0 && arg == "desktop" {
				continue
			}
			if arg == "--" {
				afterDouble = true
				continue
			}
			if strings.HasPrefix(arg, "-psn_") {
				continue
			}
			if IsDesktopValueFlag(arg) {
				i++ // skip flag value token
				continue
			}
			if strings.HasPrefix(arg, "-") {
				continue
			}
		}
		if absPath, ok := ResolveExternalMarkdownPath(arg, workingDir); ok {
			canon := CanonicalExternalMDPath(absPath)
			if canon == "" {
				continue
			}
			if _, dup := seen[canon]; dup {
				continue
			}
			seen[canon] = struct{}{}
			out = append(out, absPath)
		}
	}
	return out
}

// FormatExternalMDWindowTitle formats the native window title for an external Markdown file path.
func FormatExternalMDWindowTitle(path string) string {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return ExternalMDDefaultTitle
	}
	base := strings.TrimSpace(filepath.Base(clean))
	if base == "" || base == "." || base == string(filepath.Separator) {
		return ExternalMDDefaultTitle
	}
	return base + " — Mote"
}

// ExternalMDStateKey returns a stable, JSON-safe MyGo StateKey for an external Markdown file path.
func ExternalMDStateKey(canonicalPath string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(canonicalPath)))
	return "external-md:" + hex.EncodeToString(sum[:8])
}

// ComputeExternalMDWindowPosition returns the initial top-left (x, y) coordinates for cascade slot
// on the primary display's work area, offsetting each simultaneous standalone Markdown window by +28,+28 DIPs.
func ComputeExternalMDWindowPosition(workArea mygo.Rectangle, slot int) (int, int) {
	if slot < 0 {
		slot = 0
	}
	baseX := 120
	baseY := 80
	if workArea.Width > 0 && workArea.Height > 0 {
		baseX = workArea.X + (workArea.Width-ExternalMDWidth)/2
		baseY = workArea.Y + (workArea.Height-ExternalMDHeight)/3
		if baseX < workArea.X+24 {
			baseX = workArea.X + 24
		}
		if baseY < workArea.Y+24 {
			baseY = workArea.Y + 24
		}
	}

	step := slot % ExternalMDCascadeWrap
	x := baseX + step*ExternalMDCascadeStepX
	y := baseY + step*ExternalMDCascadeStepY

	if workArea.Width > 0 && workArea.Height > 0 {
		maxX := workArea.X + workArea.Width - ExternalMDWidth - 16
		maxY := workArea.Y + workArea.Height - ExternalMDHeight - 16
		if maxX > workArea.X+16 && x > maxX {
			x = maxX
		}
		if maxY > workArea.Y+16 && y > maxY {
			y = maxY
		}
	}
	return x, y
}

// BuildExternalMDWindowOptions returns the canonical pure native GPU WindowOptions for an
// independent standalone external Markdown document window (regular window, NOT forced always-on-top).
func BuildExternalMDWindowOptions(filePath string, x, y int, content mygo.Content) mygo.WindowOptions {
	canon := CanonicalExternalMDPath(filePath)
	return mygo.WindowOptions{
		Title:                FormatExternalMDWindowTitle(filePath),
		Content:              content,
		Width:                ExternalMDWidth,
		Height:               ExternalMDHeight,
		MinWidth:             ExternalMDMinWidth,
		MinHeight:            ExternalMDMinHeight,
		X:                    x,
		Y:                    y,
		TitleBarStyle:        mygo.TitleBarHidden,
		TrafficLightPosition: &mygo.Point{X: 16, Y: 18},
		Vibrancy:             mygo.VibrancyGlass,
		CornerRadius:         20,
		AlwaysOnTop:          false,
		BackgroundColor:      "light-dark(#f5f9ff, #141a28)",
		StateKey:             ExternalMDStateKey(canon),
	}
}

// RenderDefaultExternalMDView draws a minimal pure-MyGo fallback standalone Markdown window
// when Options.BuildExternalMDView is not provided.
func RenderDefaultExternalMDView(c *ui.Context, filePath string, hooks ExternalMDHooks) {
	c.Root().Background(theme.BgBody())
	bar := c.TitleBar()
	displayTitle := FormatExternalMDWindowTitle(filePath)

	ui.Column(c).Fill().Children(func() {
		ui.Row(c).
			Height(max(bar.Height, 48)).
			Padding(0, 14, 0, max(bar.Left+12, 76)).
			Gap(8).
			AlignItems(ui.Center).
			DragWindow().
			Children(func() {
				ui.Text(c, displayTitle).
					SingleLine().
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(13).
					FontWeight(500).
					TextColor(theme.Text())
				if hooks.CloseWindow != nil && ui.Button(c, "Close").Clicked() {
					hooks.CloseWindow()
				}
			})

		ui.Column(c).
			Grow(1).
			Padding(24).
			Gap(8).
			Children(func() {
				ui.Text(c, filePath).
					Font(theme.UIFamily()).
					FontSize(13).
					TextColor(theme.TextCaption())
			})
	})
}

// ExternalMDAppearance captures the shared theme and layout/typography preference fields that
// affect standalone external Markdown window rendering. It is a comparable value struct so
// shared invalidation broadcasts can skip unchanged windows with zero allocations.
type ExternalMDAppearance struct {
	Dark              bool
	Surface           theme.SurfacePreset
	OpaqueWindow      bool
	UIFont            float32
	UIFamily          string
	ThemeMode         string
	SurfaceMaterial   string
	PrefsOpaqueWindow bool
	UIFontScale       string
	PageWidth         string
	PaperWidth        int
	Typography        string
	Language          string
	BitmapGen         uint64
}

// ExternalMDAppearanceFromPrefs converts prefs combined with the live internal/theme state
// into a comparable ExternalMDAppearance snapshot.
func ExternalMDAppearanceFromPrefs(prefs state.UIPrefs) ExternalMDAppearance {
	return ExternalMDAppearance{
		Dark:              theme.Dark(),
		Surface:           theme.Surface(),
		OpaqueWindow:      theme.OpaqueWindow(),
		UIFont:            theme.UIFont(),
		UIFamily:          theme.UIFamily(),
		ThemeMode:         string(prefs.ThemeMode),
		SurfaceMaterial:   prefs.SurfaceMaterial,
		PrefsOpaqueWindow: prefs.OpaqueWindow,
		UIFontScale:       prefs.UIFontScale,
		PageWidth:         prefs.PageWidth,
		PaperWidth:        prefs.PaperWidth,
		Typography:        string(prefs.Typography),
		Language:          prefs.Language,
	}
}

func mergeExternalMDThemeState(a ExternalMDAppearance) ExternalMDAppearance {
	a.Dark = theme.Dark()
	a.Surface = theme.Surface()
	a.OpaqueWindow = theme.OpaqueWindow()
	a.UIFont = theme.UIFont()
	a.UIFamily = theme.UIFamily()
	return a
}

// ExternalMDWindowManagerConfig configures an ExternalMDWindowManager instance.
type ExternalMDWindowManagerConfig struct {
	Driver              ExternalMDWindowDriver
	Logger              *slog.Logger
	StartDeferred       bool // When true, EnqueueOrOpen queues paths until MarkReady() is called.
	BuildView           func(filePath string, hooks ExternalMDHooks) func(c *ui.Context)
	FocusMainNote       func(noteID string)
	AddInvalidateSource func(fn func()) func()
	// ReadAppearance, when non-nil, reads the current shared theme/prefs snapshot so global
	// AddInvalidateSource broadcasts only repaint visible standalone Markdown windows when
	// theme, font, typography, or page-width preferences actually changed. Standalone window
	// actions always invalidate directly via ExternalMDHooks.Invalidate regardless of this hook.
	// When nil, all visible AddInvalidateSource notifications pass through so callers that do
	// not supply ReadAppearance never miss ThemeMode or PageWidth changes made via UpdatePrefs.
	ReadAppearance      func() ExternalMDAppearance
	SharedHTMLResources *SharedHTMLPoolResources
	OnAfterPaint        func()
	OnFileOpened   func(filePath string)
	OnWindowClosed func(filePath string)
}

type externalMDWindowEntry struct {
	canonPath        string
	displayPath      string
	slot             int
	lastTitle        string
	win              ExternalMDWindow
	htmlPool         *HTMLBlockPool
	closeGuardFn     func() bool
	cleanupFn        func()
	focusFn          func()
	unsubInv         func()
	unsubVis         func()
	unsubFocus       func()
	visible          atomic.Bool
	staleWhileHidden atomic.Bool
	hasAppearance    bool
	lastAppearance   ExternalMDAppearance
	forceClosing     bool
	cleanedUp        bool
}

// ExternalMDWindowManager coordinates standalone document windows for external local Markdown files,
// keyed by canonical absolute path. It handles cold pre-ready open-file queues, warm OS open-file
// events, single-instance CLI argument forwarding, path deduplication, cascade placement, and shutdown.
type ExternalMDWindowManager struct {
	cfg ExternalMDWindowManagerConfig

	mu          sync.Mutex
	ready       bool
	shutdown    bool
	pending     []string
	pendingSeen map[string]struct{}
	windows     map[string]*externalMDWindowEntry
}

// NewExternalMDWindowManager constructs an ExternalMDWindowManager backed by cfg.Driver
// (defaults to native mygo.NewWindow / mygo.Screen).
func NewExternalMDWindowManager(cfg ExternalMDWindowManagerConfig) *ExternalMDWindowManager {
	if cfg.Driver == nil {
		cfg.Driver = mygoExternalMDWindowDriver{}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &ExternalMDWindowManager{
		cfg:         cfg,
		ready:       !cfg.StartDeferred,
		pendingSeen: make(map[string]struct{}),
		windows:     make(map[string]*externalMDWindowEntry),
	}
}

// EnqueueOrOpen validates path as an external Markdown file. If the desktop runtime is not yet
// ready (cold launch before WhenReady), path is queued for MarkReady(); otherwise its standalone
// window is opened (or focused if already open) immediately.
func (m *ExternalMDWindowManager) EnqueueOrOpen(rawPath string) bool {
	absPath, ok := ResolveExternalMarkdownPath(rawPath, "")
	if !ok {
		return false
	}
	canon := CanonicalExternalMDPath(absPath)
	if canon == "" {
		return false
	}

	m.mu.Lock()
	if m.shutdown {
		m.mu.Unlock()
		return false
	}
	if !m.ready {
		if _, dup := m.pendingSeen[canon]; !dup {
			m.pendingSeen[canon] = struct{}{}
			m.pending = append(m.pending, absPath)
		}
		m.mu.Unlock()
		return true
	}
	m.mu.Unlock()

	return m.OpenFile(absPath)
}

// MarkReady transitions the manager to ready state and opens all Markdown files queued during
// cold launch (from CLI arguments or pre-ready OS OnOpenFile callbacks).
// Returns the number of queued files dispatched.
func (m *ExternalMDWindowManager) MarkReady() int {
	m.mu.Lock()
	if m.shutdown {
		m.mu.Unlock()
		return 0
	}
	m.ready = true
	queued := append([]string(nil), m.pending...)
	m.pending = nil
	clear(m.pendingSeen)
	m.mu.Unlock()

	opened := 0
	for _, p := range queued {
		if m.OpenFile(p) {
			opened++
		}
	}
	return opened
}

// PendingCount returns the number of pre-ready queued Markdown paths awaiting MarkReady.
func (m *ExternalMDWindowManager) PendingCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.pending)
}

// HandleSecondInstance parses args forwarded from a second Mote invocation against workingDir
// and opens (or queues if not yet ready) every external Markdown file found.
// Returns the number of external Markdown files handled.
func (m *ExternalMDWindowManager) HandleSecondInstance(args []string, workingDir string) int {
	paths := ExtractExternalMarkdownPaths(args, workingDir)
	handled := 0
	for _, p := range paths {
		if m.EnqueueOrOpen(p) {
			handled++
		}
	}
	return handled
}

// OpenFile opens rawPath in an independent standalone external Markdown window.
// If the same canonical file path already has an open window, it shows and focuses that window
// without creating a duplicate.
func (m *ExternalMDWindowManager) OpenFile(rawPath string) bool {
	absPath, ok := ResolveExternalMarkdownPath(rawPath, "")
	if !ok {
		return false
	}
	canon := CanonicalExternalMDPath(absPath)
	if canon == "" {
		return false
	}

	m.mu.Lock()
	if m.shutdown {
		m.mu.Unlock()
		return false
	}
	if !m.ready {
		if _, dup := m.pendingSeen[canon]; !dup {
			m.pendingSeen[canon] = struct{}{}
			m.pending = append(m.pending, absPath)
		}
		m.mu.Unlock()
		return true
	}
	if existing, exists := m.windows[canon]; exists {
		w := existing.win
		if w != nil && !w.IsDestroyed() {
			existing.visible.Store(true)
			existing.staleWhileHidden.Store(false)
			focusFn := existing.focusFn
			m.mu.Unlock()
			w.Show()
			w.Focus()
			if focusFn != nil {
				focusFn()
			}
			w.Invalidate()
			return true
		}
		if w != nil && w.IsDestroyed() {
			delete(m.windows, canon)
		} else {
			// Window creation is already in flight.
			m.mu.Unlock()
			return true
		}
	}

	slot := m.nextAvailableSlotLocked()
	title := FormatExternalMDWindowTitle(absPath)
	entry := &externalMDWindowEntry{
		canonPath:   canon,
		displayPath: absPath,
		slot:        slot,
		lastTitle:   title,
	}
	m.windows[canon] = entry
	m.mu.Unlock()

	hooks := m.buildHooksForEntry(entry)

	var viewFn func(c *ui.Context)
	if m.cfg.BuildView != nil {
		viewFn = m.cfg.BuildView(absPath, hooks)
	}
	if viewFn == nil {
		capturedPath := absPath
		viewFn = func(c *ui.Context) {
			RenderDefaultExternalMDView(c, capturedPath, hooks)
		}
	}

	hasAppearanceReader := m.cfg.ReadAppearance != nil
	if hasAppearanceReader {
		initialAppearance := m.readAppearance()
		m.mu.Lock()
		entry.lastAppearance = initialAppearance
		entry.hasAppearance = true
		m.mu.Unlock()
	}

	x, y := ComputeExternalMDWindowPosition(m.cfg.Driver.WorkArea(), slot)
	winOpts := BuildExternalMDWindowOptions(absPath, x, y, ui.View(func(c *ui.Context) {
		entry.visible.Store(true)
		entry.staleWhileHidden.Store(false)
		var paintedAppearance ExternalMDAppearance
		if hasAppearanceReader {
			// Capture prefs BEFORE viewFn so concurrent pref updates mid-frame are never masked.
			paintedAppearance = m.cfg.ReadAppearance()
		}
		m.mu.Lock()
		hp := entry.htmlPool
		m.mu.Unlock()
		if hp != nil {
			hp.BeginFrame()
		}
		viewFn(c)
		if hp != nil {
			hp.EndFrame()
		}
		if hasAppearanceReader {
			// Capture live internal/theme state AFTER viewFn applies prefs to internal/theme.
			paintedAppearance = mergeExternalMDThemeState(paintedAppearance)
			m.mu.Lock()
			entry.lastAppearance = paintedAppearance
			entry.hasAppearance = true
			m.mu.Unlock()
		}
		if m.cfg.OnAfterPaint != nil {
			m.cfg.OnAfterPaint()
		}
	}))

	w := m.cfg.Driver.NewWindow(winOpts)
	if w == nil {
		m.mu.Lock()
		if cur, ok := m.windows[canon]; ok && cur == entry {
			delete(m.windows, canon)
		}
		m.mu.Unlock()
		m.cleanupEntry(entry)
		return false
	}

	m.mu.Lock()
	if m.shutdown {
		if cur, ok := m.windows[canon]; ok && cur == entry {
			delete(m.windows, canon)
		}
		m.mu.Unlock()
		m.cleanupEntry(entry)
		if !w.IsDestroyed() {
			w.Close()
		}
		return false
	}
	entry.win = w
	entry.visible.Store(!winOpts.Hidden)
	if mw, ok := w.(*mygo.Window); ok {
		entry.htmlPool = NewHTMLBlockPool(mw, func() {
			if mw.IsDestroyed() {
				return
			}
			if !entry.visible.Load() {
				entry.staleWhileHidden.Store(true)
				return
			}
			mw.Invalidate()
		}, HTMLPoolConfig{
			MaxLiveWebViews:    DefaultSecondaryMaxLiveHTMLWebViews,
			SharedResources:    m.cfg.SharedHTMLResources,
			UseSharedDiskStore: false,
			ShouldPersistSlot:  func(string) (string, bool) { return "", false },
			IsWindowVisible:    entry.visible.Load,
		})
	}
	m.mu.Unlock()

	if unsubVis := bindWindowVisibility(w, &entry.visible, func() {
		if w.IsDestroyed() {
			return
		}
		stale := entry.staleWhileHidden.Swap(false)
		if hasAppearanceReader {
			cur := m.readAppearance()
			m.mu.Lock()
			if entry.cleanedUp {
				m.mu.Unlock()
				return
			}
			changed := !entry.hasAppearance || entry.lastAppearance != cur
			if changed {
				entry.lastAppearance = cur
				entry.hasAppearance = true
			}
			m.mu.Unlock()
			if !changed && !stale {
				return
			}
		} else if !stale {
			return
		}
		w.Invalidate()
	}, func() {
		m.destroyEntryLiveHTML(entry)
	}); unsubVis != nil {
		m.mu.Lock()
		if entry.cleanedUp {
			m.mu.Unlock()
			unsubVis()
		} else {
			entry.unsubVis = unsubVis
			m.mu.Unlock()
		}
	}

	if fh, ok := w.(windowFocusHook); ok {
		unsubFocus := fh.OnFocus(func() {
			m.mu.Lock()
			fn := entry.focusFn
			cleaned := entry.cleanedUp
			m.mu.Unlock()
			if !cleaned && fn != nil {
				fn()
			}
		})
		m.mu.Lock()
		if entry.cleanedUp {
			m.mu.Unlock()
			if unsubFocus != nil {
				unsubFocus()
			}
		} else {
			entry.unsubFocus = unsubFocus
			m.mu.Unlock()
		}
	}

	if err := w.SetIcon(assets.AppIconPNG()); err != nil {
		m.cfg.Logger.Debug("failed to set external markdown window icon", "path", absPath, "error", err)
	}
	if rf, ok := w.(externalMDRepresentedFileSetter); ok {
		rf.SetRepresentedFile(absPath)
	}

	if m.cfg.AddInvalidateSource != nil {
		unsub := m.cfg.AddInvalidateSource(func() {
			if w.IsDestroyed() {
				return
			}
			if !entry.visible.Load() {
				if !hasAppearanceReader {
					entry.staleWhileHidden.Store(true)
				}
				return
			}
			if hasAppearanceReader {
				cur := m.readAppearance()
				m.mu.Lock()
				changed := !entry.hasAppearance || entry.lastAppearance != cur
				if changed {
					entry.lastAppearance = cur
					entry.hasAppearance = true
				}
				m.mu.Unlock()
				if !changed {
					return
				}
			}
			w.Invalidate()
		})
		m.mu.Lock()
		if entry.cleanedUp {
			m.mu.Unlock()
			unsub()
		} else {
			entry.unsubInv = unsub
			m.mu.Unlock()
		}
	}

	w.OnClose(func(e *mygo.CloseEvent) {
		m.mu.Lock()
		allow := m.shutdown || entry.forceClosing || entry.cleanedUp
		guard := entry.closeGuardFn
		m.mu.Unlock()
		if allow || guard == nil {
			m.destroyEntryLiveHTML(entry)
			return
		}
		if !guard() {
			if e != nil {
				e.PreventDefault()
			}
			if !w.IsDestroyed() {
				w.Invalidate()
			}
			return
		}
		m.destroyEntryLiveHTML(entry)
	})

	w.OnClosed(func() {
		entry.visible.Store(false)
		m.handleEntryClosed(entry)
	})

	w.Focus()

	if m.cfg.OnFileOpened != nil {
		m.cfg.OnFileOpened(absPath)
	}
	return true
}

func (m *ExternalMDWindowManager) buildHooksForEntry(entry *externalMDWindowEntry) ExternalMDHooks {
	canonPath := entry.canonPath
	return ExternalMDHooks{
		SetWindowTitle: func(title string) {
			clean := strings.TrimSpace(title)
			if clean == "" {
				clean = FormatExternalMDWindowTitle(entry.displayPath)
			}
			m.mu.Lock()
			if entry.lastTitle == clean {
				m.mu.Unlock()
				return
			}
			entry.lastTitle = clean
			w := entry.win
			m.mu.Unlock()
			if w != nil && !w.IsDestroyed() {
				w.SetTitle(clean)
			}
		},
		SetDocumentEdited: func(edited bool) {
			m.mu.Lock()
			w := entry.win
			m.mu.Unlock()
			if w != nil && !w.IsDestroyed() {
				if setter, ok := w.(externalMDDocumentEditedSetter); ok {
					setter.SetDocumentEdited(edited)
				}
			}
		},
		OpenNoteInMainWindow: func(noteID string) {
			if m.cfg.FocusMainNote != nil {
				m.cfg.FocusMainNote(strings.TrimSpace(noteID))
			}
		},
		CloseWindow: func() {
			m.CloseFile(canonPath)
		},
		ForceCloseWindow: func() {
			m.ForceCloseFile(canonPath)
		},
		RegisterCloseGuard: func(fn func() bool) {
			m.mu.Lock()
			if !entry.cleanedUp {
				entry.closeGuardFn = fn
			}
			m.mu.Unlock()
		},
		RegisterCloseCleanup: func(fn func()) {
			m.mu.Lock()
			if !entry.cleanedUp {
				entry.cleanupFn = fn
			}
			m.mu.Unlock()
		},
		RegisterFocusHook: func(fn func()) {
			m.mu.Lock()
			if !entry.cleanedUp {
				entry.focusFn = fn
			}
			m.mu.Unlock()
		},
		Invalidate: func() {
			m.mu.Lock()
			w := entry.win
			m.mu.Unlock()
			if w == nil || w.IsDestroyed() {
				return
			}
			if !entry.visible.Load() {
				entry.staleWhileHidden.Store(true)
				return
			}
			w.Invalidate()
		},
		RenderHTMLBlock: func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool {
			m.mu.Lock()
			hp := entry.htmlPool
			m.mu.Unlock()
			if hp == nil {
				return false
			}
			return hp.RenderBlock(c, slotKey, rawHTML, width, dark)
		},
	}
}

func (m *ExternalMDWindowManager) readAppearance() ExternalMDAppearance {
	if m.cfg.ReadAppearance == nil {
		return mergeExternalMDThemeState(ExternalMDAppearance{})
	}
	return mergeExternalMDThemeState(m.cfg.ReadAppearance())
}

func (m *ExternalMDWindowManager) nextAvailableSlotLocked() int {
	used := make(map[int]bool, len(m.windows))
	for _, entry := range m.windows {
		used[entry.slot] = true
	}
	for slot := 0; ; slot++ {
		if !used[slot] {
			return slot
		}
	}
}

// IsOpen reports whether rawPath currently has an active open standalone window.
func (m *ExternalMDWindowManager) IsOpen(rawPath string) bool {
	canon := CanonicalExternalMDPath(rawPath)
	if canon == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.windows[canon]
	if !ok {
		return false
	}
	return entry.win == nil || !entry.win.IsDestroyed()
}

// Count returns the number of currently open standalone external Markdown windows.
func (m *ExternalMDWindowManager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.windows)
}

// OpenPaths returns a sorted snapshot of canonical paths currently open in standalone windows.
func (m *ExternalMDWindowManager) OpenPaths() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.windows))
	for p := range m.windows {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// CloseFile requests closing the standalone Markdown window for rawPath through its close guard.
func (m *ExternalMDWindowManager) CloseFile(rawPath string) {
	canon := CanonicalExternalMDPath(rawPath)
	if canon == "" {
		return
	}
	m.mu.Lock()
	entry, ok := m.windows[canon]
	if !ok {
		m.mu.Unlock()
		return
	}
	w := entry.win
	m.mu.Unlock()

	if w != nil && !w.IsDestroyed() {
		w.Close()
		return
	}
	m.handleEntryClosed(entry)
}

// ForceCloseFile bypasses any registered unsaved-changes close guard and closes the standalone
// Markdown window for rawPath immediately.
func (m *ExternalMDWindowManager) ForceCloseFile(rawPath string) {
	canon := CanonicalExternalMDPath(rawPath)
	if canon == "" {
		return
	}
	m.mu.Lock()
	entry, ok := m.windows[canon]
	if !ok {
		m.mu.Unlock()
		return
	}
	entry.forceClosing = true
	w := entry.win
	m.mu.Unlock()

	if w != nil && !w.IsDestroyed() {
		w.Close()
		return
	}
	m.handleEntryClosed(entry)
}

// AllowQuit checks every open standalone Markdown window's close guard before an app-level quit.
// If any window blocks close due to unsaved edits, AllowQuit brings that window to the foreground
// so its in-window Save / Discard / Cancel prompt is visible and returns false to cancel the quit.
func (m *ExternalMDWindowManager) AllowQuit() bool {
	m.mu.Lock()
	if m.shutdown {
		m.mu.Unlock()
		return true
	}
	entries := make([]*externalMDWindowEntry, 0, len(m.windows))
	for _, entry := range m.windows {
		entries = append(entries, entry)
	}
	m.mu.Unlock()

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].slot < entries[j].slot
	})

	for _, entry := range entries {
		m.mu.Lock()
		guard := entry.closeGuardFn
		w := entry.win
		skip := entry.forceClosing || entry.cleanedUp
		m.mu.Unlock()
		if skip || guard == nil || w == nil || w.IsDestroyed() {
			continue
		}
		if !guard() {
			entry.visible.Store(true)
			entry.staleWhileHidden.Store(false)
			w.Show()
			w.Focus()
			w.Invalidate()
			return false
		}
	}
	return true
}

// Shutdown releases subscriptions, invokes session cleanups, and closes all open standalone
// Markdown windows cleanly during application exit.
func (m *ExternalMDWindowManager) Shutdown() {
	m.mu.Lock()
	if m.shutdown {
		m.mu.Unlock()
		return
	}
	m.shutdown = true
	m.pending = nil
	clear(m.pendingSeen)
	entries := make([]*externalMDWindowEntry, 0, len(m.windows))
	for _, entry := range m.windows {
		entries = append(entries, entry)
	}
	clear(m.windows)
	m.mu.Unlock()

	for _, entry := range entries {
		m.cleanupEntry(entry)
		m.mu.Lock()
		w := entry.win
		m.mu.Unlock()
		if w != nil && !w.IsDestroyed() {
			w.Close()
		}
	}
}

func (m *ExternalMDWindowManager) destroyEntryLiveHTML(entry *externalMDWindowEntry) {
	if entry == nil {
		return
	}
	m.mu.Lock()
	hp := entry.htmlPool
	m.mu.Unlock()
	if hp != nil {
		hp.DestroyAllLive()
	}
}

func (m *ExternalMDWindowManager) cleanupEntry(entry *externalMDWindowEntry) {
	if entry == nil {
		return
	}
	m.mu.Lock()
	if entry.cleanedUp {
		m.mu.Unlock()
		return
	}
	entry.cleanedUp = true
	entry.visible.Store(false)
	entry.closeGuardFn = nil
	entry.focusFn = nil
	unsub := entry.unsubInv
	entry.unsubInv = nil
	unsubVis := entry.unsubVis
	entry.unsubVis = nil
	unsubFocus := entry.unsubFocus
	entry.unsubFocus = nil
	cleanup := entry.cleanupFn
	entry.cleanupFn = nil
	hp := entry.htmlPool
	entry.htmlPool = nil
	m.mu.Unlock()

	if hp != nil {
		hp.Close()
	}
	if unsubFocus != nil {
		unsubFocus()
	}
	if unsubVis != nil {
		unsubVis()
	}
	if unsub != nil {
		unsub()
	}
	if cleanup != nil {
		cleanup()
	}
}

func (m *ExternalMDWindowManager) handleEntryClosed(entry *externalMDWindowEntry) {
	if entry == nil {
		return
	}
	m.mu.Lock()
	removed := false
	if cur, ok := m.windows[entry.canonPath]; ok && cur == entry {
		delete(m.windows, entry.canonPath)
		removed = true
	}
	m.mu.Unlock()

	m.cleanupEntry(entry)

	if removed && m.cfg.OnWindowClosed != nil {
		m.cfg.OnWindowClosed(entry.displayPath)
	}
}
