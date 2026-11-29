package redact

import (
	"bytes"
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
