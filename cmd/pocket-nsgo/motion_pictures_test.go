package main

import (
	"net/http"
	"testing"
)

// TestPicturesMotion names a picture at In motion, the Shift board and
// Numbers on the made-up team, when the suite keeps pictures.
func TestPicturesMotion(t *testing.T) {
	if snapshotDir() == "" {
		t.Skip("POCKET_SNAPSHOT_DIR names no folder for pictures")
	}
	app, a := startTeam(t)
	// Every read fails, so the fixture's Desk stays as it is.
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		resp := reply(r, `{"error":"offline"}`)
		resp.StatusCode = http.StatusServiceUnavailable
		return resp, nil
	})}
	app.Press("id:place-motion")
	app.Find("id:motion-threads")
	app.Screenshot("motion")
	app.Press("role:button Closed this week")
	app.Press("id:thread-T1455")
	app.Screenshot("motion-chosen")
	app.Press("id:place-board")
	app.Find("id:board")
	app.Press("id:board-details-145")
	app.Press("role:button Edit limits")
	app.Screenshot("board")
	app.Press("id:place-numbers")
	app.Find("id:numbers")
	app.Screenshot("numbers")
	app.Press("id:tile-Completion")
	app.WaitFor("text:Reading records: ", wait)
	app.Screenshot("numbers-records")
}
