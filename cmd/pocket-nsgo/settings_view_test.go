package main

import (
	"slices"
	"testing"
	"time"

	"github.com/frostyard/pocket/internal/github"
	"github.com/frostyard/pocket/internal/pocket"
)

// The NSGo views of Settings, do not disturb and Approve + merge, as the
// person meets them in the window.

// TestSettingsShowsEachCategory opens each category of Settings and reads
// its rows.
func TestSettingsShowsEachCategory(t *testing.T) {
	a, _ := teamLoopApp(t)
	for _, tc := range []struct {
		page string
		want []string
	}{
		{"notifications", []string{"What Pocket shows of the server's notifications", "Desktop notifications", "Tell me about",
			"Calls to allow and questions", "Desk decisions", "Finished runs", "Mine and pinned", "Chat and mentions", "Usage limits",
			"Watched pull requests", "Calm", "Gather bursts", "Do not disturb", "Snooze for an hour", "Quiet hours", "From", "To",
			"Let calls to allow through", "Try it", "Send a test notification"}},
		{"appearance", []string{"Appearance", "System", "Light", "Dark", "Zoom", "100%"}},
		{"server", []string{"Server", "Signed in as", "Brian (owner)", "Pi Pocket", "0.28.1", "Team modules", "team, desk", "Sign Out…"}},
		{"github", []string{"Approve + merge needs the desktop keyring."}},
		{"about", []string{"Pocket", "test", "Settings", "Platform"}},
	} {
		st := settingsAt(t, a, tc.page)
		for _, want := range tc.want {
			if !st.HasText(want) {
				t.Errorf("Settings > %s lacks %q: %q", tc.page, want, st.Texts())
			}
		}
	}
	// Esc closes it.
	st := settingsAt(t, a, "about")
	st.app.Key("Escape")
	st.frame()
	if a.ui.settingsOpen.GetUntracked() {
		t.Error("Esc did not close Settings")
	}
}

// TestSettingsSwitchesSaveTheNotificationSettings: a switch saves its
// setting, and with notifications off the kinds are off too.
func TestSettingsSwitchesSaveTheNotificationSettings(t *testing.T) {
	a, _ := teamLoopApp(t)
	st := settingsAt(t, a, "notifications")
	st.app.Press(`role:switch "Desk decisions"`)
	st.frame()
	if a.settings.Notes().Decisions {
		t.Fatal("the switch did not turn Desk decisions off")
	}
	saved, err := a.opts.Store.Load()
	if err != nil || saved.Notes().Decisions {
		t.Fatalf("Desk decisions saved on (%v)", err)
	}
	st.app.Press(`role:switch "Desktop notifications"`)
	st.frame()
	if a.settings.Notes().Enabled {
		t.Fatal("notifications are still on")
	}
	if st.app.Enabled(`role:switch "Chat and mentions"`) || st.app.Enabled(`role:switch "Do not disturb"`) {
		t.Error("the kinds take a press with notifications off")
	}
}

// TestSettingsQuietHoursFields: the time fields save what is typed, and
// take it only while quiet hours are on.
func TestSettingsQuietHoursFields(t *testing.T) {
	a, _ := teamLoopApp(t)
	st := settingsAt(t, a, "notifications")
	if st.app.Enabled(`label:From`) {
		t.Error("From takes text with quiet hours off")
	}
	st.app.Press(`role:switch "Quiet hours"`)
	st.frame()
	st.app.Clear(`label:From`)
	st.app.Type(`label:From`, "21:30")
	st.frame()
	if got := a.settings.Notes().QuietFrom; got != "21:30" {
		t.Errorf("From saved %q", got)
	}
}

// TestSettingsSendsATestNotification: Send hands a notification to the
// desktop at once.
func TestSettingsSendsATestNotification(t *testing.T) {
	a, _ := teamLoopApp(t)
	rec := &shownNotes{}
	a.opts.Notify = rec
	st := settingsAt(t, a, "notifications")
	if err := st.Click("Send a test notification"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rec.titles, []string{"Pocket"}) {
		t.Errorf("shown %v", rec.titles)
	}
}

// TestSettingsAppearanceSavesTheTheme: System, Light and Dark save the
// theme the window shows.
func TestSettingsAppearanceSavesTheTheme(t *testing.T) {
	a, _ := teamLoopApp(t)
	st := settingsAt(t, a, "appearance")
	st.app.Press(`text:"Dark"`)
	st.frame()
	if a.settings.Theme != "dark" {
		t.Fatalf("theme %q, want dark", a.settings.Theme)
	}
	saved, _ := a.opts.Store.Load()
	if saved.Theme != "dark" {
		t.Errorf("saved theme %q", saved.Theme)
	}
	st.app.Press(`text:"System"`)
	st.frame()
	if a.settings.Theme != "" {
		t.Errorf("System saved %q", a.settings.Theme)
	}
}

