package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
)

func TestScheduleCreationUsesDeviceZoneOrOmitsUnknownZone(t *testing.T) {
	for _, tc := range []struct {
		name, local string
		clear       bool
	}{
		{name: "local", local: "America/New_York"},
		{name: "unknown"},
		{name: "cleared", local: "America/New_York", clear: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sent := make(chan map[string]any, 1)
			opts := testOptions(t)
			opts.TimeZone = func() string { return tc.local }
			app, a := startWindow(t, opts, func(a *App) {
				teamFixture(a)
				a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
					if r.Method != http.MethodPost {
						return withStatus(r, 404, `{}`), nil
					}
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					sent <- body
					return reply(r, `{}`), nil
				})}
			})
			inspectorDo(app, a, func() { a.open(2) })
			app.Press("id:inspector-schedules >> role:button Schedule a message")
			f := a.scheduleForm
			if f == nil || f.zone != tc.local {
				t.Fatalf("form zone, want %q", tc.local)
			}
			app.Type("id:schedule-when", "tomorrow 9am check the build")
			if tc.clear {
				app.Clear("id:schedule-zone")
				app.Type("id:schedule-zone", "  ")
			}
			app.Press("role:button Save schedule")
			inspectorWait(t, app, func() bool { return !a.scheduleBusy && !f.open })
			body := <-sent
			if body["when"] != "tomorrow 9am check the build" {
				t.Fatalf("message %v", body)
			}
			zone, present := body["zone"]
			if tc.local == "" || tc.clear {
				if present {
					t.Fatalf("empty zone sent: %v", body)
				}
			} else if zone != tc.local {
				t.Fatalf("sent zone %v, want %s", zone, tc.local)
			}
			if app.Exists("id:schedule-dialog") {
				t.Fatal("the saved form stays open")
			}
		})
	}
}

// TestScheduleCreationAsksForAPhrase saves an empty form and reads why it
// was not sent.
func TestScheduleCreationAsksForAPhrase(t *testing.T) {
	app, a := startWindow(t, testOptions(t), teamFixture)
	inspectorDo(app, a, func() {
		a.open(2)
		a.editSchedule(pocket.Schedule{})
	})
	inspectorHas(t, app, "id:schedule-dialog", "When and what should Pi receive?", "Examples: tomorrow 9am check the build; every weekday 8:00 report progress.")
	app.Press("role:button Save schedule")
	inspectorHas(t, app, "id:schedule-dialog", "Enter when and what Pi should receive.")
	app.Press("id:schedule-dialog >> role:button Close")
	if a.scheduleForm.open || app.Exists("id:schedule-dialog") {
		t.Fatal("Close left the form open")
	}
}

func TestLocalTimeZoneFindsIANAName(t *testing.T) {
	t.Setenv("TZ", ":America/New_York")
	if got := localTimeZone(); got != "America/New_York" {
		t.Fatalf("local zone %q", got)
	}
	for name, want := range map[string]string{
		"/usr/share/zoneinfo/America/New_York": "America/New_York",
		"../usr/share/zoneinfo/Europe/Paris":   "Europe/Paris",
		"Local":                                "", "not-a-zone": "", "": "", "UTC": "UTC",
	} {
		if got := ianaZone(name); got != want {
			t.Errorf("ianaZone(%q)=%q, want %q", name, got, want)
		}
	}
}

func TestCalendarScheduleExplainsAutomaticNextTime(t *testing.T) {
	app, a := startWindow(t, testOptions(t), teamFixture)
	inspectorDo(app, a, func() {
		a.open(2)
		version := "1"
		a.editSchedule(pocket.Schedule{ID: "s1", Text: "Check build", Zone: "America/New_York", Version: &version, Next: pocket.Millis(a.opts.Now().UnixMilli()),
			Every: json.RawMessage(`{"at":"09:00","days":[1,2,3,4,5]}`), Repeat: "weekdays at 09:00"})
	})
	inspectorHas(t, app, "id:schedule-dialog", "The repeat rule sets the next time automatically.", "Repeats: weekdays at 09:00. This edit keeps the repeat rule.")
	before := a.scheduleForm.next
	if app.Enabled("id:schedule-next") {
		t.Fatal("calendar-controlled next time was editable")
	}
	if a.scheduleForm.next != before {
		t.Fatal("calendar-controlled next time changed")
	}
}

func TestBackgroundOutputFailureKeepsFreshList(t *testing.T) {
	var refresh func()
	outputCalls := make(chan struct{}, 2)
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.current = 7
		a.opts.After = func(_ time.Duration, fn func()) { refresh = fn }
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/output") {
				outputCalls <- struct{}{}
				return withStatus(r, 404, `{"error":"No such background task here."}`), nil
			}
			return reply(r, `{"tasks":[{"id":"bg-new","taskId":43,"command":"make test","status":"running"}]}`), nil
		})}
	})
	inspectorDo(app, a, func() {
		a.background = &backgroundState{session: 7, open: true, selected: "bg-old", tasks: []pocket.BackgroundTask{{ID: "bg-old"}}}
		a.loadBackground()
	})
	inspectorWait(t, app, func() bool { return !a.background.loading })
	if len(a.background.tasks) != 1 || a.background.tasks[0].ID != "bg-new" || a.background.selected != "" || a.background.err == "" {
		t.Fatal("output failure hid fresh task list")
	}
	inspectorDo(app, a, refresh)
	inspectorWait(t, app, func() bool { return !a.background.loading })
	if len(outputCalls) != 1 {
		t.Fatal("missing output kept polling")
	}
}

func TestBackgroundOutputControlsArePlainText(t *testing.T) {
	text := "before\x1b[31mred\x1b[0m\n\x1b]0;title\aafter\x1b]52;c;payload\x1b\\\tend\x00"
	if got := plainOutput(text); got != "beforered\nafter\tend" {
		t.Fatalf("output %q", got)
	}
}
