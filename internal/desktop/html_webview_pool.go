package desktop

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const (
	// DefaultMaxLiveHTMLWebViews bounds simultaneous native OS WebViews per window
	// so long documents with many HTML blocks never spawn unbounded browser processes.
	DefaultMaxLiveHTMLWebViews = 4
	// DefaultMaxCachedHTMLSnapshots caps decoded Retina bitmap snapshots retained in memory.
	DefaultMaxCachedHTMLSnapshots = 24
	// DefaultMaxCachedHTMLSnapshotBytes caps total decoded RGBA pixel bytes retained across
	// cached Retina bitmap snapshots (128 MiB).
	DefaultMaxCachedHTMLSnapshotBytes int64 = 128 << 20
	// DefaultMaxCachedHTMLHashes caps per-slotKey SHA-256 cache entries retained in memory
	// so unchanged overflow HTML blocks incur zero allocation and zero hashing per frame.
	DefaultMaxCachedHTMLHashes = 256
	// DefaultMaxCachedHTMLHashBytes caps total rawHTML bytes retained across per-slotKey
	// SHA-256 hash cache entries (16 MiB).
	DefaultMaxCachedHTMLHashBytes int64 = 16 << 20
	// maxSingleCachedHTMLHashBytes skips caching oversized single rawHTML payloads (> 2 MiB)
	// so one huge inline HTML block never pins excess RAM or thrashes hashCache.
	maxSingleCachedHTMLHashBytes int64 = 2 << 20
	// DefaultHTMLIdleReclaimDelay waits briefly after leaving HTML-bearing notes before
	// destroying idle WebViews so rapid note switching doesn't thrash while returning RAM to 0.
	DefaultHTMLIdleReclaimDelay = 3 * time.Second

	htmlMinHeightDIP = 24
	htmlMaxHeightDIP = 2400

	htmlHeightTitlePrefix = "__mote_h:"
)

// HTMLBlockCSP locks rendered HTML blocks into a zero-exfiltration sandbox:
// inline CSS/JS/SVG/Canvas, read-only local vault blobs (mote-asset://<sha256>),
// and read-only HTTPS static assets (e.g. CDN charting libs) work seamlessly while
// fetch/XHR/WebSocket/iframes/forms and local 127.0.0.1 probes are blocked.
const HTMLBlockCSP = "default-src 'none'; " +
	"script-src 'unsafe-inline' 'unsafe-eval' https: data: blob:; " +
	"style-src 'unsafe-inline' https: data:; " +
	"img-src mote-asset: https: data: blob:; " +
	"font-src https: data:; " +
	"media-src mote-asset: https: data: blob:; " +
	"worker-src blob:; " +
	"connect-src 'none'; " +
	"frame-src 'none'; " +
	"object-src 'none'; " +
	"base-uri 'none'; " +
	"form-action 'none';"

const htmlBlockPreloadJS = `(function(){
  if (window.__moteHTMLInit) return;
  window.__moteHTMLInit = true;
  var lastReported = -1;
  var rafId = 0;

  function measureHeight() {
    var root = document.getElementById('__mote_root') || document.body;
    if (!root) return 0;
    var rectH = root.getBoundingClientRect ? root.getBoundingClientRect().height : 0;
    var scrollH = root.scrollHeight || 0;
    var h = Math.ceil(Math.max(rectH, scrollH));
    return h > 0 ? h : 0;
  }

  function reportHeight() {
    rafId = 0;
    var h = measureHeight();
    if (h <= 0) return;
    if (lastReported > 0 && Math.abs(h - lastReported) < 1) return;
    lastReported = h;
    var gen = (typeof window.__moteGen === 'number') ? window.__moteGen : 0;
    document.title = '__mote_h:' + gen + ':' + h;
  }

  function scheduleReport() {
    if (rafId) return;
    rafId = requestAnimationFrame(reportHeight);
  }

  window.__moteUpdateTheme = function(cssText, isDark) {
    var el = document.getElementById('__mote_theme');
    if (el) el.textContent = cssText;
    if (document.documentElement) {
      document.documentElement.dataset.theme = isDark ? 'dark' : 'light';
    }
    scheduleReport();
  };

  function bindObservers() {
    var root = document.getElementById('__mote_root') || document.body;
    if (root && typeof ResizeObserver !== 'undefined') {
      try {
        var ro = new ResizeObserver(scheduleReport);
        ro.observe(root);
      } catch (_) {}
    }
    scheduleReport();
    setTimeout(reportHeight, 60);
    setTimeout(reportHeight, 250);
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', bindObservers, { once: true });
  } else {
    bindObservers();
  }
  window.addEventListener('load', scheduleReport);
})();`

// HTMLThemeTokens carries Mote's resolved palette and typography into rendered HTML blocks.
type HTMLThemeTokens struct {
	Dark     bool
	Bg       string
	Fg       string
	Muted    string
	Card     string
	Border   string
	Accent   string
	Link     string
	FontSans string
	FontMono string
}

// CurrentHTMLThemeTokens computes theme-matched CSS tokens from Mote's active design palette.
func CurrentHTMLThemeTokens(dark bool) HTMLThemeTokens {
	var tok HTMLThemeTokens
	tok.Dark = dark
	theme.WithDark(dark, func() {
		tok.Bg = colorToCSSHex(design.ColorSurfaceCanvas())
		tok.Fg = colorToCSSHex(design.ColorForeground())
		tok.Muted = colorToCSSHex(design.ColorMutedForeground())
		tok.Card = colorToCSSHex(design.ColorCard())
		tok.Border = colorToCSSHex(design.ColorBorder())
		tok.Accent = colorToCSSHex(design.ColorBrandAccent())
		tok.Link = colorToCSSHex(theme.Link())
		tok.FontSans = `-apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", system-ui, sans-serif`
		tok.FontMono = `"SF Mono", ui-monospace, Menlo, Monaco, Consolas, monospace`
	})
	return tok
}

