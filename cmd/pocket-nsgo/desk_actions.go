package main

import (
	"strings"
	"time"
	"unicode/utf16"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
)

type threadEditor struct {
	action, text, when string
	into               string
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

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) threadActions(cx *core.Scope, th *pocket.DeskThread) core.Node { return nil }

func (a *App) watchItem(cx *core.Scope, it *inboxItem) core.Node { return nil }
