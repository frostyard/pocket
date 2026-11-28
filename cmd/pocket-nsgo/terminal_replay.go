package main

import (
	"io"
	"sync"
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
