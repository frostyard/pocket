package main

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// The window's commands, their keys and the palette; the dialogs that
// float over the window; the right panel; Activity.

// command is one of the window's commands: in the palette, on its keys.
type command struct {
	id, title, group string
	icon             func() *core.SVG
	// keys is the shortcut ("mod+n"); when is how it fires.
	keys string
	when core.KeyWhen
	// unlisted keeps it out of the palette.
	unlisted bool
	// enabled says whether it runs now, and why not.
	enabled func() (bool, string)
	checked func() bool
	run     func()
}

// palette is the command palette's state.
type palette struct {
	open *core.Signal[bool]
	// sessions opens it on the sessions alone (Go to Session…).
	sessions *core.Signal[bool]
}

func newPalette(cx *core.Scope) *palette {
	return &palette{open: core.NewSignal(cx, false), sessions: core.NewSignal(cx, false)}
}

// commands are the window's commands: the palette lists them, and their
// keys run them (bindKeys).
func (a *App) commands() []command {
	inSession := func() (bool, string) { return a.current != 0, "No session is open" }
	busy := func() (bool, string) { return a.current != 0 && a.view.Live.Busy, "Pi is not working here" }
	waiting := func() (bool, string) {
		for _, ap := range a.view.Approvals {
			if ap.Form == nil {
				return true, ""
			}
		}
		return false, "Nothing waits for an answer here"
	}
	inInbox := func() (bool, string) {
		return a.current == 0 && (a.selected == "" || a.selected == "x:inbox"), "The Inbox is not shown"
	}
	inList := func() (bool, string) {
		if ok, _ := a.inMotion(); ok {
			return true, ""
		}
		return inInbox()
	}
	needs := func(on *bool, why string) func() (bool, string) { return func() (bool, string) { return *on, why } }
	out := []command{
		{id: "new", title: "New Session", group: "Sessions", icon: lucide.Plus, keys: "mod+n", run: a.newSessionHere},
		{id: "inbox", title: "Inbox", group: "Go to", icon: lucide.Inbox, keys: "mod+1", run: func() { a.goPlace("x:inbox") }},
		{id: "motion", title: "In Motion", group: "Go to", icon: lucide.Sparkles, keys: "mod+2", run: func() { a.goPlace("x:motion") }},
		{id: "team", title: "Team", group: "Go to", icon: lucide.Users, keys: "mod+3", enabled: needs(&a.team.on, "This server has no team"), run: func() { a.goPlace("x:team") }},
		{id: "board", title: "Shift Board", group: "Go to", icon: lucide.Moon, keys: "mod+4", enabled: needs(&a.desk.on, "This server has no Desk"), run: func() { a.goPlace("x:board") }},
		{id: "numbers", title: "Numbers", group: "Go to", icon: lucide.LayoutGrid, keys: "mod+5", enabled: needs(&a.desk.on, "This server has no Desk"), run: func() { a.goPlace("x:numbers") }},
		{id: "wiki", title: "Wiki", group: "Go to", icon: lucide.BookOpen, keys: "mod+6", enabled: needs(&a.wiki.on, "This server has no wiki"), run: func() { a.goPlace("x:wiki") }},
		{id: "artifacts", title: "Artifacts", group: "Go to", icon: lucide.Shapes, keys: "mod+7", run: func() { a.goPlace("x:artifacts") }},
		{id: "terminal", title: "Terminal", group: "Go to", icon: lucide.SquareTerminal, keys: "mod+8", enabled: needs(&a.terms.on, "This server has no terminal module"), run: func() { a.goPlace("x:terminal") }},
		{id: "new-terminal", title: "New Terminal", group: "Terminal", icon: lucide.SquareTerminal, keys: "mod+shift+t",
			enabled: func() (bool, string) {
				switch {
				case !a.terms.on:
					return false, "This server has no terminal module"
				case a.liveTerminals() >= 4:
					return false, "The server runs 4 terminals at most"
				}
				return true, ""
			},
			run: func() {
				place := pocket.TerminalPlace{}
				if a.current != 0 {
					place.Session = a.current
				}
				a.newTerminal(place)
			}},
		// J and K step through the list shown: the Inbox's or In motion's.
		{id: "inbox-next", title: "Next in the List", group: "Go to", keys: "j", when: core.KeyNotEditing, unlisted: true, enabled: inList, run: func() { a.moveList(1) }},
		{id: "inbox-prev", title: "Previous in the List", group: "Go to", keys: "k", when: core.KeyNotEditing, unlisted: true, enabled: inList, run: func() { a.moveList(-1) }},
		{id: "motion-filter", title: "Filter In Motion", group: "In Motion", icon: lucide.Search, keys: "/", when: core.KeyNotEditing, enabled: a.inMotion, run: func() {
			if a.motionFilterRef != nil {
				a.motionFilterRef.Focus()
			}
		}},
		{id: "next-waiting", title: "Next Session That Needs You", group: "Go to", icon: lucide.Hand, keys: "mod+shift+a", run: a.nextWaiting},
		{id: "switcher", title: "Go to Session…", group: "Go to", icon: lucide.Search, keys: "mod+p", run: func() { a.ui.palette.sessions.Set(true); a.ui.palette.open.Set(true) }},
		{id: "stop", title: "Stop the Run", group: "Session", icon: lucide.CircleStop, keys: "escape", when: core.KeyNotEditing, enabled: busy, run: a.stop},
		{id: "allow", title: "Allow the Waiting Call", group: "Session", icon: lucide.Check, keys: "alt+y", enabled: waiting, run: func() { a.answerFirst(true) }},
		{id: "deny", title: "Deny the Waiting Call", group: "Session", icon: lucide.X, keys: "alt+n", enabled: waiting, run: func() { a.answerFirst(false) }},
		{id: "focus", title: "Write a Message", group: "Session", icon: lucide.Pencil, keys: "mod+l", enabled: inSession, run: func() { a.focusComposer = true }},
		{id: "pin", title: "Pin the Session", group: "Session", icon: lucide.Pin, enabled: inSession, checked: func() bool { return a.pinned(a.current) }, run: func() { a.togglePin(a.current) }},
		{id: "rename", title: "Rename the Session…", group: "Session", icon: lucide.Pencil, keys: "f2", when: core.KeyNotEditing, enabled: inSession, run: func() { a.startRename(a.current) }},
		{id: "archive", title: "Archive the Session", group: "Session", icon: lucide.Archive, enabled: inSession, run: func() { a.archive(a.current, true) }},
		{id: "find-session", title: "Find in Session", group: "Session", icon: lucide.Search, keys: "mod+f", enabled: inSession, run: func() { a.tr.find.open = true; a.tr.find.focus = true }},
		{id: "fork-session", title: "Fork Session", group: "Session", enabled: inSession, run: func() { a.sessionOperation("Fork session") }},
		{id: "export-session", title: "Export Session…", group: "Session", enabled: inSession, run: func() { a.sessionOperation("Export session") }},
		{id: "new-context", title: "New Context…", group: "Session", enabled: inSession, run: a.confirmNewContext},
		{id: "compact", title: "Compact the Context", group: "Session", enabled: inSession, run: func() { a.runBuiltin("/compact", "") }},
		{id: "plan", title: "Plan Mode", group: "Session", enabled: inSession, checked: func() bool { return a.view.Plan.On }, run: func() { a.runBuiltin("/plan", "") }},
		{id: "notify", title: "Desktop Notifications", group: "Notifications", icon: lucide.Bell, checked: a.settings.NotifyOn,
			run: func() { a.settings.Notes().Enabled = !a.settings.NotifyOn(); a.saveSettings() }},
		{id: "dnd", title: "Do Not Disturb", group: "Notifications", icon: lucide.BellOff, keys: "mod+shift+d",
			checked: func() bool { q, _ := a.quietNow(); return q }, run: func() { q, _ := a.quietNow(); a.setQuiet(!q, 0) }},
		{id: "snooze", title: "Snooze Notifications for an Hour", group: "Notifications", icon: lucide.AlarmClock, run: func() { a.setQuiet(true, time.Hour) }},
		{id: "activity", title: "Activity", group: "View", icon: lucide.Activity, keys: "mod+j", run: func() { a.ui.activityOpen.Set(!a.ui.activityOpen.GetUntracked()) }},
		{id: "settings", title: "Settings…", group: "App", icon: lucide.Settings, keys: "mod+,", run: func() { a.openSettings("") }},
		{id: "server-settings", title: "Server Settings…", group: "Server", icon: lucide.Server, run: func() { a.openSettings("server") }},
		{id: "spend", title: "Spend…", group: "Server", icon: lucide.Wallet, run: func() { a.openSettings("spend") }},
		{id: "shortcuts", title: "Keyboard Shortcuts", group: "App", icon: lucide.Keyboard, keys: "f1", run: func() { a.ui.infoOpen.Set("shortcuts") }},
		{id: "about", title: "About Pocket", group: "App", icon: lucide.Info, run: func() { a.ui.infoOpen.Set("about") }},
		{id: "sign-out", title: "Sign Out…", group: "App", icon: lucide.LogOut, run: func() {
			a.destroy("Sign out of this server?", "Pocket forgets this device's sign-in. You need the sign-in link again to come back.", "Sign Out", func() { a.signedOut("") })
		}},
	}
	for n := 1; n <= 6; n++ {
		out = append(out, command{id: fmt.Sprintf("answer-%d", n), title: fmt.Sprintf("Answer with Option %d", n), group: "Inbox",
			keys: fmt.Sprint(n), when: core.KeyNotEditing, unlisted: true, enabled: inInbox, run: func() { a.answerByNumber(n) }})
	}
	out = append(out, a.zoomCommands()...)
	if a.opts.Quit != nil || runtime.GOOS != "js" {
		out = append(out, command{id: "quit", title: "Quit", group: "App", keys: "mod+q", run: a.quit})
	}
	return out
}

