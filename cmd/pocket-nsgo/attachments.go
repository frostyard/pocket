package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
)

type composerFile struct {
	name      string
	file      pocket.Attachment
	uploading bool
	err       string
	cancel    context.CancelFunc
}

func (cp *composer) filesFor(id int) []*composerFile {
	if cp.files == nil {
		cp.files = map[int][]*composerFile{}
	}
	return cp.files[id]
}
func (cp *composer) filesReady() bool {
	for _, f := range cp.filesFor(cp.session) {
		if f.uploading || f.err != "" {
			return false
		}
	}
	return true
}
func (cp *composer) restoreDraft(id int, text string, files []*composerFile) {
	if cp.drafts == nil {
		cp.drafts = map[int]string{}
	}
	draft := cp.drafts[id]
	if cp.session == id {
		draft = cp.draft
	}
	if text != "" {
		if draft != "" {
			draft = text + "\n\n" + draft
		} else {
			draft = text
		}
	}
	cp.drafts[id] = draft
	if cp.session == id {
		cp.draft = draft
	}
	cp.filesFor(id)
	cp.files[id] = append(files, cp.files[id]...)
}

func (a *App) attachFiles(id int, paths []string) {
	for _, path := range paths {
		a.uploadSource(id, filepath.Base(path), func() (io.ReadCloser, int64, error) {
			f, err := openUploadFile(path)
			if err != nil {
				return nil, 0, err
			}
			info, err := f.Stat()
			if err == nil && !info.Mode().IsRegular() {
				err = fmt.Errorf("choose a regular file")
			}
			if err == nil && info.Size() > pocket.MaxUpload {
				err = fmt.Errorf("files can be up to 50 MB")
			}
			if err != nil {
				_ = f.Close()
				return nil, 0, err
			}
			return f, info.Size(), nil
		})
	}
}

func (a *App) uploadAttachment(id int, name string, read func() ([]byte, error)) {
	a.uploadSource(id, name, func() (io.ReadCloser, int64, error) {
		data, err := read()
		return io.NopCloser(bytes.NewReader(data)), int64(len(data)), err
	})
}
func (a *App) uploadSource(id int, name string, open func() (io.ReadCloser, int64, error)) {
	if id == 0 || !a.canAttach(id) {
		return
	}
	cp := &a.composer
	cp.filesFor(id)
	life, cancel := context.WithCancel(context.Background())
	f := &composerFile{name: name, uploading: true, cancel: cancel}
	cp.files[id] = append(cp.files[id], f)
	var file *pocket.Attachment
	a.requestWithin(10*time.Minute, "Uploading "+name, func(parent context.Context, c *pocket.Client) error {
		ctx, stop := context.WithCancel(parent)
		defer stop()
		defer cancel()
		stopWatch := context.AfterFunc(life, stop)
		defer stopWatch()
		if life.Err() != nil {
			return life.Err()
		}
		reader, size, err := open()
		if err != nil {
			if reader != nil {
				_ = reader.Close()
			}
			return err
		}
		defer func() { _ = reader.Close() }()
		if size < 0 || size > pocket.MaxUpload {
			return fmt.Errorf("files can be up to 50 MB")
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		typ := mime.TypeByExtension(filepath.Ext(name))
		var body io.Reader = reader
		if typ == "" {
			head := make([]byte, min(size, 512))
			n, readErr := io.ReadFull(reader, head)
			if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
				return readErr
			}
			head = head[:n]
			typ = http.DetectContentType(head)
			body = io.MultiReader(bytes.NewReader(head), reader)
		}
		file, err = c.UploadReader(ctx, id, name, typ, body, size)
		return err
	}, func(err error) {
		if !slices.Contains(cp.files[id], f) {
			return
		}
		f.uploading = false
		f.cancel = nil
		if err != nil {
			f.err = err.Error()
			return
		}
		f.file = *file
	})
}

var remoteWorkspace = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]+://`)

func (a *App) canAttach(id int) bool {
	if !a.canSteer() {
		return false
	}
	cwd := ""
	if a.view != nil && id == a.current {
		cwd = a.view.Conversation.Cwd
	} else if session := a.byID[id]; session != nil {
		cwd = session.Cwd
	}
	return !remoteWorkspace.MatchString(cwd)
}
func (a *App) queueBlocked() bool {
	return a.hello != nil && a.hello.Server.Collab >= 2 && a.view != nil && a.view.Turns.On && a.view.Turns.Driver != a.hello.User.ID
}

func (a *App) pickAttachments() {
	if a.opts.PickFiles == nil || a.composer.picking || !a.canAttach(a.current) {
		return
	}
	id := a.current
	pick := a.opts.PickFiles
	a.composer.picking = true
	var paths []string
	a.request("Choosing attachments", func(ctx context.Context, _ *pocket.Client) error {
		var err error
		paths, err = pick(ctx)
		return err
	}, func(err error) {
		a.composer.picking = false
		if err != nil {
			a.toast("Choosing attachments: " + err.Error())
			return
		}
		a.attachFiles(id, paths)
	})
}

// queueKey names one queued message: a submission in a session, or a held
// message's key. Identity, never text: two messages can read the same.
type queueKey struct {
	session    int
	submission int
	held       string
}

