package main

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
)

// The Inbox on the made-up team: what waits, the keys that move through it
// and answer, the cards' actions and the right panel.

// inboxRoutes records the requests the window sends and answers each with
// what answer gives, or 404.
type inboxRoutes struct {
	mu     sync.Mutex
	sent   []string
	bodies map[string]map[string]any
	answer func(r *http.Request) (string, bool)
}

func (rt *inboxRoutes) RoundTrip(r *http.Request) (*http.Response, error) {
	rt.mu.Lock()
	rt.sent = append(rt.sent, r.Method+" "+r.URL.Path)
	if r.Body != nil && r.Method == http.MethodPost {
		var body map[string]any
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		if rt.bodies == nil {
			rt.bodies = map[string]map[string]any{}
		}
		rt.bodies[r.URL.Path] = body
	}
	answer := rt.answer
	rt.mu.Unlock()
	if answer != nil {
		if body, ok := answer(r); ok {
			return reply(r, body), nil
		}
	}
	return snapshotHTTP{}.RoundTrip(r)
}

func (rt *inboxRoutes) posted(path string) (map[string]any, bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	b, ok := rt.bodies[path]
	return b, ok
}

// routed gives the window's client the routes.
func routed(a *App, rt *inboxRoutes) {
	a.link.client.HTTP = &http.Client{Transport: rt}
}

func TestInboxShowsWhatWaits(t *testing.T) {
	app, a := startTeam(t)
	app.Find("id:inbox")
	app.Find("text:Good afternoon, Brian")
	app.Find("text:" + a.inboxLine(a.inboxItems()))
	for _, heading := range []string{"Waiting in sessions", "Decisions", "Ready to merge", "Went wrong", "Lessons to review"} {
		app.Find("text:\"" + heading + "\"")
	}
	for _, card := range []string{"s:2", "a:T1439b", "a:T1439c", "a:T1461a", "p:frostyard/frostmail#288", "f:5"} {
		app.Find("id:card-" + card)
	}
	// The waiting call and its subject.
	app.Find("id:card-s:2 >> text:Allow bash?")
	app.Find("id:card-s:2 >> text:git push --force-with-lease origin duncan/fix-ci")
	// A Desk ask: its text, its options numbered, its field; a plan ask
	// opens the plan instead.
	app.Find("id:card-a:T1461a >> role:button 1  Tag it")
	app.Find("id:card-a:T1461a >> role:button 2  Hold")
	app.Find("id:card-a:T1461a >> label:Answer T1461a")
	app.Find("id:card-a:T1439b >> role:button Review plan decision")
	if app.Exists("id:card-a:T1439b >> label:Answer T1439b") {
		t.Fatal("a plan ask has an answer field")
	}
	// The ready PR, its facts and the way to review it.
	app.Find("id:card-p:frostyard/frostmail#288 >> text:checks success · a1b2c3d · thread T1450")
	app.Find("id:card-p:frostyard/frostmail#288 >> role:button Review frostyard/frostmail#288 on GitHub")
	// What went wrong.
	app.Find("id:card-f:5 >> text:Hit the spend limit ($5.00)")
	// The thread's heading shows once, over its first ask.
	n := 0
	for _, text := range app.Texts() {
		if text == "frostmail Gmail OAuth: what app verification needs" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("the thread's heading shows %d times", n)
	}
}

// A desk id in an ask's text is a link: a press on it opens its thread,
// after the frame.
func TestInboxDeskIDsAreLinks(t *testing.T) {
	app, a := startTeam(t)
	app.Press("id:card-a:T1439b >> text:T1459")
	app.Settle()
	if a.selected != "x:motion" || a.threadSel != "T1459" {
		t.Fatalf("selected %q, thread %q", a.selected, a.threadSel)
	}
}

func TestInboxZero(t *testing.T) {
	app, _ := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.setSessions(nil)
		a.desk = desk{on: true, view: &pocket.DeskView{}}
		a.lessons = lessons{}
	})
	app.Find("text:Inbox zero")
	app.Find("text:\"Nothing waits for you.\"")
}

