package main

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// In motion is every piece of work under way, in one list a person reads
// down: the Desk's threads in lanes by who moves them next, what waits on
// the person first; then the runs at work that no thread holds; then the
// threads closed this week, folded. Each row keeps its parts in columns
// (state, id, what and what it does now, who, when), so a glance down the
// list reads them. Above the list, what the Desk counts, and a filter by
// words and by lane; below it, the tasks running now and the Desk's other
// lists. J and K choose a thread, Return opens it, / filters.

// motionLane is a lane of the list: its title, the short name of its
// filter, its icon and its tone.
type motionLane struct {
	id, title, short string
	icon             func() *core.SVG
	tone             workspaceui.Tone
}

// motionLanes are the threads' lanes, in the list's order.
var motionLanes = []motionLane{
	{"need", "Waiting on you", "You", lucide.Hand, workspaceui.Warning},
	{"found", "Found work", "Found", lucide.Lightbulb, workspaceui.Accent},
	{"stale", "Gone quiet", "Quiet", lucide.Hourglass, workspaceui.Warning},
	{"working", "Agents at work", "Agents", lucide.Bot, workspaceui.Accent},
	{"odrade", "With the supervisor", "Supervisor", lucide.ClipboardList, workspaceui.Accent},
	{"review", "In review", "Review", lucide.Eye, workspaceui.Success},
	{"plans", "Plans", "Plans", lucide.ListTodo, workspaceui.Neutral},
	{"watching", "Watching", "Watching", lucide.AlarmClock, workspaceui.Neutral},
	{"parked", "Parked", "Parked", lucide.Pin, workspaceui.Neutral},
}

// The lanes after the threads'.
var (
	runsLane   = motionLane{"runs", "Runs at work", "Runs", lucide.Sparkles, workspaceui.Accent}
	closedLane = motionLane{"closed", "Closed this week", "Closed", lucide.CircleCheck, workspaceui.Neutral}
)

// laneOf is the lane of id; the zero lane for none.
func laneOf(id string) motionLane {
	for _, l := range append(motionLanes, runsLane, closedLane) {
		if l.id == id {
			return l
		}
	}
	return motionLane{}
}

// The geometry of the list's columns.
const (
	stateColumn  core.Points = 16 // a row's state: a spinner or a dot
	stateDot     core.Points = 8
	idColumn     core.Points = 56
	agoColumn    core.Points = 40
	filterWidth  core.Points = 280
	laneHeadIcon core.Points = 14
)

// motionThread is a thread's row as the list shows it, a plain value.
type motionThread struct {
	ID, Title, Now, Ago, Repo string
	Agents                    []string
	Fresh, Due, Busy          bool
	Tone                      workspaceui.Tone
	PRs                       []motionPR
}

// motionPR is an open or ready PR's mark on a thread's row.
type motionPR struct {
	Ref  string
	Tone workspaceui.Tone
}

// motionThreadOf says what thread th's row shows, in a lane of tone.
func (a *App) motionThreadOf(th *pocket.DeskThread, tone workspaceui.Tone) motionThread {
	row := motionThread{ID: th.ID, Title: th.Title, Agents: th.Agents, Due: dueWatch(th), Repo: th.Repo, Tone: tone,
		Fresh: a.desk.seenReady && th.LastEventAt > a.desk.seenBefore, Ago: ago(a.serverNow(), th.LastEventAt.Time())}
	for _, pr := range th.PRs {
		if pr.State == "OPEN" || pr.Ready {
			tone := workspaceui.Accent
			if pr.Ready || pr.Next == "brian" {
				tone = workspaceui.Success
			}
			row.PRs = append(row.PRs, motionPR{Ref: pr.Ref, Tone: tone})
		}
	}
	now := ""
	if s := a.sessionForThread(th); s != nil {
		now = a.lastStep(s.ID)
		row.Busy = a.stateOf(s) == stateWorking
	}
	switch {
	case now != "":
		row.Now = truncate(now, 140)
	case th.Watch != nil:
		row.Now = "checks " + th.Watch.CheckOn + ": " + th.Watch.Check
	case len(th.Open) > 0:
		row.Now = th.Open[0]
	default:
		row.Now = th.Repo
	}
	return row
}

// motionRun is a session at work that no thread holds.
type motionRun struct {
	ID                int
	Title, Agent, Now string
	Subagents         int
}

