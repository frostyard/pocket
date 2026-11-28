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

type numberRecords struct {
	open, loading bool
	query         pocket.DashboardQuery
	metric, err   string
	data          *pocket.DashboardRecords
}

func (a *App) openNumberRecords(query pocket.DashboardQuery, metric string) {
	r := &numberRecords{open: true, loading: true, query: query, metric: metric}
	a.desk.records = r
	var data *pocket.DashboardRecords
	a.request("Reading dashboard records", func(ctx context.Context, c *pocket.Client) error {
		var err error
		data, err = c.DashboardRecords(ctx, query)
		return err
	}, func(err error) {
		if a.desk.records != r {
			return
		}
		r.loading = false
		if err != nil {
			r.err = err.Error()
		} else {
			r.data = data
		}
	})
}

func recordThreadMatches(metric, kind string) bool {
	switch metric {
	case "Completion":
		return kind == "success" || kind == "abandoned" || kind == "failed"
	case "Closed well", "Cycle time":
		return kind == "success"
	case "In motion now":
		return kind == "now"
	case "PRs merged":
		return false
	}
	return true
}

// A historical metric can name a thread outside the Desk's seven-day window.
type numberThread struct {
	id      string
	loading bool
	detail  *pocket.DeskThreadDetail
	err     string
}

func (a *App) openNumberThread(id string) {
	a.goPlace("x:motion")
	a.threadSel = id
	if a.desk.thread(id) != nil {
		a.desk.recordThread = nil
		return
	}
	n := &numberThread{id: id, loading: true}
	a.desk.recordThread = n
	var detail *pocket.DeskThreadDetail
	a.request("Reading historical thread "+id, func(ctx context.Context, c *pocket.Client) error {
		var err error
		detail, err = c.DeskThread(ctx, id)
		return err
	}, func(err error) {
		if a.desk.recordThread != n {
			return
		}
		n.loading = false
		if err != nil {
			n.err = err.Error()
		} else {
			n.detail = detail
		}
	})
}

// numberFilterView is what the numbers' filters show, a plain value.
type numberFilterView struct {
	Owners, Repos     []string
	Owner, Repo       string
	Showing, Coverage string
	Limitations       []string
}

// numberFilterView says what the filters show.
func (a *App) numberFilterView(d *pocket.Dashboard) numberFilterView {
	owners := append([]string{"All owners"}, d.Choices.Owners...)
	repos := append([]string{"All repositories"}, d.Choices.Repos...)
	owner := firstNonEmpty(a.desk.dashOwner, owners[0])
	repo := firstNonEmpty(a.desk.dashRepo, repos[0])
	if !slices.Contains(owners, owner) {
		owners = append(owners, owner)
	}
	if !slices.Contains(repos, repo) {
		repos = append(repos, repo)
	}
	f := numberFilterView{Owners: owners, Repos: repos, Owner: owner, Repo: repo,
		Showing:  "Showing " + firstNonEmpty(a.desk.dashShown.Repo, a.desk.dashShown.Owner, "all Desk work") + " · UTC days",
		Coverage: "Coverage: " + firstNonEmpty(d.Coverage.Status, "not reported") + " · from " + firstNonEmpty(d.Coverage.BoundaryDay, "unknown")}
	for _, l := range d.Coverage.Limitations {
		f.Limitations = append(f.Limitations, l.Text)
	}
	return f
}

// numberDefinitions say how the numbers are counted.
var numberDefinitions = []string{
	"Completion: successful latest closures divided by successful, abandoned and failed closures. Dropped, frozen and unknown outcomes are excluded.",
	"Closed well and cycle time: successful closures in this range; cycle time is the median from thread start to close. In motion is the state now.",
	"PRs: Desk-tracked PRs counted by their GitHub lifecycle times. Time to solve runs from issue creation to its resolving merge.",
	"Tokens and cost: dated assistant usage of Desk-linked sessions and subagents. Cost is recorded USD, not an invoice; missing cost remains unknown. Shared supervisor and Clerk sessions are excluded.",
}

