package api

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	pb "github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
	"github.com/jflowers/gh-hud/internal/releases"
)

func samplePlan() *releases.Plan {
	return &releases.Plan{Repo: "acme/tool", Branch: "main", Head: "abc", Latest: "v1.2.3", Tag: "v2.0.0", Suggested: "v2.0.0",
		Workflow: "release.yml", Ahead: 2,
		Commits: []releases.Commit{{SHA: "a2", Subject: "feat!: x", Type: "feat", Breaking: true}, {SHA: "a1", Subject: "chore: y", Type: "chore"}},
		Checks:  []releases.Check{{Name: "tag", OK: true, Detail: "v2.0.0 after v1.2.3"}, {Name: "ci", Detail: "failed"}}}
}

// TestCutRelease_RunsOnlyAsTheVouchedOwner: like the case actions, only a
// caller the listener vouched for as the owner cuts a release.
func TestCutRelease_RunsOnlyAsTheVouchedOwner(t *testing.T) {
	for _, who := range []string{hub.CallerOwner, hub.CallerAgent, ""} {
		fake := &hubtest.Fake{Release: &releases.CutResult{Plan: samplePlan(), RunURL: "https://x/runs/1"}}
		s := &Server{b: fake}
		req := connect.NewRequest(&pb.CutReleaseRequest{Repo: "acme/tool", Tag: "v2.0.0", Head: "abc", Sha: "def"})
		res, err := s.CutRelease(callAs(t.Context(), who), req)
		if who == hub.CallerOwner {
			if err != nil || res.Msg.GetRunUrl() != "https://x/runs/1" || fake.Called("CutRelease acme/tool v2.0.0 abc def") != 1 {
				t.Errorf("owner: %v, %v, calls %q", res, err, fake.Calls)
			}
			continue
		}
		if connect.CodeOf(err) != connect.CodePermissionDenied || fake.Called("CutRelease") != 0 {
			t.Errorf("caller %q: %v, calls %q; want denied before the hub", who, err, fake.Calls)
		}
	}
}

func TestCutRelease_OverTheSocket(t *testing.T) {
	fake := &hubtest.Fake{Release: &releases.CutResult{Plan: samplePlan(), RunURL: "https://x/runs/1", WorkflowURL: "https://x/wf"}}
	c, _ := serve(t, sockPath(t), fake, WithOwnerCaller())
	p, err := c.ReleasePlan(t.Context(), "acme/tool", "v2.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p, samplePlan()) || p.Ready() {
		t.Errorf("plan over the wire = %+v", p)
	}
	res, err := c.CutRelease(t.Context(), "acme/tool", "v2.0.0", "abc", "def")
	if err != nil {
		t.Fatal(err)
	}
	if res.RunURL != "https://x/runs/1" || res.WorkflowURL != "https://x/wf" || !reflect.DeepEqual(res.Plan, samplePlan()) {
		t.Errorf("cut over the wire = %+v", res)
	}

	// Why the run couldn't be looked up crosses too.
	fake.Release = &releases.CutResult{Plan: samplePlan(), WorkflowURL: "https://x/wf", RunErr: "HTTP 502"}
	if res, err = c.CutRelease(t.Context(), "acme/tool", "v2.0.0", "abc", "def"); err != nil || res.RunErr != "HTTP 502" || res.RunURL != "" {
		t.Errorf("cut with an unread run over the wire = %+v, %v", res, err)
	}

	// An unvouched listener can plan (it only reads) but not cut.
	fake2 := &hubtest.Fake{Release: &releases.CutResult{Plan: samplePlan()}}
	c2, _ := serve(t, sockPath(t), fake2)
	if _, err := c2.ReleasePlan(t.Context(), "acme/tool", ""); err != nil {
		t.Errorf("plan over an unstamped listener: %v", err)
	}
	if _, err := c2.CutRelease(t.Context(), "acme/tool", "v2.0.0", "abc", "def"); err == nil || !strings.Contains(err.Error(), "only the owner may cut a release") {
		t.Errorf("cut over an unstamped listener: %v", err)
	}
}

