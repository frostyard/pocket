package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/github"
	"github.com/frostyard/pocket/internal/pocket"
)

type inboxKind int

const (
	inboxApproval inboxKind = iota // a call or question waiting in a session
	inboxAsk                       // a decision a Desk thread asks for
	inboxWatch                     // a dated check waiting on the owner
	inboxReady                     // a PR ready to merge
	inboxFailed                    // a session that failed
	inboxStale                     // a thread with no news for days
	inboxFound                     // work the Desk found with no thread
	inboxFull                      // the desk is at its cap
	inboxLesson                    // a lesson an agent wants to keep
)

type inboxItem struct {
	coreLesson *pocket.CoreLesson
	key        string
	agent      string
	lesson     *pocket.Lesson
	kind       inboxKind
	session    *pocket.Session
	thread     *pocket.DeskThread
	firstAsk   bool
	groupAt    time.Time
	ask        *pocket.DeskAsk
	pr         *pocket.ReadyPR
	at         time.Time
}

// inboxItems gathers what waits, the most pressing first: answers before
// reviews before what went wrong, and older before newer in each.
func (a *App) computeInbox() []inboxItem {
	var items []inboxItem
	if v := a.desk.view; v != nil && v.Cap.Full {
		items = append(items, inboxItem{key: "full", kind: inboxFull})
	}
	for i := range a.sessions {
		s := &a.sessions[i]
		if s.Archived {
			continue
		}
		switch a.stateOf(s) {
		case stateWaiting:
			at := s.UpdatedAt.Time()
			if s.Approval != nil && s.Approval.At != 0 {
				at = s.Approval.At.Time()
			}
			items = append(items, inboxItem{key: "s:" + strconv.Itoa(s.ID), kind: inboxApproval, session: s, at: at})
		case stateFailed:
			items = append(items, inboxItem{key: "f:" + strconv.Itoa(s.ID), kind: inboxFailed, session: s, at: s.EndedAt.Time()})
		}
	}
	if v := a.desk.view; v != nil {
		for i := range v.Threads {
			t := &v.Threads[i]
			var oldest time.Time
			for j := range t.Asks {
				at := t.Asks[j].At.Time()
				if j == 0 || at.Before(oldest) {
					oldest = at
				}
			}
			for j := range t.Asks {
				items = append(items, inboxItem{key: "a:" + t.Asks[j].ID, kind: inboxAsk, thread: t, ask: &t.Asks[j], firstAsk: j == 0, groupAt: oldest, at: t.Asks[j].At.Time()})
			}
			if dueWatch(t) {
				items = append(items, inboxItem{key: "w:" + t.ID, kind: inboxWatch, thread: t, at: t.LastEventAt.Time()})
			}
			if len(t.Asks) > 0 || t.State == "closed" || t.State == "parked" {
				continue
			}
			switch t.Group() {
			case "stale":
				items = append(items, inboxItem{key: "t:" + t.ID, kind: inboxStale, thread: t, at: t.LastEventAt.Time()})
			case "found":
				items = append(items, inboxItem{key: "t:" + t.ID, kind: inboxFound, thread: t, at: t.LastEventAt.Time()})
			}
		}
		for i := range v.Ready {
			p := &v.Ready[i]
			if a.mergeHidden(p.Ref) {
				continue // merged from Pocket: it leaves at once
			}
			items = append(items, inboxItem{key: "p:" + p.Ref, kind: inboxReady, pr: p, thread: a.desk.thread(p.Thread), at: p.At.Time()})
		}
	}
	for _, al := range a.waitingLessons() {
		items = append(items, inboxItem{key: "l:" + al.lesson.ID, kind: inboxLesson, agent: al.agent, lesson: al.lesson, at: al.lesson.CreatedAt.Time()})
	}
	if a.coreMemoryAvailable() && a.core != nil && a.core.data != nil {
		for i := range a.core.data.Lessons {
			l := &a.core.data.Lessons[i]
			if l.Pending || l.Proposal != nil {
				items = append(items, inboxItem{key: "core:" + l.ID, kind: inboxLesson, coreLesson: l, at: l.CreatedAt.Time()})
			}
		}
	}
	rank := map[inboxKind]int{inboxFull: 0, inboxApproval: 1, inboxAsk: 2, inboxWatch: 3, inboxReady: 4, inboxFailed: 5, inboxFound: 6, inboxStale: 7, inboxLesson: 8}
	slices.SortStableFunc(items, func(x, y inboxItem) int {
		if rank[x.kind] != rank[y.kind] {
			return rank[x.kind] - rank[y.kind]
		}
		if x.kind == inboxAsk {
			// The stable sort preserves each thread's server filing order,
			// including ties between the oldest ask of different threads.
			return x.groupAt.Compare(y.groupAt)
		}
		if x.kind == inboxReady {
			if d := reviewOrder(x.pr.Level) - reviewOrder(y.pr.Level); d != 0 {
				return d
			}
			if d := x.at.Compare(y.at); d != 0 {
				return d
			}
			return strings.Compare(x.pr.Ref, y.pr.Ref)
		}
		return x.at.Compare(y.at)
	})
	return items
}

// inboxCount is what the Inbox's badge counts: what needs an answer.
func (a *App) inboxCount() int {
	n := 0
	for _, it := range a.inboxItems() {
		switch it.kind {
		case inboxApproval, inboxAsk, inboxWatch, inboxReady, inboxFull:
			n++
		}
	}
	return n
}

func countKind(items []inboxItem, k inboxKind) int {
	n := 0
	for _, it := range items {
		if it.kind == k {
			n++
		}
	}
	return n
}

func inboxHeading(k inboxKind) string {
	switch k {
	case inboxFull:
		return "The desk is full"
	case inboxApproval:
		return "Waiting in sessions"
	case inboxAsk:
		return "Decisions"
	case inboxWatch:
		return "Checks due"
	case inboxReady:
		return "Ready to merge"
	case inboxFailed:
		return "Went wrong"
	case inboxFound:
		return "Found work"
	case inboxStale:
		return "Gone quiet"
	case inboxLesson:
		return "Lessons to review"
	}
	return ""
}

