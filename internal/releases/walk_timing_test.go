package releases

// Timing the walk back (#859): a fake GitHub whose every REST call costs an
// injected delay drives NewPlan's walkBack through a 30-commit red run, so
// the walk's serial cost — per-commit latency, total wall time, call count —
// is measured evidence for sizing the ReleasePlan deadline (60s in
// internal/api/client.go today, 2m per task 3.1 of
// release-walkback-observability) instead of a guess. Design D1: measure
// before you fix.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// timingYML is the timing repo's release workflow: it calls ship with a tag
// input but passes no ci_checks, so ciCheck judges every check run and pays
// one actions/jobs call per cancelled macOS job.
const timingYML = `name: Release
on:
  workflow_dispatch:
    inputs:
      tag: { required: true, type: string }
jobs:
  release:
    uses: jflowers/ship/.github/workflows/tag-release.yml@b75cdbd500b23b273160103997dee113492e6a96 # v0.14.0
    with:
      tag: ${{ inputs.tag }}`

const (
	// timingChain is the fake's unreleased commits, every one red — more
	// than MaxWalk, so the walk gives up at its cap, never at the chain's
	// end or the latest tag's commit.
	timingChain = 45
	// timingTagIdx places v1.0.0's commit beyond the chain: the walk reads
	// the tag once (walkStop) but never reaches its commit.
	timingTagIdx = 60
	// timingPlanReads is the REST calls NewPlan makes around the walk: the
	// repo, its HEAD, its tags, its commits since the latest tag, the
	// workflows directory, the release workflow file, and the running
	// check's run list.
	timingPlanReads = 7
	// timingRunsList is the running check's run-list read, NewPlan's last
	// REST call.
	timingRunsList = "repos/acme/tool/actions/workflows/release.yml/runs?per_page=10"
)

// The budget comparison's numbers. The harness injects milliseconds per
// call instead of sleeping real seconds: the walk is serial — every call
// waits out its latency in turn — so a walk of W calls takes W×L at
// per-call latency L, and the budget verdicts scale the measured call
// counts arithmetically (the per-commit latency asserts check that the
// measured run really paid every injected delay). timingP50 and timingP95
// are the GitHub per-call latencies task 1.3 pins; releasePlanBudget is
// the Go client's ReleasePlan deadline today (internal/api/client.go
// withDeadline(ctx, time.Minute)), and proposedBudget is the 2m task 3.1
// changes it to.
const (
	timingP50 = 150 * time.Millisecond
	timingP95 = 300 * time.Millisecond

	releasePlanBudget = time.Minute
	proposedBudget    = 2 * time.Minute

	// budgetHeadroom is the multiple of its p95 serial worst case a
	// deadline must hold to safely cover the walk: real network jitter
	// stacks onto the per-call p95 latency, and one secondary-limit retry
	// window (design D6) stacks on top of that. Design D3 sizes 2m as
	// "~2x headroom" over the ~45s stressed p95 serial total; 60s holds
	// only 1.33x.
	budgetHeadroom = 2

	// injectedDelay is what one REST call costs in the harness: real
	// enough that every per-commit latency asserts its calls' delays,
	// small enough that the timing tests stay fast. The budget verdicts
	// scale the measured call counts to GitHub's pinned p50/p95
	// latencies instead of sleeping real seconds.
	injectedDelay = 2 * time.Millisecond
)

// timingSHA is commit i of the timing chain: 40 hex characters, so the
// walk's short SHA reads as the commit's index and the SHAs stay valid when
// task 5.4 starts checking hex.
func timingSHA(i int) string {
	return fmt.Sprintf("%07x%033x", i, i)
}

// timingCall is one REST call the timing fake served: its path, when it
// started, and when it returned.
type timingCall struct {
	path  string
	start time.Time
	end   time.Time
}

