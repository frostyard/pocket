package config

import (
	"errors"
	"os"
	"strings"
	"testing"
)

var errSecretMissing = errors.New("missing")

// secretRing is a keyring whose Delete answers deleteErr.
type secretRing struct {
	m         map[string][]byte
	deleteErr error
}

func (r *secretRing) Set(k string, b []byte) error { r.m[k] = b; return nil }
func (r *secretRing) Get(k string) ([]byte, error) {
	if b, ok := r.m[k]; ok {
		return b, nil
	}
	return nil, errSecretMissing
}
func (r *secretRing) Delete(k string) error {
	if r.deleteErr != nil {
		return r.deleteErr
	}
	delete(r.m, k)
	return nil
}

// TestForgetReportsAKeyringDeleteFailure: a keyring that keeps the token
// fails Forget, and the file goes all the same (#135).
func TestForgetReportsAKeyringDeleteFailure(t *testing.T) {
	const server = "https://example.org"
	ring := &secretRing{m: map[string][]byte{}, deleteErr: errors.New("keyring is locked")}
	c := Credentials{Ring: ring, NotFound: errSecretMissing, Dir: t.TempDir()}
	if err := c.SetToken(server, "fake-local-token"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.file(server), []byte("fake-local-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := c.Forget(server)
	if err == nil || !strings.Contains(err.Error(), "keyring is locked") {
		t.Fatalf("Forget with a locked keyring: %v", err)
	}
	if _, statErr := os.Stat(c.file(server)); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("the token file stays: %v", statErr)
	}
}

// TestForgetIgnoresWhatIsNotThere: a missing key and a keyring that is not
// supported fail nothing.
func TestForgetIgnoresWhatIsNotThere(t *testing.T) {
	for name, deleteErr := range map[string]error{
		"deleted":     nil,
		"not found":   errSecretMissing,
		"unsupported": errors.ErrUnsupported,
	} {
		t.Run(name, func(t *testing.T) {
			c := Credentials{Ring: &secretRing{m: map[string][]byte{}, deleteErr: deleteErr}, NotFound: errSecretMissing, Dir: t.TempDir()}
			if err := c.Forget("https://example.org"); err != nil {
				t.Errorf("Forget: %v", err)
			}
		})
	}
}
