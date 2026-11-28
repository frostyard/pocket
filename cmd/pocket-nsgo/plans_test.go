package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/frostyard/pocket/internal/pocket"
)

const testPlanJSON = `{"id":"T7","title":"Ship a useful change","state":"review","rev":"rev-one","lead":"duncan","session":7,"preamble":"A **native** plan review.","canApprove":true,"graph":{"version":3,"tasks":[{"id":"t1","title":"Build it","agent":"duncan","state":"ready","acceptance":["The tests pass"],"deps":[]}]},"progress":{"steps":[{"id":"draft","label":"Draft","state":"done"},{"id":"review","label":"Review","state":"current"},{"id":"approved","label":"Approved","state":"todo"}]},"sections":[{"id":"s1","heading":"Approach","text":"Use the existing client protocol.","asks":[{"id":"T7a","text":"Which approach?","gen":2,"open":true,"options":["Small change","Rewrite"],"criteria":[{"id":"r1","label":"Easy to maintain"},{"id":"r2","label":"Easy to undo"}],"marks":{"0/r1":"yes","1/r1":"no"}}],"comments":[{"id":"c1","text":"Explain the fallback.","by":"Owner","state":"open"}]}]}`

// planHTTP answers a plan test's routes.
type planHTTP func(*http.Request) (*http.Response, error)

func (f planHTTP) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// wait is how long a test waits for the routes' answers.
const wait = 5 * time.Second

// planWindow starts the made-up team's window with routes answers its
// requests.
func planWindow(t *testing.T, routes planHTTP) (*nsgotest.App, *App) {
	t.Helper()
	return startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: routes}
	})
}

// act runs fn on the UI thread, tells the views and settles.
func act(app *nsgotest.App, a *App, fn func()) {
	app.Post(func() { fn(); a.changed() })
	app.Settle()
}

// openTestPlan opens plan T7 and waits for its read.
func openTestPlan(t *testing.T, app *nsgotest.App, a *App) *planPage {
	t.Helper()
	act(app, a, func() { a.openPlan("T7") })
	app.WaitUntil(wait, func() bool { return a.plan != nil && !a.plan.loading })
	if a.plan.view == nil {
		t.Fatalf("plan not read: %s", a.plan.readErr)
	}
	return a.plan
}

// settled waits until the plan runs no action and no read.
func settled(app *nsgotest.App, a *App) {
	app.WaitUntil(wait, func() bool { return !a.plan.busy && !a.plan.loading })
}

func decodeBody(r *http.Request) map[string]any {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	return body
}

func TestPlanPageShowsThePlan(t *testing.T) {
	app, a := startTeam(t)
	act(app, a, func() {
		a.link.client.HTTP = &http.Client{Transport: planHTTP(func(r *http.Request) (*http.Response, error) { return reply(r, testPlanJSON), nil })}
	})
	openTestPlan(t, app, a)
	app.Find("id:plan-page")
	for _, text := range []string{"T7 · Ship a useful change", "review · Duncan · revision rev-one", "Approach", "T7a · Which approach?",
		"Explain the fallback.", "Task graph · v3", "t1 · Build it · ready", "• The tests pass", "Draft", "Review", "Approved"} {
		app.Find(`text:"` + text + `"`)
	}
	for _, name := range []string{"Approve plan", "Request changes…", "Drop plan…", "Planning session", "Back to In motion", "Refresh plan",
		"Send answer T7a", "Save marks T7a", "Dismiss c1", "Comment on Approach", "Small change", "Rewrite"} {
		app.Find("role:button " + name)
	}
	app.Find("label:Answer T7a")
	app.Find("label:T7a · Small change · Easy to maintain")
	if app.Enabled("role:button Send answer T7a") {
		t.Fatal("an empty answer can be sent")
	}
}

func TestPlanReadFailureOffersTryAgainAndNoWrites(t *testing.T) {
	app, a := startTeam(t)
	act(app, a, func() { a.openPlan("T7") })
	app.WaitUntil(wait, func() bool { return !a.plan.loading })
	app.Find("role:button Try again")
	if app.Exists("role:button Approve plan") {
		t.Fatal("a plan that was never read offers its actions")
	}
}