// walkTimingAPI is fakeAPI with a clock: every REST call sleeps the
// injected delay to stand in for GitHub's latency, and the fake records
// each call's path and start and end times so the walk's cost can be
// measured.
type walkTimingAPI struct {
	*fakeAPI
	mu        sync.Mutex
	delay     time.Duration
	cancelled int
	calls     []timingCall
}

// REST answers from the canned state after the injected delay, recording
// when the call started and returned.
func (f *walkTimingAPI) REST(ctx context.Context, path string, out any) error {
	start := time.Now()
	time.Sleep(f.delay)
	err := f.fakeAPI.REST(ctx, path, out)
	f.mu.Lock()
	f.calls = append(f.calls, timingCall{path: path, start: start, end: time.Now()})
	f.mu.Unlock()
	return err
}

// newWalkTimingAPI builds the GitHub state the timing walk runs against:
// acme/tool on main, tagged v1.0.0 at a commit older than its timingChain
// newest, every one of which failed CI — a failed Lint check run, plus
// cancelled unacquired macOS jobs on each.
func newWalkTimingAPI(cancelled int) *walkTimingAPI {
	f := &walkTimingAPI{
		fakeAPI: &fakeAPI{resp: map[string]string{
			"repos/acme/tool":                                        `{"default_branch": "main"}`,
			"repos/acme/tool/commits/main":                           `{"sha": "` + timingSHA(0) + `", "parents": [{"sha": "` + timingSHA(1) + `"}]}`,
			"repos/acme/tool/git/matching-refs/tags/v":               `[{"ref": "refs/tags/v1.0.0"}]`,
			"repos/acme/tool/compare/v1.0.0..." + timingSHA(0):       fmt.Sprintf(`{"ahead_by": %d, "commits": []}`, timingChain),
			"repos/acme/tool/contents/.github/workflows":             `[{"name": "release.yml", "type": "file"}]`,
			"repos/acme/tool/contents/.github/workflows/release.yml": `{"content": "` + b64(timingYML) + `"}`,
			timingRunsList:                   `{"workflow_runs": []}`,
			"repos/acme/tool/commits/v1.0.0": `{"sha": "` + timingSHA(timingTagIdx) + `", "parents": []}`,
		}},
		delay:     injectedDelay,
		cancelled: cancelled,
	}
	for i := 0; i < timingChain; i++ {
		parents := "[]"
		if i+1 < timingChain {
			parents = `[{"sha": "` + timingSHA(i+1) + `"}]`
		}
		f.resp["repos/acme/tool/commits/"+timingSHA(i)] = `{"sha": "` + timingSHA(i) + `", "parents": ` + parents + `}`
		runs := `{"name": "Lint", "status": "completed", "conclusion": "failure"}`
		for j := 0; j < cancelled; j++ {
			id := i*cancelled + j + 1
			runs += fmt.Sprintf(`, {"id": %d, "name": "build (macos-14) %d", "status": "completed", "conclusion": "cancelled"}`, id, j+1)
			f.resp[fmt.Sprintf("repos/acme/tool/actions/jobs/%d", id)] = `{"runner_name": "", "steps": [], "labels": ["macos-14"]}`
		}
		f.resp[runsPath(timingSHA(i))] = `{"check_runs": [` + runs + `]}`
	}
	return f
}

// commitTiming is what one walked commit's step cost.
type commitTiming struct {
	latency time.Duration
	calls   int
}

// walkTimingStats is what the harness measured for one variant's run.
type walkTimingStats struct {
	variant    string
	delay      time.Duration
	cancelled  int
	perCommit  []commitTiming
	walkCalls  int // REST calls inside the walk
	totalCalls int // every REST call NewPlan made
	walkTotal  time.Duration
	planTotal  time.Duration
}

