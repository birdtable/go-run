package shape

import "regexp"

// Common is the rules the package ships, nine of them, with gitleaks' ids, as a new slice each call: a program
// appends its own and passes the whole to New. It compiles its patterns on each call, which a program does once.
func Common() []Rule {
	return []Rule{
		{ID: "private-key", Pattern: regexp.MustCompile(`(?i)-----BEGIN[ A-Z0-9_-]{0,100}PRIVATE KEY(?: BLOCK)?-----[\s\S]*?-----END[ A-Z0-9_-]{0,100}PRIVATE KEY(?: BLOCK)?-----`)},
		{ID: "anthropic-api-key", Pattern: regexp.MustCompile(`\bsk-ant-(?:api03|admin01)-[A-Za-z0-9_\-]{32,}`)},
		{ID: "github-pat", Pattern: regexp.MustCompile(`ghp_[0-9a-zA-Z]{36}`)},
		{ID: "github-fine-grained-pat", Pattern: regexp.MustCompile(`github_pat_\w{82}`)},
		{ID: "aws-access-token", Pattern: regexp.MustCompile(`\b(?:A3T[A-Z0-9]|AKIA|ASIA|ABIA|ACCA)[A-Z2-7]{16}\b`)},
		{ID: "slack-bot-token", Pattern: regexp.MustCompile(`xoxb-[0-9]{10,13}-[0-9]{10,13}[a-zA-Z0-9-]*`)},
		{ID: "openai-api-key", Pattern: regexp.MustCompile(`\b(?:sk-(?:proj|svcacct|admin)-(?:[A-Za-z0-9_-]{74}|[A-Za-z0-9_-]{58})T3BlbkFJ(?:[A-Za-z0-9_-]{74}|[A-Za-z0-9_-]{58})|sk-[a-zA-Z0-9]{20}T3BlbkFJ[a-zA-Z0-9]{20})\b`)},
		{ID: "jwt", Pattern: regexp.MustCompile(`\bey[a-zA-Z0-9]{17,}\.ey[a-zA-Z0-9/_-]{17,}\.(?:[a-zA-Z0-9/_-]{10,}={0,2})?`)},
		{ID: "generic-api-key", Pattern: regexp.MustCompile(`(?i)((?:key|secret|token|passw(?:or)?d)["']?\s*[:=]\s*["']?)[A-Za-z0-9_\-./+=]{16,}`), Keep: 1},
	}
}
