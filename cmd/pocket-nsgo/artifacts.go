package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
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

	fetching map[string]bool
	svgErr   map[string]string
	// shown is the page the web view shows.
	shown string
	// then runs once the list under way is read: what waits for it.
	then []func()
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

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) artifactsPane(cx *core.Scope) core.Node { return notPorted("artifactsPane") }

func (a *App) artifactButtons(cx *core.Scope, ids []string, prefer []int) core.Node { return nil }
