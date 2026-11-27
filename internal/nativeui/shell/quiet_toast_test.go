package shell

import (
	"bytes"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"

	"github.com/Lynrando/Mote/internal/nativeui/theme"
)

func TestQuietToastQueueConcurrencyAndFeedbackBridge(t *testing.T) {
	var changes atomic.Int64
	q := NewQuietToastQueue(func() {
		changes.Add(1)
	})

	// Empty message is ignored cleanly.
	if id := q.Push(QuietToastItem{Message: "   "}); id != "" {
		t.Fatalf("expected empty ID for blank message, got %q", id)
	}

	// Description falls back to Message when Message is empty.
	descID := q.Push(QuietToastItem{Description: "仅描述文案", Kind: QuietToastInfo})
	if descID == "" || q.Len() != 1 {
		t.Fatalf("expected description fallback toast queued, id=%q len=%d", descID, q.Len())
	}

	// In-place update when ID matches.
	sameID := q.Push(QuietToastItem{ID: descID, Message: "更新后的文案", Kind: QuietToastSuccess})
	if sameID != descID || q.Len() != 1 {
		t.Fatalf("expected in-place update without duplicate, id=%q len=%d", sameID, q.Len())
	}
	if got := q.Snapshot()[0].Message; got != "更新后的文案" {
		t.Fatalf("updated message = %q, want 更新后的文案", got)
	}

	// Feedback bridge conversion.
	fbID := q.PushFeedback(feedback.ToastProps{
		Title:       "删除成功",
		Type:        feedback.ToastSuccess,
		Action:      "撤销",
		Timeout:     3 * time.Second,
	})
	if fbID == "" || q.Len() != 2 {
		t.Fatalf("PushFeedback failed: id=%q len=%d", fbID, q.Len())
	}
	snap := q.Snapshot()
	if snap[1].Kind != QuietToastSuccess || snap[1].ActionLabel != "撤销" || snap[1].Duration != 3*time.Second {
		t.Fatalf("unexpected converted toast: %+v", snap[1])
	}

	// Dismiss and Clear.
	if !q.Dismiss(descID) || q.Dismiss("non-existent") {
		t.Fatalf("unexpected Dismiss result")
	}
	q.Clear()
	if q.Len() != 0 {
		t.Fatalf("expected empty queue after Clear, got %d", q.Len())
	}

	// Concurrent producer/consumer stress test under -race.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				id := q.Success(fmt.Sprintf("w%d-%d", worker, i))
				_ = q.Snapshot()
				_ = q.Len()
				if i%3 == 0 {
					q.Dismiss(id)
				}
			}
		}(g)
	}
	wg.Wait()
	if changes.Load() == 0 {
		t.Fatal("expected onChange callback to be invoked")
	}
}

func TestQuietToastHostCenteredTopRenderLightAndDark(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
		mode theme.ThemeMode
	}{
		{name: "light", dark: false, mode: theme.ThemeLight},
		{name: "dark", dark: true, mode: theme.ThemeDark},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := NewQuietToastQueue()
			q.Success("删除成功")

			tt := ui.NewTesterWith(func(c *ui.Context) {
				theme.Apply(c, tc.mode)
				pal := theme.PaletteOf(c)
				ui.Box(c).Fill().Background(pal.BgPaper)
				RenderQuietToastHost(c, pal, q)
			}, 900, 320, ui.TesterOptions{
				Dark:        tc.dark,
				Preferences: ui.Preferences{ReduceMotion: true},
			})

			tt.Frame()
			if !tt.HasText("删除成功") {
				t.Fatalf("[%s] expected toast message '删除成功' to render", tc.name)
			}

			rect, ok := tt.Find("删除成功")
			if !ok {
				t.Fatalf("[%s] Find('删除成功') failed", tc.name)
			}

			// Verify positioned at Top: 52 (below Quiet.md search bar) and horizontally centered in 900px viewport.
			if rect.Y < QuietToastTopOffset || rect.Y > QuietToastTopOffset+22 {
				t.Errorf("[%s] toast text Y=%v, expected within capsule at Top=%v", tc.name, rect.Y, QuietToastTopOffset)
			}
			centerX := rect.X + rect.W/2
			if math.Abs(float64(centerX-450)) > 28 {
				t.Errorf("[%s] toast text centerX=%v, expected centered near 450", tc.name, centerX)
			}

			// Validate rendered PNG output and capsule background color near the text.
			img := tt.Image()
			if img == nil {
				t.Fatalf("[%s] nil rendered image", tc.name)
			}
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err != nil {
				t.Fatalf("[%s] png.Encode failed: %v", tc.name, err)
			}
			if buf.Len() == 0 {
				t.Fatalf("[%s] empty PNG output", tc.name)
			}
			if dir := os.Getenv("SHELL_SHOTS_DIR"); dir != "" {
				_ = os.MkdirAll(dir, 0o755)
				_ = os.WriteFile(filepath.Join(dir, "quiet-toast-"+tc.name+".png"), buf.Bytes(), 0o644)
			}

			// Sample a pixel inside the capsule (just right of the text) and confirm it is tinted dark capsule, not raw paper.
			pal := theme.PaletteFor(tc.dark)
			sampleX := int(rect.X + rect.W + 5)
			sampleY := int(rect.Y + rect.H/2)
			gotPx := img.RGBAAt(sampleX, sampleY)
			if tc.dark {
				// #28282b over #1c1c1c at 92% alpha -> ~(39, 39, 42), clearly lighter than #1c1c1c (28).
				if gotPx.R <= pal.BgPaper.R+4 {
					t.Errorf("[%s] dark capsule pixel %+v too close to paper %+v", tc.name, gotPx, pal.BgPaper)
				}
			} else {
				// #1f2329 over #ffffff at 92% alpha -> dark frosted ink capsule ~(49, 53, 58), starkly distinct from #ffffff.
				if gotPx.R > 90 || gotPx.G > 95 || gotPx.B > 100 {
					t.Errorf("[%s] light mode Quiet capsule pixel %+v should be dark frosted ink", tc.name, gotPx)
				}
			}
		})
	}
}

