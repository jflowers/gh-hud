package hub

// Cutting a release from the hub (#549): ReleasePlan reads what a release
// would be, CutRelease runs it. Only repos in ship's repos.yaml (the
// Releases view's) can be released, one cut at a time per repo, and
// never by the agent token: a release is yours.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jflowers/gh-hud/internal/releases"
)

// Release errors a client can test for.
var (
	ErrNoReleases = errors.New("the Releases view is off ([releases] names no manifest)")
	// ErrAgentRelease refuses the agent token, whatever let the call in.
	ErrAgentRelease = errors.New("the agent token can't cut a release: a release is yours")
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

// ReleasePlan reads what releasing repo with tag ("" for the suggested
// one) would be, and checks it. It only reads.
func (h *Hub) ReleasePlan(ctx context.Context, repo, tag string) (*releases.Plan, error) {
	api, err := h.releaseAPI(repo)
	if err != nil {
		return nil, err
	}
	return releases.NewPlan(ctx, api, releases.PlanOptions{Repo: repo, Tag: tag})
}

// CutRelease releases repo as tag, from the plan you approved for head:
// it plans again and refuses unless every check passes and the branch is
// still at head. One cut runs at a time per repo; the agent token can't
// cut one.
func (h *Hub) CutRelease(ctx context.Context, repo, tag, head string) (*releases.CutResult, error) {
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

	h.opts.Logf("release %s %s at %.7s (%s): asked", repo, tag, head, who)
	// The cut outlives a client that goes away mid-dispatch.
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cutTimeout)
	defer cancel()
	res, err := releases.Cut(cctx, api, releases.CutOptions{Repo: repo, Tag: tag, Head: head})
	if err != nil {
		h.opts.Logf("release %s %s (%s): refused: %v", repo, tag, who, err)
		return nil, err
	}
	run := res.RunURL
	if run == "" {
		run = "no run showed up yet: " + res.WorkflowURL
	}
	h.opts.Logf("release %s %s (%s): dispatched %s: %s", repo, tag, who, res.Plan.Workflow, run)
	h.emit(Event{Kind: EventNotice, Text: fmt.Sprintf("releasing %s %s: %s", repo, tag, run)})
	h.opts.Releases.Check() // the Releases view picks up the run
	return res, nil
}