// queuedText is the queued message shown for submission, or for held key.
func (a *App) queuedText(submission int, held string) string {
	if a.view == nil {
		return ""
	}
	if held != "" {
		for _, q := range a.view.Held {
			if q.Key == held {
				return q.Text
			}
		}
		return ""
	}
	for _, q := range a.view.Inbox {
		if q.ID == submission {
			return q.Text
		}
	}
	return ""
}

func (a *App) queueAction(submission int, held, action string) {
	cp := &a.composer
	if cp.queueBusy || !a.canSteer() {
		return
	}
	id := a.current
	// Keep the displayed text before Edit can remove it on the server. Even a
	// timeout or sign-out must leave this local recovery copy available, so the
	// key holds it: a retried Edit of the same message copies it only once.
	key := queueKey{session: id, submission: submission, held: held}
	recovered := ""
	if action == "edit" {
		if text, ok := cp.queueRecovered[key]; ok {
			recovered = text
		} else if text := a.queuedText(submission, held); text != "" {
			if cp.queueRecovered == nil {
				cp.queueRecovered = map[queueKey]string{}
			}
			cp.queueRecovered[key] = text
			recovered = text
			cp.restoreDraft(id, text, nil)
		}
	}
	cp.queueBusy = true
	var back *pocket.MessageDraft
	a.request("Changing queued message", func(ctx context.Context, c *pocket.Client) error {
		var err error
		if held != "" || action == "send" {
			back, err = c.Held(ctx, id, action, held)
		} else if action == "edit" {
			back, err = c.EditQueued(ctx, id, submission)
		} else {
			var result string
			result, err = c.Withdraw(ctx, id, submission)
			if err == nil && result != "aborted" {
				err = fmt.Errorf("that message has already gone to Pi")
			}
		}
		return err
	}, func(err error) {
		cp.queueBusy = false
		if err != nil {
			a.toast("Queue action failed: " + err.Error())
			return
		}
		if action == "edit" {
			// The message is in the draft now: a later Edit of it starts over.
			delete(cp.queueRecovered, key)
		}
		if action == "edit" && back != nil {
			var files []*composerFile
			for _, f := range back.Attachments {
				files = append(files, &composerFile{name: f.Name, file: f})
			}
			text := back.Text
			if text == recovered {
				text = ""
			}
			cp.restoreDraft(id, text, files)
			a.toast(fmt.Sprintf("Message returned to session %d's draft", id))
		}
	})
}

// queuedMode names how a waiting message goes, as the web app labels it: a
// subagent's report first, then the send mode.
func queuedMode(q pocket.QueueRow) string {
	switch {
	case len(q.Reports) == 1:
		return "Report"
	case len(q.Reports) > 1:
		return "Reports"
	case q.Mode == "steer":
		return "Steer"
	case q.Mode == "followUp":
		return "Queue"
	}
	return "Note"
}

// fromPrefix is the sender the server writes at the start of a message when
// several people use Pi.
var fromPrefix = regexp.MustCompile(`^\[from: [^\]\n]{1,60}\] `)

// queueRowText is what a waiting message says: its row names who sent it, so
// the sender's prefix goes, while subagents' reports say whose they are.
func queueRowText(q pocket.QueueRow) string {
	if q.Label != "" {
		if q.Summary != "" {
			return q.Label + " · " + q.Summary
		}
		return q.Label
	}
	if len(q.Reports) > 0 {
		its := "its"
		if len(q.Reports) > 1 {
			its = "their"
		}
		return "from " + strings.Join(q.Reports, ", ") + ", on " + its + " way to Pi"
	}
	return fromPrefix.ReplaceAllString(q.Text, "")
}

// queuedBy names who sent a waiting message: nothing for no sender, the
// person signed in, or the sender's name, or someone Pocket cannot name.
func (a *App) queuedBy(by string) string {
	if by == "" {
		return ""
	}
	if a.hello != nil && by == a.hello.User.ID {
		return " · you"
	}
	if name := a.userName(by); name != "" {
		return " · " + name
	}
	return " · someone"
}

// queueCount is the line above the queued messages.
func queueCount(n int) string {
	if n == 1 {
		return "1 message waiting for Pi"
	}
	return fmt.Sprintf("%d messages waiting for Pi", n)
}

// pendingQueued is the message the person just sent and Pi has not taken yet:
// its text, and whether the dock shows it. It shows while a send to a working
// session waits for its answer, unless the queue holds a message the person
// sent after it: the send is then the server's own row. Identity, never text,
// says which row that is, because an earlier message can start the same way
// and the server writes attachments into the text it lists.
func (a *App) pendingQueued() (string, bool) {
	cp := &a.composer
	if !cp.sending || cp.pendingSession != a.current || cp.pendingText == "" {
		return "", false
	}
	if a.view == nil || !a.view.Live.Busy {
		return "", false
	}
	if a.hello != nil {
		for _, q := range a.view.Inbox {
			if q.By == a.hello.User.ID && !cp.pendingBefore[q.ID] {
				return "", false
			}
		}
	}
	return cp.pendingText, true
}

// queueDockHeight is the tallest the dock draws before it scrolls: a short
// queue takes its own height, a long one scrolls, and the field stays whole.
const queueDockHeight = 180

// The views of this file that are not drawn on NSGo yet (the port's plan).

func (a *App) queueDock(cx *core.Scope) core.Node { return nil }

func (a *App) attachmentChips(cx *core.Scope) core.Node { return nil }
