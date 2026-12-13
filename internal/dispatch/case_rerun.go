// The rerun_check scan (#322's review; FR-007): re-running a repo's
// checks named job, scoped to the branches the case's own PRs own — the
// runs the case may touch, never the repo's at large, which re-ran
// other PRs' same-named jobs. GitHub has no re-run-by-name for
// Actions-built checks — the check-suite re-run route FR-007 names
// takes a suite id, and an Actions-built suite can't be rerequested —
// so the run endpoints carry it: each branch's recent failed runs are
// scanned, the ones holding a failed job by that name are kept, and
// their failed jobs re-run.

package dispatch

import (
	"context"
	"fmt"
	"slices"
)

// rerunCheckScan is how many failed runs the scan reads per branch in
// scope, and per the unscoped fallback: enough to cover the runs a
// case's PR branches just produced, bounded so a tap can't walk a
// branch's whole history.
const rerunCheckScan = 20

// rerunCheckScanTotal is the scan's budget across the whole tap — every
// branch's pages and job reads counted together. The bound is per
// branch only in the pages it reads; without a total, a case owning
// many PRs, or many failed runs per branch — exactly the shared failure
// this action targets — walks hundreds of sequential gh round trips
// under a single tap, past the callers' deadlines and into
// partial-completion timeouts (#322's review: the scan was bounded
// per branch but not in total). Past the budget the scan stops, having
// re-run every match it found; a zero-match past it answers in its own
// spelling, naming the read bound it stopped at, and a re-tap starts
// a fresh window.
const rerunCheckScanTotal = 40

// rerunCheck runs one rerun_check's side effect — the whole charge of
// this file (#322's review kept the scan but moved it out of the gh
// client, where it had grown up inside the transport): the case's PRs'
// head branches resolve first (prHeadBranches below), each branch's
// recent failed runs are read through the branch filter — other
// branches' runs kept off the page — and only a run holding a job by
// the name that ended in failure has its failed jobs re-run: a
// same-named job that passed, and a like-fired failure of another job,
// both leave their run untouched. The named job may have failed in
// several runs at once — one per branch in scope, or several on one
// branch — so every match is re-run; zero matches is an error, never a
// silent success — the spellings below: two the scope decides, and the
// bound-stopped scan's its own. A PR
// whose branch won't resolve is an error too, never a silent skip: a
// scope that sheds PRs silently widens, back toward the repo-wide scan
// the review removed.
//
// An empty prs is the case with no PRs to scope to — a failing check
// on the base branch, no PR heads to narrow between — and the scan then
// covers the repo's recent failed runs unfiltered: the documented
// fallback, the only runs that can hold the named job.
//
// The scan is sequential and bounded (the constants above): each round
// trip is one typed API call over caseGitHub (FR-002); a page whose
// runs would pass the budget is never read past it, and the branches
// past it never start. Everything the scan meets it answers as an
// error — the caller (execImmediate) sorts it into the result FR-017
// allows.
func rerunCheck(ctx context.Context, gh caseGitHub, repo, job string, prs []int64) error {
	branches, err := prHeadBranches(ctx, gh, repo, prs)
	if err != nil {
		return err
	}
	if len(branches) == 0 {
		branches = []string{""} // the no-PR fallback: one repo-wide scan
	}
	n := 0
	budget := rerunCheckScanTotal
	stopped := false
	for _, branch := range branches {
		if budget <= 0 {
			stopped = true // a branch past the bound never starts
			break
		}
		runs, err := gh.FailedRunsByBranch(ctx, repo, branch, rerunCheckScan)
		if err != nil {
			return err
		}
		for _, id := range runs {
			// The budget binds the job reads too, not just the pages:
			// each read is a round trip like a page is, and a page
			// lured past the bound would spend its budget anyway.
			if budget <= 0 {
				stopped = true // a run past the bound is never read
				break
			}
			budget--
			has, err := gh.RunHasFailedJob(ctx, repo, id, job)
			if err != nil {
				return err
			}
			if !has {
				continue
			}
			if err := gh.RerunFailedJobs(ctx, repo, id); err != nil {
				return err
			}
			n++
		}
	}
	if n == 0 {
		// A scan the bound cut short may hold the matching run unread —
		// the full-window spellings would claim pages it never reached
		// — so it answers in its own, naming the bound it stopped at.
		if stopped {
			return fmt.Errorf("no failed %q job in %s's runs the scan reached — it stopped at its whole-tap bound of %d reads", job, repo, rerunCheckScanTotal)
		}
		if len(prs) == 0 {
			return fmt.Errorf("no failed %q job in %s's last %d runs", job, repo, rerunCheckScan)
		}
		return fmt.Errorf("no failed %q job in %s's last %d runs on the case's PRs", job, repo, rerunCheckScan)
	}
	return nil
}

// prHeadBranches resolves the head branches of prs — the branches whose
// failed runs a scoped rerunCheck may touch — order kept, duplicates
// dropped: two PRs may share one head branch. nil when prs is empty,
// the no-PR fallback's cue. A PR that won't resolve — gone, or the API
// refusing — is an error, never silently skipped; a scope that sheds a
// PR widens, and the widened scan is what this scoping exists to stop.
func prHeadBranches(ctx context.Context, gh caseGitHub, repo string, prs []int64) ([]string, error) {
	var branches []string
	for _, pr := range prs {
		branch, err := gh.PRHeadBranch(ctx, repo, pr)
		if err != nil {
			// Propagated unwrapped on purpose: the primitive owns the
			// step's context (the pr it read, gh's spelling inside) —
			// wrapping again would only duplicate it.
			return nil, err
		}
		if branch == "" {
			// PRHeadBranch never answers this on a healthy read
			// (client.go guards its own); a fake or a future widening
			// could, and an empty branch here would read the
			// unfiltered fallback page while the tap believed itself
			// scoped — the exact widening the scoping exists to stop.
			return nil, fmt.Errorf("pr %d carries no head branch", pr)
		}
		if !slices.Contains(branches, branch) {
			branches = append(branches, branch)
		}
	}
	return branches, nil
}
