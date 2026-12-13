package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"slices"
	"testing"
)

// hookFiles are the files of hooks/: the one hook git runs, which is hatch's own shim, and pre-push-tier, which
// stays as main has it until the commit that deletes it.
var hookFiles = []string{"pre-push", "pre-push-tier"}

// shimSum is the sha256 of the shim of the hatch that tools/hatch.mod pins (v0.19.3), what `hatch hook shim`
// prints: hooks/pre-push is those bytes and no others. The shim runs the pinned hatch itself, so what a push
// checks changes by moving the pin; moving it to a hatch whose shim differs moves this sum and hooks/pre-push in
// the same commit.
const shimSum = "a8ce21b0bc10b03e761dc07300efbdcf3705c892cf6a90e576c08858178dd4ea"

// TestHooksHoldsPrePushAlone holds hooks/ to hookFiles and nothing else. pre-push is the one hook git runs of
// those hatch hook arm installs from origin/main. A hook that git runs at a checkout, a merge or a rebase would
// run in an armed clone too, once it reached main.
//
// What it costs when this fails: a hook added to hooks/ reaches main on a review's eye alone. The check keeps it
// off main.
func TestHooksHoldsPrePushAlone(t *testing.T) {
	t.Parallel()
	entries, err := os.ReadDir("../../hooks")
	if err != nil {
		t.Fatal(err)
	}
	if strays := strays(entries); len(strays) > 0 {
		t.Errorf("hooks/ holds %q, beside or in place of the regular files %q; it holds those alone", strays, hookFiles)
	}
	if len(entries) != len(hookFiles) {
		t.Errorf("hooks/ holds %d entries; it holds the regular files %q", len(entries), hookFiles)
	}
}

// TestPrePushIsHatchsShimByteForByte holds hooks/pre-push to the shim of the pinned hatch. A line of its own
// would let the pushed branch choose its own check; the shim reads only tools/hatch.mod, which it holds to
// releases of github.com/birdtable modules before go builds any of them.
func TestPrePushIsHatchsShimByteForByte(t *testing.T) {
	t.Parallel()
	body, err := os.ReadFile("../../hooks/pre-push")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	if got := hex.EncodeToString(sum[:]); got != shimSum {
		t.Errorf("hooks/pre-push has sha256 %s; want hatch's shim, %s", got, shimSum)
	}
}

// strays is each entry of hooks/ that is not a regular file of hookFiles, with its type when it is not a regular file.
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
		if !slices.Contains(hookFiles, e.Name()) || kind != "" {
			out = append(out, e.Name()+kind)
		}
	}
	return out
}
