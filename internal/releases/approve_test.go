package releases

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeReviewer is fakeAPI plus the token's login and the reviews given.
type fakeReviewer struct {
	*fakeAPI
	login     string
	mu        sync.Mutex
	reviews   []string // "repo run ids approve|reject comment"
	reviewErr error
}

func (f *fakeReviewer) User(context.Context) (string, error) {
	if f.login == "" {
		return "", errors.New("HTTP 401")
	}
	return f.login, nil
}

func (f *fakeReviewer) ReviewDeployments(_ context.Context, repo string, runID int64, ids []int64, approve bool, comment string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.reviewErr != nil {
		return f.reviewErr
	}
	state := "reject"
	if approve {
		state = "approve"
	}
	f.reviews = append(f.reviews, fmt.Sprintf("%s %d %v %s %s", repo, runID, ids, state, comment))
	return nil
}

const (
	gateRepo  = "acme/tool"
	gateHead  = "5c2bad0e923726bb8f53819437f26f70e12eed17"
	gateNonce = "0123456789abcdef"
	gateRun   = int64(51654104401)
)

var gateNow = time.Date(2026, 12, 24, 20, 0, 0, 0, time.UTC)

// waitingRepo is a repo whose release run, the one the cut started, waits
// on the release environment: every rule holds.
func waitingRepo() *fakeReviewer {
	return &fakeReviewer{login: "jflowers", fakeAPI: &fakeAPI{resp: map[string]string{
		"repos/acme/tool/actions/runs?status=waiting&per_page=30": `{"workflow_runs": [` + runJSON("jflowers", "jflowers", "release v1.3.0 "+gateNonce) + `]}`,
		fmt.Sprintf("repos/acme/tool/actions/runs/%d/pending_deployments", gateRun): `[
			{"environment": {"id": 7, "name": "release"}, "current_user_can_approve": true}]`,
		"repos/acme/tool/git/ref/tags/v1.3.0": `{"object": {"sha": "` + gateHead + `", "type": "commit"}}`,
		fmt.Sprintf("repos/acme/tool/actions/runs/%d/attempts/1/jobs?per_page=100", gateRun): `{"jobs": [
			{"name": "Release / Settings", "status": "completed", "conclusion": "success"},
			{"name": "Release / Preflight", "status": "completed", "conclusion": "success"},
			{"name": "Release / GitHub release", "status": "completed", "conclusion": "skipped"},
			{"name": "Publish to PyPI", "status": "waiting", "conclusion": null}]}`,
	}}}
}

func runJSON(actor, triggering, title string) string {
	return fmt.Sprintf(`{"id": %d, "run_attempt": 1, "path": ".github/workflows/release.yml", "display_title": %q,
		"head_sha": %q, "html_url": "https://github.com/acme/tool/actions/runs/%d", "status": "waiting",
		"created_at": "2026-12-24T19:36:20Z", "actor": {"login": %q}, "triggering_actor": {"login": %q}}`,
		gateRun, title, gateHead, gateRun, actor, triggering)
}

// gateCut is the record of the cut that started the run.
func gateCut() CutRecord {
	return CutRecord{Repo: gateRepo, Workflow: "release.yml", Tag: "v1.3.0", Head: gateHead, Nonce: gateNonce,
		RunID: gateRun, Caller: OwnerCaller, At: gateNow.Add(-25 * time.Minute)}
}

func newTestGate(t *testing.T, f *fakeReviewer, cuts ...CutRecord) *Gate {
	t.Helper()
	store := &CutStore{}
	for _, c := range cuts {
		if err := store.Add(c, gateNow); err != nil {
			t.Fatal(err)
		}
	}
	return NewGate(GateOptions{Cuts: store, API: f, Now: func() time.Time { return gateNow }})
}

