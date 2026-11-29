package main

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// ownerCall is one request the owner controls sent: its method, path and
// body.
type ownerCall struct{ method, path, body string }

// ownerServer answers a test's owner routes with answer, and every other
// read 404, as a server that has nothing else to say; it keeps the calls.
type ownerServer struct {
	mu     sync.Mutex
	calls  []ownerCall
	answer func(r *http.Request, body string) *http.Response
}

func (s *ownerServer) RoundTrip(r *http.Request) (*http.Response, error) {
	var body string
	if r.Body != nil {
		data, _ := io.ReadAll(r.Body)
		body = string(data)
	}
	s.mu.Lock()
	s.calls = append(s.calls, ownerCall{r.Method, r.URL.Path, body})
	answer := s.answer
	s.mu.Unlock()
	if answer != nil {
		if resp := answer(r, body); resp != nil {
			return resp, nil
		}
	}
	return withStatus(r, http.StatusNotFound, `{"error":"not found"}`), nil
}

// sent are the bodies of the requests sent to method and path, oldest
// first.
func (s *ownerServer) sent(method, path string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, c := range s.calls {
		if c.method == method && c.path == path {
			out = append(out, c.body)
		}
	}
	return out
}

// ownerJSON compares a request's body with want as JSON.
func ownerJSON(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("body %q: %v", got, err)
	}
	_ = json.Unmarshal([]byte(want), &w)
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	if string(gb) != string(wb) {
		t.Errorf("body %s, want %s", gb, wb)
	}
}

// ownerToasts are the toasts shown and waiting, oldest first.
func ownerToasts(a *App) []string {
	out := slices.Clone(a.pendingToasts)
	if n := a.ui.toasts.shown.GetUntracked(); n != nil {
		out = append(out, n.Title)
	}
	for _, n := range a.ui.toasts.queue {
		out = append(out, n.Title)
	}
	return out
}

// ownerToasted waits for a toast that holds want.
func ownerToasted(t *testing.T, app *nsgotest.App, a *App, want string) {
	t.Helper()
	app.WaitUntil(wait, func() bool {
		return slices.ContainsFunc(ownerToasts(a), func(s string) bool { return strings.Contains(s, want) })
	})
}

// ownerTrustAsk is a project whose skills wait for a decision.
const ownerTrustAsk = `{"folder":"/home/team/projects/nsl","parent":"/home/team/projects","saved":null,"defaultProjectTrust":"ask","trusted":false,
	"folders":["/home/team/projects/nsl/.agents/skills"],"skills":[{"name":"deploy","description":"Ship"},{"name":"review","description":"Look"}],
	"ownSkills":[],"settings":false,"ask":true}`

// ownerTrustAnswer is the project after an answer: trusted or not.
func ownerTrustAnswer(trusted bool, path string) string {
	t := "false"
	if trusted {
		t = "true"
	}
	return `{"folder":"/home/team/projects/nsl","parent":"/home/team/projects","saved":{"path":"` + path + `","trusted":` + t + `},
		"defaultProjectTrust":"ask","trusted":` + t + `,"folders":["/home/team/projects/nsl/.agents/skills"],
		"skills":[{"name":"deploy","description":"Ship"},{"name":"review","description":"Look"}],"ownSkills":[],"settings":false,"ask":false}`
}

// startOwner opens session 2 of the made-up team, as role, on srv, with
// goals turned on; view, when set, fills the session's view.
func startOwner(t *testing.T, role string, srv *ownerServer, view func(v *pocket.View)) (*nsgotest.App, *App) {
	t.Helper()
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.hello.User.Role = role
		a.hello.Server.Extensions = []string{goalsExtension}
		a.link.client.HTTP = &http.Client{Transport: srv}
	})
	inspectorDo(app, a, func() {
		a.open(2)
		a.loading = 0
		a.view.Conversation = pocket.Conversation{ID: 2, Title: "Fix the flaky CI in nsl", Cwd: "/home/team/projects/nsl"}
		a.view.Conversation.Spend.Spent = 1.25
		a.view.Agent = pocket.Agent{Cwd: "/home/team/projects/nsl", ModelName: "Claude Sonnet 5.5"}
		if view != nil {
			view(a.view)
		}
	})
	return app, a
}

