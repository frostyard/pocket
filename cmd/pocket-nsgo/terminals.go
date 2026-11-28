package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"runtime"
	"slices"
	"strings"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uiterm "github.com/nsgo-dev/nsgo/ui/terminal"
)

// terms is the Terminal place's state: the shells the server runs for the
// owner (pi-pocket-team's terminal module), and those Pocket shows, each
// with Ghostty's emulator (NSGo's terminal) over a TermConn.
type terms struct {
	on      bool
	list    []pocket.TerminalInfo
	open    map[string]*openTerm
	sel     string
	loading bool
	// probed is true once the module answered (or did not): the place
	// does not ask again each time it shows.
	probed bool
	busy   bool
	// libErr says why the emulator's library did not load.
	libErr string
	// dropped counts the shells Pocket stopped showing, so the view
	// attaches again to a shell it shows anew.
	dropped int
	// focused is whether a terminal has the keyboard focus, read as a key
	// goes down: the window's Ctrl shortcuts that shells use then stand
	// aside.
	focused bool
}

// openTerm is a shell Pocket shows.
type openTerm struct {
	conn *pocket.TermConn
	// term is the emulator over conn, and ref its view's.
	term   *terminal.Terminal
	ref    *terminal.Ref
	title  string
	exited bool
	code   int
}

// loadTerminals lists the shells, and finds out whether the server has the
// terminal module.
func (a *App) loadTerminals() {
	if a.terms.loading {
		return
	}
	a.terms.loading = true
	var list []pocket.TerminalInfo
	var on bool
	a.request("Listing terminals", func(ctx context.Context, c *pocket.Client) error {
		var err error
		list, on, err = c.Terminals(ctx)
		return err
	}, func(err error) {
		a.terms.loading, a.terms.probed = false, true
		if err == nil {
			a.terms.on = on
			a.setTerminals(list)
		}
	})
}

// terminalsChanged takes the list the module sends when it changes.
func (a *App) terminalsChanged(data json.RawMessage) {
	var list []pocket.TerminalInfo
	if json.Unmarshal(data, &list) == nil {
		a.terms.on = true
		a.setTerminals(list)
	}
}

func (a *App) setTerminals(list []pocket.TerminalInfo) {
	a.terms.list = list
	listed := map[string]bool{}
	for _, t := range list {
		listed[t.ID] = true
	}
	// A shell that left the list (ended in the web app, or exited and
	// dropped by the module) leaves Pocket too, with its scrollback.
	for id := range a.terms.open {
		if !listed[id] {
			a.dropTerminal(id)
		}
	}
	if !listed[a.terms.sel] {
		a.terms.sel = ""
		if len(list) > 0 {
			a.terms.sel = list[len(list)-1].ID
		}
	}
}

// liveTerminals counts the shells that have not exited.
func (a *App) liveTerminals() int {
	n := 0
	for _, t := range a.terms.list {
		if !t.Exited {
			n++
		}
	}
	return n
}

// attach shows shell id: a connection to it, and an emulator over that.
// The connection renders the shell's history before the emulator reads it
// (terminalReplay, ADR-0007).
func (a *App) attach(id string) *openTerm {
	if ot := a.terms.open[id]; ot != nil {
		return ot
	}
	if a.link.client == nil {
		return nil
	}
	if err := terminal.Load(); err != nil {
		a.terms.libErr = err.Error()
		return nil
	}
	conn := a.link.client.OpenTerminal(id)
	conn.Replay = terminalReplay
	ot := &openTerm{conn: conn, ref: &terminal.Ref{}, code: -1}
	opts := a.termOptions(conn)
	opts.OnTitle = func(title string) {
		a.post(func() { ot.title = title })
	}
	opts.OnExit = func(int) {
		code := conn.ExitCode()
		a.post(func() {
			ot.exited, ot.code = true, code
		})
	}
	term, err := terminal.New(opts)
	if err != nil {
		_ = conn.Close()
		a.terms.libErr = err.Error()
		return nil
	}
	ot.term = term
	if a.terms.open == nil {
		a.terms.open = map[string]*openTerm{}
	}
	a.terms.open[id] = ot
	return ot
}

