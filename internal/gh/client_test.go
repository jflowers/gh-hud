// Tests for the case actions' gh backends (#322/FR-007) over a canned
// runFn — the field that stands a CLI in a Client's place. NoopPush's
// Git Data API empty-commit push: the argv every step spells, the sha
// the push answers, and the branch-moved refusal — GitHub's
// non-fast-forward 422 wrapped as ErrBranchMoved, every other failure
// kept in gh's own spelling for the caller's classifiers (dispatch's
// FR-017) to sort. And the immediate tier's other backends, pinned the
// same way: the rerun_check scan's four primitives — the pull-head
// read with its two refusals, the failed-runs page (the branch filter
// riding a named branch, the page size riding the caller's limit), the
// per-run job match needing name and failure together, and the
// rerun-failed-jobs POST (the scan that walks them lives in
// internal/dispatch/case_rerun.go) — plus the RerunWorkflow and
// PostComment wire paths. REST's own seam is pinned the same way: a
// 429 whose body carries the secondary-limit message wraps as
// ErrSecondaryLimit — the release walk-back's one retryable class
// (release-planning FR-007) — while a bare 429 and every other
// failure passes through as gh spelled them.

package gh

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/nameguard"
)

// cannedCall is one scripted gh invocation: the argv a step is expected
// to spell, the stdout it answers, and the failure when it fails —
// shaped the way a real run shapes it ("gh <path>: …").
type cannedCall struct {
	argv   []string
	stdout string
	err    error
}

// cannedGh hands a Client its runFn: one scripted call per invocation,
// in order, each checked against the argv scripted for it, so the REST
// paths, the methods and the fields of every scripted sequence stay
// pinned exactly.
type cannedGh struct {
	t     *testing.T
	calls []cannedCall
	pos   int
}

func (c *cannedGh) run(ctx context.Context, args ...string) ([]byte, error) {
	if c.pos >= len(c.calls) {
		c.t.Fatalf("gh invoked with %v after the %d scripted calls: the client asked its CLI for more than the script", args, len(c.calls))
	}
	want := c.calls[c.pos]
	c.pos++
	if !slices.Equal(want.argv, args) {
		c.t.Errorf("call %d: argv = %v, want %v", c.pos-1, args, want.argv)
	}
	if want.err != nil {
		return nil, want.err
	}
	return []byte(want.stdout), nil
}

// The shas of the happy-path script, fixed so the argv each step spells
// pins to them exactly.
const (
	noopHeadSHA   = "1111111111111111111111111111111111111111"
	noopTreeSHA   = "2222222222222222222222222222222222222222"
	noopCommitSHA = "3333333333333333333333333333333333333333"
)

// noopPushScript is the happy path: the branch's head read, the head
// commit's tree read, the empty commit created — the parent's tree, the
// parent its only parent — and the ref moved to it with force false.
func noopPushScript() []cannedCall {
	return []cannedCall{
		{argv: []string{"api", "repos/acme/r/git/ref/heads/feat/one"},
			stdout: `{"object":{"sha":"` + noopHeadSHA + `"}}`},
		{argv: []string{"api", "repos/acme/r/git/commits/" + noopHeadSHA},
			stdout: `{"tree":{"sha":"` + noopTreeSHA + `"}}`},
		{argv: []string{"api", "-X", "POST", "repos/acme/r/git/commits",
			"-f", "message=gh-hud: bump CI",
			"-f", "parents[]=" + noopHeadSHA,
			"-f", "tree=" + noopTreeSHA},
			stdout: `{"sha":"` + noopCommitSHA + `"}`},
		{argv: []string{"api", "-X", "PATCH", "repos/acme/r/git/refs/heads/feat/one",
			"-f", "force=false", "-f", "sha=" + noopCommitSHA},
			stdout: `{}`},
	}
}

// patchedScript is the happy path with its final ref move made to fail
// with err — the branch-moved script, and any other refusal the move
// can meet.
func patchedScript(err error) []cannedCall {
	script := noopPushScript()
	return append(script[:3], cannedCall{
		argv: script[3].argv,
		err:  err,
	})
}

