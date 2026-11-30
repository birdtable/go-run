package redact

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

// oldHoldFrom is what a Writer did before it kept its views: the views of the whole held text, built again on every
// Write. The tests below hold the new Writer to its output.
// It is where in text the earliest end that is the start of a form, and not the whole of it, begins, as
// text's squashed views see it, case-folded for the values and exact for their base64 forms, and the longest such
// start's length in its view. With no such end it is len(text) and 0.
func (m *matcher) oldHoldFrom(text []byte) (at, n int) {
	at = len(text)
	for _, folded := range []bool{true, false} {
		v, spans := view(text, squashedView, folded)
		l := 0
		for _, e := range m.entries {
			if folded {
				l = max(l, startAtEnd(v, e.folded[squashedView]))
				continue
			}
			for _, f := range e.b64 {
				l = max(l, startAtEnd(v, f))
			}
		}
		if l == 0 {
			continue
		}
		n = max(n, l)
		if spans == nil {
			at = min(at, len(v)-l)
		} else {
			at = min(at, spans[len(v)-l].start)
		}
	}
	return at, n
}

// oldEmit is emit as it was: every view of the whole held text, built again.
func oldEmit(w *Writer) error {
	buf := w.held
	cut := len(buf) - partialRune(buf)
	var spans []span
	if m := w.s.load(); m != nil {
		spans = m.spans(buf)
		cut, _ = m.oldHoldFrom(buf[:cut])
	}
	spans = w.withMasked(spans)
	masked := 0
	out := before(spans, cut)
	if n := len(out); n < len(spans) && spans[n].start <= cut {
		masked = spans[n].end - cut
		out = append(out, span{spans[n].start, cut})
	}
	joined := w.joined
	if n := len(out); n > 0 && out[n-1].end == cut {
		joined = true
	} else if cut > 0 {
		joined = false
	}
	text := w.apply(buf[:cut], out)
	if len(buf)-cut > HoldCap {
		if !joined {
			text = append(text, Mark...)
		}
		cut, masked, joined = len(buf), 0, true
	}
	if err := w.write(text); err != nil {
		return err
	}
	w.held = append(w.held[:0], buf[cut:]...)
	w.masked, w.joined = masked, joined
	return nil
}

// oldStream is what the Writer before the kept views wrote for the parts, closed.
func oldStream(s *Set, parts []string) string {
	var out bytes.Buffer
	w := &Writer{w: &out, s: s}
	for _, p := range parts {
		w.held = append(w.held, p...)
		_ = oldEmit(w)
	}
	buf := w.held
	var spans []span
	if m := s.load(); m != nil {
		spans = m.spans(buf)
		if at, n := m.oldHoldFrom(buf); n >= closeMin {
			spans = merge(append(spans, span{at, len(buf)}))
		}
	}
	_ = w.write(w.apply(buf, w.withMasked(spans)))
	return out.String()
}

// A Writer that keeps its views writes, for any text split into any writes, what the one that built them again on
// every Write wrote: values whole and split, in each spelling, with escape sequences cut at every byte, combining
// marks, runes cut in two and runs of spaces longer than the hold.
//
// What it costs when this fails: the Writer lets a value through, or marks text that holds none, only when its
// writes fall one way, and a test of one split never sees it.
func TestAWriterThatKeepsItsViewsWritesWhatOneThatReadAgainWrote(t *testing.T) {
	t.Parallel()
	s := set(t, planted, "Ünïcode-Sécret_9")
	plain := []string{
		planted, "Qv7-tr", "0ut.k3y", "QV7-TR0UT.K3Y", "Ünïcode-Sécret_9", "Ünï", "code-Sécret_9",
		" ", "  ", "\n", "\u0336", "\u200b", "é", "e", "ab", "cd-", "ZZ", "\xc3",
	}
	escapes := []string{"\x1b[1m", "\x1b[38;5;1", "m", "\x1b]0;t\x07", "\x1b\\", "\x1b", "[", "\u009b1m"}
	x := uint64(88172645463325252)
	rnd := func(n int) int {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
		return int(x % uint64(n))
	}
	for i := range 400 {
		pieces := plain
		if i%2 == 1 {
			pieces = append(slices.Clone(plain), escapes...)
		}
		var text strings.Builder
		for range 5 + rnd(40) {
			text.WriteString(pieces[rnd(len(pieces))])
		}
		if i%100 == 0 {
			text.WriteString(planted[:5] + strings.Repeat(" ", HoldCap+10) + planted[5:])
		}
		var parts []string
		for all := text.String(); all != ""; {
			n := min(1+rnd(1+rnd(40)), len(all))
			if i%100 == 0 {
				n = min(1+rnd(9000), len(all))
			}
			parts, all = append(parts, all[:n]), all[n:]
		}
		// With no escape sequence the old Writer is the reference. A sequence cut open by a Write was read the old way
		// there, its payload as text, which matches what no whole text matches and misses what it matches, so with
		// escapes the reference is one scrub of the whole text, which a Writer's output is when nothing is left held.
		got, want := stream(t, s, parts...), oldStream(s, parts)
		if i%2 == 1 {
			parts = append(parts, "~~~~~~~~~~")
			got, want = stream(t, s, parts...), s.String(strings.Join(parts, ""))
		}
		if got != want {
			t.Fatalf("round %d, %d writes:\n got %q\nwant %q", i, len(parts), got, want)
		}
	}
}

