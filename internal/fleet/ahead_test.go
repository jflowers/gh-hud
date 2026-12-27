package fleet

import (
	"context"
	"slices"
	"testing"

	"github.com/jflowers/gh-hud/internal/dispatch"
)

// aheadHarness is a rollout in progress: m1 (the canary) has the target, m2
// is busy, then m3, m4 and the hub. The ranges can't be read, so every
// machine needs a drain.
func aheadHarness(t *testing.T, dir string, edit func(*harness)) *harness {
	t.Helper()
	applied := map[string]string{"m1": targetSHA, "m2": oldSHA, "m3": oldSHA, "m4": oldSHA, "hub": oldSHA}
	return newHarnessWith(t, dir, applied, func(h *harness, o *Options) {
		o.Machines = nil
		for _, n := range []string{"m1", "m2", "m3", "m4"} {
			o.Machines = append(o.Machines, dispatch.Machine{Name: n, SSH: n, Max: 2, Enabled: true})
			h.sched.live[n] = liveCount{ok: true}
		}
		o.Machines = append(o.Machines, dispatch.Machine{Name: "hub", Max: 2, Enabled: true, Local: true})
		h.sched.live["m2"] = liveCount{agents: 1, ok: true}
		if edit != nil {
			edit(h)
		}
	})
}

// check compares every machine's state, in order, the applies so far, and
// who is out of placement.
func (h *harness) check(t *testing.T, states []State, applies, drained []string) {
	t.Helper()
	var got []State
	for _, ms := range h.coord.Snapshot().Machines {
		got = append(got, ms.State)
	}
	if !slices.Equal(got, states) {
		t.Errorf("states = %v, want %v", got, states)
	}
	var want []string
	for _, m := range applies {
		want = append(want, m+" "+targetSHA)
	}
	if !slices.Equal(h.run.applyCalls, want) {
		t.Errorf("applies = %v, want %v", h.run.applyCalls, want)
	}
	if !slices.Equal(h.sched.drain, drained) {
		t.Errorf("out of placement = %v, want %v", h.sched.drain, drained)
	}
}

// Idle machines go ahead of a busy one, in order; a busy one behind it
// keeps its agents and its placement; the hub stays last.
func TestRollAhead_IdleMachinesGoAhead(t *testing.T) {
	h := aheadHarness(t, t.TempDir(), func(h *harness) { h.sched.live["m3"] = liveCount{records: 1, ok: true} })
	h.coord.poll(context.Background())
	h.check(t, []State{StateCurrent, StateDraining, StatePending, StateCurrent, StatePending}, []string{"m4"}, []string{"m2"})

	h.sched.live["m3"] = liveCount{ok: true}
	h.coord.step(context.Background())
	h.check(t, []State{StateCurrent, StateDraining, StateCurrent, StateCurrent, StatePending}, []string{"m4", "m3"}, []string{"m2"})

	h.sched.live["m2"] = liveCount{ok: true}
	h.coord.step(context.Background())
	h.check(t, []State{StateCurrent, StateCurrent, StateCurrent, StateCurrent, StateCurrent}, []string{"m4", "m3", "m2", "hub"}, nil)
}

// Until a machine has taken the commit, none goes ahead of the canary.
func TestRollAhead_WaitsForTheCanary(t *testing.T) {
	h := aheadHarness(t, t.TempDir(), func(h *harness) {
		h.run.applied["m1"] = oldSHA
		h.sched.live["m1"] = liveCount{agents: 1, ok: true}
	})
	h.coord.poll(context.Background())
	h.check(t, []State{StateDraining, StatePending, StatePending, StatePending, StatePending}, nil, []string{"m1"})
}

// A machine whose range needs no drain goes ahead with its agents running.
func TestRollAhead_UndrainedGoesAheadBusy(t *testing.T) {
	h := aheadHarness(t, t.TempDir(), func(h *harness) {
		mixedRange(h.gh)
		h.run.planOut = map[string]string{"m2": planned("file x"), "m3": planned(), "m4": planned("file x")}
		h.run.ansiblePlanOut = map[string]string{"m3": "fleet-ansible-plan: none m3 x\n"}
		h.sched.live["m3"] = liveCount{agents: 3, ok: true}
		h.sched.live["m4"] = liveCount{agents: 3, ok: true}
	})
	h.coord.poll(context.Background())
	h.check(t, []State{StateCurrent, StateDraining, StateCurrent, StatePending, StatePending}, []string{"m3"}, []string{"m2"})
	if want := []string{"m3 " + undrainedEnv + "=1"}; !slices.Equal(h.run.envCalls, want) {
		t.Errorf("env = %v, want %v", h.run.envCalls, want)
	}
}