// TestNoopPush_MakesTheGitDataCallsAndAnswersTheSha pins the push's
// whole sequence — four gh invocations, each spelled exactly so, the
// fields riding as exec arguments after -f — with the commit sha the
// creation minted coming back as the answer.
func TestNoopPush_MakesTheGitDataCallsAndAnswersTheSha(t *testing.T) {
	canned := &cannedGh{t: t, calls: noopPushScript()}
	c := NewWithRunner(canned.run)
	sha, err := c.NoopPush(context.Background(), "acme/r", "feat/one", "gh-hud: bump CI")
	if err != nil {
		t.Fatalf("NoopPush = %v, want the scripted push to land", err)
	}
	if sha != noopCommitSHA || canned.pos != len(canned.calls) {
		t.Errorf("NoopPush = %q after %d of the scripted calls, want the created commit's sha (%q) after all %d",
			sha, canned.pos, noopCommitSHA, len(canned.calls))
	}
}

// TestNoopPush_BranchMovedIsItsOwnRefusal pins the compare-and-set: a
// ref move the branch refused mid-flight — GitHub's 422 "Update is not
// a fast forward", the branch having moved since its head was read —
// answers ErrBranchMoved, detected rather than retried in place. A
// different 422 stays exactly what it was: look-alike statuses never
// mint a refusal they didn't earn.
func TestNoopPush_BranchMovedIsItsOwnRefusal(t *testing.T) {
	moved := errors.New("gh repos/acme/r/git/refs/heads/feat/one: HTTP 422: Update is not a fast forward (https://api.github.com/repos/acme/r/git/refs/heads/feat/one)")
	canned := &cannedGh{t: t, calls: patchedScript(moved)}
	sha, err := NewWithRunner(canned.run).NoopPush(context.Background(), "acme/r", "feat/one", "gh-hud: bump CI")
	if !errors.Is(err, ErrBranchMoved) || sha != "" {
		t.Errorf("NoopPush on a moved branch = %q, %v, want the sha empty and the refusal ErrBranchMoved", sha, err)
	}

	protected := errors.New("gh repos/acme/r/git/refs/heads/feat/one: HTTP 422: Refusing to update the ref (protected)")
	refused, err := NewWithRunner((&cannedGh{t: t, calls: patchedScript(protected)}).run).
		NoopPush(context.Background(), "acme/r", "feat/one", "gh-hud: bump CI")
	if errors.Is(err, ErrBranchMoved) || refused != "" {
		t.Errorf("a protected branch's 422 = %v, want it kept as itself, not minted ErrBranchMoved", err)
	}
}

// failedCreateScript is the happy path with its commit creation made to
// fail with err — built on a fresh script each call, so no two callers
// share a backing array.
func failedCreateScript(err error) []cannedCall {
	script := noopPushScript()
	return append(script[:2:2], cannedCall{argv: script[2].argv, err: err})
}

// createdNoShaScript is the happy path with its commit creation
// answering a body no sha can be read from.
func createdNoShaScript() []cannedCall {
	script := noopPushScript()
	return append(script[:2:2], cannedCall{argv: script[2].argv, stdout: `{"sha":null}`})
}

