package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

type newSessionDraft struct {
	open, busy bool
	cwd, err   string
	// seq tells this draft from the one before it, so the dialog builds
	// again for a new one; text is the field's text.
	seq  int
	text *core.Signal[string]
}

// newSession lets the owner edit the server directory before creating anything.
func (a *App) newSession(cwd string) {
	if f := a.newSessionDraft; f != nil && (f.open || f.busy) {
		f.open = true
		return
	}
	if cwd == "" && a.hello != nil {
		cwd = a.hello.Server.DefaultCwd
	}
	seq := 1
	if f := a.newSessionDraft; f != nil {
		seq = f.seq + 1
	}
	a.newSessionDraft = &newSessionDraft{open: true, cwd: cwd, seq: seq}
}

func (a *App) createSession(f *newSessionDraft) {
	if a.newSessionDraft != f || !f.open || f.busy {
		return
	}
	f.busy, f.err = true, ""
	cwd, view, selected := strings.TrimSpace(f.cwd), a.view, a.selected
	var id int
	a.console.Add(levelCommand, "send", "New session "+cwd)
	a.request("Starting a session", func(ctx context.Context, c *pocket.Client) error {
		var err error
		id, err = c.NewSession(ctx, cwd, "", false)
		if err == nil && id <= 0 {
			err = fmt.Errorf("the server did not return a session ID")
		}
		return err
	}, func(err error) {
		if a.newSessionDraft != f {
			return
		}
		f.busy = false
		if err != nil {
			f.err = err.Error()
			if !f.open {
				a.toast("Starting a session: " + f.err)
			}
			return
		}
		show := f.open && a.view == view && a.selected == selected
		f.open = false
		if show {
			a.open(id)
		} else {
			a.toast(fmt.Sprintf("Created session %d", id))
		}
	})
}

// newSessionDialog asks for the working directory of a new session on the
// server. A failed creation keeps the path and says why.
func (a *App) newSessionDialog(cx *core.Scope) core.Node {
	return derive(a, cx, func() int {
		if f := a.newSessionDraft; f != nil && f.open {
			return f.seq
		}
		return 0
	}, func(cx *core.Scope, seq int) core.Node {
		f := a.newSessionDraft
		if seq == 0 || f == nil {
			return nil
		}
		if f.text == nil {
			f.text = core.NewSignal(a.ui.cx, f.cwd)
		}
		busy := follow(a, func() bool { return f.busy })
		create := a.on(func() { a.createSession(f) })
		return ui.Dialog{Title: "New session", Open: func() bool { return true }, StyleFunc: workspaceui.DialogPanel(cx),
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					f.open = false
					a.changed()
				}
			},
			Children: []core.Node{
				muted(cx, "Choose a working directory on the Pi Pocket server."),
				strong("Working directory"),
				ui.Input{Label: "Working directory", Placeholder: "Server default", AutoFocus: true, Disabled: busy, TestID: "new-session-cwd",
					Value: f.text.Get, OnChange: func(s string) { f.text.Set(s); f.cwd = s }, OnSubmit: func(string) { create() }},
				muted(cx, "Leave empty to use the server's default directory."),
				derive(a, cx, func() string { return f.err }, func(_ *core.Scope, err string) core.Node {
					if err == "" {
						return nil
					}
					return workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: err}
				}),
			},
			Footer: []core.Node{
				ui.Button{Text: "Cancel", Variant: ui.ButtonSecondary, Disabled: busy, OnPress: a.on(func() { f.open = false })},
				ui.Button{TextFunc: a.textOf(func() string {
					if f.busy {
						return "Creating…"
					}
					return "Create session"
				}), Label: "Create session", Variant: ui.ButtonPrimary, Disabled: busy, OnPress: create},
			}}
	})
}
