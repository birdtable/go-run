package redact

import (
	"bytes"
	"encoding/base64"
	"errors"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

// stream writes each part through a new Writer on s, closes it, and is what came out.
func stream(t *testing.T, s *Set, parts ...string) string {
	t.Helper()
	var out bytes.Buffer
	w := NewWriter(&out, s)
	for _, p := range parts {
		if n, err := w.Write([]byte(p)); n != len(p) || err != nil {
			t.Fatalf("Write: %d, %v", n, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// A value split across two writes at every byte boundary, as written, with spaces and with invisible runes, is
// caught, and the text around it comes out whole.
//
// What it costs when this fails: a secret a program writes in two pieces reaches the log in the clear.
func TestAValueSplitAcrossWritesAtEveryBoundaryIsCaught(t *testing.T) {
	t.Parallel()
	s := set(t, planted)
	for _, form := range []string{planted, interleave(planted, " "), interleave(planted, "\u200b"), interleave(planted, "\n\u2060")} {
		text := "before " + form + " after"
		for i := 1; i < len(text); i++ {
			if got := stream(t, s, text[:i], text[i:]); got != "before "+Mark+" after" {
				t.Errorf("split at %d of %q: %q", i, text, got)
			}
		}
	}
}

// Text that cannot start a value is written at once, and the start of one is held until it is decided.
//
// What it costs when this fails: a reader of a live log waits for lines that are already safe, or sees half a secret.
func TestWriteHoldsOnlyWhatCouldStartAValue(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	w := NewWriter(&out, set(t, planted))
	if _, err := w.Write([]byte("line one\nnext Qv7-tr")); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "line one\nnext " {
		t.Errorf("written before the value is decided: %q", got)
	}
	if err := w.Flush(); err != nil || out.String() != "line one\nnext " {
		t.Errorf("Flush released the hold: %q, %v", out.String(), err)
	}
	if _, err := w.Write([]byte("0ut.k3y!\n")); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "line one\nnext "+Mark+"!\n" {
		t.Errorf("%q", got)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("x")); !errors.Is(err, ErrClosed) {
		t.Errorf("a Write after Close is %v", err)
	}
	if err := w.Close(); !errors.Is(err, ErrClosed) {
		t.Errorf("a second Close is %v", err)
	}
}

// Close writes the held end scrubbed: a whole value as the mark, a start of 4 bytes or more as the mark, and a start
// of 1 to 3 bytes as it is.
//
// What it costs when this fails: a stream cut off mid-secret ends the log with most of the secret.
func TestCloseMarksAHeldStartOfFourBytesOrMore(t *testing.T) {
	t.Parallel()
	s := set(t, planted)
	for in, want := range map[string]string{
		"end " + planted:      "end " + Mark,
		"end Qv7-tr0ut.k3":    "end " + Mark,
		"end Qv7-":            "end " + Mark,
		"end Q v\u200b7 -":    "end " + Mark,
		"end Qv7":             "end Qv7",
		"end Q":               "end Q",
		"no value at the end": "no value at the end",
	} {
		if got := stream(t, s, in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// A held start followed by more than HoldCap of whitespace is written as the mark, so the hold never grows past it.
//
// What it costs when this fails: a stream of blank space after a letter grows the writer's memory without end.
func TestTheHoldIsCapped(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	w := NewWriter(&out, set(t, planted))
	if _, err := w.Write([]byte("go Qv7")); err != nil {
		t.Fatal(err)
	}
	for range HoldCap/1024 + 1 {
		if _, err := w.Write(bytes.Repeat([]byte(" "), 1024)); err != nil {
			t.Fatal(err)
		}
	}
	if len(w.held) > HoldCap || strings.TrimRight(out.String(), " ") != "go "+Mark {
		t.Errorf("held %d, wrote %q", len(w.held), out.String())
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

// A rune split across writes is held whole, so an invisible rune cut in two still comes out of the view.
//
// What it costs when this fails: a zero-width space split by a write boundary hides the secret around it.
func TestARuneSplitAcrossWritesIsHeldWhole(t *testing.T) {
	t.Parallel()
	text := "a " + interleave(planted, "\u200b") + " b"
	cut := strings.Index(text, "\u200b") + 1
	if got := stream(t, set(t, planted), text[:cut], text[cut:]); got != "a "+Mark+" b" {
		t.Errorf("%q", got)
	}
}

// leakedOnPurpose is the count of Writers TestAWriterNeverClosedIsCounted drops, which TestMain allows for.
var leakedOnPurpose atomic.Int64 //nolint:gochecknoglobals // read by TestMain after every test

// A Writer the program drops without Close is counted by Unclosed once it is collected, and its held end is never
// written.
//
// What it costs when this fails: a program that forgets Close loses the end of its log with no sign of why.
func TestAWriterNeverClosedIsCounted(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	before := Unclosed()
	func() {
		w := NewWriter(&out, set(t, planted))
		_, _ = w.Write([]byte("x Qv7-tr"))
	}()
	leakedOnPurpose.Add(1)
	for i := 0; i < 100 && Unclosed() == before; i++ {
		runtime.GC()
		runtime.Gosched()
	}
	if Unclosed() == before || out.String() != "x " {
		t.Errorf("Unclosed %d after %d, wrote %q", Unclosed(), before, out.String())
	}
}

// The longest value Add takes is caught across two writes at every boundary near its edges and its middle, as
// written, twice in a row and as base64; a value one byte longer is refused with ErrTooLong and takes no room.
//
// What it costs when this fails: a long value, a key file or a certificate, passes a Writer in part.
func TestTheLongestValueIsCaughtAcrossWritesAndALongerOneIsRefused(t *testing.T) {
	t.Parallel()
	longest := base64.StdEncoding.DecodedLen(MaxLen)
	v := noise(longest + 1)
	s := NewSet(1)
	if err := s.Add(v); !errors.Is(err, ErrTooLong) || strings.Contains(err.Error(), v[:8]) {
		t.Fatalf("Add of a value of %d bytes is %v, want ErrTooLong", len(v), err)
	}
	v = v[:longest]
	if err := s.Add(v); err != nil {
		t.Fatalf("Add of a value of %d bytes after a refused Add: %v", len(v), err)
	}
	b64 := base64.StdEncoding.EncodeToString([]byte(v))
	for name, c := range map[string]struct{ text, want string }{
		"as written": {"x " + v + " y", "x " + Mark + " y"},
		"twice":      {"x " + v + " " + v + " y", "x " + Mark + " " + Mark + " y"},
		"base64":     {"x " + b64 + " y", "x " + Mark + " y"},
	} {
		for _, cut := range cuts(len(c.text)) {
			if got := stream(t, s, c.text[:cut], c.text[cut:]); got != c.want {
				t.Errorf("%s split at %d of %d: %d bytes out, starting %.40q", name, cut, len(c.text), len(got), got)
			}
		}
	}
}

// cuts is every boundary within 24 bytes of the start, the middle and the end of a text of n bytes, and every
// 2003rd.
func cuts(n int) []int {
	var out []int
	for i := 0; i <= n; i++ {
		if i < 24 || n-i < 24 || (i > n/2-24 && i < n/2+24) || i%2003 == 0 {
			out = append(out, i)
		}
	}
	return out
}

// noise is n bytes of letters and digits no ordinary text holds and no shorter run of them repeats.
func noise(n int) string {
	const alphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, n)
	x := uint64(0x9e3779b97f4a7c15)
	for i := range b {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
		b[i] = alphabet[x%uint64(len(alphabet))]
	}
	return string(b)
}
