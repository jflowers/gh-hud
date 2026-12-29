package epic

import (
	"strings"
	"testing"
)

// The outcome a planner's answer states lands on the plan, defaulted and
// validated (issue #1036).
func TestBuildPlanOutcome(t *testing.T) {
	for name, tc := range map[string]struct {
		ans  string
		want Outcome
	}{
		"absent":    {`{"nodes":[{"ref":"unbound-force/dewey#146"}]}`, OutcomeMerged},
		"merged":    {`{"nodes":[{"ref":"unbound-force/dewey#146"}],"outcome":"merged"}`, OutcomeMerged},
		"released":  {`{"nodes":[{"ref":"unbound-force/dewey#146"}],"outcome":"released"}`, OutcomeReleased},
		"rolled":    {`{"nodes":[{"ref":"unbound-force/dewey#146"}],"outcome":"rolled-out"}`, OutcomeRolledOut},
		"padded":    {`{"nodes":[{"ref":"unbound-force/dewey#146"}],"outcome":" released "}`, OutcomeReleased},
		"empty str": {`{"nodes":[{"ref":"unbound-force/dewey#146"}],"outcome":""}`, OutcomeMerged},
	} {
		p, err := BuildPlan(epicRef, answer(t, tc.ans), mentioned(), facts)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if p.Outcome != tc.want {
			t.Errorf("%s: outcome = %q, want %q", name, p.Outcome, tc.want)
		}
	}
	_, err := BuildPlan(epicRef, answer(t, `{"nodes":[{"ref":"unbound-force/dewey#146"}],"outcome":"shipped"}`), mentioned(), facts)
	if err == nil || !strings.Contains(err.Error(), "isn't one of merged, released, or rolled-out") {
		t.Errorf("bad outcome err = %v, want the refusal", err)
	}
}

func TestOutcomeValid(t *testing.T) {
	for in, want := range map[string]bool{
		"":           true, // absent means merged
		"merged":     true,
		"released":   true,
		"rolled-out": true,
		"shipped":    false,
		"MERGED":     false,
	} {
		if got := Outcome(in).Valid(); got != want {
			t.Errorf("Outcome(%q).Valid() = %t, want %t", in, got, want)
		}
	}
	if Outcome("").Defaulted() != OutcomeMerged || Outcome("released").Defaulted() != OutcomeReleased {
		t.Error("Defaulted lost its value")
	}
}
