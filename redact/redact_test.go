package redact

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// planted is a value no text of a test holds by chance.
const planted = "Qv7-tr0ut.k3y"

// set is a Set holding values, failing the test on a refusal.
func set(t *testing.T, values ...string) *Set {
	t.Helper()
	s := &Set{}
	for _, v := range values {
		if err := s.Add(v); err != nil {
			t.Fatalf("Add of a value of %d bytes: %v", len(v), err)
		}
	}
	return s
}

// interleave is v with sep put between each two of its runes.
func interleave(v, sep string) string {
	var b strings.Builder
	for i, r := range v {
		if i > 0 {
			b.WriteString(sep)
		}
		b.WriteRune(r)
	}
	return b.String()
}

// A value is taken out as written, in upper, lower and mixed case, as each whole base64 encoding, with invisible
// runes between its characters, split by spaces, line breaks or controls, and with these at once, and the text
// around it is kept.
//
// What it costs when this fails: a secret a program logs in one of these shapes reaches the log in the clear.
func TestEachFormOfAValueIsTakenOut(t *testing.T) {
	t.Parallel()
	s := set(t, planted)
	for name, form := range map[string]string{
		"as written":        planted,
		"std padded":        base64.StdEncoding.EncodeToString([]byte(planted)),
		"std raw":           base64.RawStdEncoding.EncodeToString([]byte(planted)),
		"url padded":        base64.URLEncoding.EncodeToString([]byte(planted)),
		"url raw":           base64.RawURLEncoding.EncodeToString([]byte(planted)),
		"zero-width space":  interleave(planted, "\u200b"),
		"bidi and joiners":  interleave(planted, "\u202e\u200d\u2066"),
		"soft hyphen":       interleave(planted, "\u00ad"),
		"variation":         interleave(planted, "\ufe0f\U000e0100"),
		"hangul filler":     interleave(planted, "\u3164"),
		"spaces":            interleave(planted, " "),
		"line breaks":       interleave(planted, "\r\n"),
		"nbsp and tabs":     interleave(planted, "\u00a0\t"),
		"both":              interleave(planted, " \u200b\n\u2060"),
		"base64 wrapped":    interleave(base64.StdEncoding.EncodeToString([]byte(planted)), "\n"),
		"base64 invisibles": interleave(base64.RawURLEncoding.EncodeToString([]byte(planted)), "\u200c"),
		"upper case":        strings.ToUpper(planted),
		"lower case":        strings.ToLower(planted),
		"mixed case":        "qV7-TR0UT.K3Y",
		"case and spaces":   interleave(strings.ToUpper(planted), " "),
		"controls":          interleave(planted, "\x00\x1b\u0085"),
	} {
		got := s.String("token=" + form + "; done")
		if got != "token="+Mark+"; done" {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// A value is taken out of a longer base64 run at each of the three alignments, in both alphabets, padded or not,
// and what is left of it is at most the one partial character at each edge.
//
// What it costs when this fails: a secret inside an encoded blob, a basic-auth header or a token, is logged readable.
func TestAValueIsTakenOutOfALongerBase64RunAtEachAlignment(t *testing.T) {
	t.Parallel()
	s := set(t, planted)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		for k := range 3 {
			for tail := range 3 {
				blob := append(append([]byte(strings.Repeat("\xa5", k)), planted...), strings.Repeat("\x5a", tail)...)
				run := enc.EncodeToString(blob)
				got := s.String("auth " + run + " end")
				pre, post, ok := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(got, "auth "), " end"), Mark)
				if !ok || len(pre) > (8*k+5)/6 || len(post) > len(run)-8*(k+len(planted))/6 {
					t.Errorf("alignment %d, tail %d: %q from %q", k, tail, got, run)
				}
			}
		}
	}
}

