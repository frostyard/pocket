package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// WebPane shows a web page inside the window: an artifact's sandboxed page,
// signed in as the person. The program makes it where the system has a web
// view; without one, artifacts open in the browser.
type WebPane interface {
	// View is the web view's node, to place in the Artifacts pane.
	View(cx *core.Scope) core.Node
	// Show loads url, signed in to server with token.
	Show(url, server, token string) error
	// SignOut deletes every sign-in cookie Show set and loads about:blank.
	// It is safe when nothing is signed in.
	SignOut()
}

// artifacts is the Artifacts place's state.
type artifacts struct {
	list           []pocket.Artifact
	dirty          bool
	refreshPending bool
	loading        bool
	loaded         bool
	err            string
	sel            string
	filter         string
	versions       map[string]int // zero follows the latest version
	// svgs are the SVG artifacts read, by key and version. svgErr keeps a
	// read that failed, by the same key, so that a redraw does not read it
	// again: Try again clears it.
	svgs     map[string]*core.SVG
	fetching map[string]bool
	svgErr   map[string]string
	// shown is the page the web view shows.
	shown string
	// then runs once the list under way is read: what waits for it.
	then []func()
	// filterText is the filter field's text, which filter mirrors.
	filterText *core.Signal[string]
}

// webBinder is a WebPane that opens links with the App: what a person
// clicks in an artifact's page goes to the browser through openURL.
type webBinder interface {
	bindApp(a *App)
}

func artifactKey(x *pocket.Artifact) string {
	return strconv.Itoa(x.Session) + "/" + x.ID
}

// signOutWeb signs the web view out: it deletes the sign-in cookie it set
// and blanks the page, so that no artifact page stays open, or stays signed
// in, after the person signs out or changes server. The next preview shows
// its page again.
func (a *App) signOutWeb() {
	if a.opts.Web != nil {
		a.opts.Web.SignOut()
	}
	a.arts.shown = ""
}

// loadArtifacts reads the artifacts of every session.
func (a *App) loadArtifacts() {
	if a.arts.loading {
		a.arts.dirty = true
		return
	}
	a.arts.loading = true
	var list []pocket.Artifact
	a.request("Reading the artifacts", func(ctx context.Context, c *pocket.Client) error {
		var err error
		list, err = c.Artifacts(ctx)
		return err
	}, func(err error) {
		a.arts.loading, a.arts.loaded = false, true
		defer func() {
			if a.arts.dirty {
				a.arts.dirty = false
				a.loadArtifacts()
			}
			a.scheduleArtifactRefresh()
		}()
		then := a.arts.then
		a.arts.then = nil
		defer func() {
			for _, fn := range then {
				fn()
			}
		}()
		if err != nil {
			a.arts.err = err.Error()
			return
		}
		a.arts.err = ""
		slices.SortStableFunc(list, func(x, y pocket.Artifact) int { return int(y.UpdatedAt - x.UpdatedAt) })
		a.arts.list = list
		if a.arts.sel == "" && len(list) > 0 {
			a.arts.sel = artifactKey(&list[0])
		}
	})
}

// refreshArtifacts reads the artifacts again on the person's ask. A failed
// SVG reads again too: the server may have recovered. The timer and the
// events read the list without clearing those failures, so that a redraw
// never reads an SVG that failed.
func (a *App) refreshArtifacts() {
	// Empty the map, never drop it: a read under way still writes its
	// failure into it.
	clear(a.arts.svgErr)
	a.loadArtifacts()
}

// scheduleArtifactRefresh keeps an open list current without polling hidden pages.
func (a *App) scheduleArtifactRefresh() {
	if a.selected != "x:artifacts" || a.arts.refreshPending || a.link.client == nil {
		return
	}
	client := a.link.client
	a.arts.refreshPending = true
	a.after(time.Minute, func() {
		if a.link.client != client {
			return
		}
		a.arts.refreshPending = false
		if a.selected == "x:artifacts" {
			a.loadArtifacts()
		}
	})
}

