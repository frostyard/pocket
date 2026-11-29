package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

func reviewOrder(level string) int {
	switch level {
	case "L4":
		return 0
	case "L3":
		return 1
	case "L2":
		return 2
	case "L1/L2":
		return 3
	case "L1":
		return 4
	}
	return 5
}

// Capture the last look before stamping this visit; subsequent refreshes keep
// the same baseline, so fresh marks do not vanish as soon as seen succeeds.
func (a *App) stampDeskSeen() {
	if a.desk.view == nil {
		return
	}
	a.desk.seenPending = false
	a.desk.seenBefore = a.desk.view.Seen
	a.desk.seenReady = true
	a.request("Marking the Desk seen", func(ctx context.Context, c *pocket.Client) error { return c.DeskSeen(ctx) }, func(err error) {
		if err != nil {
			a.toast("Could not mark the Desk seen: " + err.Error())
		}
	})
}

func (a *App) loadCompletedPlans() {
	if a.desk.completedLoading {
		return
	}
	a.desk.completedLoading = true
	client := a.link.client
	var plans []pocket.CompletedPlan
	a.request("Reading completed plans", func(ctx context.Context, c *pocket.Client) error {
		var err error
		plans, err = c.CompletedPlans(ctx)
		return err
	}, func(err error) {
		if a.link.client != client {
			return
		}
		a.desk.completedLoading = false
		a.desk.completedLoaded = true
		if err != nil {
			a.desk.completedErr = err.Error()
		} else {
			a.desk.completed = plans
			a.desk.completedErr = ""
		}
	})
}

// deskFold is a quiet line that opens to show content, built only while
// open. Its open state is the transcript's folds' (a.tr.open), as the
// MyGo client's disclosureRow kept it; opened says it opened.
func (a *App) deskFold(cx *core.Scope, key string, icon func() *core.SVG, heading, aside string, opened func(), content func(*core.Scope) core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	trigger := []core.Node{ui.Icon(icon, headIcon, colors.Muted), core.Text{Content: heading, MaxLines: 1, Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)}}
	if aside != "" {
		trigger = append(trigger, muted(cx, aside))
	}
	return core.View{TestID: "fold-" + key, Style: core.Style{Padding: core.Symmetric(workspaceui.SpaceXS, workspaceui.SpaceS), CornerRadius: ui.RadiusInset, BorderWidth: hairline},
		StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Border()} },
		Children: []core.Node{ui.Collapsible{Variant: ui.CollapsibleArrowLeft, Text: heading, Trigger: trigger,
			Open: follow(a, func() bool { return a.tr.open[key] }),
			OnOpenChange: func(open bool) {
				if a.tr.open == nil {
					a.tr.open = map[string]bool{}
				}
				a.tr.open[key] = open
				if open && opened != nil {
					opened()
				}
				a.changed()
			},
			Content: core.Dynamic(content)}}}
}

// deskExtrasView is which of the supplementary lists show, a plain value.
type deskExtrasView struct {
	PlansDone, OtherPRs int
	Issues              bool
	IssueCount          int
}

// completedPlansView is the completed plans as the list shows them.
type completedPlansView struct {
	Loading bool
	Err     string
	Plans   []completedPlan
}

// completedPlan is a completed plan's lines.
type completedPlan struct {
	ID, Head, Line string
	Session        int
}

// deskExtras are the Desk's supplementary lists: the completed plans,
// read when the list opens, the open PRs of other authors, and the
// issue queue. v is the Desk as the page drew; the lists follow its
// later reads.
func (a *App) deskExtras(cx *core.Scope, v *pocket.DeskView) core.Node {
	if v == nil {
		return nil
	}
	return derive(a, cx, func() deskExtrasView {
		var x deskExtrasView
		d := a.desk.view
		if d == nil {
			return x
		}
		x.PlansDone = d.PlansDone
		for _, n := range d.Others {
			if n > 0 {
				x.OtherPRs += n
			}
		}
		if d.Issues != nil {
			x.Issues, x.IssueCount = true, len(d.Issues.Items)
		}
		return x
	}, func(cx *core.Scope, x deskExtrasView) core.Node {
		out := []core.Node{a.deskFold(cx, "completed-plans", lucide.CircleCheck, "Completed plans", fmt.Sprint(x.PlansDone), a.readCompletedPlans, a.completedPlans)}
		if x.OtherPRs > 0 {
			out = append(out, a.deskFold(cx, "other-prs", lucide.GitPullRequest, "Other PRs", fmt.Sprint(x.OtherPRs), nil, a.otherPRs))
		}
		if x.Issues {
			out = append(out, a.deskFold(cx, "queued-issues", lucide.List, "Queued issues", fmt.Sprint(x.IssueCount), nil, a.queuedIssues))
		}
		return core.View{TestID: "desk-extras", Style: core.Style{Gap: workspaceui.SpaceS}, Children: out}
	})
}

// readCompletedPlans reads the completed plans the first time the list
// opens.
func (a *App) readCompletedPlans() {
	if !a.desk.completedLoaded && !a.desk.completedLoading {
		a.loadCompletedPlans()
	}
}

