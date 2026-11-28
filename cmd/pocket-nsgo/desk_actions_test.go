package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/frostyard/pocket/internal/pocket"
)

func TestThreadActionConflictRefreshesAndKeepsReason(t *testing.T) {
	app, a := startTeam(t)
	var writes, reads atomic.Int32
	release := make(chan struct{})
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			writes.Add(1)
			if r.URL.Path != "/api/x/desk/threads/T1/drop" {
				t.Errorf("path %s", r.URL.Path)
			}
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["reason"] != "Replaced by another thread" {
				t.Errorf("body %v, %v", body, err)
			}
			<-release
			response := reply(r, `{"error":"An ask is still open"}`)
			response.StatusCode = 409
			return response, nil
		}
		reads.Add(1)
		return reply(r, `{"threads":[{"id":"T1","title":"Current thread","state":"open","asks":[{"id":"T1a","text":"Choose"}]}]}`), nil
	})}
	a.desk.editors = map[string]*threadEditor{"T1": {action: "drop", text: "Replaced by another thread"}}
	th := &pocket.DeskThread{ID: "T1", State: "open"}
	a.threadAct(th, "drop", map[string]any{"reason": "Replaced by another thread"})
	a.threadAct(th, "drop", map[string]any{"reason": "duplicate"})
	close(release)
	app.WaitUntil(wait, func() bool {
		return a.desk.thread("T1") != nil && len(a.desk.thread("T1").Asks) == 1 && !a.desk.loading
	})
	if writes.Load() != 1 || reads.Load() != 1 || a.desk.busy["act:T1"] {
		t.Fatalf("writes=%d reads=%d busy=%v", writes.Load(), reads.Load(), a.desk.busy)
	}
	if a.desk.editors["T1"].text != "Replaced by another thread" {
		t.Fatal("lost reason after conflict")
	}
}

// startActions draws thread th's actions alone.
func startActions(t *testing.T, th *pocket.DeskThread, setup func(a *App)) (*nsgotest.App, *App) {
	t.Helper()
	return startMotionPart(t, setup, func(cx *core.Scope, a *App) core.Node { return a.threadActions(cx, th) })
}

func TestDueWatchIsAnInboxDecisionAndActions(t *testing.T) {
	th := pocket.DeskThread{ID: "T1", Title: "Check the build after deployment", Origin: "delegate", State: "open", Watch: &pocket.DeskWatch{CheckOn: "2026-11-12", Check: "Check that all builds are green", Due: true}}
	app, a := startMotionPart(t, func(a *App) {
		a.setSessions(nil)
		a.lessons = lessons{}
		a.desk = desk{view: &pocket.DeskView{Threads: []pocket.DeskThread{th}}}
	}, func(cx *core.Scope, a *App) core.Node {
		items := a.inboxItems()
		if len(items) != 1 {
			return nil
		}
		return a.watchItem(cx, &items[0])
	})
	if a.inboxCount() != 1 || len(a.inboxItems()) != 1 || a.inboxItems()[0].kind != inboxWatch || motionGroup(&th) != "need" {
		t.Fatal("due check is not waiting on the owner")
	}
	app.Find("id:watch-T1")
	see(t, app, "Check the build after deployment", "Check that all builds are green", "Due 2026-11-12", "Pass", "Fail…", "Watch…", "Clear watch")
	app.Press("id:watch-T1")
	if a.inboxSel != a.inboxItems()[0].key {
		t.Fatal("pressing the card did not choose it")
	}
	app.Press("id:actions-T1 >> role:button Fail…")
	if a.desk.editors["T1"].action != "fail" {
		t.Fatal("failure editor did not open")
	}
	app.Find("label:What failed")
	th.State = "closed"
	if dueWatch(&th) {
		t.Fatal("closed watch stays due")
	}
	th.State = "parked"
	if dueWatch(&th) {
		t.Fatal("parked watch stays due")
	}
}

