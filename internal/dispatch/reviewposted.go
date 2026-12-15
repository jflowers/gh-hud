package dispatch

// A review run that posted nothing.
//
// A review run's job is a review on the PR. opencode ends a run when the
// agent stops calling tools, whatever state it's in, so a run can exit
// cleanly partway through its steps (after compressing its context, say)
// with nothing posted and nothing left in the checkout. Exit code and
// leftovers alone call that run ok. So when a review run finishes ok,
// GitHub is asked whether the run's account (mine or the bot's) posted a
// review or a comment on the PR since the run started; if not, the run
// failed. When GitHub can't be asked, the run keeps the status it had.

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// reviewPostedSlack widens the run's start when reading GitHub's times,
// for clock skew between the hub and GitHub.
const reviewPostedSlack = time.Minute

// noReviewReason is a review run's FailReason when it posted nothing.
const noReviewReason = "finished without posting a review or comment on the PR"

// reviewPostedQuery asks for the viewer and the PR's latest reviews and
// comments with their authors and times.
const reviewPostedQuery = `query { viewer { login } repository(owner: %q, name: %q) { pullRequest(number: %d) {
  reviews(last: 30) { nodes { author { login } submittedAt } }
  comments(last: 30) { nodes { author { login } createdAt } } } } }`

type postedNode struct {
	Author *struct {
		Login string `json:"login"`
	} `json:"author"`
	SubmittedAt *time.Time `json:"submittedAt"`
	CreatedAt   *time.Time `json:"createdAt"`
}

// reviewPosted reports whether r's run posted a review or comment on its
// PR: one by me or the bot since the run started.
func (d *Dispatcher) reviewPosted(ctx context.Context, r Record) (bool, error) {
	owner, name, ok := strings.Cut(r.Repo, "/")
	if !ok || r.Num <= 0 {
		return false, fmt.Errorf("bad ref %q", r.Ref)
	}
	var res struct {
		Viewer struct {
			Login string `json:"login"`
		} `json:"viewer"`
		Repository *struct {
			PR *struct {
				Reviews  struct{ Nodes []postedNode } `json:"reviews"`
				Comments struct{ Nodes []postedNode } `json:"comments"`
			} `json:"pullRequest"`
		} `json:"repository"`
	}
	if err := d.query(ctx, fmt.Sprintf(reviewPostedQuery, owner, name, r.Num), &res); err != nil {
		return false, err
	}
	if res.Repository == nil || res.Repository.PR == nil {
		return false, fmt.Errorf("%s not found", r.Ref)
	}
	since := r.StartedAt.Add(-reviewPostedSlack)
	pr := res.Repository.PR
	nodes := append(append([]postedNode{}, pr.Reviews.Nodes...), pr.Comments.Nodes...)
	for _, n := range nodes {
		if n.Author == nil {
			continue
		}
		login := n.Author.Login
		if !strings.EqualFold(login, botLogin) && !strings.EqualFold(login, res.Viewer.Login) {
			continue
		}
		// A pending review has no submittedAt: it isn't posted.
		at := n.SubmittedAt
		if at == nil {
			at = n.CreatedAt
		}
		if at != nil && !at.Before(since) {
			return true, nil
		}
	}
	return false, nil
}

// checkReviewPosted turns an ok review run that posted nothing into a
// failure (see the file comment).
func (d *Dispatcher) checkReviewPosted(ctx context.Context, r Record, o *outcome) {
	if r.Task != TaskReview || o.code == nil || *o.code != 0 || o.humanNeeded {
		return
	}
	posted, err := d.reviewPosted(ctx, r)
	if err != nil || posted {
		return
	}
	one := 1
	o.code, o.reason = &one, noReviewReason
}

// isRound reports whether r used up one of its task's rounds on the PR
// (TaskConfig.RoundLimit). The limit stops a review and its answer from
// going back and forth forever, so it counts the turns that took part:
// a run cancelled as no longer needed didn't, and neither did a review
// run that posted nothing. On #335 a re-review missed its PR number,
// stopped without reviewing, and so held the PR at "2/2 rounds" after
// one real review. Such a run still stops the PR as "last run failed"
// until the PR changes, so it doesn't retry in a loop.
func isRound(r Run) bool {
	return r.Moot == "" && r.Reason != noReviewReason
}
