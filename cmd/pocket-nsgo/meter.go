package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// meterNote says what the Subscriptions card counts.
const meterNote = "Account-wide: the filters do not apply. The percent and the reset come from the provider. List price is what the answers would cost at the API's prices, not money spent on a subscription."

// meterGauge is a fresh reading's bar: its percent and its label.
type meterGauge struct {
	Percent float64
	Label   string
}

// meterRow is 1 provider's row of the Subscriptions card, as the web card's
// meterRows (pi-pocket-team desk-web/dashboard.js) makes it. State is the
// main window's reading state, or "none" with no provider report. A fresh
// reading has a gauge; the other states have Status in its place. Line is
// the server's line, empty when Status already holds it.
type meterRow struct {
	Provider, Label, State string
	Gauge                  *meterGauge
	Status                 string
	Line, Grants, Ledger   string
}

// meterRows makes the card's rows from the dashboard's meter, with no
// projection of its own: the texts are the server's.
func meterRows(m *pocket.MeterView) []meterRow {
	if m == nil {
		return nil
	}
	rows := make([]meterRow, 0, len(m.Providers))
	for _, p := range m.Providers {
		row := meterRow{
			Provider: p.Provider,
			Label:    p.Label,
			Line:     p.Line,
			Grants:   meterGrantsText(p, m.At),
			Ledger:   meterLedgerText(p.Ledger),
		}
		var main *pocket.MeterWindow
		for i := range p.Windows {
			if p.Windows[i].ID == p.MainWindowID {
				main = &p.Windows[i]
				break
			}
		}
		switch {
		case main == nil:
			row.State = "none"
			row.Status = strings.TrimPrefix(p.Line, p.Label+": ")
			row.Line = ""
		case main.State == "awaiting":
			row.State = "awaiting"
			row.Status = "reset passed, awaiting provider report"
		case main.State == "stale":
			row.State = "stale"
			minutes := int64(0)
			if p.ReadAt != nil {
				minutes = max(0, int64(math.Floor(float64(m.At-*p.ReadAt)/60000)))
			}
			row.Status = fmt.Sprintf("%s %s%% used, read %d min ago", main.Label, meterPercent(main.Percent), minutes)
		default:
			row.State = "fresh"
			pct := 0.0
			if main.Percent != nil {
				pct = *main.Percent
			}
			row.Gauge = &meterGauge{Percent: pct, Label: fmt.Sprintf("%s%% of the %s used", meterPercent(main.Percent), main.Label)}
		}
		rows = append(rows, row)
	}
	return rows
}

// meterPercent writes a percent as the server sends it: "95", "12.5"; "?"
// when it is unknown.
func meterPercent(p *float64) string {
	if p == nil {
		return "?"
	}
	return meterNumber(*p)
}

// meterNumber writes a number as the server sends it: "2", "1.5".
func meterNumber(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// meterGrantsText groups the granted resets by label: "resets granted:
// Weekly ×2 (first expires in 26d) · Fable ×2"; or "grants: <note>"; or
// empty. Times count from the view's at.
func meterGrantsText(p pocket.MeterProvider, at pocket.Millis) string {
	if len(p.Grants) == 0 {
		if p.GrantsNote != "" {
			return "grants: " + p.GrantsNote
		}
		return ""
	}
	type group struct {
		label string
		left  float64
		first *pocket.Millis
	}
	var groups []*group
	for _, g := range p.Grants {
		var cur *group
		for _, each := range groups {
			if each.label == g.Label {
				cur = each
				break
			}
		}
		if cur == nil {
			cur = &group{label: g.Label}
			groups = append(groups, cur)
		}
		cur.left += g.ResetsLeft
		if g.EndsAt != nil && (cur.first == nil || *g.EndsAt < *cur.first) {
			end := *g.EndsAt
			cur.first = &end
		}
	}
	parts := make([]string, 0, len(groups))
	for _, g := range groups {
		part := g.label + " ×" + meterNumber(g.left)
		if g.first != nil {
			part += " (first expires in " + meterLeft(int64(*g.first-at)) + ")"
		}
		parts = append(parts, part)
	}
	return "resets granted: " + strings.Join(parts, " · ")
}

// meterLeft writes a time left as "26d" or "5h", floored.
func meterLeft(ms int64) string {
	const hour, day = 3_600_000, 86_400_000
	if ms >= day {
		return fmt.Sprintf("%dd", ms/day)
	}
	return fmt.Sprintf("%dh", max(0, int64(math.Floor(float64(ms)/hour))))
}

// meterLedgerText writes the ledger at list price: "list price: $70 last
// hour, $228 today, $2,263 in 7 days (partial); top: model $2,263".
func meterLedgerText(l pocket.MeterLedger) string {
	text := fmt.Sprintf("list price: %s last hour, %s today, %s in 7 days", wholeDollars(l.LastHour), wholeDollars(l.Today), wholeDollars(l.Days7))
	if l.Partial {
		text += " (partial)"
	}
	if len(l.Top) > 0 {
		top := make([]string, 0, len(l.Top))
		for _, item := range l.Top {
			top = append(top, item.Model+" "+wholeDollars(item.Cost))
		}
		text += "; top: " + strings.Join(top, ", ")
	}
	if l.UnknownCost != nil && *l.UnknownCost > 0 {
		text += fmt.Sprintf("; %d answers with no cost", *l.UnknownCost)
	}
	return text
}

// wholeDollars writes US dollars rounded to whole dollars, with thousands
// commas: "$2,263".
func wholeDollars(usd float64) string {
	n := int64(math.Round(usd))
	sign := ""
	if n < 0 {
		sign, n = "-", -n
	}
	digits := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return sign + "$" + b.String()
}

// meterCard is the Subscriptions card: each provider's main window, as
// a gauge while its reading is fresh, its status otherwise, then the
// server's lines: its reading, the resets granted and the list price.
func (a *App) meterCard(cx *core.Scope, rows []meterRow) core.Node {
	var out []core.Node
	for _, r := range rows {
		item := []core.Node{strong(r.Label)}
		if g := r.Gauge; g != nil {
			pct := g.Percent
			variant := ui.MeterAccent
			switch {
			case pct >= 90:
				variant = ui.MeterDanger
			case pct >= 75:
				variant = ui.MeterWarn
			}
			item = append(item, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceM}, Children: []core.Node{
				core.View{Label: g.Label, Role: core.RoleProgressBar, Style: core.Style{Width: core.Pt(meterWidth), FlexShrink: 0}, Children: []core.Node{
					ui.Meter{Value: func() float64 { return pct / 100 }, Variant: variant},
				}},
				core.Text{Content: g.Label, Style: ui.TypeBody.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)})},
			}})
		} else {
			item = append(item, body(r.Status))
		}
		if r.Line != "" {
			item = append(item, body(r.Line))
		}
		if r.Grants != "" {
			item = append(item, body(r.Grants))
		}
		if r.Ledger != "" {
			item = append(item, muted(cx, r.Ledger))
		}
		out = append(out, core.View{TestID: "meter-" + r.Provider, Style: core.Style{Gap: workspaceui.SpaceXS}, Children: item})
	}
	out = append(out, muted(cx, meterNote))
	return stack(motionSection(cx, nil, "Subscriptions", ""), motionList(cx, []core.Node{
		core.View{TestID: "meter-card", Style: core.Style{Padding: core.All(workspaceui.SpaceM), Gap: workspaceui.SpaceM}, Children: out},
	}))
}