// linkClicked is the OnLink of Pocket's Markdown views. A click comes while
// a view is being built, and following the link can change what that build
// still reads: goPlace leaves the session and clears the transcript whose
// list holds the link. So the link is followed after the frame, on the UI
// thread, and only for the sign-in that saw the click.
func (a *App) linkClicked(dest string) {
	client := a.link.client
	a.post(func() {
		if a.link.client == client {
			a.followLink(dest)
		}
	})
}

// followLink follows a link in Markdown Pocket shows: an artifact
// reference opens the artifact, a desk id (desk:T13, desk:T13a) the Inbox or
// In motion, a web or mail address the browser.
func (a *App) followLink(dest string) {
	switch {
	case strings.HasPrefix(dest, "deskfile:"):
		a.openDeskFile(strings.TrimPrefix(dest, "deskfile:"))
	case strings.HasPrefix(dest, "desk:"):
		a.openDeskID(strings.TrimPrefix(dest, "desk:"))
	case strings.HasPrefix(dest, "artifact:"):
		id, hint, _ := strings.Cut(strings.TrimPrefix(dest, "artifact:"), "#")
		var prefer []int
		if n, err := strconv.Atoi(hint); err == nil {
			prefer = append(prefer, n)
		}
		a.openArtifactRef(id, prefer)
	case strings.HasPrefix(dest, "https://"), strings.HasPrefix(dest, "http://"), strings.HasPrefix(dest, "mailto:"):
		a.openURL(dest)
	}
}

// findArtifact returns the artifact of an id: in the first session of
// prefer that has one, else the newest.
func (a *App) findArtifact(id string, prefer []int) *pocket.Artifact {
	var newest *pocket.Artifact
	for _, session := range prefer {
		for i := range a.arts.list {
			if x := &a.arts.list[i]; x.ID == id && x.Session == session {
				return x
			}
		}
	}
	for i := range a.arts.list {
		if x := &a.arts.list[i]; x.ID == id && newest == nil {
			newest = x
		}
	}
	return newest
}

// openArtifactRef opens the artifact a reference names in the Artifacts
// place, reading the list again when the artifact is not in it yet.
func (a *App) openArtifactRef(id string, prefer []int) {
	if !a.arts.loaded {
		a.afterArtifacts(func() { a.showArtifactRef(id, prefer, false) })
		return
	}
	a.showArtifactRef(id, prefer, true)
}

func (a *App) showArtifactRef(id string, prefer []int, retry bool) {
	if x := a.findArtifact(id, prefer); x != nil {
		a.goPlace("x:artifacts")
		a.arts.sel = artifactKey(x)
		return
	}
	if retry {
		a.afterArtifacts(func() { a.showArtifactRef(id, prefer, false) })
		return
	}
	a.toast("No artifact " + id + " in the sessions you can see: its session may be archived")
}

// afterArtifacts reads the artifacts, then runs fn.
func (a *App) afterArtifacts(fn func()) {
	a.arts.then = append(a.arts.then, fn)
	a.loadArtifacts()
}

// artifactPrefer lists the sessions a thread's references are looked for
// in first: its own session, then its supervisor's.
func (a *App) artifactPrefer(t *pocket.DeskThread) []int {
	var prefer []int
	if t == nil {
		return nil
	}
	if s := a.sessionForThread(t); s != nil {
		prefer = append(prefer, s.ID)
	}
	if t.Supervisor != 0 {
		prefer = append(prefer, t.Supervisor)
	}
	return prefer
}

// artifactHint is the session a link in a thread's text names first.
func (a *App) artifactHint(t *pocket.DeskThread) string {
	if p := a.artifactPrefer(t); len(p) > 0 {
		return strconv.Itoa(p[0])
	}
	return ""
}

// artifactType is a referenced artifact's type, once known.
func (a *App) artifactType(id string, prefer []int) string {
	if x := a.findArtifact(id, prefer); x != nil {
		return x.Type
	}
	return ""
}

func (a *App) chosenArtifact() *pocket.Artifact {
	for i := range a.arts.list {
		if artifactKey(&a.arts.list[i]) == a.arts.sel {
			return &a.arts.list[i]
		}
	}
	return nil
}

