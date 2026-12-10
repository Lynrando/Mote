package state

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
)

func encodeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatalf("png.Encode(%dx%d): %v", w, h, err)
	}
	return buf.Bytes()
}

type fakeBitmapBlobSource struct {
	mu        sync.Mutex
	meta      *model.Blob
	thumbData []byte
	thumbErr  error
	fullData  []byte
	thumbReqs []string
	fullCalls int
}

func (f *fakeBitmapBlobSource) GetMetadata(_ context.Context, sha string) (*model.Blob, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.meta == nil {
		return nil, errors.New("missing metadata")
	}
	cp := *f.meta
	cp.SHA256 = sha
	return &cp, nil
}

func (f *fakeBitmapBlobSource) GetThumbnail(_ context.Context, _ *model.Blob, spec string) ([]byte, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.thumbReqs = append(f.thumbReqs, spec)
	if f.thumbErr != nil {
		return nil, "", f.thumbErr
	}
	return f.thumbData, "image/png", nil
}

func (f *fakeBitmapBlobSource) ReadBytes(_ context.Context, _ string) ([]byte, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fullCalls++
	return f.fullData, "image/png", nil
}

func TestBitmapCacheLIFOOrderingAndQueueEviction(t *testing.T) {
	var (
		mu      sync.Mutex
		order   []string
		readyCh = make(chan string, 16)
	)
	startedFirst := make(chan struct{})
	releaseFirst := make(chan struct{})

	bc := newBitmapCacheWithSource(nil, 128, 1<<20, nil)
	bc.maxWorkers = 1
	bc.queueCap = 4
	bc.onReady = func(sha string) {
		readyCh <- sha
	}
	bc.decodeFn = func(_ context.Context, key bitmapKey) (*ui.Bitmap, error) {
		if key.sha256 == "k0" {
			close(startedFirst)
			<-releaseFirst
		}
		mu.Lock()
		order = append(order, key.sha256)
		mu.Unlock()
		return ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 2, 2))), nil
	}
	defer bc.Close()

	// Occupy the single worker with k0 so subsequent misses stack inside queueCap=4.
	if got := bc.Get("k0", 200); got != nil {
		t.Fatalf("expected initial miss for k0")
	}
	<-startedFirst

	for _, id := range []string{"k1", "k2", "k3", "k4", "k5", "k6"} {
		_ = bc.Get(id, 200)
	}
	close(releaseFirst)

	want := []string{"k0", "k6", "k5", "k4", "k3"}
	deadline := time.After(2 * time.Second)
	for i := 0; i < len(want); i++ {
		select {
		case <-readyCh:
		case <-deadline:
			t.Fatalf("timed out waiting for LIFO decodes; got %v", order)
		}
	}

	mu.Lock()
	got := append([]string(nil), order...)
	mu.Unlock()
	if !slices.Equal(got, want) {
		t.Fatalf("decode order = %v, want %v (oldest k1/k2 evicted, newest decoded first)", got, want)
	}

	// Evicted oldest key k1 must have had its in-flight marker cleared so a new request decodes cleanly.
	_ = bc.Get("k1", 200)
	select {
	case sha := <-readyCh:
		if sha != "k1" {
			t.Fatalf("expected re-requested k1 ready callback, got %q", sha)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out decoding previously evicted key k1 (stale inflight entry?)")
	}
}

