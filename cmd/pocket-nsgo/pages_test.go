package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/frostyard/pocket/internal/pocket"
)

// TestAgentPageShowsWhoTheyAreAndWhatTheyDo opens Duncan's page and reads
// it: name and model, the task card, the sessions, the places and the
// folded soul, which opens.
func TestAgentPageShowsWhoTheyAreAndWhatTheyDo(t *testing.T) {
	app, a := startTeam(t)
	app.Press("id:agent-duncan")
	if a.selected != "a:duncan" {
		t.Fatalf("the agent's row went to %q", a.selected)
	}
	inspectorHas(t, app, "id:agent-page", "Duncan", "Specialist · anthropic/claude-sonnet-5-5", "Give Duncan a task",
		"Sessions", "Fix the flaky CI in nsl", "bash: git push --force-with-lease origin duncan/fix-ci", "Snow image fails to boot", "failed",
		"Hit the spend limit ($5.00)", "Places", "~/agents/duncan", "frostyard/nsl", "~/projects/nsl", "Soul and responsibilities",
		"The profile Duncan works from")
	if app.Exists("id:agent-page >> text:A swordmaster of build systems.") {
		t.Error("the soul shows before it is opened")
	}
	app.Press("id:agent-page >> text:Soul and responsibilities")
	inspectorHas(t, app, "id:agent-page", "A swordmaster of build systems.")
	inspectorHas(t, app, "id:inspector", "Keys", "Give a named agent a task")
	app.Press("id:session-card-2")
	if a.current != 2 {
		t.Fatalf("the session card opened %d", a.current)
	}
}

// TestAgentPageWithoutSessionsOrAgent reads an agent with no sessions,
// and the page of one the roster no longer has.
func TestAgentPageWithoutSessionsOrAgent(t *testing.T) {
	app, a := startTeam(t)
	inspectorDo(app, a, func() {
		a.team.agents = append(a.team.agents, pocket.Persona{ID: "tamalane", Name: "Tamalane", Role: "clerk"})
		a.openAgent("tamalane")
	})
	inspectorHas(t, app, "id:agent-page", "Tamalane", "Clerk", "Tamalane has no open sessions.")
	if app.Exists("id:agent-task-where") || app.Exists("id:agent-places") {
		t.Error("an agent with no places offers a choice of place")
	}
	inspectorDo(app, a, func() { a.team.agents = a.team.agents[:4] })
	inspectorHas(t, app, "", "No such agent", "The team's roster no longer has tamalane.")
}

// TestAgentTaskCardStartsALinkedSession gives Duncan a task in one of his
// repositories from his page: it starts from the supervisor's session.
func TestAgentTaskCardStartsALinkedSession(t *testing.T) {
	started := make(chan map[string]any, 1)
	path := make(chan string, 1)
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodPost {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				path <- r.URL.Path
				started <- body
				return reply(r, `{"session":0}`), nil
			}
			return withStatus(r, 404, `{}`), nil
		})}
	})
	inspectorDo(app, a, func() { a.openAgent("duncan") })
	if app.Enabled("id:agent-task >> role:button Start") {
		t.Fatal("Start is offered without a task")
	}
	app.Type("id:agent-task-text", "Fix the arm64 runner")
	app.Press("id:agent-task-where")
	app.Press("text:frostyard/snow")
	app.Press("id:agent-task >> role:button Start")
	inspectorWait(t, app, func() bool { return len(started) == 1 })
	if got := <-path; got != "/api/x/team/session/1/start" {
		t.Errorf("started from %s", got)
	}
	body := <-started
	if body["agent"] != "duncan" || body["message"] != "Fix the arm64 runner" || body["repository"] != "frostyard/snow" {
		t.Errorf("started %v", body)
	}
	if a.agentDraft.task.GetUntracked() != "" {
		t.Error("the task stays in the field after Start")
	}
	inspectorDo(app, a, func() { a.team.supervisor = nil; a.lastOpen = 0 })
	inspectorHas(t, app, "id:agent-task", "Open a session first: the task links to it.")
}

// TestInspectorShowsWhatTheSessionRunsOn reads a session's right panel:
// its model and folder, spend, speed and cache, the context and budget
// meters, the subagents, and the way to its parent.
func TestInspectorShowsWhatTheSessionRunsOn(t *testing.T) {
	app, a := startTeam(t)
	budget := 5.0
	inspectorDo(app, a, func() {
		a.open(2)
		v := a.view
		v.Agent.ModelName, v.Agent.ThinkingLevel, v.Agent.Cwd, v.Agent.ContextWindow = "Claude Sonnet", "high", "/home/team/projects/nsl", 200000
		v.Branch = &pocket.Branch{Branch: "duncan/fix-ci"}
		v.Viewers = []string{"Brian"}
		v.Stats.TokensPerSec, v.Stats.CacheRate, v.Stats.ContextTokens = 41, 0.82, 180000
		v.Conversation.Spend.Spent, v.Conversation.Spend.Budget = 1.25, &budget
		v.Conversation.Parent = &struct {
			ID    int    `json:"id"`
			Title string `json:"title"`
		}{ID: 1, Title: "Plan the Q4 roadmap"}
		v.Subagents = []pocket.Subagent{{Name: "scout", ConversationID: 3, Busy: true, Asked: "Find the flaky test\nand more"},
			{Name: "fixer", ConversationID: 4, Failed: true, Error: "ran out of turns"}}
	})
	inspectorHas(t, app, "id:inspector", "Claude Sonnet", "high", "~/projects/nsl", "duncan/fix-ci", "Plan the Q4 roadmap", "Brian",
		"$1.25", "41 tok/s", "82%", "Context", "180k of 200k", "Budget", "$1.25 of $5.00", "Subagents", "scout", "Find the flaky test", "fixer")
	app.Find("id:inspector >> role:button Changes and files")
	app.Find("id:inspector >> role:button Background tasks")
	app.Press("id:subagent-3")
	if a.current != 3 {
		t.Fatalf("the subagent's row opened %d", a.current)
	}
	inspectorDo(app, a, func() {
		a.open(2)
		a.view.Conversation.Parent = &struct {
			ID    int    `json:"id"`
			Title string `json:"title"`
		}{ID: 1, Title: "Plan the Q4 roadmap"}
	})
	app.Press("id:inspector >> role:button Open the parent session")
	if a.current != 1 {
		t.Fatalf("the parent button opened %d", a.current)
	}
	inspectorDo(app, a, func() { a.hello.User.Role = "viewer" })
	if app.Exists("id:inspector >> role:button Changes and files") {
		t.Error("a viewer is offered Changes and files")
	}
}

// TestInspectorOffersATerminalInTheSessionsFolder opens a terminal from a
// session's right panel on a server with the terminal module.
func TestInspectorOffersATerminalInTheSessionsFolder(t *testing.T) {
	app, a := startTeam(t)
	inspectorDo(app, a, func() {
		a.terms.on = true
		a.open(2)
	})
	app.Find("id:inspector >> role:button Open a terminal here")
	inspectorDo(app, a, func() { a.terms.on = false })
	if app.Exists("id:inspector >> role:button Open a terminal here") {
		t.Error("a server without terminals offers one")
	}
}
