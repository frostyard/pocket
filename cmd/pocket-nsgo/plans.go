package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

type planDraft struct {
	words, why string
	marks      map[string]string
	// wordsText and whyText are what the answer's fields show, made the
	// first time they show; each keystroke mirrors into words and why.
	wordsText, whyText *core.Signal[string]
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

// The plan page's geometry: the criteria table's columns, the comment
// field's height and the scope form's task list.
const (
	planOptionWidth    core.Points = 180
	planCriterionWidth core.Points = 130
	planCommentHeight  core.Points = 90
	planTasksHeight    core.Points = 220
)

// planTitles name each plan action form.
var planTitles = map[string]string{"changes": "Request changes", "comment": "Add comment", "revise": "Stop and revise", "reopen": "Reopen decision", "drop": "Drop plan"}

// planLocked says the page takes no writes: an action or a read runs, the
// last read failed, the person is no owner, or the plan has ended.
func (a *App) planLocked(s *planPage) bool {
	p := s.view
	return a.plan != s || p == nil || s.busy || s.loading || s.readErr != "" || !a.planOwner() || p.State == "done" || p.State == "dropped"
}

// findAsk is the shown revision's ask id, nil when it has none.
func (s *planPage) findAsk(id string) *pocket.PlanAsk {
	if s.view == nil {
		return nil
	}
	for i := range s.view.Sections {
		for j := range s.view.Sections[i].Asks {
			if s.view.Sections[i].Asks[j].ID == id {
				return &s.view.Sections[i].Asks[j]
			}
		}
	}
	return nil
}

// planTexts are an answer draft's fields as signals, made once per draft.
func (a *App) planTexts(d *planDraft) (words, why *core.Signal[string]) {
	if d.wordsText == nil {
		d.wordsText = core.NewSignal(a.ui.cx, d.words)
		d.whyText = core.NewSignal(a.ui.cx, d.why)
	}
	return d.wordsText, d.whyText
}

// planOutline is the page's shape: its sections and their asks. The page
// builds its blocks again only when the shape changes, so a refresh that
// changes text, marks or comments keeps the answer fields and their focus.
type planOutline struct {
	shown    bool
	sections []planSectionShape
}

type planSectionShape struct {
	id   string
	asks []planAskShape
}

type planAskShape struct {
	id       string
	gen      int
	open     bool
	options  []string
	criteria [][2]string // id, label
}

// planPane is a plan's page: its progress, Markdown sections and asks, its
// task graph, consults and findings, and the owner's actions.
func (a *App) planPane(cx *core.Scope) core.Node {
	s := a.plan
	if s == nil {
		return nil
	}
	return pane(core.View{TestID: "plan-page", Style: core.Style{Gap: workspaceui.SpaceM}, Children: []core.Node{
		row(button("Back to In motion", a.on(func() { a.goPlace("x:motion") })), ui.Spacer{},
			ui.Button{Text: "Refresh plan", Variant: ui.ButtonSecondary, Disabled: follow(a, func() bool { return s.loading || s.busy }), OnPress: a.on(a.loadPlan)}),
		a.planStatus(cx, s),
		derive(a, cx, func() planOutline {
			var o planOutline
			if a.plan != s || s.view == nil {
				return o
			}
			o.shown = true
			for _, sec := range s.view.Sections {
				shape := planSectionShape{id: sec.ID}
				for _, ask := range sec.Asks {
					k := planAskShape{id: ask.ID, gen: ask.Gen, open: ask.Open, options: ask.Options}
					for _, c := range ask.Criteria {
						k.criteria = append(k.criteria, [2]string{c.ID, c.Label})
					}
					shape.asks = append(shape.asks, k)
				}
				o.sections = append(o.sections, shape)
			}
			return o
		}, func(cx *core.Scope, o planOutline) core.Node {
			if !o.shown {
				return nil
			}
			nodes := []core.Node{a.planHead(cx, s)}
			for _, sec := range o.sections {
				nodes = append(nodes, a.planSection(cx, s, sec))
			}
			nodes = append(nodes, a.planExtras(cx, s))
			return stack(nodes...)
		}),
	}})
}

// planStatus is the page's state: reading, and what failed.
func (a *App) planStatus(cx *core.Scope, s *planPage) core.Node {
	type status struct {
		loading      bool
		err, readErr string
	}
	return derive(a, cx, func() status {
		if a.plan != s {
			return status{}
		}
		return status{s.loading, s.err, s.readErr}
	}, func(cx *core.Scope, v status) core.Node {
		var nodes []core.Node
		if v.loading {
			nodes = append(nodes, row(ui.Spinner{Size: 16}, muted(cx, "Reading plan…")))
		}
		if v.err != "" {
			nodes = append(nodes, workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: v.err})
		}
		if v.readErr != "" {
			nodes = append(nodes, failed("Reading plan", v.readErr, a.on(a.loadPlan)))
		}
		if len(nodes) == 0 {
			return nil
		}
		return column(nodes...)
	})
}

