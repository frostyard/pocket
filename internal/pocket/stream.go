package pocket

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Protocol is the version of the event stream's updates this client
// understands (web/store.js PROTOCOL): 5 takes live messages as deltas,
// only the newest rows' entries in a whole view (earlier ones come from
// Context), and light entries made whole in the next update.
const Protocol = 5

// streamQuiet is how long a connection can send nothing (no headers or data)
// before it counts as dead: five of the server's 15-second ping intervals.
const streamQuiet = 75 * time.Second

// errStreamQuiet reports that the connection ended because it sent nothing.
var errStreamQuiet = errors.New("the event stream sent nothing for 75 seconds")

// NewTabID returns an ID for one window's connection.
func NewTabID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "pocket-" + hex.EncodeToString(b)
}

// StreamOptions says what one connection to the event stream asks for.
type StreamOptions struct {
	// Tab names this window to the server, the same across reconnects.
	Tab string
	// Conversation is the session shown, 0 for none.
	Conversation int
	// Notify asks the server for the person's notifications over this
	// connection (embedder-notify events), as an embedder that shows its
	// own does.
	Notify bool
}

// Events opens the event stream and calls handle for each event until the
// connection ends or ctx is done. It returns why the connection ended;
// ErrSignedOut when the server refused the credential. It returns the
// retry delay the server asked for, 0 when it named none. A connection that
// sends neither headers nor data for 75 seconds ends with an error.
func (c *Client) Events(ctx context.Context, opts StreamOptions, handle func(Event)) (time.Duration, error) {
	q := url.Values{}
	q.Set("tab", opts.Tab)
	q.Set("p", strconv.Itoa(Protocol))
	if opts.Conversation != 0 {
		q.Set("c", strconv.Itoa(opts.Conversation))
	}
	if opts.Notify {
		q.Set("embedder", "notify")
	}
	sctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	req, err := c.request(sctx, http.MethodGet, "/api/events?"+q.Encode(), nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "text/event-stream")
	// Watch for silence before the response headers and during the stream.
	// The headers and every body read, pings included, count as life.
	alive := make(chan struct{}, 1)
	done := make(chan struct{})
	defer close(done)
	t := time.NewTimer(streamQuiet)
	go func() {
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-alive:
				if !t.Stop() {
					select {
					case <-t.C:
					default:
					}
				}
				t.Reset(streamQuiet)
			case <-t.C:
				cancel(errStreamQuiet)
				return
			}
		}
	}()
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if errors.Is(context.Cause(sctx), errStreamQuiet) {
			return 0, errStreamQuiet
		}
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	select {
	case alive <- struct{}{}:
	default:
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return 0, ErrSignedOut
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("the event stream answered %s", resp.Status)
	}
	r := newSSEReader(activity{resp.Body, alive})
	for {
		ev, err := r.Next()
		if err != nil {
			if ctx.Err() != nil {
				return r.retry, ctx.Err()
			}
			if errors.Is(context.Cause(sctx), errStreamQuiet) {
				return r.retry, errStreamQuiet
			}
			return r.retry, err
		}
		handle(ev)
	}
}

// Switch shows another session on an open connection: its events come on
// that connection after a "switched" event with seq.
func (c *Client) Switch(ctx context.Context, connection string, conversation int, seq int) error {
	body := map[string]any{"connection": connection, "seq": seq, "have": nil}
	if conversation == 0 {
		body["c"] = nil
	} else {
		body["c"] = conversation
	}
	return c.Post(ctx, "/api/switch", body, nil)
}

// IsSignedOut reports whether err means the credential is no good.
func IsSignedOut(err error) bool { return errors.Is(err, ErrSignedOut) }

// activity reports each read on alive, without waiting.
type activity struct {
	r     io.Reader
	alive chan<- struct{}
}

func (a activity) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	if n > 0 {
		select {
		case a.alive <- struct{}{}:
		default:
		}
	}
	return n, err
}
