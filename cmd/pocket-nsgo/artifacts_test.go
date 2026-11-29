package main

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/frostyard/pocket/internal/pocket"
)

// startPart starts the App on the made-up team, as startTeam does, and
// shows part alone: a view another place draws, such as the Inbox's.
func startArtifactPart(t *testing.T, setup func(a *App), part func(a *App, cx *core.Scope) core.Node) (*nsgotest.App, *App) {
	t.Helper()
	var got *App
	opts := testOptions(t)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		_ = workspaceui.Apply(cx)
		a, err := newApp(cx, opts)
		if err != nil {
			t.Error(err)
			return nil
		}
		got = a
		teamFixture(a)
		if setup != nil {
			setup(a)
		}
		return workspaceui.Frame(core.View{Style: core.Style{Padding: core.All(workspaceui.SpaceL)}, Children: []core.Node{part(a, cx)}})
	}, nsgotest.Size(1200, 800), nsgotest.Idiom(core.IdiomDesktop))
	if got == nil {
		t.Fatal("the window made no App")
	}
	return app, got
}

// TestArtifactsPaneShowsTheList goes to Artifacts and finds every artifact,
// newest first, the SVG chosen and its failed read with Try again, and a
// page without a web view going to the browser.
func TestArtifactsPaneShowsTheList(t *testing.T) {
	app, a := startTeam(t)
	app.Press("id:place-artifacts")
	for _, want := range []string{"Dashboard data flow", "frostread v0.6.0 release notes", "Q4 roadmap", "Release notes preview"} {
		app.Find(`id:artifact-list >> text:"` + want + `"`)
	}
	// The fixture answers every route 404: the list read again fails, and
	// keeps the list read before; the SVG's read fails with Try again.
	app.WaitFor("text:Drawing Dashboard data flow", wait)
	app.Find("id:artifact-preview >> role:button Try again")
	app.Find("text:SVG · version 2 of 2")
	app.Find("id:artifact-version")
	if a.arts.svgErr["3/arch@2"] == "" {
		t.Error("the failed SVG read is not kept for its artifact and version")
	}
	app.Press("id:artifact-4/notes")
	app.Find("text:Opens in your browser")
	app.Find("text:HTML · version 3 of 3")
	app.Find("role:button Open in browser")
	app.Find("role:button Open the session")
	// The filter keeps what matches the title, the session or the group.
	app.Type("id:artifacts >> role:textbox", "roadmap")
	app.Settle()
	app.Find(`id:artifact-list >> text:"Q4 roadmap"`)
	if app.Exists("id:artifact-list >> text:Dashboard data flow") {
		t.Error("the filter keeps an artifact that does not match")
	}
}

func TestArtifactVersionFollowsLatestOrStaysPinnedSnapshot(t *testing.T) {
	w := &fakeWeb{}
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.opts.Web = w
		a.selected = "x:artifacts"
		a.arts = artifacts{loaded: true, sel: "7/page", list: []pocket.Artifact{{Session: 7, ID: "page", Title: "Build report", Type: "html", Current: 3, Versions: 3}}, versions: map[string]int{"7/page": 2}}
	})
	app.Settle()
	if len(w.shows) != 1 || !strings.HasSuffix(w.shows[0], "/a/7/page/2") {
		t.Fatalf("wrong pinned preview: %v", w.shows)
	}
	app.Find("id:artifact-version >> text:Version 2")
	app.Post(func() {
		a.arts.list[0].Current = 4
		a.arts.list[0].Versions = 4
		a.changed()
	})
	app.Settle()
	if len(w.shows) != 1 {
		t.Fatal("refresh moved a pinned version")
	}
	app.Post(func() {
		a.arts.versions["7/page"] = 0
		a.changed()
	})
	app.Settle()
	if len(w.shows) != 2 || !strings.HasSuffix(w.shows[1], "/a/7/page/4") {
		t.Fatalf("latest did not follow refresh: %v", w.shows)
	}
	app.Post(func() {
		a.arts.sel = "8/page"
		a.arts.list = append(a.arts.list, pocket.Artifact{Session: 8, ID: "page", Title: "Other session", Type: "html", Current: 1, Versions: 1})
		a.changed()
	})
	app.Settle()
	if !strings.HasSuffix(w.shows[len(w.shows)-1], "/a/8/page/1") {
		t.Fatal("version selection crossed sessions")
	}
}