// planHeadShape is what the page's head shows of the plan.
type planHeadShape struct {
	title, caption, waiting, preamble string
	steps                             [][3]string // label, state, detail
	session                           int
	rev, state, approveOff            string
	graph                             int
	hasGraph, canApprove, canRevise   bool
}

// planHead is the plan's title, progress and actions, and its preamble.
func (a *App) planHead(cx *core.Scope, s *planPage) core.Node {
	return derive(a, cx, func() planHeadShape {
		p := s.view
		if a.plan != s || p == nil {
			return planHeadShape{}
		}
		h := planHeadShape{title: p.ID + " · " + p.Title, caption: p.State + " · " + a.agentName(p.Lead) + " · revision " + p.Rev,
			waiting: strings.Join(p.Waiting, " · "), preamble: p.Preamble, session: p.Session, rev: p.Rev, state: p.State,
			approveOff: p.ApproveOff, canApprove: p.CanApprove, canRevise: p.CanRevise}
		for _, step := range p.Progress.Steps {
			h.steps = append(h.steps, [3]string{step.Label, step.State, step.Detail})
		}
		if p.Graph != nil {
			h.hasGraph, h.graph = true, p.Graph.Version
		}
		return h
	}, func(cx *core.Scope, h planHeadShape) core.Node {
		locked := follow(a, func() bool { return a.planLocked(s) })
		var steps []core.Node
		for _, step := range h.steps {
			tone := workspaceui.Neutral
			switch step[1] {
			case "current":
				tone = workspaceui.Accent
			case "done":
				tone = workspaceui.Success
			}
			steps = append(steps, ui.Tooltip{Text: step[1] + " · " + step[2], Trigger: pill(step[0], tone)})
		}
		nodes := []core.Node{
			core.Text{Content: h.title, Style: ui.TypeHeading, Role: core.RoleHeader},
			caption(h.caption),
			wrapRow(steps...),
		}
		if h.waiting != "" {
			nodes = append(nodes, muted(cx, "Waiting: "+h.waiting))
		}
		var actions []core.Node
		if h.session != 0 {
			actions = append(actions, button("Planning session", a.on(func() { a.open(h.session) })))
		}
		var approve core.Node = ui.Button{Text: "Approve plan", Variant: ui.ButtonPrimary, TestID: "plan-approve",
			Disabled: func() bool { return locked() || !h.canApprove || !h.hasGraph },
			OnPress: a.on(func() {
				if h.hasGraph {
					a.planAct("approve", map[string]any{"rev": h.rev, "graph": h.graph})
				}
			})}
		if h.approveOff != "" {
			approve = ui.Tooltip{Text: h.approveOff, Trigger: approve}
		}
		actions = append(actions, approve)
		if h.state == "review" {
			actions = append(actions, ui.Button{Text: "Request changes…", Variant: ui.ButtonSecondary, Disabled: locked,
				OnPress: a.on(func() { a.beginPlanForm("changes", "", nil) })})
		}
		if h.canRevise {
			actions = append(actions, ui.Button{Text: "Stop and revise…", Variant: ui.ButtonSecondary, Disabled: locked,
				OnPress: a.on(func() { a.beginPlanForm("revise", "", nil) })})
		}
		if h.state != "done" && h.state != "dropped" {
			actions = append(actions, ui.Button{Text: "Drop plan…", Variant: ui.ButtonSecondary, Disabled: locked,
				OnPress: a.on(func() { a.beginPlanForm("drop", "", nil) })})
		}
		nodes = append(nodes, wrapRow(actions...))
		if !h.canApprove && h.approveOff != "" {
			nodes = append(nodes, caption(h.approveOff))
		}
		if h.preamble != "" {
			nodes = append(nodes, a.markdown(h.preamble))
		}
		return column(nodes...)
	})
}

