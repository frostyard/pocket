package pocket

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// signInTransport answers every request with fn, as a broken network or
// server does.
type signInTransport func(*http.Request) (*http.Response, error)

func (f signInTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestInviteErrorHidesTheCode: an invite that fails in transport names the
// host and the kind of failure, never the invite's code, which is still
// valid (#138). A Location header that does not parse is quoted in Go's
// error, so it must not reach the message either.
func TestInviteErrorHidesTheCode(t *testing.T) {
	const code = "fake-local-invite"
	for _, tc := range []struct {
		name, want string
		fn         signInTransport
	}{
		{"connection reset", "EOF", func(*http.Request) (*http.Response, error) { return nil, io.EOF }},
		{"malformed redirect", "the request failed", func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusFound, Status: "302 Found", Request: r, Body: http.NoBody,
				Header: http.Header{"Location": {r.URL.Path + "%zz"}}}, nil
		}},
		{"timeout", "no answer in time", func(*http.Request) (*http.Response, error) { return nil, context.DeadlineExceeded }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := http.DefaultTransport
			http.DefaultTransport = tc.fn
			t.Cleanup(func() { http.DefaultTransport = old })
			_, _, err := SignIn(context.Background(), "http://192.0.2.10:8080/join/"+code, "Pocket")
			if err == nil {
				t.Fatal("SignIn through a failing transport: no error")
			}
			if strings.Contains(err.Error(), code) || strings.Contains(err.Error(), "/join/") {
				t.Fatalf("the error shows the invite: %s", err)
			}
			if !strings.Contains(err.Error(), "192.0.2.10:8080") || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("the error does not name the host and %q: %s", tc.want, err)
			}
		})
	}
}
