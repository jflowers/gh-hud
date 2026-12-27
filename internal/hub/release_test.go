package hub

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/releases"
)

// fakeGitHub answers REST paths from JSON bodies and records POSTs; a
// POST waits on block when it's set.
type fakeGitHub struct {
	mu    sync.Mutex
	resp  map[string]string
	posts []string
	block chan struct{}
	// posting is closed when the first POST arrives.
	posting chan struct{}
}

func (f *fakeGitHub) REST(_ context.Context, path string, out any) error {
	f.mu.Lock()
	body, ok := f.resp[path]
	f.mu.Unlock()
	if !ok {
		return errors.New("gh " + path + ": Not Found (HTTP 404)")
	}
	return json.Unmarshal([]byte(body), out)
}

func (f *fakeGitHub) PostFields(_ context.Context, path string, _ map[string]string, _ any) error {
	f.mu.Lock()
	f.posts = append(f.posts, path)
	first := len(f.posts) == 1
	f.mu.Unlock()
	if first && f.posting != nil {
		close(f.posting)
	}
	if f.block != nil {
		<-f.block
	}
	return nil
}

// ForceRef and Delete are a release branch's calls, for a cut of an older
// commit than HEAD (internal/releases pins them); these cuts are of HEAD.
func (f *fakeGitHub) ForceRef(context.Context, string, string, string) error {
	return errors.New("no release branch here")
}

func (f *fakeGitHub) Delete(context.Context, string) error {
	return errors.New("no release branch here")
}

const relHead = "1111111aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func releasableGitHub() *fakeGitHub {
	wf := base64.StdEncoding.EncodeToString([]byte("on:\n  workflow_dispatch:\n    inputs:\n      tag: {}\njobs:\n  r: { uses: jflowers/ship/.github/workflows/go-release.yml@x }\n"))
	return &fakeGitHub{resp: map[string]string{
		"repos/acme/tool":                                                                       `{"default_branch": "main"}`,
		"repos/acme/tool/commits/main":                                                          `{"sha": "` + relHead + `"}`,
		"repos/acme/tool/git/matching-refs/tags/v":                                              `[{"ref": "refs/tags/v1.2.3"}]`,
		"repos/acme/tool/compare/v1.2.3..." + relHead:                                           `{"ahead_by": 1, "commits": [{"sha": "a1", "commit": {"message": "fix: x"}}]}`,
		"repos/acme/tool/commits/" + relHead + "/check-runs?per_page=100":                       `{"check_runs": [{"name": "test", "status": "completed", "conclusion": "success"}]}`,
		"repos/acme/tool/contents/.github/workflows":                                            `[{"name": "release.yml", "type": "file"}]`,
		"repos/acme/tool/contents/.github/workflows/release.yml":                                `{"content": "` + wf + `"}`,
		"repos/acme/tool/actions/workflows/release.yml/runs?per_page=10":                        `{"workflow_runs": []}`,
		"repos/acme/tool/actions/workflows/release.yml/runs?event=workflow_dispatch&per_page=5": `{"workflow_runs": [{"head_sha": "` + relHead + `", "html_url": "https://x/runs/7", "created_at": "2099-01-01T00:00:00Z"}]}`,
	}}
}

func releaseHub(gh *fakeGitHub) (*Hub, *fakeReleases) {
	rel := &fakeReleases{snap: releases.Snapshot{Repos: []releases.Repo{{Repo: "acme/tool"}}}}
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch, Releases: rel, ReleaseAPI: gh,
		Logf: func(string, ...any) {}})
	return h, rel
}

func TestCutRelease_Dispatches(t *testing.T) {
	gh := releasableGitHub()
	h, rel := releaseHub(gh)
	ctx := WithCaller(t.Context(), CallerOwner)
	p, err := h.ReleasePlan(ctx, "acme/tool", "")
	if err != nil || p.Tag != "v1.2.4" || !p.Ready() {
		t.Fatalf("plan = %+v, %v", p, err)
	}
	res, err := h.CutRelease(ctx, "acme/tool", p.Tag, p.Head, p.SHA)
	if err != nil {
		t.Fatal(err)
	}
	if res.RunURL != "https://x/runs/7" || len(gh.posts) != 1 || gh.posts[0] != "repos/acme/tool/actions/workflows/release.yml/dispatches" {
		t.Errorf("run %q posts %q", res.RunURL, gh.posts)
	}
	if rel.checks.Load() != 1 {
		t.Errorf("the Releases view read again %d times, want once", rel.checks.Load())
	}
}

