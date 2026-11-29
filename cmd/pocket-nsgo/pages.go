package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

func roleTitle(role string) string {
	switch role {
	case "supervisor":
		return "Supervisor"
	case "clerk":
		return "Clerk"
	}
	return "Specialist"
}

func modelID(ag pocket.Agent) string {
	if ag.Model == nil {
		return "No model chosen"
	}
	return ag.Model.ModelID
}

func tokens(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%.0fk", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}

// homePath writes a path under the server's home with ~.
func (a *App) homePath(p string) string {
	if a.hello != nil && a.hello.Server.Home != "" {
		if rest, ok := strings.CutPrefix(p, a.hello.Server.Home); ok {
			return "~" + rest
		}
	}
	return p
}

func greeting(hour int) string {
	switch {
	case hour < 5:
		return "Up late"
	case hour < 12:
		return "Good morning"
	case hour < 18:
		return "Good afternoon"
	}
	return "Good evening"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func (a *App) agentStatus(id, role string) string {
	n, waiting := 0, 0
	for _, s := range a.sessionsOf(id) {
		switch a.stateOf(s) {
		case stateWorking:
			n++
		case stateWaiting:
			waiting++
		}
	}
	switch {
	case waiting > 0:
		return plural(waiting, "waits for you", "wait for you")
	case n > 0:
		return plural(n, "task at work", "tasks at work")
	}
	return roleTitle(role)
}

// agentTask is the draft of a task for a named agent, on its page: the
// task's text and the place it starts in, kept while the person types.
type agentTask struct {
	agent string
	task  *core.Signal[string]
	repo  *core.Signal[string]
}

// taskSource is the session a new agent task links to: the supervisor's
// when the desk has one, else the last one open.
func (a *App) taskSource() int {
	if sup := a.team.supervisor; sup != nil && sup.Found {
		return sup.ConversationID
	}
	if a.current != 0 {
		return a.current
	}
	if a.lastOpen != 0 {
		return a.lastOpen
	}
	return 0
}

// Sizes of what the agent's page and the inspector draw: content geometry,
// not the kit's spacing.
const (
	agentPageWidth  core.Points = 860
	avatarPage      core.Points = 64
	avatarInspector core.Points = 36
	avatarCard      core.Points = 20
	markSize        core.Points = 14
)

// inspectorPane is the right pane: what the session runs on, what it
// costs, and who works in it; the keys of Pocket while no session is open.
func (a *App) inspectorPane(cx *core.Scope) core.Node {
	return derive(a, cx, func() int { return a.current }, func(cx *core.Scope, id int) core.Node {
		var body []core.Node
		if id == 0 {
			body = []core.Node{a.cheatSheet(cx)}
		} else {
			body = []core.Node{
				a.sessionIdentity(cx),
				a.personaRow(cx),
				a.sessionFactsSection(cx),
				a.shiftGoalSection(cx),
				a.goalSection(cx),
				a.usageSection(cx),
				core.Show{When: follow(a, a.canSteer), Then: func(*core.Scope) core.Node {
					return ui.Button{Text: "Changes and files", Icon: lucide.FileDiff, Variant: ui.ButtonSecondary, OnPress: a.on(a.openSessionFiles)}
				}},
				a.browserWatchPane(cx),
				ui.Button{Text: "Background tasks", Icon: lucide.SquareTerminal, Variant: ui.ButtonSecondary, OnPress: a.on(a.openBackground)},
				a.schedulesSection(cx),
				a.subagentsSection(cx),
			}
		}
		return ui.ScrollView{TestID: "inspector", Style: ui.FillRest, Children: []core.Node{
			core.View{Style: core.Style{Padding: core.All(workspaceui.SpaceL), Gap: workspaceui.SpaceL}, Children: body},
		}}
	})
}

// personaRow is the named agent the session runs as, with the way to its
// page.
func (a *App) personaRow(cx *core.Scope) core.Node {
	type persona struct{ ID, Name, Role string }
	return derive(a, cx, func() persona {
		if a.details != nil && a.details.identity != nil && a.details.identity.Identity != nil {
			p := a.details.identity.Identity
			return persona{p.ID, p.Name, roleTitle(p.Role)}
		}
		return persona{}
	}, func(cx *core.Scope, p persona) core.Node {
		if p.ID == "" {
			return nil
		}
		return core.View{TestID: "inspector-persona", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceM}, Children: []core.Node{
			a.agentAvatar(cx, p.ID, avatarInspector),
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{strong(p.Name), caption(p.Role)}},
			ui.IconButton{Icon: lucide.Bot, Label: "Open " + p.Name + "'s page", OnPress: a.on(func() { a.openAgent(p.ID) })},
		}}
	})
}

