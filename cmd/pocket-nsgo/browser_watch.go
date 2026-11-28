package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"slices"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

type browserWatch struct {
	session int
	ctx     context.Context
	cancel  context.CancelFunc
	state   *pocket.BrowserState
	// image is the last frame, decoded into pixels NSGo shows as they are.
	image           core.ImageSource
	seq             int
	loading, active bool
	err             string
}

func (a *App) stopBrowserWatch() {
	if a.browser != nil && a.browser.cancel != nil {
		a.browser.cancel()
	}
	a.browser = nil
}

func (a *App) startBrowserWatch() {
	a.stopBrowserWatch()
	if a.current == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.browser = &browserWatch{session: a.current, ctx: ctx, cancel: cancel, active: true}
	a.pollBrowser()
}

// pollBrowser reads the browser's state and, while a page is open, its
// next frame: a frame a second, the closed browser every 5 seconds. A
// failure stops the watch until Try again.
func (a *App) pollBrowser() {
	s := a.browser
	if s == nil || !s.active || s.loading || a.current != s.session {
		return
	}
	s.loading = true
	var state *pocket.BrowserState
	var frame pocket.BrowserFrame
	var img core.ImageSource
	a.requestWithin(35*time.Second, "Watching the browser", func(ctx context.Context, c *pocket.Client) error {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(s.ctx, cancel)
		defer stop()
		var err error
		state, err = c.Browser(ctx, s.session)
		if err == nil && state.Open {
			frame, err = c.BrowserFrame(ctx, s.session, s.seq)
		}
		if err == nil && len(frame.Data) > 0 {
			img, err = decodeBrowserFrame(frame.Data)
		}
		if s.ctx.Err() != nil {
			return nil
		}
		return err
	}, func(err error) {
		if a.browser != s || a.current != s.session {
			return
		}
		s.loading = false
		if err != nil {
			s.err = err.Error()
			s.active = false
			return
		}
		s.state = state
		if state == nil {
			return
		}
		if !state.Open || frame.Closed {
			s.image = core.ImageSource{}
			s.seq = 0
		}
		if len(frame.Data) > 0 {
			img.Version = uint64(frame.Seq)
			s.image = img
			s.seq = frame.Seq
		}
		delay := time.Second
		if !state.Open {
			delay = 5 * time.Second
		}
		a.after(delay, func() {
			if a.browser == s && a.current == s.session {
				a.pollBrowser()
			}
		})
	})
}

// browserFrameHeight is the height the browser's frame is shown in.
const browserFrameHeight core.Points = 180

// browserWatchPane shows, read-only, what the agent's browser shows: its
// page's title and address and its frames, on servers with the
// pocket-browser extension.
func (a *App) browserWatchPane(cx *core.Scope) core.Node {
	type watch struct {
		Shown, Watching, Loading, Active bool
		Err                              string
		HasState, Available, Open        bool
		Title, URL, Problem              string
		Frame                            bool
	}
	return derive(a, cx, func() watch {
		if a.current == 0 || a.hello == nil || !slices.Contains(a.hello.Server.Extensions, "pocket-browser") {
			return watch{}
		}
		s := a.browser
		if s == nil || s.session != a.current {
			return watch{Shown: true}
		}
		w := watch{Shown: true, Watching: true, Loading: s.loading, Active: s.active, Err: s.err, Frame: s.image.Pixels != nil}
		if st := s.state; st != nil {
			w.HasState, w.Available, w.Open = true, st.Available, st.Open
			w.Title, w.URL, w.Problem = st.Title, st.URL, st.Problem
		}
		return w
	}, func(cx *core.Scope, w watch) core.Node {
		if !w.Shown {
			return nil
		}
		if !w.Watching {
			return workspaceui.InspectorGroup("Browser", button("Watch browser", a.on(a.startBrowserWatch)))
		}
		head := []core.Node{muted(cx, "Read-only")}
		if w.Loading {
			head = append(head, ui.Spinner{Size: markSize, Label: "Reading the browser"})
		}
		head = append(head, ui.Spacer{}, ui.Button{Text: "Stop watching", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: a.on(a.stopBrowserWatch)})
		if !w.Active {
			head = append(head, ui.Button{Text: "Try again", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: a.on(a.startBrowserWatch)})
		}
		children := []core.Node{wrapRow(head...)}
		if w.Err != "" {
			children = append(children, workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: w.Err})
		}
		if w.HasState {
			if w.Title != "" {
				children = append(children, strong(w.Title))
			}
			if w.URL != "" {
				children = append(children, ui.Tooltip{Text: w.URL, Trigger: core.Text{Content: w.URL, MaxLines: 2, Style: ui.TypeCaption, Selectable: core.SelectableOn}})
			}
			if w.Problem != "" {
				children = append(children, workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: w.Problem})
			}
			if !w.Available {
				children = append(children, muted(cx, "No browser is available on the server."))
			} else if !w.Open {
				children = append(children, muted(cx, "The agent has no browser page open."))
			}
		}
		if w.Frame {
			children = append(children, core.Image{TestID: "browser-frame", Label: "The agent's browser page", ResizeMode: core.ScaleDown, FadeDuration: time.Nanosecond,
				SourceFunc: follow(a, func() core.ImageSource {
					if a.browser == nil {
						return core.ImageSource{}
					}
					return a.browser.image
				}),
				Style: core.Style{Width: core.Pct(100), Height: core.Pt(browserFrameHeight)}})
		}
		return core.View{TestID: "browser-watch", Children: []core.Node{workspaceui.InspectorGroup("Browser", children...)}}
	})
}

// decodeBrowserFrame decodes a frame away from the UI thread, after
// bounding the decoded pixel allocation, into pixels NSGo shows as they
// are.
func decodeBrowserFrame(data []byte) (core.ImageSource, error) {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return core.ImageSource{}, fmt.Errorf("browser JPEG: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 16_000_000 {
		return core.ImageSource{}, fmt.Errorf("browser frame exceeds 16 million pixels")
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return core.ImageSource{}, fmt.Errorf("browser JPEG: %w", err)
	}
	return core.ImageSource{Pixels: toRGBA(img)}, nil
}

// toRGBA is img as the premultiplied pixels NSGo shows.
func toRGBA(img image.Image) *image.RGBA {
	if rgba, ok := img.(*image.RGBA); ok {
		return rgba
	}
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	return rgba
}
