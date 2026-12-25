package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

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
	if code != 0 || f.Called("ReviewRelease acme/tool 43 false") != 1 || !strings.Contains(out.String(), "started by jflowers, re-run by mallory") ||
		!strings.Contains(out.String(), "\nrejected https://github.com/acme/tool/actions/runs/43\n") {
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

// TestRunReviewCmd_NoHub: good arguments get as far as the hub, and the
// error says how to name one elsewhere; a run ID that isn't positive is
// a usage error.
func TestRunReviewCmd_NoHub(t *testing.T) {
	t.Setenv(envHub, "")
	var out, errb bytes.Buffer
	code := runRelease([]string{"approve", "acme/tool", "#42", "-y", "-state-dir", t.TempDir()}, &out, &errb)
	if code != 1 || !strings.HasPrefix(errb.String(), "gh-hud release approve: ") || !strings.Contains(errb.String(), errNoHub.Error()) {
		t.Errorf("code %d, stderr %q: want 1 and %q", code, errb.String(), errNoHub)
	}
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", out.String())
	}
	errb.Reset()
	if code := runRelease([]string{"reject", "acme/tool", "0", "-state-dir", t.TempDir()}, &out, &errb); code != 2 || !strings.Contains(errb.String(), `"0" isn't a run ID`) {
		t.Errorf("run 0: code %d, %s", code, errb.String())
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

// readyPlanJSON is readyPlan as gh-hud release -json prints it.
const readyPlanJSON = `"plan": {
    "repo": "acme/tool",
    "branch": "main",
    "head": "1111111aaaa",
    "sha": "1111111aaaa",
    "passed_over": [],
    "latest": "v1.2.3",
    "tag": "v1.3.0",
    "suggested": "v1.3.0",
    "workflow": "release.yml",
    "ahead": 2,
    "commits": [
      {
        "sha": "a2aaaaaaa",
        "subject": "feat!: --json",
        "type": "feat",
        "breaking": true
      },
      {
        "sha": "a1aaaaaaa",
        "subject": "fix: x",
        "type": "fix"
      }
    ],
    "checks": [
      {
        "name": "tag",
        "ok": true,
        "detail": "v1.3.0 after v1.2.3"
      },
      {
        "name": "ci",
        "ok": true,
        "detail": "nothing failed"
      }
    ],
    "ready": true
  }`

func TestCutRelease_JSON(t *testing.T) {
	cutJSON := `,
  "cut": {
    "ref": "main",
    "run_url": "https://x/runs/1",
    "run_id": 1,
    "workflow_url": "https://x/workflows/release.yml",
    "cleanup_error": "delete ship/release/v1.3.0 by hand"
  }`
	notReady := readyPlan()
	notReady.Checks[1] = releases.Check{Name: "ci", Detail: "failed on 1111111: test"}
	notReadyJSON := strings.Replace(strings.Replace(readyPlanJSON, `"ok": true,
        "detail": "nothing failed"`, `"ok": false,
        "detail": "failed on 1111111: test"`, 1), `"ready": true`, `"ready": false`, 1)
	cases := []struct {
		name    string
		plan    *releases.Plan
		p       releaseParams
		cutErr  error
		code    int
		out     string
		stderr  string
		cutCall int
	}{
		// Without -y it's a read: no question, even at a terminal, and no cut.
		{name: "plan only", plan: readyPlan(), p: releaseParams{Terminal: true, In: strings.NewReader("y\n")}, out: "{\n  " + readyPlanJSON + "\n}\n"},
		{name: "not ready, plan only", plan: notReady, out: "{\n  " + notReadyJSON + "\n}\n"},
		{name: "cut", plan: readyPlan(), p: releaseParams{Yes: true}, out: "{\n  " + readyPlanJSON + cutJSON + "\n}\n", cutCall: 1,
			stderr: "gh-hud release: releasing acme/tool v1.3.0: the hub runs release.yml and looks for its run…\ngh-hud release: delete ship/release/v1.3.0 by hand\n"},
		{name: "not ready with -y", plan: notReady, p: releaseParams{Yes: true}, code: 1, out: "{\n  " + notReadyJSON + "\n}\n",
			stderr: "gh-hud release: not releasing acme/tool v1.3.0: ci: failed on 1111111: test\n"},
		{name: "cut refused", plan: readyPlan(), p: releaseParams{Yes: true}, cutErr: errors.New("release refused: the branch moved"), code: 1,
			out: "{\n  " + readyPlanJSON + "\n}\n", cutCall: 1,
			stderr: "gh-hud release: releasing acme/tool v1.3.0: the hub runs release.yml and looks for its run…\ngh-hud release: release refused: the branch moved\n"},
		{name: "no answer", plan: readyPlan(), p: releaseParams{Yes: true}, cutErr: fmt.Errorf("cut: %w", api.ErrNoAnswer), code: 1,
			out: "{\n  " + readyPlanJSON + "\n}\n", cutCall: 1,
			stderr: "gh-hud release: releasing acme/tool v1.3.0: the hub runs release.yml and looks for its run…\n" +
				"gh-hud release: cut: no answer from the hub; acme/tool v1.3.0 may still be releasing. Look before you try again: https://github.com/acme/tool/actions/workflows/release.yml\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &hubtest.Fake{Release: &releases.CutResult{Plan: c.plan, Ref: "main", RunURL: "https://x/runs/1", RunID: 1,
				WorkflowURL: "https://x/workflows/release.yml", CleanupErr: "delete ship/release/v1.3.0 by hand"}}
			var out, errb bytes.Buffer
			c.p.Repo, c.p.JSON, c.p.Out, c.p.Err = "acme/tool", true, &out, &errb
			if code := cutRelease(t.Context(), cutErrReleaser{f, c.cutErr}, c.p); code != c.code {
				t.Errorf("code %d, want %d", code, c.code)
			}
			if out.String() != c.out {
				t.Errorf("stdout:\n%s\nwant:\n%s", out.String(), c.out)
			}
			if errb.String() != c.stderr {
				t.Errorf("stderr %q, want %q", errb.String(), c.stderr)
			}
			if f.Called("CutRelease acme/tool v1.3.0 1111111aaaa 1111111aaaa") != c.cutCall {
				t.Errorf("calls = %q", f.Calls)
			}
		})
	}
}

