package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	uidiff "github.com/nsgo-dev/nsgo/ui/diff"

	"github.com/frostyard/pocket/internal/pocket"
)

// transcript is the conversation pane's state.
type transcript struct {
	find sessionFind
	// findText is the find field's text, as the field shows it.
	findText *core.Signal[string]
	// list is the transcript's list, which Find scrolls.
	list *core.Ref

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
	// acts is what the entry actions hold for this visit (entry_actions.go).
	acts *entryActs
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
	// block is the index of a text row's block in its message.
	block int
}

// call is a tool call with what came of it.
type call struct {
	block  pocket.Block
	result *pocket.Entry
	slot   *pocket.ToolSlot
	asked  *pocket.Approval
	at     time.Time
	// entry is the message that made the call; 0 for a live one.
	entry int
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
		group.calls = append(group.calls, call{block: b, result: results[b.ID], slot: v.Slot(b.ID), asked: v.ApprovalFor(b.ID), at: e.At.Time(), entry: e.ID})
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
					items = append(items, item{kind: itemText, key: fmt.Sprintf("t:%d:%d", e.ID, i), entry: e, text: b.Text, md: linkDeskIDs(b.Text), at: e.At.Time(), block: i})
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
		n := callKind(cl.block)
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
		return callName(b) + " · " + truncate(firstLine(s), 120)
	}
	return callName(b)
}

// toolSubject picks the argument that says what a call works on.
func toolSubject(b pocket.Block) string {
	if b.Name == "team_memory" {
		return memorySubject(b)
	}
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
	case "team_memory":
		return "pocket-lesson"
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

// The transcript's geometry: the widest a row reads, the line that marks
// the row Find chose, an icon's size and a small mark's.
const (
	readingWidth core.Points = 860
	pickedBorder core.Points = 2
	trIconSize   core.Points = 16
	trMarkSize   core.Points = 14
	avatarSize   core.Points = 28
	// The most a box of code, of output or of a diff shows before it
	// scrolls.
	commandHeight core.Points = 200
	shellHeight   core.Points = 240
	outputHeight  core.Points = 320
	diffHeight    core.Points = 360
	// diffSeparator is the height of the diff view's heads and separators.
	diffSeparator core.Points = 32
)

// liveFade is how long each character of a reply takes to show.
const liveFade = 300 * time.Millisecond

// rows are the transcript's rows for the view shown, built again only when
// the view's entries changed (viewChanged): a view reads them to follow
// every change.
func (a *App) rows() []item {
	a.revision()
	if a.view == nil {
		return nil
	}
	tr := &a.tr
	tr.viewChanged(a)
	if tr.open == nil {
		tr.open, tr.closed = map[string]bool{}, map[string]bool{}
	}
	return tr.items
}

// conversationPane is the middle pane while a session is open: Find, the
// transcript, then what waits and the composer.
func (a *App) conversationPane(cx *core.Scope) core.Node {
	ref := &core.Ref{}
	return core.View{Style: ui.FillRest, StyleFunc: ui.Filled(ui.ColorsOf(cx).Background), Children: []core.Node{
		a.findBar(cx),
		derive(a, cx, func() bool { return a.loading == a.current && len(a.rows()) == 0 }, func(cx *core.Scope, opening bool) core.Node {
			if opening {
				return core.View{TestID: "transcript-opening", Style: ui.FillRest.Merge(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: workspaceui.SpaceS}),
					Children: []core.Node{ui.Spinner{Size: trMarkSize}, muted(cx, "Opening the session…")}}
			}
			return a.transcriptList(cx, ref)
		}),
		a.approvalsDock(cx),
		a.queueDock(cx),
		a.subagentsPin(cx),
		a.parentPin(cx),
		a.trustBanner(cx),
		a.composerView(cx),
	}}
}

// transcriptList is the transcript: a row per item, keyed by the item's
// key, resting at its end and following it while the person reads there.
func (a *App) transcriptList(cx *core.Scope, ref *core.Ref) core.Node {
	return core.List{
		Ref: ref, TestID: "transcript",
		Count: func() int {
			n := len(a.rows())
			a.tr.list = ref
			return n
		},
		Key: func(i int) any {
			if items := a.tr.items; i < len(items) {
				return items[i].key
			}
			return i
		},
		Row:           a.rowCell,
		EstimatedSize: 64,
		Alignment:     core.ListAlignEnd,
		Gap:           workspaceui.SpaceM,
		Style:         ui.FillRest.Merge(core.Style{Padding: core.Symmetric(workspaceui.SpaceL, workspaceui.SpaceXL)}),
		Empty:         empty(lucide.Sparkle, "A fresh start", "Tell Pi what to do. Enter sends, Shift+Enter starts a new line."),
	}
}

