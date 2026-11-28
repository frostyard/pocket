package main

import (
	"context"
	"slices"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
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

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) coreMemoryNotice(cx *core.Scope) core.Node { return nil }
