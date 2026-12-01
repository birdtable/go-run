package main

import (
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestHooksHoldsPrePushAlone holds hooks/ to pre-push and nothing else: the one hook that hatch hook arm installs
// from origin/main. A hook that git runs at a checkout, a merge or a rebase would run in an armed clone too, once it
// reached main.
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
		t.Errorf("hooks/ holds %q, beside or in place of the regular file pre-push; it holds that file alone", strays)
	}
	if len(entries) == 0 {
		t.Error("hooks/ is empty; it holds the regular file pre-push")
	}
}

// TestPrePushRunsTheArmedHatchsLeakTier holds the commands of hooks/pre-push, line for line: the installed hatch
// proves the clone armed, then runs its own leak tier and its gofmt check. A line that runs go, a task or a file of the work tree would
// let the pushed branch choose its own check.
func TestPrePushRunsTheArmedHatchsLeakTier(t *testing.T) {
	t.Parallel()
	body, err := os.ReadFile("../../hooks/pre-push")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, line := range strings.Split(string(body), "\n") {
		if line != "" && !strings.HasPrefix(line, "#") {
			got = append(got, line)
		}
	}
	want := []string{
		`set -eu`,
		`cd "$(git rev-parse --show-toplevel)"`,
		`d=$(cd "$(dirname "$0")" && pwd)`,
		`h="$d/hatch"`,
		`env -u GIT_DIR -u GIT_WORK_TREE -u GIT_COMMON_DIR -u GIT_INDEX_FILE "$h" hook armed >&2 || {`,
		`  echo "pre-push: this clone is not armed with origin/main's hooks and pin, so the push is not checked: refused. Run: go tool -modfile=tools/task.mod task hooks" >&2`,
		`  exit 2`,
		`}`,
		`exec "$h" hook pre-push "$@" \`,
		`  --sources hooks/pre-push,tools/hatch.mod,tools/hatch.sum \`,
		`  --keep HATCH_ALLOW_HOOKS,GRAGAS_NAMES_FILE \`,
		`  --timeout 100s \`,
		`  -- sh -c '"$0" leak --names-list-env GRAGAS_NAMES_FILE && exec "$0" fmt' "$h"`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("hooks/pre-push runs\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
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