func TestGate_ApprovesTheCutsRun(t *testing.T) {
	f := waitingRepo()
	g := newTestGate(t, f, gateCut())
	left, err := g.Pass(t.Context(), gateRepo, []string{"release"})
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("left waiting = %+v, want none", left)
	}
	want := fmt.Sprintf("acme/tool %d [7] approve Approved by gh-hud for the release it cut for jflowers: v1.3.0 at 5c2bad0 (nonce %s).", gateRun, gateNonce)
	if len(f.reviews) != 1 || f.reviews[0] != want {
		t.Errorf("reviews = %q, want %q", f.reviews, want)
	}
	c := g.Cuts()[0]
	if len(c.Approved) != 1 || c.Approved[0].Attempt != 1 || c.Approved[0].Environments[0] != 7 || !c.Approved[0].At.Equal(gateNow) {
		t.Errorf("approved = %+v", c.Approved)
	}
}

// TestGate_GuardedRepoCommentDoesntNameTheTool: in an org that must
// never see this tool's name, the approval comment still names the plan.
func TestGate_GuardedRepoCommentDoesntNameTheTool(t *testing.T) {
	got := approvalComment(CutRecord{Repo: "zero-dot-force/snake-eyes", Tag: "v0.2.2", Head: gateHead, Nonce: gateNonce}, "jflowers")
	want := "Approved automatically for the release jflowers cut: v0.2.2 at 5c2bad0 (nonce 0123456789abcdef). The run's actor, name, tag and commit match the recorded plan."
	if got != want {
		t.Errorf("comment = %q, want %q", got, want)
	}
}