// inboxLine says what waits in a line.
func (a *App) inboxLine(items []inboxItem) string {
	counts := map[inboxKind]int{}
	for _, it := range items {
		counts[it.kind]++
	}
	var parts []string
	if n := counts[inboxAsk]; n > 0 {
		parts = append(parts, plural(n, "decision", "decisions"))
	}
	if n := counts[inboxApproval]; n > 0 {
		parts = append(parts, plural(n, "call to allow", "calls to allow"))
	}
	if n := counts[inboxWatch]; n > 0 {
		parts = append(parts, plural(n, "check due", "checks due"))
	}
	if n := counts[inboxReady]; n > 0 {
		parts = append(parts, plural(n, "PR to merge", "PRs to merge"))
	}
	if n := counts[inboxLesson]; n > 0 {
		parts = append(parts, plural(n, "lesson to review", "lessons to review"))
	}
	if n := counts[inboxFailed] + counts[inboxStale] + counts[inboxFound]; n > 0 {
		parts = append(parts, plural(n, "thing to look at", "things to look at"))
	}
	working := a.derivedData().working
	if working > 0 {
		parts = append(parts, plural(working, "run at work", "runs at work"))
	}
	if len(parts) == 0 {
		return "Nothing waits for you."
	}
	return strings.Join(parts, " · ")
}

// answerListed answers the approval a session row names, from the Inbox.
func (a *App) answerListed(ap *pocket.SessionApproval, allow bool) {
	a.answer(&pocket.Approval{ID: ap.ID, ConversationID: ap.ConversationID, Tool: ap.Tool, Subject: ap.Subject}, allow, nil)
}

// levelTone colors a review level: L1 asks the most care.
func levelTone(level string) workspaceui.Tone {
	switch {
	case strings.HasPrefix(level, "L1"):
		return workspaceui.Danger
	case strings.HasPrefix(level, "L2"):
		return workspaceui.Warning
	case strings.HasPrefix(level, "L3"):
		return workspaceui.Accent
	}
	return workspaceui.Neutral
}

func peekIcon(l pocket.PeekLine) string {
	switch l.Kind {
	case "tool":
		return toolIcon(l.Name)
	case "shell":
		return "pocket-terminal"
	case "user":
		return "pocket-session"
	case "error":
		return "dialog-error"
	case "text":
		return "pocket-sparkle"
	}
	return "info"
}

// reviewRef is the PR and head that a review verdict names: "no PR" without a
// PR, and the head (its first 12 characters) only when the verdict has one.
func reviewRef(r pocket.DeskReview) string {
	switch {
	case r.Ref == "":
		return "no PR"
	case r.Head == "":
		return r.Ref
	}
	return r.Ref + "@" + r.Head[:min(12, len(r.Head))]
}

func prTone(state string) workspaceui.Tone {
	switch state {
	case "MERGED":
		return workspaceui.Success
	case "OPEN":
		return workspaceui.Accent
	case "CLOSED", "MISSING":
		return workspaceui.Danger
	}
	return workspaceui.Neutral
}

func threadStateLabel(t *pocket.DeskThread) string {
	if t.Closed != nil {
		return firstNonEmpty(t.Closed.Outcome, t.Closed.Why)
	}
	switch t.Group() {
	case "closed":
		return "closed"
	case "need":
		return "needs you"
	case "review":
		return "in review"
	case "watching":
		return "watching"
	case "stale":
		return "quiet"
	case "parked":
		return "parked"
	case "found":
		return "found"
	case "plans":
		return "plan"
	}
	return "working"
}

func threadTone(t *pocket.DeskThread) workspaceui.Tone {
	switch t.Group() {
	case "need":
		return workspaceui.Warning
	case "working", "plans":
		return workspaceui.Accent
	case "closed":
		if t.Closed != nil && t.Closed.Why == "failed" {
			return workspaceui.Danger
		}
		return workspaceui.Success
	}
	return workspaceui.Neutral
}

// answerByNumber answers the chosen Desk ask with its option n (1-based).
func (a *App) answerByNumber(n int) {
	if !strings.HasPrefix(a.inboxSel, "a:") {
		return
	}
	for _, it := range a.inboxItems() {
		if it.key == a.inboxSel && it.ask != nil && n <= len(it.ask.Options) {
			a.answerAsk(it.ask, it.ask.Options[n-1])
			return
		}
	}
}

// moveInbox chooses the next (or previous) inbox item.
func (a *App) moveInbox(step int) {
	items := a.inboxItems()
	if len(items) == 0 {
		return
	}
	at := 0
	for i, it := range items {
		if it.key == a.inboxSel {
			at = i + step
		}
	}
	at = max(0, min(len(items)-1, at))
	a.inboxSel = items[at].key
}

// The Inbox's views. Each card shows one item and is answered where it
// shows; chosen (a press, J or K), its context shows on the right. The list
// keys each card by its item, so a card keeps its state (a draft answer)
// while items come and go around it; a card draws from a plain value it
// derives, and builds again only when that value changes.

const (
	// inboxWidth is the Inbox's reading width.
	inboxWidth = 880
	// cardAvatarSize is an agent's avatar on a card's first line.
	cardAvatarSize core.Points = 22
	// contextAvatarSize is an agent's avatar at the head of the right panel.
	contextAvatarSize core.Points = 32
	// eventClockWidth is the column of an event's time.
	eventClockWidth = 64
)

// inboxRow is a row of the Inbox's list: an item, and before the first of
// its kind the kind's heading and count.
type inboxRow struct {
	Key, Item, Draft string
	Kind             inboxKind
	First            bool
	Count            int
}

// inboxRows are the Inbox's rows. An ask's row is keyed by its askKey too,
// so a reopened plan ask is a new card with a new draft.
func (a *App) inboxRows() []inboxRow {
	items := a.inboxItems()
	rows := make([]inboxRow, 0, len(items))
	for i := range items {
		it := &items[i]
		r := inboxRow{Key: it.key, Item: it.key, Kind: it.kind, First: i == 0 || items[i-1].kind != it.kind}
		if r.First {
			r.Count = countKind(items, it.kind)
		}
		if it.ask != nil {
			r.Draft = askKey(it.ask)
			r.Key += "|" + r.Draft
		}
		rows = append(rows, r)
	}
	return rows
}

// inboxItem is the item of a key, nil when it went.
func (a *App) inboxItem(key string) *inboxItem {
	items := a.inboxItems()
	for i := range items {
		if items[i].key == key {
			return &items[i]
		}
	}
	return nil
}

// inboxChosen is the item the Inbox shows chosen: the one chosen, or the
// first when that one went (answered, merged).
func (a *App) inboxChosen() string {
	items := a.inboxItems()
	if len(items) == 0 || slices.ContainsFunc(items, func(it inboxItem) bool { return it.key == a.inboxSel }) {
		return a.inboxSel
	}
	return items[0].key
}

// inboxGreeting is the Inbox's title: the time of day, and the person.
func (a *App) inboxGreeting() string {
	name := ""
	if a.hello != nil {
		name = ", " + a.hello.User.Name
	}
	return greeting(a.opts.Now().Hour()) + name
}