func artifactIcon(kind string) string {
	switch kind {
	case "markdown":
		return "text-x-generic"
	case "html":
		return "pocket-diff"
	}
	return "pocket-artifact"
}

// svgKey names an SVG artifact's key and version.
func svgKey(x *pocket.Artifact) string {
	return artifactKey(x) + "@" + strconv.Itoa(x.Current)
}

func humanBytes(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func (a *App) artifactVersion(x *pocket.Artifact) int {
	version := a.arts.versions[artifactKey(x)]
	if version < 1 || version > x.Versions {
		return x.Current
	}
	return version
}

// artifactListWidth is the width of the Artifacts place's list.
const artifactListWidth core.Points = 340

// artifactGlyph is the icon of an artifact's type (artifactIcon).
func artifactGlyph(kind string) func() *core.SVG {
	switch artifactIcon(kind) {
	case "text-x-generic":
		return lucide.FileText
	case "pocket-diff":
		return lucide.Code
	}
	return lucide.Shapes
}

// readArtifactsOnce reads the artifacts when none were read and none are
// being read.
func (a *App) readArtifactsOnce() {
	if !a.arts.loaded && !a.arts.loading {
		a.loadArtifacts()
		a.changed()
	}
}

// artifactLink is what a button of an artifact a text references shows.
type artifactLink struct{ ID, Label, Tip, Kind string }

// artifactButtons gives each artifact a text references a button that
// opens it, titled as the artifact is once the list is read.
func (a *App) artifactButtons(cx *core.Scope, ids []string, prefer []int) core.Node {
	if len(ids) == 0 {
		return nil
	}
	a.onEveryChange(cx, a.readArtifactsOnce)
	return derive(a, cx, func() []artifactLink {
		out := make([]artifactLink, 0, len(ids))
		for _, id := range ids {
			l := artifactLink{ID: id, Label: "artifact:" + id, Tip: "Open artifact:" + id, Kind: a.artifactType(id, prefer)}
			if x := a.findArtifact(id, prefer); x != nil {
				l.Label = x.Title
				l.Tip = fmt.Sprintf("Open %s (%s, from %s)", x.Title, strings.ToUpper(x.Type), firstNonEmpty(x.SessionTitle, "a session"))
			}
			out = append(out, l)
		}
		return out
	}, func(cx *core.Scope, links []artifactLink) core.Node {
		buttons := make([]core.Node, 0, len(links))
		for _, l := range links {
			ref, want := l.ID, prefer
			buttons = append(buttons, ui.Tooltip{Text: l.Tip, Trigger: ui.Button{Text: l.Label, Icon: artifactGlyph(l.Kind), Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
				OnPress: a.on(func() { a.openArtifactRef(ref, want) })}})
		}
		return core.View{TestID: "artifact-buttons", Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: workspaceui.SpaceS}, Children: buttons}
	})
}

// artifactEntry is an artifact in the list.
type artifactEntry struct{ Key, Title, Session, Ago, Kind string }