// 20,000 writes of one space after the start of a value search a number of view bytes that grows with the writes and
// the longest form, not with the text held: no write reads the held text again.
//
// What it costs when this fails: a Write costs the length of what the Writer holds, so a stream of small writes
// that keeps a value's start held takes the square of its length, 9 s for these 20,000 writes.
func TestEachWriteSearchesOnlyTheEndOfWhatIsHeld(t *testing.T) {
	t.Parallel()
	const writes = 20000
	s := set(t, planted)
	var out bytes.Buffer
	w := NewWriter(&out, s)
	if _, err := w.Write([]byte(planted[:4])); err != nil {
		t.Fatal(err)
	}
	for range writes {
		if _, err := w.Write([]byte(" ")); err != nil {
			t.Fatal(err)
		}
	}
	w.mu.Lock()
	scanned := w.scanned
	w.mu.Unlock()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if limit := writes * 200; scanned > limit {
		t.Errorf("%d view bytes searched for %d writes, over %d", scanned, writes, limit)
	}
	if out.String() != Mark {
		t.Errorf("the held start came out as %q, not as one mark", out.String())
	}
}

// A value that starts with the letter an escape sequence ends in is held across writes: the squashed view reads that
// letter as the sequence's last byte, and the text as written still starts the value there.
//
// What it costs when this fails: a value a colored line writes after an escape sequence, in two writes, reaches the
// log in the clear, as its first letter was written before the rest came.
func TestAValueStartingWithAnEscapeSequencesLastLetterIsHeld(t *testing.T) {
	t.Parallel()
	s := set(t, planted)
	for _, parts := range [][]string{
		{"\x1b[38;5;1Q", "v7-tr0ut.k3y done"},
		{"\x1b[1mQ", "v", "7-tr0ut.k3y done"},
		{"\x1b[38;5;", "1Qv7-tr", "0ut.k3y done"},
		{"\x1b]0;title\x07Q", "v7-tr0ut.k3y done"},
	} {
		got := stream(t, s, parts...)
		if strings.Contains(got, "Q") || strings.Contains(got, "tr0ut") || !strings.HasSuffix(got, Mark+" done") {
			t.Errorf("%q came out as %q", parts, got)
		}
	}
}

// A value cut by an OSC that ends only in a later write is not one in the whole text, where the OSC's payload is
// dropped whole, and a Writer writes what one scrub of the whole text does, as the OSC's payload shows it.
//
// What it costs when this fails: a Writer marks text a scrub of the same bytes leaves, or the other way round, by
// where its writes happen to end.
func TestAWriterAgreesWithOneScrubWhenAnOSCEndsInALaterWrite(t *testing.T) {
	t.Parallel()
	s := set(t, "abcdefgh")
	for _, parts := range [][]string{
		{"abcd", "\x1b]", "efgh", "\x07"},
		{"abcd", "\x1b]", "efgh"},
		{"abcd\x1b]e", "fgh\x07"},
		{"abcd", "\x1b]0;", "efgh", "\x1b", "\\", "x"},
		{"abcd\x1b]efgh\x07"},
	} {
		parts = append(parts, "~~~~~~~~~~") // so that no start of the value is held when the stream closes, which Close marks
		if got, want := stream(t, s, parts...), s.String(strings.Join(parts, "")); got != want {
			t.Errorf("%q: the Writer wrote %q, one scrub %q", parts, got, want)
		}
	}
}

