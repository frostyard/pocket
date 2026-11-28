package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
)

type planDraft struct {
	words, why string
	marks      map[string]string
}
type planKey struct{ values, key string }
type planPage struct {
	id                       string
	view                     *pocket.PlanView
	loading, busy, reload    bool
	err, readErr             string
	drafts                   map[string]*planDraft
	keys                     map[string]planKey
	form, section, text, rev string
	formKey                  string
	formTexts                map[string]string
	tasks                    map[string]bool
	graph                    int
	reopen                   *pocket.PlanAsk
}

func (a *App) planOwner() bool { return a.hello != nil && a.hello.User.Role == "owner" }

func (a *App) loadPlan() {
	s := a.plan
	if s == nil || a.selected != "p:"+s.id {
		return
	}
	if s.loading || s.busy {
		s.reload = true
		return
	}
	s.reload = false
	s.loading = true
	id := s.id
	var view *pocket.PlanView
	a.request("Reading plan", func(ctx context.Context, c *pocket.Client) error {
		var err error
		view, err = c.DeskPlan(ctx, id)
		return err
	}, func(err error) {
		if a.plan != s {
			return
		}
		s.loading = false
		if s.reload {
			a.loadPlan()
			return
		}
		s.readErr = ""
		if err != nil {
			s.readErr = err.Error()
			return
		}
		s.view = view
	})
}
func (s *planPage) draft(ask pocket.PlanAsk) *planDraft {
	key := fmt.Sprintf("%s:%d", ask.ID, ask.Gen)
	d := s.drafts[key]
	if d == nil {
		d = &planDraft{marks: map[string]string{}}
		if d.marks == nil {
			d.marks = map[string]string{}
		}
		s.drafts[key] = d
	}
	return d
}

// Draft marks contain only edited cells; untouched cells follow the latest server view.
func planMarks(ask pocket.PlanAsk, d *planDraft) map[string]string {
	marks := maps.Clone(ask.Marks)
	if marks == nil {
		marks = map[string]string{}
	}
	for key, value := range d.marks {
		if value == "" {
			delete(marks, key)
		} else {
			marks[key] = value
		}
	}
	return marks
}
func (s *planPage) closeForm() {
	if s.form != "" {
		if s.formTexts == nil {
			s.formTexts = map[string]string{}
		}
		s.formTexts[s.formKey] = s.text
	}
	s.form = ""
}

// formSubmitKey names the form an action submits: the open form's key when the
// action is that form's own submit action, and nothing for any other action.
func (s *planPage) formSubmitKey(action string) string {
	if s.form == "" {
		return ""
	}
	if action == s.form || strings.HasPrefix(action, s.form+":") {
		return s.formKey
	}
	return ""
}
func (a *App) planBodyKey(s *planPage, action string, body map[string]any) {
	data, _ := json.Marshal(body)
	known := s.keys[action]
	if known.values != string(data) || known.key == "" {
		known = planKey{values: string(data), key: boardKey(a.opts.Now())}
		s.keys[action] = known
	}
	body["key"] = known.key
}
func (a *App) planAct(action string, body map[string]any) {
	s := a.plan
	if s == nil || s.view == nil || s.busy || s.loading || s.readErr != "" || !a.planOwner() || a.selected != "p:"+s.id {
		return
	}
	// Requests hold an immutable copy; fields can never change the request in flight.
	body = maps.Clone(body)
	keyed := action == "approve" || action == "changes" || action == "comment" || action == "revise" || strings.HasPrefix(action, "reopen:")
	if keyed {
		a.planBodyKey(s, action, body)
	}
	s.busy = true
	s.err = ""
	planID := s.id
	// Only the form this action submits loses its saved text on success.
	submitted := s.formSubmitKey(action)
	a.request("Updating plan", func(ctx context.Context, c *pocket.Client) error {
		kind, id, found := strings.Cut(action, ":")
		if found {
			switch kind {
			case "answer", "marks", "reopen":
				return c.PlanAskAction(ctx, id, kind, body)
			case "dismiss":
				return c.DismissPlanComment(ctx, planID, id)
			case "stop":
				return c.StopPlanConsult(ctx, planID, id)
			}
		}
		if action == "drop" {
			return c.DeskAct(ctx, planID, "drop", body)
		}
		return c.PlanAction(ctx, planID, action, body)
	}, func(err error) {
		if a.plan != s {
			return
		}
		s.busy = false
		if err != nil {
			s.err = err.Error()
			var api *pocket.APIError
			if errors.As(err, &api) && api.Status == 409 {
				s.err += " · Reading the latest plan. Review it and reopen the action before trying again."
				s.closeForm()
				a.loadPlan()
			} else if s.reload {
				a.loadPlan()
			}
			return
		}
		delete(s.keys, action)
		if strings.HasPrefix(action, "answer:") {
			id := strings.SplitN(action, ":", 2)[1]
			if gen, ok := body["gen"].(int); ok {
				delete(s.drafts, fmt.Sprintf("%s:%d", id, gen))
			}
		}
		if strings.HasPrefix(action, "marks:") {
			id := strings.TrimPrefix(action, "marks:")
			if gen, ok := body["gen"].(int); ok {
				if d := s.drafts[fmt.Sprintf("%s:%d", id, gen)]; d != nil {
					d.marks = map[string]string{}
				}
			}
		}
		if submitted != "" {
			delete(s.formTexts, submitted)
			if s.form != "" && s.formKey == submitted {
				s.form = ""
				s.text = ""
			}
		}
		a.loadPlan()
		a.loadDesk()
	})
}
func (a *App) beginPlanForm(kind, section string, ask *pocket.PlanAsk) {
	s := a.plan
	if s == nil || s.view == nil {
		return
	}
	s.closeForm()
	s.formKey = kind + ":" + section
	if ask != nil {
		s.formKey += fmt.Sprintf(":%s:%d", ask.ID, ask.Gen)
	}
	s.text = s.formTexts[s.formKey]
	s.form, s.section, s.rev = kind, section, s.view.Rev
	s.reopen = ask
	s.tasks = map[string]bool{}
	s.graph = 0
	if s.view.ApprovedGraph != nil {
		s.graph = s.view.ApprovedGraph.Version
	}
}

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) planPane(cx *core.Scope) core.Node { return notPorted("planPane") }

func (a *App) planActionDialog(cx *core.Scope) core.Node { return nil }

// openPlan shows plan thread id's page.
func (a *App) openPlan(id string) {
	if !a.planOwner() {
		return
	}
	a.goPlace("p:" + id)
	if a.plan != nil && a.plan.id == id {
		a.loadPlan()
		return
	}
	a.plan = &planPage{id: id, drafts: map[string]*planDraft{}, keys: map[string]planKey{}}
	a.loadPlan()
}
