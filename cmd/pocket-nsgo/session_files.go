package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/png"
	"path"
	"strings"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uidiff "github.com/nsgo-dev/nsgo/ui/diff"

	"github.com/frostyard/pocket/internal/pocket"
)

type sessionFiles struct {
	session                                      int
	open, loading, previewing, busy, reload      bool
	tab, filter, address, selected, selectedFile string
	err, previewErr                              string
	changes                                      *pocket.Changes
	files                                        *pocket.FileList
	preview                                      *pocket.FileView
	image                                        *fileImage
	// patch is the diff of the change chosen, which the sheet shows.
	patch  string
	isDiff bool
	seq    int

	lines []string

	// The fields' texts while the person types, mirrored into filter and
	// address; the row chosen in the list.
	filterField, addressField *core.Signal[string]
	chosen                    *ui.Selection
}

// fileImage is a picture a preview shows: an SVG drawn natively, or a
// bitmap decoded into pixels.
type fileImage struct {
	svg *core.SVG
	src core.ImageSource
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
	finish := func(err error, saved bool) {
		if a.files != s {
			return
		}
		s.busy = false
		if err != nil {
			s.err = err.Error()
		} else if saved {
			a.toast("File saved")
		}
	}
	// The download keeps its deadline; the save dialog after it waits on the
	// person with none (#148).
	var data []byte
	a.requestWithin(2*time.Minute, "Downloading file", func(ctx context.Context, c *pocket.Client) error {
		var err error
		data, err = c.Download(ctx, s.session, selected)
		return err
	}, func(err error) {
		if err != nil || a.files != s {
			finish(err, false)
			return
		}
		var saved bool
		a.choose("Saving file", func(ctx context.Context) error {
			var err error
			saved, err = save(ctx, SaveFileOptions{Name: path.Base(strings.ReplaceAll(selected, "\\", "/")), Title: "Save file"}, data)
			return err
		}, func(err error) { finish(err, saved) })
	})
}
func (s *sessionFiles) changedPath(file string) string {
	if s.changes != nil && s.changes.Repo != nil {
		return strings.TrimRight(s.changes.Repo.Root, "/\\") + "/" + file
	}
	return file
}

// previewSessionFile reads what the sheet shows of a change or a file: a
// change's diff, or a file's text, picture or folder. An answer for an
// earlier choice is dropped.
func (a *App) previewSessionFile(selected, file string, diff bool) {
	s := a.files
	if s == nil || !s.open || !a.canSteer() {
		return
	}
	s.seq++
	seq := s.seq
	s.selected, s.selectedFile, s.isDiff = selected, file, diff
	s.preview, s.image, s.previewErr = nil, nil, ""
	s.lines = nil
	s.patch = ""
	s.previewing = true
	var patch string
	var view *pocket.FileView
	var img *fileImage
	a.request("Reading file", func(ctx context.Context, c *pocket.Client) error {
		var err error
		if diff {
			patch, err = c.ChangeDiff(ctx, s.session, selected)
			return err
		}
		view, err = c.ViewFile(ctx, s.session, file)
		if err == nil && view.Kind == "image" {
			var data []byte
			data, err = c.FileImage(ctx, s.session, view.Path)
			if err == nil {
				img, err = decodeFileImage(data)
			}
		}
		return err
	}, func(err error) {
		if a.files != s || s.seq != seq {
			return
		}
		s.previewing = false
		s.preview = view
		s.image = img
		if view != nil && view.Kind == "text" {
			s.lines = strings.Split(view.Text, "\n")
		}
		if err != nil {
			s.previewErr = err.Error()
			return
		}
		if diff {
			s.patch = patch
		}
	})
}

