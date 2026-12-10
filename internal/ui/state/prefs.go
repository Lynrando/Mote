package state

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

// Type aliases and constants re-exported from contracts so callers can work with
// state and contracts interchangeably without conversions.
type (
	ThemeMode         = contracts.ThemeMode
	TypographyPreset  = contracts.TypographyPreset
	TypographyMetrics = contracts.TypographyMetrics
)

const (
	ThemeSystem      = contracts.ThemeSystem
	ThemeLight       = contracts.ThemeLight
	ThemeDark        = contracts.ThemeDark
	TypographyFeishu = contracts.TypographyFeishu
	TypographyCraft  = contracts.TypographyCraft
	WidthStandard    = contracts.WidthStandard
	WidthWide        = contracts.WidthWide
)

const (
	// UIPrefsFilename is the JSON file persisted inside <data_dir> for native UI preferences.
	UIPrefsFilename = "ui_prefs.json"

	// DefaultSidebarWidth is the default Mote frameless sidebar width in DIPs.
	DefaultSidebarWidth float32 = 220
	// MinSidebarWidth is the minimum resizable sidebar width in DIPs.
	MinSidebarWidth float32 = 180
	// MaxSidebarWidth is the maximum resizable sidebar width in DIPs.
	MaxSidebarWidth float32 = 400

	// MaxRecentNotes caps the persisted recently opened documents list (powering Cmd+K empty state).
	MaxRecentNotes = 8

	// DefaultLanguage is the default UI locale.
	DefaultLanguage = "zh-CN"

	// StartupOpen preference values.
	StartupOpenHome = "home"
	StartupOpenLast = "last"

	// QuickCreateDefault preference values.
	QuickCreateLast       = "last"
	QuickCreateNote       = "note"
	QuickCreateWhiteboard = "whiteboard"

	// HomeViewMode preference values.
	HomeViewGrid = "grid"
	HomeViewList = "list"

	// HomeSortMode preference values.
	SortModeManual  = "manual"
	SortModeUpdated = "updated"
	SortModeCreated = "created"
	SortModeTitle   = "title"

	// UIFontScale preference values ("small" | "default" | "large").
	UIFontScaleSmall   = "small"
	UIFontScaleDefault = "default"
	UIFontScaleLarge   = "large"

	// PageWidth preference values ("standard" | "wide" | "full").
	PageWidthStandard = "standard"
	PageWidthWide     = "wide"
	PageWidthFull     = "full"

	// SurfaceMaterialGlass is Mote's unified Apple Liquid Glass surface material.
	SurfaceMaterialGlass = string(theme.SurfaceGlass)
)

// UIPrefs stores persistent native desktop UI preferences in <data_dir>/ui_prefs.json.
type UIPrefs struct {
	ThemeMode             ThemeMode         `json:"theme_mode"`                         // system | light | dark
	SurfaceMaterial       string            `json:"surface_material,omitempty"`         // always normalized to "glass"
	Typography            TypographyPreset  `json:"typography"`                         // feishu | craft
	PaperWidth            int               `json:"paper_width"`                        // 720 | 960 (backward-compatible numeric width)
	SidebarWidth          float32           `json:"sidebar_width"`                      // default 220
	SidebarCollapsed      bool              `json:"sidebar_collapsed"`                  // sidebar collapse state (true = hover floating card)
	SidebarHoverDefaultV1 bool              `json:"sidebar_hover_default_v1,omitempty"` // one-time migration to collapsed hover-sidebar default
	RecentNoteIDs         []string          `json:"recent_note_ids"`                    // most recent first, max 8 (notes & whiteboards)
	Language              string            `json:"language"`                           // default "zh-CN"
	StartupOpen           string            `json:"startup_open"`                       // "last" | "home", default "home"
	BackspaceToTitle      bool              `json:"backspace_to_title"`                 // default true
	QuickCreateDefault    string            `json:"quick_create_default"`               // "last" | "note" | "whiteboard", default "last"
	LastCreatedKind       string            `json:"last_created_kind"`                  // "note" | "whiteboard"
	HomeViewMode          string            `json:"home_view_mode"`                     // "grid" | "list", default "grid"
	HomeSortMode          string            `json:"home_sort_mode"`                     // "manual" | "updated" | "created" | "title", default "updated"
	ManualOrder           []string          `json:"manual_order"`                       // "folder:<id>" | "note:<id>" | "wb:<id>"
	OnboardingCompleted   bool              `json:"onboarding_completed"`               // default false
	DemoSeeded            bool              `json:"demo_seeded,omitempty"`              // true once the rich Demo Workspace has been seeded
	OpaqueWindow          bool              `json:"opaque_window,omitempty"`            // true disables translucent glass window background
	UIFontScale           string            `json:"ui_font_scale,omitempty"`            // "small" | "default" | "large"
	PageWidth             string            `json:"page_width,omitempty"`               // global default: "standard" | "wide" | "full"
	NotePageWidths        map[string]string `json:"note_page_widths,omitempty"`         // per-note override: noteID -> "standard" | "wide" | "full"
	LastCodeLanguage      string            `json:"last_code_language,omitempty"`       // remembered codeBlock language (excluding "mermaid")
	ExpandedFolderIDs     []string          `json:"expanded_folder_ids,omitempty"`      // sidebar spatial memory
	CollectionDetailsOpen bool              `json:"collection_details_open,omitempty"`  // sticky Collection right Details panel
	HomeNoteID            string            `json:"home_note_id,omitempty"`             // optional pinned Note rendered as Home starting page
}

