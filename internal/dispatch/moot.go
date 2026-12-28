package dispatch

// Cancelling runs that are no longer needed.
//
// A run's task can stop being needed while the agent is still working:
// the PR merged or closed, someone else fixed what the run was sent to
// fix, the PR it's reviewing moved on. Each auto pass checks the live runs
// against the dashboard's items and cancels a run that has become moot, as
// CancelRun does by hand, with the reason on the run ("no longer needed:
// PR merged"). A moot run doesn't count as a failure: it takes no
// attention slot and holds no merge (unless it left commits behind).
//
// The test is never "the task's trigger is gone": a working run clears its
// own trigger (a rebase run's push ends the conflict, a review run's review
// takes the PR out of the Queue). So each rule needs evidence that the
// change came from somewhere else:
//
//   - every task: the PR or issue is closed or merged. A row missing from
//     the items isn't enough (a section can be cut short), so GitHub is
//     asked, at most every mootLookupEvery per ref.
//   - review: the PR's head moved (a review run never pushes), or another
//     human approved it since the run started.
//   - rebase: the conflict is gone and the head is where the run started.
//   - ci: the checks pass and the head is where the run started.
//
// feedback and issue runs are only cancelled when closed: an agent can
// resolve threads or link a PR itself before it pushes.
//
// A run is cancelled only when two passes in a row find it moot, so one
// odd refresh (a mergeable state GitHub hasn't computed yet) can't stop it.

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/model"
)

// mootLookupEvery is how often a live run's ref missing from the items is
// looked up on GitHub.
const mootLookupEvery = 5 * time.Minute

// mootPrefix starts a moot run's FailReason.
const mootPrefix = "no longer needed: "

// StartState is the PR state a run started from, for telling the run's
// own effects apart from someone else's.
type StartState struct {
	Head      string        `json:"head,omitempty"`
	Merge     string        `json:"merge,omitempty"`
	CI        model.CIState `json:"ci,omitempty"`
	OtherAppr bool          `json:"other_appr,omitempty"`
}

// startState is it's state at dispatch, or nil for an issue.
func startState(it model.Item) *StartState {
	if it.Kind != model.KindPR {
		return nil
	}
	return &StartState{Head: it.HeadOID, Merge: it.Merge, CI: it.CI, OtherAppr: it.OtherAppr}
}

// checksCleared reports whether the PR had a failing check when a run
// started from s and has none now, on the same commit. A check that passes
// on a re-run doesn't move the PR's UpdatedAt, so the fingerprint misses it.
func checksCleared(s *StartState, it model.Item) bool {
	return s != nil && s.Head != "" && s.Head == it.HeadOID &&
		s.CI == model.CIFail && it.CI == model.CIOK
}

// mootReason is why r's task is no longer needed given the current item,
// or "" when it still is. Closed and merged items aren't in the items, so
// mootClosed covers them.
func mootReason(r Record, it model.Item) string {
	s := r.Start
	// A start with no head was taken from a row without the PR's state (a
	// notification alone): nothing in it can tell this run's effects from
	// someone else's, so only closing or merging makes it moot.
	if s == nil || s.Head == "" || it.Kind != model.KindPR {
		return ""
	}
	headSame := it.HeadOID == s.Head
	switch r.Task {
	case TaskReview:
		if it.HeadOID != "" && it.HeadOID != s.Head {
			return "new commits since the review started"
		}
		if !s.OtherAppr && it.OtherAppr {
			return "approved by someone else"
		}
	case TaskRebase:
		if headSame && s.Merge == "⚠️" && it.Merge == " " {
			return "the conflict cleared without this run"
		}
	case TaskCI:
		if headSame && s.CI == model.CIFail && it.CI == model.CIOK {
			return "checks pass without this run"
		}
	}
	return ""
}

