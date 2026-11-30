package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/frostyard/pocket/internal/pocket"
)

func TestComposerDropPasteAndRemove(t *testing.T) {
	received := make(chan string, 2)
	app, a := startDocks(t, 850, 300, func(a *App) {
		a.current = 7
		a.composer.reset(7)
		a.link.client.HTTP = &http.Client{Transport: dockHTTP(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/upload") {
				data, _ := io.ReadAll(r.Body)
				received <- r.URL.Query().Get("name") + ":" + string(data)
				return reply(r, `{"path":"/uploads/file","name":"file","mime":"text/plain","size":4}`), nil
			}
			return snapshotHTTP{}.RoundTrip(r)
		})}
	}, func(a *App, cx *core.Scope) core.Node { return a.composerView(cx) })
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("text"), 0600); err != nil {
		t.Fatal(err)
	}
	app.DropFiles("id:composer", (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String())
	app.WaitUntil(dockWait, func() bool { return len(a.composer.files[7]) == 1 && !a.composer.files[7][0].uploading })
	if got := <-received; got != "notes.txt:text" {
		t.Fatalf("upload %q", got)
	}
	app.Paste("id:composer", core.PasteEvent{Files: []core.PastedFile{{MIME: "image/png", Data: []byte("png bytes")}}})
	app.WaitUntil(dockWait, func() bool { return len(a.composer.files[7]) == 2 && !a.composer.files[7][1].uploading })
	if got := <-received; got != "pasted-image.png:png bytes" {
		t.Fatalf("paste upload %q", got)
	}
	app.Press("role:button Remove attachment notes.txt")
	if len(a.composer.files[7]) != 1 || a.composer.files[7][0].name != "pasted-image.png" {
		t.Fatal("chip removal lost wrong file")
	}
	if app.Exists("role:button Remove attachment notes.txt") {
		t.Fatal("the removed file's chip stayed")
	}
}

func TestRemovedUploadCannotReturnAndSendWaits(t *testing.T) {
	app, a := startLogic(t)
	ran := countPosts(a)
	a.current = 7
	a.composer.reset(7)
	entered, release := make(chan struct{}), make(chan struct{})
	a.link.client.HTTP = &http.Client{Transport: dockHTTP(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/upload") {
			t.Errorf("sent before upload finished: %s", r.URL)
		}
		close(entered)
		<-release
		return reply(r, `{"path":"/uploads/example","name":"example.txt","size":4}`), nil
	})}
	a.uploadAttachment(7, "example.txt", func() ([]byte, error) { return []byte("text"), nil })
	<-entered
	a.composer.draft = "keep this draft"
	a.send(a.composer.draft, "")
	if a.composer.sending || a.composer.draft != "keep this draft" {
		t.Fatal("send consumed a pending upload")
	}
	a.composer.files[7] = nil
	before := ran()
	close(release)
	app.WaitUntil(dockWait, func() bool { return ran() > before })
	if len(a.composer.files[7]) != 0 {
		t.Fatal("removed upload came back")
	}
}

