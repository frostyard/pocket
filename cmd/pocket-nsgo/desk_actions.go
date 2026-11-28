package main

import (
	"strings"
	"time"
	"unicode/utf16"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// threadEditor is a thread's open action form. Its fields' texts live
// in signals, which the logic's strings mirror; a failed action keeps
// the form and what was typed.
type threadEditor struct {
	action, text, when string
	into               string

	textIn, whenIn *core.Signal[string]
}

func shortDeskLine(text string) bool {
	text = strings.TrimSpace(text)
	return text != "" && len(utf16.Encode([]rune(text))) <= 200 && !strings.ContainsAny(text, "\r\n")
}

func canWatch(t *pocket.DeskThread, now time.Time) bool {
	if t.Origin == "plan" {
		return false
	}
	if t.State == "open" || t.State == "starting" {
		return true
	}
	return t.State == "closed" && t.Closed != nil && t.Closed.Why == "done" && now.Sub(t.Closed.At.Time()) <= 7*24*time.Hour
}

func dueWatch(t *pocket.DeskThread) bool {
	return t.State != "closed" && t.State != "parked" && t.Origin != "plan" && t.Watch != nil && t.Watch.Due && t.Watch.Result == nil
}

// watchLines lists the schedule, machine assessment and result of a watch.
func watchLines(w *pocket.DeskWatch) []string {
	if w == nil {
		return nil
	}
	var lines []string
	date := strings.TrimSpace(w.CheckOn + " " + w.CheckTime)
	switch {
	case w.On != "" && date == "":
		date = "On " + w.On
	case w.On != "":
		date += " or on " + w.On
	}
	switch {
	case date != "" && w.Check != "":
		lines = append(lines, date+": "+w.Check)
	case date != "" || w.Check != "":
		lines = append(lines, date+w.Check)
	}
	if w.Condition != "" {
		lines = append(lines, "Condition: "+w.Condition)
	}
	if m := w.Machine; m != nil {
		line := "Machine check: " + m.Status
		if m.Text != "" {
			line += " — " + m.Text
		}
		lines = append(lines, line)
	}
	if w.Due {
		line := "Due"
		if w.OnFired != "" {
			line += " (" + w.OnFired + ")"
		}
		lines = append(lines, line)
	}
	if r := w.Result; r != nil {
		label := "Failed by "
		if r.Pass {
			label = "Passed by "
		}
		lines = append(lines, label+r.By+": "+r.Text)
	}
	return lines
}

// reviewLine gives the kind, current status and reviewer of one verdict.
func reviewLine(r pocket.DeskReview) string {
	status := "superseded"
	switch {
	case r.Current:
		status = "current"
	case r.Ended:
		status = "not current (PR merged or closed)"
	case r.Stale && r.Outcome == "ready":
		status = "not current (PR head differs or is unknown)"
	}
	return r.Kind + " · " + status + " · reviewer " + r.Reviewer
}

// keptText is the signal that keeps a field's text, made with text the
// first time the field needs it.
func (a *App) keptText(sig **core.Signal[string], text string) *core.Signal[string] {
	if *sig == nil {
		*sig = core.NewSignal(a.ui.cx, text)
	}
	return *sig
}

// threadEditorOf is thread id's form, made the first time it is needed.
func (a *App) threadEditorOf(id string) *threadEditor {
	if a.desk.editors == nil {
		a.desk.editors = map[string]*threadEditor{}
	}
	e := a.desk.editors[id]
	if e == nil {
		e = &threadEditor{}
		a.desk.editors[id] = e
	}
	return e
}

// threadButtons are the owner's actions a thread's state allows, a plain
// value.
type threadButtons struct {
	ReadPlan, Keep, Park, Wake, Attach, Drop, Watch, Judge bool
}

// threadForm is what a thread's form region draws again on: the form
// open, and the threads a found thread may join.
type threadForm struct {
	Action  string
	Targets []threadTarget
}

// threadTarget is an open thread found work may attach to.
type threadTarget struct {
	ID, Label string
}

// threadActions are the owner's actions on a thread, and the form the
// one chosen opens: a reason to drop, a check to watch, what failed, or
// the thread to attach to. They wait while an action on the thread runs.
func (a *App) threadActions(cx *core.Scope, th *pocket.DeskThread) core.Node {
	id := th.ID
	// The thread as the Desk says it now; th is the one shown, for a
	// thread the Desk's last read does not hold.
	current := func() *pocket.DeskThread {
		if t := a.desk.thread(id); t != nil {
			return t
		}
		return th
	}
	busy := follow(a, func() bool { return a.desk.busy["act:"+id] })
	toggle := func(action string) func() {
		return a.on(func() {
			e := a.threadEditorOf(id)
			if e.action == action {
				e.action = ""
				return
			}
			e.action, e.text, e.when, e.into = action, "", "", ""
			for _, sig := range []*core.Signal[string]{e.textIn, e.whenIn} {
				if sig != nil {
					sig.Set("")
				}
			}
		})
	}
	act := func(text string, press func()) core.Node {
		return ui.Button{Text: text, Variant: ui.ButtonSecondary, Disabled: busy, OnPress: press}
	}
	buttons := derive(a, cx, func() threadButtons {
		t := current()
		g := t.Group()
		b := threadButtons{
			ReadPlan: t.Origin == "plan" && a.planOwner(),
			Keep:     g == "stale",
			Park:     t.State == "open" && (g == "stale" || g == "working" || g == "review"),
			Wake:     t.State == "parked",
			Drop:     t.State != "closed" && t.Origin != "plan",
			Watch:    canWatch(t, a.serverNow()),
		}
		b.Attach = b.Drop && t.Origin == "found"
		b.Judge = b.Watch && t.State != "closed" && t.Watch != nil
		return b
	}, func(cx *core.Scope, b threadButtons) core.Node {
		var out []core.Node
		if b.ReadPlan {
			out = append(out, button("Read plan", a.on(func() { a.openPlan(id) })))
		}
		if b.Keep {
			out = append(out, act("Keep", a.on(func() { a.threadAct(current(), "keep", nil) })))
		}
		if b.Park {
			out = append(out, act("Park", a.on(func() { a.threadAct(current(), "park", nil) })))
		}
		if b.Wake {
			out = append(out, act("Wake", a.on(func() { a.threadAct(current(), "wake", nil) })))
		}
		if b.Attach {
			out = append(out, act("Attach…", toggle("attach")))
		}
		if b.Drop {
			out = append(out, act("Drop…", toggle("drop")))
		}
		if b.Watch {
			out = append(out, act("Watch…", toggle("watch")))
		}
		if b.Judge {
			out = append(out,
				act("Clear watch", a.on(func() { a.threadAct(current(), "unwatch", nil) })),
				act("Pass", a.on(func() { a.threadAct(current(), "result", map[string]any{"pass": true, "text": "Passed in Pocket."}) })),
				act("Fail…", toggle("fail")))
		}
		if len(out) == 0 {
			return nil
		}
		return wrapRow(out...)
	})
	form := derive(a, cx, func() threadForm {
		e := a.desk.editors[id]
		if e == nil {
			return threadForm{}
		}
		f := threadForm{Action: e.action}
		if f.Action == "attach" && a.desk.view != nil {
			for i := range a.desk.view.Threads {
				other := &a.desk.view.Threads[i]
				if other.ID != id && other.State != "closed" {
					f.Targets = append(f.Targets, threadTarget{ID: other.ID, Label: other.ID + " · " + other.Title})
				}
			}
		}
		return f
	}, func(cx *core.Scope, f threadForm) core.Node {
		e := a.desk.editors[id]
		if e == nil || f.Action == "" {
			return nil
		}
		return a.threadFormView(cx, id, e, f, current, busy)
	})
	return core.View{TestID: "actions-" + id, Style: core.Style{Gap: workspaceui.SpaceS}, Children: []core.Node{buttons, form}}
}

// threadFormView is a thread's open form.
func (a *App) threadFormView(cx *core.Scope, id string, e *threadEditor, f threadForm, current func() *pocket.DeskThread, busy func() bool) core.Node {
	cancel := ui.Button{Text: "Cancel", Variant: ui.ButtonSecondary, Disabled: busy, OnPress: a.on(func() { e.action = "" })}
	if f.Action == "attach" {
		targets := map[string]bool{}
		options := make([]ui.Option[string], 0, len(f.Targets))
		for _, t := range f.Targets {
			targets[t.ID] = true
			options = append(options, ui.Option[string]{Value: t.ID, Label: t.Label})
		}
		into := func() string {
			if targets[e.into] {
				return e.into
			}
			return ""
		}
		return core.View{Style: core.Style{Gap: workspaceui.SpaceS}, Children: []core.Node{
			ui.Select[string]{Label: "Attach to thread", Placeholder: "Choose a thread", TestID: "attach-" + id, Options: options,
				Value: follow(a, into), Disabled: busy, Style: core.Style{Width: core.Pct(100)},
				OnChange: func(v string) { e.into = v; a.changed() }},
			row(cancel, ui.Button{Text: "Attach", Variant: ui.ButtonPrimary, TestID: "attach-confirm-" + id,
				Disabled: follow(a, func() bool { return busy() || into() == "" }),
				OnPress:  a.on(func() { a.threadAct(current(), "attach", map[string]any{"into": into()}) })}),
		}}
	}
	label, confirm := "Reason for dropping", "Confirm drop"
	variant := ui.ButtonDanger
	switch f.Action {
	case "fail":
		label, confirm, variant = "What failed", "Record failure", ui.ButtonPrimary
	case "watch":
		label, confirm, variant = "What to check", "Set watch", ui.ButtonPrimary
	}
	text := a.keptText(&e.textIn, e.text)
	when := a.keptText(&e.whenIn, e.when)
	var out []core.Node
	if f.Action == "watch" {
		out = append(out,
			ui.Input{Label: "Check date and optional time", Placeholder: "YYYY-MM-DD or YYYY-MM-DD HH:MM", TestID: "watch-when-" + id,
				Value: when.Get, Disabled: busy, Style: core.Style{Width: core.Pct(100)},
				OnChange: func(s string) { when.Set(s); e.when = s }},
			muted(cx, "Date and time use the server's timezone."))
	}
	out = append(out,
		ui.Input{Label: label, Placeholder: label + " (up to 200 characters)", TestID: "action-text-" + id,
			Value: text.Get, Disabled: busy, Style: core.Style{Width: core.Pct(100)},
			OnChange: func(s string) { text.Set(s); e.text = s }},
		wrapRow(cancel, ui.Button{Text: confirm, Variant: variant, TestID: "action-confirm-" + id,
			Disabled: follow(a, func() bool {
				return busy() || !shortDeskLine(text.Get()) || (f.Action == "watch" && strings.TrimSpace(when.Get()) == "")
			}),
			OnPress: a.on(func() {
				reason := strings.TrimSpace(text.Get())
				if !shortDeskLine(reason) || (f.Action == "watch" && strings.TrimSpace(when.Get()) == "") {
					return
				}
				action, body := f.Action, map[string]any{"reason": reason}
				switch action {
				case "fail":
					action, body = "result", map[string]any{"pass": false, "text": reason}
				case "watch":
					body = map[string]any{"checkOn": strings.TrimSpace(when.Get()), "check": reason}
				}
				a.threadAct(current(), action, body)
			})}))
	return core.View{Style: core.Style{Gap: workspaceui.SpaceS}, Children: out}
}

// watchItem is the Inbox's card of a thread whose check is due: what to
// check, when, and the actions that settle it. Chosen, its thread shows
// on the right.
func (a *App) watchItem(cx *core.Scope, it *inboxItem) core.Node {
	colors, kit := ui.ColorsOf(cx), workspaceui.ColorsOf(cx)
	th := it.thread
	key := it.key
	var head []core.Node
	for _, ag := range th.Agents {
		head = append(head, a.agentAvatar(cx, ag, rowAvatar))
	}
	head = append(head,
		core.Text{Content: th.ID, Style: ui.TypeCode, StyleFunc: ui.Colored(colors.Muted)},
		motionLine(cx, th.Title, ui.TypeLabel, false))
	if th.Repo != "" {
		head = append(head, muted(cx, th.Repo))
	}
	var check, due string
	if w := th.Watch; w != nil {
		check, due = w.Check, strings.TrimSpace("Due "+w.CheckOn+" "+w.CheckTime)
	}
	return core.View{Label: th.Title, TestID: "watch-" + th.ID, Role: core.RoleButton,
		Selected: follow(a, func() bool { return a.inboxSel == key }),
		OnPress:  func(core.PressEvent) { a.inboxSel = key; a.changed() },
		Style: core.Style{Gap: workspaceui.SpaceS, Padding: core.Symmetric(workspaceui.SpaceM, workspaceui.SpaceL),
			CornerRadius: ui.RadiusCard, BorderWidth: hairline},
		StyleFunc: func() core.Style {
			return core.Style{Background: kit.Panel(), BorderColor: kit.Line(workspaceui.Warning),
				Hover:    &core.Style{Background: colors.Hover()},
				Selected: &core.Style{BorderColor: colors.Accent()}}
		},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, MinWidth: core.Pt(0)}, Children: head},
			body(check),
			muted(cx, due),
			a.threadActions(cx, th),
		}}
}
