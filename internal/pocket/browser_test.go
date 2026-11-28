package pocket

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type browserTransport func(*http.Request) (*http.Response, error)

func (f browserTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBrowserFrameProtocol(t *testing.T) {
	for _, status := range []int{200, 204, 401, 404} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			c, _ := NewClient("https://example.org", "test")
			c.HTTP = &http.Client{Transport: browserTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != "GET" || r.URL.Path != "/api/c/7/browser/frame" || r.URL.Query().Get("after") != "12" || r.Header.Get("X-Pocket") != "1" || r.Header.Get("Authorization") != "Bearer test" || r.Header.Get("Cookie") != "" {
					t.Errorf("wrong request: %s %s %v", r.Method, r.URL, r.Header)
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"image/jpeg"}, "X-Seq": {"13"}, "X-Closed": {"1"}}, Body: io.NopCloser(strings.NewReader("frame")), Request: r}, nil
			})}
			frame, err := c.BrowserFrame(context.Background(), 7, 12)
			switch status {
			case 200:
				if err != nil || string(frame.Data) != "frame" || frame.Seq != 13 {
					t.Fatalf("frame %+v %v", frame, err)
				}
			case 204:
				if err != nil || !frame.Closed || len(frame.Data) != 0 {
					t.Fatalf("idle %+v %v", frame, err)
				}
			case 401:
				if !errors.Is(err, ErrSignedOut) {
					t.Fatalf("auth %v", err)
				}
			default:
				var api *APIError
				if !errors.As(err, &api) || api.Status != 404 {
					t.Fatalf("error %v", err)
				}
			}
		})
	}
}

func TestBrowserFrameIdleAndWrongType(t *testing.T) {
	for _, status := range []int{204, 200} {
		c, _ := NewClient("https://example.org", "test")
		c.HTTP = &http.Client{Transport: browserTransport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader("page")), Request: r}, nil
		})}
		frame, err := c.BrowserFrame(context.Background(), 7, 0)
		if status == 204 && (err != nil || frame.Closed || len(frame.Data) != 0) {
			t.Fatalf("idle: %+v %v", frame, err)
		}
		if status == 200 && err == nil {
			t.Fatal("accepted HTML as a frame")
		}
	}
}