// DefaultUIPrefs returns Mote out-of-the-box UI defaults.
func DefaultUIPrefs() UIPrefs {
	return UIPrefs{
		ThemeMode:             ThemeSystem,
		SurfaceMaterial:       SurfaceMaterialGlass,
		Typography:            TypographyFeishu,
		PaperWidth:            WidthStandard,
		SidebarWidth:          DefaultSidebarWidth,
		SidebarCollapsed:      true,
		SidebarHoverDefaultV1: true,
		RecentNoteIDs:         []string{},
		Language:              DefaultLanguage,
		StartupOpen:           StartupOpenHome,
		BackspaceToTitle:      true,
		QuickCreateDefault:    QuickCreateLast,
		LastCreatedKind:       QuickCreateNote,
		HomeViewMode:          HomeViewGrid,
		HomeSortMode:          SortModeUpdated,
		ManualOrder:           []string{},
		OnboardingCompleted:   false,
		OpaqueWindow:          false,
		UIFontScale:           UIFontScaleDefault,
		PageWidth:             PageWidthStandard,
	}
}

// Normalize clamps and validates all preference fields, returning a clean copy.
func (p UIPrefs) Normalize() UIPrefs {
	out := p
	out.ThemeMode = contracts.ParseThemeMode(string(p.ThemeMode))
	out.SurfaceMaterial = NormalizeSurfaceMaterial(p.SurfaceMaterial)
	out.Typography = contracts.ParseTypographyPreset(string(p.Typography))
	out.PaperWidth = contracts.NormalizePaperWidth(p.PaperWidth)
	if out.SidebarWidth <= 0 {
		out.SidebarWidth = DefaultSidebarWidth
	} else if out.SidebarWidth < MinSidebarWidth {
		out.SidebarWidth = MinSidebarWidth
	} else if out.SidebarWidth > MaxSidebarWidth {
		out.SidebarWidth = MaxSidebarWidth
	}
	out.RecentNoteIDs = normalizeRecentNoteIDs(p.RecentNoteIDs)
	out.Language = NormalizeLanguage(p.Language)
	out.StartupOpen = NormalizeStartupOpen(p.StartupOpen)
	out.QuickCreateDefault = NormalizeQuickCreateDefault(p.QuickCreateDefault)
	out.LastCreatedKind = NormalizeLastCreatedKind(p.LastCreatedKind)
	out.HomeViewMode = NormalizeHomeViewMode(p.HomeViewMode)
	out.HomeSortMode = NormalizeHomeSortMode(p.HomeSortMode)
	out.ManualOrder = normalizeManualOrder(p.ManualOrder)
	out.ExpandedFolderIDs = normalizeExpandedFolderIDs(p.ExpandedFolderIDs)
	out.NotePageWidths = normalizeNotePageWidths(p.NotePageWidths)
	out.LastCodeLanguage = normalizeLastCodeLanguage(p.LastCodeLanguage)
	out.HomeNoteID = strings.TrimSpace(p.HomeNoteID)
	out.UIFontScale = NormalizeUIFontScale(p.UIFontScale)
	if strings.TrimSpace(p.PageWidth) == "" {
		if out.PaperWidth >= WidthWide {
			out.PageWidth = PageWidthWide
		} else {
			out.PageWidth = PageWidthStandard
		}
	} else {
		out.PageWidth = NormalizePageWidth(p.PageWidth)
	}
	return out
}

