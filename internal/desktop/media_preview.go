package desktop

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

const (
	// DefaultAudioIdleReclaimDelay reclaims the hidden inline audio controller WebView
	// after 60s of remaining paused or ended so idle memory returns to zero.
	DefaultAudioIdleReclaimDelay = 60 * time.Second

	audioStateTitlePrefix = "__mote_aud:"

	// AudioControllerCSP locks the hidden `<audio>` controller document into a strict
	// zero-network sandbox that can only stream CAS blobs over `mote-asset:`.
	AudioControllerCSP = "default-src 'none'; script-src 'unsafe-inline'; connect-src 'none'; media-src mote-asset:; img-src 'none'; frame-src 'none'; object-src 'none'; form-action 'none'"
)

var (
	fallbackVaultSessionMu sync.Mutex
	fallbackVaultSession   *mygo.Session
)

// EnsureVaultAssetSession returns the shared ephemeral mygo.Session used by sandboxed
// `mote-asset:` WebViews (sharing `shared`'s ephemeral session when provided, or lazily
// initializing a process-wide ephemeral session with zero disk cookies/cache).
func EnsureVaultAssetSession(shared ...*SharedHTMLPoolResources) *mygo.Session {
	if len(shared) > 0 && shared[0] != nil {
		return shared[0].getOrCreateSession()
	}
	fallbackVaultSessionMu.Lock()
	defer fallbackVaultSessionMu.Unlock()
	if fallbackVaultSession == nil {
		fallbackVaultSession = mygo.NewEphemeralSession()
	}
	return fallbackVaultSession
}

// ParseAudioStateTitle parses a title notification from the hidden inline audio controller
// of the form `__mote_aud:<state>:<cur>:<dur>` where `<state>` is `playing`, `paused`, or `ended`.
func ParseAudioStateTitle(title string) (state string, curSec, durSec float64, ok bool) {
	if !strings.HasPrefix(title, audioStateTitlePrefix) {
		return "", 0, 0, false
	}
	rest := title[len(audioStateTitlePrefix):]
	parts := strings.Split(rest, ":")
	if len(parts) != 3 {
		return "", 0, 0, false
	}
	st := strings.TrimSpace(parts[0])
	switch st {
	case "playing", "paused", "ended":
	default:
		return "", 0, 0, false
	}
	cur, err1 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	dur, err2 := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
	if err1 != nil || err2 != nil || math.IsNaN(cur) || math.IsInf(cur, 0) || math.IsNaN(dur) || math.IsInf(dur, 0) {
		return "", 0, 0, false
	}
	if cur < 0 {
		cur = 0
	}
	if dur < 0 {
		dur = 0
	}
	if dur > 0 && cur > dur {
		cur = dur
	}
	return st, cur, dur, true
}

