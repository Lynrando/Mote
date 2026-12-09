package shell

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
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

type historyDrawerState struct {
	scroll      ui.ScrollState
	viewportH   float32
	metaByRevID map[string]historyRevMeta
	flatNoteID  string
	flatCount   int
	flatFirstID string
	flatLastID  string
	flatToday   string
	flatEntries []historyFlatEntry
	flatTotalH  float32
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

func (hst *historyDrawerState) reset() {
	hst.scroll = ui.ScrollState{}
	clear(hst.metaByRevID)
	hst.flatNoteID = ""
	hst.flatCount = 0
	hst.flatFirstID = ""
	hst.flatLastID = ""
	hst.flatToday = ""
	hst.flatEntries = hst.flatEntries[:0]
	hst.flatTotalH = 0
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
	m := historyRevMeta{
		dayKey:       formatDayKey(r.CreatedAt),
		dateTime:     formatDateTime(r.CreatedAt),
		hhmm:         formatHHMM(r.CreatedAt),
		wordCount:    revisionWordCount(r.PlainText, r.Excerpt),
		wordSuffix:   "· " + revisionWordCountLabel(r.PlainText, r.Excerpt),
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
			deltaLbl, deltaSign = formatHistoryWordDelta(m.wordCount, prevMeta.wordCount)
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

func (a *App) exitHistoryPreview() {
	a.historySelectedID = ""
	a.historyDetail = nil
	a.st.Invalidate()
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
	restored, err := ops.RestoreNoteRevision(context.Background(), noteID, revID)
	if err != nil {
		a.ToastError("Failed to restore version", err.Error())
		return
	}
	// RestoreNoteRevision records the pre-restore note as the newest "before_restore" snapshot.
	var backupRevID string
	if revs, listErr := ops.ListNoteRevisions(context.Background(), noteID); listErr == nil {
		for _, r := range revs {
			if strings.EqualFold(strings.TrimSpace(r.Reason), "before_restore") {
				backupRevID = r.ID
				break
			}
		}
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

func formatHistoryWordDelta(cur, prev int) (string, int) {
	delta := cur - prev
	switch {
	case delta == 0:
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
	slot.Children(func() {
		banner := ui.Row(c).Key("history-preview-banner").
			FillWidth().
			Height(HistoryBannerH).
			Padding(0, HistoryDrawerW+drawerEdge+16, 0, 16).
			Gap(10).
			AlignItems(ui.Center).
			Background(design.ColorMuted()).
			BorderWidth(0, 0, 1, 0).
			BorderColor(design.ColorBorder()).
			Shrink(0)
		banner.Children(func() {
			design.Icon(c, "history", 15, design.ColorMutedForeground())
			ui.Text(c, label).
				SingleLine().
				Grow(1).
				MinWidth(0).
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				FontWeight(500).
				TextColor(design.ColorForeground())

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

			if backEl.Pressed() || restEl.Pressed() {
				a.historyBannerPressed = true
			}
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
		drawer := design.NewPopover("history-drawer").
			Width(HistoryDrawerW).
			Transition(design.TransitionDrawerRight()).
			Render(c, func(c *ui.Context) {
				// Header
				ui.Row(c).Key("history-hdr").
					FillWidth().
					Padding(12, 12, 10, 14).
					AlignItems(ui.Center).
					Justify(ui.SpaceBetween).
					BorderWidth(0, 0, 1, 0).
					BorderColor(design.ColorBorder()).
					Shrink(0).
					Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							design.Icon(c, "history", 15, design.ColorForeground())
							ui.Text(c, "Version history").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(15).
								FontWeight(600).
								TextColor(design.ColorForeground())
							if len(a.historyList) > 0 {
								renderDrawerCountPill(c, len(a.historyList))
							}
						})
						design.GhostButton("history-close").
							Size(design.ButtonXs).
							Icon("x").
							Tooltip("Close version history (Esc)").
							OnClick(func() { a.closeHistory() }).
							Render(c).
							Label("Close")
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
							row.Background(design.ColorAccent())
							if a.historyScrollToSelected {
								row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
								a.historyScrollToSelected = false
							}
						} else if row.Hovered() {
							row.Background(design.ColorAccentHover())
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
