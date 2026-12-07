package theme

import (
	"strings"
	"sync"
	"sync/atomic"
)

// SurfacePreset selects Mote's visual surface material (sharing one semantic token system).
type SurfacePreset string

const (
	// SurfaceGlass is the default macOS Tahoe translucent frosted glass aesthetic.
	SurfaceGlass SurfacePreset = "glass"
	// SurfaceMinimal is the warm Things 3 / Linear / Mote minimal surface aesthetic.
	SurfaceMinimal SurfacePreset = "minimal"
)

// NormalizeSurface validates and normalizes a surface preset string, defaulting to SurfaceGlass.
func NormalizeSurface(raw string) SurfacePreset {
	if raw == string(SurfaceGlass) {
		return SurfaceGlass
	}
	if raw == string(SurfaceMinimal) {
		return SurfaceMinimal
	}
	if strings.EqualFold(strings.TrimSpace(raw), string(SurfaceMinimal)) {
		return SurfaceMinimal
	}
	return SurfaceGlass
}

// themeState is an immutable snapshot of active theme state published via atomic.Pointer
// so per-frame readers are completely lock-free and allocation-free.
type themeState struct {
	darkMode              bool
	effectiveDark         bool
	fullscreen            bool
	opaqueWindow          bool
	nativeHeaderSupported bool
	surfacePreset         SurfacePreset
	uiFontScale           string
	uiFont                float32
	uiFamily              string
	resolvedUIFamily      string
}

var (
	defaultThemeState = themeState{
		surfacePreset:    SurfaceGlass,
		uiFont:           13,
		resolvedUIFamily: SystemFont,
	}
	currentState atomic.Pointer[themeState]

	// stateMu serializes writers only; readers never acquire it.
	stateMu         sync.Mutex
	schemeStack     []bool
	forceLightDepth int
)

func init() {
	currentState.Store(&defaultThemeState)
}

func resolveEffectiveDark(dark bool, stack []bool, forceLight int) bool {
	if forceLight > 0 {
		return false
	}
	if n := len(stack); n > 0 {
		return stack[n-1]
	}
	return dark
}

func resolveUIFont(scale string) float32 {
	switch scale {
	case "small":
		return 12
	case "large":
		return 15
	default:
		return 13
	}
}

func resolveUIFamily(family string) string {
	if family == "" {
		return SystemFont
	}
	return family
}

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
	return currentState.Load().effectiveDark
}

// SetDark switches the base window scheme; returns true when it changed.
func SetDark(on bool) bool {
	if currentState.Load().darkMode == on {
		return false
	}
	stateMu.Lock()
	cur := currentState.Load()
	if cur.darkMode == on {
		stateMu.Unlock()
		return false
	}
	next := *cur
	next.darkMode = on
	next.effectiveDark = resolveEffectiveDark(on, schemeStack, forceLightDepth)
	currentState.Store(&next)
	stateMu.Unlock()
	return true
}

