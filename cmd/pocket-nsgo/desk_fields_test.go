package main

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/frostyard/pocket/internal/pocket"
)

// The fields pi-pocket-team sends that the first port left out: a plan's
// changes since its approval, verification, revision and attempts; a
// thread's queued wake-ups, issues and GitHub read; the issue queue's
// ignored signals; a board row's hold and attempts; the dashboard's
// coverage; the supervisor's archived session; a shift's goal; and the
// resolve of threads known only by address.

// deskFieldsPlanJSON is a plan approved once, under revision, with a
// verification round, changes since the approval, an ask answered twice
// before, task attempts and consults.
const deskFieldsPlanJSON = `{"id":"T8","title":"Tidy the release flow","state":"building","rev":"abc1234def","lead":"duncan",
"approval":{"rev":"abc1234def","graph":2,"by":"brian","at":1762950000000},
"revising":{"at":1762951000000,"by":"brian","why":"The scope grew","tasks":["t2"]},
"budget":{"failed":1,"max":3},
"verification":{"threads":["T30"],"rounds":[{"at":1762952000000,"by":"odrade","reviewer":"irulan","pass":false,"key":"r1",
  "tasks":[{"task":"t1","pass":true,"evidence":"The tests pass"},{"task":"t2","pass":false,"evidence":"The docs are missing"}]}]},
"changes":[{"id":"s1","heading":"Approach","how":"changed","lines":[{"op":" ","text":"Keep the client."},{"op":"-","text":"Rewrite the flow."},{"op":"+","text":"Tidy the flow."}],"cut":true}],
"progress":{"steps":[{"id":"draft","label":"Draft","state":"done","at":1762940000000},{"id":"build","label":"Build","state":"current","detail":"1 of 2 tasks"}]},
"sections":[{"id":"s1","heading":"Approach","text":"Tidy the flow.","asks":[{"id":"T8a","text":"Which file?","gen":2,"open":false,
  "answer":{"words":"One file","by":"Brian","at":1762950000000},
  "history":[{"answer":{"at":1762940000000,"by":"Brian","words":"TPM"},"reopened":{"at":1762941000000,"by":"Brian","key":"k1"}},
             {"answer":{"at":1762942000000,"by":"Brian","words":"A file"},"reopened":{"at":1762943000000,"by":"Brian","key":"k2"}}]}]}],
"graph":{"version":2,"state":"approved","rev":"abc1234def","tasks":[
  {"id":"t1","title":"Build it","agent":"duncan","repo":"frostyard/x","state":"done","after":"closeout","acceptance":["The tests pass"],"deps":[],
   "attempts":[{"thread":"T20","at":1762945000000,"prs":[{"ref":"frostyard/x#5","head":"0123456789abcdef"}],"end":{"at":1762946000000,"how":"merged"}},
               {"thread":"T21","at":1762947000000,"prs":[],"end":{"at":1762948000000,"how":"no-change","noChange":{"reason":"already fixed","evidence":"The fix landed in frostyard/x#4."}}}]},
  {"id":"t2","title":"Write the docs","agent":"irulan","repo":"frostyard/x","state":"stopped","deps":["t1"]}]},
"consults":[{"id":"C1","agent":"duncan","state":"done","ask":"T8a","question":"Is one file enough?","age":300000,"finding":"F1","canStop":false},
            {"id":"C2","agent":"irulan","state":"ended","question":"Who owns the docs?","age":3660000,"end":{"at":1762949000000,"why":"timeout"},"canStop":false}],
"findings":[{"id":"F1","kind":"consult","agent":"duncan","stance":"supports","summary":"Smaller is safer"}]}`

// deskFieldsRoutes answers a test's requests; a read it does not care
// about is a 404.
type deskFieldsRoutes func(*http.Request) (*http.Response, error)

func (f deskFieldsRoutes) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// deskFieldsMissing answers a read the test does not care about.
func deskFieldsMissing(r *http.Request) *http.Response {
	resp := reply(r, `{"error":"not found"}`)
	resp.StatusCode = http.StatusNotFound
	return resp
}

// deskFieldsHas fails the test for each text the window does not show.
func deskFieldsHas(t *testing.T, app *nsgotest.App, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if !app.Exists("text:" + text) {
			t.Errorf("missing %q", text)
		}
	}
}

