package dispatch

// What became of a /fs-fix gh-hud posted: the fix run it started.
//
// A /fs-fix comment starts a run of the repo's fullsend workflow (the
// shim, .github/workflows/fullsend.yaml), triggered by issue_comment. Its
// "dispatch / Fix" job is the fix agent: running, finished, failed, or
// skipped when the comment wasn't routed to it. Every comment on the PR
// starts such a run; one that isn't a /fs- command is skipped whole.
//
// GitHub doesn't link a run to its comment, so gh-hud matches them: a
// fullsend run started by a comment, titled as the PR, created from just
// before the post to fixRunMatch after it, whose Fix job isn't skipped.
// When that finds exactly one, the post's stage follows its fix run
// instead of fullsendFixWait:
//
//   - running: fullsend is on it, however long it takes;
//   - failed (or cancelled, or timed out): the stall sweep retries the
//     post once, without waiting stallAge;
//   - finished, the head where it was fixRunSettle later: the fix agent
//     chose not to push. Yours; a retry would get the same answer;
//   - no fix run fixRunGrace after the post: fullsend didn't take the
//     command (no rights, fullsend-no-fix, switched off). Yours.
//
// When gh-hud can't read the runs, or can't tell them apart (two PRs with
// one title got a command together), the timers decide as before.

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/model"
)

const (
	// fixRunMatch is how long after a post its run may be created.
	fixRunMatch = 5 * time.Minute
	// fixRunSkew allows for the hub's clock running ahead of GitHub's.
	fixRunSkew = time.Minute
	// fixRunGrace is how long a post waits for a fix run to show.
	fixRunGrace = 10 * time.Minute
	// fixRunSettle is how long a finished fix run's push gets to show as
	// the PR's head.
	fixRunSettle = 10 * time.Minute
	// fixRunWorkflow is fullsend's shim workflow.
	fixRunWorkflow = ".github/workflows/fullsend.yaml"
)

// fixRunState is what a /fs-fix's fix run is doing.
type fixRunState string

const (
	fixRunUnknown fixRunState = ""       // not read, or not told apart: the timers decide
	fixRunNone    fixRunState = "none"   // the post started no fix run
	fixRunLive    fixRunState = "live"   // the fix agent is running
	fixRunFailed  fixRunState = "failed" // failed, timed out or was cancelled
	fixRunDone    fixRunState = "done"   // finished
)

// fixRun is a post's fix run, as last read.
type fixRun struct {
	State fixRunState
	URL   string
	Ended time.Time // when the Fix job ended, for failed and done
}

// final: GitHub won't change it.
func (r fixRun) final() bool {
	return r.State == fixRunNone || r.State == fixRunFailed || r.State == fixRunDone
}

func fixRunKey(ref string, at time.Time) string {
	return fmt.Sprintf("%s@%d", ref, at.Unix())
}

// fixRunOf is the post's fix run, as last read.
func (d *Dispatcher) fixRunOf(ref string, at time.Time) fixRun {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.fixRunsSeen[fixRunKey(ref, at)]
}

// fixPostsWaiting are the times of the posts on the PR's head that wait on
// fullsend: the newest rule post per step, and the gate's.
func (d *Dispatcher) fixPostsWaiting(it model.Item) []time.Time {
	ref, head := it.Ref(), it.HeadOID
	var out []time.Time
	seen := map[Task]bool{}
	posts := d.fixPostsOn(ref)
	for i := len(posts) - 1; i >= 0; i-- {
		if p := posts[i]; p.Head == head && !seen[p.Task] {
			seen[p.Task] = true
			out = append(out, p.At)
		}
	}
	for _, g := range d.gateReviewsOn(ref) {
		if g.Head == head && g.Fix != nil {
			out = append(out, *g.Fix)
		}
	}
	return out
}

// readFixRuns reads the fix run of each post on a fullsend PR's head that
// isn't settled yet. A failed read leaves it unknown. Owner only, from
// AutoDispatch.
func (d *Dispatcher) readFixRuns(ctx context.Context, items []model.Item, now time.Time) {
	for _, it := range items {
		if ctx.Err() != nil {
			return
		}
		if it.Kind != model.KindPR || it.HeadOID == "" || !d.fullsendOwnsPR(it) {
			continue
		}
		for _, at := range d.fixPostsWaiting(it) {
			if d.fixRunOf(it.Ref(), at).final() {
				continue
			}
			r, err := d.readFixRun(ctx, it, at, now)
			if err != nil {
				r = fixRun{}
			}
			d.mu.Lock()
			if d.fixRunsSeen == nil {
				d.fixRunsSeen = map[string]fixRun{}
			}
			d.fixRunsSeen[fixRunKey(it.Ref(), at)] = r
			d.mu.Unlock()
		}
	}
}

// ghRun is the part of an Actions run gh-hud reads.
type ghRun struct {
	ID         int64     `json:"id"`
	Path       string    `json:"path"`
	Event      string    `json:"event"`
	Status     string    `json:"status"`
	Conclusion string    `json:"conclusion"`
	Title      string    `json:"display_title"`
	URL        string    `json:"html_url"`
	Created    time.Time `json:"created_at"`
}

// ghJob is the part of a run's job gh-hud reads.
type ghJob struct {
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	Conclusion string     `json:"conclusion"`
	Completed  *time.Time `json:"completed_at"`
}

