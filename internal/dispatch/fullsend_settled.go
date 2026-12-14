package dispatch

// A piece's PR that fullsend holds for a maintainer though its own review
// is done. fullsend labels requires-manual-review both when its review
// agents disagree and when the PR touches a protected path (Makefile,
// scripts/, skills/, ...), where a person's approval is always required.
// In the second case fullsend never labels the PR ready-for-merge, so the
// gate (fullsend_gate.go) would never start.
//
// gh-hud reads fullsend's latest review of the head: its review-agent
// comment carries the head it read ("<!-- **Head SHA:** <sha> -->") and a
// findings marker ("<!-- fullsend:review-findings-v2:<base64 JSON> -->")
// with the review's action and each finding's disposition. When the action
// isn't request-changes and every finding is resolved, the review is
// settled: the gate starts as it would on ready-for-merge, and its
// approving review, posted as you, is the human approval fullsend waits
// for. A review that isn't settled (the agents disagreed, a finding is
// open) leaves the PR to the supervisor's case, as before.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jflowers/gh-hud/internal/model"
)

const (
	reviewAgentMarker    = "<!-- fullsend:review-agent -->"
	reviewFindingsMarker = "<!-- fullsend:review-findings-v2:"
	reviewHeadMarker     = "<!-- **Head SHA:** "
)

// fsReview is what gh-hud read of fullsend's latest review of a PR's head.
type fsReview struct {
	Head    string
	Settled bool
}

// reviewFindingsV2 is the JSON in fullsend's findings marker.
type reviewFindingsV2 struct {
	Action   string `json:"action"`
	Findings []struct {
		ID string `json:"id"`
	} `json:"findings"`
	Dispositions []struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"dispositions"`
}

// reviewHead is the head a review-agent comment says it read, or "".
func reviewHead(body string) string {
	_, rest, ok := strings.Cut(body, reviewHeadMarker)
	if !ok {
		return ""
	}
	head, _, _ := strings.Cut(rest, " ")
	return strings.TrimSpace(head)
}

// reviewSettled reports whether a review-agent comment asks for nothing
// more: its action isn't request-changes and each finding is resolved.
// A comment with no readable marker isn't settled.
func reviewSettled(body string) bool {
	_, rest, ok := strings.Cut(body, reviewFindingsMarker)
	if !ok {
		return false
	}
	enc, _, ok := strings.Cut(rest, "-->")
	if !ok {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(enc))
	if err != nil {
		return false
	}
	var r reviewFindingsV2
	if json.Unmarshal(raw, &r) != nil || r.Action == "" || strings.EqualFold(r.Action, "request-changes") {
		return false
	}
	resolved := map[string]bool{}
	for _, d := range r.Dispositions {
		if strings.HasPrefix(d.Status, "resolved") {
			resolved[d.ID] = true
		}
	}
	for _, f := range r.Findings {
		if !resolved[f.ID] {
			return false
		}
	}
	return true
}

// manualSettledLocked reports whether fullsend holds the PR for a
// maintainer only: requires-manual-review, and its review of the head is
// settled. mu held.
func (d *Dispatcher) manualSettledLocked(it model.Item) bool {
	if !hasLabel(it, labelManualReview) || it.HeadOID == "" {
		return false
	}
	r, ok := d.fsReviews[it.Ref()]
	return ok && r.Head == it.HeadOID && r.Settled
}

// manualSettled is manualSettledLocked, taking mu.
func (d *Dispatcher) manualSettled(it model.Item) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.manualSettledLocked(it)
}

// readFullsendReviews reads fullsend's latest review of each piece's PR
// labelled requires-manual-review, once per head. Until fullsend has
// reviewed the head nothing is kept, so the next pass reads again; a failed
// read keeps nothing either, and the PR stays the supervisor's. Owner only.
func (d *Dispatcher) readFullsendReviews(ctx context.Context, items []model.Item) {
	for _, it := range items {
		if ctx.Err() != nil {
			return
		}
		if it.HeadOID == "" || !hasLabel(it, labelManualReview) || !d.gatePiece(it) {
			continue
		}
		d.mu.Lock()
		r, ok := d.fsReviews[it.Ref()]
		d.mu.Unlock()
		if ok && r.Head == it.HeadOID {
			continue
		}
		body, err := d.readReviewComment(ctx, it)
		d.mu.Lock()
		if d.fsReviews == nil {
			d.fsReviews = map[string]fsReview{}
		}
		if err != nil || reviewHead(body) != it.HeadOID {
			delete(d.fsReviews, it.Ref())
		} else {
			d.fsReviews[it.Ref()] = fsReview{Head: it.HeadOID, Settled: reviewSettled(body)}
		}
		d.mu.Unlock()
	}
}

// readReviewComment is the body of fullsend's newest review-agent comment
// on the PR, among its last 30 comments, or "".
func (d *Dispatcher) readReviewComment(ctx context.Context, it model.Item) (string, error) {
	owner, name, ok := strings.Cut(it.Repo, "/")
	if !ok {
		return "", fmt.Errorf("bad repo %q", it.Repo)
	}
	q := fmt.Sprintf(`query { repository(owner: %q, name: %q) { pullRequest(number: %d) { comments(last: 30) {
  nodes { author { login } body } } } } }`, owner, name, it.Num)
	var data struct {
		Repository *struct {
			PR *struct {
				Comments struct {
					Nodes []struct {
						Author struct {
							Login string `json:"login"`
						} `json:"author"`
						Body string `json:"body"`
					} `json:"nodes"`
				} `json:"comments"`
			} `json:"pullRequest"`
		} `json:"repository"`
	}
	if err := d.query(ctx, q, &data); err != nil {
		return "", err
	}
	if data.Repository == nil || data.Repository.PR == nil {
		return "", fmt.Errorf("%s isn't a PR GitHub knows", it.Ref())
	}
	nodes := data.Repository.PR.Comments.Nodes
	bots := fullsendBot(it.Repo, "review")
	for i := len(nodes) - 1; i >= 0; i-- {
		if isLogin(nodes[i].Author.Login, bots) && strings.Contains(nodes[i].Body, reviewAgentMarker) {
			return nodes[i].Body, nil
		}
	}
	return "", nil
}
