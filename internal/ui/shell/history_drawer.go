package shell

import (
	"bytes"
	"context"
	"fmt"
	"hash/fnv"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/state"
)

const (
	historyVirtThreshold         = 40
	historyVirtOverscan          = 8
	historyRowGap        float32 = 2
	historyDayHdrEstH    float32 = 28
	historyRevNoExEstH   float32 = 58
	historyRevWithExEstH float32 = 76
)

type historyRevMeta struct {
	dayKey       string
	dateTime     string
	hhmm         string
	wordCount    int
	wordSuffix   string
	contentHash  uint64
	reasonLabel  string
	isConflict   bool
	showBadge    bool
	title        string
	excerptShort string
	hasExcerpt   bool
}

type historyFlatEntry struct {
	isHeader   bool
	dayLabel   string
	revIdx     int
	deltaLabel string
	deltaSign  int // +1 added, -1 removed, 0 unchanged / oldest
	yOffset    float32
	height     float32
}

type historyDiffKind uint8

const (
	historyDiffEqual historyDiffKind = iota
	historyDiffRemoved
	historyDiffAdded
)

type historyDiffLine struct {
	kind historyDiffKind
	text string
}

type historyDrawerState struct {
	scroll       ui.ScrollState
	viewportH    float32
	metaByRevID  map[string]historyRevMeta
	flatNoteID   string
	flatCount    int
	flatFirstID  string
	flatLastID   string
	flatToday    string
	flatEntries  []historyFlatEntry
	flatTotalH   float32
	diffMode     bool
	diffShowAll  bool
	diffScroll   ui.ScrollState
	diffNoteID   string
	diffRevID    string
	diffCurVer   uint64
	diffCurTitle string
	diffLines    []historyDiffLine
	diffAdded    int
	diffRemoved  int
}

var historyDrawerStates sync.Map // *App -> *historyDrawerState

func (a *App) historyUI() *historyDrawerState {
	if v, ok := historyDrawerStates.Load(a); ok {
		return v.(*historyDrawerState)
	}
	st := &historyDrawerState{
		metaByRevID: make(map[string]historyRevMeta),
	}
	actual, _ := historyDrawerStates.LoadOrStore(a, st)
	return actual.(*historyDrawerState)
}

func (hst *historyDrawerState) invalidateList() {
	clear(hst.metaByRevID)
	hst.flatNoteID = ""
	hst.flatCount = 0
	hst.flatFirstID = ""
	hst.flatLastID = ""
	hst.flatToday = ""
	hst.flatEntries = hst.flatEntries[:0]
	hst.flatTotalH = 0
}

func (hst *historyDrawerState) reset() {
	hst.scroll = ui.ScrollState{}
	hst.invalidateList()
	hst.diffMode = false
	hst.diffShowAll = false
	hst.diffScroll = ui.ScrollState{}
	hst.diffNoteID = ""
	hst.diffRevID = ""
	hst.diffCurVer = 0
	hst.diffCurTitle = ""
	hst.diffLines = nil
	hst.diffAdded = 0
	hst.diffRemoved = 0
}

func (hst *historyDrawerState) revMeta(r noteops.NoteRevisionSummary) historyRevMeta {
	if m, ok := hst.metaByRevID[r.ID]; ok {
		return m
	}
	ex := strings.TrimSpace(r.Excerpt)
	exShort := ""
	if ex != "" {
		exShort = truncateRunes(ex, 40)
	}
	reasonLbl := revisionReasonLabel(r.Reason)
	h := fnv.New64a()
	_, _ = h.Write([]byte(r.Title))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(r.PlainText))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(r.Excerpt))
	m := historyRevMeta{
		dayKey:       formatDayKey(r.CreatedAt),
		dateTime:     formatDateTime(r.CreatedAt),
		hhmm:         formatHHMM(r.CreatedAt),
		wordCount:    revisionWordCount(r.PlainText, r.Excerpt),
		wordSuffix:   "· " + revisionWordCountLabel(r.PlainText, r.Excerpt),
		contentHash:  h.Sum64(),
		reasonLabel:  reasonLbl,
		isConflict:   isSyncConflictReason(r.Reason),
		showBadge:    isNotableRevisionReason(r.Reason),
		title:        noteDisplayTitle(r.Title, r.Excerpt),
		excerptShort: exShort,
		hasExcerpt:   ex != "",
	}
	if hst.metaByRevID == nil {
		hst.metaByRevID = make(map[string]historyRevMeta, 16)
	}
	hst.metaByRevID[r.ID] = m
	return m
}

