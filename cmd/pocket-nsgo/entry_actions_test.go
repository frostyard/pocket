package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/frostyard/pocket/internal/pocket"
)

// entryActsCall is one request the window sent the fake server.
type entryActsCall struct{ method, path, body string }

// entryActsServer answers the entry actions' routes as a test sets them,
// records every request, and answers reads it does not know 404.
type entryActsServer struct {
	mu     sync.Mutex
	calls  []entryActsCall
	answer map[string]func() *http.Response
}

func (s *entryActsServer) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
	}
	key := r.Method + " " + r.URL.Path
	s.mu.Lock()
	s.calls = append(s.calls, entryActsCall{r.Method, r.URL.Path, string(body)})
	answer := s.answer[key]
	s.mu.Unlock()
	if answer == nil {
		return withStatus(r, http.StatusNotFound, `{"error":"no such route"}`), nil
	}
	resp := answer()
	resp.Request = r
	return resp, nil
}

// on sets the answer to a route ("POST /api/c/7/resend").
func (s *entryActsServer) on(route string, answer func() *http.Response) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answer[route] = answer
}

// sent lists the requests to path.
func (s *entryActsServer) sent(path string) []entryActsCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []entryActsCall
	for _, c := range s.calls {
		if c.path == path {
			out = append(out, c)
		}
	}
	return out
}

// entryActsJSON answers status with body.
func entryActsJSON(status int, body string) func() *http.Response {
	return func() *http.Response {
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
	}
}

// entryActsPNG answers an image of w by h pixels.
func entryActsPNG(t *testing.T, w, h int) func() *http.Response {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: uint8(40 + x*4), G: uint8(90 + y*3), B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	return func() *http.Response {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/png"}}, Body: io.NopCloser(bytes.NewReader(data))}
	}
}

// entryActsModels are the hello's models of the tests.
var entryActsModels = []pocket.Model{
	{Provider: "anthropic", ID: "claude-opus-5-5", Name: "Claude Opus 5.5"},
	{Provider: "anthropic", ID: "claude-sonnet-5-5", Name: "Claude Sonnet 5.5"},
	{Provider: "openai", ID: "gpt-6", Name: "GPT-6"},
}

// entryActsWindow starts the window on session 7 of the made-up team, a
// session the person may fork, holding entries, over a fake server.
// setup, when set, changes the App after.
func entryActsWindow(t *testing.T, setup func(a *App), entries ...*pocket.Entry) (*nsgotest.App, *App, *entryActsServer) {
	t.Helper()
	srv := newEntryActsServer()
	app, a := entryActsWindowOn(t, srv, setup, entries...)
	return app, a, srv
}

// newEntryActsServer is a fake server with no routes yet.
func newEntryActsServer() *entryActsServer {
	return &entryActsServer{answer: map[string]func() *http.Response{}}
}

// entryActsWindowOn is entryActsWindow over srv, whose routes a test sets
// before the window first draws (and reads what a row shows).
func entryActsWindowOn(t *testing.T, srv *entryActsServer, setup func(a *App), entries ...*pocket.Entry) (*nsgotest.App, *App) {
	t.Helper()
	return startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: srv}
		a.hello.Models = entryActsModels
		a.open(7)
		a.loading = 0
		a.view.Conversation = pocket.Conversation{ID: 7, Kind: "session", Title: "Fix the build"}
		a.view.Agent.ModelName = "Claude Opus 5.5"
		a.view.Agent.Model = &struct {
			Provider string `json:"provider"`
			ModelID  string `json:"modelId"`
		}{Provider: "anthropic", ModelID: "claude-opus-5-5"}
		for _, e := range entries {
			a.view.Order = append(a.view.Order, e.ID)
			a.view.Entries[e.ID] = e
		}
		a.view.Rev++
		if setup != nil {
			setup(a)
		}
	})
}

// entryActsBody decodes a request's JSON body.
func entryActsBody(t *testing.T, c entryActsCall) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(c.body), &out); err != nil {
		t.Fatalf("body %q: %v", c.body, err)
	}
	return out
}

// entryActsWaitSent waits until the window sent n requests to path.
func entryActsWaitSent(t *testing.T, app *nsgotest.App, srv *entryActsServer, path string, n int) []entryActsCall {
	t.Helper()
	inspectorWait(t, app, func() bool { return len(srv.sent(path)) >= n })
	return srv.sent(path)
}

