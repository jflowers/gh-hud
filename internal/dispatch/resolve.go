package dispatch

// Resolving review threads on my PRs. Where the base branch's rules hold a
// merge until every review thread is resolved, a thread that has been
// dealt with still blocks it until someone clicks Resolve. gh-hud does
// that, as the operator's gh login, for the threads with nothing left in
// them (model.Item.DoneThreads): my answer is the last word, a review bot
// declared its own finding fixed, or a bot's finding sits on code that has
// since changed. A thread still waiting on an answer is the feedback
// step's.

import (
	"context"
	"fmt"

	"github.com/jflowers/gh-hud/internal/model"
)

const resolveThreadMutation = `
mutation($id: ID!) {
  resolveReviewThread(input: {threadId: $id}) { clientMutationId }
}`

// resolveDone resolves the done threads on my open PRs whose base branch
// requires resolved threads. Each thread is tried once, so a refused call
// isn't repeated every refresh.
func (d *Dispatcher) resolveDone(ctx context.Context, items []model.Item) []string {
	var msgs []string
	for _, it := range items {
		if it.Kind != model.KindPR || !mine(it) || !it.ThreadsRequired || len(it.DoneThreads) == 0 {
			continue
		}
		n := 0
		for _, id := range it.DoneThreads {
			key := "resolve|" + id
			d.mu.Lock()
			tried := d.mergeTried[key] != ""
			d.mergeTried[key] = it.Ref()
			d.mu.Unlock()
			if tried {
				continue
			}
			if err := d.graphql(ctx, resolveThreadMutation, map[string]any{"id": id}); err != nil {
				msgs = append(msgs, fmt.Sprintf("resolving a thread on %s failed: %v", it.Ref(), err))
				continue
			}
			n++
		}
		if n > 0 {
			msgs = append(msgs, fmt.Sprintf("resolved %d answered thread(s) on %s", n, it.Ref()))
		}
	}
	return msgs
}
