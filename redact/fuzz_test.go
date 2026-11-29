package redact

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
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

// survives is whether out holds any form of a registered value in any view: the matcher run over the output, and,
// apart from it, the value and its padded standard encoding looked for as they are.
func survives(s *Set, value string, out []byte) bool {
	return len(s.load().spans(out)) != 0 ||
		bytes.Contains(out, []byte(value)) ||
		bytes.Contains(out, []byte(base64.StdEncoding.EncodeToString([]byte(value))))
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
	f.Fuzz(func(t *testing.T, value string, pre, post []byte, how uint8, splits []byte) {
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
		if survives(s, value, whole) || len(whole) > len(text) {
			t.Fatalf("Bytes of %q is %q", text, whole)
		}
		if out := writeAll(t, s, text, splits); survives(s, value, out) || len(out) > len(text) {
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
