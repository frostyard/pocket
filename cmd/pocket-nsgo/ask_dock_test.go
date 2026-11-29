package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/frostyard/pocket/internal/pocket"
)

// askTitle names the card whose box the tests point at and scroll.
const askTitle = "Before the tests run"

// longQuestion is 1 question taller than the window: a long text and 2 fields,
// each with a long label and choices that describe themselves.
func longQuestion() pocket.Approval {
	sentence := "Write the reason in full sentences; the reviewer reads it without the rest of the thread. "
	choice := func(label string) pocket.AskChoice {
		return pocket.AskChoice{Label: label, Description: strings.Repeat(sentence, 3)}
	}
	return pocket.Approval{ID: "ask1", Tool: "ask", Form: &pocket.AskForm{
		Title:  askTitle,
		Text:   strings.Repeat("This question is taller than the window, so the dock must scroll to show all of it. ", 6),
		Submit: "Answer",
		Fields: []pocket.AskField{
			{Name: "scope", Header: "Scope", Label: strings.Repeat("Which scope does the change take? ", 2),
				Choices: []pocket.AskChoice{choice("The whole repository"), choice("The composer only"), choice("The docs only")},
				Value:   "The composer only"},
			{Name: "areas", Header: "Areas", Label: strings.Repeat("Which areas does it cover? ", 2), Multiple: true,
				Choices: []pocket.AskChoice{choice("The tests"), choice("The dock"), choice("The transcript")},
				Value:   "The tests"},
		},
	}}
}

// askHeight is the window's height in the dock's tests.
const askHeight = 420

// longAskTester draws the docks and the field with 1 long question
// waiting, and what setUp adds to the session's view.
func longAskTester(t *testing.T, setUp func(a *App)) (*nsgotest.App, *App) {
	t.Helper()
	return startDocks(t, dockWidthPt, askHeight, func(a *App) {
		a.current = 7
		a.view = pocket.NewView()
		a.view.Approvals = []pocket.Approval{longQuestion()}
		if setUp != nil {
			setUp(a)
		}
	}, conversationDocks)
}

// fullQueue fills the queue dock as a busy session with 8 waiting messages
// and 1 held one does, as TestQueueDockKeepsComposerVisible draws it.
func fullQueue(a *App) {
	a.view.Live.Busy = true
	long := strings.Repeat("A long waiting message. ", 13)
	for i := range 8 {
		a.view.Inbox = append(a.view.Inbox, pocket.QueueRow{ID: 40 + i, By: "u1", Mode: "followUp", Text: "[from: Brian] " + long})
	}
	a.view.Held = []pocket.HeldMessage{{Key: "h1", By: "u1", Text: strings.Repeat("held ", 400)}}
}

// askDockScrollsToTheAnswer checks, after the dock scrolled, that the Answer
// button is whole in the window and above the composer, which never covers it.
func askDockScrollsToTheAnswer(t *testing.T, app *nsgotest.App, field core.Bounds) {
	t.Helper()
	answer := app.Find("role:button Answer").WindowFrame()
	if !dockWhole(answer, askHeight) {
		t.Errorf("the answer button is out of the window: %+v", answer)
	}
	if answer.Origin.Y+answer.Size.Height > field.Origin.Y {
		t.Errorf("the composer covers the answer button: button %+v, field %+v", answer, field)
	}
}

// askField is the composer field's frame, which must be whole.
func askField(t *testing.T, app *nsgotest.App) core.Bounds {
	t.Helper()
	field := app.Find("id:composer").WindowFrame()
	if !dockWhole(field, askHeight) {
		t.Fatalf("the composer field is out of the window: %+v: %q", field, app.Texts())
	}
	return field
}

// A question taller than the window scrolls in the dock: the person reaches
// its Answer button by scrolling, and the composer stays whole.
func TestAskDockScrollsToTheAnswer(t *testing.T) {
	app, _ := longAskTester(t, nil)
	field := askField(t, app)
	app.Find("text:" + askTitle)
	app.Scroll("id:approvals-dock", 4000)
	askDockScrollsToTheAnswer(t, app, field)
}