// rowValue is what a row of the transcript shows, as a plain value: the
// row builds again only when it changes, so a streaming update that leaves
// a stored row alone leaves its views alone too. A run of calls and the
// live row derive their own values below it.
type rowValue struct {
	Kind   itemKind
	Key    string
	Picked bool
	Open   bool
	// Text is what a note, an error or a thought says; MD the Markdown a
	// row renders.
	Text, MD     string
	Title, Aside string
	Icon         string
	// Loading is set while earlier messages load.
	Loading bool
	// Entry is the row's message; Fork says "Fork from here" goes under it.
	Entry int
	Fork  bool
	User  userValue
	Shell shellValue
}

// userValue is what a person's message shows.
type userValue struct {
	Name, At string
	Mine     bool
	// Words is the message's Markdown without the files it lists; Text
	// its words as written, which Edit and send again starts from.
	Words, Text string
	Files       []string
	// Entry is the message; Branch says it may be sent again in a new
	// session.
	Entry    int
	Branch   bool
	Pictures []pictureValue
}

// shellValue is what a shell command run in the session shows: Short
// while its output is shortened and not read in full, Busy while it is
// read, Err when that failed, Whole once it is read in full.
type shellValue struct {
	Command, By, Status, Output string
	Entry                       int
	Short, Busy, Whole          bool
	Err                         string
}

// rowCell is the cell of row r: the row, centred at the reading width,
// framed while Find chose it.
func (a *App) rowCell(cx *core.Scope, r core.ListRow) core.Node {
	at := func() *item {
		items := a.rows()
		if i := r.Index(); i >= 0 && i < len(items) {
			return &items[i]
		}
		return nil
	}
	return derive(a, cx, func() rowValue {
		if it := at(); it != nil {
			return a.rowValueOf(it)
		}
		return rowValue{}
	}, func(cx *core.Scope, v rowValue) core.Node {
		inner := core.View{TestID: "row-" + v.Key, Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(readingWidth), MinWidth: core.Pt(0)},
			Children: []core.Node{a.itemView(cx, v, at)}}
		if v.Picked {
			inner.Style = inner.Style.Merge(core.Style{BorderWidth: pickedBorder, Padding: core.All(workspaceui.SpaceXS), CornerRadius: ui.RadiusControl})
			inner.StyleFunc = func() core.Style { return core.Style{BorderColor: ui.ColorsOf(cx).Accent()} }
		}
		return core.View{Style: core.Style{AlignItems: core.AlignCenter}, Children: []core.Node{inner}}
	})
}

// rowValueOf derives what row it shows.
func (a *App) rowValueOf(it *item) rowValue {
	tr := &a.tr
	v := rowValue{Kind: it.kind, Key: it.key, Picked: tr.find.open && tr.find.picked == it.key, Open: tr.open[it.key]}
	switch it.kind {
	case itemEarlier:
		v.Loading = tr.earlier
	case itemUser:
		v.User = a.userValueOf(it)
	case itemReport:
		first, _, _ := strings.Cut(it.text, "\n")
		v.Icon = "pocket-subagents"
		if strings.HasPrefix(it.text, "[desk]") {
			v.Icon = "pocket-desk"
		} else if strings.HasPrefix(it.text, "[shift]") {
			v.Icon = "pocket-night"
		}
		v.Title, v.Aside, v.MD = truncate(first, 140), clock(it.at), it.md
	case itemText:
		v.MD = it.md
		if it.entry != nil && a.mayBranch() && forkable(it) {
			v.Entry, v.Fork = it.entry.ID, true
		}
	case itemCompaction:
		v.MD = it.md
	case itemThinking:
		v.Text, v.Title = it.text, "Thought"
		if it.entry != nil && len(it.text) > 0 {
			v.Title = "Thought · " + truncate(firstLine(it.text), 90)
		}
	case itemError, itemNote:
		v.Text = it.text
	case itemTurnNote:
		v.Text, v.Title = it.text, "Note for Pi from "+firstNonEmpty(it.entry.Source, "an extension")+":"
	case itemShell:
		e := it.entry
		v.Shell = shellValue{Command: firstLine(e.Command), By: e.By, Status: e.Status, Output: e.Output, Entry: e.ID}
		busy, err, full := a.fullState(e.ID)
		switch {
		case full != nil:
			v.Shell.Output, v.Shell.Whole = full.Output, true
		case e.Truncated > 0:
			v.Shell.Short, v.Shell.Busy, v.Shell.Err = true, busy, err
		}
	}
	return v
}

// userValueOf derives what a person's message shows: its author, its
// words, and the files and images it carried.
func (a *App) userValueOf(it *item) userValue {
	name, mine := a.author(it.entry)
	text, legacy, _ := strings.Cut(it.text, attachedMarker)
	words, _, _ := strings.Cut(it.md, attachedMarker)
	u := userValue{Name: name, Mine: mine, At: clock(it.at), Files: attachments(it.entry, legacy)}
	// A message can carry only attachments, with no words of its own.
	if strings.TrimSpace(text) != "" {
		u.Words, u.Text = words, text
	}
	if it.entry != nil {
		u.Entry, u.Branch = it.entry.ID, a.mayBranch()
		u.Pictures = a.picturesOf(it.entry.ID, it.entry.Images)
	}
	return u
}