// ownerTrustRoutes answers project trust: ownerTrustAsk to a read, and
// answer to a choice.
func ownerTrustRoutes(answer func(choice string) string) func(r *http.Request, body string) *http.Response {
	return func(r *http.Request, body string) *http.Response {
		if r.URL.Path != "/api/c/2/trust" {
			return nil
		}
		if r.Method == http.MethodGet {
			return reply(r, ownerTrustAsk)
		}
		var b struct {
			Choice string `json:"choice"`
		}
		_ = json.Unmarshal([]byte(body), &b)
		return reply(r, answer(b.Choice))
	}
}

func TestOwnerTrustBannerTrustsAfterConfirmation(t *testing.T) {
	srv := &ownerServer{answer: ownerTrustRoutes(func(string) string { return ownerTrustAnswer(true, "/home/team/projects/nsl") })}
	app, a := startOwner(t, "owner", srv, nil)
	app.WaitFor("id:trust-banner", wait)
	inspectorHas(t, app, "id:trust-banner", "Trust this project? Its skills in .agents/skills (deploy, review) wait: they load only in a project Pi trusts.")
	app.Find("id:trust-banner >> role:button Trust the parent folder")
	app.Find("id:trust-banner >> role:button Don't trust")

	// Trust widens what Pi loads: it asks first.
	app.Press(`id:trust-banner >> role:button "Trust"`)
	app.Find("role:alertdialog >> text:Trust this project?")
	if got := srv.sent("POST", "/api/c/2/trust"); len(got) != 0 {
		t.Fatalf("trusted before the confirmation: %q", got)
	}
	app.Press("role:alertdialog >> role:button Trust")
	app.WaitUntil(wait, func() bool { return len(srv.sent("POST", "/api/c/2/trust")) == 1 })
	ownerJSON(t, srv.sent("POST", "/api/c/2/trust")[0], `{"choice":"trust"}`)
	ownerToasted(t, app, a, "Trusted this project. Pi has its skills from now on: deploy, review.")
	app.WaitForGone("id:trust-banner", wait)
}

func TestOwnerTrustParentAsksAndDontTrustDoesNot(t *testing.T) {
	t.Run("parent", func(t *testing.T) {
		srv := &ownerServer{answer: ownerTrustRoutes(func(string) string { return ownerTrustAnswer(true, "/home/team/projects") })}
		app, a := startOwner(t, "owner", srv, nil)
		app.WaitFor("id:trust-banner", wait)
		app.Press("id:trust-banner >> role:button Trust the parent folder")
		app.Find("text:Pi trusts ~/projects and every folder in it")
		app.Press("role:alertdialog >> role:button Trust the parent folder")
		app.WaitUntil(wait, func() bool { return len(srv.sent("POST", "/api/c/2/trust")) == 1 })
		ownerJSON(t, srv.sent("POST", "/api/c/2/trust")[0], `{"choice":"trust-parent"}`)
		ownerToasted(t, app, a, "Trusted ~/projects and the folders in it.")
	})
	t.Run("distrust", func(t *testing.T) {
		srv := &ownerServer{answer: ownerTrustRoutes(func(string) string { return ownerTrustAnswer(false, "/home/team/projects/nsl") })}
		app, a := startOwner(t, "owner", srv, nil)
		app.WaitFor("id:trust-banner", wait)
		app.Press("id:trust-banner >> role:button Don't trust")
		app.WaitUntil(wait, func() bool { return len(srv.sent("POST", "/api/c/2/trust")) == 1 })
		if app.Exists("role:alertdialog") {
			t.Error("Don't trust asked for a confirmation")
		}
		ownerJSON(t, srv.sent("POST", "/api/c/2/trust")[0], `{"choice":"distrust"}`)
		ownerToasted(t, app, a, "Not trusted: the project's model defaults and its own skills stay off.")
		app.WaitForGone("id:trust-banner", wait)
	})
	t.Run("failure", func(t *testing.T) {
		srv := &ownerServer{}
		srv.answer = func(r *http.Request, body string) *http.Response {
			if r.Method == http.MethodPost && r.URL.Path == "/api/c/2/trust" {
				return withStatus(r, http.StatusConflict, `{"error":"Pi's trust store cannot be read"}`)
			}
			return ownerTrustRoutes(nil)(r, body)
		}
		app, a := startOwner(t, "owner", srv, nil)
		app.WaitFor("id:trust-banner", wait)
		app.Press("id:trust-banner >> role:button Don't trust")
		ownerToasted(t, app, a, "Project trust unchanged: ")
		app.Find("id:trust-banner")
	})
}

