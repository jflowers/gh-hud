package releases

// The CI gate: the check runs on a commit, and the macOS job GitHub
// cancelled before any runner took it.

import (
	"context"
	"fmt"
	"strings"
)

// ciCheck passes only when every check run on sha has finished and none
// failed, timed out or was cancelled, except a macOS job GitHub cancelled
// before any runner took it (hosted macOS capacity ran short; it never
// ran). A run still queued or going fails it, and so does a commit with no
// check runs at all: a release can't be undone, so CI that hasn't spoken
// yet is never read as green.
func ciCheck(ctx context.Context, api API, repo, sha string) (Check, error) {
	runs, err := checkRuns(ctx, api, repo, sha)
	if err != nil {
		return Check{}, err
	}
	short := sha
	if len(short) > 7 {
		short = short[:7]
	}
	if len(runs) == 0 {
		return Check{Name: CheckCI, Detail: notStarted(ctx, api, repo, sha, short)}, nil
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
		bad = append(bad, "failed on "+short+": "+strings.Join(failed, ", "))
	}
	if len(running) > 0 {
		bad = append(bad, "still running on "+short+": "+strings.Join(running, ", "))
	}
	if len(bad) > 0 {
		return Check{Name: CheckCI, Detail: strings.Join(bad, "; ")}, nil
	}
	detail := "every check passed on " + short
	if len(skipped) > 0 {
		detail += " (never got a macOS runner: " + strings.Join(skipped, ", ") + ")"
	}
	return Check{Name: CheckCI, OK: true, Detail: detail}, nil
}

// notStarted words a commit with no check runs. A workflow run can exist
// before any of its jobs make a check run: "pending" when its concurrency
// group holds it behind an earlier run, "queued" or "waiting" before its
// jobs start. Saying "no checks ran" then reads as if CI never will. This
// only picks the words, and the check fails either way, so a run list that
// can't be read falls back to "no checks ran".
func notStarted(ctx context.Context, api API, repo, sha, short string) string {
	none := "no checks ran on " + short
	var runs struct {
		WorkflowRuns []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"workflow_runs"`
	}
	if err := api.REST(ctx, fmt.Sprintf("repos/%s/actions/runs?head_sha=%s&per_page=100", repo, sha), &runs); err != nil {
		return none
	}
	var behind, waiting []string
	for _, r := range runs.WorkflowRuns {
		switch {
		case r.Status == "pending":
			behind = append(behind, r.Name)
		case runStateActive(r.Status):
			waiting = append(waiting, r.Name)
		}
	}
	var parts []string
	if len(behind) > 0 {
		parts = append(parts, "waiting on an earlier run to finish: "+strings.Join(behind, ", "))
	}
	if len(waiting) > 0 {
		parts = append(parts, "queued: "+strings.Join(waiting, ", "))
	}
	if len(parts) == 0 {
		return none
	}
	return "not started on " + short + ", " + strings.Join(parts, "; ")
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
