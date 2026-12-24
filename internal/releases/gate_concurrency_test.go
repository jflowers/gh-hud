package releases

// Pinning the gate's cancelled-job concurrency (task 4.2 of
// release-walkback-observability): task 4.1 moved ciCheck's unacquiredMacOS
// lookups into an errgroup bounded at four (SetLimit(4), FR-006/D4) whose
// first error cancels the rest, each lookup writing its answer into its own
// slot so the two-pass classification keeps the check runs' order. These
// tests pin that contract from the outside, by rendezvous rather than
// wall-clock arithmetic — assertions on measured durations flake under
// -race/-shuffle, but a lookup blocked in the fake is in flight, holding an
// errgroup slot, and that is a fact no scheduler can take away: the three
// reads of a three-job commit are in flight at once (a serial gate
// deadlocks against that rendezvous), a fifth never starts while four hold
// the bound's slots, the verdict comes out byte for byte what the serial
// lookups gave, and a context cancelled mid-fan-out returns promptly with
// the context error, no lookup completing behind it.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	// gateLimit is the fan-out bound ciCheck promises (gate.go's SetLimit).
	gateLimit = 4

	// concurrentJobs is how many macOS jobs the overlap fixture's commit
	// had cancelled before any runner took them: enough to overlap, under
	// the fan-out's bound so all three run at once.
	concurrentJobs = 3

	// boundJobs is how many cancelled jobs the bound fixture carries: one
	// past the bound in every wave, so back-pressure — not the fixture —
	// decides what runs when.
	boundJobs = 8

	// stuckJobDelay is the slow read the cancellation fake's job lookups
	// are stuck in. Cancellation must end them long before it runs out; a
	// lookup that answers once it did has completed, which the
	// cancellation test reads as the cancellation never reaching it.
	stuckJobDelay = 2 * time.Second

	// fanOutTimeout bounds waiting for job lookups to reach their
	// rendezvous, under stuckJobDelay so none completes while the test is
	// still waiting to cancel. A lookup that hasn't announced itself by
	// then never started.
	fanOutTimeout = time.Second

	// noFifthTimeout bounds watching for a lookup past the bound while
	// gateLimit hold the slots: none can start — the bound holds them —
	// so any entry inside this window breaks it. A broken bound enters
	// immediately, well inside the window; a holding one never enters at
	// all, so the timeout cannot flake on a slow runner.
	noFifthTimeout = 250 * time.Millisecond

	// abortTimeout bounds ciCheck's return after cancellation, past
	// stuckJobDelay so a lost cancellation still records its completions
	// before the guard fires.
	abortTimeout = 3 * time.Second

	// promptCancelReturn is how fast ciCheck must return once its context
	// is cancelled: the fake answers a done context immediately, so
	// anything near stuckJobDelay means the cancellation didn't propagate.
	// A second, not a tighter bound, so a loaded -race runner can't flake
	// it — it still proves the return didn't wait out the stuck read.
	promptCancelReturn = time.Second
)

// concurrentSHA is the fixture's commit; concurrentDetail is the verdict the
// serial lookups gave it before task 4.1 overlapped them — skipped jobs in
// check-runs order — and what the concurrent lookups must repeat byte for
// byte.
const (
	concurrentSHA    = "4444444ddddddddddddddddddddddddddddddddd"
	concurrentDetail = "every check passed on 4444444 (never got a macOS runner: " +
		"build (macos-14) 1, build (macos-14) 2, build (macos-14) 3)"
)

// jobPrefix is the fake repo's Actions job path; jobPath is job id's read.
const jobPrefix = "repos/acme/tool/actions/jobs/"

func jobPath(id int) string {
	return fmt.Sprintf("%s%d", jobPrefix, id)
}

