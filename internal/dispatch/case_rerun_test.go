// Tests for the rerun_check orchestrator (case_rerun.go) — the scan
// #322's review moved out of the gh client, where it had grown up
// inside the transport and re-ran other PRs' same-named jobs repo-wide
// — over a scripting fake of the four primitives it walks. Every
// scenario the scan owes is pinned here: the scope resolves in its own
// order and drops duplicate branches; a PR that won't resolve — or
// resolves to no head branch at all — errors the whole scan, never a
// silently narrowed one; every matching run is re-run, the non-matches
// untouched; zero matches is an error, in the scope's two spellings;
// and the whole-tap read bound holds (the review's fix for a scan
// bounded per branch but not in total): pages and job reads counted
// together, a lured page never read past the bound, the branches past
// it never started — and a zero-match past the bound answers in its
// own honest spelling, naming the reads the scan reached.

package dispatch

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

// rerunScript is the four primitives' script, the way cannedGh scripts
// a CLI (gh/client_test.go): the head branch each PR resolves to — a
// PR the map doesn't carry refuses to resolve, a mapped "" answers
// empty — the failed runs each branch's page serves (the unfiltered
// fallback's page under the empty branch), and which jobs failed in
// each run.
type rerunScript struct {
	heads map[int64]string          // pr -> head branch; unmapped prs refuse
	pages map[string][]int64        // branch -> its page's failed runs
	jobs  map[int64]map[string]bool // run -> job name -> failed
}

// jobRead is one RunHasFailedJob call: the run asked about, and the job
// name the scan carried into the ask — recorded together so the tests
// pin the scan never asking for any other name than its own.
type jobRead struct {
	Run int64
	Job string
}

// rerunScriptGH plays a rerunScript under the caseGitHub seam the scan
// walks, recording every call in the order the scan made it: the PRs
// it resolved, the pages it read, the job reads it spent, and the
// re-runs it decided — the observations every contract below pins.
type rerunScriptGH struct {
	script          rerunScript
	prHeadBranches  []int64
	pageReads       []string
	jobReads        []jobRead
	rerunFailedJobs []int64
}

// The fake stands where rerunCheck puts it: pinned to caseGitHub at
// compile time, so the interface and the fake can't drift apart.
var _ caseGitHub = (*rerunScriptGH)(nil)

func (f *rerunScriptGH) PRHeadBranch(ctx context.Context, repo string, pr int64) (string, error) {
	f.prHeadBranches = append(f.prHeadBranches, pr)
	branch, ok := f.script.heads[pr]
	if !ok {
		// Shaped like the real client's refusal, so the propagation
		// test asserts the spelling the hub would actually hear.
		return "", fmt.Errorf("read pr %d's head branch: gh pulls/%d: HTTP 404: Not Found", pr, pr)
	}
	return branch, nil
}

func (f *rerunScriptGH) FailedRunsByBranch(ctx context.Context, repo, branch string, limit int) ([]int64, error) {
	// The fake serves its script whole, past the per_page a real page
	// would honor — the budget tests depend on a luring page being
	// servable, and the scan must hold against one.
	f.pageReads = append(f.pageReads, branch)
	return f.script.pages[branch], nil
}

func (f *rerunScriptGH) RunHasFailedJob(ctx context.Context, repo string, runID int64, job string) (bool, error) {
	f.jobReads = append(f.jobReads, jobRead{Run: runID, Job: job})
	return f.script.jobs[runID][job], nil
}

func (f *rerunScriptGH) RerunFailedJobs(ctx context.Context, repo string, runID int64) error {
	f.rerunFailedJobs = append(f.rerunFailedJobs, runID)
	return nil
}

// The interface's two non-scan members — rerun_workflow's and
// post_comment's backends — never run on the scan's road. The fake
// carries them as refusing stubs: a test that ever reaches one has
// stopped testing rerunCheck, and the refusal says so.
func (f *rerunScriptGH) RerunWorkflow(ctx context.Context, repo string, runID int64) error {
	return fmt.Errorf("rerunScriptGH: RerunWorkflow is off the scan's road")
}

func (f *rerunScriptGH) PostComment(ctx context.Context, repo string, pr int64, comment string) error {
	return fmt.Errorf("rerunScriptGH: PostComment is off the scan's road")
}

