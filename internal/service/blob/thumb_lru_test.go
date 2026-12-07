package blob

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestThumbCacheLRUTrackingAndEviction(t *testing.T) {
	dir := t.TempDir()
	svc := &Service{
		thumbCacheDir:   dir,
		thumbCacheBytes: 1000,
		nowFn:           time.Now,
	}

	baseTime := time.Now().Add(-10 * time.Minute)
	writeTimed := func(name string, size int, offset time.Duration) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := svc.writeThumbCache(p, bytes.Repeat([]byte("a"), size)); err != nil {
			t.Fatalf("writeThumbCache(%s): %v", name, err)
		}
		ts := baseTime.Add(offset)
		if err := os.Chtimes(p, ts, ts); err != nil {
			t.Fatalf("Chtimes(%s): %v", name, err)
		}
		return p
	}

	// First write initializes tracked bytes via a single initial scan.
	p1 := writeTimed("t1.jpg", 300, 1*time.Second)
	if !svc.thumbTrackedInit || svc.thumbTrackedBytes != 300 || svc.thumbWritesSince != 0 {
		t.Fatalf("unexpected state after init write: init=%v bytes=%d writes=%d",
			svc.thumbTrackedInit, svc.thumbTrackedBytes, svc.thumbWritesSince)
	}

	// Subsequent under-budget writes must NOT run a full ReadDir sweep (thumbWritesSince increments).
	p2 := writeTimed("t2.jpg", 300, 2*time.Second)
	p3 := writeTimed("t3.jpg", 300, 3*time.Second)
	if svc.thumbTrackedBytes != 900 || svc.thumbWritesSince != 2 {
		t.Fatalf("expected trackedBytes=900 writesSince=2 without full sweep, got bytes=%d writes=%d",
			svc.thumbTrackedBytes, svc.thumbWritesSince)
	}

	// Fourth write crosses 1000-byte budget (1200 > 1000) -> immediately triggers LRU eviction of oldest (t1.jpg)!
	p4 := writeTimed("t4.jpg", 300, 4*time.Second)
	if svc.thumbWritesSince != 0 || svc.thumbTrackedBytes != 900 {
		t.Fatalf("expected LRU sweep resetting writesSince=0 bytes=900, got bytes=%d writes=%d",
			svc.thumbTrackedBytes, svc.thumbWritesSince)
	}
	if _, err := os.Stat(p1); !os.IsNotExist(err) {
		t.Fatalf("expected oldest thumbnail t1.jpg to be evicted, stat err=%v", err)
	}
	for _, keep := range []string{p2, p3, p4} {
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("expected newer thumbnail %s preserved, err=%v", filepath.Base(keep), err)
		}
	}
}
