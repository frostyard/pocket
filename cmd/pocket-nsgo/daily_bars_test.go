package main

import (
	"fmt"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/frostyard/pocket/internal/pocket"
)

// startBars draws the daily bars of d alone.
func startBars(t *testing.T, d *pocket.Dashboard) (*nsgotest.App, *App) {
	t.Helper()
	return startMotionPart(t, nil, func(cx *core.Scope, a *App) core.Node { return a.dailyBars(cx, dailyDays(d)) })
}

func TestDailyBarsShowQuantitiesAndHoveredDay(t *testing.T) {
	var d pocket.Dashboard
	if err := pocket.Decode([]byte(`{"daily":[{"day":"2026-11-10","successes":0},{"day":"2026-11-11","successes":1},{"day":"2026-11-12","successes":5}]}`), &d); err != nil {
		t.Fatal(err)
	}
	app, _ := startBars(t, &d)
	app.Find("id:daily-bars")
	see(t, app, "Threads closed well", "6 closed well across 3 days")
	for i, tick := range []string{"6", "3", "0"} {
		if got := app.Find(fmt.Sprint("id:tick-", i)).Text; got != tick {
			t.Errorf("tick %d = %q, want %q", i, got, tick)
		}
	}
	for _, day := range d.Daily {
		label := fmt.Sprintf("%s: %d closed well", day.Day, day.Successes)
		app.Find("label:" + label)
		app.Hover("id:day-" + day.Day)
		if got := app.Find("id:daily-readout").Text; got != label {
			t.Fatalf("hover shows %q, want %q", got, label)
		}
	}
	app.HoverOut()
	if got := app.Find("id:daily-readout").Text; got != "6 closed well across 3 days" {
		t.Fatalf("readout after the pointer left = %q", got)
	}
	// The keyboard's focus says the day it is on.
	app.Focus("id:day-2026-11-10")
	if got := app.Find("id:daily-readout").Text; got != "2026-11-10: 0 closed well" {
		t.Fatalf("keyboard focus shows %q", got)
	}
	// The day under the pointer says its count over the focused one's.
	app.Hover("id:day-2026-11-12")
	if got := app.Find("id:daily-readout").Text; got != "2026-11-12: 5 closed well" {
		t.Fatalf("hover over focus shows %q", got)
	}
	app.HoverOut()
	if got := app.Find("id:daily-readout").Text; got != "2026-11-10: 0 closed well" {
		t.Fatalf("the focused day's count is gone: %q", got)
	}
}

func TestDailyBarsZeroAndDenseRanges(t *testing.T) {
	for _, count := range []int{0, 1} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			var d pocket.Dashboard
			for i := range 90 {
				d.Daily = append(d.Daily, struct {
					Day       string `json:"day"`
					Successes int    `json:"successes"`
				}{Day: fixtureNow.AddDate(0, 0, i-89).Format("2006-01-02"), Successes: count})
			}
			app, _ := startBars(t, &d)
			for i, tick := range []string{"2", "1", "0"} {
				if got := app.Find(fmt.Sprint("id:tick-", i)).Text; got != tick {
					t.Errorf("tick %d = %q, want %q", i, got, tick)
				}
			}
			see(t, app, fmt.Sprintf("%d closed well across 90 days", count*90))
			if count == 1 {
				tick := app.Find("id:tick-1").WindowFrame()
				bar := app.Find("id:day-2026-11-12").WindowFrame()
				if math.Abs(float64(tick.Origin.Y+tick.Size.Height/2-bar.Origin.Y)) > 1 {
					t.Fatalf("one-closure bar (top %v) does not align with the count axis (tick %v)", bar.Origin.Y, tick)
				}
			}
		})
	}
}
