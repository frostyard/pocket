package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
)

// composer is the message field's state.
type composer struct {
	files              map[int][]*composerFile
	picking, queueBusy bool
	session            int
	draft              string
	drafts             map[int]string
	history            []string
	// owner is the account the drafts and history belong to; empty when
	// nobody is signed in.
	owner accountKey
	// kept is what each account left behind when the window signed out of
	// it, until it signs in again. Drafts never go to the disk, so another
	// server or user never sees them.
	kept           map[accountKey]composerKept
	sending        bool
	pendingText    string
	pendingSession int
	// pendingBefore holds the queued messages that were in the view when the
	// send started. A message that is not one of them is that send, which the
	// server now lists: the dock names a message by its identity, never by its
	// text.
	pendingBefore map[int]bool
	// pendingTasks are the @agent commands whose task creation waits, so a
	// failure or a sign-out puts each command back in its session's draft once.
	pendingTasks []*taskRecovery
	// queueRecovered are the queued messages already copied into a draft, by
	// session and queued message, so a retried Edit copies one only once.
	queueRecovered map[queueKey]string

	// sel is the suggestion chosen with the arrows.
	sel int
	// prompts are the session's templates and skills, for /.
	prompts    []pocket.Prompt
	promptsFor int
	// answers are what the person filled in on question cards, by
	// approval and field.
	answers  map[string]map[string]string
	answered map[string]bool
	// pin is the subagents bar's state above the field: which session's
	// list is unfolded, and what each session's bar was put away after.
	pin subagentPin
}

// composerKept is what the composer held for 1 account when the window left
// it.
type composerKept struct {
	drafts  map[int]string
	history []string
}

// adopt takes the drafts and history of account key, after moving the ones
// held now to the account they belong to. The same account, signed in
// again, gets its own back; another server or user gets nothing.
func (cp *composer) adopt(key accountKey) {
	if cp.owner == key {
		return
	}
	session := cp.session
	cp.stash()
	cp.session = session // the session shown stays; its text is the new account's
	kept := cp.kept[key]
	if cp.kept != nil {
		delete(cp.kept, key)
	}
	cp.owner = key
	cp.drafts, cp.history = kept.drafts, kept.history
	if cp.drafts == nil {
		cp.drafts = map[int]string{}
	}
	cp.draft = cp.drafts[cp.session]
}

// stash moves the drafts and history held now to kept, under the account
// they belong to, and empties the composer: the field's text is the draft of
// the session shown. What was held before any account signed in is dropped,
// because it belongs to no server.
func (cp *composer) stash() {
	if cp.drafts == nil {
		cp.drafts = map[int]string{}
	}
	cp.drafts[cp.session] = cp.draft
	if cp.owner.set() && cp.holdsDrafts() {
		if cp.kept == nil {
			cp.kept = map[accountKey]composerKept{}
		}
		cp.kept[cp.owner] = composerKept{drafts: cp.drafts, history: cp.history}
	}
	cp.owner = accountKey{}
	cp.session, cp.draft, cp.sel = 0, "", 0
	cp.drafts, cp.history = map[int]string{}, nil
}

// holdsDrafts reports whether the composer holds a draft or a history entry
// worth keeping.
func (cp *composer) holdsDrafts() bool {
	if len(cp.history) > 0 {
		return true
	}
	for _, d := range cp.drafts {
		if d != "" {
			return true
		}
	}
	return false
}

// reset keeps the draft of the session left and takes the one of id.
func (cp *composer) reset(id int) {
	if cp.drafts == nil {
		cp.drafts = map[int]string{}
	}
	cp.drafts[cp.session] = cp.draft
	cp.session = id
	cp.draft = cp.drafts[id]
	cp.sel = 0
}

// taskRecovery is one @agent command whose task creation waits: the command
// text and the session it came from, so a failure puts the command back there.
type taskRecovery struct {
	text    string
	session int
}

// resetRequests releases state whose completion will be discarded on sign-out.
// Keep an unacknowledged send, and the command of a task that did not start, as
// a draft in its original session. The queue's recovery markers go with the
// view they were read from.
func (cp *composer) resetRequests() {
	if cp.pendingText != "" {
		if cp.drafts == nil {
			cp.drafts = map[int]string{}
		}
		draft := cp.drafts[cp.pendingSession]
		if cp.session == cp.pendingSession {
			draft = cp.draft
		}
		if strings.TrimSpace(draft) == "" {
			draft = cp.pendingText
		} else {
			draft = cp.pendingText + "\n\n" + draft
		}
		cp.drafts[cp.pendingSession] = draft
		if cp.session == cp.pendingSession {
			cp.draft = draft
		}
	}
	for _, t := range cp.pendingTasks {
		cp.restoreDraft(t.session, t.text, nil)
	}
	cp.pendingTasks = nil
	cp.sending, cp.pendingText, cp.pendingSession = false, "", 0
	cp.pendingBefore = nil
	// Uploaded paths belong to the old authenticated server, never a new sign-in.
	for _, files := range cp.files {
		for _, f := range files {
			if f.cancel != nil {
				f.cancel()
			}
		}
	}
	cp.files = nil
	cp.picking, cp.queueBusy = false, false
	cp.queueRecovered = nil
	cp.answered, cp.answers = nil, nil
	cp.prompts, cp.promptsFor = nil, 0
	// The peeks watched and the unfolded list belong to the sessions of the
	// sign-in left: a session ID is that server's.
	cp.pin.peeked, cp.pin.open = nil, 0
}

