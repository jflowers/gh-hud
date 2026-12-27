package hub

// Cutting a release from the hub (#549): ReleasePlan reads what a release
// would be, CutRelease runs it. Only repos in ship's repos.yaml (the
// Releases view's) can be released, one cut at a time per repo, and
// never by the agent token: a release is yours.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/releases"
)

// Release errors a client can test for.
var (
	ErrNoReleases = errors.New("the Releases view is off ([releases] names no manifest)")
	// ErrAgentRelease refuses the agent token, whatever let the call in:
	// it can't cut a release, or approve or reject one.
	ErrAgentRelease = errors.New("the agent token can't cut, approve or reject a release: a release is yours")
)

// cutTimeout bounds a cut: plan again, dispatch, look for the run.
const cutTimeout = 2 * time.Minute

// releaseAPI is the GitHub client for repo, which must be in repos.yaml's
// last good read.
func (h *Hub) releaseAPI(repo string) (releases.Dispatcher, error) {
	if h.opts.Releases == nil || h.opts.ReleaseAPI == nil {
		return nil, ErrNoReleases
	}
	for _, r := range h.opts.Releases.Snapshot().Repos {
		if r.Repo == repo {
			return h.opts.ReleaseAPI, nil
		}
	}
	return nil, fmt.Errorf("%w: %s isn't on a ship workflow in repos.yaml", releases.ErrRefused, repo)
}

// logSafe keeps one bracket line one line: control characters in a repo
// value or a wrapped error — the repo matched from operator config, the
// error carrying response fragments, either corruptible — become spaces,
// so neither can split the walk's start line into lines that spoof its
// per-commit progress (release-planning FR-002). NewPlan still rejects a
// malformed repo; this only guards what reaches the log.
func logSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}

// ReleasePlan reads what releasing repo with tag ("" for the suggested
// one) would be, and checks it. It only reads.
func (h *Hub) ReleasePlan(ctx context.Context, repo, tag string) (*releases.Plan, error) {
	api, err := h.releaseAPI(repo)
	if err != nil {
		return nil, err
	}
	// The walk's bracket lines (release-planning FR-002, design D2): a long
	// walk back reads as a hang until the deadline fires, so the plan call
	// says when it starts and how it ended. Head's SHA isn't known until the
	// plan reads it — reading it here would cost a call outside the FR-005
	// budget — so the start line carries the bound and the done line the
	// chosen SHA; task 2.3's per-commit lines through Logger carry the short
	// SHAs in between, keeping a whole walk at MaxWalk + 2 lines.
	start := h.opts.Now()
	h.opts.Logf("release %s: planning, walking back from HEAD at most %d commits for a green one", logSafe(repo), releases.MaxWalk)
	p, err := releases.NewPlan(ctx, api, releases.PlanOptions{Repo: repo, Tag: tag, Logger: h.opts.Logf})
	took := h.opts.Now().Sub(start).Round(time.Millisecond)
	if err != nil {
		h.opts.Logf("release %s: planning failed after %s: %s", logSafe(repo), took, logSafe(fmt.Sprintf("%v", err)))
		return nil, err
	}
	if p.SHA != "" {
		h.opts.Logf("release %s: chose %.7s in %s", logSafe(repo), p.SHA, took)
	} else {
		h.opts.Logf("release %s: no green commit in %s", logSafe(repo), took)
	}
	return p, nil
}

// SnoozeRelease holds repo's release_due case: for days (1 to 90), until
// its next release (0), or not any more (-1).
func (h *Hub) SnoozeRelease(ctx context.Context, repo string, days int) (dispatch.ReleaseSnooze, error) {
	d, err := h.disp()
	if err != nil {
		return dispatch.ReleaseSnooze{}, err
	}
	var dur time.Duration
	switch {
	case days < -1 || days > dispatch.MaxSnoozeDays:
		// Bound days before converting it: a large value wraps
		// time.Duration negative, which the dispatcher reads as a lift
		// (#559).
		return dispatch.ReleaseSnooze{}, fmt.Errorf("%w: days is -1 (lift), 0 (until the next release) or 1 to %d", releases.ErrRefused, dispatch.MaxSnoozeDays)
	case days == -1:
		dur = -1
	case days > 0:
		dur = time.Duration(days) * 24 * time.Hour
	}
	s, err := d.SnoozeRelease(repo, dur, h.opts.Now())
	if err != nil {
		return s, fmt.Errorf("%w: %w", releases.ErrRefused, err)
	}
	h.opts.Logf("release %s: snoozed (%d days, %s)", repo, days, Caller(ctx))
	h.update(func(*Snapshot) {})
	return s, nil
}

