package main

import (
	"context"
	"regexp"
	"strings"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
)

var deskSegment = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)

// deskPath matches desk-web/ask-text.js and the server's file route.
func deskPath(path string) bool {
	if len(path) == 0 || len(path) > 200 || !strings.HasSuffix(path, ".md") {
		return false
	}
	parts := strings.Split(path, "/")
	if len(parts) < 2 {
		return false
	}
	switch parts[0] {
	case "reports", "desk", "plans", "decisions":
	default:
		return false
	}
	for _, part := range parts {
		if !deskSegment.MatchString(part) {
			return false
		}
	}
	return true
}

func deskPathRefs(text string) []artifactRef {
	return textRefs(text, func(word string) string {
		if deskPath(word) {
			return word
		}
		return ""
	})
}

func linkDeskPaths(text string) string {
	var out strings.Builder
	last := 0
	for _, ref := range deskPathRefs(text) {
		out.WriteString(text[last:ref.start])
		if ref.linked {
			out.WriteString("deskfile:" + ref.id)
		} else {
			out.WriteString("[" + text[ref.start:ref.end] + "](deskfile:" + ref.id + ")")
		}
		last = ref.end
	}
	out.WriteString(text[last:])
	return out.String()
}

type deskFile struct {
	path, text    string
	open, loading bool
}

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) deskFileDialog(cx *core.Scope) core.Node { return nil }

// openDeskFile reads a Desk Markdown file and shows it read-only.
func (a *App) openDeskFile(path string) {
	if !deskPath(path) {
		a.toast("Not a Desk Markdown file path")
		return
	}
	f := &deskFile{path: path, open: true, loading: true}
	a.deskFile = f
	client := a.link.client
	var text string
	a.request("Reading Desk file", func(ctx context.Context, c *pocket.Client) error {
		var err error
		text, err = c.DeskFile(ctx, path)
		return err
	}, func(err error) {
		if a.deskFile != f || a.link.client != client {
			return
		}
		f.loading = false
		if err != nil {
			f.open = false
			a.toast("Could not read " + path + ": " + err.Error())
			return
		}
		f.text = text
	})
}
