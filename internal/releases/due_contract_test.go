package releases

import (
	"testing"
	"time"
)

// Due says whether a repo's unreleased work is due a release and why,
// asserted on both results with comparisons, the form gaze maps to a
// function's contract.
func TestDueSaysWhenAndWhy(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	rules := Rules{MaxAhead: 10, MaxAge: 7 * 24 * time.Hour, MinChanges: 1}
	twoFixes := Pending{Fixes: 2, Oldest: now.Add(-24 * time.Hour)}
	cases := []struct {
		name string
		repo Repo
		due  bool
		why  string
	}{
		{"too many commits", Repo{Latest: "v1", Ahead: 12, Rules: rules, Pending: twoFixes}, true, "12 commits (over 10); 2 user-facing"},
		{"too old", Repo{Latest: "v1", Ahead: 3, Rules: rules, Pending: Pending{Feats: 1, Oldest: now.Add(-9 * 24 * time.Hour)}},
			true, "oldest 9d (over 7d); 1 user-facing"},
		{"both", Repo{Latest: "v1", Ahead: 11, Rules: rules, Pending: Pending{Breaking: 1, Fixes: 1, Oldest: now.Add(-8 * 24 * time.Hour)}},
			true, "11 commits (over 10), oldest 8d (over 7d); 2 user-facing"},
		{"under both", Repo{Latest: "v1", Ahead: 3, Rules: rules, Pending: twoFixes}, false, ""},
		{"no user-facing change", Repo{Latest: "v1", Ahead: 50, Rules: rules}, false, ""},
		{"rules off", Repo{Latest: "v1", Ahead: 50, Rules: Rules{Off: true, MaxAhead: 1}, Pending: twoFixes}, false, ""},
		{"never released", Repo{Ahead: 50, Rules: rules, Pending: twoFixes}, false, ""},
		{"ahead unknown", Repo{Latest: "v1", Ahead: -1, Rules: rules, Pending: twoFixes}, false, ""},
		{"no oldest date", Repo{Latest: "v1", Ahead: 3, Rules: rules, Pending: Pending{Fixes: 1}}, false, ""},
	}
	for _, c := range cases {
		due, why := Due(c.repo, now)
		if due != c.due {
			t.Errorf("%s: due = %v, want %v", c.name, due, c.due)
		}
		if why != c.why {
			t.Errorf("%s: why = %q, want %q", c.name, why, c.why)
		}
	}
}