// A waiting machine is probed once per target, not on every drain tick.
func TestRollAhead_ProbesOnce(t *testing.T) {
	h := aheadHarness(t, t.TempDir(), func(h *harness) {
		h.sched.live["m3"] = liveCount{records: 1, ok: true}
		h.sched.live["m4"] = liveCount{ok: false} // unknown is not idle
	})
	h.coord.poll(context.Background())
	for range 3 {
		h.coord.step(context.Background())
	}
	h.check(t, []State{StateCurrent, StateDraining, StatePending, StatePending, StatePending}, nil, []string{"m2"})
	if h.sched.drained["m3"] || h.sched.drained["m4"] {
		t.Errorf("a machine that isn't idle left placement: %v", h.sched.drained)
	}
	if h.gh.compareCalls != 3 {
		t.Errorf("compares = %d, want one each for m2, m3 and m4", h.gh.compareCalls)
	}
	h.gh.sha = nextSHA
	h.coord.poll(context.Background())
	// m1 takes it, then m2, m3 and m4 are each asked again.
	if h.gh.compareCalls != 3+4 {
		t.Errorf("compares after a new target = %d, want 7", h.gh.compareCalls)
	}
	for _, n := range []string{"m3", "m4"} {
		if p := h.coord.machineLocked(n).ahead; p == nil || p.target != nextSHA {
			t.Errorf("%s keeps %+v, want a probe of the new target", n, p)
		}
	}
}

// An agent that starts between the idle check and the drain sends the
// machine back in line, and back into placement.
func TestRollAhead_AgentStartsInBetween(t *testing.T) {
	h := aheadHarness(t, t.TempDir(), func(h *harness) {
		h.sched.live["m4"] = liveCount{agents: 1, ok: true}
		h.sched.onLive = func(m string) {
			if m == "m3" {
				h.sched.live["m3"] = liveCount{agents: 1, ok: true}
			}
		}
	})
	h.coord.poll(context.Background())
	h.check(t, []State{StateCurrent, StateDraining, StatePending, StatePending, StatePending}, nil, []string{"m2"})
	if ms := stateOf(t, h.coord.Snapshot(), "m3"); ms.DrainWhy != "" {
		t.Errorf("m3 still says why it drains: %q", ms.DrainWhy)
	}
	calls := h.gh.compareCalls
	h.coord.step(context.Background())
	if h.gh.compareCalls != calls {
		t.Errorf("m3 was probed again (%d compares, had %d)", h.gh.compareCalls, calls)
	}
}

// A failure ahead pauses the rollout before the next machine, and a failed
// machine stops the ones after it even once resumed.
func TestRollAhead_FailureStopsIt(t *testing.T) {
	h := aheadHarness(t, t.TempDir(), func(h *harness) { h.run.applyFail["m3"] = "fleet-apply: FAIL boom\n" })
	h.coord.poll(context.Background())
	want := []State{StateCurrent, StateDraining, StateFailed, StatePending, StatePending}
	h.check(t, want, []string{"m3"}, []string{"m2", "m3"})
	if !h.coord.Paused() {
		t.Error("not paused after a failure ahead")
	}
	h.coord.SetPaused(false)
	h.coord.step(context.Background())
	h.check(t, want, []string{"m3"}, []string{"m2", "m3"})
}

// Skipping the wait is for the machine that waits: one going ahead neither
// uses it nor, when it's pressed mid-apply, clears it.
func TestRollAhead_SkipWaitIsForTheWaitingMachine(t *testing.T) {
	h := aheadHarness(t, t.TempDir(), func(h *harness) { h.sched.live["m4"] = liveCount{agents: 1, ok: true} })
	h.run.onApply = func(m string) {
		if m == "m3" {
			h.coord.SkipWait()
		}
	}
	h.coord.poll(context.Background())
	if want := []string{"m3 " + targetSHA, "m2 " + targetSHA}; !slices.Equal(h.run.applyCalls, want) {
		t.Errorf("applies = %v, want %v", h.run.applyCalls, want)
	}
	if ms := stateOf(t, h.coord.Snapshot(), "m4"); ms.State != StateDraining {
		t.Errorf("m4 = %s, want draining: the skip was m2's", ms.State)
	}
}

func TestRollAhead_SkipWaitDoesntReachARestoredOne(t *testing.T) {
	h := aheadHarness(t, t.TempDir(), func(h *harness) { h.sched.live["m3"] = liveCount{agents: 1, ok: true} })
	h.coord.mu.Lock()
	h.coord.target = targetSHA
	h.coord.machineLocked("m3").State = StateDraining
	h.coord.skipWait = true
	h.coord.mu.Unlock()
	if !h.coord.doDrain(context.Background(), "m3", true) {
		t.Error("m3 applied on a skip that wasn't its own")
	}
	h.sched.live["m3"] = liveCount{ok: true}
	h.coord.mu.Lock()
	h.coord.machineLocked("m2").State = StateDraining
	h.coord.mu.Unlock()
	if h.coord.doDrain(context.Background(), "m3", true) {
		t.Fatal("idle m3 didn't apply")
	}
	h.coord.mu.Lock()
	defer h.coord.mu.Unlock()
	if !h.coord.skipWait {
		t.Error("m3 used up the skip")
	}
}

// A hub restart while a machine goes ahead finds both draining; the one
// caught mid-apply finishes without waiting for the busy one.
func TestRollAhead_ResumesAfterARestart(t *testing.T) {
	dir := t.TempDir()
	h := aheadHarness(t, dir, nil)
	h.coord.mu.Lock()
	h.coord.target = targetSHA
	h.coord.machineLocked("m2").State = StateDraining
	h.coord.machineLocked("m3").State = StateApplying
	h.coord.persistLocked()
	h.coord.mu.Unlock()

	h = aheadHarness(t, dir, func(h *harness) { h.sched.live["m4"] = liveCount{agents: 1, ok: true} })
	h.coord.poll(context.Background())
	h.check(t, []State{StateCurrent, StateDraining, StateCurrent, StatePending, StatePending}, []string{"m3"}, []string{"m2"})
}