// TestCutRelease_NoAnswer: only the hub refusing is "not released". A
// hub error, a lost hub or a timeout come back as ErrNoAnswer: the hub
// keeps a cut going, so it may be running (#587).
func TestCutRelease_NoAnswer(t *testing.T) {
	fake := &hubtest.Fake{Err: fmt.Errorf("%w: ci failed", releases.ErrRefused)}
	c, stop := serve(t, sockPath(t), fake, WithOwnerCaller())
	if _, err := c.CutRelease(t.Context(), "acme/tool", "v2.0.0", "abc", "def"); err == nil || errors.Is(err, ErrNoAnswer) || !strings.Contains(err.Error(), "ci failed") {
		t.Errorf("refused: %v; want the hub's no", err)
	}
	fake.Err = errors.New("HTTP 502")
	if _, err := c.CutRelease(t.Context(), "acme/tool", "v2.0.0", "abc", "def"); !errors.Is(err, ErrNoAnswer) || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("hub failed midway: %v; want no answer", err)
	}
	stop()
	if _, err := c.CutRelease(t.Context(), "acme/tool", "v2.0.0", "abc", "def"); !errors.Is(err, ErrNoAnswer) {
		t.Errorf("hub gone: %v; want no answer", err)
	}

	// An unvouched caller is refused: an answer.
	c2, _ := serve(t, sockPath(t), &hubtest.Fake{})
	if _, err := c2.CutRelease(t.Context(), "acme/tool", "v2.0.0", "abc", "def"); err == nil || errors.Is(err, ErrNoAnswer) {
		t.Errorf("unvouched: %v; want the hub's no", err)
	}

	for code, said := range map[connect.Code]bool{
		connect.CodeFailedPrecondition: true, connect.CodePermissionDenied: true, connect.CodeInvalidArgument: true,
		connect.CodeNotFound: true, connect.CodeAlreadyExists: true, connect.CodeUnauthenticated: true, connect.CodeUnimplemented: true,
		connect.CodeDeadlineExceeded: false, connect.CodeUnavailable: false, connect.CodeCanceled: false,
		connect.CodeUnknown: false, connect.CodeInternal: false, connect.CodeAborted: false,
	} {
		if got := hubSaidNo(connect.NewError(code, errors.New("x"))); got != said {
			t.Errorf("%v: said no = %v, want %v", code, got, said)
		}
	}
	if hubSaidNo(errors.New("dial: connection refused")) {
		t.Error("a non-connect error isn't the hub saying no")
	}
}

func TestReleaseErrorsMapToCodes(t *testing.T) {
	for _, c := range []struct {
		err  error
		code connect.Code
	}{
		{hub.ErrNoReleases, connect.CodeFailedPrecondition},
		{fmt.Errorf("%w: ci failed", releases.ErrRefused), connect.CodeFailedPrecondition},
		{hub.ErrAgentRelease, connect.CodePermissionDenied},
		{errors.New("HTTP 502"), connect.CodeUnknown},
	} {
		if got := connect.CodeOf(toConnect(c.err)); got != c.code {
			t.Errorf("%v: %v, want %v", c.err, got, c.code)
		}
	}
}

// SnoozeRelease goes over the wire both ways, and a case action that would
// cut a release is refused as a failed precondition.
func TestSnoozeRelease_OverTheSocket(t *testing.T) {
	fake := &hubtest.Fake{}
	c, _ := serve(t, sockPath(t), fake, WithOwnerCaller())
	sn, err := c.SnoozeRelease(t.Context(), "acme/tool", 7)
	if err != nil || sn.Repo != "acme/tool" || fake.Called("SnoozeRelease acme/tool 7") != 1 {
		t.Errorf("snooze = %+v, %v, calls %q", sn, err, fake.Calls)
	}
	if code, ok := caseActionCode(fmt.Errorf("x: %w", dispatch.ErrReleaseAction)); !ok || code != connect.CodeFailedPrecondition {
		t.Errorf("ErrReleaseAction → %v, %v", code, ok)
	}
}