// TestGate_Refuses: each rule, broken alone, leaves the run waiting on
// you with why, and approves (or rejects) nothing.
func TestGate_Refuses(t *testing.T) {
	jobs := fmt.Sprintf("repos/acme/tool/actions/runs/%d/attempts/1/jobs?per_page=100", gateRun)
	waiting := "repos/acme/tool/actions/runs?status=waiting&per_page=30"
	pending := fmt.Sprintf("repos/acme/tool/actions/runs/%d/pending_deployments", gateRun)
	for _, c := range []struct {
		name string
		edit func(f *fakeReviewer, cut *CutRecord, envs *[]string)
		want string
	}{
		{"unrecorded run", func(_ *fakeReviewer, cut *CutRecord, _ *[]string) { cut.RunID, cut.Nonce = 99, "ffffffffffffffff" },
			"not cut by gh-hud"},
		{"recorded for another caller", func(_ *fakeReviewer, cut *CutRecord, _ *[]string) { cut.Caller = "local" },
			"cut by local, not the owner"},
		{"wrong actor", func(f *fakeReviewer, _ *CutRecord, _ *[]string) {
			f.resp[waiting] = `{"workflow_runs": [` + runJSON("mallory", "mallory", "release v1.3.0 "+gateNonce) + `]}`
		}, "dispatched by mallory, not jflowers"},
		{"re-run by someone else", func(f *fakeReviewer, _ *CutRecord, _ *[]string) {
			f.resp[waiting] = `{"workflow_runs": [` + runJSON("jflowers", "mallory", "release v1.3.0 "+gateNonce) + `]}`
		}, "re-run by mallory, not jflowers"},
		{"token's login unknown", func(f *fakeReviewer, _ *CutRecord, _ *[]string) { f.login = "" },
			"couldn't read whose token gh-hud has"},
		{"nonce mismatch", func(f *fakeReviewer, _ *CutRecord, _ *[]string) {
			f.resp[waiting] = `{"workflow_runs": [` + runJSON("jflowers", "jflowers", "release v1.3.0 fedcba9876543210") + `]}`
		}, "the run name doesn't carry the cut's nonce"},
		{"workflow without a nonce input", func(_ *fakeReviewer, cut *CutRecord, _ *[]string) { cut.Nonce = "" },
			"its release workflow has no nonce input, so gh-hud can't tell its run from another dispatch"},
		{"another tag in the run name", func(f *fakeReviewer, _ *CutRecord, _ *[]string) {
			f.resp[waiting] = `{"workflow_runs": [` + runJSON("jflowers", "jflowers", "release v9.9.9 "+gateNonce) + `]}`
		}, "the run name doesn't name the cut's tag v1.3.0"},
		{"another commit", func(_ *fakeReviewer, cut *CutRecord, _ *[]string) { cut.Head = strings.Repeat("e", 40) },
			"a run of 5c2bad0, not the plan's eeeeeee"},
		{"another workflow", func(_ *fakeReviewer, cut *CutRecord, _ *[]string) { cut.Workflow = "publish.yml" },
			"a run of release.yml, not the cut's publish.yml"},
		{"unexpected environment", func(f *fakeReviewer, _ *CutRecord, _ *[]string) {
			f.resp[pending] = `[{"environment": {"id": 8, "name": "production"}, "current_user_can_approve": true}]`
		}, "waits on environment production, which repos.yaml doesn't name for acme/tool"},
		{"no environments in repos.yaml", func(_ *fakeReviewer, _ *CutRecord, envs *[]string) { *envs = nil },
			"repos.yaml names no environments for acme/tool"},
		{"token can't approve", func(f *fakeReviewer, _ *CutRecord, _ *[]string) {
			f.resp[pending] = `[{"environment": {"id": 7, "name": "release"}, "current_user_can_approve": false}]`
		}, "gh-hud's token can't approve environment release"},
		{"tag moved", func(f *fakeReviewer, _ *CutRecord, _ *[]string) {
			f.resp["repos/acme/tool/git/ref/tags/v1.3.0"] = `{"object": {"sha": "` + strings.Repeat("d", 40) + `", "type": "commit"}}`
		}, "tag v1.3.0 points at ddddddd, not the plan's 5c2bad0"},
		{"annotated tag moved", func(f *fakeReviewer, _ *CutRecord, _ *[]string) {
			f.resp["repos/acme/tool/git/ref/tags/v1.3.0"] = `{"object": {"sha": "t1", "type": "tag"}}`
			f.resp["repos/acme/tool/git/tags/t1"] = `{"object": {"sha": "` + strings.Repeat("d", 40) + `", "type": "commit"}}`
		}, "tag v1.3.0 points at ddddddd, not the plan's 5c2bad0"},
		{"no tag", func(f *fakeReviewer, _ *CutRecord, _ *[]string) {
			delete(f.resp, "repos/acme/tool/git/ref/tags/v1.3.0")
		},
			"tag v1.3.0 doesn't exist"},
		{"failed preflight", func(f *fakeReviewer, _ *CutRecord, _ *[]string) {
			f.resp[jobs] = `{"jobs": [{"name": "Release / Preflight", "status": "completed", "conclusion": "failure"},
				{"name": "Publish to PyPI", "status": "waiting"}]}`
		}, "job Release / Preflight ended failure"},
		{"no job done", func(f *fakeReviewer, _ *CutRecord, _ *[]string) {
			f.resp[jobs] = `{"jobs": [{"name": "Publish to PyPI", "status": "waiting"}]}`
		}, "no job succeeded before the review (the preflight makes the tag)"},
		{"stale cut", func(_ *fakeReviewer, cut *CutRecord, _ *[]string) { cut.At = gateNow.Add(-24 * time.Hour) },
			"cut over 24 hours ago"},
		{"second approval", func(_ *fakeReviewer, cut *CutRecord, _ *[]string) {
			cut.Approved = []CutApproval{{Attempt: 1, Environments: []int64{7}, At: gateNow.Add(-time.Minute)}}
		}, "gh-hud already approved release on this attempt once"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := waitingRepo()
			cut := gateCut()
			envs := []string{"release"}
			c.edit(f, &cut, &envs)
			g := newTestGate(t, f, cut)
			left, err := g.Pass(t.Context(), gateRepo, envs)
			if err != nil {
				t.Fatal(err)
			}
			if len(f.reviews) != 0 {
				t.Errorf("reviews = %q, want none", f.reviews)
			}
			if len(left) != 1 || left[0].Reason != c.want || left[0].RunID != gateRun {
				t.Fatalf("left = %+v, want run %d with %q", left, gateRun, c.want)
			}
		})
	}
}