// TestRerunCheck_ResolvesTheScopeOrderKeptDuplicatesDropped pins the
// scope's shape: one head read per PR in the scope's own order — the
// scope is what the case's card showed — and two PRs sharing one head
// branch answer it once, the page read for the branch, not twice for
// the PRs.
func TestRerunCheck_ResolvesTheScopeOrderKeptDuplicatesDropped(t *testing.T) {
	gh := &rerunScriptGH{script: rerunScript{
		heads: map[int64]string{2: "feat/two", 1: "feat/one", 3: "feat/one"},
		pages: map[string][]int64{"feat/two": {50}, "feat/one": {51}},
		jobs:  map[int64]map[string]bool{50: {"OSV": true}, 51: {"OSV": true}},
	}}
	if err := rerunCheck(context.Background(), gh, "acme/r", "OSV", []int64{2, 1, 3}); err != nil {
		t.Fatalf("rerunCheck = %v, want the scripted scope to scan", err)
	}
	wantPRs := []int64{2, 1, 3}
	if !slices.Equal(gh.prHeadBranches, wantPRs) {
		t.Errorf("prHeadBranches = %v, want %v: one read per PR, the scope's own order", gh.prHeadBranches, wantPRs)
	}
	wantPages := []string{"feat/two", "feat/one"}
	if !slices.Equal(gh.pageReads, wantPages) {
		t.Errorf("pageReads = %v, want %v: order kept, the shared branch paged once", gh.pageReads, wantPages)
	}
}

// TestRerunCheck_AnUnresolvablePRErrorsTheWholeScan pins the refusal a
// PR that won't resolve earns: the primitive's own error, propagated
// unwrapped and whole, and not one page read after it — a scope that
// silently shed a PR would widen, back toward the repo-wide scan the
// scoping exists to stop, so the scan errors instead of narrowing.
func TestRerunCheck_AnUnresolvablePRErrorsTheWholeScan(t *testing.T) {
	gh := &rerunScriptGH{script: rerunScript{
		heads: map[int64]string{1: "feat/one"},
		pages: map[string][]int64{"feat/one": {51}},
		jobs:  map[int64]map[string]bool{51: {"OSV": true}},
	}}
	err := rerunCheck(context.Background(), gh, "acme/r", "OSV", []int64{1, 2})
	want := "read pr 2's head branch: gh pulls/2: HTTP 404: Not Found"
	if err == nil || err.Error() != want {
		t.Errorf("rerunCheck = %v, want the refused PR's error whole and unwrapped, %q", err, want)
	}
	wantPRs := []int64{1, 2}
	if !slices.Equal(gh.prHeadBranches, wantPRs) {
		t.Errorf("prHeadBranches = %v, want %v: both PRs read on the way to the refusal", gh.prHeadBranches, wantPRs)
	}
	if len(gh.pageReads) != 0 || len(gh.rerunFailedJobs) != 0 {
		t.Errorf("recorded %d pages and %d re-runs, want none: the refused PR errors the whole scan",
			len(gh.pageReads), len(gh.rerunFailedJobs))
	}
}

// TestRerunCheck_AnEmptyHeadBranchAnswerErrors pins the re-guard: a
// primitive answering "" with no error — a fake, or a future widening
// — must never reach the unfiltered page while the tap believes itself
// scoped; the scan refuses it in the client's own spelling.
func TestRerunCheck_AnEmptyHeadBranchAnswerErrors(t *testing.T) {
	gh := &rerunScriptGH{script: rerunScript{
		heads: map[int64]string{1: ""},
		pages: map[string][]int64{"": {8}}, // the unfiltered page the guard exists to keep unread
		jobs:  map[int64]map[string]bool{8: {"OSV": true}},
	}}
	err := rerunCheck(context.Background(), gh, "acme/r", "OSV", []int64{1})
	want := "pr 1 carries no head branch"
	if err == nil || err.Error() != want {
		t.Errorf("rerunCheck = %v, want the re-guard's refusal %q", err, want)
	}
	if len(gh.pageReads) != 0 {
		t.Errorf("pageReads = %v, want none: an empty branch never reaches the unfiltered page", gh.pageReads)
	}
}