func TestCaseAction_ReleaseRoundTrips(t *testing.T) {
	a := dispatch.CaseAction{Kind: dispatch.CaseActionRelease, Label: "Cut Release v1.3.0…", Repo: "acme/tool", Tag: "v1.3.0"}
	if got := caseActionFromPB(caseActionToPB(a)); !reflect.DeepEqual(got, a) {
		t.Errorf("round trip = %+v", got)
	}
}

// WrapUpRelease runs only as the vouched owner (#558), and a partial
// failure comes back as a note with the epic's ref.
func TestWrapUpRelease_RunsOnlyAsTheVouchedOwner(t *testing.T) {
	for _, who := range []string{hub.CallerOwner, hub.CallerAgent, ""} {
		fake := &hubtest.Fake{}
		s := &Server{b: fake}
		res, err := s.WrapUpRelease(callAs(t.Context(), who), connect.NewRequest(&pb.WrapUpReleaseRequest{CaseId: "release_due|acme/tool|v1.2.0"}))
		if who == hub.CallerOwner {
			if err != nil || res.Msg.GetEpic() != "acme/tool#202" || res.Msg.GetNote() != "" || fake.Called("WrapUpRelease release_due|acme/tool|v1.2.0") != 1 {
				t.Errorf("owner: %v, %v, calls %q", res, err, fake.Calls)
			}
			continue
		}
		if connect.CodeOf(err) != connect.CodePermissionDenied || fake.Called("WrapUpRelease") != 0 {
			t.Errorf("caller %q: %v, calls %q; want denied before the hub", who, err, fake.Calls)
		}
	}

	fake := &hubtest.Fake{Err: fmt.Errorf("%w: nothing to wrap up", dispatch.ErrWrapUp)}
	c, _ := serve(t, sockPath(t), fake, WithOwnerCaller())
	if _, err := c.WrapUpRelease(t.Context(), "release_due|acme/tool|v1.2.0"); err == nil || !strings.Contains(err.Error(), "nothing to wrap up") {
		t.Errorf("refused: %v", err)
	}
	if got := connect.CodeOf(toConnect(dispatch.ErrWrapUp)); got != connect.CodeFailedPrecondition {
		t.Errorf("ErrWrapUp = %v", got)
	}
}

func TestWrapUpRelease_OverTheSocket(t *testing.T) {
	fake := &hubtest.Fake{}
	c, _ := serve(t, sockPath(t), fake, WithOwnerCaller())
	ref, err := c.WrapUpRelease(t.Context(), "release_due|acme/tool|v1.2.0")
	if err != nil || ref != "acme/tool#202" {
		t.Errorf("= %s, %v", ref, err)
	}
}

func TestCaseAction_WrapUpRoundTrips(t *testing.T) {
	a := dispatch.CaseAction{Kind: dispatch.CaseActionWrapUp, Label: "Wrap Up First…", Repo: "acme/tool", Tag: "v1.3.0", PRNumbers: []int64{12, 15}}
	if got := caseActionFromPB(caseActionToPB(a)); !reflect.DeepEqual(got, a) {
		t.Errorf("round trip = %+v", got)
	}
}

// partialWrapUp opens the epic but couldn't link everything.
type partialWrapUp struct{ *hubtest.Fake }

func (partialWrapUp) WrapUpRelease(context.Context, string) (string, error) {
	return "acme/tool#202", errors.New("adding #12 as a sub-issue failed (add it by hand)")
}

// A partial wrap-up comes back with the epic's ref and the note as an
// error, so the caller says both.
func TestWrapUpRelease_NoteOverTheSocket(t *testing.T) {
	c, _ := serve(t, sockPath(t), partialWrapUp{&hubtest.Fake{}}, WithOwnerCaller())
	ref, err := c.WrapUpRelease(t.Context(), "release_due|acme/tool|v1.2.0")
	if ref != "acme/tool#202" || err == nil || !strings.Contains(err.Error(), "add it by hand") {
		t.Errorf("= %s, %v", ref, err)
	}
}

