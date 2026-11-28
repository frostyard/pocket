package main

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
)

type memoryTransport func(*http.Request) (*http.Response, error)

func (f memoryTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCoreMemoryUsesPrivatePipAndMemoryEvents(t *testing.T) {
	app, a := startTeam(t)
	a.hello.Server.Extensions = []string{"pocket-memory"}
	var mu sync.Mutex
	paths := []string{}
	a.link.client.HTTP = &http.Client{Transport: memoryTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/c/77/memory" {
			return snapshotHTTP{}.RoundTrip(r)
		}
		mu.Lock()
		paths = append(paths, r.URL.RequestURI())
		mu.Unlock()
		return reply(r, `{"pendingAll":true,"lessons":[{"id":"l1","text":"Run checks","pending":true}]}`), nil
	})}
	a.loadCoreMemory()
	if a.core != nil {
		t.Fatal("ordinary session chosen without private PiP")
	}
	a.handle(pocket.Event{Name: "pip", Data: []byte(`{"id":77}`)})
	app.WaitUntil(5*time.Second, func() bool { return !a.core.loading })
	a.handle(pocket.Event{Name: "memory", Data: []byte(`{}`)})
	app.WaitUntil(5*time.Second, func() bool { return !a.core.loading })
	if a.core.data == nil || len(a.core.data.Lessons) != 1 {
		t.Fatal("pending memory missing")
	}
	mu.Lock()
	if len(paths) != 2 {
		t.Fatalf("reads %v", paths)
	}
	for _, path := range paths {
		if path != "/api/c/77/memory?pending=all" {
			t.Errorf("wrong source/query: %s", path)
		}
	}
	mu.Unlock()
	a.handle(pocket.Event{Name: "pip", Data: []byte(`null`)})
	if a.core != nil {
		t.Fatal("removed PiP retained pending lessons")
	}
}

func TestCoreMemoryRejectsOlderScopedResponse(t *testing.T) {
	app, a := startTeam(t)
	a.hello.Server.Extensions = []string{"pocket-memory"}
	a.link.client.HTTP = &http.Client{Transport: memoryTransport(func(r *http.Request) (*http.Response, error) {
		return reply(r, `{"lessons":[{"id":"l1","pending":true}]}`), nil
	})}
	a.handle(pocket.Event{Name: "pip", Data: []byte(`{"id":77}`)})
	app.WaitUntil(5*time.Second, func() bool { return !a.core.loading })
	if a.core.data != nil || a.core.err == "" {
		t.Fatal("scoped response was presented as the global queue")
	}
	a.changed()
	app.Settle()
	app.Find("text:Pi Pocket memory: This server needs an update or restart to review memory across projects.")
}

func TestCoreMemoryApprovalSendsSeenProposalAndRefreshes(t *testing.T) {
	app, a := startTeam(t)
	a.hello.Server.Extensions = []string{"pocket-memory"}
	a.core = &coreMemory{pip: 77}
	proposed := "Run the full gate"
	lesson := pocket.CoreLesson{ID: "lesson", Text: "Old text"}
	lesson.Proposal = &struct {
		Text   *string `json:"text"`
		Forget bool    `json:"forget"`
	}{Text: &proposed}
	requests := make(chan map[string]any, 1)
	a.link.client.HTTP = &http.Client{Transport: memoryTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			if r.URL.RequestURI() != "/api/c/77/memory/lesson/approve?pending=all" {
				t.Errorf("approval route: %s", r.URL)
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				return nil, err
			}
			requests <- body
			resp := reply(r, `{"error":"changed"}`)
			resp.StatusCode = 409
			return resp, nil
		}
		return reply(r, `{"pendingAll":true,"lessons":[]}`), nil
	})}
	a.reviewCoreLesson(&lesson, "approve")
	app.WaitUntil(5*time.Second, func() bool { return a.core.loaded && !a.core.loading })
	if body := <-requests; body["text"] != proposed {
		t.Fatalf("approval did not carry shown text: %v", body)
	}
	if a.core.busy[lesson.ID] {
		t.Fatal("stale approval did not release busy state")
	}
	app.Find("text:Lesson unchanged:")
}

// coreMemoryWindow is the window with only a Pi Pocket memory lesson
// waiting.
func coreMemoryWindow(t *testing.T, core *coreMemory) (*App, func(string)) {
	t.Helper()
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.hello.Server.Extensions = []string{"pocket-memory"}
		a.setSessions(nil)
		a.lessons = lessons{}
		a.desk = desk{}
		a.core = core
	})
	return a, func(s string) { t.Helper(); app.Find(s) }
}

func TestCoreMemoryInbox(t *testing.T) {
	a, find := coreMemoryWindow(t, &coreMemory{pip: 77, data: &pocket.CoreMemory{PendingAll: true, Lessons: []pocket.CoreLesson{
		{ID: "lesson", Text: "Run the full verification gate before opening a PR.", Scope: "project", ProjectName: "Example project", Pending: true}}}})
	if a.inboxCount() != 0 {
		t.Fatal("memory lessons should not count toward the urgent badge")
	}
	for _, text := range []string{"text:Lessons to review", "id:card-core:lesson", "text:\"Pi Pocket memory\"", "text:Example project",
		"text:Run the full verification gate before opening a PR.", "role:button Approve", "role:button Discard"} {
		find(text)
	}
}

// A proposal shows the change it proposes; the source session opens.
func TestCoreMemoryInboxShowsTheProposal(t *testing.T) {
	proposed := "Run make ci before a PR."
	l := pocket.CoreLesson{ID: "lesson", Text: "Run make test.", Scope: "global"}
	l.Proposal = &struct {
		Text   *string `json:"text"`
		Forget bool    `json:"forget"`
	}{Text: &proposed}
	l.From = &struct {
		ID    int    `json:"id"`
		Title string `json:"title"`
	}{ID: 4}
	_, find := coreMemoryWindow(t, &coreMemory{pip: 77, data: &pocket.CoreMemory{PendingAll: true, Lessons: []pocket.CoreLesson{l}}})
	for _, text := range []string{"text:Proposed change", "text:Run make ci before a PR.", "text:global", "role:button Open source session"} {
		find(text)
	}
}

// Without the owner's private PiP, the Inbox says how to get its lessons.
func TestCoreMemoryNoticeWithoutPip(t *testing.T) {
	_, find := coreMemoryWindow(t, nil)
	find("text:Pi Pocket memory: open your private PiP in the web app once to review its pending lessons here.")
}