type versionHTTP func(*http.Request) (*http.Response, error)

func (f versionHTTP) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSVGVersionReadsSelectedBodyAndCachesSeparately(t *testing.T) {
	paths := make(chan string, 2)
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: versionHTTP(func(r *http.Request) (*http.Response, error) {
			paths <- r.URL.Path
			return reply(r, `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20"><rect width="20" height="20" fill="red"/></svg>`), nil
		})}
		a.selected = "x:artifacts"
		a.arts = artifacts{loaded: true, sel: "7/pic", list: []pocket.Artifact{{Session: 7, ID: "pic", Title: "Picture", Type: "svg", Current: 2, Versions: 2}}, versions: map[string]int{"7/pic": 1}}
	})
	app.WaitUntil(wait, func() bool { return a.arts.svgs["7/pic@1"] != nil })
	app.Find("id:artifact-svg")
	app.Post(func() {
		a.arts.versions["7/pic"] = 2
		a.changed()
	})
	app.WaitUntil(wait, func() bool { return a.arts.svgs["7/pic@2"] != nil })
	if p := <-paths; p != "/a/7/pic/1" {
		t.Fatalf("first path %s", p)
	}
	if p := <-paths; p != "/a/7/pic/2" {
		t.Fatalf("second path %s", p)
	}
	if len(a.arts.svgs) != 2 {
		t.Fatal("versions share a cache entry")
	}
}

// TestSVGFailureStaysUntilTryAgain checks that an SVG that fails to parse
// keeps its error for its artifact and version, so a redraw does not read
// it again, and that Try again reads it once more.
func TestSVGFailureStaysUntilTryAgain(t *testing.T) {
	var mu sync.Mutex
	reads := 0
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: versionHTTP(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			reads++
			mu.Unlock()
			return reply(r, `not an svg`), nil
		})}
		a.selected = "x:artifacts"
		a.arts = artifacts{loaded: true, sel: "7/pic", list: []pocket.Artifact{{Session: 7, ID: "pic", Title: "Picture", Type: "svg", Current: 1, Versions: 1}}}
	})
	app.WaitFor("id:artifact-preview >> text:Drawing Picture", wait)
	app.Post(a.changed)
	app.Settle()
	mu.Lock()
	n := reads
	mu.Unlock()
	if n != 1 {
		t.Fatalf("the SVG was read %d times before Try again, want once", n)
	}
	app.Press("id:artifact-preview >> role:button Try again")
	app.WaitUntil(wait, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return reads == 2 && a.arts.svgErr["7/pic@1"] != ""
	})
}

// TestDecisionOpensTheArtifactItNames is the core of the MyGo client's
// test of the same name: the button of an artifact a text names is titled
// as the artifact, and pressing it opens the artifact in Artifacts.
func TestDecisionOpensTheArtifactItNames(t *testing.T) {
	app, a := startArtifactPart(t, nil, func(a *App, cx *core.Scope) core.Node {
		return a.artifactButtons(cx, []string{"frostread-v060-release"}, a.artifactPrefer(a.desk.thread("T1461")))
	})
	app.Find("role:button frostread v0.6.0 release notes")
	app.Press("role:button frostread v0.6.0 release notes")
	app.Settle()
	if a.selected != "x:artifacts" || a.arts.sel != "1/frostread-v060-release" {
		t.Fatalf("opened %q, chose %q", a.selected, a.arts.sel)
	}
}

// TestArtifactButtonBeforeTheListIsRead names an artifact by its id until
// the list is read.
func TestArtifactButtonBeforeTheListIsRead(t *testing.T) {
	app, _ := startArtifactPart(t, func(a *App) { a.arts = artifacts{} }, func(a *App, cx *core.Scope) core.Node {
		return a.artifactButtons(cx, []string{"plan"}, nil)
	})
	app.Find("role:button artifact:plan")
}

