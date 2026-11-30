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

// The server's settings in Settings > Server: each change posts one field
// in the server's shape, a failure stays under its setting with the
// server's value shown, and anyone but the owner reads them.

// serverSettingsFake answers POST /api/settings, and every other route
// 404; fail, when set, is the error each post gets.
type serverSettingsFake struct {
	mu    sync.Mutex
	posts []string
	fail  string
}

func (f *serverSettingsFake) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodPost || r.URL.Path != "/api/settings" {
		return withStatus(r, http.StatusNotFound, `{}`), nil
	}
	data, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.posts = append(f.posts, string(data))
	if f.fail != "" {
		return withStatus(r, http.StatusBadRequest, `{"error":"`+f.fail+`"}`), nil
	}
	return reply(r, `{"ok":true}`), nil
}

// sent are the bodies posted so far.
func (f *serverSettingsFake) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.posts)
}

// serverSettingsHello gives the made-up team's hello the server's settings
// and two signed-in models; role is the person's.
func serverSettingsHello(a *App, role string) {
	a.hello.User.Role = role
	a.hello.Models = []pocket.Model{
		{Provider: "anthropic", ID: "claude-opus-5-5", Name: "Claude Opus 5.5", Reasoning: true, Levels: []string{"off", "low", "high"}},
		{Provider: "anthropic", ID: "claude-sonnet-5-5", Name: "Claude Sonnet 5.5", Reasoning: true, Levels: []string{"off", "high"}},
	}
	s := &a.hello.Server
	s.ApprovalRule, s.LimitWaitHours, s.PipCompactAt = "anyone", 6, 0
	s.DefaultModel = &struct {
		Provider      string `json:"provider"`
		ModelID       string `json:"modelId"`
		ThinkingLevel string `json:"thinkingLevel,omitempty"`
	}{Provider: "anthropic", ModelID: "claude-opus-5-5", ThinkingLevel: "high"}
	if role == "owner" {
		s.SubagentModels = []string{"anthropic/claude-sonnet-5-5"}
	}
}

// startServerSettings opens Settings > Server on the made-up team, its
// person in role, its posts going to fake.
func startServerSettings(t *testing.T, role string, fake *serverSettingsFake) (*App, *window) {
	t.Helper()
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		serverSettingsHello(a, role)
		a.link.client.HTTP = &http.Client{Transport: fake}
	})
	remember(t, app, a)
	return a, settingsAt(t, a, "server")
}

// serverSettingsSettle waits until no change of the server's settings is
// on its way.
func serverSettingsSettle(t *testing.T, w *window) {
	t.Helper()
	inspectorWait(t, w.app, func() bool {
		for _, busy := range w.a.prefs.server.busy {
			if busy {
				return false
			}
		}
		return true
	})
	w.frame()
}

