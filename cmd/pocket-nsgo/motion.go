package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
)

// motionGroups orders the threads' groups as the page shows them.
var motionGroups = []struct{ id, title, icon string }{
	{"need", "Waiting on you", "alarm-clock"},
	{"found", "Found work", "pocket-desk"},
	{"stale", "Gone quiet", "pocket-pin"},
	{"working", "Agents at work", "pocket-agent"},
	{"odrade", "With the supervisor", "pocket-desk"},
	{"review", "In review", "pocket-eye"},
	{"plans", "Plans", "view-list"},
	{"watching", "Watching", "alarm-clock"},
	{"parked", "Parked", "pocket-pin"},
}

func motionGroup(t *pocket.DeskThread) string {
	if dueWatch(t) {
		return "need"
	}
	g := t.Group()
	if g == "working" && t.Next == "odrade" {
		return "odrade"
	}
	return g
}

// shortRef shortens owner/name#12 to name#12.
func shortRef(ref string) string {
	if i := strings.Index(ref, "/"); i >= 0 {
		return ref[i+1:]
	}
	return ref
}

func closedAt(t *pocket.DeskThread) pocket.Millis {
	if t.Closed != nil {
		return t.Closed.At
	}
	return t.LastEventAt
}

// ago says how long ago t was, shortly.
func ago(now, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

func humanTokens(n float64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.1fB", n/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%.1fM", n/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%.0fk", n/1e3)
	}
	return fmt.Sprintf("%.0f", n)
}

// span says a long duration roughly: "54 min", "3.2 h", "2.5 days".
func span(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%.0f s", d.Seconds())
	case d < time.Hour:
		return fmt.Sprintf("%.0f min", d.Minutes())
	case d < 48*time.Hour:
		return fmt.Sprintf("%.1f h", d.Hours())
	}
	return fmt.Sprintf("%.1f days", d.Hours()/24)
}

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) motionPane(cx *core.Scope) core.Node { return notPorted("motionPane") }

func (a *App) boardPane(cx *core.Scope) core.Node { return notPorted("boardPane") }

func (a *App) numbersPane(cx *core.Scope) core.Node { return notPorted("numbersPane") }
