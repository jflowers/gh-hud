package releases

// The release gate (#829): a release cut through gh-hud gets past its
// environment's required review without a trip to GitHub, and every
// other run waiting on a review is shown to the owner instead.
//
// Gate approves a waiting deployment only when all of these hold;
// otherwise it approves nothing, never rejects, and says why:
//
//  1. gh-hud cut it, for the owner: the run is in the saved cut records,
//     made by CutRelease when the caller was the owner.
//  2. The owner dispatched it: the run's actor and triggering_actor are
//     the login gh-hud's token reads.
//  3. The run is the cut's run: its name carries the cut's nonce and tag,
//     and it's of the recorded workflow and commit.
//  4. It waits on the environments repos.yaml names for the repo, and the
//     token can approve each.
//  5. Nothing moved since the plan: the tag points at the plan's commit,
//     and no job before the gate failed.
//  6. The cut is under 24 hours old.
//  7. Once: gh-hud never approves the same environment on the same
//     attempt twice; another one (a re-run, a second gated job) is
//     approved only when 1 to 6 hold for it as well.

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/nameguard"
)

// Reviewer is the GitHub calls Gate makes (*gh.Client).
type Reviewer interface {
	API
	// User is the login of the token's owner.
	User(ctx context.Context) (string, error)
	// ReviewDeployments approves (or rejects) the run's deployments
	// waiting on envIDs.
	ReviewDeployments(ctx context.Context, repo string, runID int64, envIDs []int64, approve bool, comment string) error
}

// Waiting is a run waiting on a deployment review.
type Waiting struct {
	Repo     string
	RunID    int64
	Attempt  int
	Workflow string // its file, e.g. release.yml
	Title    string // the run name (display_title)
	// Tag is the cut's tag, or the first vX.Y.Z in the run name; "" for
	// none.
	Tag  string
	Head string // the run's commit
	// Actor dispatched the run; TriggeredBy started this attempt (a
	// re-run's is whoever re-ran it).
	Actor       string
	TriggeredBy string
	URL         string
	CreatedAt   time.Time
	// Environments are the deployments waiting on a review.
	Environments []PendingEnv
	// Reason is why gh-hud didn't approve it.
	Reason string
}

// EnvNames is the waiting environments' names.
func (w Waiting) EnvNames() []string {
	out := make([]string, len(w.Environments))
	for i, e := range w.Environments {
		out[i] = e.Name
	}
	return out
}

// PendingEnv is one environment a run's deployment waits on.
type PendingEnv struct {
	ID   int64
	Name string
	// CanApprove is GitHub's current_user_can_approve for the token.
	CanApprove bool
}

// GateOptions configures a Gate.
type GateOptions struct {
	Cuts *CutStore
	API  Reviewer
	Now  func() time.Time // zero means time.Now
	Logf func(format string, args ...any)
	// Active says this hub approves: only the one that owns dispatch, so
	// two never approve the same run. nil means always.
	Active func() bool
}

// Gate records the cuts gh-hud makes and approves their runs' reviews.
type Gate struct {
	o GateOptions
}

// NewGate returns a Gate over o.Cuts (in memory when nil).
func NewGate(o GateOptions) *Gate {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	if o.Cuts == nil {
		o.Cuts = &CutStore{}
	}
	return &Gate{o: o}
}

// Cuts is the cut records, oldest first.
func (g *Gate) Cuts() []CutRecord { return g.o.Cuts.List() }

// Record saves the cut res made, for caller. Only the owner's cut is
// recorded (rule 1): any other caller's is refused.
func (g *Gate) Record(res *CutResult, caller string) error {
	if caller != OwnerCaller {
		return fmt.Errorf("%w: only the owner's cut is recorded for approval, not %q's", ErrRefused, caller)
	}
	if res == nil || res.Plan == nil {
		return fmt.Errorf("%w: no cut to record", ErrRefused)
	}
	now := g.o.Now()
	rec := CutRecord{Repo: res.Plan.Repo, Workflow: res.Plan.Workflow, Tag: res.Plan.Tag, Head: res.Plan.SHA,
		Nonce: res.Nonce, RunID: res.RunID, Caller: caller, At: now}
	return g.o.Cuts.Add(rec, now)
}

