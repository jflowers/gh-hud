package model

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/gh"
)

// threadFields are the ReviewThread fields an Item reads, shared by the PR
// query's newest threads and the older ones olderThreads pages back to.
// They leave the comments out: GitHub charges for what a query could
// return, so asking for them on up to 50 threads a PR was most of a
// refresh's cost, and only an unresolved thread's are used
// (readThreadComments).
const threadFields = `id isResolved isOutdated`

// threadCommentsQuery reads the comments an Item needs from review threads:
// who opened each one, and its last word. The last comment's id rides along
// for the review reply stamp, which re-drafts a reply when a waiting
// thread's last comment changes.
const threadCommentsQuery = `
query($ids: [ID!]!) {
  nodes(ids: $ids) {
    ... on PullRequestReviewThread {
      id
      comments(first: 1) { nodes { author { login __typename } } }
      last: comments(last: 1) { nodes { author { login __typename } body id } }
    }
  }
}`

// threadCommentsBatch is how many threads one threadCommentsQuery reads:
// about one GraphQL point, and half of the 100 ids GitHub takes.
const threadCommentsBatch = 50

// threadPage is a page of a PR's review threads, newest last.
type threadPage struct {
	PageInfo struct {
		HasPreviousPage bool   `json:"hasPreviousPage"`
		StartCursor     string `json:"startCursor"`
	} `json:"pageInfo"`
	Nodes []threadNode `json:"nodes"`
}

// threadAuthor is who wrote a thread's comment, with GitHub's own word on
// whether that's an app.
type threadAuthor struct {
	Login    string `json:"login"`
	Typename string `json:"__typename"`
}

// isBot reports whether a GitHub app or a known bot account wrote the
// comment. An app counts whether or not known_bots names it: the reply
// drafter (dispatch's readThreads) leaves every app's threads out, so one
// counted here as a person's would open a case nobody can draft for.
func (a threadAuthor) isBot(bots *BotFilter) bool {
	return a.Typename == "Bot" || bots.IsBot(a.Login)
}

type threadNode struct {
	ID         string `json:"id"`
	IsResolved bool   `json:"isResolved"`
	IsOutdated bool   `json:"isOutdated"`
	Comments   struct {
		Nodes []struct {
			Author threadAuthor `json:"author"`
		} `json:"nodes"`
	} `json:"comments"`
	Last struct {
		Nodes []struct {
			Author threadAuthor `json:"author"`
			Body   string       `json:"body"`
			ID     string       `json:"id"`
		} `json:"nodes"`
	} `json:"last"`
}

const olderThreadsQuery = `
query($owner: String!, $name: String!, $number: Int!, $before: String!) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) {
      reviewThreads(last: 100, before: $before) {
        pageInfo { hasPreviousPage startCursor }
        nodes { ` + threadFields + ` }
      }
    }
  }
}`

// olderThreadsPages bounds how far back olderThreads reads: 100 threads a
// page past the newest 50. A PR with more than that stays ThreadsMore.
const olderThreadsPages = 5

// olderThreads reads back, past the newest threads the PR query holds, to
// the PR's oldest, so a long-lived PR whose threads are all resolved can
// read as clear rather than "could be hiding one". Only PRs with more
// threads than the query reads cost a request, and it is one per 100. A
// page that fails or times out leaves the PR as it was: still ThreadsMore,
// so nothing reads clear that might not be. A pageTimeout of 0 bounds the
// pages by ctx alone.
func olderThreads(ctx context.Context, c *gh.Client, nodes []prNode, pageTimeout time.Duration) {
	readOlderThreads(nodes, func(owner, name string, num int, before string) (threadPage, error) {
		var res struct {
			Repository struct {
				PullRequest struct {
					Threads threadPage `json:"reviewThreads"`
				} `json:"pullRequest"`
			} `json:"repository"`
		}
		pctx, cancel := ctx, context.CancelFunc(func() {})
		if pageTimeout > 0 {
			pctx, cancel = context.WithTimeout(ctx, pageTimeout)
		}
		defer cancel()
		err := c.Graphql(pctx, olderThreadsQuery, map[string]any{
			"owner": owner, "name": name, "number": num, "before": before,
		}, &res)
		return res.Repository.PullRequest.Threads, err
	})
}

// readOlderThreads is olderThreads with the page read passed in.
func readOlderThreads(nodes []prNode, page func(owner, name string, num int, before string) (threadPage, error)) {
	for k := range nodes {
		n := &nodes[k]
		if !n.Threads.PageInfo.HasPreviousPage || n.Threads.PageInfo.StartCursor == "" {
			continue
		}
		owner, name, ok := strings.Cut(n.Repo.NameWithOwner, "/")
		if !ok {
			continue
		}
		before := n.Threads.PageInfo.StartCursor
		var older []threadNode
		more := true
		for p := 0; more && p < olderThreadsPages; p++ {
			pg, err := page(owner, name, n.Number, before)
			if err != nil {
				break
			}
			older = append(pg.Nodes, older...)
			more, before = pg.PageInfo.HasPreviousPage, pg.PageInfo.StartCursor
			if more && before == "" {
				break
			}
		}
		if more {
			continue // not all read: keep ThreadsMore
		}
		n.Threads.Nodes = append(older, n.Threads.Nodes...)
		n.Threads.PageInfo.HasPreviousPage = false
		n.Threads.PageInfo.StartCursor = ""
	}
}

// readThreadComments fills in the comments of every unresolved thread in
// nodes. Run it after olderThreads, so the older ones are read too. A
// thread without its comments would count as a person's, still to answer,
// so any that can't be read is an error, not a gap. A pageTimeout of 0
// bounds the reads by ctx alone.
func readThreadComments(ctx context.Context, c *gh.Client, nodes []prNode, pageTimeout time.Duration) error {
	open := map[string]*threadNode{}
	var ids []string
	for i := range nodes {
		threads := nodes[i].Threads.Nodes
		for k := range threads {
			if t := &threads[k]; !t.IsResolved {
				open[t.ID] = t
				ids = append(ids, t.ID)
			}
		}
	}
	for batch := range slices.Chunk(ids, threadCommentsBatch) {
		var res struct {
			Nodes []*threadNode `json:"nodes"`
		}
		pctx, cancel := ctx, context.CancelFunc(func() {})
		if pageTimeout > 0 {
			pctx, cancel = context.WithTimeout(ctx, pageTimeout)
		}
		err := c.Graphql(pctx, threadCommentsQuery, map[string]any{"ids": batch}, &res)
		cancel()
		if err != nil {
			return fmt.Errorf("read review thread comments: %w", err)
		}
		for _, got := range res.Nodes {
			if got == nil {
				continue
			}
			if t := open[got.ID]; t != nil {
				t.Comments, t.Last = got.Comments, got.Last
				delete(open, got.ID)
			}
		}
		for _, id := range batch {
			if open[id] != nil {
				return fmt.Errorf("read review thread comments: GitHub left out thread %q", id)
			}
		}
	}
	return nil
}
