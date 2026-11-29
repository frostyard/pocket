package pocket

import (
	"bufio"
	"io"
	"strconv"
	"strings"
	"time"
)

// Event is one server-sent event.
type Event struct {
	Name string
	Data []byte
	ID   string
}

// sseReader reads text/event-stream framing.
type sseReader struct {
	r     *bufio.Reader
	retry time.Duration
}

func newSSEReader(r io.Reader) *sseReader {
	return &sseReader{r: bufio.NewReaderSize(r, 64<<10)}
}

// Next returns the next event, skipping comments and empty events.
func (s *sseReader) Next() (Event, error) {
	var ev Event
	var data strings.Builder
	hasData := false
	for {
		line, err := s.r.ReadString('\n')
		if err != nil {
			return Event{}, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if !hasData {
				ev = Event{}
				continue
			}
			ev.Data = []byte(data.String())
			if ev.Name == "" {
				ev.Name = "message"
			}
			return ev, nil
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			ev.Name = value
		case "data":
			if hasData {
				data.WriteByte('\n')
			}
			data.WriteString(value)
			hasData = true
		case "id":
			ev.ID = value
		case "retry":
			if d, ok := parseRetry(value); ok {
				s.retry = d
			}
		}
	}
}

// MaxRetry bounds the reconnection time a server's retry field can ask for:
// longer than the client's own longest wait, and never long enough to
// overflow a time.Duration (#151).
const MaxRetry = time.Hour

// parseRetry reads a retry field: ASCII digits only, as the event stream
// format says, in milliseconds, capped at MaxRetry. Anything else is
// ignored.
func parseRetry(value string) (time.Duration, bool) {
	if value == "" {
		return 0, false
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	ms, err := strconv.ParseInt(value, 10, 64)
	if err != nil || ms > MaxRetry.Milliseconds() {
		return MaxRetry, true // digits too many for an int64 are a long wait too
	}
	return time.Duration(ms) * time.Millisecond, true
}
