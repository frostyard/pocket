package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"

	"github.com/frostyard/pocket/internal/pocket"
)

// subagentPin is the subagents bar's state, which belongs to the composer
// so that each session keeps its own: a session's list is folded or
// unfolded for that session, and put away for that account.
type subagentPin struct {
	// open is the session whose list is unfolded, 0 for none, as the web
	// app's subagentsOpen.
	open int
	// away is when each session's bar was put away, under the account it
	// was put away in: the server's time of the newest thing its subagents
	// had done then. It shows again once one does something newer, so the
	// marks belong to an account and a session, never to the ID alone.
	away map[accountKey]map[int]pocket.Millis
	// peeked are the working subagents last handed to watchPeeks, so a
	// frame asks for their peeks only when that set changes.
	peeked []int
}

// subagentState says where a subagent is: working, stopped, failed, or
// done.
func subagentState(sa pocket.Subagent) string {
	switch {
	case sa.Busy:
		return "working"
	case sa.Stopped:
		return "stopped"
	case sa.Failed:
		return "failed"
	}
	return "done"
}

// subagentNewest is the server's time of the newest thing a subagent did:
// it was asked, or it answered.
func subagentNewest(sa pocket.Subagent) pocket.Millis {
	return max(sa.AskedAt, sa.AnsweredAt)
}

// subagentRank orders the states, in the dots and in the rows: working
// first, then trouble, then done.
func subagentRank(state string) int {
	switch state {
	case "working":
		return 0
	case "failed":
		return 1
	case "stopped":
		return 2
	}
	return 3
}

// orderedSubagents returns a sorted copy of agents, as the web app's
// ordered: by state, the working ones newest asked first, the rest newest
// answered first.
func orderedSubagents(agents []pocket.Subagent) []pocket.Subagent {
	out := slices.Clone(agents)
	slices.SortStableFunc(out, func(x, y pocket.Subagent) int {
		rx, ry := subagentRank(subagentState(x)), subagentRank(subagentState(y))
		if rx != ry {
			return rx - ry
		}
		if subagentState(x) == "working" {
			return cmpMillisDesc(x.AskedAt, y.AskedAt)
		}
		return cmpMillisDesc(x.AnsweredAt, y.AnsweredAt)
	})
	return out
}

// cmpMillisDesc orders 2 server times newest first.
func cmpMillisDesc(x, y pocket.Millis) int {
	switch {
	case x > y:
		return -1
	case x < y:
		return 1
	}
	return 0
}

// subagentKinds is the order the kinds take in a summary: trouble before
// what went well, because the end of the line may not fit on a phone.
var subagentKinds = []string{"working", "failed", "stopped", "done"}

// subagentSummary says at a glance how many subagents are in each state:
// "3 subagents working" when one kind says it all, else "2 working · 1
// failed · 1 done".
func subagentSummary(agents []pocket.Subagent) string {
	count := map[string]int{}
	for _, sa := range agents {
		count[subagentState(sa)]++
	}
	var kinds []string
	for _, kind := range subagentKinds {
		if count[kind] > 0 {
			kinds = append(kinds, kind)
		}
	}
	if len(kinds) == 1 {
		word := "subagents"
		if len(agents) == 1 {
			word = "subagent"
		}
		return fmt.Sprintf("%d %s %s", len(agents), word, kinds[0])
	}
	parts := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		parts = append(parts, fmt.Sprintf("%d %s", count[kind], kind))
	}
	return strings.Join(parts, " · ")
}

// subagentElapsed says how long ago the server took d: "45s", "3m 05s",
// "1h 12m".
func subagentElapsed(d time.Duration) string {
	seconds := max(0, int(d.Round(time.Second)/time.Second))
	switch {
	case seconds < 60:
		return fmt.Sprintf("%ds", seconds)
	case seconds < 3600:
		return fmt.Sprintf("%dm %02ds", seconds/60, seconds%60)
	}
	return fmt.Sprintf("%dh %02dm", seconds/3600, seconds/60%60)
}

// pinnedSubagents returns this session's subagents for the bar: those that
// work, those with a report on its way to Pi, and those that did something
// since the bar was put away. active reports whether one works or reports,
// which the bar cannot be put away while it does.
func (a *App) pinnedSubagents() (shown []pocket.Subagent, active bool) {
	if a.view == nil {
		return nil, false
	}
	away := a.composer.pin.away[a.account][a.current]
	for _, sa := range a.view.Subagents {
		if !sa.Busy && !sa.Reporting && subagentNewest(sa) <= away {
			continue
		}
		shown = append(shown, sa)
		if sa.Busy || sa.Reporting {
			active = true
		}
	}
	return shown, active
}

