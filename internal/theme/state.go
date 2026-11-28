package theme

import (
	"strings"
	"sync"
)

// SurfacePreset selects Mote's visual surface material (sharing one semantic token system).
type SurfacePreset string

const (
	// SurfaceGlass is the default macOS Tahoe translucent frosted glass aesthetic.
	SurfaceGlass SurfacePreset = "glass"
	// SurfaceMinimal is the warm Things 3 / Linear / Quiet.md minimal surface aesthetic.
	SurfaceMinimal SurfacePreset = "minimal"
)

// NormalizeSurface validates and normalizes a surface preset string, defaulting to SurfaceGlass.
func NormalizeSurface(raw string) SurfacePreset {
	if strings.EqualFold(strings.TrimSpace(raw), string(SurfaceMinimal)) {
		return SurfaceMinimal
	}
	return SurfaceGlass
}

var (
	stateMu               sync.RWMutex
	darkMode              bool
	schemeStack           []bool
	forceLightDepth       int
	fullscreen            bool
	opaqueWindow          bool
	nativeHeaderSupported bool
	surfacePreset         = SurfaceGlass
	uiFontScale           string
	uiFamily              string
)

// DocUIFont is the platform sans font used for document chrome (list numbers,
// mentions, captions, table cells, boards).
const DocUIFont = SystemFont

// Glass reports whether windows sit on blurred glass on the current platform.
func Glass() bool {
	return glassDefault()
}

// Dark reports whether color helpers should resolve in dark mode.
// ForceLight takes precedence over WithDark, which takes precedence over SetDark.
func Dark() bool {
	stateMu.RLock()
	defer stateMu.RUnlock()
	if forceLightDepth > 0 {
		return false
	}
	if n := len(schemeStack); n > 0 {
		return schemeStack[n-1]
	}
	return darkMode
}

// SetDark switches the base window scheme; returns true when it changed.
func SetDark(on bool) bool {
	stateMu.Lock()
	defer stateMu.Unlock()
	changed := darkMode != on
	darkMode = on
	return changed
}

// WithDark executes fn with the active scheme temporarily overridden to on
// (true = dark, false = light). Re-entrant and panic-safe.
func WithDark(on bool, fn func()) {
	stateMu.Lock()
	schemeStack = append(schemeStack, on)
	stateMu.Unlock()
	defer func() {
		stateMu.Lock()
		if len(schemeStack) > 0 {
			schemeStack = schemeStack[:len(schemeStack)-1]
		}
		stateMu.Unlock()
	}()
	fn()
}

// ForceLight executes fn with light colors regardless of SetDark or WithDark
// (used for HTML export, printing, and rich-text copy). Re-entrant and panic-safe.
func ForceLight(fn func()) {
	stateMu.Lock()
	forceLightDepth++
	stateMu.Unlock()
	defer func() {
		stateMu.Lock()
		if forceLightDepth > 0 {
			forceLightDepth--
		}
		stateMu.Unlock()
	}()
	fn()
}

// Fullscreen reports whether the main window is currently fullscreen
// (so the sidebar renders as a solid surface instead of glass).
func Fullscreen() bool {
	stateMu.RLock()
	defer stateMu.RUnlock()
	return fullscreen
}

// SetFullscreen updates the fullscreen state; returns true when it changed.
func SetFullscreen(on bool) bool {
	stateMu.Lock()
	defer stateMu.Unlock()
	changed := fullscreen != on
	fullscreen = on
	return changed
}

// OpaqueWindow reports whether the user disabled window translucency.
func OpaqueWindow() bool {
	stateMu.RLock()
	defer stateMu.RUnlock()
	return opaqueWindow
}

// SetOpaqueWindow sets whether the window background is opaque.
func SetOpaqueWindow(on bool) {
	stateMu.Lock()
	opaqueWindow = on
	stateMu.Unlock()
}

// NativeHeaderSupported reports whether native glass sidebar material (e.g. macOS Liquid Glass)
// is active behind the sidebar.
func NativeHeaderSupported() bool {
	stateMu.RLock()
	defer stateMu.RUnlock()
	return nativeHeaderSupported
}

// SetNativeHeaderSupported toggles whether native glass sidebar material is active.
func SetNativeHeaderSupported(on bool) {
	stateMu.Lock()
	nativeHeaderSupported = on
	stateMu.Unlock()
}

// Surface returns the active Mote surface material preset (SurfaceGlass or SurfaceMinimal).
func Surface() SurfacePreset {
	stateMu.RLock()
	defer stateMu.RUnlock()
	if surfacePreset == "" {
		return SurfaceGlass
	}
	return surfacePreset
}

// SetSurface switches the active surface preset; returns true when it changed.
func SetSurface(preset SurfacePreset) bool {
	norm := NormalizeSurface(string(preset))
	stateMu.Lock()
	defer stateMu.Unlock()
	changed := surfacePreset != norm
	surfacePreset = norm
	return changed
}

// IsGlassSurface reports whether Apple Glass is the active surface preset.
func IsGlassSurface() bool { return Surface() == SurfaceGlass }

// IsMinimalSurface reports whether Crafted Minimal is the active surface preset.
func IsMinimalSurface() bool { return Surface() == SurfaceMinimal }

// UIFont returns the active UI font size in points ("small" -> 12, default -> 13, "large" -> 15).
func UIFont() float32 {
	stateMu.RLock()
	scale := uiFontScale
	stateMu.RUnlock()
	switch scale {
	case "small":
		return 12
	case "large":
		return 15
	default:
		return 13
	}
}

// UIFontSmall returns the secondary UI font size (UIFont() - 1).
func UIFontSmall() float32 {
	return UIFont() - 1
}

// SetUIFontScale sets the UI font scale ("small", "large", or default/empty for 13pt).
func SetUIFontScale(scale string) {
	stateMu.Lock()
	uiFontScale = strings.TrimSpace(scale)
	stateMu.Unlock()
}

// UIFamily returns the active UI font family, falling back to SystemFont when unset.
func UIFamily() string {
	stateMu.RLock()
	fam := uiFamily
	stateMu.RUnlock()
	if fam == "" {
		return SystemFont
	}
	return fam
}

// SetUIFamily overrides the UI font family (empty string restores SystemFont).
func SetUIFamily(family string) {
	stateMu.Lock()
	uiFamily = strings.TrimSpace(family)
	stateMu.Unlock()
}

// MonoFamily returns the platform monospace font family.
func MonoFamily() string {
	return MonoFont
}