// fact is a row of the inspector: a label and its value, in the code face
// for a path or a branch.
type fact struct {
	Key, Value string
	Mono       bool
}

// factRows draws facts as the inspector's rows; an empty value is left out.
func factRows(facts []fact) core.Node {
	var rows []core.Node
	for _, f := range facts {
		if f.Value == "" {
			continue
		}
		if !f.Mono {
			v := f.Value
			rows = append(rows, workspaceui.InspectorRow(f.Key, func() string { return v }))
			continue
		}
		rows = append(rows, workspaceui.Stack(core.Text{Content: f.Key, Style: ui.TypeCaption},
			core.Text{Content: f.Value, Selectable: core.SelectableOn, Style: ui.TypeCode.Merge(core.Style{FlexShrink: 1, MinWidth: core.Pt(0)})}))
	}
	return core.View{Style: core.Style{Gap: workspaceui.SpaceS}, Children: rows}
}

// sessionFactsSection is what the session runs on and where: its model,
// thinking, folder, branch, parent and who is here, the way to the parent,
// and the terminals in its folder.
func (a *App) sessionFactsSection(cx *core.Scope) core.Node {
	type facts struct {
		Rows     []fact
		ParentID int
		Terms    bool
		Cwd      string
		TermIDs  []string
	}
	return derive(a, cx, func() facts {
		v := a.view
		rows := []fact{{Key: "Model", Value: firstNonEmpty(v.Agent.ModelName, modelID(v.Agent))}}
		if v.Agent.ThinkingLevel != "" && v.Agent.ThinkingLevel != "off" {
			rows = append(rows, fact{Key: "Thinking", Value: v.Agent.ThinkingLevel})
		}
		cwd := firstNonEmpty(v.Agent.Cwd, v.Conversation.Cwd)
		rows = append(rows, fact{Key: "Folder", Value: a.homePath(cwd), Mono: true})
		if v.Branch != nil {
			rows = append(rows, fact{Key: "Branch", Value: firstNonEmpty(v.Branch.Branch, "detached "+v.Branch.Detached), Mono: true})
		}
		f := facts{Terms: a.terms.on, Cwd: cwd}
		if v.Conversation.Parent != nil {
			rows = append(rows, fact{Key: "Parent", Value: v.Conversation.Parent.Title})
			f.ParentID = v.Conversation.Parent.ID
		}
		if len(v.Viewers) > 0 {
			rows = append(rows, fact{Key: "Here now", Value: strings.Join(v.Viewers, ", ")})
		}
		f.Rows = rows
		if f.Terms {
			for _, tm := range a.terminalsIn(cwd) {
				f.TermIDs = append(f.TermIDs, tm.ID)
			}
		}
		return f
	}, func(cx *core.Scope, f facts) core.Node {
		children := []core.Node{factRows(f.Rows)}
		if f.ParentID != 0 {
			parent := f.ParentID
			children = append(children, button("Open the parent session", a.on(func() { a.open(parent) })))
		}
		if f.Terms {
			id := a.current
			terms := []core.Node{ui.Tooltip{Text: "A shell on the server in " + a.homePath(f.Cwd), Trigger: ui.Button{Text: "Open a terminal here",
				Icon: lucide.SquareTerminal, Variant: ui.ButtonSecondary,
				Disabled: follow(a, func() bool { return a.liveTerminals() >= 4 || a.terms.busy }),
				OnPress:  a.on(func() { a.newTerminal(pocket.TerminalPlace{Session: id}) })}}}
			for _, tid := range f.TermIDs {
				terms = append(terms, button("Show terminal", a.on(func() {
					a.goPlace("x:terminal")
					a.terms.sel = tid
				})))
			}
			children = append(children, wrapRow(terms...))
		}
		return workspaceui.InspectorGroup("Session", children...)
	})
}

