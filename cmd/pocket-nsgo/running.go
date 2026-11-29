package main

import (
	"context"
	"fmt"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

type runningState struct {
	data                        *pocket.RunningBoard
	loading, dirty, timer, busy bool
	err                         string
}

func (a *App) canSteer() bool { return a.hello != nil && a.hello.User.Role != "viewer" }

func (a *App) loadRunning() {
	if a.link.client == nil || a.selected != "x:motion" {
		return
	}
	if a.running == nil {
		a.running = &runningState{}
	}
	s := a.running
	if s.loading {
		s.dirty = true
		return
	}
	s.loading = true
	var data *pocket.RunningBoard
	a.request("Reading running work", func(ctx context.Context, c *pocket.Client) error {
		var err error
		data, err = c.Running(ctx)
		return err
	}, func(err error) {
		if a.running != s {
			return
		}
		s.loading = false
		s.err = ""
		if err != nil {
			s.err = err.Error()
		} else {
			s.data = data
		}
		if s.dirty {
			s.dirty = false
			a.loadRunning()
		}
		if !s.timer && a.selected == "x:motion" {
			s.timer = true
			a.after(5*time.Second, func() {
				if a.running == s {
					s.timer = false
					a.loadRunning()
				}
			})
		}
	})
}

func (a *App) stopRunning(task pocket.RunningTask) {
	s := a.running
	if s == nil || s.busy || !a.canSteer() || !task.Stoppable() {
		return
	}
	s.busy = true
	a.request("Stopping task", func(ctx context.Context, c *pocket.Client) error { return c.StopRunning(ctx, task) }, func(err error) {
		if a.running != s {
			return
		}
		s.busy = false
		if err != nil {
			a.toast("Could not stop task: " + err.Error())
		}
		a.loadRunning()
	})
}

func scheduleSummary(s pocket.Schedule) string {
	text := s.Next.Time().Format("2006-01-02 15:04 MST")
	if s.Zone != "" {
		if zone, err := time.LoadLocation(s.Zone); err == nil {
			text = s.Next.Time().In(zone).Format("2006-01-02 15:04 MST")
		}
	}
	if s.Repeat != "" {
		text += " · " + s.Repeat
	}
	if s.Paused > 0 {
		text += " · paused"
	}
	if s.Held != "" {
		text += " · held: " + s.Held
	}
	if s.Skipped > 0 {
		text += fmt.Sprintf(" · skipped %d times (previous message still queued)", s.Skipped)
	}
	return text
}

// runningLine is a row of Running now: a task or a scheduled message.
type runningLine struct {
	Schedule             bool
	Session              int
	Task                 pocket.RunningTask
	Label, Status, Since string
	Busy                 bool
	Tone                 workspaceui.Tone
	Stoppable            bool
	Key, StopLabel       string
}

// runningGroup is a session's tasks at work, or the scheduled messages.
type runningGroup struct {
	Session        int
	Schedule       bool
	Title, Agent   string
	OpenLabel, Key string
	Lines          []runningLine
}

// sinceColumn is the width of the column that says since when.
const sinceColumn core.Points = 72

// runningLineOf is a task at work as Running now shows it: busy while it
// runs, a warning while it waits or has stalled, quiet while it sleeps.
func runningLineOf(task pocket.RunningTask) runningLine {
	label := task.Label
	if task.Subagent != "" {
		label = task.Subagent + ": " + label
	}
	l := runningLine{Session: task.ConversationID, Task: task, Label: label, Status: task.Status, Tone: workspaceui.Neutral,
		Stoppable: task.Stoppable(), Key: fmt.Sprintf("%d:%d", task.ConversationID, task.ID),
		StopLabel: fmt.Sprintf("Stop task %d in session %d", task.ID, task.ConversationID)}
	if task.Since > 0 {
		l.Since = clock(task.Since.Time())
	}
	switch task.Status {
	case "running":
		l.Busy, l.Tone = true, workspaceui.Accent
	case "waiting":
		l.Tone = workspaceui.Warning
	}
	if task.Stalled > 0 {
		l.Busy, l.Tone = false, workspaceui.Warning
		l.Status += " · stalled since " + clock(task.Stalled.Time())
	}
	return l
}

// runningSection is Running now, on In motion: one card of the sessions
// with tasks at work, each session's tasks under its head, which opens
// it, Stop on those that stop; then the scheduled messages waiting.
func (a *App) runningSection(cx *core.Scope) core.Node {
	type board struct {
		On, Loading, Data, Steer bool
		Err                      string
		Count                    int
		Groups                   []runningGroup
	}
	return derive(a, cx, func() board {
		s := a.running
		if s == nil {
			return board{}
		}
		b := board{On: true, Loading: s.loading, Data: s.data != nil, Err: s.err, Steer: a.canSteer()}
		if s.data == nil {
			return b
		}
		for _, session := range s.data.Sessions {
			g := runningGroup{Session: session.ID, Title: firstNonEmpty(session.Title, fmt.Sprint("Session ", session.ID)),
				OpenLabel: fmt.Sprintf("Open running session %d", session.ID), Key: fmt.Sprint(session.ID)}
			if p := a.agentOf(a.byID[session.ID]); p != nil {
				g.Agent = p.ID
			}
			for _, task := range session.Tasks {
				if task.Kind == "pocket.schedule" {
					continue
				}
				if task.ConversationID == 0 {
					task.ConversationID = session.ID
				}
				g.Lines = append(g.Lines, runningLineOf(task))
			}
			if len(g.Lines) > 0 {
				b.Groups = append(b.Groups, g)
				b.Count += len(g.Lines)
			}
		}
		if len(s.data.Schedules) > 0 {
			g := runningGroup{Schedule: true, Title: "Scheduled messages", Key: "schedules"}
			for _, schedule := range s.data.Schedules {
				g.Lines = append(g.Lines, runningLine{Schedule: true, Session: schedule.Session,
					Label: schedule.Text, Status: firstNonEmpty(schedule.SessionTitle, fmt.Sprint("Session ", schedule.Session)) + " · " + scheduleSummary(schedule),
					Tone: workspaceui.Neutral, Key: fmt.Sprintf("schedule:%d:%s", schedule.Session, schedule.ID)})
			}
			b.Groups = append(b.Groups, g)
			b.Count += len(g.Lines)
		}
		return b
	}, func(cx *core.Scope, b board) core.Node {
		aside := ""
		if b.Count > 0 {
			aside = fmt.Sprint(b.Count)
		}
		children := []core.Node{quietHeading(cx, "Running now", aside)}
		if !b.On {
			return core.View{TestID: "running-now", Style: core.Style{Gap: workspaceui.SpaceS}, Children: children}
		}
		if b.Err != "" {
			children = append(children, failed("Reading running work", b.Err, nil))
		}
		switch {
		case !b.Data && b.Loading:
			children = append(children, row(ui.Spinner{Size: markSize, Label: "Reading running work"}, muted(cx, "Reading running work…")))
		case b.Data && len(b.Groups) == 0:
			children = append(children, muted(cx, "No running tasks or scheduled messages."))
		}
		if len(b.Groups) > 0 {
			var kids []core.Node
			for _, g := range b.Groups {
				kids = append(kids, a.runningHead(cx, g))
				rows := make([]core.Node, 0, len(g.Lines))
				for _, l := range g.Lines {
					rows = append(rows, a.runningRow(cx, l, b.Steer))
				}
				kids = append(kids, core.View{TestID: "running-group-" + g.Key, Children: hairlined(cx, rows)})
			}
			colors := ui.ColorsOf(cx)
			children = append(children, core.View{TestID: "running-cards", Style: core.Style{BorderWidth: hairline, CornerRadius: ui.RadiusCard, Overflow: core.Hidden},
				StyleFunc: func() core.Style { return core.Style{Background: colors.Raised(), BorderColor: colors.Border()} }, Children: kids})
		}
		return core.View{TestID: "running-now", Style: core.Style{Gap: workspaceui.SpaceS}, Children: children}
	})
}

// runningHead is a group's head on the inset ground: the session's agent
// and title, which open it, or the scheduled messages' own.
func (a *App) runningHead(cx *core.Scope, g runningGroup) core.Node {
	colors := ui.ColorsOf(cx)
	style := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, Padding: core.Symmetric(workspaceui.SpaceXS, workspaceui.SpaceM)}
	ground := func() core.Style { return core.Style{Background: colors.Inset()} }
	label := core.Text{Content: g.Title, Role: core.RoleHeader, MaxLines: 1,
		Style: ui.TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(workspaceui.ColorsOf(cx).Label)}
	count := muted(cx, fmt.Sprint(len(g.Lines)))
	if g.Schedule {
		return core.View{TestID: "running-head-" + g.Key, Style: style, StyleFunc: ground, Children: []core.Node{
			ui.Icon(lucide.CalendarClock, laneHeadIcon, colors.Muted), label, count}}
	}
	mark := ui.Icon(lucide.MessageSquare, laneHeadIcon, colors.Muted)
	if g.Agent != "" {
		mark = ui.Avatar{Name: a.agentName(g.Agent), Size: headAvatar}
	}
	session := g.Session
	return base.Button{Label: g.OpenLabel, TestID: "running-head-" + g.Key, OnPress: func(core.PressEvent) { a.open(session); a.changed() },
		Style: style, StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), Hover: &core.Style{Background: colors.Hover()}}
		},
		Children: []core.Node{mark, label, count, ui.Icon(lucide.ChevronRight, laneHeadIcon, colors.Muted)}}
}