func TestPlanAnswerIncludesGenerationAndMarks(t *testing.T) {
	sent := make(chan map[string]any, 1)
	app, a := planWindow(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			if r.URL.Path != "/api/x/desk/asks/T7a/answer" {
				t.Error(r.URL)
			}
			sent <- decodeBody(r)
			return reply(r, `{}`), nil
		}
		return reply(r, testPlanJSON), nil
	})
	s := openTestPlan(t, app, a)
	app.Type("label:Answer T7a", "Small change")
	app.Type("label:Why T7a", "Keeps the existing behavior")
	app.Press("id:plan-mark-T7a-0/r2")
	app.Press("id:plan-mark-T7a-0/r2-2")
	if d := s.draft(s.view.Sections[0].Asks[0]); d.words != "Small change" || d.marks["0/r2"] != "partly" {
		t.Fatalf("draft %q %v", d.words, d.marks)
	}
	app.Press("role:button Send answer T7a")
	settled(app, a)
	body := <-sent
	marks, _ := body["marks"].(map[string]any)
	if body["gen"] != float64(2) || body["words"] != "Small change" || marks["0/r1"] != "yes" || marks["0/r2"] != "partly" || body["why"] != "Keeps the existing behavior" {
		t.Fatalf("answer %v", body)
	}
}

func TestPlanOptionButtonFillsTheAnswer(t *testing.T) {
	app, a := planWindow(t, func(r *http.Request) (*http.Response, error) { return reply(r, testPlanJSON), nil })
	s := openTestPlan(t, app, a)
	app.Press("role:button Rewrite")
	if got := app.Find("label:Answer T7a").Text; got != "Rewrite" {
		t.Fatalf("answer field %q", got)
	}
	if s.draft(s.view.Sections[0].Asks[0]).words != "Rewrite" || !app.Enabled("role:button Send answer T7a") {
		t.Fatal("the option did not become the answer")
	}
}

func TestPlanConflictReloadsWithoutReusingGenerationDraft(t *testing.T) {
	var reads atomic.Int32
	app, a := planWindow(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			resp := reply(r, `{"error":"The decision reopened since you read it"}`)
			resp.StatusCode = 409
			return resp, nil
		}
		if !strings.Contains(r.URL.Path, "/plans/") {
			return reply(r, `{}`), nil
		}
		data := testPlanJSON
		if reads.Add(1) > 1 {
			data = strings.ReplaceAll(strings.ReplaceAll(data, `"gen":2`, `"gen":3`), "rev-one", "rev-two")
		}
		return reply(r, data), nil
	})
	s := openTestPlan(t, app, a)
	ask := s.view.Sections[0].Asks[0]
	act(app, a, func() {
		s.draft(ask).words = "old answer"
		s.form = "comment"
		s.text = "keep my comment"
		a.planAct("answer:T7a", map[string]any{"words": "old answer", "gen": 2, "marks": map[string]string{}})
	})
	settled(app, a)
	if s.view.Rev != "rev-two" || s.view.Sections[0].Asks[0].Gen != 3 || s.draft(s.view.Sections[0].Asks[0]).words != "" || s.draft(ask).words != "old answer" || s.text != "keep my comment" || s.form != "" || !strings.Contains(s.err, "Review it") {
		t.Fatal("conflict did not separate new decision from old draft")
	}
	app.Find("text:Review it")
}

func TestPlanApprovalReplayKeyTracksExactPayload(t *testing.T) {
	sent := make(chan map[string]any, 3)
	app, a := planWindow(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			return reply(r, testPlanJSON), nil
		}
		sent <- decodeBody(r)
		resp := reply(r, `{"error":"temporary failure"}`)
		resp.StatusCode = 503
		return resp, nil
	})
	openTestPlan(t, app, a)
	send := func(rev string) map[string]any {
		act(app, a, func() { a.planAct("approve", map[string]any{"rev": rev, "graph": 3}) })
		app.WaitUntil(wait, func() bool { return !a.plan.busy })
		return <-sent
	}
	first, second, third := send("rev-one"), send("rev-one"), send("rev-two")
	if first["key"] == "" || first["key"] != second["key"] || first["key"] == third["key"] || first["graph"] != float64(3) {
		t.Fatal(first, second, third)
	}
}

