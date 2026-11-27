//go:build windows

package theme

const (
	// SystemFont is the platform UI sans-serif family.
	SystemFont = ".SystemUIFont"
	// NumeralFont is the numeral font family.
	NumeralFont = "Helvetica Neue"
	// MonoFont is the platform monospace font family.
	MonoFont = "Consolas"

	// TrafficLightsW is the left header inset on non-macOS platforms.
	TrafficLightsW float32 = 12.0
)

func glassDefault() bool { return true }
