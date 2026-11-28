package main

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// Settings > Spend: what Pi spent, by person and by session, against
// their limits (GET /api/spend), as the web app's Spend sheet shows it.
// The owner sees the total, and sets and clears the limits (POST
// /api/spend); everyone else sees their own sessions and themselves.

// spending is Settings > Spend's state: what the server last said, for
// the sign-in that read it, and the limit being changed.
type spending struct {
	// client is the sign-in data belongs to; reading the one whose read is
	// on its way.
	client, reading *pocket.Client
	data            *pocket.SpendSummary
	err             string
	// stale asks for a new read when Spend shows next.
	stale bool
	// editing is the row whose limit is being changed ("s:12", "p:u2"),
	// draft its field's text; saving says the change is on its way and
	// editErr is its failure.
	editing string
	draft   *core.Signal[string]
	saving  bool
	editErr string
}

// maxBudget is the largest limit the server takes, in dollars.
const maxBudget = 1_000_000

// spendMeterWidth is the width of a row's meter, spendAmountWidth that of
// its spend, spendLimitWidth that of its limit and spendChangeWidth that
// of its Change; spendFieldWidth is the width of the limit's field.
const (
	spendMeterWidth  core.Points = 96
	spendAmountWidth core.Points = 72
	spendLimitWidth  core.Points = 96
	spendChangeWidth core.Points = 72
	spendFieldWidth  core.Points = 96
)

// spendNow is the summary of the sign-in of now, nil before one is read.
func (a *App) spendNow() *pocket.SpendSummary {
	s := &a.prefs.spend
	if s.client == nil || s.client != a.link.client {
		return nil
	}
	return s.data
}

// loadSpend reads what Pi spent.
func (a *App) loadSpend() {
	s := &a.prefs.spend
	client := a.link.client
	if client == nil || s.reading == client {
		return
	}
	if s.client != client {
		*s = spending{client: client, draft: s.draft}
	}
	s.reading, s.stale = client, false
	var out *pocket.SpendSummary
	a.request("Reading what Pi spent", func(ctx context.Context, c *pocket.Client) error {
		var err error
		out, err = c.Spend(ctx)
		return err
	}, func(err error) {
		if s.reading == client {
			s.reading = nil
		}
		if s.client != client {
			return
		}
		if err != nil {
			s.err = err.Error()
			return
		}
		s.data, s.err = out, ""
	})
}

// parseBudget reads a limit in dollars ("5", "$12.50"): more than 0 and
// at most the server's largest.
func parseBudget(text string) (float64, bool) {
	text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "$"))
	v, err := strconv.ParseFloat(strings.ReplaceAll(text, ",", ""), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v > maxBudget {
		return 0, false
	}
	return v, true
}

// money writes dollars as the web app does: "$2.50".
func money(v float64) string { return fmt.Sprintf("$%.2f", v) }

// editBudget opens row key's limit for a change, its field holding budget.
func (a *App) editBudget(key string, budget *float64) {
	s := &a.prefs.spend
	if s.draft == nil {
		s.draft = core.NewSignal(a.ui.cx, "")
	}
	text := ""
	if budget != nil {
		text = strconv.FormatFloat(*budget, 'f', -1, 64)
	}
	s.draft.Set(text)
	s.editing, s.editErr, s.saving = key, "", false
}

// cancelBudget closes the limit being changed.
func (a *App) cancelBudget() {
	s := &a.prefs.spend
	if !s.saving {
		s.editing, s.editErr = "", ""
	}
}