// inboxPane is the Inbox's page.
func (a *App) inboxPane(cx *core.Scope) core.Node {
	// What was chosen went (answered, merged): the next one is chosen, for
	// the keys too.
	cx.Effect(func() {
		a.revision()
		a.inboxSel = a.inboxChosen()
	})
	return ui.ScrollView{Style: ui.FillRest, Children: []core.Node{
		core.View{Style: core.Style{AlignItems: core.AlignCenter, Padding: core.All(workspaceui.SpaceXL)}, Children: []core.Node{
			core.View{TestID: "inbox", Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(inboxWidth), Gap: workspaceui.SpaceM}, Children: []core.Node{
				core.View{Style: core.Style{Gap: workspaceui.SpaceXS}, Children: []core.Node{
					core.Text{ContentFunc: a.textOf(a.inboxGreeting), Style: ui.TypeHeading, Role: core.RoleHeader},
					mutedFunc(cx, a.textOf(func() string { return a.inboxLine(a.inboxItems()) })),
				}},
				a.coreMemoryNotice(cx),
				core.Show{When: follow(a, func() bool { return len(a.inboxItems()) == 0 }), Then: func(*core.Scope) core.Node {
					return empty(lucide.Inbox, "Inbox zero", "Nothing waits for you. The team works on; In motion shows what they do.")
				}},
				core.Each(follow(a, a.inboxRows), func(r inboxRow) string { return r.Key }, a.inboxRowView),
			}},
		}},
	}}
}

// inboxRowView is a row of the Inbox: the heading of its kind before the
// first of each kind, then its card.
func (a *App) inboxRowView(cx *core.Scope, row func() inboxRow, _ func() int) core.Node {
	r := core.Untracked(cx, row)
	return core.View{Style: core.Style{Gap: workspaceui.SpaceS}, Children: []core.Node{
		core.Dynamic(func(cx *core.Scope) core.Node {
			r := row()
			if !r.First {
				return nil
			}
			head := core.View{Style: core.Style{Gap: workspaceui.SpaceS, Margin: core.Edges{Top: workspaceui.SpaceS}}, Children: []core.Node{
				quietHeading(cx, inboxHeading(r.Kind), strconv.Itoa(r.Count)),
			}}
			if r.Kind == inboxReady {
				head.Children = append(head.Children, a.inboxBatchRow(cx))
			}
			return head
		}),
		a.inboxCard(cx, r),
	}}
}

// quietHeading is a section's heading in a pane, with what it counts at
// its end.
func quietHeading(cx *core.Scope, heading, aside string) core.Node {
	kids := []core.Node{core.Text{Content: heading, Role: core.RoleHeader, Style: ui.TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: 1}),
		StyleFunc: ui.Colored(workspaceui.ColorsOf(cx).Label)}}
	if aside != "" {
		kids = append(kids, muted(cx, aside))
	}
	return row(kids...)
}

// lineText is text on one line that takes the room left in its row.
func lineText(text string, style core.Style) core.Node {
	return core.Text{Content: text, MaxLines: 1, Style: style.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)})}
}

// clamped is text on at most lines lines; its whole text is its tooltip.
func clamped(text string, style core.Style, lines int) core.Node {
	return ui.Tooltip{Text: text, Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)},
		Trigger: core.Text{Content: text, MaxLines: lines, Style: style}}
}

// tipped is a node with a tooltip.
func tipped(tip string, n core.Node) core.Node { return ui.Tooltip{Text: tip, Trigger: n} }

// spacer takes the room left in a row.
func spacer() core.Node { return core.View{Style: core.Style{FlexGrow: 1}} }

// card frames one inbox item; chosen, its context shows on the right.
func (a *App) card(cx *core.Scope, key string, tone workspaceui.Tone, label string, children ...core.Node) core.Node {
	colors, kit := ui.ColorsOf(cx), workspaceui.ColorsOf(cx)
	chosen := follow(a, func() bool { return a.inboxChosen() == key })
	return core.View{TestID: "card-" + key, Role: core.RoleGroup, Label: label, Selected: chosen,
		OnPress: func(core.PressEvent) { a.inboxSel = key; a.changed() },
		Style:   core.Style{Gap: workspaceui.SpaceS, Padding: core.Symmetric(workspaceui.SpaceM, workspaceui.SpaceL), CornerRadius: ui.RadiusCard, BorderWidth: 1},
		StyleFunc: func() core.Style {
			line := colors.Border()
			if tone != workspaceui.Neutral {
				line = kit.Line(tone)
			}
			if chosen() {
				return core.Style{Background: kit.Panel(), BorderColor: colors.Accent()}
			}
			return core.Style{Background: kit.Panel(), BorderColor: line, Hover: &core.Style{Background: colors.Hover()}}
		},
		Children: children}
}

// inboxCard is the card of a row's item.
func (a *App) inboxCard(cx *core.Scope, r inboxRow) core.Node {
	key := r.Item
	switch r.Kind {
	case inboxFull:
		return a.fullItem(cx, key)
	case inboxApproval:
		return a.approvalItem(cx, key)
	case inboxAsk:
		return a.askItem(cx, key, r.Draft)
	case inboxWatch:
		return derive(a, cx, func() string { return a.itemSignature(key) }, func(cx *core.Scope, _ string) core.Node {
			if it := a.inboxItem(key); it != nil {
				return a.watchItem(cx, it)
			}
			return nil
		})
	case inboxReady:
		return a.readyItem(cx, key)
	case inboxFailed:
		return a.failedItem(cx, key)
	case inboxLesson:
		if strings.HasPrefix(key, "core:") {
			return a.coreLessonCard(cx, key)
		}
		return derive(a, cx, func() string { return a.itemSignature(key) }, func(cx *core.Scope, _ string) core.Node {
			if it := a.inboxItem(key); it != nil && it.lesson != nil {
				return a.lessonCard(cx, it.agent, it.lesson, true)
			}
			return nil
		})
	case inboxStale, inboxFound:
		return a.threadItem(cx, key, r.Kind)
	}
	return nil
}

