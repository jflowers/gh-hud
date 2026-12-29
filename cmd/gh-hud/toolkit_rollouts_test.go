package main

import (
	"testing"

	"github.com/jflowers/gh-hud/internal/toolkit"
)

// A toolkit that isn't running is unknown, never done (issue #1036).
func TestToolkitRolloutsOffIsNeverDone(t *testing.T) {
	done, note := toolkitRollouts{now: func() *toolkit.Coordinator { return nil }}.
		RolloutDone("jflowers/ship", "v1.2.3")
	if done || note != "the toolkit is off" {
		t.Errorf("RolloutDone = done %t, note %q; want unknown and the toolkit is off",
			done, note)
	}
}
