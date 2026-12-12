package desktop

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type fakeMediaWebView struct {
	mu         sync.Mutex
	spec       mediaWebViewSpec
	currentURL string
	loadedHTML string
	evals      []string
	destroyed  atomic.Bool
}

func (f *fakeMediaWebView) Native() *mygo.WebView { return nil }

func (f *fakeMediaWebView) LoadURL(rawURL string) error {
	f.mu.Lock()
	f.currentURL = rawURL
	f.mu.Unlock()
	return nil
}

func (f *fakeMediaWebView) LoadHTML(html string) {
	f.mu.Lock()
	f.loadedHTML = html
	onReady := f.spec.onDOMReady
	f.mu.Unlock()
	if onReady != nil {
		onReady()
	}
}

func (f *fakeMediaWebView) Eval(js string) error {
	f.mu.Lock()
	f.evals = append(f.evals, js)
	f.mu.Unlock()
	return nil
}

func (f *fakeMediaWebView) IsDestroyed() bool {
	return f.destroyed.Load()
}

func (f *fakeMediaWebView) Destroy() {
	f.destroyed.Store(true)
}

func (f *fakeMediaWebView) url() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.currentURL
}

func (f *fakeMediaWebView) html() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loadedHTML
}

func (f *fakeMediaWebView) evalSnapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.evals...)
}

func (f *fakeMediaWebView) emitTitle(title string) {
	f.mu.Lock()
	fn := f.spec.onTitle
	f.mu.Unlock()
	if fn != nil {
		fn(title)
	}
}

func TestParseAudioStateTitleAndControllerHTML(t *testing.T) {
	st, cur, dur, ok := ParseAudioStateTitle("__mote_aud:playing:12.500:50.000")
	if !ok || st != "playing" || cur != 12.5 || dur != 50.0 {
		t.Fatalf("ParseAudioStateTitle = (%q, %v, %v, %v), want (playing, 12.5, 50, true)", st, cur, dur, ok)
	}
	st, cur, dur, ok = ParseAudioStateTitle("__mote_aud:ended:50.000:50.000")
	if !ok || st != "ended" {
		t.Fatalf("expected ended parsed, got (%q, %v, %v, %v)", st, cur, dur, ok)
	}
	for _, bad := range []string{
		"",
		"Regular Title",
		"__mote_h:1:120",
		"__mote_aud:unknown:1:2",
		"__mote_aud:playing:NaN:10",
		"__mote_aud:playing:1",
	} {
		if _, _, _, ok := ParseAudioStateTitle(bad); ok {
			t.Fatalf("expected %q rejected", bad)
		}
	}

	doc := BuildAudioControllerHTML()
	for _, want := range []string{
		`<audio id="player" preload="auto"></audio>`,
		`connect-src 'none'`,
		`media-src mote-asset:`,
		`__mote_aud:`,
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("audio controller HTML missing %q:\n%s", want, doc)
		}
	}

	sha := strings.Repeat("a", 64)
	if !isAllowedVaultAssetNavigation("mote-asset://blob/"+sha) || !isAllowedVaultAssetNavigation(pdfAssetPreviewURL(sha)) {
		t.Fatal("expected mote-asset://blob/<sha256> navigation allowed")
	}
	for _, badNav := range []string{
		"https://evil.example/exfil",
		"file:///etc/passwd",
		"mote-asset://blob/not-a-sha",
	} {
		if isAllowedVaultAssetNavigation(badNav) {
			t.Fatalf("expected navigation %q blocked", badNav)
		}
	}
}