// itemSignature is what an item shows, as a plain value: a card another
// file draws from the item builds again when it changes. A lesson's edit
// counts only as begun or not, so a field in the card keeps its focus.
func (a *App) itemSignature(key string) string {
	it := a.inboxItem(key)
	if it == nil {
		return ""
	}
	sig := struct {
		Thread                   *pocket.DeskThread
		Lesson                   *pocket.Lesson
		Agent                    string
		Desk                     map[string]bool
		LessonBusy, LessonEdited bool
	}{Thread: it.thread, Lesson: it.lesson, Agent: it.agent, Desk: a.desk.busy}
	if it.lesson != nil {
		_, sig.LessonEdited = a.lessons.editing[it.lesson.ID]
		sig.LessonBusy = a.lessons.busy[it.lesson.ID]
	}
	b, _ := json.Marshal(sig)
	return string(b)
}

// fullItem is the card of a full desk.
func (a *App) fullItem(cx *core.Scope, key string) core.Node {
	return derive(a, cx, func() [2]int {
		if v := a.desk.view; v != nil {
			return [2]int{v.Cap.Counted, v.Cap.Cap}
		}
		return [2]int{}
	}, func(cx *core.Scope, c [2]int) core.Node {
		return a.card(cx, key, workspaceui.Warning, "The desk is full", core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceM}, Children: []core.Node{
				ui.Icon(lucide.TriangleAlert, 16, ui.ColorsOf(cx).Warn),
				core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, Gap: workspaceui.SpaceXS}, Children: []core.Node{
					strong(fmt.Sprintf("%d of %d threads count", c[0], c[1])),
					muted(cx, "The supervisor cannot delegate more until one closes, or you allow it."),
				}},
				primary("Allow 1", a.on(a.grant)),
			}})
	})
}

// cardHead is a card's first line: who, what, when.
func (a *App) cardHead(cx *core.Scope, agent, title, when string) core.Node {
	var kids []core.Node
	if agent != "" {
		kids = append(kids, a.agentAvatar(cx, agent, cardAvatarSize))
	}
	kids = append(kids, lineText(title, ui.TypeLabel))
	if when != "" {
		kids = append(kids, caption(when))
	}
	return row(kids...)
}

// threadHead is a thread's first line: its id, title and agents.
func (a *App) threadHead(cx *core.Scope, t *pocket.DeskThread) core.Node {
	return a.threadHeadOf(cx, threadHeadOf(t))
}

// threadHeading is what a thread's first line shows.
type threadHeading struct {
	ID, Title, Repo string
	Agents          []string
}

func threadHeadOf(t *pocket.DeskThread) threadHeading {
	return threadHeading{ID: t.ID, Title: t.Title, Repo: t.Repo, Agents: slices.Clone(t.Agents)}
}

func (a *App) threadHeadOf(cx *core.Scope, h threadHeading) core.Node {
	var kids []core.Node
	for _, ag := range h.Agents {
		kids = append(kids, a.agentAvatar(cx, ag, cardAvatarSize))
	}
	kids = append(kids, core.Text{Content: h.ID, Style: ui.TypeCode, StyleFunc: ui.Colored(ui.ColorsOf(cx).Muted)}, lineText(h.Title, ui.TypeLabel))
	if h.Repo != "" {
		kids = append(kids, caption(h.Repo))
	}
	return row(kids...)
}

// approvalCard is what a session's waiting call shows.
type approvalCard struct {
	Agent, Title, When, Step     string
	Session, Conversation, Count int
	Has, Form, Subagent, Busy    bool
	ID, Tool, Subject, Reason    string
}

func (a *App) approvalItem(cx *core.Scope, key string) core.Node {
	return derive(a, cx, func() approvalCard {
		it := a.inboxItem(key)
		if it == nil || it.session == nil {
			return approvalCard{}
		}
		s := it.session
		v := approvalCard{Title: s.DisplayTitle(), When: clock(it.at), Session: s.ID, Step: a.lastStep(s.ID)}
		if p := a.agentOf(s); p != nil {
			v.Agent = p.ID
		}
		if ap := s.Approval; ap != nil {
			v.Has, v.Form, v.ID, v.Tool, v.Subject, v.Reason, v.Count = true, ap.Form, ap.ID, ap.Tool, ap.Subject, ap.Reason, ap.Count
			v.Conversation, v.Subagent, v.Busy = ap.ConversationID, ap.ConversationID != s.ID, a.composer.answered[ap.ID]
		}
		return v
	}, func(cx *core.Scope, v approvalCard) core.Node {
		kids := []core.Node{a.cardHead(cx, v.Agent, v.Title, v.When)}
		if !v.Has {
			kids = append(kids, muted(cx, "Something waits for you here."))
			return a.card(cx, key, workspaceui.Warning, v.Title, kids...)
		}
		colors := ui.ColorsOf(cx)
		if v.Form {
			kids = append(kids, row(ui.Icon(lucide.MessageCircleQuestionMark, 16, colors.Accent),
				core.Text{Content: firstNonEmpty(v.Subject, "Pi asks a question"), Style: ui.TypeBody.Merge(core.Style{FlexGrow: 1, FlexShrink: 1})}))
		} else {
			head := []core.Node{ui.Icon(lucide.ShieldCheck, 16, colors.Warn), strong("Allow " + v.Tool + "?")}
			if v.Subagent {
				head = append(head, caption("in a subagent"))
			}
			if v.Count > 1 {
				head = append(head, caption(fmt.Sprintf("1 of %d", v.Count)))
			}
			kids = append(kids, row(head...))
			if v.Subject != "" {
				kids = append(kids, subjectBox(cx, v.Subject, 120))
			}
			if v.Reason != "" {
				kids = append(kids, muted(cx, v.Reason))
			}
		}
		actions := []core.Node{spacer()}
		if v.Step != "" {
			actions[0] = lineText(truncate(v.Step, 90), ui.TypeCaption)
		}
		busy := func() bool { return v.Busy }
		ap := &pocket.SessionApproval{ID: v.ID, ConversationID: v.Conversation, Tool: v.Tool, Subject: v.Subject}
		if v.Form {
			actions = append(actions, primary("Answer", a.on(func() { a.open(v.Conversation) })))
		} else {
			actions = append(actions,
				button("Open", a.on(func() { a.open(v.Conversation) })),
				ui.Button{Text: "Deny", Variant: ui.ButtonSecondary, Disabled: busy, OnPress: a.on(func() { a.answerListed(ap, false) })},
				ui.Button{Text: "Allow", Variant: ui.ButtonPrimary, Disabled: busy, OnPress: a.on(func() { a.answerListed(ap, true) })})
		}
		kids = append(kids, row(actions...))
		return a.card(cx, key, workspaceui.Warning, v.Title, kids...)
	})
}