// BuildAudioControllerHTML builds the minimal zero-network HTML document containing a single
// `<audio id="player" preload="auto">` element controlled from Go and reporting playback
// progress via `document.title` (`__mote_aud:<state>:<cur>:<dur>`).
func BuildAudioControllerHTML() string {
	return `<!DOCTYPE html><html><head><meta charset="utf-8">` +
		`<meta http-equiv="Content-Security-Policy" content="` + AudioControllerCSP + `">` +
		`</head><body><audio id="player" preload="auto"></audio><script>` +
		`(function(){` +
		`var player=document.getElementById('player');` +
		`var titleQueue=[];var drainTimer=0;var lastSent='';` +
		`var activeURL='';var pendingRatio=-1;var switching=false;` +
		`function drainQueue(){` +
		`drainTimer=0;if(!titleQueue.length)return;` +
		`var next=titleQueue.shift();document.title=next;lastSent=next;` +
		`if(titleQueue.length)drainTimer=setTimeout(drainQueue,4);` +
		`}` +
		`function emitTitle(state){` +
		`if(!player||switching)return;` +
		`var cur=(isFinite(player.currentTime)&&player.currentTime>0)?player.currentTime:0;` +
		`var dur=(isFinite(player.duration)&&player.duration>0)?player.duration:0;` +
		`if(state==='ended')cur=0;` +
		`var t='__mote_aud:'+state+':'+cur.toFixed(3)+':'+dur.toFixed(3);` +
		`if(t===lastSent&&titleQueue.length===0)return;` +
		`if(!drainTimer&&titleQueue.length===0){` +
		`document.title=t;lastSent=t;drainTimer=setTimeout(drainQueue,4);return;` +
		`}` +
		`titleQueue.push(t);if(!drainTimer)drainTimer=setTimeout(drainQueue,4);` +
		`}` +
		`function applyPendingRatio(){` +
		`if(pendingRatio>=0&&isFinite(player.duration)&&player.duration>0){` +
		`var r=Math.max(0,Math.min(1,pendingRatio));pendingRatio=-1;` +
		`try{player.currentTime=r*player.duration;}catch(_){}` +
		`}` +
		`}` +
		`player.addEventListener('loadedmetadata',function(){applyPendingRatio();emitTitle(player.paused?'paused':'playing');});` +
		`player.addEventListener('play',function(){emitTitle('playing');});` +
		`player.addEventListener('playing',function(){emitTitle('playing');});` +
		`player.addEventListener('pause',function(){if(!player.ended)emitTitle('paused');});` +
		`player.addEventListener('ended',function(){emitTitle('ended');});` +
		`player.addEventListener('timeupdate',function(){if(!player.paused&&!player.ended)emitTitle('playing');});` +
		`player.addEventListener('seeked',function(){emitTitle(player.paused?'paused':'playing');});` +
		`player.addEventListener('error',function(){emitTitle('paused');});` +
		`window.__moteAudioSync=function(url,wantPlay,seekRatio){` +
		`if(!player||!url)return;` +
		`if(typeof seekRatio==='number'&&seekRatio>=0)pendingRatio=Math.max(0,Math.min(1,seekRatio));` +
		`if(activeURL!==url){` +
		`switching=true;try{player.pause();}catch(_){}` +
		`activeURL=url;player.src=url;player.load();switching=false;` +
		`}` +
		`applyPendingRatio();` +
		`if(wantPlay){` +
		`var p=player.play();if(p&&typeof p.catch==='function')p.catch(function(){emitTitle('paused');});` +
		`}else{` +
		`try{player.pause();}catch(_){}emitTitle('paused');` +
		`}` +
		`};` +
		`window.__moteAudioStop=function(){` +
		`if(!player)return;pendingRatio=-1;` +
		`try{player.pause();player.currentTime=0;}catch(_){}emitTitle('paused');` +
		`};` +
		`})();` +
		`</script></body></html>`
}

func buildAudioSyncJS(assetURL string, wantPlay bool, seekRatio float64) string {
	urlJSON, err := json.Marshal(assetURL)
	if err != nil {
		return ""
	}
	if math.IsNaN(seekRatio) || math.IsInf(seekRatio, 0) || seekRatio < 0 {
		seekRatio = -1
	} else if seekRatio > 1 {
		seekRatio = 1
	}
	return fmt.Sprintf("if(window.__moteAudioSync)window.__moteAudioSync(%s,%t,%.6f);", string(urlJSON), wantPlay, seekRatio)
}

func isAllowedVaultAssetNavigation(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "about:blank" {
		return true
	}
	u, err := url.Parse(trimmed)
	if err != nil || u == nil || !strings.EqualFold(u.Scheme, VaultAssetScheme) {
		return false
	}
	_, ok := extractVaultAssetSHA256(&http.Request{URL: u})
	return ok
}

type mediaWebViewSpec struct {
	initialURL string
	isAudio    bool
	session    *mygo.Session
	onTitle    func(title string)
	onDOMReady func()
}

type mediaWebViewHandle interface {
	Native() *mygo.WebView
	LoadURL(rawURL string) error
	LoadHTML(html string)
	Eval(js string) error
	IsDestroyed() bool
	Destroy()
}

type nativeMediaWebView struct {
	wv *mygo.WebView
}

