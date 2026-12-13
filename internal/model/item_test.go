package model

import "testing"

// TestCaseCardScope_NamesThePRsActionsTouch (#322, FR-016): when the
// decision's actions carry PR numbers, the case card names them beside
// the count — the owner sees what a tap touches before tapping. The
// numbers are the actions' pr_numbers flattened (first-seen order, each
// PR once), the scope execution narrows a re-run to the same way.
func TestCaseCardScope_NamesThePRsActionsTouch(t *testing.T) {
	cases := []struct {
		name      string
		casePRs   []int
		actionPRs []int64
		want      string
	}{
		{"two actions sharing PRs", []int{1, 2}, []int64{1, 2, 1}, "2 PRs (#1, #2)"},
		{"a subset of the case's PRs", []int{1, 2, 3}, []int64{2, 3}, "2 PRs (#2, #3)"},
		{"first-seen order", []int{3, 1, 2}, []int64{2, 3, 1, 2, 3}, "3 PRs (#2, #3, #1)"},
		{"one PR in play", []int{7}, []int64{7}, "1 PRs (#7)"},
	}
	for _, tc := range cases {
		if got := CaseCardScope(tc.casePRs, tc.actionPRs); got != tc.want {
			t.Errorf("%s: CaseCardScope(%v, %v) = %q, want %q", tc.name, tc.casePRs, tc.actionPRs, got, tc.want)
		}
	}
}

// TestCaseCardScope_KeepsTheOldCountWhenNoActionNamesPRs (#322, FR-003,
// SC-004): without PR numbers on the actions — no actions, none that
// name a PR, or no decision at all — the card says what it always said:
// the case's own PR count, no invented scope.
func TestCaseCardScope_KeepsTheOldCountWhenNoActionNamesPRs(t *testing.T) {
	cases := []struct {
		name      string
		casePRs   []int
		actionPRs []int64
		want      string
	}{
		{"no decision", []int{1, 2}, nil, "2 PRs"},
		{"options-only decision", []int{1, 2}, []int64{}, "2 PRs"},
		{"a rerun action without PR numbers", []int{4, 5, 6}, nil, "3 PRs"},
		{"no PRs anywhere", nil, nil, "0 PRs"},
	}
	for _, tc := range cases {
		if got := CaseCardScope(tc.casePRs, tc.actionPRs); got != tc.want {
			t.Errorf("%s: CaseCardScope(%v, %v) = %q, want %q", tc.name, tc.casePRs, tc.actionPRs, got, tc.want)
		}
	}
}
