package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
)

type newPlanDraft struct {
	open, loading, busy           bool
	title, idea, lead, model, err string
	supervisor                    int
	roster                        *pocket.PlanRoster
	key                           planKey
}

func (a *App) openNewPlan() {
	if !a.planOwner() {
		return
	}
	if s := a.newPlan; s != nil && (s.busy || s.loading || s.key.key != "") {
		s.open = true
		return
	}
	s := &newPlanDraft{open: true, loading: true}
	a.newPlan = s
	var roster *pocket.PlanRoster
	a.request("Reading plan leads", func(ctx context.Context, c *pocket.Client) error {
		var err error
		roster, err = c.PlanRoster(ctx)
		return err
	}, func(err error) {
		if a.newPlan != s {
			return
		}
		s.loading = false
		if err != nil {
			s.err = err.Error()
			return
		}
		s.roster = roster
		if len(roster.Leads) > 0 {
			s.lead = roster.Leads[0].ID
		}
		if len(roster.Supervisors) > 0 {
			s.supervisor = roster.Supervisors[0]
		}
	})
}
func (a *App) startPlan() {
	s := a.newPlan
	if s == nil || !s.open || s.busy || !a.planOwner() || s.roster == nil || !s.roster.StartPlan || s.supervisor == 0 || s.lead == "" || strings.TrimSpace(s.title) == "" || strings.TrimSpace(s.idea) == "" {
		return
	}
	body := map[string]any{"title": strings.TrimSpace(s.title), "idea": strings.TrimSpace(s.idea), "lead": s.lead}
	if strings.TrimSpace(s.model) != "" {
		body["model"] = strings.TrimSpace(s.model)
	}
	values, _ := json.Marshal(body)
	fingerprint := fmt.Sprintf("%d:%s", s.supervisor, values)
	if s.key.values != fingerprint {
		s.key = planKey{values: fingerprint, key: boardKey(a.opts.Now())}
	}
	body["key"] = s.key.key
	supervisor := s.supervisor
	s.busy = true
	s.err = ""
	var id string
	a.requestWithin(2*time.Minute, "Starting plan", func(ctx context.Context, c *pocket.Client) error {
		var err error
		id, err = c.NewPlan(ctx, supervisor, body)
		return err
	}, func(err error) {
		if a.newPlan != s {
			return
		}
		s.busy = false
		if err != nil {
			s.err = err.Error()
			return
		}
		if id == "" {
			s.err = "The server returned no plan identifier"
			return
		}
		s.key = planKey{}
		a.loadDesk()
		if !s.open {
			a.toast("Plan created: " + id)
			return
		}
		s.open = false
		a.openPlan(id)
	})
}

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) newPlanDialog(cx *core.Scope) core.Node { return nil }
