package main

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// hookFiles are the files of hooks/: the one hook git runs, and the tier its runner runs by path.
var hookFiles = []string{"pre-push", "pre-push-tier"}

// TestHooksHoldsPrePushAndItsTierAlone holds hooks/ to hookFiles and nothing else. pre-push is the one hook that
// git runs of those hatch hook arm installs from origin/main. A hook that git runs at a checkout, a merge or a
// rebase would run in an armed clone too, once it reached main.
//
// What it costs when this fails: a hook added to hooks/ reaches main on a review's eye alone. The check keeps it
// off main.
func TestHooksHoldsPrePushAndItsTierAlone(t *testing.T) {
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

// TestTheHooksRunTheArmedHatchsLeakTier holds the commands of each file of hooks/, line for line: the installed
// hatch proves the clone armed, then runs its own leak tier and its gofmt check. A line that runs go, a task or a
// file of the work tree would let the pushed branch choose its own check.
func TestTheHooksRunTheArmedHatchsLeakTier(t *testing.T) {
	t.Parallel()
	for name, want := range map[string][]string{
		"pre-push": {
			`set -eu`,
			`d=$(cd "$(dirname "$0")" && pwd)`,
			`h="$d/hatch"`,
			`refuse() {`,
			`  echo "pre-push: $1, so the push is not checked: refused.${2:+ $2}" >&2`,
			`  exit 2`,
			`}`,
			`for arg in "${1:-}" "${2:-}"; do`,
			`  case "$arg" in`,
			`    -*) refuse "a remote named as a flag" ;;`,
			`  esac`,
			`done`,
			`cd "$(git rev-parse --show-toplevel)"`,
			`env -u GIT_DIR -u GIT_WORK_TREE -u GIT_COMMON_DIR -u GIT_INDEX_FILE "$h" hook armed >&2 ||`,
			`  refuse "this clone is not armed with origin/main's hooks and pin" "Run: go tool -modfile=tools/task.mod task hooks"`,
			`exec "$h" hook pre-push "$@" \`,
			`  --sources hooks/pre-push,hooks/pre-push-tier,tools/hatch.mod,tools/hatch.sum \`,
			`  --keep HATCH_ALLOW_HOOKS,GRAGAS_NAMES_FILE \`,
			`  --timeout 100s \`,
			`  -- sh "$d/pre-push-tier"`,
		},
		"pre-push-tier": {
			`set -eu`,
			`h="$(cd "$(dirname "$0")" && pwd)/hatch"`,
			`"$h" leak --names-list-env GRAGAS_NAMES_FILE`,
			`exec "$h" fmt`,
		},
	} {
		body, err := os.ReadFile("../../hooks/" + name)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, line := range strings.Split(string(body), "\n") {
			if line != "" && !strings.HasPrefix(line, "#") {
				got = append(got, line)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("hooks/%s runs\n%s\nwant\n%s", name, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}

// TestPrePushRefusesARemoteNamedAsAFlag runs hooks/pre-push as git does, with a remote's name and URL, beside a
// stand-in hatch. One that starts with "-" is refused before any call of hatch, which would read it as a flag of
// its own: --isolated is one it takes, and --tier is the name a hook could take for an option of its own.
func TestPrePushRefusesARemoteNamedAsAFlag(t *testing.T) {
	t.Parallel()
	for _, remote := range [][]string{
		{"--isolated", "https://example.invalid/r.git"},
		{"--tier", "https://example.invalid/r.git"},
		{"origin", "--isolated"},
		{"--isolated", "--isolated"},
	} {
		out, calls, code := runHook(t, "pre-push", "", remote...)
		if code != 2 || !strings.Contains(out, "a remote named as a flag") || len(calls) != 0 {
			t.Errorf("a push to %q: exit %d, hatch calls %q, output %q; want exit 2, the refusal and no call", remote, code, calls, out)
		}
	}
}

// TestPrePushRunsTheArmedCheckThenTheHookRunner is the push that is not refused, and the one from a clone that
// hatch does not call armed, which ends before the runner.
func TestPrePushRunsTheArmedCheckThenTheHookRunner(t *testing.T) {
	t.Parallel()
	const url = "https://example.invalid/r.git"
	out, calls, code := runHook(t, "pre-push", "", "origin", url)
	const runner = "hook pre-push origin " + url + " --sources hooks/pre-push,hooks/pre-push-tier,tools/hatch.mod,tools/hatch.sum" +
		" --keep HATCH_ALLOW_HOOKS,GRAGAS_NAMES_FILE --timeout 100s -- sh "
	if code != 0 || len(calls) != 2 || calls[0] != "hook armed" ||
		!strings.HasPrefix(calls[1], runner) || !strings.HasSuffix(calls[1], "/pre-push-tier") {
		t.Errorf("a push to origin: exit %d, hatch calls %q, output %q; want exit 0, hook armed, then %q and the tier's path", code, calls, out, runner)
	}
	out, calls, code = runHook(t, "pre-push", "hook", "origin", url)
	if code != 2 || !strings.Contains(out, "not armed") || !slices.Equal(calls, []string{"hook armed"}) {
		t.Errorf("an unarmed clone: exit %d, hatch calls %q, output %q; want exit 2, the refusal and hook armed alone", code, calls, out)
	}
}

// TestThePushTierRunsTheLeakCheckThenGofmt runs hooks/pre-push-tier as the hook runner does: gofmt follows a leak
// check that passes, and a refused one ends the tier.
func TestThePushTierRunsTheLeakCheckThenGofmt(t *testing.T) {
	t.Parallel()
	const leak = "leak --names-list-env GRAGAS_NAMES_FILE"
	out, calls, code := runHook(t, "pre-push-tier", "")
	if code != 0 || !slices.Equal(calls, []string{leak, "fmt"}) {
		t.Errorf("the tier: exit %d, hatch calls %q, output %q; want exit 0, the leak check and fmt", code, calls, out)
	}
	out, calls, code = runHook(t, "pre-push-tier", "leak")
	if code == 0 || !slices.Equal(calls, []string{leak}) {
		t.Errorf("a refused leak check: exit %d, hatch calls %q, output %q; want a failure and the leak check alone", code, calls, out)
	}
}

// runHook copies hooks/ into a new folder beside a stand-in hatch, which records each call and fails the one whose
// first argument is fail, and runs the named file with sh in a new git work tree. It returns the output, the calls
// and the exit code.
func runHook(t *testing.T, name, fail string, args ...string) (out string, calls []string, code int) {
	t.Helper()
	dir, tree := t.TempDir(), t.TempDir()
	if b, err := exec.CommandContext(t.Context(), "git", "init", "--quiet", tree).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, b)
	}
	for _, f := range hookFiles {
		body, err := os.ReadFile("../../hooks/" + f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stand := "#!/bin/sh\necho \"$*\" >>\"$(dirname \"$0\")/calls\"\n[ \"$1\" != \"" + fail + "\" ]\n"
	if err := os.WriteFile(filepath.Join(dir, "hatch"), []byte(stand), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "sh", append([]string{filepath.ToSlash(filepath.Join(dir, name))}, args...)...)
	cmd.Dir = tree
	b, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil {
		t.Fatalf("sh did not run: %v", err)
	}
	log, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if s := strings.TrimSuffix(string(log), "\n"); s != "" {
		calls = strings.Split(s, "\n")
	}
	return string(b), calls, cmd.ProcessState.ExitCode()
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
