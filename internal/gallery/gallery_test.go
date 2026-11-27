package gallery

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func hasNonUniformPixels(img *image.RGBA) bool {
	if img == nil {
		return false
	}
	b := img.Bounds()
	if b.Empty() {
		return false
	}
	r0, g0, b0 := img.Pix[0], img.Pix[1], img.Pix[2]
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			off := img.PixOffset(x, y)
			if img.Pix[off] != r0 || img.Pix[off+1] != g0 || img.Pix[off+2] != b0 {
				return true
			}
		}
	}
	return false
}

func TestPageMetadataAndWindowOptions(t *testing.T) {
	if got := PageCount(); got != 10 {
		t.Fatalf("PageCount() = %d, want 10", got)
	}
	names := PageNames()
	if len(names) != 10 {
		t.Fatalf("len(PageNames()) = %d, want 10", len(names))
	}
	seen := make(map[string]bool, len(names))
	for i, n := range names {
		if strings.TrimSpace(n) == "" {
			t.Errorf("page %d has empty name", i)
		}
		if seen[n] {
			t.Errorf("duplicate page name %q", n)
		}
		seen[n] = true
	}

	opts := BuildWindowOptions(nil)
	if opts.Title != "Mote 组件库" {
		t.Errorf("Title = %q, want %q", opts.Title, "Mote 组件库")
	}
	if opts.Width != 1360 || opts.Height != 900 {
		t.Errorf("size = %dx%d, want 1360x900", opts.Width, opts.Height)
	}
	if opts.MinWidth != 720 || opts.MinHeight != 480 {
		t.Errorf("minSize = %dx%d, want 720x480", opts.MinWidth, opts.MinHeight)
	}
	if opts.TitleBarStyle != mygo.TitleBarHidden {
		t.Errorf("TitleBarStyle = %v, want TitleBarHidden", opts.TitleBarStyle)
	}
	if opts.TrafficLightPosition == nil {
		t.Error("TrafficLightPosition is nil")
	}
	if !strings.HasPrefix(opts.BackgroundColor, "light-dark(#") {
		t.Errorf("BackgroundColor = %q, want light-dark(#..., #...)", opts.BackgroundColor)
	}
}

func TestWanted(t *testing.T) {
	t.Setenv("MOTE_COMPONENTS", "")
	if Wanted(nil) {
		t.Error("Wanted(nil) = true, want false")
	}
	if Wanted([]string{"serve", "--addr", "127.0.0.1:5230"}) {
		t.Error("Wanted(serve) = true, want false")
	}
	if !Wanted([]string{"--components"}) {
		t.Error("Wanted([--components]) = false, want true")
	}
	if !Wanted([]string{"--foo", "--components", "--bar"}) {
		t.Error("Wanted with --components in middle = false, want true")
	}

	t.Setenv("MOTE_COMPONENTS", "1")
	if !Wanted(nil) {
		t.Error("Wanted with MOTE_COMPONENTS=1 = false, want true")
	}
	t.Setenv("MOTE_COMPONENTS", "true")
	if !Wanted(nil) {
		t.Error("Wanted with MOTE_COMPONENTS=true = false, want true")
	}
	t.Setenv("MOTE_COMPONENTS", "0")
	if Wanted(nil) {
		t.Error("Wanted with MOTE_COMPONENTS=0 = true, want false")
	}
}

func TestAllPagesRenderInAllLookModes(t *testing.T) {
	g := New()
	tt := ui.NewTester(g.View, 1440, 900)

	modes := []struct {
		name string
		mode LookMode
	}{
		{"Light", LookLight},
		{"Dark", LookDark},
		{"Pair", LookPair},
	}

	names := PageNames()
	for _, m := range modes {
		g.SetMode(m.mode)
		for i, pageName := range names {
			g.SetPage(i)
			tt.Frame()

			texts := tt.Texts()
			if len(texts) == 0 {
				t.Fatalf("mode=%s page=%d (%s): empty texts", m.name, i, pageName)
			}
			if !tt.HasText(pageName) {
				t.Errorf("mode=%s page=%d: missing page title %q", m.name, i, pageName)
			}
			if !tt.HasText("组件库") {
				t.Errorf("mode=%s page=%d: missing header title 组件库", m.name, i)
			}

			img := tt.Image()
			if !hasNonUniformPixels(img) {
				t.Errorf("mode=%s page=%d (%s): rendered uniform/blank frame", m.name, i, pageName)
			}

			if m.mode == LookPair {
				// Verify side-by-side light (left) vs dark (right) column backgrounds differ.
				if !tt.HasText("浅色") || !tt.HasText("深色") {
					t.Errorf("pair mode page=%d (%s): missing 浅色/深色 headers", i, pageName)
				}
				// Sample lower background area inside the left (light) and right (dark) pair columns.
				// Sidebar is 200px wide, content spans x=[200..1440], midpoint x=820.
				// Sample near bottom margin (y=880) in each half: x=224 (light) vs x=1416 (dark).
				lo := img.PixOffset(224, 880)
				ro := img.PixOffset(1416, 880)
				if img.Pix[lo] <= img.Pix[ro] {
					t.Errorf("pair mode page=%d (%s): expected light column brighter than dark column (light R=%d, dark R=%d)",
						i, pageName, img.Pix[lo], img.Pix[ro])
				}
			}
		}
	}
}