// planSectionView is what a section shows besides its asks.
type planSectionView struct {
	heading, text string
	desk, takes   bool
	comments      [][4]string // id, by, state, text
}

// planSection is a section of the plan: its heading and Markdown, its
// asks, its comments and the way to add one.
func (a *App) planSection(cx *core.Scope, s *planPage, shape planSectionShape) core.Node {
	view := func() planSectionView {
		if a.plan != s || s.view == nil {
			return planSectionView{}
		}
		for _, sec := range s.view.Sections {
			if sec.ID != shape.id {
				continue
			}
			v := planSectionView{heading: sec.Heading, text: sec.Text, desk: sec.Desk, takes: s.view.State == "drafting" || s.view.State == "review"}
			for _, c := range sec.Comments {
				v.comments = append(v.comments, [4]string{c.ID, c.By, c.State, c.Text})
			}
			return v
		}
		return planSectionView{}
	}
	locked := follow(a, func() bool { return a.planLocked(s) })
	nodes := []core.Node{derive(a, cx, func() [2]string { v := view(); return [2]string{v.heading, v.text} }, func(cx *core.Scope, v [2]string) core.Node {
		return column(core.Text{Content: v[0], Style: ui.TypeTitle, Role: core.RoleHeader}, a.markdown(v[1]))
	})}
	for _, ask := range shape.asks {
		nodes = append(nodes, a.planAsk(cx, s, ask))
	}
	nodes = append(nodes, derive(a, cx, view, func(cx *core.Scope, v planSectionView) core.Node {
		var out []core.Node
		for _, c := range v.comments {
			id := c[0]
			block := []core.Node{caption(c[1] + " · " + c[2]), body(c[3])}
			if c[2] == "open" {
				block = append(block, row(ui.Button{Text: "Dismiss comment", Label: "Dismiss " + id, Variant: ui.ButtonSecondary, Disabled: locked,
					OnPress: a.on(func() { a.planAct("dismiss:"+id, map[string]any{}) })}))
			}
			out = append(out, column(block...))
		}
		if !v.desk && v.takes {
			out = append(out, row(ui.Button{Text: "Comment…", Label: "Comment on " + v.heading, Variant: ui.ButtonSecondary, Disabled: locked,
				OnPress: a.on(func() { a.beginPlanForm("comment", shape.id, nil) })}))
		}
		if len(out) == 0 {
			return nil
		}
		return column(out...)
	}))
	return core.View{TestID: "plan-section-" + shape.id, Style: core.Style{Gap: workspaceui.SpaceS}, Children: nodes}
}

// planAskView is what an ask shows of itself apart from its fields.
type planAskView struct {
	text, answer, why, resolved string
	findings                    []string
	reopen                      bool
}

