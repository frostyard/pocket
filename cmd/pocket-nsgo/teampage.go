package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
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

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) teamPane(cx *core.Scope) core.Node { return notPorted("teamPane") }

func (a *App) agentAvatar(cx *core.Scope, id string, size core.Points) core.Node { return nil }

func (a *App) lessonCard(cx *core.Scope, agent string, l *pocket.Lesson, showAgent bool) core.Node {
	return nil
}

// agentLessons is the Lessons section of an agent's page (the agent page
// draws it; teampage.go's port fills it in).
func (a *App) agentLessons(cx *core.Scope, id string) core.Node { return nil }
