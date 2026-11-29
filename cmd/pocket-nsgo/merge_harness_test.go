package main

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// The harness of the ported logic tests: the MyGo client's test loop
// stands for the UI thread; here the window's nsgotest App is that thread
// (headless, the test's goroutine), and its waits run what the workers
// posted.

// loopTimeout is how long a wait runs before it fails the test.
const loopTimeout = 5 * time.Second

// uiLoop is the MyGo tests' loop, on a window started on nsgotest.
type uiLoop struct{ app *nsgotest.App }

// RunUntil runs what is posted until cond holds.
func (l *uiLoop) RunUntil(t testing.TB, cond func() bool) {
	t.Helper()
	l.app.WaitUntil(loopTimeout, cond)
}

// Flush runs what was posted, and what that posts, until nothing is left.
func (l *uiLoop) Flush() { l.app.Settle() }

// Post queues fn for the UI thread.
func (l *uiLoop) Post(fn func()) { l.app.Post(fn) }

// Settle runs what is posted until nothing is left.
func (l *uiLoop) Settle(time.Duration) { l.app.Settle() }

// linesWith are the lines of Activity whose text holds s, as the MyGo
// console's Lines(nil, s) gave them.
func linesWith(a *App, s string) []activityLine {
	var out []activityLine
	for _, l := range a.console.Lines() {
		if strings.Contains(l.Text, s) {
			out = append(out, l)
		}
	}
	return out
}

// windowsOf finds the window of an App, for the tests that read its view.
var windowsOf sync.Map

func remember(t *testing.T, app *nsgotest.App, a *App) *uiLoop {
	windowsOf.Store(a, app)
	t.Cleanup(func() { windowsOf.Delete(a) })
	return &uiLoop{app: app}
}

// teamLoopApp is the made-up team in the whole window, as the MyGo tests'
// teamApp gave it.
func teamLoopApp(t *testing.T) (*App, *uiLoop) {
	t.Helper()
	app, a := startWindow(t, testOptions(t), teamFixture)
	return a, remember(t, app, a)
}

// startBare starts a window as rootWith does, with its keys, but never starts the link
// (the MyGo tests made the App and drove it by hand), with content in the
// shell's place. setup runs before the window draws. Toasts go to
// pendingToasts, as the MyGo client kept them for its frame, unless a test
// gives toasts back (a.ui.toasts = newToasts(a.ui.cx)).
func startBare(t *testing.T, opts Options, setup func(a *App), content func(a *App, cx *core.Scope) core.Node) (*App, *uiLoop) {
	t.Helper()
	var got *App
	var fail error
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		_ = workspaceui.Apply(cx)
		a, err := newApp(cx, opts)
		if err != nil {
			fail = err
			return core.Text{Content: err.Error()}
		}
		got = a
		a.ui.toasts = nil
		if setup != nil {
			setup(a)
		}
		// The window's keys, which a dialog's own keys must win over.
		a.bindKeys(cx)
		return workspaceui.Frame(core.View{Style: ui.FillRest, Children: []core.Node{
			content(a, cx),
			core.Dynamic(func(*core.Scope) core.Node {
				a.revision()
				if a.ui.toasts == nil {
					return nil
				}
				return a.ui.toasts.view()
			}),
			core.Dynamic(a.alert),
			a.dialogs(),
		}})
	}, nsgotest.Size(1440, 1100))
	if got == nil {
		t.Fatalf("the window made no App: %v", fail)
	}
	return got, remember(t, app, got)
}

// shellContent is the window's own content: the shell once signed in.
func shellContent(a *App, cx *core.Scope) core.Node {
	return core.Show{When: follow(a, a.signedIn), Then: a.shellView, Else: a.signInView}
}

// cardsApp is the made-up team in a window that shows the ready cards
// alone, with their Approve + merge parts, over the window's dialogs: the
// Inbox's own card is another area's.
func cardsApp(t *testing.T) (*App, *uiLoop) {
	t.Helper()
	return startBare(t, testOptions(t), teamFixture, func(a *App, cx *core.Scope) core.Node {
		return pane(a.mergeHeading(cx), derive(a, cx, func() []string {
			var refs []string
			for _, p := range a.readyCards() {
				refs = append(refs, p.Ref)
			}
			return refs
		}, func(cx *core.Scope, refs []string) core.Node {
			var cards []core.Node
			for _, ref := range refs {
				p := a.readyOf(pocket.ReadyPR{Ref: ref})
				cards = append(cards, card(strong(p.Title), mono(p.Ref), a.mergeControls(cx, p)))
			}
			return column(cards...)
		}))
	})
}