// Clone returns a deep copy of UIPrefs so callers cannot mutate internal slices.
func (p UIPrefs) Clone() UIPrefs {
	cp := p
	cp.RecentNoteIDs = append([]string{}, p.RecentNoteIDs...)
	cp.ManualOrder = append([]string{}, p.ManualOrder...)
	cp.ExpandedFolderIDs = append([]string{}, p.ExpandedFolderIDs...)
	cp.NotePageWidths = maps.Clone(p.NotePageWidths)
	return cp
}

func normalizeNotePageWidths(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for rawID, rawW := range in {
		id := strings.TrimSpace(rawID)
		if id == "" || strings.TrimSpace(rawW) == "" {
			continue
		}
		out[id] = NormalizePageWidth(rawW)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeLastCodeLanguage(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || s == "mermaid" {
		return ""
	}
	return s
}

// PageWidthForNote returns the effective page width ("standard" | "wide" | "full") for noteID,
// preferring the note's own saved width override and falling back to the global default PageWidth.
func (p UIPrefs) PageWidthForNote(noteID string) string {
	id := strings.TrimSpace(noteID)
	if id != "" && len(p.NotePageWidths) > 0 {
		if w, ok := p.NotePageWidths[id]; ok && strings.TrimSpace(w) != "" {
			return NormalizePageWidth(w)
		}
	}
	return NormalizePageWidth(p.PageWidth)
}

func normalizeExpandedFolderIDs(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// EffectivePaperWidth returns the target paper width in DIPs (720 for standard,
// 960 for wide, or 0 for full-bleed width).
func (p UIPrefs) EffectivePaperWidth() int {
	switch NormalizePageWidth(p.PageWidth) {
	case PageWidthFull:
		return 0
	case PageWidthWide:
		return WidthWide
	default:
		return WidthStandard
	}
}

// ResolveDark determines whether dark mode should be active for mode given the
// current MyGo UI context (used when mode is ThemeSystem).
func ResolveDark(c *ui.Context, mode ThemeMode) bool {
	switch contracts.ParseThemeMode(string(mode)) {
	case ThemeLight:
		return false
	case ThemeDark:
		return true
	default:
		return c != nil && c.Theme().Dark
	}
}

// ApplyToTheme synchronizes UIPrefs (appearance mode, surface material, opaque window, UI font scale)
// into internal/theme and returns whether dark mode is active.
func (p UIPrefs) ApplyToTheme(c *ui.Context) bool {
	dark := ResolveDark(c, p.ThemeMode)
	theme.SetDark(dark)
	theme.SetSurface(theme.NormalizeSurface(p.SurfaceMaterial))
	theme.SetOpaqueWindow(p.OpaqueWindow)
	scale := NormalizeUIFontScale(p.UIFontScale)
	if scale == UIFontScaleDefault {
		theme.SetUIFontScale("")
	} else {
		theme.SetUIFontScale(scale)
	}
	return dark
}

// NormalizeSurfaceMaterial always resolves to SurfaceMaterialGlass.
func NormalizeSurfaceMaterial(raw string) string {
	return string(theme.NormalizeSurface(raw))
}

// EffectiveQuickCreateKind resolves the document kind that quick-create should create
// given QuickCreateDefault and LastCreatedKind.
func (p UIPrefs) EffectiveQuickCreateKind() DocKind {
	switch NormalizeQuickCreateDefault(p.QuickCreateDefault) {
	case QuickCreateWhiteboard:
		return DocKindWhiteboard
	case QuickCreateNote:
		return DocKindNote
	default:
		if NormalizeLastCreatedKind(p.LastCreatedKind) == QuickCreateWhiteboard {
			return DocKindWhiteboard
		}
		return DocKindNote
	}
}

// NormalizeLanguage validates and normalizes the UI language code.
func NormalizeLanguage(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "en", "en-us", "en_us":
		return "en-US"
	case "zh", "zh-cn", "zh_cn", "zh-hans", "":
		return DefaultLanguage
	default:
		return DefaultLanguage
	}
}

// NormalizeStartupOpen validates StartupOpen ("last" | "home").
func NormalizeStartupOpen(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), StartupOpenLast) {
		return StartupOpenLast
	}
	return StartupOpenHome
}

// NormalizeQuickCreateDefault validates QuickCreateDefault ("last" | "note" | "whiteboard").
func NormalizeQuickCreateDefault(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case QuickCreateNote:
		return QuickCreateNote
	case QuickCreateWhiteboard:
		return QuickCreateWhiteboard
	default:
		return QuickCreateLast
	}
}