// numberFilters choose whose numbers show, read them again, and open
// their records; under them, what the numbers cover and how they count.
func (a *App) numberFilters(cx *core.Scope, f numberFilterView) core.Node {
	options := func(values []string) []ui.Option[string] {
		out := make([]ui.Option[string], 0, len(values))
		for _, v := range values {
			out = append(out, ui.Option[string]{Value: v, Label: v})
		}
		return out
	}
	owners, repos := f.Owners, f.Repos
	controls := wrapRow(
		ui.Select[string]{Label: "GitHub owner", TestID: "numbers-owner", Options: options(owners), Value: func() string { return f.Owner },
			OnChange: func(owner string) {
				if owner == f.Owner {
					return
				}
				a.desk.dashOwner = owner
				if owner == owners[0] {
					a.desk.dashOwner = ""
				}
				a.desk.dashRepo = ""
				a.desk.records = nil
				a.loadDashboard(a.desk.dashDays)
				a.changed()
			}},
		ui.Select[string]{Label: "Repository", TestID: "numbers-repo", Options: options(repos), Value: func() string { return f.Repo },
			OnChange: func(repo string) {
				if repo == f.Repo {
					return
				}
				a.desk.dashRepo = repo
				if repo == repos[0] {
					a.desk.dashRepo = ""
				}
				a.desk.dashOwner = ""
				a.desk.records = nil
				a.loadDashboard(a.desk.dashDays)
				a.changed()
			}},
		ui.Button{Text: "Refresh numbers", Variant: ui.ButtonSecondary, Disabled: follow(a, func() bool { return a.desk.dashLoading }),
			OnPress: a.on(func() { a.loadDashboard(a.desk.dashDays) })},
		button("All records", a.on(func() { a.openNumberRecords(a.desk.dashShown, "All records") })),
		button("Unattributed records", a.on(func() {
			q := a.desk.dashShown
			q.Owner, q.Repo = "", ""
			q.Unattributed = true
			a.openNumberRecords(q, "All records")
		})),
	)
	out := []core.Node{controls, muted(cx, f.Showing), muted(cx, f.Coverage)}
	for _, l := range f.Limitations {
		out = append(out, muted(cx, l))
	}
	out = append(out, a.deskFold(cx, "number-definitions", lucide.Info, "How these numbers are counted", "", nil, func(*core.Scope) core.Node {
		lines := make([]core.Node, 0, len(numberDefinitions))
		for _, line := range numberDefinitions {
			lines = append(lines, body(line))
		}
		return column(lines...)
	}))
	return core.View{TestID: "numbers-filters", Style: core.Style{Gap: workspaceui.SpaceS}, Children: out}
}

// numberRecordsOpen is what the records dialog opens on: its metric and
// scope.
type numberRecordsOpen struct {
	Open          bool
	Metric, Scope string
}

// numberRecordsView is the records the dialog lists, a plain value.
type numberRecordsView struct {
	Loading   bool
	Err       string
	Has       bool
	Threads   []numberRecordThread
	PRs       []numberRecordPR
	Truncated string
}

// numberRecordThread is a thread of the records.
type numberRecordThread struct {
	ID, Line string
	Gone     bool
}

// numberRecordPR is a PR of the records, and the threads it names.
type numberRecordPR struct {
	Ref, Line string
	Threads   []string
}

// numberRecordsDialog lists the records behind a number: its threads,
// each leading to the thread, and its PRs.
func (a *App) numberRecordsDialog(cx *core.Scope) core.Node {
	return derive(a, cx, func() numberRecordsOpen {
		r := a.desk.records
		if r == nil || !r.open {
			return numberRecordsOpen{}
		}
		scope := firstNonEmpty(r.query.Repo, r.query.Owner, "all Desk work")
		if r.query.Unattributed {
			scope = "unattributed work"
		}
		return numberRecordsOpen{Open: true, Metric: r.metric, Scope: r.query.From + " to " + r.query.To + " · " + scope}
	}, func(cx *core.Scope, o numberRecordsOpen) core.Node {
		if !o.Open {
			return nil
		}
		closeRecords := func() {
			if r := a.desk.records; r != nil {
				r.open = false
			}
			a.changed()
		}
		return ui.Dialog{Title: o.Metric, Description: o.Scope, TestID: "number-records-dialog", Style: core.Style{Width: core.Pt(recordsWidth)},
			StyleFunc: workspaceui.DialogPanel(cx), Open: func() bool { return true },
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					closeRecords()
				}
			},
			Children: []core.Node{ui.ScrollView{Style: core.Style{MaxHeight: core.Pt(recordsHeight)}, Children: []core.Node{
				derive(a, cx, a.numberRecordsView, a.numberRecordsBody),
			}}},
			Footer: []core.Node{ui.Button{Text: "Close", Variant: ui.ButtonPrimary, OnPress: closeRecords}}}
	})
}

// The records dialog's room.
const (
	recordsWidth  core.Points = 700
	recordsHeight core.Points = 460
)

