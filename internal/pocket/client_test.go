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
	eof := func(*http.Request) (*http.Response, error) { return nil, io.EOF }
	for _, tc := range []struct {
		name, path, want string
		fn               signInTransport
	}{
		{"connection reset", "/join/" + code, "EOF", eof},
		{"malformed redirect", "/join/" + code, "the request failed", func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusFound, Status: "302 Found", Request: r, Body: http.NoBody,
				Header: http.Header{"Location": {r.URL.Path + "%zz"}}}, nil
		}},
		{"timeout", "/join/" + code, "no answer in time", func(*http.Request) (*http.Response, error) { return nil, context.DeadlineExceeded }},
		// The decoded path holds "%zz": only the escaped one parses again.
		{"escaped percent", "/join/" + code + "%25zz", "EOF", func(r *http.Request) (*http.Response, error) {
			if got := r.URL.EscapedPath(); got != "/join/"+code+"%25zz" {
				t.Errorf("the invite went to %q", got)
			}
			return nil, io.EOF
		}},
		{"reason phrase", "/join/" + code, "answered 502", func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusBadGateway, Status: "502 " + r.URL.Path, Request: r, Body: http.NoBody, Header: http.Header{}}, nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := http.DefaultTransport
			http.DefaultTransport = tc.fn
			t.Cleanup(func() { http.DefaultTransport = old })
			_, _, err := SignIn(context.Background(), "http://192.0.2.10:8080"+tc.path, "Pocket")
			if err == nil {
				t.Fatal("SignIn through a failing transport: no error")
			}
			if strings.Contains(err.Error(), code) || strings.Contains(err.Error(), "/join/") {
				t.Fatalf("the error shows the invite: %s", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("the error does not name %q: %s", tc.want, err)
			}
		})
	}
}

// TestSignInCheckHidesTheCredential: after the invite gave a token, a
// failed check of it shows neither the invite's code nor the token.
func TestSignInCheckHidesTheCredential(t *testing.T) {
	const code, token = "fake-local-invite", "fake-local-token"
	for _, tc := range []struct {
		name, want string
		me         func(r *http.Request) *http.Response
	}{
		{"server message", "answered 500", func(r *http.Request) *http.Response {
			return &http.Response{StatusCode: http.StatusInternalServerError, Status: "500 Internal Server Error", Request: r,
				Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":"bad token ` + token + `"}`))}
		}},
		{"malformed redirect", "the request failed", func(r *http.Request) *http.Response {
			return &http.Response{StatusCode: http.StatusFound, Status: "302 Found", Request: r, Body: http.NoBody,
				Header: http.Header{"Location": {"/join/" + code + "/" + token + "%zz"}}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := http.DefaultTransport
			http.DefaultTransport = signInTransport(func(r *http.Request) (*http.Response, error) {
				if strings.HasPrefix(r.URL.Path, "/join/") {
					h := http.Header{"Set-Cookie": {CookieName + "=" + token + "; Path=/"}}
					return &http.Response{StatusCode: http.StatusSeeOther, Status: "303 See Other", Request: r, Header: h, Body: http.NoBody}, nil
				}
				return tc.me(r), nil
			})
			t.Cleanup(func() { http.DefaultTransport = old })
			_, _, err := SignIn(context.Background(), "http://192.0.2.10:8080/join/"+code, "Pocket")
			if err == nil {
				t.Fatal("SignIn with a failing check: no error")
			}
			if strings.Contains(err.Error(), code) || strings.Contains(err.Error(), token) {
				t.Fatalf("the error shows a credential: %s", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("the error does not name %q: %s", tc.want, err)
			}
		})
	}
}
