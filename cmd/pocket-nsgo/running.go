package main

import (
	"context"
	"fmt"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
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
	Schedule                  bool
	Session                   int
	Task                      pocket.RunningTask
	Title, Label, Status      string
	Stoppable                 bool
	Key, OpenLabel, StopLabel string
}

// runningSection is Running now, on In motion: the tasks at work across
// the sessions, each with Open and, for those that stop, Stop; and the
// scheduled messages waiting.
func (a *App) runningSection(cx *core.Scope) core.Node {
	type board struct {
		On, Loading, Data, Steer bool
		Err                      string
		Lines                    []runningLine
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
			for _, task := range session.Tasks {
				if task.Kind == "pocket.schedule" {
					continue
				}
				label := task.Label
				if task.Subagent != "" {
					label = task.Subagent + ": " + label
				}
				status := task.Status
				if task.Since > 0 {
					status += " · since " + clock(task.Since.Time())
				}
				if task.Stalled > 0 {
					status += " · stalled since " + clock(task.Stalled.Time())
				}
				b.Lines = append(b.Lines, runningLine{Session: task.ConversationID, Task: task, Title: session.Title, Label: label, Status: status,
					Stoppable: task.Stoppable(), Key: fmt.Sprintf("%d:%d", task.ConversationID, task.ID),
					OpenLabel: fmt.Sprintf("Open running session %d", task.ConversationID),
					StopLabel: fmt.Sprintf("Stop task %d in session %d", task.ID, task.ConversationID)})
			}
		}
		for _, schedule := range s.data.Schedules {
			b.Lines = append(b.Lines, runningLine{Schedule: true, Session: schedule.Session, Title: schedule.SessionTitle, Label: schedule.Text,
				Status: scheduleSummary(schedule), Key: fmt.Sprintf("schedule:%d:%s", schedule.Session, schedule.ID)})
		}
		return b
	}, func(cx *core.Scope, b board) core.Node {
		aside := ""
		if n := len(b.Lines); n > 0 {
			aside = fmt.Sprint(n)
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
		case b.Data && len(b.Lines) == 0:
			children = append(children, muted(cx, "No running tasks or scheduled messages."))
		}
		for _, l := range b.Lines {
			children = append(children, a.runningRow(cx, l, b.Steer))
		}
		return core.View{TestID: "running-now", Style: core.Style{Gap: workspaceui.SpaceS}, Children: children}
	})
}

// runningRow is a task at work or a scheduled message, and what can be
// done to it.
func (a *App) runningRow(cx *core.Scope, l runningLine, steer bool) core.Node {
	session := l.Session
	text := core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
		strong(l.Title), body(l.Label), muted(cx, l.Status),
	}}
	children := []core.Node{text}
	if l.Schedule {
		children = append(children, button("Open schedule", a.on(func() { a.open(session) })))
	} else {
		children = append(children, ui.Button{Text: "Open", Label: l.OpenLabel, Variant: ui.ButtonSecondary, OnPress: a.on(func() { a.open(session) })})
		if l.Stoppable && steer {
			task := l.Task
			children = append(children, ui.Button{Text: "Stop", Label: l.StopLabel, Variant: ui.ButtonSecondary,
				Disabled: follow(a, func() bool { return a.running == nil || a.running.busy }),
				OnPress:  a.on(func() { a.stopRunning(task) })})
		}
	}
	return core.View{TestID: "running-" + l.Key, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceM}, Children: children}
}
