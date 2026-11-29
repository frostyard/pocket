package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// sessionDetails belongs to one visit to a session. Replacing its pointer also
// invalidates pending answers, including when the same session is reopened.
type sessionDetails struct {
	id                                           int
	identity                                     *pocket.TeamIdentity
	identityLoading, identityDirty, identityBusy bool
	goal                                         *pocket.ShiftGoal
	goalLoading, goalDirty                       bool
	// cardOpen says the shift's status card is unfolded.
	cardOpen bool
}

func (a *App) detailsForSession() *sessionDetails {
	if a.current == 0 || a.link.client == nil {
		return nil
	}
	if a.details == nil || a.details.id != a.current {
		a.details = &sessionDetails{id: a.current}
	}
	return a.details
}

func (a *App) loadSessionIdentity() {
	if !a.team.on {
		return
	}
	s := a.detailsForSession()
	if s == nil {
		return
	}
	if s.identityLoading {
		s.identityDirty = true
		return
	}
	s.identityLoading = true
	var identity *pocket.TeamIdentity
	a.request("Reading session identity", func(ctx context.Context, c *pocket.Client) error {
		var err error
		identity, err = c.TeamSession(ctx, s.id)
		return err
	}, func(err error) {
		if a.details != s {
			return
		}
		s.identityLoading = false
		if err == nil {
			s.identity = identity
		}
		if s.identityDirty {
			s.identityDirty = false
			a.loadSessionIdentity()
		}
	})
}

func (a *App) loadShiftGoal() {
	s := a.detailsForSession()
	if s == nil {
		return
	}
	if s.goalLoading {
		s.goalDirty = true
		return
	}
	s.goalLoading = true
	var goal *pocket.ShiftGoal
	a.request("Reading shift goal", func(ctx context.Context, c *pocket.Client) error {
		var err error
		goal, err = c.ShiftGoal(ctx, s.id)
		return err
	}, func(err error) {
		if a.details != s {
			return
		}
		s.goalLoading = false
		if err == nil {
			s.goal = goal
		}
		if s.goalDirty {
			s.goalDirty = false
			a.loadShiftGoal()
		}
	})
}

func (a *App) setSessionIdentity(agent string, pin bool) {
	s := a.detailsForSession()
	if s == nil || s.identityBusy {
		return
	}
	s.identityBusy = true
	a.request("Changing session identity", func(ctx context.Context, c *pocket.Client) error {
		if pin {
			return c.TeamPinIdentity(ctx, s.id, agent)
		}
		return c.TeamSetIdentity(ctx, s.id, agent)
	}, func(err error) {
		if a.details != s {
			return
		}
		s.identityBusy = false
		if err != nil {
			a.toast("Identity unchanged: " + err.Error())
			return
		}
		a.loadSessionIdentity()
	})
}

// sessionIdentity is the named agent the session runs as, on a team: a
// menu that chooses one or none, and while the session's folder chose it,
// the way to keep it.
func (a *App) sessionIdentity(cx *core.Scope) core.Node {
	type choice struct{ ID, Name string }
	type identity struct {
		On, Disabled, Implicit, Busy bool
		Name, Agent                  string
		Agents                       []choice
	}
	return derive(a, cx, func() identity {
		if !a.team.on {
			return identity{}
		}
		s := a.details
		v := identity{On: true, Name: "Choose an agent", Disabled: s == nil || s.identityLoading || s.identityBusy}
		if s != nil && s.identity != nil {
			v.Name = "No named agent"
			if p := s.identity.Identity; p != nil {
				v.Name, v.Agent = p.Name, p.ID
			}
			v.Implicit, v.Busy = s.identity.Implicit, s.identityBusy
		}
		for _, p := range a.team.agents {
			v.Agents = append(v.Agents, choice{p.ID, p.Name})
		}
		return v
	}, func(cx *core.Scope, v identity) core.Node {
		if !v.On {
			return nil
		}
		trigger := ui.Button{Text: v.Name, Icon: lucide.Bot, Variant: ui.ButtonSecondary, Label: "Session identity"}
		var menu core.Node
		if v.Disabled {
			trigger.Disabled = func() bool { return true }
			menu = trigger
		} else {
			items := []core.Node{ui.MenuItem{Text: "No named agent", Checked: func() bool { return v.Agent == "" },
				OnSelect: a.on(func() { a.setSessionIdentity("", false) })}}
			for _, p := range v.Agents {
				items = append(items, ui.MenuItem{Text: p.Name, Checked: func() bool { return v.Agent == p.ID },
					OnSelect: a.on(func() { a.setSessionIdentity(p.ID, false) })})
			}
			menu = ui.Menu{Label: "Session identity", TestID: "session-identity", Trigger: trigger, Children: items}
		}
		children := []core.Node{menu}
		if v.Implicit && v.Agent != "" {
			agent := v.Agent
			children = append(children, caption("From this session's folder"),
				ui.Tooltip{Text: "Keep this agent if the session moves to another folder", Trigger: ui.Button{Text: "Keep this identity", Variant: ui.ButtonSecondary,
					Disabled: func() bool { return v.Busy }, OnPress: a.on(func() { a.setSessionIdentity(agent, true) })}})
		}
		return core.View{TestID: "inspector-identity", Style: core.Style{Gap: workspaceui.SpaceS, AlignItems: core.AlignStart}, Children: children}
	})
}

