package main

import (
	"context"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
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

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) numberThreadContext(cx *core.Scope) core.Node { return nil }

func (a *App) numberRecordsDialog(cx *core.Scope) core.Node { return nil }
