package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// lessons is the team's agent memory as Pocket holds it.
type lessons struct {
	memory  *pocket.Memory
	loading bool
	dirty   bool
	// err is a failed read of the lessons: it keeps a redraw from reading
	// again, until Try again, a refresh or an event clears it.
	err string
	// editing holds the text of lessons being edited, by lesson ID.
	editing map[string]string
	// adding holds the text of a new lesson, by agent.
	adding map[string]string
	busy   map[string]bool
	// drafts and adds are the text fields' texts of editing and adding,
	// by lesson ID and by agent: the views keep them as signals, so a
	// field keeps its focus while the cards around it change.
	drafts map[string]*core.Signal[string]
	adds   map[string]*core.Signal[string]
}

// loadMemory reads every agent's lessons.
func (a *App) loadMemory() {
	if a.lessons.loading {
		a.lessons.dirty = true
		return
	}
	a.lessons.loading, a.lessons.err = true, ""
	var m *pocket.Memory
	a.request("Reading the agents' lessons", func(ctx context.Context, c *pocket.Client) error {
		var err error
		m, err = c.TeamMemory(ctx)
		return err
	}, func(err error) {
		a.lessons.loading = false
		if err != nil {
			a.lessons.err = err.Error()
		} else {
			a.lessons.memory = m
		}
		if a.lessons.dirty {
			a.lessons.dirty = false
			a.loadMemory()
		}
	})
}

// waitingLessons lists the lessons that wait for the owner, by agent in
// roster order.
func (a *App) waitingLessons() []agentLesson {
	m := a.lessons.memory
	if m == nil {
		return nil
	}
	var out []agentLesson
	seen := map[string]bool{}
	add := func(agent string) {
		seen[agent] = true
		for i := range m.Agents[agent] {
			if l := &m.Agents[agent][i]; l.Waiting() {
				out = append(out, agentLesson{agent: agent, lesson: l})
			}
		}
	}
	for _, p := range a.team.agents {
		add(p.ID)
	}
	rest := make([]string, 0)
	for agent := range m.Agents {
		if !seen[agent] {
			rest = append(rest, agent)
		}
	}
	slices.Sort(rest)
	for _, agent := range rest {
		add(agent)
	}
	return out
}

type agentLesson struct {
	agent  string
	lesson *pocket.Lesson
}

// lessonAct approves, discards, edits or forgets a lesson.
func (a *App) lessonAct(agent string, l *pocket.Lesson, action, text string) {
	if a.lessons.busy == nil {
		a.lessons.busy = map[string]bool{}
	}
	a.lessons.busy[l.ID] = true
	lesson := *l
	a.console.Add(levelCommand, "team", fmt.Sprintf("%s %s's lesson: %s", action, a.agentName(agent), truncate(l.Text, 80)))
	a.request("Changing "+a.agentName(agent)+"'s lesson", func(ctx context.Context, c *pocket.Client) error {
		return c.LessonAct(ctx, agent, &lesson, action, text)
	}, func(err error) {
		delete(a.lessons.busy, lesson.ID)
		if err == nil {
			delete(a.lessons.editing, lesson.ID)
			a.loadMemory()
		}
	})
}

// lessonAdd gives an agent a lesson of the owner's.
func (a *App) lessonAdd(agent, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	a.request("Teaching "+a.agentName(agent), func(ctx context.Context, c *pocket.Client) error {
		return c.LessonAdd(ctx, agent, text)
	}, func(err error) {
		if err == nil {
			delete(a.lessons.adding, agent)
			a.loadMemory()
		}
	})
}

