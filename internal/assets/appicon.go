package assets

import (
	"bytes"
	_ "embed"
)

//go:embed mote_app_icon.png
var appIconPNG []byte

// AppIconPNG returns a defensive copy of Mote's official 256x256 transparent
// RGBA application icon PNG for runtime Dock / taskbar / window branding.
func AppIconPNG() []byte {
	return bytes.Clone(appIconPNG)
}