// TestGate_ApprovesASecondEnvironment: once is per environment and
// attempt: a second gated job, for which every rule holds, is approved.
func TestGate_ApprovesASecondEnvironment(t *testing.T) {
	f := waitingRepo()
	f.resp[fmt.Sprintf("repos/acme/tool/actions/runs/%d/pending_deployments", gateRun)] = `[
		{"environment": {"id": 9, "name": "docs"}, "current_user_can_approve": true}]`
	cut := gateCut()
	cut.Approved = []CutApproval{{Attempt: 1, Environments: []int64{7}, At: gateNow.Add(-time.Minute)}}
	g := newTestGate(t, f, cut)
	left, err := g.Pass(t.Context(), gateRepo, []string{"release", "docs"})
	if err != nil || len(left) != 0 || len(f.reviews) != 1 || !strings.Contains(f.reviews[0], "[9] approve") {
		t.Errorf("left %+v, %v; reviews %q", left, err, f.reviews)
	}
}

// TestGate_ApprovalSurvivesARestart: the cut recorded before a restart is
// read back from the file, and its run approved after it; the approval
// is saved too, so a third hub doesn't approve it again.
func TestGate_ApprovalSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "release-cuts.json")
	before, err := OpenCuts(path, gateNow)
	if err != nil {
		t.Fatal(err)
	}
	g := NewGate(GateOptions{Cuts: before, API: waitingRepo(), Now: func() time.Time { return gateNow.Add(-25 * time.Minute) }})
	res := &CutResult{Plan: &Plan{Repo: gateRepo, Workflow: "release.yml", Tag: "v1.3.0", SHA: gateHead}, RunID: 0, Nonce: gateNonce}
	if err := g.Record(res, OwnerCaller); err != nil {
		t.Fatal(err)
	}

	after, err := OpenCuts(path, gateNow)
	if err != nil {
		t.Fatal(err)
	}
	f := waitingRepo()
	g2 := NewGate(GateOptions{Cuts: after, API: f, Now: func() time.Time { return gateNow }})
	if repos := g2.OpenRepos(); len(repos) != 1 || repos[0] != gateRepo {
		t.Errorf("open repos = %v", repos)
	}
	left, err := g2.Pass(t.Context(), gateRepo, []string{"release"})
	if err != nil || len(left) != 0 || len(f.reviews) != 1 {
		t.Fatalf("after the restart: left %+v, %v; reviews %q", left, err, f.reviews)
	}

	third, err := OpenCuts(path, gateNow)
	if err != nil {
		t.Fatal(err)
	}
	c := third.List()
	// Found by its nonce (the cut saw no run in time), then approved.
	if len(c) != 1 || c[0].RunID != gateRun || len(c[0].Approved) != 1 {
		t.Fatalf("saved = %+v", c)
	}
	f3 := waitingRepo()
	left, _ = NewGate(GateOptions{Cuts: third, API: f3, Now: func() time.Time { return gateNow }}).Pass(t.Context(), gateRepo, []string{"release"})
	if len(f3.reviews) != 0 || len(left) != 1 || left[0].Reason != "gh-hud already approved release on this attempt once" {
		t.Errorf("third hub: reviews %q, left %+v", f3.reviews, left)
	}
}

func TestGate_RecordRefusesAnyoneButTheOwner(t *testing.T) {
	g := newTestGate(t, waitingRepo())
	res := &CutResult{Plan: &Plan{Repo: gateRepo, Workflow: "release.yml", Tag: "v1.3.0", SHA: gateHead}, Nonce: gateNonce}
	for _, who := range []string{"agent", "local", ""} {
		if err := g.Record(res, who); !errors.Is(err, ErrRefused) {
			t.Errorf("Record(%q) = %v, want ErrRefused", who, err)
		}
	}
	if len(g.Cuts()) != 0 {
		t.Errorf("cuts = %+v, want none", g.Cuts())
	}
}

// TestGate_InactiveHubApprovesNothing: a hub that doesn't own dispatch
// leaves the approving to the one that does.
func TestGate_InactiveHubApprovesNothing(t *testing.T) {
	f := waitingRepo()
	store := &CutStore{}
	_ = store.Add(gateCut(), gateNow)
	g := NewGate(GateOptions{Cuts: store, API: f, Now: func() time.Time { return gateNow }, Active: func() bool { return false }})
	left, err := g.Pass(t.Context(), gateRepo, []string{"release"})
	if err != nil || len(f.reviews) != 0 || len(left) != 1 || left[0].Reason != "the gh-hud that owns dispatch approves it" {
		t.Errorf("left %+v, %v; reviews %q", left, err, f.reviews)
	}
}