// itemView draws one row; at finds its item, for the rows that follow
// what changes inside them.
func (a *App) itemView(cx *core.Scope, v rowValue, at func() *item) core.Node {
	switch v.Kind {
	case itemEarlier:
		return a.earlierRow(v)
	case itemUser:
		return a.userRow(cx, v.User)
	case itemReport:
		return a.reportRow(cx, v)
	case itemText:
		if v.Fork {
			return core.View{Style: core.Style{MinWidth: core.Pt(0)}, Children: []core.Node{a.markdown(v.MD), a.forkButton(v.Entry)}}
		}
		return a.markdown(v.MD)
	case itemThinking:
		return a.thinkingRow(cx, v)
	case itemTools:
		key := v.Key
		return a.toolsRow(cx, key, func() []call {
			if it := at(); it != nil && it.key == key {
				return it.calls
			}
			return nil
		})
	case itemError:
		return workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: v.Text}
	case itemNote:
		return noteRow(cx, v.Text)
	case itemTurnNote:
		text := v.Text
		return a.disclosureRow(cx, v.Key, "dialog-information", v.Title, "", v.Open, func(*core.Scope) core.Node {
			return core.Text{Content: text, Style: ui.TypeBody, Selectable: core.SelectableOn}
		})
	case itemCompaction:
		md := v.MD
		return a.disclosureRow(cx, v.Key, "edit-clear-all", "Context compacted", "", v.Open, func(*core.Scope) core.Node { return a.markdown(md) })
	case itemShell:
		return a.shellRow(cx, v.Shell)
	case itemLive:
		return a.liveRow(cx)
	}
	return nil
}

// noteRow is a quiet line across the transcript: a stop, a reset, a
// conversation continued from the terminal.
func noteRow(cx *core.Scope, text string) core.Node {
	rule := func() core.Node {
		return core.View{Style: core.Style{Height: core.Pt(1), FlexGrow: 1}, StyleFunc: ui.Filled(ui.ColorsOf(cx).Border)}
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS}, Children: []core.Node{
		rule(), caption(text), rule(),
	}}
}

// earlierRow loads the messages before the first one shown.
func (a *App) earlierRow(v rowValue) core.Node {
	label := "Show earlier messages"
	if v.Loading {
		label = "Loading…"
	}
	loading := v.Loading
	return core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyCenter}, Children: []core.Node{
		ui.Button{Text: label, Variant: ui.ButtonSecondary, Disabled: func() bool { return loading }, OnPress: a.on(a.loadEarlier)},
	}}
}

// userRow is a person's message: who wrote it and when, its words, and
// the files and images it carried.
func (a *App) userRow(cx *core.Scope, u userValue) core.Node {
	colors, kit := ui.ColorsOf(cx), workspaceui.ColorsOf(cx)
	label := u.Name
	if u.Mine {
		label = u.Name + " (you)"
	}
	head := []core.Node{strong(label)}
	if u.At != "" {
		head = append(head, muted(cx, u.At))
	}
	if u.Branch {
		head = append(head, core.View{Style: core.Style{FlexGrow: 1}}, a.messageActions(u.Entry, u.Text))
	}
	content := []core.Node{row(head...)}
	if u.Words != "" {
		content = append(content, a.markdown(u.Words))
	}
	if len(u.Files) > 0 {
		var pills []core.Node
		for _, f := range u.Files {
			pills = append(pills, iconPill(cx, "mail-attachment", baseName(f), f))
		}
		content = append(content, core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: workspaceui.SpaceXS}, Children: pills})
	}
	if len(u.Pictures) > 0 {
		content = append(content, a.pictures(cx, u.Entry, u.Pictures))
	}
	return core.View{TestID: "user-row", Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: workspaceui.SpaceM, Padding: core.All(workspaceui.SpaceM),
		CornerRadius: ui.RadiusCard, BorderWidth: 1},
		StyleFunc: func() core.Style { return core.Style{Background: kit.Panel(), BorderColor: colors.Border()} },
		Children: []core.Node{
			ui.Avatar{Name: u.Name, Size: avatarSize},
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: workspaceui.SpaceXS}, Children: content},
		}}
}

// iconPill is a file or a count a message carried: an icon and a name in
// a quiet capsule, with the whole path as its tooltip when it has one.
func iconPill(cx *core.Scope, icon, text, path string) core.Node {
	colors, kit := ui.ColorsOf(cx), workspaceui.ColorsOf(cx)
	p := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceXS, Padding: core.Symmetric(workspaceui.SpaceXS/2, workspaceui.SpaceS),
		CornerRadius: ui.RadiusFull, BorderWidth: 1},
		StyleFunc: func() core.Style {
			return core.Style{Background: kit.Fill(workspaceui.Neutral), BorderColor: kit.Line(workspaceui.Neutral)}
		},
		Children: []core.Node{ui.Icon(transcriptIcon(icon), trMarkSize, colors.Muted), caption(text)}}
	if path != "" && path != text {
		return ui.Tooltip{Text: path, Trigger: p}
	}
	return p
}

