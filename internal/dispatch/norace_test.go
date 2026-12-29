//go:build !race

package dispatch

// raceEnabled is false in builds without -race; race_test.go holds the
// enabled half of the pair.
const raceEnabled = false