func TestLiveNavigationAndModeToggle(t *testing.T) {
	g := New()
	tt := ui.NewTester(g.View, 1440, 900)

	if g.Page() != 0 || g.Mode() != LookLight {
		t.Fatalf("initial state: page=%d mode=%v, want 0 and LookLight", g.Page(), g.Mode())
	}

	// Switch look modes via header segmented control.
	if err := tt.Click("深色"); err != nil {
		t.Fatalf("click 深色: %v", err)
	}
	if g.Mode() != LookDark {
		t.Errorf("mode after clicking 深色 = %v, want LookDark", g.Mode())
	}

	if err := tt.Click("浅深对照"); err != nil {
		t.Fatalf("click 浅深对照: %v", err)
	}
	if g.Mode() != LookPair {
		t.Errorf("mode after clicking 浅深对照 = %v, want LookPair", g.Mode())
	}

	if err := tt.Click("浅色"); err != nil {
		t.Fatalf("click 浅色: %v", err)
	}
	if g.Mode() != LookLight {
		t.Errorf("mode after clicking 浅色 = %v, want LookLight", g.Mode())
	}

	// Switch pages via sidebar navigation buttons.
	for i, name := range PageNames() {
		if i == 0 {
			continue
		}
		if err := tt.Click(name); err != nil {
			t.Fatalf("click sidebar page %q: %v", name, err)
		}
		if g.Page() != i {
			t.Errorf("page after clicking %q = %d, want %d", name, g.Page(), i)
		}
	}

	// Clamp safety for out-of-range SetPage calls.
	g.SetPage(-5)
	if g.Page() != 0 {
		t.Errorf("SetPage(-5) -> %d, want 0", g.Page())
	}
	g.SetPage(999)
	if g.Page() != PageCount()-1 {
		t.Errorf("SetPage(999) -> %d, want %d", g.Page(), PageCount()-1)
	}
}

func TestLiveButtonAndInputInteractions(t *testing.T) {
	g := New()
	tt := ui.NewTester(g.View, 1440, 900)

	// Page 0: clicking button increments clicks and displays transient feedback notice.
	if err := tt.Click("确定"); err != nil {
		t.Fatalf("click 确定: %v", err)
	}
	if g.Clicks() != 1 {
		t.Errorf("clicks = %d, want 1", g.Clicks())
	}
	if !tt.HasText("点了 1 次") {
		t.Errorf("header click counter did not update; texts=%v", tt.Texts())
	}
	if !tt.HasText("点了「确定」") {
		t.Errorf("transient feedback notice missing")
	}
	// Notice expires cleanly after noticeLife without timers/goroutines.
	tt.Advance(noticeLife + 100*time.Millisecond)
	if tt.HasText("点了「确定」") {
		t.Errorf("transient feedback notice did not expire")
	}

	// Page 1: typing into Field updates live rune count, Select picks an option.
	g.SetPage(1)
	tt.Frame()
	if r, ok := tt.Find("请输入标题"); ok {
		tt.ClickAt(r.X+12, r.Y+r.H/2)
		tt.Type("Mote")
	} else {
		t.Fatal("input placeholder 请输入标题 not found")
	}
	if g.inputTitle != "Mote" {
		t.Errorf("inputTitle = %q, want %q", g.inputTitle, "Mote")
	}
	if !tt.HasText("Field（4 个字）") {
		t.Errorf("expected updated char counter Field（4 个字）")
	}

	// Open Select dropdown and choose "数字".
	if r, ok := tt.Find("单选"); ok {
		tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	} else {
		t.Fatal("Select trigger 单选 not found")
	}
	if g.OpenDropdown() == "" {
		t.Fatal("Select dropdown did not open")
	}
	if err := tt.Click("数字"); err != nil {
		t.Fatalf("click 数字 option: %v", err)
	}
	if g.OpenDropdown() != "" {
		t.Errorf("Select dropdown stayed open after picking option: %q", g.OpenDropdown())
	}
	if g.at("type") != 3 {
		t.Errorf("selected field type index = %d, want 3 (数字)", g.at("type"))
	}
}

