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