// TestBrowserDriveRoutesSpeakTheServersProtocol checks the routes that
// drive the page against pocket-browser's browser-routes.ts: the verb,
// the path, the body and what the client reads back.
func TestBrowserDriveRoutesSpeakTheServersProtocol(t *testing.T) {
	state := `{"available":true,"open":true,"url":"http://localhost:5173/","title":"Example","loading":false,"viewport":{"width":1280,"height":800,"scale":1,"mobile":false},"preset":"desktop","canGoBack":true,"canGoForward":false,"errors":2,"logs":9}`
	ctx := context.Background()
	routes := []ownerRoute{
		{"POST", "/api/c/7/browser/input", `{"events":[{"type":"click","x":640,"y":12},{"type":"wheel","x":10,"y":20,"dy":120},{"type":"key","key":"Enter","modifiers":2},{"type":"text","text":"héllo"},{"type":"mouse","action":"down","x":1,"y":2,"count":2}]}`, `{"ok":true}`,
			func(c *Client) (any, error) {
				return nil, c.SendBrowserInput(ctx, 7, []BrowserInput{
					{Type: "click", X: 640, Y: 12},
					{Type: "wheel", X: 10, Y: 20, DY: 120},
					{Type: "key", Key: "Enter", Modifiers: 2},
					{Type: "text", Text: "héllo"},
					{Type: "mouse", Action: "down", X: 1, Y: 2, Count: 2},
				})
			}, nil},
		{"POST", "/api/c/7/browser/navigate", `{"url":"localhost:5173"}`, `{"available":true,"open":true,"url":"http://localhost:5173/","error":"net::ERR_CONNECTION_REFUSED"}`,
			func(c *Client) (any, error) {
				n, err := c.BrowserNavigate(ctx, 7, "localhost:5173")
				return n.URL + " " + n.Error, err
			}, "http://localhost:5173/ net::ERR_CONNECTION_REFUSED"},
		{"POST", "/api/c/7/browser/back", `{}`, state,
			func(c *Client) (any, error) { s, err := c.BrowserBack(ctx, 7); return s.CanGoBack, err }, true},
		{"POST", "/api/c/7/browser/forward", `{}`, state,
			func(c *Client) (any, error) { s, err := c.BrowserForward(ctx, 7); return s.Preset, err }, "desktop"},
		{"POST", "/api/c/7/browser/reload", `{}`, state,
			func(c *Client) (any, error) { s, err := c.BrowserReload(ctx, 7); return s.Viewport, err }, ViewportDesktop},
		{"POST", "/api/c/7/browser/stop", `{}`, state,
			func(c *Client) (any, error) { s, err := c.BrowserStop(ctx, 7); return s.Errors, err }, 2},
		{"POST", "/api/c/7/browser/clear", `{}`, state,
			func(c *Client) (any, error) { s, err := c.BrowserClear(ctx, 7); return s.Logs, err }, 9},
		{"POST", "/api/c/7/browser/viewport", `{"viewport":{"width":390,"height":844,"scale":2,"mobile":true}}`, state,
			func(c *Client) (any, error) { _, err := c.BrowserViewport(ctx, 7, ViewportMobile); return nil, err }, nil},
		{"POST", "/api/c/7/browser/open", `{}`, state,
			func(c *Client) (any, error) { s, err := c.BrowserOpen(ctx, 7, nil); return s.Open, err }, true},
		{"POST", "/api/c/7/browser/open", `{"viewport":{"width":1280,"height":800,"scale":1}}`, state,
			func(c *Client) (any, error) { s, err := c.BrowserOpen(ctx, 7, &ViewportDesktop); return s.Open, err }, true},
		{"GET", "/api/c/7/browser/console", "", `{"entries":[{"seq":3,"at":1700,"level":"error","text":"boom","source":"http://localhost:5173/app.js:4"}]}`,
			func(c *Client) (any, error) {
				e, err := c.BrowserConsole(ctx, 7)
				return e[0], err
			}, BrowserLog{Seq: 3, At: 1700, Level: "error", Text: "boom", Source: "http://localhost:5173/app.js:4"}},
		{"GET", "/api/c/7/browser/servers", "", `{"servers":[{"port":5173,"url":"http://localhost:5173/","title":"Vite"}]}`,
			func(c *Client) (any, error) {
				s, err := c.BrowserServers(ctx, 7)
				return s[0], err
			}, BrowserServer{Port: 5173, URL: "http://localhost:5173/", Title: "Vite"}},
	}
	for _, r := range routes {
		t.Run(r.method+" "+r.path, func(t *testing.T) {
			c, _ := NewClient("https://example.org", "test")
			c.HTTP = &http.Client{Transport: browserTransport(func(req *http.Request) (*http.Response, error) {
				if req.Method != r.method || req.URL.Path != r.path {
					t.Errorf("request %s %s, want %s %s", req.Method, req.URL.Path, r.method, r.path)
				}
				if req.Header.Get("Authorization") != "Bearer test" || req.Header.Get("X-Pocket") != "1" || req.Header.Get("Cookie") != "" {
					t.Errorf("headers %v", req.Header)
				}
				if r.body != "" {
					data, _ := io.ReadAll(req.Body)
					var got, want any
					if err := json.Unmarshal(data, &got); err != nil {
						t.Fatalf("body %s: %v", data, err)
					}
					_ = json.Unmarshal([]byte(r.body), &want)
					if g, _ := json.Marshal(got); string(g) != mustJSON(want) {
						t.Errorf("body %s, want %s", g, mustJSON(want))
					}
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(r.answer)), Header: make(http.Header)}, nil
			})}
			got, err := r.call(c)
			if err != nil {
				t.Fatal(err)
			}
			if r.want != nil && got != r.want {
				t.Errorf("got %#v, want %#v", got, r.want)
			}
		})
	}
}

// TestBrowserInputCapsAndRefusals keeps a request within the server's 200
// events, and reads a page that is not open (409) as the server's words.
func TestBrowserInputCapsAndRefusals(t *testing.T) {
	c, _ := NewClient("https://example.org", "test")
	var sent int
	c.HTTP = &http.Client{Transport: browserTransport(func(req *http.Request) (*http.Response, error) {
		var body struct {
			Events []BrowserInput `json:"events"`
		}
		_ = json.NewDecoder(req.Body).Decode(&body)
		sent = len(body.Events)
		return &http.Response{StatusCode: 409, Body: io.NopCloser(strings.NewReader(`{"error":"Nothing is open in the browser."}`)), Header: make(http.Header)}, nil
	})}
	err := c.SendBrowserInput(context.Background(), 7, make([]BrowserInput, 250))
	var api *APIError
	if !errors.As(err, &api) || api.Status != 409 || api.Message != "Nothing is open in the browser." {
		t.Fatalf("refusal %v", err)
	}
	if sent != BrowserMaxInputs {
		t.Fatalf("sent %d events", sent)
	}
}

// TestBrowserFrameSize reads the page's CSS size from the frame's headers.
func TestBrowserFrameSize(t *testing.T) {
	c, _ := NewClient("https://example.org", "test")
	c.HTTP = &http.Client{Transport: browserTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/jpeg"}, "X-Seq": {"4"}, "X-Width": {"390"}, "X-Height": {"844"}}, Body: io.NopCloser(strings.NewReader("frame")), Request: r}, nil
	})}
	frame, err := c.BrowserFrame(context.Background(), 7, 0)
	if err != nil || frame.Width != 390 || frame.Height != 844 {
		t.Fatalf("frame %+v %v", frame, err)
	}
}
