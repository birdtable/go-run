package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// scopeScript returns the shell of the scope job's diff step in .github/workflows/test.yml, dedented, and the
// workflow's own text.
func scopeScript(t *testing.T) (script, file string) {
	t.Helper()
	raw, err := os.ReadFile("../../.github/workflows/test.yml")
	if err != nil {
		t.Fatal(err)
	}
	file = strings.ReplaceAll(string(raw), "\r\n", "\n")
	_, after, ok := strings.Cut(file, "      - id: diff\n")
	if !ok {
		t.Fatal("test.yml has no step with id diff")
	}
	_, after, ok = strings.Cut(after, "        run: |\n")
	if !ok {
		t.Fatal("test.yml's diff step has no run block")
	}
	var lines []string
	for line := range strings.Lines(after) {
		if line != "\n" && !strings.HasPrefix(line, "          ") {
			break
		}
		lines = append(lines, strings.TrimPrefix(line, "          "))
	}
	return strings.Join(lines, ""), file
}

// TestTheScopeJobRunsEveryJobForACodeFileMovedUnderChanges runs the scope job's diff step on a pull request's merge
// commit in a scratch repository: only a change to CHANGELOG.md and files under .changes/ sets code=false. A code
// file renamed into .changes/ is a code change, and so is a dispatch, which has no pull request's diff. git diff
// prints only a rename's new name unless it is told not to detect renames, so without --no-renames a code file moved
// under .changes/ reads as a changelog change, and the pull request's run has no test, no lint and a green verdict.
//
// What it costs when this fails: a pull request that moves code under .changes/ lands on a green run in which no
// test ran.
func TestTheScopeJobRunsEveryJobForACodeFileMovedUnderChanges(t *testing.T) {
	t.Parallel()
	script, file := scopeScript(t)
	if !strings.Contains(file, "git diff --no-renames --name-only HEAD^1 HEAD") {
		t.Errorf("test.yml's scope job diffs without --no-renames, so a rename is read by its new name alone:\n%s", script)
	}
	for _, c := range []struct {
		name  string
		event string
		edit  func(t *testing.T, dir string)
		code  string
	}{
		{"a code file renamed under .changes/", "pull_request", func(t *testing.T, dir string) {
			if err := os.MkdirAll(filepath.Join(dir, ".changes"), 0o755); err != nil {
				t.Fatal(err)
			}
			git(t, dir, "mv", "a.go", ".changes/a.go")
		}, "true"},
		{"the changelog alone", "pull_request", func(t *testing.T, dir string) {
			write(t, dir, "CHANGELOG.md", "changed\n")
		}, "false"},
		{"a new file under .changes/ alone", "pull_request", func(t *testing.T, dir string) {
			write(t, dir, ".changes/v1.0.0.md", "notes\n")
		}, "false"},
		{"a code file changed beside the changelog", "pull_request", func(t *testing.T, dir string) {
			write(t, dir, "CHANGELOG.md", "changed\n")
			write(t, dir, "a.go", "package a // changed\n")
		}, "true"},
		{"a mark under docs/mark/ alone", "pull_request", func(t *testing.T, dir string) {
			write(t, dir, "docs/mark/x.svg", "<svg/>\n")
		}, "false"},
		{"a go file under docs/mark/", "pull_request", func(t *testing.T, dir string) {
			write(t, dir, "docs/mark/x.go", "package mark\n")
		}, "true"},
		{"a png at the root alone", "pull_request", func(t *testing.T, dir string) {
			write(t, dir, "x.png", "png\n")
		}, "false"},
		{"an svg under testdata/", "pull_request", func(t *testing.T, dir string) {
			write(t, dir, "ui/testdata/x.svg", "<svg/>\n")
		}, "true"},
		{"an svg beside a go file", "pull_request", func(t *testing.T, dir string) {
			write(t, dir, "docs/mark/x.svg", "<svg/>\n")
			write(t, dir, "a.go", "package a // changed\n")
		}, "true"},
		{"a dispatch of the changelog alone", "workflow_dispatch", func(t *testing.T, dir string) {
			write(t, dir, "CHANGELOG.md", "changed\n")
		}, "true"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			git(t, dir, "init", "-q")
			write(t, dir, "a.go", "package a\n")
			write(t, dir, "CHANGELOG.md", "first\n")
			git(t, dir, "add", "-A")
			git(t, dir, "commit", "-q", "-m", "main")
			c.edit(t, dir)
			git(t, dir, "add", "-A")
			git(t, dir, "commit", "-q", "-m", "pull request")
			out := filepath.Join(t.TempDir(), "output")
			cmd := exec.Command("bash", "-eo", "pipefail", "-c", script)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "EVENT="+c.event, "GITHUB_OUTPUT="+out)
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("the diff step failed: %v\n%s", err, b)
			}
			got, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			if want := "code=" + c.code; strings.TrimSpace(string(got)) != want {
				t.Errorf("the diff step wrote %q, want %q", strings.TrimSpace(string(got)), want)
			}
		})
	}
}