// TestReviewReleaseRun_OnlyAsTheVouchedOwner: approving or rejecting a
// release run's review is the owner's alone (#829): the agent token and
// an unvouched caller are refused before the hub.
func TestReviewReleaseRun_OnlyAsTheVouchedOwner(t *testing.T) {
	for _, who := range []string{hub.CallerOwner, hub.CallerAgent, ""} {
		fake := &hubtest.Fake{}
		s := &Server{b: fake}
		ctx := callAs(t.Context(), who)
		a, aerr := s.ApproveReleaseRun(ctx, connect.NewRequest(&pb.ApproveReleaseRunRequest{Repo: "acme/tool", RunId: 42}))
		r, rerr := s.RejectReleaseRun(ctx, connect.NewRequest(&pb.RejectReleaseRunRequest{Repo: "acme/tool", RunId: 43}))
		if who == hub.CallerOwner {
			if aerr != nil || rerr != nil || a.Msg.GetRun().GetRunId() != 42 || r.Msg.GetRun().GetRunId() != 43 ||
				fake.Called("ReviewRelease acme/tool 42 true") != 1 || fake.Called("ReviewRelease acme/tool 43 false") != 1 {
				t.Errorf("owner: %v, %v; calls %q", aerr, rerr, fake.Calls)
			}
			continue
		}
		if connect.CodeOf(aerr) != connect.CodePermissionDenied || connect.CodeOf(rerr) != connect.CodePermissionDenied || fake.Called("ReviewRelease") != 0 {
			t.Errorf("caller %q: %v, %v, calls %q; want denied before the hub", who, aerr, rerr, fake.Calls)
		}
	}
}

func TestReviewReleaseRun_OverTheSocket(t *testing.T) {
	fake := &hubtest.Fake{}
	c, _ := serve(t, sockPath(t), fake, WithOwnerCaller())
	w, err := c.ReviewRelease(t.Context(), "acme/tool", 42, true)
	if err != nil {
		t.Fatal(err)
	}
	want := releases.Waiting{Repo: "acme/tool", RunID: 42, Tag: "v1.2.4", URL: "https://github.com/acme/tool/actions/runs/42",
		Environments: []releases.PendingEnv{{ID: 7, Name: "release", CanApprove: true}}}
	if !reflect.DeepEqual(w, want) {
		t.Errorf("run over the wire = %+v, want %+v", w, want)
	}
	fake.Err = fmt.Errorf("%w: waits on no review", releases.ErrRefused)
	if _, err := c.ReviewRelease(t.Context(), "acme/tool", 42, false); err == nil || !strings.Contains(err.Error(), "waits on no review") {
		t.Errorf("refused: %v", err)
	}
	c2, _ := serve(t, sockPath(t), &hubtest.Fake{})
	if _, err := c2.ReviewRelease(t.Context(), "acme/tool", 42, true); err == nil || !strings.Contains(err.Error(), "only the owner may approve or reject a release") {
		t.Errorf("unvouched: %v", err)
	}
}

// TestWaitingRoundTrips: a run waiting on a review survives the wire.
func TestWaitingRoundTrips(t *testing.T) {
	w := releases.Waiting{Repo: "acme/tool", RunID: 51654104401, Attempt: 2, Workflow: "release.yml", Title: "release v0.2.1",
		Tag: "v0.2.1", Head: "5c2bad0", Actor: "jflowers", TriggeredBy: "mallory", URL: "https://x/runs/1",
		CreatedAt: time.Date(2026, 12, 24, 19, 36, 20, 0, time.UTC), Reason: "re-run by mallory, not jflowers",
		Environments: []releases.PendingEnv{{ID: 7, Name: "release", CanApprove: true}}}
	snap := releases.Snapshot{Repos: []releases.Repo{{Repo: "acme/tool", Ahead: -1, Environments: []string{"release"}, Waiting: []releases.Waiting{w}}}}
	got := releasesFromPB(releasesToPB(snap))
	if !reflect.DeepEqual(got.Repos[0].Waiting, snap.Repos[0].Waiting) || !reflect.DeepEqual(got.Repos[0].Environments, []string{"release"}) {
		t.Errorf("round trip = %+v", got.Repos[0])
	}
}
