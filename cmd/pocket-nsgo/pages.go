package main

import (
	"fmt"
	"strings"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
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

// agentPage is the middle pane for a named agent: who they are, what
// they work on, and a field to give them a task.
type agentTask struct {
	agent string
	task  string
	repo  string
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

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) agentPane(cx *core.Scope, id string) core.Node { return notPorted("agentPane") }

func (a *App) inspectorPane(cx *core.Scope) core.Node { return nil }

func (a *App) cheatSheet(cx *core.Scope) core.Node { return nil }

func (a *App) sessionCard(cx *core.Scope, s *pocket.Session) core.Node { return nil }
