package redact

import (
	"fmt"
	"strings"
	"testing"
)

// BenchmarkScrub64KiB100Values is Bytes of a 64 KiB line of log text, with a Set of 100 values, none of them in the
// line, and one with a value in it: the cost every line of a program that registers its secrets pays.
func BenchmarkScrub64KiB100Values(b *testing.B) {
	s := &Set{}
	for i := range 100 {
		if err := s.Add(fmt.Sprintf("tok_%02d_%s", i, planted)); err != nil {
			b.Fatal(err)
		}
	}
	var sb strings.Builder
	for i := 0; sb.Len() < 64<<10; i++ {
		fmt.Fprintf(&sb, `{"id":"%016x","argv":["deploy","--env","prod"],"note":"Ünïcode café step %d","bytes":%d} `, i, i, i*7)
	}
	clean := []byte(sb.String()[:64<<10])
	dirty := []byte(string(clean[:32<<10]) + "tok_42_" + planted + string(clean[32<<10+len("tok_42_"+planted):]))
	for name, text := range map[string][]byte{"NoValue": clean, "OneValue": dirty} {
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(text)))
			b.ReportAllocs()
			for b.Loop() {
				_ = s.Bytes(text)
			}
		})
	}
}