// termOptions are the emulator's options for a shell on the server. What
// the server sends is the server's: the emulator reads it through
// shellOutput, which keeps a shell's directory, clipboard and notification
// sequences from it.
func (a *App) termOptions(conn *pocket.TermConn) terminal.Options {
	return terminal.Options{Conn: shellConn{TermConn: conn, out: newShellOutput(conn)}}
}

// shellConn is a TermConn whose output the emulator reads through
// shellOutput; its Write, Resize and Close are the TermConn's.
type shellConn struct {
	*pocket.TermConn
	out *shellOutput
}

func (c shellConn) Read(p []byte) (int, error) { return c.out.Read(p) }

// terminalView is the view of a shell on the server. It leaves NSGo's
// clipboard permissions off: what the server prints may neither write the
// desktop's clipboard (OSC 52), which the next paste into a local terminal
// would run, nor read it. Copy and paste are the person's own keys.
func terminalView(term *terminal.Terminal, ref *terminal.Ref) uiterm.View {
	return uiterm.View{
		Terminal: term, Ref: ref, AutoFocus: true, Label: "Terminal input", TestID: "terminal",
		AllowClipboardRead: false, AllowClipboardWrite: false,
		Keybinds: terminalZoomKeys, Style: ui.FillRest,
	}
}

// terminalZoomKeys leave the terminal's font size keys to the window: the
// terminal's zoom zooms the whole window, as Pocket's keys do, not one
// font (bindTerminalZoom).
var terminalZoomKeys = []terminal.Keybind{
	{Key: "mod+=", Action: terminal.Ignore},
	{Key: "mod+shift+=", Action: terminal.Ignore},
	{Key: "mod+-", Action: terminal.Ignore},
	{Key: "mod+0", Action: terminal.Ignore},
}

// bindTerminalZoom binds the font size keys to the window's zoom while a
// terminal has the focus. The terminal binds its keys anew as it takes the
// focus, and the newest binding of a key wins: these are bound after.
func (a *App) bindTerminalZoom(cx *core.Scope) {
	bind := func(key string, fn func()) {
		cx.OnKeyWith(key, core.KeyOptions{When: core.KeyAlways, Repeat: true}, a.on(fn))
	}
	bind("mod+=", func() { a.zoomBy(1) })
	bind("mod+shift+=", func() { a.zoomBy(1) })
	bind("mod+-", func() { a.zoomBy(-1) })
	bind("mod+0", func() { a.setZoom(1) })
}

// terminalAccess is what a shell's view may ask of the platform. A link a
// shell prints is the server's: it opens with a.openURL only on the web or
// in mail, never as a file or another program's address (safeLink), and
// the view never opens one itself.
type terminalAccess struct{ a *App }

func (t terminalAccess) Allows(r core.AccessRequest) bool {
	if r.Permission != core.AccessOpenURL {
		return true
	}
	link, a := r.Resource, t.a
	a.post(func() {
		if safeLink(link) {
			a.openURL(link)
		} else {
			a.toast("Only web and mail links open from a terminal")
		}
	})
	return false
}

func (terminalAccess) WebHosts() []string { return nil }

// safeLink reports whether a link from a terminal may open: http, https
// or mailto, and nothing else (no file:, smb: or an app's own scheme).
func safeLink(link string) bool {
	u, err := url.Parse(link)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.Host != ""
	case "mailto":
		return true
	}
	return false
}

// newTerminal starts a shell in place and shows it.
func (a *App) newTerminal(place pocket.TerminalPlace) {
	if a.terms.busy {
		return
	}
	a.terms.busy = true
	var id string
	a.console.Add(levelCommand, "terminal", "New terminal")
	a.request("Starting a terminal", func(ctx context.Context, c *pocket.Client) error {
		var err error
		id, err = c.StartTerminal(ctx, place, 30, 100)
		return err
	}, func(err error) {
		a.terms.busy = false
		if err != nil {
			return
		}
		a.goPlace("x:terminal")
		a.terms.sel = id
		a.loadTerminals()
	})
}

