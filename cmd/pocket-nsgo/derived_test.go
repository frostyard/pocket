package main

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/frostyard/pocket/internal/pocket"
)

// derivedLargeInbox gives a 500 sessions and a Desk of 100 threads, each
// with an ask: the Inbox at its largest.
func derivedLargeInbox(a *App) {
	teamFixture(a)
	list := make([]pocket.Session, 500)
	for i := range list {
		list[i] = pocket.Session{ID: i + 1, Title: fmt.Sprintf("Agent: work item %04d", i), Cwd: "/home/team/agents/duncan", Busy: i%10 == 0}
	}
	a.setSessions(list)
	a.desk.view = &pocket.DeskView{Threads: make([]pocket.DeskThread, 100)}
	for i := range a.desk.view.Threads {
		a.desk.view.Threads[i] = pocket.DeskThread{ID: fmt.Sprintf("T%d", i), Title: fmt.Sprintf("work item %04d", i), State: "open", Agents: []string{"duncan"},
			Asks: []pocket.DeskAsk{{ID: fmt.Sprintf("T%da", i), Text: "Review the result", Options: []string{"Done", "Later"}}}}
	}
}

// derivedStart starts the window on setup and returns a way to run steps
// on its UI thread.
func derivedStart(tb testing.TB, setup func(a *App)) (*nsgotest.App, *App, func(func())) {
	tb.Helper()
	var got *App
	opts := testOptions(tb)
	opts.ready = func(a *App) { got = a; setup(a) }
	app := nsgotest.Start(tb, func(cx *core.Scope) core.Node { return rootWith(opts)(cx) }, nsgotest.Size(1360, 860), nsgotest.Idiom(core.IdiomDesktop))
	do := func(fn func()) {
		app.Post(fn)
		app.Settle()
	}
	return app, got, do
}

// BenchmarkInboxFrame500Sessions100Threads measures the window drawing the
// Inbox again after a change of the state, at its largest.
func BenchmarkInboxFrame500Sessions100Threads(b *testing.B) {
	app, a, _ := derivedStart(b, derivedLargeInbox)
	app.Settle()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		app.Post(func() { a.invalidateDerived(); a.changed() })
		app.Settle()
	}
}

// BenchmarkInboxDerived500Sessions100Threads measures the derived data the
// Inbox and the navigation read, at its largest.
func BenchmarkInboxDerived500Sessions100Threads(b *testing.B) {
	_, a, do := derivedStart(b, derivedLargeInbox)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		do(func() {
			a.inboxCount()
			a.inboxItems()
			a.inboxItems()
			for i := range a.desk.view.Threads {
				a.sessionForThread(&a.desk.view.Threads[i])
			}
		})
	}
}

func TestDerivedReusesAndInvalidatesSources(t *testing.T) {
	app, a, do := derivedStart(t, teamFixture)
	do(func() {
		first := a.derivedData()
		items := a.inboxItems()
		if a.derivedData() != first || &a.inboxItems()[0] != &items[0] {
			t.Fatal("unchanged sources rebuilt")
		}
		a.setSessions([]pocket.Session{{ID: 7, Title: "work item", Waiting: true}})
		if a.derivedData() == first || a.derivedData().waiting != 1 {
			t.Fatal("session update stayed cached")
		}
		first = a.derivedData()
		a.handle(pocket.Event{Name: "peek", Data: []byte(`{"conversationId":7}`)})
		if a.derivedData() == first {
			t.Fatal("peek did not invalidate")
		}
		a.desk.view = &pocket.DeskView{Threads: []pocket.DeskThread{{ID: "T7", Title: "work item", State: "open"}}}
		thread := &a.desk.view.Threads[0]
		if a.sessionForThread(thread) != a.byID[7] {
			t.Fatal("thread did not match")
		}
		a.setSessions([]pocket.Session{{ID: 8, Title: "different"}})
		if a.sessionForThread(thread) != nil {
			t.Fatal("thread held old session pointer")
		}
	})
	// Network completions can replace Desk, roster, lessons or core memory.
	var first *derived
	done := false
	do(func() {
		a.link.client.HTTP = &http.Client{Transport: snapshotHTTP{}}
		first = a.derivedData()
		a.request("fixture source update", func(context.Context, *pocket.Client) error { return nil }, func(error) {
			a.desk.view = &pocket.DeskView{Threads: []pocket.DeskThread{{ID: "T8", Asks: []pocket.DeskAsk{{ID: "T8a", Text: "new ask"}}}}}
			done = true
		})
	})
	app.WaitUntil(wait, func() bool { return done })
	do(func() {
		if a.derivedData() == first {
			t.Fatal("request completion stayed cached")
		}
		found := false
		for _, it := range a.inboxItems() {
			if it.key == "a:T8a" {
				found = true
			}
		}
		if !found {
			t.Fatal("new Desk ask missing")
		}
	})
}

