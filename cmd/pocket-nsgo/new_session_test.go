package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

// createdRoute answers New Session's route with answer, and every other
// route as the fixture does.
func createdRoute(t *testing.T, bodies chan<- map[string]any, answer func(r *http.Request, body map[string]any) *http.Response) http.RoundTripper {
	return sessionToolsHTTP(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/sessions" {
			return snapshotHTTP{}.RoundTrip(r)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		bodies <- body
		return answer(r, body), nil
	})
}

func TestNewSessionPromptsBeforeSending(t *testing.T) {
	app, a := startTeam(t)
	a.hello.Server.DefaultCwd = "/home/team/projects/example"
	bodies := make(chan map[string]any, 1)
	a.link.client.HTTP = &http.Client{Transport: createdRoute(t, bodies, func(r *http.Request, _ map[string]any) *http.Response {
		t.Errorf("request before creation: %s", r.URL)
		return reply(r, `{}`)
	})}
	app.Key("ctrl+n")
	if a.newSessionDraft == nil || a.newSessionDraft.cwd != a.hello.Server.DefaultCwd {
		t.Fatal("server default not offered")
	}
	app.Find("text:Choose a working directory on the Pi Pocket server.")
	app.Find("text:Leave empty to use the server's default directory.")
	field := app.Find("label:Working directory")
	if !field.Focused {
		t.Fatal("directory input did not take focus")
	}
	if field.Text != "/home/team/projects/example" {
		t.Fatalf("the field shows %q", field.Text)
	}
	app.Press("role:button Cancel")
	if a.newSessionDraft.open || app.Exists("label:Working directory") {
		t.Fatal("cancel kept the dialog open")
	}
	shown(app, a, func() { a.newSession("/home/team/projects/another") })
	if a.newSessionDraft.cwd != "/home/team/projects/another" || app.Find("label:Working directory").Text != "/home/team/projects/another" {
		t.Fatal("source session directory not offered")
	}
}

func TestNewSessionEditsDirectoryAndPreservesServerError(t *testing.T) {
	app, a := startTeam(t)
	bodies := make(chan map[string]any, 2)
	a.link.client.HTTP = &http.Client{Transport: createdRoute(t, bodies, func(r *http.Request, body map[string]any) *http.Response {
		if body["cwd"] == "/missing" {
			resp := reply(r, `{"error":"Directory does not exist"}`)
			resp.StatusCode = http.StatusBadRequest
			return resp
		}
		return reply(r, `{"id":99}`)
	})}
	shown(app, a, func() { a.newSession("/home/team/projects/example") })
	app.Clear("label:Working directory")
	app.Type("label:Working directory", "/missing")
	app.Submit("label:Working directory")
	app.WaitUntil(wait, func() bool { return a.newSessionDraft.err != "" })
	if got := (<-bodies)["cwd"]; got != "/missing" {
		t.Fatalf("sent cwd %v", got)
	}
	app.Find("text:Directory does not exist")
	if !a.newSessionDraft.open || a.newSessionDraft.cwd != "/missing" || app.Find("label:Working directory").Text != "/missing" {
		t.Fatal("failed creation did not retain the path and show the error")
	}
	// Correct the rejected directory, then explicitly create the session again.
	app.Clear("label:Working directory")
	app.Type("label:Working directory", "/home/team/projects/example")
	app.Press("role:button Create session")
	app.WaitUntil(wait, func() bool { return a.current == 99 })
	if got := (<-bodies)["cwd"]; got != "/home/team/projects/example" {
		t.Fatalf("sent cwd %v", got)
	}
	if a.newSessionDraft.open || app.Exists("label:Working directory") {
		t.Fatal("successful creation left the form open")
	}
}

func TestNewSessionDefaultAndDismissedPendingCreation(t *testing.T) {
	app, a := startTeam(t)
	entered, release := make(chan struct{}), make(chan struct{})
	a.link.client.HTTP = &http.Client{Transport: sessionToolsHTTP(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/sessions" {
			return snapshotHTTP{}.RoundTrip(r)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if _, ok := body["cwd"]; ok {
			t.Error("empty directory did not defer to server default")
		}
		close(entered) // a duplicate POST fails this test
		<-release
		return reply(r, `{"id":99}`), nil
	})}
	shown(app, a, func() { a.newSession("") })
	f := a.newSessionDraft
	app.Press("role:button Create session")
	<-entered
	app.Find("text:Creating…")
	if app.Enabled("role:button Create session") || app.Enabled("label:Working directory") {
		t.Fatal("the dialog takes input while it creates the session")
	}
	a.createSession(f)
	shown(app, a, func() { f.open = false }) // Escape can dismiss a modal while its request finishes.
	shown(app, a, func() { a.newSession("/different") })
	if a.newSessionDraft != f || !f.open {
		t.Fatal("a second dialog replaced a pending creation")
	}
	shown(app, a, func() { f.open = false })
	close(release)
	app.WaitUntil(wait, func() bool { return !f.busy })
	if a.current != 0 {
		t.Fatal("dismissed creation moved navigation")
	}
	app.Find("text:Created session 99")
}
