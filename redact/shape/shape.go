// Package shape takes secrets out of text by their shape, for the text whose secret values the program does
// not know: log lines, tool output, a transcript. Each Rule is a Go regexp (RE2, linear in the length of the
// text) with an ID, and each match is replaced by "[redacted: <ID>]". Common holds the rules the package
// ships, named by gitleaks' rule ids; a program adds its own before New.
//
// The package complements redact, which takes out values the program registered. It reads no file, loads no
// rule set and imports nothing but the standard library.
package shape

import (
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
)

// ErrInvalid is wrapped by every error New returns.
var ErrInvalid = errors.New("shape: invalid rules")

// Rule is one shape of secret.
type Rule struct {
	// ID names the rule, as gitleaks names it where one exists. It is never blank and no two rules of
	// one New share it.
	ID string
	// Pattern matches the whole stretch to take out.
	Pattern *regexp.Regexp
	// Keep is the submatch of Pattern written back before the mark, such as a "key=" prefix; 0 for none.
	Keep int
}

// Rules is a checked list of rules. The zero value holds none and changes nothing.
type Rules struct {
	rules []Rule
}

// New checks rules and holds them in the order given. It refuses no rules, a blank or repeated ID, a nil
// Pattern, and a Keep below 0 or above the pattern's submatch count; the error is ErrInvalid and names the
// rule and the fault.
func New(rules ...Rule) (Rules, error) {
	if len(rules) == 0 {
		return Rules{}, fmt.Errorf("%w: no rules", ErrInvalid)
	}
	seen := make(map[string]bool, len(rules))
	for i, r := range rules {
		switch {
		case strings.TrimSpace(r.ID) == "":
			return Rules{}, fmt.Errorf("%w: rule %d has a blank ID", ErrInvalid, i)
		case seen[r.ID]:
			return Rules{}, fmt.Errorf("%w: rule %q: the ID is used twice", ErrInvalid, r.ID)
		case r.Pattern == nil:
			return Rules{}, fmt.Errorf("%w: rule %q: the Pattern is nil", ErrInvalid, r.ID)
		case r.Keep < 0 || r.Keep > r.Pattern.NumSubexp():
			return Rules{}, fmt.Errorf("%w: rule %q: Keep %d, and the pattern has %d submatches", ErrInvalid, r.ID, r.Keep, r.Pattern.NumSubexp())
		}
		seen[r.ID] = true
	}
	return Rules{rules: append([]Rule(nil), rules...)}, nil
}

// String is s with each match of each rule replaced by "[redacted: <ID>]", after the kept submatch when Keep
// is set. The rules run in the order given, each over what the one before left, so a mark is never matched
// again by a rule that comes after it unless that rule's pattern matches the mark's own text.
func (r Rules) String(s string) string {
	for _, rule := range r.rules {
		s = rule.apply(s)
	}
	return s
}

// Bytes is String over b. It returns a new slice and leaves b as it was.
func (r Rules) Bytes(b []byte) []byte {
	return []byte(r.String(string(b)))
}

// ReplaceAttr is a slog.HandlerOptions.ReplaceAttr that redacts string values, and the string form of an
// any-kind value that is a string or an error. Every other kind is returned as it came; a handler
// calls ReplaceAttr on each attribute of a group itself.
func (r Rules) ReplaceAttr(_ []string, a slog.Attr) slog.Attr {
	v := a.Value.Resolve()
	if v.Kind() == slog.KindString {
		a.Value = slog.StringValue(r.String(v.String()))
		return a
	}
	if v.Kind() != slog.KindAny {
		return a
	}
	switch x := v.Any().(type) {
	case string:
		a.Value = slog.StringValue(r.String(x))
	case error:
		a.Value = slog.StringValue(r.String(x.Error()))
	}
	return a
}

// apply is s with the rule's matches marked.
func (rule Rule) apply(s string) string {
	found := rule.Pattern.FindAllStringSubmatchIndex(s, -1)
	if found == nil {
		return s
	}
	mark := "[redacted: " + rule.ID + "]"
	var b strings.Builder
	last := 0
	for _, m := range found {
		b.WriteString(s[last:m[0]])
		if rule.Keep > 0 && m[2*rule.Keep] >= 0 {
			b.WriteString(s[m[2*rule.Keep]:m[2*rule.Keep+1]])
		}
		b.WriteString(mark)
		last = m[1]
	}
	b.WriteString(s[last:])
	return b.String()
}
