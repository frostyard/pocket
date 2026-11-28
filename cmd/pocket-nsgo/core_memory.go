package main

import (
	"context"
	"slices"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

type coreMemory struct {
	pip                    int
	data                   *pocket.CoreMemory
	loading, dirty, loaded bool
	err                    string
	busy                   map[string]bool
}

func (a *App) coreMemoryAvailable() bool {
	return a.hello != nil && a.hello.User.Role == "owner" && slices.Contains(a.hello.Server.Extensions, "pocket-memory")
}

func (a *App) loadCoreMemory() {
	s := a.core
	if !a.coreMemoryAvailable() {
		a.core = nil
		return
	}
	if s == nil || s.pip == 0 {
		return
	}
	if s.loading {
		s.dirty = true
		return
	}
	s.loading = true
	client := a.link.client
	var data *pocket.CoreMemory
	a.request("Reading Pi Pocket memory", func(ctx context.Context, c *pocket.Client) error {
		var err error
		data, err = c.PendingMemory(ctx, s.pip)
		return err
	}, func(err error) {
		if a.core != s || a.link.client != client {
			return
		}
		s.loading, s.loaded = false, true
		switch {
		case err != nil:
			s.err = err.Error()
		case !data.PendingAll:
			s.data = nil
			s.err = "This server needs an update or restart to review memory across projects."
		default:
			s.data, s.err = data, ""
		}
		if s.dirty {
			s.dirty = false
			a.loadCoreMemory()
		}
	})
}

func (a *App) reviewCoreLesson(lesson *pocket.CoreLesson, action string) {
	s := a.core
	if s == nil || s.pip == 0 {
		return
	}
	if s.busy == nil {
		s.busy = map[string]bool{}
	}
	if s.busy[lesson.ID] {
		return
	}
	s.busy[lesson.ID] = true
	client := a.link.client
	a.request("Reviewing Pi Pocket memory", func(ctx context.Context, c *pocket.Client) error { return c.ReviewMemory(ctx, s.pip, lesson, action) }, func(err error) {
		if a.core != s || a.link.client != client {
			return
		}
		delete(s.busy, lesson.ID)
		if err != nil {
			a.toast("Lesson unchanged: " + err.Error())
		}
		a.loadCoreMemory()
	})
}

// coreLessonView is what a Pi Pocket memory lesson shows.
type coreLessonView struct {
	Text, Where, Proposed      string
	Pending, Forget, HasChange bool
	Source                     int
	Busy                       bool
}

// coreLessonCard is a lesson of Pi Pocket's own memory waiting for review:
// where it applies, its text, the change it proposes, and Approve.
func (a *App) coreLessonCard(cx *core.Scope, key string) core.Node {
	lesson := func() *pocket.CoreLesson {
		if it := a.inboxItem(key); it != nil {
			return it.coreLesson
		}
		return nil
	}
	return derive(a, cx, func() coreLessonView {
		l := lesson()
		if l == nil {
			return coreLessonView{}
		}
		v := coreLessonView{Text: l.Text, Where: firstNonEmpty(l.ProjectName, l.Scope), Pending: l.Pending, Busy: a.core != nil && a.core.busy[l.ID]}
		if p := l.Proposal; p != nil {
			v.Forget = p.Forget
			if p.Text != nil {
				v.HasChange, v.Proposed = true, *p.Text
			}
		}
		if l.From != nil {
			v.Source = l.From.ID
		}
		return v
	}, func(cx *core.Scope, v coreLessonView) core.Node {
		kids := []core.Node{strong("Pi Pocket memory"), caption(v.Where), body(v.Text)}
		if !v.Pending {
			switch {
			case v.Forget:
				kids = append(kids, muted(cx, "Proposes forgetting this lesson."))
			case v.HasChange:
				kids = append(kids, strong("Proposed change"), body(v.Proposed))
			}
		}
		review := func(action string) func() {
			return a.on(func() {
				if l := lesson(); l != nil {
					a.reviewCoreLesson(l, action)
				}
			})
		}
		busy := func() bool { return v.Busy }
		var actions []core.Node
		if v.Source != 0 {
			source := v.Source
			actions = append(actions, button("Open source session", a.on(func() { a.open(source) })))
		}
		actions = append(actions,
			ui.Button{Text: "Discard", Variant: ui.ButtonSecondary, Disabled: busy, OnPress: review("discard")},
			ui.Button{Text: "Approve", Variant: ui.ButtonPrimary, Disabled: busy, OnPress: review("approve")})
		kids = append(kids, wrapRow(actions...))
		return a.card(cx, key, workspaceui.Neutral, "Pi Pocket memory: "+v.Text, kids...)
	})
}

// coreMemoryNotice says, above the Inbox, why Pi Pocket's lessons are not
// there: the owner's private PiP was never opened, or reading them failed.
func (a *App) coreMemoryNotice(cx *core.Scope) core.Node {
	return derive(a, cx, func() [2]string {
		switch {
		case !a.coreMemoryAvailable():
			return [2]string{}
		case a.core == nil || a.core.pip == 0:
			return [2]string{"unopened"}
		case a.core.err != "":
			return [2]string{"failed", a.core.err}
		}
		return [2]string{}
	}, func(cx *core.Scope, v [2]string) core.Node {
		switch v[0] {
		case "unopened":
			return muted(cx, "Pi Pocket memory: open your private PiP in the web app once to review its pending lessons here.")
		case "failed":
			return workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: "Pi Pocket memory: " + v[1]}
		}
		return nil
	})
}