// deskFieldsPlan starts the made-up team's window and opens plan T8.
func deskFieldsPlan(t *testing.T) (*nsgotest.App, *App) {
	t.Helper()
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: deskFieldsRoutes(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/api/x/desk/plans/T8" {
				return reply(r, deskFieldsPlanJSON), nil
			}
			return deskFieldsMissing(r), nil
		})}
	})
	act(app, a, func() { a.openPlan("T8") })
	app.WaitUntil(wait, func() bool { return a.plan != nil && !a.plan.loading && a.plan.view != nil })
	app.Find("id:plan-page")
	return app, a
}

func TestDeskFieldsPlanShowsApprovalRevisionHistoryAttemptsAndConsults(t *testing.T) {
	app, a := deskFieldsPlan(t)
	deskFieldsHas(t, app, "Approved revision abc1234 (graph v2) by Brian", "Under revision (Brian): The scope grew · stopped: t2",
		"Earlier: TPM (Brian) · A file (Brian)", "Duncan · frostyard/x · no dependencies · closeout after the merge",
		"T20 · merged · frostyard/x#5 at 0123456", "T21 · no-change · no change: already fixed", "The fix landed in frostyard/x#4.",
		"C1 Duncan · done · on T8a · 5 min · finding F1", "supports: Smaller is safer",
		"C2 Irulan · ended · 61 min · no finding after 60 min")
	if app.Exists("text:Under revision (Brian): The scope grew · stopped: none") {
		t.Fatal("the stopped tasks are left out")
	}
	// An attempt's line leads to its thread.
	app.Press("role:button Open thread T20")
	app.WaitUntil(wait, func() bool { return a.threadSel == "T20" })
}

func TestDeskFieldsPlanFoldsChangesAndVerification(t *testing.T) {
	app, _ := deskFieldsPlan(t)
	deskFieldsHas(t, app, "Changes since the last approval", "Whole-plan check (1 of 3 failed rounds)")
	if app.Exists("text:+ Tidy the flow.") {
		t.Fatal("the changes show before their fold opens")
	}
	app.Press("role:button Changes since the last approval")
	deskFieldsHas(t, app, "Approach · changed", "  Keep the client.", "- Rewrite the flow.", "+ Tidy the flow.", "The diff is cut at 200 lines.")
	app.Press("role:button Whole-plan check (1 of 3 failed rounds)")
	deskFieldsHas(t, app, "failed · Irulan · failed: t2", "t1 passed: The tests pass", "t2 failed: The docs are missing")
}

// deskFieldsThread is a thread with queued wake-ups, issues, an issue
// still open after its merge, and a PR GitHub lacks.
func deskFieldsThread() pocket.DeskThread {
	return pocket.DeskThread{ID: "T40", Title: "Queue the wake-ups", State: "open", Next: "brian", Asks: []pocket.DeskAsk{{ID: "T40a", Text: "Merge it?"}},
		PRs:        []pocket.DeskPR{{Ref: "frostyard/x#9", State: "OPEN"}, {Ref: "frostyard/x#10", State: "MISSING"}},
		Queued:     []string{"wake duncan: frostyard/x#9 merged"},
		Issues:     []string{"frostyard/x#3", "frostyard/x#4"},
		IssuesOpen: []string{"frostyard/x#4: only part of it is done"}}
}

func TestDeskFieldsThreadShowsQueuedIssuesAndGitHub(t *testing.T) {
	app, _ := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.setSessions(nil)
		a.lessons = lessons{}
		a.desk = desk{on: true, view: &pocket.DeskView{Threads: []pocket.DeskThread{deskFieldsThread()}}}
		a.desk.details = newThreadDetails()
		a.desk.details.m["T40"] = &pocket.DeskThreadDetail{GitHub: &pocket.GitHubView{At: pocket.Millis(fixtureNow.UnixMilli()), OK: false, Error: "rate limited",
			Missing: []string{"frostyard/x#10", "frostyard/other#1"}, Incomplete: []string{"frostyard/x: open PRs"},
			Unread: []pocket.UnreadLink{{Thread: "T40", Ref: "frostyard/x#9", Age: int64(6 * time.Hour / time.Millisecond)}, {Thread: "T41", Ref: "frostyard/y#1", Age: 1}}}}
	})
	inspectorHas(t, app, "id:thread-context", "Queued wake-ups (not sent yet)", "wake duncan: frostyard/x#9 merged",
		"Issues", "frostyard/x#3, frostyard/x#4", "Still open after the merge: frostyard/x#4: only part of it is done",
		"GitHub", "The last read failed: rate limited", "The last read is incomplete: frostyard/x: open PRs",
		"GitHub lacks frostyard/x#10", "Unread for 6 h: frostyard/x#9")
	for _, other := range []string{"frostyard/other#1", "frostyard/y#1"} {
		if app.Exists("id:thread-context >> text:" + other) {
			t.Errorf("another thread's %s shows", other)
		}
	}
}

