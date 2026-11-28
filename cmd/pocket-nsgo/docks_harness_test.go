package main

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// The composer's harness: the App on the made-up team (teamFixture), with
// the composer's views drawn on their own, as the MyGo client's tests drew
// them with a tester of a view, or nothing drawn for the logic's tests.

// dockHTTP answers a test's routes with a function.
type dockHTTP func(*http.Request) (*http.Response, error)

func (f dockHTTP) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// dockWidthPt and dockHeightPt are the harness window's size, the MyGo
// tests' conversation pane.
const dockWidthPt, dockHeightPt = 900, 600

// startDocks starts the App on the made-up team in a window of w by h
// points: setup changes it before the first draw, and draw, when set, is
// what the window shows beside the toasts and the dialogs.
func startDocks(t *testing.T, w, h core.Points, setup func(a *App), draw func(a *App, cx *core.Scope) core.Node) (*nsgotest.App, *App) {
	t.Helper()
	opts := testOptions(t)
	var a *App
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		if err := workspaceui.Apply(cx); err != nil {
			t.Log(err)
		}
		var err error
		a, err = newApp(cx, opts)
		if err != nil {
			t.Fatal(err)
		}
		a.applyTheme()
		teamFixture(a)
		if setup != nil {
			setup(a)
		}
		a.bindKeys(cx)
		if draw == nil {
			// The logic's tests read the toasts as the MyGo tests did.
			a.ui.toasts = nil
			return workspaceui.Frame(core.View{Style: ui.FillRest})
		}
		return workspaceui.Frame(core.View{Style: ui.FillRest, Children: []core.Node{draw(a, cx)}}, a.ui.toasts.view(), core.Dynamic(a.alert), a.dialogs())
	}, nsgotest.Size(w, h))
	if a == nil {
		t.Fatal("the harness made no App")
	}
	return app, a
}

// startLogic starts the App with nothing of the composer drawn, for the
// tests of its logic; its toasts go to pendingToasts.
func startLogic(t *testing.T) (*nsgotest.App, *App) {
	t.Helper()
	return startDocks(t, dockWidthPt, dockHeightPt, nil, nil)
}

// conversationDocks are the docks and the field as the conversation pane
// stacks them under its transcript.
func conversationDocks(a *App, cx *core.Scope) core.Node {
	return core.View{Style: ui.FillRest, Children: []core.Node{
		core.View{TestID: "transcript-room", Style: ui.FillRest},
		a.approvalsDock(cx), a.queueDock(cx), a.subagentsPin(cx), a.parentPin(cx), a.composerView(cx),
	}}
}

// dockRedraw tells the views of a change a test made to the App, and
// settles.
func dockRedraw(app *nsgotest.App, a *App) {
	a.changed()
	app.Settle()
}

// dockToasts are the toasts shown and waiting, oldest first.
func dockToasts(a *App) []string {
	out := append([]string(nil), a.pendingToasts...)
	if t := a.ui.toasts; t != nil {
		if n := t.shown.GetUntracked(); n != nil {
			out = append(out, n.Title)
		}
		for _, n := range t.queue {
			out = append(out, n.Title)
		}
	}
	return out
}

// countPosts counts the functions handed to the UI thread that have run,
// as the MyGo tests' loop.Ran did.
func countPosts(a *App) func() int {
	n := 0
	post := a.post
	a.post = func(fn func()) { post(func() { fn(); n++ }) }
	return func() int { return n }
}

// textCount counts the texts of the window that hold want.
func textCount(app *nsgotest.App, want string) int {
	return len(app.Query("text:" + want))
}

// dockWhole reports whether b is drawn whole inside a window of height h.
func dockWhole(b core.Bounds, h core.Points) bool {
	return b.Size.Height > 0 && b.Origin.Y >= 0 && b.Origin.Y+b.Size.Height <= h
}

// dockPicture saves what the window shows as name.png when the suite
// takes pictures (snapshotDir).
func dockPicture(t *testing.T, app *nsgotest.App, name string) {
	t.Helper()
	dir := snapshotDir()
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nsgo-"+name+".png"), app.CapturePNG(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestPicturesComposer saves the composer and its docks as pictures when
// the suite takes them; headless, NSGo has no pixels and the test skips.
func TestPicturesComposer(t *testing.T) {
	if snapshotDir() == "" {
		t.Skip("POCKET_SNAPSHOT_DIR is not set")
	}
	app, _ := startDocks(t, dockWidthPt, dockHeightPt, func(a *App) {
		a.current = 7
		a.composer.reset(7)
		a.view.Live.Busy = true
		a.view.Approvals = []pocket.Approval{{ID: "ap1", Tool: "bash", Subject: "git push origin main", Reason: "It pushes to the default branch"}}
		a.view.Inbox = []pocket.QueueRow{{ID: 42, By: "u1", Mode: "followUp", Text: "[from: Brian] Check the tests"}}
		a.view.Subagents = []pocket.Subagent{{Name: "Agrippa", ConversationID: 11, Busy: true, Asked: "Find the network config"}}
		a.byID[7] = &pocket.Session{ID: 7, Title: "Build", Background: 2}
	}, conversationDocks)
	dockPicture(t, app, "composer-docks")
}
