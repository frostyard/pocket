package main

import (
	"fmt"
	"path/filepath"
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

// The shell: the kit's three panes. The navigation holds the places, the
// team, the pinned and recent sessions; the content shows the place,
// session, agent or plan chosen; the right panel its details. The
// navigation's foot says where Pocket is connected and leads to Settings.

// shellView draws the signed-in window.
func (a *App) shellView(cx *core.Scope) core.Node {
	widths := workspaceui.PaneWidths{
		Navigation: core.Points(a.settings.Widths["sessions"]),
		Inspector:  core.Points(a.settings.Widths["inspector"]),
		Auxiliary:  core.Points(a.settings.Widths["activity"]),
	}
	inspectorOpen := a.settings.Collapsed == nil || !a.settings.Collapsed["inspector"]
	a.bindShellKeys(cx)
	// The navigation builds its rows again only when rows come, go or
	// fold: a row's counts and state follow the App inside the row, so an
	// event from the server leaves the rows, and a row's open menu, be.
	nav := core.NewMemoFunc(cx, func() sidebarBuild {
		a.revision()
		s := a.sidebarSections()
		return sidebarBuild{key: sidebarKey(s), sections: s}
	}, func(x, y sidebarBuild) bool { return x.key == y.key })
	// Each row asks whether it is the one chosen: a memo answers them
	// all, and tells them only when the choice changes.
	selected := core.NewMemo(cx, follow(a, a.sidebarSelected))
	return workspaceui.Shell{
		Brand:         "Pocket",
		Actions:       []core.Node{a.toolbar(cx)},
		SidebarHeader: []core.Node{a.sidebarHeader(cx)},
		SidebarFooter: []core.Node{a.sidebarFoot(cx)},
		Sections:      func() []ui.SidebarSection { return nav.Get().sections },
		Selected:      selected.Get,
		Navigate:      func(id string) { a.navigate(id); a.changed() },
		Disclose:      a.disclose,
		Header:        []core.Node{core.Dynamic(func(cx *core.Scope) core.Node { a.ui.place.Get(); return a.mainBar(cx) })},
		Content:       []core.Node{core.Dynamic(func(cx *core.Scope) core.Node { return a.mainPane(cx, a.ui.place.Get()) })},
		Inspector: &workspaceui.Inspector{Icon: lucide.PanelRight, Title: "Details", Open: inspectorOpen,
			Content: a.inspectorView,
			OnOpenChange: func(open bool) {
				if a.settings.Collapsed == nil {
					a.settings.Collapsed = map[string]bool{}
				}
				a.settings.Collapsed["inspector"] = !open
				a.saveSettings()
			}},
		Auxiliary: &workspaceui.Inspector{Icon: lucide.Activity, Title: "Activity", Content: a.activityView},
		Widths:    widths,
		OnWidthsChange: func(w workspaceui.PaneWidths) {
			if a.settings.Widths == nil {
				a.settings.Widths = map[string]float32{}
			}
			a.settings.Widths["sessions"] = float32(w.Navigation)
			a.settings.Widths["inspector"] = float32(w.Inspector)
			a.settings.Widths["activity"] = float32(w.Auxiliary)
			a.saveSettings()
		},
	}
}

// mainPane draws what the place key names.
func (a *App) mainPane(cx *core.Scope, key string) core.Node {
	switch {
	case strings.HasPrefix(key, "p:"):
		return a.planPane(cx)
	case strings.HasPrefix(key, "a:"):
		return a.agentPane(cx, keyAgent(key))
	case isSessionKey(key):
		return a.conversationPane(cx)
	}
	switch key {
	case "x:motion":
		return a.motionPane(cx)
	case "x:board":
		return a.boardPane(cx)
	case "x:numbers":
		return a.numbersPane(cx)
	case "x:team":
		return a.teamPane(cx)
	case "x:wiki":
		return a.wikiPane(cx)
	case "x:artifacts":
		return a.artifactsPane(cx)
	case "x:terminal":
		return a.terminalPane(cx)
	}
	return a.inboxPane(cx)
}

// mainBar is the head of the content: the place's name, or the session's
// title and where it runs, with its actions.
func (a *App) mainBar(cx *core.Scope) core.Node {
	key := a.placeKey()
	switch {
	case strings.HasPrefix(key, "a:"):
		return barTitle(a.textOf(func() string {
			if p := a.team.agent(keyAgent(key)); p != nil {
				return p.Name
			}
			return "Agent"
		}))
	case !isSessionKey(key):
		return barTitle(a.textOf(a.placeTitle))
	}
	return a.sessionBar(cx)
}

// sessionTitle is the title of the session shown.
func (a *App) sessionTitle() string {
	v := a.view
	s := a.byID[a.current]
	title := v.Conversation.Title
	if title == "" && s != nil {
		title = s.DisplayTitle()
	}
	if v.Conversation.Kind == "subagent" && v.Conversation.SubagentName != "" {
		title = v.Conversation.SubagentName + " · " + firstNonEmpty(title, "subagent")
	}
	return firstNonEmpty(title, "Session")
}

// sessionMeta is the line under the session's title: its agent, folder and
// branch.
func (a *App) sessionMeta() string {
	v := a.view
	s := a.byID[a.current]
	var meta []string
	if p := a.agentOf(s); p != nil {
		meta = append(meta, p.Name)
	}
	if cwd := firstNonEmpty(v.Agent.Cwd, v.Conversation.Cwd); cwd != "" {
		meta = append(meta, a.homePath(cwd))
	}
	if v.Branch != nil && v.Branch.Branch != "" {
		meta = append(meta, v.Branch.Branch)
	}
	return strings.Join(meta, " · ")
}

// sessionBar is the head of a session: its title and place, Stop while it
// runs, Pin, and its menu.
func (a *App) sessionBar(cx *core.Scope) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
		core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
			core.Text{ContentFunc: a.textOf(a.sessionTitle), MaxLines: 1, Style: ui.TypeTitle},
			core.Text{ContentFunc: a.textOf(a.sessionMeta), MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(ui.ColorsOf(cx).Muted)},
		}},
		core.Show{When: follow(a, func() bool { return a.view.Live.Busy }), Then: func(*core.Scope) core.Node {
			return ui.IconButton{Icon: lucide.CircleStop, Label: "Stop the run (Esc)", OnPress: a.on(a.stop)}
		}},
		ui.IconButton{Icon: lucide.Pin, LabelFunc: a.textOf(func() string {
			if a.pinned(a.current) {
				return "Unpin"
			}
			return "Pin"
		}), OnPress: a.on(func() { a.togglePin(a.current) })},
		a.sessionToolsMenu(cx),
	}}
}

