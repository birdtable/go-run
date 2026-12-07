// Package redact takes registered secret values out of text: as written and in any letter case, as base64 at any
// offset in a longer run, with invisible runes put between their characters, and split by spaces, line breaks or
// control characters. Each match becomes Mark. A Set never logs or returns a value it holds.
// It is built on the standard library alone, unicode's range tables and case folding and encoding/base64 among it,
// and adds what a plain strings.ReplaceAll misses: case copies, base64 at any offset, invisible runes, split lines
// and streams. The program configures the values, the Set's cap and where each Writer writes.
//
// A terminal escape sequence (CSI; ESC with intermediate bytes and a final one; OSC up to BEL or ST; DCS, SOS, PM and
// APC up to ST; at most 256 bytes of body) inside a value goes from the
// squashed view whole, and so do the combining marks put between its characters, nonspacing and enclosing (U+0336).
// Each such removal can join two stretches of text that hold no value, as folding i with U+0130 and U+0131 does, and
// the cost is one Mark: "resume" and "résumé" are one form, never a value missed.
package redact

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
)

// Mark replaces each stretch of text that holds a registered value, once however many values the stretch holds. None
// of its characters is in a base64 alphabet, is whitespace, a control or invisible, and none needs escaping in JSON.
const Mark = "***"

// MinLen is the fewest bytes a value may have once its whitespace, controls and invisible runes are taken out and
// its letters case-folded.
const MinLen = 8

// MaxLen is the most stream bytes a value's widest form may take: the longer of its padded base64, about 4/3 of
// the value, and the value with each rune written as the widest case copy that folds as it does. A fold can triple
// a letter's bytes (U+212A KELVIN SIGN, 3 bytes, folds as k), so a value of digits may have 24,573 bytes and one of
// k alone 10,921. Two such forms and a rune split across writes fit HoldCap, so one match is held whole however it
// is spelled; a match is written as Mark once it is whole, so overlapping copies never add up in the hold. Only
// whitespace or invisible runes put between a value's characters can widen it past the hold.
const MaxLen = HoldCap/2 - utf8.UTFMax

// DefaultMax is the most values a Set holds when it was not made by NewSet with a cap of its own. Each value costs
// every scrub a pass for each of its forms, so a program that adds a value per request and never removes one would
// slow every log line without end; 256 is far more than a program's own credentials, and ErrFull says so at once.
const DefaultMax = 256

var (
	// ErrTooShort is a value with fewer than MinLen bytes once squashed and case-folded.
	ErrTooShort = errors.New("redact: the value is too short to scrub")
	// ErrTooLong is a value whose padded base64, or whose widest spelling, has more than MaxLen bytes.
	ErrTooLong = errors.New("redact: the value is too long to scrub in a stream")
	// ErrInvalid is an empty value, or one that is not UTF-8.
	ErrInvalid = errors.New("redact: the value is empty or not UTF-8")
	// ErrFull is an Add to a Set that already holds its cap of values.
	ErrFull = errors.New("redact: the set holds its most values")
	// ErrNotEncodable is what a Set's MarshalJSON and MarshalText return: a Set is never written out.
	ErrNotEncodable = errors.New("redact: a Set is not written out")
)

// Set is the registered values, safe for concurrent use. The zero value is ready and holds at most DefaultMax values.
// Nothing reads a value back out of it, and printing it with any verb prints only its type.
type Set struct {
	mu  sync.Mutex // held by Add and Remove; a scrub reads the matcher with no lock
	cap int
	m   atomic.Pointer[matcher]
}

// NewSet is an empty Set that holds at most max values, DefaultMax when max is 0 or less.
func NewSet(max int) *Set { return &Set{cap: max} }

// matcher is the values, built whole by Add or Remove and never changed after, with an index of their forms for
// each view a scrub searches.
type matcher struct {
	entries []*entry
	folded  [views]*index // each value case-folded, in each view
	b64     [views]*index // the base64 forms, exact; only the raw and squashed views are searched
	ctl     bool          // some value's control form differs from its squashed form, so the control view is searched in any text
}

// newMatcher is the matcher of entries.
func newMatcher(entries []*entry) *matcher {
	m := &matcher{entries: entries}
	for _, e := range entries {
		m.ctl = m.ctl || !bytes.Equal(e.folded[controlView], e.folded[squashedView])
	}
	for k := range views {
		var folded, b64 [][]byte
		for _, e := range entries {
			folded = append(folded, e.folded[k])
			b64 = append(b64, e.b64...)
		}
		m.folded[k], m.b64[k] = newIndex(folded), newIndex(b64)
	}
	return m
}