func TestLiveControlsAndBadgesInteractions(t *testing.T) {
	g := New()
	tt := ui.NewTester(g.View, 1440, 900)

	// Page 2: Checkbox, Radio, Switch, Segmented, Swatch, Slider.
	g.SetPage(2)
	tt.Frame()

	if g.is("chk:0") {
		t.Fatal("expected chk:0 initially false")
	}
	if err := tt.Click("复选框 1"); err != nil {
		t.Fatalf("click 复选框 1: %v", err)
	}
	if !g.is("chk:0") {
		t.Error("chk:0 did not toggle true")
	}

	if err := tt.Click("所有内容"); err != nil {
		t.Fatalf("click 所有内容 radio: %v", err)
	}
	if g.at("radio") != 1 {
		t.Errorf("radio = %d, want 1", g.at("radio"))
	}

	if err := tt.Click("开关 1"); err != nil {
		t.Fatalf("click 开关 1: %v", err)
	}
	if !g.is("sw:0") {
		t.Error("sw:0 did not toggle true")
	}
	// Advance Switch 150ms slide animation cleanly.
	tt.Advance(80 * time.Millisecond)
	tt.Advance(100 * time.Millisecond)

	if err := tt.Click("Z → A"); err != nil {
		t.Fatalf("click Z → A segment: %v", err)
	}
	if g.at("seg:0") != 1 {
		t.Errorf("seg:0 = %d, want 1", g.at("seg:0"))
	}

	if err := tt.Click("色块 红"); err != nil {
		t.Fatalf("click 色块 红 swatch: %v", err)
	}
	if g.at("swatch") != 4 {
		t.Errorf("swatch = %d, want 4", g.at("swatch"))
	}

	if info, ok := tt.Access("实时滑块"); ok {
		r := info.Bounds
		tt.ClickAt(r.X+r.W*0.25, r.Y+r.H/2)
	} else {
		t.Fatal("实时滑块 not found in accessibility tree")
	}
	if g.sliderVal >= 0.45 {
		t.Errorf("sliderVal after clicking 25%% = %v, want < 0.45", g.sliderVal)
	}

	// Page 3: Closable badges remove and restore.
	g.SetPage(3)
	tt.Frame()
	for _, lbl := range filterChipLabels {
		if err := tt.Click(lbl); err != nil {
			t.Fatalf("click closable badge %q: %v", lbl, err)
		}
	}
	if len(g.chips) != 0 {
		t.Errorf("len(chips) = %d, want 0", len(g.chips))
	}
	if err := tt.Click("恢复"); err != nil {
		t.Fatalf("click 恢复: %v", err)
	}
	if len(g.chips) != 3 {
		t.Errorf("len(chips) after restore = %d, want 3", len(g.chips))
	}
}

