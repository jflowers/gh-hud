//go:build race

package dispatch

// raceEnabled reports whether this test binary was built with the race
// detector. Its instrumentation multiplies the cost of ordinary work —
// a decisions scan CI clears in under two seconds runs well past that
// under -race — so a wall-clock performance gate asserts only without
// it: with the detector on, the clock measures the detector, not the
// code.
const raceEnabled = true