// keyLen is the bytes an index keys a form by: every form has at least this many, since a value has MinLen once
// squashed and folded, and its base64 runs are longer than it.
const keyLen = 8

// index finds many forms in one pass over a view: each position's next keyLen bytes are tested against a filter of
// 65536 bits, and only where the filter holds are they looked up and the forms they start compared whole.
type index struct {
	reach  int // the longest form less one: a match not yet whole at a view's end began that far back at most
	filter [1 << 16 / 64]uint64
	forms  map[uint64][][]byte // by their first keyLen bytes
	short  [][]byte            // forms under keyLen bytes, searched one by one; none in practice
}

// newIndex is the index of forms, each kept once.
func newIndex(forms [][]byte) *index {
	x := &index{forms: map[uint64][][]byte{}}
	for _, f := range forms {
		x.reach = max(x.reach, len(f)-1)
		if len(f) < keyLen {
			if !slices.ContainsFunc(x.short, func(g []byte) bool { return bytes.Equal(f, g) }) {
				x.short = append(x.short, f)
			}
			continue
		}
		key := binary.LittleEndian.Uint64(f)
		if slices.ContainsFunc(x.forms[key], func(g []byte) bool { return bytes.Equal(f, g) }) {
			continue
		}
		x.forms[key] = append(x.forms[key], f)
		h := hash16(key)
		x.filter[h/64] |= 1 << (h % 64)
	}
	return x
}

// hash16 is 16 bits of key, spread by a Fibonacci multiply.
func hash16(key uint64) uint64 { return (key * 0x9e3779b97f4a7c15) >> 48 }

// find appends to all the text span of every match of a form of x in v, overlapping matches included. at maps v's
// bytes to the text's; nil means v is the text.
func (x *index) find(all []span, v []byte, at []span) []span {
	for _, f := range x.short {
		all = find(all, v, at, f)
	}
	if len(x.forms) == 0 {
		return all
	}
	for i := 0; i+keyLen <= len(v); i++ {
		key := binary.LittleEndian.Uint64(v[i:])
		if h := hash16(key); x.filter[h/64]&(1<<(h%64)) == 0 {
			continue
		}
		for _, f := range x.forms[key] {
			if bytes.HasPrefix(v[i:], f) {
				all = append(all, textSpan(i, len(f), at))
			}
		}
	}
	return all
}

// textSpan is the text span of the view bytes [i, i+n).
func textSpan(i, n int, at []span) span {
	if at == nil {
		return span{i, i + n}
	}
	return span{at[i].start, at[i+n-1].end}
}

// entry is one value's forms, each in the shape the view it is matched in has.
type entry struct {
	value  []byte
	folded [views][]byte // the value case-folded, in the shape of each view
	b64    [][]byte      // the base64 forms, matched exactly in the raw and squashed views
}

// The views of a text: the text itself; with invisible runes taken out; and with whitespace and controls taken out too.
const (
	rawView = iota
	visibleView
	squashedView
	controlView // the squashed view as it was before sequences: whitespace and controls go one by one, none read whole
	views
)

