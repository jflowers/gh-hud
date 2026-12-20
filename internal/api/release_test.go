package api

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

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
		req := connect.NewRequest(&pb.CutReleaseRequest{Repo: "acme/tool", Tag: "v2.0.0", Head: "abc"})
		res, err := s.CutRelease(callAs(t.Context(), who), req)
		if who == hub.CallerOwner {
			if err != nil || res.Msg.GetRunUrl() != "https://x/runs/1" || fake.Called("CutRelease acme/tool v2.0.0 abc") != 1 {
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
	res, err := c.CutRelease(t.Context(), "acme/tool", "v2.0.0", "abc")
	if err != nil {
		t.Fatal(err)
	}
	if res.RunURL != "https://x/runs/1" || res.WorkflowURL != "https://x/wf" || !reflect.DeepEqual(res.Plan, samplePlan()) {
		t.Errorf("cut over the wire = %+v", res)
	}

	// An unvouched listener can plan (it only reads) but not cut.
	fake2 := &hubtest.Fake{Release: &releases.CutResult{Plan: samplePlan()}}
	c2, _ := serve(t, sockPath(t), fake2)
	if _, err := c2.ReleasePlan(t.Context(), "acme/tool", ""); err != nil {
		t.Errorf("plan over an unstamped listener: %v", err)
	}
	if _, err := c2.CutRelease(t.Context(), "acme/tool", "v2.0.0", "abc"); err == nil || !strings.Contains(err.Error(), "only the owner may cut a release") {
		t.Errorf("cut over an unstamped listener: %v", err)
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