func TestOwnerTrustReadsAgainOnReconnectAndNotForViewers(t *testing.T) {
	srv := &ownerServer{answer: ownerTrustRoutes(nil)}
	app, a := startOwner(t, "owner", srv, nil)
	app.WaitFor("id:trust-banner", wait)
	if n := len(srv.sent("GET", "/api/c/2/trust")); n != 1 {
		t.Fatalf("read trust %d times on open", n)
	}
	// A new hello is a new connection: trust is read again.
	inspectorDo(app, a, func() { h := *a.hello; a.hello = &h })
	app.WaitUntil(wait, func() bool { return len(srv.sent("GET", "/api/c/2/trust")) == 2 })
	app.Find("id:trust-banner")

	// Not now puts the question off for the folder.
	app.Press("id:trust-banner >> role:button Not now: ask again when Pocket starts")
	app.WaitForGone("id:trust-banner", wait)

	viewers := &ownerServer{answer: ownerTrustRoutes(nil)}
	app, _ = startOwner(t, "viewer", viewers, nil)
	app.Settle()
	if n := len(viewers.sent("GET", "/api/c/2/trust")); n != 0 || app.Exists("id:trust-banner") {
		t.Errorf("a viewer read trust %d times; banner %v", n, app.Exists("id:trust-banner"))
	}
}

// ownerPostRoute answers POSTs to path with status and body, and keeps
// the rest unanswered.
func ownerPostRoute(path string, status int, answer string) func(r *http.Request, body string) *http.Response {
	return func(r *http.Request, _ string) *http.Response {
		if r.Method != http.MethodPost || r.URL.Path != path {
			return nil
		}
		return withStatus(r, status, answer)
	}
}

func TestOwnerInstructionsDialogSavesClearsAndKeepsTextOnFailure(t *testing.T) {
	srv := &ownerServer{answer: ownerPostRoute("/api/c/2/instructions", http.StatusOK, `{"ok":true}`)}
	app, a := startOwner(t, "member", srv, func(v *pocket.View) { v.Agent.Instructions = "Use pnpm." })
	app.Press("id:session-tools")
	app.Press("id:menu-instructions")
	app.Find("id:instructions-dialog")
	inspectorHas(t, app, "id:instructions-dialog", "Pi gets these with every message in this session", "9 of 8000 characters")
	if got := a.owner.instr.text.GetUntracked(); got != "Use pnpm." {
		t.Fatalf("the dialog opened on %q", got)
	}
	app.Type("id:instructions-text", " Be brief.")
	app.Press("id:instructions-dialog >> role:button Save")
	app.WaitUntil(wait, func() bool { return len(srv.sent("POST", "/api/c/2/instructions")) == 1 })
	ownerJSON(t, srv.sent("POST", "/api/c/2/instructions")[0], `{"text":"Use pnpm. Be brief."}`)
	ownerToasted(t, app, a, "Instructions for Pi saved")
	app.WaitForGone("id:instructions-dialog", wait)
	if a.view.Agent.Instructions != "Use pnpm. Be brief." {
		t.Errorf("the view holds %q", a.view.Agent.Instructions)
	}

	// A failure keeps the dialog and what was typed.
	srv.mu.Lock()
	srv.answer = ownerPostRoute("/api/c/2/instructions", http.StatusRequestEntityTooLarge, `{"error":"Instructions are limited to 8000 characters"}`)
	srv.mu.Unlock()
	app.Press("id:session-tools")
	app.Press("id:menu-instructions")
	app.Type("id:instructions-text", " More.")
	app.Press("id:instructions-dialog >> role:button Save")
	app.WaitFor("id:instructions-dialog >> text:Not saved: ", wait)
	if got := a.owner.instr.text.GetUntracked(); got != "Use pnpm. Be brief. More." {
		t.Errorf("the failure left %q", got)
	}

	// Clear sends no instructions.
	srv.mu.Lock()
	srv.answer = ownerPostRoute("/api/c/2/instructions", http.StatusOK, `{"ok":true}`)
	srv.mu.Unlock()
	app.Press("id:instructions-dialog >> role:button Clear")
	app.WaitUntil(wait, func() bool { return len(srv.sent("POST", "/api/c/2/instructions")) == 3 })
	ownerJSON(t, srv.sent("POST", "/api/c/2/instructions")[2], `{"text":""}`)
	ownerToasted(t, app, a, "Instructions for Pi cleared")
}

