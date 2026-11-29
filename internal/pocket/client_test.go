package pocket

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// signInTransport fails every request, as a reset connection does.
type signInTransport struct{}

func (signInTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("EOF")
}

// TestInviteErrorHidesTheCode: an invite that fails in transport names the
// host and the failure, never the invite's code, which is still valid
// (#138).
func TestInviteErrorHidesTheCode(t *testing.T) {
	old := http.DefaultTransport
	http.DefaultTransport = signInTransport{}
	t.Cleanup(func() { http.DefaultTransport = old })
	const code = "fake-local-invite"
	_, _, err := SignIn(context.Background(), "http://192.0.2.10:8080/join/"+code, "Pocket")
	if err == nil {
		t.Fatal("SignIn through a failing transport: no error")
	}
	if strings.Contains(err.Error(), code) || strings.Contains(err.Error(), "/join/") {
		t.Fatalf("the error shows the invite: %s", err)
	}
	if !strings.Contains(err.Error(), "192.0.2.10:8080") || !strings.Contains(err.Error(), "EOF") {
		t.Errorf("the error does not name the host and the failure: %s", err)
	}
}