func TestDeskFieldsMotionWarnsOfAnIncompleteGitHubRead(t *testing.T) {
	app, _ := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		var unread []pocket.UnreadLink
		for i := range 12 {
			unread = append(unread, pocket.UnreadLink{Thread: "T" + string(rune('A'+i)), Ref: "frostyard/x#1", Age: int64(45 * time.Minute / time.Millisecond)})
		}
		a.desk.view.GitHub = &pocket.GitHubView{OK: false, Error: "bad credentials", Incomplete: []string{"frostyard/x: checks"}, Unread: unread}
		a.selected = "x:motion"
	})
	app.Find("id:motion-threads")
	deskFieldsHas(t, app, "GitHub: read failed: bad credentials", "GitHub read incomplete: frostyard/x: checks",
		"Unread: TA (frostyard/x#1, 45 min), TB (frostyard/x#1, 45 min)", ", and 2 more")
	if app.Exists("text:TK (frostyard/x#1") {
		t.Fatal("more than 10 unread links show")
	}
}

func TestDeskFieldsIssueQueueShowsIgnoredIncompleteAndParts(t *testing.T) {
	app, _ := startMotionPart(t, func(a *App) {
		a.desk.view = &pocket.DeskView{Issues: &pocket.DeskIssues{OK: true, Incomplete: []string{"frostyard/x: labels"},
			Items: []pocket.QueuedIssue{{Ref: "frostyard/x#3", Title: "Add a search field", Agent: "duncan", Owners: []string{"duncan", "irulan"},
				Signal: "assigned", By: "brian", At: pocket.Millis(fixtureNow.Add(-3 * time.Hour).UnixMilli()), Parts: 2, Unverified: true}},
			Ignored: []pocket.IgnoredIssue{{Ref: "frostyard/x#7", Signal: "label", Actor: "someone", At: pocket.Millis(fixtureNow.UnixMilli())}}}}
		a.tr.open = map[string]bool{"queued-issues": true}
	}, func(cx *core.Scope, a *App) core.Node { return a.deskExtras(cx, a.desk.view) })
	deskFieldsHas(t, app, "queue read incomplete: frostyard/x: labels", "frostyard/x#3 · Add a search field",
		"Duncan (owned by 2 agents) · not started · assigned · brian, 3h ago", "2 parts merged", "unverified",
		"Not counted", "frostyard/x#7 · label by someone")
}

func TestDeskFieldsBoardShowsHoldAttemptsAndTimes(t *testing.T) {
	app, _ := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		minutes := 42
		a.desk.board.Rows = append(a.desk.board.Rows, pocket.BoardRow{ID: 146, Rev: 3, State: "waiting", Agent: "duncan", Title: "nsl: tidy the matrix", Kind: "hygiene",
			Max: 4, Until: "06:30", StartAt: pocket.Millis(fixtureNow.Add(time.Hour).UnixMilli()), UntilAt: pocket.Millis(fixtureNow.Add(8 * time.Hour).UnixMilli()),
			Held: &pocket.BoardHeld{Reason: "the weekly window is 92% used", At: pocket.Millis(fixtureNow.UnixMilli())},
			Attempts: []pocket.BoardAttempt{{N: 1, At: pocket.Millis(fixtureNow.UnixMilli()), Outcome: "cap", Error: "the Desk is full", Minutes: &minutes},
				{N: 2, At: pocket.Millis(fixtureNow.UnixMilli())}}})
		a.selected = "x:board"
	})
	app.Find("id:board")
	deskFieldsHas(t, app, "held: the weekly window is 92% used · since")
	app.Press("id:board-details-146")
	deskFieldsHas(t, app, "Times", "starts ", " · ends ", "Start attempts", " · cap · 42 min left · error: the Desk is full", "Attempt 2 · ", " · in flight")
	// A row the meter does not hold says nothing of it.
	if app.Exists("id:board-row-144 >> text:held:") {
		t.Fatal("a picked row says it is held")
	}
}