func TestMediaPreviewControllerPDFLazyMountSwitchAndImmediateDestroy(t *testing.T) {
	var invCount atomic.Int32
	ctrl := NewMediaPreviewController(nil, func() { invCount.Add(1) })
	defer ctrl.Close()

	var mu sync.Mutex
	var createdPDFs []*fakeMediaWebView
	ctrl.newWebViewFn = func(spec mediaWebViewSpec) (mediaWebViewHandle, error) {
		fwv := &fakeMediaWebView{spec: spec, currentURL: spec.initialURL}
		mu.Lock()
		createdPDFs = append(createdPDFs, fwv)
		mu.Unlock()
		return fwv, nil
	}

	sha1 := strings.Repeat("1", 64)
	sha2 := strings.Repeat("2", 64)

	if ctrl.HasLivePDFWebView() {
		t.Fatal("expected 0 live PDF WebViews at idle")
	}
	if !ctrl.OpenPDF(sha1, "architecture.pdf") {
		t.Fatal("OpenPDF returned false")
	}
	// Still lazy until RenderPDFWebView mounts inside the modal!
	if ctrl.HasLivePDFWebView() {
		t.Fatal("expected PDF WebView lazily deferred until RenderPDFWebView")
	}

	activeSHA := sha1
	var renderedOK bool
	tt := ui.NewTester(func(c *ui.Context) {
		if activeSHA != "" {
			renderedOK = ctrl.RenderPDFWebView(c, activeSHA)
		}
	}, 800, 600)
	tt.Frame()
	if !renderedOK || !ctrl.HasLivePDFWebView() {
		t.Fatalf("expected live PDF WebView mounted, rendered=%v live=%v", renderedOK, ctrl.HasLivePDFWebView())
	}
	mu.Lock()
	if len(createdPDFs) != 1 || createdPDFs[0].url() != pdfAssetPreviewURL(sha1) {
		t.Fatalf("createdPDFs = %d url=%q", len(createdPDFs), createdPDFs[0].url())
	}
	firstWV := createdPDFs[0]
	mu.Unlock()

	// Switching to another PDF reuses the single WebView instead of spawning a second one.
	activeSHA = sha2
	tt.Frame()
	mu.Lock()
	pdfCount := len(createdPDFs)
	mu.Unlock()
	if pdfCount != 1 || firstWV.url() != pdfAssetPreviewURL(sha2) {
		t.Fatalf("expected single PDF WebView reused for sha2, count=%d url=%q", pdfCount, firstWV.url())
	}

	// ClosePDF destroys the WebView immediately so idle RAM returns to zero.
	activeSHA = ""
	ctrl.ClosePDF()
	if ctrl.HasLivePDFWebView() || !firstWV.IsDestroyed() {
		t.Fatalf("expected PDF WebView immediately destroyed on ClosePDF, live=%v destroyed=%v", ctrl.HasLivePDFWebView(), firstWV.IsDestroyed())
	}
}

func TestMediaPreviewControllerAudioPlaybackSeekAndIdleReclaim(t *testing.T) {
	var invCount atomic.Int32
	ctrl := NewMediaPreviewController(nil, func() { invCount.Add(1) }, MediaPreviewConfig{
		AudioIdleReclaimDelay: 35 * time.Millisecond,
	})
	defer ctrl.Close()

	var mu sync.Mutex
	var audioWVs []*fakeMediaWebView
	ctrl.newWebViewFn = func(spec mediaWebViewSpec) (mediaWebViewHandle, error) {
		fwv := &fakeMediaWebView{spec: spec}
		mu.Lock()
		audioWVs = append(audioWVs, fwv)
		mu.Unlock()
		return fwv, nil
	}

	sha := strings.Repeat("b", 64)
	if !ctrl.ToggleAudio(sha) {
		t.Fatal("ToggleAudio returned false")
	}
	if !ctrl.HasLiveAudioWebView() {
		t.Fatal("expected hidden audio controller WebView lazily allocated")
	}
	ctrl.bgWG.Wait()

	mu.Lock()
	if len(audioWVs) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 hidden audio WebView, got %d", len(audioWVs))
	}
	wv := audioWVs[0]
	mu.Unlock()

	if !strings.Contains(wv.html(), `<audio id="player" preload="auto">`) {
		t.Fatalf("expected controller HTML loaded, got %q", wv.html())
	}
	evals := wv.evalSnapshot()
	if len(evals) == 0 || !strings.Contains(evals[len(evals)-1], "mote-asset://blob/"+sha) {
		t.Fatalf("expected sync Eval for mote-asset://blob/%s, got %v", sha, evals)
	}

	// Simulate playback progress reported via OnPageTitleUpdated.
	beforeInv := invCount.Load()
	wv.emitTitle("__mote_aud:playing:15.000:60.000")
	if invCount.Load() <= beforeInv {
		t.Fatal("expected invalidate() called on __mote_aud progress update")
	}
	st := ctrl.AudioState(sha)
	if !st.Playing || st.CurrentSec != 15 || st.DurationSec != 60 || st.Progress < 0.24 || st.Progress > 0.26 {
		t.Fatalf("AudioState = %+v, want Playing=true 15/60 (0.25)", st)
	}

	// SeekAudio updates position immediately and dispatches seek ratio to controller.
	ctrl.SeekAudio(sha, 0.5)
	ctrl.bgWG.Wait()
	stSeek := ctrl.AudioState(sha)
	if stSeek.CurrentSec != 30 || stSeek.Progress < 0.49 || stSeek.Progress > 0.51 {
		t.Fatalf("after SeekAudio(0.5) AudioState = %+v, want CurrentSec=30 Progress=0.5", stSeek)
	}

	// ToggleAudio again pauses and arms the idle reclaim timer.
	ctrl.ToggleAudio(sha)
	ctrl.bgWG.Wait()
	if ctrl.AudioState(sha).Playing {
		t.Fatal("expected Playing=false after second ToggleAudio")
	}

	// Wait for idle reclaim timer (35ms) to destroy the hidden audio WebView.
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) && ctrl.HasLiveAudioWebView() {
		time.Sleep(10 * time.Millisecond)
	}
	if ctrl.HasLiveAudioWebView() || !wv.IsDestroyed() {
		t.Fatalf("expected hidden audio WebView reclaimed after idle pause, live=%v destroyed=%v", ctrl.HasLiveAudioWebView(), wv.IsDestroyed())
	}
}
