package main

import (
	"context"
	"fmt"
	"image"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// Driving Pi's browser from the watch, as Pi Pocket's web app does
// (web/browser-panel.js): the watch stays read-only until someone who may
// steer takes control. While they hold it, a press on the frame clicks
// the page there, the wheel scrolls it, and keys and typed text go to it
// while the frame has the keyboard focus, never to the window's
// shortcuts. Releasing control, or leaving the session, ends it.

// browserVisit is a session under a sign-in.
type browserVisit struct {
	client *pocket.Client
	id     int
}

// browserDrive is the hold on the page: the input events waiting to go,
// the address being typed, and what the keyboard's sink passed on.
type browserDrive struct {
	queue   []pocket.BrowserInput
	sending bool
	// lastErr and lastErrAt keep one failure from showing for every move.
	lastErr   string
	lastErrAt time.Time
	// inputAt is when an event last went out: frames come faster for a
	// while after it.
	inputAt time.Time
	// box is the frame view's size, where presses land; lastClick where
	// the last click went on the page, and clicks its count.
	box       core.Size
	lastClick image.Point
	clicks    int

	address *core.Signal[string]
	editing bool

	// The sink is the invisible field that takes the keyboard while the
	// frame has the focus: what is typed into it, input methods and
	// keyboard layouts included, goes to the page as text.
	sinkRef   *core.Ref
	sink      *core.Signal[string]
	focused   *core.Signal[bool]
	sent      string
	composing bool
}

// browserFold is the console and the dev servers under the watch, read on
// demand.
type browserFold struct {
	open    bool
	loading bool
	read    bool
	err     string
	logs    []pocket.BrowserLog
	servers []pocket.BrowserServer
}

// Sizes of the driven page and its console: content geometry.
const (
	browserDriveHeight   core.Points = 480
	browserFocusRing     core.Points = 2
	browserConsoleHeight core.Points = 200
	// browserConsoleLines is how many console lines the fold shows.
	browserConsoleLines = 200
	// browserQuickFrames is how long frames come four a second after an
	// input event, and browserQuickDelay how far apart.
	browserQuickFrames = 2 * time.Second
	browserQuickDelay  = 250 * time.Millisecond
)

// browserPreset is a page size the Size menu offers.
type browserPreset struct {
	id, label string
	icon      func() *core.SVG
	viewport  pocket.Viewport
}

var browserPresets = []browserPreset{
	{"desktop", "Desktop 1280×800", lucide.Monitor, pocket.ViewportDesktop},
	{"tablet", "Tablet 820×1180", lucide.Tablet, pocket.ViewportTablet},
	{"mobile", "Phone 390×844", lucide.Smartphone, pocket.ViewportMobile},
}

// mayDriveBrowser reports whether the person may use the session's page:
// what steering Pi takes, and the wheel while take turns is on.
func (a *App) mayDriveBrowser() bool { return a.canSteer() && !a.queueBlocked() }

// browserDriver is the hold on the shown session's page, nil while the
// watch is read-only.
func (a *App) browserDriver() *browserDrive {
	s := a.browser
	if s == nil || s.drive == nil || s.session != a.current || !a.mayDriveBrowser() {
		return nil
	}
	return s.drive
}

// takeBrowserControl asks, the first time in a session, before the
// person's clicks and keys go to Pi's browser.
func (a *App) takeBrowserControl() {
	s := a.browser
	if s == nil || s.drive != nil || s.session != a.current || !a.mayDriveBrowser() {
		return
	}
	visit := browserVisit{a.link.client, s.session}
	if a.browserAgreed[visit] {
		a.startBrowserDrive(s)
		return
	}
	a.ask(&question{title: "Take control of Pi's browser?",
		body:   "Your clicks, scrolls and keys go to the browser on the server, the one Pi uses, until you release control or leave the session. Pi may be using the page too.",
		action: "Take Control", variant: ui.ButtonPrimary, fn: func() {
			if a.browser != s || a.current != s.session || !a.mayDriveBrowser() {
				return
			}
			if a.browserAgreed == nil {
				a.browserAgreed = map[browserVisit]bool{}
			}
			a.browserAgreed[visit] = true
			a.startBrowserDrive(s)
		}})
}

func (a *App) startBrowserDrive(s *browserWatch) {
	d := &browserDrive{
		address: core.NewSignal(a.ui.cx, ""),
		sink:    core.NewSignal(a.ui.cx, ""),
		focused: core.NewSignal(a.ui.cx, false),
		sinkRef: &core.Ref{},
	}
	if s.state != nil {
		d.address.Set(browserDisplayURL(s.state.URL))
	}
	s.drive = d
}

// releaseBrowserControl gives the page back: what waits to go is dropped.
func (a *App) releaseBrowserControl() {
	if s := a.browser; s != nil {
		s.drive = nil
	}
}

// sendBrowser queues an input event for the page and sends what is
// queued, one request at a time; what piles up meanwhile goes in the
// next one, with moves and scrolls merged.
func (a *App) sendBrowser(ev pocket.BrowserInput) {
	d := a.browserDriver()
	if d == nil {
		return
	}
	d.inputAt = a.opts.Now()
	if n := len(d.queue); n > 0 {
		last := &d.queue[n-1]
		switch {
		case ev.Type == "mouse" && ev.Action == "move" && last.Type == "mouse" && last.Action == "move" && last.Pressed == ev.Pressed:
			*last = ev
			a.flushBrowser()
			return
		case ev.Type == "wheel" && last.Type == "wheel":
			last.DX += ev.DX
			last.DY += ev.DY
			a.flushBrowser()
			return
		}
	}
	d.queue = append(d.queue, ev)
	a.flushBrowser()
}

func (a *App) flushBrowser() {
	s, d := a.browser, a.browserDriver()
	if d == nil || d.sending || len(d.queue) == 0 {
		return
	}
	events := d.queue
	d.queue = nil
	d.sending = true
	id := s.session
	a.request("Using the browser", func(ctx context.Context, c *pocket.Client) error {
		return c.SendBrowserInput(ctx, id, events)
	}, func(err error) {
		if a.browser != s || s.drive != d {
			return
		}
		d.sending = false
		if err != nil {
			d.queue = nil
			msg, now := err.Error(), a.opts.Now()
			if msg != d.lastErr || now.Sub(d.lastErrAt) > 5*time.Second {
				a.toast(msg)
			}
			d.lastErr, d.lastErrAt = msg, now
		}
		a.flushBrowser()
	})
}

// browserPagePoint maps a point in the frame's view, of size box, where
// an image of img pixels is drawn to fit and centred, to the page's CSS
// pixels (page); false outside the drawn picture.
func browserPagePoint(box core.Size, img, page image.Point, at core.Point) (int, int, bool) {
	if box.Width <= 0 || box.Height <= 0 || img.X <= 0 || img.Y <= 0 || page.X <= 0 || page.Y <= 0 {
		return 0, 0, false
	}
	scale := math.Min(float64(box.Width)/float64(img.X), float64(box.Height)/float64(img.Y))
	w, h := float64(img.X)*scale, float64(img.Y)*scale
	left, top := (float64(box.Width)-w)/2, (float64(box.Height)-h)/2
	fx, fy := (float64(at.X)-left)/w, (float64(at.Y)-top)/h
	if fx < 0 || fy < 0 || fx > 1 || fy > 1 {
		return 0, 0, false
	}
	return int(math.Round(fx * float64(page.X))), int(math.Round(fy * float64(page.Y))), true
}

// browserPageSize is the page's size in CSS pixels, where input points:
// the frame's own, else the state's viewport, else the picture's.
func (s *browserWatch) browserPageSize() image.Point {
	switch {
	case s.frameW > 0 && s.frameH > 0:
		return image.Pt(s.frameW, s.frameH)
	case s.state != nil && s.state.Viewport.Width > 0 && s.state.Viewport.Height > 0:
		return image.Pt(s.state.Viewport.Width, s.state.Viewport.Height)
	case s.image.Pixels != nil:
		return s.image.Pixels.Rect.Size()
	}
	return image.Point{}
}

// browserPoint is where at, in the frame's view, is on the page: the
// picture is drawn inside the view's focus ring.
func (a *App) browserPoint(at core.Point) (int, int, bool) {
	s, d := a.browser, a.browserDriver()
	if d == nil || s.image.Pixels == nil {
		return 0, 0, false
	}
	inner := core.Size{Width: d.box.Width - 2*browserFocusRing, Height: d.box.Height - 2*browserFocusRing}
	at = core.Point{X: at.X - browserFocusRing, Y: at.Y - browserFocusRing}
	return browserPagePoint(inner, s.image.Pixels.Rect.Size(), s.browserPageSize(), at)
}

// pressBrowser clicks the page where the frame was pressed (a double
// click as one, with its count) and gives the frame the keyboard.
func (a *App) pressBrowser(e core.PressEvent) {
	d := a.browserDriver()
	if d == nil {
		return
	}
	d.sinkRef.Focus()
	if e.Keyboard {
		return
	}
	x, y, ok := a.browserPoint(e.Position)
	if !ok {
		return
	}
	// A click counts with the one before only near it on the page, as
	// the web app counts them.
	last := d.lastClick
	n := 1
	if e.Clicks > 1 && math.Hypot(float64(x-last.X), float64(y-last.Y)) < 6 {
		n = min(d.clicks+1, e.Clicks, 3)
	}
	d.lastClick, d.clicks = image.Pt(x, y), n
	if n == 1 {
		a.sendBrowser(pocket.BrowserInput{Type: "click", X: x, Y: y})
		return
	}
	a.sendBrowser(pocket.BrowserInput{Type: "mouse", Action: "down", X: x, Y: y, Count: n})
	a.sendBrowser(pocket.BrowserInput{Type: "mouse", Action: "up", X: x, Y: y, Count: n})
}

// wheelBrowser scrolls the page under the pointer.
func (a *App) wheelBrowser(e core.WheelEvent) {
	if a.browserDriver() == nil || (e.Delta.X == 0 && e.Delta.Y == 0) {
		return
	}
	x, y, ok := a.browserPoint(e.Position)
	if !ok {
		return
	}
	a.sendBrowser(pocket.BrowserInput{Type: "wheel", X: x, Y: y, DX: float64(e.Delta.X), DY: float64(e.Delta.Y)})
}

// browserSinkChanged takes what the sink holds now; an input method's
// text goes once its composition ends.
func (a *App) browserSinkChanged(text string) {
	d := a.browserDriver()
	if d == nil {
		return
	}
	d.sink.Set(text)
	if !d.composing {
		a.flushBrowserSink(d)
	}
}

// flushBrowserSink sends how the sink differs from what was sent, as
// backspaces and typed text, as autocorrection and input methods replace
// their text.
func (a *App) flushBrowserSink(d *browserDrive) {
	text, held := d.sink.GetUntracked(), d.sent
	common := 0
	for common < len(held) && common < len(text) && held[common] == text[common] {
		common++
	}
	for common > 0 && common < len(held) && !utf8.RuneStart(held[common]) {
		common--
	}
	for range utf8.RuneCountInString(held[common:]) {
		a.sendBrowser(pocket.BrowserInput{Type: "key", Key: "Backspace"})
	}
	if typed := text[common:]; typed != "" {
		a.sendBrowser(pocket.BrowserInput{Type: "text", Text: typed})
	}
	d.sent = text
	if len(text) > 256 {
		d.sent = ""
		d.sink.Set("")
	}
}

// browserNamedKeys are the keys that type no text, as the keymap names
// them, and as the page's DOM names them.
var browserNamedKeys = map[string]string{
	"enter": "Enter", "escape": "Escape", "backspace": "Backspace", "tab": "Tab", "delete": "Delete", "insert": "Insert",
	"home": "Home", "end": "End", "pageup": "PageUp", "pagedown": "PageDown",
	"left": "ArrowLeft", "right": "ArrowRight", "up": "ArrowUp", "down": "ArrowDown",
	"f1": "F1", "f2": "F2", "f3": "F3", "f4": "F4", "f5": "F5", "f6": "F6",
	"f7": "F7", "f8": "F8", "f9": "F9", "f10": "F10", "f11": "F11", "f12": "F12",
}

// browserTextKeys are the keys that type a character, which go to the
// page as keys with Control, Command, or Alt where Alt types none.
var browserTextKeys = func() []string {
	k := []string{"-", "=", ",", ".", "/", ";", "'", "[", "]", "\\", "`"}
	for r := '0'; r <= '9'; r++ {
		k = append(k, string(r))
	}
	for r := 'a'; r <= 'z'; r++ {
		k = append(k, string(r))
	}
	return k
}()

// Modifier bits of an input event's key.
const (
	browserAlt   = 1
	browserCtrl  = 2
	browserMeta  = 4
	browserShift = 8
)

// browserKeys are the keys the page takes while the frame has the
// keyboard focus, as the keymap names them, with the event each sends:
// every key that types no text, with any modifiers, and Control's,
// Command's (on Apple platforms) and, elsewhere, Alt's with a character,
// so that no shortcut of the window runs. Space and characters alone go
// through the sink as text; the paste key pastes this device's clipboard.
func browserKeys(apple bool) map[string]pocket.BrowserInput {
	out := map[string]pocket.BrowserInput{}
	names := []string{"shift", "ctrl", "alt", "meta"}
	bits := []int{browserShift, browserCtrl, browserAlt, browserMeta}
	combos := 8
	if apple {
		combos = 16
	}
	chord := func(mask int) (string, int) {
		var prefix strings.Builder
		mods := 0
		for i := range names {
			if mask&(1<<i) != 0 {
				prefix.WriteString(names[i] + "+")
				mods |= bits[i]
			}
		}
		return prefix.String(), mods
	}
	for mask := range combos {
		prefix, mods := chord(mask)
		for name, key := range browserNamedKeys {
			out[prefix+name] = pocket.BrowserInput{Type: "key", Key: key, Modifiers: mods}
		}
		if mods&(browserCtrl|browserAlt|browserMeta) != 0 {
			out[prefix+"space"] = pocket.BrowserInput{Type: "key", Key: " ", Modifiers: mods}
		}
	}
	command := []int{browserCtrl, browserCtrl | browserShift}
	if apple {
		command = append(command, browserMeta, browserMeta|browserShift)
	} else {
		command = append(command, browserAlt, browserAlt|browserShift)
	}
	paste := "ctrl+v"
	if apple {
		paste = "meta+v"
	}
	for _, mods := range command {
		var prefix string
		for i := range names {
			if mods&bits[i] != 0 {
				prefix += names[i] + "+"
			}
		}
		for _, k := range browserTextKeys {
			if prefix+k == paste {
				continue
			}
			key := k
			if mods&browserShift != 0 {
				key = strings.ToUpper(k)
			}
			out[prefix+k] = pocket.BrowserInput{Type: "key", Key: key, Modifiers: mods}
		}
	}
	return out
}

// bindBrowserKeys binds the page's keys while the frame has the focus:
// they are bound as it takes the focus, after the window's and the
// composer's, and the newest binding of a key wins.
func (a *App) bindBrowserKeys(cx *core.Scope) {
	apple := core.Untracked(cx, cx.Env().AppleKeys)
	for name, ev := range browserKeys(apple) {
		cx.OnKeyWith(name, core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { a.sendBrowser(ev) })
	}
}

// browserAct runs a navigation action on the page and shows the state it
// answers with.
func (a *App) browserAct(what string, fn func(c *pocket.Client, ctx context.Context, id int) (*pocket.BrowserState, error)) {
	s := a.browser
	if a.browserDriver() == nil {
		return
	}
	var state *pocket.BrowserState
	a.request(what, func(ctx context.Context, c *pocket.Client) error {
		var err error
		state, err = fn(c, ctx, s.session)
		return err
	}, func(err error) {
		if a.browser != s {
			return
		}
		if err != nil {
			a.toast(what + ": " + err.Error())
			return
		}
		a.showBrowserState(s, state)
	})
}

// showBrowserState takes a state the server answered with, and the
// address it shows while no one types one.
func (a *App) showBrowserState(s *browserWatch, state *pocket.BrowserState) {
	if state == nil {
		return
	}
	s.state = state
	if d := s.drive; d != nil && !d.editing {
		d.address.Set(browserDisplayURL(state.URL))
	}
}

// navigateBrowser opens what the address bar holds.
func (a *App) navigateBrowser() {
	s, d := a.browser, a.browserDriver()
	if d == nil {
		return
	}
	url := strings.TrimSpace(d.address.GetUntracked())
	if url == "" {
		return
	}
	a.openInBrowser(s, url)
}

// openInBrowser opens url in the session's page; a page that did not
// load says why.
func (a *App) openInBrowser(s *browserWatch, url string) {
	if a.browserDriver() == nil {
		return
	}
	d := s.drive
	d.editing = false
	d.sinkRef.Focus()
	var nav *pocket.BrowserNavigation
	a.request("Opening "+url, func(ctx context.Context, c *pocket.Client) error {
		var err error
		nav, err = c.BrowserNavigate(ctx, s.session, url)
		return err
	}, func(err error) {
		if a.browser != s {
			return
		}
		if err != nil {
			a.toast(err.Error())
			return
		}
		a.showBrowserState(s, &nav.BrowserState)
		switch {
		case nav.Error == "":
		case strings.Contains(nav.Error, "CONNECTION_REFUSED"):
			a.toast(fmt.Sprintf("Nothing answers at that address (%s). Is the server running?", nav.Error))
		default:
			a.toast("Could not open it: " + nav.Error)
		}
	})
}

// browserDisplayURL is an address as the address bar shows it: without
// http:// and a lone trailing slash.
func browserDisplayURL(u string) string {
	if u == "" || u == "about:blank" {
		return ""
	}
	u = strings.TrimPrefix(strings.TrimPrefix(u, "http://"), "https://")
	if i := strings.IndexAny(u, "/?#"); i >= 0 && u[i:] == "/" {
		u = u[:i]
	}
	return u
}

// browserFrameDelay is how long the watch waits before its next frame:
// a second, a quarter of one for a while after an input event, 5 seconds
// while no page is open.
func (a *App) browserFrameDelay(s *browserWatch) time.Duration {
	switch {
	case s.state == nil || !s.state.Open:
		return 5 * time.Second
	case s.drive != nil && !s.drive.inputAt.IsZero() && a.opts.Now().Sub(s.drive.inputAt) < browserQuickFrames:
		return browserQuickDelay
	}
	return time.Second
}

// browserDriveBar is what drives the page: Back, Forward, Reload or Stop,
// the page's size, and the address bar.
func (a *App) browserDriveBar(cx *core.Scope) core.Node {
	type nav struct {
		Open, Back, Forward, Loading bool
		Preset, Size                 string
	}
	buttons := derive(a, cx, func() nav {
		s := a.browser
		if s == nil || s.state == nil {
			return nav{}
		}
		st := s.state
		n := nav{Open: st.Open, Back: st.CanGoBack, Forward: st.CanGoForward, Loading: st.Loading && st.Open, Preset: st.Preset}
		if st.Viewport.Width > 0 {
			n.Size = fmt.Sprintf("%d×%d", st.Viewport.Width, st.Viewport.Height)
		}
		return n
	}, func(cx *core.Scope, n nav) core.Node {
		off := func(on bool) func() bool { return func() bool { return !on } }
		reload := core.Node(ui.IconButton{Icon: lucide.RotateCw, Label: "Reload", Disabled: off(n.Open),
			OnPress: a.on(func() { a.browserAct("Reloading the page", (*pocket.Client).BrowserReload) })})
		if n.Loading {
			reload = ui.IconButton{Icon: lucide.X, Label: "Stop loading",
				OnPress: a.on(func() { a.browserAct("Stopping the page", (*pocket.Client).BrowserStop) })}
		}
		size, icon := n.Size, lucide.Monitor
		var items []core.Node
		for _, p := range browserPresets {
			if p.id == n.Preset {
				icon = p.icon
			}
			items = append(items, ui.MenuItem{Text: p.label, Checked: func() bool { return p.id == n.Preset },
				OnSelect: a.on(func() {
					a.browserAct("Sizing the page", func(c *pocket.Client, ctx context.Context, id int) (*pocket.BrowserState, error) {
						return c.BrowserViewport(ctx, id, p.viewport)
					})
				})})
		}
		if size == "" {
			size = "Size"
		}
		return row(
			ui.IconButton{Icon: lucide.ArrowLeft, Label: "Back", Disabled: off(n.Back),
				OnPress: a.on(func() { a.browserAct("Going back", (*pocket.Client).BrowserBack) })},
			ui.IconButton{Icon: lucide.ArrowRight, Label: "Forward", Disabled: off(n.Forward),
				OnPress: a.on(func() { a.browserAct("Going forward", (*pocket.Client).BrowserForward) })},
			reload,
			ui.Spacer{},
			ui.Menu{Label: "Page size", TestID: "browser-size",
				Trigger: ui.Button{Text: size, Icon: icon, Variant: ui.ButtonGhost, Size: ui.SizeSmall, Disabled: off(n.Open)}, Children: items},
		)
	})
	address := a.browser.drive.address
	field := ui.Input{TestID: "browser-address", Label: "Address", Placeholder: "Address, such as localhost:5173",
		AutoCapitalize: core.AutoCapitalizeNone, NoAutoCorrect: true, KeyboardType: core.KeyboardURL,
		Value: address.Get, OnChange: func(text string) {
			address.Set(text)
			if d := a.browserDriver(); d != nil {
				d.editing = true
			}
		},
		OnFocus: func() {
			if d := a.browserDriver(); d != nil {
				d.editing = true
			}
		},
		OnBlur: func() {
			if d := a.browserDriver(); d != nil {
				d.editing = false
				if s := a.browser; s.state != nil {
					d.address.Set(browserDisplayURL(s.state.URL))
				}
			}
		},
		OnSubmit: func(string) { a.navigateBrowser(); a.changed() }}
	return column(buttons, field)
}

// browserScreen is the driven page: the frame takes presses and the
// wheel, and holds the sink that takes the keyboard while it is focused.
func (a *App) browserScreen(cx *core.Scope, frame core.Node) core.Node {
	d := a.browser.drive
	colors := ui.ColorsOf(cx)
	sink := core.Input{Ref: d.sinkRef, TestID: "browser-keys", Label: "Keys for Pi's browser", Value: d.sink.Get,
		HideCaret: true, NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone,
		PasteBehavior: core.PasteReport,
		OnPaste: func(p core.PasteEvent) {
			if p.Text != "" {
				a.sendBrowser(pocket.BrowserInput{Type: "text", Text: p.Text})
			}
		},
		OnChange: a.browserSinkChanged,
		OnCompositionChange: func(c core.Composition) {
			d.composing = c.Composing
			if !c.Composing {
				a.flushBrowserSink(d)
			}
		},
		OnFocus: func() { d.focused.Set(true) },
		OnBlur:  func() { d.focused.Set(false) },
		// Not RGBA(0, 0), which is the unset color: the text would show.
		Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Width: core.Pt(1), Height: core.Pt(1),
			Color: core.RGBA(0xffffff, 0), Background: core.RGBA(0xffffff, 0), SelectionColor: core.RGBA(0xffffff, 0), BorderWidth: 0},
	}
	return core.View{TestID: "browser-screen", Label: "Pi's browser page: click to use it; while it has the focus, keys go to the page",
		OnPress:  func(e core.PressEvent) { a.pressBrowser(e); a.changed() },
		OnWheel:  func(e core.WheelEvent) { a.wheelBrowser(e) },
		OnLayout: func(b core.Bounds) { d.box = b.Size },
		// The view takes the page's shape, as tall as a phone's page allows.
		StyleFunc: follow(a, func() core.Style {
			ring := colors.Border()
			if d.focused.Get() {
				ring = colors.Accent()
			}
			ratio := float32(1.6)
			if s := a.browser; s != nil {
				if p := s.browserPageSize(); p.X > 0 && p.Y > 0 {
					ratio = float32(p.X) / float32(p.Y)
				}
			}
			return core.Style{Width: core.Pct(100), AspectRatio: ratio, MaxHeight: core.Pt(browserDriveHeight), BorderWidth: browserFocusRing,
				BorderColor: ring, CornerRadius: ui.RadiusInset, Overflow: core.Hidden}
		}),
		Children: []core.Node{frame, sink, core.Show{When: d.focused.Get, Then: func(cx *core.Scope) core.Node {
			a.bindBrowserKeys(cx)
			return nil
		}}}}
}

