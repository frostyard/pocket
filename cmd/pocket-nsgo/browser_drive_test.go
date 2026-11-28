package main

import (
	"bytes"
	"encoding/json"
	"image"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/frostyard/pocket/internal/pocket"
)

// browserDriveServer is pocket-browser for session 2: a desktop-sized
// page whose frame is a 64×40 JPEG of a 1280×800 page, and what the
// window posts to it.
type browserDriveServer struct {
	mu     sync.Mutex
	inputs []pocket.BrowserInput
	posts  []string
	bodies map[string]string
	frame  []byte
}

// browserDriveState is the page the fake server shows.
const browserDriveState = `{"available":true,"open":true,"title":"Example dashboard","url":"http://localhost:5173/","viewport":{"width":1280,"height":800,"scale":1},"preset":"desktop","canGoBack":true,"canGoForward":false,"errors":1,"logs":3}`

func (b *browserDriveServer) route(r *http.Request) (*http.Response, error) {
	switch {
	case r.URL.Path == "/api/c/2/browser" && r.Method == "GET":
		return reply(r, browserDriveState), nil
	case r.URL.Path == "/api/c/2/browser/frame":
		if r.URL.Query().Get("after") != "0" {
			return withStatus(r, 204, ""), nil
		}
		resp := reply(r, "")
		resp.Header = http.Header{"Content-Type": {"image/jpeg"}, "X-Seq": {"3"}, "X-Width": {"1280"}, "X-Height": {"800"}}
		resp.Body = io.NopCloser(bytes.NewReader(b.frame))
		return resp, nil
	case r.URL.Path == "/api/c/2/browser/console":
		return reply(r, `{"entries":[{"seq":1,"level":"nav","text":"http://localhost:5173/"},{"seq":2,"level":"log","text":"vite connected","source":"http://localhost:5173/@vite/client:1"},{"seq":3,"level":"error","text":"TypeError: chart is undefined"}]}`), nil
	case r.URL.Path == "/api/c/2/browser/servers":
		return reply(r, `{"servers":[{"port":5173,"url":"http://localhost:5173/","title":"Example dashboard"}]}`), nil
	case strings.HasPrefix(r.URL.Path, "/api/c/2/browser/") && r.Method == "POST":
		data, _ := io.ReadAll(r.Body)
		action := strings.TrimPrefix(r.URL.Path, "/api/c/2/browser/")
		b.mu.Lock()
		defer b.mu.Unlock()
		b.posts = append(b.posts, action)
		b.bodies[action] = string(data)
		if action == "input" {
			var body struct {
				Events []pocket.BrowserInput `json:"events"`
			}
			_ = json.Unmarshal(data, &body)
			b.inputs = append(b.inputs, body.Events...)
			return reply(r, `{"ok":true}`), nil
		}
		return reply(r, browserDriveState), nil
	}
	return withStatus(r, 404, `{}`), nil
}

// sent is what the window posted so far: the actions and the input
// events.
func (b *browserDriveServer) sent() ([]string, []pocket.BrowserInput) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.posts...), append([]pocket.BrowserInput(nil), b.inputs...)
}

// browserDriveWindow opens session 2 on a server with pocket-browser as
// role, and watches its browser until the frame shows. Timers never run:
// the watch reads one frame.
func browserDriveWindow(t *testing.T, role string, setup func(a *App)) (*nsgotest.App, *App, *browserDriveServer) {
	t.Helper()
	srv := &browserDriveServer{frame: browserJPEG(t, 64, 40), bodies: map[string]string{}}
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.hello.User.Role = role
		a.hello.Server.Extensions = []string{"pocket-browser"}
		a.opts.After = func(time.Duration, func()) {}
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(srv.route)}
		if setup != nil {
			setup(a)
		}
	})
	inspectorDo(app, a, func() { a.open(2) })
	app.Press("id:inspector >> role:button Watch browser")
	inspectorWait(t, app, func() bool { return a.browser != nil && a.browser.image.Pixels != nil && !a.browser.loading })
	app.Settle()
	return app, a, srv
}

// browserDriveTake takes control, through the first time's confirmation.
func browserDriveTake(t *testing.T, app *nsgotest.App) {
	t.Helper()
	app.Press("id:browser-watch >> role:button Take control")
	app.Find("text:Take control of Pi's browser?")
	app.Press("role:button Take Control")
	app.Find("id:browser-screen")
}

// browserDriveWaitInputs waits until the server took n input events.
func browserDriveWaitInputs(t *testing.T, app *nsgotest.App, srv *browserDriveServer, n int) []pocket.BrowserInput {
	t.Helper()
	app.WaitUntil(wait, func() bool { _, in := srv.sent(); return len(in) >= n })
	_, in := srv.sent()
	return in
}

