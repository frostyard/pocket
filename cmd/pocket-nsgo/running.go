package main

import (
	"context"
	"fmt"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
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

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) runningSection(cx *core.Scope) core.Node { return nil }