func (hst *historyDrawerState) getFlatEntries(noteID string, revs []noteops.NoteRevisionSummary, now time.Time) ([]historyFlatEntry, float32) {
	todayKey := now.Format("2006-01-02")
	firstID, lastID := "", ""
	if len(revs) > 0 {
		firstID = revs[0].ID
		lastID = revs[len(revs)-1].ID
	}
	if hst.flatNoteID == noteID &&
		hst.flatCount == len(revs) &&
		hst.flatFirstID == firstID &&
		hst.flatLastID == lastID &&
		hst.flatToday == todayKey {
		return hst.flatEntries, hst.flatTotalH
	}

	entries := hst.flatEntries[:0]
	var y float32
	push := func(e historyFlatEntry) {
		if len(entries) > 0 {
			y += historyRowGap
		}
		e.yOffset = y
		y += e.height
		entries = append(entries, e)
	}

	lastDay := ""
	for i, r := range revs {
		m := hst.revMeta(r)
		if m.dayKey != lastDay {
			lastDay = m.dayKey
			push(historyFlatEntry{
				isHeader: true,
				dayLabel: formatHistoryDayLabel(r.CreatedAt, now),
				revIdx:   -1,
				height:   historyDayHdrEstH,
			})
		}
		h := historyRevNoExEstH
		if m.hasExcerpt {
			h = historyRevWithExEstH
		}
		deltaLbl := ""
		deltaSign := 0
		if i+1 < len(revs) {
			prevMeta := hst.revMeta(revs[i+1])
			deltaLbl, deltaSign = formatHistoryWordDelta(m.wordCount, prevMeta.wordCount, m.contentHash != prevMeta.contentHash)
		}
		push(historyFlatEntry{
			isHeader:   false,
			revIdx:     i,
			deltaLabel: deltaLbl,
			deltaSign:  deltaSign,
			height:     h,
		})
	}

	hst.flatNoteID = noteID
	hst.flatCount = len(revs)
	hst.flatFirstID = firstID
	hst.flatLastID = lastID
	hst.flatToday = todayKey
	hst.flatEntries = entries
	hst.flatTotalH = y
	return entries, y
}

// OpenHistory opens the right-docked 320pt Version History slide-over drawer for noteID.
func (a *App) OpenHistory(noteID string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	if a.activeNoteID == noteID {
		a.flushActiveNote()
	}
	revs, err := ops.ListNoteRevisions(context.Background(), noteID)
	if err != nil {
		a.ToastError("Failed to load version history", err.Error())
		return
	}
	a.closeAllMenus()
	a.CloseCommentsDrawer()
	a.historyOpen = true
	a.historyFocusDrawer = true
	a.historyNoteID = noteID
	a.historyList = revs
	a.historySelectedID = ""
	a.historyDetail = nil
	a.historyUI().reset()
	if len(revs) > 0 {
		a.selectHistoryRevision(noteID, revs[0].ID)
	}
	a.st.Invalidate()
}

// HistoryOpen reports whether the Version History slide-over drawer is currently open.
func (a *App) HistoryOpen() bool { return a.historyOpen }

func (a *App) closeHistory() {
	if !a.historyOpen {
		return
	}
	a.historyOpen = false
	a.historyNoteID = ""
	a.historyList = nil
	a.historySelectedID = ""
	a.historyDetail = nil
	a.historyUI().reset()
	a.st.Invalidate()
}

func (a *App) historyDiffEnabled() bool {
	return a.historyOpen && a.historyDetail != nil && a.historyUI().diffMode
}

func (a *App) exitHistoryPreview() {
	a.historySelectedID = ""
	a.historyDetail = nil
	a.historyUI().diffMode = false
	a.st.Invalidate()
}

func (a *App) saveManualHistorySnapshot() {
	ops := a.st.NoteOps()
	noteID := a.historyNoteID
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	if a.activeNoteID == noteID {
		if err := a.flushActiveNote(); err != nil {
			return
		}
	}
	ctx := context.Background()
	created, err := ops.CreateNoteRevision(ctx, noteID)
	if err != nil {
		a.ToastError("Failed to save snapshot", err.Error())
		return
	}
	if revs, listErr := ops.ListNoteRevisions(ctx, noteID); listErr == nil {
		a.historyList = revs
		a.historyUI().invalidateList()
		if created != nil && created.ID != "" {
			a.selectHistoryRevision(noteID, created.ID)
		}
	}
	a.ToastSuccess("Snapshot saved", "")
}

func (a *App) selectHistoryRevision(noteID, revID string) {
	ops := a.st.NoteOps()
	if ops == nil || noteID == "" || revID == "" {
		return
	}
	detail, err := ops.GetNoteRevision(context.Background(), noteID, revID)
	if err != nil {
		a.ToastError("Failed to load version snapshot", err.Error())
		return
	}
	a.historySelectedID = revID
	a.historyDetail = detail
	a.historyPreviewVer++
	a.st.Invalidate()
}

