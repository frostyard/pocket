package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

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

// pinDot is the side of a subagent's dot in the folded bar.
const pinDot core.Points = 7

// pinDots is how many dots the folded bar draws before it counts the rest.
const pinDots = 6

// pinShown is what the subagents bar draws.
type pinShown struct {
	show, active, folded bool
	summary, label, lead string
	dots                 []workspaceui.Tone
	more                 int
	rows                 []pinRowShown
}

// pinRowShown is one subagent of the unfolded bar.
type pinRowShown struct {
	id                                   int
	name, when, model, doing, err, asked string
	tip                                  string
	step                                 stepState
	reporting, busy, stop                bool
	// dismiss offers Dismiss for a failure nobody dealt with, at its
	// time; dismissing says it is being dismissed.
	dismiss, dismissing bool
	at                  pocket.Millis
}

// subagentsPin draws this session's subagents above the field, as the web
// app's subagents bar: it shows while one works or has a report on its way
// to Pi, and after they finish until it is put away. Folded, 1 line: how
// many are in each state and what the newest working one does. Unfolded, a
// row each.
func (a *App) subagentsPin(cx *core.Scope) core.Node {
	// The bar says what each working subagent does: their peeks follow
	// the set that works.
	cx.Effect(func() {
		a.revision()
		if a.view != nil {
			a.watchSubagentPeeks()
		}
	})
	return derive(a, cx, a.pinShown, func(cx *core.Scope, v pinShown) core.Node {
		if !v.show {
			return nil
		}
		children := []core.Node{a.subagentsTop(cx, v)}
		if !v.folded {
			rows := make([]core.Node, 0, len(v.rows))
			for _, r := range v.rows {
				rows = append(rows, a.subagentPinRow(cx, r))
			}
			children = append(children, core.Scroll{TestID: "subagents-list", Style: core.Style{MaxHeight: core.Pt(queueDockHeight)}, Children: []core.Node{
				core.View{Style: core.Style{Gap: workspaceui.SpaceXS, MinWidth: core.Pt(0)}, Children: rows}}})
		}
		return dock(workspaceui.SpaceS, workspaceui.SpaceS, core.Style{FlexShrink: 0}, dockPanel(cx, core.Style{}, children...))
	})
}

// pinShown derives the bar from the session's subagents.
func (a *App) pinShown() pinShown {
	if a.view == nil {
		return pinShown{}
	}
	shown, active := a.pinnedSubagents()
	if len(shown) == 0 {
		return pinShown{}
	}
	ordered := orderedSubagents(shown)
	v := pinShown{show: true, active: active, folded: a.composer.pin.open != a.current, summary: subagentSummary(shown)}
	// What the button says, the newest one's work too: the label stands for
	// everything in the bar.
	v.label = "Subagents: " + v.summary
	for i := range ordered {
		if ordered[i].Busy {
			if v.folded {
				v.lead = ordered[i].Name + ": " + a.subagentDoing(ordered[i])
				v.label += ". " + v.lead
			}
			break
		}
	}
	for i, sa := range ordered {
		if i == pinDots {
			v.more = len(ordered) - pinDots
			break
		}
		v.dots = append(v.dots, subagentTone(sa))
	}
	if v.folded {
		return v
	}
	steer := a.canSteer()
	for _, sa := range ordered {
		r := pinRowShown{id: sa.ConversationID, name: sa.Name, when: a.subagentWhen(sa), model: subagentModel(sa), tip: sa.Error,
			step: subagentStep(sa), reporting: sa.Reporting, busy: sa.Busy, stop: sa.Busy && steer}
		if sa.Busy {
			r.doing = a.subagentDoing(sa)
		}
		if subagentState(sa) == "failed" && sa.Error != "" {
			r.err = firstLine(sa.Error)
		}
		if subagentState(sa) == "failed" && !sa.Dealt && steer {
			r.dismiss, r.at, r.dismissing = true, sa.AnsweredAt, a.dismissAsked(sa.ConversationID, sa.AnsweredAt)
		}
		if sa.Asked != "" {
			r.asked = truncate(firstLine(sa.Asked), 120)
		}
		v.rows = append(v.rows, r)
	}
	return v
}

// subagentsTop draws the bar's folded line, which unfolds the list, and the
// way to put it away once nothing works or reports.
func (a *App) subagentsTop(cx *core.Scope, v pinShown) core.Node {
	pin := &a.composer.pin
	colors := ui.ColorsOf(cx)
	dots := make([]core.Node, 0, len(v.dots)+1)
	for _, tone := range v.dots {
		color := toneColor(cx, tone)
		dots = append(dots, core.View{Style: core.Style{Width: core.Pt(pinDot), Height: core.Pt(pinDot), CornerRadius: ui.RadiusFull},
			StyleFunc: func() core.Style { return core.Style{Background: color()} }})
	}
	if v.more > 0 {
		dots = append(dots, caption(fmt.Sprintf("+%d", v.more)))
	}
	children := []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceXS}, Children: dots},
		core.Text{Content: v.summary, MaxLines: 1, Style: ui.TypeCaption},
	}
	if v.lead != "" {
		children = append(children, core.View{Style: ui.FillRest, Children: []core.Node{
			core.Text{Content: v.lead, MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}}})
	} else {
		children = append(children, core.View{Style: ui.FillRest})
	}
	chevron := lucide.ChevronDown
	if v.folded {
		chevron = lucide.ChevronRight
	}
	children = append(children, ui.Icon(chevron, dockIcon, colors.Muted))
	id := a.current
	top := []core.Node{pressRow(cx, v.label, "", nil, a.on(func() {
		if pin.open != id {
			pin.open = id
		} else {
			pin.open = 0
		}
	}), core.Style{FlexGrow: 1, FlexShrink: 1}, children...)}
	if !v.active {
		top = append(top, ui.IconButton{Icon: lucide.X, Label: "Put the subagents bar away", OnPress: a.on(func() {
			shown, _ := a.pinnedSubagents()
			a.putAwaySubagents(shown)
		})})
	}
	return row(top...)
}