// saveBudget sets row key's limit to budget, nil for none, and reads the
// spend again.
func (a *App) saveBudget(key string, budget *float64) {
	s := &a.prefs.spend
	client := a.link.client
	if client == nil || s.saving {
		return
	}
	kind, target, _ := strings.Cut(key, ":")
	id, _ := strconv.Atoi(target)
	what := "Removing the spend limit"
	if budget != nil {
		what = "Setting a spend limit of " + money(*budget)
	}
	s.saving, s.editErr = true, ""
	a.console.Add(levelCommand, "spend", what)
	var out *pocket.SpendSummary
	a.request(what, func(ctx context.Context, c *pocket.Client) error {
		var err error
		if kind == "s" {
			err = c.SetSessionBudget(ctx, id, budget)
		} else {
			err = c.SetPersonBudget(ctx, target, budget)
		}
		if err != nil {
			return err
		}
		// The limit is set; a failed read leaves the last summary shown.
		out, _ = c.Spend(ctx)
		return nil
	}, func(err error) {
		if s.client != client {
			return
		}
		s.saving = false
		if err != nil {
			s.editErr = err.Error()
			return
		}
		s.editing = ""
		if out != nil {
			s.data = out
		} else {
			s.stale = true
		}
	})
}

// submitBudget sets row key's limit to the field's amount, when it is one.
func (a *App) submitBudget(key string) {
	if v, ok := parseBudget(a.prefs.spend.draft.GetUntracked()); ok {
		a.saveBudget(key, &v)
	}
}

// spendRow is a person or a session as Spend shows it.
type spendRow struct {
	Key, Title, Spent, Limit string
	Budget                   float64
	HasBudget, Editable      bool
	// Usage is the spend against the limit, or against the largest spend
	// of its group without one; Meter its color.
	Usage float64
	Meter ui.MeterVariant
	// Session is the session the row opens, 0 for none.
	Session int
}

// spendLook is what Spend shows.
type spendLook struct {
	// State is "loading", "failed" or "ready".
	State, Err, Total string
	People, Sessions  []spendRow
	Editing, EditErr  string
	Saving, Need      bool
	// Owner says the owner reads it, who changes the limits.
	Owner bool
}

// spendLookOf is what Spend shows now.
func (a *App) spendLookOf() spendLook {
	s := &a.prefs.spend
	sum := a.spendNow()
	reading := s.reading != nil && s.reading == a.link.client
	look := spendLook{State: "ready"}
	failed := s.client == a.link.client && s.err != ""
	look.Need = !reading && a.link.client != nil && (s.stale || (sum == nil && !failed))
	switch {
	case sum == nil && failed:
		look.State, look.Err = "failed", s.err
		return look
	case sum == nil:
		look.State = "loading"
		return look
	}
	owner := a.serverOwner()
	look.Owner = owner
	if sum.Total != nil {
		look.Total = money(*sum.Total)
	}
	me := ""
	owners := map[string]bool{}
	if a.hello != nil {
		me = a.hello.User.ID
		for _, u := range a.hello.Users {
			owners[u.ID] = u.Role == "owner"
		}
	}
	largest := func(spent []float64) float64 {
		m := 1.0
		for _, v := range spent {
			m = max(m, v)
		}
		return m
	}
	var spent []float64
	for _, p := range sum.People {
		spent = append(spent, p.Spent)
	}
	most := largest(spent)
	for _, p := range sum.People {
		// The owner has no limit of their own.
		look.People = append(look.People, spendRowOf("p:"+p.ID, p.Name, p.Spent, p.Budget, most, owner && p.ID != me && !owners[p.ID], 0))
	}
	spent = spent[:0]
	for _, ss := range sum.Sessions {
		spent = append(spent, ss.Spent)
	}
	most = largest(spent)
	for _, ss := range sum.Sessions {
		open := 0
		if _, ok := a.byID[ss.ID]; ok {
			open = ss.ID
		}
		look.Sessions = append(look.Sessions, spendRowOf(fmt.Sprintf("s:%d", ss.ID), firstNonEmpty(ss.Title, "New session"), ss.Spent, ss.Budget, most, owner, open))
	}
	look.Editing, look.Saving, look.EditErr = s.editing, s.saving, s.editErr
	return look
}

