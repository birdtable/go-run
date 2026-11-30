package main

import "testing"

// TestBudgetRow holds the choice of budget row: a hosted runner (GITHUB_ACTIONS set) has no row for any
// tier on any system, the named host's darwin/arm64 match included, and the named host and the release
// sessions keep their rows.
func TestBudgetRow(t *testing.T) {
	t.Parallel()
	const named = "Darwin-arm64"
	cases := []struct {
		name   string
		tier   string
		host   string
		hosted bool
		want   string
	}{
		{"hosted darwin arm64 release", "release", "Darwin-arm64", true, ""},
		{"hosted darwin arm64 pre-commit", "pre-commit", "Darwin-arm64", true, ""},
		{"hosted darwin arm64 pre-push", "pre-push", "Darwin-arm64", true, ""},
		{"hosted linux release", "release", "Linux-x86_64", true, ""},
		{"hosted windows release", "release", "MINGW64_NT-10.0-26100-x86_64", true, ""},
		{"named host release", "release", "Darwin-arm64", false, "release-budget"},
		{"named host pre-commit", "pre-commit", "Darwin-arm64", false, "pre-commit-budget"},
		{"session linux release", "release", "Linux-x86_64", false, "release-budget-session"},
		{"session windows release", "release", "MSYS_NT-10.0-26100-x86_64", false, "release-budget-session"},
		{"other host release", "release", "Linux-aarch64", false, ""},
		{"session linux pre-commit", "pre-commit", "Linux-x86_64", false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := budgetRow(c.tier, c.host, named, c.hosted); got != c.want {
				t.Fatalf("budgetRow(%q, %q, hosted=%v) = %q, want %q", c.tier, c.host, c.hosted, got, c.want)
			}
		})
	}
}
