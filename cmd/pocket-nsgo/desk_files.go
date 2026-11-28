package main

import (
	"context"
	"regexp"
	"strings"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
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

// deskFileButtons are a button for each Desk file a text names, which
// opens it read-only; nil when it names none.
func (a *App) deskFileButtons(cx *core.Scope, text string) core.Node {
	seen := map[string]bool{}
	var buttons []core.Node
	for _, ref := range deskPathRefs(text) {
		if seen[ref.id] {
			continue
		}
		seen[ref.id] = true
		path := ref.id
		buttons = append(buttons, ui.Tooltip{Text: "Read " + path, Trigger: ui.Button{Text: truncate(path, 34), Label: "Read " + path,
			Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: a.on(func() { a.openDeskFile(path) })}})
	}
	if len(buttons) == 0 {
		return nil
	}
	return wrapRow(buttons...)
}

type deskFile struct {
	path, text    string
	open, loading bool
}

// deskFileReadHeight is the most of the reader's height its text takes.
const deskFileReadHeight = 460

// deskFileDialog is the read-only reader of a Desk Markdown file: its
// path, its text as Markdown with Pocket's links and no images, and Close.
func (a *App) deskFileDialog(cx *core.Scope) core.Node {
	type shown struct {
		Open, Loading bool
		Path, Text    string
	}
	return derive(a, cx, func() shown {
		f := a.deskFile
		if f == nil || !f.open {
			return shown{}
		}
		return shown{Open: true, Loading: f.loading, Path: f.path, Text: f.text}
	}, func(cx *core.Scope, v shown) core.Node {
		if !v.Open {
			return nil
		}
		f := a.deskFile
		closeFile := func() {
			if a.deskFile == f && f != nil {
				f.open = false
			}
			a.changed()
		}
		content := muted(cx, "Reading…")
		if !v.Loading {
			// The server sends only .md; an image shows its description,
			// never what its address holds.
			content = ui.TextView{Markdown: linkDeskPaths(v.Text), Selectable: true, OnLinkPress: a.mdLink,
				RenderImage: func(_ *core.Scope, img textview.Image) core.Node { return caption(img.Alt) }}
		}
		return ui.Dialog{TestID: "desk-file", Title: v.Path, Label: v.Path, Open: func() bool { return true }, StyleFunc: workspaceui.DialogPanel(cx),
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					closeFile()
				}
			},
			Children: []core.Node{ui.ScrollView{Style: core.Style{MaxHeight: core.Pt(deskFileReadHeight)}, Children: []core.Node{content}}},
			Footer:   []core.Node{ui.Button{Text: "Close", Variant: ui.ButtonSecondary, OnPress: closeFile}}}
	})
}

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
