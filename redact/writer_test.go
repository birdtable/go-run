package redact

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"unicode"
	"unicode/utf8"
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

// cuts is every boundary within 4 bytes of the start, the middle and the end of a text of n bytes.
func cuts(n int) []int {
	var out []int
	for i := 0; i <= n; i++ {
		if i < 4 || n-i < 4 || (i > n/2-4 && i < n/2+4) {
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

// The widest a fold can make a rune, taken from the same case orbits widestCopy reads, is 3 bytes for 1 of view,
// U+212A KELVIN SIGN folding as k, as MaxLen's doc says. A table that adds a wider copy fails here.
//
// What it costs when this fails: MaxLen's words, and the room it keeps in the hold, are wrong for some letter.
func TestTheWidestFoldIsTheOneMaxLenNames(t *testing.T) {
	t.Parallel()
	num, den, at := 1, 1, rune(0)
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if f := fold(r); f != r && num*utf8.RuneLen(f) < utf8.RuneLen(r)*den {
			num, den, at = utf8.RuneLen(r), utf8.RuneLen(f), r
		}
	}
	if num != 3 || den != 1 || at != 'K' {
		t.Errorf("the widest fold is %U, %d bytes to %d; MaxLen's doc names U+212A, 3 bytes to 1", at, num, den)
	}
	if got := widestCopy('k'); got != 3 {
		t.Errorf("widestCopy('k') is %d, want 3", got)
	}
	for _, r := range []rune{'i', 'I', 'İ', 'ı'} {
		if got := widestCopy(r); got != 2 || fold(r) != 'I' {
			t.Errorf("%U: widestCopy is %d and fold %U, want 2 and I: U+0130 and U+0131 are in the orbit of i", r, got, fold(r))
		}
	}
}

// widestValue is a value of runs of k and s, the letters with the widest case copies, repeated four times, so its
// form overlaps itself in a stream; padded with a, so its widest spelling is exactly MaxLen.
func widestValue() string {
	var period []byte
	w := 0
	for _, b := range []byte(noise(MaxLen)) {
		c := "ks"[b%2]
		if w+widestCopy(rune(c)) > MaxLen/4 {
			break
		}
		period = append(period, c)
		w += widestCopy(rune(c))
	}
	return strings.Repeat(string(period)+strings.Repeat("a", MaxLen/4-w), 4)
}

// The longest value Add takes, spelled with Kelvin signs for its k, long s for its s, both, and as plain ASCII, is
// caught across two writes at every boundary near each repeat of it and near the end, where the hold of four
// overlapping matches is at its most; a value one byte wider is refused with ErrTooLong.
//
// What it costs when this fails: a value spelled in wide case copies runs past the hold and shows its tail.
func TestTheWidestSpellingOfTheLongestValueIsCaughtAcrossWrites(t *testing.T) {
	t.Parallel()
	v := widestValue()
	if widest(v) != MaxLen {
		t.Fatalf("the value's widest spelling is %d bytes, want %d", widest(v), MaxLen)
	}
	s := NewSet(1)
	if err := s.Add(v + "a"); !errors.Is(err, ErrTooLong) || strings.Contains(err.Error(), v[:8]) {
		t.Fatalf("Add of a value %d bytes wide is %v, want ErrTooLong", widest(v+"a"), err)
	}
	if err := s.Add(v); err != nil {
		t.Fatalf("Add of a value %d bytes wide: %v", widest(v), err)
	}
	period := len(v) / 4
	text := v + v[:3*period] // the value seven times over: four overlapping matches, one mark
	for name, r := range map[string]*strings.Replacer{
		"Kelvin":      strings.NewReplacer("k", "K"),
		"long s":      strings.NewReplacer("s", "ſ"),
		"both":        strings.NewReplacer("k", "K", "s", "ſ"),
		"plain ASCII": strings.NewReplacer(),
	} {
		spelled := "x " + r.Replace(text) + " y"
		// the text's start, the first match's end, and the text's end, where the hold is at its most for four
		// overlapping matches
		edges := []int{2, 2 + len(r.Replace(v)), len(spelled) - 2}
		var cuts []int
		for i := 0; i <= len(spelled); i++ {
			if slices.ContainsFunc(edges, func(e int) bool { return e-4 <= i && i < e+4 }) {
				cuts = append(cuts, i)
			}
		}
		for _, cut := range cuts {
			if got := stream(t, s, spelled[:cut], spelled[cut:]); got != "x "+Mark+" y" {
				t.Errorf("%s split at %d of %d: %d bytes out, starting %.40q", name, cut, len(spelled), len(got), got)
			}
		}
	}
}

// chunks is text cut every n bytes.
func chunks(text string, n int) []string {
	var parts []string
	for len(text) > n {
		parts, text = append(parts, text[:n]), text[n:]
	}
	return append(parts, text)
}

// A value that is a repeat of a shorter string, written over and over past HoldCap, plain and at its widest
// spelling, in small writes and split in two at a table of offsets, comes out as one mark with none of its letters,
// and the Writer never holds more than one value's width.
//
// What it costs when this fails: a periodic or low-entropy secret written in a loop runs the hold past its cap and
// shows the end of its last copy.
func TestAChainOfOverlappingCopiesNeverPassesTheHold(t *testing.T) {
	t.Parallel()
	v := widestValue()
	s := NewSet(1)
	if err := s.Add(v); err != nil {
		t.Fatal(err)
	}
	period := v[:len(v)/4]
	for name, r := range map[string]*strings.Replacer{
		"both":        strings.NewReplacer("k", "K", "s", "ſ"),
		"plain ASCII": strings.NewReplacer(),
	} {
		p := r.Replace(period)
		n := HoldCap/len(p) + 4 // past the cap
		spelled := "x " + strings.Repeat(p, n) + " y"
		splits := map[string][]string{}
		for _, size := range []int{1000, len(p) - 1, len(p) + 1} {
			splits[fmt.Sprintf("writes of %d", size)] = chunks(spelled, size)
		}
		for _, at := range []int{HoldCap, HoldCap + 1, len(spelled) - 3*len(p), len(spelled) - len(p) - 1, len(spelled) - 6} {
			splits[fmt.Sprintf("split at %d", at)] = []string{spelled[:at], spelled[at:]}
		}
		for how, parts := range splits {
			var out bytes.Buffer
			w := NewWriter(&out, s)
			most := 0
			for _, part := range parts {
				if _, err := w.Write([]byte(part)); err != nil {
					t.Fatal(err)
				}
				most = max(most, len(w.held))
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			if got := out.String(); got != "x "+Mark+" y" {
				t.Errorf("%s, %d periods, %s: %d bytes out, ending %q", name, n, how, len(got), got[max(0, len(got)-40):])
			}
			if most > MaxLen+utf8.UTFMax {
				t.Errorf("%s, %s: the hold reached %d bytes, past one value's widest %d", name, how, most, MaxLen)
			}
		}
	}
}

// Close writes no part of a match whose Mark is already written: with two values whose ends overlap, the first
// value's match runs into the hold, its Mark is written, and its held tail, the start of the second value, is
// masked. Close leaves that tail out.
//
// What it costs when this fails: the 1 to 3 bytes of a value's end held at Close are written in clear after its Mark.
func TestCloseWritesNoHeldPartOfAMatchAlreadyMarked(t *testing.T) {
	t.Parallel()
	for _, second := range []string{"ijKLMNOPQR", "hijKLMNOPQ", "jKLMNOPQRS"} {
		var out bytes.Buffer
		w := NewWriter(&out, set(t, "abcdefghij", second))
		if _, err := w.Write([]byte("xx abcdefghij")); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if got := out.String(); got != "xx "+Mark {
			t.Errorf("with %q: %q, want %q", second, got, "xx "+Mark)
		}
	}
}

// Copies of a value that is not a repeat of a shorter string, side by side, apart and in small writes, come out as
// a scrub of the whole text does.
//
// What it costs when this fails: the chain's fix changes how ordinary repeated values are marked.
func TestCopiesOfAValueThatDoesNotRepeatComeOutAsAScrub(t *testing.T) {
	t.Parallel()
	s := set(t, planted)
	for _, text := range []string{
		"a " + strings.Repeat(planted+" ", 50) + "b",
		"a " + strings.Repeat(planted, 50) + " b",
		"a " + strings.Repeat(planted+"\u200b", 50) + " b",
	} {
		for _, size := range []int{1, 3, 7, len(planted), 100} {
			if got, want := stream(t, s, chunks(text, size)...), s.String(text); got != want {
				t.Errorf("writes of %d: %q, want %q", size, got, want)
			}
		}
	}
}