func (n *nativeMediaWebView) Native() *mygo.WebView { return n.wv }
func (n *nativeMediaWebView) LoadURL(rawURL string) error {
	return n.wv.Page().LoadURL(rawURL)
}
func (n *nativeMediaWebView) LoadHTML(html string) {
	n.wv.Page().LoadHTML(html, "")
}
func (n *nativeMediaWebView) Eval(js string) error {
	_, err := n.wv.Page().Eval(js)
	return err
}
func (n *nativeMediaWebView) IsDestroyed() bool {
	return n.wv == nil || n.wv.IsDestroyed()
}
func (n *nativeMediaWebView) Destroy() {
	if n.wv != nil && !n.wv.IsDestroyed() {
		n.wv.Destroy()
	}
}

// MediaPreviewConfig configures a window-bound MediaPreviewController.
type MediaPreviewConfig struct {
	SharedResources       *SharedHTMLPoolResources
	Session               *mygo.Session
	AudioIdleReclaimDelay time.Duration
}

// MediaPreviewController manages lazy, zero-network native WebViews for a single window:
//  1. At most 1 live PDF preview WebView (`mote-asset://blob/<sha256>`), destroyed immediately on `ClosePDF()`.
//  2. At most 1 hidden inline `<audio>` controller WebView, reclaimed after 60s of idle pause/ended.
type MediaPreviewController struct {
	win        *mygo.Window
	invalidate func()
	cfg        MediaPreviewConfig

	newWebViewFn func(spec mediaWebViewSpec) (mediaWebViewHandle, error)

	bgWG sync.WaitGroup

	mu               sync.Mutex
	closed           bool
	session          *mygo.Session
	pdfWV            mediaWebViewHandle
	pdfLoadedSHA     string
	pdfSHA           string
	pdfFilename      string
	audioWV          mediaWebViewHandle
	audioCreating    bool
	audioReady       bool
	audioGen         uint64
	audioSHA         string
	audioPlaying     bool
	audioWantPlay    bool
	audioCurSec      float64
	audioDurSec      float64
	audioPendingSeek float64
	audioIdleTimer   *time.Timer
	audioIdleSeq     uint64
}

// NewMediaPreviewController creates a lazy MediaPreviewController bound to win.
func NewMediaPreviewController(win *mygo.Window, invalidate func(), cfgs ...MediaPreviewConfig) *MediaPreviewController {
	cfg := MediaPreviewConfig{
		AudioIdleReclaimDelay: DefaultAudioIdleReclaimDelay,
	}
	if len(cfgs) > 0 {
		c := cfgs[0]
		cfg.SharedResources = c.SharedResources
		cfg.Session = c.Session
		if c.AudioIdleReclaimDelay > 0 {
			cfg.AudioIdleReclaimDelay = c.AudioIdleReclaimDelay
		}
	}
	m := &MediaPreviewController{
		win:              win,
		invalidate:       invalidate,
		cfg:              cfg,
		session:          cfg.Session,
		audioPendingSeek: -1,
	}
	m.newWebViewFn = m.createNativeWebView
	return m
}

func (m *MediaPreviewController) getOrCreateSessionLocked() *mygo.Session {
	if m.session != nil {
		return m.session
	}
	if m.cfg.SharedResources != nil {
		return m.cfg.SharedResources.getOrCreateSession()
	}
	m.session = EnsureVaultAssetSession()
	return m.session
}

