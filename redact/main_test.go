package redact

import (
	"fmt"
	"os"
	"runtime"
	"testing"

	"github.com/birdtable/go-testkit"
)

// TestMain starts the tests from an environment of their own, and after them fails the run when a Writer other
// than the one dropped on purpose was collected unclosed.
func TestMain(m *testing.M) {
	code, err := testkit.Main(m)
	if err != nil {
		fmt.Fprintln(os.Stderr, err) //nolint:forbidigo // TestMain has no t to report to
	}
	for i := 0; i < 100 && Unclosed() < leakedOnPurpose.Load(); i++ {
		runtime.GC()
		runtime.Gosched()
	}
	if code == 0 && Unclosed() != leakedOnPurpose.Load() {
		fmt.Fprintf(os.Stderr, "redact: %d Writers collected unclosed, %d on purpose\n", Unclosed(), leakedOnPurpose.Load()) //nolint:forbidigo // TestMain has no t to report to
		code = 1
	}
	os.Exit(code)
}

// What it costs when this fails: a test reads or writes the person's own home, temp folder or
// settings, or runs with an agent's or git's variables, and passes or fails on what the machine holds.
func TestTheTestsRunInAnEnvironmentOfTheirOwn(t *testing.T) {
	t.Parallel()
	testkit.Isolated(t)
}
