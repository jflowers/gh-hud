package dispatch

import (
	"testing"
	"time"
)

// A Workspaces read sets what a machine's overlays hold, a read that got
// nothing keeps it, and a refused launch adds its workspace at once.
func TestNoteOverlayHealth(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	rows := []CheckoutHealth{
		{Workspace: "acme@dev", Repo: "acme/r", Dir: "/r/acme@dev/r"},
		{Workspace: "acme@dev", Repo: ".uf/r", Overlay: true, Dirty: []string{"?? a", "?? b"}},
		{Workspace: "acme@dev", Repo: ".uf/agents", Overlay: true, Ahead: 1},
		{Workspace: "acme@fox", Repo: ".uf/r", Overlay: true, Ahead: -1},
	}
	d.noteOverlayHealth("lap1", rows)
	want := "overlay .uf/r: 2 uncommitted; overlay .uf/agents: 1 unpushed commit(s)"
	if got := d.overlayWorkSnapshot()["lap1"]; len(got) != 1 || got["acme@dev"] != want {
		t.Fatalf("overlay work = %q", got)
	}

	d.noteOverlayHealth("lap1", []CheckoutHealth{{Workspace: "—", Err: "unreachable (no ghws index)"}})
	if got := d.overlayWorkSnapshot()["lap1"]["acme@dev"]; got != want {
		t.Errorf("an unread machine lost its overlay work: %q", got)
	}

	d.noteOverlayRefused("lap1", "acme@fox", "overlay .uf/r: uncommitted changes")
	if got := d.overlayWorkSnapshot()["lap1"]; len(got) != 2 {
		t.Errorf("after a refusal: %q", got)
	}

	d.noteOverlayHealth("lap1", rows[:1])
	if got, ok := d.overlayWorkSnapshot()["lap1"]; ok {
		t.Errorf("clean read kept %q", got)
	}
}

// leftoverRefs keys each dir's newest finished run, when it's an issue
// run that left work upkeep hasn't backed up.
func TestLeftoverRefs(t *testing.T) {
	end := time.Now()
	recs := []Record{
		{Machine: "lap1", Dir: "/a", Task: TaskIssue, Ref: "o/r#1", Left: []string{"x"}, FinishedAt: &end},
		{Machine: "lap1", Dir: "/b", Task: TaskIssue, Ref: "o/r#2", Left: []string{"x"}, FinishedAt: &end},
		{Machine: "lap1", Dir: "/b", Task: TaskReview, Ref: "o/r#3", FinishedAt: &end},
		{Machine: "lap1", Dir: "/c", Task: TaskIssue, Ref: "o/r#4", Left: []string{"x"}, Backup: "origin/wip", FinishedAt: &end},
		{Machine: "lap1", Dir: "/d", Task: TaskIssue, Ref: "o/r#5", Left: []string{"x"}},
	}
	got := leftoverRefs(recs)
	if len(got) != 1 || got["lap1\x00/a"] != "o/r#1" {
		t.Errorf("leftoverRefs = %q", got)
	}
}