// runWalkTiming drives NewPlan over the timing repo and returns the plan it
// built plus what the fake measured. It fails the test when the walk's
// shape breaks: not exactly MaxWalk check-runs pages, pages out of
// first-parent order, or a call after the walk that isn't the running
// check's run list.
func runWalkTiming(t *testing.T, variant string, cancelled int) (*Plan, walkTimingStats) {
	t.Helper()
	f := newWalkTimingAPI(cancelled)
	planStart := time.Now()
	p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"})
	if err != nil {
		t.Fatal(err)
	}
	s := walkTimingStats{variant: variant, delay: injectedDelay, cancelled: cancelled, planTotal: time.Since(planStart)}

	f.mu.Lock()
	calls := append([]timingCall(nil), f.calls...)
	f.mu.Unlock()
	s.totalCalls = len(calls)

	var pages []int // the walk's check-runs pages, in call order
	for i, c := range calls {
		if strings.HasSuffix(c.path, "/check-runs?per_page=100") {
			pages = append(pages, i)
		}
	}
	if len(pages) != MaxWalk {
		t.Fatalf("%d check-runs pages read, want the walk's %d", len(pages), MaxWalk)
	}
	for k, i := range pages {
		if calls[i].path != runsPath(timingSHA(k)) {
			t.Fatalf("check-runs page %d = %q, want %q: the walk left first-parent order", k, calls[i].path, runsPath(timingSHA(k)))
		}
	}
	if last := calls[len(calls)-1]; last.path != timingRunsList {
		t.Fatalf("last REST call = %q, want the running check's %q", last.path, timingRunsList)
	}

	// The walk is every call from its first check-runs page to the one
	// before the running check's run list.
	walkEnd := len(calls) - 2
	s.walkCalls = walkEnd - pages[0] + 1
	s.walkTotal = calls[walkEnd].end.Sub(calls[pages[0]].start)
	for k, i := range pages {
		ct := commitTiming{}
		if k+1 < len(pages) {
			ct.calls = pages[k+1] - i
			ct.latency = calls[pages[k+1]].start.Sub(calls[i].start)
		} else {
			ct.calls = walkEnd + 1 - i
			ct.latency = calls[walkEnd].end.Sub(calls[i].start)
		}
		s.perCommit = append(s.perCommit, ct)
	}
	return p, s
}

// assertWalkCost checks the walk's cost model against what the fake
// measured: MaxWalk check-runs pages, MaxWalk-1 parent reads, the latest
// tag's commit read once, and one actions/jobs call per cancelled job per
// commit — the ~60 calls for 30 red commits (150 with three cancelled jobs
// each) task 1.2's budget comment documents — plus timingPlanReads calls
// around the walk. Per-commit latency floors follow FR-006/D4: bounded
// per-commit concurrency for the cancelled-job lookups (errgroup
// SetLimit(4) in gate.go) puts a step's wall time near the max single-call
// delay across its overlapped lookups, not the sum of their delays.
func assertWalkCost(t *testing.T, s walkTimingStats) {
	t.Helper()
	wantWalk := MaxWalk + (MaxWalk - 1) + 1 + MaxWalk*s.cancelled
	if s.walkCalls != wantWalk {
		t.Errorf("the walk cost %d calls, want %d", s.walkCalls, wantWalk)
	}
	if want := wantWalk + timingPlanReads; s.totalCalls != want {
		t.Errorf("NewPlan made %d calls, want %d (%d around the walk)", s.totalCalls, want, timingPlanReads)
	}
	for k, ct := range s.perCommit {
		want := 1 + s.cancelled
		if k == 0 {
			want++ // the latest tag's commit, read when the walk first might reach it
		}
		if k < MaxWalk-1 {
			want++ // the parent read that moves the walk to the next commit
		}
		if ct.calls != want {
			t.Errorf("commit %d cost %d calls, want %d", k, ct.calls, want)
		}
		// The stressed variant's floor counts its serial calls plus one
		// overlapped job-lookup window (FR-006/D4); the baseline variant
		// (0 cancelled jobs) has nothing to overlap and keeps the serial
		// floor.
		floorCalls := want
		if s.cancelled > 0 {
			floorCalls = want - s.cancelled + 1
		}
		if floor := time.Duration(floorCalls) * s.delay; ct.latency < floor {
			t.Errorf("commit %d took %s, want at least %d × %s of injected delay", k, ct.latency, floorCalls, s.delay)
		}
	}
}