func TestPlanReadCannotReplaceAnotherPlan(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var inner func(func())
	var ran atomic.Int64
	opts := testOptions(t)
	opts.Post = func(fn func()) { inner(func() { fn(); ran.Add(1) }) }
	app, a := startWindow(t, opts, func(a *App) {
		inner = a.ui.cx.Post
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: planHTTP(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "T7") {
				close(entered)
				<-release
				return reply(r, testPlanJSON), nil
			}
			return reply(r, strings.ReplaceAll(testPlanJSON, "T7", "T8")), nil
		})}
	})
	act(app, a, func() { a.openPlan("T7") })
	<-entered
	act(app, a, func() { a.openPlan("T8") })
	app.WaitUntil(wait, func() bool { return !a.plan.loading })
	before := ran.Load()
	close(release)
	app.WaitUntil(wait, func() bool { return ran.Load() > before })
	if a.plan.id != "T8" || a.plan.view.ID != "T8" {
		t.Fatal("late read replaced selected plan")
	}
	app.Find("text:T8 · Ship a useful change")
}

func TestPlanCommentCapturesRevision(t *testing.T) {
	sent := make(chan map[string]any, 1)
	app, a := planWindow(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			return reply(r, testPlanJSON), nil
		}
		sent <- decodeBody(r)
		return reply(r, `{}`), nil
	})
	openTestPlan(t, app, a)
	app.Press("role:button Comment on Approach")
	app.Find("id:plan-form")
	app.Type("label:Plan action text", "Please explain the rollback.")
	// The form binds the revision it opened against, even if a refresh replaces the page.
	act(app, a, func() { a.plan.view.Rev = "rev-two" })
	app.Press("role:button Submit add comment")
	settled(app, a)
	var body map[string]any
	select {
	case body = <-sent:
	default:
		t.Fatal("comment action not sent")
	}
	if body["rev"] != "rev-one" || body["section"] != "s1" || body["key"] == "" || body["text"] != "Please explain the rollback." {
		t.Fatal(body)
	}
	app.WaitForGone("id:plan-form", wait)
}

func TestNewPlanKeepsKeyAfterFailureAndDoesNotNavigateAfterClose(t *testing.T) {
	var calls atomic.Int32
	sent := make(chan map[string]any, 2)
	app, a := planWindow(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			return reply(r, `{"leads":[{"id":"duncan","name":"Duncan"}],"supervisors":[1],"plans":{"open":0,"max":3},"startPlan":true}`), nil
		}
		if r.URL.Path != "/api/x/desk/plans/new/1" {
			t.Error(r.URL)
		}
		sent <- decodeBody(r)
		if calls.Add(1) == 1 {
			resp := reply(r, `{"error":"temporary"}`)
			resp.StatusCode = 503
			return resp, nil
		}
		return reply(r, `{"plan":"T9"}`), nil
	})
	act(app, a, a.openNewPlan)
	app.WaitUntil(wait, func() bool { return !a.newPlan.loading })
	s := a.newPlan
	act(app, a, func() {
		s.title = "Make the tool useful"
		s.idea = "Add the missing review controls"
		a.startPlan()
	})
	app.WaitUntil(wait, func() bool { return !s.busy })
	first := <-sent
	selected := a.selected
	act(app, a, func() {
		a.startPlan()
		s.open = false
	})
	app.WaitUntil(wait, func() bool { return !s.busy })
	second := <-sent
	if first["key"] == "" || first["key"] != second["key"] || first["lead"] != "duncan" || a.selected != selected || s.title == "" {
		t.Fatal("new plan replay or navigation changed")
	}
}

func TestPlanViewerCannotReadOrMutate(t *testing.T) {
	app, a := startTeam(t)
	act(app, a, func() {
		a.hello.User.Role = "viewer"
		a.openPlan("T7")
		a.openNewPlan()
	})
	if a.plan != nil || a.newPlan != nil {
		t.Fatal("viewer offered owner plan routes")
	}
}