// numberRecordsView says what the records dialog lists.
func (a *App) numberRecordsView() numberRecordsView {
	r := a.desk.records
	if r == nil {
		return numberRecordsView{}
	}
	v := numberRecordsView{Loading: r.loading, Err: r.err, Has: r.data != nil}
	if r.data == nil {
		return v
	}
	for _, th := range r.data.Threads {
		if !recordThreadMatches(r.metric, th.Kind) {
			continue
		}
		v.Threads = append(v.Threads, numberRecordThread{ID: th.ID, Gone: th.Gone, Line: th.Kind + " · " + firstNonEmpty(th.Repo, "unattributed") + " · " + th.State})
	}
	if r.metric == "All records" || r.metric == "PRs merged" {
		for _, pr := range r.data.PRs {
			if r.metric == "PRs merged" && !slices.Contains(pr.Events, "merged") {
				continue
			}
			v.PRs = append(v.PRs, numberRecordPR{Ref: pr.Ref, Line: pr.State + " · " + strings.Join(pr.Events, ", "), Threads: pr.Threads})
		}
	}
	if t := r.data.Truncated; t.Threads+t.PRs > 0 {
		v.Truncated = fmt.Sprintf("The server omitted %d threads and %d PRs at its record limit.", t.Threads, t.PRs)
	}
	return v
}

// numberRecordsBody draws the records: loading, failed, or the threads
// and PRs that match the metric.
func (a *App) numberRecordsBody(cx *core.Scope, v numberRecordsView) core.Node {
	if v.Loading {
		return column(loading(), muted(cx, "Reading records…"))
	}
	if v.Err != "" {
		return failed("Reading records", v.Err, a.on(func() {
			if r := a.desk.records; r != nil {
				a.openNumberRecords(r.query, r.metric)
			}
		}))
	}
	if !v.Has {
		return nil
	}
	toThread := func(id string) func() {
		return a.on(func() {
			if r := a.desk.records; r != nil {
				r.open = false
			}
			a.openNumberThread(id)
		})
	}
	var out []core.Node
	for _, th := range v.Threads {
		var lead core.Node
		if th.Gone {
			lead = mono(th.ID + " (no longer on the Desk)")
		} else {
			lead = ui.Button{Text: th.ID, Variant: ui.ButtonSecondary, TestID: "record-" + th.ID, OnPress: toThread(th.ID)}
		}
		out = append(out, wrapRow(lead, muted(cx, th.Line)))
	}
	for _, pr := range v.PRs {
		out = append(out, strong(pr.Ref), muted(cx, pr.Line))
		var threads []core.Node
		for _, id := range pr.Threads {
			threads = append(threads, ui.Button{Text: id, Variant: ui.ButtonSecondary, TestID: "record-pr-" + pr.Ref + "-" + id, OnPress: toThread(id)})
		}
		if len(threads) > 0 {
			out = append(out, wrapRow(threads...))
		}
	}
	if len(v.Threads)+len(v.PRs) == 0 {
		out = append(out, muted(cx, "No matching records."))
	}
	if v.Truncated != "" {
		out = append(out, muted(cx, v.Truncated))
	}
	return core.View{TestID: "number-records", Style: core.Style{Gap: workspaceui.SpaceS}, Children: out}
}

// numberThreadView is how the read of a thread outside the Desk's
// window goes.
type numberThreadView struct {
	ID, Err          string
	Loading, Present bool
}

// numberThreadContext is the right panel of a thread a record led to
// that the Desk's last read does not hold: read on its own, with Read
// thread again when the read failed. It is nil for another thread.
func (a *App) numberThreadContext(cx *core.Scope) core.Node {
	n := a.desk.recordThread
	if n == nil || n.id != a.threadSel {
		return nil
	}
	return derive(a, cx, func() numberThreadView {
		n := a.desk.recordThread
		if n == nil || n.id != a.threadSel {
			return numberThreadView{}
		}
		return numberThreadView{ID: n.id, Err: n.err, Loading: n.loading, Present: n.detail != nil}
	}, func(cx *core.Scope, v numberThreadView) core.Node {
		switch {
		case v.ID == "":
			return nil
		case v.Loading:
			return column(loading(), muted(cx, "Reading "+v.ID+"…"))
		case v.Err != "":
			id := v.ID
			return workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: "Could not read " + id + ": " + v.Err,
				Action: "Read thread again", OnAction: a.on(func() { a.openNumberThread(id) })}
		case v.Present:
			n := a.desk.recordThread
			return a.threadContext(cx, &n.detail.Thread, n.detail)
		}
		return nil
	})
}
