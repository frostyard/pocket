package main

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"runtime"
	"slices"
	"strings"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
)

// terms is the Terminal place's state: the shells the server runs for the
// owner (pi-pocket-team's terminal module), and those Pocket shows, each
// with Ghostty's emulator (MyGo's terminal plugin) over a TermConn.
type terms struct {
	on      bool
	list    []pocket.TerminalInfo
	open    map[string]*openTerm
	sel     string
	loading bool
	// probed is true once the module answered (or did not): the place
	// does not ask again each frame.
	probed bool
	busy   bool
	// libErr says why the emulator's library did not load.
	libErr string
	// field is the shown terminal's view, for its focus.

	// focused is whether a terminal has the keyboard focus, read each
	// frame: the window's Ctrl shortcuts that shells use then stand aside.
	focused bool
}

// openTerm is a shell Pocket shows.
type openTerm struct {
	conn *pocket.TermConn
	// term is the emulator over conn.
	term io.Closer

	title  string
	exited bool
	code   int
}

// loadTerminals lists the shells, and finds out whether the server has the
// terminal module.
func (a *App) loadTerminals() {
	if a.terms.loading {
		return
	}
	a.terms.loading = true
	var list []pocket.TerminalInfo
	var on bool
	a.request("Listing terminals", func(ctx context.Context, c *pocket.Client) error {
		var err error
		list, on, err = c.Terminals(ctx)
		return err
	}, func(err error) {
		a.terms.loading, a.terms.probed = false, true
		if err == nil {
			a.terms.on = on
			a.setTerminals(list)
		}
	})
}

// terminalsChanged takes the list the module sends when it changes.
func (a *App) terminalsChanged(data json.RawMessage) {
	var list []pocket.TerminalInfo
	if json.Unmarshal(data, &list) == nil {
		a.terms.on = true
		a.setTerminals(list)
	}
}

func (a *App) setTerminals(list []pocket.TerminalInfo) {
	a.terms.list = list
	listed := map[string]bool{}
	for _, t := range list {
		listed[t.ID] = true
	}
	// A shell that left the list (ended in the web app, or exited and
	// dropped by the module) leaves Pocket too, with its scrollback.
	for id, ot := range a.terms.open {
		if !listed[id] {
			_ = ot.term.Close()
			delete(a.terms.open, id)
		}
	}
	if !listed[a.terms.sel] {
		a.terms.sel = ""
		if len(list) > 0 {
			a.terms.sel = list[len(list)-1].ID
		}
	}
}

// liveTerminals counts the shells that have not exited.
func (a *App) liveTerminals() int {
	n := 0
	for _, t := range a.terms.list {
		if !t.Exited {
			n++
		}
	}
	return n
}

// safeLink reports whether a link from a terminal may open: http, https
// or mailto, and nothing else (no file:, smb: or an app's own scheme).
func safeLink(link string) bool {
	u, err := url.Parse(link)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.Host != ""
	case "mailto":
		return true
	}
	return false
}

// newTerminal starts a shell in place and shows it.
func (a *App) newTerminal(place pocket.TerminalPlace) {
	if a.terms.busy {
		return
	}
	a.terms.busy = true
	var id string
	a.console.Add(levelCommand, "terminal", "New terminal")
	a.request("Starting a terminal", func(ctx context.Context, c *pocket.Client) error {
		var err error
		id, err = c.StartTerminal(ctx, place, 30, 100)
		return err
	}, func(err error) {
		a.terms.busy = false
		if err != nil {
			return
		}
		a.goPlace("x:terminal")
		a.terms.sel = id
		a.loadTerminals()
	})
}

// endTerminal ends a shell on the server.
func (a *App) endTerminal(id string) {
	if ot := a.terms.open[id]; ot != nil {
		_ = ot.term.Close()
		delete(a.terms.open, id)
	}
	a.request("Ending the terminal", func(ctx context.Context, c *pocket.Client) error {
		return c.EndTerminal(ctx, id)
	}, func(error) { a.loadTerminals() })
	if a.terms.sel == id {
		a.terms.sel = ""
		for _, t := range a.terms.list {
			if t.ID != id {
				a.terms.sel = t.ID
			}
		}
	}
}

// closeTerminals stops reading every shell: the server ends them a minute
// later unless something polls them again.
func (a *App) closeTerminals() {
	for id, ot := range a.terms.open {
		_ = ot.term.Close()
		delete(a.terms.open, id)
	}
}

// terminalHint says how to copy and paste in a terminal.
func (a *App) terminalHint() string {
	if runtime.GOOS == "darwin" {
		return "⌘C copy · ⌘V paste"
	}
	return "Ctrl Shift C copy · Ctrl Shift V paste"
}

// terminalsIn lists the shells in a folder, for a session's details.
func (a *App) terminalsIn(cwd string) []pocket.TerminalInfo {
	var out []pocket.TerminalInfo
	for _, t := range a.terms.list {
		if t.Cwd == cwd && !t.Exited {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(x, y pocket.TerminalInfo) int { return int(x.StartedAt - y.StartedAt) })
	return out
}

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) terminalPane(cx *core.Scope) core.Node { return notPorted("terminalPane") }