// openedURLs records what the App opened in the browser.
type openedURLs struct {
	mu   sync.Mutex
	urls []string
}

func (o *openedURLs) open(u string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.urls = append(o.urls, u)
	return nil
}

func (o *openedURLs) list() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.urls...)
}

// startWeb starts the window on Artifacts with NSGo's web view, the HTML
// artifact chosen.
func startWeb(t *testing.T) (*nsgotest.App, *App, *nsgoWeb, *openedURLs) {
	t.Helper()
	opened := &openedURLs{}
	opts := testOptions(t)
	opts.OpenURL = opened.open
	var web *nsgoWeb
	app, a := startWindow(t, opts, func(a *App) {
		teamFixture(a)
		web = newNSGoWeb(a.ui.cx)
		a.opts.Web = web
		a.selected = "x:artifacts"
		a.arts.sel = "4/notes"
	})
	return app, a, web, opened
}

const notesPage = "https://example.org/a/4/notes/3"

// lastLoad is the page the web view was told to load last.
func lastLoad(app *nsgotest.App) string {
	cmds := app.FindMounted("id:artifact-webview").WebCommands
	for i := len(cmds) - 1; i >= 0; i-- {
		if cmds[i].Command == nsgotest.WebLoad {
			if src, ok := cmds[i].Data.(*core.WebSource); ok {
				return src.Src
			}
		}
	}
	return ""
}

// TestWebViewSignsInAndLoadsTheArtifact checks the web view's sign-in: the
// cookie for the server's host and its /a/ pages alone, HttpOnly and Lax,
// then the page; and the view held to the server's host and about: pages.
func TestWebViewSignsInAndLoadsTheArtifact(t *testing.T) {
	app, _, _, _ := startWeb(t)
	app.WaitUntil(wait, func() bool { return lastLoad(app) == notesPage })
	if len(app.WebCookies) != 1 {
		t.Fatalf("cookies: %+v", app.WebCookies)
	}
	c := app.WebCookies[0]
	if c.Name != pocket.CookieName || c.Value != "test" || c.Domain != "example.org" || c.Path != ArtifactCookiePath ||
		!c.Secure || !c.HTTPOnly || c.SameSite != core.WebSameSiteLax {
		t.Errorf("the sign-in cookie is %+v", c)
	}
	cfg := app.FindMounted("id:artifact-webview").Web
	if !cfg.Restricted || cfg.Hosts != "example.org" || cfg.Schemes != "about" {
		t.Errorf("the view is not held to the server: restricted %v, hosts %q, schemes %q", cfg.Restricted, cfg.Hosts, cfg.Schemes)
	}
	if cfg.Navigable("https://evil.example.net/") || cfg.Navigable("data:text/html,hi") || !cfg.Navigable(notesPage) {
		t.Error("the view's pages may go where the rule does not let them")
	}
}

// TestWebViewBlanksAPageOutsideTheRule checks that a page of the server
// outside /a/, which the platform lets start, is blanked, and that an
// artifact page is left alone.
func TestWebViewBlanksAPageOutsideTheRule(t *testing.T) {
	app, _, _, _ := startWeb(t)
	app.WaitUntil(wait, func() bool { return lastLoad(app) == notesPage })
	app.Navigate("id:artifact-webview", core.WebNavigation{URL: "https://example.org/a/4/notes/2"})
	app.Settle()
	if got := lastLoad(app); got != notesPage {
		t.Fatalf("an artifact page was replaced by %q", got)
	}
	app.Navigate("id:artifact-webview", core.WebNavigation{URL: "https://example.org/"})
	app.Settle()
	if got := lastLoad(app); got != "about:blank" {
		t.Fatalf("the server's / stays shown: the last load is %q", got)
	}
}

