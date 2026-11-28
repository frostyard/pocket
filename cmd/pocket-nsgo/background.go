package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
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

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) backgroundDialog(cx *core.Scope) core.Node { return nil }

func (a *App) backgroundPill(cx *core.Scope) core.Node { return nil }
