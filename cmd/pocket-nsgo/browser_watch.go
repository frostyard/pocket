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
	// frameW and frameH are the page's CSS size as the last frame shows
	// it, where input points.
	frameW, frameH int
	// drive is the hold on the page while someone drives it, nil while
	// the watch is read-only; fold the console and servers under it.
	drive *browserDrive
	fold  *browserFold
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
// next frame: a frame a second (four a second for a while after an input
// event), the closed browser every 5 seconds. A failure stops the watch
// until Try again.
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
		if state == nil {
			return
		}
		a.showBrowserState(s, state)
		if !state.Open || frame.Closed {
			s.image = core.ImageSource{}
			s.seq = 0
			s.frameW, s.frameH = 0, 0
		}
		if len(frame.Data) > 0 {
			img.Version = uint64(frame.Seq)
			s.image = img
			s.seq = frame.Seq
			s.frameW, s.frameH = frame.Width, frame.Height
		}
		a.after(a.browserFrameDelay(s), func() {
			if a.browser == s && a.current == s.session {
				a.pollBrowser()
			}
		})
	})
}

// browserFrameHeight is the height the browser's frame is shown in while
// it is watched.
const browserFrameHeight core.Points = 180

// browserWatchPane shows what the agent's browser shows: its page's title
// and address and its frames, on servers with the pocket-browser
// extension. It is read-only until someone who may steer takes control
// (browser_drive.go); the console and the dev servers fold under it.
func (a *App) browserWatchPane(cx *core.Scope) core.Node {
	type shape struct{ Shown, Watching, Drive bool }
	return derive(a, cx, func() shape {
		if a.current == 0 || a.hello == nil || !slices.Contains(a.hello.Server.Extensions, "pocket-browser") {
			return shape{}
		}
		s := a.browser
		if s == nil || s.session != a.current {
			return shape{Shown: true}
		}
		return shape{Shown: true, Watching: true, Drive: a.browserDriver() != nil}
	}, func(cx *core.Scope, sh shape) core.Node {
		if !sh.Shown {
			return nil
		}
		if !sh.Watching {
			return workspaceui.InspectorGroup("Browser", button("Watch browser", a.on(a.startBrowserWatch)))
		}
		children := []core.Node{a.browserWatchHead(cx), a.browserWatchStatus(cx)}
		if sh.Drive {
			children = append(children, a.browserDriveBar(cx))
		}
		children = append(children, core.Show{When: follow(a, func() bool { return a.browser != nil && a.browser.image.Pixels != nil }),
			Then: func(cx *core.Scope) core.Node { return a.browserFrame(cx, sh.Drive) }})
		if sh.Drive {
			children = append(children, muted(cx, browserKeysHint()))
		}
		children = append(children, a.browserFoldView(cx))
		return core.View{TestID: "browser-watch", Children: []core.Node{workspaceui.InspectorGroup("Browser", children...)}}
	})
}

// browserWatchHead says whether the watch is read-only or in control,
// with the ways to take and release control and to stop watching.
func (a *App) browserWatchHead(cx *core.Scope) core.Node {
	type head struct {
		Loading, Active, Drive, MaySteer, Turns bool
	}
	return derive(a, cx, func() head {
		s := a.browser
		if s == nil {
			return head{}
		}
		return head{Loading: s.loading, Active: s.active, Drive: a.browserDriver() != nil, MaySteer: a.canSteer(), Turns: a.queueBlocked()}
	}, func(cx *core.Scope, h head) core.Node {
		state := "Read-only"
		if h.Drive {
			state = "In control"
		}
		r := []core.Node{muted(cx, state)}
		if h.Loading {
			r = append(r, ui.Spinner{Size: markSize, Label: "Reading the browser"})
		}
		r = append(r, ui.Spacer{})
		switch {
		case h.Drive:
			r = append(r, ui.Button{Text: "Release control", Icon: lucide.Hand, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: a.on(a.releaseBrowserControl)})
		case h.MaySteer && !h.Turns:
			r = append(r, ui.Button{Text: "Take control", Icon: lucide.MousePointerClick, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: a.on(a.takeBrowserControl)})
		}
		r = append(r, ui.Button{Text: "Stop watching", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: a.on(a.stopBrowserWatch)})
		if !h.Active {
			r = append(r, ui.Button{Text: "Try again", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: a.on(a.startBrowserWatch)})
		}
		children := []core.Node{wrapRow(r...)}
		switch {
		case !h.MaySteer:
			children = append(children, muted(cx, "You can watch; people who can steer use the page."))
		case h.Turns:
			children = append(children, muted(cx, "Take turns is on: the driver uses the page."))
		}
		return column(children...)
	})
}

// browserWatchStatus is the page's title, address and problems.
func (a *App) browserWatchStatus(cx *core.Scope) core.Node {
	type status struct {
		Err                       string
		HasState, Available, Open bool
		Title, URL, Problem       string
		Drive                     bool
	}
	return derive(a, cx, func() status {
		s := a.browser
		if s == nil {
			return status{}
		}
		w := status{Err: s.err, Drive: a.browserDriver() != nil}
		if st := s.state; st != nil {
			w.HasState, w.Available, w.Open = true, st.Available, st.Open
			w.Title, w.URL, w.Problem = st.Title, st.URL, st.Problem
		}
		return w
	}, func(cx *core.Scope, w status) core.Node {
		var children []core.Node
		if w.Err != "" {
			children = append(children, workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: w.Err})
		}
		if w.HasState {
			if w.Title != "" {
				children = append(children, strong(w.Title))
			}
			if w.URL != "" && !w.Drive {
				children = append(children, ui.Tooltip{Text: w.URL, Trigger: core.Text{Content: w.URL, MaxLines: 2, Style: ui.TypeCaption, Selectable: core.SelectableOn}})
			}
			if w.Problem != "" {
				b := workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: w.Problem}
				if w.Drive && w.Open {
					b.Action, b.OnAction = "Reload", a.on(func() { a.browserAct("Reloading the page", (*pocket.Client).BrowserReload) })
				}
				children = append(children, b)
			}
			switch {
			case !w.Available:
				children = append(children, muted(cx, "No browser is available on the server."))
			case !w.Open && w.Drive:
				children = append(children, muted(cx, "Nothing is open yet. Type an address, or open the browser at its last page."),
					ui.Button{Text: "Open the browser", Icon: lucide.Globe, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: a.on(a.openBrowserPage)})
			case !w.Open:
				children = append(children, muted(cx, "The agent has no browser page open."))
			}
		}
		if len(children) == 0 {
			return nil
		}
		return column(children...)
	})
}

// browserFrame is the page's last frame: a picture while watched, the
// page to use while driven.
func (a *App) browserFrame(cx *core.Scope, drive bool) core.Node {
	img := core.Image{TestID: "browser-frame", Label: "The agent's browser page", ResizeMode: core.Contain, FadeDuration: time.Nanosecond,
		SourceFunc: follow(a, func() core.ImageSource {
			if a.browser == nil {
				return core.ImageSource{}
			}
			return a.browser.image
		}),
		Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)}}
	if drive && a.browserDriver() != nil {
		return a.browserScreen(cx, img)
	}
	return core.View{Style: core.Style{Width: core.Pct(100), Height: core.Pt(browserFrameHeight)}, Children: []core.Node{img}}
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