func TestGate_ApproveFailureWaitsOnYou(t *testing.T) {
	f := waitingRepo()
	f.reviewErr = errors.New("HTTP 422")
	g := newTestGate(t, f, gateCut())
	left, err := g.Pass(t.Context(), gateRepo, []string{"release"})
	if err != nil || len(left) != 1 || left[0].Reason != "approving it failed: HTTP 422" || len(g.Cuts()[0].Approved) != 0 {
		t.Errorf("left %+v, %v; cut %+v", left, err, g.Cuts())
	}
}

func TestGate_Review(t *testing.T) {
	f := waitingRepo()
	f.resp[fmt.Sprintf("repos/acme/tool/actions/runs/%d", gateRun)] = runJSON("mallory", "mallory", "release v1.3.0")
	g := newTestGate(t, f)
	w, err := g.Review(t.Context(), gateRepo, gateRun, false)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("acme/tool %d [7] reject Rejected by jflowers in gh-hud.", gateRun)
	if len(f.reviews) != 1 || f.reviews[0] != want || w.Actor != "mallory" || w.Tag != "v1.3.0" {
		t.Errorf("reviews %q (want %q), run %+v", f.reviews, want, w)
	}
	f.resp[fmt.Sprintf("repos/acme/tool/actions/runs/%d/pending_deployments", gateRun)] = `[]`
	if _, err := g.Review(t.Context(), gateRepo, gateRun, true); !errors.Is(err, ErrRefused) || len(f.reviews) != 1 {
		t.Errorf("not waiting: %v, reviews %q", err, f.reviews)
	}
}

func TestCutStore_DropsWeekOldCuts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "release-cuts.json")
	s, err := OpenCuts(path, gateNow)
	if err != nil {
		t.Fatal(err)
	}
	old := gateCut()
	old.At = gateNow.Add(-8 * 24 * time.Hour)
	if err := s.Add(old, old.At); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(gateCut(), gateNow); err != nil {
		t.Fatal(err)
	}
	if got := s.List(); len(got) != 1 || !got[0].At.Equal(gateCut().At) {
		t.Errorf("cuts = %+v, want only the recent one", got)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("temp file left: %v", err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if bad, err := OpenCuts(path, gateNow); err == nil || bad == nil || len(bad.List()) != 0 {
		t.Errorf("a bad file = %v, want an error and an empty store", err)
	}
}

// TestWatcher_ListsWhatWaits: repos.yaml's environments reach the repo,
// and a run the gate didn't approve is listed with why.
func TestWatcher_ListsWhatWaits(t *testing.T) {
	f := waitingRepo()
	f.resp["repos/acme/ship/contents/repos.yaml"] = `{"content": "` + b64("repos:\n  acme/tool:\n    kinds: [pypi]\n    workflow: tag-release.yml@v0.14.0\n    environments: [release]\n") + `"}`
	f.resp["repos/acme/tool/actions/runs?status=waiting&per_page=30"] = `{"workflow_runs": [` + runJSON("mallory", "mallory", "release v1.3.0") + `]}`
	w := New(Options{Manifest: "acme/ship", API: f, Now: func() time.Time { return gateNow }, Gate: newTestGate(t, f)})
	w.Read(t.Context())
	s := w.Snapshot()
	if len(s.Repos) != 1 {
		t.Fatalf("snapshot = %+v", s)
	}
	r := s.Repos[0]
	if len(r.Environments) != 1 || r.Environments[0] != "release" {
		t.Errorf("environments = %v", r.Environments)
	}
	if len(r.Waiting) != 1 || r.Waiting[0].Reason != "not cut by gh-hud" || r.Waiting[0].Actor != "mallory" || r.Waiting[0].Tag != "v1.3.0" {
		t.Errorf("waiting = %+v", r.Waiting)
	}
	if len(f.reviews) != 0 {
		t.Errorf("reviews = %q", f.reviews)
	}
}
