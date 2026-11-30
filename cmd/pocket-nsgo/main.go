package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"

	"github.com/frostyard/pocket/internal/config"
	"github.com/frostyard/pocket/internal/github"
)

// version is stamped at build time.
var version = "dev"

// The least size of the window: the shell's two panes, and a little.
const (
	minWidth  core.Points = 760
	minHeight core.Points = 480
)

func main() {
	nsgo.Run(func(app *core.Scope) {
		nsgo.SetMainView(app, func(cx *core.Scope) core.Node {
			opts, err := platformOptions(cx)
			if err != nil {
				slog.Error("starting Pocket", "err", err)
			}
			return rootWith(opts)(cx)
		})
	}, nsgo.InstanceKey(os.Getenv("POCKET_INSTANCE")), nsgo.WindowSize(1360, 860),
		nsgo.WindowConstraints(core.WindowConstraints{MinWidth: minWidth, MinHeight: minHeight}))
}

// platformOptions are what this desktop gives the App: the settings file,
// the keyring, notifications, the badge, file pickers and the GitHub App's
// sign-in. They are the MyGo client's, on NSGo's services: the same
// settings file and the same keyring service (config.AppID), so a sign-in
// the MyGo client kept is this client's too.
func platformOptions(cx *core.Scope) (Options, error) {
	store, err := config.Open(os.Getenv("POCKET_CONFIG_DIR"))
	if err != nil {
		return Options{}, err
	}
	ring := nsgoRing{s: cx.Secrets()}
	ring.s.Service = config.AppID
	opts := Options{
		Version:   version,
		Store:     store,
		Creds:     creds(store.Dir(), ring),
		Notify:    newNotifier(cx),
		Badge:     cx.SetBadge,
		PickFiles: pickFiles(cx),
		SaveFile:  saveFile(cx),
		Raise:     func() {},
	}
	// Artifacts' pages show in a web view where the system has one.
	if core.Untracked(cx, cx.Env().HasWebView) {
		opts.Web = newNSGoWeb(cx)
	}
	if os.Getenv("POCKET_NO_KEYRING") == "" {
		auth := newGitHubAuth(ring)
		opts.GitHubAuth = auth
		opts.GitHub = func(ctx context.Context, _ string) (*github.Client, int, func(), error) {
			tok, gen, release, err := auth.Lease(ctx)
			if err != nil {
				return nil, 0, nil, err
			}
			return github.New(tok), gen, release, nil
		}
	}
	return opts, nil
}

// creds keeps tokens in the desktop's keyring, or, with POCKET_NO_KEYRING
// set (development), in a file of the config folder only.
func creds(dir string, ring config.Keyring) config.Credentials {
	if os.Getenv("POCKET_NO_KEYRING") != "" {
		return config.Credentials{Dir: dir}
	}
	return config.Credentials{Ring: ring, NotFound: errSecretNotFound, Dir: dir}
}

// errSecretNotFound is what nsgoRing.Get fails with for a missing key.
var errSecretNotFound = errors.New("no such secret")

// nsgoRing is NSGo's secure store as a config.Keyring, under the app's
// identifier as the service: keytar's service and account, as MyGo's
// secrets are, so both clients find one sign-in.
type nsgoRing struct{ s core.Secrets }

func (r nsgoRing) Set(key string, value []byte) error { return r.s.Set(key, string(value)) }

func (r nsgoRing) Get(key string) ([]byte, error) {
	v, ok, err := r.s.Get(key)
	switch {
	case err != nil:
		return nil, err
	case !ok:
		return nil, errSecretNotFound
	}
	return []byte(v), nil
}

func (r nsgoRing) Delete(key string) error { return r.s.Delete(key) }

// notifier shows desktop notifications through NSGo, and runs a pressed
// one's action.
type notifier struct {
	cx      *core.Scope
	mu      sync.Mutex
	n       int
	onPress map[string]func()
}

func newNotifier(cx *core.Scope) *notifier {
	n := &notifier{cx: cx, onPress: map[string]func(){}}
	cx.OnNotificationPress(func(id string) {
		n.mu.Lock()
		fn := n.onPress[id]
		delete(n.onPress, id)
		n.mu.Unlock()
		if fn != nil {
			fn()
		}
	})
	return n
}

func (n *notifier) Notify(title, body string, onClick func()) {
	n.cx.Post(func() {
		n.mu.Lock()
		n.n++
		id := "pocket-" + itoa(n.n)
		if onClick != nil {
			n.onPress[id] = onClick
		}
		n.mu.Unlock()
		if err := n.cx.ShowNotification(core.Notification{ID: id, Title: title, Body: body}, nil); err != nil {
			slog.Debug("notification", "err", err)
		}
	})
}

// pickFiles shows the system's file picker from a worker: the picker runs
// on the UI thread, and the worker waits for its answer.
func pickFiles(cx *core.Scope) func(context.Context) ([]string, error) {
	return func(ctx context.Context) ([]string, error) {
		type answer struct {
			paths []string
			err   error
		}
		ch := make(chan answer, 1)
		cx.Post(func() {
			if ctx.Err() != nil {
				return
			}
			cx.PickFiles(core.PickFilesOptions{Multiple: true, Title: "Attach files"}, func(files []core.File, err error) {
				var paths []string
				for _, f := range files {
					if f.Path != "" {
						paths = append(paths, f.Path)
					}
				}
				ch <- answer{paths, err}
			})
		})
		select {
		case a := <-ch:
			return a.paths, a.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// saveFile shows the system's save dialog from a worker for data: it is
// written to a private temporary file, which the dialog copies where the
// person chooses. The file stays until the dialog answers, even when ctx
// ends first: the dialog may still be open and copy it (#148).
func saveFile(cx *core.Scope) func(context.Context, SaveFileOptions, []byte) (bool, error) {
	return func(ctx context.Context, spec SaveFileOptions, data []byte) (bool, error) {
		dir, err := os.MkdirTemp("", "pocket-save-")
		if err != nil {
			return false, err
		}
		remove := func() { _ = os.RemoveAll(dir) }
		name := filepath.Base(firstNonEmpty(spec.Name, "pocket-file"))
		tmp := filepath.Join(dir, name)
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			remove()
			return false, err
		}
		type answer struct {
			saved bool
			err   error
		}
		ch := make(chan answer, 1)
		cx.Post(func() {
			if ctx.Err() != nil {
				remove()
				return
			}
			cx.SaveFile(core.SaveOptions{Name: name, Path: tmp, Data: data}, func(saved bool, _ string, err error) {
				remove()
				ch <- answer{saved, err}
			})
		})
		select {
		case a := <-ch:
			return a.saved, a.err
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
