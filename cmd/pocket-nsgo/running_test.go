package main

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/frostyard/pocket/internal/pocket"
)

func TestRunningRefreshStopsWhenHiddenAndDropsOldSignIn(t *testing.T) {
	var timers []func()
	var ran func() int
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		ran = countPosts(a)
		a.opts.After = func(_ time.Duration, fn func()) { timers = append(timers, fn) }
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			return reply(r, `{"sessions":[],"schedules":[]}`), nil
		})}
	})
	inspectorDo(app, a, func() {
		a.selected = "x:motion"
		a.loadRunning()
	})
	inspectorWait(t, app, func() bool { return !a.running.loading })
	if len(timers) != 1 {
		t.Fatal("refresh was not scheduled")
	}
	inspectorDo(app, a, func() {
		a.selected = "x:inbox"
		timers[0]()
	})
	if a.running.loading || len(timers) != 1 {
		t.Fatal("hidden board kept polling")
	}
	var old *runningState
	before := ran()
	inspectorDo(app, a, func() {
		a.selected = "x:motion"
		a.loadRunning()
		old = a.running
		a.reset()
	})
	inspectorWait(t, app, func() bool { return ran() > before })
	if a.running != nil || old.data == nil {
		t.Fatal("old callback revived the board")
	}
}

func TestBackgroundUsesTaskIDAndIgnoresOldOutput(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	stopped := make(chan struct{}, 1)
	var ran func() int
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		ran = countPosts(a)
		a.opts.After = func(time.Duration, func()) {}
		a.current = 7
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/api/c/7/background":
				return reply(r, `{"tasks":[{"id":"bg-1","taskId":42,"command":"make test","status":"running"}]}`), nil
			case "/api/c/7/background/42/stop":
				stopped <- struct{}{}
				return reply(r, `{}`), nil
			case "/api/c/7/background/bg-1/output":
				close(entered)
				<-release
				return reply(r, `{"text":"old output"}`), nil
			default:
				return reply(r, `{}`), nil
			}
		})}
	})
	inspectorDo(app, a, a.openBackground)
	inspectorWait(t, app, func() bool { return !a.background.loading })
	inspectorDo(app, a, func() { a.stopBackground(a.background.tasks[0]) })
	inspectorWait(t, app, func() bool { return !a.background.busy && !a.background.loading })
	if len(stopped) != 1 {
		t.Fatal("background stop route was not called")
	}
	inspectorDo(app, a, func() {
		a.background.selected = "bg-1"
		a.loadBackground()
	})
	<-entered
	inspectorDo(app, a, func() { a.background = nil })
	before := ran()
	close(release)
	inspectorWait(t, app, func() bool { return ran() > before })
	if a.background != nil {
		t.Fatal("old output reopened the reader")
	}
}

func TestScheduleEditKeepsVersionRepeatAndDraftOnConflict(t *testing.T) {
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodGet {
				return withStatus(r, 404, `{}`), nil // the session's other reads
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body["version"] != "4" || body["text"] != "new message" || body["every"].(map[string]any)["minutes"] != float64(120) {
				t.Errorf("lost edit fields: %v", body)
			}
			return withStatus(r, 409, `{"error":"Someone changed this schedule while you edited it."}`), nil
		})}
	})
	var f *scheduleForm
	inspectorDo(app, a, func() {
		a.current = 7
		version := "4"
		a.editSchedule(pocket.Schedule{ID: "s1", Text: "old", Next: pocket.Millis(a.opts.Now().UnixMilli()), Zone: "UTC", Version: &version, Every: json.RawMessage(`{"minutes":120}`)})
		f = a.scheduleForm
		f.text = "new message"
		a.saveSchedule(f)
		a.saveSchedule(f)
	})
	inspectorWait(t, app, func() bool { return !a.scheduleBusy })
	if !f.open || f.err == "" || f.text != "new message" || *f.schedule.Version != "4" {
		t.Fatal("conflict lost draft or changed its version")
	}
	inspectorHas(t, app, "id:schedule-dialog", "Close this form and open Edit again to use the latest schedule.")
}

// runningBoard is a running board with a task, a subagent's stalled
// generation and a schedule.
func runningBoard(t *testing.T) *pocket.RunningBoard {
	t.Helper()
	var board pocket.RunningBoard
	if err := pocket.Decode([]byte(`{"sessions":[{"id":7,"title":"Build the example app","tasks":[{"id":42,"kind":"pocket.background","conversationId":7,"label":"running make test","status":"running"},{"id":43,"kind":"pi.generation","conversationId":9,"subagent":"helper","label":"writing an answer","status":"running","stalled":1794497400000},{"id":44,"kind":"pocket.schedule","conversationId":7,"label":"hidden","status":"waiting"}]}],"schedules":[{"id":"s1","session":7,"sessionTitle":"Build the example app","text":"Check the nightly build","next":1794528000000,"zone":"UTC","repeat":"every 2 hours"}]}`), &board); err != nil {
		t.Fatal(err)
	}
	return &board
}