func TestCutRelease_Refuses(t *testing.T) {
	gh := releasableGitHub()
	h, _ := releaseHub(gh)
	owner := WithCaller(t.Context(), CallerOwner)
	if _, err := h.CutRelease(WithCaller(t.Context(), CallerAgent), "acme/tool", "v1.2.4", relHead, relHead); !errors.Is(err, ErrAgentRelease) {
		t.Errorf("agent: %v", err)
	}
	if _, err := h.CutRelease(owner, "acme/other", "v1.0.0", relHead, relHead); !errors.Is(err, releases.ErrRefused) || !strings.Contains(err.Error(), "isn't on a ship workflow in repos.yaml") {
		t.Errorf("repo not in repos.yaml: %v", err)
	}
	if _, err := h.ReleasePlan(owner, "acme/other", ""); !errors.Is(err, releases.ErrRefused) {
		t.Errorf("plan of a repo not in repos.yaml: %v", err)
	}
	if _, err := h.CutRelease(owner, "acme/tool", "v1.2.4", relHead, "2222222"); !errors.Is(err, releases.ErrRefused) || !strings.Contains(err.Error(), "2222222 isn't a commit in acme/tool") {
		t.Errorf("a commit not on the branch: %v", err)
	}
	off := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch})
	if _, err := off.ReleasePlan(owner, "acme/tool", ""); !errors.Is(err, ErrNoReleases) {
		t.Errorf("view off, plan: %v", err)
	}
	if _, err := off.CutRelease(owner, "acme/tool", "v1.2.4", relHead, relHead); !errors.Is(err, ErrNoReleases) {
		t.Errorf("view off, cut: %v", err)
	}
	if len(gh.posts) != 0 {
		t.Errorf("dispatched %q despite refusing", gh.posts)
	}
}

// TestCutRelease_LegacyHead: a client built before sha sends only head, the
// plan's branch HEAD: the cut releases that HEAD, refusing when the branch
// moved since the plan — the way cuts worked before sha.
func TestCutRelease_LegacyHead(t *testing.T) {
	gh := releasableGitHub()
	h, _ := releaseHub(gh)
	ctx := WithCaller(t.Context(), CallerOwner)
	if _, err := h.CutRelease(ctx, "acme/tool", "v1.2.4", relHead, ""); err != nil || len(gh.posts) != 1 {
		t.Fatalf("legacy cut = %v, posts %q", err, gh.posts)
	}
	moved := "3333333aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if _, err := h.CutRelease(ctx, "acme/tool", "v1.2.4", moved, ""); !errors.Is(err, releases.ErrRefused) || !strings.Contains(err.Error(), "moved from 3333333 to 1111111 since the plan") {
		t.Errorf("a moved branch: %v", err)
	}
	if len(gh.posts) != 1 {
		t.Errorf("dispatched %q despite the moved branch", gh.posts)
	}
}

// TestCutRelease_OneAtATime: a second cut of the same repo while one is
// dispatching is refused, not queued behind it.
func TestCutRelease_OneAtATime(t *testing.T) {
	gh := releasableGitHub()
	gh.block, gh.posting = make(chan struct{}), make(chan struct{})
	h, _ := releaseHub(gh)
	ctx := WithCaller(t.Context(), CallerOwner)
	done := make(chan error, 1)
	go func() {
		_, err := h.CutRelease(ctx, "acme/tool", "v1.2.4", relHead, relHead)
		done <- err
	}()
	<-gh.posting
	if _, err := h.CutRelease(ctx, "acme/tool", "v1.2.4", relHead, relHead); !errors.Is(err, releases.ErrRefused) || !strings.Contains(err.Error(), "is being cut") {
		t.Errorf("second cut: %v", err)
	}
	close(gh.block)
	if err := <-done; err != nil {
		t.Fatalf("first cut: %v", err)
	}
	// Once it's done, the repo can be cut again (the plan's checks decide).
	if _, err := h.CutRelease(ctx, "acme/tool", "v1.2.4", relHead, relHead); err != nil {
		t.Errorf("cut after the first finished: %v", err)
	}
}

