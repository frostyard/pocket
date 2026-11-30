package main

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/frostyard/pocket/internal/pocket"
)

// Every reconnect waits more than nothing and at most 30 seconds, whatever
// retry the server asked for and however many tries came before (#151).
func TestBackoffBoundsExtremeRetries(t *testing.T) {
	for _, retry := range []time.Duration{0, -1, math.MinInt64, time.Millisecond, 29 * time.Second,
		pocket.MaxRetry, math.MaxInt64 / 2, math.MaxInt64} {
		for n := -1; n <= 64; n++ {
			if w := backoff(n, retry); w <= 0 || w > maxBackoff {
				t.Fatalf("backoff(%d, %v) = %v, want within (0, %v]", n, retry, w, maxBackoff)
			}
		}
	}
}

// A stream that keeps dropping with the longest retry a server can name
// schedules each reconnect within 30 seconds.
func TestBackoffReconnectsAfterAHugeRetry(t *testing.T) {
	var waits []time.Duration
	opts := testOptions(t)
	opts.After = func(d time.Duration, _ func()) { waits = append(waits, d) }
	a, _ := startBare(t, opts, nil, func(*App, *core.Scope) core.Node { return nil })
	ctx := context.Background()
	for range 10 {
		a.streamEnded(ctx, pocket.MaxRetry, errors.New("the connection closed"))
	}
	if len(waits) != 10 {
		t.Fatalf("scheduled %d reconnects, want 10", len(waits))
	}
	for i, w := range waits {
		if w <= 0 || w > maxBackoff {
			t.Fatalf("reconnect %d waits %v", i+1, w)
		}
	}
}