// planAsk is a decision: its question, its answer once given, the
// criteria table and, while it is open, the answer's fields; once
// answered, the way to reopen it.
func (a *App) planAsk(cx *core.Scope, s *planPage, k planAskShape) core.Node {
	head := derive(a, cx, func() planAskView {
		ask := s.findAsk(k.id)
		if a.plan != s || ask == nil {
			return planAskView{}
		}
		v := planAskView{text: ask.ID + " · " + ask.Text}
		if !ask.Open {
			if ask.Answer != nil {
				v.answer = ask.Answer.Words + " · " + ask.Answer.By
			}
			if ask.Why != nil {
				v.why = ask.Why.Text
			}
			if ask.Resolved != nil {
				v.resolved = ask.Resolved.Why
			}
		}
		return v
	}, func(cx *core.Scope, v planAskView) core.Node {
		nodes := []core.Node{strong(v.text)}
		if v.answer != "" {
			nodes = append(nodes, body(v.answer))
		}
		if v.why != "" {
			nodes = append(nodes, muted(cx, v.why))
		}
		if v.resolved != "" {
			nodes = append(nodes, caption(v.resolved))
		}
		return column(nodes...)
	})
	nodes := []core.Node{head}
	if len(k.criteria) > 0 && len(k.options) > 0 {
		nodes = append(nodes, a.planMatrix(cx, s, k))
	}
	nodes = append(nodes, derive(a, cx, func() planAskView {
		ask := s.findAsk(k.id)
		if a.plan != s || ask == nil {
			return planAskView{}
		}
		var v planAskView
		for _, f := range ask.Findings {
			v.findings = append(v.findings, a.agentName(f.Agent)+" · "+f.Stance+": "+f.Summary)
		}
		v.reopen = !ask.Open && ask.Answer != nil && s.view.State != "done" && s.view.State != "dropped"
		return v
	}, func(cx *core.Scope, v planAskView) core.Node {
		var out []core.Node
		for _, f := range v.findings {
			out = append(out, caption(f))
		}
		if v.reopen {
			out = append(out, row(ui.Button{Text: "Reopen decision…", Label: "Reopen " + k.id, Variant: ui.ButtonSecondary,
				Disabled: follow(a, func() bool { return a.planLocked(s) }),
				OnPress: a.on(func() {
					if ask := s.findAsk(k.id); ask != nil && !ask.Open && ask.Answer != nil {
						reopened := *ask
						a.beginPlanForm("reopen", "", &reopened)
					}
				})}))
		}
		if len(out) == 0 {
			return nil
		}
		return column(out...)
	}))
	if k.open {
		nodes = append(nodes, a.planAnswer(cx, s, k))
	}
	return core.View{TestID: "plan-ask-" + k.id, Style: core.Style{Gap: workspaceui.SpaceS}, Children: nodes}
}

// planMatrix is an ask's options against its criteria: each cell blank,
// yes, partly or no. An open ask's cells start from the server's marks
// and keep the owner's edits in the draft; an answered ask's are the
// server's, read only.
func (a *App) planMatrix(cx *core.Scope, s *planPage, k planAskShape) core.Node {
	d := s.draft(pocket.PlanAsk{ID: k.id, Gen: k.gen})
	choices := []ui.Option[string]{{Value: "", Label: "—"}, {Value: "yes", Label: "Yes"}, {Value: "partly", Label: "Partly"}, {Value: "no", Label: "No"}}
	head := []core.Node{core.Text{Content: "Option", Style: ui.TypeLabel.Merge(core.Style{Width: core.Pt(planOptionWidth)})}}
	for _, c := range k.criteria {
		head = append(head, core.Text{Content: c[1], Style: ui.TypeCaption.Merge(core.Style{Width: core.Pt(planCriterionWidth)})})
	}
	rows := []core.Node{row(head...)}
	for i, option := range k.options {
		cells := []core.Node{core.Text{Content: option, Style: ui.TypeBody.Merge(core.Style{Width: core.Pt(planOptionWidth)})}}
		for _, c := range k.criteria {
			key := fmt.Sprintf("%d/%s", i, c[0])
			cells = append(cells, ui.Select[string]{Label: k.id + " · " + option + " · " + c[1], TestID: "plan-mark-" + k.id + "-" + key,
				Options: choices, Style: core.Style{Width: core.Pt(planCriterionWidth)},
				Value: follow(a, func() string {
					ask := s.findAsk(k.id)
					if ask == nil {
						return ""
					}
					if !ask.Open {
						return ask.Marks[key]
					}
					return planMarks(*ask, d)[key]
				}),
				OnChange: func(v string) { d.marks[key] = v; a.changed() },
				Disabled: follow(a, func() bool { return a.planLocked(s) || !k.open })})
		}
		rows = append(rows, row(cells...))
	}
	return ui.ScrollView{Horizontal: true, Children: []core.Node{column(rows...)}}
}