func TestBitmapCacheThumbnailRoutingAndFallback(t *testing.T) {
	pngBytes := encodeTestPNG(t, 8, 8)
	src := &fakeBitmapBlobSource{
		meta:      &model.Blob{MimeType: "image/png"},
		thumbData: pngBytes,
		fullData:  pngBytes,
	}
	readyCh := make(chan string, 8)
	bc := newBitmapCacheWithSource(src, 32, 1<<20, nil)
	bc.onReady = func(sha string) { readyCh <- sha }
	defer bc.Close()

	waitReady := func(sha string) {
		t.Helper()
		select {
		case got := <-readyCh:
			if got != sha {
				t.Fatalf("ready sha = %q, want %q", got, sha)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for %q", sha)
		}
	}

	_ = bc.Get("sha-small", 300)
	waitReady("sha-small")
	_ = bc.Get("sha-med", 600)
	waitReady("sha-med")
	_ = bc.Get("sha-large", 1200)
	waitReady("sha-large")

	src.mu.Lock()
	src.thumbErr = errors.New("unsupported format")
	src.mu.Unlock()
	_ = bc.Get("sha-fallback", 256)
	waitReady("sha-fallback")

	src.mu.Lock()
	gotSpecs := append([]string(nil), src.thumbReqs...)
	gotFull := src.fullCalls
	src.mu.Unlock()

	wantSpecs := []string{"w400", "w800", "w400"}
	if !slices.Equal(gotSpecs, wantSpecs) {
		t.Fatalf("thumbnail specs = %v, want %v", gotSpecs, wantSpecs)
	}
	if gotFull != 2 {
		t.Fatalf("ReadBytes calls = %d, want 2 (maxSide=1200 + fallback)", gotFull)
	}
}

func TestBitmapCacheOversizedAsyncDecodeDoesNotPinOrLoop(t *testing.T) {
	var calls atomic.Int32
	done := make(chan struct{}, 4)

	// 100-byte budget holds a 2x2 (16B) entry, rejects an async 10x10 (400B) bitmap.
	bc := newBitmapCacheWithSource(nil, 16, 100, nil)
	small := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 2, 2)))
	bc.Put("keep", 0, small)
	bc.decodeFn = func(_ context.Context, _ bitmapKey) (*ui.Bitmap, error) {
		calls.Add(1)
		defer func() { done <- struct{}{} }()
		return ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 10, 10))), nil
	}
	defer bc.Close()

	_ = bc.Get("oversized", 0)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for oversized async decode")
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		bc.mu.Lock()
		_, busy := bc.inflight[bitmapKey{sha256: "oversized"}]
		bc.mu.Unlock()
		if !busy {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}

	if bc.Get("keep", 0) != small {
		t.Fatal("oversized async decode must not evict existing valid cached bitmap")
	}
	if bc.Bytes() != 16 {
		t.Fatalf("cache bytes = %d, want 16", bc.Bytes())
	}
	if got := bc.Get("oversized", 0); got != nil {
		t.Fatal("oversized async bitmap must not persist in LRU above maxBytes")
	}
	time.Sleep(25 * time.Millisecond)
	if n := calls.Load(); n != 1 {
		t.Fatalf("decode calls = %d, want 1 (cooldown must suppress infinite re-decode loop)", n)
	}
}

func TestBitmapCacheSweepsExpiredFailedEntries(t *testing.T) {
	var clockMu sync.Mutex
	cur := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)

	bc := newBitmapCacheWithSource(nil, 16, 1<<20, nil)
	bc.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return cur
	}
	bc.decodeFn = func(_ context.Context, _ bitmapKey) (*ui.Bitmap, error) {
		return nil, errors.New("boom")
	}
	defer bc.Close()

	total := bitmapFailureSweepMinLen + 10
	bc.mu.Lock()
	for i := 0; i < total; i++ {
		bc.failedAt[bitmapKey{sha256: fmt.Sprintf("missing-%03d", i)}] = cur
	}
	bc.mu.Unlock()

	clockMu.Lock()
	cur = cur.Add(bitmapFailureRetryCooldown + time.Second)
	clockMu.Unlock()

	// Next miss triggers lazy expired-entry sweep.
	_ = bc.Get("fresh-miss", 0)

	bc.mu.Lock()
	remaining := len(bc.failedAt)
	bc.mu.Unlock()
	if remaining > 1 {
		t.Fatalf("expected expired failedAt entries swept (<=1 remaining), got %d", remaining)
	}
}

func TestBitmapCacheCloseAndIdleExitNoWorkerLeak(t *testing.T) {
	// 1. Idle worker exits cleanly even when caller does not call Close().
	idleDone := make(chan struct{}, 1)
	idleBC := newBitmapCacheWithSource(nil, 16, 1<<20, nil)
	idleBC.idleTimeout = 25 * time.Millisecond
	idleBC.decodeFn = func(_ context.Context, _ bitmapKey) (*ui.Bitmap, error) {
		idleDone <- struct{}{}
		return ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1))), nil
	}
	_ = idleBC.Get("idle-one", 0)
	<-idleDone

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		idleBC.mu.Lock()
		w := idleBC.workers
		idleBC.mu.Unlock()
		if w == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	idleBC.mu.Lock()
	leakedIdle := idleBC.workers
	idleBC.mu.Unlock()
	if leakedIdle != 0 {
		t.Fatalf("expected idle worker count 0 after timeout, got %d", leakedIdle)
	}

	// 2. Close cancels blocked worker immediately and leaves zero active workers or queued inflight markers.
	started := make(chan struct{})
	closeBC := newBitmapCacheWithSource(nil, 16, 1<<20, nil)
	closeBC.maxWorkers = 1
	closeBC.decodeFn = func(ctx context.Context, _ bitmapKey) (*ui.Bitmap, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	_ = closeBC.Get("blocked", 0)
	<-started
	_ = closeBC.Get("queued", 0)

	startClose := time.Now()
	closeBC.Close()
	if elapsed := time.Since(startClose); elapsed > 500*time.Millisecond {
		t.Fatalf("Close took %v, expected immediate worker cancellation", elapsed)
	}
	closeBC.mu.Lock()
	remWorkers := closeBC.workers
	remInflight := len(closeBC.inflight)
	closeBC.mu.Unlock()
	if remWorkers != 0 || remInflight != 0 {
		t.Fatalf("after Close: workers=%d inflight=%d, want 0 / 0", remWorkers, remInflight)
	}
}
