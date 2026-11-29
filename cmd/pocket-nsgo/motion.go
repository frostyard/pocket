package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// The content geometry of In motion, the Shift board and Numbers.
const (
	motionWidth  core.Points = 980 // a page's reading width
	rowAvatar    core.Points = 24
	boardAvatar  core.Points = 28
	headIcon     core.Points = 16
	bigSpinner   core.Points = 16
	smallSpinner core.Points = 12
	toneEdge     core.Points = 4 // a board row's state, on its leading edge
	hairline     core.Points = 1
	chartHeight  core.Points = 140
	chartAxis    core.Points = 40
	chartGap     core.Points = 3
	chartLeast   core.Points = 2 // a day with none still shows
	numberColumn core.Points = 90
	cycleColumn  core.Points = 80
	meterWidth   core.Points = 200
	costColumn   core.Points = 120
	tokenColumn  core.Points = 170
)

func motionGroup(t *pocket.DeskThread) string {
	if dueWatch(t) {
		return "need"
	}
	g := t.Group()
	if g == "working" && t.Next == "odrade" {
		return "odrade"
	}
	return g
}

// motionPage is a place's scrolling page, at most motionWidth wide.
func motionPage(children ...core.Node) core.Node {
	return ui.ScrollView{Style: ui.FillRest, Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(motionWidth), AlignSelf: core.AlignCenter,
			Padding: core.All(workspaceui.SpaceXL), Gap: workspaceui.SpaceM}, Children: children},
	}}
}

// motionHeader is a page's first line: what it counts, and its actions.
// The shell's bar names the place.
func motionHeader(cx *core.Scope, line func() string, actions ...core.Node) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, Wrap: core.Wrap}, Children: append([]core.Node{
		core.Text{ContentFunc: line, Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(ui.ColorsOf(cx).Muted)},
	}, actions...)}
}

// busySpinner shows while busy says so.
func (a *App) busySpinner(busy func() bool, label string) core.Node {
	return core.Show{When: follow(a, busy), Then: func(*core.Scope) core.Node { return ui.Spinner{Size: bigSpinner, Label: label} }}
}

// loadOnce runs load on the next turn of the UI thread when need says
// so, as a place first draws: a read never starts while a view builds.
func (a *App) loadOnce(need func() bool, load func()) {
	a.post(func() {
		if need() {
			load()
		}
	})
}

// motionSection is a group's head: its icon, title and count.
func motionSection(cx *core.Scope, icon func() *core.SVG, heading, aside string) core.Node {
	colors := ui.ColorsOf(cx)
	var children []core.Node
	if icon != nil {
		children = append(children, ui.Icon(icon, headIcon, colors.Muted))
	}
	children = append(children, core.Text{Content: heading, Style: ui.TypeLabel, Role: core.RoleHeader})
	if aside != "" {
		children = append(children, muted(cx, aside))
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, Margin: core.Edges{Top: workspaceui.SpaceS}}, Children: children}
}

// motionList frames rows in one bordered list, a hairline between them.
func motionList(cx *core.Scope, rows []core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	children := make([]core.Node, 0, 2*len(rows))
	for i, r := range rows {
		if i > 0 {
			children = append(children, core.View{Style: core.Style{Height: core.Pt(hairline)}, StyleFunc: ui.Filled(colors.Border)})
		}
		children = append(children, r)
	}
	return core.View{Style: core.Style{BorderWidth: hairline, CornerRadius: ui.RadiusCard, Overflow: core.Hidden, Padding: core.All(workspaceui.SpaceXS)},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Raised(), BorderColor: colors.Border()} }, Children: children}
}

// motionFold is a card that folds: its head always, its content built
// only while open.
func motionFold(cx *core.Scope, testID string, icon func() *core.SVG, heading, subtitle string, open func() bool, set func(bool), content func(*core.Scope) core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return workspaceui.Card{Children: []core.Node{ui.Collapsible{Open: open, OnOpenChange: set, Variant: ui.CollapsibleArrowLeft, Text: heading, TestID: testID,
		Trigger: []core.Node{
			ui.Icon(icon, headIcon, colors.Muted),
			core.View{Style: core.Style{Gap: workspaceui.SpaceXS}, Children: []core.Node{
				core.Text{Content: heading, Style: ui.TypeLabel},
				muted(cx, subtitle),
			}},
		},
		Content: core.Dynamic(content)}}}
}