// completedPlans is the completed plans' list.
func (a *App) completedPlans(cx *core.Scope) core.Node {
	// A list open as the page draws reads them too.
	a.loadOnce(func() bool { return !a.desk.completedLoaded && !a.desk.completedLoading }, a.loadCompletedPlans)
	return derive(a, cx, func() completedPlansView {
		v := completedPlansView{Loading: a.desk.completedLoading, Err: a.desk.completedErr}
		for _, p := range a.desk.completed {
			line := fmt.Sprintf("%s · %s · %d rounds, %d failed", p.Outcome, a.agentName(p.Lead), p.Rounds, p.Failed)
			if p.Tasks != nil {
				line += fmt.Sprintf(" · %d/%d tasks", p.Tasks.Done, p.Tasks.Total)
			}
			v.Plans = append(v.Plans, completedPlan{ID: p.ID, Head: p.ID + " · " + p.Title, Line: line, Session: p.Session})
		}
		return v
	}, func(cx *core.Scope, v completedPlansView) core.Node {
		var out []core.Node
		if v.Loading {
			out = append(out, loading(), muted(cx, "Reading completed plans…"))
		}
		if v.Err != "" {
			out = append(out, failed("Completed plans", v.Err, nil))
		}
		out = append(out, ui.Button{Text: "Refresh completed plans", Variant: ui.ButtonSecondary, Disabled: func() bool { return v.Loading }, OnPress: a.on(a.loadCompletedPlans)})
		owner := a.planOwner()
		for _, p := range v.Plans {
			plan := p
			var actions []core.Node
			if owner {
				actions = append(actions, button("Read completed plan", a.on(func() { a.openPlan(plan.ID) })))
			}
			if plan.Session != 0 {
				actions = append(actions, button("Open planning session", a.on(func() { a.open(plan.Session) })))
			}
			item := []core.Node{strong(plan.Head), muted(cx, plan.Line)}
			if len(actions) > 0 {
				item = append(item, wrapRow(actions...))
			}
			out = append(out, core.View{Style: core.Style{Gap: workspaceui.SpaceXS}, Children: item})
		}
		return column(out...)
	})
}

// otherPRsView is the open PRs of other authors, by repository.
type otherPRsView struct {
	Repos []otherRepo
}

// otherRepo is a repository's open PRs by other authors.
type otherRepo struct {
	Head string
	PRs  []pocket.OtherPR
	More int
}

// otherPRs is the open PRs by other authors, from the Desk's last read.
func (a *App) otherPRs(cx *core.Scope) core.Node {
	return derive(a, cx, func() otherPRsView {
		var x otherPRsView
		v := a.desk.view
		if v == nil {
			return x
		}
		var repos []string
		for repo, n := range v.Others {
			if n > 0 {
				repos = append(repos, repo)
			}
		}
		slices.Sort(repos)
		for _, repo := range repos {
			x.Repos = append(x.Repos, otherRepo{Head: fmt.Sprintf("%s (%d)", repo, v.Others[repo]), PRs: v.OtherPRs[repo],
				More: v.Others[repo] - len(v.OtherPRs[repo])})
		}
		return x
	}, func(cx *core.Scope, x otherPRsView) core.Node {
		out := []core.Node{muted(cx, "Open PRs by other authors, from the Desk's last read.")}
		for _, r := range x.Repos {
			out = append(out, strong(r.Head))
			for _, pr := range r.PRs {
				out = append(out, a.extrasPRRow(cx, pr), muted(cx, "by "+pr.Author))
			}
			if r.More > 0 {
				out = append(out, muted(cx, fmt.Sprintf("%d more; the full list comes with the next Desk sweep.", r.More)))
			}
		}
		return column(out...)
	})
}

// extrasPRRow is an open PR of another author; a press opens it.
func (a *App) extrasPRRow(cx *core.Scope, pr pocket.OtherPR) core.Node {
	url := pr.URL
	return base.Button{Label: "Open " + pr.Ref, TestID: "other-pr-" + pr.Ref, Disabled: func() bool { return url == "" },
		OnPress:   func(core.PressEvent) { a.openURL(url) },
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, Padding: core.Symmetric(workspaceui.SpaceXS, workspaceui.SpaceS)},
		StyleFunc: workspaceui.SoftRows(cx),
		Children: []core.Node{
			pill("open", workspaceui.Accent),
			core.Text{Content: pr.Ref, MaxLines: 1, Style: ui.TypeCode},
			motionLine(cx, pr.Title, ui.TypeCaption, true),
		}}
}

// queuedIssueView is the issue queue as the list shows it.
type queuedIssueView struct {
	Off, OK    bool
	Err        string
	Incomplete string
	Items      []queuedIssue
	Ignored    []string
}

// queuedIssue is an issue of the queue.
type queuedIssue struct {
	Ref, Head, Who, Fixed, URL string
	Urgent, Unverified         bool
	Parts                      int
	Threads                    []threadTarget
}