// OpenRepos is the repos with a cut whose run may still need approving:
// it has a nonce, hasn't finished and is under 24 hours old. The watcher
// looks at them often.
func (g *Gate) OpenRepos() []string {
	now := g.o.Now()
	var out []string
	for _, c := range g.o.Cuts.List() {
		if c.Nonce != "" && !c.Done && now.Sub(c.At) < approveWithin && !slices.Contains(out, c.Repo) {
			out = append(out, c.Repo)
		}
	}
	return out
}

// Pass reads repo's runs waiting on a review, approves those every rule
// allows, and returns the rest with why not. envs are the environments
// repos.yaml names for the repo.
func (g *Gate) Pass(ctx context.Context, repo string, envs []string) ([]Waiting, error) {
	ws, err := readWaiting(ctx, g.o.API, repo)
	if err != nil {
		return nil, err
	}
	// Only the hub that approves writes the records: another sharing the
	// state dir only reads them.
	active := g.o.Active == nil || g.o.Active()
	if active {
		g.markDone(ctx, repo, ws)
	}
	if len(ws) == 0 {
		return nil, nil
	}
	owner, oerr := g.o.API.User(ctx)
	if oerr != nil {
		owner = ""
	}
	var out []Waiting
	for _, w := range ws {
		rec := g.cutFor(w, active)
		if rec != nil {
			w.Tag = rec.Tag
		}
		ids, why := g.judge(ctx, w, rec, envs, owner)
		switch {
		case why != "":
			w.Reason = why
		case !active:
			w.Reason = "the gh-hud that owns dispatch approves it"
		default:
			if err := g.approve(ctx, w, *rec, ids, owner); err != nil {
				w.Reason = "approving it failed: " + err.Error()
				break
			}
			continue // approved: nothing waits on you
		}
		out = append(out, w)
	}
	return out, nil
}

// approve approves w's deployments on ids for the cut rec, and saves that
// it did.
func (g *Gate) approve(ctx context.Context, w Waiting, rec CutRecord, ids []int64, owner string) error {
	if err := g.o.API.ReviewDeployments(ctx, w.Repo, w.RunID, ids, true, approvalComment(rec, owner)); err != nil {
		return err
	}
	now := g.o.Now()
	if err := g.o.Cuts.update(rec.Repo, rec.Nonce, rec.At, func(c *CutRecord) {
		c.Approved = append(c.Approved, CutApproval{Attempt: w.Attempt, Environments: ids, At: now})
	}); err != nil {
		g.o.Logf("release %s %s: approved run %d, but couldn't save that: %v", w.Repo, rec.Tag, w.RunID, err)
	}
	g.o.Logf("release %s %s: approved run %d (%s) for the cut gh-hud made at %.7s", w.Repo, rec.Tag, w.RunID, strings.Join(w.EnvNames(), ", "), rec.Head)
	return nil
}

// approvalComment is the comment on gh-hud's approval: who cut it and the
// plan it was for. In a repo that must never see this tool's name, the
// comment doesn't name it.
func approvalComment(rec CutRecord, owner string) string {
	plan := fmt.Sprintf("%s at %s (nonce %s)", rec.Tag, shortSHA(rec.Head), rec.Nonce)
	if nameguard.Guarded(rec.Repo) {
		return fmt.Sprintf("Approved automatically for the release %s cut: %s. The run's actor, name, tag and commit match the recorded plan.", owner, plan)
	}
	return fmt.Sprintf("Approved by gh-hud for the release it cut for %s: %s.", owner, plan)
}

// cutFor is the record of the cut whose run w is (rule 1): by its run ID,
// or, for a cut whose run wasn't found in time, by the nonce in the run's
// name, on the cut's commit and soon after it, which saves the ID when
// save is set.
func (g *Gate) cutFor(w Waiting, save bool) *CutRecord {
	cuts := g.o.Cuts.List()
	for i := range cuts {
		if cuts[i].Repo == w.Repo && cuts[i].RunID == w.RunID {
			return &cuts[i]
		}
	}
	for i := range cuts {
		c := &cuts[i]
		if c.Repo != w.Repo || c.RunID != 0 || c.Head != w.Head || !TitleHasNonce(w.Title, c.Nonce) {
			continue
		}
		if w.CreatedAt.Before(c.At.Add(-2*time.Minute)) || w.CreatedAt.After(c.At.Add(10*time.Minute)) {
			continue
		}
		if !save {
			c.RunID = w.RunID
			return c
		}
		if err := g.o.Cuts.update(c.Repo, c.Nonce, c.At, func(r *CutRecord) { r.RunID = w.RunID }); err != nil {
			g.o.Logf("release %s %s: found run %d by its nonce, but couldn't save that: %v", c.Repo, c.Tag, w.RunID, err)
		}
		c.RunID = w.RunID
		return c
	}
	return nil
}