func colorToCSSHex(col ui.Color) string {
	if col.A == 255 {
		return fmt.Sprintf("#%02x%02x%02x", col.R, col.G, col.B)
	}
	return fmt.Sprintf("rgba(%d, %d, %d, %.3f)", col.R, col.G, col.B, float64(col.A)/255.0)
}

// BuildHTMLThemeCSS generates the injected `:root` CSS variables and calm base reset.
func BuildHTMLThemeCSS(t HTMLThemeTokens) string {
	scheme := "light"
	if t.Dark {
		scheme = "dark"
	}
	if t.Fg == "" {
		defaults := CurrentHTMLThemeTokens(t.Dark)
		t.Fg = defaults.Fg
		if t.Muted == "" {
			t.Muted = defaults.Muted
		}
		if t.Card == "" {
			t.Card = defaults.Card
		}
		if t.Border == "" {
			t.Border = defaults.Border
		}
		if t.Accent == "" {
			t.Accent = defaults.Accent
		}
		if t.Bg == "" {
			t.Bg = defaults.Bg
		}
		if t.Link == "" {
			t.Link = defaults.Link
		}
	}
	if t.Link == "" {
		theme.WithDark(t.Dark, func() {
			t.Link = colorToCSSHex(theme.Link())
		})
	}
	if t.Link == "" {
		t.Link = t.Accent
	}
	if t.FontSans == "" {
		t.FontSans = `-apple-system, BlinkMacSystemFont, "SF Pro Text", system-ui, sans-serif`
	}
	if t.FontMono == "" {
		t.FontMono = `"SF Mono", ui-monospace, Menlo, monospace`
	}
	return fmt.Sprintf(`:root {
  color-scheme: %s;
  --mote-bg: %s;
  --mote-fg: %s;
  --mote-muted: %s;
  --mote-card: %s;
  --mote-border: %s;
  --mote-accent: %s;
  --mote-link: %s;
  --mote-font-sans: %s;
  --mote-font-mono: %s;
}
html, body {
  margin: 0;
  padding: 0;
  background: transparent;
  color: var(--mote-fg);
  font-family: var(--mote-font-sans);
  font-size: 14.5px;
  line-height: 1.6;
  overflow-x: auto;
  overflow-y: hidden;
  -webkit-font-smoothing: antialiased;
}
a { color: var(--mote-link, var(--mote-accent)); }
*, *::before, *::after { box-sizing: border-box; }
#__mote_root { display: flow-root; width: 100%%; }`,
		scheme, t.Bg, t.Fg, t.Muted, t.Card, t.Border, t.Accent, t.Link, t.FontSans, t.FontMono)
}

var (
	htmlHeadOpenRe  = regexp.MustCompile(`(?is)<head\b[^>]*>`)
	htmlBodyOpenRe  = regexp.MustCompile(`(?is)<body\b[^>]*>`)
	htmlBodyCloseRe = regexp.MustCompile(`(?is)</body\s*>`)
	htmlTagOpenRe   = regexp.MustCompile(`(?is)<html\b[^>]*>`)
)

// BuildSandboxedHTMLDocument wraps rawHTML (fragment or full document) with Mote's strict CSP,
// theme CSS variables, generation tag, and `#__mote_root` height-measuring container.
func BuildSandboxedHTMLDocument(rawHTML string, gen uint64, tokens HTMLThemeTokens) string {
	themeCSS := BuildHTMLThemeCSS(tokens)
	headInject := fmt.Sprintf(
		`<meta charset="utf-8">`+
			`<meta name="viewport" content="width=device-width,initial-scale=1">`+
			`<meta http-equiv="Content-Security-Policy" content="%s">`+
			`<style id="__mote_theme">%s</style>`+
			`<script>window.__moteGen=%d;</script>`,
		HTMLBlockCSP, themeCSS, gen,
	)
	themeAttr := "light"
	if tokens.Dark {
		themeAttr = "dark"
	}

	trimmed := strings.TrimSpace(rawHTML)
	lower := strings.ToLower(trimmed)
	isFullDoc := strings.Contains(lower, "<html") || strings.Contains(lower, "<!doctype") || strings.Contains(lower, "<body")
	if !isFullDoc {
		return fmt.Sprintf(
			`<!DOCTYPE html><html data-theme="%s"><head>%s</head><body><div id="__mote_root">%s</div></body></html>`,
			themeAttr, headInject, rawHTML,
		)
	}

	doc := rawHTML
	if loc := htmlHeadOpenRe.FindStringIndex(doc); loc != nil {
		doc = doc[:loc[1]] + headInject + doc[loc[1]:]
	} else if loc := htmlTagOpenRe.FindStringIndex(doc); loc != nil {
		doc = doc[:loc[1]] + "<head>" + headInject + "</head>" + doc[loc[1]:]
	} else {
		doc = "<!DOCTYPE html><html data-theme=\"" + themeAttr + "\"><head>" + headInject + "</head>" + doc + "</html>"
	}

	if openLoc := htmlBodyOpenRe.FindStringIndex(doc); openLoc != nil {
		if closeLoc := htmlBodyCloseRe.FindStringIndex(doc[openLoc[1]:]); closeLoc != nil {
			absClose := openLoc[1] + closeLoc[0]
			doc = doc[:openLoc[1]] + `<div id="__mote_root">` + doc[openLoc[1]:absClose] + `</div>` + doc[absClose:]
		} else {
			doc = doc[:openLoc[1]] + `<div id="__mote_root">` + doc[openLoc[1]:] + `</div>`
		}
	}
	return doc
}

