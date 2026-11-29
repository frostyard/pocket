package pocket

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

// TestStreamTimesOutBeforeResponseHeaders checks that missing headers time out the stream.
func TestStreamTimesOutBeforeResponseHeaders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, server := net.Pipe()
		defer server.Close()
		defer client.Close()
		c, _ := NewClient("http://example.org", "test")
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = nil
		transport.DialContext = func(context.Context, string, string) (net.Conn, error) { return client, nil }
		c.HTTP.Transport = transport
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ended := make(chan error, 1)
		go func() { _, err := c.Events(ctx, StreamOptions{Tab: "test"}, func(Event) {}); ended <- err }()
		_, _ = http.ReadRequest(bufio.NewReader(server))
		<-time.After(76 * time.Second)
		synctest.Wait()
		select {
		case err := <-ended:
			if !errors.Is(err, errStreamQuiet) {
				t.Fatalf("ended with %v, want errStreamQuiet", err)
			}
		default:
			t.Fatal("/api/events still blocked after 76 seconds without response headers")
		}
	})
}

const streamTestHeaders = "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\n"

// streamTestPipe opens the stream and reads the request. The caller writes
// the response and can cancel the parent context without closing the pipes.
func streamTestPipe(t *testing.T, handle func(Event)) (net.Conn, <-chan error, context.Context, context.CancelFunc) {
	t.Helper()
	client, server := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_ = client.Close()
		_ = server.Close()
	})
	c, err := NewClient("http://example.org", "test")
	if err != nil {
		t.Fatal(err)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = func(context.Context, string, string) (net.Conn, error) { return client, nil }
	c.HTTP.Transport = transport
	result := make(chan error, 1)
	go func() { _, err := c.Events(ctx, StreamOptions{Tab: "test"}, handle); result <- err }()
	if _, err := http.ReadRequest(bufio.NewReader(server)); err != nil {
		t.Fatal(err)
	}
	return server, result, ctx, cancel
}

// TestStreamWaitsWhileHeadersComeInTime checks that timely headers and pings keep the stream open until cancellation.
func TestStreamWaitsWhileHeadersComeInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, ended, ctx, cancel := streamTestPipe(t, func(Event) {})
		defer cancel()
		go func() {
			// The first ping arrives after the original 75-second deadline.
			select {
			case <-ctx.Done():
				return
			case <-time.After(65 * time.Second):
			}
			if _, err := io.WriteString(server, streamTestHeaders); err != nil {
				return
			}
			for {
				select {
				case <-ctx.Done():
					return
				case <-time.After(15 * time.Second):
				}
				if _, err := io.WriteString(server, ": ping\n\n"); err != nil {
					return
				}
			}
		}()
		<-time.After(200 * time.Second)
		synctest.Wait()
		select {
		case err := <-ended:
			t.Fatalf("the stream ended despite timely headers and pings: %v", err)
		default:
		}
		cancel()
		if err := <-ended; !errors.Is(err, context.Canceled) {
			t.Fatalf("ended with %v, want context.Canceled", err)
		}
	})
}

// TestStreamTimesOutAfterDataStops checks that the stream times out after its last event.
func TestStreamTimesOutAfterDataStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		handled := make(chan Event, 1)
		server, ended, _, cancel := streamTestPipe(t, func(ev Event) { handled <- ev })
		defer cancel()
		if _, err := io.WriteString(server, streamTestHeaders+"event: hello\ndata: {}\n\n"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		select {
		case ev := <-handled:
			if ev.Name != "hello" {
				t.Fatalf("handled %q, want hello", ev.Name)
			}
		default:
			t.Fatal("the stream did not deliver the event")
		}
		<-time.After(76 * time.Second)
		synctest.Wait()
		select {
		case err := <-ended:
			if !errors.Is(err, errStreamQuiet) {
				t.Fatalf("ended with %v, want errStreamQuiet", err)
			}
		default:
			t.Fatal("/api/events still blocked after 76 seconds without data")
		}
	})
}