// NormalizeLastCreatedKind validates LastCreatedKind ("note" | "whiteboard").
func NormalizeLastCreatedKind(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), QuickCreateWhiteboard) {
		return QuickCreateWhiteboard
	}
	return QuickCreateNote
}

// NormalizeHomeViewMode validates HomeViewMode ("grid" | "list").
func NormalizeHomeViewMode(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), HomeViewList) {
		return HomeViewList
	}
	return HomeViewGrid
}

// NormalizeHomeSortMode validates HomeSortMode ("manual" | "updated" | "created" | "title").
func NormalizeHomeSortMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case SortModeManual:
		return SortModeManual
	case SortModeCreated:
		return SortModeCreated
	case SortModeTitle:
		return SortModeTitle
	default:
		return SortModeUpdated
	}
}

// NormalizeUIFontScale validates UIFontScale ("small" | "default" | "large").
func NormalizeUIFontScale(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case UIFontScaleSmall:
		return UIFontScaleSmall
	case UIFontScaleLarge:
		return UIFontScaleLarge
	default:
		return UIFontScaleDefault
	}
}

// NormalizePageWidth validates PageWidth ("standard" | "wide" | "full").
func NormalizePageWidth(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case PageWidthWide:
		return PageWidthWide
	case PageWidthFull:
		return PageWidthFull
	default:
		return PageWidthStandard
	}
}

func normalizeManualOrder(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// UIPrefsPath returns <data_dir>/ui_prefs.json (or "" if dataDir is empty).
func UIPrefsPath(dataDir string) string {
	dir := strings.TrimSpace(dataDir)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, UIPrefsFilename)
}

// LoadUIPrefs reads and normalizes UIPrefs from <data_dir>/ui_prefs.json.
// Missing or unreadable files safely fall back to DefaultUIPrefs().
// Legacy files lacking page_width derive PageWidth from PaperWidth automatically.
func LoadUIPrefs(dataDir string) UIPrefs {
	cur := DefaultUIPrefs()
	path := UIPrefsPath(dataDir)
	if path == "" {
		return cur
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return cur
	}
	disk := cur
	// Clear PageWidth before unmarshaling so legacy files specifying only
	// paper_width (e.g. 1120) infer the matching PageWidth during Normalize().
	disk.PageWidth = ""
	// Clear one-time hover-sidebar migration marker so pre-hover ui_prefs.json files
	// default once to the collapsed floating sidebar (subsequent pin toggles persist).
	disk.SidebarHoverDefaultV1 = false
	if err := json.Unmarshal(raw, &disk); err != nil {
		return cur
	}
	if !disk.SidebarHoverDefaultV1 {
		disk.SidebarCollapsed = true
		disk.SidebarHoverDefaultV1 = true
	}
	return disk.Normalize()
}

// SaveUIPrefs atomically persists normalized UIPrefs to <data_dir>/ui_prefs.json.
func SaveUIPrefs(dataDir string, prefs UIPrefs) error {
	path := UIPrefsPath(dataDir)
	if path == "" {
		return nil
	}
	norm := prefs.Normalize()
	norm.SidebarHoverDefaultV1 = true
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create ui prefs dir: %w", err)
	}
	encoded, err := json.MarshalIndent(norm, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal ui prefs: %w", err)
	}
	encoded = append(encoded, '\n')

	tmp, err := os.CreateTemp(dir, ".ui-prefs-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp ui prefs file: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// PushRecentNoteID moves or prepends noteID to the front of prev, deduplicating and capping at MaxRecentNotes (8).
func PushRecentNoteID(prev []string, noteID string) []string {
	clean := strings.TrimSpace(noteID)
	if clean == "" {
		return normalizeRecentNoteIDs(prev)
	}
	out := make([]string, 0, MaxRecentNotes)
	out = append(out, clean)
	for _, id := range prev {
		id = strings.TrimSpace(id)
		if id == "" || id == clean {
			continue
		}
		out = append(out, id)
		if len(out) >= MaxRecentNotes {
			break
		}
	}
	return out
}

func normalizeRecentNoteIDs(ids []string) []string {
	out := make([]string, 0, min(len(ids), MaxRecentNotes))
	seen := make(map[string]struct{}, MaxRecentNotes)
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
		if len(out) >= MaxRecentNotes {
			break
		}
	}
	return out
}

func encodeSyncedString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func encodeSyncedStringSlice(ids []string) string {
	if len(ids) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(ids)
	return string(b)
}