// ParseHeightTitle parses a height notification title of the form "__mote_h:<gen>:<px>".
func ParseHeightTitle(title string) (gen uint64, height float32, ok bool) {
	if !strings.HasPrefix(title, htmlHeightTitlePrefix) {
		return 0, 0, false
	}
	rest := title[len(htmlHeightTitlePrefix):]
	parts := strings.SplitN(rest, ":", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	g, err1 := strconv.ParseUint(parts[0], 10, 64)
	h, err2 := strconv.ParseFloat(parts[1], 64)
	if err1 != nil || err2 != nil || math.IsNaN(h) || math.IsInf(h, 0) || h <= 0 {
		return 0, 0, false
	}
	if h < htmlMinHeightDIP {
		h = htmlMinHeightDIP
	}
	if h > htmlMaxHeightDIP {
		h = htmlMaxHeightDIP
	}
	return g, float32(math.Ceil(h)), true
}

// IsSafeExternalURL reports whether raw is an external http(s) URL safe to open in the OS browser.
func IsSafeExternalURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "https" || scheme == "http") && u.Host != ""
}

// HTMLPoolConfig tunes per-window HTMLBlockPool limits and idle reclaim timing.
type HTMLPoolConfig struct {
	MaxLiveWebViews        int
	MaxCachedSnapshots     int
	MaxCachedSnapshotBytes int64
	MaxCachedHashes        int
	MaxCachedHashBytes     int64
	IdleReclaimDelay       time.Duration
}

// HTMLPoolStats reports live performance and memory telemetry for a window's HTMLBlockPool.
type HTMLPoolStats struct {
	LiveWebViews       int   `json:"live_webviews"`
	MaxLiveWebViews    int   `json:"max_live_webviews"`
	TotalCreated       int64 `json:"total_created"`
	TotalDestroyed     int64 `json:"total_destroyed"`
	TotalEvictions     int64 `json:"total_evictions"`
	CachedSnapshots    int   `json:"cached_snapshots"`
	SnapshotBytes      int64 `json:"snapshot_bytes"`
	CachedHeights      int   `json:"cached_heights"`
	WebContentPIDs     []int `json:"web_content_pids,omitempty"`
	GPUPIDs            []int `json:"gpu_pids,omitempty"`
}

type htmlHeightKey struct {
	htmlHash    [32]byte
	widthBucket int
}

type htmlSnapshotKey struct {
	htmlHash    [32]byte
	widthBucket int
	dark        bool
}

type htmlSnapshotEntry struct {
	bitmap    *ui.Bitmap
	byteSize  int64
	lastUsed  uint64
	heightDIP float32
}

type htmlHashCacheEntry struct {
	lastRawHTML string
	hash        [32]byte
	lastUsed    uint64
}

type htmlLiveSlot struct {
	slotKey        string
	wv             *mygo.WebView
	lastRawHTML    string
	htmlHash       [32]byte
	widthBucket    int
	dark           bool
	surface        theme.SurfacePreset
	gen            uint64
	lastFrame      uint64
	lastUsedAt     time.Time
	captureTimer   *time.Timer
	capturePending bool
	ready          bool
	pendingLoads   int
}

// HTMLBlockPool manages on-demand, sandboxed, LRU-bounded mygo.WebView instances for a single window.
// When viewing plain Markdown notes with 0 htmlBlocks, it allocates zero WebViews and zero Sessions.
type HTMLBlockPool struct {
	win        *mygo.Window
	invalidate func()
	cfg        HTMLPoolConfig

	mu             sync.Mutex
	closed         bool
	session        *mygo.Session
	frameGen       uint64
	frameRendered  int
	nextDocGen     uint64
	hashSeq        uint64
	hashCacheBytes int64
	snapSeq        uint64
	snapshotBytes  int64
	promotedSlot   string
	slots          map[string]*htmlLiveSlot
	hashCache      map[string]htmlHashCacheEntry
	heights        map[htmlHeightKey]float32
	snapshots      map[htmlSnapshotKey]*htmlSnapshotEntry
	idleTimer      *time.Timer
	totalCreated   int64
	totalDestroyed int64
	totalEvictions int64
}

