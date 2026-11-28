package main

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/frostyard/pocket/internal/pocket"
)

// The session list's background count drives the composer's pill: only the
// open session's count shows, it follows each new list, and none hides it.
func TestBackgroundNowFollowsSessionList(t *testing.T) {
	_, a := startLogic(t)
	var list []pocket.Session
	if err := pocket.Decode([]byte(`[{"id":7,"title":"Build","background":2},{"id":9,"title":"Other","background":5}]`), &list); err != nil {
		t.Fatal(err)
	}
	a.setSessions(list)
	if got := a.backgroundNow(); got != 0 {
		t.Fatalf("no open session counted %d", got)
	}
	a.current = 7
	if got := a.backgroundNow(); got != 2 {
		t.Fatalf("open session counted %d, want 2", got)
	}
	a.setSessions([]pocket.Session{{ID: 7, Title: "Build"}, {ID: 9, Background: 5}})
	if got := a.backgroundNow(); got != 0 {
		t.Fatalf("finished tasks still counted %d", got)
	}
	a.current = 8
	if got := a.backgroundNow(); got != 0 {
		t.Fatalf("unknown session counted %d", got)
	}
	if got := backgroundTitle(1); got != "1 command runs in the background: open Background tasks to watch or stop it" {
		t.Fatalf("title %q", got)
	}
	if got := backgroundTitle(3); got != "3 commands run in the background: open Background tasks to watch or stop them" {
		t.Fatalf("title %q", got)
	}
}

// backgroundRoutes answers the background routes of session 7, and records
// the paths asked.
type backgroundRoutes struct {
	mu    sync.Mutex
	paths []string
}

func (b *backgroundRoutes) RoundTrip(r *http.Request) (*http.Response, error) {
	b.mu.Lock()
	b.paths = append(b.paths, r.URL.Path)
	b.mu.Unlock()
	switch r.URL.Path {
	case "/api/c/7/background":
		return reply(r, `{"tasks":[{"id":"bg-1","taskId":42,"command":"make test","status":"running"}]}`), nil
	case "/api/c/7/background/bg-1/output":
		return reply(r, `{"text":"\u001b[32mok\u001b[0m  ./internal/pocket\n","skipped":2048}`), nil
	case "/api/c/7/background/42/stop":
		return reply(r, `{}`), nil
	}
	return snapshotHTTP{}.RoundTrip(r)
}

func (b *backgroundRoutes) asked(path string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, p := range b.paths {
		if p == path {
			n++
		}
	}
	return n
}

func TestComposerBackgroundPillOpensTasks(t *testing.T) {
	routes := &backgroundRoutes{}
	app, a := startDocks(t, 850, 900, func(a *App) {
		a.opts.After = func(time.Duration, func()) {}
		a.current = 7
		a.composer.reset(7)
		a.link.client.HTTP = &http.Client{Transport: routes}
		a.setSessions([]pocket.Session{{ID: 7, Title: "Build the example app"}})
	}, func(a *App, cx *core.Scope) core.Node { return a.composerView(cx) })
	if app.Exists("text:in background") {
		t.Fatal("pill shown with no background task")
	}
	a.setSessions([]pocket.Session{{ID: 7, Title: "Build the example app", Background: 1}})
	dockRedraw(app, a)
	if !app.Exists("text:1 in background") {
		t.Fatal("pill absent while a task runs")
	}
	app.Press("role:button " + backgroundTitle(1))
	app.WaitUntil(dockWait, func() bool { return a.background != nil && !a.background.loading })
	if !a.background.open || a.background.session != 7 || routes.asked("/api/c/7/background") != 1 || len(a.background.tasks) != 1 {
		t.Fatal("click did not open the session's background tasks")
	}
	app.Settle()
	for _, want := range []string{"Background tasks", "make test", "running"} {
		if !app.Exists("text:" + want) {
			t.Errorf("the dialog lacks %q: %q", want, app.Texts())
		}
	}

	// Output shows the task's latest output without its terminal controls.
	app.Press("role:button Output for bg-1")
	app.WaitUntil(dockWait, func() bool { return a.background.output != nil })
	app.Settle()
	for _, want := range []string{"Output · bg-1", "Latest output; 2048 earlier bytes omitted", "ok  ./internal/pocket"} {
		if !app.Exists("text:" + want) {
			t.Errorf("the output lacks %q: %q", want, app.Texts())
		}
	}
	if app.Exists("text:[32m") {
		t.Error("the output keeps terminal controls")
	}

	// Stop stops the task through the background route.
	app.Press("role:button Stop background bg-1")
	app.WaitUntil(dockWait, func() bool { return routes.asked("/api/c/7/background/42/stop") == 1 && !a.background.busy })

	// Close closes the dialog; the pill goes once the tasks end.
	app.Press("role:button Close")
	if a.background.open || app.Exists("text:Output · bg-1") {
		t.Fatal("Close left the dialog open")
	}
	a.setSessions([]pocket.Session{{ID: 7, Title: "Build the example app"}})
	dockRedraw(app, a)
	if app.Exists("text:in background") {
		t.Fatal("pill stayed after the tasks ended")
	}
}

// The dialog reads the tasks again every 3 seconds while it is open, and
// stops once it is closed.
func TestBackgroundDialogRefreshesWhileOpen(t *testing.T) {
	routes := &backgroundRoutes{}
	var timers []func()
	app, a := startDocks(t, 850, 900, func(a *App) {
		a.opts.After = func(d time.Duration, fn func()) {
			if d == 3*time.Second {
				timers = append(timers, fn)
			}
		}
		a.current = 7
		a.composer.reset(7)
		a.link.client.HTTP = &http.Client{Transport: routes}
	}, func(a *App, cx *core.Scope) core.Node { return a.composerView(cx) })
	a.openBackground()
	app.WaitUntil(dockWait, func() bool { return !a.background.loading && len(timers) == 1 })
	timers[0]()
	app.WaitUntil(dockWait, func() bool { return routes.asked("/api/c/7/background") == 2 && !a.background.loading })
	a.background.open = false
	a.changed()
	timers[1]()
	app.Settle()
	if n := routes.asked("/api/c/7/background"); n != 2 {
		t.Fatalf("a closed dialog read the tasks again: %d reads", n)
	}
	if strings.Contains(strings.Join(app.Texts(), "\n"), "Background tasks") {
		t.Fatal("the closed dialog still shows")
	}
}

// The window places the Background tasks dialog over the shell.
func TestBackgroundDialogShowsInTheWindow(t *testing.T) {
	app, a := startTeam(t)
	a.opts.After = func(time.Duration, func()) {}
	a.current = 3
	a.background = &backgroundState{session: 3, open: true, tasks: []pocket.BackgroundTask{{ID: "bg-9", TaskID: 9, Command: "go test ./...", Status: "exited", Outcome: "exit 0"}}}
	dockRedraw(app, a)
	for _, want := range []string{"Background tasks", "go test ./...", "exit 0"} {
		if !app.Exists("text:" + want) {
			t.Errorf("the window's dialog lacks %q: %q", want, app.Texts())
		}
	}
	if app.Exists("role:button Stop background bg-9") {
		t.Error("a task that ended can be stopped")
	}
}
