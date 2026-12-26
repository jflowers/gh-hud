package releases

// Cutting the release: dispatching the release workflow and finding
// the run it started.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// ErrRefused is the error Cut wraps when a release mayn't happen: a
// failed check, a moved branch, no tag or head.
var ErrRefused = errors.New("release refused")

// runStateActive says a run state hasn't finished.
func runStateActive(s string) bool {
	switch s {
	case "queued", "in_progress", "waiting", "pending", "requested":
		return true
	default:
		return false
	}
}

func runningCheck(ctx context.Context, api API, repo, wf string) (Check, error) {
	var runs struct {
		WorkflowRuns []struct {
			DisplayTitle string `json:"display_title"`
			Status       string `json:"status"`
			HTMLURL      string `json:"html_url"`
		} `json:"workflow_runs"`
	}
	if err := api.REST(ctx, "repos/"+repo+"/actions/workflows/"+url.PathEscape(wf)+"/runs?per_page=10", &runs); err != nil {
		return Check{}, fmt.Errorf("read %s's %s runs: %w", repo, wf, err)
	}
	for _, r := range runs.WorkflowRuns {
		if runStateActive(r.Status) {
			return Check{Name: CheckRunning, Detail: fmt.Sprintf("%s is %s: %s", r.DisplayTitle, r.Status, r.HTMLURL)}, nil
		}
	}
	return Check{Name: CheckRunning, OK: true, Detail: "no release run going"}, nil
}

// Dispatcher is the GitHub calls Cut makes (*gh.Client).
type Dispatcher interface {
	API
	PostFields(ctx context.Context, path string, fields map[string]string, out any) error
	// ForceRef moves branch to sha, even when that isn't a fast-forward.
	ForceRef(ctx context.Context, repo, branch, sha string) error
	// Delete calls a REST endpoint with DELETE.
	Delete(ctx context.Context, path string) error
}

// maxRefName is the most bytes GitHub takes in a ref name (#812). The
// ship/release/ prefix is 13 bytes, so a tag has 242 of them.
const maxRefName = 255

// ReleaseBranch is the branch a release of an older commit than the
// default branch's HEAD is dispatched from: workflow_dispatch takes a
// branch, not a commit, and ship's settings job takes this one only when
// its commit is on the default branch. It refuses a tag whose branch
// would run past maxRefName: GitHub would reject that ref only when
// pushBranch tried to make it, an opaque API error after the cut was
// already underway (#812).
//
// The cap lives here rather than as a length check in Cut, so no caller
// can hold a ref GitHub will reject; Cut wraps the error in ErrRefused
// with the repo and tag, the way approvedPlan wraps its refusals. A
// guard in approvedPlan instead would wrongly refuse a cut of HEAD,
// which dispatches on the default branch and never builds a ref from the
// tag.
func ReleaseBranch(tag string) (string, error) {
	b := "ship/release/" + tag
	if len(b) > maxRefName {
		return "", fmt.Errorf("the ship/release branch would be %d bytes, over GitHub's %d-byte ref-name limit", len(b), maxRefName)
	}
	return b, nil
}

// CutOptions says which release to cut. Head is the commit the go-ahead
// was for (the plan's SHA): Cut releases that commit, and refuses unless
// it's still on the default branch and still passes every check.
// PlanHead is the default branch's HEAD the plan was approved for; only
// requests that send no sha set it: Cut refuses when the branch moved
// since the plan, then judges that HEAD's CI and releases it only when it
// passed, as releases did before sha existed.
type CutOptions struct {
	Repo string
	Tag  string
	Head string
	// PlanHead is the plan's branch HEAD, set only when Head is empty.
	PlanHead string
	Now      func() time.Time // zero means time.Now
	// Poll is how long Cut waits between looks for the run it started,
	// Tries how many looks; zero means 3s and 10.
	Poll  time.Duration
	Tries int
	// Nonce is the nonce input sent when the workflow declares one; ""
	// makes a random one (#829). Tests set it.
	Nonce string
}

// NonceInput is the workflow_dispatch input a cut sends its nonce in
// (#829). A gated release workflow declares it and puts it in its run
// name (run-name: release ${{ inputs.tag }} ${{ inputs.nonce }}), so the
// run the cut started is found by its display_title, not by its commit
// and time alone.
const NonceInput = "nonce"