// NewHTMLBlockPool constructs a lazy, zero-overhead HTMLBlockPool bound to win.
func NewHTMLBlockPool(win *mygo.Window, invalidate func(), cfgs ...HTMLPoolConfig) *HTMLBlockPool {
	cfg := HTMLPoolConfig{
		MaxLiveWebViews:        DefaultMaxLiveHTMLWebViews,
		MaxCachedSnapshots:     DefaultMaxCachedHTMLSnapshots,
		MaxCachedSnapshotBytes: DefaultMaxCachedHTMLSnapshotBytes,
		MaxCachedHashes:        DefaultMaxCachedHTMLHashes,
		MaxCachedHashBytes:     DefaultMaxCachedHTMLHashBytes,
		IdleReclaimDelay:       DefaultHTMLIdleReclaimDelay,
	}
	if len(cfgs) > 0 {
		c := cfgs[0]
		if c.MaxLiveWebViews > 0 {
			cfg.MaxLiveWebViews = c.MaxLiveWebViews
		}
		if c.MaxCachedSnapshots > 0 {
			cfg.MaxCachedSnapshots = c.MaxCachedSnapshots
		}
		if c.MaxCachedSnapshotBytes > 0 {
			cfg.MaxCachedSnapshotBytes = c.MaxCachedSnapshotBytes
		}
		if c.MaxCachedHashes > 0 {
			cfg.MaxCachedHashes = c.MaxCachedHashes
		}
		if c.MaxCachedHashBytes > 0 {
			cfg.MaxCachedHashBytes = c.MaxCachedHashBytes
		}
		if c.IdleReclaimDelay > 0 {
			cfg.IdleReclaimDelay = c.IdleReclaimDelay
		}
	}
	return &HTMLBlockPool{
		win:        win,
		invalidate: invalidate,
		cfg:        cfg,
		slots:      make(map[string]*htmlLiveSlot),
		hashCache:  make(map[string]htmlHashCacheEntry),
		heights:    make(map[htmlHeightKey]float32),
		snapshots:  make(map[htmlSnapshotKey]*htmlSnapshotEntry),
	}
}

// BeginFrame resets per-frame usage tracking before the window's ui.View builds its tree.
func (p *HTMLBlockPool) BeginFrame() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.frameGen++
	p.frameRendered = 0
	p.mu.Unlock()
}

// EndFrame runs right after the window's ui.View completes a frame.
// If 0 htmlBlocks were rendered while live WebViews exist, arms the idle reclaim timer.
func (p *HTMLBlockPool) EndFrame() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	if p.frameRendered > 0 {
		if p.idleTimer != nil {
			p.idleTimer.Stop()
			p.idleTimer = nil
		}
		return
	}
	if len(p.slots) == 0 {
		return
	}
	if p.idleTimer == nil {
		delay := p.cfg.IdleReclaimDelay
		p.idleTimer = time.AfterFunc(delay, func() {
			p.reclaimIfIdle()
		})
	}
}

func (p *HTMLBlockPool) reclaimIfIdle() {
	p.mu.Lock()
	if p.closed || p.frameRendered > 0 || len(p.slots) == 0 {
		p.idleTimer = nil
		p.mu.Unlock()
		return
	}
	p.idleTimer = nil
	p.mu.Unlock()
	// Reclaim live WebViews while keeping bounded snapshot/height/hash caches intact
	// so navigating back shows cached visuals immediately (snapshots are cleared on Close).
	p.DestroyAllLive()
}

// CaptureSlotPNG captures a live PNG screenshot directly from the pooled WebView at slotKey.
// Must not be called synchronously inside a ui.View render pass.
func (p *HTMLBlockPool) CaptureSlotPNG(slotKey string) ([]byte, error) {
	if p == nil {
		return nil, fmt.Errorf("nil pool")
	}
	p.mu.Lock()
	sl := p.slots[slotKey]
	var wv *mygo.WebView
	if sl != nil {
		wv = sl.wv
	}
	p.mu.Unlock()
	if wv == nil || wv.IsDestroyed() {
		return nil, fmt.Errorf("slot %q has no live webview", slotKey)
	}
	return wv.CapturePage()
}

// DestroyAllLive immediately destroys all live WebViews (e.g. on idle timeout or window hide),
// returning WebKit helper process memory to zero while preserving lightweight height/snapshot caches.
func (p *HTMLBlockPool) DestroyAllLive() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.idleTimer != nil {
		p.idleTimer.Stop()
		p.idleTimer = nil
	}
	toDestroy := make([]*htmlLiveSlot, 0, len(p.slots))
	for k, sl := range p.slots {
		if sl.captureTimer != nil {
			sl.captureTimer.Stop()
			sl.captureTimer = nil
		}
		if !p.closed && sl.lastRawHTML != "" {
			p.putHashCacheLocked(sl.slotKey, sl.lastRawHTML, sl.htmlHash)
		}
		toDestroy = append(toDestroy, sl)
		delete(p.slots, k)
	}
	p.totalDestroyed += int64(len(toDestroy))
	p.mu.Unlock()

	for _, sl := range toDestroy {
		if sl.wv != nil && !sl.wv.IsDestroyed() {
			sl.wv.Destroy()
		}
	}
}

// Close permanently shuts down the pool and destroys all live WebViews and cached bitmaps.
func (p *HTMLBlockPool) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.closed = true
	clear(p.snapshots)
	p.snapshotBytes = 0
	clear(p.heights)
	clear(p.hashCache)
	p.hashCacheBytes = 0
	p.mu.Unlock()
	p.DestroyAllLive()
}