// zoomCommands step the window's zoom.
func (a *App) zoomCommands() []command {
	return []command{
		{id: "zoom-in", title: "Zoom In", group: "View", keys: "mod+=", run: func() { a.zoomBy(1) },
			enabled: func() (bool, string) { return zoomIndex(a.zoom()) < len(zoomLevels)-1, "Pocket is at its largest" }},
		{id: "zoom-in-plus", title: "Zoom In", group: "View", keys: "mod+shift+=", unlisted: true, run: func() { a.zoomBy(1) }},
		{id: "zoom-out", title: "Zoom Out", group: "View", keys: "mod+-", run: func() { a.zoomBy(-1) },
			enabled: func() (bool, string) { return zoomIndex(a.zoom()) > 0, "Pocket is at its smallest" }},
		{id: "zoom-reset", title: "Actual Size", group: "View", keys: "mod+0", run: func() { a.setZoom(1) },
			enabled: func() (bool, string) { return a.zoom() != 1, "Pocket is at its actual size" }},
	}
}

// shellKeys are the commands whose Ctrl keys shells use (history, clear,
// tmux's prefix, readline's Alt keys): they stand aside while a terminal
// has the focus. On macOS they are ⌘ keys, which never reach a shell.
var shellKeys = []string{"new", "switcher", "allow", "deny", "focus", "find-session", "quit", "inbox", "motion", "team", "board", "numbers", "wiki", "artifacts", "terminal", "activity", "zoom-in", "zoom-in-plus", "zoom-out", "zoom-reset", "next-waiting", "dnd", "new-terminal"}