// motionLine is text cut to one line, as wide as it may grow.
func motionLine(cx *core.Scope, text string, style core.Style, dim bool) core.Node {
	t := core.Text{Content: text, MaxLines: 1, Style: style.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)})}
	if dim {
		t.StyleFunc = ui.Colored(ui.ColorsOf(cx).Muted)
	}
	return t
}

// githubWarnings are the warning lines of the Desk's last GitHub read, as
// the web page says them: a failed read, the parts it cut short, and the
// PR links no read gave facts for.
func githubWarnings(g *pocket.GitHubView) []string {
	if g == nil {
		return nil
	}
	var out []string
	if !g.OK {
		line := "GitHub: read failed"
		if g.At != 0 {
			line += " at " + clock(g.At.Time())
		}
		out = append(out, line+": "+firstNonEmpty(g.Error, "unknown error"))
	}
	if len(g.Incomplete) > 0 {
		out = append(out, "GitHub read incomplete: "+strings.Join(g.Incomplete, ", "))
	}
	if line := unreadText(g.Unread); line != "" {
		out = append(out, line)
	}
	return out
}

// unreadText is the PR links no GitHub read gave facts for in more than
// 30 minutes, in a line: "Unread: T12 (frostyard/x#5, 6 h), …", at most
// 10, then how many more; empty with none.
func unreadText(unread []pocket.UnreadLink) string {
	if len(unread) == 0 {
		return ""
	}
	var shown []string
	for i, u := range unread {
		if i == 10 {
			break
		}
		shown = append(shown, fmt.Sprintf("%s (%s, %s)", u.Thread, u.Ref, spanWords(u.Age)))
	}
	line := "Unread: " + strings.Join(shown, ", ")
	if more := len(unread) - 10; more > 0 {
		line += fmt.Sprintf(", and %d more", more)
	}
	return line
}

// threadGitHubLines are what the Desk's GitHub read says of thread t: a
// failed or incomplete read, its refs GitHub lacks, and its PR links no
// read gave facts for.
func threadGitHubLines(g *pocket.GitHubView, t *pocket.DeskThread) []string {
	if g == nil {
		return nil
	}
	var out []string
	if !g.OK {
		out = append(out, "The last read failed: "+firstNonEmpty(g.Error, "unknown error"))
	}
	if len(g.Incomplete) > 0 {
		out = append(out, "The last read is incomplete: "+strings.Join(g.Incomplete, ", "))
	}
	for _, ref := range g.Missing {
		if slices.ContainsFunc(t.PRs, func(pr pocket.DeskPR) bool { return strings.EqualFold(pr.Ref, ref) }) {
			out = append(out, "GitHub lacks "+ref)
		}
	}
	for _, u := range g.Unread {
		if u.Thread == t.ID {
			out = append(out, fmt.Sprintf("Unread for %s: %s", spanWords(u.Age), u.Ref))
		}
	}
	return out
}

// spanWords says a span of milliseconds as the Desk does: 45 min, 6 h,
// 3 d.
func spanWords(ms int64) string {
	minutes := max(0, ms/60000)
	if minutes < 60 {
		return fmt.Sprintf("%d min", minutes)
	}
	if hours := minutes / 60; hours < 48 {
		return fmt.Sprintf("%d h", hours)
	}
	return fmt.Sprintf("%d d", minutes/60/24)
}

func closedAt(t *pocket.DeskThread) pocket.Millis {
	if t.Closed != nil {
		return t.Closed.At
	}
	return t.LastEventAt
}

