package main

import (
	"context"
	_ "image/gif"
	_ "image/png"
	"path"
	"strings"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
)

type sessionFiles struct {
	session                                      int
	open, loading, previewing, busy, reload      bool
	tab, filter, address, selected, selectedFile string
	err, previewErr                              string
	changes                                      *pocket.Changes
	files                                        *pocket.FileList
	preview                                      *pocket.FileView

	isDiff bool
	seq    int

	lines []string
}

func (a *App) openSessionFiles() {
	if a.current == 0 || !a.canSteer() {
		return
	}
	a.files = &sessionFiles{session: a.current, open: true, tab: "Changes"}
	a.loadSessionFiles()
}
func (a *App) loadSessionFiles() {
	s := a.files
	if s == nil || !s.open || !a.canSteer() {
		return
	}
	if s.loading {
		s.reload = true
		return
	}
	s.loading = true
	tab := s.tab
	since := ""
	if s.files != nil {
		since = s.files.Version
	}
	var changes *pocket.Changes
	var files *pocket.FileList
	a.request("Reading session files", func(ctx context.Context, c *pocket.Client) error {
		var err error
		if tab == "Changes" {
			changes, err = c.Changes(ctx, s.session)
		} else {
			files, err = c.Files(ctx, s.session, since)
		}
		return err
	}, func(err error) {
		if a.files != s {
			return
		}
		s.loading = false
		if tab != s.tab || s.reload {
			s.reload = false
			a.loadSessionFiles()
			return
		}
		s.err = ""
		if err != nil {
			s.err = err.Error()
			return
		}
		if tab == "Changes" {
			s.changes = changes
		} else if !files.Same {
			s.files = files
		}
	})
}

func (a *App) downloadSessionFile() {
	s := a.files
	if s == nil || s.busy || !a.canSteer() || s.selectedFile == "" {
		return
	}
	selected, save := s.selectedFile, a.opts.SaveFile
	if save == nil {
		s.err = "File saving is unavailable"
		return
	}
	s.busy = true
	var saved bool
	a.requestWithin(2*time.Minute, "Downloading file", func(ctx context.Context, c *pocket.Client) error {
		data, err := c.Download(ctx, s.session, selected)
		if err != nil {
			return err
		}
		saved, err = save(ctx, SaveFileOptions{Name: path.Base(strings.ReplaceAll(selected, "\\", "/")), Title: "Save file"}, data)
		return err
	}, func(err error) {
		if a.files != s {
			return
		}
		s.busy = false
		if err != nil {
			s.err = err.Error()
		} else if saved {
			a.toast("File saved")
		}
	})
}
func (s *sessionFiles) changedPath(file string) string {
	if s.changes != nil && s.changes.Repo != nil {
		return strings.TrimRight(s.changes.Repo.Root, "/\\") + "/" + file
	}
	return file
}

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) sessionFilesDialog(cx *core.Scope) core.Node { return nil }
