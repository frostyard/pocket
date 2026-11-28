package main

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

type deskFileTransport func(*http.Request) (*http.Response, error)

func (f deskFileTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDeskPathReferencesMatchWebRules(t *testing.T) {
	for _, path := range []string{"reports/2026-11-05-intake-go-live/502-check.md", "desk/T1.md", "plans/T560/plan.md", "decisions/next.md"} {
		if !deskPath(path) {
			t.Errorf("valid path rejected: %s", path)
		}
		for _, pair := range [][2]string{
			{"Read " + path + ".", "Read [" + path + "](deskfile:" + path + ")."},
			{"Read `" + path + "`.", "Read [`" + path + "`](deskfile:" + path + ")."},
			{"Read [the plan](" + path + ").", "Read [the plan](deskfile:" + path + ")."},
		} {
			if got := linkDeskPaths(pair[0]); got != pair[1] {
				t.Errorf("linkDeskPaths(%q)=%q, want %q", pair[0], got, pair[1])
			}
		}
	}
	for _, bad := range []string{"reports/../x.md", "/etc/passwd.md", "reports/.hidden.md", "reports/x.txt", "reports//x.md", "reports/x%2f..%2fx.md", "reports/" + strings.Repeat("a", 200) + ".md"} {
		if deskPath(bad) {
			t.Errorf("invalid path accepted: %s", bad)
		}
		for _, text := range []string{"See " + bad + " now", "See `" + bad + "` now", "See [it](" + bad + ") now"} {
			if linkDeskPaths(text) != text {
				t.Errorf("invalid reference rewritten: %q", text)
			}
		}
	}
	for _, text := range []string{"```\nreports/x.md\n```", "`cat reports/x.md`", "https://example.org/reports/x.md"} {
		if linkDeskPaths(text) != text {
			t.Errorf("code/URL rewritten: %q", text)
		}
	}
	linked := linkDeskPaths("reports/x.md")
	if linkDeskPaths(linked) != linked {
		t.Fatal("links are not idempotent")
	}
}

// A Desk file reads into the read-only dialog; an error closes it and says
// why in a toast.
func TestDeskFileReadAndErrors(t *testing.T) {
	for _, status := range []int{200, 400, 404} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			app, a := startTeam(t)
			a.link.client.HTTP = &http.Client{Transport: deskFileTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/api/x/desk/file" {
					return snapshotHTTP{}.RoundTrip(r)
				}
				if r.Method != "GET" || r.URL.Query().Get("path") != "reports/x.md" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				resp := reply(r, `{"text":"# A report","error":"No file"}`)
				resp.StatusCode = status
				return resp, nil
			})}
			a.followLink("deskfile:reports/x.md")
			a.changed()
			app.WaitUntil(5*time.Second, func() bool { return !a.deskFile.loading })
			if status == 200 {
				if a.deskFile.text != "# A report" || !a.deskFile.open {
					t.Fatal("report not shown")
				}
				app.Find("id:desk-file")
				app.Find("text:A report")
				app.Press("role:button Close")
				app.WaitForGone("id:desk-file", 5*time.Second)
			} else {
				if a.deskFile.open {
					t.Fatal("file error did not close the reader")
				}
				app.Find("text:Could not read reports/x.md")
				if app.Exists("id:desk-file") {
					t.Fatal("the reader still shows")
				}
			}
		})
	}
}

func TestDeskFileRejectsInvalidPathsBeforeRequest(t *testing.T) {
	app, a := startTeam(t)
	a.link.client.HTTP = &http.Client{Transport: deskFileTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/x/desk/file" {
			t.Errorf("invalid path sent to %s", r.URL)
		}
		return snapshotHTTP{}.RoundTrip(r)
	})}
	a.followLink("deskfile:reports/../secret.md")
	a.changed()
	app.Settle()
	if a.deskFile != nil {
		t.Fatal("invalid path reached the file reader")
	}
	app.Find("text:Not a Desk Markdown file path")
}

// The reader shows the file's Markdown, read-only, with Close; a Desk path
// in it is a link to another file.
func TestDeskFileDialogShowsTheFile(t *testing.T) {
	app, a := startTeam(t)
	a.deskFile = &deskFile{open: true, path: "reports/build/README.md", text: "# Build report\n\nAll checks passed.\n\n- Tests passed\n- Packages built\n\nRead plans/build.md for the plan."}
	a.changed()
	app.Settle()
	app.Find("id:desk-file")
	for _, text := range []string{"reports/build/README.md", "Build report", "All checks passed.", "plans/build.md"} {
		app.Find("text:" + text)
	}
	app.Find("role:button Close")
	a.deskFile = &deskFile{open: true, loading: true, path: "reports/x.md"}
	a.changed()
	app.Settle()
	app.Find("text:Reading…")
}
