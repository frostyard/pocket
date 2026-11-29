package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// motionRoutes answers a test's requests with its own function.
type motionRoutes func(*http.Request) (*http.Response, error)

func (f motionRoutes) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// startPart starts a window that draws one part alone, over the made-up
// team's state: setup changes the state first, then view draws the part
// with the window's dialogs over it, on a desktop, where the keyboard
// focuses what takes presses. The window never connects.
func startMotionPart(t *testing.T, setup func(a *App), view func(cx *core.Scope, a *App) core.Node) (*nsgotest.App, *App) {
	t.Helper()
	opts := testOptions(t)
	var got *App
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		_ = workspaceui.Apply(cx)
		a, err := newApp(cx, opts)
		if err != nil {
			t.Fatal(err)
		}
		got = a
		teamFixture(a)
		if setup != nil {
			setup(a)
		}
		cx.Cleanup(a.Close)
		return workspaceui.Frame(core.View{Style: ui.FillRest, Children: []core.Node{
			ui.ScrollView{Style: ui.FillRest, Children: []core.Node{
				core.View{Style: core.Style{Padding: core.All(workspaceui.SpaceL), Gap: workspaceui.SpaceM}, Children: []core.Node{view(cx, a)}},
			}},
			a.ui.toasts.view(),
			a.dialogs(),
		}})
	}, nsgotest.Size(1100, 1000), nsgotest.Environment(core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop}))
	if got == nil {
		t.Fatal("the window made no App")
	}
	return app, got
}

// see fails the test for each text the window does not show.
func see(t *testing.T, app *nsgotest.App, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if !app.Exists("text:" + text) {
			t.Errorf("missing %q", text)
		}
	}
}

func TestMotionShowsThreadsByWhoMovesThem(t *testing.T) {
	app, a := startTeam(t)
	app.Press("id:place-motion")
	app.Find("id:motion-threads")
	see(t, app, "Waiting on you", "Agents at work", "With the supervisor", "In review", "Plans", "Watching",
		"frostread v0.6.0: release", "Required checks disabled during the 11-11 GitHub outage", "frostmail#288",
		"checks 2026-11-14: flathub review answered", "Closed this week")
	// The run no thread holds is at work on its own.
	app.Find("id:motion-runs")
	see(t, app, "Runs at work", "Plan the Q4 roadmap")
	if app.Exists("id:thread-T1452") {
		t.Fatal("a closed thread shows before its fold opens")
	}
	app.Press("role:button Closed this week")
	app.Find("id:thread-T1452")
	app.Press("id:thread-T1455")
	if a.threadSel != "T1455" {
		t.Fatalf("chosen thread = %q", a.threadSel)
	}
	// A double press opens the thread's session.
	app.DoublePress("id:thread-T1460")
	if a.current != 3 {
		t.Fatalf("session shown = %d, want 3", a.current)
	}
}

func TestMotionWithoutTheDeskSaysNothingIsInMotion(t *testing.T) {
	app, _ := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.desk = desk{}
		a.setSessions(nil)
		a.selected = "x:motion"
	})
	app.Find("text:Nothing in motion")
}

func TestMotionShowsAFailedReadWithTryAgain(t *testing.T) {
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.desk = desk{on: true, err: "The Desk is not reachable"}
		a.selected = "x:motion"
	})
	app.Find("text:Reading the Desk: The Desk is not reachable")
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		return reply(r, `{"threads":[{"id":"T5","title":"Read again","state":"open","next":"agent"}]}`), nil
	})}
	app.Press("role:button Try again")
	app.WaitFor("id:thread-T5", wait)
}

func TestBoardShowsRowsByStateAndLaunchesPicks(t *testing.T) {
	app, a := startTeam(t)
	app.Press("id:place-board")
	app.Find("id:board")
	see(t, app, "8 at once, 0 running · cap 16, 3 count, 2 kept free · 49 of 250 rounds today", "Running", "0 of 8",
		"Picked", "Proposed", "snow: ISO build hygiene", "Desk: thread to session links", "Odrade: after T1460 lands", "Done", "1 shift")
	if !app.Enabled("id:board-launch") || !app.Exists("text:Launch 1") {
		t.Fatal("the launch of the 1 pick is not offered")
	}
	posts := make(chan string, 1)
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			posts <- r.URL.Path
			return reply(r, `{"text":"Rows queued"}`), nil
		}
		return reply(r, `{"supervisor":1,"rows":[]}`), nil
	})}
	app.Press("id:board-launch")
	app.WaitUntil(wait, func() bool { return !a.desk.boardBusy && !a.desk.boardLoading })
	if path := <-posts; path != "/api/x/desk/board/1" {
		t.Fatalf("launched at %s", path)
	}
	app.WaitFor("text:No row waits or runs. Agents propose rows; pick the ones to run tonight.", wait)
}