// A message's menu edits it and sends it again, on another model, in a new
// session the window opens.
func TestEntryActsEditAndSendAgain(t *testing.T) {
	app, a, srv := entryActsWindow(t, nil, &pocket.Entry{ID: 11, Kind: "user", Text: "Fix the build" + attachedMarker + "- /srv/log.txt"})
	srv.on("POST /api/c/7/resend", entryActsJSON(200, `{"id":42}`))
	app.Press("id:message-actions-11")
	app.Press("text:Edit and send again…")
	app.Find("id:resend-dialog")
	inspectorHas(t, app, "id:resend-dialog", "Edit and send again", "Model: this session's (Claude Opus 5.5)")
	app.Clear("id:resend-text")
	app.Type("id:resend-text", "Fix the build, then run make ci")
	app.Press("id:resend-model")
	app.Press("text:openai")
	app.Press("text:GPT-6")
	inspectorHas(t, app, "id:resend-dialog", "Model: GPT-6")
	app.Press("id:resend-send")
	got := entryActsWaitSent(t, app, srv, "/api/c/7/resend", 1)
	want := map[string]any{"entryId": float64(11), "text": "Fix the build, then run make ci",
		"model": map[string]any{"provider": "openai", "modelId": "gpt-6"}}
	if body := entryActsBody(t, got[0]); !reflect.DeepEqual(body, want) {
		t.Fatalf("resend sent %v, want %v", body, want)
	}
	inspectorWait(t, app, func() bool { return a.current == 42 })
	app.Settle()
	if app.Exists("id:resend-dialog") {
		t.Error("the dialog stays open on the new session")
	}
	inspectorHas(t, app, "", "Opened the new session. The original is unchanged.")
}

// The dialog starts from the message's words, without the files it lists,
// and sends nothing while the text is empty.
func TestEntryActsEditStartsFromTheWords(t *testing.T) {
	app, a, _ := entryActsWindow(t, nil, &pocket.Entry{ID: 11, Kind: "user", Text: "Fix the build" + attachedMarker + "- /srv/log.txt"})
	app.Press("id:message-actions-11")
	app.Press("text:Edit and send again…")
	var text string
	inspectorDo(app, a, func() { text = a.tr.acts.resend.text.GetUntracked() })
	if text != "Fix the build" {
		t.Fatalf("the dialog starts from %q", text)
	}
	app.Clear("id:resend-text")
	if app.Enabled("id:resend-send") {
		t.Error("an empty message may be sent")
	}
}

// Send again sends the message as it is, on the session's model: the body
// names only the entry.
func TestEntryActsSendAgain(t *testing.T) {
	app, a, srv := entryActsWindow(t, nil, &pocket.Entry{ID: 11, Kind: "user", Text: "Fix the build"})
	srv.on("POST /api/c/7/resend", entryActsJSON(200, `{"id":43}`))
	app.Press("id:message-actions-11")
	app.Press("text:Send again")
	got := entryActsWaitSent(t, app, srv, "/api/c/7/resend", 1)
	if body := entryActsBody(t, got[0]); !reflect.DeepEqual(body, map[string]any{"entryId": float64(11)}) {
		t.Fatalf("send again sent %v", body)
	}
	inspectorWait(t, app, func() bool { return a.current == 43 })
}

// A refused resend stays in the dialog, on the session it was asked in.
func TestEntryActsResendFailureStaysInTheDialog(t *testing.T) {
	app, a, srv := entryActsWindow(t, nil, &pocket.Entry{ID: 11, Kind: "user", Text: "Fix the build"})
	srv.on("POST /api/c/7/resend", entryActsJSON(400, `{"error":"Unknown model openai/gpt-6"}`))
	app.Press("id:message-actions-11")
	app.Press("text:Edit and send again…")
	app.Press("id:resend-send")
	entryActsWaitSent(t, app, srv, "/api/c/7/resend", 1)
	inspectorWait(t, app, func() bool { return a.tr.acts != nil && !a.tr.acts.branching })
	app.Settle()
	inspectorHas(t, app, "id:resend-dialog", "Could not send it again: Unknown model openai/gpt-6")
	if a.current != 7 {
		t.Fatalf("a failed resend opened session %d", a.current)
	}
}

