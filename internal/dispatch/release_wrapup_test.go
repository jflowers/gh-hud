package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/nameguard"
	"github.com/jflowers/gh-hud/internal/releases"
)

// wrapGitHub stands in for GitHub when opening a wrap-up epic: the REST
// reads it serves (issues, the token's user), the posts and the mutations
// it makes.
type wrapGitHub struct {
	mu     sync.Mutex
	issues map[string]string // REST path → JSON
	posts  []string
	muts   []string
	next   int
	failOn string // a path or mutation name that fails
}

func (g *wrapGitHub) rest(_ context.Context, path string, out any) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	body, ok := g.issues[path]
	if !ok {
		return fmt.Errorf("gh: Not Found (HTTP 404) %s", path)
	}
	return json.Unmarshal([]byte(body), out)
}

func (g *wrapGitHub) post(_ context.Context, path string, fields map[string]string, out any) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	b, _ := json.Marshal(fields)
	g.posts = append(g.posts, path+" "+string(b))
	if g.failOn == path && len(g.posts) > 1 {
		return errors.New("HTTP 502")
	}
	g.next++
	n := 200 + g.next
	return json.Unmarshal([]byte(fmt.Sprintf(`{"number": %d, "node_id": "I_%d", "state": "open"}`, n, n)), out)
}

func (g *wrapGitHub) mutate(_ context.Context, q string, vars map[string]any, _ any) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, body, _ := strings.Cut(q, "{")
	name, _, _ := strings.Cut(strings.TrimSpace(body), "(")
	b, _ := json.Marshal(vars)
	g.muts = append(g.muts, name+" "+string(b))
	if g.failOn == name {
		return errors.New("HTTP 502")
	}
	return nil
}

func openIssue(n int) string {
	return fmt.Sprintf(`{"number": %d, "node_id": "I_%d", "state": "open", "title": "piece %d"}`, n, n, n)
}

// wrapUpDispatcher has a release_due case for acme/tool, and one for every
// further repo, each answered with "wrap up #12 and #15 first", and a fake
// GitHub.
func wrapUpDispatcher(t *testing.T, more ...releases.Repo) (*Dispatcher, *wrapGitHub, Case) {
	t.Helper()
	repos := append([]releases.Repo{dueRepo()}, more...)
	d, _ := releaseDispatcher(t, repos...)
	d.opts.HumanGate = "human-gate"
	// "user" is who the token authenticates as, and the state=open listing
	// page is the reuse look's first (and last) page: empty, so every
	// wrap-up posts fresh.
	issues := map[string]string{
		"user":                      `{"login": "you"}`,
		"repos/acme/tool/issues/12": openIssue(12),
		"repos/acme/tool/issues/15": openIssue(15),
	}
	issues[fmt.Sprintf("repos/acme/tool/issues?state=open&per_page=%d&page=1", wrapUpScanPageSize)] = `[]`
	for _, r := range repos[1:] {
		issues[fmt.Sprintf("repos/%s/issues/12", r.Repo)] = openIssue(12)
		issues[fmt.Sprintf("repos/%s/issues/15", r.Repo)] = openIssue(15)
		issues[fmt.Sprintf("repos/%s/issues?state=open&per_page=%d&page=1", r.Repo, wrapUpScanPageSize)] = `[]`
	}
	g := &wrapGitHub{issues: issues}
	d.ghREST, d.ghPost, d.ghMutate = g.rest, g.post, g.mutate
	cs := releaseCases(d)
	for i := range cs {
		d.mu.Lock()
		rc := d.train.release[cs[i].ID]
		d.mu.Unlock()
		dec, err := releaseAnswer{Kind: "wrap_up", Issues: []int{12, 15}, Summary: "they finish sync"}.decision(cs[i], rc)
		if err != nil {
			t.Fatal(err)
		}
		d.mu.Lock()
		d.proposals = append(d.proposals, Proposal{ID: fmt.Sprintf("p%d", i+1), Decision: dec, Status: ProposalApplied, Created: time.Now()})
		d.resupLocked()
		d.mu.Unlock()
	}
	return d, g, releaseCases(d)[0]
}

// wrapUpInFlight says the dispatcher currently holds the in-flight wrap-up
// marker for repo. The call under test is synchronized through channels
// first; this only reads the marker under the dispatcher's own lock.
func wrapUpInFlight(d *Dispatcher, repo string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.wrappingUp[repo]
}

func TestReleaseAnswer_WrapUpAction(t *testing.T) {
	c := Case{ID: "release_due|acme/tool|v1.2.0", Kind: CaseReleaseDue, Repo: "acme/tool", Check: "v1.2.0"}
	rc := releaseCase{Repo: "acme/tool", Latest: "v1.2.0", Next: "v1.3.0"}
	dec, err := releaseAnswer{Kind: "wrap_up", Issues: []int{12, 15}, Summary: "s"}.decision(c, rc)
	if err != nil {
		t.Fatal(err)
	}
	if len(dec.Actions) != 2 || dec.Actions[0].Kind != CaseActionWrapUp || !slices.Equal(dec.Actions[0].PRNumbers, []int64{12, 15}) ||
		dec.Actions[0].Tag != "v1.3.0" || dec.Actions[1].Kind != CaseActionRelease {
		t.Errorf("actions = %+v", dec.Actions)
	}
	if _, err := (releaseAnswer{Kind: "wrap_up", Issues: []int{1, 2, 3, 4, 5, 6}, Summary: "s"}).decision(c, rc); err == nil {
		t.Error("took six issues")
	}
	for _, a := range []CaseAction{
		{Kind: CaseActionWrapUp, Label: "Wrap Up First…", Repo: "acme/tool", Tag: "v1.3.0"},
		{Kind: CaseActionWrapUp, Label: "Wrap Up First…", Repo: "acme/tool", PRNumbers: []int64{12}},
	} {
		if err := a.Validate(nil); err == nil {
			t.Errorf("took %+v", a)
		}
	}
}