// Stats returns a point-in-time telemetry snapshot of WebView count, evictions, snapshot cache, and PIDs.
func (p *HTMLBlockPool) Stats() HTMLPoolStats {
	if p == nil {
		return HTMLPoolStats{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	st := HTMLPoolStats{
		LiveWebViews:    len(p.slots),
		MaxLiveWebViews: p.cfg.MaxLiveWebViews,
		TotalCreated:    p.totalCreated,
		TotalDestroyed:  p.totalDestroyed,
		TotalEvictions:  p.totalEvictions,
		CachedSnapshots: len(p.snapshots),
		SnapshotBytes:   p.snapshotBytes,
		CachedHeights:   len(p.heights),
	}
	webPIDSet := make(map[int]struct{})
	gpuPIDSet := make(map[int]struct{})
	for _, sl := range p.slots {
		if sl.wv == nil || sl.wv.IsDestroyed() {
			continue
		}
		if pid := sl.wv.Page().ProcessID(); pid > 0 {
			webPIDSet[pid] = struct{}{}
		}
		if gpid := sl.wv.Page().GPUProcessID(); gpid > 0 {
			gpuPIDSet[gpid] = struct{}{}
		}
	}
	for pid := range webPIDSet {
		st.WebContentPIDs = append(st.WebContentPIDs, pid)
	}
	for pid := range gpuPIDSet {
		st.GPUPIDs = append(st.GPUPIDs, pid)
	}
	sort.Ints(st.WebContentPIDs)
	sort.Ints(st.GPUPIDs)
	return st
}

func widthToBucket(w float32) int {
	if w <= 0 {
		return 740
	}
	// Quantize width into 32pt buckets so tiny resize jitters don't bust caches.
	b := int(math.Round(float64(w)/32.0)) * 32
	if b < 160 {
		b = 160
	}
	return b
}

// RenderBlock renders an htmlBlock at the current ui.Context slot using a live sandboxed
// mygo.WebView (up to MaxLiveWebViews per window) or a cached Retina snapshot bitmap for
// overflow blocks. Returns false if no live window is attached or an overflow block has no snapshot yet.
func (p *HTMLBlockPool) RenderBlock(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool {
	if p == nil || c == nil || p.win == nil || p.win.IsDestroyed() {
		return false
	}

	wBucket := widthToBucket(width)
	curSurface := theme.Surface()

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return false
	}
	p.frameRendered++
	curFrame := p.frameGen
	if p.idleTimer != nil {
		p.idleTimer.Stop()
		p.idleTimer = nil
	}

	// Fast-path content hash reuse: avoid copying and SHA-256 hashing unchanged rawHTML every frame,
	// including overflow blocks that exceed MaxLiveWebViews.
	hash, ok := p.contentHashLocked(slotKey, rawHTML)
	if !ok {
		p.mu.Unlock()
		return false
	}
	hKey := htmlHeightKey{htmlHash: hash, widthBucket: wBucket}
	sKey := htmlSnapshotKey{htmlHash: hash, widthBucket: wBucket, dark: dark}

	// Determine layout height (cached ResizeObserver measurement or pure-Go initial estimate).
	h, hasH := p.heights[hKey]
	if !hasH || h < htmlMinHeightDIP {
		p.mu.Unlock()
		est := float32(tiptap.SummarizeHTMLBlock(rawHTML).EstimatedHeight)
		if est < htmlMinHeightDIP {
			est = 80
		}
		h = est
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return false
		}
		if len(p.heights) > 256 {
			clear(p.heights)
		}
		if existing, ok := p.heights[hKey]; !ok || existing < htmlMinHeightDIP {
			p.heights[hKey] = h
		} else {
			h = existing
		}
	}

	// 1. Existing live slot hit.
	if sl, ok := p.slots[slotKey]; ok && sl.wv != nil && !sl.wv.IsDestroyed() {
		sl.lastFrame = curFrame
		sl.lastUsedAt = time.Now()
		sl.lastRawHTML = rawHTML
		needReload := sl.htmlHash != hash
		needTheme := !needReload && (sl.dark != dark || sl.surface != curSurface)
		sl.widthBucket = wBucket
		var nextGen uint64
		if needReload {
			p.nextDocGen++
			nextGen = p.nextDocGen
			sl.gen = nextGen
			sl.htmlHash = hash
			sl.dark = dark
			sl.surface = curSurface
			sl.ready = false
			sl.pendingLoads++
		} else if needTheme {
			sl.dark = dark
			sl.surface = curSurface
		}
		wv := sl.wv
		ready := sl.ready
		var fallbackBmp *ui.Bitmap
		if !ready {
			if snap, hasSnap := p.snapshots[sKey]; hasSnap && snap != nil && snap.bitmap != nil {
				p.snapSeq++
				snap.lastUsed = p.snapSeq
				fallbackBmp = snap.bitmap
			}
		}
		p.mu.Unlock()

		if needReload {
			doc := BuildSandboxedHTMLDocument(rawHTML, nextGen, CurrentHTMLThemeTokens(dark))
			wv.Page().LoadHTML(doc, "")
		} else if needTheme {
			p.applyThemeAsync(sl, wv, dark)
		}
		renderLiveHTMLSlot(c, slotKey, wv, h, ready, fallbackBmp)
		return true
	}

	// 2. Pool capacity check: can we allocate or evict a stale slot?
	isPromoted := p.promotedSlot == slotKey
	var evictSlot *htmlLiveSlot
	if len(p.slots) >= p.cfg.MaxLiveWebViews {
		// Prefer evicting a slot not rendered in the current frame; if user explicitly clicked
		// to promote this block, evict the oldest non-promoted live slot.
		for _, cand := range p.slots {
			if cand.slotKey == p.promotedSlot {
				continue
			}
			if !isPromoted && cand.lastFrame == curFrame {
				continue
			}
			if evictSlot == nil || cand.lastUsedAt.Before(evictSlot.lastUsedAt) {
				evictSlot = cand
			}
		}
		if evictSlot == nil {
			// All live slots are actively displayed in this same frame: render cached snapshot if available.
			snap, hasSnap := p.snapshots[sKey]
			if hasSnap && snap != nil && snap.bitmap != nil {
				p.snapSeq++
				snap.lastUsed = p.snapSeq
				bmp := snap.bitmap
				snapH := h
				if snap.heightDIP >= htmlMinHeightDIP {
					snapH = snap.heightDIP
				}
				p.mu.Unlock()
				ui.Box(c).Key("html-snap-" + slotKey).
					FillWidth().
					Height(snapH).
					OnClick(func() {
						p.PromoteSlot(slotKey)
					}).
					Children(func() {
						ui.Image(c, bmp).FillWidth().Height(snapH)
					})
				return true
			}
			p.mu.Unlock()
			return false
		}
		delete(p.slots, evictSlot.slotKey)
		if evictSlot.lastRawHTML != "" {
			p.putHashCacheLocked(evictSlot.slotKey, evictSlot.lastRawHTML, evictSlot.htmlHash)
		}
		if evictSlot.captureTimer != nil {
			evictSlot.captureTimer.Stop()
			evictSlot.captureTimer = nil
		}
		p.totalEvictions++
		p.totalDestroyed++
	}
	if isPromoted {
		p.promotedSlot = ""
	}
	if p.session == nil {
		p.session = mygo.NewEphemeralSession()
	}
	sess := p.session
	p.nextDocGen++
	gen := p.nextDocGen
	p.mu.Unlock()

	if evictSlot != nil && evictSlot.wv != nil && !evictSlot.wv.IsDestroyed() {
		evictSlot.wv.Destroy()
	}

	// 3. Create new sandboxed WebView on demand.
	wv, err := p.win.NewWebView(mygo.WebViewOptions{
		Transparent:       true,
		ScrollToContainer: true,
		Page: mygo.PageOptions{
			Untrusted:     true,
			Session:       sess,
			PreloadScript: htmlBlockPreloadJS,
		},
	})
	if err != nil || wv == nil {
		return false
	}

	sl := &htmlLiveSlot{
		slotKey:     slotKey,
		wv:          wv,
		lastRawHTML: rawHTML,
		htmlHash:    hash,
		widthBucket:  wBucket,
		dark:         dark,
		surface:      curSurface,
		gen:          gen,
		lastFrame:    curFrame,
		lastUsedAt:   time.Now(),
		pendingLoads: 1,
	}
	p.attachSecurityAndSizingHandlers(sl)

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		wv.Destroy()
		return false
	}
	p.slots[slotKey] = sl
	p.totalCreated++
	var fallbackBmp *ui.Bitmap
	if snap, hasSnap := p.snapshots[sKey]; hasSnap && snap != nil && snap.bitmap != nil {
		p.snapSeq++
		snap.lastUsed = p.snapSeq
		fallbackBmp = snap.bitmap
	}
	p.mu.Unlock()

	doc := BuildSandboxedHTMLDocument(rawHTML, gen, CurrentHTMLThemeTokens(dark))
	wv.Page().LoadHTML(doc, "")
	renderLiveHTMLSlot(c, slotKey, wv, h, false, fallbackBmp)
	return true
}

