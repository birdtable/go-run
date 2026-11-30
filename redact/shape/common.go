package shape

import "regexp"

// ceiling is the most rules the package ships. A rule past it is a new ticket ruled first, never a pull
// request's addition, and each rule names a gitleaks rule id (the README lists them).
const ceiling = 12

// shipped is one row of the table.
type shipped struct {
	id      string
	pattern string
	keep    int
}

// table is the rules the package ships.
func table() []shipped {
	return []shipped{
		{"private-key", `(?i)-----BEGIN[ A-Z0-9_-]{0,100}PRIVATE KEY(?: BLOCK)?-----[\s\S]*?-----END[ A-Z0-9_-]{0,100}PRIVATE KEY(?: BLOCK)?-----`, 0},
		{"anthropic-api-key", `\bsk-ant-(?:api03|admin01)-[A-Za-z0-9_\-]{32,}`, 0},
		{"github-pat", `ghp_[0-9a-zA-Z]{36}`, 0},
		{"github-fine-grained-pat", `github_pat_\w{82}`, 0},
		{"aws-access-token", `\b(?:A3T[A-Z0-9]|AKIA|ASIA|ABIA|ACCA)[A-Z2-7]{16}\b`, 0},
		{"slack-bot-token", `xoxb-[0-9]{10,13}-[0-9]{10,13}[a-zA-Z0-9-]*`, 0},
		{"openai-api-key", `\b(?:sk-(?:proj|svcacct|admin)-(?:[A-Za-z0-9_-]{74}|[A-Za-z0-9_-]{58})T3BlbkFJ(?:[A-Za-z0-9_-]{74}|[A-Za-z0-9_-]{58})|sk-[a-zA-Z0-9]{20}T3BlbkFJ[a-zA-Z0-9]{20})\b`, 0},
		{"jwt", `\bey[a-zA-Z0-9]{17,}\.ey[a-zA-Z0-9/_-]{17,}\.(?:[a-zA-Z0-9/_-]{10,}={0,2})?`, 0},
		{"generic-api-key", `(?i)([\w-]*(?:key|secret|token|passw(?:or)?d)\s*[:=]\s*["']?)[A-Za-z0-9_\-./+=]{16,}`, 1},
	}
}

// Common is the rules the package ships, nine of them, with gitleaks' ids, as a new slice each call: a program
// appends its own and passes the whole to New. It compiles its patterns on each call, which a program does once.
func Common() []Rule {
	rows := table()
	rules := make([]Rule, len(rows))
	for i, row := range rows {
		rules[i] = Rule{ID: row.id, Pattern: regexp.MustCompile(row.pattern), Keep: row.keep}
	}
	return rules
}