// usageSection is what the session costs: spend beside its budget, which
// the owner edits, speed and cache, and the context and budget it has
// used.
func (a *App) usageSection(cx *core.Scope) core.Node {
	type gauge struct {
		Detail string
		Share  float64
		Tone   workspaceui.Tone
	}
	type usage struct {
		Stats           [][2]string
		Context, Budget *gauge
		Owner, Limited  bool
	}
	return derive(a, cx, func() usage {
		v := a.view
		u := usage{Stats: [][2]string{{"Spent", fmt.Sprintf("$%.2f", v.Conversation.Spend.Spent)}, {"Budget", budgetText(v.Conversation.Spend.Budget)}},
			Owner: a.isOwner(), Limited: v.Conversation.Spend.Budget != nil && *v.Conversation.Spend.Budget > 0}
		if v.Stats.TokensPerSec > 0 {
			u.Stats = append(u.Stats, [2]string{"Speed", fmt.Sprintf("%.0f tok/s", v.Stats.TokensPerSec)})
		}
		if v.Stats.CacheRate > 0 {
			u.Stats = append(u.Stats, [2]string{"Cache", fmt.Sprintf("%.0f%%", v.Stats.CacheRate*100)})
		}
		if win := v.Agent.ContextWindow; win > 0 && v.Stats.ContextTokens > 0 {
			used := float64(v.Stats.ContextTokens) / float64(win)
			tone := workspaceui.Accent
			switch {
			case used > 0.85:
				tone = workspaceui.Danger
			case used > 0.65:
				tone = workspaceui.Warning
			}
			u.Context = &gauge{fmt.Sprintf("%s of %s", tokens(v.Stats.ContextTokens), tokens(win)), used, tone}
		}
		if b := v.Conversation.Spend.Budget; b != nil && *b > 0 {
			u.Budget = &gauge{fmt.Sprintf("$%.2f of $%.2f", v.Conversation.Spend.Spent, *b), v.Conversation.Spend.Spent / *b, workspaceui.Accent}
		}
		return u
	}, func(cx *core.Scope, u usage) core.Node {
		colors, kit := ui.ColorsOf(cx), workspaceui.ColorsOf(cx)
		// Each tile starts at the width of its text and grows to fill its
		// line: tiles that do not fit in the pane's width wrap to a
		// second line, and their values stay whole.
		tiles := make([]core.Node, 0, len(u.Stats))
		for _, st := range u.Stats {
			tiles = append(tiles, core.View{TestID: "usage-" + strings.ToLower(st[0]),
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Padding: core.Symmetric(workspaceui.SpaceS, workspaceui.SpaceM),
					CornerRadius: ui.RadiusControl, BorderWidth: 1},
				StyleFunc: func() core.Style { return core.Style{Background: kit.Panel(), BorderColor: colors.Border()} },
				Children:  []core.Node{caption(st[0]), oneLine(st[1], ui.TypeLabel)}})
		}
		children := []core.Node{core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: workspaceui.SpaceS}, Children: tiles}}
		if g := u.Context; g != nil {
			children = append(children, meter("Context", g.Detail, g.Share, g.Tone))
		}
		if g := u.Budget; g != nil {
			children = append(children, meter("Budget", g.Detail, g.Share, g.Tone))
		}
		if u.Owner {
			text := "Set a budget…"
			if u.Limited {
				text = "Edit budget…"
			}
			children = append(children, row(ui.Button{Text: text, Icon: lucide.Wallet, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: a.on(a.openBudget)}))
		}
		return workspaceui.InspectorGroup("Usage", children...)
	})
}

// subagentLine is what a subagent's row shows.
type subagentLine struct {
	ID                           int
	Name, Asked, Step, Last, Err string
	State                        stepState
}

// subagentsSection lists the subagents the session started.
func (a *App) subagentsSection(cx *core.Scope) core.Node {
	return derive(a, cx, func() []subagentLine {
		out := make([]subagentLine, 0, len(a.view.Subagents))
		for _, sa := range a.view.Subagents {
			l := subagentLine{ID: sa.ConversationID, Name: sa.Name, Step: a.lastStep(sa.ConversationID), Err: sa.Error, State: stepDone}
			if sa.Asked != "" {
				l.Asked = truncate(firstLine(sa.Asked), 70)
			}
			if session := a.byID[sa.ConversationID]; session != nil && session.UpdatedAt > 0 {
				l.Last = "Last activity " + ago(a.opts.Now(), session.UpdatedAt.Time())
			}
			switch {
			case sa.Busy:
				l.State = stepRunning
			case sa.Failed:
				l.State = stepFailed
			case sa.Stopped:
				l.State = stepSkipped
			}
			out = append(out, l)
		}
		return out
	}, func(cx *core.Scope, lines []subagentLine) core.Node {
		if len(lines) == 0 {
			return nil
		}
		rows := make([]core.Node, 0, len(lines)+1)
		rows = append(rows, row(core.Text{Content: "Subagents", Style: ui.TypeLabel.Merge(core.Style{FlexGrow: 1}), Role: core.RoleHeader},
			pill(fmt.Sprint(len(lines)), workspaceui.Neutral)))
		for _, l := range lines {
			rows = append(rows, a.subagentRow(cx, l))
		}
		return core.View{TestID: "inspector-subagents", Style: core.Style{Gap: workspaceui.SpaceXS}, Children: rows}
	})
}

