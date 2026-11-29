package main

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"strings"
	"time"

	"github.com/frostyard/pocket/internal/pocket"
)

// link is the live connection to the server: one event stream, opened
// again with a growing wait after it drops.
type link struct {
	client *pocket.Client
	cancel context.CancelFunc
	tab    string
	// streamID names the open connection for /api/switch, from hello.
	streamID string
	// named is the conversation the stream URL named; hello compares it with a.current.
	named int
	// gen counts connections; events of an older one are dropped.
	gen int
	// switchSeq numbers switches, as the web app does.
	switchSeq int
	// switching is the seq of the switch the server has not confirmed
	// yet: session events until then are about the session left. It
	// belongs to one connection (gen): a new connection names the current
	// session itself, so it starts with none.
	switching int
	failures  int
}

// connect starts the link to server with auth, replacing any.
func (a *App) connect(server, auth string) {
	a.disconnect()
	client, err := pocket.NewClient(server, auth)
	if err != nil {
		a.signIn.err = err.Error()
		return
	}
	client.Drift = func(err error) {
		a.console.Add(levelWarn, "api", "A field Pocket does not read: "+err.Error())
	}
	// A sign-in to another server keeps no cookie of the last one. A
	// reconnect to the same server keeps the artifact page shown.
	if !sameServer(a.link.client, client) {
		a.signOutWeb()
	}
	a.link.client = client
	a.link.tab = pocket.NewTabID()
	a.link.failures = 0
	host := server
	if u, err := url.Parse(server); err == nil {
		host = u.Host
	}
	a.conn = connection{
		State: connConnecting, Daemon: "Pi Pocket", Host: host,
		OnRetry: a.reconnectNow,
	}
	a.console.Add(levelInfo, "link", "Connecting to "+host)
	ctx, cancel := context.WithCancel(context.Background())
	a.link.cancel = cancel
	a.openStream(ctx)
}

// disconnect stops the link.
func (a *App) disconnect() {
	if a.link.cancel != nil {
		a.link.cancel()
		a.link.cancel = nil
	}
	a.link.gen++
	a.link.streamID = ""
	a.link.switching = 0
}

// sameServer reports whether prev and next are signed in to the same
// server.
func sameServer(prev, next *pocket.Client) bool {
	if prev == nil || next == nil {
		return false
	}
	return prev.Base.String() == next.Base.String()
}

// reconnectNow drops the wait and connects again.
func (a *App) reconnectNow() {
	if a.link.client == nil {
		return
	}
	// Keep the authenticated client: in-flight route reads still belong
	// to this sign-in, even though the event stream is replaced.
	a.disconnect()
	if a.conn.State != connConnecting {
		a.conn.State = connReconnecting
	}
	a.conn.Reason = ""
	a.link.failures = 0
	ctx, cancel := context.WithCancel(context.Background())
	a.link.cancel = cancel
	a.openStream(ctx)
}

// openStream runs one connection on a goroutine; when it ends, it waits
// and opens the next, as long as ctx lives.
func (a *App) openStream(ctx context.Context) {
	a.link.gen++
	// The new connection opens on a.current: a switch the old one did
	// not confirm no longer gates anything, and its events are dropped
	// by gen.
	a.link.switching = 0
	gen := a.link.gen
	client := a.link.client
	a.link.named = a.current
	opts := pocket.StreamOptions{Tab: a.link.tab, Conversation: a.link.named, Notify: true}
	go func() {
		retry, err := client.Events(ctx, opts, func(ev pocket.Event) {
			a.post(func() {
				if gen != a.link.gen {
					return
				}
				a.handle(ev)
			})
		})
		if ctx.Err() != nil {
			return
		}
		a.post(func() {
			if gen != a.link.gen {
				return
			}
			a.streamEnded(ctx, retry, err)
		})
	}()
}

// streamEnded decides what follows a connection that dropped.
func (a *App) streamEnded(ctx context.Context, retry time.Duration, err error) {
	a.link.streamID = ""
	if pocket.IsSignedOut(err) {
		a.console.Add(levelError, "link", "The server no longer accepts this sign-in")
		a.signedOut("The server no longer accepts this device's sign-in. Paste a new sign-in link.")
		return
	}
	a.link.failures++
	wait := backoff(a.link.failures, retry)
	reason := "the connection closed"
	if err != nil && !errors.Is(err, context.Canceled) {
		reason = err.Error()
	}
	if a.conn.State == connConnected {
		a.conn.State = connReconnecting
	}
	a.conn.Reason = fmt.Sprintf("%s; trying again in %s", reason, wait.Round(time.Second))
	a.console.Add(levelWarn, "link", a.conn.Reason)
	a.after(wait, func() {
		if ctx.Err() != nil {
			return
		}
		a.openStream(ctx)
	})
}

// maxBackoff is the longest wait before a try.
const maxBackoff = 30 * time.Second

// backoff is the wait before the nth try: the server's retry at first,
// then doubling to 30 s, with jitter so many windows do not come at once.
// The retry is capped before it doubles, so no retry overflows (#151).
func backoff(n int, retry time.Duration) time.Duration {
	base := retry
	if base <= 0 {
		base = 1500 * time.Millisecond
	}
	d := min(base, maxBackoff)
	for range min(max(n-1, 0), 5) {
		d = min(2*d, maxBackoff)
	}
	return d/2 + time.Duration(rand.Int64N(int64(d/2)+1))
}

// signedOut forgets the credential and shows the sign-in screen.
func (a *App) signedOut(why string) {
	server := a.settings.Server
	a.disconnect()
	a.link.client = nil
	a.signOutWeb()
	if server != "" {
		// The sign-in screen says so: the device still holds a sign-in
		// that works (#135).
		if err := a.opts.Creds.Forget(server); err != nil {
			a.console.Add(levelWarn, "link", "Signing out: "+err.Error())
			why = strings.TrimSpace(why + " Pocket could not remove the sign-in from this device: " + err.Error() +
				". Remove it from the keyring, or revoke this device on the server.")
		}
	}
	a.signIn.err = why
	a.reset()
}

// switchTo shows conversation id (0 for none) on the open connection, or
// opens a new connection that names it.
func (a *App) switchTo(id int) {
	a.current = id
	if a.link.client == nil {
		return
	}
	if a.link.streamID == "" || a.link.cancel == nil {
		return // the next connection names it
	}
	a.link.switchSeq++
	seq := a.link.switchSeq
	a.link.switching = seq
	client, stream, gen := a.link.client, a.link.streamID, a.link.gen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		err := client.Switch(ctx, stream, id, seq)
		if err == nil {
			return
		}
		a.post(func() {
			// A later switch, a new connection or a new sign-in owns
			// the link now.
			if a.link.switchSeq != seq || a.link.gen != gen || a.link.client != client {
				a.console.Add(levelInfo, "link", "Ignored a superseded session switch that failed: "+err.Error())
				return
			}
			a.console.Add(levelWarn, "link", "Switching sessions failed, reconnecting: "+err.Error())
			a.link.switching = 0
			a.reconnectNow()
		})
	}()
}
