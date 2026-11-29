package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// nsgoWeb shows artifacts' pages in NSGo's web view, signed in with the
// person's token as the cookie Pi Pocket's own pages use.
//
// The page of an artifact is a program a person did not write, so the view
// loads only the server's /a/ pages, the ones the server sandboxes:
//
//   - The view's Access lets its pages go to the server's host alone, and
//     to about: pages, so the platform refuses a navigation to another site
//     as it starts, a script's or a link's; the app's own loads are held to
//     the rule itself (artifactAccess.Allows).
//   - A page of the server outside /a/, which the Access lets start, is
//     blanked as it starts loading, and a reload or a move in the history
//     that lands outside the rule is blanked too (landed); the cookie's path
//     keeps it signed out all the same.
//   - A link a person clicks to another page goes to the browser: the link
//     script sends it to the app, for the person's own click alone (a
//     trusted event), tagged with a token the page's scripts do not see.
//     A window a person's gesture asks for opens in the browser too, and a
//     script's opens nothing.
//
// ArtifactWeb holds the sign-in, the rule and the order of the native
// calls; this is the view and its native side.
type nsgoWeb struct {
	cx *core.Scope
	// gone ends with the window: a native call it never answers ends.
	gone <-chan struct{}
	web  *ArtifactWeb
	// server is the server the view is signed in to, as the view reads it:
	// the view is placed again, with an Access for that server, when it
	// changes.
	server *core.Signal[string]
	// ref is the view placed last, and page the page loaded last, which a
	// view placed again shows. Both belong to the UI thread.
	ref  *core.Ref
	page string
	// open opens a link in the browser: the App's openURL once bound.
	open func(string)
	// token tags the link script's messages.
	token string
}

// newNSGoWeb is the web view of the window cx shows.
func newNSGoWeb(cx *core.Scope) *nsgoWeb {
	w := &nsgoWeb{cx: cx, gone: cx.Context().Done(), server: core.NewSignal(cx, ""), token: webToken()}
	w.web = NewArtifactWeb(nsgoNative{w}, func(what string, err error) { slog.Warn(what, "err", err) })
	return w
}

// webToken is a token no page can guess.
func webToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// bindApp opens the links people click with the App.
func (w *nsgoWeb) bindApp(a *App) { w.open = a.openURL }

// Show signs the view in to server and loads page, off the UI thread.
func (w *nsgoWeb) Show(page, server, token string) error {
	if err := w.web.Show(page, server, token); err != nil {
		return err
	}
	w.server.Set(w.web.signedServer())
	return nil
}

// SignOut deletes the sign-in cookies and blanks the view.
func (w *nsgoWeb) SignOut() {
	w.web.SignOut()
	w.server.Set("")
}

// View is the web view, held to the server it is signed in to.
func (w *nsgoWeb) View(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		cx.ProvideAccess(artifactAccess{server: w.server.Get()})
		ref := &core.Ref{}
		w.ref = ref
		src := core.WebSource{}
		if w.page != "" {
			src = core.WebSrc(w.page)
		}
		return core.WebView{Source: src, Ref: ref, Label: "Artifact page", TestID: "artifact-webview", Style: ui.FillRest,
			InjectedJavaScriptBeforeContent: linkScript(w.token),
			// The server's sandbox gives its pages an opaque origin: the
			// token, not the origin, tells the link script's messages.
			MessageOrigins:          []string{"*"},
			OnLoadStart:             w.landed,
			OnNavigationStateChange: w.landed,
			OnOpenWindow:            w.popup,
			OnMessage:               w.message,
		}
	})
}

// load loads page in the view placed, or in the next one placed. It runs
// on the UI thread.
func (w *nsgoWeb) load(page string) {
	w.page = page
	if w.ref != nil {
		w.ref.Load(core.WebSrc(page))
	}
}

// landed is told of each page the view starts loading or shows: one
// outside the rule is blanked at once, on the UI thread, before any load
// asked for after it (ArtifactWeb.Committed).
func (w *nsgoWeb) landed(nav core.WebNavigation) {
	if nav.URL != "" && w.web.Outside(nav.URL) {
		w.load("about:blank")
	}
}

// popup opens a window a person's gesture asked for in the browser.
func (w *nsgoWeb) popup(req core.WebWindowRequest) {
	if ArtifactPopup(req.URL, req.UserInitiated) {
		w.openLink(req.URL)
	}
}

// linkTag starts what the link script sends: its token follows, then the
// address.
const linkTag = "pocket-open:"