// subagentRow is a subagent of the session: what it was asked, its last
// step and activity, and its state; a press opens it.
func (a *App) subagentRow(cx *core.Scope, l subagentLine) core.Node {
	colors := ui.ColorsOf(cx)
	text := []core.Node{oneLine(l.Name, ui.TypeLabel)}
	if l.Asked != "" {
		text = append(text, oneLine(l.Asked, ui.TypeCaption))
	}
	if l.Step != "" {
		text = append(text, caption(l.Step))
	}
	if l.Last != "" {
		text = append(text, muted(cx, l.Last))
	}
	id := l.ID
	return base.Button{Label: "Open subagent " + l.Name, TestID: fmt.Sprintf("subagent-%d", id), OnPress: func(core.PressEvent) { a.open(id); a.changed() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, Padding: core.Symmetric(workspaceui.SpaceXS, workspaceui.SpaceS),
			CornerRadius: ui.RadiusControl, Cursor: core.CursorPointer},
		StyleFunc: func() core.Style {
			return core.Style{FocusVisible: ui.FocusRing(cx, -2), Hover: &core.Style{Background: colors.Hover()}}
		},
		Children: []core.Node{
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: text},
			inspectorStepMark(cx, l.State, l.Err),
		}}
}

// inspectorStepMark is a step's state as a small mark: a spinner while it
// runs, else an icon in its tone; tip, when set, is its tooltip.
func inspectorStepMark(cx *core.Scope, st stepState, tip string) core.Node {
	colors := ui.ColorsOf(cx)
	var mark core.Node
	switch st {
	case stepRunning:
		mark = ui.Spinner{Size: markSize, Label: "Working"}
	case stepFailed:
		mark = ui.Icon(lucide.CircleX, markSize, colors.Danger)
	case stepSkipped:
		mark = ui.Icon(lucide.CircleMinus, markSize, colors.Muted)
	default:
		mark = ui.Icon(lucide.CircleCheck, markSize, colors.Up)
	}
	if tip == "" {
		return mark
	}
	return ui.Tooltip{Text: tip, Trigger: mark}
}

// meter is a labeled bar filled to share (0 to 1).
func meter(label, detail string, share float64, tone workspaceui.Tone) core.Node {
	share = max(0, min(1, share))
	variant := ui.MeterAccent
	switch tone {
	case workspaceui.Warning:
		variant = ui.MeterWarn
	case workspaceui.Danger:
		variant = ui.MeterDanger
	case workspaceui.Success:
		variant = ui.MeterUp
	case workspaceui.Neutral:
		variant = ui.MeterNeutral
	}
	return core.View{TestID: "meter-" + strings.ToLower(label), Style: core.Style{Gap: workspaceui.SpaceXS}, Children: []core.Node{
		row(core.Text{Content: label, Style: ui.TypeLabel.Merge(core.Style{FlexGrow: 1})}, caption(detail)),
		ui.Meter{Value: func() float64 { return share }, Variant: variant},
	}}
}