// NewNonce is a random nonce for a cut: 16 hex digits. It isn't a
// secret, only a name for one run.
func NewNonce() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("make a nonce: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// withDefaults is o with its zero Now, Poll and Tries filled in.
func (o CutOptions) withDefaults() CutOptions {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Poll <= 0 {
		o.Poll = 3 * time.Second
	}
	if o.Tries <= 0 {
		o.Tries = 10
	}
	return o
}

// CutResult is a dispatched release.
type CutResult struct {
	Plan *Plan
	// Ref is the branch the workflow ran on: the default branch, or
	// ReleaseBranch(tag) for an older commit than its HEAD.
	Ref string
	// CleanupErr says the ReleaseBranch couldn't be deleted after the
	// dispatch, "" when it was (or there was none): delete it by hand.
	CleanupErr string
	// RunURL is the run the dispatch started, "" when none showed up in
	// time (WorkflowURL lists the runs).
	RunURL      string
	WorkflowURL string
	// RunErr is why the last look for the run failed, "" when it could be
	// read. The release is dispatched either way.
	RunErr string
	// RunID is the run's ID, 0 when RunURL is "".
	RunID int64
	// Nonce is the nonce input the dispatch sent, "" when the workflow
	// declares none: its run can't be told apart from another dispatch
	// of the same commit, so it is never approved automatically (#829).
	Nonce string
}

// NoRun says why r has no RunURL: the runs couldn't be read, or none
// showed up yet.
func NoRun(r *CutResult) string {
	if r.RunErr != "" {
		return "couldn't read its runs (" + r.RunErr + ")"
	}
	return "no run showed up yet"
}

// Cut plans the release of o.Head again, refuses unless every check
// passes, then runs the release workflow with the tag and looks for the
// run it started. When o.Head is the default branch's HEAD the workflow
// runs on that branch; when it's older, on a ReleaseBranch made at it,
// which Cut deletes once the run shows up, or once it gives up looking or
// the dispatch fails. A request that sends no sha carries the plan's
// branch HEAD in o.PlanHead instead: Cut refuses when the branch moved
// since the plan, then judges that HEAD's CI and releases it only when it
// passed, the way releases worked before sha existed.
func Cut(ctx context.Context, api Dispatcher, o CutOptions) (_ *CutResult, err error) {
	o = o.withDefaults()
	p, err := approvedPlan(ctx, api, o)
	if err != nil {
		return nil, err
	}
	res := &CutResult{Plan: p, Ref: p.Branch, WorkflowURL: "https://github.com/" + o.Repo + "/actions/workflows/" + url.PathEscape(p.Workflow)}
	if p.SHA != p.Head {
		ref, rerr := ReleaseBranch(p.Tag)
		if rerr != nil {
			return nil, fmt.Errorf("%w: cut %s %s: %w", ErrRefused, o.Repo, o.Tag, rerr)
		}
		res.Ref = ref
		if perr := pushBranch(ctx, api, o.Repo, res.Ref, p.SHA); perr != nil {
			return nil, perr
		}
		defer func() {
			res.CleanupErr = dropBranch(ctx, api, o.Repo, res.Ref)
			if err != nil && res.CleanupErr != "" {
				err = fmt.Errorf("%w; %s", err, res.CleanupErr)
			}
		}()
	}
	var fields map[string]string
	if fields, res.Nonce, err = dispatchInputs(p, res.Ref, o.Nonce); err != nil {
		return nil, err
	}
	since := o.Now().Add(-10 * time.Second) // GitHub's clock and ours
	path := "repos/" + o.Repo + "/actions/workflows/" + url.PathEscape(p.Workflow) + "/dispatches"
	if perr := api.PostFields(ctx, path, fields, nil); perr != nil {
		return nil, fmt.Errorf("run %s's %s for %s: %w", o.Repo, p.Workflow, o.Tag, perr)
	}
	run, runErr := findRun(ctx, api, p, res.Nonce, since, o.Poll, o.Tries)
	res.RunURL, res.RunID = run.URL, run.ID
	if runErr != nil {
		res.RunErr = runErr.Error() // the release is dispatched: not Cut's error
	}
	return res, nil
}

// dispatchInputs is the workflow_dispatch fields that run p's release
// workflow on ref, and the nonce they send: nonce, or a random one when
// nonce is "", when the workflow declares NonceInput; "" when it
// doesn't.
func dispatchInputs(p *Plan, ref, nonce string) (map[string]string, string, error) {
	fields := map[string]string{"ref": ref, "inputs[tag]": p.Tag}
	if !p.NonceInput {
		return fields, "", nil
	}
	if nonce == "" {
		var err error
		if nonce, err = NewNonce(); err != nil {
			return nil, "", err
		}
	}
	fields["inputs["+NonceInput+"]"] = nonce
	return fields, nonce, nil
}

// approvedPlan plans the release o was approved for again, and refuses it
// unless every check passes.
func approvedPlan(ctx context.Context, api API, o CutOptions) (*Plan, error) {
	if strings.TrimSpace(o.Tag) == "" {
		return nil, fmt.Errorf("%w: cut %s: no tag", ErrRefused, o.Repo)
	}
	sha := strings.TrimSpace(o.Head)
	planHead := strings.TrimSpace(o.PlanHead)
	// A client built before sha sends only the plan's branch HEAD: judge
	// that HEAD, never a walk back, so a red HEAD refuses the cut as it
	// always did.
	legacy := sha == ""
	if legacy {
		sha = planHead
	}
	if sha == "" {
		return nil, fmt.Errorf("%w: cut %s: no commit: plan the release first", ErrRefused, o.Repo)
	}
	p, err := NewPlan(ctx, api, PlanOptions{Repo: o.Repo, Tag: o.Tag, SHA: sha})
	if err != nil {
		return nil, err
	}
	if legacy && p.Head != planHead {
		return nil, fmt.Errorf("%w: cut %s %s: %s moved from %.7s to %.7s since the plan; plan it again", ErrRefused, o.Repo, o.Tag, p.Branch, planHead, p.Head)
	}
	if !p.Ready() {
		return nil, fmt.Errorf("%w: cut %s %s: %s", ErrRefused, o.Repo, o.Tag, strings.Join(p.Failed(), "; "))
	}
	return p, nil
}

// dropBranch deletes a ReleaseBranch, even when ctx has ended: the run
// pinned its commit when it was created, so the branch has done its work,
// whatever happened since. It says why it couldn't, "" when it did.
//
// gh api passes the escaped path below through untouched, %2F and all
// (design.md's double-encoding risk). A read-only probe settled it (gh
// 2.105.0, 2026-12-26): GETs of jflowers/gh-hud's ref
// opsx%2Flean-verify-process-identity and its literal-slash form both
// answered 200 with the same ref and sha; GH_DEBUG=api showed the
// request line carrying %2F, not %252F; and opsx%2F..%2Fmain 404'd
// though main exists — GitHub decodes %2F but looks the result up as
// one ref name, so a slash in the tag can't climb out of heads/. Only
// GETs ran, a DELETE would be destructive; REST and Delete hand gh api
// the same path argument, so the wire form the probe saw is the one the
// delete rides. The escaped paths elsewhere in releases never carry a
// slash in practice (default branches, semver tags, shas), so this
// probe is the evidence. Should gh api ever double-encode anyway, the
// delete 404s into the message below — the degradation design.md
// accepts.
func dropBranch(ctx context.Context, api Dispatcher, repo, branch string) string {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	// Escape only the tag-derived suffix and keep the ship/release/
	// prefix literal: every valid tag escapes to itself, so the DELETE
	// path is unchanged, while a tag that slips past semver validation
	// can't add path segments to the ref. A branch without the prefix
	// (a caller bypassing ReleaseBranch) is escaped whole.
	escaped := "ship/release/" + url.PathEscape(
		strings.TrimPrefix(branch, "ship/release/"))
	if !strings.HasPrefix(branch, "ship/release/") {
		escaped = url.PathEscape(branch)
	}
	if err := api.Delete(ctx, "repos/"+repo+"/git/refs/heads/"+escaped); err != nil {
		return fmt.Sprintf("couldn't delete %s in %s (%v); delete it by hand", branch, repo, err)
	}
	return ""
}

// pushBranch makes branch at sha, or moves it there when it's left over
// from an earlier cut.
func pushBranch(ctx context.Context, api Dispatcher, repo, branch, sha string) error {
	err := api.PostFields(ctx, "repos/"+repo+"/git/refs", map[string]string{"ref": "refs/heads/" + branch, "sha": sha}, nil)
	if err == nil {
		return nil
	}
	if ferr := api.ForceRef(ctx, repo, branch, sha); ferr != nil {
		return fmt.Errorf("push %s at %s in %s: %w (moving it: %w)", branch, shortSHA(sha), repo, err, ferr)
	}
	return nil
}

// foundRun is the run a dispatch started.
type foundRun struct {
	ID  int64
	URL string
}

// findRun looks for the workflow_dispatch run of p's workflow on p.SHA
// created since since, tries times, poll apart. With a nonce it takes only
// a run whose display_title carries it: another dispatch of the same
// commit at the same moment (gh ship release, say) isn't the cut's run
// (#829). The zero foundRun when none shows up or ctx ends, with the last
// look's error if it couldn't read the runs; an earlier look's error
// doesn't matter once a later one reads them.
func findRun(ctx context.Context, api API, p *Plan, nonce string, since time.Time, poll time.Duration, tries int) (foundRun, error) {
	var lastErr error
	path := "repos/" + p.Repo + "/actions/workflows/" + url.PathEscape(p.Workflow) + "/runs?event=workflow_dispatch&per_page=5"
	for i := 0; i < tries; i++ {
		var runs struct {
			WorkflowRuns []struct {
				ID           int64     `json:"id"`
				HeadSHA      string    `json:"head_sha"`
				HTMLURL      string    `json:"html_url"`
				DisplayTitle string    `json:"display_title"`
				CreatedAt    time.Time `json:"created_at"`
			} `json:"workflow_runs"`
		}
		lastErr = api.REST(ctx, path, &runs)
		if lastErr == nil {
			for _, r := range runs.WorkflowRuns {
				if r.HeadSHA != p.SHA || r.CreatedAt.Before(since) {
					continue
				}
				if nonce != "" && !TitleHasNonce(r.DisplayTitle, nonce) {
					continue
				}
				return foundRun{ID: r.ID, URL: r.HTMLURL}, nil
			}
		}
		if i == tries-1 {
			break
		}
		t := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			t.Stop()
			return foundRun{}, lastErr
		case <-t.C:
		}
	}
	return foundRun{}, lastErr
}

// TitleHasNonce says a run's display_title carries nonce as a word of its
// own: the run name a gated workflow sets, "release <tag> <nonce>".
func TitleHasNonce(title, nonce string) bool {
	if nonce == "" {
		return false
	}
	for _, w := range strings.Fields(title) {
		if w == nonce {
			return true
		}
	}
	return false
}