// subjectBox shows text in the code face on the code's ground, scrolled
// within max points.
func subjectBox(cx *core.Scope, text string, max core.Points) core.Node {
	text = strings.TrimRight(text, "\n")
	if len(text) > 20000 {
		text = text[:10000] + "\n…\n" + text[len(text)-10000:]
	}
	return core.View{Style: core.Style{CornerRadius: ui.RadiusInset, Overflow: core.Hidden}, StyleFunc: ui.Filled(ui.ColorsOf(cx).Code), Children: []core.Node{
		ui.ScrollView{Style: core.Style{MaxHeight: core.Pt(max)}, EdgeColor: ui.ColorsOf(cx).Code, Children: []core.Node{
			core.View{Style: core.Style{Padding: core.Symmetric(workspaceui.SpaceS, workspaceui.SpaceM)}, Children: []core.Node{mono(text)}},
		}},
	}}
}

// askCard is what a Desk ask shows, its answer field aside.
type askCard struct {
	First                bool
	Head                 threadHeading
	ID, From, When, Text string
	Artifacts            []string
	Prefer               []int
	Plan, Owner, Busy    bool
	Options              []string
}

// askItem is the card of a Desk ask: its text, its options, and a field
// for an answer in words. The field keeps its draft by the ask's askKey,
// in a part of the card that the ask's changes do not build again.
func (a *App) askItem(cx *core.Scope, key, draft string) core.Node {
	ask := func() *pocket.DeskAsk {
		if it := a.inboxItem(key); it != nil && it.ask != nil && askKey(it.ask) == draft {
			return it.ask
		}
		return nil
	}
	busy := follow(a, func() bool { return a.desk.busy[draft] })
	isPlan := func() bool {
		it := a.inboxItem(key)
		return it != nil && it.ask != nil && (it.thread.Origin == "plan" || it.ask.Gen != nil)
	}
	content := derive(a, cx, func() askCard {
		it := a.inboxItem(key)
		if it == nil || it.ask == nil {
			return askCard{}
		}
		t, q := it.thread, it.ask
		v := askCard{First: it.firstAsk, Head: threadHeadOf(t), ID: q.ID, When: clock(it.at),
			Text: linkDeskIDs(linkDeskPaths(linkArtifacts(q.Text, a.artifactHint(t)))), Artifacts: refIDs(q.Text), Prefer: a.artifactPrefer(t),
			Plan: isPlan(), Owner: a.planOwner(), Busy: a.desk.busy[draft], Options: slices.Clone(q.Options)}
		if q.From != "" {
			v.From = "from " + a.agentName(q.From)
		}
		return v
	}, func(cx *core.Scope, v askCard) core.Node {
		var kids []core.Node
		if v.First {
			kids = append(kids, a.threadHeadOf(cx, v.Head))
		}
		head := []core.Node{core.Text{Content: v.ID, Style: ui.TypeCode, StyleFunc: ui.Colored(ui.ColorsOf(cx).Muted)}}
		if v.From != "" {
			head = append(head, caption(v.From))
		}
		kids = append(kids, row(append(head, spacer(), caption(v.When))...), a.markdown(v.Text), a.artifactButtons(cx, v.Artifacts, v.Prefer))
		if v.Plan {
			thread := v.Head.ID
			kids = append(kids, ui.Button{Text: "Review plan decision", Variant: ui.ButtonSecondary, Disabled: func() bool { return !v.Owner },
				OnPress: a.on(func() { a.openPlan(thread) })})
		} else if len(v.Options) > 0 {
			var opts []core.Node
			for i, opt := range v.Options {
				label := opt
				if i < 9 {
					label = fmt.Sprintf("%d  %s", i+1, opt)
				}
				opts = append(opts, ui.Button{Text: label, Variant: ui.ButtonSecondary, Disabled: func() bool { return v.Busy },
					OnPress: a.on(func() {
						if q := ask(); q != nil {
							a.answerAsk(q, opt)
						}
					})})
			}
			kids = append(kids, wrapRow(opts...))
		}
		return core.View{Style: core.Style{Gap: workspaceui.SpaceS}, Children: kids}
	})
	if a.desk.answers == nil {
		a.desk.answers = map[string]string{}
	}
	words := core.NewSignal(cx, a.desk.answers[draft])
	// An answer sent drops its draft: the field empties.
	cx.Effect(func() {
		a.revision()
		if _, kept := a.desk.answers[draft]; !kept && words.GetUntracked() != "" {
			words.Set("")
		}
	})
	send := func() {
		if q := ask(); q != nil && strings.TrimSpace(words.GetUntracked()) != "" && !busy() {
			a.answerAsk(q, words.GetUntracked())
			a.changed()
		}
	}
	field := derive(a, cx, isPlan, func(cx *core.Scope, plan bool) core.Node {
		if plan {
			return nil
		}
		id := strings.TrimPrefix(key, "a:")
		return row(
			ui.Input{Value: words.Get, OnChange: func(s string) {
				words.Set(s)
				if a.desk.answers == nil {
					a.desk.answers = map[string]string{}
				}
				a.desk.answers[draft] = s
			}, OnSubmit: func(string) { send() }, Placeholder: "Your answer, in words", Label: "Answer " + id, Disabled: busy,
				Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}},
			core.Show{When: busy, Then: func(*core.Scope) core.Node { return ui.Spinner{} }},
			ui.Button{Text: "Answer", Variant: ui.ButtonPrimary, Disabled: func() bool { return busy() || strings.TrimSpace(words.Get()) == "" }, OnPress: send},
		)
	})
	label := key
	if it := a.inboxItem(key); it != nil && it.ask != nil {
		label = it.thread.Title + " · " + it.ask.ID
	}
	return a.card(cx, key, workspaceui.Accent, label, content, field)
}

// readyCard is what a PR ready to merge shows.
type readyCard struct {
	Agents                         []string
	Level, Ref, Title, When, Facts string
	Review                         string
}

