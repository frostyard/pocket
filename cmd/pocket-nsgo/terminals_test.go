package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"
	"unicode/utf16"

	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/frostyard/pocket/internal/pocket"
)

// TestTerminalOptionsKeepTheServerOffTheDesktop is the guard of
// frostyard/pocket#3's review, blocking point 1: what a shell on the
// server prints may not read or write the desktop's clipboard (OSC 52),
// nor open links other than web and mail ones. It needs no emulator
// library.
func TestTerminalOptionsKeepTheServerOffTheDesktop(t *testing.T) {
	if v := terminalView(nil, nil); v.AllowClipboardRead || v.AllowClipboardWrite {
		t.Errorf("the server's programs may read (%v) or write (%v) the desktop's clipboard", v.AllowClipboardRead, v.AllowClipboardWrite)
	}
	for link, want := range map[string]bool{
		"https://example.org/x":      true,
		"http://example.org":         true,
		"mailto:someone@example.org": true,
		"file:///etc/passwd":         false,
		"smb://example.org/share":    false,
		"vscode://open?x":            false,
		"https:no-host":              false,
		"/etc/hosts":                 false,
	} {
		if got := safeLink(link); got != want {
			t.Errorf("safeLink(%q) = %v, want %v", link, got, want)
		}
	}
	// The emulator reads the shell through the output filter.
	client, _ := pocket.NewClient("http://pocket.example.org", "tok")
	conn := client.OpenTerminal("s1")
	defer conn.Close()
	if c, ok := (&App{}).termOptions(conn).Conn.(shellConn); !ok || c.TermConn != conn || c.out == nil {
		t.Error("the emulator reads the shell's output as it comes, unfiltered")
	}
}

// TestTerminalLinksOpenThroughThePocketsRules: the view never opens a link
// itself; a web or mail link opens with a.openURL, another is refused, and
// the window says so.
func TestTerminalLinksOpenThroughThePocketsRules(t *testing.T) {
	opts := testOptions(t)
	var opened []string
	var mu sync.Mutex
	opts.OpenURL = func(u string) error {
		mu.Lock()
		defer mu.Unlock()
		opened = append(opened, u)
		return nil
	}
	app, a := startWindow(t, opts, teamFixture)
	access := terminalAccess{a: a}
	if !access.Allows(core.AccessRequest{Permission: core.AccessClipboard}) {
		t.Error("the terminal's access refuses the person's own copy and paste")
	}
	for _, link := range []string{"https://example.org/x", "mailto:team@example.org", "file:///etc/passwd", "smb://example.org/share"} {
		if access.Allows(core.AccessRequest{Permission: core.AccessOpenURL, Resource: link}) {
			t.Errorf("the terminal's view opens %s itself", link)
		}
	}
	app.WaitFor("text:Only web and mail links open from a terminal", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(opened) == 2
	})
	mu.Lock()
	defer mu.Unlock()
	if opened[0] != "https://example.org/x" || opened[1] != "mailto:team@example.org" {
		t.Errorf("opened %q, want the web and the mail link", opened)
	}
}