// reportRow folds a message a machine wrote (a subagent's answer, a desk
// note) to its first line.
func (a *App) reportRow(cx *core.Scope, v rowValue) core.Node {
	md := v.MD
	return a.disclosureRow(cx, v.Key, v.Icon, v.Title, v.Aside, v.Open, func(*core.Scope) core.Node { return a.markdown(md) })
}

// disclosureRow is a quiet line that opens to show body.
func (a *App) disclosureRow(cx *core.Scope, key, icon, title, aside string, open bool, body func(*core.Scope) core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	head := []core.Node{
		ui.Icon(transcriptIcon(chevronFor(open)), trIconSize, colors.Muted),
		ui.Icon(transcriptIcon(icon), trIconSize, colors.Muted),
		core.Text{Content: title, MaxLines: 1, Style: ui.TypeBody.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Muted)},
	}
	if aside != "" {
		head = append(head, muted(cx, aside))
	}
	children := []core.Node{a.headButton(cx, title, open, a.on(func() { a.tr.open[key] = !open }), head)}
	if open {
		children = append(children, core.View{Style: core.Style{Padding: core.Edges{Top: workspaceui.SpaceS, Right: workspaceui.SpaceM, Bottom: workspaceui.SpaceM, Left: workspaceui.SpaceM}},
			Children: []core.Node{body(cx)}})
	}
	return foldFrame(cx, "", children...)
}

// foldFrame is the hairline box a folded row sits in.
func foldFrame(cx *core.Scope, testID string, children ...core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{TestID: testID, Style: core.Style{BorderWidth: 1, CornerRadius: ui.RadiusControl, MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Border()} }, Children: children}
}

// headButton is the line that opens and closes a folded row.
func (a *App) headButton(cx *core.Scope, label string, open bool, press func(), children []core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return base.Button{Label: label, Expanded: func() bool { return open }, OnPress: func(core.PressEvent) { press() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, Padding: core.Symmetric(workspaceui.SpaceXS, workspaceui.SpaceM),
			CornerRadius: ui.RadiusControl, MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style {
			return core.Style{Hover: &core.Style{Background: colors.Hover()}, Active: &core.Style{Background: colors.Pressed()}, FocusVisible: ui.FocusRing(cx, -2)}
		},
		Children: children}
}

// thinkingRow is a thought, folded to its first line.
func (a *App) thinkingRow(cx *core.Scope, v rowValue) core.Node {
	text := v.Text
	return a.disclosureRow(cx, v.Key, "pocket-thinking", v.Title, "", v.Open, func(cx *core.Scope) core.Node {
		return core.Text{Content: text, Style: ui.TypeBody, StyleFunc: ui.Colored(ui.ColorsOf(cx).Muted), Selectable: core.SelectableOn}
	})
}

// shimmer is text that breathes while Pi works.
func shimmer(text string) core.Node {
	return chat.Shimmer{Text: func() string { return text }, Size: ui.TypeBody.FontSize}
}

// toolsShape is the frame of a run of calls: which calls, and whether it
// is open.
type toolsShape struct {
	IDs  []string
	Open bool
}

// toolsHead is the line that says what a run of calls did.
type toolsHead struct {
	Title                    string
	Running, Failed, Waiting int
	Duration                 string
	Open                     bool
}

// toolsRow draws a run of tool calls: one line that says what ran, which
// opens to list each call, and each call opens to show what came of it. A
// run at work, or one waiting for the person, shows its calls.
func (a *App) toolsRow(cx *core.Scope, key string, calls func() []call) core.Node {
	head := func() toolsHead {
		cs := calls()
		h := toolsHead{Title: toolsTitle(cs)}
		for _, cl := range cs {
			switch callState(cl) {
			case stepRunning, stepQueued:
				h.Running++
			case stepFailed:
				h.Failed++
			case stepHeld:
				h.Waiting++
			}
		}
		auto := (h.Running > 0 || h.Waiting > 0) && !a.tr.closed[key]
		h.Open = a.tr.open[key] || auto
		if d := (&item{calls: cs}).duration(); d > time.Second && h.Running == 0 {
			h.Duration = shortDuration(d)
		}
		return h
	}
	callAt := func(id string) func() *call {
		return func() *call {
			cs := calls()
			for i := range cs {
				if cs[i].block.ID == id {
					return &cs[i]
				}
			}
			return nil
		}
	}
	return derive(a, cx, func() toolsShape {
		cs := calls()
		s := toolsShape{IDs: make([]string, len(cs))}
		for i, cl := range cs {
			s.IDs[i] = cl.block.ID
		}
		if len(cs) > 1 {
			s.Open = head().Open
		}
		return s
	}, func(cx *core.Scope, s toolsShape) core.Node {
		switch len(s.IDs) {
		case 0:
			return nil
		case 1:
			return core.View{TestID: "tools-" + key, Style: core.Style{BorderWidth: 1, CornerRadius: ui.RadiusControl, Padding: core.Symmetric(workspaceui.SpaceXS/2, workspaceui.SpaceXS), MinWidth: core.Pt(0)},
				StyleFunc: func() core.Style { return core.Style{BorderColor: ui.ColorsOf(cx).Border()} },
				Children:  []core.Node{a.callRow(cx, s.IDs[0], callAt(s.IDs[0]))}}
		}
		children := []core.Node{derive(a, cx, head, func(cx *core.Scope, h toolsHead) core.Node {
			colors := ui.ColorsOf(cx)
			line := []core.Node{
				ui.Icon(transcriptIcon(chevronFor(h.Open)), trIconSize, colors.Muted),
				ui.Icon(transcriptIcon("pocket-tool"), trIconSize, colors.Muted),
				core.Text{Content: h.Title, MaxLines: 1, Style: ui.TypeBody.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Muted)},
			}
			switch {
			case h.Waiting > 0:
				line = append(line, pill("waiting for you", workspaceui.Warning))
			case h.Running > 0:
				line = append(line, ui.Spinner{Size: trMarkSize})
			case h.Failed > 0:
				line = append(line, pill(fmt.Sprintf("%d failed", h.Failed), workspaceui.Danger))
			}
			if h.Duration != "" {
				line = append(line, muted(cx, h.Duration))
			}
			open := h.Open
			return a.headButton(cx, h.Title, open, a.on(func() {
				a.tr.open[key], a.tr.closed[key] = !open, open
			}), line)
		})}
		if s.Open {
			var rows []core.Node
			for _, id := range s.IDs {
				rows = append(rows, a.callRow(cx, id, callAt(id)))
			}
			children = append(children, core.View{Style: core.Style{Padding: core.Edges{Right: workspaceui.SpaceS, Bottom: workspaceui.SpaceS, Left: workspaceui.SpaceS}}, Children: rows})
		}
		return foldFrame(cx, "tools-"+key, children...)
	})
}

