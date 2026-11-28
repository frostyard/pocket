package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
)

// transcript is the conversation pane's state.
type transcript struct {
	find sessionFind

	items  []item
	search []string
	// view is the view items were built from: another one, or another Rev,
	// means the stored rows must be built again.
	view *pocket.View
	rev  int
	live int
	// calls holds where each folded call sits, so a live update refreshes
	// the calls without reading the stored rows. It is built with them.
	calls []callPos
	// open holds what the person opened: tool groups, calls, thoughts.
	open map[string]bool
	// closed holds what the person closed that opens by itself.
	closed  map[string]bool
	earlier bool
}

// itemKind says what a transcript row shows.
type itemKind int

const (
	itemUser itemKind = iota
	itemReport
	itemText
	itemThinking
	itemTools
	itemError
	itemNote
	itemCompaction
	itemShell
	itemLive
	itemEarlier
	itemTurnNote
)

// item is one row of the transcript.
type item struct {
	kind  itemKind
	key   string
	entry *pocket.Entry
	text  string
	// md is the Markdown the row renders: text with its desk ids linked.
	// text stays what search, titles and the first line read.
	md    string
	calls []call
	at    time.Time
}

// call is a tool call with what came of it.
type call struct {
	block  pocket.Block
	result *pocket.Entry
	slot   *pocket.ToolSlot
	asked  *pocket.Approval
	at     time.Time
}

// callPos is where one folded call sits in the rows.
type callPos struct{ item, call int }

// viewChanged rebuilds the rows when the view's entries changed, and
// otherwise refreshes only what a live update can change.
func (tr *transcript) viewChanged(a *App) {
	v := a.view
	if v == tr.view && v.Rev == tr.rev && v.LiveRev == tr.live && tr.items != nil {
		return
	}
	if v == tr.view && v.Rev == tr.rev && tr.items != nil {
		// Only live state moved: a streaming delta changes no stored row.
		tr.live = v.LiveRev
		tr.refreshLive(v)
		return
	}
	tr.view, tr.rev, tr.live = v, v.Rev, v.LiveRev
	tr.items = buildItems(v)
	tr.calls = callPositions(tr.items)
	tr.search = nil
}

// callPositions lists where the folded calls of items sit.
func callPositions(items []item) []callPos {
	var out []callPos
	for i := range items {
		for j := range items[i].calls {
			out = append(out, callPos{item: i, call: j})
		}
	}
	return out
}

// refreshLive updates the live state the rows hold: every call's slot and the
// approval waiting for it, and the live row at the end. It changes the rows in
// place, so the stored rows and the search over them stay as they are.
func (tr *transcript) refreshLive(v *pocket.View) {
	// A slot and an approval are new pointers on each update, so the rows
	// must point at the current ones.
	none := len(v.Live.Tools) == 0 && len(v.Approvals) == 0
	for _, p := range tr.calls {
		cl := &tr.items[p.item].calls[p.call]
		if none {
			cl.slot, cl.asked = nil, nil
			continue
		}
		cl.slot, cl.asked = v.Slot(cl.block.ID), v.ApprovalFor(cl.block.ID)
	}
	busy := v.Live.Busy || v.Live.Limit != nil
	live := len(tr.items) > 0 && tr.items[len(tr.items)-1].kind == itemLive
	switch {
	case busy && !live:
		tr.items = append(tr.items, item{kind: itemLive, key: "live"})
		if tr.search != nil {
			tr.search = append(tr.search, "")
		}
	case !busy && live:
		tr.items = tr.items[:len(tr.items)-1]
		if n := len(tr.search); n > 0 {
			tr.search = tr.search[:n-1]
		}
	}
}

