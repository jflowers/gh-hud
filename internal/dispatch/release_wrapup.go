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

	// wrapUpScanPageSize and wrapUpScanMaxPages bound the look for an
	// issue an earlier wrap-up attempt may have left behind. Past that
	// many open issues the look can't promise it saw every title, so the
	// wrap-up fails closed instead of risking a duplicate.
	wrapUpScanPageSize = 100
	wrapUpScanMaxPages = 10

	// wrapUpRepoPartMax is the longest each side of a wrap-up repo's one
	// slash may be (FR-008): a repo is owner/name, both sides bounded, so
	// no path a wrap-up builds can grow past what a GitHub name allows.
	wrapUpRepoPartMax = 100

	// wrapUpTagMax is the longest a wrap-up's tag may be, all told
	// (FR-008): semver bounds the core and prerelease but not build
	// metadata, so the length is bounded here, before the tag reaches a
	// title or a body.
	wrapUpTagMax = 64

	addBlockedByMutation = `mutation($issue: ID!, $blocking: ID!) {
  addBlockedBy(input: {issueId: $issue, blockingIssueId: $blocking}) { issue { id } } }`
)

// ErrWrapUp refuses a wrap-up that doesn't fit the case as it stands.
var ErrWrapUp = errors.New("can't wrap up")

