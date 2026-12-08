package shell

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
)

// Route represents the top-level shell route rendered by App.MainView.
type Route uint8

const (
	RouteHome Route = iota
	RouteFolder
	RouteNote
	RouteWhiteboard
	RouteCollection
	RouteSettings
	RouteHidden
)

// Mote shell geometry constants (matching mote/src/app.rs & sidebar.rs).
const (
	HeaderH          float32 = 54
	HeaderActionsGap float32 = 4

	SBX       float32 = 10
	SBRowH    float32 = 32
	SBRowR    float32 = 9
	SBRowGap  float32 = 2
	SBIndent  float32 = 14
	SBRowIcon float32 = 18

	NoteStandardMaxW float32 = contracts.WidthStandard
	NoteWideMaxW     float32 = contracts.WidthWide

	HistoryDrawerW float32 = 320
	HistoryBannerH float32 = 40
)

// ImportFile represents a local Markdown or Zip file loaded for import without external UI library types.
type ImportFile struct {
	Name string
	Path string
	Data []byte
}

// ReadAll returns the in-memory bytes or reads from Path if Data is empty.
func (f ImportFile) ReadAll() ([]byte, error) {
	if len(f.Data) > 0 {
		return f.Data, nil
	}
	if strings.TrimSpace(f.Path) == "" {
		return nil, nil
	}
	return os.ReadFile(f.Path)
}

func strPtr(s string) *string { return &s }

func ptrStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func clampSidebarWidthForWindow(w, winW float32) float32 {
	if w <= 0 {
		w = theme.SidebarWidth
	}
	maxW := theme.SidebarMax
	if winW > 0 {
		avail := winW - theme.SidebarMinContent
		if avail < theme.SidebarMin {
			avail = theme.SidebarMin
		}
		if avail < maxW {
			maxW = avail
		}
	}
	if w < theme.SidebarMin {
		return theme.SidebarMin
	}
	if w > maxW {
		return maxW
	}
	return w
}

// NoteColumnMaxWidth returns the Mote reading column width in DIPs for pageWidth
// ("standard" -> 720, "wide" -> 960, "full" -> 0 meaning 100%).
func NoteColumnMaxWidth(pageWidth string) float32 {
	switch state.NormalizePageWidth(pageWidth) {
	case state.PageWidthFull:
		return 0
	case state.PageWidthWide:
		return NoteWideMaxW
	default:
		return NoteStandardMaxW
	}
}

func truncateRunes(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	rs := []rune(strings.TrimSpace(s))
	if len(rs) <= maxLen {
		return string(rs)
	}
	if maxLen <= 1 {
		return "…"
	}
	return string(rs[:maxLen-1]) + "…"
}

func noteDisplayTitle(title, excerpt string) string {
	if t := strings.TrimSpace(title); t != "" {
		return t
	}
	if ex := strings.TrimSpace(excerpt); ex != "" {
		for _, line := range strings.Split(strings.ReplaceAll(ex, "\r\n", "\n"), "\n") {
			if l := strings.TrimSpace(line); l != "" {
				return truncateRunes(l, 48)
			}
		}
	}
	return "Untitled"
}

func whiteboardDisplayTitle(title string) string {
	if t := strings.TrimSpace(title); t != "" {
		return t
	}
	return "Untitled"
}

func formatItemCount(n int) string {
	if n == 1 {
		return "1 item"
	}
	return fmt.Sprintf("%d items", n)
}

func formatElementCount(n int) string {
	if n == 1 {
		return "1 element"
	}
	return fmt.Sprintf("%d elements", n)
}

func formatRelativeTime(ms int64) string {
	if ms <= 0 {
		return ""
	}
	t := time.UnixMilli(ms)
	diff := time.Since(t)
	if diff < 0 {
		diff = 0
	}
	switch {
	case diff < time.Minute:
		return "Just now"
	case diff < time.Hour:
		return fmt.Sprintf("%dm ago", int(diff.Minutes()))
	case diff < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(diff.Hours()))
	case diff < 48*time.Hour:
		return "Yesterday"
	case diff < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(diff.Hours()/24))
	default:
		return t.Format("2006-01-02")
	}
}

func formatDateTime(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("2006-01-02 15:04")
}

func formatDate(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	return time.UnixMilli(ms).Format("2006-01-02")
}

func formatHHMM(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("15:04")
}

