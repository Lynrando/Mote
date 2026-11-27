package gallery

import (
	"fmt"
	"os"
	"strings"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Wanted reports whether this launch requests the standalone component gallery
// (`--components` anywhere in args, or `MOTE_COMPONENTS=1` / `true`).
func Wanted(args []string) bool {
	for _, a := range args {
		if a == "--components" {
			return true
		}
	}
	v := strings.TrimSpace(os.Getenv("MOTE_COMPONENTS"))
	return v == "1" || strings.EqualFold(v, "true")
}

func formatColorHex(c ui.Color) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

// BuildWindowOptions constructs the standalone MyGo window options for the
// component gallery (1360x900, min 720x480, hidden titlebar with macOS inset
// traffic lights, clean opaque light/dark surface derived from design tokens).
func BuildWindowOptions(content mygo.Content) mygo.WindowOptions {
	var lightBg, darkBg ui.Color
	theme.WithDark(false, func() { lightBg = design.ColorBackground() })
	theme.WithDark(true, func() { darkBg = design.ColorBackground() })

	return mygo.WindowOptions{
		Title:                "Mote 组件库",
		Content:              content,
		Width:                1360,
		Height:               900,
		MinWidth:             720,
		MinHeight:            480,
		TitleBarStyle:        mygo.TitleBarHidden,
		TrafficLightPosition: &mygo.Point{X: 16, Y: 19},
		BackgroundColor:      fmt.Sprintf("light-dark(%s, %s)", formatColorHex(lightBg), formatColorHex(darkBg)),
	}
}

// Run launches the standalone Mote component gallery in a native MyGo window
// without opening ~/.mote, SQLite, or any HTTP server. Must be called from main.
func Run() error {
	g := New()
	var win *mygo.Window

	g.onModeChange = func(mode LookMode) {
		switch mode {
		case LookLight:
			mygo.Theme.SetSource(mygo.ThemeLight)
		case LookDark:
			mygo.Theme.SetSource(mygo.ThemeDark)
		}
		if win != nil && !win.IsDestroyed() {
			win.Invalidate()
		}
	}

	mygo.App.SetName("Mote 组件库")
	mygo.App.OnWindowAllClosed(func() {
		mygo.App.Quit()
	})
	mygo.App.WhenReady(func() {
		dark := mygo.Theme.IsDark()
		if dark {
			g.SetMode(LookDark)
		} else {
			g.SetMode(LookLight)
		}
		win = mygo.NewWindow(BuildWindowOptions(ui.View(g.View)))
	})

	return mygo.App.Run()
}
