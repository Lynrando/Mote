package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lynrando/Mote/internal/nativeui/theme"
)

const (
	// UIPrefsFilename is the JSON file persisted inside <data_dir> for native UI preferences.
	UIPrefsFilename = "ui_prefs.json"

	// DefaultSidebarWidth is the default Quiet.md frameless sidebar width in DIPs.
	DefaultSidebarWidth float32 = 240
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
)

// UIPrefs stores persistent native desktop UI preferences in <data_dir>/ui_prefs.json.
type UIPrefs struct {
	ThemeMode           theme.ThemeMode        `json:"theme_mode"`           // system | light | dark
	Typography          theme.TypographyPreset `json:"typography"`           // feishu | craft
	PaperWidth          int                    `json:"paper_width"`          // 820 | 1120
	SidebarWidth        float32                `json:"sidebar_width"`        // default 240
	SidebarCollapsed    bool                   `json:"sidebar_collapsed"`    // sidebar collapse state
	RecentNoteIDs       []string               `json:"recent_note_ids"`      // most recent first, max 8 (notes & whiteboards)
	Language            string                 `json:"language"`             // default "zh-CN"
	StartupOpen         string                 `json:"startup_open"`         // "last" | "home", default "home"
	BackspaceToTitle    bool                   `json:"backspace_to_title"`   // default true
	QuickCreateDefault  string                 `json:"quick_create_default"` // "last" | "note" | "whiteboard", default "last"
	LastCreatedKind     string                 `json:"last_created_kind"`    // "note" | "whiteboard"
	HomeViewMode        string                 `json:"home_view_mode"`       // "grid" | "list", default "grid"
	HomeSortMode        string                 `json:"home_sort_mode"`       // "manual" | "updated" | "created" | "title", default "updated"
	ManualOrder         []string               `json:"manual_order"`         // "folder:<id>" | "note:<id>" | "wb:<id>"
	OnboardingCompleted bool                   `json:"onboarding_completed"` // default false
}

// DefaultUIPrefs returns Quiet.md out-of-the-box UI defaults.
func DefaultUIPrefs() UIPrefs {
	return UIPrefs{
		ThemeMode:           theme.ThemeSystem,
		Typography:          theme.TypographyFeishu,
		PaperWidth:          theme.WidthStandard,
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
	}
}

// Normalize clamps and validates all preference fields, returning a clean copy.
func (p UIPrefs) Normalize() UIPrefs {
	out := p
	out.ThemeMode = theme.ParseThemeMode(string(p.ThemeMode))
	out.Typography = theme.ParseTypographyPreset(string(p.Typography))
	out.PaperWidth = theme.NormalizePaperWidth(p.PaperWidth)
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
	return out
}

// Clone returns a deep copy of UIPrefs so callers cannot mutate internal slices.
func (p UIPrefs) Clone() UIPrefs {
	cp := p
	cp.RecentNoteIDs = append([]string{}, p.RecentNoteIDs...)
	cp.ManualOrder = append([]string{}, p.ManualOrder...)
	return cp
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