func TestWrapUpRelease(t *testing.T) {
	d, g, c := wrapUpDispatcher(t)
	if _, err := d.ExecuteCaseAction(context.Background(), c.ID, 0); !errors.Is(err, ErrReleaseAction) {
		t.Errorf("as a case action: %v", err)
	}
	ref, err := d.WrapUpRelease(context.Background(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ref != "acme/tool#202" {
		t.Errorf("epic = %s", ref)
	}
	if len(g.posts) != 2 ||
		!strings.Contains(g.posts[0], `"labels[]":"human-gate"`) || !strings.Contains(g.posts[0], `"title":"Cut release v1.3.0 of acme/tool"`) ||
		!strings.Contains(g.posts[1], `"title":"Release acme/tool v1.3.0"`) ||
		!strings.Contains(g.posts[1], `- [ ] #12\n- [ ] #15\n- [ ] #201\n`) {
		t.Errorf("posts = %q", g.posts)
	}
	for _, p := range g.posts {
		if nameguard.Pattern.MatchString(p) {
			t.Errorf("a post names this tool, which a guarded org refuses: %s", p)
		}
	}
	want := []string{
		`addSubIssue {"child":"I_12","parent":"I_202"}`,
		`addSubIssue {"child":"I_15","parent":"I_202"}`,
		`addSubIssue {"child":"I_201","parent":"I_202"}`,
		`addBlockedBy {"blocking":"I_12","issue":"I_201"}`,
		`addBlockedBy {"blocking":"I_15","issue":"I_201"}`,
	}
	if !slices.Equal(g.muts, want) {
		t.Errorf("mutations = %q", g.muts)
	}
	e := d.Epics()
	if len(e) != 1 || e[0].Ref != ref || e[0].Release == nil ||
		*e[0].Release != (epic.Release{Repo: "acme/tool", Tag: "v1.3.0", Piece: "acme/tool#201"}) {
		t.Fatalf("epics = %+v", e)
	}
	// The open epic holds the case, and a second wrap-up is refused.
	d.updateTrain(nil)
	if cs := releaseCases(d); len(cs) != 0 {
		t.Errorf("the epic doesn't hold the case: %+v", cs)
	}
	if _, err := d.WrapUpRelease(context.Background(), c.ID); err == nil {
		t.Error("a second wrap-up")
	}
}

// TestWrapUpRelease_OneAtATime: a second call while the first is still
// writing to GitHub is refused with the exact in-flight error and writes
// nothing; a call that failed doesn't block the next one; and once the epic
// is enrolled, the exact one-open error holds the repo.
func TestWrapUpRelease_OneAtATime(t *testing.T) {
	d, g, c := wrapUpDispatcher(t)
	reading, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	d.ghREST = func(ctx context.Context, path string, out any) error {
		first := false
		once.Do(func() { first = true })
		if first {
			close(reading)
			<-release
			return errors.New("HTTP 502")
		}
		return g.rest(ctx, path, out)
	}
	done := make(chan error, 1)
	go func() {
		_, err := d.WrapUpRelease(context.Background(), c.ID)
		done <- err
	}()
	<-reading
	// The marker is held for the whole call: it was set before the first
	// read started, and it survives the refusal below.
	if !wrapUpInFlight(d, "acme/tool") {
		t.Errorf("the in-flight marker isn't held while the first call runs")
	}
	// A second call while the first is blocked mid-read is refused with the
	// exact error, and writes nothing to GitHub.
	if _, err := d.WrapUpRelease(context.Background(), c.ID); !errors.Is(err, ErrWrapUp) ||
		err.Error() != "can't wrap up: acme/tool's wrap-up epic is being opened" {
		t.Errorf("second call while the first runs: %v", err)
	}
	g.mu.Lock()
	posts, muts := len(g.posts), len(g.muts)
	g.mu.Unlock()
	if posts != 0 || muts != 0 {
		t.Errorf("the refused call wrote to GitHub: %d posts, %d mutations", posts, muts)
	}
	// The refusal left the first call's marker alone: only the call that
	// set the marker may clear it.
	if !wrapUpInFlight(d, "acme/tool") {
		t.Errorf("the refused call cleared the first call's marker")
	}
	close(release)
	if err := <-done; err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("first call: %v, want its read error", err)
	}
	if wrapUpInFlight(d, "acme/tool") {
		t.Errorf("the failed call left the in-flight marker set")
	}
	// The read failure cleared the marker on return, so a retry proceeds.
	if ref, err := d.WrapUpRelease(context.Background(), c.ID); err != nil || ref != "acme/tool#202" {
		t.Errorf("after the failed call: %q, %v", ref, err)
	}
	if wrapUpInFlight(d, "acme/tool") {
		t.Errorf("the successful retry left the in-flight marker set")
	}
	// The enrolled epic holds the repo now: a third call is refused with the
	// exact one-open error, and still writes nothing.
	if _, err := d.WrapUpRelease(context.Background(), c.ID); !errors.Is(err, ErrWrapUp) ||
		err.Error() != "can't wrap up: acme/tool already has an open wrap-up epic" {
		t.Errorf("third call with the epic enrolled: %v", err)
	}
	// The one-open refusal set no marker: refusals never write.
	if wrapUpInFlight(d, "acme/tool") {
		t.Errorf("the one-open refusal set the in-flight marker")
	}
	g.mu.Lock()
	posts, muts = len(g.posts), len(g.muts)
	g.mu.Unlock()
	if posts != 2 || muts != 5 {
		t.Errorf("after the enrolled refusal: %d posts, %d mutations, want the retry's 2 and 5", posts, muts)
	}
}

// TestWrapUpRelease_TwoConcurrentSameRepo: two calls for the same repo that
// race from an empty state never both pass the guard. Exactly one opens the
// epic; the other is refused with the exact in-flight error and writes
// nothing. The d.epics writer below shares no channel with either call, so
// any access to d.epics outside the combined critical section can race
// with it under -race; inside, every access is ordered.
func TestWrapUpRelease_TwoConcurrentSameRepo(t *testing.T) {
	d, g, c := wrapUpDispatcher(t)
	release := make(chan struct{})
	var once sync.Once
	d.ghREST = func(ctx context.Context, path string, out any) error {
		first := false
		once.Do(func() { first = true })
		if first {
			<-release // the winner parks mid-read until the refusal is heard
		}
		return g.rest(ctx, path, out)
	}
	wroteEpics := make(chan struct{})
	go func() {
		d.mu.Lock()
		d.epics = append(d.epics, epic.Epic{Ref: "acme/other#9"})
		d.mu.Unlock()
		close(wroteEpics)
	}()
	type opened struct {
		ref string
		err error
	}
	results := make(chan opened, 2)
	for range 2 {
		go func() {
			ref, err := d.WrapUpRelease(context.Background(), c.ID)
			results <- opened{ref, err}
		}()
	}
	// Only the refused call can return while the winner is parked mid-read,
	// so the first result is always its refusal.
	refused := <-results
	if !errors.Is(refused.err, ErrWrapUp) ||
		refused.err.Error() != "can't wrap up: acme/tool's wrap-up epic is being opened" || refused.ref != "" {
		t.Fatalf("one of two racing calls: %q, %v", refused.ref, refused.err)
	}
	// The winner is still parked mid-read, and its marker is still held.
	if !wrapUpInFlight(d, "acme/tool") {
		t.Errorf("the winner's marker isn't held while it is still mid-I/O")
	}
	close(release)
	proceeded := <-results
	if proceeded.err != nil || proceeded.ref != "acme/tool#202" {
		t.Fatalf("the other racing call: %q, %v", proceeded.ref, proceeded.err)
	}
	if wrapUpInFlight(d, "acme/tool") {
		t.Errorf("the winning call left the in-flight marker set")
	}
	<-wroteEpics
	g.mu.Lock()
	posts := slices.Clone(g.posts)
	g.mu.Unlock()
	if len(posts) != 2 ||
		!strings.Contains(posts[0], `"title":"Cut release v1.3.0 of acme/tool"`) ||
		!strings.Contains(posts[1], `"title":"Release acme/tool v1.3.0"`) {
		t.Errorf("posts = %q, want one piece and one epic", posts)
	}
	var rel *epic.Release
	toolEpics := 0
	for _, e := range d.Epics() {
		if strings.HasPrefix(e.Ref, "acme/tool#") {
			toolEpics++
			rel = e.Release
		}
	}
	if toolEpics != 1 || rel == nil ||
		*rel != (epic.Release{Repo: "acme/tool", Tag: "v1.3.0", Piece: "acme/tool#201"}) {
		t.Errorf("tool epics = %d, release = %+v, want exactly one enrolled epic", toolEpics, rel)
	}
}

// TestWrapUpRelease_DifferentRepoProceeds: a wrap-up in flight for one repo
// doesn't hold another repo back. While acme/tool's call is parked
// mid-read, acme/other's call proceeds and opens its own epic.
func TestWrapUpRelease_DifferentRepoProceeds(t *testing.T) {
	other := dueRepo()
	other.Repo = "acme/other"
	d, g, _ := wrapUpDispatcher(t, other)
	var cTool, cOther Case
	for _, cc := range releaseCases(d) {
		switch cc.Repo {
		case "acme/tool":
			cTool = cc
		case "acme/other":
			cOther = cc
		}
	}
	if cTool.ID == "" || cOther.ID == "" {
		t.Fatalf("cases = %+v", releaseCases(d))
	}
	reading, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	d.ghREST = func(ctx context.Context, path string, out any) error {
		first := false
		once.Do(func() { first = true })
		if first {
			close(reading)
			<-release
			return errors.New("HTTP 502")
		}
		return g.rest(ctx, path, out)
	}
	done := make(chan error, 1)
	go func() {
		_, err := d.WrapUpRelease(context.Background(), cTool.ID)
		done <- err
	}()
	<-reading
	// The markers are per-repo: acme/tool's is held while parked, and
	// acme/other's call must set — then clear on return — its own without
	// disturbing it.
	if !wrapUpInFlight(d, "acme/tool") {
		t.Errorf("acme/tool's marker isn't held while its call is parked")
	}
	ref, err := d.WrapUpRelease(context.Background(), cOther.ID)
	if err != nil || ref != "acme/other#202" {
		t.Errorf("acme/other while acme/tool is mid-I/O: %s, %v", ref, err)
	}
	if wrapUpInFlight(d, "acme/other") {
		t.Errorf("acme/other's finished call left its marker set")
	}
	if !wrapUpInFlight(d, "acme/tool") {
		t.Errorf("acme/other's call disturbed acme/tool's marker")
	}
	close(release)
	if err := <-done; err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("parked acme/tool call: %v, want its read error", err)
	}
	if wrapUpInFlight(d, "acme/tool") {
		t.Errorf("the failed acme/tool call left its marker set")
	}
	g.mu.Lock()
	posts := slices.Clone(g.posts)
	g.mu.Unlock()
	if len(posts) != 2 ||
		!strings.Contains(posts[0], `"title":"Cut release v1.3.0 of acme/other"`) ||
		!strings.Contains(posts[1], `"title":"Release acme/other v1.3.0"`) {
		t.Errorf("posts = %q, want acme/other's piece and epic only", posts)
	}
	es := d.Epics()
	if len(es) != 1 || es[0].Ref != "acme/other#202" || es[0].Release == nil ||
		*es[0].Release != (epic.Release{Repo: "acme/other", Tag: "v1.3.0", Piece: "acme/other#201"}) {
		t.Errorf("epics = %+v, want only acme/other's", es)
	}
}

