package main

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"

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

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) inboxPane(cx *core.Scope) core.Node { return notPorted("inboxPane") }

func (a *App) inboxContext(cx *core.Scope) core.Node { return nil }

func (a *App) threadContext(cx *core.Scope, th *pocket.DeskThread, supplied ...*pocket.DeskThreadDetail) core.Node {
	return nil
}
