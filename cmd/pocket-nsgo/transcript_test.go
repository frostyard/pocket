package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/frostyard/pocket/internal/pocket"
)

// sessionWindow starts the window on the made-up team with session 7 open
// and its transcript holding entries, as the conversation pane draws them.
func sessionWindow(t *testing.T, entries ...*pocket.Entry) (*nsgotest.App, *App) {
	t.Helper()
	return startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.open(7)
		a.loading = 0
		for _, e := range entries {
			a.view.Order = append(a.view.Order, e.ID)
			a.view.Entries[e.ID] = e
		}
	})
}

// shown applies a change to the App on the UI thread and lets the window
// draw it.
func shown(app *nsgotest.App, a *App, change func()) {
	change()
	a.changed()
	app.Settle()
}

// countText says how many times the window shows want.
func countText(app *nsgotest.App, want string) int {
	n := 0
	for _, s := range app.Texts() {
		n += strings.Count(s, want)
	}
	return n
}

// hasText reports whether the window shows want.
func hasText(app *nsgotest.App, want string) bool { return countText(app, want) > 0 }

func TestCallState(t *testing.T) {
	waiting := &pocket.ToolSlot{Status: "waiting"}
	success := &pocket.Entry{Kind: "toolResult"}
	failure := &pocket.Entry{Kind: "toolResult", IsError: true}
	for _, tc := range []struct {
		name string
		call call
		want stepState
	}{
		{"running", call{slot: &pocket.ToolSlot{Status: "running"}}, stepRunning},
		{"waiting", call{slot: waiting}, stepRunning},
		{"sleeping", call{slot: &pocket.ToolSlot{Status: "sleeping"}}, stepRunning},
		{"pending", call{slot: &pocket.ToolSlot{Status: "pending"}}, stepQueued},
		{"empty", call{slot: &pocket.ToolSlot{}}, stepQueued},
		{"unknown", call{slot: &pocket.ToolSlot{Status: "unknown"}}, stepQueued},
		{"done_slot_without_result", call{slot: &pocket.ToolSlot{Status: "done"}}, stepQueued},
		{"result_before_slot", call{result: success, slot: waiting}, stepDone},
		{"error_before_result", call{result: failure, slot: waiting}, stepFailed},
		{"approval_before_error", call{asked: &pocket.Approval{}, result: failure, slot: waiting}, stepHeld},
		{"no_slot_or_result", call{}, stepDone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := callState(tc.call); got != tc.want {
				t.Fatalf("callState = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTranscriptTurnNoteDisclosure(t *testing.T) {
	const note = "Due today: 2 checks"
	for _, tc := range []struct {
		name, source, title string
	}{
		{"desk", "desk", "Note for Pi from desk:"},
		{"empty_source", "", "Note for Pi from an extension:"},
		{"blank_source", " \t", "Note for Pi from an extension:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, _ := sessionWindow(t, &pocket.Entry{ID: 7, Kind: "turnNote", Text: note, Source: tc.source})
			if !hasText(app, tc.title) || hasText(app, note) {
				t.Fatalf("collapsed transcript should show only the note title %q: %q", tc.title, app.Texts())
			}
			app.Press("role:button " + tc.title)
			if !hasText(app, note) {
				t.Fatalf("expanded transcript lacks %q: %q", note, app.Texts())
			}
		})
	}
}

// The web app's itemsOf (web/turns.js of Pi Pocket v0.30.1) closes a group of
// calls at every row that is not an answer, a turn note too.
func TestTurnNoteSplitsToolGroups(t *testing.T) {
	v := pocket.NewView()
	v.Order = []int{6, 7, 8}
	v.Entries[6] = &pocket.Entry{ID: 6, Kind: "assistant", Blocks: []pocket.Block{{Type: "toolCall", ID: "first"}}}
	note := &pocket.Entry{ID: 7, Kind: "turnNote", Text: "Due today: 2 checks", Source: "desk", At: 1234}
	v.Entries[7] = note
	v.Entries[8] = &pocket.Entry{ID: 8, Kind: "assistant", Blocks: []pocket.Block{{Type: "toolCall", ID: "second"}}}
	rows := buildItems(v)
	if len(rows) != 3 || rows[0].kind != itemTools || rows[1].kind != itemTurnNote || rows[2].kind != itemTools {
		t.Fatalf("want a note between 2 tool groups, got %+v", rows)
	}
	if row := rows[1]; row.key != "tn:7" || row.entry != note || row.text != note.Text || !row.at.Equal(note.At.Time()) {
		t.Fatalf("turn note row = %+v", row)
	}
}

func TestUserRowShowsFilesWithoutText(t *testing.T) {
	app, a := sessionWindow(t, &pocket.Entry{ID: 77, Kind: "user", Files: []string{"/home/team/reports/report.pdf"}})
	if !hasText(app, "report.pdf") {
		t.Fatalf("files-only row shows no file: %q", app.Texts())
	}
	if n := countText(app, "report.pdf"); n != 1 {
		t.Errorf("report.pdf drawn %d times, want 1", n)
	}
	// What the row draws for a file is what Find finds.
	a.tr.find = sessionFind{open: true, query: "report.pdf"}
	if n := len(a.findMatches()); n < 1 {
		t.Errorf("find does not match the shown file name: %d matches", n)
	}
}

// A message's images show as thumbnails, one for each image it carried.
func TestUserRowShowsImageThumbnails(t *testing.T) {
	app, _ := sessionWindow(t,
		&pocket.Entry{ID: 77, Kind: "user", Images: 1},
		&pocket.Entry{ID: 78, Kind: "user", Images: 3})
	for _, id := range []string{"picture-77-0", "picture-78-0", "picture-78-1", "picture-78-2"} {
		if !app.Exists("id:" + id) {
			t.Errorf("images-only rows show no %s: %q", id, app.Texts())
		}
	}
	if app.Exists("id:picture-77-1") {
		t.Error("a message of 1 image shows 2")
	}
}

func TestUserRowShowsTextFilesAndImages(t *testing.T) {
	app, _ := sessionWindow(t,
		&pocket.Entry{ID: 77, Kind: "user", Text: "Look at these", Files: []string{"report.pdf", "/tmp/x/photo.png"}, Images: 2})
	for _, want := range []string{"Look at these", "report.pdf", "photo.png", "Brian (you)"} {
		if !hasText(app, want) {
			t.Errorf("mixed row lacks %q: %q", want, app.Texts())
		}
	}
	if !app.Exists("id:picture-77-1") {
		t.Errorf("mixed row lacks its 2 images: %q", app.Texts())
	}
}

func TestUserRowShowsLegacyAttachmentsOnce(t *testing.T) {
	legacy := "Here you go" + attachedMarker + "- /home/team/a/notes.txt\n- /home/team/a/report.pdf"
	app, _ := sessionWindow(t,
		&pocket.Entry{ID: 77, Kind: "user", Text: legacy, Files: []string{"/home/team/a/report.pdf", "/home/team/a/photo.png"}},
		&pocket.Entry{ID: 78, Kind: "user", Text: "Only the old form" + attachedMarker + "- /home/team/b/legacy.txt"})
	for _, want := range []string{"Here you go", "Only the old form", "notes.txt", "report.pdf", "photo.png", "legacy.txt"} {
		if !hasText(app, want) {
			t.Errorf("legacy row lacks %q: %q", want, app.Texts())
		}
	}
	for _, want := range []string{"notes.txt", "report.pdf", "photo.png", "legacy.txt"} {
		if n := countText(app, want); n != 1 {
			t.Errorf("%s drawn %d times, want once: %q", want, n, app.Texts())
		}
	}
	if hasText(app, "Attached files (saved on the server)") {
		t.Error("the legacy suffix is still drawn as text")
	}
}

// A recorded name repeats a legacy path by its base name, but 2 recorded files
// with the same base name in different folders are 2 files.
func TestUserRowAttachmentRepeats(t *testing.T) {
	legacy := "Two" + attachedMarker + "- /home/team/a/report.pdf"
	app, _ := sessionWindow(t,
		&pocket.Entry{ID: 77, Kind: "user", Text: legacy, Files: []string{"report.pdf"}},
		&pocket.Entry{ID: 78, Kind: "user", Files: []string{"/x/data.csv", "/y/data.csv"}})
	if n := countText(app, "report.pdf"); n != 1 {
		t.Errorf("report.pdf drawn %d times, want once: %q", n, app.Texts())
	}
	if n := countText(app, "data.csv"); n != 2 {
		t.Errorf("data.csv drawn %d times, want 2: %q", n, app.Texts())
	}
}

// File names keep their case: Report.pdf and report.pdf are 2 files, while the
// exact same name twice is 1.
func TestUserRowKeepsCaseDistinctFiles(t *testing.T) {
	app, _ := sessionWindow(t,
		&pocket.Entry{ID: 77, Kind: "user", Files: []string{"Report.pdf", "report.pdf", "report.pdf"}},
		&pocket.Entry{ID: 78, Kind: "user", Text: "Old" + attachedMarker + "- /a/Notes.txt\n- /a/notes.txt"})
	for _, want := range []string{"Report.pdf", "report.pdf", "Notes.txt", "notes.txt"} {
		if n := countText(app, want); n != 1 {
			t.Errorf("%s drawn %d times, want once: %q", want, n, app.Texts())
		}
	}
}

// A file named like an image does not take the image's place.
func TestUserRowFileNamedImages(t *testing.T) {
	app, _ := sessionWindow(t,
		&pocket.Entry{ID: 77, Kind: "user", Files: []string{"images"}, Images: 1})
	if countText(app, "images") < 1 || !app.Exists("id:picture-77-0") {
		t.Fatalf("row lacks the file or the image: %q", app.Texts())
	}
}

// The pane opens on a loading state, then the transcript, or a fresh start
// for a session with nothing in it.
func TestConversationPaneStates(t *testing.T) {
	app, a := startWindow(t, testOptions(t), func(a *App) { teamFixture(a); a.open(7) })
	app.Find("text:Opening the session…")
	shown(app, a, func() { a.loading = 0 })
	app.Find("text:A fresh start")
	app.Find("text:Tell Pi what to do. Enter sends, Shift+Enter starts a new line.")
	shown(app, a, func() {
		a.view.Order = []int{1}
		a.view.Entries[1] = &pocket.Entry{ID: 1, Kind: "assistant", Blocks: []pocket.Block{{Type: "text", Text: "The answer is **42**."}}}
		a.view.Rev++
	})
	app.Find("id:transcript")
	if !hasText(app, "42") || hasText(app, "A fresh start") {
		t.Fatalf("the stored reply is not shown: %q", app.Texts())
	}
}

// A session chosen in the navigation opens in the conversation pane, its
// menu in its head.
func TestSessionOpensFromTheNavigation(t *testing.T) {
	app, a := startTeam(t)
	app.Press("id:session-4")
	if a.current != 4 {
		t.Fatalf("the open session is %d", a.current)
	}
	app.Find("text:Opening the session…")
	app.Find("id:session-tools")
	shown(app, a, func() {
		a.loading = 0
		a.view.Order = []int{1}
		a.view.Entries[1] = &pocket.Entry{ID: 1, Kind: "user", Text: "Draft them from the changelog"}
		a.view.Rev++
	})
	app.Find("text:Draft them from the changelog")
}

// Every kind of stored row draws what it says.
func TestTranscriptRowKinds(t *testing.T) {
	app, a := sessionWindow(t,
		&pocket.Entry{ID: 1, Kind: "user", Text: "[subagent scout] Found 3 files\nThe rest of the report"},
		&pocket.Entry{ID: 2, Kind: "assistant", Blocks: []pocket.Block{{Type: "thinking", Text: "Look at the tests first\nthen the code"}}, StopReason: "aborted"},
		&pocket.Entry{ID: 3, Kind: "assistant", Error: "overloaded"},
		&pocket.Entry{ID: 4, Kind: "compaction", Summary: "The work so far."},
		&pocket.Entry{ID: 5, Kind: "shell", Command: "make test\nmore", Output: "ok all", By: "Brian", Status: "running"},
		&pocket.Entry{ID: 6, Kind: "reset"},
		&pocket.Entry{ID: 7, Kind: "fromPi", Title: "a terminal run"})
	for _, want := range []string{"[subagent scout] Found 3 files", "Thought · Look at the tests first", "Stopped", "overloaded",
		"Context compacted", "$ make test", "ok all", "running", "Context reset", "Continued from Pi in the terminal: a terminal run"} {
		if !hasText(app, want) {
			t.Errorf("transcript lacks %q: %q", want, app.Texts())
		}
	}
	// Folded rows open to show what they fold.
	for _, folded := range []string{"The rest of the report", "then the code", "The work so far."} {
		if hasText(app, folded) {
			t.Errorf("%q shows while folded", folded)
		}
	}
	app.Press("role:button [subagent scout] Found 3 files")
	app.Press("role:button Context compacted")
	for _, want := range []string{"The rest of the report", "The work so far."} {
		if !hasText(app, want) {
			t.Errorf("opened row lacks %q: %q", want, app.Texts())
		}
	}
	if !a.tr.open["u:1"] || !a.tr.open["c:4"] {
		t.Fatalf("opened rows %v", a.tr.open)
	}
}

// A run of calls at work opens by itself, and folds once the person closes
// it; each call opens to show what came of it.
func TestToolsRowOpensWhileWorking(t *testing.T) {
	app, a := sessionWindow(t,
		&pocket.Entry{ID: 1, Kind: "assistant", Blocks: []pocket.Block{
			{Type: "toolCall", ID: "c1", Name: "bash", Args: map[string]any{"command": "make test"}},
			{Type: "toolCall", ID: "c2", Name: "read", Args: map[string]any{"path": "main.go"}},
		}},
		&pocket.Entry{ID: 2, Kind: "toolResult", CallID: "c1", Text: "all tests passed"})
	app.Find("text:2 tools · bash, read")
	if hasText(app, "make test") {
		t.Fatal("an idle run shows its calls")
	}
	shown(app, a, func() {
		a.view.Live = pocket.Live{Busy: true, Tools: []pocket.ToolSlot{{CallID: "c2", Name: "read", Status: "running"}}}
		a.view.LiveRev++
	})
	app.Find("text:make test")
	app.Find("id:call:c2")
	app.Press("role:button 2 tools · bash, read")
	if hasText(app, "make test") || !a.tr.closed["g:1:c1"] {
		t.Fatal("the run at work did not fold when closed")
	}
	app.Press("role:button 2 tools · bash, read")
	app.Press("role:button bash · make test")
	app.Find("text:all tests passed")
}

// An edit's diff shows in the diff view.
func TestCallRowShowsAnEditsDiff(t *testing.T) {
	details, _ := json.Marshal(map[string]string{"diff": " 1 package main\n-2 old line\n+2 new line\n 3 }"})
	app, _ := sessionWindow(t,
		&pocket.Entry{ID: 1, Kind: "assistant", Blocks: []pocket.Block{{Type: "toolCall", ID: "e1", Name: "edit", Args: map[string]any{"path": "/src/main.go"}}}},
		&pocket.Entry{ID: 2, Kind: "toolResult", CallID: "e1", Details: details})
	app.Press("role:button edit · /src/main.go")
	app.Find("id:diff")
}

func TestEditPatch(t *testing.T) {
	patch, n, ok := editPatch("/src/main.go", " 1 package main\n-2 old\n+2 new\n+3 added\n 3 }\n     ...\n 9 func f() {\n-10 x\n+11 y")
	if !ok || n != 8 {
		t.Fatalf("patch %v %d", ok, n)
	}
	want := "--- a/src/main.go\n+++ b/src/main.go\n@@ -1,3 +1,4 @@\n package main\n-old\n+new\n+added\n }\n@@ -9,2 +10,2 @@\n func f() {\n-x\n+y\n"
	if patch != want {
		t.Fatalf("patch\n%s\nwant\n%s", patch, want)
	}
	if _, _, ok := editPatch("x", "not a diff"); ok {
		t.Fatal("text that is no diff made a patch")
	}
	unified := "@@ -1 +1 @@\n-a\n+b"
	if p, _, ok := editPatch("f.txt", unified); !ok || !strings.HasPrefix(p, "--- a/f.txt\n+++ b/f.txt\n@@ -1 +1 @@") {
		t.Fatalf("a unified diff became %q", p)
	}
}

// The live row shows the reply being written as it streams, a breathing
// Working… while nothing else shows Pi at work, and a wait for a usage
// limit.
func TestTranscriptLiveRowStreams(t *testing.T) {
	app, a := sessionWindow(t, &pocket.Entry{ID: 1, Kind: "user", Text: "Go"})
	shown(app, a, func() { a.view.Live = pocket.Live{Busy: true}; a.view.LiveRev++ })
	app.Find("id:live-row")
	if !hasText(app, "Working…") {
		t.Fatalf("no Working…: %q", app.Texts())
	}
	shown(app, a, func() {
		if err := json.Unmarshal([]byte(`{"busy":true,"generation":{"message":{"blocks":[{"type":"text","text":"Half a"}]}}}`), &a.view.Live); err != nil {
			t.Fatal(err)
		}
		a.view.LiveRev++
	})
	app.Find("id:live-text-0")
	if !hasText(app, "Half a") || hasText(app, "Working…") {
		t.Fatalf("the streaming reply is not shown: %q", app.Texts())
	}
	text := app.Find("id:live-text-0").ID
	shown(app, a, func() {
		a.view.Live.Generation.Message.Blocks[0].Text = "Half a reply"
		a.view.LiveRev++
	})
	if !hasText(app, "Half a reply") {
		t.Fatalf("the reply did not follow its text: %q", app.Texts())
	}
	if app.Find("id:live-text-0").ID != text {
		t.Fatal("a streaming delta built the reply's view again")
	}
	shown(app, a, func() {
		a.view.Live = pocket.Live{Limit: &pocket.Limit{Provider: "anthropic", Reason: "usage", Until: pocket.Millis(fixtureNow.Add(time.Hour).UnixMilli())}}
		a.view.LiveRev++
	})
	app.Find("text:Waiting for a usage limit. anthropic: usage.")
	shown(app, a, func() { a.view.Live = pocket.Live{}; a.view.LiveRev++ })
	if app.Exists("id:live-row") {
		t.Fatal("the live row stayed after the run")
	}
}

// A live-only update builds no stored row again: their views stay.
func TestStoredRowsStayOnALiveUpdate(t *testing.T) {
	app, a := sessionWindow(t,
		&pocket.Entry{ID: 1, Kind: "assistant", Blocks: []pocket.Block{{Type: "text", Text: "stored row one"}}},
		&pocket.Entry{ID: 2, Kind: "user", Text: "stored row two"})
	one, two := app.Find("id:row-t:1:0").ID, app.Find("id:row-u:2").ID
	for i := range 3 {
		shown(app, a, func() {
			a.view.Live = pocket.Live{Busy: true, Tools: []pocket.ToolSlot{{CallID: "c9", Name: "bash", Status: "running", Output: strings.Repeat("x", i)}}}
			a.view.LiveRev++
		})
	}
	if app.Find("id:row-t:1:0").ID != one || app.Find("id:row-u:2").ID != two {
		t.Fatal("a live update built the stored rows again")
	}
}
