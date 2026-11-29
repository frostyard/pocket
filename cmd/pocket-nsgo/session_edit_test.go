package main

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/frostyard/pocket/internal/pocket"
)

// Rename and Archive show at once, and every view built from the session
// list (the sidebar's titles, the Inbox, the Desk's thread matches) shows
// the change with them; a failed write puts the session back in all of
// them (#150).

// sessionEditApp is a window with sessions 7 and 8 and a Desk thread named
// "release notes", whose writes to sessions answer status.
func sessionEditApp(t *testing.T, status int) (*App, *uiLoop, *pocket.DeskThread, *atomic.Int32) {
	t.Helper()
	var served atomic.Int32
	a, loop := requestApp(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/sessions/7" {
			defer served.Add(1)
			return withStatus(r, status, `{}`), nil
		}
		return withStatus(r, http.StatusNotFound, `{}`), nil
	})
	a.setSessions([]pocket.Session{
		{ID: 7, Title: "Session", Waiting: true},
		{ID: 8, Title: "Other work"},
	})
	a.desk.view = &pocket.DeskView{Threads: []pocket.DeskThread{{ID: "T1", Title: "release notes"}}}
	return a, loop, &a.desk.view.Threads[0], &served
}

// sessionEditSettle waits for the write's answer: a refused one until it
// puts the session back, an accepted one until the server answered.
func sessionEditSettle(t *testing.T, a *App, loop *uiLoop, served *atomic.Int32, refused func() bool, status int) {
	t.Helper()
	if status != http.StatusOK {
		loop.RunUntil(t, refused)
		return
	}
	loop.RunUntil(t, func() bool { return served.Load() == 1 })
	loop.Flush()
}

// inboxHas reports whether the Inbox holds session id's approval.
func inboxHas(a *App, id int) bool {
	for _, it := range a.inboxItems() {
		if it.session != nil && it.session.ID == id {
			return true
		}
	}
	return false
}

func TestSessionEditRenameUpdatesDerivedViews(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		final  string
	}{
		{"accepted", http.StatusOK, "release notes"},
		{"refused", http.StatusInternalServerError, "Session"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, loop, thread, served := sessionEditApp(t, tc.status)
			if a.sessionForThread(thread) != nil {
				t.Fatal("the thread matches a session before the rename")
			}
			a.rename(7, "release notes")
			if s := a.sessionForThread(thread); s == nil || s.ID != 7 {
				t.Fatalf("the renamed session does not match its thread at once: %+v", s)
			}
			sessionEditSettle(t, a, loop, served, func() bool { return a.byID[7].Title == "Session" }, tc.status)
			if got := a.byID[7].Title; got != tc.final {
				t.Fatalf("session 7 is %q, want %q", got, tc.final)
			}
			if s := a.sessionForThread(thread); (s != nil) != (tc.final == "release notes") {
				t.Fatalf("the thread's match %+v disagrees with the title %q", s, tc.final)
			}
			if got := a.derivedData().titles[0]; got != strings.ToLower(tc.final) {
				t.Fatalf("the sidebar's titles hold %q, want %q", got, tc.final)
			}
		})
	}
}

func TestSessionEditArchiveUpdatesDerivedViews(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		archived bool
	}{
		{"accepted", http.StatusOK, true},
		{"refused", http.StatusInternalServerError, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, loop, _, served := sessionEditApp(t, tc.status)
			if !inboxHas(a, 7) {
				t.Fatal("the Inbox does not hold session 7's approval")
			}
			a.archive(7, true)
			if inboxHas(a, 7) {
				t.Fatal("the archived session stays in the Inbox")
			}
			sessionEditSettle(t, a, loop, served, func() bool { return !a.byID[7].Archived }, tc.status)
			if a.byID[7].Archived != tc.archived {
				t.Fatalf("session 7 archived %v, want %v", a.byID[7].Archived, tc.archived)
			}
			if inboxHas(a, 7) == tc.archived {
				t.Fatalf("the Inbox disagrees with archived %v", tc.archived)
			}
		})
	}
}

func TestSessionEditPendingRenameKeepsConfirmedState(t *testing.T) {
	for _, snapshot := range []bool{false, true} {
		a, loop, _, served := sessionEditApp(t, http.StatusInternalServerError)
		a.rename(7, "First")
		a.rename(7, "Second")
		if got := a.byID[7].Title; got != "First" {
			t.Fatalf("pending title %q", got)
		}
		want := "Session"
		if snapshot {
			want = "First"
			a.setSessions([]pocket.Session{{ID: 7, Title: want}})
		}
		loop.RunUntil(t, func() bool { return len(a.sessionEdits) == 0 })
		if got := a.byID[7].Title; got != want || served.Load() != 1 {
			t.Fatalf("title %q, writes %d, want %q and one write", got, served.Load(), want)
		}
	}
}
