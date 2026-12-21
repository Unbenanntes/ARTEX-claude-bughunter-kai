package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// endless yields prefix and then the byte b forever, counting what was read.
type endless struct {
	prefix string
	b      byte
	n      int64
}

func (e *endless) Read(p []byte) (int, error) {
	if e.prefix != "" {
		k := copy(p, e.prefix)
		e.prefix = e.prefix[k:]
		e.n += int64(k)
		return k, nil
	}
	for i := range p {
		p[i] = e.b
	}
	e.n += int64(len(p))
	return len(p), nil
}

// N10: one data line that never ends grew the heap 1:1 until the process was
// OOM-killed. It now fails once the line passes the limit.
func TestSSELineLimit(t *testing.T) {
	r := &endless{prefix: "event: content_block_delta\ndata: ", b: 'A'}
	s := newSSEScannerLimits(r, 1<<20, 0)
	_, _, err := s.next()
	if !errors.Is(err, ErrSSETooLarge) {
		t.Fatalf("err = %v, want ErrSSETooLarge", err)
	}
	if r.n > 2<<20 {
		t.Fatalf("read %d bytes before failing, want about the 1 MiB limit", r.n)
	}
}

// Many lines of one event: each line is small, the event is not.
func TestSSEEventLimit(t *testing.T) {
	var b strings.Builder
	b.WriteString("event: x\n")
	for range 300 {
		b.WriteString("data: " + strings.Repeat("B", 1000) + "\n")
	}
	b.WriteString("\n")
	s := newSSEScannerLimits(strings.NewReader(b.String()), 0, 100<<10)
	if _, _, err := s.next(); !errors.Is(err, ErrSSETooLarge) {
		t.Fatalf("err = %v, want ErrSSETooLarge", err)
	}
}

func TestSSEWithinLimitsUnchanged(t *testing.T) {
	long := strings.Repeat("C", 200<<10) // longer than the 64 KiB read buffer
	in := "event: a\ndata: one\ndata: two\n\n: comment\ndata: " + long + "\r\n\ndata: tail\n"
	s := newSSEScanner(strings.NewReader(in))
	for _, want := range [][2]string{{"a", "one\ntwo"}, {"", long}, {"", "tail"}} {
		ev, data, err := s.next()
		if err != nil || ev != want[0] || data != want[1] {
			t.Fatalf("got (%q, %d bytes, %v), want (%q, %d bytes)", ev, len(data), err, want[0], len(want[1]))
		}
	}
	if _, _, err := s.next(); err != io.EOF {
		t.Fatalf("end: %v, want EOF", err)
	}
}

// End to end through the Anthropic provider with a configured limit.
func TestProviderStreamFailsOnOversizedLine(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"role\":\"assistant\",\"content\":[],\"usage\":{}}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\ndata: ")
		chunk := strings.Repeat("A", 64<<10)
		for i := 0; i < 1024; i++ { // up to 64 MiB, no newline
			if _, err := io.WriteString(w, chunk); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	p, err := NewProvider(Config{Format: FormatAnthropic, BaseURL: srv.URL, APIKey: "k", Model: "m", MaxSSELineBytes: 1 << 20, MaxRetries: -1})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var got error
	for _, err := range p.Stream(ctx, CompletionRequest{Messages: []Message{UserText("hi")}, MaxTokens: 10}) {
		if err != nil {
			got = err
			break
		}
	}
	if !errors.Is(got, ErrSSETooLarge) {
		t.Fatalf("stream error = %v, want ErrSSETooLarge", got)
	}
}