// ago says how long ago t was, shortly.
func ago(now, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// boardView is what the shift board shows, a plain value: its rows by
// id, each drawn from the board as it is now (boardRow).
type boardView struct {
	Has        bool
	Err        string
	Supervisor boardChoices
	Tiles      []numberTile
	Groups     []boardGroup
	Done       []int
}

// boardGroup is a group of the board's rows, in their order.
type boardGroup struct {
	Title string
	IDs   []int
}

// boardPicked are the rows picked to launch.
func (a *App) boardPicked() []pocket.BoardRow {
	var picked []pocket.BoardRow
	if b := a.desk.board; b != nil {
		for _, r := range b.Rows {
			if r.State == "picked" {
				picked = append(picked, r)
			}
		}
	}
	return picked
}

// boardPane is the shift board: rows of unattended work the agents
// propose, the person picks, and code launches as they fit.
func (a *App) boardPane(cx *core.Scope) core.Node {
	a.loadOnce(func() bool { return !a.desk.boardLoaded && a.desk.board == nil && !a.desk.boardLoading }, a.loadBoard)
	busy := func() bool { return a.desk.boardLoading || a.desk.boardBusy }
	head := motionHeader(cx, a.textOf(func() string {
		if b := a.desk.board; b != nil && b.Limits != nil {
			return b.Limits.Line
		}
		return ""
	}),
		a.busySpinner(busy, "Working on the board"),
		ui.Button{Text: "Refresh board", Variant: ui.ButtonSecondary, Disabled: follow(a, busy), OnPress: a.on(a.loadBoard)},
		ui.Button{TextFunc: a.textOf(func() string {
			if n := len(a.boardPicked()); n > 0 {
				return fmt.Sprintf("Launch %d", n)
			}
			return "Launch picks"
		}), Variant: ui.ButtonPrimary, TestID: "board-launch",
			Disabled: follow(a, func() bool { return len(a.boardPicked()) == 0 || busy() }),
			OnPress:  a.on(func() { a.boardOp("launch", nil, a.boardPicked()) })},
	)
	return motionPage(head, derive(a, cx, a.boardView, a.boardBody))
}

// boardView says what the board shows.
func (a *App) boardView() boardView {
	b := a.desk.board
	v := boardView{Err: a.desk.boardErr, Has: b != nil}
	if b == nil {
		return v
	}
	v.Supervisor = a.boardChoices(b)
	if l := b.Limits; l != nil {
		v.Tiles = []numberTile{
			{Label: "Running", Value: fmt.Sprintf("%d of %d", l.Running, l.AtOnce), Note: "at once"},
			{Label: "Desk", Value: fmt.Sprintf("%d of %d", l.Counted, l.Cap), Note: fmt.Sprintf("%d kept free", l.Reserve)},
			{Label: "Rounds today", Value: fmt.Sprintf("%d of %d", l.Rounds, l.RoundsMax)},
		}
	}
	groups := []struct {
		title  string
		states []string
	}{
		{"Running", []string{"launched", "starting"}},
		{"Picked", []string{"picked", "waiting"}},
		{"Proposed", []string{"proposed"}},
		{"Failed", []string{"failed", "unknown"}},
	}
	var done []pocket.BoardRow
	for _, r := range b.Rows {
		if r.State == "dropped" {
			done = append(done, r)
		}
	}
	for _, g := range groups {
		var rows []pocket.BoardRow
		for _, r := range b.Rows {
			if !slices.Contains(g.states, r.State) {
				continue
			}
			if r.State == "launched" && (r.ShiftEnded || r.ThreadState == "closed") {
				if g.title == "Running" {
					done = append(done, r)
				}
				continue
			}
			rows = append(rows, r)
		}
		if len(rows) == 0 {
			continue
		}
		slices.SortFunc(rows, func(x, y pocket.BoardRow) int { return x.Order - y.Order })
		group := boardGroup{Title: g.title}
		for _, r := range rows {
			group.IDs = append(group.IDs, r.ID)
		}
		v.Groups = append(v.Groups, group)
	}
	slices.SortFunc(done, func(x, y pocket.BoardRow) int { return int(y.ChangedAt - x.ChangedAt) })
	for _, r := range done {
		v.Done = append(v.Done, r.ID)
	}
	return v
}

// boardBody draws the board: its supervisor, limits, groups of rows and
// the shifts done.
func (a *App) boardBody(cx *core.Scope, v boardView) core.Node {
	if !v.Has {
		if v.Err != "" {
			return failed("Reading the board", v.Err, a.on(a.loadBoard))
		}
		return column(loading(), muted(cx, "Reading the board…"))
	}
	out := []core.Node{a.boardSupervisor(cx, v.Supervisor)}
	if v.Err != "" {
		out = append(out, failed("The board", v.Err, a.on(a.loadBoard)))
	}
	if len(v.Tiles) > 0 {
		tiles := make([]core.Node, 0, len(v.Tiles))
		for _, t := range v.Tiles {
			tiles = append(tiles, a.statTile(cx, t.Label, t.Value, t.Note, nil))
		}
		out = append(out, core.View{Style: core.Style{Direction: core.Row, Gap: workspaceui.SpaceM}, Children: tiles})
	}
	shown := 0
	for _, g := range v.Groups {
		shown += len(g.IDs)
		out = append(out, motionSection(cx, nil, g.Title, fmt.Sprint(len(g.IDs))))
		for _, id := range g.IDs {
			out = append(out, a.boardRow(cx, id))
		}
	}
	if shown == 0 {
		out = append(out, muted(cx, "No row waits or runs. Agents propose rows; pick the ones to run tonight."))
	}
	if len(v.Done) > 0 {
		done := v.Done
		out = append(out, motionFold(cx, "board-done", lucide.CircleCheck, "Done", plural(len(done), "shift", "shifts"),
			follow(a, func() bool { return a.boardDoneOpen }), func(open bool) { a.boardDoneOpen = open; a.changed() },
			func(cx *core.Scope) core.Node {
				rows := make([]core.Node, 0, len(done))
				for _, id := range done {
					rows = append(rows, a.boardRow(cx, id))
				}
				return column(rows...)
			}))
	}
	return core.View{TestID: "board", Style: core.Style{Gap: workspaceui.SpaceM}, Children: out}
}

// statTile is a number with its label and a note; with an action, a
// press shows its records.
func (a *App) statTile(cx *core.Scope, label, value, note string, action func()) core.Node {
	colors := ui.ColorsOf(cx)
	style := core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: workspaceui.SpaceXS, Padding: core.All(workspaceui.SpaceM),
		CornerRadius: ui.RadiusInset, BorderWidth: hairline}
	children := []core.Node{
		muted(cx, label),
		core.Text{Content: value, MaxLines: 1, Style: ui.TypeHeading},
		muted(cx, firstNonEmpty(note, " ")),
	}
	if action == nil {
		return core.View{TestID: "tile-" + label, Style: style, Children: children,
			StyleFunc: func() core.Style { return core.Style{Background: colors.Raised(), BorderColor: colors.Border()} }}
	}
	return base.Button{Label: "Records for " + label, TestID: "tile-" + label, OnPress: func(core.PressEvent) { action(); a.changed() },
		Style: style, Children: children, StyleFunc: func() core.Style {
			return core.Style{Background: colors.Raised(), BorderColor: colors.Border(), Hover: &core.Style{Background: colors.Hover()}, FocusVisible: ui.FocusRing(cx, -2)}
		}}
}

