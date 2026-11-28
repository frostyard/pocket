package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
)

type sessionToolsHTTP func(*http.Request) (*http.Response, error)

func (f sessionToolsHTTP) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// wait is how long a test waits for a request's answer to reach the UI
// thread.
const wait = 5 * time.Second

func TestSessionFindIncludesFoldedToolsAndEarlierRows(t *testing.T) {
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.open(7)
		a.loading = 0
		a.view.Order = []int{1, 2, 3, 4}
		a.view.Entries[2] = &pocket.Entry{ID: 2, Kind: "user", Text: "Find the NEEDLE"}
		a.view.Entries[3] = &pocket.Entry{ID: 3, Kind: "assistant", Blocks: []pocket.Block{{Type: "toolCall", ID: "c1", Name: "read", Args: map[string]any{"path": "needle.go"}}}}
		a.view.Entries[4] = &pocket.Entry{ID: 4, Kind: "toolResult", CallID: "c1", Text: "needle output"}
	})
	app.Find("role:button Show earlier messages")
	a.tr.find = sessionFind{open: true, query: "needle"}
	if n := len(a.findMatches()); n != 2 {
		t.Fatalf("matches %d", n)
	}
	a.chooseFind(a.findMatches(), 1)
	a.chooseFind(a.findMatches(), 1)
	if !a.tr.open["call:c1"] {
		t.Fatal("found tool stayed folded")
	}
	a.link.client.HTTP = &http.Client{Transport: sessionToolsHTTP(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/c/7/context" || r.URL.Query().Get("before") != "2" {
			t.Errorf("earlier request %s", r.URL)
		}
		return reply(r, `[{"id":1,"kind":"user","text":"an earlier needle"}]`), nil
	})}
	shown(app, a, func() {})
	app.Press("role:button Search earlier messages")
	app.WaitUntil(wait, func() bool { return !a.tr.earlier })
	if n := len(a.findMatches()); n != 3 {
		t.Fatalf("earlier matches %d", n)
	}
	app.Find("text:an earlier needle")
	if app.Exists("role:button Search earlier messages") {
		t.Fatal("Search earlier messages stayed with nothing more to load")
	}
	shown(app, a, func() { a.open(0) })
	if a.tr.find.open {
		t.Fatal("find leaked into another session")
	}
}

func TestSessionFindTurnNote(t *testing.T) {
	a := &App{}
	a.view = pocket.NewView()
	a.view.Order = []int{7}
	a.view.Entries[7] = &pocket.Entry{ID: 7, Kind: "turnNote", Text: "Due today: 2 checks", Source: "desk"}
	a.tr.viewChanged(a)
	for _, query := range []string{"checks", "DESK"} {
		t.Run(query, func(t *testing.T) {
			a.tr.find.query = query
			matches := a.findMatches()
			if len(matches) != 1 || a.tr.items[matches[0]].key != "tn:7" {
				t.Fatalf("matches for %q = %v, want the turn note", query, matches)
			}
		})
	}
}

func TestSessionExportPreservesMarkdownAndCancel(t *testing.T) {
	app, a := sessionWindow(t)
	a.link.client.HTTP = &http.Client{Transport: sessionToolsHTTP(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.Path != "/api/c/7/export" {
			t.Errorf("export %s %s", r.Method, r.URL)
		}
		return reply(r, "# Session\n\nA reply.\n"), nil
	})}
	saved := make(chan bool, 1)
	a.opts.SaveFile = func(_ context.Context, spec SaveFileOptions, data []byte) (bool, error) {
		name := spec.Name
		if spec.Title != "Export session" || spec.Filter != "Markdown" || len(spec.Extensions) != 1 || spec.Extensions[0] != "md" {
			t.Errorf("export dialog %+v", spec)
		}
		if name != "session-7.md" || string(data) != "# Session\n\nA reply.\n" {
			t.Errorf("export was altered: %s %s", name, data)
		}
		saved <- true
		return false, nil
	}
	a.sessionOperation("Export session")
	app.WaitUntil(wait, func() bool { return !a.sessionOp.busy })
	<-saved
	if hasText(app, "Session exported") {
		t.Fatal("cancel claimed export succeeded")
	}
}

func TestSessionToolsCaptureSourceAndIgnoreLateFork(t *testing.T) {
	app, a := sessionWindow(t)
	entered, release := make(chan struct{}), make(chan struct{})
	a.link.client.HTTP = &http.Client{Transport: sessionToolsHTTP(func(r *http.Request) (*http.Response, error) {
		if r.Method != "POST" || r.URL.Path != "/api/c/7/fork" {
			t.Errorf("fork %s %s", r.Method, r.URL)
		}
		close(entered)
		<-release
		return reply(r, `{"id":99}`), nil
	})}
	a.sessionOperation("Fork session")
	<-entered
	a.sessionOperation("Fork session") // duplicate click while pending does nothing
	shown(app, a, func() { a.open(0) })
	close(release)
	app.WaitUntil(wait, func() bool { return !a.sessionOp.busy })
	if a.current != 0 {
		t.Fatal("late fork changed navigation")
	}
	// The toast waits behind the one that said to wait.
	app.Find("text:Wait for the current session operation to finish")
	app.Advance(5 * time.Second)
	app.Find("text:Fork created: session 99")
}