func TestDeskFieldsNumbersShowCoverageAndDefinitions(t *testing.T) {
	app, _ := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		c := &a.desk.dash.Coverage
		at := pocket.Millis(time.Date(2026, 11, 12, 15, 0, 0, 0, time.UTC).UnixMilli())
		pending, done, unreadable := 4, false, 1
		c.Status, c.BoundaryDay = "recovering", "2026-10-01"
		c.Sources.Threads = pocket.SourceView{Status: "ok", LastGoodAt: &at, CheckedAt: &at}
		c.Sources.GitHub.SourceView = pocket.SourceView{Status: "failed", Error: "rate limited", LastGoodAt: &at}
		c.Sources.Usage = pocket.SourceView{Status: "stale", LastGoodAt: &at}
		c.Progress.GitHub.Pending, c.Progress.GitHub.Complete, c.Progress.GitHub.Overdue = &pending, &done, 3
		c.Progress.Usage.LedgerUnavailable = &unreadable
		c.Population = pocket.Population{Delivery: 40, Coordinators: 2, Gone: 1}
		c.Population.Excluded.AskOnly, c.Population.Excluded.NoWork = 5, 6
		m := &a.desk.dash.Totals
		m.TimeToSolve.NowUnresolved = 7
		m.TimeToSolve.Undated = map[string]int{"no-resolving-pr": 2, "ambiguous": 1}
		m.Usage.SessionStates.Complete, m.Usage.SessionStates.Partial = 30, 2
		m.Usage.Skipped.Malformed, m.Usage.Residuals.Mismatch = 3, 1
		m.Usage.Excluded.Shared, m.Usage.Unattributed.Conflict = 4, 2
		a.selected = "x:numbers"
	})
	app.Find("id:numbers")
	deskFieldsHas(t, app, "GitHub: the last read failed: rate limited. Last good: 2026-11-12 15:00 UTC.",
		"Usage is stale: the last good read was 2026-11-12 15:00 UTC.", "Partial: GitHub: 4 ref reads pending")
	app.Press("role:button Coverage and definitions")
	app.Find("id:number-coverage")
	deskFieldsHas(t, app, "recovering", "2026-10-01", "4 (not complete)", "Desk threads",
		"ok · last good 2026-11-12 15:00 UTC · checked 2026-11-12 15:00 UTC · error: none",
		"failed · last good 2026-11-12 15:00 UTC · checked — · error: rate limited",
		"40 delivery threads · 2 plan coordinators (not counted) · 5 ask-only and 6 with no work (not counted) · 1 gone from the desk (kept)",
		"Unresolved now", "Excluded, undated: ambiguous", "Excluded, undated: no-resolving-pr",
		"30 complete · 2 partial · 0 unknown", "4 shared · 0 unlinked", "2 conflict · 0 no repository · 0 unassigned",
		"0 inherited · 0 imported · 3 malformed", "0 settled · 0 pending · 1 mismatch")
}

func TestDeskFieldsArchivedSupervisorWarnsBeforeItOpens(t *testing.T) {
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.team.supervisor = &pocket.Supervisor{Found: true, ConversationID: 1, Name: "Odrade", Title: "Odrade's desk", Archived: true}
		a.selected = "x:team"
	})
	const warning = `Odrade's session "Odrade's desk" is archived.`
	app.Find("id:supervisor-archived")
	deskFieldsHas(t, app, warning)
	app.Press("id:supervisor-open")
	app.Find("text:The supervisor's session is archived")
	if a.current != 0 {
		t.Fatalf("the archived session opened before the warning: %d", a.current)
	}
	app.Press("role:button Open archived session")
	app.WaitUntil(wait, func() bool { return a.current == 1 })
	// In motion and the supervisor's page warn too.
	act(app, a, func() { a.goPlace("x:motion") })
	app.Find("id:supervisor-archived")
	act(app, a, func() { a.openAgent("odrade") })
	app.Find("id:agent-page >> id:supervisor-archived")
	act(app, a, func() { a.openAgent("duncan") })
	if app.Exists("id:agent-page >> id:supervisor-open") {
		t.Fatal("another agent's page offers the supervisor's session")
	}
}