// boardRowView is what a board row shows, a plain value.
type boardRowView struct {
	Row    pocket.BoardRow
	Found  bool
	Agent  string
	Open   bool
	Thread string
}

// boardRow is a row of the board, drawn from the board as it is now,
// and under it, while open, its details.
func (a *App) boardRow(cx *core.Scope, id int) core.Node {
	return derive(a, cx, func() boardRowView {
		var v boardRowView
		if b := a.desk.board; b != nil {
			for _, r := range b.Rows {
				if r.ID == id {
					v.Row, v.Found = r, true
					break
				}
			}
		}
		if !v.Found {
			return v
		}
		v.Agent = a.agentName(v.Row.Agent)
		v.Open = a.desk.boardOpen[id]
		if v.Row.State == "launched" {
			if th := a.desk.thread(v.Row.Thread); th != nil {
				v.Thread = th.ID
			}
		}
		return v
	}, func(cx *core.Scope, v boardRowView) core.Node {
		if !v.Found {
			return nil
		}
		return a.boardRowCard(cx, v)
	})
}

// boardRowCard draws a board row: who, what, its limits, and the action
// its state allows.
func (a *App) boardRowCard(cx *core.Scope, v boardRowView) core.Node {
	colors := ui.ColorsOf(cx)
	r := v.Row
	tone := workspaceui.Neutral
	switch r.State {
	case "picked", "waiting":
		tone = workspaceui.Accent
	case "launched", "starting":
		tone = workspaceui.Success
	case "failed", "unknown":
		tone = workspaceui.Danger
	}
	edge := toneColor(cx, tone)
	if tone == workspaceui.Neutral {
		edge = colors.Border
	}
	busy := follow(a, func() bool { return a.desk.boardBusy || a.desk.boardLoading })
	facts := []string{v.Agent}
	if r.Repo != "" {
		facts = append(facts, r.Repo)
	}
	facts = append(facts, fmt.Sprintf("max %d", r.Max), "until "+r.Until)
	if r.Worker != "" {
		facts = append(facts, r.Worker)
	}
	if r.Thread != "" {
		facts = append(facts, r.Thread)
	}
	text := []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, MinWidth: core.Pt(0)}, Children: []core.Node{
			core.Text{Content: fmt.Sprintf("#%d", r.ID), Style: ui.TypeCode, StyleFunc: ui.Colored(colors.Muted)},
			motionLine(cx, r.Title, ui.TypeLabel, false),
			pill(r.Kind, workspaceui.Neutral),
		}},
		motionLine(cx, strings.Join(facts, " · "), ui.TypeCaption, true),
	}
	if r.Error != "" {
		text = append(text, core.Text{Content: r.Error, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Danger)})
	} else if r.Note != "" {
		text = append(text, muted(cx, r.Note))
	}
	if line := heldLine(r); line != "" {
		text = append(text, toned(cx, line, workspaceui.Warning))
	}
	id := r.ID
	row := r
	actions := []core.Node{ui.Button{Text: "Details", Variant: ui.ButtonSecondary, TestID: fmt.Sprint("board-details-", id), OnPress: a.on(func() {
		if a.desk.boardOpen == nil {
			a.desk.boardOpen = map[int]bool{}
		}
		a.desk.boardOpen[id] = !a.desk.boardOpen[id]
	})}}
	switch r.State {
	case "proposed":
		actions = append(actions, ui.Button{Text: "Pick", Variant: ui.ButtonSecondary, Disabled: busy, OnPress: a.on(func() { a.boardOp("pick", &row, nil) })})
	case "picked":
		actions = append(actions, ui.Button{Text: "Unpick", Variant: ui.ButtonSecondary, Disabled: busy, OnPress: a.on(func() { a.boardOp("unpick", &row, nil) })})
	case "launched":
		if th := v.Thread; th != "" {
			actions = append(actions, button("Thread", a.on(func() {
				a.goPlace("x:motion")
				a.threadSel = th
			})))
		}
	}
	card := core.View{TestID: fmt.Sprint("board-row-", id), Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceM,
		Padding: core.Symmetric(workspaceui.SpaceM, workspaceui.SpaceL), CornerRadius: ui.RadiusInset,
		Borders: core.Edges{Top: hairline, Right: hairline, Bottom: hairline, Left: toneEdge}},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Raised(), BorderColor: colors.Border(), BorderColors: core.EdgeColors{Left: edge()}}
		},
		Children: append([]core.Node{
			a.agentAvatar(cx, r.Agent, boardAvatar),
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: workspaceui.SpaceXS}, Children: text},
		}, actions...)}
	if !v.Open {
		return card
	}
	return column(card, a.boardRowDetails(cx, r))
}

