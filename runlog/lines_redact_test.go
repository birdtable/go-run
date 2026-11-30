package runlog

import (
	"bytes"
	jsonv1 "encoding/json"
	"strings"
	"testing"

	"github.com/birdtable/go-run/redact"
)

// lineValue is a value the tests below add to a Set after the log held it.
const lineValue = "Qv7-tr0ut.k3y"

// A log written with no Redact, or before a value was added, is compacted with the value out of every kept line, the
// record lines and the entry lines, and each line is valid JSON, no longer than before, and reads back as the runs it
// kept. With no Redact the method writes what the function does.
//
// What it costs when this fails: a value added to the Set after a run was logged stays in the file through every
// compaction, so the one chance to clean a log up leaves the value in it.
func TestCompactionScrubsEveryKeptLineWithTheSetAsItIsThen(t *testing.T) {
	t.Parallel()
	l := logIn(t)
	a := begin(t, l, []string{"deploy", "--token=" + lineValue}, map[string]any{"key " + lineValue: "v", "n": 1})
	a.Entry(map[string]string{"auth": "Bearer " + strings.ToUpper(lineValue)})
	a.Change("wrote " + lineValue)
	b := begin(t, l, []string{"other"}, nil)
	b.Entry("an entry " + lineValue)
	if err := a.Finish(0, "done", "used "+lineValue); err != nil {
		t.Fatal(err)
	}
	if err := b.Finish(0, "done", ""); err != nil {
		t.Fatal(err)
	}
	runs, err := l.Read(t.Context())
	if err != nil || len(runs) != 2 {
		t.Fatalf("read %+v, %v", runs, err)
	}
	plain, _, err := Lines(runs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if same, _, err := l.Lines(runs, nil); err != nil || !bytes.Equal(same, plain) {
		t.Errorf("with no Redact the method wrote other lines (%v)", err)
	}
	s := redact.NewSet(0)
	if err := s.Add(lineValue); err != nil {
		t.Fatal(err)
	}
	l.Redact = s
	lines, dropped, err := l.Lines(runs, func(r Record) bool { return true })
	if err != nil || dropped != nil {
		t.Fatalf("Lines: %v, dropped %+v", err, dropped)
	}
	for _, v := range []string{lineValue, "tr0ut", "k3y", strings.ToUpper(lineValue)} {
		if bytes.Contains(lines, []byte(v)) {
			t.Errorf("the compacted log holds %q:\n%s", v, lines)
		}
	}
	if len(lines) > len(plain) || !bytes.Contains(lines, []byte(redact.Mark)) {
		t.Errorf("%d bytes from %d, mark in them: %v", len(lines), len(plain), bytes.Contains(lines, []byte(redact.Mark)))
	}
	for line := range strings.Lines(string(lines)) {
		if !jsonv1.Valid([]byte(line)) {
			t.Errorf("the line %q is not JSON", line)
		}
	}
	back, skipped, err := readFrom(t.Context(), bytes.NewReader(lines), 0)
	if err != nil || skipped != 0 || len(back) != 2 || len(back[0].Entries) != 1 || len(back[1].Entries) != 1 {
		t.Errorf("the lines read back as %+v, %d skipped, %v", back, skipped, err)
	}
}

// Two keys of one kept line that scrub to the same text, as a write refuses, are an error that names the run by its
// id and holds no value, and Lines returns no lines.
//
// What it costs when this fails: compaction drops a run, or keeps its line with the value in it, or writes a line
// with a duplicate name.
func TestCompactionRefusesALineWhoseKeysScrubAlikeAndNamesTheRun(t *testing.T) {
	t.Parallel()
	s := redact.NewSet(0)
	if err := s.Add(lineValue); err != nil {
		t.Fatal(err)
	}
	l := Log{Redact: s}
	runs := []Record{{ID: "fine"}, {ID: "dup7", Extra: map[string]jsonv1.RawMessage{lineValue: []byte(`1`), strings.ToUpper(lineValue): []byte(`2`)}}}
	lines, _, err := l.Lines(runs, nil)
	if err == nil || lines != nil || !strings.Contains(err.Error(), "dup7") || strings.Contains(err.Error(), lineValue) {
		t.Errorf("Lines gave %q and %v", lines, err)
	}
}
