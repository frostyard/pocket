package main

import (
	"reflect"

	"github.com/nsgo-dev/nsgo/core"
)

// How the App's state reaches NSGo's views.
//
// The App is plain state: request completions, stream
// events and presses change its fields on the UI thread (NSGo's engine
// goroutine). Each change bumps one revision signal (changed). A view reads
// that revision, so it follows every change; to stay calm it draws from a
// plain value it derives (derive), and builds its nodes again only when that
// value differs from the last. A text field never lives in a region that
// builds again on each revision: its text is a signal the App keeps.

// uiState is what the NSGo views keep beside the App's state.
type uiState struct {
	cx  *core.Scope
	rev *core.Signal[int]
	// place is a.selected and a.current as the views read them: which
	// place, session or agent the main pane shows. It changes only when the
	// person goes somewhere, so the main pane builds again only then.
	place *core.Signal[string]

	// asking is the confirmation shown, nil with none; asks holds it and
	// those waiting behind it.
	asking *core.Signal[*question]
	asks   asks

	toasts  *toasts
	palette *palette

	activityOpen *core.Signal[bool]
	settingsOpen *core.Signal[bool]
	settingsPage string
	infoOpen     *core.Signal[string]
	// expanded are the navigation's rows unfolded; renaming the rename
	// dialog's state.
	expanded map[string]bool
	renaming *renaming
}

// changed tells the views the App's state changed.
func (a *App) changed() {
	if a.ui.rev == nil {
		return
	}
	a.ui.rev.Set(a.ui.rev.GetUntracked() + 1)
	a.syncPlace()
}

// syncPlace keeps the place signal on the App's selection.
func (a *App) syncPlace() {
	if a.ui.place == nil {
		return
	}
	a.ui.place.Set(a.placeKey())
}

// placeKey names what the main pane shows: a session ("s:12"), an agent
// ("a:odrade"), a plan ("p:T13") or a place ("x:inbox").
func (a *App) placeKey() string {
	switch {
	case a.current != 0 && (a.selected == "" || isSessionKey(a.selected)):
		return sessionKey(a.current)
	case a.selected == "":
		return "x:inbox"
	}
	return a.selected
}

// revision reads the revision, so the caller follows every change.
func (a *App) revision() int {
	if a.ui.rev == nil {
		return 0
	}
	return a.ui.rev.Get()
}

// on returns fn as a press handler: it runs fn, then tells the views.
func (a *App) on(fn func()) func() {
	return func() {
		fn()
		a.changed()
	}
}

// derive draws v, a plain value fn derives from the App's state, with
// draw: draw runs again only when the value differs from the last
// (reflect.DeepEqual), so what it built keeps its state across unrelated
// changes. fn must not change the App's state.
func derive[T any](a *App, cx *core.Scope, fn func() T, draw func(cx *core.Scope, v T) core.Node) core.Node {
	return drawn(cx, func() T { a.revision(); return fn() }, draw)
}

// drawn is derive over what fn reads, not every change: fn reads a memo
// the caller shares, such as a page's data computed once for a change.
func drawn[T any](cx *core.Scope, fn func() T, draw func(cx *core.Scope, v T) core.Node) core.Node {
	m := core.NewMemoFunc(cx, fn, func(x, y T) bool { return reflect.DeepEqual(x, y) })
	return core.Dynamic(func(cx *core.Scope) core.Node { return draw(cx, m.Get()) })
}

// follow returns fn as a function a view reads (ContentFunc, StyleFunc,
// Disabled): it follows every change of the App's state.
func follow[T any](a *App, fn func() T) func() T {
	return func() T { a.revision(); return fn() }
}

// textOf is follow for a text.
func (a *App) textOf(fn func() string) func() string { return follow(a, fn) }