// artifactsPane is the Artifacts place: every session's artifacts, newest
// first, and the one chosen.
func (a *App) artifactsPane(cx *core.Scope) core.Node {
	a.onEveryChange(cx, a.readArtifactsOnce)
	kit, colors := workspaceui.ColorsOf(cx), ui.ColorsOf(cx)
	if a.arts.filterText == nil {
		a.arts.filterText = core.NewSignal(a.ui.cx, a.arts.filter)
	}
	filter := a.arts.filterText
	bar := row(
		core.View{Style: ui.FillRest, Children: []core.Node{workspaceui.SearchField{Placeholder: "Filter artifacts", Value: filter.Get,
			OnChange: func(v string) { filter.Set(v); a.arts.filter = v; a.changed() }}}},
		core.Show{When: follow(a, func() bool { return a.arts.loading }),
			Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 14} },
			Else: func(*core.Scope) core.Node {
				return ui.IconButton{Label: "Read the artifacts again", Icon: lucide.RefreshCw, OnPress: a.on(a.refreshArtifacts)}
			}},
	)
	problem := derive(a, cx, func() string { return a.arts.err }, func(cx *core.Scope, err string) core.Node {
		if err == "" {
			return nil
		}
		return failed("Reading the artifacts", err, a.on(a.refreshArtifacts))
	})
	list := derive(a, cx, func() []artifactEntry {
		q := strings.ToLower(strings.TrimSpace(a.arts.filter))
		out := []artifactEntry{}
		for i := range a.arts.list {
			x := &a.arts.list[i]
			if q != "" && !strings.Contains(strings.ToLower(x.Title+" "+x.SessionTitle+" "+x.Group), q) {
				continue
			}
			out = append(out, artifactEntry{Key: artifactKey(x), Title: x.Title, Session: firstNonEmpty(x.SessionTitle, "Session "+strconv.Itoa(x.Session)),
				Ago: ago(a.serverNow(), x.UpdatedAt.Time()), Kind: x.Type})
		}
		if !a.arts.loaded || a.arts.err != "" {
			return out
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}, func(cx *core.Scope, entries []artifactEntry) core.Node {
		if entries == nil {
			return core.View{Style: core.Style{Padding: core.All(workspaceui.SpaceM)}, Children: []core.Node{
				muted(cx, "No artifacts yet. Pi makes them when you ask for a page, a document or a picture."),
			}}
		}
		rows := make([]core.Node, 0, len(entries))
		for _, e := range entries {
			rows = append(rows, a.artifactRow(cx, e))
		}
		return core.View{Style: core.Style{Gap: 2}, Children: rows}
	})
	return core.View{TestID: "artifacts", Style: ui.FillRest.Merge(core.Style{Direction: core.Row, AlignItems: core.AlignStretch}), Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pt(artifactListWidth), FlexShrink: 0}, StyleFunc: func() core.Style { return core.Style{Background: kit.Chrome()} }, Children: []core.Node{
			core.View{Style: core.Style{Padding: core.All(workspaceui.SpaceS)}, Children: []core.Node{bar}},
			ui.ScrollView{Style: ui.FillRest, Children: []core.Node{
				core.View{TestID: "artifact-list", Style: core.Style{Padding: core.Edges{Left: workspaceui.SpaceS, Right: workspaceui.SpaceS, Bottom: workspaceui.SpaceS}, Gap: workspaceui.SpaceS},
					Children: []core.Node{problem, list}},
			}},
		}},
		core.View{Style: core.Style{Width: core.Pt(1)}, StyleFunc: ui.Filled(colors.Border)},
		a.artifactPreview(cx),
	}}
}

// artifactRow is an artifact in the list: pressing it chooses it.
func (a *App) artifactRow(cx *core.Scope, e artifactEntry) core.Node {
	colors, kit := ui.ColorsOf(cx), workspaceui.ColorsOf(cx)
	key := e.Key
	return base.Button{Label: e.Title, Selected: follow(a, func() bool { return a.arts.sel == key }), TestID: "artifact-" + key,
		OnPress: func(core.PressEvent) { a.on(func() { a.arts.sel = key })() },
		Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, Padding: core.Symmetric(workspaceui.SpaceXS, workspaceui.SpaceS), CornerRadius: ui.RadiusControl},
		StyleFunc: func() core.Style {
			return core.Style{Hover: &core.Style{Background: colors.Hover()}, Selected: &core.Style{Background: kit.Selected()}, FocusVisible: ui.FocusRing(cx, -2)}
		},
		Children: []core.Node{
			ui.Icon(artifactGlyph(e.Kind), 16, colors.Muted),
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{
				oneLine(e.Title, ui.TypeLabel),
				oneLine(e.Session, ui.TypeCaption),
			}},
			muted(cx, e.Ago),
		}}
}

// shownArtifact is the chosen artifact at the version shown: the latest,
// or the one pinned for it. The second result is the artifact as listed.
func (a *App) shownArtifact() (*pocket.Artifact, *pocket.Artifact) {
	chosen := a.chosenArtifact()
	if chosen == nil {
		return nil, nil
	}
	x := *chosen
	x.Current = a.artifactVersion(chosen)
	return &x, chosen
}