// browserFoldView is the console and the dev servers, read when the fold
// opens and on Read again.
// It reads the watch shown each time: Try again starts another.
func (a *App) browserFoldView(cx *core.Scope) core.Node {
	type logLine struct{ Level, Text, Source string }
	type server struct {
		Port       int
		URL, Title string
	}
	type fold struct {
		Loading, Read, Drive, Clear bool
		Err                         string
		Lines                       []logLine
		Count, Errors               int
		Servers                     []server
	}
	content := derive(a, cx, func() fold {
		s := a.browser
		if s == nil || s.fold == nil {
			return fold{}
		}
		f := s.fold
		v := fold{Loading: f.loading, Read: f.read, Err: f.err, Drive: a.browserDriver() != nil}
		v.Clear = v.Drive && len(f.logs) > 0
		if s.state != nil {
			v.Errors = s.state.Errors
		}
		logs := f.logs
		if len(logs) > browserConsoleLines {
			logs = logs[len(logs)-browserConsoleLines:]
		}
		for _, l := range f.logs {
			if l.Level != "nav" {
				v.Count++
			}
		}
		for _, l := range logs {
			v.Lines = append(v.Lines, logLine{l.Level, l.Text, l.Source})
		}
		for i, sv := range f.servers {
			if i == 8 {
				break
			}
			v.Servers = append(v.Servers, server{sv.Port, sv.URL, sv.Title})
		}
		return v
	}, func(cx *core.Scope, v fold) core.Node {
		colors := ui.ColorsOf(cx)
		head := []core.Node{strong("Console")}
		if v.Read {
			head = append(head, muted(cx, plural(v.Count, "line", "lines")))
		}
		if v.Loading {
			head = append(head, ui.Spinner{Size: markSize, Label: "Reading the console"})
		}
		head = append(head, ui.Spacer{})
		if v.Clear {
			head = append(head, ui.Button{Text: "Clear", Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: a.on(a.clearBrowserConsole)})
		}
		head = append(head, ui.IconButton{Icon: lucide.RefreshCw, Label: "Read the console again", Disabled: func() bool { return v.Loading },
			OnPress: a.on(a.readBrowserFold)})
		children := []core.Node{row(head...)}
		if v.Err != "" {
			children = append(children, failed("Reading the console", v.Err, a.on(a.readBrowserFold)))
		}
		var lines []core.Node
		for _, l := range v.Lines {
			if l.Level == "nav" {
				lines = append(lines, core.Text{Content: "→ " + browserDisplayURL(l.Text), Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted), MaxLines: 1})
				continue
			}
			color := colors.Text
			switch l.Level {
			case "error":
				color = colors.Danger
			case "warning", "warn":
				color = colors.Warn
			}
			text := l.Text
			if src := browserLogSource(l.Source); src != "" {
				text += "  " + src
			}
			lines = append(lines, core.Text{Content: text, Style: ui.TypeCode, StyleFunc: ui.Colored(color), MaxLines: 4})
		}
		switch {
		case v.Read && len(lines) == 0 && v.Err == "":
			children = append(children, muted(cx, "Nothing yet. Logs, errors, and failed loads show here."))
		case len(lines) > 0:
			children = append(children, ui.ScrollView{TestID: "browser-console", Style: core.Style{MaxHeight: core.Pt(browserConsoleHeight)},
				Children: []core.Node{core.View{Selectable: true, Style: core.Style{Gap: workspaceui.SpaceXS}, Children: lines}}})
		}
		if len(v.Servers) > 0 {
			children = append(children, strong("Running on the server's machine"))
			for _, sv := range v.Servers {
				label := []core.Node{core.Text{Content: fmt.Sprintf("localhost:%d", sv.Port), Style: ui.TypeCode}}
				if sv.Title != "" {
					label = append(label, core.Text{Content: sv.Title, Style: ui.TypeCaption, MaxLines: 1, StyleFunc: ui.Colored(colors.Muted)})
				}
				r := []core.Node{core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: label}}
				if v.Drive {
					url := sv.URL
					r = append(r, ui.Button{Text: "Open", Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
						OnPress: a.on(func() { a.openInBrowser(a.browser, url) })})
				}
				children = append(children, row(r...))
			}
		}
		return column(children...)
	})
	title := "Console and servers"
	return ui.Collapsible{TestID: "browser-fold", Variant: ui.CollapsibleArrowLeft, Text: title,
		Trigger: []core.Node{core.Text{ContentFunc: a.textOf(func() string {
			if s := a.browser; s != nil && s.state != nil && s.state.Errors > 0 {
				return title + " · " + plural(s.state.Errors, "error", "errors")
			}
			return title
		}), Style: ui.TypeBody, MaxLines: 1}},
		Open: follow(a, func() bool { s := a.browser; return s != nil && s.fold != nil && s.fold.open }),
		OnOpenChange: func(o bool) {
			s := a.browser
			if s == nil {
				return
			}
			if s.fold == nil {
				s.fold = &browserFold{}
			}
			s.fold.open = o
			if o {
				a.readBrowserFold()
			}
			a.changed()
		},
		Content: content}
}

