package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/config"
	"github.com/frostyard/pocket/internal/pocket"
)

// Kinds of notification, from the server's tags (alerts.ts, collab.ts,
// watches.ts) and the Desk.
const (
	noteApproval = "approval" // a call to allow, or a question
	noteDecision = "decision" // a Desk ask
	noteFinished = "done"     // a run ended
	noteChat     = "chat"     // people's chat, mentions
	noteLimit    = "limit"    // a run waits for a usage limit
	noteWatch    = "watch"    // a watched PR moved
)

// batchWindow is how long a burst of notifications is gathered into one.
const batchWindow = 10 * time.Second

// note is one notification on its way to the desktop.
type note struct {
	kind    string
	title   string
	body    string
	session int
	// inbox, when not empty, is the Inbox item a click chooses.
	inbox string
	// who is the sign-in that made the note, fixed when it is delivered:
	// another sign-in's session may carry the same number.
	who *pocket.Client
}

// notes is the queue of notifications in a burst.
type notes struct {
	// open is true while a burst's window runs: what comes waits in held.
	open bool
	// who is the sign-in whose window is open; its notes never show
	// under another one.
	who *pocket.Client
	// win numbers windows. A timer of an older window does nothing, so a
	// sign-out cannot end the next sign-in's burst early.
	win  int
	held []note
	// quieted counts what do not disturb kept back since it began.
	quieted int
}

// reset forgets a window: what it held never shows, and its timer cannot
// close the next sign-in's window.
func (ns *notes) reset() {
	ns.open, ns.who, ns.held = false, nil, nil
	ns.win++
	ns.quieted = 0
}

// noteKind reads a notification's kind from its tag ("done-12").
func noteKind(tag string) string {
	kind, _, _ := strings.Cut(tag, "-")
	return kind
}

// wants reports whether the person's settings show this kind for this
// session.
func (a *App) wants(n note) bool {
	ns := a.settings.Notes()
	if !ns.Enabled {
		return false
	}
	switch n.kind {
	case noteApproval:
		return ns.Approvals
	case noteDecision:
		return ns.Decisions
	case noteChat:
		return ns.Chat
	case noteLimit:
		return ns.Limits
	case noteWatch:
		return ns.Watches
	case noteFinished:
		switch ns.Finished {
		case config.FinishedAll:
			return true
		case config.FinishedNone:
			return false
		}
		return a.mine(n.session)
	}
	return true
}

// mine reports whether the person started session id themself (it was
// not delegated from another session) or pinned it.
func (a *App) mine(id int) bool {
	if a.pinned(id) {
		return true
	}
	s := a.byID[id]
	if s == nil {
		return false // a subagent's, which the list does not hold
	}
	if s.LinkedFrom != nil {
		return false
	}
	if a.hello != nil && s.CreatedBy != "" && s.CreatedBy != a.hello.User.ID {
		return false
	}
	return true
}

// quietNow says whether do not disturb holds now, and until when ("" for
// until turned off).
func (a *App) quietNow() (bool, string) {
	ns := a.settings.Notes()
	now := a.opts.Now()
	switch {
	case ns.DND:
		return true, ""
	case ns.SnoozeUntil > now.UnixMilli():
		return true, time.UnixMilli(ns.SnoozeUntil).Local().Format("15:04")
	case ns.Quiet && inQuietHours(now.Local(), ns.QuietFrom, ns.QuietTo):
		return true, ns.QuietTo
	}
	return false, ""
}

// inQuietHours reports whether t falls between from and to ("22:00",
// "07:00"), across midnight when to is earlier than from.
func inQuietHours(t time.Time, from, to string) bool {
	f, okf := minutesOf(from)
	e, oke := minutesOf(to)
	if !okf || !oke || f == e {
		return false
	}
	m := t.Hour()*60 + t.Minute()
	if f < e {
		return m >= f && m < e
	}
	return m >= f || m < e
}