func TestOwnerInstructionsAndGoalAreNotAViewersToChange(t *testing.T) {
	app, a := startOwner(t, "viewer", &ownerServer{}, func(v *pocket.View) {
		v.Goal = &pocket.Goal{Command: "make test", Status: "working", Max: 5}
	})
	app.Press("id:session-tools")
	if app.Enabled("id:menu-instructions") || app.Enabled("id:menu-goal") {
		t.Error("a viewer may change the instructions or the goal")
	}
	inspectorDo(app, a, func() { a.openInstructions(); a.openGoal() })
	if a.owner.instr != nil || a.owner.goal != nil {
		t.Error("a viewer opened an owner dialog")
	}
	// The goal shows, without its controls.
	inspectorHas(t, app, "id:inspector-goal", "make test")
	if app.Exists("id:inspector-goal >> role:button Clear goal") {
		t.Error("a viewer may clear the goal")
	}
}

func TestOwnerGoalSetShownAndCleared(t *testing.T) {
	srv := &ownerServer{answer: ownerPostRoute("/api/c/2/goal", http.StatusOK, `{"ok":true}`)}
	app, a := startOwner(t, "owner", srv, nil)
	inspectorHas(t, app, "id:inspector", "No goal. Pi can keep working until a check command passes.")
	app.Press("id:inspector >> role:button Keep working until…")
	app.Find("id:goal-dialog")
	app.Type("id:goal-command", "make test")
	app.Press("id:goal-dialog >> role:button Keep working")
	app.WaitUntil(wait, func() bool { return len(srv.sent("POST", "/api/c/2/goal")) == 1 })
	ownerJSON(t, srv.sent("POST", "/api/c/2/goal")[0], `{"command":"make test"}`)
	ownerToasted(t, app, a, "Pi keeps working until make test passes, checked after each answer.")
	app.WaitForGone("id:goal-dialog", wait)

	// The view sends the goal: the inspector shows where it stands.
	inspectorDo(app, a, func() {
		a.view.Goal = &pocket.Goal{Command: "make test", By: "u1", Status: "working", Tries: 2, Max: 5,
			Last: &pocket.GoalCheck{Code: 1, Tail: "ok   pkg/a\nFAIL TestFlaky\nFAIL pkg/b"}}
	})
	inspectorHas(t, app, "id:inspector-goal", "make test", "working", "Check 2 of 5 failed; Pi keeps working.", "FAIL TestFlaky")
	app.Press("id:inspector-goal >> role:button Clear goal")
	app.WaitUntil(wait, func() bool { return len(srv.sent("POST", "/api/c/2/goal")) == 2 })
	ownerJSON(t, srv.sent("POST", "/api/c/2/goal")[1], `{"clear":true}`)
	ownerToasted(t, app, a, "Goal cleared")

	// A refused goal keeps the dialog and its command.
	srv.mu.Lock()
	srv.answer = ownerPostRoute("/api/c/2/goal", http.StatusForbidden, `{"error":"Lancet Guard does not allow this check to run unasked"}`)
	srv.mu.Unlock()
	app.Press("id:session-tools")
	app.Press("id:menu-goal")
	app.Type("id:goal-command", "rm -rf build && make")
	app.Press("id:goal-dialog >> role:button Keep working")
	app.WaitFor("id:goal-dialog >> text:Not set: ", wait)
	if got := a.owner.goal.text.GetUntracked(); got != "rm -rf build && make" {
		t.Errorf("the failure left %q", got)
	}
}

func TestOwnerGoalNeedsTheGoalsExtension(t *testing.T) {
	app, a := startOwner(t, "owner", &ownerServer{}, nil)
	inspectorDo(app, a, func() { a.hello.Server.Extensions = nil })
	if app.Exists("id:inspector >> text:No goal.") {
		t.Error("the Goal group shows on a server without goals")
	}
	app.Press("id:session-tools")
	if app.Enabled("id:menu-goal") {
		t.Error("Keep working until… is on without goals")
	}
}