// agentHint is what hovering an agent says: who it is, and where it works.
func (a *App) agentHint(id string) string {
	p := a.team.agent(id)
	if p == nil {
		return a.agentName(id)
	}
	lines := []string{p.Name + " · " + roleTitle(p.Role)}
	if p.Model != "" {
		lines = append(lines, p.Model)
	}
	if p.Home != "" {
		lines = append(lines, "Home: "+a.homePath(p.Home))
	}
	if p.Workspace != "" {
		lines = append(lines, "Workspace: "+a.homePath(p.Workspace))
	}
	if len(p.Repositories) > 0 {
		repos := make([]string, 0, len(p.Repositories))
		for r := range p.Repositories {
			repos = append(repos, r)
		}
		slices.Sort(repos)
		lines = append(lines, "Repositories:")
		for _, r := range repos {
			lines = append(lines, "  "+r)
		}
	}
	return strings.Join(lines, "\n")
}

// agentBusy reports whether one of an agent's sessions is at work.
func (a *App) agentBusy(id string) bool {
	for _, s := range a.sessionsOf(id) {
		if a.stateOf(s) == stateWorking {
			return true
		}
	}
	return false
}

// lessonCounts are an agent's approved lessons and those waiting.
func (a *App) lessonCounts(agent string) (approved, waiting int) {
	if a.lessons.memory == nil {
		return 0, 0
	}
	for i := range a.lessons.memory.Agents[agent] {
		if a.lessons.memory.Agents[agent][i].Waiting() {
			waiting++
		} else {
			approved++
		}
	}
	return approved, waiting
}

// The sizes of the team's avatars and the Team page's reading width:
// content geometry.
const (
	rosterAvatar core.Points = 36
	lessonAvatar core.Points = 22
	teamWidth    core.Points = 980
)

// onEveryChange runs fn after each change of the App's state while the
// view of cx lives: the checks the MyGo client's views made on each frame,
// such as what to read. fn tells the views itself when it changes state.
func (a *App) onEveryChange(cx *core.Scope, fn func()) {
	cx.Effect(func() {
		a.revision()
		cx.Untrack(fn)
	})
}

// readLessonsOnce reads the lessons when none were read, none are being
// read and no read failed: a failed read stays until Try again.
func (a *App) readLessonsOnce() {
	if a.lessons.memory == nil && !a.lessons.loading && a.lessons.err == "" {
		a.loadMemory()
		a.changed()
	}
}

// agentAvatar is an agent's avatar, whose hover card says who it is and
// where it works.
func (a *App) agentAvatar(cx *core.Scope, id string, size core.Points) core.Node {
	name := a.agentName(id)
	return ui.HoverCard{TestID: "agent-card-" + id, Placement: core.PlaceBottom,
		Trigger:  ui.Avatar{Name: name, Size: size, Label: name, TestID: "avatar-" + id},
		Children: []core.Node{a.agentCardLater(id)}}
}

// agentCardLater is agentCard, built only when its hover card opens: an
// avatar shows in many rows, and a card built with each would follow every
// change of the state while closed.
func (a *App) agentCardLater(id string) core.Node {
	return live(func(cx *core.Scope) core.Node { return a.agentCard(cx, id) })
}

// agentCard is what hovering an agent shows: agentHint, its first line
// the agent's name and role, its repositories in the code face.
func (a *App) agentCard(cx *core.Scope, id string) core.Node {
	return derive(a, cx, func() string { return a.agentHint(id) }, func(cx *core.Scope, hint string) core.Node {
		lines := strings.Split(hint, "\n")
		out := make([]core.Node, 0, len(lines))
		for i, line := range lines {
			switch {
			case i == 0:
				out = append(out, strong(line))
			case strings.HasPrefix(line, "  "):
				out = append(out, mono(strings.TrimSpace(line)))
			default:
				out = append(out, muted(cx, line))
			}
		}
		return core.View{Style: core.Style{Gap: workspaceui.SpaceXS}, Children: out}
	})
}

