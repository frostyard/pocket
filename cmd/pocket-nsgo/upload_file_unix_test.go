//go:build linux || darwin

package main

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestAttachmentFIFORejectedWithoutWriter(t *testing.T) {
	app, a := startLogic(t)
	a.current = 7
	a.composer.reset(7)
	path := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	a.attachFiles(7, []string{path})
	app.WaitUntil(dockWait, func() bool { return !a.composer.files[7][0].uploading })
	if !strings.Contains(a.composer.files[7][0].err, "regular file") {
		t.Fatal("FIFO accepted")
	}
}