// suggestion is one completion of what the field starts with.
type suggestion struct {
	insert, title, detail, icon string
}

// builtins are the commands Pocket runs itself.
var builtins = []suggestion{
	{insert: "/new", title: "/new", detail: "Choose a folder for a new session", icon: "pocket-new"},
	{insert: "/stop", title: "/stop", detail: "Stop the run (Esc)", icon: "process-stop"},
	{insert: "/compact", title: "/compact", detail: "Compact the context", icon: "edit-clear-all"},
	{insert: "/plan", title: "/plan", detail: "Turn plan mode on or off", icon: "view-list"},
	{insert: "/rename ", title: "/rename", detail: "Rename the session", icon: "square-pen"},
	{insert: "/archive", title: "/archive", detail: "Archive the session", icon: "archive"},
}

// loadPrompts reads the session's templates and skills once.
func (a *App) loadPrompts() {
	id := a.current
	if id == 0 || a.composer.promptsFor == id {
		return
	}
	a.composer.promptsFor = id
	var got []pocket.Prompt
	a.request("Reading the session's commands", func(ctx context.Context, c *pocket.Client) error {
		var err error
		got, err = c.Prompts(ctx, id)
		return err
	}, func(err error) {
		if err == nil && a.composer.promptsFor == id {
			a.composer.prompts = got
		}
	})
}

// complete puts a suggestion in the field.
func (a *App) complete(s suggestion) {
	a.composer.draft = s.insert
	a.composer.sel = 0
}

func (a *App) postComposerSend(text, mode string) {
	id, client := a.current, a.link.client
	a.post(func() {
		if a.link.client != client {
			return
		}
		if a.current != id {
			a.composer.restoreDraft(id, text, nil)
			return
		}
		a.send(text, mode)
	})
}

func newRequestID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "pocket-" + hex.EncodeToString(b)
}

// send sends what the person wrote: a command Pocket runs itself, a task
// for a named agent, or a message for Pi.
func (a *App) send(text, mode string) {
	text = strings.TrimSpace(text)
	cp := &a.composer
	id := a.current
	files := cp.filesFor(id)
	if id == 0 || cp.sending || !cp.filesReady() || !a.canSteer() || (text == "" && len(files) == 0) {
		return
	}
	// Local commands and agent tasks have different routes and cannot consume uploads.
	if len(files) > 0 && (strings.HasPrefix(text, "/") || strings.HasPrefix(text, "@")) {
		if strings.TrimSpace(cp.draft) != text {
			cp.restoreDraft(id, text, nil)
		}
		a.toast("Send attachments with a message to this session, without a slash command or @agent prefix")
		return
	}
	if strings.TrimSpace(cp.draft) == text {
		cp.draft = ""
	}
	cp.history = append(cp.history, text)
	if cmd, args, _ := strings.Cut(text, " "); strings.HasPrefix(text, "/") {
		if a.runBuiltin(cmd, strings.TrimSpace(args)) {
			return
		}
	}
	if strings.HasPrefix(text, "@") && a.team.on {
		name, task, _ := strings.Cut(text[1:], " ")
		if p := a.team.agent(name); p != nil && strings.TrimSpace(task) != "" {
			a.startAgentTask(id, p, strings.TrimSpace(task), "", text)
			return
		}
	}
	cp.sending = true
	cp.pendingText, cp.pendingSession = text, id
	cp.pendingBefore = map[int]bool{}
	if a.view != nil {
		for _, q := range a.view.Inbox {
			cp.pendingBefore[q.ID] = true
		}
	}
	cp.files[id] = nil
	var attachments []pocket.Attachment
	for _, f := range files {
		attachments = append(attachments, f.file)
	}
	reqID := newRequestID()
	a.console.Add(levelCommand, "send", truncate(firstLine(text), 120))
	a.request("Sending", func(ctx context.Context, c *pocket.Client) error {
		if len(attachments) > 0 {
			_, err := c.SubmitAttachments(ctx, id, text, reqID, mode, attachments)
			return err
		}
		_, err := c.Submit(ctx, id, text, reqID, mode)
		return err
	}, func(err error) {
		cp.sending = false
		cp.pendingText, cp.pendingSession = "", 0
		cp.pendingBefore = nil
		if err != nil {
			cp.restoreDraft(id, text, files)
			a.toast("Not sent: " + err.Error())
		}
	})
}

