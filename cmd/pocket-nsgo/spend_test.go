package main

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/frostyard/pocket/internal/pocket"
)

// Settings > Spend: the total, each person's and each session's spend
// with their limits; the owner sets and clears limits, which are amounts
// in dollars; a refused change keeps the field and says why.

// spendFixture is what the server says Pi spent, for the owner.
const spendFixture = `{"total":12.75,
	"sessions":[{"id":2,"title":"Fix the flaky CI in nsl","spent":4.5,"budget":5},{"id":1,"title":"Plan the Q4 roadmap","spent":3.25},
		{"id":90,"title":"PiP","spent":0.5}],
	"people":[{"id":"u1","name":"Brian","spent":10},{"id":"u2","name":"Alia","spent":2.75,"budget":20}]}`

// spendGuestFixture is what a guest sees: no total, their own.
const spendGuestFixture = `{"sessions":[{"id":3,"title":"Desk dashboard: weekly metrics","spent":1.5}],
	"people":[{"id":"u2","name":"Alia","spent":1.5,"budget":20}]}`

// spendFake answers GET and POST /api/spend; reads, when set, is the
// summary each read gets (spendFixture without); readFails and postFails
// fail them.
type spendFake struct {
	mu        sync.Mutex
	posts     []string
	reads     int
	summary   string
	readFails bool
	postFail  string
}

func (f *spendFake) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path != "/api/spend" {
		return withStatus(r, http.StatusNotFound, `{}`), nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method == http.MethodPost {
		data, _ := io.ReadAll(r.Body)
		f.posts = append(f.posts, string(data))
		if f.postFail != "" {
			return withStatus(r, http.StatusBadRequest, `{"error":"`+f.postFail+`"}`), nil
		}
		return reply(r, `{}`), nil
	}
	f.reads++
	if f.readFails {
		return withStatus(r, http.StatusServiceUnavailable, `{"error":"offline"}`), nil
	}
	return reply(r, firstNonEmpty(f.summary, spendFixture)), nil
}

func (f *spendFake) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.posts)
}

func (f *spendFake) readCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

// spendUsers are the server's people as the hello names them.
func spendUsers(a *App) {
	a.hello.Users = []pocket.User{{ID: "u1", Name: "Brian", Role: "owner"}, {ID: "u2", Name: "Alia", Role: "guest"}}
}

// startSpend opens Settings > Spend on the made-up team, its person in
// role, its routes going to fake, and waits for the spend.
func startSpend(t *testing.T, role string, fake *spendFake) (*App, *window) {
	t.Helper()
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		spendUsers(a)
		if role != "owner" {
			a.hello.User = pocket.User{ID: "u2", Name: "Alia", Role: role}
		}
		a.link.client.HTTP = &http.Client{Transport: fake}
	})
	remember(t, app, a)
	w := settingsAt(t, a, "spend")
	spendSettle(t, w)
	return a, w
}

// spendSettle waits until no read or change of the spend is on its way.
func spendSettle(t *testing.T, w *window) {
	t.Helper()
	inspectorWait(t, w.app, func() bool {
		s := &w.a.prefs.spend
		return s.reading == nil && !s.saving
	})
	w.frame()
}

// TestSpendListsPeopleAndSessions: the owner reads the total and each
// row's spend and limit; their own row has no limit to change.
func TestSpendListsPeopleAndSessions(t *testing.T) {
	_, w := startSpend(t, "owner", &spendFake{})
	for _, want := range []string{"Spend goes to whoever asked for the work", "Pi spent $12.75 on this server so far.", "People", "Sessions",
		"Brian", "$10.00", "Alia", "$2.75", "limit $20.00", "Fix the flaky CI in nsl", "$4.50", "limit $5.00", "Plan the Q4 roadmap", "no limit", "PiP"} {
		if !w.HasText(want) {
			t.Errorf("Spend lacks %q: %q", want, w.Texts())
		}
	}
	if w.app.Exists("id:spend-change-p:u1") {
		t.Error("the owner's own row offers a limit")
	}
	for _, id := range []string{"spend-change-p:u2", "spend-change-s:2", "spend-change-s:1", "spend-change-s:90"} {
		if !w.app.Exists("id:" + id) {
			t.Errorf("no %s", id)
		}
	}
	// A session of the list opens; PiP is not one.
	if w.app.Exists("id:spend-open-s:90") {
		t.Error("PiP's row is a link")
	}
	w.app.Press("id:spend-open-s:1")
	w.frame()
	if w.a.ui.settingsOpen.GetUntracked() || w.a.current != 1 {
		t.Errorf("the row did not open its session: settings open %v, current %d", w.a.ui.settingsOpen.GetUntracked(), w.a.current)
	}
}