func (a *App) readyItem(cx *core.Scope, key string) core.Node {
	return derive(a, cx, func() readyCard {
		it := a.inboxItem(key)
		if it == nil || it.pr == nil {
			return readyCard{}
		}
		p := it.pr
		v := readyCard{Agents: slices.Clone(p.Agents), Level: p.Level, Ref: p.Ref, Title: p.Title, When: clock(it.at)}
		var facts []string
		if p.Checks != "" {
			facts = append(facts, "checks "+strings.ToLower(p.Checks))
		}
		if p.Head != "" {
			facts = append(facts, p.Head)
		}
		v.Facts = strings.Join(append(facts, "thread "+p.Thread), " · ")
		// Pocket opens only a URL it builds from the ref, never the Desk's
		// url (ADR-0008); a ref that does not parse gets none.
		if r, err := github.ParseRef(p.Ref); err == nil {
			v.Review = prURL(r)
		}
		return v
	}, func(cx *core.Scope, v readyCard) core.Node {
		var head []core.Node
		for _, ag := range v.Agents {
			head = append(head, a.agentAvatar(cx, ag, cardAvatarSize))
		}
		if v.Level != "" {
			head = append(head, pill(v.Level, levelTone(v.Level)))
		}
		head = append(head, mono(v.Ref), lineText(v.Title, ui.TypeLabel), caption(v.When))
		facts := []core.Node{core.Text{Content: v.Facts, Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1, FlexShrink: 1})}}
		if v.Review != "" {
			u := v.Review
			facts = append(facts, ui.Button{Text: "Review on GitHub", Label: "Review " + v.Ref + " on GitHub", Variant: ui.ButtonPrimary,
				OnPress: func() { a.openURL(u) }})
		}
		var merge core.Node
		if it := a.inboxItem(key); it != nil && it.pr != nil {
			merge = a.mergeControls(cx, it.pr)
		}
		return a.card(cx, key, workspaceui.Success, v.Ref, row(head...), row(facts...), merge)
	})
}

// failedCard is what a failed session shows.
type failedCard struct {
	Agent, Title, When, Failure string
	Session                     int
}

func (a *App) failedItem(cx *core.Scope, key string) core.Node {
	return derive(a, cx, func() failedCard {
		it := a.inboxItem(key)
		if it == nil || it.session == nil {
			return failedCard{}
		}
		s := it.session
		v := failedCard{Title: s.DisplayTitle(), When: clock(it.at), Failure: firstNonEmpty(s.Failure, "The run failed."), Session: s.ID}
		if p := a.agentOf(s); p != nil {
			v.Agent = p.ID
		}
		return v
	}, func(cx *core.Scope, v failedCard) core.Node {
		return a.card(cx, key, workspaceui.Danger, v.Title,
			a.cardHead(cx, v.Agent, v.Title, v.When),
			core.Text{Content: v.Failure, Style: ui.TypeBody, StyleFunc: ui.Colored(ui.ColorsOf(cx).Danger)},
			row(spacer(), button("Dismiss", a.on(func() { a.markSeen(v.Session) })), primary("Open", a.on(func() { a.open(v.Session) }))))
	})
}

// threadItem is the card of a thread gone quiet, or of work the Desk found
// with no thread.
func (a *App) threadItem(cx *core.Scope, key string, kind inboxKind) core.Node {
	return derive(a, cx, func() threadHeading {
		if it := a.inboxItem(key); it != nil && it.thread != nil {
			return threadHeadOf(it.thread)
		}
		return threadHeading{}
	}, func(cx *core.Scope, h threadHeading) core.Node {
		what := "No news for days."
		if kind == inboxFound {
			what = "The Desk found work with no thread: select it to attach it or drop it."
		}
		kids := []core.Node{a.threadHeadOf(cx, h), muted(cx, what)}
		if kind == inboxStale {
			act := func(action string) func() {
				return a.on(func() {
					if t := a.desk.thread(h.ID); t != nil {
						a.threadAct(t, action, nil)
					}
				})
			}
			kids = append(kids, row(spacer(),
				tipped("Out of the cap until you wake it", button("Park", act("park"))),
				tipped("Still wanted: start the stale clock again", primary("Keep", act("keep")))))
		}
		return a.card(cx, key, workspaceui.Neutral, h.Title, kids...)
	})
}

// inboxBatchRow is the batch row under Ready to merge: how many eligible
// PRs are selected, Select all eligible, and Approve + merge.
func (a *App) inboxBatchRow(cx *core.Scope) core.Node {
	type batch struct {
		On, Dialog bool
		Sel, Can   int
	}
	return derive(a, cx, func() batch {
		if !a.ghOn() || !a.settings.GitHubBatches {
			return batch{}
		}
		return batch{On: len(a.batchable()) > 0, Dialog: a.gh.dialog != nil, Sel: len(a.selection()), Can: len(a.batchable())}
	}, func(cx *core.Scope, b batch) core.Node {
		if !b.On {
			return nil
		}
		return row(
			core.Text{Content: fmt.Sprintf("%d of %d eligible selected", b.Sel, b.Can), Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1})},
			ui.Button{Text: "Select all eligible", Variant: ui.ButtonSecondary, Disabled: func() bool { return b.Dialog }, OnPress: a.on(func() {
				clear(a.gh.sel)
				for i, p := range a.batchable() {
					if i == batchMax {
						break
					}
					a.gh.sel[p.Ref] = true
				}
			})},
			ui.Button{Text: fmt.Sprintf("Approve + merge %d", b.Sel), Variant: ui.ButtonPrimary, Disabled: func() bool { return b.Sel == 0 || b.Dialog },
				OnPress: a.on(func() {
					sel := a.selection()
					prs := make([]pocket.ReadyPR, len(sel))
					for i, p := range sel {
						prs[i] = *p
					}
					a.openMergeDialog(prs, true)
				})},
		)
	})
}

// inboxContext is the right pane while the Inbox shows: what the chosen
// item is about.
func (a *App) inboxContext(cx *core.Scope) core.Node {
	type chosen struct {
		Thread  string
		Session int
	}
	return derive(a, cx, func() chosen {
		it := a.inboxItem(a.inboxChosen())
		switch {
		case it == nil:
		case it.thread != nil:
			return chosen{Thread: it.thread.ID}
		case it.session != nil:
			return chosen{Session: it.session.ID}
		}
		return chosen{}
	}, func(cx *core.Scope, c chosen) core.Node {
		switch {
		case c.Thread != "":
			if t := a.desk.thread(c.Thread); t != nil {
				return a.threadContext(cx, t)
			}
		case c.Session != 0:
			return a.sessionContext(cx, c.Session)
		}
		return a.cheatSheet(cx)
	})
}

// sessionView is what the right pane shows of a session.
type sessionView struct {
	Agent, Title, Path string
	Lines              [][2]string // icon and text
}

