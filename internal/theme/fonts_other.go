//go:build !darwin && !windows

package theme

const (
	// SystemFont is left empty so the renderer resolves the platform's native UI sans-serif fallback.
	SystemFont = ""
	// NumeralFont is the numeral font family.
	NumeralFont = SystemFont
	// MonoFont is the platform monospace font family.
	MonoFont = "Noto Sans Mono"

	// TrafficLightsW is the left header inset on non-macOS platforms.
	TrafficLightsW float32 = 12.0
)

func glassDefault() bool { return false }