func TestWrapUpRelease_Refuses(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(g *wrapGitHub)
		want string
	}{
		{"a pull request", func(g *wrapGitHub) {
			g.issues["repos/acme/tool/issues/15"] = `{"number": 15, "node_id": "PR_15", "state": "open", "pull_request": {"url": "x"}}`
		}, "is a pull request"},
		{"a closed issue", func(g *wrapGitHub) {
			g.issues["repos/acme/tool/issues/12"] = `{"number": 12, "node_id": "I_12", "state": "closed"}`
		}, "is closed already"},
		{"an unreadable issue", func(g *wrapGitHub) { delete(g.issues, "repos/acme/tool/issues/12") }, "reading acme/tool#12"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, g, cs := wrapUpDispatcher(t)
			c.edit(g)
			if _, err := d.WrapUpRelease(context.Background(), cs.ID); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want %q", err, c.want)
			}
			if len(g.posts) != 0 || len(d.Epics()) != 0 {
				t.Errorf("made something: %q %+v", g.posts, d.Epics())
			}
		})
	}

	d, _ := releaseDispatcher(t, dueRepo())
	if _, err := d.WrapUpRelease(context.Background(), releaseCases(d)[0].ID); !errors.Is(err, ErrWrapUp) {
		t.Errorf("no answer yet: %v", err)
	}
	if _, err := d.WrapUpRelease(context.Background(), "release_due|acme/nope|v1.0.0"); !errors.Is(err, ErrWrapUp) {
		t.Errorf("no such case: %v", err)
	}

	// One open wrap-up epic per repo, even one enrolled elsewhere.
	d, g, cs := wrapUpDispatcher(t)
	d.mu.Lock()
	d.epics = append(d.epics, epic.Epic{Ref: "acme/plans#9", State: epic.StateApproved, Release: &epic.Release{Repo: "acme/tool", Tag: "v1.3.0", Piece: "acme/tool#201"}})
	d.mu.Unlock()
	if _, err := d.WrapUpRelease(context.Background(), cs.ID); !errors.Is(err, ErrWrapUp) || !strings.Contains(err.Error(), "already has an open wrap-up") || len(g.posts) != 0 {
		t.Errorf("second wrap-up epic: %v, posts %q", err, g.posts)
	}

	// A failed sub-issue still enrolls the epic, and says what to fix.
	d, g, cs = wrapUpDispatcher(t)
	g.failOn = "addSubIssue"
	ref, err := d.WrapUpRelease(context.Background(), cs.ID)
	if err == nil || ref == "" || !strings.Contains(err.Error(), "add it by hand") || len(d.Epics()) != 1 {
		t.Errorf("failed sub-issue: %s, %v", ref, err)
	}

	// A follower never opens the epic, even for an answered case.
	owner, _, cs := wrapUpDispatcher(t)
	follower, err := New(Options{Root: t.TempDir(), StateDir: owner.o().StateDir})
	if err != nil {
		t.Fatal(err)
	}
	defer follower.Close()
	if _, err := follower.WrapUpRelease(context.Background(), cs.ID); !errors.Is(err, errFollower) {
		t.Errorf("follower wrap-up: %v", err)
	}

	// A malformed case id is refused before any lookup.
	d, _, _ = wrapUpDispatcher(t)
	if _, err := d.WrapUpRelease(context.Background(), ""); !errors.Is(err, ErrBadCaseID) {
		t.Errorf("empty case id: %v", err)
	}

	// A closed wrap-up epic doesn't hold the repo: a new one opens.
	d, _, cs = wrapUpDispatcher(t)
	d.mu.Lock()
	d.epics = append(d.epics, epic.Epic{Ref: "acme/old#9", State: epic.StateClosed, Release: &epic.Release{Repo: "acme/tool", Tag: "v1.2.0", Piece: "acme/tool#99"}})
	d.mu.Unlock()
	ref, err = d.WrapUpRelease(context.Background(), cs.ID)
	if err != nil || ref != "acme/tool#202" {
		t.Errorf("with a closed epic: %s, %v", ref, err)
	}

	// The epic's own opening failing still names the piece it opened.
	d, g, cs = wrapUpDispatcher(t)
	g.failOn = "repos/acme/tool/issues"
	_, err = d.WrapUpRelease(context.Background(), cs.ID)
	if err == nil || !strings.Contains(err.Error(), "opening the epic failed") || !strings.Contains(err.Error(), "acme/tool#201") {
		t.Errorf("epic opening failed wrong: %v", err)
	}
	if len(g.posts) != 2 || !strings.Contains(g.posts[0], "Cut release v1.3.0 of acme/tool") || len(d.Epics()) != 0 {
		t.Errorf("orphaned piece: %q", g.posts)
	}

	// A blocked-by failure leaves the epic enrolled and says what to fix.
	d, g, cs = wrapUpDispatcher(t)
	g.failOn = "addBlockedBy"
	ref, err = d.WrapUpRelease(context.Background(), cs.ID)
	if err == nil || ref != "acme/tool#202" || !strings.Contains(err.Error(), "marking #201 blocked by #12 failed") || len(d.Epics()) != 1 {
		t.Errorf("blocked-by failure: %s, %v", ref, err)
	}

	// An epic that won't enroll is still opened and named.
	d, _, cs = wrapUpDispatcher(t)
	d.mu.Lock()
	d.epics = append(d.epics, epic.Epic{Ref: "acme/tool#202"})
	d.mu.Unlock()
	ref, err = d.WrapUpRelease(context.Background(), cs.ID)
	if err == nil || ref != "acme/tool#202" || !strings.Contains(err.Error(), "enrolling it failed") || !strings.Contains(err.Error(), "already enrolled") {
		t.Errorf("enroll failure: %s, %v", ref, err)
	}
}

