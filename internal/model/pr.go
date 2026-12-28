package model

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/gh"
)

// prSearchQuery is a port of the org-mode GraphQL search from pr-list.sh,
// extended with recent commit authors for the last-actor computation.
const prSearchQuery = `
query($searchQuery: String!, $limit: Int!, $after: String) {
  search(query: $searchQuery, type: ISSUE, first: $limit, after: $after) {
    issueCount
    pageInfo { hasNextPage endCursor }
    nodes {
      ... on PullRequest {
` + prFields + `
      }
    }
  }
}`

// prFields are the PullRequest fields an Item is built from, shared by the
// dashboard's search and the lookup of one item (lookup.go).
const prFields = `
        id
        number
        title
        url
        author { login }
        authorKind: author { __typename }
        authorAssociation
        isCrossRepository
        updatedAt
        createdAt
        isDraft
        mergeable
        canBeRebased
        mergeStateStatus
        reviewDecision
        autoMergeRequest { enabledAt enabledBy { login } }
        labels(first: 20) { nodes { name } }
        headRefName
        headRefOid
        baseRefName
        additions
        deletions
        changedFiles
        files(first: 100) { nodes { path } }
        baseRef {
          branchProtectionRule { requiresApprovingReviews requiredApprovingReviewCount requiredStatusCheckContexts requiresConversationResolution }
          rules(first: 30) {
            nodes {
              type
              parameters {
                ... on PullRequestParameters { requiredApprovingReviewCount requiredReviewThreadResolution }
                ... on RequiredStatusChecksParameters { requiredStatusChecks { context } }
                ... on MergeQueueParameters { mergeMethod }
              }
            }
          }
        }
        repository { name nameWithOwner autoMergeAllowed }
        isMergeQueueEnabled
        mergeQueueEntry { position }
        queueEvents: timelineItems(last: 1, itemTypes: [ADDED_TO_MERGE_QUEUE_EVENT, REMOVED_FROM_MERGE_QUEUE_EVENT]) {
          nodes { ... on RemovedFromMergeQueueEvent { reason createdAt beforeCommit { oid } } }
        }
        commits(last: 1) {
          nodes {
            commit {
              statusCheckRollup {
                contexts(first: 100) {
                  pageInfo { hasNextPage }
                  nodes {
                    ` + checkContextFields + `
                  }
                }
              }
            }
          }
        }
        recentCommits: commits(last: 3) {
          nodes {
            commit {
              committedDate
              authors(first: 1) { nodes { name user { login } } }
            }
          }
        }
        reviews(last: 30) {
          nodes { state authorAssociation author { login } submittedAt commit { oid } }
        }
        comments(last: 30) {
          nodes { author { login } createdAt }
        }
        reviewThreads(last: 50) {
          pageInfo { hasPreviousPage startCursor }
          nodes { ` + threadFields + ` }
        }
        reviewRequests(first: 10) {
          nodes {
            requestedReviewer {
              ... on User { login }
            }
          }
        }
        assignees(first: 10) { nodes { login } }
`

type prSearchResult struct {
	Search struct {
		IssueCount int      `json:"issueCount"`
		PageInfo   pageInfo `json:"pageInfo"`
		Nodes      []prNode `json:"nodes"`
	} `json:"search"`
}