func TestNumbersShowsTilesDaysAndRepositories(t *testing.T) {
	app, a := startTeam(t)
	app.Press("id:place-numbers")
	app.Find("id:numbers")
	see(t, app, "2026-10-14 to 2026-11-12", "Completion", "99.1%", "1147 of 1157 closures", "Closed well", "269 a week",
		"Cycle time", "54 min", "PRs merged", "1304", "Model cost", "$412.37", "Tokens", "1.9B", "Time to solve",
		"Closed well, by day", "Threads closed well", "By repository", "frostyard/frostmail", "All owners", "All repositories")
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		return reply(r, `{"threads":[{"id":"T1452","kind":"success","state":"closed","repo":"frostyard/frostnotes"}]}`), nil
	})}
	app.Press("id:tile-Closed well")
	app.WaitFor("id:record-T1452", wait)
	see(t, app, "success · frostyard/frostnotes · closed")
	app.Press("id:record-T1452")
	if a.selected != "x:motion" || a.threadSel != "T1452" || a.desk.records.open {
		t.Fatal("the record did not lead to its thread")
	}
}

func TestNumbersRangeReadsAgain(t *testing.T) {
	app, a := startTeam(t)
	app.Press("id:place-numbers")
	app.Find("id:numbers")
	asked := make(chan string, 4)
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		asked <- r.URL.Query().Get("from")
		return reply(r, `{"asOf":1,"range":{"from":"2026-11-06","to":"2026-11-12"}}`), nil
	})}
	app.Press("role:tab 7 days")
	app.WaitUntil(wait, func() bool { return !a.desk.dashLoading })
	if from := <-asked; from != "2026-11-06" || a.desk.dashDays != 7 {
		t.Fatalf("read from %s for %d days", from, a.desk.dashDays)
	}
	app.WaitFor("text:2026-11-06 to 2026-11-12", wait)
}

// TestMotionFiltersByWordsAndLanes checks the filter: words keep the
// threads whose id, title, repository, agent or PR has them all, a lane's
// chip keeps that lane alone, and a filter that keeps nothing says so and
// clears.
func TestMotionFiltersByWordsAndLanes(t *testing.T) {
	app, a := startTeam(t)
	app.Press("id:place-motion")
	app.Find("id:motion-threads")
	app.Find("id:lane-review")
	app.Press("id:lane-review")
	app.Find("id:thread-T1450")
	if app.Exists("id:thread-T1460") || app.Exists("id:motion-runs") || app.Exists("id:lane-head-closed") {
		t.Fatal("a lane's chip kept other lanes")
	}
	// The chip pressed again keeps every lane.
	app.Press("id:lane-review")
	app.Find("id:thread-T1460")
	app.Type("id:motion-filter >> role:textbox", "triage")
	app.WaitFor("text:1 match for “triage”", wait)
	app.Find("id:thread-T1450")
	if app.Exists("id:thread-T1460") || app.Exists("id:thread-T1455") {
		t.Fatal("the words kept a thread without them")
	}
	inspectorDo(app, a, func() {
		a.clearMotionFilter()
		a.motionFilter = "sheeana dashboard"
		a.motionFilterText.Set(a.motionFilter)
	})
	app.Find("id:thread-T1460")
	if app.Exists("id:thread-T1450") {
		t.Fatal("an agent's name and a word did not both filter")
	}
	inspectorDo(app, a, func() { a.motionFilter = "nothing like this"; a.motionFilterText.Set(a.motionFilter) })
	app.Find("text:No thread matches")
	app.Press("role:button Clear the filter")
	app.Find("id:thread-T1460")
}

// TestMotionKeysChooseAndOpen checks J and K, which step through the
// threads in the list's order, and Return, which opens the one chosen.
func TestMotionKeysChooseAndOpen(t *testing.T) {
	app, a := startTeam(t)
	app.Press("id:place-motion")
	app.Find("id:motion-threads")
	var order []string
	inspectorDo(app, a, func() { order = a.motionOrder() })
	if len(order) < 3 || order[0] != "T1461" || order[1] != "T1439" {
		t.Fatalf("the list's order is %q: what waits on the person first", order)
	}
	app.Key("j")
	app.Key("j")
	app.Key("k")
	app.Key("j")
	if a.threadSel != order[1] {
		t.Fatalf("chosen %q after J J K J, want %q", a.threadSel, order[1])
	}
	inspectorDo(app, a, func() { a.threadSel = "T1460" })
	app.Key("enter")
	if a.current != 3 {
		t.Fatalf("Return opened session %d, want 3", a.current)
	}
}

// TestMotionRowsStayWhileOneThreadMoves opens an agent's card on one row
// of In motion, then a step of another thread's session arrives: that
// row says the step, and the card on the first row stays open, as the
// list keeps its rows when only what they say changes.
func TestMotionRowsStayWhileOneThreadMoves(t *testing.T) {
	app, a, do := derivedStart(t, teamFixture)
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		return withStatus(r, http.StatusServiceUnavailable, `{"error":"offline"}`), nil
	})}
	app.Press("id:place-motion")
	app.Find("id:thread-T1460")
	app.Hover("id:thread-T1455 >> id:avatar-duncan")
	app.Advance(2 * time.Second)
	app.Find(`text:"frostyard/nsl"`)
	do(func() {
		a.handle(pocket.Event{Name: "peek", Data: []byte(`{"conversationId":3,"lines":[{"kind":"text","text":"go vet ./desk/..."}]}`)})
		a.changed() // as a.post does after each event of the stream
	})
	app.Find("id:thread-T1460 >> text:go vet ./desk/...")
	if !app.Exists(`text:"frostyard/nsl"`) {
		t.Fatal("the agent's card closed when another thread moved")
	}
}
