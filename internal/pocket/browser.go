package pocket

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
)

// BrowserState is a session's page in the server's browser
// (pocket-browser's GET /api/c/:id/browser).
type BrowserState struct {
	Available bool   `json:"available"`
	Open      bool   `json:"open"`
	URL       string `json:"url"`
	Title     string `json:"title"`
	Loading   bool   `json:"loading"`
	Problem   string `json:"problem"`
	// Viewport is the page's size in CSS pixels; Preset names it when it
	// is one of the server's presets (mobile, tablet, desktop).
	Viewport     Viewport `json:"viewport"`
	Preset       string   `json:"preset"`
	CanGoBack    bool     `json:"canGoBack"`
	CanGoForward bool     `json:"canGoForward"`
	// Errors counts console errors since the page last loaded; Logs is the
	// newest console line's number, to know when to read them again.
	Errors int `json:"errors"`
	Logs   int `json:"logs"`
}

// Viewport is a page's size in CSS pixels, its device pixel ratio, and
// whether it acts as a phone or tablet.
type Viewport struct {
	Width  int     `json:"width"`
	Height int     `json:"height"`
	Scale  float64 `json:"scale,omitempty"`
	Mobile bool    `json:"mobile,omitempty"`
}

// The server's viewport presets (src/server/browser/viewport.ts).
var (
	ViewportDesktop = Viewport{Width: 1280, Height: 800, Scale: 1}
	ViewportTablet  = Viewport{Width: 820, Height: 1180, Scale: 2, Mobile: true}
	ViewportMobile  = Viewport{Width: 390, Height: 844, Scale: 2, Mobile: true}
)

func (c *Client) Browser(ctx context.Context, id int) (*BrowserState, error) {
	var out BrowserState
	err := c.Get(ctx, conv(id, "browser"), &out)
	return &out, err
}

// BrowserFrame is one JPEG of the page. Width and Height are the page's
// size in CSS pixels as the frame shows it (X-Width, X-Height), where
// input events point; 0 when the server left them out.
type BrowserFrame struct {
	Data          []byte
	Seq           int
	Width, Height int
	Closed        bool
}

// BrowserFrame waits for a JPEG newer than after. 204 is a normal idle or
// closed browser; it is not an image decode failure.
func (c *Client) BrowserFrame(ctx context.Context, id, after int) (BrowserFrame, error) {
	var out BrowserFrame
	req, err := c.request(ctx, http.MethodGet, conv(id, "browser/frame")+"?after="+strconv.Itoa(after), nil)
	if err != nil {
		return out, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return out, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return out, ErrSignedOut
	}
	if resp.StatusCode == http.StatusNoContent {
		out.Closed = resp.Header.Get("X-Closed") == "1"
		return out, nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (8<<20)+1))
	if err != nil {
		return out, err
	}
	if resp.StatusCode != http.StatusOK {
		var problem struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &problem)
		return out, &APIError{Status: resp.StatusCode, Message: problem.Error}
	}
	typ, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if typ != "image/jpeg" {
		return out, fmt.Errorf("browser frame is not a JPEG")
	}
	if len(data) > 8<<20 {
		return out, fmt.Errorf("browser frame exceeds 8 MB")
	}
	out.Data = data
	out.Seq, _ = strconv.Atoi(resp.Header.Get("X-Seq"))
	out.Width, _ = strconv.Atoi(resp.Header.Get("X-Width"))
	out.Height, _ = strconv.Atoi(resp.Header.Get("X-Height"))
	return out, nil
}

// BrowserInput is one input event for the page, at CSS pixels of its
// viewport: "click" (X, Y, Button, Count), "mouse" (Action "down", "up"
// or "move", X, Y, Count, Pressed), "wheel" (X, Y, DX, DY), "key" (Key as
// the DOM names it, Modifiers: Alt 1, Control 2, Meta 4, Shift 8) or
// "text" (Text).
type BrowserInput struct {
	Type      string  `json:"type"`
	Action    string  `json:"action,omitempty"`
	X         int     `json:"x,omitempty"`
	Y         int     `json:"y,omitempty"`
	Button    string  `json:"button,omitempty"`
	Count     int     `json:"count,omitempty"`
	Pressed   bool    `json:"pressed,omitempty"`
	DX        float64 `json:"dx,omitempty"`
	DY        float64 `json:"dy,omitempty"`
	Key       string  `json:"key,omitempty"`
	Modifiers int     `json:"modifiers,omitempty"`
	Text      string  `json:"text,omitempty"`
}

