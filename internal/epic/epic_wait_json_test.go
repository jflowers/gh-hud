package epic

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// The wait fields are embedded in Epic, but the state file keeps the
// flat keys it has always had — pieces_done, waits_on, waiting_since —
// so a file written before the embedding loads into the wait, and one
// written after looks the same (issue #1036). This fails the moment
// the embedding turns into a nested "wait" object or a tag moves.
func TestWaitJSONStaysFlat(t *testing.T) {
	done := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	since := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	e := Epic{Ref: "acme/app#100",
		Wait: Wait{PiecesDone: &done, WaitsOn: "a release of acme/app", WaitingSince: &since}}

	b, err := json.Marshal(e)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("unmarshal the marshal: %v", err)
	}
	if _, ok := got["wait"]; ok {
		t.Errorf("json = %s: the wait nested under \"wait\", want the flat keys", b)
	}
	if !strings.Contains(string(b), `"pieces_done":"2026-12-29T09:00:00Z"`) {
		t.Errorf("json = %s: no flat pieces_done", b)
	}
	if got["waits_on"] != "a release of acme/app" {
		t.Errorf("json = %s: no flat waits_on", b)
	}
	if !strings.Contains(string(b), `"waiting_since":"2026-12-29T10:00:00Z"`) {
		t.Errorf("json = %s: no flat waiting_since", b)
	}

	// A state file from before the embedding reads into the wait.
	const old = `{"ref":"acme/app#100",` +
		`"pieces_done":"2026-12-29T09:00:00Z",` +
		`"waits_on":"a release of acme/app",` +
		`"waiting_since":"2026-12-29T10:00:00Z"}`
	var back Epic
	if err := json.Unmarshal([]byte(old), &back); err != nil {
		t.Fatalf("unmarshal the old shape: %v", err)
	}
	if back.Ref != "acme/app#100" || back.PiecesDone == nil || !back.PiecesDone.Equal(done) ||
		back.WaitsOn != "a release of acme/app" || back.WaitingSince == nil || !back.WaitingSince.Equal(since) {
		t.Errorf("old flat shape round trip = %+v, want the keys read into the wait", back.Wait)
	}
}