// ghIssue is what opening a wrap-up epic reads of, or gets back for, an
// issue.
type ghIssue struct {
	Number int    `json:"number"`
	NodeID string `json:"node_id"`
	State  string `json:"state"`
	Title  string `json:"title"`
	User   *struct {
		Login string `json:"login"`
	} `json:"user"`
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

// ghLogin is the login the rest seam authenticates as, resolved fresh on
// every wrap-up attempt: a login remembered from an earlier one could be
// another account's by the time this attempt decides which issues to reuse.
func (d *Dispatcher) ghLogin(ctx context.Context) (string, error) {
	var u struct {
		Login string `json:"login"`
	}
	if err := d.rest(ctx, "user", &u); err != nil {
		return "", fmt.Errorf("%w: reading the login the GitHub token belongs to: %w", ErrWrapUp, err)
	}
	if u.Login == "" {
		return "", fmt.Errorf("%w: GitHub names no login for the token in use", ErrWrapUp)
	}
	return u.Login, nil
}

// findWrapUpIssue returns login's own open issue in repo titled exactly
// title, to reuse instead of posting a duplicate when an earlier wrap-up
// attempt already made it; nil when login has no such issue. Anyone else's
// same-titled issue is never reused. Two of login's fail closed naming both
// refs, and so does a listing that passes the scan's cap, where a match
// could hide past it.
func (d *Dispatcher) findWrapUpIssue(ctx context.Context, repo, title, login string) (*ghIssue, error) {
	var yours []ghIssue
	complete := false
	for page := 1; page <= wrapUpScanMaxPages; page++ {
		var issues []ghIssue
		path := fmt.Sprintf("repos/%s/issues?state=open&per_page=%d&page=%d", repo, wrapUpScanPageSize, page)
		if err := d.rest(ctx, path, &issues); err != nil {
			return nil, fmt.Errorf("%w: looking for an open issue titled %q in %s: %w", ErrWrapUp, title, repo, err)
		}
		for _, iss := range issues {
			if iss.PullRequest == nil && iss.Title == title && iss.User != nil && iss.User.Login == login {
				yours = append(yours, iss)
			}
		}
		if len(issues) < wrapUpScanPageSize {
			complete = true
			break // the listing ended: every open issue was seen
		}
	}
	if !complete {
		return nil, fmt.Errorf("%w: %s has more open issues than the %d a wrap-up looks through, so one titled %q could be past that cap",
			ErrWrapUp, repo, wrapUpScanPageSize*wrapUpScanMaxPages, title)
	}
	switch len(yours) {
	case 0:
		return nil, nil
	case 1:
		return &yours[0], nil
	default:
		return nil, fmt.Errorf("%w: %s has more than one open issue of yours titled %q: %s and %s",
			ErrWrapUp, repo, title, epic.Ref(repo, yours[0].Number), epic.Ref(repo, yours[1].Number))
	}
}

// checkWrapUpInputs bounds the two values a wrap-up builds its GitHub
// paths, issue titles and bodies from — the case's repo and the answer's
// tag — before any of that is built (FR-008). Both arrive from GitHub and
// the stored proposal, so neither is trusted here for what earlier layers
// checked: a value that doesn't fit is refused exactly as received, never
// normalized, and the wrap-up stops before making any GitHub request. The
// case id is bounded apart, by CheckCaseID ahead of the case lookup.
func checkWrapUpInputs(repo, tag string) error {
	if !validWrapUpRepo(repo) {
		return fmt.Errorf("%w: repo %q isn't owner/name, one slash with each part 1-%d characters of letters, digits, hyphen, underscore and dot, starting and ending with a letter or digit",
			ErrWrapUp, repo, wrapUpRepoPartMax)
	}
	switch {
	case !semver.IsValid(tag):
		return fmt.Errorf("%w: tag %q isn't a vX.Y.Z version, with optional prerelease or build metadata", ErrWrapUp, tag)
	case len(tag) > wrapUpTagMax:
		return fmt.Errorf("%w: tag %q is %d characters long; the bound is %d", ErrWrapUp, tag, len(tag), wrapUpTagMax)
	}
	return nil
}

// validWrapUpRepo says whether repo is exactly owner/name: one slash
// separating two parts that each fit the bounds below. Everything else —
// .., a dot- or hyphen-led part, whitespace, control characters, %, a
// second slash — is refused.
func validWrapUpRepo(repo string) bool {
	owner, name, ok := strings.Cut(repo, "/")
	return ok && validWrapUpRepoPart(owner) && validWrapUpRepoPart(name)
}

// validWrapUpRepoPart bounds one side of the slash: 1 to
// wrapUpRepoPartMax characters, each an ASCII letter, digit, hyphen,
// underscore or dot, with an alphanumeric first and last character. Only
// ASCII qualifies, so the same loop that refuses % and whitespace refuses
// a multi-byte rune — and a control character hiding in one.
func validWrapUpRepoPart(part string) bool {
	if len(part) == 0 || len(part) > wrapUpRepoPartMax {
		return false
	}
	alnum := func(c byte) bool {
		return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9')
	}
	if !alnum(part[0]) || !alnum(part[len(part)-1]) {
		return false
	}
	for _, c := range []byte(part) {
		if !alnum(c) && c != '-' && c != '_' && c != '.' {
			return false
		}
	}
	return true
}

// WrapUpRelease opens and enrolls the wrap-up epic a release_due case's
// answer proposes, and returns its ref. Only the owner calls it (the hub
// refuses the agent token): it opens issues on GitHub as you. Before each
// of its two posts it looks for an issue an earlier attempt already opened
// under the same title and reuses yours, so a retry never duplicates them.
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
	// One atomic step under d.mu, completed before any network I/O: the
	// enrolled-epic check, the in-flight check, and the marker assignment
	// happen together, never as separate locked regions, which would let two
	// overlapping calls both pass the gap between them (#630).
	d.mu.Lock()
	busy := slices.ContainsFunc(d.epics, func(e epic.Epic) bool {
		return e.Release != nil && e.Release.Repo == repo && e.State != epic.StateClosed
	})
	opening := d.wrappingUp[repo]
	if busy || opening {
		d.mu.Unlock()
		if busy {
			return "", fmt.Errorf("%w: %s already has an open wrap-up epic", ErrWrapUp, repo)
		}
		return "", fmt.Errorf("%w: %s's wrap-up epic is being opened", ErrWrapUp, repo)
	}
	// The marker is a concurrency guard for this call only: once the epic is
	// enrolled below, the busy check above holds the repo.
	if d.wrappingUp == nil {
		d.wrappingUp = map[string]bool{}
	}
	d.wrappingUp[repo] = true
	d.mu.Unlock()
	// Registered immediately after the atomic step, so every return path
	// below, panic unwinding included, clears the marker: a failure that
	// returned must not leave the repo un-wrappable.
	defer func() {
		d.mu.Lock()
		delete(d.wrappingUp, repo)
		d.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), wrapUpTimeout)
	defer cancel()
	// The repo and tag reach this far only through GitHub and the stored
	// answer, so both are bounded here — before any path, title or body is
	// built from them — and refused exactly as received, never normalized
	// (FR-008; the id is bounded apart, by CheckCaseID above). A refusal
	// below makes no GitHub request at all.
	if err := checkWrapUpInputs(repo, act.Tag); err != nil {
		return "", err
	}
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

	// Who this attempt speaks as on GitHub, resolved fresh every call:
	// only the token's own issues may be reused below, so the login is
	// never one remembered from an earlier attempt.
	login, err := d.ghLogin(ctx)
	if err != nil {
		return "", err
	}

	// The release piece: an attempt that died after posting it left it
	// behind, so look for one to reuse before posting a duplicate.
	pieceTitle := fmt.Sprintf("Cut release %s of %s", act.Tag, repo)
	found, err := d.findWrapUpIssue(ctx, repo, pieceTitle, login)
	if err != nil {
		return "", err
	}
	var rel ghIssue
	relVerb := "opened" // how this attempt got the piece, so errors stay truthful
	if found != nil {
		rel, relVerb = *found, "reused"
	} else {
		// Neither body names this tool: a guarded org's repos must never see
		// it (nameguard), and PostFields would refuse the write.
		relBody := fmt.Sprintf("Cut %s of %s once the rest of its wrap-up is done.\n\n"+
			"A person cuts this release; no agent works on this issue. It closes once %s is released.", act.Tag, repo, act.Tag)
		fields := map[string]string{"title": pieceTitle, "body": relBody}
		if g := d.o().HumanGate; g != "" {
			fields["labels[]"] = g // a person's piece, on GitHub too
		}
		if err := d.post(ctx, "repos/"+repo+"/issues", fields, &rel); err != nil {
			return "", fmt.Errorf("opening the release piece: %w", err)
		}
	}
	relRef := epic.Ref(repo, rel.Number)

	var body strings.Builder
	fmt.Fprintf(&body, "Wrap up these, then release %s %s.\n\n", repo, act.Tag)
	for _, p := range pieces {
		fmt.Fprintf(&body, "- [ ] #%d\n", p.Number)
	}
	fmt.Fprintf(&body, "- [ ] #%d\n\nOpened from the supervisor's answer to a due release, at the owner's go-ahead.", rel.Number)
	// The epic gets the same look: an earlier attempt may have opened it.
	epicTitle := fmt.Sprintf("Release %s %s", repo, act.Tag)
	found, err = d.findWrapUpIssue(ctx, repo, epicTitle, login)
	if err != nil {
		return "", fmt.Errorf("%s %s, but looking for the epic failed: %w", relVerb, relRef, err)
	}
	var ep ghIssue
	epVerb := "opened"
	if found != nil {
		ep, epVerb = *found, "reused"
	} else {
		if err := d.post(ctx, "repos/"+repo+"/issues", map[string]string{
			"title": epicTitle, "body": body.String(),
		}, &ep); err != nil {
			return "", fmt.Errorf("%s %s, but opening the epic failed: %w", relVerb, relRef, err)
		}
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
		return epRef, fmt.Errorf("%s %s, but enrolling it failed: %w", epVerb, epRef, err)
	}
	d.mu.Lock()
	if i := slices.IndexFunc(d.epics, func(e epic.Epic) bool { return e.Ref == epRef }); i >= 0 {
		d.epics[i].Release = &epic.Release{Repo: repo, Tag: act.Tag, Piece: relRef}
		d.saveEpicsLocked()
	}
	d.mu.Unlock()
	if len(notes) > 0 {
		return epRef, fmt.Errorf("%s and enrolled %s, but: %s", epVerb, epRef, strings.Join(notes, "; "))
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
