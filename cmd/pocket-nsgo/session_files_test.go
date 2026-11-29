package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/frostyard/pocket/internal/pocket"
)

func TestChangesDiffRevertConfirmationAndDownload(t *testing.T) {
	reverted := make(chan string, 1)
	var saved struct {
		sync.Mutex
		name, data string
	}
	opts := testOptions(t)
	opts.SaveFile = func(_ context.Context, spec SaveFileOptions, data []byte) (bool, error) {
		if spec.Title != "Save file" || len(spec.Extensions) != 0 {
			t.Errorf("download dialog %+v", spec)
		}
		saved.Lock()
		saved.name, saved.data = spec.Name, string(data)
		saved.Unlock()
		return true, nil
	}
	app, a := startWindow(t, opts, func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/api/c/2/changes":
				return reply(r, `{"repo":{"root":"/workspace","branch":"main"},"files":[{"path":"a & b.go","kind":"modified","added":1,"removed":1,"byPi":true}]}`), nil
			case "/api/c/2/changes/diff":
				return reply(r, "--- a/example.go\n+++ b/example.go\n@@ -1 +1 @@\n-old\n+new\n"), nil
			case "/api/c/2/view":
				if r.URL.Query().Get("path") != "/workspace/a & b.go" {
					t.Error(r.URL)
				}
				return reply(r, `{"path":"/workspace/a & b.go","kind":"text","text":"new\n","size":4}`), nil
			case "/api/c/2/download":
				return reply(r, "new\n"), nil
			case "/api/c/2/changes/revert":
				var body struct {
					Path string `json:"path"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				reverted <- body.Path
				return reply(r, `{}`), nil
			}
			return withStatus(r, 404, `{}`), nil
		})}
	})
	inspectorDo(app, a, func() { a.open(2) })
	app.Press("id:inspector >> role:button Changes and files")
	inspectorWait(t, app, func() bool { return a.files != nil && !a.files.loading })
	inspectorHas(t, app, "id:session-files", "Changes and files", "main", "a & b.go", "modified · edited here · +1 −1")
	app.Press("id:changed-files >> text:a & b.go")
	inspectorWait(t, app, func() bool { return a.files.selected != "" && !a.files.previewing })
	app.Find("id:file-diff")
	if !a.files.isDiff || a.files.patch == "" {
		t.Fatal("the change shows no diff")
	}
	app.Press("role:button Revert…")
	app.Find("role:button Revert file")
	select {
	case <-reverted:
		t.Fatal("reverted without confirmation")
	default:
	}
	app.Press("role:button Cancel")
	app.Press("role:button View file")
	inspectorWait(t, app, func() bool { return !a.files.previewing })
	app.Find("id:file-text")
	inspectorHas(t, app, "id:file-preview", "new")
	app.Press("role:button Save a copy…")
	inspectorWait(t, app, func() bool { return !a.files.busy })
	saved.Lock()
	if saved.name != "a & b.go" || saved.data != "new\n" {
		t.Errorf("download %q %q", saved.name, saved.data)
	}
	saved.Unlock()
	app.Press("role:button Revert…")
	app.Press("role:button Revert file")
	inspectorWait(t, app, func() bool { return len(reverted) == 1 && !a.files.busy && !a.files.loading })
	if path := <-reverted; path != "a & b.go" {
		t.Fatal(path)
	}
	if a.files.selected != "" {
		t.Fatal("reverted preview remained")
	}
	inspectorHas(t, app, "id:file-preview", "Choose a change or a file to read.")
	app.Press("id:session-files >> role:button Close")
	if a.files.open || app.Exists("id:session-files") {
		t.Fatal("Close left the sheet open")
	}
}

// TestFilesTabFiltersOpensPathsAndPreviews reads the Files tab: a
// filtered list with the server's note that it listed only some, a path
// opened by hand, a folder's entries, a picture and a binary file.
func TestFilesTabFiltersOpensPathsAndPreviews(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	picture := b.Bytes()
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/api/c/2/changes":
				return reply(r, `{"files":[]}`), nil
			case "/api/c/2/files":
				return reply(r, `{"version":"v1","files":["README.md","docs/guide.md","logo.png","tool.bin"],"truncated":true}`), nil
			case "/api/c/2/view":
				switch r.URL.Query().Get("path") {
				case "docs":
					return reply(r, `{"path":"docs","kind":"folder","entries":[{"name":"guide.md"},{"name":"images","dir":true}]}`), nil
				case "docs/guide.md":
					return reply(r, `{"path":"docs/guide.md","kind":"text","text":"# Guide\nRead me.","size":16,"truncated":true}`), nil
				case "logo.png":
					return reply(r, `{"path":"logo.png","kind":"image","size":70}`), nil
				case "tool.bin":
					return reply(r, `{"path":"tool.bin","kind":"binary","size":2048}`), nil
				}
			case "/api/c/2/file":
				resp := reply(r, "")
				resp.Header = http.Header{"Content-Type": {"image/png"}}
				resp.Body = io.NopCloser(bytes.NewReader(picture))
				return resp, nil
			}
			return withStatus(r, 404, `{}`), nil
		})}
	})
	inspectorDo(app, a, func() {
		a.open(2)
		a.openSessionFiles()
	})
	inspectorWait(t, app, func() bool { return !a.files.loading })
	inspectorHas(t, app, "id:session-files", "No Git repository", "No matching changes.", "Choose a change or a file to read.")
	app.Press("id:files-tabs >> text:Files")
	inspectorWait(t, app, func() bool { return a.files.tab == "Files" && !a.files.loading && a.files.files != nil })
	inspectorHas(t, app, "id:session-files", "README.md", "logo.png", "More files exist; open a path to read one.")
	app.Type("id:files-filter", "guide")
	if app.Exists("id:session-files >> text:README.md") {
		t.Error("the filter kept a path it does not match")
	}
	inspectorHas(t, app, "id:session-files", "docs/guide.md")
	app.Type("id:files-filter", "zzz")
	inspectorHas(t, app, "id:session-files", "No matching files.")
	app.Type("id:files-path", "docs")
	app.Press("role:button Open path")
	inspectorWait(t, app, func() bool { return a.files.selected == "docs" && !a.files.previewing })
	inspectorHas(t, app, "id:file-folder", "guide.md", "images/")
	if app.Exists("role:button Save a copy…") {
		t.Error("a folder offers Save a copy")
	}
	app.Press("role:button Open guide.md")
	inspectorWait(t, app, func() bool { return a.files.selected == "docs/guide.md" && !a.files.previewing })
	inspectorHas(t, app, "id:file-preview", "Preview truncated by the server.", "# Guide", "Read me.")
	inspectorDo(app, a, func() { a.previewSessionFile("logo.png", "logo.png", false) })
	inspectorWait(t, app, func() bool { return !a.files.previewing })
	if a.files.image == nil || app.Find("id:file-image").Image.Source.Pixels == nil {
		t.Fatalf("the picture does not show: %s", a.files.previewErr)
	}
	inspectorDo(app, a, func() { a.previewSessionFile("tool.bin", "tool.bin", false) })
	inspectorWait(t, app, func() bool { return !a.files.previewing })
	inspectorHas(t, app, "id:file-preview", "Binary file · 2048 bytes. Save a copy to open it locally.")
	app.Find("role:button Save a copy…")
	if app.Enabled("role:button Save a copy…") {
		t.Error("Save a copy is offered without a way to save")
	}
}

func TestFilePreviewIgnoresOldSelection(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var ran func() int
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		ran = countPosts(a)
		a.current = 7
		a.files = &sessionFiles{session: 7, open: true}
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			if r.URL.Query().Get("path") == "old" {
				close(entered)
				<-release
				return reply(r, `{"kind":"text","text":"old"}`), nil
			}
			return reply(r, `{"kind":"text","text":"new"}`), nil
		})}
	})
	inspectorDo(app, a, func() { a.previewSessionFile("old", "old", false) })
	<-entered
	inspectorDo(app, a, func() { a.previewSessionFile("new", "new", false) })
	inspectorWait(t, app, func() bool { return !a.files.previewing })
	before := ran()
	close(release)
	inspectorWait(t, app, func() bool { return ran() > before })
	if a.files.preview.Text != "new" {
		t.Fatal("stale response replaced selection")
	}
	inspectorDo(app, a, func() {
		a.files = nil
		a.hello.User.Role = "viewer"
		a.openSessionFiles()
	})
	if a.files != nil {
		t.Fatal("viewer opened files")
	}
}

func TestFileListSamePreservesPathsAndFailedRevert(t *testing.T) {
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.current = 7
		a.files = &sessionFiles{session: 7, open: true, tab: "Files", files: &pocket.FileList{Version: "v1", Files: []string{"keep.txt"}}, selected: "keep.txt"}
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/files") {
				if r.URL.Query().Get("since") != "v1" {
					t.Error(r.URL)
				}
				return reply(r, `{"version":"v1","same":true}`), nil
			}
			return withStatus(r, 409, `{"error":"Pi is working here"}`), nil
		})}
	})
	inspectorDo(app, a, a.loadSessionFiles)
	inspectorWait(t, app, func() bool { return !a.files.loading })
	if len(a.files.files.Files) != 1 {
		t.Fatal("same response lost list")
	}
	inspectorDo(app, a, func() { a.confirmRevert(pocket.ChangedFile{Path: "keep.txt", Kind: "modified"}) })
	inspectorHas(t, app, "", "Revert file?", "Discard all uncommitted edits to keep.txt and restore its last committed content? This cannot be undone.")
	app.Press("role:button Revert file")
	inspectorWait(t, app, func() bool { return !a.files.busy })
	if a.files.selected != "keep.txt" || !strings.Contains(a.files.err, "Pi is working") {
		t.Fatal("revert failure lost preview or reason")
	}
	inspectorHas(t, app, "id:session-files", "Pi is working here")
}

func TestFileConfirmationCannotCrossSession(t *testing.T) {
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.current = 7
		a.files = &sessionFiles{session: 7, open: true}
	})
	inspectorDo(app, a, func() {
		a.confirmRevert(pocket.ChangedFile{Path: "new.txt", Kind: "new"})
		a.current = 8
	})
	app.Press("role:button Revert file")
	if a.files.busy {
		t.Fatal("confirmation acted after navigation")
	}
}

func TestPiOnlyFileUsesRepositoryRoot(t *testing.T) {
	received := make(chan string, 1)
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.current = 7
		a.view.Conversation.Cwd = "/workspace/subfolder"
		a.files = &sessionFiles{session: 7, open: true, tab: "Changes"}
		var changes pocket.Changes
		if err := pocket.Decode([]byte(`{"repo":{"root":"/workspace"},"piOnly":[{"path":"subfolder/config.go","entryId":8}]}`), &changes); err != nil {
			t.Error(err)
		}
		a.files.changes = &changes
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			if r.URL.Query().Get("path") == "" {
				return withStatus(r, 404, `{}`), nil // the session's other reads
			}
			received <- r.URL.Query().Get("path")
			return reply(r, `{"kind":"text","text":"package example"}`), nil
		})}
	})
	inspectorHas(t, app, "id:changed-files", "Edited in this session")
	app.Press("id:changed-files >> text:subfolder/config.go")
	inspectorWait(t, app, func() bool { return a.files.selected != "" && !a.files.previewing })
	select {
	case got := <-received:
		if got != "/workspace/subfolder/config.go" {
			t.Fatal(got)
		}
	default:
		t.Fatal("file not requested")
	}
	if app.Exists("role:button Revert…") || app.Exists("role:button View file") {
		t.Error("a file only this session edited offers a diff's controls")
	}
}

func TestRevertQueuesRefreshBehindPendingRead(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	reads := 0
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.current = 7
		a.files = &sessionFiles{session: 7, open: true, tab: "Changes"}
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			if r.Method == "POST" {
				return reply(r, `{}`), nil
			}
			if !strings.HasSuffix(r.URL.Path, "/changes") {
				return withStatus(r, 404, `{}`), nil // the session's other reads
			}
			mu.Lock()
			reads++
			n := reads
			mu.Unlock()
			if n == 1 {
				close(entered)
				<-release
				return reply(r, `{"files":[{"path":"new.txt","kind":"new"}]}`), nil
			}
			return reply(r, `{"files":[]}`), nil
		})}
	})
	inspectorDo(app, a, a.loadSessionFiles)
	<-entered
	inspectorDo(app, a, func() { a.confirmRevert(pocket.ChangedFile{Path: "new.txt", Kind: "new"}) })
	inspectorHas(t, app, "", "Revert file?", "Delete the new file new.txt? This cannot be undone.")
	app.Press("role:button Revert file")
	inspectorWait(t, app, func() bool { return !a.files.busy })
	if !a.files.reload {
		t.Fatal("revert refresh lost behind in-flight read")
	}
	close(release)
	inspectorWait(t, app, func() bool { return !a.files.loading && a.files.changes != nil })
	mu.Lock()
	defer mu.Unlock()
	if reads != 2 || len(a.files.changes.Files) != 0 {
		t.Fatal("stale list survived revert")
	}
}

func TestFileImageSVGAndPixelBound(t *testing.T) {
	if img, err := decodeFileImage([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32"><rect width="32" height="32" fill="red"/></svg>`)); err != nil || img == nil || img.svg == nil {
		t.Fatal("SVG preview", err)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	if img, err := decodeFileImage(b.Bytes()); err != nil || img.svg != nil || img.src.Pixels == nil {
		t.Fatal("bitmap preview", err)
	}
	data := b.Bytes()
	binary.BigEndian.PutUint32(data[16:20], 5000)
	binary.BigEndian.PutUint32(data[20:24], 5000)
	binary.BigEndian.PutUint32(data[29:33], crc32.ChecksumIEEE(data[12:29]))
	if _, err := decodeFileImage(data); err == nil || !strings.Contains(err.Error(), "16 million") {
		t.Fatal("pixel bound", err)
	}
	if _, err := decodeFileImage([]byte("unsupported image")); err == nil || !strings.Contains(err.Error(), "preview not supported") {
		t.Fatal("unsupported image error", err)
	}
}

func TestFileReadAfterSignOutCannotRestoreSheet(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var ran func() int
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		ran = countPosts(a)
		a.current = 7
		a.files = &sessionFiles{session: 7, open: true}
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			if r.URL.Query().Get("path") == "" {
				return withStatus(r, 404, `{}`), nil // the session's other reads
			}
			close(entered)
			<-release
			return reply(r, `{"kind":"text","text":"old session"}`), nil
		})}
	})
	inspectorDo(app, a, func() { a.previewSessionFile("file.txt", "file.txt", false) })
	<-entered
	inspectorDo(app, a, func() {
		a.link.client = nil
		a.reset()
	})
	before := ran()
	close(release)
	inspectorWait(t, app, func() bool { return ran() > before })
	if a.files != nil {
		t.Fatal("old file returned after sign-out")
	}
}

func TestOversizedDownloadNeverReachesSaveDialog(t *testing.T) {
	opts := testOptions(t)
	opts.SaveFile = func(context.Context, SaveFileOptions, []byte) (bool, error) {
		t.Error("oversized download reached save dialog")
		return false, nil
	}
	app, a := startWindow(t, opts, func(a *App) {
		teamFixture(a)
		a.current = 7
		a.files = &sessionFiles{session: 7, open: true, selectedFile: "large.bin"}
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			resp := reply(r, "not read")
			resp.ContentLength = (64 << 20) + 1
			return resp, nil
		})}
	})
	inspectorDo(app, a, a.downloadSessionFile)
	inspectorWait(t, app, func() bool { return !a.files.busy })
	if !strings.Contains(a.files.err, "64 MB") {
		t.Fatal("download limit not reported", a.files.err)
	}
}