// A second press while a send again is on its way sends nothing more.
func TestEntryActsBranchOnce(t *testing.T) {
	release := make(chan struct{})
	app, a, srv := entryActsWindow(t, nil, &pocket.Entry{ID: 11, Kind: "user", Text: "Fix the build"})
	srv.on("POST /api/c/7/resend", func() *http.Response { <-release; return entryActsJSON(200, `{"id":44}`)() })
	inspectorDo(app, a, func() { a.sendAgain(11); a.sendAgain(11) })
	entryActsWaitSent(t, app, srv, "/api/c/7/resend", 1)
	close(release)
	inspectorWait(t, app, func() bool { return a.current == 44 })
	if n := len(srv.sent("/api/c/7/resend")); n != 1 {
		t.Fatalf("2 presses sent %d resends", n)
	}
}

// Fork from here goes under the last words of each of Pi's finished
// replies, and opens the fork the server makes from that entry.
func TestEntryActsForkFromReply(t *testing.T) {
	app, a, srv := entryActsWindow(t, nil,
		&pocket.Entry{ID: 11, Kind: "user", Text: "Fix the build"},
		&pocket.Entry{ID: 12, Kind: "assistant", StopReason: "stop", Blocks: []pocket.Block{
			{Type: "text", Text: "First I looked."}, {Type: "thinking", Text: "hm"}, {Type: "text", Text: "The build is fixed."}}})
	srv.on("POST /api/c/7/fork", entryActsJSON(200, `{"id":45}`))
	if n := len(app.Query("id:fork-12")); n != 1 {
		t.Fatalf("a reply of 2 text blocks shows %d fork buttons", n)
	}
	if !app.Exists("id:row-t:12:2 >> id:fork-12") {
		t.Fatal("Fork from here is not under the reply's last words")
	}
	app.Press("id:fork-12")
	got := entryActsWaitSent(t, app, srv, "/api/c/7/fork", 1)
	if body := entryActsBody(t, got[0]); !reflect.DeepEqual(body, map[string]any{"entryId": float64(12)}) {
		t.Fatalf("fork sent %v", body)
	}
	inspectorWait(t, app, func() bool { return a.current == 45 })
}

// A refused fork says why, and stays on the session.
func TestEntryActsForkFailure(t *testing.T) {
	app, a, srv := entryActsWindow(t, nil,
		&pocket.Entry{ID: 12, Kind: "assistant", StopReason: "stop", Blocks: []pocket.Block{{Type: "text", Text: "Done."}}})
	srv.on("POST /api/c/7/fork", entryActsJSON(400, `{"error":"Fork from one of Pi's finished replies."}`))
	app.Press("id:fork-12")
	entryActsWaitSent(t, app, srv, "/api/c/7/fork", 1)
	inspectorWait(t, app, func() bool { return !a.branching() })
	app.Settle()
	inspectorHas(t, app, "", "Forking from the reply: Fork from one of Pi's finished replies.")
	if a.current != 7 {
		t.Fatalf("a failed fork opened session %d", a.current)
	}
}

// Who may only watch, a subagent's conversation, and a reply that stopped
// to call tools get none of the actions.
func TestEntryActsGating(t *testing.T) {
	entries := []*pocket.Entry{
		{ID: 11, Kind: "user", Text: "Fix the build"},
		{ID: 12, Kind: "assistant", StopReason: "toolUse", Blocks: []pocket.Block{{Type: "text", Text: "Let me look."}, {Type: "toolCall", ID: "c1", Name: "bash", Args: map[string]any{"command": "make"}}}},
		{ID: 13, Kind: "toolResult", CallID: "c1", Text: "ok"},
		{ID: 14, Kind: "assistant", StopReason: "stop", Blocks: []pocket.Block{{Type: "text", Text: "Fixed."}}},
	}
	app, _, _ := entryActsWindow(t, nil, entries...)
	if !app.Exists("id:message-actions-11") || !app.Exists("id:fork-14") {
		t.Fatalf("the owner lacks the actions: %q", app.Texts())
	}
	if app.Exists("id:fork-12") {
		t.Error("a reply that stopped for tools may be forked")
	}
	for name, setup := range map[string]func(a *App){
		"viewer":   func(a *App) { a.hello.User.Role = "viewer" },
		"subagent": func(a *App) { a.view.Conversation.Kind = "subagent" },
	} {
		t.Run(name, func(t *testing.T) {
			app, _, _ := entryActsWindow(t, setup, entries...)
			app.Find("text:Fixed.")
			if app.Exists("id:message-actions-11") || app.Exists("id:fork-14") {
				t.Errorf("%s gets the entry actions", name)
			}
		})
	}
}