// TestServerSettingsPostOneFieldEach: each control posts its own field
// alone, in the shape app.ts's setter takes.
func TestServerSettingsPostOneFieldEach(t *testing.T) {
	fake := &serverSettingsFake{}
	a, w := startServerSettings(t, "owner", fake)
	for _, want := range []string{"The server's settings", "Approvals need someone else", "Default model", "Wait for a limit",
		"Compact PiP's context", "Subagent models", "1 allowed: Claude Sonnet 5.5"} {
		if !w.HasText(want) {
			t.Errorf("Settings > Server lacks %q: %q", want, w.Texts())
		}
	}
	steps := []struct {
		do   func()
		want string
	}{
		{func() { w.app.Press(`role:switch "Approvals need someone else"`) }, `{"approvalRule":"others"}`},
		{func() {
			w.app.Press(`id:limitWaitHours`)
			w.app.Press(`role:option "12 hours"`)
		}, `{"limitWaitHours":12}`},
		{func() {
			w.app.Press(`id:pipCompactAt`)
			w.app.Press(`role:option "Above 60k tokens"`)
		}, `{"pipCompactAt":60000}`},
		{func() {
			w.app.Press(`id:default-model`)
			w.app.Press(`role:option "Claude Sonnet 5.5"`)
		}, `{"defaultModel":{"modelId":"claude-sonnet-5-5","provider":"anthropic","thinkingLevel":"high"}}`},
		{func() {
			w.app.Press(`id:default-thinking`)
			w.app.Press(`role:option "low"`)
		}, `{"defaultModel":{"modelId":"claude-opus-5-5","provider":"anthropic","thinkingLevel":"low"}}`},
		{func() { w.app.Press(`role:button "Clear the default model"`) }, `{"defaultModel":null}`},
		{func() {
			w.app.Press(`id:subagent-models >> role:button`)
			w.app.Press(`role:option "Claude Opus 5.5"`)
			w.app.Press(`id:subagent-models >> role:button`)
		}, `{"subagentModels":["anthropic/claude-sonnet-5-5","anthropic/claude-opus-5-5"]}`},
		{func() { w.app.Press(`role:button "Allow None"`) }, `{"subagentModels":[]}`},
	}
	for i, step := range steps {
		step.do()
		w.frame()
		serverSettingsSettle(t, w)
		got := fake.sent()
		if len(got) != i+1 {
			t.Fatalf("step %d: posts %q, want %d", i, got, i+1)
		}
		if got[i] != step.want {
			t.Errorf("step %d posted %s, want %s", i, got[i], step.want)
		}
	}
	// The controls show the server's values until its hello changes them.
	if sw := w.app.Find(`role:switch "Approvals need someone else"`); sw.Props.Checked {
		t.Error("the switch shows a rule the server has not said")
	}
	inspectorDo(w.app, a, func() { a.hello.Server.ApprovalRule = "others" })
	if sw := w.app.Find(`role:switch "Approvals need someone else"`); !sw.Props.Checked {
		t.Error("the switch does not show the server's new rule")
	}
	if !w.app.Exists(`id:limitWaitHours >> text:"6 hours"`) {
		t.Error("the wait shows another value than the server's 6 hours")
	}
	inspectorDo(w.app, a, func() { a.hello.Server.LimitWaitHours = 12 })
	if !w.app.Exists(`id:limitWaitHours >> text:"12 hours"`) {
		t.Error("the wait does not show the server's 12 hours")
	}
}

// TestServerSettingsFailureKeepsTheServersValue: a refused change shows
// the server's error under its setting, keeps the server's value shown,
// and goes to Activity; the next change clears it.
func TestServerSettingsFailureKeepsTheServersValue(t *testing.T) {
	fake := &serverSettingsFake{fail: "limitWaitHours must be one of 0, 1, 6, 12, 24"}
	a, w := startServerSettings(t, "owner", fake)
	w.app.Press(`id:limitWaitHours`)
	w.app.Press(`role:option "24 hours"`)
	w.frame()
	serverSettingsSettle(t, w)
	if v := w.app.Find("id:server-limitWaitHours-error"); !strings.Contains(v.Text, "must be one of") {
		t.Errorf("the error under the setting reads %q", v.Text)
	}
	if !w.app.Exists(`id:limitWaitHours >> text:"6 hours"`) {
		t.Error("the failed choice replaced the server's value")
	}
	if len(linesWith(a, "must be one of")) == 0 {
		t.Error("Activity has no line of the failure")
	}
	fake.mu.Lock()
	fake.fail = ""
	fake.mu.Unlock()
	w.app.Press(`id:limitWaitHours`)
	w.app.Press(`role:option "1 hour"`)
	w.frame()
	serverSettingsSettle(t, w)
	if w.app.Exists("id:server-limitWaitHours-error") {
		t.Error("the failure stays after a change that worked")
	}
	if got := fake.sent(); len(got) != 2 || got[1] != `{"limitWaitHours":1}` {
		t.Errorf("posts %q", got)
	}
}

// TestServerSettingsReadOnlyForOthers: a guest reads the server's
// settings, with no control to change them and no subagent models.
func TestServerSettingsReadOnlyForOthers(t *testing.T) {
	fake := &serverSettingsFake{}
	_, w := startServerSettings(t, "guest", fake)
	for id, want := range map[string]string{
		"server-approvalRule-value":   "Off",
		"server-defaultModel-value":   "Claude Opus 5.5 · high",
		"server-limitWaitHours-value": "6 hours",
		"server-pipCompactAt-value":   "As sessions do",
	} {
		if v := w.app.Find("id:" + id); v.Text != want {
			t.Errorf("%s reads %q, want %q", id, v.Text, want)
		}
	}
	for _, sel := range []string{`role:switch "Approvals need someone else"`, "id:default-model", "id:limitWaitHours", "id:pipCompactAt", "id:subagent-models"} {
		if w.app.Exists(sel) {
			t.Errorf("a guest has %s", sel)
		}
	}
	if w.HasText("Subagent models") {
		t.Error("a guest sees the subagent models")
	}
}

