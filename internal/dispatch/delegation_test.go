package dispatch

import (
	"encoding/json"
	"testing"
)

// TestDailyCounterJSON_PinsTheRecordShape pins the on-disk shape of the
// per-repo daily ledger: delegation_counters.json holds
// map[repo]DailyCounter (FR-023), and a renamed tag or a dropped field
// would orphan every operator's counters on upgrade (SC-012), so the
// exact keys are asserted, then round-tripped.
func TestDailyCounterJSON_PinsTheRecordShape(t *testing.T) {
	raw, err := json.Marshal(map[string]DailyCounter{
		"acme/app": {Day: "2026-12-29", Count: 3},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if want := `{"acme/app":{"day":"2026-12-29","count":3}}`; string(raw) != want {
		t.Errorf("json = %s, want %s", raw, want)
	}
	var back map[string]DailyCounter
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got, want := back["acme/app"], (DailyCounter{Day: "2026-12-29", Count: 3}); got != want {
		t.Errorf("round trip = %+v, want %+v", got, want)
	}
}