// shortDuration says how long a run took: "8s", "1m 03s", "2h 05m".
func shortDuration(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm %02ds", s/60, s%60)
	}
	return fmt.Sprintf("%dh %02dm", s/3600, s%3600/60)
}

// callValue is what one call shows: its line, and, open, what it ran and
// what came of it.
type callValue struct {
	Found               bool
	Name, Subject, Line string
	Icon                string
	State               stepState
	Open                bool
	// Code is the command or the arguments; Diff and Path an edit's diff;
	// Output what came of the call.
	Code       string
	Diff, Path string
	Output     string
	// CodeWhole and OutputWhole say Show all read them in full: they
	// show whole, where a preview keeps the start and the end.
	CodeWhole, OutputWhole bool
	// Read lists the entries to read in full while the view sent the call
	// or its result shortened; Busy while they are read, Err when that
	// failed.
	Read []int
	Busy bool
	Err  string
}

// callRow is one call: a line that opens to show the command and what
// came of it.
func (a *App) callRow(cx *core.Scope, id string, get func() *call) core.Node {
	key := "call:" + id
	return derive(a, cx, func() callValue {
		cl := get()
		if cl == nil {
			return callValue{}
		}
		// What the view sent shortened shows whole once read in full.
		b, result, read, busy, err := a.callInFull(*cl)
		v := callValue{Found: true, Name: callName(b), Line: toolLine(b), Icon: toolIcon(b.Name), State: callState(*cl), Open: a.tr.open[key]}
		if s := toolSubject(b); s != "" {
			v.Subject = truncate(firstLine(s), 140)
		}
		if !v.Open {
			return v
		}
		v.Read, v.Busy, v.Err = read, busy, err
		readInFull := func(entry int) bool { _, _, full := a.fullState(entry); return entry != 0 && full != nil }
		v.CodeWhole = len(cl.block.Clipped) > 0 && readInFull(cl.entry)
		if cmd, ok := b.Args["command"].(string); ok && strings.Contains(cmd, "\n") {
			v.Code = cmd
		} else if len(b.Args) > 0 && (toolSubject(b) == "" || len(cl.block.Clipped) > 0) {
			// Arguments the view shortened show, shortened or whole.
			js, _ := json.MarshalIndent(b.Args, "", "  ")
			v.Code = string(js)
		}
		switch {
		case result != nil:
			v.OutputWhole = cl.result != nil && cl.result.Clipped > 0 && readInFull(cl.result.ID)
			if diff := diffOf(result.Details); diff != "" {
				v.Diff, v.Path = diff, firstNonEmpty(stringArg(b, "path"), stringArg(b, "file_path"))
			} else if strings.TrimSpace(result.Text) != "" {
				v.Output = result.Text
			}
		case cl.slot != nil && cl.slot.Output != "":
			v.Output = cl.slot.Output
		}
		return v
	}, func(cx *core.Scope, v callValue) core.Node {
		if !v.Found {
			return nil
		}
		colors := ui.ColorsOf(cx)
		subject := core.Node(core.View{Style: core.Style{FlexGrow: 1}})
		if v.Subject != "" {
			subject = core.Text{Content: v.Subject, MaxLines: 1, Style: ui.TypeBody.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Muted)}
		}
		line := []core.Node{
			ui.Icon(transcriptIcon(v.Icon), trIconSize, colors.Muted),
			core.Text{Content: v.Name, MaxLines: 1, Style: ui.TypeCode.Merge(core.Style{FlexShrink: 0})},
			subject,
			callStatus(cx, v.State),
		}
		open := v.Open
		children := []core.Node{a.headButton(cx, v.Line, open, a.on(func() { a.tr.open[key] = !open }), line)}
		if open {
			var body []core.Node
			if v.Code != "" {
				body = append(body, codeBox(cx, v.Code, commandHeight, v.CodeWhole))
			}
			switch {
			case v.Diff != "":
				body = append(body, diffBox(cx, v.Path, v.Diff, v.OutputWhole))
			case v.Output != "":
				body = append(body, codeBox(cx, v.Output, outputHeight, v.OutputWhole))
			}
			if len(v.Read) > 0 {
				read := v.Read
				body = append(body, a.showAll(cx, "show-all-"+key, v.Busy, v.Err, func() { a.readFull(read...) }))
			}
			if len(body) > 0 {
				children = append(children, core.View{Style: core.Style{Gap: workspaceui.SpaceS,
					Padding: core.Edges{Top: workspaceui.SpaceXS, Right: workspaceui.SpaceS, Bottom: workspaceui.SpaceS, Left: workspaceui.SpaceXL + workspaceui.SpaceXS}}, Children: body})
			}
		}
		return core.View{TestID: key, Style: core.Style{MinWidth: core.Pt(0)}, Children: children}
	})
}

