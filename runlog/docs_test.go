package runlog

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// noRefs matches what a reader of the package's docs has no use for: an issue or pull request number,
// a rule id such as G3 or cli.config.3, or a design document's number.
var noRefs = regexp.MustCompile(`#[0-9]+|\bG[0-9]+\b|\b[a-z]+\.[a-z]+\.[0-9]+\b|\bdesign [0-9]{3}\b`)

// The README and the package's Go files name no issue, rule or design number, and the planted lines
// with one are each found.
//
// What it costs when this fails: a stranger reading the package's docs meets a reference to a tracker
// or a rulebook they cannot open, in place of what the package does.
func TestTheDocsNameNoIssueRuleOrDesignNumber(t *testing.T) {
	t.Parallel()
	read := 0
	for _, name := range []string{"README.md", "run.go", "log.go", "find.go", "os_other.go", "os_windows.go"} {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		read++
		if m := noRefs.FindAll(b, -1); len(m) != 0 {
			t.Errorf("%s names %q", name, m)
		}
	}
	planted := 0
	for _, line := range []string{"as proj#107 says", "the rule (G3)", "read in the config package (cli.config.3)", "design 001 has it"} {
		planted++
		if !noRefs.MatchString(line) {
			t.Errorf("the planted line %q is not found", line)
		}
	}
	if read != 6 || planted != 4 || noRefs.MatchString("a record of version 3, 16 hex characters, mode 0600") {
		t.Fatalf("read %d files and %d planted lines, or a plain line was found", read, planted)
	}
}

// between is the text of s after the first from and before the next to.
func between(t *testing.T, s, from, to string) string {
	t.Helper()
	_, after, opened := strings.Cut(s, from)
	got, _, closed := strings.Cut(after, to)
	if !opened || !closed {
		t.Fatalf("nothing between %q and %q", from, to)
	}
	return got
}

// The first Go block of the root README is the body of Example_quickStart in quickstart_test.go, and the first
// text block is what that example prints.
//
// What it costs when this fails: the README's quick start is code nobody builds, and a reader who copies it meets
// an error before the first run.
func TestTheReadmeQuickStartIsThisExample(t *testing.T) {
	t.Parallel()
	readme, err := os.ReadFile(filepath.Join("..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile("quickstart_test.go")
	if err != nil {
		t.Fatal(err)
	}
	_, quick, ok := strings.Cut(string(readme), "## Quick start")
	if !ok {
		t.Fatal("the README has no Quick start")
	}
	body := between(t, string(file), "func Example_quickStart() {\n", "\t// Output: ")
	want := strings.ReplaceAll(strings.TrimPrefix(body, "\t"), "\n\t", "\n")
	if got := between(t, quick, "```go\n", "```"); got != want {
		t.Errorf("the README's quick start and Example_quickStart differ:\n--- README\n%s\n--- example\n%s", got, want)
	}
	printed := between(t, string(file), "\t// Output: ", "\n") + "\n"
	if got := between(t, quick, "```text\n", "```"); got != printed {
		t.Errorf("the README shows %q, the example prints %q", got, printed)
	}
}

// The second Go block of the root README is the body of ExampleSet in the redact package, and the second text block is
// what that example prints.
//
// What it costs when this fails: the README shows a redaction that no test runs, and a reader trusts a mark that the
// package may not write.
func TestTheReadmeRedactBlockIsExampleSet(t *testing.T) {
	t.Parallel()
	readme, err := os.ReadFile(filepath.Join("..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(filepath.Join("..", "redact", "example_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(between(t, string(readme), "## Quick start", "\n## "), "```text\n")
	if !ok {
		t.Fatal("the Quick start has no text block")
	}
	body := between(t, string(file), "func ExampleSet() {\n", "\t// Output:\n")
	want := strings.ReplaceAll(strings.TrimPrefix(body, "\t"), "\n\t", "\n")
	if got := between(t, rest, "```go\n", "```"); got != want {
		t.Errorf("the README's redact block and ExampleSet differ:\n--- README\n%s\n--- example\n%s", got, want)
	}
	comments := between(t, string(file), "\t// Output:\n", "}\n")
	printed := strings.ReplaceAll(strings.TrimPrefix(comments, "\t// "), "\n\t// ", "\n")
	if got := between(t, rest, "```text\n", "```"); got != printed {
		t.Errorf("the README shows %q, ExampleSet prints %q", got, printed)
	}
}