func formatDayKey(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("2006-01-02")
}

func formatDayLabel(ms int64, now time.Time) string {
	if ms <= 0 {
		return "Unknown date"
	}
	t := time.UnixMilli(ms)
	today := now.Format("2006-01-02")
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	key := t.Format("2006-01-02")
	switch key {
	case today:
		return "Today"
	case yesterday:
		return "Yesterday"
	default:
		return key
	}
}

func isCJKRune(r rune) bool {
	return (r >= 0x3400 && r <= 0x4dbf) ||
		(r >= 0x4e00 && r <= 0x9fff) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0x20000 && r <= 0x2fa1f) ||
		(r >= 0x3040 && r <= 0x30ff) ||
		(r >= 0xac00 && r <= 0xd7af)
}

// countWords counts CJK characters/full-width marks as 1 each and Latin/digit runs as 1 word
// (matching mote/src/docinfo.rs).
func countWords(s string) int {
	n := 0
	inWord := false
	for _, r := range s {
		wordy := (unicode.IsLetter(r) || unicode.IsDigit(r)) && !isCJKRune(r)
		if !wordy && inWord && (r == '\'' || r == '’' || r == '-' || r == '.' || r == '_') {
			wordy = true
		}
		if wordy {
			if !inWord {
				n++
			}
			inWord = true
			continue
		}
		inWord = false
		if unicode.IsSpace(r) || r < 0x80 || r == '\ufffc' {
			continue
		}
		n++
	}
	return n
}

// countChars counts all visible non-whitespace characters (matching mote/src/docinfo.rs).
func countChars(s string) int {
	n := 0
	for _, r := range s {
		if !unicode.IsSpace(r) && r != '\ufffc' {
			n++
		}
	}
	return n
}

func formatByteSize(n int64) string {
	const k = 1024.0
	f := float64(n)
	switch {
	case f < k:
		return fmt.Sprintf("%d B", n)
	case f < k*k:
		return fmt.Sprintf("%.2f KB", f/k)
	case f < k*k*k:
		return fmt.Sprintf("%.2f MB", f/(k*k))
	default:
		return fmt.Sprintf("%.2f GB", f/(k*k*k))
	}
}

func defaultExportDir(dataDir string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dl := filepath.Join(home, "Downloads")
		if st, err := os.Stat(dl); err == nil && st.IsDir() {
			return dl
		}
	}
	if strings.TrimSpace(dataDir) != "" {
		dir := filepath.Join(dataDir, "exports")
		_ = os.MkdirAll(dir, 0o755)
		return dir
	}
	return os.TempDir()
}

func sanitizeFilename(name, fallback string) string {
	clean := strings.TrimSpace(name)
	replacer := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_")
	clean = strings.TrimSpace(replacer.Replace(clean))
	if clean == "" {
		return fallback
	}
	return clean
}

// folderTreeNode models one hierarchical folder in the Calm sidebar tree.
type folderTreeNode struct {
	Info     noteops.FolderInfo
	Children []*folderTreeNode
	Notes    []noteops.NoteSummary
	Boards   []model.WhiteboardSummary
}

type workspaceTree struct {
	RootFolders []*folderTreeNode
	RootNotes   []noteops.NoteSummary
	RootBoards  []model.WhiteboardSummary
	ByID        map[string]*folderTreeNode
}

