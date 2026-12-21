package vt10x

import (
	"strings"
	"testing"
	"time"
)

// Hostile escape sequences found by fuzzing the emulator the way Norma's PTY
// tools drive it (an 80x24 terminal fed raw program output, then read back).
// Before the ARTEX patch the first group panicked and the second ran for
// seconds to centuries while holding the terminal lock.
var hostileInputs = []struct {
	name, in string
}{
	{"ICH negative", "x\x1b[-1@y"},
	{"DCH negative", "x\x1b[-1Py"},
	{"ICH negative at right edge", "\x1b[80G\x1b[-5@"},
	{"DCH negative at right edge", "\x1b[80G\x1b[-5P"},
	{"ECH negative", "\x1b[-9X"},
	{"IL/DL negative", "\x1b[-3L\x1b[-3M"},
	{"SU/SD negative", "\x1b[-3S\x1b[-3T"},
	{"cursor moves negative", "\x1b[-1;-1H\x1b[-5A\x1b[-5B\x1b[-5C\x1b[-5D\x1b[-5E\x1b[-5F\x1b[-5G\x1b[-5d"},
	{"scroll region negative", "\x1b[-5;-1r\x1b[5S\n\n\n"},
	{"fuzz crasher (run 3)", "\x1b[-1@"},
	{"CHT max int64", "\x1b[9223372036854775807I"},
	{"CBT max int64", "\x1b[80G\x1b[9223372036854775807Z"},
	{"CHT max int32", "\x1b[2147483647I\x1b[2147483647Z"},
	{"fuzz crasher (run 4): digits split by NULs", "\x1b[9999\x00\x809\x00999\x0099Z999\x10\x00T"},
	{"huge counts everywhere", "\x1b[4294967295L\x1b[4294967295M\x1b[4294967295@\x1b[4294967295P\x1b[4294967295X\x1b[2147483647S\x1b[2147483647T"},
}

func TestHostileSequencesDoNotPanicOrHang(t *testing.T) {
	for _, c := range hostileInputs {
		t.Run(c.name, func(t *testing.T) {
			done := make(chan interface{}, 1)
			go func() {
				defer func() { done <- recover() }()
				term := New(WithSize(80, 24))
				_, _ = term.Write([]byte(c.in))
				cols, rows := term.Size()
				for y := 0; y < rows; y++ {
					for x := 0; x < cols; x++ {
						_ = term.Cell(x, y)
					}
				}
				_ = term.Cursor()
				_ = term.String()
			}()
			select {
			case p := <-done:
				if p != nil {
					t.Fatalf("panic: %v", p)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("write did not return within 5s")
			}
		})
	}
}

func TestClampedCountsKeepTerminalSemantics(t *testing.T) {
	term := New(WithSize(10, 2))
	// ICH with a huge count blanks the rest of the line from the cursor.
	_, _ = term.Write([]byte("abcdefghij\x1b[1;3H\x1b[99999@"))
	if got := strings.TrimRight(lineText(term, 0), " "); got != "ab" {
		t.Fatalf("after ICH 99999: %q, want %q", got, "ab")
	}
	// ICH 0 inserts one blank, as ICH 1.
	_, _ = term.Write([]byte("\x1b[2;1Habc\x1b[2;1H\x1b[0@"))
	if got := lineText(term, 1); !strings.HasPrefix(got, " abc") {
		t.Fatalf("after ICH 0: %q, want a single inserted blank", got)
	}
	// CHT with a huge count stops at the last column.
	_, _ = term.Write([]byte("\x1b[1;1H\x1b[9223372036854775807I"))
	if x := term.Cursor().X; x != 9 {
		t.Fatalf("cursor X after CHT max = %d, want 9", x)
	}
	// CBT with a huge count stops at column 0.
	_, _ = term.Write([]byte("\x1b[9223372036854775807Z"))
	if x := term.Cursor().X; x != 0 {
		t.Fatalf("cursor X after CBT max = %d, want 0", x)
	}
}

func lineText(term Terminal, y int) string {
	cols, _ := term.Size()
	var b strings.Builder
	for x := 0; x < cols; x++ {
		ch := term.Cell(x, y).Char
		if ch == 0 {
			ch = ' '
		}
		b.WriteRune(ch)
	}
	return b.String()
}

// FuzzWrite mirrors Norma's use: feed arbitrary bytes, then read the screen.
// Every input must return promptly without panicking.
func FuzzWrite(f *testing.F) {
	for _, c := range hostileInputs {
		f.Add([]byte(c.in))
	}
	for _, s := range []string{
		"\x1b[99999999999999999999A", "\x1b[1;2147483647r", "\x1b[0;0r\x1bM\x1bD",
		"\x1b[?1049h\x1b[?1049l", "\x1b[38;5;99999999m\x1b[48;2;999;999;999m",
		"\x1b]0;AAAA\x07", "\x1b]4;99999999;rgb:ff/ff/ff\x07", "\x1bPq#0;2;0;0;0\x1b\\",
		"\x1b[3g\x1bH\t\t\t", "\x1b#8\x1b(0lqk\x1b(B", "\xe2\x82\xac\xf0\x9f\x98\x80\xff\xfe",
		"\x1b[?6h\x1b[2147483647;2147483647H", "\x1b[24;1H\n\n\n\x1b[1;24r\x1b[2147483647B",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		term := New(WithSize(80, 24))
		start := time.Now()
		_, _ = term.Write(data)
		cols, rows := term.Size()
		for y := 0; y < rows; y++ {
			for x := 0; x < cols; x++ {
				_ = term.Cell(x, y)
			}
		}
		_ = term.Cursor()
		_ = term.String()
		if d := time.Since(start); d > 2*time.Second {
			t.Fatalf("%d-byte input took %v", len(data), d)
		}
	})
}