// TestRerunCheck_RerunsEveryMatchingRunItFinds pins the scan's charge:
// every matching run is re-run — several on one branch, one on each of
// several branches — while a same-named job that passed, and a
// like-fired failure of another job, both leave their runs untouched.
// The job's name rides every job read the scan spends.
func TestRerunCheck_RerunsEveryMatchingRunItFinds(t *testing.T) {
	gh := &rerunScriptGH{script: rerunScript{
		heads: map[int64]string{1: "feat/one", 2: "feat/two"},
		pages: map[string][]int64{"feat/one": {101, 102}, "feat/two": {103, 104}},
		jobs: map[int64]map[string]bool{
			101: {"build": true, "OSV": false}, // the named job passed
			102: {"OSV": true},                 // the first branch's match
			103: {"OSV": true},                 // the second branch's match
			104: {"lint": true},                // a like-fired failure of another job
		},
	}}
	if err := rerunCheck(context.Background(), gh, "acme/r", "OSV", []int64{1, 2}); err != nil {
		t.Fatalf("rerunCheck = %v, want the scripted matches to re-run", err)
	}
	wantReads := []jobRead{
		{Run: 101, Job: "OSV"}, {Run: 102, Job: "OSV"},
		{Run: 103, Job: "OSV"}, {Run: 104, Job: "OSV"},
	}
	if !slices.Equal(gh.jobReads, wantReads) {
		t.Errorf("jobReads = %+v, want %+v: every run tested, the job's name carried on each read", gh.jobReads, wantReads)
	}
	wantReRuns := []int64{102, 103}
	if !slices.Equal(gh.rerunFailedJobs, wantReRuns) {
		t.Errorf("rerunFailedJobs = %v, want %v: every match re-run, the non-matches untouched", gh.rerunFailedJobs, wantReRuns)
	}
}

// TestRerunCheck_ZeroMatchesAnswerTheirTwoSpellings pins the zero-match
// outcome in the scope's two spellings — the scoped scan's, naming the
// case's PRs, and the no-PR fallback's own — each naming the per-branch
// window it read; the fallback's page is the repo's failures unfiltered,
// the one repo-wide read the scoping's hardening left standing.
func TestRerunCheck_ZeroMatchesAnswerTheirTwoSpellings(t *testing.T) {
	for _, tc := range []struct {
		name      string
		prs       []int64
		wantPages []string
		want      string
	}{
		{name: "scoped to the case's PRs, no failed job by the name",
			prs:       []int64{1},
			wantPages: []string{"feat/one"},
			want:      `no failed "OSV" job in acme/r's last 20 runs on the case's PRs`},
		{name: "the no-PR fallback: the repo's recent failures, unfiltered",
			prs:       nil,
			wantPages: []string{""},
			want:      `no failed "OSV" job in acme/r's last 20 runs`},
	} {
		gh := &rerunScriptGH{script: rerunScript{
			heads: map[int64]string{1: "feat/one"},
			pages: map[string][]int64{"feat/one": {7}, "": {8}},
			jobs:  map[int64]map[string]bool{7: {"build": true}, 8: {"OSV": false}},
		}}
		err := rerunCheck(context.Background(), gh, "acme/r", "OSV", tc.prs)
		if err == nil || err.Error() != tc.want {
			t.Errorf("%s: rerunCheck = %v, want the error %q", tc.name, err, tc.want)
		}
		if !slices.Equal(gh.pageReads, tc.wantPages) {
			t.Errorf("%s: pageReads = %v, want %v", tc.name, gh.pageReads, tc.wantPages)
		}
		if len(gh.rerunFailedJobs) != 0 {
			t.Errorf("%s: rerunFailedJobs = %v, want none: a zero-match scan re-runs nothing", tc.name, gh.rerunFailedJobs)
		}
	}
}

// runsOf builds a page of n run ids counting from base — the budget
// tests' pathological pages, far past the per_page a real API honors.
func runsOf(base, n int) []int64 {
	ids := make([]int64, n)
	for i := range ids {
		ids[i] = int64(base + i)
	}
	return ids
}