// planAnswer is an open ask's answer: its options as buttons, the answer
// and why fields, Answer and Save marks. The fields' text is the draft's,
// by ask id and generation, so it outlives a refresh and a 409.
func (a *App) planAnswer(cx *core.Scope, s *planPage, k planAskShape) core.Node {
	d := s.draft(pocket.PlanAsk{ID: k.id, Gen: k.gen})
	words, why := a.planTexts(d)
	locked := follow(a, func() bool { return a.planLocked(s) })
	current := func() *pocket.PlanAsk {
		if ask := s.findAsk(k.id); ask != nil && ask.Gen == k.gen && ask.Open {
			return ask
		}
		return nil
	}
	var options []core.Node
	for _, option := range k.options {
		options = append(options, ui.Button{Text: option, Variant: ui.ButtonSecondary, Disabled: locked, OnPress: func() { d.words = option; words.Set(option) }})
	}
	var nodes []core.Node
	if len(options) > 0 {
		nodes = append(nodes, wrapRow(options...))
	}
	nodes = append(nodes,
		ui.Input{Label: "Answer " + k.id, Placeholder: "Your answer", Value: words.Get, OnChange: func(v string) { words.Set(v); d.words = v }, Disabled: locked},
		ui.Input{Label: "Why " + k.id, Placeholder: "Why (optional)", Value: why.Get, OnChange: func(v string) { why.Set(v); d.why = v }, Disabled: locked})
	actions := []core.Node{ui.Button{Text: "Answer", Label: "Send answer " + k.id, Variant: ui.ButtonPrimary,
		Disabled: func() bool { return locked() || strings.TrimSpace(words.Get()) == "" },
		OnPress: a.on(func() {
			ask := current()
			if ask == nil || strings.TrimSpace(d.words) == "" {
				return
			}
			body := map[string]any{"words": strings.TrimSpace(d.words), "why": strings.TrimSpace(d.why), "gen": ask.Gen}
			if len(d.marks) > 0 {
				body["marks"] = planMarks(*ask, d)
			}
			a.planAct("answer:"+ask.ID, body)
		})}}
	if len(k.criteria) > 0 {
		actions = append(actions, ui.Button{Text: "Save marks", Label: "Save marks " + k.id, Variant: ui.ButtonSecondary, Disabled: locked,
			OnPress: a.on(func() {
				if ask := current(); ask != nil {
					a.planAct("marks:"+ask.ID, map[string]any{"gen": ask.Gen, "marks": planMarks(*ask, d)})
				}
			})})
	}
	nodes = append(nodes, row(actions...))
	return column(nodes...)
}

// planExtrasView is what the page shows after its sections.
type planExtrasView struct {
	graphs   []planGraphView
	consults [][4]string // id, head, question, "1" when it can stop
	findings [][3]string // id, head, summary
}

type planGraphView struct {
	title string
	tasks []planTaskView
}

type planTaskView struct {
	head, meta string
	acceptance []string
}

// planExtras are the task graph, the approved graph when it differs, the
// consults and the findings.
func (a *App) planExtras(cx *core.Scope, s *planPage) core.Node {
	return derive(a, cx, func() planExtrasView {
		p := s.view
		var v planExtrasView
		if a.plan != s || p == nil {
			return v
		}
		if p.Graph != nil {
			v.graphs = append(v.graphs, a.planGraph(p.Graph, "Task graph"))
		}
		if p.ApprovedGraph != nil && (p.Graph == nil || p.Graph.Version != p.ApprovedGraph.Version) {
			v.graphs = append(v.graphs, a.planGraph(p.ApprovedGraph, "Approved graph"))
		}
		for _, c := range p.Consults {
			stop := ""
			if c.CanStop {
				stop = "1"
			}
			v.consults = append(v.consults, [4]string{c.ID, a.agentName(c.Agent) + " · " + c.State, c.Question, stop})
		}
		for _, f := range p.Findings {
			v.findings = append(v.findings, [3]string{f.ID, a.agentName(f.Agent) + " · " + f.Stance, f.Summary})
		}
		return v
	}, func(cx *core.Scope, v planExtrasView) core.Node {
		var nodes []core.Node
		for _, g := range v.graphs {
			tasks := []core.Node{core.Text{Content: g.title, Style: ui.TypeTitle, Role: core.RoleHeader}}
			for _, t := range g.tasks {
				lines := []core.Node{strong(t.head), caption(t.meta)}
				for _, line := range t.acceptance {
					lines = append(lines, body("• "+line))
				}
				tasks = append(tasks, core.View{Style: core.Style{Gap: workspaceui.SpaceXS}, Children: lines})
			}
			nodes = append(nodes, column(tasks...))
		}
		if len(v.consults) > 0 {
			nodes = append(nodes, core.Text{Content: "Consults", Style: ui.TypeTitle, Role: core.RoleHeader})
		}
		for _, c := range v.consults {
			id := c[0]
			block := []core.Node{strong(c[1]), body(c[2])}
			if c[3] != "" {
				block = append(block, row(ui.Button{Text: "Stop consult", Label: "Stop consult " + id, Variant: ui.ButtonSecondary,
					Disabled: follow(a, func() bool { return a.planLocked(s) }),
					OnPress:  a.on(func() { a.planAct("stop:"+id, map[string]any{}) })}))
			}
			nodes = append(nodes, column(block...))
		}
		for _, f := range v.findings {
			nodes = append(nodes, column(strong(f[1]), a.markdown(f[2])))
		}
		if len(nodes) == 0 {
			return nil
		}
		return stack(nodes...)
	})
}