// TestNoopPush_StepsCarryTheirFailuresUntouched pins each step's
// failure: wrapped with the step's own context, gh's spelling kept
// whole inside it — so a caller's status classifier reads the class it
// always read — and the empty-sha guards holding when GitHub answers
// nothing usable.
func TestNoopPush_StepsCarryTheirFailuresUntouched(t *testing.T) {
	script := noopPushScript()
	for _, tc := range []struct {
		name  string
		calls []cannedCall
		want  string
	}{
		{"the head read misses the branch",
			[]cannedCall{{argv: script[0].argv,
				err: errors.New("gh repos/acme/r/git/ref/heads/feat/one: HTTP 404: Not Found (https://api.github.com/repos/acme/r/git/ref/heads/feat/one)")}},
			"read acme/r:feat/one's head: gh repos/acme/r/git/ref/heads/feat/one: HTTP 404: Not Found"},
		{"the head read answers no sha",
			[]cannedCall{{argv: script[0].argv, stdout: `{"object":{}}`}},
			"read acme/r:feat/one's head: no sha came back"},
		{"the head commit read fails",
			[]cannedCall{script[0], {argv: script[1].argv,
				err: errors.New("gh repos/acme/r/git/commits/" + noopHeadSHA + ": HTTP 403: Forbidden")}},
			"read acme/r:feat/one's head commit: gh repos/acme/r/git/commits/" + noopHeadSHA + ": HTTP 403: Forbidden"},
		{"the commit creation fails",
			failedCreateScript(errors.New("gh repos/acme/r/git/commits: HTTP 403: Forbidden")),
			"create the empty commit on acme/r:feat/one: gh repos/acme/r/git/commits: HTTP 403: Forbidden"},
		{"the created commit answers no sha",
			createdNoShaScript(),
			"create the empty commit on acme/r:feat/one: no sha came back"},
	} {
		_, err := NewWithRunner((&cannedGh{t: t, calls: tc.calls}).run).
			NoopPush(context.Background(), "acme/r", "feat/one", "gh-hud: bump CI")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: NoopPush = %v, want the failure carrying %q", tc.name, err, tc.want)
		}
	}
}

