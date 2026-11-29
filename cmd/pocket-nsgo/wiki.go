package main

import (
	"context"
	"path"
	"strings"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// wiki is the homewiki module's wiki as Pocket shows it.
type wiki struct {
	// md is where the page shown scrolls to: a heading's anchor, and
	// how many times it was asked for.
	md struct {
		Anchor        string
		AnchorVersion int
	}
	on      bool
	data    *pocket.Wiki
	page    *pocket.WikiPage
	sel     string
	loading bool
	reading bool

	ready bool
	// err is a failed read of the pages, and pageErr of the page shown:
	// they keep a redraw from reading again, until Try again, a refresh or
	// an event clears them.
	err     string
	pageErr string
	// pageGen numbers the reads of the page shown: only the newest one
	// applies, so an older answer, or an older failure, cannot replace it.
	pageGen int
}

// loadWiki reads the wiki's pages, and the page shown again.
func (a *App) loadWiki() {
	if a.wiki.loading {
		return
	}
	a.wiki.loading, a.wiki.err = true, ""
	var w *pocket.Wiki
	var on bool
	a.request("Reading the wiki", func(ctx context.Context, c *pocket.Client) error {
		var err error
		w, on, err = c.WikiPages(ctx)
		return err
	}, func(err error) {
		a.wiki.loading = false
		if err != nil {
			a.wiki.err = err.Error()
			return
		}
		a.wiki.on, a.wiki.data = on, w
		if !on || w == nil || len(w.Pages) == 0 {
			return
		}
		if a.wiki.sel == "" {
			a.wiki.sel = w.Pages[0].Path
		}
		if a.selected == "x:wiki" {
			a.readWikiPage(a.wiki.sel)
		}
	})
}

// readWikiPage reads one page and shows it. Two reads of the same page can
// overlap (the pages read again while a page read is under way): the newest
// read alone changes what the pane shows.
func (a *App) readWikiPage(p string) {
	a.wiki.sel, a.wiki.pageErr = p, ""
	a.wiki.pageGen++
	gen := a.wiki.pageGen
	a.wiki.reading = true
	var page *pocket.WikiPage
	a.request("Reading "+p, func(ctx context.Context, c *pocket.Client) error {
		var err error
		page, err = c.WikiRead(ctx, p)
		return err
	}, func(err error) {
		if gen != a.wiki.pageGen {
			return // a newer read of the page is under way, or came after this one
		}
		a.wiki.reading = false
		if err != nil {
			a.wiki.pageErr = err.Error()
			return
		}
		a.wiki.page, a.wiki.pageErr = page, ""
	})
}

// wikiLink follows a link in a wiki page: another page of the wiki by its
// relative path, a heading, or a web address in the browser.
func (a *App) wikiLink(dest string) {
	switch {
	case strings.HasPrefix(dest, "#"):
		a.wiki.md.Anchor = dest
		a.wiki.md.AnchorVersion++
	case strings.Contains(dest, "://"), strings.HasPrefix(dest, "mailto:"):
		a.openURL(dest)
	default:
		target, anchor, _ := strings.Cut(dest, "#")
		base := ""
		if a.wiki.page != nil {
			base = path.Dir(a.wiki.page.Path)
		}
		target = path.Clean(path.Join(base, target))
		if a.wiki.data != nil {
			for _, pg := range a.wiki.data.Pages {
				if pg.Path == target {
					a.readWikiPage(target)
					if anchor != "" {
						a.wiki.md.Anchor = "#" + anchor
						a.wiki.md.AnchorVersion++
					}
					return
				}
			}
		}
		a.toast("Not a page of the wiki: " + dest)
	}
}

// The Wiki place's geometry: the width of its list of pages and of the
// page it shows.
const (
	wikiListWidth core.Points = 250
	wikiPageWidth core.Points = 860
)

// readWikiOnce reads the pages when none were read, and the page chosen
// when it was not, unless a read is under way or failed: a failed read
// stays until Try again.
func (a *App) readWikiOnce() {
	started := false
	if a.wiki.data == nil && !a.wiki.loading && a.wiki.err == "" {
		a.loadWiki()
		started = true
	}
	if a.wiki.page == nil && !a.wiki.reading && a.wiki.sel != "" && a.wiki.pageErr == "" {
		a.readWikiPage(a.wiki.sel)
		started = true
	}
	if started {
		a.changed()
	}
}

// wikiEntry is a page in the list of pages.
type wikiEntry struct{ Path, Title, Section string }

// wikiShown is the state of the page side of the Wiki place.
type wikiShown struct {
	Err, PageErr, Sel string
	NoData, NoPage    bool
}

// wikiPage is the page shown: its path and Markdown.
type wikiPage struct{ Path, Body string }

// wikiPane is the Wiki place: the pages at the left, the page at the right.
func (a *App) wikiPane(cx *core.Scope) core.Node {
	a.wiki.ready = true
	a.onEveryChange(cx, a.readWikiOnce)
	kit, colors := workspaceui.ColorsOf(cx), ui.ColorsOf(cx)
	list := derive(a, cx, func() []wikiEntry {
		if a.wiki.data == nil {
			return nil
		}
		out := make([]wikiEntry, 0, len(a.wiki.data.Pages))
		for _, pg := range a.wiki.data.Pages {
			out = append(out, wikiEntry{pg.Path, pg.Title, pg.Section})
		}
		return out
	}, func(cx *core.Scope, pages []wikiEntry) core.Node {
		if pages == nil {
			return core.Show{When: follow(a, func() bool { return a.wiki.err == "" }), Then: func(*core.Scope) core.Node {
				return column(muted(cx, "Reading the wiki…"), loading())
			}}
		}
		rows := make([]core.Node, 0, len(pages))
		section := ""
		for _, pg := range pages {
			if pg.Section != section {
				section = pg.Section
				rows = append(rows, core.View{Style: core.Style{Padding: core.Edges{Top: workspaceui.SpaceM, Bottom: workspaceui.SpaceXS, Left: workspaceui.SpaceS, Right: workspaceui.SpaceS}},
					Children: []core.Node{muted(cx, strings.ToUpper(section))}})
			}
			rows = append(rows, a.wikiRow(cx, pg))
		}
		return core.View{Style: core.Style{Gap: 2}, Children: rows}
	})
	// anchors are the headings of the page shown, by anchor, for the
	// links that scroll to one; anchorsOf is the page they are of.
	anchors, anchorsOf := map[string]*core.Ref{}, ""
	handled := a.wiki.md.AnchorVersion
	reveal := func() {
		if a.wiki.md.AnchorVersion == handled || a.wiki.page == nil || anchorsOf != a.wiki.page.Path {
			return
		}
		handled = a.wiki.md.AnchorVersion
		if ref := anchors[strings.TrimPrefix(a.wiki.md.Anchor, "#")]; ref != nil {
			ref.Reveal(core.RevealOptions{Vertical: core.ScrollAlignStart})
		}
	}
	body := func(cx *core.Scope) core.Node {
		meta := derive(a, cx, func() [2]string {
			pg := a.wiki.page
			var meta []string
			if pg.Section != "" {
				meta = append(meta, pg.Section)
			}
			if pg.Updated != "" {
				meta = append(meta, "updated "+pg.Updated)
			}
			meta = append(meta, pg.Path)
			reading := ""
			if a.wiki.reading {
				reading = "yes"
			}
			return [2]string{strings.Join(meta, " · "), reading}
		}, func(cx *core.Scope, m [2]string) core.Node {
			children := []core.Node{core.Text{Content: m[0], Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Muted)}}
			if m[1] != "" {
				children = append(children, ui.Spinner{Size: 14})
			}
			return row(children...)
		})
		doc := derive(a, cx, func() wikiPage { return wikiPage{a.wiki.page.Path, a.wiki.page.Body} }, func(cx *core.Scope, pg wikiPage) core.Node {
			nodes, refs := a.wikiDocument(pg.Body)
			anchors, anchorsOf = refs, pg.Path
			// A link to a heading of another page scrolls once the page
			// is placed.
			cx.Post(reveal)
			return core.View{TestID: "wiki-page", Style: core.Style{Gap: workspaceui.SpaceM}, Children: nodes}
		})
		return core.View{Style: core.Style{Gap: workspaceui.SpaceM}, Children: []core.Node{meta, doc}}
	}
	page := derive(a, cx, func() wikiShown {
		return wikiShown{Err: a.wiki.err, PageErr: a.wiki.pageErr, Sel: a.wiki.sel, NoData: a.wiki.data == nil, NoPage: a.wiki.page == nil}
	}, func(cx *core.Scope, s wikiShown) core.Node {
		var children []core.Node
		if s.Err != "" {
			children = append(children, failed("Reading the wiki", s.Err, a.on(a.loadWiki)))
			// A failed refresh keeps the pages read before it.
			if s.NoData {
				return column(children...)
			}
		}
		switch {
		case s.PageErr != "":
			sel := s.Sel
			children = append(children, failed("Reading "+sel, s.PageErr, a.on(func() { a.readWikiPage(sel) })))
		case s.NoPage:
			children = append(children, muted(cx, "Opening the page…"), loading())
		default:
			children = append(children, body(cx))
		}
		return core.View{Style: core.Style{Gap: workspaceui.SpaceM}, Children: children}
	})
	cx.Effect(func() {
		a.revision()
		cx.Untrack(reveal)
	})
	return core.View{TestID: "wiki", Style: ui.FillRest.Merge(core.Style{Direction: core.Row, AlignItems: core.AlignStretch}), Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pt(wikiListWidth), FlexShrink: 0}, StyleFunc: func() core.Style { return core.Style{Background: kit.Chrome()} }, Children: []core.Node{
			ui.ScrollView{Style: ui.FillRest, Children: []core.Node{
				core.View{TestID: "wiki-pages", Style: core.Style{Padding: core.Symmetric(workspaceui.SpaceM, workspaceui.SpaceS)}, Children: []core.Node{list}},
			}},
		}},
		core.View{Style: core.Style{Width: core.Pt(1)}, StyleFunc: ui.Filled(colors.Border)},
		ui.ScrollView{TestID: "wiki-scroll", Style: ui.FillRest, Children: []core.Node{
			core.View{Style: core.Style{AlignItems: core.AlignCenter, Padding: core.All(workspaceui.SpaceXL)}, Children: []core.Node{
				core.View{Style: core.Style{MaxWidth: core.Pt(wikiPageWidth), Width: core.Pct(100), Gap: workspaceui.SpaceM}, Children: []core.Node{page}},
			}},
		}},
	}}
}

