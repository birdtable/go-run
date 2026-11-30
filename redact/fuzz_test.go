package redact

import (
	"bytes"
	"encoding/base64"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// render is value in the shape how names: as written, in one of the base64 encodings inside a longer run, or with
// invisible runes or whitespace between its characters.
func render(value string, how uint8) string {
	encs := []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding}
	switch how % 7 {
	case 6:
		return strings.ToUpper(value)
	case 1, 2, 3:
		k := int(how/6) % 3
		blob := append(bytes.Repeat([]byte{0xc3}, k), value...)
		return encs[int(how/18)%4].EncodeToString(append(blob, 0x3c))
	case 4:
		return interleave(value, "\u200b\u202e")
	case 5:
		return interleave(value, " \n\t")
	}
	return value
}

// survives is whether out holds a form of a registered value that shows a byte of the value. A form in out is one
// the matcher finds in any view, or the value or its padded standard encoding as they are. Such a form is no leak
// when it is made only of Mark's bytes and text that was never a value's: out is text with parts of it each written
// as Mark, and it is read against text every way it can be. A byte of text kept in out shows the value when it lies
// inside a match in text and is in the value's view: whitespace, controls and invisible runes are not, and a Writer
// writes those that open a value before it can know a value starts there. One reading that keeps such a byte is enough, and out that cannot be read as text with
// parts marked counts as a leak too. A reading's Mark stands for at least one byte and never ends inside a match,
// as a Writer's never does: it marks a match whole. So a value byte shown is missed only where the bytes after a
// Mark equal the text after the match it covers.
func survives(s *Set, value string, text, out []byte) bool {
	if len(s.load().spans(out)) == 0 &&
		!bytes.Contains(out, []byte(value)) &&
		!bytes.Contains(out, []byte(base64.StdEncoding.EncodeToString([]byte(value)))) {
		return false
	}
	inside := make([]bool, len(text))
	spans := s.load().spans(text)
	for _, f := range [][]byte{[]byte(value), []byte(base64.StdEncoding.EncodeToString([]byte(value)))} {
		for i := 0; i+len(f) <= len(text); i++ {
			if bytes.Equal(text[i:i+len(f)], f) {
				spans = append(spans, span{i, i + len(f)})
			}
		}
	}
	for _, sp := range spans {
		for i := sp.start; i < sp.end; i++ {
			inside[i] = true
		}
	}
	shown := slices.Clone(inside)
	var buf [utf8.UTFMax]byte
	for i := 0; i < len(text); {
		n, v, _ := next(text[i:], squashedView, false, &buf)
		if len(v) == 0 {
			clear(shown[i : i+n])
		}
		i += n
	}
	return !readsAsMarked(text, out, inside, shown, false) || readsAsMarked(text, out, inside, shown, true)
}

// readsAsMarked is whether out is text with some of its parts each written as Mark, none ending inside a match, read
// so that, when leak is true, at least one shown byte is kept.
func readsAsMarked(text, out []byte, inside, shown []bool, leak bool) bool {
	n, m := len(text), len(out)
	// at[k][j][i]: text[:i] reads as out[:j], with a kept byte inside a value when k is 1
	at := [2][][]bool{make([][]bool, m+1), make([][]bool, m+1)}
	for k := range at {
		for j := range at[k] {
			at[k][j] = make([]bool, n+1)
		}
	}
	at[0][0][0] = true
	for j := 0; j <= m; j++ {
		for k := range 2 {
			from := -1 // a Mark ending at out[j] may stand for text from here on
			if j >= len(Mark) && bytes.Equal(out[j-len(Mark):j], []byte(Mark)) {
				for i := 0; i <= n && from < 0; i++ {
					if at[k][j-len(Mark)][i] {
						from = i
					}
				}
			}
			for i := 0; i <= n; i++ {
				if from >= 0 && i > from && (i == 0 || i == n || !inside[i-1] || !inside[i]) {
					at[k][j][i] = true
				}
				if !at[k][j][i] || i == n || j == m || text[i] != out[j] {
					continue
				}
				kk := k
				if shown[i] {
					kk = 1
				}
				at[kk][j+1][i+1] = true
			}
		}
	}
	if leak {
		return at[1][m][n]
	}
	return at[0][m][n] || at[1][m][n]
}