// windowKey reports whether command id whose keys work on the sign-in screen too.
func windowKey(id string) bool { return strings.HasPrefix(id, "zoom") || id == "quit" }

// bindKeys binds the commands' keys, and the palette's, in two places: the
// zoom's and Quit at the window's root, so that they work on the sign-in
// screen too (bindWindowKeys), and every other command in the shell
// (bindShellKeys). A binding of the shell rests while a dialog of the
// window covers it, so a dialog keeps Esc and the keys it uses.
func (a *App) bindKeys(cx *core.Scope) {
	a.bindWindowKeys(cx)
	a.bindShellKeys(cx)
}

// bindWindowKeys binds the keys that work on the sign-in screen too.
func (a *App) bindWindowKeys(cx *core.Scope) { a.bindCommands(cx, windowKey) }

// bindShellKeys binds the signed-in window's keys, in the shell's scope.
func (a *App) bindShellKeys(cx *core.Scope) {
	a.bindCommands(cx, func(id string) bool { return !windowKey(id) })
	cx.OnKey("mod+k", func() {
		if a.signedIn() {
			a.showPalette()
		}
	})
	cx.OnKey("mod+shift+p", func() {
		if a.signedIn() {
			a.showPalette()
		}
	})
}

// bindCommands binds the keys of the commands which says.
func (a *App) bindCommands(cx *core.Scope, which func(id string) bool) {
	for _, c := range a.commands() {
		if c.keys == "" || !which(c.id) {
			continue
		}
		id := c.id
		cx.OnKeyWith(c.keys, core.KeyOptions{When: c.when}, func() {
			if !a.signedIn() && !windowKey(id) {
				return
			}
			if a.terms.focused && runtime.GOOS != "darwin" && slices.Contains(shellKeys, id) {
				return
			}
			a.runCommand(id)
		})
	}
}

