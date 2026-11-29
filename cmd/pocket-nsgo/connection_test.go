package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/frostyard/pocket/internal/config"
	"github.com/frostyard/pocket/internal/pocket"
)

type routeTransport func(*http.Request) (*http.Response, error)

func (f routeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func requestApp(t *testing.T, transport routeTransport) (*App, *uiLoop) {
	t.Helper()
	client, err := pocket.NewClient("https://example.org", "test")
	if err != nil {
		t.Fatal(err)
	}
	client.HTTP = &http.Client{Transport: transport}
	store, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The window draws nothing of its own: no view may read a route the
	// test does not answer.
	return startBare(t, Options{Now: func() time.Time { return time.Unix(1000, 0) }, Store: store, Creds: config.Credentials{Dir: store.Dir()}},
		func(a *App) { a.link.client = client }, func(*App, *core.Scope) core.Node { return nil })
}

func TestRoute401SignsOut(t *testing.T) {
	a, loop := requestApp(t, func(r *http.Request) (*http.Response, error) {
		resp := reply(r, `{}`)
		resp.StatusCode = http.StatusUnauthorized
		return resp, nil
	})
	a.desk.view = &pocket.DeskView{}
	called := false
	a.request("Read", func(ctx context.Context, c *pocket.Client) error { return c.Get(ctx, "/api/artifacts", nil) }, func(error) { called = true })
	loop.RunUntil(t, func() bool { return !a.signedIn() || called })
	if a.signedIn() || called || a.desk.view != nil || a.signIn.err == "" {
		t.Fatal("401 must clear the signed-in window without invoking its old callback")
	}
}

func TestRequestDropsAnswersFromOldSignIn(t *testing.T) {
	for _, fail := range []bool{false, true} {
		for _, replace := range []bool{false, true} {
			t.Run(map[bool]string{false: "success", true: "401"}[fail]+map[bool]string{false: "/signed-out", true: "/new-server"}[replace], func(t *testing.T) {
				a, loop := requestApp(t, nil)
				posted := make(chan struct{})
				a.post = func(fn func()) { loop.Post(fn); close(posted) }
				a.request("Old read", func(context.Context, *pocket.Client) error {
					if fail {
						return pocket.ErrSignedOut
					}
					return nil
				}, func(error) { a.desk.view = &pocket.DeskView{} })
				<-posted // answer is queued, not yet applied on the UI thread
				a.signedOut("signed out")
				if replace {
					a.link.client, _ = pocket.NewClient("https://other.example.org", "new-test")
				}
				loop.Flush()
				if a.desk.view != nil || a.signedIn() != replace || len(a.pendingToasts) != 0 {
					t.Fatal("old answer changed the current sign-in")
				}
			})
		}
	}
}

func TestHelloRefreshesTeamLessonsAndArtifacts(t *testing.T) {
	var mu sync.Mutex
	counts := map[string]int{}
	a, loop := requestApp(t, func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		counts[r.URL.Path]++
		mu.Unlock()
		return reply(r, `{}`), nil
	})
	a.conn.State = connConnecting
	a.arts.loaded = true
	for range 2 {
		a.handle(pocket.Event{Name: "hello", Data: []byte(`{"connection":"test"}`)})
		loop.RunUntil(t, func() bool {
			return !a.team.loading && !a.lessons.loading && !a.arts.loading && !a.desk.loading && !a.wiki.loading && !a.terms.loading
		})
		a.conn.State = connReconnecting
	}
	mu.Lock()
	defer mu.Unlock()
	for _, path := range []string{"/api/x/team/agents", "/api/x/team/memory", "/api/artifacts"} {
		if counts[path] != 2 {
			t.Errorf("%s read %d times, want 2", path, counts[path])
		}
	}
}

func TestArtifactRefreshOnlyWhileVisible(t *testing.T) {
	a, loop := requestApp(t, func(r *http.Request) (*http.Response, error) { return reply(r, `{}`), nil })
	var timers []func()
	a.opts.After = func(d time.Duration, fn func()) {
		if d != time.Minute {
			t.Fatalf("refresh delay %s", d)
		}
		timers = append(timers, fn)
	}
	a.selected = "x:artifacts"
	a.loadArtifacts()
	loop.RunUntil(t, func() bool { return !a.arts.loading })
	if len(timers) != 1 {
		t.Fatalf("refresh timers: %d", len(timers))
	}
	timers[0]()
	if !a.arts.loading {
		t.Fatal("visible list did not refresh")
	}
	loop.RunUntil(t, func() bool { return !a.arts.loading })
	if len(timers) != 2 {
		t.Fatal("refresh was not scheduled again")
	}
	a.selected = "x:inbox"
	timers[1]()
	if a.arts.loading || a.arts.refreshPending {
		t.Fatal("hidden list keeps polling")
	}
}

func TestRefreshDuringReadIsNotLost(t *testing.T) {
	for _, kind := range []string{"team", "artifacts"} {
		t.Run(kind, func(t *testing.T) {
			a, loop := requestApp(t, func(r *http.Request) (*http.Response, error) { return reply(r, `{}`), nil })
			if kind == "team" {
				a.loadTeam()
				a.loadTeam()
			} else {
				a.loadArtifacts()
				a.loadArtifacts()
			}
			// Both calls precede applying the first answer, even if HTTP already finished.
			if kind == "team" && !a.team.dirty || kind == "artifacts" && !a.arts.dirty {
				t.Fatal("refresh was dropped")
			}
			loop.RunUntil(t, func() bool { return !a.team.loading && !a.lessons.loading && !a.arts.loading })
			if a.team.dirty || a.arts.dirty {
				t.Fatal("refresh remains pending")
			}
		})
	}
}

