package redact

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"unicode/utf8"
)

// ErrClosed is a Write or Close after Close.
var ErrClosed = errors.New("redact: the writer is closed")

// HoldCap is the most raw stream bytes a Writer holds back: the start of a value that is not yet decided, as wide as
// it is spelled, and the runes that split it. A value spelled at its widest is at most MaxLen bytes, so a held start
// fits it, however its letters are spelled. A match is written as Mark once it is whole, and only its end that could
// also start the next copy of a value stays held, so a chain of overlapping copies never grows the hold. Past it,
// the held text is written as Mark, and a value whose text runs past it may show its later characters: one split by
// whitespace or invisible runes.
const HoldCap = 64 << 10

// closeMin is the fewest view bytes of a value's start that Close marks: a 1 to 3 byte prefix of a value of at
// least MinLen is under half of it, and is written as it is.
const closeMin = 4

// unclosed is the count of Writers collected without Close.
var unclosed atomic.Int64 //nolint:gochecknoglobals // a Writer collected unclosed is counted process-wide, read by Unclosed

// Unclosed is how many Writers have been collected by the garbage collector without Close. Their held text was
// never written. A program's tests check that it stays 0.
func Unclosed() int64 { return unclosed.Load() }

// Writer scrubs a stream with a Set and writes it on. It holds back the end of what it was given only while that end
// could be the start of a value, and writes the rest at once. It is safe for concurrent use.
type Writer struct {
	mu      sync.Mutex
	w       io.Writer
	s       *Set
	held    []byte
	masked  int      // the length of held's start that is inside a match whose Mark is already written
	joined  bool     // what was written ends in a Mark that reaches held's start, so a match there joins it
	m       *matcher // the matcher the tracks were read for; a new one starts them again
	tracks  [7]track // the views of held, kept as it grows
	scanned int      // the view bytes searched so far, which a test reads to bound the work
	err     error
	closed  *atomic.Bool // apart from the Writer, so the cleanup that reads it does not keep the Writer alive
}

// NewWriter is a Writer that scrubs with s and writes to w. Close it: only Close writes the held end of the stream.
func NewWriter(w io.Writer, s *Set) *Writer {
	closed := new(atomic.Bool)
	x := &Writer{w: w, s: s, closed: closed}
	runtime.AddCleanup(x, func(c *atomic.Bool) {
		if !c.Load() {
			unclosed.Add(1)
		}
	}, closed)
	return x
}

// Write takes p, scrubs it with what came before, and writes on all that can no longer be part of a value. It
// returns len(p) unless the underlying writer failed, and that failure is returned by every later call.
func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed.Load() {
		return 0, ErrClosed
	}
	if w.err != nil {
		return 0, w.err
	}
	w.held = append(w.held, p...)
	if err := w.emit(); err != nil {
		return 0, err
	}
	return len(p), nil
}

// emit writes the scrubbed text before the hold and keeps the rest. A match that runs into the hold is written as
// Mark up to the hold, and the held part of it is kept as masked, so its Mark is not written again and its text is
// never written: a chain of overlapping matches comes out as one Mark, however long it runs.
func (w *Writer) emit() error {
	buf := w.held
	cut := len(buf) - partialRune(buf)
	var spans []span
	if m := w.s.load(); m != nil {
		var stable int
		spans, stable = w.scan(m, false)
		cut, _ = w.hold(m, stable)
	} else {
		w.m = nil
	}
	spans = w.withMasked(spans)
	masked := 0
	out := before(spans, cut)
	if n := len(out); n < len(spans) && spans[n].start <= cut {
		masked = spans[n].end - cut // a match runs into the hold: its Mark is written now, its held part kept masked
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
	if cut > 0 {
		for i := range w.tracks {
			w.tracks[i].drop(cut)
		}
		w.held = append(w.held[:0], buf[cut:]...)
	}
	w.masked, w.joined = masked, joined
	return nil
}

// withMasked is spans with the held text's masked start added to them.
func (w *Writer) withMasked(spans []span) []span {
	if w.masked == 0 {
		return spans
	}
	return merge(append(spans, span{0, w.masked}))
}

// apply is text with each span replaced by Mark, but for a span at the held text's start that joins the Mark
// written already.
func (w *Writer) apply(text []byte, spans []span) []byte {
	if w.joined && len(spans) > 0 && spans[0].start == 0 {
		return apply(text[spans[0].end:], shift(spans[1:], spans[0].end))
	}
	return apply(text, spans)
}

// shift is spans moved back by n bytes.
func shift(spans []span, n int) []span {
	out := make([]span, len(spans))
	for i, s := range spans {
		out[i] = span{s.start - n, s.end - n}
	}
	return out
}

// write writes b to the underlying writer, and keeps its failure.
func (w *Writer) write(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	if _, err := w.w.Write(b); err != nil {
		w.err = err
		return err
	}
	return nil
}

// Flush calls the underlying writer's Flush, when it has one. All the text that can no longer be part of a value
// was written by Write already; the held end stays held, so a value split across a Flush is still caught.
func (w *Writer) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil {
		return w.err
	}
	if f, ok := w.w.(interface{ Flush() error }); ok {
		return f.Flush()
	}
	return nil
}