// assertRedWalkGaveUp checks the plan a red run produces: nothing to
// release, MaxWalk commits passed over with the failed Lint run blamed, and
// the CI check saying the walk gave up.
func assertRedWalkGaveUp(t *testing.T, p *Plan) {
	t.Helper()
	if p.SHA != "" || len(p.PassedOver) != MaxWalk {
		t.Fatalf("sha %q, %d passed over: the walk gave up with nothing green", p.SHA, len(p.PassedOver))
	}
	if got := p.PassedOver[0]; got != shortSHA(timingSHA(0))+": check runs failed: Lint" {
		t.Errorf("first passed over = %q, want %q", got, shortSHA(timingSHA(0))+": check runs failed: Lint")
	}
	want := shortSHA(timingSHA(0)) + ": check runs failed: Lint; none of the newest 30 commits on main passed CI"
	if c := checkOf(p, CheckCI); c.OK || c.Detail != want {
		t.Errorf("ci = %+v, want %q", c, want)
	}
}

// reportWalkTiming logs what one variant measured: per-commit latency, the
// walk's and the whole plan's totals and call counts, and the budget —
// whether the 60s ReleasePlan deadline (and the 2m task 3.1 proposes) would
// have fired at GitHub's p50/p95 per-call latencies.
func reportWalkTiming(t *testing.T, s walkTimingStats) {
	t.Helper()
	var fastest, slowest, sum time.Duration
	for _, ct := range s.perCommit {
		if fastest == 0 || ct.latency < fastest {
			fastest = ct.latency
		}
		if ct.latency > slowest {
			slowest = ct.latency
		}
		sum += ct.latency
	}
	t.Logf("%s: %d red commits, %d cancelled macOS jobs each, %s injected per call",
		s.variant, len(s.perCommit), s.cancelled, s.delay)
	for k, ct := range s.perCommit {
		t.Logf("  commit %02d %s: %s (%d calls)", k, shortSHA(timingSHA(k)), ct.latency, ct.calls)
	}
	t.Logf("%s walk: %d calls in %s (per commit: min %s, mean %s, max %s); whole plan: %d calls in %s",
		s.variant, s.walkCalls, s.walkTotal, fastest, sum/time.Duration(len(s.perCommit)), slowest, s.totalCalls, s.planTotal)

	// Serial scaling: W calls take W×L at per-call latency L. The verdicts
	// weigh the whole plan — the deadline covers all of NewPlan — and the
	// break-even is the per-call latency at which the 60s deadline fires.
	walkP50, planP50 := time.Duration(s.walkCalls)*timingP50, time.Duration(s.totalCalls)*timingP50
	walkP95, planP95 := time.Duration(s.walkCalls)*timingP95, time.Duration(s.totalCalls)*timingP95
	say := func(fired bool) string {
		if fired {
			return "would fire"
		}
		return "would not fire"
	}
	t.Logf("%s budget: the walk's %d calls cost %s at p50 %s/call, %s at p95; the plan's %d cost %s and %s",
		s.variant, s.walkCalls, walkP50, timingP50, walkP95, s.totalCalls, planP50, planP95)
	t.Logf("%s budget: the 60s ReleasePlan deadline %s at p95 (it breaks even at %s/call); the 2m deadline task 3.1 proposes %s",
		s.variant, say(planP95 > releasePlanBudget),
		(releasePlanBudget / time.Duration(s.totalCalls)).Round(time.Millisecond),
		say(planP95 > proposedBudget))
}

