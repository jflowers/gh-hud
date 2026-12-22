package dispatch

// Wrap-up epics (#558, slice 3 of #548). When the supervisor answers a
// release_due case with "wrap up first", its wrap_up action names the open
// issues to finish and the tag they lead to. Wrap Up First… (yours, never
// a case action) turns that into an epic gh-hud opens and enrolls:
//
//   - a release piece, "Cut release <tag> of <repo>", carrying the
//     human-gate label and blocked by each wrap-up issue;
//   - the tracking issue, "Release <repo> <tag>", whose body is a task
//     list of the wrap-up issues and the release piece, all of them its
//     sub-issues, so the plan comes from that structure without the
//     planner.
//
// The plan waits for your approval like any epic's. Approving it starts
// the wrap-up issues; the release piece never gets an agent (its plan row
// says to cut it, epic_run.go). You cut the release from Cut Release…, and
// once the Releases watcher sees the tag (or a later one) released, gh-hud
// closes the release piece and the epic finishes as usual.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/releases"
)

const (
	// wrapUpTimeout bounds opening a wrap-up epic on GitHub.
	wrapUpTimeout = 2 * time.Minute

	addBlockedByMutation = `mutation($issue: ID!, $blocking: ID!) {
  addBlockedBy(input: {issueId: $issue, blockingIssueId: $blocking}) { issue { id } } }`
)

// ErrWrapUp refuses a wrap-up that doesn't fit the case as it stands.
var ErrWrapUp = errors.New("can't wrap up")

// ghIssue is what opening a wrap-up epic reads of, or gets back for, an
// issue.
type ghIssue struct {
	Number      int    `json:"number"`
	NodeID      string `json:"node_id"`
	State       string `json:"state"`
	Title       string `json:"title"`
	PullRequest *struct {
		URL string `json:"url"`
	} `json:"pull_request"`
}

// post is a REST POST with form fields (a hook for tests).
func (d *Dispatcher) post(ctx context.Context, path string, fields map[string]string, out any) error {
	if d.ghPost != nil {
		return d.ghPost(ctx, path, fields, out)
	}
	return ghClient().PostFields(ctx, path, fields, out)
}

// wrapUpAction is the case's wrap_up action, if its answer has one.
func wrapUpAction(c Case) (CaseAction, bool) {
	if c.Kind != CaseReleaseDue || c.Decision == nil {
		return CaseAction{}, false
	}
	for _, a := range c.Decision.Actions {
		if a.Kind == CaseActionWrapUp {
			return a, true
		}
	}
	return CaseAction{}, false
}