func TestPlanAskFromInboxOpensCriteriaView(t *testing.T) {
	app, a := planWindow(t, func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" {
			t.Error("Inbox bypassed criteria")
		}
		return reply(r, testPlanJSON), nil
	})
	gen := 2
	ask := pocket.DeskAsk{ID: "T7a", Text: "Choose", Gen: &gen}
	act(app, a, func() {
		a.desk.view = &pocket.DeskView{Threads: []pocket.DeskThread{{ID: "T7", Origin: "plan", Asks: []pocket.DeskAsk{ask}}}}
		a.answerAsk(&ask, "Small change")
	})
	app.WaitUntil(wait, func() bool { return a.plan != nil && !a.plan.loading })
	if a.selected != "p:T7" {
		t.Fatal("plan decision not opened")
	}
	app.Find("label:T7a · Small change · Easy to maintain")
}

func TestPlanRevisionConfirmsApprovedGraphAndTasks(t *testing.T) {
	sent := make(chan map[string]any, 1)
	app, a := planWindow(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			return reply(r, strings.ReplaceAll(testPlanJSON, `"graph":`, `"approvedGraph":`)), nil
		}
		if r.URL.Path != "/api/x/desk/plans/T7/revise" {
			t.Error(r.URL)
		}
		sent <- decodeBody(r)
		return reply(r, `{}`), nil
	})
	openTestPlan(t, app, a)
	act(app, a, func() {
		a.plan.view.State = "building"
		a.plan.view.CanRevise = true
	})
	app.Find("text:Approved graph · v3")
	app.Press("role:button Stop and revise…")
	app.Find("text:Tasks to stop for this scope change:")
	app.Type("label:Plan action text", "The scope needs to include migration")
	app.Press("id:plan-task-t1")
	if !a.plan.tasks["t1"] {
		t.Fatal("the task was not chosen")
	}
	app.Press("role:button Submit stop and revise")
	select {
	case <-sent:
		t.Fatal("scope change skipped confirmation")
	default:
	}
	app.Find("text:Revise plan T7 · Ship a useful change and stop the selected tasks? The scope needs to include migration")
	app.Press("role:button Confirm stop and revise")
	settled(app, a)
	var body map[string]any
	select {
	case body = <-sent:
	default:
		t.Fatal("scope change not sent")
	}
	tasks, _ := body["tasks"].([]any)
	if body["graph"] != float64(3) || body["key"] == "" || len(tasks) != 1 || tasks[0] != "t1" || body["why"] != "The scope needs to include migration" {
		t.Fatal(body)
	}
}

func TestSavingPlanMarksKeepsUnsentAnswer(t *testing.T) {
	app, a := planWindow(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			return reply(r, testPlanJSON), nil
		}
		return reply(r, `{}`), nil
	})
	s := openTestPlan(t, app, a)
	ask := s.view.Sections[0].Asks[0]
	app.Type("label:Answer T7a", "Keep this answer")
	app.Type("label:Why T7a", "Keep this reason")
	app.Press("role:button Save marks T7a")
	settled(app, a)
	if d := a.plan.draft(ask); d.words != "Keep this answer" || d.why != "Keep this reason" {
		t.Fatal("saving marks consumed unsent answer")
	}
	if app.Find("label:Answer T7a").Text != "Keep this answer" {
		t.Fatal("the answer field lost its text")
	}
}