// subagentMark is a subagent's state as a mark: a spinner while it works,
// and a sign of how it ended.
func subagentMark(cx *core.Scope, state stepState, name, tip string) core.Node {
	colors := ui.ColorsOf(cx)
	var mark core.Node
	switch state {
	case stepRunning:
		mark = ui.Spinner{Label: name + " works"}
	case stepFailed:
		mark = ui.Icon(lucide.CircleX, dockIcon, colors.Danger)
	case stepSkipped:
		mark = ui.Icon(lucide.CircleMinus, dockIcon, colors.Warn)
	default:
		mark = ui.Icon(lucide.CircleCheck, dockIcon, colors.Up)
	}
	if tip == "" {
		return mark
	}
	return ui.Tooltip{Text: tip, Trigger: mark}
}

// subagentPinRow draws one subagent of the unfolded bar: where it is, what
// it was asked, what it does, and the way to open it, stop it, or dismiss
// its failure.
func (a *App) subagentPinRow(cx *core.Scope, r pinRowShown) core.Node {
	colors := ui.ColorsOf(cx)
	head := []core.Node{subagentMark(cx, r.step, r.name, r.tip), core.Text{Content: r.name, MaxLines: 1, Style: ui.TypeLabel}}
	if r.when != "" {
		head = append(head, core.Text{Content: r.when, MaxLines: 1, Style: ui.TypeCaption})
	}
	if r.model != "" {
		head = append(head, core.Text{Content: r.model, MaxLines: 1, Style: ui.TypeCaption})
	}
	if r.reporting {
		head = append(head, pill("report on its way to Pi", workspaceui.Accent))
	}
	lines := []core.Node{row(head...)}
	if r.doing != "" {
		lines = append(lines, core.Text{Content: r.doing, MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)})
	}
	if r.err != "" {
		lines = append(lines, core.Text{Content: r.err, MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Danger)})
	}
	if r.asked != "" {
		lines = append(lines, core.Text{Content: r.asked, MaxLines: 1, Style: ui.TypeCaption})
	}
	id, name := r.id, r.name
	out := []core.Node{pressRow(cx, "Open subagent "+name, "", nil, a.on(func() { a.open(id) }), core.Style{FlexGrow: 1, FlexShrink: 1},
		core.View{Style: ui.FillRest.Merge(core.Style{Gap: workspaceui.SpaceXS}), Children: lines})}
	if r.stop {
		out = append(out, ui.IconButton{Icon: lucide.CircleStop, Label: "Stop " + name, OnPress: a.on(func() {
			a.request("Stopping "+name, func(ctx context.Context, cl *pocket.Client) error {
				return cl.Abort(ctx, id)
			}, nil)
		})})
	}
	if r.dismiss {
		at, dismissing := r.at, r.dismissing
		out = append(out, ui.Tooltip{Text: "It stays here as failed, and no longer needs you", Trigger: ui.Button{Text: "Dismiss", Label: "Dismiss " + name,
			Variant: ui.ButtonSecondary, Size: ui.SizeSmall, Disabled: func() bool { return dismissing },
			OnPress: a.on(func() { a.dismissSubagent(id, name, at) })}})
	}
	return row(out...)
}

// parentShown is the session the parent pin leads back to.
type parentShown struct {
	id    int
	title string
}

// parentPin draws the way back to the session that started the subagent
// shown, as the web app's parent session button.
func (a *App) parentPin(cx *core.Scope) core.Node {
	return derive(a, cx, func() parentShown {
		if a.view == nil || a.view.Conversation.Parent == nil {
			return parentShown{}
		}
		return parentShown{id: a.view.Conversation.Parent.ID, title: a.view.Conversation.Parent.Title}
	}, func(cx *core.Scope, p parentShown) core.Node {
		if p.id == 0 {
			return nil
		}
		colors, kit := ui.ColorsOf(cx), workspaceui.ColorsOf(cx)
		back := base.Button{Label: "Back to main session: " + p.title, OnPress: func(core.PressEvent) { a.open(p.id); a.changed() },
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, MinWidth: core.Pt(0),
				Padding: core.Symmetric(workspaceui.SpaceS, workspaceui.SpaceM), CornerRadius: ui.RadiusCard, BorderWidth: 1, Cursor: core.CursorPointer},
			StyleFunc: func() core.Style {
				return core.Style{Background: kit.Panel(), BorderColor: colors.Border(), Hover: &core.Style{Background: colors.Hover()},
					FocusVisible: ui.FocusRing(cx, 2)}
			},
			Children: []core.Node{
				ui.Icon(lucide.ArrowLeft, dockIcon, colors.Muted),
				core.Text{Content: "Back to main session", MaxLines: 1, Style: ui.TypeLabel},
				core.View{Style: ui.FillRest, Children: []core.Node{core.Text{Content: p.title, MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}}},
			}}
		return dock(workspaceui.SpaceS, 0, core.Style{FlexShrink: 0}, ui.Tooltip{Text: "Return to " + p.title, Trigger: back})
	})
}
