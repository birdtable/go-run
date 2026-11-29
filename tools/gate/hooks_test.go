package main

import (
	"io/fs"
	"os"
	"testing"
)

// TestHooksHoldsPrePushAlone holds hooks/ to pre-push and nothing else: the one hook the hooks task installs. A
// clone whose core.hooksPath names the tracked hooks/ runs the hooks of whatever tree it has checked out, so a
// branch that adds a post-checkout, a post-merge or any other hook there runs it on the machine of whoever checks
// it out, merges it or rebases onto it.
//
// What it costs when this fails: a hook added to hooks/ reaches main on a review's eye alone. The check keeps it
// off main; it does not protect a clone that checks out such a branch, which CONTRIBUTING covers.
func TestHooksHoldsPrePushAlone(t *testing.T) {
	t.Parallel()
	entries, err := os.ReadDir("../../hooks")
	if err != nil {
		t.Fatal(err)
	}
	if strays := strays(entries); len(strays) > 0 {
		t.Errorf("hooks/ holds %q, beside or in place of the regular file pre-push; it holds that file alone", strays)
	}
	if len(entries) == 0 {
		t.Error("hooks/ is empty; it holds the regular file pre-push")
	}
}

// strays is each entry of hooks/ that is not the regular file pre-push, with its type when it is not a regular file.
func strays(entries []os.DirEntry) []string {
	var out []string
	for _, e := range entries {
		kind := ""
		switch t := e.Type(); {
		case t.IsRegular():
		case t&fs.ModeSymlink != 0:
			kind = " (link)"
		case t.IsDir():
			kind = " (folder)"
		default:
			kind = " (" + t.String() + ")"
		}
		if e.Name() != "pre-push" || kind != "" {
			out = append(out, e.Name()+kind)
		}
	}
	return out
}