// A non-ASCII value is taken out in upper, lower and mixed case, Kelvin sign and long s among them, and a value
// holding U+0131 or U+0130 once a program upper- or lower-cases it, though those two letters are alone in their
// simple case orbits.
//
// What it costs when this fails: a secret in a script other than Latin, or one a program upper-cases, is logged.
func TestANonASCIIValueIsTakenOutInAnyCase(t *testing.T) {
	t.Parallel()
	for _, v := range []struct{ value, cased string }{
		{"yıldız-anahtar", strings.ToUpper("yıldız-anahtar")},
		{"İSTANBUL-ANAHTAR", strings.ToLower("İSTANBUL-ANAHTAR")},
		{"istanbul-anahtar", "İSTANBUL-ANAHTAR"},
		{"YILDIZ-ANAHTAR", "yıldız-anahtar"},
	} {
		if got := set(t, v.value).String("[" + v.cased + "]"); got != "["+Mark+"]" {
			t.Errorf("%q cased as %q: %q", v.value, v.cased, got)
		}
	}
	s := set(t, "Ключ-Straße-kelvin")
	for _, form := range []string{"Ключ-Straße-kelvin", "КЛЮЧ-STRAßE-KELVIN", "ключ-straße-kelvin", "кЛюЧ-sTrAßE-\u212aelvin", "Ключ-\u017ftraße-kelvin"} {
		if got := s.String("[" + form + "]"); got != "["+Mark+"]" {
			t.Errorf("%q: %q", form, got)
		}
	}
}

// Each class of invisible rune, and each kind of control in the squashed view, is taken out from between a value's
// characters: format characters, variation selectors, other default-ignorables, the braille blank, the Hangul
// filler, C0 and C1 controls and DEL.
//
// What it costs when this fails: one class of invisible rune, put between a secret's characters, carries it through.
func TestEachClassOfInvisibleAndControlIsTakenOut(t *testing.T) {
	t.Parallel()
	s := set(t, planted)
	for class, r := range map[string]string{
		"Cf zero-width space":     "\u200b",
		"Cf bidi isolate":         "\u2068",
		"Cf soft hyphen":          "\u00ad",
		"Cf tag":                  "\U000e0041",
		"variation selector":      "\ufe0e",
		"variation selector 17+":  "\U000e01ef",
		"default ignorable":       "\u034f",
		"default ignorable khmer": "\u17b4",
		"hangul filler":           "\u3164",
		"halfwidth hangul filler": "\uffa0",
		"braille blank":           "\u2800",
		"C0 control":              "\x07",
		"C1 control":              "\u0090",
		"DEL":                     "\x7f",
	} {
		if got := s.String("<" + interleave(planted, r) + ">"); got != "<"+Mark+">" {
			t.Errorf("%s: %q", class, got)
		}
	}
}

// Remove takes a value out for the next scrub, and a Remove of a value not there changes nothing.
//
// What it costs when this fails: a rotated-out value keeps costing every scrub, or a Remove drops another value.
func TestRemoveTakesAValueOut(t *testing.T) {
	t.Parallel()
	s := set(t, planted, "second-value-77")
	s.Remove("not-there-at-all")
	s.Remove(planted)
	if got := s.String(planted + " second-value-77"); got != planted+" "+Mark {
		t.Errorf("%q", got)
	}
	s.Remove("second-value-77")
	if got := s.String("second-value-77"); got != "second-value-77" {
		t.Errorf("%q", got)
	}
}