// previewHead is what the head of the preview shows.
type previewHead struct {
	Key, Title, Meta string
	Session          int
	Versions, Latest int
	// Body is how the preview draws: "svg", "web" or "browser".
	Body string
}

// artifactPreview shows the chosen artifact: an SVG drawn here, a page in
// the web view, or a way to the browser.
func (a *App) artifactPreview(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	shown := func() previewHead {
		x, chosen := a.shownArtifact()
		if x == nil {
			return previewHead{}
		}
		meta := []string{strings.ToUpper(x.Type)}
		if x.Versions > 1 {
			meta = append(meta, fmt.Sprintf("version %d of %d", x.Current, x.Versions))
		}
		meta = append(meta, humanBytes(x.Size), clock(x.UpdatedAt.Time()))
		h := previewHead{Key: artifactKey(x), Title: x.Title, Meta: strings.Join(meta, " · "), Session: x.Session,
			Versions: x.Versions, Latest: chosen.Current, Body: "browser"}
		switch {
		case x.Type == "svg":
			h.Body = "svg"
		case a.opts.Web != nil:
			h.Body = "web"
		}
		return h
	}
	// The head follows the artifact; the body only how it draws, so the
	// web view stays as the person goes from page to page.
	return core.View{TestID: "artifact-preview", Style: ui.FillRest, Children: []core.Node{
		derive(a, cx, func() string { return shown().Body }, func(cx *core.Scope, kind string) core.Node {
			if kind == "" {
				return workspaceui.EmptyState{Icon: lucide.Shapes, Title: "No artifact chosen", Hint: "Choose one at the left."}
			}
			var body core.Node
			switch kind {
			case "svg":
				body = a.svgPreview(cx)
			case "web":
				body = a.webPreview(cx)
			default:
				body = workspaceui.EmptyState{Icon: lucide.Globe, Title: "Opens in your browser",
					Hint: "This system has no web view for Pocket to show the page in. Open in browser uses that browser's sign-in; you may need to sign in there."}
			}
			return core.View{Style: ui.FillRest, Children: []core.Node{
				derive(a, cx, shown, a.previewBar),
				core.View{Style: core.Style{Height: core.Pt(1)}, StyleFunc: ui.Filled(colors.Border)},
				body,
			}}
		}),
	}}
}

// previewBar is the head of the preview: the artifact, its version menu,
// and the ways to its session and to the browser.
func (a *App) previewBar(cx *core.Scope, h previewHead) core.Node {
	var bar []core.Node
	if h.Versions > 1 {
		key := h.Key
		options := []ui.Option[int]{{Value: 0, Label: fmt.Sprintf("Latest (version %d)", h.Latest)}}
		for version := h.Versions; version >= 1; version-- {
			options = append(options, ui.Option[int]{Value: version, Label: fmt.Sprintf("Version %d", version)})
		}
		bar = append(bar, ui.Select[int]{Label: "Artifact version", TestID: "artifact-version", Options: options,
			Value: follow(a, func() int { return a.arts.versions[key] }),
			OnChange: func(version int) {
				if a.arts.versions == nil {
					a.arts.versions = map[string]int{}
				}
				a.arts.versions[key] = version
				a.changed()
			}})
	}
	session := h.Session
	bar = append(bar, ui.Spacer{},
		button("Open the session", a.on(func() { a.open(session) })),
		button("Open in browser", a.on(func() {
			if x, _ := a.shownArtifact(); x != nil && a.link.client != nil {
				a.openURL(a.link.client.ArtifactURL(x, 0))
			}
		})))
	// The artifact on a line of its own, its controls under it: a narrow
	// preview keeps its title.
	return core.View{TestID: "artifact-bar", Style: core.Style{Gap: workspaceui.SpaceS, Padding: core.Symmetric(workspaceui.SpaceM, workspaceui.SpaceL)}, Children: []core.Node{
		core.View{Style: core.Style{Gap: 2, MinWidth: core.Pt(0)}, Children: []core.Node{
			oneLine(h.Title, ui.TypeLabel),
			oneLine(h.Meta, ui.TypeCaption),
		}},
		wrapRow(bar...),
	}}
}