// decodeFileImage reads a picture away from the UI thread: an SVG to draw
// natively, else a bitmap of at most 16 million pixels.
func decodeFileImage(data []byte) (*fileImage, error) {
	if svg, err := core.ParseSVG(data); err == nil {
		return &fileImage{svg: svg}, nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("preview not supported for this image format; save a copy to open it locally")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 16_000_000 {
		return nil, fmt.Errorf("image preview exceeds 16 million pixels")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("preview not supported for this image format; save a copy to open it locally")
	}
	return &fileImage{src: core.ImageSource{Pixels: toRGBA(img)}}, nil
}

// confirmRevert asks before it discards a file's uncommitted edits, or
// deletes a new file; the answer counts only on the sheet, session and
// sign-in it was asked on.
func (a *App) confirmRevert(file pocket.ChangedFile) {
	s, client := a.files, a.link.client
	if s == nil || s.busy || !a.canSteer() || file.Kind == "renamed" {
		return
	}
	body := "Discard all uncommitted edits to " + file.Path + " and restore its last committed content? This cannot be undone."
	if file.Kind == "new" || file.Kind == "added" {
		body = "Delete the new file " + file.Path + "? This cannot be undone."
	}
	a.destroy("Revert file?", body, "Revert file", func() {
		if a.files != s || !s.open || a.current != s.session || a.link.client != client || !a.canSteer() || s.busy {
			return
		}
		s.busy = true
		a.request("Reverting file", func(ctx context.Context, c *pocket.Client) error { return c.RevertChange(ctx, s.session, file.Path) }, func(err error) {
			if a.files != s {
				return
			}
			s.busy = false
			if err != nil {
				s.err = err.Error()
				return
			}
			s.seq++
			s.selected, s.selectedFile = "", ""
			s.preview, s.image = nil, nil
			s.previewing = false
			s.previewErr = ""
			s.patch = ""
			if s.chosen != nil {
				s.chosen.Clear()
			}
			a.loadSessionFiles()
		})
	})
}

// Sizes of the Changes and files sheet: content geometry.
const (
	filesSheetWidth core.Points = 900
	filesBodyHeight core.Points = 500
	filesListWidth  core.Points = 260
	filesRowHeight  core.Points = 40
)

// sessionFilesDialog is the sheet of a session's changes and files: the
// changes against its repository and the files under its folder, each
// filtered by path, and beside them the change's diff or the file read
// only, with Save a copy and, for a change, Revert.
func (a *App) sessionFilesDialog(cx *core.Scope) core.Node {
	return derive(a, cx, func() string {
		if s := a.files; s != nil && s.open {
			return fmt.Sprintf("%p", s)
		}
		return ""
	}, func(cx *core.Scope, shown string) core.Node {
		s := a.files
		if shown == "" || s == nil {
			return nil
		}
		if s.filterField == nil {
			s.filterField, s.addressField = core.NewSignal(a.ui.cx, s.filter), core.NewSignal(a.ui.cx, s.address)
			s.chosen = ui.NewSelection(a.ui.cx, false)
		}
		closeSheet := a.on(func() { s.open = false })
		openPath := a.on(func() {
			file := strings.TrimSpace(s.addressField.GetUntracked())
			if file == "" {
				return
			}
			s.chosen.Clear()
			a.previewSessionFile(file, file, false)
		})
		tabs := ui.Tabs[string]{Label: "Changes or files", TestID: "files-tabs",
			Options: []ui.Option[string]{{Value: "Changes", Label: "Changes"}, {Value: "Files", Label: "Files"}},
			Value:   follow(a, func() string { return s.tab }),
			OnChange: func(tab string) {
				s.tab = tab
				s.filter = ""
				s.filterField.Set("")
				s.chosen.Clear()
				a.loadSessionFiles()
				a.changed()
			}}
		refresh := ui.Button{Text: "Refresh", Icon: lucide.RefreshCw, Variant: ui.ButtonSecondary,
			Disabled: follow(a, func() bool { return s.loading || s.busy }),
			OnPress: a.on(func() {
				a.loadSessionFiles()
				if s.selected != "" {
					a.previewSessionFile(s.selected, s.selectedFile, s.isDiff)
				}
			})}
		status := derive(a, cx, func() [2]string {
			loading := ""
			if s.loading {
				loading = "Refreshing…"
			}
			return [2]string{s.err, loading}
		}, func(cx *core.Scope, v [2]string) core.Node {
			var out []core.Node
			if v[0] != "" {
				out = append(out, workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: v[0]})
			}
			if v[1] != "" {
				out = append(out, muted(cx, v[1]))
			}
			return core.View{Style: core.Style{Gap: workspaceui.SpaceXS}, Children: out}
		})
		left := core.View{Style: core.Style{Width: core.Pt(filesListWidth), FlexShrink: 0, MinHeight: core.Pt(0), Gap: workspaceui.SpaceS}, Children: []core.Node{
			ui.Input{Label: "Filter files", TestID: "files-filter", Placeholder: "Filter paths", Value: s.filterField.Get,
				OnChange: func(v string) { s.filterField.Set(v); s.filter = v; a.changed() }},
			derive(a, cx, func() string { return s.tab }, func(cx *core.Scope, tab string) core.Node {
				if tab == "Changes" {
					return a.changedFilesList(cx, s)
				}
				return a.sessionFileList(cx, s)
			}),
		}}
		right := core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: workspaceui.SpaceS}, Children: []core.Node{
			row(core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
				ui.Input{Label: "File path", TestID: "files-path", Placeholder: "Path in this session", Value: s.addressField.Get,
					OnChange: func(v string) { s.addressField.Set(v); s.address = v },
					OnSubmit: func(string) { openPath() }},
			}}, ui.Button{Text: "Open path", Variant: ui.ButtonSecondary, Disabled: func() bool { return strings.TrimSpace(s.addressField.Get()) == "" }, OnPress: openPath}),
			a.sessionFilePreview(cx, s),
		}}
		return ui.Dialog{Title: "Changes and files", TestID: "session-files", StyleFunc: workspaceui.DialogPanel(cx),
			Style: core.Style{Width: core.Pt(filesSheetWidth), MaxWidth: core.Pct(100)},
			Open:  func() bool { return true },
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					closeSheet()
				}
			},
			Trailing: []core.Node{tabs, refresh},
			Children: []core.Node{status,
				core.View{Style: core.Style{Direction: core.Row, Gap: workspaceui.SpaceM, Height: core.Pt(filesBodyHeight), MinHeight: core.Pt(0)}, Children: []core.Node{left, right}},
			},
			Footer: []core.Node{ui.Button{Text: "Close", Variant: ui.ButtonSecondary, OnPress: closeSheet}}}
	})
}