func TestThreadActionsRespectStateAndRequireDropReason(t *testing.T) {
	th := &pocket.DeskThread{ID: "T2", State: "parked"}
	app, a := startActions(t, th, nil)
	app.Find("id:actions-T2")
	if !app.Exists("role:button Wake") || app.Exists("role:button Park") || app.Exists("role:button Watch…") {
		t.Fatal("wrong parked actions")
	}
	app.Press("role:button Drop…")
	if app.Enabled("id:action-confirm-T2") {
		t.Fatal("Confirm drop is on without a reason")
	}
	app.Type("id:action-text-T2", strings.Repeat("x", 201))
	if app.Enabled("id:action-confirm-T2") {
		t.Fatal("Confirm drop is on with a reason over 200 characters")
	}
	app.Clear("id:action-text-T2")
	app.Type("id:action-text-T2", "Replaced by T3")
	if !app.Enabled("id:action-confirm-T2") || a.desk.editors["T2"].text != "Replaced by T3" {
		t.Fatal("Confirm drop is off with a reason")
	}
	// Cancel folds the form; opening it again starts empty.
	app.Press("role:button Cancel")
	app.WaitForGone("id:action-text-T2", wait)
	app.Press("role:button Drop…")
	if got := app.Find("id:action-text-T2").Text; got != "" {
		t.Fatalf("a form opened again keeps %q", got)
	}
	for _, value := range []string{"", strings.Repeat("x", 201), strings.Repeat("😀", 101), "two\nlines"} {
		if shortDeskLine(value) {
			t.Errorf("accepted invalid line %q", value)
		}
	}
	if !shortDeskLine(strings.Repeat("😀", 100)) {
		t.Fatal("valid 200-unit line refused")
	}
	th.State = "open"
	th.Origin = "plan"
	if canWatch(th, a.opts.Now()) {
		t.Fatal("plan can be watched")
	}
	th.Origin = "delegate"
	th.State = "closed"
	th.Closed = &struct {
		At      pocket.Millis `json:"at"`
		Why     string        `json:"why"`
		By      string        `json:"by"`
		Outcome string        `json:"outcome,omitempty"`
	}{At: pocket.Millis(a.opts.Now().Add(-8 * 24 * time.Hour).UnixMilli()), Why: "done"}
	if canWatch(th, a.opts.Now()) {
		t.Fatal("old closed thread can be watched")
	}
	th.Closed.At = pocket.Millis(a.opts.Now().Add(-time.Hour).UnixMilli())
	if !canWatch(th, a.opts.Now()) {
		t.Fatal("recent completion cannot be watched")
	}
	th.Closed.Why = "dropped"
	if canWatch(th, a.opts.Now()) {
		t.Fatal("dropped thread can be watched")
	}
}

func TestThreadWatchFormPostsAndKeepsTextOnFailure(t *testing.T) {
	th := &pocket.DeskThread{ID: "T3", State: "open", Origin: "delegate"}
	app, a := startActions(t, th, nil)
	posts := make(chan map[string]any, 2)
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			posts <- body
			resp := reply(r, `{"error":"The thread changed"}`)
			resp.StatusCode = 409
			return resp, nil
		}
		return reply(r, `{"threads":[]}`), nil
	})}
	app.Press("role:button Watch…")
	see(t, app, "Date and time use the server's timezone.")
	app.Type("id:action-text-T3", "Builds pass")
	if app.Enabled("id:action-confirm-T3") {
		t.Fatal("Set watch is on without a date")
	}
	app.Type("id:watch-when-T3", "2026-11-20 09:00")
	app.Press("id:action-confirm-T3")
	app.WaitUntil(wait, func() bool { return !a.desk.busy["act:T3"] && !a.desk.loading })
	body := <-posts
	if body["checkOn"] != "2026-11-20 09:00" || body["check"] != "Builds pass" {
		t.Fatalf("watch = %v", body)
	}
	if app.Find("id:action-text-T3").Text != "Builds pass" || app.Find("id:watch-when-T3").Text != "2026-11-20 09:00" {
		t.Fatal("a refused watch lost what was typed")
	}
}

func TestFoundWorkAttachesToAnOpenThread(t *testing.T) {
	th := &pocket.DeskThread{ID: "T9", State: "open", Origin: "found", Title: "Found: a flaky test"}
	app, a := startActions(t, th, func(a *App) {
		a.desk.view.Threads = append(a.desk.view.Threads, *th)
	})
	app.Press("role:button Attach…")
	if app.Enabled("id:attach-confirm-T9") {
		t.Fatal("Attach is on without a thread")
	}
	posts := make(chan map[string]any, 1)
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			if r.URL.Path != "/api/x/desk/threads/T9/attach" {
				t.Errorf("path %s", r.URL.Path)
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			posts <- body
			return reply(r, `{}`), nil
		}
		return reply(r, `{"threads":[]}`), nil
	})}
	app.Press("id:attach-T9")
	app.Press("text:T1455 · frostui: correctness for the apps")
	if a.desk.editors["T9"].into != "T1455" {
		t.Fatalf("attach target = %q", a.desk.editors["T9"].into)
	}
	app.Press("id:attach-confirm-T9")
	app.WaitUntil(wait, func() bool { return !a.desk.busy["act:T9"] && !a.desk.loading })
	if body := <-posts; body["into"] != "T1455" {
		t.Fatalf("attach = %v", body)
	}
}