// planGraph is what a task graph shows under its title.
func (a *App) planGraph(g *pocket.PlanGraph, heading string) planGraphView {
	v := planGraphView{title: fmt.Sprintf("%s · v%d", heading, g.Version)}
	for _, t := range g.Tasks {
		v.tasks = append(v.tasks, planTaskView{head: t.ID + " · " + t.Title + " · " + t.State,
			meta: a.agentName(t.Agent) + " · " + t.Repo + " · depends on " + strings.Join(t.Deps, ", "), acceptance: t.Acceptance})
	}
	return v
}

// planFormView is the shape of the open action form: it builds again only
// when the form, or what it lists, changes.
type planFormView struct {
	key, form, id, title string
	scope                bool
	sections             [][2]string // id, heading
	tasks                [][2]string // id, title
}

// planActionDialog is the open plan action's form.
func (a *App) planActionDialog(cx *core.Scope) core.Node {
	return derive(a, cx, func() planFormView {
		s := a.plan
		if s == nil || s.form == "" || s.view == nil || a.selected != "p:"+s.id {
			return planFormView{}
		}
		p := s.view
		v := planFormView{key: s.formKey, form: s.form, id: p.ID, title: p.Title,
			scope: s.form == "revise" || (s.form == "reopen" && (p.State == "approved" || p.State == "building" || p.State == "verifying"))}
		if s.form == "changes" {
			for _, sec := range p.Sections {
				if !sec.Desk {
					v.sections = append(v.sections, [2]string{sec.ID, sec.Heading})
				}
			}
		}
		if v.scope && p.ApprovedGraph != nil {
			for _, t := range p.ApprovedGraph.Tasks {
				v.tasks = append(v.tasks, [2]string{t.ID, t.ID + " · " + t.Title})
			}
		}
		return v
	}, func(cx *core.Scope, v planFormView) core.Node {
		if v.form == "" {
			return nil
		}
		return a.planForm(cx, a.plan, v)
	})
}