// TestSettingsSignOutAsksFirst: Sign Out… closes Settings and asks before
// it signs out.
func TestSettingsSignOutAsksFirst(t *testing.T) {
	a, _ := teamLoopApp(t)
	st := settingsAt(t, a, "server")
	if err := st.Click("Sign Out…"); err != nil {
		t.Fatal(err)
	}
	w := windowOf(t, a)
	if a.ui.settingsOpen.GetUntracked() {
		t.Error("Settings stays open")
	}
	if !w.HasText("Sign out of this server?") || !a.signedIn() {
		t.Fatalf("no confirmation, or signed out at once: %q", w.Texts())
	}
	if err := w.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	if !a.signedIn() {
		t.Error("Cancel signed out")
	}
}

// TestQuietItemShowsAndEndsDoNotDisturb: the navigation's foot says do not
// disturb holds and how many it held; a press ends it, and quiet hours
// open their settings instead.
func TestQuietItemShowsAndEndsDoNotDisturb(t *testing.T) {
	a, _ := teamLoopApp(t)
	w := windowOf(t, a)
	if w.app.Exists("id:quiet") {
		t.Fatal("the quiet item shows while nothing is held")
	}
	a.setQuiet(true, 0)
	a.notes.quieted = 2
	w.frame()
	if got := w.app.Find("id:quiet").Props.Label; got != "Do not disturb · 2 held" {
		t.Errorf("quiet item %q", got)
	}
	w.app.Press("id:quiet")
	w.frame()
	if q, _ := a.quietNow(); q || w.app.Exists("id:quiet") {
		t.Error("the press did not end do not disturb")
	}

	ns := a.settings.Notes()
	ns.Quiet, ns.QuietFrom, ns.QuietTo = true, "15:00", "16:00"
	w.frame()
	if got := w.app.Find("id:quiet").Props.Label; got != "Quiet until 16:00" {
		t.Errorf("quiet hours item %q", got)
	}
	w.app.Press("id:quiet")
	w.frame()
	if !a.ui.settingsOpen.GetUntracked() || a.ui.settingsPage != "notifications" || !ns.Quiet {
		t.Error("quiet hours did not open their settings, or switched off")
	}
}

// TestSettingsSnooze: Snooze holds notifications for an hour, and says
// until when.
func TestSettingsSnooze(t *testing.T) {
	a, _ := teamLoopApp(t)
	st := settingsAt(t, a, "notifications")
	if err := st.Click("Snooze for an hour"); err != nil {
		t.Fatal(err)
	}
	until := fixtureNow.Add(time.Hour).Format("15:04")
	if q, at := a.quietNow(); !q || at != until {
		t.Fatalf("quiet %v until %q, want %s", q, at, until)
	}
	if !st.HasText("Snoozed until " + until) {
		t.Errorf("settings %q", st.Texts())
	}
	if err := st.Click("End the snooze"); err != nil {
		t.Fatal(err)
	}
	if q, _ := a.quietNow(); q {
		t.Error("the snooze holds after End the snooze")
	}
}

// TestTheCodeCopies: Copy code puts the device code on the clipboard and
// says so.
func TestTheCodeCopies(t *testing.T) {
	a, loop, _, auth := mergeApp(t, "frostyard/core#1")
	auth.set(github.AppToken{}, false)
	auth.holdPoll(t)
	a.startGitHub()
	loop.RunUntil(t, func() bool { return a.gh.phase == signInNone })
	a.githubSignIn()
	loop.RunUntil(t, func() bool { return a.gh.phase == signInCode })
	st := settingsTester(t, a)
	if err := st.Click("Copy code"); err != nil {
		t.Fatal(err)
	}
	if st.app.Clipboard != "ABCD-1234" || !slices.Contains(a.pendingToasts, "The code is on the clipboard") {
		t.Errorf("clipboard %q, toasts %q", st.app.Clipboard, a.pendingToasts)
	}
	if err := st.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	loop.RunUntil(t, func() bool { return a.gh.phase == signInNone })
}

