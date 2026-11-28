package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// boardEditor is a board row's open form. It keeps the row as it was
// when the form opened, so a save sends the revision the person saw.
// Its fields' texts live in signals, which the logic's strings mirror.
type boardEditor struct {
	row                        pocket.BoardRow
	action, max, until, thread string

	maxIn, untilIn, threadIn *core.Signal[string]
	// seq tells a form opened again from the one before it.
	seq int
}

// boardForms counts the board's forms opened, for their seq.
var boardForms int

// boardChoices are the supervisors whose boards the person may read, a
// plain value; Known is false while the Desk knows none.
type boardChoices struct {
	Known   bool
	Options []boardChoice
}

// boardChoice is a supervisor the board may show.
type boardChoice struct {
	ID    int
	Label string
}

// boardChoices says whose board the person may choose.
func (a *App) boardChoices(b *pocket.Board) boardChoices {
	if b.Supervisor == nil {
		return boardChoices{}
	}
	c := boardChoices{Known: true}
	if len(b.Supervisors) < 2 {
		return c
	}
	for _, id := range b.Supervisors {
		title, _ := b.Titles[strconv.Itoa(id)].(string)
		c.Options = append(c.Options, boardChoice{ID: id, Label: fmt.Sprintf("%s (%d)", firstNonEmpty(title, "Supervisor"), id)})
	}
	return c
}

// boardSupervisor chooses whose board shows, when more than one
// supervisor has one.
func (a *App) boardSupervisor(cx *core.Scope, c boardChoices) core.Node {
	if !c.Known {
		return muted(cx, "The Desk knows no supervisor yet.")
	}
	if len(c.Options) < 2 {
		return nil
	}
	options := make([]ui.Option[int], 0, len(c.Options))
	for _, o := range c.Options {
		options = append(options, ui.Option[int]{Value: o.ID, Label: o.Label})
	}
	return ui.Select[int]{Label: "Board supervisor", TestID: "board-supervisor", Options: options,
		Value: follow(a, func() int {
			if a.desk.boardChosen != 0 {
				return a.desk.boardChosen
			}
			if b := a.desk.board; b != nil && b.Supervisor != nil {
				return *b.Supervisor
			}
			return 0
		}),
		Disabled: follow(a, func() bool { return a.desk.boardBusy || a.desk.boardLoading }),
		OnChange: func(id int) {
			if id == 0 {
				return
			}
			a.desk.boardChosen = id
			a.desk.boardEditors = nil
			a.desk.boardOpen = nil
			a.loadBoard()
			a.changed()
		}}
}

// heldLine says why the meter holds a waiting row, and since when; empty
// for a row it does not hold.
func heldLine(r pocket.BoardRow) string {
	if r.State != "waiting" || r.Held == nil || r.Held.Reason == "" {
		return ""
	}
	line := "held: " + r.Held.Reason
	if r.Held.At != 0 {
		line += " · since " + clock(r.Held.At.Time())
	}
	return line
}

// boardTimes are the times the pick bound a row's start and until to:
// "starts 22:00 · ends 06:30"; empty before a pick.
func boardTimes(r pocket.BoardRow) string {
	var parts []string
	if r.StartAt != 0 {
		parts = append(parts, "starts "+clock(r.StartAt.Time()))
	}
	if r.UntilAt != 0 {
		parts = append(parts, "ends "+clock(r.UntilAt.Time()))
	}
	return strings.Join(parts, " · ")
}

// attemptText is a start attempt in a line: its number and time, how it
// ended (in flight while it has not), its thread, the minutes it had
// left, and its error.
func attemptText(at pocket.BoardAttempt) string {
	parts := []string{fmt.Sprintf("Attempt %d · %s", at.N, clock(at.At.Time())), firstNonEmpty(at.Outcome, "in flight")}
	if at.Thread != "" {
		parts = append(parts, at.Thread)
	}
	if at.Minutes != nil {
		parts = append(parts, fmt.Sprintf("%d min left", *at.Minutes))
	}
	if at.Error != "" {
		parts = append(parts, "error: "+at.Error)
	}
	return strings.Join(parts, " · ")
}

// boardEditorKey is what a row's form region draws again on: which form
// is open, on which revision, and which opening of it.
type boardEditorKey struct {
	Action   string
	Rev, Seq int
}