// toolbar is the shell's end of the toolbar: Activity and the palette.
func (a *App) toolbar(cx *core.Scope) core.Node {
	wide := core.NewMemo(cx, func() bool { return cx.Env().Window().Width >= 900 })
	return core.Dynamic(func(*core.Scope) core.Node {
		var find core.Node = ui.IconButton{Icon: lucide.Search, Label: "Search or run a command", OnPress: a.showPalette}
		if wide.Get() {
			find = ui.SidebarButton{Text: "Search or run a command", Icon: lucide.Search, Shortcut: "mod+k", Variant: ui.SidebarButtonField, OnPress: a.showPalette}
		}
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, FlexShrink: 0}, Children: []core.Node{
			ui.Toolbar{Label: "Window", Children: []core.Node{
				ui.ToolbarGroup{Label: "Session", Children: []core.Node{
					ui.IconButton{Icon: lucide.Plus, Label: "New session (" + keys("Cmd N") + ")", OnPress: a.on(a.newSessionHere)},
				}},
			}},
			find,
		}}
	})
}

// sidebarHeader is the navigation's head: a field that finds sessions.
func (a *App) sidebarHeader(cx *core.Scope) core.Node {
	filter := core.NewSignal(cx, a.filter)
	return workspaceui.SearchField{Placeholder: "Find a session", Value: filter.Get, OnChange: func(s string) {
		filter.Set(s)
		a.filter = s
		a.changed()
	}}
}

