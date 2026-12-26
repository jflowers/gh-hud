package dispatch

import (
	"syscall"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

// withPlatformIdentity states whether this platform can supply process
// identity for the life of one subtest, restoring the original on
// cleanup. FR-004's window routes on this seam — a platform-wide
// condition the build-tagged platform files declare, never anything a
// pid read discovers — so every case here injects it instead of
// inheriting the build: unsupported is the proc_other.go build's state,
// supported the default the real readers keep.
func withPlatformIdentity(t *testing.T, supported bool) {
	t.Helper()
	orig := procIdentitySupported
	procIdentitySupported = supported
	t.Cleanup(func() { procIdentitySupported = orig })
}

// newWindowGate builds one FR-004 case's world: a local lean record a
// previous hub incarnation left behind, on a platform that cannot
// supply process identity. maxRun is set explicitly — the window is
// min(2·maxRun, 30m) and the cases pin both bounds — where
// newTestDispatcher would otherwise default to
// config.DefaultLeanMaxRun. The record started before the hub and is
// past the cap at every reap time the cases use; each case places that
// time with at.
func newWindowGate(t *testing.T, maxRun time.Duration) *reapGate {
	t.Helper()
	withPlatformIdentity(t, false)
	// The identity hook must never run in a window case: the window is
	// decided by the platform seam alone, and without this a regression
	// would read the host's own /proc instead of failing here.
	withProcHook(t, func(_ int) (uint64, error) {
		t.Errorf("the identity hook ran: FR-004's window is decided by the platform seam, never a pid read")
		return 0, nil
	})
	g := newReapGate(t, 4242) // a stored token, useless where no pid read can compare it
	g.d.optsMu.Lock()
	g.d.opts.LeanMaxRun = maxRun
	g.d.optsMu.Unlock()
	g.d.hubStartTime = g.now
	g.rec.StartedAt = g.now.Add(-maxRun - time.Minute)
	return g
}

// at sets the reap time — the reaper's injected clock — to
// hubStartTime + offset, so a case sits at an exact distance from the
// window with no sleep, poll or deadline.
func (g *reapGate) at(offset time.Duration) {
	g.now = g.d.hubStartTime.Add(offset)
}

// TestReapBoundedWindow_NoAutoKillAfterWindowExpiry pins FR-004: on a
// platform that cannot supply process identity, a previous
// incarnation's lean run is still capped inside a bounded window after
// the hub's start — min(2·leanMaxRun, 30 minutes) — and never
// signalled past it; where identity can be read, FR-002/FR-003 keep
// precedence and the window never applies.
func TestReapBoundedWindow_NoAutoKillAfterWindowExpiry(t *testing.T) {
	t.Run("unsupported_within_window_kills", func(t *testing.T) {
		// At the default cap (4h) the window is min(8h, 30m) = 30m.
		g := newWindowGate(t, config.DefaultLeanMaxRun)
		g.at(29 * time.Minute)
		g.store(true)
		g.reap()
		if len(g.kills) != 1 {
			t.Fatalf("kills = %v, want exactly one: 29m in, the window is open", g.kills)
		}
		if kill := g.kills[0]; kill.pgid != -g.rec.PID || kill.sig != syscall.SIGTERM {
			t.Errorf("kill = {pgid %d sig %v}, want the cap kill's exact target and signal {pgid %d sig %v}", kill.pgid, kill.sig, -g.rec.PID, syscall.SIGTERM)
		}
		if recs := g.d.snapshot(); len(recs) != 1 || finished(recs[0]) {
			t.Errorf("records = %+v, want the one run still live: a windowed kill is the cap kill, not a finish", recs)
		}
		if g.logs.Len() != 0 {
			t.Errorf("logged %q, want nothing: no kill was suppressed", g.logs.String())
		}
	})

	t.Run("unsupported_past_window_never_kills", func(t *testing.T) {
		g := newWindowGate(t, config.DefaultLeanMaxRun)
		g.at(31 * time.Minute)
		g.store(false)
		g.reap()
		g.assertSuppressed(t, "window-expiry")
	})

	t.Run("window_is_min_of_double_maxrun_and_thirty_minutes", func(t *testing.T) {
		// A 10m cap makes the window 20m. 25m in is past it but inside
		// a hardcoded 30m: no kill, or the min() collapsed to the 30m
		// bound alone.
		past := newWindowGate(t, 10*time.Minute)
		past.at(25 * time.Minute)
		past.store(false)
		past.reap()
		past.assertSuppressed(t, "window-expiry")

		// 15m in is inside the 20m window: the kill fires, or the
		// min() collapsed to the 2·maxRun bound alone.
		within := newWindowGate(t, 10*time.Minute)
		within.at(15 * time.Minute)
		within.store(true)
		within.reap()
		if len(within.kills) != 1 {
			t.Fatalf("kills = %v, want exactly one: 15m in, the 20m window is open", within.kills)
		}
		if kill := within.kills[0]; kill.pgid != -within.rec.PID || kill.sig != syscall.SIGTERM {
			t.Errorf("kill = {pgid %d sig %v}, want the cap kill's exact target and signal {pgid %d sig %v}", kill.pgid, kill.sig, -within.rec.PID, syscall.SIGTERM)
		}
	})

	t.Run("supported_platform_missing_token_past_window_is_missing_not_expiry", func(t *testing.T) {
		// Supported is the seam's default (the real readers keep it);
		// injected anyway so the case is hermetic on every build.
		withPlatformIdentity(t, true)
		g := newReapGate(t, 0) // no stored identity: FR-003
		// 45m past a hub whose default cap makes the window 30m, and
		// still the reason is FR-003's: wherever identity can be read,
		// the window never applies.
		g.now = g.d.hubStartTime.Add(45 * time.Minute)
		g.store(false)
		g.reap()
		g.assertSuppressed(t, "missing-stored-identity")
	})

	t.Run("hub_start_time_not_reset_by_state_load", func(t *testing.T) {
		d := newTestDispatcher(t, "refuse")
		stateDir := d.o().StateDir
		// A record whose start is nothing like a hub start, so a state
		// load that copied it into hubStartTime would show.
		rec := Record{
			Agent:     "claude",
			Ref:       "acme/r#7",
			PID:       4242,
			ProcStart: 4242,
			StartedAt: time.Now().Add(-48 * time.Hour),
		}
		d.mu.Lock()
		d.records = []Record{rec}
		err := d.saveStateLocked()
		d.mu.Unlock()
		if err != nil {
			t.Fatalf("saveStateLocked: %v", err)
		}
		first := d.hubStartTime
		d.Close()

		before := time.Now()
		next, err := New(Options{StateDir: stateDir})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer next.Close()
		after := time.Now()

		recs := next.snapshot()
		if len(recs) != 1 || !recs[0].StartedAt.Equal(rec.StartedAt) {
			t.Fatalf("the restarted hub loaded %+v, want the one saved record: the load ran and had its StartedAt to offer", recs)
		}
		if next.hubStartTime.Before(before) || next.hubStartTime.After(after) {
			t.Errorf("hubStartTime = %v, want a fresh instant in [%v, %v]: a state load must not reset it", next.hubStartTime, before, after)
		}
		if next.hubStartTime.Equal(first) {
			t.Errorf("hubStartTime = %v, want fresh, not the first hub's %v", next.hubStartTime, first)
		}
		if next.hubStartTime.Equal(rec.StartedAt) {
			t.Errorf("hubStartTime = %v, want fresh, not the loaded record's StartedAt %v", next.hubStartTime, rec.StartedAt)
		}
	})
}