// A lone introducer inside a value, a C1 CSI or OSC or an ESC with a bracket, takes the value's next letter as the end
// of a sequence in the squashed view, so the squashed view as it was, each control out alone, is searched too, by a
// scrub and by a Writer.
//
// What it costs when this fails: a secret with one control byte inside it, which every earlier version marked, is
// written in the clear.
func TestAControlInsideAValueIsTakenOutWhateverSequenceItCouldStart(t *testing.T) {
	t.Parallel()
	s := set(t, planted)
	for _, text := range []string{
		"<Qv7-t\u009br0ut.k3y>",
		"<Q\u009bv7-tr0ut.k3y>",
		"<Qv7-t\u009dr0ut.k3y> \x07",
		"<Qv7-t\u009dr0ut.k3y>",
		"<Qv7-t\x1br0ut.k3y>",
	} {
		if got := s.String(text); strings.Contains(got, "r0ut") || strings.Contains(got, "k3y") {
			t.Errorf("%q: a scrub wrote %q", text, got)
		}
		parts := []string{text[:5], text[5:], "~~~~~~~~~~"}
		if got := stream(t, s, parts...); strings.Contains(got, "r0ut") || strings.Contains(got, "k3y") {
			t.Errorf("%q: a Writer wrote %q", parts, got)
		}
	}
}

// A value that holds an introducer itself is searched in text that holds none: its control form, with only the control
// out, differs from its squashed form, with the whole sequence out, and the text has the form with the control dropped.
//
// What it costs when this fails: a value that holds ESC and a bracket, which every earlier version marked in text
// that lacks the escape byte, is written in the clear, and a Writer and a scrub disagree about it.
func TestAValueHoldingAnIntroducerIsFoundInTextWithNone(t *testing.T) {
	t.Parallel()
	for value, text := range map[string]string{
		"Qv7-t\x1b[r0ut.k3y":     "<Qv7-t[r0ut.k3y>",
		"Qv7-t\x1b[1mr0ut.k3y":   "<Qv7-t[1mr0ut.k3y>",
		"Qv7-\x1b]0;t\ar0ut.k3y": "<Qv7-]0;tr0ut.k3y>",
	} {
		s := set(t, value)
		if got := s.String(text); strings.Contains(got, "r0ut") {
			t.Errorf("%q in %q: a scrub wrote %q", value, text, got)
		}
		if got := stream(t, s, text[:5], text[5:], "~~~~~~~~~~"); got != s.String(text+"~~~~~~~~~~") {
			t.Errorf("%q in %q: a Writer wrote %q", value, text, got)
		}
	}
}

// An OSC whose body is the longest read, 255 bytes, and whose terminator is ST, split between its two bytes, is still
// one OSC: a Writer reads it as the whole text does.
//
// What it costs when this fails: a value cut by such an OSC is written in the clear by a Writer and marked by a scrub.
func TestAnOSCOfTheLongestBodyEndedByAnSTSplitInTwoIsOneSequence(t *testing.T) {
	t.Parallel()
	s := set(t, planted)
	body := strings.Repeat("x", 255)
	for _, parts := range [][]string{
		{"<Qv7-t\x1b]" + body + "\x1b", "\\r0ut.k3y>", "~~~~~~~~~~"},
		{"<Qv7-t\x1b]" + body[:100], body[100:] + "\x1b", "\\r0ut.k3y>", "~~~~~~~~~~"},
		{"<Qv7-t\x1b]" + body[:254] + "\x1b", "\\r0ut.k3y>", "~~~~~~~~~~"},
	} {
		if got, want := stream(t, s, parts...), s.String(strings.Join(parts, "")); got != want {
			t.Errorf("%d bytes: the Writer wrote %q, one scrub %q", len(parts[0]), got, want)
		}
	}
	if got := s.String("<Qv7-t\x1b]" + body + "\x1b\\r0ut.k3y>"); strings.Contains(got, "r0ut") {
		t.Errorf("a scrub wrote %q", got)
	}
}

// ESC with an intermediate byte (ESC ( B, which tput sgr0 writes on an xterm) and the string forms DCS, SOS, PM and APC
// between a value's characters go whole, so they no longer split it, in one scrub and in a Writer at every split of
// the text into two writes. BEL ends an OSC alone: in a DCS it is a byte of the body.
//
// What it costs when this fails: a secret in styled terminal output goes through whole in the clear.
func TestAnEscapeWithIntermediatesAndTheStringFormsCutNoValue(t *testing.T) {
	t.Parallel()
	s := set(t, planted)
	for _, cut := range []string{
		"\x1b(B", "\x1b(B\x1b[m", "\x1b#8", "\x1b(0\x1b)B",
		"\x1bPq#0;2;0;0;0\x1b\\", "\x1bXnote\x1b\\", "\x1b^privacy\x1b\\", "\x1b_app\x1b\\",
		"\x1bPa\x07b\x1b\\", // BEL is a byte of the body
	} {
		text := "<Qv7-t" + cut + "r0ut.k3y> end"
		if got := s.String(text); strings.Contains(got, "r0ut") || strings.Contains(got, "k3y") || !strings.HasSuffix(got, Mark+"> end") {
			t.Errorf("%q: a scrub wrote %q", text, got)
		}
		want := s.String(text + "~~~~~~~~~~")
		for i := 1; i < len(text); i++ {
			if got := stream(t, s, text[:i], text[i:], "~~~~~~~~~~"); got != want {
				t.Errorf("%q split at %d: the Writer wrote %q, one scrub %q", text, i, got, want)
			}
		}
	}
}