// buildItems flattens a view into rows: each assistant message's text and
// thoughts as rows of their own, and runs of tool calls folded together
// across messages, as a turn's activity.
func buildItems(v *pocket.View) []item {
	results := v.Results()
	var items []item
	if _, missing := v.Earliest(); missing {
		items = append(items, item{kind: itemEarlier, key: "earlier"})
	}
	var group *item
	flush := func() {
		if group != nil {
			items = append(items, *group)
			group = nil
		}
	}
	addCall := func(e *pocket.Entry, b pocket.Block) {
		if group == nil {
			group = &item{kind: itemTools, key: fmt.Sprintf("g:%d:%s", e.ID, b.ID), entry: e, at: e.At.Time()}
		}
		group.calls = append(group.calls, call{block: b, result: results[b.ID], slot: v.Slot(b.ID), asked: v.ApprovalFor(b.ID), at: e.At.Time()})
	}
	for _, e := range v.Rows() {
		switch e.Kind {
		case "user":
			flush()
			kind := itemUser
			if isReport(e.Text) {
				kind = itemReport
			}
			items = append(items, item{kind: kind, key: fmt.Sprintf("u:%d", e.ID), entry: e, text: e.Text, md: linkDeskIDs(e.Text), at: e.At.Time()})
		case "assistant":
			for i, b := range e.Blocks {
				switch b.Type {
				case "toolCall":
					addCall(e, b)
				case "thinking":
					if strings.TrimSpace(b.Text) == "" && !b.Redacted {
						continue
					}
					flush()
					items = append(items, item{kind: itemThinking, key: fmt.Sprintf("k:%d:%d", e.ID, i), entry: e, text: b.Text})
				case "text":
					if strings.TrimSpace(b.Text) == "" {
						continue
					}
					flush()
					items = append(items, item{kind: itemText, key: fmt.Sprintf("t:%d:%d", e.ID, i), entry: e, text: b.Text, md: linkDeskIDs(b.Text), at: e.At.Time()})
				}
			}
			if e.Error != "" || e.StopReason == "error" {
				flush()
				items = append(items, item{kind: itemError, key: fmt.Sprintf("x:%d", e.ID), entry: e, text: firstNonEmpty(e.Error, "The model stopped with an error.")})
			}
			if e.StopReason == "aborted" {
				flush()
				items = append(items, item{kind: itemNote, key: fmt.Sprintf("n:%d", e.ID), entry: e, text: "Stopped"})
			}
		case "note":
			flush()
			items = append(items, item{kind: itemNote, key: fmt.Sprintf("n:%d", e.ID), entry: e, text: e.Text})
		case "turnNote":
			// A row of its own ends the run of calls, as every row that is not
			// an answer does in the web app's itemsOf (web/turns.js).
			flush()
			items = append(items, item{kind: itemTurnNote, key: fmt.Sprintf("tn:%d", e.ID), entry: e, text: e.Text, at: e.At.Time()})
		case "compaction":
			flush()
			items = append(items, item{kind: itemCompaction, key: fmt.Sprintf("c:%d", e.ID), entry: e, text: e.Summary, md: linkDeskIDs(e.Summary)})
		case "reset":
			flush()
			items = append(items, item{kind: itemNote, key: fmt.Sprintf("r:%d", e.ID), entry: e, text: firstNonEmpty(e.Text, "Context reset")})
		case "shell", "command":
			flush()
			items = append(items, item{kind: itemShell, key: fmt.Sprintf("sh:%d", e.ID), entry: e})
		case "fromPi":
			flush()
			items = append(items, item{kind: itemNote, key: fmt.Sprintf("p:%d", e.ID), entry: e, text: "Continued from Pi in the terminal: " + e.Title})
		}
	}
	flush()
	if v.Live.Busy || v.Live.Limit != nil {
		items = append(items, item{kind: itemLive, key: "live"})
	}
	return items
}

// isReport tells a message that a machine wrote into the conversation: a
// subagent's answer, a desk or shift note.
func isReport(text string) bool {
	for _, p := range []string{"[subagent ", "[desk]", "[shift]", "[plan-consult", "[linked ", "[from "} {
		if strings.HasPrefix(text, p) {
			return true
		}
	}
	return false
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if strings.TrimSpace(x) != "" {
			return x
		}
	}
	return ""
}

// loadEarlier loads the rows before the first one the view holds.
func (a *App) loadEarlier() {
	before, missing := a.view.Earliest()
	if !missing || a.tr.earlier {
		return
	}
	a.tr.earlier = true
	id, view := a.current, a.view
	var got []pocket.Entry
	a.request("Loading earlier messages", func(ctx context.Context, cl *pocket.Client) error {
		var err error
		got, err = cl.Context(ctx, id, before, 60)
		return err
	}, func(err error) {
		if id != a.current || a.view != view {
			return
		}
		a.tr.earlier = false
		if err != nil {
			return
		}
		a.view.AddEarlier(got)
		a.tr.viewChanged(a)
	})
}

// author returns the name and whether it is the person themself.
func (a *App) author(e *pocket.Entry) (string, bool) {
	me := ""
	if a.hello != nil {
		me = a.hello.User.Name
	}
	if e.From != "" {
		return e.From, e.From == me
	}
	if a.view.Authors != nil && a.hello != nil {
		if uid := a.view.Authors[fmt.Sprint(e.ID)]; uid != "" {
			for _, u := range a.hello.Users {
				if u.ID == uid {
					return u.Name, uid == a.hello.User.ID
				}
			}
		}
	}
	if me == "" {
		me = "You"
	}
	return me, true
}

const attachedMarker = "\n\nAttached files (saved on the server):\n"

// attachments lists the files a person's message carried: those its text says
// were saved on the server, written there by older servers, and then the file
// names the server records with the message. A recorded file that the text
// already named, by its path or by its base name, counts once; within one
// list, only the same path is a repeat. Names keep their case: Report.pdf
// and report.pdf are 2 files.
func attachments(e *pocket.Entry, legacy string) []string {
	var files []string
	paths, legacyBases := map[string]bool{}, map[string]bool{}
	for _, f := range strings.Split(legacy, "\n") {
		f = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(f), "- "))
		if f == "" || paths[f] {
			continue
		}
		paths[f], legacyBases[baseName(f)] = true, true
		files = append(files, f)
	}
	if e != nil {
		for _, f := range e.Files {
			f = strings.TrimSpace(f)
			if f == "" || paths[f] || legacyBases[baseName(f)] {
				continue
			}
			paths[f] = true
			files = append(files, f)
		}
	}
	return files
}