// TestSpendSetsAndClearsLimits: a limit takes an amount in dollars alone,
// posts it for its session or person, and the spend is read again; No
// limit clears one.
func TestSpendSetsAndClearsLimits(t *testing.T) {
	fake := &spendFake{}
	_, w := startSpend(t, "owner", fake)
	reads := fake.readCount()
	w.app.Press("id:spend-change-s:1")
	w.frame()
	w.app.Type("id:spend-field", "abc")
	w.frame()
	if w.app.Enabled(`role:button "Set the limit"`) || !w.app.Exists("id:spend-invalid") {
		t.Error("Set takes a limit that is no amount")
	}
	for _, bad := range []string{"0", "-3", "2000000"} {
		w.app.Clear("id:spend-field")
		w.app.Type("id:spend-field", bad)
		w.frame()
		if w.app.Enabled(`role:button "Set the limit"`) {
			t.Errorf("Set takes %q", bad)
		}
	}
	w.app.Clear("id:spend-field")
	w.app.Type("id:spend-field", "$12.50")
	w.frame()
	if w.app.Exists("id:spend-invalid") {
		t.Error("$12.50 reads as no amount")
	}
	w.app.Press(`role:button "Set the limit"`)
	w.frame()
	spendSettle(t, w)
	if got := fake.sent(); len(got) != 1 || got[0] != `{"budget":12.5,"session":"1"}` {
		t.Fatalf("posts %q", got)
	}
	if fake.readCount() != reads+1 || w.app.Exists("id:spend-field") {
		t.Errorf("after the limit: %d reads (from %d), field still open %v", fake.readCount(), reads, w.app.Exists("id:spend-field"))
	}
	// A person's limit: No limit clears it.
	w.app.Press("id:spend-change-p:u2")
	w.frame()
	if v := w.app.Find("id:spend-field"); v.Text != "20" {
		t.Errorf("the field opens on %q, want the limit 20", v.Text)
	}
	w.app.Press(`role:button "Remove the limit"`)
	w.frame()
	spendSettle(t, w)
	if got := fake.sent(); len(got) != 2 || got[1] != `{"budget":null,"person":"u2"}` {
		t.Fatalf("posts %q", got)
	}
	// Cancel lets go of it, posting nothing.
	w.app.Press("id:spend-change-s:2")
	w.frame()
	w.app.Press(`role:button "Cancel"`)
	w.frame()
	if w.app.Exists("id:spend-field") || len(fake.sent()) != 2 {
		t.Error("Cancel did not let go of the limit")
	}
	// Esc lets go of the limit, and leaves Settings open.
	w.app.Press("id:spend-change-s:2")
	w.frame()
	w.app.Key("Escape")
	w.frame()
	if w.app.Exists("id:spend-field") || !w.a.ui.settingsOpen.GetUntracked() {
		t.Errorf("Esc: field open %v, Settings open %v", w.app.Exists("id:spend-field"), w.a.ui.settingsOpen.GetUntracked())
	}
}

// TestSpendRefusedLimitKeepsTheField: the server's error shows under the
// field, which keeps what was typed, and the limit shown stays the
// server's.
func TestSpendRefusedLimitKeepsTheField(t *testing.T) {
	fake := &spendFake{postFail: "budget must be an amount in dollars, or null for none"}
	a, w := startSpend(t, "owner", fake)
	w.app.Press("id:spend-change-s:2")
	w.frame()
	w.app.Clear("id:spend-field")
	w.app.Type("id:spend-field", "7")
	w.app.Submit("id:spend-field")
	w.frame()
	spendSettle(t, w)
	if v := w.app.Find("id:spend-error"); !strings.Contains(v.Text, "budget must be") {
		t.Errorf("the error reads %q", v.Text)
	}
	if v := w.app.Find("id:spend-field"); v.Text != "7" {
		t.Errorf("the field holds %q", v.Text)
	}
	if b := a.spendNow().Sessions[0].Budget; b == nil || *b != 5 {
		t.Errorf("the limit shown changed: %v", b)
	}
	if len(linesWith(a, "budget must be")) == 0 {
		t.Error("Activity has no line of the failure")
	}
}

// TestSpendForOthers: a guest reads their own spend and limit, with no
// total and nothing to change.
func TestSpendForOthers(t *testing.T) {
	_, w := startSpend(t, "guest", &spendFake{summary: spendGuestFixture})
	for _, want := range []string{"Alia", "$1.50", "limit $20.00", "Desk dashboard: weekly metrics"} {
		if !w.HasText(want) {
			t.Errorf("Spend lacks %q: %q", want, w.Texts())
		}
	}
	if w.app.Exists("id:spend-total") || w.HasText("Pi spent $") {
		t.Error("a guest sees the total")
	}
	if len(w.app.QueryMounted(`role:button "Change"`)) > 0 || w.HasText("Change the limit") {
		t.Error("a guest may change a limit")
	}
}

// TestSpendFailedReadTriesAgain: a read that fails says so, and Try again
// reads again.
func TestSpendFailedReadTriesAgain(t *testing.T) {
	fake := &spendFake{readFails: true}
	_, w := startSpend(t, "owner", fake)
	if !w.HasText("Reading what Pi spent: offline") {
		t.Fatalf("no failure: %q", w.Texts())
	}
	fake.mu.Lock()
	fake.readFails = false
	fake.mu.Unlock()
	if err := w.Click("Try again"); err != nil {
		t.Fatal(err)
	}
	spendSettle(t, w)
	if !w.HasText("Pi spent $12.75") {
		t.Errorf("Try again did not read the spend: %q", w.Texts())
	}
}

// TestSpendParsesBudgets: a limit is dollars, more than 0 and at most the
// server's largest.
func TestSpendParsesBudgets(t *testing.T) {
	for text, want := range map[string]float64{"5": 5, " $12.50 ": 12.5, "1,000": 1000, "0.01": 0.01} {
		if v, ok := parseBudget(text); !ok || v != want {
			t.Errorf("%q: %v %v", text, v, ok)
		}
	}
	for _, text := range []string{"", "abc", "0", "-1", "1000001", "NaN", "Inf"} {
		if _, ok := parseBudget(text); ok {
			t.Errorf("%q reads as a limit", text)
		}
	}
}
