//go:build darwin

package theme

const (
	// SystemFont is the platform UI sans-serif family.
	SystemFont = ".SystemUIFont"
	// NumeralFont is the numeral font family.
	NumeralFont = "Helvetica Neue"
	// MonoFont is the platform monospace font family.
	MonoFont = ".AppleSystemUIFontMonospaced"

	// TrafficLightsW is the left inset reserved beside macOS window traffic lights.
	TrafficLightsW float32 = 92.0
)

func glassDefault() bool { return true }
