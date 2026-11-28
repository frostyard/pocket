package main

import (
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/terminal"

	"github.com/frostyard/pocket/internal/pocket"
)

// TestLiveTerminal runs a shell through the terminal module of a demo
// server started with POCKET_DEMO_MODULES (scripts/pocket-demo.ts): it
// types a command into the Terminal place and reads its output back.
func TestLiveTerminal(t *testing.T) {
	server, token := os.Getenv("POCKET_DEMO_SERVER"), os.Getenv("POCKET_DEMO_TOKEN")
	if server == "" || token == "" {
		t.Skip("POCKET_DEMO_SERVER and POCKET_DEMO_TOKEN are not set")
	}
	if err := terminal.Load(); err != nil {
		t.Skipf("the terminal library does not load: %v", err)
	}
	opts := testOptions(t)
	opts.Now = nil // the live server's clock
	app, a := startWindow(t, opts, nil)
	const wait = 20 * time.Second
	app.Post(func() { a.connect(server, token) })
	app.WaitUntil(wait, func() bool { return a.terms.on })
	app.Post(func() { a.newTerminal(pocket.TerminalPlace{}) })
	app.WaitUntil(wait, func() bool { return a.terms.sel != "" && a.terms.open[a.terms.sel] != nil })
	ot := a.terms.open[a.terms.sel]
	app.WaitUntil(wait, func() bool { return strings.TrimSpace(ot.term.Text()) != "" })
	app.WaitUntil(wait, func() bool { return a.terms.focused })
	app.Type("label:Terminal input", "echo pocket-$((40+2))")
	app.Key("enter")
	app.WaitUntil(wait, func() bool { return strings.Contains(ot.term.Text(), "pocket-42") })
	if !a.terms.focused {
		t.Errorf("the terminal does not have the focus")
	}
	if runtime.GOOS != "darwin" && !slices.Contains(shellKeys, "switcher") {
		t.Errorf("Ctrl P is the window's while the terminal has the focus")
	}
	if snapshotDir() != "" {
		app.Screenshot("terminal")
	}
	id := a.terms.sel
	app.Post(func() { a.endTerminal(id) })
	app.WaitUntil(wait, func() bool { return a.liveTerminals() == 0 })
	app.Post(a.disconnect)
	app.Settle()
}