func TestDeskSeenKeepsPreviousLookAndReadyLevelOrder(t *testing.T) {
	app, a := startTeam(t)
	a.setSessions(nil)
	a.lessons = lessons{}
	var seen atomic.Int32
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" && r.URL.Path == "/api/x/desk/seen" {
			seen.Add(1)
			return reply(r, `{}`), nil
		}
		if seen.Load() > 0 {
			return reply(r, `{"seen":100,"threads":[{"id":"T1","title":"New activity","state":"open","lastEventAt":20}]}`), nil
		}
		return reply(r, `{"seen":10,"threads":[{"id":"T1","title":"New activity","state":"open","lastEventAt":20}]}`), nil
	})}
	a.goPlace("x:motion")
	app.WaitUntil(wait, func() bool { return a.desk.seenReady && seen.Load() == 1 && !a.desk.loading })
	if a.desk.seenBefore != 10 {
		t.Fatalf("previous look=%d", a.desk.seenBefore)
	}
	// The thread that moved since the last look is marked new.
	app.WaitFor("id:thread-T1 >> text:new", wait)
	a.loadDesk()
	app.WaitUntil(wait, func() bool { return !a.desk.loading })
	if seen.Load() != 1 {
		t.Fatal("ordinary refresh stamped another visit")
	}
	if a.desk.seenBefore != 10 {
		t.Fatal("fresh marks lost after stamp")
	}
	a.desk.view = &pocket.DeskView{Ready: []pocket.ReadyPR{{Ref: "none", At: 1}, {Ref: "strict", Level: "L1", At: 1}, {Ref: "easy-new", Level: "L4", At: 3}, {Ref: "easy-old", Level: "L4", At: 2}, {Ref: "medium", Level: "L2", At: 1}, {Ref: "risk", Level: "L1/L2", At: 1}, {Ref: "skim", Level: "L3", At: 1}}}
	a.invalidateDerived()
	var refs []string
	for _, it := range a.inboxItems() {
		refs = append(refs, it.pr.Ref)
	}
	if strings.Join(refs, ",") != "easy-old,easy-new,skim,medium,risk,strict,none" {
		t.Fatalf("order %v", refs)
	}
}

func TestDeskSupplementaryLists(t *testing.T) {
	app, a := startMotionPart(t, func(a *App) {
		a.desk.view = &pocket.DeskView{PlansDone: 1, Others: map[string]int{"example/tools": 2}, OtherPRs: map[string][]pocket.OtherPR{"example/tools": {{Ref: "example/tools#4", Title: "Update dependencies", Author: "dependabot", URL: "https://example.org/pr/4"}}}, Issues: &pocket.DeskIssues{OK: true, Items: []pocket.QueuedIssue{{Ref: "example/tools#8", Title: "Add a search field", Names: []string{"needs-plan"}, By: "owner", Urgent: true, URL: "https://example.org/issues/8"}}}}
		a.desk.completedLoaded = true
		a.desk.completed = []pocket.CompletedPlan{{ID: "T1", Title: "Improve the build", Lead: "duncan", Outcome: "verified", Rounds: 1, Session: 8}}
		a.tr.open = nil
	}, func(cx *core.Scope, a *App) core.Node { return a.deskExtras(cx, a.desk.view) })
	for _, label := range []string{"Completed plans", "Other PRs", "Queued issues"} {
		app.Press("role:button " + label)
	}
	see(t, app, "T1 · Improve the build", "verified · Duncan · 1 rounds, 0 failed", "example/tools (2)", "by dependabot",
		"1 more; the full list comes with the next Desk sweep.", "example/tools#8 · Add a search field", "urgent", "owner")
	app.Find("role:button Read completed plan")
	app.Find("role:button Open planning session")
	if !a.tr.open["completed-plans"] || !a.tr.open["other-prs"] || !a.tr.open["queued-issues"] {
		t.Fatal("the lists' folds are not kept")
	}
}

