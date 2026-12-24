package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/api"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
	"github.com/jflowers/gh-hud/internal/releases"
)

func readyPlan() *releases.Plan {
	return &releases.Plan{Repo: "acme/tool", Branch: "main", Head: "1111111aaaa", SHA: "1111111aaaa", Latest: "v1.2.3", Tag: "v1.3.0",
		Suggested: "v1.3.0", Workflow: "release.yml", Ahead: 2,
		Commits: []releases.Commit{{SHA: "a2aaaaaaa", Subject: "feat!: --json", Type: "feat", Breaking: true}, {SHA: "a1aaaaaaa", Subject: "fix: x", Type: "fix"}},
		Checks:  []releases.Check{{Name: "tag", OK: true, Detail: "v1.3.0 after v1.2.3"}, {Name: "ci", OK: true, Detail: "nothing failed"}}}
}

func TestCutRelease_AsksThenCuts(t *testing.T) {
	f := &hubtest.Fake{Release: &releases.CutResult{Plan: readyPlan(), RunURL: "https://x/runs/1"}}
	var out, errb bytes.Buffer
	code := cutRelease(t.Context(), f, releaseParams{Repo: "acme/tool", Terminal: true, In: strings.NewReader("y\n"), Out: &out, Err: &errb})
	if code != 0 {
		t.Fatalf("code %d: %s", code, errb.String())
	}
	for _, want := range []string{
		"acme/tool: v1.3.0 (latest v1.2.3, 2 commits since; suggested v1.3.0), release.yml on main @ 1111111",
		"  ! a2aaaaa feat!: --json", "    a1aaaaa fix: x", "✓ tag: v1.3.0 after v1.2.3", "Release acme/tool v1.3.0? [y/N]", "https://x/runs/1",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
	// It cuts the plan's tag at the plan's commit, not a fresh read's.
	if f.Called("ReleasePlan acme/tool") != 1 || f.Called("CutRelease acme/tool v1.3.0 1111111aaaa 1111111aaaa") != 1 {
		t.Errorf("calls = %q", f.Calls)
	}
}

func TestCutRelease_DoesntCut(t *testing.T) {
	notReady := readyPlan()
	notReady.Checks[1] = releases.Check{Name: "ci", Detail: "failed on 1111111: test"}
	cases := []struct {
		name string
		plan *releases.Plan
		p    releaseParams
		want string
	}{
		{"answered no", readyPlan(), releaseParams{Terminal: true, In: strings.NewReader("n\n")}, "not released"},
		{"no answer", readyPlan(), releaseParams{Terminal: true, In: strings.NewReader("")}, "not released"},
		{"no terminal", readyPlan(), releaseParams{In: strings.NewReader("y\n")}, "pass -y"},
		{"not ready, even with -y", notReady, releaseParams{Yes: true}, "not releasing acme/tool v1.3.0: ci: failed on 1111111: test"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &hubtest.Fake{Release: &releases.CutResult{Plan: c.plan}}
			var out, errb bytes.Buffer
			c.p.Repo, c.p.Out, c.p.Err = "acme/tool", &out, &errb
			if code := cutRelease(t.Context(), f, c.p); code != 1 || !strings.Contains(errb.String(), c.want) {
				t.Errorf("code %d, stderr %q, want %q", code, errb.String(), c.want)
			}
			if f.Called("CutRelease") != 0 {
				t.Errorf("cut anyway: %q", f.Calls)
			}
		})
	}
}

func TestCutRelease_YesAndErrors(t *testing.T) {
	f := &hubtest.Fake{Release: &releases.CutResult{Plan: readyPlan(), WorkflowURL: "https://x/workflows/release.yml"}}
	var out, errb bytes.Buffer
	if code := cutRelease(t.Context(), f, releaseParams{Repo: "acme/tool", Tag: "v1.3.0", Yes: true, Out: &out, Err: &errb}); code != 0 ||
		!strings.Contains(out.String(), "dispatched v1.3.0; no run showed up yet: https://x/workflows/release.yml") || strings.Contains(out.String(), "[y/N]") {
		t.Errorf("code %d out %q err %q", code, out.String(), errb.String())
	}
	if f.Called("ReleasePlan acme/tool v1.3.0") != 1 {
		t.Errorf("calls = %q", f.Calls)
	}
	f = &hubtest.Fake{Err: errors.New("the Releases view is off")}
	out.Reset()
	errb.Reset()
	if code := cutRelease(t.Context(), f, releaseParams{Repo: "acme/tool", Yes: true, Out: &out, Err: &errb}); code != 1 || !strings.Contains(errb.String(), "the Releases view is off") {
		t.Errorf("code %d err %q", code, errb.String())
	}
}