// endTerminal ends a shell on the server.
func (a *App) endTerminal(id string) {
	a.dropTerminal(id)
	a.request("Ending the terminal", func(ctx context.Context, c *pocket.Client) error {
		return c.EndTerminal(ctx, id)
	}, func(error) { a.loadTerminals() })
	if a.terms.sel == id {
		a.terms.sel = ""
		for _, t := range a.terms.list {
			if t.ID != id {
				a.terms.sel = t.ID
			}
		}
	}
}

// closeTerminals stops reading every shell: the server ends them a minute
// later unless something polls them again.
func (a *App) closeTerminals() {
	for id := range a.terms.open {
		a.dropTerminal(id)
	}
}

// dropTerminal stops showing shell id: its emulator and its connection
// close.
func (a *App) dropTerminal(id string) {
	if ot := a.terms.open[id]; ot != nil {
		_ = ot.term.Close()
		delete(a.terms.open, id)
		a.terms.dropped++
	}
}

// termTab is a shell's tab as the strip draws it.
type termTab struct {
	ID, Title, Tip   string
	Exited, Selected bool
}

// termStrip is what the strip of shells shows.
type termStrip struct {
	Tabs []termTab
	Live int
	Busy bool
}

// termBody is what the place shows under the strip.
type termBody struct {
	// Kind is "probe" (the module has not answered), "off", "lib" (the
	// emulator did not load), "none" (no shell chosen) or "show".
	Kind   string
	LibErr string
	// First is true when the server runs no shell at all.
	First bool
	// ID is the shell shown, Client whether there is a client to reach
	// it, and Dropped terms.dropped, so a shell shown anew attaches.
	ID      string
	Client  bool
	Dropped int
}

// termEnd is how the shell shown ended, "" while it runs.
type termEnd struct {
	ID, Note string
}

// tabTitleRoom is how many characters of a shell's title its tab shows.
const tabTitleRoom = 28

// spinnerSide is the side of the strip's spinner, an icon's.
const spinnerSide core.Points = 14

// terminalPane is the Terminal place: a strip of the shells, and the one
// chosen.
func (a *App) terminalPane(cx *core.Scope) core.Node {
	return core.View{TestID: "terminal-place", Style: ui.FillRest, StyleFunc: func() core.Style {
		return core.Style{Background: ui.ColorsOf(cx).Background()}
	}, Children: []core.Node{
		a.terminalStrip(cx),
		a.terminalBody(cx),
		a.terminalEnded(cx),
	}}
}

// terminalStrip is the strip of the shells: a tab each, New, and how to
// copy and paste.
func (a *App) terminalStrip(cx *core.Scope) core.Node {
	return derive(a, cx, func() termStrip {
		v := termStrip{Live: a.liveTerminals(), Busy: a.terms.busy}
		for _, info := range a.terms.list {
			title := info.Title
			if ot := a.terms.open[info.ID]; ot != nil && ot.title != "" {
				title = ot.title
			}
			v.Tabs = append(v.Tabs, termTab{ID: info.ID, Title: title, Tip: a.homePath(info.Cwd), Exited: info.Exited, Selected: info.ID == a.terms.sel})
		}
		return v
	}, func(cx *core.Scope, v termStrip) core.Node {
		var items []core.Node
		for _, t := range v.Tabs {
			items = append(items, a.terminalTab(cx, t))
		}
		if v.Busy {
			items = append(items, ui.Spinner{Size: spinnerSide, Label: "Starting a terminal"})
		}
		label := "New terminal in the server's home folder"
		if v.Live >= 4 {
			label = "The server runs 4 terminals at most: end one first"
		}
		full := v.Live >= 4 || v.Busy
		items = append(items,
			ui.IconButton{Icon: lucide.Plus, Label: label, TestID: "terminal-new", Disabled: func() bool { return full },
				OnPress: a.on(func() { a.newTerminal(pocket.TerminalPlace{}) })},
			ui.Spacer{},
			muted(cx, a.terminalHint()))
		return core.View{TestID: "terminal-strip", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter,
			Gap: workspaceui.SpaceXS, Padding: core.Symmetric(workspaceui.SpaceS, workspaceui.SpaceM), Borders: core.Edges{Bottom: 1}},
			StyleFunc: func() core.Style {
				return core.Style{Background: workspaceui.ColorsOf(cx).Chrome(), BorderColor: ui.ColorsOf(cx).Line()}
			}, Children: items}
	})
}

