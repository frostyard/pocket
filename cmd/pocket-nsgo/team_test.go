package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// sent is a request a test's routes saw.
type sent struct {
	method, path string
	body         map[string]any
}

// routes answers a test's requests: POSTs with {}, the rest with 404, as
// the fixture's server does; it records what it saw.
type routes struct {
	mu   sync.Mutex
	seen []sent
}

func (r *routes) RoundTrip(req *http.Request) (*http.Response, error) {
	s := sent{method: req.Method, path: req.URL.Path}
	if req.Body != nil {
		data, _ := io.ReadAll(req.Body)
		_ = json.Unmarshal(data, &s.body)
	}
	r.mu.Lock()
	r.seen = append(r.seen, s)
	r.mu.Unlock()
	if req.Method == http.MethodPost {
		return reply(req, `{}`), nil
	}
	return snapshotHTTP{}.RoundTrip(req)
}

// find is the first request to path by method, or nil.
func (r *routes) find(method, path string) *sent {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.seen {
		if r.seen[i].method == method && r.seen[i].path == path {
			s := r.seen[i]
			return &s
		}
	}
	return nil
}

// count counts the requests to path by method.
func (r *routes) count(method, path string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, s := range r.seen {
		if s.method == method && s.path == path {
			n++
		}
	}
	return n
}

// TestTeamPaneShowsLessonsAndRoster goes to Team: the lessons waiting, a
// changed one with its old and new text, the roster, and a failed read
// of the lessons as an error with Try again over the lessons read before.
func TestTeamPaneShowsLessonsAndRoster(t *testing.T) {
	app, a := startTeam(t)
	app.Press("id:place-team")
	app.Find("text:Your team")
	app.Find("text:4 agents · 2 lessons to review")
	app.Find("id:lessons-to-review >> text:Lessons to review")
	app.Find("id:lesson-l1 >> text:The nsl CI matrix needs the arm64 runner label.")
	app.Find("id:lesson-l1 >> role:button Approve")
	app.Find("id:lesson-l1 >> role:button Discard")
	app.Find("id:lesson-l1 >> role:button Edit")
	app.Find("id:lesson-l1 >> role:button Where it came from")
	app.Find("id:lesson-l1 >> text:new")
	// A change to an approved lesson shows its old text and its new one,
	// and cannot be edited.
	app.Find("id:lesson-l2 >> text:Run make test before reporting done.")
	app.Find("id:lesson-l2 >> text:Run make ci, not just make test, before reporting done.")
	app.Find("id:lesson-l2 >> text:change")
	if app.Exists("id:lesson-l2 >> role:button Edit") {
		t.Error("a change waiting can be edited")
	}
	app.Find("id:roster-duncan >> text:Duncan")
	app.Find("id:roster-duncan >> text:2 repositories · 1 lesson")
	app.Find("id:roster-duncan >> text:2 to review")
	app.Find("id:roster-odrade")
	app.Find("id:roster-irulan")
	app.Find("id:roster-sheeana")
	// The fixture's server answers 404: the read fails, and the lessons
	// read before stay under the error.
	app.WaitFor("text:Reading the agents' lessons", wait)
	app.Find("id:team >> role:button Try again")
	app.Find("id:lesson-l1")
	app.Press("id:roster-duncan")
	if a.selected != agentKey("duncan") {
		t.Errorf("the roster card opened %q", a.selected)
	}
}

// TestTeamReadFailureStaysUntilTryAgain checks that a failed read of the
// lessons is not read again by the views, and that Try again reads them.
func TestTeamReadFailureStaysUntilTryAgain(t *testing.T) {
	r := &routes{}
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: r}
		a.lessons = lessons{}
		a.selected = "x:team"
	})
	app.WaitFor("text:Reading the agents' lessons", wait)
	app.Post(a.changed)
	app.Settle()
	if n := r.count(http.MethodGet, "/api/x/team/memory"); n != 1 {
		t.Fatalf("the lessons were read %d times, want once", n)
	}
	app.Press("id:team >> role:button Try again")
	app.WaitUntil(wait, func() bool { return r.count(http.MethodGet, "/api/x/team/memory") == 2 && !a.lessons.loading })
}