// TestRerunCheck_StopsAtItsWholeTapReadBound pins the budget (#322's
// review: the scan was bounded per branch but not in total, and a case
// owning many PRs — exactly the shared failure this action targets —
// walked hundreds of sequential gh round trips under one tap): a
// pathological scope, three branches whose pages together offer
// seventy-five job reads, and the whole-tap bound (rerunCheckScanTotal,
// 40) holds across pages and job reads counted together. The second
// page is read — its lure intact — but its runs past the bound never
// are; the third branch's page is never read at all; and every match
// the bounded scan did reach was re-run.
func TestRerunCheck_StopsAtItsWholeTapReadBound(t *testing.T) {
	allMatch := map[int64]map[string]bool{}
	for _, id := range append(append(runsOf(1000, 25), runsOf(2000, 25)...), 3000) {
		allMatch[id] = map[string]bool{"OSV": true}
	}
	gh := &rerunScriptGH{script: rerunScript{
		heads: map[int64]string{1: "feat/one", 2: "feat/two", 3: "feat/three"},
		pages: map[string][]int64{
			"feat/one":   runsOf(1000, 25),
			"feat/two":   runsOf(2000, 25),
			"feat/three": {3000},
		},
		jobs: allMatch,
	}}
	if err := rerunCheck(context.Background(), gh, "acme/r", "OSV", []int64{1, 2, 3}); err != nil {
		t.Fatalf("rerunCheck = %v, want the bounded scan to re-run its matches and land", err)
	}
	if got := len(gh.jobReads); got != rerunCheckScanTotal {
		t.Errorf("jobReads = %d, want exactly the whole-tap bound (%d): every branch's reads counted together", got, rerunCheckScanTotal)
	}
	wantPages := []string{"feat/one", "feat/two"}
	if !slices.Equal(gh.pageReads, wantPages) {
		t.Errorf("pageReads = %v, want %v: the branch past the bound never starts", gh.pageReads, wantPages)
	}
	wantRuns := append(runsOf(1000, 25), runsOf(2000, rerunCheckScanTotal-25)...)
	gotRuns := make([]int64, 0, len(gh.jobReads))
	for _, r := range gh.jobReads {
		gotRuns = append(gotRuns, r.Run)
	}
	if !slices.Equal(gotRuns, wantRuns) {
		t.Errorf("job reads = %v, want %v: the lured page never read past the bound", gotRuns, wantRuns)
	}
	if !slices.Equal(gh.rerunFailedJobs, wantRuns) {
		t.Errorf("rerunFailedJobs = %v, want %v: every match the bounded scan reached was re-run", gh.rerunFailedJobs, wantRuns)
	}
}

// TestRerunCheck_ZeroMatchesPastTheBoundAnswerTheHonestSpelling pins
// the bound-stopped scan's own zero-match: with a page luring far past
// the bound and no match in any run reached, the full-window spelling
// ("last 20 runs") would claim runs the scan never read — so this
// error names what was reached and the bound it stopped at instead.
func TestRerunCheck_ZeroMatchesPastTheBoundAnswerTheHonestSpelling(t *testing.T) {
	gh := &rerunScriptGH{script: rerunScript{
		heads: map[int64]string{1: "feat/one"},
		pages: map[string][]int64{"feat/one": runsOf(5000, 60)}, // the lure: three pages' worth on one branch
		jobs:  map[int64]map[string]bool{},                      // nothing matches: every named job passed
	}}
	err := rerunCheck(context.Background(), gh, "acme/r", "OSV", []int64{1})
	want := `no failed "OSV" job in acme/r's runs the scan reached — it stopped at its whole-tap bound of 40 reads`
	if err == nil || err.Error() != want {
		t.Errorf("rerunCheck = %v, want the bound-stopped scan's own spelling %q", err, want)
	}
	if got := len(gh.jobReads); got != rerunCheckScanTotal {
		t.Errorf("jobReads = %d, want exactly the bound spent (%d) before the honest refusal", got, rerunCheckScanTotal)
	}
}

// TestRerunCheck_AWindowSpentExactlyKeepsTheScopesSpelling pins the
// stopped-signal's precision: a scan that spends the bound exactly on
// the last run of its last page read every run it was scoped to — two
// branches, twenty reads apiece — and its zero-match is the scope's
// own full-window spelling, not the bound-stopped one. A lazy "budget
// spent" test would misfire here.
func TestRerunCheck_AWindowSpentExactlyKeepsTheScopesSpelling(t *testing.T) {
	noneMatch := map[int64]map[string]bool{}
	for _, id := range append(runsOf(7000, 20), runsOf(7100, 20)...) {
		noneMatch[id] = map[string]bool{"OSV": false}
	}
	gh := &rerunScriptGH{script: rerunScript{
		heads: map[int64]string{1: "feat/one", 2: "feat/two"},
		pages: map[string][]int64{"feat/one": runsOf(7000, 20), "feat/two": runsOf(7100, 20)},
		jobs:  noneMatch,
	}}
	err := rerunCheck(context.Background(), gh, "acme/r", "OSV", []int64{1, 2})
	want := `no failed "OSV" job in acme/r's last 20 runs on the case's PRs`
	if err == nil || err.Error() != want {
		t.Errorf("rerunCheck = %v, want the scope's own spelling %q: the bound was spent covering the window exactly", err, want)
	}
	if got := len(gh.jobReads); got != rerunCheckScanTotal {
		t.Errorf("jobReads = %d, want the bound spent whole (%d)", got, rerunCheckScanTotal)
	}
}