// TestBrowserDriveNoInputBeforeControl keeps the watch read-only: no
// page to press, no address bar, and nothing sent, until the owner takes
// control and agrees to it.
func TestBrowserDriveNoInputBeforeControl(t *testing.T) {
	app, a, srv := browserDriveWindow(t, "owner", nil)
	inspectorHas(t, app, "id:browser-watch", "Read-only", "Example dashboard", "http://localhost:5173/")
	if app.Exists("id:browser-screen") || app.Exists("id:browser-address") || app.Exists("id:browser-watch >> role:button Back") {
		t.Fatal("a read-only watch offers to use the page")
	}
	inspectorDo(app, a, func() {
		a.sendBrowser(pocket.BrowserInput{Type: "click", X: 1, Y: 1})
		a.pressBrowser(core.PressEvent{Position: core.Point{X: 10, Y: 10}, Clicks: 1})
		a.openInBrowser(a.browser, "example.org")
	})
	app.Press("id:browser-watch >> role:button Take control")
	app.Find("text:Take control of Pi's browser?")
	app.Press("role:button Cancel")
	app.Settle()
	if app.Exists("id:browser-screen") || a.browser.drive != nil {
		t.Fatal("Cancel took control")
	}
	if posts, _ := srv.sent(); len(posts) != 0 {
		t.Fatalf("the watch posted without control: %v", posts)
	}
	browserDriveTake(t, app)
	inspectorHas(t, app, "id:browser-watch", "In control")
	app.Find("id:browser-address")
	if posts, _ := srv.sent(); len(posts) != 0 {
		t.Fatalf("taking control posted: %v", posts)
	}
}

// TestBrowserDriveClickMapsToThePage clicks the page at the point of the
// frame pressed, mapped from the drawn picture to the page's CSS pixels;
// the focus ring around the picture clicks nothing, and the wheel
// scrolls the page under the pointer.
func TestBrowserDriveClickMapsToThePage(t *testing.T) {
	app, _, srv := browserDriveWindow(t, "owner", nil)
	browserDriveTake(t, app)
	box := app.Find("id:browser-screen").Frame.Size
	ring := float64(browserFocusRing)
	w, h := float64(box.Width)-2*ring, float64(box.Height)-2*ring
	// The page is 1280×800, drawn to fit and centred.
	scale := min(w/1280, h/800)
	dw, dh := 1280*scale, 800*scale
	left, top := (w-dw)/2, (h-dh)/2
	if dw < 100 || dh < 60 {
		t.Fatalf("the page is drawn too small: %v", box)
	}
	at := func(fx, fy float64) core.Point {
		return core.Point{X: core.Points(ring + left + dw*fx), Y: core.Points(ring + top + dh*fy)}
	}
	app.PressAt("id:browser-screen", at(0.5, 0.5))
	app.PressAt("id:browser-screen", at(0.25, 0.75))
	app.PressAt("id:browser-screen", at(0.25, 0.75)) // a double click
	app.PressAt("id:browser-screen", core.Point{X: 1, Y: 1})
	app.Wheel("id:browser-screen", core.Point{Y: 120}, core.Modifiers{})
	browserDriveWaitInputs(t, app, srv, 5)
	app.Settle()
	_, in := srv.sent()
	want := []pocket.BrowserInput{{Type: "click", X: 640, Y: 400}, {Type: "click", X: 320, Y: 600},
		{Type: "mouse", Action: "down", X: 320, Y: 600, Count: 2}, {Type: "mouse", Action: "up", X: 320, Y: 600, Count: 2},
		{Type: "wheel", X: 640, Y: 400, DY: 120}}
	if len(in) != len(want) {
		t.Fatalf("events %+v, want %+v", in, want)
	}
	for i := range want {
		if in[i] != want[i] {
			t.Errorf("event %d: %+v, want %+v", i, in[i], want[i])
		}
	}
}

// TestBrowserDrivePagePoint maps points in letterboxed and pillarboxed
// frames.
func TestBrowserDrivePagePoint(t *testing.T) {
	page := image.Pt(390, 844)
	img := image.Pt(780, 1688)
	box := core.Size{Width: 300, Height: 200}
	// A phone page in a wide box: pillarboxed, 92.4 wide in the middle.
	if x, y, ok := browserPagePoint(box, img, page, core.Point{X: 150, Y: 100}); !ok || x != 195 || y != 422 {
		t.Fatalf("middle: %d %d %v", x, y, ok)
	}
	if _, _, ok := browserPagePoint(box, img, page, core.Point{X: 20, Y: 100}); ok {
		t.Fatal("the band beside the picture is on the page")
	}
	if x, y, ok := browserPagePoint(box, img, page, core.Point{X: 150 + 92.4/2, Y: 200}); !ok || x != 390 || y != 844 {
		t.Fatalf("corner: %d %d %v", x, y, ok)
	}
	if _, _, ok := browserPagePoint(core.Size{}, img, page, core.Point{}); ok {
		t.Fatal("a view not laid out yet maps points")
	}
}

