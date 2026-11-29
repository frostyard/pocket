package main

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/frostyard/pocket/internal/pocket"
)

// sentRequest is a request a fake server saw: its method, path and body.
type sentRequest struct {
	method, path string
	body         map[string]any
}

// extensionServer records the session's writes and answers its reads 404.
func extensionServer(mu *sync.Mutex, seen *[]sentRequest) http.RoundTripper {
	return inspectorRoutes(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			return withStatus(r, 404, `{}`), nil
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		*seen = append(*seen, sentRequest{r.Method, r.URL.Path, body})
		mu.Unlock()
		return reply(r, `{"taskId":3}`), nil
	})
}

// TestExtensionCommandRunsByItsID holds the fix of the MyGo client's bug:
// /team-shift went to Pi as a message, though the server runs an
// extension's command only by its id.
func TestExtensionCommandRunsByItsID(t *testing.T) {
	var mu sync.Mutex
	var seen []sentRequest
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.hello.Server.ExtensionCommands = []pocket.ExtensionCommand{{ID: "night-shift.team-shift", Name: "team-shift", Description: "The night shift"}}
		a.link.client.HTTP = &http.Client{Transport: extensionServer(&mu, &seen)}
		a.open(1)
		a.loading = 0
	})
	inspectorDo(app, a, func() { a.send("/team-shift status", "") })
	inspectorWait(t, app, func() bool { mu.Lock(); defer mu.Unlock(); return len(seen) > 0 })
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || seen[0].path != "/api/c/1/extension-commands" {
		t.Fatalf("requests %+v, want one POST to /api/c/1/extension-commands", seen)
	}
	if b := seen[0].body; b["commandId"] != "night-shift.team-shift" || b["args"] != "status" || b["requestId"] == "" {
		t.Errorf("body %v", b)
	}
}

// TestPromptKeepsTheNameOfAnExtensionCommand: a prompt template of the same
// name keeps it, as in the web app, so the text goes to Pi.
func TestPromptKeepsTheNameOfAnExtensionCommand(t *testing.T) {
	a := &App{hello: &pocket.Hello{}}
	a.hello.Server.ExtensionCommands = []pocket.ExtensionCommand{{ID: "x.review", Name: "review"}}
	if a.extensionCommand("/review") == nil {
		t.Fatal("no extension command for /review")
	}
	a.composer.prompts = []pocket.Prompt{{Name: "review"}}
	if a.extensionCommand("/review") != nil {
		t.Fatal("the prompt template did not keep its name")
	}
	if a.extensionCommand("/other") != nil {
		t.Fatal("an unknown name ran a command")
	}
}

// TestEscInADialogStopsNoRun: the shell's keys rest while a dialog covers
// the window, so Esc closes About Pocket, a dialog with no text field, and
// does not stop the run of the session shown.
func TestEscInADialogStopsNoRun(t *testing.T) {
	var mu sync.Mutex
	var seen []sentRequest
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: extensionServer(&mu, &seen)}
		a.open(1)
		a.loading = 0
		a.view.Conversation.ID = 1
		a.view.Live.Busy = true
	})
	inspectorDo(app, a, func() { a.ui.infoOpen.Set("about") })
	app.Find("text:A desktop home for your Pi Pocket agents.")
	app.Key("Escape")
	app.Settle()
	mu.Lock()
	defer mu.Unlock()
	for _, r := range seen {
		if r.method == http.MethodPost {
			t.Errorf("Esc in the dialog sent %s %s", r.method, r.path)
		}
	}
}