func (m *MediaPreviewController) createNativeWebView(spec mediaWebViewSpec) (mediaWebViewHandle, error) {
	if m.win == nil || m.win.IsDestroyed() {
		return nil, fmt.Errorf("media preview: host window unavailable")
	}
	tok := CurrentHTMLThemeTokens(theme.Dark())
	opts := mygo.WebViewOptions{
		URL:             spec.initialURL,
		BackgroundColor: tok.PageBg,
		Page: mygo.PageOptions{
			Untrusted: true,
			Session:   spec.session,
		},
	}
	if spec.isAudio {
		opts.Page.Autoplay = mygo.AutoplayAllow
		opts.Page.BackgroundThrottling = mygo.ThrottlingOff
	} else {
		opts.Page.PinchZoom = true
		opts.Page.ZoomControl = true
	}
	wv, err := m.win.NewWebView(opts)
	if err != nil || wv == nil {
		if err == nil {
			err = fmt.Errorf("media preview: NewWebView returned nil")
		}
		return nil, err
	}
	pg := wv.Page()
	pg.SetPermissionHandler(func(mygo.PermissionRequest) bool { return false })
	pg.OnWillDownload(func(e *mygo.DownloadEvent) { e.PreventDefault() })
	pg.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		if !spec.isAudio && IsSafeExternalURL(req.URL) {
			u := req.URL
			go func() { _ = mygo.Shell.OpenExternal(u) }()
		}
		return nil
	})
	pg.OnWillNavigate(func(e *mygo.NavigateEvent) {
		raw := strings.TrimSpace(e.URL)
		if isAllowedVaultAssetNavigation(raw) {
			return
		}
		e.PreventDefault()
		if !spec.isAudio && e.UserInitiated && IsSafeExternalURL(raw) {
			go func() { _ = mygo.Shell.OpenExternal(raw) }()
		}
	})
	if spec.onTitle != nil {
		pg.OnPageTitleUpdated(func(e *mygo.TitleEvent) {
			e.PreventDefault()
			spec.onTitle(e.Title)
		})
	}
	if spec.onDOMReady != nil {
		pg.OnDOMReady(spec.onDOMReady)
	}
	return &nativeMediaWebView{wv: wv}, nil
}

func (m *MediaPreviewController) notifyInvalidate() {
	if m != nil && m.invalidate != nil {
		m.invalidate()
	}
}

// ToggleAudioAttachment adapts ToggleAudio to contracts.BlockEditorDeps.OnToggleAudio.
func (m *MediaPreviewController) ToggleAudioAttachment(sha256, _ string) bool {
	return m.ToggleAudio(sha256)
}

// --- In-App PDF Preview ---

func pdfAssetPreviewURL(sha string) string {
	return VaultAssetScheme + "://blob/" + sha + "#toolbar=0&navpanes=0&scrollbar=1&view=FitH"
}

// OpenPDF prepares in-app PDF preview for sha256 (navigating the existing PDF WebView if warm)
// and invalidates the window so RenderPDFWebView mounts inside the modal on the next frame.
func (m *MediaPreviewController) OpenPDF(sha256, filename string) bool {
	if m == nil {
		return false
	}
	sha := strings.ToLower(strings.TrimSpace(sha256))
	if !isValidSHA256Hex(sha) {
		return false
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return false
	}
	m.pdfSHA = sha
	m.pdfFilename = strings.TrimSpace(filename)
	wv := m.pdfWV
	needNav := wv != nil && !wv.IsDestroyed() && m.pdfLoadedSHA != sha
	if needNav {
		m.pdfLoadedSHA = sha
	}
	m.mu.Unlock()

	if needNav {
		_ = wv.LoadURL(pdfAssetPreviewURL(sha))
	}
	m.notifyInvalidate()
	return true
}

// ActivePDF returns the currently open PDF attachment hash and filename, if any.
func (m *MediaPreviewController) ActivePDF() (sha256, filename string, open bool) {
	if m == nil {
		return "", "", false
	}
	m.mu.Lock()
	sha256 = m.pdfSHA
	filename = m.pdfFilename
	open = m.pdfSHA != ""
	m.mu.Unlock()
	return sha256, filename, open
}

