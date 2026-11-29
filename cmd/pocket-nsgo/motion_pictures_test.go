package main

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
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
	app.Press("id:fold-agent-odrade")
	app.Screenshot("motion")
	app.Press("role:button Closed this week")
	app.Press("id:thread-T1455")
	app.Screenshot("motion-chosen")
	inspectorDo(app, a, func() {
		a.running = &runningState{data: picturesRunning(t)}
		a.motionLane = "review"
	})
	app.Find("id:running-cards")
	app.Screenshot("motion-running")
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

// picturesRunning is Running now for the pictures: two sessions' tasks,
// one stalled, and a scheduled message.
func picturesRunning(t *testing.T) *pocket.RunningBoard {
	t.Helper()
	at := func(ago time.Duration) int64 { return fixtureNow.Add(-ago).UnixMilli() }
	var board pocket.RunningBoard
	if err := pocket.Decode([]byte(fmt.Sprintf(`{"sessions":[
{"id":1,"title":"Plan the Q4 roadmap","tasks":[
 {"id":11,"kind":"pocket.extension-command","conversationId":1,"label":"x.night-shift.driver","status":"running","since":%d},
 {"id":12,"kind":"pocket.background","conversationId":1,"label":"x.desk.sweeper","status":"sleeping","since":%d},
 {"id":13,"kind":"pi.generation","conversationId":1,"subagent":"scout","label":"writing an answer","status":"running","since":%d,"stalled":%d}]},
{"id":3,"title":"Desk dashboard: weekly metrics","tasks":[
 {"id":31,"kind":"pocket.shell","conversationId":3,"label":"make test","status":"running","since":%d},
 {"id":32,"kind":"pocket.background","conversationId":3,"label":"x.github-hooks.receiver","status":"waiting","since":%d}]}],
"schedules":[{"id":"s1","session":1,"sessionTitle":"Plan the Q4 roadmap","text":"Check the nightly build","next":%d,"zone":"UTC","repeat":"every 2 hours"}]}`,
		at(40*time.Minute), at(9*time.Hour), at(25*time.Minute), at(12*time.Minute), at(3*time.Minute), at(9*time.Hour), at(-2*time.Hour))), &board); err != nil {
		t.Fatal(err)
	}
	return &board
}