// A shell entry the view sent shortened reads in full on Show all, and
// the row shows the whole output for the visit.
func TestEntryActsShowAllShell(t *testing.T) {
	app, a, srv := entryActsWindow(t, nil,
		&pocket.Entry{ID: 5, Kind: "shell", Command: "make test", Output: "…the last lines", Status: "done", Truncated: 24000})
	srv.on("GET /api/c/7/entry/5", entryActsJSON(503, `{"error":"busy"}`))
	app.Press("id:show-all-5")
	entryActsWaitSent(t, app, srv, "/api/c/7/entry/5", 1)
	inspectorWait(t, app, func() bool { busy, err, _ := a.fullState(5); return !busy && err != "" })
	app.Settle()
	inspectorHas(t, app, "id:shell-row", "Could not read it in full: busy")
	srv.on("GET /api/c/7/entry/5", entryActsJSON(200, `{"id":5,"kind":"shell","command":"make test","output":"the first lines\n…the last lines","status":"done"}`))
	app.Press("id:shell-row >> role:button Try again")
	inspectorWait(t, app, func() bool { _, _, e := a.fullState(5); return e != nil })
	app.Settle()
	inspectorHas(t, app, "id:shell-row", "the first lines\n…the last lines")
	if app.Exists("id:show-all-5") {
		t.Error("Show all stays after the whole output")
	}
}

// A call whose arguments and result the view sent shortened reads both
// entries in full, and shows them whole.
func TestEntryActsShowAllCall(t *testing.T) {
	app, a, srv := entryActsWindow(t, nil,
		&pocket.Entry{ID: 12, Kind: "assistant", StopReason: "toolUse", Blocks: []pocket.Block{
			{Type: "toolCall", ID: "c1", Name: "codemode", Args: map[string]any{"code": "short"}, Clipped: map[string]int{"code": 9000}}}},
		&pocket.Entry{ID: 13, Kind: "toolResult", CallID: "c1", Text: "the start", Clipped: 12000})
	srv.on("GET /api/c/7/entry/12", entryActsJSON(200, `{"id":12,"kind":"assistant","blocks":[{"type":"toolCall","id":"c1","name":"codemode","args":{"code":"the whole script"}}]}`))
	srv.on("GET /api/c/7/entry/13", entryActsJSON(200, `{"id":13,"kind":"toolResult","callId":"c1","text":"the start and the whole end"}`))
	app.Press("id:call:c1 >> role:button")
	app.Press("id:show-all-call:c1")
	inspectorWait(t, app, func() bool {
		_, _, call := a.fullState(12)
		_, _, result := a.fullState(13)
		return call != nil && result != nil
	})
	app.Settle()
	inspectorHas(t, app, "id:call:c1", "the start and the whole end")
	if !strings.Contains(strings.Join(app.Texts(), "\n"), "the whole script") {
		t.Errorf("the call's arguments stay shortened: %q", app.Texts())
	}
}