// RenderPDFWebView lazily allocates at most 1 native WebView navigated to
// `mote-asset://blob/<sha256>` and mounts it into c to fill its modal container.
func (m *MediaPreviewController) RenderPDFWebView(c *ui.Context, sha256 string) bool {
	if m == nil || c == nil {
		return false
	}
	sha := strings.ToLower(strings.TrimSpace(sha256))
	if !isValidSHA256Hex(sha) {
		return false
	}
	targetURL := pdfAssetPreviewURL(sha)

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return false
	}
	m.pdfSHA = sha
	wv := m.pdfWV
	if wv != nil && wv.IsDestroyed() {
		m.pdfWV = nil
		m.pdfLoadedSHA = ""
		wv = nil
	}
	if wv != nil {
		needNav := m.pdfLoadedSHA != sha
		m.pdfLoadedSHA = sha
		m.mu.Unlock()
		if needNav {
			_ = wv.LoadURL(targetURL)
		}
		renderMediaWebViewElement(c, "pdf-preview-wv-"+sha, wv)
		return true
	}
	createFn := m.newWebViewFn
	if createFn == nil {
		m.mu.Unlock()
		return false
	}
	sess := m.getOrCreateSessionLocked()
	m.mu.Unlock()

	created, err := createFn(mediaWebViewSpec{
		initialURL: targetURL,
		isAudio:    false,
		session:    sess,
	})
	if err != nil || created == nil {
		return false
	}

	m.mu.Lock()
	if m.closed || m.pdfSHA == "" {
		m.mu.Unlock()
		created.Destroy()
		return false
	}
	if m.pdfWV != nil && !m.pdfWV.IsDestroyed() {
		existing := m.pdfWV
		needNav := m.pdfLoadedSHA != sha
		m.pdfLoadedSHA = sha
		m.mu.Unlock()
		created.Destroy()
		if needNav {
			_ = existing.LoadURL(targetURL)
		}
		renderMediaWebViewElement(c, "pdf-preview-wv-"+sha, existing)
		return true
	}
	m.pdfWV = created
	m.pdfLoadedSHA = sha
	m.mu.Unlock()

	renderMediaWebViewElement(c, "pdf-preview-wv-"+sha, created)
	return true
}

func renderMediaWebViewElement(c *ui.Context, key string, wv mediaWebViewHandle) {
	if realWV := wv.Native(); realWV != nil {
		pageBg := compositeColorOver(
			design.ColorSurfaceIslandCanvas(),
			design.ColorSurfaceWindowBackdrop(),
		)
		if !design.UseLiquidGlass(c) {
			pageBg = compositeColorOver(
				design.ColorSurfaceCanvas(),
				design.ColorSurfaceWindowBackdrop(),
			)
		}
		ui.Box(c).Key(key + "-host").Fill().Children(func() {
			ui.WebView(c, realWV).Key(key).Fill()
			// Prevent topbar and bottom-centered Liquid Glass capsules from sampling transparent-black
			// OpHole pixels when floating over a full-bleed native PDF WebView.
			ui.Box(c).Key(key + "-glass-guard").
				Absolute().Fill().
				PassThrough().
				Draw(func(pt *ui.Painter, r ui.Rect) {
					if r.W <= 0 || r.H <= 0 {
						return
					}
					const topSolidH float32 = 54
					const topFadeH float32 = 16
					th := min(r.H, topSolidH)
					if th > 0 {
						pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: th}, pageBg, 0)
					}
					tf := min(max(0, r.H-th), topFadeH)
					if tf > 0 {
						pt.FillGradient(ui.Rect{X: r.X, Y: r.Y + th, W: r.W, H: tf}, ui.LinearGradient{
							From:  pageBg,
							To:    ui.Transparent,
							Angle: 180,
						}, 0)
					}
					// Localized undercoat beneath the bottom-centered floating HUD pill so the PDF remains
					// visible edge-to-edge on the left and right while Liquid Glass refracts clean pixels.
					pillGuardW := min(r.W-24, float32(420))
					if pillGuardW > 80 && r.H > 72 {
						gx := r.X + (r.W-pillGuardW)*0.5
						gy := r.Y + r.H - 52
						pt.Fill(ui.Rect{X: gx, Y: gy, W: pillGuardW, H: 38}, pageBg, 19)
					}
				})
		})
		return
	}
	ui.Box(c).Key(key).Fill()
}

// ClosePDF immediately destroys the active PDF preview WebView so idle RAM returns to zero.
func (m *MediaPreviewController) ClosePDF() {
	if m == nil {
		return
	}
	m.mu.Lock()
	wv := m.pdfWV
	hadOpen := m.pdfSHA != "" || wv != nil
	m.pdfWV = nil
	m.pdfLoadedSHA = ""
	m.pdfSHA = ""
	m.pdfFilename = ""
	m.mu.Unlock()

	if wv != nil && !wv.IsDestroyed() {
		wv.Destroy()
	}
	if hadOpen {
		m.notifyInvalidate()
	}
}

