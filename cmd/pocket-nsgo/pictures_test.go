package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
)

// offline answers every read 503, so the fixture's places stay as they are.
func offline(r *http.Request) (*http.Response, error) {
	resp := reply(r, `{"error":"offline"}`)
	resp.StatusCode = http.StatusServiceUnavailable
	return resp, nil
}

// TestPicturesWindow names a picture at each place of the window on the
// made-up team, and at a session, when the suite keeps pictures
// (make nsgo-pictures).
func TestPicturesWindow(t *testing.T) {
	if snapshotDir() == "" {
		t.Skip("POCKET_SNAPSHOT_DIR names no folder for pictures")
	}
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: motionRoutes(offline)}
	})
	app.Find("id:place-inbox")
	app.Screenshot("inbox")
	for _, place := range []string{"team", "wiki", "artifacts"} {
		app.Press("id:place-" + place)
		app.Settle()
		app.Screenshot(place)
	}
	inspectorDo(app, a, func() {
		a.open(1)
		a.loading = 0
		ms := func(d time.Duration) pocket.Millis { return pocket.Millis(fixtureNow.Add(-d).UnixMilli()) }
		a.view.Conversation.ID = 1
		a.view.Conversation.Title = "Plan the Q4 roadmap"
		a.view.Order = []int{1, 2, 3}
		a.view.Entries[1] = &pocket.Entry{ID: 1, Kind: "user", Text: "Draft the Q4 roadmap from T1461 and the Desk's numbers.", At: ms(10 * time.Minute)}
		a.view.Entries[2] = &pocket.Entry{ID: 2, Kind: "assistant", At: ms(9 * time.Minute), Blocks: []pocket.Block{
			{Type: "thinking", Text: "The Desk shows three threads waiting on review."},
			{Type: "toolCall", ID: "c1", Name: "bash", Args: map[string]any{"command": "git log --oneline -5"}},
		}}
		a.view.Entries[3] = &pocket.Entry{ID: 3, Kind: "toolResult", CallID: "c1", Text: "a1b2c3d fix: sign-in loop\n9f8e7d6 feat: weekly metrics"}
		a.tr.viewChanged(a)
	})
	app.Settle()
	app.Screenshot("session")
	inspectorDo(app, a, func() { a.openSettings("") })
	app.Settle()
	app.Screenshot("settings")
}