// terminalTab is a shell's tab: its title (the one its shell set, else
// the module's), muted once it exited, its folder as the tooltip, and End.
func (a *App) terminalTab(cx *core.Scope, t termTab) core.Node {
	colors, kit := ui.ColorsOf(cx), workspaceui.ColorsOf(cx)
	id := t.ID
	ink := colors.Text
	if t.Exited {
		ink = colors.Muted
	}
	tab := base.Button{
		Label: t.Title, TestID: "terminal-tab-" + id, Selected: func() bool { return t.Selected },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceXS,
			Padding: core.Symmetric(workspaceui.SpaceXS, workspaceui.SpaceS), CornerRadius: ui.RadiusControl},
		StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
		OnPress:   func(core.PressEvent) { a.terms.sel = id; a.changed() },
		Children: []core.Node{
			ui.Icon(lucide.SquareTerminal, spinnerSide, ink),
			core.Text{Content: truncate(t.Title, tabTitleRoom), MaxLines: 1, Style: ui.TypeBody, StyleFunc: ui.Colored(ink)},
		},
	}
	var trigger core.Node = tab
	if t.Tip != "" {
		trigger = ui.Tooltip{Text: t.Tip, Trigger: tab}
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, CornerRadius: ui.RadiusControl},
		StyleFunc: func() core.Style {
			if t.Selected {
				return core.Style{Background: kit.Selected()}
			}
			return core.Style{}
		},
		Children: []core.Node{
			trigger,
			ui.IconButton{Icon: lucide.X, Label: "End this terminal", TestID: "terminal-end-" + id, OnPress: a.on(func() { a.endTerminal(id) })},
		}}
}

// terminalBody is the shell chosen, or why there is none.
func (a *App) terminalBody(cx *core.Scope) core.Node {
	return derive(a, cx, func() termBody {
		t := &a.terms
		switch {
		case !t.probed:
			return termBody{Kind: "probe"}
		case !t.on:
			return termBody{Kind: "off"}
		case t.libErr != "":
			return termBody{Kind: "lib", LibErr: t.libErr}
		case a.terminalShown() == nil:
			return termBody{Kind: "none", First: len(t.list) == 0}
		}
		return termBody{Kind: "show", ID: t.sel, Client: a.link.client != nil, Dropped: t.dropped}
	}, func(cx *core.Scope, v termBody) core.Node {
		fill := func(n core.Node) core.Node {
			return core.View{Style: ui.FillRest.Merge(core.Style{JustifyContent: core.JustifyCenter}), Children: []core.Node{n}}
		}
		switch v.Kind {
		case "probe":
			if !a.terms.loading {
				a.post(a.loadTerminals)
			}
			return core.View{Style: ui.FillRest.Merge(core.Style{Padding: core.All(workspaceui.SpaceL)}), Children: []core.Node{loading()}}
		case "off":
			return fill(empty(lucide.SquareTerminal, "No terminal module", "This server's terminal module is off, or not installed."))
		case "lib":
			return a.terminalLibProblem(v.LibErr)
		case "none":
			var actions []core.Node
			if v.First {
				actions = append(actions, ui.Button{Text: "New terminal", Variant: ui.ButtonPrimary, TestID: "terminal-first",
					Disabled: follow(a, func() bool { return a.terms.busy }),
					OnPress:  a.on(func() { a.newTerminal(pocket.TerminalPlace{}) })})
			}
			return fill(empty(lucide.SquareTerminal, "No terminal", "A shell on the server, as you. Start one here, or from a session's details in its folder.", actions...))
		}
		ot := a.attach(v.ID)
		if ot == nil {
			if a.terms.libErr != "" {
				return a.terminalLibProblem(a.terms.libErr)
			}
			return fill(core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: workspaceui.SpaceS},
				Children: []core.Node{ui.Spinner{Size: spinnerSide, Label: "Connecting"}, muted(cx, "Connecting…")}})
		}
		return termPane{a: a, ot: ot}
	})
}