// judge checks every rule for w and rec; it returns the environments to
// approve, or why not.
func (g *Gate) judge(ctx context.Context, w Waiting, rec *CutRecord, envs []string, owner string) ([]int64, string) {
	// 1. gh-hud cut it, for the owner.
	if rec == nil {
		return nil, "not cut by gh-hud"
	}
	if rec.Caller != OwnerCaller {
		return nil, fmt.Sprintf("cut by %s, not the owner", rec.Caller)
	}
	// 2. The owner dispatched it.
	if owner == "" {
		return nil, "couldn't read whose token gh-hud has"
	}
	if !strings.EqualFold(w.Actor, owner) {
		return nil, fmt.Sprintf("dispatched by %s, not %s", w.Actor, owner)
	}
	if !strings.EqualFold(w.TriggeredBy, owner) {
		return nil, fmt.Sprintf("re-run by %s, not %s", w.TriggeredBy, owner)
	}
	// 3. The run is the cut's run.
	if why := sameRun(w, *rec); why != "" {
		return nil, why
	}
	// 4. The environments repos.yaml names, each one the token can approve.
	ids, why := expectedEnvs(w, envs)
	if why != "" {
		return nil, why
	}
	// 6. Recent.
	if g.o.Now().Sub(rec.At) >= approveWithin {
		return nil, "cut over 24 hours ago"
	}
	// 7. Once.
	for _, e := range w.Environments {
		if rec.approvedFor(w.Attempt, e.ID) {
			return nil, fmt.Sprintf("gh-hud already approved %s on this attempt once", e.Name)
		}
	}
	// 5. Nothing moved since the plan.
	if why, err := unmoved(ctx, g.o.API, w, *rec); err != nil {
		return nil, "couldn't check the tag and jobs: " + err.Error()
	} else if why != "" {
		return nil, why
	}
	return ids, ""
}

// sameRun says why w isn't rec's run (rule 3), "" when it is.
func sameRun(w Waiting, rec CutRecord) string {
	switch {
	case rec.Nonce == "":
		return "its release workflow has no nonce input, so gh-hud can't tell its run from another dispatch"
	case !TitleHasNonce(w.Title, rec.Nonce):
		return "the run name doesn't carry the cut's nonce"
	case !hasWord(w.Title, rec.Tag):
		return fmt.Sprintf("the run name doesn't name the cut's tag %s", rec.Tag)
	case w.Workflow != rec.Workflow:
		return fmt.Sprintf("a run of %s, not the cut's %s", w.Workflow, rec.Workflow)
	case w.Head != rec.Head:
		return fmt.Sprintf("a run of %.7s, not the plan's %.7s", w.Head, rec.Head)
	}
	return ""
}

// expectedEnvs is the IDs of w's environments when each is one envs
// names and the token can approve (rule 4), else why not.
func expectedEnvs(w Waiting, envs []string) ([]int64, string) {
	if len(envs) == 0 {
		return nil, fmt.Sprintf("repos.yaml names no environments for %s", w.Repo)
	}
	if len(w.Environments) == 0 {
		return nil, "no deployment waits on a review"
	}
	ids := make([]int64, 0, len(w.Environments))
	for _, e := range w.Environments {
		if !slices.Contains(envs, e.Name) {
			return nil, fmt.Sprintf("waits on environment %s, which repos.yaml doesn't name for %s", e.Name, w.Repo)
		}
		if !e.CanApprove {
			return nil, fmt.Sprintf("gh-hud's token can't approve environment %s", e.Name)
		}
		ids = append(ids, e.ID)
	}
	return ids, ""
}