func TestDerivedUnreadExpiryAndSeen(t *testing.T) {
	_, a, do := derivedStart(t, teamFixture)
	do(func() {
		now := time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
		a.opts.Now = func() time.Time { return now }
		a.setSessions([]pocket.Session{{ID: 7, EndedAt: pocket.Millis(now.Add(-30*24*time.Hour + time.Second).UnixMilli())}})
		if a.stateOf(a.byID[7]) != stateFresh {
			t.Fatal("new unread not fresh")
		}
		first := a.derivedData()
		now = now.Add(time.Second)
		if a.stateOf(a.byID[7]) != stateSeen || a.derivedData() == first {
			t.Fatal("30-day freshness did not expire")
		}
		a.setSessions([]pocket.Session{{ID: 7, EndedAt: pocket.Millis(now.Add(-time.Minute).UnixMilli()), Failed: true}})
		if a.stateOf(a.byID[7]) != stateFailed {
			t.Fatal("failure missing")
		}
		a.markSeen(7)
		if a.stateOf(a.byID[7]) != stateSeen {
			t.Fatal("seen mark stayed cached")
		}
	})
}

func TestDerivedCurrentViewWinsOverList(t *testing.T) {
	_, a, do := derivedStart(t, teamFixture)
	do(func() {
		a.current = 7
		a.setSessions([]pocket.Session{{ID: 7, Waiting: true}})
		a.view.Conversation.ID = 7
		a.view.Live.Busy = true
		a.view.Rev++
		if a.stateOf(a.byID[7]) != stateWorking {
			t.Fatal("view did not override list")
		}
		a.view.Live.Busy = false
		a.view.LiveRev++
		if a.stateOf(a.byID[7]) != stateSeen {
			t.Fatal("live revision stayed cached")
		}
	})
}

// benchmarkPeeks measures the window taking a step of a busy session's
// peek, the stream's most frequent event, while place shows, at its
// largest. Headless, nsgotest checks each commit with a full layout of
// every view, which the app does not pay: compare runs of it, and read no
// absolute time from it.
func benchmarkPeeks(b *testing.B, place string) {
	app, a, do := derivedStart(b, derivedLargeInbox)
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		return withStatus(r, http.StatusServiceUnavailable, `{"error":"offline"}`), nil
	})}
	do(func() { a.goPlace(place); a.changed() })
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		ev := pocket.Event{Name: "peek", Data: fmt.Appendf(nil, `{"conversationId":%d,"lines":[{"kind":"text","text":"step %d"}]}`, 1+10*(i%50), i)}
		i++
		app.Post(func() { a.handle(ev); a.changed() })
		app.Settle()
	}
}

// BenchmarkMotionPeek500Sessions100Threads is a peek while In motion shows.
func BenchmarkMotionPeek500Sessions100Threads(b *testing.B) { benchmarkPeeks(b, "x:motion") }

// BenchmarkInboxPeek500Sessions100Threads is a peek while the Inbox shows.
func BenchmarkInboxPeek500Sessions100Threads(b *testing.B) { benchmarkPeeks(b, "x:inbox") }
