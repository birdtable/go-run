package shape

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"testing"
)

// ceiling is the most rules the package ships. A rule past it is a new ticket ruled first, never a pull
// request's addition, and each rule names a gitleaks rule id (the README lists them).
const ceiling = 12

// rep is n copies of the one-letter string c: the way a test builds a token without writing one down.
func rep(c string, n int) string { return strings.Repeat(c, n) }

// hits is, for each shipped rule, a text it must take out whole and a near miss it must leave as it is.
func hits() map[string][2]string {
	key := "-----BEGIN " + "RSA PRIVATE KEY-----\n" + rep("QUJD", 20) + "\n-----END " + "RSA PRIVATE KEY-----"
	return map[string][2]string{
		"private-key":             {key, "-----BEGIN " + "RSA PRIVATE KEY-----\n" + rep("QUJD", 20)},
		"anthropic-api-key":       {"sk-ant-api03-" + rep("a", 93) + "AA", "sk-ant-api03-" + rep("a", 12)},
		"github-pat":              {"ghp_" + rep("a1", 18), "ghp_" + rep("a1", 17) + "a"},
		"github-fine-grained-pat": {"github_pat_" + rep("A", 82), "github_pat_" + rep("A", 81)},
		"aws-access-token":        {"AKIA" + rep("A7", 8), "AKIA" + rep("A7", 7) + "A"},
		"slack-bot-token":         {"xo" + "xb-" + rep("1", 10) + "-" + rep("2", 13) + "-" + rep("a", 12), "xo" + "xb-123-456"},
		"openai-api-key":          {"sk-" + rep("a", 20) + "T3BlbkFJ" + rep("b", 20), "sk-" + rep("a", 19) + "T3BlbkFJ" + rep("b", 20)},
		"jwt":                     {"ey" + rep("A", 20) + ".ey" + rep("B", 20) + "." + rep("c", 12), "ey" + rep("A", 20) + ".notatoken"},
		"generic-api-key":         {"api_key=" + "abcdefghijklmnop", "api_key=short"},
	}
}