// sectionHead is the head of a block of a page: an icon, a title, what
// it counts at its end, and a note under it.
func sectionHead(cx *core.Scope, icon func() *core.SVG, heading, aside, note string) core.Node {
	colors := ui.ColorsOf(cx)
	var head []core.Node
	if icon != nil {
		head = append(head, ui.Icon(icon, 18, colors.Muted))
	}
	head = append(head, core.Text{Content: heading, Style: ui.TypeHeading, Role: core.RoleHeader})
	if aside != "" {
		head = append(head, muted(cx, aside))
	}
	children := []core.Node{row(head...)}
	if note != "" {
		children = append(children, muted(cx, note))
	}
	return core.View{Style: core.Style{Gap: workspaceui.SpaceXS, Margin: core.Edges{Top: workspaceui.SpaceS}}, Children: children}
}

// teamHead is what the head of the Team page shows.
type teamHead struct {
	Line    string
	Loading bool
}

// rosterEntry is what an agent's card on the Team page shows.
type rosterEntry struct {
	ID, Name, Status, Facts string
	Busy                    bool
	Waiting                 int
}

// teamPane is the Team place: what the agents want to remember, waiting
// for the owner, and the roster.
func (a *App) teamPane(cx *core.Scope) core.Node {
	a.onEveryChange(cx, a.readLessonsOnce)
	head := derive(a, cx, func() teamHead {
		line := plural(len(a.team.agents), "agent", "agents")
		if n := len(a.waitingLessons()); n > 0 {
			line += " · " + plural(n, "lesson to review", "lessons to review")
		}
		return teamHead{Line: line, Loading: a.lessons.loading}
	}, func(cx *core.Scope, h teamHead) core.Node {
		children := []core.Node{core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: workspaceui.SpaceXS}, Children: []core.Node{
			core.Text{Content: "Your team", Style: ui.TypeHeading, Role: core.RoleHeader},
			muted(cx, h.Line),
		}}}
		if h.Loading {
			children = append(children, ui.Spinner{Size: 16})
		}
		return row(children...)
	})
	problem := derive(a, cx, func() string { return a.lessons.err }, func(cx *core.Scope, err string) core.Node {
		if err == "" {
			return nil
		}
		return failed("Reading the agents' lessons", err, a.on(a.loadMemory))
	})
	waiting := derive(a, cx, func() []string {
		var keys []string
		for _, al := range a.waitingLessons() {
			keys = append(keys, al.agent+"\x00"+al.lesson.ID)
		}
		return keys
	}, func(cx *core.Scope, keys []string) core.Node {
		if len(keys) == 0 {
			return nil
		}
		cards := []core.Node{sectionHead(cx, lucide.Brain, "Lessons to review", strconv.Itoa(len(keys)),
			"What agents want to remember. Approved lessons go into their prompt in every session.")}
		for _, k := range keys {
			agent, id, _ := strings.Cut(k, "\x00")
			if l := a.lessonByID(agent, id); l != nil {
				cards = append(cards, a.lessonCard(cx, agent, l, true))
			}
		}
		return core.View{TestID: "lessons-to-review", Style: core.Style{Gap: workspaceui.SpaceM}, Children: cards}
	})
	roster := derive(a, cx, func() []rosterEntry {
		out := make([]rosterEntry, 0, len(a.team.agents))
		for _, p := range a.team.agents {
			var facts []string
			if n := len(p.Repositories); n > 0 {
				facts = append(facts, plural(n, "repository", "repositories"))
			}
			n, waiting := a.lessonCounts(p.ID)
			if n > 0 {
				facts = append(facts, plural(n, "lesson", "lessons"))
			}
			out = append(out, rosterEntry{ID: p.ID, Name: p.Name, Status: a.agentStatus(p.ID, p.Role),
				Facts: strings.Join(facts, " · "), Busy: a.agentBusy(p.ID), Waiting: waiting})
		}
		return out
	}, func(cx *core.Scope, entries []rosterEntry) core.Node {
		cards := make([]core.Node, 0, len(entries))
		for _, e := range entries {
			cards = append(cards, a.rosterCard(cx, e))
		}
		return core.View{Style: core.Style{Gap: workspaceui.SpaceM}, Children: []core.Node{
			sectionHead(cx, lucide.Users, "Roster", strconv.Itoa(len(entries)), ""),
			core.View{TestID: "roster", Style: core.Style{Display: core.DisplayGrid, GridTemplateColumns: "repeat(3, minmax(0, 1fr))", Gap: workspaceui.SpaceM}, Children: cards},
		}}
	})
	return ui.ScrollView{Style: ui.FillRest, Children: []core.Node{
		core.View{Style: core.Style{AlignItems: core.AlignCenter, Padding: core.All(workspaceui.SpaceXL)}, Children: []core.Node{
			core.View{TestID: "team", Style: core.Style{MaxWidth: core.Pt(teamWidth), Width: core.Pct(100), Gap: workspaceui.SpaceL}, Children: []core.Node{
				head, a.supervisorDoor(cx, "", false), problem, waiting, roster,
			}},
		}},
	}}
}