func buildWorkspaceTree(
	folders []noteops.FolderInfo,
	notes []noteops.NoteSummary,
	boards []model.WhiteboardSummary,
) workspaceTree {
	byID := make(map[string]*folderTreeNode, len(folders))
	for _, f := range folders {
		if f.DeletedAt != nil {
			continue
		}
		byID[f.ID] = &folderTreeNode{Info: f}
	}

	var roots []*folderTreeNode
	for _, f := range folders {
		if f.DeletedAt != nil {
			continue
		}
		node := byID[f.ID]
		if f.ParentID != nil && *f.ParentID != "" {
			if parent, ok := byID[*f.ParentID]; ok {
				parent.Children = append(parent.Children, node)
				continue
			}
		}
		roots = append(roots, node)
	}

	var rootNotes []noteops.NoteSummary
	for _, n := range notes {
		if n.DeletedAt != nil || n.DatabaseID != nil {
			continue
		}
		if n.FolderID != nil && *n.FolderID != "" {
			if node, ok := byID[*n.FolderID]; ok {
				node.Notes = append(node.Notes, n)
				continue
			}
		}
		rootNotes = append(rootNotes, n)
	}

	var rootBoards []model.WhiteboardSummary
	for _, wb := range boards {
		if wb.DeletedAt != nil || wb.IsEmbedded {
			continue
		}
		if wb.FolderID != nil && *wb.FolderID != "" {
			if node, ok := byID[*wb.FolderID]; ok {
				node.Boards = append(node.Boards, wb)
				continue
			}
		}
		rootBoards = append(rootBoards, wb)
	}

	sortFolders := func(list []*folderTreeNode) {
		sort.Slice(list, func(i, j int) bool {
			if list[i].Info.SortOrder != list[j].Info.SortOrder {
				return list[i].Info.SortOrder < list[j].Info.SortOrder
			}
			return strings.ToLower(list[i].Info.Name) < strings.ToLower(list[j].Info.Name)
		})
	}
	sortFolders(roots)
	for _, node := range byID {
		sortFolders(node.Children)
	}

	return workspaceTree{
		RootFolders: roots,
		RootNotes:   rootNotes,
		RootBoards:  rootBoards,
		ByID:        byID,
	}
}

func folderBreadcrumbChain(folders []noteops.FolderInfo, folderID string) []noteops.FolderInfo {
	if strings.TrimSpace(folderID) == "" || len(folders) == 0 {
		return nil
	}
	if len(folders) <= 32 {
		var rev []noteops.FolderInfo
		cur := folderID
		for cur != "" {
			seen := false
			for i := range rev {
				if rev[i].ID == cur {
					seen = true
					break
				}
			}
			if seen {
				break
			}
			found := false
			for i := range folders {
				if folders[i].ID == cur {
					rev = append(rev, folders[i])
					if folders[i].ParentID == nil {
						cur = ""
					} else {
						cur = *folders[i].ParentID
					}
					found = true
					break
				}
			}
			if !found {
				break
			}
		}
		for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
			rev[i], rev[j] = rev[j], rev[i]
		}
		return rev
	}
	byID := make(map[string]noteops.FolderInfo, len(folders))
	for _, f := range folders {
		byID[f.ID] = f
	}
	return folderBreadcrumbChainFromMap(byID, folderID)
}

