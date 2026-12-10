//go:build windows

package theme

const (
	// SystemFont is left empty so the renderer resolves Windows' native UI sans-serif fallback.
	SystemFont = ""
	// NumeralFont is left empty to inherit the platform UI sans-serif numeral metrics.
	NumeralFont = ""
	// MonoFont is the platform monospace font family.
	MonoFont = "Consolas"

	// TrafficLightsW is the left header inset on non-macOS platforms.
	TrafficLightsW float32 = 12.0
)

func glassDefault() bool { return true }
