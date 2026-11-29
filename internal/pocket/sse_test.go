package pocket

import (
	"io"
	"strings"
	"testing"
	"time"
)

func TestSSEReaderReadsEvents(t *testing.T) {
	src := "retry: 1500\n\n: comment\nevent: hello\ndata: {\"a\":1}\n\ndata: line1\ndata: line2\nid: 7\n\n"
	r := newSSEReader(strings.NewReader(src))
	ev, err := r.Next()
	if err != nil || ev.Name != "hello" || string(ev.Data) != `{"a":1}` {
		t.Fatalf("first = %+v, %v", ev, err)
	}
	ev, err = r.Next()
	if err != nil || ev.Name != "message" || string(ev.Data) != "line1\nline2" || ev.ID != "7" {
		t.Fatalf("second = %+v, %v", ev, err)
	}
	if r.retry != 1500*time.Millisecond {
		t.Fatalf("retry = %v", r.retry)
	}
	if _, err := r.Next(); err != io.EOF {
		t.Fatalf("end = %v", err)
	}
}

// A retry field too large for a time.Duration is capped, and one that is
// not plain digits is ignored (#151).
func TestSSEReaderBoundsRetry(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  time.Duration
	}{
		{"2000", 2 * time.Second},
		{"0", 0},
		{"3600001", MaxRetry},
		{"9223372036854775807", MaxRetry},
		{"99999999999999999999999", MaxRetry},
		{"-5", 0},
		{"+5", 0},
		{"1.5", 0},
		{"", 0},
	} {
		r := newSSEReader(strings.NewReader("retry: " + tc.value + "\ndata: x\n\n"))
		if _, err := r.Next(); err != nil {
			t.Fatalf("retry %q: %v", tc.value, err)
		}
		if r.retry != tc.want {
			t.Errorf("retry %q = %v, want %v", tc.value, r.retry, tc.want)
		}
	}
}