func (a *App) restoreSelectedHistoryRevision() {
	ops := a.st.NoteOps()
	noteID := a.historyNoteID
	revID := a.historySelectedID
	if ops == nil || noteID == "" || revID == "" {
		return
	}
	restored, backupRevID, err := ops.RestoreNoteRevisionWithBackup(context.Background(), noteID, revID)
	if err != nil {
		a.ToastError("Failed to restore version", err.Error())
		return
	}
	a.closeHistory()
	if a.activeNoteID == restored.ID {
		a.loadNoteDetailIntoEditor(restored)
		a.noteExtVer++
	}
	_ = a.st.Refresh(context.Background())
	if backupRevID != "" {
		targetNoteID := restored.ID
		undoRevID := backupRevID
		a.ToastUndo("Restored version", func() {
			reverted, undoErr := ops.RestoreNoteRevision(context.Background(), targetNoteID, undoRevID)
			if undoErr != nil {
				a.ToastError("Failed to undo restore", undoErr.Error())
				return
			}
			if a.activeNoteID == reverted.ID {
				a.loadNoteDetailIntoEditor(reverted)
				a.noteExtVer++
			}
			_ = a.st.Refresh(context.Background())
			a.st.Invalidate()
		})
	} else {
		a.ToastSuccess("Restored version", "")
	}
}

func revisionReasonLabel(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "sync_conflict":
		return "Sync conflict"
	case "before_restore", "pre_restore":
		return "Before restore"
	case "pre_delete":
		return "Before delete"
	case "manual":
		return "Manual"
	case "current":
		return "Current"
	default:
		return "Autosave"
	}
}

func isSyncConflictReason(reason string) bool {
	return strings.EqualFold(strings.TrimSpace(reason), "sync_conflict")
}

func isNotableRevisionReason(reason string) bool {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "sync_conflict", "before_restore", "pre_restore", "pre_delete", "manual", "current":
		return true
	default:
		return false
	}
}

func formatHistoryDayLabel(ms int64, now time.Time) string {
	if ms <= 0 {
		return "Unknown date"
	}
	t := time.UnixMilli(ms).In(now.Location())
	dayKey := t.Format("2006-01-02")
	if dayKey == now.Format("2006-01-02") {
		return "Today"
	}
	if dayKey == now.AddDate(0, 0, -1).Format("2006-01-02") {
		return "Yesterday"
	}
	if t.Year() == now.Year() {
		return t.Format("Jan 2")
	}
	return t.Format("Jan 2, 2006")
}

func formatHistoryBannerTime(ms int64, now time.Time) string {
	day := formatHistoryDayLabel(ms, now)
	if ms <= 0 {
		return day
	}
	return day + ", " + time.UnixMilli(ms).In(now.Location()).Format("15:04")
}

func revisionWordCount(plainText, excerpt string) int {
	src := strings.TrimSpace(plainText)
	if src == "" {
		src = strings.TrimSpace(excerpt)
	}
	if src == "" {
		return 0
	}
	return countWords(src)
}

func formatHistoryWordDelta(cur, prev int, contentChanged bool) (string, int) {
	delta := cur - prev
	switch {
	case delta == 0:
		if contentChanged {
			return "Edited (same word count)", 0
		}
		return "No text change", 0
	case delta == 1:
		return "+1 word", 1
	case delta > 1:
		return fmt.Sprintf("+%d words", delta), 1
	case delta == -1:
		return "−1 word", -1
	default:
		return fmt.Sprintf("−%d words", -delta), -1
	}
}

func revisionWordCountLabel(plainText, excerpt string) string {
	n := revisionWordCount(plainText, excerpt)
	if n == 0 {
		return "Empty"
	}
	if n == 1 {
		return "1 word"
	}
	return fmt.Sprintf("%d words", n)
}