// queuedIssues is the Desk's issue queue: each issue with its owner, the
// signal that queued it, who made it and when, its threads and the PRs
// that fix it; a read that is not complete; and the signals that do not
// count.
func (a *App) queuedIssues(cx *core.Scope) core.Node {
	return derive(a, cx, func() queuedIssueView {
		var x queuedIssueView
		v := a.desk.view
		if v == nil || v.Issues == nil {
			return x
		}
		q := v.Issues
		x.Off, x.OK, x.Err = q.Off, q.OK, q.Error
		if len(q.Incomplete) > 0 {
			x.Incomplete = "queue read incomplete: " + strings.Join(q.Incomplete, ", ")
		}
		now := a.serverNow()
		for _, it := range q.Items {
			owner := "no owner"
			switch {
			case it.Agent != "" && len(it.Owners) > 1:
				owner = fmt.Sprintf("%s (owned by %d agents)", a.agentName(it.Agent), len(it.Owners))
			case it.Agent != "":
				owner = a.agentName(it.Agent)
			case len(it.Owners) > 0:
				owner = strings.Join(it.Owners, ", ")
			}
			signal := strings.Join(it.Names, ", ")
			if signal == "" {
				signal = it.Signal
			}
			who := []string{owner}
			if len(it.Threads) == 0 {
				who = append(who, "not started")
			}
			if signal != "" {
				who = append(who, signal)
			}
			by := it.By
			if it.At != 0 {
				when := ago(now, it.At.Time()) + " ago"
				if when == "now ago" {
					when = "just now"
				}
				by = strings.Trim(by+", "+when, ", ")
			}
			if by != "" {
				who = append(who, by)
			}
			item := queuedIssue{Ref: it.Ref, Head: it.Ref + " · " + it.Title, URL: it.URL, Urgent: it.Urgent, Unverified: it.Unverified,
				Parts: it.Parts, Who: strings.Join(who, " · ")}
			if len(it.FixedBy) > 0 {
				item.Fixed = "Fixed by " + strings.Join(it.FixedBy, ", ")
			}
			for _, th := range it.Threads {
				item.Threads = append(item.Threads, threadTarget{ID: th.ID, Label: th.ID + " · " + th.Word})
			}
			x.Items = append(x.Items, item)
		}
		for _, ig := range q.Ignored {
			line := ig.Ref + " · " + ig.Signal + " by " + firstNonEmpty(ig.Actor, "unknown")
			if ig.At != 0 {
				line += " · " + clock(ig.At.Time())
			}
			x.Ignored = append(x.Ignored, line)
		}
		return x
	}, func(cx *core.Scope, x queuedIssueView) core.Node {
		var out []core.Node
		if x.Off {
			out = append(out, muted(cx, "The issue queue read is off."))
		} else if !x.OK {
			out = append(out, failed("Issue queue", x.Err, a.on(a.loadDesk)))
		}
		if x.Incomplete != "" {
			out = append(out, workspaceui.Banner{Tone: workspaceui.Warning, Icon: lucide.TriangleAlert, Text: x.Incomplete})
		}
		for _, it := range x.Items {
			item := []core.Node{strong(it.Head)}
			var marks []core.Node
			if it.Urgent {
				marks = append(marks, pill("urgent", workspaceui.Warning))
			}
			if it.Parts > 0 {
				marks = append(marks, pill(plural(it.Parts, "part merged", "parts merged"), workspaceui.Success))
			}
			if it.Unverified {
				marks = append(marks, ui.Tooltip{Text: "The last read could not prove it: it stays until a read does.", Trigger: pill("unverified", workspaceui.Warning)})
			}
			if len(marks) > 0 {
				item = append(item, wrapRow(marks...))
			}
			item = append(item, muted(cx, it.Who))
			if it.Fixed != "" {
				item = append(item, muted(cx, it.Fixed))
			}
			var actions []core.Node
			if url := it.URL; url != "" {
				actions = append(actions, button("Open issue", func() { a.openURL(url) }))
			}
			for _, th := range it.Threads {
				thread := th.ID
				actions = append(actions, button(th.Label, a.on(func() { a.threadSel = thread })))
			}
			if len(actions) > 0 {
				item = append(item, wrapRow(actions...))
			}
			out = append(out, core.View{TestID: "issue-" + it.Ref, Style: core.Style{Gap: workspaceui.SpaceXS}, Children: item})
		}
		if len(x.Ignored) > 0 {
			ignored := []core.Node{strong("Not counted")}
			for _, line := range x.Ignored {
				ignored = append(ignored, muted(cx, line))
			}
			out = append(out, core.View{TestID: "issues-ignored", Style: core.Style{Gap: workspaceui.SpaceXS}, Children: ignored})
		}
		if len(x.Items) == 0 && len(x.Ignored) == 0 && x.OK && !x.Off {
			out = append(out, muted(cx, "No issue waits in the queue."))
		}
		if len(out) == 0 {
			return muted(cx, "No issue waits in the queue.")
		}
		return column(out...)
	})
}
