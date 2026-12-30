package dispatch

import "testing"

func TestDelegationStatePaths_LiveInTheStateDir(t *testing.T) {
	// FR-023: all four delegation state files live in the hub's state
	// dir, beside cases.json and decisions.json, under the exact names
	// data-model.md's Storage Layout fixes. The names are the durable
	// contract: renaming one would orphan every operator's existing
	// state on upgrade, so the layout is asserted whole (SC-012).
	for _, tc := range []struct {
		desc string
		got  string
		want string
	}{
		{"counters", delegationCountersPath("/state/hub"), "/state/hub/delegation_counters.json"},
		{"cases", delegationCasesPath("/state/hub"), "/state/hub/delegation_cases.json"},
		{"pause", delegationPausePath("/state/hub"), "/state/hub/delegation_pause.json"},
		{"windows", delegationWindowsPath("/state/hub"), "/state/hub/delegation_windows.json"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: path = %q, want %q", tc.desc, tc.got, tc.want)
		}
	}
}

func TestDelegationStatePaths_JoinNeverConcatenate(t *testing.T) {
	// SC-003 discipline, proved on one helper for the family: the
	// state dir arrives cleaned by the join — a trailing separator is
	// never doubled into the path.
	if got := delegationCountersPath("/state/hub/"); got != "/state/hub/delegation_counters.json" {
		t.Errorf("counters path = %q, want %q", got, "/state/hub/delegation_counters.json")
	}
}
