// Package shape takes secrets out of text by their shape, for text whose secret values the program does not
// know: log lines, tool output, a transcript. It is built on Go's regexp (RE2, linear in the text), gitleaks'
// rule ids and patterns, and log/slog's ReplaceAttr; it adds what redact cannot, each match replaced by
// "[redacted: <ID>]" under the nine rules Common ships. The program configures its own rules, appended to
// Common before New. It complements redact, which takes out values the program registered, reads no file and
// imports nothing but the standard library.
package shape

import (
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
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

// ReplaceAttr is a slog.HandlerOptions.ReplaceAttr that redacts string values, and the text of an error held as
// an any-kind value. Every other kind is returned as it came; a handler calls ReplaceAttr on each attribute of a
// group itself.
func (r Rules) ReplaceAttr(_ []string, a slog.Attr) slog.Attr {
	v := a.Value.Resolve()
	if v.Kind() == slog.KindString {
		a.Value = slog.StringValue(r.String(v.String()))
		return a
	}
	if v.Kind() != slog.KindAny {
		return a
	}
	if err, ok := v.Any().(error); ok {
		a.Value = slog.StringValue(r.String(err.Error()))
	}
	return a
}

// apply is s with the rule's matches marked.
func (rule Rule) apply(s string) string {
	if !rule.Pattern.MatchString(s) { // ReplaceAllString copies a text with no match
		return s
	}
	mark := strings.ReplaceAll("[redacted: "+rule.ID+"]", "$", "$$") // a $ in an ID is text, not a submatch
	if rule.Keep > 0 {
		mark = "${" + strconv.Itoa(rule.Keep) + "}" + mark
	}
	return rule.Pattern.ReplaceAllString(s, mark)
}
