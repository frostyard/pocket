package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

type newPlanDraft struct {
	open, loading, busy           bool
	title, idea, lead, model, err string
	supervisor                    int
	roster                        *pocket.PlanRoster
	key                           planKey
	texts                         newPlanTexts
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

// newPlanTexts are New plan's fields as signals: made once per draft from
// its text, mirrored into it at each keystroke.
type newPlanTexts struct {
	title, idea, model *core.Signal[string]
}

// texts are s's field signals, made the first time they show.
func (a *App) newPlanTexts(s *newPlanDraft) newPlanTexts {
	if s.texts.title == nil {
		s.texts = newPlanTexts{core.NewSignal(a.ui.cx, s.title), core.NewSignal(a.ui.cx, s.idea), core.NewSignal(a.ui.cx, s.model)}
	}
	return s.texts
}

// newPlanRoster is what New plan shows of its state and the Desk roster.
type newPlanRoster struct {
	err, count            string
	loading, shown, start bool
	leads, supervisors    [][2]string // value, label
}

// newPlanDialog starts a plan: its lead and supervisor from the Desk
// roster, a title, the idea and an optional model.
func (a *App) newPlanDialog(cx *core.Scope) core.Node {
	return derive(a, cx, func() string {
		if s := a.newPlan; s != nil && s.open {
			return fmt.Sprintf("%p", s)
		}
		return ""
	}, func(cx *core.Scope, shown string) core.Node {
		s := a.newPlan
		if shown == "" || s == nil {
			return nil
		}
		t := a.newPlanTexts(s)
		busy := follow(a, func() bool { return s.busy })
		dismiss := func() { s.open = false; a.changed() }
		roster := derive(a, cx, func() newPlanRoster {
			v := newPlanRoster{err: s.err, loading: s.loading}
			r := s.roster
			if r == nil {
				return v
			}
			v.shown, v.start = true, r.StartPlan
			v.count = fmt.Sprintf("%d of %d plans open", r.Plans.Open, r.Plans.Max)
			for _, lead := range r.Leads {
				v.leads = append(v.leads, [2]string{lead.ID, lead.Name + " (" + lead.ID + ")"})
			}
			for _, id := range r.Supervisors {
				label := fmt.Sprintf("Session %d", id)
				if session := a.byID[id]; session != nil {
					label = fmt.Sprintf("%s (%d)", session.Title, id)
				}
				v.supervisors = append(v.supervisors, [2]string{strconv.Itoa(id), label})
			}
			return v
		}, func(cx *core.Scope, v newPlanRoster) core.Node {
			var nodes []core.Node
			if v.err != "" {
				nodes = append(nodes, workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: v.err})
			}
			if v.loading {
				nodes = append(nodes, row(ui.Spinner{Size: 16}, muted(cx, "Reading leads and supervisors…")))
			}
			if v.shown {
				nodes = append(nodes, caption(v.count))
				if !v.start {
					nodes = append(nodes, workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: "This server cannot start plans. Update the Team and Desk modules together."})
				}
				var leads, supervisors []ui.Option[string]
				for _, l := range v.leads {
					leads = append(leads, ui.Option[string]{Value: l[0], Label: l[1]})
				}
				for _, sup := range v.supervisors {
					supervisors = append(supervisors, ui.Option[string]{Value: sup[0], Label: sup[1]})
				}
				nodes = append(nodes,
					ui.Select[string]{Label: "Plan lead", TestID: "new-plan-lead", Options: leads, Style: core.Style{Width: core.Pct(100)}, Disabled: busy,
						Value: follow(a, func() string { return s.lead }), OnChange: func(id string) { s.lead = id; a.changed() }},
					ui.Select[string]{Label: "Plan supervisor", TestID: "new-plan-supervisor", Options: supervisors, Style: core.Style{Width: core.Pct(100)}, Disabled: busy,
						Value:    follow(a, func() string { return strconv.Itoa(s.supervisor) }),
						OnChange: func(id string) { s.supervisor, _ = strconv.Atoi(id); a.changed() }})
				if len(v.leads) == 0 || len(v.supervisors) == 0 {
					nodes = append(nodes, muted(cx, "A lead with a home and a known supervisor session are required."))
				}
			}
			if len(nodes) == 0 {
				return nil
			}
			return column(nodes...)
		})
		ready := func() bool {
			title, idea := strings.TrimSpace(t.title.Get()), strings.TrimSpace(t.idea.Get())
			a.revision()
			r := s.roster
			return !s.busy && r != nil && r.StartPlan && r.Plans.Open < r.Plans.Max && s.lead != "" && s.supervisor != 0 && title != "" && idea != ""
		}
		return ui.Dialog{Title: "New plan", Open: func() bool { return true }, StyleFunc: workspaceui.DialogPanel(cx),
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					dismiss()
				}
			},
			Children: []core.Node{core.View{TestID: "new-plan", Style: core.Style{Gap: workspaceui.SpaceS}, Children: []core.Node{
				roster,
				ui.Input{Label: "Plan title", Placeholder: "Title", Value: t.title.Get, OnChange: func(v string) { t.title.Set(v); s.title = v }, Disabled: busy, AutoFocus: true},
				ui.Input{Label: "Plan idea", Placeholder: "What should this plan accomplish?", Multiline: true, Style: core.Style{Height: core.Pt(newPlanIdeaHeight)},
					Value: t.idea.Get, OnChange: func(v string) { t.idea.Set(v); s.idea = v }, Disabled: busy},
				ui.Input{Label: "Plan model", Placeholder: "Model (optional; use the lead's default)", Value: t.model.Get, OnChange: func(v string) { t.model.Set(v); s.model = v }, Disabled: busy},
			}}},
			Footer: []core.Node{
				ui.Button{Text: "Cancel", Variant: ui.ButtonSecondary, OnPress: dismiss},
				ui.Button{Text: "Create plan", Variant: ui.ButtonPrimary, Disabled: func() bool { return !ready() }, Busy: busy, OnPress: a.on(a.startPlan)},
			}}
	})
}

// newPlanIdeaHeight is the idea field's height.
const newPlanIdeaHeight core.Points = 100
