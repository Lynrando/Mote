// Package assets embeds Mote's 100% ISC-licensed Lucide SVG icon set
// (see LICENSE-lucide) with zero third-party UI library dependencies.
// All SVGs use a uniform 24x24 viewBox, stroke="currentColor", stroke-width="1.75",
// round caps/joins, and parse lazily into cached *ui.SVG instances.
package assets

import (
	"embed"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
)

//go:embed icons/*.svg
var iconFS embed.FS

// aliases maps Mote semantic icon names (shell, design, gallery, editor,
// table, settings, whiteboard) to their canonical ISC Lucide icon filenames.
var aliases = map[string]string{
	// Shell & navigation
	"sidebar":          "panel-left",
	"collapse-sidebar": "panel-left-close",
	"settings-gear":    "settings",
	"settings-back":    "chevron-left",
	"close":            "x",
	"more-horizontal":  "ellipsis",
	"more-vertical":    "ellipsis-vertical",
	"disclosure":       "chevron-right",
	"tree-triangle":    "chevron-right",
	"triangle-right":   "chevron-right",
	"triangle-down":    "chevron-down",
	"caret-down":       "chevron-down",
	"caret-up":         "chevron-up",
	"code-fold-down":   "chevron-down",
	"code-fold-right":  "chevron-right",
	"page-width":       "move-horizontal",
	"fit-page":         "maximize",
	"section-add":      "plus",
	"home-filled":      "home",
	"export":           "log-out",
	"button-link":      "external-link",

	// Documents, folders, files, trash
	"bin":            "trash-2",
	"trash":          "trash-2",
	"trash-search":   "search",
	"restore":        "rotate-ccw",
	"image-reset":    "rotate-ccw",
	"doc":            "file-text",
	"doc-md":         "file-text",
	"doc-blue":       "file-text",
	"doc-blue-lines": "file-text",
	"doc-info":       "file-text",
	"doc-blocks":     "files",
	"template":       "files",
	"doc-table":      "file-spreadsheet",
	"table-import":   "file-spreadsheet",
	"file-page":      "file",
	"file-fold":      "folder",
	"file-g-text":    "file-text",
	"file-g-pdf":     "file-text",
	"file-g-word":    "file-text",
	"file-g-ppt":     "file-text",
	"file-g-code":    "file-code",
	"file-g-image":   "file-image",
	"file-g-audio":   "file-audio",
	"file-g-video":   "file-video",
	"file-g-excel":   "file-spreadsheet",
	"file-g-zip":     "file-archive",
	"pin-filled":     "pin",

	// Views, sorting, filtering, batch
	"view-grid":          "layout-grid",
	"view-card":          "layout-grid",
	"view-preview":       "layout-dashboard",
	"view-list":          "list",
	"view-settings":      "sliders-horizontal",
	"view-text":          "type",
	"sort-down":          "arrow-down-wide-narrow",
	"sort-up":            "arrow-up-narrow-wide",
	"text-search":        "list-filter",
	"batch":              "list-checks",
	"catalogue-list":     "table-of-contents",
	"catalogue-collapse": "list-collapse",

	// Editor blocks, formatting, tables
	"todo":            "square-check",
	"todo-check":      "check",
	"divider":         "minus",
	"callout":         "message-square-quote",
	"button":          "square-plus",
	"caption":         "type",
	"image-broken":    "image-off",
	"indent-decrease": "list-indent-decrease",
	"indent-increase": "list-indent-increase",
	"indent-align":    "align-left",
	"paragraph-focus": "align-left",
	"valign-top":      "align-start-vertical",
	"valign-middle":   "align-center-vertical",
	"valign-bottom":   "align-end-vertical",
	"wrap-text":       "text-wrap",
	"undo":            "undo-2",
	"redo":            "redo-2",
	"arrow-undo":      "undo-2",
	"arrow-redo":      "redo-2",
	"row-add":         "between-horizontal-end",
	"column-add":      "between-vertical-end",
	"merge-cells":     "table-cells-merge",
	"split-cells":     "table-cells-split",
	"distribute-cols": "columns-3",
	"header-row":      "table-header-row",
	"header-col":      "table-header-col",

	// Table / database field types
	"ft-text":   "type",
	"ft-select": "circle-chevron-down",
	"ft-multi":  "tags",
	"ft-number": "sigma",
	"ft-date":   "calendar",
	"ft-check":  "square-check",
	"ft-person": "user",
	"ft-link":   "link",
	"ft-attach": "paperclip",
	"ft-lock":   "lock",

	// Whiteboard, Collection & drawing tools
	"board":         "shapes",
	"whiteboard":    "shapes",
	"canvas":        "shapes",
	"collection":    "layers",
	"details-panel": "panel-right",
	"pointer":       "mouse-pointer-2",
	"shape-square":  "square",
	"shape-circle":  "circle",
	"shape-line":    "minus",
	"circle-filled": "circle-dot",
	"layer-front":   "layers",
	"swatch-none":   "slash",
	"one-to-one":    "scan",

	// Status, feedback, media, emoji categories
	"check-circle":    "circle-check",
	"info-mark":       "info",
	"circle-question": "circle-help",
	"search-clear":    "circle-x",
	"equation-error":  "circle-alert",
	"eye-open":        "eye",
	"reminder":        "bell",
	"reminder-filled": "bell",
	"play-filled":     "play",
	"pause-filled":    "pause",
	"spinner":         "loader-circle",
	"emoji-frequent":  "clock",
	"emoji-foods":     "apple",
	"emoji-objects":   "lightbulb",
	"emoji-people":    "user",
	"emoji-places":    "globe",
	"emoji-activity":  "flame",
	"emoji-nature":    "leaf",
	"emoji-symbols":   "diamond",
}

const fallbackDotSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/></svg>`

var (
	svgCache     sync.Map // canonical name -> *ui.SVG
	fallbackOnce sync.Once
	fallbackSVG  *ui.SVG

	namesOnce     sync.Once
	canonicalList []string
	canonicalSet  map[string]struct{}
)

func initIndex() {
	namesOnce.Do(func() {
		entries, err := fs.ReadDir(iconFS, "icons")
		if err != nil {
			canonicalSet = map[string]struct{}{}
			return
		}
		canonicalSet = make(map[string]struct{}, len(entries))
		list := make([]string, 0, len(entries))
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".svg") {
				continue
			}
			name := strings.TrimSuffix(e.Name(), ".svg")
			canonicalSet[name] = struct{}{}
			list = append(list, name)
		}
		sort.Strings(list)
		canonicalList = list
	})
}

func normalize(name string) string {
	name = strings.TrimSpace(name)
	name = strings.TrimSuffix(name, ".svg")
	return name
}

// Resolve maps a canonical icon name or alias to its canonical Lucide filename.
func Resolve(name string) (string, bool) {
	initIndex()
	n := normalize(name)
	if n == "" {
		return "", false
	}
	if _, ok := canonicalSet[n]; ok {
		return n, true
	}
	if target, ok := aliases[n]; ok {
		if _, exists := canonicalSet[target]; exists {
			return target, true
		}
	}
	return "", false
}

// Has reports whether an icon with the given canonical name or alias exists.
func Has(name string) bool {
	_, ok := Resolve(name)
	return ok
}

// RawSVG returns the embedded UTF-8 SVG bytes for name (canonical or alias).
func RawSVG(name string) ([]byte, bool) {
	canonical, ok := Resolve(name)
	if !ok {
		return nil, false
	}
	data, err := iconFS.ReadFile(path.Join("icons", canonical+".svg"))
	if err != nil {
		return nil, false
	}
	return data, true
}

// Icon returns the lazily parsed and cached *ui.SVG for name (canonical or alias),
// or nil if unknown or invalid. Safe for concurrent calls from any goroutine.
func Icon(name string) *ui.SVG {
	canonical, ok := Resolve(name)
	if !ok {
		return nil
	}
	if cached, found := svgCache.Load(canonical); found {
		return cached.(*ui.SVG)
	}
	data, err := iconFS.ReadFile(path.Join("icons", canonical+".svg"))
	if err != nil {
		return nil
	}
	parsed, err := ui.ParseSVG(data)
	if err != nil {
		return nil
	}
	actual, _ := svgCache.LoadOrStore(canonical, parsed)
	return actual.(*ui.SVG)
}

// MustIcon returns Icon(name), or a neutral fallback dot SVG if name is unknown
// so UI views never panic on a missing icon name.
func MustIcon(name string) *ui.SVG {
	if s := Icon(name); s != nil {
		return s
	}
	fallbackOnce.Do(func() {
		fallbackSVG = ui.MustParseSVG([]byte(fallbackDotSVG))
	})
	return fallbackSVG
}

// Names returns a sorted copy of all canonical embedded Lucide icon names.
func Names() []string {
	initIndex()
	out := make([]string, len(canonicalList))
	copy(out, canonicalList)
	return out
}

// AliasNames returns a sorted slice of all registered Mote icon aliases.
func AliasNames() []string {
	out := make([]string, 0, len(aliases))
	for k := range aliases {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
