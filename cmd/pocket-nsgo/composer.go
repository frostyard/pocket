package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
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
	// text is the field's text as the view shows it: the draft, kept in a
	// signal so that the field keeps its focus and caret across the
	// window's changes. The field writes it and draft at once; a change of
	// draft by the logic reaches it on the next change of the window.
	text *core.Signal[string]
	// sel is the suggestion chosen with the arrows.
	sel int
	// prompts are the session's templates and skills, for /.
	prompts    []pocket.Prompt
	promptsFor int
	// answers are what the person filled in on question cards, by
	// approval and field.
	answers  map[string]map[string]string
	answered map[string]bool
	// own marks the fields of choices whose answer is an own answer the
	// person typed, by approval and field: a typed text never counts as a
	// choice, even when it reads as one.
	own map[string]map[string]bool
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
	cp.answered, cp.answers, cp.own = nil, nil, nil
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
		// The field emptied when Enter was pressed; a send that can no
		// longer go (a send already out, an upload not ready, steering
		// taken away) gives the words back to the draft (#149).
		if a.current != id || !a.canSend(id) {
			a.composer.restoreDraft(id, text, nil)
			return
		}
		a.send(text, mode)
	})
}

// canSend reports whether the composer of session id can send now.
func (a *App) canSend(id int) bool {
	cp := &a.composer
	return id != 0 && !cp.sending && cp.filesReady() && a.canSteer()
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
	if !a.canSend(id) || (text == "" && len(files) == 0) {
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
		if a.runExtensionCommand(text) {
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

// ownAnswer reports whether value, a field's starting value, is an own
// answer rather than its choices: a value that is not the labels of
// choices alone.
func ownAnswer(value string, choices []pocket.AskChoice, multiple bool) bool {
	if value == "" {
		return false
	}
	parts := []string{value}
	if multiple {
		parts = strings.Split(value, "\n")
	}
	for _, part := range parts {
		if !slices.ContainsFunc(choices, func(ch pocket.AskChoice) bool { return ch.Label == part }) {
			return true
		}
	}
	return false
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

// callWaits reports whether a call waits in the session for Allow or Deny.
func (a *App) callWaits() bool {
	for _, ap := range a.view.Approvals {
		if ap.Form == nil && !a.composer.answered[ap.ID] {
			return true
		}
	}
	return false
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

// suggestions completes a / command or an @agent at the start of the draft.
func (a *App) suggestions() []suggestion {
	d := a.composer.draft
	if strings.ContainsAny(d, " \n") || len(d) == 0 {
		return nil
	}
	q := strings.ToLower(d[1:])
	var out []suggestion
	switch d[0] {
	case '/':
		all := slices.Clone(builtins)
		if a.hello != nil {
			for _, x := range a.hello.Server.ExtensionCommands {
				all = append(all, suggestion{insert: "/" + x.Name + " ", title: "/" + x.Name, detail: x.Description, icon: "pocket-sparkle"})
			}
		}
		for _, p := range a.composer.prompts {
			icon := "text-x-generic"
			if p.Skill {
				icon = "pocket-sparkle"
			}
			all = append(all, suggestion{insert: "/" + p.Name + " ", title: "/" + p.Name, detail: p.Description, icon: icon})
		}
		for _, s := range all {
			if q == "" || fuzzyMatch(q, strings.TrimPrefix(s.title, "/")) {
				out = append(out, s)
			}
		}
	case '@':
		for _, p := range a.team.agents {
			if q == "" || fuzzyMatch(q, p.ID+" "+p.Name) {
				detail := "Start a task for " + p.Name
				if p.Role != "agent" {
					detail += " (" + p.Role + ")"
				}
				out = append(out, suggestion{insert: "@" + p.ID + " ", title: "@" + p.ID, detail: detail, icon: "pocket-agent"})
			}
		}
	}
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}

// fuzzyMatch reports whether every rune of query appears in text in order,
// ignoring case, as the palette matches.
func fuzzyMatch(query, text string) bool {
	q := []rune(strings.ToLower(strings.TrimSpace(query)))
	t := []rune(strings.ToLower(text))
	qi := 0
	for ti := 0; ti < len(t) && qi < len(q); ti++ {
		if t[ti] == q[qi] {
			qi++
		}
	}
	return qi == len(q)
}

// dockWidth is the conversation's reading width, which the field and the
// docks above it keep.
const dockWidth core.Points = 860

// dockIcon is the size of a dock's icons.
const dockIcon core.Points = 16

// composerMinLines and composerMaxLines are the field's least and most
// lines; past the most it scrolls.
const composerMinLines, composerMaxLines = 1, 12

// dock centers a dock's content in the conversation's reading width, with
// top and bottom insets of its own; style is the dock's own size in the
// pane's column.
func dock(top, bottom core.Points, style core.Style, content ...core.Node) core.Node {
	return core.View{Style: style.Merge(core.Style{AlignItems: core.AlignCenter, MinWidth: core.Pt(0),
		Padding: core.Edges{Top: top, Right: workspaceui.SpaceXL, Bottom: bottom, Left: workspaceui.SpaceXL}}),
		Children: []core.Node{core.View{Style: style.Merge(core.Style{Width: core.Pct(100), MaxWidth: core.Pt(dockWidth), MinWidth: core.Pt(0),
			MaxHeight: core.Pct(100), Gap: workspaceui.SpaceS}), Children: content}}}
}

// dockPanel is a dock's surface: the kit's panel in a hairline, rounded as
// a card.
func dockPanel(cx *core.Scope, style core.Style, children ...core.Node) core.View {
	colors, kit := ui.ColorsOf(cx), workspaceui.ColorsOf(cx)
	return core.View{Style: core.Style{Padding: core.Symmetric(workspaceui.SpaceS, workspaceui.SpaceM), Gap: workspaceui.SpaceXS,
		CornerRadius: ui.RadiusCard, BorderWidth: 1, MinWidth: core.Pt(0)}.Merge(style),
		StyleFunc: func() core.Style { return core.Style{Background: kit.Panel(), BorderColor: colors.Border()} }, Children: children}
}

// tonedPanel is a block on a tone's fill and line, as the kit's banner.
func tonedPanel(cx *core.Scope, tone workspaceui.Tone, style core.Style, children ...core.Node) core.Node {
	kit := workspaceui.ColorsOf(cx)
	return core.View{Style: core.Style{Padding: core.All(workspaceui.SpaceM), Gap: workspaceui.SpaceS, CornerRadius: ui.RadiusCard,
		BorderWidth: 1, MinWidth: core.Pt(0)}.Merge(style),
		StyleFunc: func() core.Style { return core.Style{Background: kit.Fill(tone), BorderColor: kit.Line(tone)} }, Children: children}
}

// pressRow is a row that presses as a button: label names it, tooltip is
// shown over it when set, selected marks it chosen with the kit's soft
// fill.
func pressRow(cx *core.Scope, label, tooltip string, selected func() bool, press func(), style core.Style, children ...core.Node) core.Node {
	colors, kit := ui.ColorsOf(cx), workspaceui.ColorsOf(cx)
	b := base.Button{Label: label, Selected: selected, OnPress: func(core.PressEvent) { press() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, MinWidth: core.Pt(0),
			Padding: core.Symmetric(workspaceui.SpaceXS, workspaceui.SpaceS), CornerRadius: ui.RadiusControl, Cursor: core.CursorPointer}.Merge(style),
		StyleFunc: func() core.Style {
			return core.Style{Hover: &core.Style{Background: colors.Hover()}, Selected: &core.Style{Background: kit.Selected()},
				FocusVisible: ui.FocusRing(cx, 2)}
		}, Children: children}
	if tooltip == "" {
		return b
	}
	return ui.Tooltip{Text: tooltip, Trigger: b, Style: core.Style{MinWidth: core.Pt(0), FlexGrow: style.FlexGrow, FlexShrink: 1}}
}

// suggestionIcon is the icon of a suggestion's kind.
func suggestionIcon(name string) func() *core.SVG {
	switch name {
	case "pocket-new":
		return lucide.Plus
	case "process-stop":
		return lucide.CircleStop
	case "edit-clear-all":
		return lucide.Eraser
	case "view-list":
		return lucide.ListChecks
	case "square-pen":
		return lucide.SquarePen
	case "archive":
		return lucide.Archive
	case "pocket-agent":
		return lucide.Bot
	case "text-x-generic":
		return lucide.FileText
	}
	return lucide.Sparkles
}

// composerText is the field's text signal, made the first time a view
// needs it.
func (a *App) composerText() *core.Signal[string] {
	cp := &a.composer
	if cp.text == nil {
		cp.text = core.NewSignal(a.ui.cx, cp.draft)
	}
	return cp.text
}

// setDraft is the field's change: the logic's draft and the view's text at
// once.
func (a *App) setDraft(v string) {
	a.composer.draft = v
	a.composerText().Set(v)
}

// composerView is the field at the foot of the conversation.
func (a *App) composerView(cx *core.Scope) core.Node {
	cp := &a.composer
	text := a.composerText()
	colors := ui.ColorsOf(cx)
	focused := core.NewSignal(cx, false)
	field := &core.Ref{}
	line := ui.TypeBody.LineHeight
	height := core.NewSignal(cx, line*composerMinLines)
	cx.Effect(func() {
		a.revision()
		// The logic's draft reaches the field: a send, a draft put back,
		// another session's.
		if d := cp.draft; text.GetUntracked() != d {
			text.Set(d)
		}
		a.loadPrompts()
		if a.focusComposer {
			a.focusComposer = false
			field.Focus()
		}
	})
	input := core.Input{Ref: field, TestID: "composer", Label: "Message", Multiline: true, SubmitBehavior: core.SubmitBehaviorSubmit,
		Value: text.Get, OnChange: a.setDraft, AutoFocus: !a.tr.find.open,
		PlaceholderFunc: follow(a, func() string {
			if a.view.Live.Busy {
				return "Pi is working. Enter queues a message, " + keys("Ctrl") + "+Enter steers it now."
			}
			return "Message Pi…   / for commands, @ for an agent"
		}),
		OnSubmit: func(string) { a.composerSubmit(""); a.changed() },
		OnPaste: func(p core.PasteEvent) {
			if len(p.Files) > 0 || len(p.URIs) > 0 {
				a.pasteAttachments(a.current, p)
				a.changed()
			}
		},
		OnFocus: func() { focused.Set(true) },
		OnBlur:  func() { focused.Set(false) },
		OnContentSizeChange: func(s core.Size) {
			height.Set(min(line*composerMaxLines, max(line*composerMinLines, s.Height)))
		},
		Style: ui.TypeBody.Merge(core.Style{MinWidth: core.Pt(0), TextAlignVertical: core.TextAlignVerticalTop}),
		StyleFunc: func() core.Style {
			return core.Style{Height: core.Pt(height.Get()), Color: colors.Text(), PlaceholderColor: colors.Faint(),
				SelectionColor: cx.Palette().Selection, CaretColor: colors.Accent()}
		}}
	controls := row(
		derive(a, cx, func() bool { return a.opts.PickFiles != nil && a.canAttach(a.current) }, func(cx *core.Scope, show bool) core.Node {
			if !show {
				return nil
			}
			return ui.Button{Text: "Attach files", Icon: lucide.Paperclip, Variant: ui.ButtonGhost, Size: ui.SizeSmall,
				Disabled: follow(a, func() bool { return cp.picking }), OnPress: a.on(a.pickAttachments)}
		}),
		a.modelChip(cx),
		derive(a, cx, func() bool { return a.view.Plan.On }, func(cx *core.Scope, on bool) core.Node {
			if !on {
				return nil
			}
			return row(ui.Icon(lucide.ListChecks, dockIcon, ui.ColorsOf(cx).Accent), pill("Plan mode", workspaceui.Accent))
		}),
		a.backgroundPill(cx),
		core.View{Style: ui.FillRest},
		derive(a, cx, func() bool { return a.view.Live.Busy }, func(cx *core.Scope, busy bool) core.Node {
			if !busy {
				return nil
			}
			return row(muted(cx, "Esc stops"),
				ui.IconButton{Icon: lucide.CircleStop, Label: "Stop the run (Esc)", OnPress: a.on(a.stop)})
		}),
		ui.IconButton{Icon: lucide.SendHorizontal, Label: "Send (Enter)", Variant: ui.IconButtonPrimary, TestID: "composer-send",
			Disabled: func() bool {
				text.Get()
				a.revision()
				empty := strings.TrimSpace(cp.draft) == "" && len(cp.filesFor(a.current)) == 0
				return empty || cp.sending || !cp.filesReady() || !a.canSteer()
			},
			OnPress: a.on(func() { a.send(cp.draft, "") })},
	)
	card := dockPanel(cx, core.Style{FlexShrink: 0}, a.attachmentChips(cx), input, a.composerKeys(cx, focused), controls)
	card.TestID = "composer-card"
	// Files dropped on the field attach to the session shown.
	card.OnFileDrop = func(uris []string) {
		a.attachFiles(a.current, a.droppedPaths(uris))
		a.changed()
	}
	return dock(0, workspaceui.SpaceL, core.Style{FlexShrink: 0}, a.suggestionList(cx), card)
}

// suggestionsShown is what the suggestion list draws.
type suggestionsShown struct {
	list []suggestion
	sel  int
}

// suggestionList draws what completes the draft, the one chosen with the
// arrows marked and Tab beside it.
func (a *App) suggestionList(cx *core.Scope) core.Node {
	text := a.composerText()
	return derive(a, cx, func() suggestionsShown {
		text.Get()
		s := a.suggestions()
		sel := a.composer.sel
		if sel >= len(s) {
			sel = 0
		}
		return suggestionsShown{s, sel}
	}, func(cx *core.Scope, v suggestionsShown) core.Node {
		if len(v.list) == 0 {
			return nil
		}
		rows := make([]core.Node, 0, len(v.list))
		for i, s := range v.list {
			chosen := i == v.sel
			children := []core.Node{ui.Icon(suggestionIcon(s.icon), dockIcon, ui.ColorsOf(cx).Muted), strong(s.title),
				core.View{Style: ui.FillRest, Children: []core.Node{oneLine(s.detail, ui.TypeCaption)}}}
			if chosen {
				children = append(children, ui.Badge{Text: "Tab"})
			}
			rows = append(rows, pressRow(cx, s.title, "", func() bool { return chosen }, a.on(func() { a.complete(s) }), core.Style{}, children...))
		}
		return dockPanel(cx, core.Style{Padding: core.All(workspaceui.SpaceXS), Gap: core.Zero}, rows...)
	})
}

// composerKeysOn are the keys the field takes beside its typing, while it
// has the focus.
type composerKeysOn struct {
	focused, sugg, recall, escape, answer bool
}

// composerKeys binds the keys the field takes beside what it types, only
// while it has the focus and the key does something: Enter sends (the
// field's submit), Ctrl+Enter steers, Tab and the arrows complete, Escape
// clears a completion or stops, Up brings back the last message. Alt+Y and
// Alt+N answer the call that waits, as the window's commands do, which a
// focused text field would otherwise take as typing.
func (a *App) composerKeys(cx *core.Scope, focused *core.Signal[bool]) core.Node {
	cp := &a.composer
	text := a.composerText()
	return derive(a, cx, func() composerKeysOn {
		text.Get()
		if !focused.Get() {
			return composerKeysOn{}
		}
		n := len(a.suggestions())
		return composerKeysOn{focused: true, sugg: n > 0, recall: n == 0 && cp.draft == "" && len(cp.history) > 0,
			escape: n > 0 || a.view.Live.Busy, answer: a.callWaits()}
	}, func(cx *core.Scope, k composerKeysOn) core.Node {
		if !k.focused {
			return nil
		}
		always := core.KeyOptions{When: core.KeyAlways}
		cx.OnKeyWith("mod+enter", always, a.on(func() { a.composerSubmit("steer") }))
		if k.sugg {
			cx.OnKeyWith("tab", always, a.on(a.completeChosen))
			cx.OnKeyWith("down", always, a.on(func() { a.moveSuggestion(1) }))
			cx.OnKeyWith("up", always, a.on(func() { a.moveSuggestion(-1) }))
		}
		if k.recall {
			cx.OnKeyWith("up", always, a.on(func() {
				if len(cp.history) > 0 && cp.draft == "" {
					cp.draft = cp.history[len(cp.history)-1]
				}
			}))
		}
		if k.answer {
			cx.OnKeyWith("alt+y", always, a.on(func() { a.answerFirst(true) }))
			cx.OnKeyWith("alt+n", always, a.on(func() { a.answerFirst(false) }))
		}
		if k.escape {
			cx.OnKeyWith("escape", always, a.on(func() {
				switch {
				case len(a.suggestions()) > 0:
					cp.draft = ""
				case a.view.Live.Busy:
					a.stop()
				}
			}))
		}
		return nil
	})
}

// composerSubmit is Enter (mode "") or Ctrl+Enter ("steer") in the field:
// a chosen completion first, then the draft and its files go.
func (a *App) composerSubmit(mode string) {
	cp := &a.composer
	if cp.sending || !cp.filesReady() || !a.canSteer() {
		return
	}
	if mode == "" {
		if sugg := a.suggestions(); len(sugg) > 0 {
			s := sugg[min(cp.sel, len(sugg)-1)]
			// A command that takes nothing more runs at once with Enter.
			if !strings.HasSuffix(s.insert, " ") {
				cp.draft = ""
				a.postComposerSend(s.insert, "")
				return
			}
			cp.draft = s.insert
			cp.sel = 0
			return
		}
	}
	text := cp.draft
	if strings.TrimSpace(text) == "" && len(cp.filesFor(a.current)) == 0 {
		return
	}
	cp.draft = ""
	a.postComposerSend(text, mode)
}

// completeChosen puts the chosen suggestion in the field (Tab).
func (a *App) completeChosen() {
	sugg := a.suggestions()
	if len(sugg) == 0 {
		return
	}
	a.complete(sugg[min(a.composer.sel, len(sugg)-1)])
}

// moveSuggestion chooses the next (1) or previous (-1) suggestion.
func (a *App) moveSuggestion(by int) {
	cp := &a.composer
	n := len(a.suggestions())
	if n == 0 {
		return
	}
	if cp.sel >= n {
		cp.sel = 0
	}
	cp.sel = (cp.sel + by + n) % n
}

// approvalsShown is what the approvals dock draws: each call or question,
// and the call a subagent waits on.
type approvalsShown struct {
	cards []approvalShown
	sub   *pocket.SessionApproval
}

// approvalShown is one card of the dock.
type approvalShown struct {
	ap        pocket.Approval
	who, when string
	busy      bool
}

// approvalsDock shows what waits for the person in the session shown:
// tool calls to allow and questions to answer, above the field. It scrolls
// past half the pane's height, so a long question never pushes the field or
// its own Answer button out of the window.
func (a *App) approvalsDock(cx *core.Scope) core.Node {
	return derive(a, cx, func() approvalsShown {
		var v approvalsShown
		for _, ap := range a.view.Approvals {
			v.cards = append(v.cards, approvalShown{ap: ap, who: a.userName(ap.RequestedBy), when: clock(ap.CreatedAt.Time()),
				busy: a.composer.answered[ap.ID]})
		}
		if s := a.byID[a.current]; s != nil && s.Approval != nil && s.Approval.ConversationID != a.current {
			sub := *s.Approval
			v.sub = &sub
		}
		return v
	}, func(cx *core.Scope, v approvalsShown) core.Node {
		if len(v.cards) == 0 && v.sub == nil {
			return nil
		}
		cards := make([]core.Node, 0, len(v.cards)+1)
		for _, c := range v.cards {
			cards = append(cards, a.approvalCard(cx, c))
		}
		if v.sub != nil {
			cards = append(cards, a.subagentWaits(cx, *v.sub))
		}
		// The dock and its column let go of their height: the cards
		// scroll inside the share the dock takes, and the dock gives way
		// to the queue and the field under it.
		return dock(workspaceui.SpaceS, workspaceui.SpaceS, core.Style{MaxHeight: core.Pct(approvalsDockShare), MinHeight: core.Pt(0), FlexShrink: 1},
			core.Scroll{TestID: "approvals-dock", Style: core.Style{MinHeight: core.Pt(0), FlexShrink: 1}, Children: []core.Node{
				core.View{Style: core.Style{Gap: workspaceui.SpaceS, MinWidth: core.Pt(0)}, Children: cards}}})
	})
}

// subagentWaits is the card of a call a subagent of the session waits on,
// and the way to open it.
func (a *App) subagentWaits(cx *core.Scope, ap pocket.SessionApproval) core.Node {
	id := ap.ConversationID
	return tonedPanel(cx, workspaceui.Warning, core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceM},
		ui.Icon(lucide.Users, dockIcon, ui.ColorsOf(cx).Warn),
		core.View{Style: ui.FillRest.Merge(core.Style{Gap: workspaceui.SpaceXS}), Children: []core.Node{
			strong("A subagent waits for you"),
			oneLine(truncate(ap.Tool+": "+ap.Subject, 160), ui.TypeCaption),
		}},
		ui.Button{Text: "Open", Variant: ui.ButtonPrimary, OnPress: a.on(func() { a.open(id) })})
}

// approvalCard is one call to allow, or one question to answer.
func (a *App) approvalCard(cx *core.Scope, c approvalShown) core.Node {
	ap := c.ap
	if ap.Form != nil {
		return tonedPanel(cx, workspaceui.Warning, core.Style{}, a.askForm(cx, ap, c.busy)...)
	}
	head := []core.Node{ui.Icon(lucide.ShieldAlert, dockIcon, ui.ColorsOf(cx).Warn), strong("Allow " + ap.Tool + "?")}
	if c.who != "" {
		head = append(head, caption("for "+c.who))
	}
	head = append(head, core.View{Style: ui.FillRest}, muted(cx, c.when))
	children := []core.Node{row(head...)}
	if ap.Subject != "" {
		children = append(children, approvalSubjectBox(cx, ap.Subject))
	}
	if ap.Reason != "" {
		children = append(children, core.Text{Content: ap.Reason, Style: ui.TypeCaption, StyleFunc: ui.Colored(ui.ColorsOf(cx).Muted)})
	}
	actions := []core.Node{core.View{Style: ui.FillRest}}
	if c.busy {
		actions = append(actions, ui.Spinner{Label: "Answering"})
	}
	disabled := func() bool { return c.busy }
	actions = append(actions,
		ui.Tooltip{Text: "Deny (" + keys("Alt N") + ")", Trigger: ui.Button{Text: "Deny", Variant: ui.ButtonSecondary, Disabled: disabled,
			OnPress: a.on(func() { a.answer(&ap, false, nil) })}},
		ui.Tooltip{Text: "Allow (" + keys("Alt Y") + ")", Trigger: ui.Button{Text: "Allow", Variant: ui.ButtonPrimary, Disabled: disabled,
			OnPress: a.on(func() { a.answer(&ap, true, nil) })}})
	children = append(children, row(actions...))
	return tonedPanel(cx, workspaceui.Warning, core.Style{}, children...)
}

// subjectBoxHeight is the tallest a call's subject draws before it scrolls.
const subjectBoxHeight core.Points = 160

// approvalSubjectBox is a call's subject: code on the code ground, scrolling past
// a height of its own.
func approvalSubjectBox(cx *core.Scope, text string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{Style: core.Style{CornerRadius: ui.RadiusInset, MinWidth: core.Pt(0), Overflow: core.Hidden},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} },
		Children: []core.Node{core.Scroll{Style: core.Style{MaxHeight: core.Pt(subjectBoxHeight)}, Children: []core.Node{
			core.View{Style: core.Style{Padding: core.Symmetric(workspaceui.SpaceXS, workspaceui.SpaceS)}, Children: []core.Node{mono(text)}}}}}}
}

// askAnswers returns the answers filled in on question ap, starting from
// the values its fields bring, and which fields of choices hold an own
// answer.
func (a *App) askAnswers(ap pocket.Approval) (map[string]string, map[string]bool) {
	cp := &a.composer
	if cp.answers == nil {
		cp.answers = map[string]map[string]string{}
	}
	if cp.own == nil {
		cp.own = map[string]map[string]bool{}
	}
	vals, own := cp.answers[ap.ID], cp.own[ap.ID]
	if vals == nil || own == nil {
		vals, own = map[string]string{}, map[string]bool{}
		for _, f := range ap.Form.Fields {
			vals[f.Name] = f.Value
			own[f.Name] = len(f.Choices) > 0 && ownAnswer(f.Value, f.Choices, f.Multiple)
		}
		cp.answers[ap.ID], cp.own[ap.ID] = vals, own
	}
	return vals, own
}

// askForm draws a question Pi or a module asks. The fields keep their text
// in signals of their own; a choice and the Answer button follow the
// answers as they change.
func (a *App) askForm(cx *core.Scope, ap pocket.Approval, busy bool) []core.Node {
	vals, own := a.askAnswers(ap)
	f := ap.Form
	disabled := func() bool { return busy }
	out := []core.Node{row(ui.Icon(lucide.MessageCircleQuestionMark, dockIcon, ui.ColorsOf(cx).Warn), strong(firstNonEmpty(f.Title, "Pi asks")))}
	if f.Text != "" {
		out = append(out, core.Text{Content: f.Text, Style: ui.TypeBody, Selectable: core.SelectableOn})
	}
	for _, field := range f.Fields {
		name := field.Name
		var parts []core.Node
		if field.Header != "" {
			parts = append(parts, muted(cx, strings.ToUpper(field.Header)))
		}
		parts = append(parts, body(field.Label))
		if len(field.Choices) > 0 {
			// The field holds the own answer, or the labels of the chosen
			// choices: a choice replaces an own answer, and typing one
			// replaces the choices, as in the web app.
			other := ""
			if own[name] {
				other = vals[name]
			}
			sig := core.NewSignal(cx, other)
			var choices []core.Node
			for _, ch := range field.Choices {
				chosen := follow(a, func() bool { return !own[name] && choiceChosen(vals[name], ch.Label, field.Multiple) })
				choices = append(choices, a.choiceButton(cx, ch, chosen, busy, func() {
					if own[name] {
						vals[name], own[name] = "", false
					}
					vals[name] = toggleChoice(vals[name], ch.Label, field.Multiple)
					sig.Set("")
				}))
			}
			parts = append(parts, core.View{Style: core.Style{Gap: workspaceui.SpaceXS}, Children: choices})
			if field.Other {
				parts = append(parts, ui.Input{Label: "Other answer", Placeholder: firstNonEmpty(field.Placeholder, "Or type an answer"),
					Disabled: disabled, Value: sig.Get, OnChange: func(v string) { sig.Set(v); vals[name], own[name] = v, v != ""; a.changed() }})
			}
		} else {
			sig := core.NewSignal(cx, vals[name])
			in := ui.Input{Label: field.Label, Placeholder: field.Placeholder, Disabled: disabled, Masked: field.Secret,
				Value: sig.Get, OnChange: func(v string) { sig.Set(v); vals[name] = v; a.changed() }}
			if field.Multiline {
				in.Multiline = true
				in.Style = core.Style{MinHeight: core.Pt(2 * ui.TypeBody.LineHeight), MaxHeight: core.Pt(6 * ui.TypeBody.LineHeight)}
			}
			parts = append(parts, in)
		}
		out = append(out, core.View{Style: core.Style{Gap: workspaceui.SpaceXS, MinWidth: core.Pt(0)}, Children: parts})
	}
	actions := []core.Node{core.View{Style: ui.FillRest}}
	if busy {
		actions = append(actions, ui.Spinner{Label: "Answering"})
	}
	actions = append(actions,
		ui.Button{Text: "Decline", Variant: ui.ButtonSecondary, Disabled: disabled, OnPress: a.on(func() { a.answer(&ap, false, nil) })},
		ui.Button{Text: firstNonEmpty(f.Submit, "Answer"), Variant: ui.ButtonPrimary,
			Disabled: follow(a, func() bool {
				for _, fl := range f.Fields {
					if strings.TrimSpace(vals[fl.Name]) == "" {
						return true
					}
				}
				return busy
			}),
			OnPress: a.on(func() { a.answer(&ap, true, vals) })})
	return append(out, row(actions...))
}

// choiceButton is one choice of a question's field: a row that toggles it,
// marked while chosen.
func (a *App) choiceButton(cx *core.Scope, ch pocket.AskChoice, chosen func() bool, busy bool, toggle func()) core.Node {
	colors, kit := ui.ColorsOf(cx), workspaceui.ColorsOf(cx)
	text := []core.Node{strong(ch.Label)}
	if ch.Description != "" {
		text = append(text, core.Text{Content: ch.Description, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)})
	}
	return base.Button{Label: ch.Label, Selected: chosen, Disabled: func() bool { return busy }, OnPress: func(core.PressEvent) { toggle(); a.changed() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, Padding: core.Symmetric(workspaceui.SpaceS, workspaceui.SpaceM),
			CornerRadius: ui.RadiusControl, BorderWidth: 1, Cursor: core.CursorPointer, MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style {
			if chosen() {
				return core.Style{Background: kit.Fill(workspaceui.Accent), BorderColor: colors.Accent(), FocusVisible: ui.FocusRing(cx, 2)}
			}
			return core.Style{Background: kit.Panel(), BorderColor: colors.Border(), Hover: &core.Style{Background: colors.Hover()},
				FocusVisible: ui.FocusRing(cx, 2)}
		},
		Children: []core.Node{
			core.Show{When: chosen, Then: func(*core.Scope) core.Node { return ui.Icon(lucide.Check, dockIcon, colors.Accent) }},
			core.View{Style: ui.FillRest.Merge(core.Style{Gap: workspaceui.SpaceXS}), Children: text},
		}}
}

// modelShown is what the model chip draws: the session's model and
// thinking level, and the choices of each.
type modelShown struct {
	on                bool
	session           int
	label, cur, level string
	levels, providers []string
	models            map[string][]pocket.Model
}

// modelChip shows the session's model, and changes it.
func (a *App) modelChip(cx *core.Scope) core.Node {
	return derive(a, cx, func() modelShown {
		if a.hello == nil {
			return modelShown{}
		}
		v := a.view
		m := modelShown{on: true, session: a.current, level: v.Agent.ThinkingLevel, levels: v.Agent.Levels,
			label: firstNonEmpty(v.Agent.ModelName, modelID(v.Agent)), models: map[string][]pocket.Model{}}
		if v.Agent.ThinkingLevel != "" && v.Agent.ThinkingLevel != "off" {
			m.label += " · " + v.Agent.ThinkingLevel
		}
		if v.Agent.Model != nil {
			m.cur = v.Agent.Model.Provider + "/" + v.Agent.Model.ModelID
		}
		for _, md := range a.hello.Models {
			if _, ok := m.models[md.Provider]; !ok {
				m.providers = append(m.providers, md.Provider)
			}
			m.models[md.Provider] = append(m.models[md.Provider], md)
		}
		return m
	}, func(cx *core.Scope, m modelShown) core.Node {
		if !m.on {
			return nil
		}
		id := m.session
		var items []core.Node
		for _, prov := range m.providers {
			var models []core.Node
			for _, md := range m.models[prov] {
				ref := pocket.ModelRef{Provider: md.Provider, ModelID: md.ID}
				checked := m.cur == md.Provider+"/"+md.ID
				models = append(models, ui.MenuItem{Text: firstNonEmpty(md.Name, md.ID), Checked: func() bool { return checked },
					OnSelect: a.on(func() {
						a.console.Add(levelCommand, "send", "Model "+ref.ModelID)
						a.request("Changing the model", func(ctx context.Context, cl *pocket.Client) error {
							return cl.Configure(ctx, id, &ref, "", "")
						}, nil)
					})})
			}
			items = append(items, ui.Submenu{Text: prov, Back: "Model", Children: models})
		}
		if len(m.levels) > 1 {
			var levels []core.Node
			for _, lvl := range m.levels {
				checked := lvl == m.level
				levels = append(levels, ui.MenuItem{Text: lvl, Checked: func() bool { return checked },
					OnSelect: a.on(func() {
						a.request("Changing thinking", func(ctx context.Context, cl *pocket.Client) error {
							return cl.Configure(ctx, id, nil, lvl, "")
						}, nil)
					})})
			}
			items = append(items, ui.MenuSeparator{}, ui.Submenu{Text: "Thinking", Back: "Model", Children: levels})
		}
		return ui.Tooltip{Text: "Change the model", Trigger: ui.Menu{Label: "Model", TestID: "model-chip",
			Trigger: ui.Button{Text: m.label, Icon: lucide.Brain, Variant: ui.ButtonGhost, Size: ui.SizeSmall}, Children: items}}
	})
}
