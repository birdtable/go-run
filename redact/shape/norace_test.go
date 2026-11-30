//go:build !race

package shape

// allocBound is the most allocations one scrub of clean text may make: the 8 a scrub makes, with room.
const allocBound = 40