// Close writes the held end of the stream, scrubbed. A held start of a value of 4 bytes or more, once its
// whitespace, controls and invisible runes are taken out, is written as Mark; a start of 1 to 3 bytes is written as
// it is. Close does not close the underlying writer. A second Close is ErrClosed.
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed.Swap(true) {
		return ErrClosed
	}
	if w.err != nil {
		return w.err
	}
	buf := w.held
	var spans []span
	if m := w.s.load(); m != nil {
		var stable int
		spans, stable = w.scan(m, true)
		if at, n := w.hold(m, stable); n >= closeMin {
			spans = merge(append(spans, span{at, len(buf)}))
		}
	}
	text := w.apply(buf, w.withMasked(spans))
	w.held, w.masked, w.joined = nil, 0, false
	return w.write(text)
}

// track is one view of the held text, kept as the text grows, so a Write reads only its new text and searches only
// the end of the view. A Writer keeps the five a scrub searches: three case-folded and the raw and squashed views
// exact, for base64.
type track struct {
	k      int
	folded bool
	v      []byte // the view of text[:done]
	at     []span // v's bytes to the text's; nil while v is the text's own start
	done   int    // the text bytes read into v for good
	seen   int    // the length of v searched through
	hits   []span // the matches in text[:done], merged, in text offsets
}

func newTracks() [7]track {
	return [7]track{{k: rawView, folded: true}, {k: visibleView, folded: true}, {k: squashedView, folded: true},
		{k: controlView, folded: true}, {k: rawView}, {k: squashedView}, {k: controlView}}
}

// read adds the text from done on to the view, as far as the view is the same however much text follows: it stops
// before a rune cut by the end of the text, and, in the squashed view, goes past a sequence that more bytes could
// still change only to search, and then takes it back. It returns the lengths of v and at, and the text offset, that
// are final. final reads the end of a stream as it is.
func (t *track) read(text []byte, final bool) (cv, ca, done int) {
	var buf [utf8.UTFMax]byte
	cv, done = 0, -1
	i := t.done
	for i < len(text) {
		rest := text[i:]
		if !final {
			if rest[0] >= utf8.RuneSelf && !utf8.FullRune(rest) {
				break
			}
			if done < 0 && t.k == squashedView && openAt(rest) {
				cv, ca, done = len(t.v), t.atLen(), i
			}
		}
		n, out, same := next(rest, t.k, t.folded, &buf)
		t.add(out, i, n, same, len(text))
		i += n
	}
	if done < 0 {
		cv, ca, done = len(t.v), t.atLen(), i
	}
	return cv, ca, done
}

// add appends the view bytes out of the rune of n bytes at text offset i, which are its own when same.
func (t *track) add(out []byte, i, n int, same bool, size int) {
	if t.at == nil && !same {
		t.at = make([]span, len(t.v), cap(t.v)+size-i)
		for j := range t.at {
			t.at[j] = span{j, j + 1}
		}
	}
	t.v = append(t.v, out...)
	if t.at != nil {
		for range out {
			t.at = append(t.at, span{i, i + n})
		}
	}
}

// openAt is whether b starts a sequence that more bytes could still change.
func openAt(b []byte) bool {
	if !intro(b) {
		return false
	}
	_, open := sequence(b)
	return open
}

// atLen is the length of at, -1 while it is nil.
func (t *track) atLen() int {
	if t.at == nil {
		return -1
	}
	return len(t.at)
}

