//go:build race

package shape

// allocBound is the most allocations one scrub of clean text may make. The race runtime allocates too, and
// its figure moves from run to run (29 to 53 measured), so the bound under -race has room for that and
// still sits far under the thousands a copy per line would make.
const allocBound = 150