func TestFailedAttachmentSendRestoresOriginalSessionDraft(t *testing.T) {
	app, a := startLogic(t)
	a.current = 7
	a.composer.reset(7)
	a.composer.filesFor(7)
	a.composer.files[7] = []*composerFile{{name: "example.txt", file: pocket.Attachment{Path: "/uploads/example", Name: "example.txt"}}}
	a.composer.draft = "inspect this"
	entered, release := make(chan struct{}), make(chan struct{})
	a.link.client.HTTP = &http.Client{Transport: dockHTTP(func(r *http.Request) (*http.Response, error) {
		var body struct {
			Text        string              `json:"text"`
			Attachments []pocket.Attachment `json:"attachments"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if r.URL.Path != "/api/c/7/submit" || body.Text != "inspect this" || len(body.Attachments) != 1 || body.Attachments[0].Path != "/uploads/example" {
			t.Errorf("wrong submitted draft %s %+v", r.URL, body)
		}
		close(entered)
		<-release
		resp := reply(r, `{"error":"Try later"}`)
		resp.StatusCode = 503
		return resp, nil
	})}
	a.send(a.composer.draft, "")
	<-entered
	a.current = 8
	a.composer.reset(8)
	a.composer.draft = "other session"
	close(release)
	app.WaitUntil(dockWait, func() bool { return !a.composer.sending })
	if a.composer.draft != "other session" || len(a.composer.files[8]) != 0 {
		t.Fatal("failure contaminated current session")
	}
	a.composer.reset(7)
	if a.composer.draft != "inspect this" || len(a.composer.files[7]) != 1 {
		t.Fatal("failure lost original draft")
	}
	a.composer.resetRequests()
	if len(a.composer.files) != 0 {
		t.Fatal("remote file references survived sign-out")
	}
}

func TestQueueEditRestoresTextAndAttachmentsAfterNavigation(t *testing.T) {
	app, a := startLogic(t)
	a.current = 7
	a.composer.reset(7)
	a.composer.draft = "existing draft"
	entered, release := make(chan struct{}), make(chan struct{})
	a.link.client.HTTP = &http.Client{Transport: dockHTTP(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/c/7/edit-queued" {
			t.Errorf("wrong queue route %s", r.URL)
		}
		close(entered)
		<-release
		return reply(r, `{"text":"returned message","attachments":[{"path":"/uploads/example","name":"example.txt"}]}`), nil
	})}
	a.queueAction(42, "", "edit")
	<-entered
	a.queueAction(42, "", "edit")
	a.current = 8
	a.composer.reset(8)
	a.composer.draft = "different draft"
	close(release)
	app.WaitUntil(dockWait, func() bool { return !a.composer.queueBusy })
	if a.composer.draft != "different draft" {
		t.Fatal("late edit overwrote another session")
	}
	a.composer.reset(7)
	if a.composer.draft != "returned message\n\nexisting draft" || len(a.composer.files[7]) != 1 {
		t.Fatal("returned draft was lost")
	}
}

func TestQueueControlsRespectSenderAndViewer(t *testing.T) {
	app, a := startDocks(t, 360, 500, func(a *App) {
		a.view.Inbox = []pocket.QueueRow{{ID: 42, By: "u1", Mode: "followUp", Text: "Check the tests"}, {ID: 43, By: "u2", Mode: "followUp", Text: "Another person's message"}}
		a.view.Held = []pocket.HeldMessage{{Key: "held1", By: "u1", Mode: "followUp", Text: "Continue the review"}}
	}, func(a *App, cx *core.Scope) core.Node { return a.queueSection(cx) })
	if !app.Exists("role:button Edit queued 42") {
		t.Fatal("own message cannot be edited")
	}
	if app.Exists("role:button Edit queued 43") {
		t.Fatal("another sender's message can be edited")
	}
	a.hello.User.Role = "viewer"
	dockRedraw(app, a)
	if n := len(app.Query("role:button")); n != 0 {
		t.Fatalf("viewer offered %d mutations", n)
	}
}

func TestAttachmentSizeLimitBeforeUpload(t *testing.T) {
	app, a := startLogic(t)
	a.current = 7
	a.composer.reset(7)
	path := filepath.Join(t.TempDir(), "large.bin")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Truncate(pocket.MaxUpload + 1); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	a.link.client.HTTP = &http.Client{Transport: dockHTTP(func(r *http.Request) (*http.Response, error) {
		t.Errorf("oversized file reached %s", r.URL)
		return reply(r, `{}`), nil
	})}
	a.attachFiles(7, []string{path})
	app.WaitUntil(dockWait, func() bool { return !a.composer.files[7][0].uploading })
	if a.composer.files[7][0].err == "" || a.composer.filesReady() {
		t.Fatal("oversized file became sendable")
	}
}

func TestPostedComposerSendKeepsOriginalSession(t *testing.T) {
	app, a := startLogic(t)
	a.current = 7
	a.composer.reset(7)
	a.link.client.HTTP = &http.Client{Transport: dockHTTP(func(r *http.Request) (*http.Response, error) {
		t.Errorf("send moved to %s", r.URL)
		return reply(r, `{}`), nil
	})}
	a.postComposerSend("original message", "")
	a.current = 8
	a.composer.reset(8)
	a.composer.draft = "another draft"
	app.WaitUntil(dockWait, func() bool { return a.composer.drafts[7] == "original message" })
	if a.composer.draft != "another draft" {
		t.Fatal("navigation lost active draft")
	}
}

// Enter empties the field before its send runs; a send that can no longer
// go by then gives the words back to the draft, and nothing is sent (#149).
func TestPostedComposerSendKeepsTheDraftWhenItCannotGo(t *testing.T) {
	for _, tc := range []struct {
		name  string
		block func(a *App)
	}{
		{"steering taken away", func(a *App) { a.hello.User.Role = "viewer" }},
		{"another send out", func(a *App) { a.composer.sending = true }},
		{"an upload not ready", func(a *App) {
			a.composer.files[7] = []*composerFile{{name: "notes.txt", uploading: true}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, a := startLogic(t)
			a.current = 7
			a.composer.reset(7)
			a.link.client.HTTP = &http.Client{Transport: dockHTTP(func(r *http.Request) (*http.Response, error) {
				t.Errorf("an ineligible send reached %s", r.URL)
				return reply(r, `{}`), nil
			})}
			a.composer.draft = "words to keep"
			a.composerSubmit("")
			if a.composer.draft != "" {
				t.Fatalf("Enter left %q in the field", a.composer.draft)
			}
			tc.block(a) // before the posted send runs
			app.WaitUntil(dockWait, func() bool { return a.composer.draft != "" })
			if a.composer.draft != "words to keep" {
				t.Fatalf("draft %q, want the words back", a.composer.draft)
			}
			if len(a.composer.history) != 0 {
				t.Fatalf("an unsent message went to history: %v", a.composer.history)
			}
		})
	}
}

func TestUploadCancellationByRemoveAndSignOut(t *testing.T) {
	for _, remove := range []bool{true, false} {
		t.Run(map[bool]string{true: "remove", false: "sign-out"}[remove], func(t *testing.T) {
			entered, cancelled := make(chan struct{}), make(chan struct{})
			draw := func(a *App, cx *core.Scope) core.Node { return a.attachmentChips(cx) }
			if !remove {
				draw = nil
			}
			app, a := startDocks(t, 600, 100, func(a *App) {
				a.current = 7
				a.composer.reset(7)
				a.link.client.HTTP = &http.Client{Transport: dockHTTP(func(r *http.Request) (*http.Response, error) {
					if r.ContentLength != 10<<20 {
						t.Errorf("content length %d", r.ContentLength)
					}
					close(entered)
					<-r.Context().Done()
					close(cancelled)
					return nil, r.Context().Err()
				})}
			}, draw)
			ran := countPosts(a)
			// A sparse file exercises the streaming path without allocating its body.
			path := filepath.Join(t.TempDir(), "large.bin")
			f, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			if err = f.Truncate(10 << 20); err != nil {
				t.Fatal(err)
			}
			_ = f.Close()
			a.attachFiles(7, []string{path})
			dockRedraw(app, a)
			<-entered
			before := ran()
			if remove {
				app.Press("role:button Remove attachment large.bin")
			} else {
				a.link.client = nil
				a.reset()
			}
			<-cancelled
			app.WaitUntil(dockWait, func() bool { return ran() > before })
			if len(a.composer.files[7]) != 0 {
				t.Fatal("cancelled upload returned")
			}
		})
	}
}

func TestQueuedEditKeepsTextAfterFailureOrSignOut(t *testing.T) {
	for _, held := range []bool{false, true} {
		for _, signedOut := range []bool{false, true} {
			t.Run(fmt.Sprintf("held=%v/signout=%v", held, signedOut), func(t *testing.T) {
				app, a := startLogic(t)
				ran := countPosts(a)
				a.current = 7
				a.composer.reset(7)
				a.composer.draft = "existing"
				a.view.Inbox = []pocket.QueueRow{{ID: 42, By: "u1", Text: "recover this"}}
				a.view.Held = []pocket.HeldMessage{{Key: "h1", By: "u1", Text: "recover this"}}
				entered, release := make(chan struct{}), make(chan struct{})
				a.link.client.HTTP = &http.Client{Transport: dockHTTP(func(r *http.Request) (*http.Response, error) {
					close(entered)
					<-release
					resp := reply(r, `{"error":"conflict"}`)
					resp.StatusCode = 409
					return resp, nil
				})}
				key := ""
				if held {
					key = "h1"
				}
				a.queueAction(42, key, "edit")
				<-entered
				if a.composer.draft != "recover this\n\nexisting" {
					t.Fatal("text not retained before request")
				}
				if signedOut {
					key := a.account
					a.link.client = nil
					a.reset()
					// The text waits for the account it belongs to.
					if a.composer.kept[key].drafts[7] != "recover this\n\nexisting" {
						t.Fatal("sign-out lost the recovery copy")
					}
					a.composer.adopt(key)
					a.composer.reset(7)
				}
				before := ran()
				close(release)
				app.WaitUntil(dockWait, func() bool { return ran() > before })
				if a.composer.draft != "recover this\n\nexisting" {
					t.Fatal("failed edit lost recovery copy")
				}
			})
		}
	}
}

func TestQueueDriverAndRemoteAttachmentControls(t *testing.T) {
	app, a := startDocks(t, 500, 650, func(a *App) {
		a.current = 7
		a.composer.reset(7)
		a.hello.Server.Collab = 2
		a.view.Turns = pocket.Turns{On: true, Driver: "u2"}
		a.view.Inbox = []pocket.QueueRow{{ID: 42, By: "u1", Mode: "followUp", Text: "mine"}, {ID: 43, By: "u2", Mode: "followUp", Text: "theirs"}}
		a.view.Held = []pocket.HeldMessage{{Key: "h1", By: "u1", Text: "mine"}, {Key: "h2", By: "u2", Text: "theirs"}}
	}, func(a *App, cx *core.Scope) core.Node { return a.queueSection(cx) })
	for _, label := range []string{"Edit queued 42", "Withdraw queued 43", "Edit held h1", "Edit held h2", "Discard held h2", "Send held messages"} {
		if app.Exists("role:button " + label) {
			t.Errorf("blocked control %s visible", label)
		}
	}
	for _, label := range []string{"Withdraw queued 42", "Discard held h1"} {
		if !app.Exists("role:button " + label) {
			t.Errorf("own withdrawal %s hidden", label)
		}
	}
	a.view.Conversation.Cwd = "ssh://example.org/work"
	if a.canAttach(7) {
		t.Fatal("remote upload allowed")
	}
	a.view.Conversation.Cwd = "/work"
	a.hello.User.Role = "viewer"
	if a.pasteAttachments(7, core.PasteEvent{Files: []core.PastedFile{{MIME: "image/png", Data: []byte("png")}}}) {
		t.Fatal("viewer paste consumed")
	}
	if len(dockToasts(a)) == 0 {
		t.Fatal("viewer paste silently ignored")
	}
}

func TestWithdrawAlreadySentReportsFailure(t *testing.T) {
	app, a := startLogic(t)
	a.current = 7
	a.link.client.HTTP = &http.Client{Transport: dockHTTP(func(r *http.Request) (*http.Response, error) { return reply(r, `{"result":"already-sent"}`), nil })}
	a.queueAction(42, "", "drop")
	app.WaitUntil(dockWait, func() bool { return !a.composer.queueBusy })
	if len(a.pendingToasts) == 0 || !strings.Contains(a.pendingToasts[0], "already gone") {
		t.Fatal("withdraw result lost")
	}
}

func TestAttachmentDirectoryRejected(t *testing.T) {
	app, a := startLogic(t)
	a.current = 7
	a.composer.reset(7)
	a.attachFiles(7, []string{t.TempDir()})
	app.WaitUntil(dockWait, func() bool { return !a.composer.files[7][0].uploading })
	if !strings.Contains(a.composer.files[7][0].err, "regular file") {
		t.Fatal("directory accepted")
	}
}

// queueSteps answers the queue's requests in order, one step per request. A
// nil step fails the request at the transport, as a lost answer does.
type queueSteps struct {
	mu    sync.Mutex
	steps []func(*http.Request) (*http.Response, error)
}

func (s *queueSteps) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	var step func(*http.Request) (*http.Response, error)
	if len(s.steps) > 0 {
		step = s.steps[0]
		s.steps = s.steps[1:]
	}
	s.mu.Unlock()
	if step == nil {
		return nil, fmt.Errorf("connection reset by the server")
	}
	return step(r)
}

func queueConflict(r *http.Request) (*http.Response, error) {
	resp := reply(r, `{"error":"conflict"}`)
	resp.StatusCode = http.StatusConflict
	return resp, nil
}

func queueReturned(r *http.Request) (*http.Response, error) {
	return reply(r, `{"text":"queued message","attachments":[{"path":"/uploads/example","name":"example.txt"}]}`), nil
}

func TestQueuedEditRetryRecoversOneCopy(t *testing.T) {
	for _, held := range []bool{false, true} {
		t.Run(fmt.Sprintf("held=%v", held), func(t *testing.T) {
			app, a := startLogic(t)
			a.current = 7
			a.composer.reset(7)
			a.composer.draft = "existing draft"
			a.view.Inbox = []pocket.QueueRow{{ID: 42, By: "u1", Text: "queued message"}}
			a.view.Held = []pocket.HeldMessage{{Key: "h1", By: "u1", Text: "queued message"}}
			a.link.client.HTTP = &http.Client{Transport: &queueSteps{steps: []func(*http.Request) (*http.Response, error){
				queueConflict, queueConflict,
			}}}
			key := ""
			if held {
				key = "h1"
			}
			for range 2 {
				a.queueAction(42, key, "edit")
				app.WaitUntil(dockWait, func() bool { return !a.composer.queueBusy })
			}
			if a.composer.draft != "queued message\n\nexisting draft" {
				t.Fatalf("a retried edit copied its message twice: %q", a.composer.draft)
			}
			a.link.client = nil
			a.reset()
			if len(a.composer.queueRecovered) != 0 {
				t.Fatal("sign-out kept a queue recovery marker")
			}
		})
	}
}

func TestQueuedEditRecoversEqualTextOfAnotherMessage(t *testing.T) {
	app, a := startLogic(t)
	a.current = 7
	a.composer.reset(7)
	a.composer.draft = "existing draft"
	// Two messages read the same: identity, not text, decides what was copied.
	a.view.Inbox = []pocket.QueueRow{{ID: 42, By: "u1", Text: "same words"}, {ID: 43, By: "u1", Text: "same words"}}
	a.link.client.HTTP = &http.Client{Transport: &queueSteps{steps: []func(*http.Request) (*http.Response, error){
		queueConflict, queueConflict,
	}}}
	a.queueAction(42, "", "edit")
	app.WaitUntil(dockWait, func() bool { return !a.composer.queueBusy })
	a.queueAction(43, "", "edit")
	app.WaitUntil(dockWait, func() bool { return !a.composer.queueBusy })
	if a.composer.draft != "same words\n\nsame words\n\nexisting draft" {
		t.Fatalf("a message with the same text was treated as one already copied: %q", a.composer.draft)
	}
}

func TestQueuedEditAfterLostAnswerKeepsOneCopy(t *testing.T) {
	app, a := startLogic(t)
	a.current = 7
	a.composer.reset(7)
	a.composer.draft = "existing draft"
	a.view.Inbox = []pocket.QueueRow{{ID: 42, By: "u1", Text: "queued message"}}
	// The first answer is lost; the server may have removed the message, so the
	// retry must copy it once and still take the attachments of its answer.
	a.link.client.HTTP = &http.Client{Transport: &queueSteps{steps: []func(*http.Request) (*http.Response, error){
		nil, queueReturned,
	}}}
	for range 2 {
		a.queueAction(42, "", "edit")
		app.WaitUntil(dockWait, func() bool { return !a.composer.queueBusy })
	}
	if a.composer.draft != "queued message\n\nexisting draft" {
		t.Fatalf("the retried edit copied its message twice: %q", a.composer.draft)
	}
	if len(a.composer.files[7]) != 1 || a.composer.files[7][0].file.Path != "/uploads/example" {
		t.Fatal("the answer's attachments were not restored")
	}
	if len(a.composer.queueRecovered) != 0 {
		t.Fatal("the recovery marker survived the edit")
	}
}

// TestQueuedEditRetriesKeepDraftEditAndAttachmentsOnce walks one Edit through
// a conflict, an ambiguous failure and a success, with the person editing the
// recovered text between attempts: the retries add no second copy of the
// message, keep that edit and the attachment already in the composer, and add
// the answer's attachments exactly once.
func TestQueuedEditRetriesKeepDraftEditAndAttachmentsOnce(t *testing.T) {
	for _, held := range []bool{false, true} {
		t.Run(fmt.Sprintf("held=%v", held), func(t *testing.T) {
			app, a := startLogic(t)
			a.current = 7
			a.composer.reset(7)
			a.composer.draft = "existing draft"
			a.composer.filesFor(7)
			a.composer.files[7] = []*composerFile{{name: "earlier.txt", file: pocket.Attachment{Path: "/uploads/earlier", Name: "earlier.txt"}}}
			a.view.Inbox = []pocket.QueueRow{{ID: 42, By: "u1", Text: "queued message"}}
			a.view.Held = []pocket.HeldMessage{{Key: "h1", By: "u1", Text: "queued message"}}
			a.link.client.HTTP = &http.Client{Transport: &queueSteps{steps: []func(*http.Request) (*http.Response, error){
				queueConflict, nil, queueReturned,
			}}}
			key := ""
			if held {
				key = "h1"
			}
			a.queueAction(42, key, "edit")
			app.WaitUntil(dockWait, func() bool { return !a.composer.queueBusy })
			// The person writes on in the recovered text between attempts.
			a.composer.draft += " more"
			a.queueAction(42, key, "edit")
			app.WaitUntil(dockWait, func() bool { return !a.composer.queueBusy })
			a.queueAction(42, key, "edit")
			app.WaitUntil(dockWait, func() bool { return !a.composer.queueBusy })
			if a.composer.draft != "queued message\n\nexisting draft more" {
				t.Fatalf("the retries copied the message again or lost the person's edit: %q", a.composer.draft)
			}
			files := a.composer.files[7]
			if len(files) != 2 || files[0].file.Path != "/uploads/example" || files[1].file.Path != "/uploads/earlier" {
				t.Fatalf("attachments after the retries: %+v", files)
			}
			if len(a.composer.queueRecovered) != 0 {
				t.Fatalf("the recovery marker survived the edit: %v", a.composer.queueRecovered)
			}
		})
	}
}

// queuedTester draws a session's docks and field, as the conversation
// pane stacks them, after setup.
func queuedTester(t *testing.T, h core.Points, setup func(a *App)) (*nsgotest.App, *App) {
	t.Helper()
	return startDocks(t, dockWidthPt, h, func(a *App) {
		a.current = 7
		a.view = pocket.NewView()
		setup(a)
	}, conversationDocks)
}

// A waiting message shows above the field, as the web app shows it, and goes
// once Pi takes it as a turn.
func TestQueuedMessageShowsAboveComposer(t *testing.T) {
	app, a := queuedTester(t, dockHeightPt, func(a *App) {
		a.view.Live.Busy = true
		a.view.Inbox = []pocket.QueueRow{{ID: 42, By: "u1", Mode: "followUp", Text: "[from: Brian] Check the tests"}}
	})
	for _, want := range []string{"1 message waiting for Pi", "Queue", "· you", "Check the tests"} {
		if !app.Exists("text:" + want) {
			t.Errorf("the dock lacks %q: %q", want, app.Texts())
		}
	}
	if app.Exists("text:[from:") {
		t.Errorf("the dock keeps the sender's prefix: %q", app.Texts())
	}
	if !app.Exists("role:button Withdraw queued 42") {
		t.Error("a waiting message cannot be withdrawn from the dock")
	}
	// Pi took it as a turn: the row is a message now, not a waiting one.
	a.view.Inbox = nil
	dockRedraw(app, a)
	if app.Exists("text:waiting for Pi") || app.Exists("text:Check the tests") {
		t.Errorf("the taken message is still waiting: %q", app.Texts())
	}
}

// The message being sent shows as its own row until the server lists it.
func TestPendingMessageShowsAboveComposer(t *testing.T) {
	app, a := queuedTester(t, dockHeightPt, func(a *App) {
		a.view.Live.Busy = true
		cp := &a.composer
		cp.sending, cp.pendingText, cp.pendingSession = true, "Run the linter", 7
	})
	for _, want := range []string{"Sending", "Run the linter", "1 message waiting for Pi"} {
		if !app.Exists("text:" + want) {
			t.Errorf("the dock lacks %q: %q", want, app.Texts())
		}
	}
	// The server lists the message it took: 1 row, never 2.
	a.view.Inbox = []pocket.QueueRow{{ID: 42, By: "u1", Mode: "followUp", Text: "[from: Brian] Run the linter"}}
	dockRedraw(app, a)
	if n := textCount(app, "Run the linter"); n != 1 {
		t.Errorf("the sent message drawn %d times, want once: %q", n, app.Texts())
	}
	// Pi is not working any more, and nothing waits: no dock.
	a.view.Live.Busy, a.view.Inbox = false, nil
	dockRedraw(app, a)
	if app.Exists("text:waiting for Pi") || app.Exists("text:Run the linter") || app.Exists("text:Sending") {
		t.Errorf("an empty queue draws a dock: %q", app.Texts())
	}
}

// The dock says what waits, in the web app's words.
func TestQueuedModeAndText(t *testing.T) {
	modes := []struct {
		row  pocket.QueueRow
		want string
	}{
		{pocket.QueueRow{Mode: "steer"}, "Steer"},
		{pocket.QueueRow{Mode: "followUp"}, "Queue"},
		{pocket.QueueRow{Mode: "write"}, "Note"},
		{pocket.QueueRow{Mode: "interrupt"}, "Note"},
		{pocket.QueueRow{Mode: "followUp", Reports: []string{"Duncan"}}, "Report"},
		{pocket.QueueRow{Mode: "followUp", Reports: []string{"Duncan", "Irulan"}}, "Reports"},
	}
	for _, m := range modes {
		if got := queuedMode(m.row); got != m.want {
			t.Errorf("queuedMode(%+v) = %q, want %q", m.row, got, m.want)
		}
	}
	texts := []struct {
		row  pocket.QueueRow
		want string
	}{
		{pocket.QueueRow{Text: "[from: Brian] Check the tests"}, "Check the tests"},
		{pocket.QueueRow{Text: "No prefix here"}, "No prefix here"},
		{pocket.QueueRow{Label: "An input", Summary: "for the form"}, "An input · for the form"},
		{pocket.QueueRow{Label: "An input"}, "An input"},
		{pocket.QueueRow{Reports: []string{"Duncan"}}, "from Duncan, on its way to Pi"},
		{pocket.QueueRow{Reports: []string{"Duncan", "Irulan"}}, "from Duncan, Irulan, on their way to Pi"},
	}
	for _, x := range texts {
		if got := queueRowText(x.row); got != x.want {
			t.Errorf("queueRowText(%+v) = %q, want %q", x.row, got, x.want)
		}
	}
}

// A long queue, or one long held message, never pushes the composer out of
// the window: the dock scrolls inside a height of its own.
func TestQueueDockKeepsComposerVisible(t *testing.T) {
	const height = 420
	app, _ := queuedTester(t, height, fullQueue)
	if b := app.Find("id:composer").WindowFrame(); !dockWhole(b, height) {
		t.Fatalf("the composer field is out of the window: %+v", b)
	}
	if b := app.Find("id:composer-send").WindowFrame(); !dockWhole(b, height) {
		t.Errorf("the send button is out of the window: %+v", b)
	}
}

// An earlier message by the same person that starts the same way never hides
// the send waiting now.
func TestPendingMessageStaysBesideEarlierPrefix(t *testing.T) {
	app, _ := queuedTester(t, dockHeightPt, func(a *App) {
		a.view.Live.Busy = true
		a.view.Inbox = []pocket.QueueRow{{ID: 41, By: "u1", Mode: "followUp", Text: "[from: Brian] Continue"}}
		cp := &a.composer
		cp.sending, cp.pendingText, cp.pendingSession = true, "Continue with the tests", 7
		cp.pendingBefore = map[int]bool{41: true}
	})
	for _, want := range []string{"Sending", "Continue with the tests", "2 messages waiting for Pi"} {
		if !app.Exists("text:" + want) {
			t.Errorf("the dock lacks %q: %q", want, app.Texts())
		}
	}
}

// The server writes the attachments into the queued text: the send is the
// server's own row, drawn 1 time and no longer as a local Sending row.
func TestPendingMessageGoesWhenTheServerListsItWithAttachments(t *testing.T) {
	app, _ := queuedTester(t, dockHeightPt, func(a *App) {
		a.view.Live.Busy = true
		cp := &a.composer
		cp.sending, cp.pendingText, cp.pendingSession = true, "Run the linter", 7
		cp.pendingBefore = map[int]bool{}
		a.view.Inbox = []pocket.QueueRow{{ID: 42, By: "u1", Mode: "followUp", Text: "[from: Brian] Run the linter\n\n[attached: /uploads/notes.txt]"}}
	})
	if n := textCount(app, "Run the linter"); n != 1 {
		t.Errorf("the sent message drawn %d times, want once: %q", n, app.Texts())
	}
	if app.Exists("text:Sending") {
		t.Errorf("the dock still shows the local send: %q", app.Texts())
	}
	if !app.Exists("text:1 message waiting for Pi") {
		t.Errorf("the count line is wrong: %q", app.Texts())
	}
}