// renderHistoryPreviewBanner renders the in-place read-only mode bar at the top of NoteView
// while a historical snapshot is being previewed.
func (a *App) renderHistoryPreviewBanner(c *ui.Context) {
	a.historyBannerPressed = false
	slot := ui.Box(c).Key("history-preview-banner-slot").FillWidth().Shrink(0)
	lastLabel := ui.Local(slot, "label", func() string { return "" })
	if a.historyOpen && a.historyDetail != nil {
		when := formatHistoryBannerTime(a.historyDetail.CreatedAt, time.Now())
		*lastLabel = fmt.Sprintf("Viewing %s · Read-only", when)
	}
	label := *lastLabel
	if label == "" {
		return
	}

	_, drawerEdge := floatingDrawerInsets()
	diffOn := a.historyUI().diffMode
	slot.Padding(6, HistoryDrawerW+drawerEdge+16, 6, 16).Children(func() {
		banner := ui.Row(c).Key("history-preview-banner").
			FillWidth().
			Height(HistoryBannerH).
			Padding(0, 10, 0, 14).
			Gap(8).
			AlignItems(ui.Center).
			Shrink(0)
		design.ApplyLiquidGlass(c, banner, design.GlassPopover, design.SurfaceRadiusPopover())
		banner.Children(func() {
			design.InRaised(func() {
				design.Icon(c, "history", 15, design.ColorMutedForeground())
				ui.Text(c, label).
					SingleLine().
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					FontWeight(500).
					TextColor(design.ColorForeground())

				diffEl := design.GhostButton("history-banner-diff").
					Size(design.ButtonSm).
					Icon("columns-2").
					Label("Diff").
					Selected(diffOn).
					Tooltip("Compare snapshot with current version").
					OnClick(func() {
						hst := a.historyUI()
						hst.diffMode = !hst.diffMode
						hst.diffShowAll = false
						hst.diffScroll = ui.ScrollState{}
						a.st.Invalidate()
					}).
					Render(c)

				backEl := design.OutlineButton("history-banner-back").
					Size(design.ButtonSm).
					Label("Back to current").
					OnClick(func() { a.exitHistoryPreview() }).
					Render(c)

				restEl := design.PrimaryButton("history-banner-restore").
					Size(design.ButtonSm).
					Label("Restore this version").
					OnClick(func() { a.restoreSelectedHistoryRevision() }).
					Render(c)

				if diffEl.Pressed() || backEl.Pressed() || restEl.Pressed() {
					a.historyBannerPressed = true
				}
			})
		})
	})
}

func splitHistoryDiffLines(md, plain string) []string {
	src := strings.ReplaceAll(strings.ReplaceAll(md, "\r\n", "\n"), "\r", "\n")
	if strings.TrimSpace(src) == "" && strings.TrimSpace(plain) != "" {
		src = strings.ReplaceAll(strings.ReplaceAll(plain, "\r\n", "\n"), "\r", "\n")
	}
	src = strings.TrimRight(src, "\n")
	if src == "" {
		return nil
	}
	return strings.Split(src, "\n")
}

// computeHistoryLineDiff compares baseLines (current note) to targetLines (selected snapshot),
// emitting removed lines (−, present only in current) and added lines (+, restored by snapshot).
func computeHistoryLineDiff(baseLines, targetLines []string) ([]historyDiffLine, int, int) {
	prefix := 0
	for prefix < len(baseLines) && prefix < len(targetLines) && baseLines[prefix] == targetLines[prefix] {
		prefix++
	}
	baseEnd := len(baseLines)
	targetEnd := len(targetLines)
	for baseEnd > prefix && targetEnd > prefix && baseLines[baseEnd-1] == targetLines[targetEnd-1] {
		baseEnd--
		targetEnd--
	}

	out := make([]historyDiffLine, 0, max(len(baseLines), len(targetLines)))
	for i := 0; i < prefix; i++ {
		out = append(out, historyDiffLine{kind: historyDiffEqual, text: baseLines[i]})
	}

	midBase := baseLines[prefix:baseEnd]
	midTarget := targetLines[prefix:targetEnd]
	m, n := len(midBase), len(midTarget)
	added, removed := 0, 0

	if m == 0 || n == 0 || m*n > 250000 {
		for _, ln := range midBase {
			out = append(out, historyDiffLine{kind: historyDiffRemoved, text: ln})
			removed++
		}
		for _, ln := range midTarget {
			out = append(out, historyDiffLine{kind: historyDiffAdded, text: ln})
			added++
		}
	} else {
		cols := n + 1
		dp := make([]int32, (m+1)*cols)
		for i := m - 1; i >= 0; i-- {
			row := i * cols
			nextRow := (i + 1) * cols
			for j := n - 1; j >= 0; j-- {
				if midBase[i] == midTarget[j] {
					dp[row+j] = dp[nextRow+j+1] + 1
				} else if dp[nextRow+j] >= dp[row+j+1] {
					dp[row+j] = dp[nextRow+j]
				} else {
					dp[row+j] = dp[row+j+1]
				}
			}
		}
		i, j := 0, 0
		for i < m && j < n {
			if midBase[i] == midTarget[j] {
				out = append(out, historyDiffLine{kind: historyDiffEqual, text: midBase[i]})
				i++
				j++
			} else if dp[(i+1)*cols+j] >= dp[i*cols+j+1] {
				out = append(out, historyDiffLine{kind: historyDiffRemoved, text: midBase[i]})
				removed++
				i++
			} else {
				out = append(out, historyDiffLine{kind: historyDiffAdded, text: midTarget[j]})
				added++
				j++
			}
		}
		for ; i < m; i++ {
			out = append(out, historyDiffLine{kind: historyDiffRemoved, text: midBase[i]})
			removed++
		}
		for ; j < n; j++ {
			out = append(out, historyDiffLine{kind: historyDiffAdded, text: midTarget[j]})
			added++
		}
	}

	for i := baseEnd; i < len(baseLines); i++ {
		out = append(out, historyDiffLine{kind: historyDiffEqual, text: baseLines[i]})
	}
	return out, added, removed
}