// TestWrapUpRelease_OwnerOnly pins FR-006: only the owner opens a wrap-up
// epic, and a refusal that isn't GitHub's failure — a follower's call, a
// pull request or a closed issue named in the wrap list, a malformed case
// id — creates no GitHub state. Delete any covering check and its subtest
// fails, on the exact error or on calls the fake never should have seen.
func TestWrapUpRelease_OwnerOnly(t *testing.T) {
	// The follower shares the owner's state dir, so the flock the owner
	// took at New keeps it a follower, and the refusal names that owner's
	// pid — this process.
	t.Run("follower refused without a request", func(t *testing.T) {
		owner, g, cs := wrapUpDispatcher(t)
		follower, err := New(Options{Root: t.TempDir(), StateDir: owner.o().StateDir})
		if err != nil {
			t.Fatal(err)
		}
		defer follower.Close()
		// Recording seams, so a call that got past the owner gate leaves
		// evidence however far it reaches — and never a real gh login.
		var reads []string
		follower.ghREST = func(ctx context.Context, path string, out any) error {
			reads = append(reads, path)
			return g.rest(ctx, path, out)
		}
		follower.ghPost, follower.ghMutate = g.post, g.mutate
		_, err = follower.WrapUpRelease(context.Background(), cs.ID)
		want := fmt.Sprintf("another gh-hud owns dispatch (pid %d): dispatch from that one", os.Getpid())
		if !errors.Is(err, errFollower) || err.Error() != want {
			t.Fatalf("follower wrap-up: %v, want %q", err, want)
		}
		if len(reads) != 0 || len(g.posts) != 0 || len(g.muts) != 0 {
			t.Errorf("the follower's call used GitHub: reads %q, posts %q, mutations %q", reads, g.posts, g.muts)
		}
	})

	// A wrap list entry that isn't an open issue refuses the whole
	// wrap-up, naming the entry, before anything is posted.
	for _, c := range []struct {
		name string
		edit func(g *wrapGitHub)
		want string
	}{
		{"a pull request in the wrap list", func(g *wrapGitHub) {
			g.issues["repos/acme/tool/issues/15"] = `{"number": 15, "node_id": "PR_15", "state": "open", "pull_request": {"url": "x"}}`
		}, "can't wrap up: acme/tool#15 is a pull request; a wrap-up names the issues it closes"},
		{"a closed issue in the wrap list", func(g *wrapGitHub) {
			g.issues["repos/acme/tool/issues/12"] = `{"number": 12, "node_id": "I_12", "state": "closed"}`
		}, "can't wrap up: acme/tool#12 is closed already"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, g, cs := wrapUpDispatcher(t)
			c.edit(g)
			_, err := d.WrapUpRelease(context.Background(), cs.ID)
			if !errors.Is(err, ErrWrapUp) || err.Error() != c.want {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			if len(g.posts) != 0 || len(g.muts) != 0 || len(d.Epics()) != 0 {
				t.Errorf("the refusal created GitHub state: posts %q, mutations %q, epics %+v", g.posts, g.muts, d.Epics())
			}
		})
	}

	// A malformed case id is refused before any case lookup, so no
	// GitHub request and no write of any kind happens.
	t.Run("a bad case id", func(t *testing.T) {
		d, g, _ := wrapUpDispatcher(t)
		_, err := d.WrapUpRelease(context.Background(), "release_due|acme/tool|\n")
		if !errors.Is(err, ErrBadCaseID) {
			t.Fatalf("err = %v, want it to wrap ErrBadCaseID", err)
		}
		if !strings.Contains(err.Error(), "it has control characters in it") {
			t.Errorf("err = %v, want it to say why", err)
		}
		if len(g.posts) != 0 || len(g.muts) != 0 || len(d.Epics()) != 0 {
			t.Errorf("the refusal created GitHub state: posts %q, mutations %q, epics %+v", g.posts, g.muts, d.Epics())
		}
	})
}

// TestWrapUpRelease_InputValidation pins FR-008: the repo and tag a
// wrap-up builds its GitHub paths, issue titles and bodies from are
// bounded before any of that is built, and a bad one is refused — never
// normalized — with no GitHub request made at all. The supervisor's
// answer checks bound these values too, but a wrap-up relies on nothing
// upstream: both travel in through the releases snapshot and the
// persisted proposal, so the test doctors them after those checks
// passed, the shape a corrupted or version-skewed state presents. Each
// refusal names the value exactly as received, quoted, so whitespace and
// control characters stay visible.
func TestWrapUpRelease_InputValidation(t *testing.T) {
	for _, c := range []struct {
		name    string
		repo    string // doctored into the case; "" leaves acme/tool
		tag     string // doctored into the answer; "" leaves v1.3.0
		caseID  string // called with, instead of the case's own id
		want    error  // the sentinel the refusal wraps
		named   string // the value the refusal must name as received
		frag    string // the why the refusal must carry
		wantRef string // non-empty: the wrap-up succeeds with this ref
	}{
		{name: "traversal repo", repo: "../../etc", want: ErrWrapUp, named: "../../etc", frag: "isn't owner/name"},
		{name: "no name", repo: "acme/", want: ErrWrapUp, named: "acme/", frag: "isn't owner/name"},
		{name: "whitespace in the owner", repo: "a b/c", want: ErrWrapUp, named: "a b/c", frag: "isn't owner/name"},
		{name: "padded repo, not trimmed", repo: " acme/tool ", want: ErrWrapUp, named: " acme/tool ", frag: "isn't owner/name"},
		{name: "a control character in the repo", repo: "acme/to\x00ol", want: ErrWrapUp, named: "acme/to\x00ol", frag: "isn't owner/name"},
		{name: "a dot part", repo: "../etc", want: ErrWrapUp, named: "../etc", frag: "isn't owner/name"},
		{name: "a hyphen-led owner", repo: "-acme/tool", want: ErrWrapUp, named: "-acme/tool", frag: "isn't owner/name"},
		{name: "a hyphen-capped owner", repo: "acme-/tool", want: ErrWrapUp, named: "acme-/tool", frag: "isn't owner/name"},
		{name: "a percent in the name", repo: "acme/to%ol", want: ErrWrapUp, named: "acme/to%ol", frag: "isn't owner/name"},
		{name: "a second slash", repo: "a/b/c", want: ErrWrapUp, named: "a/b/c", frag: "isn't owner/name"},
		{name: "an overlong part", repo: strings.Repeat("a", 101) + "/tool", want: ErrWrapUp,
			named: strings.Repeat("a", 101) + "/tool", frag: "isn't owner/name"},
		{name: "a shell-riding tag", tag: "1.3.0; rm -rf /", want: ErrWrapUp, named: "1.3.0; rm -rf /", frag: "isn't a vX.Y.Z version"},
		{name: "a control character in the tag", tag: "v1.3.0\nrm -rf /", want: ErrWrapUp, named: "v1.3.0\nrm -rf /", frag: "isn't a vX.Y.Z version"},
		{name: "a tag past the length bound", tag: "v1.3.0+" + strings.Repeat("a", 60), want: ErrWrapUp,
			named: "v1.3.0+" + strings.Repeat("a", 60), frag: "the bound is 64"},
		{name: "a malformed case id", caseID: "release_due|x\n", want: ErrBadCaseID, named: "release_due|x\n", frag: "it has control characters in it"},
		{name: "a valid repo and tag", wantRef: "acme/tool#202"},
		{name: "build metadata is a tag", tag: "v1.3.0-alpha+build.1", wantRef: "acme/tool#202"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, g, cs := wrapUpDispatcher(t)
			// The recording rest seam: a refusal that still made a read
			// shows up here, not just as a changed error.
			var reads []string
			d.ghREST = func(ctx context.Context, path string, out any) error {
				reads = append(reads, path)
				return g.rest(ctx, path, out)
			}
			// Doctor what WrapUpRelease will read, under the lock, the
			// way a stored state the answer checks never saw would carry
			// it.
			d.mu.Lock()
			if c.repo != "" {
				rc := d.train.release[cs.ID]
				rc.Repo = c.repo
				d.train.release[cs.ID] = rc
			}
			if c.tag != "" {
				d.proposals[0].Decision.Actions[0].Tag = c.tag
			}
			d.resupLocked()
			d.mu.Unlock()
			id := cs.ID
			if c.caseID != "" {
				id = c.caseID
			}
			ref, err := d.WrapUpRelease(context.Background(), id)
			if c.wantRef != "" {
				if err != nil || ref != c.wantRef {
					t.Fatalf("wrap-up = %q, %v; want %s", ref, err, c.wantRef)
				}
				tag := c.tag
				if tag == "" {
					tag = "v1.3.0"
				}
				if len(g.posts) != 2 ||
					!strings.Contains(g.posts[0], `"title":"Cut release `+tag+` of acme/tool"`) ||
					!strings.Contains(g.posts[1], `"title":"Release acme/tool `+tag+`"`) {
					t.Errorf("posts = %q, want the piece and epic titled with %s", g.posts, tag)
				}
				return
			}
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want it to wrap %v", err, c.want)
			}
			if !strings.Contains(err.Error(), strconv.Quote(c.named)) {
				t.Errorf("err = %v, want it to name %q exactly as received", err, c.named)
			}
			if !strings.Contains(err.Error(), c.frag) {
				t.Errorf("err = %v, want it to say %q", err, c.frag)
			}
			if len(reads) != 0 || len(g.posts) != 0 || len(g.muts) != 0 || len(d.Epics()) != 0 {
				t.Errorf("the refusal used GitHub: reads %q, posts %q, mutations %q, epics %+v", reads, g.posts, g.muts, d.Epics())
			}
			// The refusal returned, so it holds no repo in flight.
			guarded := c.repo
			if guarded == "" {
				guarded = "acme/tool"
			}
			if wrapUpInFlight(d, guarded) {
				t.Errorf("the refused call left %s's in-flight marker set", guarded)
			}
		})
	}
}