// wikiDocument draws a page's Markdown natively, a block of text for each
// heading and what follows it, so a link to a heading scrolls to its block:
// it returns the blocks and the refs of the headings, by anchor. Links
// follow wikiLink after the frame that saw the press.
func (a *App) wikiDocument(markdown string) ([]core.Node, map[string]*core.Ref) {
	doc := textview.Parse(markdown)
	refs := map[string]*core.Ref{}
	var chunks [][]textview.Block
	var anchorOf []string
	for _, b := range doc.Blocks {
		if h, ok := b.(textview.Heading); ok || len(chunks) == 0 {
			chunks = append(chunks, nil)
			anchorOf = append(anchorOf, h.Anchor)
		}
		chunks[len(chunks)-1] = append(chunks[len(chunks)-1], b)
	}
	link := func(e textview.LinkPressEvent) {
		dest := e.URL
		a.post(func() { a.wikiLink(dest) })
	}
	nodes := make([]core.Node, 0, len(chunks))
	for i, blocks := range chunks {
		part := textview.Document{Blocks: blocks}
		if i == len(chunks)-1 {
			part.Footnotes = doc.Footnotes
		}
		v := core.View{Children: []core.Node{ui.TextView{Document: part, Selectable: true, OnLinkPress: link}}}
		if anchor := anchorOf[i]; anchor != "" {
			v.Ref = &core.Ref{}
			refs[anchor] = v.Ref
		}
		nodes = append(nodes, v)
	}
	return nodes, refs
}