// numberTile is a tile of a number, a plain value; Metric names the
// records a press shows, empty for none.
type numberTile struct {
	Label, Value, Note, Metric string
}

// dailyDay is a day's closures.
type dailyDay struct {
	Day       string
	Successes int
}

// dailyDays are the dashboard's days.
func dailyDays(d *pocket.Dashboard) []dailyDay {
	days := make([]dailyDay, 0, len(d.Daily))
	for _, day := range d.Daily {
		days = append(days, dailyDay{Day: day.Day, Successes: day.Successes})
	}
	return days
}

// numberProject is a repository's row of the numbers.
type numberProject struct {
	Repo, Closed, Merged, Cycle string
}

// numbersView is what Numbers shows, a plain value.
type numbersView struct {
	Has, Loading bool
	Err          string
	Meter        []meterRow
	HasMeter     bool
	Agents       agentCostView
	HasAgents    bool
	Filters      numberFilterView
	Coverage     numberCoverage
	Tiles        []numberTile
	Daily        []dailyDay
	Projects     []numberProject
}

// numbersPane is the Desk's dashboard: how the team delivers.
func (a *App) numbersPane(cx *core.Scope) core.Node {
	a.loadOnce(func() bool { return a.desk.dash == nil && !a.desk.dashLoading }, func() { a.loadDashboard(30) })
	head := motionHeader(cx, a.textOf(func() string {
		if d := a.desk.dash; d != nil {
			return fmt.Sprintf("%s to %s · as of %s", d.Range.From, d.Range.To, clock(d.AsOf.Time()))
		}
		return "Desk-tracked work, by UTC day"
	}),
		a.busySpinner(func() bool { return a.desk.dashLoading }, "Counting"),
		ui.Tabs[int]{Label: "Range", TestID: "numbers-days", Options: []ui.Option[int]{{Value: 7, Label: "7 days"}, {Value: 30, Label: "30 days"}, {Value: 90, Label: "90 days"}},
			Value: follow(a, func() int { return a.desk.dashDays }),
			OnChange: func(days int) {
				a.desk.records = nil
				a.loadDashboard(days)
				a.changed()
			}},
	)
	return motionPage(head, derive(a, cx, a.numbersView, a.numbersBody))
}