// sidebarFoot is the navigation's foot: the server and the state of the
// link, and the way to Settings.
func (a *App) sidebarFoot(cx *core.Scope) core.Node {
	return derive(a, cx, func() connection { c := a.conn; c.OnRetry = nil; return c }, func(cx *core.Scope, c connection) core.Node {
		tone := workspaceui.Success
		text := c.Host
		switch c.State {
		case connConnecting:
			tone, text = workspaceui.Warning, "Connecting · "+c.Host
		case connReconnecting:
			tone, text = workspaceui.Warning, "Reconnecting · "+c.Host
		}
		children := []core.Node{workspaceui.ConnectionItem{Tone: tone, Text: func() string { return text }}, ui.Spacer{}}
		if c.State != connConnected {
			children = append(children, ui.IconButton{Icon: lucide.RefreshCw, Label: "Connect now", OnPress: a.on(a.reconnectNow)})
		}
		children = append(children, ui.IconButton{Icon: lucide.Settings, Label: "Settings (" + keys("Cmd ,") + ")", OnPress: a.on(func() { a.openSettings("") })})
		return core.View{Style: core.Style{Width: core.Pct(100), Gap: workspaceui.SpaceXS}, Children: []core.Node{a.quietItem(cx),
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Width: core.Pct(100)}, Children: children}}}
	})
}

// sidebarSelected is the key of the navigation's chosen row.
func (a *App) sidebarSelected() string {
	if a.current != 0 {
		return sessionKey(a.current)
	}
	if strings.HasPrefix(a.selected, "p:") {
		return "x:motion"
	}
	return firstNonEmpty(a.selected, "x:inbox")
}

// navigate goes where a row of the navigation leads.
func (a *App) navigate(key string) {
	switch {
	case strings.HasPrefix(key, "x:"):
		a.goPlace(key)
	case isSessionKey(key):
		a.open(keySession(key))
	case strings.HasPrefix(key, "a:"):
		a.openAgent(keyAgent(key))
	}
}

// disclose folds and unfolds a row with rows under it, without going there.
func (a *App) disclose(key string) bool {
	k, ok := strings.CutPrefix(key, "fold:")
	if !ok {
		return false
	}
	if a.ui.expanded == nil {
		a.ui.expanded = map[string]bool{}
	}
	a.ui.expanded[k] = !a.ui.expanded[k]
	a.changed()
	return true
}

// sidebarSections are the navigation: places, the team, pinned sessions,
// and the recent sessions that no other session started (those it started
// nest under it). A filter finds among every session instead.
func (a *App) sidebarSections() []ui.SidebarSection {
	q := strings.ToLower(strings.TrimSpace(a.filter))
	if q != "" {
		var hits []ui.SidebarItem
		for i := range a.sessions {
			s := &a.sessions[i]
			if strings.Contains(strings.ToLower(s.DisplayTitle()+" "+s.Cwd), q) {
				hits = append(hits, a.sessionItem(s, 0)...)
			}
			if len(hits) >= 100 {
				break
			}
		}
		sec := ui.SidebarSection{Title: "Sessions", Items: hits, TestID: "found"}
		if len(hits) == 0 {
			sec.Note = core.Text{Content: "No session matches", Style: ui.TypeCaption}
		}
		return []ui.SidebarSection{sec}
	}
	var places []ui.SidebarItem
	for _, key := range a.places() {
		places = append(places, a.placeItem(key))
	}
	out := []ui.SidebarSection{{Title: "Pocket", Items: places, TestID: "places"}}
	if a.team.on && len(a.team.agents) > 0 {
		var agents []ui.SidebarItem
		for _, p := range a.team.agents {
			agents = append(agents, a.agentItem(p)...)
		}
		out = append(out, ui.SidebarSection{Title: "Team", Items: agents, TestID: "agents", Collapsible: true})
	}
	var pins []string
	if p := a.accountPrefs(); p != nil {
		pins = p.Pinned
	}
	var pinned []ui.SidebarItem
	for _, id := range pins {
		if n, err := strconv.Atoi(id); err == nil {
			if s := a.byID[n]; s != nil && !s.Archived {
				pinned = append(pinned, a.sessionItem(s, 0)...)
			}
		}
	}
	if len(pinned) > 0 {
		out = append(out, ui.SidebarSection{Title: "Pinned", Items: pinned, TestID: "pinned", Collapsible: true})
	}
	var recent []ui.SidebarItem
	n := 0
	for i := range a.sessions {
		s := &a.sessions[i]
		if s.Archived || a.pinned(s.ID) || (s.LinkedFrom != nil && a.byID[s.LinkedFrom.ID] != nil) {
			continue
		}
		recent = append(recent, a.sessionItem(s, 0)...)
		if n++; n == 40 {
			break
		}
	}
	sec := ui.SidebarSection{Title: "Recent", Items: recent, TestID: "recent", Collapsible: true}
	if len(recent) == 0 {
		sec.Note = core.Text{Content: "No sessions yet", Style: ui.TypeCaption}
	}
	return append(out, sec)
}