// newConcurrentFixture is the GitHub state the concurrency tests run
// against: one commit with no ci_checks whose check runs are a green Lint
// plus jobs macOS GitHub cancelled before any runner took them — the shape
// ciCheck pays one actions/jobs read per cancelled job for. The commit's
// parent read is deliberately absent: that one is walkBack's, not the
// gate's.
func newConcurrentFixture(jobs int) map[string]string {
	runs := `{"name": "Lint", "status": "completed", "conclusion": "success"}`
	for id := 1; id <= jobs; id++ {
		runs += fmt.Sprintf(`, {"id": %d, "name": "build (macos-14) %d", "status": "completed", "conclusion": "cancelled"}`, id, id)
	}
	resp := map[string]string{
		runsPath(concurrentSHA): `{"check_runs": [` + runs + `]}`,
	}
	for id := 1; id <= jobs; id++ {
		resp[jobPath(id)] = `{"runner_name": "", "steps": [], "labels": ["macos-14"]}`
	}
	return resp
}

// concurrentDetailOf is the detail a green fixture with jobs cancelled
// unacquired macOS jobs must produce: every job skipped, in check-runs
// order.
func concurrentDetailOf(jobs int) string {
	names := make([]string, jobs)
	for i := range names {
		names[i] = fmt.Sprintf("build (macos-14) %d", i+1)
	}
	return "every check passed on 4444444 (never got a macOS runner: " + strings.Join(names, ", ") + ")"
}

// gateBarrierAPI is fakeAPI whose job lookups announce themselves and then
// block until the test releases them: every lookup is in flight — holding
// one of the errgroup's slots — from its announcement until the release, so
// overlap and bounds are observed as rendezvous, not measured durations.
// check-runs pages pass straight through: only the fan-out waits.
type gateBarrierAPI struct {
	*fakeAPI
	entered chan string
	release chan struct{}
}