func TestDeskFieldsLiveSupervisorOpensAtOnce(t *testing.T) {
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.team.supervisor = &pocket.Supervisor{Found: true, ConversationID: 1, Name: "Odrade", Title: "Odrade's desk"}
		a.selected = "x:motion"
	})
	app.Find("id:motion-threads")
	if app.Exists("id:supervisor-open") {
		t.Fatal("In motion offers a live supervisor's session")
	}
	act(app, a, func() { a.goPlace("x:team") })
	app.Press("id:supervisor-open")
	app.WaitUntil(wait, func() bool { return a.current == 1 })
}

func TestDeskFieldsShiftGoalShowsStandingTimesAndCard(t *testing.T) {
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: deskFieldsRoutes(func(r *http.Request) (*http.Response, error) {
			if strings.Contains(r.URL.Path, "/night-shift/") {
				return reply(r, `{"goal":{"status":"stopped","round":3,"maxRounds":8,"objective":"Finish the build","stop":"All checks pass",
"reason":"deadline","reasonWord":"out of time","standing":"Stopped at the deadline after 3 rounds","card":"Shift: out of time\nRounds 3/8",
"start":1762984800000,"deadline":1763013600000,"startWhy":"deepseek-peak","waiting":true}}`), nil
			}
			return deskFieldsMissing(r), nil
		})}
	})
	inspectorDo(app, a, func() { a.open(2) })
	inspectorWait(t, app, func() bool { return a.details != nil && a.details.goal != nil })
	app.Settle()
	inspectorHas(t, app, "id:inspector", "Stopped at the deadline after 3 rounds", "out of time (deadline)", "for DeepSeek's off-peak hours", "Status card")
	if app.Exists("id:inspector >> text:Rounds 3/8") {
		t.Fatal("the status card shows before it opens")
	}
	app.Press("id:inspector >> role:button Status card")
	inspectorHas(t, app, "id:inspector", "Rounds 3/8")
	// With no label, the exact times say when.
	if got := shiftTime("", a.details.goal.Start); got == "" {
		t.Fatal("a start with no label says nothing")
	}
}

// deskFieldsResolveView is a Desk whose seeded thread T50 has an address
// and no session yet, with an open and a closed thread of another
// supervisor.
func deskFieldsResolveView(resolved bool) string {
	if resolved {
		return `{"threads":[{"id":"T50","title":"Seeded","state":"open","next":"agent","supervisor":1,"hasAddress":true,"hasSession":true,"session":9}]}`
	}
	return `{"threads":[{"id":"T50","title":"Seeded","state":"open","next":"agent","supervisor":1,"hasAddress":true,"hasSession":false},
{"id":"T51","title":"Found","state":"open","next":"agent","supervisor":2,"hasAddress":true},
{"id":"T52","title":"Closed","state":"closed","next":"none","supervisor":3,"hasAddress":true}]}`
}

func TestDeskFieldsResolveRunsOnceAndReadsTheDeskAgain(t *testing.T) {
	var mu sync.Mutex
	resolves := map[string]int{}
	reads := 0
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.desk = desk{}
		a.link.client.HTTP = &http.Client{Transport: deskFieldsRoutes(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			defer mu.Unlock()
			switch {
			case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/x/desk/resolve/"):
				resolves[r.URL.Path]++
				if r.URL.Path == "/api/x/desk/resolve/1" {
					return reply(r, `{"resolved":1}`), nil
				}
				return reply(r, `{"resolved":0}`), nil
			case r.URL.Path == "/api/x/desk/threads":
				reads++
				return reply(r, deskFieldsResolveView(resolves["/api/x/desk/resolve/1"] > 0)), nil
			}
			return deskFieldsMissing(r), nil
		})}
	})
	act(app, a, a.loadDesk)
	// Supervisor 1 resolved T50: the Desk is read again and shows its session.
	app.WaitUntil(wait, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return reads >= 2 && !a.desk.loading && a.desk.view != nil && len(a.desk.view.Threads) == 1
	})
	// More reads ask nothing again: neither the resolved supervisor nor the
	// one that resolved none.
	act(app, a, a.loadDesk)
	app.WaitUntil(wait, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return reads >= 3 && !a.desk.loading
	})
	app.Settle()
	mu.Lock()
	defer mu.Unlock()
	if resolves["/api/x/desk/resolve/1"] != 1 || resolves["/api/x/desk/resolve/2"] != 1 {
		t.Fatalf("resolves %v, want 1 for each open supervisor", resolves)
	}
	if resolves["/api/x/desk/resolve/3"] != 0 {
		t.Fatal("a closed thread's supervisor was asked")
	}
	if reads != 3 {
		t.Fatalf("the Desk was read %d times, want 3: the first read, after the resolve, and the test's", reads)
	}
}