// J and K move through the Inbox; the right panel shows what the chosen
// card is about.
func TestInboxKeysMoveTheChoice(t *testing.T) {
	app, a := startTeam(t)
	items := a.inboxItems()
	if a.inboxSel != items[0].key {
		t.Fatalf("chosen %q, want the first, %q", a.inboxSel, items[0].key)
	}
	app.Find("text:Open the session")
	app.Key("j")
	if a.inboxSel != items[1].key {
		t.Fatalf("j chose %q, want %q", a.inboxSel, items[1].key)
	}
	app.Find("id:thread-context")
	app.Find("id:thread-context >> text:2 asks wait for Brian")
	app.Key("j")
	app.Key("k")
	if a.inboxSel != items[1].key {
		t.Fatalf("j then k chose %q, want %q", a.inboxSel, items[1].key)
	}
	app.Key("k")
	app.Key("k")
	if a.inboxSel != items[0].key {
		t.Fatalf("k at the top chose %q", a.inboxSel)
	}
}

// A press on a card chooses it.
func TestInboxPressChoosesACard(t *testing.T) {
	app, a := startTeam(t)
	app.Press("id:card-a:T1461a")
	if a.inboxSel != "a:T1461a" {
		t.Fatalf("chosen %q", a.inboxSel)
	}
	if !app.Find("id:card-a:T1461a").Props.Selected {
		t.Fatal("the chosen card does not say so")
	}
	app.Find("id:thread-context >> text:frostread v0.6.0: release")
}

// A number answers the chosen ask with its option.
func TestInboxNumberAnswersTheChosenAsk(t *testing.T) {
	app, a := startTeam(t)
	rt := &inboxRoutes{answer: func(r *http.Request) (string, bool) { return `{}`, strings.HasSuffix(r.URL.Path, "/answer") }}
	routed(a, rt)
	a.inboxSel = "a:T1461a"
	a.changed()
	app.Settle()
	app.Key("2")
	app.WaitUntil(5*time.Second, func() bool {
		_, ok := rt.posted("/api/x/desk/asks/T1461a/answer")
		return ok && !a.desk.busy[askKey(&pocket.DeskAsk{ID: "T1461a"})]
	})
	body, _ := rt.posted("/api/x/desk/asks/T1461a/answer")
	if body["words"] != "Hold" {
		t.Fatalf("answered %v", body)
	}
	app.Find("text:T1461a answered")
}

// An answer in words is sent with the field's Answer and empties the
// field; the draft stays while other state changes.
func TestInboxAnswerInWords(t *testing.T) {
	app, a := startTeam(t)
	rt := &inboxRoutes{answer: func(r *http.Request) (string, bool) { return `{}`, strings.HasSuffix(r.URL.Path, "/answer") }}
	routed(a, rt)
	field := "id:card-a:T1461a >> label:Answer T1461a"
	answer := "id:card-a:T1461a >> role:button Answer"
	if app.Enabled(answer) {
		t.Fatal("Answer is enabled with no words")
	}
	app.Type(field, "Tag it after the docs pass")
	a.peeks[3] = &pocket.Peek{ConversationID: 3}
	a.changed()
	app.Settle()
	if got := app.Find(field).Text; got != "Tag it after the docs pass" {
		t.Fatalf("the draft is %q after a change", got)
	}
	if a.desk.answers[askKey(&pocket.DeskAsk{ID: "T1461a"})] != "Tag it after the docs pass" {
		t.Fatalf("drafts %v", a.desk.answers)
	}
	app.Press(answer)
	app.WaitUntil(5*time.Second, func() bool { return app.Find(field).Text == "" })
	body, _ := rt.posted("/api/x/desk/asks/T1461a/answer")
	if body["words"] != "Tag it after the docs pass" {
		t.Fatalf("answered %v", body)
	}
}