// TestBrowserDriveKeysGoToThePage sends keys and typed text to the page
// while the frame has the keyboard focus, and none of the window's
// shortcuts run then; once the focus leaves, the window's keys work
// again.
func TestBrowserDriveKeysGoToThePage(t *testing.T) {
	app, a, srv := browserDriveWindow(t, "owner", nil)
	browserDriveTake(t, app)
	app.PressAt("id:browser-screen", core.Point{X: 1, Y: 1}) // the focus ring: no click
	app.WaitUntil(wait, func() bool { return a.browser.drive.focused.GetUntracked() })
	activity := a.ui.activityOpen.GetUntracked()
	app.Key("mod+j")  // Activity
	app.Key("mod+1")  // the Inbox
	app.Key("alt+y")  // Allow the waiting call
	app.Key("escape") // Stop the run
	app.Key("enter")  // the page's own
	app.Key("shift+tab")
	app.Type("id:browser-keys", "Hi!")
	in := browserDriveWaitInputs(t, app, srv, 9)
	if a.current != 2 || a.ui.activityOpen.GetUntracked() != activity {
		t.Fatal("a window shortcut ran while the page had the keys")
	}
	var keys []string
	var text strings.Builder
	for _, ev := range in {
		switch ev.Type {
		case "key":
			keys = append(keys, ev.Key+"/"+string(rune('0'+ev.Modifiers)))
		case "text":
			text.WriteString(ev.Text)
		default:
			t.Errorf("unexpected event %+v", ev)
		}
	}
	mod := "2" // Control
	if core.Untracked(a.ui.cx, a.ui.cx.Env().AppleKeys) {
		mod = "4" // Command
	}
	wantKeys := []string{"j/" + mod, "1/" + mod, "y/1", "Escape/0", "Enter/0", "Tab/8"}
	if strings.Join(keys, " ") != strings.Join(wantKeys, " ") || text.String() != "Hi!" {
		t.Fatalf("keys %v and text %q, want %v and \"Hi!\"", keys, text.String(), wantKeys)
	}
	// The focus leaves the page: Activity's key is the window's again.
	app.Focus("id:browser-address")
	app.Key("mod+j")
	if a.ui.activityOpen.GetUntracked() == activity {
		t.Fatal("the window's keys stayed with the page after the focus left")
	}
}

// TestBrowserDriveAddressAndButtons navigates from the address bar and
// goes back with Back.
func TestBrowserDriveAddressAndButtons(t *testing.T) {
	app, _, srv := browserDriveWindow(t, "owner", nil)
	browserDriveTake(t, app)
	if got := app.Find("id:browser-address").Text; got != "localhost:5173" {
		t.Errorf("the address bar shows %q", got)
	}
	app.Clear("id:browser-address")
	app.Type("id:browser-address", "example.org\n")
	app.Press("id:browser-watch >> role:button Back")
	app.WaitUntil(wait, func() bool { p, _ := srv.sent(); return len(p) >= 2 })
	posts, _ := srv.sent()
	if strings.Join(posts, " ") != "navigate back" {
		t.Fatalf("posts %v", posts)
	}
	srv.mu.Lock()
	body := srv.bodies["navigate"]
	srv.mu.Unlock()
	if body != `{"url":"example.org"}` {
		t.Fatalf("navigate body %s", body)
	}
	if app.Enabled("id:browser-watch >> role:button Forward") {
		t.Error("Forward is enabled with nothing to go forward to")
	}
}

// TestBrowserDriveReleaseAndLeaving ends control on Release control and
// on leaving the session; within the session, taking it again asks
// nothing.
func TestBrowserDriveReleaseAndLeaving(t *testing.T) {
	app, a, srv := browserDriveWindow(t, "owner", nil)
	browserDriveTake(t, app)
	app.Press("id:browser-watch >> role:button Release control")
	app.Settle()
	if app.Exists("id:browser-screen") || a.browser.drive != nil {
		t.Fatal("Release control kept the page")
	}
	inspectorHas(t, app, "id:browser-watch", "Read-only")
	inspectorDo(app, a, func() { a.sendBrowser(pocket.BrowserInput{Type: "text", Text: "x"}) })
	app.Press("id:browser-watch >> role:button Take control")
	app.Find("id:browser-screen")
	if app.Exists("text:Take control of Pi's browser?") {
		t.Fatal("taking control again asked again")
	}
	inspectorDo(app, a, func() { a.open(3) })
	if a.browser != nil {
		t.Fatal("leaving the session kept the watch")
	}
	inspectorDo(app, a, func() { a.open(2) })
	if app.Exists("id:browser-screen") {
		t.Fatal("coming back drives the page by itself")
	}
	if _, in := srv.sent(); len(in) != 0 {
		t.Fatalf("input went without control: %+v", in)
	}
}