func TestNewPlanForm(t *testing.T) {
	app, a := startTeam(t)
	var roster pocket.PlanRoster
	if err := pocket.Decode([]byte(`{"leads":[{"id":"duncan","name":"Duncan"}],"supervisors":[1],"plans":{"open":1,"max":3},"startPlan":true}`), &roster); err != nil {
		t.Fatal(err)
	}
	act(app, a, func() {
		a.newPlan = &newPlanDraft{open: true, roster: &roster, title: "Review the release workflow", idea: "Make approvals and verification clear before work begins.", lead: "duncan", supervisor: 1}
	})
	app.Find("id:new-plan")
	app.Find("text:1 of 3 plans open")
	app.Find("text:Duncan (duncan)")
	app.Find("text:Plan the Q4 roadmap (1)")
	if app.Find("label:Plan title").Text != "Review the release workflow" {
		t.Fatal("the title field does not hold the draft")
	}
	if !app.Enabled("role:button Create plan") {
		t.Fatal("plan creation action not offered")
	}
	app.Clear("label:Plan title")
	if app.Enabled("role:button Create plan") || a.newPlan.title != "" {
		t.Fatal("a plan without a title can be created")
	}
	app.Press("role:button Cancel")
	app.WaitForGone("id:new-plan", wait)
	if a.newPlan.open {
		t.Fatal("Cancel left New plan open")
	}
}

func TestNewPlanFormReadsTheRoster(t *testing.T) {
	app, a := planWindow(t, func(r *http.Request) (*http.Response, error) {
		return reply(r, `{"leads":[{"id":"duncan","name":"Duncan"},{"id":"irulan","name":"Irulan"}],"supervisors":[1],"plans":{"open":0,"max":3},"startPlan":false}`), nil
	})
	act(app, a, a.openNewPlan)
	app.WaitUntil(wait, func() bool { return !a.newPlan.loading })
	app.Find("text:This server cannot start plans. Update the Team and Desk modules together.")
	app.Press("id:new-plan-lead")
	app.Press("id:new-plan-lead-1")
	if a.newPlan.lead != "irulan" {
		t.Fatalf("lead %q", a.newPlan.lead)
	}
	app.Type("label:Plan title", "A title")
	app.Type("label:Plan idea", "An idea")
	if app.Enabled("role:button Create plan") {
		t.Fatal("a server that cannot start plans is offered Create plan")
	}
}

func TestReopeningPendingNewPlanKeepsOneCreation(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	created := make(chan string, 2)
	app, a := planWindow(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			if strings.HasSuffix(r.URL.Path, "/roster") {
				return reply(r, `{"leads":[{"id":"duncan"}],"supervisors":[1],"plans":{"max":3},"startPlan":true}`), nil
			}
			return reply(r, strings.ReplaceAll(testPlanJSON, "T7", "T9")), nil
		}
		key, _ := decodeBody(r)["key"].(string)
		created <- key
		select {
		case <-entered:
			t.Error("a second create was sent")
		default:
			close(entered)
		}
		<-release
		return reply(r, `{"plan":"T9"}`), nil
	})
	act(app, a, a.openNewPlan)
	app.WaitUntil(wait, func() bool { return !a.newPlan.loading })
	s := a.newPlan
	app.Type("label:Plan title", "One plan")
	app.Type("label:Plan idea", "Create it only once")
	app.Press("role:button Create plan")
	<-entered
	key := s.key.key
	act(app, a, func() {
		s.open = false
		a.openNewPlan()
	})
	if a.newPlan != s || !s.open || s.key.key != key || s.title != "One plan" {
		t.Fatal("pending creation was replaced")
	}
	if app.Find("label:Plan title").Text != "One plan" {
		t.Fatal("the reopened form lost its title")
	}
	act(app, a, a.startPlan)
	close(release)
	app.WaitUntil(wait, func() bool { return !s.busy && a.plan != nil && !a.plan.loading })
	if a.selected != "p:T9" || a.plan.view.ID != "T9" {
		t.Fatal("created plan was lost")
	}
	if len(created) != 1 || <-created != key {
		t.Fatal("creation replay key changed")
	}
}