// The keyboard reaches the end of a long question too: Tab to the Answer
// button brings it into the dock's view. NSGo's scroll views take Page Down
// and End from the platform, so the headless test reveals the button as the
// focus does.
func TestAskDockKeysScrollToTheAnswer(t *testing.T) {
	app, _ := longAskTester(t, nil)
	field := askField(t, app)
	app.ScrollIntoView("role:button Answer")
	askDockScrollsToTheAnswer(t, app, field)
}

// A long question beside a full queue dock never pushes the composer out:
// the approvals dock gives way to the queue and to the field, and scrolling
// still reaches its Answer button.
func TestAskDockShrinksBesideAFullQueue(t *testing.T) {
	app, _ := longAskTester(t, fullQueue)
	field := askField(t, app)
	if send := app.Find("id:composer-send").WindowFrame(); !dockWhole(send, askHeight) {
		t.Fatalf("the send button is out of the window: %+v", send)
	}
	app.Scroll("id:approvals-dock", 4000)
	askDockScrollsToTheAnswer(t, app, field)
	// The queue dock sits between the question and the field: the Answer
	// button shows above it, not under it.
	answer := app.Find("role:button Answer").WindowFrame()
	queue := app.Find("text:8 messages waiting for Pi").WindowFrame()
	if answer.Origin.Y+answer.Size.Height > queue.Origin.Y {
		t.Errorf("the queue dock covers the answer button: button %+v, queue %+v", answer, queue)
	}
}

