package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/frostyard/pocket/internal/pocket"
)

func TestBoardEditUsesOpenedRevisionAndRefreshesConflict(t *testing.T) {
	app, a := startTeam(t)
	sup := 7
	row := pocket.BoardRow{ID: 2, Rev: 3, State: "proposed", Max: 4, Until: "23:00"}
	a.desk.board = &pocket.Board{Supervisor: &sup, Rows: []pocket.BoardRow{row}}
	a.desk.boardChosen = 7
	editor := &boardEditor{row: row, action: "edit", max: "8", until: "22:00"}
	a.desk.boardEditors = map[int]*boardEditor{2: editor}
	a.desk.board.Rows[0].Rev = 4 // a refresh must not change the form's expected revision
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			if r.URL.Path != "/api/x/desk/board/7" {
				t.Errorf("path %s", r.URL.Path)
			}
			var body struct {
				Op       string
				Row, Rev int
				Fields   map[string]any
				Key      string
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body.Op != "edit" || body.Row != 2 || body.Rev != 3 || body.Fields["max"] != float64(8) || body.Key == "" {
				t.Errorf("wrong edit: %+v", body)
			}
			resp := reply(r, `{"error":"The row changed"}`)
			resp.StatusCode = 409
			return resp, nil
		}
		if r.URL.Query().Get("supervisor") != "7" {
			t.Errorf("refresh lost supervisor: %s", r.URL)
		}
		return reply(r, `{"supervisor":7,"rows":[{"id":2,"rev":5,"state":"proposed"}]}`), nil
	})}
	a.boardChange("edit", &editor.row, nil, map[string]any{"max": 8, "until": "22:00"}, "")
	app.WaitUntil(wait, func() bool { return !a.desk.boardBusy && !a.desk.boardLoading && a.desk.board.Rows[0].Rev == 5 })
	if a.desk.boardEditors[2] != editor || len(a.desk.boardKeys) != 0 {
		t.Fatal("conflict lost form or retained rejected key")
	}
}

func TestBoardFailedSupervisorReadRestoresDisplayedBoard(t *testing.T) {
	app, a := startTeam(t)
	sup := 7
	a.desk.board = &pocket.Board{Supervisor: &sup}
	a.desk.boardChosen = 8
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("supervisor") != "8" {
			t.Errorf("wrong choice %s", r.URL)
		}
		resp := reply(r, `{"error":"Unavailable"}`)
		resp.StatusCode = 503
		return resp, nil
	})}
	a.loadBoard()
	app.WaitUntil(wait, func() bool { return !a.desk.boardLoading })
	if a.desk.boardChosen != 7 || a.desk.board.Supervisor != &sup || a.desk.boardErr == "" {
		t.Fatal("failed read left a mismatched board choice")
	}
}

func TestBoardDetailsAndActions(t *testing.T) {
	sup := 7
	row := pocket.BoardRow{ID: 2, Rev: 3, Title: "Improve build reliability", State: "proposed", Agent: "duncan", Task: "Investigate intermittent build failures", Objective: "Repeatable builds", StopWhen: "All target builds pass", Worker: "default", Note: "Keep the reproduction", Max: 4, Until: "23:00", Kind: "fix"}
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.desk.board = &pocket.Board{Supervisor: &sup, Supervisors: []int{7, 8}, Titles: map[string]any{"7": "First supervisor", "8": "Second supervisor"}, Rows: []pocket.BoardRow{row}}
		a.desk.boardOpen = map[int]bool{2: true}
		a.desk.boardLoaded = true
		a.selected = "x:board"
	})
	app.Find("id:board-row-details-2")
	see(t, app, row.Task, row.Objective, row.StopWhen, "Edit limits", "Drop…", "First supervisor (7)", "proposed · revision 3")
	app.Press("role:button Edit limits")
	if a.desk.boardEditors[2].row.Rev != 3 {
		t.Fatal("editor did not capture displayed revision")
	}
	see(t, app, "Editing revision 3", "Maximum rounds", "Until (HH:MM, server time)")
	if app.Find("id:board-max-2").Text != "4" || app.Find("id:board-until-2").Text != "23:00" {
		t.Fatal("the form does not start from the row's limits")
	}
	// A limit out of range keeps Save limits off; the typed text stays
	// in the form.
	app.Clear("id:board-max-2")
	app.Type("id:board-max-2", "101")
	if app.Enabled("role:button Save limits") {
		t.Fatal("a maximum over 100 can be saved")
	}
	app.Clear("id:board-max-2")
	app.Type("id:board-max-2", "9")
	if !app.Enabled("role:button Save limits") || a.desk.boardEditors[2].max != "9" {
		t.Fatal("a valid maximum cannot be saved")
	}
	posts := make(chan map[string]any, 1)
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			posts <- body
			return reply(r, `{"text":"Saved"}`), nil
		}
		return reply(r, `{"supervisor":7,"supervisors":[7,8],"rows":[{"id":2,"rev":4,"state":"proposed","max":9,"until":"23:00"}]}`), nil
	})}
	app.Press("role:button Save limits")
	app.WaitUntil(wait, func() bool { return !a.desk.boardBusy && !a.desk.boardLoading })
	body := <-posts
	if body["op"] != "edit" || body["rev"] != float64(3) || fmt.Sprint(body["fields"]) != "map[max:9 until:23:00]" {
		t.Fatalf("edit = %v", body)
	}
	if a.desk.boardEditors[2] != nil {
		t.Fatal("a saved form stays open")
	}
	app.WaitForGone("text:Editing revision 3", wait)
	see(t, app, "proposed · revision 4")
}

