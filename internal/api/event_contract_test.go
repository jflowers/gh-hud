package api

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	pb "github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1"
	"github.com/jflowers/gh-hud/internal/hub"
)

// EventFromPB reads a wire event, its alert and the alert's run or
// session, asserted with cmp.Diff, the form gaze maps to a function's
// contract.
func TestEventFromPBReadsAlerts(t *testing.T) {
	cases := []struct {
		name string
		in   *pb.Event
		want hub.Event
	}{
		{"notice", &pb.Event{Kind: pb.EventKind_EVENT_KIND_NOTICE, Text: "refreshed"},
			hub.Event{Kind: hub.EventNotice, Text: "refreshed"}},
		{"unspecified kind reads as a notice", &pb.Event{Text: "x"}, hub.Event{Kind: hub.EventNotice, Text: "x"}},
		{"ready alert", &pb.Event{Kind: pb.EventKind_EVENT_KIND_ALERT, Text: "ready",
			Alert: &pb.Alert{Type: pb.AlertType_ALERT_TYPE_READY, Ref: "acme/app#1", Text: "ready for review"}},
			hub.Event{Kind: hub.EventAlert, Text: "ready",
				Alert: &hub.Alert{Type: hub.AlertReady, Ref: "acme/app#1", Text: "ready for review"}}},
	}
	for _, c := range cases {
		got := EventFromPB(c.in)
		if diff := cmp.Diff(c.want, got); diff != "" {
			t.Errorf("%s: EventFromPB (-want +got):\n%s", c.name, diff)
		}
	}

	withRun := EventFromPB(&pb.Event{Kind: pb.EventKind_EVENT_KIND_ALERT,
		Alert: &pb.Alert{Type: pb.AlertType_ALERT_TYPE_RUN_FINISHED, Run: &pb.Run{}, Session: &pb.Session{}}})
	if withRun.Alert == nil || withRun.Alert.Run == nil || withRun.Alert.Session == nil {
		t.Fatalf("alert with run and session: %+v", withRun.Alert)
	}
	if withRun.Alert.Type != hub.AlertRunFinished {
		t.Errorf("alert type = %v, want AlertRunFinished", withRun.Alert.Type)
	}
}