// TestShellOutputKeepsTheScreenAndDropsTheDesktops checks that the
// sequences a shell prints to report its directory, reach the clipboard or
// notify do not reach the emulator, whole or a byte at a time, and that
// the text and the screen's sequences around them do.
func TestShellOutputKeepsTheScreenAndDropsTheDesktops(t *testing.T) {
	const payload = "ZnJvbS1zZXJ2ZXI=" // "from-server"
	const kept = "界📝\x1b[32mhello\x1b[0m\x1b]8;;https://example.org\x07site\x1b]8;;\x07\x1b]2;title\x1b\\\x1b]110\x1b\\\x1b]104\x07\x1b]133;A\x07"
	reads := map[string]func(io.Reader) io.Reader{"whole": func(r io.Reader) io.Reader { return r }, "bytes": iotest.OneByteReader}
	for _, sequence := range []string{
		"\x1b]7;file://localhost/home/team\x07",
		"\x1b]7;/home/team\x1b\\",
		"\x1b]52;c;" + payload + "\x1b\\",
		"\x1b]52;c;" + payload + "\x07",
		"\x1b]52;c;?\x07",
		"\x1b]5522;type=write;" + payload + "\x1b\\",
		"\x1b]9;" + payload + "\x07",
		"\x1b]777;notify;" + payload + ";x\x07",
		"\x1b]1337;CurrentDir=/home/team\x07",
	} {
		for name, read := range reads {
			b, err := io.ReadAll(newShellOutput(read(strings.NewReader("before" + sequence + kept))))
			out := string(b)
			if err != nil || out != "before"+kept {
				t.Errorf("%s: output around %q came out as %q, %v", name, sequence, out, err)
			}
		}
	}
	// A sequence cut short by another passes the other.
	b, _ := io.ReadAll(newShellOutput(iotest.OneByteReader(strings.NewReader("a\x1b]7;/x\x1b[1mb\x1b]2;t\x1b]52;c;" + payload + "\x07c"))))
	if got := string(b); got != "a\x1b[1mb\x1b]2;tc" {
		t.Errorf("cut sequences came out as %q", got)
	}
}

// oneShell is a pocket.Client transport that serves one shell's poll from
// memory: its output once open is closed, then a poll that waits for the
// request to end. It keeps what the emulator sends.
type oneShell struct {
	output string
	open   chan struct{}
	mu     *sync.Mutex
	inputs *[]string
}