// BrowserMaxInputs is how many events the server takes in one request.
const BrowserMaxInputs = 200

// SendBrowserInput sends input events to the page, in order: the server
// drops those past BrowserMaxInputs, and so does the client. It takes
// what steering takes; a page that is not open is a 409.
func (c *Client) SendBrowserInput(ctx context.Context, id int, events []BrowserInput) error {
	if len(events) > BrowserMaxInputs {
		events = events[:BrowserMaxInputs]
	}
	return c.Post(ctx, conv(id, "browser/input"), map[string]any{"events": events}, nil)
}

// BrowserNavigation is the state after an address was opened, and why it
// did not load (net::ERR_CONNECTION_REFUSED), if it did not.
type BrowserNavigation struct {
	BrowserState
	Error string `json:"error"`
}

// BrowserNavigate opens an address in the page, opening the browser if
// it is closed. The server reads "localhost:5173" and "example.org" as
// addresses, and the owner's file paths as files.
func (c *Client) BrowserNavigate(ctx context.Context, id int, url string) (*BrowserNavigation, error) {
	var out BrowserNavigation
	err := c.Post(ctx, conv(id, "browser/navigate"), map[string]string{"url": url}, &out)
	return &out, err
}

// BrowserOpen opens the browser at its last address, at viewport when
// given.
func (c *Client) BrowserOpen(ctx context.Context, id int, viewport *Viewport) (*BrowserState, error) {
	body := map[string]any{}
	if viewport != nil {
		body["viewport"] = viewport
	}
	return c.browserAction(ctx, id, "open", body)
}

// BrowserBack goes back in the page's history.
func (c *Client) BrowserBack(ctx context.Context, id int) (*BrowserState, error) {
	return c.browserAction(ctx, id, "back", map[string]any{})
}

// BrowserForward goes forward in the page's history.
func (c *Client) BrowserForward(ctx context.Context, id int) (*BrowserState, error) {
	return c.browserAction(ctx, id, "forward", map[string]any{})
}

// BrowserReload loads the page again.
func (c *Client) BrowserReload(ctx context.Context, id int) (*BrowserState, error) {
	return c.browserAction(ctx, id, "reload", map[string]any{})
}

// BrowserStop stops the page loading.
func (c *Client) BrowserStop(ctx context.Context, id int) (*BrowserState, error) {
	return c.browserAction(ctx, id, "stop", map[string]any{})
}

// BrowserClear empties the page's console.
func (c *Client) BrowserClear(ctx context.Context, id int) (*BrowserState, error) {
	return c.browserAction(ctx, id, "clear", map[string]any{})
}

// BrowserViewport sizes the page.
func (c *Client) BrowserViewport(ctx context.Context, id int, viewport Viewport) (*BrowserState, error) {
	return c.browserAction(ctx, id, "viewport", map[string]any{"viewport": viewport})
}

func (c *Client) browserAction(ctx context.Context, id int, action string, body map[string]any) (*BrowserState, error) {
	var out BrowserState
	err := c.Post(ctx, conv(id, "browser/"+action), body, &out)
	return &out, err
}

// BrowserLog is one line of the page's console: Level "log", "info",
// "warning", "error" or "nav" (a page began: Text is its address), and
// Source, where it came from, when known.
type BrowserLog struct {
	Seq    int    `json:"seq"`
	At     Millis `json:"at"`
	Level  string `json:"level"`
	Text   string `json:"text"`
	Source string `json:"source"`
}

// BrowserConsole reads the page's console.
func (c *Client) BrowserConsole(ctx context.Context, id int) ([]BrowserLog, error) {
	var out struct {
		Entries []BrowserLog `json:"entries"`
	}
	err := c.Get(ctx, conv(id, "browser/console"), &out)
	return out.Entries, err
}

// BrowserServer is a web server running on the server's machine.
type BrowserServer struct {
	Port  int    `json:"port"`
	URL   string `json:"url"`
	Title string `json:"title"`
}

// BrowserServers lists the web servers running on the server's machine;
// only the owner gets any.
func (c *Client) BrowserServers(ctx context.Context, id int) ([]BrowserServer, error) {
	var out struct {
		Servers []BrowserServer `json:"servers"`
	}
	err := c.Get(ctx, conv(id, "browser/servers"), &out)
	return out.Servers, err
}