// A plan ask opens the plan's page, where its decision is made.
func TestInboxPlanAskOpensThePlan(t *testing.T) {
	app, a := startTeam(t)
	app.Press("id:card-a:T1439b >> role:button Review plan decision")
	if a.selected != "p:T1439" {
		t.Fatalf("selected %q", a.selected)
	}
}

// Allow answers a session's waiting call from its card.
func TestInboxAllowsAWaitingCall(t *testing.T) {
	app, a := startTeam(t)
	a.byID[2].Approval.ID = "ap1"
	a.invalidateDerived()
	a.changed()
	app.Settle()
	rt := &inboxRoutes{answer: func(r *http.Request) (string, bool) { return `{}`, strings.HasPrefix(r.URL.Path, "/api/approvals/") }}
	routed(a, rt)
	app.Press("id:card-s:2 >> role:button Allow")
	app.WaitUntil(5*time.Second, func() bool { _, ok := rt.posted("/api/approvals/ap1"); return ok })
	body, _ := rt.posted("/api/approvals/ap1")
	if body["allow"] != true {
		t.Fatalf("answered %v", body)
	}
}

// Review on GitHub opens the PR's address, built from its ref.
func TestInboxReviewsAReadyPROnGitHub(t *testing.T) {
	opened := make(chan string, 1)
	opts := testOptions(t)
	opts.OpenURL = func(u string) error { opened <- u; return nil }
	app, _ := startWindow(t, opts, teamFixture)
	app.Press("role:button Review frostyard/frostmail#288 on GitHub")
	select {
	case u := <-opened:
		if u != "https://github.com/frostyard/frostmail/pull/288" {
			t.Fatalf("opened %q", u)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing opened")
	}
}

// Dismiss takes a failed run out of the Inbox.
func TestInboxDismissesAFailedRun(t *testing.T) {
	app, _ := startTeam(t)
	app.Press("id:card-f:5 >> role:button Dismiss")
	app.WaitForGone("id:card-f:5", 5*time.Second)
}

// A full desk says so first, with Allow 1.
func TestInboxShowsAFullDesk(t *testing.T) {
	app, a := startTeam(t)
	a.desk.view.Cap.Full, a.desk.view.Cap.Counted = true, 16
	a.invalidateDerived()
	a.changed()
	app.Settle()
	app.Find("id:card-full >> text:16 of 16 threads count")
	app.Find("id:card-full >> role:button Allow 1")
	if items := a.inboxItems(); items[0].kind != inboxFull {
		t.Fatalf("first %v", items[0].kind)
	}
}

func TestDecisionsStayInThreadFilingOrder(t *testing.T) {
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.setSessions(nil)
		a.lessons = lessons{}
		a.desk = desk{on: true, view: &pocket.DeskView{Threads: []pocket.DeskThread{
			{ID: "T2", Title: "Second thread", Asks: []pocket.DeskAsk{{ID: "T2a", Text: "Second thread first filed", At: 20}, {ID: "T2b", Text: "Second thread second filed", At: 40}}},
			{ID: "T1", Title: "First thread", Asks: []pocket.DeskAsk{{ID: "T1a", Text: "First thread first filed", At: 30}, {ID: "T1b", Text: "First thread second filed", At: 10}}},
		}}}
	})
	var ids []string
	for _, it := range a.inboxItems() {
		ids = append(ids, it.ask.ID)
	}
	if !slices.Equal(ids, []string{"T1a", "T1b", "T2a", "T2b"}) {
		t.Fatalf("filing order: %v", ids)
	}
	for _, title := range []string{"First thread", "Second thread"} {
		if n := len(app.Query("id:inbox >> text:\"" + title + "\"")); n != 1 {
			t.Errorf("thread heading %q shown %d times", title, n)
		}
	}
	last := float32(-1)
	for _, id := range ids {
		y := float32(app.Find("id:card-a:" + id).WindowFrame().Origin.Y)
		if y <= last {
			t.Fatalf("ask %s out of order at %v", id, y)
		}
		last = y
	}
}

// askNotes records the notifications the window shows.
type askNotes struct{ titles []string }

func (n *askNotes) Notify(title, body string, onClick func()) { n.titles = append(n.titles, title) }