// cutErrReleaser is f with CutRelease failing with err, when it's set.
type cutErrReleaser struct {
	*hubtest.Fake
	err error
}

func (c cutErrReleaser) CutRelease(ctx context.Context, repo, tag, head, sha string) (*releases.CutResult, error) {
	res, err := c.Fake.CutRelease(ctx, repo, tag, head, sha)
	if c.err != nil {
		return nil, c.err
	}
	return res, err
}

func TestParseRelease(t *testing.T) {
	for _, c := range []struct {
		name   string
		args   []string
		cut    releaseParams
		review *reviewParams
	}{
		{"cut", []string{"acme/tool"}, releaseParams{Repo: "acme/tool"}, nil},
		{"cut a tag, -json -y", []string{"acme/tool", "-json", "v1.3.0", "-y"}, releaseParams{Repo: "acme/tool", Tag: "v1.3.0", Yes: true, JSON: true}, nil},
		{"approve -json", []string{"approve", "-json", "acme/tool"}, releaseParams{}, &reviewParams{Approve: true, Repo: "acme/tool", JSON: true}},
		{"reject a run, -y", []string{"reject", "acme/tool", "#43", "-y"}, releaseParams{}, &reviewParams{Repo: "acme/tool", RunID: 43, Yes: true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			rc, code := parseRelease(c.args, nil, &out, &errb)
			if code != 0 {
				t.Fatalf("code %d: %s", code, errb.String())
			}
			got := rc.cut
			got.In, got.Out, got.Err = nil, nil, nil
			if got != c.cut {
				t.Errorf("cut = %+v, want %+v", got, c.cut)
			}
			switch {
			case c.review == nil && rc.review != nil:
				t.Errorf("review = %+v, want none", *rc.review)
			case c.review != nil && rc.review == nil:
				t.Errorf("no review, want %+v", *c.review)
			case c.review != nil:
				r := *rc.review
				r.In, r.Out, r.Err = nil, nil, nil
				if r != *c.review {
					t.Errorf("review = %+v, want %+v", r, *c.review)
				}
			}
		})
	}
}

func TestReviewRelease_JSON(t *testing.T) {
	full := waitingRun
	full.Attempt, full.Workflow, full.Title = 2, "release.yml", "release v1.3.0"
	full.CreatedAt = time.Date(2026, 12, 24, 9, 30, 0, 0, time.UTC)
	run := `"run": {
    "repo": "acme/tool",
    "run_id": 42,
    "attempt": 2,
    "workflow": "release.yml",
    "title": "release v1.3.0",
    "tag": "v1.3.0",
    "head": "5c2bad0aaaa",
    "actor": "jflowers",
    "triggered_by": "jflowers",
    "url": "https://github.com/acme/tool/actions/runs/42",
    "created_at": "2026-12-24T09:30:00Z",
    "environments": [
      "release"
    ],
    "reason": "not cut by gh-hud"
  }`
	// The fake hub's answer: its fresh read of the run.
	reviewed := `"run": {
    "repo": "acme/tool",
    "run_id": 42,
    "tag": "v1.2.4",
    "url": "https://github.com/acme/tool/actions/runs/42",
    "environments": [
      "release"
    ]
  }`
	for _, c := range []struct {
		name string
		p    reviewParams
		out  string
		call string
	}{
		{"show only", reviewParams{Approve: true, Terminal: true, In: strings.NewReader("y\n")}, "{\n  " + run + "\n}\n", ""},
		{"approve", reviewParams{Approve: true, Yes: true}, "{\n  " + reviewed + ",\n  \"done\": \"approved\"\n}\n", "ReviewRelease acme/tool 42 true"},
		{"reject", reviewParams{Yes: true}, "{\n  " + reviewed + ",\n  \"done\": \"rejected\"\n}\n", "ReviewRelease acme/tool 42 false"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := waitingHub(full)
			var out, errb bytes.Buffer
			c.p.Repo, c.p.JSON, c.p.Out, c.p.Err = "acme/tool", true, &out, &errb
			if code := reviewRelease(t.Context(), f, c.p); code != 0 {
				t.Fatalf("code %d: %s", code, errb.String())
			}
			if out.String() != c.out {
				t.Errorf("stdout:\n%s\nwant:\n%s", out.String(), c.out)
			}
			if got := f.Called("ReviewRelease"); (c.call == "" && got != 0) || (c.call != "" && (got != 1 || f.Called(c.call) != 1)) {
				t.Errorf("calls = %q, want %q", f.Calls, c.call)
			}
		})
	}
	t.Run("hub refused", func(t *testing.T) {
		f := waitingHub(waitingRun)
		f.Err = errors.New("the agent token can't cut, approve or reject a release")
		var out, errb bytes.Buffer
		code := reviewRelease(t.Context(), f, reviewParams{Approve: true, Repo: "acme/tool", Yes: true, JSON: true, Out: &out, Err: &errb})
		if code != 1 || out.String() != "" || errb.String() != "gh-hud release approve: the agent token can't cut, approve or reject a release\n" {
			t.Errorf("code %d, stdout %q, stderr %q", code, out.String(), errb.String())
		}
	})
}