// --- In-App Audio Playback ---

// ToggleAudio starts, pauses, resumes, or switches the active CAS audio track (`mote-asset://blob/<sha256>`).
// Returns true when handled in-app.
func (m *MediaPreviewController) ToggleAudio(sha256 string) bool {
	if m == nil {
		return false
	}
	sha := strings.ToLower(strings.TrimSpace(sha256))
	if !isValidSHA256Hex(sha) {
		return false
	}

	m.mu.Lock()
	if m.closed || m.newWebViewFn == nil {
		m.mu.Unlock()
		return false
	}
	if m.audioSHA == sha {
		nextPlay := !m.audioPlaying
		m.audioPlaying = nextPlay
		m.audioWantPlay = nextPlay
		if nextPlay && m.audioDurSec > 0 && m.audioCurSec >= m.audioDurSec {
			m.audioCurSec = 0
			m.audioPendingSeek = 0
		} else if nextPlay && (m.audioWV == nil || m.audioWV.IsDestroyed()) && m.audioDurSec > 0 && m.audioCurSec > 0 {
			// Restore paused position seamlessly after a 60s idle WebView reclaim.
			m.audioPendingSeek = clampRatio(m.audioCurSec / m.audioDurSec)
		}
		if nextPlay {
			m.stopAudioIdleTimerLocked()
		} else {
			m.armAudioIdleTimerLocked()
		}
	} else {
		m.audioSHA = sha
		m.audioPlaying = true
		m.audioWantPlay = true
		m.audioCurSec = 0
		m.audioDurSec = 0
		m.audioPendingSeek = -1
		m.stopAudioIdleTimerLocked()
	}

	ok := m.ensureAndSyncAudioLocked()
	m.mu.Unlock()

	if ok {
		m.notifyInvalidate()
	}
	return ok
}

// SeekAudio seeks `sha256` to `ratio` in `[0, 1]` (loading and starting the track at `ratio`
// if a different track or none was active).
func (m *MediaPreviewController) SeekAudio(sha256 string, ratio float64) {
	if m == nil {
		return
	}
	sha := strings.ToLower(strings.TrimSpace(sha256))
	if !isValidSHA256Hex(sha) {
		return
	}
	r := clampRatio(ratio)

	m.mu.Lock()
	if m.closed || m.newWebViewFn == nil {
		m.mu.Unlock()
		return
	}
	if m.audioSHA != sha {
		m.audioSHA = sha
		m.audioPlaying = true
		m.audioWantPlay = true
		m.audioCurSec = 0
		m.audioDurSec = 0
		m.audioPendingSeek = r
		m.stopAudioIdleTimerLocked()
	} else {
		m.audioPendingSeek = r
		if m.audioDurSec > 0 {
			m.audioCurSec = r * m.audioDurSec
		}
		if !m.audioPlaying {
			m.armAudioIdleTimerLocked()
		}
	}
	ok := m.ensureAndSyncAudioLocked()
	m.mu.Unlock()

	if ok {
		m.notifyInvalidate()
	}
}

// StopAudio stops playback, resets position to 0, and arms the 60s idle WebView reclaim timer.
func (m *MediaPreviewController) StopAudio() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	hadTrack := m.audioSHA != "" || m.audioPlaying
	m.audioPlaying = false
	m.audioWantPlay = false
	m.audioCurSec = 0
	m.audioPendingSeek = -1
	wv := m.audioWV
	ready := m.audioReady && wv != nil && !wv.IsDestroyed()
	gen := m.audioGen
	if wv != nil && !wv.IsDestroyed() {
		m.armAudioIdleTimerLocked()
	}
	if ready {
		m.bgWG.Add(1)
	}
	m.mu.Unlock()

	if ready {
		go func() {
			defer m.bgWG.Done()
			m.mu.Lock()
			valid := !m.closed && m.audioWV == wv && m.audioGen == gen && !wv.IsDestroyed()
			m.mu.Unlock()
			if valid {
				_ = wv.Eval("if(window.__moteAudioStop)window.__moteAudioStop();")
			}
		}()
	}
	if hadTrack {
		m.notifyInvalidate()
	}
}