// placeIcons are the places' icons.
var placeIcons = map[string]func() *core.SVG{
	"x:inbox": lucide.Inbox, "x:motion": lucide.Sparkles, "x:team": lucide.Users, "x:board": lucide.Moon,
	"x:numbers": lucide.LayoutGrid, "x:wiki": lucide.BookOpen, "x:artifacts": lucide.Shapes, "x:terminal": lucide.SquareTerminal,
}

// placeNames are the places' names in the navigation.
var placeNames = map[string]string{
	"x:inbox": "Inbox", "x:motion": "In motion", "x:team": "Team", "x:board": "Shift board",
	"x:numbers": "Numbers", "x:wiki": "Wiki", "x:artifacts": "Artifacts", "x:terminal": "Terminal",
}

// placeItem is one of the window's places, with its count.
func (a *App) placeItem(key string) ui.SidebarItem {
	label := live(func(cx *core.Scope) core.Node {
		return derive(a, cx, func() navCount { return a.placeCount(key) }, func(_ *core.Scope, n navCount) core.Node {
			return workspaceui.NavLabel{Icon: placeIcons[key], Text: placeNames[key], Count: n.Count, Unread: n.Unread}
		})
	})
	return ui.SidebarItem{ID: key, Text: placeNames[key], Content: label, TestID: "place-" + strings.TrimPrefix(key, "x:")}
}

// navCount is a row's count, and whether it counts what waits unread.
type navCount struct {
	Count  int
	Unread bool
}

// placeCount is the count the place key shows in the navigation.
func (a *App) placeCount(key string) navCount {
	var n navCount
	switch key {
	case "x:inbox":
		n.Count, n.Unread = a.inboxCount(), true
	case "x:motion":
		for i := range a.sessions {
			if a.stateOf(&a.sessions[i]) == stateWorking {
				n.Count++
			}
		}
	case "x:board":
		if b := a.desk.board; b != nil {
			for _, r := range b.Rows {
				if r.State == "picked" {
					n.Count++
				}
			}
		}
	case "x:team":
		n.Count, n.Unread = len(a.waitingLessons()), true
	case "x:terminal":
		n.Count = a.liveTerminals()
	}
	return n
}

// agentItem is a named agent, and under it, while unfolded, its sessions.
// Its arrow folds and unfolds them; the row itself goes to its page.
func (a *App) agentItem(p pocket.Persona) []ui.SidebarItem {
	key := agentKey(p.ID)
	id, name := p.ID, p.Name
	sessions := a.sessionsOf(p.ID)
	open := a.ui.expanded[key]
	branch := len(sessions) > 0
	label := live(func(cx *core.Scope) core.Node {
		working := derive(a, cx, func() int {
			n := 0
			for _, s := range a.sessionsOf(id) {
				if a.stateOf(s) == stateWorking {
					n++
				}
			}
			return n
		}, func(_ *core.Scope, n int) core.Node {
			return workspaceui.NavLabel{Icon: lucide.Bot, Text: name, Count: n}
		})
		fold := a.disclosure(cx, key, "agent-"+id, name+"’s sessions", branch, open)
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceXS, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)},
			Children: []core.Node{fold, core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{working}}}}
	})
	item := ui.SidebarItem{ID: key, Text: name, Content: label, TestID: "agent-" + id}
	if branch {
		item.Expanded = func() bool { return open }
		item.Menu = []core.Node{ui.MenuItem{Text: map[bool]string{true: "Fold its sessions", false: "Show its sessions"}[open], OnSelect: func() { a.disclose("fold:" + key) }}}
	}
	out := []ui.SidebarItem{item}
	if open {
		for i, s := range sessions {
			if i == 30 {
				break
			}
			out = append(out, a.sessionItem(s, 1)...)
		}
	}
	return out
}