// assertBudgetComparison prints and confirms task 1.3's budget comparison:
// both variants' serial totals at the pinned p50/p95 per-call latencies,
// and whether the 60s ReleasePlan deadline in internal/api/client.go today
// (before) and the 2m one task 3.1 proposes per FR-004 (after) safely
// cover the stressed worst case. "Safely" means the budget holds
// budgetHeadroom × the p95 total, leaving room for real network jitter and
// one secondary-limit retry window to stack on — design D3's ~2x headroom.
func assertBudgetComparison(t *testing.T, baseline, stressed walkTimingStats) {
	t.Helper()

	// The measured call counts the totals extrapolate from, restated so
	// the pinned figures below stay auditable against task 1.3's
	// arithmetic (assertWalkCost derives them from MaxWalk).
	if baseline.walkCalls != 60 || baseline.totalCalls != 67 {
		t.Errorf("baseline cost %d walk calls and %d plan calls, want 60 and 67", baseline.walkCalls, baseline.totalCalls)
	}
	if stressed.walkCalls != 150 || stressed.totalCalls != 157 {
		t.Errorf("stressed cost %d walk calls and %d plan calls, want 150 and 157", stressed.walkCalls, stressed.totalCalls)
	}

	baseWalkP50 := time.Duration(baseline.walkCalls) * timingP50
	baseWalkP95 := time.Duration(baseline.walkCalls) * timingP95
	stressWalkP50 := time.Duration(stressed.walkCalls) * timingP50
	stressWalkP95 := time.Duration(stressed.walkCalls) * timingP95
	basePlanP50 := time.Duration(baseline.totalCalls) * timingP50
	basePlanP95 := time.Duration(baseline.totalCalls) * timingP95
	stressPlanP50 := time.Duration(stressed.totalCalls) * timingP50
	stressPlanP95 := time.Duration(stressed.totalCalls) * timingP95

	if baseWalkP50 != 9*time.Second || baseWalkP95 != 18*time.Second {
		t.Errorf("baseline walk totals: %s at p50, %s at p95, want 9s and 18s", baseWalkP50, baseWalkP95)
	}
	if stressWalkP50 != (22*time.Second+500*time.Millisecond) || stressWalkP95 != 45*time.Second {
		t.Errorf("stressed walk totals: %s at p50, %s at p95, want 22.5s and 45s", stressWalkP50, stressWalkP95)
	}

	t.Logf("budget comparison at GitHub's p50 %s and p95 %s per call, before (the 60s ReleasePlan deadline) vs after (the 2m task 3.1 proposes per FR-004):", timingP50, timingP95)
	t.Logf("  baseline: %d walk calls cost %s at p50, %s at p95; the plan's %d calls cost %s and %s",
		baseline.walkCalls, baseWalkP50, baseWalkP95, baseline.totalCalls, basePlanP50, basePlanP95)
	t.Logf("  stressed: %d walk calls cost %s at p50, %s at p95; the plan's %d calls cost %s and %s",
		stressed.walkCalls, stressWalkP50, stressWalkP95, stressed.totalCalls, stressPlanP50, stressPlanP95)
	t.Logf("  before: 60s holds only %.2fx the stressed p95 serial walk total (%s) — under the %dx headroom real jitter and one retry window need, so the walk can outrun today's deadline",
		float64(releasePlanBudget)/float64(stressWalkP95), stressWalkP95, budgetHeadroom)
	t.Logf("  after: 2m holds %.2fx the stressed p95 walk total (%s) and %.2fx the plan's (%s) — the ~2x headroom D3 sizes — and still sits under the Mac app's 3m wait",
		float64(proposedBudget)/float64(stressWalkP95), stressWalkP95,
		float64(proposedBudget)/float64(stressPlanP95), stressPlanP95)

	// The confirmation task 1.3 owes: the stressed p95 serial total exceeds
	// what the 60s budget safely covers — 60s cannot hold budgetHeadroom ×
	// the 45s walk worst case — while the 2m deadline FR-004 sets both
	// holds that headroom over the whole plan's p95 total and fits it raw.
	if releasePlanBudget >= budgetHeadroom*stressWalkP95 {
		t.Errorf("the 60s ReleasePlan deadline (%s) safely covers the stressed p95 serial walk total (%s); task 1.3 expects it to fall short of %dx headroom",
			releasePlanBudget, stressWalkP95, budgetHeadroom)
	}
	if proposedBudget < budgetHeadroom*stressPlanP95 {
		t.Errorf("the 2m deadline task 3.1 proposes (%s) cannot hold %dx headroom over the plan's p95 total (%s)",
			proposedBudget, budgetHeadroom, stressPlanP95)
	}
	if stressPlanP95 > proposedBudget {
		t.Errorf("the plan's p95 total (%s) does not fit the 2m deadline (%s)", stressPlanP95, proposedBudget)
	}
}