// Approving a wrap-up epic's plan never starts the release piece, even
// when it's ready and its labels aren't known.
func TestWrapUpEpic_ReleasePieceNeverStarts(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Epics = config.EpicsConfig{MaxActive: 3, MaxRuns: 3}
	withEpic(d, time.Now().Add(-time.Hour), node(1, epic.NodeDone), node(2, epic.NodeReady))
	d.mu.Lock()
	d.epics[0].Release = &epic.Release{Repo: "acme/app", Tag: "v1.3.0", Piece: "acme/app#2"}
	d.mu.Unlock()
	r, ok := rowsByRef(d.Plan(nil, nil))["acme/app#2"]
	if !ok || r.Stage != (Stage{Kind: StageNeedsYou, Task: TaskIssue, Reason: "release: cut v1.3.0 from Cut Release…"}) {
		t.Errorf("release piece row = %+v", r)
	}
}

// Once the watcher sees the tag released, the release piece is closed
// with a link, once.
func TestWrapUpEpic_ClosesReleasePiece(t *testing.T) {
	d, src := releaseDispatcher(t, dueRepo())
	g := &wrapGitHub{issues: map[string]string{"repos/acme/tool/issues/201": openIssue(201)}}
	d.ghREST, d.ghMutate = g.rest, g.mutate
	d.mu.Lock()
	d.epics = []epic.Epic{{Ref: "acme/tool#202", State: epic.StateApproved, Release: &epic.Release{Repo: "acme/tool", Tag: "v1.3.0", Piece: "acme/tool#201"}}}
	d.mu.Unlock()

	// Before the release lands, the train's own pass starts no close.
	d.updateTrain(nil) // still v1.2.0
	d.mu.Lock()
	started, releasable := len(d.closingPiece), len(d.releasedPiecesLocked())
	d.mu.Unlock()
	g.mu.Lock()
	muts := len(g.muts)
	g.mu.Unlock()
	if started != 0 || releasable != 0 || muts != 0 {
		t.Fatalf("closed before the release: started=%d releasable=%d muts=%d", started, releasable, muts)
	}

	released := dueRepo()
	released.Latest, released.ReleaseURL = "v1.3.0", "https://github.com/acme/tool/releases/tag/v1.3.0"
	src.mu.Lock()
	src.snap.Repos = []releases.Repo{released}
	src.mu.Unlock()

	// The train's pass closes the piece, and a second pass before the
	// first close finishes starts no second one: hold the fake so the
	// close can do nothing yet.
	g.mu.Lock()
	d.updateTrain(nil)
	d.updateTrain(nil)
	d.mu.Lock()
	started = len(d.closingPiece)
	d.mu.Unlock()
	g.mu.Unlock()
	if started != 1 {
		t.Fatalf("two passes started %d closes, want 1", started)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !d.Epics()[0].Release.Released {
		time.Sleep(10 * time.Millisecond)
	}
	if !d.Epics()[0].Release.Released {
		t.Fatal("never marked released")
	}
	want := []string{
		`addComment {"body":"Released v1.3.0: https://github.com/acme/tool/releases/tag/v1.3.0","id":"I_201"}`,
		`closeIssue {"id":"I_201"}`,
	}
	g.mu.Lock()
	got := slices.Clone(g.muts)
	g.mu.Unlock()
	if !slices.Equal(got, want) {
		t.Errorf("mutations = %q", got)
	}
	// Released once, the piece leaves the closing set and no later
	// pass closes it again or starts a new close.
	d.mu.Lock()
	releasable = len(d.releasedPiecesLocked())
	closing := len(d.closingPiece)
	d.mu.Unlock()
	d.updateTrain(nil)
	d.mu.Lock()
	started = len(d.closingPiece)
	d.mu.Unlock()
	g.mu.Lock()
	again := len(g.muts)
	g.mu.Unlock()
	if releasable != 0 || closing != 0 || started != 0 || again != len(want) {
		t.Errorf("after release: releasable=%d closing=%d started=%d muts=%d", releasable, closing, started, again)
	}
}

// Whatever breaks while closing a landed release piece, the piece stays
// open and noted, and the epic isn't marked released.
func TestWrapUpEpic_CloseReleasePieceFailsSoft(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(g *wrapGitHub)
		note string
		muts int
		done bool
		said bool // the comment is recorded as posted
	}{
		{"closed by hand", func(g *wrapGitHub) {
			g.issues["repos/acme/tool/issues/201"] = `{"number": 201, "node_id": "I_201", "state": "closed"}`
		}, "landed: closed acme/tool#201, so acme/tool#202 can finish", 0, true, false},
		{"unreadable piece", func(g *wrapGitHub) {
			delete(g.issues, "repos/acme/tool/issues/201")
		}, "landed, but closing acme/tool#201 failed", 0, false, false},
		{"comment fails", func(g *wrapGitHub) { g.failOn = "addComment" },
			"landed, but closing acme/tool#201 failed", 1, false, false},
		{"close fails", func(g *wrapGitHub) { g.failOn = "closeIssue" },
			"landed, but closing acme/tool#201 failed", 2, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, _ := releaseDispatcher(t, dueRepo())
			g := &wrapGitHub{issues: map[string]string{"repos/acme/tool/issues/201": openIssue(201)}}
			d.ghREST, d.ghMutate = g.rest, g.mutate
			c.edit(g)
			rel := epic.Release{Repo: "acme/tool", Tag: "v1.3.0", Piece: "acme/tool#201"}
			d.mu.Lock()
			d.epics = []epic.Epic{{Ref: "acme/tool#202", State: epic.StateApproved, Release: &rel}}
			before := len(d.supNotes)
			d.mu.Unlock()
			d.closeReleasePiece("acme/tool#202", rel, releases.Repo{Repo: "acme/tool", Latest: "v1.3.0", ReleaseURL: "https://github.com/acme/tool/releases/tag/v1.3.0"})
			d.mu.Lock()
			notes := slices.Clone(d.supNotes[before:])
			done, said := d.epics[0].Release.Released, d.epics[0].Release.Commented
			d.mu.Unlock()
			g.mu.Lock()
			muts := len(g.muts)
			g.mu.Unlock()
			if done != c.done {
				t.Errorf("released = %v, want %v", done, c.done)
			}
			if said != c.said {
				t.Errorf("commented = %v, want %v", said, c.said)
			}
			if len(notes) != 1 || !strings.Contains(notes[0], c.note) {
				t.Errorf("notes = %q, want %q", notes, c.note)
			}
			if muts != c.muts {
				t.Errorf("mutations = %d, want %d", muts, c.muts)
			}
		})
	}
}