// REST serves every path from the canned state except the job lookups:
// those announce themselves on entered, then hold their slot until the test
// closes release (or the context ends, the cancellation path).
func (f *gateBarrierAPI) REST(ctx context.Context, path string, out any) error {
	if !strings.HasPrefix(path, jobPrefix) {
		return f.fakeAPI.REST(ctx, path, out)
	}
	select {
	case f.entered <- path:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-f.release:
		return f.fakeAPI.REST(ctx, path, out)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// awaitEntered waits for n job lookups to reach their rendezvous, failing
// the test if fanOutTimeout passes without one.
func awaitEntered(t *testing.T, f *gateBarrierAPI, n int) []string {
	t.Helper()
	paths := make([]string, 0, n)
	for len(paths) < n {
		select {
		case p := <-f.entered:
			paths = append(paths, p)
		case <-time.After(fanOutTimeout):
			t.Fatalf("%d of %d job lookups in flight: they never fanned out", len(paths), n)
		}
	}
	return paths
}

// drainEntered takes whatever lookups remain in the rendezvous buffer.
func drainEntered(f *gateBarrierAPI) []string {
	var paths []string
	for {
		select {
		case p := <-f.entered:
			paths = append(paths, p)
		default:
			return paths
		}
	}
}

// assertJobReads says the fixture's one check-runs page and jobs job
// lookups — one read each, no parent read (that one is walkBack's) — is all
// the REST traffic ciCheck made.
func assertJobReads(t *testing.T, f *fakeAPI, jobs int) {
	t.Helper()
	f.mu.Lock()
	calls := make(map[string]int, len(f.calls)+1)
	for p, n := range f.calls {
		calls[p] = n
	}
	f.mu.Unlock()
	if got := calls[runsPath(concurrentSHA)]; got != 1 {
		t.Errorf("the check-runs page was read %d times, want once", got)
	}
	total := 1
	for id := 1; id <= jobs; id++ {
		if got := calls[jobPath(id)]; got != 1 {
			t.Errorf("job %d was read %d times, want once", id, got)
		}
		total++
	}
	for p, n := range calls {
		if strings.HasPrefix(p, jobPrefix) || p == runsPath(concurrentSHA) {
			continue
		}
		t.Errorf("ciCheck also requested %s (%d times): the parent read is walkBack's, not the gate's", p, n)
	}
}

// TestConcurrent_JobLookupsOverlap pins the fan-out's shape by rendezvous:
// all three of a three-job commit's actions/jobs reads are in flight at
// once — each announced and holding an errgroup slot before the test
// releases any, which a serial gate can never do (the second lookup never
// starts while the first blocks) — and ciCheck alone still costs exactly
// one check-runs page plus one read per cancelled job: the parent read is
// walkBack's, not the gate's.
func TestConcurrent_JobLookupsOverlap(t *testing.T) {
	f := &gateBarrierAPI{
		fakeAPI: &fakeAPI{resp: newConcurrentFixture(concurrentJobs)},
		entered: make(chan string, concurrentJobs),
		release: make(chan struct{}),
	}

	done := make(chan error, 1)
	go func() {
		_, err := ciCheck(t.Context(), f, "acme/tool", concurrentSHA, nil)
		done <- err
	}()

	paths := awaitEntered(t, f, concurrentJobs)
	want := make(map[string]bool, concurrentJobs)
	for id := 1; id <= concurrentJobs; id++ {
		want[jobPath(id)] = true
	}
	for _, p := range paths {
		if !want[p] {
			t.Errorf("job lookup %s isn't one of the fixture's %d jobs", p, concurrentJobs)
		}
	}
	close(f.release)

	if err := <-done; err != nil {
		t.Fatal(err)
	}
	assertJobReads(t, f.fakeAPI, concurrentJobs)
}

// TestConcurrent_BoundHoldsAtFour pins the fan-out's bound (FR-006/D4): a
// commit with more cancelled jobs than SetLimit(4) runs exactly gateLimit
// lookups at once — no fifth starts while four hold the slots — and the
// back-pressure then carries the rest through: every job is read exactly
// once and the verdict still classifies all of them, in order, as skipped.
func TestConcurrent_BoundHoldsAtFour(t *testing.T) {
	f := &gateBarrierAPI{
		fakeAPI: &fakeAPI{resp: newConcurrentFixture(boundJobs)},
		entered: make(chan string, boundJobs),
		release: make(chan struct{}),
	}

	done := make(chan error, 1)
	var c Check
	go func() {
		var err error
		c, err = ciCheck(t.Context(), f, "acme/tool", concurrentSHA, nil)
		done <- err
	}()

	// First wave: exactly the bound's worth of lookups reach the rendezvous.
	awaitEntered(t, f, gateLimit)
	// The bound: a fifth lookup starting while four hold the slots breaks
	// it. None can — the errgroup's limit holds them — so this window
	// stays quiet however slow the runner is.
	select {
	case p := <-f.entered:
		t.Fatalf("job lookup %s started while %d held the slots: the SetLimit(%d) bound doesn't hold", p, gateLimit, gateLimit)
	case <-time.After(noFifthTimeout):
	}
	// Back-pressure: release the first wave and the rest flow through.
	close(f.release)

	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if rest := len(drainEntered(f)); gateLimit+rest != boundJobs {
		t.Errorf("%d of %d job lookups ran: the back-pressure never released the rest", gateLimit+rest, boundJobs)
	}
	if !c.OK {
		t.Fatalf("ciCheck = %+v, want the fixture green with its macOS jobs skipped", c)
	}
	if c.Detail != concurrentDetailOf(boundJobs) {
		t.Errorf("Detail = %q, want %q", c.Detail, concurrentDetailOf(boundJobs))
	}
	assertJobReads(t, f.fakeAPI, boundJobs)
}

// TestConcurrent_VerdictMatchesSerial pins the fan-out's verdict: the same
// fixture through ciCheck says exactly what the serial lookups said — OK,
// the ci check, and byte for byte the detail with the
// never-got-a-macOS-runner annotation and the skipped jobs in check-runs
// order. The lookups answer in whatever order they answer in; the two-pass
// classification isn't allowed to show it.
func TestConcurrent_VerdictMatchesSerial(t *testing.T) {
	f := &fakeAPI{resp: newConcurrentFixture(concurrentJobs)}

	c, err := ciCheck(t.Context(), f, "acme/tool", concurrentSHA, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !c.OK {
		t.Errorf("OK = %v, want true: the cancelled jobs never got a runner, so they're skipped, not failed", c.OK)
	}
	if c.Name != CheckCI {
		t.Errorf("Name = %q, want %q", c.Name, CheckCI)
	}
	if c.Detail != concurrentDetail {
		t.Errorf("Detail = %q, want %q", c.Detail, concurrentDetail)
	}
}

// gateAbort is one job lookup the cancellation fake returned because its
// context was done.
type gateAbort struct {
	path string
	at   time.Time
}

// gateCancelAPI is fakeAPI whose job lookups stand in for a GitHub read that
// hangs: each blocks until its context is done. A lookup that returns
// because the context was cancelled records an abort; one that answers from
// the canned state — possible only when no cancellation reached it and the
// slow read ran out — records a completion, which the cancellation test
// reads as the propagation failing.
type gateCancelAPI struct {
	*fakeAPI
	started     chan struct{}
	mu          sync.Mutex
	completions []string
	aborts      []gateAbort
}

func newGateCancelAPI() *gateCancelAPI {
	return &gateCancelAPI{
		fakeAPI: &fakeAPI{resp: newConcurrentFixture(concurrentJobs)},
		started: make(chan struct{}, concurrentJobs),
	}
}

// REST answers every path from the canned state except the job lookups:
// those announce themselves, then block until their context is done.
func (f *gateCancelAPI) REST(ctx context.Context, path string, out any) error {
	if !strings.HasPrefix(path, jobPrefix) {
		return f.fakeAPI.REST(ctx, path, out)
	}
	f.started <- struct{}{}
	select {
	case <-ctx.Done():
		at := time.Now()
		err := ctx.Err()
		f.mu.Lock()
		f.aborts = append(f.aborts, gateAbort{path: path, at: at})
		f.mu.Unlock()
		return err
	case <-time.After(stuckJobDelay):
		err := f.fakeAPI.REST(ctx, path, out)
		f.mu.Lock()
		f.completions = append(f.completions, path)
		f.mu.Unlock()
		return err
	}
}

// TestConcurrent_MidFanOutCancellationAborts pins the fan-out's context
// plumbing: cancelling the caller's context while the job lookups are
// blocked makes ciCheck return promptly with an error wrapping the context
// error, and no lookup completes — the in-flight reads abort, none answers
// as though it had finished.
func TestConcurrent_MidFanOutCancellationAborts(t *testing.T) {
	f := newGateCancelAPI()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		_, err := ciCheck(ctx, f, "acme/tool", concurrentSHA, nil)
		done <- err
	}()

	// Mid-fan-out: wait until every job lookup is blocked inside the fake.
	for i := 1; i <= concurrentJobs; i++ {
		select {
		case <-f.started:
		case <-time.After(fanOutTimeout):
			t.Fatalf("%d of %d job lookups in flight: the cancelled jobs never fanned out", i-1, concurrentJobs)
		}
	}
	cancelledAt := time.Now()
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ciCheck returned %v, want an error wrapping %v", err, context.Canceled)
		}
		if since := time.Since(cancelledAt); since > promptCancelReturn {
			t.Errorf("ciCheck returned %s after cancellation, want it within %s", since, promptCancelReturn)
		}
	case <-time.After(abortTimeout):
		t.Fatal("ciCheck never returned after cancellation: the fan-out lost the caller's context")
	}

	f.mu.Lock()
	completions := append([]string(nil), f.completions...)
	aborts := append([]gateAbort(nil), f.aborts...)
	f.mu.Unlock()

	if len(completions) != 0 {
		t.Errorf("%d job lookups completed despite cancellation (%v): the cancelled context never reached them", len(completions), completions)
	}
	if len(aborts) != concurrentJobs {
		t.Fatalf("%d job lookups aborted, want %d", len(aborts), concurrentJobs)
	}
	for _, a := range aborts {
		if a.at.Before(cancelledAt) {
			t.Errorf("job lookup %s aborted before the cancellation: it ended on its own", a.path)
		}
	}
}

var _ API = (*gateBarrierAPI)(nil)
var _ API = (*gateCancelAPI)(nil)
