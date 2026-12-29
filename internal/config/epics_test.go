package config

import (
	"strings"
	"testing"
	"time"
)

// outcome_stall parses as a duration, defaults to 72h, and turns the
// stall case off at zero or below (issue #1036).
func TestOutcomeStallEvery(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want time.Duration
	}{
		{"", 72 * time.Hour},
		{"1h", time.Hour},
		{"48h", 48 * time.Hour},
		{" 48h\t", 48 * time.Hour}, // trimmed: the checker and this agree
		{"0s", 0},
		{"0", 0},
		{"-1h", -time.Hour}, // passes through; the caller treats it as off
		{"bogus", 72 * time.Hour},
	} {
		if got := (EpicsConfig{OutcomeStall: tc.in}).OutcomeStallEvery(); got != tc.want {
			t.Errorf("OutcomeStallEvery(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// A configured outcome_stall that won't do what its writer expects is
// visible at load: one that doesn't parse falls back to 72h with a
// warning, and one at zero or below turns the stall case off with one
// (constitution III; issue #1036).
func TestOutcomeStallWarn(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int
	}{
		{"", 0}, // unset: the default, nothing to say
		{"1h", 0},
		{"48h", 0},
		{" 48h\t", 0}, // padded but honored, like OutcomeStallEvery
		{"0", 1},
		{"0s", 1},
		{"-1h", 1},
		{"bogus", 1},
	} {
		if w := checkOutcomeStall(EpicsConfig{OutcomeStall: tc.in}); len(w) != tc.want {
			t.Errorf("checkOutcomeStall(%q) = %v, want %d warning(s)", tc.in, w, tc.want)
		}
	}
	if w := checkOutcomeStall(EpicsConfig{OutcomeStall: "bogus"}); len(w) != 1 ||
		!strings.Contains(w[0], "outcome_stall") || !strings.Contains(w[0], "72h") {
		t.Errorf("unparsable warning = %v", w)
	}
	if w := checkOutcomeStall(EpicsConfig{OutcomeStall: "0"}); len(w) != 1 ||
		!strings.Contains(w[0], "outcome_stall") || !strings.Contains(w[0], "no stall case") {
		t.Errorf("off warning = %v", w)
	}
}
