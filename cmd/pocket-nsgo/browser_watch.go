package main

import (
	"context"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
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

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) browserWatchPane(cx *core.Scope) core.Node { return nil }
