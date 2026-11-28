package main

import (
	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// The parts every place draws with: text in the kit's type and tones,
// Markdown that follows Pocket's links, pills, key-value rows, sections and
// the states of a pane. The kit's standard (frostui's
// docs/specs/workspaceui.md) holds: no color, size, corner or padding
// number of a view's own; a part, an NSGo control or a token of the kit.

// body is a paragraph of text that wraps.
func body(text string) core.Node { return core.Text{Content: text, Style: ui.TypeBody} }

// bodyFunc is body that follows text.
func bodyFunc(text func() string) core.Node { return core.Text{ContentFunc: text, Style: ui.TypeBody} }

// strong is a label: text in the label's weight.
func strong(text string) core.Node { return core.Text{Content: text, Style: ui.TypeLabel} }

// title is a block's title.
func title(text string) core.Node {
	return core.Text{Content: text, Style: ui.TypeTitle, Role: core.RoleHeader}
}

// caption is a small line of text.
func caption(text string) core.Node { return core.Text{Content: text, Style: ui.TypeCaption} }

// muted is a small line of text in the muted color.
func muted(cx *core.Scope, text string) core.Node {
	return core.Text{Content: text, Style: ui.TypeCaption, StyleFunc: ui.Colored(ui.ColorsOf(cx).Muted)}
}

// mutedFunc is muted that follows text.
func mutedFunc(cx *core.Scope, text func() string) core.Node {
	return core.Text{ContentFunc: text, Style: ui.TypeCaption, StyleFunc: ui.Colored(ui.ColorsOf(cx).Muted)}
}

// oneLine is text on one line, cut with an ellipsis; its whole text is its
// tooltip.
func oneLine(text string, style core.Style) core.Node {
	return ui.Tooltip{Text: text, Trigger: core.Text{Content: text, MaxLines: 1, Style: style.Merge(core.Style{FlexShrink: 1, MinWidth: core.Pt(0)})}}
}

// mono is text in the code face.
func mono(text string) core.Node {
	return core.Text{Content: text, Style: ui.TypeCode, Selectable: core.SelectableOn}
}

// toned is a line of text in a tone's color.
func toned(cx *core.Scope, text string, tone workspaceui.Tone) core.Node {
	return core.Text{Content: text, Style: ui.TypeCaption, StyleFunc: ui.Colored(toneColor(cx, tone))}
}

// toneColor is a tone's color.
func toneColor(cx *core.Scope, tone workspaceui.Tone) func() core.Color {
	c := ui.ColorsOf(cx)
	switch tone {
	case workspaceui.Accent:
		return c.Accent
	case workspaceui.Success:
		return c.Up
	case workspaceui.Warning:
		return c.Warn
	case workspaceui.Danger:
		return c.Danger
	}
	return c.Muted
}

// pill is a count or a state in a capsule of its tone.
func pill(text string, tone workspaceui.Tone) core.Node {
	return ui.Badge{Text: text, Variant: badgeOf(tone)}
}

// badgeOf is a tone's badge.
func badgeOf(tone workspaceui.Tone) ui.BadgeVariant {
	switch tone {
	case workspaceui.Accent:
		return ui.BadgeAccent
	case workspaceui.Success:
		return ui.BadgeSuccess
	case workspaceui.Warning:
		return ui.BadgeWarn
	case workspaceui.Danger:
		return ui.BadgeDanger
	}
	return ui.BadgeNeutral
}

// row lays children out across, centred, a small step apart.
func row(children ...core.Node) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, MinWidth: core.Pt(0)}, Children: children}
}

// wrapRow is row that wraps.
func wrapRow(children ...core.Node) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceS, Wrap: core.Wrap}, Children: children}
}

// column lays children out down, a block's step apart.
func column(children ...core.Node) core.Node {
	return core.View{Style: core.Style{Gap: workspaceui.SpaceS, MinWidth: core.Pt(0)}, Children: children}
}

// stack is column with the pane's step between blocks.
func stack(children ...core.Node) core.Node {
	return core.View{Style: core.Style{Gap: workspaceui.SpaceM, MinWidth: core.Pt(0)}, Children: children}
}

// pane is a place's scrolling content, in a reading pane's inset.
func pane(children ...core.Node) core.Node {
	return ui.ScrollView{Style: ui.FillRest, Children: []core.Node{
		core.View{Style: core.Style{Padding: core.All(workspaceui.SpaceL), Gap: workspaceui.SpaceM}, Children: children},
	}}
}

// card is the kit's card.
func card(children ...core.Node) core.Node { return workspaceui.Card{Children: children} }

// section is a titled block of a pane.
func section(heading string, children ...core.Node) core.Node {
	return core.View{Style: core.Style{Gap: workspaceui.SpaceS}, Children: append([]core.Node{
		core.Text{Content: heading, Style: ui.TypeLabel, Role: core.RoleHeader},
	}, children...)}
}

// keyValues are rows of a label and its value, as the inspector shows them.
func keyValues(pairs ...[2]string) core.Node {
	var rows []core.Node
	for _, p := range pairs {
		if p[1] == "" {
			continue
		}
		v := p[1]
		rows = append(rows, workspaceui.InspectorRow(p[0], func() string { return v }))
	}
	return core.View{Children: rows}
}

// loading is a pane's loading state: the kit's skeleton lines.
func loading() core.Node {
	return core.View{Style: core.Style{Gap: workspaceui.SpaceS}, Children: []core.Node{
		ui.Skeleton{Style: core.Style{Height: core.Pt(18), Width: core.Pct(60)}},
		ui.Skeleton{Style: core.Style{Height: core.Pt(14), Width: core.Pct(90)}},
		ui.Skeleton{Style: core.Style{Height: core.Pt(14), Width: core.Pct(80)}},
	}}
}

// failed is a pane's error state: what failed, and Try again.
func failed(what, err string, retry func()) core.Node {
	b := workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: what + ": " + err}
	if retry != nil {
		b.Action, b.OnAction = "Try again", retry
	}
	return b
}

// empty is a pane's empty state.
func empty(icon func() *core.SVG, heading, hint string, actions ...core.Node) core.Node {
	return workspaceui.EmptyState{Icon: icon, Title: heading, Hint: hint, Actions: actions}
}

// button is a secondary button.
func button(text string, press func()) core.Node {
	return ui.Button{Text: text, Variant: ui.ButtonSecondary, OnPress: press}
}

// primary is a region's one filled button.
func primary(text string, press func()) core.Node {
	return ui.Button{Text: text, Variant: ui.ButtonPrimary, OnPress: press}
}

// markdown is Markdown Pocket shows: its links follow Pocket's rules
// (followLink: an artifact, a Desk id or file, the browser), after the
// frame that saw the press, as the MyGo client's linkClicked did.
func (a *App) markdown(text string) core.Node {
	return ui.TextView{Markdown: text, Selectable: true, OnLinkPress: a.mdLink}
}

// markdownFunc is markdown that follows text.
func (a *App) markdownFunc(text func() string) core.Node {
	return ui.TextView{MarkdownFunc: text, Selectable: true, OnLinkPress: a.mdLink}
}

// mdLink follows a link pressed in Pocket's Markdown on the next turn of
// the UI thread, for the sign-in that saw the press (linkClicked):
// navigating while a view builds clears state it reads.
func (a *App) mdLink(e textview.LinkPressEvent) { a.linkClicked(e.URL) }