// numbersView says what Numbers shows.
func (a *App) numbersView() numbersView {
	d := a.desk.dash
	v := numbersView{Err: a.desk.dashErr, Has: d != nil, Loading: a.desk.dashLoading}
	if d == nil {
		return v
	}
	if d.Meter != nil {
		v.HasMeter, v.Meter = true, meterRows(d.Meter)
	}
	if d.Agents != nil {
		v.HasAgents, v.Agents = true, agentCostView{Rows: agentCostRows(d.Agents), Partial: d.Agents.Partial, Pending: d.Agents.Pending}
	}
	v.Filters = a.numberFilterView(d)
	v.Coverage = numberCoverageOf(d)
	m := d.Totals
	rate := "—"
	if m.Completion.Rate != nil {
		rate = fmt.Sprintf("%.1f%%", *m.Completion.Rate*100)
	}
	week := ""
	if m.Velocity.PerWeek != nil {
		week = fmt.Sprintf("%.0f a week", *m.Velocity.PerWeek)
	}
	cycle := "—"
	if m.CycleTime.MedianMs != nil {
		cycle = span(time.Duration(*m.CycleTime.MedianMs) * time.Millisecond)
	}
	cost := "—"
	if m.Usage.Cost != nil {
		cost = fmt.Sprintf("$%.2f", *m.Usage.Cost)
	}
	tokens := "—"
	if m.Usage.TotalTokens != nil {
		tokens = humanTokens(*m.Usage.TotalTokens)
	}
	solve := "—"
	if m.TimeToSolve.MedianMs != nil {
		solve = span(time.Duration(*m.TimeToSolve.MedianMs) * time.Millisecond)
	}
	v.Tiles = []numberTile{
		{"Completion", rate, fmt.Sprintf("%d of %d closures", m.Completion.Success, m.Completion.Denominator), "Completion"},
		{"Closed well", fmt.Sprint(m.Velocity.Successes), week, "Closed well"},
		{"Cycle time", cycle, "median, start to close", "Cycle time"},
		{"In motion now", fmt.Sprint(m.Workload.Total), fmt.Sprintf("%d open · %d parked", m.Workload.Open, m.Workload.Parked), "In motion now"},
		{"PRs merged", fmt.Sprint(m.PRs.Merged), fmt.Sprintf("%d opened · %d open now", m.PRs.Created, m.PRs.OpenNow), "PRs merged"},
		{"Model cost", cost, m.Usage.State, ""},
		{"Tokens", tokens, plural(m.Usage.Sessions, "session", "sessions"), ""},
		{"Time to solve", solve, plural(m.TimeToSolve.Count, "issue", "issues"), ""},
	}
	v.Daily = dailyDays(d)
	projects := slices.Clone(d.Rows.Projects)
	slices.SortFunc(projects, func(x, y pocket.ProjectRow) int {
		return y.Metrics.Velocity.Successes - x.Metrics.Velocity.Successes
	})
	for _, p := range projects {
		cyc := "—"
		if p.Metrics.CycleTime.MedianMs != nil {
			cyc = span(time.Duration(*p.Metrics.CycleTime.MedianMs) * time.Millisecond)
		}
		v.Projects = append(v.Projects, numberProject{Repo: p.Repo, Closed: fmt.Sprintf("%d closed", p.Metrics.Velocity.Successes),
			Merged: fmt.Sprintf("%d merged", p.Metrics.PRs.Merged), Cycle: cyc})
	}
	return v
}