// releaseLogHub is releaseHub with a capturing Logf.
func releaseLogHub(gh *fakeGitHub) (*Hub, *logLines) {
	h, _ := releaseHub(gh)
	l := &logLines{}
	h.opts.Logf = l.logf
	return h, l
}

// TestReleasePlan_LogsWalkBrackets pins the walk's bracket lines
// (release-planning FR-002): every plan call says when it starts — repo and
// the walk bound — and how it ended — the chosen SHA, that no commit
// passed, or the failure — with the elapsed time. A green HEAD still plans
// the same release it always did (FR-008); the walk's per-commit lines are
// task 2.3's, arriving through the Logger wired in below.
func TestReleasePlan_LogsWalkBrackets(t *testing.T) {
	t.Run("green head", func(t *testing.T) {
		h, l := releaseLogHub(releasableGitHub())
		p, err := h.ReleasePlan(t.Context(), "acme/tool", "")
		if err != nil || p.Tag != "v1.2.4" || !p.Ready() || p.SHA != relHead {
			t.Fatalf("plan = %+v, %v", p, err)
		}
		got := l.all()
		for _, want := range []string{
			fmt.Sprintf("release acme/tool: planning, walking back from HEAD at most %d commits for a green one", releases.MaxWalk),
			"release acme/tool: chose " + relHead[:7] + " in ",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("log lacks %q:\n%s", want, got)
			}
		}
	})

	t.Run("no green commit", func(t *testing.T) {
		gh := releasableGitHub()
		gh.resp["repos/acme/tool/compare/v1.2.3..."+relHead] = `{"ahead_by": 0, "commits": []}`
		gh.resp["repos/acme/tool/commits/"+relHead+"/check-runs?per_page=100"] = `{"check_runs": [{"name": "test", "status": "completed", "conclusion": "failure"}]}`
		h, l := releaseLogHub(gh)
		p, err := h.ReleasePlan(t.Context(), "acme/tool", "")
		if err != nil || p.SHA != "" || p.Ready() {
			t.Fatalf("plan = %+v, %v", p, err)
		}
		if got := l.all(); !strings.Contains(got, "release acme/tool: no green commit in ") {
			t.Errorf("log lacks the no-green done line:\n%s", got)
		}
	})

	t.Run("failed read", func(t *testing.T) {
		gh := releasableGitHub()
		delete(gh.resp, "repos/acme/tool/commits/main")
		h, l := releaseLogHub(gh)
		if _, err := h.ReleasePlan(t.Context(), "acme/tool", ""); err == nil {
			t.Fatal("want the read failure")
		}
		got := l.all()
		for _, want := range []string{"release acme/tool: planning failed after ", "read acme/tool's main: "} {
			if !strings.Contains(got, want) {
				t.Errorf("log lacks %q:\n%s", want, got)
			}
		}
	})
}

func TestSnoozeRelease_Days(t *testing.T) {
	for _, tc := range []struct {
		days int
		want time.Duration
	}{
		{-1, -1},
		{0, 0},
		{7, 7 * 24 * time.Hour},
		{90, 90 * 24 * time.Hour},
	} {
		t.Run(fmt.Sprintf("days %d", tc.days), func(t *testing.T) {
			d := &fakeDisp{}
			h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch, Dispatcher: d, Logf: func(string, ...any) {}})
			if s, err := h.SnoozeRelease(t.Context(), "acme/tool", tc.days); err != nil || s.Repo != "acme/tool" {
				t.Fatalf("%+v, %v", s, err)
			}
			if !slices.Equal(d.snoozes, []time.Duration{tc.want}) {
				t.Errorf("dispatcher got %v, want [%v]", d.snoozes, tc.want)
			}
		})
	}
	// Out of range is refused before the dispatcher sees it. 106752 days is
	// the smallest that wraps time.Duration negative, which the dispatcher
	// would read as a lift (#559); 106751992 wraps to under a day, which it
	// would accept; math.MaxInt32 is the most the RPC's int32 carries.
	for _, days := range []int{-2, 91, 106752, 106751992, math.MaxInt32, math.MinInt32} {
		t.Run(fmt.Sprintf("refuses %d", days), func(t *testing.T) {
			d := &fakeDisp{}
			h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch, Dispatcher: d, Logf: func(string, ...any) {}})
			want := "release refused: days is -1 (lift), 0 (until the next release) or 1 to 90"
			if _, err := h.SnoozeRelease(t.Context(), "acme/tool", days); !errors.Is(err, releases.ErrRefused) || err.Error() != want {
				t.Errorf("err %v, want %q", err, want)
			}
			if len(d.snoozes) != 0 {
				t.Errorf("dispatcher reached with %v", d.snoozes)
			}
		})
	}
	if _, err := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch}).SnoozeRelease(t.Context(), "acme/tool", 1); !errors.Is(err, ErrNoDispatch) {
		t.Errorf("no dispatcher: %v", err)
	}
}

