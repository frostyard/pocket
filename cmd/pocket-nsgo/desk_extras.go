package main

import (
	"context"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
)

func reviewOrder(level string) int {
	switch level {
	case "L4":
		return 0
	case "L3":
		return 1
	case "L2":
		return 2
	case "L1/L2":
		return 3
	case "L1":
		return 4
	}
	return 5
}

// Capture the last look before stamping this visit; subsequent refreshes keep
// the same baseline, so fresh marks do not vanish as soon as seen succeeds.
func (a *App) stampDeskSeen() {
	if a.desk.view == nil {
		return
	}
	a.desk.seenPending = false
	a.desk.seenBefore = a.desk.view.Seen
	a.desk.seenReady = true
	a.request("Marking the Desk seen", func(ctx context.Context, c *pocket.Client) error { return c.DeskSeen(ctx) }, func(err error) {
		if err != nil {
			a.toast("Could not mark the Desk seen: " + err.Error())
		}
	})
}

func (a *App) loadCompletedPlans() {
	if a.desk.completedLoading {
		return
	}
	a.desk.completedLoading = true
	client := a.link.client
	var plans []pocket.CompletedPlan
	a.request("Reading completed plans", func(ctx context.Context, c *pocket.Client) error {
		var err error
		plans, err = c.CompletedPlans(ctx)
		return err
	}, func(err error) {
		if a.link.client != client {
			return
		}
		a.desk.completedLoading = false
		a.desk.completedLoaded = true
		if err != nil {
			a.desk.completedErr = err.Error()
		} else {
			a.desk.completed = plans
			a.desk.completedErr = ""
		}
	})
}

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) deskExtras(cx *core.Scope, v *pocket.DeskView) core.Node { return nil }