// When the close fails after the comment posted, the comment is recorded
// and every later pass only closes: the piece never gets the same public
// comment twice (#633).
func TestWrapUpEpic_CloseRetryDoesNotCommentAgain(t *testing.T) {
	released := dueRepo()
	released.Latest, released.ReleaseURL = "v1.3.0", "https://github.com/acme/tool/releases/tag/v1.3.0"
	d, _ := releaseDispatcher(t, released)
	g := &wrapGitHub{issues: map[string]string{"repos/acme/tool/issues/201": openIssue(201)}, failOn: "closeIssue"}
	d.ghREST, d.ghMutate = g.rest, g.mutate
	d.mu.Lock()
	d.epics = []epic.Epic{{Ref: "acme/tool#202", State: epic.StateApproved, Release: &epic.Release{Repo: "acme/tool", Tag: "v1.3.0", Piece: "acme/tool#201"}}}
	d.mu.Unlock()

	// pass runs the train's pass and waits for the close it starts.
	pass := func() {
		t.Helper()
		d.updateTrain(nil)
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			d.mu.Lock()
			closing := len(d.closingPiece)
			d.mu.Unlock()
			if closing == 0 {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("the close never finished")
	}
	pass()
	pass() // the close fails again
	if rel := d.Epics()[0].Release; rel.Released || !rel.Commented {
		t.Fatalf("after failed closes: %+v, want commented, not released", rel)
	}
	data, err := os.ReadFile(filepath.Join(d.o().StateDir, epicsName))
	if err != nil || !strings.Contains(string(data), `"commented": true`) {
		t.Errorf("saved epics don't record the comment: %v\n%s", err, data)
	}

	g.mu.Lock()
	g.failOn = ""
	g.mu.Unlock()
	pass()
	if rel := d.Epics()[0].Release; !rel.Released {
		t.Fatalf("after the close worked: %+v, want released", rel)
	}
	want := []string{
		`addComment {"body":"Released v1.3.0: https://github.com/acme/tool/releases/tag/v1.3.0","id":"I_201"}`,
		`closeIssue {"id":"I_201"}`,
		`closeIssue {"id":"I_201"}`,
		`closeIssue {"id":"I_201"}`,
	}
	g.mu.Lock()
	got := slices.Clone(g.muts)
	g.mu.Unlock()
	if !slices.Equal(got, want) {
		t.Errorf("mutations = %q, want one comment then closes", got)
	}
}

// A release piece that isn't an issue in the epic's repo (a broken or
// tampered epics.json) is never read or closed, and says why (#634).
func TestWrapUpEpic_MalformedReleasePieceFailsClosed(t *testing.T) {
	for _, piece := range []string{"acme/tool#0", "acme/tool", "acme/other#201", "#201", ""} {
		t.Run(piece, func(t *testing.T) {
			d, _ := releaseDispatcher(t, dueRepo())
			g := &wrapGitHub{issues: map[string]string{
				"repos/acme/tool/issues/0":    openIssue(0),
				"repos/acme/other/issues/201": openIssue(201),
			}}
			d.ghREST, d.ghMutate = g.rest, g.mutate
			rel := epic.Release{Repo: "acme/tool", Tag: "v1.3.0", Piece: piece}
			d.mu.Lock()
			d.epics = []epic.Epic{{Ref: "acme/tool#202", State: epic.StateApproved, Release: &rel}}
			before := len(d.supNotes)
			d.mu.Unlock()
			d.closeReleasePiece("acme/tool#202", rel, releases.Repo{Repo: "acme/tool", Latest: "v1.3.0"})
			d.mu.Lock()
			notes := slices.Clone(d.supNotes[before:])
			done := d.epics[0].Release.Released
			d.mu.Unlock()
			g.mu.Lock()
			muts := len(g.muts)
			g.mu.Unlock()
			if done || muts != 0 || len(notes) != 1 || !strings.Contains(notes[0], "isn't an issue in acme/tool") {
				t.Errorf("released=%v muts=%d notes=%q", done, muts, notes)
			}
		})
	}
}

// countingRelSrc hands out first on the first read and then on every
// later one, counting reads.
type countingRelSrc struct {
	mu           sync.Mutex
	first, later releases.Snapshot
	reads        int
}

func (s *countingRelSrc) Snapshot() releases.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	if s.reads == 1 {
		return s.first
	}
	return s.later
}

// A pass reads the snapshot once: a publish between reads can't hand the
// close a repo it didn't release, which commented "Released ." (#635). A
// pass with no wrap-up epic doesn't read it at all.
func TestWrapUpEpic_ClosePassReadsSnapshotOnce(t *testing.T) {
	released := dueRepo()
	released.Latest, released.ReleaseURL = "v1.3.0", "https://github.com/acme/tool/releases/tag/v1.3.0"
	d, _ := releaseDispatcher(t, released)
	g := &wrapGitHub{issues: map[string]string{"repos/acme/tool/issues/201": openIssue(201)}}
	d.ghREST, d.ghMutate = g.rest, g.mutate

	src := &countingRelSrc{first: releases.Snapshot{Repos: []releases.Repo{released}}}
	d.mu.Lock()
	d.relSrc = src
	d.closeReleasedPiecesLocked() // no epics
	d.mu.Unlock()
	src.mu.Lock()
	reads := src.reads
	src.mu.Unlock()
	if reads != 0 {
		t.Errorf("a pass with no wrap-up epic read the snapshot %d times", reads)
	}

	d.mu.Lock()
	d.epics = []epic.Epic{{Ref: "acme/tool#202", State: epic.StateApproved, Release: &epic.Release{Repo: "acme/tool", Tag: "v1.3.0", Piece: "acme/tool#201"}}}
	d.closeReleasedPiecesLocked()
	d.mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !d.Epics()[0].Release.Released {
		time.Sleep(10 * time.Millisecond)
	}
	src.mu.Lock()
	reads = src.reads
	src.mu.Unlock()
	g.mu.Lock()
	got := slices.Clone(g.muts)
	g.mu.Unlock()
	if reads != 1 || len(got) == 0 || got[0] != `addComment {"body":"Released v1.3.0: https://github.com/acme/tool/releases/tag/v1.3.0","id":"I_201"}` {
		t.Errorf("reads=%d mutations=%q", reads, got)
	}
}