// Show all shows the whole output the server sent, also past 20,000
// bytes: the middle is not cut out of a shell's or a call's output
// (frostyard/pocket#133).
func TestEntryActsShowAllShowsTheWholeLongOutput(t *testing.T) {
	const middle = "MIDDLE LINE FROM SERVER"
	output := strings.Repeat("a\n", 5020) + middle + "\n" + strings.Repeat("b\n", 5020)
	app, a, srv := entryActsWindow(t, nil,
		&pocket.Entry{ID: 5, Kind: "shell", Command: "make test", Output: "clipped output", Status: "done", Truncated: len(output)},
		&pocket.Entry{ID: 12, Kind: "assistant", StopReason: "toolUse", Blocks: []pocket.Block{
			{Type: "toolCall", ID: "c1", Name: "bash", Args: map[string]any{"command": "make test"}}}},
		&pocket.Entry{ID: 13, Kind: "toolResult", CallID: "c1", Text: "clipped result", Clipped: len(output)})
	shell, _ := json.Marshal(pocket.Entry{ID: 5, Kind: "shell", Command: "make test", Output: output, Status: "done"})
	result, _ := json.Marshal(pocket.Entry{ID: 13, Kind: "toolResult", CallID: "c1", Text: output})
	srv.on("GET /api/c/7/entry/5", entryActsJSON(200, string(shell)))
	srv.on("GET /api/c/7/entry/13", entryActsJSON(200, string(result)))
	app.Press("id:show-all-5")
	app.Press("id:call:c1 >> role:button")
	app.Press("id:show-all-call:c1")
	inspectorWait(t, app, func() bool {
		_, _, s := a.fullState(5)
		_, _, r := a.fullState(13)
		return s != nil && r != nil
	})
	app.Settle()
	for _, row := range []string{"id:shell-row", "id:call:c1"} {
		if !app.Exists(row + " >> text:" + middle) {
			t.Errorf("%s hid %q of the %d bytes Show all read", row, middle, len(output))
		}
	}
}

// A long preview the view sent whole, which Show all did not read, keeps
// its start and end alone: only Show all lifts the bound on what a code
// box shows (frostyard/pocket#133).
func TestEntryActsLongPreviewStaysBounded(t *testing.T) {
	const middle = "MIDDLE OF A PREVIEW"
	output := strings.Repeat("a\n", 5020) + middle + "\n" + strings.Repeat("b\n", 5020)
	app, _, _ := entryActsWindow(t, nil,
		&pocket.Entry{ID: 12, Kind: "assistant", StopReason: "toolUse", Blocks: []pocket.Block{
			{Type: "toolCall", ID: "c1", Name: "bash", Args: map[string]any{"command": "make lint"}}}},
		&pocket.Entry{ID: 13, Kind: "toolResult", CallID: "c1", Text: output})
	app.Press("id:call:c1 >> role:button")
	if !app.Exists("id:call:c1 >> text:a\na\n") {
		t.Fatalf("the preview shows nothing: %q", app.Texts())
	}
	if app.Exists("id:call:c1 >> text:" + middle) {
		t.Errorf("a preview of %d bytes shows whole: only Show all lifts the bound", len(output))
	}
}

// Reading an entry in full changes what its row shows, not the rows: the
// stored rows are not built again.
func TestEntryActsFullKeepsTheStoredRows(t *testing.T) {
	a := &App{}
	a.view = textView(3)
	a.view.Entries[4] = &pocket.Entry{ID: 4, Kind: "shell", Command: "make", Output: "tail", Truncated: 9000}
	a.view.Order = append(a.view.Order, 4)
	a.tr.viewChanged(a)
	// A mark a build of the rows would not keep.
	a.tr.items[0].md = "kept"
	a.acts().full[4] = &fullRead{entry: &pocket.Entry{ID: 4, Kind: "shell", Output: "head\ntail"}}
	update(t, a, &pocket.ViewUpdate{Live: pocket.Live{Busy: true}})
	if a.tr.items[0].md != "kept" {
		t.Fatal("a live update after a full read built the stored rows again")
	}
	v := a.rowValueOf(&a.tr.items[3])
	if v.Shell.Output != "head\ntail" || v.Shell.Short {
		t.Fatalf("the shell row shows %+v", v.Shell)
	}
}