func renderLiveHTMLSlot(c *ui.Context, slotKey string, wv *mygo.WebView, h float32, ready bool, fallbackBmp *ui.Bitmap) {
	// Keep the outer wrapper mounted permanently so ui.WebView is never reparented when ready flips.
	// Paint the pre-ready loading placeholder on an absolute PassThrough backdrop so removing the
	// 1pt rim when ready flips causes 0pt reflow on the embedded WebView.
	wrap := ui.Box(c).Key("html-wv-wrap-" + slotKey).FillWidth().Height(h)
	wrap.Children(func() {
		if !ready {
			ui.Box(c).
				Absolute().Top(0).Left(0).Right(0).Bottom(0).
				Background(design.ColorSurfaceSubtle()).
				Border(1, design.ColorSurfaceRim()).
				Radius(design.SurfaceRadiusBlock()).
				PassThrough()
			if fallbackBmp != nil {
				ui.Image(c, fallbackBmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).PassThrough()
			}
		}
		ui.WebView(c, wv).Key("html-wv-" + slotKey).FillWidth().Height(h)
	})
}

// PromoteSlot marks slotKey to receive a live WebView on the next frame (used when clicking a snapshot).
func (p *HTMLBlockPool) PromoteSlot(slotKey string) {
	if p == nil || slotKey == "" {
		return
	}
	p.mu.Lock()
	p.promotedSlot = slotKey
	inv := p.invalidate
	p.mu.Unlock()
	if inv != nil {
		inv()
	}
}

func (p *HTMLBlockPool) attachSecurityAndSizingHandlers(sl *htmlLiveSlot) {
	pg := sl.wv.Page()
	pg.SetPermissionHandler(func(mygo.PermissionRequest) bool { return false })
	pg.OnWillDownload(func(e *mygo.DownloadEvent) { e.PreventDefault() })
	pg.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		if IsSafeExternalURL(req.URL) {
			u := req.URL
			go func() { _ = mygo.Shell.OpenExternal(u) }()
		}
		return nil
	})
	pg.OnWillNavigate(func(e *mygo.NavigateEvent) {
		raw := strings.TrimSpace(e.URL)
		if raw == "" || raw == "about:blank" || strings.HasPrefix(strings.ToLower(raw), "data:") {
			return
		}
		e.PreventDefault()
		if e.UserInitiated && IsSafeExternalURL(raw) {
			go func() { _ = mygo.Shell.OpenExternal(raw) }()
		}
	})
	pg.OnPageTitleUpdated(func(e *mygo.TitleEvent) {
		e.PreventDefault()
		gen, newH, ok := ParseHeightTitle(e.Title)
		if !ok {
			return
		}
		p.mu.Lock()
		if p.closed || sl.gen != gen {
			p.mu.Unlock()
			return
		}
		hKey := htmlHeightKey{htmlHash: sl.htmlHash, widthBucket: sl.widthBucket}
		oldH := p.heights[hKey]
		changed := math.Abs(float64(newH-oldH)) >= 1.0
		if changed {
			p.heights[hKey] = newH
		}
		becameReady := !sl.ready
		sl.ready = true
		sl.pendingLoads = 0
		p.scheduleSnapshotLocked(sl)
		inv := p.invalidate
		p.mu.Unlock()
		if (changed || becameReady) && inv != nil {
			inv()
		}
	})
	pg.OnDidFinishLoad(func() {
		p.mu.Lock()
		becameReady := false
		if !p.closed && sl.wv != nil && !sl.wv.IsDestroyed() {
			if sl.pendingLoads > 0 {
				sl.pendingLoads--
			}
			if sl.pendingLoads <= 0 {
				if !sl.ready {
					sl.ready = true
					becameReady = true
				}
				p.scheduleSnapshotLocked(sl)
			}
		}
		inv := p.invalidate
		p.mu.Unlock()
		if becameReady && inv != nil {
			inv()
		}
	})
}