// WrapUpRelease opens and enrolls the wrap-up epic a release_due case's
// answer proposes (#558). Like a cut, it's yours: the agent token can't.
// One wrap-up runs at a time per repo, held here across the dispatch call
// (FR-004): an overlapping RPC for the same repo is refused without
// reaching the dispatcher, whose own guard stays beneath this one —
// defense in depth, each pinned by its own test.
func (h *Hub) WrapUpRelease(ctx context.Context, caseID string) (string, error) {
	who := Caller(ctx)
	if who == CallerAgent {
		h.opts.Logf("wrap-up %s: refused the agent token", caseID)
		return "", ErrAgentRelease
	}
	d, err := h.disp()
	if err != nil {
		return "", err
	}
	repo := wrapUpRepo(d, caseID)
	h.wrapMu.Lock()
	if h.wrappingUp == nil {
		h.wrappingUp = map[string]bool{}
	}
	if h.wrappingUp[repo] {
		h.wrapMu.Unlock()
		return "", fmt.Errorf("%w: %s's wrap-up epic is being opened", dispatch.ErrWrapUp, repo)
	}
	h.wrappingUp[repo] = true
	h.wrapMu.Unlock()
	// Registered when the marker is set, so every return path below, panic
	// unwinding included, clears it: a returned RPC must not leave the repo
	// un-wrappable. Each end of the marker publishes a snapshot too
	// (FR-005): the repo enters and leaves WrappingUp on the RPC's own
	// updates, so clients see both at once, without a tick deciding when.
	defer func() {
		h.wrapMu.Lock()
		delete(h.wrappingUp, repo)
		h.wrapMu.Unlock()
		h.update(func(*Snapshot) {})
	}()
	h.update(func(*Snapshot) {})
	ref, err := d.WrapUpRelease(ctx, caseID)
	if ref != "" {
		h.opts.Logf("wrap-up %s: opened %s (%s)", caseID, ref, who)
		h.update(func(*Snapshot) {})
	}
	return ref, err
}

// wrapUpRepo keys the hub's wrap-up marker for caseID: the case's repo,
// read from the dispatcher's own cases exactly as the dispatcher itself
// resolves it, so both guards key the same repo. An id no open case
// carries falls back to the id — the dispatcher refuses it moments
// later, and the key only has to be stable for the duration of the RPC.
func wrapUpRepo(d Dispatcher, caseID string) string {
	for _, c := range d.Cases() {
		if c.ID == caseID {
			return c.Repo
		}
	}
	return caseID
}

// wrappingRepos lists the repos a wrap-up epic is being opened for, sorted,
// read under wrapMu so a snapshot never catches the map mid-mutation. Every
// publish projects this into Snapshot.WrappingUp (FR-005): the marker map
// stays the single source of truth, the field its derived image.
func (h *Hub) wrappingRepos() []string {
	h.wrapMu.Lock()
	defer h.wrapMu.Unlock()
	if len(h.wrappingUp) == 0 {
		return nil
	}
	repos := make([]string, 0, len(h.wrappingUp))
	for repo := range h.wrappingUp {
		repos = append(repos, repo)
	}
	slices.Sort(repos)
	return repos
}