// sessionContext shows a session's last steps, from its peek.
func (a *App) sessionContext(cx *core.Scope, id int) core.Node {
	return derive(a, cx, func() sessionView {
		s := a.byID[id]
		if s == nil {
			return sessionView{}
		}
		v := sessionView{Title: s.DisplayTitle(), Path: a.homePath(s.Cwd)}
		if p := a.agentOf(s); p != nil {
			v.Agent = p.ID
		}
		if p := a.peeks[id]; p != nil {
			for _, l := range p.Lines {
				v.Lines = append(v.Lines, [2]string{peekIcon(l), truncate(firstLine(l.Line()), 160)})
			}
		}
		return v
	}, func(cx *core.Scope, v sessionView) core.Node {
		var head []core.Node
		if v.Agent != "" {
			head = append(head, a.agentAvatar(cx, v.Agent, contextAvatarSize))
		}
		head = append(head, core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, Gap: workspaceui.SpaceXS}, Children: []core.Node{
			core.Text{Content: v.Title, Style: ui.TypeLabel}, caption(v.Path),
		}})
		kids := []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceM}, Children: head},
			core.View{Style: core.Style{AlignItems: core.AlignStart}, Children: []core.Node{primary("Open the session", a.on(func() { a.open(id) }))}},
		}
		if len(v.Lines) > 0 {
			lines := []core.Node{quietHeading(cx, "Lately", "")}
			for _, l := range v.Lines {
				lines = append(lines, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: workspaceui.SpaceS}, Children: []core.Node{
					ui.Icon(glyph(l[0]), 14, ui.ColorsOf(cx).Muted),
					core.Text{Content: l[1], Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1, FlexShrink: 1})},
				}})
			}
			kids = append(kids, column(lines...))
		}
		return stack(kids...)
	})
}

// glyph is the icon of one of the names peekIcon and toolIcon give.
func glyph(name string) func() *core.SVG {
	switch name {
	case "pocket-terminal":
		return lucide.SquareTerminal
	case "text-x-generic":
		return lucide.FileText
	case "pocket-diff":
		return lucide.FileDiff
	case "edit-find":
		return lucide.Search
	case "pocket-subagents":
		return lucide.Users
	case "pocket-question":
		return lucide.MessageCircleQuestionMark
	case "pocket-desk":
		return lucide.ClipboardList
	case "link":
		return lucide.Link
	case "pocket-tool":
		return lucide.Wrench
	case "pocket-session":
		return lucide.MessageSquare
	case "dialog-error":
		return lucide.CircleAlert
	case "pocket-sparkle":
		return lucide.Sparkles
	}
	return lucide.Info
}

// threadView is what the right pane shows of a Desk thread.
type threadView struct {
	ID, State, Title, Facts string
	Tone                    workspaceui.Tone
	Session                 int
	Step                    string
	Open                    []string
	PRs                     []pocket.DeskPR
	Reviews                 []pocket.DeskReview
	Watch                   []string
	Resolved                []pocket.DeskResolved
	Answered                []pocket.DeskAnswered
	ReportCount             int
	Reports                 []threadReport
	Events                  [][2]string // when and text
}

// threadReport is one of a thread's last reports.
type threadReport struct {
	Key, Title, When, Text string
	Artifacts              []string
	Prefer                 []int
}

// threadContext shows a Desk thread: what keeps it open, its PRs and reviews,
// its watch, events and the reports its agents filed. It follows the thread
// the Desk shows by th's id; with a detail supplied (a thread the Desk no
// longer lists), it shows th and that detail.
func (a *App) threadContext(cx *core.Scope, th *pocket.DeskThread, supplied ...*pocket.DeskThreadDetail) core.Node {
	id := th.ID
	live := func() *pocket.DeskThread {
		if len(supplied) == 0 {
			if t := a.desk.thread(id); t != nil {
				return t
			}
		}
		return th
	}
	detail := func() *pocket.DeskThreadDetail {
		if len(supplied) > 0 {
			return supplied[0]
		}
		if a.desk.details != nil {
			return a.desk.details.m[id]
		}
		return nil
	}
	if len(supplied) == 0 {
		// The reports are read once for each cache of the Desk's details:
		// a Desk read starts a new cache.
		var asked *threadDetails
		cx.Effect(func() {
			a.revision()
			if a.desk.details == nil || a.desk.details != asked {
				a.threadDetail(id)
				asked = a.desk.details
			}
		})
	}
	head := derive(a, cx, func() threadView {
		t := live()
		v := threadView{ID: t.ID, State: threadStateLabel(t), Tone: threadTone(t), Title: t.Title}
		var facts []string
		for _, ag := range t.Agents {
			facts = append(facts, a.agentName(ag))
		}
		if t.Repo != "" {
			facts = append(facts, t.Repo)
		}
		if t.Next != "" && t.Next != "none" {
			facts = append(facts, "next: "+a.agentName(t.Next))
		}
		v.Facts = strings.Join(facts, " · ")
		if s := a.sessionForThread(t); s != nil {
			v.Session, v.Step = s.ID, a.lastStep(s.ID)
		}
		return v
	}, func(cx *core.Scope, v threadView) core.Node {
		kids := []core.Node{core.View{Style: core.Style{Gap: workspaceui.SpaceXS}, Children: []core.Node{
			row(mono(v.ID), pill(v.State, v.Tone)),
			core.Text{Content: v.Title, Style: ui.TypeLabel},
			caption(v.Facts),
		}}}
		if v.Session != 0 {
			session := v.Session
			kids = append(kids, core.View{Style: core.Style{AlignItems: core.AlignStart}, Children: []core.Node{primary("Open the session", a.on(func() { a.open(session) }))}})
			if v.Step != "" {
				kids = append(kids, caption("Now: "+truncate(v.Step, 120)))
			}
		}
		return stack(kids...)
	})
	// The owner's actions draw from the thread themselves; their fields
	// keep what the person types while the thread changes.
	actions := a.threadActions(cx, live())
	rest := derive(a, cx, func() threadView {
		t := live()
		v := threadView{Open: slices.Clone(t.Open), PRs: slices.Clone(t.PRs), Reviews: slices.Clone(t.Reviews),
			Resolved: slices.Clone(t.Resolved), Answered: slices.Clone(t.Answered)}
		if t.Watch != nil {
			v.Watch = watchLines(t.Watch)
		}
		d := detail()
		if d != nil && len(d.Reports) > 0 {
			v.ReportCount = len(d.Reports)
			for i := len(d.Reports) - 1; i >= 0 && i >= len(d.Reports)-3; i-- {
				r := d.Reports[i]
				v.Reports = append(v.Reports, threadReport{Key: "report:" + t.ID + ":" + strconv.Itoa(i), Title: truncate(firstLine(r.Text), 70),
					When: clock(r.At.Time()), Text: linkDeskIDs(linkDeskPaths(linkArtifacts(r.Text, a.artifactHint(t)))),
					Artifacts: refIDs(r.Text), Prefer: a.artifactPrefer(t)})
			}
		}
		events := t.Events
		if d != nil && len(d.Thread.Events) > 0 {
			events = d.Thread.Events
		}
		for i := len(events) - 1; i >= 0; i-- {
			v.Events = append(v.Events, [2]string{clock(events[i].At.Time()), events[i].Text})
		}
		return v
	}, a.threadDetails)
	return core.View{TestID: "thread-context", Style: core.Style{Gap: workspaceui.SpaceM}, Children: []core.Node{head, actions, rest}}
}

