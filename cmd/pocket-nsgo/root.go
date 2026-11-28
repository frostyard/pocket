package main

import (
	"context"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// The window: the Frostyard look from the kit, zoomed as a whole, the
// sign-in screen until a server is signed in, then the shell; and over
// both the toasts and the confirmation shown.

// newApp makes the App's state on the scope that shows it. Options give
// what the program gives; Post, After and Now default to the scope's.
func newApp(cx *core.Scope, opts Options) (*App, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.TimeZone == nil {
		opts.TimeZone = localTimeZone
	}
	st, err := opts.Store.Load()
	if err != nil {
		return nil, err
	}
	st.ClaimLegacy()
	a := &App{
		opts: opts, settings: st, console: newConsole(4000, opts.Now),
		byID: map[int]*pocket.Session{}, view: pocket.NewView(), peeks: map[int]*pocket.Peek{},
		notified: map[string]time.Time{}, focused: true,
	}
	a.ui = uiState{cx: cx, rev: core.NewSignal(cx, 0), place: core.NewSignal(cx, "x:inbox"),
		asking: core.NewSignal(cx, (*question)(nil)), activityOpen: core.NewSignal(cx, false),
		settingsOpen: core.NewSignal(cx, false), infoOpen: core.NewSignal(cx, "")}
	// Every function another goroutine hands the UI thread tells the
	// views when it has run.
	post := opts.Post
	if post == nil {
		post = cx.Post
	}
	a.post = func(fn func()) { post(func() { fn(); a.changed() }) }
	a.opts.Post = a.post
	if a.opts.After == nil {
		a.opts.After = func(d time.Duration, fn func()) {
			cx.AfterFunc(d, func() { fn(); a.changed() })
		}
	}
	// Activity tells the views of a new line, at most every 80 ms.
	var pending bool
	a.console.notify = func() {
		cx.Post(func() {
			if pending {
				return
			}
			pending = true
			cx.AfterFunc(80*time.Millisecond, func() { pending = false; a.changed() })
		})
	}
	a.ui.toasts = newToasts(cx)
	a.ui.palette = newPalette(cx)
	a.initGitHub()
	return a, nil
}

// rootWith is the window as the program and the tests start it.
func rootWith(opts Options) func(cx *core.Scope) core.Node {
	return func(cx *core.Scope) core.Node {
		cx.SetTitle("Pocket")
		// The Frostyard look and the bundled Inter (the kit's standard,
		// rule 1). A font the platform refuses leaves the system's face.
		fontErr := workspaceui.Apply(cx)
		base.SetScrollbarTheme(cx, ui.ScrollbarTheme(cx))
		a, err := newApp(cx, opts)
		if err != nil {
			return workspaceui.Frame(workspaceui.EmptyState{Title: "Pocket cannot start", Hint: err.Error()})
		}
		if fontErr != nil {
			a.console.Add(levelWarn, "app", "Registering the Inter font: "+fontErr.Error())
		}
		a.applyTheme()
		if opts.ready != nil {
			opts.ready(a)
		}
		cx.Cleanup(a.Close)
		cx.Effect(func() {
			a.revision()
			if a.signedIn() {
				a.setBadge(a.inboxCount())
			}
		})
		a.bindKeys(cx)
		a.Start()
		return workspaceui.Frame(core.View{TestID: "zoom", Style: core.Style{TransformOrigin: core.ObjectPosition{X: core.PositionStart, Y: core.PositionStart}},
			StyleFunc: func() core.Style {
				z := a.shownZoom()
				return core.Style{Width: core.Pct(100 / z), Height: core.Pct(100 / z), Transform: core.Transform{Scale: z}}
			}, Children: []core.Node{
				core.Show{When: follow(a, a.signedIn), Then: a.shellView, Else: a.signInView},
				a.ui.toasts.view(),
				core.Dynamic(a.alert),
				a.dialogs(),
			}})
	}
}

// shownZoom is the zoom the window shows: the saved zoom, or the largest
// that leaves the shell its least width.
func (a *App) shownZoom() float32 {
	a.revision()
	z := a.zoom()
	w := float32(a.ui.cx.Env().Window().Width)
	if w <= 0 {
		return z
	}
	for z > 1 && w/z < 720 {
		z = zoomLevels[max(zoomIndex(z)-1, 0)]
		if z == zoomLevels[0] {
			break
		}
	}
	return z
}

// toast shows a short message at the top of the window.
func (a *App) toast(msg string) {
	if a.ui.toasts == nil {
		a.pendingToasts = append(a.pendingToasts, msg)
		return
	}
	a.ui.toasts.show(msg, workspaceui.Neutral)
}

// toastError shows a failure.
func (a *App) toastError(msg string) {
	if a.ui.toasts == nil {
		a.pendingToasts = append(a.pendingToasts, msg)
		return
	}
	a.ui.toasts.show(msg, workspaceui.Danger)
}

// toasts are the short messages at the top of the window: the kit's
// Notice, one at a time, each for 4 seconds.
type toasts struct {
	cx     *core.Scope
	shown  *core.Signal[*workspaceui.Notice]
	queue  []*workspaceui.Notice
	cancel func() bool
}

func newToasts(cx *core.Scope) *toasts {
	return &toasts{cx: cx, shown: core.NewSignal(cx, (*workspaceui.Notice)(nil))}
}

func (t *toasts) show(msg string, tone workspaceui.Tone) {
	kind := ui.ToastInfo
	switch tone {
	case workspaceui.Danger:
		kind = ui.ToastError
	case workspaceui.Success:
		kind = ui.ToastSuccess
	case workspaceui.Warning:
		kind = ui.ToastWarning
	}
	n := &workspaceui.Notice{Kind: kind, Title: msg}
	if t.shown.GetUntracked() != nil {
		t.queue = append(t.queue, n)
		return
	}
	t.present(n)
}

func (t *toasts) present(n *workspaceui.Notice) {
	n.OnDismiss = t.next
	t.shown.Set(n)
	t.cancel = t.cx.AfterFunc(4*time.Second, t.next)
}

func (t *toasts) next() {
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	t.shown.Set(nil)
	if len(t.queue) > 0 {
		n := t.queue[0]
		t.queue = t.queue[1:]
		t.present(n)
	}
}

func (t *toasts) view() core.Node {
	return core.Dynamic(func(*core.Scope) core.Node {
		if n := t.shown.Get(); n != nil {
			return *n
		}
		return nil
	})
}

// question is a confirmation: what it asks, what its action is called, and
// what the action does.
type question struct {
	title, body, action string
	variant             ui.ButtonVariant
	fn                  func()
	// client is the sign-in the question was asked under: an answer after
	// another sign-in does nothing.
	client *pocket.Client
}

// asks holds the confirmations in the order they were asked. One shows at
// a time; a confirmation asked while another shows waits behind it and
// never takes its place, so no question changes under the pointer.
type asks struct {
	shown   *question
	waiting []*question
}

func (q *asks) add(x *question) *question {
	if q.shown == nil {
		q.shown = x
	} else {
		q.waiting = append(q.waiting, x)
	}
	return q.shown
}

func (q *asks) done(x *question) *question {
	if q.shown != x {
		return q.shown
	}
	q.shown = nil
	if len(q.waiting) > 0 {
		q.shown, q.waiting = q.waiting[0], q.waiting[1:]
	}
	return q.shown
}

// confirm asks before an action that sends or changes something.
func (a *App) confirm(title, body, action string, fn func()) {
	a.ask(&question{title: title, body: body, action: action, variant: ui.ButtonPrimary, fn: fn})
}

// destroy asks before an action that ends or removes something.
func (a *App) destroy(title, body, action string, fn func()) {
	a.ask(&question{title: title, body: body, action: action, variant: ui.ButtonDanger, fn: fn})
}

// tell says something that needs no answer but Close.
func (a *App) tell(title, body string) { a.ask(&question{title: title, body: body}) }

func (a *App) ask(q *question) {
	q.client = a.link.client
	a.ui.asking.Set(a.ui.asks.add(q))
}

// alert draws the confirmation shown: NSGo's alert dialog on the kit's
// panel, Cancel first and quiet, a destroying action in the danger
// variant. The keyboard starts on Cancel, so Return alone never runs it.
func (a *App) alert(cx *core.Scope) core.Node {
	q := a.ui.asking.Get()
	if q == nil {
		return nil
	}
	closed := func() { a.ui.asking.Set(a.ui.asks.done(q)) }
	actions := []ui.AlertAction{{Text: "Close", Variant: ui.ButtonSecondary, Role: core.AlertCancel, Default: true}}
	if q.action != "" {
		actions = []ui.AlertAction{
			{Text: "Cancel", Variant: ui.ButtonSecondary, Role: core.AlertCancel, Default: true},
			{Text: q.action, Variant: q.variant, OnPress: func() {
				closed()
				if q.client == a.link.client {
					q.fn()
					a.changed()
				}
			}}}
	}
	return ui.AlertDialog{Title: q.title, Description: q.body, StyleFunc: workspaceui.DialogPanel(cx), Open: func() bool { return true },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closed()
			}
		}, Actions: actions}
}

// openURL opens a web or mail address with the desktop's handler.
func (a *App) openURL(u string) {
	if a.opts.OpenURL != nil {
		go func() {
			if err := a.opts.OpenURL(u); err != nil {
				a.post(func() { a.console.Add(levelWarn, "app", "Opening "+u+": "+err.Error()) })
			}
		}()
		return
	}
	a.ui.cx.OpenURL(u, func(opened bool) {
		if !opened {
			a.console.Add(levelWarn, "app", "Nothing opened "+u)
		}
	})
}

// requestCtx is a context of the App's life, for work a view starts.
func (a *App) requestCtx() context.Context {
	if a.ui.cx == nil {
		return context.Background()
	}
	return a.ui.cx.Context()
}
