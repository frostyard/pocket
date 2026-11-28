package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
)

type sessionFind struct {
	query, picked string
	open, focus   bool
}
type sessionOperation struct{ busy bool }

func (a *App) sessionOperation(op string) {
	id, view := a.current, a.view
	if id == 0 {
		return
	}
	if a.sessionOp != nil && a.sessionOp.busy {
		a.toast("Wait for the current session operation to finish")
		return
	}
	s := &sessionOperation{busy: true}
	a.sessionOp = s
	var fork int
	var saved bool
	save := a.opts.SaveFile
	a.requestWithin(2*time.Minute, op, func(ctx context.Context, c *pocket.Client) error {
		switch op {
		case "Fork session":
			var err error
			fork, err = c.Fork(ctx, id)
			return err
		case "New context":
			return c.ResetContext(ctx, id)
		case "Export session":
			data, err := c.Export(ctx, id)
			if err != nil {
				return err
			}
			if save == nil {
				return fmt.Errorf("file saving is unavailable")
			}
			saved, err = save(ctx, SaveFileOptions{Name: fmt.Sprintf("session-%d.md", id), Title: "Export session", Filter: "Markdown", Extensions: []string{"md"}}, data)
			return err
		}
		return fmt.Errorf("unknown session operation")
	}, func(err error) {
		if a.sessionOp != s {
			return
		}
		s.busy = false
		if err != nil {
			a.toast(op + ": " + err.Error())
			return
		}
		if op == "Fork session" && fork > 0 {
			if a.view == view && a.current == id {
				a.open(fork)
			} else {
				a.toast(fmt.Sprintf("Fork created: session %d", fork))
			}
		}
		if op == "Export session" && saved {
			a.toast("Session exported")
		}
		if op == "New context" {
			a.toast("New context started")
		}
	})
}

// Search all text represented by a loaded row, including folded calls/results.
func itemSearchText(it item) string {
	text := it.text
	if it.entry != nil {
		text += "\n" + strings.Join(it.entry.Files, "\n")
		switch it.kind {
		case itemShell:
			text += "\n" + it.entry.Command + "\n" + it.entry.Output
		case itemTurnNote:
			text += "\n" + it.entry.Source
		}
	}
	for _, call := range it.calls {
		text += "\n" + call.block.Name + "\n" + searchValues(call.block.Args)
		if call.result != nil {
			text += "\n" + call.result.Text + "\n" + call.result.Command + "\n" + call.result.Output
		}
	}

	return strings.ToLower(text)
}

// Values retain literal quotes, operators and newlines; wire metadata is not searchable.
func searchValues(v any) string {
	switch value := v.(type) {
	case string:
		return value
	case map[string]any:
		var parts []string
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			parts = append(parts, searchValues(value[key]))
		}
		return strings.Join(parts, "\n")
	case []any:
		var parts []string
		for _, child := range value {
			parts = append(parts, searchValues(child))
		}
		return strings.Join(parts, "\n")
	case nil:
		return ""
	default:
		return fmt.Sprint(value)
	}
}

func (a *App) findMatches() []int {
	q := strings.ToLower(strings.TrimSpace(a.tr.find.query))
	if q == "" {
		return nil
	}
	if a.tr.search == nil || len(a.tr.search) != len(a.tr.items) {
		a.tr.search = make([]string, len(a.tr.items))
		for i, it := range a.tr.items {
			a.tr.search[i] = itemSearchText(it)
		}
	}
	var found []int
	for i, text := range a.tr.search {
		if strings.Contains(text, q) {
			found = append(found, i)
		}
	}
	return found
}

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) sessionToolsMenu(cx *core.Scope) core.Node { return nil }

func (a *App) confirmNewContext() {}

func (a *App) findBar(cx *core.Scope) core.Node { return nil }