func TestQuietToastAutoDismissAndFadeOut(t *testing.T) {
	q := NewQuietToastQueue()
	q.Success("已保存")

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.Apply(c, theme.ThemeDark)
		pal := theme.PaletteOf(c)
		ui.Box(c).Fill().Background(pal.BgPaper)
		QuietToastHost(c, pal, q)
	}, 720, 240, ui.TesterOptions{
		Dark:        true,
		Preferences: ui.Preferences{ReduceMotion: false},
	})

	// Initial frame stamps CreatedAt / ExpiresAt (2.6s).
	tt.Frame()
	// Advance past 160ms entrance animation.
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("已保存") || q.Len() != 1 {
		t.Fatal("expected toast visible at 200ms")
	}

	// Still visible at 2.2s (< 2.6s).
	tt.Advance(2000 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("已保存") || q.Len() != 1 {
		t.Fatal("expected toast still visible at 2.2s")
	}

	// Inside final 260ms fade window at 2.45s: still present, fading smoothly.
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("已保存") {
		t.Fatal("expected toast still fading at 2.45s")
	}

	// Past 2.6s auto-dismiss threshold: cleanly removed.
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if tt.HasText("已保存") || q.Len() != 0 {
		t.Fatalf("expected toast auto-dismissed after 2.6s, len=%d", q.Len())
	}
}

func TestQuietToastActionUndoAndPassThrough(t *testing.T) {
	q := NewQuietToastQueue()
	undone := false
	underneathClicked := false

	q.SuccessWithUndo("已移入回收站", func() {
		undone = true
		// Pushing a follow-up toast from OnAction must not deadlock.
		q.Info("已撤销删除")
	})

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.Apply(c, theme.ThemeDark)
		pal := theme.PaletteOf(c)
		ui.Box(c).Fill().Background(pal.BgPaper).Children(func() {
			// Button placed at top-left (same Y band as the centered toast overlay) to verify PassThrough.
			under := ui.ButtonBase(c.Key("underneath-btn")).
				Label("底层按钮").
				Absolute().
				Left(24).
				Top(QuietToastTopOffset).
				Size(100, 34).
				Background(pal.BgCard)
			under.Children(func() {
				ui.Text(c, "底层按钮").FontSize(12).TextColor(pal.Text)
			})
			if under.Clicked() {
				underneathClicked = true
			}
		})
		RenderQuietToastHost(c, pal, q)
	}, 900, 260, ui.TesterOptions{
		Dark:        true,
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	tt.Frame()
	if !tt.HasText("已移入回收站") || !tt.HasText("撤销") {
		t.Fatal("expected toast with '撤销' action button to render")
	}
	if dir := os.Getenv("SHELL_SHOTS_DIR"); dir != "" {
		if img := tt.Image(); img != nil {
			var buf bytes.Buffer
			if png.Encode(&buf, img) == nil {
				_ = os.MkdirAll(dir, 0o755)
				_ = os.WriteFile(filepath.Join(dir, "quiet-toast-undo-dark.png"), buf.Bytes(), 0o644)
			}
		}
	}

	// 1. Click button underneath the overlay's empty side band -> must pass through!
	underBtn, ok := tt.AccessByRole(ui.RoleButton, "底层按钮")
	if !ok {
		t.Fatal("could not find underneath button")
	}
	tt.ClickAt(underBtn.Bounds.X+underBtn.Bounds.W/2, underBtn.Bounds.Y+underBtn.Bounds.H/2)
	tt.Frame()
	if !underneathClicked {
		t.Fatal("expected click outside capsule to pass through overlay to workspace beneath")
	}

	// 2. Click the '撤销' button inside the toast capsule -> invokes OnAction, dismisses original, queues follow-up!
	undoBtn, ok := tt.AccessByRole(ui.RoleButton, "撤销")
	if !ok {
		t.Fatal("could not find '撤销' action button")
	}
	tt.ClickAt(undoBtn.Bounds.X+undoBtn.Bounds.W/2, undoBtn.Bounds.Y+undoBtn.Bounds.H/2)
	tt.Frame()

	if !undone {
		t.Fatal("expected OnAction undo callback to fire")
	}
	if tt.HasText("已移入回收站") {
		t.Fatal("expected original toast dismissed after clicking action button")
	}
	if !tt.HasText("已撤销删除") {
		t.Fatal("expected follow-up toast pushed from OnAction to render cleanly")
	}
}

