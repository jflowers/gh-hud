package releases

// The CI gate: the check runs on a commit, and the macOS job GitHub
// cancelled before any runner took it.

import (
	"context"
	"fmt"
	"strings"
)

// ciCheck says whether the release workflow's preflight would take sha's
// CI, the way ship's `gh ship release` judges it (not_releasable).
//
// With required (the caller's ci_checks), it judges only those check
// runs: each must have concluded success, which is exactly what ship's
// preflight checks; other check runs, finished or not, don't count.
//
// Without, every check run on sha must have finished and none failed,
// timed out or been cancelled, except a macOS job GitHub cancelled before
// any runner took it (hosted macOS capacity ran short; it never ran). A
// run still queued or going fails it, and so does a commit with no check
// runs at all: a release can't be undone, so CI that hasn't spoken yet is
// never read as green.
//
// A failed check's Detail is "<short sha>: <why>".
func ciCheck(ctx context.Context, api API, repo, sha string, required []string) (Check, error) {
	runs, err := checkRuns(ctx, api, repo, sha)
	if err != nil {
		return Check{}, err
	}
	short := shortSHA(sha)
	if len(required) > 0 {
		return requiredCheck(runs, short, required), nil
	}
	if len(runs) == 0 {
		return Check{Name: CheckCI, Detail: short + ": no check runs"}, nil
	}
	var failed, running, skipped []string
	for _, r := range runs {
		if r.unfinished() {
			running = append(running, r.Name)
			continue
		}
		switch r.Conclusion {
		case "failure", "timed_out":
			failed = append(failed, r.Name)
		case "cancelled":
			unacquired, err := unacquiredMacOS(ctx, api, repo, r.ID)
			if err != nil {
				return Check{}, err
			}
			if unacquired {
				skipped = append(skipped, r.Name)
			} else {
				failed = append(failed, r.Name)
			}
		}
	}
	var bad []string
	if len(failed) > 0 {
		bad = append(bad, "check runs failed: "+strings.Join(failed, ", "))
	}
	if len(running) > 0 {
		bad = append(bad, "check runs not finished: "+strings.Join(running, ", "))
	}
	if len(bad) > 0 {
		return Check{Name: CheckCI, Detail: short + ": " + strings.Join(bad, "; ")}, nil
	}
	detail := "every check passed on " + short
	if len(skipped) > 0 {
		detail += " (never got a macOS runner: " + strings.Join(skipped, ", ") + ")"
	}
	return Check{Name: CheckCI, OK: true, Detail: detail}, nil
}

// requiredCheck judges runs by the ci_checks names alone: each one's
// first run (GitHub lists the newest first) must have concluded success.
// A name with no run is "not run"; one still going names its status.
func requiredCheck(runs []checkRun, short string, required []string) Check {
	var bad []string
	for _, name := range required {
		state := "not run"
		for _, r := range runs {
			if r.Name != name {
				continue
			}
			state = r.Conclusion
			if state == "" {
				state = r.Status
			}
			if state == "" {
				state = "not finished"
			}
			break
		}
		if state != "success" {
			bad = append(bad, name+" "+state)
		}
	}
	if len(bad) > 0 {
		return Check{Name: CheckCI, Detail: short + ": ci_checks not passed: " + strings.Join(bad, ", ")}
	}
	return Check{Name: CheckCI, OK: true, Detail: "ci_checks passed on " + short + ": " + strings.Join(required, ", ")}
}

// shortSHA is a commit's first seven characters.
func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// checkRun is one check run on a commit.
type checkRun struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}

// unfinished says the run hasn't completed: it is queued, waiting or in
// progress. GitHub gives no conclusion until a run completes.
func (r checkRun) unfinished() bool {
	return r.Conclusion == "" || (r.Status != "" && r.Status != "completed")
}

// checkRuns reads every page of sha's check runs: a failure on a page left
// unread would let a release through. A page that can't be read is an
// error, never a shorter list.
func checkRuns(ctx context.Context, api API, repo, sha string) ([]checkRun, error) {
	const perPage = 100
	path := fmt.Sprintf("repos/%s/commits/%s/check-runs?per_page=%d", repo, sha, perPage)
	var all []checkRun
	for page := 1; ; page++ {
		p := path
		if page > 1 {
			p = fmt.Sprintf("%s&page=%d", path, page)
		}
		var runs struct {
			CheckRuns []checkRun `json:"check_runs"`
		}
		if err := api.REST(ctx, p, &runs); err != nil {
			return nil, fmt.Errorf("read %s's checks: %w", repo, err)
		}
		all = append(all, runs.CheckRuns...)
		if len(runs.CheckRuns) < perPage {
			return all, nil
		}
	}
}

// unacquiredMacOS says an Actions job never got a hosted macOS runner: no
// runner, no steps, a macos label.
func unacquiredMacOS(ctx context.Context, api API, repo string, id int64) (bool, error) {
	var job struct {
		RunnerName string     `json:"runner_name"`
		Steps      []struct{} `json:"steps"`
		Labels     []string   `json:"labels"`
	}
	if err := api.REST(ctx, fmt.Sprintf("repos/%s/actions/jobs/%d", repo, id), &job); err != nil {
		if notFound(err) {
			return false, nil // not an Actions job: a cancelled check counts
		}
		return false, fmt.Errorf("read %s's job %d: %w", repo, id, err)
	}
	if job.RunnerName != "" || len(job.Steps) > 0 {
		return false, nil
	}
	for _, l := range job.Labels {
		if strings.HasPrefix(l, "macos") {
			return true, nil
		}
	}
	return false, nil
}