// stringArg is a call's argument k when it is text.
func stringArg(b pocket.Block, k string) string {
	s, _ := b.Args[k].(string)
	return s
}

// callStatus marks where a call stands: queued, at work, waiting for the
// person, done or failed.
func callStatus(cx *core.Scope, s stepState) core.Node {
	colors := ui.ColorsOf(cx)
	switch s {
	case stepRunning:
		return ui.Spinner{Size: trMarkSize, Label: "running"}
	case stepQueued:
		return ui.Icon(lucide.Circle, trMarkSize, colors.Muted)
	case stepHeld:
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceXS}, Children: []core.Node{
			ui.Icon(lucide.Hand, trMarkSize, colors.Warn), toned(cx, "waiting", workspaceui.Warning),
		}}
	case stepFailed:
		return ui.Icon(lucide.X, trMarkSize, colors.Danger)
	case stepSkipped:
		return ui.Icon(lucide.Minus, trMarkSize, colors.Muted)
	}
	return ui.Icon(lucide.Check, trMarkSize, colors.Up)
}

// clipText keeps the start and the end of a long text.
func clipText(text string) string {
	text = strings.TrimRight(text, "\n")
	if len(text) > 20000 {
		text = text[:10000] + "\n…\n" + text[len(text)-10000:]
	}
	return text
}

// codeBox shows text in the code face, scrolled within most points. A
// preview keeps the start and the end of a long text; whole is a text the
// person read in full with Show all, which shows all of it.
func codeBox(cx *core.Scope, text string, most core.Points, whole bool) core.Node {
	if whole {
		text = strings.TrimRight(text, "\n")
	} else {
		text = clipText(text)
	}
	colors := ui.ColorsOf(cx)
	return core.Scroll{Style: core.Style{MaxHeight: core.Pt(most), CornerRadius: ui.RadiusSmall, Overflow: core.Hidden},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} },
		Children: []core.Node{core.Scroll{Horizontal: true, Children: []core.Node{
			core.Text{Content: text, Selectable: core.SelectableOn,
				Style:     ui.TypeCode.Merge(core.Style{WhiteSpace: core.WhiteSpaceNoWrap, Padding: core.Symmetric(workspaceui.SpaceS, workspaceui.SpaceM)}),
				StyleFunc: ui.Colored(colors.Code)},
		}}}}
}

// diffBox shows an edit's diff in NSGo's diff view, its lines numbered as
// in the file; a diff it cannot read shows as code, whole when Show all
// read it in full.
func diffBox(cx *core.Scope, path, diff string, whole bool) core.Node {
	patch, lines, ok := editPatch(path, diff)
	if !ok {
		return codeBox(cx, diff, diffHeight, whole)
	}
	// The view scrolls within its own height: the lines, the file's head
	// and each hunk's separator, up to the most a diff shows.
	h := min(diffHeight, core.Points(lines)*ui.TypeCode.FontSize*1.5+diffSeparator*core.Points(strings.Count(patch, "\n@@ ")+1))
	return core.View{TestID: "diff", Style: core.Style{CornerRadius: ui.RadiusSmall, Overflow: core.Hidden, BorderWidth: 1},
		StyleFunc: func() core.Style { return core.Style{BorderColor: ui.ColorsOf(cx).Border()} },
		Children: []core.Node{uidiff.View{Patch: func() string { return patch }, Unified: true, Selectable: true, SeparatorHeight: diffSeparator,
			Style: core.Style{Height: core.Pt(h)}}}}
}

