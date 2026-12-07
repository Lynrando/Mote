package state

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/theme"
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

	// SurfaceMaterial preference values ("glass" | "minimal").
	SurfaceMaterialGlass   = string(theme.SurfaceGlass)
	SurfaceMaterialMinimal = string(theme.SurfaceMinimal)
)

// UIPrefs stores persistent native desktop UI preferences in <data_dir>/ui_prefs.json.
type UIPrefs struct {
	ThemeMode           ThemeMode        `json:"theme_mode"`                 // system | light | dark
	SurfaceMaterial     string           `json:"surface_material,omitempty"` // glass | minimal (default glass)
	Typography          TypographyPreset `json:"typography"`                 // feishu | craft
	PaperWidth          int              `json:"paper_width"`                // 720 | 960 (backward-compatible numeric width)
	SidebarWidth        float32          `json:"sidebar_width"`              // default 220
	SidebarCollapsed    bool             `json:"sidebar_collapsed"`          // sidebar collapse state
	RecentNoteIDs       []string         `json:"recent_note_ids"`            // most recent first, max 8 (notes & whiteboards)
	Language            string           `json:"language"`                   // default "zh-CN"
	StartupOpen         string           `json:"startup_open"`               // "last" | "home", default "home"
	BackspaceToTitle    bool             `json:"backspace_to_title"`         // default true
	QuickCreateDefault  string           `json:"quick_create_default"`       // "last" | "note" | "whiteboard", default "last"
	LastCreatedKind     string           `json:"last_created_kind"`          // "note" | "whiteboard"
	HomeViewMode        string           `json:"home_view_mode"`             // "grid" | "list", default "grid"
	HomeSortMode        string           `json:"home_sort_mode"`             // "manual" | "updated" | "created" | "title", default "updated"
	ManualOrder         []string         `json:"manual_order"`               // "folder:<id>" | "note:<id>" | "wb:<id>"
	OnboardingCompleted bool             `json:"onboarding_completed"`       // default false
	DemoSeeded          bool             `json:"demo_seeded,omitempty"`      // true once the rich Demo Workspace has been seeded
	OpaqueWindow        bool             `json:"opaque_window,omitempty"`       // true disables translucent glass window background
	UIFontScale         string           `json:"ui_font_scale,omitempty"`       // "small" | "default" | "large"
	PageWidth             string            `json:"page_width,omitempty"`              // global default: "standard" | "wide" | "full"
	NotePageWidths        map[string]string `json:"note_page_widths,omitempty"`        // per-note override: noteID -> "standard" | "wide" | "full"
	LastCodeLanguage      string            `json:"last_code_language,omitempty"`      // remembered codeBlock language (excluding "mermaid")
	ExpandedFolderIDs     []string          `json:"expanded_folder_ids,omitempty"`     // sidebar spatial memory
	CollectionDetailsOpen bool             `json:"collection_details_open,omitempty"` // sticky Collection right Details panel
	HomeNoteID            string           `json:"home_note_id,omitempty"`            // optional pinned Note rendered as Home starting page
}

// DefaultUIPrefs returns Mote out-of-the-box UI defaults.
func DefaultUIPrefs() UIPrefs {
	return UIPrefs{
		ThemeMode:           ThemeSystem,
		SurfaceMaterial:     SurfaceMaterialGlass,
		Typography:          TypographyFeishu,
		PaperWidth:          WidthStandard,
		SidebarWidth:        DefaultSidebarWidth,
		SidebarCollapsed:    false,
		RecentNoteIDs:       []string{},
		Language:            DefaultLanguage,
		StartupOpen:         StartupOpenHome,
		BackspaceToTitle:    true,
		QuickCreateDefault:  QuickCreateLast,
		LastCreatedKind:     QuickCreateNote,
		HomeViewMode:        HomeViewGrid,
		HomeSortMode:        SortModeUpdated,
		ManualOrder:         []string{},
		OnboardingCompleted: false,
		OpaqueWindow:        false,
		UIFontScale:         UIFontScaleDefault,
		PageWidth:           PageWidthStandard,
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

// NormalizeSurfaceMaterial validates SurfaceMaterial ("glass" | "minimal"), defaulting to "glass".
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
	if err := json.Unmarshal(raw, &disk); err != nil {
		return cur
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