// spendRowOf is a row of Spend.
func spendRowOf(key, title string, spent float64, budget *float64, most float64, editable bool, session int) spendRow {
	r := spendRow{Key: key, Title: title, Spent: money(spent), Limit: "no limit", Editable: editable, Session: session, Meter: ui.MeterAccent}
	of := most
	if budget != nil {
		r.Budget, r.HasBudget, r.Limit, of = *budget, true, "limit "+money(*budget), *budget
	}
	if of > 0 {
		r.Usage = min(max(spent/of, 0), 1)
	}
	switch {
	case budget != nil && spent >= *budget:
		r.Meter = ui.MeterDanger
	case budget != nil && r.Usage >= 0.8:
		r.Meter = ui.MeterWarn
	case budget == nil:
		r.Meter = ui.MeterNeutral
	}
	return r
}

// spendSettings is Settings > Spend.
func (a *App) spendSettings(cx *core.Scope) ui.SettingsCategory {
	return ui.SettingsCategory{ID: "spend", Title: "Spend", Icon: lucide.Wallet,
		Description: "Spend goes to whoever asked for the work. Past a limit, Pi takes no new messages there, a run that crosses it stops, and subagents' reports wait until it is raised.",
		Groups: []ui.SettingsGroup{{ID: "spend",
			Items: []ui.SettingsItem{{ID: "spend", Title: "What Pi spent", Keywords: []string{"spend", "budget", "limit", "cost", "money", "dollars", "people", "sessions"},
				Content: a.spendView(cx)}}}}}
}

// spendView is what Pi spent: the total, then each person and each
// session, with their limits.
func (a *App) spendView(cx *core.Scope) core.Node {
	return derive(a, cx, a.spendLookOf, func(cx *core.Scope, look spendLook) core.Node {
		if look.Need {
			// After the frame: a read changes the state this view reads.
			a.post(a.loadSpend)
		}
		switch look.State {
		case "loading":
			return core.View{TestID: "spend", Children: []core.Node{loading()}}
		case "failed":
			return core.View{TestID: "spend", Children: []core.Node{failed("Reading what Pi spent", look.Err, a.on(a.loadSpend))}}
		}
		var head core.Node = core.Text{Content: "What Pi spent for you and your sessions.", Style: ui.TypeLabel}
		if look.Total != "" {
			head = core.Text{Content: "Pi spent " + look.Total + " on this server so far.", Style: ui.TypeLabel, TestID: "spend-total"}
		}
		children := []core.Node{row(
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{head}},
			ui.IconButton{Icon: lucide.RefreshCw, Label: "Read the spend again", TestID: "spend-refresh",
				Disabled: follow(a, func() bool { return a.prefs.spend.reading != nil && a.prefs.spend.reading == a.link.client }),
				OnPress:  a.on(a.loadSpend)},
		)}
		group := func(heading string, rows []spendRow, none string) {
			children = append(children, core.Text{Content: heading, Style: ui.TypeLabel, Role: core.RoleHeader})
			if len(rows) == 0 {
				children = append(children, muted(cx, none))
			}
			for _, r := range rows {
				children = append(children, a.spendRowView(cx, r, look))
			}
		}
		group("People", look.People, "No one has spent anything yet.")
		group("Sessions", look.Sessions, "No sessions yet.")
		return core.View{TestID: "spend", Style: core.Style{Gap: workspaceui.SpaceS, Padding: core.Symmetric(workspaceui.SpaceS, 0)}, Children: children}
	})
}