func (p *HTMLBlockPool) applyThemeAsync(sl *htmlLiveSlot, wv *mygo.WebView, dark bool) {
	css := BuildHTMLThemeCSS(CurrentHTMLThemeTokens(dark))
	cssJSON, err := json.Marshal(css)
	if err != nil {
		return
	}
	js := fmt.Sprintf(
		`(function(css, dark){ var el = document.getElementById('__mote_theme'); if (el) el.textContent = css; if (document.documentElement) document.documentElement.dataset.theme = dark ? 'dark' : 'light'; if (window.__moteUpdateTheme) window.__moteUpdateTheme(css, dark); })(%s, %t)`,
		string(cssJSON), dark,
	)
	go func() {
		if wv == nil || wv.IsDestroyed() {
			return
		}
		_, _ = wv.Page().Eval(js)
		p.mu.Lock()
		if !p.closed && sl.wv == wv && !wv.IsDestroyed() {
			p.scheduleSnapshotLocked(sl)
		}
		p.mu.Unlock()
	}()
}

// contentHashLocked returns the SHA-256 digest of rawHTML for slotKey, reusing cached hashes
// from live slots and the bounded overflow hash cache to avoid copying []byte(rawHTML) or
// hashing unchanged content on every frame. Caller must hold p.mu; p.mu is temporarily released
// on a cache miss and returns ok=false if the pool closes during hashing.
func (p *HTMLBlockPool) contentHashLocked(slotKey, rawHTML string) ([32]byte, bool) {
	if sl, exists := p.slots[slotKey]; exists && sl != nil && sl.lastRawHTML == rawHTML {
		return sl.htmlHash, true
	}
	if entry, exists := p.hashCache[slotKey]; exists && entry.lastRawHTML == rawHTML {
		p.hashSeq++
		entry.lastUsed = p.hashSeq
		p.hashCache[slotKey] = entry
		return entry.hash, true
	}
	p.mu.Unlock()
	hash := sha256.Sum256([]byte(rawHTML))
	p.mu.Lock()
	if p.closed {
		return [32]byte{}, false
	}
	p.putHashCacheLocked(slotKey, rawHTML, hash)
	return hash, true
}

func (p *HTMLBlockPool) putHashCacheLocked(slotKey, rawHTML string, hash [32]byte) {
	if p.hashCache == nil {
		p.hashCache = make(map[string]htmlHashCacheEntry)
	}
	if old, exists := p.hashCache[slotKey]; exists {
		p.hashCacheBytes -= int64(len(old.lastRawHTML))
		delete(p.hashCache, slotKey)
		if p.hashCacheBytes < 0 {
			p.hashCacheBytes = 0
		}
	}
	maxCount := p.cfg.MaxCachedHashes
	if maxCount <= 0 {
		maxCount = DefaultMaxCachedHTMLHashes
	}
	maxBytes := p.cfg.MaxCachedHashBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxCachedHTMLHashBytes
	}
	entryBytes := int64(len(rawHTML))
	if entryBytes > maxSingleCachedHTMLHashBytes || entryBytes > maxBytes {
		return
	}
	for len(p.hashCache) >= maxCount || p.hashCacheBytes+entryBytes > maxBytes {
		var oldestKey string
		var oldestSeq uint64 = math.MaxUint64
		found := false
		for k, v := range p.hashCache {
			if !found || v.lastUsed < oldestSeq {
				oldestKey = k
				oldestSeq = v.lastUsed
				found = true
			}
		}
		if !found {
			break
		}
		p.hashCacheBytes -= int64(len(p.hashCache[oldestKey].lastRawHTML))
		delete(p.hashCache, oldestKey)
	}
	if p.hashCacheBytes < 0 {
		p.hashCacheBytes = 0
	}
	p.hashSeq++
	p.hashCache[slotKey] = htmlHashCacheEntry{
		lastRawHTML: rawHTML,
		hash:        hash,
		lastUsed:    p.hashSeq,
	}
	p.hashCacheBytes += entryBytes
}

func bitmapByteSize(bmp *ui.Bitmap) int64 {
	if bmp == nil {
		return 0
	}
	bw, bh := bmp.Size()
	if bw <= 0 || bh <= 0 {
		return 0
	}
	return int64(bw) * int64(bh) * 4
}

