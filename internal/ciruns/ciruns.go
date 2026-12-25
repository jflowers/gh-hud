// Package ciruns reads the CI check runs a release gate judges: the
// checks on a commit, and the Actions jobs a cancelled check points
// at. It validates the untrusted response fields that reach its REST
// paths before a request carries them (release-planning FR-005).
package ciruns

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ErrInput reports a value that failed shape validation before it
// reached a REST path: the caller stopped on malformed input — a
// corrupted GitHub response or a bad argument — not on a GitHub
// failure (release-planning FR-005).
var ErrInput = errors.New("input error")

// API is the GitHub REST seam the check runs and job lookups go
// through (*gh.Client).
type API interface {
	REST(ctx context.Context, path string, out any) error
}

// Run is one check run on a commit.
type Run struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}

// Unfinished says the run hasn't completed: it is queued, waiting or in
// progress. GitHub gives no conclusion until a run completes.
func (r Run) Unfinished() bool {
	return r.Conclusion == "" || (r.Status != "" && r.Status != "completed")
}

// State names a run's state: its conclusion, else its status, else
// "not finished". A run GitHub says completed but gives no conclusion
// is "completed with no conclusion": GitHub has produced such runs,
// and a bare "completed" reads as a pass.
func (r Run) State() string {
	switch {
	case r.Conclusion != "":
		return r.Conclusion
	case r.Status == "completed":
		return "completed with no conclusion"
	case r.Status != "":
		return r.Status
	}
	return "not finished"
}

// shaShape is a full commit SHA as GitHub returns it: exactly 40
// lowercase hex characters. Uppercase hex is never what GitHub sent,
// and a commit's own SHA goes into the check-runs path as it is, so
// anything but this shape fails as an input error.
var shaShape = regexp.MustCompile(`^[0-9a-f]{40}$`)

// ValidSHA says s is a full commit SHA: 40 hex characters. GitHub
// response fields are untrusted — a malformed value must fail as an
// input error before it reaches a REST path (release-planning
// FR-005).
func ValidSHA(s string) bool { return shaShape.MatchString(s) }

// ValidJobID says id renders as a plain integer (fmt %d output, no
// signs or separators) and could be a GitHub job ID: positive. Zero
// is what a missing or non-numeric id field parses to, and a
// negative id renders with a sign; neither is a job ID.
func ValidJobID(id int64) bool { return id > 0 }

// NotFound says a REST call failed with 404 (gh's error text).
func NotFound(err error) bool {
	return strings.Contains(err.Error(), "404") || strings.Contains(err.Error(), "Not Found")
}

// Fetch reads every page of sha's check runs: a failure on a page left
// unread would let a release through. A page that can't be read is an
// error, never a shorter list.
func Fetch(ctx context.Context, api API, repo, sha string) ([]Run, error) {
	// sha is an untrusted response field about to be interpolated into a
	// REST path: the walk validates the parent SHAs it reads (walkBack),
	// and this guards the other source — the listed commit's own SHA —
	// the same way, at the last point before a request carries it
	// (release-planning FR-005).
	if !ValidSHA(sha) {
		return nil, fmt.Errorf("malformed SHA %q from %s: %w", sha, repo, ErrInput)
	}
	const perPage = 100
	path := fmt.Sprintf("repos/%s/commits/%s/check-runs?per_page=%d", repo, sha, perPage)
	var all []Run
	for page := 1; ; page++ {
		p := path
		if page > 1 {
			p = fmt.Sprintf("%s&page=%d", path, page)
		}
		var runs struct {
			CheckRuns []Run `json:"check_runs"`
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

// UnacquiredMacOS says an Actions job never got a hosted macOS runner: no
// runner, no steps, a macos label.
func UnacquiredMacOS(ctx context.Context, api API, repo string, id int64) (bool, error) {
	// The job ID is an untrusted response field about to be
	// interpolated into a path: a value that isn't a plain job ID
	// fails the walk as an input error before the request is built
	// (release-planning FR-005).
	if !ValidJobID(id) {
		return false, fmt.Errorf("malformed job ID %d from %s's check runs: %w", id, repo, ErrInput)
	}
	var job struct {
		RunnerName string     `json:"runner_name"`
		Steps      []struct{} `json:"steps"`
		Labels     []string   `json:"labels"`
	}
	if err := api.REST(ctx, fmt.Sprintf("repos/%s/actions/jobs/%d", repo, id), &job); err != nil {
		if NotFound(err) {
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