func TestLiveMenuBackdropDialogToasterAndEscPriority(t *testing.T) {
	g := New()
	tt := ui.NewTester(g.View, 1440, 900)

	// Page 4: open dropdown menu, verify click-outside backdrop closes it, and Esc closes it.
	g.SetPage(4)
	tt.Frame()

	if err := tt.Click("文档菜单"); err != nil {
		t.Fatalf("click 文档菜单: %v", err)
	}
	if g.OpenDropdown() == "" {
		t.Fatal("dropdown did not open")
	}
	if !tt.HasText("查找和替换") {
		t.Error("dropdown menu item 查找和替换 missing")
	}
	// Click outside in bottom-right corner hits backdrop and closes dropdown.
	tt.ClickAt(1400, 880)
	if g.OpenDropdown() != "" {
		t.Errorf("backdrop click did not close dropdown: %q", g.OpenDropdown())
	}

	// Re-open dropdown and close with Esc.
	if err := tt.Click("文档菜单"); err != nil {
		t.Fatalf("re-click 文档菜单: %v", err)
	}
	if g.OpenDropdown() == "" {
		t.Fatal("dropdown did not reopen")
	}
	tt.Key(0, ui.KeyEscape)
	if g.OpenDropdown() != "" {
		t.Errorf("Esc did not close open dropdown: %q", g.OpenDropdown())
	}

	// Page 7: push 3 stacked toasts onto live Toaster.
	g.SetPage(7)
	tt.Frame()
	if err := tt.Click("连出三条（堆叠）"); err != nil {
		t.Fatalf("click 连出三条（堆叠）: %v", err)
	}
	if g.Toaster().Count() != 3 {
		t.Fatalf("toaster count = %d, want 3", g.Toaster().Count())
	}
	if !tt.HasText("已删除「周报」") {
		t.Error("front toast title missing from rendered output")
	}

	// Page 5: open modal AlertDialog while 3 toasts are active.
	g.SetPage(5)
	tt.Frame()
	if err := tt.Click("删除文档…"); err != nil {
		t.Fatalf("click 删除文档…: %v", err)
	}
	if g.OpenDialog() != "delete" {
		t.Fatalf("openDialog = %q, want delete", g.OpenDialog())
	}

	// Global Esc priority: dismisses front toast FIRST without closing the open dialog!
	tt.Key(0, ui.KeyEscape)
	if g.OpenDialog() != "delete" {
		t.Errorf("Esc closed dialog before dismissing front toast")
	}
	tt.Advance(design.ToastFade + 50*time.Millisecond)
	if g.Toaster().Count() != 2 {
		t.Errorf("toaster count after 1st Esc = %d, want 2", g.Toaster().Count())
	}

	// Dismiss remaining 2 toasts via Esc.
	tt.Key(0, ui.KeyEscape)
	tt.Advance(design.ToastFade + 50*time.Millisecond)
	tt.Key(0, ui.KeyEscape)
	tt.Advance(design.ToastFade + 50*time.Millisecond)
	if g.Toaster().Count() != 0 {
		t.Fatalf("toaster count after 3 Esc = %d, want 0", g.Toaster().Count())
	}
	if g.OpenDialog() != "delete" {
		t.Errorf("dialog should still be open until all toasts are dismissed")
	}

	// Next Esc closes the open dialog!
	tt.Key(0, ui.KeyEscape)
	if g.OpenDialog() != "" {
		t.Errorf("Esc did not close dialog once toaster was empty: %q", g.OpenDialog())
	}

	// Open rename dialog and verify Scrim outside click closes it.
	if err := tt.Click("重命名…"); err != nil {
		t.Fatalf("click 重命名…: %v", err)
	}
	if g.OpenDialog() != "rename" {
		t.Fatalf("openDialog = %q, want rename", g.OpenDialog())
	}
	tt.ClickAt(10, 10)
	if g.OpenDialog() != "" {
		t.Errorf("Scrim click did not close rename dialog: %q", g.OpenDialog())
	}
}

func TestLiveToolbarAndBlockHandleInteractions(t *testing.T) {
	g := New()
	tt := ui.NewTester(g.View, 1440, 900)

	g.SetPage(8)
	tt.Frame()

	// Toggle italic mark in live floating toolbar.
	if g.is("tbm:1") {
		t.Fatal("expected italic toggle initially false")
	}
	if err := tt.Click("斜体"); err != nil {
		t.Fatalf("click 斜体 toggle: %v", err)
	}
	if !g.is("tbm:1") {
		t.Error("italic toggle did not flip true")
	}

	// Open turn-into overlay inside toolbar and select "一级标题".
	if err := tt.Click("转换块类型"); err != nil {
		t.Fatalf("click 转换块类型: %v", err)
	}
	if !g.is("tb:turn") {
		t.Fatal("toolbar turn-into menu did not open")
	}
	if err := tt.Click("一级标题"); err != nil {
		t.Fatalf("click 一级标题: %v", err)
	}
	if g.is("tb:turn") || g.at("tb:block") != 1 {
		t.Errorf("after picking 一级标题: turn=%v block=%d, want false and 1", g.is("tb:turn"), g.at("tb:block"))
	}

	// Toggle BlockHandle open state.
	if err := tt.Click("块手柄"); err != nil {
		t.Fatalf("click 块手柄: %v", err)
	}
	if !g.is("hdl:0") {
		t.Error("block handle did not toggle open")
	}
}