// TestWalkTiming_BaselineRedRun: no ci_checks and no cancelled jobs, so a
// 30-commit red walk costs one check-runs page and one parent read per
// commit plus the tag's commit once — 60 serial calls — and prints its
// budget: what the 60s ReleasePlan deadline and the 2m one task 3.1
// proposes do at GitHub's p50/p95 per-call latencies.
func TestWalkTiming_BaselineRedRun(t *testing.T) {
	p, s := runWalkTiming(t, "baseline", 0)
	assertWalkCost(t, s)
	assertRedWalkGaveUp(t, p)
	reportWalkTiming(t, s)
}

// TestWalkTiming_StressedRedRun: the same 30 red commits, each carrying
// three cancelled macOS jobs that never got a runner — the
// unacquired-macOS lookups add 90 actions/jobs calls, 150 serial in all:
// the shape issue #859's long walk back actually hits.
func TestWalkTiming_StressedRedRun(t *testing.T) {
	p, s := runWalkTiming(t, "stressed", 3)
	assertWalkCost(t, s)
	assertRedWalkGaveUp(t, p)
	reportWalkTiming(t, s)
}

// TestWalkTiming_Full is the p50/p95 budget comparison task 1.3 owes and
// the entry point task 6.2 re-runs: both 1.1 variants under ms-scale
// injection, their serial totals extrapolated to the pinned GitHub
// latencies (a walk of W serial calls takes W×L at per-call latency L),
// so `go test -run TestWalkTiming_Full -count=1 -v` shows the before/
// after budget comparison: the 60s ReleasePlan deadline today against
// the 2m one task 3.1 proposes per FR-004.
//
// Recorded totals (30-commit red walk, measured call counts × pinned
// latency):
//
//	baseline (0 cancelled jobs):  60 walk calls →  9s at p50, 18s at p95;
//	                              67 plan calls → 10.05s, 20.1s
//	stressed (3 cancelled jobs): 150 walk calls → 22.5s at p50, 45s at p95;
//	                             157 plan calls → 23.55s, 47.1s
//
// The confirmation, checked by assertBudgetComparison: the stressed p95
// serial total sits inside 60s arithmetically but exceeds what a 60s
// budget safely covers once real network jitter and one secondary-limit
// retry window stack on — 60s holds only 1.33× the 45s walk worst case,
// short of the ~2× headroom design D3 sizes — while 2m holds 2.67× the
// walk and 2.55× the plan totals, fitting comfortably inside FR-004's
// deadline and still under the Mac app's 3m wait.
func TestWalkTiming_Full(t *testing.T) {
	pb, baseline := runWalkTiming(t, "baseline", 0)
	assertWalkCost(t, baseline)
	assertRedWalkGaveUp(t, pb)
	reportWalkTiming(t, baseline)

	ps, stressed := runWalkTiming(t, "stressed", 3)
	assertWalkCost(t, stressed)
	assertRedWalkGaveUp(t, ps)
	reportWalkTiming(t, stressed)

	assertBudgetComparison(t, baseline, stressed)
}

var _ API = (*walkTimingAPI)(nil)