// mootClosed is the moot reason for an item GitHub says is state, "" for
// an open one.
func mootClosed(kind, state string) string {
	switch state {
	case "MERGED":
		return "PR merged"
	case "CLOSED":
		if kind == "PullRequest" {
			return "PR closed"
		}
		return "issue closed"
	}
	return ""
}

// itemStateQuery asks for an issue or PR's state.
const itemStateQuery = `query { repository(owner: %q, name: %q) { issueOrPullRequest(number: %d) {
  __typename ... on PullRequest { state } ... on Issue { state } } } }`

// itemState is GitHub's kind ("PullRequest" or "Issue") and state (OPEN,
// CLOSED, MERGED) for repo#num.
func (d *Dispatcher) itemState(ctx context.Context, repo string, num int) (kind, state string, err error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return "", "", fmt.Errorf("bad repo %q", repo)
	}
	var res struct {
		Repository *struct {
			Item *struct {
				Typename string `json:"__typename"`
				State    string `json:"state"`
			} `json:"issueOrPullRequest"`
		} `json:"repository"`
	}
	if err := d.query(ctx, fmt.Sprintf(itemStateQuery, owner, name, num), &res); err != nil {
		return "", "", err
	}
	if res.Repository == nil || res.Repository.Item == nil {
		return "", "", fmt.Errorf("%s#%d not found", repo, num)
	}
	return res.Repository.Item.Typename, res.Repository.Item.State, nil
}

// cancelMoot cancels the live runs whose task is no longer needed (see
// the file comment) and says what it cancelled.
func (d *Dispatcher) cancelMoot(ctx context.Context, items []model.Item, runs []Run) []string {
	live := map[string]bool{}
	for _, r := range runs {
		if r.Status == RunRunning || r.Status == RunBlocked {
			live[r.ID] = true
		}
	}
	byRef := map[string]model.Item{}
	for _, it := range items {
		if ref := it.Ref(); ref != "" {
			byRef[ref] = it
		}
	}
	now := time.Now()
	seen := map[string]string{}
	var msgs []string
	for _, r := range d.snapshot() {
		id := runID(r)
		if !live[id] || finished(r) || r.Cancelled || r.Ref == "" {
			continue
		}
		var why string
		if it, ok := byRef[r.Ref]; ok {
			why = mootReason(r, it)
		} else {
			why = d.mootLookup(ctx, r, now)
		}
		if why == "" {
			continue
		}
		seen[id] = why
		d.mu.Lock()
		again := d.mootSeen[id] == why
		d.mu.Unlock()
		if !again {
			continue
		}
		if err := d.cancelRun(ctx, id, why); err != nil {
			msgs = append(msgs, fmt.Sprintf("couldn't cancel %s %s (%s): %v", r.Task, r.Ref, why, err))
			continue
		}
		delete(seen, id)
		msgs = append(msgs, fmt.Sprintf("cancelled %s %s: %s%s", r.Task, r.Ref, mootPrefix, why))
	}
	d.mu.Lock()
	d.mootSeen = seen
	d.mu.Unlock()
	sort.Strings(msgs)
	return msgs
}

// mootLookup asks GitHub whether r's item, missing from the items, has
// closed or merged; at most every mootLookupEvery per ref, except that a
// ref found closed is asked again on the next pass (to confirm it).
func (d *Dispatcher) mootLookup(ctx context.Context, r Record, now time.Time) string {
	d.mu.Lock()
	if d.mootLooked == nil {
		d.mootLooked = map[string]time.Time{}
	}
	last, ok := d.mootLooked[r.Ref]
	pending := d.mootSeen[runID(r)] != ""
	if ok && now.Sub(last) < mootLookupEvery && !pending {
		d.mu.Unlock()
		return ""
	}
	d.mootLooked[r.Ref] = now
	d.mu.Unlock()
	kind, state, err := d.itemState(ctx, r.Repo, r.Num)
	if err != nil {
		return ""
	}
	return mootClosed(kind, state)
}