// motionLaneRows is a lane and its rows, newest first.
type motionLaneRows struct {
	ID      string
	Threads []motionThread
	Runs    []motionRun
}

// motionChip is a lane's filter: its short name and what it counts.
type motionChip struct {
	ID, Text, Label string
	Count           int
	Tone            workspaceui.Tone
}

// motionView is what the list shows, a plain value.
type motionView struct {
	Lanes  []motionLaneRows
	Closed []motionThread
	Chips  []motionChip
	// Lane is the lane the filter keeps, "" for all; Total what all lanes
	// count, closed threads aside.
	Lane  string
	Total int
	Query string
	// Nothing says nothing is in motion at all: no Desk and no run.
	Nothing bool
}

// matches reports whether every word of q is in one of the row's texts.
func matches(q string, texts ...string) bool {
	if q == "" {
		return true
	}
	all := strings.ToLower(strings.Join(texts, " "))
	for _, word := range strings.Fields(q) {
		if !strings.Contains(all, word) {
			return false
		}
	}
	return true
}

// threadMatches reports whether a thread's row matches q, by its id,
// title, repository, agents, PRs or what it does now.
func (a *App) threadMatches(q string, t motionThread) bool {
	texts := []string{t.ID, t.Title, t.Repo, t.Now}
	for _, ag := range t.Agents {
		texts = append(texts, ag, a.agentName(ag))
	}
	for _, pr := range t.PRs {
		texts = append(texts, pr.Ref)
	}
	return matches(q, texts...)
}

// motionData is the list as the state and the filter say.
func (a *App) motionData() motionView {
	v := motionView{Query: strings.TrimSpace(a.motionFilter)}
	q := strings.ToLower(v.Query)
	var lanes []motionLaneRows
	claimed := map[int]bool{}
	var closed []*pocket.DeskThread
	if d := a.desk.view; d != nil {
		byLane := map[string][]*pocket.DeskThread{}
		for i := range d.Threads {
			th := &d.Threads[i]
			if th.Group() == "closed" {
				closed = append(closed, th)
				continue
			}
			lane := motionGroup(th)
			if !slices.ContainsFunc(motionLanes, func(l motionLane) bool { return l.id == lane }) {
				continue
			}
			if s := a.sessionForThread(th); s != nil {
				claimed[s.ID] = true
			}
			byLane[lane] = append(byLane[lane], th)
		}
		for _, l := range motionLanes {
			threads := byLane[l.id]
			slices.SortFunc(threads, func(x, y *pocket.DeskThread) int { return int(y.LastEventAt - x.LastEventAt) })
			rows := motionLaneRows{ID: l.id}
			for _, th := range threads {
				if row := a.motionThreadOf(th, l.tone); a.threadMatches(q, row) {
					rows.Threads = append(rows.Threads, row)
				}
			}
			if len(rows.Threads) > 0 {
				lanes = append(lanes, rows)
			}
		}
	}
	runs := motionLaneRows{ID: runsLane.id}
	working := 0
	for i := range a.sessions {
		s := &a.sessions[i]
		if a.stateOf(s) != stateWorking || claimed[s.ID] {
			continue
		}
		working++
		run := motionRun{ID: s.ID, Title: s.DisplayTitle(), Now: a.lastStep(s.ID)}
		if run.Now == "" {
			run.Now = a.homePath(s.Cwd)
		}
		run.Now = truncate(run.Now, 140)
		if p := a.agentOf(s); p != nil {
			run.Agent = p.ID
		}
		if s.Subagents != nil {
			run.Subagents = s.Subagents.Working
		}
		if matches(q, run.Title, run.Now, run.Agent, a.agentName(run.Agent)) {
			runs.Runs = append(runs.Runs, run)
		}
	}
	if len(runs.Runs) > 0 {
		lanes = append(lanes, runs)
	}
	v.Nothing = a.desk.view == nil && working == 0 && !a.desk.loading
	for _, l := range lanes {
		lane, n := laneOf(l.ID), len(l.Threads)+len(l.Runs)
		v.Total += n
		v.Chips = append(v.Chips, motionChip{ID: l.ID, Text: fmt.Sprintf("%s %d", lane.short, n), Label: fmt.Sprintf("%s: %d", lane.title, n), Count: n, Tone: lane.tone})
	}
	if slices.ContainsFunc(v.Chips, func(c motionChip) bool { return c.ID == a.motionLane }) {
		v.Lane = a.motionLane
	}
	for _, l := range lanes {
		if v.Lane == "" || l.ID == v.Lane {
			v.Lanes = append(v.Lanes, l)
		}
	}
	if v.Lane == "" {
		slices.SortFunc(closed, func(x, y *pocket.DeskThread) int { return int(closedAt(y) - closedAt(x)) })
		for _, th := range closed {
			if row := a.motionThreadOf(th, closedLane.tone); a.threadMatches(q, row) {
				v.Closed = append(v.Closed, row)
			}
		}
	}
	return v
}

