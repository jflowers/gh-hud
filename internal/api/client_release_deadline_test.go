package api

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/hub/hubtest"
	"github.com/jflowers/gh-hud/internal/releases"
)

// deadlineScale compresses a release walk's seconds into test
// milliseconds: the 90s worst-case walk (#549) runs as 90ms, and the
// budgets — ReleasePlan's old 1m, its 2m since FR-004 (client.go), a
// caller's 30s — scale by the same factor so the arithmetic below
// stays true to production.
const deadlineScale = 1000 // 1s of walk time -> 1ms of test time

// scaledAt compresses d into test time.
func scaledAt(d time.Duration) time.Duration { return d / deadlineScale }

// slowReleaseHub is the fake seam for a long walk back: ReleasePlan
// answers after delay, and a call going away mid-walk ends the wait
// with the ctx's own error, the way the hub's walk does. It records
// the budget the last request ctx carried, so a test can pin the
// deadline ReleasePlan applied.
type slowReleaseHub struct {
	*hubtest.Fake
	delay time.Duration

	mu      sync.Mutex
	budget  time.Duration // left on the last request ctx when it carried one
	carried bool          // whether the last request ctx had a deadline
}

// ReleasePlan answers after the walk's delay, or ends with ctx's error.
func (s *slowReleaseHub) ReleasePlan(ctx context.Context, repo, tag string) (*releases.Plan, error) {
	if d, ok := ctx.Deadline(); ok {
		s.mu.Lock()
		s.budget, s.carried = time.Until(d), true
		s.mu.Unlock()
	}
	timer := time.NewTimer(s.delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
	}
	// The timer fired, but a canceled ctx still wins: a starved
	// goroutine wakes to both ready, and the deadline is the truer
	// answer for the caller watching its own clock.
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}
	return s.Fake.ReleasePlan(ctx, repo, tag)
}

// sawBudget reports what the last request ctx carried.
func (s *slowReleaseHub) sawBudget() (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.budget, s.carried
}

// TestReleasePlanDeadline_TwoMinutesFitsLongWalk pins FR-004: a
// release walk that outlasts ReleasePlan's old 1m budget — the 90s
// worst case of ~150 serial GitHub calls — finishes under the 2m
// deadline client.go now applies, while the same walk under the old
// budget dies with context.DeadlineExceeded. Seconds compress to
// milliseconds (deadlineScale), so the walk runs as 90ms and the old
// budget as 60ms; the 2m the client applies is real time, and the hub
// records nearly all of it crossing the wire.
func TestReleasePlanDeadline_TwoMinutesFitsLongWalk(t *testing.T) {
	walk := scaledAt(90 * time.Second)     // the walk that outgrew the old budget
	oldBudget := scaledAt(time.Minute)     // ReleasePlan's budget before FR-004
	newBudget := scaledAt(2 * time.Minute) // the FR-004 deadline client.go applies
	if walk <= oldBudget || walk >= newBudget {
		t.Fatalf("scale broken: walk %v must outlast the old budget %v and fit the new %v", walk, oldBudget, newBudget)
	}

	hub := &slowReleaseHub{Fake: &hubtest.Fake{Release: &releases.CutResult{Plan: samplePlan()}}, delay: walk}
	c, _ := serve(t, sockPath(t), hub)

	// The old harness: a caller ctx carrying ReleasePlan's former 1m
	// budget cuts the walk off mid-flight.
	start := time.Now()
	oldCtx, cancel := context.WithTimeout(t.Context(), oldBudget)
	defer cancel()
	p, err := c.ReleasePlan(oldCtx, "acme/tool", "v2.0.0")
	elapsed := time.Since(start)
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("under the old budget: plan %v, err %v; want context.DeadlineExceeded", p, err)
	}
	if p != nil {
		t.Errorf("under the old budget: plan = %+v, want none", p)
	}
	if elapsed < oldBudget || elapsed >= walk {
		t.Errorf("under the old budget: elapsed = %v, want the %v budget firing before the %v walk ends", elapsed, oldBudget, walk)
	}

	// The same walk with no deadline of its own finishes: the client's
	// 2m (FR-004) leaves room for it.
	start = time.Now()
	p, err = c.ReleasePlan(t.Context(), "acme/tool", "v2.0.0")
	elapsed = time.Since(start)
	if err != nil || !reflect.DeepEqual(p, samplePlan()) {
		t.Fatalf("under the 2m budget: plan %v, err %v; want the planned release", p, err)
	}
	if elapsed < walk {
		t.Errorf("under the 2m budget: elapsed = %v, want the full %v walk", elapsed, walk)
	}
	if hub.Called("ReleasePlan acme/tool v2.0.0") != 1 {
		t.Errorf("hub calls = %q; want the finished walk alone", hub.Calls)
	}
	// The hub saw ~2m of budget — FR-004's deadline, past the old 1m
	// and under the Mac app's 3-minute wait — not a scaled stand-in.
	if budget, carried := hub.sawBudget(); !carried || budget < 90*time.Second || budget >= 3*time.Minute {
		t.Errorf("budget the hub saw = %v (carried %v); want ~2m", budget, carried)
	}
}

// TestReleasePlanDeadline_CallerDeadlineWins: withDeadline applies
// ReleasePlan's 2m only when the caller brings no deadline of its own.
// A caller's tighter 30s budget still ends the call while the hub is
// mid-walk, scaled here to 30ms against the 90ms walk.
func TestReleasePlanDeadline_CallerDeadlineWins(t *testing.T) {
	walk := scaledAt(90 * time.Second)
	callerBudget := scaledAt(30 * time.Second) // the caller's own, tighter deadline
	if callerBudget >= walk {
		t.Fatalf("scale broken: caller budget %v must be tighter than the walk %v", callerBudget, walk)
	}

	hub := &slowReleaseHub{Fake: &hubtest.Fake{Release: &releases.CutResult{Plan: samplePlan()}}, delay: walk}
	c, _ := serve(t, sockPath(t), hub)

	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), callerBudget)
	defer cancel()
	p, err := c.ReleasePlan(ctx, "acme/tool", "v2.0.0")
	elapsed := time.Since(start)

	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, plan %v; want context.DeadlineExceeded", err, p)
	}
	if p != nil {
		t.Errorf("plan = %+v, want none", p)
	}
	if elapsed < callerBudget || elapsed >= walk {
		t.Errorf("elapsed = %v, want the caller's %v firing before the walk's %v", elapsed, callerBudget, walk)
	}
	if n := hub.Called("ReleasePlan acme/tool v2.0.0"); n != 0 {
		t.Errorf("hub answered %d times; the caller's deadline should have cut the walk short", n)
	}
}
