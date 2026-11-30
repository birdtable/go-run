package shape

import (
	"strings"
	"testing"
)

// FuzzString holds that no match of any rule survives in the output, and that a second pass changes nothing.
func FuzzString(f *testing.F) {
	for _, c := range hits() {
		f.Add(c[0])
		f.Add("x " + c[0] + c[0] + " y")
		f.Add(c[1])
	}
	f.Add("token=" + rep("a", 20) + " password: " + rep("b", 20))
	r, err := New(Common()...)
	if err != nil {
		f.Fatal(err)
	}
	rules := Common()
	f.Fuzz(func(t *testing.T, s string) {
		out := r.String(s)
		for _, rule := range rules {
			if m := rule.Pattern.FindString(out); m != "" && !strings.Contains(m, "[redacted: ") {
				t.Fatalf("rule %s still matches the output", rule.ID)
			}
		}
		if again := r.String(out); again != out {
			t.Fatalf("a second pass changed the output from %q to %q", out, again)
		}
	})
}