func TestQuietToastVariantsAndMaxVisibleCap(t *testing.T) {
	q := NewQuietToastQueue()
	q.Info("第一条信息")
	q.Warning("第二条警告")
	q.Error("第三条错误")
	q.Success("第四条成功")

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.Apply(c, theme.ThemeDark)
		pal := theme.PaletteOf(c)
		ui.Box(c).Fill().Background(pal.BgPaper)
		RenderQuietToastHost(c, pal, q)
	}, 900, 320, ui.TesterOptions{
		Dark:        true,
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	tt.Frame()
	// Newest 3 should be visible; oldest 1 capped out to keep the canvas quiet.
	if tt.HasText("第一条信息") {
		t.Error("expected oldest toast beyond QuietToastMaxVisible (3) to be hidden")
	}
	for _, msg := range []string{"第二条警告", "第三条错误", "第四条成功"} {
		if !tt.HasText(msg) {
			t.Errorf("expected %q to be visible", msg)
		}
	}
}

func TestQuietToastHostSidebarOffsetCenteringAndPassThrough(t *testing.T) {
	q := NewQuietToastQueue()
	q.Success("删除成功")
	sidebarClicked := false
	const sidebarOffset float32 = 244

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.Apply(c, theme.ThemeDark)
		pal := theme.PaletteOf(c)
		ui.Box(c).Fill().Background(pal.BgPaper).Children(func() {
			sbBtn := ui.ButtonBase(c.Key("sb-under-btn")).
				Label("侧栏按钮").
				Absolute().
				Left(24).
				Top(QuietToastTopOffset).
				Size(100, 34).
				Background(pal.BgSidebar)
			sbBtn.Children(func() {
				ui.Text(c, "侧栏按钮").FontSize(12).TextColor(pal.Text)
			})
			if sbBtn.Clicked() {
				sidebarClicked = true
			}
		})
		QuietToastHost(c, pal, q, sidebarOffset)
	}, 1200, 260, ui.TesterOptions{
		Dark:        true,
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	tt.Frame()
	rect, ok := tt.Find("删除成功")
	if !ok {
		t.Fatal("Find('删除成功') failed")
	}
	// Content pane spans [244..1200] -> center = 722.
	wantCenterX := float64(sidebarOffset) + float64(1200-sidebarOffset)/2
	gotCenterX := float64(rect.X + rect.W/2)
	if math.Abs(gotCenterX-wantCenterX) > 28 {
		t.Errorf("offset toast centerX=%.1f, want near %.1f", gotCenterX, wantCenterX)
	}

	// Clicking sidebar area to the left of the offset host passes through cleanly.
	sbNode, ok := tt.AccessByRole(ui.RoleButton, "侧栏按钮")
	if !ok {
		t.Fatal("could not find sidebar button")
	}
	tt.ClickAt(sbNode.Bounds.X+sbNode.Bounds.W/2, sbNode.Bounds.Y+sbNode.Bounds.H/2)
	tt.Frame()
	if !sidebarClicked {
		t.Fatal("expected sidebar click to remain interactive when QuietToastHost uses leftOffset")
	}
}