// fileRow is a row of the sheet's list: a change or a file, and what a
// choice of it previews.
type fileRow struct {
	Key, Path, Detail, Target string
	Diff                      bool
}

// fileRows draws rows as the sheet's list, which previews the row chosen.
func (a *App) fileRows(cx *core.Scope, s *sessionFiles, label, verb string, rows []fileRow) core.Node {
	colors := ui.ColorsOf(cx)
	return ui.List{Label: label, TestID: strings.ToLower(strings.ReplaceAll(label, " ", "-")), Style: ui.FillRest, Selection: s.chosen,
		EstimatedSize: filesRowHeight, RowStyleFunc: workspaceui.SoftRows(cx),
		Count:    func() int { return len(rows) },
		Key:      func(i int) any { return rows[i].Key },
		RowLabel: func(i int) string { return verb + " " + rows[i].Path },
		OnSelectionChange: func(sel *ui.Selection) {
			for _, r := range rows {
				if sel.Has(r.Key) {
					a.previewSessionFile(r.Path, r.Target, r.Diff)
					a.changed()
					return
				}
			}
		},
		Row: func(cx *core.Scope, r core.ListRow) core.Node {
			at := func() fileRow {
				if i := r.Index(); i < len(rows) {
					return rows[i]
				}
				return fileRow{}
			}
			children := []core.Node{core.Text{ContentFunc: func() string { return at().Path }, MaxLines: 1, Style: ui.TypeBody.Merge(core.Style{MinWidth: core.Pt(0)})}}
			children = append(children, core.Show{When: func() bool { return at().Detail != "" }, Then: func(*core.Scope) core.Node {
				return core.Text{ContentFunc: func() string { return at().Detail }, MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}
			}})
			return core.View{Style: core.Style{Padding: core.Symmetric(workspaceui.SpaceXS, workspaceui.SpaceS), MinWidth: core.Pt(0), Width: core.Pct(100)}, Children: children}
		}}
}