// TestRunningNowShowsTasksAndSchedules draws Running now with a board:
// one card, the session's tasks under its head, which opens it, but the
// schedule's own task; Stop for an owner only; and the scheduled
// message under its own head.
func TestRunningNowShowsTasksAndSchedules(t *testing.T) {
	stopped := make(chan string, 1)
	app, a := startPart(t, func(a *App) {
		a.opts.After = func(time.Duration, func()) {}
		a.running = &runningState{data: runningBoard(t)}
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodPost {
				stopped <- r.URL.Path
			}
			return reply(r, `{"sessions":[],"schedules":[]}`), nil
		})}
	}, func(cx *core.Scope, a *App) core.Node { return a.runningSection(cx) })
	inspectorHas(t, app, "id:running-now", "Running now", "Build the example app", "running make test", "helper: writing an answer",
		"Check the nightly build", "every 2 hours")
	if app.Exists(`text:"hidden"`) {
		t.Error("a schedule's own task shows as running work")
	}
	app.Find("id:running-cards >> id:running-head-7")
	app.Find("id:running-group-7 >> id:running-7:42")
	app.Find("id:running-group-7 >> id:running-9:43")
	inspectorHas(t, app, "id:running-group-7", "stalled since")
	app.Find("id:running-cards >> id:running-head-schedules")
	app.Find("role:button Open running session 7")
	app.Find("role:button Open the schedule: Check the nightly build")
	app.Press("role:button Stop task 42 in session 7")
	inspectorWait(t, app, func() bool { return len(stopped) == 1 && !a.running.busy })
	if got := <-stopped; got != "/api/c/7/background/42/stop" {
		t.Errorf("stopped %s", got)
	}
	inspectorDo(app, a, func() {
		a.running = &runningState{data: runningBoard(t)}
		a.hello.User.Role = "viewer"
	})
	if app.Exists("role:button Stop task 42 in session 7") {
		t.Error("a viewer is offered Stop")
	}
	inspectorDo(app, a, func() { a.running = &runningState{data: &pocket.RunningBoard{}} })
	inspectorHas(t, app, "id:running-now", "No running tasks or scheduled messages.")
	inspectorDo(app, a, func() { a.running = &runningState{loading: true, err: "the server answered 503"} })
	inspectorHas(t, app, "id:running-now", "Reading running work…", "Reading running work: the server answered 503")
}

// TestSchedulesSectionControlsFollowRoleAndVersion reads the session's
// scheduled messages in the inspector: Edit and Pause on a server that
// versions them, Cancel alone on one that does not, and no control for a
// viewer.
func TestSchedulesSectionControlsFollowRoleAndVersion(t *testing.T) {
	app, a := startWindow(t, testOptions(t), teamFixture)
	board := runningBoard(t)
	inspectorDo(app, a, func() {
		a.open(2)
		a.view.Schedules = board.Schedules
		version := "0"
		a.view.Schedules[0].Version = &version
	})
	inspectorHas(t, app, "id:inspector-schedules", "Scheduled messages", "Check the nightly build")
	app.Find("id:inspector-schedules >> role:button Edit")
	app.Find("id:inspector-schedules >> role:button Pause")
	app.Find("id:inspector-schedules >> role:button Schedule a message")
	inspectorDo(app, a, func() { a.hello.User.Role = "viewer" })
	for _, b := range []string{"Edit", "Pause", "Cancel the scheduled message", "Schedule a message"} {
		if app.Exists("id:inspector-schedules >> role:button " + b) {
			t.Errorf("viewer offered %s", b)
		}
	}
	inspectorDo(app, a, func() {
		a.hello.User.Role = "owner"
		a.view.Schedules[0].Version = nil
	})
	if app.Exists("id:inspector-schedules >> role:button Edit") || app.Exists("id:inspector-schedules >> role:button Pause") {
		t.Error("old server offered unsupported controls")
	}
	app.Find("id:inspector-schedules >> role:button Cancel the scheduled message")
	inspectorDo(app, a, func() { a.view.Schedules = nil })
	inspectorHas(t, app, "id:inspector-schedules", "Nothing scheduled.")
}
