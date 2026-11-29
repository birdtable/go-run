package runlog

import (
	jsonv1 "encoding/json"
	"strings"
	"testing"

	"github.com/birdtable/go-run/redact"
)

// A Log with Redact writes no registered value: not in argv, an extra key or value, an entry's value, a value the
// JSON escapes, or a number. Each line stays valid JSON, reads back, and a log with no value in it is as before.
//
// What it costs when this fails: a program that registers its secrets still finds them in its run log, or a
// scrubbed line breaks the log for every reader.
func TestALogWithRedactWritesNoRegisteredValue(t *testing.T) {
	t.Parallel()
	const (
		planted = "Qv7-tr0ut.k3y"
		escaped = "<tr0ut&k3y>\"x"
		number  = "8675309123"
	)
	s := redact.NewSet(0)
	for _, v := range []string{planted, escaped, number} {
		if err := s.Add(v); err != nil {
			t.Fatal(err)
		}
	}
	plain := fixedLog(t)
	l := plain
	l.Redact = s
	h := begin(t, l, []string{"deploy", "--token=" + planted}, map[string]any{
		"key " + planted: "v",
		"note":           "with " + escaped + " in it",
		"pin":            8675309123,
	})
	h.Entry(map[string]string{"auth": "Bearer " + strings.ToUpper(planted)})
	if err := h.Finish(0, "done", ""); err != nil {
		t.Fatal(err)
	}
	file := fileOf(t, l)
	for _, v := range []string{planted, "tr0ut", "k3y", number, strings.ToUpper(planted)} {
		if strings.Contains(file, v) {
			t.Errorf("the log holds %q:\n%s", v, file)
		}
	}
	for line := range strings.Lines(file) {
		if !jsonv1.Valid([]byte(line)) {
			t.Errorf("the line %q is not JSON", line)
		}
	}
	if runs, err := l.Read(t.Context()); err != nil || len(runs) != 1 || len(runs[0].Entries) != 1 {
		t.Errorf("read %+v, %v", runs, err)
	}
	if !strings.Contains(file, redact.Mark) {
		t.Errorf("no mark in:\n%s", file)
	}
	other := begin(t, plain, []string{"plain", "run"}, map[string]any{"n": 1})
	l2 := plain
	l2.Path += ".2"
	l2.Redact = s
	both := begin(t, l2, []string{"plain", "run"}, map[string]any{"n": 1})
	if err := other.Finish(0, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := both.Finish(0, "", ""); err != nil {
		t.Fatal(err)
	}
	if a, b := fileOf(t, l2), strings.TrimPrefix(fileOf(t, plain), file); a != b {
		t.Errorf("a line with no value changed:\n%s\nwant\n%s", a, b)
	}
}