// wikiRow is a page in the list of pages: pressing it reads the page.
func (a *App) wikiRow(cx *core.Scope, pg wikiEntry) core.Node {
	colors, kit := ui.ColorsOf(cx), workspaceui.ColorsOf(cx)
	p := pg.Path
	selected := follow(a, func() bool { return a.wiki.sel == p })
	return base.Button{Label: pg.Title, Selected: selected, TestID: "wiki-row-" + p,
		OnPress: func(core.PressEvent) { a.on(func() { a.readWikiPage(p) })() },
		Style:   core.Style{Direction: core.Row, Padding: core.Symmetric(workspaceui.SpaceXS, workspaceui.SpaceS), CornerRadius: ui.RadiusControl},
		StyleFunc: func() core.Style {
			return core.Style{Hover: &core.Style{Background: colors.Hover()}, Selected: &core.Style{Background: kit.Selected()}, FocusVisible: ui.FocusRing(cx, -2)}
		},
		Children: []core.Node{core.Text{Content: pg.Title, Style: ui.TypeBody.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}),
			StyleFunc: func() core.Style {
				if selected() {
					return core.Style{FontWeight: ui.Semibold}
				}
				return core.Style{}
			}}}}
}

// wikiFacts are what the panel beside the wiki says of its checkout.
type wikiFacts struct {
	Read            bool
	Pages, Checkout string
}

// wikiContext is the inspector beside the wiki: where the pages come from.
func (a *App) wikiContext(cx *core.Scope) core.Node {
	facts := derive(a, cx, func() wikiFacts {
		w := a.wiki.data
		if w == nil {
			return wikiFacts{}
		}
		f := wikiFacts{Read: true, Pages: plural(len(w.Pages), "page", "pages")}
		if w.Head.Commit != "" {
			f.Checkout = w.Head.Commit + " · " + w.Head.Date
			if w.Head.Dirty {
				f.Checkout += " · uncommitted edits"
			}
		}
		return f
	}, func(cx *core.Scope, f wikiFacts) core.Node {
		if !f.Read {
			return nil
		}
		return keyValues([2]string{"Pages", f.Pages}, [2]string{"Checkout", f.Checkout})
	})
	return core.View{TestID: "wiki-context", Style: core.Style{Gap: workspaceui.SpaceM}, Children: []core.Node{
		core.Text{Content: "Wiki", Style: ui.TypeLabel, Role: core.RoleHeader},
		facts,
		muted(cx, "Read-only, live from the wiki's checkout on the server. Pages change here as they are edited."),
		core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{button("Read again", a.on(func() {
			a.loadWiki()
			if a.wiki.sel != "" {
				a.readWikiPage(a.wiki.sel)
			}
		}))}},
	}}
}