func (s oneShell) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasSuffix(r.URL.Path, "/input") && s.inputs != nil {
		var body struct {
			Data string `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		s.mu.Lock()
		*s.inputs = append(*s.inputs, body.Data)
		s.mu.Unlock()
		return reply(r, `{}`), nil
	}
	if r.URL.Path != "/api/x/terminal/poll" {
		return reply(r, `{}`), nil
	}
	if strings.Contains(r.URL.Query().Get("t"), ".0.") {
		select {
		case <-s.open:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		to := len(utf16.Encode([]rune(s.output)))
		body, _ := json.Marshal(map[string]any{"terminals": map[string]any{"s1": map[string]any{"data": s.output, "from": 0, "to": to}}})
		return reply(r, string(body)), nil
	}
	<-r.Context().Done()
	return nil, r.Context().Err()
}

// needEmulator skips a test when NSGo's terminal library does not load:
// the other tests run without it.
func needEmulator(t *testing.T) {
	t.Helper()
	if err := terminal.Load(); err != nil {
		t.Skipf("the terminal library does not load: %v", err)
	}
}

// TestServerOutputCannotReachTheClipboard prints an OSC 52 write and read
// through a TermConn into Ghostty's emulator, as a shell on the server can
// print them, and checks that the desktop's clipboard keeps what it had
// and is not read, with the view and the connection Pocket gives its
// terminals. A control run without the guards shows that the test sees
// such a write.
func TestServerOutputCannotReachTheClipboard(t *testing.T) {
	needEmulator(t)
	secret := base64.StdEncoding.EncodeToString([]byte("local-secret"))
	const out = "\x1b]52;c;ZnJvbS1zZXJ2ZXI=\x1b\\\x1b]52;c;?\x07é🙂 printed\r\n\x1b[6n" // "from-server"
	run := func(control bool) (string, []string) {
		client, _ := pocket.NewClient("http://pocket.example.org", "tok")
		open := make(chan struct{})
		var mu sync.Mutex
		var inputs []string
		client.HTTP = &http.Client{Transport: oneShell{output: out, open: open, mu: &mu, inputs: &inputs}}
		conn := client.OpenTerminal("s1")
		opts := (&App{}).termOptions(conn)
		if control {
			opts.Conn = conn
		}
		term, err := terminal.New(opts)
		if err != nil {
			t.Fatal(err)
		}
		defer term.Close()
		var scope *core.Scope
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			scope = cx
			v := terminalView(term, nil)
			if control {
				v.AllowClipboardRead, v.AllowClipboardWrite = true, true
			}
			return v
		}, nsgotest.Size(640, 400))
		app.Post(func() { scope.SetClipboard("local-secret") })
		app.Settle()
		close(open)
		// The cursor report the output ends with comes after any reply to
		// the read before it.
		app.WaitUntil(10*time.Second, func() bool {
			mu.Lock()
			defer mu.Unlock()
			return strings.Contains(strings.Join(inputs, ""), "R")
		})
		if !strings.Contains(term.Text(), "é🙂 printed") {
			t.Fatalf("the output never showed: %q", term.Text())
		}
		app.Settle()
		mu.Lock()
		defer mu.Unlock()
		return app.Clipboard, inputs
	}
	if got, _ := run(true); got != "from-server" {
		t.Fatalf("control: without the guards the clipboard is %q; the test does not see an OSC 52 write", got)
	}
	got, inputs := run(false)
	if got != "local-secret" {
		t.Errorf("the server's output wrote the desktop's clipboard: %q", got)
	}
	if strings.Contains(strings.Join(inputs, ""), secret) {
		t.Errorf("the server's output read the desktop's clipboard: %q", inputs)
	}
}

// replayShell serves history once, then a live query after the test permits it.
// Seeing the second poll proves the emulator consumed all replay bytes; a typed
// marker queued afterward proves any earlier replies have drained too.
type replayShell struct {
	mu          sync.Mutex
	polls       int
	inputs      []string
	afterReplay chan struct{}
	live        chan struct{}
	typed       chan struct{}
	answered    chan struct{}
}

func (s *replayShell) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasSuffix(r.URL.Path, "/input") {
		var body struct {
			Data string `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		s.mu.Lock()
		s.inputs = append(s.inputs, body.Data)
		s.mu.Unlock()
		switch body.Data {
		case "typed":
			close(s.typed)
		case "\x1b[1;1R":
			select {
			case s.answered <- struct{}{}:
			default:
			}
		}
		return reply(r, `{}`), nil
	}
	if r.URL.Path != "/api/x/terminal/poll" {
		return reply(r, `{}`), nil
	}
	s.mu.Lock()
	s.polls++
	n := s.polls
	s.mu.Unlock()
	var output string
	switch n {
	case 1:
		output = "history prompt\r\n\x1b[6n\x1b[c\x1b]10;?\x07\x1b[>0q\x1b[H"
	case 2:
		close(s.afterReplay)
		select {
		case <-s.live:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		output = "\x1b[6n"
	default:
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	body, _ := json.Marshal(map[string]any{"terminals": map[string]any{"shell": map[string]any{"data": output, "from": n - 1, "to": n}}})
	return reply(r, string(body)), nil
}

// waitFor waits for ch, failing the test after a long while rather than
// hanging it.
func waitFor(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(20 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestTerminalReplayDoesNotWriteHistoricalReplies(t *testing.T) {
	needEmulator(t)
	server := &replayShell{afterReplay: make(chan struct{}), live: make(chan struct{}), typed: make(chan struct{}), answered: make(chan struct{}, 1)}
	app, a := startWindow(t, testOptions(t), func(a *App) {
		a.link.client, _ = pocket.NewClient("https://example.org", "test")
		a.link.client.HTTP = &http.Client{Transport: server}
	})
	var ot *openTerm
	app.Post(func() { ot = a.attach("shell") })
	app.Settle()
	if ot == nil {
		t.Fatalf("attach failed: %s", a.terms.libErr)
	}
	t.Cleanup(func() { _ = ot.term.Close() })
	waitFor(t, server.afterReplay, "the second poll")
	if !strings.Contains(ot.term.Text(), "history prompt") {
		t.Fatal("history was not restored")
	}
	ot.term.Send([]byte("typed"))
	waitFor(t, server.typed, "the typed keys")
	server.mu.Lock()
	got := append([]string(nil), server.inputs...)
	server.mu.Unlock()
	if len(got) != 1 || got[0] != "typed" {
		t.Fatalf("history wrote into live shell: %q", got)
	}
	close(server.live)
	waitFor(t, server.answered, "the live query's answer")
}

// TestTerminalReplayRendersTheScrollback: the replay keeps the scrollback
// and the screen, once each, and the title the history set.
func TestTerminalReplayRendersTheScrollback(t *testing.T) {
	needEmulator(t)
	var b strings.Builder
	for i := range 60 {
		b.WriteString("line " + string(rune('A'+i%26)) + string(rune('a'+i/26)) + "\r\n")
	}
	b.WriteString("\x1b]2;old title\x07prompt$ \x1b[6n")
	out, err := terminalReplay([]byte(b.String()), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "\x1b[6n") {
		t.Error("the replay carries the history's query")
	}
	term, err := terminal.New(terminal.Options{Conn: &replaySink{closed: make(chan struct{})}})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	term.Resize(80, 24)
	term.Feed(out)
	text := term.Text()
	for _, line := range []string{"line Aa", "line Hc", "prompt$"} {
		if n := strings.Count(text, line); n != 1 {
			t.Errorf("%q shows %d times in %q", line, n, text)
		}
	}
	if term.Title() != "old title" {
		t.Errorf("the title is %q", term.Title())
	}
	if out, err := terminalReplay(nil, 80, 24); out != nil || err != nil {
		t.Errorf("an empty history replays as %q, %v", out, err)
	}
}

// heldShell is a transport whose shell polls wait until the request ends:
// the shell stays connected and prints nothing.
type heldShell struct{}

func (heldShell) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path != "/api/x/terminal/poll" {
		return reply(r, `{}`), nil
	}
	<-r.Context().Done()
	return nil, r.Context().Err()
}

// withShells gives the fixture the terminal module and shells, the last
// chosen.
func withShells(transport http.RoundTripper, list ...pocket.TerminalInfo) func(a *App) {
	return func(a *App) {
		teamFixture(a)
		if transport != nil {
			a.link.client.HTTP = &http.Client{Transport: transport}
		}
		a.terms.on, a.terms.probed = true, true
		a.setTerminals(list)
		a.selected = "x:terminal"
	}
}

func shellIn(id, cwd string) pocket.TerminalInfo {
	return pocket.TerminalInfo{ID: id, Title: cwd[strings.LastIndex(cwd, "/")+1:], Cwd: cwd, StartedAt: pocket.Millis(fixtureNow.UnixMilli())}
}

// closeShells stops the test's shells before the window goes.
func closeShells(app *nsgotest.App, a *App) {
	app.Post(a.closeTerminals)
	app.Settle()
}

// TestTerminalPlaceShowsTheShells: a tab each, named by its shell, the
// shell's folder as its tooltip, New with the module's cap, and how to copy
// and paste; and what the place says with no module, no shell or no
// emulator.
func TestTerminalPlaceShowsTheShells(t *testing.T) {
	app, a := startWindow(t, testOptions(t), func(a *App) {
		withShells(nil, shellIn("s1", "/home/team"), shellIn("s2", "/home/team/projects/nsl"))(a)
		a.terms.libErr = "no library here"
	})
	app.Find("id:terminal-tab-s1 >> text:team")
	app.Find("id:terminal-tab-s2 >> text:nsl")
	if got := app.Find("id:terminal-tab-s2").Props.Description; got != "~/projects/nsl" {
		t.Errorf("the tab's tooltip is %q, want its shell's folder", got)
	}
	hint := "Ctrl Shift C copy · Ctrl Shift V paste"
	if runtime.GOOS == "darwin" {
		hint = "⌘C copy · ⌘V paste"
	}
	app.Find("text:" + hint)
	app.Find("label:New terminal in the server's home folder")
	app.Find("id:terminal-end-s1")
	app.Find("text:The terminal emulator did not load: no library here")

	// The module runs 4 at most.
	app.Post(func() {
		a.setTerminals([]pocket.TerminalInfo{shellIn("s1", "/a/1"), shellIn("s2", "/a/2"), shellIn("s3", "/a/3"), shellIn("s4", "/a/4")})
		a.changed()
	})
	app.WaitFor("label:The server runs 4 terminals at most: end one first", 5*time.Second)
	// A tab chooses its shell.
	app.Press("id:terminal-tab-s2")
	if a.terms.sel != "s2" {
		t.Errorf("the chosen shell is %q, want s2", a.terms.sel)
	}

	// No shell at all: New terminal.
	app.Post(func() { a.terms.libErr = ""; a.setTerminals(nil); a.changed() })
	app.WaitFor("text:No terminal", 5*time.Second)
	app.Find("text:A shell on the server, as you. Start one here, or from a session's details in its folder.")
	app.Find("id:terminal-first")

	// No module.
	app.Post(func() { a.terms.on = false; a.changed() })
	app.WaitFor("text:No terminal module", 5*time.Second)
	app.Find("text:This server's terminal module is off, or not installed.")
}

// terminalsRoute answers the module's list of shells; every other route
// is the fixture's 404.
type terminalsRoute struct{ list string }

func (r terminalsRoute) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Path == "/api/x/terminal/terminals" {
		return reply(req, r.list), nil
	}
	return snapshotHTTP{}.RoundTrip(req)
}

// TestTerminalPlaceFromTheSidebar goes to the place from the sidebar: it
// lists the shells and shows a tab each.
func TestTerminalPlaceFromTheSidebar(t *testing.T) {
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: terminalsRoute{list: `[{"id":"s1","title":"team","cwd":"/home/team","startedAt":1}]`}}
		a.terms.on = true
		a.terms.libErr = "no library here"
	})
	app.Press("id:place-terminal")
	app.WaitFor("id:terminal-tab-s1 >> text:team", 5*time.Second)
	app.Find("id:terminal-strip")
	app.Find("text:The terminal emulator did not load: no library here")
	if a.terms.sel != "s1" {
		t.Errorf("the chosen shell is %q, want the newest", a.terms.sel)
	}
}