// approvalsHTTP records the answers sent to the approvals route.
func approvalsHTTP(answers chan<- string) dockHTTP {
	return func(r *http.Request) (*http.Response, error) {
		if !strings.HasPrefix(r.URL.Path, "/api/approvals/") {
			return snapshotHTTP{}.RoundTrip(r)
		}
		var body struct {
			Allow  bool              `json:"allow"`
			Values map[string]string `json:"values"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		answer := strings.TrimPrefix(r.URL.Path, "/api/approvals/") + map[bool]string{true: " allow", false: " deny"}[body.Allow]
		if body.Values != nil {
			answer += " " + body.Values["scope"]
		}
		answers <- answer
		return reply(r, `{}`), nil
	}
}

// A call waits above the field: Allow sends the answer, Alt+N denies the
// next one, and a call a subagent waits on leads to the subagent.
func TestApprovalCardAllowsAndDenies(t *testing.T) {
	answers := make(chan string, 4)
	app, a := startDocks(t, dockWidthPt, dockHeightPt, func(a *App) {
		a.current = 7
		a.view = pocket.NewView()
		a.hello.Users = []pocket.User{{ID: "u2", Name: "Alia"}}
		a.view.Approvals = []pocket.Approval{
			{ID: "ap1", Tool: "bash", Subject: "git push origin main", Reason: "It pushes to the default branch", RequestedBy: "u2"},
			{ID: "ap2", Tool: "edit", Subject: "README.md"},
		}
		a.link.client.HTTP = &http.Client{Transport: approvalsHTTP(answers)}
	}, conversationDocks)
	for _, want := range []string{"Allow bash?", "for Alia", "git push origin main", "It pushes to the default branch", "Allow edit?"} {
		if !app.Exists("text:" + want) {
			t.Errorf("the dock lacks %q: %q", want, app.Texts())
		}
	}
	app.Press("id:approvals-dock >> role:button Allow >> nth=0")
	if got := <-answers; got != "ap1 allow" {
		t.Fatalf("Allow sent %q", got)
	}
	if !a.composer.answered["ap1"] {
		t.Fatal("the answered call is not marked busy")
	}
	app.Key("alt+n")
	if got := <-answers; got != "ap2 deny" {
		t.Fatalf("Alt+N sent %q", got)
	}

	// A subagent's call: Open leads to it.
	a.view.Approvals = nil
	a.byID[7] = &pocket.Session{ID: 7, Approval: &pocket.SessionApproval{ConversationID: 12, Tool: "bash", Subject: "make test"}}
	dockRedraw(app, a)
	if !app.Exists("text:A subagent waits for you") {
		t.Fatalf("no subagent card: %q", app.Texts())
	}
	app.Press("role:button Open")
	if a.current != 12 {
		t.Fatalf("Open showed session %d, want 12", a.current)
	}
}

// A question's choices toggle, its answer waits for every field, and
// Answer sends the values filled in.
func TestAskFormAnswers(t *testing.T) {
	answers := make(chan string, 2)
	app, a := startDocks(t, dockWidthPt, 900, func(a *App) {
		a.current = 7
		a.view = pocket.NewView()
		a.view.Approvals = []pocket.Approval{{ID: "ask2", Tool: "ask", Form: &pocket.AskForm{Title: "Which scope?", Fields: []pocket.AskField{
			{Name: "scope", Label: "Scope", Choices: []pocket.AskChoice{{Label: "Repository"}, {Label: "Composer"}}, Other: true},
		}}}}
		a.link.client.HTTP = &http.Client{Transport: approvalsHTTP(answers)}
	}, conversationDocks)
	if app.Enabled("role:button Answer") {
		t.Fatal("an empty question can be answered")
	}
	app.Press("role:button Composer")
	if !app.Enabled("role:button Answer") {
		t.Fatal("a chosen answer cannot be sent")
	}
	app.Type("label:Other answer", "The docs")
	if got := a.composer.answers["ask2"]["scope"]; got != "The docs" {
		t.Fatalf("the other answer is %q", got)
	}
	app.Press("role:button Answer")
	if got := <-answers; got != "ask2 allow The docs" {
		t.Fatalf("Answer sent %q", got)
	}
}

// A named choice replaces an own answer on a field of several choices, and
// an own answer replaces the choices: Pocket sends what the card shows,
// never the replaced text with the choices (frostyard/pocket#129).
func TestAskNamedChoiceReplacesOther(t *testing.T) {
	answers := make(chan string, 2)
	app, a := startDocks(t, dockWidthPt, 900, func(a *App) {
		a.current = 7
		a.view = pocket.NewView()
		a.view.Approvals = []pocket.Approval{
			{ID: "ask2", Tool: "ask", Form: &pocket.AskForm{Title: "Which scope?", Fields: []pocket.AskField{
				{Name: "scope", Label: "Scope", Choices: []pocket.AskChoice{{Label: "Repository"}, {Label: "Composer"}}, Other: true, Multiple: true},
			}}},
			{ID: "ask3", Tool: "ask", Form: &pocket.AskForm{Title: "Which part?", Fields: []pocket.AskField{
				{Name: "scope", Label: "Part", Choices: []pocket.AskChoice{{Label: "Inbox"}, {Label: "Board"}}, Other: true, Multiple: true},
			}}},
		}
		a.link.client.HTTP = &http.Client{Transport: approvalsHTTP(answers)}
	}, conversationDocks)
	other := "label:Other answer >> nth=0"
	app.Type(other, "The docs")
	app.Press("role:button Repository")
	app.Press("role:button Composer")
	if got := a.composer.answers["ask2"]["scope"]; got != "Repository\nComposer" {
		t.Fatalf("the choices keep the own answer: %q", got)
	}
	if got := app.Find(other).Text; got != "" {
		t.Fatalf("the own answer still shows %q after a choice replaced it", got)
	}
	// An own answer that reads as a choice's label is no choice: a choice
	// replaces it, also the choice of that label.
	app.Type("label:Other answer >> nth=1", "Inbox")
	if app.Find("role:button Inbox").Props.Selected {
		t.Fatal("an own answer shows as the choice of its label")
	}
	app.Press("role:button Board")
	if got := a.composer.answers["ask3"]["scope"]; got != "Board" {
		t.Fatalf("Board after the own answer \"Inbox\" keeps it: %q", got)
	}
	app.Type("label:Other answer >> nth=1", "Inbox")
	app.Press("role:button Inbox")
	if got := a.composer.answers["ask3"]["scope"]; got != "Inbox" {
		t.Fatalf("Inbox after the own answer \"Inbox\" is %q", got)
	}
	// Typing an own answer replaces the choices.
	app.Type("label:Other answer >> nth=1", "The rail")
	if got := a.composer.answers["ask3"]["scope"]; got != "The rail" {
		t.Fatalf("the own answer keeps the choices: %q", got)
	}
	if app.Find("role:button Board").Props.Selected {
		t.Fatal("the choice still shows chosen after an own answer replaced it")
	}
	app.Press("role:button Answer >> nth=0")
	if got := <-answers; got != "ask2 allow Repository\nComposer" {
		t.Fatalf("Answer sent %q, want the chosen choices alone", got)
	}
}