func TestPlanFormsAndUntouchedMarksFollowLatestView(t *testing.T) {
	app, a := planWindow(t, func(r *http.Request) (*http.Response, error) { return reply(r, testPlanJSON), nil })
	s := openTestPlan(t, app, a)
	ask := s.view.Sections[0].Asks[0]
	d := s.draft(ask)
	act(app, a, func() {
		d.words = "An unsent answer"
		d.marks["0/r2"] = "partly"
		a.beginPlanForm("comment", "s1", nil)
		s.text = "A comment draft"
		a.beginPlanForm("drop", "", nil)
	})
	if s.text != "" {
		t.Fatal("comment became drop reason")
	}
	act(app, a, func() {
		s.closeForm()
		a.beginPlanForm("comment", "s1", nil)
	})
	if s.text != "A comment draft" {
		t.Fatal("comment draft lost")
	}
	act(app, a, func() { a.openPlan("T7") })
	app.WaitUntil(wait, func() bool { return !s.loading })
	if a.plan != s || s.draft(ask).words != "An unsent answer" {
		t.Fatal("same plan discarded drafts")
	}
	ask.Marks["1/r1"] = "yes"
	marks := planMarks(ask, d)
	if marks["1/r1"] != "yes" || marks["0/r2"] != "partly" {
		t.Fatal("local edits overwrote untouched server marks")
	}
	d.marks["0/r1"] = ""
	if _, ok := planMarks(ask, d)["0/r1"]; ok {
		t.Fatal("explicitly cleared mark returned")
	}
}

func TestPlanButtonsSendDisplayedContracts(t *testing.T) {
	for _, action := range []string{"approve", "changes", "dismiss", "stop", "reopen", "drop"} {
		t.Run(action, func(t *testing.T) {
			type request struct {
				path string
				body map[string]any
			}
			sent := make(chan request, 1)
			data := testPlanJSON
			if action == "reopen" {
				data = strings.ReplaceAll(data, `"open":true`, `"open":false,"answer":{"words":"Small change","by":"Owner"}`)
			}
			if action == "stop" {
				data = strings.TrimSuffix(data, "}") + `,"consults":[{"id":"k1","agent":"duncan","state":"running","question":"Check it","canStop":true}]}`
			}
			app, a := planWindow(t, func(r *http.Request) (*http.Response, error) {
				if r.Method == "GET" {
					return reply(r, data), nil
				}
				sent <- request{r.URL.Path, decodeBody(r)}
				return reply(r, `{}`), nil
			})
			openTestPlan(t, app, a)
			if action == "stop" {
				act(app, a, func() {
					a.plan.view.Sections = nil
					a.plan.view.Graph = nil
				})
			}
			switch action {
			case "approve":
				app.Press("role:button Approve plan")
			case "changes":
				app.Press("role:button Request changes…")
				app.Type("label:Plan action text", "Explain the fallback")
				app.Find("text:Choose the section this comment is about.")
				if app.Enabled("role:button Submit request changes") {
					t.Fatal("a comment without its section can be sent")
				}
				app.Press("id:plan-changes-section")
				app.Press("id:plan-changes-section-1")
				app.Press("role:button Submit request changes")
			case "dismiss":
				app.Press("role:button Dismiss c1")
			case "stop":
				app.Press("role:button Stop consult k1")
			case "reopen":
				app.Find("text:Small change · Owner")
				app.Press("role:button Reopen T7a")
				if app.Exists("label:Plan action text") {
					t.Fatal("plain reopen shows ignored text field")
				}
				app.Press("role:button Submit reopen decision")
			case "drop":
				app.Press("role:button Drop plan…")
				app.Type("label:Plan action text", "Replaced by a smaller plan")
				app.Press("role:button Submit drop plan")
				app.Find("text:End plan T7 · Ship a useful change and stop its tasks? This cannot be undone. Replaced by a smaller plan")
				app.Press("role:button Confirm drop plan")
			}
			settled(app, a)
			var got request
			select {
			case got = <-sent:
			default:
				t.Fatal("button did not send action")
			}
			want := map[string]string{"approve": "plans/T7/approve", "changes": "plans/T7/changes", "dismiss": "plans/T7/comments/c1/dismiss", "stop": "plans/T7/consults/k1/stop", "reopen": "asks/T7a/reopen", "drop": "threads/T7/drop"}[action]
			if got.path != "/api/x/desk/"+want {
				t.Fatal(got.path)
			}
			switch action {
			case "approve":
				if got.body["rev"] != "rev-one" || got.body["graph"] != float64(3) || got.body["key"] == "" {
					t.Fatal(got.body)
				}
			case "changes":
				if got.body["rev"] != "rev-one" || got.body["section"] != "s1" || got.body["text"] != "Explain the fallback" || got.body["key"] == "" {
					t.Fatal(got.body)
				}
			case "reopen":
				if got.body["gen"] != float64(2) || got.body["key"] == "" {
					t.Fatal(got.body)
				}
			case "drop":
				if got.body["reason"] != "Replaced by a smaller plan" {
					t.Fatal(got.body)
				}
			}
		})
	}
}