// svgShown is what the SVG preview shows.
type svgShown struct {
	Key, Title, Err string
	Ready           bool
}

// svgPreview draws the chosen SVG artifact natively, at the version shown.
func (a *App) svgPreview(cx *core.Scope) core.Node {
	a.onEveryChange(cx, func() {
		if x, _ := a.shownArtifact(); x != nil && x.Type == "svg" {
			a.readSVG(x, svgKey(x))
		}
	})
	return derive(a, cx, func() svgShown {
		x, _ := a.shownArtifact()
		if x == nil {
			return svgShown{}
		}
		key := svgKey(x)
		return svgShown{Key: key, Title: x.Title, Err: a.arts.svgErr[key], Ready: a.arts.svgs[key] != nil}
	}, func(cx *core.Scope, s svgShown) core.Node {
		key := s.Key
		var content core.Node
		switch {
		case s.Err != "":
			content = failed("Drawing "+s.Title, s.Err, a.on(func() {
				delete(a.arts.svgErr, key)
				if x, _ := a.shownArtifact(); x != nil && svgKey(x) == key {
					a.readSVG(x, key)
				}
			}))
		case s.Ready:
			content = core.SVGView{SVG: a.arts.svgs[key], Label: s.Title, TestID: "artifact-svg",
				Style: core.Style{MaxWidth: core.Pct(100), MaxHeight: core.Pct(100), FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}}
		default:
			content = column(muted(cx, "Drawing…"), loading())
		}
		return core.View{Style: ui.FillRest.Merge(core.Style{Padding: core.All(workspaceui.SpaceXL), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: workspaceui.SpaceS}),
			Children: []core.Node{content}}
	})
}

// readSVG reads and parses an SVG artifact's body once for a key and
// version, and keeps a failure under that key: a redraw reads neither
// again until Try again, or another version, asks for it. Parsing runs on
// the request's goroutine, off the UI thread, as core.ParseSVG is pure
// parsing: it touches no tree and no window.
func (a *App) readSVG(x *pocket.Artifact, key string) {
	if a.arts.svgs == nil {
		a.arts.svgs = map[string]*core.SVG{}
	}
	if a.arts.fetching == nil {
		a.arts.fetching = map[string]bool{}
	}
	if a.arts.svgErr == nil {
		a.arts.svgErr = map[string]string{}
	}
	if a.arts.svgs[key] != nil || a.arts.fetching[key] || a.arts.svgErr[key] != "" {
		return
	}
	a.arts.fetching[key] = true
	art := *x
	var svg *core.SVG
	var parseErr error
	a.request("Reading "+art.Title, func(ctx context.Context, cl *pocket.Client) error {
		data, err := cl.ArtifactBody(ctx, &art)
		if err != nil {
			return err
		}
		svg, parseErr = core.ParseSVG(data)
		return nil
	}, func(err error) {
		delete(a.arts.fetching, key)
		switch {
		case err != nil:
			a.arts.svgErr[key] = err.Error()
		case parseErr != nil:
			a.arts.svgErr[key] = parseErr.Error()
			a.toast("Drawing " + art.Title + ": " + parseErr.Error())
		default:
			a.arts.svgs[key] = svg
		}
	})
}

// webPreview shows the chosen page in the web view, signed in as the
// owner: the page of the version shown, loaded again only when it changes
// or after the web view was signed out.
func (a *App) webPreview(cx *core.Scope) core.Node {
	web := a.opts.Web
	if b, ok := web.(webBinder); ok {
		b.bindApp(a)
	}
	a.onEveryChange(cx, func() {
		x, _ := a.shownArtifact()
		if x == nil || x.Type == "svg" || a.link.client == nil {
			return
		}
		u := a.link.client.ArtifactURL(x, 0)
		if a.arts.shown == u {
			return
		}
		a.arts.shown = u
		if err := web.Show(u, a.link.client.Base.String(), a.link.client.Auth); err != nil {
			a.console.Add(levelWarn, "artifacts", "Showing "+x.Title+": "+err.Error())
		}
	})
	return core.View{TestID: "artifact-web", Style: ui.FillRest, Children: []core.Node{web.View(cx)}}
}