// subagentDoing says what a subagent does this moment, from its peek: the
// call it waits on, the limit it waits for, its last step, or that it works.
func (a *App) subagentDoing(sa pocket.Subagent) string {
	if sa.Limited != 0 {
		return "Waiting for a usage limit to clear"
	}
	peek := a.peeks[sa.ConversationID]
	if tool, subject, waiting := approvalOf(peek, sa.ConversationID); waiting {
		return strings.TrimSpace("Waiting for approval: " + tool + " " + subject)
	}
	if step := a.lastStep(sa.ConversationID); step != "" {
		return step
	}
	if peek == nil {
		// Before its peek arrives, nothing is known but that it works.
		return "Working…"
	}
	return "Thinking…"
}

// approvalOf returns the call a peek waits on, for the session it belongs
// to or the first one it names.
func approvalOf(peek *pocket.Peek, id int) (tool, subject string, ok bool) {
	if peek == nil || len(peek.Approvals) == 0 {
		return "", "", false
	}
	ap := peek.Approvals[0]
	for _, a := range peek.Approvals {
		if a.ConversationID == id {
			ap = a
			break
		}
	}
	return ap.Tool, ap.Subject, true
}

// subagentTone is the color of a state's dot: working on the accent, a
// failure in the danger color, a stop in the warning one, and done in the
// success one.
func subagentTone(sa pocket.Subagent) workspaceui.Tone {
	switch subagentState(sa) {
	case "working":
		return workspaceui.Accent
	case "failed":
		return workspaceui.Danger
	case "stopped":
		return workspaceui.Warning
	}
	return workspaceui.Success
}

// subagentStep is the job status a state draws, as the inspector's
// subagent rows draw it.
func subagentStep(sa pocket.Subagent) stepState {
	switch subagentState(sa) {
	case "working":
		return stepRunning
	case "failed":
		return stepFailed
	case "stopped":
		return stepSkipped
	}
	return stepDone
}

// subagentModel is the model a subagent runs on, with its thinking level
// but "off": "gpt-6.1-sol · max".
func subagentModel(sa pocket.Subagent) string {
	if sa.RunsOn == nil {
		return ""
	}
	text := sa.RunsOn.Name
	if sa.RunsOn.Thinking != "" && sa.RunsOn.Thinking != "off" {
		text += " · " + sa.RunsOn.Thinking
	}
	return text
}

// subagentWhen says when it is, in the session's own terms: how long a
// working one has run, and how long ago the others ended.
func (a *App) subagentWhen(sa pocket.Subagent) string {
	state := subagentState(sa)
	if sa.Busy {
		if sa.AskedAt != 0 {
			return subagentElapsed(a.serverNow().Sub(sa.AskedAt.Time()))
		}
		return ""
	}
	if sa.AnsweredAt == 0 {
		return ""
	}
	when := state + " " + ago(a.serverNow(), sa.AnsweredAt.Time())
	if state == "failed" && sa.Dealt {
		// A failure someone dealt with says so, as the board does.
		when += " · dismissed"
	}
	return when
}

// watchSubagentPeeks follows the peeks of the subagents that work, so the
// bar says what each does this moment: it asks again only when that set
// changes.
func (a *App) watchSubagentPeeks() {
	pin := &a.composer.pin
	var busy []int
	for _, sa := range a.view.Subagents {
		if sa.Busy {
			busy = append(busy, sa.ConversationID)
		}
	}
	slices.Sort(busy)
	if slices.Equal(busy, pin.peeked) {
		return
	}
	pin.peeked = busy
	a.watchPeeks()
}

// putAwaySubagents puts the bar away for the session shown, until one of
// its subagents does something newer.
func (a *App) putAwaySubagents(shown []pocket.Subagent) {
	pin := &a.composer.pin
	var newest pocket.Millis
	for _, sa := range shown {
		newest = max(newest, subagentNewest(sa))
	}
	if pin.away == nil {
		pin.away = map[accountKey]map[int]pocket.Millis{}
	}
	if pin.away[a.account] == nil {
		pin.away[a.account] = map[int]pocket.Millis{}
	}
	pin.away[a.account][a.current] = newest
	pin.open = 0
}

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) subagentsPin(cx *core.Scope) core.Node { return nil }

func (a *App) parentPin(cx *core.Scope) core.Node { return nil }
