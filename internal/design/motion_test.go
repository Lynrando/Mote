package design

import (
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

func settleDesignMotion(tt *ui.Tester, maxWait time.Duration) {
	const step = 16 * time.Millisecond
	for elapsed := time.Duration(0); elapsed < maxWait; elapsed += step {
		if !tt.FramePending() {
			return
		}
		tt.Advance(step)
		tt.Frame()
	}
}

func TestScrimEnterAndExitBothAnimate(t *testing.T) {
	open := false
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ui.Box(c).Fill().Background(ColorBackground()).Children(func() {
				ui.Text(c, "Base Content")
			})
			if open {
				Scrim(c, "test-dialog-scrim", func() { open = false }, func(c *ui.Context) {
					ui.Column(c).Key("test-dialog-card").Width(320).Padding(16).Background(ColorPopover()).Children(func() {
						ui.Text(c, "Dialog Body")
					})
				})
			}
		})
	}, 800, 600, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: false},
	})

	tt.Frame()
	settleDesignMotion(tt, 300*time.Millisecond)
	if tt.FramePending() {
		t.Fatalf("expected idle at rest before opening scrim")
	}

	// Open -> both backdrop and dialog card animate in (direct overlay children).
	open = true
	tt.Frame()
	tt.Advance(32 * time.Millisecond)
	tt.Frame()
	if !tt.FramePending() {
		t.Fatalf("expected Scrim enter transition in flight at t=32ms")
	}
	settleDesignMotion(tt, 500*time.Millisecond)
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle after Scrim enter settles")
	}

	// Close -> exit ghosts fade out smoothly and settle cleanly to 0 FPS.
	open = false
	tt.Frame()
	tt.Advance(24 * time.Millisecond)
	tt.Frame()
	if !tt.FramePending() {
		t.Fatalf("expected Scrim exit transition in flight at t=24ms")
	}
	settleDesignMotion(tt, 500*time.Millisecond)
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle after Scrim exit settles")
	}
}

func TestDisclosureCloseLatchesHeightWithoutZeroSnap(t *testing.T) {
	open := true
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ui.Column(c).FillWidth().Padding(16).Children(func() {
				ui.Text(c, "Header")
				Disclosure(c, "test-disc", open, func() {
					// Simulate caller clearing children immediately on close (e.g. error text cleared).
					if open {
						ui.Box(c).FillWidth().Height(80).Children(func() {
							ui.Text(c, "Expanded Body")
						})
					}
				})
				ui.Text(c, "Footer Sibling")
			})
		})
	}, 600, 400, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: false},
	})

	tt.Frame()
	settleDesignMotion(tt, 400*time.Millisecond)
	footerOpen, ok := tt.Find("Footer Sibling")
	if !ok {
		t.Fatalf("expected Footer Sibling visible while open")
	}

	// Close disclosure: on Frame 0 and at t=40ms, footer MUST NOT snap instantly to closed Y!
	open = false
	tt.Frame()
	footerF0, _ := tt.Find("Footer Sibling")
	tt.Advance(40 * time.Millisecond)
	tt.Frame()
	footerMid, _ := tt.Find("Footer Sibling")
	settleDesignMotion(tt, 500*time.Millisecond)
	footerClosed, _ := tt.Find("Footer Sibling")

	if footerOpen.Y-footerClosed.Y < 60 {
		t.Fatalf("expected ~80pt disclosure travel, got open=%.1f closed=%.1f", footerOpen.Y, footerClosed.Y)
	}
	if footerF0.Y <= footerClosed.Y+20 {
		t.Fatalf("disclosure snapped immediately to closed height on Frame 0 (open=%.1f f0=%.1f closed=%.1f)", footerOpen.Y, footerF0.Y, footerClosed.Y)
	}
	if !(footerOpen.Y > footerMid.Y && footerMid.Y > footerClosed.Y) {
		t.Fatalf("expected smooth monotonic glide on close (open=%.1f mid=%.1f closed=%.1f)", footerOpen.Y, footerMid.Y, footerClosed.Y)
	}
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle after Disclosure close settles")
	}
}

func TestTooltipBelowAttachesBelowAnchor(t *testing.T) {
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ui.Box(c).Fill().Padding(56, 40, 0, 40).Children(func() {
			btn := ui.ButtonBase(c.Key("top-btn")).
				Label("Search trigger").
				Size(180, 30).
				Children(func() {
					ui.Text(c, "Search trigger")
				})
			TooltipBelow(c, btn, "Quick search (⌘K)")
		})
	}, 400, 260, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	anchorRect, ok := tt.Find("Search trigger")
	if !ok {
		t.Fatalf("expected Search trigger button")
	}
	tt.Move(anchorRect.X+anchorRect.W/2, anchorRect.Y+anchorRect.H/2)
	tt.Frame()
	tt.Advance(700 * time.Millisecond)
	tt.Frame()

	tipRect, ok := tt.Find("Quick search (⌘K)")
	if !ok {
		t.Fatalf("expected TooltipBelow text visible after hover delay; texts=%v", tt.Texts())
	}
	if tipRect.Y < anchorRect.Y+anchorRect.H {
		t.Fatalf("expected tooltip below anchor (tip.Y=%.1f >= anchor bottom %.1f)", tipRect.Y, anchorRect.Y+anchorRect.H)
	}
}
