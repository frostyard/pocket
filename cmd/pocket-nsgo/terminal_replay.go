package main

import (
	"errors"
	"io"
	"sync"

	"github.com/nsgo-dev/nsgo/base/terminal"
)

// replaySink gives the temporary emulator nowhere to send historical replies.
// Its reader stays open until after the snapshot, so EOF cannot draw an exit.
type replaySink struct {
	closed chan struct{}
	once   sync.Once
}

func (s *replaySink) Read([]byte) (int, error)  { <-s.closed; return 0, io.EOF }
func (*replaySink) Write(p []byte) (int, error) { return len(p), nil }
func (s *replaySink) Close() error              { s.once.Do(func() { close(s.closed) }); return nil }

// terminalReplay renders old output off-screen, discarding all replies. Only
// what the emulator shows reaches the live emulator, never old queries: a
// Mirror's first frame, which draws the scrollback and the screen with the
// cursor and the modes, or its History while a synchronized update holds
// the frame back.
func terminalReplay(data []byte, cols, rows int) ([]byte, error) {
	if len(data) == 0 {
		return nil, nil
	}
	sink := &replaySink{closed: make(chan struct{})}
	term, err := terminal.New(terminal.Options{Conn: sink})
	if err != nil {
		return nil, err
	}
	defer func() { _ = term.Close() }()
	term.Resize(cols, rows)
	term.Feed(data)
	mirror, err := term.NewMirror()
	if err != nil {
		return nil, err
	}
	defer mirror.Close()
	snapshot, _ := mirror.Frame()
	if len(snapshot) == 0 {
		snapshot = term.History()
	}
	if len(snapshot) == 0 {
		return nil, errors.New("could not render terminal history")
	}
	return snapshot, nil
}