// cheatSheet fills the inspector while no session is open: the keys
// that make Pocket fast.
func (a *App) cheatSheet(cx *core.Scope) core.Node {
	shortcuts := [][2]string{
		{"Cmd 1 … 8", "Inbox, In motion, Team, Shift board, Numbers, Wiki, Artifacts, Terminal"},
		{"Cmd Shift T", "New terminal, in the open session's folder"},
		{"J / K", "Next / previous in the Inbox"},
		{"1 … 6", "Answer a decision with that option"},
		{"Cmd K", "Everything: commands, sessions, agents"},
		{"Cmd P", "Go to a session"},
		{"Cmd Shift A", "Next session that needs you"},
		{"Cmd N", "New session"},
		{"Cmd ,", "Settings"},
		{"Cmd Shift D", "Do not disturb"},
		{"Enter", "Send · Shift Enter for a new line"},
		{"Cmd Enter", "Steer a run that is working"},
		{"Esc", "Stop the run"},
		{"Alt Y / Alt N", "Allow / deny the waiting call"},
		{"@name", "Give a named agent a task"},
		{"/", "Commands, templates and skills"},
	}
	rows := []core.Node{core.Text{Content: "Keys", Style: ui.TypeLabel, Role: core.RoleHeader}}
	for _, k := range shortcuts {
		var caps []core.Node
		for _, key := range strings.Fields(keys(k[0])) {
			caps = append(caps, ui.Badge{Text: key})
		}
		rows = append(rows, core.View{Style: core.Style{Gap: workspaceui.SpaceXS, AlignItems: core.AlignStart}, Children: []core.Node{
			wrapRow(caps...), caption(k[1]),
		}})
	}
	return core.View{TestID: "cheat-sheet", Style: core.Style{Gap: workspaceui.SpaceM}, Children: rows}
}

// sessionCard is a session on an agent's page: its title and state, what
// it waits on or why it failed, and where it runs; a press opens it.
func (a *App) sessionCard(cx *core.Scope, s *pocket.Session) core.Node {
	type look struct {
		Title, Agent, Line, Meta string
		State                    state
		Approval                 bool
	}
	id := s.ID
	return derive(a, cx, func() look {
		s := a.byID[id]
		if s == nil {
			return look{}
		}
		c := look{Title: s.DisplayTitle(), State: a.stateOf(s)}
		if p := a.agentOf(s); p != nil {
			c.Agent = p.ID
		}
		if c.State == stateWaiting && s.Approval != nil {
			what := s.Approval.Tool + ": " + s.Approval.Subject
			if s.Approval.Form {
				what = "Asks: " + s.Approval.Subject
			}
			c.Line, c.Approval = truncate(firstLine(what), 160), true
		} else if c.State == stateFailed && s.Failure != "" {
			c.Line = truncate(s.Failure, 160)
		}
		meta := []string{a.homePath(s.Cwd)}
		if s.Model != "" {
			meta = append(meta, s.Model)
		}
		if s.Subagents != nil && s.Subagents.Working > 0 {
			meta = append(meta, plural(s.Subagents.Working, "subagent", "subagents"))
		}
		c.Meta = strings.Join(meta, " · ")
		return c
	}, func(cx *core.Scope, c look) core.Node {
		if c.Title == "" {
			return nil
		}
		colors, kit := ui.ColorsOf(cx), workspaceui.ColorsOf(cx)
		var head []core.Node
		if c.Agent != "" {
			head = append(head, a.agentAvatar(cx, c.Agent, avatarCard))
		}
		head = append(head, core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{oneLine(c.Title, ui.TypeLabel)}})
		switch c.State {
		case stateWorking:
			head = append(head, ui.Spinner{Size: markSize, Label: "Working"})
		case stateFailed:
			head = append(head, pill("failed", workspaceui.Danger))
		case stateLimited:
			head = append(head, pill("limited", workspaceui.Warning))
		}
		children := []core.Node{row(head...)}
		switch {
		case c.Line != "" && c.Approval:
			children = append(children, oneLine(c.Line, ui.TypeBody))
		case c.Line != "":
			children = append(children, core.Text{Content: c.Line, MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Danger)})
		}
		children = append(children, oneLine(c.Meta, ui.TypeCaption))
		waiting := c.State == stateWaiting
		return base.Button{Label: "Open " + c.Title, TestID: fmt.Sprintf("session-card-%d", id), OnPress: func(core.PressEvent) { a.open(id); a.changed() },
			Style: core.Style{Gap: workspaceui.SpaceXS, Padding: core.All(workspaceui.SpaceM), CornerRadius: ui.RadiusCard, BorderWidth: 1, Cursor: core.CursorPointer},
			StyleFunc: func() core.Style {
				if waiting {
					return core.Style{Background: kit.Fill(workspaceui.Warning), BorderColor: kit.Line(workspaceui.Warning), FocusVisible: ui.FocusRing(cx, 2)}
				}
				return core.Style{Background: kit.Panel(), BorderColor: colors.Border(), FocusVisible: ui.FocusRing(cx, 2),
					Hover: &core.Style{Background: colors.Hover()}}
			},
			Children: children}
	})
}