// message opens in the browser a link the person clicked, as the link
// script tells it; anything else a page posts is dropped.
func (w *nsgoWeb) message(data string) {
	target, ok := strings.CutPrefix(data, linkTag+w.token+":")
	if !ok {
		return
	}
	if w.web.Navigate(target, true) == NavigationExternal {
		w.openLink(target)
	}
}

// openLink opens u in the browser. The page's message and window request
// arrive in the view's owner, and NSGo holds OpenURL to the Access of the
// owner it runs in, which artifactAccess is there: it lets the view load
// pages and nothing else, so the link opens from the window's own scope,
// after the frame.
func (w *nsgoWeb) openLink(u string) {
	w.cx.Post(func() {
		if w.open != nil {
			w.open(u)
			return
		}
		w.cx.OpenURL(u, nil)
	})
}

// linkScript runs in each page before its own scripts. A person's click
// on a link to anything but an /a/ page of the page's own server is sent
// to the app, tagged with token, and goes nowhere in the view; the view's
// Access refuses the rest. It keeps the bridge it found, and String, which
// the bridge calls, out of the page's reach, so a page's script cannot
// read the token on its way out.
func linkScript(token string) string {
	return `(function () {
  var bridge = window.nsgo;
  if (!bridge || typeof bridge.postMessage !== "function" || window.top !== window) return;
  var send = bridge.postMessage.bind(bridge), tag = "` + linkTag + token + `:";
  try { Object.defineProperty(window, "String", { value: String, writable: false, configurable: false }); } catch (e) {}
  var closest = Element.prototype.closest, protocol = location.protocol, host = location.host;
  window.addEventListener("click", function (e) {
    if (!e.isTrusted) return;
    var t = e.target;
    if (t && t.nodeType !== 1) t = t.parentElement;
    var a = t ? closest.call(t, "a[href]") : null;
    if (!a) return;
    var url = a.href;
    if (typeof url !== "string" || !/^https?:/i.test(url)) return;
    if (a.protocol === protocol && a.host === host && a.pathname.indexOf("/a/") === 0) return;
    e.preventDefault();
    send(tag + url);
  }, true);
})();`
}

// artifactAccess holds the view to server: its pages may go to the
// server's host and to about: pages, and the app may load only the
// server's /a/ pages and about:blank in it. It reads only what it was
// made with, as an Access must.
type artifactAccess struct{ server string }

func (x artifactAccess) Allows(req core.AccessRequest) bool {
	return req.Permission == core.AccessWebView && (req.Method == "" || req.Method == "GET") &&
		ArtifactNavigation(x.server, req.Resource, false) == NavigationAllow
}

func (x artifactAccess) WebHosts() []string {
	c, err := ArtifactCookie(x.server, "")
	if x.server == "" || err != nil {
		return nil
	}
	return []string{c.Domain}
}

func (x artifactAccess) WebSchemes() []string { return []string{"about"} }

// nsgoNative is NSGo's web view and cookie store as ArtifactWeb uses
// them: each call runs on the UI thread and waits there for its answer.
type nsgoNative struct{ w *nsgoWeb }

// cookieGone is the Expires that removes a cookie.
var cookieGone = time.Unix(1, 0)

func (n nsgoNative) SetCookie(c WebCookie) error {
	return n.w.call(func(done func(error)) {
		n.w.cx.SetWebCookies([]core.WebCookie{{Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path,
			Secure: c.Secure, HTTPOnly: true, SameSite: core.WebSameSiteLax}}, done)
	})
}

func (n nsgoNative) DeleteCookie(c WebCookie) error {
	return n.w.call(func(done func(error)) {
		n.w.cx.SetWebCookies([]core.WebCookie{{Name: c.Name, Domain: c.Domain, Path: c.Path,
			Secure: c.Secure, HTTPOnly: true, SameSite: core.WebSameSiteLax, Expires: cookieGone}}, done)
	})
}

func (n nsgoNative) Load(page string) error {
	return n.w.call(func(done func(error)) {
		n.w.load(page)
		done(nil)
	})
}

// errWindowGone is a native call the closed window never answered.
var errWindowGone = errors.New("the window is gone")

// call runs fn on the UI thread and waits for the answer it gives done.
// It must not run on the UI thread.
func (w *nsgoWeb) call(fn func(done func(error))) error {
	answer := make(chan error, 1)
	w.cx.Post(func() {
		fn(func(err error) {
			select {
			case answer <- err:
			default:
			}
		})
	})
	select {
	case err := <-answer:
		return err
	case <-w.gone:
		return errWindowGone
	}
}