// numbersBody draws Numbers: the cards, the filters, the tiles, the days
// and the repositories.
func (a *App) numbersBody(cx *core.Scope, v numbersView) core.Node {
	var out []core.Node
	if v.Err != "" {
		out = append(out, failed("Numbers", v.Err+". Showing the last successful result.", a.on(func() { a.loadDashboard(a.desk.dashDays) })))
	}
	if !v.Has {
		if v.Loading || v.Err == "" {
			out = append(out, loading(), muted(cx, "Counting…"))
		}
		return column(out...)
	}
	if v.HasMeter {
		out = append(out, a.meterCard(cx, v.Meter))
	}
	if v.HasAgents {
		out = append(out, a.agentCostCard(cx, v.Agents))
	}
	out = append(out, numberCoverageWarnings(v.Coverage), a.numberFilters(cx, v.Filters), a.numberCoverageFold(cx, v.Coverage))
	var tileRows []core.Node
	for i := 0; i < len(v.Tiles); i += 4 {
		var tiles []core.Node
		for _, t := range v.Tiles[i:min(i+4, len(v.Tiles))] {
			var action func()
			if metric := t.Metric; metric != "" {
				action = func() { a.openNumberRecords(a.desk.dashShown, metric) }
			}
			tiles = append(tiles, a.statTile(cx, t.Label, t.Value, t.Note, action))
		}
		tileRows = append(tileRows, core.View{Style: core.Style{Direction: core.Row, Gap: workspaceui.SpaceM}, Children: tiles})
	}
	out = append(out, core.View{TestID: "numbers-tiles", Style: core.Style{Gap: workspaceui.SpaceM}, Children: tileRows})
	if len(v.Daily) > 0 {
		out = append(out, stack(motionSection(cx, nil, "Closed well, by day", ""), a.dailyBars(cx, v.Daily)))
	}
	if len(v.Projects) > 0 {
		dim := ui.Colored(ui.ColorsOf(cx).Muted)
		rows := make([]core.Node, 0, len(v.Projects))
		for _, p := range v.Projects {
			repo := p.Repo
			rows = append(rows, base.Button{Label: "Records for " + repo, TestID: "repo-" + repo,
				OnPress: func(core.PressEvent) {
					query := a.desk.dashShown
					query.Owner = ""
					query.Repo = repo
					a.openNumberRecords(query, "All records")
					a.changed()
				},
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceM, Padding: core.Symmetric(workspaceui.SpaceS, workspaceui.SpaceM)},
				StyleFunc: workspaceui.SoftRows(cx),
				Children: []core.Node{
					core.Text{Content: repo, MaxLines: 1, Style: ui.TypeCode.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)})},
					core.Text{Content: p.Closed, Style: ui.TypeCaption.Merge(core.Style{Width: core.Pt(numberColumn)}), StyleFunc: dim},
					core.Text{Content: p.Merged, Style: ui.TypeCaption.Merge(core.Style{Width: core.Pt(numberColumn)}), StyleFunc: dim},
					core.Text{Content: p.Cycle, Style: ui.TypeCaption.Merge(core.Style{Width: core.Pt(cycleColumn)}), StyleFunc: dim},
				}})
		}
		out = append(out, stack(motionSection(cx, nil, "By repository", fmt.Sprint(len(v.Projects))), motionList(cx, rows)))
	}
	return core.View{TestID: "numbers", Style: core.Style{Gap: workspaceui.SpaceL}, Children: out}
}