// WithDark executes fn with the active scheme temporarily overridden to on
// (true = dark, false = light). Re-entrant and panic-safe.
func WithDark(on bool, fn func()) {
	stateMu.Lock()
	schemeStack = append(schemeStack, on)
	cur := currentState.Load()
	eff := resolveEffectiveDark(cur.darkMode, schemeStack, forceLightDepth)
	if cur.effectiveDark != eff {
		next := *cur
		next.effectiveDark = eff
		currentState.Store(&next)
	}
	stateMu.Unlock()
	defer func() {
		stateMu.Lock()
		if len(schemeStack) > 0 {
			schemeStack = schemeStack[:len(schemeStack)-1]
		}
		cur := currentState.Load()
		eff := resolveEffectiveDark(cur.darkMode, schemeStack, forceLightDepth)
		if cur.effectiveDark != eff {
			next := *cur
			next.effectiveDark = eff
			currentState.Store(&next)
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
	cur := currentState.Load()
	if cur.effectiveDark {
		next := *cur
		next.effectiveDark = false
		currentState.Store(&next)
	}
	stateMu.Unlock()
	defer func() {
		stateMu.Lock()
		if forceLightDepth > 0 {
			forceLightDepth--
		}
		cur := currentState.Load()
		eff := resolveEffectiveDark(cur.darkMode, schemeStack, forceLightDepth)
		if cur.effectiveDark != eff {
			next := *cur
			next.effectiveDark = eff
			currentState.Store(&next)
		}
		stateMu.Unlock()
	}()
	fn()
}

// Fullscreen reports whether the main window is currently fullscreen
// (so the sidebar renders as a solid surface instead of glass).
func Fullscreen() bool {
	return currentState.Load().fullscreen
}

// SetFullscreen updates the fullscreen state; returns true when it changed.
func SetFullscreen(on bool) bool {
	if currentState.Load().fullscreen == on {
		return false
	}
	stateMu.Lock()
	cur := currentState.Load()
	if cur.fullscreen == on {
		stateMu.Unlock()
		return false
	}
	next := *cur
	next.fullscreen = on
	currentState.Store(&next)
	stateMu.Unlock()
	return true
}

// OpaqueWindow reports whether the user disabled window translucency.
func OpaqueWindow() bool {
	return currentState.Load().opaqueWindow
}

// SetOpaqueWindow sets whether the window background is opaque.
func SetOpaqueWindow(on bool) {
	if currentState.Load().opaqueWindow == on {
		return
	}
	stateMu.Lock()
	cur := currentState.Load()
	if cur.opaqueWindow == on {
		stateMu.Unlock()
		return
	}
	next := *cur
	next.opaqueWindow = on
	currentState.Store(&next)
	stateMu.Unlock()
}

// NativeHeaderSupported reports whether native glass sidebar material (e.g. macOS Liquid Glass)
// is active behind the sidebar.
func NativeHeaderSupported() bool {
	return currentState.Load().nativeHeaderSupported
}

// SetNativeHeaderSupported toggles whether native glass sidebar material is active.
func SetNativeHeaderSupported(on bool) {
	if currentState.Load().nativeHeaderSupported == on {
		return
	}
	stateMu.Lock()
	cur := currentState.Load()
	if cur.nativeHeaderSupported == on {
		stateMu.Unlock()
		return
	}
	next := *cur
	next.nativeHeaderSupported = on
	currentState.Store(&next)
	stateMu.Unlock()
}

// Surface returns the active Mote surface material preset (SurfaceGlass or SurfaceMinimal).
func Surface() SurfacePreset {
	return currentState.Load().surfacePreset
}

// SetSurface switches the active surface preset; returns true when it changed.
func SetSurface(preset SurfacePreset) bool {
	norm := NormalizeSurface(string(preset))
	if currentState.Load().surfacePreset == norm {
		return false
	}
	stateMu.Lock()
	cur := currentState.Load()
	if cur.surfacePreset == norm {
		stateMu.Unlock()
		return false
	}
	next := *cur
	next.surfacePreset = norm
	currentState.Store(&next)
	stateMu.Unlock()
	return true
}

// IsGlassSurface reports whether Apple Glass is the active surface preset.
func IsGlassSurface() bool { return Surface() == SurfaceGlass }

// IsMinimalSurface reports whether Crafted Minimal is the active surface preset.
func IsMinimalSurface() bool { return Surface() == SurfaceMinimal }

// UIFont returns the active UI font size in points ("small" -> 12, default -> 13, "large" -> 15).
func UIFont() float32 {
	return currentState.Load().uiFont
}

// UIFontSmall returns the secondary UI font size (UIFont() - 1).
func UIFontSmall() float32 {
	return UIFont() - 1
}

// SetUIFontScale sets the UI font scale ("small", "large", or default/empty for 13pt).
func SetUIFontScale(scale string) {
	trimmed := strings.TrimSpace(scale)
	if currentState.Load().uiFontScale == trimmed {
		return
	}
	stateMu.Lock()
	cur := currentState.Load()
	if cur.uiFontScale == trimmed {
		stateMu.Unlock()
		return
	}
	next := *cur
	next.uiFontScale = trimmed
	next.uiFont = resolveUIFont(trimmed)
	currentState.Store(&next)
	stateMu.Unlock()
}

// UIFamily returns the active UI font family, falling back to SystemFont when unset.
func UIFamily() string {
	return currentState.Load().resolvedUIFamily
}

// SetUIFamily overrides the UI font family (empty string restores SystemFont).
func SetUIFamily(family string) {
	trimmed := strings.TrimSpace(family)
	if currentState.Load().uiFamily == trimmed {
		return
	}
	stateMu.Lock()
	cur := currentState.Load()
	if cur.uiFamily == trimmed {
		stateMu.Unlock()
		return
	}
	next := *cur
	next.uiFamily = trimmed
	next.resolvedUIFamily = resolveUIFamily(trimmed)
	currentState.Store(&next)
	stateMu.Unlock()
}

// MonoFamily returns the platform monospace font family.
func MonoFamily() string {
	return MonoFont
}
