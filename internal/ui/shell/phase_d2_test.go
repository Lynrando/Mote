package shell

import (
	"maps"
	"math"
	"testing"
	"unsafe"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func strPtrD2(s string) *string { return &s }

func makePhaseD2TestSnapshot() state.WorkspaceSnapshot {
	dbA, dbB := "dbA", "dbB"
	statusCfg := `{"options":[{"id":"todo","label":"To Do","color":"slate"},{"id":"done","label":"Done","color":"emerald"}]}`
	tagsCfg := `{"options":[{"id":"t1","label":"Backend","color":"blue"},{"id":"t2","label":"Perf","color":"amber"}]}`
	return state.WorkspaceSnapshot{
		Version:      1,
		NotesVer:     1,
		DatabasesVer: 1,
		PropsVer:     1,
		PropsVerByDB: map[string]uint64{
			dbA: 1,
			dbB: 1,
		},
		SchemaVerByDB: map[string]uint64{
			dbA: 1,
			dbB: 1,
		},
		Databases: []model.Database{
			{ID: dbA, Name: "Tasks"},
			{ID: dbB, Name: "Docs"},
		},
		Properties: []model.PropertyDefinition{
			{ID: "pA_status", DatabaseID: strPtrD2(dbA), Name: "Status", Type: "select", ConfigJSON: statusCfg, SortOrder: "a1"},
			{ID: "pA_multi", DatabaseID: strPtrD2(dbA), Name: "Labels", Type: "multi_select", ConfigJSON: tagsCfg, SortOrder: "a2"},
			{ID: "pA_date", DatabaseID: strPtrD2(dbA), Name: "Due", Type: "date", SortOrder: "a3"},
			{ID: "pB_title2", DatabaseID: strPtrD2(dbB), Name: "Summary", Type: "text", SortOrder: "a1"},
		},
		Views: []model.View{
			{ID: "vA_tbl", DatabaseID: strPtrD2(dbA), Name: "Table", ViewType: "table", SortOrder: "a1"},
			{ID: "vB_tbl", DatabaseID: strPtrD2(dbB), Name: "Table", ViewType: "table", SortOrder: "a1"},
		},
		Notes: []noteops.NoteSummary{
			// Intentionally reversed CreatedAt to assert single canonical CreatedAt ASC sort.
			{ID: "a2", DatabaseID: strPtrD2(dbA), Title: "Second", CreatedAt: 200, UpdatedAt: 900},
			{ID: "a1", DatabaseID: strPtrD2(dbA), Title: "First", CreatedAt: 100, UpdatedAt: 100},
			{ID: "b1", DatabaseID: strPtrD2(dbB), Title: "Doc One", CreatedAt: 150, UpdatedAt: 150},
		},
		Templates: []model.Template{
			{ID: "tplA_1", DatabaseID: strPtrD2(dbA), Name: "Bug Report", IsDefault: true, SortOrder: "a1"},
		},
		PropertyValues: []model.NotePropertyValue{
			{NoteID: "a1", PropertyID: "pA_status", ValueType: "select", ValueJSON: `"todo"`},
			{NoteID: "a2", PropertyID: "pA_status", ValueType: "select", ValueJSON: `"done"`},
			{NoteID: "a1", PropertyID: "pA_multi", ValueType: "multi_select", ValueJSON: `["t1","t2"]`},
			{NoteID: "a1", PropertyID: "pA_date", ValueType: "date", ValueJSON: `"2026-12-08"`},
			{NoteID: "b1", PropertyID: "pB_title2", ValueType: "text", ValueJSON: `"Spec"`},
		},
	}
}

func TestPhaseD2LazyDBIndexIsolation(t *testing.T) {
	snap1 := makePhaseD2TestSnapshot()
	idx1 := buildWorkspaceIndex(snap1)

	dA1 := idx1.ensureDBIndex(snap1, "dbA")
	if idx1.colReady {
		t.Fatal("ensureDBIndex must not eagerly flip legacy colReady")
	}
	if idx1.dbIndexes["dbB"] != nil {
		t.Fatal("ensureDBIndex(dbA) eagerly indexed unrelated dbB")
	}
	if len(dA1.rows) != 2 || dA1.rows[0].ID != "a1" || dA1.rows[1].ID != "a2" {
		t.Fatalf("expected canonical CreatedAt ASC row order [a1 a2], got %+v", dA1.rows)
	}
	if !dA1.hasDefaultTpl || dA1.defaultTpl.ID != "tplA_1" {
		t.Fatalf("expected default template tplA_1, got has=%v id=%q", dA1.hasDefaultTpl, dA1.defaultTpl.ID)
	}
	dvStatus, ok := dA1.decodedCell("a1", "pA_status")
	if !ok || !dvStatus.HasValue || string(dvStatus.RawJSON) != `"todo"` || dvStatus.Text != "todo" || dvStatus.DisplayText != "To Do" {
		t.Fatalf("unexpected decoded select cell: ok=%v dv=%+v", ok, dvStatus)
	}
	dvMulti, ok := dA1.decodedCell("a1", "pA_multi")
	if !ok || len(dvMulti.MultiIDs) != 2 || len(dvMulti.MultiBadges) != 2 || dvMulti.MultiBadges[1].Label != "Perf" {
		t.Fatalf("unexpected decoded multi_select cell: ok=%v dv=%+v", ok, dvMulti)
	}
	dvDate, ok := dA1.decodedCell("a1", "pA_date")
	if !ok || dvDate.DisplayText != "Dec 8, 2026" {
		t.Fatalf("unexpected decoded date cell: ok=%v dv=%+v", ok, dvDate)
	}

	dB1 := idx1.ensureDBIndex(snap1, "dbB")
	if dvB, ok := dB1.decodedCell("b1", "pB_title2"); !ok || dvB.Text != "Spec" {
		t.Fatalf("unexpected dbB decoded cell: ok=%v dv=%+v", ok, dvB)
	}

	// Bumping only PropsVerByDB["dbA"] rebuilds dbA and reuses dbB pointer unchanged.
	snap2 := snap1
	snap2.Version = 2
	snap2.PropsVer = 2
	snap2.PropsVerByDB = maps.Clone(snap1.PropsVerByDB)
	snap2.PropsVerByDB["dbA"] = 2
	idx2 := buildWorkspaceIndexFrom(idx1, snap2)
	dA2 := idx2.ensureDBIndex(snap2, "dbA")
	dB2 := idx2.ensureDBIndex(snap2, "dbB")
	if dA2 == dA1 {
		t.Fatal("expected dbA index to rebuild when PropsVerByDB[dbA] bumped")
	}
	if dB2 != dB1 {
		t.Fatal("expected dbB index pointer to be reused when only PropsVerByDB[dbA] bumped")
	}

	// Bumping only SchemaVerByDB["dbB"] rebuilds dbB and reuses dbA pointer unchanged.
	snap3 := snap2
	snap3.Version = 3
	snap3.SchemaVerByDB = maps.Clone(snap2.SchemaVerByDB)
	snap3.SchemaVerByDB["dbB"] = 3
	idx3 := buildWorkspaceIndexFrom(idx2, snap3)
	if idx3.ensureDBIndex(snap3, "dbA") != dA2 {
		t.Fatal("expected dbA index pointer to be reused when only SchemaVerByDB[dbB] bumped")
	}
	if idx3.ensureDBIndex(snap3, "dbB") == dB2 {
		t.Fatal("expected dbB index to rebuild when SchemaVerByDB[dbB] bumped")
	}

	// Global SchemaVerByDB[""] bump invalidates all DB buckets.
	snap4 := snap3
	snap4.Version = 4
	snap4.SchemaVerByDB = maps.Clone(snap3.SchemaVerByDB)
	snap4.SchemaVerByDB[""] = 4
	idx4 := buildWorkspaceIndexFrom(idx3, snap4)
	if idx4.ensureDBIndex(snap4, "dbA") == dA2 {
		t.Fatal("expected SchemaVerByDB[\"\"] bump to invalidate dbA")
	}

	// Version == 0 forces a clean rebuild without caching stale pointers.
	zeroSnap := snap2
	zeroSnap.Version = 0
	idxZero := buildWorkspaceIndexFrom(idx2, zeroSnap)
	if idxZero.ensureDBIndex(zeroSnap, "dbB") == dB2 {
		t.Fatal("expected Version == 0 to rebuild dbB cleanly")
	}

	// All-zero domain versions force a clean rebuild safely.
	allZeroDomain := state.WorkspaceSnapshot{
		Version:   7,
		Databases: snap1.Databases,
		Notes:     snap1.Notes,
	}
	idxUnver := buildWorkspaceIndex(allZeroDomain)
	if idxUnver.ensureDBIndex(allZeroDomain, "dbA") == idxUnver.ensureDBIndex(allZeroDomain, "dbA") {
		t.Fatal("expected all-zero domain-version snapshot to avoid caching across calls")
	}
}

func linearPrefixWindow64(heights []float32, scrollY, viewH, gap float32, overscan int) (first, last int, topH, botH float32) {
	n := len(heights)
	if n == 0 {
		return 0, 0, 0, 0
	}
	if scrollY < 0 {
		scrollY = 0
	}
	sy := float64(scrollY)
	viewBot := sy + float64(viewH)
	g := float64(gap)
	visFirst, visLast := 0, n
	found := false
	var y float64
	for i := 0; i < n; i++ {
		stride := float64(heights[i])
		if i < n-1 {
			stride += g
		}
		if !found && y+stride >= sy {
			visFirst = i
			found = true
		}
		if found && y > viewBot {
			visLast = i
			break
		}
		y += stride
	}
	if !found {
		visFirst = n - 1
		visLast = n
	}
	first = max(0, visFirst-overscan)
	last = min(n, visLast+overscan)
	var top, bot float64
	for i := 0; i < first; i++ {
		top += float64(heights[i]) + g
	}
	for i := last; i < n; i++ {
		bot += float64(heights[i]) + g
	}
	return first, last, float32(top), float32(bot)
}

func TestPhaseD2HeightBITParityAndPointUpdate(t *testing.T) {
	const (
		n        = 80
		gap      = float32(8)
		viewH    = float32(420)
		overscan = 3
	)
	heights := make([]float32, n)
	for i := range heights {
		heights[i] = float32(64 + (i*37)%180)
	}
	var bit heightBIT
	bit.reset(n, gap, func(i int) float32 { return heights[i] })

	scrollOffsets := []float32{-20, 0, 1, 64, 72, 240, 615.5, 1480, 3920, 8100, 99999}
	assertParity := func(stage string) {
		t.Helper()
		var prefix float64
		for i := 0; i <= n; i++ {
			if got := bit.prefix(i); math.Abs(got-prefix) > 1e-6 {
				t.Fatalf("%s: prefix(%d) = %f, want %f", stage, i, got, prefix)
			}
			if i < n {
				prefix += float64(heights[i]) + float64(gap)
			}
		}
		exactTotal := prefix - float64(gap)
		for _, sy := range scrollOffsets {
			gf, gl, gt, gb := bit.window(sy, viewH, overscan)
			wf, wl, wt, wb := linearPrefixWindow64(heights, sy, viewH, gap, overscan)
			if gf != wf || gl != wl || math.Abs(float64(gt-wt)) > 0.01 || math.Abs(float64(gb-wb)) > 0.01 {
				t.Fatalf("%s scrollY=%.1f: got [%d,%d) top=%.2f bot=%.2f, want [%d,%d) top=%.2f bot=%.2f",
					stage, sy, gf, gl, gt, gb, wf, wl, wt, wb)
			}
			var vis float64
			for i := gf; i < gl; i++ {
				vis += float64(heights[i])
				if i < gl-1 {
					vis += float64(gap)
				}
			}
			if math.Abs(float64(gt)+vis+float64(gb)-exactTotal) > 0.05 {
				t.Fatalf("%s scrollY=%.1f: total drift got=%.2f want=%.2f", stage, sy, float64(gt)+vis+float64(gb), exactTotal)
			}
		}
	}

	assertParity("initial")

	mutations := [][2]int{{0, 310}, {7, 48}, {31, 225}, {63, 95}, {79, 410}}
	for _, m := range mutations {
		heights[m[0]] = float32(m[1])
		if !bit.update(m[0], float32(m[1])) {
			t.Fatalf("expected update(%d, %d) to report changed", m[0], m[1])
		}
	}
	assertParity("after-updates")

	// Updating items strictly below first+overscan preserves first and topH.
	f1, _, top1, _ := bit.window(1800, viewH, overscan)
	for i := f1 + overscan; i < n; i++ {
		heights[i] = 190
		bit.update(i, 190)
	}
	f2, _, top2, _ := bit.window(1800, viewH, overscan)
	if f1 != f2 || top1 != top2 {
		t.Fatalf("top anchor shifted: (%d, %.2f) -> (%d, %.2f)", f1, top1, f2, top2)
	}
}

func TestPhaseD2SortedRowsCacheKeyInvariance(t *testing.T) {
	app := &App{}
	snap1 := makePhaseD2TestSnapshot()
	baseView := model.View{
		ID:         "vA_tbl",
		ViewType:   "board",
		FilterJSON: `{"groupBy":"pA_status","hideEmptyCols":false,"collapsedCols":[],"calendarDateProp":"pA_date","match":"and","rules":[{"id":"r1","prop":"pA_status","op":"is_not_empty"}]}`,
		SortJSON:   `[{"prop":"__title__","dir":"asc"}]`,
	}
	idx1 := app.workspaceIdx(snap1)
	dbIdx1 := idx1.ensureDBIndex(snap1, "dbA")
	cfg1 := idx1.viewFilterConfig(baseView)
	rules1 := idx1.viewSortRules(baseView)
	rows1, ver1 := app.cachedViewSortedRowsWithVer(snap1, idx1, dbIdx1, baseView, cfg1, rules1)
	if len(rows1) != 2 || ver1 == 0 {
		t.Fatalf("expected 2 sorted rows with non-zero ver, got len=%d ver=%d", len(rows1), ver1)
	}

	// Mutating UI-only layout keys (even with SchemaVerByDB bumped as saveViewFilterConfig does)
	// must keep the sorted-rows cache key, version, and slice backing array identical.
	snap2 := snap1
	snap2.Version = 2
	snap2.SchemaVerByDB = maps.Clone(snap1.SchemaVerByDB)
	snap2.SchemaVerByDB["dbA"] = 2
	toggledView := baseView
	toggledView.FilterJSON = `{"groupBy":"pA_other","hideEmptyCols":true,"collapsedCols":["todo"],"calendarDateProp":"","match":"and","rules":[{"id":"r1","prop":"pA_status","op":"is_not_empty"}]}`
	idx2 := app.workspaceIdx(snap2)
	dbIdx2 := idx2.ensureDBIndex(snap2, "dbA")
	cfg2 := idx2.viewFilterConfig(toggledView)
	if viewSortedRowsCacheKey(snap1, idx1, dbIdx1, baseView, cfg1) != viewSortedRowsCacheKey(snap2, idx2, dbIdx2, toggledView, cfg2) {
		t.Fatal("UI-only layout toggle unexpectedly changed viewSortedRowsCacheKey")
	}
	rows2, ver2 := app.cachedViewSortedRowsWithVer(snap2, idx2, dbIdx2, toggledView, cfg2, idx2.viewSortRules(toggledView))
	if ver2 != ver1 || unsafe.SliceData(rows2) != unsafe.SliceData(rows1) {
		t.Fatalf("UI-only layout toggle invalidated cached sorted rows: ver %d->%d", ver1, ver2)
	}

	// Changing an actual filter rule must invalidate the cache key and bump derived ver.
	filteredView := toggledView
	filteredView.FilterJSON = `{"groupBy":"pA_other","hideEmptyCols":true,"collapsedCols":["todo"],"match":"and","rules":[{"id":"r1","prop":"pA_status","op":"is","value":"done"}]}`
	cfg3 := idx2.viewFilterConfig(filteredView)
	rows3, ver3 := app.cachedViewSortedRowsWithVer(snap2, idx2, dbIdx2, filteredView, cfg3, idx2.viewSortRules(filteredView))
	if ver3 == ver2 || len(rows3) != 1 || rows3[0].ID != "a2" {
		t.Fatalf("filter rule change produced unexpected result: ver=%d rows=%+v", ver3, rows3)
	}

	// Query memoization reuses slice on repeated query and updates on query change.
	qRows1, qVer1 := app.cachedViewQueryRows(snap2, dbIdx2, baseView.ID, cfg2, baseView.SortJSON, "perf", rows2, ver2)
	qRows2, qVer2 := app.cachedViewQueryRows(snap2, dbIdx2, baseView.ID, cfg2, baseView.SortJSON, "perf", rows2, ver2)
	if len(qRows1) != 1 || qRows1[0].ID != "a1" || qVer1 != qVer2 || unsafe.SliceData(qRows1) != unsafe.SliceData(qRows2) {
		t.Fatalf("expected memoized query hit for 'perf': len=%d ver=%d/%d", len(qRows1), qVer1, qVer2)
	}
	qRows3, qVer3 := app.cachedViewQueryRows(snap2, dbIdx2, baseView.ID, cfg2, baseView.SortJSON, "second", rows2, ver2)
	if len(qRows3) != 1 || qRows3[0].ID != "a2" || qVer3 == qVer2 {
		t.Fatalf("expected new query result for 'second': rows=%+v ver=%d", qRows3, qVer3)
	}
}

func TestPhaseD2HorizontalVisibleWindow(t *testing.T) {
	colWidths := []float32{140, 140, 140, 140, 140, 140, 140, 140, 140, 140, 140, 140}
	// Unmeasured viewport falls back to rendering every column with zero spacers.
	f, l, lw, rw := computeHorizontalVisibleWindow(colWidths, 0, 272, 300, 0, 1)
	if f != 0 || l != len(colWidths) || lw != 0 || rw != 0 {
		t.Fatalf("unmeasured fallback got [%d,%d) lw=%.1f rw=%.1f", f, l, lw, rw)
	}
	fNeg, lNeg, _, _ := computeHorizontalVisibleWindow(colWidths, 0, 272, 0, -50, 1)
	if fNeg != 0 || lNeg != len(colWidths) {
		t.Fatalf("negative viewport fallback got [%d,%d)", fNeg, lNeg)
	}

	assertExactSpan := func(widths []float32, gap, prefixW, scrollX, vpW float32, overscan int) (int, int) {
		t.Helper()
		var total float32
		for i, w := range widths {
			total += w
			if i < len(widths)-1 {
				total += gap
			}
		}
		first, last, leftW, rightW := computeHorizontalVisibleWindow(widths, gap, prefixW, scrollX, vpW, overscan)
		var inner float32
		for i := first; i < last; i++ {
			inner += widths[i]
			if i < last-1 {
				inner += gap
			}
		}
		if math.Abs(float64(leftW+inner+rightW-total)) > 0.01 {
			t.Fatalf("scrollX=%.1f vpW=%.1f gap=%.1f: span mismatch got=%.2f want=%.2f ([%d,%d) l=%.2f in=%.2f r=%.2f)",
				scrollX, vpW, gap, leftW+inner+rightW, total, first, last, leftW, inner, rightW)
		}
		return first, last
	}

	// Table columns (gap=0, prefixW=272, overscan=1) cull off-screen columns cleanly.
	f0, l0 := assertExactSpan(colWidths, 0, 272, 0, 560, 1)
	if f0 != 0 || l0 >= len(colWidths) {
		t.Fatalf("expected leading table window to cull trailing cols, got [%d,%d)", f0, l0)
	}
	fm, lm := assertExactSpan(colWidths, 0, 272, 840, 420, 1)
	if fm <= 0 || lm >= len(colWidths) {
		t.Fatalf("expected mid table window to cull both ends, got [%d,%d)", fm, lm)
	}
	assertExactSpan(colWidths, 0, 272, 5000, 420, 1)

	// Board mixed-width lanes (expanded 256, collapsed 48, gap=12, overscan=1).
	laneWidths := []float32{256, 48, 256, 256, 48, 256, 256, 256}
	for _, sx := range []float32{0, 180, 520, 1100, 9999} {
		assertExactSpan(laneWidths, 12, 0, sx, 540, 1)
	}
}

func TestPhaseD2BoundedHeightLRUEviction(t *testing.T) {
	lru := newVirtHeightLRU(3)
	lru.Set("a", 70)
	lru.Set("b", 80)
	lru.Set("c", 90)
	// Promote "a" so "b" becomes least recently used.
	if v, ok := lru.Get("a"); !ok || v != 70 {
		t.Fatalf("Get(a) = (%.1f, %v), want (70, true)", v, ok)
	}
	lru.Set("d", 100)
	if lru.Len() != 3 {
		t.Fatalf("expected LRU len 3 after single eviction (not full wipe), got %d", lru.Len())
	}
	if _, ok := lru.Get("b"); ok {
		t.Fatal("expected oldest untouched key 'b' to be evicted")
	}
	for _, want := range []string{"a", "c", "d"} {
		if _, ok := lru.Get(want); !ok {
			t.Fatalf("expected key %q to remain in LRU", want)
		}
	}
	// Updating an existing entry reports its previous value without evicting anything.
	prev, existed := lru.Set("c", 99)
	if !existed || prev != 90 || lru.Len() != 3 {
		t.Fatalf("Set(c, 99) = (%.1f, %v) len=%d, want (90, true) len=3", prev, existed, lru.Len())
	}

	// Inline-math LRU stays bounded at configured capacity.
	mathLRU := newMiniInlineMathLRU(2)
	mathLRU.getOrParse("first $x^2$", 96)
	mathLRU.getOrParse("second $y^2$", 96)
	mathLRU.getOrParse("first $x^2$", 96)
	mathLRU.getOrParse("third $z^2$", 96)
	if len(mathLRU.items) != 2 {
		t.Fatalf("expected mathLRU len 2, got %d", len(mathLRU.items))
	}
	if _, ok := mathLRU.items[miniInlineMathKey{raw: "second $y^2$", maxRunes: 96}]; ok {
		t.Fatal("expected LRU entry 'second $y^2$' to be evicted")
	}
}

func TestPhaseD2TemplateOverlayCellLookupAndCellRectPass(t *testing.T) {
	snap := makePhaseD2TestSnapshot()
	idx := buildWorkspaceIndex(snap)
	dbIdx := idx.ensureDBIndex(snap, "dbA")

	tplKey := templateEditRowKey("tplA_1")
	drafts := map[string]model.TemplatePropertyDraft{
		"pA_status": {ValueType: "select", ValueJSON: `"done"`},
		"pA_multi":  {ValueType: "multi_select", ValueJSON: `["t2"]`},
	}
	baseLookup := newDBCellLookup(dbIdx)
	overlay := baseLookup.withTemplateDrafts(tplKey, drafts, dbIdx)

	gotTpl, ok := overlay.get(tplKey, "pA_status", "select")
	if !ok || gotTpl.Text != "done" || gotTpl.DisplayText != "Done" {
		t.Fatalf("unexpected overlay select lookup: ok=%v dv=%+v", ok, gotTpl)
	}
	gotMulti, ok := overlay.get(tplKey, "pA_multi", "multi_select")
	if !ok || len(gotMulti.MultiIDs) != 1 || gotMulti.MultiIDs[0] != "t2" || len(gotMulti.MultiBadges) != 1 || gotMulti.MultiBadges[0].Label != "Perf" {
		t.Fatalf("unexpected overlay multi_select lookup: ok=%v dv=%+v", ok, gotMulti)
	}
	if _, ok := overlay.get(tplKey, "pA_date", "date"); ok {
		t.Fatal("expected unset template property to report absent")
	}
	gotRow, ok := overlay.get("a1", "pA_status", "select")
	if !ok || gotRow.Text != "todo" || string(gotRow.RawJSON) != `"todo"` {
		t.Fatalf("overlay unexpectedly altered underlying row lookup: ok=%v dv=%+v", ok, gotRow)
	}
	if _, existsInDB := dbIdx.decodedCell(tplKey, "pA_status"); existsInDB {
		t.Fatal("overlay must not mutate underlying dbCollectionIndex")
	}

	// Verify embedded cellRect double-buffering retires stale blocks and clears on note switch.
	var cs collectionViewState
	kOld := cellRectKey{blockID: "blk-old", rowID: "a1", propID: "pA_status"}
	kCur := cellRectKey{blockID: "blk-cur", rowID: "a1", propID: "pA_status"}
	cs.beginEmbedCellRectPass("note-1")
	cs.recordCellRect(kOld, ui.Rect{X: 10, Y: 20, W: 100, H: 40})
	// Next frame on same note: previous frame rect stays readable mid-pass while new rects populate.
	cs.beginEmbedCellRectPass("note-1")
	if r := cs.lookupCellRect(kOld); r.W != 100 {
		t.Fatalf("expected previous-frame rect mid-pass, got %+v", r)
	}
	cs.recordCellRect(kCur, ui.Rect{X: 30, Y: 40, W: 120, H: 40})
	// Following frame on same note: kOld is completely retired.
	cs.beginEmbedCellRectPass("note-1")
	if r := cs.lookupCellRect(kOld); r.W != 0 {
		t.Fatalf("expected stale embedded rect to be retired, got %+v", r)
	}
	if r := cs.lookupCellRect(kCur); r.W != 120 {
		t.Fatalf("expected active embedded rect from previous pass, got %+v", r)
	}
	// Switching notes clears both active and previous embedded rect maps immediately.
	cs.beginEmbedCellRectPass("note-2")
	if r := cs.lookupCellRect(kCur); r.W != 0 {
		t.Fatalf("expected note switch to clear embedded cell rects immediately, got %+v", r)
	}
}