// A string form ended by BEL alone is not ended: only ST ends a DCS, SOS, PM or APC, so a stray BEL widens nothing.
// One with no ST by the cap, or an intermediate run with no final byte, loses its first bytes only and the text after
// it is read, as an OSC is. A value that starts with the letter after ESC is still found, by the control view.
//
// What it costs when this fails: a stray ESC P swallows the text after it, or a value after ESC and its first letter
// is missed.
func TestAnUnendedStringFormOrIntermediateRunLosesOnlyItsIntroducer(t *testing.T) {
	t.Parallel()
	s := set(t, planted)
	long := strings.Repeat("x", 300)
	for _, text := range []string{
		"\x1bP" + long + " Qv7-tr0ut.k3y",
		"\x1b_" + long + " Qv7-tr0ut.k3y",
		"\x1b(" + long + " Qv7-tr0ut.k3y",
		"\x1b( Qv7-tr0ut.k3y",
		"\x1bPQv7-tr0ut.k3y",
	} {
		if got := s.String(text); strings.Contains(got, "r0ut") || !strings.Contains(got, Mark) {
			t.Errorf("%q: a scrub wrote %q", text[:4], got[:min(len(got), 12)])
		}
	}
	if got := s.String("<Qv7-t\x1bPx\x07r0ut.k3y>"); !strings.Contains(got, "r0ut") {
		t.Errorf("a BEL ended a DCS: %q", got)
	}
	body := strings.Repeat("x", 255)
	for _, parts := range [][]string{
		{"<Qv7-t\x1bP" + body + "\x1b", "\\r0ut.k3y>", "~~~~~~~~~~"},
		{"<Qv7-t\x1bP" + body[:100], body[100:] + "\x1b", "\\r0ut.k3y>", "~~~~~~~~~~"},
	} {
		if got, want := stream(t, s, parts...), s.String(strings.Join(parts, "")); got != want || strings.Contains(got, "r0ut") {
			t.Errorf("%d bytes: the Writer wrote %q, one scrub %q", len(parts[0]), got, want)
		}
	}
}

// A string form or OSC that meets an ESC which does not begin ST is cancelled, as a terminal reads it, and loses only
// its introducer: the escape sequences inside it, such as the CSIs tmux's passthrough doubles its ESCs for, are read
// as sequences, so a value split by them is whole. In one scrub and in a Writer at every split.
//
// What it costs when this fails: a value in a DCS, APC or OSC body, split by a CSI, goes through in the clear.
func TestAValueInAStringFormBodySplitByASequenceIsFound(t *testing.T) {
	t.Parallel()
	s := set(t, planted)
	for _, text := range []string{
		"<\x1bPQv7-t\x1b[0mr0ut.k3y\x1b\\>",
		"<\x1bPtmux;\x1b\x1b[1mQv7-t\x1b\x1b[0mr0ut.k3y\x1b\\>",
		"<\x1b_Qv7-t\x1b[1mr0ut.k3y\x1b\\>",
		"<\x1b]0;Qv7-t\x1b[0mr0ut.k3y\x1b\\>",
	} {
		if got := s.String(text); strings.Contains(got, "r0ut") || strings.Contains(got, "k3y") {
			t.Errorf("%q: a scrub wrote %q", text, got)
		}
		want := s.String(text + "~~~~~~~~~~")
		for i := 1; i < len(text); i++ {
			if got := stream(t, s, text[:i], text[i:], "~~~~~~~~~~"); got != want {
				t.Errorf("%q split at %d: the Writer wrote %q, one scrub %q", text, i, got, want)
			}
		}
	}
}

// An intermediate run with no final byte by the cap is an ESC and its first byte, and a byte outside the range ends
// it before that byte.
//
// What it costs when this fails: a stray ESC and an intermediate swallow up to 256 bytes of the text after them.
func TestAnIntermediateRunWithNoFinalByteIsCutAtTheCap(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]int{
		"\x1b(" + strings.Repeat("!", 300): 2,
		"\x1b(" + strings.Repeat("!", 254): 256,
		"\x1b(B":                           3,
		"\x1b(!\x01B":                      3,
	} {
		if n, _ := sequence([]byte(in)); n != want {
			t.Errorf("%d bytes: sequence is %d, want %d", len(in), n, want)
		}
	}
}
