package main

import (
	"context"
	"path"
	"strings"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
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

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) wikiPane(cx *core.Scope) core.Node { return notPorted("wikiPane") }

func (a *App) wikiContext(cx *core.Scope) core.Node { return nil }
