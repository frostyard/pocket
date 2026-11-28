package main

import (
	"context"

	"github.com/frostyard/pocket/internal/pocket"
)

type browserWatch struct {
	session int
	ctx     context.Context
	cancel  context.CancelFunc
	state   *pocket.BrowserState

	seq             int
	loading, active bool
	err             string
}

func (a *App) stopBrowserWatch() {
	if a.browser != nil && a.browser.cancel != nil {
		a.browser.cancel()
	}
	a.browser = nil
}

func (a *App) startBrowserWatch() {
	a.stopBrowserWatch()
	if a.current == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.browser = &browserWatch{session: a.current, ctx: ctx, cancel: cancel, active: true}
	a.pollBrowser()
}

// pollBrowser reads the browser's state and its next frame (not ported
// yet: the NSGo client shows no frames).
func (a *App) pollBrowser() {}