// TestServerSettingsLabels: a default no longer signed in, and values the
// choices lack, are named all the same.
func TestServerSettingsLabels(t *testing.T) {
	a := &App{hello: &pocket.Hello{}}
	if got := a.defaultModelLabel(); !strings.HasPrefix(got, "None") {
		t.Errorf("no default reads %q", got)
	}
	serverSettingsHelloOnly(a)
	a.hello.Server.DefaultModel.ModelID = "gone"
	if got := a.defaultModelLabel(); got != "gone (not signed in)" {
		t.Errorf("a default not signed in reads %q", got)
	}
	if got := choiceLabel(pipCompactChoices, 150000, tokensLabel); got != "Above 150k tokens" {
		t.Errorf("150000 tokens read %q", got)
	}
	if got := withChoice(limitWaitChoices, 3, hoursLabel); len(got) != len(limitWaitChoices)+1 || got[len(got)-1].Label != "3 hours" {
		t.Errorf("3 hours: %v", got)
	}
	if p, id := splitSpec("openrouter/openai/gpt-5"); p != "openrouter" || id != "openai/gpt-5" {
		t.Errorf("split %q %q", p, id)
	}
}

// serverSettingsHelloOnly is serverSettingsHello for an App with no
// window.
func serverSettingsHelloOnly(a *App) {
	a.hello.User = pocket.User{ID: "u1", Name: "Brian", Role: "owner"}
	serverSettingsHello(a, "owner")
}

// TestServerSettingsCommands: the palette opens Settings at Server and at
// Spend.
func TestServerSettingsCommands(t *testing.T) {
	a, _ := teamLoopApp(t)
	for id, page := range map[string]string{"server-settings": "server", "spend": "spend"} {
		inspectorDo(windowOf(t, a).app, a, func() { a.runCommand(id) })
		if !a.ui.settingsOpen.GetUntracked() || a.prefs.page.GetUntracked() != page {
			t.Errorf("%s opened %q", id, a.prefs.page.GetUntracked())
		}
		inspectorDo(windowOf(t, a).app, a, a.closeSettings)
	}
}

// TestPicturesServerSettings keeps pictures of Settings > Server and
// Settings > Spend for the owner (make nsgo-pictures).
func TestPicturesServerSettings(t *testing.T) {
	if snapshotDir() == "" {
		t.Skip("POCKET_SNAPSHOT_DIR names no folder for pictures")
	}
	spend := &spendFake{}
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		serverSettingsHello(a, "owner")
		spendUsers(a)
		a.link.client.HTTP = &http.Client{Transport: spend}
	})
	inspectorDo(app, a, func() { a.openSettings("server") })
	app.ScrollIntoView("id:subagent-models")
	app.Settle()
	app.Screenshot("settings-server")
	inspectorDo(app, a, func() { a.openSettings("spend") })
	inspectorWait(t, app, func() bool { return a.spendNow() != nil })
	app.Settle()
	app.Screenshot("settings-spend")
	app.Press("id:spend-change-s:2")
	app.Settle()
	app.Type("id:spend-field", "abc")
	app.Settle()
	app.Screenshot("settings-spend-limit")
}

const serverSettingsOwnerHello = `{"connection":"new","user":{"id":"u1","name":"Test owner","role":"owner"},"server":{"pocketVersion":"0.30.1","approvalRule":"others"}}`

// TestServerSettingsFollowHello checks that the open Server page gains the owner and controls after hello.
func TestServerSettingsFollowHello(t *testing.T) {
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.hello = nil
		a.conn.State = connConnecting
	})
	remember(t, app, a)
	w := settingsAt(t, a, "server")
	inspectorDo(app, a, func() {
		a.handle(pocket.Event{Name: "hello", Data: []byte(serverSettingsOwnerHello)})
	})
	if !app.Exists("id:approval-rule") || !w.HasText("Test owner (owner)") {
		t.Errorf("open Settings > Server did not get the owner or approval control from hello; got %q", w.Texts())
	}
}

