package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

// liveWait is how long a live test waits for a real server.
const liveWait = 30 * time.Second

// liveTexts is what the window shows, for a failure's message.
func liveTexts(t *testing.T, app interface{ Texts() []string }) string {
	t.Helper()
	return strings.Join(app.Texts(), " | ")
}

// TestLive drives the window against a real Pi Pocket server: set
// POCKET_TEST_SERVER and POCKET_TEST_TOKEN (node test/serve.ts in a Pi
// Pocket checkout prints both). On a platform (make live) it names a
// picture at each step.
func TestLive(t *testing.T) {
	server, token := os.Getenv("POCKET_TEST_SERVER"), os.Getenv("POCKET_TEST_TOKEN")
	if server == "" || token == "" {
		t.Skip("POCKET_TEST_SERVER and POCKET_TEST_TOKEN are not set")
	}
	opts := testOptions(t)
	opts.Now = nil // the live server's clock
	app, a := startWindow(t, opts, nil)
	app.Post(func() { a.connect(server, token) })
	app.WaitUntil(liveWait, func() bool { return a.hello != nil && len(a.sessions) > 0 })
	t.Logf("connected: %d sessions, server %s", len(a.sessions), a.hello.Server.PocketVersion)
	app.Settle()
	app.Screenshot("live-overview")

	id := a.sessions[0].ID
	app.Post(func() { a.open(id); a.changed() })
	app.WaitUntil(liveWait, func() bool { return a.view.Conversation.ID == id && len(a.tr.items) > 0 })
	app.Settle()
	app.Screenshot("live-session")

	before := len(a.view.Rows())
	app.Post(func() { a.send("Write a short **markdown** list of three fruits", ""); a.changed() })
	app.WaitUntil(liveWait, func() bool { return len(a.view.Rows()) >= before+2 && !a.view.Live.Busy })
	app.Settle()
	app.Screenshot("live-replied")
	if !app.Exists("id:composer") {
		t.Errorf("no composer in %q", liveTexts(t, app))
	}
	app.Post(a.disconnect)
	app.Settle()
}

// TestLiveDemo walks the demo server's scenarios (POCKET_DEMO_SERVER and
// POCKET_DEMO_TOKEN; the scripted model of a Pi Pocket checkout's
// test/pocket-demo.ts): a call waiting for approval, a run that thinks and
// uses tools, and a question card.
func TestLiveDemo(t *testing.T) {
	server, token := os.Getenv("POCKET_DEMO_SERVER"), os.Getenv("POCKET_DEMO_TOKEN")
	if server == "" || token == "" {
		t.Skip("POCKET_DEMO_SERVER and POCKET_DEMO_TOKEN are not set")
	}
	opts := testOptions(t)
	opts.Now = nil
	app, a := startWindow(t, opts, nil)
	shows := func(text string) bool { return strings.Contains(liveTexts(t, app), text) }
	app.Post(func() { a.connect(server, token) })
	app.WaitUntil(liveWait, func() bool { return len(a.sessions) >= 2 })
	app.WaitUntil(liveWait, func() bool {
		for i := range a.sessions {
			if a.sessions[i].Waiting {
				return true
			}
		}
		return false
	})
	app.Settle()
	app.Screenshot("demo-overview")

	// The session that waits: its card.
	deploy, welcome := 0, 0
	for i := range a.sessions {
		if a.sessions[i].Waiting {
			deploy = a.sessions[i].ID
		} else {
			welcome = a.sessions[i].ID
		}
	}
	app.Post(func() { a.open(deploy); a.changed() })
	app.WaitUntil(liveWait, func() bool { return len(a.view.Approvals) > 0 })
	app.Settle()
	app.Screenshot("demo-approval")
	if !shows("Allow bash?") {
		t.Errorf("no approval card: %s", liveTexts(t, app))
	}
	app.Post(func() { a.answerFirst(true); a.changed() })
	app.WaitUntil(liveWait, func() bool { return len(a.view.Approvals) == 0 })

	// A run that thinks and uses tools, caught while it streams.
	app.Post(func() { a.open(welcome); a.changed() })
	app.WaitUntil(liveWait, func() bool { return a.view.Conversation.ID == welcome && len(a.tr.items) > 0 })
	app.Post(func() { a.send("Please fix the bug where sign-in loops", ""); a.changed() })
	// The demo's tools end in milliseconds, so the run can end before a
	// frame sees it busy. The picture then shows the end of the run.
	app.WaitUntil(liveWait, func() bool {
		return (a.view.Live.Busy && len(a.view.Live.Tools) > 0) || (!a.view.Live.Busy && shows("Want me to open a PR"))
	})
	app.Screenshot("demo-working")
	app.WaitUntil(liveWait, func() bool { return !a.view.Live.Busy && shows("Want me to open a PR") })
	app.Settle()
	app.Screenshot("demo-answered")

	// A question card.
	app.Post(func() { a.send("Build the cache, but ask me which store first", ""); a.changed() })
	app.WaitUntil(liveWait, func() bool {
		for _, ap := range a.view.Approvals {
			if ap.Form != nil {
				return true
			}
		}
		return false
	})
	app.Settle()
	app.Screenshot("demo-ask")
	app.Press("text:Postgres (Recommended)")
	app.Settle()
	if app.Exists("role:button Submit") {
		app.Press("role:button Submit")
	} else {
		// The card's submit label comes from the server.
		t.Log("no Submit button; answering directly")
		app.Post(func() {
			for i := range a.view.Approvals {
				ap := &a.view.Approvals[i]
				if ap.Form != nil {
					a.answer(ap, true, a.composer.answers[ap.ID])
				}
			}
			a.changed()
		})
	}
	app.WaitUntil(liveWait, func() bool {
		return !a.view.Live.Busy && len(a.view.Approvals) == 0 && shows("going with that")
	})
	app.Settle()
	app.Screenshot("demo-asked")
	app.Post(a.disconnect)
	app.Settle()
}