// shiftGoalSection is the session's night-shift goal: what it works
// toward, when it stops, its state and rounds, and how to steer it.
func (a *App) shiftGoalSection(cx *core.Scope) core.Node {
	type goal struct {
		Has bool
		G   pocket.ShiftGoal
	}
	return derive(a, cx, func() goal {
		if s := a.details; s != nil && s.goal != nil {
			return goal{true, *s.goal}
		}
		return goal{}
	}, func(cx *core.Scope, v goal) core.Node {
		if !v.Has {
			return nil
		}
		g := v.G
		rows := []fact{{Key: "State", Value: g.Status}, {Key: "Round", Value: fmt.Sprintf("%d of %d", g.Round, g.MaxRounds)},
			{Key: "Until", Value: shiftTime(g.DeadlineLabel, g.Deadline)}, {Key: "Start", Value: shiftTime(g.StartLabel, g.Start)},
			{Key: "Waits", Value: shiftWaits(g)}, {Key: "Worker", Value: g.Worker},
			{Key: "Check", Value: g.Check}, {Key: "Stopped", Value: shiftStopped(g)}}
		kids := []core.Node{strong(g.Objective)}
		if g.Standing != "" {
			kids = append(kids, muted(cx, g.Standing))
		}
		kids = append(kids, body("Stop when: "+g.Stop), factRows(rows))
		if g.Card != "" {
			card := g.Card
			kids = append(kids, ui.Collapsible{Variant: ui.CollapsibleArrowLeft, Text: "Status card", TestID: "shift-card",
				Open: follow(a, func() bool { return a.details != nil && a.details.cardOpen }),
				OnOpenChange: func(open bool) {
					if a.details != nil {
						a.details.cardOpen = open
					}
					a.changed()
				},
				Content: core.Text{Content: card, Style: ui.TypeCode, Selectable: core.SelectableOn}})
		}
		kids = append(kids, muted(cx, "Use /team-shift status, stop or resume in the composer."))
		return workspaceui.InspectorGroup("Shift", kids...)
	})
}

// shiftTime is a shift's time as the server says it, else as Pocket
// does from its exact time; empty with neither.
func shiftTime(label string, at *pocket.Millis) string {
	if label != "" || at == nil || *at == 0 {
		return label
	}
	return clock(at.Time())
}

// shiftWaits says why a shift's start waits, in words.
func shiftWaits(g pocket.ShiftGoal) string {
	switch {
	case g.StartWhy == "deepseek-peak":
		return "for DeepSeek's off-peak hours"
	case g.StartWhy != "":
		return g.StartWhy
	case g.Waiting && g.StartLabel != "":
		return "until " + g.StartLabel
	}
	return ""
}

// shiftStopped says why a shift stopped: its word, and its code when the
// word does not say it.
func shiftStopped(g pocket.ShiftGoal) string {
	switch {
	case g.ReasonWord != "" && g.Reason != "" && !strings.EqualFold(g.ReasonWord, g.Reason):
		return g.ReasonWord + " (" + g.Reason + ")"
	case g.ReasonWord != "":
		return g.ReasonWord
	}
	return g.Reason
}
