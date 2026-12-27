package dispatch

import (
	"bytes"
	"errors"
	"fmt"
	"syscall"
	"testing"
	"time"
)

// killCall is one signal the kill seam delivered: the process group it
// targeted and the signal it carried.
type killCall struct {
	pgid int
	sig  syscall.Signal
}

// reapGate is one identity-gate case's world: a fresh dispatcher holding
// one local lean record past leanMaxRun, the exact lines it logged, and
// the kills its swapped seam saw. The record's age, the hub's start and
// the reap time are all placed by hand — the reaper is driven with its
// now parameter, the way observeAgents drives it — so no case waits on
// timing.
type reapGate struct {
	d     *Dispatcher
	rec   Record
	now   time.Time
	logs  bytes.Buffer
	kills []killCall
}

// newReapGate builds the world around one local lean record: pid 4242
// with the given stored start token, started a minute past the cap at
// reap time now.
func newReapGate(t *testing.T, procStart uint64) *reapGate {
	t.Helper()
	d := newTestDispatcher(t, "refuse")
	g := &reapGate{d: d}
	d.logf = func(format string, args ...any) { fmt.Fprintf(&g.logs, format, args...) }
	origKill := killLeanGroup
	killLeanGroup = func(pgid int, sig syscall.Signal) error {
		g.kills = append(g.kills, killCall{pgid: pgid, sig: sig})
		return nil
	}
	t.Cleanup(func() { killLeanGroup = origKill })
	g.now = time.Now()
	g.rec = Record{
		Agent:     "claude",
		Ref:       "acme/r#7",
		PID:       4242,
		ProcStart: procStart,
		StartedAt: g.now.Add(-d.leanMaxRun() - time.Minute),
	}
	return g
}

// preIncarnation puts the record's start before the hub's: a run a
// previous hub incarnation left behind.
func (g *reapGate) preIncarnation() { g.d.hubStartTime = g.rec.StartedAt.Add(time.Minute) }

// sameIncarnation puts the record's start after the hub's: a child this
// hub started.
func (g *reapGate) sameIncarnation() { g.d.hubStartTime = g.rec.StartedAt.Add(-time.Minute) }

// boundaryIncarnation puts the record's start at the hub's exact start:
// the FR-002 boundary, where StartedAt == hubStartTime.
func (g *reapGate) boundaryIncarnation() { g.d.hubStartTime = g.rec.StartedAt }

// store puts the record in the dispatcher. own claims it the way a
// finishing goroutine would, keeping the reaper's post-kill flow from
// waiting on a pid the test never spawned.
func (g *reapGate) store(own bool) {
	g.d.mu.Lock()
	defer g.d.mu.Unlock()
	g.d.records = []Record{g.rec}
	if own {
		g.d.ownLeanLocked(runID(g.rec))
	}
}

// reap runs one reaper pass at the gate's now.
func (g *reapGate) reap() {
	g.d.mu.Lock()
	defer g.d.mu.Unlock()
	g.d.reapLeanLocked(g.now)
}

// wantSuppressedLog is the exact line a suppressed kill must log.
func (g *reapGate) wantSuppressedLog(reason string) string {
	return fmt.Sprintf("dispatch: lean reap suppressed kill: ref=%s runID=%s pid=%d reason=%s", g.rec.Ref, runID(g.rec), g.rec.PID, reason)
}

// assertSuppressed checks the suppression contract: no signal went out,
// the record finished in the same pass with the exact identity error,
// the run was claimed so nothing else finishes it, and the one log line
// names the reason.
func (g *reapGate) assertSuppressed(t *testing.T, reason string) {
	t.Helper()
	if len(g.kills) != 0 {
		t.Errorf("kills = %v, want none: an unverified identity sends no signal", g.kills)
	}
	recs := g.d.snapshot()
	if len(recs) != 1 {
		t.Fatalf("snapshot = %d records, want the one", len(recs))
	}
	if recs[0].FinishedAt == nil {
		t.Fatal("the record never finished, want the suppression finish in the same reap pass")
	}
	if recs[0].FinishError != "identity unverified after restart and process gone" {
		t.Errorf("FinishError = %q, want %q", recs[0].FinishError, "identity unverified after restart and process gone")
	}
	if !g.d.leanOwned[runID(g.rec)] {
		t.Error("the run wasn't claimed, want leanOwned set so nothing else finishes it")
	}
	if want, got := g.wantSuppressedLog(reason), g.logs.String(); got != want {
		t.Errorf("logged %q, want exactly %q", got, want)
	}
}