// TestPRHeadBranch_ResolvesTheHeadRefAndCarriesItsRefusals pins the one
// read PRHeadBranch spells — the pull, straight by its number, the ref
// out of its head — and the two refusals the scan's scope can meet
// (case_rerun.go): the failed read wrapped with the pr it read, gh's
// own spelling whole inside, and the pull that answers no head branch
// at all.
func TestPRHeadBranch_ResolvesTheHeadRefAndCarriesItsRefusals(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pr      int64
		calls   []cannedCall
		want    string
		wantErr string
	}{
		{name: "the head ref resolves", pr: 2,
			calls: []cannedCall{
				{argv: []string{"api", "repos/acme/r/pulls/2"}, stdout: `{"head":{"ref":"feat/two"}}`},
			},
			want: "feat/two"},
		{name: "a failed read keeps gh's spelling inside the step's wrap", pr: 1,
			calls: []cannedCall{{argv: []string{"api", "repos/acme/r/pulls/1"},
				err: errors.New("gh pulls/1: HTTP 404: Not Found")}},
			wantErr: "read pr 1's head branch: gh pulls/1: HTTP 404: Not Found"},
		{name: "a pull answering no head branch refuses", pr: 1,
			calls: []cannedCall{{argv: []string{"api", "repos/acme/r/pulls/1"},
				stdout: `{"head":{}}`}},
			wantErr: "pr 1 carries no head branch"},
	} {
		canned := &cannedGh{t: t, calls: tc.calls}
		got, err := NewWithRunner(canned.run).PRHeadBranch(context.Background(), "acme/r", tc.pr)
		if tc.wantErr != "" {
			if err == nil || err.Error() != tc.wantErr {
				t.Errorf("%s: PRHeadBranch = %q, %v, want the error %q", tc.name, got, err, tc.wantErr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: PRHeadBranch = %v, want the scripted head ref", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("%s: branch = %q, want %q", tc.name, got, tc.want)
		}
		if canned.pos != len(canned.calls) {
			t.Errorf("%s: made %d of the scripted calls, want all %d", tc.name, canned.pos, len(canned.calls))
		}
	}
}

// TestFailedRunsByBranch_PinsThePageSizeAndTheBranchFilter pins the
// page's two declared halves on the wire (the scan's, case_rerun.go):
// the page size rides the caller's limit, and the branch filter rides
// the branch — query-escaped onto the page when one is named, absent
// when the no-PR fallback asks for the repo's failures unfiltered. The
// ids answer in the body's order.
func TestFailedRunsByBranch_PinsThePageSizeAndTheBranchFilter(t *testing.T) {
	for _, tc := range []struct {
		name   string
		branch string
		limit  int
		calls  []cannedCall
		want   []int64
	}{
		{name: "a named branch's page: the filter riding, escaped", branch: "feat/one", limit: 7,
			calls: []cannedCall{
				{argv: []string{"api", "repos/acme/r/actions/runs?status=failure&per_page=7&branch=feat%2Fone"},
					stdout: `{"workflow_runs":[{"id":101},{"id":102}]}`},
			},
			want: []int64{101, 102}},
		{name: "the fallback's page: unfiltered, the limit still riding", branch: "", limit: 20,
			calls: []cannedCall{
				{argv: []string{"api", "repos/acme/r/actions/runs?status=failure&per_page=20"},
					stdout: `{"workflow_runs":[{"id":8}]}`},
			},
			want: []int64{8}},
	} {
		canned := &cannedGh{t: t, calls: tc.calls}
		got, err := NewWithRunner(canned.run).FailedRunsByBranch(context.Background(), "acme/r", tc.branch, tc.limit)
		if err != nil {
			t.Fatalf("%s: FailedRunsByBranch = %v, want the scripted page", tc.name, err)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: runs = %v, want %v", tc.name, got, tc.want)
		}
		if canned.pos != len(canned.calls) {
			t.Errorf("%s: made %d of the scripted calls, want all %d", tc.name, canned.pos, len(canned.calls))
		}
	}
}

// TestRunHasFailedJob_MatchesTheNameAndTheFailureTogether pins the one
// match the scan tests each run with (case_rerun.go): an answer needs
// both halves — the name asked for, and the failure conclusion — so a
// same-named job that passed, and a like-fired failure of another job,
// both leave the run not-matching, and a run with no jobs at all is
// no match either.
func TestRunHasFailedJob_MatchesTheNameAndTheFailureTogether(t *testing.T) {
	for _, tc := range []struct {
		name  string
		runID int64
		calls []cannedCall
		want  bool
	}{
		{name: "the named job failed", runID: 102,
			calls: []cannedCall{
				{argv: []string{"api", "repos/acme/r/actions/runs/102/jobs"},
					stdout: `{"jobs":[{"name":"OSV","conclusion":"failure"},{"name":"lint","conclusion":"failure"}]}`},
			},
			want: true},
		{name: "a same-named job that passed is no match", runID: 101,
			calls: []cannedCall{
				{argv: []string{"api", "repos/acme/r/actions/runs/101/jobs"},
					stdout: `{"jobs":[{"name":"build","conclusion":"failure"},{"name":"OSV","conclusion":"success"}]}`},
			},
			want: false},
		{name: "a run with no jobs at all", runID: 103,
			calls: []cannedCall{
				{argv: []string{"api", "repos/acme/r/actions/runs/103/jobs"},
					stdout: `{"jobs":[]}`},
			},
			want: false},
	} {
		canned := &cannedGh{t: t, calls: tc.calls}
		got, err := NewWithRunner(canned.run).RunHasFailedJob(context.Background(), "acme/r", tc.runID, "OSV")
		if err != nil {
			t.Fatalf("%s: RunHasFailedJob = %v, want the scripted jobs read", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("%s: RunHasFailedJob = %v, want %v", tc.name, got, tc.want)
		}
		if canned.pos != len(canned.calls) {
			t.Errorf("%s: made %d of the scripted calls, want all %d", tc.name, canned.pos, len(canned.calls))
		}
	}
}

// TestRerunFailedJobs_PostsTheFailedJobsRerun pins the wire path of the
// rerun_check scan's one side effect: one POST to the run's
// rerun-failed-jobs endpoint — the run named in the path, no fields, no
// body — pinned the way the workflow rerun pins its own.
func TestRerunFailedJobs_PostsTheFailedJobsRerun(t *testing.T) {
	canned := &cannedGh{t: t, calls: []cannedCall{
		{argv: []string{"api", "-X", "POST", "repos/acme/r/actions/runs/102/rerun-failed-jobs"}, stdout: `{}`},
	}}
	if err := NewWithRunner(canned.run).RerunFailedJobs(context.Background(), "acme/r", 102); err != nil {
		t.Fatalf("RerunFailedJobs = %v, want the scripted re-run to land", err)
	}
	if canned.pos != len(canned.calls) {
		t.Errorf("RerunFailedJobs made %d of the scripted calls, want the one POST alone (1)", canned.pos)
	}
}

// TestRerunWorkflow_PostsTheRunsRerun pins the wire path of the case
// actions' rerun_workflow (#322): one POST to the run's rerun endpoint —
// the run named in the path, no fields, no body — the argv pinned the
// way the push pins its own calls.
func TestRerunWorkflow_PostsTheRunsRerun(t *testing.T) {
	canned := &cannedGh{t: t, calls: []cannedCall{
		{argv: []string{"api", "-X", "POST", "repos/acme/r/actions/runs/123456789/rerun"}, stdout: `{}`},
	}}
	if err := NewWithRunner(canned.run).RerunWorkflow(context.Background(), "acme/r", 123456789); err != nil {
		t.Fatalf("RerunWorkflow = %v, want the scripted rerun to land", err)
	}
	if canned.pos != len(canned.calls) {
		t.Errorf("RerunWorkflow made %d of the scripted calls, want the one POST alone (1)", canned.pos)
	}
}

// TestPostComment_PostsTheBodyAsAnExecArgument pins the comment's wire
// path (#322, FR-002): one POST to the PR's comments endpoint with the
// body riding as a single exec argument after -f. The body carries
// spaces, a semicolon and an em dash and still lands whole inside one
// argv element — it never meets a shell to hand them to — the pin the
// case actions lean on for every comment they post.
func TestPostComment_PostsTheBodyAsAnExecArgument(t *testing.T) {
	comment := "/ok-to-test — re-run requested; thanks"
	canned := &cannedGh{t: t, calls: []cannedCall{
		{argv: []string{"api", "-X", "POST", "repos/acme/r/issues/7/comments", "-f", "body=" + comment},
			stdout: `{}`},
	}}
	if err := NewWithRunner(canned.run).PostComment(context.Background(), "acme/r", 7, comment); err != nil {
		t.Fatalf("PostComment = %v, want the scripted comment to land", err)
	}
	if canned.pos != len(canned.calls) {
		t.Errorf("PostComment made %d of the scripted calls, want the one POST alone (1)", canned.pos)
	}
}

// TestPostFields_RefusesTheToolsNameInGuardedOrgs: a POST into a repo of
// nameguard.Orgs whose fields name the tool never reaches gh; elsewhere
// it goes through.
func TestPostFields_RefusesTheToolsNameInGuardedOrgs(t *testing.T) {
	canned := &cannedGh{t: t}
	err := NewWithRunner(canned.run).PostComment(context.Background(), "unbound-force/website", 7, "posted by gh-hud")
	if !errors.Is(err, nameguard.ErrNamed) {
		t.Fatalf("PostComment = %v, want nameguard.ErrNamed", err)
	}
	if canned.pos != 0 {
		t.Errorf("gh ran %d times, want none", canned.pos)
	}
	ok := &cannedGh{t: t, calls: []cannedCall{
		{argv: []string{"api", "-X", "POST", "repos/jflowers/gh-hud/issues/7/comments", "-f", "body=posted by gh-hud"}, stdout: `{}`},
	}}
	if err := NewWithRunner(ok.run).PostComment(context.Background(), "jflowers/gh-hud", 7, "posted by gh-hud"); err != nil {
		t.Fatalf("PostComment in the tool's own repo = %v", err)
	}
}

func TestPathRepo(t *testing.T) {
	for path, want := range map[string]string{
		"repos/acme/r/issues/7/comments": "acme/r",
		"/repos/acme/r":                  "acme/r",
		"graphql":                        "",
		"repos/acme":                     "",
	} {
		got, ok := pathRepo(path)
		if got != want || ok != (want != "") {
			t.Errorf("pathRepo(%q) = %q, %v", path, got, ok)
		}
	}
}

// TestForceRefAndDelete pins the release branch's two wire calls (a cut
// of an older commit than HEAD): the PATCH sends force as a boolean (-F)
// and the sha as a string (-f), and DELETE carries nothing but the path.
func TestForceRefAndDelete(t *testing.T) {
	canned := &cannedGh{t: t, calls: []cannedCall{
		{argv: []string{"api", "-X", "PATCH", "repos/acme/r/git/refs/heads/ship/release/v1.2.0", "-f", "sha=0123456789", "-F", "force=true"}},
		{argv: []string{"api", "-X", "DELETE", "repos/acme/r/git/refs/heads/ship/release/v1.2.0"}, err: errors.New("HTTP 422")},
	}}
	c := NewWithRunner(canned.run)
	if err := c.ForceRef(context.Background(), "acme/r", "ship/release/v1.2.0", "0123456789"); err != nil {
		t.Errorf("ForceRef = %v", err)
	}
	if err := c.Delete(context.Background(), "repos/acme/r/git/refs/heads/ship/release/v1.2.0"); err == nil || err.Error() != "HTTP 422" {
		t.Errorf("Delete = %v, want gh's error as it came", err)
	}
	if canned.pos != 2 {
		t.Errorf("%d calls, want 2", canned.pos)
	}
}

// TestReviewDeployments pins the review's wire call (#829): environment
// IDs as integers (-F), state and comment as strings (-f); a comment
// naming the tool in a guarded org never reaches gh.
func TestReviewDeployments(t *testing.T) {
	canned := &cannedGh{t: t, calls: []cannedCall{
		{argv: []string{"api", "-X", "POST", "repos/acme/r/actions/runs/42/pending_deployments",
			"-F", "environment_ids[]=7", "-F", "environment_ids[]=9", "-f", "state=approved", "-f", "comment=ok v1.2.0"}, stdout: `[]`},
		{argv: []string{"api", "-X", "POST", "repos/acme/r/actions/runs/43/pending_deployments",
			"-F", "environment_ids[]=7", "-f", "state=rejected", "-f", "comment=no"}, stdout: `[]`},
	}}
	c := NewWithRunner(canned.run)
	if err := c.ReviewDeployments(context.Background(), "acme/r", 42, []int64{7, 9}, true, "ok v1.2.0"); err != nil {
		t.Fatalf("approve = %v", err)
	}
	if err := c.ReviewDeployments(context.Background(), "acme/r", 43, []int64{7}, false, "no"); err != nil {
		t.Fatalf("reject = %v", err)
	}
	if canned.pos != 2 {
		t.Errorf("gh ran %d times, want 2", canned.pos)
	}
	guarded := &cannedGh{t: t}
	err := NewWithRunner(guarded.run).ReviewDeployments(context.Background(), "zero-dot-force/snake-eyes", 1, []int64{7}, true, "approved by gh-hud")
	if !errors.Is(err, nameguard.ErrNamed) || guarded.pos != 0 {
		t.Errorf("guarded = %v after %d gh runs, want nameguard.ErrNamed and none", err, guarded.pos)
	}
	if err := NewWithRunner(guarded.run).ReviewDeployments(context.Background(), "acme/r", 1, nil, true, "x"); err == nil || guarded.pos != 0 {
		t.Errorf("no environments = %v, want an error before gh runs", err)
	}
}

// TestREST_SecondaryLimitWrapped pins the release walk-back's one
// retryable failure class (release-planning FR-007): a 429 whose body
// carries GitHub's secondary-limit message answers wrapped — the path
// naming the call, the sentinel riding for errors.Is, gh's spelling
// whole inside — whatever casing the body came in, the match being
// case-insensitive over the error text.
func TestREST_SecondaryLimitWrapped(t *testing.T) {
	for _, tc := range []struct {
		name string
		gerr error
	}{
		{"gh's own spelling", errors.New("gh: You have exceeded a secondary rate limit and need to wait (HTTP 429)")},
		{"a casing not ours to rely on", errors.New("gh: You have exceeded a Secondary Rate Limit and need to wait (HTTP 429)")},
	} {
		canned := &cannedGh{t: t, calls: []cannedCall{
			{argv: []string{"api", "repos/acme/r/releases?per_page=1"}, err: tc.gerr},
		}}
		err := NewWithRunner(canned.run).REST(context.Background(), "repos/acme/r/releases?per_page=1", nil)
		if !errors.Is(err, ErrSecondaryLimit) {
			t.Errorf("%s: REST = %v, want the secondary limit wrapped as ErrSecondaryLimit", tc.name, err)
		}
		want := "repos/acme/r/releases?per_page=1: secondary rate limit: " + tc.gerr.Error()
		if err == nil || err.Error() != want {
			t.Errorf("%s: REST = %v, want the message naming the limit: %q", tc.name, err, want)
		}
		if canned.pos != len(canned.calls) {
			t.Errorf("%s: made %d of the scripted calls, want all %d", tc.name, canned.pos, len(canned.calls))
		}
	}
}

// TestREST_BareRateLimitNotWrapped pins the detection's other half: a
// bare 429 — GitHub's primary limit, carrying no secondary-limit
// body — and a plain 404 both pass through exactly as gh spelled
// them, un-minted: a primary limit must never masquerade as the
// retryable class the walk-back waits out.
func TestREST_BareRateLimitNotWrapped(t *testing.T) {
	for _, tc := range []struct {
		name string
		gerr error
	}{
		{"a bare 429, no secondary-limit body", errors.New("gh repos/acme/r/releases: HTTP 429: Too Many Requests (https://api.github.com/repos/acme/r/releases)")},
		{"a plain 404", errors.New("gh repos/acme/r/releases: HTTP 404: Not Found (https://api.github.com/repos/acme/r/releases)")},
	} {
		canned := &cannedGh{t: t, calls: []cannedCall{
			{argv: []string{"api", "repos/acme/r/releases?per_page=1"}, err: tc.gerr},
		}}
		err := NewWithRunner(canned.run).REST(context.Background(), "repos/acme/r/releases?per_page=1", nil)
		if errors.Is(err, ErrSecondaryLimit) {
			t.Errorf("%s: REST = %v, want it kept as itself, not minted ErrSecondaryLimit", tc.name, err)
		}
		if err == nil || err.Error() != tc.gerr.Error() {
			t.Errorf("%s: REST = %v, want gh's error exactly as it came: %v", tc.name, err, tc.gerr)
		}
	}
}

// TestUser_FailureIsRetried pins that a failed login lookup isn't
// cached, whichever way it fails: the caller gets that error, and the
// next call asks gh again and gets the login.
func TestUser_FailureIsRetried(t *testing.T) {
	down := errors.New("gh user: error connecting to api.github.com")
	for _, tc := range []struct {
		name    string
		first   cannedCall
		wantErr string
	}{
		{"gh fails", cannedCall{err: down}, down.Error()},
		{"unreadable answer", cannedCall{stdout: `{`}, "parse gh api user: unexpected end of JSON input"},
		{"no login", cannedCall{stdout: `{}`}, "gh api user: empty login (not authenticated?)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.first.argv = []string{"api", "user"}
			canned := &cannedGh{t: t, calls: []cannedCall{
				tc.first,
				{argv: []string{"api", "user"}, stdout: `{"login":"octocat"}`},
			}}
			c := NewWithRunner(canned.run)
			if got, err := c.User(context.Background()); got != "" || err == nil || err.Error() != tc.wantErr {
				t.Errorf("first User = %q, %v, want no login and %q", got, err, tc.wantErr)
			}
			if canned.pos != 1 {
				t.Errorf("first User made %d gh calls, want 1: the retry is the next call's", canned.pos)
			}
			if got, err := c.User(context.Background()); got != "octocat" || err != nil {
				t.Errorf("second User = %q, %v, want octocat", got, err)
			}
		})
	}
}

// TestUser_LoginIsCached pins that gh is asked for the login once: the
// script holds a single call, and a second one fails the test.
func TestUser_LoginIsCached(t *testing.T) {
	canned := &cannedGh{t: t, calls: []cannedCall{
		{argv: []string{"api", "user"}, stdout: `{"login":"octocat"}`},
	}}
	c := NewWithRunner(canned.run)
	for i := range 3 {
		if got, err := c.User(context.Background()); got != "octocat" || err != nil {
			t.Errorf("User call %d = %q, %v, want octocat", i+1, got, err)
		}
	}
}