// AudioState returns the current live playback state for `sha256` (zero-value if inactive).
func (m *MediaPreviewController) AudioState(sha256 string) contracts.InlineAudioState {
	if m == nil {
		return contracts.InlineAudioState{}
	}
	sha := strings.ToLower(strings.TrimSpace(sha256))
	if sha == "" {
		return contracts.InlineAudioState{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.audioSHA != sha {
		return contracts.InlineAudioState{}
	}
	var prog float32
	if m.audioDurSec > 0 {
		prog = float32(clampRatio(m.audioCurSec / m.audioDurSec))
	} else if m.audioPendingSeek >= 0 {
		prog = float32(clampRatio(m.audioPendingSeek))
	}
	return contracts.InlineAudioState{
		Playing:     m.audioPlaying,
		CurrentSec:  m.audioCurSec,
		DurationSec: m.audioDurSec,
		Progress:    prog,
	}
}

func (m *MediaPreviewController) ensureAndSyncAudioLocked() bool {
	if m.audioWV != nil && m.audioWV.IsDestroyed() {
		m.audioWV = nil
		m.audioReady = false
	}
	if m.audioWV != nil {
		if m.audioReady {
			m.dispatchAudioSyncLocked()
		}
		return true
	}
	if m.audioCreating {
		return true
	}
	createFn := m.newWebViewFn
	if createFn == nil {
		return false
	}
	m.audioCreating = true
	m.audioReady = false
	m.audioGen++
	gen := m.audioGen
	sess := m.getOrCreateSessionLocked()
	m.mu.Unlock()

	created, err := createFn(mediaWebViewSpec{
		isAudio: true,
		session: sess,
		onTitle: func(title string) {
			m.handleAudioTitle(gen, title)
		},
		onDOMReady: func() {
			m.handleAudioDOMReady(gen)
		},
	})

	m.mu.Lock()
	m.audioCreating = false
	if err != nil || created == nil {
		m.audioPlaying = false
		m.audioWantPlay = false
		return false
	}
	if m.closed || m.audioGen != gen {
		m.mu.Unlock()
		created.Destroy()
		m.mu.Lock()
		return false
	}
	m.audioWV = created
	htmlDoc := BuildAudioControllerHTML()
	m.mu.Unlock()
	created.LoadHTML(htmlDoc)
	m.mu.Lock()
	return true
}

func (m *MediaPreviewController) handleAudioDOMReady(gen uint64) {
	m.mu.Lock()
	if m.closed || m.audioGen != gen || m.audioWV == nil || m.audioWV.IsDestroyed() {
		m.mu.Unlock()
		return
	}
	m.audioReady = true
	m.dispatchAudioSyncLocked()
	m.mu.Unlock()
}

func (m *MediaPreviewController) dispatchAudioSyncLocked() {
	wv := m.audioWV
	if !m.audioReady || wv == nil || wv.IsDestroyed() || m.audioSHA == "" {
		return
	}
	assetURL := VaultAssetScheme + "://blob/" + m.audioSHA
	wantPlay := m.audioWantPlay
	seekRatio := m.audioPendingSeek
	m.audioPendingSeek = -1
	gen := m.audioGen
	js := buildAudioSyncJS(assetURL, wantPlay, seekRatio)
	if js == "" {
		return
	}
	m.bgWG.Add(1)
	go func() {
		defer m.bgWG.Done()
		m.mu.Lock()
		valid := !m.closed && m.audioWV == wv && m.audioGen == gen && !wv.IsDestroyed()
		m.mu.Unlock()
		if valid {
			_ = wv.Eval(js)
		}
	}()
}

func (m *MediaPreviewController) handleAudioTitle(gen uint64, title string) {
	state, curSec, durSec, ok := ParseAudioStateTitle(title)
	if !ok {
		return
	}
	m.mu.Lock()
	if m.closed || m.audioGen != gen || m.audioSHA == "" {
		m.mu.Unlock()
		return
	}
	changed := false
	switch state {
	case "playing":
		if !m.audioPlaying {
			m.audioPlaying = true
			changed = true
		}
		m.stopAudioIdleTimerLocked()
	case "paused":
		if m.audioPlaying {
			m.audioPlaying = false
			changed = true
		}
		m.armAudioIdleTimerLocked()
	case "ended":
		if m.audioPlaying || m.audioCurSec != 0 {
			changed = true
		}
		m.audioPlaying = false
		m.audioWantPlay = false
		curSec = 0
		m.armAudioIdleTimerLocked()
	}
	if durSec > 0 && math.Abs(m.audioDurSec-durSec) >= 0.005 {
		m.audioDurSec = durSec
		changed = true
	}
	if math.Abs(m.audioCurSec-curSec) >= 0.02 || (curSec == 0 && m.audioCurSec != 0) {
		m.audioCurSec = curSec
		changed = true
	}
	m.mu.Unlock()

	if changed {
		m.notifyInvalidate()
	}
}

func (m *MediaPreviewController) stopAudioIdleTimerLocked() {
	if m.audioIdleTimer != nil {
		m.audioIdleTimer.Stop()
		m.audioIdleTimer = nil
	}
	m.audioIdleSeq++
}

func (m *MediaPreviewController) armAudioIdleTimerLocked() {
	if m.closed || m.audioPlaying || m.audioWV == nil {
		return
	}
	if m.audioIdleTimer != nil {
		m.audioIdleTimer.Stop()
	}
	m.audioIdleSeq++
	seq := m.audioIdleSeq
	delay := m.cfg.AudioIdleReclaimDelay
	if delay <= 0 {
		delay = DefaultAudioIdleReclaimDelay
	}
	m.audioIdleTimer = time.AfterFunc(delay, func() {
		m.reclaimIdleAudioWebView(seq)
	})
}

func (m *MediaPreviewController) reclaimIdleAudioWebView(seq uint64) {
	m.mu.Lock()
	if m.audioIdleSeq == seq {
		m.audioIdleTimer = nil
	}
	if m.closed || m.audioIdleSeq != seq || m.audioPlaying || m.audioWV == nil {
		m.mu.Unlock()
		return
	}
	wv := m.audioWV
	m.audioWV = nil
	m.audioReady = false
	m.audioGen++
	m.mu.Unlock()

	if wv != nil && !wv.IsDestroyed() {
		wv.Destroy()
	}
}

// HasLivePDFWebView reports whether a native PDF WebView is currently allocated.
func (m *MediaPreviewController) HasLivePDFWebView() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	live := m.pdfWV != nil && !m.pdfWV.IsDestroyed()
	m.mu.Unlock()
	return live
}

// HasLiveAudioWebView reports whether the hidden audio controller WebView is currently allocated.
func (m *MediaPreviewController) HasLiveAudioWebView() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	live := m.audioWV != nil && !m.audioWV.IsDestroyed()
	m.mu.Unlock()
	return live
}

// Close stops timers and destroys any live PDF or audio WebViews owned by this controller.
func (m *MediaPreviewController) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		m.bgWG.Wait()
		return
	}
	m.closed = true
	m.stopAudioIdleTimerLocked()
	pdfWV := m.pdfWV
	audWV := m.audioWV
	m.pdfWV = nil
	m.pdfLoadedSHA = ""
	m.pdfSHA = ""
	m.pdfFilename = ""
	m.audioWV = nil
	m.audioReady = false
	m.audioPlaying = false
	m.audioWantPlay = false
	m.audioGen++
	m.mu.Unlock()

	if pdfWV != nil && !pdfWV.IsDestroyed() {
		pdfWV.Destroy()
	}
	if audWV != nil && !audWV.IsDestroyed() {
		audWV.Destroy()
	}
	m.bgWG.Wait()
}

func clampRatio(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
