package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

type sessionFind struct {
	query, picked string
	open, focus   bool
}
type sessionOperation struct{ busy bool }

func (a *App) sessionOperation(op string) {
	id, view := a.current, a.view
	if id == 0 {
		return
	}
	if a.sessionOp != nil && a.sessionOp.busy {
		a.toast("Wait for the current session operation to finish")
		return
	}
	s := &sessionOperation{busy: true}
	a.sessionOp = s
	var fork int
	var data []byte
	save := a.opts.SaveFile
	a.requestWithin(2*time.Minute, op, func(ctx context.Context, c *pocket.Client) error {
		switch op {
		case "Fork session":
			var err error
			fork, err = c.Fork(ctx, id)
			return err
		case "New context":
			return c.ResetContext(ctx, id)
		case "Export session":
			if save == nil {
				return fmt.Errorf("file saving is unavailable")
			}
			var err error
			data, err = c.Export(ctx, id)
			return err
		}
		return fmt.Errorf("unknown session operation")
	}, func(err error) {
		if a.sessionOp != s {
			return
		}
		if op == "Export session" && err == nil {
			// The export keeps its deadline; the save dialog after it
			// waits on the person with none (#148).
			var saved bool
			a.choose("Saving the export", func(ctx context.Context) error {
				var err error
				saved, err = save(ctx, SaveFileOptions{Name: fmt.Sprintf("session-%d.md", id), Title: "Export session", Filter: "Markdown", Extensions: []string{"md"}}, data)
				return err
			}, func(err error) { a.sessionOpDone(s, op, id, view, err, 0, saved) })
			return
		}
		a.sessionOpDone(s, op, id, view, err, fork, false)
	})
}

// sessionOpDone ends session operation s, op on session id, with what it
// answered: the fork it made from view, or whether the export was saved.
func (a *App) sessionOpDone(s *sessionOperation, op string, id int, view *pocket.View, err error, fork int, saved bool) {
	if a.sessionOp != s {
		return
	}
	s.busy = false
	if err != nil {
		a.toast(op + ": " + err.Error())
		return
	}
	if op == "Fork session" && fork > 0 {
		if a.view == view && a.current == id {
			a.open(fork)
		} else {
			a.toast(fmt.Sprintf("Fork created: session %d", fork))
		}
	}
	if op == "Export session" && saved {
		a.toast("Session exported")
	}
	if op == "New context" {
		a.toast("New context started")
	}
}

// Search all text represented by a loaded row, including folded calls/results.
func itemSearchText(it item) string {
	text := it.text
	if it.entry != nil {
		text += "\n" + strings.Join(it.entry.Files, "\n")
		switch it.kind {
		case itemShell:
			text += "\n" + it.entry.Command + "\n" + it.entry.Output
		case itemTurnNote:
			text += "\n" + it.entry.Source
		}
	}
	for _, call := range it.calls {
		text += "\n" + call.block.Name + "\n" + searchValues(call.block.Args)
		if call.result != nil {
			text += "\n" + call.result.Text + "\n" + call.result.Command + "\n" + call.result.Output
		}
	}

	return strings.ToLower(text)
}

// Values retain literal quotes, operators and newlines; wire metadata is not searchable.
func searchValues(v any) string {
	switch value := v.(type) {
	case string:
		return value
	case map[string]any:
		var parts []string
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			parts = append(parts, searchValues(value[key]))
		}
		return strings.Join(parts, "\n")
	case []any:
		var parts []string
		for _, child := range value {
			parts = append(parts, searchValues(child))
		}
		return strings.Join(parts, "\n")
	case nil:
		return ""
	default:
		return fmt.Sprint(value)
	}
}

func (a *App) findMatches() []int {
	q := strings.ToLower(strings.TrimSpace(a.tr.find.query))
	if q == "" {
		return nil
	}
	if a.tr.search == nil || len(a.tr.search) != len(a.tr.items) {
		a.tr.search = make([]string, len(a.tr.items))
		for i, it := range a.tr.items {
			a.tr.search[i] = itemSearchText(it)
		}
	}
	var found []int
	for i, text := range a.tr.search {
		if strings.Contains(text, q) {
			found = append(found, i)
		}
	}
	return found
}

// sessionToolsMenu is the session's menu in its head: Find, Fork, Export
// and New context, then what the session's commands do, its instructions
// for Pi and its goal.
func (a *App) sessionToolsMenu(cx *core.Scope) core.Node {
	byID := map[string]command{}
	for _, c := range a.commands() {
		byID[c.id] = c
	}
	item := func(id string) core.Node {
		c := byID[id]
		mi := ui.MenuItem{Text: c.title, Icon: c.icon, Shortcut: c.keys, TestID: "menu-" + id, OnSelect: func() { a.runCommand(id) }}
		if c.checked != nil {
			mi.Checked = follow(a, c.checked)
		}
		if c.enabled != nil {
			mi.Disabled = follow(a, func() bool { ok, _ := c.enabled(); return !ok })
		}
		if id == "archive" {
			mi.Variant = ui.MenuItemDanger
		}
		return mi
	}
	return ui.Menu{Label: "Session tools", TestID: "session-tools", Trigger: ui.Button{Text: "Session", Variant: ui.ButtonGhost}, Children: []core.Node{
		item("find-session"), item("fork-session"), item("export-session"), item("new-context"),
		ui.MenuSeparator{},
		item("compact"), item("plan"),
		ui.MenuSeparator{},
		ui.MenuItem{Text: "Instructions for Pi…", Icon: lucide.ScrollText, TestID: "menu-instructions",
			Disabled: follow(a, func() bool { return a.current == 0 || !a.canSteer() }), OnSelect: a.on(a.openInstructions)},
		ui.MenuItem{Text: "Keep working until…", Icon: lucide.Goal, TestID: "menu-goal",
			Disabled: follow(a, func() bool { return a.current == 0 || !a.canSteer() || !a.goalsAvailable() }), OnSelect: a.on(a.openGoal)},
		ui.MenuSeparator{},
		item("pin"), item("rename"),
		ui.MenuSeparator{},
		item("archive"),
	}}
}