// scan reads text into the view and returns the spans of the matches of x in it. It searches only from reach bytes
// before where the last scan ended: a match that began earlier was found then, and is kept.
func (t *track) scan(x *index, text []byte, final bool, scanned *int) []span {
	cv, ca, done := t.read(text, final)
	s := max(0, t.seen-x.reach)
	var at []span
	if t.at != nil {
		at = t.at[s:]
	}
	*scanned += len(t.v) - s
	found := x.find(nil, t.v[s:], at)
	if t.at == nil {
		for i := range found {
			found[i].start, found[i].end = found[i].start+s, found[i].end+s
		}
	}
	t.v, t.seen, t.done = t.v[:cv], cv, done
	if ca < 0 {
		t.at = nil
	} else {
		t.at = t.at[:ca]
	}
	for _, f := range found {
		if f.end <= done { // a match that runs into a sequence still open is read when it is decided, not before
			t.hits = append(t.hits, f)
		}
	}
	t.hits = merge(t.hits)
	return t.hits
}

// drop forgets the text before cut, which was written. A cut past what was read starts the view again.
func (t *track) drop(cut int) {
	if cut > t.done {
		*t = track{k: t.k, folded: t.folded}
		return
	}
	j := cut
	if t.at != nil {
		j = sort.Search(len(t.at), func(i int) bool { return t.at[i].start >= cut })
		t.at = t.at[j:]
		for i := range t.at {
			t.at[i] = span{t.at[i].start - cut, t.at[i].end - cut}
		}
	}
	t.v, t.done, t.seen = t.v[j:], t.done-cut, t.seen-j
	hits := t.hits[:0]
	for _, h := range t.hits {
		if h.end > cut {
			hits = append(hits, span{max(h.start-cut, 0), h.end - cut})
		}
	}
	t.hits = hits
}

// scan is every span of held text a form of m takes, and how far the views are final, as the least text offset they
// are read to. A Set that changed since the last scan starts the views again.
func (w *Writer) scan(m *matcher, final bool) (spans []span, stable int) {
	if w.m != m {
		w.m, w.tracks = m, newTracks()
	}
	stable = len(w.held)
	for i := range w.tracks {
		t := &w.tracks[i]
		x := m.b64[t.k]
		if t.folded {
			x = m.folded[t.k]
		}
		spans = append(spans, t.scan(x, w.held, final, &w.scanned)...)
		stable = min(stable, t.done)
	}
	return merge(spans), stable
}

// hold is where in the held text, up to stable, the earliest end that is the start of a form, and not the whole of
// it, begins, as the views see it, and the longest such start's length in its view. The raw and visible views count too: a squashed
// view reads an escape sequence whole, and may take a letter of a value that the text as written starts with. With no such end it is
// stable and 0.
func (w *Writer) hold(m *matcher, stable int) (at, n int) {
	at = stable
	for i := range w.tracks {
		t := &w.tracks[i]
		l := 0
		for _, e := range m.entries {
			if t.folded {
				l = max(l, startAtEnd(t.v, e.folded[t.k]))
				continue
			}
			for _, f := range e.b64 {
				l = max(l, startAtEnd(t.v, f))
			}
		}
		if l == 0 {
			continue
		}
		n = max(n, l)
		if t.at == nil {
			at = min(at, len(t.v)-l)
		} else {
			at = min(at, t.at[len(t.v)-l].start)
		}
	}
	return at, n
}

// startAtEnd is the length of the longest end of v that is a start of f, and not the whole of it.
func startAtEnd(v, f []byte) int {
	if len(v) == 0 {
		return 0
	}
	last := v[len(v)-1]
	for l := min(len(f)-1, len(v)); l > 0; l-- {
		i := bytes.LastIndexByte(f[:l], last) // only a start of f that ends in the last byte of v can end v
		if i < 0 {
			return 0
		}
		l = i + 1
		if bytes.HasSuffix(v, f[:l]) {
			return l
		}
	}
	return 0
}

// before is the spans that end at or before cut.
func before(spans []span, cut int) []span {
	for i, s := range spans {
		if s.end > cut {
			return spans[:i]
		}
	}
	return spans
}

// partialRune is the length of the incomplete UTF-8 rune at the end of b, 0 when there is none.
func partialRune(b []byte) int {
	for i := 1; i <= utf8.UTFMax-1 && i <= len(b); i++ {
		if utf8.RuneStart(b[len(b)-i]) {
			if utf8.FullRune(b[len(b)-i:]) {
				return 0
			}
			return i
		}
	}
	return 0
}

// Format prints the type alone, for every verb: the text a Writer holds, which can be a whole value, is never printed.
func (w *Writer) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "redact.Writer") //nolint:errcheck // Format returns nothing; fmt keeps a write's failure itself
}
