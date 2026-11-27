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

	// MaxRecentNotes caps the persisted recently opened notes list (powering Cmd+K empty state).
	MaxRecentNotes = 8
)

// UIPrefs stores persistent native desktop UI preferences in <data_dir>/ui_prefs.json.
type UIPrefs struct {
	ThemeMode        theme.ThemeMode        `json:"theme_mode"`        // system | light | dark
	Typography       theme.TypographyPreset `json:"typography"`        // feishu | craft
	PaperWidth       int                    `json:"paper_width"`       // 820 | 1120
	SidebarWidth     float32                `json:"sidebar_width"`     // default 240
	SidebarCollapsed bool                   `json:"sidebar_collapsed"` // sidebar collapse state
	RecentNoteIDs    []string               `json:"recent_note_ids"`   // most recent first, max 8
}

// DefaultUIPrefs returns Quiet.md out-of-the-box UI defaults.
func DefaultUIPrefs() UIPrefs {
	return UIPrefs{
		ThemeMode:        theme.ThemeSystem,
		Typography:       theme.TypographyFeishu,
		PaperWidth:       theme.WidthStandard,
		SidebarWidth:     DefaultSidebarWidth,
		SidebarCollapsed: false,
		RecentNoteIDs:    []string{},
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
	return out
}

// Clone returns a deep copy of UIPrefs so callers cannot mutate internal slices.
func (p UIPrefs) Clone() UIPrefs {
	cp := p
	cp.RecentNoteIDs = append([]string{}, p.RecentNoteIDs...)
	return cp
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