// wrapUpSeedIssue is one issue as GitHub lists it among a repo's open
// issues.
func wrapUpSeedIssue(n int, title, login string) string {
	return fmt.Sprintf(`{"number": %d, "node_id": "I_%d", "state": "open", "title": %q, "user": {"login": %q}}`, n, n, title, login)
}

// wrapUpPage is one page of a repo's open-issue listing.
func wrapUpPage(entries ...string) string {
	return "[" + strings.Join(entries, ",") + "]"
}

// wrapUpListPath is the listing path the detection lookup reads for
// acme/tool, the repo every wrap-up test drives.
func wrapUpListPath(page int) string {
	return fmt.Sprintf("repos/acme/tool/issues?state=open&per_page=%d&page=%d", wrapUpScanPageSize, page)
}

// TestWrapUpRelease_Detection pins FR-003's detection contract: before each
// of the two deterministic-title posts, WrapUpRelease looks through the
// repo's open issues for one an earlier attempt already opened — authored by
// the login the rest seam authenticates as, exactly titled, open — and
// reuses it instead of posting a duplicate.
func TestWrapUpRelease_Detection(t *testing.T) {
	const pieceTitle = "Cut release v1.3.0 of acme/tool"

	t.Run("reuses an open owner-authored piece", func(t *testing.T) {
		d, g, cs := wrapUpDispatcher(t)
		g.issues[wrapUpListPath(1)] = wrapUpPage(wrapUpSeedIssue(301, pieceTitle, "you"))
		ref, err := d.WrapUpRelease(context.Background(), cs.ID)
		if err != nil {
			t.Fatal(err)
		}
		// The piece post is skipped, so the epic is the only post, #201.
		if ref != "acme/tool#201" {
			t.Errorf("epic = %s", ref)
		}
		if len(g.posts) != 1 || !strings.Contains(g.posts[0], `"title":"Release acme/tool v1.3.0"`) {
			t.Errorf("posts = %q, want the epic alone", g.posts)
		}
		// The reused ref carries into the epic's task list…
		if !strings.Contains(g.posts[0], `- [ ] #12\n- [ ] #15\n- [ ] #301\n`) {
			t.Errorf("epic body carries the reused ref wrong: %s", g.posts[0])
		}
		// …into the wiring (sub-issues of the epic, blocked-by edges on the
		// piece)…
		want := []string{
			`addSubIssue {"child":"I_12","parent":"I_201"}`,
			`addSubIssue {"child":"I_15","parent":"I_201"}`,
			`addSubIssue {"child":"I_301","parent":"I_201"}`,
			`addBlockedBy {"blocking":"I_12","issue":"I_301"}`,
			`addBlockedBy {"blocking":"I_15","issue":"I_301"}`,
		}
		if !slices.Equal(g.muts, want) {
			t.Errorf("mutations = %q", g.muts)
		}
		// …and into enrollment.
		es := d.Epics()
		if len(es) != 1 || es[0].Ref != ref || es[0].Release == nil ||
			*es[0].Release != (epic.Release{Repo: "acme/tool", Tag: "v1.3.0", Piece: "acme/tool#301"}) {
			t.Errorf("epics = %+v, want the reused piece enrolled", es)
		}
	})

	t.Run("no match posts a fresh piece and epic", func(t *testing.T) {
		d, g, cs := wrapUpDispatcher(t)
		ref, err := d.WrapUpRelease(context.Background(), cs.ID)
		if err != nil {
			t.Fatal(err)
		}
		if ref != "acme/tool#202" {
			t.Errorf("epic = %s", ref)
		}
		if len(g.posts) != 2 ||
			!strings.Contains(g.posts[0], `"title":"`+pieceTitle+`"`) ||
			!strings.Contains(g.posts[1], `"title":"Release acme/tool v1.3.0"`) {
			t.Errorf("posts = %q, want a fresh piece then a fresh epic", g.posts)
		}
		if es := d.Epics(); len(es) != 1 || es[0].Release == nil || es[0].Release.Piece != "acme/tool#201" {
			t.Errorf("epics = %+v, want the posted piece enrolled", es)
		}
	})

	t.Run("an alien same-titled issue is never reused", func(t *testing.T) {
		d, g, cs := wrapUpDispatcher(t)
		g.issues[wrapUpListPath(1)] = wrapUpPage(
			wrapUpSeedIssue(301, pieceTitle, "someone-else"),
			wrapUpSeedIssue(302, "Release acme/tool v1.3.0", "someone-else"),
		)
		ref, err := d.WrapUpRelease(context.Background(), cs.ID)
		if err != nil {
			t.Fatal(err)
		}
		// gh-hud posts its own piece and epic anyway.
		if ref != "acme/tool#202" {
			t.Errorf("epic = %s", ref)
		}
		if len(g.posts) != 2 ||
			!strings.Contains(g.posts[0], `"title":"`+pieceTitle+`"`) ||
			!strings.Contains(g.posts[1], `"title":"Release acme/tool v1.3.0"`) {
			t.Errorf("posts = %q, want gh-hud's own piece and epic", g.posts)
		}
		want := []string{
			`addSubIssue {"child":"I_12","parent":"I_202"}`,
			`addSubIssue {"child":"I_15","parent":"I_202"}`,
			`addSubIssue {"child":"I_201","parent":"I_202"}`,
			`addBlockedBy {"blocking":"I_12","issue":"I_201"}`,
			`addBlockedBy {"blocking":"I_15","issue":"I_201"}`,
		}
		if !slices.Equal(g.muts, want) {
			t.Errorf("mutations = %q, want only gh-hud's own issues wired", g.muts)
		}
		for _, m := range g.muts {
			if strings.Contains(m, "I_301") || strings.Contains(m, "I_302") {
				t.Errorf("the alien issue was enrolled: %s", m)
			}
		}
		if es := d.Epics(); len(es) != 1 || es[0].Release == nil || es[0].Release.Piece != "acme/tool#201" {
			t.Errorf("epics = %+v, want gh-hud's own piece enrolled", es)
		}
	})

	// Every way detection itself can refuse: the attempt fails closed and
	// posts nothing.
	for _, c := range []struct {
		name string
		edit func(g *wrapGitHub)
		want []string
	}{
		{"two owner-authored matches", func(g *wrapGitHub) {
			g.issues[wrapUpListPath(1)] = wrapUpPage(
				wrapUpSeedIssue(301, pieceTitle, "you"),
				wrapUpSeedIssue(302, pieceTitle, "you"))
		}, []string{"more than one open issue of yours titled", "acme/tool#301", "acme/tool#302"}},
		{"a failed lookup", func(g *wrapGitHub) {
			delete(g.issues, wrapUpListPath(1))
		}, []string{"looking for an open issue titled"}},
		{"an unreadable identity", func(g *wrapGitHub) {
			delete(g.issues, "user")
		}, []string{"reading the login the GitHub token belongs to"}},
		{"an unnamed identity", func(g *wrapGitHub) {
			g.issues["user"] = `{"login": ""}`
		}, []string{"GitHub names no login for the token in use"}},
		{"more open issues than the scan's cap", func(g *wrapGitHub) {
			var page []string
			for i := range wrapUpScanPageSize {
				page = append(page, wrapUpSeedIssue(1000+i, fmt.Sprintf("chore %d", i), "you"))
			}
			body := wrapUpPage(page...)
			for p := 1; p <= wrapUpScanMaxPages; p++ {
				g.issues[wrapUpListPath(p)] = body
			}
		}, []string{"more open issues than the 1000 a wrap-up looks through", pieceTitle}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, g, cs := wrapUpDispatcher(t)
			c.edit(g)
			_, err := d.WrapUpRelease(context.Background(), cs.ID)
			if !errors.Is(err, ErrWrapUp) {
				t.Fatalf("err = %v, want a wrap-up refusal", err)
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("err = %v, want it to name %q", err, w)
				}
			}
			if len(g.posts) != 0 || len(d.Epics()) != 0 {
				t.Errorf("the refusal made something: %q %+v", g.posts, d.Epics())
			}
		})
	}
}