func encodeSyncedBool(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func parseSyncedString(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	var s string
	if err := json.Unmarshal([]byte(trimmed), &s); err != nil {
		return "", false
	}
	return s, true
}

func parseSyncedStringSlice(raw string) ([]string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, false
	}
	if trimmed == "null" {
		return nil, true
	}
	if !strings.HasPrefix(trimmed, "[") {
		return nil, false
	}
	var out []string
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
		return nil, false
	}
	return out, true
}

func parseSyncedBool(raw string) (bool, bool) {
	switch strings.TrimSpace(raw) {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

func parseSyncedPageWidth(raw string) (string, bool) {
	s, ok := parseSyncedString(raw)
	if !ok {
		return "", false
	}
	switch strings.ToLower(strings.TrimSpace(s)) {
	case PageWidthStandard:
		return PageWidthStandard, true
	case PageWidthWide:
		return PageWidthWide, true
	case PageWidthFull:
		return PageWidthFull, true
	default:
		return "", false
	}
}

func isManagedUIPrefKey(key string) bool {
	switch key {
	case model.PrefKeyManualOrder,
		model.PrefKeyHomeNoteID,
		model.PrefKeyHomeViewMode,
		model.PrefKeyHomeSortMode,
		model.PrefKeyLastCodeLanguage,
		model.PrefKeyExpandedFolderIDs,
		model.PrefKeyRecentNoteIDs:
		return true
	default:
		if strings.HasPrefix(key, model.PrefKeyNotePageWidthPrefix) {
			return strings.TrimSpace(strings.TrimPrefix(key, model.PrefKeyNotePageWidthPrefix)) != ""
		}
		return false
	}
}

// hasSyncedUIPrefsDiff reports whether any of the 8 workspace-synced UIPrefs groups
// differ between two normalized UIPrefs values (zero allocations).
func hasSyncedUIPrefsDiff(prev, next UIPrefs) bool {
	return hasNonRecentSyncedUIPrefsDiff(prev, next) ||
		!slices.Equal(prev.RecentNoteIDs, next.RecentNoteIDs)
}

// uiPrefsEqual reports whether two UIPrefs snapshots contain identical field values (zero allocations).
func uiPrefsEqual(a, b UIPrefs) bool {
	return a.ThemeMode == b.ThemeMode &&
		a.SurfaceMaterial == b.SurfaceMaterial &&
		a.Typography == b.Typography &&
		a.PaperWidth == b.PaperWidth &&
		a.SidebarWidth == b.SidebarWidth &&
		a.SidebarCollapsed == b.SidebarCollapsed &&
		a.SidebarHoverDefaultV1 == b.SidebarHoverDefaultV1 &&
		a.Language == b.Language &&
		a.StartupOpen == b.StartupOpen &&
		a.BackspaceToTitle == b.BackspaceToTitle &&
		a.QuickCreateDefault == b.QuickCreateDefault &&
		a.LastCreatedKind == b.LastCreatedKind &&
		a.HomeViewMode == b.HomeViewMode &&
		a.HomeSortMode == b.HomeSortMode &&
		a.OnboardingCompleted == b.OnboardingCompleted &&
		a.DemoSeeded == b.DemoSeeded &&
		a.OpaqueWindow == b.OpaqueWindow &&
		a.UIFontScale == b.UIFontScale &&
		a.PageWidth == b.PageWidth &&
		a.LastCodeLanguage == b.LastCodeLanguage &&
		a.CollectionDetailsOpen == b.CollectionDetailsOpen &&
		a.HomeNoteID == b.HomeNoteID &&
		slices.Equal(a.RecentNoteIDs, b.RecentNoteIDs) &&
		slices.Equal(a.ManualOrder, b.ManualOrder) &&
		slices.Equal(a.ExpandedFolderIDs, b.ExpandedFolderIDs) &&
		maps.Equal(a.NotePageWidths, b.NotePageWidths)
}

// uiPrefsAppearanceChanged reports whether visual theme, typography, font scale, or translucency changed.
func uiPrefsAppearanceChanged(a, b UIPrefs) bool {
	return a.ThemeMode != b.ThemeMode ||
		a.SurfaceMaterial != b.SurfaceMaterial ||
		a.Typography != b.Typography ||
		a.OpaqueWindow != b.OpaqueWindow ||
		a.UIFontScale != b.UIFontScale
}

func hasNonRecentSyncedUIPrefsDiff(prev, next UIPrefs) bool {
	return prev.HomeNoteID != next.HomeNoteID ||
		prev.HomeViewMode != next.HomeViewMode ||
		prev.HomeSortMode != next.HomeSortMode ||
		prev.LastCodeLanguage != next.LastCodeLanguage ||
		!slices.Equal(prev.ManualOrder, next.ManualOrder) ||
		!slices.Equal(prev.ExpandedFolderIDs, next.ExpandedFolderIDs) ||
		!maps.Equal(prev.NotePageWidths, next.NotePageWidths)
}

// diffSyncedUIPrefs computes exact workspace_prefs upserts and deletes between two
// normalized UIPrefs snapshots, strictly ignoring device-local preferences.
func diffSyncedUIPrefs(base, next UIPrefs) (upserts []model.WorkspacePref, deletes []string) {
	if !slices.Equal(base.ManualOrder, next.ManualOrder) {
		upserts = append(upserts, model.WorkspacePref{
			Key:       model.PrefKeyManualOrder,
			ValueJSON: encodeSyncedStringSlice(next.ManualOrder),
		})
	}
	if base.HomeNoteID != next.HomeNoteID {
		upserts = append(upserts, model.WorkspacePref{
			Key:       model.PrefKeyHomeNoteID,
			ValueJSON: encodeSyncedString(next.HomeNoteID),
		})
	}
	if base.HomeViewMode != next.HomeViewMode {
		upserts = append(upserts, model.WorkspacePref{
			Key:       model.PrefKeyHomeViewMode,
			ValueJSON: encodeSyncedString(next.HomeViewMode),
		})
	}
	if base.HomeSortMode != next.HomeSortMode {
		upserts = append(upserts, model.WorkspacePref{
			Key:       model.PrefKeyHomeSortMode,
			ValueJSON: encodeSyncedString(next.HomeSortMode),
		})
	}
	if base.LastCodeLanguage != next.LastCodeLanguage {
		upserts = append(upserts, model.WorkspacePref{
			Key:       model.PrefKeyLastCodeLanguage,
			ValueJSON: encodeSyncedString(next.LastCodeLanguage),
		})
	}
	if !slices.Equal(base.ExpandedFolderIDs, next.ExpandedFolderIDs) {
		upserts = append(upserts, model.WorkspacePref{
			Key:       model.PrefKeyExpandedFolderIDs,
			ValueJSON: encodeSyncedStringSlice(next.ExpandedFolderIDs),
		})
	}
	if !slices.Equal(base.RecentNoteIDs, next.RecentNoteIDs) {
		upserts = append(upserts, model.WorkspacePref{
			Key:       model.PrefKeyRecentNoteIDs,
			ValueJSON: encodeSyncedStringSlice(next.RecentNoteIDs),
		})
	}
	for id, w := range next.NotePageWidths {
		if base.NotePageWidths[id] != w {
			upserts = append(upserts, model.WorkspacePref{
				Key:       model.PrefKeyNotePageWidthPrefix + id,
				ValueJSON: encodeSyncedString(w),
			})
		}
	}
	for id := range base.NotePageWidths {
		if _, ok := next.NotePageWidths[id]; !ok {
			deletes = append(deletes, model.PrefKeyNotePageWidthPrefix+id)
		}
	}
	if len(upserts) > 1 {
		sort.Slice(upserts, func(i, j int) bool { return upserts[i].Key < upserts[j].Key })
	}
	if len(deletes) > 1 {
		sort.Strings(deletes)
	}
	return upserts, deletes
}

// seedMissingSyncedUIPrefs returns one-time upgrade seed entries for non-default local
// workspace-level preferences that are absent from remote workspace_prefs.
func seedMissingSyncedUIPrefs(local UIPrefs, remote map[string]model.WorkspacePref) []model.WorkspacePref {
	if len(local.NotePageWidths) == 0 &&
		len(local.ManualOrder) == 0 &&
		local.HomeNoteID == "" &&
		local.HomeViewMode == HomeViewGrid &&
		local.HomeSortMode == SortModeUpdated &&
		local.LastCodeLanguage == "" &&
		len(local.ExpandedFolderIDs) == 0 &&
		len(local.RecentNoteIDs) == 0 {
		return nil
	}
	var upserts []model.WorkspacePref
	if len(local.ManualOrder) > 0 {
		if _, ok := remote[model.PrefKeyManualOrder]; !ok {
			upserts = append(upserts, model.WorkspacePref{
				Key:       model.PrefKeyManualOrder,
				ValueJSON: encodeSyncedStringSlice(local.ManualOrder),
			})
		}
	}
	if local.HomeNoteID != "" {
		if _, ok := remote[model.PrefKeyHomeNoteID]; !ok {
			upserts = append(upserts, model.WorkspacePref{
				Key:       model.PrefKeyHomeNoteID,
				ValueJSON: encodeSyncedString(local.HomeNoteID),
			})
		}
	}
	if local.HomeViewMode != HomeViewGrid {
		if _, ok := remote[model.PrefKeyHomeViewMode]; !ok {
			upserts = append(upserts, model.WorkspacePref{
				Key:       model.PrefKeyHomeViewMode,
				ValueJSON: encodeSyncedString(local.HomeViewMode),
			})
		}
	}
	if local.HomeSortMode != SortModeUpdated {
		if _, ok := remote[model.PrefKeyHomeSortMode]; !ok {
			upserts = append(upserts, model.WorkspacePref{
				Key:       model.PrefKeyHomeSortMode,
				ValueJSON: encodeSyncedString(local.HomeSortMode),
			})
		}
	}
	if local.LastCodeLanguage != "" {
		if _, ok := remote[model.PrefKeyLastCodeLanguage]; !ok {
			upserts = append(upserts, model.WorkspacePref{
				Key:       model.PrefKeyLastCodeLanguage,
				ValueJSON: encodeSyncedString(local.LastCodeLanguage),
			})
		}
	}
	if len(local.ExpandedFolderIDs) > 0 {
		if _, ok := remote[model.PrefKeyExpandedFolderIDs]; !ok {
			upserts = append(upserts, model.WorkspacePref{
				Key:       model.PrefKeyExpandedFolderIDs,
				ValueJSON: encodeSyncedStringSlice(local.ExpandedFolderIDs),
			})
		}
	}
	if len(local.RecentNoteIDs) > 0 {
		if _, ok := remote[model.PrefKeyRecentNoteIDs]; !ok {
			upserts = append(upserts, model.WorkspacePref{
				Key:       model.PrefKeyRecentNoteIDs,
				ValueJSON: encodeSyncedStringSlice(local.RecentNoteIDs),
			})
		}
	}
	for id, w := range local.NotePageWidths {
		cleanID := strings.TrimSpace(id)
		if cleanID == "" {
			continue
		}
		key := model.PrefKeyNotePageWidthPrefix + cleanID
		if _, ok := remote[key]; !ok {
			upserts = append(upserts, model.WorkspacePref{
				Key:       key,
				ValueJSON: encodeSyncedString(NormalizePageWidth(w)),
			})
		}
	}
	if len(upserts) > 1 {
		sort.Slice(upserts, func(i, j int) bool { return upserts[i].Key < upserts[j].Key })
	}
	return upserts
}

// mergeRemoteWorkspacePrefs merges managed UIPrefs keys that changed (or were deleted)
// in remote compared to prevDB into cur, returning zero allocations when nothing changed.
func mergeRemoteWorkspacePrefs(
	cur UIPrefs,
	prevDB map[string]string,
	remote map[string]model.WorkspacePref,
	initial bool,
) (next UIPrefs, nextDB map[string]string, prefsChanged bool, dbChanged bool) {
	if len(remote) == 0 && len(prevDB) == 0 {
		return cur, prevDB, false, false
	}

	managedCount := 0
	allMatched := true
	for k, pref := range remote {
		if !isManagedUIPrefKey(k) {
			continue
		}
		managedCount++
		if pVal, ok := prevDB[k]; !ok || pVal != pref.ValueJSON {
			allMatched = false
		}
	}
	if managedCount != len(prevDB) {
		allMatched = false
	}
	if !initial && allMatched {
		return cur, prevDB, false, false
	}
	if initial && managedCount == 0 && len(prevDB) == 0 {
		return cur, prevDB, false, false
	}

	if allMatched {
		nextDB = prevDB
	} else if managedCount > 0 {
		nextDB = make(map[string]string, managedCount)
		for k, pref := range remote {
			if isManagedUIPrefKey(k) {
				nextDB[k] = pref.ValueJSON
			}
		}
		dbChanged = true
	} else {
		nextDB = nil
		dbChanged = len(prevDB) > 0
	}

	next = cur
	cloned := false
	ensureClone := func() {
		if !cloned {
			next = cur.Clone()
			cloned = true
		}
	}

	singletonChanged := func(key string) (pref model.WorkspacePref, hasR bool, shouldApply bool) {
		pref, hasR = remote[key]
		pVal, hasP := prevDB[key]
		if initial {
			return pref, hasR, hasR
		}
		if hasR == hasP && (!hasR || pref.ValueJSON == pVal) {
			return pref, hasR, false
		}
		return pref, hasR, true
	}

	if pref, hasR, apply := singletonChanged(model.PrefKeyManualOrder); apply {
		if hasR {
			if ids, ok := parseSyncedStringSlice(pref.ValueJSON); ok {
				ensureClone()
				next.ManualOrder = normalizeManualOrder(ids)
			}
		} else {
			ensureClone()
			next.ManualOrder = []string{}
		}
	}
	if pref, hasR, apply := singletonChanged(model.PrefKeyHomeNoteID); apply {
		if hasR {
			if s, ok := parseSyncedString(pref.ValueJSON); ok {
				ensureClone()
				next.HomeNoteID = strings.TrimSpace(s)
			}
		} else {
			ensureClone()
			next.HomeNoteID = ""
		}
	}
	if pref, hasR, apply := singletonChanged(model.PrefKeyHomeViewMode); apply {
		if hasR {
			if s, ok := parseSyncedString(pref.ValueJSON); ok {
				ensureClone()
				next.HomeViewMode = NormalizeHomeViewMode(s)
			}
		} else {
			ensureClone()
			next.HomeViewMode = HomeViewGrid
		}
	}
	if pref, hasR, apply := singletonChanged(model.PrefKeyHomeSortMode); apply {
		if hasR {
			if s, ok := parseSyncedString(pref.ValueJSON); ok {
				ensureClone()
				next.HomeSortMode = NormalizeHomeSortMode(s)
			}
		} else {
			ensureClone()
			next.HomeSortMode = SortModeUpdated
		}
	}
	if pref, hasR, apply := singletonChanged(model.PrefKeyLastCodeLanguage); apply {
		if hasR {
			if s, ok := parseSyncedString(pref.ValueJSON); ok {
				ensureClone()
				next.LastCodeLanguage = normalizeLastCodeLanguage(s)
			}
		} else {
			ensureClone()
			next.LastCodeLanguage = ""
		}
	}
	if pref, hasR, apply := singletonChanged(model.PrefKeyExpandedFolderIDs); apply {
		if hasR {
			if ids, ok := parseSyncedStringSlice(pref.ValueJSON); ok {
				ensureClone()
				next.ExpandedFolderIDs = normalizeExpandedFolderIDs(ids)
			}
		} else {
			ensureClone()
			next.ExpandedFolderIDs = nil
		}
	}
	if pref, hasR, apply := singletonChanged(model.PrefKeyRecentNoteIDs); apply {
		if hasR {
			if ids, ok := parseSyncedStringSlice(pref.ValueJSON); ok {
				ensureClone()
				next.RecentNoteIDs = normalizeRecentNoteIDs(ids)
			}
		} else {
			ensureClone()
			next.RecentNoteIDs = []string{}
		}
	}

	for k, pref := range remote {
		if !strings.HasPrefix(k, model.PrefKeyNotePageWidthPrefix) {
			continue
		}
		noteID := strings.TrimSpace(strings.TrimPrefix(k, model.PrefKeyNotePageWidthPrefix))
		if noteID == "" {
			continue
		}
		if pVal, hasP := prevDB[k]; !initial && hasP && pref.ValueJSON == pVal {
			continue
		}
		if w, ok := parseSyncedPageWidth(pref.ValueJSON); ok {
			ensureClone()
			if next.NotePageWidths == nil {
				next.NotePageWidths = make(map[string]string)
			}
			next.NotePageWidths[noteID] = w
		}
	}
	if !initial {
		for k := range prevDB {
			if !strings.HasPrefix(k, model.PrefKeyNotePageWidthPrefix) {
				continue
			}
			if _, stillExists := remote[k]; stillExists {
				continue
			}
			noteID := strings.TrimSpace(strings.TrimPrefix(k, model.PrefKeyNotePageWidthPrefix))
			if noteID == "" {
				continue
			}
			if cloned {
				delete(next.NotePageWidths, noteID)
			} else if _, had := cur.NotePageWidths[noteID]; had {
				ensureClone()
				delete(next.NotePageWidths, noteID)
			}
		}
	}

	if cloned {
		next = next.Normalize()
		prefsChanged = hasSyncedUIPrefsDiff(cur, next)
		if !prefsChanged {
			next = cur
		}
	}
	return next, nextDB, prefsChanged, dbChanged
}
