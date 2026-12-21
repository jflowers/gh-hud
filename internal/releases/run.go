package releases

// Cutting the release: dispatching the release workflow and finding
// the run it started.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// ErrRefused is the error Cut wraps when a release mayn't happen: a
// failed check, a moved branch, no tag or head.
var ErrRefused = errors.New("release refused")

// runStateActive says a run state hasn't finished.
func runStateActive(s string) bool {
	switch s {
	case "queued", "in_progress", "waiting", "pending", "requested":
		return true
	default:
		return false
	}
}

func runningCheck(ctx context.Context, api API, repo, wf string) (Check, error) {
	var runs struct {
		WorkflowRuns []struct {
			DisplayTitle string `json:"display_title"`
			Status       string `json:"status"`
			HTMLURL      string `json:"html_url"`
		} `json:"workflow_runs"`
	}
	if err := api.REST(ctx, "repos/"+repo+"/actions/workflows/"+url.PathEscape(wf)+"/runs?per_page=10", &runs); err != nil {
		return Check{}, fmt.Errorf("read %s's %s runs: %w", repo, wf, err)
	}
	for _, r := range runs.WorkflowRuns {
		if runStateActive(r.Status) {
			return Check{Name: CheckRunning, Detail: fmt.Sprintf("%s is %s: %s", r.DisplayTitle, r.Status, r.HTMLURL)}, nil
		}
	}
	return Check{Name: CheckRunning, OK: true, Detail: "no release run going"}, nil
}

// Dispatcher is the GitHub calls Cut makes (*gh.Client).
type Dispatcher interface {
	API
	PostFields(ctx context.Context, path string, fields map[string]string, out any) error
}

// CutOptions says which release to cut. Head is the commit the go-ahead
// was for: Cut refuses when the branch moved since.
type CutOptions struct {
	Repo string
	Tag  string
	Head string
	Now  func() time.Time // zero means time.Now
	// Poll is how long Cut waits between looks for the run it started,
	// Tries how many looks; zero means 3s and 10.
	Poll  time.Duration
	Tries int
}

// CutResult is a dispatched release.
type CutResult struct {
	Plan *Plan
	// RunURL is the run the dispatch started, "" when none showed up in
	// time (WorkflowURL lists the runs).
	RunURL      string
	WorkflowURL string
	// RunErr is why the last look for the run failed, "" when it could be
	// read. The release is dispatched either way.
	RunErr string
}

// NoRun says why there's no RunURL: the runs couldn't be read, or none
// showed up yet.
func (r *CutResult) NoRun() string {
	if r.RunErr != "" {
		return "couldn't read its runs (" + r.RunErr + ")"
	}
	return "no run showed up yet"
}

// Cut plans the release again, refuses unless every check passes and the
// branch is still at o.Head, then runs the release workflow with the tag
// on the default branch and looks for the run it started.
func Cut(ctx context.Context, api Dispatcher, o CutOptions) (*CutResult, error) {
	if strings.TrimSpace(o.Tag) == "" {
		return nil, fmt.Errorf("%w: cut %s: no tag", ErrRefused, o.Repo)
	}
	if strings.TrimSpace(o.Head) == "" {
		return nil, fmt.Errorf("%w: cut %s: no head commit: plan the release first", ErrRefused, o.Repo)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Poll <= 0 {
		o.Poll = 3 * time.Second
	}
	if o.Tries <= 0 {
		o.Tries = 10
	}
	p, err := NewPlan(ctx, api, PlanOptions{Repo: o.Repo, Tag: o.Tag})
	if err != nil {
		return nil, err
	}
	if p.Head != o.Head {
		return nil, fmt.Errorf("%w: cut %s %s: %s moved from %.7s to %.7s since the plan; plan it again", ErrRefused, o.Repo, o.Tag, p.Branch, o.Head, p.Head)
	}
	if !p.Ready() {
		return nil, fmt.Errorf("%w: cut %s %s: %s", ErrRefused, o.Repo, o.Tag, strings.Join(p.Failed(), "; "))
	}
	since := o.Now().Add(-10 * time.Second) // GitHub's clock and ours
	path := "repos/" + o.Repo + "/actions/workflows/" + url.PathEscape(p.Workflow) + "/dispatches"
	if err := api.PostFields(ctx, path, map[string]string{"ref": p.Branch, "inputs[tag]": p.Tag}, nil); err != nil {
		return nil, fmt.Errorf("run %s's %s for %s: %w", o.Repo, p.Workflow, o.Tag, err)
	}
	res := &CutResult{Plan: p, WorkflowURL: "https://github.com/" + o.Repo + "/actions/workflows/" + url.PathEscape(p.Workflow)}
	res.RunURL, err = findRun(ctx, api, p, since, o.Poll, o.Tries)
	if err != nil {
		res.RunErr = err.Error() // the release is dispatched: not Cut's error
	}
	return res, nil
}

// findRun looks for the workflow_dispatch run of p's workflow on p.Head
// created since since, tries times, poll apart. "" when none shows up or
// ctx ends, with the last look's error if it couldn't read the runs; an
// earlier look's error doesn't matter once a later one reads them.
func findRun(ctx context.Context, api API, p *Plan, since time.Time, poll time.Duration, tries int) (string, error) {
	var lastErr error
	path := "repos/" + p.Repo + "/actions/workflows/" + url.PathEscape(p.Workflow) + "/runs?event=workflow_dispatch&per_page=5"
	for i := 0; i < tries; i++ {
		var runs struct {
			WorkflowRuns []struct {
				HeadSHA   string    `json:"head_sha"`
				HTMLURL   string    `json:"html_url"`
				CreatedAt time.Time `json:"created_at"`
			} `json:"workflow_runs"`
		}
		lastErr = api.REST(ctx, path, &runs)
		if lastErr == nil {
			for _, r := range runs.WorkflowRuns {
				if r.HeadSHA == p.Head && !r.CreatedAt.Before(since) {
					return r.HTMLURL, nil
				}
			}
		}
		if i == tries-1 {
			break
		}
		t := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			t.Stop()
			return "", lastErr
		case <-t.C:
		}
	}
	return "", lastErr
}