func TestBoardFallbackFollowsReturnedSupervisor(t *testing.T) {
	app, a := startTeam(t)
	sup := 8
	a.desk.board = &pocket.Board{Supervisor: &sup}
	a.desk.boardChosen = 8
	a.desk.boardEditors = map[int]*boardEditor{2: {action: "drop"}}
	posts := make(chan string, 1)
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			posts <- r.URL.Path
			return reply(r, `{"text":"Picked"}`), nil
		}
		return reply(r, `{"supervisor":7,"supervisors":[7],"rows":[{"id":2,"rev":1,"state":"proposed"}]}`), nil
	})}
	a.loadBoard()
	app.WaitUntil(wait, func() bool { return !a.desk.boardLoading })
	if a.desk.boardChosen != 7 || len(a.desk.boardEditors) != 0 {
		t.Fatal("fallback did not follow supervisor and clear old forms")
	}
	a.boardOp("pick", &a.desk.board.Rows[0], nil)
	app.WaitUntil(wait, func() bool { return !a.desk.boardBusy && !a.desk.boardLoading })
	select {
	case path := <-posts:
		if path != "/api/x/desk/board/7" {
			t.Fatalf("posted to %s", path)
		}
	default:
		t.Fatal("fallback silently dropped the operation")
	}
}

func TestBoardRetryKeyIgnoresDisplayFactsAndShowsLaunchPass(t *testing.T) {
	app, a := startTeam(t)
	sup := 7
	a.desk.board = &pocket.Board{Supervisor: &sup, Rows: []pocket.BoardRow{{ID: 2, Rev: 3, State: "picked"}}}
	keys := make(chan string, 2)
	calls := 0
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			var body struct{ Key string }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			keys <- body.Key
			calls++
			if calls == 1 {
				return nil, fmt.Errorf("connection closed")
			}
			return reply(r, `{"text":"Rows queued","pass":["Check failed; rows wait for the next sweep"]}`), nil
		}
		return reply(r, `{"supervisor":7,"rows":[{"id":2,"rev":3,"state":"picked","changedAt":123,"next":"agent","threadState":"open"}]}`), nil
	})}
	a.boardOp("launch", nil, a.desk.board.Rows)
	app.WaitUntil(wait, func() bool { return !a.desk.boardBusy && !a.desk.boardLoading })
	a.boardOp("launch", nil, a.desk.board.Rows)
	app.WaitUntil(wait, func() bool { return !a.desk.boardBusy && !a.desk.boardLoading })
	if first, second := <-keys, <-keys; first != second || first == "" {
		t.Fatal("display refresh changed the uncertain retry key")
	}
	notices := strings.Join(toastTexts(a), "\n")
	if !strings.Contains(notices, "may have been applied") || !strings.Contains(notices, "Check failed") {
		t.Fatalf("missing operation notices: %s", notices)
	}
}

