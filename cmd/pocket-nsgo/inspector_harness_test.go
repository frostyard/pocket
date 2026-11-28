package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
)

// The inspector's and agent pages' tests share these: a transport of a
// test's own routes, a way to change the App on the UI thread, and a wait
// on the App's state.

// inspectorRoutes answers a test's routes.
type inspectorRoutes func(*http.Request) (*http.Response, error)

func (f inspectorRoutes) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// inspectorDo runs fn on the UI thread, tells the views, and lets the
// window settle.
func inspectorDo(app *nsgotest.App, a *App, fn func()) {
	app.Post(func() {
		fn()
		a.changed()
	})
	app.Settle()
}

// inspectorWait waits until cond holds of the App's state.
func inspectorWait(t *testing.T, app *nsgotest.App, cond func() bool) {
	t.Helper()
	app.WaitUntil(10*time.Second, cond)
}

// inspectorHas fails the test unless scope (a selector; "" for the
// window) shows each text.
func inspectorHas(t *testing.T, app *nsgotest.App, scope string, texts ...string) {
	t.Helper()
	for _, text := range texts {
		sel := "text:" + text
		if scope != "" {
			sel = scope + " >> " + sel
		}
		if !app.Exists(sel) {
			t.Errorf("%s shows no %q: %q", scope, text, app.Texts())
		}
	}
}

// startPart starts a window that shows part alone, over the made-up team,
// with the window's confirmations and dialogs: for a view another area's
// place draws, such as Running now on In motion. setup, when set, changes
// the App's state on the UI thread before the window first draws.
func startPart(t *testing.T, setup func(a *App), part func(cx *core.Scope, a *App) core.Node) (*nsgotest.App, *App) {
	t.Helper()
	opts := testOptions(t)
	var got *App
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		_ = workspaceui.Apply(cx)
		a, err := newApp(cx, opts)
		if err != nil {
			t.Error(err)
			return nil
		}
		got = a
		teamFixture(a)
		if setup != nil {
			setup(a)
		}
		cx.Cleanup(a.Close)
		return workspaceui.Frame(core.View{Style: ui.FillRest.Merge(core.Style{Padding: core.All(workspaceui.SpaceL)}), Children: []core.Node{
			part(cx, a), a.ui.toasts.view(), core.Dynamic(a.alert), a.dialogs(),
		}})
	}, nsgotest.Size(1100, 800))
	if got == nil {
		t.Fatal("the window made no App")
	}
	return app, got
}

// countPosts counts the functions other goroutines hand the UI thread, as
// they run there; call it on the UI thread (in a setup).
func countPosts(a *App) func() int {
	n := 0
	post := a.post
	a.post = func(fn func()) { post(func() { fn(); n++ }) }
	return func() int { return n }
}

// withStatus is reply with another status.
func withStatus(r *http.Request, status int, body string) *http.Response {
	resp := reply(r, body)
	resp.StatusCode = status
	return resp
}