// No registered value survives a scrub in any form, whole or through a Writer split at any points, and the output
// is never longer than the input. The seeds run as tests in every go test; a fuzz run is on demand
// (go test -fuzz FuzzScrub ./redact).
//
// What it costs when this fails: some shape of text carries a secret through the scrub, or a scrubbed log line
// grows past the limit runlog checked before the scrub.
func FuzzScrub(f *testing.F) {
	f.Add(planted, []byte("before "), []byte(" after"), uint8(0), []byte{3, 9})
	f.Add("abababab", []byte("ab"), []byte("ab"), uint8(0), []byte{1})
	f.Add("correct horse battery", []byte("pw="), []byte{}, uint8(5), []byte{4, 4, 4})
	f.Add(planted, []byte("Authorization: Basic "), []byte("=="), uint8(13), []byte{2, 7})
	f.Add(planted, []byte{0xe2, 0x80}, []byte{0x8b}, uint8(4), []byte{1, 1})
	// A value holding Mark's byte: "0" + "*0000000" with invisibles between its characters + "0000000" scrubs to
	// "0***0000000", where Mark's last "*" and the text after the value spell the value again. Every byte of the value
	// is marked, so it is no leak, and Add keeps such values: refusing one would leave it unmasked entirely.
	f.Add("*0000000", []byte("0"), []byte("0000000"), uint8('m'), []byte("0"))
	// "0" + "00000100" + "000000" through a Writer is "0***0***": no form of the value is in it, though a reading of
	// it against the text could keep a "0" from inside the value. Only a form in the output is checked for a leak.
	f.Add("00000100", []byte("0"), []byte("000000"), uint8(0), []byte("0"))
	f.Add("******00", []byte("****"), []byte("00"), uint8('X'), []byte("0"))
	f.Add(planted, []byte("\x1b(B"), []byte("\x1bPx\x1b\\"), uint8(13), []byte{2, 7})
	f.Add(planted, []byte("\x1b_a\x07"), []byte("\x1b#8"), uint8(4), []byte{1, 1})
	// "0000000" + "0000000*" + "00000000" through a Writer is "0000000***0***": the "0" is the text after the value,
	// and Close marks the rest of it, a start of the value. A Mark ending inside the value would read that "0" as
	// the value's, so no reading's Mark ends inside a match.
	f.Add("0000000*", []byte("0000000"), []byte("00000000"), uint8('M'), []byte("0"))
	// " *0000000" with invisibles between its characters, after "0" and split at 48 bytes, through a Writer is
	// "0 \u200b\u202e***0000000": the space and invisibles that open the value go out before any of its view does,
	// so a Writer cannot know a value starts there. They are no byte of its view, and no leak.
	f.Add(" *0000000", []byte("0"), []byte("0000000"), uint8('m'), []byte("0"))
	f.Fuzz(func(t *testing.T, value string, pre, post []byte, how uint8, splits []byte) {
		// The text around the value holds no byte of Mark, so a "*" in the output is a Mark's or the value's own,
		// and survives reads the output one way: with "*" around it, "****" + "******00" + "00" scrubs to
		// "*******00", which also reads as the pre-text marked and the value's first "*" kept.
		pre, post = bytes.ReplaceAll(pre, []byte("*"), []byte("+")), bytes.ReplaceAll(post, []byte("*"), []byte("+"))
		text := append(append(append([]byte{}, pre...), render(value, how)...), post...)
		if got := (&Set{}).Bytes(text); !bytes.Equal(got, text) {
			t.Fatalf("an empty Set changed %q to %q", text, got)
		}
		if got := writeAll(t, &Set{}, text, splits); !bytes.Equal(got, text) {
			t.Fatalf("a Writer on an empty Set changed %q to %q", text, got)
		}
		s := &Set{}
		if s.Add(value) != nil {
			return
		}
		whole := s.Bytes(text)
		if survives(s, value, text, whole) || len(whole) > len(text) {
			t.Fatalf("Bytes of %q is %q", text, whole)
		}
		if out := writeAll(t, s, text, splits); survives(s, value, text, out) || len(out) > len(text) {
			t.Fatalf("a Writer split at %v of %q wrote %q", splits, text, out)
		}
	})
}

// writeAll writes text through a Writer on s in pieces of the lengths splits names, then the rest, closes it, and is
// what came out.
func writeAll(t *testing.T, s *Set, text, splits []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	w := NewWriter(&out, s)
	at := 0
	for _, n := range splits {
		end := min(at+int(n), len(text))
		if _, err := w.Write(text[at:end]); err != nil {
			t.Fatal(err)
		}
		at = end
	}
	if _, err := w.Write(text[at:]); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// survives finds a value byte kept in the output, and passes Mark's bytes that spell a value with text that was
// never one.
//
// What it costs when this fails: the fuzz run passes a Writer that shows a value's tail, or stops on output that
// shows none of it.
func TestSurvivesCountsOnlyAValueByteKept(t *testing.T) {
	t.Parallel()
	s := set(t, planted)
	text := "x " + planted + " y"
	for _, c := range []struct {
		out  string
		leak bool
	}{
		{"x " + Mark + " y", false},
		{text, true},
		{"x " + Mark + "3y y", false},        // no form of the value in it
		{"z " + planted + " y", true},        // not text with parts marked
		{"x " + planted + Mark + " y", true}, // the value kept, the text after it marked
	} {
		if got := survives(s, planted, []byte(text), []byte(c.out)); got != c.leak {
			t.Errorf("survives of %q is %v, want %v", c.out, got, c.leak)
		}
	}
	star := set(t, "*0000000")
	in := "0*\u200b\u202e0\u200b\u202e0\u200b\u202e0\u200b\u202e0\u200b\u202e0\u200b\u202e0\u200b\u202e00000000"
	if survives(star, "*0000000", []byte(in), []byte("0***0000000")) {
		t.Error("Mark's last byte and the text after the value are counted as a leak")
	}
	if !survives(star, "*0000000", []byte(in), []byte("0*"+Mark+"0000000")) {
		t.Error("the value's own '*' kept before its Mark is not counted as a leak")
	}
	spaced := set(t, " *0000000")
	in = "0" + render(" *0000000", 'm') + "0000000"
	if survives(spaced, " *0000000", []byte(in), []byte("0 \u200b\u202e"+Mark+"0000000")) {
		t.Error("the whitespace and invisibles opening a value are counted as a leak")
	}
	if !survives(spaced, " *0000000", []byte(in), []byte("0 \u200b\u202e*"+Mark+"0000000")) {
		t.Error("the value's '*' kept after its opening whitespace is not counted as a leak")
	}
}