// TestTheScopeJobReadsALongFileListWhole runs the scope job's diff step, under the shell flags GitHub gives a bash
// step (-eo pipefail), with a stand-in git that prints a list of paths: 3,001 long ones, one a code file, must set
// code=true, and the same count of changelog paths alone must set code=false. A list that long fills the pipe, so a
// printf piped to grep -q, which stops at the first code path, gets SIGPIPE; under pipefail the pipeline fails, the
// negation reads that as no code path, and every job but verdict is skipped.
//
// What it costs when this fails: a large pull request that changes code lands on a green run in which no test ran.
func TestTheScopeJobReadsALongFileListWhole(t *testing.T) {
	t.Parallel()
	script, _ := scopeScript(t)
	const n = 3000
	changelog := func(i int) string {
		return fmt.Sprintf(".changes/unreleased/%04d-a-long-fragment-name-for-the-pipe.yaml\n", i)
	}
	for _, c := range []struct {
		name string
		list func() string
		code string
	}{
		{"one code file first, then 3,000 changelog paths", func() string {
			var b strings.Builder
			b.WriteString("a.go\n")
			for i := range n {
				b.WriteString(changelog(i))
			}
			return b.String()
		}, "true"},
		{"3,000 changelog paths, then one code file", func() string {
			var b strings.Builder
			for i := range n {
				b.WriteString(changelog(i))
			}
			b.WriteString("a.go\n")
			return b.String()
		}, "true"},
		{"3,001 changelog paths alone", func() string {
			var b strings.Builder
			for i := range n + 1 {
				b.WriteString(changelog(i))
			}
			return b.String()
		}, "false"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			write(t, dir, "list", c.list())
			write(t, dir, "bin/git", "#!/bin/sh\ncat \"$LIST\"\n")
			if err := os.Chmod(filepath.Join(dir, "bin", "git"), 0o755); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(dir, "output")
			cmd := exec.Command("bash", "-eo", "pipefail", "-c", script)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "EVENT=pull_request", "GITHUB_OUTPUT="+out, "LIST="+filepath.Join(dir, "list"),
				"PATH="+filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("the diff step failed: %v\n%.500s", err, b)
			}
			got, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			if want := "code=" + c.code; strings.TrimSpace(string(got)) != want {
				t.Errorf("the diff step wrote %q, want %q", strings.TrimSpace(string(got)), want)
			}
		})
	}
}

// TestTheScopeJobTreatsACheckErrorAsCode runs the scope job's diff step with a changelog-only list and a stand-in awk
// that fails with exit 2: an error is not "no code path", so the step must write code=true and the tests run.
//
// What it costs when this fails: a broken check lands a pull request on a green run in which no test ran.
func TestTheScopeJobTreatsACheckErrorAsCode(t *testing.T) {
	t.Parallel()
	script, _ := scopeScript(t)
	dir := t.TempDir()
	write(t, dir, "bin/git", "#!/bin/sh\necho CHANGELOG.md\n")
	write(t, dir, "bin/awk", "#!/bin/sh\nexit 2\n")
	for _, name := range []string{"git", "awk"} {
		if err := os.Chmod(filepath.Join(dir, "bin", name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(dir, "output")
	cmd := exec.Command("bash", "-eo", "pipefail", "-c", script)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "EVENT=pull_request", "GITHUB_OUTPUT="+out,
		"PATH="+filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the diff step failed: %v\n%.500s", err, b)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if want := "code=true"; strings.TrimSpace(string(got)) != want {
		t.Errorf("the diff step wrote %q, want %q", strings.TrimSpace(string(got)), want)
	}
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	full := append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = dir
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, b)
	}
}