// A board change keys its request with the server's clock: a desktop
// clock 11 minutes fast still makes a key the Desk takes, which refuses a
// key more than 10 minutes ahead of its own clock (frostyard/pocket#140).
func TestBoardKeyUsesServerClock(t *testing.T) {
	app, a := startTeam(t)
	sup := 7
	a.desk.board = &pocket.Board{Supervisor: &sup, Rows: []pocket.BoardRow{{ID: 2, Rev: 3, State: "proposed"}}}
	a.skew = -11 * time.Minute // the desktop clock is 11 minutes ahead
	keys := make(chan string, 1)
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			var body struct{ Key string }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			keys <- body.Key
			return reply(r, `{"text":"picked"}`), nil
		}
		return reply(r, `{"supervisor":7,"rows":[{"id":2,"rev":4,"state":"picked"}]}`), nil
	})}
	row := a.desk.board.Rows[0]
	a.boardOp("pick", &row, nil)
	app.WaitUntil(wait, func() bool { return !a.desk.boardBusy && !a.desk.boardLoading })
	key := <-keys
	ms, err := strconv.ParseInt(strings.SplitN(key, "-", 2)[0], 10, 64)
	if err != nil {
		t.Fatalf("the key %q has no time: %v", key, err)
	}
	if off := time.Duration(ms-a.serverNow().UnixMilli()) * time.Millisecond; off > time.Minute || off < -time.Minute {
		t.Fatalf("the key's time is %s off the server's clock: the Desk refuses a key over 10 minutes ahead", off)
	}
}

func TestBoardControlsFollowRowState(t *testing.T) {
	for state, want := range map[string][]string{"proposed": {"Edit limits", "Drop…"}, "picked": {"Edit limits", "Drop…"}, "waiting": {"Drop…"}, "failed": {"Reopen"}, "unknown": {"Resolve…"}, "starting": {}, "launched": {}, "dropped": {}} {
		t.Run(state, func(t *testing.T) {
			app, _ := startMotionPart(t, nil, func(cx *core.Scope, a *App) core.Node {
				return a.boardRowDetails(cx, pocket.BoardRow{ID: 2, State: state})
			})
			app.Find("id:board-row-details-2")
			for _, label := range []string{"Edit limits", "Drop…", "Reopen", "Resolve…"} {
				if app.Exists("role:button "+label) != slices.Contains(want, label) {
					t.Errorf("%s availability in %s", label, state)
				}
			}
		})
	}
}

func TestBoardResolveLinksThreadOrMarksFailed(t *testing.T) {
	sup := 7
	row := pocket.BoardRow{ID: 3, Rev: 2, State: "unknown", Title: "Launch unknown"}
	app, a := startMotionPart(t, func(a *App) {
		a.desk.board = &pocket.Board{Supervisor: &sup, Rows: []pocket.BoardRow{row}}
	}, func(cx *core.Scope, a *App) core.Node { return a.boardRowDetails(cx, row) })
	app.Press("role:button Resolve…")
	see(t, app, "Link the thread that launched. If none launched, mark this row failed so it can be reopened.")
	if app.Enabled("role:button Link thread") || !app.Enabled("role:button Mark failed") {
		t.Fatal("Link thread is on without a thread")
	}
	app.Type("id:board-thread-3", "T12")
	if !app.Enabled("role:button Link thread") {
		t.Fatal("Link thread is off with a thread")
	}
	posts := make(chan map[string]any, 1)
	a.link.client.HTTP = &http.Client{Transport: motionRoutes(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			posts <- body
			return reply(r, `{}`), nil
		}
		return reply(r, `{"supervisor":7,"rows":[]}`), nil
	})}
	app.Press("role:button Link thread")
	app.WaitUntil(wait, func() bool { return !a.desk.boardBusy && !a.desk.boardLoading })
	if body := <-posts; body["op"] != "resolve" || body["thread"] != "T12" || body["rev"] != float64(2) {
		t.Fatalf("resolve = %v", body)
	}
}

func TestBoardDropAsksToConfirmAndCancels(t *testing.T) {
	sup := 7
	row := pocket.BoardRow{ID: 4, Rev: 1, State: "waiting"}
	app, a := startMotionPart(t, func(a *App) {
		a.desk.board = &pocket.Board{Supervisor: &sup, Rows: []pocket.BoardRow{row}}
	}, func(cx *core.Scope, a *App) core.Node { return a.boardRowDetails(cx, row) })
	app.Press("role:button Drop…")
	see(t, app, "Drop this row? Dropped rows cannot be reopened.", "Editing revision 1")
	app.Find("role:button Confirm drop")
	app.Press("role:button Cancel")
	if a.desk.boardEditors[4] != nil {
		t.Fatal("Cancel left the form open")
	}
	app.WaitForGone("role:button Confirm drop", wait)
}

// toastTexts are the toasts shown and waiting, oldest first.
func toastTexts(a *App) []string {
	texts := slices.Clone(a.pendingToasts)
	if n := a.ui.toasts.shown.GetUntracked(); n != nil {
		texts = append(texts, n.Title)
	}
	for _, n := range a.ui.toasts.queue {
		texts = append(texts, n.Title)
	}
	return texts
}