// motionOrder is the threads the list shows, in its order: what J and K
// step through.
func (a *App) motionOrder() []string {
	v := a.motionData()
	var ids []string
	for _, l := range v.Lanes {
		for _, t := range l.Threads {
			ids = append(ids, t.ID)
		}
	}
	if a.closedOpen {
		for _, t := range v.Closed {
			ids = append(ids, t.ID)
		}
	}
	return ids
}

// moveMotion chooses the thread step rows down the list (up for a
// negative step); with none chosen, the first.
func (a *App) moveMotion(step int) {
	ids := a.motionOrder()
	if len(ids) == 0 {
		return
	}
	at := slices.Index(ids, a.threadSel)
	if at < 0 {
		a.threadSel = ids[0]
		return
	}
	a.threadSel = ids[max(0, min(len(ids)-1, at+step))]
}

// moveList steps through the list shown: In motion's threads or the
// Inbox's items.
func (a *App) moveList(step int) {
	if ok, _ := a.inMotion(); ok {
		a.moveMotion(step)
		return
	}
	a.moveInbox(step)
}

// inMotion says whether In motion shows, for its commands.
func (a *App) inMotion() (bool, string) {
	return a.current == 0 && a.selected == "x:motion", "In motion is not shown"
}

// motionStatus is how the Desk's last read went.
type motionStatus struct {
	Err, At      string
	GitHub       []string
	Has, Loading bool
}

// motionCounts is the page's title and the line of what the Desk counts.
type motionCounts struct{ Title, Line string }

func (a *App) motionCounts(v motionView) motionCounts {
	waiting := 0
	for _, l := range v.Lanes {
		if l.ID == "need" {
			waiting = len(l.Threads)
		}
	}
	if v.Lane != "" || v.Query != "" {
		for _, c := range v.Chips {
			if c.ID == "need" {
				waiting = c.Count
			}
		}
	}
	c := motionCounts{Title: "All quiet"}
	switch total := v.Total; {
	case total > 0 && waiting > 0:
		c.Title = fmt.Sprintf("%s in motion, %d waiting on you", plural(total, "thing", "things"), waiting)
	case total > 0:
		c.Title = plural(total, "thing", "things") + " in motion"
	}
	if v.Query != "" {
		c.Title = plural(v.Total, "match", "matches") + " for “" + v.Query + "”"
	}
	if d := a.desk.view; d != nil {
		c.Line = fmt.Sprintf("%d open · %d with agents · %d in review · %d watching · %d of %d count toward the cap",
			d.Counts.Open, d.Counts.Agent, d.Counts.Reviewer, d.Counts.Watching, d.Cap.Counted, d.Cap.Cap)
	}
	return c
}

