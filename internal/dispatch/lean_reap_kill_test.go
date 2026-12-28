package dispatch

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A local lean run that traps or ignores SIGTERM (#667): the reaper
// escalates the 4-hour cap, and a cancel's SIGTERM, to SIGKILL once the
// first SIGTERM is leanGrace old, behind the same identity gate as the
// cap's SIGTERM. The reaper is driven with its now parameter, so no case
// waits on timing.
func TestReapLeanLocked_EscalatesToKill(t *testing.T) {
	term := func(g *reapGate) killCall { return killCall{pgid: -g.rec.PID, sig: syscall.SIGTERM} }
	kill := func(g *reapGate) killCall { return killCall{pgid: -g.rec.PID, sig: syscall.SIGKILL} }
	reapAt := func(g *reapGate, at time.Time) {
		g.d.mu.Lock()
		defer g.d.mu.Unlock()
		g.d.reapLeanLocked(at)
	}
	wantKills := func(t *testing.T, g *reapGate, want ...killCall) {
		t.Helper()
		if len(g.kills) != len(want) {
			t.Fatalf("kills = %v, want %v", g.kills, want)
		}
		for i := range want {
			if g.kills[i] != want[i] {
				t.Fatalf("kills = %v, want %v", g.kills, want)
			}
		}
	}

	t.Run("past_cap_sigterm_then_sigkill_after_the_grace", func(t *testing.T) {
		g := newReapGate(t, 0)
		g.sameIncarnation()
		g.store(true)
		grace := g.d.leanGrace()
		reapAt(g, g.now)
		wantKills(t, g, term(g))
		reapAt(g, g.now.Add(grace-time.Nanosecond))
		wantKills(t, g, term(g), term(g))
		reapAt(g, g.now.Add(grace))
		wantKills(t, g, term(g), term(g), kill(g))
		if recs := g.d.snapshot(); len(recs) != 1 || finished(recs[0]) {
			t.Errorf("records = %+v, want the run live: its exit finishes it", recs)
		}
	})

	t.Run("past_cap_pre_incarnation_verified_identity_is_killed", func(t *testing.T) {
		g := newReapGate(t, 4242)
		withProcHook(t, func(int) (uint64, error) { return 4242, nil })
		g.preIncarnation()
		g.store(true)
		reapAt(g, g.now)
		reapAt(g, g.now.Add(g.d.leanGrace()))
		wantKills(t, g, term(g), kill(g))
	})

	t.Run("cancel_sigterm_escalates_after_the_grace", func(t *testing.T) {
		g := newReapGate(t, 0)
		g.rec.StartedAt = g.now.Add(-time.Minute) // well under the cap
		g.rec.Cancelled = true
		g.sameIncarnation()
		g.store(true)
		id := runID(g.rec)
		termed := g.now.Add(-time.Second) // when cancelRun sent its SIGTERM
		g.d.mu.Lock()
		g.d.leanTermed = map[string]time.Time{id: termed}
		g.d.mu.Unlock()
		reapAt(g, termed.Add(g.d.leanGrace()-time.Nanosecond))
		wantKills(t, g)
		reapAt(g, termed.Add(g.d.leanGrace()))
		wantKills(t, g, kill(g))
	})

	t.Run("cancelled_before_a_restart_starts_the_grace_on_the_first_pass", func(t *testing.T) {
		g := newReapGate(t, 0)
		g.rec.StartedAt = g.now.Add(-time.Minute)
		g.rec.Cancelled = true // persisted; this hub never saw the SIGTERM
		g.sameIncarnation()
		g.store(true)
		reapAt(g, g.now)
		wantKills(t, g)
		g.d.mu.Lock()
		at, ok := g.d.leanTermed[runID(g.rec)]
		g.d.mu.Unlock()
		if !ok || !at.Equal(g.now) {
			t.Fatalf("leanTermed = %v %v, want the first pass's %v", at, ok, g.now)
		}
		reapAt(g, g.now.Add(g.d.leanGrace()-time.Nanosecond))
		wantKills(t, g)
		reapAt(g, g.now.Add(g.d.leanGrace()))
		wantKills(t, g, kill(g))
	})

	t.Run("cancelled_pre_incarnation_unverified_identity_is_not_killed", func(t *testing.T) {
		g := newReapGate(t, 4242)
		withProcHook(t, func(int) (uint64, error) { return 4243, nil })
		g.rec.StartedAt = g.now.Add(-time.Minute)
		g.rec.Cancelled = true
		g.preIncarnation()
		g.store(true)
		reapAt(g, g.now)
		reapAt(g, g.now.Add(g.d.leanGrace()))
		wantKills(t, g)
		if recs := g.d.snapshot(); len(recs) != 1 || finished(recs[0]) {
			t.Errorf("records = %+v, want the run left live: under the cap a failed gate only withholds the SIGKILL", recs)
		}
		if g.logs.Len() != 0 {
			t.Errorf("logged %q, want nothing", g.logs.String())
		}
	})

	t.Run("live_run_under_the_cap_is_left_alone", func(t *testing.T) {
		g := newReapGate(t, 0)
		g.rec.StartedAt = g.now.Add(-time.Minute)
		g.sameIncarnation()
		g.store(true)
		reapAt(g, g.now)
		reapAt(g, g.now.Add(g.d.leanGrace()))
		wantKills(t, g)
		if len(g.d.leanTermed) != 0 {
			t.Errorf("leanTermed = %v, want nothing noted", g.d.leanTermed)
		}
	})

	t.Run("a_finished_run_forgets_its_sigterm", func(t *testing.T) {
		g := newReapGate(t, 0)
		at := g.now.UTC()
		g.rec.FinishedAt = &at
		g.store(true)
		g.d.mu.Lock()
		g.d.leanTermed = map[string]time.Time{runID(g.rec): g.now}
		g.d.mu.Unlock()
		reapAt(g, g.now)
		if len(g.d.leanTermed) != 0 {
			t.Errorf("leanTermed = %v, want it emptied once the run finished", g.d.leanTermed)
		}
		wantKills(t, g)
	})
}

// termImmune is a fake claude that ignores SIGTERM and says it's up on
// the fifo $LEAN_UP once it does.
const termImmune = `trap '' TERM
echo up >"$LEAN_UP"
while :; do sleep 0.1; done
`

// startTermImmune dispatches a termImmune run on the hub, under the cap
// maxRun (0 for the default), and returns once the agent is ignoring
// SIGTERM.
func startTermImmune(t *testing.T, maxRun time.Duration) (*Dispatcher, Record) {
	t.Helper()
	fifo := filepath.Join(t.TempDir(), "up")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEAN_UP", fifo)
	d, co := leanDispatcher(t, termImmune)
	d.opts.LeanMaxRun = maxRun
	rec, err := d.DispatchIn(context.Background(), leanTask, leanItem(), d.localMachine(), co, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-rec.PID, syscall.SIGKILL) })
	up := make(chan error, 1)
	go func() {
		f, err := os.Open(fifo) // blocks until the agent opens it to write
		if err == nil {
			_, err = bufio.NewReader(f).ReadString('\n')
			_ = f.Close()
		}
		up <- err
	}()
	select {
	case err := <-up:
		if err != nil {
			t.Fatalf("the agent never said it was up: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the agent never started")
	}
	return d, rec
}

