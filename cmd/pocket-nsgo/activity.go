package main

import (
	"fmt"
	"sync"
	"time"
)

// Activity: what Pocket and the server did, newest last, as the MyGo
// client's console kept it. The window shows it in its Activity panel.

// level is how much an Activity line matters.
type level int

const (
	levelDebug level = iota
	levelInfo
	levelCommand
	levelWarn
	levelError
)

func (l level) String() string {
	switch l {
	case levelDebug:
		return "debug"
	case levelCommand:
		return "command"
	case levelWarn:
		return "warning"
	case levelError:
		return "error"
	}
	return "info"
}

// activityLine is one line of Activity.
type activityLine struct {
	At     time.Time
	Level  level
	Source string
	Text   string
}

// console keeps the last lines of Activity. Add is safe from any
// goroutine; notify, when set, is called after a line is added.
type console struct {
	mu     sync.Mutex
	limit  int
	lines  []activityLine
	now    func() time.Time
	notify func()
}

func newConsole(limit int, now func() time.Time) *console {
	if now == nil {
		now = time.Now
	}
	return &console{limit: limit, now: now}
}

// Add appends one line.
func (c *console) Add(l level, source, text string) {
	c.mu.Lock()
	c.lines = append(c.lines, activityLine{At: c.now(), Level: l, Source: source, Text: text})
	if over := len(c.lines) - c.limit; c.limit > 0 && over > 0 {
		c.lines = append(c.lines[:0:0], c.lines[over:]...)
	}
	notify := c.notify
	c.mu.Unlock()
	if notify != nil {
		notify()
	}
}

// Addf appends one formatted line.
func (c *console) Addf(l level, source, format string, args ...any) {
	c.Add(l, source, fmt.Sprintf(format, args...))
}

// Lines returns a copy of the lines kept.
func (c *console) Lines() []activityLine {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]activityLine(nil), c.lines...)
}

// Clear forgets every line.
func (c *console) Clear() {
	c.mu.Lock()
	c.lines = nil
	c.mu.Unlock()
}

// connState is the state of the link to the server.
type connState int

const (
	connConnecting connState = iota
	connConnected
	connReconnecting
)

// connection is what the window says of its link: its state, why it is
// not connected, and to what.
type connection struct {
	State   connState
	Reason  string
	Daemon  string
	Host    string
	OnRetry func()
}

// stepState is the state of a step: a tool call, a subagent, a plan's
// progress step.
type stepState int

const (
	stepQueued stepState = iota
	stepRunning
	stepHeld
	stepDone
	stepFailed
	stepSkipped
)
