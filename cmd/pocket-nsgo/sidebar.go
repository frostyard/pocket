package main

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/frostyard/pocket/internal/pocket"
)

// Sidebar items are strings: "s:<id>" a session, "a:<agent>" an agent.
func sessionKey(id int) string     { return "s:" + strconv.Itoa(id) }
func agentKey(id string) string    { return "a:" + id }
func keySession(key string) int    { id, _ := strconv.Atoi(strings.TrimPrefix(key, "s:")); return id }
func keyAgent(key string) string   { return strings.TrimPrefix(key, "a:") }
func isSessionKey(key string) bool { return strings.HasPrefix(key, "s:") }

// team is what the pi-pocket-team module says, when the server has it.
type team struct {
	on         bool
	agents     []pocket.Persona
	supervisor *pocket.Supervisor
	loading    bool
	dirty      bool
}

func (t *team) agent(id string) *pocket.Persona {
	for i := range t.agents {
		if t.agents[i].ID == id {
			return &t.agents[i]
		}
	}
	return nil
}

// loadTeam reads the team's agents and supervisor, when the server has
// the team module.
func (a *App) loadTeam() {
	if a.team.loading {
		a.team.dirty = true
		return
	}
	a.team.loading = true
	var agents []pocket.Persona
	var on bool
	var sup *pocket.Supervisor
	a.request("Reading the team", func(ctx context.Context, c *pocket.Client) error {
		var err error
		agents, on, err = c.TeamAgents(ctx)
		if err != nil || !on {
			return err
		}
		sup, err = c.TeamSupervisor(ctx)
		if pocket.IsSignedOut(err) {
			return err
		}
		if err != nil {
			sup = nil // the desk may be off; the agents still show
		}
		return nil
	}, func(err error) {
		a.team.loading = false
		defer func() {
			if a.team.dirty {
				a.team.dirty = false
				a.loadTeam()
			}
		}()
		if err != nil {
			return
		}
		a.team.on, a.team.agents, a.team.supervisor = on, agents, sup
		if on {
			a.console.Addf(levelInfo, "team", "%d named agents", len(agents))
			a.loadMemory()
			a.loadSessionIdentity()
		}
	})
}

// agentOf tells which named agent a session is, from its folder: a
// session in an agent's home is that agent, and a delegation's worktree is
// named <checkout>--<agent>-<slug>. It returns nil for none.
func (a *App) agentOf(s *pocket.Session) *pocket.Persona {
	if !a.team.on || s == nil {
		return nil
	}
	cwd := s.Cwd
	var best *pocket.Persona
	bestLen := 0
	for i := range a.team.agents {
		p := &a.team.agents[i]
		if p.Home != "" && (cwd == p.Home || strings.HasPrefix(cwd, strings.TrimRight(p.Home, "/")+"/")) && len(p.Home) > bestLen {
			best, bestLen = p, len(p.Home)
		}
	}
	if best != nil {
		return best
	}
	base := filepath.Base(cwd)
	if _, rest, ok := strings.Cut(base, "--"); ok {
		for i := range a.team.agents {
			if strings.HasPrefix(rest, a.team.agents[i].ID+"-") || rest == a.team.agents[i].ID {
				return &a.team.agents[i]
			}
		}
	}
	if a.team.supervisor != nil && a.team.supervisor.Found && a.team.supervisor.ConversationID == s.ID {
		for i := range a.team.agents {
			if a.team.agents[i].Role == "supervisor" {
				return &a.team.agents[i]
			}
		}
	}
	return nil
}

// sessionsOf lists an agent's sessions, newest first, archived left out.
func (a *App) sessionsOf(agent string) []*pocket.Session {
	var out []*pocket.Session
	for i := range a.sessions {
		s := &a.sessions[i]
		if s.Archived {
			continue
		}
		if p := a.agentOf(s); p != nil && p.ID == agent {
			out = append(out, s)
		}
	}
	return out
}

// pinned reports whether the account shown pins session id.
func (a *App) pinned(id int) bool {
	p := a.accountPrefs()
	if p == nil {
		return false
	}
	return slices.Contains(p.Pinned, strconv.Itoa(id))
}