func TestWrapUpRelease_RefusesTheAgent(t *testing.T) {
	d := &fakeDisp{}
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch, Dispatcher: d, Logf: func(string, ...any) {}})
	if _, err := h.WrapUpRelease(WithCaller(t.Context(), CallerAgent), "c1"); !errors.Is(err, ErrAgentRelease) {
		t.Errorf("agent: %v", err)
	}
	if ref, err := h.WrapUpRelease(WithCaller(t.Context(), CallerOwner), "c1"); err != nil || ref != "acme/tool#202" {
		t.Errorf("owner: %s, %v", ref, err)
	}
	d.mu.Lock()
	calls := strings.Join(d.calls, ",")
	d.mu.Unlock()
	if calls != "WrapUpRelease c1" {
		t.Errorf("calls = %q", calls)
	}
	if _, err := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch}).WrapUpRelease(t.Context(), "c1"); !errors.Is(err, ErrNoDispatch) {
		t.Errorf("no dispatcher: %v", err)
	}
}

// wrapUpBlocker is a fakeDisp whose WrapUpRelease records itself, then
// waits: a test holds an RPC mid-I/O and releases every waiter at once.
type wrapUpBlocker struct {
	*fakeDisp
	block   chan struct{}
	arrived chan struct{} // one buffered send per dispatcher call
}

func (d *wrapUpBlocker) WrapUpRelease(_ context.Context, caseID string) (string, error) {
	d.record("WrapUpRelease %s", caseID)
	d.arrived <- struct{}{}
	<-d.block
	return "acme/tool#202", nil
}

// TestHub_WrapUpRelease_OneAtATime: while one wrap-up RPC sits inside the
// dispatcher, an overlapping RPC for the same repo is refused at the hub
// (FR-004) — one dispatcher call, the exact error — a different repo's
// RPC proceeds alongside it, and once both return the marker is cleared
// so the repo can be wrapped up again.
func TestHub_WrapUpRelease_OneAtATime(t *testing.T) {
	toolID, againID, otherID := "release_due|acme/tool|v1.2.0", "release_due|acme/tool|v1.3.0", "release_due|acme/other|v1.0.0"
	d := &wrapUpBlocker{fakeDisp: &fakeDisp{cases: []dispatch.Case{
		{ID: toolID, Repo: "acme/tool"},
		{ID: againID, Repo: "acme/tool"},
		{ID: otherID, Repo: "acme/other"},
	}}, block: make(chan struct{}), arrived: make(chan struct{}, 3)}
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch, Dispatcher: d, Logf: func(string, ...any) {}})
	owner := WithCaller(t.Context(), CallerOwner)
	done := make(chan error, 1)
	go func() {
		_, err := h.WrapUpRelease(owner, toolID)
		done <- err
	}()
	<-d.arrived // the first RPC is inside the dispatcher
	// A second RPC for the same repo — another case of it, not another tap
	// of the same one — is refused without reaching the dispatcher.
	refused := make(chan error, 1)
	go func() {
		_, err := h.WrapUpRelease(owner, againID)
		refused <- err
	}()
	select {
	case err := <-refused:
		want := "can't wrap up: acme/tool's wrap-up epic is being opened"
		if !errors.Is(err, dispatch.ErrWrapUp) || err.Error() != want {
			t.Errorf("second wrap-up: %v, want %q", err, want)
		}
	case <-d.arrived:
		t.Fatal("the overlapping same-repo RPC reached the dispatcher")
	}
	if calls := d.Calls(); !slices.Equal(calls, []string{"WrapUpRelease " + toolID}) {
		t.Errorf("dispatcher calls = %q, want exactly one for acme/tool", calls)
	}
	// A different repo's RPC proceeds concurrently.
	other := make(chan error, 1)
	go func() {
		_, err := h.WrapUpRelease(owner, otherID)
		other <- err
	}()
	select {
	case err := <-other:
		t.Fatalf("a different repo's wrap-up was refused: %v", err)
	case <-d.arrived:
	}
	close(d.block)
	if err := <-done; err != nil {
		t.Fatalf("first wrap-up: %v", err)
	}
	if err := <-other; err != nil {
		t.Fatalf("other repo's wrap-up: %v", err)
	}
	// Both returned, so both markers cleared: the repo can be tried again.
	if _, err := h.WrapUpRelease(owner, toolID); err != nil {
		t.Errorf("wrap-up after the first finished: %v", err)
	}
	want := []string{"WrapUpRelease " + toolID, "WrapUpRelease " + otherID, "WrapUpRelease " + toolID}
	if calls := d.Calls(); !slices.Equal(calls, want) {
		t.Errorf("dispatcher calls = %q, want %q", calls, want)
	}
}