func (a *App) renderHistoryDiffView(c *ui.Context, note *noteops.NoteDetail, colMaxW float32, fullWidth bool, rightOverlayW float32) {
	rev := a.historyDetail
	if note == nil || rev == nil {
		return
	}
	a.mu.Lock()
	curVer := a.noteContentVer
	curTitle := a.noteTitle
	curJSON := a.notePendingJSON
	if len(curJSON) == 0 {
		curJSON = a.noteLastSavedJSON
	}
	a.mu.Unlock()
	if len(bytes.TrimSpace(curJSON)) == 0 {
		curJSON = note.ContentJSON
	}

	hst := a.historyUI()
	if hst.diffNoteID != note.ID || hst.diffRevID != rev.ID || hst.diffCurVer != curVer || hst.diffCurTitle != curTitle {
		curMD := tiptap.DocToMarkdown(curJSON)
		revMD := rev.Markdown
		if revMD == "" && len(bytes.TrimSpace(rev.ContentJSON)) > 0 {
			revMD = tiptap.DocToMarkdown(rev.ContentJSON)
		}
		lines, added, removed := computeHistoryLineDiff(
			splitHistoryDiffLines(curMD, note.PlainText),
			splitHistoryDiffLines(revMD, rev.PlainText),
		)
		hst.diffNoteID = note.ID
		hst.diffRevID = rev.ID
		hst.diffCurVer = curVer
		hst.diffCurTitle = curTitle
		hst.diffLines = lines
		hst.diffAdded = added
		hst.diffRemoved = removed
	}

	curDispTitle := noteDisplayTitle(curTitle, note.Excerpt)
	revDispTitle := noteDisplayTitle(rev.Title, rev.Excerpt)
	titleChanged := curDispTitle != revDispTitle
	hasChanges := titleChanged || hst.diffAdded > 0 || hst.diffRemoved > 0

	rightPad := max(float32(24), rightOverlayW)
	sc := ui.Scroll(c).Key("history-diff-scroll").TrackScroll(&hst.diffScroll).Fill()
	design.ApplyScrollbar(sc, 0)
	sc.Children(func() {
		ui.Column(c).Key("history-diff-outer").
			FillWidth().
			AlignItems(ui.Center).
			Padding(20, rightPad, 48, 24).
			Children(func() {
				col := ui.Column(c).Key("history-diff-col").FillWidth().Gap(12)
				if !fullWidth && colMaxW > 0 {
					col.MaxWidth(colMaxW)
				}
				col.Children(func() {
					// Summary header row
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
						when := formatHistoryBannerTime(rev.CreatedAt, time.Now())
						ui.Text(c, fmt.Sprintf("Current → Snapshot (%s)", when)).
							SingleLine().
							Shrink(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							FontWeight(500).
							TextColor(design.ColorMutedForeground())
						ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
							if hst.diffAdded > 0 {
								ui.Text(c, fmt.Sprintf("+%d", hst.diffAdded)).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FontWeight(600).
									TextColor(design.ColorSuccess())
							}
							if hst.diffRemoved > 0 {
								ui.Text(c, fmt.Sprintf("−%d", hst.diffRemoved)).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FontWeight(600).
									TextColor(design.ColorDestructive())
							}
							if hasChanges && len(hst.diffLines) > 12 {
								toggleLbl := "Full text"
								if hst.diffShowAll {
									toggleLbl = "Changes only"
								}
								design.GhostButton("history-diff-context-toggle").
									Size(design.ButtonXs).
									Label(toggleLbl).
									OnClick(func() {
										hst.diffShowAll = !hst.diffShowAll
										a.st.Invalidate()
									}).
									Render(c)
							}
						})
					})

					renderDiffRow := func(key string, kind historyDiffKind, text string, isTitle bool) {
						prefix := " "
						bg := ui.Transparent
						stripe := ui.Transparent
						prefixCol := design.Alpha(design.ColorMutedForeground(), 0.55)
						textCol := design.ColorMutedForeground()
						switch kind {
						case historyDiffAdded:
							prefix = "+"
							bg = design.ColorSuccessSoft()
							stripe = design.ColorSuccess()
							prefixCol = design.ColorSuccess()
							textCol = design.ColorForeground()
						case historyDiffRemoved:
							prefix = "−"
							bg = design.ColorDestructiveSoft()
							stripe = design.ColorDestructive()
							prefixCol = design.ColorDestructive()
							textCol = design.ColorForeground()
						}
						fontSize := float32(13)
						lineH := float32(20)
						weight := 400
						padV := float32(3)
						if isTitle {
							fontSize = 16
							lineH = 23
							weight = 600
							padV = 6
						}
						displayText := text
						if displayText == "" {
							displayText = " "
						}
						ui.Row(c).Key(key).
							FillWidth().
							Padding(padV, 12, padV, 10).
							Gap(10).
							AlignItems(ui.Start).
							Background(bg).
							BorderWidth(0, 0, 0, 2.5).
							BorderColor(stripe).
							Children(func() {
								ui.Text(c, prefix).
									SingleLine().
									Width(12).
									Shrink(0).
									Font(theme.UIFamily()).
									FontSize(fontSize).
									FixedLineHeight(lineH).
									FontWeight(600).
									TextColor(prefixCol)
								ui.Text(c, displayText).
									Grow(1).
									Shrink(1).
									MinWidth(0).
									Font(theme.UIFamily()).
									FontSize(fontSize).
									FixedLineHeight(lineH).
									FontWeight(weight).
									TextColor(textCol)
							})
					}

					card := ui.Column(c).Key("history-diff-card").
						FillWidth().
						Padding(8, 0).
						Gap(0).
						Clip()
					design.ApplyLiquidGlass(c, card, design.GlassCard, design.SurfaceRadiusIsland)
					card.Children(func() {
						if !hasChanges {
							ui.Row(c).FillWidth().Center().Padding(28, 16).Gap(8).Children(func() {
								design.Icon(c, "check", 15, design.ColorMutedForeground())
								ui.Text(c, "No text differences from the current version.").
									Font(theme.UIFamily()).
									FontSize(design.TextSM).
									TextColor(design.ColorMutedForeground())
							})
							return
						}
						if titleChanged {
							renderDiffRow("hist-diff-title-rm", historyDiffRemoved, curDispTitle, true)
							renderDiffRow("hist-diff-title-add", historyDiffAdded, revDispTitle, true)
							ui.Box(c).FillWidth().Height(1).Margin(4, 0).Background(design.ColorSurfaceRim())
						}
						lines := hst.diffLines
						const contextLines = 3
						showAll := hst.diffShowAll
						for i := 0; i < len(lines); {
							if !showAll && lines[i].kind == historyDiffEqual {
								j := i
								for j < len(lines) && lines[j].kind == historyDiffEqual {
									j++
								}
								runLen := j - i
								lead := contextLines
								if i == 0 {
									lead = 0
								}
								trail := contextLines
								if j == len(lines) {
									trail = 0
								}
								if runLen > lead+trail+1 {
									for k := i; k < i+lead; k++ {
										renderDiffRow(fmt.Sprintf("hist-diff-ln-%d", k), lines[k].kind, lines[k].text, false)
									}
									skipped := runLen - lead - trail
									ui.Row(c).Key(fmt.Sprintf("hist-diff-skip-%d", i)).
										FillWidth().
										Padding(4, 14).
										Background(design.ColorWashHover()).
										Children(func() {
											ui.Text(c, fmt.Sprintf("… %d unchanged lines", skipped)).
												SingleLine().
												Font(theme.UIFamily()).
												FontSize(11).
												TextColor(design.ColorMutedForeground())
										})
									for k := j - trail; k < j; k++ {
										renderDiffRow(fmt.Sprintf("hist-diff-ln-%d", k), lines[k].kind, lines[k].text, false)
									}
									i = j
									continue
								}
							}
							renderDiffRow(fmt.Sprintf("hist-diff-ln-%d", i), lines[i].kind, lines[i].text, false)
							i++
						}
					})
				})
			})
	})
}

