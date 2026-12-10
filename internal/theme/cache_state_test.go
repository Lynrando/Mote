package theme

import (
	"math"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

func totalCacheEntries[K comparable](c *shardedColorCache[K]) int {
	total := 0
	for i := range c.shards {
		s := &c.shards[i]
		s.mu.RLock()
		total += len(s.m)
		s.mu.RUnlock()
	}
	return total
}

func resetInternalState() {
	SetDark(false)
	SetFullscreen(false)
	SetOpaqueWindow(false)
	SetNativeHeaderSupported(false)
	SetSurface(SurfaceGlass)
	SetUIFontScale("")
	SetUIFamily("")
}

func TestSetHelpersIdempotencyNoSnapshotChurn(t *testing.T) {
	resetInternalState()
	defer resetInternalState()

	// Configure non-default state first.
	if !SetDark(true) {
		t.Fatal("SetDark(true) should return changed=true")
	}
	if !SetFullscreen(true) {
		t.Fatal("SetFullscreen(true) should return changed=true")
	}
	SetOpaqueWindow(true)
	SetNativeHeaderSupported(true)
	if SetSurface("minimal") {
		t.Fatal("SetSurface(minimal) must be a no-op since Apple Liquid Glass is the sole surface")
	}
	if Surface() != SurfaceGlass || !IsGlassSurface() || IsMinimalSurface() {
		t.Fatalf("expected locked SurfaceGlass, got %q", Surface())
	}
	SetUIFontScale("small")
	SetUIFamily("Inter")

	snap := currentState.Load()

	// Repeating every Set* with equal (including unnormalized/padded) values must
	// early-return without publishing a new snapshot.
	if SetDark(true) {
		t.Error("repeat SetDark(true) returned changed=true")
	}
	if SetFullscreen(true) {
		t.Error("repeat SetFullscreen(true) returned changed=true")
	}
	SetOpaqueWindow(true)
	SetNativeHeaderSupported(true)
	if SetSurface(SurfaceGlass) {
		t.Error("repeat SetSurface(SurfaceGlass) returned changed=true")
	}
	if SetSurface(" MINIMAL ") {
		t.Error("repeat SetSurface(' MINIMAL ') returned changed=true")
	}
	SetUIFontScale("small")
	SetUIFontScale("  small  ")
	SetUIFamily("Inter")
	SetUIFamily("  Inter ")

	if got := currentState.Load(); got != snap {
		t.Fatalf("idempotent Set* calls replaced snapshot pointer: got %p, want %p", got, snap)
	}

	// SetDark inside WithDark updates base darkMode while keeping override effective until exit.
	WithDark(false, func() {
		if Dark() {
			t.Fatal("expected Dark()=false inside WithDark(false)")
		}
		if !SetDark(false) {
			t.Error("SetDark(false) should report changed=true from true")
		}
		if !SetDark(true) {
			t.Error("SetDark(true) should report changed=true from false")
		}
		if Dark() {
			t.Fatal("WithDark(false) override should remain active after SetDark(true)")
		}
	})
	if !Dark() {
		t.Fatal("expected Dark()=true after exiting WithDark(false)")
	}
}

func TestColorCacheAccuracyAndBounds(t *testing.T) {
	resetInternalState()
	defer resetInternalState()

	colors := []ui.Color{
		ui.RGB(0, 0, 0),
		ui.RGB(255, 255, 255),
		ui.RGB(0x14, 0x35, 0x6a),
		ui.RGB(0x3a, 0x85, 0xf7),
		ui.RGB(0xff, 0xf0, 0x85),
		ui.RGBA(100, 120, 150, 0.35),
		ui.RGBA(0xcb, 0x04, 0x24, 0.72),
		ui.RGBA(0x00, 0x86, 0x58, 0.50),
	}
	bgs := []ui.Color{
		ui.RGB(0x1c, 0x1c, 0x1c),
		ui.RGB(0x26, 0x26, 0x26),
		ui.RGB(0xf5, 0xf5, 0xf5),
	}
	contrasts := []float32{
		1.0,
		3.0,
		4.5,
		math.Nextafter32(4.5, 5.0),
		7.0,
		float32(math.Copysign(0, -1)),
		0,
		float32(math.NaN()),
	}

	// Light mode: Adapt and Lift return input unchanged.
	for _, c := range colors {
		if got := Adapt(c); got != c {
			t.Fatalf("light Adapt(%v) = %v, want %v", c, got, c)
		}
		if got := Lift(c, 4.5); got != c {
			t.Fatalf("light Lift(%v, 4.5) = %v, want %v", c, got, c)
		}
	}

	// Dark mode: Adapt and Lift match uncached math bit-for-bit on miss and hit.
	WithDark(true, func() {
		for _, c := range colors {
			wantAdapt := ToDark(c)
			if got1, got2 := Adapt(c), Adapt(c); got1 != wantAdapt || got2 != wantAdapt {
				t.Fatalf("Adapt(%v) = (%v, %v), want %v", c, got1, got2, wantAdapt)
			}
			for _, mc := range contrasts {
				wantLift := computeLift(c, mc)
				got1 := Lift(c, mc)
				got2 := Lift(c, mc)
				if got1 != wantLift || got2 != wantLift {
					t.Fatalf("Lift(%v, %v) = (%v, %v), want %v", c, mc, got1, got2, wantLift)
				}
			}
		}
	})

	// LiftOn and UnderWhite match uncached math bit-for-bit on miss and hit.
	for _, fg := range colors {
		for _, bg := range bgs {
			for _, mc := range contrasts {
				want := computeLiftOn(fg, bg, mc)
				got1 := LiftOn(fg, bg, mc)
				got2 := LiftOn(fg, bg, mc)
				if got1 != want || got2 != want {
					t.Fatalf("LiftOn(%v, %v, %v) = (%v, %v), want %v", fg, bg, mc, got1, got2, want)
				}
			}
		}
		for _, mc := range contrasts {
			want := computeUnderWhite(fg, mc)
			got1 := UnderWhite(fg, mc)
			got2 := UnderWhite(fg, mc)
			if got1 != want || got2 != want {
				t.Fatalf("UnderWhite(%v, %v) = (%v, %v), want %v", fg, mc, got1, got2, want)
			}
		}
	}

	// Verify bounded cache size resets cleanly above 4096 entries.
	const maxEntries = colorCacheShards * colorCacheMaxPerShard
	WithDark(true, func() {
		for i := 0; i < maxEntries+1024; i++ {
			c := ui.Color{
				R: uint8(i & 0xff),
				G: uint8((i >> 8) & 0xff),
				B: uint8((i * 7) & 0xff),
				A: 255,
			}
			if got, want := Adapt(c), ToDark(c); got != want {
				t.Fatalf("Adapt(%v) post-pressure = %v, want %v", c, got, want)
			}
			if got, want := Lift(c, 4.5), computeLift(c, 4.5); got != want {
				t.Fatalf("Lift(%v, 4.5) post-pressure = %v, want %v", c, got, want)
			}
			if got, want := UnderWhite(c, 4.5), computeUnderWhite(c, 4.5); got != want {
				t.Fatalf("UnderWhite(%v, 4.5) post-pressure = %v, want %v", c, got, want)
			}
			bg := ui.RGB(0x26, 0x26, 0x26)
			if got, want := LiftOn(c, bg, 4.5), computeLiftOn(c, bg, 4.5); got != want {
				t.Fatalf("LiftOn(%v, bg, 4.5) post-pressure = %v, want %v", c, got, want)
			}
		}
	})
	if n := totalCacheEntries(&adaptCache); n > maxEntries {
		t.Errorf("adaptCache entries = %d, want <= %d", n, maxEntries)
	}
	if n := totalCacheEntries(&liftCache); n > maxEntries {
		t.Errorf("liftCache entries = %d, want <= %d", n, maxEntries)
	}
	if n := totalCacheEntries(&liftOnCache); n > maxEntries {
		t.Errorf("liftOnCache entries = %d, want <= %d", n, maxEntries)
	}
	if n := totalCacheEntries(&underWhiteCache); n > maxEntries {
		t.Errorf("underWhiteCache entries = %d, want <= %d", n, maxEntries)
	}
}

func TestConcurrentStateAndColorCaches(t *testing.T) {
	resetInternalState()
	defer resetInternalState()

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				if id == 0 {
					SetDark(i%2 == 0)
					SetFullscreen(i%3 == 0)
					SetOpaqueWindow(i%5 == 0)
					SetNativeHeaderSupported(i%7 == 0)
					if i%2 == 0 {
						SetSurface(SurfaceGlass)
						SetUIFontScale("small")
						SetUIFamily("Inter")
					} else {
						SetSurface("minimal")
						SetUIFontScale("")
						SetUIFamily("")
					}
					continue
				}
				_ = Dark()
				_ = Fullscreen()
				_ = OpaqueWindow()
				_ = NativeHeaderSupported()
				_ = Surface()
				_ = UIFont()
				_ = UIFamily()
				c := ui.Color{R: uint8(id * 29), G: uint8(i), B: uint8(i * 3), A: 255}
				_ = Adapt(c)
				_ = Lift(c, 4.5)
				_ = LiftOn(c, ui.RGB(0x26, 0x26, 0x26), 4.5)
				_ = UnderWhite(c, 4.5)
			}
		}(g)
	}
	wg.Wait()
}