func common(t *testing.T) Rules {
	t.Helper()
	r, err := New(Common()...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Each of the nine shipped rules takes its shape out, with its own id as the mark and a key= prefix kept for
// the generic one, and leaves a near miss as it was.
//
// What it costs when this fails: a secret of a known shape goes through into a log line, or ordinary text is
// marked and a reader cannot see what the program said.
func TestEachShippedRuleTakesItsShapeOutAndLeavesANearMissAlone(t *testing.T) {
	t.Parallel()
	r := common(t)
	ran := 0
	for id, c := range hits() {
		ran++
		want := "see [redacted: " + id + "] ok"
		if id == "generic-api-key" {
			want = "see api_key=[redacted: " + id + "] ok"
		}
		if got := r.String("see " + c[0] + " ok"); got != want {
			t.Errorf("%s: the shape came out as %q, want %q", id, got, want)
		}
		if got := r.String("see " + c[1] + " ok"); got != "see "+c[1]+" ok" {
			t.Errorf("%s: the near miss came out as %q, want it as it was", id, got)
		}
		if got := string(r.Bytes([]byte("see " + c[0] + " ok"))); got != want {
			t.Errorf("%s: Bytes gave %q, want %q", id, got, want)
		}
	}
	if ran != len(Common()) {
		t.Fatalf("checked %d rules, Common has %d", ran, len(Common()))
	}
}

// Two shapes in one line each come out under their own id, the generic rule keeps the key, and a $ in a caller's
// id is written as it is.
//
// What it costs when this fails: a line with two secrets keeps one of them, loses the key name a reader needs, or
// has a stretch of the secret written back where the id belongs.
func TestTwoShapesInOneLineAreEachMarkedUnderTheirOwnID(t *testing.T) {
	t.Parallel()
	r := common(t)
	in := "see ghp_" + rep("x", 36) + " and AKIA" + rep("A", 16) + " token=" + rep("z", 20)
	want := "see [redacted: github-pat] and [redacted: aws-access-token] token=[redacted: generic-api-key]"
	if got := r.String(in); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	dollar, err := New(Rule{ID: "a$0", Pattern: regexp.MustCompile(`(k=)v+`), Keep: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := dollar.String("k=vvv"); got != "k=[redacted: a$0]" {
		t.Errorf("an id with a $ came out as %q", got)
	}
}

// New refuses no rules, a blank ID, a repeated ID, a nil Pattern and a Keep past the pattern's submatches, each
// as ErrInvalid with the rule named, and takes a Keep of 0 and of the last submatch.
//
// What it costs when this fails: a program thinks its secrets are covered by a rule that never runs, or one
// that panics on the first line it meets.
func TestNewRefusesARuleThatCouldNeverWork(t *testing.T) {
	t.Parallel()
	one := regexp.MustCompile(`(a)b`)
	for _, c := range []struct {
		name  string
		rules []Rule
		has   string
	}{
		{"none", nil, "no rules"},
		{"blank", []Rule{{ID: " ", Pattern: one}}, "blank ID"},
		{"twice", []Rule{{ID: "x", Pattern: one}, {ID: "x", Pattern: one}}, `rule "x"`},
		{"nil", []Rule{{ID: "x"}}, "Pattern is nil"},
		{"keep", []Rule{{ID: "x", Pattern: one, Keep: 2}}, "Keep 2"},
		{"negative", []Rule{{ID: "x", Pattern: one, Keep: -1}}, "Keep -1"},
	} {
		_, err := New(c.rules...)
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.has) {
			t.Errorf("%s: err is %v, want ErrInvalid naming %q", c.name, err, c.has)
		}
	}
	if _, err := New(Rule{ID: "x", Pattern: one, Keep: 1}, Rule{ID: "y", Pattern: one}); err != nil {
		t.Errorf("a Keep of 1 on one submatch is refused: %v", err)
	}
}

// ReplaceAttr redacts a string value and the text of an error or a string held as any, and leaves every other
// kind as it came.
//
// What it costs when this fails: a slog handler writes a secret through an error's text, or changes an
// attribute that holds none.
func TestReplaceAttrRedactsTextAndNothingElse(t *testing.T) {
	t.Parallel()
	r := common(t)
	secret := "key=" + rep("q", 16)
	for _, c := range []struct {
		name string
		in   slog.Attr
		want string
	}{
		{"string", slog.String("msg", secret), "key=[redacted: generic-api-key]"},
		{"any string", slog.Any("msg", secret), "key=[redacted: generic-api-key]"},
		{"error", slog.Any("err", errors.New(secret)), "key=[redacted: generic-api-key]"},
		{"int", slog.Int("n", 7), "7"},
	} {
		if got := r.ReplaceAttr(nil, c.in).Value.String(); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// Rules over text with no match gives the text back, and the zero Rules changes nothing.
//
// What it costs when this fails: ordinary log text is altered, or a program that builds no rules writes
// something other than what it was given.
func TestTextWithNoMatchComesBackAsItWas(t *testing.T) {
	t.Parallel()
	text := "deploy --env prod, step 4 of 9, bytes 1024"
	if got := common(t).String(text); got != text {
		t.Errorf("got %q", got)
	}
	var zero Rules
	if got := zero.String(text); got != text || !bytes.Equal(zero.Bytes([]byte(text)), []byte(text)) {
		t.Errorf("the zero Rules changed the text to %q", got)
	}
}

// The table holds at most the ceiling, each rule is named by a gitleaks-style id, the README lists each id, and
// Common returns a new slice each time.
//
// What it costs when this fails: the package grows a rule set nobody ruled on, or ships a rule the README does
// not name.
func TestTheTableHoldsAtMostTwelveRulesEachNamedInTheREADME(t *testing.T) {
	t.Parallel()
	if n := len(Common()); n > ceiling || ceiling != 12 {
		t.Errorf("the table holds %d rules and the ceiling is %d, want at most 12", n, ceiling)
	}
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	id := regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	a, b := Common(), Common()
	if &a[0] == &b[0] {
		t.Error("Common gave the same slice twice, want a new one each call")
	}
	for _, r := range a {
		if !id.MatchString(r.ID) || !bytes.Contains(readme, []byte("`"+r.ID+"`")) {
			t.Errorf("rule %q is not a gitleaks-style id the README lists in backticks", r.ID)
		}
	}
}

// One String call over 64 KiB of text with no match copies nothing: its allocations are a few, not one per
// line or per rule match, and RE2 reads the text once for each rule.
//
// What it costs when this fails: a hook that has two seconds to record spends them scrubbing, since a rule
// started allocating for each stretch it looked at.
func TestAScrubOfTextWithNoMatchAllocatesAFewTimes(t *testing.T) { //nolint:paralleltest // serial: AllocsPerRun panics while another test runs in parallel
	r := common(t)
	text := strings.Repeat("deploy --env prod, step 4 of 9, bytes 1024\n", 1<<16/43)
	if got := r.String(text); got != text {
		t.Fatal("the clean text changed")
	}
	if n := testing.AllocsPerRun(1, func() { _ = r.String(text) }); n > allocBound {
		t.Errorf("a scrub of clean text allocates %v times, want at most %d", n, allocBound)
	}
}

// The generic rule takes a value after a quoted key, as slog's JSON handler and most tool output write it,
// keeps the key and its quote, and leaves a quoted key with a short value alone.
//
// What it costs when this fails: a token in a JSON log line goes through, since the quote after the key
// sat between the name and the colon.
func TestTheGenericRuleTakesTheValueAfterAQuotedKey(t *testing.T) {
	t.Parallel()
	r := common(t)
	for in, want := range map[string]string{
		`{"token": "abcdefghijklmnopqrstuv"}`:   `{"token": "[redacted: generic-api-key]"}`,
		`{'password':'abcdefghijklmnopqrstuv'}`: `{'password':'[redacted: generic-api-key]'}`,
		`{"token": "short"}`:                    `{"token": "short"}`,
	} {
		if got := r.String(in); got != want {
			t.Errorf("%s: came out as %q, want %q", in, got, want)
		}
	}
}