// A message's images load as thumbnails away from the UI thread; one that
// fails says so with Try again, and one pressed shows larger.
func TestEntryActsImages(t *testing.T) {
	srv := newEntryActsServer()
	srv.on("GET /api/c/7/image/77/0", entryActsPNG(t, 40, 30))
	srv.on("GET /api/c/7/image/77/1", entryActsJSON(404, `{"error":"No such image"}`))
	app, a := entryActsWindowOn(t, srv, nil, &pocket.Entry{ID: 77, Kind: "user", Text: "Look", Images: 2})
	inspectorWait(t, app, func() bool {
		return len(a.picturesOf(77, 2)) == 2 && a.picturesOf(77, 2)[0].State == pictureReady && a.picturesOf(77, 2)[1].State == pictureFailed
	})
	app.Settle()
	inspectorHas(t, app, "id:picture-77-1", "Not loaded")
	if got := a.pictureSource(pictureKey{77, 0}); got.Pixels == nil || got.Pixels.Rect.Dx() != 40 {
		t.Fatalf("the first image decoded to %+v", got.Pixels)
	}
	srv.on("GET /api/c/7/image/77/1", entryActsPNG(t, 20, 20))
	app.Press("id:picture-77-1 >> role:button")
	inspectorWait(t, app, func() bool { return a.picturesOf(77, 2)[1].State == pictureReady })
	if n := len(srv.sent("/api/c/7/image/77/0")); n != 1 {
		t.Errorf("an image read %d times", n)
	}
	app.Settle()
	app.Press("id:picture-77-0")
	app.Find("id:picture-dialog")
	app.Find("id:picture-large")
}

// decodePicture keeps to 16 million pixels: a larger image fails before it
// decodes.
func TestEntryActsPictureBound(t *testing.T) {
	// The header of a PNG of 5000 by 4000 pixels: 20 million.
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], 5000)
	binary.BigEndian.PutUint32(ihdr[4:], 4000)
	ihdr[8], ihdr[9] = 8, 6
	chunk := append([]byte("IHDR"), ihdr...)
	var buf bytes.Buffer
	buf.WriteString("\x89PNG\r\n\x1a\n")
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(ihdr)))
	buf.Write(chunk)
	_ = binary.Write(&buf, binary.BigEndian, crc32.ChecksumIEEE(chunk))
	if _, err := decodePicture(buf.Bytes()); err == nil || !strings.Contains(err.Error(), "16 million") {
		t.Fatalf("a 20-million-pixel image: %v", err)
	}
	if _, err := decodePicture([]byte("not an image")); err == nil {
		t.Fatal("bytes that are no image decode")
	}
}

// The wait for a usage limit offers Try now; a press the server ignores
// says so, and a run already trying, or a viewer, gets none.
func TestEntryActsTryNow(t *testing.T) {
	limit := func(probing bool) func(a *App) {
		return func(a *App) {
			a.view.Live = pocket.Live{Busy: true, Limit: &pocket.Limit{Provider: "anthropic", Reason: "rate limited",
				Until: pocket.Millis(fixtureNow.Add(10 * time.Minute).UnixMilli()), Probing: probing}}
			a.view.LiveRev++
		}
	}
	app, _, srv := entryActsWindow(t, limit(false), &pocket.Entry{ID: 11, Kind: "user", Text: "Go"})
	srv.on("POST /api/c/7/limit/retry", entryActsJSON(200, `{"ok":false}`))
	app.Press("id:limit-banner >> role:button Try now")
	got := entryActsWaitSent(t, app, srv, "/api/c/7/limit/retry", 1)
	if body := entryActsBody(t, got[0]); len(body) != 0 {
		t.Fatalf("try now sent %v", body)
	}
	app.WaitUntil(10*time.Second, func() bool { return hasText(app, "Already trying: wait a moment.") })

	app, _, _ = entryActsWindow(t, limit(true), &pocket.Entry{ID: 11, Kind: "user", Text: "Go"})
	inspectorHas(t, app, "id:limit-banner", "Waiting for a usage limit. anthropic: rate limited. Pi is trying now.")
	if app.Exists("id:limit-banner >> role:button Try now") {
		t.Error("a run already trying offers Try now")
	}
	app, _, _ = entryActsWindow(t, func(a *App) { limit(false)(a); a.hello.User.Role = "viewer" }, &pocket.Entry{ID: 11, Kind: "user", Text: "Go"})
	app.Find("id:limit-banner")
	if app.Exists("id:limit-banner >> role:button Try now") {
		t.Error("a viewer gets Try now")
	}
}