// TestAShellThatExitedSaysSo: a shell that exited says so with its code,
// and Close ends it.
func TestAShellThatExitedSaysSo(t *testing.T) {
	needEmulator(t)
	code := 3
	ended := shellIn("s1", "/home/team")
	ended.Exited, ended.ExitCode = true, &code
	app, a := startWindow(t, testOptions(t), withShells(heldShell{}, ended))
	t.Cleanup(func() { closeShells(app, a) })
	app.WaitFor("id:terminal-ended >> text:The shell exited (code 3).", 10*time.Second)
	app.Press("id:terminal-ended >> role:button Close")
	app.WaitFor("text:No terminal", 5*time.Second)
	if len(a.terms.open) != 0 {
		t.Error("the ended shell stays open")
	}
}

// TestAShellThatWentSaysItIsDisconnected: a shell the module no longer
// has (its poll answers 404) says it is disconnected.
func TestAShellThatWentSaysItIsDisconnected(t *testing.T) {
	needEmulator(t)
	app, a := startWindow(t, testOptions(t), withShells(nil, shellIn("s1", "/home/team")))
	t.Cleanup(func() { closeShells(app, a) })
	app.WaitFor("id:terminal-ended >> text:Disconnected from the shell.", 10*time.Second)
}

// TestTerminalZoomZoomsTheWindow: a terminal's font size keys zoom the
// window rather than the terminal's font, and while it has the focus the
// window's shell keys stand aside.
func TestTerminalZoomZoomsTheWindow(t *testing.T) {
	needEmulator(t)
	app, a := startWindow(t, testOptions(t), withShells(heldShell{}, shellIn("s1", "/home/team")))
	t.Cleanup(func() { closeShells(app, a) })
	app.WaitFor("id:terminal-screen", 10*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return a.terms.focused })
	ot := a.terms.open["s1"]
	size := ot.ref.FontSize()
	app.Key("mod+=")
	app.Settle()
	if a.zoom() != 1.1 {
		t.Errorf("Zoom In zooms the window to %v, want 1.1", a.zoom())
	}
	app.Key("mod+-")
	app.Key("mod+-")
	app.Settle()
	if a.zoom() != 0.9 {
		t.Errorf("Zoom Out twice zooms the window to %v, want 0.9", a.zoom())
	}
	app.Key("mod+0")
	app.Settle()
	if a.zoom() != 1 {
		t.Errorf("Actual Size zooms the window to %v, want 1", a.zoom())
	}
	if got := ot.ref.FontSize(); got != size {
		t.Errorf("the terminal's font went from %v to %v", size, got)
	}
}