// unmoved says why the release moved since the plan (rule 5), "" when
// it didn't: the tag must point at the plan's commit, and no job of the
// attempt may have failed, with at least one done (the preflight that
// made the tag).
func unmoved(ctx context.Context, api API, w Waiting, rec CutRecord) (string, error) {
	at, err := tagCommit(ctx, api, w.Repo, rec.Tag)
	if err != nil {
		return "", err
	}
	if at == "" {
		return fmt.Sprintf("tag %s doesn't exist", rec.Tag), nil
	}
	if at != rec.Head {
		return fmt.Sprintf("tag %s points at %.7s, not the plan's %.7s", rec.Tag, at, rec.Head), nil
	}
	var jobs struct {
		Jobs []struct {
			Name       string `json:"name"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
		} `json:"jobs"`
	}
	path := fmt.Sprintf("repos/%s/actions/runs/%d/attempts/%d/jobs?per_page=100", w.Repo, w.RunID, max(w.Attempt, 1))
	if err := api.REST(ctx, path, &jobs); err != nil {
		return "", fmt.Errorf("read run %d's jobs: %w", w.RunID, err)
	}
	succeeded := false
	for _, j := range jobs.Jobs {
		if j.Status != "completed" {
			continue
		}
		switch j.Conclusion {
		case "success":
			succeeded = true
		case "skipped":
		default:
			return fmt.Sprintf("job %s ended %s", j.Name, j.Conclusion), nil
		}
	}
	if !succeeded {
		return "no job succeeded before the review (the preflight makes the tag)", nil
	}
	return "", nil
}

// tagCommit is the commit tag points at, through an annotated tag; ""
// when there's no such tag.
func tagCommit(ctx context.Context, api API, repo, tag string) (string, error) {
	var ref struct {
		Object struct {
			SHA  string `json:"sha"`
			Type string `json:"type"`
		} `json:"object"`
	}
	if err := api.REST(ctx, "repos/"+repo+"/git/ref/tags/"+url.PathEscape(tag), &ref); err != nil {
		if notFound(err) {
			return "", nil
		}
		return "", fmt.Errorf("read tag %s: %w", tag, err)
	}
	for range 4 { // a tag of a tag of a commit
		if ref.Object.Type != "tag" {
			return ref.Object.SHA, nil
		}
		if err := api.REST(ctx, "repos/"+repo+"/git/tags/"+ref.Object.SHA, &ref); err != nil {
			return "", fmt.Errorf("read tag %s: %w", tag, err)
		}
	}
	return "", fmt.Errorf("tag %s: too many tags deep", tag)
}

// markDone marks repo's open cuts whose run is no longer waiting and has
// finished, so the watcher stops looking at them often.
func (g *Gate) markDone(ctx context.Context, repo string, ws []Waiting) {
	now := g.o.Now()
	for _, c := range g.o.Cuts.List() {
		if c.Repo != repo || c.Done || c.RunID == 0 || now.Sub(c.At) >= approveWithin {
			continue
		}
		if slices.ContainsFunc(ws, func(w Waiting) bool { return w.RunID == c.RunID }) {
			continue
		}
		var run struct {
			Status string `json:"status"`
		}
		if err := g.o.API.REST(ctx, fmt.Sprintf("repos/%s/actions/runs/%d", repo, c.RunID), &run); err != nil || run.Status != "completed" {
			continue
		}
		if err := g.o.Cuts.update(c.Repo, c.Nonce, c.At, func(r *CutRecord) { r.Done = true }); err != nil {
			g.o.Logf("release %s %s: run %d finished, but couldn't save that: %v", c.Repo, c.Tag, c.RunID, err)
		}
	}
}

// ghRun is a workflow run as the runs endpoints list it.
type ghRun struct {
	ID           int64     `json:"id"`
	RunAttempt   int       `json:"run_attempt"`
	Path         string    `json:"path"`
	DisplayTitle string    `json:"display_title"`
	HeadSHA      string    `json:"head_sha"`
	HTMLURL      string    `json:"html_url"`
	Status       string    `json:"status"`
	CreatedAt    time.Time `json:"created_at"`
	Actor        struct {
		Login string `json:"login"`
	} `json:"actor"`
	TriggeringActor struct {
		Login string `json:"login"`
	} `json:"triggering_actor"`
}

// readWaiting is repo's runs waiting on a deployment review, newest
// first.
func readWaiting(ctx context.Context, api API, repo string) ([]Waiting, error) {
	var runs struct {
		WorkflowRuns []ghRun `json:"workflow_runs"`
	}
	if err := api.REST(ctx, "repos/"+repo+"/actions/runs?status=waiting&per_page=30", &runs); err != nil {
		return nil, fmt.Errorf("read %s's waiting runs: %w", repo, err)
	}
	var out []Waiting
	for _, r := range runs.WorkflowRuns {
		w, err := waitingRun(ctx, api, repo, r)
		if err != nil {
			return nil, err
		}
		if len(w.Environments) > 0 {
			out = append(out, w)
		}
	}
	return out, nil
}

// waitingRun is r with the deployments it waits on.
func waitingRun(ctx context.Context, api API, repo string, r ghRun) (Waiting, error) {
	w := Waiting{Repo: repo, RunID: r.ID, Attempt: r.RunAttempt, Workflow: r.Path[strings.LastIndex(r.Path, "/")+1:],
		Title: r.DisplayTitle, Tag: tagIn(r.DisplayTitle), Head: r.HeadSHA, Actor: r.Actor.Login,
		TriggeredBy: r.TriggeringActor.Login, URL: r.HTMLURL, CreatedAt: r.CreatedAt}
	if w.TriggeredBy == "" {
		w.TriggeredBy = w.Actor
	}
	var pending []struct {
		Environment struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"environment"`
		CurrentUserCanApprove bool `json:"current_user_can_approve"`
	}
	if err := api.REST(ctx, fmt.Sprintf("repos/%s/actions/runs/%d/pending_deployments", repo, r.ID), &pending); err != nil {
		return Waiting{}, fmt.Errorf("read %s's run %d's pending deployments: %w", repo, r.ID, err)
	}
	for _, p := range pending {
		w.Environments = append(w.Environments, PendingEnv{ID: p.Environment.ID, Name: p.Environment.Name, CanApprove: p.CurrentUserCanApprove})
	}
	return w, nil
}

// tagIn is the first vX.Y.Z word in a run name, "" for none.
func tagIn(title string) string {
	for _, f := range strings.Fields(title) {
		if semverTag.MatchString(f) {
			return f
		}
	}
	return ""
}

// hasWord says s has w as a word of its own.
func hasWord(s, w string) bool {
	return w != "" && slices.Contains(strings.Fields(s), w)
}

// Review approves or rejects, for the owner, repo's run runID waiting on
// a review: the Approve and Reject a client shows for a run gh-hud didn't
// approve. It reads the run again first and refuses one that waits on
// nothing the token can approve. It never checks the rules: you looked.
func (g *Gate) Review(ctx context.Context, repo string, runID int64, approve bool) (Waiting, error) {
	var r ghRun
	if err := g.o.API.REST(ctx, fmt.Sprintf("repos/%s/actions/runs/%d", repo, runID), &r); err != nil {
		return Waiting{}, fmt.Errorf("read %s's run %d: %w", repo, runID, err)
	}
	w, err := waitingRun(ctx, g.o.API, repo, r)
	if err != nil {
		return Waiting{}, err
	}
	var ids []int64
	for _, e := range w.Environments {
		if e.CanApprove {
			ids = append(ids, e.ID)
		}
	}
	if len(ids) == 0 {
		return w, fmt.Errorf("%w: %s's run %d waits on no review gh-hud's token can give", ErrRefused, repo, runID)
	}
	owner, err := g.o.API.User(ctx)
	if err != nil {
		return w, fmt.Errorf("read whose token gh-hud has: %w", err)
	}
	verb := "Rejected"
	if approve {
		verb = "Approved"
	}
	comment := fmt.Sprintf("%s by %s in gh-hud.", verb, owner)
	if nameguard.Guarded(repo) {
		comment = fmt.Sprintf("%s by %s.", verb, owner)
	}
	if err := g.o.API.ReviewDeployments(ctx, repo, runID, ids, approve, comment); err != nil {
		return w, fmt.Errorf("review %s's run %d: %w", repo, runID, err)
	}
	g.o.Logf("release %s: %s run %d (%s) by hand", repo, strings.ToLower(verb), runID, strings.Join(w.EnvNames(), ", "))
	return w, nil
}
