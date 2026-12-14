package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
)

const (
	// DefaultQuickNoteHotkey is the default global accelerator (Option+Space on macOS, Alt+Space elsewhere).
	DefaultQuickNoteHotkey = "Alt+Space"
)

// DesktopSettings holds persisted native desktop shell and editor integration preferences
// stored at <data_dir>/desktop.json (default ~/.mote/desktop.json).
type DesktopSettings struct {
	QuickNoteHotkey     string `json:"quicknote_hotkey"`
	HideOnClose         bool   `json:"hide_on_close"`
	AutoLocalizeImages  bool   `json:"auto_localize_images"`
	AutoCheckUpdates    bool   `json:"auto_check_updates"`
	ShowHiddenInSidebar bool   `json:"show_hidden_in_sidebar"`
	Spellcheck          bool   `json:"spellcheck"`
}

// DesktopSettingsPatch represents a partial PATCH update to DesktopSettings.
type DesktopSettingsPatch struct {
	QuickNoteHotkey     *string `json:"quicknote_hotkey,omitempty"`
	HideOnClose         *bool   `json:"hide_on_close,omitempty"`
	AutoLocalizeImages  *bool   `json:"auto_localize_images,omitempty"`
	AutoCheckUpdates    *bool   `json:"auto_check_updates,omitempty"`
	ShowHiddenInSidebar *bool   `json:"show_hidden_in_sidebar,omitempty"`
	Spellcheck          *bool   `json:"spellcheck,omitempty"`
}

// DefaultDesktopSettings returns safe out-of-the-box desktop preferences.
func DefaultDesktopSettings() DesktopSettings {
	return DesktopSettings{
		QuickNoteHotkey:     DefaultQuickNoteHotkey,
		HideOnClose:         true,
		AutoLocalizeImages:  true,
		AutoCheckUpdates:    true,
		ShowHiddenInSidebar: false,
		Spellcheck:          false,
	}
}

// ValidateQuickNoteHotkey trims and validates a global accelerator string.
// An empty string ("") is valid and explicitly disables the global Quick Note shortcut.
// Whitespace-only strings (e.g. "   ") are rejected to guard against accidental blank inputs.
func ValidateQuickNoteHotkey(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("quicknote_hotkey cannot be blank whitespace")
	}
	if strings.EqualFold(s, "none") || strings.EqualFold(s, "disabled") || strings.EqualFold(s, "off") {
		return "", nil
	}
	if len(s) > 64 {
		return "", fmt.Errorf("quicknote_hotkey is too long (max 64 characters)")
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("quicknote_hotkey contains invalid control characters")
		}
	}
	return s, nil
}

// DesktopSettingsStore manages thread-safe loading, atomic JSON persistence, and live change hooks
// for DesktopSettings. Safe to use in both native MyGo desktop mode and headless `mote serve` mode.
type DesktopSettingsStore struct {
	mu       sync.RWMutex
	path     string
	settings DesktopSettings
	onApply  func(prev, next DesktopSettings) error
}

// NewDesktopSettingsStore initializes a store backed by cfg.DesktopSettingsPath().
// Existing settings in desktop.json are loaded if present; an explicit MOTE_QUICKNOTE_HOTKEY
// env var or --quicknote-hotkey CLI flag overrides the loaded hotkey for the current session.
func NewDesktopSettingsStore(cfg *Config) *DesktopSettingsStore {
	if cfg == nil {
		cfg = Defaults()
	}
	path := cfg.DesktopSettingsPath()
	cur := loadDesktopSettingsFromDisk(path, cfg)

	return &DesktopSettingsStore{
		path:     path,
		settings: cur,
	}
}

// NewInMemoryDesktopSettingsStore initializes an unbacked DesktopSettingsStore (path == "")
// used during clean first-run deferred onboarding so changing shortcuts applies live without
// creating any files in ~/.mote before the user confirms a Data Folder.
func NewInMemoryDesktopSettingsStore(cfg *Config) *DesktopSettingsStore {
	cur := DefaultDesktopSettings()
	if cfg != nil && cfg.QuickNoteHotkeyExplicit {
		if hk, err := ValidateQuickNoteHotkey(cfg.QuickNoteHotkey); err == nil {
			cur.QuickNoteHotkey = hk
		}
	}
	return &DesktopSettingsStore{
		path:     "",
		settings: cur,
	}
}