// A Set at its cap refuses another value with ErrFull, the zero Set's cap is DefaultMax, and a thousand refused
// Adds, too short, invalid or full, leave the Set's size as it was.
//
// What it costs when this fails: a program adding a value per request grows the Set, and every scrub's cost, without
// end.
func TestAFullSetRefusesAndARefusedAddNeverGrowsIt(t *testing.T) {
	t.Parallel()
	s := NewSet(2)
	for _, v := range []string{"first-value-1", "second-value-2"} {
		if err := s.Add(v); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Add("third-value-3"); !errors.Is(err, ErrFull) {
		t.Errorf("Add past the cap is %v", err)
	}
	if err := s.Add("first-value-1"); err != nil {
		t.Errorf("Add of a value already there, at the cap: %v", err)
	}
	for i := range 1000 {
		_ = s.Add([]string{"short", "bad\xffutf8-value", fmt.Sprintf("over-the-cap-%04d", i)}[i%3])
	}
	if n := len(s.m.Load().entries); n != 2 {
		t.Errorf("the Set holds %d values", n)
	}
	var zero Set
	held := make([]*entry, DefaultMax-1) // one matcher for all but the last, not one per Add
	for i := range held {
		held[i] = newEntry(fmt.Appendf(nil, "value-number-%04d", i))
	}
	zero.m.Store(newMatcher(held))
	if err := zero.Add("the-last-value"); err != nil {
		t.Fatalf("the zero Set's last value: %v", err)
	}
	if err := zero.Add("one-more-value"); !errors.Is(err, ErrFull) {
		t.Errorf("the zero Set past DefaultMax: %v", err)
	}
}

// Ordinary text, prose, JSON and base64 holding no registered value, comes back byte for byte, whole and through a
// Writer.
//
// What it costs when this fails: logs change where there is nothing to hide, and a reader can no longer trust them.
func TestOrdinaryTextComesBackByteForByte(t *testing.T) {
	t.Parallel()
	text := "Deploy finished in 4.2 s; 3 files changed.\n" +
		`{"id":"00ab12cd34ef5678","argv":["deploy","--env","prod"],"code":0,"note":"naïve café \u200b"}` + "\n" +
		"payload=" + base64.StdEncoding.EncodeToString([]byte("an ordinary blob of bytes, nothing secret\x00\x01")) + "\n"
	s := set(t, planted, "another-value-9")
	if got := s.String(text); got != text {
		t.Errorf("%q", got)
	}
	if got := stream(t, s, text[:50], text[50:]); got != text {
		t.Errorf("through a Writer: %q", got)
	}
}

// Overlapping values, a value inside another, a periodic value matched at overlapping offsets and a value's
// raw and base64 forms side by side each come out as one mark.
//
// What it costs when this fails: the part of a secret between two matches is left in the clear.
func TestOverlappingAndNestedMatchesAreOneMark(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		values []string
		text   string
	}{
		"overlapping":  {[]string{"alpha-bravo-1", "bravo-1-charlie"}, "x alpha-bravo-1-charlie y"},
		"nested":       {[]string{"outer-inner-value", "inner-va"}, "x outer-inner-value y"},
		"periodic":     {[]string{"abababab"}, "x ababababab y"},
		"side by side": {[]string{planted}, "x " + planted + base64.StdEncoding.EncodeToString([]byte(planted)) + " y"},
	} {
		if got := set(t, c.values...).String(c.text); got != "x "+Mark+" y" {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// Add refuses an empty value, one that is not UTF-8 and one shorter than MinLen once squashed, with errors that
// hold nothing of it, and takes one of exactly MinLen.
//
// What it costs when this fails: a short value marks ordinary words in every log, or an error message prints the
// secret it refused.
func TestAddRefusesWhatCannotBeScrubbedSafely(t *testing.T) {
	t.Parallel()
	for v, want := range map[string]error{
		"":                    ErrInvalid,
		"bad\xffutf8xyz":      ErrInvalid,
		"seven77":             ErrTooShort,
		"a b c d e f g":       ErrTooShort,
		"abc\u200bdefg":       ErrTooShort,
		"seven\x1b(B7":        ErrTooShort, // ESC ( B goes whole, so 6 bytes are left
		"seven\x1bPxy\x1b\\7": ErrTooShort,
		"eight888":            nil,
		"a b c d e f g h":     nil,
	} {
		err := (&Set{}).Add(v)
		if !errors.Is(err, want) {
			t.Errorf("Add(%q) is %v, want %v", v, err, want)
		}
		if err != nil && v != "" && strings.Contains(err.Error(), v[:3]) {
			t.Errorf("the error %q holds part of the value", err)
		}
	}
}

// A Set prints as its type alone with every verb, and JSON of it is an error, so no value reaches output through it.
//
// What it costs when this fails: a debug print of a struct holding the Set writes every secret it holds.
func TestASetNeverPrintsOrEncodesItsValues(t *testing.T) {
	t.Parallel()
	s := set(t, planted)
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		if got := fmt.Sprintf(verb, s); got != "redact.Set" {
			t.Errorf("%s prints %q", verb, got)
		}
	}
	if b, err := json.Marshal(s); !errors.Is(err, ErrNotEncodable) || strings.Contains(string(b), "trout") {
		t.Errorf("JSON is %q, %v", b, err)
	}
	if b, err := json.Marshal(struct{ S *Set }{s}); err == nil || strings.Contains(string(b), "trout") {
		t.Errorf("JSON of a holder is %q, %v", b, err)
	}
}

// A Writer prints as its type alone with every verb, while it holds a whole value: one a longer value starts with.
//
// What it costs when this fails: a debug print of the Writer, log.Println(w) or a %v of it, writes the value it holds.
func TestAWriterNeverPrintsWhatItHolds(t *testing.T) {
	t.Parallel()
	const value = "hunter2-Sesame-Open"
	var out strings.Builder
	w := NewWriter(&out, set(t, value, value+"-and-more"))
	if _, err := w.Write([]byte(value)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(w.held), "unter") {
		t.Fatalf("the Writer holds %d bytes without the value: the row needs it held", len(w.held))
	}
	hex := fmt.Sprintf("%x", value)
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		if got := fmt.Sprintf(verb, w); got != "redact.Writer" || strings.Contains(got, "unter") || strings.Contains(got, hex[:8]) {
			t.Errorf("%s prints %q", verb, got)
		}
	}
	if got := fmt.Sprintln(w); got != "redact.Writer\n" {
		t.Errorf("Println prints %q", got)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

// A nil Set and an empty one change nothing, text with no value comes back as it was, and a scrub is never longer.
//
// What it costs when this fails: logs change where there is nothing to hide, or a log line grows past its limit.
func TestTextWithNoValueIsUnchangedAndAScrubIsNeverLonger(t *testing.T) {
	t.Parallel()
	text := "plain text\u200b with \t spaces and \xff bytes"
	var none *Set
	if none.String(text) != text || (&Set{}).String(text) != text || set(t, planted).String(text) != text {
		t.Error("a text with no value changed")
	}
	long := strings.Repeat(planted+" ", 50)
	if got := set(t, planted).String(long); len(got) > len(long) || strings.Contains(got, "trout") {
		t.Errorf("%d bytes from %d: %q", len(got), len(long), got)
	}
}

// Values added while other goroutines scrub are each caught from the call after their Add returns.
//
// What it costs when this fails: a race between registering a token and logging it leaks it, or corrupts the Set.
func TestAddAndScrubRunTogether(t *testing.T) {
	t.Parallel()
	s := &Set{}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			v := fmt.Sprintf("value-%02d-%s", i, planted)
			if err := s.Add(v); err != nil {
				t.Error(err)
				return
			}
			if got := s.String("[" + v + "]"); got != "["+Mark+"]" {
				t.Errorf("%q", got)
			}
		})
	}
	wg.Wait()
}