func (p *HTMLBlockPool) hasFreshSnapshotLocked(sKey htmlSnapshotKey, hKey htmlHeightKey) bool {
	snap, ok := p.snapshots[sKey]
	if !ok || snap == nil || snap.bitmap == nil {
		return false
	}
	curH := p.heights[hKey]
	if snap.heightDIP < htmlMinHeightDIP || curH < htmlMinHeightDIP {
		return false
	}
	return math.Abs(float64(snap.heightDIP-curH)) < 1.0
}

func (p *HTMLBlockPool) storeSnapshotLocked(sKey htmlSnapshotKey, bmp *ui.Bitmap, byteSize int64, heightDIP float32) bool {
	if bmp == nil {
		return false
	}
	if byteSize < 0 {
		byteSize = 0
	}
	if byteSize == 0 {
		byteSize = bitmapByteSize(bmp)
	}
	if old, exists := p.snapshots[sKey]; exists {
		if old != nil {
			p.snapshotBytes -= old.byteSize
		}
		delete(p.snapshots, sKey)
		if p.snapshotBytes < 0 {
			p.snapshotBytes = 0
		}
	}
	maxCount := p.cfg.MaxCachedSnapshots
	if maxCount <= 0 {
		maxCount = DefaultMaxCachedHTMLSnapshots
	}
	maxBytes := p.cfg.MaxCachedSnapshotBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxCachedHTMLSnapshotBytes
	}
	// Never retain a single decoded snapshot larger than the total byte budget (and avoid
	// evicting smaller useful snapshots when rejecting it).
	if byteSize > maxBytes {
		return false
	}
	p.snapSeq++
	p.snapshots[sKey] = &htmlSnapshotEntry{
		bitmap:    bmp,
		byteSize:  byteSize,
		lastUsed:  p.snapSeq,
		heightDIP: heightDIP,
	}
	p.snapshotBytes += byteSize

	// Enforce bounded snapshot cache count and total decoded RGBA byte budget (LRU eviction).
	for len(p.snapshots) > maxCount || p.snapshotBytes > maxBytes {
		var oldestKey htmlSnapshotKey
		var oldestSeq uint64 = math.MaxUint64
		found := false
		for k, v := range p.snapshots {
			if k == sKey {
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
		if old := p.snapshots[oldestKey]; old != nil {
			p.snapshotBytes -= old.byteSize
		}
		delete(p.snapshots, oldestKey)
	}
	if p.snapshotBytes < 0 {
		p.snapshotBytes = 0
	}
	return true
}

// scheduleSnapshotLocked arms a debounced background CapturePage() snapshot so overflow blocks
// have a crisp 2x Retina bitmap ready if this slot is later evicted. Caller must hold p.mu.
func (p *HTMLBlockPool) scheduleSnapshotLocked(sl *htmlLiveSlot) {
	if sl == nil || sl.wv == nil || p.closed {
		return
	}
	sKey := htmlSnapshotKey{htmlHash: sl.htmlHash, widthBucket: sl.widthBucket, dark: sl.dark}
	hKey := htmlHeightKey{htmlHash: sl.htmlHash, widthBucket: sl.widthBucket}
	if p.hasFreshSnapshotLocked(sKey, hKey) {
		if snap := p.snapshots[sKey]; snap != nil {
			p.snapSeq++
			snap.lastUsed = p.snapSeq
		}
		if sl.captureTimer != nil {
			sl.captureTimer.Stop()
			sl.captureTimer = nil
		}
		return
	}
	if sl.captureTimer != nil {
		sl.captureTimer.Stop()
	}
	gen := sl.gen
	wv := sl.wv
	sl.captureTimer = time.AfterFunc(250*time.Millisecond, func() {
		p.captureSnapshotAsync(sl, wv, gen, sKey, hKey)
	})
}

func (p *HTMLBlockPool) captureSnapshotAsync(sl *htmlLiveSlot, wv *mygo.WebView, gen uint64, sKey htmlSnapshotKey, hKey htmlHeightKey) {
	if wv == nil || wv.IsDestroyed() {
		return
	}
	p.mu.Lock()
	if p.closed || sl.gen != gen || sl.dark != sKey.dark || sl.widthBucket != sKey.widthBucket || sl.capturePending {
		p.mu.Unlock()
		return
	}
	if p.hasFreshSnapshotLocked(sKey, hKey) {
		if snap := p.snapshots[sKey]; snap != nil {
			p.snapSeq++
			snap.lastUsed = p.snapSeq
		}
		p.mu.Unlock()
		return
	}
	capturedH := p.heights[hKey]
	sl.capturePending = true
	p.mu.Unlock()

	defer func() {
		p.mu.Lock()
		sl.capturePending = false
		p.mu.Unlock()
	}()

	pngBytes, err := wv.CapturePage()
	if err != nil || len(pngBytes) == 0 {
		return
	}
	bmp, err := ui.DecodeBitmap(pngBytes)
	if err != nil || bmp == nil {
		return
	}
	byteSize := bitmapByteSize(bmp)

	p.mu.Lock()
	if p.closed || sl.gen != gen || sl.dark != sKey.dark || sl.widthBucket != sKey.widthBucket {
		p.mu.Unlock()
		return
	}
	// Avoid overwriting a newer matching-height snapshot with a stale-height capture.
	if p.hasFreshSnapshotLocked(sKey, hKey) && math.Abs(float64(p.heights[hKey]-capturedH)) >= 1.0 {
		p.mu.Unlock()
		return
	}
	p.storeSnapshotLocked(sKey, bmp, byteSize, capturedH)
	p.mu.Unlock()
}