// runCommand runs command id when it is enabled.
func (a *App) runCommand(id string) {
	for _, c := range a.commands() {
		if c.id != id {
			continue
		}
		if c.enabled != nil {
			if ok, _ := c.enabled(); !ok {
				return
			}
		}
		c.run()
		a.changed()
		return
	}
}

// quit ends the app.
func (a *App) quit() {
	if a.opts.Quit != nil {
		a.opts.Quit()
		return
	}
	desktop.RequestQuit(a.ui.cx)
}

// paletteView is the command palette: the commands, the sessions and the
// team's agents.
func (a *App) paletteView(cx *core.Scope) core.Node {
	p := a.ui.palette
	return ui.CommandDialog{Style: core.Style{Background: workspaceui.ColorsOf(cx).Panel()}, Open: p.open.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			p.open.Set(open)
			if !open {
				p.sessions.Set(false)
			}
		},
		Command: ui.Command{Label: "Pocket's commands", SearchLabel: "Find a command, a session or an agent", Placeholder: "Search or run a command",
			Items: func() []base.CommandItem {
				a.revision()
				var out []base.CommandItem
				if !p.sessions.Get() {
					for _, c := range a.commands() {
						if c.unlisted {
							continue
						}
						it := base.CommandItem{ID: "cmd:" + c.id, Label: c.title, Group: c.group, Shortcut: c.keys}
						if c.icon != nil {
							it.Icon = c.icon()
						}
						if c.enabled != nil {
							if ok, why := c.enabled(); !ok {
								it.Disabled, it.Description = true, why
							}
						}
						if c.checked != nil {
							it.Checked = c.checked()
						}
						out = append(out, it)
					}
				}
				for i := range a.sessions {
					s := &a.sessions[i]
					path := a.homePath(s.Cwd)
					if ag := a.agentOf(s); ag != nil {
						path = ag.Name + " · " + path
					}
					if s.Archived {
						path += " · archived"
					}
					out = append(out, base.CommandItem{ID: fmt.Sprintf("s:%d", s.ID), Label: s.DisplayTitle(), Description: path, Keywords: []string{s.Cwd}, Group: "Sessions"})
				}
				if !p.sessions.Get() {
					for _, ag := range a.team.agents {
						out = append(out, base.CommandItem{ID: "a:" + ag.ID, Label: ag.Name, Description: roleTitle(ag.Role) + " · " + a.agentStatus(ag.ID, ag.Role), Keywords: []string{ag.ID}, Group: "Team"})
					}
				}
				return out
			},
			OnSelect: func(id string) {
				p.open.Set(false)
				p.sessions.Set(false)
				switch {
				case strings.HasPrefix(id, "cmd:"):
					a.runCommand(strings.TrimPrefix(id, "cmd:"))
				case strings.HasPrefix(id, "s:"):
					a.open(keySession(id))
				case strings.HasPrefix(id, "a:"):
					a.openAgent(keyAgent(id))
				}
				a.changed()
			}}}
}

// dialogs are the window's dialogs and sheets. Confirmations (alert) sit
// above them all.
func (a *App) dialogs() core.Node {
	return core.Group{
		core.Dynamic(func(cx *core.Scope) core.Node {
			if !a.ui.palette.open.Get() {
				return nil
			}
			return a.paletteView(cx)
		}),
		core.Show{When: a.ui.settingsOpen.Get, Then: a.settingsDialog},
		core.Dynamic(a.infoDialog),
		core.Dynamic(func(cx *core.Scope) core.Node { a.revision(); return a.renameDialog(cx) }),
		a.deskFileDialog(a.ui.cx),
		a.numberRecordsDialog(a.ui.cx),
		a.newSessionDialog(a.ui.cx),
		a.backgroundDialog(a.ui.cx),
		a.sessionFilesDialog(a.ui.cx),
		a.scheduleDialog(a.ui.cx),
		a.planActionDialog(a.ui.cx),
		a.newPlanDialog(a.ui.cx),
		a.mergeDialogView(a.ui.cx),
		a.sessionOwnerDialogs(a.ui.cx),
		a.resendDialog(a.ui.cx),
		a.pictureDialog(a.ui.cx),
	}
}