// TestLessonActionsSendTheirAct approves a lesson and edits another.
func TestLessonActionsSendTheirAct(t *testing.T) {
	r := &routes{}
	app, _ := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: r}
		a.selected = "x:team"
	})
	app.Press("id:lesson-l2 >> role:button Approve")
	app.WaitUntil(wait, func() bool { return r.find(http.MethodPost, "/api/x/team/memory/duncan/l2") != nil })
	if s := r.find(http.MethodPost, "/api/x/team/memory/duncan/l2"); s.body["action"] != "approve" || s.body["expected"] == nil {
		t.Errorf("approve sent %v", s.body)
	}
	app.Press("id:lesson-l1 >> role:button Edit")
	app.Find("id:lesson-l1 >> role:button Cancel")
	app.Clear("id:lesson-edit-l1")
	app.Type("id:lesson-edit-l1", "The nsl CI matrix needs arm64.")
	app.Press("id:lesson-l1 >> role:button Save")
	app.WaitUntil(wait, func() bool { return r.find(http.MethodPost, "/api/x/team/memory/duncan/l1") != nil })
	if s := r.find(http.MethodPost, "/api/x/team/memory/duncan/l1"); s.body["action"] != "edit" || s.body["text"] != "The nsl CI matrix needs arm64." {
		t.Errorf("edit sent %v", s.body)
	}
}

// TestAgentLessonsForgetEditAndAdd draws an agent's lessons: the count
// against the limit, Edit and Forget of an approved one, and a lesson of
// the owner's to add, whose field empties once it is added.
func TestAgentLessonsForgetEditAndAdd(t *testing.T) {
	r := &routes{}
	app, _ := startArtifactPart(t, func(a *App) { a.link.client.HTTP = &http.Client{Transport: r} }, func(a *App, cx *core.Scope) core.Node {
		return a.agentLessons(cx, "duncan")
	})
	app.Find("text:Lessons")
	app.Find("text:1 of 40")
	app.Find("text:What Duncan remembers in every session.")
	app.Find("id:lesson-l3 >> role:button Edit")
	app.Press("id:lesson-l3 >> role:button Forget")
	app.WaitUntil(wait, func() bool { return r.find(http.MethodPost, "/api/x/team/memory/duncan/l3") != nil })
	if s := r.find(http.MethodPost, "/api/x/team/memory/duncan/l3"); s.body["action"] != "forget" {
		t.Errorf("forget sent %v", s.body)
	}
	if app.Enabled("role:button Add") {
		t.Error("Add is enabled with no lesson")
	}
	app.Type("id:lesson-new-duncan", "Tag releases with svu.")
	app.Press("role:button Add")
	app.WaitUntil(wait, func() bool { return r.find(http.MethodPost, "/api/x/team/memory/duncan") != nil })
	if s := r.find(http.MethodPost, "/api/x/team/memory/duncan"); s.body["text"] != "Tag releases with svu." {
		t.Errorf("add sent %v", s.body)
	}
	app.WaitUntil(wait, func() bool { return app.Find("id:lesson-new-duncan").Text == "" })
}

// TestAgentAvatarSaysRepositoriesOnHover hovers an agent's avatar: its
// card says its role, model, home and repositories.
func TestAgentAvatarSaysRepositoriesOnHover(t *testing.T) {
	app, _ := startArtifactPart(t, nil, func(a *App, cx *core.Scope) core.Node {
		return a.agentAvatar(cx, "duncan", 32)
	})
	app.Hover("id:avatar-duncan")
	app.Advance(2 * time.Second)
	for _, want := range []string{"Duncan · Specialist", "anthropic/claude-sonnet-5-5", "Home: ~/agents/duncan", "Repositories:", "frostyard/nsl", "frostyard/snow"} {
		if !app.Exists(`text:"` + want + `"`) {
			t.Errorf("hovering Duncan does not say %q: %q", want, strings.Join(app.Texts(), " | "))
		}
	}
}

// startTeamDesktop is startTeam on a desktop, where a hover card opens
// for the pointer resting on it.
func startTeamDesktop(t *testing.T) *nsgotest.App {
	t.Helper()
	opts := testOptions(t)
	opts.ready = teamFixture
	return nsgotest.Start(t, func(cx *core.Scope) core.Node { return rootWith(opts)(cx) }, nsgotest.Size(1440, 900), nsgotest.Idiom(core.IdiomDesktop))
}

// TestRosterCardSaysRepositoriesOnHover hovers an agent on the Team page.
func TestRosterCardSaysRepositoriesOnHover(t *testing.T) {
	app := startTeamDesktop(t)
	app.Press("id:place-team")
	app.Hover("id:roster-duncan")
	app.Advance(2 * time.Second)
	app.Find(`text:"frostyard/nsl"`)
}