// rosterCard is an agent on the Team page: pressing it opens the agent's
// page, and hovering it says who the agent is.
func (a *App) rosterCard(cx *core.Scope, e rosterEntry) core.Node {
	colors, kit := ui.ColorsOf(cx), workspaceui.ColorsOf(cx)
	id := e.ID
	who := []core.Node{
		ui.Avatar{Name: e.Name, Size: rosterAvatar},
		core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: workspaceui.SpaceXS}, Children: []core.Node{
			oneLine(e.Name, ui.TypeLabel),
			oneLine(e.Status, ui.TypeCaption),
		}},
	}
	if e.Busy {
		who = append(who, ui.Spinner{Size: 14})
	}
	facts := []core.Node{core.Text{Content: e.Facts, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Muted)}}
	if e.Waiting > 0 {
		facts = append(facts, pill(fmt.Sprintf("%d to review", e.Waiting), workspaceui.Warning))
	}
	open := a.on(func() { a.openAgent(id) })
	card := base.Button{Label: "Open " + e.Name, TestID: "roster-" + id, OnPress: func(core.PressEvent) { open() },
		Style: core.Style{Gap: workspaceui.SpaceS, Padding: core.All(workspaceui.SpaceM), CornerRadius: ui.RadiusCard, BorderWidth: 1},
		StyleFunc: func() core.Style {
			return core.Style{Background: kit.Panel(), BorderColor: colors.Border(), Hover: &core.Style{Background: colors.Hover()}, FocusVisible: ui.FocusRing(cx, -2)}
		},
		Children: []core.Node{row(who...), row(facts...)}}
	return ui.HoverCard{TestID: "roster-card-" + id, Trigger: card, Children: []core.Node{a.agentCardLater(id)}}
}