// infoDialog shows About Pocket or the keyboard shortcuts.
func (a *App) infoDialog(cx *core.Scope) core.Node {
	which := a.ui.infoOpen.Get()
	if which == "" {
		return nil
	}
	closed := func(open bool, _ base.Reason) {
		if !open {
			a.ui.infoOpen.Set("")
		}
	}
	var title string
	var body core.Node
	switch which {
	case "about":
		version := firstNonEmpty(a.opts.Version, "a development build")
		title = "About Pocket"
		body = core.View{Style: core.Style{Gap: workspaceui.SpaceS}, Children: []core.Node{
			core.Text{Content: "A desktop home for your Pi Pocket agents.", Style: ui.TypeBody},
			core.Text{Content: fmt.Sprintf("Version %s, on %s/%s.", version, runtime.GOOS, runtime.GOARCH), Style: ui.TypeCaption},
			ui.Link{Text: "github.com/frostyard/pocket", OnPress: func() { a.openURL("https://github.com/frostyard/pocket") }},
			core.Text{Content: "MIT license.", Style: ui.TypeCaption},
		}}
	default:
		title = "Keyboard shortcuts"
		var rows []core.Node
		group := ""
		for _, c := range a.commands() {
			if c.keys == "" || strings.HasPrefix(c.id, "zoom-in-plus") {
				continue
			}
			if c.group != group {
				group = c.group
				rows = append(rows, core.Text{Content: group, Style: ui.TypeLabel.Merge(core.Style{Margin: core.Edges{Top: workspaceui.SpaceS}})})
			}
			rows = append(rows, shortcutRow(c.title, c.keys))
		}
		rows = append(rows, core.Text{Content: "Composer", Style: ui.TypeLabel.Merge(core.Style{Margin: core.Edges{Top: workspaceui.SpaceS}})},
			shortcutRow("Send", "enter"), shortcutRow("New line", "shift+enter"), shortcutRow("Steer the run now", "mod+enter"),
			shortcutRow("Last message again", "up"), shortcutRow("Complete / or @", "tab"))
		body = ui.ScrollView{Style: core.Style{MaxHeight: core.Pt(460)}, Children: []core.Node{core.View{Style: core.Style{Gap: workspaceui.SpaceXS}, Children: rows}}}
	}
	return ui.Dialog{Title: title, Open: func() bool { return true }, OnOpenChange: closed, StyleFunc: workspaceui.DialogPanel(cx),
		Children: []core.Node{body},
		Footer:   []core.Node{ui.Button{Text: "Close", Variant: ui.ButtonPrimary, OnPress: func() { a.ui.infoOpen.Set("") }}}}
}

// shortcutRow is a command and its keys, as the platform writes them.
func shortcutRow(title, keys string) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS}, Children: []core.Node{
		core.Text{Content: title, Style: ui.TypeBody.Merge(core.Style{FlexGrow: 1})},
		core.Dynamic(func(cx *core.Scope) core.Node {
			env := cx.Env()
			return ui.Badge{Text: core.KeyLabel(keys, env.OS(), env.AppleKeys())}
		}),
	}}
}

// inspectorView is the right panel: what the chosen thing is about.
func (a *App) inspectorView(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		key := a.ui.place.Get()
		if isSessionKey(key) || strings.HasPrefix(key, "a:") {
			return a.inspectorPane(cx)
		}
		var body core.Node
		switch key {
		case "x:motion":
			body = derive(a, cx, func() string { return a.threadSel }, func(cx *core.Scope, sel string) core.Node {
				if th := a.desk.thread(sel); th != nil {
					return a.threadContext(cx, th)
				}
				if n := a.numberThreadContext(cx); n != nil {
					return n
				}
				return workspaceui.EmptyState{Icon: lucide.Sparkles, Title: "No thread chosen", Hint: "Choose a thread to see its PRs, events and reports. Double-click opens its session."}
			})
		case "x:wiki":
			body = a.wikiContext(cx)
		case "x:board", "x:numbers", "x:team", "x:artifacts", "x:terminal":
			body = a.cheatSheet(cx)
		default:
			body = a.inboxContext(cx)
		}
		if body == nil {
			return workspaceui.EmptyState{Icon: lucide.PanelRight, Title: "Nothing to show", Hint: "Details of what you choose show here."}
		}
		return ui.ScrollView{Style: ui.FillRest, Children: []core.Node{core.View{Style: core.Style{Padding: core.All(workspaceui.SpaceL), Gap: workspaceui.SpaceM}, Children: []core.Node{body}}}}
	})
}