// isFixJob: fullsend's fix agent's job ("dispatch / Fix").
func isFixJob(name string) bool {
	return name == "Fix" || strings.HasSuffix(name, " / Fix")
}

// repoPath is an owner/name repo as REST path segments, each escaped, so
// a reserved character in either can't reshape the path.
func repoPath(repo string) string {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return url.PathEscape(repo)
	}
	return url.PathEscape(owner) + "/" + url.PathEscape(name)
}

// readFixRun finds the post's fix run and reads it.
func (d *Dispatcher) readFixRun(ctx context.Context, it model.Item, at, now time.Time) (fixRun, error) {
	from := at.Add(-fixRunSkew).UTC().Format(time.RFC3339)
	path := fmt.Sprintf("repos/%s/actions/runs?event=issue_comment&per_page=100&created=%s",
		repoPath(it.Repo), url.QueryEscape(">="+from))
	var list struct {
		Total int     `json:"total_count"`
		Runs  []ghRun `json:"workflow_runs"`
	}
	if err := d.rest(ctx, path, &list); err != nil {
		return fixRun{}, err
	}
	if list.Total > len(list.Runs) {
		return fixRun{}, nil // more than a page: can't say none
	}
	var found []fixRun
	pending := false
	for _, r := range list.Runs {
		if r.Path != fixRunWorkflow || r.Title != it.Title || r.Conclusion == "skipped" {
			continue
		}
		if r.Created.Before(at.Add(-fixRunSkew)) || r.Created.After(at.Add(fixRunMatch)) {
			continue
		}
		var jobs struct {
			Jobs []ghJob `json:"jobs"`
		}
		if err := d.rest(ctx, fmt.Sprintf("repos/%s/actions/runs/%d/jobs?per_page=100", repoPath(it.Repo), r.ID), &jobs); err != nil {
			return fixRun{}, err
		}
		fr, ok := fixRunFrom(r, jobs.Jobs)
		switch {
		case ok:
			found = append(found, fr)
		case r.Status != "completed":
			pending = true // routing: not yet known whether it's the fix
		}
	}
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(found) > 1, pending:
		return fixRun{}, nil
	case now.Sub(at) >= fixRunGrace:
		return fixRun{State: fixRunNone}, nil
	}
	return fixRun{}, nil
}

// fixRunFrom is the run's fix job as a fixRun; false when the run has no
// fix job that ran or will run.
func fixRunFrom(r ghRun, jobs []ghJob) (fixRun, bool) {
	for _, j := range jobs {
		if !isFixJob(j.Name) {
			continue
		}
		fr := fixRun{URL: r.URL}
		if j.Completed != nil {
			fr.Ended = *j.Completed
		}
		switch {
		case j.Status != "completed":
			fr.State = fixRunLive
		case j.Conclusion == "skipped":
			return fixRun{}, false
		case j.Conclusion == "success" || j.Conclusion == "neutral":
			fr.State = fixRunDone
		default: // failure, cancelled, timed_out, startup_failure, action_required
			fr.State = fixRunFailed
		}
		return fr, true
	}
	return fixRun{}, false
}

// fixRunStage is the stage of a post on the PR's head (what: "/fs-fix",
// or "uf review's /fs-fix") by its fix run; false when the run isn't
// known and the timers decide.
func (d *Dispatcher) fixRunStage(it model.Item, task Task, at time.Time, what string) (Stage, bool) {
	r := d.fixRunOf(it.Ref(), at)
	link := ""
	if r.URL != "" {
		link = ": " + r.URL
	}
	switch r.State {
	case fixRunLive:
		return Stage{Kind: StageWait, Task: task, Reason: d.withFixRuns(fmt.Sprintf("fullsend's fix agent is running %s%s", what, link), it.Ref(), it.HeadOID, it.Labels)}, true
	case fixRunFailed:
		return Stage{Kind: StageNeedsYou, Task: task, Reason: fmt.Sprintf("fullsend's fix run for %s failed%s", what, link)}, true
	case fixRunDone:
		if time.Since(r.Ended) < fixRunSettle {
			return Stage{Kind: StageWait, Task: task, Reason: fmt.Sprintf("fullsend's fix run for %s finished; waiting for its push%s", what, link)}, true
		}
		return Stage{Kind: StageNeedsYou, Task: task, Reason: fmt.Sprintf("fullsend's fix run for %s finished without a push to %s%s", what, short(it.HeadOID), link)}, true
	case fixRunNone:
		return Stage{Kind: StageNeedsYou, Task: task, Reason: fmt.Sprintf("%s started no fix run in fullsend (no rights, fullsend-no-fix, or fullsend switched off?)", what)}, true
	}
	return Stage{}, false
}

// fixRunStall is the sweep's view of a post's fix run: whether it settles
// the stall (ok), and if it may be retried, from when (retry).
func (d *Dispatcher) fixRunStall(ref string, at time.Time) (from time.Time, retry, ok bool) {
	r := d.fixRunOf(ref, at)
	switch r.State {
	case fixRunFailed:
		if r.Ended.IsZero() {
			return at, true, true
		}
		return r.Ended, true, true
	case fixRunLive, fixRunDone, fixRunNone:
		return time.Time{}, false, true // running, or a retry gets the same answer
	}
	return time.Time{}, false, false
}