// spendRowView is a row of Spend: its name (a session's opens it), its
// meter, its spend and its limit, which the owner changes in place.
func (a *App) spendRowView(cx *core.Scope, r spendRow, look spendLook) core.Node {
	name := oneLine(r.Title, ui.TypeBody)
	if r.Session != 0 {
		id := r.Session
		name = ui.Link{Text: r.Title, Label: "Open " + r.Title, TestID: "spend-open-" + r.Key,
			OnPress: a.on(func() {
				a.closeSettings()
				a.open(id)
			})}
	}
	line := []core.Node{
		core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{name}},
		core.View{Label: "Spent of the limit", Role: core.RoleProgressBar, Style: core.Style{Width: core.Pt(spendMeterWidth), FlexShrink: 0},
			Children: []core.Node{ui.Meter{Value: func() float64 { return r.Usage }, Variant: r.Meter}}},
		core.Text{Content: r.Spent, Style: ui.TypeCode.Merge(core.Style{Width: core.Pt(spendAmountWidth), FlexShrink: 0, TextAlign: core.TextAlignEnd}),
			TestID: "spend-spent-" + r.Key},
	}
	if look.Editing != r.Key {
		// The limits and their Change line up down the rows.
		line = append(line, core.View{Style: core.Style{Width: core.Pt(spendLimitWidth), FlexShrink: 0}, Children: []core.Node{
			core.Text{Content: r.Limit, Style: ui.TypeCaption, StyleFunc: ui.Colored(ui.ColorsOf(cx).Muted), TestID: "spend-limit-" + r.Key}}})
		if look.Owner {
			var change core.Node
			if r.Editable {
				budget := (*float64)(nil)
				if r.HasBudget {
					b := r.Budget
					budget = &b
				}
				change = ui.Button{Text: "Change", Label: "Change the limit of " + r.Title, Variant: ui.ButtonGhost, Size: ui.SizeSmall,
					TestID: "spend-change-" + r.Key, Disabled: func() bool { return look.Saving },
					OnPress: a.on(func() { a.editBudget(r.Key, budget) })}
			}
			line = append(line, core.View{Style: core.Style{Width: core.Pt(spendChangeWidth), FlexShrink: 0, AlignItems: core.AlignEnd}, Children: []core.Node{change}})
		}
		return row(line...)
	}
	// Esc lets go of the limit, not of Settings: the newest binding wins.
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, a.on(a.cancelBudget))
	draft := a.prefs.spend.draft
	valid := func() bool { _, ok := parseBudget(draft.Get()); return ok }
	key := r.Key
	line = append(line,
		core.Text{Content: "$", Style: ui.TypeBody},
		ui.Input{Label: "Limit in dollars", TestID: "spend-field", Placeholder: "5.00", KeyboardType: core.KeyboardDecimal, AutoFocus: true,
			Value: draft.Get, OnChange: draft.Set, Disabled: func() bool { return look.Saving }, Style: core.Style{Width: core.Pt(spendFieldWidth)},
			OnSubmit: func(string) { a.submitBudget(key); a.changed() }},
		ui.Button{Text: "Set", Label: "Set the limit", Variant: ui.ButtonPrimary, Size: ui.SizeSmall,
			Disabled: func() bool { return look.Saving || !valid() }, OnPress: a.on(func() { a.submitBudget(key) })})
	if r.HasBudget {
		line = append(line, ui.Button{Text: "No limit", Label: "Remove the limit", Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
			Disabled: func() bool { return look.Saving }, OnPress: a.on(func() { a.saveBudget(key, nil) })})
	}
	line = append(line, ui.IconButton{Icon: lucide.X, Label: "Cancel", Disabled: func() bool { return look.Saving }, OnPress: a.on(a.cancelBudget)})
	colors := ui.ColorsOf(cx)
	notes := []core.Node{row(line...),
		core.Show{When: func() bool { return strings.TrimSpace(draft.Get()) != "" && !valid() }, Then: func(*core.Scope) core.Node {
			return core.Text{Content: "An amount in dollars, more than $0 and at most $1,000,000.", Style: ui.TypeCaption,
				StyleFunc: ui.Colored(colors.Danger), TestID: "spend-invalid"}
		}}}
	if look.EditErr != "" {
		notes = append(notes, core.Text{Content: look.EditErr, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Danger), TestID: "spend-error"})
	}
	return core.View{Style: core.Style{Gap: workspaceui.SpaceXS}, Children: notes}
}