// agentPane is the middle pane for a named agent: who they are, what
// they work on, what they remember, and a field to give them a task.
func (a *App) agentPane(cx *core.Scope, id string) core.Node {
	if a.agentDraft.agent != id || a.agentDraft.task == nil {
		a.agentDraft = agentTask{agent: id, task: core.NewSignal(a.ui.cx, ""), repo: core.NewSignal(a.ui.cx, "Default place")}
	}
	return derive(a, cx, func() bool { return a.team.agent(id) != nil }, func(cx *core.Scope, found bool) core.Node {
		if !found {
			return empty(lucide.Bot, "No such agent", "The team's roster no longer has "+id+".")
		}
		return ui.ScrollView{TestID: "agent-page", Style: ui.FillRest, Children: []core.Node{
			core.View{Style: core.Style{AlignItems: core.AlignCenter, Padding: core.All(workspaceui.SpaceXL)}, Children: []core.Node{
				core.View{Style: core.Style{MaxWidth: core.Pt(agentPageWidth), Width: core.Pct(100), Gap: workspaceui.SpaceL}, Children: []core.Node{
					a.agentHead(cx, id),
					a.supervisorDoor(cx, id, false),
					a.agentTaskCard(cx, id),
					a.agentSessions(cx, id),
					a.agentLessons(cx, id),
					a.agentPlaces(cx, id),
					a.agentSoul(cx, id),
				}},
			}},
		}}
	})
}

// agentHead is the agent's avatar, name, role and model.
func (a *App) agentHead(cx *core.Scope, id string) core.Node {
	type head struct{ Name, Meta string }
	return derive(a, cx, func() head {
		p := a.team.agent(id)
		if p == nil {
			return head{}
		}
		meta := []string{roleTitle(p.Role)}
		if p.Model != "" {
			meta = append(meta, p.Model)
		}
		return head{p.Name, strings.Join(meta, " · ")}
	}, func(cx *core.Scope, h head) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceL}, Children: []core.Node{
			a.agentAvatar(cx, id, avatarPage),
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: workspaceui.SpaceXS}, Children: []core.Node{
				core.Text{Content: h.Name, Style: ui.TypeHeading, Role: core.RoleHeader}, muted(cx, h.Meta),
			}},
		}}
	})
}

// agentSessions are the agent's open sessions, the first 12 of them.
func (a *App) agentSessions(cx *core.Scope, id string) core.Node {
	type list struct {
		Name string
		IDs  []int
		More int
	}
	return derive(a, cx, func() list {
		l := list{Name: a.agentName(id)}
		sessions := a.sessionsOf(id)
		for i, s := range sessions {
			if i == 12 {
				l.More = len(sessions) - 12
				break
			}
			l.IDs = append(l.IDs, s.ID)
		}
		return l
	}, func(cx *core.Scope, l list) core.Node {
		children := []core.Node{row(title("Sessions"), pill(fmt.Sprint(len(l.IDs)+l.More), workspaceui.Neutral))}
		if len(l.IDs) == 0 {
			children = append(children, muted(cx, l.Name+" has no open sessions."))
		}
		for _, sid := range l.IDs {
			if s := a.byID[sid]; s != nil {
				children = append(children, a.sessionCard(cx, s))
			}
		}
		if l.More > 0 {
			children = append(children, caption(fmt.Sprintf("and %d more", l.More)))
		}
		return core.View{TestID: "agent-sessions", Style: core.Style{Gap: workspaceui.SpaceS}, Children: children}
	})
}

// agentPlaces are the agent's home, workspace and repositories.
func (a *App) agentPlaces(cx *core.Scope, id string) core.Node {
	return derive(a, cx, func() []fact {
		p := a.team.agent(id)
		if p == nil {
			return nil
		}
		var places []fact
		if p.Home != "" {
			places = append(places, fact{Key: "Home", Value: a.homePath(p.Home), Mono: true})
		}
		if p.Workspace != "" {
			places = append(places, fact{Key: "Workspace", Value: a.homePath(p.Workspace), Mono: true})
		}
		for _, r := range sortedRepos(p) {
			places = append(places, fact{Key: r, Value: a.homePath(p.Repositories[r]), Mono: true})
		}
		return places
	}, func(cx *core.Scope, places []fact) core.Node {
		if len(places) == 0 {
			return nil
		}
		return core.View{TestID: "agent-places", Style: core.Style{Gap: workspaceui.SpaceS}, Children: []core.Node{title("Places"), card(factRows(places))}}
	})
}

