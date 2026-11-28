package main

import (
	"context"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
)

// sessionDetails belongs to one visit to a session. Replacing its pointer also
// invalidates pending answers, including when the same session is reopened.
type sessionDetails struct {
	id                                           int
	identity                                     *pocket.TeamIdentity
	identityLoading, identityDirty, identityBusy bool
	goal                                         *pocket.ShiftGoal
	goalLoading, goalDirty                       bool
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

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) sessionIdentity(cx *core.Scope) core.Node { return nil }

func (a *App) shiftGoalSection(cx *core.Scope) core.Node { return nil }
