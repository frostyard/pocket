package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

type scheduleForm struct {
	session                                   int
	open                                      bool
	schedule                                  pocket.Schedule
	when, zone, text, next, originalNext, err string
	// The fields' texts while the person types, mirrored into when,
	// zone, text and next.
	whenField, zoneField, textField, nextField *core.Signal[string]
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

// scheduleLine is a scheduled message as the inspector shows it.
type scheduleLine struct {
	ID, Text, Summary string
	Versioned, Paused bool
}

// schedulesSection is the session's scheduled messages: each with its
// next time and repeat, and for those who steer, Edit, Pause or Resume
// (on servers that version schedules) and Cancel; and a way to schedule
// another. A viewer sees no control that changes them.
func (a *App) schedulesSection(cx *core.Scope) core.Node {
	type schedules struct {
		Steer bool
		Lines []scheduleLine
	}
	return derive(a, cx, func() schedules {
		v := schedules{Steer: a.canSteer()}
		for _, s := range a.view.Schedules {
			v.Lines = append(v.Lines, scheduleLine{ID: s.ID, Text: s.Text, Summary: scheduleSummary(s), Versioned: s.Version != nil, Paused: s.Paused > 0})
		}
		return v
	}, func(cx *core.Scope, v schedules) core.Node {
		busy := follow(a, func() bool { return a.scheduleBusy })
		var children []core.Node
		if v.Steer {
			children = append(children, ui.Button{Text: "Schedule a message", Icon: lucide.CalendarClock, Variant: ui.ButtonSecondary, Disabled: busy,
				OnPress: a.on(func() { a.editSchedule(pocket.Schedule{}) })})
		}
		if len(v.Lines) == 0 {
			children = append(children, muted(cx, "Nothing scheduled."))
		}
		for _, l := range v.Lines {
			id := l.ID
			act := func(op string) func() {
				return a.on(func() {
					if s, ok := a.scheduleByID(id); ok {
						a.scheduleAction(s, op)
					}
				})
			}
			item := []core.Node{body(l.Text), muted(cx, l.Summary)}
			if v.Steer {
				var controls []core.Node
				if l.Versioned {
					label := "Pause"
					if l.Paused {
						label = "Resume"
					}
					controls = append(controls,
						ui.Button{Text: "Edit", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, Disabled: busy, OnPress: a.on(func() {
							if s, ok := a.scheduleByID(id); ok {
								a.editSchedule(s)
							}
						})},
						ui.Button{Text: label, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, Disabled: busy, OnPress: act(label)})
				}
				controls = append(controls, ui.Button{Text: "Cancel", Label: "Cancel the scheduled message", Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
					Disabled: busy, OnPress: act("Cancel")})
				item = append(item, wrapRow(controls...))
			}
			children = append(children, core.View{TestID: "schedule-" + id, Style: core.Style{Gap: workspaceui.SpaceXS}, Children: item})
		}
		return core.View{TestID: "inspector-schedules", Children: []core.Node{workspaceui.InspectorGroup("Scheduled messages", children...)}}
	})
}

// scheduleByID is the open session's schedule id as it is now.
func (a *App) scheduleByID(id string) (pocket.Schedule, bool) {
	for _, s := range a.view.Schedules {
		if s.ID == id {
			return s, true
		}
	}
	return pocket.Schedule{}, false
}

// scheduleDialog creates a scheduled message from a phrase of when and
// what, or edits one: its text, its next time (which a calendar repeat
// sets itself) and its timezone, the device's by default.
func (a *App) scheduleDialog(cx *core.Scope) core.Node {
	return derive(a, cx, func() string {
		if f := a.scheduleForm; f != nil && f.open {
			return fmt.Sprintf("%p", f)
		}
		return ""
	}, func(cx *core.Scope, shown string) core.Node {
		f := a.scheduleForm
		if shown == "" || f == nil {
			return nil
		}
		field := func(sig **core.Signal[string], text *string) *core.Signal[string] {
			if *sig == nil {
				*sig = core.NewSignal(a.ui.cx, *text)
			}
			return *sig
		}
		set := func(sig *core.Signal[string], text *string) func(string) {
			return func(v string) { sig.Set(v); *text = v }
		}
		busy := follow(a, func() bool { return a.scheduleBusy })
		var children []core.Node
		if f.schedule.ID == "" {
			when := field(&f.whenField, &f.when)
			children = append(children, body("When and what should Pi receive?"),
				ui.Input{Label: "When and message", TestID: "schedule-when", Placeholder: "in 2h check the deploy", AutoFocus: true,
					Value: when.Get, OnChange: set(when, &f.when), Disabled: busy},
				muted(cx, "Examples: tomorrow 9am check the build; every weekday 8:00 report progress."))
		} else {
			text, next := field(&f.textField, &f.text), field(&f.nextField, &f.next)
			calendar := calendarRepeat(f.schedule)
			children = append(children,
				ui.Input{Label: "Scheduled message", TestID: "schedule-text", Multiline: true, Value: text.Get, OnChange: set(text, &f.text), Disabled: busy},
				body("Next time (YYYY-MM-DD HH:MM)"),
				ui.Input{Label: "Next scheduled time", TestID: "schedule-next", Value: next.Get, OnChange: set(next, &f.next), Readonly: calendar,
					Disabled: follow(a, func() bool { return a.scheduleBusy || calendar })})
			if calendar {
				children = append(children, muted(cx, "The repeat rule sets the next time automatically."))
			}
			if f.schedule.Repeat != "" {
				children = append(children, muted(cx, "Repeats: "+f.schedule.Repeat+". This edit keeps the repeat rule."))
			}
		}
		zone := field(&f.zoneField, &f.zone)
		children = append(children, body("Timezone"),
			ui.Input{Label: "Schedule timezone", TestID: "schedule-zone", Placeholder: "Server's time zone", Value: zone.Get, OnChange: set(zone, &f.zone), Disabled: busy},
			derive(a, cx, func() string { return f.err }, func(cx *core.Scope, err string) core.Node {
				if err == "" {
					return nil
				}
				return workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: err}
			}))
		closeForm := a.on(func() { f.open = false })
		return ui.Dialog{Title: "Scheduled message", TestID: "schedule-dialog", StyleFunc: workspaceui.DialogPanel(cx), Style: core.Style{Width: core.Pt(scheduleDialogWidth)},
			Open: func() bool { return true },
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					closeForm()
				}
			},
			Children: children,
			Footer: []core.Node{
				ui.Button{Text: "Close", Variant: ui.ButtonSecondary, OnPress: closeForm},
				ui.Button{Text: "Save schedule", Variant: ui.ButtonPrimary, Disabled: busy, OnPress: a.on(func() { a.saveSchedule(f) })},
			}}
	})
}

// scheduleDialogWidth is the schedule dialog's width.
const scheduleDialogWidth core.Points = 560
