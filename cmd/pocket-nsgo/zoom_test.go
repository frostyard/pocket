package main

import "testing"

func TestZoomStepsThroughItsLevels(t *testing.T) {
	a, _ := teamLoopApp(t)
	if z := a.zoom(); z != 1 {
		t.Fatalf("zoom with none saved = %v, want 1", z)
	}
	for _, step := range []struct {
		by   int
		want float32
	}{{1, 1.1}, {1, 1.25}, {-3, 0.9}, {-20, 0.5}, {-1, 0.5}, {100, 3}, {1, 3}} {
		a.zoomBy(step.by)
		if z := a.zoom(); z != step.want {
			t.Fatalf("zoomBy(%d) = %v, want %v", step.by, z, step.want)
		}
	}
	a.setZoom(1)
	if a.settings.Zoom != 0 {
		t.Errorf("100%% saves %v, want none", a.settings.Zoom)
	}
	// A zoom written into the file by hand shows as the nearest level.
	a.settings.Zoom = 1.3
	if z := a.zoom(); z != 1.25 {
		t.Errorf("a saved 1.3 zooms to %v, want 1.25", z)
	}
	if got := zoomLabel(0.67); got != "67%" {
		t.Errorf("zoomLabel(0.67) = %q", got)
	}
}

// commandOn says whether command id runs now.
func commandOn(a *App, id string) bool {
	for _, c := range a.commands() {
		if c.id == id {
			if c.enabled == nil {
				return true
			}
			ok, _ := c.enabled()
			return ok
		}
	}
	return false
}

// TestZoomCommandsSaveAndZoomTheWindow: the zoom keys save the zoom, the
// window shows at it, and the commands stop at the ends.
func TestZoomCommandsSaveAndZoomTheWindow(t *testing.T) {
	a, loop := teamLoopApp(t)
	tt := windowOf(t, a)
	if commandOn(a, "zoom-reset") {
		t.Error("Actual Size is offered at 100%")
	}
	loop.Post(func() { a.runCommand("zoom-in"); a.runCommand("zoom-in") })
	loop.Flush()
	if z := a.shownZoom(); z != 1.25 {
		t.Fatalf("the window shows at %v, want 1.25", z)
	}
	saved, err := a.opts.Store.Load()
	if err != nil || saved.Zoom != 1.25 {
		t.Fatalf("saved zoom %v (%v), want 1.25", saved.Zoom, err)
	}
	if !tt.HasText("Inbox") {
		t.Errorf("the zoomed window lacks the Inbox: %v", tt.Texts())
	}
	writePNG(t, tt, "zoom-125-inbox")
	st := settingsAt(t, a, "appearance")
	if !st.HasText("125%") {
		t.Errorf("Settings does not show the zoom: %v", st.Texts())
	}
	writePNG(t, st, "zoom-125-settings")
	loop.Post(func() { a.closeSettings(); a.runCommand("zoom-reset") })
	loop.Flush()
	if z := a.shownZoom(); z != 1 {
		t.Fatalf("Actual Size shows at %v", z)
	}
	loop.Post(func() { a.setZoom(3) })
	loop.Flush()
	if commandOn(a, "zoom-in") {
		t.Error("Zoom In is offered at the largest zoom")
	}
	loop.Post(func() { a.setZoom(0.5) })
	loop.Flush()
	if commandOn(a, "zoom-out") {
		t.Error("Zoom Out is offered at the smallest zoom")
	}
}

// TestSettingsZoomZoomsTheWindow: the Zoom choice of Settings > Appearance
// saves the zoom and the window shows at it.
func TestSettingsZoomZoomsTheWindow(t *testing.T) {
	a, _ := teamLoopApp(t)
	st := settingsAt(t, a, "appearance")
	st.app.Press(`id:settings-appearance-zoom >> role:combobox`)
	st.app.Press(`role:option "150%"`)
	st.frame()
	if a.settings.Zoom != 1.5 || a.shownZoom() != 1.5 {
		t.Fatalf("zoom %v, shown %v, want 1.5", a.settings.Zoom, a.shownZoom())
	}
}