func (a *App) motionPane(cx *core.Scope) core.Node {
	// Return opens the chosen thread while the list shows; a control with
	// the focus keeps its own Return.
	cx.OnKeyWith("enter", core.KeyOptions{When: core.KeyAuto}, a.on(func() {
		if a.threadSel != "" {
			a.pressThread(a.threadSel, 2)
		}
	}))
	if a.motionFilterText == nil {
		a.motionFilterText = core.NewSignal(a.ui.cx, a.motionFilter)
	}
	filter := a.motionFilterText
	a.motionFilterRef = &core.Ref{}
	// The list's data, computed once for a change and shared by the
	// title, the chips and the list.
	data := core.NewMemoFunc(cx, func() motionView { a.revision(); return a.motionData() }, func(x, y motionView) bool { return reflect.DeepEqual(x, y) })
	head := derive(a, cx, func() motionCounts { return a.motionCounts(data.Get()) }, func(cx *core.Scope, c motionCounts) core.Node {
		kids := []core.Node{core.Text{Content: c.Title, Style: ui.TypeHeading, Role: core.RoleHeader, TestID: "motion-title"}}
		if c.Line != "" {
			kids = append(kids, muted(cx, c.Line))
		}
		return core.View{Style: core.Style{Gap: workspaceui.SpaceXS, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: kids}
	})
	actions := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS}, Children: []core.Node{
		a.busySpinner(func() bool { return a.desk.loading }, "Reading the Desk"),
		core.Show{When: follow(a, a.planOwner), Then: func(*core.Scope) core.Node { return button("New plan…", a.on(a.openNewPlan)) }},
		ui.IconButton{Icon: lucide.RefreshCw, Label: "Read the Desk again", TestID: "motion-refresh", OnPress: a.on(func() {
			a.loadDesk()
			a.loadRunning()
		})},
	}}
	bar := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: workspaceui.SpaceM}, Children: []core.Node{head, actions}}
	tools := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceM, Wrap: core.Wrap}, Children: []core.Node{
		core.View{TestID: "motion-filter", Style: core.Style{Width: core.Pt(filterWidth), MaxWidth: core.Pct(100)}, Children: []core.Node{
			workspaceui.SearchField{Placeholder: "Filter threads", Keys: "/", Value: filter.Get, Ref: a.motionFilterRef,
				OnChange: func(v string) { filter.Set(v); a.motionFilter = v; a.changed() }},
		}},
		drawn(cx, func() []motionChip { return data.Get().Chips }, a.motionChips),
	}}
	status := derive(a, cx, func() motionStatus {
		s := motionStatus{Err: a.desk.err, Has: a.desk.view != nil, Loading: a.desk.loading, At: clock(a.desk.at)}
		if v := a.desk.view; v != nil {
			s.GitHub = githubWarnings(v.GitHub)
		}
		return s
	}, func(cx *core.Scope, s motionStatus) core.Node {
		var out []core.Node
		switch {
		case s.Err != "" && s.Has:
			// Keep what the Desk said last; say quietly that it is old.
			as := "Showing the Desk as Pocket read it last"
			if s.At != "" {
				as = "Showing the Desk as of " + s.At
			}
			out = append(out, muted(cx, fmt.Sprintf("%s: the last read failed (%s). Pocket reads it again on its next change.", as, s.Err)))
		case s.Err != "":
			out = append(out, failed("Reading the Desk", s.Err, a.on(a.loadDesk)))
		case !s.Has && s.Loading:
			out = append(out, loading(), muted(cx, "Reading the Desk… it may check GitHub first, which takes a moment."))
		}
		for _, line := range s.GitHub {
			out = append(out, workspaceui.Banner{Tone: workspaceui.Warning, Icon: lucide.TriangleAlert, Text: line})
		}
		if len(out) == 0 {
			return nil
		}
		return column(out...)
	})
	// The list is built again only when its rows come, go or move; a row
	// follows its own value, so an event about one thread draws that row
	// alone and leaves the rest, and what is open in them, be.
	index := core.NewMemoFunc(cx, func() motionIndex { return motionIndexOf(data.Get()) }, func(motionIndex, motionIndex) bool { return false })
	list := derive(a, cx, func() motionShape { return motionShapeOf(data.Get(), a.desk.view != nil) }, func(cx *core.Scope, sh motionShape) core.Node {
		return a.motionListView(cx, sh, index)
	})
	more := derive(a, cx, func() bool { return a.desk.view != nil }, func(cx *core.Scope, has bool) core.Node {
		if !has {
			return nil
		}
		return core.View{Style: core.Style{Gap: workspaceui.SpaceS, Margin: core.Edges{Top: workspaceui.SpaceS}}, Children: []core.Node{
			quietHeading(cx, "More from the Desk", ""), a.deskExtras(cx, a.desk.view),
		}}
	})
	return motionPage(bar, tools, status, a.supervisorDoor(cx, "", true), list, a.runningSection(cx), more)
}