// TestCutRelease_OlderCommit: a plan that walked back from HEAD prints
// which commit and why the newer ones were passed over, and cuts that
// commit; a release branch left behind is reported.
func TestCutRelease_OlderCommit(t *testing.T) {
	plan := readyPlan()
	plan.SHA = "3333333cccc"
	plan.PassedOver = []string{"1111111: ci_checks not passed: Lint in_progress", "2222222: ci_checks not passed: Lint failure"}
	f := &hubtest.Fake{Release: &releases.CutResult{Plan: plan, RunURL: "https://x/runs/1",
		CleanupErr: "couldn't delete ship/release/v1.3.0 in acme/tool (HTTP 502); delete it by hand"}}
	var out, errb bytes.Buffer
	if code := cutRelease(t.Context(), f, releaseParams{Repo: "acme/tool", Yes: true, Out: &out, Err: &errb}); code != 0 {
		t.Fatalf("code %d: %s", code, errb.String())
	}
	for _, want := range []string{
		"release.yml on main @ 3333333, 2 behind HEAD 1111111\n",
		"  passed over 1111111: ci_checks not passed: Lint in_progress\n",
		"  passed over 2222222: ci_checks not passed: Lint failure\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
	if !strings.Contains(errb.String(), "delete it by hand") {
		t.Errorf("err %q, want the branch left behind", errb.String())
	}
	if f.Called("CutRelease acme/tool v1.3.0 1111111aaaa 3333333cccc") != 1 {
		t.Errorf("calls = %q", f.Calls)
	}
}

func TestCutRelease_RunNotRead(t *testing.T) {
	f := &hubtest.Fake{Release: &releases.CutResult{Plan: readyPlan(), WorkflowURL: "https://x/wf", RunErr: "HTTP 502"}}
	var out, errb bytes.Buffer
	if code := cutRelease(t.Context(), f, releaseParams{Repo: "acme/tool", Yes: true, Out: &out, Err: &errb}); code != 0 ||
		!strings.Contains(out.String(), "dispatched v1.3.0; couldn't read its runs (HTTP 502): https://x/wf") {
		t.Errorf("code %d out %q err %q", code, out.String(), errb.String())
	}
}

// slowReleaser records whether each call came with a deadline, and answers
// the cut with cutErr.
type slowReleaser struct {
	cutErr    error
	deadlines []bool
}

func (s *slowReleaser) ReleasePlan(ctx context.Context, _, _ string) (*releases.Plan, error) {
	_, ok := ctx.Deadline()
	s.deadlines = append(s.deadlines, ok)
	return readyPlan(), nil
}

func (s *slowReleaser) CutRelease(ctx context.Context, _, _, _, _ string) (*releases.CutResult, error) {
	_, ok := ctx.Deadline()
	s.deadlines = append(s.deadlines, ok)
	return nil, s.cutErr
}

// TestCutRelease_TimedOut: the hub finishes a cut its caller gave up on, so
// a timeout says the release may be going and where to look.
func TestCutRelease_TimedOut(t *testing.T) {
	s := &slowReleaser{cutErr: fmt.Errorf("cut: %w", context.DeadlineExceeded)}
	var out, errb bytes.Buffer
	code := runCut(s, releaseParams{Repo: "acme/tool", Terminal: true, In: strings.NewReader("y\n"), Out: &out, Err: &errb})
	if code != 1 || !strings.Contains(errb.String(), "acme/tool v1.3.0 may still be releasing") ||
		!strings.Contains(errb.String(), "https://github.com/acme/tool/actions/workflows/release.yml") {
		t.Errorf("code %d, stderr %q", code, errb.String())
	}
	// No deadline spans the question: the client bounds each call.
	if len(s.deadlines) != 2 || s.deadlines[0] || s.deadlines[1] {
		t.Errorf("calls with a deadline = %v, want none of 2", s.deadlines)
	}
}

// TestCutRelease_NoAnswer: a cut that got no answer says it may still be
// releasing; one the hub refused says so plainly (#587). Both say first
// that the hub is releasing, since it can take a couple of minutes.
func TestCutRelease_NoAnswer(t *testing.T) {
	s := &slowReleaser{cutErr: fmt.Errorf("%w: hub unreachable: connection reset", api.ErrNoAnswer)}
	var out, errb bytes.Buffer
	code := runCut(s, releaseParams{Repo: "acme/tool", Yes: true, Out: &out, Err: &errb})
	want := "gh-hud release: no answer from the hub: hub unreachable: connection reset; acme/tool v1.3.0 may still be releasing. " +
		"Look before you try again: https://github.com/acme/tool/actions/workflows/release.yml"
	if code != 1 || !strings.Contains(errb.String(), want) ||
		!strings.Contains(errb.String(), "releasing acme/tool v1.3.0: the hub runs release.yml and looks for its run") {
		t.Errorf("code %d, stderr %q", code, errb.String())
	}

	s = &slowReleaser{cutErr: errors.New("release refused: the branch moved")}
	errb.Reset()
	if code := runCut(s, releaseParams{Repo: "acme/tool", Yes: true, Out: &out, Err: &errb}); code != 1 ||
		!strings.Contains(errb.String(), "gh-hud release: release refused: the branch moved") || strings.Contains(errb.String(), "may still be releasing") {
		t.Errorf("refused: code %d, stderr %q", code, errb.String())
	}
}

func TestRunReleaseUsage(t *testing.T) {
	var out, errb bytes.Buffer
	if code := runRelease(nil, &out, &errb); code != 2 || !strings.Contains(errb.String(), "usage: gh-hud release <owner/repo> [tag] [-y]") {
		t.Errorf("code %d: %s", code, errb.String())
	}
}

// waitingHub is a fake hub with runs of acme/tool waiting on you.
func waitingHub(ws ...releases.Waiting) *hubtest.Fake {
	f := &hubtest.Fake{}
	f.SetSnap(hub.Snapshot{Releases: &releases.Snapshot{Repos: []releases.Repo{{Repo: "acme/tool", Waiting: ws}}}})
	return f
}

var waitingRun = releases.Waiting{Repo: "acme/tool", RunID: 42, Tag: "v1.3.0", Head: "5c2bad0aaaa", Actor: "jflowers", TriggeredBy: "jflowers",
	URL: "https://github.com/acme/tool/actions/runs/42", Reason: "not cut by gh-hud",
	Environments: []releases.PendingEnv{{ID: 7, Name: "release", CanApprove: true}}}

func TestReviewRelease_AsksThenApproves(t *testing.T) {
	f := waitingHub(waitingRun)
	var out, errb bytes.Buffer
	code := reviewRelease(t.Context(), f, reviewParams{Approve: true, Repo: "acme/tool", Terminal: true, In: strings.NewReader("y\n"), Out: &out, Err: &errb})
	if code != 0 {
		t.Fatalf("code %d: %s", code, errb.String())
	}
	for _, want := range []string{
		"acme/tool run 42 (v1.3.0) waits on release, started by jflowers at 5c2bad0: not cut by gh-hud",
		"Approve run 42 of acme/tool? [y/N]", "approved https://github.com/acme/tool/actions/runs/42",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
	if f.Called("ReviewRelease acme/tool 42 true") != 1 {
		t.Errorf("calls = %q", f.Calls)
	}
}

func TestReviewRelease_RejectsByID(t *testing.T) {
	other := waitingRun
	other.RunID, other.Actor, other.TriggeredBy = 43, "jflowers", "mallory"
	f := waitingHub(waitingRun, other)
	var out, errb bytes.Buffer
	code := reviewRelease(t.Context(), f, reviewParams{Repo: "acme/tool", RunID: 43, Yes: true, Out: &out, Err: &errb})
	if code != 0 || f.Called("ReviewRelease acme/tool 43 false") != 1 || !strings.Contains(out.String(), "started by jflowers, re-run by mallory") {
		t.Errorf("code %d, calls %q, out %s %s", code, f.Calls, out.String(), errb.String())
	}
}

func TestReviewRelease_DoesntReview(t *testing.T) {
	for _, c := range []struct {
		name string
		f    *hubtest.Fake
		p    reviewParams
		want string
	}{
		{"nothing waits", waitingHub(), reviewParams{Approve: true, Yes: true}, "no release run of acme/tool waits on your review"},
		{"two wait", waitingHub(waitingRun, releases.Waiting{Repo: "acme/tool", RunID: 43, Actor: "x"}), reviewParams{Approve: true, Yes: true},
			"2 runs of acme/tool wait on your review: name one by its ID"},
		{"answered no", waitingHub(waitingRun), reviewParams{Approve: true, Terminal: true, In: strings.NewReader("n\n")}, "left waiting"},
		{"no terminal", waitingHub(waitingRun), reviewParams{Approve: true, In: strings.NewReader("y\n")}, "pass -y to approve"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			c.p.Repo, c.p.Out, c.p.Err = "acme/tool", &out, &errb
			if code := reviewRelease(t.Context(), c.f, c.p); code != 1 || !strings.Contains(errb.String(), c.want) || c.f.Called("ReviewRelease") != 0 {
				t.Errorf("code %d, err %q (want %q), calls %q", code, errb.String(), c.want, c.f.Calls)
			}
		})
	}
	f := waitingHub(waitingRun)
	f.Err = errors.New("the agent token can't cut, approve or reject a release")
	var out, errb bytes.Buffer
	if code := reviewRelease(t.Context(), f, reviewParams{Approve: true, Repo: "acme/tool", Yes: true, Out: &out, Err: &errb}); code != 1 || !strings.Contains(errb.String(), "can't cut, approve or reject") {
		t.Errorf("hub refused: code %d, %s", code, errb.String())
	}
}

func TestRunReleaseReviewUsage(t *testing.T) {
	var out, errb bytes.Buffer
	if code := runRelease([]string{"approve"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "gh-hud release approve|reject <owner/repo> [run] [-y]") {
		t.Errorf("code %d: %s", code, errb.String())
	}
	errb.Reset()
	if code := runRelease([]string{"reject", "acme/tool", "abc"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), `"abc" isn't a run ID`) {
		t.Errorf("code %d: %s", code, errb.String())
	}
}