// confirmNewContext asks before Pi leaves the session's context; the
// answer resets only the visit it was asked in.
func (a *App) confirmNewContext() {
	id, view, client := a.current, a.view, a.link.client
	if id == 0 {
		return
	}
	a.destroy("Start a new context?", "Pi will stop using the current context. The transcript stays in the session history. This cannot be undone.", "New context", func() {
		if a.current == id && a.view == view && a.link.client == client {
			a.sessionOperation("New context")
		}
	})
}

// chooseFind picks the match delta steps from the one picked (the first
// for 0), opens its row and what it folds, and scrolls the transcript to
// it.
func (a *App) chooseFind(matches []int, delta int) {
	if len(matches) == 0 {
		a.tr.find.picked = ""
		return
	}
	at := -1
	for n, i := range matches {
		if a.tr.items[i].key == a.tr.find.picked {
			at = n
			break
		}
	}
	if at < 0 {
		at = 0
	} else {
		at = (at + delta + len(matches)) % len(matches)
	}
	i := matches[at]
	a.tr.find.picked = a.tr.items[i].key
	if a.tr.open == nil {
		a.tr.open = map[string]bool{}
	}
	a.tr.open[a.tr.items[i].key] = true
	for _, call := range a.tr.items[i].calls {
		a.tr.open["call:"+call.block.ID] = true
	}
	// The row opens on the next frame: scroll to it after that.
	if list := a.tr.list; list != nil && a.ui.cx != nil {
		a.ui.cx.Post(func() { list.ScrollToIndexAt(i, 0.5, 0, true) })
	}
}

// findQuery is the find field's text: the logic's query, as a signal the
// field binds.
func (a *App) findQuery() *core.Signal[string] {
	if a.tr.findText == nil {
		a.tr.findText = core.NewSignal(a.ui.cx, a.tr.find.query)
	}
	return a.tr.findText
}

// findBar finds text in the loaded messages: Previous and Next reveal
// each matching row, Return goes to the next one, Shift+Return to the one
// before, and Escape closes it.
func (a *App) findBar(cx *core.Scope) core.Node {
	return derive(a, cx, func() bool { return a.tr.find.open }, func(cx *core.Scope, open bool) core.Node {
		if !open {
			return nil
		}
		query := a.findQuery()
		field := &core.Ref{}
		focused := core.NewSignal(cx, false)
		closeFind := a.on(func() { a.tr.find.open, a.tr.find.picked = false, "" })
		step := func(delta int) func() { return a.on(func() { a.chooseFind(a.findMatches(), delta) }) }
		// Find, the command, asks for the field again while the bar shows.
		cx.Effect(func() {
			a.revision()
			if a.tr.find.focus {
				a.tr.find.focus = false
				cx.Post(field.Focus)
			}
		})
		none := follow(a, func() bool { return len(a.findMatches()) == 0 })
		return core.View{TestID: "find-bar", Style: core.Style{Padding: core.All(workspaceui.SpaceS), Gap: workspaceui.SpaceXS}, Children: []core.Node{
			// Shift+Return and Escape are the field's while it has the
			// keyboard: elsewhere they stay the composer's and Stop's.
			core.Show{When: focused.Get, Then: func(cx *core.Scope) core.Node {
				cx.OnKeyWith("shift+enter", core.KeyOptions{When: core.KeyAlways}, step(-1))
				cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, closeFind)
				return nil
			}},
			wrapRow(
				ui.Input{Ref: field, Label: "Find in session", Placeholder: "Find in loaded messages…", AutoFocus: true, TestID: "find-field",
					Value: query.Get, OnChange: func(s string) {
						query.Set(s)
						f := &a.tr.find
						f.query, f.picked = s, ""
						a.chooseFind(a.findMatches(), 0)
						a.changed()
					},
					OnSubmit: func(string) { step(1)() },
					OnFocus:  func() { focused.Set(true) }, OnBlur: func() { focused.Set(false) },
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(findFieldWidth)}},
				mutedFunc(cx, a.textOf(func() string { return plural(len(a.findMatches()), "matching row", "matching rows") })),
				ui.Button{Text: "Previous", Variant: ui.ButtonSecondary, Disabled: none, OnPress: step(-1)},
				ui.Button{Text: "Next", Variant: ui.ButtonSecondary, Disabled: none, OnPress: step(1)},
				ui.Button{Text: "Close find", Variant: ui.ButtonSecondary, OnPress: closeFind},
			),
			core.Show{When: follow(a, func() bool { _, missing := a.view.Earliest(); return missing }), Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{
					ui.Button{Text: "Search earlier messages", Variant: ui.ButtonSecondary, Disabled: follow(a, func() bool { return a.tr.earlier }), OnPress: a.on(a.loadEarlier)},
				}}
			}},
			muted(cx, "Searches loaded messages in this context, including folded text and tool output."),
		}}
	})
}

// findFieldWidth is the least width of the find field before the bar
// wraps.
const findFieldWidth core.Points = 220