// TestSettingsSearchSurvivesHello checks that the query and its field survive hello.
func TestSettingsSearchSurvivesHello(t *testing.T) {
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.hello = nil
		a.conn.State = connConnecting
	})
	remember(t, app, a)
	w := settingsAt(t, a, "server")
	const search = "label:Search settings"
	const query = "Test owner"
	app.Type(search, query)
	inspectorDo(app, a, func() {
		a.handle(pocket.Event{Name: "hello", Data: []byte(serverSettingsOwnerHello)})
	})
	var saved string
	inspectorDo(app, a, func() { saved = a.prefs.query.GetUntracked() })
	if saved != query {
		t.Errorf("saved Settings query = %q, want %q", saved, query)
	}
	if got := app.Find(search).Text; got != query {
		t.Errorf("visible Settings query = %q, want %q", got, query)
	}
	if !w.HasText("Test owner (owner)") {
		t.Errorf("search did not find the owner from hello; got %q", w.Texts())
	}
}

// TestSettingsKeepFocusAtHelloAndModules checks that live server facts keep the Settings search focused.
func TestSettingsKeepFocusAtHelloAndModules(t *testing.T) {
	a, w := startServerSettings(t, "owner", &serverSettingsFake{})
	app := w.app
	const search = "label:Search settings"
	const query = "Team modules"
	app.Type(search, query)
	before := app.Find(search)
	if before.Text != query || !before.Focused {
		t.Fatalf("before update: Settings search has text %q and focus %v, want %q and focus", before.Text, before.Focused, query)
	}
	kept := func(step string) {
		t.Helper()
		field := app.Find(search)
		if field.ID != before.ID || field.Text != query || !field.Focused {
			t.Fatalf("%s rebuilt or blurred the Settings search: ID %d to %d, text %q, focused %v", step, before.ID, field.ID, field.Text, field.Focused)
		}
	}
	inspectorDo(app, a, func() {
		a.handle(pocket.Event{Name: "hello", Data: []byte(serverSettingsOwnerHello)})
	})
	kept("hello")
	// The fake's 404 responses turn both modules off. Wait before toggling them.
	inspectorWait(t, app, func() bool { return !a.team.loading && !a.desk.loading })
	inspectorHas(t, app, "id:settings-server-team-modules", "/^None$/")
	inspectorDo(app, a, func() { a.team.on = !a.team.on; a.invalidateDerived() })
	kept("team change")
	inspectorHas(t, app, "id:settings-server-team-modules", "/^team$/")
	inspectorDo(app, a, func() { a.desk.on = !a.desk.on; a.invalidateDerived() })
	kept("desk change")
	inspectorHas(t, app, "id:settings-server-team-modules", `"team, desk"`)
	app.Clear(search)
	inspectorHas(t, app, "id:settings-server-pi-pocket", `"0.30.1"`)
}

// TestSettingsOpenWithoutLastSearch checks that reopening Settings clears the search and shows the requested page.
func TestSettingsOpenWithoutLastSearch(t *testing.T) {
	app, a := startWindow(t, testOptions(t), teamFixture)
	remember(t, app, a)
	settingsAt(t, a, "server")
	const search = "label:Search settings"
	const query = "Sign out"
	app.Type(search, query)
	if got := app.Find(search).Text; got != query {
		t.Fatalf("Settings query = %q, want %q", got, query)
	}
	inspectorDo(app, a, a.closeSettings)

	w := settingsAt(t, a, "github")
	if got := app.Find(search).Text; got != "" {
		t.Errorf("reopened Settings kept search %q, want empty", got)
	}
	if !app.Exists(w.in("role:header GitHub")) || w.HasText("Results") {
		t.Errorf("reopened Settings did not show the GitHub page; got %q", w.Texts())
	}
}

// TestSettingsKeepWithoutShapeChange checks that an unrelated update keeps the search field.
func TestSettingsKeepWithoutShapeChange(t *testing.T) {
	a, w := startServerSettings(t, "owner", &serverSettingsFake{})
	const search = "label:Search settings"
	before := w.app.Find(search).ID
	inspectorDo(w.app, a, func() {}) // an unrelated revision
	if got := w.app.Find(search).ID; got != before {
		t.Errorf("unrelated revision rebuilt the Settings search field: ID %d to %d", before, got)
	}
}