// motionChips are the lanes' filters: All, then each lane that has rows.
func (a *App) motionChips(cx *core.Scope, chips []motionChip) core.Node {
	if len(chips) < 2 {
		return nil
	}
	total := 0
	for _, c := range chips {
		total += c.Count
	}
	choose := func(id string) func(bool) {
		return func(bool) {
			if a.motionLane == id {
				id = ""
			}
			a.motionLane = id
			a.changed()
		}
	}
	// The lane kept: one with no chip left keeps them all.
	lane := func() string {
		if slices.ContainsFunc(chips, func(c motionChip) bool { return c.ID == a.motionLane }) {
			return a.motionLane
		}
		return ""
	}
	kids := []core.Node{ui.ToggleButton{Text: fmt.Sprintf("All %d", total), Label: fmt.Sprintf("All lanes: %d", total), TestID: "lane-all",
		On: follow(a, func() bool { return lane() == "" }), OnChange: func(bool) { a.motionLane = ""; a.changed() }}}
	for _, c := range chips {
		id := c.ID
		kids = append(kids, ui.ToggleButton{Text: c.Text, Label: c.Label, Icon: laneOf(id).icon, TestID: "lane-" + id,
			On: follow(a, func() bool { return lane() == id }), OnChange: choose(id)})
	}
	return ui.ToggleGroup{Label: "Lanes", TestID: "motion-lanes", Style: core.Style{Wrap: core.Wrap}, Children: kids}
}

// motionShape is which rows the list shows, in which lanes and order: what
// the list is built from, a plain value.
type motionShape struct {
	Lanes         []motionLaneShape
	Closed        []string
	Query         string
	Nothing, Desk bool
}

// motionLaneShape is a lane's rows by id.
type motionLaneShape struct {
	ID      string
	Threads []string
	Runs    []int
}

// motionShapeOf is the shape of v; desk says whether the Desk was read.
func motionShapeOf(v motionView, desk bool) motionShape {
	sh := motionShape{Query: v.Query, Nothing: v.Nothing, Desk: desk}
	for _, l := range v.Lanes {
		ls := motionLaneShape{ID: l.ID}
		for _, t := range l.Threads {
			ls.Threads = append(ls.Threads, t.ID)
		}
		for _, r := range l.Runs {
			ls.Runs = append(ls.Runs, r.ID)
		}
		sh.Lanes = append(sh.Lanes, ls)
	}
	for _, t := range v.Closed {
		sh.Closed = append(sh.Closed, t.ID)
	}
	return sh
}

// motionIndex is the list's rows by id, for each row to read its own.
type motionIndex struct {
	threads map[string]motionThread
	runs    map[int]motionRun
}

func motionIndexOf(v motionView) motionIndex {
	x := motionIndex{threads: map[string]motionThread{}, runs: map[int]motionRun{}}
	for _, l := range v.Lanes {
		for _, t := range l.Threads {
			x.threads[t.ID] = t
		}
		for _, r := range l.Runs {
			x.runs[r.ID] = r
		}
	}
	for _, t := range v.Closed {
		x.threads[t.ID] = t
	}
	return x
}

// motionListView is the list: each lane's head and rows in one card, the
// closed threads' fold at its end. Each row draws from index alone.
func (a *App) motionListView(cx *core.Scope, v motionShape, index *core.Memo[motionIndex]) core.Node {
	if v.Nothing {
		return empty(lucide.Sparkles, "Nothing in motion", "No run is at work. Start a session, or give an agent a task.")
	}
	if len(v.Lanes) == 0 && len(v.Closed) == 0 {
		if v.Query != "" {
			return empty(lucide.Search, "No thread matches", "Nothing in motion matches “"+v.Query+"”. Filter by an id, a title, a repository, an agent or a PR.",
				button("Clear the filter", a.on(a.clearMotionFilter)))
		}
		if !v.Desk {
			return nil
		}
		return empty(lucide.Coffee, "No thread is open", "No run is at work either. The threads the team opens on the Desk show here.")
	}
	thread := func(cx *core.Scope, id string) core.Node {
		return drawn(cx, func() motionThread { return index.Get().threads[id] }, a.threadRow)
	}
	var kids []core.Node
	for _, l := range v.Lanes {
		lane := laneOf(l.ID)
		kids = append(kids, a.laneHead(cx, lane, len(l.Threads)+len(l.Runs), nil))
		var rows []core.Node
		for _, id := range l.Threads {
			rows = append(rows, thread(cx, id))
		}
		for _, id := range l.Runs {
			rows = append(rows, drawn(cx, func() motionRun { return index.Get().runs[id] }, a.runRow))
		}
		testID := "motion-group-" + l.ID
		if l.ID == runsLane.id {
			testID = "motion-runs"
		}
		kids = append(kids, core.View{TestID: testID, Children: hairlined(cx, rows)})
	}
	if len(v.Closed) > 0 {
		kids = append(kids, a.laneHead(cx, closedLane, len(v.Closed), func(open bool) { a.closedOpen = open; a.changed() }))
		closed := v.Closed
		kids = append(kids, core.Show{When: follow(a, func() bool { return a.closedOpen }), Then: func(cx *core.Scope) core.Node {
			rows := make([]core.Node, 0, len(closed))
			for _, id := range closed {
				rows = append(rows, thread(cx, id))
			}
			return core.View{TestID: "closed-threads", Children: hairlined(cx, rows)}
		}})
	}
	colors := ui.ColorsOf(cx)
	return core.View{TestID: "motion-threads", Style: core.Style{BorderWidth: hairline, CornerRadius: ui.RadiusCard, Overflow: core.Hidden},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Raised(), BorderColor: colors.Border()} }, Children: kids}
}