func TestDeskFieldsResolveThatResolvesNoneDoesNotLoop(t *testing.T) {
	var mu sync.Mutex
	resolves, reads := 0, 0
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.desk = desk{}
		a.link.client.HTTP = &http.Client{Transport: deskFieldsRoutes(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			defer mu.Unlock()
			switch {
			case strings.HasPrefix(r.URL.Path, "/api/x/desk/resolve/"):
				resolves++
				resp := reply(r, `{"error":"no such session"}`)
				resp.StatusCode = http.StatusConflict
				return resp, nil
			case r.URL.Path == "/api/x/desk/threads":
				reads++
				return reply(r, `{"threads":[{"id":"T50","title":"Seeded","state":"open","next":"agent","supervisor":1,"hasAddress":true}]}`), nil
			}
			return deskFieldsMissing(r), nil
		})}
	})
	for range 3 {
		act(app, a, a.loadDesk)
		app.WaitUntil(wait, func() bool { return !a.desk.loading && a.desk.view != nil })
	}
	app.Settle()
	mu.Lock()
	defer mu.Unlock()
	if resolves != 1 || reads != 3 {
		t.Fatalf("resolves %d and reads %d, want 1 and 3", resolves, reads)
	}
}

// TestPicturesDeskFields names pictures of the plan's new parts, a
// thread's queued wake-ups and GitHub read, the board's held row and the
// numbers' coverage, when the suite keeps pictures.
func TestPicturesDeskFields(t *testing.T) {
	if snapshotDir() == "" {
		t.Skip("POCKET_SNAPSHOT_DIR names no folder for pictures")
	}
	app, a := deskFieldsPlan(t)
	app.Press("role:button Changes since the last approval")
	app.Press("role:button Whole-plan check (1 of 3 failed rounds)")
	app.Screenshot("desk-fields-plan")
	act(app, a, func() {
		th := deskFieldsThread()
		a.desk.view.Threads = append(a.desk.view.Threads, th)
		a.desk.view.GitHub = &pocket.GitHubView{OK: false, Error: "rate limited", Incomplete: []string{"frostyard/x: open PRs"},
			Unread: []pocket.UnreadLink{{Thread: "T40", Ref: "frostyard/x#9", Age: int64(6 * time.Hour / time.Millisecond)}}}
		a.desk.details = newThreadDetails()
		a.desk.details.m["T40"] = &pocket.DeskThreadDetail{GitHub: a.desk.view.GitHub}
		a.goPlace("x:motion")
		a.threadSel = "T40"
	})
	app.Find("id:thread-context")
	app.Screenshot("desk-fields-thread")
	act(app, a, func() {
		a.desk.board.Rows = append(a.desk.board.Rows, pocket.BoardRow{ID: 146, Rev: 3, State: "waiting", Agent: "duncan", Title: "nsl: tidy the matrix", Kind: "hygiene",
			Max: 4, Until: "06:30", Held: &pocket.BoardHeld{Reason: "the weekly window is 92% used", At: pocket.Millis(fixtureNow.UnixMilli())},
			Attempts: []pocket.BoardAttempt{{N: 1, At: pocket.Millis(fixtureNow.UnixMilli()), Outcome: "cap", Error: "the Desk is full"}}})
		a.desk.boardOpen = map[int]bool{146: true}
		a.goPlace("x:board")
	})
	app.Find("id:board")
	app.Screenshot("desk-fields-board")
	act(app, a, func() {
		at := pocket.Millis(fixtureNow.UnixMilli())
		a.desk.dash.Coverage.Status = "recovering"
		a.desk.dash.Coverage.Sources.GitHub.SourceView = pocket.SourceView{Status: "failed", Error: "rate limited", LastGoodAt: &at}
		a.tr.open = map[string]bool{"number-coverage": true}
		a.goPlace("x:numbers")
	})
	app.Find("id:number-coverage")
	app.Screenshot("desk-fields-numbers")
}