// Add registers value, and every form of it, for each scrub from the next call on. A value already registered
// changes nothing. A refusal is ErrInvalid, ErrTooShort, ErrTooLong or ErrFull, carries nothing of the value, and
// leaves the Set as it was.
func (s *Set) Add(value string) error {
	if value == "" || !utf8.ValidString(value) {
		return ErrInvalid
	}
	if base64.StdEncoding.EncodedLen(len(value)) > MaxLen || widest(value) > MaxLen { // no form is wider than these
		return ErrTooLong
	}
	e := newEntry([]byte(value))
	if len(e.folded[squashedView]) < MinLen {
		return ErrTooShort
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var old []*entry
	if m := s.m.Load(); m != nil {
		old = m.entries
	}
	if slices.ContainsFunc(old, func(o *entry) bool { return bytes.Equal(o.value, e.value) }) {
		return nil
	}
	if len(old) >= cmpOr(s.cap, DefaultMax) {
		return ErrFull
	}
	s.m.Store(newMatcher(append(slices.Clip(old), e)))
	return nil
}

// Remove takes value out of the Set for each scrub from the next call on. A value the Set does not hold changes
// nothing.
func (s *Set) Remove(value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.m.Load()
	if m == nil {
		return
	}
	i := slices.IndexFunc(m.entries, func(o *entry) bool { return string(o.value) == value })
	if i < 0 {
		return
	}
	s.m.Store(newMatcher(slices.Delete(slices.Clone(m.entries), i, i+1)))
}

// cmpOr is n when it is above 0, and def when it is not.
func cmpOr(n, def int) int {
	if n > 0 {
		return n
	}
	return def
}

// newEntry is v's forms: v case-folded in each view's shape; the base64 runs of v at each of the three alignments in
// both alphabets with the partial characters at each edge left out; and v's four whole encodings.
func newEntry(v []byte) *entry {
	e := &entry{value: v}
	for k := range views {
		e.folded[k], _ = view(v, k, true)
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
		for k := range 3 {
			s := enc.EncodeToString(append(make([]byte, k), v...))
			start, end := (8*k+5)/6, 8*(k+len(v))/6 // the characters whose six bits all come from v
			e.b64 = append(e.b64, []byte(s[start:end]))
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		e.b64 = append(e.b64, []byte(enc.EncodeToString(v)))
	}
	return e
}

// invisibles are the runes the visible and squashed views take out: format characters (zero-width space and
// joiners, the word joiner, the BOM, the bidi controls, the soft hyphen), the variation selectors, the other
// default-ignorable code points (the Hangul fillers among them), the braille blank, and the nonspacing and enclosing
// marks (a combining U+0336 between two letters). Spacing marks stay: they show as glyphs.
var invisibles = []*unicode.RangeTable{ //nolint:gochecknoglobals // a fixed table, read only
	unicode.Cf,
	unicode.Mn,
	unicode.Me,
	unicode.Variation_Selector,
	unicode.Other_Default_Ignorable_Code_Point,
	{R16: []unicode.Range16{{Lo: 0x2800, Hi: 0x2800, Stride: 1}, {Lo: 0x3164, Hi: 0x3164, Stride: 1}}},
}

// removed is whether the view k takes r out: an invisible rune from the visible and squashed views, and whitespace
// and controls from the squashed view too.
func removed(r rune, k int) bool {
	switch k {
	case visibleView:
		return unicode.IsOneOf(invisibles, r)
	case squashedView, controlView:
		return unicode.IsOneOf(invisibles, r) || unicode.IsSpace(r) || unicode.IsControl(r)
	}
	return false
}

// dottedI is U+0130 LATIN CAPITAL LETTER I WITH DOT ABOVE or U+0131 LATIN SMALL LETTER DOTLESS I. Each is alone in
// its simple case orbit, yet unicode.ToLower of U+0130 is i and unicode.ToUpper of U+0131 is I, so a value cased
// by a program would leave its orbit. fold and widestCopy put both in the orbit of i: an i matched too many costs
// only a mark.
func dottedI(r rune) bool { return r == 'İ' || r == 'ı' }

// fold is r's simple case fold: the least rune of its orbit, so every case copy of a letter folds to one rune, which
// is never longer in UTF-8 than any of them. U+0130 and U+0131 are in the orbit of i, as dottedI says.
func fold(r rune) rune {
	if r < utf8.RuneSelf {
		if 'a' <= r && r <= 'z' {
			return r - 'a' + 'A'
		}
		return r
	}
	if dottedI(r) {
		return 'I'
	}
	least := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		least = min(least, f)
	}
	return least
}

// widest is the most bytes value can take in a stream and still match case-folded with nothing between its
// characters: each rune written as the widest copy in its case orbit, the runes that fold as it does.
func widest(value string) int {
	n := 0
	for _, r := range value {
		n += widestCopy(r)
	}
	return n
}

// widestCopy is the most UTF-8 bytes of a rune in r's case orbit, r's own included: 2 for i, I, U+0130 and U+0131.
func widestCopy(r rune) int {
	if fold(r) == 'I' {
		return utf8.RuneLen('İ')
	}
	w := utf8.RuneLen(r)
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		w = max(w, utf8.RuneLen(f))
	}
	return w
}

// view is text in the view k, case-folded when folded, and at, where at[i] is the text span of the rune the view's
// byte i comes from. A byte that is not UTF-8 is kept as it is, so a view never drops bytes it cannot read. When the
// view is the text itself, v is text and at is nil.
func view(text []byte, k int, folded bool) (v []byte, at []span) {
	var buf [utf8.UTFMax]byte
	for i := 0; i < len(text); {
		n, out, same := next(text[i:], k, folded, &buf)
		if at == nil && !same {
			v, at = viewFrom(text, i)
		}
		if at != nil {
			v = append(v, out...)
			for range out {
				at = append(at, span{i, i + n})
			}
		}
		i += n
	}
	if at == nil {
		return text, nil
	}
	return v, at
}

