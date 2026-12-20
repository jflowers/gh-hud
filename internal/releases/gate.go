package releases

// The CI gate: the check runs on a commit, and the macOS job GitHub
// cancelled before any runner took it.

import (
	"context"
	"fmt"
	"strings"
)

// ciCheck fails when a check run on sha failed, timed out or was
// cancelled, except a macOS job GitHub cancelled before any runner took
// it (hosted macOS capacity ran short; it never ran).
func ciCheck(ctx context.Context, api API, repo, sha string) (Check, error) {
	var runs struct {
		CheckRuns []struct {
			ID         int64  `json:"id"`
			Name       string `json:"name"`
			Conclusion string `json:"conclusion"`
		} `json:"check_runs"`
	}
	if err := api.REST(ctx, fmt.Sprintf("repos/%s/commits/%s/check-runs?per_page=100", repo, sha), &runs); err != nil {
		return Check{}, fmt.Errorf("read %s's checks: %w", repo, err)
	}
	var failed, skipped []string
	for _, r := range runs.CheckRuns {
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
	short := sha
	if len(short) > 7 {
		short = short[:7]
	}
	if len(failed) > 0 {
		return Check{Name: CheckCI, Detail: "failed on " + short + ": " + strings.Join(failed, ", ")}, nil
	}
	detail := "nothing failed on " + short
	if len(skipped) > 0 {
		detail += " (never got a macOS runner: " + strings.Join(skipped, ", ") + ")"
	}
	return Check{Name: CheckCI, OK: true, Detail: detail}, nil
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