func TestHeaderLookSegmentedNoTruncationAndDarkCardTrack(t *testing.T) {
	g := New()
	tt := ui.NewTester(g.View, 1440, 900)

	// P1 regression: header auto-width LookMode Segmented must size "浅深对照" naturally
	// (substantially wider than "浅色" and "深色") so it never clips to "浅...".
	lightSeg, okL := tt.Access("浅色")
	darkSeg, okD := tt.Access("深色")
	pairSeg, okP := tt.Access("浅深对照")
	if !okL || !okD || !okP {
		t.Fatalf("header look segments missing: light=%v dark=%v pair=%v", okL, okD, okP)
	}
	if pairSeg.Bounds.W <= lightSeg.Bounds.W+10 {
		t.Errorf("header 浅深对照 width (%.1f) should be substantially wider than 浅色 (%.1f)",
			pairSeg.Bounds.W, lightSeg.Bounds.W)
	}
	if pairSeg.Bounds.W <= darkSeg.Bounds.W+10 {
		t.Errorf("header 浅深对照 width (%.1f) should be substantially wider than 深色 (%.1f)",
			pairSeg.Bounds.W, darkSeg.Bounds.W)
	}

	// Page 4 Popover.Padded: FillWidth Segmented ("列表" | "卡片") shares the popover width evenly.
	g.SetPage(4)
	tt.Frame()
	if err := tt.Click("视图选项"); err != nil {
		t.Fatalf("click 视图选项: %v", err)
	}
	listSeg, ok0 := tt.Access("列表")
	if !ok0 {
		t.Fatal("popover segmented item 列表 missing")
	}
	// Sidebar also has a page button named "卡片", so pick the "卡片" sitting on the same row as "列表".
	var cardSeg ui.AccessInfo
	var ok1 bool
	for _, info := range tt.AccessAll() {
		if info.Name == "卡片" && info.Bounds.Y >= listSeg.Bounds.Y-2 && info.Bounds.Y <= listSeg.Bounds.Y+2 {
			cardSeg = info
			ok1 = true
			break
		}
	}
	if !ok1 {
		t.Fatal("popover segmented item 卡片 missing on same row as 列表")
	}
	if diff := listSeg.Bounds.W - cardSeg.Bounds.W; diff < -1.5 || diff > 1.5 {
		t.Errorf("popover FillWidth segments unequal: 列表=%.1f 卡片=%.1f", listSeg.Bounds.W, cardSeg.Bounds.W)
	}
	if total := listSeg.Bounds.W + cardSeg.Bounds.W; total < 200 {
		t.Errorf("popover FillWidth segments did not stretch across popover: total=%.1f", total)
	}

	// P2 regression: Page 6 Dark Card "列表密度" Segmented sits on a recessed dark track
	// distinct from the #262626 Dark Card surface.
	g.SetMode(LookDark)
	g.SetPage(6)
	tt.Frame()

	unsel, ok := tt.Access("紧凑")
	if !ok {
		t.Fatal("Page 6 card-density segment 紧凑 not found")
	}
	img := tt.Image()
	// Sample inside unselected segment corner (recessed track) vs card interior just above it.
	tx, ty := int(unsel.Bounds.X+4), int(unsel.Bounds.Y+4)
	cx, cy := int(unsel.Bounds.X+4), int(unsel.Bounds.Y-10)
	to := img.PixOffset(tx, ty)
	co := img.PixOffset(cx, cy)
	if img.Pix[to] >= img.Pix[co]-4 {
		t.Errorf("Page 6 dark card Segmented track R=%d blends into Card R=%d; want recessed dark track",
			img.Pix[to], img.Pix[co])
	}
}

