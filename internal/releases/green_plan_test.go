package releases

// Pinning release-planning FR-008 (task 6.3 of release-walkback-observability):
// the plumbing that change added — the walk's progress lines through
// PlanOptions.Logger, the secondary-limit retry wrapping every read, the
// fan-out inside ciCheck — must not alter what a successful plan says.
// walkable() with HEAD's ci_checks green, the logging running beside it, and
// the plan reads exactly as it would have before any of it existed.

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestGreenPlanUnchanged: walkable() with HEAD green — the state
// TestNewPlan_GreenHeadWithOtherChecksGoing builds — releases HEAD itself,
// passing over nothing, with the plumbing switched on. Every expected value
// below is a literal a walk test already pins for this fixture; where a green
// HEAD's plan differs from TestNewPlan_WalksBackToGreen's walked-back one —
// three unreleased commits, no passed-over note in the CI detail — the
// fixture makes the difference: its compare says three commits since
// v1.10.0-rc.1 up to HEAD, and HEAD was never passed over.
func TestGreenPlanUnchanged(t *testing.T) {
	f := walkable()
	f.resp[runsPath(head)] = `{"check_runs": [` + required("success", "success", "success") + `,
		{"name": "Gaze AI Report / Gaze AI Report", "status": "in_progress", "conclusion": null},
		{"name": "CI OK", "status": "in_progress", "conclusion": null}]}`

	// ReleasePlan's brackets around NewPlan, mirrored from
	// internal/hub/release.go (the real ones are pinned by
	// internal/hub/release_test.go): the capture stands in for the hub's
	// Logf, so the logging codepath runs as it does in production.
	var l logCapture
	start := time.Now()
	l.logf("release %s: planning, walking back from HEAD at most %d commits for a green one", "acme/tool", MaxWalk)
	p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool", Logger: l.logf})
	took := time.Since(start).Round(time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	l.logf("release %s: chose %.7s in %s", "acme/tool", p.SHA, took)

	if !p.Ready() {
		t.Fatalf("not ready: %v", p.Failed())
	}
	// FR-008's "Green HEAD still plans instantly": the walk's first commit
	// is green, so it releases HEAD and passes over nothing.
	if p.SHA != head || p.Head != head {
		t.Errorf("sha %.7s head %.7s, want HEAD 1111111 planned", p.SHA, p.Head)
	}
	if len(p.PassedOver) != 0 {
		t.Errorf("passed over = %q, want none: HEAD was green", p.PassedOver)
	}
	if p.Repo != "acme/tool" || p.Branch != "main" || p.Latest != "v1.10.0-rc.1" ||
		p.Suggested != "v1.10.0" || p.Tag != "v1.10.0" || p.Workflow != "release.yml" || p.Ahead != 3 {
		t.Errorf("plan = repo %q branch %q latest %q suggested %q tag %q workflow %q ahead %d",
			p.Repo, p.Branch, p.Latest, p.Suggested, p.Tag, p.Workflow, p.Ahead)
	}
	// What's released is HEAD's three commits since v1.10.0-rc.1, newest
	// first — not green's one.
	wantCommits := []Commit{
		{SHA: head, Subject: "chore: head", Type: "chore"},
		{SHA: mid, Subject: "feat: mid", Type: "feat"},
		{SHA: green, Subject: "fix: green", Type: "fix"},
	}
	if !slices.Equal(p.Commits, wantCommits) {
		t.Errorf("commits = %+v, want %+v", p.Commits, wantCommits)
	}
	wantChecks := []Check{
		{Name: CheckTag, OK: true, Detail: "v1.10.0 after v1.10.0-rc.1"},
		{Name: CheckUnreleased, OK: true, Detail: "3 commits since v1.10.0-rc.1"},
		{Name: CheckCI, OK: true, Detail: "ci_checks passed on 1111111: Lint, Test (ubuntu-latest), Vulnerabilities"},
		{Name: CheckWorkflow, OK: true, Detail: "release.yml"},
		{Name: CheckRunning, OK: true, Detail: "no release run going"},
	}
	if !slices.Equal(p.Checks, wantChecks) {
		t.Errorf("checks = %+v, want %+v", p.Checks, wantChecks)
	}
	// The walk visited exactly one commit: HEAD's checks once, no
	// ancestor's checks or commit read.
	if f.calls[runsPath(head)] != 1 || f.calls[runsPath(mid)] != 0 || f.calls[runsPath(green)] != 0 ||
		f.calls["repos/acme/tool/commits/"+mid] != 0 {
		t.Errorf("read HEAD's checks %d times, mid's %d, green's %d, mid's commit %d: want one visited commit",
			f.calls[runsPath(head)], f.calls[runsPath(mid)], f.calls[runsPath(green)], f.calls["repos/acme/tool/commits/"+mid])
	}
	// The logging codepath executed — the capture holds at least the hub's
	// two brackets — and nothing from the walk itself: chosen on its first
	// commit, it had nothing to report. A walk line here would mean the
	// plumbing spoke where the plan didn't change.
	if len(l.lines) != 2 {
		t.Fatalf("the call logged %d lines, want the hub's start and chose brackets only:\n%s",
			len(l.lines), strings.Join(l.lines, "\n"))
	}
	if want := "release acme/tool: planning, walking back from HEAD at most 30 commits for a green one"; l.lines[0] != want {
		t.Errorf("start line = %q, want %q", l.lines[0], want)
	}
	if want := "release acme/tool: chose 1111111 in "; !strings.HasPrefix(l.lines[1], want) {
		t.Errorf("chose line = %q, want it naming the pinned SHA: %q", l.lines[1], want)
	}
}
