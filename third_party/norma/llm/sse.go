package llm

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Default SSE size limits (ARTEX patch N10). A model response arrives as many
// small events, so these leave ample headroom while stopping a malicious or
// broken endpoint (or a man in the middle) from growing one line or one event
// until the process runs out of memory.
const (
	DefaultMaxSSELineBytes  = 8 << 20
	DefaultMaxSSEEventBytes = 16 << 20
)

// ErrSSETooLarge reports an SSE line or event over the configured limit.
var ErrSSETooLarge = errors.New("llm: server-sent event too large")

// sseScanner reads Server-Sent Events from a response body, yielding the
// (event, data) pair of each message. Anthropic uses named events; OpenAI uses
// bare data lines. Both are handled.
type sseScanner struct {
	r        *bufio.Reader
	maxLine  int
	maxEvent int
}

func newSSEScanner(body io.Reader) *sseScanner {
	return newSSEScannerLimits(body, 0, 0)
}

// newSSEScannerFor applies cfg's SSE limits (ARTEX patch N10).
func newSSEScannerFor(cfg Config, body io.Reader) *sseScanner {
	return newSSEScannerLimits(body, cfg.MaxSSELineBytes, cfg.MaxSSEEventBytes)
}

// newSSEScannerLimits builds a scanner; a limit <= 0 means its default.
func newSSEScannerLimits(body io.Reader, maxLine, maxEvent int) *sseScanner {
	if maxLine <= 0 {
		maxLine = DefaultMaxSSELineBytes
	}
	if maxEvent <= 0 {
		maxEvent = DefaultMaxSSEEventBytes
	}
	return &sseScanner{r: bufio.NewReaderSize(body, 64*1024), maxLine: maxLine, maxEvent: maxEvent}
}

// readLine reads one line, newline included, like bufio.Reader.ReadString, but
// fails with ErrSSETooLarge once the line passes maxLine bytes instead of
// buffering it whole.
func (s *sseScanner) readLine() (string, error) {
	var line []byte
	for {
		frag, err := s.r.ReadSlice('\n')
		if len(line)+len(frag) > s.maxLine {
			return "", fmt.Errorf("%w: a line is longer than %d bytes", ErrSSETooLarge, s.maxLine)
		}
		line = append(line, frag...)
		if err == bufio.ErrBufferFull {
			continue
		}
		return string(line), err
	}
}

// next returns the next event's (type, data). event is "" for bare-data streams.
// Returns io.EOF at end of stream.
func (s *sseScanner) next() (event, data string, err error) {
	var buf bytes.Buffer
	for {
		line, rerr := s.readLine()
		if rerr != nil {
			if rerr == io.EOF && (buf.Len() > 0 || event != "") {
				return event, strings.TrimRight(buf.String(), "\n"), nil
			}
			return "", "", rerr
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if buf.Len() > 0 || event != "" {
				return event, strings.TrimRight(buf.String(), "\n"), nil
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(line[len("event:"):])
		case strings.HasPrefix(line, "data:"):
			d := line[len("data:"):]
			d = strings.TrimPrefix(d, " ")
			if buf.Len()+len(d)+1 > s.maxEvent {
				return "", "", fmt.Errorf("%w: an event is longer than %d bytes", ErrSSETooLarge, s.maxEvent)
			}
			buf.WriteString(d)
			buf.WriteByte('\n')
		default:
			// comment / unknown field — ignore
		}
	}
}