func loadDesktopSettingsFromDisk(path string, cfg *Config) DesktopSettings {
	cur := DefaultDesktopSettings()

	if strings.TrimSpace(path) != "" {
		if raw, err := os.ReadFile(path); err == nil && len(raw) > 0 {
			type diskDesktopSettings struct {
				QuickNoteHotkey     *string `json:"quicknote_hotkey"`
				HideOnClose         *bool   `json:"hide_on_close"`
				AutoLocalizeImages  *bool   `json:"auto_localize_images"`
				AutoCheckUpdates    *bool   `json:"auto_check_updates"`
				ShowHiddenInSidebar *bool   `json:"show_hidden_in_sidebar"`
				Spellcheck          *bool   `json:"spellcheck"`
			}
			var disk diskDesktopSettings
			if json.Unmarshal(raw, &disk) == nil {
				if disk.QuickNoteHotkey != nil {
					if hk, err := ValidateQuickNoteHotkey(*disk.QuickNoteHotkey); err == nil {
						cur.QuickNoteHotkey = hk
					} else {
						cur.QuickNoteHotkey = DefaultQuickNoteHotkey
					}
				}
				if disk.HideOnClose != nil {
					cur.HideOnClose = *disk.HideOnClose
				}
				if disk.AutoLocalizeImages != nil {
					cur.AutoLocalizeImages = *disk.AutoLocalizeImages
				}
				if disk.AutoCheckUpdates != nil {
					cur.AutoCheckUpdates = *disk.AutoCheckUpdates
				}
				if disk.ShowHiddenInSidebar != nil {
					cur.ShowHiddenInSidebar = *disk.ShowHiddenInSidebar
				}
				if disk.Spellcheck != nil {
					cur.Spellcheck = *disk.Spellcheck
				}
			}
		}
	}

	if cfg != nil && cfg.QuickNoteHotkeyExplicit {
		if hk, err := ValidateQuickNoteHotkey(cfg.QuickNoteHotkey); err == nil {
			cur.QuickNoteHotkey = hk
		}
	}
	return cur
}

// Rebind retargets the store to cfg.DesktopSettingsPath(), loading existing workspace desktop
// settings if present. If overrideQuickNoteHotkey is non-nil (e.g. a shortcut recorded during
// deferred Onboarding Step 1), that hotkey overrides the loaded value and is persisted atomically
// to the new desktop.json. Any registered live onApply hook is invoked when settings change.
func (s *DesktopSettingsStore) Rebind(cfg *Config, overrideQuickNoteHotkey *string) error {
	if cfg == nil {
		cfg = Defaults()
	}
	nextPath := cfg.DesktopSettingsPath()
	next := loadDesktopSettingsFromDisk(nextPath, cfg)
	persistOverride := false
	if overrideQuickNoteHotkey != nil {
		hk, err := ValidateQuickNoteHotkey(*overrideQuickNoteHotkey)
		if err != nil {
			return err
		}
		next.QuickNoteHotkey = hk
		persistOverride = true
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	prev := s.settings
	if persistOverride {
		if err := writeDesktopSettingsAtomic(nextPath, next); err != nil {
			return err
		}
	}
	if s.onApply != nil && next != prev {
		if err := s.onApply(prev, next); err != nil {
			// Still keep the workspace rebound even if the OS rejected the hotkey; fall back to previous hotkey in memory?
			// Actually report the error so callers know if OS shortcut registration failed, while keeping disk intact.
			s.path = nextPath
			s.settings = next
			return err
		}
	}
	s.path = nextPath
	s.settings = next
	return nil
}

// Path returns the backing JSON file path (<data_dir>/desktop.json).
func (s *DesktopSettingsStore) Path() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.path
}

// Get returns a snapshot of the current DesktopSettings.
func (s *DesktopSettingsStore) Get() DesktopSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

// SetOnApply registers an optional hook invoked before persisting updates (e.g., to hot-swap
// the MyGo global Quick Note shortcut). Passing nil clears the hook.
func (s *DesktopSettingsStore) SetOnApply(fn func(prev, next DesktopSettings) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onApply = fn
}

// Update validates and applies patch, runs any live desktop hook, and atomically persists to desktop.json.
func (s *DesktopSettingsStore) Update(patch DesktopSettingsPatch) (DesktopSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	prev := s.settings
	next := prev

	if patch.QuickNoteHotkey != nil {
		hk, err := ValidateQuickNoteHotkey(*patch.QuickNoteHotkey)
		if err != nil {
			return prev, err
		}
		next.QuickNoteHotkey = hk
	}
	if patch.HideOnClose != nil {
		next.HideOnClose = *patch.HideOnClose
	}
	if patch.AutoLocalizeImages != nil {
		next.AutoLocalizeImages = *patch.AutoLocalizeImages
	}
	if patch.AutoCheckUpdates != nil {
		next.AutoCheckUpdates = *patch.AutoCheckUpdates
	}
	if patch.ShowHiddenInSidebar != nil {
		next.ShowHiddenInSidebar = *patch.ShowHiddenInSidebar
	}
	if patch.Spellcheck != nil {
		next.Spellcheck = *patch.Spellcheck
	}

	if s.onApply != nil && next != prev {
		if err := s.onApply(prev, next); err != nil {
			return prev, err
		}
	}

	if err := writeDesktopSettingsAtomic(s.path, next); err != nil {
		// Roll back live hook if persistence fails.
		if s.onApply != nil && next != prev {
			_ = s.onApply(next, prev)
		}
		return prev, err
	}

	s.settings = next
	return next, nil
}

func writeDesktopSettingsAtomic(path string, settings DesktopSettings) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create settings dir: %w", err)
	}
	encoded, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')

	tmp, err := os.CreateTemp(dir, ".desktop-settings-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp settings file: %w", err)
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