// activityView is Activity: what Pocket and the server did, newest last.
func (a *App) activityView(cx *core.Scope) core.Node {
	type line struct {
		at, level, source, text string
	}
	return derive(a, cx, func() []line {
		lines := a.console.Lines()
		out := make([]line, 0, min(len(lines), 400))
		for _, l := range lines[max(len(lines)-400, 0):] {
			out = append(out, line{l.At.Local().Format("15:04:05"), l.Level.String(), l.Source, l.Text})
		}
		return out
	}, func(cx *core.Scope, lines []line) core.Node {
		if len(lines) == 0 {
			return workspaceui.EmptyState{Icon: lucide.Activity, Title: "Nothing yet", Hint: "The connection and every command Pocket sends show here."}
		}
		colors := ui.ColorsOf(cx)
		rows := make([]core.Node, 0, len(lines))
		for _, l := range lines {
			tint := colors.Muted
			switch l.level {
			case "warning":
				tint = colors.Warn
			case "error":
				tint = colors.Danger
			case "command":
				tint = colors.Accent
			}
			rows = append(rows, core.View{Style: core.Style{Direction: core.Row, Gap: workspaceui.SpaceS}, Children: []core.Node{
				core.Text{Content: l.at, Style: ui.TypeCode, StyleFunc: ui.Colored(colors.Muted)},
				core.Text{Content: l.source, Style: ui.TypeCode.Merge(core.Style{Width: core.Pt(56), FlexShrink: 0}), StyleFunc: ui.Colored(tint)},
				core.Text{Content: l.text, Style: ui.TypeCode.Merge(core.Style{FlexShrink: 1}), Selectable: core.SelectableOn},
			}})
		}
		return ui.ScrollView{Style: ui.FillRest, Children: []core.Node{core.View{Style: core.Style{Padding: core.All(workspaceui.SpaceS), Gap: 2}, Children: rows}}}
	})
}

// newSessionHere opens New Session in the folder of the session shown.
func (a *App) newSessionHere() {
	cwd := ""
	if s := a.byID[a.current]; s != nil {
		cwd = s.Cwd
	}
	a.newSession(cwd)
}

// renaming is the rename dialog's state: the session and the draft.
type renaming struct {
	id    int
	draft *core.Signal[string]
}

// startRename opens the rename dialog for session id.
func (a *App) startRename(id int) {
	s := a.byID[id]
	if s == nil || a.ui.cx == nil {
		return
	}
	a.ui.renaming = &renaming{id: id, draft: core.NewSignal(a.ui.cx, s.DisplayTitle())}
}

// saveRename renames r's session to its draft and closes the dialog. A
// dialog the window no longer shows (a sign-out or another account reset it)
// renames nothing: its session ID belongs to the account it was opened on
// (#146).
func (a *App) saveRename(r *renaming) {
	if r == nil || a.ui.renaming != r {
		return
	}
	a.rename(r.id, r.draft.GetUntracked())
	a.ui.renaming = nil
	a.changed()
}

// renameDialog asks for a session's new name.
func (a *App) renameDialog(cx *core.Scope) core.Node {
	r := a.ui.renaming
	if r == nil {
		return nil
	}
	done := func() {
		if a.ui.renaming == r {
			a.ui.renaming = nil
		}
		a.changed()
	}
	save := func() { a.saveRename(r) }
	return ui.Dialog{Title: "Rename the session", Open: func() bool { return true }, StyleFunc: workspaceui.DialogPanel(cx),
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				done()
			}
		},
		Children: []core.Node{ui.Input{Label: "Name", Value: r.draft.Get, OnChange: r.draft.Set, OnSubmit: func(string) { save() }, AutoFocus: true}},
		Footer: []core.Node{
			ui.Button{Text: "Cancel", Variant: ui.ButtonSecondary, OnPress: done},
			ui.Button{Text: "Rename", Variant: ui.ButtonPrimary, Disabled: func() bool { return strings.TrimSpace(r.draft.Get()) == "" }, OnPress: save},
		}}
}