// sessionItem is a session's row, and under it, while unfolded, the
// sessions it started. Its arrow folds and unfolds them.
func (a *App) sessionItem(s *pocket.Session, depth int) []ui.SidebarItem {
	key := sessionKey(s.ID)
	id := s.ID
	kids := a.children(s.ID)
	open := a.ui.expanded[key]
	branch := len(kids) > 0
	label := live(func(cx *core.Scope) core.Node {
		return derive(a, cx, func() sessionRow {
			if s := a.byID[id]; s != nil {
				return a.sessionRowOf(s)
			}
			return sessionRow{}
		}, func(cx *core.Scope, row sessionRow) core.Node {
			fold := a.disclosure(cx, key, "session-"+strconv.Itoa(id), "the sessions it started", branch, open)
			return sessionLabel{row: row, depth: depth, fold: fold}
		})
	})
	item := ui.SidebarItem{ID: key, Text: s.DisplayTitle(), TestID: "session-" + strconv.Itoa(id), Content: label, Menu: a.sessionMenu(s)}
	if branch {
		item.Expanded = func() bool { return open }
	}
	out := []ui.SidebarItem{item}
	if open && depth < 3 {
		for i, k := range kids {
			if i == 30 {
				break
			}
			out = append(out, a.sessionItem(k, depth+1)...)
		}
	}
	return out
}

// The geometry of a row's arrow.
const (
	disclosureSlot core.Points = 16
	disclosureIcon core.Points = 14
)