// togglePin pins session id, or unpins it, for the account shown. Without
// an account there is nothing to pin it on.
func (a *App) togglePin(id int) {
	p := a.accountPrefs()
	if p == nil {
		return
	}
	key := strconv.Itoa(id)
	if i := slices.Index(p.Pinned, key); i >= 0 {
		p.Pinned = slices.Delete(p.Pinned, i, i+1)
	} else {
		p.Pinned = append(p.Pinned, key)
	}
	a.saveSettings()
}

type sessionEditKey struct {
	id    int
	field string
}

func (a *App) beginSessionEdit(key sessionEditKey) bool {
	if a.sessionEdits[key] {
		a.toast("A session edit is still pending")
		return false
	}
	if a.sessionEdits == nil {
		a.sessionEdits = make(map[sessionEditKey]bool)
	}
	a.sessionEdits[key] = true
	return true
}

func (a *App) rename(id int, name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	s := a.byID[id]
	if s == nil {
		return
	}
	key := sessionEditKey{id, "Title"}
	if !a.beginSessionEdit(key) {
		return
	}
	version := a.sessionListVersion
	old := s.Title
	// Shows at once; the next list confirms it, and a failed write puts the
	// old name back unless something newer replaced it (#150).
	a.updateSession(id, func(s *pocket.Session) { s.Title = name })
	a.request("Renaming the session", func(ctx context.Context, c *pocket.Client) error {
		return c.UpdateSession(ctx, id, &name, nil)
	}, func(err error) {
		delete(a.sessionEdits, key)
		if err == nil {
			return
		}
		a.updateSession(id, func(s *pocket.Session) {
			if a.sessionListVersion == version && s.Title == name {
				s.Title = old
			}
		})
		a.toast("Not renamed: " + err.Error())
	})
}

func (a *App) archive(id int, archived bool) {
	s := a.byID[id]
	if s == nil {
		return
	}
	key := sessionEditKey{id, "Archived"}
	if !a.beginSessionEdit(key) {
		return
	}
	version := a.sessionListVersion
	old := s.Archived
	a.updateSession(id, func(s *pocket.Session) { s.Archived = archived })
	if archived && id == a.current {
		a.open(0)
	}
	what := map[bool]string{true: "Archiving", false: "Restoring"}[archived] + " the session"
	a.request(what, func(ctx context.Context, c *pocket.Client) error {
		return c.UpdateSession(ctx, id, nil, &archived)
	}, func(err error) {
		delete(a.sessionEdits, key)
		if err == nil {
			return
		}
		a.updateSession(id, func(s *pocket.Session) {
			if a.sessionListVersion == version && s.Archived == archived {
				s.Archived = old
			}
		})
		a.toast(what + ": " + err.Error())
	})
}

// updateSession changes session id in a new copy of the list, as a list
// from the server would: the snapshot the derived views point into stays
// as it was, and they are built again from the new one (#150).
func (a *App) updateSession(id int, change func(*pocket.Session)) {
	if a.byID[id] == nil {
		return
	}
	a.invalidateDerived()
	list := slices.Clone(a.sessions)
	a.byID = make(map[int]*pocket.Session, len(list))
	for i := range list {
		if list[i].ID == id {
			change(&list[i])
		}
		a.byID[list[i].ID] = &list[i]
	}
	a.sessions = list
	a.changed()
}

// places are the window's places, in the sidebar's first section.
func (a *App) places() []string {
	out := []string{"x:inbox", "x:motion"}
	if a.team.on {
		out = append(out, "x:team")
	}
	if a.desk.on {
		out = append(out, "x:board", "x:numbers")
	}
	if a.wiki.on {
		out = append(out, "x:wiki")
	}
	out = append(out, "x:artifacts")
	if a.terms.on {
		out = append(out, "x:terminal")
	}
	return out
}

// children lists the sessions linked from session id (delegations a
// supervisor started), newest first.
func (a *App) children(id int) []*pocket.Session {
	var out []*pocket.Session
	for i := range a.sessions {
		s := &a.sessions[i]
		if s.LinkedFrom != nil && s.LinkedFrom.ID == id && !s.Archived {
			out = append(out, s)
		}
	}
	return out
}