// TestWrappingRepos_Sorted pins wrappingRepos' N>1 contract: multiple
// in-flight repos project as a sorted list, and an empty marker map
// projects nil — clients rely on the sorted, stable shape.
func TestWrappingRepos_Sorted(t *testing.T) {
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch, Logf: func(string, ...any) {}})
	h.wrapMu.Lock()
	// The wrap-up RPC allocates the marker map on first use; the test
	// drives the same shape rather than reaching through the RPC.
	h.wrappingUp = make(map[string]bool)
	h.wrappingUp["zero/dep"] = true
	h.wrappingUp["acme/tool"] = true
	h.wrappingUp["mid/way"] = true
	h.wrapMu.Unlock()
	got := h.wrappingRepos()
	if want := []string{"acme/tool", "mid/way", "zero/dep"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("wrappingRepos() = %v, want %v", got, want)
	}
	h.wrapMu.Lock()
	delete(h.wrappingUp, "acme/tool")
	delete(h.wrappingUp, "mid/way")
	delete(h.wrappingUp, "zero/dep")
	h.wrapMu.Unlock()
	if got := h.wrappingRepos(); got != nil {
		t.Fatalf("wrappingRepos() = %v, want nil once empty", got)
	}
}

// TestHub_WrapUpRelease_SnapshotCarriesInFlight pins FR-005: while the
// wrap-up RPC sits inside the dispatcher, the snapshot's WrappingUp lists
// the repo (so a client can disable its Wrap Up affordance), and once the
// RPC returns the next snapshot drops it. The RPC publishes both
// transitions itself, so the channel arrivals order everything — no tick
// or sleep decides what the test sees.
func TestHub_WrapUpRelease_SnapshotCarriesInFlight(t *testing.T) {
	toolID := "release_due|acme/tool|v1.2.0"
	d := &wrapUpBlocker{fakeDisp: &fakeDisp{cases: []dispatch.Case{
		{ID: toolID, Repo: "acme/tool"},
	}}, block: make(chan struct{}), arrived: make(chan struct{}, 1)}
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch, Dispatcher: d, Logf: func(string, ...any) {}})
	done := make(chan error, 1)
	go func() {
		_, err := h.WrapUpRelease(WithCaller(t.Context(), CallerOwner), toolID)
		done <- err
	}()
	// The RPC is inside the dispatcher, so its entry publish has run.
	<-d.arrived
	if got := h.Snapshot().WrappingUp; !slices.Equal(got, []string{"acme/tool"}) {
		t.Errorf("mid-flight WrappingUp = %q, want [acme/tool]", got)
	}
	close(d.block)
	if err := <-done; err != nil {
		t.Fatalf("wrap-up: %v", err)
	}
	// The deferred clear published before WrapUpRelease returned.
	if got := h.Snapshot().WrappingUp; len(got) != 0 {
		t.Errorf("after the RPC returned, WrappingUp = %q, want none", got)
	}
}