// next is how the view k takes the rune at the start of b: the rune's n bytes, what the view holds for them (none
// when it takes the rune out, the folded rune in buf when it folds), and whether that is b[:n] as it is. A byte that
// is not UTF-8 is its own rune, kept as it is.
func next(b []byte, k int, folded bool, buf *[utf8.UTFMax]byte) (n int, out []byte, same bool) {
	if k == squashedView && intro(b) { // a terminal escape sequence goes whole, as a terminal reads it
		n, _ = sequence(b)
		return n, nil, false
	}
	if c := b[0]; c < utf8.RuneSelf { // ASCII has no invisible rune, and folds by itself
		switch {
		case (k == squashedView || k == controlView) && (c <= ' ' || c == 0x7f):
			return 1, nil, false
		case folded && 'a' <= c && c <= 'z':
			buf[0] = c - 'a' + 'A'
			return 1, buf[:1], false
		}
		return 1, b[:1], true
	}
	r, n := utf8.DecodeRune(b)
	switch {
	case r == utf8.RuneError && n == 1:
		return 1, b[:1], true
	case removed(r, k):
		return n, nil, false
	}
	if folded {
		if f := fold(r); f != r {
			return n, buf[:utf8.EncodeRune(buf[:], f)], false
		}
	}
	return n, b[:n], true
}

// hasIntro is whether text holds a byte that could start an escape sequence.
func hasIntro(text []byte) bool {
	return bytes.IndexByte(text, 0x1b) >= 0 || bytes.Contains(text, []byte("\xc2\x9b")) || bytes.Contains(text, []byte("\xc2\x9d"))
}

// escCap is the most bytes of an escape sequence's body that are read: a sequence with no end by then is taken to be
// no sequence, and only its introducer goes, so a stray one never swallows the text after it.
const escCap = 256

// intro is whether b starts a terminal escape sequence: ESC, or the one-rune C1 forms U+009B (CSI) and U+009D (OSC).
func intro(b []byte) bool {
	return b[0] == 0x1b || b[0] == 0xc2 && len(b) > 1 && (b[1] == 0x9b || b[1] == 0x9d)
}

// sequence is the length of the sequence at the start of b, which intro says starts one, and whether b ended before
// the sequence did, so that more bytes could still change its length. A CSI is its parameter, intermediate and one
// final byte. ESC with intermediate bytes (0x20 to 0x2f) ends at one final byte (0x30 to 0x7e). An OSC ends at BEL or at
// ESC and a backslash (ST); a DCS, SOS, PM or APC (ESC P, X, ^, _) ends at ST alone, as a terminal reads it. A lone
// ESC is a sequence of 1. An ESC in a string form that does not begin ST cancels it, as a terminal reads it, and the
// string loses only its introducer, so the sequences inside it are read on their own. Cut short by the end of b a CSI and an intermediate form go whole and a string form loses
// only its introducer, which is what a stream's end means.
func sequence(b []byte) (n int, open bool) {
	str, bel := false, false // a string form, and whether BEL ends it
	switch {
	case b[0] == 0xc2:
		str = b[1] == 0x9d
		bel = str
	case len(b) == 1:
		return 1, true
	case b[1] == '[':
	case b[1] == ']':
		str, bel = true, true
	case b[1] == 'P' || b[1] == 'X' || b[1] == '^' || b[1] == '_':
		str = true
	case b[1] >= 0x20 && b[1] <= 0x2f:
		return intermediate(b)
	default:
		return 1, false
	}
	for j := 2; j < len(b) && j < 2+escCap; j++ {
		switch c := b[j]; {
		case bel && c == 0x07:
			return j + 1, false
		case str && c == 0x1b && j+1 < len(b):
			if b[j+1] == '\\' {
				return j + 2, false
			}
			return 2, false // an ESC that does not begin ST cancels a string, as a terminal reads it
		case !str && c >= 0x40 && c <= 0x7e:
			return j + 1, false
		case !str && (c < 0x20 || c > 0x3f):
			return j, false
		}
	}
	if str && len(b) == 2+escCap && b[len(b)-1] == 0x1b {
		return 2, true // the ESC examined last may begin the terminator
	}
	if len(b) >= 2+escCap {
		return 2, false
	}
	if str {
		return 2, true
	}
	return len(b), true
}