func TestRoute401ReleasesComposerAndRestoresDraft(t *testing.T) {
	a, loop := requestApp(t, func(r *http.Request) (*http.Response, error) {
		resp := reply(r, `{}`)
		resp.StatusCode = http.StatusUnauthorized
		return resp, nil
	})
	a.current = 7
	a.hello = &pocket.Hello{User: pocket.User{ID: "u1", Role: "owner"}}
	a.adoptAccount("u1")
	a.composer.session = 7
	a.composer.answered = map[string]bool{"approval": true}
	a.composer.promptsFor = 7
	a.tr.earlier = true
	a.send("unsent words", "")
	loop.RunUntil(t, func() bool { return !a.signedIn() })
	if a.composer.sending || len(a.composer.answered) != 0 || a.composer.promptsFor != 0 || a.tr.earlier {
		t.Fatal("sign-out retained in-flight UI state")
	}
	if a.composer.draft != "" || len(a.composer.drafts) != 0 || len(a.composer.history) != 0 {
		t.Fatal("sign-out kept the drafts of the account it left")
	}
	kept := a.composer.kept[accountKey{server: "https://example.org", user: "u1"}]
	if kept.drafts[7] != "unsent words" {
		t.Fatal("sign-out lost the unacknowledged send")
	}
	// The same account, signed in again, gets it back.
	a.link.client, _ = pocket.NewClient("https://example.org", "test")
	a.adoptAccount("u1")
	a.composer.reset(0)
	a.composer.reset(7)
	if a.composer.draft != "unsent words" {
		t.Fatal("opening the session lost the restored draft")
	}
}

func TestRetryInitialConnectionRestoresLastSession(t *testing.T) {
	ended := make(chan struct{})
	started := make(chan struct{})
	a, loop := requestApp(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/events" {
			close(started)
			<-r.Context().Done()
			close(ended)
			return nil, r.Context().Err()
		}
		return reply(r, `{}`), nil
	})
	a.conn.State = connConnecting
	a.conn.Reason = "previous failure"
	prefs, _ := a.settings.EnsureAccount("https://example.org", "u1")
	prefs.LastSession = "42"
	client := a.link.client
	a.reconnectNow()
	<-started
	t.Cleanup(a.disconnect)
	if a.conn.State != connConnecting || a.conn.Reason != "" || a.link.client != client {
		t.Fatal("retry abandoned the initial connection or authenticated client")
	}
	a.handle(pocket.Event{Name: "hello", Data: []byte(`{"connection":"test","user":{"id":"u1"}}`)})
	if a.loading != 42 {
		t.Fatalf("restored session %d, want 42", a.loading)
	}
	loop.RunUntil(t, func() bool {
		return !a.team.loading && !a.lessons.loading && !a.desk.loading && !a.wiki.loading && !a.terms.loading
	})
	a.disconnect()
	<-ended
}

// signOutLockedRing is a keyring whose Delete fails, as a locked one does.
type signOutLockedRing struct{ token []byte }

func (r *signOutLockedRing) Set(_ string, b []byte) error { r.token = b; return nil }
func (r *signOutLockedRing) Get(string) ([]byte, error)   { return r.token, nil }
func (*signOutLockedRing) Delete(string) error            { return errors.New("keyring is locked") }

// TestSignOutReportsAKeyringDeleteFailure: Sign Out with a keyring that keeps
// the token says so on the sign-in screen (#135).
func TestSignOutReportsAKeyringDeleteFailure(t *testing.T) {
	a, _ := requestApp(t, nil)
	a.settings.Server = a.link.client.Base.String()
	a.opts.Creds = config.Credentials{Ring: &signOutLockedRing{}, Dir: a.opts.Store.Dir()}
	if err := a.opts.Creds.SetToken(a.settings.Server, "fake-local-token"); err != nil {
		t.Fatal(err)
	}
	a.signedOut("") // explicit Sign Out
	token, _ := a.opts.Creds.Token(a.settings.Server)
	if token == "" {
		t.Fatal("the locked keyring lost the token: the test proves nothing")
	}
	if !strings.Contains(a.signIn.err, "could not remove the sign-in") || !strings.Contains(a.signIn.err, "keyring is locked") {
		t.Fatalf("the sign-in screen says %q, but startup can still read the saved credential", a.signIn.err)
	}
	if strings.Contains(a.signIn.err, "fake-local-token") {
		t.Fatalf("the sign-in screen shows the token: %q", a.signIn.err)
	}
}

// TestSignOutWithAWorkingKeyringSaysNothing: a delete that works leaves the
// sign-in screen without an error.
func TestSignOutWithAWorkingKeyringSaysNothing(t *testing.T) {
	a, _ := requestApp(t, nil)
	a.settings.Server = a.link.client.Base.String()
	a.opts.Creds = config.Credentials{Ring: &signOutMapRing{m: map[string][]byte{}}, NotFound: errSignOutMissing, Dir: a.opts.Store.Dir()}
	if err := a.opts.Creds.SetToken(a.settings.Server, "fake-local-token"); err != nil {
		t.Fatal(err)
	}
	a.signedOut("")
	if token, _ := a.opts.Creds.Token(a.settings.Server); token != "" || a.signIn.err != "" {
		t.Fatalf("after Sign Out: token kept %t, screen %q", token != "", a.signIn.err)
	}
}

var errSignOutMissing = errors.New("missing")

// signOutMapRing is a keyring that works.
type signOutMapRing struct{ m map[string][]byte }

func (r *signOutMapRing) Set(k string, b []byte) error { r.m[k] = b; return nil }
func (r *signOutMapRing) Get(k string) ([]byte, error) {
	if b, ok := r.m[k]; ok {
		return b, nil
	}
	return nil, errSignOutMissing
}
func (r *signOutMapRing) Delete(k string) error { delete(r.m, k); return nil }
