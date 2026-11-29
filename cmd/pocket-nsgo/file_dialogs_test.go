package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// A file picker or save dialog waits on the person, not the network: it has
// no deadline, a sign-out cancels it, and the network work around it keeps
// its own deadline (#148).

// recv waits for ch's value while the window runs what workers post.
func recv[T any](t *testing.T, app *nsgotest.App, ch <-chan T) T {
	t.Helper()
	var got T
	var ok bool
	app.WaitUntil(wait, func() bool {
		select {
		case got = <-ch:
			ok = true
		default:
		}
		return ok
	})
	return got
}

// noDeadline fails when ctx has a deadline.
func noDeadline(t *testing.T, what string, ctx context.Context) {
	t.Helper()
	if d, ok := ctx.Deadline(); ok {
		t.Fatalf("%s has a deadline (%v): a person who takes longer loses the choice", what, d)
	}
}

// The attachment picker has no deadline, and what the person picks is
// uploaded however long they took.
func TestFileDialogsPickerHasNoDeadline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	picked := make(chan context.Context, 1)
	release := make(chan struct{})
	app, a, calls := startComposer(t, func(a *App) {
		a.opts.PickFiles = func(ctx context.Context) ([]string, error) {
			picked <- ctx
			<-release
			return []string{path}, nil
		}
	})
	app.Press("role:button Attach files")
	noDeadline(t, "the attachment picker", recv(t, app, picked))
	close(release)
	if got := recv(t, app, calls); got.path != "/api/c/7/upload" {
		t.Fatalf("Attach files sent %+v", got)
	}
	app.WaitUntil(dockWait, func() bool { return len(a.composer.files[7]) == 1 && !a.composer.files[7][0].uploading })
}

// A sign-out cancels an open picker, and its answer reaches no account.
func TestFileDialogsSignOutCancelsThePicker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	returned := make(chan struct{}, 1)
	app, a, calls := startComposer(t, func(a *App) {
		a.opts.PickFiles = func(ctx context.Context) ([]string, error) {
			defer func() { returned <- struct{}{} }()
			<-ctx.Done()
			return []string{path}, nil
		}
	})
	app.Press("role:button Attach files")
	app.Post(func() { a.signedOut("signed out") })
	app.Settle()
	recv(t, app, returned)
	app.Settle()
	select {
	case got := <-calls:
		t.Fatalf("a cancelled picker uploaded %+v", got)
	default:
	}
	if len(a.composer.files) != 0 {
		t.Fatalf("a cancelled picker attached %v", a.composer.files)
	}
}

// A download keeps its network deadline, and its save dialog has none.
func TestFileDialogsDownloadSaveHasNoDeadline(t *testing.T) {
	saving := make(chan context.Context, 1)
	opts := testOptions(t)
	opts.SaveFile = func(ctx context.Context, _ SaveFileOptions, data []byte) (bool, error) {
		saving <- ctx
		return string(data) == "new\n", nil
	}
	downloaded := make(chan bool, 1)
	app, a := startWindow(t, opts, func(a *App) {
		teamFixture(a)
		a.current = 7
		a.files = &sessionFiles{session: 7, open: true, selectedFile: "a.go"}
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			_, ok := r.Context().Deadline()
			downloaded <- ok
			return reply(r, "new\n"), nil
		})}
	})
	inspectorDo(app, a, a.downloadSessionFile)
	if !recv(t, app, downloaded) {
		t.Fatal("the download has no deadline")
	}
	noDeadline(t, "the download's save dialog", recv(t, app, saving))
	inspectorWait(t, app, func() bool { return !a.files.busy })
	if a.files.err != "" {
		t.Fatalf("download failed: %s", a.files.err)
	}
}

// An export keeps its network deadline, and its save dialog has none.
func TestFileDialogsExportSaveHasNoDeadline(t *testing.T) {
	app, a := sessionWindow(t)
	exported := make(chan bool, 1)
	a.link.client.HTTP = &http.Client{Transport: sessionToolsHTTP(func(r *http.Request) (*http.Response, error) {
		_, ok := r.Context().Deadline()
		exported <- ok
		return reply(r, "# Session\n"), nil
	})}
	saving := make(chan context.Context, 1)
	a.opts.SaveFile = func(ctx context.Context, _ SaveFileOptions, _ []byte) (bool, error) {
		saving <- ctx
		return true, nil
	}
	app.Post(func() { a.sessionOperation("Export session") })
	if !recv(t, app, exported) {
		t.Fatal("the export has no deadline")
	}
	noDeadline(t, "the export's save dialog", recv(t, app, saving))
	app.WaitUntil(wait, func() bool { return !a.sessionOp.busy })
}

// The save dialog's temporary copy stays until the dialog answers, even when
// the worker's context ends while the dialog is still open.
func TestFileDialogsSaveKeepsItsSourceUntilTheDialogAnswers(t *testing.T) {
	var scope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		return core.View{}
	})
	dest := filepath.Join(t.TempDir(), "report.md")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var source string
	app.SaveFile = func(r nsgotest.FileSave) string {
		cancel()
		source = r.Path
		return dest
	}
	type answer struct {
		saved bool
		err   error
	}
	done := make(chan answer, 1)
	go func() {
		saved, err := saveFile(scope)(ctx, SaveFileOptions{Name: "report.md"}, []byte("# Report\n"))
		done <- answer{saved, err}
	}()
	_ = recv(t, app, done)
	app.Settle()
	if b, err := os.ReadFile(dest); err != nil || string(b) != "# Report\n" {
		t.Fatalf("the dialog saved %q, %v: its source was removed while it was open", b, err)
	}
	if source == "" {
		t.Fatal("the dialog had no source file")
	}
	if _, err := os.Stat(filepath.Dir(source)); !os.IsNotExist(err) {
		t.Fatalf("the temporary copy stayed after the dialog answered: %v", err)
	}
}

func TestFileDialogsCancelledQueuedSaveDoesNotOpen(t *testing.T) {
	var scope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		return core.View{}
	})
	app.SaveFile = func(nsgotest.FileSave) string {
		t.Error("opened a save dialog after account cancellation")
		return ""
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := saveFile(scope)(ctx, SaveFileOptions{Name: "report.md"}, []byte("report"))
	if err != context.Canceled {
		t.Fatalf("save returned %v", err)
	}
	app.Settle()
}
