package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
)

type scheduleForm struct {
	session                                   int
	open                                      bool
	schedule                                  pocket.Schedule
	when, zone, text, next, originalNext, err string
}

func (a *App) editSchedule(s pocket.Schedule) {
	if a.scheduleBusy || a.current == 0 {
		return
	}
	zone := s.Zone
	if s.ID == "" {
		zone = a.opts.TimeZone()
	}
	if s.ID == "" && zone == "" {
		a.scheduleForm = &scheduleForm{session: a.current, open: true}
		return
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		a.toast("Unknown schedule timezone: " + zone)
		return
	}
	next := s.Next.Time().In(loc).Format("2006-01-02 15:04")
	a.scheduleForm = &scheduleForm{session: a.current, open: true, schedule: s, text: s.Text, next: next, originalNext: next, zone: zone}
}

func (a *App) scheduleAction(s pocket.Schedule, op string) {
	if a.scheduleBusy || a.current == 0 || !a.canSteer() {
		return
	}
	id := a.current
	a.scheduleBusy = true
	a.request(op+" schedule", func(ctx context.Context, c *pocket.Client) error {
		if op == "Cancel" {
			return c.CancelSchedule(ctx, id, s.ID)
		}
		return c.PauseSchedule(ctx, id, s.ID, s.Paused == 0)
	}, func(err error) {
		a.scheduleBusy = false
		if err != nil {
			a.toast(op + " schedule: " + err.Error())
		}
	})
}

func (a *App) saveSchedule(f *scheduleForm) {
	if a.scheduleForm != f || !f.open || a.scheduleBusy || !a.canSteer() {
		return
	}
	f.err = ""
	s := f.schedule
	s.Text, s.Zone = strings.TrimSpace(f.text), strings.TrimSpace(f.zone)
	if s.ID != "" {
		if s.Text == "" {
			f.err = "Enter a message."
			return
		}
		if f.next != f.originalNext || s.Zone != f.schedule.Zone {
			loc, err := time.LoadLocation(s.Zone)
			if err != nil {
				f.err = "Enter a valid timezone, such as America/New_York or UTC."
				return
			}
			next, err := time.ParseInLocation("2006-01-02 15:04", f.next, loc)
			if err != nil {
				f.err = "Enter the next time as YYYY-MM-DD HH:MM."
				return
			}
			s.Next = pocket.Millis(next.UnixMilli())
		}
	} else if strings.TrimSpace(f.when) == "" {
		f.err = "Enter when and what Pi should receive."
		return
	}
	id, when, zone := f.session, f.when, f.zone
	a.scheduleBusy = true
	a.request("Saving schedule", func(ctx context.Context, c *pocket.Client) error {
		if s.ID == "" {
			return c.Schedule(ctx, id, when, zone)
		}
		return c.EditSchedule(ctx, id, s)
	}, func(err error) {
		a.scheduleBusy = false
		if a.scheduleForm != f {
			if err != nil {
				a.toast("Saving schedule: " + err.Error())
			}
			return
		}
		if err != nil {
			f.err = err.Error()
			var api *pocket.APIError
			if errors.As(err, &api) && api.Status == 409 {
				f.err += " Close this form and open Edit again to use the latest schedule."
			}
			return
		}
		f.open = false
	})
}

func calendarRepeat(s pocket.Schedule) bool {
	var every struct {
		At string `json:"at"`
	}
	_ = json.Unmarshal(s.Every, &every)
	return every.At != ""
}

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) scheduleDialog(cx *core.Scope) core.Node { return nil }

func (a *App) schedulesSection(cx *core.Scope) core.Node { return nil }