// browserLogSource is where a console line came from, without its
// server's address.
func browserLogSource(src string) string {
	for _, scheme := range []string{"http://", "https://"} {
		if rest, ok := strings.CutPrefix(src, scheme); ok {
			if i := strings.IndexByte(rest, '/'); i >= 0 {
				return rest[i:]
			}
			return ""
		}
	}
	return src
}

// readBrowserFold reads the page's console and the servers running on
// the server's machine (the owner's alone: others get none).
func (a *App) readBrowserFold() {
	s := a.browser
	if s == nil || s.fold == nil || s.fold.loading {
		return
	}
	f := s.fold
	f.loading = true
	var logs []pocket.BrowserLog
	var servers []pocket.BrowserServer
	a.request("Reading the browser's console", func(ctx context.Context, c *pocket.Client) error {
		var err error
		if logs, err = c.BrowserConsole(ctx, s.session); err != nil {
			return err
		}
		servers, err = c.BrowserServers(ctx, s.session)
		return err
	}, func(err error) {
		if a.browser != s || s.fold != f {
			return
		}
		f.loading = false
		f.read = true
		f.err = ""
		if err != nil {
			f.err = err.Error()
			return
		}
		f.logs, f.servers = logs, servers
	})
}

// clearBrowserConsole empties the page's console, then reads it again.
func (a *App) clearBrowserConsole() {
	s := a.browser
	if a.browserDriver() == nil || s.fold == nil {
		return
	}
	a.request("Clearing the console", func(ctx context.Context, c *pocket.Client) error {
		_, err := c.BrowserClear(ctx, s.session)
		return err
	}, func(err error) {
		if a.browser != s || err != nil {
			if err != nil {
				a.toast("Clearing the console: " + err.Error())
			}
			return
		}
		s.fold.logs = nil
		a.readBrowserFold()
	})
}

// openBrowserPage opens the browser at its last address while no page is
// open: only on a press, never by itself.
func (a *App) openBrowserPage() {
	a.browserAct("Opening the browser", func(c *pocket.Client, ctx context.Context, id int) (*pocket.BrowserState, error) {
		return c.BrowserOpen(ctx, id, nil)
	})
}

// browserKeysHint says where keys go while the person drives.
func browserKeysHint() string {
	return "Click the page to use it. While it has the focus, keys go to Pi's browser; " + keyName("Cmd") + "+V pastes there."
}