// renderHistoryDrawer renders Mote's right-docked 320pt floating Version History panel
// grouping snapshots by day with in-place preview and one-click restore.
func (a *App) renderHistoryDrawer(c *ui.Context, _ state.WorkspaceSnapshot) {
	if !a.historyOpen {
		return
	}
	now := time.Now()

	ui.Overlay(c, func() {
		// Persistent docked right-side panel: never auto-closes when clicking/copying inside the
		// previewed document (explicitly dismissible via header × button or Esc).
		drawer := design.NewDrawer("history-drawer").
			Width(HistoryDrawerW).
			Transition(design.TransitionDrawerRight()).
			Render(c, func(c *ui.Context) {
				// Header
				ui.Row(c).Key("history-hdr").
					FillWidth().
					Padding(12, 12, 10, 14).
					Gap(6).
					AlignItems(ui.Center).
					Justify(ui.SpaceBetween).
					BorderWidth(0, 0, 1, 0).
					BorderColor(design.ColorBorder()).
					Shrink(0).
					Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
							design.Icon(c, "history", 15, design.ColorForeground())
							ui.Text(c, "Version history").
								SingleLine().
								Shrink(1).
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(15).
								FontWeight(600).
								TextColor(design.ColorForeground())
							if len(a.historyList) > 0 {
								renderDrawerCountPill(c, len(a.historyList))
							}
						})
						ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
							design.GhostButton("history-save-snapshot").
								Size(design.ButtonXs).
								Icon("bookmark").
								Label("Save").
								Tooltip("Save snapshot").
								OnClick(func() { a.saveManualHistorySnapshot() }).
								Render(c).
								Label("Save snapshot")
							design.GhostButton("history-close").
								Size(design.ButtonXs).
								Icon("x").
								Tooltip("Close version history (Esc)").
								OnClick(func() { a.closeHistory() }).
								Render(c).
								Label("Close")
						})
					})

				// Snapshot timeline grouped by day
				if len(a.historyList) == 0 {
					ui.Column(c).Key("history-empty").
						FillWidth().
						Grow(1).
						Center().
						Padding(24).
						Gap(8).
						Children(func() {
							design.Icon(c, "history", 26, design.ColorMutedForeground())
							ui.Text(c, "No saved versions yet").
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								FontWeight(500).
								TextColor(design.ColorForeground())
							ui.Text(c, "Snapshots are saved automatically as you edit so you can preview and restore them anytime.").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FixedLineHeight(18).
								TextColor(design.ColorMutedForeground())
							ui.Box(c).Padding(4, 0, 0, 0).Children(func() {
								design.OutlineButton("history-empty-save-snapshot").
									Size(design.ButtonSm).
									Icon("bookmark").
									Label("Save snapshot").
									OnClick(func() { a.saveManualHistorySnapshot() }).
									Render(c)
							})
						})
				} else {
					hst := a.historyUI()
					entries, totalH := hst.getFlatEntries(a.historyNoteID, a.historyList, now)
					sc := ui.Scroll(c).Key("history-list").TrackScroll(&hst.scroll).Grow(1).Shrink(1).MinHeight(0).FillWidth()
					if vh := sc.Bounds().H; vh > 0 {
						hst.viewportH = vh
					} else if _, winH := c.Size(); winH > 0 {
						hst.viewportH = max(240, winH-HeaderH-96)
					} else {
						hst.viewportH = 560
					}
					design.ApplyScrollbar(sc, 0)

					renderEntry := func(entry historyFlatEntry) {
						if entry.isHeader {
							ui.Text(c, entry.dayLabel).
								SingleLine().
								Padding(8, 8, 4, 8).
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(design.ColorMutedForeground())
							return
						}
						r := a.historyList[entry.revIdx]
						m := hst.revMeta(r)
						selected := r.ID == a.historySelectedID
						row := ui.ButtonBase(c.Key("hist-row-"+r.ID)).
							Label(m.dateTime).
							FillWidth().
							Padding(8, 10).
							Radius(design.G.MenuRowR).
							Column().
							Gap(4).
							AlignItems(ui.Stretch).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							OnClick(func() {
								if !selected {
									a.selectHistoryRevision(a.historyNoteID, r.ID)
								}
							})
						if selected {
							row.Background(design.ColorWashActive())
							if a.historyScrollToSelected {
								row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
								a.historyScrollToSelected = false
							}
						} else if row.Hovered() {
							row.Background(design.ColorWashHover())
						}

						row.Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
								weight := 400
								if selected {
									weight = 600
								}
								ui.Row(c).Gap(5).AlignItems(ui.Center).Grow(1).Shrink(1).MinWidth(0).Children(func() {
									ui.Text(c, m.hhmm).
										SingleLine().
										Shrink(0).
										Font(theme.UIFamily()).
										FontSize(design.TextSM).
										FontWeight(weight).
										TextColor(design.ColorForeground())
									metaText := m.wordSuffix
									metaCol := design.ColorMutedForeground()
									if entry.deltaLabel != "" {
										metaText = "· " + entry.deltaLabel
										if entry.deltaSign > 0 {
											metaCol = design.ColorSuccess()
										} else if entry.deltaSign < 0 {
											metaCol = design.ColorWarning()
										}
									}
									ui.Text(c, metaText).
										SingleLine().
										Shrink(1).
										Font(theme.UIFamily()).
										FontSize(11).
										TextColor(metaCol)
								})
								if m.isConflict {
									badgeBg := design.ColorWarningSoft()
									badgeFg := design.ColorWarning()
									badgeBd := design.Alpha(design.ColorWarningIcon(), 0.38)
									ui.Row(c).Key("hist-conflict-badge-"+r.ID).
										Shrink(0).
										Padding(1, 6).
										Radius(design.RadiusPill).
										Background(badgeBg).
										Border(0.75, badgeBd).
										AlignItems(ui.Center).
										Gap(3).
										Children(func() {
											design.Icon(c, "triangle-alert", 10.5, badgeFg)
											ui.Text(c, m.reasonLabel).
												SingleLine().
												Font(theme.UIFamily()).
												FontSize(10.5).
												FontWeight(600).
												TextColor(badgeFg)
										})
								} else if m.showBadge {
									design.NewBadge(m.reasonLabel).Render(c)
								}
							})
							ui.Text(c, m.title).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorForeground())
							if m.hasExcerpt {
								ui.Text(c, m.excerptShort).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									TextColor(design.ColorMutedForeground())
							}
						})
					}

					sc.Children(func() {
						if len(a.historyList) > historyVirtThreshold && len(entries) > 0 {
							scrollY := hst.scroll.Y - 6
							if scrollY < 0 {
								scrollY = 0
							}
							firstIdx := sort.Search(len(entries), func(i int) bool {
								return entries[i].yOffset+entries[i].height >= scrollY
							}) - historyVirtOverscan
							if firstIdx < 0 {
								firstIdx = 0
							}
							visBottom := scrollY + hst.viewportH
							lastIdx := sort.Search(len(entries), func(i int) bool {
								return entries[i].yOffset > visBottom
							}) + historyVirtOverscan
							if lastIdx > len(entries) {
								lastIdx = len(entries)
							}
							if firstIdx > lastIdx {
								firstIdx = lastIdx
							}
							selEntryIdx := -1
							if a.historyScrollToSelected && a.historySelectedID != "" {
								for i, e := range entries {
									if !e.isHeader && a.historyList[e.revIdx].ID == a.historySelectedID {
										selEntryIdx = i
										break
									}
								}
							}
							ui.Column(c).FillWidth().Padding(6, 6, 12, 6).Gap(0).Children(func() {
								var cursorY float32
								emitSpacer := func(key string, toY float32) {
									if h := toY - cursorY; h > 0 {
										ui.Box(c).Key(key).FillWidth().Height(h).Shrink(0)
										cursorY = toY
									}
								}
								if selEntryIdx >= 0 && selEntryIdx < firstIdx {
									se := entries[selEntryIdx]
									emitSpacer("hist-virt-top-pre", se.yOffset)
									renderEntry(se)
									cursorY = se.yOffset + se.height
								}
								if firstIdx < lastIdx {
									emitSpacer("hist-virt-top", entries[firstIdx].yOffset)
									ui.Column(c).FillWidth().Gap(historyRowGap).Children(func() {
										for i := firstIdx; i < lastIdx; i++ {
											renderEntry(entries[i])
										}
									})
									last := entries[lastIdx-1]
									cursorY = last.yOffset + last.height
								}
								if selEntryIdx >= lastIdx && selEntryIdx < len(entries) {
									se := entries[selEntryIdx]
									emitSpacer("hist-virt-bot-pre", se.yOffset)
									renderEntry(se)
									cursorY = se.yOffset + se.height
								}
								emitSpacer("hist-virt-bot", totalH)
							})
							return
						}

						ui.Column(c).FillWidth().Padding(6, 6, 12, 6).Gap(historyRowGap).Children(func() {
							for _, entry := range entries {
								renderEntry(entry)
							}
						})
					})
				}

			})

		drawerTop, drawerEdge := floatingDrawerInsets()
		drawer.Absolute().
			Top(drawerTop).
			Right(drawerEdge).
			Bottom(drawerEdge).
			Clip().
			Focusable().
			FocusRing(false)
		if a.historyFocusDrawer {
			drawer.Focus()
			a.historyFocusDrawer = false
		}
		// Scope ↑/↓ strictly to the focused drawer so live note editing after "Back to current" is never hijacked.
		stepUp := drawer.Shortcut(0, ui.KeyUp)
		stepDown := drawer.Shortcut(0, ui.KeyDown)
		if (stepUp || stepDown) && len(a.historyList) > 0 {
			curIdx := -1
			for i, rev := range a.historyList {
				if rev.ID == a.historySelectedID {
					curIdx = i
					break
				}
			}
			nextIdx := 0
			if curIdx < 0 {
				if stepUp {
					nextIdx = len(a.historyList) - 1
				}
			} else if stepDown {
				nextIdx = min(len(a.historyList)-1, curIdx+1)
			} else {
				nextIdx = max(0, curIdx-1)
			}
			if nextIdx >= 0 && nextIdx < len(a.historyList) && a.historyList[nextIdx].ID != a.historySelectedID {
				a.historyScrollToSelected = true
				a.selectHistoryRevision(a.historyNoteID, a.historyList[nextIdx].ID)
			}
		}
	})
}
