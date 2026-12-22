package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/nameguard"
	"github.com/jflowers/gh-hud/internal/releases"
)

// wrapGitHub stands in for GitHub when opening a wrap-up epic: issues to
// read, the REST posts and the mutations it makes.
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

// wrapUpDispatcher has a release_due case for acme/tool answered with
// "wrap up #12 and #15 first", and a fake GitHub.
func wrapUpDispatcher(t *testing.T) (*Dispatcher, *wrapGitHub, Case) {
	t.Helper()
	d, _ := releaseDispatcher(t, dueRepo())
	d.opts.HumanGate = "human-gate"
	g := &wrapGitHub{issues: map[string]string{
		"repos/acme/tool/issues/12": openIssue(12),
		"repos/acme/tool/issues/15": openIssue(15),
	}}
	d.ghREST, d.ghPost, d.ghMutate = g.rest, g.post, g.mutate
	c := releaseCases(d)[0]
	d.mu.Lock()
	rc := d.train.release[c.ID]
	d.mu.Unlock()
	dec, err := releaseAnswer{Kind: "wrap_up", Issues: []int{12, 15}, Summary: "they finish sync"}.decision(c, rc)
	if err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	d.proposals = append(d.proposals, Proposal{ID: "p1", Decision: dec, Status: ProposalApplied, Created: time.Now()})
	d.resupLocked()
	d.mu.Unlock()
	return d, g, releaseCases(d)[0]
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
// writing to GitHub is refused, and a call that failed doesn't block the
// next one.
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
	if _, err := d.WrapUpRelease(context.Background(), c.ID); !errors.Is(err, ErrWrapUp) || !strings.Contains(err.Error(), "is being opened") {
		t.Errorf("second call while the first runs: %v", err)
	}
	close(release)
	if err := <-done; err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("first call: %v, want its read error", err)
	}
	if len(g.posts) != 0 {
		t.Errorf("opened %q", g.posts)
	}
	if ref, err := d.WrapUpRelease(context.Background(), c.ID); err != nil || ref != "acme/tool#202" {
		t.Errorf("after the failed call: %q, %v", ref, err)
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