// clearMotionFilter empties the filter's words.
func (a *App) clearMotionFilter() {
	a.motionFilter = ""
	if a.motionFilterText != nil {
		a.motionFilterText.Set("")
	}
}

// hairlined puts a hairline between rows.
func hairlined(cx *core.Scope, rows []core.Node) []core.Node {
	colors := ui.ColorsOf(cx)
	out := make([]core.Node, 0, 2*len(rows))
	for i, r := range rows {
		if i > 0 {
			out = append(out, core.View{Style: core.Style{Height: core.Pt(hairline), Margin: core.Edges{Left: workspaceui.SpaceM}}, StyleFunc: ui.Filled(colors.Line)})
		}
		out = append(out, r)
	}
	return out
}

// laneHead is a lane's head in the list: its tone's dot, its title and its
// count, on the inset ground. A lane that folds (fold set) is a button
// that opens and closes it.
func (a *App) laneHead(cx *core.Scope, lane motionLane, count int, fold func(bool)) core.Node {
	colors := ui.ColorsOf(cx)
	label := core.Text{Content: lane.title, Role: core.RoleHeader, MaxLines: 1, Style: ui.TypeLabel, StyleFunc: ui.Colored(workspaceui.ColorsOf(cx).Label)}
	kids := []core.Node{ui.Icon(lane.icon, laneHeadIcon, toneColor(cx, lane.tone)), label, muted(cx, fmt.Sprint(count)), spacer()}
	style := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, Padding: core.Symmetric(workspaceui.SpaceXS, workspaceui.SpaceM)}
	ground := func() core.Style { return core.Style{Background: colors.Inset()} }
	if fold == nil {
		return core.View{TestID: "lane-head-" + lane.id, Style: style, StyleFunc: ground, Children: kids}
	}
	kids = append(kids, core.Show{When: follow(a, func() bool { return a.closedOpen }),
		Then: func(*core.Scope) core.Node { return ui.Icon(lucide.ChevronDown, laneHeadIcon, colors.Muted) },
		Else: func(*core.Scope) core.Node { return ui.Icon(lucide.ChevronRight, laneHeadIcon, colors.Muted) }})
	return base.Button{Label: lane.title, TestID: "lane-head-" + lane.id, OnPress: func(core.PressEvent) { fold(!a.closedOpen) },
		Style: style, StyleFunc: ground, Children: kids}
}

// pressThread chooses a thread; a double press opens its session, or
// the plan of a plan's thread.
func (a *App) pressThread(id string, clicks int) {
	a.threadSel = id
	if clicks < 2 {
		return
	}
	th := a.desk.thread(id)
	if th == nil {
		return
	}
	if th.Origin == "plan" {
		a.openPlan(id)
	} else if s := a.sessionForThread(th); s != nil {
		a.open(s.ID)
	}
}

// rowState is a row's first column: a spinner while it works, else its
// lane's dot.
func rowState(cx *core.Scope, busy bool, tone workspaceui.Tone) core.Node {
	var mark core.Node
	if busy {
		mark = ui.Spinner{Size: smallSpinner, Label: "Working"}
	} else {
		mark = core.View{Style: core.Style{Width: core.Pt(stateDot), Height: core.Pt(stateDot), CornerRadius: stateDot / 2}, StyleFunc: ui.Filled(toneColor(cx, tone))}
	}
	return core.View{Style: core.Style{Width: core.Pt(stateColumn), FlexShrink: 0, AlignItems: core.AlignCenter, Margin: core.Edges{Top: workspaceui.SpaceXS}}, Children: []core.Node{mark}}
}

