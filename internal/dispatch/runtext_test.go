package dispatch

import "testing"

// These tests each call one function and assert on its result with a
// comparison, the form gaze maps to a function's contract.

func TestRunStatusGlyph(t *testing.T) {
	cases := map[RunStatus]string{
		RunRunning: "●", RunBlocked: "◆", RunOK: "✓", RunFailed: "✗",
		RunLeftWork: "!", RunSuperseded: "⊘", RunStatus("odd"): "?",
	}
	for s, want := range cases {
		got := s.Glyph()
		if got != want {
			t.Errorf("%q.Glyph() = %q, want %q", s, got, want)
		}
	}
}

func TestRunStatusWords(t *testing.T) {
	cases := map[RunStatus]string{
		RunRunning: "running", RunBlocked: "blocked, needs input", RunOK: "succeeded",
		RunFailed: "failed", RunLeftWork: "left work behind", RunSuperseded: "superseded",
		RunStatus("odd"): "outcome unknown",
	}
	for s, want := range cases {
		got := s.Words()
		if got != want {
			t.Errorf("%q.Words() = %q, want %q", s, got, want)
		}
	}
}

func TestCheckoutActionDoing(t *testing.T) {
	cases := map[CheckoutAction]string{
		CheckoutPull: "fast-forwarding", CheckoutLearnings: "opening learnings PRs",
		CheckoutSave: "saving work to a draft PR", CheckoutUpkeep: "keeping up (asked for)",
		CheckoutReindex: "reindexing (asked for)", CheckoutDiscard: "discarding changes",
		CheckoutAction("odd"): "",
	}
	for a, want := range cases {
		got := a.Doing()
		if got != want {
			t.Errorf("%q.Doing() = %q, want %q", a, got, want)
		}
	}
}