// intermediate is sequence for ESC and an intermediate byte at b[1]: more intermediate bytes, then one final byte. A
// byte outside both ends the sequence before it, and no final byte by the cap leaves only ESC and the first one.
func intermediate(b []byte) (n int, open bool) {
	for j := 2; j < len(b) && j < 2+escCap; j++ {
		switch c := b[j]; {
		case c >= 0x30 && c <= 0x7e:
			return j + 1, false
		case c < 0x20 || c > 0x2f:
			return j, false
		}
	}
	if len(b) >= 2+escCap {
		return 2, false
	}
	return len(b), true
}

// viewFrom is a view's start when the text's first change is at i: the bytes before it, each its own span. A view
// is never longer than its text, since folding takes no rune to a longer one, so neither slice grows again.
func viewFrom(text []byte, i int) (v []byte, at []span) {
	v, at = make([]byte, i, len(text)), make([]span, i, len(text))
	copy(v, text[:i])
	for j := range i {
		at[j] = span{j, j + 1}
	}
	return v, at
}

// span is the bytes [start, end) of the text.
type span struct{ start, end int }

// spans is every stretch of text a registered form takes, merged where they overlap or touch, in order. Each value
// is matched case-folded in each view, and its base64 forms exactly in the text and in the squashed view.
func (m *matcher) spans(text []byte) []span {
	var all []span
	seq := m.ctl || hasIntro(text)
	for k := range views {
		if k == controlView && !seq {
			continue // with no introducer in the text and in no value it is the squashed view
		}
		v, at := view(text, k, true)
		all = m.folded[k].find(all, v, at)
	}
	for _, k := range []int{rawView, squashedView, controlView} {
		if k == controlView && !seq {
			continue
		}
		v, at := view(text, k, false)
		all = m.b64[k].find(all, v, at)
	}
	return merge(all)
}

// find appends to all the text span of every match of f in v, overlapping matches included. at maps v's bytes to
// the text's; nil means v is the text.
func find(all []span, v []byte, at []span, f []byte) []span {
	for i := 0; i+len(f) <= len(v); i++ {
		j := bytes.Index(v[i:], f)
		if j < 0 {
			break
		}
		i += j
		all = append(all, textSpan(i, len(f), at))
	}
	return all
}

// merge is spans sorted, with the ones that overlap or touch made one.
func merge(spans []span) []span {
	slices.SortFunc(spans, func(a, b span) int { return a.start - b.start })
	var out []span
	for _, s := range spans {
		if n := len(out); n > 0 && s.start <= out[n-1].end {
			out[n-1].end = max(out[n-1].end, s.end)
			continue
		}
		out = append(out, s)
	}
	return out
}

// apply is text with each span replaced by Mark. The spans are in order and apart.
func apply(text []byte, spans []span) []byte {
	if len(spans) == 0 {
		return text
	}
	out := make([]byte, 0, len(text))
	at := 0
	for _, s := range spans {
		out = append(append(out, text[at:s.start]...), Mark...)
		at = s.end
	}
	return append(out, text[at:]...)
}

// Bytes is b with every registered value, in each of its forms, replaced by Mark. The result is never longer than
// b, and is b itself when nothing matched. A nil or empty Set returns b.
func (s *Set) Bytes(b []byte) []byte {
	m := s.load()
	if m == nil {
		return b
	}
	return apply(b, m.spans(b))
}

// String is t with every registered value, in each of its forms, replaced by Mark. The result is never longer than t.
func (s *Set) String(t string) string {
	if s.load() == nil {
		return t
	}
	return string(s.Bytes([]byte(t)))
}

// load is the Set's matcher, nil for a nil Set or one with no value.
func (s *Set) load() *matcher {
	if s == nil {
		return nil
	}
	if m := s.m.Load(); m != nil && len(m.entries) > 0 {
		return m
	}
	return nil
}

// Format prints the type alone, for every verb: a Set's values are never printed.
func (s *Set) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "redact.Set") //nolint:errcheck // Format returns nothing; fmt keeps a write's failure itself
}

// MarshalJSON is ErrNotEncodable: a Set's values are never written out.
func (s *Set) MarshalJSON() ([]byte, error) { return nil, ErrNotEncodable }

// MarshalText is ErrNotEncodable: a Set's values are never written out.
func (s *Set) MarshalText() ([]byte, error) { return nil, ErrNotEncodable }
