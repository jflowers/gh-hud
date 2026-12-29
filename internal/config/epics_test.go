package config

import (
	"testing"
	"time"
)

// outcome_stall parses as a duration, defaults to 72h, and turns the
// stall case off at zero or below (issue #1036).
func TestOutcomeStallEvery(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"":      72 * time.Hour,
		"1h":    time.Hour,
		"48h":   48 * time.Hour,
		"0s":    0,
		"0":     0,
		"-1h":   -time.Hour, // passes through; the caller treats it as off
		"bogus": 72 * time.Hour,
	} {
		if got := (EpicsConfig{OutcomeStall: in}).OutcomeStallEvery(); got != want {
			t.Errorf("OutcomeStallEvery(%q) = %v, want %v", in, got, want)
		}
	}
}