// TestBatchesSwitch: Settings > GitHub > Batches turns the check boxes on,
// and off again with the selection cleared.
func TestBatchesSwitch(t *testing.T) {
	a, loop, _, _ := mergeApp(t, "frostyard/core#1", "frostyard/core#2")
	startMerge(t, a, loop)
	st := settingsTester(t, a)
	st.app.Press(`role:switch "Batches"`)
	st.frame()
	if !a.settings.GitHubBatches {
		t.Fatal("Batches did not turn on")
	}
	a.closeSettings()
	w := windowOf(t, a)
	w.app.Press(`role:checkbox "Select frostyard/core#2"`)
	w.frame()
	if !a.gh.sel["frostyard/core#2"] || !w.HasText("1 of 2 eligible selected") {
		t.Fatalf("selection %v: %q", a.gh.sel, w.Texts())
	}
	st = settingsTester(t, a)
	st.app.Press(`role:switch "Batches"`)
	st.frame()
	if a.settings.GitHubBatches || len(a.gh.sel) != 0 {
		t.Errorf("batches %v, selection %v", a.settings.GitHubBatches, a.gh.sel)
	}
}

// TestMergeDialogCancelComesFirst: the confirm dialog puts Cancel before
// its 1 button, and Cancel or Esc close it with nothing sent.
func TestMergeDialogCancelComesFirst(t *testing.T) {
	ref := "frostyard/core#1"
	a, loop, gh, _ := mergeApp(t, ref)
	startMerge(t, a, loop)
	w := windowOf(t, a)
	for _, close := range []func(){
		func() { w.app.Press(buttonNamed("Cancel")) },
		func() { w.app.Key("Escape") },
	} {
		if err := w.Click("Approve + merge " + ref); err != nil {
			t.Fatal(err)
		}
		loop.RunUntil(t, func() bool { return a.gh.dialog != nil && !a.gh.dialog.items[0].reading })
		w.frame()
		var names []string
		for _, b := range w.app.QueryMounted("id:merge-dialog >> role:button") {
			names = append(names, b.Props.Label)
		}
		if i, j := slices.Index(names, "Cancel"), slices.Index(names, "Approve + merge as "+github.Login); i < 0 || j < 0 || i > j {
			t.Fatalf("buttons %q", names)
		}
		for _, want := range []string{"Confirm: approve + merge 1 PR", "Nothing starts until you confirm.", ref, "head 0000000 · merge"} {
			if !w.HasText(want) {
				t.Errorf("the dialog lacks %q: %q", want, w.Texts())
			}
		}
		close()
		w.frame()
		if a.gh.dialog != nil {
			t.Fatal("the dialog stays open")
		}
	}
	if acts := gh.actsSoFar(); len(acts) != 0 {
		t.Errorf("acts %v", acts)
	}
}

// TestMergeDialogStopsAfterThePRInProgress: Stop starts no other PR, says
// so, and Esc does not close a dialog that runs.
func TestMergeDialogStopsAfterThePRInProgress(t *testing.T) {
	refs := []string{"frostyard/core#1", "frostyard/core#2"}
	a, loop, gh, _ := mergeApp(t, refs...)
	release := make(chan struct{})
	started := make(chan struct{}, 2)
	gh.act = func(github.Intent, string, func(string) error) github.Result {
		started <- struct{}{}
		<-release
		return github.Result{Kind: "merged", Step: "merge", Method: "merge"}
	}
	a.settings.GitHubBatches = true
	startMerge(t, a, loop)
	a.openMergeDialog([]pocket.ReadyPR{a.desk.view.Ready[0], a.desk.view.Ready[1]}, true)
	d := a.gh.dialog
	loop.RunUntil(t, func() bool { return !d.items[0].reading && !d.items[1].reading })
	w := windowOf(t, a)
	if err := w.Click("Approve + merge 2 as " + github.Login); err != nil {
		t.Fatal(err)
	}
	<-started
	w.frame()
	w.app.Key("Escape")
	w.frame()
	if a.gh.dialog != d {
		t.Fatal("Esc closed a dialog that runs")
	}
	if err := w.Click("Stop"); err != nil {
		t.Fatal(err)
	}
	if !d.stopping || !w.HasText("1 of 2 · stopping after this PR") || w.Enabled("Stop") {
		t.Errorf("stopping %v: %q", d.stopping, w.Texts())
	}
	close(release)
	loop.RunUntil(t, func() bool { return d.done })
	if !w.HasText("Done: 1 merged · 1 not started") || !w.HasText("not started: stopped") {
		t.Errorf("the dialog after Stop: %q", w.Texts())
	}
	if err := w.Click("Close"); err != nil {
		t.Fatal(err)
	}
	if a.gh.dialog != nil {
		t.Error("Close did not close the dialog")
	}
}