// headAvatar is the size of the agent's avatar in a group's head.
const headAvatar core.Points = 18

// runningRow is a task at work or a scheduled message, in the list's
// columns: its state, what it is and does, since when, and Stop for a
// task that stops. A scheduled message opens its session.
func (a *App) runningRow(cx *core.Scope, l runningLine, steer bool) core.Node {
	colors := ui.ColorsOf(cx)
	children := []core.Node{
		rowState(cx, l.Busy, l.Tone),
		rowText(cx, []core.Node{motionLine(cx, l.Label, ui.TypeLabel, false)}, l.Status),
	}
	if l.Since != "" {
		children = append(children, core.Text{Content: l.Since, MaxLines: 1, Label: "since " + l.Since,
			Style:     ui.TypeCaption.Merge(core.Style{Width: core.Pt(sinceColumn), FlexShrink: 0, TextAlign: core.TextAlignEnd}),
			StyleFunc: ui.Colored(colors.Muted)})
	}
	if l.Stoppable && steer {
		task := l.Task
		children = append(children, ui.IconButton{Icon: lucide.CircleStop, Label: l.StopLabel,
			Disabled: follow(a, func() bool { return a.running == nil || a.running.busy }),
			OnPress:  a.on(func() { a.stopRunning(task) })})
	}
	style := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, Padding: core.Symmetric(workspaceui.SpaceS, workspaceui.SpaceM)}
	if !l.Schedule {
		return core.View{TestID: "running-" + l.Key, Style: style, Children: children}
	}
	session := l.Session
	return base.Button{Label: "Open the schedule: " + l.Label, TestID: "running-" + l.Key, OnPress: func(core.PressEvent) { a.open(session); a.changed() },
		Style: style, StyleFunc: workspaceui.SoftRows(cx), Children: children}
}
