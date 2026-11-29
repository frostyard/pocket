package main

import (
	"fmt"
	"math"
	"strings"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// agentCostNote says what the Cost by agent card counts.
const agentCostNote = "List price of each agent's answers, from the Desk meter's ledger. Subagents and linked sessions count to the agent of the session that started them. Today: since midnight in the server's zone; 7 days: the last 7 days."

// agentCostRow is 1 row of the Cost by agent card, its texts ready to draw.
// A row's order is the server's: by 7-day cost, highest first.
type agentCostRow struct {
	Kind, Label       string
	Today, Days7      string
	Tokens            string
	Providers, Models string
}

// agentCostRows makes the card's rows from the dashboard's agents, keeping
// the server's order. A row's tokens are the 7 days': in counts the input,
// the cache reads and the cache writes; the split is the 7-day list price.
func agentCostRows(v *pocket.AgentCost) []agentCostRow {
	if v == nil {
		return nil
	}
	rows := make([]agentCostRow, 0, len(v.Rows))
	for _, r := range v.Rows {
		rows = append(rows, agentCostRow{
			Kind:      r.Kind,
			Label:     r.Label,
			Today:     "today " + agentMoney(r.Today.Cost),
			Days7:     "7 days " + agentMoney(r.Days7.Cost),
			Tokens:    agentTokens(r.Days7),
			Providers: agentProviderText(r.Providers),
			Models:    agentModelText(r.Providers),
		})
	}
	return rows
}

// agentTokens writes a span's tokens: "1.2M in / 300k out", with the cache
// reads and writes counted with the input.
func agentTokens(t pocket.AgentCostTotals) string {
	in := humanTokens(t.Input + t.CacheRead + t.CacheWrite)
	return in + " in / " + humanTokens(t.Output) + " out"
}

// agentProviderText writes a row's 7-day split by provider:
// "anthropic $12.34 · openai $3.10"; empty with no provider.
func agentProviderText(providers []pocket.AgentCostProvider) string {
	parts := make([]string, 0, len(providers))
	for _, p := range providers {
		parts = append(parts, p.Provider+" "+agentMoney(p.Days7.Cost))
	}
	return strings.Join(parts, " · ")
}

// agentModelText writes a row's 7-day split by model, the providers' order
// kept: "claude-opus-5-5 $70.00 · gpt-6.1 $3.10"; empty with no model.
func agentModelText(providers []pocket.AgentCostProvider) string {
	var parts []string
	for _, p := range providers {
		for _, m := range p.Models {
			parts = append(parts, m.Model+" "+agentMoney(m.Days7.Cost))
		}
	}
	return strings.Join(parts, " · ")
}

// agentMoney writes US dollars at list price: "$12.34" with 2 decimals below
// $100, and whole dollars with thousands commas above: "$1,235".
func agentMoney(usd float64) string {
	if math.Abs(usd) < 100 {
		return fmt.Sprintf("$%.2f", usd)
	}
	return wholeDollars(usd)
}

// agentCostView is the Cost by agent card's rows and notes, a plain
// value.
type agentCostView struct {
	Rows    []agentCostRow
	Partial bool
	Pending int
}

// agentCostCard is the Cost by agent card: each agent's list price today
// and over 7 days, its tokens, and its split by provider and model.
func (a *App) agentCostCard(cx *core.Scope, v agentCostView) core.Node {
	colors := ui.ColorsOf(cx)
	cell := func(text string, width core.Points) core.Node {
		return core.Text{Content: text, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{Width: core.Pt(width), FlexShrink: 0}), StyleFunc: ui.Colored(colors.Muted)}
	}
	var out []core.Node
	if len(v.Rows) == 0 {
		out = append(out, muted(cx, "No model use in the last 7 days."))
	}
	for _, r := range v.Rows {
		item := []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceM}, Children: []core.Node{
			core.Text{Content: r.Label, Style: ui.TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)})},
			cell(r.Today, costColumn), cell(r.Days7, costColumn), cell(r.Tokens, tokenColumn),
		}}}
		if r.Providers != "" {
			item = append(item, muted(cx, r.Providers))
		}
		if r.Models != "" {
			item = append(item, core.Text{Content: r.Models, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Faint)})
		}
		out = append(out, core.View{TestID: "agent-cost-" + r.Kind + "-" + r.Label, Style: core.Style{Gap: workspaceui.SpaceXS}, Children: item})
	}
	if v.Partial {
		out = append(out, muted(cx, "7-day costs (partial): the Desk's ledger does not cover 7 days yet."))
	}
	if v.Pending > 0 {
		out = append(out, muted(cx, plural(v.Pending, "conversation", "conversations")+" not attributed yet."))
	}
	out = append(out, muted(cx, agentCostNote))
	return stack(motionSection(cx, nil, "Cost by agent", fmt.Sprint(len(v.Rows))), motionList(cx, []core.Node{
		core.View{TestID: "agent-cost-card", Style: core.Style{Padding: core.All(workspaceui.SpaceM), Gap: workspaceui.SpaceM}, Children: out},
	}))
}