func minutesOf(hhmm string) (int, bool) {
	var h, m int
	if _, err := fmt.Sscanf(strings.TrimSpace(hhmm), "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

// deliver shows a notification, as the settings say: some kinds not at
// all, nothing but approvals while quiet, and a burst as one.
func (a *App) deliver(n note) {
	if a.opts.Notify == nil || !a.wants(n) {
		return
	}
	n.who = a.link.client
	if a.notes.open && a.notes.who != n.who {
		a.notes.reset() // a burst of another sign-in never shows here
	}
	if quiet, _ := a.quietNow(); quiet && (n.kind != noteApproval || !a.settings.Notes().Urgent) {
		a.notes.quieted++
		return
	}
	a.console.Add(levelInfo, "notify", n.title+": "+n.body)
	if !a.settings.Notes().Batch {
		a.show(n)
		return
	}
	if a.notes.open {
		a.notes.held = append(a.notes.held, n)
		return
	}
	// The first of a burst shows at once; what follows it in the window
	// waits and shows as one.
	a.show(n)
	a.notes.open, a.notes.who = true, n.who
	a.notes.win++
	win := a.notes.win
	a.after(batchWindow, func() { a.flushNotes(win) })
}

// flushNotes ends the burst window numbered win: what came in it shows as
// one, as the settings, the clock and the sign-in say now.
func (a *App) flushNotes(win int) {
	if win != a.notes.win || !a.notes.open {
		return // the window ended already, or another one replaced it
	}
	held, who := a.notes.held, a.notes.who
	a.notes.open, a.notes.who, a.notes.held = false, nil, nil
	if a.opts.Notify == nil || who != a.link.client {
		return // a burst of a sign-in the window has left
	}
	// The person may have changed the settings, or the clock may have
	// reached do not disturb, since the burst began: apply it now, as
	// deliver does, so nothing waits in a window that has ended.
	quiet, _ := a.quietNow()
	urgent := a.settings.Notes().Urgent
	kept := make([]note, 0, len(held))
	for _, n := range held {
		switch {
		case !a.wants(n):
			// this kind, or every notification, is off now
		case quiet && (n.kind != noteApproval || !urgent):
			a.notes.quieted++
		default:
			kept = append(kept, n)
		}
	}
	held = kept
	switch len(held) {
	case 0:
		return
	case 1:
		a.show(held[0])
		return
	}
	sessions := map[int]bool{}
	for _, n := range held {
		sessions[n.session] = true
	}
	lines := make([]string, 0, 4)
	for i, n := range held {
		if i == 3 {
			lines = append(lines, fmt.Sprintf("and %d more", len(held)-3))
			break
		}
		lines = append(lines, "• "+n.title)
	}
	sum := note{kind: "batch", title: summaryTitle(held), body: strings.Join(lines, "\n"), who: who}
	if len(sessions) == 1 && held[0].session != 0 {
		sum.session = held[0].session
	}
	a.show(sum)
}

// summaryTitle says what a burst holds: "3 runs finished", "4 updates".
func summaryTitle(held []note) string {
	kind := held[0].kind
	for _, n := range held {
		if n.kind != kind {
			return fmt.Sprintf("%d updates from your team", len(held))
		}
	}
	switch kind {
	case noteFinished:
		return fmt.Sprintf("%d runs finished", len(held))
	case noteApproval:
		return fmt.Sprintf("%d calls wait for you", len(held))
	case noteDecision:
		return fmt.Sprintf("%d decisions wait for you", len(held))
	case noteChat:
		return fmt.Sprintf("%d new messages", len(held))
	}
	return fmt.Sprintf("%d updates", len(held))
}

// show hands a notification to the desktop; a click opens what it is
// about, on the sign-in that made it.
func (a *App) show(n note) {
	who := n.who
	a.opts.Notify.Notify(n.title, n.body, func() {
		a.post(func() {
			if a.link.client != who {
				// The note belongs to a sign-in the window has left (a sign-out, or
				// another server): a session with that number there is another
				// session, and an ask with that id is another ask. So open nothing,
				// and only show the Inbox of the sign-in that holds now.
				a.goPlace("x:inbox")
				return
			}
			switch {
			case n.session != 0:
				a.open(n.session)
			case n.inbox != "":
				a.goPlace("x:inbox")
				a.inboxSel = n.inbox
			default:
				a.goPlace("x:inbox")
			}
		})
	})
}

// after runs fn on the UI thread after d.
func (a *App) after(d time.Duration, fn func()) {
	if a.opts.After != nil {
		a.opts.After(d, fn)
		return
	}
	time.AfterFunc(d, func() { a.post(fn) })
}

// notify takes a notification the server sent.
func (a *App) notify(n pocket.Notification) {
	id := sessionFromURL(n.URL)
	if a.focused && id != 0 && id == a.current {
		return
	}
	// An approval's tag names that one call: the server may send it again
	// (a reconnect, a second device). Other tags name a session, whose next
	// run or message is news again.
	if noteKind(n.Tag) == noteApproval {
		if at, ok := a.notified[n.Tag]; ok && a.opts.Now().Sub(at) < 24*time.Hour {
			return
		}
		a.notified[n.Tag] = a.opts.Now()
		a.expireApprovalTags()
	}
	a.deliver(note{kind: noteKind(n.Tag), title: n.Title, body: n.Body, session: id})
}

// expireApprovalTags keeps deduplication bounded even when no more events arrive.
// One UI timer follows the oldest tag; newer tags keep their full day.
func (a *App) expireApprovalTags() {
	if a.notifiedTimer || len(a.notified) == 0 {
		return
	}
	now := a.opts.Now()
	delay := 24 * time.Hour
	for tag, at := range a.notified {
		left := 24*time.Hour - now.Sub(at)
		if left <= 0 {
			delete(a.notified, tag)
		} else {
			delay = min(delay, left)
		}
	}
	if len(a.notified) == 0 {
		return
	}
	a.notifiedTimer = true
	a.after(delay, func() {
		a.notifiedTimer = false
		a.expireApprovalTags()
	})
}

// setQuiet turns do not disturb on or off; snooze, when not zero, keeps
// it on for that long instead.
func (a *App) setQuiet(on bool, snooze time.Duration) {
	ns := a.settings.Notes()
	ns.SnoozeUntil = 0
	ns.DND = false
	switch {
	case snooze > 0:
		ns.SnoozeUntil = a.opts.Now().Add(snooze).UnixMilli()
	case on:
		ns.DND = true
	}
	if !on && snooze == 0 {
		if a.notes.quieted > 0 {
			a.toast(plural(a.notes.quieted, "notification was held; the Inbox has what waits", "notifications were held; the Inbox has what waits"))
		}
		a.notes.quieted = 0
	}
	a.saveSettings()
}

// quietTick is how often the quiet item reads the clock again: quiet hours
// begin and end with no change of state.
const quietTick = 30 * time.Second

// quietText is the quiet item's words while do not disturb holds, or "".
func (a *App) quietText() string {
	quiet, until := a.quietNow()
	if !quiet {
		return ""
	}
	text := "Do not disturb"
	if until != "" {
		text = "Quiet until " + until
	}
	if a.notes.quieted > 0 {
		text += fmt.Sprintf(" · %d held", a.notes.quieted)
	}
	return text
}

// quietItem is the navigation foot's do-not-disturb item, while it holds:
// until when, and how many notifications it held. A press turns do not
// disturb off; quiet hours open their settings rather than switch off.
func (a *App) quietItem(cx *core.Scope) core.Node {
	tick := core.NewSignal(cx, 0)
	var arm func()
	arm = func() { cx.AfterFunc(quietTick, func() { tick.Set(tick.GetUntracked() + 1); arm() }) }
	arm()
	return derive(a, cx, func() string { tick.Get(); return a.quietText() }, func(cx *core.Scope, text string) core.Node {
		if text == "" {
			return nil
		}
		return ui.Tooltip{Text: "Notifications are held. Click to turn do not disturb off.", Trigger: ui.Button{TestID: "quiet",
			Text: text, Icon: lucide.BellOff, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: a.on(func() {
				ns := a.settings.Notes()
				if ns.Quiet && !ns.DND && ns.SnoozeUntil <= a.opts.Now().UnixMilli() {
					// Quiet hours: open the settings rather than switch them off.
					a.openSettings("notifications")
					return
				}
				a.setQuiet(false, 0)
			})}}
	})
}
