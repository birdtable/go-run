package main

import (
	"os"
	"testing"
)

// TestHooksHoldsPrePushAlone holds hooks/ to pre-push and nothing else: the one hook the hooks task installs. A
// clone whose core.hooksPath names the tracked hooks/ runs the hooks of whatever tree it has checked out, so a
// branch that adds a post-checkout, a post-merge or any other hook there runs it on the machine of whoever checks
// it out, merges it or rebases onto it.
//
// What it costs when this fails: a pull request that adds a hook is red here, on CI, before anyone takes it into a
// clone. Without the check it is a review's eye alone that keeps the hook from running.
func TestHooksHoldsPrePushAlone(t *testing.T) {
	t.Parallel()
	entries, err := os.ReadDir("../../hooks")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if len(names) != 1 || names[0] != "pre-push" || !entries[0].Type().IsRegular() {
		t.Errorf("hooks/ holds %q; it holds the file pre-push alone", names)
	}
}