// editPatch makes a unified patch of an edit's diff, and counts its lines.
// Pi writes each line with its number, "+12 text", "-12 text" or
// " 12 text", and "..." between the parts of the file it left out; a diff
// that is already unified keeps its hunks.
func editPatch(path, diff string) (string, int, bool) {
	name := strings.TrimPrefix(firstNonEmpty(path, "file"), "/")
	head := "--- a/" + name + "\n+++ b/" + name + "\n"
	diff = strings.TrimRight(strings.ReplaceAll(diff, "\r\n", "\n"), "\n")
	lines := strings.Split(diff, "\n")
	if strings.HasPrefix(diff, "@@ ") || strings.Contains(diff, "\n@@ ") {
		if strings.HasPrefix(diff, "--- ") || strings.Contains(diff, "\n--- ") || strings.HasPrefix(diff, "diff ") {
			return diff + "\n", len(lines), true
		}
		return head + diff + "\n", len(lines), true
	}
	type hunk struct {
		oldStart, newStart, oldN, newN int
		lines                          []string
	}
	var hunks []hunk
	var h *hunk
	for _, l := range lines {
		if t := strings.TrimSpace(l); t == "..." || t == "" {
			h = nil
			continue
		}
		sign := l[0]
		if sign != '+' && sign != '-' && sign != ' ' {
			return "", 0, false
		}
		rest := strings.TrimLeft(l[1:], " ")
		digits := len(rest) - len(strings.TrimLeft(rest, "0123456789"))
		n, err := strconv.Atoi(rest[:digits])
		if digits == 0 || err != nil {
			return "", 0, false
		}
		text := strings.TrimPrefix(rest[digits:], " ")
		if h == nil {
			// A new line's number less its old one's, after the hunks so far.
			delta := 0
			if len(hunks) > 0 {
				last := hunks[len(hunks)-1]
				delta = (last.newStart + last.newN) - (last.oldStart + last.oldN)
			}
			hunks = append(hunks, hunk{})
			h = &hunks[len(hunks)-1]
			if sign == '+' {
				h.newStart, h.oldStart = n, n-delta
			} else {
				h.oldStart, h.newStart = n, n+delta
			}
		}
		switch sign {
		case '+':
			h.newN++
		case '-':
			h.oldN++
		default:
			h.oldN++
			h.newN++
		}
		h.lines = append(h.lines, string(sign)+text)
	}
	if len(hunks) == 0 {
		return "", 0, false
	}
	var b strings.Builder
	b.WriteString(head)
	count := 0
	for _, h := range hunks {
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", max(h.oldStart, 0), h.oldN, max(h.newStart, 0), h.newN)
		for _, l := range h.lines {
			b.WriteString(l)
			b.WriteByte('\n')
		}
		count += len(h.lines)
	}
	return b.String(), count, true
}

// shellRow is a shell command run in the session, and its output; one
// the view sent shortened reads in full on Show all.
func (a *App) shellRow(cx *core.Scope, s shellValue) core.Node {
	colors := ui.ColorsOf(cx)
	head := []core.Node{
		ui.Icon(transcriptIcon("pocket-terminal"), trIconSize, colors.Muted),
		core.Text{Content: "$ " + s.Command, MaxLines: 1, Style: ui.TypeCode.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)})},
	}
	if s.By != "" {
		head = append(head, muted(cx, s.By))
	}
	if s.Status != "" && s.Status != "done" {
		head = append(head, pill(s.Status, workspaceui.Warning))
	}
	children := []core.Node{row(head...)}
	if strings.TrimSpace(s.Output) != "" {
		children = append(children, codeBox(cx, s.Output, shellHeight, s.Whole))
	}
	if s.Short {
		entry := s.Entry
		children = append(children, a.showAll(cx, fmt.Sprintf("show-all-%d", entry), s.Busy, s.Err, func() { a.readFull(entry) }))
	}
	return core.View{TestID: "shell-row", Style: core.Style{Gap: workspaceui.SpaceXS, MinWidth: core.Pt(0)}, Children: children}
}

// liveValue is what the run at work shows, but the text being written,
// which its views follow as it streams.
type liveValue struct {
	Limit, Retry string
	// TryNow offers Try now on the wait for a usage limit.
	TryNow bool
	// Texts are the indexes of the text blocks of the message being
	// written.
	Texts    []int
	Thinking bool
	Calls    bool
	Waiting  bool
	// Working says Pi is at work, when nothing else shows it.
	Working string
}

// liveBlocks are the blocks of the message being written.
func liveBlocks(v *pocket.View) []pocket.Block {
	if g := v.Live.Generation; g != nil && g.Message != nil {
		return g.Message.Blocks
	}
	return nil
}