// rowWho is a row's agents, at most 2, and when it last moved.
func (a *App) rowWho(cx *core.Scope, agents []string, when string) []core.Node {
	var avatars []core.Node
	for i, ag := range agents {
		if i == 2 {
			break
		}
		avatars = append(avatars, a.agentAvatar(cx, ag, rowAvatar))
	}
	return []core.Node{
		core.View{Style: core.Style{Direction: core.Row, Gap: workspaceui.SpaceXS, FlexShrink: 0}, Children: avatars},
		core.Text{Content: when, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{Width: core.Pt(agoColumn), FlexShrink: 0, TextAlign: core.TextAlignEnd}),
			StyleFunc: ui.Colored(ui.ColorsOf(cx).Muted)},
	}
}

// threadRow is a thread in the list, in columns: its state, its id, its
// title and marks over what it does now, its agents and when it moved.
func (a *App) threadRow(cx *core.Scope, th motionThread) core.Node {
	colors := ui.ColorsOf(cx)
	id := th.ID
	tone := th.Tone
	if th.Due {
		tone = workspaceui.Warning
	}
	head := []core.Node{motionLine(cx, th.Title, ui.TypeLabel, false)}
	if th.Fresh {
		head = append(head, pill("new", workspaceui.Accent))
	}
	if th.Due {
		head = append(head, pill("check due", workspaceui.Warning))
	}
	for _, pr := range th.PRs {
		head = append(head, pill(shortRef(pr.Ref), pr.Tone))
	}
	children := []core.Node{
		rowState(cx, th.Busy, tone),
		core.Text{Content: id, MaxLines: 1, Style: ui.TypeCode.Merge(core.Style{Width: core.Pt(idColumn), FlexShrink: 0}), StyleFunc: ui.Colored(colors.Muted)},
		rowText(cx, head, th.Now),
	}
	children = append(children, a.rowWho(cx, th.Agents, th.Ago)...)
	return base.Button{Label: id + " " + th.Title, TestID: "thread-" + id,
		Selected: follow(a, func() bool { return a.threadSel == id }),
		OnPress:  func(e core.PressEvent) { a.pressThread(id, e.Clicks); a.changed() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: workspaceui.SpaceS,
			Padding: core.Symmetric(workspaceui.SpaceS, workspaceui.SpaceM)},
		StyleFunc: workspaceui.SoftRows(cx),
		Children:  children}
}

// rowText is a row's middle column: its title line, then what it does
// now, when it says anything.
func rowText(cx *core.Scope, head []core.Node, now string) core.Node {
	kids := []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, MinWidth: core.Pt(0)}, Children: head}}
	if now != "" {
		kids = append(kids, motionLine(cx, now, ui.TypeCaption, true))
	}
	return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: workspaceui.SpaceXS}, Children: kids}
}

// shortRef shortens owner/name#12 to name#12.
func shortRef(ref string) string {
	if i := strings.Index(ref, "/"); i >= 0 {
		return ref[i+1:]
	}
	return ref
}

// runRow is a session at work that no thread holds, in the threads'
// columns; a press opens it.
func (a *App) runRow(cx *core.Scope, s motionRun) core.Node {
	colors := ui.ColorsOf(cx)
	id := s.ID
	head := []core.Node{motionLine(cx, s.Title, ui.TypeLabel, false)}
	if s.Subagents > 0 {
		head = append(head, core.View{Label: plural(s.Subagents, "subagent works", "subagents work"),
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceXS}, Children: []core.Node{
				ui.Icon(lucide.Workflow, laneHeadIcon, colors.Accent), pill(fmt.Sprint(s.Subagents), workspaceui.Accent),
			}})
	}
	var agents []string
	if s.Agent != "" {
		agents = []string{s.Agent}
	}
	children := []core.Node{
		rowState(cx, true, runsLane.tone),
		core.View{Style: core.Style{Width: core.Pt(idColumn), FlexShrink: 0}},
		rowText(cx, head, s.Now),
	}
	children = append(children, a.rowWho(cx, agents, "")...)
	return base.Button{Label: "Open " + s.Title, TestID: fmt.Sprint("run-", id), OnPress: func(core.PressEvent) { a.open(id); a.changed() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: workspaceui.SpaceS,
			Padding: core.Symmetric(workspaceui.SpaceS, workspaceui.SpaceM)},
		StyleFunc: workspaceui.SoftRows(cx), Children: children}
}