func TestOwnerBudgetSetAndCleared(t *testing.T) {
	srv := &ownerServer{answer: ownerPostRoute("/api/spend", http.StatusOK, `{"sessions":[],"people":[]}`)}
	app, a := startOwner(t, "owner", srv, nil)
	inspectorHas(t, app, "id:usage-budget", "No limit")
	app.Press("id:inspector >> role:button Set a budget…")
	app.Find("id:budget-dialog")
	if app.Exists("id:budget-dialog >> role:button No limit") {
		t.Error("No limit is offered with no budget")
	}
	app.Type("id:budget-amount", "12.5")
	app.Press("id:budget-dialog >> role:button Set budget")
	app.WaitUntil(wait, func() bool { return len(srv.sent("POST", "/api/spend")) == 1 })
	ownerJSON(t, srv.sent("POST", "/api/spend")[0], `{"session":"2","budget":12.5}`)
	ownerToasted(t, app, a, "Budget set to $12.50")
	app.WaitForGone("id:budget-dialog", wait)
	app.WaitFor("id:usage-budget >> text:$12.50", wait)
	inspectorHas(t, app, "id:inspector", "$1.25 of $12.50")

	// A failure keeps the dialog and the amount typed.
	srv.mu.Lock()
	srv.answer = ownerPostRoute("/api/spend", http.StatusBadRequest, `{"error":"budget must be an amount in dollars"}`)
	srv.mu.Unlock()
	app.Press("id:inspector >> role:button Edit budget…")
	app.Type("id:budget-amount", "0")
	app.Press("id:budget-dialog >> role:button Set budget")
	app.WaitFor("id:budget-dialog >> text:Not saved: ", wait)
	if got := a.owner.budget.text.GetUntracked(); got != "12.50" {
		t.Errorf("the failure left %q", got)
	}

	// No limit clears it.
	srv.mu.Lock()
	srv.answer = ownerPostRoute("/api/spend", http.StatusOK, `{"sessions":[],"people":[]}`)
	srv.mu.Unlock()
	app.Press("id:budget-dialog >> role:button No limit")
	app.WaitUntil(wait, func() bool { return len(srv.sent("POST", "/api/spend")) == 3 })
	ownerJSON(t, srv.sent("POST", "/api/spend")[2], `{"session":"2","budget":null}`)
	ownerToasted(t, app, a, "Budget removed")
	app.WaitFor("id:usage-budget >> text:No limit", wait)
}

func TestOwnerBudgetIsTheOwnersToEdit(t *testing.T) {
	app, _ := startOwner(t, "member", &ownerServer{}, func(v *pocket.View) {
		b := 5.0
		v.Conversation.Spend.Budget = &b
	})
	inspectorHas(t, app, "id:usage-budget", "$5.00")
	if app.Exists("id:inspector >> role:button Edit budget…") {
		t.Error("a member may edit the budget")
	}
}

func TestParseBudget(t *testing.T) {
	for text, want := range map[string]float64{"5": 5, "$12.345": 12.35, " 0.01 ": 0.01, "1000000": 1_000_000} {
		if got, ok := parseBudget(text); !ok || got != want {
			t.Errorf("parseBudget(%q) = %v, %v", text, got, ok)
		}
	}
	for _, text := range []string{"", "0", "-3", "abc", "1000000.01", "NaN", "Inf"} {
		if _, ok := parseBudget(text); ok {
			t.Errorf("parseBudget(%q) took it", text)
		}
	}
}

// ownerFailedSubagents are session 7's subagents: Duncan failed and
// nobody dealt with it, Irulan's failure was dismissed.
func ownerFailedSubagents(a *App) {
	a.current = 7
	a.composer.reset(7)
	a.view = pocket.NewView()
	a.view.Conversation = pocket.Conversation{ID: 7, Title: "Main"}
	a.view.Subagents = []pocket.Subagent{
		{Name: "Duncan", ConversationID: 12, Failed: true, Error: "Hit the spend limit", AnsweredAt: pinMillis(a, 2*time.Minute)},
		{Name: "Irulan", ConversationID: 13, Failed: true, Dealt: true, AnsweredAt: pinMillis(a, 3*time.Minute)},
	}
	a.composer.pin.open = 7
}

func TestOwnerDismissesAFailedSubagent(t *testing.T) {
	srv := &ownerServer{answer: ownerPostRoute("/api/c/12/dismiss", http.StatusOK, `{"dismissed":true}`)}
	app, a := pinTester(t, func(a *App) {
		ownerFailedSubagents(a)
		a.link.client.HTTP = &http.Client{Transport: srv}
	}, (*App).subagentsPin)
	app.Find("role:button Dismiss Duncan")
	if app.Exists("role:button Dismiss Irulan") {
		t.Error("a dismissed failure offers Dismiss again")
	}
	at := a.view.Subagents[0].AnsweredAt
	app.Press("role:button Dismiss Duncan")
	app.WaitUntil(wait, func() bool { return len(srv.sent("POST", "/api/c/12/dismiss")) == 1 })
	ownerJSON(t, srv.sent("POST", "/api/c/12/dismiss")[0], `{"at":`+jsonNumber(int64(at))+`}`)
	app.WaitUntil(wait, func() bool { return !app.Enabled("role:button Dismiss Duncan") })
	if !a.dismissAsked(12, at) {
		t.Error("a dismissed failure is not kept asked")
	}
}