// TestWrapUpRelease_RetryReusesPiece pins FR-003's retry contract: an
// attempt that posts the piece but fails before the epic leaves the piece
// open on GitHub, and the next attempt — a retry, a restarted hub, or one
// that hits a wiring failure — finds and reuses that orphan instead of
// posting a duplicate of it.
func TestWrapUpRelease_RetryReusesPiece(t *testing.T) {
	const pieceTitle = "Cut release v1.3.0 of acme/tool"
	// piecePosts counts the posts that would create an issue with the piece
	// title: however long the dance, exactly one may ever exist.
	piecePosts := func(posts []string) int {
		n := 0
		for _, p := range posts {
			if strings.Contains(p, `"title":"`+pieceTitle+`"`) {
				n++
			}
		}
		return n
	}
	// orphanThePiece runs an attempt whose epic post fails, leaving the
	// piece open, then makes GitHub's listing show it: the state a retry
	// picks up from.
	orphanThePiece := func(t *testing.T, d *Dispatcher, g *wrapGitHub, cs Case) {
		t.Helper()
		g.failOn = "repos/acme/tool/issues" // the second post to the path fails
		_, err := d.WrapUpRelease(context.Background(), cs.ID)
		if err == nil || !strings.Contains(err.Error(), "opening the epic failed") || !strings.Contains(err.Error(), "acme/tool#201") {
			t.Fatalf("orphaning attempt: %v, want it to name the piece it opened", err)
		}
		g.issues[wrapUpListPath(1)] = wrapUpPage(wrapUpSeedIssue(201, pieceTitle, "you"))
	}

	// A retry in the same process: the piece is reused, the epic opens and
	// enrolls, and the piece is never posted, labeled, or commented on a
	// second time.
	d, g, cs := wrapUpDispatcher(t)
	orphanThePiece(t, d, g, cs)
	g.failOn = ""
	ref, err := d.WrapUpRelease(context.Background(), cs.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ref != "acme/tool#202" {
		t.Errorf("retry epic = %s", ref)
	}
	if n := piecePosts(g.posts); n != 1 {
		t.Errorf("%d posts create the piece, want exactly one: %q", n, g.posts)
	}
	// Three posts in all: the orphaning piece, the epic post that failed
	// (the fake records it before failing), and the retry's epic.
	if len(g.posts) != 3 || !strings.Contains(g.posts[2], `"title":"Release acme/tool v1.3.0"`) {
		t.Errorf("posts = %q, want the piece, the failed epic, and the retry's epic", g.posts)
	}
	labels := 0
	for _, p := range g.posts {
		if strings.Contains(p, `"labels[]":"human-gate"`) {
			labels++
		}
	}
	if labels != 1 {
		t.Errorf("%d posts apply the human-gate label, want the fresh piece's one only", labels)
	}
	for _, m := range g.muts {
		if strings.Contains(m, "addComment") {
			t.Errorf("the reused piece was commented on: %s", m)
		}
	}
	want := []string{
		`addSubIssue {"child":"I_12","parent":"I_202"}`,
		`addSubIssue {"child":"I_15","parent":"I_202"}`,
		`addSubIssue {"child":"I_201","parent":"I_202"}`,
		`addBlockedBy {"blocking":"I_12","issue":"I_201"}`,
		`addBlockedBy {"blocking":"I_15","issue":"I_201"}`,
	}
	if !slices.Equal(g.muts, want) {
		t.Errorf("mutations = %q, want the retry wiring the reused piece into #202", g.muts)
	}
	if es := d.Epics(); len(es) != 1 || es[0].Ref != ref || es[0].Release == nil ||
		*es[0].Release != (epic.Release{Repo: "acme/tool", Tag: "v1.3.0", Piece: "acme/tool#201"}) {
		t.Errorf("epics = %+v, want the orphan enrolled as the piece", es)
	}

	// The restart shape: the hub's memory is empty, the GitHub the orphan
	// lives on is not. A fresh dispatcher reading the same GitHub reuses
	// the orphan — detection is a stateless lookup, so it reconciles a
	// restart as well as a retry.
	d2, g2, cs2 := wrapUpDispatcher(t)
	orphanThePiece(t, d2, g2, cs2)
	if len(d2.Epics()) != 0 {
		t.Fatalf("pre-restart epics = %+v, want nothing enrolled", d2.Epics())
	}
	g2.failOn = ""
	restarted, _, rcs := wrapUpDispatcher(t)                                             // a new process: empty memory, its own cases
	restarted.ghREST, restarted.ghPost, restarted.ghMutate = g2.rest, g2.post, g2.mutate // the same GitHub
	ref, err = restarted.WrapUpRelease(context.Background(), rcs.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ref != "acme/tool#202" {
		t.Errorf("restarted epic = %s", ref)
	}
	if n := piecePosts(g2.posts); n != 1 {
		t.Errorf("%d posts create the piece across the restart, want exactly one: %q", n, g2.posts)
	}
	// The failed epic post is recorded too, so three posts span the restart.
	if len(g2.posts) != 3 || !strings.Contains(g2.posts[2], `"title":"Release acme/tool v1.3.0"`) {
		t.Errorf("posts = %q, want the pre-restart piece and failed epic, then the restarted epic", g2.posts)
	}
	if es := restarted.Epics(); len(es) != 1 || es[0].Release == nil || es[0].Release.Piece != "acme/tool#201" {
		t.Errorf("restarted epics = %+v, want the orphan as the piece", es)
	}

	// A wiring failure on the retry: the piece is reused, the epic opens
	// and enrolls, and the error names what completed and what to finish by
	// hand — the retry reconciled from the orphan, and the owner can too.
	d3, g3, cs3 := wrapUpDispatcher(t)
	orphanThePiece(t, d3, g3, cs3)
	g3.failOn = "addBlockedBy"
	ref, err = d3.WrapUpRelease(context.Background(), cs3.ID)
	if err == nil || ref != "acme/tool#202" {
		t.Fatalf("wiring-failed retry: %s, %v", ref, err)
	}
	if !strings.Contains(err.Error(), "opened and enrolled acme/tool#202") ||
		!strings.Contains(err.Error(), "marking #201 blocked by #12 failed") {
		t.Errorf("err = %v, want it to name what completed and what failed", err)
	}
	if n := piecePosts(g3.posts); n != 1 {
		t.Errorf("%d posts create the piece, want exactly one: %q", n, g3.posts)
	}
	for _, m := range g3.muts {
		if strings.Contains(m, "addComment") {
			t.Errorf("the reused piece was commented on: %s", m)
		}
	}
	if es := d3.Epics(); len(es) != 1 || es[0].Release == nil || es[0].Release.Piece != "acme/tool#201" {
		t.Errorf("epics = %+v, want the orphan enrolled despite the wiring failure", es)
	}
}
