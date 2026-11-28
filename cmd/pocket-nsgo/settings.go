package main

import (
	"fmt"
	"math"
	"runtime"
	"strings"

	"github.com/frostyard/pocket/internal/config"
	"github.com/nsgo-dev/nsgo/core"
)

// prefs is the Settings dialog's state: frostui's layout, and the
// choices it shows in words.
type prefs struct {
	finished string
	theme    string
	zoom     string
}

var finishedChoices = []struct{ value, label string }{
	{config.FinishedMine, "Mine and pinned"},
	{config.FinishedAll, "Every session"},
	{config.FinishedNone, "None"},
}

var themeChoices = []struct{ value, label string }{
	{"", "Follow the system"},
	{"light", "Light"},
	{"dark", "Dark"},
}

// openSettings opens the Settings dialog at page (empty for the first).
func (a *App) openSettings(page string) {
	a.ui.settingsPage = page
	a.ui.settingsOpen.Set(true)
}

func labels(choices []struct{ value, label string }) []string {
	out := make([]string, len(choices))
	for i, ch := range choices {
		out[i] = ch.label
	}
	return out
}

// keyName writes a modifier as the platform names it: Cmd and Option on
// macOS, Ctrl and Alt elsewhere.
func keyName(mod string) string {
	mac := runtime.GOOS == "darwin"
	switch mod {
	case "Cmd", "Ctrl":
		if mac {
			return "⌘"
		}
		return "Ctrl"
	case "Alt":
		if mac {
			return "⌥"
		}
		return "Alt"
	case "Shift":
		if mac {
			return "⇧"
		}
	}
	return mod
}

// keys writes a chord ("Cmd Shift D") as the platform names it.
func keys(chord string) string {
	parts := strings.Fields(chord)
	for i, p := range parts {
		parts[i] = keyName(p)
	}
	return strings.Join(parts, " ")
}

// zoomLevels are the window's zooms, in the steps a browser takes.
var zoomLevels = []float32{0.5, 0.67, 0.75, 0.8, 0.9, 1, 1.1, 1.25, 1.5, 1.75, 2, 2.5, 3}

// zoomIndex is the level nearest to z.
func zoomIndex(z float32) int {
	best := 0
	for i, l := range zoomLevels {
		if math.Abs(float64(l-z)) < math.Abs(float64(zoomLevels[best]-z)) {
			best = i
		}
	}
	return best
}

// zoom is the window's zoom, the level nearest to the saved one; 1 when
// none is saved.
func (a *App) zoom() float32 {
	if a.settings.Zoom <= 0 {
		return 1
	}
	return zoomLevels[zoomIndex(a.settings.Zoom)]
}

// setZoom zooms the window to z and saves it; 1 saves none.
func (a *App) setZoom(z float32) {
	z = zoomLevels[zoomIndex(z)]
	if z == 1 {
		z = 0
	}
	if z == a.settings.Zoom {
		return
	}
	a.settings.Zoom = z
	a.saveSettings()
}

// zoomBy zooms steps levels in (out when negative), staying within the
// levels.
func (a *App) zoomBy(steps int) {
	i := min(max(zoomIndex(a.zoom())+steps, 0), len(zoomLevels)-1)
	a.setZoom(zoomLevels[i])
}

func zoomLabel(z float32) string { return fmt.Sprintf("%d%%", int(math.Round(float64(z)*100))) }

func zoomLabels() []string {
	out := make([]string, len(zoomLevels))
	for i, z := range zoomLevels {
		out[i] = zoomLabel(z)
	}
	return out
}

// applyTheme shows the theme the settings choose: the system's, light or
// dark (the kit's standard, rule 1).
func (a *App) applyTheme() {
	if a.ui.cx == nil {
		return
	}
	switch a.settings.Theme {
	case "light":
		a.ui.cx.SetAppearance(core.AppearanceLight)
	case "dark":
		a.ui.cx.SetAppearance(core.AppearanceDark)
	default:
		a.ui.cx.SetAppearance(core.AppearanceSystem)
	}
}

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) settingsDialog(cx *core.Scope) core.Node { return nil }