func folderBreadcrumbChainFromMap(byID map[string]noteops.FolderInfo, folderID string) []noteops.FolderInfo {
	if strings.TrimSpace(folderID) == "" || len(byID) == 0 {
		return nil
	}
	var rev []noteops.FolderInfo
	cur := folderID
	for cur != "" {
		seen := false
		for i := range rev {
			if rev[i].ID == cur {
				seen = true
				break
			}
		}
		if seen {
			break
		}
		f, ok := byID[cur]
		if !ok {
			break
		}
		rev = append(rev, f)
		if f.ParentID == nil {
			break
		}
		cur = *f.ParentID
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

func currentTargetFolderID(target state.NavTarget) *string {
	if target.Kind == state.NavFolder && strings.TrimSpace(target.ID) != "" {
		id := target.ID
		return &id
	}
	return nil
}

// activeContextFolderID resolves the folder context of the current route:
// Folder -> that folder; Note/Canvas/Collection -> its containing folder (if any); otherwise root (nil).
func (a *App) activeContextFolderID() *string {
	target := a.CurrentTarget()
	if fid := currentTargetFolderID(target); fid != nil {
		return fid
	}
	if a.st == nil {
		return nil
	}
	switch target.Kind {
	case state.NavNote:
		if _, active := a.currentActiveNote(); active != nil && active.ID == target.ID && active.FolderID != nil && strings.TrimSpace(*active.FolderID) != "" {
			id := strings.TrimSpace(*active.FolderID)
			return &id
		}
		if sum, ok := a.st.FindNote(target.ID); ok && sum.FolderID != nil && strings.TrimSpace(*sum.FolderID) != "" {
			id := strings.TrimSpace(*sum.FolderID)
			return &id
		}
	case state.NavWhiteboard:
		if wb, ok := a.st.FindWhiteboard(target.ID); ok && wb.FolderID != nil && strings.TrimSpace(*wb.FolderID) != "" {
			id := strings.TrimSpace(*wb.FolderID)
			return &id
		}
	case state.NavDatabase:
		if db, ok := a.st.FindDatabase(target.ID); ok && db.FolderID != nil && strings.TrimSpace(*db.FolderID) != "" {
			id := strings.TrimSpace(*db.FolderID)
			return &id
		}
	}
	return nil
}

func unifiedDocsInFolder(allDocs []state.DocItem, folderID string, sortMode string, manualOrder []string) []state.DocItem {
	opts := state.DocFilterOptions{}
	if strings.TrimSpace(folderID) == "" {
		opts.RootOnly = true
	} else {
		opts.FolderID = folderID
	}
	docs := state.FilterUnifiedDocs(allDocs, opts)
	state.SortUnifiedDocs(docs, sortMode, manualOrder)
	return docs
}

// popoverMinTop returns the minimum top Y coordinate for floating popovers and submenus
// so upward flips never overlap the topbar or macOS traffic lights. Falls back to
// design.MenuEdge on tiny synthetic viewports so menus still fit.
func popoverMinTop(winH, wantH float32) float32 {
	minTop := design.SurfaceHeaderBottom() + 4
	if winH > 0 {
		need := min(wantH, 160)
		if need <= 0 {
			need = 120
		}
		if winH-minTop-design.MenuEdge < need {
			return design.MenuEdge
		}
	}
	return minTop
}

// floatingDrawerInsets returns the (top, right/bottom) insets for floating right-edge drawers
// (Version History, Comments) so they sit cleanly inside the workspace island below the topbar
// in Apple Glass (74pt top, 18pt right/bottom) and Minimal (64pt top, 10pt right/bottom).
func floatingDrawerInsets() (top, edge float32) {
	top = design.SurfaceHeaderBottom() + 10
	edge = 10
	if theme.IsGlassSurface() {
		edge = 18
	}
	return top, edge
}

// renderUnsavedStatusPill renders the unified semantic amber "Unsaved" badge shared across
// Collection Side-Peek and standalone External .md windows.
func renderUnsavedStatusPill(c *ui.Context, keyPrefix, tooltip string) {
	row := ui.Row(c).Key(keyPrefix + "-unsaved-badge").
		Height(20).
		Padding(0, 7, 0, 6).
		Gap(5).
		Radius(design.RadiusPill).
		Background(design.ColorWarningSoft()).
		AlignItems(ui.Center).
		Shrink(0)
	if tooltip != "" {
		row.Tooltip(tooltip)
	}
	row.Children(func() {
		ui.Box(c).Key(keyPrefix + "-unsaved-dot").
			Size(5.5, 5.5).
			Radius(2.75).
			Background(design.ColorWarningIcon()).
			Shrink(0)
		ui.Text(c, "Unsaved").
			SingleLine().
			Font(theme.UIFamily()).
			FontSize(design.TextXXS).
			FontWeight(500).
			TextColor(design.ColorWarning())
	})
}

// renderDrawerCountPill renders the unified recessed count pill for floating drawer headers.
func renderDrawerCountPill(c *ui.Context, count int) {
	ui.Row(c).
		Height(18).
		Padding(0, 6).
		Radius(design.RadiusPill).
		Background(design.ColorSurfaceRecessedOnRaised()).
		AlignItems(ui.Center).
		Children(func() {
			ui.Text(c, fmt.Sprintf("%d", count)).
				SingleLine().
				Font(theme.MonoFamily()).
				FontSize(design.TextXXS).
				FontWeight(600).
				TextColor(design.ColorMutedForeground())
		})
}

// applySecondaryWindowBackdrop paints Mote's calibrated Apple Glass ambient wash (with
// vibrancy alpha modulation) or Crafted Minimal canvas fill onto a secondary window root.
func applySecondaryWindowBackdrop(c *ui.Context, root ui.Element, isGlass, dark bool) {
	if !isGlass {
		root.Background(design.ColorBackground())
		return
	}
	alphaMul := float32(1.0)
	if c.Vibrancy() && !theme.OpaqueWindow() {
		alphaMul = 0.86
	}
	root.Draw(func(p *ui.Painter, r ui.Rect) {
		if dark {
			p.Fill(r, design.Alpha(theme.Hex(0x161a24), alphaMul), 0)
			p.FillGradient(r, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: theme.RGBF(58, 96, 174, 0.13*alphaMul), At: 0.0},
					{Color: theme.RGBF(58, 96, 174, 0.03*alphaMul), At: 0.34},
					{Color: ui.Transparent, At: 0.65},
				},
			}, 0)
			p.FillGradient(r, ui.LinearGradient{
				Angle: 225,
				Stops: []ui.GradientStop{
					{Color: theme.RGBF(108, 78, 162, 0.09*alphaMul), At: 0.0},
					{Color: ui.Transparent, At: 0.55},
				},
			}, 0)
		} else {
			p.Fill(r, design.Alpha(theme.Hex(0xfbfcfe), alphaMul), 0)
			p.FillGradient(r, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: theme.RGBF(214, 230, 250, 0.24*alphaMul), At: 0.0},
					{Color: theme.RGBF(214, 230, 250, 0.05*alphaMul), At: 0.34},
					{Color: ui.Transparent, At: 0.65},
				},
			}, 0)
			p.FillGradient(r, ui.LinearGradient{
				Angle: 225,
				Stops: []ui.GradientStop{
					{Color: theme.RGBF(230, 222, 246, 0.14*alphaMul), At: 0.0},
					{Color: ui.Transparent, At: 0.55},
				},
			}, 0)
		}
	})
}