// WrapUpRelease opens and enrolls the wrap-up epic a release_due case's
// answer proposes, and returns its ref. Only the owner calls it (the hub
// refuses the agent token): it opens issues on GitHub as you.
func (d *Dispatcher) WrapUpRelease(ctx context.Context, caseID string) (string, error) {
	if !d.owns() {
		return "", d.followerErr()
	}
	if err := CheckCaseID(caseID); err != nil {
		return "", err
	}
	c, ok := caseByID(d.Cases(), caseID)
	if !ok {
		return "", fmt.Errorf("%w: %s isn't an open case", ErrWrapUp, caseID)
	}
	act, ok := wrapUpAction(c)
	if !ok {
		return "", fmt.Errorf("%w: %s's answer proposes no wrap-up", ErrWrapUp, caseID)
	}
	repo := c.Repo
	d.mu.Lock()
	busy := slices.ContainsFunc(d.epics, func(e epic.Epic) bool {
		return e.Release != nil && e.Release.Repo == repo && e.State != epic.StateClosed
	})
	opening := d.wrappingUp[repo]
	if !busy && !opening {
		// Held until the epic is enrolled with its release, when the check
		// above sees it: a second call meanwhile would open another.
		if d.wrappingUp == nil {
			d.wrappingUp = map[string]bool{}
		}
		d.wrappingUp[repo] = true
	}
	d.mu.Unlock()
	switch {
	case busy:
		return "", fmt.Errorf("%w: %s already has an open wrap-up epic", ErrWrapUp, repo)
	case opening:
		return "", fmt.Errorf("%w: %s's wrap-up epic is being opened", ErrWrapUp, repo)
	}
	defer func() {
		d.mu.Lock()
		delete(d.wrappingUp, repo)
		d.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), wrapUpTimeout)
	defer cancel()
	// The wrap-up issues, as GitHub has them now.
	pieces := make([]ghIssue, 0, len(act.PRNumbers))
	for _, n := range act.PRNumbers {
		var iss ghIssue
		if err := d.rest(ctx, fmt.Sprintf("repos/%s/issues/%d", repo, n), &iss); err != nil {
			return "", fmt.Errorf("reading %s#%d: %w", repo, n, err)
		}
		switch {
		case iss.PullRequest != nil:
			return "", fmt.Errorf("%w: %s#%d is a pull request; a wrap-up names the issues it closes", ErrWrapUp, repo, n)
		case iss.State != "open":
			return "", fmt.Errorf("%w: %s#%d is closed already", ErrWrapUp, repo, n)
		}
		pieces = append(pieces, iss)
	}

	var rel ghIssue
	// Neither body names this tool: a guarded org's repos must never see
	// it (nameguard), and PostFields would refuse the write.
	relBody := fmt.Sprintf("Cut %s of %s once the rest of its wrap-up is done.\n\n"+
		"A person cuts this release; no agent works on this issue. It closes once %s is released.", act.Tag, repo, act.Tag)
	fields := map[string]string{"title": fmt.Sprintf("Cut release %s of %s", act.Tag, repo), "body": relBody}
	if g := d.o().HumanGate; g != "" {
		fields["labels[]"] = g // a person's piece, on GitHub too
	}
	if err := d.post(ctx, "repos/"+repo+"/issues", fields, &rel); err != nil {
		return "", fmt.Errorf("opening the release piece: %w", err)
	}
	relRef := epic.Ref(repo, rel.Number)

	var body strings.Builder
	fmt.Fprintf(&body, "Wrap up these, then release %s %s.\n\n", repo, act.Tag)
	for _, p := range pieces {
		fmt.Fprintf(&body, "- [ ] #%d\n", p.Number)
	}
	fmt.Fprintf(&body, "- [ ] #%d\n\nOpened from the supervisor's answer to a due release, at the owner's go-ahead.", rel.Number)
	var ep ghIssue
	if err := d.post(ctx, "repos/"+repo+"/issues", map[string]string{
		"title": fmt.Sprintf("Release %s %s", repo, act.Tag), "body": body.String(),
	}, &ep); err != nil {
		return "", fmt.Errorf("opened %s, but opening the epic failed: %w", relRef, err)
	}
	epRef := epic.Ref(repo, ep.Number)

	var notes []string
	for _, p := range append(slices.Clone(pieces), rel) {
		if err := d.mutate(ctx, addSubIssueMutation, map[string]any{"parent": ep.NodeID, "child": p.NodeID}, nil); err != nil {
			notes = append(notes, fmt.Sprintf("adding #%d as a sub-issue failed (add it by hand): %v", p.Number, err))
		}
	}
	for _, p := range pieces {
		if err := d.mutate(ctx, addBlockedByMutation, map[string]any{"issue": rel.NodeID, "blocking": p.NodeID}, nil); err != nil {
			notes = append(notes, fmt.Sprintf("marking #%d blocked by #%d failed: %v", rel.Number, p.Number, err))
		}
	}

	if _, err := d.EnrollEpic(epRef); err != nil {
		return epRef, fmt.Errorf("opened %s, but enrolling it failed: %w", epRef, err)
	}
	d.mu.Lock()
	if i := slices.IndexFunc(d.epics, func(e epic.Epic) bool { return e.Ref == epRef }); i >= 0 {
		d.epics[i].Release = &epic.Release{Repo: repo, Tag: act.Tag, Piece: relRef}
		d.saveEpicsLocked()
	}
	d.mu.Unlock()
	if len(notes) > 0 {
		return epRef, fmt.Errorf("opened and enrolled %s, but: %s", epRef, strings.Join(notes, "; "))
	}
	return epRef, nil
}

// releasedPiece is a wrap-up epic whose release landed, by index, with the
// repo as the snapshot that showed it.
type releasedPiece struct {
	epic int
	repo releases.Repo
}

