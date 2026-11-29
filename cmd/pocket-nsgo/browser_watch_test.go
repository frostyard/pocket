package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
)

// browserJPEG is a small frame of one color.
func browserJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 0x80
	}
	img.Set(0, 0, color.RGBA{R: 0x12, G: 0x78, B: 0xa4, A: 0xff})
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestBrowserWatchCancelsFrameAndTimerOnLeaving(t *testing.T) {
	var timers []func()
	entered := make(chan struct{})
	canceled := make(chan struct{})
	var ran func() int
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		ran = countPosts(a)
		a.opts.After = func(_ time.Duration, fn func()) { timers = append(timers, fn) }
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/api/c/7/browser" {
				return reply(r, `{"available":true,"open":true,"title":"Example page"}`), nil
			}
			if r.URL.Path == "/api/c/7/browser/frame" {
				close(entered)
				<-r.Context().Done()
				close(canceled)
				return nil, r.Context().Err()
			}
			return withStatus(r, 404, `{}`), nil
		})}
	})
	inspectorDo(app, a, func() {
		a.current = 7
		a.startBrowserWatch()
	})
	<-entered
	before := ran()
	inspectorDo(app, a, func() { a.open(0) })
	<-canceled
	inspectorWait(t, app, func() bool { return ran() > before })
	if a.browser != nil || len(timers) != 0 {
		t.Fatal("old browser response or timer survived leaving")
	}
}

func TestBrowserWatchIdleRefreshIsReadOnlyAndStops(t *testing.T) {
	var timers []func()
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.opts.After = func(_ time.Duration, fn func()) { timers = append(timers, fn) }
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/api/c/2/browser" && r.Method != "GET" {
				t.Errorf("watch changed the browser: %s %s", r.Method, r.URL)
			}
			if r.URL.Path == "/api/c/2/browser" {
				return reply(r, `{"available":true,"open":false}`), nil
			}
			return withStatus(r, 404, `{}`), nil
		})}
	})
	inspectorDo(app, a, func() {
		a.open(2)
		a.startBrowserWatch()
	})
	inspectorWait(t, app, func() bool { return a.browser.state != nil })
	if len(timers) != 1 {
		t.Fatalf("timers %d", len(timers))
	}
	inspectorDo(app, a, func() {
		a.stopBrowserWatch()
		timers[0]()
	})
	if a.browser != nil {
		t.Fatal("timer restarted watch")
	}
}

// TestBrowserWatchShowsFramesAndTryAgain watches the agent's browser from
// the inspector: Watch browser, the page's title and address and its
// frame; a failure pauses the watch until Try again.
func TestBrowserWatchShowsFramesAndTryAgain(t *testing.T) {
	frame := browserJPEG(t, 40, 24)
	fail := true
	var timers []func()
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.hello.Server.Extensions = []string{"pocket-browser"}
		a.opts.After = func(_ time.Duration, fn func()) { timers = append(timers, fn) }
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/api/c/2/browser":
				if fail {
					return withStatus(r, 503, `{"error":"browser module restarting"}`), nil
				}
				return reply(r, `{"available":true,"open":true,"title":"Example dashboard","url":"https://example.org/dashboard"}`), nil
			case "/api/c/2/browser/frame":
				resp := reply(r, "")
				resp.Header = http.Header{"Content-Type": {"image/jpeg"}, "X-Seq": {"3"}}
				resp.Body = io.NopCloser(bytes.NewReader(frame))
				return resp, nil
			}
			return withStatus(r, 404, `{}`), nil
		})}
	})
	inspectorDo(app, a, func() { a.open(2) })
	app.Press("id:inspector >> role:button Watch browser")
	inspectorWait(t, app, func() bool { return a.browser != nil && !a.browser.loading })
	inspectorHas(t, app, "id:browser-watch", "Read-only", "browser module restarting")
	if len(timers) != 0 {
		t.Fatal("a failed watch kept polling")
	}
	fail = false
	app.Press("id:browser-watch >> role:button Try again")
	inspectorWait(t, app, func() bool { return a.browser != nil && !a.browser.loading && a.browser.state != nil })
	app.Settle()
	inspectorHas(t, app, "id:browser-watch", "Example dashboard", "https://example.org/dashboard")
	if app.Exists("id:browser-watch >> role:button Try again") {
		t.Error("a working watch offers Try again")
	}
	if a.browser.image.Pixels == nil || a.browser.seq != 3 {
		t.Fatalf("no frame kept: seq %d", a.browser.seq)
	}
	if v := app.Find("id:browser-frame"); v.Image.Source.Pixels == nil || v.Image.Source.Pixels.Rect.Dx() != 40 || v.Image.Source.Version != 3 {
		t.Errorf("the frame did not reach the view: %+v", v.Image.Source)
	}
	if len(timers) != 1 {
		t.Fatalf("an open browser polls again in a second: %d timers", len(timers))
	}
	app.Press("id:browser-watch >> role:button Stop watching")
	if a.browser != nil {
		t.Fatal("Stop watching kept the watch")
	}
	app.Find("id:inspector >> role:button Watch browser")
}

// TestBrowserWatchHiddenWithoutTheExtension keeps the section out on a
// server without pocket-browser.
func TestBrowserWatchHiddenWithoutTheExtension(t *testing.T) {
	app, a := startWindow(t, testOptions(t), teamFixture)
	inspectorDo(app, a, func() { a.open(2) })
	if app.Exists("id:inspector >> role:button Watch browser") {
		t.Fatal("a server without pocket-browser offers to watch")
	}
}

func TestBrowserFrameDecodeBounds(t *testing.T) {
	data := browserJPEG(t, 2, 2)
	src, err := decodeBrowserFrame(data)
	if err != nil || src.Pixels == nil || src.Pixels.Rect.Dx() != 2 {
		t.Fatal(err)
	}
	oversized := append([]byte(nil), data...)
	for i := 0; i+9 < len(oversized); i++ {
		if oversized[i] == 0xff && oversized[i+1] == 0xc0 {
			binary.BigEndian.PutUint16(oversized[i+5:], 65535)
			binary.BigEndian.PutUint16(oversized[i+7:], 65535)
			break
		}
	}
	if _, err := decodeBrowserFrame(oversized); err == nil || !strings.Contains(err.Error(), "16 million") {
		t.Fatal("accepted excessive pixel allocation", err)
	}
	if _, err := decodeBrowserFrame([]byte("bad")); err == nil {
		t.Fatal("accepted invalid frame")
	}
}

func TestBrowserWatchSameSessionStaysOpen(t *testing.T) {
	app, a := startWindow(t, testOptions(t), teamFixture)
	var s *browserWatch
	inspectorDo(app, a, func() {
		a.open(2)
		ctx, cancel := context.WithCancel(context.Background())
		s = &browserWatch{session: 2, ctx: ctx, cancel: cancel, active: true, state: &pocket.BrowserState{Available: true}}
		a.browser = s
		a.open(2)
	})
	if a.browser != s {
		t.Fatal("same session stopped watch")
	}
}
