package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embeddedFS embed.FS

// DistFS returns the embedded web/dist filesystem rooted at dist/.
func DistFS() (fs.FS, error) {
	return fs.Sub(embeddedFS, "dist")
}