// A TERM-immune agent past the cap ends: SIGTERM, then SIGKILL once the
// grace is up, and the run finishes as stopped.
func TestLean_KillsLocalRunPastCapThatIgnoresTerm(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	// A cap the run is soon past, rather than an aged record: the run's
	// own finish finds its record by StartedAt, and judges the stop
	// against the real clock.
	d, rec := startTermImmune(t, time.Millisecond)
	now := rec.StartedAt.Add(time.Second)
	d.mu.Lock()
	d.reapLeanLocked(now)
	d.reapLeanLocked(now.Add(d.leanGrace()))
	d.mu.Unlock()
	got := waitRun(t, d)
	if got.ExitCode == nil || *got.ExitCode != 1 || got.FailReason != "stopped after 1ms" {
		t.Errorf("outcome = %v %q, want stopped after 1ms", got.ExitCode, got.FailReason)
	}
}

// Cancelling a TERM-immune agent on the hub notes when its SIGTERM went
// out, and the reaper SIGKILLs it once that is leanGrace old: the run
// finishes as cancelled instead of holding its checkout and slot.
func TestLean_CancelKillsLocalRunThatIgnoresTerm(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	d, rec := startTermImmune(t, 0)
	before := time.Now()
	if err := d.CancelRun(context.Background(), runID(rec)); err != nil {
		t.Fatal(err)
	}
	after := time.Now()
	d.mu.Lock()
	termed, ok := d.leanTermed[runID(rec)]
	d.mu.Unlock()
	if !ok || termed.Before(before) || termed.After(after) {
		t.Fatalf("leanTermed = %v %v, want the cancel's SIGTERM between %v and %v", termed, ok, before, after)
	}
	d.mu.Lock()
	d.reapLeanLocked(termed.Add(d.leanGrace()))
	d.mu.Unlock()
	got := waitRun(t, d)
	if got.FailReason != cancelReason {
		t.Errorf("reason = %q, want %q", got.FailReason, cancelReason)
	}
	d.mu.Lock()
	d.reapLeanLocked(time.Now())
	left := len(d.leanTermed)
	d.mu.Unlock()
	if left != 0 {
		t.Errorf("leanTermed keeps %d entries after the run finished, want none", left)
	}
}