// planForm is a plan action's form: request changes (with an optional
// section comment), add a comment, stop and revise, reopen a decision or
// drop the plan. Its text is the form's own, kept when it closes; a scope
// change and a drop ask before they run.
func (a *App) planForm(cx *core.Scope, s *planPage, v planFormView) core.Node {
	heading := planTitles[v.form]
	text := core.NewSignal(cx, s.text)
	locked := follow(a, func() bool { return a.plan != s || s.busy || s.loading || s.readErr != "" || !a.planOwner() })
	reason := v.scope || v.form == "drop"
	limit := 1000
	if reason {
		limit = 300
		if v.form == "drop" {
			limit = 200
		}
	}
	trimmed := func() string { return strings.TrimSpace(text.Get()) }
	invalid := func() bool {
		if v.form == "reopen" && !v.scope {
			return false
		}
		t := trimmed()
		return len(utf16.Encode([]rune(t))) > limit || (reason && strings.ContainsAny(t, "\r\n"))
	}
	missingSection := func() bool {
		a.revision()
		return v.form == "changes" && trimmed() != "" && s.section == ""
	}
	needsText := v.form == "comment" || reason
	setText := func(t string) { text.Set(t); s.text = t }
	var nodes []core.Node
	if v.form == "changes" {
		options := []ui.Option[string]{{Value: "", Label: "Whole plan"}}
		for _, sec := range v.sections {
			options = append(options, ui.Option[string]{Value: sec[0], Label: sec[1]})
		}
		nodes = append(nodes, ui.Select[string]{Label: "Changes section", TestID: "plan-changes-section", Options: options, Style: core.Style{Width: core.Pct(100)},
			Value: follow(a, func() string { return s.section }), OnChange: func(id string) { s.section = id; a.changed() }, Disabled: locked})
	}
	switch {
	case reason:
		nodes = append(nodes, ui.Input{Label: "Plan action text", Placeholder: "Reason", Value: text.Get, OnChange: setText, Disabled: locked, AutoFocus: true},
			caption(fmt.Sprintf("One line, up to %d characters", limit)))
	case v.form != "reopen":
		nodes = append(nodes, ui.Input{Label: "Plan action text", Placeholder: "Comment (up to 1000 characters)", Multiline: true,
			Style: core.Style{Height: core.Pt(planCommentHeight)}, Value: text.Get, OnChange: setText, Disabled: locked, AutoFocus: true})
	}
	nodes = append(nodes, core.Show{When: invalid, Then: func(*core.Scope) core.Node {
		return workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: "The text exceeds the limit or contains a line break."}
	}})
	if v.scope && len(v.tasks) > 0 {
		var boxes []core.Node
		for _, t := range v.tasks {
			id := t[0]
			boxes = append(boxes, ui.Checkbox{Text: t[1], TestID: "plan-task-" + id, Disabled: locked,
				Checked:  follow(a, func() bool { return s.tasks[id] }),
				OnChange: func(on bool) { s.tasks[id] = on; a.changed() }})
		}
		nodes = append(nodes, caption("Tasks to stop for this scope change:"),
			ui.ScrollView{Style: core.Style{MaxHeight: core.Pt(planTasksHeight)}, Children: []core.Node{core.View{Children: boxes}}})
	}
	nodes = append(nodes, core.Show{When: missingSection, Then: func(*core.Scope) core.Node { return caption("Choose the section this comment is about.") }})
	submit := func() {
		if a.plan != s || s.form != v.form || s.formKey != v.key || invalid() || missingSection() {
			return
		}
		t := strings.TrimSpace(s.text)
		if needsText && t == "" {
			return
		}
		body := map[string]any{}
		action := s.form
		switch s.form {
		case "comment":
			body = map[string]any{"text": t, "section": s.section, "rev": s.rev}
		case "changes":
			body = map[string]any{"rev": s.rev}
			if t != "" {
				body["text"] = t
				body["section"] = s.section
			}
		case "drop":
			body["reason"] = t
		case "reopen":
			if s.reopen == nil {
				return
			}
			action = "reopen:" + s.reopen.ID
			body["gen"] = s.reopen.Gen
		}
		if v.scope {
			tasks := []string{}
			for id, on := range s.tasks {
				if on {
					tasks = append(tasks, id)
				}
			}
			slices.Sort(tasks)
			body["tasks"], body["graph"], body["why"] = tasks, s.graph, t
		}
		if !reason {
			a.planAct(action, body)
			return
		}
		description := "Revise plan " + v.id + " · " + v.title + " and stop the selected tasks? " + t
		if action == "drop" {
			description = "End plan " + v.id + " · " + v.title + " and stop its tasks? This cannot be undone. " + t
		}
		a.destroy(heading+"?", description, "Confirm "+strings.ToLower(heading), func() {
			if a.plan == s {
				a.planAct(action, body)
			}
		})
	}
	return ui.Dialog{Title: heading, Open: func() bool { return true }, StyleFunc: workspaceui.DialogPanel(cx),
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open && a.plan == s {
				s.closeForm()
				a.changed()
			}
		},
		Children: []core.Node{core.View{TestID: "plan-form", Style: core.Style{Gap: workspaceui.SpaceS}, Children: nodes}},
		Footer: []core.Node{
			ui.Button{Text: "Cancel action", Variant: ui.ButtonSecondary, Disabled: follow(a, func() bool { return s.busy }), OnPress: a.on(s.closeForm)},
			ui.Button{Text: heading, Label: "Submit " + strings.ToLower(heading), Variant: ui.ButtonPrimary, OnPress: a.on(submit),
				Disabled: func() bool { return locked() || invalid() || missingSection() || (needsText && trimmed() == "") }},
		}}
}
