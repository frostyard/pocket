package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
)

type newSessionDraft struct {
	open, busy bool
	cwd, err   string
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
	a.newSessionDraft = &newSessionDraft{open: true, cwd: cwd}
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

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) newSessionDialog(cx *core.Scope) core.Node { return nil }