// changedFilesList is the Changes tab: the repository's branch, the files
// changed with their kind and counts, those only this session edited, and
// how many more the server left out.
func (a *App) changedFilesList(cx *core.Scope, s *sessionFiles) core.Node {
	type changes struct {
		Has          bool
		Head         string
		Rows         []fileRow
		More         int
		Filter, Kind string
	}
	return derive(a, cx, func() changes {
		if s.changes == nil {
			return changes{}
		}
		c := changes{Has: true, Head: "No Git repository", More: s.changes.More}
		if s.changes.Repo != nil {
			c.Head = firstNonEmpty(s.changes.Repo.Branch, "Repository changes")
		}
		filter := strings.ToLower(s.filter)
		for _, file := range s.changes.Files {
			if !strings.Contains(strings.ToLower(file.Path), filter) {
				continue
			}
			detail := file.Kind
			if file.ByPi {
				detail += " · edited here"
			}
			if file.Added != nil {
				detail += fmt.Sprintf(" · +%d", *file.Added)
			}
			if file.Removed != nil {
				detail += fmt.Sprintf(" −%d", *file.Removed)
			}
			c.Rows = append(c.Rows, fileRow{Key: "c:" + file.Path, Path: file.Path, Detail: detail, Target: s.changedPath(file.Path), Diff: true})
		}
		for _, file := range s.changes.PiOnly {
			if strings.Contains(strings.ToLower(file.Path), filter) {
				c.Rows = append(c.Rows, fileRow{Key: "p:" + file.Path, Path: file.Path, Detail: "Edited in this session", Target: s.changedPath(file.Path)})
			}
		}
		return c
	}, func(cx *core.Scope, c changes) core.Node {
		if !c.Has {
			return nil
		}
		children := []core.Node{muted(cx, c.Head)}
		if len(c.Rows) == 0 {
			children = append(children, muted(cx, "No matching changes."))
		} else {
			children = append(children, a.fileRows(cx, s, "Changed files", "Review", c.Rows))
		}
		if c.More > 0 {
			children = append(children, muted(cx, fmt.Sprintf("%d more changes omitted", c.More)))
		}
		return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Gap: workspaceui.SpaceS}, Children: children}
	})
}

// sessionFileList is the Files tab: the paths under the session's folder
// that match the filter, and a note when the server listed only some.
func (a *App) sessionFileList(cx *core.Scope, s *sessionFiles) core.Node {
	type files struct {
		Has, Truncated bool
		Rows           []fileRow
	}
	return derive(a, cx, func() files {
		if s.files == nil {
			return files{}
		}
		f := files{Has: true, Truncated: s.files.Truncated}
		filter := strings.ToLower(s.filter)
		for _, file := range s.files.Files {
			if strings.Contains(strings.ToLower(file), filter) {
				f.Rows = append(f.Rows, fileRow{Key: "f:" + file, Path: file, Target: file})
			}
		}
		return f
	}, func(cx *core.Scope, f files) core.Node {
		if !f.Has {
			return nil
		}
		var children []core.Node
		if len(f.Rows) == 0 {
			children = append(children, muted(cx, "No matching files."))
		} else {
			children = append(children, a.fileRows(cx, s, "Session files", "View", f.Rows))
		}
		if f.Truncated {
			children = append(children, muted(cx, "More files exist; open a path to read one."))
		}
		return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Gap: workspaceui.SpaceS}, Children: children}
	})
}

// sessionFilePreview is what the sheet shows of the change or file chosen:
// its path, View file, Save a copy and Revert, then its diff, text,
// picture or folder.
func (a *App) sessionFilePreview(cx *core.Scope, s *sessionFiles) core.Node {
	type preview struct {
		Selected, Err, Kind   string
		Seq                   int
		IsDiff, Previewing    bool
		Has, Truncated, Image bool
		Size                  int64
		Saveable, Revert      bool
	}
	return derive(a, cx, func() preview {
		p := preview{Selected: s.selected, Seq: s.seq, IsDiff: s.isDiff, Previewing: s.previewing, Err: s.previewErr, Image: s.image != nil}
		if v := s.preview; v != nil {
			p.Has, p.Kind, p.Truncated, p.Size = true, v.Kind, v.Truncated, v.Size
		}
		p.Saveable = !p.Has || (p.Kind != "folder" && p.Kind != "other")
		_, p.Revert = a.revertable(s)
		return p
	}, func(cx *core.Scope, p preview) core.Node {
		if p.Selected == "" {
			return core.View{TestID: "file-preview", Children: []core.Node{muted(cx, "Choose a change or a file to read.")}}
		}
		var actions []core.Node
		if p.IsDiff {
			actions = append(actions, button("View file", a.on(func() {
				s.chosen.Clear()
				a.previewSessionFile(s.selected, s.selectedFile, false)
			})))
		}
		if p.Saveable {
			actions = append(actions, ui.Button{Text: "Save a copy…", Icon: lucide.Download, Variant: ui.ButtonSecondary,
				Disabled: follow(a, func() bool { return s.busy || a.opts.SaveFile == nil }), OnPress: a.on(a.downloadSessionFile)})
		}
		if p.Revert {
			actions = append(actions, ui.Button{Text: "Revert…", Variant: ui.ButtonDanger,
				Disabled: follow(a, func() bool { return s.busy || s.loading || !a.canSteer() }),
				OnPress: a.on(func() {
					if file, ok := a.revertable(s); ok {
						a.confirmRevert(file)
					}
				})})
		}
		children := []core.Node{oneLine(p.Selected, ui.TypeLabel), wrapRow(actions...)}
		switch {
		case p.Previewing:
			children = append(children, row(ui.Spinner{Size: markSize, Label: "Reading"}, muted(cx, "Reading…")))
		case p.Err != "":
			children = append(children, workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: p.Err})
		case p.IsDiff:
			patch := s.patch
			children = append(children, uidiff.View{TestID: "file-diff", Unified: true, Selectable: true, Patch: func() string { return patch }, Style: ui.FillRest})
		case p.Has:
			if p.Truncated {
				children = append(children, muted(cx, "Preview truncated by the server."))
			}
			children = append(children, a.fileContent(cx, s, p.Kind, p.Size))
		}
		return core.View{TestID: "file-preview", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Gap: workspaceui.SpaceS}, Children: children}
	})
}