func TestSessionFindBar(t *testing.T) {
	app, a := sessionWindow(t,
		&pocket.Entry{ID: 1, Kind: "user", Text: "Where is the configuration?"},
		&pocket.Entry{ID: 2, Kind: "assistant", Blocks: []pocket.Block{{Type: "text", Text: "The configuration lives in settings.json."}}})
	if app.Exists("id:find-bar") {
		t.Fatal("find shows before it is asked for")
	}
	app.Key("ctrl+f")
	app.Find("id:find-bar")
	if !app.Find("label:Find in session").Focused {
		t.Fatal("find did not take focus")
	}
	app.Find("text:Searches loaded messages in this context, including folded text and tool output.")
	if app.Enabled("role:button Next") {
		t.Fatal("Next is enabled with nothing to find")
	}
	app.Type("label:Find in session", "configuration")
	app.Find("text:2 matching rows")
	if a.tr.find.picked != "u:1" {
		t.Fatalf("typing picked %q, not the first match", a.tr.find.picked)
	}
	app.Find("id:row-u:1")
	app.Press("role:button Next")
	if a.tr.find.picked != "t:2:0" {
		t.Fatalf("Next picked %q", a.tr.find.picked)
	}
	app.Press("role:button Previous")
	if a.tr.find.picked != "u:1" {
		t.Fatalf("Previous picked %q", a.tr.find.picked)
	}
	app.Submit("label:Find in session")
	if a.tr.find.picked != "t:2:0" {
		t.Fatalf("Return picked %q", a.tr.find.picked)
	}
	app.Focus("label:Find in session")
	app.Key("shift+enter")
	if a.tr.find.picked != "u:1" {
		t.Fatalf("Shift+Return picked %q", a.tr.find.picked)
	}
	app.Key("escape")
	if a.tr.find.open || app.Exists("id:find-bar") {
		t.Fatal("Escape left find open")
	}
	// Find keeps its query when it opens again.
	app.Key("ctrl+f")
	if v := app.Find("label:Find in session").Text; v != "configuration" {
		t.Fatalf("find opened again with %q", v)
	}
	app.Press("role:button Close find")
	if a.tr.find.open {
		t.Fatal("Close find left it open")
	}
}

func TestSessionToolsMenu(t *testing.T) {
	app, a := sessionWindow(t, &pocket.Entry{ID: 1, Kind: "user", Text: "hello"})
	app.Press("id:session-tools")
	for _, want := range []string{"Find in Session", "Fork Session", "Export Session…", "New Context…", "Compact the Context", "Plan Mode", "Pin the Session", "Rename the Session…", "Archive the Session"} {
		app.Find("text:" + want)
	}
	app.Press("text:Find in Session")
	app.Find("id:find-bar")
	app.Press("id:session-tools")
	app.Press("text:New Context…")
	app.Find("text:Start a new context?")
	if a.sessionOp != nil {
		t.Fatal("New context ran before it was confirmed")
	}
}

func TestNewContextRequiresConfirmationForSameVisit(t *testing.T) {
	app, a := sessionWindow(t)
	shown(app, a, a.confirmNewContext)
	if a.sessionOp != nil {
		t.Fatal("reset ran before confirmation")
	}
	app.Find("text:Start a new context?")
	shown(app, a, func() { a.open(2) })
	app.Press("role:button New context")
	if a.sessionOp != nil {
		t.Fatal("old confirmation reset a different visit")
	}
}

func TestSessionFindUsesVisibleValues(t *testing.T) {
	it := item{kind: itemTools, calls: []call{{block: pocket.Block{Name: "bash", Args: map[string]any{"command": "a && b < c", "nested": []any{map[string]any{"value": "say \"quoted\""}}}}, result: &pocket.Entry{ID: 123, Kind: "toolResult", Text: "first line\nsecond line"}}}}
	text := itemSearchText(it)
	for _, q := range []string{"a && b < c", `say "quoted"`, "first line\nsecond line"} {
		if !strings.Contains(text, q) {
			t.Errorf("visible text %q missing from %q", q, text)
		}
	}
	for _, q := range []string{"kind", "toolresult", "123"} {
		if strings.Contains(text, q) {
			t.Errorf("metadata %q leaked into Find", q)
		}
	}
}

func TestConfirmedNewContextSendsCapturedSession(t *testing.T) {
	app, a := sessionWindow(t)
	called := make(chan struct{}, 1)
	a.link.client.HTTP = &http.Client{Transport: sessionToolsHTTP(func(r *http.Request) (*http.Response, error) {
		if r.Method != "POST" || r.URL.Path != "/api/c/7/reset" {
			t.Errorf("wrong reset %s %s", r.Method, r.URL)
		}
		called <- struct{}{}
		return reply(r, `{}`), nil
	})}
	shown(app, a, a.confirmNewContext)
	app.Press("role:button New context")
	app.WaitUntil(wait, func() bool { return a.sessionOp != nil && !a.sessionOp.busy })
	select {
	case <-called:
	default:
		t.Fatal("confirmed reset not sent")
	}
	app.Find("text:New context started")
}