// team_memory's calls are named as pi-pocket-team's team-web names them:
// by their action, with the agent, the lesson and its text; a run sums
// them up as proposed or checked agent lessons.
func TestEntryActsTeamMemoryCalls(t *testing.T) {
	add := pocket.Block{Type: "toolCall", ID: "m1", Name: "team_memory", Args: map[string]any{"action": "add", "agent": "duncan", "text": "Run make ci."}}
	list := pocket.Block{Type: "toolCall", ID: "m2", Name: "team_memory", Args: map[string]any{"action": "list"}}
	update := pocket.Block{Type: "toolCall", ID: "m3", Name: "team_memory", Args: map[string]any{"action": "update", "agent": "duncan", "id": "l2", "text": "Run make ci first."}}
	if got := toolLine(add); got != "save agent lesson · duncan Run make ci." {
		t.Errorf("add: %q", got)
	}
	if got := toolLine(update); got != "change agent lesson · duncan [l2] Run make ci first." {
		t.Errorf("update: %q", got)
	}
	if got := callName(pocket.Block{Name: "team_memory"}); got != "agent lessons" {
		t.Errorf("no action: %q", got)
	}
	if got := toolsTitle([]call{{block: add}, {block: update}, {block: list}, {block: pocket.Block{Name: "bash"}}}); got != "4 tools · proposed agent lesson ×2, checked agent lessons, bash" {
		t.Errorf("title: %q", got)
	}
	app, _, _ := entryActsWindow(t, nil, &pocket.Entry{ID: 12, Kind: "assistant", StopReason: "toolUse", Blocks: []pocket.Block{add}})
	inspectorHas(t, app, "id:call:m1", "save agent lesson", "duncan Run make ci.")
}

// TestPicturesTranscriptActions names pictures of the entry actions: a
// message's menu and thumbnails, Fork from here, Show all, Try now, and
// the Edit and send again dialog.
func TestPicturesTranscriptActions(t *testing.T) {
	if snapshotDir() == "" {
		t.Skip("POCKET_SNAPSHOT_DIR names no folder for pictures")
	}
	ms := func(d time.Duration) pocket.Millis { return pocket.Millis(fixtureNow.Add(-d).UnixMilli()) }
	srv := newEntryActsServer()
	srv.on("GET /api/c/7/image/11/0", entryActsPNG(t, 64, 48))
	srv.on("GET /api/c/7/image/11/1", entryActsJSON(404, `{"error":"No such image"}`))
	app, a := entryActsWindowOn(t, srv, func(a *App) {
		a.view.Live = pocket.Live{Busy: true, Limit: &pocket.Limit{Provider: "anthropic", Reason: "5-hour limit reached",
			Until: pocket.Millis(fixtureNow.Add(25 * time.Minute).UnixMilli())}}
		a.view.LiveRev++
	},
		&pocket.Entry{ID: 11, Kind: "user", Text: "The login page breaks on narrow windows: see the screenshots.", Images: 2, At: ms(12 * time.Minute)},
		&pocket.Entry{ID: 12, Kind: "assistant", StopReason: "toolUse", At: ms(11 * time.Minute), Blocks: []pocket.Block{
			{Type: "toolCall", ID: "m1", Name: "team_memory", Args: map[string]any{"action": "add", "agent": "duncan", "text": "Check narrow windows before reporting done."}},
			{Type: "toolCall", ID: "c1", Name: "bash", Args: map[string]any{"command": "make test"}}}},
		&pocket.Entry{ID: 13, Kind: "toolResult", CallID: "m1", Text: "Proposed."},
		&pocket.Entry{ID: 14, Kind: "toolResult", CallID: "c1", Text: "ok"},
		&pocket.Entry{ID: 15, Kind: "shell", Command: "go test ./...", By: "Brian", Status: "done", Output: "…\nok  \tgithub.com/frostyard/pocket/internal/app\t3.2s", Truncated: 24000, At: ms(10 * time.Minute)},
		&pocket.Entry{ID: 16, Kind: "assistant", StopReason: "stop", At: ms(9 * time.Minute), Blocks: []pocket.Block{
			{Type: "text", Text: "The login form overflowed its card below 480 points. It now wraps, and the tests pass."}}})
	inspectorWait(t, app, func() bool {
		p := a.picturesOf(11, 2)
		return p[0].State == pictureReady && p[1].State == pictureFailed
	})
	inspectorDo(app, a, func() { a.tr.open["g:12:m1"] = true })
	app.Screenshot("transcript-actions")
	app.Press("id:message-actions-11")
	app.Settle()
	app.Screenshot("transcript-message-menu")
	app.Press("text:Edit and send again…")
	app.Settle()
	app.Screenshot("transcript-edit-and-send-again")
}