// A terminal escape sequence put between a value's characters is taken out whole, a CSI, an OSC ended by BEL or by
// ST and the one-rune C1 forms, and so is a combining mark. A sequence that never ends, or runs past the cap,
// loses only its introducer, so it takes none of the text after it.
//
// What it costs when this fails: a secret that a colored log line or a decorated terminal title splits is
// written in the clear, or a stray escape swallows text and the next value after it goes unmarked.
func TestAnEscapeSequenceOrACombiningMarkBetweenCharactersIsTakenOut(t *testing.T) {
	t.Parallel()
	s := set(t, planted)
	for name, sep := range map[string]string{
		"CSI color":       "\x1b[1m",
		"CSI with params": "\x1b[38;5;196m",
		"CSI cursor":      "\x1b[2K",
		"OSC and BEL":     "\x1b]0;a title\x07",
		"OSC and ST":      "\x1b]8;;http://x\x1b\\",
		"C1 CSI":          "\u009b1m",
		"C1 OSC":          "\u009d0;t\x07",
		"lone ESC":        "\x1b",
		"combining":       "̶",
		"combining acute": "́⃝",
	} {
		if got := s.String("<" + interleave(planted, sep) + ">"); got != "<"+Mark+">" {
			t.Errorf("%s: %q", name, got)
		}
	}
	long := "\x1b]0;" + strings.Repeat("t", escCap+8)
	for name, text := range map[string]string{
		"unended OSC":      "\x1b]0;no end " + planted + " end",
		"OSC past the cap": long + planted,
		"stray introducer": "\x1b[" + planted,
	} {
		if got := s.String(text); !strings.Contains(got, Mark) || strings.Contains(got, planted) {
			t.Errorf("%s: the value after it came out as %q", name, got)
		}
	}
	if got := s.String("\x1b]0;" + strings.Repeat("t", escCap+8) + "\x1b]x"); strings.Contains(got, Mark) {
		t.Errorf("text with no value was marked: %q", got)
	}
}