// CutRelease releases repo as tag, from the plan you approved for sha
// (the commit it releases): it plans that commit again and refuses unless
// every check passes and it's still on the default branch. A request that
// sends no sha falls back to head, the plan's branch HEAD: the cut refuses
// when the branch moved since, then judges that HEAD's CI. One cut runs
// at a time per repo; the agent token can't cut one.
func (h *Hub) CutRelease(ctx context.Context, repo, tag, head, sha string) (*releases.CutResult, error) {
	who := Caller(ctx)
	if who == CallerAgent {
		h.opts.Logf("release %s %s: refused the agent token", repo, tag)
		return nil, ErrAgentRelease
	}
	if who == "" {
		who = CallerLocal
	}
	api, err := h.releaseAPI(repo)
	if err != nil {
		return nil, err
	}
	h.cutMu.Lock()
	if h.cutting == nil {
		h.cutting = map[string]bool{}
	}
	if h.cutting[repo] {
		h.cutMu.Unlock()
		return nil, fmt.Errorf("%w: a release of %s is being cut", releases.ErrRefused, repo)
	}
	h.cutting[repo] = true
	h.cutMu.Unlock()
	defer func() {
		h.cutMu.Lock()
		delete(h.cutting, repo)
		h.cutMu.Unlock()
	}()

	approved := sha
	if approved == "" {
		approved = head
	}
	h.opts.Logf("release %s %s at %.7s (%s): asked", repo, tag, approved, who)
	// The cut outlives a client that goes away mid-dispatch.
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cutTimeout)
	defer cancel()
	res, err := releases.Cut(cctx, api, releases.CutOptions{Repo: repo, Tag: tag, Head: sha, PlanHead: head})
	if err != nil {
		h.opts.Logf("release %s %s (%s): refused: %v", repo, tag, who, err)
		return nil, err
	}
	run := res.RunURL
	if run == "" {
		run = releases.NoRun(res) + ": " + res.WorkflowURL
	}
	h.opts.Logf("release %s %s (%s): dispatched %s on %s at %.7s: %s", repo, tag, who, res.Plan.Workflow, res.Ref, res.Plan.SHA, run)
	h.emit(Event{Kind: EventNotice, Text: fmt.Sprintf("releasing %s %s: %s", repo, tag, run)})
	if res.CleanupErr != "" {
		h.opts.Logf("release %s %s: %s", repo, tag, res.CleanupErr)
		h.emit(Event{Kind: EventNotice, Text: fmt.Sprintf("releasing %s %s: %s", repo, tag, res.CleanupErr)})
	}
	h.recordCut(res, who)
	h.opts.Releases.Check() // the Releases view picks up the run
	return res, nil
}

// recordCut saves the owner's cut for the release gate (#829), so its run
// gets past its environment's review without a trip to GitHub. Only a cut
// the boundary vouched for as the owner is recorded: the hub's own
// process (the TUI) and any other caller leave the review to you.
func (h *Hub) recordCut(res *releases.CutResult, who string) {
	if h.opts.ReleaseGate == nil {
		return
	}
	repo, tag := res.Plan.Repo, res.Plan.Tag
	switch {
	case who != CallerOwner:
		h.opts.Logf("release %s %s: cut by %s, not recorded for approval: its review waits on you", repo, tag, who)
		return
	case res.Nonce == "":
		h.opts.Logf("release %s %s: %s declares no nonce input, so its review waits on you", repo, tag, res.Plan.Workflow)
	}
	if err := h.opts.ReleaseGate.Record(res, who); err != nil {
		h.opts.Logf("release %s %s: couldn't record the cut, so its review waits on you: %v", repo, tag, err)
	}
}

// ReviewRelease approves or rejects, for you, repo's run runID waiting on
// a deployment review: one gh-hud didn't approve, shown to you with why
// (#829). Only a repo in repos.yaml, and never by the agent token.
func (h *Hub) ReviewRelease(ctx context.Context, repo string, runID int64, approve bool) (releases.Waiting, error) {
	who := Caller(ctx)
	verb := "reject"
	if approve {
		verb = "approve"
	}
	if who == CallerAgent {
		h.opts.Logf("release %s run %d: refused the agent token's %s", repo, runID, verb)
		return releases.Waiting{}, ErrAgentRelease
	}
	if who == "" {
		who = CallerLocal
	}
	if h.opts.ReleaseGate == nil {
		return releases.Waiting{}, ErrNoReleases
	}
	if _, err := h.releaseAPI(repo); err != nil {
		return releases.Waiting{}, err
	}
	if runID <= 0 {
		return releases.Waiting{}, fmt.Errorf("%w: no run to %s", releases.ErrRefused, verb)
	}
	w, err := h.opts.ReleaseGate.Review(ctx, repo, runID, approve)
	if err != nil {
		h.opts.Logf("release %s run %d (%s): %s failed: %v", repo, runID, who, verb, err)
		return w, err
	}
	h.opts.Logf("release %s %s run %d (%s): %sd by hand", repo, w.Tag, runID, who, verb)
	h.opts.Releases.Check() // it no longer waits
	return w, nil
}
