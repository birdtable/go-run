# shape

Takes secrets out of text by their shape, when the program does not know the secret's value.

[![Go reference](https://pkg.go.dev/badge/github.com/birdtable/go-run/redact/shape.svg)](https://pkg.go.dev/github.com/birdtable/go-run/redact/shape)

[`redact`](../README.md) takes out values a program registered. `shape` takes out what looks like a secret in
text that arrives from elsewhere: a transcript, tool output, a log line. Use both; they serve different text.

## Install

```sh
go get github.com/birdtable/go-run/redact/shape
```

## Quick start

```go
rules, err := shape.New(shape.Common()...)
if err != nil {
	return err
}
fmt.Println(rules.String("pushed with ghp_" + strings.Repeat("a", 36)))
// pushed with [redacted: github-pat]

log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{ReplaceAttr: rules.ReplaceAttr}))
```

A match becomes `[redacted: <id>]`. A rule with `Keep` writes one submatch back first, so `api_key=abcdefghijklmnop`
becomes `api_key=[redacted: generic-api-key]`. A program adds its own rules by appending to `Common()` before `New`;
the rules a caller passes are the caller's and do not count against the ceiling below.

## The shipped rules

`Common()` returns these nine rules, each named by a gitleaks rule id, as a new slice each call:

- `private-key`: a PEM private key block, from its BEGIN line to its END line.
- `anthropic-api-key`: `sk-ant-api03-` or `sk-ant-admin01-` and the key's characters.
- `github-pat`: `ghp_` and 36 letters and digits.
- `github-fine-grained-pat`: `github_pat_` and 82 word characters.
- `aws-access-token`: an access key id, `AKIA`, `ASIA`, `ABIA`, `ACCA` or `A3T` and its 16 characters.
- `slack-bot-token`: `xoxb-` and its two numbers.
- `openai-api-key`: an `sk-` key that holds the `T3BlbkFJ` marker.
- `jwt`: three dot-separated parts, the first two starting `ey`.
- `generic-api-key`: a name that ends in `key`, `secret`, `token`, `passwd` or `password`, an optional quote, a `:` or `=`, and a value of 16 or more
  characters; the name, its quote and the sign are kept, so a JSON key matches. `ReplaceAttr` reads a value, not the
  attribute's key: `slog.String("token", v)` with a `v` of no known shape comes through as given.

The table holds at most 12 rules. A rule past that, or one with no gitleaks id, is a new ticket ruled first. The
package ships no loader for rule files and no rule set beyond the table, and its patterns are Go `regexp`, whose
matching is linear in the length of the text.

## Built on, adds, configured by

**Built on:** Go's `regexp` (RE2, linear in the length of the text), gitleaks' rule ids and patterns, and `log/slog`'s `ReplaceAttr`. It imports the standard library alone.

**Adds:** a scrub of what looks like a secret in text whose secret values the program does not know, which `redact` cannot take out: nine shipped rules, each match replaced by `[redacted: <id>]`, and a `ReplaceAttr` that applies them to a log's values.

**Your program configures:** its own rules, appended to `Common()` before `New`.

## What it does not take out

- A secret of a shape no rule names, and a secret that is split, encoded or has characters put into it. A value the
  program knows belongs in a `redact.Set`.
- A `private-key` block with no END line stays, since the rule needs both ends.
- A rule matches what its pattern says; a long ordinary word after `token=` is taken out as a secret would be.

## Cost

`BenchmarkCommonOver1MiB` runs the nine rules over 1 MiB of text with no match, and over the same text with one
match. Measured on an M5 Pro with the machine under heavy load, `go test -bench . -benchtime 5x`: about 270 ms
for the 1 MiB with no match (3.9 MB/s, 8 allocations, 11 KiB) and about 310 ms with one match. A program that
scrubs under a time limit measures its own text; the matching is linear in the text, never worse.