// TestWebViewOpensClickedLinksInTheBrowser checks that a link the person
// clicked, as the link script tells it with its token, opens in the
// browser; a message without the token, or for an artifact page, opens
// nothing; and a window opens only for a person's gesture.
func TestWebViewOpensClickedLinksInTheBrowser(t *testing.T) {
	app, _, web, opened := startWeb(t)
	app.WaitUntil(wait, func() bool { return lastLoad(app) == notesPage })
	if cfg := app.FindMounted("id:artifact-webview").Web; !strings.Contains(cfg.InjectedJavaScriptBeforeContent, web.token) {
		t.Fatal("the link script lacks its token")
	}
	post := func(data string) { app.PostMessageFrom("id:artifact-webview", notesPage, true, data) }
	post("pocket-open:wrong:https://evil.example.net/")
	post("https://evil.example.net/")
	post(linkTag + web.token + ":" + "https://example.org/a/4/notes/2")
	post(linkTag + web.token + ":" + "javascript:alert(1)")
	post(linkTag + web.token + ":" + "https://example.net/docs")
	v := app.FindMounted("id:artifact-webview")
	for _, req := range []core.WebWindowRequest{{URL: "https://example.org/a/9/x/1", UserInitiated: false}, {URL: "https://example.org/help", UserInitiated: true}} {
		ev := v.Web.OpenWindowEvent(req)
		ev.ID = v.ID
		app.Report(ev)
	}
	// A window to another site is refused by the platform as it starts.
	ev := v.Web.OpenWindowEvent(core.WebWindowRequest{URL: "https://evil.example.net/", UserInitiated: true})
	ev.ID = v.ID
	app.Report(ev)
	want := []string{"https://example.net/docs", "https://example.org/help"}
	app.WaitUntil(wait, func() bool { return len(opened.list()) >= len(want) })
	app.Settle()
	// openURL opens each address on a goroutine of its own: in any order.
	got := opened.list()
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("opened %q, want %q", got, want)
	}
}

// TestWebViewLinksReachThePlatform checks a clicked link and a window a
// person asked for on the way the app takes them without Options.OpenURL:
// NSGo's OpenURL, which holds a call to the Access of the owner it runs
// in. The page's message arrives in the web view's owner, whose Access
// lets it load pages only, so the link must leave that owner first.
func TestWebViewLinksReachThePlatform(t *testing.T) {
	app, a, web, _ := startWeb(t)
	app.Post(func() { a.opts.OpenURL = nil })
	app.WaitUntil(wait, func() bool { return lastLoad(app) == notesPage })
	app.PostMessageFrom("id:artifact-webview", notesPage, true, linkTag+web.token+":https://example.net/docs")
	v := app.FindMounted("id:artifact-webview")
	ev := v.Web.OpenWindowEvent(core.WebWindowRequest{URL: "https://example.org/help", UserInitiated: true})
	ev.ID = v.ID
	app.Report(ev)
	want := []string{"https://example.net/docs", "https://example.org/help"}
	app.WaitUntil(wait, func() bool { return len(app.OpenedURLs) >= len(want) })
	if !slices.Equal(app.OpenedURLs, want) {
		t.Errorf("the platform opened %q, want %q", app.OpenedURLs, want)
	}
}

// TestWebViewSignOutDeletesTheCookie checks that a sign-out deletes the
// sign-in cookie and blanks the view, which then lets its pages go
// nowhere but about: pages.
func TestWebViewSignOutDeletesTheCookie(t *testing.T) {
	app, a, _, _ := startWeb(t)
	app.WaitUntil(wait, func() bool { return lastLoad(app) == notesPage })
	app.Post(a.signOutWeb)
	app.WaitUntil(wait, func() bool { return len(app.WebCookies) == 0 && lastLoad(app) == "about:blank" })
	if cfg := app.FindMounted("id:artifact-webview").Web; cfg.Hosts != "" || cfg.Navigable(notesPage) {
		t.Errorf("a signed-out view's pages may go to %q", cfg.Hosts)
	}
	// The next preview signs in and shows its page again.
	app.Post(a.changed)
	app.WaitUntil(wait, func() bool { return len(app.WebCookies) == 1 && lastLoad(app) == notesPage })
}
