package main

import "testing"

func TestSignInShowsWithoutASignIn(t *testing.T) {
	app, _ := startWindow(t, testOptions(t), nil)
	app.Find("text:Connect to Pi Pocket")
	app.Find("role:button Connect")
}

func TestShellShowsTheTeamsPlaces(t *testing.T) {
	app, _ := startTeam(t)
	app.Find("id:place-inbox")
	app.Find("id:place-motion")
	app.Find("id:agent-odrade")
	app.Find("id:session-1")
}

// TestRailArrowsShowSessionsWithoutGoing presses an agent's arrow and a
// session's: each shows the rows under it and hides them again, and the
// window stays on the place it showed.
func TestRailArrowsShowSessionsWithoutGoing(t *testing.T) {
	app, a := startTeam(t)
	if app.Exists("id:agents >> id:session-1") {
		t.Fatal("Odrade's sessions show while folded")
	}
	app.Press("id:fold-agent-odrade")
	app.Find("id:agents >> id:session-1")
	app.Find("role:button Hide Odrade’s sessions")
	app.Press("id:recent >> id:fold-session-1")
	app.Find("id:recent >> id:session-2")
	var place string
	inspectorDo(app, a, func() { place = a.sidebarSelected() })
	if place != "x:inbox" {
		t.Errorf("an arrow went to %q", place)
	}
	app.Press("id:fold-agent-odrade")
	app.Settle()
	if app.Exists("id:agents >> id:session-1") {
		t.Error("Odrade's sessions still show after the arrow folded them")
	}
	if app.Exists("id:agents >> id:fold-agent-irulan") && !app.Exists("id:fold-agent-irulan") {
		t.Error("an agent with sessions has no arrow")
	}
}

// TestRailMenuStaysOpenWhileTheServerTalks opens a session row's menu,
// then changes the state as an event from the server does: the menu
// stays open, and the row shows the change in place.
func TestRailMenuStaysOpenWhileTheServerTalks(t *testing.T) {
	app, a := startTeam(t)
	app.RightClick("id:recent >> id:session-6")
	app.Find("role:menuitem Rename…")
	inspectorDo(app, a, func() {
		a.byID[6].Busy = true
		a.byID[6].EndedAt = 0
		a.invalidateDerived()
	})
	if !app.Exists("role:menuitem Rename…") {
		t.Fatal("the row's menu closed on a change of the state")
	}
	app.Find("id:recent >> id:session-6 >> role:progressbar")
}
