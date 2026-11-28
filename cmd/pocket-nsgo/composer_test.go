package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/frostyard/pocket/internal/pocket"
)

// composerCall is one request the composer sent: its path and, for a
// submit, its text and mode.
type composerCall struct {
	path, text, mode string
}

// composerRoutes answers the composer's routes with {} and hands each
// request it took to calls; the rest are missing, as the snapshot
// transport has them.
func composerRoutes(calls chan<- composerCall) dockHTTP {
	return func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost {
			return snapshotHTTP{}.RoundTrip(r)
		}
		var body struct {
			Text string `json:"text"`
			Mode string `json:"mode"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		calls <- composerCall{r.URL.Path, body.Text, body.Mode}
		if strings.HasSuffix(r.URL.Path, "/upload") {
			return reply(r, `{"path":"/uploads/notes.txt","name":"notes.txt","size":4}`), nil
		}
		return reply(r, `{}`), nil
	}
}

// startComposer draws the composer of session 7 with the composer's routes,
// after setup.
func startComposer(t *testing.T, setup func(a *App)) (*nsgotest.App, *App, chan composerCall) {
	t.Helper()
	calls := make(chan composerCall, 8)
	app, a := startDocks(t, dockWidthPt, dockHeightPt, func(a *App) {
		a.current = 7
		a.composer.reset(7)
		a.view = pocket.NewView()
		a.link.client.HTTP = &http.Client{Transport: composerRoutes(calls)}
		if setup != nil {
			setup(a)
		}
	}, conversationDocks)
	return app, a, calls
}

// The composer as a tab of the window: the field, its placeholder, and
// Send waiting for something to send.
func TestComposerShowsTheField(t *testing.T) {
	app, a, _ := startComposer(t, nil)
	field := app.Find("id:composer")
	if field.Kind != nsgotest.KindInput || !field.Focused {
		t.Fatalf("the field is not a focused input: %v focused %v", field.Kind, field.Focused)
	}
	if app.Enabled("id:composer-send") {
		t.Fatal("Send is on with nothing to send")
	}
	app.Type("id:composer", "hello")
	if !app.Enabled("id:composer-send") || a.composer.draft != "hello" {
		t.Fatalf("Send is off with a draft %q", a.composer.draft)
	}
	a.view.Live.Busy = true
	dockRedraw(app, a)
	for _, want := range []string{"Esc stops"} {
		if !app.Exists("text:" + want) {
			t.Errorf("a working session lacks %q: %q", want, app.Texts())
		}
	}
	if !app.Exists("role:button Stop the run (Esc)") {
		t.Error("a working session has no Stop")
	}
}

// Enter sends the draft, and the field empties; Up brings the last message
// back into an empty field.
func TestComposerEnterSendsAndUpRecalls(t *testing.T) {
	app, a, calls := startComposer(t, nil)
	app.Type("id:composer", "Run the tests")
	app.Key("enter")
	got := <-calls
	if got.path != "/api/c/7/submit" || got.text != "Run the tests" || got.mode != "" {
		t.Fatalf("Enter sent %+v", got)
	}
	app.WaitUntil(dockWait, func() bool { return !a.composer.sending })
	if v := app.Find("id:composer").Text; v != "" || a.composer.draft != "" {
		t.Fatalf("the field kept %q after the send", v)
	}
	app.Key("up")
	if v := app.Find("id:composer").Text; v != "Run the tests" {
		t.Fatalf("Up brought back %q", v)
	}
}

// Ctrl+Enter steers a working run with the draft.
func TestComposerModEnterSteers(t *testing.T) {
	app, _, calls := startComposer(t, func(a *App) { a.view.Live.Busy = true })
	app.Type("id:composer", "Use the other branch")
	app.Key("mod+enter")
	if got := <-calls; got.path != "/api/c/7/submit" || got.text != "Use the other branch" || got.mode != "steer" {
		t.Fatalf("Ctrl+Enter sent %+v", got)
	}
}

// Escape stops a working run from the field.
func TestComposerEscapeStops(t *testing.T) {
	app, _, calls := startComposer(t, func(a *App) { a.view.Live.Busy = true })
	app.Focus("id:composer")
	app.Key("escape")
	if got := <-calls; got.path != "/api/c/7/abort" {
		t.Fatalf("Escape sent %+v", got)
	}
}

// A / completes the commands: the list shows the matches, the arrows
// choose, Tab puts the chosen one in the field, Escape clears it, and Enter
// runs a command that takes nothing more.
func TestComposerCompletesCommands(t *testing.T) {
	app, a, calls := startComposer(t, nil)
	app.Type("id:composer", "/re")
	for _, want := range []string{"/rename", "/archive"} {
		if !app.Exists("role:button " + want) {
			t.Fatalf("the suggestions lack %s: %q", want, app.Texts())
		}
	}
	if app.Exists("role:button /new") {
		t.Fatalf("a command that does not match is suggested: %q", app.Texts())
	}
	app.Key("down")
	if a.composer.sel != 1 {
		t.Fatalf("Down chose %d", a.composer.sel)
	}
	app.Key("up")
	app.Key("tab")
	if v := app.Find("id:composer").Text; v != "/rename " {
		t.Fatalf("Tab put %q in the field", v)
	}
	if app.Exists("role:button /rename") {
		t.Fatal("the suggestions stay after a completion")
	}
	app.Clear("id:composer")
	app.Type("id:composer", "/arch")
	app.Key("escape")
	if v := app.Find("id:composer").Text; v != "" {
		t.Fatalf("Escape left %q", v)
	}
	app.Type("id:composer", "/compact")
	app.Key("enter")
	if got := <-calls; got.path != "/api/c/7/compact" {
		t.Fatalf("Enter on /compact sent %+v", got)
	}
	// A press on a suggestion completes it too.
	app.Type("id:composer", "@dun")
	app.Press("role:button @duncan")
	if v := app.Find("id:composer").Text; v != "@duncan " {
		t.Fatalf("pressing @duncan put %q in the field", v)
	}
}

// The field keeps its text and its view across the window's changes, and
// each session keeps its own draft.
func TestComposerKeepsItsDraft(t *testing.T) {
	app, a, _ := startComposer(t, nil)
	app.Type("id:composer", "half a thought")
	id := app.Find("id:composer").ID
	a.view.Live.Busy = true
	a.view.Inbox = []pocket.QueueRow{{ID: 1, By: "u1", Mode: "followUp", Text: "queued"}}
	dockRedraw(app, a)
	field := app.Find("id:composer")
	if field.ID != id || field.Text != "half a thought" || !field.Focused {
		t.Fatalf("a change of the window rebuilt the field: id %d→%d text %q focused %v", id, field.ID, field.Text, field.Focused)
	}
	a.current = 8
	a.composer.reset(8)
	dockRedraw(app, a)
	if v := app.Find("id:composer").Text; v != "" {
		t.Fatalf("session 8 shows session 7's draft %q", v)
	}
	a.current = 7
	a.composer.reset(7)
	dockRedraw(app, a)
	if v := app.Find("id:composer").Text; v != "half a thought" {
		t.Fatalf("session 7's draft came back as %q", v)
	}
}

// Write a Message (Ctrl+L) focuses the field.
func TestComposerFocusCommand(t *testing.T) {
	app, a, _ := startComposer(t, func(a *App) { a.tr.find.open = true })
	if app.Find("id:composer").Focused {
		t.Fatal("the field took the focus from Find")
	}
	a.runCommand("focus")
	app.Settle()
	if !app.Find("id:composer").Focused {
		t.Fatal("Write a Message did not focus the field")
	}
}

// Attach files picks files and uploads them to the session.
func TestComposerAttachFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	app, a, calls := startComposer(t, func(a *App) {
		a.opts.PickFiles = func(context.Context) ([]string, error) { return []string{path}, nil }
	})
	app.Press("role:button Attach files")
	if got := <-calls; got.path != "/api/c/7/upload" {
		t.Fatalf("Attach files sent %+v", got)
	}
	app.WaitUntil(dockWait, func() bool { return len(a.composer.files[7]) == 1 && !a.composer.files[7][0].uploading })
	if !app.Exists("text:notes.txt") || !app.Enabled("id:composer-send") {
		t.Fatalf("the attached file is not ready to send: %q", app.Texts())
	}
	// A viewer cannot attach.
	a.hello.User.Role = "viewer"
	dockRedraw(app, a)
	if app.Exists("role:button Attach files") {
		t.Fatal("a viewer can attach files")
	}
}

// The model chip names the session's model and thinking level and changes
// either.
func TestComposerModelChip(t *testing.T) {
	app, _, calls := startComposer(t, func(a *App) {
		a.hello.Models = []pocket.Model{{Provider: "anthropic", ID: "claude-opus-5-5", Name: "Claude Opus 5.5"},
			{Provider: "anthropic", ID: "claude-sonnet-5-5", Name: "Claude Sonnet 5.5"}}
		a.view.Agent.ModelName = "Claude Opus 5.5"
		a.view.Agent.ThinkingLevel = "high"
		a.view.Agent.Levels = []string{"off", "high"}
		a.view.Agent.Model = &struct {
			Provider string `json:"provider"`
			ModelID  string `json:"modelId"`
		}{Provider: "anthropic", ModelID: "claude-opus-5-5"}
	})
	if !app.Exists("text:Claude Opus 5.5 · high") {
		t.Fatalf("the chip does not name the model: %q", app.Texts())
	}
	app.Press("id:model-chip")
	app.Press("text:anthropic")
	app.Press("text:Claude Sonnet 5.5")
	if got := <-calls; got.path != "/api/c/7/configure" {
		t.Fatalf("choosing a model sent %+v", got)
	}
}

// Plan mode shows beside the model.
func TestComposerShowsPlanMode(t *testing.T) {
	app, _, _ := startComposer(t, func(a *App) { a.view.Plan.On = true })
	if !app.Exists("text:Plan mode") {
		t.Fatalf("no plan mode: %q", app.Texts())
	}
}