func TestBadgeCloseAffordanceAndToasterSmoothStackInGallery(t *testing.T) {
	g := New()
	tt := ui.NewTester(g.View, 1440, 900)

	// 1. Badges page: height 24, centered 16×16 × button, still comparison present, clicking × removes badge.
	g.SetPage(3)
	tt.Frame()
	if !tt.HasText("Badge · 可关闭（静止 / 悬停 ×）") {
		t.Error("missing closable badge still comparison section on Page 3")
	}

	badgeInfo, ok := tt.Access("Status 是 Reading")
	if !ok {
		t.Fatal("live closable badge Status 是 Reading not found")
	}
	closeInfo, ok := tt.Access("Remove Status 是 Reading")
	if !ok {
		t.Fatal("close button Remove Status 是 Reading not found")
	}
	if badgeInfo.Bounds.H < 23.5 || badgeInfo.Bounds.H > 24.5 {
		t.Errorf("badge height = %.1f, want 24", badgeInfo.Bounds.H)
	}
	if closeInfo.Bounds.W < 15.5 || closeInfo.Bounds.W > 16.5 || closeInfo.Bounds.H < 15.5 || closeInfo.Bounds.H > 16.5 {
		t.Errorf("close button size = %.1fx%.1f, want 16x16", closeInfo.Bounds.W, closeInfo.Bounds.H)
	}
	tt.ClickAt(closeInfo.Bounds.X+closeInfo.Bounds.W/2, closeInfo.Bounds.Y+closeInfo.Bounds.H/2)
	if len(g.chips) != 2 {
		t.Errorf("clicking × button left len(chips) = %d, want 2", len(g.chips))
	}

	// 2. Toasts page in Dark mode: stacked 3-card smooth expand/collapse without overlap or gap flicker.
	g.SetMode(LookDark)
	g.SetPage(7)
	tt.Frame()
	if err := tt.Click("连出三条（堆叠）"); err != nil {
		t.Fatalf("click 连出三条（堆叠）: %v", err)
	}
	// Switch away from Page 7's static toast specimens so tt.Find matches only the live top overlay.
	g.SetPage(0)
	tt.Frame()
	tt.Advance(design.ToastEntryDur + 30*time.Millisecond)
	if p := g.Toaster().ExpandProgress(); p != 0 {
		t.Errorf("initial collapsed ExpandProgress = %.3f, want 0", p)
	}

	// Hover top-center toast stack -> smooth transition to expanded.
	tt.Move(720, design.ToastTop+20)
	tt.Advance(60 * time.Millisecond)
	if p := g.Toaster().ExpandProgress(); p <= 0.05 || p >= 0.95 {
		t.Errorf("mid-expand ExpandProgress = %.3f, want (0.05, 0.95)", p)
	}
	tt.Advance(design.ToastExpandDur + 40*time.Millisecond)
	if p := g.Toaster().ExpandProgress(); p < 0.999 {
		t.Errorf("expanded ExpandProgress = %.3f, want 1", p)
	}

	// Verify all 3 live overlay cards sit near the top of the window without overlap.
	rFront, ok0 := tt.Find("已删除「周报」")
	rMid, ok1 := tt.Find("已复制「周报」到「工作」")
	rDesc, ok1d := tt.Find("原文件夹保持原样")
	rBack, ok2 := tt.Find("已复制为 Markdown")
	if !ok0 || !ok1 || !ok1d || !ok2 {
		t.Fatalf("expanded gallery toast texts missing: %v %v %v %v", ok0, ok1, ok1d, ok2)
	}
	if rFront.Y < design.ToastTop || rFront.Y > design.ToastTop+50 {
		t.Errorf("live front toast Y = %.1f, want near ToastTop (%.1f)", rFront.Y, design.ToastTop)
	}
	if rMid.Y <= rFront.Y+rFront.H || rBack.Y <= rDesc.Y+rDesc.H {
		t.Errorf("expanded gallery toasts overlap: front=%.1f..%.1f mid=%.1f descEnd=%.1f back=%.1f",
			rFront.Y, rFront.Y+rFront.H, rMid.Y, rDesc.Y+rDesc.H, rBack.Y)
	}

	// Move across the gap between card 1 and card 2 -> stays expanded without flicker.
	gapY := (rFront.Y + rFront.H + rMid.Y) / 2
	tt.Move(720, gapY)
	tt.Advance(design.ToastUnhoverGrace + 80*time.Millisecond)
	if p := g.Toaster().ExpandProgress(); p < 0.999 {
		t.Errorf("ExpandProgress dropped across gap: %.3f, want 1", p)
	}

	// Unhover -> collapses smoothly back to 0.
	tt.Move(40, 800)
	tt.Advance(design.ToastUnhoverGrace + design.ToastExpandDur + 60*time.Millisecond)
	if p := g.Toaster().ExpandProgress(); p > 0.001 {
		t.Errorf("final collapsed ExpandProgress = %.3f, want 0", p)
	}
}