// terminalLibProblem says why there is no emulator.
func (a *App) terminalLibProblem(err string) core.Node {
	return core.View{Style: core.Style{Padding: core.All(workspaceui.SpaceL)}, Children: []core.Node{
		failed("The terminal emulator did not load", err, nil),
	}}
}

// terminalShown is the shell chosen, nil with none.
func (a *App) terminalShown() *pocket.TerminalInfo {
	for i := range a.terms.list {
		if a.terms.list[i].ID == a.terms.sel {
			return &a.terms.list[i]
		}
	}
	return nil
}

// terminalEnded says how the shell shown ended, with Close: it exited with
// a code, or the connection to it went.
func (a *App) terminalEnded(cx *core.Scope) core.Node {
	return derive(a, cx, func() termEnd {
		t := &a.terms
		info := a.terminalShown()
		if !t.probed || !t.on || t.libErr != "" || info == nil {
			return termEnd{}
		}
		ot := t.open[info.ID]
		if (ot == nil || !ot.exited) && !info.Exited {
			return termEnd{}
		}
		code := -1
		if ot != nil {
			code = ot.code
		}
		if info.ExitCode != nil {
			code = *info.ExitCode
		}
		return termEnd{ID: info.ID, Note: terminalEndNote(code)}
	}, func(cx *core.Scope, v termEnd) core.Node {
		if v.Note == "" {
			return nil
		}
		id := v.ID
		return core.View{TestID: "terminal-ended", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS,
			Padding: core.Symmetric(workspaceui.SpaceS, workspaceui.SpaceM)}, Children: []core.Node{
			core.Text{Content: v.Note, Style: ui.TypeBody.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}),
				StyleFunc: ui.Colored(ui.ColorsOf(cx).Warn), Selectable: core.SelectableOn},
			button("Close", a.on(func() { a.endTerminal(id) })),
		}}
	})
}

// terminalEndNote says how a shell ended: its exit code, or a negative
// code for a connection that went.
func terminalEndNote(code int) string {
	if code < 0 {
		return "Disconnected from the shell."
	}
	return fmt.Sprintf("The shell exited (code %d).", code)
}

// termPane is the shown shell's view. While it has the focus, the window's
// Ctrl keys that shells use stand aside (terms.focused, bindKeys) and its
// zoom keys zoom the window; what it may ask of the platform is
// terminalAccess's.
type termPane struct {
	a  *App
	ot *openTerm
}

func (p termPane) Render(cx *core.Scope) core.Node {
	a := p.a
	cx.ProvideAccess(terminalAccess{a: a})
	focused := core.NewSignal(cx, false)
	view := terminalView(p.ot.term, p.ot.ref)
	view.OnFocus = func() { a.terms.focused = true; focused.Set(true) }
	view.OnBlur = func() { a.terms.focused = false; focused.Set(false) }
	return core.View{Style: ui.FillRest.Merge(core.Style{Padding: core.All(workspaceui.SpaceS)}), Children: []core.Node{
		view,
		core.Show{When: focused.Get, Then: func(cx *core.Scope) core.Node {
			a.bindTerminalZoom(cx)
			return nil
		}},
	}}
}

// terminalHint says how to copy and paste in a terminal.
func (a *App) terminalHint() string {
	if runtime.GOOS == "darwin" {
		return "⌘C copy · ⌘V paste"
	}
	return "Ctrl Shift C copy · Ctrl Shift V paste"
}