// boardRowDetails is a row's task, objective and limits, the changes its
// state allows, and the form a change opens.
func (a *App) boardRowDetails(cx *core.Scope, r pocket.BoardRow) core.Node {
	busy := func() bool { return a.desk.boardBusy || a.desk.boardLoading }
	out := []core.Node{muted(cx, fmt.Sprintf("%s · revision %d", r.State, r.Rev))}
	for _, part := range []struct{ label, text string }{{"Task", r.Task}, {"Objective", r.Objective}, {"Stop when", r.StopWhen}, {"Worker", r.Worker}, {"Start", r.Start}, {"Note", r.Note}} {
		if part.text != "" {
			out = append(out, strong(part.label), body(part.text))
		}
	}
	if r.PRCheck != nil {
		out = append(out, strong("PR check"), body(fmt.Sprintf("%s #%d · checks %s · label %s", r.PRCheck.Repo, r.PRCheck.PR, r.PRCheck.Checks, r.PRCheck.Label)))
	}
	if times := boardTimes(r); times != "" {
		out = append(out, strong("Times"), body(times))
	}
	if len(r.Attempts) > 0 {
		out = append(out, strong("Start attempts"))
		for _, at := range r.Attempts {
			out = append(out, body(attemptText(at)))
		}
	}
	row := r
	begin := func(action string) func() {
		return a.on(func() {
			if a.desk.boardEditors == nil {
				a.desk.boardEditors = map[int]*boardEditor{}
			}
			boardForms++
			a.desk.boardEditors[row.ID] = &boardEditor{row: row, action: action, max: strconv.Itoa(row.Max), until: row.Until, seq: boardForms}
		})
	}
	act := func(text string, press func()) core.Node {
		return ui.Button{Text: text, Variant: ui.ButtonSecondary, Disabled: follow(a, busy), OnPress: press}
	}
	var buttons []core.Node
	switch r.State {
	case "proposed", "picked":
		buttons = append(buttons, act("Edit limits", begin("edit")), act("Drop…", begin("drop")))
	case "waiting":
		buttons = append(buttons, act("Drop…", begin("drop")))
	case "failed":
		buttons = append(buttons, act("Reopen", a.on(func() { a.boardChange("reopen", &row, nil, nil, "") })))
	case "unknown":
		buttons = append(buttons, act("Resolve…", begin("resolve")))
	}
	if len(buttons) > 0 {
		out = append(out, wrapRow(buttons...))
	}
	id := r.ID
	out = append(out, derive(a, cx, func() boardEditorKey {
		if e := a.desk.boardEditors[id]; e != nil {
			return boardEditorKey{Action: e.action, Rev: e.row.Rev, Seq: e.seq}
		}
		return boardEditorKey{}
	}, func(cx *core.Scope, k boardEditorKey) core.Node {
		e := a.desk.boardEditors[id]
		if e == nil || k.Action == "" {
			return nil
		}
		return a.boardForm(cx, e, busy)
	}))
	return core.View{TestID: fmt.Sprint("board-row-details-", r.ID), Style: core.Style{Padding: core.All(workspaceui.SpaceM), Gap: workspaceui.SpaceS}, Children: out}
}

// boardForm is a row's open form: its limits, a drop to confirm, or the
// launch to resolve.
func (a *App) boardForm(cx *core.Scope, e *boardEditor, busy func() bool) core.Node {
	id := e.row.ID
	maxIn := a.keptText(&e.maxIn, e.max)
	untilIn := a.keptText(&e.untilIn, e.until)
	threadIn := a.keptText(&e.threadIn, e.thread)
	out := []core.Node{muted(cx, fmt.Sprintf("Editing revision %d", e.row.Rev))}
	field := func(sig *core.Signal[string], mirror *string, label, placeholder, testID string) core.Node {
		return ui.Input{Label: label, Placeholder: placeholder, TestID: testID, Value: sig.Get, Disabled: follow(a, busy),
			OnChange: func(s string) { sig.Set(s); *mirror = s }}
	}
	switch e.action {
	case "edit":
		limits := func() (int, string, bool) {
			max, err := strconv.Atoi(strings.TrimSpace(maxIn.Get()))
			until := strings.TrimSpace(untilIn.Get())
			_, untilErr := time.Parse("15:04", until)
			return max, until, err == nil && max >= 1 && max <= 100 && untilErr == nil
		}
		out = append(out,
			muted(cx, "Maximum rounds"), field(maxIn, &e.max, "Maximum rounds", "Maximum rounds", fmt.Sprint("board-max-", id)),
			muted(cx, "Until (HH:MM, server time)"), field(untilIn, &e.until, "Until", "Until (HH:MM, server time)", fmt.Sprint("board-until-", id)),
			ui.Button{Text: "Save limits", Variant: ui.ButtonPrimary,
				Disabled: follow(a, func() bool { _, _, ok := limits(); return busy() || !ok }),
				OnPress: a.on(func() {
					if max, until, ok := limits(); ok {
						a.boardChange("edit", &e.row, nil, map[string]any{"max": max, "until": until}, "")
					}
				})})
	case "drop":
		out = append(out, body("Drop this row? Dropped rows cannot be reopened."),
			ui.Button{Text: "Confirm drop", Variant: ui.ButtonDanger, Disabled: follow(a, busy), OnPress: a.on(func() { a.boardChange("drop", &e.row, nil, nil, "") })})
	case "resolve":
		out = append(out, muted(cx, "Link the thread that launched. If none launched, mark this row failed so it can be reopened."),
			field(threadIn, &e.thread, "Launched thread", "Thread id, such as T12", fmt.Sprint("board-thread-", id)),
			wrapRow(
				ui.Button{Text: "Link thread", Variant: ui.ButtonPrimary,
					Disabled: follow(a, func() bool { return busy() || strings.TrimSpace(threadIn.Get()) == "" }),
					OnPress:  a.on(func() { a.boardChange("resolve", &e.row, nil, nil, strings.TrimSpace(threadIn.Get())) })},
				ui.Button{Text: "Mark failed", Variant: ui.ButtonSecondary, Disabled: follow(a, busy), OnPress: a.on(func() { a.boardChange("resolve", &e.row, nil, nil, "") })},
			))
	}
	out = append(out, ui.Button{Text: "Cancel", Variant: ui.ButtonSecondary, Disabled: follow(a, busy), OnPress: a.on(func() { delete(a.desk.boardEditors, id) })})
	return core.View{Style: core.Style{Gap: workspaceui.SpaceS, AlignItems: core.AlignStart}, Children: out}
}