// disclosure is a row's arrow: a press shows or hides the rows under it,
// what, without going to the row. A row with nothing under it keeps the
// arrow's room, so the icons of a list line up.
func (a *App) disclosure(cx *core.Scope, key, testID, what string, branch, open bool) core.Node {
	slot := core.Style{Width: core.Pt(disclosureSlot), FlexShrink: 0, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
	if !branch {
		return core.View{Style: slot}
	}
	icon, label := lucide.ChevronRight, "Show "+what
	switch {
	case open:
		icon, label = lucide.ChevronDown, "Hide "+what
	case cx.Env().RTL():
		icon = lucide.ChevronLeft
	}
	slop := core.Edges{Top: workspaceui.SpaceXS, Right: workspaceui.SpaceXS, Bottom: workspaceui.SpaceXS, Left: workspaceui.SpaceXS}
	return base.Button{Label: label, TestID: "fold-" + testID, Expanded: func() bool { return open }, NoFocus: true, HitSlop: slop,
		OnPress: func(core.PressEvent) { a.disclose("fold:" + key) },
		Style:   slot, Children: []core.Node{ui.Icon(icon, disclosureIcon, ui.ColorsOf(cx).Muted)}}
}

// live is a node drawn by a function, which follows what it reads: a
// navigation row's content, kept while the rows stay.
type live func(cx *core.Scope) core.Node

func (l live) Render(cx *core.Scope) core.Node { return l(cx) }

// sidebarBuild is the navigation's sections and what keeps them: rows
// built again only when key changes.
type sidebarBuild struct {
	key      string
	sections []ui.SidebarSection
}

// sidebarKey says which rows the sections hold: their sections, ids,
// texts and folds, and nothing a row follows by itself.
func sidebarKey(sections []ui.SidebarSection) string {
	var b strings.Builder
	for _, sec := range sections {
		fmt.Fprintf(&b, "§%s|%s|%t|%t\n", sec.Title, sec.TestID, sec.Collapsible, sec.Note != nil)
		for _, it := range sec.Items {
			fold := "-"
			if it.Expanded != nil {
				fold = strconv.FormatBool(it.Expanded())
			}
			fmt.Fprintf(&b, "%s|%s|%s|%d\n", it.ID, it.Text, fold, len(it.Menu))
		}
	}
	return b.String()
}

// sessionMenu is a session row's context menu.
func (a *App) sessionMenu(s *pocket.Session) []core.Node {
	id := s.ID
	items := []core.Node{
		ui.MenuItem{Text: "Open", OnSelect: a.on(func() { a.open(id) })},
		ui.MenuItem{Text: "Rename…", Shortcut: "f2", OnSelect: a.on(func() { a.startRename(id) })},
		ui.MenuItem{Text: "Pinned", Checked: func() bool { a.revision(); return a.pinned(id) }, OnSelect: a.on(func() { a.togglePin(id) })},
		ui.MenuItem{Text: "Mark as read", OnSelect: a.on(func() { a.markSeen(id) })},
	}
	if len(a.children(id)) > 0 {
		items = append(items, ui.MenuItem{Text: "Show the sessions it started", Checked: func() bool { a.revision(); return a.ui.expanded[sessionKey(id)] },
			OnSelect: func() { a.disclose("fold:" + sessionKey(id)) }})
	}
	return append(items, ui.MenuSeparator{}, ui.MenuItem{Text: "Archive", Variant: ui.MenuItemDanger, OnSelect: a.on(func() { a.archive(id, true) })})
}

// sessionRow is what a session's row says, as a plain value.
type sessionRow struct {
	title, tag, alert, count string
	tone                     workspaceui.Tone
	busy, dim, waiting       bool
	spoken                   string
}

// sessionRowOf says what session s's row shows, as the MyGo client's
// sessionRow did.
func (a *App) sessionRowOf(s *pocket.Session) sessionRow {
	row := sessionRow{title: s.DisplayTitle()}
	if p := a.agentOf(s); p != nil {
		if fields := strings.Fields(p.Name); !strings.HasPrefix(s.Title, p.Name) && (len(fields) == 0 || !strings.HasPrefix(s.Title, fields[0])) {
			row.tag = p.Name
		}
	} else if s.Cwd != "" && s.LinkedFrom == nil {
		row.tag = filepath.Base(s.Cwd)
	}
	switch a.stateOf(s) {
	case stateWaiting:
		row.waiting = true
		n := 1
		if s.Approval != nil && s.Approval.Count > 0 {
			n = s.Approval.Count
		}
		row.count, row.tone = strconv.Itoa(n), workspaceui.Warning
		if s.Approval != nil {
			row.spoken = "waits for you: " + s.Approval.Tool + " " + s.Approval.Subject
		}
	case stateLimited:
		row.alert = "Waiting for a usage limit until " + s.Limited.Time().Local().Format("15:04")
	case stateWorking:
		row.busy = true
		if s.Subagents != nil && s.Subagents.Working > 0 {
			row.count = strconv.Itoa(s.Subagents.Working)
			row.spoken = fmt.Sprintf("working, %d subagents", s.Subagents.Working)
		}
	case stateFailed:
		row.alert = firstNonEmpty(s.Failure, "Failed")
	case stateFresh:
		row.count, row.tone = "new", workspaceui.Success
		row.spoken = "finished, not read"
	default:
		row.dim = a.serverNow().Sub(s.UpdatedAt.Time()) > 7*24*time.Hour
	}
	return row
}

// sessionLabel draws a session's row in the navigation: its state's mark,
// title, tag and count.
type sessionLabel struct {
	row   sessionRow
	depth int
	// fold is the row's arrow, or its room.
	fold core.Node
}

func (l sessionLabel) Render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	r := l.row
	icon := lucide.MessageSquare
	tint := colors.Accent
	switch {
	case r.waiting:
		icon, tint = lucide.Hand, colors.Warn
	case r.busy:
		icon = lucide.Sparkles
	case r.alert != "":
		icon, tint = lucide.CircleAlert, colors.Danger
	}
	title := core.Text{Content: r.title, MaxLines: 1, Style: ui.TypeBody.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)})}
	if r.dim {
		title.StyleFunc = ui.Colored(colors.Muted)
	}
	children := []core.Node{
		core.Icon{SVG: icon(), Style: core.Style{Width: core.Pt(16), Height: core.Pt(16), FlexShrink: 0}, StyleFunc: func() core.Style { return core.Style{Color: tint()} }},
		title,
	}
	if l.fold != nil {
		children = append([]core.Node{l.fold}, children...)
	}
	if r.tag != "" {
		children = append(children, core.Text{Content: r.tag, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FlexShrink: 2, MinWidth: core.Pt(0), MaxWidth: core.Pct(40)}), StyleFunc: ui.Colored(colors.Muted)})
	}
	if r.busy && r.count == "" {
		children = append(children, ui.Spinner{Size: 12})
	}
	if r.count != "" {
		variant := ui.BadgeNeutral
		switch r.tone {
		case workspaceui.Warning:
			variant = ui.BadgeWarn
		case workspaceui.Success:
			variant = ui.BadgeSuccess
		}
		children = append(children, ui.Badge{Text: r.count, Variant: variant})
	}
	label := r.title
	if r.spoken != "" {
		label += ", " + r.spoken
	}
	if r.alert != "" {
		label += ", " + r.alert
	}
	return core.View{Label: label, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0),
		Padding: core.Edges{Left: workspaceui.Indent(l.depth)}}, Children: children}
}

// showPalette opens the command palette.
func (a *App) showPalette() { a.ui.palette.open.Set(true) }

// barTitle is the title at the head of the content.
func barTitle(text func() string) core.Node {
	return core.Text{ContentFunc: text, MaxLines: 1, Style: ui.TypeTitle.Merge(core.Style{FlexShrink: 1, MinWidth: core.Pt(0)}), Role: core.RoleHeader}
}
