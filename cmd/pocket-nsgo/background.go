package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

type backgroundState struct {
	session                    int
	open, loading, busy, timer bool
	tasks                      []pocket.BackgroundTask
	selected                   string
	output                     *pocket.BackgroundOutput
	err                        string
}

// backgroundNow is how many commands the open session runs in the background,
// the starting ones too. The server counts them in its session list and pushes
// a new list on the event stream when the count changes, so the composer's
// pill follows it with no request of its own, as the web app's status line
// does.
func (a *App) backgroundNow() int {
	if a.current == 0 {
		return 0
	}
	if s := a.byID[a.current]; s != nil && s.Background > 0 {
		return s.Background
	}
	return 0
}

// backgroundTitle says in words what the pill counts and what a click does.
func backgroundTitle(n int) string {
	if n == 1 {
		return "1 command runs in the background: open Background tasks to watch or stop it"
	}
	return fmt.Sprintf("%d commands run in the background: open Background tasks to watch or stop them", n)
}

func (a *App) openBackground() {
	if a.current == 0 {
		return
	}
	a.background = &backgroundState{session: a.current, open: true}
	a.loadBackground()
}

func (a *App) loadBackground() {
	s := a.background
	if s == nil || !s.open || s.loading || s.session != a.current || a.link.client == nil {
		return
	}
	s.loading = true
	selected := s.selected
	var tasks []pocket.BackgroundTask
	var output *pocket.BackgroundOutput
	var listErr error
	a.request("Reading background tasks", func(ctx context.Context, c *pocket.Client) error {
		var err error
		tasks, listErr = c.Background(ctx, s.session)
		err = listErr
		if err == nil && selected != "" {
			output, err = c.BackgroundOutput(ctx, s.session, selected)
		}
		return err
	}, func(err error) {
		if a.background != s {
			return
		}
		s.loading = false
		if listErr == nil {
			s.tasks = tasks
		}
		if selected != s.selected {
			a.loadBackground()
			return
		}
		s.err = ""
		if err != nil {
			s.err = err.Error()
			var api *pocket.APIError
			if listErr == nil && errors.As(err, &api) && api.Status == 404 {
				s.selected, s.output = "", nil
			}
		} else {
			s.tasks, s.output = tasks, output
		}
		if !s.timer && s.open {
			s.timer = true
			a.after(3*time.Second, func() {
				if a.background == s {
					s.timer = false
					a.loadBackground()
				}
			})
		}
	})
}

func (a *App) stopBackground(task pocket.BackgroundTask) {
	s := a.background
	if s == nil || s.busy || !a.canSteer() || !task.Live() {
		return
	}
	s.busy = true
	a.request("Stopping background task", func(ctx context.Context, c *pocket.Client) error {
		return c.StopRunning(ctx, pocket.RunningTask{Kind: "pocket.background", ConversationID: s.session, ID: task.TaskID})
	}, func(err error) {
		if a.background != s {
			return
		}
		s.busy = false
		if err != nil {
			a.toast("Could not stop background task: " + err.Error())
		}
		a.loadBackground()
	})
}

// plainOutput keeps a log readable without interpreting terminal controls.
func plainOutput(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		b := text[i]
		if b == 0x1b {
			i++
			if i >= len(text) {
				break
			}
			switch text[i] {
			case '[':
				for i++; i < len(text) && (text[i] < 0x40 || text[i] > 0x7e); i++ {
				}
			case ']', 'P', 'X', '^', '_':
				for i++; i < len(text); i++ {
					if text[i] == 7 {
						break
					}
					if text[i] == 0x1b && i+1 < len(text) && text[i+1] == '\\' {
						i++
						break
					}
				}
			}
			continue
		}
		if b >= 0x20 || b == '\n' || b == '\t' {
			out.WriteByte(b)
		}
	}
	return out.String()
}

// backgroundPill is the composer's sign that the open session runs commands
// in the background: a dot, their count and "in background". A click opens
// the Background tasks dialog, with each command's output and its Stop.
func (a *App) backgroundPill(cx *core.Scope) core.Node {
	return derive(a, cx, a.backgroundNow, func(cx *core.Scope, n int) core.Node {
		if n == 0 {
			return nil
		}
		colors, kit := ui.ColorsOf(cx), workspaceui.ColorsOf(cx)
		title := backgroundTitle(n)
		return pressRow(cx, title, title, nil, a.on(a.openBackground),
			core.Style{Padding: core.Symmetric(core.Zero, workspaceui.SpaceS), CornerRadius: ui.RadiusFull},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: workspaceui.SpaceXS,
				Padding: core.Symmetric(core.Zero, workspaceui.SpaceS), CornerRadius: ui.RadiusFull},
				StyleFunc: func() core.Style { return core.Style{Background: kit.Fill(workspaceui.Accent)} },
				Children: []core.Node{
					core.View{Style: core.Style{Width: core.Pt(pinDot), Height: core.Pt(pinDot), CornerRadius: ui.RadiusFull},
						StyleFunc: func() core.Style { return core.Style{Background: colors.Accent()} }},
					core.Text{Content: fmt.Sprintf("%d in background", n), MaxLines: 1, Style: ui.TypeCaption},
				}})
	})
}