// liveCalls are the calls at work: those of the message being written,
// and those that the message no longer holds (it was stored) that no
// stored row shows.
func (a *App) liveCalls() []call {
	v := a.view
	var calls []call
	for _, b := range liveBlocks(v) {
		if b.Type == "toolCall" {
			calls = append(calls, call{block: b, slot: v.Slot(b.ID), asked: v.ApprovalFor(b.ID)})
		}
	}
	for i := range v.Live.Tools {
		slot := &v.Live.Tools[i]
		if slot.Status == "done" {
			continue
		}
		found := false
		for _, cl := range calls {
			if cl.block.ID == slot.CallID {
				found = true
			}
		}
		if !found && !a.callShown(slot.CallID) {
			calls = append(calls, call{block: pocket.Block{ID: slot.CallID, Name: slot.Name}, slot: slot, asked: v.ApprovalFor(slot.CallID)})
		}
	}
	return calls
}

// liveRow is the run at work: the message being written, the calls at
// work, a wait for a usage limit, or a breathing "Working…".
func (a *App) liveRow(cx *core.Scope) core.Node {
	return derive(a, cx, func() liveValue {
		a.rows()
		v := a.view
		live := v.Live
		var out liveValue
		if l := live.Limit; l != nil {
			out.Limit = fmt.Sprintf("Waiting for a usage limit. %s: %s. Pi tries again at %s.", l.Provider, l.Reason, clock(l.Until.Time()))
			if l.Probing {
				out.Limit = fmt.Sprintf("Waiting for a usage limit. %s: %s. Pi is trying now.", l.Provider, l.Reason)
			}
			out.TryNow = a.canSteer() && !l.Probing && (a.tr.acts == nil || !a.tr.acts.retrying)
		}
		if live.Generation != nil && live.Generation.Retry != nil {
			out.Retry = "Retrying: " + live.Generation.Retry.Error
		}
		blocks := liveBlocks(v)
		for i, b := range blocks {
			switch b.Type {
			case "thinking":
				out.Thinking = i == len(blocks)-1
			case "text":
				out.Texts = append(out.Texts, i)
			}
		}
		out.Calls = len(a.liveCalls()) > 0
		switch {
		case len(v.Approvals) > 0:
			out.Waiting = true
		case live.Limit == nil && !a.streamingText(blocks):
			out.Working = a.workingLabel()
		}
		return out
	}, func(cx *core.Scope, v liveValue) core.Node {
		colors := ui.ColorsOf(cx)
		var children []core.Node
		if v.Limit != "" {
			b := workspaceui.Banner{Tone: workspaceui.Warning, Icon: lucide.Hourglass, Text: v.Limit}
			if v.TryNow {
				b.Action, b.OnAction = "Try now", a.on(a.tryLimitNow)
			}
			children = append(children, core.View{TestID: "limit-banner", Children: []core.Node{b}})
		}
		if v.Retry != "" {
			children = append(children, toned(cx, v.Retry, workspaceui.Warning))
		}
		for _, i := range v.Texts {
			// The live stream shows the raw text, which fades in as it
			// comes; the stored row that follows has the desk links.
			children = append(children, ui.TextView{MarkdownFunc: follow(a, func() string {
				if blocks := liveBlocks(a.view); i < len(blocks) {
					return blocks[i].Text
				}
				return ""
			}), Options: textview.Options{Streaming: true}, FadeIn: liveFade, Selectable: true, OnLinkPress: a.mdLink, TestID: fmt.Sprintf("live-text-%d", i)})
		}
		if v.Thinking {
			children = append(children, row(ui.Icon(transcriptIcon("pocket-thinking"), trIconSize, colors.Muted), shimmer("Thinking…")))
		}
		if v.Calls {
			children = append(children, a.toolsRow(cx, "live-tools", a.liveCalls))
		}
		switch {
		case v.Waiting:
			children = append(children, row(ui.Icon(transcriptIcon("pocket-waiting"), trIconSize, colors.Warn), toned(cx, "Waiting for you, below", workspaceui.Warning)))
		case v.Working != "":
			children = append(children, row(ui.Spinner{Size: trMarkSize}, shimmer(v.Working)))
		}
		return core.View{TestID: "live-row", Style: core.Style{Gap: workspaceui.SpaceM, MinWidth: core.Pt(0)}, Children: children}
	})
}

// transcriptIcon is the icon a transcript's name for one stands for.
func transcriptIcon(name string) func() *core.SVG {
	switch name {
	case "pan-down":
		return lucide.ChevronDown
	case "pan-end":
		return lucide.ChevronRight
	case "pocket-terminal":
		return lucide.SquareTerminal
	case "text-x-generic":
		return lucide.FileText
	case "pocket-diff":
		return lucide.FileDiff
	case "edit-find":
		return lucide.Search
	case "pocket-subagents":
		return lucide.Bot
	case "pocket-question":
		return lucide.CircleQuestionMark
	case "pocket-desk":
		return lucide.MessagesSquare
	case "pocket-night":
		return lucide.Moon
	case "link":
		return lucide.Link
	case "pocket-thinking":
		return lucide.Brain
	case "dialog-information":
		return lucide.Info
	case "edit-clear-all":
		return lucide.Eraser
	case "mail-attachment":
		return lucide.Paperclip
	case "insert-image":
		return lucide.Image
	case "pocket-waiting":
		return lucide.Hourglass
	case "pocket-lesson":
		return lucide.KeyRound
	}
	return lucide.Wrench
}
