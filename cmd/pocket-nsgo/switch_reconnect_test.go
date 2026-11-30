package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
)

// fakeStreams serves /api/events as one pipe per connection, and holds
// each /api/switch until the test answers it.
type fakeStreams struct {
	streams  chan *fakeStream
	switches chan fakeSwitch
}

type fakeSwitch struct {
	body   []byte
	answer chan error
}

type fakeStream struct {
	query string
	w     *io.PipeWriter
}

func (s *fakeStream) send(t *testing.T, name, data string) {
	t.Helper()
	if _, err := fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", name, data); err != nil {
		t.Fatal(err)
	}
}

func newFakeStreams() *fakeStreams {
	return &fakeStreams{streams: make(chan *fakeStream, 4), switches: make(chan fakeSwitch, 4)}
}

func (f *fakeStreams) transport(r *http.Request) (*http.Response, error) {
	switch r.URL.Path {
	case "/api/events":
		pr, pw := io.Pipe()
		go func() {
			<-r.Context().Done()
			_ = pr.CloseWithError(r.Context().Err())
		}()
		f.streams <- &fakeStream{query: r.URL.RawQuery, w: pw}
		resp := reply(r, "")
		resp.Header.Set("Content-Type", "text/event-stream")
		resp.Body = pr
		return resp, nil
	case "/api/switch":
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		sw := fakeSwitch{body: body, answer: make(chan error, 1)}
		f.switches <- sw
		select {
		case err := <-sw.answer:
			if err != nil {
				return nil, err
			}
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	return reply(r, `{}`), nil
}

func (f *fakeStreams) next(t *testing.T, loop *uiLoop) *fakeStream {
	t.Helper()
	var s *fakeStream
	loop.RunUntil(t, func() bool {
		select {
		case s = <-f.streams:
			return true
		default:
			return false
		}
	})
	return s
}

func (f *fakeStreams) nextSwitch(t *testing.T, loop *uiLoop) fakeSwitch {
	t.Helper()
	var sw fakeSwitch
	loop.RunUntil(t, func() bool {
		select {
		case sw = <-f.switches:
			return true
		default:
			return false
		}
	})
	return sw
}

const fullView7 = `{"full":true,"conversation":{"id":7},"entries":[{"id":1,"kind":"user","text":"hi"}],"order":[1],"live":{"busy":false},"approvals":[]}`

// connectAndSwitch opens a first connection, then starts a switch to
// session 7 that the server has taken but not yet confirmed on the stream.
func connectAndSwitch(t *testing.T) (*App, *uiLoop, *fakeStreams, *fakeStream, chan error) {
	t.Helper()
	f := newFakeStreams()
	a, loop := requestApp(t, f.transport)
	a.link.tab = "tab"
	a.conn.State = connConnecting
	a.reconnectNow()
	t.Cleanup(func() { loop.Post(a.disconnect); loop.Flush() })
	first := f.next(t, loop)
	first.send(t, "hello", `{"connection":"c1"}`)
	loop.RunUntil(t, func() bool { return a.link.streamID == "c1" })
	a.loading = 7
	a.switchTo(7)
	if a.link.switching == 0 {
		t.Fatal("a switch on an open connection must gate the session left")
	}
	answer := f.nextSwitch(t, loop).answer
	return a, loop, f, first, answer
}

// acceptsReplacement checks that the replacement connection's full view
// of the current session shows, though the old switch never got its
// acknowledgment.
func acceptsReplacement(t *testing.T, a *App, loop *uiLoop, s *fakeStream, id string) {
	t.Helper()
	if !strings.Contains(s.query, "c=7") {
		t.Fatalf("the replacement connection must name session 7: %q", s.query)
	}
	s.send(t, "hello", `{"connection":"`+id+`"}`)
	s.send(t, "view", fullView7)
	loop.RunUntil(t, func() bool { return a.link.streamID == id && a.view.Conversation.ID == 7 })
	if a.link.switching != 0 || len(a.view.Rows()) != 1 || a.loading != 0 {
		t.Fatalf("the replacement view was gated: switching %d rows %d loading %d", a.link.switching, len(a.view.Rows()), a.loading)
	}
}

// lateSwitchFailureIgnored answers the old switch with an error after the
// connection it named was replaced: it must not reconnect again. The
// callback logs either way, so the test waits for it, not for a time.
func lateSwitchFailureIgnored(t *testing.T, a *App, loop *uiLoop, f *fakeStreams, answer chan error) {
	t.Helper()
	gen := a.link.gen
	answer <- errors.New("connection gone")
	loop.RunUntil(t, func() bool {
		return len(linesWith(a, "superseded session switch")) > 0 || len(linesWith(a, "Switching sessions failed")) > 0
	})
	if a.link.gen != gen || len(linesWith(a, "Switching sessions failed")) > 0 {
		t.Fatal("a late switch failure from a replaced connection reconnected the link")
	}
	select {
	case <-f.streams:
		t.Fatal("a late switch failure opened another connection")
	default:
	}
}

// reconnectModes lose the connection (or the sign-in) in each way the
// issue names, and return the replacement stream.
var reconnectModes = []struct {
	name   string
	reopen func(t *testing.T, a *App, loop *uiLoop, f *fakeStreams, first *fakeStream, timers *[]func()) *fakeStream
}{
	{"automatic", func(t *testing.T, a *App, loop *uiLoop, f *fakeStreams, first *fakeStream, timers *[]func()) *fakeStream {
		_ = first.w.Close() // the stream drops before "switched" arrives
		loop.RunUntil(t, func() bool { return len(*timers) == 1 })
		(*timers)[0]()
		return f.next(t, loop)
	}},
	{"manual", func(t *testing.T, a *App, loop *uiLoop, f *fakeStreams, _ *fakeStream, _ *[]func()) *fakeStream {
		a.reconnectNow()
		return f.next(t, loop)
	}},
	{"sign-in-again", func(t *testing.T, a *App, loop *uiLoop, f *fakeStreams, _ *fakeStream, _ *[]func()) *fakeStream {
		a.signedOut("signed out")
		if a.link.switching != 0 {
			t.Fatal("signing out must forget the pending switch")
		}
		client, err := pocket.NewClient("https://example.org", "new-test")
		if err != nil {
			t.Fatal(err)
		}
		client.HTTP = &http.Client{Transport: routeTransport(f.transport)}
		a.link.client = client
		a.current, a.loading = 7, 7
		a.reconnectNow()
		return f.next(t, loop)
	}},
}

// TestReconnectSelectionBeforeHello checks that hello switches to the session chosen while connecting.
func TestReconnectSelectionBeforeHello(t *testing.T) {
	f := newFakeStreams()
	a, loop := requestApp(t, f.transport)
	t.Cleanup(func() { loop.Post(a.disconnect); loop.Flush() })
	loop.Post(func() {
		a.link.tab = "tab"
		a.setSessions([]pocket.Session{{ID: 1}, {ID: 7}})
		a.conn.State = connConnected
		a.open(1)
		a.reconnectNow()
	})
	first := f.next(t, loop)
	if !strings.Contains(first.query, "c=1") {
		t.Fatalf("the connection must name session 1: %q", first.query)
	}
	loop.Post(func() { a.open(7) })
	loop.Flush()
	if a.link.switching != 0 {
		t.Fatal("a selection before hello must wait for the connection ID")
	}
	select {
	case <-f.switches:
		t.Fatal("a switch went out before hello")
	default:
	}

	first.send(t, "hello", `{"connection":"new","user":{"id":"u1"}}`)
	answer := f.nextSwitch(t, loop).answer
	loop.Flush()
	if a.link.switching == 0 || a.current != 7 {
		t.Fatalf("hello did not start switching to session 7: switching %d, current %d", a.link.switching, a.current)
	}
	seq := a.link.switchSeq
	answer <- nil
	first.send(t, "switched", fmt.Sprintf(`{"seq":%d}`, seq))
	first.send(t, "view", fullView7)
	loop.RunUntil(t, func() bool { return a.view.Conversation.ID == 7 })
	if a.loading != 0 {
		t.Fatalf("the view left session %d loading", a.loading)
	}
}

// TestHelloOnNamedSessionSendsNoSwitch checks that hello does not switch an unchanged selection.
func TestHelloOnNamedSessionSendsNoSwitch(t *testing.T) {
	f := newFakeStreams()
	a, loop := requestApp(t, f.transport)
	t.Cleanup(func() { loop.Post(a.disconnect); loop.Flush() })
	loop.Post(func() {
		a.link.tab = "tab"
		a.setSessions([]pocket.Session{{ID: 1}})
		a.conn.State = connConnected
		a.open(1)
		a.reconnectNow()
	})
	first := f.next(t, loop)
	if !strings.Contains(first.query, "c=1") {
		t.Fatalf("the connection must name session 1: %q", first.query)
	}
	first.send(t, "hello", `{"connection":"new","user":{"id":"u1"}}`)
	first.send(t, "view", strings.Replace(fullView7, `"conversation":{"id":7}`, `"conversation":{"id":1}`, 1))
	loop.RunUntil(t, func() bool { return a.view.Conversation.ID == 1 })
	select {
	case <-f.switches:
		t.Fatal("hello sent a switch to the session the stream already named")
	default:
	}
	if a.link.switching != 0 {
		t.Fatal("hello started a switch to the session the stream already named")
	}
}

// TestHelloOfOtherUserRestoresLastSession checks the two switches from an old account to the new account's session.
func TestHelloOfOtherUserRestoresLastSession(t *testing.T) {
	f := newFakeStreams()
	a, loop := requestApp(t, f.transport)
	t.Cleanup(func() { loop.Post(a.disconnect); loop.Flush() })
	loop.Post(func() {
		a.link.tab = "tab"
		a.hello = &pocket.Hello{User: pocket.User{ID: "u1"}}
		a.adoptAccount("u1")
		prefs, _ := a.settings.EnsureAccount(a.link.client.Base.String(), "u2")
		prefs.LastSession = "7"
		a.setSessions([]pocket.Session{{ID: 1}})
		a.conn.State = connConnected
		a.open(1)
		a.reconnectNow()
	})
	first := f.next(t, loop)
	if !strings.Contains(first.query, "c=1") || a.current != 1 || !a.account.set() || a.account.user != "u1" {
		t.Fatalf("start: stream %q, session %d, account %+v; want session 1 for u1", first.query, a.current, a.account)
	}
	before := a.link.switchSeq
	answerSwitch := func() (int, string) {
		t.Helper()
		sw := f.nextSwitch(t, loop)
		sw.answer <- nil
		var body struct {
			Seq int             `json:"seq"`
			C   json.RawMessage `json:"c"`
		}
		if err := json.Unmarshal(sw.body, &body); err != nil {
			t.Fatalf("decode switch body %s: %v", sw.body, err)
		}
		return body.Seq, string(body.C)
	}

	// Exactly two switches: hello clears session 1, then the new list opens session 7.
	first.send(t, "hello", `{"connection":"new","user":{"id":"u2"}}`)
	clearSeq, clearTarget := answerSwitch()
	if clearSeq != before+1 || clearTarget != "null" {
		t.Fatalf("first switch: seq %d, c %q; want seq %d and null", clearSeq, clearTarget, before+1)
	}
	if a.current != 0 || a.loading != 7 {
		t.Fatalf("after hello: current %d, loading %d; want current 0 and loading 7", a.current, a.loading)
	}
	first.send(t, "switched", fmt.Sprintf(`{"seq":%d}`, clearSeq))
	first.send(t, "sessions", `[{"id":7}]`)
	restoreSeq, restoreTarget := answerSwitch()
	if restoreSeq != clearSeq+1 || restoreTarget != "7" || a.link.switching != restoreSeq {
		t.Fatalf("second switch: seq %d, c %q, pending %d; want seq %d pending for session 7", restoreSeq, restoreTarget, a.link.switching, clearSeq+1)
	}
	first.send(t, "switched", fmt.Sprintf(`{"seq":%d}`, restoreSeq))
	first.send(t, "view", fullView7)
	loop.RunUntil(t, func() bool { return a.view.Conversation.ID == 7 })
	if a.current != 7 || a.loading != 0 || a.link.switching != 0 || a.link.switchSeq != restoreSeq {
		t.Fatalf("after view: current %d, loading %d, pending %d, last seq %d; want session 7, no pending work, last seq %d", a.current, a.loading, a.link.switching, a.link.switchSeq, restoreSeq)
	}
	select {
	case sw := <-f.switches:
		sw.answer <- nil
		t.Fatalf("unexpected third switch: %s", sw.body)
	default:
	}
}

// The switch POST succeeds, its "switched" event is lost with the
// connection, and the replacement connection's full view must show.
func TestSwitchSucceededAcknowledgmentLost(t *testing.T) {
	for i, mode := range reconnectModes {
		t.Run(mode.name, func(t *testing.T) {
			var timers []func()
			a, loop, f, first, answer := connectAndSwitch(t)
			a.opts.After = func(_ time.Duration, fn func()) { timers = append(timers, fn) }
			answer <- nil // the server took the switch
			acceptsReplacement(t, a, loop, mode.reopen(t, a, loop, f, first, &timers), fmt.Sprintf("c%d", i+2))
		})
	}
}

// The switch POST answers with an error only after the connection was
// replaced: the replacement's view shows, and the late failure is ignored.
func TestSwitchLateFailureAfterReconnect(t *testing.T) {
	for i, mode := range reconnectModes {
		t.Run(mode.name, func(t *testing.T) {
			var timers []func()
			a, loop, f, first, answer := connectAndSwitch(t)
			a.opts.After = func(_ time.Duration, fn func()) { timers = append(timers, fn) }
			acceptsReplacement(t, a, loop, mode.reopen(t, a, loop, f, first, &timers), fmt.Sprintf("c%d", i+2))
			lateSwitchFailureIgnored(t, a, loop, f, answer)
		})
	}
}

// An event the old connection queued before the reconnect, run after the
// replacement connection cleared the pending switch, stays ignored.
func TestSwitchOldConnectionEventsStayIgnored(t *testing.T) {
	a, loop, f, first, answer := connectAndSwitch(t)
	answer <- nil
	first.send(t, "view", strings.Replace(fullView7, `"text":"hi"`, `"text":"old"`, 1))
	// An io.Pipe write returns only once the reader took it, and the
	// stream reads again only after it posted the event before: so the
	// old view now waits in the UI queue.
	if _, err := fmt.Fprint(first.w, ": ping\n\n"); err != nil {
		t.Fatal(err)
	}
	a.reconnectNow()
	if a.link.switching != 0 {
		t.Fatal("the reconnect must clear the pending switch")
	}
	loop.Flush() // the old view runs now, with no switch to gate it
	if len(a.view.Rows()) != 0 {
		t.Fatalf("the old connection's view was applied: %+v", a.view.Rows())
	}
	acceptsReplacement(t, a, loop, f.next(t, loop), "c2")
	if rows := a.view.Rows(); len(rows) != 1 || rows[0].Text != "hi" {
		t.Fatalf("rows = %+v", rows)
	}
}