// threadDetails draws a thread's sections: what keeps it open, its PRs,
// reviews, watch, resolved and answered asks, reports and events.
func (a *App) threadDetails(cx *core.Scope, v threadView) core.Node {
	var kids []core.Node
	add := func(heading, aside string, rows ...core.Node) {
		kids = append(kids, column(append([]core.Node{quietHeading(cx, heading, aside)}, rows...)...))
	}
	if len(v.Open) > 0 {
		var rows []core.Node
		for _, o := range v.Open {
			rows = append(rows, caption("• "+o))
		}
		add("Keeps it open", "", rows...)
	}
	if len(v.PRs) > 0 {
		var rows []core.Node
		for _, pr := range v.PRs {
			rows = append(rows, a.prRow(cx, pr))
		}
		add("Pull requests", "", rows...)
	}
	if len(v.Reviews) > 0 {
		var rows []core.Node
		for _, r := range v.Reviews {
			rows = append(rows, reviewRow(cx, r))
		}
		add("Reviews", "", rows...)
	}
	if len(v.Watch) > 0 {
		var rows []core.Node
		for _, line := range v.Watch {
			rows = append(rows, caption(line))
		}
		add("Watch", "", rows...)
	}
	if len(v.Resolved) > 0 {
		var rows []core.Node
		for _, ask := range v.Resolved {
			r := []core.Node{clamped(ask.ID+" · "+ask.Text, ui.TypeCaption, 2), clamped(ask.Why, ui.TypeBody, 2)}
			if ask.By != "" {
				r = append(r, caption("by "+ask.By))
			}
			rows = append(rows, core.View{Style: core.Style{Gap: workspaceui.SpaceXS}, Children: r})
		}
		add("Resolved or withdrawn", "", rows...)
	}
	if len(v.Answered) > 0 {
		var rows []core.Node
		for _, an := range v.Answered {
			rows = append(rows, core.View{Style: core.Style{Gap: workspaceui.SpaceXS}, Children: []core.Node{
				caption(an.ID + " · " + truncate(firstLine(an.Text), 80)),
				clamped("→ "+an.Words, ui.TypeBody, 2),
			}})
		}
		add("Answered", "", rows...)
	}
	if len(v.Reports) > 0 {
		var rows []core.Node
		for _, r := range v.Reports {
			rows = append(rows, a.threadReportRow(cx, r))
		}
		add("Reports", strconv.Itoa(v.ReportCount), rows...)
	}
	if len(v.Events) > 0 {
		var rows []core.Node
		for _, e := range v.Events {
			rows = append(rows, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: workspaceui.SpaceS}, Children: []core.Node{
				core.Text{Content: e[0], Style: ui.TypeCaption.Merge(core.Style{Width: core.Pt(eventClockWidth), FlexShrink: 0})},
				clamped(e[1], ui.TypeCaption, 2),
			}})
			if files := a.deskFileButtons(cx, e[1]); files != nil {
				rows = append(rows, files)
			}
		}
		add("Events", "", rows...)
	}
	if len(kids) == 0 {
		return nil
	}
	return stack(kids...)
}

// threadReportRow is a report's quiet line that opens to show it.
func (a *App) threadReportRow(cx *core.Scope, r threadReport) core.Node {
	open := follow(a, func() bool { return a.tr.open[r.Key] })
	return ui.Collapsible{Open: open, OnOpenChange: func(o bool) {
		if a.tr.open == nil {
			a.tr.open = map[string]bool{}
		}
		a.tr.open[r.Key] = o
		a.changed()
	}, Trigger: []core.Node{row(ui.Icon(lucide.ClipboardList, 14, ui.ColorsOf(cx).Muted), lineText(r.Title, ui.TypeBody), caption(r.When))},
		Content: column(a.markdown(r.Text), a.artifactButtons(cx, r.Artifacts, r.Prefer))}
}

// reviewRow is a review verdict: its outcome, who and how, and the PR and
// head it names.
func reviewRow(cx *core.Scope, r pocket.DeskReview) core.Node {
	tone := workspaceui.Warning
	switch r.Outcome {
	case "ready":
		tone = workspaceui.Success
	case "not-ready":
		tone = workspaceui.Danger
	}
	return core.View{Style: core.Style{Gap: workspaceui.SpaceXS}, Children: []core.Node{
		row(pill(r.Outcome, tone), core.Text{Content: reviewLine(r), Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1, FlexShrink: 1})}),
		row(core.Text{Content: reviewRef(r), Style: ui.TypeCode.Merge(core.Style{FlexShrink: 1}), Selectable: core.SelectableOn},
			core.Text{Content: clock(r.At.Time()), Style: ui.TypeCaption.Merge(core.Style{FlexShrink: 0})}),
	}}
}

// prRow is a thread's PR: its state, ref, readiness and level, and title;
// a press opens it in the browser.
func (a *App) prRow(cx *core.Scope, pr pocket.DeskPR) core.Node {
	colors := ui.ColorsOf(cx)
	kids := []core.Node{pill(strings.ToLower(firstNonEmpty(pr.State, "?")), prTone(pr.State)),
		core.Text{Content: pr.Ref, MaxLines: 1, Style: ui.TypeCode.Merge(core.Style{FlexShrink: 0})}}
	if pr.Ready || pr.Next == "brian" {
		kids = append(kids, pill("ready", workspaceui.Success))
	}
	if pr.Level != "" {
		kids = append(kids, pill(pr.Level, levelTone(pr.Level)))
	}
	kids = append(kids, lineText(pr.Title, ui.TypeCaption))
	u := pr.URL
	return core.View{Role: core.RoleButton, Label: "Open " + pr.Ref, Disabled: func() bool { return u == "" },
		OnPress: func(core.PressEvent) {
			if webURL(u) {
				a.openURL(u)
			}
		},
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, Padding: core.Symmetric(workspaceui.SpaceXS, workspaceui.SpaceS),
			CornerRadius: ui.RadiusControl, MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
		Children:  kids}
}

// webURL reports whether u is a web or mail address, the only ones a PR
// row opens.
func webURL(u string) bool {
	p, err := url.Parse(u)
	return err == nil && (p.Scheme == "https" || p.Scheme == "http" || p.Scheme == "mailto")
}