// lessonByID is an agent's lesson as last read, or nil.
func (a *App) lessonByID(agent, id string) *pocket.Lesson {
	if a.lessons.memory == nil {
		return nil
	}
	list := a.lessons.memory.Agents[agent]
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

// lessonShown is what a lesson's card shows.
type lessonShown struct {
	Waiting, Pending, Forget, Change bool
	By, When, Text, NewText          string
	HasNew                           bool
	From                             int
	Busy, Editing                    bool
}

// lessonDraft is the text field's text of a lesson being edited.
func (a *App) lessonDraft(id, text string) *core.Signal[string] {
	if a.lessons.drafts == nil {
		a.lessons.drafts = map[string]*core.Signal[string]{}
	}
	sig := a.lessons.drafts[id]
	if sig == nil {
		sig = core.NewSignal(a.ui.cx, text)
		a.lessons.drafts[id] = sig
	}
	return sig
}

// editLesson starts editing a lesson with its text.
func (a *App) editLesson(l *pocket.Lesson) {
	if a.lessons.editing == nil {
		a.lessons.editing = map[string]string{}
	}
	a.lessons.editing[l.ID] = l.Text
	a.lessonDraft(l.ID, l.Text).Set(l.Text)
}

// lessonCard is one lesson: one waiting shows what the owner approves;
// one approved can be edited or forgotten.
func (a *App) lessonCard(cx *core.Scope, agent string, l *pocket.Lesson, showAgent bool) core.Node {
	colors, kit := ui.ColorsOf(cx), workspaceui.ColorsOf(cx)
	id, before := l.ID, *l
	// current is the lesson as last read: the card outlives a read.
	current := func() *pocket.Lesson {
		if x := a.lessonByID(agent, id); x != nil {
			return x
		}
		return &before
	}
	shown := func() lessonShown {
		x := current()
		s := lessonShown{Waiting: x.Waiting(), Pending: x.Pending, Text: x.Text, From: x.From, Busy: a.lessons.busy[id],
			When: clock(x.CreatedAt.Time())}
		_, s.Editing = a.lessons.editing[id]
		if x.Proposal != nil {
			s.Forget = x.Proposal.Forget
			s.Change = !x.Proposal.Forget
			if x.Proposal.Text != nil {
				s.NewText, s.HasNew = *x.Proposal.Text, true
			}
		}
		switch {
		case x.ByPi:
			s.By = "Pi"
		case x.ByYou:
			s.By = "you"
		default:
			s.By = "someone"
		}
		return s
	}
	draft := a.lessonDraft(id, l.Text)
	busy := follow(a, func() bool { return a.lessons.busy[id] })
	return derive(a, cx, shown, func(cx *core.Scope, s lessonShown) core.Node {
		var head []core.Node
		if showAgent {
			head = append(head, a.agentAvatar(cx, agent, lessonAvatar), strong(a.agentName(agent)))
		}
		switch {
		case s.Pending:
			head = append(head, pill("new", workspaceui.Warning))
		case s.Forget:
			head = append(head, pill("forget?", workspaceui.Warning))
		case s.Change:
			head = append(head, pill("change", workspaceui.Warning))
		}
		head = append(head, muted(cx, "by "+s.By), ui.Spacer{}, muted(cx, s.When))
		var text []core.Node
		switch {
		case s.Editing:
			text = []core.Node{ui.Input{Label: "Lesson", Multiline: true, Value: draft.Get, AutoFocus: true, TestID: "lesson-edit-" + id,
				OnChange: func(v string) {
					draft.Set(v)
					if a.lessons.editing != nil {
						a.lessons.editing[id] = v
					}
				}, Disabled: busy}}
		case s.HasNew:
			text = []core.Node{
				core.Text{Content: s.Text, Style: ui.TypeBody.Merge(core.Style{TextDecoration: core.TextDecorationLineThrough}), StyleFunc: ui.Colored(colors.Muted), Selectable: core.SelectableOn},
				core.Text{Content: s.NewText, Style: ui.TypeBody, Selectable: core.SelectableOn},
			}
		default:
			text = []core.Node{core.Text{Content: s.Text, Style: ui.TypeBody, Selectable: core.SelectableOn}}
		}
		act := func(action string, text func() string) func() {
			return a.on(func() {
				t := ""
				if text != nil {
					t = text()
				}
				a.lessonAct(agent, current(), action, t)
			})
		}
		var actions []core.Node
		if s.From != 0 {
			from := s.From
			actions = append(actions, button("Where it came from", a.on(func() { a.open(from) })))
		}
		actions = append(actions, ui.Spacer{})
		if s.Busy {
			actions = append(actions, ui.Spinner{Size: 14})
		}
		secondary := func(label string, press func()) core.Node {
			return ui.Button{Text: label, Variant: ui.ButtonSecondary, Disabled: busy, OnPress: press}
		}
		switch {
		case s.Editing:
			trimmed := func() string { return strings.TrimSpace(draft.Get()) }
			actions = append(actions,
				secondary("Cancel", a.on(func() { delete(a.lessons.editing, id) })),
				ui.Button{Text: "Save", Variant: ui.ButtonPrimary, Disabled: func() bool { return busy() || trimmed() == "" }, OnPress: act("edit", trimmed)})
		case s.Waiting:
			actions = append(actions, secondary("Discard", act("discard", nil)))
			if s.Pending {
				actions = append(actions, secondary("Edit", a.on(func() { a.editLesson(current()) })))
			}
			actions = append(actions, ui.Button{Text: "Approve", Variant: ui.ButtonPrimary, Disabled: busy, OnPress: act("approve", nil)})
		default:
			actions = append(actions, secondary("Edit", a.on(func() { a.editLesson(current()) })),
				secondary("Forget", act("forget", nil)))
		}
		waiting := s.Waiting
		return core.View{TestID: "lesson-" + id, Style: core.Style{Gap: workspaceui.SpaceS, Padding: core.All(workspaceui.SpaceM), CornerRadius: ui.RadiusCard, BorderWidth: 1},
			StyleFunc: func() core.Style {
				line := colors.Border()
				if waiting {
					line = kit.Line(workspaceui.Warning)
				}
				return core.Style{Background: kit.Panel(), BorderColor: line}
			},
			Children: append(append([]core.Node{row(head...)}, text...), row(actions...))}
	})
}

// lessonsShown is what an agent's lessons show.
type lessonsShown struct {
	Err   string
	Read  bool
	Aside string
	IDs   []string
}

// agentLessons is the Lessons section of an agent's page: what it
// remembers in every session, to edit or forget, and a lesson of the
// owner's to add.
func (a *App) agentLessons(cx *core.Scope, id string) core.Node {
	a.onEveryChange(cx, a.readLessonsOnce)
	if a.lessons.adds == nil {
		a.lessons.adds = map[string]*core.Signal[string]{}
	}
	text := a.lessons.adds[id]
	if text == nil {
		text = core.NewSignal(a.ui.cx, a.lessons.adding[id])
		a.lessons.adds[id] = text
	}
	list := derive(a, cx, func() lessonsShown {
		h := lessonsShown{Err: a.lessons.err}
		if a.lessons.memory == nil {
			return h
		}
		h.Read = true
		approved, _ := a.lessonCounts(id)
		h.Aside = strconv.Itoa(approved)
		if limit := a.lessons.memory.Limits.Approved; limit > 0 {
			h.Aside = fmt.Sprintf("%d of %d", approved, limit)
		}
		for _, l := range a.lessons.memory.Agents[id] {
			h.IDs = append(h.IDs, l.ID)
		}
		return h
	}, func(cx *core.Scope, h lessonsShown) core.Node {
		var children []core.Node
		// A failed refresh keeps the lessons read before it, under the
		// error.
		if h.Err != "" {
			children = append(children, failed("Reading the agents' lessons", h.Err, a.on(a.loadMemory)))
		}
		if h.Read {
			children = append(children, sectionHead(cx, nil, "Lessons", h.Aside, "What "+a.agentName(id)+" remembers in every session."))
			for _, lid := range h.IDs {
				if l := a.lessonByID(id, lid); l != nil {
					children = append(children, a.lessonCard(cx, id, l, false))
				}
			}
		}
		return core.View{Style: core.Style{Gap: workspaceui.SpaceM}, Children: children}
	})
	add := func() {
		if t := strings.TrimSpace(text.GetUntracked()); t != "" {
			a.lessonAdd(id, t)
			a.changed()
		}
	}
	// The field stays out of the list, so it keeps its focus as the
	// lessons change.
	field := core.Show{When: follow(a, func() bool { return a.lessons.memory != nil }), Then: func(cx *core.Scope) core.Node {
		return row(
			core.View{Style: ui.FillRest, Children: []core.Node{ui.Input{Label: "New lesson", Placeholder: "Teach " + a.agentName(id) + " something to remember",
				TestID: "lesson-new-" + id, Value: text.Get,
				OnChange: func(v string) {
					text.Set(v)
					if a.lessons.adding == nil {
						a.lessons.adding = map[string]string{}
					}
					a.lessons.adding[id] = v
				},
				OnSubmit: func(string) { add() }}}},
			ui.Button{Text: "Add", Variant: ui.ButtonSecondary, Disabled: func() bool { return strings.TrimSpace(text.Get()) == "" }, OnPress: add},
		)
	}}
	// lessonAdd drops the logic's draft once the lesson is added: the
	// field empties with it.
	cx.Effect(func() {
		a.revision()
		if _, ok := a.lessons.adding[id]; !ok && text.GetUntracked() != "" {
			text.Set("")
		}
	})
	return core.View{TestID: "agent-lessons-" + id, Style: core.Style{Gap: workspaceui.SpaceM}, Children: []core.Node{list, field}}
}

// supervisorDoorView is what the way to the supervisor's session shows.
type supervisorDoorView struct {
	Found, Archived bool
	Name, Line      string
}

// supervisorArchived says that the supervisor's session is archived, as
// the team's web page does.
func supervisorArchived(sup *pocket.Supervisor) string {
	return fmt.Sprintf("%s's session \"%s\" is archived.", firstNonEmpty(sup.Name, "The supervisor"), sup.Title)
}

// openSupervisor opens the supervisor's session. An archived one asks
// first; with none bound, it says why and opens nothing.
func (a *App) openSupervisor() {
	sup := a.team.supervisor
	if sup == nil || !sup.Found {
		text := "No supervisor session is bound to the desk. Nothing was opened."
		if sup != nil && sup.Text != "" {
			text = sup.Text
		}
		a.ask(&question{title: "No supervisor session", body: text})
		return
	}
	id := sup.ConversationID
	if !sup.Archived {
		a.open(id)
		return
	}
	a.ask(&question{title: "The supervisor's session is archived", body: supervisorArchived(sup) + " No live session is bound to the Desk. Open the archived one?",
		action: "Open archived session", variant: ui.ButtonPrimary, fn: func() { a.open(id) }})
}

// supervisorDoor is the way to the supervisor's session, with a warning
// when it is archived. On an agent's page (agent set), it shows only for
// the supervisor; archivedOnly shows it only while the session is archived.
func (a *App) supervisorDoor(cx *core.Scope, agent string, archivedOnly bool) core.Node {
	return derive(a, cx, func() supervisorDoorView {
		sup := a.team.supervisor
		if sup == nil || !sup.Found || (archivedOnly && !sup.Archived) {
			return supervisorDoorView{}
		}
		if agent != "" {
			if p := a.team.agent(agent); p == nil || p.Role != "supervisor" {
				return supervisorDoorView{}
			}
		}
		v := supervisorDoorView{Found: true, Archived: sup.Archived, Name: firstNonEmpty(sup.Name, "the supervisor")}
		if sup.Archived {
			v.Line = supervisorArchived(sup)
		}
		return v
	}, func(cx *core.Scope, v supervisorDoorView) core.Node {
		if !v.Found {
			return nil
		}
		open := ui.Button{Text: "Open " + v.Name + "'s session", Variant: ui.ButtonSecondary, TestID: "supervisor-open", OnPress: a.on(a.openSupervisor)}
		if !v.Archived {
			return core.View{Style: core.Style{AlignItems: core.AlignStart}, Children: []core.Node{open}}
		}
		return core.View{TestID: "supervisor-archived", Style: core.Style{Gap: workspaceui.SpaceS, AlignItems: core.AlignStart}, Children: []core.Node{
			workspaceui.Banner{Tone: workspaceui.Warning, Icon: lucide.TriangleAlert, Text: v.Line}, open,
		}}
	})
}