func chevronFor(open bool) string {
	if open {
		return "pan-down"
	}
	return "pan-end"
}

func (it *item) duration() time.Duration {
	if len(it.calls) == 0 {
		return 0
	}
	start := it.calls[0].at
	var end time.Time
	for _, cl := range it.calls {
		if cl.result != nil && cl.result.At.Time().After(end) {
			end = cl.result.At.Time()
		}
	}
	if start.IsZero() || end.IsZero() {
		return 0
	}
	return end.Sub(start)
}

// toolsTitle says what a run of calls did: "bash ×3, read ×2".
func toolsTitle(calls []call) string {
	if len(calls) == 1 {
		return toolLine(calls[0].block)
	}
	counts := map[string]int{}
	var order []string
	for _, cl := range calls {
		n := cl.block.Name
		if counts[n] == 0 {
			order = append(order, n)
		}
		counts[n]++
	}
	parts := make([]string, 0, len(order))
	for _, n := range order {
		if counts[n] > 1 {
			parts = append(parts, fmt.Sprintf("%s ×%d", n, counts[n]))
		} else {
			parts = append(parts, n)
		}
	}
	return fmt.Sprintf("%d tools · %s", len(calls), strings.Join(parts, ", "))
}

// toolLine says one call in a line: its name and what it works on.
func toolLine(b pocket.Block) string {
	if s := toolSubject(b); s != "" {
		return b.Name + " · " + truncate(firstLine(s), 120)
	}
	return b.Name
}

// toolSubject picks the argument that says what a call works on.
func toolSubject(b pocket.Block) string {
	for _, k := range []string{"command", "path", "file_path", "pattern", "query", "url", "name", "agent", "task", "description"} {
		if v, ok := b.Args[k].(string); ok && v != "" {
			return v
		}
	}
	keys := make([]string, 0, len(b.Args))
	for k := range b.Args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v, ok := b.Args[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

func toolIcon(name string) string {
	switch name {
	case "bash", "background", "shell":
		return "pocket-terminal"
	case "read", "ls", "view":
		return "text-x-generic"
	case "edit", "write", "multi_edit":
		return "pocket-diff"
	case "grep", "find", "glob", "search", "tool_search":
		return "edit-find"
	case "subagent", "team_delegate", "team_work":
		return "pocket-subagents"
	case "ask":
		return "pocket-question"
	case "team_message", "desk":
		return "pocket-desk"
	case "browser", "web_fetch", "fetch":
		return "link"
	}
	return "pocket-tool"
}

func callState(cl call) stepState {
	switch {
	case cl.asked != nil:
		return stepHeld
	case cl.result != nil && cl.result.IsError:
		return stepFailed
	case cl.result != nil:
		return stepDone
	case cl.slot != nil:
		switch cl.slot.Status {
		case "running", "waiting", "sleeping":
			return stepRunning
		default:
			return stepQueued
		}
	}
	return stepDone
}

// diffOf reads the diff an edit's result carries in its details.
func diffOf(details json.RawMessage) string {
	if len(details) == 0 {
		return ""
	}
	var d struct {
		Diff string `json:"diff"`
	}
	if json.Unmarshal(details, &d) != nil {
		return ""
	}
	return d.Diff
}

// streamingText reports whether the message being written ends in text,
// which shows that Pi is at work without a label.
func (a *App) streamingText(blocks []pocket.Block) bool {
	return len(blocks) > 0 && blocks[len(blocks)-1].Type == "text"
}

// callShown reports whether a stored row already shows a call.
func (a *App) callShown(id string) bool {
	for _, it := range a.tr.items {
		for _, cl := range it.calls {
			if cl.block.ID == id {
				return true
			}
		}
	}
	return false
}

func (a *App) workingLabel() string {
	n := 0
	for _, s := range a.view.Subagents {
		if s.Busy {
			n++
		}
	}
	switch {
	case n == 1:
		return "Working, with 1 subagent…"
	case n > 1:
		return fmt.Sprintf("Working, with %d subagents…", n)
	}
	return "Working…"
}

func clock(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	t = t.Local()
	now := time.Now()
	if t.YearDay() == now.YearDay() && t.Year() == now.Year() {
		return t.Format("15:04")
	}
	if now.Sub(t) < 6*24*time.Hour {
		return t.Format("Mon 15:04")
	}
	return t.Format("Jan 2")
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	line, _, _ := strings.Cut(s, "\n")
	return line
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) conversationPane(cx *core.Scope) core.Node { return notPorted("conversationPane") }