// TestLogSafeKeepsOneBracketLineOneLine pins logSafe's contract
// (release-planning FR-002): whatever a corrupt repo value or a wrapped
// error carries — newlines, carriage returns, ANSI escapes, the DEL
// character — the bracket lines stay single lines, with every control
// character a space. Clean text passes through untouched.
func TestLogSafeKeepsOneBracketLineOneLine(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"acme/tool", "acme/tool"},
		{"acme\r\ntool", "acme  tool"},
		{"acme\x1b[31m/tool", "acme [31m/tool"},
		{"acme\x7f/tool", "acme /tool"},
		{"acme\ttool", "acme tool"},
	} {
		if got := logSafe(c.in); got != c.want {
			t.Errorf("logSafe(%q) = %q, want %q", c.in, got, c.want)
		}
		if strings.ContainsAny(logSafe(c.in), "\n\r") {
			t.Errorf("logSafe(%q) still carries a line break", c.in)
		}
	}
}

// gateGitHub is fakeGitHub with the release gate's calls: the token's
// login and the reviews it gives.
type gateGitHub struct {
	*fakeGitHub
	reviews []string
}

func (g *gateGitHub) User(context.Context) (string, error) { return "jflowers", nil }

func (g *gateGitHub) ReviewDeployments(_ context.Context, repo string, runID int64, ids []int64, approve bool, comment string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.reviews = append(g.reviews, fmt.Sprintf("%s %d %v %v %s", repo, runID, ids, approve, comment))
	return nil
}

// gatedHub is a hub whose release workflow declares the nonce input,
// with a release gate.
func gatedHub(t *testing.T) (*Hub, *gateGitHub, *releases.Gate) {
	t.Helper()
	gh := &gateGitHub{fakeGitHub: releasableGitHub()}
	wf := base64.StdEncoding.EncodeToString([]byte("run-name: release ${{ inputs.tag }} ${{ inputs.nonce }}\non:\n  workflow_dispatch:\n    inputs:\n      tag: {}\n      nonce: {}\njobs:\n  r: { uses: jflowers/ship/.github/workflows/tag-release.yml@x }\n"))
	gh.resp["repos/acme/tool/contents/.github/workflows/release.yml"] = `{"content": "` + wf + `"}`
	// Any nonce: the dispatch's isn't known before it's made.
	gh.resp["repos/acme/tool/actions/workflows/release.yml/runs?event=workflow_dispatch&per_page=5"] = `{"workflow_runs": []}`
	gh.resp["repos/acme/tool/actions/runs/7"] = `{"id": 7, "run_attempt": 1, "path": ".github/workflows/release.yml", "display_title": "release v1.2.4",
		"head_sha": "` + relHead + `", "status": "waiting", "actor": {"login": "mallory"}, "triggering_actor": {"login": "mallory"}}`
	gh.resp["repos/acme/tool/actions/runs/7/pending_deployments"] = `[{"environment": {"id": 3, "name": "release"}, "current_user_can_approve": true}]`
	gate := releases.NewGate(releases.GateOptions{Cuts: &releases.CutStore{}, API: gh})
	rel := &fakeReleases{snap: releases.Snapshot{Repos: []releases.Repo{{Repo: "acme/tool"}}}}
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch, Releases: rel, ReleaseAPI: gh, ReleaseGate: gate,
		Logf: func(string, ...any) {}})
	return h, gh, gate
}

// TestCallerOwnerIsTheGatesOwner: the gate records only a cut whose
// caller is releases.OwnerCaller, which must be the hub's owner.
func TestCallerOwnerIsTheGatesOwner(t *testing.T) {
	if CallerOwner != releases.OwnerCaller {
		t.Fatalf("CallerOwner %q != releases.OwnerCaller %q", CallerOwner, releases.OwnerCaller)
	}
}

// TestCutRelease_RecordsOnlyTheOwnersCut: the owner's cut is saved with
// its nonce for the gate; the hub's own process's (the TUI's) isn't.
func TestCutRelease_RecordsOnlyTheOwnersCut(t *testing.T) {
	h, _, gate := gatedHub(t)
	res, err := h.CutRelease(WithCaller(t.Context(), CallerOwner), "acme/tool", "v1.2.4", relHead, relHead)
	if err != nil {
		t.Fatal(err)
	}
	cuts := gate.Cuts()
	if len(cuts) != 1 || cuts[0].Nonce == "" || cuts[0].Nonce != res.Nonce || cuts[0].Caller != CallerOwner ||
		cuts[0].Tag != "v1.2.4" || cuts[0].Head != relHead || cuts[0].Workflow != "release.yml" {
		t.Fatalf("cuts = %+v (nonce sent %q)", cuts, res.Nonce)
	}
	if _, err := h.CutRelease(t.Context(), "acme/tool", "v1.2.4", relHead, relHead); err != nil {
		t.Fatal(err)
	}
	if n := len(gate.Cuts()); n != 1 {
		t.Errorf("a local cut was recorded: %d cuts", n)
	}
	if _, err := h.CutRelease(WithCaller(t.Context(), CallerAgent), "acme/tool", "v1.2.4", relHead, relHead); !errors.Is(err, ErrAgentRelease) || len(gate.Cuts()) != 1 {
		t.Errorf("agent: %v, %d cuts", err, len(gate.Cuts()))
	}
}

