package fleet

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// A rollout that takes time says how long, once.
func TestDoneNoticeDuration(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	h.run.statusErr["lap1"] = errors.New("ssh lap1: connect timed out")
	h.coord.poll(context.Background()) // new target at 09:00; lap1 skipped
	h.clock.now = h.clock.now.Add(95 * time.Minute)
	delete(h.run.statusErr, "lap1")
	h.coord.poll(context.Background())

	d := h.notes.done()
	if len(d) != 2 {
		t.Fatalf("completion notices = %q, want a partial then a full one", d)
	}
	if want := "fleet rollout done: " + shortSHA(targetSHA) + " (1 skipped) | 2/3 machines current; applied on lap2, hub. Skipped, unreachable: lap1; they get it once they're back."; d[0] != want {
		t.Errorf("partial notice = %q\nwant %q", d[0], want)
	}
	if want := "fleet rollout done: " + shortSHA(targetSHA) + " | 3/3 machines current after 1h; applied on lap2, hub, lap1."; d[1] != want {
		t.Errorf("full notice = %q\nwant %q", d[1], want)
	}

	// More polls with nothing new say nothing more.
	h.coord.poll(context.Background())
	if n := len(h.notes.done()); n != 2 {
		t.Errorf("completion notices = %d after an idle poll, want 2", n)
	}
}

// A machine that stays unreachable gets one partial notice, not one per poll.
func TestDoneNoticePartialOnce(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	h.run.statusErr["lap2"] = errors.New("ssh lap2: no route to host")
	for range 3 {
		h.coord.poll(context.Background())
	}
	if d := h.notes.done(); len(d) != 1 || !strings.Contains(d[0], "(1 skipped)") || !strings.Contains(d[0], "Skipped, unreachable: lap2") {
		t.Errorf("completion notices = %q, want one partial naming lap2", d)
	}
}

// A target every machine already has applied nowhere: no notice, also not
// on the hub's restart into a fleet at target.
func TestDoneNoticeNothingApplied(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": targetSHA, "lap2": targetSHA, "hub": targetSHA})
	h.coord.poll(context.Background())
	if n := h.notes.count(); n != 0 {
		t.Errorf("notifications = %v, want none", h.notes.notes)
	}
}

// The hub applies last and may restart right after: the restarted hub
// doesn't repeat the notice.
func TestDoneNoticeSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	h := newHarness(t, dir, map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	h.coord.poll(context.Background())
	if n := len(h.notes.done()); n != 1 {
		t.Fatalf("completion notices = %d, want 1", n)
	}

	h2 := newHarness(t, dir, map[string]string{"lap1": targetSHA, "lap2": targetSHA, "hub": targetSHA})
	h2.coord.poll(context.Background())
	if n := h2.notes.count(); n != 0 {
		t.Errorf("restarted hub notified %v, want nothing", h2.notes.notes)
	}
}

// A restart mid-rollout keeps the start time and the machines already
// applied, so the notice at the end is whole.
func TestDoneNoticeResumesAfterRestart(t *testing.T) {
	dir := t.TempDir()
	h := newHarness(t, dir, map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	h.run.applyFail["lap2"] = "fleet-apply: FAIL boom\n"
	h.coord.poll(context.Background()) // lap1 applies, lap2 fails and pauses
	if n := len(h.notes.done()); n != 0 {
		t.Fatalf("completion notices = %q while lap2 failed, want none", h.notes.done())
	}

	h2 := newHarness(t, dir, map[string]string{"lap1": targetSHA, "lap2": oldSHA, "hub": oldSHA})
	h2.clock.now = h.clock.now.Add(3 * time.Hour)
	h2.coord.Retry()
	h2.coord.poll(context.Background())
	want := "fleet rollout done: " + shortSHA(targetSHA) + " | 3/3 machines current after 3h; applied on lap1, lap2, hub."
	if d := h2.notes.done(); len(d) != 1 || d[0] != want {
		t.Errorf("completion notices = %q\nwant %q", d, want)
	}
}

// notify = false silences it like every other fleet notice.
func TestDoneNoticeRespectsNotifyOff(t *testing.T) {
	h := newHarnessWith(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA},
		func(_ *harness, opts *Options) { opts.Config.Notify = false })
	h.coord.poll(context.Background())
	if n := h.notes.count(); n != 0 {
		t.Errorf("notifications = %v, want none with notify off", h.notes.notes)
	}
}