func TestPlanEventRefreshKeepsDraftAndUneditedMarks(t *testing.T) {
	var reads atomic.Int32
	sent := make(chan map[string]any, 1)
	app, a := planWindow(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			sent <- decodeBody(r)
			return reply(r, `{}`), nil
		}
		if !strings.Contains(r.URL.Path, "/plans/") {
			return reply(r, `{}`), nil
		}
		data := testPlanJSON
		if reads.Add(1) > 1 {
			data = strings.ReplaceAll(data, `"1/r1":"no"`, `"1/r1":"yes"`)
		}
		return reply(r, data), nil
	})
	s := openTestPlan(t, app, a)
	app.Type("label:Answer T7a", "Use the small change")
	if !app.Find("label:Answer T7a").Focused {
		t.Fatal("typing left the answer field")
	}
	act(app, a, a.deskChanged)
	app.WaitUntil(wait, func() bool { return !s.loading && !a.desk.loading })
	ask := s.view.Sections[0].Asks[0]
	if planMarks(ask, s.draft(ask))["1/r1"] != "yes" || s.draft(ask).words != "Use the small change" {
		t.Fatal("event refresh lost draft or retained stale marks")
	}
	if f := app.Find("label:Answer T7a"); !f.Focused || f.Text != "Use the small change" {
		t.Fatal("the refresh took the answer field's focus or text")
	}
	if !app.Exists("id:plan-mark-T7a-1/r1 >> text:Yes") {
		t.Fatal("the untouched mark does not follow the server")
	}
	app.Press("role:button Send answer T7a")
	settled(app, a)
	select {
	case body := <-sent:
		if _, ok := body["marks"]; ok {
			t.Fatal("unedited marks were overwritten")
		}
	default:
		t.Fatal("answer not sent")
	}
}

func TestPlanReasonLimitsPreventInvalidRequests(t *testing.T) {
	for _, tc := range []struct{ kind, text string }{{"drop", strings.Repeat("x", 201)}, {"drop", "two\nlines"}, {"revise", strings.Repeat("x", 301)}, {"revise", "two\nlines"}} {
		t.Run(tc.kind+tc.text[:3], func(t *testing.T) {
			app, a := planWindow(t, func(r *http.Request) (*http.Response, error) {
				if r.Method != "GET" {
					t.Error("invalid reason reached server")
				}
				return reply(r, testPlanJSON), nil
			})
			s := openTestPlan(t, app, a)
			act(app, a, func() {
				s.formTexts = map[string]string{tc.kind + ":": tc.text}
				a.beginPlanForm(tc.kind, "", nil)
			})
			label := map[string]string{"drop": "Submit drop plan", "revise": "Submit stop and revise"}[tc.kind]
			app.Find("text:The text exceeds the limit or contains a line break.")
			if app.Enabled("role:button " + label) {
				t.Fatal("an invalid reason can be submitted")
			}
			if a.plan.busy || a.ui.asking.GetUntracked() != nil {
				t.Fatal("invalid reason reached confirmation")
			}
		})
	}
}

