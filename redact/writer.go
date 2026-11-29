package redact

import (
	"bytes"
	"errors"
	"io"
	"runtime"
	"sync"
	"sync/atomic"
	"unicode/utf8"
)

// ErrClosed is a Write or Close after Close.
var ErrClosed = errors.New("redact: the writer is closed")

// HoldCap is the most raw stream bytes a Writer holds back: a value's own, as wide as it is spelled, and the runes
// that split it. A value spelled at its widest is at most MaxLen bytes, so one held match and a held start of the
// next fit it, however their letters are spelled. Past it, the held text is written as Mark, and a value whose text
// runs past it may show its later characters: one split by whitespace or invisible runes, or the last of a chain of
// overlapping copies of a value, which the hold keeps as one span.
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
	mu     sync.Mutex
	w      io.Writer
	s      *Set
	held   []byte
	err    error
	closed *atomic.Bool // apart from the Writer, so the cleanup that reads it does not keep the Writer alive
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

// emit writes the scrubbed text before the hold and keeps the rest.
func (w *Writer) emit() error {
	buf := w.held
	cut := len(buf) - partialRune(buf)
	var spans []span
	if m := w.s.load(); m != nil {
		spans = m.spans(buf)
		cut, _ = m.holdFrom(buf[:cut])
	}
	for _, s := range spans {
		if s.start < cut && cut < s.end {
			cut = s.start // a whole match runs into the hold, so it is held with it
		}
	}
	out := apply(buf[:cut], before(spans, cut))
	if len(buf)-cut > HoldCap {
		out, cut = append(out, Mark...), len(buf)
	}
	if err := w.write(out); err != nil {
		return err
	}
	w.held = append(w.held[:0], buf[cut:]...)
	return nil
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
	w.held = nil
	m := w.s.load()
	if m == nil {
		return w.write(buf)
	}
	spans := m.spans(buf)
	if at, n := m.holdFrom(buf); n >= closeMin {
		spans = merge(append(spans, span{at, len(buf)}))
	}
	return w.write(apply(buf, spans))
}

// holdFrom is where in text the earliest end that is the start of a form, and not the whole of it, begins, as
// text's squashed views see it, case-folded for the values and exact for their base64 forms, and the longest such
// start's length in its view. With no such end it is len(text) and 0.
func (m *matcher) holdFrom(text []byte) (at, n int) {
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