func TestReopenedAskGetsNewDraftAndNotification(t *testing.T) {
	rec := &askNotes{}
	opts := testOptions(t)
	opts.Notify = rec
	app, a := startWindow(t, opts, func(a *App) {
		teamFixture(a)
		a.focused = false
		a.settings.Notes().Batch = false
		a.desk.view = &pocket.DeskView{Threads: []pocket.DeskThread{{ID: "T1", Title: "Plan", Asks: []pocket.DeskAsk{{ID: "T1a", Text: "Choose"}}}}}
		a.invalidateDerived()
	})
	ask := &a.desk.view.Threads[0].Asks[0]
	a.notifyNewAsks(a.desk.view)
	old := askKey(ask)
	a.desk.answers = map[string]string{old: "old answer"}
	gen := 1
	ask.Gen = &gen
	a.notifyNewAsks(a.desk.view)
	a.notifyNewAsks(a.desk.view)
	if len(rec.titles) != 1 {
		t.Fatalf("reopened ask notified %d times", len(rec.titles))
	}
	a.invalidateDerived()
	a.changed()
	app.Settle()
	app.Find("id:card-a:T1a")
	if a.desk.answers[askKey(ask)] != "" || slices.Contains(app.Texts(), "old answer") {
		t.Fatal("reopened ask inherited the old draft")
	}
	if a.desk.answers[old] != "old answer" {
		t.Fatal("old draft was overwritten")
	}
}

// The right panel keeps an answer's words and an event to 2 lines; the
// whole text is the tooltip.
func TestThreadContextClampsLongText(t *testing.T) {
	words := strings.Repeat("Long answer words. ", 40)
	event := strings.Repeat("Long event words. ", 40)
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.setSessions(nil)
		a.lessons = lessons{}
		thread := pocket.DeskThread{ID: "T1", Title: "A compact thread", State: "open", Asks: []pocket.DeskAsk{{ID: "T1b", Text: "Next?"}},
			Answered: []pocket.DeskAnswered{{ID: "T1a", Text: "Decision", Words: words}}}
		thread.Events = append(thread.Events, struct {
			At   pocket.Millis `json:"at"`
			Text string        `json:"text"`
		}{Text: event})
		a.desk = desk{on: true, view: &pocket.DeskView{Threads: []pocket.DeskThread{thread}}}
		a.desk.details = newThreadDetails()
		a.desk.details.m["T1"] = &pocket.DeskThreadDetail{}
	})
	if a.inboxSel != "a:T1b" {
		t.Fatalf("chosen %q", a.inboxSel)
	}
	for _, text := range []string{"→ " + words, event} {
		if v := app.Find("id:thread-context >> text:" + strings.TrimSpace(text)); v.MaxLines != 2 {
			t.Errorf("%q shows on %d lines", text[:20], v.MaxLines)
		}
	}
}