func humanTokens(n float64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.1fB", n/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%.1fM", n/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%.0fk", n/1e3)
	}
	return fmt.Sprintf("%.0f", n)
}

// dailyBars draws the closures of each day as bars, on a count axis of
// whole numbers; the day under the pointer, or else the one the keyboard
// focuses, says its count under them.
func (a *App) dailyBars(cx *core.Scope, days []dailyDay) core.Node {
	if len(days) == 0 {
		return nil
	}
	colors := ui.ColorsOf(cx)
	most, total := 2, 0
	for _, day := range days {
		most = max(most, day.Successes)
		total += day.Successes
	}
	// Use integer ticks, including for an empty or single-closure range.
	most += most % 2
	readout := fmt.Sprintf("%d closed well across %d days", total, len(days))
	hovered, focused := core.NewSignal(cx, ""), core.NewSignal(cx, "")
	// A tick's line is centred on its height of the axis.
	half := ui.TypeCaption.LineHeight / 2
	var ticks []core.Node
	for i, count := range []int{most, most / 2, 0} {
		ticks = append(ticks, core.Text{Content: fmt.Sprint(count), TestID: fmt.Sprint("tick-", i),
			Style:     ui.TypeCaption.Merge(core.Style{Position: core.Absolute, Right: core.Pt(0), Top: core.Pct(float32(i) * 50), Margin: core.Edges{Top: -half}}),
			StyleFunc: ui.Colored(colors.Muted)})
	}
	bars := make([]core.Node, 0, len(days))
	for _, day := range days {
		h := core.Points(float32(day.Successes) / float32(most) * float32(chartHeight))
		label := fmt.Sprintf("%s: %d closed well", day.Day, day.Successes)
		bars = append(bars, core.View{Label: label, TestID: "day-" + day.Day, Tooltip: core.Text{Content: label, Style: ui.TypeCaption},
			Focusable: func() bool { return true },
			OnFocus:   func() { focused.Set(label) },
			OnBlur: func() {
				if focused.GetUntracked() == label {
					focused.Set("")
				}
			},
			OnMouseEnter: func(core.MouseEvent) { hovered.Set(label) },
			OnMouseLeave: func(core.MouseEvent) {
				if hovered.GetUntracked() == label {
					hovered.Set("")
				}
			},
			Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Height: core.Pt(max(h, chartLeast)), CornerRadius: ui.RadiusSmall},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Accent(), FocusVisible: ui.FocusRing(cx, 1)}
			}})
	}
	return core.View{TestID: "daily-bars", Style: core.Style{Gap: workspaceui.SpaceXS, Padding: core.All(workspaceui.SpaceL), CornerRadius: ui.RadiusInset, BorderWidth: hairline},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Raised(), BorderColor: colors.Border()} },
		Children: []core.Node{
			muted(cx, "Threads closed well"),
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: workspaceui.SpaceS, Margin: core.Edges{Top: half}}, Children: []core.Node{
				core.View{Style: core.Style{Width: core.Pt(chartAxis), Height: core.Pt(chartHeight), FlexShrink: 0}, Children: ticks},
				core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: workspaceui.SpaceXS}, Children: []core.Node{
					core.View{TestID: "daily-plot", Style: core.Style{Direction: core.Row, Height: core.Pt(chartHeight), Gap: chartGap, AlignItems: core.AlignEnd}, Children: bars},
					core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{
						muted(cx, days[0].Day), ui.Spacer{}, muted(cx, days[len(days)-1].Day),
					}},
				}},
			}},
			core.Text{TestID: "daily-readout", ContentFunc: func() string { return firstNonEmpty(hovered.Get(), focused.Get(), readout) },
				Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
		}}
}

// span says a long duration roughly: "54 min", "3.2 h", "2.5 days".
func span(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%.0f s", d.Seconds())
	case d < time.Hour:
		return fmt.Sprintf("%.0f min", d.Minutes())
	case d < 48*time.Hour:
		return fmt.Sprintf("%.1f h", d.Hours())
	}
	return fmt.Sprintf("%.1f days", d.Hours()/24)
}