// TestReapLeanLocked_IdentityGate checks the reaper's kill gate: a run
// from a previous hub incarnation is killed only when its pid's identity
// still matches the stored start token, and is finished unsigalled
// otherwise; a run this hub started is capped with no identity check.
func TestReapLeanLocked_IdentityGate(t *testing.T) {
	t.Run("pre_incarnation_matching_identity_kills", func(t *testing.T) {
		g := newReapGate(t, 4242)
		calls, sawPID := 0, 0
		withProcHook(t, func(pid int) (uint64, error) {
			calls++
			sawPID = pid
			return 4242, nil
		})
		g.preIncarnation()
		g.store(true)
		g.reap()
		if calls != 1 || sawPID != g.rec.PID {
			t.Errorf("the identity hook ran %d time(s) on pid %d, want once on %d", calls, sawPID, g.rec.PID)
		}
		if len(g.kills) != 1 {
			t.Fatalf("kills = %v, want exactly one", g.kills)
		}
		if kill := g.kills[0]; kill.pgid != -g.rec.PID || kill.sig != syscall.SIGTERM {
			t.Errorf("kill = {pgid %d sig %v}, want the run's process group {pgid %d sig %v}", kill.pgid, kill.sig, -g.rec.PID, syscall.SIGTERM)
		}
		if recs := g.d.snapshot(); len(recs) != 1 || finished(recs[0]) {
			t.Errorf("records = %+v, want the one run still live: a matching identity kills without finishing", recs)
		}
		if g.logs.Len() != 0 {
			t.Errorf("logged %q, want nothing: no kill was suppressed", g.logs.String())
		}
	})

	t.Run("pre_incarnation_mismatched_identity_suppresses_and_finishes", func(t *testing.T) {
		g := newReapGate(t, 4242)
		withProcHook(t, func(_ int) (uint64, error) { return 4243, nil })
		g.preIncarnation()
		g.store(false)
		g.reap()
		g.assertSuppressed(t, "identity-mismatch")
	})

	t.Run("pre_incarnation_missing_identity_suppresses", func(t *testing.T) {
		g := newReapGate(t, 0)
		calls := 0
		withProcHook(t, func(_ int) (uint64, error) {
			calls++
			return 0, nil
		})
		g.preIncarnation()
		g.store(false)
		g.reap()
		if calls != 0 {
			t.Errorf("the identity hook ran %d time(s), want 0: a record that stored no identity (FR-003) suppresses without one", calls)
		}
		g.assertSuppressed(t, "missing-stored-identity")
	})

	t.Run("pre_incarnation_unreadable_identity_suppresses", func(t *testing.T) {
		g := newReapGate(t, 4242)
		withProcHook(t, func(_ int) (uint64, error) {
			return 0, errors.New("read /proc/4242/stat: no such process")
		})
		g.preIncarnation()
		g.store(false)
		g.reap()
		g.assertSuppressed(t, "unreadable-identity")
	})

	t.Run("same_incarnation_child_still_capped", func(t *testing.T) {
		g := newReapGate(t, 0) // a zero token would suppress a pre-incarnation kill, not this one
		calls := 0
		withProcHook(t, func(_ int) (uint64, error) {
			calls++
			return 0, nil
		})
		g.sameIncarnation()
		g.store(true)
		g.reap()
		if calls != 0 {
			t.Errorf("the identity hook ran %d time(s), want 0: this hub's own child is capped without an identity check", calls)
		}
		if len(g.kills) != 1 {
			t.Fatalf("kills = %v, want exactly one: the cap still fires for this hub's own child", g.kills)
		}
		if kill := g.kills[0]; kill.pgid != -g.rec.PID || kill.sig != syscall.SIGTERM {
			t.Errorf("kill = {pgid %d sig %v}, want {pgid %d sig %v}", kill.pgid, kill.sig, -g.rec.PID, syscall.SIGTERM)
		}
		if recs := g.d.snapshot(); len(recs) != 1 || finished(recs[0]) {
			t.Errorf("records = %+v, want the one run still live", recs)
		}
		if g.logs.Len() != 0 {
			t.Errorf("logged %q, want nothing", g.logs.String())
		}
	})

	t.Run("incarnation_boundary_equality_still_capped", func(t *testing.T) {
		// FR-002 draws the line at StartedAt == hubStartTime: a run
		// started at the hub's exact start is this hub's own child. A
		// strict After here misrouted the boundary run into the gate,
		// where a zero token suppressed it as missing-stored-identity.
		g := newReapGate(t, 0) // a zero token would suppress a pre-incarnation kill, not this one
		calls := 0
		withProcHook(t, func(_ int) (uint64, error) {
			calls++
			return 0, nil
		})
		g.boundaryIncarnation()
		g.store(true)
		g.reap()
		if calls != 0 {
			t.Errorf("the identity hook ran %d time(s), want 0: the boundary run is this hub's own child, capped without an identity check", calls)
		}
		if len(g.kills) != 1 {
			t.Fatalf("kills = %v, want exactly one: StartedAt == hubStartTime is this hub's child, not a previous incarnation's", g.kills)
		}
		if kill := g.kills[0]; kill.pgid != -g.rec.PID || kill.sig != syscall.SIGTERM {
			t.Errorf("kill = {pgid %d sig %v}, want {pgid %d sig %v}", kill.pgid, kill.sig, -g.rec.PID, syscall.SIGTERM)
		}
		if recs := g.d.snapshot(); len(recs) != 1 || finished(recs[0]) {
			t.Errorf("records = %+v, want the one run still live", recs)
		}
		if g.logs.Len() != 0 {
			t.Errorf("logged %q, want nothing", g.logs.String())
		}
	})
}
