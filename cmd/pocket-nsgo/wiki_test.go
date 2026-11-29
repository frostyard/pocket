package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/frostyard/pocket/internal/pocket"
)

// wikiRoutes answers the wiki's page reads from pages, by path; a path
// in gates waits for its channel to close; a path in fail answers 500.
type wikiRoutes struct {
	mu    sync.Mutex
	pages map[string]pocket.WikiPage
	gates map[string]chan struct{}
	fail  map[string]bool
	reads map[string]int
}

func (r *wikiRoutes) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Path != "/api/x/homewiki/page" {
		return snapshotHTTP{}.RoundTrip(req)
	}
	p := req.URL.Query().Get("path")
	r.mu.Lock()
	if r.reads == nil {
		r.reads = map[string]int{}
	}
	r.reads[p]++
	gate, pg, fail := r.gates[p], r.pages[p], r.fail[p]
	r.mu.Unlock()
	if gate != nil {
		<-gate
	}
	if fail {
		resp := reply(req, `{"error":"the wiki is down"}`)
		resp.StatusCode = http.StatusInternalServerError
		return resp, nil
	}
	data, _ := json.Marshal(pg)
	return reply(req, string(data)), nil
}

func (r *wikiRoutes) count(p string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reads[p]
}

// startWiki starts the window on the Wiki place with routes.
func startWiki(t *testing.T, r *wikiRoutes) (*nsgotest.App, *App) {
	t.Helper()
	return startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		if r != nil {
			a.link.client.HTTP = &http.Client{Transport: r}
		}
		a.selected = "x:wiki"
	})
}

// TestWikiPaneShowsThePage shows the wiki: the pages by section, the page
// chosen rendered natively, and where the pages come from beside it.
func TestWikiPaneShowsThePage(t *testing.T) {
	app, _ := startWiki(t, nil)
	app.Find("id:wiki-pages >> text:Homelab inventory wiki")
	app.Find("id:wiki-pages >> text:HOSTS")
	app.Find("id:wiki-row-docs/hosts/caddy.md")
	app.Find("text:updated 2026-11-10 · docs/network.md")
	app.Find(`id:wiki-page >> text:"Network and connectivity"`)
	app.Find(`id:wiki-page >> text:"Summary"`)
	app.Find("id:wiki-page >> text:192.0.2.175")
	app.Find("id:wiki-context >> text:5 pages")
	app.Find("id:wiki-context >> role:button Read again")
}

// TestWikiLinksStayInTheWiki presses a link to another page of the wiki,
// which reads it in the pane, then a link to one of its headings, which
// scrolls to it.
func TestWikiLinksStayInTheWiki(t *testing.T) {
	body := "# Storage, shares, and data protection\n\nSee [Backups](#backups).\n\n" +
		strings.Repeat("A paragraph about the shares and the disks that hold them.\n\n", 60) +
		"## Backups\n\nNightly, to the NAS."
	r := &wikiRoutes{pages: map[string]pocket.WikiPage{"docs/storage.md": {Path: "docs/storage.md", Title: "Storage", Body: body}}}
	app, a := startWiki(t, r)
	app.Press(`id:wiki-page >> text:"Storage"`)
	app.WaitUntil(wait, func() bool { return a.wiki.page != nil && a.wiki.page.Path == "docs/storage.md" })
	app.Find("id:wiki-page >> text:Nightly, to the NAS.")
	if a.selected != "x:wiki" {
		t.Fatalf("a link between pages left the wiki for %q", a.selected)
	}
	before := app.Find("id:wiki-scroll").Offset.Y
	app.Press(`id:wiki-page >> text:"Backups" >> nth=0`)
	app.Settle()
	if a.wiki.md.Anchor != "#backups" {
		t.Fatalf("the heading link asked for %q", a.wiki.md.Anchor)
	}
	if after := app.Find("id:wiki-scroll").Offset.Y; after <= before {
		t.Errorf("the heading link did not scroll: %v, then %v", before, after)
	}
}

// TestWikiNewestReadWins reads two pages one after the other while the
// first answers last: only the newest read changes the pane.
func TestWikiNewestReadWins(t *testing.T) {
	gate := make(chan struct{})
	r := &wikiRoutes{
		pages: map[string]pocket.WikiPage{
			"docs/storage.md":     {Path: "docs/storage.md", Title: "Storage", Body: "# Storage\n\nThe old read."},
			"docs/hosts/caddy.md": {Path: "docs/hosts/caddy.md", Title: "caddy", Body: "# caddy\n\nThe reverse proxy."},
		},
		gates: map[string]chan struct{}{"docs/storage.md": gate},
	}
	app, a := startWiki(t, r)
	app.Press("id:wiki-row-docs/storage.md")
	app.Press("id:wiki-row-docs/hosts/caddy.md")
	app.WaitUntil(wait, func() bool { return a.wiki.page.Path == "docs/hosts/caddy.md" })
	close(gate)
	app.WaitUntil(wait, func() bool { return r.count("docs/storage.md") == 1 && !a.wiki.reading })
	app.Settle()
	if a.wiki.page.Path != "docs/hosts/caddy.md" {
		t.Fatalf("an older read replaced the page: %q", a.wiki.page.Path)
	}
	app.Find("id:wiki-page >> text:The reverse proxy.")
}

// TestWikiPageFailureStaysUntilTryAgain checks that a page that fails to
// read stays an error with Try again, and is not read again until then.
func TestWikiPageFailureStaysUntilTryAgain(t *testing.T) {
	r := &wikiRoutes{fail: map[string]bool{"docs/storage.md": true}}
	app, a := startWiki(t, r)
	app.Press("id:wiki-row-docs/storage.md")
	app.WaitFor("text:Reading docs/storage.md", wait)
	app.Post(a.changed)
	app.Settle()
	if n := r.count("docs/storage.md"); n != 1 {
		t.Fatalf("the page was read %d times, want once", n)
	}
	app.Press("id:wiki >> role:button Try again")
	app.WaitUntil(wait, func() bool { return r.count("docs/storage.md") == 2 && a.wiki.pageErr != "" })
}