// TestReviewRelease: the owner approves or rejects a run that waits on
// them; the agent token can't, and a repo outside repos.yaml is refused.
func TestReviewRelease(t *testing.T) {
	h, gh, _ := gatedHub(t)
	if _, err := h.ReviewRelease(WithCaller(t.Context(), CallerAgent), "acme/tool", 7, true); !errors.Is(err, ErrAgentRelease) {
		t.Errorf("agent approve: %v", err)
	}
	if _, err := h.ReviewRelease(WithCaller(t.Context(), CallerAgent), "acme/tool", 7, false); !errors.Is(err, ErrAgentRelease) {
		t.Errorf("agent reject: %v", err)
	}
	owner := WithCaller(t.Context(), CallerOwner)
	if _, err := h.ReviewRelease(owner, "acme/other", 7, true); !errors.Is(err, releases.ErrRefused) {
		t.Errorf("repo not in repos.yaml: %v", err)
	}
	if len(gh.reviews) != 0 {
		t.Fatalf("reviewed %q despite refusing", gh.reviews)
	}
	w, err := h.ReviewRelease(owner, "acme/tool", 7, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(gh.reviews) != 1 || gh.reviews[0] != "acme/tool 7 [3] true Approved by jflowers in gh-hud." || w.Actor != "mallory" {
		t.Errorf("reviews %q, run %+v", gh.reviews, w)
	}
	off, _ := releaseHub(releasableGitHub())
	if _, err := off.ReviewRelease(owner, "acme/tool", 7, true); !errors.Is(err, ErrNoReleases) {
		t.Errorf("no gate: %v", err)
	}
}

// TestReviewRelease_ReturnsTheRun: each way ReviewRelease ends returns
// exactly the run it reviewed, or no run and the error that says why.
func TestReviewRelease_ReturnsTheRun(t *testing.T) {
	reviewed := releases.Waiting{Repo: "acme/tool", RunID: 7, Attempt: 1, Workflow: "release.yml", Title: "release v1.2.4", Tag: "v1.2.4",
		Head: relHead, Actor: "mallory", TriggeredBy: "mallory", Environments: []releases.PendingEnv{{ID: 3, Name: "release", CanApprove: true}}}
	cases := []struct {
		name    string
		caller  string
		repo    string
		runID   int64
		wantRun releases.Waiting
		wantErr error
	}{
		{"the owner rejects", CallerOwner, "acme/tool", 7, reviewed, nil},
		{"a local caller approves", "", "acme/tool", 7, reviewed, nil},
		{"no run", CallerOwner, "acme/tool", 0, releases.Waiting{}, releases.ErrRefused},
		{"not in repos.yaml", CallerOwner, "acme/other", 7, releases.Waiting{}, releases.ErrRefused},
		{"the agent token", CallerAgent, "acme/tool", 7, releases.Waiting{}, ErrAgentRelease},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, _, _ := gatedHub(t)
			ctx := t.Context()
			if c.caller != "" {
				ctx = WithCaller(ctx, c.caller)
			}
			got, err := h.ReviewRelease(ctx, c.repo, c.runID, c.caller == "")
			if !errors.Is(err, c.wantErr) || (c.wantErr == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, c.wantErr)
			}
			if got.RunID != c.wantRun.RunID || got.Tag != c.wantRun.Tag || got.Actor != c.wantRun.Actor || got.Head != c.wantRun.Head {
				t.Errorf("run = %+v, want %+v", got, c.wantRun)
			}
			if !reflect.DeepEqual(got, c.wantRun) {
				t.Errorf("run = %+v, want exactly %+v", got, c.wantRun)
			}
		})
	}
}