// The right panel shows a thread's reports, the newest first, each opening
// to its text, and its events' Desk files as buttons.
func TestThreadContextShowsReportsAndFiles(t *testing.T) {
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.setSessions(nil)
		a.lessons = lessons{}
		thread := pocket.DeskThread{ID: "T1", Title: "A thread", State: "open", Asks: []pocket.DeskAsk{{ID: "T1a", Text: "Next?"}},
			PRs:     []pocket.DeskPR{{Ref: "frostyard/nsl#12", State: "OPEN", Title: "fix the matrix", Level: "L2", URL: "https://github.com/frostyard/nsl/pull/12"}},
			Reviews: []pocket.DeskReview{{Outcome: "ready", Reviewer: "duncan", Ref: "frostyard/nsl#12", Head: "0123456789abcdef"}}}
		thread.Events = append(thread.Events, struct {
			At   pocket.Millis `json:"at"`
			Text string        `json:"text"`
		}{Text: "Filed reports/T1/summary.md"})
		a.desk = desk{on: true, view: &pocket.DeskView{Threads: []pocket.DeskThread{thread}}}
		a.desk.details = newThreadDetails()
		d := &pocket.DeskThreadDetail{}
		for _, text := range []string{"First report", "Second report", "Third report", "Fourth report\n\nSee T1a."} {
			d.Reports = append(d.Reports, struct {
				At   pocket.Millis `json:"at"`
				From string        `json:"from"`
				Text string        `json:"text"`
			}{Text: text})
		}
		a.desk.details.m["T1"] = d
	})
	app.Find("id:thread-context >> text:\"Reports\"")
	app.Find("id:thread-context >> role:button Fourth report")
	if app.Exists("id:thread-context >> role:button First report") {
		t.Fatal("more than the last 3 reports show")
	}
	app.Press("id:thread-context >> role:button Fourth report")
	app.Find("id:thread-context >> text:See T1a.")
	if !a.tr.open["report:T1:3"] {
		t.Fatal("the report's state is not kept")
	}
	app.Find("id:thread-context >> text:frostyard/nsl#12@0123456789ab")
	app.Find("id:thread-context >> role:button Open frostyard/nsl#12")
	app.Press("id:thread-context >> role:button Read reports/T1/summary.md")
	if a.deskFile == nil || a.deskFile.path != "reports/T1/summary.md" {
		t.Fatalf("desk file %+v", a.deskFile)
	}
}

// Two numbers pressed before the first answer returns answer the ask once,
// and the ask stays busy until that answer returns (#147).
func TestInboxNumberAnswersAnAskOnce(t *testing.T) {
	app, a := startTeam(t)
	release := make(chan struct{})
	var mu sync.Mutex
	answers := 0
	rt := &inboxRoutes{answer: func(r *http.Request) (string, bool) {
		if !strings.HasSuffix(r.URL.Path, "/answer") {
			return "", false
		}
		mu.Lock()
		answers++
		mu.Unlock()
		<-release
		return `{}`, true
	}}
	routed(a, rt)
	a.inboxSel = "a:T1461a"
	a.changed()
	app.Settle()
	key := askKey(&pocket.DeskAsk{ID: "T1461a"})
	app.Key("1")
	app.WaitUntil(wait, func() bool { mu.Lock(); defer mu.Unlock(); return answers == 1 })
	app.Key("2")
	app.Settle()
	if !a.desk.busy[key] {
		t.Fatal("the ask is not busy while its answer is out")
	}
	close(release)
	app.WaitUntil(wait, func() bool { return !a.desk.busy[key] })
	app.Settle()
	mu.Lock()
	defer mu.Unlock()
	if answers != 1 {
		t.Fatalf("the ask was answered %d times", answers)
	}
	if body, _ := rt.posted("/api/x/desk/asks/T1461a/answer"); body["words"] != "Tag it" {
		t.Fatalf("answered %v", body)
	}
}

// The right panel's heading stays inside it beside the Inbox.
func TestInspectorShowsTheChosenAsksThread(t *testing.T) {
	app, a := startTeam(t)
	a.inboxSel = "a:T1461a"
	a.changed()
	app.Settle()
	app.Find("text:\"Details\"")
	app.Find("id:thread-context >> text:frostread v0.6.0: release")
	app.Find("id:thread-context >> text:Irulan · frostyard/frostread · next: Brian")
}

// At its least width, beside the Inbox in a window just wide enough to dock
// it, the right panel keeps its heading and the chosen thread inside it.
func TestInspectorHeadingAtMinimumWidth(t *testing.T) {
	app, _ := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.settings.Widths = map[string]float32{"inspector": 240, "sessions": 200}
		a.inboxSel = "a:T1461a"
	})
	app.Resize(1100, 800)
	app.Settle()
	for _, sel := range []string{"text:\"Details\"", "id:thread-context >> text:frostread v0.6.0: release"} {
		f := app.Find(sel).WindowFrame()
		if f.Origin.X < 1100-260 || f.Origin.X+f.Size.Width > 1100 {
			t.Errorf("%s is not inside the 240-point panel: %+v", sel, f)
		}
	}
}