func TestOwnerDismissSaysANewerFailureStays(t *testing.T) {
	srv := &ownerServer{answer: ownerPostRoute("/api/c/12/dismiss", http.StatusOK, `{"dismissed":false,"newer":true}`)}
	app, a := pinTester(t, func(a *App) {
		ownerFailedSubagents(a)
		a.link.client.HTTP = &http.Client{Transport: srv}
	}, (*App).subagentsPin)
	app.Press("role:button Dismiss Duncan")
	ownerToasted(t, app, a, "Not dismissed: Duncan failed again since.")
	app.WaitUntil(wait, func() bool { return app.Enabled("role:button Dismiss Duncan") })
	if a.dismissAsked(12, a.view.Subagents[0].AnsweredAt) {
		t.Error("a refused dismissal stays asked")
	}
}

func TestOwnerDismissIsNotAViewers(t *testing.T) {
	app, _ := pinTester(t, func(a *App) {
		ownerFailedSubagents(a)
		a.hello.User.Role = "viewer"
	}, (*App).subagentsPin)
	if app.Exists("role:button Dismiss Duncan") {
		t.Error("a viewer may dismiss a failure")
	}
}

// jsonNumber writes n as JSON does.
func jsonNumber(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// TestPicturesSessionOwner names pictures of a session's owner controls:
// the trust banner, the goal and the budget in the inspector, a failed
// subagent to dismiss, and Instructions for Pi.
func TestPicturesSessionOwner(t *testing.T) {
	if snapshotDir() == "" {
		t.Skip("POCKET_SNAPSHOT_DIR names no folder for pictures")
	}
	srv := &ownerServer{answer: ownerTrustRoutes(nil)}
	app, a := startOwner(t, "owner", srv, func(v *pocket.View) {
		b := 5.0
		v.Conversation.Spend.Budget = &b
		v.Agent.Instructions = "Use pnpm, not npm. Ask before adding dependencies."
		v.Goal = &pocket.Goal{Command: "make test", By: "u1", Status: "working", Tries: 2, Max: 5,
			Last: &pocket.GoalCheck{Code: 1, Tail: "ok   pkg/a\nFAIL TestFlaky\nFAIL pkg/b"}}
		v.Order = []int{1}
		v.Entries[1] = &pocket.Entry{ID: 1, Kind: "user", Text: "Find why the CI matrix flakes on arm64."}
	})
	inspectorDo(app, a, func() {
		a.view.Subagents = []pocket.Subagent{
			{Name: "Agrippa", ConversationID: 12, Failed: true, Error: "Hit the spend limit", AnsweredAt: pocket.Millis(fixtureNow.Add(-2 * time.Minute).UnixMilli())},
		}
		a.composer.pin.open = 2
		a.tr.viewChanged(a)
	})
	app.WaitFor("id:trust-banner", wait)
	app.Settle()
	app.Screenshot("session-owner")
	app.Press("id:session-tools")
	app.Press("id:menu-instructions")
	app.Find("id:instructions-dialog")
	app.Settle()
	app.Screenshot("session-owner-instructions")
}

// Details > Usage keeps each stat's value whole at the pane's default
// width when the session has all 4 stats: the tiles wrap rather than cut
// every value to "…" (frostyard/pocket#136).
func TestOwnerUsageKeepsFourValuesWhole(t *testing.T) {
	app, _ := startOwner(t, "owner", &ownerServer{}, func(v *pocket.View) {
		v.Stats.TokensPerSec = 90
		v.Stats.CacheRate = 0.71
		v.Conversation.Spend.Spent = 12.34
	})
	values := map[string]string{"spent": "$12.34", "budget": "No limit", "speed": "90 tok/s", "cache": "71%"}
	// The width each value takes on 1 line with all the room it needs.
	natural := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var texts []core.Node
		for _, v := range values {
			texts = append(texts, core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{oneLine(v, ui.TypeLabel)}})
		}
		return core.View{Children: texts}
	}, nsgotest.Size(1440, 900), nsgotest.Idiom(core.IdiomDesktop))
	for id, v := range values {
		want := natural.Find("text:" + v).WindowFrame().Size.Width
		got := app.Find("id:usage-" + id + " >> text:" + v).WindowFrame().Size.Width
		if got < want {
			t.Errorf("the %s tile cuts %q to %v of its %v points", id, v, got, want)
		}
	}
}