// A saved form draft belongs to its own form: an action that another part of
// the page submits never discards it, whether the form was cancelled or
// dismissed with Escape.
func TestPlanActionsKeepAnotherFormDraft(t *testing.T) {
	for _, leave := range []string{"cancel", "escape"} {
		for _, action := range []string{"marks", "answer", "dismiss", "stop"} {
			t.Run(leave+"/"+action, func(t *testing.T) {
				data := testPlanJSON
				if action == "stop" {
					data = strings.TrimSuffix(data, "}") + `,"consults":[{"id":"k1","agent":"duncan","state":"running","question":"Check it","canStop":true}]}`
				}
				app, a := planWindow(t, func(r *http.Request) (*http.Response, error) {
					if r.Method == "GET" {
						return reply(r, data), nil
					}
					return reply(r, `{}`), nil
				})
				s := openTestPlan(t, app, a)
				ask := s.view.Sections[0].Asks[0]
				app.Press("role:button Comment on Approach")
				app.Type("label:Plan action text", "unsent comment")
				switch leave {
				case "cancel":
					app.Press("role:button Cancel action")
				case "escape":
					app.Key("Escape")
				}
				app.WaitForGone("id:plan-form", wait)
				if s.form != "" || s.formTexts["comment:s1"] != "unsent comment" {
					t.Fatalf("%s did not keep the comment draft: %q %q", leave, s.form, s.formTexts["comment:s1"])
				}
				act(app, a, func() {
					switch action {
					case "marks":
						a.planAct("marks:"+ask.ID, map[string]any{"gen": ask.Gen, "marks": map[string]string{"0/r1": "partly"}})
					case "answer":
						a.planAct("answer:"+ask.ID, map[string]any{"words": "Small change", "gen": ask.Gen})
					case "dismiss":
						a.planAct("dismiss:c1", map[string]any{})
					case "stop":
						a.planAct("stop:k1", map[string]any{})
					}
				})
				settled(app, a)
				if s.err != "" {
					t.Fatalf("%s failed: %s", action, s.err)
				}
				if s.form != "" {
					t.Fatalf("%s opened a form", action)
				}
				app.Press("role:button Comment on Approach")
				if s.text != "unsent comment" || app.Find("label:Plan action text").Text != "unsent comment" {
					t.Fatalf("%s after %s erased the comment draft", action, leave)
				}
			})
		}
	}
}

// A successful submission clears the submitted form's draft and leaves
// another form's draft in place.
func TestPlanCommentSubmitClearsOnlyItsOwnDraft(t *testing.T) {
	sent := make(chan struct{}, 1)
	app, a := planWindow(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			return reply(r, testPlanJSON), nil
		}
		sent <- struct{}{}
		return reply(r, `{}`), nil
	})
	s := openTestPlan(t, app, a)
	act(app, a, func() {
		a.beginPlanForm("comment", "s1", nil)
		s.text = "unsent comment"
		s.closeForm()
		a.beginPlanForm("drop", "", nil)
		s.text = "not yet a reason"
		s.closeForm()
	})
	if s.formTexts["comment:s1"] == "" || s.formTexts["drop:"] == "" {
		t.Fatal("forms did not save their drafts")
	}
	app.Press("role:button Comment on Approach")
	if f := app.Find("label:Plan action text"); s.text != "unsent comment" || f.Text != "unsent comment" {
		t.Fatalf("reopened comment text %q", s.text)
	}
	app.Clear("label:Plan action text")
	app.Type("label:Plan action text", "Please explain the rollback.")
	app.Press("role:button Submit add comment")
	settled(app, a)
	select {
	case <-sent:
	default:
		t.Fatal("comment action not sent")
	}
	if s.err != "" {
		t.Fatal(s.err)
	}
	if s.form != "" || s.text != "" {
		t.Fatalf("submitted form stayed open: %q %q", s.form, s.text)
	}
	if _, ok := s.formTexts["comment:s1"]; ok {
		t.Fatal("submitted comment kept its draft")
	}
	if s.formTexts["drop:"] != "not yet a reason" {
		t.Fatal("submitting a comment erased another form's draft")
	}
	app.Press("role:button Comment on Approach")
	if s.text != "" || app.Find("label:Plan action text").Text != "" {
		t.Fatalf("submitted comment text returned: %q", s.text)
	}
	app.Press("role:button Cancel action")
	app.Press("role:button Drop plan…")
	if s.text != "not yet a reason" || app.Find("label:Plan action text").Text != "not yet a reason" {
		t.Fatalf("drop draft lost: %q", s.text)
	}
}