// terminalsIn lists the shells in a folder, for a session's details.
func (a *App) terminalsIn(cwd string) []pocket.TerminalInfo {
	var out []pocket.TerminalInfo
	for _, t := range a.terms.list {
		if t.Cwd == cwd && !t.Exited {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(x, y pocket.TerminalInfo) int { return int(x.StartedAt - y.StartedAt) })
	return out
}

// shellOutput is a shell's output as the emulator reads it. It passes the
// operating system commands (OSC) that draw the screen: titles (0, 1, 2),
// colors (4, 10, 11, 12 and their resets 104, 110, 111, 112), hyperlinks
// (8), the pointer's shape (22) and prompt marks (133). It drops the
// others: a directory a shell reports (7) would have a Ctrl-click open
// the paths it prints as the desktop's files; the clipboard (52, 5522)
// and notifications (9, 777) are the desktop's, not the server's.
type shellOutput struct {
	r     io.Reader
	state outState
	// head holds ESC ] and the command's number until the number is known.
	head []byte
	out  []byte
	buf  []byte
	err  error
}

type outState uint8

const (
	outText    outState = iota
	outEsc              // ESC, held
	outHead             // the command's number
	outPass             // a command passed
	outPassEsc          // ESC in a command passed, held
	outDrop             // a command dropped
	outDropEsc          // ESC in a command dropped
)

const (
	bel = 0x07
	esc = 0x1b
	can = 0x18
	sub = 0x1a
)

// shellCommands are the OSC numbers a shell's output may send the emulator.
var shellCommands = map[string]bool{
	"0": true, "1": true, "2": true, "4": true, "8": true, "10": true, "11": true, "12": true,
	"22": true, "104": true, "110": true, "111": true, "112": true, "133": true,
}

func newShellOutput(r io.Reader) *shellOutput { return &shellOutput{r: r} }

func (s *shellOutput) Read(p []byte) (int, error) {
	for len(s.out) == 0 && s.err == nil {
		if len(s.buf) < len(p) {
			s.buf = make([]byte, len(p))
		}
		n, err := s.r.Read(s.buf[:len(p)])
		s.filter(s.buf[:n])
		s.err = err
	}
	if len(s.out) > 0 {
		n := copy(p, s.out)
		s.out = s.out[n:]
		return n, nil
	}
	return 0, s.err
}

// filter adds what passes of data to s.out.
func (s *shellOutput) filter(data []byte) {
	for i := 0; i < len(data); i++ {
		b := data[i]
		switch s.state {
		case outText:
			if b == esc {
				s.state = outEsc
				continue
			}
			s.out = append(s.out, b)
		case outEsc:
			switch b {
			case ']':
				s.head = append(s.head[:0], esc, ']')
				s.state = outHead
			case esc:
				s.out = append(s.out, esc)
			default:
				s.out = append(s.out, esc, b)
				s.state = outText
			}
		case outHead:
			passed := shellCommands[string(s.head[2:])]
			switch {
			case b >= '0' && b <= '9' && len(s.head) < 8:
				s.head = append(s.head, b)
			case b == ';' && passed:
				s.out = append(append(s.out, s.head...), b)
				s.state = outPass
			case b == bel && passed:
				s.out = append(append(s.out, s.head...), b)
				s.state = outText
			case b == esc && passed:
				s.out = append(s.out, s.head...)
				s.state = outPassEsc
			case b == esc:
				s.state = outDropEsc
			case b == bel || b == can || b == sub:
				s.state = outText
			default:
				s.state = outDrop
			}
		case outPass:
			switch b {
			case esc:
				s.state = outPassEsc
			case bel, can, sub:
				s.out = append(s.out, b)
				s.state = outText
			default:
				s.out = append(s.out, b)
			}
		case outPassEsc, outDropEsc:
			if b == '\\' {
				if s.state == outPassEsc {
					s.out = append(s.out, esc, b)
				}
				s.state = outText
				continue
			}
			// Another sequence ends the command: ESC starts it.
			s.state = outEsc
			i--
		case outDrop:
			switch b {
			case esc:
				s.state = outDropEsc
			case bel, can, sub:
				s.state = outText
			}
		}
	}
}