// releasedPiecesLocked are the wrap-up epics whose release landed but whose
// release piece gh-hud hasn't closed yet. It reads the snapshot once, so
// each piece's repo is the one that showed its tag, never a later
// publish's (#635). Caller holds d.mu.
func (d *Dispatcher) releasedPiecesLocked() []releasedPiece {
	if d.relSrc == nil || !slices.ContainsFunc(d.epics, func(e epic.Epic) bool { return e.Release != nil }) {
		return nil
	}
	latest := map[string]releases.Repo{}
	for _, r := range d.relSrc.Snapshot().Repos {
		latest[r.Repo] = r
	}
	var out []releasedPiece
	for i, e := range d.epics {
		rel := e.Release
		if rel == nil || rel.Released || e.State == epic.StateClosed || d.closingPiece[rel.Piece] {
			continue
		}
		r, ok := latest[rel.Repo]
		if !ok || r.Latest == "" || !semver.IsValid(r.Latest) || semver.Compare(r.Latest, rel.Tag) < 0 {
			continue
		}
		out = append(out, releasedPiece{epic: i, repo: r})
	}
	return out
}

// closeReleasedPiecesLocked closes the release piece of each wrap-up epic
// whose release landed, once, in the background. Owner only; caller holds
// d.mu.
func (d *Dispatcher) closeReleasedPiecesLocked() {
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		return
	}
	for _, p := range d.releasedPiecesLocked() {
		e := d.epics[p.epic]
		if d.closingPiece == nil {
			d.closingPiece = map[string]bool{}
		}
		d.closingPiece[e.Release.Piece] = true
		go d.closeReleasePiece(e.Ref, *e.Release, p.repo)
	}
}

// closeReleasePiece comments on and closes a wrap-up epic's release piece,
// then marks it released. The comment is recorded as soon as it posts, so
// when the close fails the next pass only closes: a retry never posts the
// same public comment again (#633).
func (d *Dispatcher) closeReleasePiece(epicRef string, rel epic.Release, r releases.Repo) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	commented, err := d.closeReleasePieceOn(ctx, rel, r)
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.closingPiece, rel.Piece)
	i := slices.IndexFunc(d.epics, func(e epic.Epic) bool { return e.Ref == epicRef })
	if i < 0 || d.epics[i].Release == nil {
		i = -1
	}
	if err != nil {
		if commented && i >= 0 && !d.epics[i].Release.Commented {
			// A new value: Epics() hands out copies sharing this pointer.
			next := *d.epics[i].Release
			next.Commented = true
			d.epics[i].Release = &next
			d.saveEpicsLocked()
		}
		d.supNotes = append(d.supNotes, fmt.Sprintf("release %s %s landed, but closing %s failed: %v", rel.Repo, r.Latest, rel.Piece, err))
		return
	}
	if i >= 0 {
		done := *d.epics[i].Release
		done.Released = true
		d.epics[i].Release = &done
		d.saveEpicsLocked()
	}
	d.supNotes = append(d.supNotes, fmt.Sprintf("release %s %s landed: closed %s, so %s can finish", rel.Repo, r.Latest, rel.Piece, epicRef))
}

// closeReleasePieceOn comments on the piece, unless rel says it already
// did, then closes it. commented says the comment is on the piece, posted
// now or before, even when the close then fails.
func (d *Dispatcher) closeReleasePieceOn(ctx context.Context, rel epic.Release, r releases.Repo) (commented bool, err error) {
	repo, num, ok := epic.ParseRef(rel.Piece)
	if !ok || repo != rel.Repo {
		// A tampered or broken epics.json: never guess an issue to close
		// (#634).
		return rel.Commented, fmt.Errorf("the release piece %q isn't an issue in %s", rel.Piece, rel.Repo)
	}
	var iss ghIssue
	if err := d.rest(ctx, "repos/"+repo+"/issues/"+strconv.Itoa(num), &iss); err != nil {
		return rel.Commented, err
	}
	if iss.State != "open" {
		return rel.Commented, nil // closed by hand: nothing to do
	}
	if !rel.Commented {
		body := fmt.Sprintf("Released %s.", r.Latest)
		if r.ReleaseURL != "" {
			body = fmt.Sprintf("Released %s: %s", r.Latest, r.ReleaseURL)
		}
		if err := d.mutate(ctx, addCommentMutation, map[string]any{"id": iss.NodeID, "body": body}, nil); err != nil {
			return false, fmt.Errorf("commenting: %w", err)
		}
	}
	return true, d.mutate(ctx, closeIssueMutation, map[string]any{"id": iss.NodeID}, nil)
}
