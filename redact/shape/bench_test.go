package shape

import (
	"strings"
	"testing"
)

// BenchmarkCommonOver1MiB is String of Common's nine rules over 1 MiB of text that holds no match, and over the
// same text with one secret in it: the cost a program pays for each stretch of text it scrubs.
func BenchmarkCommonOver1MiB(b *testing.B) {
	r, err := New(Common()...)
	if err != nil {
		b.Fatal(err)
	}
	clean := strings.Repeat("deploy --env prod, step 4 of 9, bytes 1024\n", 1<<20/43)
	dirty := clean[:len(clean)/2] + "ghp_" + rep("a", 36) + clean[len(clean)/2:]
	for name, text := range map[string]string{"NoMatch": clean, "OneMatch": dirty} {
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(text)))
			b.ReportAllocs()
			for b.Loop() {
				_ = r.String(text)
			}
		})
	}
}