// backgroundListHeight and backgroundOutputHeight are the heights of the
// dialog's task list and its output, which scroll; backgroundDialogWidth
// is the dialog's width.
const (
	backgroundListHeight   core.Points = 180
	backgroundOutputHeight core.Points = 260
	backgroundDialogWidth  core.Points = 700
)

// backgroundShown is what the Background tasks dialog draws.
type backgroundShown struct {
	err, selected string
	loading, busy bool
	tasks         []backgroundTaskShown
	output        string
	hasOutput     bool
	skipped       int64
}

// backgroundTaskShown is one task of the dialog's list.
type backgroundTaskShown struct {
	task pocket.BackgroundTask
	stop bool
}

// backgroundDialog is the Background tasks dialog: the session's
// background commands, each one's status, its output, bounded to its
// latest part, and Stop. While it is open it reads them again every 3
// seconds.
func (a *App) backgroundDialog(cx *core.Scope) core.Node {
	return core.Show{When: follow(a, func() bool { return a.background != nil && a.background.open }), Then: func(cx *core.Scope) core.Node {
		s := a.background
		closed := func(open bool, _ base.Reason) {
			if !open && a.background == s {
				s.open = false
				a.changed()
			}
		}
		return ui.Dialog{Title: "Background tasks", TestID: "background-dialog", StyleFunc: workspaceui.DialogPanel(cx), Open: func() bool { return true },
			OnOpenChange: closed, Style: core.Style{Width: core.Pt(backgroundDialogWidth)},
			Footer: []core.Node{ui.Button{Text: "Close", Variant: ui.ButtonSecondary, OnPress: func() { closed(false, 0) }}},
			Children: []core.Node{derive(a, cx, func() backgroundShown {
				var v backgroundShown
				s := a.background
				if s == nil {
					return v
				}
				v.err, v.selected, v.loading, v.busy = s.err, s.selected, s.loading, s.busy
				for _, task := range s.tasks {
					v.tasks = append(v.tasks, backgroundTaskShown{task: task, stop: task.Live() && a.canSteer()})
				}
				if s.output != nil {
					v.hasOutput, v.output, v.skipped = true, plainOutput(s.output.Text), s.output.Skipped
				}
				return v
			}, a.backgroundBody)}}
	}}
}

// backgroundBody is the dialog's content: the problem, the list and the
// output chosen.
func (a *App) backgroundBody(cx *core.Scope, v backgroundShown) core.Node {
	var out []core.Node
	if v.err != "" {
		out = append(out, failed("Background tasks", v.err, a.on(a.loadBackground)))
	}
	if v.loading {
		out = append(out, muted(cx, "Refreshing…"))
	}
	var rows []core.Node
	for _, t := range v.tasks {
		task := t.task
		buttons := []core.Node{ui.Button{Text: "Output", Label: "Output for " + task.ID, Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
			OnPress: a.on(func() {
				if s := a.background; s != nil {
					s.selected, s.output = task.ID, nil
					a.loadBackground()
				}
			})}}
		if t.stop {
			buttons = append(buttons, ui.Button{Text: "Stop", Label: "Stop background " + task.ID, Variant: ui.ButtonDanger, Size: ui.SizeSmall,
				Disabled: func() bool { return v.busy }, OnPress: a.on(func() { a.stopBackground(task) })})
		}
		rows = append(rows, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: workspaceui.SpaceS, MinWidth: core.Pt(0)}, Children: []core.Node{
			core.View{Style: ui.FillRest.Merge(core.Style{Gap: workspaceui.SpaceXS}), Children: []core.Node{
				mono(task.Command), muted(cx, firstNonEmpty(task.Outcome, task.Status))}},
			row(buttons...),
		}})
	}
	if len(v.tasks) == 0 && !v.loading {
		rows = append(rows, muted(cx, "No background tasks."))
	}
	out = append(out, core.Scroll{TestID: "background-tasks", Style: core.Style{Height: core.Pt(backgroundListHeight)}, Children: []core.Node{
		core.View{Style: core.Style{Gap: workspaceui.SpaceS, MinWidth: core.Pt(0)}, Children: rows}}})
	if v.selected != "" {
		out = append(out, strong("Output · "+v.selected))
		if v.hasOutput {
			if v.skipped > 0 {
				out = append(out, muted(cx, fmt.Sprintf("Latest output; %d earlier bytes omitted", v.skipped)))
			}
			colors := ui.ColorsOf(cx)
			out = append(out, core.View{Style: core.Style{CornerRadius: ui.RadiusInset, Overflow: core.Hidden},
				StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} }, Children: []core.Node{
					core.Scroll{TestID: "background-output", Style: core.Style{Height: core.Pt(backgroundOutputHeight)}, Children: []core.Node{
						core.View{Style: core.Style{Padding: core.All(workspaceui.SpaceS)}, Children: []core.Node{mono(v.output)}}}}}})
		}
	}
	return stack(out...)
}