type prNode struct {
	ID         string `json:"id"`
	Number     int    `json:"number"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	Author     author `json:"author"`
	AuthorKind *struct {
		Typename string `json:"__typename"`
	} `json:"authorKind"`
	AuthorAssoc string `json:"authorAssociation"`
	CrossRepo   bool   `json:"isCrossRepository"`
	UpdatedAt   time.Time
	CreatedAt   time.Time
	IsDraft     bool   `json:"isDraft"`
	Mergeable   string `json:"mergeable"`
	CanRebase   bool   `json:"canBeRebased"`
	MergeState  string `json:"mergeStateStatus"`
	Decision    string `json:"reviewDecision"`
	AutoMerge   *struct {
		EnabledAt time.Time `json:"enabledAt"`
		EnabledBy *struct {
			Login string `json:"login"`
		} `json:"enabledBy"`
	} `json:"autoMergeRequest"`
	Labels struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	} `json:"labels"`
	HeadRefName string `json:"headRefName"`
	HeadRefOid  string `json:"headRefOid"`
	BaseRefName string `json:"baseRefName"`
	Additions   int    `json:"additions"`
	Deletions   int    `json:"deletions"`
	Changed     int    `json:"changedFiles"`
	Files       struct {
		Nodes []struct {
			Path string `json:"path"`
		} `json:"nodes"`
	} `json:"files"`
	BaseRef *struct {
		Protection *struct {
			RequiresReviews bool     `json:"requiresApprovingReviews"`
			Count           int      `json:"requiredApprovingReviewCount"`
			Checks          []string `json:"requiredStatusCheckContexts"`
			Threads         bool     `json:"requiresConversationResolution"`
		} `json:"branchProtectionRule"`
		Rules struct {
			Nodes []struct {
				Type       string `json:"type"`
				Parameters *struct {
					Count   int  `json:"requiredApprovingReviewCount"`
					Threads bool `json:"requiredReviewThreadResolution"`
					Checks  []struct {
						Context string `json:"context"`
					} `json:"requiredStatusChecks"`
					MergeMethod string `json:"mergeMethod"`
				} `json:"parameters"`
			} `json:"nodes"`
		} `json:"rules"`
	} `json:"baseRef"`
	Repo struct {
		Name          string `json:"name"`
		NameWithOwner string `json:"nameWithOwner"`
		AutoMergeOK   bool   `json:"autoMergeAllowed"`
	} `json:"repository"`
	QueueEnabled bool `json:"isMergeQueueEnabled"`
	QueueEntry   *struct {
		Position int `json:"position"`
	} `json:"mergeQueueEntry"`
	// QueueEvents is the PR's latest merge-queue event: an add reads as an
	// empty node, a removal carries its reason ("merged", "failed_checks",
	// "merge_conflict", "manual", ...) and the head it was removed at.
	QueueEvents struct {
		Nodes []struct {
			Reason       string    `json:"reason"`
			CreatedAt    time.Time `json:"createdAt"`
			BeforeCommit *struct {
				Oid string `json:"oid"`
			} `json:"beforeCommit"`
		} `json:"nodes"`
	} `json:"queueEvents"`
	Commits struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup *struct {
					Contexts struct {
						PageInfo struct {
							HasNextPage bool `json:"hasNextPage"`
						} `json:"pageInfo"`
						Nodes []checkContext `json:"nodes"`
					} `json:"contexts"`
				} `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
	RecentCommits struct {
		Nodes []struct {
			Commit struct {
				CommittedDate time.Time `json:"committedDate"`
				Authors       struct {
					Nodes []struct {
						Name string `json:"name"`
						User *struct {
							Login string `json:"login"`
						} `json:"user"`
					} `json:"nodes"`
				} `json:"authors"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"recentCommits"`
	Reviews struct {
		Nodes []reviewNode `json:"nodes"`
	} `json:"reviews"`
	Comments struct {
		Nodes []struct {
			Author    author    `json:"author"`
			CreatedAt time.Time `json:"createdAt"`
		} `json:"nodes"`
	} `json:"comments"`
	Threads  threadPage `json:"reviewThreads"`
	Requests struct {
		Nodes []struct {
			RequestedReviewer *struct {
				Login string `json:"login"`
			} `json:"requestedReviewer"`
		} `json:"nodes"`
	} `json:"reviewRequests"`
	Assignees struct {
		Nodes []author `json:"nodes"`
	} `json:"assignees"`
}

type author struct {
	Login string `json:"login"`
}

type reviewNode struct {
	State     string    `json:"state"`
	Assoc     string    `json:"authorAssociation"`
	Author    author    `json:"author"`
	Submitted time.Time `json:"submittedAt"`
	Commit    *struct {
		Oid string `json:"oid"`
	} `json:"commit"`
}

// fetchPRSearch runs a GitHub search restricted to open PRs and returns up
// to upTo raw nodes, most recently updated first, and how many PRs match in
// all. It reads them prPage at a time, each page bounded by pageTimeout.
func fetchPRSearch(ctx context.Context, c *gh.Client, search string, upTo int, pageTimeout time.Duration) ([]prNode, int, error) {
	return searchPages(upTo, func(after string) ([]prNode, int, pageInfo, error) {
		pctx, cancel := context.WithTimeout(ctx, pageTimeout)
		defer cancel()
		var res prSearchResult
		vars := map[string]any{
			"searchQuery": search + " is:pr is:open sort:updated-desc",
			"limit":       min(prPage, upTo),
		}
		if after != "" {
			vars["after"] = after
		}
		if err := c.Graphql(pctx, prSearchQuery, vars, &res); err != nil {
			return nil, 0, pageInfo{}, err
		}
		return res.Search.Nodes, res.Search.IssueCount, res.Search.PageInfo, nil
	})
}

// botReviewDue reports whether the head commit still lacks a BotLogin
// review. Comparing commits, not times, stops the bot's own review (which
// bumps updatedAt) from asking for another one.
func botReviewDue(n prNode, me string) bool {
	var last *reviewNode
	for i, r := range n.Reviews.Nodes {
		if !strings.EqualFold(r.Author.Login, BotLogin) {
			continue
		}
		if r.Commit != nil && r.Commit.Oid == n.HeadRefOid {
			if last == nil || r.Submitted.After(last.Submitted) {
				last = &n.Reviews.Nodes[i]
			}
		}
	}
	if last == nil {
		return true // the head commit has no bot review yet
	}
	// The bot asked for changes on the head commit and I answered without
	// pushing (replies, or a comment): its review is due again, or the PR
	// would wait on a re-review nothing asks for. The task's round limit
	// still caps how often.
	return last.State == "CHANGES_REQUESTED" && answeredSince(n, me, last.Submitted)
}

// botChangesOpen reports whether a review bot's latest verdict asks for
// changes on the head commit and I haven't answered it since (a review or
// a comment of mine after it). A verdict on an older commit is left to the
// bot's re-review of the new head.
func botChangesOpen(n prNode, bot []reviewNode, me string) bool {
	latest := map[string]reviewNode{}
	for _, r := range bot {
		if r.State != "APPROVED" && r.State != "CHANGES_REQUESTED" {
			continue
		}
		if prev, ok := latest[r.Author.Login]; !ok || !r.Submitted.Before(prev.Submitted) {
			latest[r.Author.Login] = r
		}
	}
	for _, r := range latest {
		if r.State != "CHANGES_REQUESTED" || r.Commit == nil || r.Commit.Oid != n.HeadRefOid {
			continue
		}
		if !answeredSince(n, me, r.Submitted) {
			return true
		}
	}
	return false
}

// answeredSince reports whether I reviewed or commented after t.
func answeredSince(n prNode, me string, t time.Time) bool {
	if me == "" {
		return false
	}
	for _, r := range n.Reviews.Nodes {
		if strings.EqualFold(r.Author.Login, me) && r.Submitted.After(t) {
			return true
		}
	}
	for _, c := range n.Comments.Nodes {
		if strings.EqualFold(c.Author.Login, me) && c.CreatedAt.After(t) {
			return true
		}
	}
	return false
}

// requiredReviews is how many approvals the base branch's rules demand,
// from classic protection or rulesets. reviewDecision can't answer this: a
// repo with no rules still reports CHANGES_REQUESTED after such a review.
func requiredReviews(n prNode) int {
	if n.BaseRef == nil {
		return 0
	}
	count := 0
	if p := n.BaseRef.Protection; p != nil && p.RequiresReviews {
		count = p.Count
	}
	for _, r := range n.BaseRef.Rules.Nodes {
		if r.Type == "PULL_REQUEST" && r.Parameters != nil {
			count = max(count, r.Parameters.Count)
		}
	}
	return count
}

// requiredChecks is the set of check names the base branch's rules
// require, from classic protection or rulesets.
func requiredChecks(n prNode) map[string]bool {
	out := map[string]bool{}
	if n.BaseRef == nil {
		return out
	}
	if p := n.BaseRef.Protection; p != nil {
		for _, c := range p.Checks {
			out[c] = true
		}
	}
	for _, r := range n.BaseRef.Rules.Nodes {
		if r.Type == "REQUIRED_STATUS_CHECKS" && r.Parameters != nil {
			for _, c := range r.Parameters.Checks {
				out[c.Context] = true
			}
		}
	}
	return out
}

// queueMethod is how the base branch's merge queue merges (MERGE, REBASE
// or SQUASH), from its ruleset; "" when no ruleset says (a queue set up
// by classic branch protection).
func queueMethod(n prNode) string {
	if n.BaseRef == nil {
		return ""
	}
	for _, r := range n.BaseRef.Rules.Nodes {
		if r.Type == "MERGE_QUEUE" && r.Parameters != nil && r.Parameters.MergeMethod != "" {
			return r.Parameters.MergeMethod
		}
	}
	return ""
}

// queuePosition is the PR's place in the merge queue (1 is next), or 0
// when it isn't queued.
func queuePosition(n prNode) int {
	if n.QueueEntry == nil {
		return 0
	}
	return n.QueueEntry.Position
}

// queueLeft is why the PR's head commit left the merge queue without
// merging ("failed_checks", "merge_conflict", "manual", ...), or "" when
// it didn't: it's in the queue, never left it, merged, or a newer push
// came after. GitHub sometimes leaves out the commit a removal happened
// at (seen on a manual one); then it counts when it came after the head
// commit.
func queueLeft(n prNode) string {
	if n.QueueEntry != nil || len(n.QueueEvents.Nodes) == 0 {
		return ""
	}
	ev := n.QueueEvents.Nodes[len(n.QueueEvents.Nodes)-1]
	if ev.Reason == "" || strings.EqualFold(ev.Reason, "merged") {
		return ""
	}
	if ev.BeforeCommit != nil {
		if ev.BeforeCommit.Oid != n.HeadRefOid {
			return ""
		}
		return ev.Reason
	}
	commits := n.RecentCommits.Nodes
	if len(commits) == 0 || ev.CreatedAt.Before(commits[len(commits)-1].Commit.CommittedDate) {
		return ""
	}
	return ev.Reason
}

// BuildPRItem converts a search node into an Item, applying the enrichment
// rules ported from pr-list.sh.
func BuildPRItem(n prNode, me string, bots *BotFilter) Item {
	it := Item{
		Kind:       KindPR,
		URL:        n.URL,
		Repo:       n.Repo.NameWithOwner,
		Num:        n.Number,
		Title:      n.Title,
		Author:     n.Author.Login,
		Draft:      n.IsDraft,
		CreatedAt:  n.CreatedAt,
		UpdatedAt:  n.UpdatedAt,
		HeadBranch: n.HeadRefName,
		BaseBranch: n.BaseRefName,
		Merge:      " ",

		NodeID:           n.ID,
		HeadOID:          n.HeadRefOid,
		MergeState:       n.MergeState,
		ReviewDecision:   n.Decision,
		RequiredReviews:  requiredReviews(n),
		AutoMergeOn:      n.AutoMerge != nil,
		AutoMergeBy:      autoMergeBy(n),
		AutoMergeAllowed: n.Repo.AutoMergeOK,
		MergeQueue:       n.QueueEnabled,
		QueueMethod:      queueMethod(n),
		InMergeQueue:     n.QueueEntry != nil,
		QueueLeft:        queueLeft(n),
		QueuePosition:    queuePosition(n),
		Size:             n.Additions + n.Deletions,

		Fork:        n.CrossRepo,
		AuthorBot:   n.AuthorKind != nil && n.AuthorKind.Typename == "Bot",
		AuthorAssoc: n.AuthorAssoc,
	}
	// The file list is only complete when every changed file fits in the
	// page; a partial list would hide overlaps, so leave it unknown.
	if len(n.Files.Nodes) == n.Changed {
		it.Files = make([]string, 0, n.Changed)
		for _, f := range n.Files.Nodes {
			it.Files = append(it.Files, f.Path)
		}
	}

	// CI rollup (ci_emoji in pr-list).
	var checks []checkContext
	if len(n.Commits.Nodes) > 0 && n.Commits.Nodes[0].Commit.StatusCheckRollup != nil {
		checks = latestChecks(n.Commits.Nodes[0].Commit.StatusCheckRollup.Contexts.Nodes)
	}
	it.CI = CIEmoji(checks)
	it.CC = CCEmoji(checks)
	it.RanChecks = RanChecks(checks)
	required := requiredChecks(n)
	it.ChecksRequired = len(required) > 0
	it.FailingChecks = FailingChecks(checks)
	it.CancelledChecks = CancelledChecks(checks)
	for _, name := range it.FailingChecks {
		if required[name] {
			it.RequiredFails = append(it.RequiredFails, name)
		}
	}
	complete := len(n.Commits.Nodes) == 0 || n.Commits.Nodes[0].Commit.StatusCheckRollup == nil ||
		!n.Commits.Nodes[0].Commit.StatusCheckRollup.Contexts.PageInfo.HasNextPage
	it.RequiredCI, it.MissingChecks = requiredCI(checks, required, complete)
	it.ChecksRunning = runningChecks(checks)

	// Human vs bot reviews (review_emoji in pr-list).
	var human, bot []reviewNode
	for _, r := range n.Reviews.Nodes {
		if !bots.IsBot(r.Author.Login) && (r.Assoc == "OWNER" || r.Assoc == "MEMBER") {
			human = append(human, r)
		} else {
			bot = append(bot, r)
		}
	}
	it.Review = ReviewEmoji(human, me)
	it.MyAppr = myLatestApproves(human, me)
	it.OtherAppr = me != "" && n.Author.Login != me && anyApprove(human, me)
	it.MyChangesAt = myStandingChanges(n.Reviews.Nodes, me)
	it.MyApprovedAt = myStandingApproval(n.Reviews.Nodes, me)
	it.Bot = botReviewCell(ReviewEmoji(bot, ""), n.UpdatedAt)
	it.BotReviewDue = botReviewDue(n, me)
	// GitHub counts a bot's change request only when its verdict holds the
	// PR (a reviewer with write access, under rules that require reviews);
	// otherwise the merge doesn't wait on it, and neither does gh-hud.
	it.BotChanges = n.Decision == "CHANGES_REQUESTED" && botChangesOpen(n, bot, me)
	it.Reviews = latestReviews(n.Reviews.Nodes)

	// Merge state.
	// mergeable is about a merge commit: a PR that lands by rebase can
	// merge cleanly and still not rebase (each commit replayed on the
	// base conflicts), and then it's as stuck as a conflicting one.
	switch {
	case n.Mergeable == "CONFLICTING":
		it.Merge = "⚠️"
	case n.Mergeable == "MERGEABLE" && !n.CanRebase && it.MergesByRebase():
		it.Merge = "⚠️"
		it.RebaseConflict = true
	case n.Mergeable != "MERGEABLE" && n.Mergeable != "":
		it.Merge = "?"
	}

	// Unresolved threads, split by who opened them: review bots (qodo,
	// fullsend-ai-review, ...) leave many threads that shouldn't look as
	// urgent as a human reviewer's.
	// The query reads the newest 50 threads: open ones are almost always the
	// recent ones, so a long-lived PR's fresh findings aren't hidden behind
	// its resolved history. A PR with more is read back further
	// (olderThreads); one that couldn't be read all the way stays
	// ThreadsMore. Only unresolved ones have comments (readThreadComments).
	it.ThreadsMore = n.Threads.PageInfo.HasPreviousPage
	it.ThreadsRequired = threadsRequired(n)
	// The review-reply stamp collects one pair per waiting thread in the
	// loop below; a pair is "" when its thread's identity didn't read.
	var stampPairs []string
	for _, t := range n.Threads.Nodes {
		if t.IsResolved {
			continue
		}
		byBot := len(t.Comments.Nodes) > 0 && t.Comments.Nodes[0].Author.isBot(bots)
		// Done: nothing left in it but the resolve. Its last word is mine
		// (answered), a review bot declared its own finding fixed, or it is
		// a bot's finding on code that has since changed.
		if lw := t.Last.Nodes; t.ID != "" && ((me != "" && len(lw) > 0 && lw[0].Author.Login == me) ||
			(len(lw) > 0 && botResolved(lw[0].Author, lw[0].Body, bots)) ||
			(t.IsOutdated && byBot)) {
			it.DoneThreads = append(it.DoneThreads, t.ID)
		}
		if byBot {
			it.BotThread++
			if lw := t.Last.Nodes; t.ID != "" && len(lw) > 0 && NeedsHumanReply(lw[0].Body) {
				it.NeedsHumanThreads = append(it.NeedsHumanThreads, t.ID)
			}
			// One on code that has since changed, whose last word is mine,
			// or that a review bot has since declared resolved, has been
			// dealt with; the rest are for feedback to answer.
			last := t.Last.Nodes
			answered := me != "" && len(last) > 0 && last[0].Author.Login == me
			resolved := len(last) > 0 && botResolved(last[0].Author, last[0].Body, bots)
			if !t.IsOutdated && !answered && !resolved {
				it.BotThreadOpen++
			}
			continue
		}
		it.Thread++
		// A thread whose last word is mine has been answered: it stays open
		// for the reviewer, but there's nothing new in it for me.
		if last := t.Last.Nodes; me == "" || len(last) == 0 || last[0].Author.Login != me {
			it.ThreadOpen++
			// The stamp indexes this thread by its last comment, whatever
			// it read: an identity that didn't arrives as an empty pair,
			// which fails the whole component below, never just its own —
			// a skipped thread would leave the stamp blind to its next
			// comment.
			stampPairs = append(stampPairs, waitingStampPair(t))
		}
	}
	// The waiting component of the review-reply stamp: dispatch composes
	// the head OID in front of it (reviewStamp) and re-drafts a pending
	// reply when it changes.
	it.ReviewReplyStamp = reviewReplyComponent(stampPairs, it.ThreadsMore)

	// Last non-bot actor across reviews, comments, and recent commits.
	it.LastActor = LastActor(n, bots)

	// Waiting indicator (eyes logic, computed on the masked actor).
	if me != "" {
		last := bots.Mask(it.LastActor)
		if n.Author.Login == me {
			if last != "" && last != n.Author.Login {
				it.WaitingOn = "me"
			}
		} else if last == "" || last == n.Author.Login {
			it.WaitingOn = "them"
		}
	}

	for _, l := range n.Labels.Nodes {
		it.Labels = append(it.Labels, l.Name)
	}

	// Tagged: requested reviewer or assignee.
	for _, rr := range n.Requests.Nodes {
		if rr.RequestedReviewer != nil && rr.RequestedReviewer.Login == me {
			it.Tagged = true
		}
	}
	for _, a := range n.Assignees.Nodes {
		if a.Login == me {
			it.Tagged = true
		}
	}

	// Failing checks also appear in the CI section.
	if it.CI == CIFail {
		it.Cats |= CatCI
	}
	return it
}

// waitingStampPair is the `threadID:lastCommentID` pair a thread waiting on
// me contributes to the review-reply stamp, or "" when its identity didn't
// read: no thread id, no last comment, an empty comment id, or an id
// carrying a stamp delimiter (`|` or `:` — GitHub opaque ids are
// base64url-shaped, so a delimiter means data the stamp couldn't parse
// back). "" fails the whole component closed (reviewReplyComponent) rather
// than skipping the thread: the thread still counts in ThreadOpen, and a
// skipped one would leave the stamp blind to its next comment.
func waitingStampPair(t threadNode) string {
	last := t.Last.Nodes
	if t.ID == "" || len(last) == 0 || last[0].ID == "" ||
		strings.ContainsAny(t.ID, "|:") || strings.ContainsAny(last[0].ID, "|:") {
		return ""
	}
	return t.ID + ":" + last[0].ID
}

// reviewReplyComponent joins the waiting threads' stamp pairs
// (waitingStampPair) into the component Item.ReviewReplyStamp carries — the
// head OID is never part of it; reviewStamp in internal/dispatch composes
// `HeadOID|component`. Pairs are sorted by thread id, so the GraphQL order
// BuildPRItem walked them in can't change the stamp between refreshes.
// An empty pair — a waiting thread whose identity didn't read — fails the
// whole component closed: the component is empty, which with ThreadOpen > 0
// reads as unknown, so dispatch keeps the prior stamp and starts no new
// draft run, the same fail-closed path readThreadComments' error return
// takes; skipping the thread instead would leave the stamp blind to its
// next comment. A partial thread read (ThreadsMore) prefixes `more|` so it
// is recorded, never silent.
func reviewReplyComponent(pairs []string, more bool) string {
	if slices.Contains(pairs, "") {
		return ""
	}
	slices.SortFunc(pairs, func(a, b string) int {
		// The thread id ends at the first `:`; waitingStampPair saw to it
		// the ids hold none.
		ta, _, _ := strings.Cut(a, ":")
		tb, _, _ := strings.Cut(b, ":")
		if c := strings.Compare(ta, tb); c != 0 {
			return c
		}
		// The same thread twice can't come from GitHub (ids are unique);
		// the whole-pair fallback keeps the sort total anyway.
		return strings.Compare(a, b)
	})
	s := strings.Join(pairs, "|")
	if more {
		return "more|" + s
	}
	return s
}

// autoMergeBy is the login that turned auto-merge on, or "".
func autoMergeBy(n prNode) string {
	if n.AutoMerge == nil || n.AutoMerge.EnabledBy == nil {
		return ""
	}
	return n.AutoMerge.EnabledBy.Login
}

// latestReviews is each reviewer's latest review, in the order of the
// reviewers' first reviews: what the comment rules read (who reviewed
// which commit, and how).
func latestReviews(nodes []reviewNode) []Review {
	var out []Review
	at := map[string]int{}
	for _, r := range nodes {
		if r.Author.Login == "" {
			continue
		}
		rv := Review{Author: r.Author.Login, State: r.State}
		if r.Commit != nil {
			rv.Commit = r.Commit.Oid
		}
		if i, ok := at[r.Author.Login]; ok {
			out[i] = rv
			continue
		}
		at[r.Author.Login] = len(out)
		out = append(out, rv)
	}
	return out
}

// reviewResolveMarker opens the comment fullsend-ai-review leaves when it
// finds one of its own findings fixed. It means to resolve the thread, but
// the thread can stay unresolved on GitHub.
const reviewResolveMarker = "<!-- fullsend:review-resolve "

// fixReplyMarker opens the hidden marker fullsend's fix agent puts on its
// reply to a review-bot thread: "<!-- fullsend:fix-reply finding=f_…
// disposition=fixed|declined|needs_human head=<sha> -->".
const fixReplyMarker = "<!-- fullsend:fix-reply "

// NeedsHumanReply reports whether a comment is fullsend's fix agent
// leaving a finding to a person: its fix-reply marker says needs_human.
func NeedsHumanReply(body string) bool {
	m := fixReplyField(body, "disposition")
	return m == "needs_human"
}

// FixReplyFinding is the finding id a fix-agent reply names, or "".
func FixReplyFinding(body string) string { return fixReplyField(body, "finding") }

// fixReplyField reads one key=value from a comment's fix-reply marker.
func fixReplyField(body, key string) string {
	_, rest, ok := strings.Cut(body, fixReplyMarker)
	if !ok {
		return ""
	}
	rest, _, _ = strings.Cut(rest, "-->")
	for _, f := range strings.Fields(rest) {
		if v, ok := strings.CutPrefix(f, key+"="); ok {
			return v
		}
	}
	return ""
}

// botResolved says whether a thread's last comment is a review bot closing
// its own finding.
func botResolved(by threadAuthor, body string, bots *BotFilter) bool {
	return by.isBot(bots) && strings.HasPrefix(strings.TrimSpace(body), reviewResolveMarker)
}

// threadsRequired reports whether the base branch's rules hold a merge
// until every review thread is resolved, from classic protection or
// rulesets.
func threadsRequired(n prNode) bool {
	if n.BaseRef == nil {
		return false
	}
	if p := n.BaseRef.Protection; p != nil && p.Threads {
		return true
	}
	for _, r := range n.BaseRef.Rules.Nodes {
		if r.Type == "PULL_REQUEST" && r.Parameters != nil && r.Parameters.Threads {
			return true
		}
	}
	return false
}