func TestCompletedPlansReadWhenTheListOpens(t *testing.T) {
	app, a := startMotionPart(t, func(a *App) {
		a.desk.view = &pocket.DeskView{PlansDone: 1}
	}, func(cx *core.Scope, a *App) core.Node { return a.deskExtras(cx, a.desk.view) })
	asked := make(chan string, 2)
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		asked <- r.URL.Path
		return reply(r, `{"plans":[{"id":"T7","title":"Ship the dashboard","lead":"sheeana","outcome":"verified","rounds":2}]}`), nil
	})}
	if a.desk.completedLoading || a.desk.completedLoaded {
		t.Fatal("the completed plans are read before their list opens")
	}
	app.Press("role:button Completed plans")
	app.WaitFor("text:T7 · Ship the dashboard", wait)
	if path := <-asked; !strings.Contains(path, "plans") {
		t.Fatalf("read %s", path)
	}
	select {
	case path := <-asked:
		t.Fatalf("read twice: %s", path)
	default:
	}
}

func TestPlanAndSleepingThreadsDoNotExposeGenericDestructiveActions(t *testing.T) {
	th := &pocket.DeskThread{ID: "T1", State: "open", Origin: "plan"}
	app, a := startActions(t, th, func(a *App) { a.desk.view = &pocket.DeskView{} })
	app.Find("id:actions-T1")
	for _, label := range []string{"Drop…", "Park", "Watch…", "Keep"} {
		if app.Exists("role:button " + label) {
			t.Errorf("plan exposes %s", label)
		}
	}
	app.Find("role:button Read plan")
	th.Origin = "delegate"
	th.Asleep = true
	a.changed()
	app.Settle()
	if app.Exists("role:button Park") {
		t.Fatal("sleeping thread can be parked")
	}
	app.Find("role:button Drop…")
	th.Asleep = false
	th.State = "closed"
	th.Stale = true
	a.changed()
	app.Settle()
	if app.Exists("role:button Keep") {
		t.Fatal("closed thread can be kept")
	}
}

func TestThreadActionBodies(t *testing.T) {
	cases := []struct {
		action string
		body   map[string]any
	}{
		{"watch", map[string]any{"checkOn": "2026-11-20 09:00", "check": "Builds pass"}},
		{"attach", map[string]any{"into": "T2"}},
		{"result", map[string]any{"pass": true, "text": "Passed in Pocket."}},
		{"result", map[string]any{"pass": false, "text": "Build failed"}},
		{"unwatch", nil}, {"keep", nil}, {"park", nil}, {"wake", nil},
	}
	for _, tc := range cases {
		t.Run(tc.action, func(t *testing.T) {
			app, a := startTeam(t)
			posts := make(chan map[string]any, 1)
			a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
				if r.Method == "POST" {
					if r.URL.Path != "/api/x/desk/threads/T1/"+tc.action {
						t.Errorf("path %s", r.URL)
					}
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					posts <- body
				}
				return reply(r, `{"threads":[]}`), nil
			})}
			a.threadAct(&pocket.DeskThread{ID: "T1"}, tc.action, tc.body)
			app.WaitUntil(wait, func() bool { return !a.desk.busy["act:T1"] && !a.desk.loading })
			got := <-posts
			want := tc.body
			if want == nil {
				want = map[string]any{}
			}
			gb, _ := json.Marshal(got)
			wb, _ := json.Marshal(want)
			if string(gb) != string(wb) {
				t.Fatalf("body %s, want %s", gb, wb)
			}
		})
	}
}