// window is a window as a test reads it: the MyGo Tester's questions,
// asked of nsgotest.
type window struct {
	t   *testing.T
	app *nsgotest.App
	a   *App
	// scope, when set, is the selector of the part of the window the
	// questions are about, such as the Settings dialog.
	scope string
}

// windowOf is a's window, drawn again on a's state of now.
func windowOf(t *testing.T, a *App) *window {
	t.Helper()
	app, ok := windowsOf.Load(a)
	if !ok {
		t.Fatal("no window for this App")
	}
	w := &window{t: t, app: app.(*nsgotest.App), a: a}
	w.frame()
	return w
}

// frame tells the views of the App's state, and lets the window settle.
func (w *window) frame() {
	w.a.changed()
	w.app.Settle()
}

// Frame is frame, as the MyGo Tester named it.
func (w *window) Frame() { w.frame() }

// in is sel within the window's scope.
func (w *window) in(sel string) string {
	if w.scope == "" {
		return sel
	}
	return w.scope + " >> " + sel
}

// Texts are the texts the window holds, scrolled away or not.
func (w *window) Texts() []string {
	w.frame()
	var out []string
	for _, v := range w.app.QueryMounted(w.in("text:/./")) {
		if v.Kind == nsgotest.KindText && v.Text != "" {
			out = append(out, v.Text)
		}
	}
	return out
}

// HasText says a text of the window, or a button's name, holds s.
func (w *window) HasText(s string) bool {
	for _, t := range w.Texts() {
		if strings.Contains(t, s) {
			return true
		}
	}
	for _, v := range w.app.QueryMounted(w.in("role:button")) {
		if strings.Contains(v.Props.Label, s) {
			return true
		}
	}
	return false
}

// buttonNamed is the selector of the button named name: its label or its
// text.
func buttonNamed(name string) string { return `role:button "` + name + `"` }

// Find finds the button named name.
func (w *window) Find(name string) (*nsgotest.View, bool) {
	w.frame()
	if m := w.app.QueryMounted(w.in(buttonNamed(name))); len(m) > 0 {
		return m[0], true
	}
	return nil, false
}

// button is the selector of the first button named name, and whether
// there is one.
func (w *window) button(name string) (string, bool) {
	sel := w.in(buttonNamed(name))
	switch n := len(w.app.QueryMounted(sel)); {
	case n == 0:
		return "", false
	case n > 1:
		sel += " >> nth=0"
	}
	return sel, true
}

// Click presses the button named name, scrolling it into view.
func (w *window) Click(name string) error {
	w.t.Helper()
	w.frame()
	sel, ok := w.button(name)
	if !ok {
		return errors.New("no button " + name)
	}
	if len(w.app.Query(sel)) == 0 {
		w.app.ScrollIntoView(sel)
	}
	w.app.Press(sel)
	w.frame()
	return nil
}

// Enabled says the button named name is there and takes a press.
func (w *window) Enabled(name string) bool {
	w.t.Helper()
	w.frame()
	sel, ok := w.button(name)
	return ok && w.app.Enabled(sel)
}

// writePNG stands for the MyGo tests' pictures: a headless window draws no
// pixels (nsgotest captures on a target only), so it checks that the view
// the picture names is drawn and holds text.
func writePNG(t *testing.T, w *window, name string) {
	t.Helper()
	if len(w.Texts()) == 0 {
		t.Errorf("%s: the window draws no text", name)
	}
}

// settingsTester opens Settings > GitHub in a's window, and asks of the
// Settings dialog alone.
func settingsTester(t *testing.T, a *App) *window {
	t.Helper()
	return settingsAt(t, a, "github")
}

// settingsAt opens Settings at page in a's window, and asks of the
// Settings dialog alone.
func settingsAt(t *testing.T, a *App, page string) *window {
	t.Helper()
	a.openSettings(page)
	w := windowOf(t, a)
	w.scope = "id:pocket-settings"
	if len(w.app.QueryMounted(w.scope)) == 0 {
		t.Fatal("Settings did not open")
	}
	return w
}

// inboxTester is a's window.
func inboxTester(t *testing.T, a *App, _ *uiLoop) *window {
	t.Helper()
	return windowOf(t, a)
}

// frames lets the window and the loop settle.
func frames(w *window, loop *uiLoop) {
	loop.Flush()
	w.frame()
}