// TestBrowserDriveViewerGating offers no control to a viewer, nor to
// someone who is not the driver while take turns is on.
func TestBrowserDriveViewerGating(t *testing.T) {
	app, a, srv := browserDriveWindow(t, "viewer", nil)
	inspectorHas(t, app, "id:browser-watch", "You can watch; people who can steer use the page.")
	if app.Exists("id:browser-watch >> role:button Take control") {
		t.Fatal("a viewer may take control")
	}
	inspectorDo(app, a, func() {
		a.takeBrowserControl()
		a.startBrowserDrive(a.browser) // as if granted before
	})
	if app.Exists("id:browser-screen") || app.Exists("text:Take control of Pi's browser?") {
		t.Fatal("a viewer drives the page")
	}
	inspectorDo(app, a, func() { a.sendBrowser(pocket.BrowserInput{Type: "text", Text: "x"}) })
	if posts, _ := srv.sent(); len(posts) != 0 {
		t.Fatalf("a viewer posted %v", posts)
	}

	app, a, _ = browserDriveWindow(t, "member", func(a *App) {
		a.hello.Server.Collab = 2
		a.hello.User.ID = "u2"
	})
	inspectorDo(app, a, func() { a.view.Turns = pocket.Turns{On: true, Driver: "u1"} })
	inspectorHas(t, app, "id:browser-watch", "Take turns is on: the driver uses the page.")
	if app.Exists("id:browser-watch >> role:button Take control") {
		t.Fatal("someone not driving may take control")
	}
}

// TestBrowserDriveConsoleFold reads the console and the servers when the
// fold opens, of the watch shown after Try again too; a server opens in
// the page only while in control.
func TestBrowserDriveConsoleFold(t *testing.T) {
	app, a, srv := browserDriveWindow(t, "owner", nil)
	inspectorHas(t, app, "id:browser-watch", "Console and servers · 1 error")
	inspectorDo(app, a, a.startBrowserWatch) // as Try again does
	inspectorWait(t, app, func() bool { return a.browser.image.Pixels != nil && !a.browser.loading })
	if a.browser.fold != nil {
		t.Fatal("the fold read the console by itself")
	}
	app.Press("id:browser-fold >> role:button")
	inspectorWait(t, app, func() bool { return a.browser.fold != nil && a.browser.fold.read && !a.browser.fold.loading })
	app.Settle()
	inspectorHas(t, app, "id:browser-fold", "2 lines", "vite connected  /@vite/client:1", "TypeError: chart is undefined", "→ localhost:5173", "localhost:5173", "Running on the server's machine")
	if app.Exists("id:browser-fold >> role:button Open") || app.Exists("id:browser-fold >> role:button Clear") {
		t.Fatal("a read-only watch offers to open a server or clear the console")
	}
	browserDriveTake(t, app)
	app.Press("id:browser-fold >> role:button Open")
	app.WaitUntil(wait, func() bool { p, _ := srv.sent(); return len(p) >= 1 })
	srv.mu.Lock()
	body := srv.bodies["navigate"]
	srv.mu.Unlock()
	if body != `{"url":"http://localhost:5173/"}` {
		t.Fatalf("navigate body %q", body)
	}
}

// TestPicturesBrowserDrive names a picture of the browser watch in
// control, with its console open, when the suite keeps pictures.
func TestPicturesBrowserDrive(t *testing.T) {
	if snapshotDir() == "" {
		t.Skip("POCKET_SNAPSHOT_DIR names no folder for pictures")
	}
	app, a, _ := browserDriveWindow(t, "owner", nil)
	app.Press("id:browser-fold >> role:button")
	inspectorWait(t, app, func() bool { return a.browser.fold != nil && a.browser.fold.read && !a.browser.fold.loading })
	browserDriveTake(t, app)
	app.PressAt("id:browser-screen", core.Point{X: 1, Y: 1})
	app.ScrollIntoView("id:browser-screen")
	app.Settle()
	app.Screenshot("browser-drive")
	app.ScrollIntoView("id:browser-fold")
	app.Settle()
	app.Screenshot("browser-console")
}