func TestWatchLines(t *testing.T) {
	const date = "2026-11-12"
	const check = "Check the merge"
	const on = "pr:frostyard/pocket#12 merged"
	const fired = "PR merged"
	const condition = "pr:frostyard/pocket#12 checks-green"
	result := func(pass bool, text string) *pocket.DeskWatch {
		return &pocket.DeskWatch{Result: &struct {
			Pass bool          `json:"pass"`
			Text string        `json:"text"`
			By   string        `json:"by"`
			At   pocket.Millis `json:"at"`
		}{Pass: pass, Text: text, By: "Example Owner"}}
	}
	machine := &pocket.DeskWatchMachine{Status: "fail", Text: "A check failed"}
	all := result(false, "Needs a fix")
	all.CheckOn, all.CheckTime, all.Check, all.On = date, "15:30", check, on
	all.Condition, all.Machine, all.Due, all.OnFired = condition, machine, true, fired
	for _, tc := range []struct {
		name  string
		watch *pocket.DeskWatch
		want  []string
	}{
		{"nil", nil, nil},
		{"empty", &pocket.DeskWatch{}, nil},
		{"bare", &pocket.DeskWatch{CheckOn: date, Check: check}, []string{date + ": " + check}},
		{"date_without_check", &pocket.DeskWatch{CheckOn: date}, []string{date}},
		{"check_without_date", &pocket.DeskWatch{Check: check}, []string{check}},
		{"on", &pocket.DeskWatch{CheckOn: date, CheckTime: "15:30", Check: check, On: on}, []string{date + " 15:30 or on " + on + ": " + check}},
		{"on_without_date", &pocket.DeskWatch{Check: check, On: on}, []string{"On " + on + ": " + check}},
		{"on_only", &pocket.DeskWatch{On: on}, []string{"On " + on}},
		{"condition", &pocket.DeskWatch{Condition: condition}, []string{"Condition: " + condition}},
		{"machine_with_text", &pocket.DeskWatch{Machine: machine}, []string{"Machine check: fail — A check failed"}},
		{"machine_without_text", &pocket.DeskWatch{Machine: &pocket.DeskWatchMachine{Status: "unknown"}}, []string{"Machine check: unknown"}},
		{"due", &pocket.DeskWatch{Due: true}, []string{"Due"}},
		{"due_on_fired", &pocket.DeskWatch{Due: true, OnFired: fired}, []string{"Due (PR merged)"}},
		{"on_fired_not_due", &pocket.DeskWatch{OnFired: fired}, nil},
		{"passed", result(true, "All checks passed"), []string{"Passed by Example Owner: All checks passed"}},
		{"failed", result(false, "Needs a fix"), []string{"Failed by Example Owner: Needs a fix"}},
		{"all_in_order", all, []string{date + " 15:30 or on " + on + ": " + check, "Condition: " + condition,
			"Machine check: fail — A check failed", "Due (PR merged)", "Failed by Example Owner: Needs a fix"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := watchLines(tc.watch); !slices.Equal(got, tc.want) {
				t.Errorf("watchLines = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReviewLine(t *testing.T) {
	for _, tc := range []struct {
		name   string
		review pocket.DeskReview
		status string
	}{
		{"current", pocket.DeskReview{Current: true, Stale: true, Outcome: "not-ready"}, "current"},
		{"ended", pocket.DeskReview{Ended: true, Stale: true, Outcome: "ready"}, "not current (PR merged or closed)"},
		{"stale_ready", pocket.DeskReview{Stale: true, Outcome: "ready"}, "not current (PR head differs or is unknown)"},
		{"stale_not_ready", pocket.DeskReview{Stale: true, Outcome: "not-ready"}, "superseded"},
		{"neither", pocket.DeskReview{Outcome: "unclear"}, "superseded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.review.Kind = "cross-review"
			tc.review.Reviewer = "Example Reviewer"
			want := "cross-review · " + tc.status + " · reviewer Example Reviewer"
			if got := reviewLine(tc.review); got != want {
				t.Errorf("reviewLine = %q, want %q", got, want)
			}
		})
	}
}

func TestReviewRef(t *testing.T) {
	const ref = "frostyard/pocket#12"
	const head = "0123456789abcdef0123456789abcdef01234567"
	for _, tc := range []struct {
		name, ref, head, want string
	}{
		{"no_pr", "", "", "no PR"},
		{"no_pr_with_head", "", head, "no PR"},
		{"ref_without_head", ref, "", ref},
		{"short_head", ref, "0123abc", ref + "@0123abc"},
		{"head_of_12", ref, head[:12], ref + "@" + head[:12]},
		{"full_head", ref, head, ref + "@" + head[:12]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := reviewRef(pocket.DeskReview{Ref: tc.ref, Head: tc.head}); got != tc.want {
				t.Errorf("reviewRef = %q, want %q", got, tc.want)
			}
		})
	}
}