// placePopover computes window-clamped coordinates (left, top, fitH, above) for a floating
// popover anchored to anchorRect using Mote's design.Hang and design.MenuRoom rules.
func placePopover(c *ui.Context, anchor ui.Rect, align design.MenuAlign, menuW, estH, maxH float32) (left, top, fitH float32, above bool) {
	winW, winH := c.Size()
	if winW <= 0 {
		winW = 1280
	}
	if winH <= 0 {
		winH = 800
	}
	wantH := estH
	if maxH > 0 && (wantH <= 0 || wantH > maxH) {
		wantH = maxH
	}
	pos, isAbove := design.Hang(anchor, align, wantH, design.Size{W: winW, H: winH})
	minTop := popoverMinTop(winH, wantH)
	if isAbove {
		aboveRoom := anchor.Y - design.MenuSideOffset - minTop
		belowRoom := winH - (anchor.Y + anchor.H) - design.MenuSideOffset - design.MenuEdge
		if wantH > aboveRoom && belowRoom > aboveRoom {
			isAbove = false
			pos.Y = anchor.Y + anchor.H + design.MenuSideOffset
		}
	}
	room := design.MenuRoom(pos, isAbove, winH)
	fitH = room
	if maxH > 0 && fitH > maxH {
		fitH = maxH
	}
	actualH := wantH
	if actualH <= 0 || actualH > fitH {
		actualH = fitH
	}

	left = pos.X
	if align == design.AlignEnd {
		left = pos.X - menuW
	}
	if left+menuW > winW-design.MenuEdge {
		left = winW - menuW - design.MenuEdge
	}
	if left < design.MenuEdge {
		left = design.MenuEdge
	}

	if isAbove {
		top = pos.Y - actualH
		if top < minTop {
			top = minTop
		}
	} else {
		top = pos.Y
		if top+actualH > winH-design.MenuEdge {
			top = max(minTop, winH-actualH-design.MenuEdge)
		}
	}
	if maxFit := winH - top - design.MenuEdge; maxFit >= design.MenuRowHMin && fitH > maxFit {
		fitH = maxFit
	}
	return left, top, fitH, isAbove
}

func docKindIconName(kind state.DocKind) string {
	if kind == state.DocKindWhiteboard {
		return "board"
	}
	return "doc"
}

func trafficLightsInset(c *ui.Context) float32 {
	bar := c.TitleBar()
	if bar.Left > 0 {
		return max(bar.Left+12, theme.TrafficLightsW)
	}
	return theme.TrafficLightsW
}

// shellLayoutMetrics stores pure-value geometry snapshots from the latest frame for layout verification.
type shellLayoutMetrics struct {
	sbHeaderRect   ui.Rect
	sbDocsHdrRect  ui.Rect
	sbFooterRect   ui.Rect
	topBarRect     ui.Rect
}

var (
	shellMetricsMu sync.Mutex
	shellMetricsBy = make(map[*App]*shellLayoutMetrics)
)

func (a *App) layoutMetrics() *shellLayoutMetrics {
	shellMetricsMu.Lock()
	defer shellMetricsMu.Unlock()
	m, ok := shellMetricsBy[a]
	if !ok {
		m = &shellLayoutMetrics{}
		shellMetricsBy[a] = m
	}
	return m
}