// agentSoul is the profile the agent works from, folded until opened.
func (a *App) agentSoul(cx *core.Scope, id string) core.Node {
	type soul struct{ Name, Text string }
	return derive(a, cx, func() soul {
		p := a.team.agent(id)
		if p == nil || strings.TrimSpace(p.Instructions) == "" {
			return soul{}
		}
		return soul{p.Name, p.Instructions}
	}, func(cx *core.Scope, s soul) core.Node {
		if s.Text == "" {
			return nil
		}
		key := "soul:" + id
		return card(ui.Collapsible{TestID: "agent-soul", Variant: ui.CollapsibleArrowLeft,
			Open: follow(a, func() bool { return a.tr.open[key] }),
			OnOpenChange: func(open bool) {
				if a.tr.open == nil {
					a.tr.open, a.tr.closed = map[string]bool{}, map[string]bool{}
				}
				a.tr.open[key] = open
				a.changed()
			},
			Trigger: []core.Node{row(ui.Icon(lucide.Bot, markSize, ui.ColorsOf(cx).Accent), core.View{Style: core.Style{FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
				strong("Soul and responsibilities"), caption("The profile " + s.Name + " works from"),
			}})},
			Content: a.markdown(s.Text)})
	})
}

// sortedRepos are an agent's repositories by name.
func sortedRepos(p *pocket.Persona) []string {
	repos := make([]string, 0, len(p.Repositories))
	for r := range p.Repositories {
		repos = append(repos, r)
	}
	slices.Sort(repos)
	return repos
}

// agentTaskCard gives a named agent a task: a linked session in one of
// their places, started from the supervisor's session when there is one.
func (a *App) agentTaskCard(cx *core.Scope, id string) core.Node {
	d := &a.agentDraft
	name := a.textOf(func() string { return a.agentName(id) })
	options := follow(a, func() []ui.Option[string] {
		out := []ui.Option[string]{{Value: "Default place", Label: "Default place"}}
		p := a.team.agent(id)
		if p == nil {
			return out
		}
		if p.Home != "" {
			out = append(out, ui.Option[string]{Value: "home", Label: "home"})
		}
		for _, r := range sortedRepos(p) {
			out = append(out, ui.Option[string]{Value: r, Label: r})
		}
		return out
	})
	ready := func() bool { return strings.TrimSpace(d.task.Get()) != "" && a.taskSource() != 0 }
	start := func() {
		source, p := a.taskSource(), a.team.agent(id)
		task := strings.TrimSpace(d.task.GetUntracked())
		if source == 0 || p == nil || task == "" {
			return
		}
		repo := d.repo.GetUntracked()
		if repo == "Default place" {
			repo = ""
		}
		a.startAgentTask(source, p, task, repo, "")
		d.task.Set("")
	}
	return core.View{TestID: "agent-task", Style: core.Style{Gap: workspaceui.SpaceS, Padding: core.All(workspaceui.SpaceM), CornerRadius: ui.RadiusCard, BorderWidth: 1},
		StyleFunc: func() core.Style {
			return core.Style{Background: workspaceui.ColorsOf(cx).Panel(), BorderColor: ui.ColorsOf(cx).Border()}
		},
		Children: []core.Node{
			core.Text{ContentFunc: func() string { return "Give " + name() + " a task" }, Style: ui.TypeLabel},
			ui.Input{Multiline: true, Label: "Task", TestID: "agent-task-text", Value: d.task.Get, OnChange: d.task.Set,
				PlaceholderFunc: func() string {
					return "What should " + name() + " do? It starts as a linked session in its own worktree."
				}},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, Wrap: core.Wrap}, Children: []core.Node{
				core.Show{When: func() bool { return len(options()) > 1 }, Then: func(*core.Scope) core.Node {
					return ui.Select[string]{Label: "Where", TestID: "agent-task-where", OptionsFunc: options, Value: d.repo.Get, OnChange: d.repo.Set}
				}},
				ui.Spacer{},
				core.Show{When: follow(a, func() bool { return a.taskSource() == 0 }), Then: func(cx *core.Scope) core.Node {
					return muted(cx, "Open a session first: the task links to it.")
				}},
				ui.Button{Text: "Start", Variant: ui.ButtonPrimary, Disabled: follow(a, func() bool { return !ready() }), OnPress: a.on(start)},
			}},
		}}
}