// revertable is the change chosen when it can be reverted: a change of the
// repository, shown by its own path, and not a rename.
func (a *App) revertable(s *sessionFiles) (pocket.ChangedFile, bool) {
	if s.changes == nil || s.selected == "" {
		return pocket.ChangedFile{}, false
	}
	for _, file := range s.changes.Files {
		if file.Path == s.selected && s.selectedFile == s.changedPath(file.Path) && file.Kind != "renamed" {
			return file, true
		}
	}
	return pocket.ChangedFile{}, false
}

// fileContent is a file read only: its text a line at a time, its
// picture, its folder's entries, or why it shows none.
func (a *App) fileContent(cx *core.Scope, s *sessionFiles, kind string, size int64) core.Node {
	switch kind {
	case "text":
		lines := s.lines
		return core.List{TestID: "file-text", Style: ui.FillRest, EstimatedSize: ui.TypeCode.LineHeight,
			Count: func() int { return len(lines) },
			Row: func(cx *core.Scope, r core.ListRow) core.Node {
				return core.Text{Style: ui.TypeCode.Merge(core.Style{MinHeight: core.Pt(ui.TypeCode.LineHeight)}), Selectable: core.SelectableOn,
					ContentFunc: func() string {
						if i := r.Index(); i < len(lines) {
							return lines[i]
						}
						return ""
					}}
			}}
	case "image":
		img := s.image
		switch {
		case img == nil:
			return nil
		case img.svg != nil:
			return core.View{Style: ui.FillRest.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Overflow: core.Hidden}), Children: []core.Node{
				core.SVGView{TestID: "file-image", SVG: img.svg, Label: s.selected, Style: core.Style{MaxWidth: core.Pct(100), MaxHeight: core.Pct(100)}},
			}}
		}
		return core.Image{TestID: "file-image", Source: img.src, Label: s.selected, ResizeMode: core.ScaleDown, FadeDuration: time.Nanosecond, Style: ui.FillRest}
	case "folder":
		var rows []fileRow
		if v := s.preview; v != nil {
			for _, entry := range v.Entries {
				name := entry.Name
				if entry.Dir {
					name += "/"
				}
				target := strings.TrimRight(v.Path, "/\\") + "/" + entry.Name
				rows = append(rows, fileRow{Key: "d:" + target, Path: name, Target: target})
			}
		}
		return a.folderRows(cx, rows)
	case "binary":
		return muted(cx, fmt.Sprintf("Binary file · %d bytes. Save a copy to open it locally.", size))
	}
	return muted(cx, "Preview unavailable for this file type.")
}

// folderRows are a folder's entries; a press reads one.
func (a *App) folderRows(cx *core.Scope, rows []fileRow) core.Node {
	children := make([]core.Node, 0, len(rows))
	for _, r := range rows {
		target := r.Target
		children = append(children, ui.Button{Text: r.Path, Label: "Open " + r.Path, Variant: ui.ButtonGhost, Size: ui.SizeSmall,
			Style: core.Style{Width: core.Pct(100), JustifyContent: core.JustifyStart}, OnPress: a.on(func() {
				if a.files != nil && a.files.chosen != nil {
					a.files.chosen.Clear()
				}
				a.previewSessionFile(target, target, false)
			})})
	}
	return ui.ScrollView{TestID: "file-folder", Style: ui.FillRest, Children: []core.Node{core.View{Children: children}}}
}