// runBuiltin runs a command Pocket handles itself; false for others.
func (a *App) runBuiltin(cmd, args string) bool {
	id := a.current
	switch cmd {
	case "/new":
		cwd := ""
		if s := a.byID[id]; s != nil {
			cwd = s.Cwd
		}
		a.newSession(cwd)
	case "/stop":
		a.stop()
	case "/compact":
		a.request("Compacting", func(ctx context.Context, c *pocket.Client) error { return c.Compact(ctx, id) }, nil)
	case "/plan":
		on := !a.view.Plan.On
		a.request("Plan mode", func(ctx context.Context, c *pocket.Client) error { return c.Plan(ctx, id, on) }, nil)
	case "/rename":
		if args != "" {
			a.rename(id, args)
		}
	case "/archive":
		a.archive(id, true)
	default:
		return false
	}
	return true
}

// stop stops the run of the session shown.
func (a *App) stop() {
	id := a.current
	if id == 0 || !a.view.Live.Busy {
		return
	}
	a.console.Add(levelCommand, "send", "Stop")
	a.request("Stopping", func(ctx context.Context, c *pocket.Client) error { return c.Abort(ctx, id) }, nil)
}

// startAgentTask starts a linked session as agent p from session source, and
// opens it. command is the @agent text the composer sent, which goes back into
// its session's draft if the task cannot start; the agent page's form sends
// none. Each call is one command with one idempotency key: a retry by the
// person is a new command.
func (a *App) startAgentTask(source int, p *pocket.Persona, task, repository, command string) {
	cp := &a.composer
	key := newRequestID()
	agent := p.ID
	// Where the person is now, not source: the agent page starts a task from
	// another session and stays on the page. A late answer opens the new
	// session only where the person still is.
	current, view, selected := a.current, a.view, a.selected
	var pending *taskRecovery
	if command != "" {
		pending = &taskRecovery{text: command, session: source}
		cp.pendingTasks = append(cp.pendingTasks, pending)
	}
	var started int
	a.toast(fmt.Sprintf("Starting %s…", p.Name))
	a.request("Starting "+p.Name, func(ctx context.Context, c *pocket.Client) error {
		var err error
		started, err = c.TeamStart(ctx, source, agent, task, key, repository, true)
		return err
	}, func(err error) {
		cp.pendingTasks = slices.DeleteFunc(cp.pendingTasks, func(t *taskRecovery) bool { return t == pending })
		if err != nil {
			if pending != nil {
				cp.restoreDraft(pending.session, pending.text, nil)
			}
			a.toast("Task not started: " + err.Error())
			return
		}
		if started == 0 {
			return
		}
		// Open it only where the person still is: the same session, view and place.
		if a.current == current && a.view == view && a.selected == selected {
			a.loading = started
			a.open(started)
			return
		}
		a.toast(fmt.Sprintf("%s started in session %d", p.Name, started))
	})
}

// approvalsDockShare is the tallest the dock draws, in percent of the pane
// it sits in, before it scrolls: a short card takes its own height, a tall
// one scrolls inside its share, and the field stays whole with its Answer
// button 1 scroll away. The dock and its content column let go of their
// height (MinHeight(0)): the cards shrink into the share the dock takes
// rather than past it, and the dock gives way to the docks under it, the
// queue and the field, when all of them together are taller than the pane.
const approvalsDockShare = 50

func choiceChosen(value, label string, multiple bool) bool {
	if !multiple {
		return value == label
	}
	return slices.Contains(strings.Split(value, "\n"), label)
}

func toggleChoice(value, label string, multiple bool) string {
	if !multiple {
		return label
	}
	var parts []string
	if value != "" {
		parts = strings.Split(value, "\n")
	}
	if i := slices.Index(parts, label); i >= 0 {
		parts = slices.Delete(parts, i, i+1)
	} else {
		parts = append(parts, label)
	}
	return strings.Join(parts, "\n")
}

// answer allows or denies an approval, or answers a question.
func (a *App) answer(ap *pocket.Approval, allow bool, values map[string]string) {
	cp := &a.composer
	if cp.answered == nil {
		cp.answered = map[string]bool{}
	}
	cp.answered[ap.ID] = true
	id := ap.ID
	verb := map[bool]string{true: "Allowed", false: "Denied"}[allow]
	if ap.Form != nil {
		verb = map[bool]string{true: "Answered", false: "Declined"}[allow]
	}
	a.console.Add(levelCommand, "approve", verb+" "+ap.Tool+": "+truncate(ap.Subject, 100))
	a.request(verb, func(ctx context.Context, c *pocket.Client) error {
		return c.Answer(ctx, id, allow, values)
	}, func(err error) {
		if err != nil {
			delete(cp.answered, id)
			a.toast(verb + " failed: " + err.Error())
		}
	})
}

// answerFirst allows or denies the first call waiting in the session.
func (a *App) answerFirst(allow bool) {
	for i := range a.view.Approvals {
		ap := &a.view.Approvals[i]
		if ap.Form == nil && !a.composer.answered[ap.ID] {
			a.answer(ap, allow, nil)
			return
		}
	}
}

func (a *App) userName(id string) string {
	if id == "" || a.hello == nil {
		return ""
	}
	for _, u := range a.hello.Users {
		if u.ID == id {
			return u.Name
		}
	}
	return ""
}

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) composerView(cx *core.Scope) core.Node { return nil }

func (a *App) approvalsDock(cx *core.Scope) core.Node { return nil }

func (a *App) modelChip(cx *core.Scope) core.Node { return nil }
